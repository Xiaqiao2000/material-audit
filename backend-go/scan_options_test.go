package main

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"unicode/utf8"
)

func scanFixture(states ...string) M {
	var cs []M
	for i, state := range states {
		x := 0.1 + float64(i)*0.16
		cs = append(cs, M{"tier": "strong", "bbox": []any{x, 0.4, x + .06, 0.46}, "state": state, "source": "frame"})
	}
	return M{"page": 1, "detector_version": 2, "check_selections": true, "min_checkboxes": len(cs), "candidates": cs}
}

func scanAnswer(text string, labels ...string) M {
	list := []any{}
	spans := selectionMark.FindAllStringIndex(text, -1)
	for i, label := range labels {
		state := "unknown"
		if i < len(spans) {
			state = scanState(text[spans[i][0]:spans[i][1]])
		}
		list = append(list, M{"index": i + 1, "state": state, "label": label})
	}
	return M{"status": "readable", "text": text, "checkboxes": list}
}

func TestScanCaptions(t *testing.T) {
	for _, tc := range []struct {
		text   string
		labels []string
		side   string
	}{
		{"📝 是 ☐ 否 ☑", []string{"是", "否"}, "before"},
		{"☐是 ☑否", []string{"是", "否"}, "after"},
		{"|项目|是|否|\n|甲|☐|☑|\n|乙|☐|☑|", []string{"是", "否", "是", "否"}, "column"},
		{"对象\t是\t否\n甲\t☐\t☑", []string{"是", "否"}, "column"},
		{"甲 ☐正常 ☑异常\n乙 ☐正常 ☑异常", []string{"正常", "异常", "正常", "异常"}, "after"},
		{"是 ☐ 否 ☑", []string{"否", "否"}, ""},
		{"☐是 ☑否", []string{"是", "是"}, ""},
		{"项目 | 是 | 否\n甲 | ☐ | ☑", []string{"否", "是"}, ""},
		{"项目\t是\t否\n甲\t☐\t☑", []string{"甲", "否"}, ""},
	} {
		result := scanAnswer(tc.text, tc.labels...)
		page := scanFixture("unchecked", "checked", "unchecked", "checked")
		page["candidates"] = maps(page["candidates"])[:len(tc.labels)]
		page["min_checkboxes"] = len(tc.labels)
		boxes, reason := visionSelections(tc.text, result, page)
		_, newReason, _ := reconcileScan(tc.text, result, page)
		if (reason == "") != (tc.side != "") || (newReason == "") != (tc.side != "") {
			t.Error(tc.text, tc.labels, reason, newReason)
		}
		for _, b := range boxes {
			if str(b, "side") != tc.side {
				t.Error(tc.text, b)
			}
			if tc.side == "column" && str(b, "row") == "" {
				t.Error("lost row")
			}
		}
	}
	if selectionQuote("是 ☐ 否 ☑", "否") || selectionQuote("是 ☐ 否 ☑", "☐ 否") || !selectionQuote("是 ☐ 否 ☑", "否 ☑") {
		t.Fatal("caption before mark was separated")
	}
	text := []rune(strings.Repeat("x", 796) + " 是 ☐ 否 ☑")
	if selectionBoundary(text, 0, 799) != 797 {
		t.Fatal("split caption and mark")
	}
}

func TestScanV2ConflictsRetainValidSiblings(t *testing.T) {
	img := scanFixture("unchecked", "checked")
	for _, tc := range []string{"inventory", "extra", "wrong", "position", "state", "truncated", "partial", "weak"} {
		t.Run(tc, func(t *testing.T) {
			page := unpack(pack(img))
			answer := scanAnswer("🧾 ☐正常 ☑异常", "正常", "异常")
			entry := maps(answer["checkboxes"])[0]
			switch tc {
			case "inventory":
				delete(answer, "checkboxes")
			case "extra":
				answer["checkboxes"] = append(answer["checkboxes"].([]any), M{"label": "额外"})
			case "wrong":
				entry["label"] = "错误"
			case "position":
				entry["bbox"] = []any{.161, .40, .165, .46}
				entry["state"] = "checked"
			case "state":
				entry["state"] = "checked"
			case "truncated":
				page["detector_truncated"] = true
			case "partial":
				answer["status"] = "partial"
				entry["state"] = "checked"
			case "weak":
				maps(page["candidates"])[0]["tier"] = "weak"
			}
			var tr transcription
			if tr.validateVision(pack(answer), page) == nil || tr.complete || !tr.pending {
				t.Fatal("accepted conflict")
			}
			if tc != "inventory" && (!strings.HasSuffix(tr.text, "☑异常") || str(tr.boxes[1], "state") != "checked" || num(tr.boxes[1], "offset", -1) != utf8.RuneCountInString(strings.Split(tr.text, "☑")[0])) {
				t.Fatal("sibling lost", tr)
			}
			if tc == "partial" && !tr.partial {
				t.Fatal("text warning lost")
			}
			if tc == "position" && tr.boxes[0]["review_id"] != nil {
				t.Fatal("mismatched position is writable")
			}
		})
	}
	for _, tc := range []struct {
		page M
		text string
	}{
		{scanFixture("checked"), "巡检正常"}, {scanFixture(), "请勾选 是否正常"}, {scanFixture(), "☑正常"}, {scanFixture(), "☐单选"},
	} {
		var out transcription
		if out.validateVision(pack(scanAnswer(tc.text)), tc.page) == nil || !out.pending {
			t.Fatal("empty inventory cleared a gap", tc)
		}
	}
}

