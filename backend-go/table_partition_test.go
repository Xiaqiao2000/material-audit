package main

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

func TestJoinTableWindowsDeepCloneNoMutation(t *testing.T) {
	p0Rows := make([]int, 2, 16)
	p0Rows[0], p0Rows[1] = 2, 3
	p0Caps := make([]string, 2, 16)
	p0Caps[0], p0Caps[1] = "5分", "5分"
	p0 := &tableWindow{
		result: tableMapping{
			Kind:        "score",
			Calculation: "sum",
			Headers:     []int{1},
			Reason:      "批次1",
			Groups: []scoreGroup{
				{Item: 1, Actual: 2, Rows: p0Rows, Caps: p0Caps},
			},
		},
	}
	p1 := &tableWindow{
		result: tableMapping{
			Kind:        "score",
			Calculation: "sum",
			Headers:     []int{1},
			Total:       []int{6, 2},
			Reason:      "批次2",
			Groups: []scoreGroup{
				{Item: 1, Actual: 2, Rows: []int{4, 5}, Caps: []string{"10分", "10分"}},
			},
		},
	}

	joined, err := joinTableWindows([]*tableWindow{p0, p1})
	if err != nil {
		t.Fatalf("joinTableWindows failed: %v", err)
	}
	if !slices.Equal(joined.Groups[0].Rows, []int{2, 3, 4, 5}) {
		t.Fatalf("unexpected joined rows: %v", joined.Groups[0].Rows)
	}
	if !slices.Equal(joined.Groups[0].Caps, []string{"5分", "5分", "10分", "10分"}) {
		t.Fatalf("unexpected joined caps: %v", joined.Groups[0].Caps)
	}

	// Regression check (Bug #5a): parts[0].result must NEVER be mutated in place.
	if !slices.Equal(p0.result.Groups[0].Rows, []int{2, 3}) {
		t.Fatalf("parts[0].result.Groups[0].Rows was mutated in place: %v", p0.result.Groups[0].Rows)
	}
	if !slices.Equal(p0.result.Groups[0].Caps, []string{"5分", "5分"}) {
		t.Fatalf("parts[0].result.Groups[0].Caps was mutated in place: %v", p0.result.Groups[0].Caps)
	}
	if len(p0.result.Total) != 0 {
		t.Fatalf("parts[0].result.Total was mutated: %v", p0.result.Total)
	}
	// Mutating joined slices must also not affect parts[0].
	joined.Headers[0] = 99
	if p0.result.Headers[0] != 1 {
		t.Fatal("mutating joined.Headers mutated parts[0].result.Headers")
	}
}

