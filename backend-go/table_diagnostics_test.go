package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
)

func TestTableMappingValidationCodesAndSanitization(t *testing.T) {
	const sentinel = "private-secret-cell"

	baseTable := sampleGrid(t,
		[]string{"序号", "指标", "实得", "上限"},
		[]string{"1", "巡检 " + sentinel + "（10分）", "8", "10"},
		[]string{"2", "培训 " + sentinel + "（10分）", "10", "10"},
		[]string{"", "合计", "18", ""},
	)
	symbolTable := sampleGrid(t,
		[]string{"项目", "状态（○到场，√远程）" + sentinel},
		[]string{"一 " + sentinel, "○"},
		[]string{"二 " + sentinel, "√"},
	)
	contractTable := sampleGrid(t,
		[]string{"指标", "分值", "实得"},
		[]string{"条款 " + sentinel, "10", "10"},
	)
	contractTable.contract = true

	weightedTable := sampleGrid(t,
		[]string{"指标", "权重", "上限", "实得"},
		[]string{"甲 " + sentinel, "40%", "10", "8"},
		[]string{"乙 " + sentinel, "40%", "10", "9"},
	)
	subtotalTable := sampleGrid(t,
		[]string{"分组", "指标", "上限", "实得", "小计"},
		[]string{"一", "甲 " + sentinel, "10", "8", "8"},
		[]string{"二", "乙 " + sentinel, "10", "9", ""},
	)
	levelsTable := sampleGrid(t,
		[]string{"指标", "优", "良", "实得", "扣分"},
		[]string{"甲 " + sentinel, "10", "8", "8", "非数字"},
	)
	badScoreTable := sampleGrid(t,
		[]string{"指标", "上限", "实得"},
		[]string{"甲 " + sentinel, "10", "10分"},
		[]string{"乙 " + sentinel, "-5", "3"},
		[]string{"丙 " + sentinel, "10", ""},
	)

	// Long table for window checks
	longLines := [][]string{{"指标", "实得", "上限"}}
	for i := 0; i < 40; i++ {
		longLines = append(longLines, []string{"项" + sentinel + strings.Repeat("文", 40), "2", "2"})
	}
	longLines = append(longLines, []string{"合计", "80", ""})
	longTable := sampleGrid(t, longLines...)
	win1 := &tableWindow{rows: longTable.rows[:15]}
	win2 := &tableWindow{context: longTable.rows[:1], rows: longTable.rows[15:]}

	validGroup := M{"item": 2, "actual": 3, "limit": 4, "rows": []int{2, 3}}
	validScoreReply := func(overrides M) M {
		base := M{
			"kind": "score", "headers": []int{1}, "reason": "按表头定位",
			"calculation": "sum", "total": []int{4, 3}, "groups": []M{validGroup},
			"other_numeric_columns": []int{1},
		}
		return merge(base, overrides)
	}

	s := &Server{runtime: newRuntimeLog(t.TempDir())}
	act := &modelActivity{capture: true}
	ctx := context.WithValue(
		withTrace(context.Background(), traceInfo{request: uid(), operation: uid(), kind: "audit", stage: "table_mapping"}),
		modelActivityKey{}, act,
	)

	cases := []struct {
		name       string
		trigger    func() error
		wantReason string
		wantCode   string
	}{
		// Stream / Strict JSON & batch
		{"stream_json_invalid", func() error { _, err := streamObject("not-json " + sentinel); return err }, "result_json", "stream_json_invalid"},
		{"strict_json_invalid", func() error { _, err := strictObject("null"); return err }, "result_json", "strict_json_invalid"},
		{"strict_json_duplicate_key", func() error { _, err := strictObject(`{"a":1,"a":2}`); return err }, "duplicate", "strict_json_duplicate_key"},

		// Split 5-in-1 (table_grid.go:244-246)
		{"table_schema_type", func() error { _, err := baseTable.mapping(validScoreReply(M{"headers": []string{"1"}})); return err }, "validation_failed", "table_schema_type"},
		{"table_reason_empty", func() error { _, err := baseTable.mapping(validScoreReply(M{"reason": "   "})); return err }, "validation_failed", "table_reason_empty"},
		{"table_reason_too_long", func() error {
			_, err := baseTable.mapping(validScoreReply(M{"reason": strings.Repeat("甲", 401)}))
			return err
		}, "validation_failed", "table_reason_too_long"},
		{"table_headers_missing", func() error {
			r := validScoreReply(nil)
			delete(r, "headers")
			_, err := baseTable.mapping(r)
			return err
		}, "validation_failed", "table_headers_missing"},
		{"table_kind_invalid", func() error { _, err := baseTable.mapping(validScoreReply(M{"kind": "summary"})); return err }, "validation_failed", "table_kind_invalid"},

		// Previously misclassified as "duplicate" #1
		{"table_header_row_invalid_oob", func() error { _, err := baseTable.mapping(validScoreReply(M{"headers": []int{99}})); return err }, "validation_failed", "table_header_row_invalid"},
		{"table_header_row_invalid_order", func() error { _, err := baseTable.mapping(validScoreReply(M{"headers": []int{2, 1}})); return err }, "validation_failed", "table_header_row_invalid"},

		// Split 4-in-1 (table_grid.go:256-257)
		{"table_score_headers_empty", func() error { _, err := baseTable.mapping(validScoreReply(M{"headers": []int{}})); return err }, "validation_failed", "table_score_headers_empty"},
		{"table_score_groups_empty", func() error { _, err := baseTable.mapping(validScoreReply(M{"groups": []M{}})); return err }, "validation_failed", "table_score_groups_empty"},
		{"table_score_total_missing", func() error { _, err := baseTable.mapping(validScoreReply(M{"total": nil})); return err }, "validation_failed", "table_score_total_missing"},
		{"table_score_calc_invalid", func() error { _, err := baseTable.mapping(validScoreReply(M{"calculation": "avg"})); return err }, "validation_failed", "table_score_calc_invalid"},
		{"table_total_anchor_invalid", func() error { _, err := baseTable.mapping(validScoreReply(M{"total": []int{4, 1}})); return err }, "validation_failed", "table_total_anchor_invalid"},
		{"table_nonscore_has_score_fields", func() error {
			_, err := baseTable.mapping(M{"kind": "ledger", "headers": []int{1}, "reason": "台账", "total": []int{4, 3}, "other_numeric_columns": []int{1, 3, 4}})
			return err
		}, "validation_failed", "table_nonscore_has_score_fields"},

		// Account numeric columns (previously misclassified as "duplicate" #2 + unmapped)
		{"table_aux_numeric_col_invalid", func() error {
			_, err := baseTable.mapping(validScoreReply(M{"other_numeric_columns": []int{2}}))
			return err
		}, "validation_failed", "table_aux_numeric_col_invalid"},
		{"table_unmapped_numeric_cols", func() error {
			_, err := baseTable.mapping(validScoreReply(M{"other_numeric_columns": []int{}}))
			return err
		}, "validation_failed", "table_unmapped_numeric_cols"},

		// Symbols (previously misclassified as "duplicate" #3)
		{"table_legend_count_mismatch", func() error {
			_, err := symbolTable.mapping(M{"kind": "checklist", "headers": []int{1}, "reason": "检查表"})
			return err
		}, "validation_failed", "table_legend_count_mismatch"},
		{"table_legend_key_mismatch", func() error {
			_, err := symbolTable.mapping(M{"kind": "checklist", "headers": []int{1}, "reason": "检查表", "legends": []M{
				{"column": 2, "symbol": "○", "row": 1, "quote": "○到场"},
				{"column": 2, "symbol": "○", "row": 1, "quote": "○到场"},
			}})
			return err
		}, "validation_failed", "table_legend_key_mismatch"},
		{"table_legend_anchor_invalid", func() error {
			_, err := symbolTable.mapping(M{"kind": "checklist", "headers": []int{1}, "reason": "检查表", "legends": []M{
				{"column": 2, "symbol": "○", "row": 2, "quote": "○"},
				{"column": 2, "symbol": "√", "row": 1, "quote": "√远程"},
			}})
			return err
		}, "validation_failed", "table_legend_anchor_invalid"},
		{"table_legend_mixed_symbol", func() error {
			_, err := symbolTable.mapping(M{"kind": "checklist", "headers": []int{1}, "reason": "检查表", "legends": []M{
				{"column": 2, "symbol": "○", "row": 1, "quote": "○到场，√远程"},
				{"column": 2, "symbol": "√", "row": 1, "quote": "√远程"},
			}})
			return err
		}, "validation_failed", "table_legend_mixed_symbol"},

		// Contract table forbidden
		{"table_contract_score_forbidden", func() error {
			jobs, _, err := contractTable.mappingJobs(M{}, M{"context_window": 16000, "max_tokens": 2000})
			if err != nil {
				t.Fatal(err)
			}
			return jobs[0].validate(M{"kind": "score", "headers": []int{1}, "reason": "合同", "calculation": "sum", "total": []int{}, "groups": []M{{"item": 1, "limit": 2, "actual": 3, "rows": []int{2}}}})
		}, "validation_failed", "table_contract_score_forbidden"},

		// Long table partition checks (previously misclassified as "duplicate" #4)
		{"table_win_header_out_of_scope", func() error {
			return win2.check(tableMapping{Kind: "score", Headers: []int{2}, Calculation: "sum"}, longTable)
		}, "validation_failed", "table_win_header_out_of_scope"},
		{"table_win_total_cross_batch", func() error {
			return win1.check(tableMapping{Kind: "score", Headers: []int{1}, Total: []int{42, 2}, Calculation: "sum"}, longTable)
		}, "validation_failed", "table_win_total_cross_batch"},
		{"table_win_group_rows_invalid", func() error {
			return win1.check(tableMapping{Kind: "score", Headers: []int{1}, Calculation: "sum", Groups: []scoreGroup{{Item: 1, Actual: 2, Limit: 3, Rows: nil}}}, longTable)
		}, "validation_failed", "table_win_group_rows_invalid"},
		{"table_win_score_row_invalid", func() error {
			return win2.check(tableMapping{Kind: "score", Headers: []int{1}, Calculation: "sum", Groups: []scoreGroup{{Item: 1, Actual: 2, Limit: 3, Rows: []int{2}}}}, longTable)
		}, "validation_failed", "table_win_score_row_invalid"},
		{"table_win_score_omitted", func() error {
			return win1.check(tableMapping{Kind: "score", Headers: []int{1}, Calculation: "sum", Groups: []scoreGroup{{Item: 1, Actual: 2, Limit: 3, Rows: []int{2}}}}, longTable)
		}, "validation_failed", "table_win_score_omitted"},

		// Score table validations (including previously misclassified as "duplicate" #5, #6, #7 + #26)
		{"table_group_schema_invalid", func() error {
			_, err := baseTable.score(tableMapping{Kind: "score", Headers: []int{1}, Calculation: "sum", Groups: []scoreGroup{{Item: 2, Actual: 3, Rows: []int{2, 3}}}})
			return err
		}, "validation_failed", "table_group_schema_invalid"},
		{"table_group_col_invalid", func() error {
			_, err := baseTable.score(tableMapping{Kind: "score", Headers: []int{1}, Calculation: "sum", Groups: []scoreGroup{{Item: 2, Actual: 3, Limit: 9, Rows: []int{2, 3}}}})
			return err
		}, "validation_failed", "table_group_col_invalid"},
		{"table_level_header_invalid", func() error {
			dupHead := sampleGrid(t, []string{"指标", "优", "优", "实得"}, []string{"甲 " + sentinel, "10", "8", "8"})
			_, err := dupHead.score(tableMapping{Kind: "score", Headers: []int{1}, Calculation: "sum", Groups: []scoreGroup{{Item: 1, Actual: 4, Levels: []int{2, 3}, Rows: []int{2}}}})
			return err
		}, "validation_failed", "table_level_header_invalid"},
		{"table_total_overlaps_rows", func() error {
			_, err := baseTable.score(tableMapping{Kind: "score", Headers: []int{1}, Calculation: "sum", Total: []int{2, 3}, Groups: []scoreGroup{{Item: 2, Actual: 3, Limit: 4, Rows: []int{2, 3}}}})
			return err
		}, "validation_failed", "table_total_overlaps_rows"},
		{"table_actual_col_duplicate", func() error {
			g := scoreGroup{Item: 2, Actual: 3, Limit: 4, Rows: []int{2, 3}}
			_, err := baseTable.score(tableMapping{Kind: "score", Headers: []int{1}, Calculation: "sum", Total: []int{4, 3}, Groups: []scoreGroup{g, g}})
			return err
		}, "validation_failed", "table_actual_col_duplicate"},
		{"table_score_row_invalid", func() error {
			_, err := baseTable.score(tableMapping{Kind: "score", Headers: []int{1}, Calculation: "sum", Total: []int{4, 3}, Groups: []scoreGroup{{Item: 2, Actual: 3, Limit: 4, Rows: []int{3, 2}}}})
			return err
		}, "validation_failed", "table_score_row_invalid"},
		{"table_item_cell_missing", func() error {
			emptyItem := sampleGrid(t, []string{"指标", "上限", "实得"}, []string{"", "10", "8"})
			_, err := emptyItem.score(tableMapping{Kind: "score", Headers: []int{1}, Calculation: "sum", Groups: []scoreGroup{{Item: 1, Limit: 2, Actual: 3, Rows: []int{2}}}})
			return err
		}, "validation_failed", "table_item_cell_missing"},
		{"table_actual_value_invalid", func() error {
			_, err := badScoreTable.score(tableMapping{Kind: "score", Headers: []int{1}, Calculation: "sum", Groups: []scoreGroup{{Item: 1, Limit: 2, Actual: 3, Rows: []int{2}}}})
			return err
		}, "validation_failed", "table_actual_value_invalid"},
		{"table_limit_cell_invalid", func() error {
			badLim := sampleGrid(t, []string{"指标", "上限", "实得"}, []string{"甲 " + sentinel, "待定", "5"})
			_, err := badLim.score(tableMapping{Kind: "score", Headers: []int{1}, Calculation: "sum", Groups: []scoreGroup{{Item: 1, Limit: 2, Actual: 3, Rows: []int{2}}}})
			return err
		}, "validation_failed", "table_limit_cell_invalid"},
		{"table_cap_quote_invalid", func() error {
			_, err := baseTable.score(tableMapping{Kind: "score", Headers: []int{1}, Calculation: "sum", Total: []int{4, 3}, Groups: []scoreGroup{{Item: 2, Actual: 3, Rows: []int{2, 3}, Caps: []string{"10", "（10分）"}}}})
			return err
		}, "citation_mismatch", "table_cap_quote_invalid"},
		{"table_level_value_invalid", func() error {
			badLvl := sampleGrid(t, []string{"指标", "优", "实得"}, []string{"甲 " + sentinel, "无", "8"})
			_, err := badLvl.score(tableMapping{Kind: "score", Headers: []int{1}, Calculation: "sum", Groups: []scoreGroup{{Item: 1, Levels: []int{2}, Actual: 3, Rows: []int{2}}}})
			return err
		}, "validation_failed", "table_level_value_invalid"},
		{"table_limit_negative", func() error {
			_, err := badScoreTable.score(tableMapping{Kind: "score", Headers: []int{1}, Calculation: "sum", Groups: []scoreGroup{{Item: 1, Limit: 2, Actual: 3, Rows: []int{3}}}})
			return err
		}, "validation_failed", "table_limit_negative"},
		{"table_deduction_invalid", func() error {
			_, err := levelsTable.score(tableMapping{Kind: "score", Headers: []int{1}, Calculation: "sum", Groups: []scoreGroup{{Item: 1, Levels: []int{2, 3}, Actual: 4, Deduction: 5, Rows: []int{2}}}})
			return err
		}, "validation_failed", "table_deduction_invalid"},
		{"table_weight_cell_invalid", func() error {
			zeroLim := sampleGrid(t, []string{"指标", "权重", "上限", "实得"}, []string{"甲 " + sentinel, "100%", "0", "0"})
			_, err := zeroLim.score(tableMapping{Kind: "score", Headers: []int{1}, Calculation: "weighted", Groups: []scoreGroup{{Item: 1, Weight: 2, Limit: 3, Actual: 4, Rows: []int{2}}}})
			return err
		}, "validation_failed", "table_weight_cell_invalid"},
		{"table_weight_value_invalid", func() error {
			badW := sampleGrid(t, []string{"指标", "权重", "上限", "实得"}, []string{"甲 " + sentinel, "120%", "10", "8"})
			_, err := badW.score(tableMapping{Kind: "score", Headers: []int{1}, Calculation: "weighted", Groups: []scoreGroup{{Item: 1, Weight: 2, Limit: 3, Actual: 4, Rows: []int{2}}}})
			return err
		}, "validation_failed", "table_weight_value_invalid"},
		{"table_subtotal_cell_missing", func() error {
			_, err := subtotalTable.score(tableMapping{Kind: "score", Headers: []int{1}, Calculation: "sum", Groups: []scoreGroup{{Group: 1, Item: 2, Limit: 3, Actual: 4, Subtotal: 5, Rows: []int{2, 3}}}})
			return err
		}, "validation_failed", "table_subtotal_cell_missing"},
		{"table_header_contains_score", func() error {
			_, err := baseTable.score(tableMapping{Kind: "score", Headers: []int{1, 2}, Calculation: "sum", Total: []int{4, 3}, Groups: []scoreGroup{{Item: 2, Actual: 3, Limit: 4, Rows: []int{3}}}})
			return err
		}, "validation_failed", "table_header_contains_score"},
		{"table_item_missing_score", func() error {
			blankActual := sampleGrid(t, []string{"指标", "上限", "实得"}, []string{"甲 " + sentinel, "10", "8"}, []string{"乙 " + sentinel, "10", ""})
			_, err := blankActual.score(tableMapping{Kind: "score", Headers: []int{1}, Calculation: "sum", Groups: []scoreGroup{{Item: 1, Limit: 2, Actual: 3, Rows: []int{2}}}})
			return err
		}, "validation_failed", "table_item_missing_score"},
		{"table_actual_cell_unverified", func() error {
			_, err := baseTable.score(tableMapping{Kind: "score", Headers: []int{1}, Calculation: "sum", Total: []int{4, 3}, Groups: []scoreGroup{{Item: 2, Actual: 3, Limit: 4, Rows: []int{2}}}})
			return err
		}, "validation_failed", "table_actual_cell_unverified"},
		{"table_subtotal_scope_invalid", func() error {
			orphanSub := sampleGrid(t, []string{"指标", "上限", "实得", "小计"}, []string{"甲 " + sentinel, "10", "8", "8"}, []string{"", "", "", "9"})
			_, err := orphanSub.score(tableMapping{Kind: "score", Headers: []int{1}, Calculation: "sum", Groups: []scoreGroup{{Item: 1, Limit: 2, Actual: 3, Subtotal: 4, Rows: []int{2}}}})
			return err
		}, "validation_failed", "table_subtotal_scope_invalid"},
		{"table_subtotal_value_missing", func() error {
			badSubVal := sampleGrid(t, []string{"指标", "上限", "实得", "小计"}, []string{"甲 " + sentinel, "10", "8", "待填"})
			_, err := badSubVal.score(tableMapping{Kind: "score", Headers: []int{1}, Calculation: "sum", Groups: []scoreGroup{{Item: 1, Limit: 2, Actual: 3, Subtotal: 4, Rows: []int{2}}}})
			return err
		}, "validation_failed", "table_subtotal_value_missing"},
		{"table_weight_sum_invalid", func() error {
			_, err := weightedTable.score(tableMapping{Kind: "score", Headers: []int{1}, Calculation: "weighted", Groups: []scoreGroup{{Item: 1, Weight: 2, Limit: 3, Actual: 4, Rows: []int{2, 3}}}})
			return err
		}, "validation_failed", "table_weight_sum_invalid"},

		// Score evidence (checkedJudgments E1-E7)
		{"score_ev_results_mismatch", func() error {
			_, err := checkedJudgments(M{"results": []M{}}, []M{{"cell": "R2C3"}}, nil, nil)
			return err
		}, "validation_failed", "score_ev_results_mismatch"},
		{"score_ev_item_invalid", func() error {
			_, err := checkedJudgments(M{"results": []M{{"cell": "R2C3", "judgment": "bad", "reason": "x", "sources": []int{}}}}, []M{{"cell": "R2C3"}}, nil, nil)
			return err
		}, "validation_failed", "score_ev_item_invalid"},
		{"score_ev_source_index_invalid", func() error {
			_, err := checkedJudgments(M{"results": []M{{"cell": "R2C3", "judgment": "uncertain", "reason": "x", "sources": []int{9}}}}, []M{{"cell": "R2C3"}}, []passage{{text: sentinel}}, nil)
			return err
		}, "id_mismatch", "score_ev_source_index_invalid"},
		{"score_ev_cross_item_source", func() error {
			_, err := checkedJudgments(M{"results": []M{{"cell": "R2C3", "judgment": "support", "reason": "x", "sources": []int{1}}}}, []M{{"cell": "R2C3"}}, []passage{{text: sentinel}}, map[string]map[int]bool{"R2C3": {2: false}})
			return err
		}, "validation_failed", "score_ev_cross_item_source"},
		{"score_ev_no_delivery_proof", func() error {
			_, err := checkedJudgments(M{"results": []M{{"cell": "R2C3", "judgment": "support", "reason": "x", "sources": []int{1}}}}, []M{{"cell": "R2C3"}}, []passage{{contract: true, text: sentinel}}, nil)
			return err
		}, "evidence_mismatch", "score_ev_no_delivery_proof"},
		{"score_ev_unrelated_invalid", func() error {
			_, err := checkedJudgments(M{"results": []M{{"cell": "R2C3", "judgment": "unrelated", "reason": "x", "sources": []int{1}}}}, []M{{"cell": "R2C3"}}, []passage{{text: sentinel}}, nil)
			return err
		}, "validation_failed", "score_ev_unrelated_invalid"},
		{"score_ev_conflict_omitted", func() error {
			_, err := checkedJudgments(M{"results": []M{{"cell": "R2C3", "judgment": "support", "reason": "x", "sources": []int{1}}}}, []M{{"cell": "R2C3"}}, []passage{{text: sentinel}, {text: sentinel}}, map[string]map[int]bool{"R2C3": {1: true, 2: true}})
			return err
		}, "validation_failed", "score_ev_conflict_omitted"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.trigger()
			if err == nil {
				t.Fatalf("expected validation error for %s", tc.name)
			}
			reason, code, label := validationDetail(err)
			if reason != tc.wantReason || code != tc.wantCode || label == "" || !internalCode.MatchString(code) {
				t.Fatalf("got reason=%q code=%q label=%q, want reason=%q code=%q", reason, code, label, tc.wantReason, tc.wantCode)
			}
			if strings.Contains(code+label+err.Error(), sentinel) {
				t.Fatalf("sentinel leaked in validation error: %q %q %q", code, label, err.Error())
			}
			fields := M{"attempt": 1, "phase": "validate", "validation_code": code}
			s.attemptResult(ctx, fields, reason, label, "retry", 0)
		})
	}

	rows := readEvents(t, s.runtime)
	if strings.Contains(pack(rows)+pack(act.issues), sentinel) {
		t.Fatal("sentinel leaked into runtime log or model_issues")
	}
}

