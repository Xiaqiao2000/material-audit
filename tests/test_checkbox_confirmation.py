"""CHECK-1221. Disposable HTTP/MySQL server and synthetic loopback vision only."""
from concurrent.futures import ThreadPoolExecutor
import io
import os
from threading import Barrier
import urllib.request
import uuid

from test_strict_review import StrictCase
from test_workflow import call, make_user, upload, wait


def form_png():
    from PIL import Image, ImageDraw
    stream = io.BytesIO()
    with Image.new("RGB", (540, 410), "white") as image:
        draw = ImageDraw.Draw(image)
        draw.rectangle((120, 180, 140, 200), outline="black", width=2)
        draw.text((150, 180), "OK", fill="black")
        draw.rectangle((230, 180, 250, 200), outline="black", width=2)
        draw.line((232, 189, 238, 195, 249, 181), fill="black", width=2)
        draw.text((260, 180), "Error", fill="black")
        # Far-away page content must stay out of the option preview.
        draw.rectangle((0, 0, 16, 7), fill="red")
        image.save(stream, format="PNG")
    return stream.getvalue()


def form_docx():
    from docx import Document
    doc = Document()
    doc.add_paragraph("保留正文")
    doc.add_picture(io.BytesIO(form_png()))
    buf = io.BytesIO()
    doc.save(buf)
    return buf.getvalue()


def vector_gap_docx():
    from zipfile import ZipFile
    doc_xml = (
        '<?xml version="1.0" encoding="UTF-8" standalone="yes"?>'
        '<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"'
        ' xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"'
        ' xmlns:wp="http://schemas.openxmlformats.org/drawingml/2006/wordprocessingDrawing"'
        ' xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main"'
        ' xmlns:pic="http://schemas.openxmlformats.org/drawingml/2006/picture"'
        ' xmlns:asvg="http://schemas.microsoft.com/office/drawing/2016/SVG/main">'
        '<w:body>'
        '<w:p><w:r><w:t>保留正文</w:t></w:r></w:p>'
        '<w:p><w:r><w:drawing><wp:inline><a:graphic><a:graphicData><pic:pic><pic:blipFill>'
        '<a:blip r:embed="rId1"/>'
        '</pic:blipFill></pic:pic></a:graphicData></a:graphic></wp:inline></w:drawing></w:r></w:p>'
        '<w:p><w:r><w:drawing><wp:inline><a:graphic><a:graphicData><pic:pic><pic:blipFill>'
        '<a:blip r:embed="rId2"/>'
        '</pic:blipFill></pic:pic></a:graphicData></a:graphic></wp:inline></w:drawing></w:r></w:p>'
        '<w:p><w:r><w:drawing><wp:inline><a:graphic><a:graphicData><pic:pic><pic:blipFill>'
        '<asvg:svgBlip r:embed="rId3"/>'
        '</pic:blipFill></pic:pic></a:graphicData></a:graphic></wp:inline></w:drawing></w:r></w:p>'
        '</w:body></w:document>'
    )
    rels_xml = (
        '<?xml version="1.0" encoding="UTF-8" standalone="yes"?>'
        '<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">'
        '<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/image" Target="media/image1.emf"/>'
        '<Relationship Id="rId2" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/image" Target="media/image2.wmf"/>'
        '<Relationship Id="rId3" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/image" Target="media/image3.svg"/>'
        '</Relationships>'
    )
    content_types = (
        '<?xml version="1.0" encoding="UTF-8" standalone="yes"?>'
        '<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">'
        '<Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>'
        '<Default Extension="xml" ContentType="application/xml"/>'
        '<Default Extension="emf" ContentType="image/x-emf"/>'
        '<Default Extension="wmf" ContentType="image/x-wmf"/>'
        '<Default Extension="svg" ContentType="image/svg+xml"/>'
        '<Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/>'
        '</Types>'
    )
    root_rels = (
        '<?xml version="1.0" encoding="UTF-8" standalone="yes"?>'
        '<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">'
        '<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/>'
        '</Relationships>'
    )
    buf = io.BytesIO()
    with ZipFile(buf, "w") as zf:
        zf.writestr("[Content_Types].xml", content_types)
        zf.writestr("_rels/.rels", root_rels)
        zf.writestr("word/document.xml", doc_xml)
        zf.writestr("word/_rels/document.xml.rels", rels_xml)
        zf.writestr("word/media/image1.emf", b"\x01\x00\x00\x00emf-stub")
        zf.writestr("word/media/image2.wmf", b"\xd7\xcd\xc6\x9awmf-stub")
        zf.writestr("word/media/image3.svg", b'<svg xmlns="http://www.w3.org/2000/svg"><rect width="10" height="10"/></svg>')
    return buf.getvalue()


