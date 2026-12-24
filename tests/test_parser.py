import io
import json
import os
import subprocess
import sys
import tempfile
import unittest
import zipfile
from pathlib import Path

CLI = Path(__file__).resolve().parents[1] / "parser-py" / "parser_cli.py"


class ParserTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name)
        self.output = self.root / "results"

    def parse(self, path, pdf_page=0, pdf_pages=None, office_picture=0, **limits):
        size = 8 * 1024 * 1024
        config = {"file_bytes": size, "expanded_bytes": 4 * size, "entries": 30, "depth": 4}
        config.update(limits)
        req = dict(version=1, path=str(path), name=path.name, output_dir=str(self.output), limits=config, pdf_page=pdf_page)
        if pdf_pages is not None:
            req["pdf_pages"] = pdf_pages
        if office_picture:
            req["office_picture"] = office_picture
        proc = subprocess.run([sys.executable, str(CLI)], input=json.dumps(req), capture_output=True, text=True, check=True)
        return json.loads(proc.stdout)["files"]

    def test_render_only_requested_physical_page(self):
        from pypdf import PdfWriter
        from PIL import Image
        path = self.root / "scan.pdf"
        writer = PdfWriter()
        for page in range(1, 67):
            writer.add_blank_page(width=100 + page, height=250)
        writer.write(str(path))
        doc, = self.parse(path, pdf_page=42)
        image, = doc["images"]
        self.assertEqual((doc["pages"], image["page"]), (66, 42))
        self.assertEqual(len(list(self.output.glob("*.png"))), 1)
        with Image.open(self.output / image["blob"]) as rendered:
            self.assertEqual(rendered.size, (284, 500))
        self.assertEqual(self.parse(path, pdf_page=67)[0]["status"], "failed")

    def test_office_order_and_coordinates(self):
        from docx import Document
        from openpyxl import Workbook
        from pptx import Presentation
        from pptx.util import Inches
        doc = Document()
        doc.add_paragraph("first")
        doc.add_table(rows=1, cols=1).cell(0, 0).text = "second"
        doc.add_paragraph("third")
        file = self.root / "text.docx"
        doc.save(file)
        segments = self.parse(file)[0]["segments"]
        self.assertEqual(["first", "second", "third"], [s["text"] for s in segments])
        wb = Workbook()
        wb.active.title = "明细"
        wb.active.append(["标题", "金额"])
        wb.active.append(["服务", "=1+1"])
        file = self.root / "book.xlsx"
        wb.save(file)
        wb.close()
        data = self.parse(file)[0]
        self.assertEqual("parsed_with_warning", data["status"])
        self.assertEqual("明细!A1:B1", data["segments"][0]["locator_label"])
        deck = Presentation()
        slide = deck.slides.add_slide(deck.slide_layouts[6])
        slide.shapes.add_textbox(Inches(1), Inches(1), Inches(4), Inches(1)).text = "slide text"
        file = self.root / "deck.pptx"
        deck.save(str(file))
        self.assertEqual("ppt_slide", self.parse(file)[0]["segments"][0]["locator_type"])

    def test_word_table_reads_merged_cells_once_and_keeps_distinct_equal_cells(self):
        from docx import Document

        doc = Document()
        table = doc.add_table(rows=4, cols=4)
        table.cell(0, 0).merge(table.cell(0, 3)).text = "会议沟通"
        table.cell(1, 0).merge(table.cell(2, 0)).text = "会议纪要"
        table.cell(1, 1).merge(table.cell(1, 3)).text = "发言人：\n服务总结"
        table.cell(2, 1).text = "相同"
        table.cell(2, 2).text = "相同"
        table.cell(3, 0).text = "会议纪要"
        target = self.root / "merged.docx"
        doc.save(target)
        rows = self.parse(target)[0]["segments"]
        self.assertEqual([s["text"] for s in rows],
                         ["会议沟通", "会议纪要 | 发言人：\n服务总结", "相同 | 相同", "会议纪要"])
        self.assertEqual([s["locator_meta"]["row"] for s in rows], [1, 2, 3, 4])

    def test_word_nested_table_preserves_evidence_in_reading_order(self):
        from docx import Document

        doc = Document()
        table = doc.add_table(rows=1, cols=2)
        outer = table.cell(0, 0).merge(table.cell(0, 1))
        outer.text = "验收描述"
        nested = outer.add_table(rows=1, cols=2)
        nested.cell(0, 0).text = "培训服务"
        nested.cell(0, 1).text = "已交付"
        outer.paragraphs[-1].text = "提交声明"
        path = self.root / "nested.docx"
        doc.save(path)
        data = self.parse(path)[0]
        self.assertEqual("parsed", data["status"])
        self.assertEqual(["验收描述\n培训服务 | 已交付\n提交声明"], [s["text"] for s in data["segments"]])
        self.assertEqual("表块 1 第 1 行", data["segments"][0]["locator_label"])

    def test_pdf_scan_and_image(self):
        from pypdf import PdfWriter
        from PIL import Image
        pdf = PdfWriter()
        pdf.add_blank_page(width=128, height=128)
        file = self.root / "scan.pdf"
        with file.open("wb") as f:
            pdf.write(f)
        data = self.parse(file)[0]
        self.assertTrue(data["images"], data)
        self.assertTrue((self.output / data["images"][0]["blob"]).is_file())
        self.assertEqual("parsed_with_warning", data["status"])
        file = self.root / "image.png"
        Image.new("RGB", (64, 64), "white").save(file)
        self.assertEqual(1, self.parse(file)[0]["images"][0]["page"])

    def test_native_pdf_text_keeps_page_location(self):
        from pypdf import PdfWriter
        from pypdf.generic import NameObject, DictionaryObject, DecodedStreamObject

        pdf = PdfWriter()
        page = pdf.add_blank_page(width=300, height=300)
        font = DictionaryObject({
            NameObject("/Type"): NameObject("/Font"),
            NameObject("/Subtype"): NameObject("/Type1"),
            NameObject("/BaseFont"): NameObject("/Helvetica"),
        })
        page[NameObject("/Resources")] = DictionaryObject({
            NameObject("/Font"): DictionaryObject({NameObject("/F1"): font})
        })
        contents = DecodedStreamObject()
        contents.set_data(b"BT /F1 14 Tf 10 230 Td (Contract evidence) Tj ET")
        page[NameObject("/Contents")] = contents
        file = self.root / "native.pdf"
        with file.open("wb") as target:
            pdf.write(target)
        row = self.parse(file)[0]
        self.assertEqual("parsed", row["status"], row["warnings"])
        self.assertEqual([], row["images"])
        segment = row["segments"][0]
        self.assertIn("Contract evidence", segment["text"])
        self.assertEqual(("pdf_page", 1), (segment["locator_type"], segment["locator_meta"]["page"]))

        # The same native header over a full-page raster still needs OCR.
        from PIL import Image, ImageDraw
        from pypdf import PdfReader, Transformation
        scan = Image.new("RGB", (300, 300), "white")
        ImageDraw.Draw(scan).text((25, 140), "Training delivered", fill="black")
        image_pdf = io.BytesIO()
        scan.save(image_pdf, format="PDF", resolution=72)
        image_page = PdfReader(image_pdf).pages[0]
        mixed = PdfWriter()
        mixed.add_page(page).merge_page(image_page, over=False)
        # A small logo next to native text should keep the native-only treatment.
        mixed.add_page(page).merge_transformed_page(image_page, Transformation().scale(0.1), over=False)
        file = self.root / "mixed.pdf"
        with file.open("wb") as target:
            mixed.write(target)
        doc = self.parse(file)[0]
        self.assertEqual(["Contract evidence", "Contract evidence"], [s["text"] for s in doc["segments"]])
        self.assertEqual([1], [image["page"] for image in doc["images"]])
        self.assertEqual("parsed_with_warning", doc["status"])

    def test_zip_nested_members_and_per_file_failures(self):
        inner = io.BytesIO()
        with zipfile.ZipFile(inner, "w") as z:
            z.writestr("子目录/记录.txt", "可定位文字")
        file = self.root / "资料.zip"
        with zipfile.ZipFile(file, "w") as z:
            z.writestr("inner.zip", inner.getvalue())
            z.writestr("other.xyz", b"keep the original")
            z.writestr("broken.pdf", b"invalid document")
            z.writestr("__MACOSX/useless", b"")
        files = self.parse(file)
        rows = {v["name"]: v for v in files}
        self.assertEqual("inner.zip/子目录/记录.txt", rows["记录.txt"]["archive_path"])
        self.assertEqual("parsed", rows["记录.txt"]["status"])
        self.assertEqual("raw_only", rows["other.xyz"]["status"])
        self.assertEqual("failed", rows["broken.pdf"]["status"])
        self.assertNotIn("useless", rows)
        self.assertEqual("failed", self.parse(file, depth=1)[1]["status"])

    def test_zip_rejects_ambiguous_and_truncated_paths(self):
        file = self.root / "路径.zip"
        with zipfile.ZipFile(file, "w") as z:
            z.writestr("材料/证据.txt", b"first")
            z.writestr("材料/./证据.txt", b"second")
            z.writestr("../outside.txt", b"unsafe")
            z.writestr("badXname.txt", b"hidden")
            z.writestr("x" * 256, b"too long")
            z.writestr("另一个/证据.txt", b"independent")
        file.write_bytes(file.read_bytes().replace(b"badXname.txt", b"bad\0name.txt"))
        rows = self.parse(file)[1:]
        self.assertEqual(["parsed", "failed", "failed", "failed", "failed", "parsed"],
                         [r["status"] for r in rows])
        self.assertTrue(all(not r["blob"] for r in rows[1:5]))
        self.assertEqual("first", rows[0]["segments"][0]["text"])
        self.assertEqual("independent", rows[-1]["segments"][0]["text"])

    def test_zip_names_without_utf8_flag(self):
        archive_path = self.root / "材料.zip"
        entries = [
            ("软件维保/巡检记录.txt", "utf-8"),
            ("验收材料/签字单.txt", "gbk"),
            ("café.txt", "cp437"),
        ]
        replacements = []
        with zipfile.ZipFile(archive_path, "w") as archive:
            for index, (name, codec) in enumerate(entries):
                raw = name.encode(codec)
                marker = str(index) * len(raw)
                archive.writestr(marker, b"sample")
                replacements.append((marker.encode("ascii"), raw))
        # zipfile always flags non-ASCII filenames it writes. Replace the
        # equal-length ASCII names in both headers to reproduce an unflagged ZIP.
        packed = archive_path.read_bytes()
        for marker, raw in replacements:
            self.assertEqual(packed.count(marker), 2)
            packed = packed.replace(marker, raw)
        archive_path.write_bytes(packed)
        members = self.parse(archive_path)[1:]
        self.assertEqual([name for name, _ in entries], [r["archive_path"] for r in members])
        self.assertEqual([Path(name).name for name, _ in entries], [r["name"] for r in members])
        self.assertTrue(all(r["status"] == "parsed" for r in members))
        rejected = self.parse(archive_path, expanded_bytes=5)[1:]
        self.assertTrue(all(r["status"] == "failed" for r in rejected))
        self.assertEqual([name for name, _ in entries], [r["archive_path"] for r in rejected])

    def test_text_csv_html_and_originals(self):
        cases = [("cp.txt","第二行".encode("gb18030"),"第二行"),("data.csv",b'a,"b,c"',"b,c"),("example.html",b"<p>Visible</p><script>hidden</script>","Visible")]
        for name, value, marker in cases:
            file = self.root / name
            file.write_bytes(value)
            row = self.parse(file)[0]
            self.assertIn(marker, row["segments"][0]["text"])
            self.assertNotIn("hidden", row["segments"][0]["text"])
        file = self.root / "vendor.bin"
        file.write_bytes(b"store me")
        self.assertEqual("raw_only", self.parse(file)[0]["status"])

    def test_hybrid_pdf_image_metadata_triggers(self):
        from PIL import Image, ImageDraw
        from pypdf import PdfReader, PdfWriter
        from pypdf.generic import (ArrayObject, ByteStringObject, DecodedStreamObject, DictionaryObject,
                                   NameObject as N, NumberObject)

        def make_font():
            return DictionaryObject({
                N("/Type"): N("/Font"),
                N("/Subtype"): N("/Type1"),
                N("/BaseFont"): N("/Helvetica"),
            })

        writer = PdfWriter()
        # Page 1: pure blank/scan page -> hybrid_page=False, visual_trigger="scan"
        writer.add_blank_page(width=300, height=300)

        # Page 2: native text + full-page raster image -> large_image
        scan = Image.new("RGB", (300, 300), "white")
        ImageDraw.Draw(scan).text((25, 140), "Training delivered", fill="black")
        img_buf = io.BytesIO()
        scan.save(img_buf, format="PDF", resolution=72)
        raster_page = PdfReader(img_buf).pages[0]

        p2 = writer.add_blank_page(width=300, height=300)
        p2[N("/Resources")] = DictionaryObject({N("/Font"): DictionaryObject({N("/F1"): make_font()})})
        c2 = DecodedStreamObject()
        c2.set_data(b"BT /F1 14 Tf 10 260 Td (Native header) Tj ET")
        p2[N("/Contents")] = writer._add_object(c2)
        p2.merge_page(raster_page, over=False)

        # Page 3: native text + drawn vector checkbox -> vector_shape
        p3 = writer.add_blank_page(width=300, height=300)
        p3[N("/Resources")] = DictionaryObject({N("/Font"): DictionaryObject({N("/F1"): make_font()})})
        c3 = DecodedStreamObject()
        c3.set_data(b"BT /F1 12 Tf 10 260 Td (Vector option) Tj ET 30 60 12 12 re S")
        p3[N("/Contents")] = writer._add_object(c3)

        # Page 4: native text + AcroForm checkbox + Stamp annot -> ink_annot, native_checkbox_count=1
        p4 = writer.add_blank_page(width=300, height=300)
        p4[N("/Resources")] = DictionaryObject({N("/Font"): DictionaryObject({N("/F1"): make_font()})})
        c4 = DecodedStreamObject()
        c4.set_data(b"BT /F1 12 Tf 10 260 Td (Stamped form) Tj ET")
        p4[N("/Contents")] = writer._add_object(c4)
        parent = DictionaryObject({
            N("/FT"): N("/Btn"),
            N("/TU"): ByteStringObject(b"\xfe\xff" + "已确认".encode("utf-16be")),
            N("/V"): N("/Yes"),
            N("/Ff"): NumberObject(0),
        })
        parent_ref = writer._add_object(parent)
        widget = DictionaryObject({
            N("/Subtype"): N("/Widget"),
            N("/Parent"): parent_ref,
            N("/AS"): N("/Yes"),
            N("/Rect"): ArrayObject(list(map(NumberObject, [10, 40, 22, 52]))),
        })
        widget_ref = writer._add_object(widget)
        parent[N("/Kids")] = ArrayObject([widget_ref])
        stamp = writer._add_object(DictionaryObject({
            N("/Subtype"): N("/Stamp"),
            N("/Rect"): ArrayObject(list(map(NumberObject, [100, 100, 180, 180]))),
        }))
        writer._root_object[N("/AcroForm")] = DictionaryObject({N("/Fields"): ArrayObject([parent_ref])})
        p4[N("/Annots")] = ArrayObject([widget_ref, stamp])

        path = self.root / "hybrid_meta.pdf"
        writer.write(str(path))
        doc, = self.parse(path)
        by_page = {img["page"]: img for img in doc["images"]}
        self.assertEqual(sorted(by_page), [1, 2, 3, 4])

        self.assertFalse(by_page[1]["hybrid_page"])
        self.assertEqual(by_page[1]["native_segment_id"], "")
        self.assertEqual(by_page[1]["native_checkbox_count"], 0)
        self.assertEqual(by_page[1]["visual_trigger"], "scan")

        seg_by_page = {s["locator_meta"]["page"]: s for s in doc["segments"]}
        self.assertTrue(by_page[2]["hybrid_page"])
        self.assertEqual(by_page[2]["native_segment_id"], seg_by_page[2]["id"])
        self.assertEqual(by_page[2]["native_checkbox_count"], 0)
        self.assertEqual(by_page[2]["visual_trigger"], "large_image")

        self.assertTrue(by_page[3]["hybrid_page"])
        self.assertEqual(by_page[3]["native_segment_id"], seg_by_page[3]["id"])
        self.assertEqual(by_page[3]["native_checkbox_count"], 0)
        self.assertEqual(by_page[3]["visual_trigger"], "vector_shape")

        self.assertTrue(by_page[4]["hybrid_page"])
        self.assertEqual(by_page[4]["native_segment_id"], seg_by_page[4]["id"])
        self.assertEqual(by_page[4]["native_checkbox_count"], 1)
        self.assertEqual(by_page[4]["visual_trigger"], "ink_annot")

    def test_office_picture_single_figure_preview_and_validation(self):
        from PIL import Image, ImageDraw
        from docx import Document
        from openpyxl import Workbook
        from openpyxl.drawing.image import Image as XLImage
        from pptx import Presentation
        from pptx.util import Inches

        big_buf = io.BytesIO()
        Image.new("RGB", (2400, 1200), "white").save(big_buf, format="PNG")
        big_buf.seek(0)

        box_img = Image.new("RGB", (320, 120), "white")
        draw = ImageDraw.Draw(box_img)
        draw.rectangle((15, 40, 35, 60), outline="black", width=2)
        draw.rectangle((95, 40, 115, 60), outline="black", width=2)
        draw.line((16, 50, 23, 55, 33, 41), fill="black", width=2)
        box_buf = io.BytesIO()
        box_img.save(box_buf, format="PNG")
        box_bytes = box_buf.getvalue()

        doc = Document()
        doc.add_paragraph("正文说明")
        doc.add_picture(big_buf)
        doc.add_picture(io.BytesIO(box_bytes))
        docx_path = self.root / "two_figs.docx"
        doc.save(docx_path)

        # Normal parse exposes figure_index and media_part on result["images"]
        full, = self.parse(docx_path)
        self.assertEqual([(im["figure_index"], im["locator_label"]) for im in full["images"]],
                         [(1, "嵌入图片 1"), (2, "嵌入图片 2")])
        self.assertTrue(all(im["media_part"].startswith("word/media/") for im in full["images"]))

        # Preview figure 2 only: single PNG written, bounded, detect_boxes intact
        out2 = self.root / "preview2"
        self.output = out2
        prev2, = self.parse(docx_path, office_picture=2)
        self.assertNotEqual(prev2["status"], "failed", prev2["warnings"])
        self.assertEqual(prev2["segments"], [])
        self.assertEqual(len(prev2["images"]), 1)
        self.assertEqual(len(list(out2.glob("*.png"))), 1)
        im2 = prev2["images"][0]
        self.assertEqual((im2["page"], im2["figure_index"], im2["locator_label"]), (2, 2, "嵌入图片 2"))
        self.assertTrue(im2["media_part"].startswith("word/media/"))
        self.assertEqual(im2["min_checkboxes"], 2)
        self.assertTrue(im2["check_selections"])

        # Preview figure 1: oversized 2400x1200 bounded to <= 2000x2000
        out1 = self.root / "preview1"
        self.output = out1
        prev1, = self.parse(docx_path, office_picture=1)
        self.assertEqual(len(prev1["images"]), 1)
        with Image.open(out1 / prev1["images"][0]["blob"]) as rendered:
            self.assertLessEqual(max(rendered.size), 2000)
            self.assertEqual(rendered.size, (2000, 1000))

        # Validation failures: out-of-range, invalid types, mutually exclusive, wrong ext
        for bad in (3, -1, True, "1"):
            self.output = self.root / ("bad_%s" % str(bad))
            failed, = self.parse(docx_path, office_picture=bad)
            self.assertEqual(failed["status"], "failed")
            self.assertEqual(failed["images"], [])
        self.assertEqual(self.parse(docx_path, pdf_page=1, office_picture=1)[0]["status"], "failed")
        self.assertEqual(self.parse(docx_path, pdf_pages=[1], office_picture=1)[0]["status"], "failed")
        txt_path = self.root / "plain.txt"
        txt_path.write_text("hello", encoding="utf-8")
        self.assertEqual(self.parse(txt_path, office_picture=1)[0]["status"], "failed")

        # Also works for .xlsx and .pptx
        wb = Workbook()
        wb.active.add_image(XLImage(io.BytesIO(box_bytes)), "A1")
        xlsx_path = self.root / "pic.xlsx"
        wb.save(xlsx_path)
        wb.close()
        self.output = self.root / "preview_xlsx"
        px, = self.parse(xlsx_path, office_picture=1)
        self.assertNotEqual(px["status"], "failed", px["warnings"])
        self.assertEqual(px["images"][0]["figure_index"], 1)
        self.assertTrue(px["images"][0]["media_part"].startswith("xl/media/"))

        deck = Presentation()
        slide = deck.slides.add_slide(deck.slide_layouts[6])
        slide.shapes.add_picture(io.BytesIO(box_bytes), Inches(1), Inches(1))
        pptx_path = self.root / "pic.pptx"
        deck.save(str(pptx_path))
        self.output = self.root / "preview_pptx"
        pp, = self.parse(pptx_path, office_picture=1)
        self.assertNotEqual(pp["status"], "failed", pp["warnings"])
        self.assertEqual(pp["images"][0]["figure_index"], 1)
        self.assertTrue(pp["images"][0]["media_part"].startswith("ppt/media/"))


if __name__ == "__main__":
    unittest.main(verbosity=2)

