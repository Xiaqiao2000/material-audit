"""Offline geometric regressions. No material or model configuration needed."""
import json
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest

from PIL import Image, ImageDraw, ImageFilter, ImageFont

PARSER = Path(__file__).resolve().parents[1] / "parser-py"
sys.path.insert(0, str(PARSER))
from checkboxes import detect_boxes


class CheckboxDetector(unittest.TestCase):
    def test_embedded_status_and_legend_need_independent_visual_context(self):
        status = Image.new("RGB", (420, 260), "white")
        draw = ImageDraw.Draw(status)
        for y in (48, 166):
            draw.ellipse((50, y, 67, y+17), fill="#169580")
            draw.text((86, y), "COMPLETED", fill="#107160")
        boxes = detect_boxes(status, embedded=True)["candidates"]
        self.assertEqual([c["source"] for c in boxes], ["status_dot"] * 2)
        self.assertTrue(all(c["tier"] == "weak" and c["state"] == "unknown" for c in boxes))
        draw.rectangle((75, 0, 419, 259), fill="white")
        self.assertTrue(all(c["source"] == "circle" for c in detect_boxes(status, embedded=True)["candidates"]))
        graph = Image.new("RGB", (600, 300), "white")
        draw = ImageDraw.Draw(graph)
        for x, color in [(310, "#235879"), (455, "white")]:
            draw.rectangle((x, 20, x+31, 51), fill=color, outline="#1e3447", width=3)
        self.assertEqual(detect_boxes(graph, embedded=True)["min_checkboxes"], 1)
        for y, color in [(96, "#235879"), (183, "#f6fafb")]:
            draw.rectangle((45, y, 525, y+38), fill=color, outline="#1e3447", width=3)
        hints = detect_boxes(graph, embedded=True)
        self.assertEqual(hints["min_checkboxes"], 0)
        self.assertEqual([c["source"] for c in hints["candidates"]], ["chart_key"] * 2)
        self.assertTrue(all(c["tier"] == "weak" and c["state"] == "unknown" for c in hints["candidates"]))
        self.assertEqual(detect_boxes(graph)["min_checkboxes"], 1)
        draw.line((459, 30, 465, 40, 482, 24), fill="black", width=3)
        self.assertNotIn("chart_key", [c["source"] for c in detect_boxes(graph, embedded=True)["candidates"]])

    def single(self, image):
        result = detect_boxes(image)
        self.assertTrue(result["check_selections"])
        self.assertEqual(result["detector_version"], 2)
        self.assertEqual(len(result["candidates"]), 1, result)
        box = result["candidates"][0]
        x1, y1, x2, y2 = box["bbox"]
        self.assertTrue(0 <= x1 < x2 <= 1 and 0 <= y1 < y2 <= 1)
        self.assertEqual(result["min_checkboxes"], int(box["tier"] == "strong"))
        return box

    def test_independent_frames_at_different_resolutions_and_reading_order(self):
        for side in (10, 14, 20, 34, 48, 70, 96):
            with self.subTest(side=side):
                im = Image.new("L", (side * 8, side * 4), 255)
                d = ImageDraw.Draw(im)
                width = max(1, side // 10)
                for n in range(3):
                    x, y = (1 + 2*n) * side, side + (1 if n == 0 else 0)
                    d.rectangle((x, y, x+side-1, y+side-1), outline=0, width=width)
                    if n == 0:
                        d.line((x+.12*side, y+.42*side, x+.36*side, y+.80*side, x+.9*side, y+.12*side),
                               fill=0, width=width)
                    if n == 2:
                        for a, b in ((.1, .9), (.9, .1)):
                            d.line((x+a*side, y+.12*side, x+b*side, y+.86*side), fill=0, width=width)
                result = detect_boxes(im)
                self.assertEqual(result["min_checkboxes"], 3, result)
                self.assertEqual([b["state"] for b in result["candidates"]], ["checked", "unchecked", "checked"])

    def test_table_rules_and_enclosed_glyphs_do_not_create_controls(self):
        im = Image.new("L", (410, 190), 255)
        d = ImageDraw.Draw(im)
        for x in range(10, 400, 40):
            d.line((x, 10, x, 170), fill=0, width=2)
        for y in range(10, 180, 40):
            d.line((10, y, 370, y), fill=0, width=2)
        # Hand-constructed text-like 日, 目, 田 and 口 with descenders.
        for i in range(4):
            x = 20 + i*40
            d.rectangle((x, 20, x+20, 40), outline=0, width=2)
            if i < 3:
                d.line((x, 30, x+20, 30), fill=0, width=2)
            if i == 1:
                d.line((x, 25, x+20, 25), fill=0)
            if i == 2:
                d.line((x+10, 20, x+10, 40), fill=0)
            if i == 3:
                for j in (0, 20):
                    d.line((x+j, 40, x+j, 43), fill=0)
        self.assertEqual(detect_boxes(im)["candidates"], [])
        d.rectangle((57, 58, 82, 83), outline=0, width=2)
        self.assertEqual(self.single(im)["state"], "unchecked")

    def test_open_enclosure_and_same_size_table_controls(self):
        im = Image.new("L", (180, 96), 255)
        d = ImageDraw.Draw(im)
        # Two short outer strokes, a partial cap and a returning foot.
        d.line([(17, 21), (17, 38)], fill=0, width=2)
        d.line([(24, 19), (34, 19), (34, 38), (30, 38)], fill=0, width=2)
        d.rectangle((22, 25, 29, 32), outline=0, width=1)
        self.assertEqual(detect_boxes(im)["candidates"], [])
        for x in (60, 80, 100, 120):
            d.line([(x, 19), (x, 79)], fill=0)
        for y in (19, 39, 59, 79):
            d.line([(60, y), (120, y)], fill=0)
        for x in (66, 86):
            d.rectangle((x, 25, x+7, 32), outline=0, width=1)
        d.line([(87, 28), (89, 30), (92, 26)], fill=0)
        boxes = detect_boxes(im)["candidates"]
        self.assertEqual([b["state"] for b in boxes], ["unchecked", "checked"])

    def test_half_enclosed_text_does_not_emit_even_weak_options(self):
        for name in ("Hiragino Sans GB.ttc", "STHeiti Light.ttc", "STHeiti Medium.ttc"):
            path = Path("/System/Library/Fonts") / name
            if not path.is_file():
                continue
            for size in (20, 22, 24, 26, 32, 36):
                font = ImageFont.truetype(str(path), size)
                for text in ("项目问题汇总", "访问并询问"):
                    with self.subTest(font=name, size=size, text=text):
                        im = Image.new("RGB", (910, 100), "white")
                        ImageDraw.Draw(im).text((48, 16), text, fill="black", font=font)
                        self.assertEqual(detect_boxes(im)["candidates"], [])

    def test_rotated_text_has_no_strong_or_weak_frames(self):
        faces = [Path("/System/Library/Fonts") / name for name in
                 ("Hiragino Sans GB.ttc", "STHeiti Light.ttc", "STHeiti Medium.ttc")]
        available = [path for path in faces if path.is_file()]
        if not available:
            self.skipTest("Requires a CJK system font for the rotated text fixture")
        for size in (13, 18, 24, 28, 36):
            page = Image.new("RGB", (1230, 396), "white")
            draw = ImageDraw.Draw(page)
            for j, path in enumerate(available):
                draw.text((48, 72+j*84), "文档验收开始时间日期  项目问题汇总  工作要求  统计表格  2026",
                          fill="black", font=ImageFont.truetype(str(path), size))
            for angle in (-2, 0, 2):
                with self.subTest(size=size, angle=angle):
                    rotated = page.rotate(angle, resample=Image.Resampling.BICUBIC, fillcolor="white")
                    result = detect_boxes(rotated)
                    self.assertTrue(result["check_selections"])
                    self.assertEqual(result["min_checkboxes"], 0)
                    self.assertEqual(result["candidates"], [])

    def test_printed_fonts_do_not_set_a_floor(self):
        paths = [Path("/System/Library/Fonts") / font for font in
                 ("Hiragino Sans GB.ttc", "STHeiti Light.ttc", "STHeiti Medium.ttc")]
        # Always exercise the built-in font, including on Linux without CJK fonts.
        for size in (12, 15, 22, 24, 26, 32, 36):
            fonts = [ImageFont.load_default(size=size)]
            fonts.extend(ImageFont.truetype(str(p), size) for p in paths if p.is_file())
            for n, font in enumerate(fonts):
                im = Image.new("RGB", (950, 110), "white")
                text = "TEST FILE 0123489" if n == 0 else "口日目田国中国围园图回甲由四日曰目理监口"
                ImageDraw.Draw(im).text((30, 10), text, fill="black", font=font)
                with self.subTest(font=n, size=size):
                    self.assertEqual(detect_boxes(im)["candidates"], [])

    @staticmethod
    def form(mark, gap=8, tilt=0):
        im = Image.new("L", (220, 90), 255)
        d = ImageDraw.Draw(im)
        d.rectangle((22, 20, 44, 42), outline=0, width=2)
        if mark == "overrun":
            d.line([(23, 30), (31, 38), (49, 15)], fill=0, width=2)
        elif mark == "cross":
            d.line([(25, 23), (41, 39)], fill=0, width=2)
            d.line([(25, 39), (41, 23)], fill=0, width=2)
        if tilt:
            im = im.rotate(tilt, center=(33, 31), fillcolor=255, resample=Image.Resampling.BICUBIC)
        ImageDraw.Draw(im).text((45 + gap, 21), "Select", fill=0)
        return im

    def test_mark_outside_the_border_and_nearby_text(self):
        for gap in (1, 2, 8):
            with self.subTest(gap=gap):
                box = self.single(self.form("overrun", gap))
                self.assertEqual(box["tier"], "weak")
                self.assertNotEqual(box["state"], "unchecked")
                self.assertEqual(self.single(self.form("empty", gap))["state"], "unchecked")
                for angle in (-3, 2, 3):
                    self.assertNotEqual(self.single(self.form("cross", gap, angle))["state"], "unchecked")
        for angle in (5, -5):
            self.assertEqual(self.single(self.form("cross", 8, angle))["tier"], "weak")

    def test_slanted_marked_frames_remain_visible_at_larger_scales(self):
        x, y = 32, 46
        for size in (22, 30, 36, 44, 54):
            width = max(2, size//12)
            for mark in ("cross", "overrun"):
                form = Image.new("L", (280, 160), 255)
                d = ImageDraw.Draw(form)
                d.rectangle((x, y, x+size, y+size), outline=0, width=width)
                if mark == "cross":
                    d.line([(x+3, y+3), (x+size-3, y+size-3)], fill=0, width=width)
                    d.line([(x+3, y+size-3), (x+size-3, y+3)], fill=0, width=width)
                else:
                    d.line([(x+1, y+int(.45*size)), (x+int(.41*size), y+int(.82*size)),
                            (x+size+5, y-5)], fill=0, width=width)
                for angle in (-5, -3, -2, 2, 3, 5):
                    for gap in (2, 8):
                        with self.subTest(size=size, angle=angle, gap=gap, mark=mark):
                            im = form.rotate(angle, center=(x+size//2, y+size//2),
                                             fillcolor=255, resample=Image.Resampling.BICUBIC)
                            ImageDraw.Draw(im).text((x+size+gap+1, y+5), "Select", fill=0)
                            box = self.single(im)
                            self.assertNotEqual(box["state"], "unchecked")
                            if box["source"] == "tilted":
                                self.assertEqual(box["tier"], "weak")

    def test_rotated_whole_line_with_empty_or_marked_frame(self):
        x, y = 90, 60
        for size in (14, 22, 34, 48):
            line = max(1, round(size/12))
            for marked in (False, True):
                row = Image.new("RGB", (420, 180), "white")
                d = ImageDraw.Draw(row)
                d.rectangle((x, y, x+size, y+size), outline="black", width=line)
                if marked:
                    d.line([(x+1, y+size*.45), (x+size*.4, y+size*.8),
                            (x+size*1.2, y-size*.2)], fill="black", width=line)
                d.text((x+size+10, y+1), "Select", fill="black")
                for angle in (-5, -3, -2, 0, 2, 3, 5):
                    with self.subTest(size=size, marked=marked, angle=angle):
                        im = row.rotate(angle, center=(x+size*.5, y+size*.5),
                                        resample=Image.Resampling.BICUBIC, fillcolor="white")
                        box = self.single(im)
                        self.assertNotEqual(box["state"], "unchecked" if marked else "checked")
                        if box["source"] == "tilted":
                            self.assertEqual((box["tier"], box["state"]), ("weak", "unknown"))

    def test_opencv_finds_rotated_contours_without_certifying_the_state(self):
        # Include a box crossing the boundary between two processing tiles.
        for size in (22, 34, 48):
            x, y = 490, 60
            line = max(1, round(size/12))
            for marked in (False, True):
                row = Image.new("RGB", (720, 180), "white")
                d = ImageDraw.Draw(row)
                d.rectangle((x, y, x+size, y+size), outline="black", width=line)
                if marked:
                    for a, b in ((.16, .84), (.84, .16)):
                        d.line([(x+size*.16, y+size*a), (x+size*.84, y+size*b)], fill="black", width=line)
                d.text((x+size+10, y+1), "Select", fill="black")
                for angle in (-12, -10, -8, 8, 10, 12):
                    with self.subTest(size=size, marked=marked, angle=angle):
                        im = row.rotate(angle, center=(x+size*.5, y+size*.5),
                                        resample=Image.Resampling.BICUBIC, fillcolor="white")
                        box = self.single(im)
                        self.assertEqual((box["source"], box["tier"], box["state"]),
                                         ("rotated", "weak", "unknown"))
                        x1, y1, x2, y2 = box["bbox"]
                        self.assertTrue(x1 < (x+size/2)/im.width < x2)
                        self.assertTrue(y1 < (y+size/2)/im.height < y2)

    def test_faint_blurred_filled_or_stamped_never_certified_by_geometry(self):
        im = Image.new("L", (160, 90), 255)
        d = ImageDraw.Draw(im)
        d.rectangle((20, 20, 50, 50), outline=198, width=2)
        self.assertEqual(self.single(im)["state"], "unknown")
        d.rectangle((20, 20, 50, 50), outline=0, width=2)
        d.line([(24, 34), (31, 44), (47, 24)], fill=190, width=2)
        self.assertEqual(self.single(im)["state"], "unknown")
        d.rectangle((20, 20, 50, 50), fill=0)
        self.assertEqual(self.single(im)["state"], "unknown")
        for radius in (1.6, 1.8, 2):
            blur = self.form("cross").filter(ImageFilter.GaussianBlur(radius))
            self.assertEqual(self.single(blur)["state"], "unknown")
        color = self.form("cross").convert("RGB")
        ImageDraw.Draw(color).ellipse((32, 24, 70, 54), outline="red", width=2)
        box = self.single(color)
        self.assertEqual((box["state"], box["source"]), ("unknown", "overlay"))

    def test_bare_tick_and_circle_are_only_weak_indications(self):
        im = Image.new("L", (280, 90), 255)
        d = ImageDraw.Draw(im)
        d.line((20, 35, 31, 50, 50, 20), fill=0, width=2)
        d.ellipse((100, 20, 130, 50), outline=0, width=2)
        result = detect_boxes(im)
        self.assertEqual(result["min_checkboxes"], 0)
        self.assertEqual([(b["source"], b["tier"], b["state"]) for b in result["candidates"]],
                         [("stroke", "weak", "unknown"), ("circle", "weak", "unknown")])

    def test_bounded_inventory_does_not_silently_lose_overflow(self):
        im = Image.new("L", (600, 560), 255)
        d = ImageDraw.Draw(im)
        for i in range(540):
            x, y = 5 + (i % 24)*24, 5 + (i // 24)*24
            d.rectangle((x, y, x+12, y+12), outline=0)
        result = detect_boxes(im)
        self.assertTrue(result["detector_truncated"])
        self.assertEqual(len(result["candidates"]), 512)
        self.assertEqual(result["min_checkboxes"], 540)


class SelectedPages(unittest.TestCase):
    def parse(self, path, **params):
        with tempfile.TemporaryDirectory() as out:
            request = dict(version=1, path=str(path), name=path.name, output_dir=out,
                           limits=dict(file_bytes=1000000, expanded_bytes=2000000, entries=20, depth=2), **params)
            result = subprocess.run([sys.executable, "-B", "-I", str(PARSER / "parser_cli.py")],
                                    input=json.dumps(request), capture_output=True, check=True, text=True)
            file, = json.loads(result.stdout)["files"]
            self.assertEqual(len(list(Path(out).glob("*.png"))), len(file["images"]))
            return file

    def test_undecodable_office_picture_is_an_image_gap_not_a_control(self):
        import io
        from zipfile import ZipFile
        from docx import Document

        stream = io.BytesIO()
        Image.new("RGB", (32, 32), "white").save(stream, format="PNG")
        doc = Document()
        doc.add_paragraph("保留正文")
        doc.add_picture(stream)
        buf = io.BytesIO()
        doc.save(buf)
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / "bad-picture.docx"
            with ZipFile(buf) as src, ZipFile(path, "w") as out:
                for name in src.namelist():
                    out.writestr(name, b"undecodable" if name.startswith("word/media/") else src.read(name))
            result = self.parse(path)
        self.assertEqual(result["status"], "parsed_with_warning")
        self.assertEqual(result["images"], [])
        self.assertEqual(result["checkbox_review"]["unknown"], 0)
        self.assertEqual([s["text"] for s in result["segments"]], ["保留正文"])
        self.assertTrue(any(w.startswith("嵌入图片 1") and "无法解码" in w for w in result["warnings"]))

    def test_page_selection_and_duplicate_or_invalid_requests(self):
        from pypdf import PdfWriter
        with tempfile.TemporaryDirectory() as tmp:
            pdf = Path(tmp) / "fixture.pdf"
            writer = PdfWriter()
            for i in range(3):
                writer.add_blank_page(100 + i, 180)
            writer.write(str(pdf))
            tiff = Path(tmp) / "fixture.tif"
            Image.new("L", (80, 80), 255).save(tiff, save_all=True,
                                               append_images=[Image.new("L", (80, 80), 200) for _ in range(2)])
            for path in (pdf, tiff):
                result = self.parse(path, pdf_pages=[3, 1])
                self.assertEqual(result["pages"], 3)
                self.assertEqual([im["page"] for im in result["images"]], [1, 3])
                self.assertTrue(all(im["check_selections"] and im["detector_version"] == 2
                                    and im["min_checkboxes"] == 0 for im in result["images"]))
                for pages in ([], [0], [4], [1, 1], [True], ["1"]):
                    invalid = self.parse(path, pdf_pages=pages)
                    self.assertEqual(invalid["status"], "failed")
                    self.assertEqual(invalid["images"], [])
            self.assertEqual(self.parse(pdf, pdf_page=1, pdf_pages=[2])["status"], "failed")
            self.assertEqual(self.parse(tiff, pdf_page=1)["status"], "failed")

    def test_undecodable_emf_wmf_and_standalone_svg_emit_structured_image_gaps(self):
        import io
        from zipfile import ZipFile
        from docx import Document
        from docx.oxml import parse_xml
        from docx.oxml.ns import nsdecls

        doc = Document()
        doc.add_paragraph("保留正文")
        p = doc.paragraphs[0]
        p._p.append(parse_xml(
            f'<w:r {nsdecls("w", "r", "a")}><w:drawing><a:blip r:embed="rIdEmf"/></w:drawing></w:r>'))
        p._p.append(parse_xml(
            f'<w:r {nsdecls("w", "r")} xmlns:v="urn:schemas-microsoft-com:vml">'
            '<w:pict><v:shape><v:imagedata r:id="rIdWmf"/></v:shape></w:pict></w:r>'))
        p._p.append(parse_xml(
            f'<w:r {nsdecls("w", "r", "a")} xmlns:asvg="http://schemas.microsoft.com/office/drawing/2016/SVG/main">'
            '<w:drawing><a:blip><a:extLst><a:ext uri="{96DAC541-7B7A-43D3-8B79-37D633B846F1}">'
            '<asvg:svgBlip r:embed="rIdSvg"/></a:ext></a:extLst></a:blip></w:drawing></w:r>'))
        buf = io.BytesIO()
        doc.save(buf)
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / "vectors.docx"
            with ZipFile(buf) as src, ZipFile(path, "w") as out:
                for name in src.namelist():
                    raw = src.read(name)
                    if name == "[Content_Types].xml":
                        ct_extra = (
                            b'<Default Extension="emf" ContentType="image/x-emf"/>'
                            b'<Default Extension="wmf" ContentType="image/x-wmf"/>'
                            b'<Default Extension="svg" ContentType="image/svg+xml"/>'
                        )
                        raw = raw.replace(b"</Types>", ct_extra + b"</Types>")
                    elif name == "word/_rels/document.xml.rels":
                        extra = (
                            b'<Relationship Id="rIdEmf" Target="media/vec1.emf" '
                            b'Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/image"/>'
                            b'<Relationship Id="rIdWmf" Target="media/vec2.wmf" '
                            b'Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/image"/>'
                            b'<Relationship Id="rIdSvg" Target="media/vec3.svg" '
                            b'Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/image"/>'
                        )
                        raw = raw.replace(b"</Relationships>", extra + b"</Relationships>")
                    out.writestr(name, raw)
                out.writestr("word/media/vec1.emf", b"\x01\x00\x00\x00fake-emf")
                out.writestr("word/media/vec2.wmf", b"\xd7\xcd\xc6\x9afake-wmf")
                out.writestr("word/media/vec3.svg", b'<svg xmlns="http://www.w3.org/2000/svg"><rect width="10" height="10"/></svg>')
            result = self.parse(path)
            # Single-figure preview of undecodable vector must fail cleanly
            self.assertEqual(self.parse(path, office_picture=1)["status"], "failed")
        self.assertEqual(result["status"], "parsed_with_warning")
        self.assertEqual(result["images"], [])
        self.assertEqual(result["checkbox_review"]["unknown"], 0)
        self.assertEqual([s["text"] for s in result["segments"]], ["保留正文"])
        gaps = result.get("image_gaps", [])
        self.assertEqual(len(gaps), 3)
        self.assertEqual([(g["figure_index"], g["format"], g["reason_code"], g["state"]) for g in gaps], [
            (1, "emf", "unsupported_vector_emf", "unknown"),
            (2, "wmf", "unsupported_vector_wmf", "unknown"),
            (3, "svg", "unsupported_vector_svg", "unknown"),
        ])
        self.assertEqual([g["locator_label"] for g in gaps], ["嵌入图片 1", "嵌入图片 2", "嵌入图片 3"])
        self.assertEqual([g["media_part"] for g in gaps],
                         ["word/media/vec1.emf", "word/media/vec2.wmf", "word/media/vec3.svg"])
        self.assertTrue(all(g["reason"] and g["remediation"] for g in gaps))
        for n in (1, 2, 3):
            self.assertTrue(any(w.startswith("嵌入图片 %d" % n) and "无法解码" in w for w in result["warnings"]))

    def test_svg_with_png_fallback_and_alternate_content_pictures_no_false_gaps(self):
        import io
        from zipfile import ZipFile
        from docx import Document
        from docx.oxml import parse_xml
        from docx.oxml.ns import nsdecls

        png1 = io.BytesIO()
        Image.new("RGB", (64, 64), "white").save(png1, format="PNG")
        png2 = io.BytesIO()
        Image.new("RGB", (80, 80), "white").save(png2, format="PNG")
        png3 = io.BytesIO()
        Image.new("RGB", (96, 96), "white").save(png3, format="PNG")

        doc = Document()
        p = doc.add_paragraph("图示说明")
        # 1) Standard Word SVG + PNG fallback pair inside <a:blip>
        p._p.append(parse_xml(
            f'<w:r {nsdecls("w", "r", "a")} xmlns:asvg="http://schemas.microsoft.com/office/drawing/2016/SVG/main">'
            '<w:drawing><a:blip r:embed="rIdPng1"><a:extLst><a:ext uri="{96DAC541-7B7A-43D3-8B79-37D633B846F1}">'
            '<asvg:svgBlip r:embed="rIdSvg1"/></a:ext></a:extLst></a:blip></w:drawing></w:r>'))
        # 2) mc:AlternateContent with Choice PNG and Fallback PNG (must NOT double-emit!)
        p._p.append(parse_xml(
            f'<w:r {nsdecls("w", "r", "a")} xmlns:mc="http://schemas.openxmlformats.org/markup-compatibility/2006" '
            'xmlns:v="urn:schemas-microsoft-com:vml">'
            '<mc:AlternateContent>'
            '<mc:Choice Requires="wps"><w:drawing><a:blip r:embed="rIdPng2"/></w:drawing></mc:Choice>'
            '<mc:Fallback><w:pict><v:shape><v:imagedata r:id="rIdPng2Fallback"/></v:shape></w:pict></mc:Fallback>'
            '</mc:AlternateContent></w:r>'))
        # 3) mc:AlternateContent with Choice SVG and Fallback PNG (prefers decodable PNG!)
        p._p.append(parse_xml(
            f'<w:r {nsdecls("w", "r", "a")} xmlns:mc="http://schemas.openxmlformats.org/markup-compatibility/2006" '
            'xmlns:v="urn:schemas-microsoft-com:vml">'
            '<mc:AlternateContent>'
            '<mc:Choice Requires="wps"><w:drawing><a:blip r:embed="rIdSvg3"/></w:drawing></mc:Choice>'
            '<mc:Fallback><w:pict><v:shape><v:imagedata r:id="rIdPng3"/></v:shape></w:pict></mc:Fallback>'
            '</mc:AlternateContent></w:r>'))
        buf = io.BytesIO()
        doc.save(buf)
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / "svg_fallback.docx"
            with ZipFile(buf) as src, ZipFile(path, "w") as out:
                for name in src.namelist():
                    raw = src.read(name)
                    if name == "[Content_Types].xml":
                        ct_extra = (
                            b'<Default Extension="png" ContentType="image/png"/>'
                            b'<Default Extension="svg" ContentType="image/svg+xml"/>'
                        )
                        raw = raw.replace(b"</Types>", ct_extra + b"</Types>")
                    elif name == "word/_rels/document.xml.rels":
                        extra = (
                            b'<Relationship Id="rIdPng1" Target="media/pair1.png" '
                            b'Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/image"/>'
                            b'<Relationship Id="rIdSvg1" Target="media/pair1.svg" '
                            b'Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/image"/>'
                            b'<Relationship Id="rIdPng2" Target="media/choice2.png" '
                            b'Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/image"/>'
                            b'<Relationship Id="rIdPng2Fallback" Target="media/fallback2.png" '
                            b'Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/image"/>'
                            b'<Relationship Id="rIdSvg3" Target="media/choice3.svg" '
                            b'Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/image"/>'
                            b'<Relationship Id="rIdPng3" Target="media/fallback3.png" '
                            b'Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/image"/>'
                        )
                        raw = raw.replace(b"</Relationships>", extra + b"</Relationships>")
                    out.writestr(name, raw)
                out.writestr("word/media/pair1.png", png1.getvalue())
                out.writestr("word/media/pair1.svg", b'<svg xmlns="http://www.w3.org/2000/svg"/>')
                out.writestr("word/media/choice2.png", png2.getvalue())
                out.writestr("word/media/fallback2.png", png2.getvalue())
                out.writestr("word/media/choice3.svg", b'<svg xmlns="http://www.w3.org/2000/svg"/>')
                out.writestr("word/media/fallback3.png", png3.getvalue())
            result = self.parse(path)
        self.assertEqual(result["status"], "parsed_with_warning", result["warnings"])
        self.assertEqual([s["text"] for s in result["segments"]], ["图示说明"])
        self.assertEqual(result.get("image_gaps", []), [])
        self.assertEqual([im["media_part"] for im in result["images"]],
                         ["word/media/pair1.png", "word/media/choice2.png", "word/media/fallback3.png"])
        self.assertEqual([im["figure_index"] for im in result["images"]], [1, 2, 3])
        self.assertFalse(any("无法解码" in w for w in result["warnings"]))


if __name__ == "__main__":
    unittest.main()
