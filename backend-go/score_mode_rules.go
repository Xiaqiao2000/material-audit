package main

import (
	"fmt"
	"math/big"
	"slices"
	"strings"
)

// These conclusions consume the verified table review, never a model-proposed
// number or a file name. The caller selects the frozen, reviewed rule version.
type scoreRules struct {
	byCode     map[string][]*scoreProof
	unresolved map[string]bool
	incomplete bool
}

type scoreProof struct {
	file, issue, detail string
	refs, contract      []M
	conflicts           int
}

func scoreTitle(t *nativeTable) (string, string) {
	if t.issue != "" || len(t.rows) < 2 || len(t.rows[0].cells) != 1 {
		return "", ""
	}
	title := strings.Join(strings.Fields(t.rows[0].cells[0].text), "")
	// A suffix alone could describe a sample, an earlier period or an
	// explicitly excluded form. Unfamiliar subjects need semantic review.
	name := title
	for _, prefix := range []string{"本期", "本次", "当期", "本批次", "本批", "本项目"} {
		if strings.HasPrefix(name, prefix) {
			name = strings.TrimPrefix(name, prefix)
			break
		}
	}
	switch name {
	case "集采考核表", "集中采购考核表", "集采服务考核表", "集中采购服务考核表":
		return "R-E02", title
	case "服务评分表", "服务质量评分表", "服务商评分表", "服务考核评分表", "考核评分表", "运维服务评分表", "维保服务评分表":
		return "R-E01", title
	}
	return "", ""
}

func inspectScoreRules(b M, set evidenceSet) *scoreRules {
	review := object(b["table_review"])
	mode := str(review, "score_mode")
	if !tenReview(b) || !has([]string{"evidence", "arithmetic"}, mode) || num(review, "total_items", 0) == 0 || (mode == "evidence") != needsScoreEvidence(b) {
		return nil
	}
	s := &scoreRules{byCode: map[string][]*scoreProof{}, unresolved: map[string]bool{}, incomplete: tableGap(b) || str(review, "state") != "complete" || !flag(review, "total_items_known")}
	available := map[string]M{}
	for _, f := range set.files {
		if !fileNeedsManualReview(f) {
			available[str(f, "id")] = f
		}
	}
	sheets := map[tableAddress]M{}
	reported := map[tableAddress]bool{}
	count := 0
	for _, report := range maps(review["tables"]) {
		address := tableAddress{str(report, "file_id"), str(report, "parse_version_id"), str(report, "id")}
		if reported[address] {
			return nil
		}
		reported[address] = true
		if str(report, "state") != "complete" || !tableItemCountKnown([]M{report}) {
			s.incomplete = true
			s.unresolved[address.file] = true
		}
		if str(report, "kind") != "score" {
			continue
		}
		if flag(report, "contract") || address.parse == "" || str(available[address.file], "parse_version_id") != address.parse {
			return nil
		}
		count += len(maps(report["items"]))
		sheets[address] = report
	}
	if count != num(review, "total_items", 0) || count != num(review, "reviewed_items", 0) {
		return nil
	}
	qualified := map[string]bool{}
	for _, p := range set.passages {
		id := readingTableID(p)
		address := tableAddress{str(p.file, "id"), str(p.file, "parse_version_id"), id}
		if scoreQualification(p.text) || containsAny(p.text, "排除隐藏", "筛选后", "不计入总分") {
			qualified[str(p.file, "id")] = true
		}
		if id != "" && !p.contract && !reported[address] && num(object(object(p.seg["locator_meta"])["table"]), "width", 0) > 1 {
			s.incomplete = true
			s.unresolved[address.file] = true
		}
	}
	exceptions := scoreExceptions(set)
	tables := nativeTables(set)
	for _, t := range tables {
		if t.contract {
			continue
		}
		key := tableAddress{str(t.file, "id"), str(t.file, "parse_version_id"), t.id}
		report := sheets[key]
		if report == nil {
			continue
		}
		delete(sheets, key)
		code, title := scoreTitle(t)
		m, ok := t.localScoreLayout()
		if !ok || qualified[key.file] || t.hasScoreException(exceptions) {
			s.incomplete = true
			s.unresolved[key.file] = true
			continue
		}
		proof := t.scoreRuleProof(code, report, m)
		if proof == nil {
			s.incomplete = true
			s.unresolved[key.file] = true
			continue
		}
		if code == "R-E01" {
			proof.contract = t.contractScale(title, m, tables, set)
		}
		if mode != "evidence" {
			proof.conflicts = 0
		}
		s.byCode[code] = append(s.byCode[code], proof)
	}
	s.incomplete = s.incomplete || len(sheets) > 0
	for key := range sheets {
		s.unresolved[key.file] = true
	}
	return s
}

