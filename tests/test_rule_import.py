"""Excel rules round-trip and the two-step draft-only HTTP import."""
import concurrent.futures
import hashlib
import io
import os
from pathlib import Path
import sys
import unittest
import uuid

from openpyxl import Workbook, load_workbook
from test_document_center import ROOT
from test_workflow import call, login, make_user, upload, wait

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "parser-py"))
from rules_excel import read_rows, template, WorkbookError


def workbook(rows, headers=("要点编号", "要点标题", "判定标准")):
    book = Workbook()
    book.active.append(headers)
    for row in rows:
        book.active.append(row)
    buf = io.BytesIO()
    book.save(buf)
    return buf.getvalue()


def upload_rules(token, data, target, key=None, expected=200):
    boundary = uuid.uuid4().hex
    fields = dict(target)
    if key is not None:
        fields["preview_key"] = key
    body = bytearray()
    for name, value in fields.items():
        body.extend(f'--{boundary}\r\nContent-Disposition: form-data; name="{name}"\r\n\r\n{value}\r\n'.encode())
    body.extend(f'--{boundary}\r\nContent-Disposition: form-data; name="file"; filename="rules.xlsx"\r\n\r\n'.encode())
    body.extend(data)
    body.extend(f'\r\n--{boundary}--\r\n'.encode())
    return call("POST", "/rules/import?mode=" + ("commit" if key is not None else "preview"),
                token, bytes(body), expected=expected,
                headers={"Content-Type": "multipart/form-data; boundary=" + boundary})


class RuleWorkbook(unittest.TestCase):
    def test_template_and_existing_workbook(self):
        raw = template()
        with self.assertRaises(WorkbookError):
            read_rows(raw)
        book = load_workbook(io.BytesIO(raw))
        self.assertEqual(book.sheetnames, ["审核规则", "示例与说明"])
        book.active.append(["001", "交付时间", "核对送达日期", "报告", "强制", "重大", "是", "交付条款", "查看回执", "说明延期"])
        buf = io.BytesIO()
        book.save(buf)
        rows = read_rows(buf.getvalue())
        self.assertEqual(len(rows), 1)
        self.assertEqual((rows[0]["code"], rows[0]["rule_type"], rows[0]["severity"]), ("001", "mandatory", "major"))
        self.assertTrue(rows[0]["requires_contract_basis"])
        lines = read_rows(workbook([[11, "每期核对", "记录"]], ("编号", "审核标准", "审核点")))
        self.assertEqual((lines[0]["code"], lines[0]["title"], lines[0]["severity"], lines[0]["rule_type"]),
                         ("11", "记录", "normal", "custom"))

    def test_reject_unsafe_or_incomplete_workbooks(self):
        for data in [workbook([["A"]], ["编号"]), workbook([["A"]], ["编号", "规则编号", "判定标准", "要点标题"]),
                     workbook([["A"]], ["编号", "要点标题", "判定标准", "builtin"]),
                     workbook([["A"]] * 1001), b"x" * (2 * 1024 * 1024 + 1)]:
            with self.assertRaises(WorkbookError):
                read_rows(data)
        invalid = read_rows(workbook([["A", "标题", "=1+1"], ["B", "标题", "超" * 256], [],
                                      ["C", "标题", "标准", "无标题列"]]))
        self.assertEqual([r["row"] for r in invalid], [2, 3, 5])
        self.assertTrue(all(r.get("error") for r in invalid))
        self.assertNotIn("=1+1", str(invalid))

    def test_hidden_columns_and_ambiguous_sheets_are_not_silently_imported(self):
        raw = workbook([["A", "巡检", "核对报告"]])
        for case in ("hidden", "ambiguous"):
            with self.subTest(case=case):
                book = load_workbook(io.BytesIO(raw))
                if case == "hidden":
                    book.active.column_dimensions["C"].hidden = True
                else:
                    book.create_sheet("第二份规则")
                buf = io.BytesIO()
                book.save(buf)
                with self.assertRaises(WorkbookError):
                    read_rows(buf.getvalue())


@unittest.skipUnless(os.getenv("AUDIT_TEST_ADMIN_PASSWORD") and os.getenv("AUDIT_TEST_URL"),
                     "requires isolated local instance")
