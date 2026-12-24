package main

import (
	"fmt"
	"strconv"
	"strings"
	"testing"
)

func scoreScaleSheet(t testing.TB, contract bool, variant string) *nativeTable {
	rows := [][]string{{"服务评分表"}, {"分类", "指标", "满分", "优", "良", "中", "差", "得分"}}
	for i := 0; i < 18; i++ {
		row := []string{"分类" + strconv.Itoa(i/6+1), fmt.Sprintf("考核事项%d", i+1), "4", "4", "3", "2", "1", "3"}
		if contract {
			row[7] = ""
		}
		switch variant {
		case "contract-scale":
			if contract && i == 1 {
				row[5] = "1.5"
			}
		case "bad-grade":
			if !contract && i == 1 {
				row[7] = "3.5"
			}
		case "two-groups":
			if i >= 12 {
				row[0] = "分类2"
			}
		case "duplicate":
			if i == 1 {
				row[1] = "考核事项1"
			}
		}
		rows = append(rows, row)
	}
	total := "54"
	if contract {
		total = ""
	} else if variant == "wrong-total" {
		total = "55"
	}
	rows = append(rows, []string{"", "总分", "", "", "", "", "", total})
	return sampleGrid(t, rows...)
}

func scorePurchaseSheet(t testing.TB, variant string) *nativeTable {
	title := "本期集采考核表"
	if variant == "misleading-name" {
		title = "其他记录"
	}
	rows := [][]string{{title}, {"归属", "内容", "实得分", "分组小计", "归属", "内容", "实得分", "分组小计", "归属", "内容", "实得分", "分组小计"}}
	for i := 0; i < 5; i++ {
		row := make([]string, 12)
		for j, count := range []int{4, 5, 4} {
			if i < count {
				row[4*j] = fmt.Sprintf("组%d", j+1)
				row[4*j+1] = fmt.Sprintf("服务%d（满分6分）", i+1)
				row[4*j+2] = "5"
			}
			if i == 0 {
				row[4*j+3] = strconv.Itoa(count * 5)
			}
		}
		rows = append(rows, row)
	}
	total := "65"
	if variant == "cache" {
		total = "62"
	}
	rows = append(rows, []string{"总分", "", total})
	if variant == "hidden" {
		rows[2][1] = "隐藏行（满分6分）"
	}
	if variant == "group-split" {
		rows[3][0] = "组四"
	}
	tab := sampleGrid(t, rows...)
	cell := func(n, col int) M { return scoreFixtureCell(t, tab, n, col) }
	var formula [][4]int
	for i, h := range []int{4, 5, 4} {
		c := cell(3, 4*i+4)
		c["rowspan"] = h
		rng := [4]int{3, 4*i + 3, 2 + h, 4*i + 3}
		if variant == "sub-formula" || variant == "sub-cached" {
			if variant == "sub-formula" {
				c["sum"] = [][4]int{rng}
			}
			rng = [4]int{3, 4*i + 4, 3, 4*i + 4}
		}
		formula = append(formula, rng)
	}
	switch variant {
	case "formula":
		formula[0][2]--
	case "external":
		formula = append(formula, [4]int{21, 3, 24, 3})
	}
	if variant != "literal" {
		cell(8, 3)["sum"] = formula
	}
	return tab
}

