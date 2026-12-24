package main

import (
	"fmt"
	"strings"
	"testing"
)

func indexSample() evidenceSet {
	var set evidenceSet
	// Two matching deliveries, a lookalike contract, and a delivery with a scan gap.
	for i := 1; i <= 4; i++ {
		f := M{"id": fmt.Sprint(i), "parse_version_id": "pv", "name": "synthetic.txt", "checkbox_state": "complete"}
		if i == 3 {
			f["warnings"] = []string{"missing page"}
		}
		if i == 4 {
			set.contracts = append(set.contracts, f)
		} else {
			set.files = append(set.files, f)
		}
		for j, line := range []string{"合成项目", "报告日期", "2026年01月", "确认状态", "☑完成", "末项", "数量 12", "结尾"} {
			if i == 2 && j == 4 {
				line = "☐完成"
			}
			if i == 2 && j == 6 {
				line = "数量 21"
			}
			seg := M{"id": fmt.Sprint(j + 1), "locator_type": "docx_paragraph", "text": line, "locator_label": fmt.Sprintf("第%d行", j+1)}
			src := passage{file: f, seg: seg, text: line, contract: i == 4}
			set.passages = append(set.passages, src)
			set.reviewFacts = append(set.reviewFacts, reviewFact{offset: len(set.reviewFacts), source: src, original: src, summary: "摘要"})
		}
	}
	return set
}

func TestIndexedReadingQueueAndBinding(t *testing.T) {
	jobs := [][]int{{1, 2, 3, 4, 5}, {6, 7}, {8}}
	if got := pack(readingJobs(jobs, true, 2)); got != "[[1],[6],[8],[2],[7],[3],[4],[5]]" {
		t.Fatal(got)
	}
	for _, got := range [][][]int{readingJobs(jobs, false, 2), readingJobs(jobs, true, 1)} {
		if pack(got) != "[[1,2,3,4,5],[6,7],[8]]" {
			t.Fatal("changed frozen order")
		}
	}
	set := indexSample()
	model := M{"id": "model", "max_tokens": 2400, "context_window": 16000}
	b := planReading(set, model)[0].batches[0]
	snapshot := M{"review_version": indexedReviewVersion, "review_stage": "standard", "model": model,
		"mode": "audit", "checkbox_state": "complete", "coverage": M{"state": "complete"}, "materials": set.files, "contracts": set.contracts, "project_id": "frozen", "points": []M{{"id": "one"}}}
	receipt := b.receipt(set.reviewFacts[:len(b.units)])
	receipt["first_unit"] = b.first
	receipt["reading_stamp"] = b.readingStamp(receipt, snapshot)
	snapshot["text_checks"] = M{b.id: receipt}
	child := unpack(pack(snapshot))
	child["mode"] = "reaudit"
	if readingCandidates(snapshot, child) != nil {
		t.Fatal("identical rerun must be fresh")
	}
	child["points"] = []M{{"id": "two"}}
	if len(readingCandidates(snapshot, child)) != 1 || b.checkedReading(unpack(pack(receipt)), child) == nil {
		t.Fatal("verified reading unavailable")
	}
	for key, v := range (M{"mode": "audit", "materials": []M{}, "contracts": []M{}, "review_version": 3, "review_stage": "post_signature", "project_id": "other", "model": M{"id": "alt"}}) {
		if readingCandidates(snapshot, merge(unpack(pack(child)), M{key: v})) != nil {
			t.Fatal(key)
		}
	}
	for key, v := range (M{"summary": "改写", "quote": "非原文", "segment_id": "foreign", "start": 2, "end": 3}) {
		changed := unpack(pack(receipt))
		maps(changed["reviews"])[0][key] = v
		if b.checkedReading(changed, child) != nil {
			t.Fatal("corrupt reading accepted", key)
		}
	}
	if b.checkedReading(receipt, merge(unpack(pack(child)), M{"model": M{"id": "other"}})) != nil {
		t.Fatal("different model reused")
	}
	for _, key := range []string{"first_unit", "reading_stamp", "file_id"} {
		changed := unpack(pack(receipt))
		delete(changed, key)
		if b.checkedReading(changed, child) != nil {
			t.Fatal("incomplete reading reused", key)
		}
	}
	if b.checkedReading(b.receipt(set.reviewFacts[:len(b.units)]), M{"review_version": groupReviewVersion}) == nil {
		t.Fatal("v3 lost")
	}
}

