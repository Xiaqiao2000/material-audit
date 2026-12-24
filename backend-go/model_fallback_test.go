package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

// A compact, complete batch receipt, checked independently of transport.
func fallbackOptions() chatOptions {
	return chatOptions{wantJSON: true, validateResponse: func(raw string) error {
		m, err := strictObject(raw)
		if err != nil || !flag(m, "ok") {
			return errors.New("invalid batch")
		}
		return nil
	}}
}

func fallbackAudit() context.Context {
	return withAuditModelState(withTrace(context.Background(), traceInfo{kind: "audit", operation: uid(), stage: "strict_review"}))
}

type fallbackFixture struct {
	jsonRequests, plainRequests atomic.Int32
	endpoint                    string
}

func fallbackGateway(t *testing.T, firstPlain func(http.ResponseWriter)) *fallbackFixture {
	t.Helper()
	return newFallbackGateway(t, "", `{"ok":true}`, firstPlain)
}

func newFallbackGateway(t *testing.T, rejected, content string, firstPlain func(http.ResponseWriter)) *fallbackFixture {
	t.Helper()
	f := &fallbackFixture{}
	g := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in M
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			t.Error("invalid request")
			w.WriteHeader(500)
			return
		}
		if in["response_format"] != nil {
			f.jsonRequests.Add(1)
			w.WriteHeader(http.StatusBadRequest)
			w.Write([]byte(rejected))
			return
		}
		if f.plainRequests.Add(1) == 1 && firstPlain != nil {
			firstPlain(w)
			return
		}
		fallbackResponse(w, content, "stop")
	}))
	t.Cleanup(g.Close)
	f.endpoint = g.URL
	return f
}
func fallbackResponse(w http.ResponseWriter, content, finish string) {
	w.Write([]byte(pack(M{"choices": []M{{"finish_reason": finish, "message": M{"content": content}}}})))
}
func (f *fallbackFixture) model() M {
	return M{"id": uid(), "url": f.endpoint, "model_id": "fixture", "supports_json_mode": true, "max_tokens": 2048, "context_window": 8192}
}
func (f *fallbackFixture) counts(t *testing.T, wantMode, wantPlain int32) {
	t.Helper()
	if got, plain := f.jsonRequests.Load(), f.plainRequests.Load(); got != wantMode || plain != wantPlain {
		t.Fatalf("mode requests %d, plain requests %d, want %d and %d", got, plain, wantMode, wantPlain)
	}
}

func TestAuditJSONFallbackScope(t *testing.T) {
	f := fallbackGateway(t, nil)
	other := fallbackGateway(t, nil)
	model := f.model()
	original := pack(model)
	s := &Server{runtime: newRuntimeLog(t.TempDir())}
	ctx := fallbackAudit()
	act := &modelActivity{}
	ctx = context.WithValue(ctx, modelActivityKey{}, act)
	call := func(ctx context.Context, owner string, config M, opts chatOptions) {
		t.Helper()
		_, err := s.requestChat(ctx, owner, config, []M{{"role": "user", "content": "private-input"}}, opts)
		if err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 3; i++ {
		call(ctx, "team", model, fallbackOptions())
	}
	f.counts(t, 1, 3)
	if act.retries != 1 || original != pack(model) {
		t.Fatal("wrong retry count or frozen configuration changed")
	}
	events := readEvents(t, s.runtime)
	if raw := pack(events); strings.Contains(raw, "private-input") || strings.Contains(raw, f.endpoint) {
		t.Fatal("request leaked into diagnostics")
	}
	var reused int
	for _, v := range events {
		if v["event"] == "model.attempt" && flag(v, "json_mode_reused") {
			reused++
			if flag(v, "json_mode") || v["validation_status"] != "passed" || num(v, "attempt", -1) != 1 {
				t.Fatal("reused fallback misreported")
			}
		}
	}
	if reused != 2 {
		t.Fatalf("reused fallback attempts %d", reused)
	}
	// Changing task trace, run scope, owner or frozen endpoint/config must probe again.
	tr := traceOf(ctx)
	tr.operation = uid()
	call(withTrace(ctx, tr), "team", model, fallbackOptions())
	call(withAuditModelState(ctx), "team", model, fallbackOptions())
	call(atStage(ctx, "table_mapping"), "team", model, fallbackOptions())
	call(ctx, "other", model, fallbackOptions())
	for _, change := range []M{{"id": uid()}, {"model_id": "other"}, {"temperature": 0.5}, {"max_tokens": 4096}} {
		call(ctx, "team", merge(merge(M{}, model), change), fallbackOptions())
	}
	f.counts(t, 9, 11)
	call(ctx, "team", merge(merge(M{}, model), M{"url": other.endpoint}), fallbackOptions())
	other.counts(t, 1, 1)
	// Existing tasks without the opt-in scope and calls lacking a batch
	// validator continue to submit their configured mode independently.
	old := withTrace(context.Background(), traceOf(ctx))
	for i := 0; i < 2; i++ {
		call(old, "team", model, fallbackOptions())
		call(ctx, "team", model, chatOptions{wantJSON: true})
	}
	call(ctx, "team", model, fallbackOptions())
	f.counts(t, 13, 16)
}

func TestAuditJSONFallbackRequiresImmediateVerifiedSuccess(t *testing.T) {
	for _, tt := range []struct {
		name        string
		first       func(http.ResponseWriter)
		retries     int
		wantFailure bool
	}{
		{"second 400", func(w http.ResponseWriter) { w.WriteHeader(400) }, 0, true},
		{"broken envelope", func(w http.ResponseWriter) { w.Write([]byte("{")) }, 0, true},
		{"invalid receipt", func(w http.ResponseWriter) { fallbackResponse(w, `{"ok":false}`, "stop") }, 0, true},
		{"truncated", func(w http.ResponseWriter) { fallbackResponse(w, `{"ok":true}`, "length") }, 0, true},
		{"receipt repaired on later retry", func(w http.ResponseWriter) { fallbackResponse(w, `{"ok":false}`, "stop") }, 1, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := fallbackGateway(t, tt.first)
			model, ctx := f.model(), fallbackAudit()
			s := &Server{}
			opts := fallbackOptions()
			opts.retries = tt.retries
			var allowed int
			opts.allowRequest = func() bool { allowed++; return true }
			_, err := s.requestChat(ctx, "team", model, nil, opts)
			if (err != nil) != tt.wantFailure || allowed != 2+tt.retries {
				t.Fatalf("failure %v, attempts %d", err != nil, allowed)
			}
			for i := 0; i < 2; i++ {
				if _, err := s.requestChat(ctx, "team", model, nil, fallbackOptions()); err != nil {
					t.Fatal(err)
				}
			}
			f.counts(t, 2, int32(3+tt.retries))
		})
	}
}

