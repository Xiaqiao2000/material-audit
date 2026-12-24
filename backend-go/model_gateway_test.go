package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestModelGatewaySwitchWithoutRestart(t *testing.T) {
	s := Server{key: make([]byte, 32)}
	var hits [2]atomic.Int32
	gateway := func(i int) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits[i].Add(1)
			var body M
			if r.Method != "POST" || r.URL.Path != "/v1/chat/completions" ||
				r.Header.Get("Authorization") != fmt.Sprintf("Bearer fixture-%d", i) ||
				json.NewDecoder(r.Body).Decode(&body) != nil || body["model"] != "fixture" {
				t.Error("unexpected model request")
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			fmt.Fprint(w, `{"choices":[{"message":{"content":"ok"}}]}`)
		}))
	}
	first, second := gateway(0), gateway(1)
	defer first.Close()
	defer second.Close()
	cfg := s.composeModel("team", Entity{}, M{"base_url": first.URL + "/v1", "model_id": "fixture", "api_key": "fixture-0"})
	call := func() {
		t.Helper()
		out, err := s.chat(context.Background(), "team", cfg, []M{{"role": "user", "content": "test"}}, true)
		if err != nil || out != "ok" {
			t.Fatalf("gateway failed: %v", err)
		}
	}
	call()
	cfg = s.composeModel("team", Entity{ID: "existing", Body: pack(cfg)}, M{"url": second.URL + "/v1/chat/completions", "api_key": "fixture-1"})
	call()
	redirect := httptest.NewServer(http.RedirectHandler(first.URL+"/v1/chat/completions", http.StatusTemporaryRedirect))
	defer redirect.Close()
	cfg = s.composeModel("team", Entity{}, M{"url": redirect.URL, "api_key": "fixture-2"})
	if _, err := s.chat(context.Background(), "team", cfg, nil, false); err != (modelError{http.StatusTemporaryRedirect}) {
		t.Fatalf("unexpected redirect result: %v", err)
	}
	if hits[0].Load() != 1 || hits[1].Load() != 1 {
		t.Fatal("gateway call counts changed")
	}
}

func TestGatewayEmptyAndRejectedReplies(t *testing.T) {
	const valid = `{"choices":[{"message":{"content":"{\"items\":[]}"}}]}`
	for _, tt := range []struct {
		name, first, wantError string
		retries, calls         int
	}{
		{"empty body", "", "", 1, 2},
		{"whitespace", `{"choices":[{"message":{"content":" \n "},"finish_reason":"stop"}]}`, "", 1, 2},
		{"reasoning only", `{"choices":[{"message":{"content":null,"reasoning_content":"private"}}]}`, "", 1, 2},
		{"disabled", `{"choices":[{"message":{"content":""}}]}`, "模型返回空内容", 0, 1},
		{"empty choices", `{"choices":[]}`, "", 1, 2},
		{"missing choices", `{"error":{"message":"private"}}`, "网关响应缺少候选结果", 1, 1},
		{"no choices", `{"choices":[]}`, "网关响应缺少候选结果", 0, 1},
		{"bad JSON", `<html>`, "网关响应格式无效", 0, 1},
		{"filter", `{"choices":[{"finish_reason":"content_filter","message":{}}]}`, "模型未接受本次识读或审核请求", 2, 1},
		{"refusal", `{"choices":[{"message":{"content":null,"refusal":"private"}}]}`, "模型未接受本次识读或审核请求", 2, 1},
		{"truncated", `{"choices":[{"message":{},"finish_reason":"length"}]}`, "模型输出超过长度限制", 0, 1},
		{"ordinary JSON can retry length", `{"choices":[{"message":{},"finish_reason":"length"}]}`, "", 1, 2},
		{"valid empty array", valid, "", 1, 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var count atomic.Int32
			gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if count.Add(1) == 1 {
					fmt.Fprint(w, tt.first)
				} else {
					fmt.Fprint(w, valid)
				}
			}))
			defer gateway.Close()
			cfg := M{"url": gateway.URL, "max_retries": tt.retries}
			got, err := (&Server{}).chat(context.Background(), "team", cfg, []M{{"role": "user", "content": "contract"}}, true)
			if int(count.Load()) != tt.calls || (tt.wantError == "" && (err != nil || got != `{"items":[]}`)) ||
				(tt.wantError != "" && (got != "" || err == nil || err.Error() != tt.wantError)) {
				t.Fatalf("calls=%d content=%q err=%v", count.Load(), got, err)
			}
		})
	}
}

