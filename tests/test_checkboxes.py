"""Synthetic input only. Verify actual file parsing and the location sent to reviewers."""
import io
import json
import shutil
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest
from zipfile import ZipFile

from docx import Document
from docx.oxml import parse_xml
from docx.oxml.ns import nsdecls

CLI = Path(__file__).resolve().parents[1] / "parser-py" / "parser_cli.py"


def box(p, kind, checked):
    mark = "☑" if checked else "☐"
    attrs = nsdecls("w", "w14")
    if kind == "unicode":
        p.add_run(mark)
    elif kind == "sdt":
        p._p.append(parse_xml(
            f'<w:sdt {attrs}><w:sdtPr><w14:checkbox><w14:checked w14:val="{int(checked)}"/>'
            '<w14:checkedState w14:val="2611" w14:font="Segoe UI Symbol"/>'
            '<w14:uncheckedState w14:val="2610" w14:font="Segoe UI Symbol"/>'
            f'</w14:checkbox></w:sdtPr><w:sdtContent><w:r><w:t>{mark}</w:t></w:r></w:sdtContent></w:sdt>'))
    elif kind == "legacy":
        p._p.append(parse_xml(
            f'<w:r {attrs}><w:fldChar w:fldCharType="begin"><w:ffData><w:name w:val="Check1"/><w:enabled/>'
            f'<w:checkBox><w:sizeAuto/><w:default w:val="0"/><w:checked w:val="{int(checked)}"/>'
            '</w:checkBox></w:ffData></w:fldChar></w:r>'))
        p._p.append(parse_xml(
            f'<w:r {attrs}><w:instrText xml:space="preserve"> FORMCHECKBOX </w:instrText></w:r>'))
        p._p.append(parse_xml(f'<w:r {attrs}><w:fldChar w:fldCharType="end"/></w:r>'))
    elif kind == "symbol":
        code = "F0FE" if checked else "F0A8"
        p._p.append(parse_xml(f'<w:r {attrs}><w:sym w:font="Wingdings" w:char="{code}"/></w:r>'))
    else:
        raise ValueError(kind)


def generate(kind, state):
    doc = Document()
    doc.add_paragraph("服务器巡检单")
    table = doc.add_table(rows=2, cols=2)
    rows = [("执行情况", "已巡检", "未巡检"), ("巡检结果", "正常", "异常")]
    for i, (label, a, b) in enumerate(rows):
        table.cell(i, 0).text = label
        p = table.cell(i, 1).paragraphs[0]
        box(p, kind, state[i] == 1)
        p.add_run(a + "  ")
        box(p, kind, state[i] == 2)
        p.add_run(b)
    return doc


def controls(doc):
    return [b for s in doc["segments"] for b in s["locator_meta"].get("checkboxes", [])]


def text(doc):
    return "\n".join(s["text"] for s in doc["segments"])


