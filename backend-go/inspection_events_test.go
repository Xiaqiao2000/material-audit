package main

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func inspectionSample(items ...passage) evidenceSet {
	set := evidenceSet{passages: items}
	seen := map[string]bool{}
	for i := range items {
		p := &items[i]
		p.seg["id"] = fmt.Sprintf("p%d", i)
		id := str(p.file, "id")
		if !seen[id] {
			seen[id] = true
			if p.contract {
				set.contracts = append(set.contracts, p.file)
			} else {
				set.files = append(set.files, p.file)
			}
		}
	}
	return set
}

func inspectionAssert(t *testing.T, set evidenceSet, code, verdict string) M {
	t.Helper()
	e := inspectServiceEvents(set)
	r := e.finding(code, M{"id": "point", "code": code, "requires_contract_basis": code == "R-C01"})
	if str(r, "verdict") != verdict || verdict == "" && r != nil {
		t.Fatalf("%s want %q, got %v", code, verdict, r)
	}
	if verdict == "" {
		return nil
	}
	refs := maps(r["citations"])
	if len(refs) == 0 {
		t.Fatal("result has no citation")
	}
	contract, delivery := false, false
	for _, ref := range refs {
		found := false
		for _, p := range set.passages {
			if ref["snapshot_file_id"] != p.file["id"] || ref["segment_id"] != p.seg["id"] {
				continue
			}
			runes := []rune(str(p.seg, "text"))
			start, end := num(ref, "start", -1), num(ref, "end", -1)
			if start < 0 || end > len(runes) || start >= end || string(runes[start:end]) != ref["quote"] {
				t.Fatalf("invalid source %+v", ref)
			}
			found = true
			if p.contract {
				contract = true
			} else {
				delivery = true
			}
		}
		if !found {
			t.Fatal("unknown source")
		}
	}
	if !delivery || code == "R-C01" && !contract {
		t.Fatalf("source role missing %s", code)
	}
	return r
}

func TestInspectionCalendar(t *testing.T) {
	for day, want := range map[string]string{
		"2026-02-02": "工作日", "2026-02-07": "周末", "2026-02-14": "调休工作日", "2026-02-28": "调休工作日",
		"2026-01-04": "调休工作日", "2026-05-09": "调休工作日", "2026-09-20": "调休工作日", "2026-10-10": "调休工作日",
		"2026-01-01": "节假日", "2026-02-23": "节假日", "2026-04-06": "节假日", "2026-05-05": "节假日",
		"2026-06-19": "节假日", "2026-09-25": "节假日", "2026-10-07": "节假日", "2027-01-02": "", "2025-01-03": "",
	} {
		if got, ok := inspectionCalendar(dateValue(day)); got != want || ok != (want != "") {
			t.Errorf("calendar %s got %s/%t", day, got, ok)
		}
	}
}

func TestInspectionCalendarUsesActivityNotPublication(t *testing.T) {
	for _, tc := range [][3]string{
		{"现场巡检报告", "现场巡检日期：2026-02-14，生成日期：2026-02-15", "pass"},
		{"巡检报告", "巡检日期：2026-02-15", ""},
		{"现场培训记录", "现场培训日期：2026-05-02", "doubt"},
		{"会议纪要", "现场会议时间：2026-02-07 14:00", "doubt"},
		{"会议纪要", "线上会议时间：2026-02-07 14:00", ""},
		{"会议纪要", "现场会议时间：2026-02-07 14:00，甲方已确认", ""},
		{"培训记录", "现场培训时间：2027-01-02", ""},
		{"巡检报告", "计划现场巡检日期：2026-02-15，报告编号：2026-02-07", ""},
		{"巡检报告", "现场巡检日期：2026-02-30，编号：2026-02-07", ""},
		{"巡检报告", "现场巡检日期：2026020701", ""},
		{"巡检报告", "现场巡检日期：2026-02-070", ""},
	} {
		t.Run(tc[1], func(t *testing.T) {
			set := inspectionSample(factPassage(tc[0], tc[1], false))
			out := inspectionAssert(t, set, "R-C03", tc[2])
			if out != nil && !strings.Contains(str(out, "reason_detail"), "国办发明电") {
				t.Fatal("no schedule provenance")
			}
		})
	}
}

