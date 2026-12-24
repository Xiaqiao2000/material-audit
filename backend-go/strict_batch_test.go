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

func TestStrictRejectsDuplicateFields(t *testing.T) {
	for _, raw := range []string{
		`{"batch_id":"other","batch_id":"ours"}`,
		`{"results":[{"segment_checks":{"support":[1],"support":[],"conflict":[1]}}]}`,
		`{"reviews":[{"index":2,"\u0069ndex":1}]}`,
		`{"citations":[{"index":1,"index":2}]}`,
		`{"results":[]} trailing`,
	} {
		if _, err := strictObject(raw); err == nil {
			t.Fatal("ambiguous reply accepted")
		}
	}
	if _, err := strictObject(`{"results":[{"index":1},{"index":2}]}`); err != nil {
		t.Fatal(err)
	}
}

func TestStrictNoRangeAndNoInventedDiversity(t *testing.T) {
	w := strictWindow{input: M{"batch": 1}, sources: make([]passage, 76)}
	for i := range w.sources {
		w.sources[i] = factPassage("汇总", "合成的每月汇总", false)
	}
	ids := []int{}
	for i := 1; i <= 76; i++ {
		ids = append(ids, i)
	}
	r := unpack(pack(M{"point_id": "p", "reason": "本批无相关事项", "citations": []M{},
		"segment_checks": M{"support": []int{}, "uncertain": []int{}, "conflict": []int{}, "unrelated": ids}}))
	receipt, err := w.receipt(r, "batch")
	if err != nil || str(receipt, "marks") != strings.Repeat("N", 76) {
		t.Fatal("valid uniform result lost")
	}
	if legacy, err := fastChecks("N76", 76); err != nil || string(legacy) != str(receipt, "marks") {
		t.Fatal("legacy fixture must reproduce range expansion")
	}
	for _, bad := range []M{
		{"other_checks": "N76"}, {"checks": "N76"}, {"segment_checks": M{"unrelated": []any{"1-76"}}},
		{"reason": " "}, {"citations": []any{1.0}}, {"citations": nil},
	} {
		if _, err := w.receipt(merge(merge(M{}, r), bad), "batch"); err == nil {
			t.Error("invalid or ambiguous receipt accepted")
		}
	}
	groups := object(r["segment_checks"])
	groups["support"], groups["unrelated"] = groups["unrelated"], []any{}
	for _, refs := range [][]any{{}, {1.0, 1.0}, {M{"index": 1, "quote": "伪造内容"}}, {77.0}} {
		r["citations"] = refs
		if _, err := w.receipt(r, "batch"); err == nil {
			t.Error("invalid evidence accepted")
		}
	}
}

func TestStrictCheckpointBeforeRetry(t *testing.T) {
	src := factPassage("合成材料", "记录", false)
	set := evidenceSet{files: []M{src.file}, reviewFacts: []reviewFact{{original: src}}}
	points := []M{{"id": "a", "standard": "甲"}, {"id": "b", "standard": "乙"}}
	var sent atomic.Int32
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sent.Add(1)
		var envelope struct{ Messages []M }
		if json.NewDecoder(r.Body).Decode(&envelope) != nil {
			t.Error("invalid request")
			return
		}
		task := unpack(str(envelope.Messages[1], "content"))
		row := M{"point_id": "a", "reason": "本期记录", "citations": []int{1},
			"segment_checks": M{"support": []int{1}, "uncertain": []int{}, "conflict": []int{}, "unrelated": []int{}}}
		// Duplicate B, valid A must be persisted before any retry.
		dup := merge(merge(M{}, row), M{"point_id": "b"})
		raw := pack(M{"batch_id": task["batch_id"], "results": []M{dup, row, dup}})
		_ = json.NewEncoder(w).Encode(M{"choices": []M{{"message": M{"content": raw}}}})
	}))
	defer gateway.Close()
	model := M{"url": gateway.URL, "max_retries": 1}
	w := strictWindows(set, model, strictPrompt)[0]
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var receipt M
	out := (&Server{}).strictBatch(ctx, "owner", model, strictPrompt, strictGroup{w, points}, nil, func(partial strictAnswer) bool {
		receipt = partial.accepted["a"]
		cancel()
		return true
	})
	if sent.Load() != 1 || receipt == nil || out.accepted["b"] != nil || out.problem == "" {
		t.Fatal("partial result lost or invalid duplicate accepted")
	}
	cache := unpack(pack(M{w.pointKey(points[0]): receipt}))
	if w.cached(points[0], cache) == nil || w.cached(M{"id": "a", "standard": "不同"}, cache) != nil {
		t.Fatal("wrong checkpoint binding")
	}
	set.reviewFacts[0].original.start++
	if strictWindows(set, model, strictPrompt)[0].cached(points[0], cache) != nil {
		t.Fatal("offset changed without invalidating receipt")
	}
	object(cache[w.pointKey(points[0])])["marks"] = "C"
	if w.cached(points[0], cache) != nil {
		t.Fatal("changed receipt was reused")
	}
}

func TestRetryUnfinishedIncludesInvalidatedReceipts(t *testing.T) {
	full := M{"points": []M{{"id": "kept"}, {"id": "stale"}, {"id": "partial"}},
		"results": []M{{"point_id": "kept", "verdict": "pass"}, {"point_id": "stale", "verdict": "fail"},
			{"point_id": "partial", "verdict": "fail", "synthesis_incomplete": true}}}
	snapshot := M{"review_version": unifiedReviewVersion, "strict_started": true,
		"point_batches": M{"kept": M{"batch": M{}}, "partial": M{"batch": M{}}}}
	if got := strings.Join(unfinishedPointIDs(snapshot, full), ","); got != "stale,partial" {
		t.Fatalf("unexpected retry points %q", got)
	}
	for _, prior := range []M{{}, {"review_version": unifiedReviewVersion}} {
		if got := strings.Join(unfinishedPointIDs(prior, full), ","); got != "partial" {
			t.Fatalf("historical or unvalidated snapshot changed selection to %q", got)
		}
	}
}

func TestOldScreeningNeverExposesStrictCompletion(t *testing.T) {
	meta := M{"percent": 100, "coverage_state": "complete", "rule_review_state": "complete", "fast_full_text": true}
	op := Operation{Type: "retry", Status: "completed", Body: pack(meta)}
	for _, view := range []M{progressView(op), (&Server{}).taskProgress(op), recordView(op)} {
		if view["percent"] != nil || str(view, "rule_review_state") != "screening" {
			t.Fatal("legacy range review treated as independent checks")
		}
	}
	delete(meta, "fast_full_text")
	merge(meta, M{"strict_full_text": true, "checked_pairs": 12, "total_pairs": 12, "synthesized_points": 2, "total_points": 2, "synthesis_state": "complete"})
	for _, gap := range []M{{"checked_pairs": 11}, {"synthesized_points": 1}, {"synthesis_state": "running"}, {"coverage_state": "incomplete"}, {"rule_review_state": "incomplete"}} {
		op.Body = pack(merge(merge(M{}, meta), gap))
		if num(progressView(op), "percent", 100) >= 100 {
			t.Fatal("gap hidden")
		}
	}
}