class Checkboxes(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name)

    def parse(self, path):
        limits = dict(file_bytes=8000000, expanded_bytes=48000000, entries=32, depth=4)
        req = dict(version=1, path=str(path), name=path.name, output_dir=str(self.root / "out"), limits=limits)
        proc = subprocess.run([sys.executable, "-I", "-B", str(CLI)], input=json.dumps(req),
                              capture_output=True, text=True, check=True)
        doc = json.loads(proc.stdout)["files"][-1]
        self.assertNotEqual(doc["status"], "failed", doc["warnings"])
        return doc

    def word(self, doc):
        path = self.root / "sample.docx"
        doc.save(path)
        return self.parse(path)

    def test_word_real_controls_distinguish_states(self):
        for kind in ("sdt", "legacy", "symbol", "unicode"):
            with self.subTest(kind=kind):
                variants = [self.word(generate(kind, state)) for state in ((1, 1), (1, 2), (2, 0), (0, 0))]
                self.assertEqual(len(set(map(text, variants))), 4)
                for v in variants:
                    self.assertEqual(v["status"], "parsed", v["warnings"])
                    self.assertEqual(len(controls(v)), 4)
                    self.assertEqual(v["checkbox_review"]["unknown"], 0)
                    for seg in v["segments"]:
                        for b in seg["locator_meta"].get("checkboxes", []):
                            self.assertEqual(seg["text"][b["offset"]], "☑" if b["state"] == "checked" else "☐")
                self.assertIn("☑已巡检  ☐未巡检", text(variants[0]))
                self.assertIn("☐正常  ☑异常", text(variants[1]))
                self.assertIn("☐已巡检  ☑未巡检", text(variants[2]))
                self.assertEqual(variants[3]["checkbox_review"]["unchecked"], 4)

    def test_header_footer_and_text_box(self):
        doc = Document()
        p = doc.sections[0].header.paragraphs[0]
        box(p, "sdt", False)
        p.add_run("未执行")
        doc.sections[0].footer.paragraphs[0].text = "☑确认"
        p = doc.add_paragraph("执行记录")
        p._p.append(parse_xml(
            f'<w:r {nsdecls("w")} xmlns:v="urn:schemas-microsoft-com:vml"><w:pict><v:shape>'
            '<v:textbox><w:txbxContent><w:p><w:r><w:sym w:font="Wingdings" w:char="F0FE"/>'
            '<w:t>巡检正常</w:t></w:r></w:p></w:txbxContent></v:textbox></v:shape></w:pict></w:r>'))
        data = self.word(doc)
        self.assertEqual(data["status"], "parsed")
        self.assertEqual(len(controls(data)), 3)
        for key, value in [("页眉", "☐未执行"), ("页脚", "☑确认"), ("文本框", "☑巡检正常")]:
            matches = [s["text"] for s in data["segments"] if key in s["locator_label"]]
            self.assertEqual(matches, [value])

    def test_legacy_field_does_not_double_count_or_trust_a_conflicting_cache(self):
        doc = Document()
        for cached in ("☑", "☐"):
            p = doc.add_paragraph("执行 ")
            box(p, "legacy", True)
            p._p[-1].addprevious(parse_xml(
                f'<w:r {nsdecls("w")}><w:fldChar w:fldCharType="separate"/><w:t>{cached}</w:t></w:r>'))
            p.add_run("已巡检")
        data = self.word(doc)
        self.assertEqual(data["status"], "parsed_with_warning")
        self.assertEqual([b["state"] for b in controls(data)], ["checked", "unknown"])
        self.assertEqual(text(data), "执行 ☑已巡检\n执行 【复选框待核】已巡检")

    def test_word_conflict_missing_and_unmapped(self):
        doc = Document()
        p = doc.add_paragraph("状态 ")
        box(p, "sdt", True)
        p._p.xpath(".//w:t")[-1].text = "☐"
        p.add_run("选项一 ")
        p._p.append(parse_xml(f'<w:r {nsdecls("w")}><w:instrText> FORMCHECKBOX </w:instrText></w:r>'))
        p.add_run("选项二 ")
        p._p.append(parse_xml(f'<w:r {nsdecls("w")}><w:sym w:font="Wingdings" w:char="F07F"/></w:r>'))
        p.add_run("选项三")
        data = self.word(doc)
        self.assertEqual(data["status"], "parsed_with_warning")
        self.assertEqual(data["checkbox_review"]["unknown"], 3)
        self.assertIn("第 1 段", data["warnings"][0])
        self.assertIn("复选框待核", text(data))

    def test_html_and_markdown(self):
        path = self.root / "sample.html"
        path.write_text('<p><input type="checkbox" checked>已执行<input TYPE="CHECKBOX">未执行</p>'
                        '<p><span role="checkbox" aria-checked="mixed">选项三</span></p>'
                        '<script><input type=checkbox></script>', encoding="utf-8")
        v = self.parse(path)
        self.assertIn("☑已执行☐未执行", text(v))
        self.assertEqual([b["state"] for b in controls(v)], ["checked", "unchecked", "unknown"])
        self.assertEqual(v["status"], "parsed_with_warning")
        path = self.root / "sample.md"
        path.write_text("- [x] 已完成\n- [ ] 未完成\n- [?] 字迹不清\n", encoding="utf-8")
        v = self.parse(path)
        self.assertEqual([b["state"] for b in controls(v)], ["checked", "unchecked", "unknown"])
        self.assertEqual(v["status"], "parsed_with_warning")

    def test_pdf_native_inherited_mismatched_and_ink(self):
        from pypdf import PdfWriter
        from pypdf.generic import (ArrayObject, ByteStringObject, DecodedStreamObject, DictionaryObject,
                                   NameObject as N, NumberObject)
        writer = PdfWriter()
        page = writer.add_blank_page(300, 300)
        widgets = ArrayObject()
        fields = ArrayObject()
        for i, (label, value, active) in enumerate([("已巡检", "/Done", "/Done"), ("未巡检", "/Off", "/Off"),
                                                   ("结果", "/Done", "/Off"), ("按钮", "/Done", "/Done")]):
            parent = DictionaryObject({N("/FT"): N("/Btn"), N("/TU"): ByteStringObject(b"\xfe\xff" + label.encode("utf-16be")), N("/V"): N(value),
                                       N("/Ff"): NumberObject(65536 if i == 3 else 0)})
            parent_ref = writer._add_object(parent)
            widget = DictionaryObject({N("/Subtype"): N("/Widget"), N("/Parent"): parent_ref, N("/AS"): N(active),
                                       N("/Rect"): ArrayObject(map(NumberObject, [10, 10+i*20, 20, 20+i*20]))})
            ref = writer._add_object(widget)
            widgets.append(ref)
            parent[N("/Kids")] = ArrayObject([ref])
            fields.append(parent_ref)
        writer._root_object[N("/AcroForm")] = DictionaryObject({N("/Fields"): fields})
        page[N("/Annots")] = widgets
        dense = writer.add_blank_page(300, 300)
        dense[N("/Resources")] = DictionaryObject({N("/Font"): DictionaryObject({
            N("/F1"): DictionaryObject({N("/Type"): N("/Font"), N("/Subtype"): N("/Type1"),
                                        N("/BaseFont"): N("/Helvetica")})})})
        contents = DecodedStreamObject()
        contents.set_data(b"BT /F1 12 Tf 10 260 Td (" + b"Evidence" * 24 + b") Tj ET 30 60 10 10 re S")
        dense[N("/Contents")] = writer._add_object(contents)
        path = self.root / "form.pdf"
        writer.write(str(path))
        v = self.parse(path)
        self.assertIn("☑已巡检", text(v))
        self.assertIn("☐未巡检", text(v))
        self.assertEqual([b["state"] for b in controls(v)], ["checked", "unchecked", "unknown"])
        self.assertEqual(v["status"], "parsed_with_warning")
        self.assertEqual([img["page"] for img in v["images"]], [2])
        self.assertGreaterEqual(v["images"][0]["min_checkboxes"], 1)

    def test_embedded_form_picture_with_native_text_is_a_visual_task(self):
        from PIL import Image, ImageDraw
        img = Image.new("RGB", (320, 120), "white")
        draw = ImageDraw.Draw(img)
        draw.rectangle((15, 40, 35, 60), outline="black", width=2)
        draw.rectangle((95, 40, 115, 60), outline="black", width=2)
        draw.line((16, 50, 23, 55, 33, 41), fill="black", width=2)
        stream = io.BytesIO()
        img.save(stream, format="PNG")
        doc = Document()
        doc.add_paragraph("检查情况见下图。" * 40)
        doc.add_picture(stream)
        path = self.root / "illustrated.docx"
        doc.save(path)
        with ZipFile(path, "a") as archive:
            archive.writestr("word/media/orphan.png", stream.getvalue())
        data = self.parse(path)
        self.assertEqual(data["status"], "parsed_with_warning")
        image, = data["images"]
        self.assertTrue(image["check_selections"])
        self.assertEqual(image["min_checkboxes"], 2)
        self.assertTrue(image["locator_label"].startswith("嵌入图片"))

    def test_external_image_is_not_fetched(self):
        doc = Document()
        p = doc.add_paragraph("执行情况")
        p._p.append(parse_xml(
            f'<w:r {nsdecls("w", "r", "a")}><w:drawing><a:blip r:link="rIdImage"/></w:drawing></w:r>'))
        buf = io.BytesIO()
        doc.save(buf)
        path = self.root / "linked.docx"
        with ZipFile(buf) as source, ZipFile(path, "w") as dest:
            for name in source.namelist():
                raw = source.read(name)
                if name == "word/_rels/document.xml.rels":
                    raw = raw.replace(b"</Relationships>",
                                      b'<Relationship Id="rIdImage" Target="https://example.invalid/link.png" '
                                      b'TargetMode="External" Type="http://schemas.openxmlformats.org/'
                                      b'officeDocument/2006/relationships/image"/></Relationships>')
                dest.writestr(name, raw)
        data = self.parse(path)
        self.assertEqual(data["images"], [])
        self.assertEqual(data["checkbox_review"]["unknown"], 1)
        self.assertEqual(data["status"], "parsed_with_warning")

    def test_xlsx_vml_controls_and_mixed_without_value_row(self):
        from openpyxl import Workbook
        path = self.root / "form.xlsx"
        book = Workbook()
        book.active.append(["编号", "执行", "结果"])
        book.active.append(["设备甲", None, ""])
        book.save(path)
        with ZipFile(path, "a") as z:
            z.writestr("xl/worksheets/_rels/sheet1.xml.rels", """<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
                <Relationship Id="rId3" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/vmlDrawing" Target="../drawings/vmlDrawing1.vml"/>
                </Relationships>""")
            marks = ""
            for n, label, checked, col, row in [(1, "已执行", 1, 1, 1), (2, "未执行", 0, 1, 1), (3, "结果", 2, 2, 8)]:
                marks += f"""<v:shape id="_x0000_s{n}"><v:textbox><div>{label}</div></v:textbox>
                    <x:ClientData ObjectType="Checkbox"><x:Anchor>{col},0,{row},0,3,0,3,0</x:Anchor>
                    <x:Checked>{checked}</x:Checked></x:ClientData></v:shape>"""
            z.writestr("xl/drawings/vmlDrawing1.vml", f'<xml xmlns:v="urn:schemas-microsoft-com:vml" xmlns:x="urn:schemas-microsoft-com:office:excel">{marks}</xml>')
        v = self.parse(path)
        self.assertIn("B2 ☑已执行 ☐未执行", text(v))
        self.assertIn("C9 【复选框待核】结果", text(v))
        self.assertEqual([b["state"] for b in controls(v)], ["checked", "unchecked", "unknown"])
        self.assertEqual(v["status"], "parsed_with_warning")

    def test_excel_cell_checkbox_does_not_consume_plain_boolean(self):
        from openpyxl import Workbook
        book = Workbook()
        book.active.append([True, False, True])
        stream = io.BytesIO()
        book.save(stream)
        path = self.root / "cells.xlsx"
        with ZipFile(stream) as origin, ZipFile(path, "w") as out:
            for name in origin.namelist():
                raw = origin.read(name)
                if name.endswith("styles.xml"):
                    raw = raw.replace(b'<cellXfs count="1">', b'<cellXfs count="2">').replace(
                        b'</cellXfs>', b'<xf xfId="0"><extLst><ext uri="{C7286773-470A-42A8-94C5-96B5CB345126}"><xfComplement i="0"/></ext></extLst></xf></cellXfs>')
                if name.endswith("sheet1.xml"):
                    raw = raw.replace(b'r="A1"', b'r="A1" s="1"').replace(b'r="B1"', b'r="B1" s="1"')
                out.writestr(name, raw)
            out.writestr("xl/featurePropertyBag/featurePropertyBag.xml", """<FeaturePropertyBags xmlns="http://schemas.microsoft.com/office/spreadsheetml/2022/featurepropertybag">
               <bag type="Checkbox"/><bag type="XFControls"><bagId k="CellControl">0</bagId></bag>
               <bag type="XFComplement"><bagId k="XFControls">1</bagId></bag>
               <bag type="XFComplements"><a k="MappedFeaturePropertyBags"><bagId>2</bagId></a></bag></FeaturePropertyBags>""")
        v = self.parse(path)
        self.assertIn("A1 ☑ | B1 ☐ | C1 True", text(v))
        self.assertEqual(len(controls(v)), 2)

    def test_pptx_and_zip(self):
        from pptx import Presentation
        from pptx.util import Inches
        deck = Presentation()
        page = deck.slides.add_slide(deck.slide_layouts[6])
        group = page.shapes.add_group_shape()
        shape = group.shapes.add_textbox(Inches(1), Inches(1), Inches(3), Inches(1))
        run = shape.text_frame.paragraphs[0].add_run()
        run.font.name = "Wingdings 2"
        run.text = "R"
        shape.text_frame.paragraphs[0].add_run().text = "确认"
        buf = io.BytesIO()
        deck.save(buf)
        path = self.root / "multi.zip"
        with ZipFile(path, "w") as out:
            out.writestr("目录/results.pptx", buf.getvalue())
        v = self.parse(path)
        self.assertEqual(text(v), "☑确认")
        self.assertEqual(v["archive_path"], "目录/results.pptx")
        self.assertEqual(v["checkbox_review"]["checked"], 1)

    @unittest.skipUnless(shutil.which("soffice") and sys.version_info >= (3, 10), "requires Word binary fixture writer")
    def test_binary_word_position_uses_current_value(self):
        path = self.root / "fields.docx"
        generate("legacy", (1, 2)).save(path)
        subprocess.run([shutil.which("soffice"), "-env:UserInstallation=" + (self.root / "profile").as_uri(),
                        "--headless", "--convert-to", "doc", "--outdir", str(self.root), str(path)],
                       check=True, capture_output=True, timeout=90)
        v = self.parse(path.with_suffix(".doc"))
        self.assertIn("☑已巡检  ☐未巡检", text(v))
        self.assertIn("☐正常  ☑异常", text(v))
        self.assertEqual(v["checkbox_review"]["checked"], 2)


    @unittest.skipUnless(shutil.which("soffice"), "requires spreadsheet fixture writer")
    def test_calc_current_state_in_biff_and_ooxml(self):
        # Each checkbox's default deliberately disagrees with its saved value.
        path = self.root / "form.fods"
        path.write_text("""<?xml version="1.0" encoding="UTF-8"?>
<office:document
    xmlns:office="urn:oasis:names:tc:opendocument:xmlns:office:1.0"
    xmlns:form="urn:oasis:names:tc:opendocument:xmlns:form:1.0"
    xmlns:table="urn:oasis:names:tc:opendocument:xmlns:table:1.0"
    xmlns:draw="urn:oasis:names:tc:opendocument:xmlns:drawing:1.0"
    xmlns:text="urn:oasis:names:tc:opendocument:xmlns:text:1.0"
    xmlns:svg="urn:oasis:names:tc:opendocument:xmlns:svg-compatible:1.0" office:mimetype="application/vnd.oasis.opendocument.spreadsheet" office:version="1.3">
<office:body><office:spreadsheet><table:table table:name="核查">
<office:forms><form:form form:name="f">
<form:checkbox form:name="box1" form:id="box1" xml:id="box1" form:label="正常" form:state="unchecked" form:current-state="checked"/>
<form:checkbox form:name="box2" form:id="box2" xml:id="box2" form:label="异常" form:state="checked" form:current-state="unchecked"/>
</form:form></office:forms>
<table:shapes>
<draw:control draw:control="box1" svg:x="2.5cm" svg:y="0.1cm" svg:width="2cm" svg:height="0.5cm"/>
<draw:control draw:control="box2" svg:x="5cm" svg:y="0.1cm" svg:width="2cm" svg:height="0.5cm"/>
</table:shapes>
<table:table-row><table:table-cell office:value-type="string"><text:p>巡查情况</text:p></table:table-cell></table:table-row>
</table:table></office:spreadsheet></office:body></office:document>
""", encoding="utf-8")
        for suffix in ("xls", "xlsx"):
            with self.subTest(suffix=suffix):
                subprocess.run([shutil.which("soffice"), "-env:UserInstallation=" + (self.root / "profile").as_uri(),
                                "--headless", "--convert-to", suffix, "--outdir", str(self.root), str(path)],
                               check=True, capture_output=True, timeout=90)
                data = self.parse(path.with_suffix("." + suffix))
                self.assertEqual(data["status"], "parsed", data["warnings"])
                self.assertEqual(text(data), "A1 巡查情况 | B1 ☑正常 | C1 ☐异常")
                self.assertEqual([c["state"] for c in controls(data)], ["checked", "unchecked"])

    def _assert_inventory_valid(self, data):
        counts = {"checked": 0, "unchecked": 0, "unknown": 0}
        for seg in data["segments"]:
            for item in seg["locator_meta"].get("checkboxes", []):
                state = item["state"]
                counts[state] += 1
                expected = "☑" if state == "checked" else ("☐" if state == "unchecked" else "【复选框待核】")
                off = item["offset"]
                self.assertEqual(seg["text"][off:off + len(expected)], expected, (seg["text"], item))
        review = data["checkbox_review"]
        self.assertEqual(review["checked"], counts["checked"])
        self.assertEqual(review["unchecked"], counts["unchecked"])
        self.assertEqual(review["unknown"], counts["unknown"] + review.get("unlocated", 0))

    def test_word_inherited_symbol_fonts_from_styles_and_defaults(self):
        doc = Document()
        attrs = nsdecls("w")
        styles = doc.styles.element
        styles.append(parse_xml(
            f'<w:style {attrs} w:type="character" w:styleId="CharWing">'
            '<w:rPr><w:rFonts w:ascii="Wingdings" w:hAnsi="Wingdings"/></w:rPr></w:style>'))
        styles.append(parse_xml(
            f'<w:style {attrs} w:type="paragraph" w:styleId="BaseWing2">'
            '<w:rPr><w:rFonts w:ascii="Wingdings 2" w:hAnsi="Wingdings 2"/></w:rPr></w:style>'))
        styles.append(parse_xml(
            f'<w:style {attrs} w:type="paragraph" w:styleId="MidWing2">'
            '<w:basedOn w:val="BaseWing2"/></w:style>'))
        styles.append(parse_xml(
            f'<w:style {attrs} w:type="paragraph" w:styleId="LeafWing2">'
            '<w:basedOn w:val="MidWing2"/></w:style>'))
        styles.append(parse_xml(
            f'<w:style {attrs} w:type="table" w:styleId="TblWing">'
            '<w:rPr><w:rFonts w:ascii="Wingdings" w:hAnsi="Wingdings"/></w:rPr></w:style>'))
        # Cycle in basedOn must terminate safely
        styles.append(parse_xml(
            f'<w:style {attrs} w:type="paragraph" w:styleId="CycleA">'
            '<w:basedOn w:val="CycleB"/></w:style>'))
        styles.append(parse_xml(
            f'<w:style {attrs} w:type="paragraph" w:styleId="CycleB">'
            '<w:basedOn w:val="CycleA"/></w:style>'))

        # 1) rStyle inheritance (NO inline rFonts)
        p1 = doc.add_paragraph()
        p1._p.append(parse_xml(f'<w:r {attrs}><w:rPr><w:rStyle w:val="CharWing"/></w:rPr><w:t>\uf0fe</w:t></w:r>'))
        p1.add_run("已巡检")

        # 2) multi-level pStyle basedOn inheritance (NO inline rFonts)
        p2 = doc.add_paragraph()
        p2._p.insert(0, parse_xml(f'<w:pPr {attrs}><w:pStyle w:val="LeafWing2"/></w:pPr>'))
        p2._p.append(parse_xml(f'<w:r {attrs}><w:t>R</w:t></w:r>'))
        p2._p.append(parse_xml(f'<w:r {attrs}><w:rPr><w:rFonts w:ascii="Calibri"/></w:rPr><w:t>正常</w:t></w:r>'))

        # 3) pPr/rPr inheritance (NO inline rFonts)
        p3 = doc.add_paragraph()
        p3._p.insert(0, parse_xml(
            f'<w:pPr {attrs}><w:rPr><w:rFonts w:ascii="Wingdings" w:hAnsi="Wingdings"/></w:rPr></w:pPr>'))
        p3._p.append(parse_xml(f'<w:r {attrs}><w:t>\uf0a8</w:t></w:r>'))
        p3.add_run("未巡检")

        # 4) tblStyle inheritance (NO inline rFonts)
        tbl = doc.add_table(rows=1, cols=1)
        tbl._tbl.tblPr.append(parse_xml(f'<w:tblStyle {attrs} w:val="TblWing"/>'))
        cell_p = tbl.cell(0, 0).paragraphs[0]
        cell_p._p.append(parse_xml(f'<w:r {attrs}><w:t>\uf0fe</w:t></w:r>'))
        cell_p._p.append(parse_xml(f'<w:r {attrs}><w:rPr><w:rFonts w:ascii="Calibri"/></w:rPr><w:t>表格项</w:t></w:r>'))

        # 5) cyclic style does not hang or corrupt normal text
        p5 = doc.add_paragraph()
        p5._p.insert(0, parse_xml(f'<w:pPr {attrs}><w:pStyle w:val="CycleA"/></w:pPr>'))
        p5.add_run("NormalText")

        data = self.word(doc)
        self.assertEqual(data["status"], "parsed", data["warnings"])
        self.assertEqual([s["text"] for s in data["segments"]],
                         ["☑已巡检", "☑正常", "☐未巡检", "第1列 ☑表格项", "NormalText"])
        self.assertEqual(data["checkbox_review"], {"version": 1, "checked": 3, "unchecked": 1, "unknown": 0})
        self._assert_inventory_valid(data)

        # 6) docDefaults inheritance
        doc2 = Document()
        dd = doc2.styles.element.find("{http://schemas.openxmlformats.org/wordprocessingml/2006/main}docDefaults")
        rfonts = dd.find(".//{http://schemas.openxmlformats.org/wordprocessingml/2006/main}rFonts")
        rfonts.set("{http://schemas.openxmlformats.org/wordprocessingml/2006/main}ascii", "Wingdings")
        rfonts.set("{http://schemas.openxmlformats.org/wordprocessingml/2006/main}hAnsi", "Wingdings")
        p = doc2.add_paragraph()
        p._p.append(parse_xml(f'<w:r {attrs}><w:t>\uf0fe</w:t></w:r>'))
        p._p.append(parse_xml(f'<w:r {attrs}><w:t>\uf0a8</w:t></w:r>'))
        p._p.append(parse_xml(f'<w:r {attrs}><w:rPr><w:rFonts w:ascii="Calibri"/></w:rPr><w:t>Result</w:t></w:r>'))
        data2 = self.word(doc2)
        self.assertEqual(data2["status"], "parsed", data2["warnings"])
        self.assertEqual([s["text"] for s in data2["segments"]], ["☑☐Result"])
        self.assertEqual(data2["checkbox_review"], {"version": 1, "checked": 1, "unchecked": 1, "unknown": 0})
        self._assert_inventory_valid(data2)

    def test_word_east_asia_and_cs_symbol_fonts_preserve_ascii_text(self):
        doc = Document()
        attrs = nsdecls("w", "w14")
        # 1) ascii=Calibri + eastAsia=Wingdings with PUA -> decoded; normal ASCII "Result" -> preserved!
        p1 = doc.add_paragraph()
        p1._p.append(parse_xml(
            f'<w:r {attrs}><w:rPr><w:rFonts w:ascii="Calibri" w:eastAsia="Wingdings"/></w:rPr>'
            '<w:t>\uf0fe</w:t></w:r>'))
        p1._p.append(parse_xml(
            f'<w:r {attrs}><w:rPr><w:rFonts w:ascii="Calibri" w:eastAsia="Wingdings"/></w:rPr>'
            '<w:t>Result</w:t></w:r>'))
        # 2) ascii=Calibri + cs="Wingdings 2" with PUA -> decoded; normal ASCII "Result" -> preserved!
        p2 = doc.add_paragraph()
        p2._p.append(parse_xml(
            f'<w:r {attrs}><w:rPr><w:rFonts w:ascii="Calibri" w:cs="Wingdings 2"/></w:rPr>'
            '<w:t>\uf0a3</w:t></w:r>'))
        p2._p.append(parse_xml(
            f'<w:r {attrs}><w:rPr><w:rFonts w:ascii="Calibri" w:cs="Wingdings 2"/></w:rPr>'
            '<w:t>Result</w:t></w:r>'))
        # 3) Mixed PUA + ASCII in a single run
        p3 = doc.add_paragraph()
        p3._p.append(parse_xml(
            f'<w:r {attrs}><w:rPr><w:rFonts w:ascii="Calibri" w:eastAsia="Wingdings"/></w:rPr>'
            '<w:t>\uf0a8 Result</w:t></w:r>'))
        # 4) Explicit hint="eastAsia" or empty ascii/hAnsi allows ASCII symbol mapping
        p4 = doc.add_paragraph()
        p4._p.append(parse_xml(
            f'<w:r {attrs}><w:rPr><w:rFonts w:ascii="Calibri" w:eastAsia="Wingdings 2" w:hint="eastAsia"/></w:rPr>'
            '<w:t>R</w:t></w:r>'))
        p4._p.append(parse_xml(
            f'<w:r {attrs}><w:rPr><w:rFonts w:eastAsia="Wingdings 2"/></w:rPr>'
            '<w:t>R</w:t></w:r>'))
        # 5) SDT without checkedState using resolved Wingdings / Symbol PUA glyph
        p5 = doc.add_paragraph()
        p5._p.append(parse_xml(
            f'<w:sdt {attrs}><w:sdtPr><w14:checkbox><w14:checked w14:val="1"/></w14:checkbox></w:sdtPr>'
            '<w:sdtContent><w:r><w:rPr><w:rFonts w:eastAsia="Wingdings"/></w:rPr><w:t>\uf0fe</w:t></w:r></w:sdtContent></w:sdt>'))
        p5._p.append(parse_xml(
            f'<w:sdt {attrs}><w:sdtPr><w14:checkbox><w14:checked w14:val="1"/></w14:checkbox></w:sdtPr>'
            '<w:sdtContent><w:r><w:rPr><w:rFonts w:ascii="Symbol"/></w:rPr><w:t>\uf0d6</w:t></w:r></w:sdtContent></w:sdt>'))
        p5.add_run("通过")

        data = self.word(doc)
        self.assertEqual(data["status"], "parsed", data["warnings"])
        self.assertEqual([s["text"] for s in data["segments"]],
                         ["☑Result", "☐Result", "☐ Result", "☑☑", "☑☑通过"])
        self.assertEqual(data["checkbox_review"], {"version": 1, "checked": 5, "unchecked": 2, "unknown": 0})
        self._assert_inventory_valid(data)

    def test_word_alternate_content_textbox_dedup_and_heading_preserved(self):
        doc = Document()
        # Non-checkbox header text must remain filtered out
        doc.sections[0].header.paragraphs[0].text = "页眉普通标题"
        p = doc.add_paragraph("正文段落")
        p._p.append(parse_xml(
            f'<w:r {nsdecls("w", "w14")} '
            'xmlns:mc="http://schemas.openxmlformats.org/markup-compatibility/2006" '
            'xmlns:wps="http://schemas.microsoft.com/office/word/2010/wordprocessingShape" '
            'xmlns:v="urn:schemas-microsoft-com:vml">'
            '<mc:AlternateContent>'
            '<mc:Choice Requires="wps"><w:drawing><wps:wsp><wps:txbx><w:txbxContent>'
            '<w:p><w:r><w:t>文本框标题</w:t></w:r></w:p>'
            '<w:p><w:r><w:sym w:font="Wingdings" w:char="F0FE"/><w:t>已执行</w:t></w:r></w:p>'
            '<w:p><w:sdt><w:sdtPr><w14:checkbox><w14:checked w14:val="0"/></w14:checkbox></w:sdtPr>'
            '<w:sdtContent><w:r><w:t>☐</w:t></w:r></w:sdtContent></w:sdt><w:r><w:t>未执行</w:t></w:r></w:p>'
            '</w:txbxContent></wps:txbx></wps:wsp></w:drawing></mc:Choice>'
            '<mc:Fallback><w:pict><v:shape><v:textbox><w:txbxContent>'
            '<w:p><w:r><w:t>文本框标题</w:t></w:r></w:p>'
            '<w:p><w:r><w:sym w:font="Wingdings" w:char="F0FE"/><w:t>已执行</w:t></w:r></w:p>'
            '<w:p><w:sdt><w:sdtPr><w14:checkbox><w14:checked w14:val="0"/></w14:checkbox></w:sdtPr>'
            '<w:sdtContent><w:r><w:t>☐</w:t></w:r></w:sdtContent></w:sdt><w:r><w:t>未执行</w:t></w:r></w:p>'
            '</w:txbxContent></v:textbox></v:shape></w:pict></mc:Fallback>'
            '</mc:AlternateContent></w:r>'))
        data = self.word(doc)
        self.assertEqual(data["status"], "parsed", data["warnings"])
        self.assertEqual([s["text"] for s in data["segments"]],
                         ["正文段落", "文本框标题", "☑已执行", "☐未执行"])
        self.assertEqual(data["checkbox_review"], {"version": 1, "checked": 1, "unchecked": 1, "unknown": 0})
        self.assertNotIn("unlocated", data["checkbox_review"])
        self._assert_inventory_valid(data)
