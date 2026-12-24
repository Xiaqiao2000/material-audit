package main

import (
	"fmt"
	"strconv"
	"testing"
)

func scoreFixtureCell(t testing.TB, table *nativeTable, row, col int) M {
	t.Helper()
	grid := object(object(table.index[row].src.seg["locator_meta"])["table"])
	for _, c := range maps(grid["cells"]) {
		if num(c, "column", 0) == col {
			return c
		}
	}
	t.Fatalf("missing synthetic cell R%dC%d", row, col)
	return nil
}

func scorePhysicalScale(t testing.TB, variant string) *nativeTable {
	rows := [][]string{
		{"合成项目", "", "", "", "甲组", "", "", ""},
		{"考核周期", "", "", "", "本期", "", "", ""},
		{"指标大类", "指标细项", "权重（分值）", "优秀", "良好", "合格", "不合格", "评分结果"},
	}
	for i := 1; i <= 18; i++ {
		group := map[int]string{1: "甲", 8: "乙", 15: "丙"}[i]
		rows = append(rows, []string{group, fmt.Sprintf("事项%d", i), "5", "5", "4", "3", "0", "4"})
	}
	rows = append(rows, []string{"总分", "", "", "", "", "", "", "72"})
	switch variant {
	case "weight":
		rows[2][2] = "权重"
	case "extra-weight":
		rows[1][4] = "本期按权重加权"
	case "cap":
		rows[4][2] = "6"
	case "outlier":
		rows[3][7] = "6"
	case "order":
		rows[9][5] = "4.5"
	case "negative":
		rows[12][6] = "-1"
	}
	tab := sampleGrid(t, rows...)
	for _, r := range []int{1, 2} {
		for _, c := range []int{1, 5} {
			scoreFixtureCell(t, tab, r, c)["colspan"] = 4
		}
	}
	for r, h := range map[int]int{4: 7, 11: 7, 18: 4} {
		scoreFixtureCell(t, tab, r, 1)["rowspan"] = h
	}
	scoreFixtureCell(t, tab, 22, 1)["colspan"] = 7
	return tab
}

func scorePhysicalLanes(t testing.TB, variant string) *nativeTable {
	rows := make([][]string, 14)
	for i := range rows {
		rows[i] = make([]string, 20)
	}
	rows[0][0] = "本期集中采购考核表"
	for j, title := range []string{"单位", "项目名称", "服务方", "服务区域", "开始时间", "结束时间"} {
		rows[1][j] = title
		rows[3][j] = fmt.Sprintf("说明%d", j+1)
	}
	rows[1][18], rows[1][19] = "总分", "说明"
	rows[3][18], rows[3][19] = "65", "请复核各类得分合计后签字。"
	counts := []int{6, 4, 3}
	for j, count := range counts {
		base := 6 + 4*j
		rows[1][base] = fmt.Sprintf("区%d", j+1)
		copy(rows[2][base:], []string{"分类", "细项", "得分", "得分合计"})
		rows[3][base] = fmt.Sprintf("类%d", j+1)
		rows[3][base+3] = strconv.Itoa(5 * count)
		for i := 0; i < count; i++ {
			rows[3+i][base+1], rows[3+i][base+2] = fmt.Sprintf("事项%d（6分）", i+1), "5"
		}
	}
	for i := 9; i < len(rows); i++ {
		rows[i][0] = fmt.Sprintf("备注%d：完整填写各项后确认。", i-8)
	}
	switch variant {
	case "sparse":
		rows[2][19] = "——"
	case "unmapped":
		rows[9][12] = "4"
	case "footer":
		rows[13][0] = "总分按三组平均分计算"
	case "exception":
		rows[3][19] = "得分合计按加权折算"
	case "extra-actual":
		rows[7][12] = "1"
	case "unknown-lane":
		rows[2][17] = "补充分值"
	case "over":
		rows[5][8] = "7"
	}
	tab := sampleGrid(t, rows...)
	for _, r := range tab.rows {
		r.src.seg["locator_type"] = "xlsx_cell"
	}
	cell := func(row, col int) M { return scoreFixtureCell(t, tab, row, col) }
	cell(1, 1)["colspan"] = 20
	for _, col := range []int{1, 2, 3, 4, 5, 6, 19, 20} {
		if variant != "sparse" || col != 20 {
			cell(2, col)["rowspan"] = 2
		}
		cell(4, col)["rowspan"] = 6
	}
	if variant == "sparse" {
		for i, row := range []int{12, 13, 16, 17, 18} {
			meta := object(tab.index[10+i].src.seg["locator_meta"])
			meta["row"], object(meta["table"])["row"] = row, row
		}
	}
	var formula [][4]int
	for j, h := range counts {
		col := 7 + 4*j
		cell(2, col)["colspan"] = 4
		cell(4, col)["rowspan"] = h
		cell(4, col+3)["rowspan"] = h
		cell(4, col+3)["sum"] = [][4]int{{4, col + 2, 3 + h, col + 2}}
		formula = append(formula, [4]int{4, col + 3, 4, col + 3})
	}
	if variant == "hole" {
		formula = formula[:2]
	}
	cell(4, 19)["sum"] = formula
	return tab
}

