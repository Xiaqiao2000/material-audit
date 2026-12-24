"""Exercise live snapshots against a disposable service and a gated loopback model."""
import threading
import time
from unittest.mock import patch

import test_evidence_index as fixture
from test_strict_review import StrictCase
from test_workflow import call, make_user, wait


class LiveAudit(StrictCase):
    def setUp(self):
        fixture.EvidenceIndexWorkflow.setUp(self)
        fixture.EvidenceIndexWorkflow.upload(self)
        self.gate = threading.Event()
        self.waiting = threading.Event()
        self.calls = 0
        self.stop_at = "strict_synthesis"
        self.reject_first = False
        original = fixture.LocalOracle.reply

        def pause(handler, task):
            if task["task"] == self.stop_at:
                with self.local.lock:
                    self.calls += 1
                    first_synthesis = self.calls == 1 and self.stop_at == "strict_synthesis"
                if first_synthesis and self.reject_first:
                    return {}
                if not first_synthesis:
                    self.waiting.set()
                    if not self.gate.wait(30):
                        raise TimeoutError("unreleased test gate")
            return original(handler, task)

        hook = patch.object(fixture.LocalOracle, "reply", pause)
        hook.start()
        self.addCleanup(hook.stop)
        self.addCleanup(self.gate.set)

    def start(self):
        self.path = self.submit(dict(auto_submit=False, model_id=self.model,
                                     material_ids=self.materials, selections=[self.choice]))
        self.assertTrue(self.waiting.wait(15))

    def read(self, suffix=""):
        return call("GET", self.path + suffix, self.owner)

    def snapshot(self, status, completed):
        p, report = self.read("/progress"), self.read()
        self.assertEqual((status, status), (p["status"], report["status"]))
        for field in ("results_version", "point_states", "remaining_points", "pending_tables"):
            self.assertEqual(p[field], report[field])
        self.assertEqual(p["remaining_points"], 11 - completed)
        self.assertEqual([x["id"] for x in report["points"]],
                         [x["point_id"] for x in p["point_states"]])
        self.assertEqual(len(p["point_states"]), 11)
        self.assertFalse(set(p) & {"results", "materials", "points", "table_review", "point_batches"})
        done = {x["point_id"] for x in p["point_states"] if x["state"] == "completed"}
        self.assertEqual(len(done), completed)
        if status == "running":
            self.assertEqual(done, {x["point_id"] for x in report["results"]})
            records = call("GET", "/records?view=audit&q=%23" + report["id"][:8], self.owner)
            listed, = [r for r in records["items"] if r.get("audit_id") == report["id"]]
            for key in ("pass", "fail", "missing", "doubt", "not_applicable", "incomplete"):
                self.assertEqual(listed["summary"].get(key, 0), report["summary"][key], key)
            self.assertEqual(sum(report["summary"][k] for k in
                                 ("pass", "fail", "missing", "doubt", "not_applicable")), completed)
            self.assertEqual(report["summary"]["incomplete"], 0)
            self.assertLess(p["percent"], 100)
        self.assertFalse(any("strict_digest" in x for x in report["results"]))
        self.assertFalse(report["auto_submit"])
        if status in ("running", "cancelled"):
            source = call("GET", "/approval-source/audit/" + report["id"], self.owner)
            self.assertFalse(source["can_submit"])
            self.assertIsNone(source["approval"])
        return report

    def first_result(self, completed=1):
        self.start()
        deadline = time.monotonic() + 10
        while not self.read("/progress")["results_version"]:
            self.assertLess(time.monotonic(), deadline)
            time.sleep(.03)
        partial = self.snapshot("running", completed)
        self.assertEqual(partial["results_version"], 1)
        self.assertEqual(partial["pending_tables"], 0)
        self.assertEqual({s["state"] for s in partial["point_states"]},
                         {"completed" if completed else "failed", "synthesizing"})
        self.assertEqual(partial["results"], self.read()["results"])
        return partial

    def test_results_visible_before_end_and_stable(self):
        visible = self.first_result()
        manager, _, _ = make_user(self.admin, role="manager")
        project = call("POST", "/document-center/projects", self.admin, dict(name=self.run_name))["id"]
        call("PUT", f"/approval-projects/{project}/assignment", self.admin, dict(manager_id=manager["id"]))
        source = "/approval-source/audit/" + visible["id"]
        call("POST", source, self.owner, dict(project_id=project), expected=409)
        for suffix in ("", "/progress"):
            call("GET", self.path + suffix, self.other, expected=404)
        self.gate.set()
        wait(self.owner, self.path + "/progress")
        final = self.snapshot("completed", 11)
        self.assertEqual(final["results_version"], 11)
        self.assertIn(visible["results"][0], final["results"])
        self.assertTrue(call("GET", source, self.owner)["can_submit"])
        self.assertFalse(self.local.errors)

    def test_failed_synthesis_is_not_published_as_a_verdict(self):
        self.reject_first = True
        live = self.first_result(completed=0)
        failed, = [s for s in live["point_states"] if s["state"] == "failed"]
        self.assertEqual(live["results"], [])
        self.gate.set()
        wait(self.owner, self.path + "/progress")
        final = self.snapshot("partial_success", 10)
        self.assertEqual(final["results_version"], 11)
        self.assertIn(failed, final["point_states"])
        row, = [r for r in final["results"] if r["point_id"] == failed["point_id"]]
        self.assertTrue(row["verdict"] == "incomplete" or row.get("synthesis_incomplete"))
        self.assertFalse(call("GET", "/approval-source/audit/" + final["id"], self.owner)["can_submit"])
        self.assertFalse(self.local.errors)

        # Retry only the failed rule. Its own version must start at zero.
        self.waiting.clear()
        self.gate.clear()
        retry = self.submit(dict(auto_submit=False, point_ids=[failed["point_id"]]), self.path + "/retry")
        self.assertTrue(self.waiting.wait(15))
        partial = call("GET", retry + "?view=combined", self.owner)
        self.assertEqual(partial["status"], "running")
        self.assertEqual(partial["results"], [])
        self.assertEqual((partial["results_version"], partial["remaining_points"]), (0, 1))
        self.assertEqual(partial["point_states"], [dict(point_id=failed["point_id"], state="synthesizing")])
        self.gate.set()
        wait(self.owner, retry + "/progress")
        merged = call("GET", retry + "?view=combined", self.owner)
        self.assertTrue(merged["combined"])
        self.assertEqual(len(merged["results"]), 11)
        self.assertEqual((merged["results_version"], merged["remaining_points"]), (1, 0))
        self.assertEqual(merged["point_states"], [dict(point_id=failed["point_id"], state="completed")])
        self.assertEqual(self.read()["results"], final["results"])

    def test_cancel_retains_published_results_and_ignores_late_replies(self):
        visible = self.first_result()
        stopped = call("POST", self.path + "/cancel", self.owner, {})
        self.assertEqual(stopped["remaining_points"], 10)
        self.gate.set()
        final = self.snapshot("cancelled", 1)
        self.assertEqual(sum(s["state"] == "failed" for s in final["point_states"]), 10)
        self.assertIn(visible["results"][0], final["results"])
        time.sleep(.25)
        self.assertEqual(final["results"], self.read()["results"])
        self.assertEqual(final["results_version"], self.read("/progress")["results_version"])

    def test_checking_and_early_stop(self):
        self.stop_at = "strict_review"
        self.start()
        live = self.snapshot("running", 0)
        self.assertEqual(live["results_version"], 0)
        self.assertEqual({s["state"] for s in live["point_states"]}, {"checking"})
        call("POST", self.path + "/cancel", self.owner, {})
        self.gate.set()
        self.snapshot("cancelled", 0)

    def test_table_count_is_not_the_batch_counter(self):
        self.stop_at = "table_map"
        self.start()
        live = self.snapshot("running", 0)
        self.assertEqual(live["pending_tables"], 20)
        self.assertEqual({s["state"] for s in live["point_states"]}, {"queued"})
        call("POST", self.path + "/cancel", self.owner, {})
        self.gate.set()
        final = self.snapshot("cancelled", 0)
        self.assertEqual(final["pending_tables"], 20)
