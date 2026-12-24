package main

import (
	"fmt"
	"strings"
	"testing"
)

func sampleGroups(t *testing.T) (evidenceSet, M, []strictWindow) {
	t.Helper()
	model := M{"context_window": 65536, "max_tokens": 32768}
	set := evidenceSet{}
	for k := 0; k < 2; k++ {
		file := M{"id": fmt.Sprint(k), "parse_version_id": "v1"}
		if k == 0 {
			set.files = []M{file}
		} else {
			set.contracts = []M{file}
		}
		for i := 1; i <= 43; i++ {
			text := fmt.Sprintf("巡检 %d", i)
			if i == 21 {
				text = "☑异常 尚未闭环"
			}
			seg := M{"id": fmt.Sprint(i), "text": text, "locator_type": "docx_paragraph", "locator_meta": M{"table": M{"id": "w1", "row": i}}, "_table_context": M{"id": "w1", "row": i, "headers": []string{"状态"}}}
			p := passage{seg: seg, file: file, contract: k == 1, text: text}
			set.reviewFacts = append(set.reviewFacts, reviewFact{original: p, offset: len(set.reviewFacts)})
		}
	}
	return set, model, groupWindows(set, model, groupPrompt)
}

func TestGroupCoverageAndEvidence(t *testing.T) {
	set, _, ws := sampleGroups(t)
	next, group := 0, 0
	for _, w := range ws {
		if w.first != next || w.groupOffset != group {
			t.Fatal("gap between windows")
		}
		n := 0
		for _, g := range w.groups {
			if g.end <= n || g.end-n > 12 {
				t.Fatal("unbounded group")
			}
			for k := n; k < g.end; k++ {
				p := w.sources[k]
				if p.contract != w.sources[n].contract || p.text != set.reviewFacts[next].original.text {
					t.Fatal("mixed or skipped source")
				}
				next++
			}
			group++
			n = g.end
		}
		if n != len(w.sources) {
			t.Fatal("incomplete group")
		}
	}
	if next != 86 || group >= next {
		t.Fatalf("coverage %d groups %d", next, group)
	}
	w := ws[0]
	if len(w.groups) < 3 {
		t.Fatal("test needs multiple groups")
	}
	var unrelated []int
	for i := range w.groups {
		if i != 1 {
			unrelated = append(unrelated, i+1)
		}
	}
	n := w.groups[0].end
	row := unpack(pack(M{"point_id": "p", "reason": "有支持也有反例", "unrelated": unrelated, "evidence": []M{{"group": 2, "support": []int{n + 1}, "conflict": []int{n + 2}}}}))
	got, err := w.receipt(row, "b")
	if err != nil {
		t.Fatal(err)
	}
	marks, ok := sourceMarks(got)
	if !ok || len(marks) != len(w.sources) || marks[n] != 'S' || marks[n+1] != 'C' || strings.Count(marks, "C") != 1 || len(maps(got["citations"])) != 2 {
		t.Fatal("lost or fabricated conflict", marks)
	}
	item := checkColumns{{point: M{"id": "p"}, receipts: M{"a": got}}}.at(n + 1)[0]
	if !flag(item, "cited") || num(item, "group", 0) != 2 || str(item, "review_unit") != "group" {
		t.Fatal("snapshot lost direct evidence", item)
	}
	for _, change := range []M{
		{"unrelated": unrelated[1:]}, {"unrelated": append(unrelated, 2)}, {"unrelated": append(unrelated, 1)},
		{"unrelated": []string{"1-9"}}, {"default": "N"}, {"evidence": []M{}}, {"evidence": []M{{"group": 2, "support": []int{1}}}},
		{"evidence": []M{{"group": 2, "conflict": []int{n + 1}, "support": []int{n + 1}}}},
		{"evidence": []M{{"group": 2, "support": []int{n + 1}, "unknown": []int{n + 2}}}},
		{"evidence": []M{{"group": 2, "conflict": []float64{float64(n) + 1.3}}}},
		{"evidence": []M{{"group": 2, "conflict": []int{n + 1}}, {"group": 2, "uncertain": []int{n + 2}}}},
	} {
		if _, e := w.receipt(unpack(pack(merge(merge(M{}, row), change))), "b"); e == nil {
			t.Errorf("accepted %+v", change)
		}
	}
	p := M{"id": "p"}
	key := w.pointKey(p)
	got["hash"] = strictReceiptHash(key, got)
	cache := unpack(pack(M{key: got}))
	if w.cached(p, cache) == nil {
		t.Fatal("valid cache rejected")
	}
	object(cache[key])["group_ends"] = []int{1, 2}
	if w.cached(p, cache) != nil {
		t.Fatal("replaced group boundaries accepted")
	}
}

