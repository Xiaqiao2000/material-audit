package main

import (
	"strings"
	"testing"
)

const servicePeriod = "2026-01-01至2026-02-28"

func sampleActual(file, title, count string) passage {
	return factPassage(file, title+"\n统计期间："+servicePeriod+"\n服务对象：系统-01\n服务项目：培训\n实际发生次数："+count+"次", false)
}

func serviceEvidence(t *testing.T, set evidenceSet, code, want string) M {
	t.Helper()
	facts := inspectServiceFacts(set)
	r := facts.finding(code, M{"id": "test", "code": code})
	if want == "" {
		if r != nil || len(facts.fileChecks(code)) > 0 {
			t.Fatalf("%s unexpected verdict %v", code, r)
		}
		return nil
	}
	if str(r, "verdict") != "doubt" || str(r, "method") != "rule" || str(r, "diagnostic_code") != want {
		t.Fatalf("%s lost doubt %v", code, r)
	}
	for _, ref := range maps(r["citations"]) {
		found := false
		for _, p := range set.passages {
			if ref["snapshot_file_id"] != p.file["id"] || ref["parse_version_id"] != p.file["parse_version_id"] || ref["segment_id"] != p.seg["id"] {
				continue
			}
			text := []rune(str(p.seg, "text"))
			a, b := num(ref, "start", -1), num(ref, "end", -1)
			found = a >= 0 && a < b && b <= len(text) && str(ref, "quote") == string(text[a:b])
		}
		if !found {
			t.Fatal("citation lost its position", ref)
		}
	}
	return r
}

func TestServiceFactsSharedComparison(t *testing.T) {
	summary := sampleActual("甲", "半年服务总结", "0")
	register := sampleActual("乙", "本期服务清单", "2")
	set := inspectionSample(register, summary)
	for _, code := range []string{"contradiction", "R-D01", "R-B07"} {
		r := serviceEvidence(t, set, code, "service_count_conflict")
		refs := maps(r["citations"])
		if len(refs) != 10 || str(refs[4], "quote") != "实际发生次数：0次" || str(refs[9], "quote") != "实际发生次数：2次" ||
			len(maps(r["file_checks"])) != 0 || !strings.Contains(str(r, "reason"), "0次、2次") {
			t.Fatal("lost evidence or assigned blame")
		}
	}
	serviceEvidence(t, set, "R-A05", "")
	facts := inspectServiceFacts(set)
	if facts.finding("R-D01", M{"basis_scope": "project_contract"}) != nil || facts.finding("R-B07", M{"requires_contract_basis": true}) != nil {
		t.Fatal("replaced a contract review")
	}
	set.reviewFacts = []reviewFact{{summary: "已核"}, {summary: ""}}
	serviceEvidence(t, set, "R-D01", "")
}

func TestServiceFactsFrozenSelection(t *testing.T) {
	set := domainSample(sampleActual("甲", "半年服务总结", "0"), sampleActual("乙", "服务清单", "2"))
	set.index = buildEvidenceIndex(set, nil)
	points := []M{syntheticDomain(t, "contradiction"), syntheticDomain(t, "R-D01")}
	freezeReviewGroups(points)
	body := M{"review_version": sharedReviewVersion, "points": points}
	plan := makeSharedPlan(body, set, M{}, "")
	if len(plan.points) != len(points) || plan.points["test-R-B07"] != nil {
		t.Fatal("unselected rule activated")
	}
	for _, p := range points {
		row := plan.points[str(p, "id")].local
		if str(row, "verdict") != "doubt" || row["point_id"] != p["id"] || len(maps(row["citations"])) != 10 {
			t.Fatal("lost frozen point or proof")
		}
	}
	set.reviewFacts[1].summary = ""
	plan = makeSharedPlan(body, set, M{}, "")
	for _, p := range points {
		id := str(p, "id")
		if !plan.blocked[id] || plan.points[id].local != nil {
			t.Fatal("unread input reused")
		}
	}
}

