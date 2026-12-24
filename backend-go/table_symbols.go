package main

import (
	"fmt"
	"slices"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

const symbolInstructions = "\nsymbol_columns 是全表用独立符号作答的列。返回 legends 数组，为每列每种实际出现的 symbol 各给一项 {\"column\":列号,\"symbol\":\"原符号\",\"row\":本列表头行号,\"quote\":\"包含这个符号及含义的连续原文\"}。只能使用本列明确图例，不得跨列、跨表或猜测含义。不要纳入相邻符号的解释。图例不存在、含义不明确或不可见，填 row=0 和空 quote，不得省略。表头中的示例不是已执行记录。"

type symbolKey struct {
	Column int    `json:"column"`
	Symbol string `json:"symbol"`
}

func (k symbolKey) less(b symbolKey) bool {
	if k.Column != b.Column {
		return k.Column < b.Column
	}
	return k.Symbol < b.Symbol
}

type symbolSeries struct {
	symbolKey
	cells       []*gridCell
	subheaders  []*gridCell
	conflicting bool
	definition  symbolLegend // local binding only, never part of symbol_columns
}

type symbolLegend struct {
	symbolKey
	Row   int    `json:"row"`
	Quote string `json:"quote"`
}

// Count only standalone symbols at their physical anchors. The same glyph
// in different columns may have entirely different meanings.
func (t *nativeTable) findSymbols() {
	t.symbols = nil
	byKey := map[symbolKey][]*gridCell{}
	columns := map[rune][]int{}
	needed := map[int]bool{}
	layered := t.layeredSymbols()
	for _, r := range t.rows {
		for _, c := range r.cells {
			text := strings.TrimSpace(c.text)
			ch, n := utf8.DecodeRuneInString(text)
			if n == 0 || n != len(text) || ch < 128 || !unicode.IsSymbol(ch) || unicode.Is(unicode.Sc, ch) {
				continue
			}
			k := symbolKey{c.col, text}
			if layered && len(byKey[k]) == 0 {
				columns[ch] = append(columns[ch], c.col)
			}
			byKey[k] = append(byKey[k], c)
			if !selectionMark.MatchString(text) {
				needed[c.col] = true
			}
		}
	}
	if len(byKey) == 0 {
		return
	}
	// Plain controls have their own manifest. Require a local definition if a
	// mark also occurs in earlier explanatory text in that column.
	// Index competing definitions once for the whole table. Rechecking
	// every physical row for each long-table window would be quadratic.
	definitions := map[symbolKey]string{}
	conflicting := map[symbolKey]bool{}
	for _, r := range t.rows {
		for _, c := range r.cells {
			if !layered && needed[c.col] || utf8.RuneCountInString(c.text) < 2 {
				continue
			}
			seen := map[rune]bool{}
			for _, ch := range c.text {
				if ch < 128 || !unicode.IsSymbol(ch) || seen[ch] {
					continue
				}
				seen[ch] = true
				cols := []int{c.col}
				if layered && c.lastCol != c.col {
					cols = columns[ch]
				}
				var clause string
				if layered && len(columns[ch]) != 0 {
					clause = legendClause(c.text, string(ch))
				}
				for _, col := range cols {
					if col < c.col || col > c.lastCol {
						continue
					}
					k := symbolKey{col, string(ch)}
					v := byKey[k]
					if len(v) == 0 {
						continue
					}
					if c.col == col && c.row < v[0].row {
						needed[col] = true
					}
					if clause != "" {
						if prev := definitions[k]; prev != "" && prev != clause {
							conflicting[k] = true
						}
						definitions[k] = clause
						if c.lastRow < v[0].row || r == t.rows[len(t.rows)-1] && explicitLegendFooter(c.text) && c.row > v[len(v)-1].lastRow {
							needed[col] = true
						}
					}
				}
			}
		}
	}
	for k, v := range byKey {
		if needed[k.Column] {
			t.symbols = append(t.symbols, symbolSeries{symbolKey: k, cells: v, conflicting: conflicting[k]})
		}
	}
	sort.Slice(t.symbols, func(i, j int) bool { return t.symbols[i].less(t.symbols[j].symbolKey) })
}

func (t *nativeTable) checkLegends(m tableMapping) error {
	if len(m.Legends) != len(t.symbols) {
		return invalidResult("validation_failed", "table_legend_count_mismatch", "符号列图例数量不匹配", "符号列缺少逐个图例或多出未填符号")
	}
	sort.Slice(m.Legends, func(i, j int) bool { return m.Legends[i].less(m.Legends[j].symbolKey) })
	for i, l := range m.Legends {
		series := t.symbols[i]
		if l.symbolKey != series.symbolKey {
			return invalidResult("validation_failed", "table_legend_key_mismatch", "符号列图例遗漏、重复或错列", "符号列遗漏、重复或错列")
		}
		if l.Row == 0 && l.Quote == "" {
			continue
		}
		c := t.legendAnchor(l)
		if !t.validLegendPosition(c, series, l, slices.Contains(m.Headers, l.Row)) ||
			strings.TrimSpace(l.Quote) != l.Quote || utf8.RuneCountInString(l.Quote) > 180 ||
			strings.Count(c.text, l.Quote) != 1 || strings.Count(c.text, l.Symbol) != 1 || strings.Count(l.Quote, l.Symbol) != 1 ||
			strings.IndexFunc(l.Quote, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsNumber(r) }) < 0 {
			return invalidResult("validation_failed", "table_legend_anchor_invalid", "符号图例无法唯一定位至本列表头", fmt.Sprintf("第 %d 列图例不能唯一定位至本列表头", l.Column))
		}
		for _, ch := range l.Quote {
			if t.layeredSymbols() && (ch == '→' || ch == '＝') && legendClause(c.text, l.Symbol) != "" {
				continue
			}
			if ch >= 128 && unicode.IsSymbol(ch) && string(ch) != l.Symbol {
				return invalidResult("validation_failed", "table_legend_mixed_symbol", "符号图例引文混入其他符号", "同一条图例引用混入其他符号")
			}
		}
	}
	return nil
}

