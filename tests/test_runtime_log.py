"""Isolated loopback service only. The log directory is the disposable server's."""
import json
import os
import re
import shutil
import threading
import time
import unittest
import urllib.request
import uuid
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from test_workflow import call, login, make_user, upload, wait


class Gateway(BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def resume_stream(self, model, text):
        quote = json.loads(text)["document"][0]["text"][:3]
        key = (model, quote)
        with self.server.calls_lock:
            attempt = self.server.calls.get(key, 0) + 1
            self.server.calls[key] = attempt
        item = dict(segment=1, title=quote, standard=quote, quote=quote, difference=str(attempt),
                    target=0, relation="new")
        self.send_response(200)
        self.send_header("Content-Type", "text/event-stream")
        self.end_headers()
        for choice in ({"delta": {"reasoning_content": "private-upstream-response"}},
                       {"delta": {"content": json.dumps({"items": [item]})}},
                       {"delta": {}, "finish_reason": "stop"}):
            self.wfile.write(b"data: " + json.dumps({"choices": [choice]}).encode() + b"\n\n")
        # Both attempts on the first run have a complete answer, but no [DONE].
        if quote != "第二组" or attempt > 2:
            self.wfile.write(b"data: [DONE]\n\n")

    def do_POST(self):
        request = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
        text = request["messages"][-1]["content"]
        mode = request["model"].split("-")[0]
        try:
            if mode in ("interrupted", "context400", "resume"):
                if not request.get("stream") or request.get("stream_options") != {"include_usage": True}:
                    self.send_error(400)
                    return
                if mode == "context400":
                    self.send_response(400)
                    self.send_header("Content-Type", "application/json")
                    self.end_headers()
                    error = {"code": "context_length_exceeded",
                             "message": "Invalid token count: maximum context length exceeded",
                             "debug": "private-upstream-response"}
                    self.wfile.write(json.dumps({"error": error}).encode())
                    return
                if mode == "resume":
                    self.resume_stream(request["model"], text)
                    return
                self.send_response(200)
                self.send_header("Content-Type", "text/event-stream")
                self.end_headers()
                for part in ({"reasoning_content": "private-upstream-response"}, {"content": '{"items":[]}'}):
                    data = json.dumps({"choices": [{"delta": part}]}).encode()
                    self.wfile.write(b"data: " + data + b"\n\n")
                # Even a syntactically complete object is unsafe without [DONE].
                return
            if mode == "wait":
                time.sleep(1.5)
            if mode == "parallel":
                if "第一组" not in text:
                    time.sleep(1.5)
                else:
                    # Let the peer enter its request before returning an error.
                    time.sleep(0.15)
                    self.send_response(429)
                    self.end_headers()
                    self.wfile.write(b"private-upstream-response")
                    return
            self.send_response(200)
            self.end_headers()
            if mode == "body":
                self.wfile.write(b'{"choices":')
                self.wfile.flush()
                time.sleep(1.5)
                return
            content = "private-upstream-response" if mode == "invalid" else '{"items":[]}'
            self.wfile.write(json.dumps({"choices": [{"message": {"content": content}}]}).encode())
        except (BrokenPipeError, ConnectionResetError):
            pass


class RuntimeDiagnostics(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        if not (os.getenv("AUDIT_TEST_LOG_DIR") and os.getenv("AUDIT_TEST_ADMIN_PASSWORD") and
                re.fullmatch(r"http://127\.0\.0\.1:\d+", os.getenv("AUDIT_TEST_URL", ""))):
            raise unittest.SkipTest("requires a disposable loopback service and AUDIT_TEST_LOG_DIR")
        cls.logs = Path(os.environ["AUDIT_TEST_LOG_DIR"])
        admin = login(os.getenv("AUDIT_TEST_ADMIN_USER", "admin"), os.environ["AUDIT_TEST_ADMIN_PASSWORD"])
        _, cls.member, _ = make_user(admin)
        _, cls.other, _ = make_user(admin)
        cls.marker = "private-" + uuid.uuid4().hex
        cls.project = call("POST", "/document-center/projects", admin, {"name": cls.marker})["id"]
        manager, cls.manager, _ = make_user(admin, role="manager")
        call("PUT", "/approval-projects/" + cls.project + "/assignment", admin, {"manager_id": manager["id"]})
        raw = "\n".join(["第一组" + cls.marker + "甲" * 7000] + ["第" + i + "组" + "乙" * 7000 for i in "二三四五六"])
        cls.parse_id = upload(cls.member, cls.marker + ".txt", raw.encode())["operation_id"]
        cls.material = wait(cls.member, "/records/" + cls.parse_id)["files"][0]["material_id"]
        call("PUT", "/materials/" + cls.material, cls.member, {"purpose": "contract"})

        cls.gateway = ThreadingHTTPServer(("127.0.0.1", 0), Gateway)
        cls.gateway.calls = {}
        cls.gateway.calls_lock = threading.Lock()
        cls.thread = threading.Thread(target=cls.gateway.serve_forever, daemon=True)
        cls.thread.start()

    @classmethod
    def tearDownClass(cls):
        cls.gateway.shutdown()
        cls.thread.join()
        cls.gateway.server_close()

    def contract_payload(self, mode):
        url = "http://127.0.0.1:%d/" % self.gateway.server_port + self.marker + "/v1/chat/completions"
        model = call("POST", "/models", self.member, dict(
            url=url, model_id=mode + "-" + self.marker + "-" + uuid.uuid4().hex, max_retries=1, api_key=self.marker,
            text_protocol="stream" if mode in ("interrupted", "context400", "resume") else "standard",
            timeout_sec=1, context_window=65536, max_tokens=32768,
            max_concurrency=2 if mode == "parallel" else 1))["id"]
        return dict(project_id=self.project, material_id=self.material, model_id=model)

    def submit(self, mode):
        payload = self.contract_payload(mode)
        action = uuid.uuid4().hex
        req = urllib.request.Request(os.environ["AUDIT_TEST_URL"] + "/api/contract-rules",
            data=json.dumps(payload).encode(), headers={"Authorization": "Bearer " + self.member,
            "Content-Type": "application/json", "X-Request-ID": self.marker, "X-Audit-Action-ID": action})
        with urllib.request.urlopen(req, timeout=5) as resp:
            request_id = resp.headers["X-Request-ID"]
            self.assertRegex(request_id or "", r"^[0-9a-f]{32}$")
            op = json.load(resp)["data"]["id"]
        detail = wait(self.member, "/contract-rules/" + op)
        self.assertEqual(detail["total"], 6)
        self.assertEqual(detail["status"], "failed")
        self.assertFalse(detail["can_confirm"])
        issues = detail["model_issues"]
        self.assertEqual(detail["model_issues_omitted"], 0)
        self.assertNotIn(self.marker, json.dumps(issues))
        self.assertNotIn("private-upstream-response", json.dumps(issues))
        self.assertNotIn("request_id", detail)
        self.assertEqual(call("GET", "/contract-rules/" + op, self.manager)["model_issues"], issues)
        call("GET", "/contract-rules/" + op, self.other, expected=404)
        tasks = call("GET", "/ai-tasks?recent=1", self.member)["items"]
        self.assertTrue(any(task["id"] == op for task in tasks))
        self.assertNotIn("model_issues", json.dumps(tasks))
        logs = self.events()
        events = [v for v in logs if v.get("request_id") == request_id]
        clicks = [v for v in logs if v.get("client_action_id") == action]
        self.assertEqual([v["event"] for v in clicks], ["http.start", "http.request"])
        self.assertTrue(all(v["action"] == "生成合同规则" and v["request_id"] == request_id for v in clicks))
        self.assertNotEqual(request_id, action)
        self.assertEqual(clicks[-1]["operation_id"], op)
        self.assertRegex(clicks[-1]["actor_id"], r"^[0-9a-f]{32}$")
        for event in ("http.start", "http.request", "task.start", "contract.plan", "model.queue",
                      "model.start", "model.attempt", "contract.first_failure", "task.finish"):
            self.assertIn(event, {v["event"] for v in events})
        self.assertTrue(all(v.get("operation_id") == op for v in events if v["event"] != "http.start"))
        self.assertEqual(next(v for v in events if v["event"] == "task.finish")["status"], "failed")
        attempts = [v for v in events if v["event"] == "model.attempt"]
        self.assertEqual(len(attempts), len(issues))
        self.assertEqual(len(attempts), sum(v["event"] == "model.start" for v in events))
        self.assertEqual({v["event"] for v in logs if v.get("operation_id") == self.parse_id}
                         & {"parser.start", "parser.finish"}, {"parser.start", "parser.finish"})
        return detail, attempts

    def events(self):
        events = []
        for f in self.logs.glob("audit-runtime-*.log"):
            data = f.read_text()
            for token in (self.marker, self.member, "private-upstream-response", "Authorization",
                          "Invalid token count: maximum context length exceeded"):
                self.assertFalse(token in data, "sensitive value logged")
            events.extend(json.loads(row) for row in data.splitlines())
        return events

    @unittest.skipUnless(shutil.which("libreoffice") or shutil.which("soffice") or
                         os.getenv("AUDIT_LIBREOFFICE"), "requires a disposable service with LibreOffice")
    def test_legacy_office_conversion_upload_reparse_and_diagnostics(self):
        # These Office exports do not contain binary DOC/BIFF streams. Exercise
        # the real fallback, storage and evidence paths without a model call.
        for ext, data in (("doc", r"{\rtf1\ansi " + self.marker + r"\par}"),
                          ("xls", "<html><table><tr><td>" + self.marker + "</td><td>42</td></tr></table></html>")):
            with self.subTest(ext=ext):
                original = data.encode()
                op = upload(self.member, self.marker + "." + ext, original)["operation_id"]
                material = None
                versions = set()
                for attempt in range(2):
                    record = wait(self.member, "/records/" + op)
                    self.assertEqual(record["status"], "completed")
                    row, = record["files"]
                    self.assertGreater(row["char_count"], 0)
                    self.assertIn("LibreOffice", "".join(row["warnings"]))
                    base = "/materials/" + row["material_id"]
                    if material:
                        self.assertEqual(base, material)
                    material = base
                    self.assertEqual(call("GET", base + "/download", self.member, raw=True), original)
                    evidence = call("GET", base + "/text", self.member)
                    versions.add(evidence["parse_version_id"])
                    self.assertEqual(sum(self.marker in s["text"] for s in evidence["items"]), 1)
                    events = [e for e in self.events() if e.get("operation_id") == op]
                    fallback, = [e for e in events if e["event"] == "parser.office_fallback"]
                    self.assertEqual((fallback["format"], fallback["reason"], fallback["outcome"]),
                                     (ext, "reader_failed", "recovered"))
                    self.assertEqual([e["event"] for e in events if e.get("parse_id") == fallback["parse_id"]],
                                     ["parser.start", "parser.office_fallback", "parser.finish"])
                    if attempt == 0:
                        op = call("POST", base + "/reparse", self.member, {}, expected=202)["operation_id"]
                self.assertEqual(len(versions), 2)

    def test_stream_contract_400_uses_explicit_code_and_stops(self):
        detail, attempts = self.submit("context400")
        self.assertEqual(detail["done"], 0)
        self.assertNotIn("rows", detail)
        self.assertNotIn("private-upstream-response", json.dumps(detail))
        self.assertNotIn("Invalid token count", json.dumps(detail))
        attempt, = attempts
        issue, = detail["model_issues"]
        self.assertEqual(attempt["task_type"], "contract_rules")
        self.assertEqual(attempt["http_error_source"], "code")
        for entry in (attempt, issue):
            self.assertTrue(entry["stream"])
            self.assertEqual((entry["stage"], entry["group"], entry["groups"]), ("contract_rules", 1, 6))
            self.assertEqual((entry["phase"], entry["status"], entry["next"]), ("http", 400, "stop"))
            self.assertEqual(entry["http_error_category"], "context_length")
            self.assertIn("上下文", entry["message"])

    def test_stream_contract_resume_reuses_only_saved_groups(self):
        payload = self.contract_payload("resume")

        def run():
            op = call("POST", "/contract-rules", self.member, payload)["id"]
            detail = wait(self.member, "/contract-rules/" + op)
            events = [e for e in self.events() if e.get("operation_id") == op]
            return detail, events

        def saved(events):
            return [(e["group"], e["groups"], e["items"], e["verified_items"], e["completed_groups"])
                    for e in events if e["event"] == "contract.group_saved"]

        failed, events = run()
        self.assertEqual((failed["status"], failed["done"], failed["total"]), ("failed", 1, 6))
        self.assertNotIn("rows", failed)
        self.assertEqual([e["cached_groups"] for e in events if e["event"] == "contract.plan"], [0])
        self.assertEqual(saved(events), [(1, 6, 1, 1, 1)])
        self.assertFalse(any(e["event"] == "contract.group_reused" for e in events))
        attempts = [e for e in events if e["event"] == "model.attempt"]
        self.assertEqual([(e["group"], e["attempt"], e["reason"], e["next"]) for e in attempts],
                         [(1, 1, "ok", "complete"), (2, 1, "stream_incomplete", "retry"),
                          (2, 2, "stream_incomplete", "exhausted")])
        self.assertEqual(attempts[1]["call_id"], attempts[2]["call_id"])
        self.assertEqual([e["group"] for e in failed["model_issues"]], [2, 2])
        for attempt in attempts[1:]:
            self.assertEqual((attempt["status"], attempt["phase"], attempt["stream_done"]), (200, "read_body", False))
            self.assertGreater(attempt["answer_chars"], 0)
        progress = [e for e in events if e["event"] == "model.progress"]
        self.assertIn("stream_done", [e["milestone"] for e in progress if e["group"] == 1])
        interrupted = [e["milestone"] for e in progress if e["group"] == 2]
        self.assertIn("first_answer", interrupted)
        self.assertNotIn("stream_done", interrupted)

        resumed, events = run()
        self.assertNotEqual(resumed["id"], failed["id"])
        self.assertEqual((resumed["status"], resumed["done"], resumed["total"]), ("completed", 6, 6))
        self.assertEqual([r["quote"] for r in resumed["rows"]], ["第" + i + "组" for i in "一二三四五六"])
        self.assertEqual([r["difference"] for r in resumed["rows"]], ["1", "3", "1", "1", "1", "1"])
        self.assertTrue(all(r["verified"] for r in resumed["rows"]))
        plan, = [e for e in events if e["event"] == "contract.plan"]
        self.assertEqual((plan["resume_operation_id"], plan["cached_groups"]), (failed["id"], 1))
        self.assertEqual([e["group"] for e in events if e["event"] == "contract.group_reused"], [1])
        self.assertEqual(saved(events), [(i, 6, 1, 1, i) for i in range(2, 7)])
        attempts = [e for e in events if e["event"] == "model.attempt"]
        self.assertEqual([(e["group"], e["reason"], e["stream_done"]) for e in attempts],
                         [(i, "ok", True) for i in range(2, 7)])

    def test_cut_stream_is_traced_and_does_not_publish_partial_content(self):
        detail, attempts = self.submit("interrupted")
        self.assertEqual(detail["done"], 0)
        self.assertNotIn("rows", detail)
        self.assertEqual([v["next"] for v in attempts], ["retry", "exhausted"])
        self.assertEqual([i["reason"] for i in detail["model_issues"]], ["stream_incomplete"] * 2)
        self.assertEqual(attempts[0]["call_id"], attempts[1]["call_id"])
        for v in attempts:
            self.assertTrue(v["stream"])
            self.assertFalse(v["stream_done"])
            self.assertEqual(v["stream_events"], 2)
            self.assertEqual(v["phase"], "read_body")
            self.assertLessEqual(v["first_event_ms"], v["first_reasoning_ms"])
            self.assertLessEqual(v["first_reasoning_ms"], v["first_answer_ms"])
            self.assertGreaterEqual(v["max_event_gap_ms"], 0)

    def test_wait_first_byte_and_retry(self):
        detail, attempts = self.submit("wait")
        self.assertIn("第 1/6 组条款", detail["error_message"])
        self.assertIn("等待网关首字节超时", detail["error_message"])
        self.assertEqual(detail["model_retries"], 1)
        self.assertEqual([a["attempt"] for a in attempts], [1, 2])
        self.assertEqual(len({a["call_id"] for a in attempts}), 1)
        self.assertEqual([a["next"] for a in attempts], ["retry", "exhausted"])
        self.assertEqual(attempts[0]["delay_ms"], 250)
        for a in attempts:
            self.assertEqual((a["phase"], a["reason"]), ("wait_response", "timeout"))
            self.assertGreaterEqual(a["duration_ms"], 900)
            self.assertNotIn("status", a)
            self.assertNotIn("first_byte_ms", a)

    def test_headers_then_read_timeout_does_not_replay_contract(self):
        detail, attempts = self.submit("body")
        self.assertEqual(len(attempts), 1)
        issue, = detail["model_issues"]
        self.assertEqual((issue["status"], issue["phase"], issue["reason"], issue["next"]),
                         (200, "read_body", "timeout", "stop"))
        self.assertIn("first_byte_ms", issue)
        self.assertGreater(attempts[0]["response_bytes"], 0)

    def test_parallel_cancellation_has_its_own_reason(self):
        detail, attempts = self.submit("parallel")
        self.assertIn("第 1/6 组条款", detail["error_message"])
        self.assertIn("429", detail["error_message"])
        self.assertEqual([a["next"] for a in attempts if a["group"] == 1], ["retry", "exhausted"])
        other, = [a for a in detail["model_issues"] if a["group"] == 2]
        self.assertEqual(other["reason"], "other_group_failed")
        self.assertEqual(len(attempts), 3)

    def test_invalid_json_is_not_a_gateway_timeout(self):
        detail, attempts = self.submit("invalid")
        self.assertEqual(len(attempts), 1)
        issue, = detail["model_issues"]
        self.assertEqual((issue["status"], issue["phase"], issue["reason"]), (200, "validate", "result_json"))
