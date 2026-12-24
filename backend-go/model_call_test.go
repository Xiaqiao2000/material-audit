package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestModelCallMilestones(t *testing.T) {
	for _, mode := range []string{"success", "interrupted", "reasoning", "invalid", "standard", "rejected_body_cut"} {
		t.Run(mode, func(t *testing.T) {
			s := &Server{runtime: newRuntimeLog(t.TempDir())}
			gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch mode {
				case "standard":
					// Unrecognised upstream strings must never become log fields.
					fmt.Fprint(w, `{"choices":[{"message":{"content":"{}","reasoning_content":"private-thought"},"finish_reason":"private-finish"}],"usage":{"prompt_tokens":11,"total_tokens":12,"vendor":"private-usage"}}`)
					return
				case "rejected_body_cut":
					w.Header().Set("Content-Length", "512")
					w.WriteHeader(400)
					fmt.Fprint(w, `{"error":{"code":"context_length_exceeded","message":"private-message"}}`)
					return
				}
				w.Header().Set("Content-Type", "text/event-stream")
				io.WriteString(w, sseLine(M{"reasoning_content": "private-thought"}, "")+sseLine(M{"reasoning": "private-more"}, ""))
				if mode == "reasoning" {
					return
				}
				io.WriteString(w, sseContent("{")+sseContent("}"))
				if mode != "interrupted" {
					io.WriteString(w, sseLine(M{}, "stop")+sseDone)
				}
			}))
			defer gateway.Close()
			cfg := M{"id": uid(), "url": gateway.URL, "context_window": 32768, "max_tokens": 4096}
			if mode != "standard" {
				cfg["text_protocol"] = textStream
			}
			checked := 0
			_, err := s.requestChat(atStage(context.Background(), "contract_rules"), "test", cfg, []M{{"role": "user", "content": "private-input"}}, chatOptions{
				wantJSON: true, checkFinal: func(raw string) error {
					checked++
					if mode == "invalid" {
						return errors.New("private-validation")
					}
					return nil
				},
			})
			rows := readEvents(t, s.runtime)
			if raw := pack(rows); strings.Contains(raw, "private-") || strings.Contains(raw, gateway.URL) {
				t.Fatal("private data in diagnostics")
			}
			last := rows[len(rows)-1]
			if last["event"] != "model.attempt" || last["config_id"] != cfg["id"] || num(last, "input_budget_tokens", 0) != 28672 {
				t.Fatalf("missing final attempt or budget: %v", last)
			}
			var steps []string
			prev := -1
			for _, row := range rows {
				if row["event"] != "model.progress" {
					continue
				}
				if row["call_id"] != last["call_id"] || row["stage"] != "contract_rules" || num(row, "attempt", 0) != 1 || num(row, "elapsed_ms", -1) < max(prev, 0) {
					t.Fatal("uncorrelated progress")
				}
				prev = num(row, "elapsed_ms", -1)
				steps = append(steps, str(row, "milestone"))
			}
			if mode == "rejected_body_cut" {
				if err == nil || checked != 0 || num(last, "status", 0) != 400 || !flag(last, "error_body_incomplete") || last["http_error_source"] != "unknown" || last["http_error_category"] != "unknown" {
					t.Fatal("inferred cause from incomplete error response")
				}
				return
			}
			if mode == "standard" {
				if err != nil || checked != 1 || num(last, "prompt_tokens", 0) != 11 || num(last, "answer_chars", 0) != 2 || last["validation_status"] != "passed" || last["stream_state"] != nil || last["thinking_requested"] != nil {
					t.Fatal("standard metrics missing or wrong")
				}
				return
			}
			want := "connected,headers,first_event,first_reasoning"
			if mode != "reasoning" {
				want += ",first_answer"
			}
			if mode == "interrupted" || mode == "reasoning" {
				state := "answer"
				if mode == "reasoning" {
					state = "reasoning"
				}
				if checked != 0 || err == nil || last["stream_state"] != state || last["reason"] != "stream_incomplete" || num(last, "since_last_event_ms", -1) < 0 || num(last, "idle_ms", -1) < 0 || last["validation_status"] != nil {
					t.Fatalf("incomplete stream state: %v", last)
				}
			} else {
				want += ",stream_done"
				if checked != 1 || last["stream_state"] != "done" || num(last, "validation_ms", -1) < 0 {
					t.Fatal("missing validation metrics")
				}
				if mode == "success" && (err != nil || last["validation_status"] != "passed") || mode == "invalid" && (err == nil || last["validation_status"] != "failed") {
					t.Fatal("wire completion confused with validation success")
				}
			}
			if strings.Join(steps, ",") != want {
				t.Fatalf("milestones %v, want %s", steps, want)
			}
		})
	}
}

func TestModelCallQueueCancellation(t *testing.T) {
	s := &Server{runtime: newRuntimeLog(t.TempDir())}
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { t.Error("cancelled request sent to gateway") }))
	defer gateway.Close()
	model := M{"url": gateway.URL, "max_concurrency": 1}
	for _, wait := range []bool{true, false} {
		ctx, cancel := context.WithCancel(context.Background())
		if wait {
			release, err := acquire(ctx, "test:"+gateway.URL+":", 1)
			if err != nil {
				t.Fatal("reserve model slot")
			}
			timer := time.AfterFunc(25*time.Millisecond, cancel)
			_, err = s.chat(ctx, "test", model, nil, false)
			timer.Stop()
			release()
			if !errors.Is(err, context.Canceled) {
				t.Fatal("queued cancellation lost")
			}
		} else {
			cancel()
			if _, err := s.chat(ctx, "test", model, nil, false); !errors.Is(err, context.Canceled) {
				t.Fatal("cancellation lost")
			}
		}
		cancel()
	}
	rows := readEvents(t, s.runtime)
	if len(rows) != 4 || rows[1]["event"] != "model.queue_cancelled" || rows[3]["event"] != "model.queue_cancelled" {
		t.Fatal("cancelled work reported as a model attempt")
	}
}

func TestStandardTruncatedJSON(t *testing.T) {
	for _, vision := range []bool{false, true} {
		s := &Server{runtime: newRuntimeLog(t.TempDir())}
		gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			raw := `{"items":[]}`
			if vision {
				raw = `{"status":"readable","text":"private-content","checkboxes":[]}`
			}
			io.WriteString(w, pack(M{"choices": []M{{"message": M{"content": raw}, "finish_reason": "max_tokens"}}}))
		}))
		defer gateway.Close()
		cfg := M{"url": gateway.URL, "text_protocol": textStandard, "max_retries": 1}
		next := "check_split"
		if vision {
			next = "stop"
			result := s.transcribeVision(context.Background(), "test", cfg, []byte("pixels"), M{"page": 2})
			if result.text != "" || result.complete || result.reason == "" {
				t.Fatal("accepted truncated page")
			}
		} else {
			_, err := s.requestChat(atStage(context.Background(), "contract_rules"), "test", cfg, nil, chatOptions{wantJSON: true, splitOnLength: true, retries: 1, checkFinal: func(string) error { t.Error("truncated reply reached validation"); return nil }})
			var limit outputLimitError
			if !errors.As(err, &limit) || limit.retriesLeft != 1 {
				t.Fatal("truncation did not preserve split budget")
			}
		}
		var attempts int
		for _, row := range readEvents(t, s.runtime) {
			if row["event"] == "model.attempt" {
				attempts++
				if row["reason"] != "output_limit" || row["next"] != next || row["validation_status"] != nil {
					t.Fatal("truncated result misreported")
				}
			}
		}
		if attempts != 1 {
			t.Fatal("wrong attempt count")
		}
	}
}
