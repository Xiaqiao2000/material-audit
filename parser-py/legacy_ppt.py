"""Read active PowerPoint 97–2003 slides using the pinned ppt2pptx record decoder.

The upstream converter can recover damaged exports by scanning historical records.
For audit evidence, follow only CurrentUserAtom -> UserEditAtom -> active document
and its SlideListWithText (MS-PPT §2.1.2). Do not collect notes or master layouts.
"""
import json
import struct
import sys
from collections import Counter
from dataclasses import dataclass, field
from pathlib import Path

from doc2docx.cfb import CompoundFile
from doc2docx.errors import InvalidCompoundFile
from ppt2pptx import ppt
from ppt2pptx.errors import InvalidPpt


@dataclass
class _Outline:
    entries: list = field(default_factory=list)
    referenced: set = field(default_factory=set)
    inline: Counter = field(default_factory=Counter)

    def remaining(self):
        for index, entry in enumerate(self.entries):
            if index in self.referenced or not entry.text.strip():
                continue
            if self.inline[entry.text]:
                self.inline[entry.text] -= 1
            else:
                yield entry.text


def _children(record):
    children = list(ppt.records(record.payload))
    end = children[-1].offset + 8 + len(children[-1].payload) if children else 0
    if end != len(record.payload):
        raise InvalidPpt("PPT 活动记录未完整结束")
    return children


def _active_document(stream, current_user):
    current = ppt._record_at(current_user, 0, 4086)
    if len(current.payload) < 20:
        raise InvalidPpt("PPT 当前编辑记录不完整")
    token, edit_offset = struct.unpack_from("<II", current.payload, 4)
    if token != 0xE391C05F:
        raise InvalidPpt("PPT 已加密或当前编辑记录无效")
    mapping = {}
    document_ref = None
    for _ in range(4096):
        edit = ppt._record_at(stream, edit_offset, 4085)
        if len(edit.payload) not in (28, 32):
            raise InvalidPpt("PPT 编辑记录长度无效")
        if len(edit.payload) == 32 and struct.unpack_from("<I", edit.payload, 28)[0]:
            raise InvalidPpt("不支持加密 PPT")
        previous, directory_offset, current_ref = struct.unpack_from("<III", edit.payload, 8)
        if not previous <= directory_offset < edit_offset:
            raise InvalidPpt("PPT 编辑链偏移无效")
        if document_ref is None:
            document_ref = current_ref
        directory = ppt._record_at(stream, directory_offset, ppt.RT_PERSIST_DIRECTORY_ATOM)
        entries = {}
        ppt._merge_persist_payload(entries, directory.payload, newest_first=True)
        if directory_offset + 8 + len(directory.payload) > edit_offset:
            raise InvalidPpt("PPT 目录与编辑记录重叠")
        for ref, offset in entries.items():
            if ref == 0 or offset >= directory_offset:
                raise InvalidPpt("PPT 目录引用越界")
            mapping.setdefault(ref, offset)
        if not previous:
            break
        edit_offset = previous
    else:
        raise InvalidPpt("PPT 编辑链超过范围")
    if not document_ref or document_ref not in mapping:
        raise InvalidPpt("PPT 缺少当前文档引用")
    return ppt._record_at(stream, mapping[document_ref], ppt.RT_DOCUMENT), mapping


def _slide_outlines(document):
    # The index of each text header is significant, even an empty placeholder.
    slides = {}
    lists = [c for c in _children(document)
             if c.type == ppt.RT_SLIDE_LIST_WITH_TEXT and c.instance == 0]
    if len(lists) > 1:
        raise InvalidPpt("PPT 当前文档包含多个幻灯片目录")
    outline = None
    for entry in _children(lists[0]) if lists else ():
        if entry.type == ppt.RT_SLIDE_PERSIST_ATOM:
            if len(entry.payload) != 20:
                raise InvalidPpt("PPT 幻灯片引用不完整")
            ref = struct.unpack_from("<I", entry.payload)[0]
            if not ref or ref in slides:
                raise InvalidPpt("PPT 幻灯片引用无效或重复")
            outline = _Outline()
            slides[ref] = outline
        elif entry.type == 3999:  # TextHeaderAtom, beginning of a new outline placeholder
            if outline is None:
                raise InvalidPpt("PPT 大纲文字缺少幻灯片引用")
            outline.entries.append(ppt.TextContent(""))
        elif entry.type in (ppt.RT_TEXT_CHARS_ATOM, ppt.RT_TEXT_BYTES_ATOM):
            if outline is None or not outline.entries:
                raise InvalidPpt("PPT 大纲文字缺少占位符")
            if outline.entries[-1].text:
                raise InvalidPpt("PPT 一个大纲占位符对应多份文字")
            outline.entries[-1] = ppt.TextContent(_atom_text(entry))
    return slides


def _atom_text(atom):
    # MS-PPT TextBytesAtom drops the high byte of each UTF-16 code unit.
    encoding = "latin-1" if atom.type == ppt.RT_TEXT_BYTES_ATOM else "utf-16-le"
    text = atom.payload.decode(encoding)
    if "\x00" in text:
        raise InvalidPpt("PPT 正文包含无效的空字符")
    # python-pptx uses LF between paragraphs and VT for an explicit soft break.
    return text.replace("\r", "\n")


