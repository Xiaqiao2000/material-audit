package main

import (
	"testing"
)

func TestModelInventoryIdentifiesZipMemberSource(t *testing.T) {
	items := inventory([]M{
		{"name": "验收包.zip", "parse_status": "raw_only"},
		{"name": "签到表.txt", "archive_name": "验收包.zip", "archive_path": "培训/签到表.txt", "parse_status": "parsed"},
	})
	if str(items[0], "parse_status") != "raw_only" || str(items[1], "archive_name") != "验收包.zip" ||
		str(items[1], "archive_path") != "培训/签到表.txt" || str(items[1], "parse_status") != "parsed" {
		t.Fatalf("model inventory lost archive provenance: %v", items)
	}
}

func TestUnreadableContractAndPurposeSuggestions(t *testing.T) {
	set := evidenceSet{contracts: []M{{"id": "raw"}}, passages: []passage{factPassage("交付", "完成项目验收。", false)}}
	res := ruleFinding(M{"requires_contract_basis": true}, set)
	if str(res, "diagnostic_code") != "contract_unreadable" {
		t.Fatalf("unreadable contract should require more evidence: %v", res)
	}
	for _, tc := range [][3]string{{"合同附件.docx", "", "supplement"}, {"归档.txt", "归档.txt 会议纪要：记录项目讨论", "meeting_minutes"}, {"交付说明.txt", "交付说明.txt 项目中引用了另一份会议纪要", "delivery"}} {
		if got := suggestPurpose(tc[0], tc[1]); got != tc[2] {
			t.Errorf("%s: got %s, want %s", tc[0], got, tc[2])
		}
	}
	if suggestPurpose("采购项目.pdf", "采购项目.pdf 软件系统维护服务合同\n合同号：TEST-10") != "contract" ||
		suggestPurpose("情况说明.pdf", "情况说明.pdf 本期工作参照采购合同\n已完成巡检") != "delivery" {
		t.Fatal("a scan title and a reference to another contract need different suggestions")
	}
}

func factPassage(file, text string, contract bool) passage {
	return passage{file: M{"id": file, "name": file, "parse_version_id": "v1"}, seg: M{"id": "s1", "text": text, "locator_type": "text_line"}, text: text, contract: contract}
}

func TestContractDatesAreOnlyReference(t *testing.T) {
	badDates := "开始日期：2026-12-30，结束日期：2026-12-02。"
	set := evidenceSet{passages: []passage{factPassage("合同", badDates, true), factPassage("总结", "工作已完成。", false)}}
	point := M{"builtin": "timeline"}
	if result := ruleFinding(point, set); result != nil {
		t.Fatalf("contract alone produced a delivery finding: %v", result)
	}
	set.passages = append(set.passages, factPassage("交付", badDates, false))
	if result := ruleFinding(point, set); str(result, "diagnostic_code") != "date_order" {
		t.Fatalf("missing delivery finding: %v", result)
	}
}

func TestBatchTitleUsesTheSourceArchive(t *testing.T) {
	files := []M{{"name": "本期验收.zip", "parse_status": "raw_only"}, {"name": "月报", "archive_name": "本期验收.zip"}, {"name": "补充记录"}}
	count, archives := deliverySources(files)
	if count != 2 || len(archives) != 1 || batchTitle(files) != "验收审核 · 本期验收" {
		t.Fatalf("wrong delivery batch: %d files, %v archives", count, archives)
	}
}
func TestExplicitContractAndConflictingEvidence(t *testing.T) {
	a := factPassage("合同", "合同排除系统：Billing。指定交付文件名：签收表.docx。", true)
	b := factPassage("总结", "实际巡检系统：Billing。统计截至：2026-11-01 工单号：A-22 工单状态：已关闭", false)
	c := factPassage("台账", "统计截至：2026-11-01 工单号：A-22 工单状态：未关闭", false)
	set := evidenceSet{passages: []passage{a, b, c}, files: []M{b.file, c.file}, contracts: []M{a.file}}
	for _, tc := range []struct {
		kind, code string
		refs       int
	}{{"completeness", "required_filename_missing", 1}, {"contradiction", "conflicting_ticket_status", 2}, {"scope", "excluded_system", 2}} {
		t.Run(tc.kind, func(t *testing.T) {
			res := exactChecks(M{"builtin": tc.kind}, set)
			if str(res, "diagnostic_code") != tc.code || len(maps(res["citations"])) != tc.refs {
				t.Fatalf("unexpected finding: %#v", res)
			}
		})
	}
	c.text = "统计截至：2026-11-02 工单号：A-22 工单状态：未关闭"
	set.passages[2] = c
	if exactChecks(M{"builtin": "contradiction"}, set) != nil {
		t.Fatal("status change on a different date is not a contradiction")
	}
}
func TestCitationUsesRuneOffsetInOriginalSegment(t *testing.T) {
	p := factPassage("文档", "识别✅出现两次", false)
	p.start = 850
	c, ok := citation(p, "✅出现")
	if !ok || num(c, "start", 0) != 852 || num(c, "end", 0) != 855 {
		t.Fatalf("bad citation: %#v", c)
	}
	if _, ok = citation(p, "不存在"); ok {
		t.Fatal("unsupported quote accepted")
	}
}

func TestZeroPaddedAugustAndSeptemberDates(t *testing.T) {
	for _, day := range []string{"2026-08-09", "2026-09-08", "2026-11-08"} {
		if got := dateValue(day).Format("2006-01-02"); got != day {
			t.Errorf("dateValue(%q) = %s", day, got)
		}
	}
	if !dateValue("2026-02-30").IsZero() {
		t.Fatal("invalid calendar date accepted")
	}
}

func TestTimelinePairsInSameParagraph(t *testing.T) {
	for _, tc := range []struct{ name, text, want string }{
		{"two valid periods newest first", "二月服务：开始日期：2026-02-01，结束日期：2026-02-28；一月服务：开始日期：2026-01-01，结束日期：2026-01-31。", ""},
		{"second period replaces an unpaired start", "计划开始日期：2026-03-01，实际开始日期：2026-02-01，实际结束日期：2026-02-28。", ""},
		{"invalid second period only", "一月服务：开始日期：2026-01-01，结束日期：2026-01-31；二月服务：开始日期：2026-02-28，结束日期：2026-02-01。", "开始日期：2026-02-28，结束日期：2026-02-01"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v := factPassage("服务记录", tc.text, false)
			got := ruleFinding(M{"builtin": "timeline"}, evidenceSet{passages: []passage{v}})
			if tc.want == "" {
				if got != nil {
					t.Fatalf("expected no deterministic finding, got %s", str(got, "reason"))
				}
				return
			}
			refs := maps(got["citations"])
			if str(got, "diagnostic_code") != "date_order" || len(refs) != 1 || str(refs[0], "quote") != tc.want {
				t.Errorf("expected date_order with only the affected range, got %v", got)
			}
		})
	}
}
