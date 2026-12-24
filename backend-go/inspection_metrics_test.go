package main

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func inspectionMetricSamples(extra string) []passage {
	rows := inspectionMonths(1, true)
	for i := 1; i <= 2; i++ {
		fields := []string{rows[i].text, "巡检对象编号：node-10", "本次异常项数：0"}
		for _, label := range inspectionDimensions {
			fields = append(fields, label+"状态：正常")
		}
		if i == 1 && extra != "" {
			fields = append(fields, extra)
		}
		rows[i] = factPassage(str(rows[i].file, "name"), strings.Join(fields, "\n"), false)
	}
	return append(rows, factPassage("半年总结", "本期问题、异常、隐患和未结问题均为0。", false), factPassage("考核表", "本期无扣分项。", false))
}

func TestInspectionMetricsRequireEveryDimensionEachTime(t *testing.T) {
	for _, tc := range [][3]string{
		{"IO状态：正常", "pass", "not_applicable"},
		{"IO状态：异常", "pass", ""},
		{"IO使用率：15.5%", "pass", ""},
		{"IO状态：未检查", "missing", ""},
		{"IO状态：未执行", "missing", ""},
		{"IO状态：", "", ""},
		{"IO状态：未勾选", "", ""},
		{"CPU状态：正常", "", ""},
		{"IO状态：☑正常 ☐异常", "", ""},
		{"IO状态：已检查", "pass", ""},
	} {
		t.Run(tc[0], func(t *testing.T) {
			rows := inspectionMetricSamples("")
			rows[1] = factPassage(str(rows[1].file, "name"), strings.ReplaceAll(rows[1].text, "IO状态：正常", tc[0]), false)
			set := inspectionSample(rows...)
			inspectionAssert(t, set, "R-B01", tc[1])
			inspectionAssert(t, set, "R-B04", tc[2])
			inspectionAssert(t, set, "R-D02", tc[2])
			inspectionAssert(t, set, "R-B03", "")
		})
	}
}

func TestInspectionMetricsSelectionInventoryRequired(t *testing.T) {
	for _, tc := range [][3]string{
		{"☑正常 ☐异常", "10", "pass"},
		{"☐正常 ☑异常", "01", "pass"},
		{"☐正常 ☐异常", "00", ""},
		{"☑正常 ☑异常", "11", ""},
		{"☑正常 ☐异常", "01", ""},
		{"☑正常 ☐异常", "?0", ""},
	} {
		rows := inspectionMetricSamples("")
		p := factPassage(str(rows[1].file, "name"), strings.ReplaceAll(rows[1].text, "IO状态：正常", "IO状态："+tc[0]), false)
		var boxes []M
		for i, mark := range selectionMark.FindAllStringIndex(p.text, -1) {
			boxes = append(boxes, M{"offset": utf8.RuneCountInString(p.text[:mark[0]]), "state": map[byte]string{'1': "checked", '0': "unchecked", '?': "unknown"}[tc[1][i]]})
		}
		p.seg["locator_meta"] = M{"checkboxes": boxes}
		rows[1] = p
		set := inspectionSample(rows...)
		result := inspectionAssert(t, set, "R-B01", tc[2])
		if result != nil && !strings.Contains(pack(result["citations"]), tc[0]) {
			t.Fatal("choice omitted from source")
		}
		if tc[1] != "10" {
			inspectionAssert(t, set, "R-B04", "")
		}
	}
}

func TestInspectionAmbiguousOrIncompleteNeverClearsRisk(t *testing.T) {
	for _, extra := range []string{"上期隐患待复核", "报告遗留异常尚未解决", "未能完成额外检查", "观察记录待核", "巡检对象编号：node-2"} {
		set := inspectionSample(inspectionMetricSamples(extra)...)
		inspectionAssert(t, set, "R-B04", "")
		inspectionAssert(t, set, "R-D02", "")
	}
	items := inspectionMetricSamples("")
	inspectionAssert(t, inspectionSample(items[:len(items)-2]...), "R-B04", "")
	inspectionAssert(t, inspectionSample(items[:len(items)-1]...), "R-D02", "")
	inspectionAssert(t, inspectionSample(factPassage("巡检报告", "检查全部正常", false)), "R-B04", "")
}