func TestTenScorePhysicalLayouts(t *testing.T) {
	t.Run("sparse", func(t *testing.T) {
		tab := nativeTables(tableTraceInputs(scorePhysicalLanes(t, "sparse")))[0]
		report := M{}
		if !tab.tryLocalScore(report) || len(maps(report["items"])) != 13 || len(tab.rows) != 14 || tab.rows[13].n != 18 || str(report, "computed") != "65" {
			t.Error("sparse notes or empty second-level description header blocked arithmetic")
		}
	})
	for _, tc := range []struct {
		kind     string
		newTable func(testing.TB, string) *nativeTable
		variants []string
		want     int
		total    string
	}{
		{"scale", scorePhysicalScale, []string{"weight", "extra-weight", "cap", "order", "negative"}, 18, "72"},
		{"lanes", scorePhysicalLanes, []string{"unmapped", "footer", "exception", "extra-actual", "unknown-lane"}, 13, "65"},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			set := tableTraceInputs(tc.newTable(t, "complete"))
			run := tableRun{server: &Server{}, body: tenScoreBody(), issue: "模拟模型不可用", model: M{"context_window": 65536, "max_tokens": 4096}}
			if !run.prepare(t.Context(), set) || !run.finish(t.Context(), set) || len(run.reports) != 1 || tableGap(run.body) {
				t.Fatal("layout not verified locally")
			}
			r := run.reports[0]
			items := maps(r["items"])
			if len(items) != tc.want || str(r, "computed") != tc.total || len(stringsOf(r["differences"])) > 0 || len(run.checks) != 0 {
				t.Fatal("unexpected totals or calls")
			}
			if tc.kind == "scale" {
				if str(items[0], "level") != "良好" || str(items[6], "group_cell") != "R4C1" || str(items[7], "group_cell") != "R11C1" || str(items[17], "group_cell") != "R18C1" || str(items[17], "limit") != "5" {
					t.Fatal("incomplete levels or merged groups")
				}
			} else if pack(r["headers"]) != "[2,3]" || len(maps(r["columns"])) != 3 || len(maps(r["totals"])) != 4 || !flag(maps(r["totals"])[3], "formula_matches") || str(items[12], "cell") != "R6C17" {
				t.Fatal("incomplete lanes or formulas")
			}
		})
		for _, variant := range tc.variants {
			t.Run(tc.kind+"/"+variant, func(t *testing.T) {
				tab := nativeTables(tableTraceInputs(tc.newTable(t, variant)))[0]
				if tab.issue != "" || tab.tryLocalScore(M{}) {
					t.Fatal("unambiguous-looking layout hid exception or extra column")
				}
			})
		}
	}
	for _, raw := range []*nativeTable{scorePhysicalScale(t, "outlier"), scorePhysicalLanes(t, "over"), scorePhysicalLanes(t, "hole")} {
		tab := nativeTables(tableTraceInputs(raw))[0]
		report := M{}
		if !tab.tryLocalScore(report) || len(stringsOf(report["differences"])) == 0 {
			t.Error("unreported actual value or formula mismatch")
		}
	}
}
