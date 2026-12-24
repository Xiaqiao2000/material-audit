package main

import (
	"fmt"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"
)

const partitionInstructions = "\n当前只处理长表的一部分。rows 是本批负责的完整原始行，context_rows 只帮助识别同一表的表头、合并起点和列用途，不能重复计入。numeric_columns 是全表列。各批保持同一类型、表头与分组列定义。每组 rows 仅列本批明细，没有时给 []。total 仅在本批含总分起点时填写，其余批给 []。表头行号必须来自本次可见原文。不确定时返回 uncertain。"

// Use disjoint ownership for long tables. The repeated prefix and active merge
// origins give context only. A single unrepresentable row fails closed.
type tableWindow struct {
	rows, context []*gridRow
	result        tableMapping
}

func (t *nativeTable) symbolPrompt() string {
	if !t.layeredSymbols() {
		return symbolInstructions
	}
	return symbolInstructions + " 同列图例也可引用仅覆盖一个符号列的合并说明或末行明确标注的图例附注。row 用图例的物理起始行，附注不可充当表头。每条 quote 要保留完整定义。"
}

// Repeat a long heading through the first real table header band and any
// explicit symbol key. A final named note can also be needed by earlier
// windows. Neither owns data twice.
func (t *nativeTable) headerPrefixLimit(limit int) int {
	prefix := min(6, len(t.rows))
	scanEnd := min(limit, min(16, len(t.rows)))
	if scanEnd <= prefix {
		return prefix
	}
	nonEmptyCells := func(r *gridRow) (count, numericCount, headerHits int) {
		for _, c := range r.cells {
			txt := strings.TrimSpace(c.text)
			if txt == "" {
				continue
			}
			count++
			if cellNumber(c) != nil {
				numericCount++
			}
			if containsAny(txt, "序号", "指标", "项目", "评分", "满分", "实得", "得分", "名称", "内容", "备注", "状态", "结果", "权重", "上限", "等级", "档位", "分类", "小计", "合计", "日期", "时间", "说明", "考核", "考评", "分值", "扣分") {
				headerHits++
			}
		}
		return count, numericCount, headerHits
	}
	// If the leading 6 rows are title/banner/metadata rows (few columns or no
	// multi-column header keywords), scan downward up to row 16 to capture the
	// actual table header band so later partitions do not hit header_out_of_scope.
	foundMultiHeader := false
	for i := 0; i < prefix; i++ {
		cnt, numCnt, hits := nonEmptyCells(t.rows[i])
		if cnt >= max(2, t.width/2) && hits >= 2 && numCnt == 0 {
			foundMultiHeader = true
			break
		}
	}
	if !foundMultiHeader {
		for i := prefix; i < scanEnd; i++ {
			cnt, numCnt, hits := nonEmptyCells(t.rows[i])
			if numCnt > 0 && cnt >= max(2, t.width/2) && hits == 0 {
				// Reached numeric data rows; stop expanding prefix.
				break
			}
			if cnt >= max(2, t.width/2) && hits >= 2 && numCnt == 0 {
				prefix = i + 1
				// Include an immediate sub-header row if it has no pure numeric
				// data and carries multi-column headers or merged parent cells.
				if i+1 < scanEnd {
					nc, nn, nh := nonEmptyCells(t.rows[i+1])
					if nn == 0 && (nh >= 1 || (nc >= 2 && len(t.rows[i+1].inherited) > 0)) {
						prefix = i + 2
					}
				}
				break
			}
		}
	}
	return prefix
}

func (t *nativeTable) legendContext(limit int) (int, *gridRow) {
	prefix := t.headerPrefixLimit(limit)
	if !t.layeredSymbols() {
		return prefix, nil
	}
	// A definition may have no standalone answers at all. It still belongs
	// to the heading context, without adding a symbol to the data inventory.
	for i, r := range t.rows[:min(limit, len(t.rows))] {
		if i < prefix || r == t.rows[len(t.rows)-1] {
			continue
		}
		for _, c := range r.cells {
			if glyph := selectionMark.FindString(c.text); glyph != "" && legendClause(c.text, glyph) != "" {
				prefix = i + 1
				break
			}
		}
	}
	var footer *gridRow
	for _, series := range t.symbols {
		for i, r := range t.rows[:min(limit, len(t.rows))] {
			if r.n >= series.cells[0].row {
				break
			}
			if i < prefix {
				continue
			}
			if c := r.at(series.Column); c != nil && c.row == r.n && strings.Contains(c.text, series.Symbol) && utf8.RuneCountInString(c.text) > 1 {
				prefix = i + 1
			}
		}
		last := t.rows[len(t.rows)-1]
		if c := last.at(series.Column); c != nil && c.row == last.n && explicitLegendFooter(c.text) && legendClause(c.text, series.Symbol) != "" {
			footer = last
		}
	}
	return prefix, footer
}

