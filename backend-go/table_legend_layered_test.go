package main

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

func layeredLegendGrid(t *testing.T, rows ...[]string) (*nativeTable, evidenceSet) {
	t.Helper()
	_, set := nativeLegendSample(t, rows...)
	set.layered = true
	for i := range set.passages {
		set.passages[i].layered = true
	}
	return nativeTables(set)[0], set
}

func legendReply(grid *nativeTable, headers []int, row int, definitions map[string]string) M {
	var legends []M
	for _, k := range grid.symbols {
		n := row
		if definitions[k.Symbol] == "" {
			n = 0
		}
		legends = append(legends, M{"column": k.Column, "symbol": k.Symbol, "row": n, "quote": definitions[k.Symbol]})
	}
	return M{"kind": "ledger", "reason": "合成记录表", "headers": headers, "legends": legends}
}

func layeredLegendMap(t *testing.T, grid *nativeTable, set *evidenceSet, reply M) M {
	t.Helper()
	m, err := grid.mapping(reply)
	if err != nil {
		t.Fatal(err)
	}
	report := M{}
	if err := grid.applyMapping(report, m); err != nil {
		t.Fatal(err)
	}
	applyTableLegendSemantics(set, []*nativeTable{grid})
	return report
}

func TestTableLegendLayeredDefinitions(t *testing.T) {
	for _, tc := range []struct {
		header, first, second, yes, no, before string
		checked, unchecked                     int
	}{
		{"√表示发生，○表示不涉及", "○", "○", "", "○表示不涉及", "1", 0, 0},
		{"√表示发生，○表示不涉及", "", "", "", "", "1", 0, 0},
		{"√表示已执行，☐表示未执行", "√", "☐", "√表示已执行", "☐表示未执行", "10", 1, 1},
		{"□表示未执行", "□", "□", "", "□表示未执行", "0", 0, 2},
		{"☐表示未执行", "", "", "", "", "0", 0, 0},
		{"√=发生，○=不涉及", "√", "○", "√=发生", "○=不涉及", "1", 1, 0},
		{"“√”表示发生，○表示不涉及", "√", "○", "“√”表示发生", "○表示不涉及", "1", 1, 0},
		{"√→发生，○→不涉及", "√", "○", "√→发生", "○→不涉及", "1", 1, 0},
		{"发生打√，不涉及打○", "√", "○", "发生打√", "不涉及打○", "1", 1, 0},
		{"甲（○到场，√远程）", "√", "○", "√远程", "○到场", "1", 1, 0},
	} {
		t.Run(tc.header+tc.first, func(t *testing.T) {
			grid, set := layeredLegendGrid(t, []string{"对象", tc.header}, []string{"甲", tc.first}, []string{"乙", tc.second})
			old := set
			reply := legendReply(grid, []int{1}, 1, map[string]string{"√": tc.yes, "○": tc.no, "☐": tc.no, "□": tc.no})
			report := layeredLegendMap(t, grid, &set, reply)
			header := set.passages[0]
			stats := object(set.files[0]["checkbox_review"])
			if str(report, "state") != "complete" || selectionSequence(old.passages[0]) != tc.before || selectionSequence(header) != "" ||
				num(stats, "checked", -1) != tc.checked || num(stats, "unchecked", -1) != tc.unchecked ||
				len(maps(tableContext(header)["legend_examples"])) != len(tc.before) || header.text != old.passages[0].text {
				t.Fatalf("header=%q checked=%d unchecked=%d", selectionSequence(header), num(stats, "checked", -1), num(stats, "unchecked", -1))
			}
			for _, group := range maps(report["symbols"]) {
				if str(group, "symbol") == "√" && tc.checked == 0 {
					t.Fatal("fabricated a row with a checked answer")
				}
			}
			row := M{"id": str(old.files[0], "id"), "checkbox_review": stats}
			if pack(tableCoverageReview(M{"layered_synthesis": true}, old.files[0], row)) != pack(stats) ||
				pack(tableCoverageReview(M{}, old.files[0], row)) != pack(old.files[0]["checkbox_review"]) {
				t.Fatal("new and historical coverage diverged from their own counts")
			}
		})
	}
}

