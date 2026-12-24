package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
)

func compactFixture(t *testing.T) (strictWindow, M) {
	t.Helper()
	set, model, _ := sampleGroups(t)
	set.compact = true
	w := groupWindows(set, model, compactGroupPrompt)[0]
	if !w.compact || len(w.groups) < 4 || w.groups[0].end != 12 {
		t.Fatal("fixture lacks independent groups")
	}
	return w, model
}

func blankChecks(w strictWindow) M {
	claims := M{}
	for i := range w.groups {
		claims[groupLetter(i)] = "N"
	}
	return claims
}

func TestCompactStrictSourceAndFailureCodes(t *testing.T) {
	w, _ := compactFixture(t)
	tests := []struct {
		name, code string
		change     func(M, M)
	}{
		{"reason", "checks_group_reason", func(row, m M) { row["reason"] = " " }},
		{"extra", "checks_group_fields", func(row, m M) { row["other"] = nil }},
		{"missing", "checks_group_missing", func(row, m M) { delete(m, "A") }},
		{"unknown group", "checks_group_unknown", func(row, m M) { m["Z"] = "N" }},
		{"empty", "checks_group_empty", func(row, m M) { m["B"] = M{} }},
		{"type", "checks_group_type", func(row, m M) { m["B"] = []int{1} }},
		{"no default", "checks_group_type", func(row, m M) { m["A"] = "S" }},
		{"unknown class", "checks_group_class", func(row, m M) { m["A"] = M{"A1": "X"} }},
		{"contradiction mismatch", "group_source_range", func(row, m M) { m["A"] = M{"B1": "C"} }},
		{"out of range", "group_source_range", func(row, m M) { m["A"] = M{"A13": "U"} }},
		{"do not trim identifiers", "group_source_range", func(row, m M) { m["A"] = M{" A1": "S"} }},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c := newCompactRequest(w)
			m := blankChecks(w)
			row := M{"point_id": "p", "checks": m, "reason": "合成依据"}
			tc.change(row, m)
			rec, err := c.receipt(row, "b")
			if err == nil || rec != nil {
				t.Fatal("invalid receipt was published")
			}
			if _, code, _ := validationDetail(err); code != tc.code {
				t.Fatalf("got %s want %s", code, tc.code)
			}
			if (tc.code == "group_source_range" || tc.code == "checks_group_type") && len(c.parts) != 0 {
				t.Fatal("retained a contaminated result")
			}
		})
	}
	c := newCompactRequest(w)
	m := blankChecks(w)
	m["A"] = M{"A1": "S", "A12": " C ", "A10": "U"}
	m["B"] = " N "
	r, err := c.receipt(M{"point_id": "p", "reason": "核对依据", "checks": m}, "b")
	marks, ok := sourceMarks(r)
	if err != nil || !ok || marks[0] != 'S' || marks[11] != 'C' || marks[9] != 'U' || marks[1] != 'G' || marks[12] != 'N' || c.trimmed != 2 {
		t.Fatal("full source binding and class priority", err)
	}
	if _, err := strictObject(`{"checks":{"A":{"A1":"S","A1":"C"}}}`); err == nil {
		t.Fatal("repeated alias accepted")
	}
}

func TestCompactOldContainerRequiresProof(t *testing.T) {
	w, _ := compactFixture(t)
	var evidence []any
	start := 1
	for i, g := range w.groups {
		evidence = append(evidence, M{"group": i + 1, "support": []any{start}})
		start = g.end + 1
	}
	row := M{"point_id": "p", "reason": "合成依据", "evidence": evidence}
	c := newCompactRequest(w)
	if r, err := c.receipt(row, "b"); err != nil || r == nil || c.emptyArrays != 1 {
		t.Fatal("unique complete evidence should recover the empty array", err)
	}
	for _, mode := range []string{"duplicate", "missing", "cross", "malformed", "unknown", "empty"} {
		c := newCompactRequest(w)
		test := unpack(pack(row))
		entry := maps(test["evidence"])[0]
		switch mode {
		case "duplicate":
			test["evidence"] = append(test["evidence"].([]any), entry)
		case "missing":
			test["evidence"] = test["evidence"].([]any)[1:]
		case "cross":
			entry["support"] = []any{13}
		case "malformed":
			test["unrelated"] = nil
		case "unknown":
			entry["other"] = []any{}
		case "empty":
			entry["support"] = []any{}
		}
		if rec, err := c.receipt(test, "b"); err == nil || rec != nil || c.emptyArrays > 0 || len(c.parts) > 0 {
			t.Fatalf("%s received credit", mode)
		}
	}
}

