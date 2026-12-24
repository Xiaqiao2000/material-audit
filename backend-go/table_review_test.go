package main

import (
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"
)

func sampleGrid(tb testing.TB, rows ...[]string) *nativeTable {
	tb.Helper()
	table := &nativeTable{id: "sheet:X", file: M{"id": "test", "parse_version_id": "v1"}}
	for i, fields := range rows {
		var cells []M
		var text string
		for j, v := range fields {
			if v == "" {
				continue
			}
			if text != "" {
				text += " | "
			}
			start := utf8.RuneCountInString(text)
			text += v
			cells = append(cells, M{"column": j + 1, "start": start, "end": utf8.RuneCountInString(text)})
		}
		grid := M{"id": table.id, "width": len(fields), "row": i + 1, "cells": cells}
		meta := M{"row": i + 1, "table": grid}
		seg := M{"id": fmt.Sprintf("s%d", i+1), "text": text, "locator_meta": meta}
		table.add(passage{file: table.file, seg: seg, text: text}, meta, grid)
	}
	table.bind()
	if table.issue != "" {
		tb.Fatal(table.issue)
	}
	return table
}

func TestScoreExactLiterals(t *testing.T) {
	for _, v := range []string{"", ".", "—", "1e2", "2-3", "4/5", "0x12", "3%", "4.5 6", "2.1.3", "2.", "6分"} {
		if scoreNumber(v) != nil {
			t.Errorf("invalid score accepted %q", v)
		}
	}
	if exactScore(scoreNumber("２．７５０")) != "2.75" || exactScore(scoreNumber("０")) != "0" {
		t.Fatal("literal conversion")
	}
	for _, sample := range [][2]string{{"（12.5分）", "2.5分"}, {"（12.50分）", "12.5"}, {"3%", "3"}, {"30 %", "30 "}, {"3至5", "3至5"}, {"10扣10", "10"}, {"—", "8"}, {"15", "15"}, {"20分", "20"}} {
		if quotedCap(sample[0], sample[1]) != nil {
			t.Errorf("accepted ambiguous quote %q", sample)
		}
	}
	if exactScore(quotedCap("最多（１２．５分），另有5项", "（１２．５分）")) != "12.5" {
		t.Fatal("unique original fragment rejected")
	}
}

func TestTableReorderedGradesAndChoices(t *testing.T) {
	table := sampleGrid(t, []string{"结果", "🔖", "乙档", "填写", "项目", "甲档", "扣减"},
		[]string{"1.1", "1.5", "1.1", "☐甲档☑乙档", "合成 | 甲", "1.5", "0.4"},
		[]string{"2.2", "2.5", "2.2", "甲档", "合成乙", "2.5", "0.2"},
		[]string{"3.3", "", "", "", "汇总", "", ""})
	m := tableMapping{Kind: "score", Calculation: "sum", Headers: []int{1}, Total: []int{4, 1}, Groups: []scoreGroup{{Item: 5, Actual: 1, Limit: 2, Choice: 4, Deduction: 7, Levels: []int{6, 3}, Rows: []int{2, 3}}}}
	out, err := table.score(m)
	if err != nil {
		t.Fatal(err)
	}
	if exactScore(out.amount) != "3.3" || len(out.notes) != 2 || len(out.pending) != 0 || str(out.items[0], "level") != "乙档" || str(out.items[0], "level_source") != "selected" || len(stringsOf(out.items[1]["differences"])) != 2 {
		t.Fatal("grade, deduction or totals")
	}
	for _, c := range maps(out.items[0]["citations"]) {
		var n, col int
		if _, err := fmt.Sscanf(str(c, "cell"), "R%dC%d", &n, &col); err != nil {
			t.Fatal(err)
		}
		if got := string([]rune(table.index[n].src.text)[num(c, "start", -1):num(c, "end", -1)]); got != str(c, "quote") {
			t.Fatal("offset mismatch")
		}
	}
	for _, choice := range []string{"☐甲档☐乙档", "☑甲档☑乙档", "☑乙档[?]甲档", "未知", ""} {
		table.cell(2, 4).text = choice
		got, err := table.score(m)
		if err != nil || len(got.pending) == 0 || str(got.items[0], "level") != "" {
			t.Fatalf("choice %q must stay pending", choice)
		}
	}
	m.Groups[0].Choice = 0
	table.cell(2, 6).text = "1.1"
	got, err := table.score(m)
	if err != nil || len(got.pending) == 0 || str(got.items[0], "level") != "" {
		t.Fatal("grade tie must not be guessed")
	}
}

