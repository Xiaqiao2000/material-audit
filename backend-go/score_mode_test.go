package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync/atomic"
	"testing"
)

func tenScoreFixture(t testing.TB, broken string) evidenceSet {
	t.Helper()
	vertical := [][]string{
		{"合成评分表"}, {"记录类别", "甲"},
		{"序号", "考核指标", "上限", "优", "良", "中", "低", "实得"},
	}
	total := 0
	for i := 1; i <= 18; i++ {
		value := i % 4
		total += value
		vertical = append(vertical, []string{strconv.Itoa(i), fmt.Sprintf("合成项%d", i), "4", "3", "2", "1", "0", strconv.Itoa(value)})
	}
	vertical = append(vertical, []string{"", "合计", "", "", "", "", "", strconv.Itoa(total)})
	if broken == "level" {
		vertical[3][5] = "缺"
	}
	left := sampleGrid(t, vertical...)
	lastCell := func(tab *nativeTable, n int) M {
		grid := object(object(tab.index[n].src.seg["locator_meta"])["table"])
		cells := maps(grid["cells"])
		return cells[len(cells)-1]
	}
	formula := [][4]int{{4, 8, 21, 8}}
	if broken == "formula" {
		// Omitting a zero must cause a difference even if the sum agrees.
		formula = [][4]int{{4, 8, 6, 8}, {8, 8, 21, 8}}
	}
	lastCell(left, 22)["sum"] = formula
	horizontal := [][]string{{"指标", "实际", "小计", "指标", "实际", "小计", "指标", "实际", "小计"}}
	for n := 1; n <= 5; n++ {
		row := make([]string, 9)
		for j, count := range []int{4, 5, 4} {
			if n <= count {
				row[j*3] = fmt.Sprintf("合成项%d（１０．５分）\n达标得１０．５分，每错一处扣1分。", n)
				row[j*3+1] = "9"
			}
			if n == 1 {
				row[j*3+2] = strconv.Itoa(count * 9)
			}
		}
		horizontal = append(horizontal, row)
	}
	horizontal = append(horizontal, []string{"总分", "117"})
	switch broken {
	case "missing":
		horizontal[2][4] = ""
	case "ambiguous":
		horizontal[2][3] = "合成项（10分）或（5分）"
	}
	right := sampleGrid(t, horizontal...)
	for j, h := range []int{4, 5, 4} {
		grid := object(object(right.index[2].src.seg["locator_meta"])["table"])
		maps(grid["cells"])[j*3+2]["rowspan"] = h
	}
	lastCell(right, 7)["sum"] = [][4]int{{2, 3, 2, 3}, {2, 6, 2, 6}, {2, 9, 2, 9}}
	return tableTraceInputs(left, right)
}

func tenScoreBody() M {
	return M{"review_version": sharedReviewVersion, "points": []M{{"id": "x", "builtin": "timeline", "title": "时间链"}}}
}

