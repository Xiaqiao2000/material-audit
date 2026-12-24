package main

import (
	"sort"
	"strings"
)

// This local path only adds the recorded values. An alternative calculation
// in a title, a footnote or the rubric belongs to the semantic mapper.
func alternativeScoreCalculation(text string) bool {
	s := strings.ToUpper(strings.Join(strings.Fields(strings.ReplaceAll(text, "|", "")), ""))
	if containsAny(s, "加权", "权重", "折算", "换算", "按比例", "四舍五入", "舍入", "取整", "封顶", "取平均", "平均分", "平均得分", "平均值", "均值", "均分", "计算公式", "根据公式", "按公式", "依据公式", "去掉最高", "去掉最低", "去除最高", "去除最低", "取最高", "取最低", "另行计算", "比例系数", "不计入", "AVERAGE(", "MEDIAN(", "SUBTOTAL(", "SUMPRODUCT(", "ROUND(") {
		return true
	}
	return containsAny(s, "总分", "总评", "总计", "小计", "合计", "得分", "评分", "计分") &&
		(containsAny(s, "平均", "公式", "系数", "比例", "乘以", "除以", "剔除", "加成", "扣减", "调整", "上浮", "下浮") || strings.ContainsAny(s, "/／÷×*％%"))
}

// A note outside the grid has no cell address. For explicit scoring notes,
// defer all candidate layouts in that file. Other calculation instructions
// affect only the immediately adjacent grid in the same frozen document.
func scoreExceptions(set evidenceSet) map[tableAddress]bool {
	blocked := map[tableAddress]bool{}
	for i, p := range set.passages {
		if p.contract || p.start != 0 || readingTableID(p) != "" {
			continue
		}
		text := str(p.seg, "text")
		if text == "" {
			text = p.text
		}
		if !alternativeScoreCalculation(text) {
			continue
		}
		key := tableAddress{file: str(p.file, "id"), parse: str(p.file, "parse_version_id")}
		if containsAny(text, "总分", "得分", "评分", "计分", "考核") {
			blocked[key] = true
		}
		for _, j := range []int{i - 1, i + 1} {
			if j >= 0 && j < len(set.passages) {
				q := set.passages[j]
				if id := readingTableID(q); id != "" && key.file == str(q.file, "id") && key.parse == str(q.file, "parse_version_id") {
					blocked[tableAddress{key.file, key.parse, id}] = true
				}
			}
		}
	}
	return blocked
}

func (t *nativeTable) hasScoreException(blocked map[tableAddress]bool) bool {
	key := tableAddress{file: str(t.file, "id"), parse: str(t.file, "parse_version_id")}
	return blocked[key] || blocked[tableAddress{key.file, key.parse, t.id}]
}

// A local layout must explain every physical score column. Leave unfamiliar
// headings and scoring schemes (including weights) to the normal mapper.
func scoreHeaderRole(label string) string {
	label = strings.TrimSuffix(strings.TrimSuffix(strings.Join(strings.Fields(label), ""), "（分）"), "(分)")
	switch label {
	case "指标", "指标名称", "二级指标", "指标细项", "细项", "评分指标", "评分项目", "评分项", "评分内容", "考核指标", "考核项目", "考核内容", "评价指标", "评价内容", "项目", "事项", "内容", "条目":
		return "item"
	case "实得分", "实际得分", "评分结果", "得分", "实得", "最终得分", "本项得分", "给分", "实际", "核定":
		return "actual"
	case "满分", "上限", "分值", "分值上限", "标准分", "最高分", "权重（分值）", "权重(分值)":
		return "limit"
	case "优", "优秀", "良", "良好", "中", "一般", "合格", "中等", "低", "差", "较差", "不合格", "不及格", "及格", "非常满意", "满意", "基本满意", "不满意", "A", "B", "C", "D", "E", "甲", "乙", "丙", "丁":
		return "level"
	case "等级", "选定等级", "选择", "评级":
		return "choice"
	case "扣分", "扣减分":
		return "deduction"
	case "分类", "组别", "类别", "归属", "分组", "考核类别", "评分分类", "考核分类", "指标类别", "指标大类", "一级指标":
		return "group"
	case "小计", "分组小计", "分组合计", "组计", "得分合计":
		return "subtotal"
	case "总分", "总得分", "总计", "合计", "汇总":
		return "total"
	case "序号", "编号":
		return "serial"
	}
	return ""
}