func (t *nativeTable) attachSymbols(report M, m tableMapping) {
	if len(t.symbols) == 0 {
		return
	}
	var groups []M
	for i, v := range t.symbols {
		t.symbols[i].definition = symbolLegend{}
		t.symbols[i].subheaders = nil
		var legend M
		if m.Kind != "uncertain" && i < len(m.Legends) && m.Legends[i].Row != 0 {
			def := m.Legends[i]
			c := t.legendAnchor(def)
			src := t.index[c.row].src
			src.start, src.text = c.start, c.text
			legend, _ = citation(src, def.Quote)
			legend["cell"] = c.ref()
			src.seg["_table_legend"] = true
			t.symbols[i].definition = def
		}
		if legend == nil {
			pendingTable(report, fmt.Sprintf("第 %d 列「%s」缺少明确的本列图例，请核对原件", v.Column, v.Symbol))
		}
		var rows []int
		var example *gridCell
		for _, c := range v.cells {
			if t.symbolSubheader(c, t.symbols[i], m.Headers) {
				t.symbols[i].subheaders = append(t.symbols[i].subheaders, c)
				continue
			}
			if example == nil {
				example = c
			}
			rows = append(rows, c.row)
			p := t.index[c.row].src
			ctx := tableContext(p)
			if ctx == nil {
				continue
			} // Failed mapping: still show original counts without inventing a layout.
			value := M{"column": v.Column, "symbol": v.Symbol}
			if legend != nil {
				value["legend"], value["quote"] = legend["cell"], legend["quote"]
				p.seg["_table_origins"] = append(maps(p.seg["_table_origins"]), legend)
			} else {
				value["pending"] = true
				ctx["symbol_pending"] = true
			}
			ctx["symbols"] = append(maps(ctx["symbols"]), value)
		}
		groups = append(groups, M{"column": v.Column, "symbol": v.Symbol, "rows": rows, "legend": legend, "example": t.reference(example)})
	}
	report["symbols"] = groups
}
