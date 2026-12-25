"""Workspace template persistence and contract snapshots on an isolated test instance."""
import concurrent.futures
import hashlib
import json
import os
import unittest
import uuid

from test_document_center import ROOT
from test_workflow import call, login, make_user, wait


TEMPLATES = "/contract-rule-templates"


def indexed(result):
    return {row["id"]: row for row in result["items"]}


def version(row):
    return dict(scope="personal", revision=row["revision"])


def upload_contract(member, options):
    boundary = uuid.uuid4().hex
    fields = {"purpose": "contract", "contract_rule_options": json.dumps(options)}
    parts = [f'--{boundary}\r\nContent-Disposition: form-data; name="{key}"\r\n\r\n{value}\r\n'
             for key, value in fields.items()]
    parts.append(f'--{boundary}\r\nContent-Disposition: form-data; name="files"; filename="sample.txt"'
                 f'\r\n\r\n每季度提供巡检报告。\r\n--{boundary}--\r\n')
    return call("POST", "/materials/upload", member, "".join(parts).encode(), expected=202,
                headers={"Content-Type": "multipart/form-data; boundary=" + boundary})


@unittest.skipUnless(os.getenv("AUDIT_TEST_URL") and os.getenv("AUDIT_TEST_ADMIN_PASSWORD"),
                     "requires an isolated instance with a test admin")
