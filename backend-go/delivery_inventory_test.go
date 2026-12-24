package main

import (
	"strings"
	"testing"
)

func checkDelivery(t *testing.T, set evidenceSet, code, want string) M {
	t.Helper()
	d := inspectDeliveries(set)
	r := d.finding(code, M{"id": "p", "code": code})
	if str(r, "verdict") != want || want == "" && r != nil {
		t.Fatalf("%s want %q got %q (%s)", code, want, str(r, "verdict"), str(r, "reason"))
	}
	if r == nil {
		return nil
	}
	if str(r, "method") != "rule" || str(r, "point_id") != "p" || len(maps(r["citations"])) == 0 || d.finding(code, M{"id": "q", "requires_contract_basis": true}) != nil {
		t.Fatal("unbound or unsupported result")
	}
	for _, ref := range maps(r["citations"]) {
		found := false
		for _, p := range set.passages {
			if p.file["id"] != ref["snapshot_file_id"] || p.seg["id"] != ref["segment_id"] {
				continue
			}
			raw := []rune(p.text)
			a, z := num(ref, "start", -1), num(ref, "end", -1)
			if p.contract || a < 0 || z > len(raw) || a >= z || string(raw[a:z]) != ref["quote"] {
				t.Fatal("invalid source role or offset")
			}
			found = true
		}
		if !found {
			t.Fatal("unknown source")
		}
	}
	return r
}

func TestDeliveryInventoryFiveAndEmbedded(t *testing.T) {
	docs := []passage{
		factPassage("a", "验收申请书\n申请单位：合成单位\n申请日期：2026-07-01", false),
		factPassage("b", "上半年服务总结报告\n服务期间：2026年1月至6月\n巡检次数：12次", false),
		factPassage("维护报告", "附件一：服务商评分表\n服务商名称：合成单位\n实际得分：98分\n附件二：验收报告\n验收内容：巡检服务\n验收结论：符合约定", false),
		factPassage("c", "验收会议纪要\n会议时间：2026年7月1日\n会议决议：提交会签", false),
	}
	r := checkDelivery(t, inspectionSample(docs...), "R-A01", "pass")
	if len(maps(r["citations"])) != 15 || len(maps(r["file_checks"])) != 4 {
		t.Fatal("missing embedded evidence or duplicate file")
	}
	for _, text := range []string{"会议纪要", "参见验收会议纪要\n会议时间：2026-07-01\n会议内容：提交会签", "会议纪要\n会议时间：2026年7月1日\n会议内容：待填写", "会议纪要\n会议时间：2026年7月1日\n会议内容：____"} {
		other := append([]passage(nil), docs...)
		other[3] = factPassage("会议纪要.pdf", text, false)
		checkDelivery(t, inspectionSample(other...), "R-A01", "")
	}
	other := append([]passage(nil), docs...)
	other[3].contract = true
	checkDelivery(t, inspectionSample(other...), "R-A01", "")
	sample := append([]passage(nil), docs...)
	sample[3] = factPassage("模板.txt", docs[3].text, false)
	checkDelivery(t, inspectionSample(sample...), "R-A01", "")
	grid := sampleGrid(t, []string{"评分项目", "实际得分"}, []string{"合成项目", "8"})
	grid.file["name"] = "维护报告"
	grid.annotate(tableMapping{Kind: "score", Headers: []int{1}}, map[int][]M{2: {{"cell": "R2C2", "actual": "8"}}})
	head := factPassage("test", "附件一：服务商评分表", false)
	report := factPassage("test", "附件二：验收报告\n验收内容：巡检服务\n验收结论：符合约定", false)
	withGrid := inspectionSample(docs[0], docs[1], head, grid.rows[0].src, grid.rows[1].src, report, docs[3])
	checkDelivery(t, withGrid, "R-A01", "pass")
	delete(tableContext(grid.rows[1].src), "scores")
	checkDelivery(t, withGrid, "R-A01", "")
	incomplete := inspectionSample(docs...)
	incomplete.reviewFacts = []reviewFact{{summary: ""}}
	checkDelivery(t, incomplete, "R-A01", "")
}

