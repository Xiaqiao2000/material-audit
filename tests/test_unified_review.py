"""Exercise the single production submission path with synthetic originals."""
import json
import os
from pathlib import Path
import uuid

from test_strict_review import StrictCase
from test_workflow import call, make_user, wait


class UnifiedReview(StrictCase):
    def inputs(self, scenario, project=False):
        data = self.data(scenario)
        del data["strict_full_text"]
        if project:
            manager, _, _ = make_user(self.admin, role="manager")
            key = call("POST", "/document-center/projects", self.admin, dict(name=self.run_name))["id"]
            call("PUT", "/approval-projects/" + key + "/assignment", self.admin, dict(manager_id=manager["id"]))
            data.update(project_id=key, auto_submit=True)
        return data

    def report(self, path, complete=True):
        progress = wait(self.owner, path + "/progress")
        report = call("GET", path, self.owner)
        info = report["coverage"]["rule_review"]
        self.assertEqual(info["total_pairs"], 320)
        self.assertEqual(info["total_points"], 4)
        self.assertEqual(info["total_units"], 80)
        self.assertFalse(any(report.get(k) for k in ("can_fast_review", "can_strict_review", "can_reconcile")))
        for key in ("point_batches", "strict_digest", "strict_started", "strict_retry", "review_version", "retry_base"):
            self.assertNotIn('"' + key + '":', json.dumps(report))
        for endpoint in ("/ai-tasks?recent=1", "/records?view=audit"):
            rows = call("GET", endpoint, self.owner)["items"]
            record = next(r for r in rows if r.get("audit_id") == report["id"])
            for view in (record, progress):
                for key in ("checked_pairs", "total_pairs", "synthesis_state", "synthesized_points", "total_points"):
                    self.assertEqual(view[key], info[key])
                self.assertEqual(view["status"], report["status"])
                self.assertFalse(view.get("strict_full_text") or view.get("fast_full_text"))
        if complete:
            self.assertEqual((report["status"], progress["percent"]), ("completed", 100))
            self.assertEqual((info["completed_points"], info["synthesized_points"], info["checked_pairs"]), (4, 4, 320))
            self.assertEqual((info["state"], info["synthesis_state"]), ("complete", "complete"))
        else:
            self.assertLess(progress["percent"], 100)
            self.assertIn(progress["status"], ("partial_success", "failed"))
            self.assertEqual(info["synthesis_state"], "incomplete")
        return report

    def test_one_default_and_manual_approval(self):
        data = self.inputs("default", project=True)
        data["auto_submit"] = False
        call("POST", "/audits", self.owner, dict(data, fast_full_text=True), uuid.uuid4().hex, 422)
        path = self.submit(data)
        report = self.report(path)
        self.assertEqual(self.verify_originals(report, self.trace()), 320)
        self.check_snapshots(path, report)
        self.check_cross(report)
        self.assertEqual({r["category"]: r["diagnostic_code"] for r in report["results"] if r["method"] == "rule"},
                         self.local_findings)
        self.assertTrue(report["facts"])
        source = "/approval-source/audit/" + report["id"]
        self.assertTrue(call("GET", source, self.owner)["can_submit"])
        self.assertIsNone(call("GET", source, self.owner)["approval"])
        call("GET", source, self.other, expected=404)
        sent = call("POST", source, self.owner, dict(project_id=data["project_id"]))
        self.assertEqual(sent["project_id"], data["project_id"])
        self.assertEqual(len([i for i in sent["items"] if i["key"].startswith("point:")]), 4)
        self.assertNotIn("strict_digest", json.dumps(sent))

    def test_old_false_flags_and_reaudit_cannot_opt_out(self):
        data = self.inputs("reaudit")
        path = self.submit(dict(data, strict_full_text=False, fast_full_text=False, review_version=1))
        parent = self.report(path)
        self.assertEqual(self.verify_originals(parent, self.trace()), 320)
        child = self.report(self.submit(dict(model_id=data["model_id"], auto_submit=False), path + "/reaudit"))
        self.assertEqual(child["parent_audit_id"], parent["id"])
        self.assertEqual(child["model"], parent["model"])
        self.assertEqual(child["results"], parent["results"])
        self.assertEqual(len(self.trace()["synthesizing"]), 8)
        call("POST", path + "/retry", self.owner, dict(fast_full_text=True, auto_submit=False), uuid.uuid4().hex, 422)
        call("POST", path + "/retry", self.owner, dict(reconcile_disagreements=True, auto_submit=False),
             uuid.uuid4().hex, 409)

    def test_partial_point_recovery_preserves_every_other_receipt_and_explicit_rerun_is_fresh(self):
        path = self.submit(self.inputs("missing"))
        parent = self.report(path, False)
        failed, = [r["point_id"] for r in parent["results"] if r["verdict"] == "incomplete"]
        before = self.trace()
        child_path = self.submit(dict(point_ids=[], auto_submit=False), path + "/retry")
        child = self.report(child_path)
        self.assertEqual([p["id"] for p in child["points"]], [failed])
        after = self.trace()
        self.assertEqual(before["reading"], after["reading"])
        self.assertEqual(after["synthesizing"][len(before["synthesizing"]):], [failed])
        retried, = after["verifying"][len(before["verifying"]):]
        self.assertEqual(retried["points"], [failed])
        self.assertEqual(len(retried["units"]), 320 - parent["coverage"]["rule_review"]["checked_pairs"])
        merged = call("GET", child_path + "?view=combined", self.owner)
        self.assertTrue(merged["combined"])
        self.assertNotIn("strict_digest", json.dumps(merged))
        self.assertEqual([r for r in merged["results"] if r["point_id"] != failed],
                         [r for r in parent["results"] if r["point_id"] != failed])
        self.check_snapshots(child_path, merged)
        again = self.submit(dict(point_ids=[failed], auto_submit=False), child_path + "/retry")
        self.report(again)
        current = self.trace()
        rerun = current["verifying"][len(after["verifying"]):]
        self.assertTrue(all(b["points"] == [failed] for b in rerun))
        self.assertEqual(sum(len(b["units"]) for b in rerun), 80)
        self.assertEqual(current["synthesizing"][len(after["synthesizing"]):], [failed])
        self.assertEqual(current["reading"], after["reading"])
        self.check_snapshots(again, call("GET", again + "?view=combined", self.owner))
        for key in ("results", "coverage", "summary"):
            self.assertEqual(call("GET", path, self.owner)[key], parent[key])

    def test_missing_synthesis_blocks_approval_then_resumes_only_failed_point(self):
        data = self.inputs("synth", project=True)
        path = self.submit(data)
        parent = self.report(path, False)
        info = parent["coverage"]["rule_review"]
        self.assertEqual((info["checked_pairs"], info["synthesized_points"]), (320, 3))
        failed, = [r["point_id"] for r in parent["results"] if r["verdict"] == "incomplete"]
        source = "/approval-source/audit/" + parent["id"]
        self.assertIsNone(call("GET", source, self.owner)["approval"])
        self.assertFalse(call("GET", source, self.owner)["can_submit"])
        call("POST", source, self.owner, dict(project_id=data["project_id"]), expected=409)
        before = self.trace()
        child = self.report(self.submit(dict(point_ids=[failed]), path + "/retry"))
        self.assertEqual(self.trace(), {**before, "synthesizing": before["synthesizing"] + [failed]})
        approved = call("GET", "/approval-source/audit/" + child["id"], self.owner)["approval"]
        self.assertEqual(approved["project_id"], data["project_id"])
        self.assertEqual(len([r for r in approved["items"] if r["key"].startswith("point:")]), 4)

    def test_retry_reason_matches_report_and_sanitized_log(self):
        path = self.submit(self.inputs("auto"))
        report = self.report(path)
        issue, = [r for r in report["model_issues"] if r["stage"] == "strict_review"]
        self.assertEqual(issue["validation_code"], "checks_incomplete")
        self.assertEqual(issue["status"], 200)
        self.assertIn("缺少判定", issue["message"])
        self.assertEqual(report["model_retries"], 1)
        if os.getenv("AUDIT_TEST_LOG_DIR"):
            events = [json.loads(line) for log in Path(os.environ["AUDIT_TEST_LOG_DIR"]).glob("audit-runtime-*.log")
                      for line in log.read_text().splitlines()]
            attempts = [r for r in events if r.get("operation_id") == report["operation_id"]
                        and r.get("event") == "model.attempt" and r.get("stage") == "strict_review"]
            failed, = [r for r in attempts if r.get("validation_code") == "checks_incomplete"]
            self.assertEqual((failed["status"], failed["message"]), (200, issue["message"]))
            self.assertTrue(any(r["call_id"] == failed["call_id"] and r["attempt"] > failed["attempt"]
                                and r["reason"] == "ok" for r in attempts))
            self.assertNotIn("明细仅巡检一次", json.dumps(attempts, ensure_ascii=False))
