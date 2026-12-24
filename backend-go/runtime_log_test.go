package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

func readEvents(t *testing.T, l *runtimeLog) []M {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(l.dir, "audit-runtime-*.log"))
	if err != nil || len(files) == 0 {
		t.Fatal("missing runtime log")
	}
	var result []M
	for _, file := range files {
		info, err := os.Stat(file)
		if err != nil || info.Mode().Perm() != 0600 {
			t.Fatal("insecure log file")
		}
		b, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range bytes.Split(bytes.TrimSuffix(b, []byte("\n")), []byte("\n")) {
			var row M
			if json.Unmarshal(line, &row) != nil || row["event"] == nil {
				t.Fatal("invalid JSON line")
			}
			result = append(result, row)
		}
	}
	return result
}

func TestRuntimeRetentionAndFallback(t *testing.T) {
	t.Setenv("AUDIT_LOG_DIR", "")
	if logDirectory("/example/shared/storage") != "/example/logs" || logDirectory("/example/test_storage") != "/example/logs" {
		t.Fatal("offline log path")
	}
	t.Setenv("AUDIT_LOG_DIR", "/example/override")
	if logDirectory("/example/shared/storage") != "/example/override" {
		t.Fatal("override ignored")
	}
	dir := t.TempDir()
	now := time.Date(2026, 12, 17, 16, 0, 0, 0, time.UTC)
	l := newRuntimeLog(dir)
	l.partBytes = 175
	l.totalBytes = 525
	var stderr bytes.Buffer
	l.fallback = &stderr
	write := func(name string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte("sentinel"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	old := "audit-runtime-2026-12-04.log"
	keep := "audit-runtime-2026-12-05.log"
	unrelated := []string{"service.log", "audit-runtime-2026-00-00.log", "audit-runtime-2026-01-01.user.log", "audit-runtime-2026-01-01.log.bak"}
	write(old)
	write(keep)
	for _, name := range unrelated {
		write(name)
	}
	l.write(now, M{"event": "day"})
	if _, err := os.Stat(filepath.Join(dir, old)); !os.IsNotExist(err) {
		t.Fatal("expired file kept")
	}
	if _, err := os.Stat(filepath.Join(dir, keep)); err != nil {
		t.Fatal("retention off by one")
	}
	if got := readEventsForDay(t, dir, "2026-12-18"); !strings.Contains(got, "2026-12-18T00:00:00.000+08:00") {
		t.Fatal("time zone")
	}
	for n := 1; n < 25; n++ {
		l.write(now.Add(time.Duration(n)*time.Millisecond), M{"event": "roll", "number": n})
	}
	var total int64
	entries, _ := os.ReadDir(dir)
	for _, entry := range entries {
		if runtimeFilename.MatchString(entry.Name()) && entry.Name() != "audit-runtime-2026-00-00.log" {
			info, _ := entry.Info()
			if info.Size() > l.partBytes {
				t.Fatal("oversized part")
			}
			total += info.Size()
		}
	}
	if stderr.Len() != 0 || total > l.totalBytes || total <= l.partBytes {
		t.Fatal("rotation/retention")
	}
	for _, name := range unrelated {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil || string(data) != "sentinel" {
			t.Fatal("unrelated file changed")
		}
	}
	next := now.Add(24 * time.Hour)
	target := filepath.Join(dir, "service.log")
	bad := filepath.Join(dir, "audit-runtime-2026-12-19.log")
	if err := os.Symlink(target, bad); err != nil {
		t.Fatal(err)
	}
	for n := 0; n < 2; n++ {
		l.write(next, M{"event": "fallback"})
	}
	if strings.Count(stderr.String(), "log_unavailable") != 1 || strings.Count(stderr.String(), "\"event\":\"fallback\"") != 2 {
		t.Fatal("fallback missing")
	}
	data, _ := os.ReadFile(target)
	if string(data) != "sentinel" {
		t.Fatal("followed symlink")
	}
	if err := os.Remove(bad); err != nil {
		t.Fatal(err)
	}
	l.write(next, M{"event": "recovered"})
	if !strings.Contains(readEventsForDay(t, dir, "2026-12-19"), "recovered") {
		t.Fatal("did not resume")
	}
}

func readEventsForDay(t *testing.T, dir, day string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, "audit-runtime-"+day+".log"))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestDiagnosticActionCoverage(t *testing.T) {
	// Include the optional administrator login without connecting to a directory.
	s := Server{directory: &testEmployeeDirectory{}}
	registered := map[string]bool{}
	for _, r := range s.router().Routes() {
		key := r.Method + " " + r.Path
		registered[key] = true
		if strings.HasPrefix(r.Path, "/api/") && actions[key] == "" {
			t.Errorf("unlabelled API: %s", key)
		}
	}
	for key := range actions {
		if !registered[key] {
			t.Errorf("stale label: %s", key)
		}
	}
	t.Logf("%d labelled actions", len(actions))
}

func TestDiagnosticMiddleware(t *testing.T) {
	s := Server{runtime: newRuntimeLog(t.TempDir())}
	router := gin.New()
	router.Use(s.logRequest)
	router.GET("/api/health", func(c *gin.Context) { ok(c, M{}) })
	router.POST("/api/items/:id", func(c *gin.Context) { panic(errors.New("private-panic-text")) })
	router.POST("/api/models/test", func(c *gin.Context) { invalid("private-validation-text") })
	hint := uid()
	for _, test := range []struct {
		method, path string
		status       int
	}{
		{"GET", "/api/health", 200}, {"POST", "/api/items/private-path?value=private-query", 500},
		{"POST", "/api/models/test", 422}, {"GET", "/api/private-unknown", 404},
	} {
		req := httptest.NewRequest(test.method, test.path, strings.NewReader("private-body"))
		req.Header.Set("X-Request-ID", "private-id")
		if test.status == 500 {
			req.Header.Set("X-Audit-Action-ID", hint)
		} else {
			req.Header.Set("X-Audit-Action-ID", "private-action")
		}
		req.Header.Set("Authorization", "Bearer private-header")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		if w.Code != test.status || !internalID.MatchString(w.Header().Get("X-Request-ID")) || w.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Fatal("HTTP contract")
		}
	}
	rows := readEvents(t, s.runtime)
	if len(rows) != 5 || str(rows[1], "route") != "/api/items/:id" || str(rows[1], "error_code") != "internal_error" || str(rows[3], "error_code") != "invalid_input" || str(rows[3], "action") != "测试模型" {
		t.Fatal("request classification")
	}
	if rows[1]["client_action_id"] != hint || rows[1]["request_id"] == hint || !strings.HasPrefix(str(rows[1], "site"), "runtime_log_test.go:") {
		t.Fatal("action correlation or panic location")
	}
	if strings.Contains(pack(rows), "private-") {
		t.Fatal("sensitive value or raw path logged")
	}
	if rows[0]["request_id"] != rows[1]["request_id"] || rows[1]["request_id"] == rows[2]["request_id"] {
		t.Fatal("bad correlation")
	}
}

