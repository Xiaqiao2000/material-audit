package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestScanVisionEnvelopeAndDiagnostics(t *testing.T) {
	const obj = `{"status":"readable","text":"private-text","checkboxes":[]}`
	fenced := "```json\n" + obj + "\n```"
	for _, tc := range []struct {
		name, raw, code string
		text, complete  bool
	}{
		{"fenced", fenced, "", true, true},
		{"bare", obj, "", true, true},
		{"no_language", "  ```\r\n" + obj + "\r\n``` ", "", true, true},
		{"uppercase", "```JSON\n" + obj + "\n```", "", true, true},
		{"prefix", "解释" + fenced, "vision_json_invalid", false, false},
		{"suffix", fenced + "说明", "vision_json_invalid", false, false},
		{"two_objects", obj + obj, "vision_json_invalid", false, false},
		{"bad_fence", "```json\n" + obj, "vision_json_invalid", false, false},
		{"duplicate", strings.Replace(fenced, `"status":`, `"status":"partial","status":`, 1), "vision_json_duplicate_key", false, false},
		{"partial", strings.Replace(fenced, "readable", "partial", 1), "vision_partial", true, false},
		{"unknown_status", strings.Replace(obj, "readable", "invented", 1), "vision_status_invalid", false, false},
		{"empty", strings.Replace(obj, "private-text", "  ", 1), "vision_empty_text", false, false},
		{"unreadable", strings.Replace(fenced, "readable", "unreadable", 1), "vision_unreadable", false, false},
		{"missing_inventory", strings.Replace(fenced, `,"checkboxes":[]`, "", 1), "vision_checkboxes_missing", true, false},
		{"missing_mark", strings.Replace(obj, "private-text", "☑private-text", 1), "vision_checkboxes_mismatch", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var hits atomic.Int32
			g := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				hits.Add(1)
				var in M
				if json.NewDecoder(r.Body).Decode(&in) != nil || in["stream"] != nil || in["extra_body"] != nil || in["response_format"] != nil {
					t.Error("vision request protocol changed")
				}
				io.WriteString(w, pack(M{"choices": []M{{"message": M{"content": tc.raw}, "finish_reason": "stop"}}}))
			}))
			defer g.Close()
			s := &Server{runtime: newRuntimeLog(t.TempDir())}
			ctx := withTrace(context.Background(), traceInfo{operation: uid(), kind: "upload"})
			result := s.transcribeVision(ctx, "test", M{"url": g.URL, "text_protocol": textStream, "max_retries": 2}, []byte("private-pixels"), M{"page": 5, "check_selections": true})
			if hits.Load() != 1 || (result.text != "") != tc.text || result.complete != tc.complete || (result.reason == "") != tc.complete {
				t.Fatalf("unexpected scan outcome, text present=%v complete=%v calls=%d", result.text != "", result.complete, hits.Load())
			}
			rows := readEvents(t, s.runtime)
			if strings.Contains(pack(rows), "private-") || strings.Contains(pack(rows), "cHJpdmF0ZS1waXhlbHM") {
				t.Fatal("sensitive scan data logged")
			}
			var attempt M
			for _, e := range rows {
				if e["event"] == "model.attempt" {
					attempt = e
				}
			}
			if attempt["stage"] != "vision" || num(attempt, "page", 0) != 5 || flag(attempt, "stream") || str(attempt, "validation_code") != tc.code || (attempt["reason"] == "ok") != tc.complete {
				t.Fatalf("failed transcription labelled successful or wrong code: %v", attempt)
			}
		})
	}
}

