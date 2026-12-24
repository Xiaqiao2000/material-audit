package main

import (
	"slices"
	"testing"
)

func TestBlankPageDecisionsPreserveOtherWarningsAndText(t *testing.T) {
	scan := "第 2 页扫描内容待人工复核：未取得可核验的识读结果"
	partial := "第 3 页扫描内容待人工复核：部分文字"
	failed := "第 4 页解析异常"
	parsed := M{"status": "parsed_with_warning", "pages": 4, "warnings": []string{scan, partial, failed}, "segments": []M{
		{"text": "签章", "locator_meta": M{"page": 3}},
	}}
	reviews := []M{{"page": 2}, {"page": 3}, {"page": 4}}
	if got := blankCandidates(parsed); !slices.Equal(got, []int{2}) {
		t.Fatalf("eligible pages: %v", got)
	}
	got := applyBlankReviews(parsed, reviews)
	if len(got) != 1 || !slices.Equal(stringsOf(parsed["warnings"]), []string{partial, failed}) || parsed["status"] != "parsed_with_warning" {
		t.Fatal("unrelated warnings or partially read page affected")
	}
	applyBlankReviews(parsed, nil)
	if !slices.Equal(stringsOf(parsed["warnings"]), []string{scan, partial, failed}) {
		t.Fatal("undo did not restore original warnings")
	}
	parsed["warnings"] = []string{scan}
	applyBlankReviews(parsed, reviews[:1])
	if parsed["status"] != "parsed" || len(stringsOf(parsed["warnings"])) != 0 {
		t.Fatal("sole confirmed blank still blocks review")
	}
	applyBlankReviews(parsed, nil)
	if parsed["status"] != "parsed_with_warning" || !slices.Equal(stringsOf(parsed["warnings"]), []string{scan}) {
		t.Fatal("undo did not restore original status")
	}
}
