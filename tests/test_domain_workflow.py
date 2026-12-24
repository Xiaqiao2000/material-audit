"""HTTP acceptance using two synthetic employees, a test directory and the local gateway fixture."""
import concurrent.futures
import os
import unittest
import uuid

from test_workflow import call, login, upload, wait


class DomainWorkflow(unittest.TestCase):
    def test_two_employees_share_contract_and_reaudit(self):
        names = [os.getenv("AUDIT_TEST_AD_USER_" + n) for n in ("A", "B")]
        passwords = [os.getenv("AUDIT_TEST_AD_PASSWORD_" + n) for n in ("A", "B")]
        gateway = os.getenv("AUDIT_TEST_GATEWAY")
        if not all(names + passwords + [gateway, os.getenv("AUDIT_TEST_URL")]):
            self.skipTest("requires an isolated AD-mode instance, two synthetic accounts and a test gateway")
        self.assertEqual(call("GET", "/auth/mode")["mode"], "ad")
        call("GET", "/materials", expected=401)

        with concurrent.futures.ThreadPoolExecutor(max_workers=3) as pool:
            sessions = [pool.submit(login, username, passwords[0]) for username in
                        (names[0], names[0].upper(), names[0].lower())]
            tokens = [s.result() for s in sessions]
        people = [call("GET", "/auth/me", token) for token in tokens]
        self.assertEqual(len({p["id"] for p in people}), 1)
        a = tokens[0]
        b = login(names[1], passwords[1])
        peer = call("GET", "/auth/me", b)
        for member in (people[0], peer):
            self.assertEqual((member["auth_source"], member["workspace_mode"], member["role"]),
                             ("ad", "shared", "user"))
        self.assertNotEqual(people[0]["id"], peer["id"])

        marker = uuid.uuid4().hex[:12]
        content = "合成验收合同。每月提交巡检记录。".encode()
        job = upload(a, marker + "-合同.txt", content)
        ingest = wait(b, "/records/" + job["operation_id"])
        contract_id = ingest["material_ids"][0]
        self.assertEqual(ingest["actor"]["id"], people[0]["id"])
        material = call("GET", "/materials/" + contract_id, b)
        self.assertEqual(material["uploaded_by"]["id"], people[0]["id"])
        self.assertTrue(material["uploaded_at"])
        job = upload(b, marker + "-验收.txt", "本期提交巡检记录。".encode())
        delivery_id = wait(a, "/records/" + job["operation_id"])["material_ids"][0]

        model = call("POST", "/models", a, {"base_url": gateway, "model_id": "fixture"})
        self.assertEqual(call("GET", "/models/" + model["id"], b)["id"], model["id"])
        first = call("POST", "/audits", b, {"title": marker, "contract_material_ids": [contract_id],
                     "material_ids": [delivery_id], "model_id": model["id"]}, uuid.uuid4().hex, 202)
        report_path = "/audits/" + first["audit_id"]
        self.assertEqual(wait(a, report_path + "/progress")["status"], "completed")
        report = call("GET", report_path, a)
        self.assertEqual(report["actor"]["id"], peer["id"])
        self.assertEqual(report["contracts"][0]["uploaded_by"]["id"], people[0]["id"])
        self.assertEqual(call("GET", report_path + "/snapshots/" + contract_id + "/download", a, raw=True), content)

        second = call("POST", report_path + "/reaudit", a, {"model_id": model["id"]}, uuid.uuid4().hex, 202)
        child_path = "/audits/" + second["audit_id"]
        self.assertEqual(wait(b, child_path + "/progress")["status"], "completed")
        child = call("GET", child_path, b)
        self.assertEqual((child["actor"]["id"], child["parent_audit"]["actor"]["id"]),
                         (people[0]["id"], peer["id"]))
        self.assertEqual(call("GET", "/records/" + second["operation_id"], b)["actor"]["id"], people[0]["id"])
        self.assertTrue(any(row["actor"]["id"] == people[0]["id"] for row in
                            call("GET", "/records?view=all&type=change", b)["items"]))
        call("POST", "/auth/logout", a)
        call("GET", "/auth/me", a, expected=401)
        self.assertEqual(call("GET", "/auth/me", b)["id"], peer["id"])


if __name__ == "__main__":
    unittest.main()
