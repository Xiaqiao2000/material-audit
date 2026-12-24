package main

import (
	"strings"
	"testing"
)

func TestPointReceiptsStrictCoverage(t *testing.T) {
	makeResult := func(ids ...any) M {
		return M{"segment_checks": M{"support": []any{1.0}, "uncertain": ids, "unrelated": []any{}, "conflict": []any{2.0}}}
	}
	for _, r := range []M{nil, makeResult(), makeResult("3"), makeResult(1.0, 3.0), makeResult(3.0, 3.0), makeResult(2.7), makeResult(4.0), makeResult(nil)} {
		if _, err := checkedClasses(r, 3); err == nil {
			t.Fatal("accepted incomplete or ambiguous response")
		}
	}
	checks, err := checkedClasses(makeResult(3.0), 3)
	if err != nil || string(checks) != "SCU" {
		t.Fatal("wrong classification order")
	}
	dst := make([]byte, 3)
	mergeClasses(dst, []reviewFact{{offset: 2}, {offset: 0}, {offset: 1}}, checks)
	mergeClasses(dst, []reviewFact{{offset: 0}, {offset: 2}}, []byte("CS"))
	if string(dst) != "CUS" {
		t.Fatal("duplicate evidence changed a matching classification")
	}
	mergeClasses(dst, []reviewFact{{offset: 0}}, []byte("S"))
	if string(dst) != "UUS" {
		t.Fatal("disagreement not surfaced")
	}
}

func TestReviewWindowLimitsOutputAndCoversEverySlice(t *testing.T) {
	var facts []reviewFact
	for i := 0; i < 70; i++ {
		facts = append(facts, reviewFact{source: passage{file: M{"id": "f"}}, offset: i})
	}
	groups := factWindows(facts, 160000, 8)
	if len(groups) != 9 {
		t.Fatal("output budget ignored")
	}
	next := 0
	for _, group := range groups {
		if len(group) > 8 {
			t.Fatal("response too large")
		}
		for _, fact := range group {
			if fact.offset != next {
				t.Fatal("missing slice")
			}
			next++
		}
	}
	if next != 70 {
		t.Fatal("lost tail")
	}
}

func TestReviewPreservesOldCheckpointsAndSplitsLargeFailures(t *testing.T) {
	model := baseModel()
	model["context_window"], model["max_tokens"] = 65536, 32768
	set := testReadingSet(strings.Split(strings.Repeat("一", 80), "")...)
	files := planReading(set, model)
	if len(files[0].batches) != 2 {
		t.Fatal("expected two legacy batches")
	}
	first := files[0].batches[0]
	rows := []M{}
	for j := range first.units {
		rows = append(rows, M{"index": j + 1, "summary": "已核对", "quote": "一"})
	}
	saved := M{first.id: M{"batch_id": first.id, "reviews": rows}}
	fitReadingBatches(files, saved)
	groups := files[0].batches
	if len(groups) != 4 || groups[0].id != first.id {
		t.Fatal("verified 40-row group invalidated")
	}
	next := 40
	for _, b := range groups[1:] {
		if b.first != next || len(b.units) > 16 || num(maps(b.input["units"])[0], "index", -1) != 1 {
			t.Fatal("wrong child batch numbering")
		}
		next += len(b.units)
	}
	if next != 80 {
		t.Fatal("lost rows during resume")
	}
	again := planReading(set, model)
	fitReadingBatches(again, saved)
	for j, b := range again[0].batches {
		if b.id != groups[j].id {
			t.Fatal("unstable checkpoint")
		}
	}
}

func TestReviewOldProgressAndStoppedRows(t *testing.T) {
	for _, state := range []string{"", "complete", "incomplete"} {
		out := M{"percent": 100}
		addAuditProgress(out, Operation{Type: "audit", Status: "completed"}, M{"coverage_state": state})
		if _, ok := out["percent"]; ok || str(out, "rule_review_state") != "legacy" {
			t.Fatal("old progress treated as per-rule review")
		}
	}
	doc := M{"coverage": M{"state": "complete", "rule_review": M{"total_units": 2}}, "points": []M{{"id": "A"}, {"id": "B"}}, "results": []M{
		{"point_id": "A", "verdict": "doubt", "method": "ai", "unit_checks": "UN"}, {"point_id": "B", "verdict": "doubt", "method": "rule"},
	}}
	if updateRuleReview(doc, true) != "complete" {
		t.Fatal("last point missing")
	}
	p := M{"percent": 98}
	addAuditProgress(p, Operation{Type: "audit", Status: "interrupted"}, M{"coverage_state": "complete", "rule_review_state": updateRuleReview(doc, true)})
	if str(p, "rule_review_state") != "complete" || num(p, "percent", 0) >= 100 {
		t.Fatal("interrupted progress inconsistent")
	}
	for _, marks := range []string{"", "??", "S", "SSS"} {
		maps(doc["results"])[0]["unit_checks"] = marks
		if updateRuleReview(doc, true) != "incomplete" || str(snapshotPointChecks(doc).at(1)[0], "status") != "pending" {
			t.Fatal("invalid persisted receipt accepted")
		}
	}
}
