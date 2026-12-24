package main

import (
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"
)

func visitRow(slot, date, record, object string) string {
	return fmt.Sprintf("执行记录编号：%s | 巡检对象编号：%s | %s巡检 | 巡检日期：%s | 到场时间：%s 09:00 | 离场时间：%s 16:00", record, object, slot, date, date, date)
}

func visitSample(a, b, c, d string) evidenceSet {
	return inspectionSample(
		factPassage("验收申请", "验收期：2026-01-01至2026-01-31", false),
		factPassage("巡检报告甲.docx", a, false), factPassage("巡检报告乙.docx", b, false),
		factPassage("系统维护报告", "巡检服务记录评价表\n"+c+"\n巡检服务记录评价表\n"+d, false),
	)
}

func visitFinding(t *testing.T, set evidenceSet, code string) M {
	t.Helper()
	out := inspectBatchEvents(set, true).finding(code, M{"id": "point", "code": code})
	if out == nil {
		return nil
	}
	if len(maps(out["citations"])) == 0 {
		t.Fatal("finding without evidence")
	}
	for _, ref := range maps(out["citations"]) {
		ok := false
		for _, p := range set.passages {
			if ref["snapshot_file_id"] == p.file["id"] && ref["segment_id"] == p.seg["id"] && ref["parse_version_id"] == p.file["parse_version_id"] {
				line := []rune(str(p.seg, "text"))
				i, j := num(ref, "start", -1), num(ref, "end", -1)
				ok = i >= 0 && j > i && j <= len(line) && string(line[i:j]) == ref["quote"]
			}
		}
		if !ok {
			t.Fatalf("unknown citation: %v", ref)
		}
	}
	return out
}

func TestVisitReconcileDoesNotCountReusedExecutionAcrossDates(t *testing.T) {
	a := visitRow("月中", "2026-01-14", "X-100", "机组甲")
	b := visitRow("月末", "2026-01-29", "X-100", "机组甲")
	set := visitSample(a, b, a, b)
	// Preserve the former response exactly when resuming a historical batch.
	inspectionAssert(t, set, "R-A02", "pass")
	if r := visitFinding(t, set, "R-A02"); str(r, "verdict") == "pass" {
		t.Fatal("a copied ID declared on two dates cannot establish two visits")
	}
	if r := visitFinding(t, set, "timeline"); str(r, "verdict") != "fail" {
		t.Fatal("the same execution record has two incompatible dates")
	}
}

func TestVisitReconcileUniqueRecordFindsWrongYearWithoutTitle(t *testing.T) {
	a := visitRow("月中", "2026-01-14", "X-1", "机组甲")
	b := visitRow("月末", "2026-01-29", "X-10", "机组甲")
	set := visitSample(a, b, strings.ReplaceAll(a, "2026", "2025"), b)
	inspectionAssert(t, set, "timeline", "")
	r := visitFinding(t, set, "timeline")
	if str(r, "verdict") != "fail" {
		t.Fatal("a wrong year cannot make a uniquely referenced evaluation invisible")
	}
	files := map[string]bool{}
	for _, ref := range maps(r["citations"]) {
		files[str(ref, "display_filename")] = true
		if strings.Contains(str(ref, "quote"), "X-10") {
			t.Fatal("partial ID matched")
		}
	}
	if !files["巡检报告甲.docx"] || !files["系统维护报告"] || len(files) != 2 {
		t.Fatalf("wrong conflict sources: %v", files)
	}
}