func TestScanCropMergeAndLimits(t *testing.T) {
	img := scanFixture("unchecked", "checked")
	answer := scanAnswer("☐正常 ☑异常", "正常", "异常")
	var local transcription
	if err := local.validateVision(pack(answer), M{"check_selections": true}); err != nil {
		t.Fatal(err)
	}
	for _, row := range []struct{ input, output string }{
		{"📝（正常/异常）", "📝（☐正常/☑异常）"}, {"不正常/异常", ""}, {"正常异常", ""}, {"异常/正常", ""}, {"正常/异常/异常", ""},
	} {
		tr := transcription{source: "vlm", text: row.input, pending: true}
		if tr.mergeCrop(local, maps(img["candidates"]), 0, 2) != (row.output != "") || (row.output != "" && (tr.text != row.output || !tr.complete)) || (row.output == "" && tr.text != row.input) {
			t.Fatal(row, tr)
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewGray(image.Rect(0, 0, 200, 320))); err != nil {
		t.Fatal(err)
	}
	var hits atomic.Int32
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if bytes.Contains(func() []byte { raw, _ := io.ReadAll(r.Body); return raw }(), []byte(`"stream":true`)) {
			t.Error("vision streamed")
		}
		io.WriteString(w, pack(M{"choices": []M{{"message": M{"content": pack(answer)}, "finish_reason": "stop"}}}))
	}))
	defer gateway.Close()
	s := &Server{}
	budget := documentCropBudget
	model := M{"url": gateway.URL, "max_retries": 3}
	var tr transcription
	tr.validateVision(pack(scanAnswer("📝巡检\n"+unknownSelection+"正常 ☑异常", "正常", "异常")), img)
	s.refineScan(context.Background(), "o", model, b.Bytes(), img, &tr, &budget)
	if !tr.complete || tr.text != "📝巡检\n☐正常 ☑异常" || hits.Load() != 1 || str(tr.boxes[1], "source") != "vision" {
		t.Fatal(tr)
	}
	bad := scanFixture("checked", "checked", "checked", "checked")
	for i, c := range maps(bad["candidates"]) {
		y := .1 + float64(i)*.22
		c["bbox"] = []any{.1, y, .16, y + .06}
	}
	for n := 0; n < 9; n++ {
		before := hits.Load()
		broken := transcription{text: "正文", source: "vlm", pending: true, gap: "原件位置与正文选项未能逐一对应"}
		s.refineScan(context.Background(), "o", model, b.Bytes(), bad, &broken, &budget)
		if hits.Load()-before > pageCropBudget || !broken.pending || broken.text != "正文" {
			t.Fatal("crop failure lost page or exceeded page budget")
		}
	}
	if hits.Load() != documentCropBudget || budget != 0 {
		t.Fatal("wrong crop budget", hits.Load(), budget)
	}
}