// Repeated lanes must have the same sequence of roles. A missing label
// cannot shift the other lanes or lend a limit to the next item.
func (t *nativeTable) scoreHeader(r *gridRow) (tableMapping, int, bool) {
	var m tableMapping
	leaves := append(append([]*gridCell{}, r.cells...), r.inherited...)
	sort.Slice(leaves, func(i, j int) bool { return leaves[i].col < leaves[j].col })
	var roles []string
	var columns []int
	var descriptions []*gridCell
	var total, lanes int
	first := r.n
	for _, c := range leaves {
		if c.lastCol != c.col || c.lastRow != r.n || c.pending || c.percent || len(c.sums) > 0 {
			return m, 0, false
		}
		// A note label may sit above a dash rather than in a merged header.
		// Accept only a named terminal notes column, never a blank score head.
		if c.col == t.width && c.row == r.n && emptyScoreCell(c) {
			h := t.anchor(r.n-1, c.col)
			if h == nil || h.lastCol != h.col || h.lastRow != h.row || !scoreNoteLabel(h.text) {
				return m, 0, false
			}
			c = h
		}
		first = min(first, c.row)
		role := scoreHeaderRole(c.text)
		// Only a single descriptive anchor covering the entire detail block
		// may be set aside. Never skip a score, a choice or a numeric field.
		if c.row < r.n && (len(columns) == 0 && (role == "" || role == "item") && !strings.ContainsAny(c.text, "计权重分限档级扣选") ||
			c.col == t.width && scoreNoteLabel(c.text)) {
			v := t.anchor(r.n+1, c.col)
			if v != nil && v.lastRow > v.row && v.lastCol == c.col && !v.pending && !v.percent && cellNumber(v) == nil &&
				len(v.sums) == 0 && !selectionMark.MatchString(v.text) && embeddedCap(v.text) == "" {
				descriptions = append(descriptions, v)
				continue
			}
		}
		switch role {
		case "":
			return m, 0, false
		case "serial":
			for _, row := range t.rows {
				if cellNumber(row.at(c.col)) != nil {
					m.Auxiliary = append(m.Auxiliary, c.col)
					break
				}
			}
			continue
		case "total":
			if total != 0 {
				return m, 0, false
			}
			total = c.col
			continue
		case "item":
			lanes++
		}
		roles = append(roles, role)
		columns = append(columns, c.col)
	}
	if lanes == 0 || len(columns)%lanes != 0 {
		return m, 0, false
	}
	end := t.rows[len(t.rows)-1].n
	if cell := t.anchor(r.n+1, total); cell != nil {
		end = cell.lastRow
	}
	for _, v := range descriptions {
		if v.lastRow != end {
			return m, 0, false
		}
	}
	m.Headers = []int{r.n}
	if first != r.n {
		if first != r.n-1 {
			return m, 0, false
		}
		m.Headers = []int{first, r.n}
	}
	width := len(columns) / lanes
	for i := 0; i < len(columns); i += width {
		var g scoreGroup
		for j, role := range roles[:width] {
			if roles[i+j] != role || role != "level" && has(roles[:j], role) {
				return m, 0, false
			}
			col := columns[i+j]
			switch role {
			case "item":
				g.Item = col
			case "actual":
				g.Actual = col
			case "limit":
				g.Limit = col
			case "level":
				g.Levels = append(g.Levels, col)
			case "choice":
				g.Choice = col
			case "deduction":
				g.Deduction = col
			case "group":
				g.Group = col
			case "subtotal":
				g.Subtotal = col
			}
		}
		if g.Item == 0 || g.Actual == 0 || len(g.Levels) == 1 {
			return m, 0, false
		}
		m.Groups = append(m.Groups, g)
	}
	return m, total, true
}

func emptyScoreCell(c *gridCell) bool {
	return c == nil || (!c.pending && len(c.sums) == 0 && has([]string{"", "—", "——", "--"}, strings.TrimSpace(c.text)))
}

func scoreNoteLabel(s string) bool {
	return has([]string{"备注", "说明", "备注说明"}, strings.Join(strings.Fields(s), ""))
}

// A footer must be a distinct labelled summary. An adjacent item, a second
// number or an unexplained value requires a full mapping instead.
func scoreFooter(r *gridRow, groups []scoreGroup) *gridCell {
	var label bool
	var total *gridCell
	for _, c := range r.cells {
		if emptyScoreCell(c) {
			continue
		}
		if !label && scoreTotalLabel(c.text) {
			label = true
			continue
		}
		if total != nil || cellNumber(c) == nil && !c.pending {
			return nil
		}
		total = c
	}
	if label && total != nil {
		for _, g := range groups {
			if total.col == g.Actual || total.col == g.Subtotal {
				return total
			}
		}
	}
	return nil
}