func TestTableMappingRetryFeedbackAndLogCorrelation(t *testing.T) {
	t.Setenv("AUDIT_DEFAULT_TEXT_PROTOCOL", "")
	const sentinel = "private-table-secret"

	makeEvidenceSet := func(t *testing.T) evidenceSet {
		t.Helper()
		tab := sampleGrid(t,
			[]string{"序号", "巡检项", "数量"},
			[]string{"1", "设备巡检 " + sentinel, "5"},
			[]string{"2", "机房巡检 " + sentinel, "3"},
		)
		var passages []passage
		for _, r := range tab.rows {
			passages = append(passages, r.src)
		}
		return evidenceSet{files: []M{tab.file}, passages: passages}
	}

	t.Run("retry_succeeds_after_250ms_with_feedback_and_correlation", func(t *testing.T) {
		var calls atomic.Int32
		var secondSystem string
		gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var req M
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Errorf("decode request: %v", err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			msgs := maps(req["messages"])
			task := unpack(str(msgs[len(msgs)-1], "content"))
			batchID := str(task, "batch_id")
			turn := calls.Add(1)
			w.Header().Set("Content-Type", "text/event-stream")
			if turn == 1 {
				// Missing other_numeric_columns -> table_unmapped_numeric_cols
				bad := pack(M{"batch_id": batchID, "kind": "ledger", "headers": []int{1}, "reason": "台账", "other_numeric_columns": []int{}})
				_, _ = io.WriteString(w, sseContent("```json\n"+bad+"\n```")+sseLine(M{}, "stop")+sseDone)
				return
			}
			secondSystem = str(msgs[0], "content")
			good := pack(M{"batch_id": batchID, "kind": "ledger", "headers": []int{1}, "reason": "台账", "other_numeric_columns": []int{1, 3}})
			_, _ = io.WriteString(w, sseContent("```json\n"+good+"\n```")+sseLine(M{}, "stop")+sseDone)
		}))
		defer gateway.Close()

		s := &Server{runtime: newRuntimeLog(t.TempDir()), key: make([]byte, 32)}
		opID := uid()
		act := &modelActivity{capture: true}
		s.modelActivity.Store(opID, act)
		ctx := context.WithValue(
			withTrace(context.Background(), traceInfo{request: uid(), operation: opID, kind: "audit"}),
			modelActivityKey{}, act,
		)
		model := textModelForRun(s.composeModel("team", Entity{}, M{
			"url": gateway.URL, "api_key": "sk-private-key", "model_id": "m",
			"context_window": 32768, "text_protocol": textStream, "max_retries": 1,
		}))
		run := tableRun{server: s, op: Operation{ID: opID, OwnerID: "team", Type: "audit"}, body: M{}, model: model}
		if !run.prepare(ctx, makeEvidenceSet(t)) {
			t.Fatal("prepare cancelled unexpectedly")
		}
		if calls.Load() != 2 {
			t.Fatalf("expected 2 calls, got %d", calls.Load())
		}
		if !strings.Contains(secondSystem, "上次校验失败：") || !strings.Contains(secondSystem, "原表仍有数值列未说明用途") {
			t.Fatalf("retry feedback missing in system message: %q", secondSystem)
		}
		if str(run.reports[0], "state") != "complete" {
			t.Fatalf("expected complete table report, got %+v", run.reports[0])
		}
		rows := readEvents(t, s.runtime)
		if strings.Contains(pack(rows)+pack(act.issues), "private-") {
			t.Fatal("leaked private content")
		}
		var starts, attempts []M
		for _, row := range rows {
			if strings.HasPrefix(str(row, "event"), "model.") && (num(row, "table_index", 0) != 1 ||
				num(row, "table_batch", 0) != 1 || num(row, "table_batches", 0) != 1 ||
				num(row, "row_start", 0) != 1 || num(row, "row_end", 0) != 3) {
				t.Fatalf("missing retry table coordinates: %+v", row)
			}
			switch row["event"] {
			case "model.start":
				starts = append(starts, row)
			case "model.attempt":
				attempts = append(attempts, row)
			}
		}
		if len(starts) != 2 || len(attempts) != 2 {
			t.Fatalf("expected 2 starts & 2 attempts, got %d/%d", len(starts), len(attempts))
		}
		if pack(attempts[0]["unmapped_columns"]) != "[1,3]" || num(attempts[0], "unmapped_count", 0) != 2 ||
			attempts[1]["unmapped_columns"] != nil || starts[1]["unmapped_columns"] != nil {
			t.Fatal("missing or stale unmapped column metadata")
		}
		callID := str(attempts[0], "call_id")
		if callID == "" || str(attempts[1], "call_id") != callID || str(starts[1], "call_id") != callID {
			t.Fatal("call_id not shared across retry")
		}
		if attempts[0]["stage"] != "table_mapping" || attempts[0]["level"] != "warn" ||
			attempts[0]["reason"] != "validation_failed" || attempts[0]["validation_code"] != "table_unmapped_numeric_cols" ||
			attempts[0]["next"] != "retry" || num(attempts[0], "delay_ms", 0) != 250 ||
			num(attempts[0], "status", 0) != 200 || attempts[0]["finish_reason"] != "stop" || !flag(attempts[0], "stream_done") {
			t.Fatalf("unexpected 1st attempt: %+v", attempts[0])
		}
		if starts[1]["retry_of_reason"] != "validation_failed" || starts[1]["retry_of_code"] != "table_unmapped_numeric_cols" {
			t.Fatalf("2nd model.start missing retry correlation: %+v", starts[1])
		}
		if attempts[1]["level"] != "info" || attempts[1]["reason"] != "ok" || attempts[1]["next"] != "complete" ||
			attempts[1]["retry_of_reason"] != "validation_failed" || attempts[1]["retry_of_code"] != "table_unmapped_numeric_cols" {
			t.Fatalf("unexpected 2nd attempt: %+v", attempts[1])
		}
		if len(act.issues) != 1 || act.retries != 1 ||
			act.issues[0]["stage"] != "table_mapping" || act.issues[0]["validation_code"] != "table_unmapped_numeric_cols" ||
			!flag(act.issues[0], "stream") || num(act.issues[0], "max_tokens", 0) != 16384 || num(act.issues[0], "request_bytes", 0) <= 0 {
			t.Fatalf("unexpected model_issues: retries=%d issues=%+v", act.retries, act.issues)
		}

		// Verify reportView & centerReviewView expose model_issues while taskProgress does NOT
		opMeta := M{"stage": "finished"}
		s.addActivity(opID, opMeta, false)
		op := Operation{ID: opID, OwnerID: "team", Type: "audit", Status: "completed", Body: pack(opMeta)}
		audit := Audit{ID: uid(), OwnerID: "team", OperationID: opID, Body: pack(M{"table_state": "complete", "table_review": run.body["table_review"]})}
		rv := reportView(nil, audit, op)
		if len(maps(rv["model_issues"])) != 1 || num(rv, "model_issues_omitted", -1) != 0 || num(rv, "model_retries", 0) != 1 {
			t.Fatalf("reportView did not expose model diagnostics: %+v", rv)
		}
		docOp := Operation{ID: opID, OwnerID: "team", Type: "doc_review", Status: "completed", Body: pack(opMeta)}
		cv := s.centerReviewView(docOp)
		if len(maps(cv["model_issues"])) != 1 || num(cv, "model_issues_omitted", -1) != 0 || num(cv, "model_retries", 0) != 1 {
			t.Fatalf("centerReviewView did not expose model diagnostics: %+v", cv)
		}
		tp := s.taskProgress(op)
		if tp["model_issues"] != nil || tp["model_issues_omitted"] != nil {
			t.Fatalf("taskProgress must NOT expose model_issues: %+v", tp)
		}
		// Historical snapshot without model_issues omits those fields cleanly
		legacyOp := Operation{ID: uid(), OwnerID: "team", Type: "audit", Status: "completed", Body: `{}`}
		legacyRV := reportView(nil, Audit{ID: uid(), OwnerID: "team", OperationID: legacyOp.ID, Body: `{}`}, legacyOp)
		if legacyRV["model_issues"] != nil || legacyRV["model_issues_omitted"] != nil || legacyRV["model_retries"] != nil {
			t.Fatalf("historical snapshot should omit absent model diagnostics: %+v", legacyRV)
		}
	})

	t.Run("two_different_validation_failures_exhausted", func(t *testing.T) {
		var calls atomic.Int32
		gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var req M
			_ = json.NewDecoder(r.Body).Decode(&req)
			msgs := maps(req["messages"])
			batchID := str(unpack(str(msgs[len(msgs)-1], "content")), "batch_id")
			w.Header().Set("Content-Type", "text/event-stream")
			if calls.Add(1) == 1 {
				bad1 := pack(M{"batch_id": batchID, "kind": "ledger", "headers": []int{1}, "reason": "台账", "other_numeric_columns": []int{}})
				_, _ = io.WriteString(w, sseContent(bad1)+sseLine(M{}, "stop")+sseDone)
				return
			}
			bad2 := pack(M{"batch_id": batchID, "kind": "ledger", "headers": []int{1}, "reason": strings.Repeat("长", 401), "other_numeric_columns": []int{1, 3}})
			_, _ = io.WriteString(w, sseContent(bad2)+sseLine(M{}, "stop")+sseDone)
		}))
		defer gateway.Close()

		s := &Server{runtime: newRuntimeLog(t.TempDir()), key: make([]byte, 32)}
		act := &modelActivity{capture: true}
		ctx := context.WithValue(withTrace(context.Background(), traceInfo{request: uid(), operation: uid(), kind: "audit"}), modelActivityKey{}, act)
		model := textModelForRun(s.composeModel("team", Entity{}, M{"url": gateway.URL, "api_key": "k", "context_window": 32768, "text_protocol": textStream, "max_retries": 1}))
		run := tableRun{server: s, op: Operation{ID: uid(), OwnerID: "team", Type: "audit"}, body: M{}, model: model}
		if !run.prepare(ctx, makeEvidenceSet(t)) {
			t.Fatal("prepare cancelled")
		}
		if str(run.reports[0], "state") != "pending" {
			t.Fatalf("expected pending table, got %+v", run.reports[0])
		}
		pendingText := strings.Join(stringsOf(run.reports[0]["pending"]), " ")
		if !strings.Contains(pendingText, "400 字") || strings.Contains(pendingText, "数值列") {
			t.Fatalf("expected final failure reason (reason_too_long), got %q", pendingText)
		}
		if len(act.issues) != 2 ||
			act.issues[0]["validation_code"] != "table_unmapped_numeric_cols" ||
			act.issues[1]["validation_code"] != "table_reason_too_long" ||
			act.issues[1]["retry_of_reason"] != "validation_failed" ||
			act.issues[1]["retry_of_code"] != "table_unmapped_numeric_cols" ||
			act.issues[1]["next"] != "exhausted" {
			t.Fatalf("unexpected exhausted issues: %+v", act.issues)
		}
	})

	t.Run("stale_invalid_cleared_when_second_attempt_fails_json_or_http", func(t *testing.T) {
		for _, mode := range []string{"bad_json", "http_503"} {
			t.Run(mode, func(t *testing.T) {
				var calls atomic.Int32
				gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					var req M
					_ = json.NewDecoder(r.Body).Decode(&req)
					msgs := maps(req["messages"])
					batchID := str(unpack(str(msgs[len(msgs)-1], "content")), "batch_id")
					if calls.Add(1) == 1 {
						w.Header().Set("Content-Type", "text/event-stream")
						bad1 := pack(M{"batch_id": batchID, "kind": "ledger", "headers": []int{1}, "reason": "台账", "other_numeric_columns": []int{}})
						_, _ = io.WriteString(w, sseContent(bad1)+sseLine(M{}, "stop")+sseDone)
						return
					}
					if mode == "bad_json" {
						w.Header().Set("Content-Type", "text/event-stream")
						_, _ = io.WriteString(w, sseContent("not-json-at-all private-raw-reply")+sseLine(M{}, "stop")+sseDone)
						return
					}
					w.WriteHeader(http.StatusServiceUnavailable)
					_, _ = io.WriteString(w, "private-upstream-503-body")
				}))
				defer gateway.Close()

				s := &Server{runtime: newRuntimeLog(t.TempDir()), key: make([]byte, 32)}
				act := &modelActivity{capture: true}
				ctx := context.WithValue(withTrace(context.Background(), traceInfo{request: uid(), operation: uid(), kind: "audit"}), modelActivityKey{}, act)
				model := textModelForRun(s.composeModel("team", Entity{}, M{"url": gateway.URL, "api_key": "k", "context_window": 32768, "text_protocol": textStream, "max_retries": 1}))
				run := tableRun{server: s, op: Operation{ID: uid(), OwnerID: "team", Type: "audit"}, body: M{}, model: model}
				if !run.prepare(ctx, makeEvidenceSet(t)) {
					t.Fatal("prepare cancelled")
				}
				pendingText := strings.Join(stringsOf(run.reports[0]["pending"]), " ")
				if strings.Contains(pendingText, "数值列") || strings.Contains(pendingText, "private-") {
					t.Fatalf("stale 1st-attempt error or private payload leaked into pending: %q", pendingText)
				}
				if mode == "bad_json" && !strings.Contains(pendingText, "JSON") {
					t.Fatalf("expected JSON error in pending, got %q", pendingText)
				}
				if mode == "http_503" && !strings.Contains(pendingText, "HTTP 503") {
					t.Fatalf("expected HTTP 503 error in pending, got %q", pendingText)
				}
				if strings.Contains(pack(readEvents(t, s.runtime))+pack(act.issues), "private-") {
					t.Fatal("private text leaked into logs or model_issues")
				}
			})
		}
	})
}

