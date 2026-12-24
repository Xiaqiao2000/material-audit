"""Full-request coverage and warm contract reuse on a disposable loopback service."""
from collections import Counter
from http.server import ThreadingHTTPServer
import io
import threading
import uuid

from docx import Document
from test_evidence_index import LocalOracle
from test_strict_review import StrictCase
from test_workflow import call, upload_files, wait


class FullOracle(LocalOracle):
    def reply(self, task):
        if task["task"] == "table_map":
            return super().reply(task)
        assert task["task"] == "strict_synthesis" and task["shared_evidence_version"] == 1
        assert task["point_id"] == task["point"]["id"]
        assert task["fact_index"]["F"] and task["fact_index"]["D"]
        rows = task["evidence"]
        observed = []
        for start, end, file, batch, table in task["source_ranges"]:
            assert start == len(observed) + 1
            entry = task["file_inventory"][file - 1]
            assert entry["ref"] == file and entry["contract"] == (entry["name"] == self.server.contract)
            for index in range(start, end + 1):
                row = rows[index - 1]
                assert row[0] == index
                if table:
                    assert task["table_defs"][table - 1]["file"] == file
                observed.append((entry["name"], row[1]))
        assert len(observed) == len(rows)
        assert Counter(observed) == self.server.original
        marks, refs, covered = {}, [], 0
        for group, first, last in task["group_ranges"]:
            assert group == len(marks) + 1 and first == covered + 1 and first <= last
            marks[str(group)] = "S" + str(first)
            refs.append(first)
            covered = last
        assert covered == len(observed)
        notes, covered = [], 0
        for batch, first, last in task["batch_ranges"]:
            assert batch == len(notes) + 1 and first == covered + 1 and first <= last
            notes.append(f"核对合成批次{batch}内全部记录及要求。")
            covered = last
        assert covered == len(marks)
        if self.server.drop and task["point"].get("code") == "SH0":
            del marks["2"]
        return dict(point_id=task["point_id"], review_id=task["review_id"], group_checks=marks,
                    batch_notes=notes, verdict="doubt", reason="需查阅签认原件。",
                    reason_detail="台账日期已核，仍需确认签认。", suggestion="请查签认原件。", citations=refs)