func (t *nativeTable) scoreRows(m *tableMapping, rows []*gridRow, totalCol int) bool {
	var total *gridCell
	if totalCol == 0 {
		if total = scoreFooter(rows[len(rows)-1], m.Groups); total != nil {
			rows = rows[:len(rows)-1]
		}
	} else {
		total = t.anchor(rows[0].n, totalCol)
		if total == nil || total.lastCol != totalCol {
			return false
		}
		// A merged total can end above a footer of prose. No score,
		// formula, selector or second column may be hidden below it.
		for len(rows) > 0 && rows[len(rows)-1].n > total.lastRow {
			r := rows[len(rows)-1]
			if len(r.cells) != 1 || len(r.inherited) != 0 {
				return false
			}
			c := r.cells[0]
			if c.col != 1 || c.pending || c.percent || cellNumber(c) != nil || len(c.sums) > 0 ||
				selectionMark.MatchString(c.text) || scoreTotalLabel(c.text) || embeddedCap(c.text) != "" {
				return false
			}
			rows = rows[:len(rows)-1]
		}
		if len(rows) == 0 || total.lastRow != rows[len(rows)-1].n {
			return false
		}
	}
	if total != nil {
		m.Total = []int{total.row, total.col}
	}
	lastHeader := m.Headers[len(m.Headers)-1]
	for _, r := range rows {
		for _, c := range r.cells {
			if c.percent || scoreTotalLabel(c.text) || (!emptyScoreCell(c) && t.cell(lastHeader, c.col) == nil) {
				return false
			}
		}
	}
	for i := range m.Groups {
		g := &m.Groups[i]
		actual, _ := t.heading(m.Headers, g.Actual)
		limit, _ := t.heading(m.Headers, g.Limit)
		label, _ := t.heading(m.Headers, g.Item)
		explicit := strings.Contains(actual+limit+label, "分") || (len(g.Levels) >= 2 && strings.TrimSpace(actual) == "实得")
		recorded := false
		for _, r := range rows {
			item, value := r.at(g.Item), r.at(g.Actual)
			if emptyScoreCell(item) && emptyScoreCell(value) && !t.scoreBasis(r.n, *g, item) {
				continue
			}
			if emptyScoreCell(item) || item.col != g.Item || item.lastCol != g.Item || item.row != r.n || item.lastRow != r.n {
				return false
			}
			if value != nil && (value.row != r.n || value.lastRow != r.n || value.col != g.Actual || value.lastCol != g.Actual) {
				return false
			}
			recorded = recorded || cellNumber(value) != nil
			g.Rows = append(g.Rows, r.n)
		}
		if !explicit {
			// "实际" can denote counts or durations. Require an independent
			// score boundary in this lane, never one borrowed from a neighbour.
			if g.Limit != 0 || len(g.Levels) > 0 {
				return false
			}
			for _, n := range g.Rows {
				text := t.cell(n, g.Item).text
				if (strings.Contains(text, "分") || strings.Contains(text, "得") || strings.Contains(text, "达标给")) && embeddedCap(text) != "" {
					explicit = true
					break
				}
			}
		}
		if !recorded || !explicit {
			return false
		}
	}
	return true
}

// Some rubrics call the maximum "权重（分值）". The heading alone is not
// enough to choose addition. Require the top of an ordered four-level scale
// to be exactly that maximum on every row, with no negative grades.
func (t *nativeTable) additiveScale(m tableMapping) bool {
	var capLabel *gridCell
	for _, g := range m.Groups {
		label, c := t.heading(m.Headers, g.Limit)
		if !strings.Contains(strings.Join(strings.Fields(label), ""), "权重") {
			continue
		}
		if len(m.Groups) != 1 || len(g.Levels) != 4 || len(m.Total) != 2 || g.Group == 0 {
			return false
		}
		capLabel = c
		for i, want := range []string{"优秀", "良好", "合格", "不合格"} {
			name, _ := t.heading(m.Headers, g.Levels[i])
			if strings.Join(strings.Fields(name), "") != want {
				return false
			}
		}
		for _, n := range g.Rows {
			prev := cellNumber(t.anchor(n, g.Limit))
			if prev == nil || prev.Sign() <= 0 {
				return false
			}
			for i, col := range g.Levels {
				v := cellNumber(t.anchor(n, col))
				if v == nil || v.Sign() < 0 || i == 0 && v.Cmp(prev) != 0 || i > 0 && v.Cmp(prev) >= 0 {
					return false
				}
				prev = v
			}
		}
	}
	for _, row := range t.rows {
		text := str(row.src.seg, "text")
		if capLabel != nil && row.n == capLabel.row {
			text = strings.Replace(text, capLabel.text, "", 1)
		}
		if alternativeScoreCalculation(text) {
			return false
		}
	}
	return true
}

// This is only a layout proposal. Use the same physical column accounting,
// embedded limit extraction, arithmetic, citations and pending gates as the
// model path. A row-level problem retains independently verified neighbours.
func (t *nativeTable) tryLocalScore(report M) bool {
	m, ok := t.localScoreLayout()
	if !ok {
		return false
	}
	err := t.applyMapping(report, m)
	return err == nil || str(report, "kind") == "score"
}

func (t *nativeTable) localScoreLayout() (tableMapping, bool) {
	if t.contract || t.issue != "" || len(t.symbols) > 0 || len(t.rows) < 2 || t.width > 64 {
		return tableMapping{}, false
	}
	for i, r := range t.rows[:min(6, len(t.rows)-1)] {
		for _, c := range r.cells {
			if c.pending || c.percent || len(c.sums) > 0 || cellNumber(c) != nil {
				return tableMapping{}, false
			}
		}
		m, total, ok := t.scoreHeader(r)
		if !ok {
			continue
		}
		if !t.scoreRows(&m, t.rows[i+1:], total) || !t.additiveScale(m) || t.accountColumns(m) != nil {
			return tableMapping{}, false
		}
		m.Kind, m.Calculation, m.Reason = "score", "sum", "按原表的指标、分值与实得列逐项复算。"
		t.bindEmbeddedCaps(m)
		return m, true
	}
	return tableMapping{}, false
}
