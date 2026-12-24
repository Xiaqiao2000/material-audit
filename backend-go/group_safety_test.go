package main

import (
	"context"
	"strings"
	"testing"
)

func TestUncertainGroupKeepsOriginalAnalysis(t *testing.T) {
	evidence := []M{{"index": 1, "uncertain": true}}
	row := M{"verdict": "pass", "reason_detail": "核对时段存在交集"}
	result := checkUncertainty(M{"id": "p"}, row, M{}, evidence, []passage{factPassage("a", "待核记录", false)})
	if str(result, "verdict") != "doubt" || !strings.Contains(str(result, "reason_detail"), "核对时段存在交集") {
		t.Fatal("lost prior analysis")
	}
}

func TestPaymentStopsQueue(t *testing.T) {
	ctx := withAuditModelState(context.Background())
	state := ctx.Value(auditModelKey{}).(*auditModelState)
	calls := 0
	reviewParallel(ctx, 1, 50, func(work context.Context, i int, commit func(int) bool) {
		calls++
		state.stopStatus.Store(402)
		commit(i)
	}, func(i, j int) bool { return true })
	if calls != 1 {
		t.Fatalf("dispatched %d jobs after payment refusal", calls-1)
	}
}

func TestContextAllocationAndApproval(t *testing.T) {
	var facts []reviewFact
	for _, file := range []string{"a", "a", "a", "a", "b", "b", "b", "c"} {
		facts = append(facts, reviewFact{original: passage{file: M{"id": file}}})
	}
	got := groupContextOrder(facts, []M{{"first": 0, "group_ends": []int{2, 4, 7, 8}}}, make([]bool, len(facts)), []byte("GGGGGGGG"))
	if pack(got) != "[0,4,7,2,5,1,6,3]" {
		t.Fatalf("unfair order %v", got)
	}
	for _, v := range []string{"pass", "not_applicable", "fail", "missing", "doubt"} {
		p := M{"id": "p"}
		row := finding(p, v, "ai", "checked", "r", "", nil)
		row["reason_detail"] = "synthetic"
		if str(markGroupOmissions(p, row, 0), "verdict") != v {
			t.Fatal("complete coverage altered")
		}
		out := markGroupOmissions(p, row, 3)
		if has([]string{"pass", "not_applicable"}, str(out, "verdict")) || !strings.Contains(str(out, "reason_detail"), "synthetic") {
			t.Fatal("unexpected result after omission")
		}
		b := M{"coverage": M{"rule_review": M{"review_unit": "group"}}, "results": []M{out}}
		if !requiresGroupReview(b) {
			t.Fatal("omissions eligible for auto submission")
		}
		b["retry_base"] = M{"results": []M{out}}
		b["results"] = []M{M{"point_id": "other"}}
		if !requiresGroupReview(b) {
			t.Fatal("inherited review gap disappeared")
		}
		b["results"] = []M{M{"point_id": "p", "omitted_related": 0}}
		if requiresGroupReview(b) {
			t.Fatal("new review cannot clear old gap")
		}
	}
	if submittable(Operation{Status: "completed", Body: pack(M{"review_unit": "future"})}) {
		t.Fatal("unknown review allowed submission")
	}
}

func TestMixedGroupCitationKindsAndBadIds(t *testing.T) {
	_, _, windows := sampleGroups(t)
	w := windows[0]
	var ignore []int
	for i := 1; i < len(w.groups); i++ {
		ignore = append(ignore, i+1)
	}
	get := func(id int) (M, error) {
		row := M{"point_id": "p", "reason": "fixture", "unrelated": ignore, "evidence": []M{{"group": 1, "support": []int{1}, "uncertain": []int{2}, "conflict": []int{id}}}}
		return w.receipt(unpack(pack(row)), "batch")
	}
	rec, err := get(3)
	if err != nil {
		t.Fatal(err)
	}
	cols := checkColumns{{point: M{"id": "p"}, receipts: M{"first": rec}}}
	for n, want := range []string{"support", "uncertain", "conflict", ""} {
		item := cols.at(n)[0]
		if str(item, "status") != "conflict" || str(item, "citation_class") != want || flag(item, "cited") != (want != "") {
			t.Fatalf("incorrect citation class %d %v", n, item)
		}
	}
	for n, code := range map[int]string{1: "group_source_duplicate", 0: "group_source_range", w.groups[0].end + 1: "group_source_range"} {
		_, err := get(n)
		v, ok := err.(validationIssue)
		if !ok || v.code != code || !strings.Contains(v.msg, "第 1 组") {
			t.Fatal("expected targeted retry feedback", n, err)
		}
	}
}