func TestInspectionIndependentFullNamesAndOriginalOffsets(t *testing.T) {
	a := factPassage("巡检报告1-v1.0.docx", "编号：20260810\n巡检日期：2026-08-10\n报告生成时间：2026-08-12", false)
	b := factPassage("巡检报告10-v1.0.docx", "巡检日期：2026-08-11\n报告生成时间：2026-08-13", false)
	c := factPassage("巡检报告1-v1.1.docx", "巡检日期：2026-08-12", false)
	for _, tc := range [][3]string{
		{"巡检报告1-v1.0.docx", "2026-08-10", ""},
		{"巡检报告1-v1.0", "2026-08-11", "fail"},
		{"巡检报告10-v1.0.docx", "2026-08-11", ""},
		{"巡检报告1-v1.1.docx", "2026-08-12", ""},
		{"巡检报告1", "2026-08-14", ""},
		{"巡检报告10-v1.1.docx", "2026-08-14", ""},
		{"巡检报告10-v1.0.docx", "2026-08-10", "fail"},
	} {
		t.Run(tc[0]+tc[1], func(t *testing.T) {
			s := factPassage("半年总结.docx", "摘要📄\n 《"+tc[0]+"》 | 巡检日期："+tc[1], false)
			set := inspectionSample(a, b, c, s)
			for _, code := range []string{"timeline", "R-C02"} {
				out := inspectionAssert(t, set, code, tc[2])
				if out != nil {
					checks := maps(out["file_checks"])
					if len(checks) != 2 {
						t.Fatalf("must include only affected files %v", checks)
					}
					for _, check := range checks {
						if str(check, "verdict") != "doubt" {
							t.Fatal("ambiguous fault attributed to one document")
						}
					}
				}
			}
		})
	}
}

func TestInspectionGridHeadersAndEmbeddedForms(t *testing.T) {
	table := sampleGrid(t,
		[]string{"报告名称", "编号", "到场时间", "离场时间", "报告生成时间"},
		[]string{"巡检报告1.docx", "20261231", "2026-02-13 09:00", "2026-02-13 17:00", "2026-02-14"},
		[]string{"巡检报告10.docx", "", "2026-02-27 08:00", "2026-02-27 10:00", "2026-02-28"})
	table.file["name"] = "系统维护报告.docx"
	title := factPassage("test", "巡检服务记录评价表", false)
	title.file = table.file
	sources := []passage{title}
	for _, row := range table.rows {
		sources = append(sources, row.src)
	}
	a := factPassage("巡检报告1.docx", "巡检日期：2026-02-13，报告生成时间：2026-02-14", false)
	b := factPassage("巡检报告10.docx", "巡检日期：2026-02-27，报告生成时间：2026-02-28", false)
	set := inspectionSample(append(sources, a, b)...)
	inspectionAssert(t, set, "R-C02", "")
	b = factPassage("巡检报告10.docx", "巡检日期：2026-02-27，报告生成时间：2026-03-01", false)
	set = inspectionSample(append(sources, a, b)...)
	out := inspectionAssert(t, set, "R-C02", "fail")
	if !strings.Contains(str(out, "reason"), "报告生成") {
		t.Fatalf("wrong field %v", out)
	}
	if refs := maps(out["citations"]); len(refs) < 3 {
		t.Fatalf("physical header and data source expected: %v", refs)
	}
}

