package main

import (
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"
)

func groupReadingModel() M {
	return M{"context_window": 65536, "max_tokens": 32768, "timeout_sec": 180, "model_id": "fixture"}
}

func groupedRows(n int, kind string) evidenceSet {
	set := testReadingSet(strings.Split(strings.Repeat("行", n), "")...)
	for i, p := range set.passages {
		p.seg["locator_type"] = kind
		p.seg["locator_label"] = fmt.Sprintf("位置 %d", i+1)
	}
	return set
}

func TestGroupReadingCompleteSmallTables(t *testing.T) {
	model := groupReadingModel()
	set := groupedRows(46, "docx_paragraph")
	set.passages[26].seg["text"] = "一、检查记录"
	// The first ten-row table has no semantic mapping yet. Do not split
	// it at the old 40-unit boundary or the new 32-unit limit.
	for i := 27; i < 37; i++ {
		set.passages[i].seg["locator_meta"] = M{"table": M{"id": "word:2", "row": i - 26}}
	}
	for i := 38; i < 46; i++ {
		set.passages[i].seg["_table_context"] = M{"id": "word:5", "row": i - 37, "headers": []string{"R1C1=异常"}}
	}
	files := planReading(set, model)
	fitGroupReading(files, nil, model)
	batches := files[0].batches
	if len(batches) != 2 || len(batches[0].units) != 26 || len(batches[1].units) != 20 {
		t.Fatal("short preceding heading and contiguous table were separated")
	}
	rows := maps(batches[1].input["units"])
	if str(rows[0], "text") != "一、检查记录" || rows[1]["table"] != nil || !strings.Contains(batches[1].prompt(), tableInstructions) {
		t.Fatal("missing context or invented mapping")
	}
	for i, row := range rows[12:] {
		if pack(row["table"]) != pack(set.passages[38+i].seg["_table_context"]) {
			t.Fatal("table metadata changed during regrouping")
		}
	}
}

func TestGroupReadingAdjacentPagesAndReceipts(t *testing.T) {
	model := groupReadingModel()
	set := testReadingSet("🗂 ☑已检查 ☐未检查", strings.Repeat("甲", 8200)+"尾")
	set.files[0]["name"] = "记录.docx"
	set.files[0]["checkbox_review"] = M{"version": 1, "checked": 1, "unchecked": 1, "unknown": 0}
	set.passages[0].seg["locator_meta"] = M{"checkboxes": []M{{"offset": 2, "state": "checked"}, {"offset": 7, "state": "unchecked"}}}
	for _, p := range set.passages {
		p.seg["locator_type"] = "docx_paragraph"
	}
	contract := M{"id": "contract", "name": "合同.pdf", "parse_version_id": "v1", "parse_status": "parsed"}
	contract["checkbox_review"] = M{"version": 1, "checked": 0, "unchecked": 0, "unknown": 0}
	set.contracts = []M{contract}
	for i, kind := range []string{"pdf_page", "ocr_page", "vlm_page", "pdf_page"} {
		text := strings.Repeat("约", 1500) + fmt.Sprint(i)
		label := fmt.Sprintf("第 %d 页", i+1)
		seg := M{"id": fmt.Sprint(i), "text": text, "locator_type": kind, "locator_label": label, "locator_meta": M{"page": i + 1}}
		set.passages = append(set.passages, passage{file: contract, contract: true, seg: seg})
	}
	files := planReading(set, model)
	fitGroupReading(files, nil, model)
	if len(files) != 2 || len(files[0].batches) != 2 || len(files[1].batches) != 2 || len(files[1].batches[0].units) != 6 {
		t.Fatal("adjacent whole pages not grouped within one file")
	}
	next := 0
	for _, f := range files {
		var seen []string
		for _, b := range f.batches {
			rows := maps(b.input["units"])
			if b.first != next || len(b.units) != len(rows) || flag(object(b.input["file"]), "contract") != f.contract {
				t.Fatal("batch offset, role or payload is wrong")
			}
			var replies []M
			body := 0
			for j, u := range b.units {
				src, row := u.source, rows[j]
				if u.ordinal == len(seen) {
					seen = append(seen, "")
				}
				if src.start != utf8.RuneCountInString(seen[u.ordinal]) || str(src.file, "id") != str(f.file, "id") ||
					num(row, "index", 0) != j+1 || num(row, "start", 0) != src.start || str(row, "text") != src.text || str(row, "position") != str(src.seg, "locator_label") {
					t.Fatal("source gap, overlap or row mismatch")
				}
				seen[u.ordinal] += src.text
				body += utf8.RuneCountInString(src.text)
				quote := []rune(src.text)
				replies = append(replies, M{"index": j + 1, "summary": "核对记录", "quote": string(quote[:min(20, len(quote))]), "selections": selectionSequence(src)})
			}
			result := M{"batch_id": b.id, "reviews": replies}
			facts, ok := b.validate(result)
			if !ok || body > 5000 || facts[len(facts)-1].offset != next+len(rows)-1 {
				t.Fatal("valid receipt, budget or fact offset mismatch")
			}
			if next == 0 {
				if num(rows[0], "checkbox_count", 0) != 2 || str(replies[0], "selections") != "10" {
					t.Fatal("checkbox receipt omitted")
				}
				replies[0]["selections"] = "01"
				if _, ok := b.validate(result); ok {
					t.Fatal("inverted selections accepted")
				}
			}
			if _, ok := b.validate(M{"batch_id": b.id, "reviews": replies[1:]}); ok {
				t.Fatal("missing unit accepted")
			}
			next += len(rows)
			f.accept(b)
		}
		var expected []string
		for _, p := range set.passages {
			if p.start == 0 && str(p.file, "id") == str(f.file, "id") {
				expected = append(expected, str(p.seg, "text"))
			}
		}
		if pack(seen) != pack(expected) {
			t.Fatal("ordered originals changed")
		}
	}
	if str(readingCoverage(files, true), "state") != "complete" {
		t.Fatal("incomplete after every verified receipt", readingCoverage(files, true))
	}
	delete(contract, "checkbox_review")
	if str(readingCoverage(files, true), "state") != "incomplete" {
		t.Fatal("grouping bypassed legacy PDF selection verification")
	}
}