def _shape_text(shape, outline):
    textbox = next((c for c in _children(shape) if c.type == ppt.RT_OFFICEART_CLIENT_TEXTBOX), None)
    if textbox is None:
        return ""
    sources = [c for c in _children(textbox)
               if c.type in (ppt.RT_TEXT_CHARS_ATOM, ppt.RT_TEXT_BYTES_ATOM, ppt.RT_OUTLINE_TEXT_REF_ATOM)]
    if len(sources) > 1:
        raise InvalidPpt("PPT 文本框包含多份正文")
    for entry in sources:
        if entry.type in (ppt.RT_TEXT_CHARS_ATOM, ppt.RT_TEXT_BYTES_ATOM):
            text = _atom_text(entry)
            outline.inline[text] += 1
            return text
        if entry.type == ppt.RT_OUTLINE_TEXT_REF_ATOM:
            if len(entry.payload) != 4:
                raise InvalidPpt("PPT 文本占位符引用不完整")
            index = struct.unpack("<I", entry.payload)[0]
            if index >= len(outline.entries):
                raise InvalidPpt("PPT 文本占位符引用越界")
            outline.referenced.add(index)
            return outline.entries[index].text
    return ""


def _is_table(header):
    # MS-ODRAW tableProperties (927), fIsTable. Borders alone are not a table.
    return any(ppt._fopt_properties(prop).get(927, 0) & 1
               for prop in _children(header)
               if prop.type in (ppt.RT_OFFICEART_FOPT, 0xF121, ppt.RT_OFFICEART_TERTIARY_FOPT))


def _table_rows(shapes, outline):
    rows = {}
    columns = set()
    for shape in shapes:
        if shape.type != ppt.RT_OFFICEART_SP_CONTAINER:
            raise InvalidPpt("PPT 表格包含无法定位的子组")
        children = _children(shape)
        kind = next((c.instance for c in children if c.type == 0xF00A), None)
        if kind == 20:  # Line shapes draw the table borders.
            continue
        anchor = next((c for c in children if c.type == ppt.RT_OFFICEART_CHILD_ANCHOR), None)
        if kind != 1 or anchor is None or len(anchor.payload) != 16:
            raise InvalidPpt("PPT 表格单元格位置无效")
        left, top, right, bottom = struct.unpack("<iiii", anchor.payload)
        row = rows.setdefault(top, {})
        if right <= left or bottom <= top or left in row:
            raise InvalidPpt("PPT 表格单元格位置重复或无效")
        row[left] = _shape_text(shape, outline).strip()
        columns.add(left)
    ordered = sorted(columns)
    if len(ordered) * len(rows) > 100_000:
        raise InvalidPpt("PPT 表格超过解析上限")
    return [" | ".join(row.get(x, "") for x in ordered)
            for _, row in sorted(rows.items()) if any(row.values())]


def _drawing_blocks(drawing, outline):
    for shape in _children(drawing):
        if shape.type == ppt.RT_OFFICEART_SPGR_CONTAINER:
            members = _children(shape)
            if not members or members[0].type != ppt.RT_OFFICEART_SP_CONTAINER:
                raise InvalidPpt("PPT 绘图分组缺少组头")
            if _is_table(members[0]):
                yield from _table_rows(members[1:], outline)
            else:
                yield from _drawing_blocks(shape, outline)
        elif shape.type == ppt.RT_OFFICEART_SP_CONTAINER:
            if any(child.type == 0xF00A and child.instance == 0x4B for child in _children(shape)):
                # An OfficeArt picture frame may be the only record of a form.
                yield {"source": "ppt_picture"}
            text = _shape_text(shape, outline)
            if text.strip():
                yield text
        elif shape.type == 0xF002:  # OfficeArtDgContainer
            yield from _drawing_blocks(shape, outline)


def _slides(stream, current_user):
    document, mapping = _active_document(stream, current_user)
    pages = []
    seen_offsets = set()
    for ref, outline in _slide_outlines(document).items():
        offset = mapping.get(ref)
        if offset is None or offset in seen_offsets:
            raise InvalidPpt("PPT 活动幻灯片不存在或重复")
        seen_offsets.add(offset)
        slide = ppt._record_at(stream, offset, ppt.RT_SLIDE)
        blocks = [block for drawing in _children(slide) if drawing.type == 1036
                  for block in _drawing_blocks(drawing, outline)]
        blocks.extend(outline.remaining())
        pages.append(blocks)
    # ActiveX is a document-level object. Do not assign a fictitious slide
    # number to it or read a cached rendering as its saved state.
    if pages:
        for objects in _children(document):
            if objects.type == 0x0409:  # RT_ExternalObjectList
                pages[0].extend({"source": "ppt_activex"} for child in _children(objects)
                                if child.type == 0x0FEE)
    return pages


def read_ppt_slides(path):
    # Use the shared Word reader's root-relative CFB paths. ppt2pptx flattens
    # stream names, which can select an embedded presentation instead.
    file = CompoundFile.from_path(path)
    return _slides(file.open_stream("PowerPoint Document"), file.open_stream("Current User"))


if __name__ == "__main__":
    if len(sys.argv) != 3:
        sys.exit("用法：legacy_ppt.py input.ppt output.json")
    try:
        slides = read_ppt_slides(sys.argv[1])
    except (InvalidCompoundFile, InvalidPpt, UnicodeError, RecursionError) as exc:
        sys.exit(f"无法提取旧版 PPT：{exc}")
    Path(sys.argv[2]).write_text(json.dumps(slides, ensure_ascii=False), encoding="utf-8")