func scoreQualification(text string) bool {
	return containsAny(text, "综合等级", "总等级", "总评等级", "总分达到", "总分不低于") ||
		strings.Contains(text, "总分") && containsAny(text, "等级", "档次", "高于", "低于", "及以上", "≥", "≤", "评为")
}

// Cite the original rows, including the column labels, all lanes and formula
// locators. The table review keeps the finer-grained individual cell links.
func scoreRowSources(t *nativeTable) []M {
	if fileNeedsManualReview(t.file) || str(t.file, "id") == "" || str(t.file, "parse_version_id") == "" {
		return nil
	}
	var refs []M
	for i, r := range t.rows {
		p := r.src
		if r.n != i+1 || p.start != 0 || p.text != str(p.seg, "text") || str(p.seg, "id") == "" ||
			flag(object(p.seg["locator_meta"]), "checkbox_pending") || strings.Contains(selectionSequence(p), "?") ||
			containsAny(p.text, "筛选", "隐藏", "剔除", "不计入") || scoreQualification(p.text) {
			return nil
		}
		ref, ok := citation(p, p.text)
		if !ok {
			return nil
		}
		refs = append(refs, ref)
	}
	return refs
}

// Only an unambiguous contract template with the same title, geometry,
// category, indicator, limit and every level can establish the E01 scale.
// The contract may leave the delivery's own answer cells blank.
func (t *nativeTable) contractScale(title string, m tableMapping, tables []*nativeTable, set evidenceSet) []M {
	var template *nativeTable
	for _, other := range tables {
		if !other.contract {
			continue
		}
		if _, name := scoreTitle(other); name != title {
			continue
		}
		if template != nil {
			return nil
		}
		template = other
	}
	if template == nil || len(template.rows) != len(t.rows) || len(set.contracts) != 1 ||
		str(set.contracts[0], "id") != str(template.file, "id") || str(set.contracts[0], "parse_version_id") != str(template.file, "parse_version_id") || fileNeedsManualReview(set.contracts[0]) {
		return nil
	}
	for _, p := range set.passages {
		if p.contract && readingTableID(p) != template.id && containsAny(p.text, "评分", "分值", "总分", "档位", "得分", "等级") {
			return nil
		}
	}
	g := m.Groups[0]
	for i, r := range t.rows {
		target := template.rows[i]
		if r.n <= m.Headers[len(m.Headers)-1] {
			if pack(r.input()) != pack(target.input()) {
				return nil
			}
			continue
		}
		for _, c := range r.cells {
			if c.col == g.Actual || c.col == g.Choice || c.col == g.Subtotal || c.col == g.Deduction {
				continue
			}
			v := target.at(c.col)
			if v == nil || v.row != c.row || v.col != c.col || v.lastCol != c.lastCol || v.lastRow != c.lastRow || v.text != c.text {
				return nil
			}
		}
		for _, c := range target.cells {
			if c.pending || c.percent || len(c.sums) > 0 {
				return nil
			}
			if c.text == "" {
				continue
			}
			if c.col == g.Actual || c.col == g.Choice || c.col == g.Subtotal || c.col == g.Deduction || t.anchor(r.n, c.col) == nil {
				return nil
			}
		}
	}
	return scoreRowSources(template)
}

// Bind the previously checked limit and each grade to this exact row.
// A value from a stale receipt or another lane cannot establish a scale.
func (t *nativeTable) verifiedScale(m tableMapping, g scoreGroup, n int, row M) bool {
	var limit *big.Rat
	if g.Limit > 0 {
		limit = cellNumber(t.cell(n, g.Limit))
		if limit == nil {
			return false
		}
	} else if quote := embeddedCap(str(row, "item")); quote != "" {
		if quote != str(row, "limit_quote") {
			return false
		}
		limit = quotedCap(str(row, "item"), quote)
	}
	levels := maps(row["levels"])
	if len(levels) != len(g.Levels) {
		return false
	}
	deriveLimit, matched := limit == nil, false
	for i, level := range levels {
		cell := t.cell(n, g.Levels[i])
		value := cellNumber(cell)
		label, _ := t.heading(m.Headers, g.Levels[i])
		if value == nil || value.Sign() < 0 || str(level, "label") != label || str(level, "cell") != cell.ref() || str(level, "score") != exactScore(value) {
			return false
		}
		if deriveLimit && (limit == nil || value.Cmp(limit) > 0) {
			limit = value
		}
		if label == str(row, "level") && str(level, "score") == str(row, "actual") {
			matched = true
		}
	}
	return limit != nil && exactScore(limit) == str(row, "limit") && (len(levels) == 0 || matched || len(stringsOf(row["differences"])) > 0)
}

