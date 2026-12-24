"""Convert a binary Word main story for extraction, retaining evidence block numbering."""
import re
import struct
import sys
from collections import defaultdict
from pathlib import Path

from doc2docx import convert
from doc2docx.converter import _load_word_parts
from doc2docx.msdoc.formatting import read_formatting
from doc2docx.msdoc.pieces import read_piece_table
from docx import Document
from docx.oxml import OxmlElement
from docx.oxml.ns import qn
from docx.text.paragraph import Paragraph


def binary_checkbox(data, offset):
    # MS-DOC NilPICFAndBinData + FFData. Only use the CP-linked record,
    # never infer order from possibly obsolete records in the Data stream.
    if not data or offset is None or offset < 0 or offset + 78 > len(data):
        return None
    size, header = struct.unpack_from("<IH", data, offset)
    version, bits = struct.unpack_from("<IH", data, offset + 68)
    if size < 78 or offset + size > len(data) or header != 68 or version != 0xFFFFFFFF or bits & 3 != 1:
        return None
    result = (bits >> 2) & 31
    return result if result in (0, 1) else None


def add_field(paragraph, state):
    run = paragraph.add_run()._r
    start = OxmlElement("w:fldChar")
    start.set(qn("w:fldCharType"), "begin")
    props = OxmlElement("w:ffData")
    box = OxmlElement("w:checkBox")
    if state is not None:
        checked = OxmlElement("w:checked")
        checked.set(qn("w:val"), str(state))
        box.append(checked)
    props.append(box)
    start.append(props)
    run.append(start)
    end = OxmlElement("w:fldChar")
    end.set(qn("w:fldCharType"), "end")
    run.append(end)


def restore_form_fields(source, document, report):
    count = sum(d.details.get("field_types", {}).get("FORMCHECKBOX", 0)
                for d in report.diagnostics if d.code == "FIELDS_FLATTENED")
    if not count:
        return
    _, word, fib, table, data = _load_word_parts(source, limits=None, password=None)
    pieces = read_piece_table(table, word, fc_clx=fib.clx.fc, lcb_clx=fib.clx.lcb, report=report)
    ch, pa = fib.plcf_bte_chpx, fib.plcf_bte_papx
    formatting = read_formatting(table, word, pieces, fc_plcf_bte_chpx=ch.fc, lcb_plcf_bte_chpx=ch.lcb,
                                 fc_plcf_bte_papx=pa.fc, lcb_plcf_bte_papx=pa.lcb, report=report, data_stream=data)
    story = pieces.extract(0, fib.ccp_text, report, story="main")
    field = re.compile(r"\x13\s*FORMCHECKBOX\b[^\x13-\x15]*(?:\x14[^\x13-\x15]*)?\x15", re.I)
    # Require an exact paragraph match, including the occurrence count, before
    # inserting anything into the transient DOCX produced by the converter.
    by_text = defaultdict(list)
    cp = 0
    for line in re.split(r"[\r\x07]", story):
        parts, states, end = [], [], 0
        for match in field.finditer(line):
            parts.append(line[end:match.start()])
            pic = line.find("\x01", match.start(), match.end())
            offset = None
            if pic != -1:
                pos = cp + len(line[:pic].encode("utf-16-le")) // 2
                offset = formatting.character_properties_at(pos).picture_location
            states.append(binary_checkbox(data, offset))
            end = match.end()
        parts.append(line[end:])
        by_text["".join(parts)].append((parts, states))
        cp += len(line.encode("utf-16-le")) // 2 + 1
    targets = defaultdict(list)
    for p in document._element.iter(qn("w:p")):
        paragraph = Paragraph(p, document)
        targets[paragraph.text].append(paragraph)
    for text, entries in by_text.items():
        if len(entries) != len(targets[text]):
            continue
        for (parts, states), paragraph in zip(entries, targets[text]):
            if not states or any(r.font.name and "wingdings" in r.font.name.lower() for r in paragraph.runs):
                continue
            paragraph.clear()
            paragraph.add_run(parts[0])
            for state, tail in zip(states, parts[1:]):
                add_field(paragraph, state)
                paragraph.add_run(tail)
                count -= 1
    if count > 0:
        missing = document.add_paragraph("旧版 Word 无法定位的表单控件 ")
        for _ in range(count):
            add_field(missing, None)