func TestTenScoreArithmetic(t *testing.T) {
	for _, scenario := range []string{"complete", "level", "formula", "missing", "ambiguous"} {
		t.Run(scenario, func(t *testing.T) {
			set := tenScoreFixture(t, scenario)
			run := tableRun{server: &Server{}, body: tenScoreBody(), issue: "模拟网关不可用", model: M{"context_window": 65536, "max_tokens": 4096}}
			if !run.prepare(t.Context(), set) || !run.finish(t.Context(), set) {
				t.Fatal("interrupted")
			}
			review := object(run.body["table_review"])
			pending := scenario == "level" || scenario == "missing" || scenario == "ambiguous"
			want, warnings := 31, 0
			if pending {
				want = 30
				warnings = 1
			}
			if str(review, "score_mode") != "arithmetic" || len(run.checks) != 0 ||
				num(review, "reviewed_items", -1) != want || num(review, "total_items", -1) != 31 || !flag(review, "total_items_known") ||
				num(review, "pending_tables", -1) != warnings || num(review, "doubts", -1) != 0 || tableGap(run.body) != pending {
				t.Fatalf("incorrect arithmetic result %v", pick(review, "state", "score_mode", "total_items", "reviewed_items", "pending_tables", "doubts"))
			}
			for _, report := range run.reports {
				for _, item := range maps(report["items"]) {
					if item["judgment"] != nil || item["evidence_refs"] != nil || item["observations"] != nil || len(maps(item["citations"])) == 0 {
						t.Fatal("artificial support or missing physical references")
					}
				}
			}
			vertical, horizontal := run.reports[0], run.reports[1]
			if len(maps(vertical["items"])) != 18 || len(maps(horizontal["items"])) != 13 || len(maps(horizontal["columns"])) != 3 {
				t.Fatal("lost lane or item")
			}
			if !pending {
				row := maps(vertical["items"])[3]
				if str(row, "actual") != "0" || str(row, "level") != "低" || str(row, "level_source") != "derived" || len(maps(row["levels"])) != 4 ||
					str(horizontal, "computed") != "117" || len(maps(horizontal["totals"])) != 4 || !flag(maps(horizontal["totals"])[3], "formula_matches") {
					t.Fatal("lost grades, zero, subtotals or formula")
				}
				if flag(maps(vertical["totals"])[0], "formula_matches") != (scenario != "formula") ||
					(num(review, "differences", 0) > 0) != (scenario == "formula") || (len(tableApprovalItems(run.body)) > 0) != (scenario == "formula") {
					t.Fatal("formula omission not preserved")
				}
			} else if (scenario == "level" && vertical["computed"] != nil) || (scenario != "level" && (horizontal["computed"] != nil || len(maps(horizontal["totals"])) != 2)) {
				t.Fatal("recomputed incomplete scope")
			}
		})
	}
}

func tenScoreGateway(t testing.TB, respond func(M) M) (*Server, M) {
	t.Helper()
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req M
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			w.WriteHeader(400)
			return
		}
		msgs := maps(req["messages"])
		in := unpack(str(msgs[len(msgs)-1], "content"))
		reply := respond(in)
		if reply == nil {
			t.Errorf("unexpected task %s", str(in, "task"))
			w.WriteHeader(400)
			return
		}
		reply["batch_id"] = in["batch_id"]
		_ = json.NewEncoder(w).Encode(M{"choices": []M{{"message": M{"content": pack(reply)}, "finish_reason": "stop"}}})
	}))
	t.Cleanup(gateway.Close)
	s := &Server{runtime: newRuntimeLog(t.TempDir()), key: make([]byte, 32)}
	model := textModelForRun(s.composeModel("team", Entity{}, M{"url": gateway.URL, "api_key": uid(), "text_protocol": textStandard, "max_tokens": 4096, "context_window": 65536, "max_retries": 0}))
	return s, model
}

func tenScoreUnrelated(in M) M {
	var results []M
	for _, item := range maps(in["items"]) {
		results = append(results, M{"cell": item["cell"], "judgment": "unrelated", "reason": "缺独立材料", "sources": []int{}})
	}
	return M{"results": results}
}