func TestReviewInterruptedResponse(t *testing.T) {
	for _, tt := range []struct {
		name                string
		retries, code, want int
		review, recover     bool
	}{
		{"recover", 1, 200, 2, true, true},
		{"rate limit", 1, 429, 2, true, true},
		{"server error", 1, 503, 2, true, true},
		{"disabled", 0, 200, 1, true, false},
		{"exhaust", 1, 200, 2, true, false},
		{"no replay on rejected request", 1, 401, 1, true, false},
		{"unrelated request", 1, 200, 1, false, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var count atomic.Int32
			gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if count.Add(1) == 1 || !tt.recover {
					// Model gateway sent headers, but the connection ended mid-response.
					w.Header().Set("Content-Length", "256")
					w.WriteHeader(tt.code)
					fmt.Fprint(w, `{"choices":[{"message":`)
					return
				}
				fmt.Fprint(w, `{"choices":[{"message":{"content":"{}"}}]}`)
			}))
			defer gateway.Close()
			opts := chatOptions{wantJSON: true, retries: tt.retries}
			validated := 0
			if tt.review {
				opts.validateResponse = func(raw string) error { validated++; return nil }
			}
			a := &modelActivity{}
			ctx := context.WithValue(context.Background(), modelActivityKey{}, a)
			raw, err := (&Server{}).requestChat(ctx, "local", M{"url": gateway.URL}, []M{{"role": "user", "content": "{}"}}, opts)
			if int(count.Load()) != tt.want || a.retries != tt.want-1 {
				t.Fatalf("calls=%d, retries=%d", count.Load(), a.retries)
			}
			if tt.recover {
				if err != nil || raw != "{}" || validated != 1 {
					t.Fatalf("complete response missing: %v", err)
				}
			} else if err == nil || raw != "" || validated != 0 {
				t.Error("partial reply must not be validated")
			}
		})
	}
}

func TestReviewReadAndValidationShareOneBudget(t *testing.T) {
	for _, mode := range []string{"timeout", "cancel", "validation"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			var calls atomic.Int32
			gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				n := calls.Add(1)
				if mode == "validation" && n == 1 || mode == "timeout" && n == 2 {
					fmt.Fprint(w, `{"choices":[{"message":{"content":"{}"}}]}`)
					return
				}
				w.Header().Set("Content-Length", "65536")
				fmt.Fprintf(w, "%16384s", "{")
				if mode == "timeout" || mode == "cancel" {
					if mode == "cancel" {
						cancel()
					}
					select {
					case <-r.Context().Done():
					case <-time.After(5 * time.Second):
						t.Error("client did not close interrupted response")
					}
				}
			}))
			defer gateway.Close()
			opts := chatOptions{wantJSON: true, retries: 1, validateResponse: func(string) error {
				if mode == "validation" {
					return errors.New("invalid response")
				}
				return nil
			}}
			raw, err := (&Server{}).requestChat(ctx, "local", M{"url": gateway.URL, "timeout_sec": 1}, []M{{"role": "user", "content": "{}"}}, opts)
			switch mode {
			case "timeout":
				if err != nil || raw != "{}" || calls.Load() != 2 {
					t.Fatal("read timeout did not recover")
				}
			case "cancel":
				if err == nil || calls.Load() != 1 {
					t.Fatal("cancelled call was replayed")
				}
			case "validation":
				if err == nil || calls.Load() != 2 {
					t.Fatal("gateway and invalid result used separate budgets")
				}
			}
		})
	}
}