func tableTraceInputs(tables ...*nativeTable) evidenceSet {
	var set evidenceSet
	for i, table := range tables {
		table.file["id"] = uid()
		table.file["name"] = "private-name"
		set.files = append(set.files, table.file)
		for _, row := range table.rows {
			grid := object(object(row.src.seg["locator_meta"])["table"])
			grid["id"] = "private-table-" + string(rune('A'+i))
			set.passages = append(set.passages, row.src)
		}
	}
	return set
}

func TestTableMappingLocalFailures(t *testing.T) {
	t.Run("skipped_before_request", func(t *testing.T) {
		bad := sampleGrid(t, []string{"列一", "列二"})
		object(object(bad.rows[0].src.seg["locator_meta"])["table"])["issue"] = "private-parse-error"
		large := sampleGrid(t, []string{strings.Repeat("private-cell", 1000), "列二"})
		longRow := sampleGrid(t, []string{"列一", "列二"}, []string{"值", strings.Repeat("private-cell", 1000)})
		noModel := sampleGrid(t, []string{"列一", "列二"})
		s := &Server{runtime: newRuntimeLog(t.TempDir())}
		run := tableRun{server: s, body: M{}, model: M{"context_window": 3000, "max_tokens": 500}, issue: "private-model-error"}
		if !run.prepare(context.Background(), tableTraceInputs(bad, large, longRow, noModel)) {
			t.Fatal("prepare cancelled")
		}
		events := readEvents(t, s.runtime)
		if len(events) != 4 || strings.Contains(pack(events), "private-") {
			t.Fatal("expected four sanitized local failures without a model request")
		}
		for i, code := range []string{"table_source_issue", "table_header_over_budget", "table_row_over_budget", "table_model_unavailable"} {
			row := events[i]
			if row["event"] != "table.skipped" || row["stage"] != "table_mapping" || row["validation_code"] != code ||
				num(row, "table_index", 0) != i+1 || run.reports[i]["state"] != "pending" {
				t.Fatalf("incorrect preflight failure: %+v", row)
			}
		}
		if num(events[2], "row_start", 0) != 2 || num(events[2], "row_end", 0) != 2 || num(events[3], "table_batch", 0) != 1 {
			t.Fatal("missing blocked row or skipped batch number")
		}
	})

	for _, code := range []string{"table_join_kind_mismatch", "table_weight_sum_invalid"} {
		t.Run(code, func(t *testing.T) {
			small := sampleGrid(t, []string{"事项", "说明"}, []string{"甲", "private-note"})
			lines := [][]string{{"事项", "权重", "上限", "实得"}}
			for range 25 {
				lines = append(lines, []string{"private-value", "2%", "10", "8"})
			}
			set := tableTraceInputs(small, sampleGrid(t, lines...))
			gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var req M
				if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
					t.Error(err)
					return
				}
				messages := maps(req["messages"])
				input := unpack(str(messages[len(messages)-1], "content"))
				rows := maps(input["rows"])
				result := M{"batch_id": input["batch_id"], "headers": []int{1}, "reason": "private-reason", "kind": "form"}
				if input["table"] == "private-table-B" {
					if code == "table_join_kind_mismatch" {
						result["other_numeric_columns"] = []int{2, 3, 4}
						if num(rows[0], "row", 0) > 1 {
							result["kind"] = "ledger"
						}
					} else {
						var owned []int
						for _, row := range rows {
							if n := num(row, "row", 0); n > 1 {
								owned = append(owned, n)
							}
						}
						result["kind"], result["calculation"], result["total"] = "score", "weighted", []int{}
						result["groups"] = []M{{"item": 1, "weight": 2, "limit": 3, "actual": 4, "rows": owned}}
					}
				}
				_ = json.NewEncoder(w).Encode(M{"choices": []M{{"message": M{"content": pack(result)}, "finish_reason": "stop"}}})
			}))
			defer gateway.Close()
			s := &Server{runtime: newRuntimeLog(t.TempDir()), key: make([]byte, 32)}
			model := textModelForRun(s.composeModel("team", Entity{}, M{
				"url": gateway.URL, "api_key": "private-key", "text_protocol": textStandard,
				"max_tokens": 480, "context_window": 32000, "max_concurrency": 3, "max_retries": 0,
			}))
			id := uid()
			run := tableRun{server: s, op: Operation{ID: id, OwnerID: "team", Type: "audit"}, model: model, body: M{}}
			ctx := withTrace(context.Background(), traceInfo{operation: id, kind: "audit"})
			if !run.prepare(ctx, set) || run.reports[0]["state"] != "complete" || run.reports[1]["state"] != "pending" || len(run.checks) != 1 {
				t.Fatalf("unexpected report or cache after finalization: %+v", run.reports)
			}
			events := readEvents(t, s.runtime)
			if strings.Contains(pack(events), "private-") {
				t.Fatal("table metadata or content leaked")
			}
			counts := map[[2]int]int{}
			failed := 0
			for _, e := range events {
				if e["operation_id"] != id || e["stage"] != "table_mapping" {
					t.Fatalf("missing task context: %+v", e)
				}
				index, batch := num(e, "table_index", 0), num(e, "table_batch", 0)
				if e["event"] == "table.validation_failed" {
					failed++
					if e["validation_code"] != code || index != 2 || num(e, "table_batches", 0) != 2 || e["call_id"] != nil {
						t.Fatalf("unexpected local validation: %+v", e)
					}
					if code == "table_join_kind_mismatch" && (batch != 2 || num(e, "row_start", 0) != 25 || num(e, "row_end", 0) != 26) {
						t.Fatal("missing conflicting batch")
					}
					if code == "table_weight_sum_invalid" && (batch != 0 || e["row_start"] != nil || e["row_end"] != nil) {
						t.Fatal("a whole-table weight error must not blame a single batch")
					}
					continue
				}
				if e["event"] == "model.attempt" && e["reason"] != "ok" {
					t.Fatalf("each window should succeed: %+v", e)
				}
				key := [2]int{index, batch}
				want := map[[2]int][3]int{{1, 1}: {1, 1, 2}, {2, 1}: {2, 1, 24}, {2, 2}: {2, 25, 26}}
				got := [3]int{num(e, "table_batches", 0), num(e, "row_start", 0), num(e, "row_end", 0)}
				if expected, ok := want[key]; !ok || expected != got {
					t.Fatalf("wrong owned window: %+v", e)
				}
				counts[key]++
			}
			if failed != 1 || len(counts) != 3 {
				t.Fatalf("missing failure or window: %d %+v", failed, counts)
			}
			for _, count := range counts {
				if count != 3 {
					t.Fatal("expected queue, start and attempt for each window")
				}
			}
		})
	}
}