func TestInspectionPeriodsAndOrder(t *testing.T) {
	for _, tc := range [][2]string{
		{"巡检日期：2026-03-02，统计周期：2026-02-15至2026-03-01，生成日期：2026-03-04", ""},
		{"巡检日期：2026-03-02，统计周期：2026-02-15至2026-03-01，生成日期：2025-03-04", "fail"},
		{"巡检日期：2026-03-02，统计周期：2026-02-15至2026-03-05，生成日期：2026-03-04", "fail"},
		{"巡检日期：2026-03-02，统计周期：2026-03-01至2026-02-15，生成日期：2026-03-04", "fail"},
		{"巡检日期：2026年03月02日，到场时间：2026年03月02日 23:30，离场时间：2026年03月03日 01:00", ""},
		{"到场时间：2026年03月02日 09:30，离场时间：2026-03-02 09:00", "fail"},
		{"巡检日期：2026-03-02，到场时间：2026-03-01", "fail"},
		{"报告编号：2026-11-03，报告生成日期：2026-10-01", ""},
		{"巡检日期：2026-03-02，生成日期：2026-03-04，评价日期：2026-03-05", ""},
		{"巡检日期：2026-03-02，评价日期：2026-03-01", "fail"},
	} {
		t.Run(tc[0], func(t *testing.T) {
			inspectionAssert(t, inspectionSample(factPassage("巡检报告.docx", tc[0], false)), "R-C02", tc[1])
		})
	}
	inspectionAssert(t, inspectionSample(factPassage("验收申请", "验收签署日期：2026-01-01\n验收申请日期：2026-01-02", false)), "timeline", "fail")
}

func TestInspectionTermRequiresActualContractAndApplication(t *testing.T) {
	contract := factPassage("合同", "服务期限：2026-01-01 至 2026-12-31", true)
	application := factPassage("验收申请", "验收期间：2026-01-01至2026-06-30", false)
	inside := factPassage("巡检报告", "巡检日期：2026-06-30，统计周期：2025-12-31至2026-06-30，报告生成日期：2026-07-03", false)
	outside := factPassage("培训记录", "培训日期：2026-07-01", false)
	inspectionAssert(t, inspectionSample(contract, application, inside), "R-C01", "")
	inspectionAssert(t, inspectionSample(contract, application, inside, outside), "R-C01", "fail")
	inspectionAssert(t, inspectionSample(application, outside), "R-C01", "")
	inspectionAssert(t, inspectionSample(contract, outside), "R-C01", "")
	inspectionAssert(t, inspectionSample(contract, application, factPassage("半年总结", "验收期间：2026-01-01至2026-06-29", false)), "R-C01", "fail")
	inspectionAssert(t, inspectionSample(contract, application, outside, factPassage("补充合同", "服务期限：2026-01-01至2027-12-31", true)), "R-C01", "")
}

func inspectionMonths(n int, slots bool) []passage {
	start := dateValue("2026-01-01")
	out := []passage{factPassage("验收申请", "验收期：2026-01-01至"+start.AddDate(0, n, -1).Format("2006-01-02"), false)}
	var form []string
	for i := 0; i < n; i++ {
		for k, u := range []time.Time{start.AddDate(0, i, 13), start.AddDate(0, i+1, -1)} {
			slot := ""
			if slots {
				slot = []string{"月中", "月末"}[k]
			}
			name := fmt.Sprintf("巡检报告%d%s.docx", i*2+k+1, slot)
			date := u.Format("2006-01-02")
			out = append(out, factPassage(name, "巡检日期："+date, false))
			form = append(form, "巡检服务记录评价表\n报告名称："+name+"\n到场时间："+date+" 09:00\n离场时间："+date+" 16:00")
		}
	}
	return append(out, factPassage("系统维护报告", strings.Join(form, "\n"), false))
}

