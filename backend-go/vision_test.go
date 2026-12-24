package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestVisionConfigurationFailurePreservesNativeText(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("AUDIT_LOCAL_OCR", "0")
	t.Setenv("AUDIT_OCR_URL", "")
	if err := os.WriteFile(filepath.Join(tmp, "page.png"), []byte("pixels"), 0600); err != nil {
		t.Fatal(err)
	}
	doc := M{"status": "parsed_with_warning", "segments": []M{{"text": "已提取的文字层", "parse_source": "native"}},
		"images": []M{{"page": 2, "blob": "page.png"}}, "warnings": []string{"第 3 页解析异常：渲染失败", "第 2 页需要视觉模型或 OCR 识读"}}
	(&Server{}).vision(context.Background(), "", tmp, doc, M{"url": "https://obsolete.example.invalid/chat"}, nil)
	if got := manualReviewPages(stringsOf(doc["warnings"])); !slices.Equal(got, []int{2, 3}) {
		t.Fatalf("missing original page numbers: %v", got)
	}
	if segments := maps(doc["segments"]); len(segments) != 1 || str(segments[0], "text") != "已提取的文字层" {
		t.Fatal("existing text was lost")
	}
}

func TestCoverageIsIndependentOfSelectedRuleVerdicts(t *testing.T) {
	file := M{"id": "f", "name": "送审附件.pdf", "parse_status": "parsed_with_warning", "char_count": 12,
		"warnings": []string{"第 5 页需要视觉模型或 OCR 识读", "第 2 页解析异常：渲染失败", "第 5 页需要视觉模型或 OCR 识读"}}
	data := M{"materials": []M{file}, "contracts": []M{{"name": "主合同.zip", "parse_status": "raw_only"}}}
	result := M{"point_id": "p", "verdict": "pass", "reason": "原样模型结论"}
	summary := summarizeResults(data, []M{result})
	reviews := maps(data["manual_review_files"])
	if !flag(summary, "manual_review_required") || num(summary, "pass", 0) != 1 || len(reviews) != 1 ||
		!slices.Equal(reviews[0]["pages"].([]int), []int{2, 5}) || str(maps(data["results"])[0], "reason") != "原样模型结论" {
		t.Fatal("manual coverage must survive all-pass point results without changing their text")
	}
}

func TestVisionPrefersRemoteTextAndFallsBackToLocalOCR(t *testing.T) {
	tmp := t.TempDir()
	file := filepath.Join(tmp, "scan.png")
	if err := os.WriteFile(file, []byte("fixture pixels"), 0600); err != nil {
		t.Fatal(err)
	}
	// A deterministic CLI stand-in lets the ordering check run without language packs.
	if err := os.WriteFile(filepath.Join(tmp, "tesseract"), []byte("#!/bin/sh\nif [ \"$1\" = --list-langs ]; then printf 'chi_sim\\neng\\n'; else echo local-text; fi\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", tmp+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("AUDIT_LOCAL_OCR", "1")
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Header.Get("Content-Type") != "image/png" {
			t.Error("wrong input media type")
		}
		if req.URL.Path == "/empty" {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.Write([]byte(`{"text":"remote-text"}`))
	}))
	defer remote.Close()
	for _, tc := range []struct{ path, want string }{{"/read", "remote-text"}, {"/empty", "local-text"}} {
		t.Setenv("AUDIT_OCR_URL", remote.URL+tc.path)
		doc := M{"images": []M{{"page": 1, "blob": "scan.png"}}, "warnings": []string{"第 1 页需要视觉模型或 OCR 识读"}, "status": "parsed_with_warning"}
		(&Server{}).vision(context.Background(), "", tmp, doc, nil, nil)
		segments := maps(doc["segments"])
		if len(segments) != 1 || str(segments[0], "text") != tc.want || str(segments[0], "parse_source") != "ocr" || str(doc, "status") != "parsed" {
			t.Errorf("unexpected OCR selection for %s: %#v", tc.path, doc)
		}
	}
}

