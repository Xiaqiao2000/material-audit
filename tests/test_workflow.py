"""Real HTTP/MySQL/CLI acceptance flow using a controlled local model gateway."""
import concurrent.futures
import hashlib
import base64
import io
import json
import os
import secrets
import subprocess
import time
import unittest
import urllib.error
import urllib.parse
import urllib.request
import uuid
import zipfile
from pathlib import Path


def call(method, path, token=None, body=None, key=None, expected=200, raw=False, headers=None):
    headers = dict(headers or {})
    if isinstance(body, (dict, list)):
        body = json.dumps(body, ensure_ascii=False).encode()
        headers["Content-Type"] = "application/json"
    if token:
        headers["Authorization"] = "Bearer " + token
    if key:
        headers["Idempotency-Key"] = key
    url = os.environ.get("AUDIT_TEST_URL", "http://127.0.0.1:8080") + "/api" + path
    req = urllib.request.Request(url, data=body, headers=headers, method=method)
    try:
        resp = urllib.request.urlopen(req, timeout=20)
    except urllib.error.HTTPError as exc:
        resp = exc
    with resp:
        data = resp.read()
        if resp.status not in ((expected,) if isinstance(expected, int) else expected):
            if path.startswith("/auth/"):
                raise AssertionError("%s %s returned HTTP %s" % (method, path, resp.status))
            raise AssertionError("%s %s returned %s: %s" % (method, path, resp.status, data[:500]))
        if raw:
            return data
        payload = json.loads(data)
        return payload if resp.status >= 400 else payload["data"]


def upload(token, name, data):
    return upload_files(token, [(name, data)])


def upload_files(token, files, folder_id=None):
    boundary = uuid.uuid4().hex
    parts = []
    if folder_id:
        parts.append(('--%s\r\nContent-Disposition: form-data; name="folder_id"\r\n\r\n%s\r\n' % (boundary, folder_id)).encode())
    for name, data in files:
        head = ('--%s\r\nContent-Disposition: form-data; name="files"; filename="%s"\r\nContent-Type: application/octet-stream\r\n\r\n' % (boundary, name)).encode()
        parts.extend((head, data, b"\r\n"))
    body = b"".join(parts) + ("--%s--\r\n" % boundary).encode()
    return call("POST", "/materials/upload", token, body, expected=202, headers={"Content-Type": "multipart/form-data; boundary=" + boundary})


def wait(token, path):
    deadline = time.monotonic() + 45
    while time.monotonic() < deadline:
        row = call("GET", path, token)
        if row["status"] not in ("queued", "running"):
            return row
        time.sleep(0.15)
    raise AssertionError("task did not finish: " + path)


def password_call(method, path, body, token=None, expected=200):
    challenge = call("GET", "/auth/password-challenge")
    client_input = dict(challenge=challenge["challenge"], server_public_key=challenge["server_public_key"],
                        action=method + " /api" + path, body=body)
    tests_dir = Path(__file__).resolve().parent
    result = subprocess.run(["go", "run", str(tests_dir / "seal_password.go")],
                            cwd=tests_dir.parent / "backend-go", input=json.dumps(client_input).encode(),
                            stdout=subprocess.PIPE, check=True)
    return call(method, path, token, json.loads(result.stdout), expected=expected)


def login(name, pw):
    return password_call("POST", "/auth/login", dict(username=name, password=pw))["access_token"]


def make_user(admin, role="user"):
    name = "qa_" + uuid.uuid4().hex[:12]
    pw = secrets.token_urlsafe(18)
    user = password_call("POST", "/admin/users", dict(username=name, display_name=name, password=pw, role=role), admin)
    return user, login(name, pw), pw


