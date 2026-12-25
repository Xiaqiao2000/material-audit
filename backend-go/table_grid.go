package main

import (
	"encoding/json"
	"fmt"
	"math/big"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

// A cell always points to a physical anchor in a frozen segment. Continuations
// carry a reference to that anchor, never a second value or a fabricated quote.
type gridCell struct {
	row, col, lastRow, lastCol int
	start, end                 int
	text                       string
	sums                       [][4]int
	pending, percent           bool
}

func (c *gridCell) ref() string {
	return fmt.Sprintf("R%dC%d", c.row, c.col)
}

type gridRow struct {
	n         int
	src       passage
	cells     []*gridCell
	inherited []*gridCell
}

func (r *gridRow) at(col int) *gridCell {
	if r == nil || col < 1 {
		return nil
	}
	for _, set := range [][]*gridCell{r.cells, r.inherited} {
		for _, c := range set {
			if c.col <= col && col <= c.lastCol {
				return c
			}
		}
	}
	return nil
}

type nativeTable struct {
	symbols   []symbolSeries
	id        string
	file      M
	contract  bool
	rows      []*gridRow
	index     map[int]*gridRow
	width     int
	issue     string
	issueCode string
	legacy    bool
}

func (t *nativeTable) cell(row, col int) *gridCell { return t.index[row].at(col) }
func (t *nativeTable) anchor(row, col int) *gridCell {
	if c := t.cell(row, col); c != nil && c.row == row && c.col == col {
		return c
	}
	return nil
}

func (t *nativeTable) reference(c *gridCell) M {
	if c == nil || c.text == "" {
		return nil
	}
	src := t.index[c.row].src
	src.start, src.text = c.start, c.text
	ref, _ := citation(src, c.text)
	ref["cell"] = c.ref()
	return ref
}

func (t *nativeTable) add(p passage, meta, grid M) {
	r := num(grid, "row", 0)
	width := num(grid, "width", 0)
	if r < 1 || r > 1048576 || r != num(meta, "row", 0) || t.index[r] != nil || width < 1 || width > 16384 {
		t.issue, t.issueCode = "表格行列缺失、重复或越界", "table_grid_bounds_invalid"
		return
	}
	if str(grid, "issue") != "" {
		t.issue, t.issueCode = str(grid, "issue"), "table_source_issue"
	}
	row := &gridRow{n: r, src: p}
	if t.index == nil {
		t.index = map[int]*gridRow{}
	}
	t.index[r] = row
	t.rows = append(t.rows, row)
	t.width = max(t.width, width)
	runes := []rune(str(p.seg, "text"))
	last, end := 0, 0
	for _, v := range maps(grid["cells"]) {
		col, start, stop := num(v, "column", 0), num(v, "start", -1), num(v, "end", -1)
		h, w := num(v, "rowspan", 1), num(v, "colspan", 1)
		if col <= last || col > width || w < 1 || w > width-col+1 || h < 1 || h > 1048576-r+1 || start < end || stop < start || stop > len(runes) {
			t.issue, t.issueCode = "单元格定位或合并范围无效", "table_grid_span_invalid"
			return
		}
		c := &gridCell{row: r, col: col, lastRow: r + h - 1, lastCol: col + w - 1, start: start, end: stop, text: string(runes[start:stop]), percent: flag(v, "percent"), pending: flag(v, "uncached") || flag(v, "formula_pending")}
		if v["sum"] != nil {
			if json.Unmarshal([]byte(pack(v["sum"])), &c.sums) != nil || len(c.sums) == 0 || len(c.sums) > 512 {
				c.pending = true
			}
		}
		row.cells = append(row.cells, c)
		last, end = c.lastCol, stop
	}
	if end != len(runes) || len(row.cells) == 0 {
		t.issue, t.issueCode = "表格单元格定位不完整", "table_grid_cells_incomplete"
	}
}

func (t *nativeTable) bind() {
	sort.Slice(t.rows, func(i, j int) bool { return t.rows[i].n < t.rows[j].n })
	var spans []*gridCell
	links := 0
	for _, r := range t.rows {
		active := spans[:0]
		for _, c := range spans {
			if c.lastRow >= r.n {
				active = append(active, c)
			}
		}
		links += len(active)
		if links > 250000 {
			t.issue, t.issueCode = "合并单元格引用过多，请分表后核对", "table_grid_merge_limit"
			return
		}
		r.inherited = append(r.inherited, active...)
		spans = active
		// Both lists are in column order. Repeated labels in distinct cells
		// are not a merge and are not coalesced.
		for _, c := range r.cells {
			i := sort.Search(len(r.inherited), func(i int) bool { return r.inherited[i].lastCol >= c.col })
			if i < len(r.inherited) && r.inherited[i].col <= c.lastCol {
				t.issue, t.issueCode = "合并单元格与其他内容重叠", "table_grid_merge_overlap"
				return
			}
			if c.lastRow > c.row {
				spans = append(spans, c)
			}
		}
		sort.Slice(spans, func(i, j int) bool { return spans[i].col < spans[j].col })
	}
	t.findSymbols()
}

func nativeTables(set evidenceSet) []*nativeTable {
	if set.grids != nil {
		return set.grids
	}
	all := []*nativeTable{}
	byID := map[[2]string]*nativeTable{}
	for _, p := range set.passages {
		if p.start != 0 {
			continue
		}
		meta := object(p.seg["locator_meta"])
		grid := object(meta["table"])
		id := str(grid, "id")
		if id == "" {
			if num(meta, "row", 0) < 1 || !has([]string{"docx_paragraph", "xlsx_cell", "ppt_slide", "text_line"}, str(p.seg, "locator_type")) {
				continue
			}
			id = "legacy"
		}
		key := [2]string{str(p.file, "id"), id}
		t := byID[key]
		if t == nil {
			t = &nativeTable{id: id, file: p.file, contract: p.contract}
			byID[key] = t
			all = append(all, t)
		}
		if id == "legacy" {
			t.legacy, t.issue, t.issueCode = true, "旧版表格缺少单元格坐标，请重新解析原件后用新版材料审核", "table_grid_legacy"
		} else {
			t.add(p, meta, grid)
		}
	}
	out := all[:0]
	for _, t := range all {
		t.bind()
		// A single column of formatted prose has no fields to align.
		if t.issue != "" || t.width > 1 {
			out = append(out, t)
		}
	}
	return out
}

func (r *gridRow) input() M {
	cells := M{}
	spans := M{}
	var percentages []int
	for _, c := range r.cells {
		col := strconv.Itoa(c.col)
		cells[col] = c.text
		if c.percent {
			percentages = append(percentages, c.col)
		}
		if c.lastRow > c.row || c.lastCol > c.col {
			spans[col] = []int{c.lastRow, c.lastCol}
		}
	}
	o := M{"row": r.n, "cells": cells}
	if len(percentages) > 0 {
		o["percent_columns"] = percentages
	}
	if len(spans) > 0 {
		o["through"] = spans
	}
	return o
}

type tableMapping struct {
	Legends     []symbolLegend `json:"legends"`
	Auxiliary   []int          `json:"other_numeric_columns"`
	Kind        string         `json:"kind"`
	Headers     []int          `json:"headers"`
	Reason      string         `json:"reason"`
	Groups      []scoreGroup   `json:"groups"`
	Total       []int          `json:"total"`
	Calculation string         `json:"calculation"`
}
type scoreGroup struct {
	Item      int      `json:"item"`
	Actual    int      `json:"actual"`
	Limit     int      `json:"limit"`
	Levels    []int    `json:"levels"`
	Choice    int      `json:"choice"`
	Deduction int      `json:"deduction"`
	Weight    int      `json:"weight"`
	Subtotal  int      `json:"subtotal"`
	Group     int      `json:"group"`
	Rows      []int    `json:"rows"`
	Caps      []string `json:"caps"`
}

func (t *nativeTable) mapping(result M) (tableMapping, error) {
	var m tableMapping
	if json.Unmarshal([]byte(pack(result)), &m) != nil {
		return m, invalidResult("validation_failed", "table_schema_type", "表格映射字段类型无效", "表格语义映射字段类型无效")
	}
	if strings.TrimSpace(m.Reason) == "" {
		return m, invalidResult("validation_failed", "table_reason_empty", "表格映射缺少判断依据", "表格语义映射缺少判断依据 reason")
	}
	if utf8.RuneCountInString(m.Reason) > 400 {
		return m, invalidResult("validation_failed", "table_reason_too_long", "表格判断依据超过长度限制", "表格语义映射判断依据 reason 超过 400 字上限")
	}
	if m.Headers == nil {
		return m, invalidResult("validation_failed", "table_headers_missing", "表格映射缺少 headers 数组", "表格语义映射缺少 headers 数组（无表头须填 []）")
	}
	if !has([]string{"score", "ledger", "checklist", "form", "other", "uncertain"}, m.Kind) {
		return m, invalidResult("validation_failed", "table_kind_invalid", "表格类型枚举值无效", "表格语义映射 kind 取值无效")
	}
	last := 0
	for _, i := range m.Headers {
		if t.index[i] == nil || i <= last {
			return m, invalidResult("validation_failed", "table_header_row_invalid", "表头行号缺失、重复或错序", "表头行缺失、重复或错序")
		}
		last = i
	}
	if m.Kind == "score" {
		if len(m.Headers) == 0 {
			return m, invalidResult("validation_failed", "table_score_headers_empty", "评分表缺少表头行", "评分表缺少表头行 headers")
		}
		if len(m.Groups) == 0 {
			return m, invalidResult("validation_failed", "table_score_groups_empty", "评分表缺少计分组", "评分表缺少计分组 groups")
		}
		if m.Total == nil {
			return m, invalidResult("validation_failed", "table_score_total_missing", "评分表缺少 total 字段（无总分须填 []）", "评分表缺少 total 字段（无总分须填 []）")
		}
		if !has([]string{"sum", "weighted"}, m.Calculation) {
			return m, invalidResult("validation_failed", "table_score_calc_invalid", "评分表计分方式无效", "评分表计分方式 calculation 须为 sum 或 weighted")
		}
		if len(m.Total) != 0 && (len(m.Total) != 2 || t.anchor(m.Total[0], m.Total[1]) == nil) {
			return m, invalidResult("validation_failed", "table_total_anchor_invalid", "总分单元格定位无效或不在原表", "总分引用不在原表")
		}
	} else if len(m.Groups) != 0 || len(m.Total) != 0 {
		return m, invalidResult("validation_failed", "table_nonscore_has_score_fields", "非评分表包含得分组或总分映射", "表格类型与得分映射冲突")
	}
	if m.Kind != "uncertain" {
		if err := t.checkLegends(m); err != nil {
			return m, err
		}
		if err := t.accountColumns(m); err != nil {
			return m, err
		}
		if m.Kind == "score" && !t.contract {
			t.bindEmbeddedCaps(m)
		} else if m.Kind != "score" && !t.contract && t.hasRecordedScores(m.Headers) {
			return m, invalidResult("validation_failed", "table_score_header_conflict", "交付表含明确指标、满分和实得分", "请核对指标、满分和实得分列，不能将已填写的评分列列为非计分列")
		}
	}
	return m, nil
}

// A non-score classification cannot explain a complete, explicitly named
// score layout with recorded numeric values. Reject the contradiction without
// inferring a scoring layout or falsely blocking counts, ledgers, or SLAs.
func (t *nativeTable) hasRecordedScores(headers []int) bool {
	if t.contract || len(t.rows) < 2 {
		return false
	}
	compactLabel := func(text string) string {
		return strings.Join(strings.Fields(text), "")
	}
	stripScoreUnit := func(s string) string {
		for _, suffix := range []string{"（分值）", "(分值)", "（分）", "(分)"} {
			s = strings.TrimSuffix(s, suffix)
		}
		return s
	}
	isScoreItemHeader := func(raw string) bool {
		switch stripScoreUnit(raw) {
		case "指标", "指标名称", "二级指标", "指标细项",
			"评分指标", "评分项目", "评分项", "评分内容",
			"考核指标", "考核项目", "考核内容",
			"考评指标", "考评项目", "考评项", "考评内容",
			"评价指标", "评价项目", "评价项", "评价内容",
			"测评指标", "测评项目", "测评项":
			return true
		}
		return false
	}
	isScoreLimitHeader := func(raw string) bool {
		switch raw {
		case "权重（分值）", "权重(分值)", "权重（分）", "权重(分)":
			return true
		}
		switch stripScoreUnit(raw) {
		case "满分", "满分值", "分值上限", "上限分", "满额分",
			"标准分", "标准上限", "最高分", "基准分", "额定分值",
			"权重分", "指标分值", "分值":
			return true
		}
		return false
	}
	isScoreActualHeader := func(raw string) bool {
		switch stripScoreUnit(raw) {
		case "实得分", "实际得分", "得分", "实得", "实得分值", "实获分",
			"最终得分", "本项得分", "评分结果", "打分", "给分",
			"评定得分", "评定分值", "评价得分", "考核得分", "考评得分",
			"核定得分", "核定分值", "自评得分", "复核得分", "综合得分", "实评得分":
			return true
		}
		return false
	}
	isScoreDeductionHeader := func(raw string) bool {
		switch stripScoreUnit(raw) {
		case "扣分", "扣减分", "减分":
			return true
		}
		return false
	}
	isScoreTotalLabel := func(raw string) bool {
		switch stripScoreUnit(raw) {
		case "总分", "总得分", "得分合计", "评分合计", "考核总分", "综合得分", "实得总分":
			return true
		}
		return false
	}

	type headerCheck struct {
		row   int
		after int
	}
	var checks []headerCheck
	seenCheck := map[headerCheck]bool{}
	addCheck := func(row, after int) {
		hc := headerCheck{row: row, after: after}
		if !seenCheck[hc] {
			seenCheck[hc] = true
			checks = append(checks, hc)
		}
	}
	if len(headers) > 0 {
		lastDeclared := headers[len(headers)-1]
		for _, n := range headers {
			addCheck(n, lastDeclared)
		}
	}
	// Independently inspect the leading physical rows of the grid so a model
	// declaring bogus headers (e.g. headers=[], headers=[2], or headers=[1,3])
	// cannot mask an explicit recorded-score header row or skip data rows.
	leadLimit := min(3, len(t.rows)-1)
	for i := 0; i < leadLimit; i++ {
		n := t.rows[i].n
		addCheck(n, n)
	}

	isSequentialColumnNumberRow := func(r *gridRow, cols ...int) bool {
		if len(r.cells) < len(cols) {
			return false
		}
		for _, c := range r.cells {
			v := cellNumber(c)
			if v == nil || v.Cmp(big.NewRat(int64(c.col), 1)) != 0 {
				return false
			}
		}
		return true
	}

	for _, hc := range checks {
		row := t.index[hc.row]
		if row == nil {
			continue
		}
		after := hc.after
		var item, limit, actual, deduction int
		for _, c := range row.cells {
			if c.lastCol != c.col {
				continue
			}
			raw := compactLabel(c.text)
			switch {
			case isScoreItemHeader(raw):
				item = c.col
			case isScoreLimitHeader(raw):
				limit = c.col
			case isScoreActualHeader(raw):
				actual = c.col
			case isScoreDeductionHeader(raw):
				deduction = c.col
			}
		}
		if actual == 0 {
			continue
		}
		// Rule 1: Explicit (item + limit + actual) triple with numeric limit & actual
		// (including 0 or negative anomalous limits so abnormal scores are never hidden).
		if item > 0 && limit > 0 && item != limit && item != actual && limit != actual {
			for _, r := range t.rows {
				if r.n <= after || isSequentialColumnNumberRow(r, item, limit, actual) {
					continue
				}
				subject := t.cell(r.n, item)
				lim := cellNumber(t.cell(r.n, limit))
				act := cellNumber(t.anchor(r.n, actual))
				if subject != nil && strings.TrimSpace(subject.text) != "" && lim != nil && act != nil {
					return true
				}
			}
		}
		// Rule 2: Explicit (item + actual) corroborated by deduction column or score-total row in actual column.
		if item > 0 && item != actual {
			hasActualRow := false
			hasTotalCorroboration := false
			hasDeductionRow := false
			for _, r := range t.rows {
				if r.n <= after || isSequentialColumnNumberRow(r, item, actual) {
					continue
				}
				act := cellNumber(t.anchor(r.n, actual))
				if act == nil {
					continue
				}
				rowIsTotal := false
				for _, c := range r.cells {
					if isScoreTotalLabel(compactLabel(c.text)) {
						rowIsTotal = true
						break
					}
				}
				if rowIsTotal {
					hasTotalCorroboration = true
					continue
				}
				if subject := t.cell(r.n, item); subject != nil && strings.TrimSpace(subject.text) != "" {
					hasActualRow = true
					if deduction > 0 && cellNumber(t.cell(r.n, deduction)) != nil {
						hasDeductionRow = true
					}
				}
			}
			if hasActualRow && (hasTotalCorroboration || hasDeductionRow) {
				return true
			}
		}
	}
	return false
}

// A model-selected subset cannot define the denominator. Derive the scalar
// columns directly from the frozen cells, including zeros and formula caches.
func (t *nativeTable) numberColumns() []int {
	cols := map[int]bool{}
	for _, r := range t.rows {
		for _, c := range r.cells {
			if c.pending || len(c.sums) > 0 || cellNumber(c) != nil || scoreNumber(strings.TrimSuffix(strings.Map(plainNumber, c.text), "%")) != nil {
				cols[c.col] = true
			}
		}
	}
	result := []int{}
	for c := range cols {
		result = append(result, c)
	}
	sort.Ints(result)
	return result
}

func (t *nativeTable) accountColumns(m tableMapping) error {
	use := map[int]bool{}
	for _, g := range m.Groups {
		for _, n := range append([]int{g.Item, g.Actual, g.Limit, g.Choice, g.Weight, g.Deduction, g.Group, g.Subtotal}, g.Levels...) {
			if n > 0 {
				use[n] = true
			}
		}
	}
	if len(m.Total) == 2 {
		use[m.Total[1]] = true
	}
	left := map[int]bool{}
	numeric := t.numberColumns()
	for _, n := range numeric {
		if !use[n] {
			left[n] = true
		}
	}
	for _, n := range m.Auxiliary {
		if !left[n] {
			return invalidResult("validation_failed", "table_aux_numeric_col_invalid", "非计分数值列重复、冲突或不在原表数值列中", "数值列用途重复或不在原表")
		}
		delete(left, n)
	}
	if len(left) > 0 {
		// Use only column numbers derived from the original grid, in physical order.
		var missing []int
		for _, n := range numeric {
			if left[n] {
				missing = append(missing, n)
			}
		}
		return &tableValidationError{
			validationIssue: invalidResult("validation_failed", "table_unmapped_numeric_cols", "原表仍有数值列未说明用途", "原表仍有数值列未说明用途，请核实是否漏掉并排指标"),
			unmapped:        missing,
		}
	}
	return nil
}

func (t *nativeTable) heading(headers []int, col int) (string, *gridCell) {
	for i := len(headers) - 1; i >= 0; i-- {
		if c := t.cell(headers[i], col); c != nil && c.text != "" {
			return c.text, c
		}
	}
	return "", nil
}

// Keep all contextual fields separate from the quotable text. Only verified
// spans carry a value into another row. Empty undeclared cells stay empty.
func (t *nativeTable) annotate(m tableMapping, scores map[int][]M) {
	var heading []string
	for _, n := range m.Headers {
		t.index[n].src.seg["_table_header"] = true
		for _, c := range t.index[n].cells {
			if c.text != "" {
				heading = append(heading, c.ref()+"="+c.text)
			}
		}
	}
	anchors := map[*gridCell]M{}
	for _, r := range t.rows {
		var refs []M
		shared := M{}
		var merged []string
		var cols [][3]int
		var percents []int
		for _, c := range r.inherited {
			if c.text != "" {
				merged = append(merged, c.ref()+"="+c.text)
				shared[c.ref()] = []int{c.lastRow, c.lastCol}
				if anchors[c] == nil {
					anchors[c] = t.reference(c)
				}
				refs = append(refs, anchors[c])
			}
		}
		for _, c := range r.cells {
			cols = append(cols, [3]int{c.col, c.start, c.end})
			if c.lastCol > c.col || c.lastRow > c.row {
				shared[c.ref()] = []int{c.lastRow, c.lastCol}
			}
			if c.percent {
				percents = append(percents, c.col)
			}
		}
		ctx := M{"id": t.id, "row": r.n, "cells": cols, "kind": m.Kind}
		if len(percents) > 0 {
			ctx["percent_columns"] = percents
		}
		if len(heading) > 0 {
			ctx["headers"] = heading
		}
		if len(shared) > 0 {
			ctx["through"] = shared
		}
		if len(merged) > 0 {
			ctx["merged"] = merged
			r.src.seg["_table_origins"] = refs
		}
		if len(scores[r.n]) > 0 {
			ctx["scores"] = scores[r.n]
		}
		r.src.seg["_table_context"] = ctx
	}
}

// Page responses may start in the middle of a merged range. Resolve only
// origins in this same version and leave both stored text and offsets intact.
func addTableOrigins(segments []M) {
	var set evidenceSet
	for _, seg := range segments {
		if object(object(seg["locator_meta"])["table"]) != nil {
			set.passages = append(set.passages, passage{seg: seg})
		}
	}
	for _, t := range nativeTables(set) {
		for _, r := range t.rows {
			grid := object(object(r.src.seg["locator_meta"])["table"])
			if t.issue != "" {
				grid["issue"] = t.issue
				continue
			}
			var origins []M
			for _, c := range r.inherited {
				if c.text != "" {
					origins = append(origins, M{"column": c.col, "row": c.row, "text": c.text, "colspan": c.lastCol - c.col + 1})
				}
			}
			if len(origins) > 0 {
				grid["origins"] = origins
			}
		}
	}
}
