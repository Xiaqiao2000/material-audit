package main

import (
	"fmt"
	"strings"
	"testing"
)

const (
	submissionTerm   = "合同服务期：2026-01-01至2026-12-31\n"
	submissionReport = "巡检报告1-v1.docx"
	submissionLimit  = "乙方应在巡检后3个工作日内提交巡检报告。"
)

func submissionSample(name, rule, body, trigger, start, actual string) []passage {
	return []passage{
		factPassage("合同", submissionTerm+rule, true),
		factPassage(name, body, false),
		factPassage("提交回执.pdf", fmt.Sprintf("材料名称：《%s》\n%s日期：%s\n实际提交时间：%s", name, trigger, start, actual), false),
	}
}

func submissionCheck(t *testing.T, set evidenceSet, file, verdict string) M {
	t.Helper()
	e := inspectServiceEvents(set)
	got := e.finding("R-C04", M{"id": "p", "code": "R-C04", "requires_contract_basis": true})
	checks := e.fileChecks("R-C04")
	if verdict == "" {
		if got != nil || len(checks) != 0 {
			t.Fatalf("insufficient evidence produced %v, %v", got, checks)
		}
		return nil
	}
	if len(checks) != 1 || str(checks[0], "file_id") != file || str(checks[0], "verdict") != verdict {
		t.Fatalf("want %s for %q, got %v", verdict, file, checks)
	}
	if verdict == "pass" {
		if got != nil {
			t.Fatalf("a single receipt was treated as a batch conclusion: %v", got)
		}
		return checks[0]
	}
	if str(got, "verdict") != verdict {
		t.Fatalf("want %s with contract, got %v", verdict, got)
	}
	inspectionAssert(t, set, "R-C04", verdict)
	ids := map[string]bool{}
	for _, ref := range maps(got["citations"]) {
		ids[str(ref, "snapshot_file_id")] = true
	}
	if len(ids) != 3 || !ids["合同"] || !ids[file] || !ids["提交回执.pdf"] {
		t.Fatalf("sources %v", ids)
	}
	return got
}

func TestInspectionSubmissionDeadlines(t *testing.T) {
	for _, tc := range []struct {
		title, name, rule, body, trigger, start, actual, verdict, due string
	}{
		{"调休上班与春节连休", submissionReport, submissionLimit, "巡检日期：2026-02-13", "巡检", "2026-02-13", "2026-02-26", "fail", "2026-02-25"},
		{"截止日全天有效", submissionReport, submissionLimit, "巡检日期：2026-02-13", "巡检", "2026-02-13", "2026-02-25 23:59", "pass", "2026-02-25"},
		{"不同约定", submissionReport, "《巡检报告1-v1.docx》应在巡检后四个工作日内提交", "巡检日期：2026-02-13", "巡检", "2026-02-13", "2026-02-26", "pass", "2026-02-26"},
		{"会议纪要", "会议纪要-1.docx", "会议纪要须于会议次日起二个工作日内提交", "会议时间：2026-02-13 12:00", "会议", "2026-02-13", "2026-02-25", "fail", "2026-02-24"},
		{"总结", "半年服务总结报告.pdf", "验收期结束后5个工作日内提交半年服务总结报告", "验收期间：2026-01-01至2026-06-30", "验收期结束", "2026-06-30", "2026-07-08", "fail", "2026-07-07"},
		{"申请自然日", "验收申请表.docx", "验收申请表应于验收期结束后5个自然日内提交", "验收期：2026-01-01至2026-02-13", "验收期结束", "2026-02-13", "2026-02-19", "fail", "2026-02-18"},
		{"表当场", "巡检服务记录评价表.pdf", "巡检服务记录评价表须当场提交", "到场时间：2026-02-13 08:00\n离场时间：2026-02-13 10:30", "巡检", "2026-02-13", "2026-02-13 10:29", "pass", "10:30"},
		{"表离场后", "巡检服务记录评价表.pdf", "当场提交巡检服务记录评价表", "到场时间：2026-02-13 08:00\n离场时间：2026-02-13 10:30", "巡检", "2026-02-13", "2026-02-13 10:31", "fail", "10:30"},
	} {
		t.Run(tc.title, func(t *testing.T) {
			rows := submissionSample(tc.name, tc.rule, tc.body, tc.trigger, tc.start, tc.actual)
			got := submissionCheck(t, inspectionSample(rows...), tc.name, tc.verdict)
			if !strings.Contains(str(got, "reason"), tc.due) {
				t.Fatalf("want deadline %s, got %v", tc.due, got)
			}
			if tc.verdict == "fail" && strings.Contains(str(got, "reason_detail"), "节假日安排") != strings.Contains(tc.rule, "工作日") {
				t.Fatal("calendar citation not tied to workdays")
			}
		})
	}
}

