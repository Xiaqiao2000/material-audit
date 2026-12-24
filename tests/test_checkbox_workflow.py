"""Checkbox evidence and retry boundaries on loopback fixtures only."""
import io
import os
import time
import uuid

from test_checkboxes import generate
from test_strict_review import StrictCase, STRICT
from test_workflow import call, make_user, upload, upload_files, wait


class CheckboxReview(StrictCase):
    def fixtures(self, fault=False, unreadable=False):
        self.run_name = "strict-box-" + uuid.uuid4().hex[:10]
        self.summary = self.run_name + ".summary.txt"
        self.ledger = self.run_name + ".ledger.docx"
        self.contract = self.run_name + ".contract.txt"
        summary = [f"合成巡检总结第{n}段。" for n in range(1, 77)]
        summary[-1] += "总结共巡检两次且均正常。"
        form = generate("sdt", (1, 2))
        form.add_paragraph("末片签收。")
        if fault:
            form.tables[0].cell(1, 1).paragraphs[0].add_run(" 模拟错框")
        if unreadable:
            form.add_paragraph("其他检查 [?] 无法辨认")
        raw = io.BytesIO()
        form.save(raw)
        ledger = ["服务器巡检单", "第1列 执行情况 | 第2列 ☑已巡检  ☐未巡检",
                  "第1列 巡检结果 | 第2列 ☐正常  ☑异常" + (" 模拟错框" if fault else ""), "末片签收。"]
        contract = [self.run_name + "合同要求每次记录巡检是否正常。"]
        self.files = {self.summary: summary, self.ledger: ledger, self.contract: contract}
        job = upload_files(self.owner, [(self.summary, "\n".join(summary).encode()), (self.ledger, raw.getvalue()),
                                        (self.contract, contract[0].encode())])
        record = wait(self.owner, "/records/" + job["operation_id"])
        self.ids = {f["name"]: f["material_id"] for f in record["files"]}
        checked = next(f for f in record["files"] if f["name"] == self.ledger)
        self.assertEqual(checked["checkbox_review"]["checked"], 2)
        self.assertEqual(checked["checkbox_review"]["unchecked"], 2)
        self.assertEqual(record["checkbox_state"], "pending" if unreadable else "complete")
        model = call("POST", "/models", self.owner, dict(
            base_url=os.environ["AUDIT_TEST_GATEWAY"], model_id="strict-review-fixture",
            max_retries=0, max_concurrency=2, context_window=65536, max_tokens=8192))
        return dict(STRICT, material_ids=[self.ids[self.summary], self.ids[self.ledger]],
                    contract_material_ids=[self.ids[self.contract]], model_id=model["id"])

    def test_distinct_choices_reach_synthesis_and_snapshot(self):
        options = self.fixtures()
        start = time.monotonic()
        path = self.submit(options)
        report = self.finish(path)
        trace = self.trace()
        self.assertEqual(self.verify_originals(report, trace), 81 * 4)
        self.assertEqual(report["coverage"]["checkbox_state"], "complete")
        cross, = report["cross_findings"]
        quotes = [c["quote"] for c in cross["citations"]]
        self.assertTrue(any("☐正常  ☑异常" in q for q in quotes))
        self.assertTrue(any("总结共巡检两次且均正常" in q for q in quotes))
        url = f"{path}/snapshots/{self.ids[self.ledger]}/text"
        call("GET", url, self.other, expected=404)
        segments = call("GET", url, self.owner)["items"]
        self.assertEqual([s["text"] for s in segments], self.files[self.ledger])
        self.assertEqual([s["review_parts"][0]["selections"] for s in segments[1:3]], ["10", "01"])
        self.assertEqual([x["state"] for x in segments[2]["locator_meta"]["checkboxes"]], ["unchecked", "checked"])
        self.assertTrue(any(x["status"] == "conflict" for x in segments[2]["review_parts"][0]["point_checks"]))
        print("checkbox synthetic 81x4", round(time.monotonic() - start, 3), {k: len(v) for k, v in trace.items()})

    def test_reversed_marks_stop_review_and_resume_only_invalid_batch(self):
        path = self.submit(self.fixtures(fault=True))
        self.finish(path, complete=False)
        initial = self.trace()
        self.assertFalse(initial["verifying"])
        repaired = self.finish(self.submit(STRICT, path + "/retry"))
        self.assertEqual(repaired["coverage"]["state"], "complete")
        self.assertEqual(len(self.trace()["reading"]) - len(initial["reading"]), 1)

    def test_unknown_never_counts_complete_when_all_requests_return(self):
        path = self.submit(self.fixtures(unreadable=True))
        progress = wait(self.owner, path + "/progress")
        report = call("GET", path, self.owner)
        self.assertLess(progress["percent"], 100)
        self.assertNotEqual(progress["status"], "completed")
        self.assertEqual(progress["checkbox_state"], "pending")
        self.assertEqual(report["coverage"]["state"], "incomplete")
        self.assertTrue(report["summary"]["manual_review_required"])
        self.assertGreater(len(self.trace()["synthesizing"]), 0)
        self.assertEqual(report["coverage"]["reviewed_segments"], report["coverage"]["total_segments"])
        self.assertEqual(report["manual_review_files"][0]["checkbox_review"]["unknown"], 1)
        for endpoint in ["/ai-tasks?recent=1", "/records?view=audit"]:
            row = next(r for r in call("GET", endpoint, self.owner)["items"] if r.get("audit_id") == report["id"])
            self.assertEqual(row["checkbox_state"], "pending")
            self.assertLess(row.get("percent", 0), 100)

    def test_auto_submission_checks_pending_and_preserves_old_snapshot(self):
        manager, _, _ = make_user(self.admin, role="manager")
        project = call("POST", "/document-center/projects", self.admin,
                       {"name": "合成勾选核对" + uuid.uuid4().hex[:8]})["id"]
        call("PUT", "/approval-projects/" + project + "/assignment", self.admin,
             {"manager_id": manager["id"]})
        model = call("POST", "/models", self.owner, {
            "base_url": os.environ["AUDIT_TEST_GATEWAY"], "model_id": "fixture",
        })["id"]
        name = uuid.uuid4().hex[:9] + ".docx"

        def run(unreadable):
            doc = generate("legacy", (1, 2))
            if unreadable:
                doc.add_paragraph("其他状态 [?] 需核实")
            buf = io.BytesIO()
            doc.save(buf)
            op = upload(self.owner, name, buf.getvalue())
            file = wait(self.owner, "/records/" + op["operation_id"])["files"][0]
            path = self.submit(dict(material_ids=[file["material_id"]], model_id=model,
                                    project_id=project, auto_submit=True))
            progress = wait(self.owner, path + "/progress")
            source = "/approval-source/audit/" + path.split("/")[-1]
            info = call("GET", source, self.owner)
            self.assertEqual(progress["checkbox_state"], "pending" if unreadable else "complete")
            if unreadable:
                self.assertLess(progress["percent"], 100)
                self.assertIsNone(info["approval"])
                self.assertTrue(info["can_submit"])
            else:
                self.assertIsNotNone(info["approval"])
            return path, file["material_id"]

        previous, file = run(True)
        path = previous + "/snapshots/" + file + "/text"
        old = call("GET", path, self.owner)
        latest, updated = run(False)
        self.assertEqual(file, updated)
        self.assertEqual(call("GET", path, self.owner), old)
        self.assertEqual(call("GET", previous, self.owner)["checkbox_state"], "pending")
        self.assertEqual(call("GET", latest, self.owner)["checkbox_state"], "complete")