func (t *nativeTable) partitions(model, base M) ([]*tableWindow, error) {
	budget := synthesisBudget(model, tablePrompt) - utf8.RuneCountInString(pack(base)) - 100
	if len(t.symbols) > 0 {
		budget -= utf8.RuneCountInString(t.symbolPrompt())
	}
	sizes := map[int]int{}
	n := 0
	for _, r := range t.rows {
		sizes[r.n] = utf8.RuneCountInString(pack(r.input())) + 1
		n += sizes[r.n]
	}
	limit := max(24, min(512, (num(model, "max_tokens", 1600)-240)/10))
	if n <= budget && len(t.rows) <= limit {
		return []*tableWindow{{rows: t.rows}}, nil
	}
	budget -= utf8.RuneCountInString(partitionInstructions) + 40
	var out []*tableWindow
	prefix := 0
	prefixLimit, footer := t.legendContext(limit)
	// The prefix is bounded by the input budget, never by chopping cell text.
	size := 0
	for _, r := range t.rows {
		if prefix >= prefixLimit || size+sizes[r.n] > budget/3 {
			break
		}
		size += sizes[r.n]
		prefix++
	}
	if prefix == 0 {
		return nil, &tableValidationError{
			validationIssue: invalidResult("input_limit", "table_header_over_budget", "首行过长，无法为长表各批提供完整表头", ""),
			rowStart:        t.rows[0].n, rowEnd: t.rows[0].n,
		}
	}
	for start := 0; start < len(t.rows); {
		win := &tableWindow{}
		room := budget
		if footer != nil {
			room -= sizes[footer.n]
		}
		refs := map[int]bool{}
		add := func(r *gridRow) {
			if !refs[r.n] {
				refs[r.n] = true
				room -= sizes[r.n]
				win.context = append(win.context, r)
			}
		}
		for _, r := range t.rows[:min(prefix, start)] {
			add(r)
		}
		for _, r := range t.rows[start:] {
			if len(win.rows) >= limit {
				break
			}
			need := sizes[r.n]
			if r == footer {
				need = 0 // Reserved once, whether owned or repeated for context.
			}
			extra := map[int]bool{}
			for _, origin := range r.inherited {
				if origin.row < t.rows[start].n && !refs[origin.row] && !extra[origin.row] {
					extra[origin.row] = true
					need += sizes[origin.row]
				}
			}
			if need > room {
				break
			}
			for _, origin := range r.inherited {
				if extra[origin.row] {
					add(t.index[origin.row])
				}
			}
			if r != footer {
				room -= sizes[r.n]
			}
			win.rows = append(win.rows, r)
		}
		if len(win.rows) == 0 {
			row := t.rows[start].n
			return nil, &tableValidationError{
				validationIssue: invalidResult("input_limit", "table_row_over_budget", "表格行及其表头、合并起点超出上下文", fmt.Sprintf("第 %d 行及其表头、合并起点超出上下文，未截断", row)),
				rowStart:        row, rowEnd: row,
			}
		}
		if footer != nil && win.rows[len(win.rows)-1] != footer {
			win.context = append(win.context, footer)
		}
		out = append(out, win)
		start += len(win.rows)
	}
	return out, nil
}

