"""Long, synthetic evidence on the disposable grouped-audit server only."""
import hashlib

import test_evidence_groups as grouped
from test_strict_review import StrictCase
from test_workflow import call, make_user, upload_files, wait


class SectionSynthesis(StrictCase):
    # Reuse only the grouped fixture helpers, not its unittest methods.
    report = grouped.GroupAudit.report

    def long_input(self, scenario):
        data = grouped.GroupAudit.inputs(self, "section" + scenario)
        # Even one cited row per two-row group exceeds the input budget.
        # Only the timeline point sees these extra rows as relevant.
        rows = [f"合成时序明细 {self.run_name} 第{i}条。".ljust(780, "甲") for i in range(36)]
        name = self.run_name + ".dates.txt"
        task = upload_files(self.owner, [(name, "\n".join(rows).encode())])
        upload = wait(self.owner, "/records/" + task["operation_id"])
        self.assertEqual(upload["status"], "completed")
        item, = upload["files"]
        self.ids[name] = item["material_id"]
        data["material_ids"].append(item["material_id"])
        contract = self.files.pop(self.contract)
        self.files[name] = rows
        self.files[self.contract] = contract
        call("PUT", "/models/" + data["model_id"], self.owner,
             dict(text_protocol="standard", context_window=16384, max_tokens=4096,
                  max_retries=int(scenario == "repair")))
        return data

    def check_sections(self, report, trace, sections):
        review = report["coverage"]["rule_review"]
        self.assertEqual((review["synthesis_state"], review["synthesized_points"]), ("complete", 4))
        timeline, = [r for r in report["results"] if r["category"] == "timeline"]
        self.assertEqual(timeline["verdict"], "doubt")
        self.assertGreater(len(sections), 1)
        self.assertEqual([s["section"] for s in sections], list(range(1, len(sections) + 1)))
        self.assertEqual({s["point"] for s in sections}, {timeline["point_id"]})
        self.assertEqual(timeline["synthesis_sections"], len(sections))
        self.assertEqual(timeline["synthesis_sections_done"], len(sections))

        # Independently reconstruct the related groups from the upload and
        # verify the exact global unit numbers AND full texts, including uncited neighbors.
        originals = [line[start:start + 800] for lines in self.files.values()
                     for line in lines for start in range(0, len(line), 800)]
        hashes = {i: hashlib.sha256(text.encode()).hexdigest() for i, text in enumerate(originals, 1)}
        markers = ("总结共巡检两次", "明细仅巡检一次", "末片签收", "合同要求", "日期待核", "合成时序明细")
        expected = set()
        for batch in trace["verifying"]:
            for first, last in batch.get("groups", []):
                if any(marker in text for text in originals[first-1:last] for marker in markers):
                    expected.update(range(first, last + 1))
        self.assertEqual(sum("合成时序明细" in originals[i-1] for i in expected), 36)
        observed = [tuple(pair) for s in sections for pair in s["originals"]]
        self.assertCountEqual(observed, [(i, hashes[i]) for i in expected])
        self.assertEqual(timeline["synthesis_units"], len(observed))

        final, = trace["section_final"]
        self.assertEqual(final["point"], timeline["point_id"])
        self.assertEqual(final["findings"], [[s["section"], [u for u, _ in s["originals"]], s["facts"]]
                                             for s in sections])
        direct = dict(final["direct"])
        self.assertEqual(len(direct), len(final["direct"]))
        self.assertEqual(timeline["synthesis_direct_units"], len(direct))
        self.assertLess(len(direct), len(observed))
        self.assertTrue({i for s in sections for i in s["keys"]}.issubset(direct))
        self.assertTrue(final["origins"])
        self.assertTrue(final["shared_endings"])
        self.assertTrue(set(final["batch_citations"]).issubset(direct))
        self.assertGreaterEqual(sum("合成时序明细" in originals[i-1] for i in final["batch_citations"]), 18)
        self.assertTrue(all(i in expected and hashes[i] == sha for i, sha in direct.items()))
        self.assertTrue(any("日期待核" in originals[i-1] for i in direct))
        self.check_cross(report)

    def test_long_evidence_reaches_sections_before_final_judgment(self):
        path = self.submit(self.long_input("full"))
        report = self.report(path, True)
        trace = self.trace()
        self.assertEqual(self.verify_originals(report, trace), 116 * 4)
        self.check_sections(report, trace, trace["sections"])

    def test_section_slot_gap_retries_only_missing_original_with_new_id(self):
        path = self.submit(self.long_input("repair"))
        report = self.report(path, True)
        trace = self.trace()
        self.assertEqual(self.verify_originals(report, trace), 116 * 4)
        first, retry = trace["sections"][1:3]
        self.assertEqual((first["section"], retry["section"]), (2, 2))
        self.assertNotEqual(first["request_hash"], retry["request_hash"])
        self.assertGreater(len(first["originals"]), 1)
        self.assertEqual(retry["originals"], first["originals"][-1:])
        timeline, = [r for r in report["results"] if r["category"] == "timeline"]
        self.assertEqual(timeline["synthesis_sections_done"] + 1, len(trace["sections"]))
        self.assertEqual(timeline["synthesis_units"] + 1, sum(len(s["originals"]) for s in trace["sections"]))
        final, = trace["section_final"]
        direct = dict(final["direct"])
        for i, digest in first["originals"]:
            self.assertEqual(direct[i], digest)
        self.assertEqual(final["findings"][1:3], [
            [2, [u for u, _ in first["originals"][:-1]], first["facts"]],
            [2, [retry["originals"][0][0]], retry["facts"]]])
        self.check_cross(report)

    def test_invalid_section_blocks_judgment_and_approval_and_resume_reuses_receipt(self):
        manager, _, _ = make_user(self.admin, role="manager")
        for scenario, done in (("gap", 1), ("range", 0)):
            with self.subTest(scenario=scenario):
                data = self.long_input(scenario)
                project = call("POST", "/document-center/projects", self.admin, dict(name=self.run_name))["id"]
                call("PUT", f"/approval-projects/{project}/assignment", self.admin, dict(manager_id=manager["id"]))
                path = self.submit(dict(data, project_id=project, auto_submit=True))
                report = self.report(path, False)
                review = report["coverage"]["rule_review"]
                self.assertEqual(review["checked_pairs"], review["total_pairs"])
                self.assertEqual(review["synthesized_points"], 3)
                failed, = [r for r in report["results"] if r["verdict"] == "incomplete"]
                self.assertEqual((failed["category"], failed["diagnostic_code"]), ("timeline", "section_receipt_invalid"))
                self.assertEqual(failed["synthesis_sections_done"], done)
                self.assertEqual(failed["synthesis_section_error"],
                                 "section_units_missing" if scenario == "gap" else "section_unit_range")
                before = self.trace()
                self.assertNotIn(failed["point_id"], before["synthesizing"])
                self.assertFalse(before.get("section_final"))
                self.assertEqual([s["section"] for s in before["sections"]], list(range(1, done + 2)))
                source = "/approval-source/audit/" + report["id"]
                approval = call("GET", source, self.owner)
                self.assertFalse(approval["can_submit"])
                self.assertIsNone(approval["approval"])
                call("POST", source, self.owner, dict(project_id=project), expected=409)
                if scenario == "gap":
                    retry = self.submit(dict(auto_submit=False, resume_full_text=True), path + "/retry")
                    child = self.report(retry, True)
                    after = self.trace()
                    self.assertEqual(after["reading"], before["reading"])
                    self.assertEqual(after["verifying"], before["verifying"])
                    self.assertEqual(after["synthesizing"], before["synthesizing"] + [failed["point_id"]])
                    self.assertEqual(after["sections"][:2], before["sections"])
                    self.assertEqual(after["sections"][2], before["sections"][1])
                    self.check_sections(child, after, after["sections"][:1] + after["sections"][2:])
                    self.assertEqual(call("GET", path, self.owner)["coverage"], report["coverage"])
