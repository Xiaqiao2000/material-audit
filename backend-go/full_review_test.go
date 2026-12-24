package main

import (
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"
)

func testReadingSet(texts ...string) evidenceSet {
	file := M{"id": "example", "parse_version_id": "parse-v1", "name": "合成记录.txt", "parse_status": "parsed"}
	set := evidenceSet{files: []M{file}}
	for i, text := range texts {
		seg := M{"id": fmt.Sprint(i), "text": text}
		for offset := 0; offset < utf8.RuneCountInString(text); offset += 750 {
			set.passages = append(set.passages, passage{file: file, seg: seg, start: offset})
		}
	}
	return set
}

func TestReadingEachShortSegmentRequiresItsOwnReceipt(t *testing.T) {
	files := planReading(testReadingSet("首次记录正常", "尾部发生异常"), baseModel())
	batch := files[0].batches[0]
	onlyHead := M{"index": 1, "summary": "正常", "quote": "记录正常"}
	tail := M{"index": 2, "summary": "异常", "quote": "发生异常"}
	for _, rows := range [][]M{{onlyHead}, {onlyHead, onlyHead}, {onlyHead, {"index": 2, "summary": "正常", "quote": "记录正常"}}, {onlyHead, {"index": 2, "summary": "　", "quote": "异常"}}, {onlyHead, tail, tail}} {
		if _, ok := batch.validate(M{"batch_id": batch.id, "reviews": rows}); ok {
			t.Fatal("missing, duplicate or mismatched segment accepted")
		}
	}
	if _, ok := batch.validate(M{"batch_id": "other", "reviews": []M{onlyHead, tail}}); ok {
		t.Fatal("unrelated snapshot accepted")
	}
	if facts, ok := batch.validate(M{"batch_id": batch.id, "reviews": []M{tail, onlyHead}}); !ok || facts[1].source.start != 2 || str(facts[1].source.seg, "id") != "1" {
		t.Fatal("references not restored in original order")
	}
	files[0].accept(batch)
	if str(readingCoverage(files, true), "state") != "complete" {
		t.Fatal("validated segments missing")
	}
}

func TestReadingLongSegmentNeedsAllParts(t *testing.T) {
	text := strings.Repeat("数值保持一致。", 1000) + "尾部送达。"
	files := planReading(testReadingSet("开头", text, "尾行"), baseModel())
	file := files[0]
	if len(file.batches) < 2 {
		t.Fatal("expected multiple batches")
	}
	for _, batch := range file.batches[:len(file.batches)-1] {
		file.accept(batch)
	}
	state := readingCoverage(files, true)
	if str(state, "state") != "incomplete" || num(state, "reviewed_segments", -1) != 1 {
		t.Fatal("split paragraph counted before all its pieces were verified")
	}
	var raw strings.Builder
	for _, b := range file.batches {
		for _, r := range maps(b.input["units"]) {
			raw.WriteString(str(r, "text"))
		}
	}
	if !strings.Contains(raw.String(), text) {
		t.Fatal("truncated or duplicated source text")
	}
	file.accept(file.batches[len(file.batches)-1])
	if got := readingCoverage(files, true); str(got, "state") != "complete" || num(got, "reviewed_segments", -1) != 3 {
		t.Fatal("long paragraph not counted exactly once")
	}
}

func TestReadingShortSummaryComparedWithTail(t *testing.T) {
	summary := reviewFact{summary: "总结", source: passage{file: M{"id": "short"}, text: "共计两次"}}
	facts := []reviewFact{summary}
	for i := 0; i < 24; i++ {
		facts = append(facts, reviewFact{summary: fmt.Sprint(i), source: passage{file: M{"id": "long"}, text: "明细记录"}})
	}
	groups := factWindows(facts, 600, 100)
	if len(groups) < 2 {
		t.Fatal("expected several point comparisons")
	}
	seen := 0
	for _, group := range groups {
		anchors := 0
		for _, f := range group {
			if f.summary == "总结" {
				anchors++
				continue
			}
			if f.summary != fmt.Sprint(seen) {
				t.Fatal("lost or repeated detail")
			}
			seen++
		}
		if anchors != 1 {
			t.Fatal("summary missing in later comparison")
		}
	}
	if seen != 24 {
		t.Fatal("missing tail")
	}
}

func TestReadingZipAndManualCoverage(t *testing.T) {
	set := testReadingSet("交付记录")
	f := set.files[0]
	f["archive_name"], f["archive_path"] = "原包.zip", "目录/合成记录.txt"
	parent := M{"id": "zip", "parse_status": "raw_only", "name": "原包.zip"}
	set.files = append(set.files, parent)
	files := planReading(set, baseModel())
	if len(files) != 1 {
		t.Fatal("legacy archive double counted")
	}
	files[0].accept(files[0].batches[0])
	if str(readingCoverage(files, true), "state") != "complete" {
		t.Fatal("verified member incomplete")
	}
	f["warnings"] = []string{"待人工复核"}
	if str(readingCoverage(files, true), "state") != "incomplete" {
		t.Fatal("parse warnings ignored")
	}
	parent["snapshot_member_count"] = 0
	files = planReading(set, baseModel())
	if len(files) != 2 || str(maps(readingCoverage(files, true)["files"])[1], "status") != "manual" {
		t.Fatal("unreadable archive silently skipped")
	}
}

