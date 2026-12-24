"""Read one versioned parse request from stdin. Emit a manifest on stdout."""
from __future__ import annotations

import csv
import io
import json
import os
import re
import shutil
import subprocess
import sys
import tempfile
import zipfile
from contextlib import ExitStack, closing, redirect_stdout
from copy import copy
from html.parser import HTMLParser
from pathlib import Path, PurePosixPath

# -I omits the script directory. Load only helpers from this installation.
sys.path.insert(0, str(Path(__file__).resolve().parent))
import table_grid
from checkboxes import (Checkboxes, DISPLAY, UNKNOWN, W, detect_boxes, html_control, pdf_fields,
                        pdf_missing_fields, prepare_word)


class HTMLText(HTMLParser):
    def __init__(self, boxes):
        super().__init__()
        self.boxes = boxes
        self.parts = []
        self.hidden = 0
        self.active = None
        self.count = self.depth = 0

    def handle_starttag(self, tag, attrs):
        if tag in ("style", "script"):
            self.hidden += 1
        if self.hidden:
            return
        if tag == "table":
            self.depth += 1
            if not self.active:
                self.count += 1
                self.active = table_grid.HtmlTable(self.count)
                self.parts.append(self.active)
            else:
                self.active.issue = "含嵌套表格，需核实层级"
            return
        if self.active and tag == "tr":
            self.active.row()
        elif self.active and tag in ("td", "th"):
            self.active.cell(attrs)
        elif tag in ("p", "div", "tr", "br", "li"):
            self.handle_data("\n")
        self.handle_data(html_control(attrs, self.boxes))

    def handle_endtag(self, tag):
        if tag in ("style", "script"):
            self.hidden = max(0, self.hidden - 1)
        elif self.active and not self.hidden:
            if tag == "table":
                self.depth -= 1
                if not self.depth:
                    self.active = None
            elif tag in ("td", "th", "tr"):
                self.active.content = None

    def handle_data(self, text):
        if self.hidden or not text:
            return
        if self.active and self.active.content is not None:
            self.active.content.append(text)
        else:
            self.parts.append(text)

    def emit(self, parser, result):
        if self.active:
            self.active.issue = "表格末尾缺失"
        buf = []
        line = 0
        for item in self.parts + [None]:
            if isinstance(item, str):
                buf.append(item)
                continue
            for value in "".join(buf).splitlines():
                line += 1
                parser.segment(result, value, "text_line", "第 %d 行" % line, {"line": line})
            buf = []
            if item:
                item.emit_rows(parser, result)


def safe_relative(name):
    path = PurePosixPath(name)
    if not path.parts or len(path.name) > 255 or "\\" in name or path.is_absolute() or ".." in path.parts or re.match(r"^[A-Za-z]:", name) or any(ord(c) < 32 for c in name):
        raise ValueError("文件路径无效")
    return str(path)


def member_name(info):
    name = info.filename
    if name != info.orig_filename:
        raise ValueError("压缩成员路径被截断")
    if not info.flag_bits & 0x800 and name == info.orig_filename and not name.isascii():
        # zipfile reads unflagged header bytes as CP437. Some ZIP writers omit
        # the UTF-8 flag; GB18030 can also decode those bytes into the wrong text.
        raw = name.encode("cp437")
        for encoding in ("utf-8", "gb18030"):
            try:
                name = raw.decode(encoding)
                break
            except UnicodeDecodeError:
                continue
    return safe_relative(name)


def word_cells(table, row, boxes):
    from docx.table import _Cell
    from docx.text.paragraph import Paragraph

    column = row.grid_cols_before + 1
    # Use physical cells: row.cells would repeat the owner of a merged cell.
    for tc in row._tr.tc_lst:
        parts = []
        nested = False
        for block in _Cell(tc, table).iter_inner_content():
            if isinstance(block, Paragraph):
                parts.append(block.text)
            else:
                nested = True
                parts.extend(word_row_text(block, inner, boxes) for inner in block.rows)
        value = "\n".join(parts).strip()
        yield column, value, tc, nested
        column += tc.grid_span


def word_row_text(table, row, boxes=None):
    boxes = boxes or Checkboxes()
    cells = [(col, value) for col, value, _, _ in word_cells(table, row, boxes) if value]
    marked = any(boxes.pattern.search(value) for _, value in cells)
    return " | ".join(("第%d列 " % col if marked else "") + value for col, value in cells)


