package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCheckboxVisualInventory(t *testing.T) {
	page := M{"min_checkboxes": 2}
	text := "设备甲 ☐正常 ☑异常"
	a := M{"index": 1, "state": "unchecked", "label": "正常"}
	b := M{"index": 2, "state": "checked", "label": "异常"}
	valid := M{"checkboxes": []any{a, b}}
	marks, issue := visionSelections(text, valid, page)
	if issue != "" || len(marks) != 2 || num(marks[0], "offset", -1) != 4 || num(marks[1], "offset", -1) != 8 {
		t.Fatal(issue, marks)
	}
	for _, result := range []M{nil, {"checkboxes": nil}, {"checkboxes": []any{}}, {"checkboxes": []any{a}},
		{"checkboxes": []any{a, a}}, {"checkboxes": []any{b, a}}, {"checkboxes": []any{a, b, b}},
		{"checkboxes": []any{a, M{"index": 2, "state": "unchecked", "label": "异常"}}},
		{"checkboxes": []any{a, M{"index": 2, "state": "checked", "label": "其他"}}},
		{"checkboxes": []any{a, M{"index": 2, "state": "checked", "label": ""}}}} {
		if _, reason := visionSelections(text, result, page); reason == "" {
			t.Fatal("bad inventory accepted", result)
		}
	}
	if _, reason := visionSelections("正常 异常", M{"checkboxes": []any{}}, page); reason == "" {
		t.Fatal("lost both boxes")
	}
	if _, reason := visionSelections("无表单页面", M{"checkboxes": []any{}}, M{}); reason != "" {
		t.Fatal(reason)
	}
	unknown := M{"checkboxes": []any{a, M{"index": 2, "state": "unknown", "label": "异常"}}}
	if refs, reason := visionSelections("☐正常 【复选框待核】异常", unknown, page); reason == "" || len(refs) != 2 {
		t.Fatal("unknown state counted as verified")
	}
}

func TestCheckboxOCRCannotClearUnresolved(t *testing.T) {
	tmp := t.TempDir()
	if err := os.WriteFile(filepath.Join(tmp, "p.png"), []byte("fixture data"), 0600); err != nil {
		t.Fatal(err)
	}
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("{\"text\":\"已执行 未执行\"}"))
	}))
	defer endpoint.Close()
	t.Setenv("AUDIT_LOCAL_OCR", "0")
	t.Setenv("AUDIT_OCR_URL", endpoint.URL)
	doc := M{"checkbox_review": M{"version": 1}, "status": "parsed_with_warning", "images": []M{{"page": 2, "blob": "p.png", "check_selections": true, "min_checkboxes": 2}},
		"warnings": []string{"第 2 页需要视觉模型或 OCR 识读"}}
	(&Server{}).vision(context.Background(), "", tmp, doc, nil, nil)
	if selectionState(doc) != "pending" || str(doc, "status") != "parsed_with_warning" || !retryablePage(doc, 2) || len(blankCandidates(doc)) > 0 {
		t.Fatal(doc)
	}
	if segs := maps(doc["segments"]); len(segs) != 1 || str(segs[0], "text") != "已执行 未执行" || !flag(object(segs[0]["locator_meta"]), "checkbox_pending") {
		t.Fatal("OCR text or warning lost")
	}
	native := "第 2 页复选框待核（1 处），原始表单字段冲突"
	doc["warnings"] = append(stringsOf(doc["warnings"]), native)
	mergeScanPage(doc, 2, transcription{text: "☑已执行 ☐未执行", source: "vlm", boxes: []M{{"state": "checked"}, {"state": "unchecked"}}}.segment(M{"page": 2}))
	if warnings := stringsOf(doc["warnings"]); len(warnings) != 1 || warnings[0] != native || selectionState(doc) != "pending" {
		t.Fatal("native unresolved field cleared after vision retry")
	}
}

func TestCheckboxReceiptAndCitation(t *testing.T) {
	p := passage{text: "☑已巡检 ☐未巡检", seg: M{"id": "s", "locator_meta": M{"checkboxes": []M{
		{"offset": 0, "state": "checked"}, {"offset": 5, "state": "unchecked"}}}}}
	b := readingBatch{id: "b", units: []readingUnit{{source: p}}}
	if !strings.Contains(b.prompt(), "selections") || selectionSequence(p) != "10" {
		t.Fatal("missing instruction")
	}
	for _, seq := range []string{"", "1", "01", "101", "11", "10"} {
		reply := M{"batch_id": "b", "reviews": []M{{"index": 1, "summary": "已填写", "quote": "☑已巡检", "selections": seq}}}
		if _, ok := b.validate(reply); ok != (seq == "10") {
			t.Fatal("receipt", seq, ok)
		}
	}
	p.text, p.start = "☐未巡检", 5
	if selectionSequence(p) != "0" {
		t.Fatal("slice should include only its own controls")
	}
	for _, quote := range []string{"未巡检", "☑未巡检", "☐未巡检"} {
		_, ok := indexedCitation(p, M{"quote": quote})
		if ok != (quote == "☐未巡检") {
			t.Fatal("unsupported quote approved", quote)
		}
	}
	if selectionQuote("☑正常 ☐异常 | ☑正常 ☐异常", "☑正常") {
		t.Fatal("ambiguous control was linked to the first row")
	}
}