class ImportAPI(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.admin = login(os.getenv("AUDIT_TEST_ADMIN_USER", "admin"), os.environ["AUDIT_TEST_ADMIN_PASSWORD"])

    def setUp(self):
        _, self.user, _ = make_user(self.admin)
        tag = call("POST", "/tags", self.user, {"name": "测试组件" + uuid.uuid4().hex[:6]})
        self.target = {"tag_id": tag["id"], "version_name": "导入版"}
        self.data = workbook([["CASE-01", "计划", "核对计划"]])

    def test_preview_does_not_write_and_conflicts_are_atomic(self):
        user = self.user
        raw = call("GET", "/rules/import/template", user, raw=True)
        book = load_workbook(io.BytesIO(raw))
        self.assertEqual(book.active.title, "审核规则")
        broken = workbook([["DUP", "检查", "标准"], ["dup", "检查", "标准"],
                           ["A", "检查", None], ["B", "检查", "说明", "未知"], ["OK", "标题", "核对数量"]],
                          ["要点编号", "要点标题", "判定标准", "规则类型"])
        plan = upload_rules(user, broken, self.target)
        self.assertEqual((plan["errors"], plan["created"]), (4, 1))
        self.assertNotIn("preview_key", plan)
        upload_rules(user, broken, self.target, "bad-key", expected=409)
        plan = upload_rules(user, self.data, self.target)
        key = plan["preview_key"]
        upload_rules(user, workbook([["B", "其他", "已改动"]]), self.target, key, expected=409)
        upload_rules(user, self.data, dict(self.target, version_name="另一草稿"), key, expected=409)
        _, peer, _ = make_user(self.admin)
        upload_rules(peer, self.data, self.target, key, expected=404)
        self.assertEqual(call("GET", "/rule-versions?tag_id=" + self.target["tag_id"], user)["items"], [])
        with concurrent.futures.ThreadPoolExecutor(2) as pool:
            results = list(pool.map(lambda _: upload_rules(user, self.data, self.target, key, expected=(200, 409)), range(2)))
        self.assertEqual(sum("version_id" in result for result in results), 1)
        versions = call("GET", "/rule-versions?tag_id=" + self.target["tag_id"], user)["items"]
        self.assertEqual(len(versions), 1)
        self.assertEqual(versions[0]["status"], "draft")
        self.assertEqual(len(call("GET", "/rule-versions/" + versions[0]["id"] + "/points", user)["items"]), 1)

    def test_append_rechecks_revision_and_never_publishes(self):
        user = self.user
        key = upload_rules(user, self.data, self.target)["preview_key"]
        version = upload_rules(user, self.data, self.target, key)["version_id"]
        path = "/rule-versions/" + version
        target = dict(tag_id=self.target["tag_id"], version_id=version)
        self.assertEqual(upload_rules(user, self.data, target)["errors"], 1)
        data = workbook([["CASE-02", "签到", "核对培训记录", "培训", "自定义", "重大", "是", "培训条款", "检查签认", "补齐签认"]],
                        ["编号", "标题", "判定标准", "分类", "规则类型", "严重程度", "要求关联合同依据", "合同依据", "取证说明", "整改建议"])
        key = upload_rules(user, data, target)["preview_key"]
        point = call("GET", path + "/points", user)["items"][0]
        call("PUT", "/points/" + point["id"], user, {"title": "已调整"})
        upload_rules(user, data, target, key, expected=409)
        key = upload_rules(user, data, target)["preview_key"]
        upload_rules(user, data, target, key)
        upload_rules(user, data, target, key, expected=409)
        points = call("GET", path + "/points", user)["items"]
        self.assertEqual([p["title"] for p in points], ["已调整", "签到"])
        self.assertEqual((points[1]["evidence_guidance"], points[1]["requires_contract_basis"], points[1]["severity"]),
                         ("检查签认", True, "major"))
        extra = workbook([["CASE-03", "修复", "核对变更单"]])
        key = upload_rules(user, extra, target)["preview_key"]
        call("POST", path + "/publish", user, {})
        upload_rules(user, extra, target, key, expected=409)
        upload_rules(user, extra, target, expected=409)
        self.assertEqual(len(call("GET", path + "/points", user)["items"]), 2)

    def test_imported_version_becomes_a_contract_baseline_only_after_publish(self):
        gateway = os.getenv("AUDIT_TEST_GATEWAY")
        if not gateway:
            self.skipTest("requires local gateway fixture")
        user = self.user
        key = upload_rules(user, self.data, self.target)["preview_key"]
        version = upload_rules(user, self.data, self.target, key)["version_id"]
        manager, reviewer, _ = make_user(self.admin, role="manager")
        project = call("POST", ROOT + "/projects", self.admin, {"name": "导入比对 " + uuid.uuid4().hex[:8]})["id"]
        call("PUT", "/approval-projects/" + project + "/assignment", self.admin, {"manager_id": manager["id"]})
        model = call("POST", "/models", user, {"base_url": gateway, "model_id": "contract-fixture"})["id"]
        operation = upload(user, "synthetic.txt", "每季度提供巡检计划。".encode())
        material = wait(user, "/records/" + operation["operation_id"])["files"][0]["material_id"]
        call("PUT", "/materials/" + material, user, {"purpose": "contract"})
        options = dict(project_id=project, material_id=material, model_id=model,
                       version_ids=[version], extraction_prompt={"template_id": "delivery"})
        call("POST", "/contract-rules", user, options, expected=409)
        call("POST", "/rule-versions/" + version + "/publish", user, {})
        job = call("POST", "/contract-rules", user, options)
        draft = wait(reviewer, "/contract-rules/" + job["id"])
        self.assertTrue(draft["can_confirm"])
        imported = [p for p in draft["base_points"] if p["version_id"] == version]
        self.assertEqual([(p["code"], p["standard"]) for p in imported], [("CASE-01", "核对计划")])
        self.assertEqual(draft["extraction_prompt"]["template_id"], "delivery")
        sent = hashlib.sha256(draft["extraction_prompt"]["system_prompt"].encode()).hexdigest()
        self.assertEqual(draft["rows"][0]["difference"], sent)