func TestVisitReconcileFileCountAndVisitCount(t *testing.T) {
	a := visitRow("月中", "2026-01-14", "X-1", "机组甲")
	b := visitRow("月末", "2026-01-29", "X-2", "机组甲")
	for _, tc := range []struct{ name, x, y, u, v, verdict, count string }{
		{"independent copies of one template", a, b, a, b, "pass", "2场"},
		{"renamed duplicate", a, a, a, a, "missing", "1场"},
		{"two records in one comparison row", a, b, a, a, "doubt", "1场"},
		{"evaluation without a report", a, a, a, b, "doubt", "1场"},
		{"device mismatch", a, b, a, strings.ReplaceAll(b, "机组甲", "机组乙"), "doubt", "1场"},
		{"same work order used for two executions", a + " | 工单号：WO-1", b + " | 工单号：WO-1", a, b, "doubt", "0场"},
		{"explicit type is a fault recheck", a, b + " | 服务类型：故障复查", a, b + " | 服务类型：故障复查", "missing", "1场"},
		{"postponement is not execution", a, b + " | 延期", a, b, "doubt", "1场"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			set := visitSample(tc.x, tc.y, tc.u, tc.v)
			r := visitFinding(t, set, "R-A02")
			if str(r, "verdict") != tc.verdict || !strings.Contains(str(r, "reason"), "可证实"+tc.count) {
				t.Fatalf("%q: %s %s %s", tc.name, str(r, "verdict"), str(r, "reason"), str(r, "reason_detail"))
			}
			if tc.name == "renamed duplicate" {
				files := map[string]bool{}
				for _, ref := range maps(r["citations"]) {
					files[str(ref, "snapshot_file_id")] = true
				}
				if len(files) != 4 {
					t.Fatal("a duplicate source disappeared")
				}
			}
		})
	}
}

func TestVisitReconcileSingleReportCoversTwoExecutions(t *testing.T) {
	a := visitRow("月中", "2026-01-14", "X-1", "机组甲")
	b := visitRow("月末", "2026-01-29", "X-2", "机组甲")
	set := visitSample(a, b, a, b)
	report := factPassage("巡检报告合订本.docx", a+"\n"+b, false)
	set = inspectionSample(set.passages[0], report, set.passages[3])
	r := visitFinding(t, set, "R-A02")
	if str(r, "verdict") != "doubt" || !strings.Contains(str(r, "reason"), "1份巡检报告可证实2场") || !strings.Contains(str(r, "reason_detail"), "分次交付") {
		t.Fatalf("merged report: %s %s %s", str(r, "verdict"), str(r, "reason"), str(r, "reason_detail"))
	}
}

func TestVisitReconcileNoSilentPass(t *testing.T) {
	a := visitRow("月中", "2026-01-14", "X-1", "机组甲")
	b := visitRow("月末", "2026-01-29", "X-2", "机组甲")
	for _, tc := range []struct{ name, extra, body string }{
		{"unidentified document", "巡检报告新版本", "巡检日期：2026-01-29"},
		{"unnamed execution", "未命名", "实际巡检日期：2026-01-29"},
		{"unmatched evaluation", "巡检服务记录评价表", "巡检日期：2026-01-29"},
		{"approval is not evidence of execution", "会议纪要", "月末巡检延期，待审批"},
		{"aggregate claim is not execution", "半年总结", "本期共完成巡检三次。"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			set := visitSample(a, b, a, b)
			set = inspectionSample(append(set.passages, factPassage(tc.extra, tc.body, false))...)
			if r := visitFinding(t, set, "R-A02"); r != nil {
				t.Fatal("requires semantic review")
			}
		})
	}
	if r := visitFinding(t, inspectionSample(inspectionMonths(1, true)...), "R-A02"); r != nil {
		t.Fatal("names and dates alone cannot prove separate visits")
	}
	set := visitSample(a, b, a, b)
	set.files[3]["sha256"] = "same"
	set.files[2]["sha256"] = "same"
	if r := visitFinding(t, set, "R-A02"); str(r, "verdict") == "pass" {
		t.Fatal("a renamed copy cannot confirm itself")
	}
	set = visitSample(a, b, a, b)
	set.files[1]["warnings"] = []string{"需复核"}
	if r := visitFinding(t, set, "R-A02"); r != nil {
		t.Fatal("ignored a material requiring manual review")
	}
}