func TestTenScoreEvidenceResume(t *testing.T) {
	var requests, items atomic.Int32
	s, model := tenScoreGateway(t, func(in M) M {
		if str(in, "task") != "score_review" {
			return nil
		}
		requests.Add(1)
		items.Add(int32(len(maps(in["items"]))))
		return tenScoreUnrelated(in)
	})
	set := tenScoreFixture(t, "complete")
	body := tenScoreBody()
	body["points"] = append(maps(body["points"]), M{"id": "y", "code": "R-E03", "standard": "审核评分事实佐证"})
	run := func(b M) M {
		a := tableRun{server: s, op: Operation{ID: uid(), OwnerID: "team", Type: "audit"}, body: b, model: model}
		if !a.prepare(t.Context(), set) || !a.finish(t.Context(), set) || tableGap(b) {
			t.Fatal("unexpected gap")
		}
		return object(b["table_review"])
	}
	first := run(body)
	calls := requests.Load()
	if str(first, "score_mode") != "evidence" || items.Load() != 31 || calls != 2 || num(first, "doubts", -1) != 31 {
		t.Fatal("evidence not checked")
	}
	partial := unpack(pack(body))
	partial["retry_base"] = pick(partial, "points")
	partial["points"] = maps(partial["points"])[:1]
	if str(run(partial), "score_mode") != "evidence" || requests.Load() != calls || items.Load() != 31 {
		t.Fatal("partial retry lost full scope or reused nothing")
	}
	arithmetic := tenScoreBody()
	arithmetic["table_checks"] = body["table_checks"]
	if str(run(arithmetic), "score_mode") != "arithmetic" || requests.Load() != calls || len(object(arithmetic["table_checks"])) != 0 {
		t.Fatal("evidence leaked to arithmetic")
	}
	t.Logf("31 verified items: evidence %d calls; partial retry 0 new calls; arithmetic 0 calls", calls)
}

func TestTenScoreHeaderScope(t *testing.T) {
	for _, tc := range []struct {
		name           string
		header, values []string
	}{
		{"quantity", []string{"指标", "上限", "实际"}, []string{"次数", "10", "8"}},
		{"duration", []string{"项目", "实际"}, []string{"响应上限10分钟", "8"}},
		{"inspection", []string{"项目", "等级", "实际"}, []string{"检查", "良", "8"}},
		{"no_actual", []string{"指标", "满分", "实得分"}, []string{"空项", "10", ""}},
		{"hidden_column", []string{"指标", "满分", "实得分", ""}, []string{"甲", "10", "8", "4"}},
		{"unknown_grade", []string{"指标", "满分", "优", "良", "待澄清", "实得分"}, []string{"甲", "10", "10", "8", "4", "8"}},
		{"weight", []string{"指标", "满分", "权重", "实得分"}, []string{"甲", "10", "100%", "8"}},
		{"duplicate_actual", []string{"指标", "满分", "实得分", "得分"}, []string{"甲", "10", "8", ""}},
		{"asymmetric", []string{"指标", "满分", "实得分", "指标", "得分"}, []string{"甲", "10", "8", "乙", "8"}},
		{"unknown_basis", []string{"项目", "实际", "项目", "实际"}, []string{"甲（5分）", "5", "乙", "7"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tab := sampleGrid(t, tc.header, tc.values)
			report := M{}
			if tab.tryLocalScore(report) || len(report) > 0 || tableContext(tab.rows[0].src) != nil {
				t.Fatalf("unexpected local layout: %v", report["columns"])
			}
		})
	}
	for _, problem := range []string{"contract", "span", "percentage", "pending_header", "numeric_prefix", "symbol"} {
		t.Run(problem, func(t *testing.T) {
			tab := sampleGrid(t, []string{"名称", "说明"}, []string{"指标", "满分", "实得分"}, []string{"甲", "10", "8"})
			switch problem {
			case "contract":
				tab.contract = true
			case "span":
				tab.cell(3, 3).lastRow = 4
			case "percentage":
				tab.cell(3, 3).percent = true
			case "pending_header":
				tab.cell(2, 1).pending = true
			case "numeric_prefix":
				tab.cell(1, 2).text = "1"
			case "symbol":
				tab.cell(3, 1).text = "○"
				tab.findSymbols()
			}
			if tab.tryLocalScore(M{}) {
				t.Fatal("unsafe layout accepted")
			}
		})
	}
}