def additional_word_forms(word, boxes, font_resolver=None):
    """Controls in shapes, headers and footers are outside body.iter_inner_content."""
    from docx.text.paragraph import Paragraph
    from docx.table import Table

    roots = [("", word._element)]
    for part in word.part.package.parts:
        for prefix, kind in (("/word/header", "页眉"), ("/word/footer", "页脚")):
            if str(part.partname).startswith(prefix) and hasattr(part, "element"):
                prepare_word(part.element, boxes, font_resolver=font_resolver)
                roots.append((kind + str(part.partname)[len(prefix):].split(".")[0], part.element))
    for name, root in roots:
        blocks = [(name, root, True)] if name else []
        blocks.extend((name + "文本框 %d" % i, node, bool(name)) for i, node in enumerate(root.iter(W + "txbxContent"), 1))
        for label, container, boxes_only in blocks:
            for i, element in enumerate(container, 1):
                if element.tag == W + "p":
                    text = Paragraph(element, word).text
                    if text.strip() and (not boxes_only or boxes.pattern.search(text)):
                        yield "%s 第 %d 段" % (label, i), text
                elif element.tag == W + "tbl":
                    table = Table(element, word)
                    for j, row in enumerate(table.rows, 1):
                        text = word_row_text(table, row, boxes)
                        if text.strip() and (not boxes_only or boxes.pattern.search(text)):
                            yield "%s 表块 %d 第 %d 行" % (label, i, j), text


def pdf_visual_trigger(page):
    """A path or image can trigger a visual check, never certify a box."""
    import pypdfium2.raw as pdfium_c

    left, bottom, right, top = page.get_bbox()
    area = (right - left) * (top - bottom)
    vector = False
    for obj in page.get_objects(filter=[pdfium_c.FPDF_PAGEOBJ_IMAGE, pdfium_c.FPDF_PAGEOBJ_PATH], max_depth=1):
        x0, y0, x1, y1 = obj.get_pos()
        width = max(0, min(x1, right) - max(x0, left))
        height = max(0, min(y1, top) - max(y0, bottom))
        if obj.type == pdfium_c.FPDF_PAGEOBJ_IMAGE:
            if (area > 0 and width * height >= area / 16) or (5 <= width <= 26 and abs(width - height) < 1.2):
                return "large_image"
        elif 4 <= width <= 64 and abs(width - height) <= max(1.2, width / 6):
            vector = True
    return "vector_shape" if vector else ""


def pdf_visual_check(page):
    """A path or image can trigger a visual check, never certify a box."""
    return bool(pdf_visual_trigger(page))


class ParseLimit(ValueError):
    """A content limit is a final decision, not a reason to try another reader."""


OFFICE_PROFILE = """<?xml version="1.0" encoding="UTF-8"?>
<oor:items xmlns:oor="http://openoffice.org/2001/registry">
 <item oor:path="/org.openoffice.Office.Common/Security/Scripting">
  <prop oor:name="DisableMacrosExecution" oor:op="fuse"><value>true</value></prop>
  <prop oor:name="BlockUntrustedRefererLinks" oor:op="fuse"><value>true</value></prop>
 </item>
</oor:items>"""


def office_text(result):
    return any(s["text"].replace(DISPLAY[UNKNOWN], "").strip() for s in result["segments"])


def office_source(path, ext):
    # LibreOffice will happily import arbitrary bytes as plain text. A text
    # import of a damaged document must not become trusted audit evidence.
    with path.open("rb") as source:
        header = source.read(4096)
    if header.startswith(bytes.fromhex("D0CF11E0A1B11AE1")):
        return True
    if ext == ".xls" and header[:2] in (b"\x09\x00", b"\x09\x02", b"\x09\x04", b"\x09\x08"):
        return True  # Early Excel BIFF streams without the compound container.
    if header.startswith((b"\xff\xfe", b"\xfe\xff")):
        header = header.decode("utf-16", errors="ignore").encode("utf-8")
    if header.startswith(b"\xef\xbb\xbf"):
        header = header[3:]
    text = header.lstrip().lower()
    if ext == ".doc" and text.startswith(b"{\\rtf"):
        return True
    if ext in (".doc", ".xls") and text.startswith(b"<"):
        return bool(re.search(br"<(?:html|table|workbook|w:worddocument)\b", text))
    return False