func TestScanReadinessAndOfflineAutodetection(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("PATH", tmp)
	t.Setenv("AUDIT_OCR_URL", "")
	t.Setenv("AUDIT_LOCAL_OCR", "")
	t.Setenv("AUDIT_OCR_LANG", "chi_sim+eng")
	for name, data := range map[string]string{"scan.png": "fixture", "tesseract": "#!/bin/sh\nif [ \"$1\" = --list-langs ]; then printf 'chi_sim\\neng\\n'; else echo 已完成培训; fi\n"} {
		if err := os.WriteFile(filepath.Join(tmp, name), []byte(data), 0700); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct{ disabled, lang, state string }{{"", "chi_sim+eng", "readable"}, {"0", "chi_sim+eng", "unreadable"}, {"", "chi_tra", "unreadable"}} {
		t.Setenv("AUDIT_LOCAL_OCR", tc.disabled)
		t.Setenv("AUDIT_OCR_LANG", tc.lang)
		doc := M{"images": []M{{"page": 1, "blob": "scan.png"}}, "pages": 1, "warnings": []string{"第 1 页需要视觉模型或 OCR 识读"}, "status": "parsed_with_warning"}
		(&Server{}).vision(context.Background(), "", tmp, doc, nil, nil)
		chars := 0
		for _, seg := range maps(doc["segments"]) {
			chars += len([]rune(str(seg, "text")))
			if num(seg["locator_meta"].(M), "page", 0) != 1 {
				t.Fatal("missing OCR page locator")
			}
		}
		info := readability(M{"pages": 1, "char_count": chars, "parse_status": doc["status"], "warnings": doc["warnings"]})
		if str(info, "state") != tc.state || (tc.state == "unreadable" && (num(info, "pending_scan_pages", -1) != 1 || str(info, "reason") == "")) {
			t.Fatalf("bad scan diagnostics: %v", info)
		}
	}
}

func TestScanProgressUsesPhysicalPagesAndCountsFailedReads(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("AUDIT_LOCAL_OCR", "0")
	ocr := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"text":"已识读"}`))
	}))
	defer ocr.Close()
	t.Setenv("AUDIT_OCR_URL", ocr.URL)
	if err := os.WriteFile(filepath.Join(tmp, "scan.png"), []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	doc := M{"pages": 9, "images": []M{
		{"page": 2, "blob": "scan.png"},
		{"page": 5, "blob": "missing.png"},
		{"page": 9, "blob": "scan.png"},
	}}
	var got [][3]int
	(&Server{}).vision(context.Background(), "", tmp, doc, nil, func(page, processed, review int) {
		got = append(got, [3]int{page, processed, review})
	})
	want := [][3]int{{2, 0, 0}, {5, 1, 0}, {9, 2, 1}, {0, 3, 1}}
	if !slices.Equal(got, want) || !slices.Equal(manualReviewPages(stringsOf(doc["warnings"])), []int{5}) {
		t.Fatalf("incorrect mixed PDF progress %v", got)
	}
}

func TestParseProgressAvailableOnlyForActiveLibraryRows(t *testing.T) {
	s := &Server{}
	e := Entity{ID: "doc", Kind: "material", Name: "scan.pdf", Body: pack(M{"parse_status": "parsing", "pending_operation_id": "job"})}
	if str(s.liveMaterialView(e), "parse_operation_id") != "job" || str(materialView(e), "parse_operation_id") != "" {
		t.Fatal("operation link missing in library or leaked to snapshots")
	}
	e.Name, e.Body = "docs.zip", pack(M{"parse_status": "raw_only"})
	s.parseProgress.Store("batch", parseProgress{MaterialID: e.ID, FileName: "scan.pdf"})
	if str(s.liveMaterialView(e), "parse_operation_id") != "batch" {
		t.Fatal("archive member progress missing")
	}
	s.parseProgress.Delete("batch")
	if str(s.liveMaterialView(e), "parse_operation_id") != "" {
		t.Fatal("stale operation link")
	}
}
