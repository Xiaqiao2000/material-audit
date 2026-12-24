package main

import (
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestScanClearTextCannotShrinkToAHeadline(t *testing.T) {
	img := scanFixture()
	full := transcription{text: "核对结果\n数量 128", source: "vlm", complete: true}
	old := M{"segments": []M{full.segment(img)}}
	for _, tc := range []struct {
		text string
		lost bool
	}{
		{"核对结果", true}, {"核对结果 数量 1280", true}, {"核对结果 数量 128", false}, {"核对结果\n数量 128\n附录", false},
	} {
		full.text = tc.text
		if got := losesScanEvidence(old, M{"segments": []M{full.segment(img)}}); got != tc.lost {
			t.Errorf("unexpected scan evidence change for %q", tc.text)
		}
	}
}

func TestOfficeEvidenceCannotRegress(t *testing.T) {
	native := M{"locator_type": "docx_paragraph", "locator_label": "段落 1", "text": "完整正文"}
	img := scanFixture("unchecked", "checked")
	img["locator_label"], img["page"] = "嵌入图片 6", 6
	var tr transcription
	if err := tr.validateVision(pack(scanAnswer("日志 128\n☐通过 ☑暂缓", "通过", "暂缓")), img); err != nil {
		t.Fatal(err)
	}
	seg := tr.segment(img)
	old := M{"status": "parsed", "segments": []M{native, seg}}
	// Earlier releases incorrectly stored the figure ordinal under page.
	object(seg["locator_meta"])["page"] = 6
	for _, kind := range []string{"kept", "improved", "image removed", "image truncated", "figure number changed", "partial", "control changed", "manual", "native removed", "native shortened", "failed"} {
		t.Run(kind, func(t *testing.T) {
			before, next := unpack(pack(old)), unpack(pack(old))
			rows := maps(next["segments"])
			meta := object(rows[1]["locator_meta"])
			delete(meta, "page")
			switch kind {
			case "improved":
				rows[1]["text"] = "日志 128\n☐通过 ☑暂缓\n附加凭证"
			case "image removed":
				next["segments"] = rows[:1]
			case "image truncated":
				rows[1]["text"] = "日志\n☐通过 ☑暂缓"
			case "figure number changed":
				rows[1]["locator_label"] = "嵌入图片 5"
			case "partial":
				meta["partial_text"] = true
			case "control changed":
				maps(meta["checkboxes"])[0]["state"] = "checked"
			case "manual":
				oldMeta := object(maps(before["segments"])[1]["locator_meta"])
				maps(oldMeta["checkboxes"])[0]["decision"] = M{"state": "unchecked"}
			case "native removed":
				next["segments"] = rows[1:]
			case "native shortened":
				rows[0]["text"] = "正文"
			case "failed":
				next["status"] = "failed"
			}
			if lost := losesOfficeEvidence(before, next); lost != (kind != "kept" && kind != "improved") {
				t.Fatalf("wrong evidence disposition: %s => lost=%v", kind, lost)
			}
		})
	}
}

func TestOfficeLegacyGapsRequireTheCorrespondingFigure(t *testing.T) {
	gap := scanFixture("unknown", "unchecked")
	maps(gap["candidates"])[0]["tier"] = "weak"
	gap["page"], gap["min_checkboxes"] = 6, 1
	old := M{"status": "parsed_with_warning", "warnings": []string{"嵌入图片 6复选框待核（识读）：未配置识读通道。"}, "scan_gaps": []M{gap}}
	next := M{"status": "parsed", "segments": []M{{"locator_label": "嵌入图片 60", "text": "其他图片"}}}
	if !losesOfficeEvidence(old, next) {
		t.Fatal("retired a figure's unresolved candidates without evidence")
	}
	next["segments"] = []M{{"locator_label": "嵌入图片 6", "text": "无明细"}}
	if !losesOfficeEvidence(old, next) {
		t.Fatal("ignored prior shape count")
	}
	// The new detector may resolve a prior false alarm, but its independently
	// checked evidence for each decorative shape must remain locatable.
	img := scanFixture("unknown", "unknown")
	img["locator_label"], img["min_checkboxes"], img["page"] = "嵌入图片 6", 0, 6
	for _, c := range maps(img["candidates"]) {
		c["source"], c["tier"] = "chart_key", "weak"
	}
	var tr transcription
	if err := tr.validateVision(pack(scanAnswer("图例 统计 10")), img); err != nil {
		t.Fatal(err)
	}
	next["segments"] = []M{tr.segment(img)}
	if losesOfficeEvidence(old, next) {
		t.Fatal("could not replace old false positives with cross-checked legend")
	}
	legacy := M{"segments": []M{{"locator_label": "段落 2", "text": "选项 □是 ☑否"}}}
	next["segments"] = []M{{"locator_label": "段落 2", "text": "选项 ☑是 □否"}}
	if !losesOfficeEvidence(legacy, next) {
		t.Fatal("raw legacy marker states were reversed")
	}
}

func TestOfficePendingCandidateEvidence(t *testing.T) {
	img := scanFixture("unchecked", "checked")
	img["page"], img["locator_label"] = 6, "嵌入图片 6"
	pending := transcription{text: "验收意见", source: "vlm", pending: true, gap: missingLocations}
	base := M{"status": "parsed_with_warning", "segments": []M{pending.segment(img)}}
	filled := func() M {
		var tr transcription
		if err := tr.validateVision(pack(scanAnswer("验收意见 ☐通过 ☑暂缓", "通过", "暂缓")), img); err != nil {
			t.Fatal(err)
		}
		return M{"status": "parsed", "segments": []M{tr.segment(img)}}
	}
	for _, tc := range []struct {
		kind string
		loss bool
	}{
		{"complete", false}, {"still pending", false}, {"lost", true}, {"floor", true}, {"moved", true},
		{"strong check lost", true}, {"empty flipped", true}, {"weak replacement", true}, {"truncated", true},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			old, next := unpack(pack(base)), filled()
			before := object(maps(old["segments"])[0]["locator_meta"])
			after := object(maps(next["segments"])[0]["locator_meta"])
			boxes := maps(after["checkboxes"])
			switch tc.kind {
			case "still pending":
				next = unpack(pack(base))
			case "lost":
				delete(after, "checkboxes")
				delete(after, "min_checkboxes")
				maps(next["segments"])[0]["text"] = "验收意见"
			case "floor":
				before["min_checkboxes"] = 3
			case "moved":
				boxes[0]["bbox"] = []any{.65, .45, .7, .5}
			case "strong check lost":
				boxes[1]["state"] = "unchecked"
			case "empty flipped":
				boxes[0]["state"] = "checked"
			case "weak replacement":
				boxes[0]["tier"] = "weak"
			case "truncated":
				before["detector_truncated"] = true
			}
			if got := losesOfficeEvidence(old, next); got != tc.loss {
				t.Fatalf("loss=%v, want %v", got, tc.loss)
			}
		})
	}
}

