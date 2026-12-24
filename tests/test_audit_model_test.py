"""Black-box SSE and non-stream tests use invented examples and a loopback server only."""

import contextlib
import io
import json
import os
import secrets
import sys
import tempfile
import threading
import time
import unittest
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from unittest import mock

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "scripts"))
import audit_model_test as app

ORACLE = {
    "contract": [
        ("FREQ", 2, "次/月", "C02"),
        ("INSPECT", 3, "工作日", "C10"),
        ("TRAIN", 1, "次/半年", "C05"),
        ("MINUTES", 2, "工作日", "C06"),
        ("APPLY", 5, "自然日", "C07"),
        ("SUMMARY", 5, "工作日", "C08"),
    ],
    "form": [
        ("现场", "符合", "W1"),
        ("勾选量", 0, "W2"),
        ("评价签字", "不符", "W2"),
        ("代填", "不符", "W4"),
        ("总表", "待核", "W5"),
        ("远程", "符合", "W6"),
        ("升级", "不适用", "W7"),
    ],
    "score": [
        ("支持", 38, "S1"),
        ("处置", 37.5, "S2"),
        ("培训", 13, "S3"),
        ("合计", 88.5, "S3 S1 S2"),
        ("填报", "不符", "S1 S2 S3 S4"),
        ("公式", 92, "S5"),
        ("缓存", "不符", "S5"),
        ("同分", "不适用", "S6"),
    ],
    "cross": [
        ("封面", "不符", "D1"),
        ("衔接", "不符", "D2 D1"),
        ("电话", "符合", "D3 D4"),
        ("培训", "不符", "D5 D6"),
        ("按期", "待核", "D7"),
        ("整改", "待核", "D8 D9"),
    ],
    "control": [
        ("封面", "符合", "D1"),
        ("衔接", "符合", "D2 D1"),
        ("电话", "不符", "D3 D4"),
        ("培训", "符合", "D5 D6"),
        ("按期", "不符", "D7"),
        ("整改", "符合", "D8 D9"),
    ],
    "batch": [
        ("DATE", "P07"),
        ("COUNT", "M2 M1"),
        ("TRACK", "P09 M5"),
        ("DUP", "P04 P03"),
        ("FILE", "M3 M4"),
    ],
    "clean": [],
}


def reference(case):
    name = case["name"]
    if name in ("contract", "long"):
        return {
            "items": [
                dict(
                    kind=k,
                    value=v,
                    unit=u,
                    ref=ref,
                    quote=case["docs"][ref].strip("。"),
                )
                for k, v, u, ref in ORACLE["contract"]
            ]
        }
    if name in ("batch", "clean"):
        return {"issues": [{"kind": k, "refs": r.split()} for k, r in ORACLE[name]]}
    return {"answers": {k: {"value": v, "refs": r.split()} for k, v, r in ORACLE[name]}}