def cached_toc_entries(story):
    """Yield whole-paragraph generated TOCs, reading only the displayed parts of nested fields."""
    field_tokens = re.compile(r"[\x13-\x15]|[^\x13-\x15]+")
    toc_start = re.compile(r"(?:^|(?<=[\r\f]))\x13\s*TOC\b[^\x13-\x15]*\x14", re.I)
    offset = 0
    while start := toc_start.search(story, offset):
        parts = []
        nested_results = []
        offset = start.end()
        for token in field_tokens.finditer(story, offset):
            offset = token.end()
            value = token.group()
            if value == "\x13":  # Field instructions are hidden until their separator.
                if len(nested_results) >= 64:
                    break
                nested_results.append(False)
            elif value == "\x14":
                if not nested_results:
                    break
                nested_results[-1] = True
            elif value == "\x15":
                if nested_results:
                    nested_results.pop()
                else:
                    if token.end() == len(story) or story[token.end()] in "\r\f":
                        lines = "".join(parts).rstrip("\r").split("\r")
                        if lines and all(line.strip() for line in lines):
                            yield [line.strip() for line in lines]
                    break
            elif all(nested_results):
                parts.append(value)


def source_tocs(source, report):
    if not any(d.code == "FIELDS_FLATTENED" and d.details.get("field_types", {}).get("TOC")
               for d in report.diagnostics):
        return ()
    # msdoc2docx flattens the cached hyperlinks into ordinary paragraphs. Check their
    # complete text against the original TOC field before omitting its generated entries.
    _, word, fib, table, _ = _load_word_parts(source, limits=None, password=None)
    pieces = read_piece_table(table, word, fc_clx=fib.clx.fc, lcb_clx=fib.clx.lcb, report=report)
    story = pieces.extract(0, fib.ccp_text, report, story="main")
    return cached_toc_entries(story)


def omit_automatic_tocs(document, groups):
    if not groups:
        return
    blocks = list(document.iter_inner_content())
    texts = [block.text.strip() if isinstance(block, Paragraph) else None for block in blocks]
    for entries in groups:
        starts = [i for i, text in enumerate(texts)
                  if text == entries[0] and texts[i:i + len(entries)] == entries]
        if len(starts) != 1:
            continue
        start = starts[0]
        group = blocks[start:start + len(entries)]
        if all(re.fullmatch(r"TOC [1-9]", p.style.name, re.I) for p in group):
            for paragraph in group:
                element = paragraph._p
                element.getparent().remove(element)
            texts[start:start + len(entries)] = [None] * len(entries)


def normalize_breaks(document):
    for paragraph in document.paragraphs:
        node = paragraph._p
        previous = node.getprevious()
        next_section = node.xpath("w:pPr/w:sectPr[w:type[@w:val='nextPage']]")
        if (next_section and all(el.tag == qn("w:pPr") for el in node)
                and not node.xpath("w:pPr/w:numPr|w:pPr/w:pageBreakBefore")
                and previous is not None and previous.tag == qn("w:p")
                and all(el.tag == qn("w:pPr") for el in previous)
                and not previous.xpath("w:pPr/w:sectPr|w:pPr/w:numPr|w:pPr/w:pageBreakBefore")):
            # A standalone next-section marker can attach to the preceding empty paragraph.
            previous.get_or_add_pPr().append(next_section[0])
            node.getparent().remove(node)
        elif paragraph.text.strip() and node.xpath("w:r[last()]/*[last()][self::w:br[@w:type='page']]"):
            # A trailing page break ends the text and leaves an empty paragraph on the next page.
            following = node.getnext()
            if following is not None and (following.tag == qn("w:tbl") or
                    (following.tag == qn("w:p") and following.xpath("w:r/w:t"))):
                node.addnext(OxmlElement("w:p"))


def convert_word(source, target):
    result = convert(source, target)
    document = Document(target)
    restore_form_fields(source, document, result.report)
    normalize_breaks(document)
    omit_automatic_tocs(document, source_tocs(source, result.report))
    document.save(target)


if __name__ == "__main__":
    convert_word(Path(sys.argv[1]), Path(sys.argv[2]))
