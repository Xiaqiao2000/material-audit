package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestGroupRepairMissingAndRepeatedRestoreOriginalIndices(t *testing.T) {
	_, _, windows := sampleGroups(t)
	w := windows[0]
	var ignore []int
	for i := 3; i <= len(w.groups); i++ {
		if i != 4 {
			ignore = append(ignore, i)
		}
	}
	bad := unpack(pack(M{"point_id": "p", "reason": "bad", "unrelated": append(ignore, 2, 2),
		"evidence": []M{{"group": 1, "conflict": []int{2}}}}))
	r := w.missingGroups(bad)
	if r == nil || pack(r.slots) != "[1,3]" {
		t.Fatal("did not isolate duplicate and missing groups")
	}
	if _, err := r.window.receipt(bad, "id"); err == nil {
		t.Fatal("incomplete repair accepted")
	}
	row := unpack(pack(M{"point_id": "p", "reason": "ok", "unrelated": []int{1},
		"evidence": []M{{"group": 2, "uncertain": []int{r.window.groups[0].end + 1}}}}))
	rec, err := r.window.receipt(row, "id")
	if err != nil {
		t.Fatal(err)
	}
	rec, err = r.restore(w, rec)
	if err != nil {
		t.Fatal(err)
	}
	got, ok := sourceMarks(rec)
	if !ok || got[1] != 'C' || got[w.groups[2].end] != 'U' || len(got) != len(w.sources) {
		t.Fatalf("wrong source citations %s", got)
	}
	if w.missingGroups(merge(bad, M{"default": "N"})) != nil {
		t.Fatal("accepted ambiguous reply")
	}
}

func TestGroupRetryThroughGateway(t *testing.T) {
	for _, mode := range []string{"partial", "partial-length", "partial-failed", "length", "cancel", "payment", "exhausted"} {
		t.Run(mode, func(t *testing.T) {
			partial := mode == "partial" || mode == "partial-length" || mode == "partial-failed"
			_, model, ws := sampleGroups(t)
			w := ws[0]
			ctx, cancel := context.WithCancel(withAuditModelState(context.Background()))
			defer cancel()
			var calls atomic.Int32
			gateway := httptest.NewServer(http.HandlerFunc(func(res http.ResponseWriter, req *http.Request) {
				var payload M
				if json.NewDecoder(req.Body).Decode(&payload) != nil {
					t.Error("bad request")
					return
				}
				n := calls.Add(1)
				task := unpack(str(maps(payload["messages"])[1], "content"))
				points, groups := maps(task["points"]), maps(task["groups"])
				if n == 1 && !partial || mode == "exhausted" || n == 2 && mode == "partial-length" {
					if mode == "cancel" {
						cancel()
					}
					_ = json.NewEncoder(res).Encode(M{"choices": []M{{"finish_reason": "length", "message": M{"content": "{"}}}})
					return
				}
				if mode == "payment" {
					res.WriteHeader(402)
					return
				}
				if n > 1 && len(points) != 1 {
					t.Error("did not narrow points")
				}
				if partial && n > 1 && (len(groups) != 1 || str(points[0], "id") != "b") {
					t.Error("did not narrow groups")
				}
				var rows []M
				for _, p := range points {
					ids := []int{}
					for i := range groups {
						if partial && n == 1 && str(p, "id") == "b" && i == 1 || n > 1 && mode == "partial-failed" {
							continue
						}
						ids = append(ids, i+1)
					}
					rows = append(rows, M{"point_id": p["id"], "unrelated": ids, "evidence": []M{}, "reason": "ok"})
				}
				raw := pack(M{"batch_id": task["batch_id"], "results": rows})
				_ = json.NewEncoder(res).Encode(M{"choices": []M{{"message": M{"content": raw}}}})
			}))
			defer gateway.Close()
			model["url"], model["max_retries"] = gateway.URL, 1
			if mode == "partial-length" {
				model["max_retries"] = 2
			}
			points := []M{{"id": "a"}, {"id": "b"}}
			got := (&Server{}).strictBatch(ctx, "test", model, groupPrompt, strictGroup{w, points}, nil, func(strictAnswer) bool { return true })
			want := map[string]int32{"partial": 2, "partial-length": 3, "partial-failed": 2, "length": 3, "payment": 2, "cancel": 1, "exhausted": 3}[mode]
			if calls.Load() != want {
				t.Fatalf("sent %d want %d: %s", calls.Load(), want, got.problem)
			}
			if mode == "partial-failed" {
				if len(got.accepted) != 1 || got.accepted["a"] == nil || got.problem == "" {
					t.Fatal("failed repair must keep only the complete point")
				}
			} else if partial || mode == "length" {
				for _, p := range points {
					if w.cached(p, M{w.pointKey(p): got.accepted[str(p, "id")]}) == nil || got.problem != "" {
						t.Fatal("invalid merged checkpoint", got.problem)
					}
				}
			} else if len(got.accepted) > 0 || got.problem == "" {
				t.Fatal("incomplete accepted")
			}
		})
	}
}

func TestNoGroupRepairForAmbiguousEvidence(t *testing.T) {
	_, _, windows := sampleGroups(t)
	w := windows[0]
	other := w.groups[0].end + 1
	for _, test := range []struct {
		name            string
		unrelated, refs []int
	}{
		{"duplicate group with foreign citation", []int{1, 2}, []int{other}},
		{"foreign citation after duplicate", []int{2}, []int{1, 1, other}},
	} {
		t.Run(test.name, func(t *testing.T) {
			r := unpack(pack(M{"point_id": "p", "reason": "ambiguous", "unrelated": test.unrelated, "evidence": []M{{"group": 1, "conflict": test.refs}}}))
			if w.missingGroups(r) != nil {
				t.Fatal("ambiguous evidence must invalidate the point")
			}
		})
	}
}