func TestInspectionQuotedReferenceKeepsTrailingProblems(t *testing.T) {
	for _, tc := range [][2]string{
		{"《巡检报告1月中.docx》", "not_applicable"},
		{"报告名称：巡检报告1月中.docx", "not_applicable"},
		{"《巡检报告1月中.docx》节点离线尚未处理", ""},
		{"《巡检报告1月中.docx》 渠道尚未恢复", ""},
		{"报告名称：《巡检报告1月中.docx》故障未修复", ""},
	} {
		set := inspectionSample(append(inspectionMetricSamples(""), factPassage("补充总结", tc[0], false))...)
		for _, code := range []string{"R-B04", "R-D02"} {
			inspectionAssert(t, set, code, tc[1])
		}
	}
}

func TestInspectionDimensionUnitsAreNotInterchangeable(t *testing.T) {
	for _, tc := range [][3]string{
		{"IO", "22个", ""}, {"IO", "22IOPS", "pass"}, {"IO", "22MB/S", "pass"},
		{"CPU", "1GB", ""}, {"CPU", "50%", "pass"}, {"磁盘", "10TB", "pass"},
		{"内存", "12IOPS", ""}, {"内存", "12GB", "pass"}, {"节点", "2.2个", ""},
		{"节点", "3个", "pass"}, {"分片", "6GB", ""}, {"索引", "1IOPS", ""},
	} {
		t.Run(tc[0]+tc[1], func(t *testing.T) {
			rows := inspectionMetricSamples("")
			rows[1] = factPassage(str(rows[1].file, "name"), strings.ReplaceAll(rows[1].text, tc[0]+"状态：正常", tc[0]+"状态："+tc[1]), false)
			inspectionAssert(t, inspectionSample(rows...), "R-B01", tc[2])
		})
	}
}

func TestInspectionActualMismatchNotTemplateStyle(t *testing.T) {
	for _, tc := range [][3]string{
		{"巡检对象编号：node-10 | 巡检日期：2026-01-14", "", ""},
		{"巡检日期：2026-01-14\n巡检对象编号：node-1", "fail", "对象编号"},
		{"巡检日期：2026-01-14\n巡检对象编号：node-10\n异常项数：1", "fail", "异常项数"},
		{"巡检日期：2026-01-14\n巡检对象编号：node-10\n异常项数：00", "", ""},
		{"巡检日期：2026-01-14\n巡检对象编号：node-10\n异常项数：未知", "", ""},
		{"巡检日期：2025-01-14", "fail", "执行日期"},
	} {
		rows := inspectionMetricSamples("")
		rows = append(rows, factPassage("对照总结", "《巡检报告1月中.docx》\n"+tc[0], false))
		r := inspectionAssert(t, inspectionSample(rows...), "R-B03", tc[1])
		if r != nil && !strings.Contains(str(r, "reason"), tc[2]) {
			t.Fatalf("wrong conflict: %v", r)
		}
	}
	inspectionAssert(t, inspectionSample(inspectionMetricSamples("封面巡检对象编号：node-1")...), "R-B03", "fail")
}

func TestInspectionDeductionsRequireSpecificConflict(t *testing.T) {
	a := factPassage("半年总结", "问题工单号：ISSUE-1，统计截至：2026-05-31，处理记录，工单状态：已关闭", false)
	for _, tc := range [][2]string{
		{"扣分原因：问题工单号：ISSUE-1，统计截至：2026-05-31，工单状态：未关闭", "fail"},
		{"扣分原因：问题工单号：ISSUE-10，统计截至：2026-05-31，工单状态：未关闭", ""},
		{"问题工单号：ISSUE-1，统计截至：2026-06-30，工单状态：未关闭", ""},
		{"问题工单号：ISSUE-1，统计截至：2026-05-31 12:00，工单状态：未关闭", ""},
		{"问题工单号：ISSUE-1，统计截至：2026-05-31，工单状态：已闭环", ""},
		{"扣分项：0，无扣分原因", ""},
	} {
		b := factPassage("会议纪要", tc[0], false)
		inspectionAssert(t, inspectionSample(a, b), "R-D02", tc[1])
	}
}

