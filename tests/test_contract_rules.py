"""Contract-rule lifecycle through upload, manager confirmation and a frozen audit."""
import hashlib
import json
import os
import unittest
import uuid

from test_document_center import ROOT
from test_workflow import call, login, make_user, upload, wait


class ContractRules(unittest.TestCase):
    def test_truncated_group_resumes_at_failed_half(self):
        admin = login(os.getenv("AUDIT_TEST_ADMIN_USER", "admin"), os.environ["AUDIT_TEST_ADMIN_PASSWORD"])
        _, member, _ = make_user(admin)
        marker = uuid.uuid4().hex
        project = call("POST", ROOT + "/projects", admin, {"name": "截断续跑 " + marker[:8]})["id"]
        manager, reviewer, _ = make_user(admin, role="manager")
        call("PUT", "/approval-projects/" + project + "/assignment", admin, {"manager_id": manager["id"]})
        model = call("POST", "/models", member, dict(base_url=os.environ["AUDIT_TEST_GATEWAY"],
                     model_id="contract-split-fixture", max_retries=1, max_concurrency=1,
                     context_window=65536, max_tokens=32768))["id"]
        left = "前半" + marker + "甲" * 3300 + "。"
        right = "后半" + marker + "乙" * 3300 + "。"
        text = "\n".join(["首组" + marker + "甲" * 7000, left + right, "末组" + marker + "乙" * 7000])
        task = upload(member, marker + ".txt", text.encode())
        material = wait(member, "/records/" + task["operation_id"])["files"][0]["material_id"]
        call("PUT", "/materials/" + material, member, {"purpose": "contract"})
        options = dict(project_id=project, material_id=material, model_id=model)

        def submit():
            job = call("POST", "/contract-rules", member, options)["id"]
            return wait(reviewer, "/contract-rules/" + job)

        failed = submit()
        self.assertEqual(failed["status"], "failed")
        self.assertIn("第 2/3 组条款：模型未返回有效 JSON", failed["error_message"])
        self.assertEqual((failed["done"], failed["total"]), (1, 3))
        self.assertFalse(failed["can_confirm"])
        self.assertNotIn("rows", failed)
        self.assertNotIn("partial_chunks", failed)
        draft = submit()
        self.assertEqual(draft["status"], "completed", draft.get("error_message"))
        self.assertEqual((draft["done"], draft["total"]), (3, 3))
        self.assertTrue(draft["can_confirm"])
        rows = draft["rows"]
        self.assertEqual([r["quote"] for r in rows], ["首组", "前半", "后半", "末组"])
        self.assertEqual([r["difference"] for r in rows], ["1", "1", "2", "1"])
        self.assertTrue(all(r["verified"] for r in rows))
        self.assertEqual(rows[1]["citation"]["segment_id"], rows[2]["citation"]["segment_id"])
        self.assertEqual(rows[2]["citation"]["start"], len(left))

    def test_contract_retries_only_empty_group(self):
        admin = login(os.getenv("AUDIT_TEST_ADMIN_USER", "admin"), os.environ["AUDIT_TEST_ADMIN_PASSWORD"])
        _, member, _ = make_user(admin)
        manager, reviewer, _ = make_user(admin, role="manager")
        project = call("POST", ROOT + "/projects", admin, {"name": "分组重试 " + uuid.uuid4().hex[:8]})["id"]
        call("PUT", "/approval-projects/" + project + "/assignment", admin, {"manager_id": manager["id"]})
        model = call("POST", "/models", member, dict(base_url=os.environ["AUDIT_TEST_GATEWAY"],
                     model_id="contract-retry-fixture", max_retries=1, max_concurrency=2,
                     context_window=65536, max_tokens=8192, supports_json_mode=True))["id"]

        def extract(text):
            task = upload(member, "分组测试-" + uuid.uuid4().hex + ".txt", text.encode())
            file = wait(member, "/records/" + task["operation_id"])["files"][0]
            call("PUT", "/materials/" + file["material_id"], member, {"purpose": "contract"})
            options = dict(project_id=project, material_id=file["material_id"], model_id=model)
            job = call("POST", "/contract-rules", member, options)["id"]
            return wait(reviewer, "/contract-rules/" + job)

        marker = uuid.uuid4().hex
        clauses = ["第%d组应提供巡检记录%s。" % (i, marker) for i in range(1, 7)]
        draft = extract("\n".join(clause + "甲" * 7000 for clause in clauses))
        self.assertEqual(draft["status"], "completed", draft.get("error_message"))
        self.assertEqual((draft["total"], draft["done"]), (6, 6))
        self.assertEqual([r["quote"] for r in draft["rows"]], clauses)
        self.assertTrue(all(r["verified"] for r in draft["rows"]))
        self.assertEqual([r["difference"] for r in draft["rows"]], ["2", "1", "1", "1", "1", "1"])
        failed = extract("持续空响应。" + marker)
        self.assertEqual(failed["status"], "failed")
        self.assertIn("第 1/1 组条款：模型返回空内容", failed["error_message"])
        self.assertFalse(failed["can_confirm"])

    def test_confirmed_rules_are_scoped_and_frozen(self):
        if not os.getenv("AUDIT_TEST_GATEWAY"):
            self.skipTest("requires a dedicated instance and local gateway fixture")
        admin = login(os.getenv("AUDIT_TEST_ADMIN_USER", "admin"), os.environ["AUDIT_TEST_ADMIN_PASSWORD"])
        _, member, _ = make_user(admin)
        manager, reviewer, _ = make_user(admin, role="manager")
        _, outsider, _ = make_user(admin)

        def project():
            p = call("POST", ROOT+"/projects", admin, {"name":"规则试验 "+uuid.uuid4().hex[:8]})["id"]
            call("PUT","/approval-projects/"+p+"/assignment",admin,{"manager_id":manager["id"]})
            return p

        project_id, other = project(), project()
        model = call("POST","/models",member,{"base_url":os.environ["AUDIT_TEST_GATEWAY"],"model_id":"contract-fixture"})["id"]
        options = dict(project_id=project_id,model_id=model,version_ids=[])
        templates = call("GET", "/contract-rule-templates", member)["items"]
        self.assertEqual(templates[0]["id"], "delivery")
        self.assertTrue(templates[0].get("default"))
        maintenance = next(t for t in templates if t["id"] == "maintenance")
        custom_text = "只核对巡检报告。\n签收另查。  "
        options["extraction_prompt"] = {"template_id": maintenance["id"], "content": custom_text}
        bound = uuid.uuid4().hex
        contract = "每季度提供巡检报告。"
        parts = []
        for key,value in {"purpose":"contract","contract_rule_options":json.dumps(options)}.items():
            parts.append(f'--{bound}\r\nContent-Disposition: form-data; name="{key}"\r\n\r\n{value}\r\n')
        parts.append(f'--{bound}\r\nContent-Disposition: form-data; name="files"; filename="contract.txt"\r\n\r\n{contract}\r\n--{bound}--\r\n')
        op=call("POST","/materials/upload",member,''.join(parts).encode(),expected=202,headers={"Content-Type":"multipart/form-data; boundary="+bound})
        file=wait(member,"/records/"+op["operation_id"])["files"][0]
        draft_id=file["contract_rule_id"]
        path="/contract-rules/"+draft_id
        draft=wait(reviewer,path)
        self.assertEqual(draft["status"],"completed",draft.get("error_message"))
        self.assertTrue(draft["can_confirm"])
        snapshot = draft["extraction_prompt"]
        self.assertEqual(snapshot["template_name"], maintenance["name"])
        self.assertEqual(snapshot["content"], custom_text)
        self.assertIn(custom_text, snapshot["system_prompt"])
        # The fixture fingerprints the system message it actually received.
        self.assertEqual(draft["rows"][0]["difference"], hashlib.sha256(snapshot["system_prompt"].encode()).hexdigest())
        material_options = dict(options, material_id=file["material_id"])
        for invalid in ({"template_id": "unknown"}, {"template_id": "general", "content": "  "},
                        {"template_id": "custom", "content": "字" * 8001}):
            call("POST", "/contract-rules", member, dict(material_options, extraction_prompt=invalid), expected=422)
        second_text = "仅提取季度巡检。"
        second_options = dict(material_options, extraction_prompt={"template_id": maintenance["id"], "content": second_text})
        second_id = call("POST", "/contract-rules", member, second_options)["id"]
        self.assertNotEqual(second_id, draft_id)
        self.assertEqual(call("POST", "/contract-rules", member, second_options)["id"], second_id)
        second = wait(reviewer, "/contract-rules/" + second_id)
        self.assertEqual(second["extraction_prompt"]["content"], second_text)
        second_hash = hashlib.sha256(second["extraction_prompt"]["system_prompt"].encode()).hexdigest()
        self.assertEqual(second["rows"][0]["difference"], second_hash)
        self.assertEqual(call("GET", path, reviewer)["extraction_prompt"], snapshot)
        self.assertEqual(call("GET",path+"/original",reviewer,raw=True).decode(),contract)
        call("GET",path,outsider,expected=404)
        call("GET",path+"/original",outsider,expected=404)
        self.assertEqual(call("POST","/contract-rules",member,dict(options,material_id=file["material_id"]))["id"],draft_id)
        decision=[dict(id=r["id"],action="accept" if r["verified"] else "ignore") for r in draft["rows"]]
        confirm=lambda t,code:call("POST",path+"/confirm",t,{"decisions":decision},expected=code)
        confirm(member,403)
        confirm(reviewer,422)
        for row,dec in zip(draft["rows"],decision):
            if row["relation"]=="conflict":dec.update(action="edit",standard="每季度提供巡检报告",note="按本项目已核实的季度约定")
        decision[-1]["action"]="accept"
        confirm(reviewer,422)
        decision[-1]["action"]="ignore"
        manual=dict(title="人工补录",standard="按季检查巡检报告",quote="虚构的时限")
        call("POST",path+"/confirm",reviewer,dict(decisions=decision,manual=[manual]),expected=422)
        manual.update(quote=contract,target_id=draft["base_points"][0]["id"])
        call("POST",path+"/confirm",reviewer,dict(decisions=decision,manual=[manual]))
        confirm(reviewer,409)
        self.assertEqual(call("GET",path,reviewer)["confirmed_by"]["id"],manager["id"])
        delivery=wait(member,"/records/"+upload(member,"报告.txt",contract.encode())["operation_id"])["material_ids"][0]

        def audit(p):
            payload=dict(project_id=p,auto_submit=False,model_id=model,material_ids=[delivery],contract_material_ids=[file["material_id"]])
            a=call("POST","/audits",member,payload,uuid.uuid4().hex,202)["audit_id"]
            wait(member,"/audits/"+a+"/progress")
            return call("GET","/audits/"+a,member)

        first=audit(project_id)
        self.assertEqual(len(first["points"]),len(draft["base_points"])+1)
        self.assertEqual(len({p["id"] for p in first["points"]}),len(first["points"]))
        self.assertIn(draft_id,[v["id"] for v in first["rule_versions"]])
        self.assertNotIn(draft_id,[v["id"] for v in audit(other)["rule_versions"]])
        call("DELETE","/records/"+draft_id,member,expected=409)
        # An amendment matches the confirmed project points as well as the baseline.
        appendix=wait(member,"/records/"+upload(member,"补充协议.txt","巡检结果另附清单。".encode())["operation_id"])["material_ids"][0]
        call("PUT","/materials/"+appendix,member,{"purpose":"supplement"})
        addon=call("POST","/contract-rules",member,dict(options,material_id=appendix))["id"]
        supplement=wait(reviewer,"/contract-rules/"+addon)
        self.assertEqual(len(supplement["base_points"]),len(first["points"]))
        decisions=[dict(id=r["id"],action="accept" if r["verified"] and r["relation"]=="new" else "ignore") for r in supplement["rows"]]
        call("POST","/contract-rules/"+addon+"/confirm",reviewer,dict(decisions=decisions))
        payload=dict(project_id=project_id,auto_submit=False,model_id=model,material_ids=[delivery],contract_material_ids=[appendix])
        call("POST","/audits",member,payload,uuid.uuid4().hex,409)
        payload["contract_material_ids"].append(file["material_id"])
        audit_id=call("POST","/audits",member,payload,uuid.uuid4().hex,202)["audit_id"]
        wait(member,"/audits/"+audit_id+"/progress")
        with_appendix=call("GET","/audits/"+audit_id,member)
        self.assertEqual(len(with_appendix["points"]),len(first["points"])+1)
        self.assertEqual(call("GET","/audits/"+first["id"],member)["points"],first["points"])