func TestInspectionFrequencyByMonthAndEvidence(t *testing.T) {
	all := inspectionMonths(6, true)
	r := inspectionAssert(t, inspectionSample(all...), "R-A02", "pass")
	if len(maps(r["file_checks"])) != 12 {
		t.Fatalf("did not cross-check 12 reports")
	}
	inspectionAssert(t, inspectionSample(inspectionMonths(1, false)...), "R-A02", "")
	duplicate := inspectionMonths(1, true)
	duplicate[2] = factPassage("巡检报告1月中-v2.docx", "巡检日期：2026-01-14", false)
	if r = inspectionAssert(t, inspectionSample(duplicate...), "R-A02", "missing"); !strings.Contains(str(r, "reason"), "巡检报告") {
		t.Fatalf("repeated report counted %v", r)
	}
	forms := inspectionMonths(1, true)
	forms[3] = factPassage("系统维护报告", "巡检服务记录评价表\n巡检日期：2026-01-14\n巡检服务记录评价表\n巡检日期：2026-01-14", false)
	if r = inspectionAssert(t, inspectionSample(forms...), "R-A02", "missing"); !strings.Contains(str(r, "reason"), "评价表") {
		t.Fatalf("duplicate forms counted %v", r)
	}
	inspectionAssert(t, inspectionSample(all[1]), "R-A02", "")
	partial := inspectionMonths(1, true)
	partial[0] = factPassage("验收申请", "验收期：2026-01-10 至 2026-01-23", false)
	inspectionAssert(t, inspectionSample(partial...), "R-A02", "")
	unreadable := inspectionSample(all...)
	unreadable.files = append(unreadable.files, M{"id": "more", "name": "巡检报告未识别", "parse_status": "failed"})
	inspectionAssert(t, unreadable, "R-A02", "")
}

func TestInspectionSingleVisitSummaryTitles(t *testing.T) {
	for _, label := range []string{"巡检服务总结报告", "巡检总结报告", "健康巡检服务总结报告"} {
		t.Run(label, func(t *testing.T) {
			rows := inspectionMetricSamples("")
			for i := 1; i <= 3; i++ {
				name := strings.ReplaceAll(str(rows[i].file, "name"), "巡检报告", label)
				name = strings.ReplaceAll(name, "系统维护报告", "系统维护.docx")
				rows[i] = factPassage(name, strings.ReplaceAll(rows[i].text, "巡检报告", label), false)
			}
			first := str(rows[1].file, "name")
			rows[4] = factPassage("上半年"+label, "验收期：2026-01-01至2026-01-31\n《"+first+"》 | 巡检日期：2026-01-14", false)
			set := inspectionSample(rows...)
			for _, code := range []string{"R-A02", "R-B01"} {
				result := inspectionAssert(t, set, code, "pass")
				if checks := maps(result["file_checks"]); len(checks) != 2 || str(checks[0], "file_id") != first || checks[1]["file_id"] != rows[2].file["id"] {
					t.Fatalf("expected only the two visit reports, got %v", checks)
				}
			}
			for _, code := range []string{"R-B03", "R-C02"} {
				inspectionAssert(t, set, code, "")
			}
			rows[1] = factPassage(first, strings.ReplaceAll(rows[1].text, "2026-01-14", "2025-01-14"), false)
			set = inspectionSample(rows...)
			for _, code := range []string{"R-B03", "R-C02"} {
				result := inspectionAssert(t, set, code, "fail")
				if checks := maps(result["file_checks"]); len(checks) != 3 || strings.Contains(pack(checks), str(rows[2].file, "name")) {
					t.Fatalf("wrong report, summary or evaluation form cited: %v", checks)
				}
			}
		})
	}
}

func TestInspectionSummaryRequiresActualVisit(t *testing.T) {
	for _, title := range []string{"半年巡检服务总结报告", "巡检服务总结报告（年度）", "年度健康巡检总结报告", "巡检服务总结报告汇总", "服务总结报告"} {
		if got := inspectionKind(title); got != "summary" {
			t.Errorf("%s classified as %q", title, got)
		}
	}
	for _, title := range []string{"巡检服务总结报告1月中", "服务总结报告1月中"} {
		// A generic execution date and CPU row do not prove a visit.
		p := factPassage(title, "执行日期：2026-01-14\n报告生成日期：2026-01-13\nCPU状态：未检查", false)
		set := inspectionSample(p, factPassage("验收申请", "验收期：2026-01-01至2026-01-31", false))
		for _, code := range []string{"R-A02", "R-B01", "R-B03", "R-C02"} {
			inspectionAssert(t, set, code, "")
		}
	}
	aggregate := factPassage("巡检服务总结报告.docx", "上半年巡检服务总结报告\n巡检日期：2026-01-14\nCPU状态：未检查", false)
	inspectionAssert(t, inspectionSample(aggregate), "R-B01", "")
	visit := factPassage("巡检服务总结报告.docx", "巡检对象编号：node-1\n到场时间：2026-01-14\nCPU状态：未检查", false)
	inspectionAssert(t, inspectionSample(visit), "R-B01", "missing")
}