func TestDiagnosticConcurrentSnapshot(t *testing.T) {
	s := Server{runtime: newRuntimeLog(t.TempDir())}
	a := &modelActivity{capture: true}
	id := uid()
	s.modelActivity.Store(id, a)
	ctx := context.WithValue(withTrace(context.Background(), traceInfo{request: uid(), operation: id, kind: contractRuleJob, group: 1, groups: 3}), modelActivityKey{}, a)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				s.attemptResult(ctx, M{"attempt": j + 1, "phase": "decode"}, "empty_body", "网关返回空响应", "retry", 250*time.Millisecond)
				row := M{}
				s.addActivity(id, row, false)
				_ = pack(row)
				if out := s.taskProgress(Operation{ID: id, Type: contractRuleJob, Body: "{}", Status: "running"}); out["model_issues"] != nil {
					t.Error("details leaked to task summary")
				}
			}
		}()
	}
	wg.Wait()
	rows := readEvents(t, s.runtime)
	if len(rows) != 160 || len(a.issues) != maxModelIssues || a.omitted != 160-maxModelIssues {
		t.Fatal("concurrent write loss or unbounded page history")
	}
	for _, row := range rows {
		if row["operation_id"] != id || row["reason"] != "empty_body" {
			t.Fatal("bad concurrent event")
		}
	}
}