func TestCompactMultiPointRepairGateway(t *testing.T) {
	w, model := compactFixture(t)
	for _, mode := range []string{"success", "wrong-id", "duplicate", "bad-repair", "exhausted"} {
		t.Run(mode, func(t *testing.T) {
			var calls atomic.Int32
			var first string
			gw := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, req *http.Request) {
				var request struct{ Messages []M }
				if json.NewDecoder(req.Body).Decode(&request) != nil || len(request.Messages) != 2 {
					t.Error("bad chat envelope")
					return
				}
				task := unpack(str(request.Messages[1], "content"))
				id := str(task, "batch_id")
				n := calls.Add(1)
				var rows []M
				if n == 1 {
					first = id
					for _, pid := range []string{"a", "b", "c"} {
						m := blankChecks(w)
						m["A"] = M{"A12": "C"}
						switch pid {
						case "b":
							delete(m, "B")
						case "c":
							m["D"] = M{"D1": "X"}
						}
						rows = append(rows, M{"point_id": pid, "reason": "旧回答不能代替补核", "checks": m})
					}
				} else {
					if id == first || id == "" || len(maps(task["points"])) != 2 || len(maps(task["groups"])) != 2 || task["first_unit"] != nil {
						t.Error("expected only two gaps under a new identity")
					}
					points := maps(task["points"])
					if !slices.Equal(stringsOf(points[0]["only_groups"]), []string{"B"}) || !slices.Equal(stringsOf(points[1]["only_groups"]), []string{"D"}) {
						t.Error("per-point repair manifest lost")
					}
					for _, u := range maps(task["units"]) {
						ref := str(u, "ref")
						if !strings.HasPrefix(ref, "B") && !strings.HasPrefix(ref, "D") {
							t.Error("unnecessary original resent")
						}
					}
					if strings.Contains(str(request.Messages[0], "content"), "重新核对整批") {
						t.Error("unsafe stale retry hint")
					}
					rows = []M{{"point_id": "b", "checks": M{"B": M{"B2": "U"}}, "reason": "补核乙"}, {"point_id": "c", "checks": M{"D": M{"D1": "S"}}, "reason": "补核丙"}}
					switch mode {
					case "wrong-id":
						id = first
					case "duplicate":
						rows = append(rows, rows[0])
					case "bad-repair":
						rows[1]["checks"] = M{"B": "N"}
					}
				}
				raw := pack(M{"batch_id": id, "results": rows})
				if n == 1 {
					raw = "\x60\x60\x60json\n" + raw + "\n\x60\x60\x60"
				}
				_ = json.NewEncoder(rw).Encode(M{"choices": []M{{"message": M{"content": raw}}}})
			}))
			defer gw.Close()
			model["url"], model["max_retries"] = gw.URL, 1
			if mode == "exhausted" {
				model["max_retries"] = 0
			}
			points := []M{{"id": "a"}, {"id": "b"}, {"id": "c"}}
			committed := ""
			got := (&Server{}).strictBatch(withAuditModelState(context.Background()), "owner", model, compactGroupPrompt, strictGroup{w, points}, nil, func(s strictAnswer) bool {
				if len(s.accepted) != 1 {
					t.Error("expected exactly one new complete point")
				}
				for pid, rec := range s.accepted {
					if labels, ok := sourceMarks(rec); !ok || len(labels) != len(w.sources) {
						t.Error("checkpoint had an unverified gap")
					}
					committed += pid
				}
				return true
			})
			want := map[string]int{"success": 3, "wrong-id": 1, "duplicate": 2, "bad-repair": 2, "exhausted": 1}[mode]
			checkpoints := map[string]string{"success": "a", "wrong-id": "a", "duplicate": "ac", "bad-repair": "ab", "exhausted": "a"}
			if len(got.accepted) != want || committed != checkpoints[mode] || got.accepted["a"] == nil || calls.Load() != int32(1+num(model, "max_retries", 1)) || (got.problem == "") != (mode == "success") {
				t.Fatalf("accepted=%d, committed=%s, attempts=%d, problem=%s", len(got.accepted), committed, calls.Load(), got.problem)
			}
			for pid, rec := range got.accepted {
				labels, ok := sourceMarks(rec)
				if !ok || labels[11] != 'C' || pid == "b" && labels[13] != 'U' || pid == "c" && labels[w.groups[2].end] != 'S' {
					t.Fatal("cross-window repair lost original citation", pid)
				}
				if pid != "a" && strings.Contains(str(rec, "reason"), "旧回答") {
					t.Fatal("included unverified rationale")
				}
				p := M{"id": pid}
				if w.cached(p, M{w.pointKey(p): rec}) == nil {
					t.Fatal("verified repair cannot resume")
				}
			}
		})
	}
}

