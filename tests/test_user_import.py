"""Offline workbook checks and account bootstrapping on an isolated local server."""
import concurrent.futures
import io
import os
import secrets
import sys
import unittest
import uuid
from pathlib import Path

from openpyxl import Workbook, load_workbook
from test_workflow import call, login, make_user, password_call

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "parser-py"))
from people_excel import read_rows, template, WorkbookError


def workbook(rows, headers=("账号", "角色", "姓名", "部门"), hidden=False):
    book = Workbook()
    sheet = book.active
    sheet.title = "人员导入"
    sheet.append(headers)
    for row in rows:
        sheet.append(row)
    if hidden:
        sheet.row_dimensions[2].hidden = True
    buf = io.BytesIO()
    book.save(buf)
    return buf.getvalue()


class WorkbookChecks(unittest.TestCase):
    def test_independent_examples(self):
        for mode in ("ad", "local"):
            raw = template(mode)
            book = load_workbook(io.BytesIO(raw))
            self.assertEqual(book.sheetnames, ["人员导入", "示例与说明"])
            with self.assertRaises(WorkbookError):
                read_rows(raw)
            book.active.append(["001", "成员", "普通成员", ""])
            buf = io.BytesIO()
            book.save(buf)
            rows = read_rows(buf.getvalue())
            self.assertEqual(len(rows), 1)
            self.assertEqual(rows[0]["username"], "001")

    def test_bad_headers_empty_hidden_and_excess_rows(self):
        for data in [workbook([], ("账号", "密码")), workbook([], ("账号", "角色", "角色")),
                     workbook([["test", "user"]], hidden=True),
                     workbook([["u", "user"]] * 1001), b"x" * (2 * 1024 * 1024 + 1)]:
            with self.assertRaises(WorkbookError):
                read_rows(data)

    def test_formula_and_non_text(self):
        rows = read_rows(workbook([["=1+2", "manager"], [12, "user"], [], ["first", "admin", None, None, "extra"]]))
        self.assertEqual([r["row"] for r in rows], [2, 3, 5])
        self.assertTrue(all(r["error"] for r in rows))
        self.assertNotIn("=1+2", str(rows))


def submit(actor, data, key=None, expected=200):
    boundary = uuid.uuid4().hex
    body = ('--%s\r\nContent-Disposition: form-data; name="file"; filename="users.xlsx"\r\n\r\n' % boundary).encode() + data
    if key:
        body += ('\r\n--%s\r\nContent-Disposition: form-data; name="preview_key"\r\n\r\n%s' % (boundary, key)).encode()
    body += ("\r\n--%s--\r\n" % boundary).encode()
    return call("POST", "/admin/users/import?mode=" + ("commit" if key else "preview"), actor, body,
                headers={"Content-Type": "multipart/form-data; boundary=" + boundary}, expected=expected)


@unittest.skipUnless(os.getenv("AUDIT_TEST_ADMIN_PASSWORD") and os.getenv("AUDIT_TEST_URL"),
                     "requires isolated local instance")
class LocalUserImport(unittest.TestCase):
    def test_overlapping_imports_are_atomic_and_bound_to_preview_actor(self):
        admin = login(os.getenv("AUDIT_TEST_ADMIN_USER", "admin"), os.environ["AUDIT_TEST_ADMIN_PASSWORD"])
        _, other, _ = make_user(admin, role="admin")
        prefix = "batch_" + uuid.uuid4().hex[:10]
        plans = []
        for actor, suffix in ((admin, "_a"), (other, "_b")):
            data = workbook([[prefix + suffix, "普通成员", "独立行"], [prefix, "项目经理", "共同行"]])
            plan = submit(actor, data)
            self.assertEqual(plan["created"], 2)
            plans.append((actor, data, plan["preview_key"]))
        submit(other, plans[0][1], plans[0][2], expected=409)
        query = "/admin/users?q=" + prefix
        self.assertEqual(call("GET", query, admin)["total"], 0)

        def commit(plan):
            return submit(*plan, expected=(200, 409))

        with concurrent.futures.ThreadPoolExecutor(2) as pool:
            results = list(pool.map(commit, plans))
        winners = [i for i, result in enumerate(results) if result.get("created") == 2]
        self.assertEqual(len(winners), 1)
        expected = {prefix, prefix + ("_a", "_b")[winners[0]]}
        self.assertEqual({u["username"] for u in call("GET", query, admin)["items"]}, expected)
        for i, actor in enumerate((admin, other)):
            changes = call("GET", "/records?type=change&q=" + prefix, actor)
            self.assertEqual(changes["total"], 2 if i == winners[0] else 0)

    def test_template_preview_pending_and_assignment(self):
        admin = login(os.getenv("AUDIT_TEST_ADMIN_USER", "admin"), os.environ["AUDIT_TEST_ADMIN_PASSWORD"])
        path = "/admin/users/import/template"
        self.assertTrue(call("GET", path, admin, raw=True).startswith(b"PK"))
        account = "excel_" + uuid.uuid4().hex[:10]
        data = workbook([[account, "项目经理", "测试经理", "测试部门"]])
        invalid = workbook([[account, "普通成员", "测试成员"], ["admin", "系统管理员"]])
        self.assertEqual(submit(admin, invalid)["errors"], 1)
        preview = submit(admin, data)
        self.assertEqual(preview["created"], 1)
        submit(admin, data, "invalid", expected=409)
        submit(admin, data, preview["preview_key"])
        profile = call("GET", "/admin/users?q=" + account, admin)["items"][0]
        self.assertEqual((profile["role"], profile["department"], profile["status"]), ("manager", "测试部门", "pending"))
        uid = profile["id"]
        self.assertNotIn(uid, [u["id"] for u in call("GET", "/approval-admin/managers", admin)["items"]])
        pw = secrets.token_urlsafe(18)
        password_call("POST", "/auth/login", dict(username=account, password=pw), expected=401)
        password_call("POST", f"/admin/users/{uid}/reset-password", {"new_password": pw}, admin)
        token = login(account, pw)
        call("GET", path, token, expected=403)
        submit(token, data, expected=403)
        project = call("POST", "/document-center/projects", token, {"name": "自助登记测试"})
        result = call("PUT", f"/approval-projects/{project['id']}/assignment", token, {"manager_id": uid})
        self.assertEqual(result["manager_id"], uid)
        self.assertTrue(result["formal"])
        self.assertEqual(submit(admin, data)["unchanged"], 1)
        update = workbook([[account, "普通成员", "", ""]])
        submit(admin, update, submit(admin, update)["preview_key"])
        call("GET", "/auth/me", token, expected=401)
        profile = call("GET", "/admin/users?q=" + account, admin)["items"][0]
        self.assertEqual((profile["role"], profile["department"], profile["display_name"]), ("user", "测试部门", "测试经理"))