func TestVisitReconcilePhysicalColumns(t *testing.T) {
	build := func(missing bool) evidenceSet {
		records := [][]string{
			{"执行记录编号", "巡检对象编号", "场次", "巡检日期", "备注"},
			{"X-1", "机组甲", "月中", "2026-01-14", ""},
			{"X-2", "机组甲", "月末", "2026-01-29", ""},
		}
		form := sampleGrid(t, records...)
		form.file["name"], form.file["id"] = "巡检服务记录评价表", "forms"
		if missing {
			records[2] = []string{"X-2", "", "月末", "2026-01-29", "机组甲"}
		}
		report := sampleGrid(t, records...)
		report.file["name"], report.file["id"] = "巡检报告合订本", "reports"
		items := []passage{factPassage("验收申请", "验收期：2026-01-01至2026-01-31", false)}
		for _, grid := range []*nativeTable{report, form} {
			for _, row := range grid.rows {
				items = append(items, row.src)
			}
		}
		return inspectionSample(items...)
	}
	for i, tc := range []string{"2场", "1场"} {
		r := visitFinding(t, build(i == 1), "R-A02")
		if !strings.Contains(str(r, "reason"), "可证实"+tc) {
			t.Fatalf("sparse column %d: %s %s", i, str(r, "reason"), str(r, "reason_detail"))
		}
	}
}

func TestVisitReconcileHalfYearWithOrphanEvaluation(t *testing.T) {
	all := []passage{factPassage("验收申请", "验收期：2026-01-01至2026-06-30", false)}
	var forms []string
	start := dateValue("2026-01-01")
	for i := 0; i < 12; i++ {
		when := start.AddDate(0, i/2, 13+14*(i%2))
		line := visitRow([]string{"月中", "月末"}[i%2], when.Format("2006-01-02"), fmt.Sprintf("EP-%02d", i+1), "机组甲")
		forms = append(forms, "巡检服务记录评价表\n"+line)
		if i != 5 {
			all = append(all, factPassage(fmt.Sprintf("巡检报告%d", i+1), line, false))
		}
	}
	all = append(all, factPassage("系统维护报告", strings.Join(forms, "\n"), false))
	set := inspectionSample(all...)
	r := visitFinding(t, set, "R-A02")
	if str(r, "verdict") != "doubt" || !strings.Contains(str(r, "reason"), "11份巡检报告可证实11场") ||
		!strings.Contains(str(r, "reason_detail"), "2026年03月可证实1场，待核1条") ||
		!strings.Contains(str(r, "reason_detail"), "EP-06，评价未找到独立报告") ||
		!strings.Contains(str(r, "reason_detail"), "2026年06月可证实2场") {
		t.Fatalf("a count alone cannot identify the missing record: %v %v", r["reason"], r["reason_detail"])
	}
	withException := inspectionSample(append(all, factPassage("会议纪要", "原定3月巡检延期至4月，待审批。", false))...)
	if r := visitFinding(t, withException, "R-A02"); r != nil {
		t.Fatal("a deferral requires clarification, not an automatic cross-month credit")
	}
}

func TestVisitReconcileDirectAliasAndNoTransitiveJoin(t *testing.T) {
	a := visitRow("月中", "2026-01-14", "X-1", "机组甲")
	b := visitRow("月末", "2026-01-29", "X-2", "机组甲")
	wa := strings.Replace(a, "执行记录编号：X-1", "工单号：W-1", 1)
	wb := strings.Replace(b, "执行记录编号：X-2", "工单号：W-2", 1)
	set := visitSample(a+" | 工单号：W-1", b+" | 工单号：W-2", wa, wb)
	if r := visitFinding(t, set, "R-A02"); str(r, "verdict") != "pass" {
		t.Fatalf("two direct aliases: %v", r["reason_detail"])
	}
	// A service order mentioned on two originals cannot bridge them.
	set = visitSample(a+" | 工单号：W-1", b+" | 工单号：W-1", wa, wb)
	if r := visitFinding(t, set, "R-A02"); str(r, "verdict") == "pass" {
		t.Fatal("ambiguous work-order aliases were joined")
	}
	set = visitSample(a, b, a, strings.ReplaceAll(b, "16:00", "15:00"))
	if r := visitFinding(t, set, "R-A02"); str(r, "verdict") != "doubt" {
		t.Fatal("conflicting departure clocks accepted")
	}
	if r := visitFinding(t, set, "timeline"); str(r, "verdict") != "fail" {
		t.Fatal("conflicting departure clocks hidden")
	}
	if r := visitFinding(t, inspectionSample(set.passages[:3]...), "R-A02"); str(r, "verdict") == "pass" {
		t.Fatal("another batch's evaluations leaked")
	}
}

