package main

import (
	"slices"
	"strings"
	"unicode/utf8"
)

// Only the in-memory reader can supply this type. A property in a document
// or a JSON receipt cannot change the inventory used by an audit.
type tableAnswers struct {
	boxes    []M
	examples map[int]string // original rune offset -> exact verified glyph
}

func legendTick(box M, glyph string) bool {
	state := scanState(glyph)
	return state != "unknown" && str(box, "source") == "text" && str(box, "symbol") == glyph && str(box, "state") == state &&
		box["decision"] == nil && box["review_id"] == nil
}

func textLegendMark(p passage, c *gridCell, glyph string) (int, bool) {
	before, _, ok := strings.Cut(c.text, glyph)
	if !ok || strings.Count(c.text, glyph) != 1 {
		return 0, false
	}
	offset := c.start + utf8.RuneCountInString(before)
	var seen bool
	for _, box := range maps(object(p.seg["locator_meta"])["checkboxes"]) {
		if num(box, "offset", -1) != offset {
			continue
		}
		if seen || !legendTick(box, glyph) {
			return 0, false
		}
		seen = true
	}
	return offset, seen
}

func tableAnswerBoxes(p passage) []M {
	if answers, ok := p.seg["_table_answers"].(tableAnswers); ok {
		return answers.boxes
	}
	return maps(object(p.seg["locator_meta"])["checkboxes"])
}

// Every control in an explanatory cell must be accounted for. If an
// instruction and an answer share that cell, leave its inventory intact.
// An explicit definition with no data occurrences needs no invented series.
func (t *nativeTable) legendExamples(r *gridRow, c *gridCell) map[int]string {
	p := r.src
	meta := object(p.seg["locator_meta"])
	kind := str(tableContext(p), "kind")
	if _, done := p.seg["_table_answers"].(tableAnswers); done || c.pending || kind == "" || kind == "uncertain" ||
		flag(meta, "checkbox_pending") || flag(meta, "partial_text") || str(p.seg, "parse_source") != "native" {
		return nil
	}
	header := flag(p.seg, "_table_header") && slices.Contains(stringsOf(tableContext(p)["headers"]), c.ref()+"="+c.text)
	footer := t.layeredSymbols() && r == t.rows[len(t.rows)-1] && explicitLegendFooter(c.text)
	if !header && !footer {
		return nil
	}
	marks := selectionMark.FindAllString(c.text, -1)
	if len(marks) == 0 {
		return nil
	}
	examples := map[int]string{}
	for _, glyph := range marks {
		offset, ok := textLegendMark(p, c, glyph)
		if !ok {
			return nil
		}
		clause := legendClause(c.text, glyph)
		matched := false
		for _, series := range t.symbols {
			if series.Column < c.col || series.Column > c.lastCol || series.Symbol != glyph {
				continue
			}
			if matched {
				return nil
			}
			matched = true
			if slices.Contains(series.subheaders, c) {
				continue
			}
			d := series.definition
			if d.Row != r.n || d.symbolKey != series.symbolKey || t.legendAnchor(d) != c || !flag(p.seg, "_table_legend") ||
				!t.validLegendPosition(c, series, d, header) || strings.Count(c.text, d.Quote) != 1 {
				return nil
			}
			if clause == "" && !t.shorthandLegend(c, d) || clause != "" && !strings.Contains(d.Quote, clause) {
				return nil
			}
		}
		if !matched && (clause == "" || !t.layeredSymbols()) {
			return nil
		}
		examples[offset] = c.ref()
	}
	return examples
}