func scoreRuleFixture(t *testing.T, code, variant string) (M, evidenceSet) {
	t.Helper()
	set := evidenceSet{}
	add := func(tab *nativeTable, id, kind string, contract bool) {
		tab.file["id"], tab.file["name"] = id, "集采考核表.xlsx"
		if contract {
			set.contracts = append(set.contracts, tab.file)
		} else {
			set.files = append(set.files, tab.file)
		}
		for _, r := range tab.rows {
			p := r.src
			p.contract = contract
			p.seg["locator_type"] = kind
			set.passages = append(set.passages, p)
		}
	}
	if code == "R-E01" {
		add(scoreScaleSheet(t, false, variant), "form", "docx_paragraph", false)
		if variant != "no-contract" {
			add(scoreScaleSheet(t, true, variant), "contract", "docx_paragraph", true)
		}
		if variant == "extra-grade" {
			text := "总分达到九十分者评为一级。"
			set.passages = append(set.passages, passage{file: set.files[0], text: text, seg: M{"id": "note", "text": text}})
		}
	} else {
		add(scorePurchaseSheet(t, variant), "purchase", "xlsx_cell", false)
	}
	body := tenScoreBody()
	if variant == "evidence-conflict" {
		body["points"] = []M{{"id": "p", "code": "R-E03", "title": "评分事实"}}
		file := M{"id": "record", "parse_version_id": "p1", "name": "执行记录"}
		set.files = append(set.files, file)
		text := "第一项未达标。"
		record := passage{file: file, seg: M{"id": "line", "text": text}, text: text}
		set.passages = append(set.passages, record)
		set.reviewFacts = []reviewFact{{original: record}}
	}
	s, model := tenScoreGateway(t, func(in M) M {
		if variant == "evidence-conflict" && str(in, "task") == "score_review" {
			result := tenScoreUnrelated(in)
			first := maps(result["results"])[0]
			merge(first, M{"judgment": "conflict", "reason": "与第一项的原始记录不符。", "sources": []int{1}})
			return result
		}
		if str(in, "task") != "table_map" || !flag(in, "contract") {
			return nil
		}
		return M{"kind": "form", "headers": []int{2}, "reason": "合成合同评分标准", "other_numeric_columns": in["numeric_columns"]}
	})
	run := tableRun{server: s, op: Operation{ID: uid(), OwnerID: "team", Type: "audit"}, body: body, model: model}
	if !run.prepare(t.Context(), set) || !run.finish(t.Context(), set) || tableGap(body) {
		t.Fatal("incomplete fixture", run.reports[0]["pending"])
	}
	return unpack(pack(body)), set
}

func TestTenScoreRuleProof(t *testing.T) {
	for _, tc := range []struct{ code, scenario, want string }{
		{"R-E01", "complete", "pass"}, {"R-E01", "bad-grade", "fail"}, {"R-E01", "wrong-total", "fail"},
		{"R-E01", "no-contract", ""}, {"R-E01", "contract-scale", ""}, {"R-E01", "two-groups", ""},
		{"R-E01", "duplicate", ""}, {"R-E01", "extra-grade", ""},
		{"R-E02", "complete", "pass"}, {"R-E02", "formula", "fail"}, {"R-E02", "cache", "fail"},
		{"R-E02", "sub-formula", "pass"}, {"R-E02", "sub-cached", ""}, {"R-E02", "literal", ""},
		{"R-E02", "hidden", ""}, {"R-E02", "misleading-name", ""}, {"R-E02", "external", ""},
		{"R-E02", "group-split", ""},
	} {
		t.Run(tc.code+"/"+tc.scenario, func(t *testing.T) {
			b, set := scoreRuleFixture(t, tc.code, tc.scenario)
			point := M{"code": tc.code, "id": "item", "requires_contract_basis": tc.code == "R-E01"}
			proof := inspectScoreRules(b, set)
			got := proof.finding(tc.code, point)
			if str(got, "verdict") != tc.want || (tc.want == "") != (got == nil) {
				t.Fatalf("unexpected decision %v; want %q", pick(got, "reason", "verdict"), tc.want)
			}
			if proof.finding("R-E03", point) != nil || len(proof.fileChecks("R-E03")) > 0 {
				t.Fatal("arithmetic fabricated supporting evidence")
			}
			if got == nil {
				return
			}
			checks := proof.fileChecks(tc.code)
			if len(checks) != 1 || str(checks[0], "file_id") != str(set.files[0], "id") || str(checks[0], "verdict") != tc.want ||
				str(got, "method") != "rule" || len(maps(got["citations"])) != len(set.passages) {
				t.Fatal("missing or misattributed evidence")
			}
			for i, ref := range maps(got["citations"]) {
				source := set.passages[i]
				if str(ref, "snapshot_file_id") != str(source.file, "id") || str(ref, "segment_id") != str(source.seg, "id") ||
					str(ref, "quote") != source.text || num(ref, "start", -1) != 0 || num(ref, "end", 0) != len([]rune(source.text)) {
					t.Fatal("unbound original quote")
				}
			}
			if tc.code == "R-E01" && !strings.Contains(str(got, "reason_detail"), "分类1") {
				t.Fatal("missing category subtotals")
			}
		})
	}
}