func TestInspectionCountsAndStaleConclusions(t *testing.T) {
	items := inspectionMetricSamples("本次巡检结论：未发现异常")
	inspectionAssert(t, inspectionSample(items...), "R-B03", "")
	items[1] = factPassage(str(items[1].file, "name"), strings.ReplaceAll(items[1].text, "本次异常项数：0", "本次异常项数：2"), false)
	r := inspectionAssert(t, inspectionSample(items...), "R-B03", "fail")
	for _, part := range []string{"本次巡检结论", "本次异常项数：2"} {
		if !strings.Contains(pack(r["citations"]), part) {
			t.Fatalf("missing key evidence: %s", part)
		}
	}
	inspectionAssert(t, inspectionSample(items...), "R-B04", "")
	inspectionAssert(t, inspectionSample(items...), "R-D02", "")
}

func TestInspectionIdentityAndFactsInOneRow(t *testing.T) {
	items := inspectionMetricSamples("")
	s := factPassage("半年总结", "《巡检报告1月中.docx》 | 巡检日期：2026-01-14 | 巡检对象编号：node-1", false)
	inspectionAssert(t, inspectionSample(append(items, s)...), "R-B03", "fail")
	items = inspectionMetricSamples("")
	items[1] = factPassage(str(items[1].file, "name"), strings.ReplaceAll(items[1].text, "node-10", "未知"), false)
	inspectionAssert(t, inspectionSample(items...), "R-B01", "")
	inspectionAssert(t, inspectionSample(items...), "R-B04", "")
}

func TestInspectionOneWrongTemplateDoesNotTaintOthers(t *testing.T) {
	items := inspectionMonths(6, true)
	inspectionAssert(t, inspectionSample(items...), "R-B03", "")
	for i := 1; i <= 12; i++ {
		items[i] = factPassage(str(items[i].file, "name"), items[i].text+"\n巡检对象编号：test-1\n集群状态：正常\nCPU使用率：28%", false)
	}
	inspectionAssert(t, inspectionSample(items...), "R-B03", "")
	bad := str(items[10].file, "name")
	items[10] = factPassage(bad, strings.ReplaceAll(items[10].text, "2026-05-31", "2025-05-31"), false)
	r := inspectionAssert(t, inspectionSample(items...), "R-B03", "fail")
	for _, check := range maps(r["file_checks"]) {
		if check["file_id"] != bad && check["file_id"] != "系统维护报告" {
			t.Fatal("unrelated template flagged")
		}
	}
}

func TestInspectionNativeSparseResultAndRepeatedRead(t *testing.T) {
	items := inspectionMetricSamples("")
	items[1] = factPassage(str(items[1].file, "name"), strings.ReplaceAll(items[1].text, "IO状态：正常\n", ""), false)
	for i, cols := range [][]string{{"IO状态", "", "正常"}, {"IO状态", "正常"}} {
		table := sampleGrid(t, cols)
		row := table.rows[0].src
		row.file = items[1].file
		set := inspectionSample(append(items, row)...)
		inspectionAssert(t, set, "R-B01", []string{"", "pass"}[i])
		e := inspectServiceEvents(set)
		a := e.finding("R-A02", M{})
		snapshot := pack(a)
		maps(a["citations"])[0]["quote"] = "replaced"
		maps(a["file_checks"])[0]["reason"] = "replaced"
		if got := pack(e.finding("R-A02", M{})); got != snapshot {
			t.Fatal("caller mutation leaked into shared event analysis")
		}
	}
}

func TestInspectionHiddenQualifiersCannotClearRisk(t *testing.T) {
	items := inspectionMetricSamples("")
	items[1] = factPassage(str(items[1].file, "name"), strings.ReplaceAll(items[1].text, "2026-01-14", "2026-01-14（节点离线待复查）"), false)
	inspectionAssert(t, inspectionSample(items...), "R-B04", "")
	inspectionAssert(t, inspectionSample(items...), "R-D02", "")
	items = append(items, factPassage("运行记录", "巡检报告中另有节点离线记录。", false))
	set := inspectionSample(items...)
	inspectionAssert(t, set, "R-B04", "")
	inspectionAssert(t, set, "R-D02", "")
	a := factPassage("半年总结", "无异常工单号：R-1，统计截至：2026-05-31，工单状态：已关闭", false)
	b := factPassage("会议纪要", "无异常工单号：R-1，统计截至：2026-05-31，工单状态：未关闭", false)
	inspectionAssert(t, inspectionSample(a, b), "R-D02", "")
}
