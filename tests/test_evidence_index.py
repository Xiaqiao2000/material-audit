"""End-to-end evidence checks. Synthetic documents, disposable loopback services only."""
from collections import Counter, defaultdict
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import io
import os
import json
import threading
import time
import uuid

from docx import Document
from test_strict_review import StrictCase
from test_workflow import call, upload_files, wait


def synthetic_docs(prefix):
    # 219 + 51 + 51 original segments. Interleaved table and paragraph
    # boundaries, eight variant positions and a counterexample near the end.
    files = []
    for number in range(3):
        document = Document()
        if not number:
            for i in range(20):
                document.add_paragraph(f"{prefix} 合成记录第 {i} 组")
                grid = document.add_table(rows=9, cols=2)
                grid.cell(0, 0).text = f"登记组{i}"
                grid.cell(0, 1).text = "记录范围及待复核状态" * 5
                for j in range(1, 9):
                    grid.cell(j, 0).text = f"台账{i}-{j}"
                    grid.cell(j, 1).text = f"合成样例 {j}"
            for j in range(19):
                document.add_paragraph(f"交付记录附注 {j}")
        else:
            for j in range(51):
                text = f"{prefix} 共同字段 {j}"
                if j in (4, 5, 8, 9, 12, 13, 16, 46):
                    text = f"差异行{j} " + ("记录正常" if number == 1 else "异常未闭环")
                document.add_paragraph(text)
        buf = io.BytesIO()
        document.save(buf)
        files.append((f"{prefix}-{number}.docx", buf.getvalue()))
    return files


class LocalOracle(BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def do_POST(self):
        req = json.loads(self.rfile.read(int(self.headers["content-length"])))
        task = json.loads(req["messages"][-1]["content"])
        with self.server.lock:
            self.server.trace.append((task, int(self.headers["content-length"])))
        try:
            result = self.reply(task)
        except Exception as e:
            self.server.errors.append(type(e).__name__)
            self.send_error(500)
            return
        raw = json.dumps({"choices": [{"finish_reason": "stop", "message": {
            "content": json.dumps(result, ensure_ascii=False)}}]}, ensure_ascii=False).encode()
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(raw)))
        self.end_headers()
        self.wfile.write(raw)

    def reply(self, task):
        kind = task["task"]
        if kind == "table_map":
            return dict(batch_id=task["batch_id"], kind="form", reason="合成登记表", headers=[1],
                        other_numeric_columns=task.get("numeric_columns", []))
        if kind == "full_text_review":
            with self.server.lock:
                name = task["file"]["name"]
                self.server.active[name] += 1
                self.server.peak = max(self.server.peak, self.server.active[name])
            try:
                # Each validated batch is independent, including those from
                # one file. Deliver small batches before their predecessors.
                time.sleep(.018 + len(task["units"]) * .002)
                return dict(batch_id=task["batch_id"], reviews=[
                    dict(index=r["index"], summary="合成事实", quote=r["text"].splitlines()[0][:20])
                    for r in task["units"]])
            finally:
                with self.server.lock:
                    self.server.active[name] -= 1
        if kind == "strict_review":
            results = []
            for p in task["points"]:
                evidence, unrelated = [], []
                for g in task["groups"]:
                    row = dict(group=g["group"], support=[], conflict=[], uncertain=[])
                    for u in task["units"][g["first"]-1:g["last"]]:
                        text = u["text"]
                        if "异常未闭环" in text:
                            row["conflict"].append(u["index"])
                        elif "差异行" in text or "共同字段 0" in text or "台账0-" in text:
                            row["support"].append(u["index"])
                        elif "交付记录附注 18" in text:
                            row["uncertain"].append(u["index"])
                    if row["support"] or row["conflict"] or row["uncertain"]:
                        evidence.append(row)
                    else:
                        unrelated.append(g["group"])
                results.append(dict(point_id=p["id"], reason="核对合成记录", evidence=evidence, unrelated=unrelated))
            return dict(batch_id=task["batch_id"], results=results)
        if kind == "strict_synthesis":
            refs = [e["index"] for e in task["evidence"] if "差异行46 " in e["text"]]
            return dict(point_id=task["point_id"], review_id=task["review_id"], verdict="fail",
                        reason="合成记录不一致", reason_detail="对照两份材料尾部的原始行。",
                        suggestion="查阅末次处置记录", citations=refs)
        raise ValueError("unexpected stage")