func TestReadingReceiptsStayInSnapshot(t *testing.T) {
	seg := M{"id": "seg"}
	page := M{"items": []M{seg}}
	checks := M{
		"a": M{"file_id": "target", "reviews": []M{{"segment_id": "seg", "start": 800, "end": 805, "quote": "末段"}, {"segment_id": "seg", "start": 0, "end": 800, "quote": "首段"}}},
		"b": M{"file_id": "other", "reviews": []M{{"segment_id": "seg", "start": 100, "quote": "不可见"}}},
	}
	addReadingReceipts(page, M{"text_checks": checks}, "target")
	parts := maps(seg["review_parts"])
	if len(parts) != 2 || str(parts[0], "quote") != "首段" || str(parts[1], "quote") != "末段" {
		t.Fatal("wrong file or offsets")
	}
}

func TestReadingCombinedFindingsRetainLaterEvidence(t *testing.T) {
	ref1, ref2 := M{"snapshot_file_id": "a", "segment_id": "1"}, M{"snapshot_file_id": "b", "segment_id": "2"}
	first := M{"verdict": "pass", "reason": "前段依据", "citations": []M{ref1}}
	tail := M{"verdict": "fail", "reason": "末次不符", "reason_detail": "尾部异常", "suggestion": "复核末次", "citations": []M{ref2, ref1}}
	v := combinePointReviews(M{"id": "p"}, []M{first, tail})
	if str(v, "verdict") != "doubt" || !strings.Contains(str(v, "reason_detail"), "尾部异常") || !strings.Contains(str(v, "suggestion_detail"), "复核末次") || len(maps(v["citations"])) != 2 {
		t.Fatal("conflicting tail evidence lost")
	}
	tail["verdict"] = "pass"
	v = combinePointReviews(M{"id": "p"}, []M{first, tail})
	if str(v, "verdict") != "pass" || !strings.Contains(str(v, "reason_detail"), "末次不符") {
		t.Fatal("second finding missing")
	}
}

func TestReadingRetryCannotHideOtherIncompletePoints(t *testing.T) {
	data := M{"retry_base": M{"points": []M{{"id": "1"}, {"id": "2"}}, "results": []M{{"point_id": "2", "verdict": "incomplete"}}}, "results": []M{{"point_id": "1", "verdict": "pass"}}}
	if !retryHasOutstandingPoints(data) {
		t.Fatal("pending sibling hidden")
	}
	data["results"] = append(maps(data["results"]), M{"point_id": "2", "verdict": "doubt"})
	if retryHasOutstandingPoints(data) {
		t.Fatal("completed sibling still outstanding")
	}
}

func TestReadingTinyWindowDoesNotQueueRequests(t *testing.T) {
	files := planReading(testReadingSet("开头", "末段"), M{"context_window": 256, "max_tokens": 255})
	c := readingCoverage(files, true)
	if len(files[0].batches) != 0 || !strings.Contains(files[0].message, "上下文不足") || num(c, "total_segments", -1) != 2 || num(c, "reviewed_segments", -1) != 0 || str(c, "state") != "incomplete" {
		t.Fatal("unusable context sent requests or reported completion")
	}
}

func TestReadingFactWindowsRespectBudgetAndPreferSummary(t *testing.T) {
	makeFact := func(id string, n int) reviewFact {
		return reviewFact{summary: strings.Repeat("x", n), source: passage{file: M{"id": id, "name": id + ".txt"}, text: "引文"}}
	}
	// Each window holds 1,024 estimated bytes. Shared facts must leave
	// enough space even for the largest single remaining fact.
	large := makeFact("详表", 180)
	large.source.seg = M{"locator_label": strings.Repeat("a", 550)}
	small := makeFact("附件", 5)
	groups := factWindows([]reviewFact{small, large}, 512, 100)
	if len(groups) != 2 || len(groups[0]) != 1 || len(groups[1]) != 1 {
		t.Fatal("shared entry overfilled window")
	}
	large.source.seg["locator_label"] = strings.Repeat("a", 1024)
	if factWindows([]reviewFact{large}, 512, 100) != nil {
		t.Fatal("single oversized entry accepted")
	}
	summary := makeFact("上半年服务总结报告", 40)
	facts := []reviewFact{small, summary}
	for i := 0; i < 20; i++ {
		facts = append(facts, makeFact("台账", 60))
	}
	groups = factWindows(facts, 512, 100)
	if len(groups) < 2 {
		t.Fatal("missing windows")
	}
	for _, g := range groups {
		found := false
		for _, f := range g {
			if f.summary == summary.summary {
				found = true
			}
		}
		if !found {
			t.Fatal("smaller appendix displaced service summary")
		}
	}
}