func TestServiceFactsNotComparable(t *testing.T) {
	for _, tc := range [][2]string{
		{servicePeriod, "2026-03-01至2026-04-30"}, {servicePeriod, "2026-01-01至2026-02-30"}, {servicePeriod, "本期"}, {servicePeriod, "2026-02-28至2026-01-01"},
		{"2次", "2场"}, {"2次", "2"}, {"2次", "2人次"}, {"2次", "2次/月"}, {"2次", "2/3次"}, {"2次", "2%"}, {"2次", "未记载"}, {"2次", "-"}, {"2次", "约2次"}, {"2次", "未实施"}, {"2次", "已延期"}, {"2次", "0次"},
		{"系统-01", "系统-02"}, {"系统-01", "系统01"}, {"系统-01", "系统-01（简称甲）"}, {"系统-01", "甲及乙"}, {"培训", "技术培训"}, {"培训", "培训、保障"},
		{"实际发生次数", "计划发生次数"}, {"实际发生次数", "实际完成次数"}, {"实际发生次数", "承诺次数"}, {"实际发生次数", "待办次数"},
		{"服务清单", "服务清单模板"}, {"服务清单", "举例：服务清单"}, {"服务清单", "半年服务总结"}, {"服务清单", "已作废\n服务清单"},
		{"2次", "2次\n备注：仅举例"}, {"2次", "2次\n服务项目：应急演练\n实际发生次数：2次"}, {"2次", "2次\n本期未开展"}, {"2次", "2次\n调整至下期"},
	} {
		t.Run(tc[1], func(t *testing.T) {
			a := sampleActual("甲", "半年服务总结", "0")
			b := sampleActual("乙", "服务清单", "2")
			b = factPassage("乙", strings.Replace(b.text, tc[0], tc[1], 1), false)
			for _, code := range []string{"contradiction", "R-D01", "R-B07"} {
				serviceEvidence(t, inspectionSample(a, b), code, "")
			}
		})
	}
	for _, mode := range []string{"copy", "contract", "template", "example", "unknown", "pending", "ambiguous", "changed", "manual"} {
		t.Run(mode, func(t *testing.T) {
			a, b := sampleActual("甲", "服务总结", "0"), sampleActual("乙", "服务清单", "2")
			var extra []passage
			switch mode {
			case "copy":
				a.file["sha256"], b.file["sha256"] = "same", "same"
			case "contract":
				b.contract = true
			case "template":
				a.file["name"] = "模板-服务总结"
			case "example":
				b.file["name"] = "服务清单举例"
			case "unknown":
				a = factPassage("甲", strings.Replace(a.text, "系统-01", "未指定", 1), false)
				b = factPassage("乙", strings.Replace(b.text, "系统-01", "未指定", 1), false)
			case "pending":
				b.seg["locator_meta"] = M{"checkbox_pending": true}
			case "ambiguous":
				extra = append(extra, sampleActual("丙", "服务清单", "3"))
			case "changed":
				a.seg["text"] = "更新后的原文"
			case "manual":
				a.file["parse_status"] = "parsed_with_warning"
			}
			serviceEvidence(t, inspectionSample(append([]passage{a, b}, extra...)...), "R-D01", "")
		})
	}
}

func TestServiceFactsPeriodTotals(t *testing.T) {
	for _, mode := range []string{"mismatch", "correct", "gap", "overlap", "repeat", "mixed", "subject", "partial", "title-pending", "formula", "percent", "sparse", "notes", "plan", "denominator", "subtotal", "different-unit"} {
		t.Run(mode, func(t *testing.T) {
			rows := [][]string{{"半年服务总结"}, {"统计期间", "服务对象", "服务项目", "实际发生次数（次）"}, {"2026-01-01至2026-01-31", "系统-01", "培训", "2"}, {"2026-02-01至2026-02-28", "系统-01", "培训", "3"}, {"合计", "", "", "7"}}
			switch mode {
			case "correct":
				rows[4][3] = "5"
			case "gap":
				rows[3][0] = "2026-02-02至2026-02-28"
			case "overlap":
				rows[3][0] = "2026-01-31至2026-02-28"
			case "repeat":
				rows[3][0] = rows[2][0]
			case "mixed":
				rows[3][2] = "技术培训"
			case "subject":
				rows[3][1] = "系统-02"
			case "partial":
				rows = rows[:4]
			case "sparse":
				rows[3][2] = ""
			case "notes":
				rows[1] = append(rows[1], "备注")
				rows[4] = append(rows[4], "仅示例")
			case "plan":
				rows[1][3] = "计划次数（次）"
			case "denominator":
				rows[2][3] = "2/3"
			case "subtotal":
				rows[4][0] = "小计"
			case "different-unit":
				rows[2][3] = "2人次"
			}
			grid := sampleGrid(t, rows...)
			if mode == "title-pending" {
				table := object(object(grid.rows[0].src.seg["locator_meta"])["table"])
				maps(table["cells"])[0]["formula_pending"] = true
			}
			if mode == "formula" || mode == "percent" {
				table := object(object(grid.rows[3].src.seg["locator_meta"])["table"])
				flagName := map[string]string{"formula": "formula_pending", "percent": "percent"}[mode]
				maps(table["cells"])[3][flagName] = true
			}
			var items []passage
			for _, row := range grid.rows {
				items = append(items, row.src)
			}
			set := inspectionSample(items...)
			want := ""
			if mode == "mismatch" {
				want = "service_count_total"
			}
			r := serviceEvidence(t, set, "R-B07", want)
			if want != "" && (len(maps(r["citations"])) != 5 || len(maps(r["file_checks"])) != 1 || !strings.Contains(str(r, "reason"), "5次")) {
				t.Fatal("lost total evidence")
			}
			serviceEvidence(t, set, "R-D01", "")
			serviceEvidence(t, set, "contradiction", "")
			if mode == "correct" {
				set = inspectionSample(append(items, sampleActual("甲", "服务清单", "4"))...)
				serviceEvidence(t, set, "R-B07", "service_count_conflict")
			}
		})
	}
}