func TestCheckboxLegacyReadAndProgress(t *testing.T) {
	old := M{"id": "f", "name": "表单.docx", "parse_status": "parsed", "parse_version_id": "original", "char_count": 9}
	frozen := M{"materials": []M{old}, "manual_review_files": []M{}, "summary": M{"pass": 1}}
	report := unpack(pack(frozen))
	coverage := M{"state": "complete", "reviewed_files": 1, "files": []M{{"id": "f", "status": "complete"}}}
	applySelectionCoverage(report, coverage)
	markReviewCoverage(report)
	if str(report, "checkbox_state") != "legacy" || !flag(object(report["summary"]), "manual_review_required") || num(coverage, "reviewed_files", -1) != 0 || str(coverage, "state") != "incomplete" {
		t.Fatal(report, coverage)
	}
	if old["warnings"] != nil || str(old, "parse_status") != "parsed" || num(object(report["summary"]), "pass", 0) != 1 {
		t.Fatal("mutated frozen original")
	}
	previous := Operation{Type: "audit", Status: "completed", Body: pack(M{"percent": 100, "total_files": 1,
		"reviewed_files": 1, "coverage_state": "complete", "rule_review_state": "complete"})}
	for _, out := range []M{progressView(previous), recordView(previous), (&Server{}).taskProgress(previous)} {
		if str(out, "coverage_state") != "incomplete" || str(out, "checkbox_state") != "legacy" || out["reviewed_files"] != nil {
			t.Fatal("pre-upgrade task still reports every file as checked", out)
		}
	}
	for _, typ := range []string{"audit", "retry", "reaudit", "doc_review", "upload", "reparse", contractRuleJob} {
		op := Operation{Type: typ, Status: "completed", Body: pack(M{"percent": 100, "coverage_state": "complete", "rule_review_state": "complete", "checkbox_state": "pending"})}
		if got := (&Server{}).taskProgress(op); num(got, "percent", 100) >= 100 || str(got, "checkbox_state") != "pending" {
			t.Fatal(typ, got)
		}
	}
	old["checkbox_review"] = M{"version": 1, "checked": 1, "unchecked": 1, "unknown": 0}
	if selectionState(old) != "complete" || fileNeedsManualReview(old) {
		t.Fatal("known unchecked state treated as missing")
	}
}

func TestCheckboxLabelBoundaries(t *testing.T) {
	for _, c := range []struct {
		line, quote string
		valid       bool
	}{
		{"执行 ☑未巡检 ☐已巡检", "巡检 ☐已巡检", false},
		{"执行 ☑未巡检 ☐已巡检", "☑未巡", false},
		{"执行 ☑未巡检 ☐已巡检", "☑", false},
		{"执行 ☑未巡检 ☐已巡检", "☑未巡检", true},
		{"执行 [x] 已巡检 [ ] 未巡检", "x] 已巡检", false},
		{"执行 [x] 已巡检 [ ] 未巡检", "[x] 已巡检", true},
		{"结果 ▢正常 🗹异常", "异常", false},
		{"日期[2026] 设备甲 设备甲", "设备甲", true},
	} {
		if selectionQuote(c.line, c.quote) != c.valid {
			t.Error("bad citation decision", c.quote)
		}
	}
	for _, text := range []string{"[x]已执行", "√完成", "▢结果", "🗹异常"} {
		if _, reason := visionSelections(text, M{"checkboxes": []any{}}, M{}); reason == "" {
			t.Error("missed noncanonical selection", text)
		}
	}
	if _, reason := visionSelections("☑异常", M{"checkboxes": []any{M{"index": 1, "state": "checked", "label": "异"}}}, M{}); reason == "" {
		t.Error("accepted a truncated caption")
	}
}

func TestCheckboxNativeInventory(t *testing.T) {
	counts := M{"version": 1, "checked": 1, "unchecked": 1, "unknown": 0}
	first := M{"offset": 2, "state": "checked"}
	second := M{"offset": 6, "state": "unchecked"}
	segment := M{"text": "📝 ☑正常 ☐异常 √25", "locator_meta": M{"checkboxes": []M{first, second}}}
	doc := M{"segments": []M{segment}, "checkbox_review": counts}
	if !nativeSelectionInventory(doc) {
		t.Fatal("Unicode offsets rejected")
	}
	for _, edit := range []func(){
		func() { second["offset"] = 5 },
		func() { second["offset"] = 6; second["state"] = "checked" },
		func() { second["state"] = "unchecked"; counts["checked"] = 2 },
		func() {
			counts["checked"] = 1
			counts["unchecked"] = 0
			segment["locator_meta"] = M{"checkboxes": []M{first}}
		},
	} {
		edit()
		if nativeSelectionInventory(doc) {
			t.Fatal("invalid native metadata accepted")
		}
	}
}

