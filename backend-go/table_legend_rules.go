package main

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

func (t *nativeTable) layeredSymbols() bool {
	return len(t.rows) != 0 && t.rows[0].src.layered
}

// A clause must define the glyph itself. Never turn an answer followed by
// a caption into a definition simply because a model labelled it a header.
func legendClause(text, glyph string) string {
	if glyph == "" || strings.Count(text, glyph) != 1 {
		return ""
	}
	left, right, _ := strings.Cut(text, glyph)
	const separators = "，,；;、。\n\r（）()：:"
	if i := strings.LastIndexAny(left, separators); i >= 0 {
		_, size := utf8.DecodeRuneInString(left[i:])
		left = left[i+size:]
	}
	left = strings.TrimRight(left, "“‘「『\"'")
	if i := strings.IndexAny(right, separators); i >= 0 {
		right = right[:i]
	}
	clause := strings.TrimSpace(left + glyph + right)
	left, right = strings.TrimSpace(left), strings.TrimSpace(strings.TrimLeft(right, "”’」』\"'"))
	if right == "" && strings.HasSuffix(left, "打") {
		meaning := strings.TrimSpace(strings.TrimSuffix(left, "打"))
		if utf8.RuneCountInString(meaning) >= 2 && strings.IndexFunc(meaning, unicode.IsLetter) >= 0 &&
			!strings.HasSuffix(meaning, "已") && !strings.HasSuffix(meaning, "未") && !selectionMark.MatchString(meaning) {
			return clause
		}
	}
	if left != "" {
		return ""
	}
	for _, op := range []string{"表示", "代表", "意为", "指代", "是指", "=", "＝", "→"} {
		if meaning, ok := strings.CutPrefix(right, op); ok && strings.IndexFunc(meaning, unicode.IsLetter) >= 0 &&
			!selectionMark.MatchString(meaning) && strings.IndexFunc(meaning, unicode.IsSymbol) < 0 {
			return clause
		}
	}
	return ""
}

func explicitLegendFooter(text string) bool {
	text = strings.TrimSpace(text)
	for _, label := range []string{"备注", "注", "说明", "图例"} {
		if rest, ok := strings.CutPrefix(text, label); ok && strings.IndexAny(strings.TrimSpace(rest), ":：") == 0 {
			return true
		}
	}
	return false
}

// A spanning note is safe only when the physical span names one symbol
// column. Keep the citation on the real anchor, never on an empty continuation.
func (t *nativeTable) legendAnchor(d symbolLegend) *gridCell {
	c := t.cell(d.Row, d.Column)
	if c == nil || c.row != d.Row {
		return nil
	}
	if c.lastCol == c.col {
		return c
	}
	if !t.layeredSymbols() || c.pending {
		return nil
	}
	for _, k := range t.symbols {
		if k.Column != d.Column && k.Column >= c.col && k.Column <= c.lastCol {
			return nil
		}
	}
	return c
}

func (t *nativeTable) validLegendPosition(c *gridCell, series symbolSeries, def symbolLegend, header bool) bool {
	if c == nil || len(series.cells) == 0 {
		return false
	}
	first := series.cells[0].row
	if !t.layeredSymbols() {
		return header && c.lastRow < first
	}
	meta := object(t.index[c.row].src.seg["locator_meta"])
	if c.pending || flag(meta, "partial_text") || flag(meta, "checkbox_pending") || series.conflicting {
		return false
	}
	footer := c.row == t.rows[len(t.rows)-1].n && c.row > series.cells[len(series.cells)-1].lastRow && explicitLegendFooter(c.text)
	if !footer && (!header || c.lastRow >= first) {
		return false
	}
	clause := legendClause(c.text, def.Symbol)
	if clause == "" {
		return !footer && c.col == c.lastCol
	}
	return strings.Contains(def.Quote, clause)
}

// Paired shorthand requires two independently cited real series, one of
// them a non-control, in a single, bounded parenthetical key.
func (t *nativeTable) shorthandLegend(c *gridCell, d symbolLegend) bool {
	if !t.layeredSymbols() || c.lastCol != c.col {
		return false
	}
	text := strings.TrimSpace(c.text)
	_, tail, ok := strings.Cut(text, "（")
	if !ok || !strings.HasSuffix(tail, "）") {
		return false
	}
	parts := strings.FieldsFunc(strings.TrimSuffix(tail, "）"), func(r rune) bool { return strings.ContainsRune("，,、；;", r) })
	if len(parts) != 2 {
		return false
	}
	found, nonControl := false, false
	for _, part := range parts {
		part = strings.TrimSpace(part)
		match := false
		for _, k := range t.symbols {
			if k.Column != c.col || k.definition.Row != c.row || k.definition.Quote != part || !strings.HasPrefix(part, k.Symbol) ||
				strings.IndexFunc(strings.TrimPrefix(part, k.Symbol), unicode.IsLetter) < 0 {
				continue
			}
			match = true
			found = found || k.definition == d
			nonControl = nonControl || !selectionMark.MatchString(k.Symbol)
		}
		if !match {
			return false
		}
	}
	return found && nonControl
}

// A header claim alone cannot discard an actual service. Require structural
// column labels beside the glyph, an explicit definition and later data.
func (t *nativeTable) symbolSubheader(c *gridCell, series symbolSeries, headers []int) bool {
	d := series.definition
	if !t.layeredSymbols() || d.Row == 0 || c.row <= d.Row || c.row >= series.cells[len(series.cells)-1].row ||
		!slices.Contains(headers, c.row) || c.pending || c.col != c.lastCol || c.row != c.lastRow {
		return false
	}
	origin := t.legendAnchor(d)
	if origin == nil || legendClause(origin.text, d.Symbol) == "" {
		return false
	}
	r := t.index[c.row]
	meta := object(r.src.seg["locator_meta"])
	if flag(meta, "partial_text") || flag(meta, "checkbox_pending") || str(r.src.seg, "parse_source") != "native" {
		return false
	}
	label := false
	for _, other := range r.cells {
		if other == c || other.text == "" {
			continue
		}
		switch strings.TrimSpace(other.text) {
		case "序号", "项目", "项目名称", "类别", "对象", "记录", "事项", "检查项", "日期", "时间", "服务内容":
			label = true
		default:
			return false
		}
	}
	if selectionMark.MatchString(d.Symbol) {
		_, ok := textLegendMark(r.src, c, d.Symbol)
		return label && ok
	}
	return label
}