func TestTableLegendLayeredComplexAnchors(t *testing.T) {
	defs := map[string]string{"√": "√表示发生", "○": "○表示不涉及"}
	for _, kind := range []string{"merged", "footer", "subheader"} {
		t.Run(kind, func(t *testing.T) {
			rows := [][]string{{"事项", "√表示发生，○表示不涉及"}, {"甲", "√"}, {"乙", "○"}}
			header, anchor, cell, first := []int{1}, 1, "R1C2", 2
			switch kind {
			case "merged":
				rows[0] = []string{"√表示发生，○表示不涉及", ""}
				cell = "R1C1"
			case "footer":
				rows[0] = []string{"事项", "结果"}
				rows = append(rows, []string{"", "备注：√表示发生，○表示不涉及"})
				anchor, cell = 4, "R4C2"
			case "subheader":
				rows = slices.Insert(rows, 1, []string{"项目", "√"})
				header, first = []int{1, 2}, 3
			}
			grid, set := layeredLegendGrid(t, rows...)
			if kind == "merged" {
				maps(object(object(set.passages[0].seg["locator_meta"])["table"])["cells"])[0]["colspan"] = 2
				grid = nativeTables(set)[0]
			}
			report := layeredLegendMap(t, grid, &set, legendReply(grid, header, anchor, defs))
			if len(maps(report["symbols"])) != 2 || selectionSequence(set.passages[anchor-1]) != "" ||
				num(object(set.files[0]["checkbox_review"]), "checked", -1) != 1 {
				t.Fatal("the explanation or subheading was counted as an answer")
			}
			for _, group := range maps(report["symbols"]) {
				want := first
				if str(group, "symbol") == "○" {
					want++
				}
				if !slices.Equal(group["rows"].([]int), []int{want}) || str(object(group["legend"]), "cell") != cell ||
					str(object(group["example"]), "cell") != fmt.Sprintf("R%dC2", want) {
					t.Fatalf("invalid data row or citation: %v", group)
				}
			}
		})
	}
}

func TestTableLegendLayeredWindowHeader(t *testing.T) {
	rows := [][]string{{"表名"}, {"附表"}, {"项目说明"}, {"记录日期"}, {"编号"}, {"单位"}, {"事项", "√表示发生，○表示不涉及"}}
	for i := 0; i < 90; i++ {
		rows = append(rows, []string{strings.Repeat("原文", 13), []string{"√", "○"}[i%2]})
	}
	grid, _ := layeredLegendGrid(t, rows...)
	model := M{"max_tokens": 660, "context_window": 5400}
	jobs, finish, err := grid.mappingJobs(M{}, model)
	if err != nil || len(jobs) < 2 {
		t.Fatalf("fixture not partitioned: %v", err)
	}
	seen := map[int]bool{}
	for _, job := range jobs {
		if utf8.RuneCountInString(pack(job.input))+62 > synthesisBudget(model, job.prompt) {
			t.Fatal("window over budget")
		}
		reply := legendReply(grid, []int{7}, 7, map[string]string{"√": "√表示发生", "○": "○表示不涉及"})
		if err := job.validate(reply); err != nil {
			t.Fatal(err)
		}
		job.accept(reply, nil)
		for _, row := range maps(job.input["rows"]) {
			n := num(row, "row", 0)
			if seen[n] {
				t.Fatal("duplicate owner")
			}
			seen[n] = true
		}
	}
	if len(seen) != len(rows) || finish(M{}) != nil {
		t.Fatal("missing rows or conflicting windows")
	}
}

func TestTableLegendLayeredPreserveAmbiguous(t *testing.T) {
	for _, title := range []string{"√远程", "☐远程 √现场", "√表示发生，☐实际选项", "☐表示未发生，√已确认", "√表示发生，√表示未发生"} {
		grid, set := layeredLegendGrid(t, []string{"对象", title}, []string{"甲", "记录"})
		before := selectionSequence(set.passages[0])
		layeredLegendMap(t, grid, &set, legendReply(grid, []int{1}, 1, nil))
		if before == "" || selectionSequence(set.passages[0]) != before {
			t.Fatalf("ambiguous answer removed from %q", title)
		}
	}
	for _, kind := range []string{"manual", "unknown", "pending", "unresolved", "wrong totals", "misplaced", "injected header"} {
		t.Run(kind, func(t *testing.T) {
			grid, set := layeredLegendGrid(t, []string{"对象", "√表示发生，☐表示未发生"}, []string{"甲", "√"}, []string{"乙", "☐"})
			defs := map[string]string{"√": "√表示发生", "☐": "☐表示未发生"}
			meta := object(set.passages[0].seg["locator_meta"])
			box := maps(meta["checkboxes"])[1]
			headers := []int{1}
			switch kind {
			case "manual":
				box["decision"] = M{"state": "unchecked"}
			case "unknown":
				box["state"] = "unknown"
			case "pending":
				meta["checkbox_pending"] = true
				defs = nil
			case "unresolved":
				delete(defs, "☐")
			case "wrong totals":
				object(set.files[0]["checkbox_review"])["unchecked"] = 10
			case "misplaced":
				box["offset"] = 0
			case "injected header":
				headers = []int{}
				set.passages[0].seg["_table_header"] = true
				defs = nil
			}
			before := selectionSequence(set.passages[0])
			report := layeredLegendMap(t, grid, &set, legendReply(grid, headers, 1, defs))
			if selectionSequence(set.passages[0]) != before || (defs == nil || kind == "unresolved") && str(report, "state") != "pending" {
				t.Fatal("indeterminate header was silently accepted")
			}
		})
	}
	grid, set := layeredLegendGrid(t, []string{"对象", "√表示发生"}, []string{"甲已完成", "√"}, []string{"乙", "√"})
	out := layeredLegendMap(t, grid, &set, legendReply(grid, []int{1, 2}, 1, map[string]string{"√": "√表示发生"}))
	if selectionSequence(set.passages[1]) != "1" || pack(maps(out["symbols"])[0]["rows"]) != "[2,3]" {
		t.Fatal("a header claim erased a service record")
	}
}

