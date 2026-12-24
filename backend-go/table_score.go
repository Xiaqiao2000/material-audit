package main

import (
	"errors"
	"fmt"
	"math/big"
	"sort"
	"strings"
)

func plainNumber(r rune) rune {
	switch {
	case r >= '０' && r <= '９':
		return r - '０' + '0'
	case r == '－' || r == '−':
		return '-'
	case r == '．':
		return '.'
	case r == '％':
		return '%'
	}
	return r
}

// Accept bounded decimal literals only. No expressions, exponents, partial
// parses or locale-dependent rounding. A dash, a blank and zero are distinct.
func scoreNumber(raw string) *big.Rat {
	s := strings.Map(plainNumber, strings.TrimSpace(raw))
	if len(s) == 0 || len(s) > 32 {
		return nil
	}
	dots := 0
	for i, v := range s {
		if (v == '-' || v == '+') && i == 0 {
			continue
		}
		if v == '.' {
			dots++
			continue
		}
		if v < '0' || v > '9' {
			return nil
		}
	}
	if dots > 1 || strings.HasSuffix(s, ".") {
		return nil
	}
	if v, ok := new(big.Rat).SetString(s); ok {
		return v
	}
	return nil
}

func exactScore(x *big.Rat) string {
	if x == nil {
		return ""
	}
	if x.IsInt() {
		return x.Num().String()
	}
	for _, p := range []int{8, 24, 64} {
		v := x.FloatString(p)
		if y, ok := new(big.Rat).SetString(v); ok && y.Cmp(x) == 0 {
			return strings.TrimRight(strings.TrimRight(v, "0"), ".")
		}
	}
	return x.RatString()
}

func cellNumber(c *gridCell) *big.Rat {
	if c == nil || c.pending {
		return nil
	}
	return scoreNumber(c.text)
}

// A cap embedded in a narrative criterion must be bound to a unique literal
// fragment in that cell. The model may only select the fragment, never supply
// a number. A fragment cutting a decimal or combining two numbers is unsafe.
func quotedCap(text, quote string) *big.Rat {
	if quote == "" || strings.TrimSpace(quote) != quote || strings.Count(text, quote) != 1 {
		return nil
	}
	pre, post, _ := strings.Cut(text, quote)
	numeric := func(r rune) bool { return (r >= '0' && r <= '9') || strings.ContainsRune("+.-", r) }
	frag := []rune(strings.Map(plainNumber, quote))
	left, right := []rune(strings.Map(plainNumber, pre)), []rune(strings.Map(plainNumber, post))
	if len(left) > 0 && numeric(left[len(left)-1]) && numeric(frag[0]) || len(right) > 0 && (numeric(right[0]) || right[0] == '%') && numeric(frag[len(frag)-1]) {
		return nil
	}
	if strings.ContainsRune(string(frag), '%') {
		return nil
	}
	digits := strings.FieldsFunc(string(frag), func(r rune) bool { return !numeric(r) })
	if len(digits) != 1 || digits[0] == string(frag) || strings.HasPrefix(strings.TrimSpace(strings.Map(plainNumber, post)), "%") {
		return nil
	}
	return scoreNumber(digits[0])
}

type scoreResult struct {
	items        []M
	totals       []M
	rows         map[int][]M
	notes        []string
	pending      []string
	amount       *big.Rat
	unidentified map[int]int // unconfirmed rows by actual column
}

// A partial score has a checked layout, including the full row/column
// coverage pass. Only the independently anchored items may still be reviewed.
// A structural error returns no scoreResult at all.
type partialScoreError struct{ error }

func (e *partialScoreError) Unwrap() error { return e.error }

func (t *nativeTable) pendingScoreItem(g scoreGroup, n int, err error) M {
	item, actual := t.cell(n, g.Item), t.anchor(n, g.Actual)
	refs := []M{t.reference(item)}
	for _, col := range append([]int{g.Actual, g.Limit, g.Group, g.Deduction, g.Weight, g.Choice}, g.Levels...) {
		if ref := t.reference(t.cell(n, col)); ref != nil {
			refs = append(refs, ref)
		}
	}
	return M{"row": n, "cell": fmt.Sprintf("R%dC%d", n, g.Actual), "item": item.text, "position": t.index[n].src.seg["locator_label"],
		"pending": true, "reason": err.Error(), "actual": exactScore(cellNumber(actual)), "limit": "", "citations": refs}
}

