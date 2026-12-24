"""Synthetic grouped audits on the disposable loopback fixture only."""
import io
from docx import Document

from test_strict_review import StrictCase
from test_workflow import call, make_user, upload_files, wait


class GroupAudit(StrictCase):
    def inputs(self, scenario, scale=False):
        data = self.data(scenario, scale=scale)
        del data["strict_full_text"]
        # Rebuild the summary with native paragraph boundaries. The original
        # text oracle still has the long middle counterexample and last line.
        word = Document()
        for line in self.files[self.summary]:
            word.add_paragraph(line)
        buf = io.BytesIO()
        word.save(buf)
        name = self.run_name + ".summary.docx"
        task = upload_files(self.owner, [(name, buf.getvalue())])
        item, = wait(self.owner, "/records/" + task["operation_id"])["files"]
        self.ids[name] = data["material_ids"][0] = item["material_id"]
        self.files = {name if k == self.summary else k: v for k, v in self.files.items()}
        self.summary = name
        return data

    def report(self, path, complete):
        progress = wait(self.owner, path + "/progress")
        report = call("GET", path, self.owner)
        info = report["coverage"]["rule_review"]
        self.assertEqual(info["review_unit"], "group")
        self.assertGreater(info["total_groups"], 0)
        self.assertLess(info["total_groups"], info["total_units"])
        self.assertEqual(info["total_pairs"], info["total_groups"] * info["total_points"])
        views = [progress]
        for url in ["/ai-tasks?recent=1", "/records?view=audit"]:
            views.append(next(r for r in call("GET", url, self.owner)["items"] if r.get("audit_id") == report["id"]))
        for v in views:
            for k in ["review_unit", "total_groups", "total_pairs", "checked_pairs", "synthesized_points"]:
                self.assertEqual(v[k], info[k])
        if complete:
            self.assertEqual((progress["percent"], report["status"]), (100, "completed"))
            self.assertEqual(info["checked_pairs"], info["total_pairs"])
        else:
            self.assertLess(progress["percent"], 100)
            self.assertEqual(info["synthesis_state"], "incomplete")
        return report

    def test_scale_covers_every_original_and_retains_middle_conflict(self):
        data = self.inputs("grouped", True)
        from strict_scale import add_scale_rules
        add_scale_rules(self, data)
        path = self.submit(data)
        report = self.report(path, True)
        coverage = report["coverage"]
        self.assertEqual((coverage["reviewed_files"], coverage["reviewed_segments"]), (18, 1013))
        self.assertEqual(self.verify_originals(report, self.trace()), 41820)
        self.check_cross(report)
        groups = set()
        for file in self.files:
            url = f"{path}/snapshots/{self.ids[file]}/text"
            call("GET", url, self.other, expected=404)
            for offset in range(0, len(self.files[file]), 50):
                for segment in call("GET", f"{url}?page={offset // 50 + 1}&page_size=50", self.owner)["items"]:
                    for part in segment["review_parts"]:
                        checks = part["point_checks"]
                        self.assertEqual(len(checks), 41)
                        self.assertEqual({c["review_unit"] for c in checks}, {"group"})
                        group, = {c["group"] for c in checks}
                        groups.add(group)
                        if file == self.ledger and part["start"] == 800:
                            self.assertTrue(any(c["cited"] and c["status"] == "conflict" for c in checks))
        self.assertEqual(groups, set(range(1, coverage["rule_review"]["total_groups"] + 1)))

    def test_resume_34_rules_with_one_missing_synthesis(self):
        from strict_scale import add_scale_rules
        data = self.inputs("synth", scale=True)
        add_scale_rules(self, data)
        choice, = data["selections"]
        choice.update(selection_mode="explicit", point_ids=choice["point_ids"][:30])
        parent = self.submit(data)
        before = self.report(parent, False)
        self.assertEqual(len(before["points"]), 34)
        self.assertEqual(before["remaining_points"], 1)
        trace = self.trace()
        self.assertEqual(self.verify_originals(before, trace), 34680)
        failed, = [r["point_id"] for r in before["point_states"] if r["state"] == "failed"]
        path = self.submit({}, parent + "/resume")
        final = self.report(path, True)
        after = self.trace()
        self.assertEqual(after["reading"], trace["reading"])
        self.assertEqual(after["verifying"], trace["verifying"])
        self.assertEqual(after["synthesizing"], trace["synthesizing"] + [failed])
        coverage = final["coverage"]
        self.assertEqual((coverage["reviewed_files"], coverage["reviewed_segments"],
                          coverage["rule_review"]["synthesized_points"]), (18, 1013, 34))
        self.check_cross(final)
        self.assertEqual(final["remaining_points"], 0)
        self.assertFalse(final["auto_submit"])

    def test_payment_rejection_stops_dispatch_and_retry_preserves_receipts(self):
        path = self.submit(self.inputs("billing"))
        progress = wait(self.owner, path + "/progress")
        self.assertEqual(progress["status"], "partial_success")
        before = self.trace()
        # Two slots. A concurrent request may already be in flight.
        self.assertIn(len(before["reading"]), (2, 3))
        self.assertEqual(before["verifying"], [])
        failed = call("GET", path, self.owner)
        self.assertEqual([x["status"] for x in failed["model_issues"]], [402])
        self.assertIn("额度", failed["model_issues"][0]["message"])
        self.assertGreater(failed["coverage"]["reviewed_segments"], 0)
        retry = self.submit(dict(auto_submit=False, resume_full_text=True), path + "/retry")
        resumed = self.report(retry, True)
        self.check_cross(resumed)
        # The rejected request is the only duplicate across both executions.
        self.assertEqual(resumed["coverage"]["local_units"], len(self.files[self.summary]))
        self.assertEqual(sum(self.trace()["reading"]) + len(self.files[self.summary]), 80 + before["reading"][1])
        self.assertEqual(call("GET", path, self.owner)["coverage"], failed["coverage"])

    def test_group_gap_blocks_approval_and_only_failed_point_is_retried(self):
        data = self.inputs("missing")
        manager, _, _ = make_user(self.admin, role="manager")
        project = call("POST", "/document-center/projects", self.admin, dict(name=self.run_name))["id"]
        call("PUT", f"/approval-projects/{project}/assignment", self.admin, dict(manager_id=manager["id"]))
        path = self.submit(dict(data, project_id=project, auto_submit=True))
        report = self.report(path, False)
        failed, = [r["point_id"] for r in report["results"] if r["verdict"] == "incomplete"]
        self.assertLess(report["coverage"]["rule_review"]["checked_pairs"],
                        report["coverage"]["rule_review"]["total_pairs"])
        source = "/approval-source/audit/" + report["id"]
        self.assertIsNone(call("GET", source, self.owner)["approval"])
        call("POST", source, self.owner, dict(project_id=project), expected=409)
        before = self.trace()
        retry = self.submit(dict(point_ids=[failed], auto_submit=False), path + "/retry")
        self.report(retry, True)
        after = self.trace()
        self.assertEqual(before["reading"], after["reading"])
        self.assertEqual([failed], after["synthesizing"][len(before["synthesizing"]):])
        for part in after["verifying"][len(before["verifying"]):]:
            self.assertEqual(part["points"], [failed])
        self.assertEqual(call("GET", path, self.owner)["coverage"], report["coverage"])
        merged = call("GET", retry + "?view=combined", self.owner)
        self.check_cross(merged)

    def test_payment_failures_stop_each_stage_and_allow_resume(self):
        from test_table_workflow import TableWorkflow, select_score_evidence
        for phase in ("table_map", "score_review", "score_synthesis", "strict_review", "strict_synthesis"):
            with self.subTest(phase=phase):
                if phase.startswith("strict"):
                    data = self.inputs("pay" + phase)
                else:
                    data = TableWorkflow.setup_data(self, "pay" + phase, extended=phase != "table_map")
                    del data["strict_full_text"]
                    if phase.startswith("score_"):
                        select_score_evidence(self, data)
                path = self.submit(data)
                done = wait(self.owner, path + "/progress")
                self.assertEqual(done["status"], "failed")
                failed = call("GET", path, self.owner)
                self.assertEqual([i["status"] for i in failed["model_issues"]], [402])
                self.assertEqual(done["synthesis_state"], "incomplete")
                self.assertLess(done["percent"], 100)
                before = self.trace() if phase != "table_map" else {}
                if phase == "table_map":
                    self.assertEqual(done.get("reviewed_segments", 0), 0)
                if phase in ("score_review", "score_synthesis"):
                    self.assertFalse(before["verifying"])
                    if phase == "score_review":
                        self.assertFalse(before.get("score_synthesis"))
                if phase != "strict_synthesis":
                    self.assertFalse(before.get("synthesizing"))
                retry = self.submit(dict(auto_submit=False, resume_full_text=True), path + "/retry")
                end = wait(self.owner, retry + "/progress")
                self.assertEqual((end["status"], end["percent"]), ("completed", 100))
                self.assertEqual(call("GET", path, self.owner)["coverage"], failed["coverage"])
                after = self.trace()
                if phase != "table_map":
                    self.assertEqual(after["reading"], before["reading"])
                if phase == "strict_synthesis":
                    self.assertEqual(after["verifying"], before["verifying"])
                    self.assertEqual(len(after["synthesizing"]), 4)