func TestInspectionMaintenanceBoundFormsProvidePeriod(t *testing.T) {
	rows := inspectionMonths(1, true)
	period := "验收期：2026-01-01至2026-01-31\n"
	volume := factPassage("系统维护.docx", period+rows[3].text, false)
	inspectionAssert(t, inspectionSample(rows[1], rows[2], volume), "R-A02", "pass")
	reference := factPassage("系统维护.docx", period+"另见《巡检服务记录评价表》", false)
	inspectionAssert(t, inspectionSample(rows[1], rows[2], reference), "R-A02", "")
}

func TestInspectionEmbeddedFormInOriginalReport(t *testing.T) {
	rows := inspectionMonths(1, true)[:3]
	for i := 1; i <= 2; i++ {
		name := str(rows[i].file, "name")
		day := dateValue(rows[i].text).Format("2006-01-02")
		rows[i] = factPassage(name, rows[i].text+"\n巡检服务记录评价表\n报告名称："+name+"\n到场时间："+day+" 09:00\n离场时间："+day+" 16:00", false)
	}
	set := inspectionSample(rows...)
	result := inspectionAssert(t, set, "R-A02", "pass")
	if len(maps(result["file_checks"])) != 2 || !strings.Contains(pack(result["citations"]), "巡检服务记录评价表") {
		t.Fatal("missing embedded sections")
	}
	inspectionAssert(t, set, "R-C02", "")
	name, content := str(rows[1].file, "name"), rows[1].text
	for _, tc := range [][3]string{
		{"报告名称：" + name, "报告名称：巡检报告10月中.docx", ""},
		{"报告名称：" + name, "", ""},
		{"巡检服务记录评价表", "另见《巡检服务记录评价表》", "missing"},
		{"2026-01-14 09:00", "2026-01-13 09:00", ""},
	} {
		rows[1] = factPassage(name, strings.ReplaceAll(content, tc[0], tc[1]), false)
		set = inspectionSample(rows...)
		inspectionAssert(t, set, "R-A02", tc[2])
		if strings.HasPrefix(tc[0], "2026") {
			inspectionAssert(t, set, "R-C02", "fail")
		}
	}
}

func TestInspectionPlannedCancelledAndUnrelatedApprovals(t *testing.T) {
	contract := factPassage("合同", "服务期：2026-01-01至2026-12-31", true)
	period := factPassage("验收申请", "验收期：2026-03-01至2026-03-31", false)
	activity := "现场巡检日期：2026-02-15"
	for _, text := range []string{"计划：" + activity + "（已取消，未执行）", "计划：" + activity, "巡检计划：\n" + activity, activity + "\n本次巡检已取消", activity + "，未执行"} {
		set := inspectionSample(contract, period, factPassage("巡检报告", text, false))
		for _, code := range []string{"R-C01", "R-C03", "R-A02"} {
			inspectionAssert(t, set, code, "")
		}
	}
	visit := factPassage("巡检报告", activity, false)
	other := factPassage("培训说明", "甲方确认培训安排", false)
	set := inspectionSample(contract, period, visit, other)
	inspectionAssert(t, set, "R-C01", "fail")
	inspectionAssert(t, set, "R-C03", "doubt")
	inspectionAssert(t, inspectionSample(factPassage("巡检报告", activity+"\n甲方确认培训安排", false)), "R-C03", "doubt")
	inspectionAssert(t, inspectionSample(factPassage("巡检报告", activity+"，甲方确认培训安排", false)), "R-C03", "doubt")
	inspectionAssert(t, inspectionSample(factPassage("巡检报告", activity+"\n节假日未确认", false)), "R-C03", "doubt")
	inspectionAssert(t, inspectionSample(factPassage("巡检报告", activity+"\n甲方已确认本次巡检安排", false)), "R-C03", "")
	for _, tc := range [][2]string{{"巡检报告", ""}, {"巡检报告10", "doubt"}} {
		form := factPassage("系统维护", "巡检服务记录评价表\n报告名称："+tc[0]+"\n到场时间：2026-02-15\n甲方已确认本次巡检安排", false)
		inspectionAssert(t, inspectionSample(visit, form), "R-C03", tc[1])
	}
}