class ContractTemplates(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.admin = login(os.getenv("AUDIT_TEST_ADMIN_USER", "admin"), os.environ["AUDIT_TEST_ADMIN_PASSWORD"])

    def setUp(self):
        self.account, self.member, self.password = make_user(self.admin)
        result = call("GET", TEMPLATES, self.member)
        self.assertEqual(result["scope"], "personal")
        self.protocol = result["protocol"]
        self.original = indexed(result)
        self.assertEqual(self.original["custom"]["content"], "")

    def test_builtin_isolation_parallel_saves_and_restore(self):
        _, peer, _ = make_user(self.admin)
        original = self.original["delivery"]
        self.assertTrue(original["builtin"])
        self.assertFalse(original["modified"])
        path = TEMPLATES + "/delivery"
        payload = dict(version(original), name=original["name"], content="仅核对送签材料。")
        call("PUT", path, self.member, dict(payload, scope="shared"), expected=409)
        call("PUT", path, self.member, dict(payload, scope=None), expected=422)
        call("PUT", path, self.member, dict(payload, revision=None), expected=422)
        call("PUT", path, peer, payload, expected=409)
        self.assertEqual(indexed(call("GET", TEMPLATES, self.member))["delivery"], original)
        call("PUT", path, self.member, dict(payload, name="覆盖内置名称"), expected=422)
        call("DELETE", path, self.member, version(original), expected=422)
        call("PUT", TEMPLATES + "/custom", self.member,
             dict(version(self.original["custom"]), name="自定义", content="不可持久覆盖空白项"), expected=422)

        def save(text):
            return call("PUT", path, self.member, dict(payload, content=text), expected=(200, 409))

        choices = ["核对交付清单。", "核对签收记录。"]
        with concurrent.futures.ThreadPoolExecutor(2) as pool:
            results = list(pool.map(save, choices))
        self.assertEqual(sum(r.get("code") == "conflict" for r in results), 1)
        winner, = [i for i, r in enumerate(results) if r.get("id") == "delivery"]
        session = login(self.account["username"], self.password)
        current = indexed(call("GET", TEMPLATES, session))["delivery"]
        self.assertEqual(current["content"], choices[winner])
        self.assertTrue(current["modified"])
        self.assertNotEqual(current["revision"], original["revision"])
        self.assertEqual(indexed(call("GET", TEMPLATES, peer))["delivery"]["content"], original["content"])
        call("POST", path + "/restore", session, version(original), expected=409)
        call("POST", path + "/restore", session, version(current))
        restored = indexed(call("GET", TEMPLATES, session))["delivery"]
        self.assertEqual(restored["content"], original["content"])
        self.assertFalse(restored["modified"])
        call("PUT", path, session, payload, expected=409)

    def test_named_templates_validation_ownership_and_deletion(self):
        _, peer, _ = make_user(self.admin)
        payload = dict(scope="personal", name="验收清单", content="核对清单。")
        for invalid in [dict(name=" "), dict(name="名" * 81), dict(content=" \n"),
                        dict(content="字" * 8001), dict(content="空字符\x00")]:
            call("POST", TEMPLATES, self.member, dict(payload, **invalid), expected=422)
        call("POST", TEMPLATES, self.member, dict(payload, name=self.original["general"]["name"]), expected=409)
        created = call("POST", TEMPLATES, self.member, payload)
        key = created["id"]
        path = TEMPLATES + "/" + key
        row = indexed(created)[key]
        self.assertFalse(row["builtin"])
        self.assertNotIn(key, indexed(call("GET", TEMPLATES, peer)))
        call("POST", TEMPLATES, self.member, payload, expected=409)
        call("POST", TEMPLATES, peer, payload)
        changes = dict(version(row), name="交付凭证", content="仅核对签收单。")
        call("PUT", path, peer, changes, expected=404)
        call("DELETE", path, peer, version(row), expected=404)
        call("POST", path + "/restore", self.member, version(row), expected=422)
        call("PUT", path, self.member, changes)
        saved = indexed(call("GET", TEMPLATES, self.member))[key]
        self.assertEqual((saved["name"], saved["content"]), (changes["name"], changes["content"]))
        call("DELETE", path, self.member, version(row), expected=409)
        call("DELETE", path, self.member, version(saved))
        self.assertNotIn(key, indexed(call("GET", TEMPLATES, self.member)))
        call("PUT", path, self.member, changes, expected=404)

    @unittest.skipUnless(os.getenv("AUDIT_TEST_GATEWAY"), "requires the local gateway fixture")
    def test_upload_and_existing_contract_use_frozen_prompts(self):
        manager, reviewer, _ = make_user(self.admin, role="manager")
        project = call("POST", ROOT + "/projects", self.admin, {"name": "合成模板 " + uuid.uuid4().hex[:8]})["id"]
        call("PUT", "/approval-projects/" + project + "/assignment", self.admin, {"manager_id": manager["id"]})
        model = call("POST", "/models", self.member, dict(base_url=os.environ["AUDIT_TEST_GATEWAY"],
                                                          model_id="contract-fixture"))["id"]
        options = dict(project_id=project, model_id=model)
        preset = self.original["delivery"]
        path = TEMPLATES + "/delivery"
        edited = call("PUT", path, self.member, dict(version(preset), name=preset["name"], content="检查巡检频率。"))
        default_tpl = indexed(edited)["delivery"]
        upload = upload_contract(self.member, options)
        # Restore as soon as the upload is accepted, before polling for parsing or extraction.
        call("POST", path + "/restore", self.member, version(default_tpl))
        file = wait(self.member, "/records/" + upload["operation_id"])["files"][0]
        options["material_id"] = file["material_id"]

        def check_snapshot(job, template, content):
            draft = wait(reviewer, "/contract-rules/" + job)
            self.assertEqual(draft["status"], "completed", draft.get("error_message"))
            snapshot = draft["extraction_prompt"]
            self.assertEqual((snapshot["template_id"], snapshot["template_name"]), (template["id"], template["name"]))
            self.assertEqual(snapshot["content"], content)
            system = content + "\n\n" + self.protocol
            self.assertEqual(snapshot["system_prompt"], system)
            self.assertEqual(draft["rows"][0]["difference"], hashlib.sha256(system.encode()).hexdigest())
            return snapshot

        first = check_snapshot(file["contract_rule_id"], default_tpl, "检查巡检频率。")
        created = call("POST", TEMPLATES, self.member, dict(scope="personal", name="报告交付", content="检查报告。"))
        key = created["id"]
        old = indexed(created)[key]
        changed = dict(version(old), name="报告签收", content="核对报告签收。")
        saved = indexed(call("PUT", TEMPLATES + "/" + key, self.member, changed))[key]

        def submit(row, expected=200, **extra):
            choice = dict(template_id=key, revision=row["revision"], **extra)
            return call("POST", "/contract-rules", self.member, dict(options, extraction_prompt=choice), expected=expected)

        submit(old, 409, content=old["content"])
        second = submit(saved)["id"]
        snapshot = check_snapshot(second, saved, changed["content"])
        temporary = "仅本次核对时间。  "
        third = submit(saved, content=temporary, system_prompt="不应采纳", protocol="不应采纳")["id"]
        self.assertNotEqual(second, third)
        self.assertEqual(indexed(call("GET", TEMPLATES, self.member))[key], saved)
        call("DELETE", TEMPLATES + "/" + key, self.member, version(saved))
        check_snapshot(third, saved, temporary)
        submit(saved, 422)
        self.assertEqual(call("GET", "/contract-rules/" + second, reviewer)["extraction_prompt"], snapshot)
        self.assertEqual(call("GET", "/contract-rules/" + file["contract_rule_id"], reviewer)["extraction_prompt"], first)