func TestInspectionSubmissionUncertain(t *testing.T) {
	sample := func() []passage {
		return submissionSample(submissionReport, submissionLimit, "巡检日期：2026-02-13", "巡检", "2026-02-13", "2026-02-26")
	}
	for _, tc := range []struct {
		title      string
		index      int
		old, value string
	}{
		{"无约定", 0, submissionLimit, "及时提交巡检报告"},
		{"无服务期", 0, submissionTerm, ""},
		{"暂定服务期", 0, submissionTerm, "合同服务期：2026-01-01至2026-12-31（暂定）\n"},
		{"合同期另有前提", 0, submissionTerm, "合同服务期：2026-01-01至2026-12-31（以开工通知为准）\n"},
		{"拟议服务期", 0, submissionTerm, "拟申请的服务期：2026-01-01至2026-12-31\n"},
		{"单独变更起算", 0, submissionLimit, submissionLimit + "\n巡检日计入首日。"},
		{"独立约定除外", 0, submissionLimit, submissionLimit + "\n首期巡检报告除外。"},
		{"服务期不符", 0, "2026-01-01", "2026-03-01"},
		{"合同歧义", 0, submissionLimit, submissionLimit + "\n巡检报告应在巡检后五个工作日内提交。"},
		{"约定其他版本", 0, "提交巡检报告", "提交《巡检报告1-v2.docx》"},
		{"无起算", 0, "巡检后", ""},
		{"单位未明", 0, "个工作日", "天"},
		{"不明当场", 0, "巡检后3个工作日内", "当场"},
		{"计划巡检", 1, "巡检日期", "计划巡检日期"},
		{"仅有执行日", 1, "巡检日期", "执行日期"},
		{"原件名称冲突", 1, "巡检日期", "报告名称：巡检报告10-v1.docx\n巡检日期"},
		{"错误活动", 1, "2026-02-13", "2026-02-12"},
		{"冲突", 1, "2026-02-13", "2026-02-13\n封面巡检日期：2026-02-12"},
		{"先交后生成", 1, "2026-02-13", "2026-02-13\n报告生成日期：2026-02-27"},
		{"报告1与10", 2, "报告1", "报告10"},
		{"错误版本", 2, "v1", "v2"},
		{"不完整名称", 2, "-v1.docx", ""},
		{"签收非实交", 2, "实际提交时间", "签收时间"},
		{"计划交付", 2, "实际提交时间", "计划提交时间"},
		{"文件元数据", 2, "实际提交时间", "修改时间"},
		{"计划回执", 2, "2026-02-26", "2026-02-26（预计）"},
		{"批准延期", 2, "2026-02-26", "2026-02-26\n甲方已批准延期至3月1日"},
		{"不同行为", 2, "巡检日期", "会议日期"},
		{"未到日", 2, "2026-02-26", "2026-02-12"},
	} {
		t.Run(tc.title, func(t *testing.T) {
			rows := sample()
			p := rows[tc.index]
			rows[tc.index] = factPassage(str(p.file, "name"), strings.Replace(p.text, tc.old, tc.value, 1), p.contract)
			submissionCheck(t, inspectionSample(rows...), "", "")
		})
	}
	t.Run("批准函", func(t *testing.T) {
		submissionCheck(t, inspectionSample(append(sample(), factPassage("批准函", "该报告已获批准顺延至2026-03-01。", false))...), "", "")
	})
	t.Run("无回执", func(t *testing.T) {
		rows := sample()
		rows[1].file["modified_at"] = "2026-02-26"
		submissionCheck(t, inspectionSample(rows[:2]...), "", "")
	})
	t.Run("重复回执", func(t *testing.T) {
		rows := sample()
		submissionCheck(t, inspectionSample(append(rows, factPassage("提交回执2.pdf", strings.ReplaceAll(rows[2].text, "02-26", "02-24"), false))...), "", "")
	})
	t.Run("重复名称", func(t *testing.T) {
		rows := sample()
		dup := factPassage(submissionReport, rows[1].text, false)
		dup.file["id"] = "another"
		submissionCheck(t, inspectionSample(append(rows, dup)...), "", "")
	})
	t.Run("回执版本不明", func(t *testing.T) {
		rows := sample()
		delete(rows[2].file, "parse_version_id")
		submissionCheck(t, inspectionSample(rows...), "", "")
	})
	t.Run("合同引用过期", func(t *testing.T) {
		rows := sample()
		set := inspectionSample(rows...)
		set.contracts[0] = merge(M{}, set.contracts[0])
		set.contracts[0]["parse_version_id"] = "v2"
		submissionCheck(t, set, "", "")
	})
	t.Run("汇总期末不是合同期末", func(t *testing.T) {
		rows := submissionSample("半年总结报告.pdf", "服务期结束后2个自然日内提交半年总结报告", "服务期间：2026-01-01至2026-06-30", "服务期结束", "2026-06-30", "2026-07-08")
		submissionCheck(t, inspectionSample(rows...), "", "")
	})
	t.Run("验收期末尚待确认", func(t *testing.T) {
		rows := submissionSample("半年总结报告.pdf", "验收期结束后2个自然日内提交半年总结报告", "验收期间：2026-01-01至2026-06-30（拟议）", "验收期结束", "2026-06-30", "2026-07-08")
		submissionCheck(t, inspectionSample(rows...), "", "")
	})
	t.Run("跨未知日历年", func(t *testing.T) {
		rows := submissionSample(submissionReport, submissionLimit, "巡检日期：2026-12-31", "巡检", "2026-12-31", "2027-01-10")
		submissionCheck(t, inspectionSample(rows...), "", "")
	})
	t.Run("评价未明确时分", func(t *testing.T) {
		rows := submissionSample("巡检评价表.pdf", "巡检评价表须当场提交", "到场时间：2026-02-13 08:00\n离场时间：2026-02-13 10:30", "巡检", "2026-02-13", "2026-02-13")
		submissionCheck(t, inspectionSample(rows...), "", "")
	})
}

func TestInspectionSubmissionMixedFiles(t *testing.T) {
	rows := submissionSample(submissionReport, submissionLimit, "巡检日期：2026-02-13", "巡检", "2026-02-13", "2026-02-26")
	other := "巡检报告10-v2.docx"
	rows = append(rows, factPassage(other, "巡检日期：2026-02-24", false),
		factPassage("提交回执2.pdf", "文件名称："+other+" | 巡检日期：2026-02-24 | 实交日期：2026-02-27", false),
		factPassage("巡检报告2.docx", "巡检日期：2026-02-24", false))
	got := inspectionAssert(t, inspectionSample(rows...), "R-C04", "fail")
	checks := maps(got["file_checks"])
	if len(checks) != 2 || str(checks[0], "verdict") != "fail" || str(checks[0], "file_id") != submissionReport ||
		str(checks[1], "verdict") != "pass" || str(checks[1], "file_id") != other || strings.Contains(str(got, "reason"), other) {
		t.Fatalf("mixed receipt assignments %v", checks)
	}
}
