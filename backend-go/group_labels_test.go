package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestFlatLabelsExactEquivalenceAndAmbiguities(t *testing.T) {
	w, _ := compactFixture(t)
	flat := blankChecks(w)
	delete(flat, "A")
	delete(flat, "B")
	flat["A1"], flat["A12"], flat["B2"] = "S", "C", "U"
	nested := blankChecks(w)
	nested["A"], nested["B"] = M{"A1": "S", "A12": "C"}, M{"B2": "U"}
	row := func(checks M) M { return M{"point_id": "rule", "reason": "核对原文", "checks": checks} }
	historical := newCompactRequest(w)
	expected, err := historical.receipt(row(nested), "batch")
	if err != nil {
		t.Fatal(err)
	}
	if _, e := historical.receipt(row(flat), "batch"); e == nil {
		t.Fatal("historical v6 accepted a different format")
	}
	w.labels = true
	for _, checks := range []M{flat, nested} {
		got, e := newCompactRequest(w).receipt(row(checks), "batch")
		if e != nil || pack(got) != pack(expected) {
			t.Fatalf("receipt changed %v", e)
		}
	}
	for name, change := range map[string]func(M){
		"source and unrelated": func(m M) { m["B"] = "N" },
		"out of range":         func(m M) { m["A13"] = "U" },
		"noncanonical":         func(m M) { m["B02"] = "S" },
		"foreign":              func(m M) { m["Z2"] = "S" },
		"empty":                func(m M) { m[""] = "S" },
		"mix":                  func(m M) { m["C"] = M{"C2": "U"} },
		"group only":           func(m M) { m["C"] = "U" },
		"source unrelated":     func(m M) { m["A12"] = "N" },
		"missing":              func(m M) { delete(m, "C") },
		"foreign class":        func(m M) { m["A12"] = "X" },
		"group array":          func(m M) { m["C"] = []any{"N"} },
		"source list":          func(m M) { m["A12"] = []any{"C"} },
	} {
		c := newCompactRequest(w)
		checks := merge(M{}, flat)
		change(checks)
		got, e := c.receipt(row(checks), "batch")
		if e == nil || got != nil {
			t.Errorf("accepted %s", name)
		}
		if name != "missing" && name != "foreign class" && name != "source unrelated" && len(c.parts) != 0 {
			t.Errorf("unbound answer contaminated the cache: %s", name)
		}
	}
}
func TestFlatLabelIdentityAndNarrowRetry(t *testing.T) {
	for _, mode := range []string{"ok", "stale", "foreign", "mixed", "extra", "duplicate", "old-id", "cross-point"} {
		t.Run(mode, func(t *testing.T) {
			w, model := compactFixture(t)
			w.labels = true
			points := []M{{"id": "real-a"}, {"id": "real-b"}, {"id": "real-c"}}
			var calls atomic.Int32
			var initial atomic.Value
			gw := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, req *http.Request) {
				var request struct{ Messages []M }
				if json.NewDecoder(req.Body).Decode(&request) != nil || len(request.Messages) != 2 {
					t.Error("envelope")
					return
				}
				task := unpack(str(request.Messages[1], "content"))
				batchID := str(task, "batch_id")
				p := maps(task["points"])
				var rows []M
				switch calls.Add(1) {
				case 1:
					initial.Store(batchID)
					if len(p) != 3 || p[0]["point_ref"] != "r1" || p[1]["point_ref"] != "r2" || p[2]["point_ref"] != "r3" {
						t.Error("unbound aliases")
						return
					}
					for i := 2; i >= 0; i-- {
						m := blankChecks(w)
						delete(m, "A")
						m["A12"] = "C"
						if i == 1 {
							delete(m, "B")
						}
						if i == 2 {
							delete(m, "D")
						}
						rows = append(rows, M{"point_ref": p[i]["point_ref"], "checks": m, "reason": "核对本批原文"})
					}
				case 2:
					if batchID == initial.Load().(string) || len(p) != 2 || p[0]["id"] != "real-b" || p[0]["point_ref"] != "r1" || p[1]["point_ref"] != "r2" || pack(p[0]["only_groups"]) != `["B"]` || pack(p[1]["only_groups"]) != `["D"]` {
						t.Error("bad repair scope")
						return
					}
					for _, u := range maps(task["units"]) {
						if !strings.Contains("BD", str(u, "ref")[:1]) {
							t.Error("resent verified material")
						}
					}
					rows = []M{{"point_ref": "r2", "checks": M{"D2": "S"}, "reason": "补丙"}, {"point_ref": "r1", "checks": M{"B1": "U"}, "reason": "补乙"}}
					switch mode {
					case "stale":
						batchID = initial.Load().(string)
					case "foreign":
						rows[1]["point_ref"] = "r3"
					case "mixed":
						delete(rows[1], "point_ref")
						rows[1]["point_id"] = "real-b"
					case "extra":
						rows[1]["point_id"] = "real-b"
					case "duplicate":
						rows = append(rows, rows[1])
					case "old-id":
						for i := range rows {
							delete(rows[i], "point_ref")
							rows[i]["point_id"] = p[1-i]["id"]
						}
					case "cross-point":
						rows[0]["checks"] = M{"B2": "C"}
					}
				default:
					t.Error("retry budget exceeded")
					return
				}
				raw := pack(M{"batch_id": batchID, "results": rows})
				_ = json.NewEncoder(rw).Encode(M{"choices": []M{{"message": M{"content": raw}}}})
			}))
			defer gw.Close()
			model["url"], model["max_retries"] = gw.URL, 1
			got := (&Server{}).strictBatch(withAuditModelState(context.Background()), "owner", model, labelGroupPrompt, strictGroup{w, points}, nil, func(a strictAnswer) bool { return true })
			want := map[string]bool{"real-a": true, "real-b": mode == "ok" || mode == "old-id" || mode == "cross-point", "real-c": mode == "ok" || mode == "old-id" || mode == "duplicate"}
			if calls.Load() != 2 {
				t.Fatalf("unexpected attempts %d", calls.Load())
			}
			for _, p := range points {
				id := str(p, "id")
				rec := got.accepted[id]
				if (rec != nil) != want[id] {
					t.Fatalf("unexpected receipt for %s", id)
				}
				if rec == nil {
					continue
				}
				if rec["point_id"] != id || w.cached(p, M{w.pointKey(p): rec}) == nil {
					t.Fatal("short label escaped into cached identity")
				}
				if mark := str(rec, "marks"); mark[0] != 'C' || id == "real-b" && mark[1] != 'U' || id == "real-c" && mark[3] != 'S' {
					t.Fatal("swapped outcomes")
				}
			}
		})
	}
}
func TestGroupLabelsFrozenByProtocol(t *testing.T) {
	set, model, _ := sampleGroups(t)
	for _, f := range set.reviewFacts {
		set.passages = append(set.passages, f.original)
	}
	b := M{"review_version": compactReviewVersion, "points": []M{{"id": "p"}}}
	old, w, count := verificationPlan(b, set, model)
	b["group_labels"] = true
	now, next, nextCount := verificationPlan(b, set, model)
	if count == 0 || count != nextCount || old == now || !strings.Contains(old, compactGroupPrompt) || !strings.Contains(now, labelGroupPrompt) || w[0].labels || !next[0].labels || w[0].key == next[0].key {
		t.Fatal("prompt binding or legacy compatibility")
	}
	b["review_version"] = sharedReviewVersion
	_, v5, _ := verificationPlan(b, set, model)
	if v5[0].labels || v5[0].compact {
		t.Fatal("new labels applied to historical protocol")
	}
}