func TestTenScoreMergedHeaders(t *testing.T) {
	tab := sampleGrid(t, []string{"项目名称", "分区一", "", "", "", "分区二", "", "", "", "总分"},
		[]string{"", "归属", "内容", "核定", "分组合计", "归属", "内容", "核定", "分组合计"},
		[]string{"合成项目", "甲", "一（10点）达标给10点", "8", "17", "乙", "三（15点）达标给15点", "13", "13", "30"},
		[]string{"", "", "二（10点）达标给10点", "9", "", "——", "——", "——", "——"})
	tab.cell(1, 1).lastRow = 2
	tab.cell(1, 2).lastCol = 5
	tab.cell(1, 6).lastCol = 9
	tab.cell(1, 10).lastRow = 2
	for _, col := range []int{1, 2, 5, 10} {
		tab.cell(3, col).lastRow = 4
	}
	tab.cell(3, 10).sums = [][4]int{{3, 4, 4, 4}, {3, 8, 3, 8}}
	tab.bind()
	report := M{}
	if !tab.tryLocalScore(report) || pack(report["headers"]) != "[1,2]" || str(report, "computed") != "30" || len(maps(report["items"])) != 3 ||
		str(maps(report["items"])[1], "group_cell") != "R3C2" || len(maps(report["totals"])) != 3 || !flag(maps(report["totals"])[2], "formula_matches") {
		t.Fatalf("multi-lane mapping missed a scope: %v", report["pending"])
	}

	for _, choice := range []string{"☐优☑良", "☐优☐良", "☑优☑良", "[?]优☐良"} {
		tab := sampleGrid(t, []string{"实得分", "考核指标", "满分", "分档", "", "评 级", "扣分"},
			[]string{"", "", "", "良", "优"}, []string{"8", "服务", "10", "8", "10", choice, "2"}, []string{"8", "总计"})
		for _, col := range []int{1, 2, 3, 6, 7} {
			tab.cell(1, col).lastRow = 2
		}
		tab.cell(1, 4).lastCol = 5
		tab.bind()
		report := M{}
		if !tab.tryLocalScore(report) || len(maps(report["items"])) != 1 {
			t.Fatal("reordered multi-level header rejected")
		}
		item := maps(report["items"])[0]
		if choice == "☐优☑良" {
			if str(item, "level_source") != "selected" || str(item, "level") != "良" || str(item, "deduction") != "2" || flag(item, "pending") {
				t.Fatal("selected grade not retained")
			}
		} else if !flag(item, "pending") || str(report, "state") != "pending" || item["level"] != nil {
			t.Fatal("ambiguous selection counted as checked")
		}
	}
}

func TestTenScoreMappingCacheIsolation(t *testing.T) {
	var calls atomic.Int32
	s, model := tenScoreGateway(t, func(in M) M {
		if str(in, "task") != "table_map" {
			return nil
		}
		calls.Add(1)
		return M{"kind": "ledger", "headers": []int{1}, "other_numeric_columns": []int{2}, "reason": "服务次数清单"}
	})
	set := tableTraceInputs(sampleGrid(t, []string{"服务", "次数"}, []string{"巡查", "2"}))
	var previous M
	for _, tc := range []struct {
		mode string
		want int32
	}{{"", 1}, {"", 1}, {"arithmetic", 2}, {"arithmetic", 2}, {"evidence", 3}, {"evidence", 3}, {"arithmetic", 4}} {
		body := tenScoreBody()
		switch tc.mode {
		case "":
			body["review_version"] = indexedReviewVersion
		case "evidence":
			body["points"] = []M{{"id": "y", "code": "R-E03", "standard": "审核评分事实佐证"}}
		}
		body["table_checks"] = previous
		run := tableRun{server: s, body: body, op: Operation{ID: uid(), OwnerID: "team", Type: "audit"}, model: model}
		if !run.prepare(t.Context(), set) || !run.finish(t.Context(), set) {
			t.Fatal("interrupted")
		}
		review := object(body["table_review"])
		if str(review, "score_mode") != tc.mode || tc.mode == "" && review["score_mode"] != nil || calls.Load() != tc.want || tableGap(body) || str(run.reports[0], "kind") != "ledger" || num(review, "total_items", -1) != 0 {
			t.Fatalf("mode=%q: calls=%d pending=%v", tc.mode, calls.Load(), review["pending_tables"])
		}
		previous = object(unpack(pack(body))["table_checks"])
	}
}

