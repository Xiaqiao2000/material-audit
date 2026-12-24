package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func sseLine(delta M, finish string) string {
	return "data: " + pack(M{"choices": []M{{"index": 0, "delta": delta, "finish_reason": finish}}}) + "\r\n\r\n"
}
func sseContent(text string) string { return sseLine(M{"content": text}, "") }

const sseDone = "data: [DONE]\n\n"

func TestTextModelExistingProfiles(t *testing.T) {
	t.Setenv("AUDIT_DEFAULT_TEXT_PROTOCOL", "")
	m := baseModel()
	m["context_window"] = 32768
	m["max_tokens"] = 4096
	m["max_concurrency"] = 4
	m["timeout_sec"] = 120
	before := pack(m)
	p := textModelForRun(m)
	if pack(m) != before || p["text_protocol"] != textStream || p["max_tokens"] != 16384 || p["timeout_sec"] != 600 || p["max_concurrency"] != 1 || flag(p, "supports_json_mode") {
		t.Fatal("upgrade did not resolve a copy of the stored model")
	}
	for _, w := range []int{256, 16000, 32000, 32768, 65536, 131072} {
		v := textModelForRun(merge(merge(M{}, m), M{"context_window": w}))
		if num(v, "max_tokens", 0) != min(w/2, 16384) {
			t.Fatal("input window not reserved")
		}
	}
	reverted := textModelForRun(merge(merge(M{}, m), M{"text_protocol": textStandard}))
	if pack(reverted) != before {
		t.Fatal("standard settings lost")
	}
	if pointBatchKey("p", M{}, nil, p) == pointBatchKey("p", M{}, nil, merge(merge(M{}, p), M{"text_protocol": textStandard})) {
		t.Fatal("protocol mixed in receipt")
	}
	vision := merge(merge(M{}, m), M{"capabilities": M{"supports_vision": true}})
	if got := textModelForRun(vision); pack(got) != pack(vision) {
		t.Fatal("vision changed")
	}
	official := merge(merge(M{}, m), M{"model_id": "deepseek-flash", "url": "https://api.deepseek.com/chat/completions"})
	if textProtocol(official) != textStandard {
		t.Fatal("official fast path changed")
	}
	t.Setenv("AUDIT_DEFAULT_TEXT_PROTOCOL", textStandard)
	if textProtocol(m) != textStandard || textProtocol(p) != textStream {
		t.Fatal("explicit selection should win over site default")
	}
}

func TestStreamProtocolAndDiagnostics(t *testing.T) {
	t.Setenv("AUDIT_DEFAULT_TEXT_PROTOCOL", "")
	s := &Server{runtime: newRuntimeLog(t.TempDir()), key: make([]byte, 32)}
	var count atomic.Int32
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		count.Add(1)
		if r.Method != "POST" || r.URL.Path != "/v1/chat/completions" || r.Header.Get("Content-Type") != "application/json" || r.Header.Get("Authorization") != "Bearer private-key" {
			t.Error("unexpected endpoint or headers")
		}
		var in M
		if json.NewDecoder(r.Body).Decode(&in) != nil {
			t.Error("bad request")
			return
		}
		msgs := maps(in["messages"])
		if len(msgs) != 2 || msgs[0]["role"] != "system" || !strings.Contains(str(msgs[0], "content"), "```json") || !strings.Contains(str(msgs[0], "content"), "private-role") || msgs[1]["role"] != "user" || msgs[1]["content"] != "private-task" {
			t.Error("role or input lost")
		}
		delete(in, "messages")
		exact := M{"model": "private-model", "stream": true, "extra_body": M{"enable_thinking": true}, "stream_options": M{"include_usage": true}, "timeout": 600, "max_tokens": 16384}
		if pack(in) != pack(exact) {
			t.Error("request differs from gateway example")
		}
		w.Header().Set("Content-Type", "text/event-stream")
		for _, part := range []string{
			": keep-alive\r\n\r\n", sseLine(M{"role": "assistant", "content": nil}, ""),
			sseLine(M{"reasoning_content": "private-thought"}, ""), sseContent("```js"), sseContent("on\n{\"ok\":\"核"), sseContent("对\"}\n```"), sseLine(M{}, "stop"),
			"data:{\"choices\":[],\"usage\":{\"prompt_tokens\":15,\"completion_tokens\":13,\"total_tokens\":28,\"completion_tokens_details\":{\"reasoning_tokens\":3,\"debug\":\"private-debug\"}}}\n\n", sseDone,
		} {
			io.WriteString(w, part)
			w.(http.Flusher).Flush()
		}
	}))
	defer gateway.Close()
	model := s.composeModel("local", Entity{}, M{"base_url": gateway.URL + "/v1", "api_key": "private-key", "model_id": "private-model", "context_window": 32768, "max_tokens": 4096, "max_concurrency": 4})
	messages := []M{{"role": "system", "content": "private-role"}, {"role": "user", "content": "private-task"}}
	validated := 0
	out, err := s.requestChat(context.Background(), "local", textModelForRun(model), messages, chatOptions{wantJSON: true, retries: 1, checkFinal: func(raw string) error { validated++; return nil }})
	if err != nil || out != "{\"ok\":\"核对\"}" || count.Load() != 1 || validated != 1 || str(messages[0], "content") != "private-role" {
		t.Fatalf("unexpected completion %v", err)
	}
	rows := readEvents(t, s.runtime)
	if strings.Contains(pack(rows), "private-") || strings.Contains(pack(rows), gateway.URL) || strings.Contains(pack(rows), "核对") {
		t.Fatal("sensitive content in log")
	}
	row := rows[len(rows)-1]
	for k, n := range map[string]int{"prompt_tokens": 15, "completion_tokens": 13, "total_tokens": 28, "reasoning_tokens": 3, "reasoning_chars": 15, "stream_events": 7, "max_tokens": 16384, "idle_timeout_sec": 630, "timeout_sec": 900, "request_timeout_sec": 600} {
		if num(row, k, -1) != n {
			t.Errorf("unexpected %s", k)
		}
	}
	for _, k := range []string{"first_byte_ms", "headers_ms", "first_event_ms", "first_reasoning_ms", "first_answer_ms", "max_event_gap_ms", "duration_ms"} {
		if num(row, k, -1) < 0 {
			t.Errorf("missing timing %s", k)
		}
	}
	if row["reason"] != "ok" || !flag(row, "stream_done") || !flag(row, "stream") {
		t.Fatal("stream completion missing")
	}
}

