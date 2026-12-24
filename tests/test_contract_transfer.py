"""Transfer confirmed synthetic clauses into editable component drafts."""
import concurrent.futures
import os
import unittest
import uuid

from test_document_center import ROOT
from test_workflow import call, login, make_user, upload, wait


def transfer(member, draft_id, data, key=None, expected=200):
    mode = "preview" if key is None else "commit"
    path = "/contract-rules/" + draft_id + "/transfer?mode=" + mode
    return call("POST", path, member, data if key is None else dict(data, preview_key=key), expected=expected)


def add_point(member, version, title="原审核点", standard="核对交付范围。"):
    body = dict(code="Q-01", title=title, standard=standard, rule_type="custom", severity="normal",
                evidence_guidance="检查交付清单。", category="交付")
    return call("POST", "/rule-versions/" + version + "/points", member, body)


@unittest.skipUnless(all(os.getenv(k) for k in ("AUDIT_TEST_URL", "AUDIT_TEST_ADMIN_PASSWORD", "AUDIT_TEST_GATEWAY")),
                     "requires a dedicated instance, test admin and local gateway fixture")
class ContractTransfer(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        admin = login(os.getenv("AUDIT_TEST_ADMIN_USER", "admin"), os.environ["AUDIT_TEST_ADMIN_PASSWORD"])
        _, cls.owner, _ = make_user(admin)
        _, cls.peer, _ = make_user(admin)
        manager, cls.reviewer, _ = make_user(admin, role="manager")
        project = call("POST", ROOT + "/projects", admin, {"name": "规则转入 " + uuid.uuid4().hex[:8]})["id"]
        call("PUT", "/approval-projects/" + project + "/assignment", admin, {"manager_id": manager["id"]})
        model = call("POST", "/models", cls.owner, dict(base_url=os.environ["AUDIT_TEST_GATEWAY"],
                                                        model_id="contract-fixture"))["id"]
        cls.options = dict(project_id=project, model_id=model)

    def setUp(self):
        marker = uuid.uuid4().hex[:8]
        self.tag = call("POST", "/tags", self.owner, {"name": "服务组件 " + marker})["id"]
        self.version_list = "/rule-versions?tag_id=" + self.tag
        self.filename = "sample-" + marker + ".txt"
        self.quote = "每季度提供巡检报告，报告列明巡检日期。" + marker
        op = upload(self.owner, self.filename, self.quote.encode())
        material = wait(self.owner, "/records/" + op["operation_id"])["files"][0]["material_id"]
        self.contract_id = material
        call("PUT", "/materials/" + material, self.owner, {"purpose": "contract"})
        self.job = call("POST", "/contract-rules", self.owner, dict(self.options, material_id=material))["id"]
        self.path = "/contract-rules/" + self.job
        draft = wait(self.reviewer, self.path)
        self.assertEqual(draft["status"], "completed", draft.get("error_message"))
        self.rows = draft["rows"]
        self.assertEqual([r["verified"] for r in self.rows], [True, True, True, False])
        self.assertEqual(self.rows[1]["relation"], "conflict")
        self.data = dict(tag_id=self.tag, version_name="转入草稿", rows=[{"id": self.rows[2]["id"]}])

    def confirm(self):
        decisions = [dict(id=row["id"], action="ignore") for row in self.rows]
        self.edited = "按季度核对巡检报告是否齐全。"
        decisions[1].update(action="edit", standard=self.edited, note="依据合同约定按季交付。")
        decisions[2]["action"] = "accept"
        self.manual = dict(title="检查日期", standard="检查报告中的巡检日期。", quote="报告列明巡检日期")
        call("POST", self.path + "/confirm", self.reviewer, dict(decisions=decisions, manual=[self.manual]))
        self.rows = call("GET", self.path, self.owner)["rows"]
        self.assertTrue(self.rows[4]["manual"])

    def test_only_confirmed_selected_rows_and_owner_can_transfer(self):
        transfer(self.owner, self.job, self.data, expected=409)
        self.confirm()
        key = transfer(self.owner, self.job, self.data)["preview_key"]
        for actor in (self.reviewer, self.peer):
            transfer(actor, self.job, self.data, expected=404)
            transfer(actor, self.job, self.data, key, expected=404)
        transfer(self.owner, uuid.uuid4().hex, self.data, expected=404)
        foreign = call("POST", "/tags", self.peer, {"name": "其他工作区"})["id"]
        transfer(self.owner, self.job, dict(self.data, tag_id=foreign), expected=404)
        # The first row is verified but ignored. The fourth has a fabricated citation.
        for selection in ([], [0], [3], [2, 0], [2, 2]):
            rows = [{"id": self.rows[i]["id"]} for i in selection]
            transfer(self.owner, self.job, dict(self.data, rows=rows), expected=422)
        self.assertEqual(call("GET", self.version_list, self.owner)["items"], [])

    def test_only_active_component_and_its_own_draft(self):
        self.confirm()
        global_tag = next(t for t in call("GET", "/tags", self.owner)["items"] if t["is_global"])
        transfer(self.owner, self.job, dict(self.data, tag_id=global_tag["id"]), expected=409)
        other = call("POST", "/tags", self.owner, {"name": "另一个组件"})["id"]
        version = call("POST", "/rule-versions", self.owner, dict(tag_id=self.tag, name="已有草稿"))["id"]
        target = dict(tag_id=self.tag, version_id=version, rows=self.data["rows"])
        transfer(self.owner, self.job, dict(target, tag_id=other), expected=409)
        call("PUT", "/tags/" + other, self.owner, {"status": "disabled"})
        transfer(self.owner, self.job, dict(self.data, tag_id=other), expected=409)
        point = add_point(self.owner, version)
        path = "/rule-versions/" + version
        before = call("GET", path + "/points", self.owner)["items"]
        wrong = dict(self.data["rows"][0], merge_point_id=point["id"])
        sibling = call("POST", "/rule-versions", self.owner, dict(tag_id=self.tag, name="兄弟草稿"))["id"]
        transfer(self.owner, self.job, dict(target, version_id=sibling, rows=[wrong]), expected=422)
        key = transfer(self.owner, self.job, target)["preview_key"]
        call("POST", path + "/publish", self.owner, {})
        transfer(self.owner, self.job, target, key, expected=409)
        transfer(self.owner, self.job, target, expected=409)
        self.assertEqual(call("GET", path + "/points", self.owner)["items"], before)

    def test_preview_concurrent_commit_provenance_and_duplicate_skip(self):
        self.confirm()
        standards = {2: self.edited, 3: self.quote, 5: self.manual["standard"]}
        data = dict(self.data, rows=[{"id": self.rows[n - 1]["id"]} for n in standards])
        plan = transfer(self.owner, self.job, data)
        self.assertEqual((plan["created"], plan["merged"], plan["skipped"]), (3, 0, 0))
        self.assertEqual({p["row"]: p["standard"] for p in plan["rows"]}, standards)
        self.assertTrue(all(p["action"] == "create" for p in plan["rows"]))
        key = plan["preview_key"]
        transfer(self.owner, self.job, self.data, key, expected=409)
        transfer(self.owner, self.job, dict(data, version_name="改名草稿"), key, expected=409)
        transfer(self.owner, self.job, data, "invalid", expected=409)
        self.assertEqual(call("GET", self.version_list, self.owner)["items"], [])
        with concurrent.futures.ThreadPoolExecutor(2) as pool:
            results = list(pool.map(lambda _: transfer(self.owner, self.job, data, key, (200, 409)), range(2)))
        self.assertEqual(sum(r.get("code") == "conflict" for r in results), 1)
        saved, = [r for r in results if "version_id" in r]
        self.assertEqual((saved["tag_id"], saved["created"], saved["merged"], saved["skipped"]), (self.tag, 3, 0, 0))
        version, = call("GET", self.version_list, self.owner)["items"]
        self.assertEqual((version["id"], version["status"], version["is_latest"]), (saved["version_id"], "draft", False))
        path = "/rule-versions/" + version["id"] + "/points"
        points = call("GET", path, self.owner)["items"]
        self.assertEqual(len(points), 3)
        self.assertEqual(len({point["code"] for point in points}), 3)
        for point in points:
            self.assertTrue(point["code"])
            self.assertEqual((point["rule_type"], point["severity"], point["requires_contract_basis"]),
                             ("custom", "major", True))
            source, = point["contract_sources"]
            number = source["row"]
            row = self.rows[number - 1]
            self.assertEqual((point["title"], point["standard"]), (row["title"], standards[number]))
            self.assertEqual((source["draft_id"], source["row_id"], source["standard"]),
                             (self.job, row["id"], standards[number]))
            self.assertEqual((source["contract_name"], source["locator_label"], source["quote"]),
                             (self.filename, row["citation"]["locator_label"], row["quote"]))
        again = transfer(self.owner, self.job, dict(tag_id=self.tag, version_id=version["id"], rows=data["rows"]))
        self.assertEqual((again["created"], again["merged"], again["skipped"]), (0, 0, 3))
        self.assertTrue(all(p["action"] == "skip" for p in again["rows"]))
        self.assertNotIn("preview_key", again)
        self.assertEqual(call("GET", path, self.owner)["items"], points)
        self.assertEqual(call("GET", self.path, self.owner)["rows"], self.rows)

    def test_exact_duplicate_without_provenance_never_replaces_the_original(self):
        self.confirm()
        version = call("POST", "/rule-versions", self.owner, dict(tag_id=self.tag, name="相同标准"))["id"]
        path = "/rule-versions/" + version + "/points"
        add_point(self.owner, version, self.rows[2]["title"], self.quote)
        before = call("GET", path, self.owner)["items"]
        plan = transfer(self.owner, self.job, dict(tag_id=self.tag, version_id=version, rows=self.data["rows"]))
        self.assertEqual((plan["created"], plan["merged"], plan["skipped"]), (0, 0, 1))
        self.assertNotIn("preview_key", plan)
        self.assertEqual(call("GET", path, self.owner)["items"], before)

    def test_explicit_merge_appends_and_rechecks_draft(self):
        self.confirm()
        version = call("POST", "/rule-versions", self.owner, dict(tag_id=self.tag, name="既有草稿"))["id"]
        path = "/rule-versions/" + version + "/points"
        add_point(self.owner, version, self.rows[1]["title"])
        point, = call("GET", path, self.owner)["items"]
        row = {"id": self.rows[1]["id"]}
        data = dict(tag_id=self.tag, version_id=version, rows=[row])
        create = transfer(self.owner, self.job, data)
        self.assertEqual(create["rows"][0]["action"], "create")
        self.assertTrue(create["rows"][0]["message"])
        merge = dict(data, rows=[dict(row, merge_point_id=point["id"])])
        transfer(self.owner, self.job, merge, create["preview_key"], expected=409)
        key = transfer(self.owner, self.job, merge)["preview_key"]
        self.assertEqual(call("GET", path, self.owner)["items"], [point])
        call("PUT", "/points/" + point["id"], self.owner, {"standard": "检查最新交付清单。"})
        current, = call("GET", path, self.owner)["items"]
        transfer(self.owner, self.job, merge, key, expected=409)
        self.assertEqual(call("GET", path, self.owner)["items"], [current])
        plan = transfer(self.owner, self.job, merge)
        self.assertEqual(plan["rows"][0]["action"], "merge")
        result = transfer(self.owner, self.job, merge, plan["preview_key"])
        self.assertEqual((result["created"], result["merged"], result["skipped"]), (0, 1, 0))
        transfer(self.owner, self.job, merge, plan["preview_key"], expected=409)
        merged, = call("GET", path, self.owner)["items"]
        for field in ("id", "code", "title", "category", "evidence_guidance"):
            self.assertEqual(merged[field], current[field])
        self.assertTrue(merged["standard"].startswith(current["standard"]))
        self.assertIn(self.edited, merged["standard"])
        self.assertEqual(merged["standard"], plan["rows"][0]["standard"])
        self.assertEqual(merged["contract_sources"][0]["standard"], self.edited)
        self.assertEqual(transfer(self.owner, self.job, data)["skipped"], 1)
        self.assertEqual(call("GET", "/rule-versions/" + version, self.owner)["status"], "draft")
        edit_path = "/points/" + point["id"]
        call("PUT", edit_path, self.owner, dict(expected_updated_at=current["updated_at"],
                                                 standard=current["standard"]), expected=409)
        self.assertEqual(call("GET", path, self.owner)["items"], [merged])
        call("PUT", edit_path, self.owner, dict(expected_updated_at=merged["updated_at"], title="合并后复核"))
        saved, = call("GET", path, self.owner)["items"]
        self.assertEqual(saved["title"], "合并后复核")
        self.assertEqual(saved["standard"], merged["standard"])
        self.assertEqual(saved["contract_sources"], merged["contract_sources"])

    def test_published_point_attaches_same_project_clause_once(self):
        self.confirm()
        row = self.rows[2]
        self.assertEqual((row["relation"], row["decision"]["action"]), ("new", "accept"))
        key = transfer(self.owner, self.job, self.data)["preview_key"]
        version = transfer(self.owner, self.job, self.data, key)["version_id"]
        path = "/rule-versions/" + version
        call("POST", path + "/publish", self.owner, {})
        point, = call("GET", path + "/points", self.owner)["items"]
        self.assertEqual(point["contract_sources"][0]["row_id"], row["id"])
        op = upload(self.owner, "report.txt", ("巡检报告\n" + self.quote).encode())
        report = wait(self.owner, "/records/" + op["operation_id"])["material_ids"][0]
        selection = dict(tag_id=self.tag, version_id=version, point_ids=[point["id"]])
        payload = dict(self.options, auto_submit=False, material_ids=[report],
                       contract_material_ids=[self.contract_id], selections=[selection])
        audit = call("POST", "/audits", self.owner, payload, uuid.uuid4().hex, 202)["audit_id"]
        wait(self.owner, "/audits/" + audit + "/progress")
        points = call("GET", "/audits/" + audit, self.owner)["points"]
        self.assertFalse(any("contract_sources" in p for p in points))
        self.assertEqual([p["id"] for p in points if p["standard"] == row["standard"]], [point["id"]])
        refs = [(p["id"], ref["citation"]) for p in points for ref in p.get("contract_rule_refs", [])
                if ref["draft_id"] == self.job and ref["row_id"] == row["id"]]
        self.assertEqual(refs, [(point["id"], row["citation"])])