func TestOfficeOldImagePlaceholderNeedsProofOfResolution(t *testing.T) {
	img := scanFixture()
	img["locator_label"], img["page"] = "嵌入图片 6", 6
	old := M{"status": "parsed_with_warning", "warnings": []string{"嵌入图片 6复选框待核（1 处），请对照原件确认状态及对应选项"},
		"segments": []M{{"locator_type": "image", "locator_label": "嵌入图片 6", "parse_source": "native", "text": unknownSelection,
			"locator_meta": M{"checkboxes": []M{{"source": "office_picture", "offset": 0, "state": "unknown"}}}}}}
	var tr transcription
	if err := tr.validateVision(pack(scanAnswer("恢复日志 128")), img); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"resolved", "other figure", "partial", "ocr", "warning", "real control", "decision", "prior detection", "option hint"} {
		t.Run(kind, func(t *testing.T) {
			before := unpack(pack(old))
			meta := object(maps(before["segments"])[0]["locator_meta"])
			box := maps(meta["checkboxes"])[0]
			seg := tr.segment(img)
			next := M{"status": "parsed", "segments": []M{seg}}
			switch kind {
			case "other figure":
				seg["locator_label"] = "嵌入图片 60"
			case "partial":
				object(seg["locator_meta"])["partial_text"] = true
			case "ocr":
				seg["parse_source"] = "ocr"
			case "warning":
				next["warnings"] = []string{"嵌入图片 6扫描内容待人工复核"}
			case "real control":
				box["source"] = "word"
			case "decision":
				box["decision"] = M{"state": "unchecked"}
			case "prior detection":
				meta["min_checkboxes"] = 1
			case "option hint":
				seg["text"] = "请勾选"
			}
			if lost := losesOfficeEvidence(before, next); lost != (kind != "resolved") {
				t.Fatalf("wrong placeholder disposition: lost=%v", lost)
			}
		})
	}
}

