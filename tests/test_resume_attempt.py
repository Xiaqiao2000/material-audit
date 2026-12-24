"""Resume the immutable audit after real cancellation/failure on a gated loopback fixture."""
from concurrent.futures import ThreadPoolExecutor
from uuid import uuid4

import test_live_audit as live
from test_strict_review import StrictCase
from test_workflow import call, wait


class ResumeAttempt(StrictCase):
    setUp = live.LiveAudit.setUp
    start = live.LiveAudit.start
    read = live.LiveAudit.read
    snapshot = live.LiveAudit.snapshot
    first_result = live.LiveAudit.first_result

    def test_cancel_double_click_and_late_replies(self):
        visible = self.first_result()
        route = self.path + "/resume"
        self.assertFalse(visible["can_resume_in_place"])
        call("POST", route, self.owner, {}, uuid4().hex, 409)
        call("POST", self.path + "/cancel", self.owner, {})
        self.gate.set()
        base = self.read()
        self.assertTrue(base["can_resume_in_place"])
        call("POST", route, self.other, {}, uuid4().hex, 404)
        call("POST", route, self.owner, {}, expected=422)
        for field in ("point_ids", "model_id", "auto_submit", "review_stage", "project_id", "title"):
            call("POST", route, self.owner, {field: None}, uuid4().hex, 422)
        with self.local.lock:
            self.local.trace.clear()

        def attempt(key):
            return key, call("POST", route, self.owner, {}, key, (202, 409))

        with ThreadPoolExecutor(max_workers=4) as pool:
            replies = list(pool.map(attempt, [uuid4().hex for _ in range(4)]))
        (key, job), = [(k, r) for k, r in replies if "audit_id" in r]
        replay = call("POST", route, self.owner, {}, key)
        self.assertTrue(replay["idempotent_replay"])
        self.assertEqual(job["operation_id"], replay["operation_id"])
        new = "/audits/" + job["audit_id"]
        self.assertEqual(wait(self.owner, new + "/progress")["status"], "completed")
        end = call("GET", new, self.owner)
        self.assertEqual(end["results"], [next(r for r in end["results"] if r["point_id"] == x["id"])
                                          for x in base["points"]])
        self.assertIn(visible["results"][0], end["results"])
        self.assertEqual(end["remaining_points"], 0)
        self.assertGreater(end["results_version"], base["results_version"])
        self.assertFalse(end["auto_submit"])
        self.assertTrue(call("GET", "/approval-source/audit/" + end["id"], self.owner)["can_submit"])
        for field in ("points", "rule_versions", "materials", "contracts", "model", "title", "review_stage"):
            self.assertEqual(base[field], end[field], field)
        prior = self.read()
        self.assertEqual(prior["results"], base["results"])
        self.assertEqual(prior["current_attempt_id"], end["id"])
        self.assertEqual(prior["resume_attempts"], end["resume_attempts"])
        self.assertEqual([r["status"] for r in end["resume_attempts"]], ["cancelled", "completed"])
        self.assertEqual([r["remaining_points"] for r in end["resume_attempts"]], [10, 0])
        for item in (end, prior):
            self.assertFalse(item["can_resume_in_place"])
            call("POST", "/audits/" + item["id"] + "/resume", self.owner, {}, uuid4().hex, 409)
        tasks = [t for t, _ in self.local.trace]
        self.assertEqual([t["task"] for t in tasks], ["strict_synthesis"] * 10)
        self.assertNotIn(visible["results"][0]["point_id"], [t["point_id"] for t in tasks])

    def test_missing_final_only_and_multiple_attempts(self):
        self.reject_first = True
        self.first_result(completed=0)
        self.gate.set()
        wait(self.owner, self.path + "/progress")
        first = self.snapshot("partial_success", 10)
        failed, = [s["point_id"] for s in first["point_states"] if s["state"] == "failed"]
        path = self.path
        for n in (2, 3):
            self.calls = 0
            self.local.trace.clear()
            self.reject_first = n == 2
            path = self.submit({}, path + "/resume")
            wait(self.owner, path + "/progress")
            end = call("GET", path, self.owner)
            self.assertEqual(end["can_resume_in_place"], self.reject_first)
            self.assertEqual(len(end["resume_attempts"]), n)
            self.assertEqual(end["resume_root_id"], first["id"])
            self.assertEqual(self.read()["current_attempt_id"], end["id"])
            (task, _), = self.local.trace
            self.assertEqual((task["task"], task["point_id"]), ("strict_synthesis", failed))
        self.assertEqual(end["status"], "completed")
        self.assertEqual(end["coverage"]["reviewed_segments"], 321)
        self.assertEqual(end["coverage"]["rule_review"]["synthesized_points"], 11)
        # Purging a superseded middle attempt must never reopen the root.
        middle = "/records/" + end["resume_attempts"][1]["operation_id"]
        call("DELETE", middle, self.owner)
        call("DELETE", middle + "/purge", self.owner)
        self.assertEqual(self.read()["current_attempt_id"], end["id"])
        self.assertFalse(self.read()["can_resume_in_place"])
        call("POST", self.path + "/resume", self.owner, {}, uuid4().hex, 409)
        call("POST", self.path + "/retry", self.owner,
             dict(auto_submit=False, resume_full_text=True), uuid4().hex, 409)
