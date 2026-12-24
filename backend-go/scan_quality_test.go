package main

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestScanEmptyAliasesAreEvidence(t *testing.T) {
	for _, glyph := range []string{"☐", "□", "▢", "❑", "❒", "[ ]"} {
		t.Run(glyph, func(t *testing.T) {
			for _, line := range []string{"🧾 " + glyph + "同意 " + glyph + "拒绝", "同意 " + glyph + " 拒绝 " + glyph, "|项目|同意|拒绝|\n|申请|" + glyph + "|" + glyph + "|"} {
				answer := scanAnswer(line, "同意", "拒绝")
				for _, b := range maps(answer["checkboxes"]) {
					b["state"] = "unchecked"
				}
				for _, img := range []M{scanFixture("unchecked", "unchecked"), {"check_selections": true, "min_checkboxes": 2}} {
					var tr transcription
					if err := tr.validateVision(pack(answer), img); err != nil || !tr.complete || tr.pending || tr.text != line {
						t.Fatalf("clear empty marks rejected or changed: %v, %q", err, tr.text)
					}
					seg := tr.segment(img)
					if selectionSequence(passage{text: tr.text, seg: seg}) != "00" || !nativeSelectionInventory(M{"segments": []M{seg}, "checkbox_review": M{"version": 1, "checked": 0, "unchecked": 2, "unknown": 0}}) {
						t.Fatal("empty state or Unicode offsets lost")
					}
				}
			}
		})
	}
}

func TestOfficeDecorationRequiresBothContextAndExplicitEmptyInventory(t *testing.T) {
	for source, text := range map[string]string{
		"status_dot": "任务编号 | 状态\n日志 | 完成\n校验 | 完成",
		"chart_key":  "统计对比\n源端 128\n恢复端 128\n计量单位 份",
	} {
		for _, kind := range []string{"match", "no array", "partial", "pdf", "wrong cue", "glyph", "prompt", "other candidate", "strong", "truncated", "floor"} {
			t.Run(source+"/"+kind, func(t *testing.T) {
				img := scanFixture("unknown", "unknown")
				img["locator_label"], img["min_checkboxes"] = "嵌入图片 3", 0
				for _, c := range maps(img["candidates"]) {
					c["tier"], c["source"] = "weak", source
				}
				response := scanAnswer(text)
				switch kind {
				case "no array":
					delete(response, "checkboxes")
				case "partial":
					response["status"] = "partial"
				case "pdf":
					img["locator_label"] = "第 3 页"
				case "wrong cue":
					response["text"] = "普通记录"
				case "glyph":
					response["text"] = text + " □通过"
				case "prompt":
					response["text"] = text + " 请勾选"
				case "other candidate":
					maps(img["candidates"])[0]["source"] = "frame"
				case "strong":
					maps(img["candidates"])[0]["tier"] = "strong"
				case "truncated":
					img["detector_truncated"] = true
				case "floor":
					img["min_checkboxes"] = 1
				}
				var tr transcription
				err := tr.validateVision(pack(response), img)
				if (err == nil) != (kind == "match") || tr.complete != (kind == "match") || tr.pending == (kind == "match") {
					t.Fatalf("unexpected disposition %v %+v", err, tr)
				}
			})
		}
	}
}

func TestScanV2MismatchReasons(t *testing.T) {
	for _, tc := range []struct {
		code  string
		alter func(M, M)
	}{
		{"vision_checkbox_state", func(resp, img M) { maps(resp["checkboxes"])[0]["state"] = "checked" }},
		{"vision_checkbox_count", func(resp, img M) { resp["checkboxes"] = []any{} }},
		{"vision_checkbox_label", func(resp, img M) { maps(resp["checkboxes"])[0]["label"] = "不对应" }},
		{"vision_checkbox_location", func(resp, img M) { maps(resp["checkboxes"])[0]["bbox"] = []any{.8, .8, .9, .9} }},
		{"vision_checkbox_uncertain", func(resp, img M) { maps(img["candidates"])[0]["tier"] = "weak" }},
		{"vision_checkbox_state", func(resp, img M) { maps(img["candidates"])[0]["state"] = "checked" }},
		{"vision_checkboxes_missing", func(resp, img M) { delete(resp, "checkboxes") }},
	} {
		img := scanFixture("unchecked")
		response := scanAnswer("☐同意", "同意")
		tc.alter(response, img)
		var tr transcription
		err := tr.validateVision(pack(response), img)
		if err == nil || tr.complete || !tr.pending {
			t.Fatalf("cleared %s", tc.code)
		}
		if _, got, _ := validationDetail(err); got != tc.code {
			t.Errorf("expected %s, got %s", tc.code, got)
		}
	}
}