func TestScanUpgradeKeepsExistingEvidence(t *testing.T) {
	for _, office := range []bool{false, true} {
		img := scanFixture()
		loss := losesScanEvidence
		if office {
			img["locator_label"] = "嵌入图片 6"
			loss = losesOfficeEvidence
		}
		material := func(tr transcription) M {
			return M{"status": "parsed_with_warning", "segments": []M{tr.segment(img)}, "checkbox_review": M{"version": 1}}
		}
		const original = "设备运行状太稳定，巡检完成，数量 128"
		ocr := transcription{text: original, source: "ocr"}
		for _, tc := range []struct {
			text string
			lost bool
		}{
			{"设备运行状态稳定，巡检完成，数量 128", false},
			{"设备运行状太稳定，巡检完成，数量 １２８", false},
			{"设备运行状太稳定，巡检完成，数量 129", true},
			{"设备运行状太稳定，巡检失败，数量 128", true},
			{"设备运行状太稳定，巡检未完成，数量 128", true},
			{"设备运行状太稳定，数量 128", true},
			{"设备运行报告", true},
		} {
			newer := transcription{text: tc.text, source: "vlm", complete: true}
			if got := loss(material(ocr), material(newer)); got != tc.lost {
				t.Errorf("office=%v OCR %q lost=%v, want %v", office, tc.text, got, tc.lost)
			}
		}
		for _, partial := range []bool{true, false} {
			old := material(transcription{text: original, source: "vlm", partial: partial, pending: !partial})
			if !loss(old, material(transcription{text: "设备", source: "ocr", pending: true})) {
				t.Errorf("office=%v replaced VLM with abbreviated OCR", office)
			}
		}
		legacy := material(transcription{text: original, source: "vlm"})
		delete(legacy, "checkbox_review")
		delete(object(maps(legacy["segments"])[0]["locator_meta"]), "detector_version")
		candidates := scanFixture("unchecked")
		candidates["locator_label"] = img["locator_label"]
		newer := material(transcription{text: original, source: "vlm", pending: true})
		newer["segments"] = []M{(transcription{text: original, source: "vlm", pending: true, gap: missingLocations}).segment(candidates)}
		if loss(legacy, newer) {
			t.Errorf("office=%v hid newly detected risk on legacy text", office)
		}
	}
}

func TestScanPartialWithoutInventoryMetadata(t *testing.T) {
	var tr transcription
	err := tr.validateVision(pack(M{"status": "partial", "text": "日志原文"}), M{"page": 2})
	if err == nil || !tr.partial || tr.pending || tr.complete || tr.text != "日志原文" {
		t.Fatalf("partial transcription not preserved: %+v", tr)
	}
}