func (t *nativeTable) scoreRuleProof(code string, report M, m tableMapping) *scoreProof {
	items := maps(report["items"])
	if code == "" || str(report, "state") != "complete" || str(report, "calculation") != "sum" || len(stringsOf(report["pending"])) > 0 ||
		code == "R-E01" && len(items) != 18 || code == "R-E02" && len(items) != 13 {
		return nil
	}
	columns := maps(report["columns"])
	if len(m.Total) != 2 || pack(m.Headers) != pack(report["headers"]) || len(columns) != len(m.Groups) {
		return nil
	}
	if code == "R-E01" && (len(m.Groups) != 1 || len(m.Groups[0].Levels) != 4 || m.Groups[0].Group == 0) {
		return nil
	}
	out := &scoreProof{file: str(t.file, "id"), refs: scoreRowSources(t)}
	if len(out.refs) == 0 {
		return nil
	}
	actuals := map[*gridCell]*big.Rat{}
	subtotals := map[string]*gridCell{}
	groupCells := map[string]string{}
	byGroup := map[string]*big.Rat{}
	seen := map[[2]string]bool{}
	var categories []string
	var differences []string
	for i, g := range m.Groups {
		column := columns[i]
		if num(column, "actual", 0) != g.Actual || num(column, "item", 0) != g.Item || num(column, "count", 0) != len(g.Rows) || code == "R-E02" && g.Subtotal == 0 {
			return nil
		}
		for _, n := range g.Rows {
			if len(actuals) >= len(items) {
				return nil
			}
			row := items[len(actuals)]
			cell := t.anchor(n, g.Actual)
			value := cellNumber(cell)
			if value == nil || flag(row, "pending") || cell.ref() != str(row, "cell") || num(row, "row", 0) != n ||
				str(row, "actual") != exactScore(value) || str(row, "item") != t.cell(n, g.Item).text || !t.verifiedScale(m, g, n, row) {
				return nil
			}
			group := str(row, "group")
			groupCell := t.cell(n, g.Group)
			if groupCell == nil || group == "" || groupCell.text != group || groupCell.ref() != str(row, "group_cell") {
				return nil
			}
			key := [2]string{group, str(row, "item")}
			if seen[key] {
				return nil
			}
			seen[key] = true
			actuals[cell] = value
			differences = append(differences, stringsOf(row["differences"])...)
			if str(row, "judgment") == "conflict" {
				refs := maps(row["citations"])
				for _, idx := range selectionPageNumbers(row["evidence_refs"]) {
					if idx > 0 && idx <= len(refs) && str(refs[idx-1], "snapshot_file_id") != "" && str(refs[idx-1], "quote") != "" {
						out.conflicts++
						break
					}
				}
			}
			if g.Subtotal > 0 {
				sub := t.cell(n, g.Subtotal)
				if cellNumber(sub) == nil {
					return nil
				}
				if previous := groupCells[group]; previous != "" && previous != sub.ref() {
					return nil
				}
				groupCells[group] = sub.ref()
				subtotals[sub.ref()] = sub
			}
			if code == "R-E01" {
				if byGroup[group] == nil {
					byGroup[group] = new(big.Rat)
					categories = append(categories, group)
				}
				byGroup[group].Add(byGroup[group], value)
			}
		}
	}
	if len(actuals) != len(items) || code == "R-E01" && len(categories) != 3 ||
		len(groupCells) != len(subtotals) || code == "R-E02" && len(subtotals) < 2 {
		return nil
	}
	total := t.anchor(m.Total[0], m.Total[1])
	if cellNumber(total) == nil {
		return nil
	}
	allSubFormulas, hasTotal := true, false
	for _, entry := range maps(report["totals"]) {
		ref := str(entry, "cell")
		c := subtotals[ref]
		if str(entry, "kind") == "总分" {
			if hasTotal || ref != total.ref() || str(report, "computed") != str(entry, "computed") {
				return nil
			}
			hasTotal, c = true, total
		} else if str(entry, "kind") == "小计" && c != nil {
			delete(subtotals, ref)
			allSubFormulas = allSubFormulas && len(c.sums) > 0
		} else {
			return nil
		}
		if str(entry, "recorded") != exactScore(cellNumber(c)) || flag(entry, "formula") != (len(c.sums) > 0) {
			return nil
		}
		for _, span := range c.sums {
			if span[0] < 1 || span[1] < 1 || span[2] > len(t.rows) || span[3] > t.width {
				return nil
			}
		}
		if str(entry, "computed") != str(entry, "recorded") && len(stringsOf(entry["differences"])) == 0 {
			return nil
		}
		if len(c.sums) > 0 && !flag(entry, "formula_matches") && len(stringsOf(entry["differences"])) == 0 {
			return nil
		}
		differences = append(differences, stringsOf(entry["differences"])...)
	}
	if !hasTotal || len(subtotals) > 0 || !slices.Equal(differences, stringsOf(report["differences"])) {
		return nil
	}
	if code == "R-E02" {
		// A plain SUM covers physical cells regardless of display state.
		// Do not infer visibility or the effect of a filter from a cache.
		if str(t.index[total.row].src.seg, "locator_type") != "xlsx_cell" || len(total.sums) == 0 {
			return nil
		}
		if len(differences) == 0 && !allSubFormulas && !t.formulaCovers(total, actuals) {
			return nil
		}
	} else {
		var parts []string
		for _, name := range categories {
			parts = append(parts, name+" "+exactScore(byGroup[name])+" 分")
		}
		out.detail = "按三类实得分复算小计为" + strings.Join(parts, "、") + "。"
	}
	if len(differences) > 0 {
		out.issue = differences[0] + "。"
		if len(differences) > 1 {
			out.detail = strings.TrimSpace(out.detail + "\n" + strings.Join(differences[1:], "\n"))
		}
	}
	return out
}