func TestScanLegacyRecountAndBlankProtection(t *testing.T) {
	seg := M{"parse_source": "vlm", "text": "📝 文字", "locator_meta": M{"page": 1, "min_checkboxes": 18, "checkbox_pending": true}}
	old := M{"checkbox_review": M{"version": 1}, "pages": 3, "segments": []M{seg}, "warnings": []string{scanWarning(1, "检测到至少 18 个疑似框，只定位到 0 个"), "第 2 页扫描内容待人工复核", "第 3 页扫描内容待人工复核"}}
	img := scanFixture()
	tr, ok := recoverLegacyScan(old, seg, img)
	if !ok || !tr.complete || tr.text != seg["text"] {
		t.Fatal("old false floor retained")
	}
	if _, ok := recoverLegacyScan(old, seg, scanFixture("checked")); ok {
		t.Fatal("new shape ignored")
	}
	old["warnings"] = []string{scanWarning(1, "未返回复选框清单"), "第 2 页扫描内容待人工复核", "第 3 页扫描内容待人工复核"}
	if _, ok := recoverLegacyScan(old, seg, img); ok {
		t.Fatal("missing list counted as empty")
	}
	seg["text"] = "📝（" + unknownSelection + "是/" + unknownSelection + "否）"
	tr, ok = recoverLegacyScan(old, seg, scanFixture("checked", "unchecked"))
	if !ok || tr.complete || !tr.pending || len(tr.boxes) != 2 || str(tr.boxes[1], "label") != "否" || tr.text != seg["text"] {
		t.Fatal("failed to locate legacy options", tr)
	}
	gap := scanFixture("checked")
	gap["page"] = 2
	old["scan_gaps"] = []M{gap}
	if !slices.Equal(blankCandidates(old), []int{3}) || !losesScanEvidence(old, M{"segments": []M{seg}}) {
		t.Fatal("empty page hid evidence")
	}
	manual := M{"locator_meta": M{"checkboxes": []M{{"label": "已核", "state": "checked", "decision": M{"state": "checked"}}}}}
	if retainsOptions(manual, manual) || retainsOptions(tr.segment(img), M{}) {
		t.Fatal("lost existing evidence")
	}
}

func TestUnresolvedOptionCannotProvePass(t *testing.T) {
	p := passage{file: M{"id": "f"}, text: unknownSelection + "正常", seg: M{"locator_meta": M{"checkbox_pending": true}}}
	result := checkedModelFinding(M{"id": "p"}, []passage{p}, false, pack(M{"point_id": "p", "verdict": "pass", "reason": "误判", "citations": []int{1}}))
	if str(result, "verdict") != "doubt" {
		t.Fatal(result)
	}
	if selectionState(M{"checkbox_review": M{"version": 1, "pending_items": 1}}) != "pending" {
		t.Fatal("pending item bypass")
	}
}

func TestMissedShapeNeedsIndependentConfirmation(t *testing.T) {
	answer := scanAnswer("☑现场核对", "现场核对")
	maps(answer["checkboxes"])[0]["bbox"] = []any{.4, .5, .47, .57}
	var tr transcription
	if tr.validateVision(pack(answer), scanFixture()) == nil || !tr.pending || str(tr.boxes[0], "review_id") == "" || str(tr.boxes[0], "state") != "unknown" {
		t.Fatal("model-only location must be confirmable but pending")
	}
	duplicate := scanAnswer("☑是 ☐否", "是", "否")
	for _, b := range maps(duplicate["checkboxes"]) {
		b["bbox"] = []any{.4, .5, .47, .57}
	}
	boxes, reason, _ := reconcileScan(str(duplicate, "text"), duplicate, scanFixture())
	if reason == "" || boxes[0]["review_id"] != nil {
		t.Fatal("reused position")
	}
}

func TestManualSelectionPreservesPartialScan(t *testing.T) {
	partial := "第 1 页扫描内容待人工复核：部分文字未能识读。"
	issue := scanWarning(1, "一项不清楚")
	parsed := M{"checkbox_review": M{"version": 1}, "warnings": []string{issue, partial}, "pages": 1}
	updateSelectionWarning(parsed, 1, "")
	if !slices.Equal(stringsOf(parsed["warnings"]), []string{partial}) || str(parsed, "status") != "parsed_with_warning" {
		t.Fatal("unrelated warning lost")
	}
}

func TestMissingInventoryCannotSupportScoreOrFinding(t *testing.T) {
	pending := passage{file: M{"id": "d"}, text: "正常 异常", seg: M{"locator_meta": M{"checkbox_pending": true, "inventory_gap": missingInventory}}}
	clean := passage{file: M{"id": "s"}, text: "汇总记录"}
	sources := []passage{pending, clean}
	r := checkedModelFinding(M{"id": "p"}, sources, false, pack(M{"point_id": "p", "verdict": "pass", "reason": "误判", "citations": []int{1, 2}}))
	if str(r, "verdict") != "doubt" {
		t.Fatal(r)
	}
	reply := M{"results": []M{{"cell": "R2C2", "judgment": "support", "reason": "合成", "sources": []int{1, 2}}}}
	got, err := checkedJudgments(reply, []M{{"cell": "R2C2"}}, sources, nil)
	if err != nil || len(got) != 1 || got[0].Judgment != "uncertain" || len(got[0].Sources) != 2 {
		t.Fatal(err, got)
	}
	maps(reply["results"])[0]["sources"] = []int{2}
	got, err = checkedJudgments(reply, []M{{"cell": "R2C2"}}, sources, nil)
	if err != nil || got[0].Judgment != "support" {
		t.Fatal("independent evidence lost", err)
	}
}

