package main

import (
	"fmt"
	"strings"
	"testing"
)

func inspectionSheet(t *testing.T, checklist bool, footer string) *nativeTable {
	t.Helper()
	rows := [][]string{{"客户名称（单位）", "合成客户"}}
	if checklist {
		rows = append(rows, []string{"项目名称", "样例服务"}, []string{"巡检概述", "本文仅为样本"}, []string{"巡检人员（签字）", "现场人员"},
			[]string{"状态一", "是否正常 ☑是 □否"}, []string{"状态二", "是否正常 □是 ☑否"}, []string{"巡检结论", "第二项有异常"})
	} else {
		rows = append(rows, []string{"服务类型", "巡检"}, []string{"服务内容描述", "核对运行状态"}, []string{"服务时间记录", "2026年1月15日 10时35分"}, []string{"巡检服务评价", "☑符合 □其他"})
	}
	if footer != "" {
		rows = append(rows, []string{"备注", footer})
	}
	grid := sampleGrid(t, rows...)
	for _, r := range grid.rows {
		r.src.seg["locator_type"] = "docx_paragraph"
		var boxes []M
		for i, c := range []rune(r.src.text) {
			if c == '☑' || c == '□' {
				state := "unchecked"
				if c == '☑' {
					state = "checked"
				}
				boxes = append(boxes, M{"offset": i, "state": state})
			}
		}
		object(r.src.seg["locator_meta"])["checkboxes"] = boxes
	}
	return grid
}

func TestTenLocalFormsAreLayoutOnly(t *testing.T) {
	p := syntheticDomain(t, "R-B03")
	var sheets []*nativeTable
	for i := 0; i < 12; i++ {
		for _, checklist := range []bool{true, false} {
			grid := inspectionSheet(t, checklist, fmt.Sprintf("第%d次", i+1))
			grid.file["id"] = fmt.Sprint(len(sheets))
			sheets = append(sheets, grid)
		}
	}
	set := tableTraceInputs(sheets...)
	body := M{"review_version": sharedReviewVersion, "points": []M{p}}
	run := tableRun{server: &Server{}, body: body, issue: "模拟网关不可用", model: M{"context_window": 65536, "max_tokens": 4096}}
	if !run.prepare(t.Context(), set) || !run.finish(t.Context(), set) || len(run.checks) != 0 || len(run.reports) != 24 || tableGap(body) {
		t.Fatal("unnecessary model mapping or missing report")
	}
	for i, r := range run.reports {
		if r["kind"] != []string{"checklist", "form"}[i%2] || r["state"] != "complete" || r["verdict"] != nil || r["items"] != nil {
			t.Fatal("classification became a result")
		}
	}
	var checked, flags, issues int
	for _, src := range set.passages {
		if tableContext(src)["kind"] == nil {
			t.Fatal("non-score row dropped")
		}
		checked += len(selectionSequence(src))
		if selectionSequence(src) == "01" {
			flags++
		}
		if strings.Contains(src.text, "第二项有异常") {
			issues++
		}
	}
	if checked != 72 || flags != 12 || issues != 12 {
		t.Fatal("lost selections or abnormal originals")
	}
}

func TestTenLocalFormCannotHideScoringOrUnknowns(t *testing.T) {
	for _, footer := range []string{"评分", "实际得分", "考核分值", "权重 10%", "得 ０．５ 分", "3分", "扣一分", "满分", "8", "Score: A", "points", "总分", "实际得分=1"} {
		t.Run(footer, func(t *testing.T) {
			for _, checklist := range []bool{true, false} {
				if inspectionSheet(t, checklist, footer).tryInspectionForm(M{}) {
					t.Fatal("scoring needs mapping")
				}
			}
		})
	}
	for _, which := range []string{"contract", "formula", "pending", "symbol", "flagWithoutBoxes", "ambiguous", "titleOnly", "missingActivity"} {
		t.Run(which, func(t *testing.T) {
			g := inspectionSheet(t, true, "备注")
			switch which {
			case "contract":
				g.contract = true
			case "formula":
				g.rows[5].cells[1].sums = [][4]int{{1, 2, 2, 2}}
			case "pending":
				g.rows[1].cells[1].pending = true
			case "symbol":
				g.rows[1].src.seg["_table_context"] = M{"symbol_pending": true}
			case "flagWithoutBoxes":
				object(g.rows[1].src.seg["locator_meta"])["checkbox_pending"] = true
			case "ambiguous":
				maps(object(g.rows[4].src.seg["locator_meta"])["checkboxes"])[0]["state"] = "unknown"
			case "titleOnly":
				g = sampleGrid(t, []string{"巡检报告", "巡检概述"}, []string{"项目名称", "巡检结论"})
			case "missingActivity":
				g.rows[3].cells[0].text = "其他活动"
			}
			if g.tryInspectionForm(M{}) {
				t.Fatal("ambiguous structure was accepted")
			}
		})
	}
}

func TestTenFormScoreSignalsStayInTheirCells(t *testing.T) {
	normal := inspectionSheet(t, false, "工程师到场时间 2026年1月15日 9时05分\n离场时间 2026年1月15日11时30分")
	if !normal.tryInspectionForm(M{}) {
		t.Fatal("multiple explicit timestamps in one field need no score mapping")
	}
	for _, tail := range [][]string{
		{"服务时间", "上午", "指标1：5分", "指标2：4分"},
		{"响应质量", "4分", "类别", "常规"},
		{"服务时间", "9时05分", "实获4点（上限5点）"},
		{"响应质量", "服务速度4/5"},
		{"服务时间", "指标1：5分"},
		{"服务时间", "到场时间 2026年1月1日9时05分\n指标1：5分"},
		{"服务时间", "2026年1月1日9时05分\n2026年1月1日11时30分\n满意度4分"},
		{"服务质量", "Grade B"},
	} {
		grid := inspectionSheet(t, false, "普通")
		extra := sampleGrid(t, tail)
		grid.rows = append(grid.rows, extra.rows...)
		if grid.tryInspectionForm(M{}) {
			t.Errorf("score hidden by adjacent field %q", tail)
		}
	}
}
