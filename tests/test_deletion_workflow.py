"""Exercise report trash, approval locks and rule retirement on an isolated server."""
import os
import uuid

from test_strict_review import StrictCase
from test_workflow import call, make_user, upload, wait


class DeletionWorkflow(StrictCase):
    def setUp(self):
        self.label = "删除联验" + uuid.uuid4().hex[:10]
        manager, self.reviewer, _ = make_user(self.admin, role="manager")
        self.project = call("POST", "/document-center/projects", self.admin, {"name": self.label})["id"]
        call("PUT", "/approval-projects/" + self.project + "/assignment", self.admin, {"manager_id": manager["id"]})
        doc = upload(self.owner, self.label + ".txt", (self.label + "本期服务记录，巡检一次。").encode())
        material = wait(self.owner, "/records/" + doc["operation_id"])["material_ids"][0]
        model = call("POST", "/models", self.owner, {
            "base_url": os.environ["AUDIT_TEST_GATEWAY"], "model_id": "fixture"})["id"]
        self.params = dict(project_id=self.project, material_ids=[material], model_id=model, auto_submit=False)

    def audit(self, **params):
        path = self.submit(dict(self.params, **params))
        self.assertEqual(wait(self.owner, path + "/progress")["status"], "completed")
        report = call("GET", path, self.owner)
        return path, report, "/records/" + report["operation_id"]

    def find(self, report, deleted=False):
        url = "/records?view=audit&page_size=100&q=%23" + report["id"][:8]
        if deleted:
            url += "&deleted=true"
        return [row for row in call("GET", url, self.owner)["items"] if row["id"] == report["operation_id"]]

    def check_access(self, report, allowed, submitted):
        record, = self.find(report)
        for row in (record, call("GET", "/records/" + report["operation_id"], self.owner),
                    call("GET", "/audits/" + report["id"], self.owner)):
            self.assertIs(row["can_delete"], allowed)
            self.assertIs(row["has_approval"], submitted)
            self.assertEqual(bool(row.get("delete_block_reason")), not allowed)

    def test_stale_delete_after_submission_and_signed_snapshot_survives(self):
        path, old, record = self.audit()
        self.check_access(old, True, False)
        call("DELETE", record, self.other, expected=404)
        source = "/approval-source/audit/" + old["id"]
        pending = call("POST", source, self.owner, {"project_id": self.project})
        self.check_access(old, False, True)
        for endpoint in (record, record + "/purge"):
            call("DELETE", endpoint, self.owner, expected=409)
        approval = "/approvals/" + pending["id"]
        snapshot = call("GET", approval, self.reviewer)
        decisions = {item["key"]: {"action": "verified", "note": "已对照合成记录",
                                    "evidence_file_id": snapshot["files"][0]["id"]}
                     for item in snapshot["items"] if item["required"]}
        call("POST", approval + "/action", self.reviewer, dict(
            version=snapshot["version"], action="approve", decisions=decisions, note="核验合成记录"))
        signed = call("GET", approval, self.reviewer)
        self.assertIn(signed["status"], ("approved", "approved_with_exception"))
        self.check_access(old, True, True)
        for _ in range(2):
            call("DELETE", record, self.owner)
        self.assertFalse(self.find(old))
        trashed, = self.find(old, True)
        self.assertFalse(trashed["can_delete"])
        call("DELETE", record + "/purge", self.owner, expected=409)
        retained = call("GET", approval, self.reviewer)
        for key in ("id", "status", "version", "files", "decisions", "items"):
            self.assertEqual(retained[key], signed[key])
        call("POST", record + "/restore", self.owner, {})
        self.check_access(old, True, True)
        restored = call("GET", path, self.owner)
        for key in ("materials", "points", "results"):
            self.assertEqual(restored[key], old[key])

    def test_retired_version_removed_with_snapshot_and_retry_intact(self):
        tag = next(t["id"] for t in call("GET", "/tags", self.owner)["items"] if not t["is_global"])
        version = call("POST", "/rule-versions", self.owner, {"name": self.label, "tag_id": tag})["id"]
        target = "/rule-versions/" + version
        point = call("POST", target + "/points", self.owner, dict(
            code="QA-1", title="巡检说明", category="巡检", severity="normal",
            rule_type="custom", standard="核对本期巡检记录。"))["id"]
        call("POST", target + "/publish", self.owner, {})
        call("DELETE", target, self.owner, expected=409)
        selection = dict(tag_id=tag, version_id=version, selection_mode="explicit", point_ids=[point])
        path, report, _ = self.audit(selections=[selection])
        self.assertEqual(len(report["points"]), 5)
        disabled = call("POST", target + "/disable", self.owner, {})
        self.assertIs(disabled["can_delete"], True)
        call("DELETE", target, self.other, expected=404)
        call("DELETE", target, self.owner)
        call("GET", target, self.owner, expected=404)
        call("GET", target + "/points", self.owner, expected=404)
        self.assertNotIn(version, {v["id"] for v in call(
            "GET", "/rule-versions?tag_id=" + tag, self.owner)["items"]})
        frozen = call("GET", path, self.owner)
        for k in ("points", "rule_versions", "results"):
            self.assertEqual(frozen[k], report[k])
        retry = self.submit(dict(auto_submit=False, point_ids=[point]), path + "/retry")
        self.assertEqual(wait(self.owner, retry + "/progress")["status"], "completed")
        current = call("GET", retry, self.owner)
        self.assertEqual([p for p in current["points"] if p["id"] == point],
                         [p for p in report["points"] if p["id"] == point])
        self.assertEqual(len(call("GET", "/rules/mandatory", self.owner)["items"]), 4)

    def test_integrated_desktop(self):
        if os.getenv("AUDIT_TEST_INTEGRATED_UI") != "1":
            self.skipTest("requires the isolated server with a freshly built desktop client")
        import json
        from pathlib import Path
        import subprocess
        import tempfile

        private_path, private, _ = self.audit(title=self.label + "自检")
        _, pending, _ = self.audit(auto_submit=True, title=self.label + "待批")
        self.check_access(private, True, False)
        self.check_access(pending, False, True)
        tag = next(t["id"] for t in call("GET", "/tags", self.owner)["items"] if not t["is_global"])
        version = call("POST", "/rule-versions", self.owner, {"name": self.label, "tag_id": tag})["id"]
        path = "/rule-versions/" + version
        call("POST", path + "/points", self.owner, dict(code="OLD-1", title="旧自检规则", category="登记",
             severity="normal", rule_type="custom", standard="核对本期登记记录。"))
        call("POST", path + "/publish", self.owner, {})
        call("POST", path + "/disable", self.owner, {})

        def brief(report):
            return {k: report[k] for k in ("title", "id", "operation_id")}

        data = dict(private=brief(private), pending=brief(pending), tag=tag, version=version, versionTitle=self.label,
                    session=self.owner)
        with tempfile.TemporaryDirectory(prefix="engine-pc-") as tmp:
            result = subprocess.run(["node", str(Path(__file__).with_name("frontend_engine_integration.mjs"))],
                                    input=json.dumps(data), capture_output=True, text=True,
                                    env=dict(os.environ, TMPDIR=tmp))
            self.assertEqual(result.returncode, 0, result.stderr[:160])
            self.assertIn("PASS integrated desktop", result.stdout)
        self.check_access(private, True, False)
        self.check_access(pending, False, True)
        self.assertEqual(call("GET", private_path, self.owner)["results"], private["results"])
        call("GET", path, self.owner, expected=404)