def form_pdf(pages=1, blank=False, partial=False):
    from PIL import Image
    from pypdf import PdfReader, PdfWriter
    out = PdfWriter()
    with Image.open(io.BytesIO(form_png())) as image:
        stream = io.BytesIO()
        image.save(stream, format="PDF", resolution=72, quality=100)
        page = PdfReader(stream).pages[0]
        for _ in range(pages):
            out.add_page(page)
    if blank:
        out.add_blank_page(20, 20)
    if partial:
        out.add_blank_page(20, 40)
    stream = io.BytesIO()
    out.write(stream)
    return stream.getvalue()


class CheckboxConfirmation(StrictCase):
    def model(self, mode):
        call("POST", "/models", self.owner, dict(base_url=os.environ["AUDIT_TEST_GATEWAY"],
             model_id="vision-box-" + mode, max_retries=0,
             capabilities={"supports_vision": True}, is_default_vision=True))

    def prepare(self, mode="confirm", **pages):
        self.model(mode)
        self.name = "form-" + uuid.uuid4().hex[:10] + ".pdf"
        self.raw = form_pdf(**pages)
        record = self.finish_job(upload(self.owner, self.name, self.raw))
        self.mid = record["files"][0]["material_id"]
        self.path = "/materials/" + self.mid
        self.review = self.path + "/checkbox-review"
        return self.info()

    def finish_job(self, job, status="completed"):
        record = wait(self.owner, "/records/" + job["operation_id"])
        self.assertEqual(record["status"], status)
        return record

    def info(self):
        return call("GET", self.path, self.owner)

    def decision(self, info, page=1):
        version = info["parse_version_id"]
        detail = call("GET", self.review + "?parse_version_id=" + version, self.owner)
        self.assertEqual(detail["parse_version_id"], version)
        item, = [i for i in detail["items"] if i["page"] == page and i.get("label") == "OK"]
        self.assertTrue(item["reason_code"] and item["reason"])
        return self.review + "/" + item["id"], item

    def edit(self, info, state=None):
        url, item = self.decision(info)
        body = dict(parse_version_id=info["parse_version_id"])
        if state:
            self.assertTrue(item["can_confirm"])
            body.update(action="confirm", state=state)
        else:
            self.assertTrue(item["can_revoke"])
            body.update(action="revoke")
        updated = call("PUT", url, self.owner, body)
        self.assertNotEqual(updated["parse_version_id"], info["parse_version_id"])
        self.assertEqual(updated["parse_version_id"], self.info()["parse_version_id"])
        return updated

    def check_text(self, info, state):
        text = call("GET", self.path + "/text", self.owner)
        self.assertEqual(text["parse_version_id"], info["parse_version_id"])
        segment = text["items"][0]
        symbol = {"checked": "☑", "unchecked": "☐", "unknown": "【复选框待核】"}[state]
        expected = "📝 巡检\n" + symbol + "OK ☑Error"
        self.assertEqual(segment["text"], expected)
        self.assertEqual(info["char_count"], sum(len(s["text"]) for s in text["items"]))
        self.assertEqual([(b["offset"], b["state"], b["label"]) for b in segment["locator_meta"]["checkboxes"]],
                         [(expected.index(symbol), state, "OK"), (expected.rindex("☑"), "checked", "Error")])
        self.assertEqual(call("GET", self.path + "/download", self.owner, raw=True), self.raw)

    def test_preview_scope_concurrent_confirm_and_revoke(self):
        from PIL import Image
        old = self.prepare()
        self.check_text(old, "unknown")
        self.assertEqual(old["checkbox_review"]["pending_items"], 1)
        self.assertEqual(old["checkbox_review"]["pending_pages"], [1])
        url, item = self.decision(old)
        self.assertTrue(item["can_confirm"] and item["can_preview"])
        self.assertFalse(item.get("can_revoke"))
        x, y, right, bottom = item["bbox"]
        self.assertTrue(0 <= x < 130/540 < right <= 1 and 0 <= y < 190/410 < bottom <= 1)
        version = old["parse_version_id"]
        query = "?parse_version_id=" + version
        preview = url + "/preview" + query
        call("GET", self.review, self.other, expected=404)
        call("GET", preview, self.other, expected=404)
        call("GET", preview, expected=401)
        call("GET", url + "/preview", self.owner, expected=422)
        call("GET", self.review + "/unknown/preview" + query, self.owner, expected=(404, 422))
        request = urllib.request.Request(os.environ["AUDIT_TEST_URL"] + "/api" + preview,
                                         headers={"Authorization": "Bearer " + self.owner})
        with urllib.request.urlopen(request, timeout=20) as response:
            self.assertEqual(response.headers.get_content_type(), "image/png")
            self.assertEqual(response.headers["X-Content-Type-Options"], "nosniff")
            self.assertEqual(set(response.headers["Cache-Control"].split(", ")), {"private", "no-store"})
            with Image.open(io.BytesIO(response.read())) as picture:
                self.assertLess(picture.convert("L").getextrema()[0], 100)
                r, g, b = picture.convert("RGB").getpixel((1, 1))
                self.assertFalse(r > 200 and max(g, b) < 80, "preview leaked the full page")

        body = dict(parse_version_id=version, action="confirm", state="unchecked")
        call("PUT", url, self.other, body, expected=404)
        call("PUT", url, self.owner, dict(body, state="other"), expected=422)
        call("PUT", self.review + "/unknown", self.owner, body, expected=(404, 422))
        start = Barrier(2)

        def save(state):
            start.wait(timeout=10)
            return state, call("PUT", url, self.owner, dict(body, state=state), expected=(200, 409))

        with ThreadPoolExecutor(2) as pool:
            replies = list(pool.map(save, ("checked", "unchecked")))
        (winner, saved), = [(s, r) for s, r in replies if "parse_version_id" in r]
        self.assertNotEqual(saved["parse_version_id"], version)
        self.assertEqual(saved["checkbox_state"], "complete")
        self.assertEqual(saved["checkbox_review"]["confirmed"], 1)
        self.check_text(saved, winner)
        _, checked = self.decision(saved)
        self.assertEqual(checked["state"], winner)
        self.assertTrue(checked["confirmed_by"] and checked["confirmed_at"])
        call("GET", preview, self.owner, expected=409)
        call("GET", self.review + query, self.owner, expected=409)
        call("PUT", url, self.owner, body, expected=409)
        undone = self.edit(saved)
        self.assertEqual(undone["checkbox_state"], "pending")
        self.assertEqual(undone["checkbox_review"]["pending_items"], 1)
        self.check_text(undone, "unknown")

    def test_redetect_preserves_decisions_blank_and_other_warnings(self):
        info = self.prepare(pages=2, blank=True, partial=True)
        self.assertEqual(info["blank_page_candidates"], [3])
        call("PUT", self.path + "/blank-pages/1", self.owner,
             dict(confirmed=True, parse_version_id=info["parse_version_id"]), expected=422)
        blank = call("PUT", self.path + "/blank-pages/3", self.owner,
                     dict(confirmed=True, parse_version_id=info["parse_version_id"]))
        marked = self.edit(blank, "unchecked")
        self.assertEqual(marked["checkbox_review"]["pending_pages"], [2])
        version = dict(parse_version_id=marked["parse_version_id"])
        retry = self.review + "/retry"
        call("POST", retry, self.other, version, expected=404)
        call("POST", retry, self.owner, dict(parse_version_id=blank["parse_version_id"]), expected=409)
        call("POST", self.path + "/reparse", self.owner, {}, expected=409)
        self.model("fail")
        before = call("GET", self.path + "/text", self.owner)
        self.finish_job(call("POST", retry, self.owner, version, expected=202), "failed")
        self.assertEqual(before, call("GET", self.path + "/text", self.owner))
        self.model("fixed")
        second, _ = self.decision(marked, page=2)
        job = call("POST", retry, self.owner, version, expected=202)
        call("PUT", second, self.owner, dict(version, action="confirm", state="checked"), expected=409)
        call("PUT", self.path + "/blank-pages/3", self.owner, dict(version, confirmed=False), expected=409)
        call("POST", retry, self.owner, version, expected=409)
        self.finish_job(job)
        after = self.info()
        self.assertNotEqual(after["parse_version_id"], marked["parse_version_id"])
        self.assertEqual(after["checkbox_state"], "complete")
        self.assertEqual(after["checkbox_review"]["confirmed"], 1)
        self.assertEqual(after["blank_page_reviews"], blank["blank_page_reviews"])
        self.assertEqual(after["readability"]["manual_review_pages"], [4])
        current = call("GET", self.path + "/text", self.owner)
        self.assertEqual(current["items"][::2], before["items"][::2])
        self.assertEqual(current["items"][1]["text"], "📝 巡检\n☐OK ☑Error")
        restored = self.edit(after)
        self.assertEqual(restored["readability"]["manual_review_pages"], [1, 4])
        undo = call("PUT", self.path + "/blank-pages/3", self.owner,
                    dict(confirmed=False, parse_version_id=restored["parse_version_id"]))
        self.assertEqual(undo["readability"]["manual_review_pages"], [1, 3, 4])

    def test_unreadable_stays_pending_with_frozen_audit_after_replacement(self):
        info = self.prepare()
        marked = self.edit(info, "unreadable")
        self.assertEqual(marked["checkbox_state"], "pending")
        self.assertEqual(marked["checkbox_review"]["pending_items"], 1)
        self.check_text(marked, "unknown")
        url, decision = self.decision(marked)
        self.assertTrue(decision["can_revoke"])
        version = dict(parse_version_id=marked["parse_version_id"])
        for retry in (self.review + "/retry", self.path + "/pages/1/reparse"):
            call("POST", retry, self.owner, version, expected=409)
        manager, _, _ = make_user(self.admin, role="manager")
        project = call("POST", "/document-center/projects", self.admin,
                       dict(name="合成确认 " + uuid.uuid4().hex[:8]))["id"]
        call("PUT", "/approval-projects/" + project + "/assignment", self.admin, dict(manager_id=manager["id"]))
        model = call("POST", "/models", self.owner, dict(base_url=os.environ["AUDIT_TEST_GATEWAY"],
                                                          model_id="fixture"))["id"]
        path = self.submit(dict(project_id=project, material_ids=[self.mid], auto_submit=True, model_id=model))
        progress = wait(self.owner, path + "/progress")
        self.assertLess(progress["percent"], 100)
        report = call("GET", path, self.owner)
        self.assertEqual(report["checkbox_state"], "pending")
        self.assertTrue(report["summary"]["manual_review_required"])
        self.assertEqual(report["coverage"]["reviewed_segments"], 1)
        source = "/approval-source/audit/" + report["id"]
        self.assertIsNone(call("GET", source, self.owner)["approval"])
        snapshot = path + "/snapshots/" + self.mid + "/text"
        frozen = call("GET", snapshot, self.owner)
        self.assertEqual(frozen["items"][0]["review_parts"][0]["selections"], "?1")
        self.model("fixed")
        replaced = self.finish_job(upload(self.owner, self.name, self.raw + b"\n% revised\n"))
        self.assertEqual(replaced["files"][0]["material_id"], self.mid)
        self.assertFalse(self.info()["checkbox_review"].get("confirmed"))
        self.assertEqual(self.info()["checkbox_state"], "complete")
        call("PUT", url, self.owner, dict(version, action="revoke"), expected=409)
        self.assertEqual(call("GET", snapshot, self.owner), frozen)
        self.assertEqual(call("GET", path, self.owner)["checkbox_state"], "pending")

    def test_no_text_cannot_bypass_real_boxes_and_wrong_inventory_cannot_clear(self):
        for mode in ("fail", "mislabel"):
            with self.subTest(mode=mode):
                info = self.prepare(mode)
                self.assertEqual(info["checkbox_state"], "pending")
                self.assertFalse(info.get("blank_page_candidates"))
                if mode == "fail":
                    self.assertEqual(info["char_count"], 0)
                call("PUT", self.path + "/blank-pages/1", self.owner,
                     dict(confirmed=True, parse_version_id=info["parse_version_id"]), expected=422)

    def test_same_page_partial_text_and_versioned_decisions(self):
        info = self.prepare("combined")
        target, _ = self.decision(info)
        call("PUT", target, self.owner, dict(action="confirm", state="checked",
             parse_version_id=info["parse_version_id"], label="伪造选项"), expected=422)
        saved = self.edit(info, "unchecked")
        self.assertEqual(saved["checkbox_state"], "complete")
        self.assertEqual(saved["parse_status"], "parsed_with_warning")
        self.assertEqual(saved["readability"]["manual_review_pages"], [1])
        self.assertTrue(any("部分文字" in w for w in saved["warnings"]))
        call("PUT", self.path, self.owner, dict(name="修改后缀.txt"), expected=422)
        undone = self.edit(saved)
        self.assertEqual(undone["checkbox_state"], "pending")
        self.assertEqual(len(undone["warnings"]), 2)

    def test_unbound_region_read_only_with_no_inventory(self):
        for mode in ("fail", "empty"):
            with self.subTest(mode=mode):
                info = self.prepare(mode)
                version = info["parse_version_id"]
                rows = call("GET", self.review, self.owner)["items"]
                self.assertEqual(len(rows), 2)
                for item in rows:
                    self.assertTrue(item["can_preview"])
                    self.assertFalse(item["can_confirm"] or item["can_revoke"])
                    target = self.review + "/" + item["id"]
                    preview = target + "/preview?parse_version_id=" + version
                    self.assertTrue(call("GET", preview, self.owner, raw=True).startswith(b"\x89PNG"))
                    call("PUT", target, self.owner, dict(action="confirm", state="unchecked",
                         parse_version_id=version), expected=404)
                self.assertEqual(self.info()["parse_version_id"], version)

    def test_docx_embedded_image_confirm_revoke_preview_409_and_authz(self):
        from PIL import Image
        self.model("confirm")
        self.name = "embedded-" + uuid.uuid4().hex[:10] + ".docx"
        self.raw = form_docx()
        record = self.finish_job(upload(self.owner, self.name, self.raw))
        self.mid = record["files"][0]["material_id"]
        self.path = "/materials/" + self.mid
        self.review = self.path + "/checkbox-review"
        info = self.info()
        version = info["parse_version_id"]
        self.assertEqual(info["checkbox_state"], "pending")
        self.assertEqual(info["checkbox_review"]["pending_items"], 1)
        self.assertEqual(info["checkbox_review"]["pending_figures"], [1])
        self.assertFalse(info["checkbox_review"].get("pending_pages"))
        self.assertFalse(info["checkbox_review"].get("can_redetect"))
        for w in info["warnings"]:
            self.assertNotIn("第 ", w)

        detail = call("GET", self.review + "?parse_version_id=" + version, self.owner)
        self.assertFalse(detail["can_redetect"])
        self.assertEqual(detail.get("image_gaps"), [])
        item, = [i for i in detail["items"] if i.get("label") == "OK"]
        self.assertEqual(item["page"], 0)
        self.assertEqual(item["locator_label"], "嵌入图片 1")
        self.assertEqual(item["figure_index"], 1)
        self.assertTrue(item["can_confirm"] and item["can_preview"])
        self.assertFalse(item.get("can_revoke"))

        url = self.review + "/" + item["id"]
        preview = url + "/preview?parse_version_id=" + version
        call("GET", self.review, self.other, expected=404)
        call("GET", preview, self.other, expected=404)
        call("GET", preview, expected=401)
        call("PUT", url, self.other, dict(parse_version_id=version, action="confirm", state="unchecked"), expected=404)
        call("POST", self.review + "/retry", self.owner, dict(parse_version_id=version), expected=409)

        request = urllib.request.Request(os.environ["AUDIT_TEST_URL"] + "/api" + preview,
                                         headers={"Authorization": "Bearer " + self.owner})
        with urllib.request.urlopen(request, timeout=20) as response:
            self.assertEqual(response.headers.get_content_type(), "image/png")
            self.assertEqual(response.headers["X-Content-Type-Options"], "nosniff")
            self.assertEqual(set(response.headers["Cache-Control"].split(", ")), {"private", "no-store"})
            with Image.open(io.BytesIO(response.read())) as picture:
                self.assertLess(picture.convert("L").getextrema()[0], 100)
                r, g, b = picture.convert("RGB").getpixel((1, 1))
                self.assertFalse(r > 200 and max(g, b) < 80, "preview leaked full image")

        confirmed = call("PUT", url, self.owner, dict(parse_version_id=version, action="confirm", state="unchecked"))
        self.assertNotEqual(confirmed["parse_version_id"], version)
        self.assertEqual(confirmed["checkbox_state"], "complete")
        self.assertEqual(confirmed["parse_status"], "parsed")
        self.assertEqual(confirmed["checkbox_review"]["confirmed"], 1)
        self.assertFalse(confirmed["checkbox_review"].get("pending_figures"))
        for w in confirmed["warnings"]:
            self.assertNotIn("第 ", w)
        text = call("GET", self.path + "/text", self.owner)
        img_seg, = [s for s in text["items"] if s["locator_label"] == "嵌入图片 1"]
        self.assertEqual(img_seg["text"], "📝 巡检\n☐OK ☑Error")
        self.assertNotIn("page", img_seg["locator_meta"])
        self.assertEqual(img_seg["locator_meta"]["figure_index"], 1)

        # Stale version 409, reparse 409 while confirmed, rename ext 422.
        call("PUT", url, self.owner, dict(parse_version_id=version, action="confirm", state="checked"), expected=409)
        call("POST", self.path + "/reparse", self.owner, {}, expected=409)
        call("PUT", self.path, self.owner, dict(name="change-ext.txt"), expected=422)

        # Revoke -> back to pending with zero page strings.
        revoked = call("PUT", url, self.owner, dict(parse_version_id=confirmed["parse_version_id"], action="revoke"))
        self.assertEqual(revoked["checkbox_state"], "pending")
        self.assertEqual(revoked["checkbox_review"]["pending_figures"], [1])
        self.assertTrue(any(w.startswith("嵌入图片 1复选框待核（识读）") for w in revoked["warnings"]))
        for w in revoked["warnings"]:
            self.assertNotIn("第 ", w)

        # Confirm unreadable -> stays pending and blocks auto_submit.
        unreadable = call("PUT", url, self.owner, dict(parse_version_id=revoked["parse_version_id"], action="confirm", state="unreadable"))
        self.assertEqual(unreadable["checkbox_state"], "pending")
        self.assertEqual(unreadable["checkbox_review"]["pending_items"], 1)
        self.assertEqual(unreadable["checkbox_review"]["confirmed"], 1)
        manager, _, _ = make_user(self.admin, role="manager")
        project = call("POST", "/document-center/projects", self.admin,
                       dict(name="Word确认 " + uuid.uuid4().hex[:8]))["id"]
        call("PUT", "/approval-projects/" + project + "/assignment", self.admin, dict(manager_id=manager["id"]))
        model = call("POST", "/models", self.owner, dict(base_url=os.environ["AUDIT_TEST_GATEWAY"],
                                                          model_id="fixture"))["id"]
        audit_path = self.submit(dict(project_id=project, material_ids=[self.mid], auto_submit=True, model_id=model))
        progress = wait(self.owner, audit_path + "/progress")
        self.assertLess(progress["percent"], 100)
        report = call("GET", audit_path, self.owner)
        self.assertEqual(report["checkbox_state"], "pending")
        self.assertIsNone(call("GET", "/approval-source/audit/" + report["id"], self.owner)["approval"])

    def test_docx_undecodable_vector_image_gaps_blocks_auto_submit(self):
        self.name = "vector-gaps-" + uuid.uuid4().hex[:10] + ".docx"
        self.raw = vector_gap_docx()
        record = self.finish_job(upload(self.owner, self.name, self.raw))
        self.mid = record["files"][0]["material_id"]
        self.path = "/materials/" + self.mid
        info = self.info()
        self.assertEqual(info["parse_status"], "parsed_with_warning")
        self.assertEqual(info["checkbox_review"]["unknown"], 0)
        self.assertEqual(info["checkbox_state"], "complete")
        gaps = info.get("image_gaps") or []
        self.assertEqual([g["format"] for g in gaps], ["emf", "wmf", "svg"])
        for g in gaps:
            self.assertTrue(g["reason_code"] and g["remediation"])
        self.assertIn("无法解码", info["readability"]["reason"])

        review = call("GET", self.path + "/checkbox-review?parse_version_id=" + info["parse_version_id"], self.owner)
        self.assertEqual(review["items"], [])
        self.assertEqual(len(review["image_gaps"]), 3)

        manager, _, _ = make_user(self.admin, role="manager")
        project = call("POST", "/document-center/projects", self.admin,
                       dict(name="矢量图拦截 " + uuid.uuid4().hex[:8]))["id"]
        call("PUT", "/approval-projects/" + project + "/assignment", self.admin, dict(manager_id=manager["id"]))
        model = call("POST", "/models", self.owner, dict(base_url=os.environ["AUDIT_TEST_GATEWAY"],
                                                          model_id="fixture"))["id"]
        audit_path = self.submit(dict(project_id=project, material_ids=[self.mid], auto_submit=True, model_id=model))
        progress = wait(self.owner, audit_path + "/progress")
        self.assertLess(progress["percent"], 100)
        report = call("GET", audit_path, self.owner)
        self.assertTrue(report["summary"]["manual_review_required"])
        source_url = "/approval-source/audit/" + report["id"]
        source = call("GET", source_url, self.owner)
        self.assertIsNone(source["approval"])
        self.assertTrue(source["can_submit"])
        submitted = call("POST", source_url, self.owner, dict(project_id=project))
        required_keys = [i["key"] for i in submitted["items"] if i.get("required")]
        self.assertIn("file:" + self.mid, required_keys)