class FullEvidence(StrictCase):
    def test_three_deliveries_and_contract(self):
        local = ThreadingHTTPServer(("127.0.0.1", 0), FullOracle)
        local.trace, local.errors, local.lock = [], [], threading.Lock()
        thread = threading.Thread(target=local.serve_forever, daemon=True)
        thread.start()
        self.addCleanup(local.server_close)
        self.addCleanup(thread.join, 5)
        self.addCleanup(local.shutdown)
        model = call("POST", "/models", self.owner, dict(base_url=f"http://127.0.0.1:{local.server_port}/v1",
                     model_id="shared-facts-fixture", text_protocol="standard", max_retries=0,
                     max_concurrency=2, context_window=65536, max_tokens=32768))
        tag = next(t for t in call("GET", "/tags", self.owner)["items"] if not t["is_global"])
        version = call("POST", "/rule-versions", self.owner, dict(tag_id=tag["id"], name=uuid.uuid4().hex))["id"]
        path = "/rule-versions/" + version
        points = [call("POST", path + "/points", self.owner, dict(
            code="SH"+str(i), title=f"合成条款 {i}", category="通用检查", rule_type="custom", severity="normal",
            standard="按原件日期和约定证明核对每项记录及签认。"))["id"] for i in range(4)]
        call("POST", path + "/publish", self.owner, {})
        materials, local.original = [], Counter()
        local.contract = "contract.docx"
        for number, name in enumerate(("first.docx", "second.docx", "third.docx", local.contract)):
            document = Document()
            if number == 1:
                table = document.add_table(rows=48, cols=2)
                for i in range(48):
                    left, right = (f"记录第{i}行", f"合成对象乙，2026年6月维护记录{i}号。") if i else ("巡检对象", "执行内容")
                    table.cell(i, 0).text, table.cell(i, 1).text = left, right
                    local.original[name, left + " | " + right] += 1
            else:
                for i in range(48):
                    text = (f"第{i}条约定，乙方应每月进行两次维护并提交报告，异常须闭环。" if number == 3
                            else f"合成对象{number}，第{i}条记录，2026年6月执行维护。")
                    if number == 0 and i < 2:
                        text = ("巡检服务记录评价表",
                                "巡检时间：2026-06-15 09:08 到场时间：2026-06-15 09:17")[i]
                    document.add_paragraph(text)
                    local.original[name, text] += 1
            buf = io.BytesIO()
            document.save(buf)
            materials.append((name, buf.getvalue()))
        result = wait(self.owner, "/records/" + upload_files(self.owner, materials)["operation_id"])
        self.assertEqual(result["status"], "completed")
        ids = {item["name"]: item["material_id"] for item in result["files"]}
        params = dict(auto_submit=False, model_id=model["id"],
                      material_ids=[ids[name] for name, _ in materials[:-1]], contract_material_ids=[ids[local.contract]],
                      selections=[dict(tag_id=tag["id"], version_id=version, selection_mode="explicit", point_ids=points)])
        for attempt in range(4):
            local.drop = attempt == 1
            local.trace.clear()
            if attempt >= 2:
                call("PUT", "/models/" + model["id"], self.owner, dict(enabled=attempt == 3))
            audit = self.submit(params) if attempt < 2 else self.submit({}, audit + "/resume")
            progress = wait(self.owner, audit+"/progress")
            report = call("GET", audit, self.owner)
            self.assertFalse(local.errors)
            paused = attempt == 2
            incomplete = local.drop or paused
            self.assertEqual(report["status"], "partial_success" if incomplete else "completed",
                             (attempt, progress.get("stage"), progress.get("coverage_state"), progress.get("synthesized_points"),
                              progress.get("reviewed_segments"), [r.get("diagnostic_code") for r in report["results"]]))
            self.assertFalse(report["auto_submit"])
            timeline, = [r for r in report["results"] if r["category"] == "timeline"]
            self.assertTrue(timeline["synthesis_review_required"])
            self.assertEqual(timeline["verdict"], "doubt")
            self.assertEqual(timeline["diagnostic_code"], "inspection_clock_order")
            self.assertEqual((timeline["reason"] + timeline.get("reason_detail", "")).count("早于到场时间 9 分钟"), 1)
            self.assertTrue(any("09:08" in c["quote"] and "09:17" in c["quote"] for c in timeline["citations"]))
            self.assertNotIn("shared_evidence_version", report)
            self.assertNotIn("inspection_clock_check", report)
            self.assertNotIn("section_checks", report)
            coverage = report["coverage"]
            info = coverage["rule_review"]
            self.assertEqual(coverage["reviewed_segments"], 192)
            self.assertEqual(info["total_units"], 192)
            shared = info["shared_evidence"]
            self.assertEqual(progress["shared_evidence"], shared)
            combined = call("GET", audit+"?view=combined", self.owner)
            self.assertEqual(combined["coverage"]["rule_review"]["shared_evidence"], shared)
            self.assertNotIn("shared_evidence_version", combined)
            self.assertNotIn("inspection_clock_check", combined)
            for endpoint in ("/ai-tasks?recent=1", "/records?view=audit"):
                listed = next(r for r in call("GET", endpoint, self.owner)["items"] if r.get("audit_id") == report["id"])
                self.assertEqual(listed["shared_evidence"], shared)
                record = call("GET", "/records/"+listed["id"], self.owner)
                self.assertEqual(record["shared_evidence"], shared)
                for view in (listed, record):
                    self.assertNotIn("section_checks", view)
                    self.assertNotIn("shared_evidence_version", view)
                    self.assertNotIn("inspection_clock_check", view)
            self.assertEqual(shared["contract_units"], 48)
            self.assertEqual(shared["delivery_units"], 144)
            self.assertEqual(shared["reused_contract_units"], 48 if attempt else 0)
            self.assertGreater(shared["fact_count"], 190)
            calls = [t for t, _ in local.trace if t["task"] != "table_map"]
            self.assertEqual(len(calls), [8, 8, 0, 1][attempt])
            self.assertEqual(len({t["point_id"] for t in calls}), len(calls))
            self.assertEqual(shared["direct_points"], 1 if attempt >= 2 else 8)
            self.assertEqual(info["synthesized_points"], 7 if incomplete else 8)
            self.assertEqual(info["checked_pairs"], info["total_groups"] * info["synthesized_points"])
            if incomplete:
                self.assertLess(progress["percent"], 100)
                self.assertFalse(call("GET", "/approval-source/audit/"+report["id"], self.owner)["can_submit"])
            else:
                self.assertEqual(progress["percent"], 100)