func TestEmptyScanHasDiagnosticWithoutModel(t *testing.T) {
	t.Setenv("AUDIT_LOCAL_OCR", "0")
	t.Setenv("AUDIT_OCR_URL", "")
	tmp := t.TempDir()
	if err := os.WriteFile(filepath.Join(tmp, "file.png"), []byte("private-pixels"), 0600); err != nil {
		t.Fatal(err)
	}
	doc := M{"images": []M{{"page": 7, "blob": "file.png"}}, "status": "parsed_with_warning", "pages": 7}
	s := &Server{runtime: newRuntimeLog(t.TempDir())}
	s.vision(context.Background(), "o", tmp, doc, nil, nil)
	rows := readEvents(t, s.runtime)
	for _, row := range rows {
		if row["event"] == "vision.page" && num(row, "page", 0) == 7 && row["reason"] == "no_reader" && num(row, "text_chars", -1) == 0 {
			return
		}
	}
	t.Fatal("no diagnostic for missing scan reader")
}

func TestInterruptedPDFReparseRetainsWarnings(t *testing.T) {
	db := openTestDatabase(t, "AUDIT_APPROVAL_TEST_DSN")
	if err := migrateSchema(db); err != nil {
		t.Fatal(err)
	}
	d := db.Begin()
	check(d)
	defer d.Rollback()
	u := tagTestUser(d)
	op := makeOp(d, u.ID, u, "reparse", "重解析", M{"files": []M{{"status": "parsing"}}})
	op.Status = "running"
	check(d.Save(&op))
	sha, oldID := digest([]byte("fixture")), uid()
	e := createEntity(d, u.ID, "material", "", "fixture.PDF", M{"pending_operation_id": op.ID, "parse_status": "parsing", "char_count": 5, "parse_version_id": oldID, "sha256": sha})
	check(d.Create(&Parse{ID: oldID, MaterialID: e.ID, OwnerID: u.ID, Sha256: sha, Body: pack(M{"status": "parsed_with_warning", "warnings": []string{"第 2 页扫描内容待人工复核"}, "segments": []M{{"text": "hello"}}})}))
	s := &Server{db: d}
	s.markStopped(d, op, "interrupted", "服务中断")
	after := unpack(entity(d, u.ID, "material", e.ID).Body)
	if !retryablePage(after, 2) || after["parse_version_id"] != oldID || after["parse_status"] != "parsed_with_warning" || after["pending_operation_id"] != nil || operation(d, u.ID, op.ID).Status != "interrupted" {
		t.Fatal("interrupted reparse invalidated previous parse")
	}
	for _, wrong := range []Entity{{ID: e.ID, OwnerID: uid(), Name: e.Name}, {ID: uid(), OwnerID: u.ID, Name: e.Name}, {ID: e.ID, OwnerID: u.ID, Name: "file.docx"}} {
		if retainUsableParse(d, wrong, after, sha) {
			t.Fatal("retained unrelated parse")
		}
	}
	changed := digest([]byte("other file"))
	after["sha256"] = changed
	if retainUsableParse(d, e, after, changed) || retainUsableParse(d, e, after, sha) {
		t.Fatal("retained parse from different revision")
	}
}

func TestPDFPageRenderDiagnostics(t *testing.T) {
	tmp := t.TempDir()
	s := &Server{runtime: newRuntimeLog(t.TempDir()), python: "/bin/sh", parser: filepath.Join(tmp, "fixture.sh")}
	script := `cat >/dev/null
echo '{"version":1,"files":[{"status":"parsed_with_warning","warnings":["第 32 页解析异常：扫描页渲染超限","第 33 页解析异常：private-detail"],"images":[{"page":1}]}]}'`
	if err := os.WriteFile(s.parser, []byte(script), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.parseFile(context.Background(), "fixture", "private-file.pdf", tmp, 0); err != nil {
		t.Fatal(err)
	}
	rows := readEvents(t, s.runtime)
	if strings.Contains(pack(rows), "private-") || len(rows) != 4 || rows[1]["event"] != "parser.page_failed" || rows[1]["reason"] != "render_limit" || num(rows[1], "page", 0) != 32 || rows[2]["reason"] != "page_error" || num(rows[2], "page", 0) != 33 || rows[3]["event"] != "parser.finish" || rows[3]["reason"] != "page_error" || num(rows[3], "failed_pages", 0) != 2 || num(rows[3], "scan_pages", 0) != 1 {
		t.Fatal("missing or unsafe render diagnostics")
	}
}