func TestGroupReadingPlanDoesNotDependOnCache(t *testing.T) {
	model := groupReadingModel()
	set := groupedRows(80, "ppt_slide")
	for i, p := range set.passages {
		p.seg["locator_meta"] = M{"slide": i/10 + 1}
	}
	legacy := planReading(set, model)
	old := legacy[0].batches[0]
	fitReadingBatches(legacy, nil)
	planned := planReading(set, model)
	fitGroupReading(planned, nil, model)
	groups := planned[0].batches
	if len(groups) != 3 || len(groups[0].units) != 30 || len(groups[1].units) != 30 || len(groups[2].units) != 20 || len(legacy[0].batches) != 6 {
		t.Fatal("short rows should take three batches instead of six without breaking slides")
	}
	cache := M{}
	for _, b := range []readingBatch{old, groups[1]} {
		var rows []M
		for j := range b.units {
			rows = append(rows, M{"index": j + 1, "summary": "核对", "quote": "行"})
		}
		cache[b.id] = M{"batch_id": b.id, "reviews": rows}
	}
	cache[groups[2].id] = M{"batch_id": groups[2].id, "reviews": []M{}}
	resumed := planReading(set, model)
	fitGroupReading(resumed, unpack(pack(cache)), model)
	if len(resumed[0].batches) != len(groups) {
		t.Fatal("cached boundary changed plan")
	}
	for i, b := range resumed[0].batches {
		if b.id != groups[i].id || pack(b.input) != pack(groups[i].input) {
			t.Fatal("unstable batch identity")
		}
		if _, ok := b.validate(object(cache[b.id])); ok != (i == 1) {
			t.Fatal("incorrect receipt reuse")
		}
	}
	set.files[0]["parse_version_id"] = "v2"
	changed := planReading(set, model)
	fitGroupReading(changed, cache, model)
	if groups[0].id == changed[0].batches[0].id {
		t.Fatal("cache reused after revision change")
	}
}

func TestGroupReadingMetadataAndFallback(t *testing.T) {
	model := groupReadingModel()
	set := groupedRows(40, "xlsx_cell")
	for i, p := range set.passages {
		p.seg["_table_context"] = M{"id": "sheet", "row": i + 1, "headers": []string{strings.Repeat("&", 600)}}
	}
	files := planReading(set, model)
	fitGroupReading(files, nil, model)
	n := 0
	for _, b := range files[0].batches {
		if b.first != n || len(b.units) > 4 || utf8.RuneCountInString(pack(b.input)) > synthesisBudget(model, b.prompt())/2 {
			t.Fatal("escaped table context exceeds budget")
		}
		n += len(b.units)
	}
	if n != 40 || len(files[0].batches) >= 40 {
		t.Fatal("table row lost or oversized block never packed")
	}
	for _, tc := range []struct {
		kind     string
		settings M
	}{{"text_line", model}, {"pdf_page", baseModel()}, {"ocr_page", M{"context_window": 6000, "max_tokens": 5800}}} {
		src := groupedRows(80, tc.kind)
		want, got := planReading(src, tc.settings), planReading(src, tc.settings)
		fitReadingBatches(want, nil)
		fitGroupReading(got, nil, tc.settings)
		if len(got[0].batches) != len(want[0].batches) || got[0].message != want[0].message {
			t.Fatal("unsafe fallback")
		}
		for i, b := range want[0].batches {
			if b.id != got[0].batches[i].id {
				t.Fatal("fallback broke legacy checkpoint")
			}
		}
	}
}