func TestTablePercentageAndDeduction(t *testing.T) {
	table := sampleGrid(t, []string{"事项", "权重", "基数", "实际"}, []string{"一", "25%", "10", "9"}, []string{"二", "75", "20", "18"}, []string{"汇总", "", "", "90"})
	m := tableMapping{Kind: "score", Calculation: "weighted", Headers: []int{1}, Total: []int{4, 4}, Groups: []scoreGroup{{Item: 1, Weight: 2, Limit: 3, Actual: 4, Rows: []int{2, 3}}}}
	out, err := table.score(m)
	if err != nil || exactScore(out.amount) != "90" || len(out.pending)+len(out.notes) != 0 {
		t.Fatal("percent points", err)
	}
	table.cell(2, 2).text = "0.25"
	if bad, e := table.score(m); e == nil && len(bad.pending) == 0 {
		t.Error("ambiguous unit must not silently change a weighted score")
	}
	table.cell(2, 2).percent = true
	if real, e := table.score(m); e != nil || exactScore(real.amount) != "90" {
		t.Error("Excel cached percentage style lost")
	}
	table.cell(2, 2).percent = false
	table.cell(2, 2).text = "26%"
	if bad, e := table.score(m); e == nil && len(bad.pending) == 0 {
		t.Error("incomplete or excessive weights must be checked")
	}
}

func TestTableRowAndColumnCoverage(t *testing.T) {
	table := sampleGrid(t, []string{"值", "约束", "条目", "序号"}, []string{"2", "2", "上", "1"}, []string{"0", "3", "中", "2"}, []string{"5", "5", "末", "3"}, []string{"7", "", "共", ""})
	m := tableMapping{Kind: "score", Reason: "按表头", Calculation: "sum", Headers: []int{1}, Total: []int{5, 1}, Groups: []scoreGroup{{Item: 3, Actual: 1, Limit: 2, Rows: []int{2, 3, 4}}}}
	if table.accountColumns(m) == nil {
		t.Error("unmapped numeric column accepted")
	}
	m.Auxiliary = []int{4}
	if err := table.accountColumns(m); err != nil {
		t.Fatal(err)
	}
	if _, err := table.score(m); err != nil {
		t.Fatal(err)
	}
	for _, rows := range [][]int{{2, 4}, {2, 3, 3, 4}, {2, 3}, {2, 3, 4, 6}, {3, 4}} {
		m.Groups[0].Rows = rows
		if _, err := table.score(m); err == nil {
			t.Errorf("missing or invalid row %v", rows)
		}
	}
	m.Groups[0].Rows = []int{2, 4}
	table.index[3].cells = table.index[3].cells[1:]
	if _, err := table.score(m); err == nil {
		t.Error("blank score to left of item treated as filled")
	}
	m.Groups[0].Rows = []int{2, 3}
	table.index[3].cells = append([]*gridCell{{row: 3, lastRow: 3, col: 1, lastCol: 1, text: "0"}}, table.index[3].cells...)
	table.index[4].cells = table.index[4].cells[1:]
	if _, err := table.score(m); err == nil {
		t.Error("trailing blank score missed")
	}
}

func TestGridSumCannotHideOmission(t *testing.T) {
	table := sampleGrid(t, []string{"事项", "分值", "记载"}, []string{"甲", "5", "1"}, []string{"乙", "5", "1"}, []string{"总计", "", "2"})
	m := tableMapping{Kind: "score", Calculation: "sum", Headers: []int{1}, Total: []int{4, 3}, Groups: []scoreGroup{{Item: 1, Limit: 2, Actual: 3, Rows: []int{2, 3}}}}
	total := table.cell(4, 3)
	for i, coverage := range [][][4]int{{{2, 3, 3, 3}}, {{2, 3, 2, 3}, {2, 3, 2, 3}}, {{2, 3, 2, 3}}, {{2, 2, 3, 3}}, {{2, 3, 4, 3}}} {
		total.sums = coverage
		got, err := table.score(m)
		if err != nil || flag(got.totals[0], "formula_matches") != (i == 0) || (len(got.notes) == 0) != (i == 0) {
			t.Fatalf("wrong formula verification %d", i)
		}
	}
	total.sums = [][4]int{{2, 3, 3, 3}}
	total.text = "3"
	out, _ := table.score(m)
	if len(out.notes) != 1 || !strings.Contains(out.notes[0], "复算") {
		t.Fatal("stale cached total not checked")
	}
	total.pending = true
	out, _ = table.score(m)
	if len(out.pending) == 0 {
		t.Fatal("missing cached value not marked")
	}
}