func TestIndexKeepsVariantsAndVerifiesEveryRule(t *testing.T) {
	set := indexSample()
	idx := buildEvidenceIndex(set, nil)
	if len(idx.units) != 32 || idx.files != 4 || len(idx.families) != 1 {
		t.Fatal("index dimensions")
	}
	f := idx.families[0]
	if pack(f.refs) != "[1,2]" || pack(f.shared) != "[true,true,true,true,false,true,false,true]" {
		t.Fatal(f)
	}
	b := M{"point_id": "p", "batch": 1, "first": 0, "marks": "SNNNCNUN" + strings.Repeat("N", 24), "reason": "反例", "citations": []M{{"index": 1}}}
	plan := linkRuleEvidence("p", []M{b}, 32)
	if plan == nil {
		t.Fatal("missing join")
	}
	comparisons := idx.comparisons(plan)
	if len(comparisons) != 1 || pack(comparisons[0]["same"]) != "[[1,9]]" || pack(comparisons[0]["different"]) != "[[5,13],[7,15]]" {
		t.Fatal(comparisons)
	}
	for _, n := range []int{0, 8, 4, 12, 6, 14} {
		if !plan.required[n] {
			t.Fatal("lost counterpart", n)
		}
	}
	if plan.marks[12] != 'N' || idx.units[12].fact.original.text != "☐完成" {
		t.Fatal("promoted or merged counterexample")
	}
	for k, v := range (M{"point_id": "q", "batch": 2, "first": 1, "marks": "NS", "reason": " ", "citations": []M{{"index": 2}}}) {
		if linkRuleEvidence("p", []M{merge(unpack(pack(b)), M{k: v})}, 32) != nil {
			t.Fatal("invalid evidence accepted", k)
		}
	}
	points := []M{{"id": "p"}, {"id": "other"}}
	checked := M{"p": M{"key": b}}
	stats := idx.summary(points, checked)
	family := maps(stats["families"])[0]
	if num(family, "shared_units", 0) != 12 || num(family, "variant_units", 0) != 4 {
		t.Fatal("bad denominator")
	}
	expected := M{"point_id": "p", "checked_units": 32, "related_units": 3, "conflict_units": 1, "uncertain_units": 1}
	if pack(maps(stats["rules"])[0]) != pack(expected) || num(maps(stats["rules"])[1], "checked_units", -1) != 0 {
		t.Fatal("bad counters")
	}
	// A partial report must not expose unselected points or an internal field.
	stats["private"] = "hidden"
	maps(stats["rules"])[0]["summary"] = "hidden"
	view := unpack(pack(M{"index_summary": stats, "points": points[:1]}))
	exposeEvidenceIndex(view)
	if len(maps(object(view["evidence_index"])["rules"])) != 1 || strings.Contains(pack(view), "hidden") || strings.Contains(pack(view), "other") || view["index_summary"] != nil {
		t.Fatal("leaked retry")
	}
	for _, legacy := range []M{{}, {"index_summary": M{"version": 2}}} {
		exposeEvidenceIndex(legacy)
		if len(legacy) != 0 {
			t.Fatal("legacy or unknown version should omit stats")
		}
	}
}

func TestIndexStructuralBoundariesAndContextCounts(t *testing.T) {
	for _, kind := range []string{"shape", "repeated", "different", "missing", "contract"} {
		set := indexSample()
		switch kind {
		case "shape":
			set.reviewFacts[13].original.seg["locator_type"] = "pdf_page"
		case "repeated":
			for i := 0; i < 16; i++ {
				set.reviewFacts[i].original.text = "相同占位"
			}
		case "different":
			for i := 8; i < 16; i++ {
				set.reviewFacts[i].original.text = fmt.Sprint(i)
			}
		case "missing":
			set.files[1]["checkbox_state"] = "pending"
		case "contract":
			for i := 8; i < 16; i++ {
				set.reviewFacts[i].original.contract = true
			}
		}
		if len(buildEvidenceIndex(set, nil).families) > 0 {
			t.Fatal("false alignment", kind)
		}
	}
	set := indexSample()
	idx := buildEvidenceIndex(set, nil)
	r := M{"point_id": "p", "first": 0, "batch": 1, "marks": "CN", "group_ends": []int{5, 8}, "first_group": 0, "citations": []M{{"index": 2, "class": "C"}, {"index": 3, "class": "U"}}}
	stats := idx.summary([]M{{"id": "p"}}, M{"p": M{"k": r}})
	counts := maps(stats["rules"])[0]
	if num(counts, "checked_units", 0) != 8 || num(counts, "related_units", 0) != 5 || num(counts, "conflict_units", 0) != 1 || num(counts, "uncertain_units", 0) != 1 {
		t.Fatal(counts)
	}
}