func TestStreamFailureBoundaries(t *testing.T) {
	for _, tc := range []struct{ name, data, reason string }{
		{"closed before done", sseContent("{}") + sseLine(M{}, "stop"), "stream_incomplete"},
		{"incomplete JSON", sseContent("{") + sseDone, "result_json"},
		{"incomplete fence", sseContent("```json\n{}") + sseDone, "result_json"},
		{"two answers", sseContent("{}{}") + sseDone, "result_json"},
		{"reasoning only", sseLine(M{"reasoning": "private-thought"}, "stop") + sseDone, "reasoning_only"},
		{"missing choices", "data: {}\n\n" + sseDone, "invalid_sse"},
		{"bad event", "data: bad\n\n" + sseDone, "invalid_sse"},
		{"non streaming", "{\"choices\":[]}\n", "stream_mismatch"},
		{"gateway error", "data: {\"error\":{\"message\":\"private-error\"}}\n\n" + sseDone, "stream_error"},
		{"refused", sseLine(M{"refusal": "private-refusal"}, "stop") + sseDone, "stream_error"},
		{"tool call", sseLine(M{"tool_calls": []M{{"name": "private-tool"}}}, "") + sseDone, "stream_error"},
		{"filtered", sseContent("{}") + sseLine(M{}, "content_filter") + sseDone, "content_filter"},
		{"unsupported finish", sseContent("{}") + sseLine(M{}, "other") + sseDone, "stream_unfinished"},
		{"multiple candidates", "data: {\"choices\":[{\"delta\":{}},{\"delta\":{}}]}\n" + sseDone, "invalid_sse"},
		{"after stop", sseLine(M{}, "stop") + sseContent("{}") + sseDone, "invalid_sse"},
		{"too large", "data: " + strings.Repeat("A", 4<<20) + "\n" + sseDone, "response_too_large"},
		{"empty", sseDone, "empty_content"},
		{"truncated", sseContent("{") + sseLine(M{}, "length") + sseDone, "output_limit"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := &Server{runtime: newRuntimeLog(t.TempDir())}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, tc.data) }))
			defer server.Close()
			entered := false
			model := M{"url": server.URL, "text_protocol": textStream, "max_tokens": 4096}
			raw, err := s.requestChat(context.Background(), "team", model, []M{{"role": "user", "content": "private-task"}}, chatOptions{wantJSON: true, checkFinal: func(string) error { entered = true; return nil }})
			if raw != "" || err == nil || entered {
				t.Fatal("bad stream passed validation")
			}
			rows := readEvents(t, s.runtime)
			if strings.Contains(pack(rows), "private-") || strings.Contains(err.Error(), "private-") {
				t.Fatal("sensitive stream error")
			}
			if row := rows[len(rows)-1]; row["reason"] != tc.reason {
				t.Fatalf("reason=%v expected=%v", row["reason"], tc.reason)
			}
		})
	}
}