func (out *scoreResult) difference(row M, msg string) {
	row["differences"] = append(stringsOf(row["differences"]), msg)
	out.notes = append(out.notes, msg)
}

// Match the full set of captions to actual header labels. A checked glyph
// between two labels is ambiguous unless the other marks fix the layout.
// Do not use the score itself to guess the selected grade.
func positionedScoreChoice(text string, marks [][]int, labels []string) (int, error) {
	const delimiters = " \t\r\n　，,、；;。"
	first := strings.Trim(text[:marks[0][0]], delimiters)
	last := strings.Trim(text[marks[len(marks)-1][1]:], delimiters)
	if (first == "") == (last == "") {
		return -1, errors.New("勾选符与等级文字的前后位置不明确")
	}
	indices := make(map[string]int, len(labels))
	for i, label := range labels {
		if _, exists := indices[label]; exists || label == "" {
			return -1, errors.New("等级表头无法唯一定位")
		}
		indices[label] = i
	}
	chosen := -1
	for i, span := range marks {
		start, end := span[1], len(text)
		if first != "" {
			start, end = 0, span[0]
			if i > 0 {
				start = marks[i-1][1]
			}
		} else if i+1 < len(marks) {
			end = marks[i+1][0]
		}
		label := strings.Trim(text[start:end], delimiters)
		index, ok := indices[label]
		if !ok {
			return -1, errors.New("选项文字缺失、重复或无法对应等级列")
		}
		delete(indices, label)
		switch scanState(text[span[0]:span[1]]) {
		case "checked":
			if chosen >= 0 {
				return -1, errors.New("同时勾选多个等级")
			}
			chosen = index
		case "unchecked":
		default:
			return -1, errors.New("选项状态无法确认")
		}
	}
	if chosen < 0 {
		return -1, errors.New("未勾选任何等级")
	}
	return chosen, nil
}

func scoreCheckChoice(c *gridCell, labels []string, layered bool) (int, error) {
	if c == nil || c.text == "" {
		return -1, errors.New("未填选项")
	}
	marks := selectionMark.FindAllStringIndex(c.text, -1)
	if layered && c.pending {
		return -1, errors.New("评分选项原件待核")
	}
	if layered && len(marks) > 0 {
		return positionedScoreChoice(c.text, marks, labels)
	}
	label := strings.TrimSpace(c.text)
	if len(marks) > 0 {
		label = ""
		for i, m := range marks {
			glyph := c.text[m[0]:m[1]]
			switch glyph {
			case unknownSelection, "[?]":
				return -1, errors.New("选项状态无法确认")
			case "☐", "□", "▢", "❑", "❒", "[ ]":
				continue
			}
			end := len(c.text)
			if i+1 < len(marks) {
				end = marks[i+1][0]
			}
			if label != "" {
				return -1, errors.New("同时勾选多个等级")
			}
			label = strings.TrimSpace(c.text[m[1]:end])
			if label == "" {
				return -1, errors.New("勾选等级缺少对应文字")
			}
		}
		if label == "" {
			return -1, errors.New("未勾选任何等级")
		}
	}
	for i, s := range labels {
		if label == s {
			return i, nil
		}
	}
	return -1, errors.New("选项无法对应等级列")
}

