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

func runHybridVision(t *testing.T, doc M, reply M) {
	t.Helper()
	old := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = old })
	tmp := t.TempDir()
	t.Setenv("AUDIT_LOCAL_OCR", "0")
	t.Setenv("AUDIT_OCR_URL", "")
	for _, img := range maps(doc["images"]) {
		if blob := str(img, "blob"); blob != "" {
			if err := os.WriteFile(filepath.Join(tmp, blob), []byte("synthetic"), 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	http.DefaultTransport = fastWorkflowTransport(func(r *http.Request) (*http.Response, error) {
		body := pack(M{"choices": []M{{"message": M{"content": pack(reply)}, "finish_reason": "stop"}}})
		return &http.Response{
			StatusCode: 200,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(body)),
			Request:    r,
		}, nil
	})
	(&Server{}).vision(context.Background(), "test", tmp, doc, M{"url": "http://visual.invalid", "max_retries": 0}, nil)
}

func TestHybridPDFPureDuplicateSuppression(t *testing.T) {
	nativeText := "巡检记录单\n☑正常 ☐异常"
	nativeSeg := M{
		"id":            "s1",
		"text":          nativeText,
		"locator_type":  "pdf_page",
		"locator_label": "第 1 页",
		"parse_source":  "native",
		"locator_meta": M{
			"page": 1,
			"checkboxes": []M{
				{"offset": 6, "state": "checked", "source": "text"},
				{"offset": 10, "state": "unchecked", "source": "text"},
			},
		},
	}
	img := scanFixture("checked", "unchecked")
	img["blob"] = "p1.png"
	img["hybrid_page"] = true
	img["native_segment_id"] = "s1"
	img["native_checkbox_count"] = 2
	img["visual_trigger"] = "vector_shape"

	doc := M{
		"name":            "stamped.pdf",
		"pages":           1,
		"status":          "parsed_with_warning",
		"warnings":        []string{"第 1 页需要视觉模型或 OCR 识读"},
		"segments":        []M{nativeSeg},
		"images":          []M{img},
		"checkbox_review": M{"version": 1, "checked": 1, "unchecked": 1, "unknown": 0},
	}
	runHybridVision(t, doc, scanAnswer("巡检记录单\n☑正常 ☐异常", "正常", "异常"))

	segs := maps(doc["segments"])
	if len(segs) != 1 || str(segs[0], "parse_source") != "native" {
		t.Fatalf("expected visual duplicate suppressed to 1 native segment, got %d: %v", len(segs), segs)
	}
	meta := object(segs[0]["locator_meta"])
	if !flag(meta, "hybrid_page") || !flag(meta, "native_text_kept") || !flag(meta, "visual_deduped") {
		t.Fatalf("missing hybrid dedup flags on native segment: %v", meta)
	}
	if str(doc, "status") != "parsed" || len(stringsOf(doc["warnings"])) != 0 {
		t.Fatalf("unexpected warnings/status: %v %v", doc["status"], doc["warnings"])
	}
	review := object(doc["checkbox_review"])
	if num(review, "checked", -1) != 1 || num(review, "unchecked", -1) != 1 || num(review, "unknown", -1) != 0 {
		t.Fatalf("checkbox_review inflated or wrong: %v", review)
	}
	chars := 0
	for _, s := range segs {
		chars += len([]rune(str(s, "text")))
	}
	if chars != len([]rune(nativeText)) {
		t.Fatalf("char_count inflated: got %d, want %d", chars, len([]rune(nativeText)))
	}
}

func TestHybridPDFNovelRasterSupplementAndAtomicTable(t *testing.T) {
	nativeText := "合同编号：HT-2026\n☑已巡检 ☐未巡检\n| 项目 | 结论 |"
	nativeSeg := M{
		"id":            "s1",
		"text":          nativeText,
		"locator_type":  "pdf_page",
		"locator_label": "第 1 页",
		"parse_source":  "native",
		"locator_meta": M{
			"page": 1,
			"checkboxes": []M{
				{"offset": 13, "state": "checked", "source": "text"},
				{"offset": 18, "state": "unchecked", "source": "text"},
			},
		},
	}
	img := scanFixture("checked", "unchecked")
	img["blob"] = "p1.png"
	img["hybrid_page"] = true
	img["native_segment_id"] = "s1"
	img["visual_trigger"] = "large_image"

	visualText := "合同编号：HT-2026\n☑已巡检 ☐未巡检\nTraining delivered\n（加盖合同专用章）\n| 项目 | 结论 |\n| 防火墙 | 合格 |"
	doc := M{
		"name":            "hybrid-raster.pdf",
		"pages":           1,
		"status":          "parsed_with_warning",
		"warnings":        []string{"第 1 页需要视觉模型或 OCR 识读"},
		"segments":        []M{nativeSeg},
		"images":          []M{img},
		"checkbox_review": M{"version": 1, "checked": 1, "unchecked": 1, "unknown": 0},
	}
	runHybridVision(t, doc, scanAnswer(visualText, "已巡检", "未巡检"))

	segs := maps(doc["segments"])
	if len(segs) != 2 {
		t.Fatalf("expected native + supplement segment, got %d: %v", len(segs), segs)
	}
	if str(segs[0], "text") != nativeText {
		t.Fatalf("native segment mutated: %q", str(segs[0], "text"))
	}
	vis := segs[1]
	visText := str(vis, "text")
	if strings.Contains(visText, "合同编号：HT-2026") {
		t.Fatalf("duplicated native header was not pruned: %q", visText)
	}
	for _, keep := range []string{"Training delivered", "（加盖合同专用章）", "| 项目 | 结论 |", "| 防火墙 | 合格 |"} {
		if !strings.Contains(visText, keep) {
			t.Fatalf("novel content or atomic table header lost (%q): %q", keep, visText)
		}
	}
	vMeta := object(vis["locator_meta"])
	if !flag(vMeta, "hybrid_page") || !flag(vMeta, "native_text_kept") || !flag(vMeta, "visual_deduped") || str(vMeta, "visual_dedup_mode") != "supplement_only" {
		t.Fatalf("unexpected visual metadata: %v", vMeta)
	}
	review := object(doc["checkbox_review"])
	if num(review, "checked", -1) != 1 || num(review, "unchecked", -1) != 1 || num(review, "unknown", -1) != 0 {
		t.Fatalf("checkbox_review double-counted: %v", review)
	}
}

func TestHybridPDFVectorOnlyCheckbox(t *testing.T) {
	nativeSeg := M{
		"id":            "s1",
		"text":          "现场验收记录",
		"locator_type":  "pdf_page",
		"locator_label": "第 1 页",
		"parse_source":  "native",
		"locator_meta":  M{"page": 1},
	}
	img := scanFixture("checked")
	img["blob"] = "p1.png"
	img["hybrid_page"] = true
	img["native_segment_id"] = "s1"
	img["visual_trigger"] = "vector_shape"

	doc := M{
		"name":            "vector-box.pdf",
		"pages":           1,
		"status":          "parsed_with_warning",
		"warnings":        []string{"第 1 页需要视觉模型或 OCR 识读"},
		"segments":        []M{nativeSeg},
		"images":          []M{img},
		"checkbox_review": M{"version": 1, "checked": 0, "unchecked": 0, "unknown": 0},
	}
	runHybridVision(t, doc, scanAnswer("现场验收记录\n☑同意", "同意"))

	segs := maps(doc["segments"])
	if len(segs) != 2 {
		t.Fatalf("expected 2 segments (native + vector box), got %d", len(segs))
	}
	vis := segs[1]
	if str(vis, "text") != "☑同意" {
		t.Fatalf("expected duplicate header pruned leaving vector checkbox, got %q", str(vis, "text"))
	}
	boxes := maps(object(vis["locator_meta"])["checkboxes"])
	if len(boxes) != 1 || flag(boxes[0], "deduped_native") || num(boxes[0], "offset", -1) != 0 || str(boxes[0], "state") != "checked" {
		t.Fatalf("vector checkbox metadata wrong: %v", boxes)
	}
	review := object(doc["checkbox_review"])
	if num(review, "checked", -1) != 1 || num(review, "unchecked", -1) != 0 || num(review, "unknown", -1) != 0 {
		t.Fatalf("vector checkbox not counted 1x: %v", review)
	}
}

func TestHybridPDFStateConflictFailClosed(t *testing.T) {
	nativeSeg := M{
		"id":            "s1",
		"text":          "审批意见\n☐同意 ☐不同意",
		"locator_type":  "pdf_page",
		"locator_label": "第 1 页",
		"parse_source":  "native",
		"locator_meta": M{
			"page": 1,
			"checkboxes": []M{
				{"offset": 5, "state": "unchecked", "source": "pdf_widget"},
				{"offset": 9, "state": "unchecked", "source": "pdf_widget"},
			},
		},
	}
	img := scanFixture("checked", "unchecked")
	img["blob"] = "p1.png"
	img["hybrid_page"] = true
	img["native_segment_id"] = "s1"
	img["visual_trigger"] = "ink_annot"

	doc := M{
		"name":            "conflict.pdf",
		"pages":           1,
		"status":          "parsed_with_warning",
		"warnings":        []string{"第 1 页需要视觉模型或 OCR 识读"},
		"segments":        []M{nativeSeg},
		"images":          []M{img},
		"checkbox_review": M{"version": 1, "checked": 0, "unchecked": 2, "unknown": 0},
	}
	runHybridVision(t, doc, scanAnswer("审批意见\n☑同意 ☐不同意", "同意", "不同意"))

	segs := maps(doc["segments"])
	if len(segs) != 2 {
		t.Fatalf("conflicting visual segment must never be suppressed: %v", segs)
	}
	vis := segs[1]
	vMeta := object(vis["locator_meta"])
	if !flag(vMeta, "checkbox_pending") {
		t.Fatalf("expected checkbox_pending on conflict: %v", vMeta)
	}
	if str(vis, "text") != unknownSelection+"同意 ☐不同意" {
		t.Fatalf("unexpected conflict rewritten text: %q", str(vis, "text"))
	}
	boxes := maps(vMeta["checkboxes"])
	if len(boxes) != 2 {
		t.Fatalf("expected 2 boxes on conflict line, got %v", boxes)
	}
	if str(boxes[0], "state") != "unknown" || flag(boxes[0], "deduped_native") || str(boxes[0], "review_id") == "" || str(boxes[0], "reason") != hybridConflictReason {
		t.Fatalf("conflicting box not fail-closed: %v", boxes[0])
	}
	if str(boxes[1], "state") != "unchecked" || !flag(boxes[1], "deduped_native") {
		t.Fatalf("agreeing sibling box should be deduped_native: %v", boxes[1])
	}
	if !verifyMarksAlignment(str(vis, "text"), boxes) {
		t.Fatalf("offsets misaligned after conflict rewrite: %q %v", str(vis, "text"), boxes)
	}
	warnings := strings.Join(stringsOf(doc["warnings"]), "\n")
	wantWarn := "第 1 页复选框待核（识读）：原件视觉与原生表单勾选状态不一致，请核对原件。"
	if !strings.Contains(warnings, wantWarn) {
		t.Fatalf("missing conflict warning %q in %q", wantWarn, warnings)
	}
	if selectionState(doc) != "pending" {
		t.Fatalf("expected selectionState pending, got %q", selectionState(doc))
	}
	review := object(doc["checkbox_review"])
	if num(review, "unchecked", -1) != 2 || num(review, "unknown", -1) != 1 || num(review, "pending_items", -1) != 1 {
		t.Fatalf("unexpected conflict counts: %v", review)
	}
}

func TestHybridPDFVisualFailedPartialCaseC(t *testing.T) {
	nativeSeg := M{
		"id":            "s1",
		"text":          "原生页眉",
		"locator_type":  "pdf_page",
		"locator_label": "第 1 页",
		"parse_source":  "native",
		"locator_meta":  M{"page": 1},
	}
	img := scanFixture("checked")
	img["blob"] = "p1.png"
	img["hybrid_page"] = true
	img["native_segment_id"] = "s1"

	doc := M{
		"name":            "failed-vis.pdf",
		"pages":           1,
		"status":          "parsed_with_warning",
		"warnings":        []string{"第 1 页需要视觉模型或 OCR 识读"},
		"segments":        []M{nativeSeg},
		"images":          []M{img},
		"checkbox_review": M{"version": 1, "checked": 0, "unchecked": 0, "unknown": 0},
	}
	runHybridVision(t, doc, M{"status": "unreadable", "text": "", "checkboxes": []any{}})

	segs := maps(doc["segments"])
	if len(segs) != 1 {
		t.Fatalf("expected only native segment on unreadable visual, got %d", len(segs))
	}
	nMeta := object(segs[0]["locator_meta"])
	if !flag(nMeta, "hybrid_page") || !flag(nMeta, "native_text_kept") || flag(nMeta, "visual_deduped") {
		t.Fatalf("Case C native meta wrong: %v", nMeta)
	}
	if len(maps(doc["scan_gaps"])) != 1 || len(stringsOf(doc["warnings"])) == 0 || selectionState(doc) != "pending" {
		t.Fatalf("Case C dropped scan_gaps or warnings: %v", doc)
	}
}

func TestHybridPDFLegacyUpgradeAndEvidencePreservation(t *testing.T) {
	nativeSeg := M{
		"id":            "s1",
		"text":          "巡检单\n数量 128\n☑正常 ☐异常",
		"locator_type":  "pdf_page",
		"locator_label": "第 1 页",
		"parse_source":  "native",
		"locator_meta": M{
			"page": 1,
			"checkboxes": []M{
				{"offset": 11, "state": "checked", "source": "text"},
				{"offset": 15, "state": "unchecked", "source": "text"},
			},
		},
	}
	img := scanFixture("checked", "unchecked")
	var tr transcription
	if err := tr.validateVision(pack(scanAnswer("巡检单\n数量 128\n☑正常 ☐异常", "正常", "异常")), img); err != nil {
		t.Fatal(err)
	}
	oldVLM := tr.segment(img)
	old := M{"status": "parsed", "segments": []M{unpack(pack(nativeSeg)), oldVLM}, "checkbox_review": M{"version": 1}}

	// Case 1: Clean upgrade from legacy 2-segment to deduped 1-segment.
	dedupNative := unpack(pack(nativeSeg))
	object(dedupNative["locator_meta"])["hybrid_page"] = true
	object(dedupNative["locator_meta"])["native_text_kept"] = true
	object(dedupNative["locator_meta"])["visual_deduped"] = true
	next1 := M{"status": "parsed", "segments": []M{dedupNative}, "checkbox_review": M{"version": 1}}
	if losesScanEvidence(old, next1) {
		t.Fatal("losesScanEvidence blocked valid upgrade from 2-segment hybrid snapshot to deduped 1-segment")
	}

	// Case 2: Old snapshot had raster-only text -> dropping it MUST be blocked!
	oldWithRaster := unpack(pack(old))
	maps(oldWithRaster["segments"])[1]["text"] = "巡检单\n数量 128\n☑正常 ☐异常\n手写补充意见"
	if !losesScanEvidence(oldWithRaster, next1) {
		t.Fatal("losesScanEvidence allowed dropping raster-only text during hybrid upgrade")
	}

	// Case 3: Novel raster supplement kept -> upgrade allowed!
	visSup := M{
		"id":            "image-1",
		"text":          "手写补充意见",
		"locator_type":  "vlm_page",
		"locator_label": "第 1 页",
		"parse_source":  "vlm",
		"locator_meta":  M{"page": 1, "hybrid_page": true, "native_text_kept": true, "visual_deduped": true, "visual_dedup_mode": "supplement_only"},
	}
	next2 := M{"status": "parsed", "segments": []M{unpack(pack(dedupNative)), visSup}, "checkbox_review": M{"version": 1}}
	if losesScanEvidence(oldWithRaster, next2) {
		t.Fatal("losesScanEvidence blocked valid upgrade when raster supplement was preserved")
	}

	// Case 4: Manual confirmation on old VLM segment -> MUST be blocked!
	oldManual := unpack(pack(old))
	maps(object(maps(oldManual["segments"])[1]["locator_meta"])["checkboxes"])[0]["decision"] = M{"state": "checked"}
	if !losesScanEvidence(oldManual, next1) {
		t.Fatal("losesScanEvidence allowed dropping manual confirmation during hybrid upgrade")
	}

	// Case 5: Checkbox state flipped in native -> MUST be blocked!
	flippedNative := unpack(pack(dedupNative))
	maps(object(flippedNative["locator_meta"])["checkboxes"])[0]["state"] = "unchecked"
	if !losesScanEvidence(old, M{"status": "parsed", "segments": []M{flippedNative}}) {
		t.Fatal("losesScanEvidence allowed flipped checkbox state during hybrid upgrade")
	}
}

func TestHybridPDFMergeScanPageDedup(t *testing.T) {
	nativeSeg := M{
		"id":            "s1",
		"text":          "巡检页\n☑通过 ☐不通过",
		"locator_type":  "pdf_page",
		"locator_label": "第 1 页",
		"parse_source":  "native",
		"locator_meta": M{
			"page": 1,
			"checkboxes": []M{
				{"offset": 4, "state": "checked", "source": "text"},
				{"offset": 8, "state": "unchecked", "source": "text"},
			},
		},
	}
	parsed := M{
		"pages":           1,
		"status":          "parsed_with_warning",
		"warnings":        []string{"第 1 页扫描内容待人工复核：未取得可核验的识读结果"},
		"segments":        []M{nativeSeg},
		"checkbox_review": M{"version": 1, "checked": 1, "unchecked": 1, "unknown": 0},
	}
	img := scanFixture("checked", "unchecked")
	var tr transcription
	if err := tr.validateVision(pack(scanAnswer("巡检页\n☑通过 ☐不通过", "通过", "不通过")), img); err != nil {
		t.Fatal(err)
	}
	mergeScanPage(parsed, 1, tr.segment(img))

	segs := maps(parsed["segments"])
	if len(segs) != 1 || !flag(object(segs[0]["locator_meta"]), "visual_deduped") {
		t.Fatalf("mergeScanPage re-introduced duplicate segment on hybrid page: %v", segs)
	}
	review := object(parsed["checkbox_review"])
	if num(review, "checked", -1) != 1 || num(review, "unchecked", -1) != 1 || num(review, "unknown", -1) != 0 {
		t.Fatalf("mergeScanPage double-counted checkboxes: %v", review)
	}

	// Retry introducing a conflict must stay fail-closed!
	conflictDoc := unpack(pack(parsed))
	var conflictTr transcription
	imgConflict := scanFixture("unchecked", "unchecked")
	if err := conflictTr.validateVision(pack(scanAnswer("巡检页\n☐通过 ☐不通过", "通过", "不通过")), imgConflict); err != nil {
		t.Fatal(err)
	}
	mergeScanPage(conflictDoc, 1, conflictTr.segment(imgConflict))
	if selectionState(conflictDoc) != "pending" || len(maps(conflictDoc["segments"])) != 2 {
		t.Fatalf("mergeScanPage failed to flag native/visual conflict: %v", conflictDoc)
	}
}

func TestHybridPDFOffsetFallbackKeepsDedupedFlags(t *testing.T) {
	nativeSeg := M{
		"id":            "s1",
		"text":          "页眉\n☑正常",
		"locator_type":  "pdf_page",
		"locator_label": "第 1 页",
		"parse_source":  "native",
		"locator_meta":  M{"page": 1, "checkboxes": []M{{"offset": 3, "state": "checked", "source": "text"}}},
	}
	// Intentionally corrupted offset on a visual box so offset alignment verification fails.
	tr := transcription{
		text:     "页眉\n☑正常\n新增正文 ☐其他",
		source:   "vlm",
		complete: true,
		boxes: []M{
			{"offset": 3, "state": "checked", "label": "正常", "side": "after"},
			{"offset": 999, "state": "unchecked", "label": "其他", "side": "after"},
		},
	}
	res := reconcileHybridTranscription([]M{nativeSeg}, 1, nil, &tr)
	if !res.isHybrid || res.suppressVisual || res.mode != "unmerged" || !res.visualDeduped {
		t.Fatalf("expected safe unmerged fallback with deduped_native preserved: %+v", res)
	}
	if tr.text != "页眉\n☑正常\n新增正文 ☐其他" || !flag(tr.boxes[0], "deduped_native") || flag(tr.boxes[1], "deduped_native") {
		t.Fatalf("fallback mutated text or lost deduped_native flag: %q %v", tr.text, tr.boxes)
	}
}
