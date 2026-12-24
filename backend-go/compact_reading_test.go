package main

import (
	"errors"
	"strings"
	"testing"
)

func TestCompactRequiresAllOriginalFiles(t *testing.T) {
	p := M{"id": "test", "standard": "核对全批记录"}
	b := M{"review_version": compactReviewVersion, "points": []M{p}}
	model := M{"context_window": 64000}
	for _, tc := range []struct {
		kind                string
		container, contract bool
	}{
		{"failed", false, false}, {"raw_only", false, false}, {"parsed", false, false}, {"failed", false, true}, {"raw_only", true, false},
	} {
		set := domainSample(factPassage("a", "完整正文", false))
		missing := M{"id": "b", "name": "b.pdf", "parse_status": tc.kind}
		if tc.container {
			missing["name"], missing["snapshot_member_count"] = "b.zip", 1
			merge(set.files[0], M{"archive_name": "b.zip", "archive_path": "a"})
		}
		if tc.contract {
			set.contracts = append(set.contracts, missing)
		} else {
			set.files = append(set.files, missing)
		}
		set.index = buildEvidenceIndex(set, nil)
		got := makeSharedPlan(b, set, model, "").points["test"].direct
		if got != tc.container {
			t.Errorf("unrepresented file %#v: direct=%v", tc, got)
		}
	}
}

func TestCompactIssuesRetainLocalAndModelEvidence(t *testing.T) {
	p := M{"id": "date", "builtin": "timeline"}
	local := finding(p, "fail", "rule", "date_order", "甲日期倒序", "修正甲日期", []M{{"segment_id": "s1", "quote": "倒序"}})
	other := finding(p, "fail", "ai", "", "乙缺末次记录", "补齐乙记录", []M{{"segment_id": "s2", "quote": "缺失"}})
	other["file_checks"] = []M{{"file_id": "b", "verdict": "fail", "reason": "末次记录缺失"}, {"file_id": "foreign", "verdict": "fail", "reason": "越界来源"}}
	other["suggestion_detail"] = "补齐乙记录和原始回执"
	task := &pointReviewPlan{files: []M{{"file_id": "b", "verdict": "pass", "reason": "日期顺序正确"}}}
	plan := &sharedPlan{compact: true, points: map[string]*pointReviewPlan{"date": task}, scope: scopeIndex{files: map[string]*documentScope{"a": {}, "b": {}}}}
	row := combineRuleFinding(other, compactIssues(local, other))
	plan.describe(row, p, M{})
	checks := maps(row["file_checks"])
	if len(checks) != 1 || str(checks[0], "verdict") != "fail" || len(maps(row["citations"])) != 2 ||
		!strings.Contains(str(row, "suggestion"), "补齐乙") || !strings.Contains(str(row, "suggestion"), "甲日期") || !strings.Contains(str(row, "suggestion_detail"), "原始回执") {
		t.Errorf("independent defect or remedy lost: %#v", row)
	}
	twice := combineRuleFinding(row, compactIssues(local, row))
	plan.describe(twice, p, M{})
	if pack(twice) != pack(row) {
		t.Errorf("merging a frozen verdict duplicated or removed evidence: %#v", twice)
	}
	if len(maps(local["citations"])) != 1 || len(maps(other["file_checks"])) != 2 {
		t.Fatal("input modified")
	}
}