func (s *scoreRules) fileChecks(code string) []M {
	if s == nil {
		return nil
	}
	list := s.byCode[code]
	if code == "R-E03" {
		list = append(append([]*scoreProof{}, s.byCode["R-E01"]...), s.byCode["R-E02"]...)
	}
	counts := map[string]int{}
	for _, p := range list {
		counts[p.file]++
	}
	var checks []M
	for _, p := range list {
		if counts[p.file] != 1 || s.unresolved[p.file] {
			continue
		}
		verdict, reason := "pass", "本表三类 18 项的四档分值与实得分对应，分组复算与总分一致。"
		if code == "R-E02" {
			reason = "本表 13 项的分组小计、总分及求和引用与原始分值一致。"
		}
		if p.issue != "" {
			verdict, reason = "fail", p.issue
		}
		if code == "R-E03" {
			if p.conflicts == 0 {
				continue
			}
			verdict, reason = "doubt", fmt.Sprintf("本表有 %d 项评分佐证存在冲突，需结合对应记录核对。", p.conflicts)
		}
		checks = append(checks, M{"file_id": p.file, "verdict": verdict, "reason": reason})
	}
	return checks
}

func (s *scoreRules) finding(code string, point M) M {
	if s == nil || s.incomplete || !has([]string{"R-E01", "R-E02"}, code) || len(s.byCode[code]) != 1 ||
		contractOverride(point) || str(point, "code") != "" && str(point, "code") != code {
		return nil
	}
	p := s.byCode[code][0]
	if (flag(point, "requires_contract_basis") || code == "R-E01" && p.issue == "") && len(p.contract) == 0 {
		return nil
	}
	verdict, diagnostic, reason, suggestion := "pass", "score_scale", "三类 18 项均符合合同四档分值，分组复算与总分一致。", ""
	if code == "R-E02" {
		diagnostic, reason = "score_formula", "13 项实得分与分类小计、总分、求和引用及缓存一致。"
	}
	if p.issue != "" {
		verdict, reason, suggestion = "fail", p.issue, "请核对对应原始单元格的计分条件与引用范围。"
	}
	refs := append(append([]M{}, p.refs...), p.contract...)
	result := finding(point, verdict, "rule", diagnostic, reason, suggestion, refs)
	if p.detail != "" {
		result["reason_detail"] = p.detail
	}
	result["file_checks"] = s.fileChecks(code)
	return result
}
