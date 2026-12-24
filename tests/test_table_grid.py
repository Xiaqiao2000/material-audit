"""Native table geometry in the existing text/locator protocol."""
import json
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import unittest

from docx import Document
from openpyxl import Workbook

CLI = Path(__file__).resolve().parents[1] / 'parser-py' / 'parser_cli.py'


def level_table():
    book = Document()
    t = book.add_table(rows=6, cols=7)
    t.cell(0, 0).merge(t.cell(0, 6)).text = "合成分档表"
    for j, label in enumerate(["范围", "事项", "上限", "甲", "乙", "丙", "给分"]):
        t.cell(1, j).text = label
    t.cell(2, 0).merge(t.cell(3, 0)).text = "A | 😃"
    for i, values in enumerate([["样本一", "6", "6", "5", "3.5", "5"],
                                ["样本二", "4", "4", "3", "1.5", "4"],
                                ["无组别", "2", "2", "1", "0", "1"]], 2):
        for j, value in enumerate(values, 1):
            t.cell(i, j).text = value
    t.cell(5, 0).merge(t.cell(5, 5)).text = "合计"
    t.cell(5, 6).text = "10"
    return book


def matrix_sheet():
    book = Workbook()
    s = book.active
    s.append(["组合一", None, None, "组合二", None, None, "总数"])
    s.append(["条目", "实际", "组计", "条目", "实际", "组计", None])
    s.append(["项目甲（2.5）", 2.25, 3.25, "项目乙（5）", 4, 4, "=SUM(B3:B4,E3)"])
    s.append(["项目丙（1）", 1, None, "—", "—", "—"])
    for area in ["A1:C1", "D1:F1", "G1:G2", "C3:C4", "G3:G4"]:
        s.merge_cells(area)
    return book


