"""Approval, versioning and frozen evidence over HTTP on an isolated test instance."""
import concurrent.futures
import os
import time
import unittest
import uuid

from test_document_center import ROOT, multipart
from test_workflow import call, login, make_user, upload, wait


class Approvals(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        if not all(os.getenv(k) for k in ("AUDIT_TEST_URL", "AUDIT_TEST_GATEWAY", "AUDIT_TEST_ADMIN_PASSWORD")):
            raise unittest.SkipTest("requires isolated local server, admin and gateway fixture")
        cls.admin = login(os.getenv("AUDIT_TEST_ADMIN_USER", "admin"), os.environ["AUDIT_TEST_ADMIN_PASSWORD"])
        cls.person, cls.member, _ = make_user(cls.admin)
        cls.primary, cls.manager, _ = make_user(cls.admin, role="manager")
        cls.alternate, cls.reviewer, _ = make_user(cls.admin, role="manager")
        _, cls.outsider, _ = make_user(cls.admin)
        cls.models = {}
        for token in (cls.member, cls.manager):
            cls.models[token] = call("POST", "/models", token, {
                "base_url": os.environ["AUDIT_TEST_GATEWAY"], "model_id": "document-fixture"
            })["id"]

    def project(self, assigned=True):
        proj = call("POST", ROOT + "/projects", self.admin, {"name": "审批验收 " + uuid.uuid4().hex[:6]})["id"]
        self.assignment(proj, self.primary["id"] if assigned else "")
        return proj

    def assignment(self, project, manager):
        return call("PUT", "/approval-projects/" + project + "/assignment", self.admin,
                    {"manager_id": manager})

    def document(self, token, project):
        content = "合成巡检。凭证缺失。".encode()
        doc = multipart("/documents", token, {"project_id": project}, [("file", "验收.txt", content)])
        path = ROOT + "/documents/" + doc["id"]
        for _ in range(100):
            if call("GET", path, token)["parse_status"] == "parsed":
                break
            time.sleep(.1)
        task = call("POST", path + "/reviews", token, {"model_id": self.models[token]}, uuid.uuid4().hex, 202)["id"]
        self.assertEqual(wait(token, ROOT + "/reviews/" + task)["status"], "completed")
        source = "/approval-source/document/" + task
        self.assertTrue(call("GET", source, token)["can_submit"])
        return call("POST", source, token, {"project_id": project}), content, path

    def action(self, a, token, action, expected=200, **payload):
        body = dict(version=a["version"], action=action, note="验收意见", **payload)
        return call("POST", "/approvals/" + a["id"] + "/action", token, body, expected=expected)

    def verified(self, a):
        return {r["key"]: {"action": "verified", "note": "核对冻结的原件", "evidence_file_id": a["files"][0]["id"]}
                for r in a["items"] if r["required"]}

    def test_project_reassignment_requires_admin_and_keeps_history(self):
        p = self.project()
        for token, own in [(self.admin, True), (self.manager, False)]:
            directory = call("GET", "/approval-projects", token)["items"]
            self.assertIs(next(item for item in directory if item["id"] == p)["own_workspace"], own)
        path = "/approval-projects/" + p + "/assignment"
        new = {"manager_id": self.alternate["id"]}
        call("PUT", path, self.manager, new, expected=403)
        call("PUT", path, self.admin, new, expected=422)
        call("PUT", path, self.admin, dict(new, note="合成轮值交接"))
        records = call("GET", "/records?view=all&type=change&page_size=100", self.admin)["items"]
        entries = (call("GET", "/records/" + row["id"], self.admin) for row in records
                   if row["title"].startswith("指派项目审批经理"))
        entry = next(row for row in entries if row.get("note") == "合成轮值交接" and row["target_id"] == p)
        self.assertEqual(entry["previous_assignment"]["manager_id"], self.primary["id"])
        call("DELETE", "/records/" + entry["id"], self.admin, expected=409)
        call("PUT", "/admin/users/" + self.person["id"], self.member, {"role": "manager"}, expected=403)

    def test_self_registration_routes_waiting_approval_once(self):
        p = call("POST", ROOT + "/projects", self.manager, {"name": "自助登记 " + uuid.uuid4().hex[:6]})["id"]
        self.assignment(p, "")
        a, _, _ = self.document(self.manager, p)
        self.assertEqual(a["status"], "pending_assignment")
        path = "/approval-projects/" + p + "/assignment"
        call("PUT", path, self.reviewer, {"manager_id": self.alternate["id"]}, expected=403)

        def claim(_):
            return call("PUT", path, self.manager, {"manager_id": self.primary["id"]}, expected=(200, 409))

        with concurrent.futures.ThreadPoolExecutor(2) as pool:
            results = list(pool.map(claim, range(2)))
        self.assertEqual(sum(r.get("manager_id") == self.primary["id"] for r in results), 1)
        a = call("GET", "/approvals/" + a["id"], self.manager)
        self.assertEqual(a["status"], "pending_approval")
        self.assertEqual(a["assignee_id"], self.primary["id"])
        self.assertEqual(sum(e["action"] == "reassign" for e in a["history"]), 1)
        self.assertTrue(self.action(a, self.manager, "approve", decisions=self.verified(a))["self_approved"])
        records = call("GET", "/records?type=change&page_size=100", self.manager)["items"]
        events = [call("GET", "/records/" + r["id"], self.manager) for r in records
                  if r["title"].startswith("项目经理自助登记")]
        self.assertEqual([e["manager_id"] for e in events if e["target_id"] == p], [self.primary["id"]])

    def test_self_approval_and_replay(self):
        a, _, _ = self.document(self.manager, self.project())
        self.assertEqual(a["assignee_id"], self.primary["id"])
        decisions = self.verified(a)
        self.action(a, self.manager, "approve", 422)
        draft = self.action(a, self.manager, "draft", decisions=decisions)
        self.action(a, self.manager, "approve", 409, decisions=decisions)
        def submit(_):
            return self.action(draft, self.manager, "approve", (200, 409), decisions=decisions)
        with concurrent.futures.ThreadPoolExecutor(2) as pool:
            results = list(pool.map(submit, range(2)))
        done = [r for r in results if r.get("status") == "approved"]
        self.assertEqual(len(done), 1)
        self.assertTrue(done[0]["self_approved"])
        self.assertEqual(sum(e["action"] == "approve" for e in done[0]["history"]), 1)

    def test_exception_routing_and_evidence(self):
        p = self.project(False)
        a, original, docpath = self.document(self.member, p)
        path = "/approvals/" + a["id"]
        file = a["files"][0]["id"]
        self.assertEqual(a["status"], "pending_assignment")
        self.assignment(p, self.primary["id"])
        a = call("GET", path, self.manager)
        self.assertEqual(a["status"], "pending_approval")
        call("GET", path, self.outsider, expected=404)
        call("GET", "/approval-projects/" + p + "/exceptions", self.outsider, expected=403)
        self.assertNotIn("items", call("GET", path, self.admin))
        for token in (self.admin, self.outsider, self.reviewer):
            call("GET", path + "/files/" + file + "/text", token, expected=404)
            call("GET", path + "/files/" + file + "/download", token, expected=404)
        self.assertEqual("not_found", call("GET", path + "/files/" + file + "/preview", self.manager, expected=404)["code"])
        call("GET", "/materials/" + file, self.manager, expected=404)
        call("GET", path + "/files/" + uuid.uuid4().hex + "/download", self.manager, expected=404)
        self.action(a, self.member, "approve", 403)
        self.action(a, self.admin, "approve", 403)
        items = {r["key"]: {"action": "exception", "note": "签章前补件", "stage": "pre_signature",
                            "owner": "合成人员", "due": "2099-12-31"} for r in a["items"] if r["required"]}
        self.action(a, self.reviewer, "approve", 403, decisions=items)
        self.action(a, self.manager, "approve", 409, decisions=items)
        done = self.action(a, self.manager, "approve", decisions=items, ledger_revision=a["ledger_revision"])
        self.assertEqual(done["status"], "approved_with_exception")
        self.assertEqual([ev["action"] for ev in done["history"]].count("approve"), 1)
        self.assertFalse(any(ev["action"] == "request_review" for ev in done["history"]))
        self.assertEqual(len(done["exceptions"]), 1)
        self.assertEqual(call("GET", "/approval-projects/" + p + "/exceptions", self.manager)["items"][0]["id"],
                         done["exceptions"][0]["id"])
        self.action(a, self.manager, "approve", 409, decisions=items)
        call("DELETE", "/records/" + a["source_id"], self.member, expected=409)
        call("DELETE", docpath, self.member)
        call("DELETE", "/materials/" + file, self.member)
        self.assertEqual(call("GET", path + "/files/" + file + "/download", self.manager, raw=True), original)
        self.assertTrue(call("GET", path + "/files/" + file + "/text", self.manager)["items"])
        follow, _, _ = self.document(self.manager, p)
        verified = self.verified(follow)
        self.action(follow, self.manager, "approve", 409, decisions=verified)
        renew = {x["id"]: {"action": "renew", "note": "核准本次延期", "stage": "pre_signature",
                            "owner": "合成人员", "due": "2099-12-31"} for x in done["exceptions"]}
        self.action(follow, self.manager, "approve", 409, decisions=verified, prior_exceptions=renew,
                    ledger_revision=a["ledger_revision"])
        renewed = self.action(follow, self.manager, "approve", decisions=verified, prior_exceptions=renew,
                              ledger_revision=follow["ledger_revision"])
        self.assertTrue(renewed["self_approved"])
        self.assertEqual(renewed["status"], "approved_with_exception")
        self.assertEqual({x["id"] for x in renewed["exceptions"]}, set(renew))
        follow, _, _ = self.document(self.manager, p)
        verified = self.verified(follow)
        closes = {x["id"]: {"action": "close", "note": "新原件核销", "evidence_file_id": follow["files"][0]["id"]}
                  for x in done["exceptions"]}
        final = self.action(follow, self.manager, "approve", decisions=verified, prior_exceptions=closes)
        self.assertEqual(final["status"], "approved")
        self.assertTrue(all(v["status"] == "closed" for v in final["exceptions"]))

    def test_returned_approval_has_only_one_successor(self):
        project = self.project()
        a, _, path = self.document(self.member, project)
        self.assertEqual(a["document_id"], path.rsplit("/", 1)[1])
        self.assertNotIn("document_id", call("GET", "/approvals/" + a["id"], self.manager))
        self.action(a, self.manager, "return")
        def submit_replacement():
            review = call("POST", path + "/reviews", self.member,
                          {"model_id": self.models[self.member]}, uuid.uuid4().hex, 202)
            self.assertEqual(wait(self.member, ROOT + "/reviews/" + review["id"])["status"], "completed")
            return "/approval-source/document/" + review["id"]
        urls = [submit_replacement(), submit_replacement()]
        def replace(url):
            return call("POST", url, self.member, {"project_id": project, "supersedes_id": a["id"]},
                        expected=(200, 409))
        with concurrent.futures.ThreadPoolExecutor(2) as pool:
            results = list(pool.map(replace, urls))
        successors = [row["id"] for row in results if row.get("previous_id") == a["id"]]
        self.assertEqual(len(successors), 1)
        old = call("GET", "/approvals/" + a["id"], self.member)
        self.assertEqual(old["status"], "returned")
        self.assertEqual(old["next_id"], successors[0])
        self.assertFalse(old["can_resubmit"])
        source = "/approval-source/document/" + a["source_id"]
        self.assertFalse(call("GET", source, self.member)["can_submit"])
        call("POST", source, self.member, {"project_id": project}, expected=409)

    def test_incomplete_draft_and_same_snapshot_project_binding(self):
        p = self.project()
        a, _, _ = self.document(self.member, p)
        partial = {a["items"][0]["key"]: {"action": "verified", "note": ""}}
        draft = self.action(a, self.manager, "draft", decisions=partial)
        self.action(draft, self.manager, "approve", expected=422, decisions=partial)
        returned = self.action(draft, self.manager, "return", decisions=partial)
        self.assertEqual(returned["status"], "returned")
        source = "/approval-source/document/" + a["source_id"]
        call("POST", source, self.member, {"project_id": self.project()}, expected=409)
        again = call("POST", source, self.member, {"project_id": p})
        self.assertEqual(again["previous_id"], a["id"])

    def test_return_withdraw_resubmit_and_demotion(self):
        p = self.project()
        a, _, _ = self.document(self.member, p)
        withdrawn = self.action(a, self.member, "withdraw")
        self.assertEqual(withdrawn["status"], "withdrawn")
        source = "/approval-source/document/" + a["source_id"]
        again = call("POST", source, self.member, {"project_id": p})
        self.assertEqual(again["previous_id"], a["id"])
        role_path = "/admin/users/" + self.primary["id"]
        call("PUT", role_path, self.admin, {"role": "user"})
        try:
            self.action(again, self.manager, "approve", 403)
            self.assertEqual(call("GET", "/approvals/" + again["id"], self.member)["status"], "pending_assignment")
        finally:
            call("PUT", role_path, self.admin, {"role": "manager"})
        returned = self.action(again, self.manager, "return")
        self.assertEqual(returned["status"], "returned")

    def test_batch_auto_submission_and_retry(self):
        p = self.project()
        token = self.manager
        op = upload(token, "记录.txt", "合成巡检记录。完成合同约定。".encode())
        file = wait(token, "/records/" + op["operation_id"])["material_ids"][0]
        model = call("POST", "/models", token, {"base_url": os.environ["AUDIT_TEST_GATEWAY"],
                                               "model_id": "fixture"})["id"]
        params = {"material_ids": [file], "model_id": model, "project_id": p}
        def run(path, body):
            job = call("POST", path, token, body, uuid.uuid4().hex, 202)
            url = "/audits/" + job["audit_id"]
            self.assertIn(wait(token, url + "/progress")["status"], ("completed", "partial_success"))
            return url, call("GET", "/approval-source/audit/" + job["audit_id"], token)["approval"]
        _, private = run("/audits", dict(params, auto_submit=False))
        self.assertIsNone(private)
        url, a = run("/audits", params)
        self.assertEqual(a["project_id"], p)
        items = [r for r in a["items"] if r["key"].startswith("point:")]
        self.assertGreater(len(items), 1)
        retained = {item["key"]: {"action": "verified", "note": "原件已核实", "evidence_file_id": file}
                    for item in items[:2]}
        self.action(a, token, "draft", decisions=retained)
        _, revised = run(url + "/retry", {"point_ids": [items[0]["key"].split(":", 1)[1]]})
        self.assertEqual(revised["decisions"], {items[1]["key"]: retained[items[1]["key"]]})
        self.assertEqual(revised["previous_id"], a["id"])
        self.assertEqual({r["key"] for r in a["items"]}, {r["key"] for r in revised["items"]})
        self.assertEqual(call("GET", "/approvals/" + a["id"], token)["status"], "superseded")

    def test_batch_return_supplement_and_self_check(self):
        token = self.member
        project, other = self.project(), self.project()
        files = []
        for name in ("巡检台账.txt", "服务总结.txt"):
            job = upload(token, name, (name + " 记录本月巡检一次。").encode())
            files.append(wait(token, "/records/" + job["operation_id"])["material_ids"][0])
        def model(name):
            return call("POST", "/models", token, {"base_url": os.environ["AUDIT_TEST_GATEWAY"], "model_id": name})["id"]
        original = dict(project_id=project, material_ids=files, model_id=model("one-sided-fixture"),
                        review_stage="pre_signature")
        def run(body, path="/audits"):
            job = call("POST", path, token, body, uuid.uuid4().hex, 202)
            result = "/audits/" + job["audit_id"]
            wait(token, result + "/progress")
            return call("GET", result, token), "/approval-source/audit/" + job["audit_id"]
        def todos():
            return {r["id"]: r for r in call("GET", "/workbench", token)["todos"]}
        report, src = run(original)
        cross = next(r for r in report["results"] if r["category"] == "contradiction")
        self.assertEqual((cross["verdict"], cross["diagnostic_code"]), ("doubt", "insufficient_cross_evidence"))
        self.assertEqual(len(cross["citations"]), 1)
        self.assertEqual(report["cross_findings"], [])
        self.assertEqual(report["summary"]["fail"], 0)
        old = call("GET", src, token)["approval"]
        link = dict(original, supersedes_id=old["id"])
        call("POST", "/audits", token, link, uuid.uuid4().hex, 409)
        self.action(old, self.manager, "return")
        self.assertEqual(todos()[old["id"]]["return_note"], "验收意见")
        # A different workspace can see the formal project but cannot claim this return.
        unrelated = upload(self.manager, "部门巡检.txt", "部门巡检已完成。".encode())
        other_file = wait(self.manager, "/records/" + unrelated["operation_id"])["material_ids"][0]
        call("POST", "/audits", self.manager, dict(link, material_ids=[other_file],
                                                   model_id=self.models[self.manager]), uuid.uuid4().hex, 409)
        doc, _, _ = self.document(token, project)
        self.action(doc, self.manager, "return")
        call("POST", "/audits", token, dict(link, supersedes_id=doc["id"]), uuid.uuid4().hex, 409)
        for bad, code in [(dict(project_id=other), 409), (dict(project_id=""), 422),
                          (dict(supersedes_id=uuid.uuid4().hex), 404)]:
            call("POST", "/audits", token, dict(link, **bad), uuid.uuid4().hex, code)
        # Same project alone must never claim a return.
        _, independent = run(original)
        self.assertFalse(call("GET", independent, token)["approval"]["previous_id"])
        # Give the scope check a contract too, so every point reaches the failing gateway.
        basis = upload(token, "验收合同.txt", "本期至少巡检一次。".encode())
        contract = wait(token, "/records/" + basis["operation_id"])["material_ids"][0]
        failed, _ = run(dict(link, model_id=model("bad-quote"), contract_material_ids=[contract]))
        self.assertEqual(failed["status"], "failed")
        self.assertIn(old["id"], todos())
        slow = model("slow-fixture")
        cancel = call("POST", "/audits", token, dict(link, model_id=slow), uuid.uuid4().hex, 202)
        cancel_path = "/audits/" + cancel["audit_id"]
        call("POST", cancel_path + "/cancel", token, {})
        self.assertEqual(wait(token, cancel_path + "/progress")["status"], "cancelled")
        self.assertIn(old["id"], todos())
        check, check_src = run(dict(link, auto_submit=False))
        res = call("GET", check_src, token)
        self.assertTrue(res["can_submit"])
        self.assertIsNone(res["approval"])
        self.assertEqual(res["supersedes_id"], old["id"])
        _, retry_src = run({"point_ids": [cross["point_id"]]}, "/audits/" + check["id"] + "/retry")
        self.assertIn(old["id"], todos())
        self.assertEqual(call("GET", retry_src, token)["supersedes_id"], old["id"])
        call("POST", retry_src, token, {"project_id": other}, expected=409)
        call("POST", retry_src, token, {"project_id": project, "supersedes_id": uuid.uuid4().hex}, expected=409)
        sent = call("POST", retry_src, token, {"project_id": project})
        self.assertEqual(sent["previous_id"], old["id"])
        self.assertNotIn(old["id"], todos())
        self.assertFalse(call("GET", check_src, token)["can_submit"])
        call("POST", check_src, token, {"project_id": project}, expected=409)
        self.action(sent, self.manager, "return")
        new = dict(link, supersedes_id=sent["id"], model_id=slow)
        def submit(_):
            return call("POST", "/audits", token, new, uuid.uuid4().hex, (202, 409))
        with concurrent.futures.ThreadPoolExecutor(2) as pool:
            accepted = [r for r in pool.map(submit, range(2)) if r.get("audit_id")]
        self.assertEqual(len(accepted), 1)
        self.assertIn(sent["id"], todos())
        pending = call("GET", "/approvals/" + sent["id"], token)
        self.assertTrue(pending["replacement_pending"])
        self.assertFalse(pending["can_resubmit"])
        wait(token, "/audits/" + accepted[0]["audit_id"] + "/progress")
        fresh = call("GET", "/approval-source/audit/" + accepted[0]["audit_id"], token)["approval"]
        self.assertEqual((fresh["previous_id"], fresh["scope_stage"]), (sent["id"], "pre_signature"))
        self.assertEqual(call("GET", retry_src, token)["approval"]["next_id"], fresh["id"])
        self.assertNotIn(sent["id"], todos())
        self.action(fresh, self.manager, "approve", decisions=self.verified(fresh))
        self.assertNotIn(sent["id"], todos())
        self.assertIn(doc["id"], todos())
        mine = {r["id"] for r in call("GET", "/workbench", token)["submissions"]}
        self.assertIn(fresh["id"], mine)
        self.assertTrue(mine.isdisjoint({sent["id"], old["id"]}))
        call("POST", "/audits", token, new, uuid.uuid4().hex, 409)

    def test_project_self_check_retry_routing(self):
        project = self.project()
        token = self.member
        upload_job = upload(token, "巡检记录.txt", "本周期完成两次巡检。".encode())
        material = wait(token, "/records/" + upload_job["operation_id"])["material_ids"][0]

        def run(path, params):
            job = call("POST", path, token, params, uuid.uuid4().hex, 202)
            audit = "/audits/" + job["audit_id"]
            wait(token, audit + "/progress")
            return audit, call("GET", audit, token)

        for model_id in ("fixture", "bad-quote"):
            with self.subTest(model=model_id):
                model = call("POST", "/models", token, {"base_url": os.environ["AUDIT_TEST_GATEWAY"],
                                                      "model_id": model_id})["id"]
                path, report = run("/audits", {"project_id": project, "auto_submit": False,
                                               "material_ids": [material], "model_id": model})
                point = next(row["point_id"] for row in report["results"]
                             if model_id == "fixture" or row["verdict"] == "incomplete")
                # The PC report submits only the selected point IDs, even on a second retry.
                retry = {"point_ids": [point]}
                for _ in range(2):
                    path, report = run(path + "/retry", retry)
                    self.assertEqual(report["project_id"], project)
                    self.assertIs(report["auto_submit"], False)
                    source = "/approval-source/audit/" + report["id"]
                    self.assertIsNone(call("GET", source, token)["approval"])
                if model_id == "bad-quote":
                    self.assertEqual(report["status"], "failed")
                    continue

                # Explicit submission remains possible, both on retry and from the report.
                _, explicit = run(path + "/retry", dict(retry, auto_submit=True))
                explicit_source = "/approval-source/audit/" + explicit["id"]
                self.assertEqual(call("GET", explicit_source, token)["approval"]["project_id"], project)
                manual = call("POST", source, token, {"project_id": project})
                _, revision = run(path + "/retry", retry)
                next_source = "/approval-source/audit/" + revision["id"]
                self.assertEqual(call("GET", next_source, token)["approval"]["previous_id"], manual["id"])
