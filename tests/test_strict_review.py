"""Strict self-check acceptance against a disposable server and loopback fixture."""
from collections import Counter
import hashlib
import http.client
import json
import os
import time
import unittest
from urllib.parse import urlsplit
import uuid

from test_workflow import call, login, make_user, upload_files, wait


STRICT = dict(strict_full_text=True, auto_submit=False)


class StrictCase(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        if not all(os.getenv(k) for k in ("AUDIT_TEST_URL", "AUDIT_TEST_ADMIN_PASSWORD", "AUDIT_TEST_GATEWAY")):
            raise unittest.SkipTest("requires a disposable instance, test admin and local gateway fixture")
        for key in ("AUDIT_TEST_URL", "AUDIT_TEST_GATEWAY"):
            url = urlsplit(os.environ[key])
            if url.scheme != "http" or url.hostname not in ("127.0.0.1", "localhost", "::1"):
                raise ValueError("use loopback fixtures only")
        cls.admin = login(os.getenv("AUDIT_TEST_ADMIN_USER", "admin"), os.environ["AUDIT_TEST_ADMIN_PASSWORD"])
        _, cls.owner, _ = make_user(cls.admin)
        _, cls.other, _ = make_user(cls.admin)

    def data(self, scenario, scale=False):
        # A different name AND body for each test prevent upload deduplication.
        self.run_name = f"strict-{scenario}-{uuid.uuid4().hex[:10]}"
        self.local_findings = {"scope": "excluded_system", "completeness": "required_filename_missing"}
        self.summary = self.run_name + ".summary.txt"
        self.ledger = self.run_name + ".ledger.txt"
        self.contract = self.run_name + ".contract.txt"
        summary = [f"合成总结第{i}段。" for i in range(1, 77)]
        summary[0] += self.run_name
        summary[37] += "日期待核。"
        summary[-1] += "总结共巡检两次。"
        if scenario == "reading":
            summary[-1] += "模拟漏审。"
        # Three slices of a SINGLE segment. The middle counterexample falls
        # outside the first-stage quote and cannot be derived from its hash.
        ledger = [(self.run_name + "服务系统：S1。").ljust(800, "甲") +
                  ("乙" * 341 + "明细仅巡检一次。").ljust(800, "乙") + "末片签收。"]
        contract = [self.run_name + "合同要求巡检两次。合同排除系统：S1。必交文件名：附件.txt。"]
        self.files = {self.summary: summary, self.ledger: ledger}
        if scale:
            for n in range(15):
                rows = [f"服务记录{n}第{i}行。" for i in range(60)]
                if n < 5:
                    rows[0] += "核" * 800
                self.files[self.run_name + f".{n}.txt"] = rows
            contract.extend(f"约定附录第{i}段。" for i in range(35))
        self.files[self.contract] = contract
        upload = upload_files(self.owner, [(name, "\n".join(lines).encode()) for name, lines in self.files.items()])
        record = wait(self.owner, "/records/" + upload["operation_id"])
        self.assertEqual(record["status"], "completed")
        self.ids = {f["name"]: f["material_id"] for f in record["files"]}
        self.assertEqual(set(self.ids), set(self.files))
        model = call("POST", "/models", self.owner, dict(
            base_url=os.environ["AUDIT_TEST_GATEWAY"], model_id="strict-review-fixture",
            max_retries=int(scenario == "auto"), max_concurrency=1 if scenario == "cancel" else 2,
            context_window=65536, max_tokens=8192))
        return dict(STRICT, material_ids=[self.ids[k] for k in self.files if k != self.contract],
                    contract_material_ids=[self.ids[self.contract]], model_id=model["id"])

    def submit(self, data, path="/audits"):
        key = uuid.uuid4().hex
        job = call("POST", path, self.owner, data, key, 202)
        self.assertEqual(call("POST", path, self.owner, data, key)["audit_id"], job["audit_id"])
        return "/audits/" + job["audit_id"]

    def trace(self):
        fixture = urlsplit(os.environ["AUDIT_TEST_GATEWAY"])
        conn = http.client.HTTPConnection(fixture.hostname, fixture.port, timeout=5)
        try:
            conn.request("GET", "/fixture/counts/" + self.run_name)
            response = conn.getresponse()
            self.assertEqual(response.status, 200)
            return json.loads(response.read())
        finally:
            conn.close()

    def finish(self, path, complete=True, timeout=45, legacy_self_check=True):
        deadline = time.monotonic() + timeout
        self.stages = []
        while True:
            progress = call("GET", path + "/progress", self.owner)
            if progress["status"] not in ("queued", "running"):
                break
            self.assertLess(progress["percent"], 100)
            if progress["stage"] not in self.stages:
                self.stages.append(progress["stage"])
            self.assertLess(time.monotonic(), deadline, "strict review timed out")
            time.sleep(.05 if timeout == 45 else .25)
        report = call("GET", path, self.owner)
        self.assertEqual(report.get("strict_full_text", False), legacy_self_check)
        self.assertFalse(report.get("fast_full_text"))
        self.assertFalse(report["auto_submit"])
        coverage = report["coverage"]
        review = coverage["rule_review"]
        for field in ("point_batches", "strict_started", "strict_digest", "strict_retry",
                      "text_checks", "unit_checks", "retry_base"):
            self.assertNotIn('"' + field + '":', json.dumps(report))
        if complete:
            self.assertEqual((progress["status"], progress["percent"]), ("completed", 100), report["summary"])
            self.assertEqual((coverage["state"], review["state"], review["synthesis_state"]), ("complete",) * 3)
            count = len(report["points"])
            self.assertEqual((review["total_points"], review["completed_points"], review["synthesized_points"],
                              review["local_points"]), (count, count, count, 0))
            self.assertEqual(review["checked_pairs"], review["total_pairs"])
            self.assertEqual(review["total_pairs"], count * review["total_units"])
            self.assertEqual(report["summary"]["incomplete"], 0)
            expected = getattr(self, "local_findings", {})
            actual = {r["category"]: r["diagnostic_code"] for r in report["results"] if r["method"] == "rule"}
            self.assertEqual(actual, expected)
            for row in report["results"]:
                self.assertEqual(row["method"], "rule" if row["category"] in expected else "ai")
        else:
            self.assertLess(progress["percent"], 100)
            self.assertIn(progress["status"], ("partial_success", "failed", "cancelled", "interrupted"))
            self.assertTrue(report["can_strict_review"])
            self.assertEqual(review["synthesis_state"], "incomplete")
        for endpoint in ("/ai-tasks?recent=1", "/records?view=audit"):
            rows = call("GET", endpoint, self.owner)["items"]
            view = next(r for r in rows if r.get("audit_id") == report["id"])
            self.assertEqual(view["status"], progress["status"])
            for item in (progress, view):
                self.assertEqual(item.get("strict_full_text", False), legacy_self_check)
                self.assertFalse(item.get("fast_full_text"))
                self.assertEqual(item["coverage_state"], coverage["state"])
                self.assertEqual(item["rule_review_state"], review["state"])
                for key in ("total_pairs", "checked_pairs", "synthesized_points", "synthesis_state"):
                    self.assertEqual(item[key], review[key], (endpoint, key))
        return report

    def verify_originals(self, report, trace):
        # Reconstruct the required matrix directly from uploaded originals,
        # without relying on server counters, summaries or received verdicts.
        units = [(name, hashlib.sha256(line[start:start + 800].encode()).hexdigest())
                 for name, lines in self.files.items() for line in lines for start in range(0, len(line), 800)]
        positions = {unit: i for i, unit in enumerate(units)}
        self.assertEqual(len(positions), len(units))
        ids = [p["id"] for p in report["points"]]
        self.assertEqual(report["coverage"]["rule_review"]["total_units"], len(units))
        # V6 locates native paragraphs locally. Prove every such anchor
        # against the independently generated file before counting it. The
        # full point × original oracle below is identical for both paths.
        native = [(name, text) for name, text in units if name.endswith(".summary.docx")]
        if native:
            recovered = []
            for name in {n for n, _ in native}:
                base = f'/audits/{report["id"]}/snapshots/{self.ids[name]}/text'
                for offset in range(0, len(self.files[name]), 50):
                    for row in call("GET", f"{base}?page={offset//50+1}&page_size=50", self.owner)["items"]:
                        cursor = 0
                        for part in row["review_parts"]:
                            self.assertEqual(part["start"], cursor)
                            self.assertEqual(part["reading_method"], "local")
                            text = row["text"][cursor:part["end"]]
                            self.assertTrue(part["quote"] and part["quote"] in text)
                            recovered.append((name, hashlib.sha256(text.encode()).hexdigest()))
                            cursor = part["end"]
                        self.assertEqual(cursor, len(row["text"]))
            self.assertCountEqual(native,recovered)
            self.assertEqual(report["coverage"]["local_units"], len(recovered))
        self.assertEqual(sum(trace["reading"]) + len(native), len(units))
        self.assertCountEqual(trace["synthesizing"], ids)
        self.assertTrue(any(len(b["points"]) > 1 for b in trace["verifying"]))
        self.assertGreater(len(trace["verifying"]), 1)
        pairs = Counter()
        for batch in trace["verifying"]:
            indexes = [positions[tuple(unit)] for unit in batch["units"]]
            self.assertEqual(indexes, sorted(indexes))
            pairs.update((pid, i) for pid in batch["points"] for i in indexes)
        self.assertEqual(len(pairs), len(ids) * len(units))
        for pid in ids:
            self.assertTrue(all(pairs[pid, i] == 1 for i in range(len(units))))
        return len(pairs)

    def check_snapshots(self, path, report):
        categories = {p["id"]: p["category"] for p in report["points"]}
        for name, lines in self.files.items():
            url = f"{path}/snapshots/{self.ids[name]}/text"
            call("GET", url, self.other, expected=404)
            for start in range(0, len(lines), 25):
                page = call("GET", f"{url}?page={start // 25 + 1}&page_size=25", self.owner)
                self.assertEqual(page["total"], len(lines))
                self.assertEqual([s["text"] for s in page["items"]], lines[start:start+25])
                for segment in page["items"]:
                    cursor = 0
                    for part in segment["review_parts"]:
                        text = segment["text"][part["start"]:part["end"]]
                        self.assertEqual(part["start"], cursor)
                        self.assertIn(part["quote"], text)
                        self.assertNotIn("明细仅巡检一次", part["quote"] + part["summary"])
                        self.assertCountEqual([c["point_id"] for c in part["point_checks"]], list(categories))
                        for check in part["point_checks"]:
                            category = categories[check["point_id"]]
                            self.assertGreater(check["batch"], 0)
                            self.assertTrue(check["batch_id"])
                            self.assertTrue(check["reason"].strip())
                            self.assertFalse(check.get("screening"))
                            status = "unrelated"
                            if "总结共巡检两次" in text or "明细仅巡检一次" in text:
                                status = "conflict" if category == "contradiction" else "support"
                            elif "末片签收" in text or "合同要求" in text:
                                status = "support"
                            elif "日期待核" in text and category == "timeline":
                                status = "uncertain"
                            self.assertEqual(check["status"], status, (name, category, part["start"]))
                            self.assertEqual(check["cited"], status != "unrelated")
                        cursor = part["end"]
                    self.assertEqual(cursor, len(segment["text"]))

    def check_cross(self, report):
        cross, = report["cross_findings"]
        expected = [(self.summary, self.files[self.summary][-1], 0),
                    (self.ledger, self.files[self.ledger][0][800:1600], 800),
                    (self.ledger, self.files[self.ledger][0][1600:], 1600),
                    (self.contract, self.files[self.contract][0], 0)]
        self.assertCountEqual([(r["snapshot_file_id"], r["quote"], r["start"], r["end"])
                               for r in cross["citations"]],
                              [(self.ids[name], original, start, start + len(original))
                               for name, original, start in expected])
        self.assertIn("总结两次与明细一次不符", cross["reason_detail"])


class StrictReview(StrictCase):
    def test_each_slice_and_point_reaches_gateway_and_cross_material_synthesis(self):
        data = self.data("flow")
        started = time.monotonic()
        path = self.submit(data)
        report = self.finish(path)
        elapsed = time.monotonic() - started
        self.assertEqual([s for s in self.stages if s in ("reading", "verifying", "synthesizing")],
                         ["reading", "verifying", "synthesizing"])
        self.assertEqual(report["coverage"]["reviewed_segments"], 78)
        self.assertEqual({r["category"]: r["verdict"] for r in report["results"]},
                         dict(contradiction="fail", completeness="missing", timeline="doubt", scope="fail"))
        trace = self.trace()
        self.assertEqual(self.verify_originals(report, trace), 320)
        self.check_snapshots(path, report)
        self.check_cross(report)
        print(f"strict 78/80 x 4, simulated incl. three 0.2s stage probes: {elapsed:.3f}s",
              {stage: len(rows) for stage, rows in trace.items()})

    def test_invalid_checks_preserve_other_points_and_resume_only_rejected_requests(self):
        for scenario in ("ranges", "missing", "duplicate", "batch", "evidence"):
            with self.subTest(scenario=scenario):
                path = self.submit(self.data(scenario))
                parent = self.finish(path, complete=False)
                before = self.trace()
                review = parent["coverage"]["rule_review"]
                self.assertEqual((parent["coverage"]["state"], review["state"]), ("complete", "incomplete"))
                failed = [r["point_id"] for r in parent["results"] if r["verdict"] == "incomplete"]
                self.assertIn(next(p["id"] for p in parent["points"] if p["category"] == "timeline"), failed)
                if scenario != "batch":
                    self.assertEqual(len(failed), 1)
                self.assertEqual(review["completed_points"], 4 - len(failed))
                self.assertEqual(review["synthesized_points"], 4 - len(failed))
                self.assertTrue(0 < review["checked_pairs"] < review["total_pairs"])
                child = self.finish(self.submit(STRICT, path + "/retry"))
                after = self.trace()
                self.assertEqual(before["reading"], after["reading"])
                retry, = after["verifying"][len(before["verifying"]):]
                self.assertCountEqual(retry["points"], failed)
                self.assertEqual(len(retry["units"]) * len(failed), review["total_pairs"] - review["checked_pairs"])
                self.assertIn(retry["units"], [b["units"] for b in before["verifying"]])
                self.assertCountEqual(after["synthesizing"][len(before["synthesizing"]):], failed)
                self.assertEqual(child["parent_audit_id"], parent["id"])
                unchanged = call("GET", path, self.owner)
                for field in ("summary", "coverage", "results", "points", "materials", "contracts"):
                    self.assertEqual(unchanged[field], parent[field])
                for row in parent["results"]:
                    if row["point_id"] not in failed:
                        self.assertIn(row, child["results"])

    def test_full_slice_matrix_does_not_mask_synthesis_failures(self):
        for scenario in ("synth", "conflict"):
            with self.subTest(scenario=scenario):
                path = self.submit(self.data(scenario))
                report = self.finish(path, complete=False)
                before = self.trace()
                failed, = [r for r in report["results"] if r["verdict"] == "incomplete"]
                self.assertEqual(failed["category"], "contradiction")
                review = report["coverage"]["rule_review"]
                self.assertEqual((review["state"], review["checked_pairs"], review["synthesized_points"]),
                                 ("complete", 320, 3))
                child = self.finish(self.submit(STRICT, path + "/retry"))
                self.assertEqual(self.trace(), {**before, "synthesizing": before["synthesizing"] + [failed["point_id"]]})
                self.check_cross(child)

    def test_reading_gap_blocks_second_stage(self):
        path = self.submit(self.data("reading"))
        report = self.finish(path, complete=False)
        self.assertLess(report["coverage"]["reviewed_segments"], 78)
        self.assertFalse(self.trace()["verifying"])
        self.assertFalse(self.trace()["synthesizing"])
        self.check_cross(self.finish(self.submit(STRICT, path + "/retry")))

    def test_retry_budget_only_resends_failed_point_in_batch(self):
        path = self.submit(self.data("auto"))
        report = self.finish(path)
        trace = self.trace()
        timeline = next(p["id"] for p in report["points"] if p["category"] == "timeline")
        fingerprints = Counter((pid, tuple(tuple(u) for u in b["units"]))
                               for b in trace["verifying"] for pid in b["points"])
        repeated, = [(pid, n) for (pid, _), n in fingerprints.items() if n > 1]
        self.assertEqual(repeated, (timeline, 2))
        self.assertEqual(len(trace["synthesizing"]), 4)

    def test_cancel_stops_future_requests_and_keeps_valid_checkpoint(self):
        path = self.submit(self.data("cancel"))
        deadline = time.monotonic() + 20
        while time.monotonic() < deadline:
            progress = call("GET", path + "/progress", self.owner)
            if (progress["stage"] == "verifying" and progress["checked_pairs"] > 0
                    and len(self.trace()["verifying"]) == 2):
                break
            time.sleep(.03)
        else:
            self.fail("second strict batch did not start")
        call("POST", path + "/cancel", self.other, {}, expected=404)
        call("POST", path + "/cancel", self.owner, {})
        report = self.finish(path, complete=False)
        self.assertEqual(report["status"], "cancelled")
        time.sleep(1.1)
        before = self.trace()
        self.assertEqual(len(before["verifying"]), 2)
        self.assertFalse(before["synthesizing"])
        self.assertGreater(report["coverage"]["rule_review"]["checked_pairs"], 0)
        child = self.finish(self.submit(STRICT, path + "/retry"))
        after = self.trace()
        self.assertEqual(after["reading"], before["reading"])
        # The second request was in flight at cancel and must be reissued.
        del after["verifying"][1]
        self.assertEqual(self.verify_originals(child, after), 320)

    def test_single_flow_preserves_originals_and_legacy_self_check_cannot_be_submitted(self):
        data = self.data("upgrade")
        project = call("POST", "/document-center/projects", self.admin, dict(name=self.run_name))["id"]
        call("PUT", "/approval-projects/" + project + "/assignment", self.admin, dict(manager_id=""))
        data["project_id"] = project
        for extra in (dict(auto_submit=True), dict(fast_full_text=True), dict(strict_full_text="true")):
            call("POST", "/audits", self.owner, dict(data, **extra), uuid.uuid4().hex, 422)
        parent = self.submit(dict(data, strict_full_text=False))
        self.assertEqual(wait(self.owner, parent + "/progress")["status"], "completed")
        frozen = call("GET", parent, self.owner)
        self.assertFalse(frozen.get("can_strict_review"))
        self.assertFalse(frozen.get("can_fast_review"))
        self.assertEqual(frozen["coverage"]["rule_review"]["synthesis_state"], "complete")
        self.assertTrue(call("GET", "/approval-source/audit/" + frozen["id"], self.owner)["can_submit"])
        self.assertTrue(any(r["method"] == "rule" for r in frozen["results"]))
        for extra in (dict(auto_submit=True), dict(resume_full_text=True), dict(reconcile_disagreements=True),
                      dict(point_ids=[frozen["points"][0]["id"]]), dict(project_id=project)):
            call("POST", parent + "/retry", self.owner, dict(STRICT, **extra), uuid.uuid4().hex, 422)
        call("POST", parent + "/retry", self.other, STRICT, uuid.uuid4().hex, 404)
        before = self.trace()
        call("POST", parent + "/retry", self.owner, STRICT, uuid.uuid4().hex, 409)
        self.assertEqual(before, self.trace())
        path = self.submit(data)
        child = self.finish(path)
        self.assertEqual(child["project_id"], project)
        self.assertEqual(len(self.trace()["reading"]), 2 * len(before["reading"]))
        for endpoint in (path, path + "/progress", "/approval-source/audit/" + child["id"]):
            call("GET", endpoint, self.other, expected=404)
        call("POST", path + "/retry", self.other, STRICT, uuid.uuid4().hex, 404)
        source = "/approval-source/audit/" + child["id"]
        self.assertFalse(call("GET", source, self.owner)["can_submit"])
        call("POST", source, self.owner, dict(project_id=project), expected=409)
        originals = {r["point_id"]: r for r in frozen["results"]}
        # The v2 self-check keeps only the primary deterministic citation.
        # v6 also retains the four exact anchors of the independent model
        # finding. Require the complete ordered lists on BOTH paths.
        anchors = next(r["citations"] for r in child["results"] if r["category"] == "contradiction")
        self.assertEqual(len(anchors), 4)
        self.check_cross(child)
        for row in child["results"]:
            old = originals[row["point_id"]]
            for field in ("point_id", "verdict", "reason", "diagnostic_code"):
                self.assertEqual(row[field], old[field])
            extra = []
            if row["category"] in self.local_findings:
                expected = {"completeness": ["必交文件名：附件.txt。"], "scope": ["合同排除系统：S1", "服务系统：S1"]}
                self.assertEqual([ref["quote"] for ref in row["citations"]], expected[row["category"]])
                extra = anchors
            self.assertEqual(row["citations"] + extra, old["citations"])
        after = call("GET", parent, self.owner)
        for field in ("status", "results", "coverage", "materials", "contracts", "points"):
            self.assertEqual(after[field], frozen[field])