func TestIndexHeaderCompressionOnlyWithinOneTable(t *testing.T) {
	header := []string{strings.Repeat("合成多行表头", 28)}
	var rows []M
	for i := 1; i <= 5; i++ {
		rows = append(rows, M{"unit": i, "file": 1, "table": M{"id": "t", "kind": "form", "headers": header, "row": i}, "text": fmt.Sprint(i)})
	}
	rows[2]["file"] = 2
	rows[3]["table_pending"] = true
	object(rows[4]["table"])["id"] = "other"
	before := pack(rows)
	next, ok := compactHeaders(rows)
	if !ok || pack(rows) != before || len(next) != len(rows) {
		t.Fatal("not immutable")
	}
	for i, r := range next {
		meta := object(r["table"])
		if (i == 1) != (meta["headers"] == nil && num(meta, "headers_from", 0) == 1) || meta["row"] != i+1 || r["text"] != rows[i]["text"] {
			t.Fatal("cross-table header link", i)
		}
	}
	for _, kind := range []string{"score", "uncertain", "checklist", ""} {
		for _, row := range rows {
			object(row["table"])["kind"] = kind
		}
		if _, shared := compactHeaders(rows); shared {
			t.Fatal("shared unresolved or score metadata", kind)
		}
	}
}

func TestPendingScoreEvidenceCannotAloneProveMissingOrFailure(t *testing.T) {
	set, _, ws := sampleGroups(t)
	first := ws[0].key
	idx := buildEvidenceIndex(set, M{"tables": []M{{"id": "w1", "parse_version_id": "v1", "file_id": "0", "state": "pending"}}})
	idx.bindWindows(ws)
	if !idx.units[0].pending || idx.units[43].pending || first == ws[0].key {
		t.Fatal("table context leaked or not bound")
	}
	p := M{"id": "p"}
	input := M{"evidence": []M{idx.units[0].payload, idx.units[43].payload, {"file": 2, "scope_only": true}, {"file": 1}}}
	for _, v := range []string{"missing", "fail", "pass", "not_applicable", "doubt"} {
		row := finding(p, v, "ai", "", "原判", "", []M{{"quote": "原文"}})
		reply := unpack(`{"citations":[1,2,3]}`)
		got := checkTableBasis(p, row, reply, input)
		if str(got, "verdict") != "doubt" || len(maps(got["citations"])) != 1 || v != "doubt" && !flag(got, "synthesis_review_required") {
			t.Fatal("pending table not guarded")
		}
		reply = unpack(`{"citations":[{"index":1},{"index":4}]}`)
		if checkTableBasis(p, row, reply, input)["verdict"] != v {
			t.Fatal("discarded independent source")
		}
	}
	err := sampleGrid(t, []string{"样例数据", "0", "2", "3", "4", "5", "6", "7"}).accountColumns(tableMapping{Auxiliary: []int{2, 3, 8}})
	hint := tableColumnHint(err)
	if !strings.Contains(hint.Error(), "[4,5,6,7]") || !strings.Contains(hint.Error(), "levels") || strings.Contains(hint.Error(), "样例数据") {
		t.Fatal("retry hint not safe or precise")
	}
	if _, code, _ := validationDetail(hint); code != "table_unmapped_numeric_cols" {
		t.Fatal("lost diagnostic")
	}
}

func TestIndexedCompactSynthesisPreservesOriginsAndDoubts(t *testing.T) {
	tail := strings.Repeat("共同说明甲😃乙。", 26)
	var rows []M
	for i := 1; i <= 7; i++ {
		row := M{"index": i, "unit": 11 + i, "file": 1, "batch": 2, "start": 3, "position": fmt.Sprint(i),
			"contract": false, "text": fmt.Sprintf("第%d条，%s", i, tail)}
		switch i {
		case 1:
			row["conflict"] = true
		case 2:
			row["uncertain"] = true
		case 4:
			row["scope_only"] = true
		case 5:
			row["file"], row["contract"] = 2, true
		case 6:
			row["text"] = "☑第6条，" + tail
		case 7:
			row["file"] = 3
		}
		rows = append(rows, row)
	}
	in := M{"evidence": rows, "file_inventory": []M{{"ref": 1, "contract": false}, {"ref": 2, "contract": true}, {"ref": 3, "contract": false}}}
	before := pack(in)
	r := synthesisRequest{"prompt", in, in}
	if r.compactOrigins().shareEndings().payload["shared_endings"] != nil || pack(in) != before {
		t.Fatal("text changed before section review")
	}
	in["section_findings"] = []M{{"section": 1}}
	before = pack(in)
	compact := r.compactOrigins().shareEndings()
	wire := unpack(pack(compact.payload))
	if pack(in) != before || str(object(wire["shared_endings"]), "1") != tail || len(object(wire["shared_endings"])) != 1 {
		t.Fatal("cross-file ending or canonical mutation")
	}
	for i, row := range maps(wire["evidence"]) {
		original := rows[i]
		got := str(row, "text")
		if i < 3 {
			got = str(row, "text_prefix") + tail
		} else if row["text_prefix"] != nil {
			t.Fatal("context changed", i)
		}
		if got != str(original, "text") || row["conflict"] != original["conflict"] || row["scope_only"] != original["scope_only"] {
			t.Fatal(i)
		}
		origin := wire["origins"].([]any)[i]
		uncertain := 0
		if i == 1 {
			uncertain = 1
		}
		if pack(origin) != pack([]any{i + 12, 2, 3, fmt.Sprint(i + 1), uncertain}) {
			t.Fatal("wrong origin", i)
		}
	}
	row := checkUncertainty(M{"id": "p"}, M{"verdict": "pass"}, unpack(`{"citations":[1]}`), maps(compact.input["evidence"]), nil)
	if str(row, "verdict") != "doubt" {
		t.Fatal("dropped doubt")
	}
	rows[0]["text"] = str(rows[0], "text") + "异"
	if r.compactOrigins().shareEndings().payload["shared_endings"] != nil {
		t.Fatal("changed ending reused")
	}
	for i := 0; i < 3; i++ {
		rows[i]["text"] = fmt.Sprint(i) + strings.Repeat("甲", 320) + []string{"正常", "未闭环", "正常"}[i] + strings.Repeat("乙", 256)
	}
	encoded := r.compactOrigins().shareEndings()
	ending := str(object(encoded.payload["shared_endings"]), "1")
	if ending == "" || pack(encoded.payload) == pack(encoded.input) {
		t.Fatal("long repeated text could not fit")
	}
	for i, r := range maps(encoded.payload["evidence"])[:3] {
		if str(r, "text_prefix")+ending != str(rows[i], "text") {
			t.Fatal("lost middle counterexample")
		}
	}
	rows[0]["contract"] = true
	if r.compactOrigins().payload["origins"] != nil {
		t.Fatal("ambiguous inventory")
	}
	rows[0]["contract"] = false
	rows[0]["table"] = M{"id": "1"}
	if r.compactOrigins().payload["origins"] != nil {
		t.Fatal("compressed table as paragraphs")
	}
}