func TestInspectionWrongYearAndEventBoundary(t *testing.T) {
	for _, tc := range [][3]string{
		{"封面巡检日期：2025-01-09\n巡检日期：2026-01-09", "fail", "cover is the same field"},
		{"封面日期：2026-01-15\n巡检日期：2026-01-09", "", "printing date is not inspection"},
		{"本次巡检日期：2026-01-09\n上次巡检日期：2025-12-30", "", "previous visit"},
		{"巡检日期：2026-01-09\n巡检日期：2026-01-10", "", "not necessarily a single visit"},
		{"报告生成日期：2026-01-08\n巡检日期：2026-01-09", "fail", "order"},
		{"服务期限：2026-01-01至2026-12-31\n巡检日期：2026-01-09\n报告生成日期：2026-01-10", "", "service term is not observations"},
		{"统计周期：2025-12-20至2026-01-10\n巡检日期：2026-01-11\n报告生成日期：2026-01-11", "", "observations may span months"},
	} {
		t.Run(tc[2], func(t *testing.T) {
			inspectionAssert(t, inspectionSample(factPassage("巡检报告", tc[0], false)), "R-C02", tc[1])
		})
	}
}

func TestInspectionNoUnrelatedHeaderOrCount(t *testing.T) {
	a := factPassage("巡检报告1.docx", "巡检日期：2026-01-12", false)
	title := factPassage("系统维护报告", "巡检服务记录评价表", false)
	table := sampleGrid(t, []string{"报告名称", "到场时间", "离场时间"}, []string{"巡检报告1.docx", "", "2026-01-13"})
	var sources = []passage{a, title}
	for _, row := range table.rows {
		p := row.src
		p.file = title.file
		sources = append(sources, p)
	}
	inspectionAssert(t, inspectionSample(sources...), "R-C02", "")
	// The second table's date occupies the first table's arrival column.
	other := sampleGrid(t, []string{"巡检报告1.docx", "2026-01-14"})
	p := other.rows[0].src
	p.file = title.file
	object(object(p.seg["locator_meta"])["table"])["id"] = "sheet:other"
	inspectionAssert(t, inspectionSample(append(sources, p)...), "R-C02", "")
}

func TestInspectionFrequencyResistsVersionsAndUnmatchedReferences(t *testing.T) {
	versions := inspectionMonths(1, true)
	versions[1] = factPassage("巡检报告1-v1.docx", "月中 | 巡检日期：2026-01-14", false)
	versions[2] = factPassage("巡检报告1-v2.docx", "月末 | 巡检日期：2026-01-31", false)
	versions[3] = factPassage("系统维护报告", "巡检服务记录评价表\n月中 | 到场时间：2026-01-14\n巡检服务记录评价表\n月末 | 到场时间：2026-01-31", false)
	inspectionAssert(t, inspectionSample(versions...), "R-A02", "")
	unmatched := inspectionMonths(1, true)
	unmatched[3] = factPassage("系统维护报告", "巡检服务记录评价表\n报告名称：巡检报告10月中.docx\n到场时间：2026-01-14\n巡检服务记录评价表\n报告名称：巡检报告2月末.docx\n到场时间：2026-01-31", false)
	inspectionAssert(t, inspectionSample(unmatched...), "R-A02", "")
}