func TestJoinTableWindowsCapsAlignment(t *testing.T) {
	// Bug #5b Case 1: Partition 1 has empty Caps while Partition 2 has Caps.
	p1Empty := &tableWindow{
		result: tableMapping{
			Kind:        "score",
			Calculation: "sum",
			Headers:     []int{1},
			Reason:      "p1",
			Groups:      []scoreGroup{{Item: 1, Actual: 2, Levels: []int{3, 4}, Rows: []int{2, 3, 4}, Caps: nil}},
		},
	}
	p2WithCaps := &tableWindow{
		result: tableMapping{
			Kind:        "score",
			Calculation: "sum",
			Headers:     []int{1},
			Reason:      "p2",
			Groups:      []scoreGroup{{Item: 1, Actual: 2, Levels: []int{3, 4}, Rows: []int{5, 6}, Caps: []string{"5分", "5分"}}},
		},
	}
	joined, err := joinTableWindows([]*tableWindow{p1Empty, p2WithCaps})
	if err != nil {
		t.Fatalf("unexpected join error: %v", err)
	}
	if len(joined.Groups[0].Rows) != 5 || len(joined.Groups[0].Caps) != 5 {
		t.Fatalf("Rows/Caps misaligned: rows=%v caps=%v", joined.Groups[0].Rows, joined.Groups[0].Caps)
	}
	if !slices.Equal(joined.Groups[0].Caps, []string{"", "", "", "5分", "5分"}) {
		t.Fatalf("unexpected aligned caps: %v", joined.Groups[0].Caps)
	}

	// Bug #5b Case 2: Partition 1 has Caps, Partition 2 has empty Caps.
	p1Caps := &tableWindow{
		result: tableMapping{
			Kind:        "score",
			Calculation: "sum",
			Headers:     []int{1},
			Reason:      "p1",
			Groups:      []scoreGroup{{Item: 1, Actual: 2, Levels: []int{3, 4}, Rows: []int{2, 3}, Caps: []string{"5分", "5分"}}},
		},
	}
	p2NoCaps := &tableWindow{
		result: tableMapping{
			Kind:        "score",
			Calculation: "sum",
			Headers:     []int{1},
			Reason:      "p2",
			Groups:      []scoreGroup{{Item: 1, Actual: 2, Levels: []int{3, 4}, Rows: []int{4, 5}, Caps: nil}},
		},
	}
	joined2, err := joinTableWindows([]*tableWindow{p1Caps, p2NoCaps})
	if err != nil {
		t.Fatalf("unexpected join error: %v", err)
	}
	if !slices.Equal(joined2.Groups[0].Caps, []string{"5分", "5分", "", ""}) {
		t.Fatalf("unexpected aligned caps (case 2): %v", joined2.Groups[0].Caps)
	}

	// Bug #5b Case 3: End-to-end mappingJobs on partitioned score table where
	// Partition 1 omits caps (Levels present) and Partition 2 supplies caps.
	lines := [][]string{{"评分指标", "实得分", "甲档", "乙档"}}
	for i := 0; i < 40; i++ {
		lines = append(lines, []string{fmt.Sprintf("考核项%d（满分5分）%s", i+1, strings.Repeat("文", 45)), "5", "5", "3"})
	}
	lines = append(lines, []string{"合计", "200", "", ""})
	table := sampleGrid(t, lines...)
	model := M{"max_tokens": 660, "context_window": 4800}
	report := M{"state": "running"}
	jobs, finish, err := table.mappingJobs(report, model)
	if err != nil {
		t.Fatal(err)
	}
	if len(jobs) < 2 {
		t.Fatalf("expected partitioned table, got %d job(s)", len(jobs))
	}
	checks := M{}
	for i, j := range jobs {
		rows := maps(j.input["rows"])
		rs := []int{}
		caps := []string{}
		total := []int{}
		for _, r := range rows {
			n := num(r, "row", 0)
			if n == 1 {
				continue
			}
			if n == len(lines) {
				total = []int{n, 2}
				continue
			}
			rs = append(rs, n)
			caps = append(caps, "（满分5分）")
		}
		g := M{"item": 1, "actual": 2, "levels": []int{3, 4}, "rows": rs}
		if i > 0 {
			// Partition 1 intentionally leaves caps omitted while Partition 2+ includes caps.
			g["caps"] = caps
		}
		reply := M{"kind": "score", "headers": []int{1}, "reason": "按列映射", "groups": []M{g}, "total": total, "calculation": "sum", "other_numeric_columns": []int{}}
		if err := j.validate(reply); err != nil {
			t.Fatalf("partition %d validate failed: %v", i, err)
		}
		j.accept(reply, nil)
		checks[pointBatchKey(j.prompt, j.input, j.sources, model)] = reply
	}
	if err := finish(checks); err != nil {
		t.Fatalf("finish failed despite aligned caps recovery: %v", err)
	}
	if str(report, "state") == "pending" || str(report, "computed") != "200" {
		t.Fatalf("expected complete score report computed=200, got state=%s computed=%s pending=%v", str(report, "state"), str(report, "computed"), report["pending"])
	}
	if len(checks) != len(jobs) {
		t.Fatalf("valid partition caches should not be wiped on aligned join, got %d/%d", len(checks), len(jobs))
	}
}

