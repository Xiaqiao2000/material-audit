package main

import (
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"
)

// Build the same native text-symbol inventory as the parser, including the
// physical offset of the explanatory tick in the header.
func legendSample(t *testing.T, header, side string) (*nativeTable, evidenceSet, M) {
	t.Helper()
	rows := [][]string{{"综合说明"}, {"例行服务"}, {"记录", side, "类别", "人员", "时间", header}}
	for i := 4; i <= 20; i++ {
		glyph := "○"
		if i%2 != 0 {
			glyph = "√"
		}
		rows = append(rows, []string{fmt.Sprintf("合成任务第%d行", i), "", "", "", "", glyph})
	}
	rows = append(rows, []string{"复核签字"})
	grid, set := nativeLegendSample(t, rows...)
	m, err := grid.mapping(M{"kind": "ledger", "reason": "本列明确列出两种符号的图例", "headers": []int{3}, "legends": []M{
		{"column": 6, "symbol": "√", "row": 3, "quote": "√表示发生"},
		{"column": 6, "symbol": "○", "row": 3, "quote": "○表示不涉及"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	report := M{}
	if err = grid.applyMapping(report, m); err != nil {
		t.Fatal(err)
	}
	return grid, set, report
}

func nativeLegendSample(t *testing.T, rows ...[]string) (*nativeTable, evidenceSet) {
	t.Helper()
	grid := sampleGrid(t, rows...)
	grid.id = "docx:3"
	merge(grid.file, M{"name": "任意名称.docx", "parse_status": "parsed", "char_count": 1000})
	set := evidenceSet{files: []M{grid.file}}
	stats := M{"version": 1, "checked": 0, "unchecked": 0, "unknown": 0}
	grid.file["checkbox_review"] = stats
	for _, row := range grid.rows {
		p := row.src
		merge(p.seg, M{"parse_source": "native", "locator_type": "docx_paragraph", "locator_label": fmt.Sprintf("表 3 第 %d 行", row.n)})
		meta := object(p.seg["locator_meta"])
		object(meta["table"])["id"] = grid.id
		for _, pos := range selectionMark.FindAllStringIndex(p.text, -1) {
			mark := p.text[pos[0]:pos[1]]
			state := scanState(mark)
			stats[state] = num(stats, state, 0) + 1
			meta["checkboxes"] = append(maps(meta["checkboxes"]), M{"offset": utf8.RuneCountInString(p.text[:pos[0]]), "source": "text", "symbol": mark, "state": state})
		}
		set.passages = append(set.passages, p)
	}
	return grid, set
}

func TestTableLegendAnswerCount(t *testing.T) {
	grid, set, report := legendSample(t, "√表示发生，○表示不涉及", "")
	raw := set
	oldHeader := raw.passages[2]
	original := pack(oldHeader.seg)
	if selectionSequence(oldHeader) != "1" || num(object(raw.files[0]["checkbox_review"]), "checked", 0) != 9 {
		t.Fatal("legacy fixture missing the raw digit")
	}
	applyTableLegendSemantics(&set, []*nativeTable{grid})
	applyTableLegendSemantics(&set, []*nativeTable{grid})
	if len(maps(report["symbols"])) != 2 {
		t.Fatal("missing symbols")
	}
	var selected int
	for _, p := range set.passages {
		selected += strings.Count(selectionSequence(p), "1")
	}
	if selected != 8 || selectionSequence(set.passages[2]) != "" {
		t.Fatalf("table answers=%d, want 8; header sequence=%q", selected, selectionSequence(set.passages[2]))
	}
	if len(set.passages) != 21 || pack(raw.passages[2].seg) != original || num(object(raw.files[0]["checkbox_review"]), "checked", 0) != 9 ||
		num(object(set.files[0]["checkbox_review"]), "checked", 0) != 8 || selectionSequence(raw.passages[2]) != "1" {
		t.Fatal("changed the raw parse or counted the same legend twice")
	}
	for i, p := range set.passages {
		if raw.passages[i].text != p.text || pack(raw.passages[i].seg["locator_meta"]) != pack(p.seg["locator_meta"]) {
			t.Fatal("source evidence changed")
		}
	}
	header := set.passages[2]
	examples := maps(tableContext(header)["legend_examples"])
	if len(examples) != 1 || str(examples[0], "cell") != "R3C6" || []rune(header.text)[num(examples[0], "offset", 0)] != '√' ||
		readingInput(1, header)["checkbox_count"] != nil || len(maps(object(header.seg["locator_meta"])["checkboxes"])) != 1 {
		t.Fatal("header evidence or answer count missing")
	}
	for _, group := range maps(report["symbols"]) {
		symbol := str(group, "symbol")
		rows := group["rows"].([]int)
		expected := map[string]int{"√": 8, "○": 9}
		legend := object(group["legend"])
		if len(rows) != expected[symbol] || str(legend, "cell") != "R3C6" || num(group, "column", 0) != 6 ||
			str(legend, "quote") != string([]rune(oldHeader.text)[num(legend, "start", 0):num(legend, "end", 0)]) {
			t.Fatalf("wrong count or source for %s: %v", symbol, group)
		}
		for _, n := range rows {
			p := grid.index[n].src
			if n < 4 || n > 20 || grid.anchor(n, 6).text != symbol || len(maps(p.seg["_table_origins"])) != 1 ||
				str(maps(tableContext(p)["symbols"])[0], "quote") != str(legend, "quote") {
				t.Fatalf("row %d not bound to the source legend", n)
			}
		}
	}
	files := planReading(set, M{})
	planCompactReading(files)
	for _, batch := range files[0].batches {
		r := extractReading(batch, M{"review_version": compactReviewVersion, "layered_synthesis": true})
		if r == nil {
			t.Fatal("lost a source row")
		}
		for _, row := range maps(r["reviews"]) {
			if str(row, "segment_id") == str(header.seg, "id") && (row["selections"] != nil || strings.Contains(str(row, "summary"), "已选")) {
				t.Fatal("the local reading still treats the header as an answer")
			}
		}
		files[0].accept(batch)
	}
	coverage := readingCoverage(files, true)
	if str(coverage, "state") != "complete" || num(coverage, "reviewed_segments", 0) != 21 {
		t.Fatal("legend excluded from full-text coverage")
	}
	for _, layered := range []bool{true, false} {
		view := unpack(pack(coverage))
		applySelectionCoverage(M{"layered_synthesis": layered, "materials": raw.files, "checkbox_state": "complete"}, view)
		got := num(object(maps(view["files"])[0]["checkbox_review"]), "checked", 0)
		if layered && got != 8 || !layered && got != 9 {
			t.Errorf("layered=%v, checked=%d", layered, got)
		}
	}
}

func TestTableLegendKeepsIndependentSelections(t *testing.T) {
	grid, set, _ := legendSample(t, "记录类型（√表示发生，○表示不涉及）", "☑确认 ☐待核")
	old := set.passages[2]
	if selectionSequence(old) != "101" {
		t.Fatal("bad mixed fixture")
	}
	applyTableLegendSemantics(&set, []*nativeTable{grid})
	mixed := set.passages[2]
	if selectionSequence(mixed) != "10" || num(readingInput(1, mixed), "checkbox_count", 0) != 2 ||
		selectionSequence(old) != "101" || len(tableAnswerBoxes(mixed)) != 2 {
		t.Fatal("a row-wide exclusion dropped real selections")
	}
	part := mixed
	part.start = grid.anchor(3, 6).start
	part.text = grid.anchor(3, 6).text
	if selectionSequence(part) != "" {
		t.Fatal("legend became an answer after splitting")
	}
}

func TestTableLegendAmbiguityKeepsOriginalMarks(t *testing.T) {
	for _, kind := range []string{"mixed in one cell", "unresolved", "header unknown", "missing diagram", "reviewed", "native control",
		"pending", "unknown", "detached offset", "unverified meaning", "version", "source total", "foreign proof", "injected JSON"} {
		t.Run(kind, func(t *testing.T) {
			title := "√表示发生，○表示不涉及"
			if kind == "mixed in one cell" {
				title += "，实际结论 ☑已办"
			}
			grid, set, _ := legendSample(t, title, "")
			header := set.passages[2]
			meta := object(header.seg["locator_meta"])
			checked := maps(meta["checkboxes"])[0]
			switch kind {
			case "unresolved":
				grid.attachSymbols(M{}, tableMapping{Kind: "uncertain"})
			case "header unknown":
				delete(header.seg, "_table_header")
			case "missing diagram":
				grid.issue = "格位置待核"
			case "reviewed":
				checked["decision"] = M{"state": "checked"}
			case "native control":
				checked["source"] = "word"
			case "pending":
				meta["checkbox_pending"] = true
			case "unknown":
				checked["state"] = "unknown"
			case "detached offset":
				checked["offset"] = 0
			case "unverified meaning":
				for i := range grid.symbols {
					if grid.symbols[i].Symbol == "√" {
						grid.symbols[i].definition.Quote = "√表示"
					}
				}
			case "version":
				object(grid.file["checkbox_review"])["version"] = 0
			case "source total":
				object(grid.file["checkbox_review"])["checked"] = 12
			case "foreign proof":
				grid.file = merge(merge(M{}, grid.file), M{"parse_version_id": "another"})
			case "injected JSON":
				header.seg["_table_answers"] = M{"boxes": []M{}}
				grid.attachSymbols(M{}, tableMapping{Kind: "uncertain"})
			}
			before := selectionSequence(header)
			stats := pack(set.files[0]["checkbox_review"])
			applyTableLegendSemantics(&set, []*nativeTable{grid})
			if before == "" || selectionSequence(set.passages[2]) != before || pack(set.files[0]["checkbox_review"]) != stats {
				t.Fatal("ambiguous, manual, unrelated or unverified marks removed")
			}
		})
	}
}

func TestTableLegendInspectionBlanksStayUnanswered(t *testing.T) {
	grid, set, _ := legendSample(t, "√表示发生，○表示不涉及", "")
	rows := make([][]string, 43)
	for i := range rows {
		rows[i] = []string{"检查项", fmt.Sprintf("第%d项内容", i+1)}
	}
	rows[42] = []string{"巡检评价", "☐优秀", "☐良好", "☐一般", "☐较差", "☐差"}
	inspection := sampleGrid(t, rows...)
	inspection.file = grid.file
	for _, r := range inspection.rows {
		r.src.file = grid.file
		r.src.seg["id"] = fmt.Sprintf("inspection-%d", r.n)
		set.passages = append(set.passages, r.src)
	}
	last := inspection.index[43]
	meta := object(last.src.seg["locator_meta"])
	for _, cell := range last.cells[1:] {
		meta["checkboxes"] = append(maps(meta["checkboxes"]), M{"offset": cell.start, "symbol": "☐", "state": "unchecked", "source": "text"})
	}
	object(grid.file["checkbox_review"])["unchecked"] = 5
	applyTableLegendSemantics(&set, []*nativeTable{grid, inspection})
	p := set.passages[len(set.passages)-1]
	if selectionSequence(p) != "00000" || confirmedBlanks(p) != 5 || num(object(set.files[0]["checkbox_review"]), "unchecked", 0) != 5 ||
		num(object(set.files[0]["checkbox_review"]), "checked", 0) != 8 {
		t.Fatal("inspection blanks were dropped, selected or marked unknown")
	}
	files := planReading(set, M{})
	planCompactReading(files)
	for _, batch := range files[0].batches {
		for i, u := range batch.units {
			if str(u.source.seg, "id") != "inspection-43" {
				continue
			}
			if num(maps(batch.input["units"])[i], "verified_unchecked", 0) != 5 || batch.selectionCheck(i, M{}) != nil ||
				batch.selectionCheck(i, M{"selections": "10000"}) == nil || batch.selectionCheck(i, M{"selections": "0000"}) == nil ||
				batch.selectionCheck(i, M{"selections": "0000?"}) == nil {
				t.Fatal("empty row validation was weakened")
			}
			return
		}
	}
	t.Fatal("row 43 was not read")
}

func TestTableLegendMixedBlanksRequireOnlyTheTwoAnswers(t *testing.T) {
	grid, set, _ := legendSample(t, "√表示发生，○表示不涉及", "☐"+strings.Repeat("取证说明", 21)+" ☐乙")
	raw := set.passages[2]
	applyTableLegendSemantics(&set, []*nativeTable{grid})
	files := planReading(set, M{})
	planCompactReading(files)
	for _, batch := range files[0].batches {
		for i, u := range batch.units {
			p := u.source
			if str(p.seg, "id") != str(raw.seg, "id") {
				continue
			}
			if selectionSequence(raw) != "001" || confirmedBlanks(raw) != 0 || selectionSequence(p) != "00" ||
				localReading(batch, M{"review_version": compactReviewVersion, "layered_synthesis": true}) != nil {
				t.Fatal("fixture must exercise the remote reading of the original mixed row")
			}
			row := M{"index": i + 1, "summary": "本行两个选项均未勾选，符号另为图例", "quote": "☐乙"}
			explicit := merge(merge(M{}, row), M{"selections": "00"})
			if _, err := batch.readingFact(i, explicit); err != nil {
				t.Fatalf("invalid quote fixture: %v", err)
			}
			if _, err := batch.readingFact(i, row); err != nil {
				t.Fatalf("seq=%s confirmedBlanks=%d rejected an omitted blank receipt: %v", selectionSequence(p), confirmedBlanks(p), err)
			}
			wire := maps(batch.input["units"])[i]
			if confirmedBlanks(p) != 2 || num(wire, "verified_unchecked", 0) != 2 || wire["checkbox_count"] != nil {
				t.Fatalf("the response still requires a legend mark: %v", wire)
			}
			for _, invalid := range []string{"0", "000", "001", "01", "?0"} {
				row["selections"] = invalid
				if _, err := batch.readingFact(i, row); err == nil {
					t.Errorf("accepted %q", invalid)
				}
			}
			return
		}
	}
	t.Fatal("mixed row not found")
}

func TestTableLegendMixedBlanksRetainEveryRawLocation(t *testing.T) {
	grid, set, _ := legendSample(t, "√表示发生，○表示不涉及", "☐甲 ☐乙")
	applyTableLegendSemantics(&set, []*nativeTable{grid})
	p := set.passages[2]
	items := maps(object(p.seg["locator_meta"])["checkboxes"])
	cut := num(items[1], "offset", 0)
	text := []rune(p.text)
	left, right := p, p
	left.text = string(text[:cut])
	right.start, right.text = cut, string(text[cut:])
	if confirmedBlanks(p) != 2 || confirmedBlanks(left) != 1 || confirmedBlanks(right) != 1 {
		t.Fatal("an example outside the slice displaced a true blank")
	}
	for _, kind := range []string{"unknown", "unchecked moved", "unchecked symbol changed", "checked answer", "changed example", "example moved", "example unknown",
		"unknown glyph", "missing control", "missing example", "extra answer", "extra tick", "extra explanation", "forged context", "pending"} {
		t.Run(kind, func(t *testing.T) {
			v := p
			v.seg = merge(M{}, p.seg)
			// Keep the original typed reading plan, then change the raw evidence.
			meta := unpack(pack(p.seg["locator_meta"]))
			v.seg["locator_meta"] = meta
			boxes := maps(meta["checkboxes"])
			switch kind {
			case "unknown":
				boxes[1]["state"] = "unknown"
			case "unchecked moved":
				boxes[0]["offset"] = num(boxes[0], "offset", 0) + 1
			case "unchecked symbol changed":
				v.text = strings.Replace(v.text, "☐", "□", 1)
			case "checked answer":
				v.text = strings.Replace(v.text, "☐", "☑", 1)
			case "changed example":
				v.text = strings.Replace(v.text, "√", "✓", 1)
				boxes[2]["symbol"] = "✓"
			case "example moved":
				boxes[2]["offset"] = num(boxes[2], "offset", 0) + 1
			case "example unknown":
				boxes[2]["state"] = "unknown"
			case "unknown glyph":
				v.text = strings.Replace(v.text, "☐", unknownSelection, 1)
			case "missing control":
				meta["checkboxes"] = boxes[1:]
			case "missing example":
				meta["checkboxes"] = boxes[:2]
			case "extra answer":
				v.text += " ☐丙"
			case "extra tick":
				v.text += " √"
			case "extra explanation":
				v.text += " √表示完成"
			case "forged context":
				v.seg["_table_answers"] = M{"boxes": boxes[:2], "examples": M{"6": "√"}}
			case "pending":
				meta["checkbox_pending"] = true
			}
			batch := readingBatch{compact: true, units: []readingUnit{{source: v}}, input: M{"units": []M{{"verified_unchecked": 2}}}}
			if confirmedBlanks(v) != 0 || batch.selectionCheck(0, M{}) == nil {
				t.Fatal("stale or ambiguous evidence certified as a blank answer")
			}
		})
	}
}
