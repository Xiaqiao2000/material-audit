"""Audit point choices against a disposable server and the loopback review fixture."""
import os
import uuid

from test_document_center import ROOT
from test_strict_review import StrictCase
from test_workflow import call, make_user, wait


class OptionalRules(StrictCase):
    def setUp(self):
        self.payload = self.data("optional")
        del self.payload["strict_full_text"]
        tags = call("GET", "/tags", self.owner)["items"]
        self.global_tag = next(t["id"] for t in tags if t["is_global"])
        self.components = [t["id"] for t in tags if not t["is_global"]]
        self.old_version = call("GET", "/rules/mandatory", self.owner)["items"][0]["version_id"]
        self.baseline, self.options = self.publish(self.global_tag, self.old_version)
        self.required = [p["id"] for p in call("GET", "/rules/mandatory", self.owner)["items"]]
        self.assertEqual(len(self.required), 4)

    def publish(self, tag, clone=""):
        version = call("POST", "/rule-versions", self.owner, dict(
            name=self.run_name, tag_id=tag, clone_from_id=clone))["id"]
        path = "/rule-versions/" + version
        kinds = ["custom", "custom", "custom"]
        if not clone:
            kinds.insert(0, "mandatory")
        ids = []
        for i, kind in enumerate(kinds):
            point = call("POST", path + "/points", self.owner, dict(
                code=f"{self.run_name}-{i}", title=f"记录核对 {i}", category="巡检", rule_type=kind,
                standard=f"核对第{i}项巡检次数。", severity="normal"))
            ids.append(point["id"])
        call("POST", path + "/publish", self.owner, {})
        return dict(tag_id=tag, version_id=version), ids

    def completed(self, path, expected):
        self.assertEqual(wait(self.owner, path + "/progress")["status"], "completed")
        report = call("GET", path, self.owner)
        self.assertCountEqual([p["id"] for p in report["points"]], expected)
        self.assertCountEqual([r["point_id"] for r in report["results"]], expected)
        self.assertEqual(report["coverage"]["rule_review"]["total_points"], len(expected))
        return report

    def test_only_chosen_options_reach_the_gateway_and_freeze_once(self):
        first, a = self.publish(self.components[0])
        second, b = self.publish(self.components[1])
        selections = [
            dict(first, point_ids=[a[1], a[3], a[1]]),
            dict(self.baseline, point_ids=[self.options[1]]),
            dict(second, point_ids=[b[2]]),
        ]
        path = self.submit(dict(self.payload, selections=selections))
        mandatory = self.required + [a[0], b[0]]
        chosen = mandatory + [a[1], a[3], self.options[1], b[2]]
        parent = self.completed(path, chosen)
        self.assertCountEqual([v["id"] for v in parent["rule_versions"]], [s["version_id"] for s in selections])
        self.verify_originals(parent, self.trace())
        call("GET", path, self.other, expected=404)
        call("POST", path + "/retry", self.owner, dict(point_ids=[a[2]]), uuid.uuid4().hex, 422)

        # A retained component version is valid. Its mandatory IDs were also
        # sent by older re-audit clients. Neither form can remove those rules.
        self.publish(self.components[0])
        cleared = [dict(self.baseline, point_ids=[]), dict(first, point_ids=[a[0]]), second]
        child_path = self.submit(dict(model_id=self.payload["model_id"], auto_submit=False,
                                      selections=cleared), path + "/reaudit")
        child = self.completed(child_path, mandatory)
        self.assertEqual(child["materials"], parent["materials"])
        self.assertCountEqual(self.trace()["synthesizing"], chosen + mandatory)
        self.completed(self.submit(self.payload), self.required)
        self.assertCountEqual(self.trace()["synthesizing"], chosen + mandatory + self.required)
        original = call("GET", path, self.owner)
        for key in ("points", "rule_versions", "results"):
            self.assertEqual(original[key], parent[key])

    def test_confirmed_contract_is_additive_to_selected_points_on_submission(self):
        manager, reviewer, _ = make_user(self.admin, role="manager")
        project = call("POST", ROOT + "/projects", self.admin, {"name": self.run_name})["id"]
        call("PUT", "/approval-projects/" + project + "/assignment", self.admin, {"manager_id": manager["id"]})
        model = call("POST", "/models", self.owner, dict(
            base_url=os.environ["AUDIT_TEST_GATEWAY"], model_id="contract-fixture"))["id"]
        contract, = self.payload["contract_material_ids"]
        call("PUT", "/materials/" + contract, self.owner, {"purpose": "contract"})
        job = call("POST", "/contract-rules", self.owner, dict(
            project_id=project, model_id=model, material_id=contract))["id"]
        path = "/contract-rules/" + job
        draft = wait(reviewer, path)
        decisions = [dict(id=r["id"], action="accept" if r["verified"] and r["relation"] == "new" else "ignore")
                     for r in draft["rows"]]
        call("POST", path + "/confirm", reviewer, dict(decisions=decisions))

        group, ids = self.publish(self.components[0])
        selections = [dict(self.baseline, point_ids=[self.options[1]]), dict(group, point_ids=[ids[2]])]
        audit = self.submit(dict(self.payload, selections=selections, contract_material_ids=[contract],
                                 project_id=project, auto_submit=True))
        self.assertEqual(wait(self.owner, audit + "/progress")["status"], "completed")
        report = call("GET", audit, self.owner)
        extra, = [p for p in report["points"] if p.get("project_contract_point")]
        self.assertEqual(extra["version_id"], job)
        expected = self.required + [self.options[1], ids[0], ids[2], extra["id"]]
        self.assertCountEqual([p["id"] for p in report["points"]], expected)
        approval = call("GET", "/approval-source/audit/" + report["id"], self.owner)["approval"]
        self.assertEqual(approval["project_id"], project)
        self.assertCountEqual([r["key"] for r in approval["items"] if r["key"].startswith("point:")],
                              ["point:" + point for point in expected])

    def test_reject_wrong_version_or_point_instead_of_changing_scope(self):
        component, ids = self.publish(self.components[0])
        current = self.baseline["version_id"]
        foreign_tag = next(t for t in call("GET", "/tags", self.other)["items"] if t["is_global"])
        foreign_version = call("GET", "/rules/mandatory", self.other)["items"][0]["version_id"]
        foreign = dict(tag_id=foreign_tag["id"], version_id=foreign_version, point_ids=[])
        call("POST", "/audits", self.owner, dict(self.payload, selections=[foreign]), uuid.uuid4().hex, 404)
        call("POST", "/audits", self.owner, dict(self.payload, selections=[
            dict(self.baseline, point_ids=[self.options[0], self.required[0]])]), uuid.uuid4().hex, 422)
        call("POST", "/audits", self.owner, dict(self.payload, selections=[self.baseline, self.baseline]),
             uuid.uuid4().hex, 422)
        call("POST", "/rule-versions/" + component["version_id"] + "/disable", self.owner, {})
        for selection, kind, bad_id in (
            (dict(self.baseline, version_id=foreign_version), "version", foreign_version),
            (dict(self.baseline, version_id=self.old_version), "version", self.old_version),
            (dict(self.baseline, point_ids=[ids[1]]), "point", ids[1]),
            (dict(component, version_id=current), "version", current),
            (component, "version", component["version_id"]),
        ):
            with self.subTest(kind=kind):
                error = call("POST", "/audits", self.owner, dict(self.payload, selections=[selection]),
                             uuid.uuid4().hex, 409)
                self.assertEqual(error["code"], "rules_changed")
                self.assertEqual(error["details"][f"invalid_{kind}_ids"], [bad_id])

    def test_exact_scope_for_a_component_with_thirty_mandatory_points(self):
        version = call("POST", "/rule-versions", self.owner,
                       dict(name=self.run_name, tag_id=self.components[0]))["id"]
        url = "/rule-versions/" + version
        ids = [call("POST", url + "/points", self.owner, dict(
            code=f"SELECT-{i}", title=f"专项记录 {i}", category="巡检", rule_type="mandatory",
            standard=f"检查第{i}项。", severity="normal"))["id"] for i in range(30)]
        call("POST", url + "/publish", self.owner, {})
        chosen = ids[::10]
        selection = dict(tag_id=self.components[0], version_id=version, selection_mode="explicit")
        path = self.submit(dict(self.payload, selections=[dict(selection, point_ids=chosen + chosen)]))
        first = self.completed(path, self.required + chosen)
        snapshot = next(v for v in first["rule_versions"] if v["id"] == version)
        self.assertEqual(snapshot["selection_mode"], "explicit")
        retry = self.submit(dict(model_id=self.payload["model_id"], auto_submit=False,
                                 selections=[dict(selection, point_ids=[])]), path + "/reaudit")
        self.completed(retry, self.required)
        self.assertCountEqual(self.trace()["synthesizing"], self.required * 2 + chosen)
        self.assertEqual(call("GET", path, self.owner)["points"], first["points"])
        self.assertEqual(len(call("GET", url + "/points", self.owner)["items"]), 30)
        for bad in (selection, dict(selection, point_ids=None),
                    dict(selection, point_ids=[], selection_mode="all"),
                    dict(self.baseline, selection_mode="explicit", point_ids=[])):
            call("POST", "/audits", self.owner, dict(self.payload, selections=[bad]), uuid.uuid4().hex, 422)
        call("POST", "/audits", self.owner, dict(self.payload, selections=[
            dict(selection, point_ids=[self.required[0]])]), uuid.uuid4().hex, 409)

    def test_empty_component_only_restores_confirmed_contract_target(self):
        manager, reviewer, _ = make_user(self.admin, role="manager")
        project = call("POST", ROOT + "/projects", self.admin, {"name": self.run_name})["id"]
        call("PUT", "/approval-projects/" + project + "/assignment", self.admin, {"manager_id": manager["id"]})
        model = call("POST", "/models", self.owner, dict(
            base_url=os.environ["AUDIT_TEST_GATEWAY"], model_id="contract-fixture"))["id"]
        contract, = self.payload["contract_material_ids"]
        call("PUT", "/materials/" + contract, self.owner, {"purpose": "contract"})
        group, ids = self.publish(self.components[0])
        job = call("POST", "/contract-rules", self.owner, dict(
            project_id=project, model_id=model, material_id=contract, version_ids=[group["version_id"]]))["id"]
        path = "/contract-rules/" + job
        draft = wait(reviewer, path)
        decisions = [dict(id=r["id"], action="ignore") for r in draft["rows"]]
        manual = dict(title="本期巡检", standard="核对台账巡检次数", target_id=ids[2],
                      quote=self.files[self.contract][0])
        call("POST", path + "/confirm", reviewer, dict(decisions=decisions, manual=[manual]))
        payload = dict(self.payload, selections=[dict(group, point_ids=[], selection_mode="explicit")],
                       project_id=project, auto_submit=True)
        expected = self.required + [ids[2]]
        report = self.completed(self.submit(payload), expected)
        approval = call("GET", "/approval-source/audit/" + report["id"], self.owner)["approval"]
        self.assertEqual(approval["project_id"], project)
        self.assertCountEqual([i["key"] for i in approval["items"] if i["key"].startswith("point:")],
                              ["point:" + point for point in expected])