// Same two physical grids in all three cases. The loopback fixture has no
// artificial delay. Request counts describe the score stage, not a full audit.
func BenchmarkTenScoreReview(b *testing.B) {
	for _, mode := range []string{"v4", "v5_evidence", "v5_arithmetic"} {
		b.Run(mode, func(b *testing.B) {
			var mappings, evidence atomic.Int64
			s, model := tenScoreGateway(b, func(in M) M {
				switch str(in, "task") {
				case "score_review":
					evidence.Add(1)
					return tenScoreUnrelated(in)
				case "table_map":
					mappings.Add(1)
					vertical := num(in, "width", 0) == 8
					header, last, totalCol := 1, 7, 2
					groups := []scoreGroup{
						{Item: 1, Actual: 2, Subtotal: 3, Rows: []int{2, 3, 4, 5}},
						{Item: 4, Actual: 5, Subtotal: 6, Rows: []int{2, 3, 4, 5, 6}},
						{Item: 7, Actual: 8, Subtotal: 9, Rows: []int{2, 3, 4, 5}},
					}
					var aux []int
					if vertical {
						header, last, totalCol = 3, 22, 8
						groups = []scoreGroup{{Item: 2, Actual: 8, Limit: 3, Levels: []int{4, 5, 6, 7}}}
						for n := 4; n < 22; n++ {
							groups[0].Rows = append(groups[0].Rows, n)
						}
						aux = []int{1}
					}
					return M{"kind": "score", "headers": []int{header}, "reason": "合成计分", "calculation": "sum", "total": []int{last, totalCol}, "groups": groups, "other_numeric_columns": aux}
				}
				return nil
			})
			set := tenScoreFixture(b, "complete")
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				body := tenScoreBody()
				if mode == "v4" {
					body["review_version"] = indexedReviewVersion
				}
				if mode != "v5_arithmetic" {
					body["points"] = []M{{"id": "p", "code": "R-E03", "title": "评分事实"}}
				}
				run := tableRun{server: s, op: Operation{ID: uid(), OwnerID: "team", Type: "audit"}, body: body, model: model}
				if !run.prepare(b.Context(), set) || !run.finish(b.Context(), set) || tableGap(body) || num(object(body["table_review"]), "reviewed_items", -1) != 31 {
					b.Fatal("invalid coverage")
				}
			}
			b.ReportMetric(float64(mappings.Load())/float64(b.N), "mappings/op")
			b.ReportMetric(float64(evidence.Load())/float64(b.N), "evidence/op")
		})
	}
}

func TestTenScoreNonSumInstructions(t *testing.T) {
	standard := [][]string{{"指标", "满分", "实得分"}, {"甲", "100", "90"}, {"乙", "100", "70"}, {"总分", "", "80"}}
	for _, note := range []string{"总分按两项平均分计算", "按 40% 与 60% 加权", "换算为百分制后再折算", "依据公式另行确定总分", "按权重换算得分", "总分 = (甲+乙) / 2", "合计取均值", "最终得分四舍五入", "最终结果根据公式计算"} {
		t.Run(note, func(t *testing.T) {
			for _, rows := range [][][]string{append([][]string{{note}}, standard...), append(standard, []string{note})} {
				tab := sampleGrid(t, rows...)
				if tab.tryLocalScore(M{}) {
					t.Fatal("non-sum instruction treated as addition")
				}
			}
			for _, before := range []bool{true, false} {
				set := tableTraceInputs(sampleGrid(t, standard...))
				p := passage{file: set.files[0], seg: M{"id": "note", "text": note}, text: note}
				if before {
					set.passages = append([]passage{p}, set.passages...)
				} else {
					set.passages = append(set.passages, p)
				}
				a := tableRun{server: &Server{}, body: tenScoreBody(), model: M{"context_window": 65536, "max_tokens": 4096}, issue: "模拟模型不可用"}
				if !a.prepare(t.Context(), set) || !a.finish(t.Context(), set) || !tableGap(a.body) || a.reports[0]["computed"] != nil {
					t.Fatal("external qualification ignored")
				}
			}
		})
	}
}