// Called only after table mapping and only for a new, layered audit. Source
// segment text, native control metadata, citation anchors and raw file counts
// stay frozen. Reading and coverage use copies with the same answer offsets.
func applyTableLegendSemantics(set *evidenceSet, tables []*nativeTable) {
	type rowKey struct {
		tableAddress
		segment string
		row     int
	}
	keyFor := func(p passage) rowKey {
		return rowKey{tableAddress{str(p.file, "id"), str(p.file, "parse_version_id"), readingTableID(p)}, str(p.seg, "id"), num(object(p.seg["locator_meta"]), "row", 0)}
	}
	type binding struct {
		row      *gridRow
		examples map[int]string
	}
	rows := map[rowKey]*binding{}
	for _, t := range tables {
		if t.issue != "" || t.legacy || t.id == "" {
			continue
		}
		for _, r := range t.rows {
			if !flag(r.src.seg, "_table_header") && r != t.rows[len(t.rows)-1] {
				continue
			}
			key := keyFor(r.src)
			if key.file == "" || key.parse == "" || key.segment == "" || key.table != t.id || key.row != r.n ||
				key.file != str(t.file, "id") || key.parse != str(t.file, "parse_version_id") {
				continue
			}
			for _, c := range r.cells {
				for offset, ref := range t.legendExamples(r, c) {
					if rows[key] == nil {
						rows[key] = &binding{r, map[int]string{}}
					}
					rows[key].examples[offset] = ref
				}
			}
		}
	}
	if len(rows) == 0 {
		return
	}
	type source struct{ id, version string }
	fileKey := func(file M) source { return source{str(file, "id"), str(file, "parse_version_id")} }
	type totals struct{ checked, unchecked, checkedExamples, uncheckedExamples int }
	counts := map[source]totals{}
	actual := map[int]*binding{}
	for i, p := range set.passages {
		if p.start != 0 {
			continue
		}
		id := fileKey(p.file)
		if b := rows[keyFor(p)]; b != nil && p.text == b.row.src.text && p.text == str(p.seg, "text") &&
			p.contract == b.row.src.contract && pack(p.seg["locator_meta"]) == pack(b.row.src.seg["locator_meta"]) {
			if _, already := p.seg["_table_answers"].(tableAnswers); !already {
				actual[i] = b
			}
		}
		n := counts[id]
		for _, box := range tableAnswerBoxes(p) {
			example := actual[i] != nil && actual[i].examples[num(box, "offset", -1)] != ""
			switch str(box, "state") {
			case "checked":
				n.checked++
				if example {
					n.checkedExamples++
				}
			case "unchecked":
				n.unchecked++
				if example {
					n.uncheckedExamples++
				}
			}
		}
		counts[id] = n
	}
	if len(actual) == 0 {
		return
	}
	files := map[source]M{}
	adjust := func(group []M) []M {
		out := slices.Clone(group)
		for i, f := range group {
			id := fileKey(f)
			review := object(f["checkbox_review"])
			n := counts[id]
			if n.checkedExamples+n.uncheckedExamples == 0 || num(review, "version", 0) != 1 ||
				num(review, "checked", -1) != n.checked || num(review, "unchecked", -1) != n.unchecked {
				continue
			}
			stats := merge(M{}, review)
			stats["checked"] = n.checked - n.checkedExamples
			stats["unchecked"] = n.unchecked - n.uncheckedExamples
			out[i] = merge(M{}, f)
			out[i]["checkbox_review"] = stats
			files[id] = out[i]
		}
		return out
	}
	set.files, set.contracts = adjust(set.files), adjust(set.contracts)
	set.passages = slices.Clone(set.passages)
	for i := range set.passages {
		p := &set.passages[i]
		id := fileKey(p.file)
		if files[id] == nil {
			continue
		}
		p.file = files[id]
		b := actual[i]
		if b == nil {
			continue
		}
		var kept, notes []M
		verified := make(map[int]string, len(b.examples))
		for _, box := range tableAnswerBoxes(*p) {
			offset := num(box, "offset", -1)
			if cell, ok := b.examples[offset]; ok {
				verified[offset] = str(box, "symbol")
				notes = append(notes, M{"cell": cell, "offset": offset, "symbol": box["symbol"]})
			} else {
				kept = append(kept, box)
			}
		}
		grid := merge(M{}, tableContext(*p))
		grid["legend_examples"] = notes
		grid["legend_note"] = "所列位置仅用于解释图例，不计作勾选、服务次数或履约。"
		p.seg = merge(M{}, p.seg)
		p.seg["_table_answers"] = tableAnswers{boxes: kept, examples: verified}
		p.seg["_table_context"] = grid
		b.row.src = *p
	}
}

// Reading coverage is created by the server. Keep its adjusted answer counts
// across report views while refreshing all other fields from the snapshot.
func tableCoverageReview(report, file, row M) any {
	raw := file["checkbox_review"]
	if !flag(report, "layered_synthesis") || str(file, "id") == "" || str(row, "id") != str(file, "id") {
		return raw
	}
	snapshot, review := object(raw), object(row["checkbox_review"])
	checked := num(review, "checked", -1)
	unchecked := num(review, "unchecked", -1)
	if checked < 0 || unchecked < 0 || checked > num(snapshot, "checked", -1) || unchecked > num(snapshot, "unchecked", -1) ||
		num(snapshot, "version", 0) != 1 || num(review, "version", 0) != 1 {
		return raw
	}
	for _, key := range []string{"unknown", "confirmed", "pending_items", "pending_images", "unlocated"} {
		if num(snapshot, key, 0) != num(review, key, 0) {
			return raw
		}
	}
	view := merge(M{}, snapshot)
	view["checked"], view["unchecked"] = checked, unchecked
	return view
}