func TestIndexLegacyTextDoesNotGainASelectionReceipt(t *testing.T) {
	file := M{"id": "a", "name": "old.txt", "parse_status": "parsed", "parse_version_id": "pv"}
	report := M{"materials": []M{file}}
	coverage := M{"state": "complete", "files": []M{{"id": "a", "status": "complete"}}}
	before := pack([]M{file, coverage})
	exposeAuditSelections(file)
	applySelectionCoverage(report, coverage)
	if pack([]M{file, coverage}) != before {
		t.Fatal("unrecorded result inferred from legacy text")
	}
	file["warnings"] = []string{"复选框待核"}
	exposeAuditSelections(file)
	applySelectionCoverage(report, coverage)
	if str(file, "checkbox_state") != "pending" || str(coverage, "state") != "incomplete" {
		t.Fatal("missing manual review")
	}
}

func TestFormChecklistComparisonRetainsAllVariants(t *testing.T) {
	set := indexSample()
	for i := 0; i < 16; i++ {
		kind := "form"
		if i >= 8 {
			kind = "checklist"
		}
		set.reviewFacts[i].original.seg["_table_context"] = M{"id": "grid", "kind": kind, "row": i%8 + 1}
	}
	idx := buildEvidenceIndex(set, nil)
	if len(idx.families) != 1 {
		t.Fatal("same physical form lost its counterpart")
	}
	for _, shared := range idx.families[0].shared {
		if shared {
			t.Fatal("different table kinds reported as identical")
		}
	}
	plan := &ruleEvidence{marks: []byte("SNNNNNNNNNNNNNNN"), required: make([]bool, 16)}
	if len(idx.comparisons(plan)) != 1 || !plan.required[0] || !plan.required[8] {
		t.Fatal("comparison discarded an original")
	}
	for i := 8; i < 16; i++ {
		tableContext(set.reviewFacts[i].original)["kind"] = "ledger"
	}
	if len(buildEvidenceIndex(set, nil).families) != 0 {
		t.Fatal("unrelated semantics merged")
	}
}

func TestScoreDependenciesInvalidateOnlyTheirOwnWindow(t *testing.T) {
	set := indexSample()
	set.passages[0].seg["_table_context"] = M{"id": "grid", "kind": "score"}
	t1 := M{"file_id": "1", "parse_version_id": "pv", "id": "grid", "kind": "score", "state": "complete", "items": []M{{"judgment": "support"}}}
	review := M{"tables": []M{t1}}
	keys := func() string {
		windows := []strictWindow{{key: "first", sources: set.passages[:1]}, {key: "other", first: 1, sources: set.passages[1:2]}}
		buildEvidenceIndex(set, review).bindWindows(windows)
		return windows[0].key + windows[1].key
	}
	before := keys()
	maps(t1["items"])[0]["judgment"] = "conflict"
	after := keys()
	if before[:64] == after[:64] || before[64:] != after[64:] {
		t.Fatal("incorrect score dependency scope")
	}
}