func TestVisitReconcileRequiresExplicitContractTerms(t *testing.T) {
	a := visitRow("月中", "2026-01-14", "X-1", "机组甲")
	b := visitRow("月末", "2026-01-29", "X-2", "机组甲")
	base := visitSample(a, b, a, b)
	variant := factPassage("合同", "合同期限：2026-01-01至2026-12-31\n本项目调整为每月巡检三次。", true)
	if r := visitFinding(t, inspectionSample(append(base.passages, variant)...), "R-A02"); r != nil {
		t.Fatal("variant contract overridden")
	}
	contract := factPassage("合同", "合同期限：2026-01-01至2026-12-31\n每月月中、月末各巡检一次，提交巡检报告及巡检服务记录评价表。", true)
	missing := visitSample(a, a, a, a)
	r := visitFinding(t, inspectionSample(append(missing.passages, contract)...), "R-C01")
	if str(r, "verdict") != "missing" {
		t.Fatal("fixed cadence was not checked against the approved contract")
	}
	mentions := false
	for _, ref := range maps(r["citations"]) {
		mentions = mentions || str(ref, "snapshot_file_id") == "合同" && strings.Contains(str(ref, "quote"), "月末")
	}
	if !mentions {
		t.Fatal("no cadence citation")
	}
}

func TestVisitReconcileUnnumberedEvidenceAndSlotBoundaries(t *testing.T) {
	plain := func(slot, day string) string {
		return strings.TrimPrefix(visitRow(slot, day, "NONE", "机组甲"), "执行记录编号：NONE | ")
	}
	a, b := plain("月中", "2026-01-14"), plain("月末", "2026-01-29")
	refs := func(a, b string) evidenceSet {
		return visitSample(a, b, "报告名称：巡检报告甲.docx\n"+a, "报告名称：巡检报告乙.docx\n"+b)
	}
	if r := visitFinding(t, refs(a, b), "R-A02"); str(r, "verdict") != "pass" {
		t.Fatalf("explicit links and independent clocks not recognized: %v", r["reason_detail"])
	}
	if r := visitFinding(t, visitSample(a, b, a, b), "R-A02"); r != nil {
		t.Fatal("the same template and clocks alone cannot prove a link")
	}
	if r := visitFinding(t, refs(strings.Replace(a, "月中巡检", "巡检", 1), b), "R-A02"); str(r, "verdict") == "pass" {
		t.Fatal("a date was turned into a claimed slot")
	}
}

func TestVisitReconcileConflictingSlotsAndSubjects(t *testing.T) {
	a := visitRow("月中", "2026-01-14", "X-1", "机组甲")
	b := visitRow("月末", "2026-01-29", "X-2", "机组乙")
	if r := visitFinding(t, visitSample(a, b, a, b), "R-A02"); r != nil {
		t.Fatal("two separate service objects were pooled")
	}
	b = strings.ReplaceAll(b, "机组乙", "机组甲")
	// Another report referring to the second execution cannot stand in
	// for the first one's separate delivery.
	set := visitSample(a+"\n"+b, b, a, b)
	if r := visitFinding(t, set, "R-A02"); str(r, "verdict") != "doubt" || !strings.Contains(str(r, "reason_detail"), "分次交付") {
		t.Fatalf("an extra file masked the merged report: %v", r["reason_detail"])
	}
	set = visitSample(a, b, strings.ReplaceAll(a, "2026-01", "2026-02"), b)
	for _, rows := range [][]passage{set.passages, {set.passages[3], set.passages[2], set.passages[1], set.passages[0]}} {
		withConflict := inspectionSample(rows...)
		if r := visitFinding(t, withConflict, "R-A02"); r != nil {
			t.Fatal("disputed months were assigned in file order")
		}
		if r := visitFinding(t, withConflict, "timeline"); str(r, "verdict") != "fail" {
			t.Fatal("input order erased date conflict")
		}
	}
}