class ScoringTests(unittest.TestCase):
    def test_all_answers(self):
        for large in (False, True):
            for name, c in app.all_cases(large).items():
                with self.subTest(name=name, large=large):
                    oracle = reference(c)
                    self.assertTrue(app.grade(c, oracle)["all_ok"])
                    self.assertNotIn(app.compact(oracle), c["prompt"])
                    self.assertNotIn("expected", c["prompt"])
                    if name in ("batch", "clean"):
                        self.assertEqual(len(c["docs"]), 19)
                    if name == "long":
                        self.assertGreater(len(c["prompt"]), 35000 if large else 7500)

    def test_wrong_type_numeric_or_keyword_cannot_pass(self):
        for name, k, values in (
            ("form", "勾选量", [False, "0", 1]),
            ("cross", "电话", ["不符", "该项符合，实际不符", False]),
            ("score", "合计", [90, 88, "88.5", True, None, "88.5 分正确"]),
        ):
            c = app.all_cases()[name]
            for val in values:
                response = reference(c)
                response["answers"][k]["value"] = val
                result = app.grade(c, response)
                self.assertFalse(result["all_ok"])
                self.assertEqual(result["correct"], len(c["expected"]) - 1)

    def test_missed_or_one_sided_evidence(self):
        c = app.cross()
        for refs in (["D3"], ["D4", "D3", "D1"], ["D3", "D4", "D4"], ["ghost"], []):
            val = reference(c)
            val["answers"]["电话"]["refs"] = refs
            self.assertEqual(app.grade(c, val)["correct"], 5)
        val = reference(c)
        del val["answers"]["电话"]
        self.assertEqual(app.grade(c, val)["correct"], 5)
        val["answers"]["extra"] = {"value": 1, "refs": ["D3"]}
        self.assertEqual(app.grade(c, val)["extras"], 1)

    def test_rule_extract_wrong_unit_reference_quote_value_and_extra(self):
        c = app.contract()
        for key, bad in [
            ("ref", "C09"),
            ("quote", "巡检"),
            ("unit", "次/半年"),
            ("value", 1),
        ]:
            val = reference(c)
            val["items"][0][key] = bad
            self.assertEqual(app.grade(c, val)["correct"], 5)
        val = reference(c)
        val["items"].append(val["items"][0])
        self.assertFalse(app.grade(c, val)["all_ok"])

    def test_false_alarm_and_wrong_evidence(self):
        c = app.packet()
        errors = reference(c)
        errors["issues"][0]["refs"] = ["P08"]
        result = app.grade(c, errors)
        self.assertEqual((result["correct"], result["extras"]), (4, 1))
        result = app.grade(app.packet(True), reference(c))
        self.assertEqual((result["correct"], result["extras"]), (0, 5))
        self.assertFalse(app.grade(app.cross(), reference(app.cross(True)))["all_ok"])
        self.assertFalse(app.grade(c, {"issues": []})["all_ok"])

    def test_strict_json(self):
        for text in (
            '{"x":1,"x":2}',
            "[1]",
            "",
            '{"x":NaN}',
            'prefix {"issues":[]}',
            "{}{}",
            "```json\n{}\n",
            "```json\n{}\n```\n```json\n{}\n```",
        ):
            with self.assertRaises(app.Problem):
                app.answer_json(text)
        with self.assertRaises(app.Problem):
            app.grade(app.packet(True), {"issues": [], "note": "private"})
        self.assertEqual(
            app.answer_json("\x60\x60\x60json\n{}\n\x60\x60\x60"), ({}, True)
        )

    def test_no_network_dry(self):
        guard = mock.patch.object(app, "transfer", side_effect=AssertionError)
        with guard as attempt, mock.patch.object(app, "getpass") as gp:
            with contextlib.redirect_stdout(io.StringIO()):
                self.assertEqual(app.main(["--dry-run", "--large"]), 0)
            gp.getpass.assert_not_called()
            attempt.assert_not_called()

    def test_show_case_uses_actual_messages(self):
        for mode in ("stream", "app", "legacy"):
            out = io.StringIO()
            with contextlib.redirect_stdout(out), mock.patch.object(
                app, "transfer", side_effect=AssertionError
            ):
                self.assertEqual(app.main(["--show-case", "score", "--mode", mode]), 0)
            profile = app.new_profile(mode, app.options([]))
            messages = app.payload_for(app.scoring(), "local", profile)["messages"]
            for msg in messages:
                self.assertIn(msg["content"], out.getvalue())
            self.assertNotIn(app.compact(reference(app.scoring())), out.getvalue())

    def test_url(self):
        self.assertTrue(app.validate_url("http://localhost:80/v1/chat/completions"))
        for u in (
            "file:///tmp/no",
            "https://x/a?k=b",
            "https://u:p@local/a",
            "http://a/",
            "https://x/a#fragment",
            "https://x:99999/a",
            "http://a\n/a",
            "https://a:xyz/t",
        ):
            self.assertFalse(app.validate_url(u))