func TestTablePartitionHeaderBelowRowSixAndLockedSchema(t *testing.T) {
	// Bug #5c: 6-row title/metadata block (rows 1..6), real table header on row 7!
	lines := [][]string{
		{"某某运维项目年度考核评分表", "", "", ""},
		{"项目编号：PRJ-2026-01", "", "", ""},
		{"被考核单位：甲公司", "", "", ""},
		{"考核周期：2026年第一季度", "", "", ""},
		{"编制日期：2026-04-01", "", "", ""},
		{"说明：本表用于季度履约评价", "", "", ""},
		{"序号", "评分指标", "满分", "实得分"}, // Row 7: real header below row 6!
	}
	for i := 0; i < 60; i++ {
		lines = append(lines, []string{fmt.Sprintf("%d", i+1), fmt.Sprintf("指标明细%d%s", i+1, strings.Repeat("文", 45)), "2", "2"})
	}
	lines = append(lines, []string{"", "合计", "", "120"})
	table := sampleGrid(t, lines...)
	model := M{"max_tokens": 660, "context_window": 5200}

	report := M{"state": "running"}
	jobs, finish, err := table.mappingJobs(report, model)
	if err != nil {
		t.Fatal(err)
	}
	if len(jobs) < 2 {
		t.Fatalf("expected multiple partitions, got %d", len(jobs))
	}

	// Verify Partition 2+ includes row 7 in context_rows!
	for i := 1; i < len(jobs); i++ {
		ctxRows := map[int]bool{}
		for _, r := range maps(jobs[i].input["context_rows"]) {
			ctxRows[num(r, "row", 0)] = true
		}
		if !ctxRows[7] {
			t.Fatalf("partition %d missing row 7 header in context_rows (prefixLimit=6 cutoff bug): %v", i+1, ctxRows)
		}
	}

	// Validate all partitions with headers=[7] and verify end-to-end join succeeds.
	var batch1Mapping tableMapping
	for i, j := range jobs {
		rows := maps(j.input["rows"])
		rs, total := []int{}, []int{}
		for _, r := range rows {
			n := num(r, "row", 0)
			if n <= 7 {
				continue
			}
			if n == len(lines) {
				total = []int{n, 4}
				continue
			}
			rs = append(rs, n)
		}
		reply := M{
			"kind":                  "score",
			"headers":               []int{7},
			"reason":                "第7行为表头",
			"groups":                []M{{"item": 2, "limit": 3, "actual": 4, "rows": rs}},
			"total":                 total,
			"calculation":           "sum",
			"other_numeric_columns": []int{1},
		}
		if err := j.validate(reply); err != nil {
			t.Fatalf("partition %d rejected valid header row 7: %v", i+1, err)
		}
		j.accept(reply, nil)
		if i == 0 {
			m, _ := table.mapping(reply)
			batch1Mapping = m
		}
	}
	if err := finish(M{}); err != nil {
		t.Fatalf("finish failed on header row 7 table: %v", err)
	}
	if str(report, "computed") != "120" || str(report, "state") == "pending" {
		t.Fatalf("expected computed=120 complete, got state=%s computed=%s", str(report, "state"), str(report, "computed"))
	}

	// Verify lockedTableSchema + applyLockedSchemaContext helper.
	schema := lockedTableSchema(batch1Mapping)
	if str(schema, "kind") != "score" || str(schema, "calculation") != "sum" {
		t.Fatalf("unexpected lockedTableSchema: %+v", schema)
	}
	groups := maps(schema["groups"])
	if len(groups) != 1 || groups[0]["rows"] != nil || groups[0]["caps"] != nil {
		t.Fatalf("lockedTableSchema groups must strip rows/caps, got %+v", groups)
	}
	win := &tableWindow{rows: []*gridRow{table.index[20], table.index[21]}}
	updated := applyLockedSchemaContext(table, win, M{"rows": []M{table.index[20].input()}}, batch1Mapping)
	if updated["locked_schema"] == nil {
		t.Fatal("expected locked_schema attached to follow-up input")
	}
	ctxRows := maps(updated["context_rows"])
	if len(ctxRows) != 1 || num(ctxRows[0], "row", 0) != 7 {
		t.Fatalf("expected header row 7 injected into context_rows, got %+v", ctxRows)
	}
}
