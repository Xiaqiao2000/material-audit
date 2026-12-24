"""Regressions for binary Word evidence locations. All documents are synthetic."""
import shutil
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

from docx import Document
from docx.enum.style import WD_STYLE_TYPE

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "parser-py"))
if sys.version_info < (3, 10):
    raise unittest.SkipTest("The lightweight Word reader requires Python 3.10 or later")
from legacy_doc import cached_toc_entries, convert_word, omit_automatic_tocs
from parser_cli import word_row_text


class LegacyWordTests(unittest.TestCase):
    def test_only_complete_generated_toc_is_omitted(self):
        field = "\x13 TOC \\o \"1-3\" \x14第一节\t\x13 PAGEREF target \x141\x15\r第二节\t2\r\x15"
        entries = list(cached_toc_entries("标题\r" + field + "\f正文"))
        self.assertEqual([["第一节\t1", "第二节\t2"]], entries)
        self.assertEqual([], list(cached_toc_entries("手工正文" + field + "仍有正文")))
        self.assertEqual([], list(cached_toc_entries(field[:-1])))

        doc = Document()
        style = doc.styles.add_style("TOC 1", WD_STYLE_TYPE.PARAGRAPH)
        doc.add_paragraph("手工目录样式正文", style)
        for line in entries[0]:
            doc.add_paragraph(line, style)
        doc.add_paragraph("正文")
        omit_automatic_tocs(doc, entries)
        self.assertEqual(["手工目录样式正文", "正文"], [p.text for p in doc.paragraphs])

        for line in entries[0] * 2:
            doc.add_paragraph(line, style)
        before = [p.text for p in doc.paragraphs]
        omit_automatic_tocs(doc, entries)
        self.assertEqual(before, [p.text for p in doc.paragraphs])

    @unittest.skipUnless(shutil.which("soffice") or shutil.which("libreoffice"),
                         "a development DOC writer is needed to generate the binary fixture")
    def test_binary_doc_preserves_merged_and_nested_cells(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            doc = Document()
            style = doc.styles.add_style("TOC 1", WD_STYLE_TYPE.PARAGRAPH)
            doc.add_paragraph("人工目录正文", style)
            table = doc.add_table(rows=3, cols=3)
            table.cell(0, 0).merge(table.cell(0, 2)).text = "合并标题"
            table.cell(1, 0).merge(table.cell(2, 0)).text = "纵向合并"
            table.cell(1, 1).text = table.cell(1, 2).text = "同一内容"
            cell = table.cell(2, 1)
            cell.text = "表前"
            inner = cell.add_table(rows=1, cols=2)
            inner.cell(0, 0).text, inner.cell(0, 1).text = "内一", "内二"
            cell.paragraphs[-1].text = "表后"
            doc.add_paragraph("结束")
            doc.save(root / "source.docx")
            subprocess.run([shutil.which("soffice") or shutil.which("libreoffice"),
                            "-env:UserInstallation=" + (root / "profile").as_uri(), "--headless",
                            "--convert-to", "doc", "--outdir", str(root), str(root / "source.docx")],
                           check=True, capture_output=True, timeout=90)
            convert_word(root / "source.doc", root / "converted.docx")
            start, result, end = Document(root / "converted.docx").iter_inner_content()
            self.assertEqual(("人工目录正文", "结束"), (start.text, end.text))
            self.assertEqual(["合并标题", "纵向合并 | 同一内容 | 同一内容", "表前\n内一 | 内二\n表后"],
                             [word_row_text(result, row) for row in result.rows])


if __name__ == "__main__":
    unittest.main()