func TestGroupApprovalAndProgress(t *testing.T) {
	info := M{"review_unit": "group", "total_groups": 3, "total_points": 2, "synthesized_points": 2, "total_pairs": 6, "checked_pairs": 6, "synthesis_state": "complete", "rule_review_state": "complete", "total_segments": 9, "reviewed_segments": 9}
	if !submittable(Operation{Status: "completed", Body: pack(info)}) {
		t.Fatal("complete group review blocked")
	}
	for _, bad := range []M{{"review_unit": "future"}, {"reviewed_segments": 8}, {"total_groups": 4}, {"checked_pairs": 5}, {"synthesis_state": nil}, {"synthesized_points": 1}, {"rule_review_state": "incomplete"}} {
		if submittable(Operation{Status: "completed", Body: pack(merge(merge(M{}, info), bad))}) {
			t.Errorf("invalid coverage accepted %v", bad)
		}
	}
	a := M{"first_group": 0, "first": 0, "marks": "NN", "group_ends": []int{2, 3}}
	b := M{"first_group": 2, "first": 3, "marks": "N", "group_ends": []int{5}}
	if verifiedGroupCount(M{"first": a, "second": b}, 3, 8) != 3 {
		t.Fatal("valid progress")
	}
	for _, bad := range []M{{"first_group": 1}, {"first": 2}, {"first": 4}, {"group_ends": []int{4}}, {"marks": "C"}} {
		if verifiedGroupCount(M{"first": a, "second": merge(merge(M{}, b), bad)}, 3, 8) == 3 {
			t.Errorf("hole or overlap allowed %v", bad)
		}
	}
}

func TestGroupUncertaintyCannotDisappear(t *testing.T) {
	p := M{"id": "p"}
	set := []passage{factPassage("甲", "明确支持", false), factPassage("乙", "待核疑点", false)}
	evidence := []M{{"index": 1}, {"index": 2, "uncertain": true}}
	for _, c := range []struct {
		refs      []int
		why, want string
	}{
		{[]int{1}, "", "doubt"}, {[]int{1}, "已核实", "doubt"}, {[]int{1, 2}, "", "doubt"}, {[]int{1, 2}, "不同统计周期", "pass"},
	} {
		row := M{"verdict": "pass", "reason_detail": "已对照"}
		reply := unpack(pack(M{"citations": c.refs, "uncertainty_resolution": c.why}))
		got := checkUncertainty(p, row, reply, evidence, set)
		if str(got, "verdict") != c.want {
			t.Fatalf("unexpected uncertainty result %v", got)
		}
		if len(c.refs) == 1 && str(maps(got["citations"])[0], "quote") != "待核疑点" {
			t.Fatal("missing unresolved evidence")
		}
	}
}

func TestGroupVersionRouting(t *testing.T) {
	set, model, _ := sampleGroups(t)
	for _, fact := range set.reviewFacts {
		set.passages = append(set.passages, fact.original)
	}
	for _, v := range []int{2, 3} {
		body := M{"review_version": v}
		if !usesPointSynthesis(body) {
			t.Fatal("lost full review")
		}
		_, windows, n := verificationPlan(body, set, model)
		if len(windows) == 0 || (v == 3) != (n > 0) {
			t.Fatalf("wrong protocol %d %d", v, n)
		}
	}
	tiny := M{"context_window": 1700, "max_tokens": 1500}
	_, w, n := verificationPlan(M{"review_version": 3}, set, tiny)
	if n != 0 || len(w[0].groups) > 0 {
		t.Fatal("oversized group allowed")
	}
}

func TestGroupReceiptRebuildsLocations(t *testing.T) {
	set := groupedRows(2, "docx_paragraph")
	model := groupReadingModel()
	files := planReading(set, model)
	fitGroupReading(files, nil, model)
	b := files[0].batches[0]
	bad := M{"file_id": "wrong", "batch_id": b.id}
	var replies []M
	for i, u := range b.units {
		replies = append(replies, M{"index": i + 1, "summary": "核对原文", "quote": u.source.text, "start": 200, "segment_id": "wrong"})
	}
	bad["reviews"] = replies
	facts, ok := b.validate(bad)
	if !ok {
		t.Fatal("valid content not reusable")
	}
	fixed := b.receipt(facts)
	for i, r := range maps(fixed["reviews"]) {
		u := b.units[i].source
		if fixed["file_id"] != u.file["id"] || r["segment_id"] != u.seg["id"] || r["start"] != u.start {
			t.Fatal("trusted stale location")
		}
	}
}

