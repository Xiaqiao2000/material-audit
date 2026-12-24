package main

import (
	"strings"
	"testing"
)

func TestDocumentChunksAndFindings(t *testing.T) {
	doc := M{"segments": []M{{"text": "中文第一段"}, {"text": "下一段文字"}}}
	chunks := centerChunks(doc, 3)
	if strings.Join(chunks, "") != "中文第一段\n下一段文字" || len(chunks) != 4 {
		t.Fatal("chunking lost text or split a code point")
	}
	report := centerReport{Conclusion: "pass"}
	f := M{"issue": " 未提交凭证。", "severity": "medium", "quote": "不存在", "basis": "依据", "suggestion": "提供留存凭证。 "}
	r := M{"conclusion": "review", "summary": "需核实。", "findings": []M{f}, "suggestions": []string{}}
	if err := addCenterResult(&report, pack(r), chunks[0]); err != nil {
		t.Fatal(err)
	}
	if report.Findings[0].Quote != "" || report.Findings[0].Issue != f["issue"] || report.Findings[0].Suggestion != f["suggestion"] || len(report.Warnings) != 1 {
		t.Fatal("unverified quote or rewritten model text")
	}
	r["conclusion"] = "fail"
	if err := addCenterResult(&report, pack(r), "不存在"); err != nil {
		t.Fatal(err)
	}
	if report.Conclusion != "fail" || report.Findings[1].Quote != "不存在" {
		t.Fatal("incorrect aggregate or verified quote")
	}
	for _, raw := range []string{"null", "{}", `{"conclusion":"pass","summary":"完整","findings":{},"suggestions":[]}`} {
		if addCenterResult(&report, raw, "") == nil {
			t.Fatal("invalid report accepted")
		}
	}
}

func TestCenterReviewFrozenScanPages(t *testing.T) {
	for _, tc := range []struct {
		name, modelVerdict, wantVerdict string
		hasText                         bool
	}{
		{"unread", "pass", "review", false},
		{"readable portion passed", "pass", "review", true},
		{"confirmed failure", "fail", "fail", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			parsed := M{"warnings": []string{"第 3 页扫描内容待人工复核：视觉模型无法辨认。", "第 2 页需要视觉模型或 OCR 识读", "第 3 页扫描内容待人工复核：视觉模型无法辨认。"}}
			r := centerReport{Conclusion: tc.modelVerdict, Summary: "已核对可用记录。"}
			r.finish(parsed, tc.hasText)
			if r.Conclusion != tc.wantVerdict || len(r.ManualReviewPages) != 2 || r.ManualReviewPages[0] != 2 || r.ManualReviewPages[1] != 3 {
				t.Fatalf("lost review requirement: %+v", r)
			}
			if !strings.Contains(r.Summary, "人工复核") || strings.Contains(r.Summary, "已核对可用记录") != tc.hasText {
				t.Fatal("summary must describe the available evidence")
			}
		})
	}
}

func TestCenterFindingFrozenQuoteLocation(t *testing.T) {
	parsed := M{"segments": []M{
		{"id": "p1", "text": "重复；巡检记录。", "locator_label": "第 1 页", "locator_meta": M{"page": 1}},
		{"id": "p2", "text": "重复；签收日期。", "locator_label": "第 2 页", "locator_meta": M{"page": 2}},
	}}
	r := centerReport{Conclusion: "pass", Findings: []centerFinding{{Quote: "签收日期"}, {Quote: "重复"}, {Quote: ""}}}
	r.finish(parsed, true)
	if r.Conclusion != "pass" || len(r.ManualReviewPages) != 0 || r.Findings[0].SegmentID != "p2" || r.Findings[0].LocatorLabel != "第 2 页" || num(r.Findings[0].LocatorMeta, "page", 0) != 2 {
		t.Fatal("the verified quote must identify its frozen segment and page")
	}
	for _, f := range r.Findings[1:] {
		if f.SegmentID != "" || f.LocatorLabel != "" || f.LocatorMeta != nil {
			t.Fatal("an ambiguous or empty quote must not point to a page")
		}
	}
}

func TestAddCenterResultAtomicOnError(t *testing.T) {
	report := centerReport{Conclusion: "pass", Summary: "初始摘要", Findings: []centerFinding{{Issue: "已有问题", Severity: "low"}}, Suggestions: []string{"已有建议"}}

	// Invalid 2nd finding must not leak 1st finding or its quote warning into report.
	badFindings := pack(M{
		"conclusion": "fail",
		"summary":    "坏片段",
		"findings": []M{
			{"issue": "有效条目", "severity": "high", "quote": "未定位引文"},
			{"issue": "无效级别", "severity": "critical"},
		},
		"suggestions": []string{"有效建议"},
	})
	if err := addCenterResult(&report, badFindings, "送审原文"); err == nil {
		t.Fatal("expected error on invalid finding severity")
	}
	if len(report.Findings) != 1 || len(report.Warnings) != 0 || len(report.Suggestions) != 1 || report.Conclusion != "pass" || report.Summary != "初始摘要" {
		t.Fatalf("partial finding state polluted report on error: %+v", report)
	}

	// Invalid suggestion after valid findings must also leave report completely untouched.
	badSuggestion := pack(M{
		"conclusion": "review",
		"summary":    "坏建议",
		"findings": []M{
			{"issue": "有效条目", "severity": "medium", "quote": "送审原文"},
		},
		"suggestions": []any{"第一条有效建议", 12345},
	})
	if err := addCenterResult(&report, badSuggestion, "送审原文"); err == nil {
		t.Fatal("expected error on non-string suggestion")
	}
	if len(report.Findings) != 1 || len(report.Warnings) != 0 || len(report.Suggestions) != 1 || report.Conclusion != "pass" || report.Summary != "初始摘要" {
		t.Fatalf("partial suggestion state polluted report on error: %+v", report)
	}

	// Retry with valid payload commits cleanly once without duplicates.
	good := pack(M{
		"conclusion": "review",
		"summary":    "重试成功",
		"findings": []M{
			{"issue": "有效条目", "severity": "medium", "quote": "送审原文"},
		},
		"suggestions": []string{"重试建议"},
	})
	if err := addCenterResult(&report, good, "送审原文"); err != nil {
		t.Fatalf("unexpected error on valid retry: %v", err)
	}
	if len(report.Findings) != 2 || len(report.Suggestions) != 2 || report.Conclusion != "review" {
		t.Fatalf("unexpected report after clean retry: %+v", report)
	}
}