func TestDiagnosticGatewayHistory(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch calls.Add(1) {
		case 1:
			w.WriteHeader(400)
		case 2:
			w.WriteHeader(503)
			fmt.Fprint(w, "private-response")
		case 3:
			fmt.Fprint(w, `{"choices":[{"message":{"reasoning_content":"private-thought"}}]}`)
		default:
			fmt.Fprint(w, `{"choices":[{"message":{"content":"private-answer"}}]}`)
		}
	}))
	defer server.Close()
	s := Server{runtime: newRuntimeLog(t.TempDir()), key: make([]byte, 32)}
	a := &modelActivity{capture: true}
	ctx := context.WithValue(withTrace(context.Background(), traceInfo{request: uid(), operation: uid(), kind: contractRuleJob, group: 1, groups: 1}), modelActivityKey{}, a)
	model := s.composeModel("team", Entity{}, M{"url": server.URL + "/private-path/v1", "model_id": "private-model", "api_key": "private-key", "max_retries": 2})
	result, err := s.chat(ctx, "team", model, []M{{"role": "user", "content": "private-prompt"}}, true)
	if err != nil || result != "private-answer" || a.retries != 3 || len(a.issues) != 3 {
		t.Fatal("request budget changed")
	}
	rows := readEvents(t, s.runtime)
	if strings.Contains(pack(rows)+pack(a.issues), "private-") || strings.Contains(pack(rows), server.URL) {
		t.Fatal("private content in diagnostics")
	}
	var attempts []M
	for _, row := range rows {
		if row["event"] == "model.attempt" {
			attempts = append(attempts, row)
		}
	}
	if len(attempts) != 4 || rows[0]["endpoint_shape"] != "v1_only" {
		t.Fatal("attempt history")
	}
	for i, reason := range []string{"json_mode_400", "gateway_error", "reasoning_only", "ok"} {
		row := attempts[i]
		if num(row, "attempt", 0) != i+1 || row["reason"] != reason || row["call_id"] != rows[0]["call_id"] || row["first_byte_ms"] == nil {
			t.Fatal("attempt details")
		}
	}
	if attempts[0]["next"] != "without_json_mode" || num(attempts[1], "delay_ms", 0) != 250 || num(attempts[2], "delay_ms", 0) != 500 || attempts[3]["next"] != "complete" {
		t.Fatal("retry decision")
	}
}

func TestDiagnosticTransportClassification(t *testing.T) {
	for _, test := range []struct {
		err                 error
		phase, reason, word string
	}{
		{context.DeadlineExceeded, "dns", "timeout", "域名"},
		{context.DeadlineExceeded, "connect", "timeout", "连接网关"},
		{context.DeadlineExceeded, "tls", "timeout", "TLS"},
		{context.DeadlineExceeded, "wait_response", "timeout", "首字节"},
		{context.DeadlineExceeded, "read_body", "timeout", "读取网关响应"},
		{&net.DNSError{Name: "private-host"}, "dns", "dns_error", "域名"},
		{syscall.ECONNREFUSED, "connect", "connection_refused", "拒绝"},
		{syscall.ECONNRESET, "read_body", "connection_reset", "重置"},
		{io.ErrUnexpectedEOF, "read_body", "unexpected_eof", "提前关闭"},
		{errors.New("private-error"), "read_body", "read_failed", "读取失败"},
	} {
		reason, message := transportFailure(context.Background(), test.err, test.phase)
		if reason != test.reason || !strings.Contains(message, test.word) || strings.Contains(message, "private-") {
			t.Errorf("classification for %s", test.reason)
		}
	}
	reason, message := validationFailure(errors.New("private-doc 复选框 private-other"))
	if reason != "checkbox_mismatch" || strings.Contains(message, "private-") {
		t.Fatal("validation classification")
	}
}

func TestDiagnosticParserErrors(t *testing.T) {
	dir := t.TempDir()
	s := Server{runtime: newRuntimeLog(filepath.Join(dir, "logs")), python: "/bin/sh", parser: filepath.Join(dir, "private-parser")}
	for _, test := range []struct{ script, reason string }{
		{"echo private-error >&2; exit 9", "process_failed"},
		{"echo private-output", "invalid_manifest"},
		{"printf '%40000s' x >&2", "output_limit"},
		{"sleep 3", "timeout"},
	} {
		t.Setenv("AUDIT_PARSE_TIMEOUT_SEC", "1")
		if err := os.WriteFile(s.parser, []byte(test.script), 0600); err != nil {
			t.Fatal(err)
		}
		_, err := s.parseFile(context.Background(), "private-path", "private-name", dir, 3)
		if err == nil {
			t.Fatal("parser failure not propagated")
		}
		rows := readEvents(t, s.runtime)
		if rows[len(rows)-1]["reason"] != test.reason || strings.Contains(pack(rows), "private-") {
			t.Fatalf("parser classification for %s", test.reason)
		}
	}
}
