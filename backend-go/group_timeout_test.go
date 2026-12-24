package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// A slow, non-streaming gateway can send a 200 header and even an
// apparently complete JSON value long before it finishes the HTTP body.
// The partial body must never count as a receipt.
func TestLabelSplitRetry(t *testing.T) {
	for _, mode := range []string{"body", "sparse", "sparse-length", "headers", "one", "legacy", "exhausted", "cancelled", "denied", "child-fails"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			w, model := compactFixture(t)
			w.labels = mode != "legacy"
			ctx, cancel := context.WithCancel(withAuditModelState(context.Background()))
			defer cancel()
			points := []M{{"id": "a"}, {"id": "b"}, {"id": "c"}}
			if mode == "one" {
				points = points[:1]
			}
			sparse := mode == "sparse" || mode == "sparse-length"
			var calls atomic.Int32
			var seen [][]string
			var mu sync.Mutex
			gw := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, req *http.Request) {
				var q struct{ Messages []M }
				if json.NewDecoder(req.Body).Decode(&q) != nil || len(q.Messages) != 2 {
					t.Error("request")
					return
				}
				task := unpack(str(q.Messages[1], "content"))
				n := calls.Add(1)
				var ids []string
				var rows []M
				for _, p := range maps(task["points"]) {
					pid := str(p, "id")
					ids = append(ids, pid)
					m := blankChecks(w)
					if sparse {
						gap := map[string]string{"b": "B", "c": "D"}[pid]
						if n == 1 {
							delete(m, "A")
							m["A1"] = "C"
							delete(m, gap)
						} else {
							if gap == "" || pack(p["only_groups"]) != pack([]string{gap}) {
								t.Errorf("lost frozen groups on attempt %d", n)
							}
							m = M{gap + "1": "U"}
						}
					}
					row := M{"point_id": pid, "reason": "已经核对", "checks": m}
					if w.labels {
						delete(row, "point_id")
						row["point_ref"] = p["point_ref"]
					}
					rows = append(rows, row)
				}
				mu.Lock()
				seen = append(seen, ids)
				mu.Unlock()
				body := M{"choices": []M{{"message": M{"content": pack(M{"batch_id": task["batch_id"], "results": rows})}}}}
				if mode == "denied" || mode == "child-fails" && n == 2 {
					rw.WriteHeader(403)
					return
				}
				if n == 1 && !sparse || n == 2 && sparse {
					if mode == "sparse-length" {
						_ = json.NewEncoder(rw).Encode(M{"choices": []M{{"finish_reason": "length"}}})
						return
					}
					if mode != "headers" {
						_ = json.NewEncoder(rw).Encode(body)
						rw.(http.Flusher).Flush()
					}
					if mode == "cancelled" {
						cancel()
					}
					select {
					case <-req.Context().Done():
					case <-time.After(4 * time.Second):
						t.Error("client failed to close body")
					}
					return
				}
				_ = json.NewEncoder(rw).Encode(body)
			}))
			model["url"], model["timeout_sec"], model["max_retries"] = gw.URL, 1, 1
			if sparse {
				model["max_retries"] = 2
			}
			if mode == "exhausted" {
				model["max_retries"] = 0
			}
			got := (&Server{}).strictBatch(ctx, "test", model, labelGroupPrompt, strictGroup{w, points}, nil, func(a strictAnswer) bool { return true })
			gw.Close()
			want := [][]string{{"a", "b", "c"}, {"a"}, {"b", "c"}}
			count := len(points)
			switch mode {
			case "one":
				want = [][]string{{"a"}, {"a"}}
			case "exhausted", "cancelled", "denied":
				want = want[:1]
				count = 0
			case "legacy", "headers":
				want = [][]string{want[0], want[0]}
			case "sparse", "sparse-length":
				want = [][]string{want[0], {"b", "c"}, {"b"}, {"c"}}
			case "child-fails":
				count = 2
			}
			if !slices.EqualFunc(seen, want, slices.Equal[[]string]) || len(got.accepted) != count || (got.problem == "") != (count == len(points)) {
				t.Fatalf("calls %v, receipts %d, error %q", seen, len(got.accepted), got.problem)
			}
			for _, p := range points {
				id := str(p, "id")
				rec := got.accepted[id]
				if rec == nil {
					continue
				}
				if w.cached(p, M{w.pointKey(p): rec}) == nil {
					t.Fatal("lost source binding")
				}
				if sparse {
					m := str(rec, "marks")
					if m[0] != 'C' || id == "b" && m[1] != 'U' || id == "c" && m[3] != 'U' {
						t.Fatal("lost partial verdicts")
					}
				}
			}
		})
	}
}