func TestGroupTableReplyFormat(t *testing.T) {
	model := groupReadingModel()
	for _, stage := range []string{"table_evidence", "table_synthesis"} {
		prompt := scorePrompt
		if stage == "table_synthesis" {
			prompt = scoreSynthesis
		}
		if !strings.Contains(tableReplyPrompt(stage, tableJob{prompt: prompt}, model), "JSON") {
			t.Fatalf("format not requested in %s", stage)
		}
	}
	j := tableJob{prompt: tablePrompt, input: M{"symbol_columns": []symbolSeries{{}, {}}}}
	if !strings.Contains(tableReplyPrompt("table_mapping", j, model), "恰好 2 项") {
		t.Fatal("legend count not specified")
	}
	if tableReplyPrompt("table_mapping", j, M{"context_window": 400}) != tablePrompt {
		t.Fatal("oversized hint")
	}
}

func TestGroupIncompleteSourceKeepsIndividualReview(t *testing.T) {
	set, model, _ := sampleGroups(t)
	for _, fact := range set.reviewFacts {
		set.passages = append(set.passages, fact.original)
	}
	set.files[0]["warnings"] = []string{"部分扫描页未识读"}
	_, windows, total := verificationPlan(M{"review_version": 3}, set, model)
	n := 0
	for _, w := range windows {
		n += len(w.sources)
	}
	if n != len(set.passages) || total != 0 {
		t.Fatal("merged across incomplete input")
	}
}

func TestGroupConsolidatedHelpers(t *testing.T) {
	w := strictWindow{
		first:       10,
		groupOffset: 3,
		groups:      []evidenceGroup{{end: 4}, {end: 9}, {end: 12}},
		input:       M{"batch": 2},
	}
	wantBounds := [][2]int{{0, 4}, {4, 9}, {9, 12}}
	for i, want := range wantBounds {
		s, e := w.groupBounds(i)
		if s != want[0] || e != want[1] {
			t.Fatalf("groupBounds(%d) = (%d,%d), want (%d,%d)", i, s, e, want[0], want[1])
		}
	}
	parts := []groupPart{
		{mark: 'N'},
		{mark: 'C', refs: []M{{"index": 5, "class": "S"}, {"index": 6, "class": "C"}}},
		{mark: 'U', refs: []M{{"index": 10, "class": "U"}}},
	}
	marks, refs := assembleGroupParts(parts)
	if string(marks) != "NCU" || len(refs) != 3 {
		t.Fatalf("assembleGroupParts got marks=%q refs=%v", string(marks), refs)
	}
	rec := w.buildGroupReceipt(w.input["batch"], "bid-1", "pt-1", marks, "reason", refs)
	if len(rec) != 9 || num(rec, "batch", 0) != 2 || str(rec, "batch_id") != "bid-1" || str(rec, "point_id") != "pt-1" ||
		num(rec, "first", -1) != 10 || num(rec, "first_group", -1) != 3 || str(rec, "marks") != "NCU" ||
		pack(rec["group_ends"]) != "[4,9,12]" || str(rec, "reason") != "reason" || len(maps(rec["citations"])) != 3 {
		t.Fatalf("unexpected buildGroupReceipt: %+v", rec)
	}
	delivery := []M{{"id": "d1", "name": "a.pdf"}, {"id": "d2", "name": "b.pdf", "checkbox_review": M{"pending_items": 1}}}
	contracts := []M{{"id": "c1", "name": "c.pdf"}}
	files, fileRefs := windowFileList(delivery, contracts)
	if len(files) != 3 || fileRefs["d1"] != 1 || fileRefs["d2"] != 2 || fileRefs["c1"] != 3 ||
		flag(files[0], "contract") || !flag(files[2], "contract") ||
		files[0]["checkbox_state"] != nil || str(files[1], "checkbox_state") == "" {
		t.Fatalf("unexpected windowFileList: files=%+v refs=%+v", files, fileRefs)
	}
	if !(hazardRank('C') > hazardRank('U') && hazardRank('U') > hazardRank('S') && hazardRank('S') == hazardRank('G') && hazardRank('G') > hazardRank('N') && hazardRank('N') > hazardRank(0)) {
		t.Fatal("hazardRank ordering broken")
	}
}
