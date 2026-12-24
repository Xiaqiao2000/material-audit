"""Full-text coverage and snapshot retries against the local gateway fixture."""
import hashlib
import json
import os
import unittest
import uuid

from test_workflow import call, login, make_user, upload_files, wait


@unittest.skipUnless(all(os.getenv(k) for k in ("AUDIT_TEST_URL", "AUDIT_TEST_ADMIN_PASSWORD", "AUDIT_TEST_GATEWAY")),
                     "requires an isolated instance, test admin and local gateway fixture")
class FullReview(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        admin = login(os.getenv("AUDIT_TEST_ADMIN_USER", "admin"), os.environ["AUDIT_TEST_ADMIN_PASSWORD"])
        _, cls.owner, _ = make_user(admin)
        _, cls.other, _ = make_user(admin)
        cls.model = call("POST", "/models", cls.owner, dict(
            base_url=os.environ["AUDIT_TEST_GATEWAY"], model_id="full-review-fixture", text_protocol="standard",
            max_retries=0, max_concurrency=1, context_window=65536, max_tokens=4096))["id"]

    def start_review(self, fail_tail=False):
        marker = uuid.uuid4().hex[:10]
        self.long_name = "record-" + marker + ".txt"
        self.other_name = "summary-" + marker + ".txt"
        self.contract_name = "contract-" + marker + ".txt"
        # One parser segment per line. A single file spans several model batches.
        lines = ["甲" * 620 + f"第{i}段巡检记录。" for i in range(1, 14)]
        lines[-1] += ("模拟漏审" if fail_tail else "") + "尾部记录仅巡检一次。"
        self.texts = {
            self.other_name: ["合成服务总结记载巡检两次。"],
            self.long_name: lines,
            self.contract_name: ["合同约定每期核对巡检次数。"],
        }
        op = upload_files(self.owner, [(name, "\n".join(rows).encode()) for name, rows in self.texts.items()])
        files = wait(self.owner, "/records/" + op["operation_id"])["files"]
        self.ids = {f["name"]: f["material_id"] for f in files}
        data = dict(model_id=self.model, material_ids=[self.ids[self.other_name], self.ids[self.long_name]],
                    contract_material_ids=[self.ids[self.contract_name]], auto_submit=False)
        return call("POST", "/audits", self.owner, data, uuid.uuid4().hex, 202)["audit_id"]

    def check_snapshot(self, audit_id, file_id, lines, reviewed):
        path = f"/audits/{audit_id}/snapshots/{file_id}/text"
        call("GET", path, self.other, expected=404)
        segments = []
        for start in range(0, len(lines), 25):
            page = call("GET", path + f"?page={start // 25 + 1}&page_size=25", self.owner)
            self.assertNotIn("point_batches", page)
            self.assertEqual(page["total"], len(lines))
            self.assertEqual([s["text"] for s in page["items"]], lines[start:start + 25])
            segments.extend(page["items"])
        for i, segment in enumerate(segments):
            # These fixtures omit only the final batch of the file.
            if i >= reviewed:
                self.assertNotIn("review_parts", segment)
                continue
            cursor = 0
            for part in segment["review_parts"]:
                self.assertEqual(part["start"], cursor)
                self.assertGreater(part["end"], cursor)
                self.assertLessEqual(part["end"], len(lines[i]))
                self.assertTrue(part["summary"].strip())
                self.assertTrue(part["quote"].strip())
                self.assertIn(part["quote"], lines[i][cursor:part["end"]])
                cursor = part["end"]
            self.assertEqual(cursor, len(lines[i]))
        return segments

    def report(self, audit_id, state):
        path = "/audits/" + audit_id
        progress = wait(self.owner, path + "/progress")
        report = call("GET", path, self.owner)
        coverage = report["coverage"]
        self.assertEqual(coverage["state"], state)
        self.assertEqual((coverage["total_files"], coverage["total_segments"]), (3, 15))
        files = {f["name"]: f for f in coverage["files"]}
        self.assertEqual(set(files), set(self.texts))
        for name, lines in self.texts.items():
            entry = files[name]
            self.assertEqual((entry["id"], entry["contract"]), (self.ids[name], name == self.contract_name))
            self.assertEqual(entry["total_segments"], len(lines))
            self.check_snapshot(audit_id, entry["id"], lines, entry["reviewed_segments"])
        self.assertEqual(coverage["reviewed_segments"], sum(f["reviewed_segments"] for f in files.values()))
        self.assertEqual(coverage["reviewed_files"], sum(f["status"] == "complete" for f in files.values()))
        tasks = call("GET", "/ai-tasks?recent=1", self.owner)["items"]
        task = next(t for t in tasks if t.get("audit_id") == audit_id)
        for view in (progress, task):
            self.assertEqual(view["coverage_state"], state)
            for key in ("total_segments", "reviewed_segments", "total_files", "reviewed_files"):
                self.assertEqual(view[key], coverage[key])
            if state == "complete":
                self.assertEqual((view["status"], view["percent"]), ("completed", 100))
            else:
                self.assertIn(view["status"], ["partial_success", "failed"])
                self.assertLess(view["percent"], 100)
        records = call("GET", "/records?view=audit", self.owner)["items"]
        self.assertEqual(next(r for r in records if r["audit_id"] == audit_id)["coverage_state"], state)
        return report

    def check_facts(self, report, retried_after=None):
        self.assertEqual((report["coverage"]["reviewed_files"], report["coverage"]["reviewed_segments"]), (3, 15))
        facts = []
        for name, lines in self.texts.items():
            kind = "合同" if name == self.contract_name else "材料"
            for index, text in enumerate(lines, 1):
                # The fixture fingerprints each received unit, including its final characters.
                attempt = 2 if name == self.long_name and retried_after is not None and index > retried_after else 1
                key = hashlib.sha256((name + "\n" + text).encode()).hexdigest()[:16]
                facts.append((name, f"{kind}第{attempt}次核验 {key}", text[-20:]))
        expected = "全文摘要 " + hashlib.sha256(json.dumps(sorted(facts)).encode()).hexdigest()[:20]
        self.assertEqual(len(report["results"]), len(report["points"]))
        self.assertTrue(report["results"])
        for result in report["results"]:
            self.assertEqual(result["reason"], expected, result["category"])
        cross, = report["cross_findings"]
        self.assertEqual(cross["reason"], expected)
        self.assertEqual({c["snapshot_file_id"] for c in cross["citations"]},
                         {self.ids[self.long_name], self.ids[self.other_name]})

    def test_long_text_tail_and_all_files_reach_points_and_cross_check(self):
        audit_id = self.start_review()
        self.check_facts(self.report(audit_id, "complete"))

    def test_missing_unit_resumes_only_failed_batch_and_freezes_parent(self):
        audit_id = self.start_review(fail_tail=True)
        report = self.report(audit_id, "incomplete")
        self.assertLess(report["coverage"]["reviewed_segments"], 15)
        partial = next(f for f in report["coverage"]["files"] if f["name"] == self.long_name)
        self.assertEqual(partial["status"], "incomplete")
        self.assertTrue(partial["pending_ranges"])
        self.assertGreater(partial["reviewed_segments"], 0)
        self.assertLess(partial["reviewed_segments"], partial["total_segments"])
        self.assertEqual(report["summary"]["incomplete"], len(report["points"]))
        path = "/audits/" + audit_id
        data = dict(resume_full_text=True, auto_submit=False)
        call("GET", path, self.other, expected=404)
        call("GET", path + "/progress", self.other, expected=404)
        call("POST", path + "/retry", self.other, data, uuid.uuid4().hex, 404)
        job = call("POST", path + "/retry", self.owner, data, uuid.uuid4().hex, 202)
        self.assertNotEqual(job["audit_id"], audit_id)
        child = self.report(job["audit_id"], "complete")
        self.assertEqual(child["parent_audit_id"], audit_id)
        for field in ("points", "materials", "contracts"):
            self.assertEqual(child[field], report[field])
        self.check_facts(child, partial["reviewed_segments"])
        unchanged = self.report(audit_id, "incomplete")
        for field in ("coverage", "status", "summary", "results", "points", "materials", "contracts"):
            self.assertEqual(unchanged[field], report[field])

    def test_last_of_76_segments_requires_full_text_retry(self):
        # Fifteen short units per batch, leaving the final segment alone.
        model = call("POST", "/models", self.owner, dict(
            base_url=os.environ["AUDIT_TEST_GATEWAY"], model_id="full-review-fixture", text_protocol="standard",
            max_retries=0, max_concurrency=1, context_window=65536, max_tokens=2850))["id"]
        name = "tail-" + uuid.uuid4().hex[:10] + ".txt"
        lines = [f"巡检台账第{i}行。" for i in range(1, 77)]
        lines[-1] += "模拟漏审"
        op = upload_files(self.owner, [(name, "\n".join(lines).encode())])
        file_id = wait(self.owner, "/records/" + op["operation_id"])["material_ids"][0]
        data = dict(model_id=model, material_ids=[file_id], auto_submit=False)
        audit_id = call("POST", "/audits", self.owner, data, uuid.uuid4().hex, 202)["audit_id"]
        path = "/audits/" + audit_id
        progress = wait(self.owner, path + "/progress")
        self.assertLess(progress["percent"], 100)
        self.assertEqual((progress["reviewed_segments"], progress["total_segments"]), (75, 76))
        parent = call("GET", path, self.owner)
        file, = parent["coverage"]["files"]
        self.assertEqual((file["reviewed_segments"], file["total_segments"], file["pending_ranges"]), (75, 76, ["76"]))
        before = self.check_snapshot(audit_id, file_id, lines, 75)
        call("POST", path + "/retry", self.owner, {"point_ids": [parent["points"][0]["id"]]}, uuid.uuid4().hex, 409)
        retry = dict(resume_full_text=True, auto_submit=False)
        call("POST", path + "/retry", self.owner, dict(retry, auto_submit=True), uuid.uuid4().hex, 422)
        child = call("POST", path + "/retry", self.owner, retry, uuid.uuid4().hex, 202)["audit_id"]
        progress = wait(self.owner, "/audits/" + child + "/progress")
        self.assertEqual((progress["coverage_state"], progress["percent"]), ("complete", 100))
        self.assertEqual((progress["reviewed_segments"], progress["total_segments"]), (76, 76))
        after = self.check_snapshot(child, file_id, lines, 76)
        # All previous reading receipts stay identical. Only the new point
        # checks go from pending to completed when the last paragraph arrives.
        for old, new in zip(before[:75], after[:75]):
            self.assertEqual(len(old["review_parts"]), 1)
            self.assertEqual(len(new["review_parts"]), 1)
            old_part, new_part = old["review_parts"][0], new["review_parts"][0]
            for check in old_part["point_checks"]:
                self.assertEqual(check["status"], "pending")
            self.assertEqual(len(old_part["point_checks"]), len(parent["points"]))
            self.assertEqual(old, dict(new, review_parts=[dict(new_part, point_checks=old_part["point_checks"])]))
        for segment in after:
            self.check_point_receipts(segment["review_parts"][0], parent["points"])
        last, = after[-1]["review_parts"]
        self.assertIn("第2次核验", last["summary"])
        self.assertEqual(last["quote"], lines[-1])
        self.assertEqual(self.check_snapshot(audit_id, file_id, lines, 75), before)

    def test_small_context_compares_last_batch_with_short_summary(self):
        model = call("POST", "/models", self.owner, dict(
            base_url=os.environ["AUDIT_TEST_GATEWAY"], model_id="tail-comparison-fixture", text_protocol="standard",
            max_retries=0, max_concurrency=1, context_window=8192, max_tokens=1600))["id"]
        lines = [f"检查工单第{i}行。" for i in range(60)] + ["末行仅巡检一次。"]
        files = [("明细.txt", "\n".join(lines).encode()), ("总结.txt", "总结巡检两次。".encode())]
        op = upload_files(self.owner, files)
        ids = wait(self.owner, "/records/" + op["operation_id"])["material_ids"]
        data = dict(model_id=model, material_ids=ids, auto_submit=False)
        audit_id = call("POST", "/audits", self.owner, data, uuid.uuid4().hex, 202)["audit_id"]
        path = "/audits/" + audit_id
        progress = wait(self.owner, path + "/progress")
        self.assertEqual((progress["reviewed_segments"], progress["percent"]), (62, 100))
        rows = call("GET", path, self.owner)["results"]
        cross, = [r for r in rows if r["category"] == "contradiction"]
        self.assertEqual(cross["verdict"], "doubt")
        self.assertIn("末行一次与总计两次矛盾", cross["reason_detail"])
        quotes = {c["quote"] for c in cross["citations"]}
        self.assertTrue({"末行仅巡检一次。", "总结巡检两次。"}.issubset(quotes))

    def test_model_retry_budget_recovers_only_invalid_batch(self):
        model = call("POST", "/models", self.owner, dict(
            base_url=os.environ["AUDIT_TEST_GATEWAY"], model_id="full-review-fixture", text_protocol="standard",
            max_retries=1, max_concurrency=1, context_window=16000, max_tokens=1600))["id"]
        name = uuid.uuid4().hex[:10] + ".txt"
        lines = [f"首批第{i}行。" for i in range(8)] + ["模拟漏审末段。"]
        op = upload_files(self.owner, [(name, "\n".join(lines).encode())])
        file_id = wait(self.owner, "/records/" + op["operation_id"])["material_ids"][0]
        data = dict(model_id=model, material_ids=[file_id], auto_submit=False)
        audit_id = call("POST", "/audits", self.owner, data, uuid.uuid4().hex, 202)["audit_id"]
        progress = wait(self.owner, "/audits/" + audit_id + "/progress")
        self.assertEqual((progress["reviewed_segments"], progress["percent"]), (9, 100))
        segments = self.check_snapshot(audit_id, file_id, lines, 9)
        for segment in segments[:8]:
            self.assertIn("第1次核验", segment["review_parts"][0]["summary"])
        self.assertIn("第2次核验", segments[-1]["review_parts"][0]["summary"])

    def check_point_receipts(self, part, points, pending=(), text=None):
        checks = {row["point_id"]: row for row in part["point_checks"]}
        self.assertEqual(len(checks), len(part["point_checks"]))
        self.assertEqual(set(checks), {p["id"] for p in points})
        for point in points:
            check = checks[point["id"]]
            self.assertEqual((check["code"], check["title"]), (point["code"], point["title"]))
            if point["category"] in pending:
                expected = "pending"
            elif text is None:
                expected = "uncertain"
            else:
                # The fixture encodes a deterministic per-point, per-slice fingerprint in the status.
                digest = hashlib.sha256((point["id"] + text).encode()).digest()
                expected = "conflict" if "XQ21" in text else ("support", "conflict", "uncertain", "unrelated")[digest[0] % 4]
            self.assertEqual(check["status"], expected, point["category"])

    def point_report(self, audit_id, units, completed, local):
        path = "/audits/" + audit_id
        progress = wait(self.owner, path + "/progress")
        report = call("GET", path, self.owner)
        review = report["coverage"]["rule_review"]
        self.assertEqual((review["total_points"], review["completed_points"], review["local_points"],
                          review["total_units"]), (4, completed, local, units))
        state = "complete" if completed + local == 4 else "incomplete"
        self.assertEqual(review["state"], state)
        tasks = call("GET", "/ai-tasks?recent=1", self.owner)["items"]
        task = next(t for t in tasks if t.get("audit_id") == audit_id)
        records = call("GET", "/records?view=audit", self.owner)["items"]
        record = next(r for r in records if r["audit_id"] == audit_id)
        for view in (progress, task, record, report):
            self.assertNotIn('"point_batches":', json.dumps(view))
        self.assertEqual(task["checked_batches"], progress["checked_batches"])
        for view in (progress, task, record):
            self.assertEqual(view["rule_review_state"], state)
        for view in (progress, task):
            if state == "complete":
                self.assertEqual((view["percent"], view["status"]), (100, "completed"))
            else:
                self.assertLess(view["percent"], 100)
        return report

    def start_point_review(self, files, retries=0, contracts=()):
        model = call("POST", "/models", self.owner, dict(
            base_url=os.environ["AUDIT_TEST_GATEWAY"], model_id="point-review-fixture", text_protocol="standard",
            max_retries=retries, max_concurrency=1, context_window=16000, max_tokens=1600))["id"]
        op = upload_files(self.owner, [(name, "\n".join(lines).encode()) for name, lines in files.items()])
        uploaded = wait(self.owner, "/records/" + op["operation_id"])["files"]
        ids = {f["name"]: f["material_id"] for f in uploaded}
        data = dict(model_id=model, material_ids=[ids[name] for name in files if name not in contracts],
                    contract_material_ids=[ids[name] for name in contracts], auto_submit=False)
        audit_id = call("POST", "/audits", self.owner, data, uuid.uuid4().hex, 202)["audit_id"]
        return audit_id, ids

    def test_every_model_point_checks_full_slices_including_unretrieved_middle(self):
        # A single unbroken 12,800-character paragraph exceeds the retrieval budget.
        # XQ21 appears only in the middle of one raw slice, outside its summary and quote.
        parts = [f"{i:02d}" + "甲" * 398 + ("XQ21" if i == 8 else "乙乙乙乙") + "丙" * 396 for i in range(16)]
        files = {"ledger.txt": ["".join(parts)], "summary.txt": ["本期已按计划执行。"],
                 "scope.txt": ["合同约定逐项核对台账。"]}
        audit, ids = self.start_point_review(files, contracts=["scope.txt"])
        report = self.point_report(audit, units=18, completed=4, local=0)
        self.assertEqual(report["coverage"]["reviewed_segments"], 3)
        self.assertTrue(all(r["method"] == "ai" for r in report["results"]))
        for name, lines in files.items():
            segment, = self.check_snapshot(audit, ids[name], lines, 1)
            expected = parts if name == "ledger.txt" else lines
            self.assertEqual(len(segment["review_parts"]), len(expected))
            for part, text in zip(segment["review_parts"], expected):
                self.assertEqual(lines[0][part["start"]:part["end"]], text)
                self.assertNotIn("XQ21", part["summary"] + part["quote"])
                self.check_point_receipts(part, report["points"], text=text)

    def test_invalid_point_receipts_block_completion_and_allow_targeted_retry(self):
        for marker in ("回执漏号", "回执重号", "回执越界", "回执旧版", "回执错批"):
            with self.subTest(marker=marker):
                name = uuid.uuid4().hex[:10] + ".txt"
                lines = ["常规检查。", "第二项" + marker + "。"]
                audit, ids = self.start_point_review({name: lines})
                # An invalid envelope discards the entire window. A malformed
                # point within a valid envelope must not invalidate its peers.
                count = 4 if marker == "回执错批" else 1
                report = self.point_report(audit, units=2, completed=4-count, local=0)
                self.assertEqual(report["coverage"]["reviewed_segments"], 2)
                failed = [r for r in report["results"] if r["verdict"] == "incomplete"]
                self.assertEqual(len(failed), count)
                categories = {r["category"] for r in failed}
                self.assertIn("timeline", categories)
                before = self.check_snapshot(audit, ids[name], lines, 2)
                for segment in before:
                    self.check_point_receipts(segment["review_parts"][0], report["points"],
                                              pending=categories, text=segment["text"])
                path = "/audits/" + audit
                data = dict(point_ids=[r["point_id"] for r in failed], auto_submit=False)
                call("POST", path + "/retry", self.owner, dict(data, project_id=uuid.uuid4().hex), uuid.uuid4().hex, 409)
                child = call("POST", path + "/retry", self.owner, data, uuid.uuid4().hex, 202)["audit_id"]
                recovered = self.point_report(child, units=2, completed=4, local=0)
                self.assertEqual(recovered["parent_audit_id"], audit)
                self.assertEqual([r["point_id"] for r in recovered["results"]], data["point_ids"])
                after = self.check_snapshot(child, ids[name], lines, 2)
                for segment in after:
                    part, = segment["review_parts"]
                    self.assertIn("第1次核验", part["summary"])
                    self.check_point_receipts(part, report["points"], text=segment["text"])
                self.assertEqual(self.check_snapshot(audit, ids[name], lines, 2), before)
                self.assertEqual(call("GET", path, self.owner)["coverage"], report["coverage"])

    def test_invalid_point_receipt_recovers_within_model_retry_budget(self):
        name = uuid.uuid4().hex[:10] + ".txt"
        lines = ["回执重号后自动重试。"]
        audit, ids = self.start_point_review({name: lines}, retries=1)
        report = self.point_report(audit, units=1, completed=4, local=0)
        segment, = self.check_snapshot(audit, ids[name], lines, 1)
        self.check_point_receipts(segment["review_parts"][0], report["points"], text=lines[0])

    def check_batch_attempts(self, row, run=1, failed_batch=None):
        # Each valid response leaves one unique reason, including reused batches.
        reasons = [row["reason"]] + row.get("reason_detail", "").splitlines()
        reasons = [v for v in reasons if v.startswith("合成第")]
        count = len(reasons)
        self.assertGreater(count, 0)
        expected = [f"合成第{i}批第{run + (i == failed_batch)}次。" for i in range(1, count + 1)]
        self.assertCountEqual(reasons, expected)
        return count

    def test_incomplete_point_reuses_only_valid_batches_until_explicit_rerun(self):
        name = "recover-" + uuid.uuid4().hex[:10] + ".txt"
        lines = [f"台账第{i}段，" + "甲" * 760 + "已核对。" for i in range(24)]
        audit, ids = self.start_point_review({name: lines}, retries=0)
        parent = self.point_report(audit, units=len(lines), completed=3, local=0)
        failed, = [r for r in parent["results"] if r["verdict"] == "incomplete"]
        self.assertEqual(failed["category"], "timeline")
        counts = [self.check_batch_attempts(r) for r in parent["results"]
                  if r["method"] == "ai" and r["verdict"] != "incomplete"]
        self.assertEqual(len(counts), 2)
        count = counts[0]
        self.assertEqual(counts[1], count)
        self.assertGreaterEqual(count, 3)
        before = self.check_snapshot(audit, ids[name], lines, len(lines))
        missing = 0
        for segment in before:
            part, = segment["review_parts"]
            batch = next(r["batch"] for r in part["point_checks"] if r.get("batch"))
            pending = {"timeline"} if batch == 2 else set()
            missing += len(pending)
            self.check_point_receipts(part, parent["points"], pending=pending, text=segment["text"])
        self.assertGreater(missing, 0)
        self.assertEqual(parent["coverage"]["rule_review"]["checked_pairs"], 4 * len(lines) - missing)

        def checked(audit_id):
            return call("GET", f"/audits/{audit_id}/progress", self.owner)["checked_batches"]

        data = dict(point_ids=[failed["point_id"]], auto_submit=False)
        path = "/audits/" + audit
        call("POST", path + "/retry", self.other, data, uuid.uuid4().hex, 404)
        child = call("POST", path + "/retry", self.owner, data, uuid.uuid4().hex, 202)["audit_id"]
        recovered = self.point_report(child, units=len(lines), completed=4, local=0)
        result, = recovered["results"]
        self.assertEqual(result["point_id"], failed["point_id"])
        # Three successful points and all but one window of the fourth
        # were already verified. The full matrix is preserved on the child.
        self.assertEqual(checked(audit), count * 4 - 1)
        self.assertEqual(checked(child), count * 4)
        self.assertEqual(self.check_batch_attempts(result, failed_batch=2), count)
        # A read-only combined report uses the exact frozen rows and cannot
        # change the partial rerun or disclose internal checkpoints.
        self.assertNotIn("can_combine", parent)
        self.assertTrue(recovered["can_combine"])
        self.assertNotIn("combined", recovered)
        view = f"/audits/{child}?view=combined"
        call("GET", view, self.other, expected=404)
        merged = call("GET", view, self.owner)
        self.assertTrue(merged["combined"])
        self.assertEqual(merged["rerun_point_ids"], [failed["point_id"]])
        self.assertEqual(merged["points"], parent["points"])
        self.assertEqual(merged["results"], [result if r == failed else r for r in parent["results"]])
        self.assertEqual(merged["summary"]["incomplete"], 0)
        self.assertEqual(merged["coverage"], recovered["coverage"])
        for key in ("point_batches", "text_checks", "unit_checks", "retry_base"):
            self.assertNotIn(f'"{key}":', json.dumps(merged))
        self.assertNotIn("combined", call("GET", path + "?view=combined", self.owner))
        after = self.check_snapshot(child, ids[name], lines, len(lines))
        for segment in after:
            part, = segment["review_parts"]
            self.assertIn("第1次核验", part["summary"])
            self.check_point_receipts(part, parent["points"], text=segment["text"])

        # Deliberately selecting the now successful point must rerun every batch.
        rerun = call("POST", f"/audits/{child}/retry", self.owner, data, uuid.uuid4().hex, 202)["audit_id"]
        latest = self.point_report(rerun, units=len(lines), completed=4, local=0)
        new_result, = latest["results"]
        self.assertEqual(new_result["point_id"], failed["point_id"])
        self.assertEqual(checked(rerun), count * 4)
        self.assertEqual(self.check_batch_attempts(new_result, run=2, failed_batch=2), count)
        again = call("GET", f"/audits/{rerun}?view=combined", self.owner)
        self.assertEqual(again["results"], [new_result if r == failed else r for r in parent["results"]])
        self.assertEqual(call("GET", view, self.owner)["results"], merged["results"])
        for audit_id, report, snapshot in ((audit, parent, before), (child, recovered, after)):
            self.assertEqual(self.check_snapshot(audit_id, ids[name], lines, len(lines)), snapshot)
            unchanged = call("GET", "/audits/" + audit_id, self.owner)
            for field in ("coverage", "status", "summary", "results", "points", "materials"):
                self.assertEqual(unchanged[field], report[field])

    def test_invalid_model_citation_retries_only_affected_batch(self):
        name = "citation-" + uuid.uuid4().hex[:10] + ".txt"
        text = "合成台账记载本期巡检完成。"
        audit, ids = self.start_point_review({name: [text]}, retries=1)
        report = self.point_report(audit, units=1, completed=4, local=0)
        self.assertEqual(call("GET", f"/audits/{audit}/progress", self.owner)["checked_batches"], 4)
        for row in report["results"]:
            if row["method"] == "ai":
                self.check_batch_attempts(row, failed_batch=1 if row["category"] == "timeline" else None)
                ref, = row["citations"]
                self.assertEqual((ref["snapshot_file_id"], ref["quote"], ref["start"], ref["end"]),
                                 (ids[name], text, 0, len(text)))

    def test_reading_quotes_recover_original_spacing_at_unique_position(self):
        name = uuid.uuid4().hex[:10] + ".txt"
        originals = ["网络设备   已完成巡检。", "安全巡 检已完成。"]
        lines = ["空白回取：" + source + "附注留档。" for source in originals]
        audit, ids = self.start_point_review({name: lines})
        report = self.point_report(audit, units=2, completed=4, local=0)
        segments = self.check_snapshot(audit, ids[name], lines, len(lines))
        for segment, original in zip(segments, originals):
            part, = segment["review_parts"]
            self.assertEqual(part["quote"], original)
            self.assertIn("第1次核验", part["summary"])
            self.check_point_receipts(part, report["points"], text=segment["text"])

    def test_reading_quotes_reject_joined_numbers_and_ambiguous_spacing(self):
        for line in ("空白回取：设备编号 12 34。", "空白回取：安全巡 检已完成。安全巡  检已完成。"):
            with self.subTest(line=line):
                name = uuid.uuid4().hex[:10] + ".txt"
                audit, ids = self.start_point_review({name: [line]})
                path = "/audits/" + audit
                progress = wait(self.owner, path + "/progress")
                self.assertLess(progress["percent"], 100)
                self.assertEqual((progress["reviewed_segments"], progress["total_segments"]), (0, 1))
                report = call("GET", path, self.owner)
                self.assertEqual(report["coverage"]["state"], "incomplete")
                self.assertEqual(report["summary"]["incomplete"], len(report["points"]))
                self.check_snapshot(audit, ids[name], [line], 0)

    def test_reconcile_requires_disagreement_and_complete_two_stage_review(self):
        for text in ("普通记录。", "模拟漏审。", "回执漏号。"):
            with self.subTest(text=text):
                audit, _ = self.start_point_review({uuid.uuid4().hex[:10] + ".txt": [text]})
                path = "/audits/" + audit
                progress = wait(self.owner, path + "/progress")
                report = call("GET", path, self.owner)
                self.assertEqual(progress["status"] == "completed", text == "普通记录。")
                self.assertFalse(report.get("can_reconcile"))
                call("POST", path + "/retry", self.owner, dict(reconcile_disagreements=True, auto_submit=False),
                     uuid.uuid4().hex, 409)
