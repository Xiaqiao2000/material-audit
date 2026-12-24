"""Regression checks on an isolated local-mode server and synthetic users."""
import os
import secrets
import unittest

from test_workflow import call, login, make_user, password_call, upload, wait


@unittest.skipUnless(os.getenv("AUDIT_TEST_ADMIN_PASSWORD") and os.getenv("AUDIT_TEST_URL"),
                     "requires an isolated local-mode instance")
class Integrity(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.admin = login(os.getenv("AUDIT_TEST_ADMIN_USER", "admin"), os.environ["AUDIT_TEST_ADMIN_PASSWORD"])

    def test_local_password_must_match_all_bytes(self):
        name = "qa_" + secrets.token_hex(7)
        password = secrets.token_hex(36)
        password_call("POST", "/admin/users", dict(username=name, display_name=name, password=password), self.admin)
        self.assertTrue(login(name, password))
        password_call("POST", "/auth/login", dict(username=name, password=password+"x"), expected=401)

    def test_account_and_directory_id_aliases(self):
        user, token, _ = make_user(self.admin, "admin")
        for body in ({"role": "user"}, {"status": "disabled"}):
            call("PUT", "/admin/users/"+user["id"].upper(), token, body, expected=(404, 409))
        self.assertEqual(call("GET", "/auth/me", token)["role"], "admin")
        a = call("POST", "/folders", token, {"name": "上层"})["id"]
        b = call("POST", "/folders", token, {"name": "下层", "parent_id": a})["id"]
        for folder in (a.upper(), b.upper(), b):
            call("PUT", "/folders/"+a, token, {"parent_id": folder}, expected=(404, 409))
        call("PUT", "/folders/"+b, token, {"parent_id": False}, expected=422)
        call("POST", "/folders", token, {"name": "../非法"}, expected=422)
        self.assertEqual(call("GET", "/folders/"+b, token)["parent_id"], a)

    def test_material_collision_is_atomic(self):
        _, token, _ = make_user(self.admin)
        ids = []
        for name in ("a.txt", "b.txt"):
            job = upload(token, name, name.encode())
            ids.append(wait(token, "/records/"+job["operation_id"])["material_ids"][0])
        url = "/materials/"+ids[1]
        call("PUT", url, token, {"name": "a.txt", "notes": "不应写入"}, expected=409)
        call("PUT", url, token, {"folder_id": False}, expected=422)
        call("PUT", url, token, {"name": "b.zip"}, expected=422)
        row = call("GET", url, token)
        self.assertEqual(row["name"], "b.txt")
        self.assertFalse(row.get("notes"))
        self.assertEqual(call("GET",url+"/download",token,raw=True), b"b.txt")
        folder = call("POST", "/folders", token, {"name": "二"})["id"]
        call("PUT",url,token,{"folder_id":folder,"name":"a.txt"})
        call("PUT",url,token,{"folder_id":""},expected=409)
        self.assertEqual(call("GET",url,token)["folder_id"],folder)

    def test_model_invalid_input_never_corrupts_saved_config(self):
        _, token, _ = make_user(self.admin)
        config = {"url": "http://127.0.0.1:18563/v1/chat/completions", "api_key": secrets.token_hex(8)}
        model = call("POST", "/models", token, config)
        for invalid in ({"temperature": "0.9"}, {"temperature": 3}, {"capabilities": None},
                        {"capabilities":{"supports_text":"false"}}, {"enabled":"false"},
                        {"api_key":"a\nb"}, {"url":"http://localhost:99999/v1","api_key":"x"},
                        {"max_tokens": 4096, "context_window": 2048}):
            call("PUT", "/models/"+model["id"], token, invalid, expected=422)
        stored = call("GET", "/models/"+model["id"], token)
        self.assertTrue(stored["enabled"] and stored["capabilities"]["supports_text"])
        self.assertEqual(stored["url"],config["url"])
        self.assertNotIn("secret",stored)


if __name__ == "__main__":
    unittest.main()