func TestAuditJSONFallbackConcurrentAndIsolated(t *testing.T) {
	f := fallbackGateway(t, nil)
	model := f.model()
	model["max_concurrency"] = 8
	server := &Server{}
	ctx := fallbackAudit()
	call := func(ctx context.Context) {
		if _, err := server.requestChat(ctx, "team", model, nil, fallbackOptions()); err != nil {
			t.Error(err)
		}
	}
	// In-flight probes may overlap. All later batches of the same stage
	// must see the learned result, other tasks must each start clean.
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); call(ctx) }()
	}
	wg.Wait()
	initial := f.jsonRequests.Load()
	if initial < 1 || initial > 8 {
		t.Fatalf("initial probe count %d", initial)
	}
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); call(ctx); call(fallbackAudit()) }()
	}
	wg.Wait()
	f.counts(t, initial+8, 24)
}

func TestAuditJSONFallbackKeepsGuardsAndValidation(t *testing.T) {
	// Even a permissive validator must not teach a mode decision from
	// malformed JSON. Preserve that caller's original acceptance rules.
	f := fallbackGateway(t, func(w http.ResponseWriter) {
		fallbackResponse(w, `{"ok":false,"ok":true}`, "stop")
	})
	model, ctx := f.model(), fallbackAudit()
	server := &Server{}
	opts := chatOptions{wantJSON: true, checkFinal: func(string) error { return nil }}
	if _, err := server.requestChat(ctx, "team", model, nil, opts); err != nil {
		t.Fatal(err)
	}
	if _, err := server.requestChat(ctx, "team", model, nil, fallbackOptions()); err != nil {
		t.Fatal(err)
	}
	f.counts(t, 2, 2)
	denied := fallbackOptions()
	denied.allowRequest = func() bool { return false }
	if _, err := server.requestChat(ctx, "team", model, nil, denied); !errors.Is(err, context.Canceled) {
		t.Fatal("cached fallback bypassed request guard")
	}
	f.counts(t, 2, 2)
	invalid := errors.New("invalid evidence")
	opts.checkFinal = func(string) error { return invalid }
	opts.retries = 2
	if _, err := server.requestChat(ctx, "team", model, nil, opts); !errors.Is(err, invalid) {
		t.Fatal("cached fallback bypassed final validator")
	}
	f.counts(t, 2, 3)
}

func TestPaymentRequiredStopsDispatchAcrossAuditStagesOnly(t *testing.T) {
	var sent atomic.Int32
	g := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if sent.Add(1) == 1 {
			w.WriteHeader(http.StatusPaymentRequired)
			return
		}
		fallbackResponse(w, `{"ok":true}`, "stop")
	}))
	defer g.Close()
	model := M{"id": uid(), "model_id": "fixture", "url": g.URL, "max_concurrency": 2}
	ctx := fallbackAudit()
	s := &Server{}
	call := func(ctx context.Context, opts chatOptions) error {
		_, err := s.requestChat(ctx, "team", model, []M{{"role": "user", "content": "fixture"}}, opts)
		return err
	}
	opts := fallbackOptions()
	opts.retries = 2
	opts.allowRequest = func() bool {
		// Another worker received a 402 while this request waited for its guard.
		if err := call(atStage(ctx, "table_evidence"), fallbackOptions()); !errors.Is(err, modelError{402}) {
			t.Fatal(err)
		}
		return true
	}
	if err := call(ctx, opts); !errors.Is(err, modelError{402}) {
		t.Fatal("waiting call was dispatched", err)
	}
	if err := call(ctx, fallbackOptions()); !errors.Is(err, modelError{402}) || sent.Load() != 1 {
		t.Fatal("audit continued after 402", err)
	}
	if err := call(withAuditModelState(ctx), fallbackOptions()); err != nil || sent.Load() != 2 {
		t.Fatal("new execution was blocked", err)
	}
}