func TestVisitReconcileCheckboxInventory(t *testing.T) {
	for _, tc := range []struct{ symbols, states, expected string }{
		{"☑正常 ❑异常", "10", "pass"},
		{"❒正常 [✓]异常", "01", "pass"},
		{"❑正常 ❒异常", "00", ""},
		{"❑正常 ❒异常", "10", ""},
		{"❑正常 [✓]异常", "?1", ""},
	} {
		rows := inspectionMetricSamples("")
		p := factPassage(str(rows[1].file, "name"), strings.Replace(rows[1].text, "IO状态：正常", "IO状态："+tc.symbols, 1), false)
		var boxes []M
		for i, m := range selectionMark.FindAllStringIndex(p.text, -1) {
			boxes = append(boxes, M{"offset": utf8.RuneCountInString(p.text[:m[0]]), "state": map[byte]string{'0': "unchecked", '1': "checked", '?': "unknown"}[tc.states[i]]})
		}
		p.seg["locator_meta"] = M{"checkboxes": boxes}
		rows[1] = p
		set := inspectionSample(rows...)
		inspectionAssert(t, set, "R-B01", "")
		r := visitFinding(t, set, "R-B01")
		if str(r, "verdict") != tc.expected {
			t.Fatalf("glyphs %s: got %q, want %q", tc.symbols, str(r, "verdict"), tc.expected)
		}
	}
}

func TestVisitOrderClaimsFromEverySource(t *testing.T) {
	a := visitRow("月中", "2026-01-14", "X-1", "机组甲")
	b := visitRow("月末", "2026-01-29", "X-2", "机组甲")
	const work = " | 工单号：WO-1"
	base := visitSample(a, b, a, b)
	for _, tc := range []struct {
		name string
		set  evidenceSet
	}{
		{"form only", visitSample(a, b, a+work, b+work)},
		{"report and form", visitSample(a+work, b, a, b+work)},
		{"summary only", inspectionSample(append(base.passages, factPassage("半年总结", a+work+"\n"+b+work, false))...)},
		{"ambiguous report", visitSample(a+work, b+work+" | 待审批", a, b)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := visitFinding(t, tc.set, "R-A02")
			if str(r, "verdict") != "doubt" || !strings.Contains(str(r, "reason_detail"), "同一工单") || !strings.Contains(str(r, "reason"), "可证实0场") {
				t.Fatalf("asymmetric work-order verification: %v %v", r["reason"], r["reason_detail"])
			}
		})
	}
	// A different service using the same work order cannot bind inspections.
	items := visitSample(a+work, b, a, b).passages
	other := factPassage("故障复查巡检报告", b+work+" | 服务类型：故障复查", false)
	if r := visitFinding(t, inspectionSample(append(items, other)...), "R-A02"); str(r, "verdict") != "pass" {
		t.Fatalf("different event type: %v", r["reason_detail"])
	}
	// A form cannot create a positive alias for a report without that record.
	only := strings.Replace(a, "执行记录编号：X-1", "工单号：WO-1", 1)
	if r := visitFinding(t, visitSample(only, b, a+work, b), "R-A02"); str(r, "verdict") == "pass" {
		t.Fatal("positive alias inferred from evaluation")
	}
}

func TestVisitDuplicateSourcesCannotConcealFacts(t *testing.T) {
	a := visitRow("月中", "2026-01-14", "X-1", "机组甲") + " | 异常项数：1"
	for _, tc := range []struct{ name, form, code, phrase string }{
		{"wrong year", strings.ReplaceAll(a, "2026", "2025"), "timeline", "执行日期"},
		{"wrong count", strings.Replace(a, "异常项数：1", "异常项数：2", 1), "R-B03", "异常项数"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			set := inspectionSample(factPassage("巡检报告原件", a, false), factPassage("巡检报告重交", a, false), factPassage("巡检评价表", tc.form, false))
			inspectionAssert(t, set, tc.code, "")
			r := visitFinding(t, set, tc.code)
			if str(r, "verdict") != "fail" || !strings.Contains(str(r, "reason"), tc.phrase) {
				t.Fatalf("duplicate concealed %s: %v", tc.name, r["reason"])
			}
			files := map[string]bool{}
			for _, ref := range maps(r["citations"]) {
				files[str(ref, "snapshot_file_id")] = true
			}
			if len(files) != 3 {
				t.Fatalf("copy or evaluation not cited: %v", files)
			}
		})
	}
}