class Workflow(unittest.TestCase):
    def test_folder_deletion_reports_direct_contents(self):
        _, token, _ = make_user(self.admin)
        folder = call("POST", "/folders", token, {"name": "ES"})["id"]
        child = call("POST", "/folders", token, {"name": "巡检", "kind": "collection", "parent_id": folder})["id"]
        nested = call("POST", "/folders", token, {"name": "本月", "parent_id": child})["id"]
        for dest, name in [(folder, "汇总.txt"), (child, "巡检.txt")]:
            upload_job = upload_files(token, [(name, b"test")], dest)
            self.assertEqual(wait(token, "/records/" + upload_job["operation_id"])["status"], "completed")
            if dest == folder:
                file_id = upload_job["files"][0]["material_id"]
        url = "/folders/" + folder
        denied = call("DELETE", url, token, expected=409)
        self.assertEqual(denied["details"], {"file_count": 1, "subfolder_count": 1})
        self.assertIn("1 个文件、1 个子目录", denied["message"])
        call("PUT", "/materials/" + file_id, token, {"folder_id": ""})
        self.assertEqual(call("DELETE", url, token, expected=409)["details"], {"file_count": 0, "subfolder_count": 1})
        call("PUT", "/folders/" + child, token, {"parent_id": ""})
        call("DELETE", url, token)
        call("GET", url, token, expected=404)
        self.assertEqual(call("GET", "/folders/" + nested, token)["parent_id"], child)

    def test_batch_adopt_material_suggestions(self):
        _, owner, _ = make_user(self.admin)
        tags = {t["name"]: t["id"] for t in call("GET", "/tags", owner)["items"]}
        folder = call("POST", "/folders", owner, {"name": "本期"})["id"]
        names = ["ES服务总结.txt", "ES巡检报告.txt", "ES会议纪要.txt"]
        upload_job = upload_files(owner, [(n, n.encode()) for n in names], folder)
        files = wait(owner, "/records/" + upload_job["operation_id"])["files"]
        ids = {f["name"]: f["material_id"] for f in files}
        second = upload(owner, "ES其他巡检报告.txt", b"outside")
        outside = wait(owner, "/records/" + second["operation_id"])["material_ids"][0]
        first, contract, last = (ids[n] for n in names)
        call("PUT", "/materials/" + first, owner, {"tag_ids": [tags["Doris"]], "notes": "保留备注"})
        call("PUT", "/materials/" + contract, owner, {"purpose": "contract"})
        url = "/materials?include_suggestions=1&page_size=1&readability=readable&folder_id=" + folder
        preview = call("GET", url, owner)
        self.assertEqual(len(preview["items"]), 1)
        self.assertEqual(set(preview["suggestion_ids"]), set(ids.values()))
        by_name = call("GET", url + "&q=" + urllib.parse.quote("会议"), owner)
        self.assertEqual(by_name["suggestion_ids"], [last])

        def adopt(selection, token=owner, expected=200):
            return call("POST", "/materials/adopt-suggestions", token, {"material_ids": selection}, expected=expected)

        adopt([first, "missing"], expected=404)
        adopt([first], self.admin, 404)
        self.assertEqual(set(call("GET", url, owner)["suggestion_ids"]), set(ids.values()))
        self.assertEqual(adopt([first, first]), {"applied": 1, "skipped": 0})
        item = call("GET", "/materials/" + first, owner)
        self.assertEqual(set(item["tag_ids"]), {tags["ES"], tags["Doris"]})
        self.assertEqual((item["purpose"], item["notes"]), ("service_summary", "保留备注"))
        remaining = call("GET", url, owner)["suggestion_ids"]
        self.assertEqual(set(remaining), {contract, last})
        with concurrent.futures.ThreadPoolExecutor(2) as pool:
            results = list(pool.map(adopt, [remaining, remaining]))
        self.assertEqual(sorted(r["applied"] for r in results), [0, 2])
        self.assertEqual(call("GET", "/materials/" + contract, owner)["purpose"], "contract")
        self.assertEqual(call("GET", url, owner)["suggestion_ids"], [])
        self.assertEqual(call("GET", "/materials?include_suggestions=1", owner)["suggestion_ids"], [outside])
        adopt([], expected=422)

    def test_admin_shares_workspace_with_owner_isolation(self):
        _, manager, _ = make_user(self.admin, role="admin")
        account, member, _ = make_user(manager)
        found = call("GET", "/admin/users?q=" + account["username"], manager)
        self.assertEqual([row["id"] for row in found["items"]], [account["id"]])
        self.assertTrue(found["items"][0]["created_at"])
        call("GET", "/admin/users", member, expected=403)
        call("PUT", "/admin/users/" + account["id"], member, {"display_name": "不可修改"}, expected=403)

        workspaces = []
        for owner, peer in [(manager, member), (member, manager)]:
            rules = call("GET", "/rules/mandatory", owner)["items"]
            self.assertEqual({r["builtin"] for r in rules}, {"completeness", "timeline", "contradiction", "scope"})
            version = rules[0]["version_id"]
            call("GET", "/rule-versions/" + version + "/points", peer, expected=404)
            model = call("POST", "/models", owner, {"base_url": self.base_url, "model_id": "fixture"})
            job = upload(owner, "工作记录.txt", "本月已完成巡检。".encode())
            material = wait(owner, "/records/" + job["operation_id"])["material_ids"][0]
            job = call("POST", "/audits", owner, {"material_ids": [material], "model_id": model["id"]}, uuid.uuid4().hex, 202)
            report = "/audits/" + job["audit_id"]
            self.assertEqual(wait(owner, report + "/progress")["status"], "completed")
            self.assertEqual(len(call("GET", report, owner)["results"]), 4)
            for path in [report, report + "/snapshots/" + material + "/download",
                         "/materials/" + material, "/models/" + model["id"], "/records/" + job["operation_id"]]:
                call("GET", path, peer, expected=404)
            workspaces.append((owner, material, model["id"]))

        for owner, material, model in workspaces:
            self.assertEqual([r["id"] for r in call("GET", "/materials", owner)["items"]], [material])
            self.assertEqual([r["id"] for r in call("GET", "/models", owner)["items"]], [model])

    def test_role_library_and_model_copies(self):
        _, a, _ = make_user(self.admin)
        _, b, _ = make_user(self.admin)
        builtins = call("GET", "/audit-roles", a)["items"]
        self.assertEqual([r["id"] for r in builtins], ["builtin-delivery", "builtin-rectification"])
        default = {key: builtins[0][key] for key in ("name", "content")}
        model = call("POST", "/models", a, dict(base_url=self.base_url, model_id="fixture"))
        self.assertEqual(model["audit_role"], default)
        text = "# 本次职责\n\n先核对服务记录。\n"
        role = dict(name="现场复核.md", content=text)
        with concurrent.futures.ThreadPoolExecutor(max_workers=2) as pool:
            requests = [pool.submit(call, "POST", "/audit-roles", a, role, expected=(200, 409)) for _ in range(2)]
        self.assertEqual(sum(f.result().get("name") == role["name"] for f in requests), 1)
        self.assertEqual(call("GET", "/audit-roles", a)["total"], 3)
        self.assertEqual(call("GET", "/audit-roles", b)["total"], 2)
        call("POST", "/audit-roles", b, role)
        call("POST", "/audit-roles", a, default, expected=409)
        path = "/models/" + model["id"]
        custom = dict(role, content=text + "标注复测日期。")
        call("PUT", path, a, dict(audit_role=custom))
        self.assertEqual(call("PUT", path, a, dict(name="修改名称"))["audit_role"], custom)
        self.assertEqual(call("GET", "/audit-roles", a)["items"][-1]["content"], text)
        for invalid_role in [None, {}, dict(role, content=" "), dict(role, content="核" * 8001)]:
            call("PUT", path, a, dict(audit_role=invalid_role), expected=422)
        self.assertEqual(call("GET", path, a)["audit_role"], custom)

    def test_role_received_by_audit_retry_and_reaudit(self):
        _, token, _ = make_user(self.admin)
        role = dict(name="自定义职责.md", content="# 初审\n写明材料缺口。  \n")
        edit = dict(role, content="# 复审\n核对补交记录。\n")
        model = call("POST", "/models", token, dict(base_url=self.base_url, model_id="role-fixture", audit_role=role))
        self.assertTrue(call("POST", "/models/test", token, dict(model_id=model["id"]))["json_ok"])
        upload_job = upload(token, "现场服务.txt", "巡检记录：本月完成数据核对。".encode())
        material = wait(token, "/records/" + upload_job["operation_id"])["material_ids"][0]

        def run_report(path, payload, expected):
            job = call("POST", path, token, payload, uuid.uuid4().hex, 202)
            report_path = "/audits/" + job["audit_id"]
            wait(token, report_path + "/progress")
            report = call("GET", report_path, token)
            self.assertEqual(report["model"]["audit_role"], expected)
            invoked = [row for row in report["results"] if row.get("reason", "").startswith("职责摘要 ")]
            self.assertTrue(invoked)
            digest = hashlib.sha256(expected["content"].encode()).hexdigest()
            self.assertTrue(all(row["reason"] == "职责摘要 " + digest for row in invoked))
            return report_path, invoked[0]["point_id"]

        original, selected = run_report("/audits", dict(material_ids=[material], model_id=model["id"]), role)
        call("PUT", "/models/" + model["id"], token, dict(audit_role=edit))
        run_report(original + "/retry", dict(point_ids=[selected]), role)
        run_report(original + "/reaudit", dict(model_id=model["id"]), edit)
        self.assertEqual(call("GET", original, token)["model"]["audit_role"], role)

    def test_gateway_url_and_key(self):
        _, token, _ = make_user(self.admin)
        endpoint = self.base_url + "/deployment/infer/"
        config = {"url": endpoint, "api_key": secrets.token_urlsafe(24)}
        self.assertTrue(call("POST", "/models/test", token, config)["json_ok"])
        model = call("POST", "/models", token, config)
        self.assertEqual(model["url"], endpoint)
        self.assertTrue(model["name"])
        self.assertEqual(model["model_id"], "")
        self.assertTrue(model["has_api_key"])
        self.assertFalse({"secret", "api_key"}.intersection(model))
        path = "/models/" + model["id"]
        call("PUT", path, token, {"url": endpoint, "api_key": None, "name": "网关"})
        self.assertTrue(call("POST", "/models/test", token, {"model_id": model["id"]})["json_ok"])
        self.assertTrue(call("POST", "/models/test", token, {"config_id": model["id"], "url": endpoint})["json_ok"])
        call("PUT", path, token, {"url": endpoint + "other"}, expected=422)
        call("POST", "/models/test", token, {"config_id": model["id"], "url": endpoint + "other"}, expected=422)
        call("POST", "/models", token, {"url": endpoint}, expected=422)

    def test_batch_keeps_contracts_as_references_and_freezes_folders(self):
        _, token, _ = make_user(self.admin)
        model = call("POST", "/models", token, dict(name="批次测试", base_url=self.base_url, model_id="fixture"))
        root = call("POST", "/folders", token, {"name": "本期验收"})["id"]
        folder = call("POST", "/folders", token, {"name": "月报", "parent_id": root})["id"]

        def ingest(name, data, folder_id):
            accepted = upload_files(token, [(name, data)], folder_id)
            return wait(token, "/records/" + accepted["operation_id"])["files"][0]

        reference = ingest("依据.txt", b"\n", root)
        call("PUT", "/materials/" + reference["material_id"], token, {"purpose": "contract"})
        selection = {"folder_ids": [root]}
        call("POST", "/audits/recommend", token, selection, expected=422)
        evidence = ingest("记录.txt", "已按期完成巡检。".encode(), folder)
        matched = call("POST", "/audits/recommend", token, dict(selection, material_ids=[evidence["material_id"]]))
        self.assertEqual((1, 1, 0), (matched["material_count"], matched["contract_count"], matched["archive_count"]))
        basis = matched["contract_files"]
        self.assertEqual([(reference["material_id"], "unreadable")],
                         [(entry["id"], entry["readability"]["state"]) for entry in basis])
        job = call("POST", "/audits", token, dict(selection, model_id=model["id"]), uuid.uuid4().hex, 202)
        wait(token, "/records/" + job["operation_id"])

        ingest("依据.txt", "本期合同要求每月巡检。".encode(), root)
        call("PUT", "/folders/" + folder, token, {"name": "新目录名"})
        report = call("GET", "/audits/" + job["audit_id"], token)
        self.assertEqual([evidence["material_id"]], [item["id"] for item in report["materials"]])
        self.assertEqual(["本期验收", "月报"], report["materials"][0]["folder_names"])
        self.assertEqual("unreadable", report["contracts"][0]["readability"]["state"])
        records = call("GET", "/records?view=audit&q=%23" + job["audit_id"][:8], token)["items"]
        self.assertEqual(1, len(records))
        self.assertEqual((1, 1, 1), (records[0]["material_count"], records[0]["contract_count"],
                                     records[0]["unreadable_contract_count"]))
        archive = io.BytesIO()
        with zipfile.ZipFile(archive, "w") as z:
            z.writestr("附件/补充条款.txt", "本期维保条款")
        bundle = ingest("依据原包.zip", archive.getvalue(), root)
        call("PUT", "/materials/" + bundle["material_id"], token, {"purpose": "supplement"})
        matched = call("POST", "/audits/recommend", token, {"folder_ids": [root, folder]})
        self.assertEqual((1, 2, 1), (matched["material_count"], matched["contract_count"], matched["archive_count"]))
        call("POST", "/audits/recommend", token, {"material_ids": [bundle["material_id"]]}, expected=422)

    def test_library_zip_snapshots_follow_the_selected_revision(self):
        _, token, _ = make_user(self.admin)
        model = call("POST", "/models", token, dict(name="fixture", base_url=self.base_url, model_id="fixture"))

        def archive(entries):
            buf = io.BytesIO()
            with zipfile.ZipFile(buf, "w") as z:
                for name, content in entries:
                    z.writestr(name, content)
            return buf.getvalue()

        def ingest(files, folder=None):
            accepted = upload_files(token, files, folder)
            return wait(token, "/records/" + accepted["operation_id"])["files"]

        def report(ids, contracts=(), expected=202, mode="audit"):
            payload = dict(title="核对压缩包选材", material_ids=ids, contract_material_ids=list(contracts), model_id=model["id"], mode=mode)
            submitted = call("POST", "/audits", token, payload, uuid.uuid4().hex, expected)
            if expected == 202:
                return call("GET", "/audits/" + submitted["audit_id"], token)
            return submitted

        nested = archive([("inside.txt", "内层材料")])
        initial = archive([("old.txt", "旧材料"), ("inner.zip", nested)])
        other = archive([("other.txt", "另一个包")])
        files = ingest([("data.zip", initial), ("other.zip", other)])
        byname = {f["name"]: f["material_id"] for f in files}
        folder = call("POST", "/folders", token, {"name": "不同目录"})["id"]
        ingest([("data.zip", other)], folder)
        root, inner, old = (byname[k] for k in ("data.zip", "inner.zip", "old.txt"))
        tag = call("POST", "/tags", token, {"name": "内层材料标签", "keywords": ["内层材料"]})
        recommended = call("POST", "/audits/recommend", token, {"material_ids": [root]})
        self.assertIn(tag["id"], [t["tag_id"] for t in recommended["matched_tags"]])
        r = report([root, inner, old])
        for actual in (r, recommended):
            self.assertEqual((2, 0, 2), (actual["material_count"], actual["contract_count"], actual["archive_count"]))
        mixed = call("POST", "/audits/recommend", token, {"folder_ids": [folder], "material_ids": [root, inner, old],
                                                           "contract_material_ids": [old]})
        self.assertEqual((2, 1, 3), (mixed["material_count"], mixed["contract_count"], mixed["archive_count"]))
        self.assertCountEqual([f["name"] for f in r["materials"]], ["data.zip", "old.txt", "inner.zip", "inside.txt"])
        self.assertCountEqual([f["name"] for f in report([inner])["materials"]], ["inner.zip", "inside.txt"])
        self.assertCountEqual([f["name"] for f in report([inner], mode="reaudit")["materials"]], ["inner.zip", "inside.txt"])
        r = report([root], [old])
        self.assertNotIn(old, [f["id"] for f in r["materials"]])
        self.assertEqual([old], [f["id"] for f in r["contracts"]])
        revised = ingest([("data.zip", archive([("new.txt", "新版")]))])
        self.assertEqual(revised[0]["material_id"], root)
        self.assertCountEqual([f["name"] for f in report([root])["materials"]], ["data.zip", "new.txt"])
        empties = ingest([("empty.zip", archive([])), ("broken.zip", b"unreadable ZIP")])
        ids = [f["material_id"] for f in empties] + [byname["other.txt"]]
        states = {f["name"]: f["parse_status"] for f in report(ids)["materials"]}
        self.assertEqual(states, {"empty.zip": "raw_only", "broken.zip": "failed", "other.txt": "parsed"})
        for filename, contents in [
            ("重名.zip", archive([("d/a.txt", "first"), ("d/./a.txt", "second")])),
            ("缺失.zip", archive([("bad.zip", b"corrupt"), ("normal.txt", "OK")])),
        ]:
            partial = ingest([(filename, contents)])
            self.assertIn("failed", [row["status"] for row in partial])
            self.assertIn("成员", report([partial[0]["material_id"]], expected=409)["message"])
            if filename == "重名.zip":
                self.assertEqual(call("GET", "/materials/" + partial[1]["material_id"] + "/download",
                                      token, raw=True), b"first")
        call("DELETE", "/materials/" + revised[1]["material_id"], token)
        self.assertIn("成员", report([root], expected=409)["message"])

    def test_global_version_requires_mandatory_point(self):
        _, token, _ = make_user(self.admin)
        tags = call("GET", "/tags", token)["items"]
        tag = next(item for item in tags if item.get("is_global"))
        def mandatory_ids():
            return [p["id"] for p in call("GET", "/rules/mandatory", token)["items"]]

        original = mandatory_ids()
        self.assertTrue(original)
        draft = call("POST", "/rule-versions", token, {"tag_id": tag["id"], "name": "新通用标准"})
        path = "/rule-versions/" + draft["id"]
        point = call("POST", path + "/points", token, {
            "code": "CHECK", "title": "文件核对", "standard": "核对交付清单",
            "rule_type": "custom", "severity": "normal",
        })
        call("POST", path + "/publish", token, {}, expected=409)
        self.assertEqual(mandatory_ids(), original)
        self.assertEqual(call("GET", path, token)["status"], "draft")
        call("PUT", "/points/" + point["id"], token, {"rule_type": "mandatory"})
        call("POST", path + "/publish", token, {})
        self.assertEqual(mandatory_ids(), [point["id"]])

    @classmethod
    def setUpClass(cls):
        pw = os.environ.get("AUDIT_TEST_ADMIN_PASSWORD")
        if not pw:
            raise unittest.SkipTest("set up a dedicated database, gateway fixture and test admin first")
        cls.admin = login(os.environ.get("AUDIT_TEST_ADMIN_USER", "admin"), pw)
        cls.user, cls.a, cls.pw = make_user(cls.admin)
        _, cls.b, _ = make_user(cls.admin)
        cls.base_url = os.environ.get("AUDIT_TEST_GATEWAY", "http://127.0.0.1:18562/v1")

    def test_text_page_containing_citation(self):
        text = "\n".join(f"履约记录 {i:03d}" for i in range(1, 112))
        job = upload(self.a, "引文翻页.txt", text.encode())
        material = wait(self.a, "/records/" + job["operation_id"])["material_ids"][0]
        path = "/materials/" + material + "/text"
        third = call("GET", path + "?page=3", self.a)
        self.assertEqual((third["page_size"], len(third["items"])), (30, 30))
        segment = third["items"][0]
        for size, expected_page in [(30, 3), (50, 2), (100, 1)]:
            context = call("GET", f"{path}?segment_id={segment['id']}&page_size={size}", self.a)
            self.assertEqual((context["page"], context["page_size"]), (expected_page, size))
            self.assertEqual(context["items"][1]["id"], segment["id"])

    def test_audit_lifecycle(self):
        a, b = self.a, self.b
        call("GET", "/admin/users", a, expected=403)
        rules = call("GET", "/rules/mandatory", a)["items"]
        self.assertEqual(4, len(rules))
        model = call("POST", "/models", a, dict(name="fixture", base_url=self.base_url, model_id="fixture", api_key=secrets.token_hex(8), is_default_audit=True))
        self.assertTrue(model["has_api_key"])
        self.assertNotIn("secret", model)
        self.assertTrue(call("POST", "/models/test", a, dict(model_id=model["id"]))["json_ok"])
        self.assertTrue(call("POST", "/models/test", a, dict(config_id=model["id"], base_url=self.base_url, model_id="fixture"))["ok"])
        call("POST", "/models/test", a, dict(config_id=model["id"], base_url=self.base_url+"/changed",model_id="fixture"),expected=422)
        call("GET", "/models/"+model["id"], b, expected=404)
        buf = io.BytesIO()
        nested = io.BytesIO()
        with zipfile.ZipFile(nested, "w") as z:
            z.writestr("sub/readme.txt", "ES Doris 巡检：维护期间已核对服务对象和指标。")
        with zipfile.ZipFile(buf, "w") as z:
            z.writestr("nested.zip", nested.getvalue())
            z.writestr("attachments/raw.xyz", b"example")
        up = upload(a, "delivery.zip", buf.getvalue())
        record = wait(a, "/records/"+up["operation_id"])
        self.assertEqual(record["status"], "completed", record)
        members = {r["name"]: r for r in record["files"]}
        self.assertEqual("raw_only", members["raw.xyz"]["status"])
        repeated = upload(a, "delivery.zip", buf.getvalue())
        reused = wait(a, "/records/"+repeated["operation_id"])
        self.assertEqual(set(record["material_ids"]), set(reused["material_ids"]))
        self.assertTrue(all(f["action"]=="reused" for f in reused["files"]))
        note = members["readme.txt"]["material_id"]
        original = call("GET", "/materials/"+note, a)
        call("GET", "/materials/"+note, b, expected=404)
        call("GET", "/materials/"+note, self.admin, expected=404)
        other = upload(b, "readme.txt", b"another owner's file")
        self.assertEqual(wait(b, "/records/"+other["operation_id"])["status"],"completed")
        tags = call("GET", "/tags", a)["items"]
        selections = []
        for tag in [t for t in tags if not t["is_global"]]:
            ver = call("POST","/rule-versions",a,dict(tag_id=tag["id"],name="v1"))
            pt = call("POST","/rule-versions/"+ver["id"]+"/points",a,dict(code="Q",title=tag["name"]+"巡检",category="维保",rule_type="custom",standard="核对材料是否列出组件。",severity="normal",suggestion="补充组件。"))
            call("POST","/rule-versions/"+ver["id"]+"/publish",a,{})
            call("PUT","/points/"+pt["id"],a,dict(title="不能改"),expected=409)
            selections.append(dict(tag_id=tag["id"],version_id=ver["id"],point_ids=[pt["id"]]))
        rec = call("POST","/audits/recommend",a,dict(material_ids=[note]))
        self.assertEqual(len(rec["matched_tags"]),2)
        payload=dict(title="双组件验收",material_ids=[note],contract_material_ids=[],selections=selections,model_id=model["id"])
        key=uuid.uuid4().hex
        with concurrent.futures.ThreadPoolExecutor(2) as pool:
            created=list(pool.map(lambda _: call("POST","/audits",a,payload,key,expected=(200,202)),range(2)))
        self.assertEqual(created[0]["audit_id"],created[1]["audit_id"])
        self.assertEqual({False,True},{v["idempotent_replay"] for v in created})
        call("POST","/audits",a,dict(payload,title="另一请求"),key,expected=409)
        parent=created[0]["audit_id"];parent_op=created[0]["operation_id"]
        self.assertEqual("completed",wait(a,"/audits/"+parent+"/progress")["status"])
        report=call("GET","/audits/"+parent,a);self.assertEqual(len(report["results"]),6)
        self.assertTrue(any(r["diagnostic_code"]=="contract_required" and r["verdict"]=="doubt" for r in report["results"]))
        quote=next(r["citations"][0] for r in report["results"] if r["citations"])
        snap="/audits/"+parent+"/snapshots/"+note+"/text?segment_id="+quote["segment_id"]
        context=call("GET",snap,a)["items"];segment=next(i for i in context if i["id"]==quote["segment_id"])
        self.assertEqual(segment["text"][quote["start"]:quote["end"]],quote["quote"])
        call("GET",snap,b,expected=404)
        rp=call("POST","/materials/"+note+"/reparse",a,{},expected=202);wait(a,"/records/"+rp["operation_id"])
        self.assertNotEqual(original["parse_version_id"],call("GET","/materials/"+note,a)["parse_version_id"])
        self.assertEqual(original["parse_version_id"],call("GET",snap,a)["parse_version_id"])
        retry=call("POST","/audits/"+parent+"/retry",a,dict(point_ids=[report["results"][0]["point_id"]]),uuid.uuid4().hex,202)
        wait(a,"/audits/"+retry["audit_id"]+"/progress")
        child=call("POST","/audits/"+parent+"/reaudit",a,dict(selections=selections,model_id=model["id"]),uuid.uuid4().hex,202)
        wait(a,"/audits/"+child["audit_id"]+"/progress")
        call("DELETE","/materials/"+note,a)
        call("DELETE","/records/"+parent_op,a);call("POST","/records/"+parent_op+"/restore",a,{})
        call("DELETE","/records/"+parent_op,a);call("DELETE","/records/"+parent_op+"/purge",a)
        ref=call("GET","/audits/"+child["audit_id"],a)["parent_audit"]
        self.assertTrue(ref["is_purged"]);self.assertNotIn("title",ref)
        child_snap="/audits/"+child["audit_id"]+"/snapshots/"+note
        self.assertEqual(original["parse_version_id"],call("GET",child_snap+"/text",a)["parse_version_id"])
        self.assertIn("维护",call("GET",child_snap+"/download",a,raw=True).decode())
        call("GET","/audits/"+parent,a,expected=404)

    def test_cancel_and_quote_validation(self):
        a=self.a
        up=upload(a,"timeline.txt","任务记录：开始日期：2026-11-30，结束日期：2026-11-02。".encode())
        r=wait(a,"/records/"+up["operation_id"])
        for behavior in ["slow-fixture","bad-quote"]:
            model=call("POST","/models",a,dict(name=behavior,base_url=self.base_url,model_id=behavior))
            v=call("POST","/audits",a,dict(material_ids=r["material_ids"],selections=[],model_id=model["id"]),uuid.uuid4().hex,202)
            path="/audits/"+v["audit_id"]
            if behavior=="slow-fixture":
                call("DELETE","/records/"+v["operation_id"],a,expected=409)
                call("POST",path+"/cancel",a,{})
                time.sleep(2.3)
                self.assertEqual("cancelled",call("GET",path+"/progress",a)["status"])
                stopped = call("GET", path, a)
                self.assertEqual(len(stopped["points"]), len(stopped["results"]))
                pending = [r for r in stopped["results"] if r["method"] == "unverified"]
                self.assertTrue(pending)
                self.assertTrue(all(r["verdict"] == "incomplete" for r in pending))
                self.assertEqual(len(pending), stopped["summary"]["incomplete"])
            else:
                self.assertEqual("partial_success",wait(a,path+"/progress")["status"])
                report=call("GET",path,a)
                results=report["results"]
                self.assertTrue(any(r["verdict"]=="incomplete" and r["diagnostic_code"]=="quote_mismatch" for r in results))
                self.assertTrue(any(r["verdict"]=="fail" and r["diagnostic_code"]=="date_order" for r in results))
                self.assertTrue(all(r.get("synthesis_incomplete") for r in results if r["diagnostic_code"]=="date_order"))
                self.assertEqual(report["coverage"]["rule_review"]["synthesis_state"], "incomplete")

    def test_account_revocation(self):
        user, token, pw = make_user(self.admin)
        self.assertEqual("not_found", call("PUT", "/auth/password", token, {}, expected=404)["code"])
        self.assertEqual(call("GET", "/auth/me", token)["id"], user["id"])

        reset = secrets.token_urlsafe(18)
        password_call("POST", "/admin/users/" + user["id"] + "/reset-password", dict(new_password=reset), self.admin)
        self.assertEqual("session_revoked", call("GET", "/auth/me", token, expected=401)["code"])
        password_call("POST", "/auth/login", dict(username=user["username"], password=pw), expected=401)
        self.assertEqual(call("GET", "/auth/me", login(user["username"], reset))["id"], user["id"])

    def test_scanned_material_with_vision_provider(self):
        _, token, _ = make_user(self.admin)
        call("POST", "/models", token, dict(name="受控视觉通道", base_url=self.base_url,
            model_id="vision-fixture", capabilities={"supports_vision": True}, is_default_vision=True))
        # A real, one-pixel PNG exercises decoding, rendering and the image_url request.
        image = base64.b64decode("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+aHCsAAAAASUVORK5CYII=")
        up = upload(token, "扫描页.png", image)
        record = wait(token, "/records/" + up["operation_id"])
        self.assertEqual("completed", record["status"], record["files"])
        material = record["material_ids"][0]
        segments = call("GET", "/materials/" + material + "/text", token)["items"]
        self.assertEqual(("vlm", 1), (segments[0]["parse_source"], segments[0]["locator_meta"]["page"]))
        self.assertIn("签名无法辨认", segments[0]["text"])

    def test_same_filename_in_multi_upload(self):
        _, token, _ = make_user(self.admin)
        same = "月报.txt"
        up = upload_files(token, [(same, b"first"), (same, b"second"), (same, b"second")])
        record = wait(token, "/records/" + up["operation_id"])
        self.assertEqual("partial_success", record["status"])
        self.assertEqual(["failed", "parsed", "parsed"], [v["status"] for v in record["files"]])
        self.assertEqual("reused", record["files"][2]["action"])
        self.assertEqual(1, len(record["material_ids"]))
        path = "/materials/" + record["material_ids"][0]
        self.assertEqual("second", call("GET", path + "/text", token)["items"][0]["text"])
        self.assertEqual(b"second", call("GET", path + "/download", token, raw=True))
        self.assertEqual("not_found", call("GET", path + "/preview", token, expected=404)["code"])

    def test_reaudit_uses_new_rules_and_original_file(self):
        _, token, _ = make_user(self.admin)
        model = call("POST", "/models", token, dict(name="受控模型", base_url=self.base_url, model_id="guidance-fixture"))
        original_text = "交付记录：原始服务范围为巡检。"
        first = upload(token, "服务总结.txt", original_text.encode())
        source = wait(token, "/records/" + first["operation_id"])
        material = source["material_ids"][0]
        tag = next(t for t in call("GET", "/tags", token)["items"] if t["is_global"])
        v1 = call("GET", "/rule-versions?tag_id=" + tag["id"], token)["items"][0]
        payload = dict(material_ids=[material], model_id=model["id"], review_stage="pre_signature")
        call("POST", "/audits", token, dict(payload, review_stage="unknown"), uuid.uuid4().hex, 422)
        parent = call("POST", "/audits", token, payload, uuid.uuid4().hex, 202)
        parent_url = "/audits/" + parent["audit_id"]
        wait(token, parent_url + "/progress")
        related = call("GET", "/records/" + first["operation_id"], token)["related_audits"]
        self.assertEqual([a["id"] for a in related], [parent["audit_id"]])
        records = call("GET", "/records?view=audit&q=%23" + parent["audit_id"][:8], token)
        self.assertEqual("pre_signature", records["items"][0]["review_stage"])
        call("POST", parent_url + "/reaudit", token, {"review_stage": "post_signature"}, uuid.uuid4().hex, 422)
        v2 = call("POST", "/rule-versions", token, dict(name="通用基线 v2", tag_id=tag["id"], clone_from_id=v1["id"]))
        draft_points = call("GET", "/rule-versions/" + v2["id"] + "/points", token)["items"]
        point = next(p for p in draft_points if p["code"] == "completeness")
        point_path = "/points/" + point["id"]
        guidance = "先读设备清单明细行，再核归档日期。" + uuid.uuid4().hex
        call("PUT", point_path, token, dict(evidence_guidance="核" * 2001), expected=422)
        call("PUT", point_path, token, dict(title="新版核验标题", evidence_guidance=guidance))
        call("POST", "/rule-versions/" + v2["id"] + "/publish", token, {})
        updated = upload(token, "服务总结.txt", "交付记录：新修订已改为驻场。".encode())
        replacement = wait(token, "/records/" + updated["operation_id"])
        self.assertEqual(material, replacement["material_ids"][0])
        self.assertEqual("revised", replacement["files"][0]["action"])
        child = call("POST", parent_url + "/reaudit", token, dict(model_id=model["id"]), uuid.uuid4().hex, 202)
        child_url = "/audits/" + child["audit_id"]
        wait(token, child_url + "/progress")
        prev, now = call("GET", parent_url, token), call("GET", child_url, token)
        self.assertEqual(("pre_signature", "pre_signature"), (prev["review_stage"], now["review_stage"]))
        self.assertEqual(v1["id"], prev["rule_versions"][0]["id"])
        self.assertEqual(v2["id"], now["rule_versions"][0]["id"])
        self.assertEqual(prev["materials"], now["materials"])
        self.assertEqual([first["operation_id"]], [s["id"] for s in now["source_upload_operations"]])
        self.assertIn("新版核验标题", [p["title"] for p in now["points"]])
        self.assertFalse(any(p.get("evidence_guidance") for p in prev["points"]))
        self.assertEqual(guidance, next(p for p in now["points"] if p["id"] == point["id"])["evidence_guidance"])
        result = next(r for r in now["results"] if r["point_id"] == point["id"])
        self.assertEqual("网关收到的取证说明：" + guidance, result["reason"])
        self.assertTrue(all(guidance not in r["reason"] for r in now["results"] if r["point_id"] != point["id"]))
        call("PUT", point_path, token, dict(evidence_guidance=""), expected=409)
        clone = call("POST", "/rule-versions", token, dict(name="复制取证说明", tag_id=tag["id"], clone_from_id=v2["id"]))
        copied = next(p for p in call("GET", "/rule-versions/" + clone["id"] + "/points", token)["items"] if p["code"] == point["code"])
        self.assertEqual(guidance, copied["evidence_guidance"])
        self.assertEqual("", call("PUT", "/points/" + copied["id"], token, dict(evidence_guidance=""))["evidence_guidance"])
        self.assertEqual(original_text, call("GET", child_url + "/snapshots/" + material + "/download", token, raw=True).decode())
        self.assertEqual("archived", call("GET", "/rule-versions/" + v1["id"], token)["status"])
        new_audit = call("POST", "/audits", token, dict(payload, review_stage="post_signature"), uuid.uuid4().hex, 202)
        fresh_url = "/audits/" + new_audit["audit_id"]
        wait(token, fresh_url + "/progress")
        fresh = call("GET", fresh_url, token)
        self.assertEqual("post_signature", fresh["review_stage"])
        self.assertEqual([updated["operation_id"]], [s["id"] for s in fresh["source_upload_operations"]])


if __name__ == "__main__":
    unittest.main(verbosity=2)