func TestScanCropCannotCertifyWeakOrIncompleteLocationSet(t *testing.T) {
	var data bytes.Buffer
	if err := png.Encode(&data, image.NewGray(image.Rect(0, 0, 200, 100))); err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		io.WriteString(w, pack(M{"choices": []M{{"message": M{"content": pack(scanAnswer("☐同意", "同意"))}, "finish_reason": "stop"}}}))
	}))
	defer gateway.Close()
	for _, kind := range []string{"weak", "floor", "truncated"} {
		img := scanFixture("unchecked")
		switch kind {
		case "weak":
			maps(img["candidates"])[0]["tier"] = "weak"
		case "floor":
			img["min_checkboxes"] = 2
		case "truncated":
			img["detector_truncated"] = true
		}
		var tr transcription
		if tr.validateVision(pack(scanAnswer("☐同意", "同意")), img) == nil {
			t.Fatal("invalid fixture")
		}
		budget := 1
		(&Server{}).refineScan(context.Background(), "o", M{"url": gateway.URL}, data.Bytes(), img, &tr, &budget)
		if n := calls.Swap(0); tr.complete || !tr.pending || budget != 1 || n != 0 {
			t.Errorf("%s: attempted impossible crop or erased missing controls", kind)
		}
	}
}

func TestOfficePartialTextAndSelectionsHaveDistinctLocators(t *testing.T) {
	t.Setenv("AUDIT_LOCAL_OCR", "0")
	t.Setenv("AUDIT_OCR_URL", "")
	for _, withControls := range []bool{false, true} {
		img := scanFixture()
		if withControls {
			img = scanFixture("checked")
		}
		img["page"], img["locator_label"], img["blob"] = 6, "嵌入图片 6", "figure.png"
		doc := M{"name": "report.docx", "images": []M{img}, "pages": 0, "status": "parsed_with_warning", "checkbox_review": M{"version": 1}, "warnings": []string{"第 6 页需要视觉模型或 OCR 识读"}}
		tmp := t.TempDir()
		if err := os.WriteFile(filepath.Join(tmp, "figure.png"), []byte("synthetic"), 0600); err != nil {
			t.Fatal(err)
		}
		reply := scanAnswer("日志已保留")
		reply["status"] = "partial"
		gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			io.WriteString(w, pack(M{"choices": []M{{"message": M{"content": pack(reply)}, "finish_reason": "stop"}}}))
		}))
		(&Server{}).vision(context.Background(), "test", tmp, doc, M{"url": gateway.URL}, nil)
		gateway.Close()
		warnings := strings.Join(stringsOf(doc["warnings"]), "\n")
		if strings.Contains(warnings, "第 6 页") || !strings.Contains(warnings, "嵌入图片 6扫描内容待人工复核") || strings.Contains(warnings, "复选框待核") != withControls || !fileNeedsManualReview(doc) {
			t.Errorf("wrong image warning: %s", warnings)
		}
		meta := object(maps(doc["segments"])[0]["locator_meta"])
		if meta["page"] != nil || len(selectionPages(doc)) != 0 || flag(meta, "checkbox_pending") != withControls || !flag(meta, "partial_text") || flag(object(doc["checkbox_review"]), "can_redetect") {
			t.Errorf("image became a physical page or changed selection state: %+v", doc)
		}
	}
}

func TestOfficePlainOCRStillRequiresAnImageReview(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("AUDIT_LOCAL_OCR", "0")
	if err := os.WriteFile(filepath.Join(tmp, "figure.png"), []byte("synthetic"), 0600); err != nil {
		t.Fatal(err)
	}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, pack(M{"text": "模拟日志文字"}))
	}))
	defer upstream.Close()
	t.Setenv("AUDIT_OCR_URL", upstream.URL)
	img := scanFixture()
	img["page"], img["locator_label"], img["blob"] = 3, "嵌入图片 3", "figure.png"
	doc := M{"images": []M{img}, "status": "parsed_with_warning", "checkbox_review": M{"version": 1}}
	(&Server{}).vision(context.Background(), "synthetic", tmp, doc, nil, nil)
	warnings := strings.Join(stringsOf(doc["warnings"]), "\n")
	if !strings.Contains(warnings, "嵌入图片 3扫描内容待人工复核") || strings.Contains(warnings, "复选框") || str(doc, "status") != "parsed_with_warning" || len(maps(doc["segments"])) != 1 {
		t.Fatal("plain OCR certified an image or invented a checkbox")
	}
}