class EvidenceIndexWorkflow(StrictCase):
    def setUp(self):
        local = ThreadingHTTPServer(("127.0.0.1", 0), LocalOracle)
        local.trace, local.errors, local.peak = [], [], 0
        local.lock, local.active = threading.Lock(), Counter()
        thread = threading.Thread(target=local.serve_forever, daemon=True)
        thread.start()
        self.addCleanup(local.server_close)
        self.addCleanup(thread.join, 5)
        self.addCleanup(local.shutdown)
        self.local = local
        self.run_name = "index-" + uuid.uuid4().hex[:10]
        self.model_config = dict(base_url=f"http://127.0.0.1:{local.server_port}/v1", model_id="index-fixture",
                                 text_protocol="standard", max_concurrency=2, max_retries=0,
                                 context_window=65536, max_tokens=32768)
        self.model = call("POST", "/models", self.owner, self.model_config)["id"]

    def upload(self):
        files = synthetic_docs(self.run_name)
        upload = upload_files(self.owner, files)
        result = wait(self.owner, "/records/" + upload["operation_id"])
        self.assertEqual("completed", result["status"])
        ids = {f["name"]: f["material_id"] for f in result["files"]}
        self.materials = [ids[n] for n, _ in files]
        tag = next(t for t in call("GET", "/tags", self.owner)["items"] if not t["is_global"])
        ver = call("POST", "/rule-versions", self.owner, dict(tag_id=tag["id"], name=self.run_name))["id"]
        path = "/rule-versions/" + ver
        points = [call("POST", path + "/points", self.owner, dict(
            code=f"IDX{i}", title=f"合成对照 {i}", category="检查", rule_type="mandatory",
            standard="核对记录明细。", severity="normal"))["id"] for i in range(8)]
        call("POST", path + "/publish", self.owner, {})
        self.choice = dict(tag_id=tag["id"], version_id=ver, selection_mode="explicit", point_ids=points[:7])

    def run_audit(self, selection, parent=None, model=None):
        data = dict(auto_submit=False, model_id=model or self.model, selections=[selection])
        if not parent:
            data["material_ids"] = self.materials
        self.local.trace.clear()
        self.local.peak = 0
        start = time.monotonic()
        path = self.submit(data, parent + "/reaudit" if parent else "/audits")
        progress = wait(self.owner, path + "/progress")
        wall = time.monotonic()-start
        report = call("GET", path, self.owner)
        self.assertFalse(self.local.errors)
        self.assertEqual("completed", progress["status"], progress.get("stage"))
        tasks = defaultdict(list)
        for t, size in self.local.trace:
            tasks[t["task"]].append(t)
        return path, report, tasks, wall

    def verify_oracle(self, report, tasks):
        count = len(report["points"])
        index = report["evidence_index"]
        self.assertNotIn("index_summary", report)
        self.assertNotIn("reading_stamp", json.dumps(report))
        self.assertEqual((index["version"], index["source_units"], index["source_files"]), (1, 321, 3))
        self.assertEqual(index["families"], [dict(file_refs=[2, 3], shared_units=86, variant_units=16)])
        self.assertEqual(len(index["rules"]), count)
        by_id = {r["point_id"]: r for r in index["rules"]}
        self.assertEqual(set(by_id), {p["id"] for p in report["points"]})
        checked = defaultdict(list)
        for t in tasks["strict_review"]:
            for point in t["points"]:
                checked[point["id"]].extend((u["file"], u["text"]) for u in t["units"])
        self.assertEqual(set(checked), set(by_id))
        for pid, rows in checked.items():
            self.assertCountEqual(rows, self.originals)
            self.assertEqual((by_id[pid]["checked_units"], by_id[pid]["conflict_units"],
                              by_id[pid]["uncertain_units"]), (321, 8, 1))
        self.assertCountEqual([t["point_id"] for t in tasks["strict_synthesis"]], list(by_id))
        for t in tasks["strict_synthesis"]:
            plan, = t["comparisons"]
            self.assertEqual(plan["files"], [2, 3])
            self.assertEqual(len(plan["different"]), 8)
            self.assertEqual(len(plan["same"]), 1)
            ev = {e["unit"]: e for e in t["evidence"]}
            for a, b in plan["different"]:
                self.assertEqual(b-a, 51)
                self.assertIn("正常", ev[a]["text"])
                self.assertIn("异常未闭环", ev[b]["text"])
                self.assertTrue(ev[b]["conflict"])
            self.assertTrue(any(e.get("uncertain") for e in ev.values()))
            indirect = [e for e in ev.values() if "headers_from" in e.get("table", {})]
            self.assertGreater(len(indirect), 0)
            for e in indirect:
                ref = ev[e["table"]["headers_from"]]
                self.assertEqual((e["file"], e["table"]["id"]), (ref["file"], ref["table"]["id"]))
                self.assertTrue(ref["table"]["headers"])
        results = [r for r in report["results"] if r["code"].startswith("IDX")]
        self.assertEqual(len(results), count-4)
        for r in results:
            self.assertEqual(r["verdict"], "fail")
            self.assertCountEqual([c["quote"] for c in r["citations"]], ["差异行46 记录正常", "差异行46 异常未闭环"])
            self.assertEqual(len({c["snapshot_file_id"] for c in r["citations"]}), 2)

    def test_three_files_eleven_points_and_changed_rules(self):
        self.upload()
        path, initial, tasks, _ = self.run_audit(self.choice)
        self.assertEqual(len(tasks["table_map"]), 20)
        # The same oracle is run against a pre-upgrade binary as well.
        # The candidate must locate every native row without a model call.
        legacy = os.getenv("AUDIT_TEST_PREVIOUS_VERSION") == "5"
        self.assertEqual(self.local.peak, 2 if legacy else 0)
        self.assertEqual(len(initial["points"]), 11)
        call("GET", path, self.other, expected=404)
        self.originals = []
        names = [f["name"] for f in initial["materials"]]
        for n, mid in enumerate(self.materials, 1):
            for page in range(1, 6 if n == 1 else 3):
                rows = call("GET", f"{path}/snapshots/{mid}/text?page={page}&page_size=50", self.owner)["items"]
                self.originals.extend((n, r["text"]) for r in rows)
                for r in rows:
                    part, = r["review_parts"]
                    self.assertEqual(len(part["point_checks"]), 11)
                    if not legacy:
                        self.assertEqual(part["reading_method"], "local")
                        self.assertEqual((part["start"], part["end"]), (0, len(r["text"])))
                        self.assertTrue(part["quote"] and part["quote"] in r["text"])
        self.assertEqual(len(self.originals), 321)
        if legacy:
            self.assertCountEqual(self.originals, [(names.index(t["file"]["name"])+1, u["text"])
                                                  for t in tasks["full_text_review"] for u in t["units"]])
            shared = 0
            for batch in tasks["full_text_review"]:
                for unit in batch["units"]:
                    table = unit.get("table", {})
                    if "headers_from" in table:
                        ref = table["headers_from"]
                        self.assertTrue(0 < ref < unit["index"])
                        origin = batch["units"][ref-1]["table"]
                        self.assertEqual(table["id"], origin["id"])
                        self.assertTrue(origin["headers"])
                        self.assertNotIn("headers", table)
                        shared += 1
            self.assertGreater(shared, 0)
        else:
            self.assertEqual(tasks["full_text_review"], [])
            self.assertEqual(initial["coverage"]["local_units"], 321)
            # Every physical header is bound in the group that owns the row.
            shared = 0
            for window in tasks["strict_review"]:
                for group in window["groups"]:
                    for u in window["units"][group["first"]-1:group["last"]]:
                        if "headers" in group:
                            self.assertEqual(u["file"], group["file"])
                            self.assertNotIn("headers", u.get("table", {}))
                            self.assertTrue(group["headers"])
                            shared += 1
            self.assertGreaterEqual(shared, 20*9)
        self.verify_oracle(initial, tasks)
        one = dict(self.choice, point_ids=self.choice["point_ids"][:1])
        new_path, child, inputs, _ = self.run_audit(one, path)
        self.assertEqual(len(child["points"]), 5)
        self.assertEqual(len(inputs["full_text_review"]), 0)
        if not legacy:
            self.assertEqual(child["coverage"]["local_units"], 321)
        self.verify_oracle(child, inputs)
        # Repeating the identical rule set or changing the frozen model starts fresh.
        _, same, again, _ = self.run_audit(one, new_path)
        self.assertEqual(sum(len(t["units"]) for t in again["full_text_review"]), 321 if legacy else 0)
        if not legacy:
            self.assertEqual(same["coverage"]["local_units"], 321)
        self.verify_oracle(same, again)
        other = call("POST", "/models", self.owner, dict(self.model_config, model_id="index-other"))["id"]
        _, fresh, different, _ = self.run_audit(one, path, other)
        self.assertEqual(sum(len(t["units"]) for t in different["full_text_review"]), 321 if legacy else 0)
        if not legacy:
            self.assertEqual(fresh["coverage"]["local_units"], 321)
        self.verify_oracle(fresh, different)
        self.assertEqual(call("GET", path, self.owner)["results"], initial["results"])