func TestScanPartialPDFCannotFallBackToOCR(t *testing.T) {
	// This in-memory transport never delegates a request to the network.
	old := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = old })
	tmp := t.TempDir()
	t.Setenv("AUDIT_LOCAL_OCR", "0")
	t.Setenv("AUDIT_OCR_URL", "http://ocr.invalid/")
	if err := os.WriteFile(filepath.Join(tmp, "page.png"), []byte("synthetic"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, withInventory := range []bool{false, true} {
		img := M{"blob": "page.png", "page": 3}
		response := M{"status": "partial", "text": "原始巡检日志 128"}
		if withInventory {
			merge(img, scanFixture())
			img["page"] = 3
			response["checkboxes"] = []M{}
		}
		ocrCalled := false
		http.DefaultTransport = fastWorkflowTransport(func(r *http.Request) (*http.Response, error) {
			body := pack(M{"choices": []M{{"message": M{"content": pack(response)}, "finish_reason": "stop"}}})
			if r.URL.Host == "ocr.invalid" {
				ocrCalled = true
				body = pack(M{"text": "日志"})
			}
			return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
		})
		doc := M{"name": "原始.pdf", "status": "parsed_with_warning", "images": []M{img}, "checkbox_review": M{"version": 1}}
		(&Server{}).vision(context.Background(), "test", tmp, doc, M{"url": "http://visual.invalid", "max_retries": 0}, nil)
		segments := maps(doc["segments"])
		warnings := strings.Join(stringsOf(doc["warnings"]), "")
		if ocrCalled || len(segments) != 1 || str(segments[0], "parse_source") != "vlm" || str(segments[0], "text") != "原始巡检日志 128" ||
			!flag(object(segments[0]["locator_meta"]), "partial_text") || strings.Contains(warnings, "复选框") || !strings.Contains(warnings, "第 3 页扫描内容待人工复核") {
			t.Fatalf("partial PDF transcription lost or mistaken for a missing control: %v", doc)
		}
	}
}

func TestArchiveNestedSourceIsolation(t *testing.T) {
	standalone := Entity{Name: "inner.zip", Body: pack(M{})}
	nested := Entity{Name: "inner.zip", Body: pack(M{"archive_name": "outer.zip", "archive_path": "目录/inner.zip"})}
	archive, path := archiveSource(standalone, "a.pdf")
	if archive != "inner.zip" || path != "a.pdf" {
		t.Fatal("standalone member path changed")
	}
	parent, full := archiveSource(nested, "a.pdf")
	if parent == archive && full == path {
		t.Fatal("direct nested reparse targets the standalone material")
	}
	if parent != "outer.zip" || full != "目录/inner.zip/a.pdf" {
		t.Fatalf("lost ancestry: %q %q", parent, full)
	}
	nested.Name = "已重命名.zip"
	parent, full = archiveSource(nested, "次级包.zip/说明/a.pdf")
	if parent != "outer.zip" || full != "目录/inner.zip/次级包.zip/说明/a.pdf" {
		t.Fatal("changed the source after a rename")
	}
}

func TestArchiveReservationRequiresOriginalRevisionAndOperation(t *testing.T) {
	stage := &stagedArchive{parse: Parse{OwnerID: "owner", MaterialID: "zip", Sha256: "same"}, revision: "revision", previous: "previous"}
	file := Entity{OwnerID: "owner", ID: "zip"}
	base := M{"parse_status": "parsing", "pending_operation_id": "worker", "revision_id": "revision", "sha256": "same", "parse_version_id": "previous"}
	file.Body = pack(base)
	if !stage.owns(file, "worker") || stage.owns(file, "another") {
		t.Fatal("wrong worker reservation")
	}
	for key := range base {
		b := unpack(pack(base))
		delete(b, key)
		file.Body = pack(b)
		if stage.owns(file, "worker") {
			t.Errorf("reservation survived loss of %s", key)
		}
	}
}

func TestArchiveReparseNestedKeepsMemberAndSurvivesInterruption(t *testing.T) {
	db := openTestDatabase(t, "AUDIT_APPROVAL_TEST_DSN")
	if err := migrateSchema(db); err != nil {
		t.Fatal(err)
	}
	d := db.Begin()
	check(d)
	defer d.Rollback()
	u := tagTestUser(d)
	tmp := t.TempDir()
	s := &Server{db: d, storage: tmp, python: "/bin/sh", parser: filepath.Join(tmp, "parser.sh"), fileLimit: 1 << 20}
	t.Setenv("AUDIT_LOCAL_OCR", "0")
	t.Setenv("AUDIT_OCR_URL", "")
	read := func(e Entity) Entity { return entity(d, u.ID, "material", e.ID) }
	create := func(name, archive, path, content string, refs ...M) Entity {
		sha, version := digest([]byte(content)), uid()
		data := M{"status": "parsed", "segments": []M{{"text": "原正文", "locator_type": "text_line", "locator_label": "第 1 行", "parse_source": "native"}}}
		if zipName(name) {
			data = M{"status": "raw_only", "zip_members": refs}
		}
		file := createEntity(d, u.ID, "material", "", name, M{"archive_name": archive, "archive_path": path, "revision_id": uid(),
			"sha256": sha, "parse_version_id": version, "parse_status": data["status"], "checkbox_review": M{"version": 1}})
		check(d.Create(&Parse{ID: version, OwnerID: u.ID, MaterialID: file.ID, Sha256: sha, Body: pack(data)}))
		return file
	}
	ref := func(file Entity) M {
		return merge(M{"material_id": file.ID}, pick(unpack(file.Body), "revision_id", "sha256"))
	}
	unrelated := create("a.pdf", "inner.zip", "a.pdf", "standalone")
	standalone := create("inner.zip", "", "", "standalone-zip", ref(unrelated))
	child := create("用户改名.pdf", "outer.zip", "inner.zip/a.pdf", "member")
	alias := create("a.pdf", "outer.zip", "inner.zip/a.pdf", "other")
	inner := create("inner.zip", "outer.zip", "inner.zip", "nested", ref(child))
	outer := create("outer.zip", "", "", "outer", ref(inner), ref(child))
	start := func() Operation {
		cur := read(inner)
		b := unpack(cur.Body)
		row := merge(ref(cur), M{"name": cur.Name, "status": "queued", "action": "revised"})
		op := makeOp(d, u.ID, u, "reparse", "合成嵌套重解析", M{"files": []M{row}})
		op.Status = "running"
		check(d.Save(&op))
		b["parse_status"], b["pending_operation_id"] = "parsing", op.ID
		updateEntity(d, &cur, b)
		return op
	}
	docs := []M{{"name": "inner.zip", "status": "raw_only", "blob": ""}, {"name": "a.pdf", "status": "parsed", "archive_path": "a.pdf",
		"container_blobs": []string{""}, "blob": "member-1", "segments": []M{{"text": "原正文 新增正文", "locator_type": "text_line", "locator_label": "第 1 行", "parse_source": "native"}},
		"checkbox_review": M{"version": 1}}}
	script := "cat >/dev/null\nprintf 'member' >\"$TMPDIR/member-1\"\ncat <<'END'\n" + pack(M{"version": 1, "files": docs}) + "\nEND\n"
	if err := os.WriteFile(s.parser, []byte(script), 0600); err != nil {
		t.Fatal(err)
	}
	for _, confirmed := range []bool{false, true} {
		prior := read(child)
		b := unpack(prior.Body)
		if confirmed {
			b["checkbox_review"] = M{"version": 1, "confirmed": 1}
			updateEntity(d, &prior, b)
		}
		op := start()
		s.processUpload(context.Background(), op)
		got := operation(d, u.ID, op.ID)
		rows := maps(unpack(got.Body)["files"])
		if got.Status != "completed" || len(rows) != 2 || str(rows[1], "material_id") != child.ID || str(rows[1], "archive_path") != "inner.zip/a.pdf" {
			t.Fatalf("incorrect receipt for nested reparse: %s %v", got.Status, rows)
		}
		current := unpack(read(child).Body)
		if current["revision_id"] != b["revision_id"] || (current["parse_version_id"] == b["parse_version_id"]) != confirmed ||
			num(object(current["checkbox_review"]), "confirmed", 0) > 0 != confirmed {
			t.Fatal("nested reparse changed the wrong revision or lost confirmation")
		}
		for _, other := range []Entity{standalone, unrelated, alias, outer} {
			if read(other).Body != other.Body && pack(unpack(read(other).Body)) != pack(unpack(other.Body)) {
				t.Fatal("changed another archive or original")
			}
		}
		refs := selectedZipMembers(d, u.ID, materialView(read(inner)))
		if len(refs) != 1 || str(refs[0], "id") != child.ID || refs[0]["parse_version_id"] != current["parse_version_id"] {
			t.Fatal("nested index no longer selects the expected version")
		}
		if len(selectedZipMembers(d, u.ID, materialView(read(outer)))) != 2 {
			t.Fatal("outer index broken")
		}
	}
	before := unpack(read(inner).Body)
	op := start()
	s.markStopped(d, op, "interrupted", "合成中断")
	after := unpack(read(inner).Body)
	if after["pending_operation_id"] != nil || after["parse_status"] != "raw_only" || after["parse_version_id"] != before["parse_version_id"] ||
		len(selectedZipMembers(d, u.ID, materialView(read(inner)))) != 1 {
		t.Fatal("interruption lost the published member index or left the reservation active")
	}
}

// Synthetic parser and files, transaction discarded by the test. An explicit
// ZIP reparse and a direct reparse must protect exactly the same snapshot.
func TestArchiveReparseQuality(t *testing.T) {
	db := openTestDatabase(t, "AUDIT_APPROVAL_TEST_DSN")
	if err := migrateSchema(db); err != nil {
		t.Fatal(err)
	}
	d := db.Begin()
	check(d)
	defer d.Rollback()
	u := tagTestUser(d)
	tmp := t.TempDir()
	s := &Server{db: d, storage: tmp, python: "/bin/sh", parser: filepath.Join(tmp, "parser.sh"), fileLimit: 1 << 20}
	t.Setenv("AUDIT_LOCAL_OCR", "0")
	t.Setenv("AUDIT_OCR_URL", "")
	root := createEntity(d, u.ID, "material", "", "bundle.zip", M{"revision_id": uid(), "sha256": digest([]byte("bundle")), "parse_status": "raw_only"})
	same := func(root Entity, typ, text string, image bool) (Operation, Entity) {
		t.Helper()
		member := M{"name": "演练.docx", "status": "parsed", "segments": []M{{"text": text, "locator_label": "段落 1", "locator_type": "docx_paragraph", "parse_source": "native"}}, "checkbox_review": M{"version": 1, "checked": 0, "unchecked": 0, "unknown": 0}}
		if image {
			member["segments"] = append(maps(member["segments"]), M{"text": "图片正文", "locator_label": "嵌入图片 1", "locator_type": "vlm_page", "parse_source": "vlm"})
		}
		docs := []M{member}
		if zipName(root.Name) {
			merge(member, M{"archive_path": "一级/演练.docx", "blob": "member-1", "container_blobs": []string{""}})
			docs = []M{{"name": root.Name, "status": "raw_only", "blob": ""}, member}
		}
		script := "cat >/dev/null\nprintf 'member' >\"$TMPDIR/member-1\"\ncat <<'END'\n" + pack(M{"version": 1, "files": docs}) + "\nEND\n"
		if err := os.WriteFile(s.parser, []byte(script), 0600); err != nil {
			t.Fatal(err)
		}
		b := unpack(root.Body)
		row := M{"name": root.Name, "material_id": root.ID, "revision_id": b["revision_id"], "sha256": b["sha256"], "status": "queued", "action": "revised"}
		op := makeOp(d, u.ID, u, typ, "合成重解析", M{"files": []M{row}})
		op.Status = "running"
		check(d.Save(&op))
		b["parse_status"], b["pending_operation_id"] = "queued", op.ID
		updateEntity(d, &root, b)
		s.processUpload(context.Background(), op)
		got := operation(d, u.ID, op.ID)
		rows := maps(unpack(got.Body)["files"])
		if len(rows) != len(docs) {
			t.Fatalf("missing receipt: %s", got.Status)
		}
		memberID := str(rows[len(rows)-1], "material_id")
		if memberID == "" {
			t.Fatalf("unresolved member: %s", str(rows[len(rows)-1], "message"))
		}
		return got, entity(d, u.ID, "material", memberID)
	}
	initial, child := same(root, "upload", "原正文", false)
	first := unpack(child.Body)
	if initial.Status != "completed" || str(first, "parse_version_id") == "" {
		t.Fatal("initial parse failed")
	}
	reload := func() Entity { return entity(d, u.ID, "material", root.ID) }
	duplicate, old := same(reload(), "upload", "无需重算", true)
	if duplicate.Status != "completed" || unpack(old.Body)["parse_version_id"] != first["parse_version_id"] {
		t.Fatal("ordinary upload did not reuse existing member")
	}
	refreshed, newChild := same(reload(), "reparse", "原正文", true)
	newBody := unpack(newChild.Body)
	if refreshed.Status != "completed" || newChild.ID != child.ID || newBody["revision_id"] != first["revision_id"] || newBody["parse_version_id"] == first["parse_version_id"] || num(newBody, "char_count", 0) <= num(first, "char_count", 0) {
		t.Fatal("explicit ZIP reparse did not improve the same revision")
	}
	frozen := linkedParse(d, child, str(first, "parse_version_id"))
	if len(maps(frozen["segments"])) != 1 {
		t.Fatal("old parse snapshot changed")
	}
	for _, target := range []Entity{newChild, reload()} {
		job, kept := same(target, "reparse", "原正文", false)
		b := unpack(kept.Body)
		rows := maps(unpack(job.Body)["files"])
		if !strings.Contains(str(rows[len(rows)-1], "message"), "已保留") || b["parse_version_id"] != newBody["parse_version_id"] || num(b, "char_count", 0) != num(newBody, "char_count", 0) || str(b, "pending_operation_id") != "" || str(b, "parse_status") != "parsed" {
			t.Fatal("weaker result replaced the usable parse")
		}
	}
	b := unpack(newChild.Body)
	b["checkbox_review"] = M{"version": 1, "confirmed": 1}
	updateEntity(d, &newChild, b)
	_, retained := same(reload(), "reparse", "原正文", true)
	if unpack(retained.Body)["parse_version_id"] != newBody["parse_version_id"] {
		t.Fatal("manual decision overwritten from ZIP")
	}
	members := selectedZipMembers(d, u.ID, materialView(reload()))
	if len(members) != 1 || members[0]["parse_version_id"] != newBody["parse_version_id"] {
		t.Fatal("archive selection lost retained evidence")
	}
}

func TestOfficeImageGapsPreservation(t *testing.T) {
	native := M{"locator_type": "docx_paragraph", "locator_label": "第 1 段", "parse_source": "native", "text": "保留正文"}
	gap := M{
		"figure_index":  1,
		"locator_label": "嵌入图片 1",
		"media_part":    "word/media/image1.emf",
		"format":        "emf",
		"state":         "unknown",
		"reason_code":   "unsupported_vector_emf",
		"reason":        "EMF 矢量图暂不支持离线直接识读",
	}
	old := M{
		"status":     "parsed_with_warning",
		"segments":   []M{native},
		"warnings":   []string{"嵌入图片 1无法解码（EMF 矢量图暂不支持离线直接识读），请核对原件。"},
		"image_gaps": []M{gap},
	}

	// Silently dropping image_gaps with no VLM resolution MUST be blocked.
	dropped := M{"status": "parsed", "segments": []M{unpack(pack(native))}}
	if !losesOfficeEvidence(old, dropped) {
		t.Fatal("losesOfficeEvidence allowed silent drop of undecodable image_gaps")
	}

	// Replacing with partial or OCR segment MUST be blocked.
	partialVLM := M{
		"status": "parsed_with_warning",
		"segments": []M{
			unpack(pack(native)),
			{"locator_label": "嵌入图片 1", "parse_source": "vlm", "text": "部分文字", "locator_meta": M{"partial_text": true}},
		},
	}
	if !losesOfficeEvidence(old, partialVLM) {
		t.Fatal("losesOfficeEvidence allowed partial VLM to retire image_gap")
	}
	ocrOnly := M{
		"status": "parsed_with_warning",
		"segments": []M{
			unpack(pack(native)),
			{"locator_label": "嵌入图片 1", "parse_source": "ocr", "text": "OCR文字", "locator_meta": M{}},
		},
	}
	if !losesOfficeEvidence(old, ocrOnly) {
		t.Fatal("losesOfficeEvidence allowed OCR to retire image_gap")
	}

	// Keeping image_gaps for figure 1 is allowed.
	kept := unpack(pack(old))
	if losesOfficeEvidence(old, kept) {
		t.Fatal("losesOfficeEvidence rejected retained image_gaps")
	}

	// Resolving figure 1 with a complete decoded VLM segment is allowed.
	resolved := M{
		"status": "parsed",
		"segments": []M{
			unpack(pack(native)),
			{"locator_label": "嵌入图片 1", "parse_source": "vlm", "text": "已转为PNG后完整识读内容", "locator_meta": M{"figure_index": 1}},
		},
	}
	if losesOfficeEvidence(old, resolved) {
		t.Fatal("losesOfficeEvidence rejected valid decoded VLM resolution of image_gap")
	}
}