func TestGridLegacyAndProgress(t *testing.T) {
	set := evidenceSet{passages: []passage{{file: M{"id": "a"}, seg: M{"locator_type": "xlsx_cell", "locator_meta": M{"row": 2}, "text": "1 | 2"}}}}
	tabs := nativeTables(set)
	if len(tabs) != 1 || !tabs[0].legacy || tabs[0].issue == "" {
		t.Fatal("legacy version not identified")
	}
	data := M{"table_state": "running", "table_review": M{"tables": []M{{"file_id": "a", "state": "running"}}}}
	cov := M{"state": "complete", "files": []M{{"id": "a", "status": "complete"}, {"id": "b", "status": "complete"}}}
	applyTableCoverage(data, cov, true)
	if !tableGap(data) || str(cov, "state") != "incomplete" || num(cov, "reviewed_files", 0) != 1 || len(tableApprovalItems(data)) != 1 {
		t.Fatal("unfinished mapping counted complete")
	}
	old := M{"state": "complete"}
	applyTableCoverage(M{}, old, true)
	if str(old, "state") != "complete" || len(old) != 1 {
		t.Error("historical snapshot changed")
	}
}

func TestTablePartitionRetainsOriginsAndScopes(t *testing.T) {
	lines := [][]string{{"地区", "考评项", "计分", "上限"}}
	for i := 0; i < 90; i++ {
		group := ""
		if i == 10 {
			group = "批次归属"
		}
		lines = append(lines, []string{group, fmt.Sprintf("记录%d", i) + strings.Repeat("文", 58), "1", "2"})
	}
	lines = append(lines, []string{"", "共", "90", ""})
	table := sampleGrid(t, lines...)
	table.cell(12, 1).lastRow = 91
	table.bind()
	model := M{"max_tokens": 660, "context_window": 5400}
	for _, scenario := range []string{"normal", "cross", "changed", "missing"} {
		report := M{"state": "running"}
		jobs, finish, planErr := table.mappingJobs(report, model)
		if planErr != nil {
			t.Fatal(planErr)
		}
		if len(jobs) < 3 {
			t.Fatal("not partitioned", len(jobs))
		}
		checked := map[int]bool{}
		for i, j := range jobs {
			rows := maps(j.input["rows"])
			if utf8.RuneCountInString(pack(j.input))+62 > synthesisBudget(model, j.prompt) {
				t.Fatal("oversized input")
			}
			if i > 0 {
				refs := map[int]bool{}
				for _, r := range maps(j.input["context_rows"]) {
					refs[num(r, "row", 0)] = true
				}
				start := num(rows[0], "row", 0)
				if !refs[1] || start > 12 && start < 92 && !refs[12] {
					t.Fatal("missing header or origin", i, start)
				}
			}
			rs := []int{}
			total := []int{}
			for _, r := range rows {
				n := num(r, "row", 0)
				if checked[n] {
					t.Fatal("overlapping rows")
				}
				checked[n] = true
				if n == 92 {
					total = []int{92, 3}
				} else if n > 1 {
					rs = append(rs, n)
				}
			}
			g := M{"group": 1, "item": 2, "actual": 3, "limit": 4, "rows": rs}
			if i == 1 {
				switch scenario {
				case "cross":
					g["rows"] = append([]int{2}, rs...)
				case "missing":
					g["rows"] = rs[1:]
				case "changed":
					g["group"] = 0
				}
			}
			reply := M{"kind": "score", "headers": []int{1}, "reason": "按物理列定位", "groups": []M{g}, "total": total, "calculation": "sum"}
			err := j.validate(reply)
			if err != nil && !(i == 1 && (scenario == "cross" || scenario == "missing")) {
				t.Fatal(scenario, i, err)
			}
			j.accept(reply, err)
		}
		finish(M{})
		if len(checked) != len(lines) {
			t.Fatalf("only sent %d rows", len(checked))
		}
		if scenario == "normal" {
			if str(report, "computed") != "90" || len(maps(report["items"])) != 90 || str(report, "state") == "pending" {
				t.Fatalf("bad join: %s", pack(report["pending"]))
			}
		} else if str(report, "state") != "pending" {
			t.Errorf("allowed %s", scenario)
		}
	}
}

