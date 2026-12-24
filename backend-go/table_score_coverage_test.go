package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestScoreEmbeddedCapBoundaries(t *testing.T) {
	for original, want := range map[string]string{
		"最低分值2分，最多可得10分": "最多可得10分",
		"最低分值2分":         "",
		"最低（2分），满分10分":   "满分10分",
		"项目分值上限5分":       "分值上限5分",
		"每次最多可得2分":       "",
		"指标（１０．５分）\n达标得１０．５分，每错扣1分。": "（１０．５分）",
		"记录5项( 3.25 点 )，达标给3.25点":    "( 3.25 点 )",
		"标准【满分：5分】":                  "【满分：5分】",
		"时效，满分为 12.5 分，超时扣2分":        "满分为 12.5 分",
		"质量，最高得分：６点。":                "最高得分：６点",
		"指标（10分），判定（10分）":            "",
		"指标（10分）或（5分）":               "",
		"达标给10分，超时扣2分":               "",
		"每次扣（1分）":                    "",
		"每次扣除（1分）":                   "",
		"扣分上限2分":                     "",
		"上限10分钟":                     "",
		"满分10.5%":                    "",
		"满分5分 %":                     "",
		"指标（10分%）":                   "",
		"指标（5至10分）":                  "",
		"指标（20.25.5分）":               "",
		"指标（5分)":                     "",
		"指标（-5分）":                    "",
		"指标（1e3分）":                   "",
		"指标1.5分":                     "",
	} {
		if got := embeddedCap(original); got != want || got != "" && quotedCap(original, got) == nil {
			t.Errorf("source %q: got %q, want %q", original, got, want)
		}
	}
}

func TestScoreDeclaredCapAndLevels(t *testing.T) {
	for _, tc := range []struct {
		item, quote, want string
		pending           bool
	}{
		{"最低分值2分，最多可得10分", "最多可得10分", "最多可得10分", false},
		{"指标满分8分", "", "", true},
		{"指标（8分）或（10分）", "", "", true},
		{"指标满分10分", "", "满分10分", false},
		{"指标", "", "", false},
	} {
		t.Run(tc.item, func(t *testing.T) {
			tab := sampleGrid(t, []string{"指标", "优", "良", "实得"}, []string{tc.item, "10", "5", "10"}, []string{"其他", "10", "5", "5"})
			group := M{"item": 1, "levels": []int{2, 3}, "actual": 4, "rows": []int{2, 3}}
			if tc.quote != "" {
				group["caps"] = []string{tc.quote, "（10分）"}
				tab = sampleGrid(t, []string{"指标", "优", "良", "实得"}, []string{tc.item, "10", "5", "10"}, []string{"其他（10分）", "10", "5", "5"})
			}
			m, err := tab.mapping(M{"kind": "score", "headers": []int{1}, "reason": "按档位核对", "calculation": "sum", "groups": []M{group}, "total": []int{}})
			if err != nil {
				t.Fatal(err)
			}
			out, err := tab.score(m)
			if out == nil || len(out.items) != 2 || (err != nil) != tc.pending || flag(out.items[0], "pending") != tc.pending || flag(out.items[1], "pending") {
				t.Fatalf("explicit cap and grade conflict escaped or affected another row: %v", err)
			}
			if tc.pending {
				if out.amount != nil || len(out.rows[2]) != 0 {
					t.Fatal("ambiguous cap used for score or evidence")
				}
			} else if str(out.items[0], "limit") != "10" || str(out.items[0], "limit_quote") != tc.want || len(out.notes) > 0 {
				t.Errorf("wrong cap or quote: %v", pick(out.items[0], "limit", "limit_quote", "differences"))
			}
		})
	}
}

func TestScoreTotalDoesNotCoverAdjacentLane(t *testing.T) {
	for _, tc := range []struct {
		name   string
		last   []string
		merged int
		bad    bool
	}{
		{"missing", []string{"总分", "9", "丙(5分)"}, 0, true},
		{"empty_lane", []string{"总分", "9"}, 0, false},
		{"merged_total", []string{"总分", "9"}, 2, false},
		{"merged_note", []string{"总分", "9", "说明"}, 3, false},
		{"placeholders", []string{"总分", "9", "——", "——"}, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tab := sampleGrid(t, []string{"指标", "得分", "指标", "得分"}, []string{"甲(5分)", "5", "乙(5分)", "4"}, tc.last)
			if tc.merged > 0 {
				tab.cell(3, tc.merged).lastCol = 4
			}
			m := tableMapping{Kind: "score", Headers: []int{1}, Calculation: "sum", Total: []int{3, 2}, Groups: []scoreGroup{
				{Item: 1, Actual: 2, Rows: []int{2}, Caps: []string{"(5分)"}},
				{Item: 3, Actual: 4, Rows: []int{2}, Caps: []string{"(5分)"}},
			}}
			out, err := tab.score(m)
			if tc.bad {
				if err == nil || out != nil {
					t.Fatal("missing R3C4 hidden by R3C2 total")
				}
				if _, code, _ := validationDetail(err); code != "table_item_missing_score" {
					t.Fatalf("missing R3C4 hidden by R3C2 total: %v", err)
				}
			} else if err != nil || len(out.items) != 2 || exactScore(out.amount) != "9" {
				t.Fatalf("valid footer rejected: %v", err)
			}
		})
	}
}