func (w *tableWindow) check(m tableMapping, t *nativeTable) error {
	owned := map[int]bool{}
	visible := map[int]bool{}
	for _, r := range w.context {
		visible[r.n] = true
	}
	for _, r := range w.rows {
		owned[r.n] = true
		visible[r.n] = true
	}
	for _, n := range m.Headers {
		if !visible[n] {
			return invalidResult("validation_failed", "table_win_header_out_of_scope", "长表批次引用了不可见表头行", "引用了本批未提供的表头")
		}
	}
	if t.layeredSymbols() {
		for _, l := range m.Legends {
			if l.Row != 0 && !visible[l.Row] {
				return invalidResult("validation_failed", "table_win_header_out_of_scope", "长表批次引用了不可见图例行", "引用了本批未提供的图例")
			}
		}
	}
	if len(m.Total) > 0 && !owned[m.Total[0]] {
		return invalidResult("validation_failed", "table_win_total_cross_batch", "长表总分引用跨批次", "总分引用跨批")
	}
	if m.Kind != "score" {
		return nil
	}
	for _, g := range m.Groups {
		if g.Rows == nil || len(g.Caps) > 0 && len(g.Caps) != len(g.Rows) {
			return invalidResult("validation_failed", "table_win_group_rows_invalid", "长表计分组缺少逐行映射或上限不对齐", "长表计分组缺少逐行映射")
		}
		last := m.Headers[len(m.Headers)-1]
		included := map[int]bool{}
		for _, n := range g.Rows {
			if !owned[n] || n <= last || t.cell(n, g.Actual) != t.anchor(n, g.Actual) {
				return invalidResult("validation_failed", "table_win_score_row_invalid", "长表得分行跨批、缺起点或错序重复", "得分引用跨批、缺失或重复")
			}
			last = n
			included[n] = true
		}
		for _, r := range w.rows {
			if c := t.anchor(r.n, g.Actual); c != nil && cellNumber(c) != nil && !included[r.n] && !(len(m.Total) == 2 && m.Total[0] == r.n && m.Total[1] == g.Actual) {
				return invalidResult("validation_failed", "table_win_score_omitted", "长表批次存在漏核得分单元格", fmt.Sprintf("%s 漏核得分", c.ref()))
			}
		}
	}
	return nil
}

func cloneTableMapping(m tableMapping) tableMapping {
	out := m
	if m.Legends != nil {
		out.Legends = slices.Clone(m.Legends)
	}
	if m.Auxiliary != nil {
		out.Auxiliary = slices.Clone(m.Auxiliary)
	}
	if m.Headers != nil {
		out.Headers = slices.Clone(m.Headers)
	}
	if m.Total != nil {
		out.Total = slices.Clone(m.Total)
	}
	if m.Groups != nil {
		out.Groups = make([]scoreGroup, len(m.Groups))
		for i, g := range m.Groups {
			gc := g
			if g.Levels != nil {
				gc.Levels = slices.Clone(g.Levels)
			}
			if g.Rows != nil {
				gc.Rows = slices.Clone(g.Rows)
			}
			if g.Caps != nil {
				gc.Caps = slices.Clone(g.Caps)
			}
			out.Groups[i] = gc
		}
	}
	return out
}

// lockedTableSchema extracts the immutable Batch-1 schema (kind, headers,
// calculation, auxiliary columns, legends, and column-only group definitions
// without row/cap payloads) so partitions 2..K stay locked to Batch 1.
func lockedTableSchema(m tableMapping) M {
	cloned := cloneTableMapping(m)
	groups := make([]M, 0, len(cloned.Groups))
	for _, g := range cloned.Groups {
		entry := M{"item": g.Item, "actual": g.Actual}
		if g.Limit > 0 {
			entry["limit"] = g.Limit
		}
		if len(g.Levels) > 0 {
			entry["levels"] = g.Levels
		}
		if g.Choice > 0 {
			entry["choice"] = g.Choice
		}
		if g.Deduction > 0 {
			entry["deduction"] = g.Deduction
		}
		if g.Weight > 0 {
			entry["weight"] = g.Weight
		}
		if g.Subtotal > 0 {
			entry["subtotal"] = g.Subtotal
		}
		if g.Group > 0 {
			entry["group"] = g.Group
		}
		groups = append(groups, entry)
	}
	headers := cloned.Headers
	if headers == nil {
		headers = []int{}
	}
	aux := cloned.Auxiliary
	if aux == nil {
		aux = []int{}
	}
	schema := M{
		"kind":                  cloned.Kind,
		"headers":               headers,
		"other_numeric_columns": aux,
	}
	if cloned.Calculation != "" {
		schema["calculation"] = cloned.Calculation
	}
	if len(cloned.Legends) > 0 {
		schema["legends"] = cloned.Legends
	}
	if len(groups) > 0 {
		schema["groups"] = groups
	}
	return schema
}