func TestVisitIndependentEvaluationInEitherOrder(t *testing.T) {
	a := visitRow("月中", "2026-01-14", "X-1", "机组甲")
	b := visitRow("月末", "2026-01-29", "X-2", "机组甲")
	items := visitSample(a, b, a, b).passages
	copy := factPassage("巡检报告复制", a, false)
	copy.file["sha256"], items[3].file["sha256"] = "same", "same"
	for _, rows := range [][]passage{{items[0], items[1], copy, items[2], items[3]}, {items[0], copy, items[1], items[2], items[3]}} {
		r := visitFinding(t, inspectionSample(rows...), "R-A02")
		if str(r, "verdict") != "doubt" || !strings.Contains(str(r, "reason_detail"), "独立对应") {
			t.Fatalf("copied hash was order-dependent: %v", r["reason_detail"])
		}
	}
}

func TestVisitIntervalsAndSummaryAreChecked(t *testing.T) {
	a := visitRow("月中", "2026-01-14", "X-1", "机组甲")
	b := visitRow("月末", "2026-01-29", "X-2", "机组甲")
	diff := strings.Replace(b, "离场时间：2026-01-29 16:00", "离场日期：2026-01-30", 1)
	if r := visitFinding(t, visitSample(a, b, a, diff), "R-A02"); str(r, "verdict") != "doubt" {
		t.Fatal("conflicting date-only departure cleared")
	}
	same := strings.Replace(b, "离场时间：2026-01-29 16:00", "离场日期：2026-01-29", 1)
	if r := visitFinding(t, visitSample(a, b, a, same), "R-A02"); str(r, "verdict") != "pass" {
		t.Fatal("date-only departure was treated as midnight")
	}
	base := visitSample(a, b, a, b)
	for _, summary := range []string{diff, strings.Replace(b, "月末", "月中", 1), b + " | 本月共巡检3次"} {
		set := inspectionSample(append(base.passages, factPassage("半年总结", summary, false))...)
		if r := visitFinding(t, set, "R-A02"); str(r, "verdict") == "pass" {
			t.Errorf("summary conflict ignored: %s", summary)
		}
	}
}

func TestVisitMixedExecutionAndOrderRows(t *testing.T) {
	a := visitRow("月中", "2026-01-14", "X-1", "机组甲")
	b := strings.NewReplacer("执行记录编号：X-1", "工单号：WO-2", "09:00", "17:00", "16:00", "19:00").Replace(a)
	for _, pair := range [][2]string{{a, b}, {b, a}} {
		set := inspectionSample(factPassage("巡检报告合订本", pair[0]+"\n"+pair[1], false))
		e := inspectBatchEvents(set, true)
		if len(e.ledger.groups) != 2 {
			t.Fatalf("merged different record and order rows: %d", len(e.ledger.groups))
		}
	}
}