func TestScorePartialScopeGuard(t *testing.T) {
	tab := sampleGrid(t, []string{"指标", "上限", "实得", "权重"}, []string{"甲", "5", "4", "50%"}, []string{"乙", "5", "", "50%"}, []string{"合计", "", "80", ""})
	m := tableMapping{Kind: "score", Calculation: "weighted", Headers: []int{1}, Groups: []scoreGroup{{Item: 1, Limit: 2, Actual: 3, Weight: 4, Rows: []int{2, 3}}}, Total: []int{4, 3}}
	report := M{"state": "running"}
	if err := tab.applyMapping(report, m); err == nil || str(report, "state") != "pending" || report["computed"] != nil ||
		len(maps(report["items"])) != 2 || len(verifiedScoreItems(report)) != 1 || len(maps(report["totals"])) > 0 {
		t.Fatal("missing score did not remain pending or acquired a derived total")
	}
	if row := maps(report["items"])[1]; len(maps(row["citations"])) < 1 || str(row, "actual") != "" || str(row, "cell") != "R3C3" {
		t.Error("blank score must retain its item reference without inserting zero")
	}
	for _, rows := range [][]int{{2}, {3}, {2, 3, 3}, {2, 3, 4}} {
		m.Groups[0].Rows = rows
		if out, err := tab.score(m); err == nil || out != nil {
			t.Fatalf("incomplete, duplicate or overlapping rows allowed: %v", rows)
		}
	}
}

func TestScoreLaneEvidence(t *testing.T) {
	for _, blank := range []bool{false, true} {
		tab := sampleGrid(t, []string{"指标", "满分", "实得分"}, []string{"甲", "5", "5"}, []string{"", "5", ""})
		tab.cell(2, 1).lastRow = 3
		if blank {
			tab.index[3].cells = append(tab.index[3].cells, &gridCell{row: 3, lastRow: 3, col: 3, lastCol: 3})
		}
		tab.bind()
		m := tableMapping{Kind: "score", Headers: []int{1}, Calculation: "sum", Groups: []scoreGroup{{Item: 1, Limit: 2, Actual: 3, Rows: []int{2}}}}
		if out, err := tab.score(m); err == nil || out != nil {
			t.Errorf("ignored independent limit on inherited indicator, blank cell=%v", blank)
		}
	}
	tab := sampleGrid(t, []string{"指标", "满分", "实得分", "指标", "实得分"}, []string{"甲", "5", "5", "乙", "4"})
	left := scoreGroup{Item: 1, Limit: 2, Actual: 3, Rows: []int{2}}
	for _, limit := range []int{2, 3} {
		right := scoreGroup{Item: 4, Limit: limit, Actual: 5, Rows: []int{2}}
		for _, groups := range [][]scoreGroup{{left, right}, {right, left}} {
			out, err := tab.score(tableMapping{Kind: "score", Headers: []int{1}, Calculation: "sum", Groups: groups})
			if limit == 3 && (err == nil || out != nil) || limit == 2 && (err != nil || len(out.items) != 2) {
				t.Errorf("incorrect cross-lane role check: limit=%d", limit)
			}
		}
	}
}