// applyLockedSchemaContext attaches the Batch-1 locked schema to a follow-up
// partition's window and ensures every discovered header row is visible in
// w.context (without duplicating any row owned by w.rows).
func applyLockedSchemaContext(t *nativeTable, w *tableWindow, input M, m tableMapping) M {
	out := merge(M{}, input)
	out["locked_schema"] = lockedTableSchema(m)
	if t == nil || w == nil || len(m.Headers) == 0 {
		return out
	}
	visible := map[int]bool{}
	for _, r := range w.rows {
		visible[r.n] = true
	}
	for _, r := range w.context {
		visible[r.n] = true
	}
	added := false
	for _, h := range m.Headers {
		if !visible[h] {
			if row := t.index[h]; row != nil {
				w.context = append(w.context, row)
				visible[h] = true
				added = true
			}
		}
	}
	if added {
		sort.Slice(w.context, func(i, j int) bool { return w.context[i].n < w.context[j].n })
		raw := make([]M, 0, len(w.context))
		for _, r := range w.context {
			raw = append(raw, r.input())
		}
		out["context_rows"] = raw
	}
	return out
}

func joinTableWindows(parts []*tableWindow) (tableMapping, error) {
	var out tableMapping
	for i, w := range parts {
		m := w.result
		if m.Kind == "uncertain" {
			return cloneTableMapping(m), nil
		}
		if i == 0 {
			out = cloneTableMapping(m)
			continue
		}
		conflict := func(code, label, msg string) error {
			e := &tableValidationError{validationIssue: invalidResult("validation_failed", code, label, msg), batch: i + 1}
			if len(w.rows) > 0 {
				e.rowStart, e.rowEnd = w.rows[0].n, w.rows[len(w.rows)-1].n
			}
			return e
		}
		const layout = "长表各批对表头、用途或计分方式的判断不一致"
		switch {
		case !slices.Equal(m.Legends, out.Legends):
			return out, conflict("table_join_legends_mismatch", "长表各批对符号图例的判断不一致", "")
		case m.Kind != out.Kind:
			return out, conflict("table_join_kind_mismatch", "长表各批的表格用途不一致", layout)
		case !slices.Equal(m.Headers, out.Headers):
			return out, conflict("table_join_headers_mismatch", "长表各批的表头不一致", layout)
		case !slices.Equal(m.Auxiliary, out.Auxiliary):
			return out, conflict("table_join_numeric_mismatch", "长表各批的非计分数值列不一致", layout)
		case m.Calculation != out.Calculation:
			return out, conflict("table_join_calculation_mismatch", "长表各批的计分方式不一致", layout)
		case len(m.Groups) != len(out.Groups):
			return out, conflict("table_join_groups_mismatch", "长表各批的计分组数量不一致", layout)
		}
		if len(m.Total) > 0 {
			if len(out.Total) > 0 {
				return out, conflict("table_join_multiple_totals", "长表出现多个总分起点", "")
			}
			out.Total = slices.Clone(m.Total)
		}
		for j, g := range m.Groups {
			if len(g.Caps) > 0 && len(g.Caps) != len(g.Rows) {
				return out, conflict("table_join_caps_mismatch", "长表批次上限与得分行不对齐", "")
			}
			a, b := out.Groups[j], g
			a.Rows, a.Caps, b.Rows, b.Caps = nil, nil, nil, nil
			if pack(a) != pack(b) {
				return out, conflict("table_join_columns_mismatch", "长表各批的得分、上限或档位列不一致", "")
			}
			p := &out.Groups[j]
			if len(p.Caps) == 0 && len(g.Caps) > 0 {
				if len(p.Rows) > 0 {
					p.Caps = make([]string, len(p.Rows))
				}
				p.Caps = append(p.Caps, g.Caps...)
			} else if len(p.Caps) > 0 {
				if len(g.Caps) > 0 {
					p.Caps = append(p.Caps, g.Caps...)
				} else if len(g.Rows) > 0 {
					p.Caps = append(p.Caps, make([]string, len(g.Rows))...)
				}
			}
			p.Rows = append(p.Rows, g.Rows...)
		}
	}
	return out, nil
}