func TestCompactConfirmedEmptyControls(t *testing.T) {
	p := factPassage("f", "☐是 □否", false)
	p.start = 8
	p.seg["locator_meta"] = M{"checkboxes": []M{{"state": "unchecked", "offset": 8}, {"state": "unchecked", "offset": 11}}}
	f := &readingFile{file: p.file, batches: []readingBatch{{first: 9, id: "fixed", units: []readingUnit{{source: p, ordinal: 4}}, input: M{"file": "f", "units": []M{{"index": 1, "text": p.text, "checkbox_count": 2}}}}}}
	old := f.batches[0]
	planCompactReading([]*readingFile{f})
	b := f.batches[0]
	body := M{"review_version": compactReviewVersion}
	row := M{"summary": "未作选择", "quote": p.text, "index": 1}
	if _, err := old.readingFact(0, row); err == nil {
		t.Error("legacy receipt changed")
	}
	wire := maps(b.input["units"])[0]
	if num(wire, "verified_unchecked", 0) != 2 || wire["checkbox_count"] != nil || !strings.Contains(b.requestPrompt(), "verified_unchecked") {
		t.Fatal("blanks not bound", wire)
	}
	if num(maps(old.input["units"])[0], "checkbox_count", 0) != 2 {
		t.Error("source row mutated")
	}
	for _, x := range []struct {
		value any
		code  string
	}{{nil, ""}, {"", ""}, {"00", ""}, {false, "reading_selection_missing"}, {"0", "reading_selection_count"}, {"01", "reading_selection_state"}, {"??", "reading_selection_state"}} {
		row["selections"] = x.value
		fact, err := b.readingFact(0, row)
		if x.code != "" {
			var v validationIssue
			if !errors.As(err, &v) || v.code != x.code {
				t.Errorf("unexpected %v err %v", x.value, err)
			}
		} else if err != nil || fact.source.start != 8 || fact.offset != 9 {
			t.Errorf("confirmed blanks rejected: %v", err)
		} else {
			saved := b.receipt([]reviewFact{fact})
			saved["first_unit"] = b.first
			saved["reading_stamp"] = b.readingStamp(saved, body)
			if str(maps(saved["reviews"])[0], "selections") != "00" || b.checkedReading(saved, body) == nil {
				t.Error("lost blank receipt", saved)
			}
		}
	}
	delete(row, "selections")
	for _, k := range []string{"quote", "summary"} {
		r := merge(M{}, row)
		delete(r, k)
		if _, err := b.readingFact(0, r); err == nil {
			t.Error("missing evidence", k)
		}
	}
	for _, change := range []string{"pending", "unknown", "wrong-offset", "mixed", "glyph-conflict", "manual", "missing"} {
		q := p
		q.file = merge(M{}, p.file)
		q.seg = unpack(pack(p.seg))
		meta := object(q.seg["locator_meta"])
		boxes := maps(meta["checkboxes"])
		switch change {
		case "pending":
			meta["checkbox_pending"] = true
		case "unknown":
			boxes[0]["state"] = "unknown"
		case "wrong-offset":
			boxes[0]["offset"] = 9
		case "mixed":
			boxes[0]["state"] = "checked"
			q.text = "☑是 □否"
		case "glyph-conflict":
			q.text = "☑是 □否"
		case "manual":
			q.file["parse_status"] = "parsed_with_warning"
		case "missing":
			meta["checkboxes"] = boxes[:1]
		}
		test := b
		test.units = []readingUnit{{source: q}}
		if confirmedBlanks(q) != 0 || test.selectionCheck(0, row) == nil {
			t.Error("unconfirmed selection accepted", change)
		}
	}
}

func TestCompactMixedLocalAndRemoteOffsets(t *testing.T) {
	set := domainSample(factPassage("f", "第一行", false), factPassage("f", "中间条款", false), factPassage("f", "末行反例", false))
	set.passages[1].seg["locator_type"] = "text_line"
	b := readingBatch{first: 12, id: "stable", input: M{"task": "read"}}
	var rows []M
	for i, p := range set.passages {
		rows = append(rows, M{"index": i + 1, "text": p.text})
		b.units = append(b.units, readingUnit{source: p, ordinal: i})
	}
	b.input["units"] = rows
	f := &readingFile{file: set.files[0], batches: []readingBatch{b}}
	planCompactReading([]*readingFile{f})
	if len(f.batches) != 3 {
		t.Fatal("structure boundary dropped")
	}
	ids := map[string]bool{}
	for i, batch := range f.batches {
		got := localReading(batch, M{"review_version": compactReviewVersion})
		if (got == nil) != (i == 1) || batch.first != 12+i || batch.units[0].ordinal != i || ids[batch.id] || num(maps(batch.input["units"])[0], "index", 0) != 1 || batch.units[0].source.text != set.passages[i].text {
			t.Fatalf("misbound batch %d: %v", i, batch)
		}
		ids[batch.id] = true
	}
}