func TestInspectionContractFrequency(t *testing.T) {
	items := inspectionMonths(1, true)
	items = append(items[:2], items[3:]...)
	term := factPassage("合同", "服务期限：2026-01-01 至 2026-12-31", true)
	inspectionAssert(t, inspectionSample(append(items, term)...), "R-C01", "")
	cadence := factPassage("合同", "每月月中、月末各巡检一次，提交巡检报告及巡检服务记录评价表。", true)
	inspectionAssert(t, inspectionSample(append(items, term, cadence)...), "R-C01", "missing")
}

func TestInspectionCalendarScopeAndPartialFiles(t *testing.T) {
	working := factPassage("系统维护报告", "巡检服务记录评价表\n到场时间：2026-02-14\n巡检服务记录评价表\n到场时间：2027-02-14", false)
	if checks := inspectServiceEvents(inspectionSample(working)).fileChecks("R-C03"); len(checks) > 0 {
		t.Fatalf("partial file passed %v", checks)
	}
	unrelated := factPassage("培训记录", "培训日期：2026-02-07\n说明：请参考现场巡检报告。", false)
	inspectionAssert(t, inspectionSample(unrelated), "R-C03", "")
	readonly := factPassage("合同", "服务期限：2026-01-01 至 2026-12-31", true)
	readonly.file["warnings"] = []string{"需复核"}
	inspectionAssert(t, inspectionSample(readonly, factPassage("验收申请", "验收期间：2025-01-01至2026-11-20", false)), "R-C01", "")
}

func TestInspectionOneWrongDateAmongTwelveMatchingTemplates(t *testing.T) {
	items := inspectionMonths(6, true)
	var summary []string
	for i := 1; i <= 12; i++ {
		name := str(items[i].file, "name")
		day := dateValue(items[i].text).Format("2006-01-02")
		items[i] = factPassage(name, fmt.Sprintf("巡检日期：%s 到场时间：%s 09:00 离场时间：%s 16:00\n报告生成日期：%s\n服务状态正常，检查项全部正常。", day, day, day, day), false)
		summary = append(summary, "《"+name+"》 | 巡检日期："+day)
	}
	items = append(items, factPassage("半年总结", strings.Join(summary, "\n"), false))
	inspectionAssert(t, inspectionSample(items...), "R-C02", "")
	bad := str(items[10].file, "name")
	items[10] = factPassage(bad, strings.ReplaceAll(items[10].text, "2026-05-31", "2025-05-31"), false)
	set := inspectionSample(items...)
	out := inspectionAssert(t, set, "R-C02", "fail")
	matched := map[string]bool{}
	for _, ref := range maps(out["citations"]) {
		file := str(ref, "display_filename")
		matched[file] = true
		if file != bad && file != "系统维护报告" && file != "半年总结" {
			t.Fatalf("innocent template cited %s", file)
		}
		if file == "半年总结" && !strings.Contains(str(ref, "quote"), bad) {
			t.Fatal("incorrect summary row")
		}
	}
	if len(matched) != 3 {
		t.Fatalf("expected only report 10 and two independent cross-checks: %v", matched)
	}
}