func TestScoreUnknownFooterAndChoice(t *testing.T) {
	tab := sampleGrid(t, []string{"指标", "满分", "实得分"}, []string{"甲", "5", "5"}, []string{"签字人", "", ""})
	r := M{}
	m := tableMapping{Kind: "score", Headers: []int{1}, Calculation: "sum", Groups: []scoreGroup{{Item: 1, Limit: 2, Actual: 3, Rows: []int{2, 3}}}}
	if err := tab.applyMapping(r, m); err == nil || tableItemCountKnown([]M{r}) || len(maps(r["items"])) != 1 || len(verifiedScoreItems(r)) != 1 || r["computed"] != nil {
		t.Error("non-scoring footer counted as a known item or valid score lost")
	}
	tab = sampleGrid(t, []string{"指标", "优", "良", "选择", "实得分"}, []string{"甲", "10", "5", "☐优☐良", "5"})
	r = M{}
	m.Groups = []scoreGroup{{Item: 1, Levels: []int{2, 3}, Choice: 4, Actual: 5, Rows: []int{2}}}
	if err := tab.applyMapping(r, m); err != nil || str(r, "state") != "pending" || !tableItemCountKnown([]M{r}) ||
		len(verifiedScoreItems(r)) != 0 || str(maps(r["items"])[0], "level") != "" {
		t.Error("unknown grade treated as verified")
	}
}

func TestScoreMisclassifiedAsForm(t *testing.T) {
	for _, tc := range []struct {
		header, values   []string
		contract, reject bool
	}{
		{[]string{"指标", "满分", "实得分"}, []string{"甲", "10", "8"}, false, true},
		{[]string{"指标", "满分", "实得分"}, []string{"甲", "10", "0"}, false, true},
		{[]string{"指标", "满分", "实得分"}, []string{"甲", "10", "8"}, true, false},
		{[]string{"指标", "满分", "实得分"}, []string{"甲", "10", ""}, false, false},
		{[]string{"指标", "服务次数", "实际次数"}, []string{"甲", "10", "8"}, false, false},
	} {
		tab := sampleGrid(t, tc.header, tc.values)
		tab.contract = tc.contract
		_, err := tab.mapping(M{"kind": "form", "headers": []int{1}, "reason": "合成", "other_numeric_columns": tab.numberColumns()})
		if (err != nil) != tc.reject {
			t.Errorf("misclassified score or false positive: %v, contract=%v, err=%v", tc.header, tc.contract, err)
		}
	}
}

func TestScoreTotalCannotSwallowDetail(t *testing.T) {
	footer := sampleGrid(t, []string{"指标", "满分", "实得分", "小计"}, []string{"甲", "5", "5", "5"}, []string{"合计", "", "", "5"})
	summed := tableMapping{Kind: "score", Headers: []int{1}, Calculation: "sum", Groups: []scoreGroup{{Item: 1, Limit: 2, Actual: 3, Subtotal: 4, Rows: []int{2}}}, Total: []int{3, 4}}
	if out, err := footer.score(summed); err != nil || len(out.totals) != 2 || len(out.notes) > 0 {
		t.Fatalf("valid subtotal footer rejected: %v", err)
	}
	for _, label := range []string{"乙", "合计"} {
		tab := sampleGrid(t, []string{"指标", "满分", "实得分"}, []string{"甲", "5", "5"}, []string{label, "5", "5"})
		m := tableMapping{Kind: "score", Headers: []int{1}, Calculation: "sum", Groups: []scoreGroup{{Item: 1, Limit: 2, Actual: 3, Rows: []int{2}}}, Total: []int{3, 3}}
		out, err := tab.score(m)
		if label == "乙" && (err == nil || out != nil) || label == "合计" && (err != nil || exactScore(out.amount) != "5") {
			t.Errorf("wrong total role for %s: %v", label, err)
		}
	}
	tab := sampleGrid(t, []string{"指标", "满分", "实得分"}, []string{"甲", "5", ""}, []string{"乙", "5", "5"})
	m := tableMapping{Kind: "score", Headers: []int{1, 2}, Calculation: "sum", Groups: []scoreGroup{{Item: 1, Limit: 2, Actual: 3, Rows: []int{3}}}}
	if out, err := tab.score(m); err == nil || out != nil {
		t.Fatal("header hid a detail with a separate limit")
	}
}

func TestScoreInterruptedCounts(t *testing.T) {
	review := M{"state": "running", "tables": []M{
		{"state": "running", "kind": "score", "items": []M{{"judgment": "support"}, {"pending": true}, {}}},
		{"state": "pending", "legacy": true},
	}}
	body := M{"table_state": "running", "table_review": review}
	applyTableCoverage(body, M{"state": "complete"}, true)
	if review["total_items_known"] != false || num(review, "pending_tables", 0) != 2 ||
		num(review, "reviewed_items", 0) != 1 || num(review, "total_items", 0) != 3 {
		t.Fatal("interruption lost known rows or hid an unparsed table")
	}
	if !tableItemCountKnown([]M{{"kind": "ledger"}, {"kind": "checklist"}, {"kind": "other"}, {"kind": "form"}}) {
		t.Fatal("known non-score tables must not create phantom unknown scores")
	}
}