func TestTableMappingBoundedColumnNumbers(t *testing.T) {
	values := make([]string, 40)
	for i := range values {
		values[i] = "1"
	}
	err := sampleGrid(t, values).accountColumns(tableMapping{Auxiliary: []int{2}})
	if err == nil {
		t.Fatal("omitted numeric columns accepted")
	}
	fields := M{}
	addTableValidationFields(fields, err)
	missing, ok := fields["unmapped_columns"].([]int)
	if !ok || len(missing) != 32 || missing[0] != 1 || missing[1] != 3 || missing[31] != 33 || num(fields, "unmapped_count", 0) != 39 {
		t.Fatalf("unbounded or unordered physical columns: %+v", fields)
	}
	if _, code, _ := validationDetail(safeTableRequestError(err)); code != "table_unmapped_numeric_cols" {
		t.Fatal("lost validation issue on the report path")
	}
}

func TestTableMappingWeightDiagnostics(t *testing.T) {
	for value, label := range map[string]string{"待定": "无法解析", "120%": "超出"} {
		table := sampleGrid(t, []string{"指标", "权重", "上限", "实得"}, []string{"甲", value, "10", "8"})
		_, err := table.score(tableMapping{Kind: "score", Headers: []int{1}, Calculation: "weighted",
			Groups: []scoreGroup{{Item: 1, Weight: 2, Limit: 3, Actual: 4, Rows: []int{2}}}})
		if err == nil {
			t.Fatal("invalid weight accepted")
		}
		_, code, message := validationDetail(err)
		if code != "table_weight_value_invalid" || !strings.Contains(message, label) {
			t.Fatalf("wrong numeric weight diagnosis: %s %s", code, message)
		}
	}
}