func (t *nativeTable) mappingJobs(report, model M) ([]tableJob, func(M) error, error) {
	base := M{"task": "table_map", "table": t.id, "contract": t.contract, "width": t.width, "numeric_columns": t.numberColumns()}
	if len(t.symbols) > 0 {
		base["symbol_columns"] = t.symbols
	}
	windows, err := t.partitions(model, base)
	if err != nil {
		pendingTable(report, err.Error())
		return nil, nil, err
	}
	var jobs []tableJob
	// Only a single complete window can validate the arithmetic before
	// commit. A split table must first reconcile its independent mappings.
	var singleScore *scoreResult
	var scoreErr error
	prompt := tablePrompt
	if len(t.symbols) > 0 {
		prompt += t.symbolPrompt()
	}
	if len(windows) > 1 {
		prompt += partitionInstructions
	}
	for i, w := range windows {
		var sources []passage
		input := merge(M{}, base)
		for idx, rows := range [][]*gridRow{w.rows, w.context} {
			if len(rows) == 0 {
				continue
			}
			var raw []M
			for _, r := range rows {
				raw = append(raw, r.input())
				sources = append(sources, r.src)
			}
			input[[]string{"rows", "context_rows"}[idx]] = raw
		}
		loc := tableTrace{batch: i + 1, batches: len(windows), rowStart: w.rows[0].n, rowEnd: w.rows[len(w.rows)-1].n}
		var validated tableMapping
		jobs = append(jobs, tableJob{trace: loc, prompt: prompt, input: input, sources: sources, validate: func(reply M) error {
			m, err := t.mapping(reply)
			if err != nil {
				return err
			}
			if m.Kind == "score" && t.contract {
				return invalidResult("validation_failed", "table_contract_score_forbidden", "合同评分标准不能标为实得分表", "合同不能填报实际得分")
			}
			// Use one physical column order for validation, joining and display.
			sort.Slice(m.Groups, func(i, j int) bool { return m.Groups[i].Actual < m.Groups[j].Actual })
			slices.Sort(m.Auxiliary)
			validated = m
			if m.Kind == "score" {
				// Persist only the row-aligned, source-bound quotes. The cache
				// hit path checks these again against the frozen grid.
				// Joining appends rows to the first window.
				// Keep those edits out of the individual window receipt.
				reply["groups"] = slices.Clone(m.Groups)
			}
			if len(windows) > 1 {
				return w.check(m, t)
			}
			if m.Kind == "score" {
				singleScore, scoreErr = t.score(m)
				return scoreErr
			}
			return err
		}, accept: func(reply M, err error) {
			if _, partial := err.(*partialScoreError); err != nil && (!partial || reply == nil) {
				pendingTable(report, err.Error())
				return
			}
			w.result = validated
		}})
	}
	return jobs, func(checks M) error {
		if str(report, "state") == "pending" {
			return nil
		}
		m, err := joinTableWindows(windows)
		if err == nil && m.Kind == "score" && !t.contract && len(windows) > 1 {
			for i := range m.Groups {
				g := &m.Groups[i]
				if g.Limit == 0 && len(g.Caps) == len(g.Rows) {
					for j, n := range g.Rows {
						if g.Caps[j] == "" {
							if item := t.cell(n, g.Item); item != nil && !item.pending {
								g.Caps[j] = embeddedCap(item.text)
							}
						}
					}
				}
			}
		}
		if err == nil {
			if m.Kind == "score" && singleScore != nil {
				t.recordMapping(report, m, singleScore)
				err = scoreErr
			} else {
				err = t.applyMapping(report, m)
			}
		}
		if err != nil {
			pendingTable(report, err.Error())
		}
		if err != nil || slices.ContainsFunc(m.Legends, func(l symbolLegend) bool { return l.Row == 0 }) {
			// Conflicting layouts or unresolved legends need a new mapping. Individual failed
			// requests, by contrast, keep other valid windows eligible for retry.
			for _, j := range jobs {
				delete(checks, pointBatchKey(j.prompt, j.input, j.sources, model))
			}
		}
		return err
	}, nil
}