func (t *nativeTable) groupColumns(m tableMapping, g scoreGroup, actuals map[int]bool) ([]string, error) {
	if g.Item < 1 || g.Actual < 1 || g.Item == g.Actual || len(g.Rows) == 0 ||
		(g.Limit == 0 && len(g.Caps) == 0 && len(g.Levels) == 0) ||
		(len(g.Caps) > 0 && (len(g.Caps) != len(g.Rows) || g.Limit != 0)) ||
		(g.Choice > 0 && len(g.Levels) == 0) || (g.Weight > 0) != (m.Calculation == "weighted") {
		return nil, invalidResult("validation_failed", "table_group_schema_invalid", "计分组缺少必要列映射或配置冲突", "计分组缺少独立的指标、分值上限、权重或实际得分映射")
	}
	used := map[int]bool{}
	cols := []int{g.Item, g.Actual, g.Choice, g.Limit, g.Deduction, g.Subtotal, g.Weight, g.Group}
	cols = append(cols, g.Levels...)
	for _, col := range cols {
		if col == 0 {
			continue
		}
		label, _ := t.heading(m.Headers, col)
		if col < 1 || used[col] || label == "" || col != g.Actual && actuals[col] {
			return nil, invalidResult("validation_failed", "table_group_col_invalid", "评分列重复、越界或未绑定有效表头", "评分列重复、越界或未绑定表头")
		}
		used[col] = true
	}
	var labels []string
	for _, col := range g.Levels {
		label, c := t.heading(m.Headers, col)
		if c == nil || c.col != col || c.lastCol != col || has(labels, label) {
			return nil, invalidResult("validation_failed", "table_level_header_invalid", "档位列表头跨列或重名无法唯一定位", "等级表头无法唯一定位")
		}
		labels = append(labels, label)
	}
	return labels, nil
}