class Handler(BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def emit(self, value):
        self.wfile.write(b"data: " + app.compact(value).encode() + b"\r\n\r\n")
        self.wfile.flush()

    def do_POST(self):
        try:
            self.run_test()
        except (BrokenPipeError, ConnectionResetError):
            pass

    def run_test(self):
        fixture = self.server
        payload = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
        linked = (
            self.headers.get("Authorization") == "Bearer " + fixture.testkey
            and self.headers.get("Content-Type") == "application/json"
            and payload["model"] == fixture.testmodel
        )
        fixture.captured.append((payload, linked, self.path))
        mode = fixture.mode
        if type(mode) is int:
            self.send_response(mode)
            self.send_header("Location", "/elsewhere")
            self.end_headers()
            self.wfile.write(fixture.marker.encode())
            return
        if mode == "hang":
            time.sleep(1.5)
        stream = payload.get("stream", False)
        self.send_response(200)
        self.send_header(
            "Content-Type", "text/event-stream" if stream else "application/json"
        )
        self.end_headers()
        user_text = payload["messages"][-1]["content"]
        if (
            user_text not in fixture.cases
            and len(payload["messages"]) == 1
            and user_text.startswith(app.PREFIX + "\n")
        ):
            user_text = user_text[len(app.PREFIX) + 1 :]
        case = fixture.cases[user_text]
        obj = reference(case)
        if mode == "wrong":
            obj["answers"]["电话"]["value"] = "不符"
        if mode == "injection":
            obj["answers"]["电话"] = {"value": fixture.marker, "refs": [fixture.marker]}
        text = app.compact(obj)
        if mode == "invalid":
            text = "invalid" + fixture.marker
        if mode == "duplicate":
            text = '{"answers":{},"answers":{}}'
        if mode == "bad_schema":
            text = '{"unexpected":[]}'
        if mode in ("fenced", "usage_only", "no_usage"):
            text = "```json\n" + text + "\n```"
        if mode == "broken_fence":
            text = "```json\n" + text
        if not stream or mode == "nonstream":
            self.wfile.write(
                app.compact(
                    {
                        "choices": [
                            {"message": {"content": text}, "finish_reason": "stop"}
                        ]
                    }
                ).encode()
            )
            return
        if mode == "bad_chunk":
            self.wfile.write(b"data: {bad}\n\n")
        if mode == "error":
            self.emit({"error": {"message": fixture.marker}})
        self.wfile.write(b": keep-alive\n\n")
        self.emit({"choices": [{"delta": {"role": "assistant", "content": None}}]})
        self.emit({"choices": [{"delta": {"reasoning_content": fixture.marker}}]})
        if mode != "reasoning_only":
            for chunk in (text[:8], text[8:25], text[25:]):
                self.emit(
                    {"choices": [{"delta": {"content": chunk}, "finish_reason": None}]}
                )
        self.emit(
            {
                "choices": [
                    {
                        "delta": {},
                        "finish_reason": "length" if mode == "truncated" else "stop",
                    }
                ]
            }
        )
        usage = {
            "prompt_tokens": 808,
            "completion_tokens": 34,
            "total_tokens": 842,
            "completion_tokens_details": {
                "reasoning_tokens": 7,
                "unknown": fixture.marker,
            },
        }
        if mode == "usage_only":
            self.emit({"usage": usage})
        elif mode != "no_usage":
            self.emit({"choices": [], "usage": usage})
        if mode != "no_done":
            self.wfile.write(b"data: [DONE]\n\n")


class WireTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        srv = ThreadingHTTPServer(("127.0.0.1", 0), Handler)
        srv.daemon_threads = True
        cls.server = srv
        srv.testkey = secrets.token_hex(16)
        srv.marker = "internal-" + secrets.token_hex(15)
        srv.cases = {
            c["prompt"]: c for big in (True, False) for c in app.all_cases(big).values()
        }
        cls.thread = threading.Thread(target=srv.serve_forever, daemon=True)
        cls.thread.start()

    @classmethod
    def tearDownClass(cls):
        cls.server.shutdown()
        cls.thread.join()
        cls.server.server_close()

    def simulate(self, mode, argv, expected=0):
        srv = self.server
        srv.mode = mode
        srv.captured = []
        model = secrets.token_hex(8)
        srv.testmodel = model
        url = "http://127.0.0.1:%d/example/v1/chat/completions" % srv.server_port
        output = io.StringIO()
        inputs = dict(
            AUDIT_BENCH_URL=url, AUDIT_BENCH_MODEL=model, AUDIT_BENCH_KEY=srv.testkey
        )
        with tempfile.TemporaryDirectory() as d, mock.patch.dict(os.environ, inputs):
            with contextlib.redirect_stdout(output), contextlib.redirect_stderr(output):
                status = app.main(["--out", d] + argv)
            docs = list(Path(d).glob("*/*"))
            text = output.getvalue()
            for f in docs:
                text += f.read_text(encoding="utf-8")
                if os.name == "posix":
                    self.assertEqual(f.stat().st_mode & 0o077, 0)
            for forbidden in (
                srv.marker,
                srv.testkey,
                url,
                model,
                "Bearer ",
                "正文不应保存",
                "巡检记录表第2行",
            ):
                self.assertFalse(
                    forbidden in text, "a sensitive test field appeared in output"
                )
            self.assertEqual(status, expected)
            self.assertEqual({p.name for p in docs}, {"result.json", "report.md"})
            self.markdown = next(p for p in docs if p.suffix == ".md").read_text(
                encoding="utf-8"
            )
            report = json.loads(
                next(p for p in docs if p.suffix == ".json").read_text(encoding="utf-8")
            )
        self.assertTrue(
            all(
                auth and path == "/example/v1/chat/completions"
                for _, auth, path in srv.captured
            )
        )
        return report

    def test_example_request_and_positive_controls(self):
        for opts in ([], ["--stdlib", "--large"]):
            r = self.simulate("ok", opts)
            self.assertEqual(
                (
                    r["summary"]["passed"],
                    r["summary"]["attempted"],
                    len(self.server.captured),
                ),
                (8, 8, 8),
            )
            self.assertEqual(r["summary"]["batch_found"], 5)
            self.assertEqual(r["summary"]["clean_false"], 0)
            self.assertEqual(
                (r["summary"]["correct"], r["summary"]["required"]), (45, 45)
            )
            for (sent, _, _), record in zip(self.server.captured, r["results"]):
                self.assertEqual(
                    set(sent),
                    {
                        "model",
                        "messages",
                        "max_tokens",
                        "stream",
                        "timeout",
                        "extra_body",
                        "stream_options",
                    },
                )
                self.assertEqual(sent["extra_body"], {"enable_thinking": True})
                self.assertEqual(sent["stream_options"], {"include_usage": True})
                self.assertEqual(
                    (sent["max_tokens"], sent["timeout"], sent["stream"]),
                    (16384, 600.0, True),
                )
                self.assertEqual(record["profile"]["client_timeout"], 630)
                self.assertEqual(
                    [m["role"] for m in sent["messages"]], ["system", "user"]
                )
                self.assertTrue(
                    all(set(m) == {"role", "content"} for m in sent["messages"])
                )
                system, user = [m["content"] for m in sent["messages"]]
                self.assertIn("```json", system)
                self.assertIn("验收", system)
                self.assertNotIn("材料开始", system)
                self.assertIn("材料开始", user)
                self.assertNotIn("不要附带解释、推理或代码围栏", user + system)
                self.assertEqual(record["input_chars"], len(system) + len(user))
                self.assertNotIn(
                    app.compact(reference(self.server.cases[user])), user + system
                )
                self.assertEqual(record["total_tokens"], 842)
                self.assertTrue(record["done"])
                self.assertLessEqual(record["headers_ms"], record["first_event_ms"])
                self.assertLessEqual(
                    record["first_event_ms"], record["first_reasoning_ms"]
                )
                self.assertLessEqual(
                    record["first_reasoning_ms"], record["first_answer_ms"]
                )
                self.assertLessEqual(record["first_answer_ms"], record["total_ms"])

    def test_original_single_message_example_remains_opt_in(self):
        r = self.simulate("ok", ["--case", "cross", "--mode", "legacy"])
        self.assertEqual(r["summary"]["passed"], 1)
        sent = self.server.captured[0][0]
        self.assertEqual(
            set(sent),
            {
                "model",
                "messages",
                "max_tokens",
                "stream",
                "timeout",
                "chat_template_kwargs",
            },
        )
        self.assertEqual(sent["chat_template_kwargs"], {"enable_thinking": True})
        self.assertEqual(
            sent["messages"],
            [{"role": "user", "content": app.PREFIX + "\n" + app.cross()["prompt"]}],
        )
        self.assertEqual(
            (sent["max_tokens"], sent["timeout"], sent["stream"]), (16384, 600.0, True)
        )

    def test_sample_response_and_usage(self):
        for mode in ("fenced", "usage_only", "no_usage"):
            with self.subTest(mode=mode):
                r = self.simulate(mode, ["--case", "cross"])
                row = r["results"][0]
                self.assertTrue(row["fenced"] and row["done"] and row["all_ok"])
                if mode == "no_usage":
                    self.assertNotIn("total_tokens", row)
                    self.assertIn("未返回", self.markdown)
                else:
                    keys = (
                        "prompt_tokens",
                        "completion_tokens",
                        "reasoning_tokens",
                        "total_tokens",
                    )
                    self.assertEqual([row[k] for k in keys], [808, 34, 7, 842])
                    self.assertIn("808 | 34 | 7 | 842", self.markdown)

    def test_configured_request_is_not_hardcoded(self):
        r = self.simulate(
            "fenced",
            [
                "--case",
                "cross",
                "--timeout",
                "60",
                "--max-tokens",
                "24321",
                "--mode",
                "off",
            ],
        )
        sent = self.server.captured[0][0]
        self.assertEqual((sent["timeout"], sent["max_tokens"]), (60.0, 24321))
        self.assertEqual(sent["extra_body"], {"enable_thinking": False})
        self.assertEqual(r["results"][0]["profile"]["client_timeout"], 90)

    def test_same_input_compare(self):
        for opts in ([], ["--stdlib"]):
            r = self.simulate("ok", ["--compare"] + opts)
            self.assertTrue(r["complete"])
            self.assertEqual(r["summary"]["passed"], 5)
            a, b, c, d, e = [row[0] for row in self.server.captured]
            self.assertEqual(b, dict(a, extra_body={"enable_thinking": False}))
            nonstream = dict(a, stream=False)
            del nonstream["stream_options"]
            self.assertEqual(c, nonstream)
            self.assertEqual(d, dict(a, max_tokens=8192))
            self.assertEqual(e["messages"][1], a["messages"][1])
            self.assertEqual(e["messages"][0]["role"], "system")
            self.assertNotIn("```json", e["messages"][0]["content"])
            self.assertIn("代码围栏", e["messages"][0]["content"])
            self.assertEqual(
                e,
                dict(
                    model=a["model"],
                    messages=e["messages"],
                    temperature=0.0,
                    max_tokens=16384,
                    response_format={"type": "json_object"},
                ),
            )
            self.assertNotIn("first_answer_ms", r["results"][2])

    def test_no_false_success(self):
        for mode, reason in (
            ("wrong", "mismatch"),
            ("injection", "mismatch"),
            ("bad_chunk", "invalid_sse"),
            ("truncated", "output_limit"),
            ("nonstream", "stream_mismatch"),
            ("no_done", "incomplete_stream"),
            ("reasoning_only", "reasoning_only"),
            ("error", "gateway_error_event"),
            ("invalid", "invalid_json"),
            ("broken_fence", "invalid_json"),
            ("duplicate", "duplicate_key"),
            ("bad_schema", "bad_schema"),
            (504, "gateway_timeout"),
            (413, "input_limit"),
            (400, "http_error"),
        ):
            with self.subTest(mode=mode):
                r = self.simulate(
                    mode, ["--case", "cross"], 1 if reason == "mismatch" else 2
                )
                self.assertEqual(r["results"][0]["result"], reason)
                self.assertEqual(r["summary"]["passed"], 0)

    def test_no_redirects_no_rate_retries(self):
        for m in (301, 307, 401, 403, 404, 429):
            r = self.simulate(m, ["--quick"], 2)
            self.assertFalse(r["complete"])
            self.assertEqual(len(self.server.captured), 1)
            self.assertEqual(r["summary"]["attempted"], 1)

    def test_wall_clock_abort(self):
        r = self.simulate("hang", ["--quick", "--total-timeout", "1"], 2)
        self.assertEqual(len(self.server.captured), 1)
        self.assertEqual(r["results"][0]["result"], "total_timeout")
        self.assertEqual(r["results"][0]["phase"], "connect_or_wait_headers")
        self.assertFalse(r["complete"])


if __name__ == "__main__":
    unittest.main(verbosity=2)
