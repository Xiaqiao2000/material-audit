"""Run historical reports on the previous binary, then continue on the current binary."""
import http.client
import json
import hashlib
import os
from pathlib import Path
import secrets
import shutil
import socket
import subprocess
import tempfile
import time
import unittest
from unittest.mock import patch
import uuid
from urllib.parse import urlsplit

import test_full_review
import test_strict_review
from test_workflow import call, login, make_user, upload, wait


@unittest.skipUnless(all(os.getenv(k) for k in ("AUDIT_UPGRADE_PREVIOUS_BINARY", "AUDIT_RESTART_BINARY",
                                               "AUDIT_UPGRADE_DSN", "AUDIT_TEST_GATEWAY")),
                     "requires old/new test binaries, a dedicated empty upgrade database and loopback gateway")
class HistoricalReports(test_strict_review.StrictCase):
    start_point_review = test_full_review.FullReview.start_point_review
    point_report = test_full_review.FullReview.point_report
    check_snapshot = test_full_review.FullReview.check_snapshot

    @classmethod
    def setUpClass(cls):
        if urlsplit(os.environ["AUDIT_TEST_GATEWAY"]).hostname not in ("localhost", "127.0.0.1", "::1"):
            raise ValueError("use a loopback fixture")
        work = tempfile.TemporaryDirectory()
        cls.addClassCleanup(work.cleanup)
        root = Path(__file__).resolve().parents[1]
        with socket.socket() as sock:
            sock.bind(("127.0.0.1", 0))
            addr = "127.0.0.1:" + str(sock.getsockname()[1])
        patcher = patch.dict(os.environ, AUDIT_TEST_URL="http://" + addr)
        patcher.start()
        cls.addClassCleanup(patcher.stop)
        cls.env = dict(os.environ, AUDIT_LISTEN=addr, AUDIT_MYSQL_DSN=os.environ["AUDIT_UPGRADE_DSN"],
                       AUDIT_MASTER_KEY=secrets.token_hex(32), AUDIT_STORAGE=work.name, AUDIT_ADMIN_USER="admin",
                       AUDIT_LOG_DIR=str(Path(work.name) / "logs"), AUDIT_ADMIN_PASSWORD=secrets.token_urlsafe(20),
                       AUDIT_WORKERS="1", AUDIT_PARSER=str(root / "parser-py/parser_cli.py"))

    def start(self, binary):
        proc = subprocess.Popen([os.environ[binary]], env=self.env, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        self.addCleanup(self.stop, proc)
        for _ in range(150):
            self.assertIsNone(proc.poll(), "upgrade fixture failed to start")
            try:
                call("GET", "/health")
                return proc
            except OSError:
                time.sleep(.06)
        self.fail("no response from isolated upgrade server")

    @staticmethod
    def stop(proc):
        if proc.poll() is None:
            proc.terminate()
            try:
                proc.wait(timeout=12)
            except subprocess.TimeoutExpired:
                proc.kill()
                proc.wait()
                raise

    def setUp(self):
        self.env = dict(self.env)
        parser = self.env["AUDIT_PARSER"]
        # The parser is an external CLI, so changing the Go binary alone
        # would keep using the current reader for both halves of the test.
        self.env["AUDIT_PARSER"] = os.getenv("AUDIT_UPGRADE_PREVIOUS_PARSER") or parser
        self.env["AUDIT_LIBREOFFICE"] = str(Path(self.env["AUDIT_STORAGE"]) / "unavailable" / "soffice")
        self.old = self.start("AUDIT_UPGRADE_PREVIOUS_BINARY")
        self.env["AUDIT_PARSER"] = parser
        self.admin = login("admin", self.env["AUDIT_ADMIN_PASSWORD"])
        _, self.owner, _ = make_user(self.admin)
        _, self.other, _ = make_user(self.admin)

    def upgrade(self):
        self.stop(self.old)
        return self.start("AUDIT_RESTART_BINARY")

    @unittest.skipUnless(os.getenv("AUDIT_TEST_PREVIOUS_VERSION") == "5",
                         "requires the original v5 service and the current v6 build")
    def test_v5_v6_resume_and_new_audit_fallback(self):
        self.check_upgrade(previous=5)

    @unittest.skipUnless(os.getenv("AUDIT_TEST_PREVIOUS_VERSION") == "6",
                         "requires a v6 binary predating short point labels")
    def test_v6_preserves_original_group_replies(self):
        self.check_upgrade(previous=6)

    def check_upgrade(self, previous):
        from test_evidence_groups import GroupAudit

        def begin():
            data = GroupAudit.inputs(self, "synth")
            path = self.submit(data)
            report = GroupAudit.report(self, path, False)
            self.assertEqual(report["remaining_points"], 1)
            return path, report, self.trace()

        def finish(parent, before, trace):
            failed, = [r["point_id"] for r in before["point_states"] if r["state"] == "failed"]
            path = self.submit({}, parent + "/resume")
            after = GroupAudit.report(self, path, True)
            self.check_cross(after)
            self.assertFalse(after["auto_submit"])
            self.assertEqual(self.trace(), {**trace, "synthesizing": trace["synthesizing"] + [failed]})
            for key in ("materials", "contracts", "points", "model"):
                self.assertEqual(after[key], before[key])
            for key in ("results", "materials", "points", "coverage"):
                self.assertEqual(call("GET", parent, self.owner)[key], before[key])

        old = begin()
        if previous == 5:
            self.assertEqual(sum(old[2]["reading"]), 80)
        else:
            self.assertEqual((sum(old[2]["reading"]), old[1]["coverage"]["local_units"]), (4, 76))
        current = self.upgrade()
        finish(*old)

        compact = begin()
        self.assertEqual((sum(compact[2]["reading"]), compact[1]["coverage"]["local_units"]), (4, 76))
        self.stop(current)
        # Only move the new-audit strategy back. Never ask the older
        # executable to process an in-flight v6 snapshot.
        self.env["AUDIT_REVIEW_VERSION"] = "5"
        fallback = self.start("AUDIT_RESTART_BINARY")
        finish(*compact)
        reverted = begin()
        self.assertEqual(sum(reverted[2]["reading"]), 80)
        self.stop(fallback)
        self.env["AUDIT_REVIEW_VERSION"] = "6"
        self.start("AUDIT_RESTART_BINARY")
        finish(*reverted)
        self.assertEqual(call("GET", old[0], self.owner)["results"], old[1]["results"])

    @unittest.skipUnless(os.getenv("AUDIT_UPGRADE_PREVIOUS_PARSER") and
                         (shutil.which("libreoffice") or shutil.which("soffice")),
                         "requires the original parser CLI and LibreOffice")
    def test_office_reparse_after_upgrade_and_later_converter_outage(self):
        marker = "OfficeEvidence" + uuid.uuid4().hex
        data = (r"{\rtf1\ansi " + marker + r"\par}").encode()
        initial = upload(self.owner, "old-contract.doc", data)
        record = wait(self.owner, "/records/" + initial["operation_id"])
        self.assertEqual(record["status"], "failed")
        path = "/materials/" + record["files"][0]["material_id"]
        self.assertEqual(call("GET", path + "/download", self.owner, raw=True), data)

        def reparse():
            job = call("POST", path + "/reparse", self.owner, {}, expected=202)
            return wait(self.owner, "/records/" + job["operation_id"])

        self.env["AUDIT_LIBREOFFICE"] = shutil.which("libreoffice") or shutil.which("soffice")
        current = self.upgrade()
        self.assertEqual(reparse()["status"], "completed")
        recovered = call("GET", path, self.owner)
        self.assertGreater(recovered["char_count"], 0)
        self.assertIn(marker, call("GET", path + "/text", self.owner)["items"][0]["text"])
        self.stop(current)
        self.env["AUDIT_LIBREOFFICE"] = str(Path(self.env["AUDIT_STORAGE"]) / "unavailable" / "soffice")
        self.start("AUDIT_RESTART_BINARY")
        failed = reparse()
        self.assertEqual(failed["status"], "failed")
        self.assertIn("已保留原解析结果", failed["files"][0]["message"])
        self.assertIn("未找到可执行", str(failed["files"][0]["warnings"]))
        retained = call("GET", path, self.owner)
        for key in ("parse_version_id", "parse_status", "char_count", "warnings"):
            self.assertEqual(retained[key], recovered[key])
        self.assertIn(marker, call("GET", path + "/text", self.owner)["items"][0]["text"])
        self.assertEqual(call("GET", path + "/download", self.owner, raw=True), data)

    def test_resume_rechecks_rules_without_resending_completed_points(self):
        source = self.submit(self.data("synth"))
        old = self.finish(source, complete=False)
        self.assertTrue(all(row["method"] == "ai" for row in old["results"]))
        failed, = [r["point_id"] for r in old["results"] if r["verdict"] == "incomplete"]
        before = self.trace()
        self.upgrade()
        path = self.submit(dict(resume_full_text=True, auto_submit=False), source + "/retry")
        child = self.finish(path)
        self.assertEqual(self.trace(), {**before, "synthesizing": before["synthesizing"] + [failed]})
        self.assertEqual(call("GET", source, self.owner)["results"], old["results"])
        self.assertNotIn("can_strict_review", child)
        self.assertFalse(call("GET", "/approval-source/audit/" + child["id"], self.owner)["can_submit"])
        self.check_cross(child)

    def reconciliation_counts(self, name):
        # Independent counts also detect calls whose results were silently discarded.
        fixture = urlsplit(os.environ["AUDIT_TEST_GATEWAY"])
        self.assertIn(fixture.hostname, ("127.0.0.1", "localhost", "::1"))
        conn = http.client.HTTPConnection(fixture.hostname, fixture.port, timeout=5)
        try:
            conn.request("GET", "/fixture/counts/" + name)
            response = conn.getresponse()
            self.assertEqual(response.status, 200)
            return json.loads(response.read())
        finally:
            conn.close()

    def start_disagreement(self, fault=False):
        name = ("reconcile-fault-" if fault else "reconcile-ok-") + uuid.uuid4().hex[:10] + ".txt"
        lines = [f"{name}：第{i}笔巡检。" + "甲" * 710 + "已核对。" for i in range(18)]
        audit, ids = self.start_point_review({name: lines})
        report = self.point_report(audit, units=len(lines), completed=3, local=1)
        self.assertTrue(report["can_reconcile"])
        self.assertEqual(report["disagreement_count"], 2)
        disputed = [r for r in report["results"] if r.get("diagnostic_code") == "batch_disagreement"]
        self.assertCountEqual([r["category"] for r in disputed], ["timeline", "contradiction"])
        for row in disputed:
            self.assertEqual(row["verdict"], "doubt")
            batches = row["batch_findings"]
            self.assertGreaterEqual(len(batches), 2)
            self.assertEqual(len(batches), len(row["citations"]))
            for i, batch in enumerate(batches, 1):
                self.assertEqual((batch["batch"], batch["citation_indices"]), (i, [i]))
                self.assertEqual(batch["verdict"], "pass" if i == 1 else "doubt")
                self.assertIn(batch["reason"], row["reason_detail"])
                self.assertIn(row["citations"][i - 1]["quote"], batch["reason_detail"])
        self.upgrade()
        frozen = call("GET", "/audits/" + report["id"], self.owner)
        for field in ("status", "coverage", "summary", "results", "points"):
            self.assertEqual(frozen[field], report[field])
        return name, ids[name], lines, report

    def reconcile_report(self, source, expected, file_id, lines, snapshot, failed=False, resumed=False):
        path = "/audits/" + source["id"]
        data = dict(reconcile_disagreements=True, auto_submit=False)
        key = uuid.uuid4().hex
        child = call("POST", path + "/retry", self.owner, data, key, 202)["audit_id"]
        self.assertEqual(call("POST", path + "/retry", self.owner, data, key)["audit_id"], child)
        progress = wait(self.owner, f"/audits/{child}/progress")
        report = call("GET", "/audits/" + child, self.owner)
        call("GET", "/audits/" + child, self.other, expected=404)
        self.assertEqual(report["parent_audit_id"], source["id"])
        self.assertTrue(report["reconcile_disagreements"])
        self.assertFalse(report["auto_submit"])
        self.assertFalse(call("GET", "/approval-source/audit/" + child, self.owner)["can_submit"])
        self.assertEqual(report["summary"]["incomplete"], int(failed))
        if failed:
            self.assertLess(progress["percent"], 100)
            self.assertEqual(progress["status"], "partial_success")
            self.assertTrue(report["can_reconcile"])
            self.assertEqual(report["disagreement_count"], 1)
        else:
            self.assertEqual((progress["status"], progress["percent"]), ("completed", 100))
            self.assertFalse(report.get("can_reconcile"))
        for field in ("points", "materials", "contracts", "model"):
            self.assertEqual(report[field], expected[field])
        for key in ("point_batches", "text_checks", "unit_checks", "retry_base"):
            self.assertNotIn(f'"{key}":', json.dumps(report))
        self.assertEqual(self.check_snapshot(child, file_id, lines, len(lines)), snapshot)
        old = {r["point_id"]: r for r in expected["results"]}
        self.assertCountEqual([r["point_id"] for r in report["results"]], list(old))
        for result in report["results"]:
            prior = old[result["point_id"]]
            if prior.get("diagnostic_code") != "batch_disagreement":
                self.assertEqual(result, prior)
                continue
            original = result["original_result"]
            self.assertNotIn("original_result", original)
            for field in ("verdict", "diagnostic_code", "reason", "reason_detail", "suggestion", "suggestion_detail",
                          "citations", "batch_findings"):
                self.assertEqual(original[field], prior[field])
            conflict = prior["category"] == "contradiction"
            if conflict and failed:
                self.assertEqual(result["verdict"], "incomplete")
                continue
            self.assertEqual(result["verdict"], "doubt" if conflict else "pass")
            self.assertEqual(result["reason"], f"第{2 if conflict and resumed else 1}次综合复核。")
            anchors = [ref["quote"] for ref in prior["citations"]]
            links = [[b["batch"], b["verdict"], b["reason"], b["citation_indices"]]
                     for b in prior["batch_findings"]]
            proof = [prior["verdict"], prior["reason"], prior["reason_detail"], anchors, links]
            digest = hashlib.sha256(json.dumps(proof).encode()).hexdigest()[:20]
            self.assertIn(digest, result["reason_detail"])
            self.assertTrue(set(anchors).issubset({ref["quote"] for ref in result["citations"]}))
        frozen = call("GET", path + ("?view=combined" if source.get("combined") else ""), self.owner)
        for field in ("coverage", "results", "summary", "status"):
            self.assertEqual(frozen[field], source[field])
        self.assertEqual(self.check_snapshot(source["id"], file_id, lines, len(lines)), snapshot)
        return report

    def test_reconcile_combined_report_keeps_all_prior_evidence_and_only_calls_disputes(self):
        name, file_id, lines, parent = self.start_disagreement()
        path = "/audits/" + parent["id"]
        data = dict(reconcile_disagreements=True, auto_submit=False)
        call("POST", path + "/retry", self.other, data, uuid.uuid4().hex, 404)
        point = next(r["point_id"] for r in parent["results"] if r["category"] == "contradiction")
        for extra in (dict(auto_submit=True), dict(resume_full_text=True), dict(point_ids=[point]),
                      dict(project_id=uuid.uuid4().hex)):
            call("POST", path + "/retry", self.owner, dict(data, **extra), uuid.uuid4().hex, 422)
        # The second disputed point lives in the frozen, unselected parent rows.
        partial = call("POST", path + "/retry", self.owner, dict(point_ids=[point], auto_submit=False),
                       uuid.uuid4().hex, 202)["audit_id"]
        current = self.point_report(partial, units=len(lines), completed=3, local=1)
        self.assertEqual([r["point_id"] for r in current["results"]], [point])
        self.assertTrue(current["can_reconcile"])
        self.assertEqual(current["disagreement_count"], 2)
        combined = call("GET", f"/audits/{partial}?view=combined", self.owner)
        self.assertTrue(combined["combined"])
        self.assertTrue(combined["can_reconcile"])
        self.assertEqual(combined["disagreement_count"], 2)
        snapshot = self.check_snapshot(partial, file_id, lines, len(lines))
        before = self.reconciliation_counts(name)
        report = self.reconcile_report(combined, combined, file_id, lines, snapshot)
        call("POST", f"/audits/{report['id']}/retry", self.owner, data, uuid.uuid4().hex, 409)
        self.assertEqual(self.reconciliation_counts(name),
                         {**before, "reconcile-timeline": 1, "reconcile-contradiction": 1})

    def test_reconcile_bad_review_id_retains_original_and_resumes_only_failed_point(self):
        name, file_id, lines, parent = self.start_disagreement(fault=True)
        snapshot = self.check_snapshot(parent["id"], file_id, lines, len(lines))
        before = self.reconciliation_counts(name)
        partial = self.reconcile_report(parent, parent, file_id, lines, snapshot, failed=True)
        self.assertEqual(self.reconciliation_counts(name),
                         {**before, "reconcile-timeline": 1, "reconcile-contradiction": 1})
        complete = self.reconcile_report(partial, parent, file_id, lines, snapshot, resumed=True)
        self.assertEqual(self.reconciliation_counts(name),
                         {**before, "reconcile-timeline": 1, "reconcile-contradiction": 2})
        kept = next(r for r in partial["results"] if r["category"] == "timeline")
        self.assertIn(kept, complete["results"])