func TestInspectionAdjacentPeriodsNeedExplicitContinuity(t *testing.T) {
	a := factPassage("甲系统巡检报告1.docx", "巡检日期：2026-01-14\n统计周期：2025-12-30至2026-01-14", false)
	for _, tc := range [][3]string{
		{"甲系统巡检报告2.docx", "2026-01-15", ""},
		{"甲系统巡检报告2.docx", "2026-01-16", "doubt"},
		{"甲系统巡检报告2.docx", "2026-01-13", "doubt"},
		{"乙系统巡检报告2.docx", "2026-01-13", ""},
		{"甲系统巡检报告10.docx", "2026-01-16", ""},
		{"甲系统巡检报告2-v2.docx", "2026-01-16", ""},
	} {
		b := factPassage(tc[0], "巡检日期：2026-01-30\n统计周期："+tc[1]+"至2026-01-30", false)
		set := inspectionSample(a, b)
		inspectionAssert(t, set, "R-C02", "")
		r := inspectServiceEvents(set).finding("R-C02", M{"standard": "逐项核实相邻统计周期是否衔接、有无缺口和重叠"})
		if str(r, "verdict") != tc[2] {
			t.Errorf("continuity %s %s want %s got %v", tc[0], tc[1], tc[2], r)
		}
		if r != nil && len(maps(r["citations"])) != 2 {
			t.Fatalf("not both periods: %v", r)
		}
	}
}

func TestInspectionNamedFormsAndSpacedClocks(t *testing.T) {
	const title = "甲系统巡检服务总结报告-1.docx"
	makeSet := func(formDay, header, summaryDay string) evidenceSet {
		t.Helper()
		report := sampleGrid(t, []string{"项目名称", "合成测试"}, []string{"客户名称", "合成客户"}, []string{"工程师到场时间", "2026年1月14日"}, []string{"工程师离场时间", "2026年1月14日"}, []string{"报告生成日期", "2026年1月16日"})
		report.file["name"], report.file["id"] = title, "report"
		var inputs []passage
		for _, r := range report.rows {
			r.src.seg["_table_context"] = M{"kind": "checklist"}
			inputs = append(inputs, r.src)
		}
		maintenance := factPassage("系统维护报告", "巡检服务记录评价表\n报告名称：《"+title+"》\n巡检时间： "+formDay+" 9 时 05 分\n服务商工程师到达现场时间："+formDay+" 9 时 05 分\n服务商工程师离开现场时间："+formDay+" 16 时 10 分", false)
		inputs = append(inputs, maintenance)
		tab := sampleGrid(t, []string{"序号", header, "事项\n类别", "报告名称"}, []string{"1", summaryDay, "月中巡检", title}, []string{"2", "2026-01-29", "远程支持", "其他"})
		tab.rows[0].src.seg["_table_header"] = true
		tab.file["name"], tab.file["id"] = "半年服务总结", "summary"
		for _, r := range tab.rows {
			inputs = append(inputs, r.src)
		}
		return inspectionSample(inputs...)
	}
	s := makeSet("2026 年 1 月 14 日", "服务时间", "2026-01-14")
	visits := inspectServiceEvents(s)
	seen := map[string]int{}
	for _, v := range visits.events {
		if v.ambiguous || v.execution().at.IsZero() {
			continue
		}
		if v.kind == "form" && (!v.days["到场"].clock || v.days["离场"].at.Hour() != 16 || v.days["到场"].at.Minute() != 5) {
			t.Fatal("lost clock or confused the generation date")
		}
		seen[v.kind]++
	}
	if seen["form"] != 1 || seen["summary"] != 1 || seen["report"] != 1 {
		t.Fatalf("wrong joins %v", seen)
	}
	inspectionAssert(t, s, "R-C02", "")
	for _, code := range []string{"R-C02", "R-B03", "timeline"} {
		inspectionAssert(t, makeSet("2025 年 1 月 14 日", "服务时间", "2026-01-14"), code, "fail")
		inspectionAssert(t, makeSet("2026 年 1 月 14 日", "服务时间", "2025-01-14"), code, "fail")
		inspectionAssert(t, makeSet("2026 年 1 月 14 日", "计划服务时间", "2025-01-14"), code, "")
	}
	for _, text := range []string{"2026 年 2 月 30 日", "202 6 年 1 月 1 日", "2026 年 1 月 14 日 25 时 10 分", "2026年1月14日 9 时 61 分", "2026年1月14日 9 时 999 分"} {
		if day, _ := inspectionDateAt(text, nil); !day.at.IsZero() {
			t.Error("invalid date or clock accepted", text)
		}
	}
}