func TestCheckboxSplitAvoidsSeparatingCaption(t *testing.T) {
	for _, mark := range []string{"☑", "[x]", unknownSelection} {
		prefix := strings.Repeat("甲", 799)
		text := prefix + mark + "已巡检 ☐未巡检"
		meta := M{"checkboxes": []M{{"offset": 799, "state": "checked"}}}
		p := passage{seg: M{"text": text, "locator_meta": meta}, file: M{"id": "f"}, text: text}
		plan := planReading(evidenceSet{files: []M{p.file}, passages: []passage{p}}, M{})
		parts := plan[0].batches[0].units
		if len(parts) != 2 || parts[0].source.text != prefix || parts[1].source.start != 799 ||
			parts[0].source.text+parts[1].source.text != text || selectionSequence(parts[1].source) != "1" {
			t.Fatal("mark split or evidence dropped")
		}
	}
}

func TestCheckboxPendingAcrossReviewPaths(t *testing.T) {
	file := M{"id": "f", "name": "验收.docx", "parse_version_id": "ver", "parse_status": "parsed_with_warning", "char_count": 30, "checkbox_review": M{"version": 1, "unknown": 1}}
	files, items := batchApprovalSnapshot(M{"materials": []M{file}})
	if len(items) != 1 || str(files[0], "checkbox_state") != "pending" || !flag(items[0], "required") || !flag(items[0], "unverified") || !strings.Contains(str(items[0], "reason"), "复选框待核") {
		t.Fatal("unresolved file omitted from approval", items)
	}
	document := "☑未执行 ☐已执行"
	r := centerReport{Conclusion: "pass"}
	answer := M{"conclusion": "pass", "summary": "测试", "findings": []M{{"severity": "low", "issue": "测试", "quote": "已执行"}}, "suggestions": []string{}}
	if err := addCenterResult(&r, pack(answer), document); err != nil {
		t.Fatal(err)
	}
	r.finish(M{"segments": []M{{"text": document}}}, true)
	if r.Conclusion != "review" || r.Findings[0].Quote != "" || len(r.Warnings) != 1 {
		t.Fatal("unchecked caption accepted as a document citation")
	}
	for _, quote := range []string{"已执行", "☑已执行", "☐已执行"} {
		item := M{"title": "执行情况", "standard": "核对执行情况", "quote": quote, "relation": "new", "target": 0, "segment": 1}
		extracted, err := contractRows(pack(M{"items": []M{item}}), []passage{{text: document}}, nil)
		if err != nil || len(extracted) != 1 || flag(extracted[0], "verified") != (quote == "☐已执行") {
			t.Fatal("contract extraction accepted incomplete mark", quote, err)
		}
	}
}

func TestCheckboxPendingFiguresAndDedupedNativeCounts(t *testing.T) {
	parsed := M{
		"checkbox_review": M{"version": 1},
		"warnings":        []string{"嵌入图片 2复选框待核（识读）：勾选状态无法辨认，请核对原件。"},
		"segments": []M{
			{
				"locator_label": "第 1 页",
				"parse_source":  "native",
				"text":          "☑甲 ☐乙",
				"locator_meta": M{"page": 1, "checkboxes": []M{
					{"offset": 0, "state": "checked"},
					{"offset": 3, "state": "unchecked"},
				}},
			},
			{
				"locator_label": "第 1 页",
				"parse_source":  "vlm",
				"text":          "☑甲 ☐乙 【复选框待核】丙",
				"locator_meta": M{"page": 1, "checkboxes": []M{
					{"offset": 0, "state": "checked", "deduped_native": true},
					{"offset": 3, "state": "unchecked", "deduped_native": true},
					{"offset": 6, "state": "unknown", "deduped_native": true, "review_id": "rev-u"},
				}},
			},
			{
				"locator_label": "嵌入图片 1",
				"parse_source":  "vlm",
				"text":          unknownSelection + "同意",
				"locator_meta": M{"figure_index": 1, "checkbox_pending": true, "checkboxes": []M{
					{"offset": 0, "state": "unknown", "review_id": "rev-fig1"},
				}},
			},
		},
	}
	refreshSelections(parsed)
	review := object(parsed["checkbox_review"])
	// deduped_native checked/unchecked must be skipped, while unknown is STILL counted!
	if num(review, "checked", -1) != 1 || num(review, "unchecked", -1) != 1 || num(review, "unknown", -1) != 2 || num(review, "pending_items", -1) != 2 {
		t.Fatalf("unexpected deduped_native counts: %v", review)
	}
	figs := selectionPageNumbers(review["pending_figures"])
	if len(figs) != 2 || figs[0] != 1 || figs[1] != 2 {
		t.Fatalf("expected pending_figures=[1,2], got %v", review["pending_figures"])
	}
	if selectionState(M{"checkbox_review": M{"version": 1, "pending_figures": []int{1}}}) != "pending" {
		t.Fatal("pending_figures must keep selectionState pending")
	}
}

