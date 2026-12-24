"""Document-center acceptance against an isolated instance and local gateway fixture."""
import os
import time
import unittest
import uuid

from test_workflow import call, login, make_user, upload, wait


ROOT = "/document-center"


def multipart(path, token, fields, files, expected=200):
    boundary = uuid.uuid4().hex
    parts = []
    for key, value in fields.items():
        parts.append(f'--{boundary}\r\nContent-Disposition: form-data; name="{key}"\r\n\r\n{value}\r\n'.encode())
    for key, name, data in files:
        parts.extend([f'--{boundary}\r\nContent-Disposition: form-data; name="{key}"; filename="{name}"\r\n\r\n'.encode(), data, b"\r\n"])
    parts.append(f"--{boundary}--\r\n".encode())
    return call("POST", ROOT + path, token, b"".join(parts), expected=expected,
                headers={"Content-Type": "multipart/form-data; boundary=" + boundary})


class DocumentCenter(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        if not all(os.getenv(k) for k in ["AUDIT_TEST_URL", "AUDIT_TEST_ADMIN_PASSWORD", "AUDIT_TEST_GATEWAY"]):
            raise unittest.SkipTest("requires an isolated database, test admin and gateway fixture")
        admin = login(os.getenv("AUDIT_TEST_ADMIN_USER", "admin"), os.environ["AUDIT_TEST_ADMIN_PASSWORD"])
        _, cls.actor, _ = make_user(admin)
        _, cls.other, _ = make_user(admin)
        cls.model = call("POST", "/models", cls.actor, {
            "name": "文档审核测试模型", "base_url": os.environ["AUDIT_TEST_GATEWAY"],
            "model_id": "document-fixture", "is_default_audit": True,
        })["id"]

    def test_project_visit_and_evidence(self):
        a = self.actor
        call("GET", ROOT + "/projects", expected=401)
        p = call("POST", ROOT + "/projects", a, {"name": "测试项目", "contract_start": "2025-01-01", "contract_end": "2025-12-31"})
        path = ROOT + "/projects/" + p["id"]
        call("GET", path, self.other, expected=404)
        call("PUT", path, a, {"contract_start": "2026-01-01"}, expected=422)
        self.assertEqual(call("PUT", path, a, {"manager": "现场经理"})["contract_end"], "2025-12-31")
        call("PATCH", path + "/status", a, {"status": "stopped"})
        self.assertIn(p["id"], [r["id"] for r in call("GET", ROOT + "/projects?status=stopped", a)["items"]])
        record = call("POST", path + "/records", a, {"arrival_date": "2025-01-10", "lead_person": "测试人员"})
        item_path = "/records/" + record["id"] + "/items"
        fields = {"name": "检查备份记录", "result": "normal"}
        multipart(item_path, a, fields, [("files", "ok.txt", b"first"), ("files", "invalid.exe", b"x")], 422)
        detail = ROOT + "/records/" + record["id"]
        self.assertEqual(call("GET", detail, a)["items"], [])
        item = multipart(item_path, a, fields, [("files", "check.txt", b"accepted")])
        att = multipart("/items/" + item["id"] + "/attachments", a, {}, [("file", "check2.txt", b"second")])
        self.assertEqual(len(call("GET", detail, a)["items"][0]["attachments"]), 2)
        download = ROOT + "/attachments/" + att["id"] + "/download"
        self.assertEqual(call("GET", download, a, raw=True), b"second")
        call("GET", download, self.other, expected=404)

    def test_upload_prompt_review_and_link(self):
        a = self.actor
        project = call("POST", ROOT + "/projects", a, {"name": "审核归属"})
        name, text = "记录.txt", "巡检记录。凭证缺失。".encode()
        doc = multipart("/documents", a, {"project_id": project["id"]}, [("file", name, text)])
        second = multipart("/documents", a, {}, [("file", name, b"another source")])
        self.assertNotEqual(doc["material_id"], second["material_id"])
        path = ROOT + "/documents/" + doc["id"]
        for _ in range(100):
            if call("GET", path, a)["parse_status"] == "parsed":
                break
            time.sleep(.1)
        self.assertEqual(call("GET", "/materials/" + doc["material_id"] + "/download", a, raw=True), text)
        call("GET", path, self.other, expected=404)
        call("DELETE", "/materials/" + doc["material_id"], a, expected=409)
        call("POST", ROOT + "/documents/link", self.other, {"material_id": doc["material_id"]}, expected=404)
        prompt = "检查签收凭证，并引用原文。"
        call("PUT", path, a, {"prompt": prompt})
        key = uuid.uuid4().hex
        task = call("POST", path + "/reviews", a, {"model_id": self.model}, key, 202)
        replay = call("POST", path + "/reviews", a, {"model_id": self.model}, key)
        self.assertEqual(task["id"], replay["id"])
        call("PUT", path, a, {"prompt": "新的标签判据。"})
        result_path = ROOT + "/reviews/" + task["id"]
        result = wait(a, result_path)
        self.assertEqual(result["status"], "completed", result.get("error_message"))
        self.assertEqual(result["prompt"], prompt)
        self.assertEqual(result["report"]["conclusion"], "fail")
        self.assertEqual(result["report"]["findings"][0]["quote"], "凭证缺失")
        self.assertEqual(call("GET", result_path + "/download", a, raw=True), text)
        finding = result["report"]["findings"][0]
        segments = call("GET", result_path + "/text?segment_id=" + finding["segment_id"], a)["items"]
        segment = next(s for s in segments if s["id"] == finding["segment_id"])
        self.assertEqual(finding["locator_label"], segment["locator_label"])
        self.assertIn(finding["quote"], segment["text"])
        for suffix in ("/text", "/download"):
            call("GET", result_path + suffix, self.other, expected=404)
            call("GET", result_path + suffix, expected=401)
        call("GET", result_path, self.other, expected=404)
        rows = call("GET", ROOT + "/documents?conclusion=fail&project_id=" + project["id"], a)["items"]
        self.assertEqual([r["id"] for r in rows], [doc["id"]])
        self.assertEqual(call("GET", path, a)["reviews"][0]["id"], task["id"])
        call("DELETE", path, a)
        linked = call("POST", ROOT + "/documents/link", a, {"material_id": doc["material_id"]})
        self.assertNotEqual(linked["id"], doc["id"])

    def test_history_uses_frozen_source_after_library_revision(self):
        a = self.actor
        name = uuid.uuid4().hex + ".txt"
        first = "巡检记录。凭证缺失。"
        second = "修订后已补交凭证。"
        def store(content):
            job = upload(a, name, content.encode())
            self.assertEqual(wait(a, "/records/" + job["operation_id"])["status"], "completed")
            return job["files"][0]["material_id"]

        material = store(first)
        doc = call("POST", ROOT + "/documents/link", a, {"material_id": material})
        submit = ROOT + "/documents/" + doc["id"] + "/reviews"
        task = call("POST", submit, a, {"model_id": self.model}, uuid.uuid4().hex, 202)
        history = ROOT + "/reviews/" + task["id"]
        self.assertEqual(wait(a, history)["status"], "completed")
        self.assertEqual(store(second), material)
        for source, expected in [(history, first), ("/materials/" + material, second)]:
            self.assertEqual(call("GET", source + "/download", a, raw=True), expected.encode())
            segments = call("GET", source + "/text", a)["items"]
            self.assertEqual("".join(s["text"] for s in segments), expected)
        call("DELETE", "/records/" + task["id"], a)
        for suffix in ("/text", "/download"):
            call("GET", history + suffix, a, expected=404)