func TestStreamRetryUsesRemainingPoints(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct{ Messages []M }
		if json.NewDecoder(r.Body).Decode(&request) != nil || len(request.Messages) != 2 {
			t.Error("expected exactly one instruction and one batch")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		turn := calls.Add(1)
		system := str(request.Messages[0], "content")
		batch := str(request.Messages[1], "content")
		if strings.Count(system, streamJSONInstruction) != 1 ||
			(turn == 1 && batch != "first+second") || (turn == 2 && batch != "second") {
			t.Error("retry included accepted points or lost the response format")
		}
		io.WriteString(w, sseContent("{}")+sseDone)
	}))
	defer server.Close()
	model := M{"url": server.URL, "text_protocol": textStream, "max_tokens": 1024}
	messages := []M{{"role": "system", "content": "review"}, {"role": "user", "content": "first+second"}}
	checked := 0
	_, err := (&Server{}).requestChat(context.Background(), "team", model, messages, chatOptions{
		wantJSON: true, retries: 1, validateResponse: func(string) error {
			checked++
			if checked == 1 {
				messages[1] = M{"role": "user", "content": "second"}
				return errors.New("missing second")
			}
			return nil
		},
	})
	if err != nil || checked != 2 || calls.Load() != 2 || str(messages[0], "content") != "review" {
		t.Fatal("expected a single retry without modifying the original instructions")
	}
}

func TestStreamRetryDiscardAndLengthSplit(t *testing.T) {
	for _, tc := range []string{"recover", "truncated", "invalid", "rejected"} {
		t.Run(tc, func(t *testing.T) {
			var n atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if n.Add(1) == 1 {
					switch tc {
					case "recover":
						io.WriteString(w, sseContent("{\"bad\":1}"))
					case "truncated":
						io.WriteString(w, sseContent("{}")+sseLine(M{}, "max_tokens")+sseDone)
					case "invalid":
						io.WriteString(w, "data: bogus\n\n")
					case "rejected":
						w.WriteHeader(400)
					}
					return
				}
				io.WriteString(w, sseContent("{\"kept\":true}")+"data: {\"usage\":{\"total_tokens\":30}}\n"+sseDone)
			}))
			defer server.Close()
			entered := 0
			model := M{"url": server.URL, "text_protocol": textStream, "max_tokens": 1024}
			raw, err := (&Server{}).requestChat(context.Background(), "team", model, []M{{"role": "user", "content": "x"}}, chatOptions{wantJSON: true, retries: 1, splitOnLength: true, checkFinal: func(string) error { entered++; return nil }})
			if tc == "recover" {
				if err != nil || n.Load() != 2 || raw != "{\"kept\":true}" || entered != 1 {
					t.Fatal("incomplete answer leaked into retry")
				}
			} else {
				if err == nil || n.Load() != 1 || raw != "" || entered != 0 {
					t.Fatal("unexpected replay")
				}
				if tc == "truncated" {
					var limit outputLimitError
					if !errors.As(err, &limit) || limit.retriesLeft != 1 {
						t.Fatal("existing split path lost")
					}
				}
			}
		})
	}
}

func TestStreamTimeoutAndCancellation(t *testing.T) {
	for _, mode := range []string{"headers", "body", "cancel", "total", "progress"} {
		t.Run(mode, func(t *testing.T) {
			ctx, stop := context.WithCancel(context.Background())
			defer stop()
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				io.Copy(io.Discard, r.Body)
				if mode != "headers" {
					fmt.Fprint(w, sseContent("{}"))
					w.(http.Flusher).Flush()
				}
				if mode == "progress" {
					for i := 0; i < 6; i++ {
						time.Sleep(20 * time.Millisecond)
						fmt.Fprint(w, ": pulse\n\n")
						w.(http.Flusher).Flush()
					}
					fmt.Fprint(w, sseDone)
					return
				}
				if mode == "cancel" {
					stop()
				}
				select {
				case <-r.Context().Done():
				case <-time.After(2 * time.Second):
				}
			}))
			defer server.Close()
			req, _ := http.NewRequestWithContext(ctx, "POST", server.URL, nil)
			client := &http.Client{Timeout: time.Second}
			idle := 80 * time.Millisecond
			if mode == "total" {
				client.Timeout = 45 * time.Millisecond
				idle = time.Second
			}
			var out gatewayReply
			_, _, phase, err := receiveModel(client, req, M{}, true, idle, &out, nil)
			switch mode {
			case "progress":
				if err != nil || len(out.Choices) != 1 {
					t.Fatal("active stream timed out")
				}
			case "cancel":
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("lost cancellation: %v", err)
				}
			case "total":
				if !errors.Is(err, context.DeadlineExceeded) {
					t.Fatalf("lost deadline: %v", err)
				}
			default:
				if !errors.Is(err, errStreamIdle) || (phase == "read_body") != (mode == "body") {
					t.Fatalf("unexpected %s, %v", phase, err)
				}
			}
		})
	}
}
