"""Frozen scan coverage, contract drafts and manager review against a local model fixture."""
import io
import os
import unittest
import uuid

from test_document_center import ROOT
from test_workflow import call, login, make_user, upload, wait


def scan_pdf(with_text):
    from pypdf import PdfWriter
    from pypdf.generic import DecodedStreamObject, DictionaryObject, NameObject
    pdf = PdfWriter()
    if with_text:
        page = pdf.add_blank_page(300, 200)
        font = DictionaryObject({NameObject("/Type"): NameObject("/Font"), NameObject("/Subtype"): NameObject("/Type1"),
                                 NameObject("/BaseFont"): NameObject("/Helvetica")})
        page[NameObject("/Resources")] = DictionaryObject({NameObject("/Font"): DictionaryObject({NameObject("/F1"): font})})
        stream = DecodedStreamObject()
        stream.set_data(b"BT /F1 10 Tf 5 100 Td (Native evidence) Tj ET")
        page[NameObject("/Contents")] = stream
        pdf.add_blank_page(20, 40)
        pdf.add_blank_page(40, 20)
    pdf.add_blank_page(20, 20)
    out = io.BytesIO()
    pdf.write(out)
    return out.getvalue()


@unittest.skipUnless(os.getenv("AUDIT_TEST_GATEWAY"), "requires the dedicated local gateway")
class ScanReview(unittest.TestCase):
    def test_fenced_vision_scan_and_empty_reparse_preserves_readable_pdf(self):
        from PIL import Image, ImageDraw
        from pypdf import PdfReader

        admin = login(os.getenv("AUDIT_TEST_ADMIN_USER", "admin"), os.environ["AUDIT_TEST_ADMIN_PASSWORD"])
        _, member, _ = make_user(admin)

        def set_vision(name):
            call("POST", "/models", member, dict(name=name, base_url=os.environ["AUDIT_TEST_GATEWAY"],
                 model_id=name, capabilities={"supports_text": True, "supports_vision": True},
                 text_protocol="stream", max_tokens=2048, context_window=32768, is_default_vision=True))

        stream = io.BytesIO()
        with Image.new("RGB", (320, 440), "white") as image:
            ImageDraw.Draw(image).text((24, 60), "TEST FILE 1", fill="black")
            image.save(stream, format="PDF", resolution=72, quality=100)
        raw = stream.getvalue()
        page = PdfReader(io.BytesIO(raw)).pages[0]
        self.assertTrue(page.images)
        self.assertFalse(page.extract_text().strip())

        set_vision("vision-scan-fenced")
        job = upload(member, "纯扫描合同.pdf", raw)
        uploaded = wait(member, "/records/" + job["operation_id"])
        self.assertEqual(uploaded["status"], "completed")
        path = "/materials/" + uploaded["files"][0]["material_id"]
        call("PUT", path, member, {"purpose": "contract"})

        def readable_scan():
            info = call("GET", path, member)
            self.assertEqual(info["readability"]["state"], "readable")
            self.assertEqual(info["char_count"], len("TEST FILE 1"))
            text = call("GET", path + "/text", member)
            self.assertEqual(text["parse_version_id"], info["parse_version_id"])
            segment, = text["items"]
            self.assertEqual(segment["text"], "TEST FILE 1")
            self.assertEqual(segment["parse_source"], "vlm")
            self.assertEqual(segment["locator_meta"]["page"], 1)
            self.assertEqual(call("GET", path + "/download", member, raw=True), raw)
            return text

        def reparse():
            task = call("POST", path + "/reparse", member, {}, expected=202)
            return wait(member, "/records/" + task["operation_id"])

        original = readable_scan()
        self.assertEqual(reparse()["status"], "completed")
        saved = readable_scan()
        self.assertNotEqual(saved["parse_version_id"], original["parse_version_id"])
        set_vision("vision-scan-multiple")
        failed = reparse()
        self.assertEqual(failed["status"], "failed")
        self.assertIn("已保留", failed["files"][0]["message"])
        self.assertEqual(readable_scan(), saved)

    def test_empty_reparse_keeps_blank_confirmation_only_for_same_pdf(self):
        admin = login(os.getenv("AUDIT_TEST_ADMIN_USER", "admin"), os.environ["AUDIT_TEST_ADMIN_PASSWORD"])
        _, member, _ = make_user(admin)
        name = "空白待核.pdf"

        def submit(raw):
            job = upload(member, name, raw)
            return wait(member, "/records/" + job["operation_id"])["files"][0]

        initial = submit(scan_pdf(False))
        path = "/materials/" + initial["material_id"]
        info = call("GET", path, member)
        self.assertEqual(info["char_count"], 0)
        blank = call("PUT", path + "/blank-pages/1", member,
                     dict(confirmed=True, parse_version_id=info["parse_version_id"]))
        self.assertEqual(len(blank["blank_page_reviews"]), 1)
        job = call("POST", path + "/reparse", member, {}, expected=202)
        failed = wait(member, "/records/" + job["operation_id"])
        self.assertEqual(failed["status"], "failed")
        self.assertIn("已保留", failed["files"][0]["message"])
        kept = call("GET", path, member)
        self.assertEqual(kept["parse_version_id"], blank["parse_version_id"])
        self.assertEqual(kept["blank_page_reviews"], blank["blank_page_reviews"])

        changed = submit(scan_pdf(False) + b"\n% changed revision\n")
        self.assertEqual(changed["material_id"], initial["material_id"])
        revised = call("GET", path, member)
        self.assertNotEqual(revised["parse_version_id"], blank["parse_version_id"])
        self.assertFalse(revised.get("blank_page_reviews"))
        self.assertEqual(revised["readability"]["manual_review_pages"], [1])

    def test_single_page_retry_preserves_other_pages_and_blank_review(self):
        admin = login(os.getenv("AUDIT_TEST_ADMIN_USER", "admin"), os.environ["AUDIT_TEST_ADMIN_PASSWORD"])
        _, member, _ = make_user(admin)
        gateway = os.environ["AUDIT_TEST_GATEWAY"]
        def model(name):
            call("POST", "/models", member, dict(base_url=gateway, model_id=name,
                 capabilities={"supports_vision": True}, is_default_vision=True))
        model("vision-page-fixture")
        raw = scan_pdf(True)
        job = upload(member, "混合文档.pdf", raw)
        file = wait(member, "/records/" + job["operation_id"])["files"][0]
        path = "/materials/" + file["material_id"]
        original = call("GET", path + "/text", member)
        blank = call("PUT", path + "/blank-pages/4", member,
                     dict(confirmed=True, parse_version_id=original["parse_version_id"]))
        version = dict(parse_version_id=blank["parse_version_id"])
        def retry(page, expected=202):
            return call("POST", path + "/pages/%d/reparse" % page, member, version, expected=expected)
        for page in (0, 1, 2, 4, 5):
            retry(page, 422)
        call("POST", path + "/pages/3/reparse", admin, version, expected=404)
        call("POST", path + "/pages/3/reparse", member,
             dict(parse_version_id=original["parse_version_id"]), expected=409)
        failed = wait(member, "/records/" + retry(3)["operation_id"])
        self.assertEqual(failed["status"], "failed")
        self.assertEqual(call("GET", path + "/text", member)["items"], original["items"])
        self.assertEqual(call("GET", path, member)["parse_version_id"], version["parse_version_id"])
        model("vision-fixture")
        started = retry(3)
        retry(3, 409)
        task = wait(member, "/records/" + started["operation_id"])
        self.assertEqual(task["status"], "completed")
        self.assertNotIn("parse_progress", task)
        updated = call("GET", path, member)
        self.assertEqual(updated["readability"]["state"], "readable")
        self.assertEqual(updated["blank_page_reviews"], blank["blank_page_reviews"])
        self.assertNotEqual(updated["parse_version_id"], version["parse_version_id"])
        items = call("GET", path + "/text", member)["items"]
        self.assertEqual(items[:2], original["items"][:2])
        self.assertEqual([s["locator_meta"]["page"] for s in items], [1, 2, 3])
        self.assertNotEqual(items[2]["text"], original["items"][2]["text"])
        self.assertEqual(call("GET", path + "/download", member, raw=True), raw)
        retry(3, 409)
        undo = call("PUT", path + "/blank-pages/4", member,
                    dict(confirmed=False, parse_version_id=updated["parse_version_id"]))
        self.assertEqual(undo["readability"]["manual_review_pages"], [4])

    def test_no_text_in_one_of_two_files_blocks_manual_and_auto_submission(self):
        admin = login(os.getenv("AUDIT_TEST_ADMIN_USER", "admin"), os.environ["AUDIT_TEST_ADMIN_PASSWORD"])
        _, member, _ = make_user(admin)
        p = call("POST", ROOT + "/projects", admin, {"name": "原件缺口 " + uuid.uuid4().hex[:8]})["id"]
        call("PUT", "/approval-projects/" + p + "/assignment", admin, {"manager_id": ""})
        text_model = call("POST", "/models", member, dict(name="比对", base_url=os.environ["AUDIT_TEST_GATEWAY"],
                                                        model_id="contract-fixture"))["id"]
        unreadable = wait(member, "/records/" + upload(member, "未读出正文.pdf", scan_pdf(False))["operation_id"])["files"][0]
        call("POST", "/models", member, dict(name="视觉模型", base_url=os.environ["AUDIT_TEST_GATEWAY"],
             model_id="vision-fixture", capabilities={"supports_vision": True}, is_default_vision=True))
        usable = wait(member, "/records/" + upload(member, "正常件.pdf", scan_pdf(True))["operation_id"])["files"][0]
        files = [f["material_id"] for f in (usable, unreadable)]
        params = dict(project_id=p, auto_submit=True, material_ids=files, model_id=text_model)
        audit = call("POST", "/audits", member, params, uuid.uuid4().hex, 202)["audit_id"]
        wait(member, "/audits/" + audit + "/progress")
        report = call("GET", "/audits/" + audit, member)
        self.assertEqual(sorted(f["total_segments"] for f in report["coverage"]["files"]), [0, 4])
        self.assertEqual(report["coverage"]["reviewed_segments"], 4)
        source = "/approval-source/audit/" + audit
        approval = call("GET", source, member)
        self.assertIsNone(approval["approval"])
        self.assertFalse(approval["can_submit"])
        call("POST", source, member, dict(project_id=p), expected=409)

    def test_mixed_pages_and_failed_contract_remain_reviewable(self):
        admin = login(os.getenv("AUDIT_TEST_ADMIN_USER", "admin"), os.environ["AUDIT_TEST_ADMIN_PASSWORD"])
        _, member, _ = make_user(admin)
        manager, reviewer, _ = make_user(admin, role="manager")
        p = call("POST", ROOT + "/projects", admin, {"name": "扫描复核 " + uuid.uuid4().hex[:8]})["id"]
        call("PUT", "/approval-projects/" + p + "/assignment", admin, {"manager_id": manager["id"]})
        text_model = call("POST", "/models", member, dict(name="比对", base_url=os.environ["AUDIT_TEST_GATEWAY"],
                                                        model_id="contract-fixture"))["id"]
        raw = scan_pdf(False)
        first = wait(member, "/records/" + upload(member, "扫描合同.pdf", raw)["operation_id"])["files"][0]
        self.assertEqual(first["readability"]["manual_review_pages"], [1])
        path = "/materials/" + first["material_id"]
        self.assertEqual(call("GET", path + "/download", member, raw=True), raw)
        call("PUT", path, member, {"purpose": "contract"})
        options = dict(project_id=p, material_id=first["material_id"], model_id=text_model)
        draft_id = call("POST", "/contract-rules", member, options)["id"]
        failed = wait(reviewer, "/contract-rules/" + draft_id)
        self.assertEqual(failed["status"], "failed")
        self.assertIn("第 1 页", failed["error_message"])
        self.assertFalse(failed["can_confirm"])

        call("POST", "/models", member, dict(name="视觉模型", base_url=os.environ["AUDIT_TEST_GATEWAY"],
             model_id="vision-page-fixture", capabilities={"supports_vision": True}, is_default_vision=True))
        raw = scan_pdf(True)
        file = wait(member, "/records/" + upload(member, "交付记录.pdf", raw)["operation_id"])["files"][0]
        path = "/materials/" + file["material_id"]
        self.assertEqual(file["readability"]["manual_review_pages"], [3, 4])
        self.assertEqual(file["readability"]["state"], "partial")
        self.assertEqual(call("GET", path + "/download", member, raw=True), raw)
        segments = call("GET", path + "/text", member)["items"]
        self.assertEqual([(s["locator_meta"]["page"], s["parse_source"]) for s in segments], [(1, "native"), (2, "vlm"), (3, "vlm")])
        self.assertEqual(segments[2]["text"], "保留下来的表头")

        params = dict(project_id=p, auto_submit=True, material_ids=[file["material_id"]], model_id=text_model)
        audit = call("POST", "/audits", member, params, uuid.uuid4().hex, 202)["audit_id"]
        wait(member, "/audits/" + audit + "/progress")
        report = call("GET", "/audits/" + audit, member)
        self.assertTrue(report["summary"]["manual_review_required"])
        self.assertEqual(report["manual_review_files"][0]["pages"], [3, 4])
        check = next(r for r in report["results"] if r["diagnostic_code"] == "unreadable_material")
        self.assertEqual(check["verdict"], "doubt")
        self.assertIn("第 3、4 页", check["reason"])
        approval = call("GET", "/approval-source/audit/" + audit, member)
        # An incomplete original (even a single file with readable text)
        # cannot initiate a v6 submission without an explicit review.
        self.assertIsNone(approval["approval"])
        self.assertTrue(approval["can_submit"])
        call("POST", "/approval-source/audit/" + audit, member, dict(project_id=p))
        approval = call("GET", "/approval-source/audit/" + audit, member)
        approved = call("GET", "/approvals/" + approval["approval"]["id"], reviewer)
        issue = next(x for x in approved["items"] if x["key"] == "file:" + file["material_id"])
        self.assertTrue(issue["required"])
        self.assertIn("第 3、4 页", issue["reason"])

        call("PUT", path, member, {"purpose": "contract"})
        draft_id = call("POST", "/contract-rules", member, dict(options, material_id=file["material_id"]))["id"]
        partial = wait(reviewer, "/contract-rules/" + draft_id)
        self.assertEqual(partial["status"], "completed")
        self.assertEqual(partial["contract"]["readability"]["manual_review_pages"], [3, 4])
        decisions = [{"id": row["id"], "action": "accept" if row["verified"] and row["relation"] == "new" else "ignore"}
                     for row in partial["rows"]]
        response = call("POST", "/contract-rules/" + draft_id + "/confirm", reviewer,
                        {"decisions": decisions}, expected=422)
        self.assertIn("识读提示", response["message"])
        call("POST", "/contract-rules/" + draft_id + "/confirm", reviewer,
             {"decisions": decisions, "warnings_reviewed": True})

        # This model produces more text but silently drops the partial header.
        # A subsequent model really recovers the page, including the header.
        call("POST", "/models", member, dict(name="漏掉表头的服务", base_url=os.environ["AUDIT_TEST_GATEWAY"],
             model_id="vision-fixture", capabilities={"supports_vision": True}, is_default_vision=True))
        before = call("GET", path, member)["parse_version_id"]
        redo = call("POST", path + "/reparse", member, {}, expected=202)
        loss = wait(member, "/records/" + redo["operation_id"])["files"][0]
        self.assertEqual(loss["status"], "failed")
        self.assertIn("丢失正文", loss["message"])
        self.assertEqual(call("GET", path, member)["parse_version_id"], before)
        self.assertEqual(call("GET", path + "/text", member)["items"], segments)
        call("POST", "/models", member, dict(name="恢复的视觉服务", base_url=os.environ["AUDIT_TEST_GATEWAY"],
             model_id="vision-page-recovered", capabilities={"supports_vision": True}, is_default_vision=True))
        redo = call("POST", path + "/reparse", member, {}, expected=202)
        recovered = wait(member, "/records/" + redo["operation_id"])["files"][0]
        self.assertEqual(recovered["readability"]["manual_review_pages"], [])
        self.assertIn("保留下来的表头", call("GET", path + "/text", member)["items"][2]["text"])
        frozen = call("GET", "/audits/" + audit, member)
        self.assertTrue(frozen["summary"]["manual_review_required"])
        self.assertEqual(frozen["manual_review_files"][0]["pages"], [3, 4])
        listed = next(r for r in call("GET", "/records?view=audit&page_size=100", member)["items"] if r.get("audit_id") == audit)
        self.assertTrue(listed["summary"]["manual_review_required"])