func (t *nativeTable) scoreItem(out *scoreResult, m tableMapping, g scoreGroup, labels []string, idx int, item, actual *gridCell) (*big.Rat, M, error) {
	n := g.Rows[idx]
	val := cellNumber(actual)
	key := fmt.Sprintf("R%dC%d", n, g.Actual)
	if val == nil {
		return nil, nil, invalidResult("validation_failed", "table_actual_value_invalid", "实得分单元格为空、公式待核或非纯数值", fmt.Sprintf("%s 得分为空、公式未核实或非明确数值", key))
	}
	row := M{"row": n, "cell": key, "item": item.text, "actual": exactScore(val), "position": t.index[n].src.seg["locator_label"]}
	refs := []M{t.reference(item), t.reference(actual)}
	if group := t.cell(n, g.Group); group != nil && group.text != "" {
		row["group"] = group.text
		row["group_cell"] = group.ref()
		refs = append(refs, t.reference(group))
	}
	var limit *big.Rat
	if g.Limit > 0 {
		c := t.cell(n, g.Limit)
		limit = cellNumber(c)
		if limit == nil || c.col != g.Limit {
			return nil, nil, invalidResult("validation_failed", "table_limit_cell_invalid", "分值上限单元格缺失、跨列或非纯数值", fmt.Sprintf("%s 的上限无法定位", key))
		}
		refs = append(refs, t.reference(c))
	} else if len(g.Caps) > 0 || capPhrase.MatchString(item.text) {
		var quote string
		if len(g.Caps) > 0 {
			quote = g.Caps[idx]
		} else if !item.pending {
			// A grid of levels may also state a maximum in the rubric.
			quote = embeddedCap(item.text)
		}
		limit = quotedCap(item.text, quote)
		if limit == nil {
			return nil, nil, invalidResult("citation_mismatch", "table_cap_quote_invalid", "指标内置上限引文缺失、重复、截断或无边界", fmt.Sprintf("%s 无法从指标原文唯一确认分值上限，请核对原件", key))
		}
		row["limit_quote"] = quote
	}
	var matched []string
	var gradeValues []*big.Rat
	var levels []M
	deriveLimit := limit == nil
	for j, col := range g.Levels {
		c := t.cell(n, col)
		points := cellNumber(c)
		if points == nil || c.col != col {
			return nil, nil, invalidResult("validation_failed", "table_level_value_invalid", "档位分值单元格缺失或非纯数值", fmt.Sprintf("%s 的档位分值缺失或不明确", key))
		}
		if points.Cmp(val) == 0 {
			matched = append(matched, labels[j])
		}
		gradeValues = append(gradeValues, points)
		levels = append(levels, M{"label": labels[j], "score": exactScore(points), "cell": c.ref()})
		if !deriveLimit && points.Cmp(limit) > 0 {
			return nil, nil, invalidResult("validation_failed", "table_level_above_limit", "档位分高于原表标明的分值上限", fmt.Sprintf("%s 档位分与原表上限冲突，请核对评分口径", key))
		}
		if deriveLimit && (limit == nil || points.Cmp(limit) > 0) {
			limit = points
		}
	}
	if limit == nil || limit.Sign() < 0 {
		return nil, nil, invalidResult("validation_failed", "table_limit_negative", "分值上限为负数或无效", fmt.Sprintf("%s 的分值上限无效", key))
	}
	row["limit"] = exactScore(limit)
	if val.Sign() < 0 || val.Cmp(limit) > 0 {
		out.difference(row, key+" 实得分超出范围")
	}
	if len(labels) > 0 {
		row["levels"] = levels
		if g.Choice > 0 {
			c := t.cell(n, g.Choice)
			layered := t.index[n].src.layered
			chosen, err := scoreCheckChoice(c, labels, layered)
			if layered && c != nil && (c.row != n || c.lastRow != n || c.col != g.Choice || c.lastCol != g.Choice) {
				err = errors.New("合并选项无法唯一对应当前指标和等级列，请核对原表")
			}
			if err != nil {
				row["pending"], row["reason"] = true, key+" "+err.Error()
				out.pending = append(out.pending, str(row, "reason"))
			} else {
				row["level"], row["level_source"] = labels[chosen], "selected"
				refs = append(refs, t.reference(c))
				if gradeValues[chosen].Cmp(val) != 0 {
					out.difference(row, key+" 填写等级与实际得分不一致")
				}
			}
		} else if len(matched) == 1 {
			row["level"], row["level_source"] = matched[0], "derived"
		} else if len(matched) == 0 {
			out.difference(row, key+" 实际得分不对应任何档位")
		} else {
			row["pending"], row["reason"] = true, key+" 同分对应多个等级，无法唯一推导"
			out.pending = append(out.pending, str(row, "reason"))
		}
		for i, label := range labels {
			if str(row, "level") == label {
				_, header := t.heading(m.Headers, g.Levels[i])
				refs = append(refs, t.reference(header), t.reference(t.cell(n, g.Levels[i])))
			}
		}
	}
	if g.Deduction > 0 {
		c := t.cell(n, g.Deduction)
		deducted := cellNumber(c)
		if deducted == nil {
			return nil, nil, invalidResult("validation_failed", "table_deduction_invalid", "扣分单元格缺失或非纯数值", fmt.Sprintf("%s 扣分不明确", key))
		}
		row["deduction"] = exactScore(deducted)
		refs = append(refs, t.reference(c))
		if deducted.Sign() < 0 || new(big.Rat).Sub(limit, deducted).Cmp(val) != 0 {
			out.difference(row, key+" 分值上限减扣分与实得分不一致")
		}
	}
	contribution := val
	if m.Calculation == "weighted" {
		c := t.cell(n, g.Weight)
		if c == nil || c.row != n || c.lastRow != n || c.pending || limit.Sign() == 0 {
			return nil, nil, invalidResult("validation_failed", "table_weight_cell_invalid", "权重单元格缺失、跨行、待核或上限为零", fmt.Sprintf("%s 权重或分母不明确", key))
		}
		s := strings.Map(plainNumber, c.text)
		w := scoreNumber(strings.TrimSuffix(s, "%"))
		if w == nil {
			return nil, nil, invalidResult("validation_failed", "table_weight_value_invalid", "权重无法解析为数值", fmt.Sprintf("%s 权重不是有效分值", key))
		}
		if c.percent {
			w.Mul(w, big.NewRat(100, 1))
		}
		if w.Sign() < 0 || w.Cmp(big.NewRat(100, 1)) > 0 {
			return nil, nil, invalidResult("validation_failed", "table_weight_value_invalid", "权重数值超出 0–100 有效范围", fmt.Sprintf("%s 权重不是有效分值", key))
		}
		row["weight"] = exactScore(w)
		contribution = new(big.Rat).Mul(w, new(big.Rat).Quo(val, limit))
		row["weighted"] = exactScore(contribution)
		refs = append(refs, t.reference(c))
	}
	row["citations"] = refs
	return contribution, row, nil
}