class VisualCheckboxes(StrictCase):
    def model(self, mode):
        return call("POST", "/models", self.owner, dict(base_url=os.environ["AUDIT_TEST_GATEWAY"],
                    model_id="vision-box-" + mode, capabilities={"supports_vision": True}, is_default_vision=True))

    def image(self):
        from PIL import Image, ImageDraw
        img = Image.new("RGB", (320, 120), "white")
        draw = ImageDraw.Draw(img)
        draw.rectangle((15, 40, 35, 60), outline="black", width=2)
        draw.rectangle((95, 40, 115, 60), outline="black", width=2)
        draw.line((96, 49, 102, 55, 114, 41), fill="black", width=2)
        draw.text((44, 40), "OK", fill="black")
        draw.text((125, 40), "Error", fill="black")
        return img

    def test_visual_evidence_incomplete_and_inconsistent(self):
        for mode in ("missing", "invert", "empty", "unknown", "valid"):
            with self.subTest(mode=mode):
                self.model(mode)
                stream = io.BytesIO()
                self.image().save(stream, format="PNG")
                job = upload(self.owner, "scan-" + mode + ".png", stream.getvalue())
                data = wait(self.owner, "/records/" + job["operation_id"])
                path = "/materials/" + data["files"][0]["material_id"]
                info = call("GET", path, self.owner)
                pending = mode != "valid"
                self.assertEqual(info["checkbox_state"], "pending" if pending else "complete")
                self.assertEqual(info["readability"]["state"], "partial" if pending else "readable")
                self.assertEqual(info["checkbox_review"]["pending_images"], int(pending))
                self.assertFalse(info.get("blank_page_candidates"))
                if not pending:
                    seg, = call("GET", path + "/text", self.owner)["items"]
                    self.assertEqual(seg["text"], "☐正常 ☑异常")
                    self.assertEqual([b["state"] for b in seg["locator_meta"]["checkboxes"]], ["unchecked", "checked"])

    def test_pdf_page_retry_only_complete_inventory_can_remove_warning(self):
        self.model("empty")
        stream = io.BytesIO()
        self.image().save(stream, format="PDF", resolution=72, quality=100)
        job = upload(self.owner, "form.pdf", stream.getvalue())
        file = wait(self.owner, "/records/" + job["operation_id"])["files"][0]
        path = "/materials/" + file["material_id"]
        old = call("GET", path, self.owner)
        self.assertEqual(old["checkbox_state"], "pending")
        version = dict(parse_version_id=old["parse_version_id"])
        call("PUT", path + "/blank-pages/1", self.owner, dict(version, confirmed=True), expected=422)
        call("POST", path + "/pages/1/reparse", self.other, version, expected=404)
        for mode in ("invert", "valid"):
            self.model(mode)
            retry = call("POST", path + "/pages/1/reparse", self.owner, version, expected=202)
            record = wait(self.owner, "/records/" + retry["operation_id"])
            current = call("GET", path, self.owner)
            if mode == "invert":
                self.assertEqual(record["status"], "failed")
                self.assertEqual(current["parse_version_id"], old["parse_version_id"])
            else:
                self.assertEqual(record["status"], "completed")
                self.assertNotEqual(current["parse_version_id"], old["parse_version_id"])
                self.assertEqual(current["checkbox_state"], "complete")
                self.assertEqual(current["checkbox_review"]["checked"], 1)
                self.assertEqual(current["checkbox_review"]["unchecked"], 1)
                self.assertFalse(current["warnings"])
                self.assertEqual(call("GET", path + "/download", self.owner, raw=True), stream.getvalue())