func TestVisitNoConsensusByGuessingACopy(t *testing.T) {
	a := visitRow("月中", "2026-01-14", "X-1", "机组甲") + " | 异常项数：1"
	report := factPassage("巡检报告甲", a, false)
	for _, tc := range []struct{ name, copy, form, code string }{
		{"count missing on one copy", strings.Replace(a, " | 异常项数：1", "", 1), strings.Replace(a, "异常项数：1", "异常项数：2", 1), "R-B03"},
		{"different objects", strings.Replace(a, "机组甲", "机组乙", 1), strings.ReplaceAll(a, "2026", "2025"), "timeline"},
		{"ambiguous origin", a + " | 已延期", strings.ReplaceAll(a, "2026", "2025"), "timeline"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			copy := factPassage("巡检报告乙", tc.copy, false)
			form := factPassage("巡检评价表", tc.form, false)
			for _, pair := range [][2]passage{{report, copy}, {copy, report}} {
				if r := visitFinding(t, inspectionSample(pair[0], pair[1], form), tc.code); r != nil {
					t.Fatalf("chose one of multiple inconsistent versions: %v", r["reason"])
				}
			}
		})
	}
	// The evaluation is a byte-for-byte copy of another report in this
	// group, even though it names the first report.
	copy := factPassage("巡检报告重交", a, false)
	form := factPassage("巡检评价表", "报告名称：巡检报告甲\n"+strings.ReplaceAll(a, "2026", "2025"), false)
	copy.file["sha256"], form.file["sha256"] = "shared", "shared"
	if r := visitFinding(t, inspectionSample(report, copy, form), "timeline"); r != nil {
		t.Fatalf("a duplicate source corroborated its other copy: %v", r["reason"])
	}
}

func TestVisitReconcileThreeFileOrderAliasBridgeAndConflict(t *testing.T) {
	// Bug #2 regression: File A (report) has only work=WO-1, File B (form) binds
	// work=WO-1 + record=X-1, File C (summary) has record=X-1 with a conflicting date.
	// Populating orders across report/form/summary joins all 3 into 记录/X-1 so the
	// cross-file conflict is detected and escalated (never silent pass).
	a := visitRow("月中", "2026-01-14", "X-1", "机组甲")
	b := visitRow("月末", "2026-01-29", "X-2", "机组甲")
	reportA := strings.Replace(a, "执行记录编号：X-1", "工单号：WO-1", 1)
	formB := a + " | 工单号：WO-1"
	summaryC := strings.ReplaceAll(a, "2026-01-14", "2025-01-14")
	set := inspectionSample(
		factPassage("验收申请", "验收期：2026-01-01至2026-01-31", false),
		factPassage("巡检报告甲.docx", reportA, false),
		factPassage("巡检报告乙.docx", b, false),
		factPassage("系统维护报告", "巡检服务记录评价表\n"+formB+"\n巡检服务记录评价表\n"+b, false),
		factPassage("巡检汇总报告.docx", summaryC, false),
	)
	e := inspectBatchEvents(set, true)
	if len(e.ledger.groups) != 2 {
		t.Fatalf("expected 3 files bridged into 2 visit groups (X-1 and X-2), got %d", len(e.ledger.groups))
	}
	if r := visitFinding(t, set, "timeline"); str(r, "verdict") != "fail" {
		t.Fatalf("expected timeline conflict across 3-file WO-1->X-1 bridge, got %v", r)
	}
	// Conflicting alias between form (WO-1->X-1) and summary (WO-1->X-2) must escalate to doubt.
	conflictSet := inspectionSample(
		factPassage("验收申请", "验收期：2026-01-01至2026-01-31", false),
		factPassage("巡检报告甲.docx", reportA, false),
		factPassage("巡检报告乙.docx", b, false),
		factPassage("系统维护报告", "巡检服务记录评价表\n"+formB+"\n巡检服务记录评价表\n"+b, false),
		factPassage("巡检汇总报告.docx", b+" | 工单号：WO-1", false),
	)
	if r := visitFinding(t, conflictSet, "R-A02"); str(r, "verdict") != "doubt" || !strings.Contains(str(r, "reason_detail"), "同一工单") {
		t.Fatalf("conflicting form/summary alias must escalate to doubt: %v", r)
	}
}

