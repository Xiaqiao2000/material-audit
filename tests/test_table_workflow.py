"""Table semantics and scoring against an isolated service and a loopback fixture."""
import io
import hashlib
from collections import Counter
import json
import os
import time
import uuid
import zipfile

from docx import Document
from openpyxl import Workbook

from test_strict_review import STRICT, StrictCase
from test_table_grid import level_table
from test_document_center import ROOT, multipart
from test_workflow import call, make_user, upload_files, wait


def matrix(label, bad=False):
    # Parallel lanes, merged subtotals, unused rows and a cached formula.
    book = Workbook()
    s = book.active
    s.cell(1, 1, label)
    s.merge_cells("A1:T1")
    for col in range(1, 7):
        s.cell(2, col, '信息' + str(col))
        s.merge_cells(start_row=2, end_row=3, start_column=col, end_column=col)
        s.cell(4, col, '合成')
        s.merge_cells(start_row=4, end_row=9, start_column=col, end_column=col)
    refs = []
    for j, groups in [(7, [(4, [9, 9]), (6, [9, 9])]),
                      (11, [(4, [8, 8, None]), (7, [8]), (8, [8, 8])]),
                      (15, [(4, [5, 4]), (6, [4]), (7, [4, None])])]:
        s.cell(2, j, '组' + str(j))
        s.merge_cells(start_row=2, end_row=2, start_column=j, end_column=j + 3)
        for k, name in enumerate(['归属', '内容', '核定', '分组合计']):
            s.cell(3, j + k, name)
        for start, values in groups:
            s.cell(start, j, '区域' + str(start))
            for v in (j, j + 3):
                if len(values) > 1:
                    s.merge_cells(start_row=start, end_row=start + len(values) - 1, start_column=v, end_column=v)
            s.cell(start, j + 3, sum(x or 0 for x in values))
            for row, v in enumerate(values, start):
                if v is not None:
                    s.cell(row, j + 1, '事项' + str(row) + '（10点）\n达标给10点，其他按情况核定。')
                    refs.append(s.cell(row, j + 2, v).coordinate)
    for i, j in ((8, 7), (9, 7), (9, 15)):
        for k in range(4):
            s.cell(i, j + k, "——")
    s.cell(2, 19, '汇总')
    s.merge_cells('S2:S3')
    s.merge_cells('S4:S9')
    if bad:
        refs[-1] = refs[-2]  # same value, different cell; a sum alone cannot catch this
    s.cell(4, 19, '=SUM(' + ','.join(refs) + ')')
    buf = io.BytesIO()
    book.save(buf)
    out = io.BytesIO()
    with zipfile.ZipFile(buf) as src, zipfile.ZipFile(out, "w") as dst:
        for name in src.namelist():
            data = src.read(name)
            if name.endswith('/sheet1.xml'):
                assert data.count(b'</f><v></v>') == 1
                data = data.replace(b'</f><v></v>', b'</f><v>93</v>')
            dst.writestr(name, data)
    return out.getvalue()


def add_symbol_grid(doc, label, mode):
    grid = doc.add_table(rows=19, cols=2)
    grid.cell(0, 0).merge(grid.cell(0, 1)).text = label
    grid.cell(1, 0).text = "组别"
    grid.cell(1, 1).text = "去向" if mode == "nolegend" else "去向（√外勤，×暂缓，○内勤）"
    for j in range(17):
        grid.cell(j+2, 0).text = "符号明细乙" if j == 8 else "明细甲" + str(j)
        grid.cell(j+2, 1).text = "√" if j < 8 else "○"


def select_score_evidence(case, options):
    """Opt into the evidence phase being fault-injected, even on a re-audit."""
    tag = next(t for t in call("GET", "/tags", case.owner)["items"] if not t["is_global"])
    version = call("POST", "/rule-versions", case.owner, dict(
        tag_id=tag["id"], name=case.run_name + "-score"))["id"]
    path = "/rule-versions/" + version
    point = call("POST", path + "/points", case.owner, dict(
        code="R-E03", title="评分事实支撑", category="评分", rule_type="custom", severity="normal",
        standard="核查每项评分事实的佐证。", suggestion="请补充评分记录。"))
    call("POST", path + "/publish", case.owner, {})
    options["selections"] = [dict(tag_id=tag["id"], version_id=version, point_ids=[point["id"]])]