func TestDeliveryInventoryMissingRequiresDeclaration(t *testing.T) {
	for _, test := range []struct{ code, text, want string }{
		{"R-A01", "本期交付物清单：验收申请表，状态：未提交", "missing"},
		{"completeness", "本期交付物清单：验收申请表，状态：未提交", "missing"},
		{"R-A01", "本期交付清单：维护报告，状态：未提交", ""},
		{"R-A03", "本期培训教材：未提交", "missing"},
		{"R-A03", "本期未提交培训教材。", "missing"},
		{"R-A03", "以下为示例\n本期未提交培训教材。", ""},
		{"R-A03", "本期未提交培训教材的，请补齐。", ""},
		{"R-A03", "本期未发生现场保障。\n本期现场保障评价表：未提供", ""},
		{"R-A03", "本期实际完成现场保障1次。\n本期现场保障评价表：未提供", "missing"},
		{"R-A03", "本次实际完成现场保障1次。\n本期现场保障评价表：未提供", ""},
		{"R-A04", "安装手册\n文档日期：2026-06-30", ""},
		{"R-A04", "本半年度安装手册：未更新", "fail"},
		{"R-A04", "本次应急预案：未交付", "missing"},
		{"R-A06", "以上内容请参考附件1《验收说明.pdf》。", ""},
		{"R-A06", "本期承诺交付附件1：《验收说明.pdf》", ""},
		{"R-A06", "本期承诺交付附件1：《验收说明.pdf》，状态：未提交", "missing"},
		{"R-A06", "本期承诺交付附件1：《验收说明.pdf》\n本期实交目录：验收说明.pdf，状态：未提交", "missing"},
		{"R-A06", "本期承诺交付附件1：《验收说明.pdf》，状态：未提交\n附件一：验收说明\n内容：合订的验收说明", ""},
		{"R-A04", "上期安装手册：未交付", ""},
		{"R-A04", "本次安装手册：☐未交付 ☑已提交", ""},
		{"completeness", "本期应交材料：评分表，状态：未提供\n本期实交目录：评分表，状态：已交付", ""},
	} {
		t.Run(test.code+test.text, func(t *testing.T) {
			set := inspectionSample(factPassage("合成", "📌 合成清单\n"+test.text, false))
			r := checkDelivery(t, set, test.code, test.want)
			if test.want != "" {
				if len(maps(r["file_checks"])) != 1 {
					t.Fatal("missing verified file check")
				}
				set.files[0]["warnings"] = []string{"原件待复核"}
				checkDelivery(t, set, test.code, "")
			}
		})
	}
	attachment := factPassage("清单", "本期承诺交付附件1：《附件说明.pdf》，状态：未提交", false)
	member := factPassage("附件说明.pdf", "合成示例", false)
	member.file["archive_path"] = "文档/附件说明.pdf"
	member.file["archive_name"] = "材料.zip"
	set := inspectionSample(attachment, member)
	set.files = append(set.files, M{"id": "z", "name": "材料.zip", "parse_status": "raw_only"})
	checkDelivery(t, set, "R-A06", "")
}

func TestDeliveryInventoryCrossList(t *testing.T) {
	const period = "验收期间：2026-01-01至2026-06-30\n"
	item := func(name, detail string) passage {
		return factPassage(name, period+"本期"+name+"：服务手册，"+detail+"，状态：已提交", false)
	}
	a := item("半年服务总结交付明细", "数量：2份，版本：V1.0")
	for _, tc := range []struct{ detail, want string }{
		{"数量：2份，版本：v1.0", ""},
		{"数量：02份，版本：V1.0", ""},
		{"数量：2本，版本：V1.0", ""},
		{"数量：1套，版本：V1.0", ""},
		{"数量：1份，版本：V1.0", "交付数量"},
		{"数量：2份，版本：V2.0", "版本号"},
	} {
		want := ""
		if tc.want != "" {
			want = "fail"
		}
		r := checkDelivery(t, inspectionSample(a, item("用户确认单附件", tc.detail)), "R-D04", want)
		if want != "" && (!strings.Contains(str(r, "reason"), tc.want) || len(maps(r["citations"])) != 4) {
			t.Fatal("lost side of conflict")
		}
	}
	b := factPassage("实交目录", period+"本期实交目录：服务手册，状态：未提交", false)
	duplicate := item("半年服务总结交付明细", "数量：1份，版本：V2.0")
	checkDelivery(t, inspectionSample(a, duplicate, b), "R-D04", "")
	otherScope := factPassage("另一目录", period+"本次实交目录：服务手册，状态：未提交", false)
	checkDelivery(t, inspectionSample(a, otherScope), "R-D04", "")
	checkDelivery(t, inspectionSample(a, b), "R-D04", "fail")
	checkDelivery(t, inspectionSample(a, b), "completeness", "")
	b.contract = true
	checkDelivery(t, inspectionSample(a, b), "R-D04", "")
}

