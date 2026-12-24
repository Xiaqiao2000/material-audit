package main

import (
	"strings"
	"testing"
)

func TestTableSymbolLegendsStayInTheirOwnColumn(t *testing.T) {
	tab := sampleGrid(t, []string{"对象", "甲（○到场，√远程）", "乙（○挂起，√确认）"},
		[]string{"一", "○", "√"}, []string{"二", "√", "○"}, []string{"三", "○", "○"})
	reply := M{"kind": "checklist", "reason": "合成检查表", "headers": []int{1}}
	if _, err := tab.mapping(reply); err == nil {
		t.Fatal("unaccounted symbols passed")
	}
	legends := []M{
		{"column": 3, "row": 1, "symbol": "√", "quote": "√确认"},
		{"column": 2, "row": 1, "symbol": "○", "quote": "○到场"},
		{"column": 3, "row": 1, "symbol": "○", "quote": "○挂起"},
		{"column": 2, "row": 1, "symbol": "√", "quote": "√远程"},
	}
	reply["legends"] = legends
	m, err := tab.mapping(reply)
	if err != nil {
		t.Fatal(err)
	}
	out := M{}
	if err = tab.applyMapping(out, m); err != nil || str(out, "state") != "complete" {
		t.Fatalf("valid legends did not complete: %v", err)
	}
	if len(maps(out["symbols"])) != 4 {
		t.Fatal("standalone symbols not counted")
	}
	for _, g := range maps(out["symbols"]) {
		if str(g, "symbol") == "○" && num(g, "column", 0) == 2 {
			if pack(g["rows"]) != "[2,4]" || str(object(g["legend"]), "quote") != "○到场" || str(object(g["example"]), "quote") != "○" {
				t.Fatal("wrong cells or count")
			}
		}
	}
	for _, r := range tab.rows[1:] {
		ctx := tableContext(r.src)
		if len(maps(ctx["symbols"])) != 2 || len(maps(r.src.seg["_table_origins"])) != 2 {
			t.Fatal("row lost its source legend")
		}
		for _, src := range maps(r.src.seg["_table_origins"]) {
			text := []rune(tab.index[1].src.text)
			if string(text[num(src, "start", -1):num(src, "end", -1)]) != str(src, "quote") {
				t.Fatal("legend offsets incorrect")
			}
		}
	}
	for _, bad := range []M{{"column": 1}, {"row": 2}, {"quote": "○挂起"}, {"quote": "○到场，√远程"}, {"quote": "○"}, {"symbol": "√"}, {"row": 0}, {"quote": "○到场甲"}} {
		copy := append([]M{}, legends...)
		copy[1] = merge(merge(M{}, legends[1]), bad)
		reply["legends"] = copy
		if _, err := tab.mapping(reply); err == nil {
			t.Fatal("wrong, duplicated or fabricated definition accepted")
		}
	}
}
func TestTableUnresolvedSymbolIsNotEvidence(t *testing.T) {
	tab := sampleGrid(t, []string{"项目", "符号"}, []string{"甲", "○"}, []string{"乙", "○"})
	m, err := tab.mapping(M{"kind": "checklist", "reason": "未填图例", "headers": []int{1},
		"legends": []M{{"row": 0, "column": 2, "symbol": "○", "quote": ""}}})
	if err != nil {
		t.Fatal(err)
	}
	out := M{}
	if err = tab.applyMapping(out, m); err != nil || str(out, "state") != "pending" || !strings.Contains(pack(out["pending"]), "图例") {
		t.Fatal("ambiguous symbol passed")
	}
	if _, err = checkedJudgments(M{"results": []M{{"cell": "R2C1", "judgment": "support", "sources": []int{1}, "reason": "仅有未知符号"}}}, []M{{"cell": "R2C1"}}, []passage{tab.index[2].src}, nil); err == nil {
		t.Fatal("unresolved symbol accepted as independent proof")
	}
	ordinary := sampleGrid(t, []string{"项目", "已选"}, []string{"甲", "☑"}, []string{"乙", "☐"}, []string{"普通", "文本○注释"})
	if _, err := ordinary.mapping(M{"kind": "form", "headers": []int{1}, "reason": "普通表单"}); err != nil {
		t.Fatal("ordinary controls should retain their own manifest")
	}
}

func TestTableSymbolsIgnoreEmptyAnchors(t *testing.T) {
	tab := sampleGrid(t, []string{"分组", "数值"}, []string{"甲", "1"})
	tab.rows[1].cells[0].text = ""
	tab.rows[1].cells[0].lastRow = 3
	tab.findSymbols()
	if len(tab.symbols) > 0 {
		t.Fatal("an empty merged anchor was counted as a glyph")
	}
}

func TestTableSymbolDefinitionsCannotDriftAcrossWindows(t *testing.T) {
	tab := sampleGrid(t, []string{"事项", "结果（◇到场，◆未到）"}, []string{"甲", "◇"}, []string{"乙", "◆"})
	tab.bind()
	if len(tab.symbols) != 2 {
		t.Fatal("binding changed the symbol inventory")
	}
	first := M{"kind": "form", "reason": "合成", "headers": []int{1}, "legends": []M{
		{"column": 2, "row": 1, "symbol": "◆", "quote": "◆未到"},
		{"column": 2, "row": 1, "symbol": "◇", "quote": "◇到场"},
	}}
	m, err := tab.mapping(first)
	if err != nil {
		t.Fatal(err)
	}
	x := m
	x.Legends = append([]symbolLegend{}, m.Legends...)
	x.Legends[1].Quote = "◇到"
	if _, err = joinTableWindows([]*tableWindow{{result: m}, {result: x}}); err == nil {
		t.Fatal("conflicting legends across windows")
	}
	check := M{"kind": "form", "reason": "合成", "headers": []int{1}, "legends": []M{
		{"column": 2, "row": 0, "symbol": "◆", "quote": ""},
		{"column": 2, "row": 1, "symbol": "◇", "quote": "◇到场"},
	}}
	model := M{"context_window": 32000, "max_tokens": 2048}
	report := M{"state": "running"}
	jobs, finish, planErr := tab.mappingJobs(report, model)
	if planErr != nil {
		t.Fatal(planErr)
	}
	if len(jobs) != 1 || jobs[0].validate(check) != nil {
		t.Fatal("no valid pending job")
	}
	job := jobs[0]
	key := pointBatchKey(job.prompt, job.input, job.sources, model)
	cache := M{key: check}
	job.accept(check, nil)
	finish(cache)
	if str(report, "state") != "pending" || len(cache) != 0 {
		t.Fatal("unresolved legend reused as a successful map")
	}
	units := maps(report["symbols"])
	if len(units) != 2 || str(units[0], "symbol") != "◆" || object(units[0]["legend"]) != nil || str(units[1], "symbol") != "◇" || str(object(units[1]["legend"]), "quote") != "◇到场" {
		t.Fatal("verified definition lost")
	}
}