func TestCompactPendingFileStaysSingleton(t *testing.T) {
	set, model, _ := sampleGroups(t)
	set.files[0]["checkbox_state"] = "pending"
	for _, f := range set.reviewFacts {
		set.passages = append(set.passages, f.original)
	}
	if groupEligible(M{"review_version": sharedReviewVersion}, set) {
		t.Fatal("v5 must retain previous decision")
	}
	_, ws, count := verificationPlan(M{"review_version": compactReviewVersion}, set, model)
	if count == 0 || count >= len(set.reviewFacts) {
		t.Fatal("one pending file disabled sharing for all clean documents")
	}
	n := 0
	for _, w := range ws {
		prev := 0
		for i, g := range w.groups {
			if !w.sources[prev].contract && (g.end-prev != 1 || maps(w.input["groups"])[i]["context"] != nil) {
				t.Fatal("unreadable source crossed a boundary")
			}
			prev = g.end
		}
		n += len(w.sources)
	}
	if n != len(set.reviewFacts) || !fileNeedsManualReview(set.files[0]) {
		t.Fatal("lost units or waived manual gate")
	}
}

func TestCompactContaminatedRetryNeverFreezesNeighbour(t *testing.T) {
	w, _ := compactFixture(t)
	for _, bad := range []any{M{"A13": "C"}, M{"A01": "C"}, M{"1": "C"}, M{"B1": "U"}, []string{"A1"}, nil} {
		c := newCompactRequest(w)
		m := blankChecks(w)
		delete(m, "A")
		delete(m, "B")
		if _, err := c.receipt(M{"point_id": "p", "checks": m, "reason": "尚未核实"}, "first"); err == nil || len(c.parts["p"]) == 0 {
			t.Fatal("missing gaps")
		}
		if _, err := c.receipt(M{"point_id": "p", "checks": M{"A": bad, "B": "N"}, "reason": "错误编号"}, "second"); err == nil || c.parts["p"][1].mark != 0 || c.parts["p"][0].mark != 0 {
			t.Error("contaminated repair committed", bad)
		}
		third, err := c.receipt(M{"point_id": "p", "checks": M{"A": "N", "B": M{"B1": "C"}}, "reason": "关联反例"}, "third")
		marks, ok := sourceMarks(third)
		if err != nil || !ok || marks[w.groups[0].end] != 'C' {
			t.Error("contrary evidence dropped", bad, err)
		}
	}
}

func TestCompactUnrelatedReceiptStableEmptyArray(t *testing.T) {
	w, _ := compactFixture(t)
	c := newCompactRequest(w)
	row, err := c.receipt(M{"point_id": "p", "checks": blankChecks(w), "reason": "全部无关"}, "x")
	if err != nil || !strings.Contains(pack(row), `"citations":[]`) || pack(unpack(pack(row))) != pack(row) {
		t.Fatal(err, pack(row))
	}
}

func TestCompactAccessFailureStopsOnlyThisAudit(t *testing.T) {
	for _, code := range []int{401, 403, 402, 404, 429} {
		var calls atomic.Int32
		gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			calls.Add(1)
			w.WriteHeader(code)
		}))
		model := M{"url": gw.URL, "model_id": "fixture", "max_concurrency": 1}
		request := func(ctx context.Context) {
			_, err := (&Server{}).requestChat(ctx, "owner", model, []M{{"role": "user", "content": "test"}}, chatOptions{})
			if err == nil {
				t.Fatal("rejection passed")
			}
		}
		ctx := withAuditModelState(context.Background())
		ctx.Value(auditModelKey{}).(*auditModelState).stopOnAccess = true
		request(ctx)
		request(ctx)
		if code == 402 || code == 401 || code == 403 {
			if calls.Load() != 1 || auditStopCode(ctx) != code {
				t.Error("continued sending after permanent refusal", code)
			}
			reason, msg := auditStopReason(code)
			if code == 402 && reason != "payment_required" || code != 402 && (reason != "access_denied" || strings.Contains(msg, "计费")) {
				t.Error("misreported failure", code)
			}
		} else if calls.Load() != 2 || auditModelStopped(ctx) {
			t.Error("other gateway error misclassified", code)
		}
		before := calls.Load()
		prior := withAuditModelState(context.Background())
		request(prior)
		request(prior)
		if calls.Load() != before+2 && code != 402 || code == 402 && calls.Load() != before+1 {
			t.Error("v5 or next audit inherited state", code)
		}
		gw.Close()
	}
}
