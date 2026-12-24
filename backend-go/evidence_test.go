package main

import (
	"fmt"
	"strings"
	"testing"
)

func TestEvidenceIncludesRowsAndCitedContractPages(t *testing.T) {
	s := evidenceSet{df: map[string]int{}, avg: 1}
	for i := 0; i < 23; i++ {
		p := factPassage(fmt.Sprint(i), "指标 | 得分", false)
		p.file["id"] = fmt.Sprint(i)
		s.passages = append(s.passages, p)
	}
	row := factPassage("评分表", "合计 | 90", false)
	s.passages = append(s.passages, row)
	for _, page := range []int{2, 5, 6, 7} {
		p := factPassage("合同", fmt.Sprintf("条款%d", page), true)
		p.seg["locator_meta"] = map[string]any{"page": page}
		s.passages = append(s.passages, p)
	}
	rows := map[string]bool{}
	for _, v := range s.selectFor(M{"title": "评分", "contract_basis": "第2、5～7页"}, 512000) {
		rows[v.text] = true
	}
	for _, term := range []string{"合计 | 90", "条款2", "条款5", "条款6", "条款7"} {
		if !rows[term] {
			t.Errorf("missing original row %q", term)
		}
	}
}

func TestContractPeriodRequestedOutsideCitedPages(t *testing.T) {
	set := evidenceSet{df: map[string]int{}}
	add := func(text string, page int) {
		p := factPassage("材料", text, page > 0)
		p.seg["locator_meta"] = M{"page": page}
		p.terms = terms(text)
		for word := range p.terms {
			set.df[word]++
		}
		set.avg += float64(len(p.terms))
		set.passages = append(set.passages, p)
	}
	add("本期验收报告已填", 0)
	add("每半年进行验收", 38)
	for i := 0; i < 15; i++ {
		add(strings.Repeat("验收报告及签批记录", 35), i+1)
	}
	const table = "产品名称  维护开始时间  维护结束时间\n订阅服务  2025. 7. 1  2027. 6. 30"
	add(table, 22)
	set.avg /= float64(len(set.passages))

	point := M{"title": "验收报告及签批记录", "contract_basis": "第38页"}
	selected := func() map[string]bool {
		out := map[string]bool{}
		for _, p := range set.selectFor(point, 10000) {
			out[p.text] = true
		}
		return out
	}
	if selected()[table] {
		t.Fatal("fixture must put the period table below the lexical cutoff")
	}
	point["evidence_guidance"] = "将合同维护起日与本期验收起止日对照"
	got := selected()
	for _, want := range []string{table, "每半年进行验收", "本期验收报告已填"} {
		if !got[want] {
			t.Errorf("missing source %q", want)
		}
	}
}

func TestIndexedCitationRetainsExactOffsetsAndRejectsAlteredText(t *testing.T) {
	body := strings.Repeat("合同日期\n", 75) + "最后一项。"
	p := factPassage("合同", body, false)
	p.start = 17
	for _, unit := range referenceUnits([]passage{p}) {
		ref, ok := indexedCitation(unit, M{"index": 1})
		if !ok {
			t.Fatal("expected reference")
		}
		start, end := num(ref, "start", 0)-17, num(ref, "end", 0)-17
		if str(ref, "quote") != string([]rune(body)[start:end]) {
			t.Fatal("offsets did not round-trip")
		}
		if _, ok = indexedCitation(unit, M{"index": 1, "quote": "模型改写"}); ok {
			t.Fatal("altered quotation accepted")
		}
		if _, ok = indexedCitation(unit, M{"index": 1, "quote": ""}); ok {
			t.Fatal("explicit empty quote accepted")
		}
	}
}

func TestCitationEntriesPreservesAllSourceIndices(t *testing.T) {
	result, err := jsonObject(`{"citations":[17,{"index":4,"quote":"原句"}]}`)
	entries, ok := citationEntries(result["citations"])
	if err != nil || !ok || len(entries) != 2 || num(entries[0], "index", 0) != 17 || str(entries[1], "quote") != "原句" {
		t.Fatal("both numbered source formats must retain their identifiers and supplied quotes")
	}
	if _, ok := citationEntries([]any{float64(17), "见正文"}); ok {
		t.Fatal("invalid entry was silently dropped")
	}
}