func TestMaterialImageGapsReadabilityManualReviewAndAutoSubmitGate(t *testing.T) {
	gap := M{
		"figure_index":  1,
		"locator_label": "嵌入图片 1",
		"media_part":    "word/media/image1.emf",
		"format":        "emf",
		"state":         "unknown",
		"reason_code":   "unsupported_vector_emf",
		"reason":        "EMF 矢量图暂不支持离线直接识读",
		"remediation":   "请下载原件核对，或在 Office 中将矢量图转为 PNG/JPG 或导出为 PDF 后重新上传解析。",
	}
	file := M{
		"id":               "f-emf",
		"name":             "矢量图.docx",
		"parse_version_id": "v1",
		"parse_status":     "parsed_with_warning",
		"char_count":       24,
		"warnings":         []string{"嵌入图片 1无法解码（EMF 矢量图暂不支持离线直接识读），请核对原件。"},
		"checkbox_review":  M{"version": 1, "checked": 0, "unchecked": 0, "unknown": 0},
		"image_gaps":       []M{gap},
	}
	r := readability(file)
	if str(r, "state") != "partial" || !strings.Contains(str(r, "reason"), "无法解码") {
		t.Fatalf("readability failed to populate reason for undecodable image: %v", r)
	}
	extLink := M{
		"id":           "f-ext",
		"name":         "外链.docx",
		"parse_status": "parsed_with_warning",
		"char_count":   10,
		"warnings":     []string{"嵌入图片 1为外链或引用缺失，未读取图片内容，请核对原件。"},
	}
	if !strings.Contains(str(readability(extLink), "reason"), "未读取图片内容") {
		t.Fatalf("readability failed to populate reason for external link warning: %v", readability(extLink))
	}
	if !fileNeedsManualReview(file) {
		t.Fatal("file with image_gaps must require manual review")
	}
	// Even without warnings, image_gaps alone requires manual review and blocks auto_submit.
	gapOnly := M{"id": "f-gap-only", "name": "矢量图.docx", "parse_status": "parsed", "char_count": 20, "checkbox_review": M{"version": 1}, "image_gaps": []M{gap}}
	if !fileNeedsManualReview(gapOnly) || !hasImageGaps(M{"materials": []M{gapOnly}}) || hasImageGaps(M{"materials": []M{{"id": "ok"}}}) {
		t.Fatal("image_gaps manual review or auto_submit guard failed")
	}
	_, items := batchApprovalSnapshot(M{"materials": []M{file}})
	if len(items) != 1 || str(items[0], "key") != "file:f-emf" || !flag(items[0], "required") {
		t.Fatalf("explicit approval snapshot missing required file item for image_gaps: %v", items)
	}
}

func TestCheckboxEmbeddedImageUnboundRegionsAndNoFabricatedImageGaps(t *testing.T) {
	parsed := M{
		"checkbox_review": M{"version": 1, "unknown": 0},
		"image_gaps":      []M{{"figure_index": 2, "locator_label": "嵌入图片 2", "format": "emf", "reason_code": "unsupported_vector_emf"}},
		"warnings":        []string{"嵌入图片 2无法解码（EMF 矢量图暂不支持离线直接识读），请核对原件。"},
		"scan_gaps": []M{{
			"locator_label": "嵌入图片 1",
			"figure_index":  1,
			"candidates":    []M{{"bbox": []any{0.1, 0.2, 0.2, 0.3}, "source": "frame", "tier": "strong", "state": "unknown"}},
		}},
	}
	regions := unboundRegions(parsed, "ver-1")
	if len(regions) != 1 {
		t.Fatalf("expected 1 embedded unbound region (and 0 fabricated from image_gaps), got %v", regions)
	}
	if num(regions[0], "page", -1) != 0 || num(regions[0], "figure_index", 0) != 1 || str(regions[0], "locator_label") != "嵌入图片 1" || !flag(regions[0], "can_preview") || flag(regions[0], "can_confirm") {
		t.Fatalf("unexpected embedded unbound region: %v", regions[0])
	}
	figs := selectionFigures(parsed)
	if len(figs) != 1 || figs[0] != 1 {
		t.Fatalf("image_gaps must not fabricate selectionFigures: %v", figs)
	}
}
