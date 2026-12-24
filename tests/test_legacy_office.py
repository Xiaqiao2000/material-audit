"""Exercise the optional headless converter with genuine binary DOC/PPT/XLS inputs."""
import os
import shutil
import subprocess
import sys
import unittest
from pathlib import Path
from unittest.mock import patch
from zipfile import ZipFile
import test_parser

sys.path.insert(0, str(test_parser.CLI.parent))
from parser_cli import ParseLimit, Parser


def new_parser(folder):
    return Parser(dict(output_dir=str(folder), limits=dict(
        file_bytes=8 << 20, expanded_bytes=32 << 20, entries=30, depth=4)))


class LegacyFormats(unittest.TestCase):
    setUp = test_parser.ParserTests.setUp
    parse = test_parser.ParserTests.parse

    @unittest.skipUnless(shutil.which("libreoffice") or shutil.which("soffice"), "LibreOffice is optional")
    def test_binary_office(self):
        from docx import Document
        from openpyxl import Workbook
        from pptx import Presentation
        from pptx.util import Inches
        doc = Document()
        doc.add_paragraph("LegacyContractEvidence")
        doc.save(self.root / "word.docx")
        sheets = Workbook()
        sheets.active.append(["LegacySheetEvidence"])
        sheets.save(self.root / "sheet.xlsx")
        deck = Presentation()
        slide = deck.slides.add_slide(deck.slide_layouts[6])
        slide.shapes.add_textbox(Inches(1), Inches(1), Inches(4), Inches(1)).text = "LegacySlideEvidence"
        deck.save(str(self.root / "slides.pptx"))
        for original, ext, value in [("word.docx","doc","LegacyContractEvidence"),("sheet.xlsx","xls","LegacySheetEvidence"),("slides.pptx","ppt","LegacySlideEvidence")]:
            proc = subprocess.run([shutil.which("libreoffice") or shutil.which("soffice"), "-env:UserInstallation="+(self.root/"profile").as_uri(), "--headless","--convert-to",ext,"--outdir",str(self.root),str(self.root/original)], capture_output=True, text=True, timeout=90, check=True)
            path = (self.root/original).with_suffix("."+ext)
            self.assertTrue(path.exists(), proc.stdout)
            original_bytes = path.read_bytes()
            # The normal readers need to succeed even with an unusable fallback.
            with patch.dict(os.environ, AUDIT_LIBREOFFICE=str(self.root / "not installed")):
                result = self.parse(path)[0]
            self.assertEqual("parsed", result["status"], result["warnings"])
            self.assertTrue(any(value in s["text"] for s in result["segments"]), original)

            for trigger in ("error", "empty"):
                with self.subTest(ext=ext, trigger=trigger):
                    parser = new_parser(self.root / (ext + trigger))

                    def first_reader(row, *_):
                        if trigger == "error":
                            parser.segment(row, "private-partial", "text_line", "1", {})
                            parser.boxes.mark("unknown", "incomplete")
                            raise ValueError("private-error")
                        parser.segment(row, " \n", "text_line", "1", {})

                    office = shutil.which("libreoffice") or shutil.which("soffice")
                    with patch.object(parser, "legacy", side_effect=first_reader), \
                            patch.dict(os.environ, AUDIT_LIBREOFFICE=office):
                        recovered = parser.parse(path, "原始 资料." + ext.upper())
                    self.assertEqual(recovered["status"], "parsed_with_warning", recovered["warnings"])
                    self.assertIn("LibreOffice", "".join(recovered["warnings"]))
                    self.assertNotIn("private-", str(recovered))
                    self.assertEqual(recovered["checkbox_review"]["unknown"], 0)
                    self.assertEqual(sum(value in s["text"] for s in recovered["segments"]), 1)
                    self.assertEqual(parser.chars, sum(len(s["text"]) for s in recovered["segments"]))
                    self.assertEqual(path.read_bytes(), original_bytes)
                    self.assertFalse(list(parser.out.iterdir()))

    @unittest.skipUnless(shutil.which("libreoffice") or shutil.which("soffice"), "LibreOffice is optional")
    def test_export_inside_archive_keeps_path_and_original(self):
        zipped = self.root / "材料.zip"
        data = b"<html><table><tr><td>AuditSheet</td><td>73</td></tr></table></html>"
        with ZipFile(zipped, "w") as archive:
            archive.writestr("交付/服务台账.xls", data)
            archive.writestr("交付/其他.txt", "未转换")
        root, sheet, other = self.parse(zipped)
        self.assertEqual(root["status"], "raw_only")
        self.assertEqual(sheet["archive_path"], "交付/服务台账.xls")
        self.assertEqual((self.output / sheet["blob"]).read_bytes(), data)
        self.assertEqual(sheet["segments"][0]["text"], "AuditSheet | 73")
        self.assertEqual(len(sheet["segments"][0]["locator_meta"]["table"]["cells"]), 2)
        self.assertEqual(other["segments"][0]["text"], "未转换")
        self.assertEqual(other["warnings"], [])