func TestTableGapCompatibility(t *testing.T) {
	for _, review := range []M{
		{"pending_tables": 1}, {"total_items_known": false}, {"state": "running"},
		{"state": "complete", "total_items": 31, "reviewed_items": 30},
		{"tables": []M{{"state": "pending"}}},
		{"tables": []M{{"state": "complete", "items": []M{{"pending": true}}}}},
	} {
		if !tableGap(M{"table_state": "complete", "table_review": review}) {
			t.Errorf("incomplete table accepted: %v", review)
		}
	}
	if tableGap(M{}) || tableGap(M{"table_state": "complete", "table_review": M{"state": "complete", "total_items": 1, "reviewed_items": 1}}) {
		t.Error("historical complete report blocked")
	}
}

func TestScoreLongTableCacheIsolation(t *testing.T) {
	rows := [][]string{{"项目", "得分"}}
	for n := 0; n < 49; n++ {
		rows = append(rows, []string{fmt.Sprintf("合成%d（10点）", n), "9"})
	}
	tab := sampleGrid(t, rows...)
	model := M{"max_tokens": 480, "context_window": 32000}
	report := M{}
	jobs, finish, err := tab.mappingJobs(report, model)
	if err != nil || len(jobs) < 2 {
		t.Fatal("no partitions", err)
	}
	checks := M{}
	for _, j := range jobs {
		var owned []int
		for _, row := range maps(j.input["rows"]) {
			if n := num(row, "row", 0); n > 1 {
				owned = append(owned, n)
			}
		}
		reply := M{"kind": "score", "calculation": "sum", "headers": []int{1}, "total": []int{}, "reason": "原表每项独立", "groups": []M{{"item": 1, "actual": 2, "rows": owned}}}
		if err := j.validate(reply); err != nil {
			t.Fatal(err)
		}
		j.accept(reply, nil)
		checks[pointBatchKey(j.prompt, j.input, j.sources, model)] = reply
	}
	before := pack(checks)
	if err := finish(checks); err != nil || str(report, "computed") != "441" || len(maps(report["items"])) != 49 || before != pack(checks) {
		t.Fatal("joining a table corrupted per-window receipts or lost rows", err)
	}
}