class TableWorkflow(StrictCase):
    def setup_data(self, mode='ok', extended=False):
        self.run_name = 'strict-grid-' + mode + '-' + uuid.uuid4().hex[:8]
        if 'ledger' in mode:
            book = (self.run_name + "\n分组,次数,具体项目\n区域甲,2,甲\n区域乙,0,乙\n").encode()
            ext = '.csv'
        elif 'matrix' in mode:
            book, ext = matrix(self.run_name, 'bad' in mode), '.xlsx'
        else:
            doc = level_table()
            doc.tables[0].cell(0, 0).text = self.run_name
            if mode == "badtotal":
                doc.tables[0].cell(5, 6).text = "11"
            if "legend" in mode:
                add_symbol_grid(doc, self.run_name, mode)
            data = io.BytesIO()
            doc.save(data)
            book, ext = data.getvalue(), '.docx'
        main, other, contract = [self.run_name + s for s in (ext, '.record.txt', '.contract.txt')]
        records = ['总结共巡检两次。']
        if extended:
            records += [str(i) + '核' * 650 for i in range(90)]
        records.extend(['明细仅巡检一次。', '末片签收。'])
        raw = [(main, book), (other, '\n'.join(records).encode()), (contract, '合同要求。'.encode())]
        upload = upload_files(self.owner, raw)
        info = wait(self.owner, "/records/" + upload["operation_id"])
        self.ids = {f["name"]: f["material_id"] for f in info["files"]}
        self.main = self.ids[main]
        self.other_id = self.ids[other]
        model = call("POST", "/models", self.owner, dict(
            base_url=os.environ["AUDIT_TEST_GATEWAY"], model_id="strict-review-fixture",
            max_retries=0, max_concurrency=2, context_window=65536, max_tokens=8192))
        return dict(STRICT, material_ids=[self.main, self.other_id], model_id=model["id"],
                    contract_material_ids=[self.ids[contract]])

    def incomplete_table(self, path):
        progress = wait(self.owner, path + "/progress")
        self.assertLess(progress["percent"], 100)
        self.assertEqual((progress["table_state"], progress["coverage_state"]), ("pending", "incomplete"))
        self.assertNotEqual(progress["status"], "completed")
        report = call("GET", path, self.owner)
        self.assertTrue(report["summary"]["manual_review_required"])
        self.assertEqual(report["table_review"]["state"], "pending")
        self.assertEqual(report["coverage"]["state"], "incomplete")
        self.assertNotIn("table_checks", report)
        for endpoint in ("/records?view=audit", "/ai-tasks?recent=1"):
            row = next(r for r in call("GET", endpoint, self.owner)["items"] if r.get("audit_id") == report["id"])
            self.assertEqual(row["table_state"], "pending")
            self.assertLess(row.get("percent", 0), 100)

    def test_grades_preserve_anchors_and_evidence(self):
        path = self.submit(self.setup_data())
        report = self.finish(path)
        self.assertNotIn("table_checks", report)
        table, = report["table_review"]["tables"]
        self.assertEqual((table["computed"], table["state"]), ("10", "complete"))
        self.assertEqual([(v["level"], v["level_source"]) for v in table["items"]],
                         [("乙", "derived"), ("甲", "derived"), ("乙", "derived")])
        self.assertEqual([v.get("group_cell") for v in table["items"]], ["R3C1", "R3C1", None])
        self.assertEqual(report["summary"]["score_doubts"], 1)
        self.assertEqual(table["items"][0]["judgment"], "conflict")
        refs = table["items"][0]["citations"]
        self.assertTrue({"R2C5", "R3C5", "R3C7", "R3C1"}.issubset({r.get("cell") for r in refs}))
        self.assertEqual({c["snapshot_file_id"] for c in refs}, {self.main, self.other_id})
        self.assertTrue(any("明细仅巡检一次" in c["quote"] for c in refs))
        for file_id in (self.main, self.other_id):
            url = f"{path}/snapshots/{file_id}/text"
            call("GET", url, self.other, expected=404)
            loc = {s["id"]: s["text"] for s in call("GET", url, self.owner)["items"]}
            for ref in refs:
                if ref["snapshot_file_id"] == file_id:
                    self.assertEqual(ref["quote"], loc[ref["segment_id"]][ref["start"]:ref["end"]])
        trace = self.trace()
        self.assertTrue(all(trace["rubric"]))
        self.assertEqual(trace["maps"], [6])
        self.assertEqual(len(trace["score_review"]), 1)
        rows = [r for b in trace["verifying"] for r in b["contexts"]]
        self.assertTrue(any(r["row"] == 4 and r["header"] and r["merged"] and r["scores"] == 1 for r in rows))

    def test_symbol_legend_binds_to_both_original_and_evidence(self):
        path = self.submit(self.setup_data("legend"))
        report = self.finish(path)
        scores, marks = report["table_review"]["tables"]
        groups = marks["symbols"]
        self.assertEqual([(r["symbol"], len(r["rows"])) for r in groups], [("√", 8), ("○", 9)])
        self.assertEqual(groups[1]["rows"], list(range(11, 20)))
        self.assertEqual([r["legend"]["quote"] for r in groups], ["√外勤", "○内勤"])
        self.assertEqual(groups[1]["example"]["cell"], "R11C2")
        self.assertEqual(groups[1]["legend"]["cell"], "R2C2")
        row = scores["items"][1]
        self.assertEqual(row["judgment"], "support")
        refs = [row["citations"][i-1] for i in row["evidence_refs"]]
        self.assertTrue(any("符号明细乙" in c["quote"] for c in refs))
        self.assertTrue(any(c["quote"] == "○内勤" for c in refs))
        url = f"{path}/snapshots/{self.main}/text"
        raw = {s["id"]: s["text"] for s in call("GET", url, self.owner)["items"]}
        for c in refs + [r[k] for r in groups for k in ("legend", "example")]:
            self.assertEqual(c["quote"], raw[c["segment_id"]][c["start"]:c["end"]])
        counts = [sum(x["symbols"] for x in w["contexts"]) for w in self.trace()["verifying"]]
        self.assertTrue(counts)
        self.assertTrue(all(n == 17 for n in counts))

    def test_missing_partial_and_invented_legends_stay_incomplete(self):
        for mode in ("nolegend", "droplegend", "wronglegend"):
            path = self.submit(self.setup_data(mode))
            self.incomplete_table(path)
            table = call("GET", path, self.owner)["table_review"]["tables"][1]
            self.assertEqual(table["state"], "pending")
            self.assertTrue(any("图例" in s for s in table["pending"]))
            self.assertEqual([len(x["rows"]) for x in table["symbols"]], [8, 9])
            self.assertTrue(all(not x.get("legend") for x in table["symbols"]))

    def test_matrix_evaluates_all_three_groups_and_sum_references(self):
        for mode in ("matrix", "matrixbad"):
            report = self.finish(self.submit(self.setup_data(mode)))
            info = report["table_review"]
            self.assertEqual((info["reviewed_items"], info["total_items"]), (13, 13))
            t, = info["tables"]
            self.assertEqual((t["computed"], len(t["totals"])), ("93", 9))
            self.assertEqual([(j["actual"], j["count"]) for j in t["columns"]], [(9, 4), (13, 5), (17, 4)])
            self.assertEqual(t["totals"][-1]["formula_matches"], mode == "matrix")
            self.assertEqual(info["differences"], int(mode != "matrix"))

    def test_wrong_total_is_a_business_difference(self):
        report = self.finish(self.submit(self.setup_data("badtotal")))
        self.assertEqual(report["summary"]["score_differences"], 1)
        self.assertTrue(report["summary"]["manual_review_required"])

    def test_omitted_item_bad_batch_and_missing_evidence_never_complete(self):
        for mode in ("drop", "missitem", "wrongref", "wrongbatch", "matrixomitlane"):
            path = self.submit(self.setup_data(mode))
            self.incomplete_table(path)
            first = self.trace()
            self.finish(self.submit(STRICT, path + "/retry"))
            second = self.trace()
            self.assertEqual(len(second["maps"]), 2 if mode in ("drop", "matrixomitlane") else 1)
            self.assertEqual(len(second["score_review"]), 1 if mode in ("drop", "matrixomitlane") else 2)
            if mode not in ("drop", "matrixomitlane"):
                self.assertEqual(first["reading"], second["reading"])
                self.assertEqual(first["verifying"], second["verifying"])

    def test_cross_windows_keep_both_sides(self):
        path = self.submit(self.setup_data("long", extended=True))
        report = self.finish(path)
        self.assertGreater(len(self.trace()["score_review"]), 1)
        self.assertTrue(self.trace()["score_synthesis"])
        self.assertTrue(all(self.trace()["rubric"]))
        item = report["table_review"]["tables"][0]["items"][0]
        self.assertEqual(item["judgment"], "conflict")
        self.assertEqual({v["judgment"] for v in item["observations"]}, {"support", "conflict"})
        sources = [item["citations"][i-1]["quote"] for v in item["observations"] for i in v["evidence_refs"]]
        self.assertTrue(any("明细仅巡检一次" in s for s in sources))
        self.assertTrue(any("总结共巡检两次" in s for s in sources))
        quotes = [v["quote"] for v in item["citations"]]
        self.assertTrue(any("总结共巡检两次" in q for q in quotes))
        self.assertTrue(any("明细仅巡检一次" in q for q in quotes))
        pending = self.submit(self.setup_data("conflictgap", extended=True))
        self.incomplete_table(pending)
        failed = call("GET", pending, self.owner)["table_review"]["tables"][0]["items"][0]
        self.assertNotIn("judgment", failed)
        self.assertEqual(len(failed["observations"]), 2)

    def test_cancel_during_mapping(self):
        path = self.submit(self.setup_data("slow"))
        deadline = time.monotonic() + 10
        while time.monotonic() < deadline:
            progress = call("GET", path + "/progress", self.owner)
            if progress["stage"] == "table_mapping":
                break
            time.sleep(.02)
        else:
            self.fail("table mapping not observed")
        call("POST", path + "/cancel", self.other, {}, expected=404)
        call("POST", path + "/cancel", self.owner, {})
        time.sleep(1)
        self.assertEqual(call("GET", path, self.owner)["status"], "cancelled")
        self.assertLess(call("GET", path + "/progress", self.owner)["percent"], 100)
        self.finish(self.submit(STRICT, path + "/retry"))

    def test_unknown_mapping_blocks_regular_auto_submit(self):
        manager, _, _ = make_user(self.admin, role="manager")
        project = call("POST", "/document-center/projects", self.admin, {"name": "评分" + uuid.uuid4().hex[:8]})["id"]
        call("PUT", "/approval-projects/" + project + "/assignment", self.admin, {"manager_id": manager["id"]})
        for mode in ("badheader", "unclear"):
            options = self.setup_data(mode)
            options.update(auto_submit=True, strict_full_text=False, project_id=project)
            options["model_id"] = call("POST", "/models", self.owner, {
                "base_url": os.environ["AUDIT_TEST_GATEWAY"], "model_id": "fixture", "max_retries": 0})["id"]
            path = self.submit(options)
            self.incomplete_table(path)
            source = "/approval-source/audit/" + path.split("/")[-1]
            review = call("GET", source, self.owner)
            self.assertIsNone(review["approval"])
            self.assertFalse(review["can_submit"])
            call("POST", source, self.owner, dict(project_id=project), expected=409)
            self.assertTrue(call("GET", path, self.owner)["can_resume_in_place"])

    def test_non_score_quantities_and_zero(self):
        path = self.submit(self.setup_data("ledgergap"))
        self.incomplete_table(path)
        info = self.finish(self.submit(STRICT, path + "/retry"))["table_review"]
        t, = info["tables"]
        self.assertEqual((t["kind"], t["other_numeric_columns"], info["total_items"]), ("ledger", [2], 0))
        self.assertNotIn("score_review", self.trace())
        self.assertNotIn("computed", t)

    def center_table(self, mode):
        self.run_name = "strict-grid-" + mode + "-" + uuid.uuid4().hex[:8]
        doc = level_table()
        doc.tables[0].cell(0, 0).text = self.run_name
        if mode == "badtotal":
            doc.tables[0].cell(5, 6).text = "11"
        buf = io.BytesIO()
        doc.save(buf)
        info = multipart("/documents", self.owner, {}, [("file", self.run_name + ".docx", buf.getvalue())])
        path = ROOT + "/documents/" + info["id"]
        for _ in range(100):
            if call("GET", path, self.owner)["parse_status"] == "parsed":
                break
            time.sleep(.08)
        else:
            self.fail("Document did not finish parsing")
        call("PUT", path, self.owner, dict(prompt="逐项核实表格结果。"))
        model = call("POST", "/models", self.owner, dict(base_url=os.environ["AUDIT_TEST_GATEWAY"],
                     model_id="document-score-fixture", max_retries=0, context_window=65536, max_tokens=8192))
        task = call("POST", path + "/reviews", self.owner, {"model_id": model["id"]}, uuid.uuid4().hex, 202)
        return ROOT + "/reviews/" + task["id"]

    def test_single_document_never_claims_external_proof(self):
        for mode in ("ok", "badtotal", "badheader"):
            path = self.center_table(mode)
            result = wait(self.owner, path)
            self.assertEqual(result["status"], "completed")
            report = result["report"]
            grid = report["table_review"]
            self.assertEqual(grid["scope"], "document")
            self.assertNotIn("model", result)
            self.assertNotIn("table_checks", result)
            self.assertNotIn("score_review", self.trace())
            self.assertNotIn("reviewed_items", grid)
            if mode != "badheader":
                self.assertIn("表格上下文有效", report["summary"])
                self.assertEqual(grid["tables"][0]["computed"], "10")
            else:
                self.assertEqual(result["table_state"], "pending")
                self.assertTrue(report["warnings"])
            if mode == "badtotal":
                self.assertEqual(report["findings"][0]["quote"], "11")
                self.assertEqual(report["findings"][0]["segment_id"], "s6")
            self.assertEqual(report["conclusion"], "pass" if mode == "ok" else "review")
            call("GET", path, self.other, expected=404)

    def regular(self, mode, auto=False):
        options = self.setup_data(mode)
        options.update(strict_full_text=False, auto_submit=auto)
        options["model_id"] = call("POST", "/models", self.owner, {
            "base_url": os.environ["AUDIT_TEST_GATEWAY"], "model_id": "fixture", "max_retries": 0,
            "context_window": 65536, "max_tokens": 8192})["id"]
        return options

    def test_unselected_score_evidence_still_recalculates_each_row(self):
        path = self.submit(self.regular("badtotal"))
        progress = wait(self.owner, path + "/progress")
        result = call("GET", path, self.owner)
        review = result["table_review"]
        self.assertEqual((progress["table_state"], review["score_mode"]), ("complete", "arithmetic"))
        self.assertEqual(review["reviewed_items"], 3)
        self.assertTrue(any(t.get("differences") for t in review["tables"]))
        self.assertFalse(any(item.get("judgment") for t in review["tables"] for item in t.get("items", [])))
        self.assertFalse(self.trace().get("score_review"))
        self.assertFalse(self.trace().get("score_synthesis"))
        self.assertEqual(len(result["points"]), 4)

    def test_regular_resume_and_frozen_layout(self):
        options = self.regular("missitem")
        select_score_evidence(self, options)
        path = self.submit(options)
        self.incomplete_table(path)
        retry = self.submit({"auto_submit": False, "resume_full_text": True}, path + "/retry")
        self.assertEqual(wait(self.owner, retry + "/progress")["table_state"], "complete")
        self.assertEqual(call("GET", retry, self.owner)["table_review"]["reviewed_items"], 3)
        self.assertEqual(len(self.trace()["maps"]), 1)
        self.assertEqual(len(self.trace()["score_review"]), 2)
        params = dict(model_id=options["model_id"], auto_submit=False, selections=options["selections"])
        new = self.submit(params, retry + "/reaudit")
        self.assertEqual(wait(self.owner, new + "/progress")["table_state"], "complete")
        self.assertEqual(len(self.trace()["maps"]), 1)
        self.assertEqual(len(self.trace()["score_review"]), 3)
        other = call("POST", "/models", self.owner, {"base_url": os.environ["AUDIT_TEST_GATEWAY"],
                     "model_id": "fixture", "max_retries": 0})
        changed = self.submit(dict(params, model_id=other["id"]), retry + "/reaudit")
        self.assertEqual(wait(self.owner, changed + "/progress")["table_state"], "complete")
        self.assertEqual(len(self.trace()["maps"]), 2)
        # No child rewrites the parent's immutable incomplete result.
        self.incomplete_table(path)

    def test_regular_approval_keeps_scoring_exceptions(self):
        manager, assigned, _ = make_user(self.admin, role="manager")
        project = call("POST", ROOT + "/projects", self.admin, {"name": "评分记录" + uuid.uuid4().hex[:8]})["id"]
        call("PUT", "/approval-projects/" + project + "/assignment", self.admin, {"manager_id": manager["id"]})
        options = self.regular("badtotal", True)
        select_score_evidence(self, options)
        path = self.submit(dict(options, project_id=project))
        self.assertEqual(wait(self.owner, path + "/progress")["table_state"], "complete")
        result = call("GET", "/approval-source/audit/" + path.split("/")[-1], self.owner)["approval"]
        self.assertIsNotNone(result)
        approval = "/approvals/" + result["id"]
        report = call("GET", approval, assigned)
        items = [r for r in report["items"] if r["key"].startswith("table:")]
        self.assertEqual({r["verdict"] for r in items}, {"doubt", "fail"})
        self.assertTrue(all(r["required"] and r["citations"] for r in items))
        self.assertNotIn("table_checks", json.dumps(report))
        call("GET", approval, self.other, expected=404)

    def test_bulk_native_tables(self):
        self.check_bulk_tables(False)

    def test_full_delivery_layouts_and_41_points(self):
        self.check_bulk_tables(True)

    def check_bulk_tables(self, detailed):
        self.run_name = "strict-grid-bulk-" + uuid.uuid4().hex[:8]
        def filename(suffix):
            return self.run_name + "." + suffix
        doc = Document()
        table = doc.add_table(rows=21, cols=8)
        table.cell(0, 0).merge(table.cell(0, 7)).text = self.run_name
        for col, v in enumerate(["分类", "检验", "基准", "A", "B", "C", "D", "结果"]):
            table.cell(1, col).text = v
        for n in range(18):
            if n % 3 == 0:
                table.cell(n+2, 0).merge(table.cell(n+4, 0)).text = "合成" + str(n)
            for col, v in enumerate(["项目" + str(n), "6" if n < 10 else "5",
                                     "6" if n < 10 else "5", "5" if n < 10 else "4", "3", "0", "5"], 1):
                table.cell(n+2, col).text = v
        table.cell(20, 0).merge(table.cell(20, 6)).text = "合并"
        table.cell(20, 7).text = "90"
        if detailed:
            add_symbol_grid(doc, self.run_name, "legend")
            for i in range(16):
                grid = doc.add_table(rows=8, cols=4)
                grid.cell(0, 0).merge(grid.cell(0, 3)).text = self.run_name
                for n in range(1, 8):
                    for c in range(4):
                        grid.cell(n, c).text = f"样本{i}第{n}行字段{c}"
            # Formatting blocks must still reach the original-reading stage.
            for i in range(21):
                doc.add_table(rows=1, cols=1).cell(0, 0).text = f"单独版式{i}"
            for i in range(183):
                doc.add_paragraph(f"文字记录第{i}项，" + "合成内容" * 13)
        buf = io.BytesIO()
        doc.save(buf)
        raw = [(filename("score.docx"), buf.getvalue()), (filename("matrix.xlsx"), matrix(self.run_name))]
        for n in range(12):
            lines = [self.run_name, "项,执行,正常与否"]
            for i in range(23):
                mark = "☐是 ☑否" if (n, i) in ((0, 1), (3, 1), (5, 1), (5, 12)) else "☑是 ☐否"
                lines.append(f"组{n}事项{i},完成,{mark}")
            if detailed:
                lines.extend(f"分组{n},数据说明{j},抽检依据" for j in range(15))
                lines.extend(["分组,结论," + ("☐甲 ☑乙 ☐丙" if n in {0, 3, 5} else "☑甲 ☐乙 ☐丙"),
                              "分组,评价,☐甲 ☐乙 ☐丙 ☐丁 ☐戊"])
                self.assertEqual(len(lines), 42)
            raw.append((filename(str(n)+".csv"), "\n".join(lines).encode()))
        book = Workbook()
        sh = book.active
        sh.append([self.run_name])
        sh.append(["描述", "共享量"])
        sh.append(["共用明细甲", 12])
        sh.append(["共用明细乙", None])
        sh.merge_cells("B3:B4")
        buf = io.BytesIO()
        book.save(buf)
        raw.append((filename("log.xlsx"), buf.getvalue()))
        raw.extend([(filename("summary.txt"), ("\n".join("核对事项" + str(n) for n in range(75)) +
                                                "\n总结共巡检两次。").encode()),
                    (filename("records.txt"), "明细仅巡检一次。\n末片签收。".encode()),
                    (filename("notes.txt"), "供双方确认的版本。".encode()),
                    (filename("contract.txt"), "合同要求。".encode())])
        if detailed:
            for index, count, name in [(-3, 18, "records"), (-2, 7, "notes")]:
                lines = [self.run_name, "组,项目,记录,依据"]
                if name == "records":
                    lines.extend(["一,抽检,明细仅巡检一次。,日期", "二,确认,末片签收。,日期"])
                lines.extend(f"附录,字段{j},表单,样本" for j in range(count - len(lines)))
                raw[index] = (filename(name + ".csv"), "\n".join(lines).encode())
        op = upload_files(self.owner, raw)
        files = wait(self.owner, "/records/" + op["operation_id"])["files"]
        ids = {r["name"]: r["material_id"] for r in files}
        self.assertEqual(len(ids), 19)
        model = call("POST", "/models", self.owner, dict(
            base_url=os.environ["AUDIT_TEST_GATEWAY"], model_id="strict-review-fixture",
            max_retries=0, max_concurrency=2, context_window=65536, max_tokens=8192))
        data = dict(STRICT, material_ids=[ids[n] for n, _ in raw[:-1]],
                    contract_material_ids=[ids[raw[-1][0]]], model_id=model["id"])
        if detailed:
            from strict_scale import add_scale_rules
            add_scale_rules(self, data)
        started = time.monotonic()
        path = self.submit(data)
        report = self.finish(path, timeout=180)
        elapsed = time.monotonic()-started
        result, trace = report["table_review"], self.trace()
        self.assertEqual((result["total_items"], result["reviewed_items"], result["pending_tables"]), (31, 31, 0))
        self.assertEqual(len(trace["maps"]), 34 if detailed else 15)
        self.assertTrue(all(trace["rubric"]))
        self.assertEqual(sum(t["kind"]=="checklist" for t in result["tables"]), 13 if detailed else 12)
        scores = [t for t in result["tables"] if t["kind"]=="score"]
        self.assertCountEqual([t["computed"] for t in scores], ["90", "93"])
        for t in scores:
            item = t["items"][0]
            self.assertEqual(item["judgment"], "conflict")
            refs = item["citations"]
            neg = [r for r in refs if "☐是 ☑否" in r["quote"]]
            self.assertEqual((len(neg), len({r["snapshot_file_id"] for r in neg})), (4, 3))
            self.assertEqual(sum(r["quote"]=="12" and r.get("cell")=="R3C2" for r in refs), 1)
            if detailed:
                refs = t["items"][1]["citations"]
                self.assertTrue(any(c["quote"] == "○内勤" and c.get("cell") == "R2C2" for c in refs))
        print("synthetic scoring 18+1 %.3fs" % elapsed,
              {k:len(v) for k,v in trace.items() if k != "rubric"})
        if detailed:
            self.check_layout_receipts(path, report, ids, trace)

    def check_layout_receipts(self, path, report, ids, trace):
        expected = Counter()
        marks = empty = 0
        points = {p["id"] for p in report["points"]}
        self.assertEqual(len(points), 41)
        for name, file_id in ids.items():
            page = 1
            while True:
                snap = call("GET", f"{path}/snapshots/{file_id}/text?page={page}&page_size=50", self.owner)
                for s in snap["items"]:
                    text = s["text"]
                    expected[(name, hashlib.sha256(text.encode()).hexdigest())] += 1
                    if name.endswith(".csv"):
                        marks += len(s["locator_meta"].get("checkboxes", []))
                        empty += int("☐甲 ☐乙 ☐丙 ☐丁 ☐戊" in text)
                    part, = s["review_parts"]
                    self.assertEqual((part["start"], part["end"]), (0, len(text)))
                    self.assertCountEqual([p["point_id"] for p in part["point_checks"]], points)
                if page * 50 >= snap["total"]:
                    break
                page += 1
        self.assertEqual((marks, empty), (648, 12))
        self.assertEqual(sum(expected.values()), 991)
        received = {p: Counter() for p in points}
        for b in trace["verifying"]:
            for p in b["points"]:
                received[p].update(tuple(x) for x in b["units"])
        for rows in received.values():
            self.assertEqual(rows, expected)
        self.assertEqual(report["coverage"]["rule_review"]["checked_pairs"], 991 * 41)
        self.assertCountEqual(trace["synthesizing"], points)