func TestAuditJSONFallbackClassified400(t *testing.T) {
	for _, tt := range []struct {
		name, body string
		compat     bool
	}{
		{"quota", `{"error":{"code":"insufficient_quota"}}`, false},
		{"authentication", `{"error":{"code":"invalid_api_key"}}`, false},
		{"context", `{"error":{"code":"context_length_exceeded"}}`, false},
		{"policy", `{"error":{"code":"content_policy_violation"}}`, false},
		{"model", `{"error":{"code":"invalid_model"}}`, false},
		{"messages", `{"error":{"param":"messages[0].role"}}`, false},
		{"max_tokens", `{"error":{"code":"invalid_max_tokens"}}`, false},
		{"request_size", `{"error":{"code":"request_too_large"}}`, false},
		{"header_size", "Request Header Or Cookie Too Large", false},
		{"temperature", `{"error":{"code":"unsupported_parameter","param":"temperature"}}`, false},
		{"unknown_other_field", `{"error":{"param":"timeout"}}`, false},
		{"response_format", `{"error":{"code":"unsupported_parameter","param":"response_format"}}`, true},
		{"unknown_parameter", `{"error":{"code":"unsupported_parameter"}}`, true},
		{"malformed_json", `{"error":{"code":"json_invalid"}}`, true},
		{"unknown", `{"error":{"message":"bad request"}}`, true},
		{"empty", "", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newFallbackGateway(t, tt.body, `{"ok":true}`, nil)
			server, model, ctx := &Server{}, f.model(), fallbackAudit()
			opts := fallbackOptions()
			opts.retries = 2
			for i := 0; i < 2; i++ {
				_, err := server.requestChat(ctx, "team", model, nil, opts)
				if tt.compat && err != nil || !tt.compat && !errors.Is(err, modelError{400}) {
					t.Fatalf("unexpected result: %v", err)
				}
			}
			if tt.compat {
				f.counts(t, 1, 2)
			} else {
				f.counts(t, 2, 0)
			}
		})
	}
	t.Run("older_task", func(t *testing.T) {
		f := newFallbackGateway(t, `{"error":{"code":"context_length_exceeded"}}`, `{"ok":true}`, nil)
		ctx := withTrace(context.Background(), traceOf(fallbackAudit()))
		if _, err := (&Server{}).requestChat(ctx, "team", f.model(), nil, fallbackOptions()); err != nil {
			t.Fatal(err)
		}
		f.counts(t, 1, 1)
	})
}

func TestAuditJSONFallbackFences(t *testing.T) {
	const fence = "```"
	wrap := func(s string) string { return fence + "json\n" + s + "\n" + fence }
	const good = `{"ok":true}`
	t.Run("older_task", func(t *testing.T) {
		f := newFallbackGateway(t, "", wrap(good), nil)
		ctx := withTrace(context.Background(), traceOf(fallbackAudit()))
		if _, err := (&Server{}).requestChat(ctx, "team", f.model(), nil, fallbackOptions()); err == nil {
			t.Fatal("changed historical fence handling")
		}
		f.counts(t, 1, 1)
	})
	for _, tt := range []struct {
		name, content string
		valid         bool
	}{
		{"json_fence", wrap(good), true},
		{"plain_fence", fence + "\n" + good + "\n" + fence, true},
		{"multiple_objects", wrap(good + good), false},
		{"multiple_fences", wrap(good) + "\n" + wrap(good), false},
		{"duplicate_key", wrap(`{"ok":false,"ok":true}`), false},
		{"trailing_comment", wrap(good) + " extra", false},
		{"leading_comment", "extra " + wrap(good), false},
		{"nested", wrap(wrap(good)), false},
		{"invalid_receipt", wrap(`{"ok":false}`), false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newFallbackGateway(t, `{"error":{"param":"response_format"}}`, tt.content, nil)
			server, model, ctx := &Server{}, f.model(), fallbackAudit()
			for i := 0; i < 2; i++ {
				raw, err := server.requestChat(ctx, "team", model, nil, fallbackOptions())
				if tt.valid && (err != nil || raw != good) || !tt.valid && err == nil {
					t.Fatalf("unexpected receipt result: %v", err)
				}
			}
			if tt.valid {
				f.counts(t, 1, 2)
			} else {
				f.counts(t, 2, 2)
			}
		})
	}
}