// A physical 22 x 8 grid with four level columns, no checkbox and 18 scores.
// Neither the numeric denominator nor the total may come from the response.
func TestIndexedScoreColumnRepair(t *testing.T) {
	t.Setenv("AUDIT_DEFAULT_TEXT_PROTOCOL", "")
	for _, scenario := range []string{"recovered", "wrong_total", "still_omitted"} {
		t.Run(scenario, func(t *testing.T) {
			rows := [][]string{
				{"合成打分样例", "", "", "", "", "", "", ""},
				{"记录类别", "甲", "", "", "", "", "", ""},
				{"序号", "指标", "上限", "优", "良", "中", "低", "实得"},
			}
			var detail []int
			total := 0
			for i := 1; i <= 18; i++ {
				n := i%4 + 1
				total += n
				rows = append(rows, []string{strconv.Itoa(i), "合成项目" + strconv.Itoa(i), "4", "4", "3", "2", "1", strconv.Itoa(n)})
				detail = append(detail, i+3)
			}
			written := total
			if scenario == "wrong_total" {
				written++
			}
			rows = append(rows, []string{"", "合计", "", "", "", "", "", strconv.Itoa(written)})
			tab := sampleGrid(t, rows...)
			set := evidenceSet{files: []M{tab.file}}
			for _, r := range tab.rows {
				set.passages = append(set.passages, r.src)
			}
			var calls atomic.Int32
			gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var req M
				if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
					t.Error(err)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				msg := maps(req["messages"])
				in := unpack(str(msg[len(msg)-1], "content"))
				prompt := str(msg[0], "content")
				if pack(in["numeric_columns"]) != "[1,3,4,5,6,7,8]" || len(maps(in["rows"])) != 22 || strings.Contains(prompt, "合成项目") {
					t.Error("altered physical grid or echoed source into system prompt")
				}
				g := M{"item": 2, "limit": 3, "actual": 8, "rows": detail}
				if calls.Add(1) == 1 {
					if !strings.Contains(prompt, "没有单独勾选列") {
						t.Error("missing level instructions")
					}
				} else {
					if !strings.Contains(prompt, "[4,5,6,7]") || !strings.Contains(prompt, "levels") {
						t.Error("retry missing physical columns")
					}
					if scenario != "still_omitted" {
						g["levels"] = []int{4, 5, 6, 7}
					}
				}
				reply := M{"batch_id": in["batch_id"], "kind": "score", "headers": []int{3}, "calculation": "sum", "groups": []M{g}, "other_numeric_columns": []int{1}, "total": []int{22, 8}, "reason": "四档计分"}
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(M{"choices": []M{{"finish_reason": "stop", "message": M{"content": pack(reply)}}}})
			}))
			defer gateway.Close()
			s := &Server{runtime: newRuntimeLog(t.TempDir()), key: make([]byte, 32)}
			model := textModelForRun(s.composeModel("team", Entity{}, M{"url": gateway.URL, "model_id": "m", "api_key": uid(), "context_window": 32768, "text_protocol": textStandard, "max_retries": 1}))
			run := tableRun{server: s, op: Operation{ID: uid(), OwnerID: "team", Type: "audit"}, body: M{"review_version": indexedReviewVersion}, model: model}
			if !run.prepare(context.Background(), set) || calls.Load() != 2 || len(run.reports) != 1 {
				t.Fatalf("unexpected retries: %d", calls.Load())
			}
			report := run.reports[0]
			if scenario == "still_omitted" {
				if str(report, "state") != "pending" || len(run.checks) != 0 || report["computed"] != nil {
					t.Fatal("accepted incomplete column mapping")
				}
				return
			}
			if str(report, "state") != "running" || len(maps(report["items"])) != 18 || str(report, "computed") != strconv.Itoa(total) || len(run.checks) != 1 {
				t.Fatalf("unverified score mapping: %s %v", str(report, "state"), report["pending"])
			}
			if (len(stringsOf(report["differences"])) > 0) != (scenario == "wrong_total") {
				t.Fatal("wrong discrepancy detection")
			}
		})
	}
}