class OfficeFallback(unittest.TestCase):
    def setUp(self):
        test_parser.ParserTests.setUp(self)
        self.parser = new_parser(self.output)
        self.path = self.root / "private-original.doc"
        self.path.write_bytes(br"{\rtf1\ansi PrivateDocument\par}")
        env = patch.dict(os.environ, AUDIT_LIBREOFFICE=sys.executable, PRIVATE_MARKER="private-content")
        env.start()
        self.addCleanup(env.stop)

    def test_only_legacy_and_only_when_no_text(self):
        def readable(row, *_):
            self.parser.segment(row, "0", "text_line", "1", {})
            row["warnings"].append("保留原提示")

        with patch.object(self.parser, "legacy", side_effect=readable), patch.object(
                self.parser, "convert_office") as convert:
            for ext in (".DOC", ".xls", ".ppt"):
                result = self.parser.parse(self.path, "原件" + ext)
                self.assertEqual(result["warnings"], ["保留原提示"])
                self.assertEqual(result["segments"][0]["text"], "0")
            for ext in (".docx", ".xlsx", ".pptx", ".pdf", ".txt"):
                self.parser.parse(self.path, "原件" + ext)
            convert.assert_not_called()

    def test_unavailable_program_keeps_original_and_pending_controls(self):
        def empty(row, *_):
            self.parser.segment(row, self.parser.boxes.mark("unknown", "office_picture"), "image", "1", {})

        for location in ("relative/soffice", str(self.root / "private-missing")):
            with self.subTest(location=location), patch.dict(os.environ, AUDIT_LIBREOFFICE=location), \
                    patch.object(self.parser, "legacy", side_effect=empty), patch("subprocess.run") as run:
                result = self.parser.parse(self.path, self.path.name)
                run.assert_not_called()
                self.assertEqual(result["status"], "parsed_with_warning")
                self.assertEqual(result["checkbox_review"]["unknown"], 1)
                self.assertIn("原解析未取得正文，未找到可执行的 LibreOffice", str(result["warnings"]))
                self.assertNotIn("private-", str(result["warnings"]))

    def test_resource_limits_are_not_bypassed(self):
        with patch.object(self.parser, "legacy", side_effect=ParseLimit("提取文本超出单任务限制")), \
                patch.object(self.parser, "convert_office") as convert:
            result = self.parser.parse(self.path, self.path.name)
            self.assertEqual(result["status"], "failed")
            self.assertEqual(result["warnings"], ["提取文本超出单任务限制"])
            convert.assert_not_called()

    def test_recovered_text_preserves_original_image_and_unlocated_controls(self):
        from PIL import Image

        def image_only(row, *_):
            self.parser.boxes.mark("unknown", "ppt_activex")
            self.parser.image(row, Image.new("RGB", (24, 24), "white"), 1)

        def converted(reader, row, *_):
            reader.segment(row, "补回正文", "ppt_slide", "幻灯片 1", {"slide": 1})

        with patch.object(self.parser, "legacy", side_effect=image_only), patch.object(
                Parser, "convert_office", converted):
            result = self.parser.parse(self.path, "原件.ppt")
        self.assertEqual(result["status"], "parsed_with_warning")
        self.assertEqual([s["text"] for s in result["segments"]], ["补回正文"])
        self.assertEqual(result["checkbox_review"]["unlocated"], 1)
        self.assertEqual(result["checkbox_review"]["unknown"], 1)
        image, = result["images"]
        self.assertGreater(self.parser.image_bytes, 0)
        self.assertEqual(self.parser.image_bytes, (self.output / image["blob"]).stat().st_size)
        self.assertIn("需要视觉模型", str(result["warnings"]))

    def test_conversion_failure_keeps_only_native_evidence(self):
        from PIL import Image

        def image_only(row, *_):
            self.parser.image(row, Image.new("RGB", (24, 24), "white"), 1)

        def interrupted(reader, row, *_):
            reader.segment(row, "private-partial", "ppt_slide", "1", {"slide": 1})
            reader.image(row, Image.new("RGB", (48, 48), "black"), 2)
            raise OSError("private-failure")

        with patch.object(self.parser, "legacy", side_effect=image_only), patch.object(
                Parser, "convert_office", interrupted):
            result = self.parser.parse(self.path, "原件.ppt")
        self.assertEqual(result["status"], "parsed_with_warning")
        self.assertEqual(result["segments"], [])
        self.assertNotIn("private-", str(result))
        image, = result["images"]
        self.assertEqual(image["page"], 1)
        self.assertEqual([p.name for p in self.output.iterdir()], [image["blob"]])
        self.assertEqual(self.parser.chars, 0)
        self.assertEqual(self.parser.image_bytes, (self.output / image["blob"]).stat().st_size)

    def test_no_plain_text_conversion_of_invalid_files(self):
        with patch.object(self.parser, "legacy", side_effect=ValueError("private-error")), \
                patch("subprocess.run") as run:
            for data in (b"", b"private-text", b"%PDF-invalid"):
                self.path.write_bytes(data)
                result = self.parser.parse(self.path, self.path.name)
                self.assertEqual(result["status"], "failed")
                self.assertIn("文件格式无法确认", str(result["warnings"]))
                self.assertNotIn("private-", str(result["warnings"]))
            run.assert_not_called()

    def test_failed_conversion_is_bounded_isolated_and_redacted(self):
        profiles = set()

        def simulate(cmd, **options):
            folder = Path(options["cwd"])
            profiles.add(folder)
            self.assertEqual(options["timeout"], 60)
            self.assertEqual(options["stdin"], subprocess.DEVNULL)
            self.assertEqual(options["stdout"], subprocess.DEVNULL)
            self.assertEqual(options["stderr"], subprocess.DEVNULL)
            self.assertNotIn("PRIVATE_MARKER", options["env"])
            self.assertIn("-env:UserInstallation=" + (folder / "profile").as_uri(), cmd)
            settings = (folder / "profile/user/registrymodifications.xcu").read_text()
            self.assertIn('oor:name="DisableMacrosExecution"', settings)
            self.assertIn('oor:name="BlockUntrustedRefererLinks"', settings)
            self.assertNotIn("private-", " ".join(cmd))
            output = folder / "source.docx"
            if mode == "timeout":
                raise subprocess.TimeoutExpired("private-error", 60)
            if mode == "permission":
                raise PermissionError("private-path")
            if mode == "limit":
                output.write_bytes(b"x" * (self.parser.max_total + 1))
            if mode == "link":
                output.symlink_to(self.path)
            if mode in ("empty", "error"):
                from docx import Document
                Document().save(output)
            if mode == "broken":
                output.write_bytes(b"private-invalid-zip")
            return subprocess.CompletedProcess(cmd, 1 if mode == "error" else 0)

        self.parser.max_total = 1 << 20
        cases = {"timeout": "转换超时", "permission": "转换失败", "limit": "超出限制",
                 "empty": "仍无可读正文", "error": "未生成有效文件", "missing": "未生成有效文件",
                 "link": "未生成有效文件", "broken": "转换失败"}
        for mode, message in cases.items():
            with self.subTest(mode=mode), patch.object(self.parser, "legacy", side_effect=ValueError("private-reader")), \
                    patch("subprocess.run", side_effect=simulate) as run:
                result = self.parser.parse(self.path, self.path.name)
                self.assertEqual(run.call_count, 1)
                self.assertEqual(result["status"], "failed")
                self.assertIn(message, str(result["warnings"]))
                self.assertNotIn("private-", str(result["warnings"]))
                self.assertFalse(result["segments"])
                self.assertFalse(list(self.output.iterdir()))
        self.assertEqual(len(profiles), len(cases))
        self.assertIn(b"PrivateDocument", self.path.read_bytes())


if __name__ == "__main__":
    unittest.main(verbosity=2)