func TestTenScoreRejectsStaleProof(t *testing.T) {
	raw, set := scoreRuleFixture(t, "R-E02", "complete")
	for _, scenario := range []string{"count", "parse", "pending", "unreadable", "file", "actual", "limit", "duplicate", "mode", "changed-mode", "formula"} {
		t.Run(scenario, func(t *testing.T) {
			body := unpack(pack(raw))
			review := object(body["table_review"])
			tab := maps(review["tables"])[0]
			sources := set
			switch scenario {
			case "count":
				review["total_items"] = 10
			case "parse":
				tab["parse_version_id"] = "other"
			case "pending":
				review["total_items_known"] = false
			case "unreadable":
				sources.files = []M{merge(merge(M{}, set.files[0]), M{"checkbox_state": "pending"})}
			case "file":
				sources.files = nil
			case "actual":
				maps(tab["items"])[1]["actual"] = "7"
			case "limit":
				maps(tab["items"])[1]["limit"] = "7"
			case "duplicate":
				review["tables"] = []M{tab, tab}
			case "mode":
				delete(review, "score_mode")
			case "changed-mode":
				body["points"] = []M{{"id": "p", "code": "R-E03", "title": "评分事实"}}
			case "formula":
				delete(maps(tab["totals"])[3], "formula_matches")
			}
			if inspectScoreRules(body, sources).finding("R-E02", M{"id": "p"}) != nil {
				t.Fatal("unverified score marked complete")
			}
		})
	}
}

func TestTenScoreRejectsOtherPeriodsAndSamples(t *testing.T) {
	for _, title := range []string{"上期集采考核表", "上年度集中采购考核表", "非集中采购考核表", "非本批集采考核表", "往期集采考核表", "样例集采考核表", "演示集采考核表", "作废集采考核表", "另一个项目集采考核表"} {
		t.Run(title, func(t *testing.T) {
			body, set := scoreRuleFixture(t, "R-E02", "complete")
			tab := sampleGrid(t, []string{title})
			p := &set.passages[0]
			p.text, p.seg = title, tab.rows[0].src.seg
			p.seg["locator_type"] = "xlsx_cell"
			r := inspectScoreRules(body, set)
			if r.finding("R-E02", M{"id": "p"}) != nil || len(r.fileChecks("R-E02")) > 0 {
				t.Fatal("title alone promoted another form to this period")
			}
		})
	}
}

func TestTenScoreFileScope(t *testing.T) {
	for _, variant := range []string{"literal", "misleading-name", "group-split", "hidden"} {
		t.Run(variant, func(t *testing.T) {
			_, set := scoreRuleFixture(t, "R-E02", "complete")
			second := scorePurchaseSheet(t, variant)
			for _, row := range second.rows {
				p := row.src
				p.file = set.files[0]
				p.seg["id"] = "second-" + str(p.seg, "id")
				p.seg["locator_type"] = "xlsx_cell"
				object(object(p.seg["locator_meta"])["table"])["id"] = "sheet:second"
				set.passages = append(set.passages, p)
			}
			body := tenScoreBody()
			run := tableRun{server: &Server{}, body: body, issue: "模拟模型不可用", model: M{"max_tokens": 4096, "context_window": 65536}}
			if !run.prepare(t.Context(), set) || !run.finish(t.Context(), set) || len(run.reports) != 2 || tableGap(body) {
				t.Fatal("both arithmetic layouts should be complete")
			}
			proof := inspectScoreRules(body, set)
			if proof.finding("R-E02", M{"id": "p"}) != nil || len(proof.fileChecks("R-E02")) > 0 {
				t.Fatal("one verified table certified a second unsupported table in the same file")
			}
			review := object(body["table_review"])
			review["tables"] = run.reports[:1]
			summarizeTableCounts(review)
			proof = inspectScoreRules(body, set)
			if proof.finding("R-E02", M{"id": "p"}) != nil || len(proof.fileChecks("R-E02")) > 0 {
				t.Fatal("a stale report omitted a second table in the same frozen file")
			}
		})
	}
	b, set := scoreRuleFixture(t, "R-E02", "evidence-conflict")
	proof := inspectScoreRules(b, set)
	checks := proof.fileChecks("R-E03")
	if proof.finding("R-E03", M{"id": "p"}) != nil || len(checks) != 1 || str(checks[0], "file_id") != "purchase" || str(checks[0], "verdict") != "doubt" {
		t.Fatal("cross-material conflict was not kept separate from local arithmetic")
	}
}