// SUM ranges are never executed. Check that each intended numeric source is
// referenced exactly once, without overlapping ranges, foreign values or holes.
func (t *nativeTable) formulaCovers(c *gridCell, targets map[*gridCell]*big.Rat) bool {
	if len(c.sums) == 0 {
		return true
	}
	seen := map[*gridCell]bool{}
	for _, v := range c.sums {
		if v[0] < 1 || v[1] < 1 || v[2] < v[0] || v[3] < v[1] || v[2] > 1048576 || v[3] > 16384 {
			return false
		}
		start := sort.Search(len(t.rows), func(i int) bool { return t.rows[i].n >= v[0] })
		for _, r := range t.rows[start:] {
			if r.n > v[2] {
				break
			}
			for _, field := range r.cells {
				if field.col < v[1] || field.col > v[3] || field.text == "" && !field.pending {
					continue
				}
				amount := targets[field]
				raw := cellNumber(field)
				if amount == nil && raw == nil && !field.pending {
					continue
				}
				if amount == nil || seen[field] || raw == nil || raw.Cmp(amount) != 0 {
					return false
				}
				seen[field] = true
			}
		}
	}
	return len(seen) == len(targets)
}

func (t *nativeTable) checkTotal(out *scoreResult, c *gridCell, targets map[*gridCell]*big.Rat, title string, subtotals map[*gridCell]*big.Rat) {
	expected := new(big.Rat)
	for _, v := range targets {
		expected.Add(expected, v)
	}
	raw := cellNumber(c)
	item := M{"kind": title, "cell": c.ref(), "computed": exactScore(expected), "recorded": exactScore(raw), "citation": t.reference(c)}
	if raw == nil {
		out.pending = append(out.pending, c.ref()+" "+title+"缺少有效数值或公式缓存")
	} else if raw.Cmp(expected) != 0 {
		out.difference(item, c.ref()+" "+title+"与明细复算不符")
	}
	if len(c.sums) > 0 {
		item["formula"] = true
		matched := t.formulaCovers(c, targets)
		if !matched && len(subtotals) > 0 {
			matched = t.formulaCovers(c, subtotals)
		}
		item["formula_matches"] = matched
		if !matched {
			out.difference(item, c.ref()+" 求和引用漏项、重复或含其他数值")
		}
	}
	out.totals = append(out.totals, item)
}

// A vertically merged indicator does not by itself create a second score.
// A separate numeric limit/level on the continuation row does require review.
func (t *nativeTable) scoreBasis(n int, g scoreGroup, item *gridCell) bool {
	for _, col := range append([]int{g.Limit, g.Weight, g.Deduction}, g.Levels...) {
		if c := t.anchor(n, col); c != nil && c != item && (cellNumber(c) != nil || c.pending || len(c.sums) > 0) {
			return true
		}
	}
	return item != nil && item.row == n && embeddedCap(item.text) != ""
}

func scoreTotalLabel(text string) bool {
	label := strings.TrimRight(strings.Join(strings.Fields(text), ""), "：:")
	if i := strings.IndexAny(label, "（("); i >= 0 {
		label = label[:i]
	}
	return has([]string{"合计", "总计", "共计", "总分", "总得分", "汇总", "总评分", "合计得分"}, label)
}