func TestTableDecisionRequiresIndependentOriginal(t *testing.T) {
	items := []M{{"cell": "R2C3"}}
	evidence := []passage{{contract: true}, {}, {}}
	check := func(j string, sources []int, scope map[string]map[int]bool) error {
		_, err := checkedJudgments(M{"results": []M{{"cell": "R2C3", "judgment": j, "reason": "引用", "sources": sources}}}, items, evidence, scope)
		return err
	}
	for _, refs := range [][]int{nil, {}, {1}, {2, 2}, {4}} {
		if check("support", refs, nil) == nil {
			t.Errorf("allowed evidence %v", refs)
		}
	}
	table := sampleGrid(t, []string{"执行日期", "人员"}, []string{"日期", "甲"})
	table.annotate(tableMapping{Kind: "ledger", Headers: []int{1}}, nil)
	evidence[1] = table.index[1].src
	if check("support", []int{2}, nil) == nil || check("support", []int{2, 3}, nil) != nil {
		t.Fatal("header must be context only")
	}
	evidence[1] = passage{text: unknownSelection}
	if check("support", []int{2}, nil) == nil {
		t.Error("unresolved option accepted as sole proof")
	}
	evidence[1].text = "工作已完成"
	scope := map[string]map[int]bool{"R2C3": {2: true, 3: true}}
	if check("support", []int{2}, scope) == nil || check("conflict", []int{2, 3}, scope) != nil || check("unrelated", []int{}, scope) == nil {
		t.Fatal("conflicting sources must be retained")
	}
}

func TestLedgerSharedQuantityIsOnePhysicalReference(t *testing.T) {
	table := sampleGrid(t, []string{"项", "计数"}, []string{"A", "12"}, []string{"B", ""}, []string{"C", ""}, []string{"D", "0"})
	table.cell(2, 2).lastRow = 4
	table.bind()
	table.annotate(tableMapping{Kind: "ledger", Headers: []int{1}}, nil)
	for n := 2; n <= 4; n++ {
		ctx := tableContext(table.index[n].src)
		if pack(object(ctx["through"])["R2C2"]) != "[4,2]" {
			t.Fatal("missing ownership", n)
		}
		if n != 2 && (table.anchor(n, 2) != nil || len(maps(table.index[n].src.seg["_table_origins"])) != 1) {
			t.Fatal("duplicate counted as physical value")
		}
	}
	if table.cell(5, 2).text != "0" || table.cell(5, 2).row != 5 {
		t.Fatal("zero inherited from prior group")
	}
	row := M{}
	recordJudgment(row, scoreDecision{Cell: "R2C4", Judgment: "support", Sources: []int{1, 2}}, []passage{table.index[3].src, table.index[4].src})
	count := 0
	for _, ref := range maps(row["citations"]) {
		if str(ref, "cell") == "R2C2" && str(ref, "quote") == "12" && str(ref, "segment_id") == "s2" {
			count++
		}
	}
	if count != 1 {
		t.Fatal("shared quantity must link to one source anchor", count)
	}
}

func TestCenterPartsKeepOriginalOffsets(t *testing.T) {
	table := sampleGrid(t, []string{"项目", "内容"}, []string{"甲", "内容 ☑已查 ☐未查"}, []string{"乙", strings.Repeat("单", 1000) + "☑正常"})
	table.annotate(tableMapping{Kind: "form", Headers: []int{1}}, nil)
	doc := M{"segments": []M{table.index[1].src.seg, table.index[2].src.seg, table.index[3].src.seg}}
	parts, err := centerParts(doc, 400, true)
	if err != nil || len(parts) < 4 {
		t.Fatal("bad windows", len(parts), err)
	}
	var content strings.Builder
	for _, part := range parts {
		for _, c := range part.tables {
			row := num(object(c["table"]), "row", 0)
			x := []rune(part.text)[num(c, "offset", -1):num(c, "end", -1)]
			start := num(c, "start", -1)
			if string(x) != string([]rune(table.index[row].src.text)[start:start+len(x)]) {
				t.Fatal("rewritten source")
			}
			if row == 3 {
				content.WriteString(string(x))
			}
		}
	}
	if content.String() != table.index[3].src.text {
		t.Fatal("missing end")
	}
	if _, e := centerParts(doc, 40, true); e == nil {
		t.Fatal("oversized context ignored")
	}
}