func TestScanEmbeddedImageMintsReviewIDAndKeepsNoPage(t *testing.T) {
	img := scanFixture("unknown", "checked")
	img["page"] = 1
	img["figure_index"] = 1
	img["media_part"] = "word/media/image1.png"
	img["locator_label"] = "嵌入图片 1"
	answer := scanAnswer("📝 巡检\n"+unknownSelection+"OK ☑Error", "OK", "Error")
	var tr transcription
	if err := tr.validateVision(pack(answer), img); err == nil || tr.complete || !tr.pending {
		t.Fatalf("expected pending transcription for uncertain embedded image: %+v", tr)
	}
	if str(tr.boxes[0], "review_id") == "" {
		t.Fatalf("embedded image uncertain box must mint review_id: %v", tr.boxes[0])
	}
	seg := tr.segment(img)
	meta := object(seg["locator_meta"])
	if _, hasPage := meta["page"]; hasPage {
		t.Fatalf("embedded image segment must NEVER store meta.page: %v", meta)
	}
	if num(meta, "figure_index", 0) != 1 || str(meta, "media_part") != "word/media/image1.png" || str(seg, "locator_label") != "嵌入图片 1" {
		t.Fatalf("embedded image metadata missing figure_index/media_part: %v", seg)
	}
}

func TestScanEmbeddedImageSelectionWarningZeroPageStrings(t *testing.T) {
	partial := "嵌入图片 1扫描内容待人工复核：部分文字未能识读。"
	gapWarn := "嵌入图片 2无法解码（EMF 矢量图暂不支持离线直接识读），请核对原件。"
	issue := "嵌入图片 1复选框待核（识读）：勾选状态无法辨认，请核对原件。"
	parsed := M{
		"checkbox_review": M{"version": 1},
		"warnings":        []string{issue, partial, gapWarn},
		"image_gaps":      []M{{"figure_index": 2, "locator_label": "嵌入图片 2", "format": "emf"}},
		"segments": []M{{
			"locator_label": "嵌入图片 1",
			"parse_source":  "vlm",
			"text":          unknownSelection + "OK",
			"locator_meta":  M{"figure_index": 1, "checkbox_pending": true, "checkboxes": []M{{"offset": 0, "state": "unknown", "review_id": "rev1", "label": "OK"}}},
		}},
	}
	updateEmbeddedSelectionWarning(parsed, "嵌入图片 1", "勾选状态无法辨认")
	for _, w := range stringsOf(parsed["warnings"]) {
		if strings.Contains(w, "第 ") || strings.Contains(w, " 页") {
			t.Fatalf("embedded image warning leaked page locator: %q", w)
		}
	}
	review := object(parsed["checkbox_review"])
	if !slices.Equal(selectionPageNumbers(review["pending_figures"]), []int{1}) || len(selectionPageNumbers(review["pending_pages"])) != 0 {
		t.Fatalf("unexpected pending_figures/pending_pages: %v", review)
	}
	// Resolve figure 1 checkbox: clears only figure 1 checkbox warning, preserves partial & image_gap.
	delete(object(maps(parsed["segments"])[0]["locator_meta"]), "checkbox_pending")
	maps(object(maps(parsed["segments"])[0]["locator_meta"])["checkboxes"])[0]["state"] = "unchecked"
	updateEmbeddedSelectionWarning(parsed, "嵌入图片 1", "")
	if !slices.Equal(stringsOf(parsed["warnings"]), []string{partial, gapWarn}) || str(parsed, "status") != "parsed_with_warning" {
		t.Fatalf("unrelated warnings or image_gaps status lost: %v %v", parsed["warnings"], parsed["status"])
	}
	if _, hasPendingFig := object(parsed["checkbox_review"])["pending_figures"]; hasPendingFig {
		t.Fatalf("pending_figures should be cleared when no embedded checkboxes remain pending: %v", parsed["checkbox_review"])
	}
}