func (t *nativeTable) score(m tableMapping) (*scoreResult, error) {
	out := &scoreResult{amount: new(big.Rat), rows: map[int][]M{}, unidentified: map[int]int{}}
	var rowErr error
	entries, groupTotals := map[*gridCell]*big.Rat{}, map[*gridCell]*big.Rat{}
	var total *gridCell
	if len(m.Total) == 2 {
		total = t.anchor(m.Total[0], m.Total[1])
	}
	weights := new(big.Rat)
	covered := 0
	used := map[int]bool{}
	for _, g := range m.Groups {
		if used[g.Actual] {
			return nil, invalidResult("validation_failed", "table_actual_col_duplicate", "同一实际得分列被多个计分组复用", "同一实际得分列不能重复计入不同计分组")
		}
		used[g.Actual] = true
	}
	for _, g := range m.Groups {
		labels, err := t.groupColumns(m, g, used)
		if err != nil {
			return nil, err
		}
		if len(m.Total) == 2 && (g.Actual == m.Total[1] || g.Subtotal == m.Total[1]) && m.Total[0] <= g.Rows[len(g.Rows)-1] {
			return nil, invalidResult("validation_failed", "table_total_overlaps_rows", "总分位置落在明细行范围内", "总分不能替代未核验的实际得分或小计")
		}
		amounts := map[*gridCell]*big.Rat{}
		failed := map[int]bool{}
		openSubtotal := map[*gridCell]bool{}
		last := m.Headers[len(m.Headers)-1]
		for j, n := range g.Rows {
			if n <= last || t.index[n] == nil {
				return nil, invalidResult("validation_failed", "table_score_row_invalid", "计分行号越界、错序、重复或落入表头", "计分行缺失、错序或重复")
			}
			last = n
			item, cell := t.cell(n, g.Item), t.anchor(n, g.Actual)
			if item == nil || item.text == "" || item.lastCol >= g.Actual && item.col <= g.Actual {
				return nil, invalidResult("validation_failed", "table_item_cell_missing", "计分行缺少独立可定位的指标单元格", fmt.Sprintf("第 %d 行缺少可定位的指标", n))
			}
			if t.cell(n, g.Actual) != cell || cell != nil && (cell == total || entries[cell] != nil) {
				return nil, invalidResult("validation_failed", "table_score_cell_overlap", "得分单元格重复或与总分格重叠", "得分格重复或与总分重叠")
			}
			// A later failure (e.g. a missing deduction) cannot leave an
			// earlier discrepancy in the table summary without its item.
			one := scoreResult{}
			amount, row, err := t.scoreItem(&one, m, g, labels, j, item, cell)
			if err != nil {
				if rowErr == nil {
					rowErr = err
				}
				failed[n] = true
				if (cell == nil || cell.text == "" && !cell.pending) && !t.scoreBasis(n, g, item) {
					out.unidentified[g.Actual]++
					out.pending = append(out.pending, fmt.Sprintf("R%dC%d 缺少独立计分依据，无法确认该行是否属于评分明细", n, g.Actual))
					continue
				}
				out.items = append(out.items, t.pendingScoreItem(g, n, err))
				out.pending = append(out.pending, err.Error())
				continue
			}
			out.notes = append(out.notes, one.notes...)
			out.pending = append(out.pending, one.pending...)
			amounts[cell], entries[cell] = amount, amount
			out.amount.Add(out.amount, amount)
			if m.Calculation == "weighted" {
				weights.Add(weights, scoreNumber(str(row, "weight")))
			}
			out.items = append(out.items, row)
			if !flag(row, "pending") {
				out.rows[n] = append(out.rows[n], pick(row, "cell", "actual", "limit", "level", "level_source", "weighted", "differences"))
			}
		}
		bySubtotal := map[*gridCell]map[*gridCell]*big.Rat{}
		if g.Subtotal > 0 {
			for _, n := range g.Rows {
				sub := t.cell(n, g.Subtotal)
				if sub == nil || sub.col != g.Subtotal {
					return nil, invalidResult("validation_failed", "table_subtotal_cell_missing", "计分明细缺少对应小计单元格", fmt.Sprintf("R%dC%d 缺少对应小计", n, g.Actual))
				}
				if failed[n] {
					openSubtotal[sub] = true
					continue
				}
				if bySubtotal[sub] == nil {
					bySubtotal[sub] = map[*gridCell]*big.Rat{}
				}
				field := t.anchor(n, g.Actual)
				bySubtotal[sub][field] = amounts[field]
			}
		}
		for _, r := range t.rows {
			c := t.anchor(r.n, g.Actual)
			subject := t.cell(r.n, g.Item)
			// A footer covering this physical score column cannot excuse
			// a missing score in an adjacent lane on the same row.
			independent := subject != nil && subject != total && subject.text != "" && (subject.lastCol < g.Actual || subject.col > g.Actual)
			if r.n <= m.Headers[len(m.Headers)-1] {
				if c != nil && (cellNumber(c) != nil || c.pending) && subject != nil && c != total ||
					independent && r.n > m.Headers[0] && t.scoreBasis(r.n, g, subject) {
					return nil, invalidResult("validation_failed", "table_header_contains_score", "表头区域包含疑似实得分数值行", fmt.Sprintf("R%dC%d 被列作表头或额外信息，需核对得分起始行", r.n, g.Actual))
				}
				continue
			}
			// Check both directions. The actual column may precede the item.
			// A full-width footer or repeated placeholder has no separate score.
			isTotal := total != nil && t.cell(r.n, g.Actual) == total
			if isTotal && independent && !scoreTotalLabel(subject.text) && t.scoreBasis(r.n, g, subject) {
				return nil, invalidResult("validation_failed", "table_total_contains_score", "疑似评分明细被当作总分", fmt.Sprintf("%s 同行有独立计分依据，不能确认总分范围", total.ref()))
			}
			isSubtotalFooter := total != nil && g.Subtotal > 0 && t.cell(r.n, g.Subtotal) == total && independent && scoreTotalLabel(subject.text)
			needsScore := independent && (subject.row == r.n || t.scoreBasis(r.n, g, subject))
			if !failed[r.n] && c == nil && needsScore && !isTotal && !isSubtotalFooter {
				return nil, errors.Join(rowErr, invalidResult("validation_failed", "table_item_missing_score", "存在指标行但得分列缺少对应实得分", fmt.Sprintf("R%dC%d 有指标但未取得得分", r.n, g.Actual)))
			}
			if !failed[r.n] && c != nil && c != total && amounts[c] == nil && (c.pending || cellNumber(c) != nil || len(c.sums) > 0 || needsScore && c.text != subject.text) {
				return nil, errors.Join(rowErr, invalidResult("validation_failed", "table_actual_cell_unverified", "得分列存在未逐项核验的单元格", fmt.Sprintf("%s 在得分列中未逐项核验", c.ref())))
			}
			if g.Subtotal == 0 {
				continue
			}
			sub := t.anchor(r.n, g.Subtotal)
			if openSubtotal[sub] {
				out.pending = append(out.pending, sub.ref()+" 小计包含待核明细，未复算")
				continue
			}
			if sub == nil || sub == total || cellNumber(sub) == nil && !sub.pending {
				continue
			}
			fields := bySubtotal[sub]
			if len(fields) == 0 || groupTotals[sub] != nil {
				return nil, invalidResult("validation_failed", "table_subtotal_scope_invalid", "小计单元格覆盖明细范围不明确或冲突", fmt.Sprintf("%s 小计范围不明确", sub.ref()))
			}
			t.checkTotal(out, sub, fields, "小计", nil)
			groupTotals[sub] = cellNumber(sub)
			covered += len(fields)
		}
		if g.Subtotal > 0 {
			for field := range amounts {
				sub := t.cell(field.row, g.Subtotal)
				if sub == nil || !openSubtotal[sub] && groupTotals[sub] == nil {
					return nil, invalidResult("validation_failed", "table_subtotal_value_missing", "小计单元格缺少有效数值", fmt.Sprintf("%s 缺少对应小计", field.ref()))
				}
			}
		}
	}
	if rowErr == nil && m.Calculation == "weighted" && weights.Cmp(big.NewRat(100, 1)) != 0 {
		return nil, invalidResult("validation_failed", "table_weight_sum_invalid", "各项权重之和不等于 100%", "各项权重之和不等于 100%，请核对权重单位和计分范围")
	}
	if covered != len(entries) {
		groupTotals = nil
	}
	if rowErr != nil {
		out.amount = nil
		if total != nil {
			out.pending = append(out.pending, total.ref()+" 总分包含待核明细，未复算")
		}
	} else if total != nil {
		t.checkTotal(out, total, entries, "总分", groupTotals)
	}
	for _, r := range t.rows {
		for _, c := range r.cells {
			if c.pending || (len(c.sums) > 0 && c != total && groupTotals[c] == nil) {
				out.pending = append(out.pending, c.ref()+" 公式未独立核实")
			}
		}
	}
	if rowErr != nil {
		return out, &partialScoreError{rowErr}
	}
	return out, nil
}