func TestCompactQuotesIncludeDisputedOriginal(t *testing.T) {
	p := M{"id": "p"}
	for _, tc := range []struct{ text, excerpt, kind string }{
		{"甲方：合格\n乙方：合格", "合格", "repeat"},
		{"履约正常。附注：延误10天", "履约正常", "conflict"},
		{"服务正常。附注：中断10天", "服务正常", "uncertain"},
	} {
		src := factPassage("a", tc.text, false)
		src.start = 17
		r := M{"point_id": "p", "verdict": "pass", "citations": []any{M{"index": 1, "quote": tc.excerpt}}, "reason": "记录正常"}
		f := checkedFinding(p, []passage{src}, false, r, nil, []M{{tc.kind: true}})
		refs := maps(f["citations"])
		if len(refs) != 1 || str(refs[0], "quote") != src.text || num(refs[0], "start", 0) != 17 {
			t.Errorf("ambiguous excerpt %s", pack(f))
		}
		r["citations"] = []any{M{"index": 1, "quote": "虚构原文"}}
		if f = checkedFinding(p, []passage{src}, false, r, nil, []M{{tc.kind: true}}); pointFinished(f) {
			t.Error("invalid quote repaired")
		}
		if tc.kind == "repeat" {
			b := readingBatch{compact: true, units: []readingUnit{{source: src}}}
			fact, err := b.readingFact(0, M{"quote": tc.excerpt, "summary": "合格"})
			if err != nil || fact.source.text != src.text || fact.source.start != 17 {
				t.Error("reader used first occurrence")
			}
		}
	}
	for _, vote := range []string{"pass", "not_applicable"} {
		src := factPassage("a", unknownSelection+"本服务不适用", false)
		r := M{"point_id": "p", "verdict": vote, "citations": []any{float64(1)}, "reason": "不适用"}
		if got := checkedFinding(p, []passage{src}, false, r, nil, []M{{}}); str(got, "diagnostic_code") != "unresolved_selection" {
			t.Errorf("unknown promoted: %s", pack(got))
		}
		src.text = "☐本服务不适用"
		if got := checkedFinding(p, []passage{src}, false, r, nil, []M{{}}); str(got, "verdict") != vote {
			t.Errorf("blank treated as pending: %s", pack(got))
		}
	}
}

func TestCompactLongRepeatedTextReceiptCoversEntireOriginal(t *testing.T) {
	src := factPassage("a", strings.Repeat("乙", 341)+"明细仅巡检一次。"+strings.Repeat("乙", 441), false)
	src.start = 800
	b := readingBatch{compact: true, id: "b", units: []readingUnit{{source: src}}}
	raw := M{"index": 1, "quote": strings.Repeat("乙", 20), "summary": "已阅读明细"}
	fact, err := b.readingFact(0, raw)
	if err != nil {
		t.Fatal(err)
	}
	rec := b.receipt([]reviewFact{fact})
	receipt := maps(rec["reviews"])[0]
	if num(receipt, "start", 0) != 800 || num(receipt, "end", 0) != 800+len([]rune(src.text)) || fact.original.text != src.text {
		t.Error("incomplete source")
	}
	got, ok := b.validate(rec)
	if !ok || got[0].original.text != src.text {
		t.Fatal("repeated quote lost its frozen full source")
	}
}

func TestCompactQuoteKeepsNegationCountsAndPendingOptions(t *testing.T) {
	for _, tc := range []struct {
		body, excerpt, want string
	}{
		{"验收结果 | 不合格", "合格", "partial_source_value"},
		{"整改 | 尚未 完成", "完成", "partial_source_value"},
		{"验收结果 | 不\u00a0合格", "合格", "partial_source_value"},
		{"巡检次数 | 13次", "3次", "partial_source_value"},
		{"日期 | 2026年", "202", "partial_source_value"},
		{"耗时 | 3.45秒", "45秒", "partial_source_value"},
		{"比例 | 99.8%", "99", "partial_source_value"},
		{"差值 | −25", "25", "partial_source_value"},
		{"巡检结果 | 合格", "合格", ""},
		{"设备甲\n☐正常", "设备甲", ""},
		{"设备甲\n【复选框待核】正常", "设备甲", "unresolved_selection"},
	} {
		for _, vote := range []string{"pass", "not_applicable"} {
			src := factPassage("a", tc.body, false)
			if strings.Contains(tc.body, unknownSelection) {
				src.seg["locator_meta"] = M{"checkbox_pending": true, "checkboxes": []M{{"state": "unknown", "offset": 4}}}
			}
			src.start = 15
			r := M{"point_id": "p", "verdict": vote, "citations": []any{M{"index": 1, "quote": tc.excerpt}}, "reason": "引用此行"}
			call := func(e []M) M { return checkedFinding(M{"id": "p"}, []passage{src}, false, r, nil, e) }
			if before := call(nil); str(before, "verdict") != vote || str(maps(before["citations"])[0], "quote") != tc.excerpt {
				t.Fatalf("historical behavior changed %s", tc.body)
			}
			got := call([]M{{"table": M{"id": "T1", "kind": "form"}}})
			refs := maps(got["citations"])
			want := vote
			if tc.want != "" {
				want = "doubt"
			}
			if str(got, "verdict") != want || str(got, "diagnostic_code") != tc.want || len(refs) != 1 || num(refs[0], "start", -1) != 15 || str(refs[0], "quote") != tc.body {
				t.Errorf("%q / %q => %s %s", tc.body, tc.excerpt, str(got, "verdict"), str(got, "diagnostic_code"))
			}
		}
	}
}