func TestVisitReconcileUnnumberedFormWithClockJoinsCandidate(t *testing.T) {
	// Bug #4 regression: an unnumbered form carrying subject + 到场 + 离场 clocks
	// without literal 报告名称 should join candidate matching instead of setting
	// l.unresolved=true and aborting visitFrequency for the whole batch.
	a := visitRow("月中", "2026-01-14", "X-1", "机组甲")
	b := visitRow("月末", "2026-01-29", "X-2", "机组甲")
	unnumberedB := strings.TrimPrefix(b, "执行记录编号：X-2 | ")
	set := visitSample(a, b, a, unnumberedB)
	e := inspectBatchEvents(set, true)
	if e.ledger.unresolved {
		t.Fatal("unnumbered form with subject+arrival+departure clocks should not set unresolved")
	}
	r := visitFinding(t, set, "R-A02")
	if r == nil {
		t.Fatal("visitFrequency aborted instead of reporting confirmed visit + held candidate")
	}
	if str(r, "verdict") != "doubt" || !strings.Contains(str(r, "reason"), "可证实1场") || !strings.Contains(str(r, "reason_detail"), "到离场时段候选匹配") {
		t.Fatalf("unexpected R-A02 for unnumbered clock form: verdict=%s reason=%s detail=%s", str(r, "verdict"), str(r, "reason"), str(r, "reason_detail"))
	}
}

func TestVisitBoundMultiVisitReportDoesNotOverwriteEarlierVisits(t *testing.T) {
	// Bug #8 regression: a multi-visit bound report file containing 3 visits must
	// not overwrite visits 1 and 2 in compareEvents' reports lookup.
	v1 := visitRow("月中", "2026-01-14", "X-1", "机组甲") + " | 异常项数：1"
	v2 := visitRow("月末", "2026-01-29", "X-2", "机组甲") + " | 异常项数：0"
	v3 := visitRow("月中", "2026-02-14", "X-3", "机组甲") + " | 异常项数：0"
	bound := factPassage("巡检报告合订本.docx", v1+"\n"+v2+"\n"+v3, false)
	// Form explicitly references bound report and contradicts visit 1 (earliest visit,
	// which would have been overwritten by visit 3 under reports[fid] = v).
	wrongV1Form := factPassage("巡检评价表.docx",
		"报告名称：巡检报告合订本.docx\n"+strings.Replace(v1, "异常项数：1", "异常项数：3", 1),
		false,
	)
	set := inspectionSample(bound, wrongV1Form)
	e := inspectBatchEvents(set, true)
	if len(e.reportsByFile[str(bound.file, "id")]) != 3 {
		t.Fatalf("expected 3 visits retained for bound report, got %d", len(e.reportsByFile[str(bound.file, "id")]))
	}
	if r := visitFinding(t, set, "R-B03"); str(r, "verdict") != "fail" || !strings.Contains(str(r, "reason"), "异常项数") {
		t.Fatalf("earlier visit 1 metric conflict in bound report was lost: %v", r)
	}

	// Also verify legacy (reconcile=false) lookup via visitReport with multiple report events per file.
	legacy := &serviceEvents{
		reportsByFile: map[string][]*inspectionEvent{},
		results:       map[string][]inspectionResult{},
		checks:        map[string][]M{},
	}
	r1 := &inspectionEvent{file: M{"id": "F1"}, kind: "report", identity: visitIdentity{record: "X-1", subject: "巡检对象编号：机组甲"}}
	r2 := &inspectionEvent{file: M{"id": "F1"}, kind: "report", identity: visitIdentity{record: "X-2", subject: "巡检对象编号：机组甲"}}
	r3 := &inspectionEvent{file: M{"id": "F1"}, kind: "report", identity: visitIdentity{record: "X-3", subject: "巡检对象编号：机组甲"}}
	legacy.reportsByFile["F1"] = []*inspectionEvent{r1, r2, r3}
	q1 := &inspectionEvent{file: M{"id": "F2"}, kind: "form", report: "F1", identity: visitIdentity{record: "X-1", subject: "巡检对象编号：机组甲"}}
	q2 := &inspectionEvent{file: M{"id": "F2"}, kind: "form", report: "F1", identity: visitIdentity{record: "X-2", subject: "巡检对象编号：机组甲"}}
	if got := legacy.visitReport(q1, map[string]*inspectionEvent{"F1": r3}); got != r1 {
		t.Fatalf("visitReport returned wrong visit for X-1: got %+v, want r1", got)
	}
	if got := legacy.visitReport(q2, map[string]*inspectionEvent{"F1": r3}); got != r2 {
		t.Fatalf("visitReport returned wrong visit for X-2: got %+v, want r2", got)
	}
}