func TestTable10NumericColOmissionAndCounterexamples(t *testing.T) {
	makeRow := func(file M, tid string, rowNum int, cols []string) passage {
		var parts []string
		var cells []M
		off := 0
		for i, txt := range cols {
			if txt == "" {
				continue
			}
			if len(parts) > 0 {
				parts = append(parts, " | ")
				off += 3
			}
			parts = append(parts, txt)
			start := off
			off += len([]rune(txt))
			cells = append(cells, M{"column": i + 1, "start": start, "end": off})
		}
		text := strings.Join(parts, "")
		grid := M{"id": tid, "width": len(cols), "row": rowNum, "cells": cells}
		meta := M{"row": rowNum, "table": grid}
		seg := M{
			"id":            fmt.Sprintf("%s-r%d", tid, rowNum),
			"text":          text,
			"locator_label": fmt.Sprintf("表1第%d行", rowNum),
			"locator_type":  "docx_table_row",
			"locator_meta":  meta,
		}
		return passage{file: file, seg: seg, text: text}
	}

	// 1. Synthetic reproduction of Table 10 shape:
	//    row 1 header + 19 physical data rows across row numbers 1..21 (missing rows 8 & 15),
	//    col 1 = serial (numeric), col 5 = count ("次数", 14 pure numeric cells + 5 non-numeric/blank), non-score ledger.
	buildTable10Shape := func(t *testing.T) (evidenceSet, *nativeTable) {
		t.Helper()
		file := M{"id": "f-t10", "name": "合成服务清单.docx", "parse_version_id": "pv-t10"}
		set := evidenceSet{files: []M{file}}
		set.passages = append(set.passages, makeRow(file, "tbl-10", 1, []string{"序号", "服务类别", "服务内容", "执行状态", "次数"}))
		numCount := 0
		dataRows := 0
		for r := 2; r <= 21; r++ {
			if r == 8 {
				continue // 1 gap row -> 19 physical data rows across 2..21 (20 rows total incl. row 1 header)
			}
			dataRows++
			col5 := "待补充"
			if numCount < 14 {
				numCount++
				col5 = strconv.Itoa((numCount % 4) + 1)
			}
			set.passages = append(set.passages, makeRow(file, "tbl-10", r, []string{
				strconv.Itoa(dataRows), "例行维护", fmt.Sprintf("合成巡检项%d", dataRows), "已完成", col5,
			}))
		}
		tabs := nativeTables(set)
		if len(tabs) != 1 || len(tabs[0].rows) != 20 {
			t.Fatalf("unexpected synthetic table10 rows: tabs=%d rows=%d", len(tabs), len(tabs[0].rows))
		}
		if pack(tabs[0].numberColumns()) != "[1,5]" {
			t.Fatalf("expected numeric_columns=[1,5], got %v", tabs[0].numberColumns())
		}
		return set, tabs[0]
	}

	for _, retryFixes := range []bool{true, false} {
		name := "table10_count_col_retry_recovers"
		if !retryFixes {
			name = "table10_count_col_still_omitted_stays_pending"
		}
		t.Run(name, func(t *testing.T) {
			set, _ := buildTable10Shape(t)
			var calls atomic.Int32
			var seenPrompts []string
			gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var req M
				if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
					t.Error(err)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				msg := maps(req["messages"])
				prompt := str(msg[0], "content")
				seenPrompts = append(seenPrompts, prompt)
				in := unpack(str(msg[len(msg)-1], "content"))
				c := calls.Add(1)
				// Ensure zero untrusted cell text ever leaks into system prompt.
				if strings.Contains(prompt, "合成巡检项") || strings.Contains(prompt, "待补充") {
					t.Error("untrusted cell text leaked into system prompt")
				}
				aux := []int{1} // omits col 5!
				if c == 2 && retryFixes {
					aux = []int{1, 5}
				}
				reply := M{
					"batch_id":              in["batch_id"],
					"kind":                  "ledger",
					"headers":               []int{1},
					"other_numeric_columns": aux,
					"reason":                "合成服务次数清单",
				}
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(M{"choices": []M{{"finish_reason": "stop", "message": M{"content": pack(reply)}}}})
			}))
			defer gateway.Close()

			s := &Server{runtime: newRuntimeLog(t.TempDir()), key: make([]byte, 32)}
			model := textModelForRun(s.composeModel("team", Entity{}, M{"url": gateway.URL, "model_id": "m", "api_key": uid(), "context_window": 32768, "text_protocol": textStandard, "max_retries": 1}))
			run := tableRun{server: s, op: Operation{ID: uid(), OwnerID: "team", Type: "audit"}, body: M{"review_version": compactReviewVersion}, model: model}
			if !run.prepare(context.Background(), set) || calls.Load() != 2 {
				t.Fatalf("expected 2 calls (initial + 1 retry), got %d", calls.Load())
			}
			// Initial prompt must include explicit other_numeric_columns schema & frozen numeric_columns=[1,5].
			if !strings.Contains(seenPrompts[0], `"other_numeric_columns"`) || !strings.Contains(seenPrompts[0], "numeric_columns=[1,5]") {
				t.Fatalf("initial prompt missing explicit other_numeric_columns or numeric_columns=[1,5]: %s", seenPrompts[0])
			}
			// Retry prompt must name unmapped [5], full [1,5], and all 3 legitimate choices (score / uncertain / full copy).
			if !strings.Contains(seenPrompts[1], "[5]") || !strings.Contains(seenPrompts[1], "[1,5]") ||
				!strings.Contains(seenPrompts[1], `kind="score"`) || !strings.Contains(seenPrompts[1], `kind="uncertain"`) {
				t.Fatalf("retry prompt missing targeted structural guidance: %s", seenPrompts[1])
			}
			rep := run.reports[0]
			if retryFixes {
				if str(rep, "state") != "complete" || pack(rep["other_numeric_columns"]) != "[1,5]" {
					t.Fatalf("expected recovered ledger with [1,5], got state=%s aux=%v", str(rep, "state"), rep["other_numeric_columns"])
				}
			} else {
				if str(rep, "state") != "pending" || len(run.checks) != 0 {
					t.Fatalf("omitted col 5 must NOT be silently auto-filled: state=%s checks=%d", str(rep, "state"), len(run.checks))
				}
			}
		})
	}

	// 2. Counterexample 1: Real score column (non-standard header) misclassified as ledger omitting col 5 -> MUST reject!
	t.Run("counterexample_score_col_misclassified_as_ledger", func(t *testing.T) {
		file := M{"id": "f-ce-score", "name": "合成评定.docx", "parse_version_id": "pv-ce1"}
		set := evidenceSet{files: []M{file}}
		set.passages = append(set.passages,
			makeRow(file, "tbl-ce1", 1, []string{"序号", "考评项", "说明", "标准上限", "评定分值"}),
			makeRow(file, "tbl-ce1", 2, []string{"1", "响应时效", "按期完成", "20", "18"}),
			makeRow(file, "tbl-ce1", 3, []string{"2", "文档规范", "齐全无误", "30", "28"}),
		)
		tab := nativeTables(set)[0]
		_, err := tab.mapping(M{"kind": "ledger", "headers": []int{1}, "other_numeric_columns": []int{1}, "reason": "误判非计分"})
		_, code, _ := validationDetail(err)
		if code != "table_unmapped_numeric_cols" {
			t.Fatalf("score cols [4,5] omitted under ledger must be rejected, got code=%q err=%v", code, err)
		}
		hint := tableColumnRetryHint(err, "ledger", tab.numberColumns())
		if !strings.Contains(hint.Error(), "[4,5]") || !strings.Contains(hint.Error(), `kind="score"`) {
			t.Fatalf("hint must prompt re-checking score cols [4,5]: %v", hint)
		}
	})

	// 3. Counterexample 2: Side-by-side parallel score groups ("并排列") with second group omitted -> MUST reject!
	t.Run("counterexample_parallel_score_group_omitted", func(t *testing.T) {
		file := M{"id": "f-ce-par", "name": "合成并排评分.docx", "parse_version_id": "pv-ce2"}
		set := evidenceSet{files: []M{file}}
		set.passages = append(set.passages,
			makeRow(file, "tbl-ce2", 1, []string{"序号", "左指标", "左满分", "左实得", "右指标", "右满分", "右实得"}),
			makeRow(file, "tbl-ce2", 2, []string{"1", "项A", "10", "9", "项B", "10", "8"}),
			makeRow(file, "tbl-ce2", 3, []string{"2", "项C", "10", "10", "项D", "10", "7"}),
		)
		tab := nativeTables(set)[0]
		_, err := tab.mapping(M{
			"kind": "score", "headers": []int{1}, "calculation": "sum", "total": []int{},
			"groups":                []M{{"item": 2, "limit": 3, "actual": 4, "rows": []int{2, 3}}},
			"other_numeric_columns": []int{1},
			"reason":                "仅映射左侧组",
		})
		_, code, _ := validationDetail(err)
		if code != "table_unmapped_numeric_cols" {
			t.Fatalf("omitted parallel group cols [6,7] must be rejected, got code=%q err=%v", code, err)
		}
		var detail *tableValidationError
		if !errors.As(err, &detail) || pack(detail.unmapped) != "[6,7]" {
			t.Fatalf("expected unmapped=[6,7], got %+v", detail)
		}
	})

	// 4. Counterexample 3: Ambiguous numeric column ("不明列") -> MUST reject omission; uncertain stays uncached/pending!
	t.Run("counterexample_ambiguous_numeric_col", func(t *testing.T) {
		file := M{"id": "f-ce-amb", "name": "合成不明列.docx", "parse_version_id": "pv-ce3"}
		set := evidenceSet{files: []M{file}}
		set.passages = append(set.passages,
			makeRow(file, "tbl-ce3", 1, []string{"序号", "模块", "说明", "状态", "数值"}),
			makeRow(file, "tbl-ce3", 2, []string{"1", "核心网", "核查记录", "正常", "95"}),
			makeRow(file, "tbl-ce3", 3, []string{"2", "安全域", "核查记录", "正常", "88"}),
		)
		tab := nativeTables(set)[0]
		_, err := tab.mapping(M{"kind": "form", "headers": []int{1}, "other_numeric_columns": []int{1}, "reason": "表单"})
		_, code, _ := validationDetail(err)
		if code != "table_unmapped_numeric_cols" {
			t.Fatalf("ambiguous col 5 omitted under form must be rejected, got code=%q", code)
		}
		// Explicit uncertain passes mapping schema so downstream marks the table pending for manual review.
		m, err := tab.mapping(M{"kind": "uncertain", "headers": []int{1}, "reason": "第5列数值用途不明"})
		if err != nil || m.Kind != "uncertain" {
			t.Fatalf("explicit uncertain should be accepted as pending marker, got kind=%q err=%v", m.Kind, err)
		}
	})

	// 5. Exact 19-row Table 10 shape (rows 1..18 + 21, numeric_columns=[5] only, 14 pure numbers).
	for _, retryFixes := range []bool{true, false} {
		name := "table10_exact_19row_col5_only_retry_recovers"
		if !retryFixes {
			name = "table10_exact_19row_col5_only_still_omitted_stays_pending"
		}
		t.Run(name, func(t *testing.T) {
			file := M{"id": "f-t10-exact", "name": "合成服务清单精确形态.docx", "parse_version_id": "pv-t10e"}
			set := evidenceSet{files: []M{file}}
			set.passages = append(set.passages, makeRow(file, "tbl-10e", 1, []string{"编号", "服务类别", "服务内容", "执行状态", "次数"}))
			numCount := 0
			dataRows := 0
			for r := 2; r <= 21; r++ {
				if r == 19 || r == 20 {
					continue // 18 data rows + header = 19 physical rows across 1..21
				}
				dataRows++
				col5 := "待补充"
				if r <= 18 && r != 7 && r != 13 && r != 15 {
					numCount++
					col5 = strconv.Itoa((numCount % 4) + 1)
				}
				set.passages = append(set.passages, makeRow(file, "tbl-10e", r, []string{
					fmt.Sprintf("项目-%d号", dataRows), "例行维护", fmt.Sprintf("合成巡检项%d", dataRows), "已完成", col5,
				}))
			}
			tabs := nativeTables(set)
			if len(tabs) != 1 || len(tabs[0].rows) != 19 || pack(tabs[0].numberColumns()) != "[5]" || numCount != 14 {
				t.Fatalf("unexpected exact table10 shape: tabs=%d rows=%d nums=%v numCount=%d", len(tabs), len(tabs[0].rows), tabs[0].numberColumns(), numCount)
			}
			var calls atomic.Int32
			var seenPrompts []string
			gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var req M
				if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
					t.Error(err)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				msg := maps(req["messages"])
				prompt := str(msg[0], "content")
				seenPrompts = append(seenPrompts, prompt)
				in := unpack(str(msg[len(msg)-1], "content"))
				c := calls.Add(1)
				aux := []int{}
				if c == 2 && retryFixes {
					aux = []int{5}
				}
				reply := M{"batch_id": in["batch_id"], "kind": "checklist", "headers": []int{1}, "other_numeric_columns": aux, "reason": "合成次数清单"}
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(M{"choices": []M{{"finish_reason": "stop", "message": M{"content": pack(reply)}}}})
			}))
			defer gateway.Close()
			s := &Server{runtime: newRuntimeLog(t.TempDir()), key: make([]byte, 32)}
			model := textModelForRun(s.composeModel("team", Entity{}, M{"url": gateway.URL, "model_id": "m", "api_key": uid(), "context_window": 32768, "text_protocol": textStandard, "max_retries": 1}))
			run := tableRun{server: s, op: Operation{ID: uid(), OwnerID: "team", Type: "audit"}, body: M{"review_version": compactReviewVersion}, model: model}
			if !run.prepare(context.Background(), set) || calls.Load() != 2 {
				t.Fatalf("expected 2 calls, got %d", calls.Load())
			}
			if !strings.Contains(seenPrompts[0], "numeric_columns=[5]") || !strings.Contains(seenPrompts[1], "[5]") {
				t.Fatalf("prompts missing exact [5] reference")
			}
			rep := run.reports[0]
			if retryFixes {
				if str(rep, "state") != "complete" || pack(rep["other_numeric_columns"]) != "[5]" {
					t.Fatalf("expected complete with [5], got state=%s aux=%v", str(rep, "state"), rep["other_numeric_columns"])
				}
			} else if str(rep, "state") != "pending" || len(run.checks) != 0 {
				t.Fatalf("expected pending when col 5 still omitted, got state=%s checks=%d", str(rep, "state"), len(run.checks))
			}
		})
	}

	// 6. Edge Case 1: Score table where ALL numeric cols are misdeclared as other_numeric_columns under non-score -> MUST reject!
	t.Run("score_cols_all_declared_as_aux_must_reject", func(t *testing.T) {
		scoreCases := []struct {
			name string
			rows [][]string
			aux  []int
		}{
			{
				name: "nonstandard_score_triple_f_ce_score",
				rows: [][]string{
					{"序号", "考评项", "说明", "标准上限", "评定分值"},
					{"1", "响应时效", "按期完成", "20", "18"},
					{"2", "文档规范", "齐全无误", "30", "28"},
				},
				aux: []int{1, 4, 5},
			},
			{
				name: "item_actual_with_score_total_row",
				rows: [][]string{
					{"序号", "考评指标", "核查情况", "考核得分（分）"},
					{"1", "现场巡检", "按期执行", "45"},
					{"2", "应急演练", "完成演练", "47"},
					{"", "总分", "", "92"},
				},
				aux: []int{1, 4},
			},
			{
				name: "item_deduction_actual",
				rows: [][]string{
					{"序号", "评分项", "扣分", "得分"},
					{"1", "系统巡检", "2", "18"},
					{"2", "备份核验", "0", "20"},
				},
				aux: []int{1, 3, 4},
			},
		}
		for _, tc := range scoreCases {
			t.Run(tc.name, func(t *testing.T) {
				file := M{"id": "f-" + tc.name, "name": "合成表.docx", "parse_version_id": "pv-" + tc.name}
				set := evidenceSet{files: []M{file}}
				for ri, cols := range tc.rows {
					set.passages = append(set.passages, makeRow(file, "tbl-"+tc.name, ri+1, cols))
				}
				tab := nativeTables(set)[0]
				_, err := tab.mapping(M{"kind": "ledger", "headers": []int{1}, "other_numeric_columns": tc.aux, "reason": "误归非计分"})
				_, code, _ := validationDetail(err)
				if code != "table_score_header_conflict" {
					t.Fatalf("%s: expected table_score_header_conflict when misclassified as ledger, got code=%q err=%v", tc.name, code, err)
				}
				// Explicit uncertain must still be allowed so unresolved tables stay pending instead of guessing scores.
				m, err := tab.mapping(M{"kind": "uncertain", "headers": []int{1}, "reason": "无法确认计分口径"})
				if err != nil || m.Kind != "uncertain" {
					t.Fatalf("%s: uncertain fallback should remain allowed, got kind=%q err=%v", tc.name, m.Kind, err)
				}
			})
		}
	})

	// 7. Non-score counterexamples MUST NOT be falsely blocked by hasRecordedScores!
	t.Run("non_score_counterexamples_never_false_blocked", func(t *testing.T) {
		nonScoreCases := []struct {
			name     string
			contract bool
			kind     string
			rows     [][]string
		}{
			{
				name: "service_count_ledger",
				kind: "ledger",
				rows: [][]string{
					{"序号", "服务类别", "服务内容", "执行状态", "次数"},
					{"1", "例行维护", "主机巡检", "已完成", "12"},
					{"2", "例行维护", "安全扫描", "已完成", "6"},
				},
			},
			{
				name: "sla_threshold_and_actual_value",
				kind: "ledger",
				rows: [][]string{
					{"序号", "指标", "阈值上限", "实际值", "数量"},
					{"1", "CPU利用率", "80", "42", "3"},
					{"2", "内存利用率", "85", "51", "3"},
				},
			},
			{
				name: "headers_containing_fen_character_non_score",
				kind: "form",
				rows: [][]string{
					{"序号", "分类", "分析项", "分辨率", "分钟", "分项次数", "分配数量"},
					{"1", "网络", "链路监测", "1080", "30", "4", "2"},
					{"2", "存储", "容量分析", "720", "15", "2", "1"},
				},
			},
			{
				name:     "contract_scoring_rubric_not_delivery_score",
				contract: true,
				kind:     "form",
				rows: [][]string{
					{"序号", "考评项", "说明", "标准上限", "评定分值"},
					{"1", "响应时效", "合同评分标准样例", "20", "18"},
					{"2", "文档规范", "合同评分标准样例", "30", "28"},
				},
			},
			{
				name: "plain_service_quantity_summary_with_total",
				kind: "ledger",
				rows: [][]string{
					{"序号", "事项", "计划次数", "完成次数"},
					{"1", "月度巡检", "12", "12"},
					{"", "合计", "12", "12"},
				},
			},
		}
		for _, tc := range nonScoreCases {
			t.Run(tc.name, func(t *testing.T) {
				file := M{"id": "f-" + tc.name, "name": "合成非计分.docx", "parse_version_id": "pv-" + tc.name}
				set := evidenceSet{}
				if tc.contract {
					set.contracts = []M{file}
				} else {
					set.files = []M{file}
				}
				for ri, cols := range tc.rows {
					p := makeRow(file, "tbl-"+tc.name, ri+1, cols)
					p.contract = tc.contract
					set.passages = append(set.passages, p)
				}
				tab := nativeTables(set)[0]
				m, err := tab.mapping(M{
					"kind":                  tc.kind,
					"headers":               []int{1},
					"other_numeric_columns": tab.numberColumns(),
					"reason":                "合成非计分表",
				})
				if err != nil {
					t.Fatalf("%s: non-score table was falsely blocked: %v", tc.name, err)
				}
				rep := M{}
				if err := tab.applyMapping(rep, m); err != nil || str(rep, "state") != "complete" {
					t.Fatalf("%s: expected complete non-score mapping, got state=%s err=%v", tc.name, str(rep, "state"), err)
				}
			})
		}
	})

	// 8. Edge Case 2: Wide tables (>16 numeric columns) must NEVER call a truncated 16-col slice "全部"!
	t.Run("wide_table_20_and_80_cols_never_truncate_as_all", func(t *testing.T) {
		cols20 := make([]int, 20)
		for i := range cols20 {
			cols20[i] = i + 1
		}
		model := M{"context_window": 65536, "max_tokens": 32768}
		prompt20 := tableReplyPrompt("table_mapping", tableJob{prompt: tablePrompt, input: M{"numeric_columns": cols20}}, model)
		if !strings.Contains(prompt20, pack(cols20)) || strings.Contains(prompt20, "全部 "+pack(cols20[:16])) {
			t.Fatalf("20-col prompt must include full numeric_columns and never truncate as all: %s", prompt20)
		}
		err20 := &tableValidationError{
			validationIssue: invalidResult("validation_failed", "table_unmapped_numeric_cols", "未映射", ""),
			unmapped:        []int{17, 18, 19, 20},
		}
		hint20 := tableColumnRetryHint(err20, "ledger", cols20).Error()
		if !strings.Contains(hint20, pack(cols20)) || !strings.Contains(hint20, "[17,18,19,20]") || strings.Contains(hint20, "全部 "+pack(cols20[:16])) {
			t.Fatalf("20-col retry hint must include full 20 cols and [17,18,19,20]: %s", hint20)
		}

		// Extreme 80-col wide table: must refer to input JSON's complete numeric_columns rather than truncating as "全部".
		cols80 := make([]int, 80)
		for i := range cols80 {
			cols80[i] = i + 1
		}
		prompt80 := tableReplyPrompt("table_mapping", tableJob{prompt: tablePrompt, input: M{"numeric_columns": cols80}}, model)
		if strings.Contains(prompt80, "全部 "+pack(cols80[:16])) || !strings.Contains(prompt80, "全部 80 个 numeric_columns") {
			t.Fatalf("80-col prompt must refer back to complete 80-col input JSON: %s", prompt80)
		}
		err80 := &tableValidationError{
			validationIssue: invalidResult("validation_failed", "table_unmapped_numeric_cols", "未映射", ""),
			unmapped:        cols80[40:],
		}
		hint80 := tableColumnRetryHint(err80, "ledger", cols80).Error()
		if strings.Contains(hint80, "全部 "+pack(cols80[:16])) || !strings.Contains(hint80, "输入 JSON 中的全部 80 个 numeric_columns") || !strings.Contains(hint80, "共 40 列") {
			t.Fatalf("80-col retry hint must refer back to input JSON without labeling truncated list as all: %s", hint80)
		}
	})

	// 9. Codex QA boundaries: zero/negative limits, headers=[], 权重（分值） vs plain percentage 权重, and headerless non-score data.
	t.Run("score_anomalous_limits_noheaders_weight_and_controls", func(t *testing.T) {
		cases := []struct {
			tag     string
			rows    [][]string
			headers []int
			expect  bool // true = MUST reject as table_score_header_conflict
		}{
			{
				tag:     "zero_limit_anomalous_score",
				rows:    [][]string{{"序号", "指标", "说明", "满分", "实得分"}, {"1", "到场时效", "按期执行", "0", "2"}, {"2", "服务质量", "齐备", "0", "2"}},
				headers: []int{1},
				expect:  true,
			},
			{
				tag:     "neg_limit_anomalous_score",
				rows:    [][]string{{"序号", "评分指标", "说明", "满分", "实得分"}, {"1", "到场时效", "按期执行", "-5", "3"}, {"2", "服务质量", "齐备", "-5", "3"}},
				headers: []int{1},
				expect:  true,
			},
			{
				tag:     "regular_zero_actual_score",
				rows:    [][]string{{"序号", "指标", "说明", "满分", "实得分"}, {"1", "到场时效", "按期执行", "10", "0"}, {"2", "服务质量", "齐备", "10", "0"}},
				headers: []int{1},
				expect:  true,
			},
			{
				tag:     "noheaders_explicit_score_grid",
				rows:    [][]string{{"序号", "考评项", "说明", "标准上限", "评定分值"}, {"1", "到场时效", "按期执行", "10", "8"}, {"2", "服务质量", "齐备", "10", "8"}},
				headers: []int{},
				expect:  true,
			},
			{
				tag:     "weight_score_cap_header",
				rows:    [][]string{{"序号", "考评项", "说明", "权重（分值）", "实得分"}, {"1", "到场时效", "按期执行", "20", "19"}, {"2", "服务质量", "齐备", "20", "19"}},
				headers: []int{1},
				expect:  true,
			},
			{
				tag:     "non_score_count_col_with_standard_cap",
				rows:    [][]string{{"序号", "指标", "说明", "标准上限", "次数"}, {"1", "到场时效", "按期执行", "20", "12"}, {"2", "服务质量", "齐备", "20", "12"}},
				headers: []int{1},
				expect:  false,
			},
			{
				tag:     "plain_percentage_weight_non_score",
				rows:    [][]string{{"序号", "指标", "说明", "权重", "完成率"}, {"1", "响应时效", "占比统计", "40%", "98%"}, {"2", "巡检覆盖", "占比统计", "60%", "100%"}},
				headers: []int{1},
				expect:  false,
			},
			{
				tag:     "headerless_plain_data_table",
				rows:    [][]string{{"1", "主机巡检", "正常", "10", "8"}, {"2", "网络巡检", "正常", "12", "12"}},
				headers: []int{},
				expect:  false,
			},
		}
		for _, tc := range cases {
			t.Run(tc.tag, func(t *testing.T) {
				file := M{"id": "qa-" + tc.tag, "parse_version_id": "pv-" + tc.tag, "name": "合成.docx"}
				set := evidenceSet{files: []M{file}}
				for ri, cols := range tc.rows {
					set.passages = append(set.passages, makeRow(file, "tbl-"+tc.tag, ri+1, cols))
				}
				tab := nativeTables(set)[0]
				rep := M{}
				m, err := tab.mapping(M{"kind": "ledger", "headers": tc.headers, "other_numeric_columns": tab.numberColumns(), "reason": "合成记录核验"})
				if err == nil {
					err = tab.applyMapping(rep, m)
				}
				if tc.expect {
					_, code, _ := validationDetail(err)
					if code != "table_score_header_conflict" {
						t.Fatalf("%s: expected table_score_header_conflict, got code=%q err=%v state=%s", tc.tag, code, err, str(rep, "state"))
					}
				} else if err != nil || str(rep, "state") != "complete" {
					t.Fatalf("%s: non-score control falsely blocked: err=%v state=%s", tc.tag, err, str(rep, "state"))
				}
			})
		}
	})
}