func TestDeliveryInventorySparseGrid(t *testing.T) {
	grid := sampleGrid(t, []string{"本期实交目录"}, []string{"版本", "序号", "交付物名称", "实交数量", "交付状态"}, []string{"V2.0", "", "服务手册", "2份", "已交付"})
	const period = "验收期间：2026-01-01至2026-06-30"
	list := factPassage("用户确认单", period+"\n本期用户确认单附件：服务手册，数量：2份，版本：V1.0，状态：已提交", false)
	set := inspectionSample(list, factPassage("test", period, false), grid.rows[0].src, grid.rows[1].src, grid.rows[2].src)
	r := checkDelivery(t, set, "R-D04", "fail")
	if len(maps(r["citations"])) != 6 {
		t.Fatal("table title, header or actual row missing")
	}
	maps(object(object(grid.rows[2].src.seg["locator_meta"])["table"])["cells"])[0]["formula_pending"] = true
	checkDelivery(t, set, "R-D04", "")
}

func TestDeliveryRegisterExceptionAndRemarks(t *testing.T) {
	for _, remark := range []string{"本期免交", "按需提供", "另附说明", "不适用", "有条件免交，待核", "改交电子版"} {
		t.Run(remark, func(t *testing.T) {
			grid := sampleGrid(t, []string{"本期实交目录"}, []string{"交付物名称", "交付状态", "备注"}, []string{"应急预案", "未交付", remark})
			set := inspectionSample(grid.rows[0].src, grid.rows[1].src, grid.rows[2].src)
			checkDelivery(t, set, "R-A04", "")
			checkDelivery(t, set, "completeness", "")
		})
	}
}

func TestDeliveryRegisterDifferentPeriods(t *testing.T) {
	const first = "验收期间：2026-01-01至2026-06-30\n"
	const second = "验收期间：2026-07-01至2026-12-31\n"
	for _, tc := range []struct{ label, left, right, want string }{
		{"different", first, second, ""},
		{"multiple", first, second + first, ""},
		{"oneMissing", first, "", ""},
		{"bothMissing", "", "", ""},
		{"invalid", first, "验收期间：2026-02-30至2026-06-30\n", ""},
		{"bothVague", "验收期间：上半年\n", "验收期间：上半年\n", ""},
		{"same", first, "验收期间：2026年1月1日至2026年6月30日\n", "fail"},
	} {
		t.Run(tc.label, func(t *testing.T) {
			left := factPassage("a", tc.left+"本期服务清单：服务手册，数量：2份，状态：已提交", false)
			right := factPassage("b", tc.right+"本期实交目录：服务手册，数量：1份，状态：已提交", false)
			r := checkDelivery(t, inspectionSample(left, right), "R-D04", tc.want)
			if tc.want != "" && len(maps(r["citations"])) != 4 {
				t.Fatal("period or list citation missing")
			}
		})
	}
}

func TestDeliveryMixedManualResultsKeepBothOrders(t *testing.T) {
	missing := "本期安装手册：未交付"
	late := "本半年度应急预案：未更新"
	for _, sameFile := range []bool{true, false} {
		var first string
		for _, swapped := range []bool{false, true} {
			items := []passage{factPassage("甲", missing, false), factPassage("乙", late, false)}
			if swapped {
				items[0], items[1] = items[1], items[0]
			}
			if sameFile {
				items = []passage{factPassage("甲", items[0].text+"\n"+items[1].text, false)}
			}
			r := checkDelivery(t, inspectionSample(items...), "R-A04", "fail")
			refs, files := maps(r["citations"]), maps(r["file_checks"])
			if len(refs) != 2 || str(refs[0], "quote") != late || str(refs[1], "quote") != missing ||
				!strings.Contains(str(r, "reason"), "未更新") || !strings.Contains(str(r, "reason_detail"), "安装手册") ||
				!strings.Contains(str(r, "suggestion_detail"), "补充原件") {
				t.Fatal("missing independent evidence or action")
			}
			if len(files) != len(items) || str(files[0], "verdict") != "fail" || !strings.Contains(pack(files), "安装手册") || !strings.Contains(pack(files), "应急预案") {
				t.Fatal("lost file-level issue")
			}
			decision := pack(pick(r, "verdict", "diagnostic_code", "reason", "reason_detail", "suggestion", "suggestion_detail", "file_checks"))
			if first != "" && first != decision {
				t.Fatal("file order changed verdict or details")
			}
			first = decision
		}
	}
}
