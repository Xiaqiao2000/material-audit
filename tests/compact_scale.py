"""Opt-in v5/v6 comparison. Uses only locally generated DOCX through loopback."""
from collections import Counter
import hashlib
from io import BytesIO
import os
import time
import unittest
import uuid

from docx import Document
from test_strict_review import StrictCase
from test_workflow import call, upload_files, wait


class CompactMatrix(StrictCase):
    def materials(self, n):
        self.run_name = "strict-matrix-" + uuid.uuid4().hex[:10]
        self.summary, self.ledger, self.contract = [self.run_name + f".{v}.docx" for v in ("summary", "ledger", "contract")]
        self.files = {self.summary: [f"第{i}条服务记录。" for i in range(75)] + ["总结共巡检两次。"],
                      self.ledger: ["甲" * 800 + ("乙" * 341 + "明细仅巡检一次。").ljust(800, "乙") + "末片签收。"]}
        for i in range(n-3):
            self.files[self.run_name+f".{i}.docx"] = [f"文件{i}服务记录第{j}条。" for j in range(60)]
        if n >= 18:
            for i in range(5):
                self.files[self.run_name+f".{i}.docx"][0] += "核" * 800
        self.files[self.contract] = ["合同要求巡检两次。"] + [f"合同附录第{i}条。" for i in range(35)]
        marks, raw = 0, []
        for name, lines in self.files.items():
            word = Document()
            for i, text in enumerate(lines):
                if marks < 866 and len(text) < 20 and name not in (self.contract, self.ledger) and "总结" not in text:
                    lines[i] += "☑已选" if marks < 343 else "☐未选"
                    marks += 1
                word.add_paragraph(lines[i])
            buf = BytesIO()
            word.save(buf)
            raw.append((name, buf.getvalue()))
        upload = upload_files(self.owner, raw)
        record = wait(self.owner, "/records/" + upload["operation_id"])
        self.assertEqual(record["status"], "completed")
        self.ids = {f["name"]: f["material_id"] for f in record["files"]}
        self.assertCountEqual(self.files, self.ids)
        return marks

    def exercise(self, n):
        marks = self.materials(n)
        model = call("POST", "/models", self.owner, dict(base_url=os.environ["AUDIT_TEST_GATEWAY"],
                     model_id="strict-review-fixture", max_retries=0, max_concurrency=2,
                     context_window=65536, max_tokens=8192))
        tag = next(t["id"] for t in call("GET", "/tags", self.owner)["items"] if not t["is_global"])
        version = call("POST", "/rule-versions", self.owner, dict(tag_id=tag, name=self.run_name))["id"]
        path = "/rule-versions/" + version
        points = [call("POST", path + "/points", self.owner, dict(
            code="T"+str(i), title=standard, category="通用检查", rule_type="custom", severity="normal",
            standard=standard + "，核对所有交付材料，对照合同和对应的原始证据。"))["id"]
            for i, standard in enumerate(("检查文字和模板残留", "核对日期的格式和真实性", "核对约定频次及期次", "核对所引附件和必备签认"))]
        call("POST", path + "/publish", self.owner, {})
        params = dict(model_id=model["id"], auto_submit=False, selections=[
            dict(tag_id=tag, version_id=version, point_ids=points, selection_mode="explicit")],
            material_ids=[self.ids[name] for name in self.files if name != self.contract],
            contract_material_ids=[self.ids[self.contract]])
        started = time.perf_counter()
        path = self.submit(params)
        progress = wait(self.owner, path + "/progress")
        elapsed = time.perf_counter() - started
        report = call("GET", path, self.owner)
        coverage = report["coverage"]
        info = coverage["rule_review"]
        trace = self.trace()
        calls = tuple(len(trace[s]) for s in ("reading", "verifying", "synthesizing"))
        expected = [(name, hashlib.sha256(text[i:i+800].encode()).hexdigest()) for name, lines in self.files.items()
                    for text in lines for i in range(0, len(text), 800)]
        legacy = os.environ.get("AUDIT_TEST_PREVIOUS_VERSION") == "5"
        print(f"version={5 if legacy else 6} files={n} units={len(expected)} selections={marks} "
              f"calls={calls} elapsed={elapsed:.3f} status={report['status']} local={coverage.get('local_units',0)}",
              flush=True)
        self.assertEqual((progress["status"], report["status"]), ("completed", "completed"))
        self.assertEqual(len(set(expected)), len(expected))
        self.assertEqual((coverage["reviewed_files"], coverage["reviewed_segments"], info["total_units"]),
                         (n, sum(map(len, self.files.values())), len(expected)))
        self.assertEqual(info["total_pairs"], info["checked_pairs"])
        self.assertEqual((len(report["points"]), info["synthesized_points"]), (8, 8))
        # The ledger opens with two deliberately repetitive 800-character
        # slices with no unique line anchor. Both must reach the reader.
        self.assertEqual((sum(trace["reading"]), coverage.get("local_units", 0)),
                         (len(expected), 0) if legacy else (2, len(expected)-2))
        if n == 18:
            self.assertEqual((coverage["reviewed_segments"], len(expected), marks), (1013, 1020, 866))
        ids = [p["id"] for p in report["points"]]
        self.assertCountEqual(trace["synthesizing"], ids)
        received = Counter((pid, tuple(u)) for batch in trace["verifying"] for u in batch["units"]
                           for pid in batch["points"])
        if not legacy and not received:
            # Bounded, structured dossiers may send the complete originals
            # directly to each final call. Verify actual content independently.
            self.assertEqual(n, 3)
            self.assertEqual(info["ai_pairs"], 0)
            received.update((batch["point"], tuple(u)) for batch in trace["direct"] for u in batch["units"])
        self.assertTrue(received == Counter((pid, u) for pid in ids for u in expected),
                        "the independent gateway did not receive each original exactly once per point")
        self.check_cross(report)
        seen = Counter()
        for name, lines in self.files.items():
            base = path + "/snapshots/" + self.ids[name] + "/text"
            for start in range(0, len(lines), 50):
                page = call("GET", f"{base}?page={start // 50 + 1}&page_size=50", self.owner)
                self.assertEqual([s["text"] for s in page["items"]], lines[start:start+50])
                for row in page["items"]:
                    end = 0
                    for part in row["review_parts"]:
                        self.assertEqual(part["start"], end)
                        text = row["text"][end:part["end"]]
                        self.assertTrue(part["quote"] and part["quote"] in text)
                        remote = legacy or name == self.ledger and end in (0, 800)
                        self.assertEqual(part.get("reading_method") == "local", not remote)
                        self.assertCountEqual([c["point_id"] for c in part["point_checks"]], ids)
                        self.assertEqual(part.get("selections", ""), "".join(
                            "0" if c == "☐" else "1" for c in text if c in "☑☐"))
                        seen.update(part.get("selections", ""))
                        end = part["end"]
                    self.assertEqual(end, len(row["text"]))
        self.assertEqual((seen["1"], seen["0"]), (min(343, marks), max(0, marks-343)))

    def test_native_matrix(self):
        for n in (3, 18, 50):
            with self.subTest(files=n):
                self.exercise(n)


if __name__ == "__main__":
    unittest.main()