// Two independent physical sheets. The second has three lanes, merged
// subtotals and caps in the rubric, not in their own numeric column.
func TestScoreLocalizedCoverage(t *testing.T) {
	for _, scenario := range []string{"complete", "ambiguous", "damaged", "unknown"} {
		t.Run(scenario, func(t *testing.T) {
			left := [][]string{{"指标", "上限", "实际"}}
			var rows []int
			for n := 2; n <= 19; n++ {
				left = append(left, []string{fmt.Sprintf("甲%d", n), "10", "8"})
				rows = append(rows, n)
			}
			right := [][]string{{"指标", "实际", "小计", "指标", "实际", "小计", "指标", "实际", "小计"}}
			for n := 2; n <= 6; n++ {
				fields := make([]string, 9)
				for j, count := range []int{4, 5, 4} {
					if n <= count+1 {
						fields[3*j] = fmt.Sprintf("乙%d（１０．５分）\n达标得１０．５分，每错一处扣1分。", n)
						fields[3*j+1] = "9"
					}
					if n == 2 {
						fields[3*j+2] = fmt.Sprint(count * 9)
					}
				}
				right = append(right, fields)
			}
			right = append(right, []string{"合计", "117"})
			switch scenario {
			case "ambiguous":
				right[2][3] = "乙（10分）或（5分），达标得5分"
			case "damaged":
				right[2][4] = "缺"
			}
			matrix := sampleGrid(t, right...)
			grid := object(object(matrix.index[2].src.seg["locator_meta"])["table"])
			for j, height := range []int{4, 5, 4} {
				maps(grid["cells"])[3*j+2]["rowspan"] = height
			}
			set := tableTraceInputs(sampleGrid(t, left...), matrix)
			var evidence, mappings atomic.Int32
			gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var req M
				if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
					t.Error(err)
					w.WriteHeader(400)
					return
				}
				msgs := maps(req["messages"])
				in := unpack(str(msgs[len(msgs)-1], "content"))
				reply := M{"batch_id": in["batch_id"]}
				switch str(in, "task") {
				case "table_map":
					mappings.Add(1)
					merge(reply, M{"kind": "score", "headers": []int{1}, "calculation": "sum",
						"total": []int{}, "reason": "合成原表", "other_numeric_columns": []int{}})
					if num(in, "width", 0) == 3 {
						reply["groups"] = []M{{"item": 1, "limit": 2, "actual": 3, "rows": rows}}
					} else if scenario == "unknown" {
						reply["kind"] = "uncertain"
					} else {
						reply["total"] = []int{7, 2}
						reply["groups"] = []M{
							{"item": 1, "actual": 2, "subtotal": 3, "rows": []int{2, 3, 4, 5}},
							{"item": 4, "actual": 5, "subtotal": 6, "rows": []int{2, 3, 4, 5, 6}, "caps": []string{"０．５分", "（5分）", "1分", "10.5分", ""}},
							{"item": 7, "actual": 8, "subtotal": 9, "rows": []int{2, 3, 4, 5}, "caps": []string{"10分"}},
						}
					}
				case "score_review":
					var results []M
					for _, item := range maps(in["items"]) {
						if str(in, "table") == "private-table-B" {
							if str(item, "limit") != "10.5" || str(item, "limit_quote") != "（１０．５分）" ||
								(scenario != "complete" && str(item, "cell") == "R3C5") {
								t.Error("unverified or fabricated item reached evidence review")
							}
						}
						evidence.Add(1)
						results = append(results, M{"cell": item["cell"], "judgment": "unrelated", "reason": "缺独立材料", "sources": []int{}})
					}
					reply["results"] = results
				default:
					t.Error("unexpected request")
				}
				_ = json.NewEncoder(w).Encode(M{"choices": []M{{"message": M{"content": pack(reply)}, "finish_reason": "stop"}}})
			}))
			defer gateway.Close()
			s := &Server{runtime: newRuntimeLog(t.TempDir()), key: make([]byte, 32)}
			model := textModelForRun(s.composeModel("team", Entity{}, M{"url": gateway.URL, "api_key": uid(),
				"text_protocol": textStandard, "max_tokens": 4096, "context_window": 65536, "max_retries": 0}))
			body := M{"review_version": indexedReviewVersion}
			op := Operation{ID: uid(), OwnerID: "team", Type: "audit"}
			run := tableRun{server: s, op: op, body: body, model: model}
			if !run.prepare(t.Context(), set) || !run.finish(t.Context(), set) {
				t.Fatal("cancelled")
			}
			review := object(body["table_review"])
			tab := run.reports[1]
			total, checked, pending := 31, 31, 0
			switch scenario {
			case "complete":
				if str(tab, "computed") != "117" || len(maps(tab["totals"])) != 4 || tableGap(body) {
					t.Fatalf("missing valid total: %v", tab["pending"])
				}
			case "unknown":
				total, checked, pending = 18, 18, 1
			default:
				checked, pending = 30, 1
				if tab["computed"] != nil || len(maps(tab["totals"])) != 2 || len(stringsOf(tab["differences"])) != 0 {
					t.Fatalf("incomplete total or subtotal: %v", tab["totals"])
				}
				for _, row := range maps(tab["items"]) {
					if str(row, "cell") == "R3C5" && (!flag(row, "pending") || row["judgment"] != nil || len(maps(row["citations"])) < 1) {
						t.Error("lost original or false completed item")
					}
				}
				if len(maps(tableContext(run.tables[1].index[3].src)["scores"])) != 2 {
					t.Error("unverified item entered score context")
				}
			}
			if num(review, "total_items", -1) != total || num(review, "reviewed_items", -1) != checked ||
				num(review, "pending_tables", -1) != pending || review["total_items_known"] != (scenario != "unknown") ||
				tableGap(body) != (pending != 0) || evidence.Load() != int32(checked) || mappings.Load() != 2 {
				t.Fatalf("bad summary: %v, %v", pick(review, "state", "total_items", "reviewed_items", "pending_tables", "total_items_known"), tab["pending"])
			}
			for _, rec := range run.checks {
				hit := object(rec)
				if str(hit, "kind") == "score" && len(maps(unpack(pack(hit))["groups"])) == 3 {
					if pending != 0 || strings.Contains(pack(hit), "（5分）") {
						t.Error("invalid mapping cached")
					}
				}
			}
			again := tableRun{server: s, op: op, body: unpack(pack(body)), model: model}
			if !again.prepare(t.Context(), set) || !again.finish(t.Context(), set) || mappings.Load() != int32(2+pending) || evidence.Load() != int32(checked) {
				t.Error("did not selectively reuse validated receipts")
			}
		})
	}
}