class Parser:
    def __init__(self, request):
        self.out = Path(request["output_dir"]).resolve()
        self.out.mkdir(parents=True, exist_ok=True)
        limits = request["limits"]
        self.max_bytes = limits["file_bytes"]
        self.max_total = limits["expanded_bytes"]
        self.max_entries = limits["entries"]
        self.max_depth = limits["depth"]
        self.local_ocr = request.get("local_ocr", False)
        self.pdf_page = request.get("pdf_page", 0)
        self.pdf_pages = request.get("pdf_pages")
        self.requested_office_picture = request.get("office_picture", 0)
        self.byte_count = 0
        self.entries = 0
        self.member_paths = set()
        self.chars = 0
        self.image_bytes = 0
        self.files = []

    def selected_pages(self, count):
        pages = self.pdf_pages
        if self.pdf_page:
            if pages is not None:
                raise ValueError("不能同时指定单页和多页")
            pages = [self.pdf_page]
        if pages is None:
            return range(1, count + 1)
        if (not isinstance(pages, list) or not pages or len(pages) > count or
                any(type(n) is not int or not 1 <= n <= count for n in pages) or
                len(set(pages)) != len(pages)):
            raise ValueError("指定页码超出范围或重复")
        return sorted(pages)

    def segment(self, result, text, kind, label, meta, source="native"):
        text = str(text or "").strip()
        if not text:
            return
        if "table" not in meta:
            text = self.boxes.extract(text, label, meta, result["warnings"])
        self.chars += len(text)
        if self.chars > 8000000:
            raise ParseLimit("提取文本超出单任务限制")
        result["segments"].append(dict(id="s%d" % (len(result["segments"]) + 1), text=text, locator_type=kind, locator_label=label, locator_meta=meta, parse_source=source))

    def parse(self, path, name, archive="", blob="", depth=0, containers=()):
        previous = getattr(self, "boxes", None)
        self.boxes = Checkboxes()
        result = dict(name=name, archive_path=archive, blob=blob, status="parsed", pages=0, warnings=[], segments=[], images=[])
        if containers:
            result["container_blobs"] = containers
        self.files.append(result)
        try:
            if path.stat().st_size > self.max_bytes:
                raise ValueError("单个文件超出大小限制")
            ext = Path(name).suffix.lower()
            image_file = ext in (".png", ".jpg", ".jpeg", ".bmp", ".tiff", ".tif", ".webp")
            if self.requested_office_picture is None:
                self.requested_office_picture = 0
            if type(self.requested_office_picture) is not int or self.requested_office_picture < 0:
                raise ValueError("嵌入图片编号无效")
            if self.requested_office_picture and (self.pdf_page or self.pdf_pages is not None):
                raise ValueError("不能同时指定页面和嵌入图片")
            if self.requested_office_picture and ext not in (".docx", ".xlsx", ".pptx"):
                raise ValueError("嵌入图片预览仅适用于 DOCX/XLSX/PPTX")
            if self.pdf_page and ext != ".pdf":
                raise ValueError("单页识读仅适用于 PDF")
            if self.pdf_pages is not None and ext != ".pdf" and not image_file:
                raise ValueError("指定页面仅适用于 PDF 或图像")
            if ext == ".zip":
                self.archive(result, path, depth)
                result["status"] = "raw_only"
            elif ext in (".docx", ".xlsx", ".pptx"):
                self.office(result, path, ext)
            elif ext in (".doc", ".xls", ".ppt"):
                self.read_legacy(result, path, ext)
            elif ext == ".pdf":
                self.pdf(result, path)
            elif image_file:
                from PIL import Image
                with Image.open(path) as img:
                    result["pages"] = getattr(img, "n_frames", 1)
                    for number in self.selected_pages(result["pages"]):
                        img.seek(number - 1)
                        self.image(result, img, number)
            elif ext in (".txt", ".md", ".json", ".yaml", ".yml", ".csv", ".html", ".htm", ".log"):
                raw = path.read_bytes()
                try:
                    text = raw.decode("utf-8-sig")
                except UnicodeDecodeError:
                    text = raw.decode("gb18030")
                if ext in (".html", ".htm"):
                    parser = HTMLText(self.boxes)
                    parser.feed(text)
                    parser.close()
                    parser.emit(self, result)
                elif ext == ".csv":
                    for i, values in enumerate(csv.reader(io.StringIO(text)), 1):
                        self.row(result, "CSV", i, values)
                else:
                    for i, line in enumerate(text.splitlines(), 1):
                        self.segment(result, line, "text_line", "第 %d 行" % i, {"line": i})
            else:
                result["status"] = "raw_only"
            if result["status"] == "parsed":
                self.boxes.finish(result)
            if result["status"] == "parsed" and (result["warnings"] or not result["segments"]):
                result["status"] = "parsed_with_warning"
                if not result["warnings"]:
                    result["warnings"].append("未提取到可读文字")
        except Exception as exc:
            result["status"] = "failed"
            result["warnings"].append(str(exc)[:300])
        finally:
            self.boxes = previous
        return result

    def archive(self, result, path, depth):
        if depth >= self.max_depth:
            raise ValueError("压缩包嵌套层数超限")
        containers = (*result.get("container_blobs", ()), result["blob"])
        with zipfile.ZipFile(path) as archive:
            for info in archive.infolist():
                self.entries += 1
                if self.entries > self.max_entries or self.byte_count >= self.max_total:
                    raise ValueError("压缩包总条目或总容量超限")
                nested = "/".join(filter(None, [result["archive_path"], info.filename]))
                try:
                    name = member_name(info)
                    nested = "/".join(filter(None, [result["archive_path"], name]))
                    if info.is_dir() or "__MACOSX" in name.split("/") or Path(name).name.startswith((".DS_Store", "~$", "._")):
                        continue
                    if nested in self.member_paths:
                        raise ValueError("压缩包内文件路径重复，请先重命名")
                    self.member_paths.add(nested)
                    if info.file_size > self.max_bytes or self.byte_count + info.file_size > self.max_total:
                        raise ValueError("压缩成员超过大小限制")
                    blob = "member-%d" % self.entries
                    dest = self.out / blob
                    with archive.open(info) as src, dest.open("wb") as target:
                        size = 0
                        while True:
                            chunk = src.read(65536)
                            if not chunk:
                                break
                            size += len(chunk)
                            self.byte_count += len(chunk)
                            if self.byte_count > self.max_total or size > self.max_bytes:
                                raise ValueError("解压容量超限")
                            target.write(chunk)
                    self.parse(dest, Path(name).name, nested, blob, depth + 1, containers)
                except Exception as exc:
                    self.files.append(dict(name=Path(nested).name, archive_path=nested, blob="", container_blobs=containers, status="failed", pages=0, warnings=[str(exc)[:220]], segments=[], images=[]))

    def row(self, result, sheet, number, values, extra=None):
        from openpyxl.utils import get_column_letter
        extra = extra or {}
        pairs = values.items() if isinstance(values, dict) else enumerate(values, 1)
        data = {i: str(v) for i, v in pairs if v is not None and str(v).strip()}
        cols = sorted(set(data) | set(extra))
        if not cols:
            return
        entries = [(c, data.get(c, ""), extra.get(c, {})) for c in cols]
        span = "%s%d:%s%d" % (get_column_letter(cols[0]), number, get_column_letter(cols[-1]), number)
        width = max(c + more.get("colspan", 1) - 1 for c, _, more in entries)
        return table_grid.emit(self, result, entries, "xlsx_cell", sheet + "!" + span,
                               {"sheet": sheet, "range": span, "row": number}, "sheet:" + sheet, width,
                               lambda c: "%s%d " % (get_column_letter(c), number))

    def slide_shapes(self, result, shapes, number):
        def frame_text(frame):
            for paragraph in frame.paragraphs:
                for run in paragraph.runs:
                    value = self.boxes.symbol_text(run.text, run.font.name)
                    if run.text != value:
                        run.text = value
            return frame.text  # Includes fields and soft breaks outside the runs.

        for shape in shapes:
            if hasattr(shape, "shapes"):
                self.slide_shapes(result, shape.shapes, number)
            if shape.has_text_frame:
                self.segment(result, frame_text(shape.text_frame), "ppt_slide", "幻灯片 %d" % number, {"slide": number})
            if shape.has_table:
                for index, row in enumerate(shape.table.rows, 1):
                    items = [(j, frame_text(c.text_frame), table_grid.span(c.span_height, c.span_width))
                             for j, c in enumerate(row.cells, 1) if not c.is_spanned]
                    table_grid.emit(self, result, items, "ppt_slide", "幻灯片 %d 表 %d 第 %d 行" %
                                    (number, shape.shape_id, index), {"slide": number, "row": index},
                                    "slide:%d:%d" % (number, shape.shape_id), len(row.cells))

    def office(self, result, path, ext):
        from office_forms import ExcelForms, WordFontResolver, office_pictures

        word_fonts = None
        with zipfile.ZipFile(path) as zf:
            items = zf.infolist()
            if len(items) > 12000 or sum(i.file_size for i in items) > self.max_total:
                raise ParseLimit("Office 内部解包超限")
            if self.requested_office_picture:
                found = False
                for number, (part, label) in enumerate(office_pictures(zf, ext), 1):
                    if number != self.requested_office_picture:
                        continue
                    found = True
                    self.office_picture(result, zf, part, number, label, strict=True)
                    break
                if not found:
                    raise ValueError("指定嵌入图片超出范围")
                return
            if ext == ".xlsx":
                forms = ExcelForms(zf, self.boxes)
            elif ext == ".docx":
                word_fonts = WordFontResolver.from_package(zf)
            for number, (part, label) in enumerate(office_pictures(zf, ext), 1):
                self.office_picture(result, zf, part, number, label)
            for part in items:
                if part.filename.startswith("ppt/activeX/") and part.filename.endswith(".xml"):
                    self.segment(result, self.boxes.mark(UNKNOWN, "ppt_activex"), "ppt_slide", "演示文稿控件", {})
        if ext == ".docx":
            from docx import Document
            from docx.text.paragraph import Paragraph
            word = Document(path)
            prepare_word(word._element, self.boxes, font_resolver=word_fonts)
            for i, block in enumerate(word.iter_inner_content(), 1):
                if isinstance(block, Paragraph):
                    self.segment(result, block.text, "docx_paragraph", "第 %d 段" % i, {"block": i})
                else:
                    rows, width, issue = table_grid.word_rows(block, self.boxes, word_cells)
                    for j, cells in rows:
                        table_grid.emit(self, result, cells, "docx_paragraph", "表块 %d 第 %d 行" % (i, j),
                                        {"block": i, "row": j}, "word:%d" % i, width,
                                        lambda col: "第%d列 " % col, issue)
            for label, text in additional_word_forms(word, self.boxes, font_resolver=word_fonts):
                self.segment(result, text, "docx_paragraph", label, {"location": label})
        elif ext == ".xlsx":
            from openpyxl import load_workbook
            with path.open("rb") as raw, path.open("rb") as formulas, closing(load_workbook(raw, read_only=True, data_only=True)) as book, closing(load_workbook(formulas, read_only=True)) as original:
                for sheet in book:
                    start = len(result["segments"])
                    omitted = []
                    for i, (row, defs) in enumerate(zip(sheet.values, original[sheet.title].iter_rows()), 1):
                        if any(v is None and getattr(c, "data_type", "") == "f" for v, c in zip(row, defs)) and len(result["warnings"]) < 100:
                            result["warnings"].append("%s 第 %d 行公式缺缓存值" % (sheet.title, i))
                        extra = forms.spans[sheet.title].get(i, {})
                        for col, (v, c) in enumerate(zip(row, defs), 1):
                            if type(v) in (int, float) and table_grid.percentage_format(c.number_format):
                                extra.setdefault(col, {})["percent"] = True
                            if getattr(c, "data_type", "") == "f":
                                extra.setdefault(col, {}).update(table_grid.formula_metadata(c.value, v is None))
                        written = self.row(result, sheet.title, i, forms.cells(sheet.title, i, row, defs), extra)
                        if not written and any(v.get("uncached") for v in extra.values()):
                            omitted.append(i)
                    for number, values in sorted(forms.rows.pop(sheet.title, {}).items()):
                        self.row(result, sheet.title, number, values)
                    if omitted and start < len(result["segments"]):
                        grid = result["segments"][start]["locator_meta"]["table"]
                        grid["issue"] = "第 %d 行等 %d 行公式缺缓存，无法取得原始值" % (omitted[0], len(omitted))
                for name, mark in forms.unplaced:
                    self.segment(result, mark, "xlsx_cell", name, {"sheet": name})
        else:
            from pptx import Presentation
            for i, slide in enumerate(Presentation(str(path)).slides, 1):
                result["pages"] = max(i, result["pages"])
                self.slide_shapes(result, slide.shapes, i)

    def office_picture(self, result, package, part, number, label, strict=False):
        from PIL import Image
        from office_forms import vector_format_info

        location = "嵌入图片 %d" % number + ("（%s）" % label if label else "")
        if part is None:
            if strict:
                raise ValueError(location + "为外链或引用缺失，无法预览")
            # Keep the existing safety signal for external or missing references.
            # Never dereference a relationship outside this Office package.
            self.segment(result, self.boxes.mark(UNKNOWN, "office_picture"), "image", location, {})
            result["warnings"].append(location + "为外链或引用缺失，未读取图片内容，请核对原件。")
            return
        vector = vector_format_info(part.filename)
        if vector is not None:
            fmt, reason_code, reason = vector
            if strict:
                raise ValueError(location + "无法解码（%s）" % reason)
            result.setdefault("image_gaps", []).append({
                "figure_index": number,
                "locator_label": location,
                "media_part": part.filename,
                "format": fmt,
                "state": UNKNOWN,
                "reason_code": reason_code,
                "reason": reason,
                "remediation": "请下载原件核对，或在 Office 中将矢量图转为 PNG/JPG 或导出为 PDF 后重新上传解析。",
            })
            result["warnings"].append(
                location + "无法解码（%s），请核对原件或将矢量图转为 PNG/JPG 或导出 PDF 后重新解析。" % reason
            )
            return
        # The offline runtime ships a subset of Pillow's plugins. Asking
        # it to try a missing decoder can abort even a valid PNG.
        available = set(Image.registered_extensions().values())
        formats = [fmt for fmt in ("BMP", "JPEG", "PNG", "TIFF", "WEBP", "GIF") if fmt in available]
        try:
            with package.open(part) as stream, Image.open(stream, formats=formats) as picture:
                if getattr(picture, "n_frames", 1) != 1 or min(picture.size) < 4:
                    raise OSError("图片无法完整识读")
                self.image(result, picture, number, location=location,
                           extra={"figure_index": number, "media_part": part.filename})
        except (OSError, Image.DecompressionBombError):
            if strict:
                raise ValueError(location + "无法解码或不支持预览")
            # An unreadable local image has no detected control or position.
            ext = Path(part.filename).suffix.lower().lstrip(".") or "unknown"
            result.setdefault("image_gaps", []).append({
                "figure_index": number,
                "locator_label": location,
                "media_part": part.filename,
                "format": ext,
                "state": UNKNOWN,
                "reason_code": "undecodable_image",
                "reason": "嵌入图片无法解码或完整识读",
                "remediation": "请下载原件核对，或将嵌入图片重新保存为 PNG/JPG 或导出为 PDF 后重新上传解析。",
            })
            result["warnings"].append(location + "无法解码或完整识读，请核对原件。")

    def legacy_excel(self, result, path):
        import xlrd
        from office_forms import legacy_excel_controls, merge_legacy_row
        controls = legacy_excel_controls(path, self.boxes)
        book = xlrd.open_workbook(str(path), on_demand=True, formatting_info=True, logfile=sys.stdout)
        try:
            for sheet in book.sheets():
                merged = {}
                for first, last, col, end in sheet.merged_cells:
                    merged.setdefault(first + 1, {})[col + 1] = table_grid.span(last-first, end-col)
                for row in range(sheet.nrows):
                    values = sheet.row_values(row)
                    for column, value in enumerate(values):
                        if isinstance(value, str) and value:
                            style = book.xf_list[sheet.cell_xf_index(row, column)]
                            values[column] = self.boxes.symbol_text(value, book.font_list[style.font_index].name)
                    self.row(result, sheet.name, row + 1, merge_legacy_row(sheet.name, row + 1, values, controls), merged.get(row + 1))
            for (sheet, row), values in sorted(controls.items()):
                self.row(result, sheet, row, values)
        finally:
            book.release_resources()

    def legacy(self, result, path, ext):
        if ext == ".xls":
            self.legacy_excel(result, path)
            return
        if sys.version_info < (3, 10):
            # Only the older host installations need a separate Word reader.
            if ext == ".doc" and shutil.which("antiword"):
                proc = subprocess.run(["antiword", str(path)], capture_output=True, timeout=45, check=True)
                for i, line in enumerate(proc.stdout.decode("utf-8", "replace").splitlines(), 1):
                    self.segment(result, line, "text_line", "第 %d 行" % i, {"line": i})
                result["warnings"].append("旧版 Word 仅提取文字，复选框待核，请另存为 DOCX 后重新解析")
            else:
                result["status"] = "raw_only"
            return

        helper = Path(__file__).with_name("legacy_doc.py" if ext == ".doc" else "legacy_ppt.py")
        with tempfile.TemporaryDirectory(dir=str(self.out)) as tmp:
            output = Path(tmp) / ("result.docx" if ext == ".doc" else "slides.json")
            try:
                proc = subprocess.run([sys.executable, "-I", "-B", "-X", "utf8", str(helper), str(path), str(output)],
                                      stdin=subprocess.DEVNULL, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
                                      timeout=60)
            except subprocess.TimeoutExpired as exc:
                raise ValueError("旧版 Office 文件解析超时") from exc
            if proc.returncode:
                raise ValueError("旧版 Office 文件无法完整解析，请核对原件或另存为新版格式")
            if output.stat().st_size > self.max_total:
                raise ParseLimit("旧版 Office 解析结果超出容量限制")
            if ext == ".doc":
                self.office(result, output, ".docx")
                return
            slides = json.loads(output.read_text(encoding="utf-8"))
            result["pages"] = len(slides)
            for number, blocks in enumerate(slides, 1):
                for text in blocks:
                    if isinstance(text, dict):
                        if text.get("source") == "ppt_activex":
                            self.boxes.mark(UNKNOWN, "ppt_activex")
                            continue
                        text = self.boxes.mark(UNKNOWN, "ppt_picture")
                    self.segment(result, text, "ppt_slide", "幻灯片 %d" % number, {"slide": number})

    def read_legacy(self, result, path, ext):
        # Neither a partial first read nor a failed conversion may contribute
        # text, image bytes or pending controls to the accepted document.
        before = self.chars, self.image_bytes
        try:
            # Some BIFF readers print notices for damaged workbooks. Reserve
            # stdout for the single JSON manifest expected by the caller.
            with open(os.devnull, "w") as sink, redirect_stdout(sink):
                self.legacy(result, path, ext)
        except (ParseLimit, MemoryError):
            raise
        except Exception:
            self.discard_images(result)
            result.pop("image_gaps", None)
            result.update(status="failed", segments=[], images=[], warnings=[], pages=0)
            self.chars, self.image_bytes = before
            self.boxes = Checkboxes()
            trigger = "原解析失败"
        else:
            if office_text(result):
                return
            trigger = "原读取器不可用" if result["status"] == "raw_only" else "原解析未取得正文"

        reader = copy(self)
        reader.chars, reader.image_bytes = before
        reader.boxes = Checkboxes()
        candidate = dict(status="parsed", segments=[], images=[], warnings=[], pages=0)
        try:
            outcome = reader.convert_office(candidate, path, ext)
        except subprocess.TimeoutExpired:
            outcome = "LibreOffice 转换超时"
        except ParseLimit:
            outcome = "LibreOffice 转换结果超出限制"
        except MemoryError:
            raise
        except Exception:
            outcome = "LibreOffice 转换失败"

        has_text = office_text(candidate)
        if not outcome and (has_text or candidate["images"]):
            # Recovery must not silently drop an original image or turn an
            # unlocatable form control into a confirmed absence of checkboxes.
            if result["images"] and not candidate["images"]:
                candidate["images"] = result["images"]
                reader.image_bytes = self.image_bytes
                candidate["warnings"].extend(w for w in result["warnings"] if "需要视觉模型" in w)
            else:
                self.discard_images(result)
            for _ in range(len(self.boxes.pending) - len(reader.boxes.pending)):
                reader.boxes.mark(UNKNOWN, "legacy_unlocated")
            if not candidate["images"] and any(DISPLAY[UNKNOWN] in s["text"] for s in result["segments"]):
                candidate["warnings"].append("复选框待核，原文件含未能识读的控件或图片，请核对原件")
            self.chars, self.image_bytes, self.boxes = reader.chars, reader.image_bytes, reader.boxes
            result.update(candidate)
            outcome = ("已用 LibreOffice 转换并读取正文，请核对版式和勾选项" if has_text
                       else "LibreOffice 转换后需要识读图片")
        else:
            reader.discard_images(candidate)
            outcome = outcome or "LibreOffice 转换后仍无可读正文"
        result["warnings"].append("旧版 Office %s，%s。" % (trigger, outcome))

    def discard_images(self, result):
        for image in result["images"]:
            (self.out / image["blob"]).unlink(missing_ok=True)

    def convert_office(self, result, path, ext):
        configured = os.getenv("AUDIT_LIBREOFFICE", "").strip()
        if configured:
            office = shutil.which(configured) if os.path.isabs(configured) else None
        else:
            office = shutil.which("libreoffice") or shutil.which("soffice")
        if not office:
            return "未找到可执行的 LibreOffice"
        if not office_source(path, ext):
            return "文件格式无法确认，未使用 LibreOffice 转换"

        newext = {".doc": "docx", ".xls": "xlsx", ".ppt": "pptx"}[ext]
        with tempfile.TemporaryDirectory(dir=str(self.out)) as folder:
            tmp = Path(folder)
            source = tmp / ("source" + ext)
            shutil.copyfile(path, source)
            profile = tmp / "profile"
            (profile / "user").mkdir(parents=True)
            (profile / "user" / "registrymodifications.xcu").write_text(OFFICE_PROFILE, encoding="utf-8")
            proc = subprocess.run(
                [office, "-env:UserInstallation=" + profile.as_uri(), "--headless", "--norestore",
                 "--convert-to", newext, "--outdir", folder, str(source)],
                cwd=folder, stdin=subprocess.DEVNULL, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
                env={"HOME": folder, "TMPDIR": folder, "PATH": os.environ.get("PATH", os.defpath),
                     "LANG": "C.UTF-8"}, timeout=60)
            output = source.with_suffix("." + newext)
            if proc.returncode or output.is_symlink() or not output.is_file() or not output.stat().st_size:
                return "LibreOffice 未生成有效文件"
            if output.stat().st_size > self.max_total:
                raise ParseLimit("旧版 Office 转换结果超出容量限制")
            self.office(result, output, "." + newext)
        return None

    def pdf(self, result, path):
        if self.pdf_page or self.pdf_pages is not None:
            import pypdfium2 as pdfium
            with closing(pdfium.PdfDocument(str(path))) as pdf:
                result["pages"] = len(pdf)
                for number in self.selected_pages(result["pages"]):
                    self.pdf_image(result, pdf, number, False)
            return
        from pypdf import PdfReader
        reader = PdfReader(str(path))
        if reader.is_encrypted and not reader.decrypt(""):
            raise ValueError("PDF 已加密")
        result["pages"] = len(reader.pages)
        try:
            if pdf_missing_fields(reader.trailer["/Root"], reader.pages):
                self.segment(result, self.boxes.mark(UNKNOWN, "pdf_form"), "pdf_page", "未定位 PDF 表单", {})
        except Exception:
            result["warnings"].append("PDF 表单复选框待核，表单目录无法解析")
        with ExitStack() as resources:
            pdf = None
            for i, page in enumerate(reader.pages, 1):
                try:
                    text = (page.extract_text() or "").strip()
                    fields, ink = pdf_fields(page, self.boxes)
                    if fields:
                        text = "\n".join([text, *fields]).strip()
                    before = len(result["segments"])
                    self.segment(result, text, "pdf_page", "第 %d 页" % i, {"page": i})
                    native_seg = result["segments"][-1] if len(result["segments"]) > before else None
                    if pdf is None:
                        import pypdfium2 as pdfium
                        pdf = resources.enter_context(closing(pdfium.PdfDocument(str(path))))
                    self.pdf_image(result, pdf, i, bool(native_seg) and not ink,
                                   native_seg=native_seg, ink=ink)
                except Exception as exc:
                    result["warnings"].append("第 %d 页解析异常：%s" % (i, str(exc)[:120]))

    def pdf_image(self, result, pdf, number, has_text, native_seg=None, ink=False):
        with closing(pdf[number - 1]) as page:
            if has_text:
                trigger = pdf_visual_trigger(page)
                if not trigger:
                    return
            elif native_seg is not None and ink:
                trigger = "ink_annot"
            else:
                trigger = "scan"
            meta = {
                "hybrid_page": native_seg is not None,
                "native_segment_id": native_seg["id"] if native_seg is not None else "",
                "native_checkbox_count": len(native_seg["locator_meta"].get("checkboxes", [])) if native_seg is not None else 0,
                "visual_trigger": trigger,
            }
            width, height = page.get_size()
            with closing(page.render(scale=min(2.0, 2000 / max(width, height, 1)), draw_annots=True)) as bitmap:
                self.image(result, bitmap.to_pil(), number, extra=meta)

    def image(self, result, image, page, location="", extra=None):
        if image.width * image.height > 40000000:
            raise ParseLimit("图像像素超限")
        image = image.convert("RGB")
        image.thumbnail((2000, 2000))
        with tempfile.NamedTemporaryFile(suffix=".png", dir=str(self.out), delete=False) as f:
            image.save(f, format="PNG")
            self.image_bytes += f.tell()
            if self.image_bytes > self.max_total:
                raise ParseLimit("扫描页渲染超限")
            name = Path(f.name).name
        label = location or "第 %d 页" % page
        entry = {"page": page, "blob": name, "locator_label": label,
                 **detect_boxes(image, embedded=bool(location))}
        if extra:
            entry.update(extra)
        result["images"].append(entry)
        if self.local_ocr and not self.requested_office_picture and shutil.which("tesseract"):
            proc = subprocess.run(["tesseract", str(self.out / name), "stdout", "-l", os.environ.get("AUDIT_OCR_LANG", "chi_sim+eng")], capture_output=True, timeout=30)
            text = proc.stdout.decode("utf-8", "replace")
            self.segment(result, text, "ocr_page", label + "（OCR）", {} if location else {"page": page}, "ocr")
            if text.strip():
                return
        result["warnings"].append(label + "需要视觉模型或 OCR 识读")


def main():
    request = json.load(sys.stdin)
    if request.get("version") != 1:
        raise ValueError("不支持的解析协议版本")
    if sys.platform.startswith("linux"):
        import resource
        for resource_type, ceiling in ((resource.RLIMIT_AS, 1536 * 1024 ** 2), (resource.RLIMIT_FSIZE, max(request["limits"]["file_bytes"], 32 * 1024 ** 2))):
            soft, hard = resource.getrlimit(resource_type)
            choices = [v for v in (ceiling, soft, hard) if v != resource.RLIM_INFINITY]
            resource.setrlimit(resource_type, (min(choices), hard))
    parser = Parser(request)
    parser.parse(Path(request["path"]), request["name"])
    json.dump({"version": 1, "files": parser.files}, sys.stdout, ensure_ascii=False)


if __name__ == "__main__":
    try:
        main()
    except Exception as error:
        print(str(error)[:300], file=sys.stderr)
        sys.exit(1)