func TestTableLegendLayeredInvalidBindings(t *testing.T) {
	for _, kind := range []string{"merged across fields", "contradictory note", "unlabelled footer", "partial meaning", "legacy footer"} {
		t.Run(kind, func(t *testing.T) {
			title, foot, anchor, quote := "结果", "备注：√表示发生", 4, "√表示发生"
			switch kind {
			case "merged across fields":
				title, anchor = "√表示发生", 1
			case "contradictory note":
				title = "√表示没发生"
			case "unlabelled footer":
				foot = "√表示发生"
			case "partial meaning":
				quote = "√表示发"
			}
			grid, set := layeredLegendGrid(t, []string{"事项", title, ""}, []string{"甲", "√", "√"}, []string{"乙", "○", "○"}, []string{"", foot})
			if kind == "merged across fields" {
				maps(object(object(set.passages[0].seg["locator_meta"])["table"])["cells"])[1]["colspan"] = 2
				grid = nativeTables(set)[0]
			}
			if kind == "legacy footer" {
				for _, r := range grid.rows {
					r.src.layered = false
				}
				grid.findSymbols()
			}
			if len(grid.symbols) != 4 {
				t.Fatal("the test must include two independently referenced symbol columns")
			}
			if _, err := grid.mapping(legendReply(grid, []int{1}, anchor, map[string]string{"√": quote})); err == nil {
				t.Fatal("accepted ambiguous or unsupported symbol binding")
			}
		})
	}
}

func TestTableLegendLayeredLongFooter(t *testing.T) {
	rows := [][]string{{"对象", "记录"}}
	for i := 0; i < 80; i++ {
		rows = append(rows, []string{"原文", "√"})
	}
	rows = append(rows, []string{"", "图例：√表示已执行"})
	grid, _ := layeredLegendGrid(t, rows...)
	model := M{"max_tokens": 500, "context_window": 4200}
	jobs, finish, err := grid.mappingJobs(M{}, model)
	if err != nil || len(jobs) < 2 {
		t.Fatalf("missing windows: %v", err)
	}
	for _, job := range jobs {
		if utf8.RuneCountInString(pack(job.input))+62 > synthesisBudget(model, job.prompt) {
			t.Fatal("window over budget")
		}
		n := 0
		for _, key := range []string{"rows", "context_rows"} {
			for _, r := range maps(job.input[key]) {
				if num(r, "row", 0) == len(rows) {
					n++
				}
			}
		}
		if n != 1 {
			t.Fatalf("footer visible %d times", n)
		}
		reply := legendReply(grid, []int{1}, len(rows), map[string]string{"√": "√表示已执行"})
		if err := job.validate(reply); err != nil {
			t.Fatal(err)
		}
		job.accept(reply, nil)
	}
	if err := finish(M{}); err != nil {
		t.Fatal(err)
	}
}

func TestTableLegendLayeredWideAndEmpty(t *testing.T) {
	rows := [][]string{{"表名"}, {"说明"}, {"周期"}, {"对象"}, {"时间"}, {"单位"}, {"事项", "√表示发生，○表示不涉及"}}
	for i := 0; i < 72; i++ {
		rows = append(rows, []string{"原文", ""})
	}
	grid, set := layeredLegendGrid(t, rows...)
	model := M{"max_tokens": 500, "context_window": 4200}
	legacy, _ := nativeLegendSample(t, rows...)
	for _, g := range []*nativeTable{legacy, grid} {
		windows, err := g.partitions(model, M{})
		if err != nil || len(windows) < 2 {
			t.Fatalf("window plan: %v", err)
		}
		if len(windows[1].context) != map[bool]int{false: 6, true: 7}[g.layeredSymbols()] || len(g.symbols) != 0 {
			t.Fatal("lost a zero-use definition or changed the legacy prefix")
		}
	}
	orig := object(object(set.passages[6].seg["locator_meta"])["table"])
	orig["width"] = 16384
	maps(orig["cells"])[1]["colspan"] = 16383
	grid = nativeTables(set)[0]
	layeredLegendMap(t, grid, &set, legendReply(grid, []int{7}, 7, nil))
	if selectionSequence(set.passages[6]) != "" {
		t.Fatal("a wide explanatory span generated an answer")
	}
}