class GridTests(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name)

    def parse(self, target):
        limits = dict(file_bytes=8000000, expanded_bytes=48000000, entries=32, depth=4)
        req = dict(version=1, path=str(target), name=target.name, output_dir=str(self.root / 'out'), limits=limits)
        r = subprocess.run([sys.executable, "-I", "-B", str(CLI)], input=json.dumps(req), text=True, capture_output=True, check=True)
        result = json.loads(r.stdout)["files"][0]
        self.assertNotEqual(result["status"], "failed", result["warnings"])
        for seg in result['segments']:
            self.assertIn("table", seg["locator_meta"])
        return result['segments']

    @staticmethod
    def cell(seg, col):
        return next(c for c in seg["locator_meta"]["table"]["cells"] if c["column"] == col)

    def value(self, seg, col):
        c = self.cell(seg, col)
        return seg["text"][c["start"]:c["end"]]

    def test_merged_and_blank_stay_distinct_without_rewriting_text(self):
        file = self.root / 'a.docx'
        level_table().save(file)
        rows = self.parse(file)
        self.assertEqual(rows[3]["text"], "样本二 | 4 | 4 | 3 | 1.5 | 4")
        self.assertEqual(self.cell(rows[0], 1)["colspan"], 7)
        self.assertEqual(self.cell(rows[2], 1)["rowspan"], 2)
        self.assertEqual(self.value(rows[2], 1), "A | 😃")
        self.assertEqual(self.value(rows[2], 2), "样本一")
        self.assertEqual(self.value(rows[3], 2), "样本二")
        self.assertEqual(self.value(rows[4], 2), "无组别")
        self.assertEqual(self.value(rows[5], 7), "10")

    def test_multiple_blocks_and_formula_cache(self):
        path = self.root / 'm.xlsx'
        matrix_sheet().save(path)
        rows = self.parse(path)
        self.assertEqual(self.cell(rows[0], 4)["colspan"], 3)
        self.assertEqual(self.cell(rows[1], 5)["column"], 5)
        self.assertEqual(self.cell(rows[2], 3)["rowspan"], 2)
        self.assertEqual(self.value(rows[2], 5), '4')
        total = self.cell(rows[2], 7)
        self.assertTrue(total["uncached"])
        self.assertEqual(total["sum"], [[3, 2, 4, 2], [3, 5, 3, 5]])

    def test_coordinate_and_mark_offsets(self):
        p = self.root / 's.csv'
        p.write_text('A,,B,C\n"项 | 目",,☐√在线,1.75\n', encoding='utf-8')
        seg = self.parse(p)[1]
        self.assertEqual(self.value(seg, 1), '项 | 目')
        self.assertEqual(self.value(seg, 3), '☑在线')
        self.assertEqual(self.value(seg, 4), '1.75')
        m = seg['locator_meta']
        self.assertEqual(m['checkboxes'][0]['offset'],self.cell(seg,3)['start'])

    def test_other_formulas_not_executed_or_sent(self):
        book = Workbook()
        sheet = book.active
        sheet.append(["列甲", "列乙"])
        sheet.append([1, "=A2*3"])
        path = self.root / 'm.xlsx'
        book.save(path)
        row = self.parse(path)[1]
        self.assertTrue(self.cell(row, 2)['formula_pending'])
        self.assertNotIn('A2*3', json.dumps(row))

    def test_styled_percentage_and_uncached_only_row(self):
        book = Workbook()
        sheet = book.active
        sheet.append(["基数", "权重"])
        sheet.append([5, 0.25])
        sheet["B2"].number_format = "0.00%"
        sheet.append([None, "=SUM(B2)"])
        path = self.root / "weight.xlsx"
        book.save(path)
        rows = self.parse(path)
        self.assertEqual(len(rows), 2)
        self.assertTrue(self.cell(rows[1], 2)["percent"])
        self.assertEqual(self.value(rows[1], 2), "0.25")
        self.assertIn("第 3 行", rows[0]["locator_meta"]["table"]["issue"])

    @unittest.skipUnless(shutil.which("soffice"), "requires spreadsheet fixture writer")
    def test_binary_excel_merged_group(self):
        book = Workbook()
        sheet = book.active
        sheet.append(["区域", "内容", "工作量"])
        sheet.append(["甲区", "A", 8])
        sheet.append([None, "B", 0])
        sheet.merge_cells("A2:A3")
        path = self.root / "groups.xlsx"
        book.save(path)
        subprocess.run([shutil.which("soffice"), "-env:UserInstallation=" + (self.root / "profile").as_uri(),
                        "--headless", "--convert-to", "xls", "--outdir", str(self.root), str(path)],
                       check=True, capture_output=True, timeout=90)
        rows = self.parse(path.with_suffix(".xls"))
        self.assertEqual(self.cell(rows[1], 1)["rowspan"], 2)
        self.assertEqual(self.value(rows[2], 2), "B")
        self.assertEqual(float(self.value(rows[2], 3)), 0)

    def test_slide_group_and_checkbox(self):
        from pptx import Presentation
        from pptx.util import Inches
        book = Presentation()
        slide = book.slides.add_slide(book.slide_layouts[6])
        grid = slide.shapes.add_table(3, 3, Inches(1), Inches(1), Inches(7), Inches(3)).table
        grid.cell(1, 0).merge(grid.cell(2, 0))
        for i, values in enumerate([["类型", "序号", "检查结果"], ["样本", "1", "☐选项甲 ☑选项乙"], [None, "2", "☑选项甲 ☐选项乙"]]):
            for j, value in enumerate(values):
                if value:
                    grid.cell(i, j).text = value
        p = self.root / "slide.pptx"
        book.save(p)
        rows = self.parse(p)
        self.assertEqual(self.cell(rows[1], 1)["rowspan"], 2)
        self.assertEqual(self.value(rows[2], 3), "☑选项甲 ☐选项乙")

    def test_html_header_spans(self):
        path = self.root / 'a.html'
        path.write_text('<table><tr><th rowspan="2">组</th><th colspan="2">项</th></tr>'
                        '<tr><td><input type=checkbox checked>甲</td><td>乙</td></tr></table>', encoding='utf-8')
        rows = self.parse(path)
        self.assertEqual(self.value(rows[1], 2), '☑甲')
        self.assertEqual(self.cell(rows[0], 1)['rowspan'], 2)
        self.assertEqual(self.cell(rows[0], 2)['colspan'], 2)
