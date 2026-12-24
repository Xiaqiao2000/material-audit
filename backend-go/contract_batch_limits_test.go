package main

import (
	"context"
	"encoding/json"
	"fmt"
	stdmaps "maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
)

// Use real role boundaries and group packing. Each synthetic document has
// three complete passages and fits in exactly one group.
func TestContractBatchDensityBounds(t *testing.T) {
	for _, tc := range []struct {
		name                                                        string
		delivery, deliveryChars, terms, termsChars, points, timeout int
		want                                                        []int
	}{
		{"dense-11", 0, 0, 11, 14752, 8, 180, []int{4, 4}},
		{"dense-9", 0, 0, 9, 14262, 8, 180, []int{4, 4}},
		{"dense-5", 0, 0, 5, 7450, 8, 180, []int{4, 4}},
		{"delivery-tail", 1, 100, 9, 14262, 8, 180, []int{4, 4}},
		{"brief-contract", 1, 100, 9, 2240, 8, 180, []int{8}},
		{"delivery-most-groups", 6, 400, 5, 7450, 8, 180, []int{8}},
		{"delivery-most-text", 4, 6600, 5, 5200, 8, 180, []int{8}},
		{"three-way", 0, 0, 9, 14262, 8, 120, []int{2, 3, 3}},
		{"short-deadline", 0, 0, 9, 14262, 8, 60, []int{2, 2, 2, 2}},
		{"many-points", 0, 0, 9, 14262, 34, 180, []int{8, 9, 8, 9}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			set := evidenceSet{compact: true}
			add := func(files *[]M, contract bool, count, total int) {
				for i := 0; i < count; i++ {
					file := M{"id": fmt.Sprintf("%t-%d", contract, i), "parse_version_id": "v1"}
					*files = append(*files, file)
					size := total*(i+1)/count - total*i/count
					for j := 0; j < 3; j++ {
						text := strings.Repeat("原", size*(j+1)/3-size*j/3-2) + "例外"
						p := passage{file: file, contract: contract, seg: M{"id": fmt.Sprint(j), "locator_type": "pdf_page"}, text: text}
						set.reviewFacts = append(set.reviewFacts, reviewFact{original: p, offset: len(set.reviewFacts)})
					}
				}
			}
			add(&set.files, false, tc.delivery, tc.deliveryChars)
			add(&set.contracts, true, tc.terms, tc.termsChars)
			model := M{"context_window": 65536, "max_tokens": 16384, "max_concurrency": 2, "timeout_sec": tc.timeout}
			ws := groupWindows(set, model, labelGroupPrompt)
			if len(ws) != 1 || len(ws[0].groups) != tc.delivery+tc.terms {
				t.Fatal("fixture does not match window dimensions")
			}
			ws[0].labels = true
			points, selected := make([]M, 0, tc.points), map[string]int{}
			for _, code := range slices.Sorted(stdmaps.Keys(reviewDomains))[:tc.points] {
				p := syntheticDomain(t, code)
				selected[str(p, "id")] = len(points)
				points = append(points, p)
			}
			freezeReviewGroups(points)
			plan := &sharedPlan{scope: scopeIndex{missing: make([]bool, len(set.reviewFacts))}}
			jobs, _, _ := planStrictChecks(labelGroupPrompt, ws, true, model, points, selected, nil, plan)
			if len(jobs) != 1 || len(jobs[0].points) != tc.points {
				t.Fatalf("upstream planned %d batches", len(jobs))
			}
			before, manifest := pack(jobs[0].points), pack(ws[0].input)
			var sizes []int
			var ordered []M
			for _, part := range planContractBatches(jobs, model) {
				sizes = append(sizes, len(part.points))
				ordered = append(ordered, part.points...)
				if pack(part.window.input) != manifest || part.window.key != ws[0].key || !slices.Equal(part.window.groups, ws[0].groups) {
					t.Fatal("rebuilt an original evidence window")
				}
			}
			if !slices.Equal(sizes, tc.want) || pack(ordered) != before {
				t.Fatalf("got %v want %v; expected exact point order", sizes, tc.want)
			}
		})
	}
}

// The first response contains all of a and all but one group of b. A
// truncated repair must keep the narrowed manifest and the original budget.
func TestContractBatchLengthAfterReduction(t *testing.T) {
	for _, tc := range []struct {
		name, finish string
		layered      bool
		retries      int
	}{
		{"layered", "length", true, 2}, {"max-tokens", "max_tokens", true, 2},
		{"legacy", "length", false, 2}, {"exhausted", "length", true, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w, model := compactFixture(t)
			w.labels = true
			group := strictGroup{w, []M{{"id": "a"}, {"id": "b"}}}
			model["max_retries"] = tc.retries
			original, id := newCompactRequest(w).payload([]M{scopeInputPoint(group.points[0]), scopeInputPoint(group.points[1])})
			original["batch_id"] = id
			initial := pack(original)
			if tc.layered {
				group = planContractBatches([]strictGroup{group}, model)[0]
			}
			var calls atomic.Int32
			var firstRepair atomic.Value
			gw := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, req *http.Request) {
				var q struct{ Messages []M }
				if json.NewDecoder(req.Body).Decode(&q) != nil || len(q.Messages) != 2 {
					t.Error("invalid request")
					return
				}
				n := calls.Add(1)
				content := str(q.Messages[1], "content")
				task := unpack(content)
				points := maps(task["points"])
				var rows []M
				if n == 1 {
					if len(points) != 2 || content != initial || str(q.Messages[0], "content") != labelGroupPrompt {
						t.Error("initial request changed")
						return
					}
					m := blankChecks(w)
					delete(m, "A")
					delete(m, "B")
					m["A1"] = "C"
					rows = []M{{"point_ref": "r1", "checks": blankChecks(w), "reason": "已核对"}, {"point_ref": "r2", "checks": m, "reason": "保留反例"}}
				} else {
					if len(points) != 1 || str(points[0], "id") != "b" || pack(points[0]["only_groups"]) != `["B"]` || len(maps(task["groups"])) != 1 {
						t.Error("retried a checked point or group")
						return
					}
					if n == 2 {
						firstRepair.Store(content)
						_ = json.NewEncoder(rw).Encode(M{"choices": []M{{"finish_reason": tc.finish}}})
						return
					}
					if n != 3 || content != firstRepair.Load() || strings.Contains(str(q.Messages[0], "content"), "保留完整 JSON 结构") != tc.layered {
						t.Error("incorrect retry manifest or shortened reply hint")
					}
					rows = []M{{"point_ref": "r1", "checks": M{"B1": "U"}, "reason": "补核疑点"}}
				}
				answer := M{"batch_id": task["batch_id"], "results": rows}
				_ = json.NewEncoder(rw).Encode(M{"choices": []M{{"message": M{"content": pack(answer)}}}})
			}))
			defer gw.Close()
			model["url"] = gw.URL
			got := (&Server{}).strictBatch(withAuditModelState(context.Background()), "test", model, labelGroupPrompt, group, nil, func(a strictAnswer) bool { return true })
			if int(calls.Load()) != tc.retries+1 || got.accepted["a"] == nil {
				t.Fatal("lost accepted result or exceeded retry budget")
			}
			if tc.retries == 1 {
				if got.accepted["b"] != nil || got.problem == "" {
					t.Fatal("accepted truncated repair")
				}
				return
			}
			marks := str(got.accepted["b"], "marks")
			if got.problem != "" || len(marks) != len(w.groups) || marks[0] != 'C' || marks[1] != 'U' {
				t.Fatalf("lost conflict, uncertainty or successful receipt: %q", marks)
			}
		})
	}
}
