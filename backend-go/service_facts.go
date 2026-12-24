package main

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Exact counts only. A period, a subject or a service inferred from a
// filename, a quotation, a plan or a neighbouring section is not a join key.
type serviceKey struct {
	from, to              time.Time
	subject, item, metric string
}

type serviceCount struct {
	serviceKey
	n       int
	summary bool
	origin  string
	refs    []M
}

type serviceFacts struct {
	conflicts, totals []inspectionResult
}

var (
	serviceHeading = regexp.MustCompile(`^(?:本期)?(?:半年(?:度)?)?服务(清单|总结(?:报告)?)$`)
	serviceSubject = regexp.MustCompile(`^[0-9A-Za-z\p{Han}][0-9A-Za-z._\-\p{Han}]{0,47}$`)
	serviceMetric  = regexp.MustCompile(`^(实际发生次数|实际完成次数|实际执行次数)(（次）|\(次\))?$`)
	serviceInteger = regexp.MustCompile(`^([0-9]{1,9})(次?)$`)
)

func serviceActual(fields [4]string, metric string) (serviceCount, bool) {
	var v serviceCount
	from, tail := inspectionDateAt(fields[0], nil)
	sep := inspectionTo.FindString(tail)
	to, rest := inspectionDateAt(tail[len(sep):], nil)
	if from.at.IsZero() || to.at.IsZero() || sep == "" || from.clock || to.clock || rest != "" || from.at.After(to.at) {
		return v, false
	}
	if !serviceSubject.MatchString(fields[1]) || has([]string{"无", "其他", "所有", "全体", "不适用", "待补", "暂无", "同上"}, fields[1]) ||
		containsAny(fields[1], "示例", "样例", "模板", "合计", "全部", "未知", "未填", "未指定", "未确认", "未提供", "待定", "别名", "又名", "和", "与", "及") ||
		!has([]string{"巡检", "现场巡检", "培训", "技术培训", "现场保障", "应急响应", "故障处理", "现场支持", "应急演练"}, fields[2]) {
		return v, false
	}
	m, n := serviceMetric.FindStringSubmatch(metric), serviceInteger.FindStringSubmatch(fields[3])
	if m == nil || n == nil || m[2] == "" && n[2] == "" {
		return v, false
	}
	v.serviceKey = serviceKey{from.at, to.at, fields[1], fields[2], m[1]}
	v.n, _ = strconv.Atoi(n[1])
	return v, true
}

// Require a whole register with a declared scope. Other notes, columns,
// formulae and multi-event records need the original semantic review.
func serviceDocument(lines []passage, table *nativeTable) (serviceCount, *inspectionResult) {
	var zero serviceCount
	var refs []M
	var rows [][4]string
	var metric string
	if len(lines) == 0 {
		return zero, nil
	}
	title := strings.TrimSpace(lines[0].text)
	if !serviceHeading.MatchString(title) {
		return zero, nil
	}
	summary := strings.Contains(title, "总结")
	if table == nil {
		var names, values []string
		for i, line := range lines {
			ref, ok := citation(line, line.text)
			if !ok || readingTableID(line) != "" || num(object(line.seg["locator_meta"]), "row", 0) > 0 {
				return zero, nil
			}
			refs = append(refs, ref)
			if i == 0 {
				continue
			}
			for _, part := range strings.FieldsFunc(strings.TrimSuffix(strings.TrimSpace(line.text), "。"), func(r rune) bool { return strings.ContainsRune("，,；;", r) }) {
				k, v, ok := strings.Cut(strings.ReplaceAll(part, "：", ":"), ":")
				if !ok {
					return zero, nil
				}
				names = append(names, strings.TrimSpace(k))
				values = append(values, strings.TrimSpace(v))
			}
		}
		if len(names) != 4 || names[0] != "统计期间" || names[1] != "服务对象" || names[2] != "服务项目" {
			return zero, nil
		}
		metric = names[3]
		rows = append(rows, [4]string(values))
	} else {
		if table.issue != "" || table.width != 4 || len(lines) != len(table.rows) || len(table.rows) < 3 || len(table.rows[0].cells) != 1 || table.rows[0].cells[0].pending {
			return zero, nil
		}
		refs = scoreRowSources(table)
		if len(refs) != len(table.rows) {
			return zero, nil
		}
		for i, row := range table.rows[1:] {
			var fields [4]string
			for _, cell := range row.cells {
				if cell.pending || cell.percent || len(cell.sums) != 0 || cell.row != cell.lastRow || cell.col != cell.lastCol {
					return zero, nil
				}
				fields[cell.col-1] = strings.TrimSpace(cell.text)
			}
			if i == 0 {
				if fields[0] != "统计期间" || fields[1] != "服务对象" || fields[2] != "服务项目" {
					return zero, nil
				}
				metric = fields[3]
				continue
			}
			rows = append(rows, fields)
		}
	}
	v, ok := serviceActual(rows[0], metric)
	if !ok {
		return zero, nil
	}
	v.summary, v.origin, v.refs = summary, evidenceIdentity(lines[0].file), refs
	if len(rows) == 1 {
		return v, nil
	}
	// A simple, exhaustive breakdown: same service and subject in
	// contiguous non-overlapping date ranges, followed by an explicit sum.
	last := rows[len(rows)-1]
	if !summary || len(rows) < 3 || last[0] != "合计" || last[1] != "" || last[2] != "" {
		return zero, nil
	}
	for _, fields := range rows[1 : len(rows)-1] {
		detail, ok := serviceActual(fields, metric)
		if !ok || detail.subject != v.subject || detail.item != v.item || detail.from != v.to.AddDate(0, 0, 1) {
			return zero, nil
		}
		v.to = detail.to
		v.n += detail.n
	}
	total := rows[0]
	total[3] = last[3]
	stated, ok := serviceActual(total, metric)
	if !ok {
		return zero, nil
	}
	if stated.n != v.n {
		reason := fmt.Sprintf("服务总结中%s的%s%s合计为%d次，分期明细相加为%d次。", v.subject, v.item, v.metric, stated.n, v.n)
		return zero, &inspectionResult{"doubt", "service_count_total", reason, "请核对各期原始记录和合计口径。", refs}
	}
	return v, nil
}

func inspectServiceFacts(set evidenceSet) *serviceFacts {
	out := &serviceFacts{}
	for _, f := range set.reviewFacts {
		if f.summary == "" {
			return out
		}
	}
	docs := map[string][]passage{}
	skip := map[string]bool{}
	var candidateTables evidenceSet
	var order []string
	for _, p := range set.passages {
		if p.contract || strings.TrimSpace(p.text) == "" {
			continue
		}
		id := str(p.file, "id")
		if skip[id] {
			continue
		}
		if len(docs[id]) == 0 {
			title, _, _ := strings.Cut(strings.TrimSpace(p.text), "\n")
			if !serviceHeading.MatchString(strings.TrimSpace(title)) || fileNeedsManualReview(p.file) ||
				containsAny(str(p.file, "name"), "模板", "样表", "示例", "范例", "例举", "举例", "草稿", "作废", "计划", "延期", "撤销", "取消", "未执行", "参考") {
				skip[id] = true
				continue
			}
			order = append(order, id)
		}
		if id == "" || str(p.file, "parse_version_id") == "" || str(p.seg, "id") == "" || p.start != 0 || p.text != str(p.seg, "text") ||
			selectionSequence(p) != "" || flag(object(p.seg["locator_meta"]), "checkbox_pending") {
			skip[id] = true
			continue
		}
		if readingTableID(p) != "" {
			candidateTables.passages = append(candidateTables.passages, p)
		}
		docs[id] = append(docs[id], inspectionLines(p)...)
	}
	tables := map[string]*nativeTable{}
	for _, table := range nativeTables(candidateTables) {
		id := str(table.file, "id")
		if tables[id] != nil {
			skip[id] = true
		}
		tables[id] = table
	}
	counts := map[serviceKey][]serviceCount{}
	var keys []serviceKey
	for _, id := range order {
		if skip[id] {
			continue
		}
		v, issue := serviceDocument(docs[id], tables[id])
		if issue != nil {
			out.totals = append(out.totals, *issue)
			continue
		}
		if v.refs == nil {
			continue
		}
		if len(counts[v.serviceKey]) == 0 {
			keys = append(keys, v.serviceKey)
		}
		counts[v.serviceKey] = append(counts[v.serviceKey], v)
	}
	for _, key := range keys {
		pair := counts[key]
		if len(pair) != 2 {
			continue
		}
		a, b := pair[0], pair[1]
		if a.summary == b.summary || a.origin == b.origin || a.n == b.n {
			continue
		}
		if !a.summary {
			a, b = b, a
		}
		reason := fmt.Sprintf("同一统计期内，%s的%s%s在总结和清单中分别为%d次、%d次。", a.subject, a.item, a.metric, a.n, b.n)
		out.conflicts = append(out.conflicts, inspectionResult{"doubt", "service_count_conflict", reason, "请对照同期原始服务记录核实两份材料的统计口径。", append(a.refs, b.refs...)})
	}
	return out
}

func (s *serviceFacts) fileChecks(code string) []M {
	if s == nil || code != "R-B07" {
		return nil
	}
	var rows []M
	for _, issue := range s.totals {
		rows = append(rows, M{"file_id": issue.refs[0]["snapshot_file_id"], "verdict": "doubt", "reason": issue.reason})
	}
	return rows
}

func (s *serviceFacts) finding(code string, point M) M {
	if s == nil || contractOverride(point) || flag(point, "requires_contract_basis") || !has([]string{"contradiction", "R-D01", "R-B07"}, code) {
		return nil
	}
	list := s.conflicts
	if code == "R-B07" {
		list = append(append([]inspectionResult{}, s.totals...), list...)
	}
	if len(list) == 0 {
		return nil
	}
	var refs []M
	var details []string
	for i, issue := range list {
		for _, ref := range issue.refs {
			refs = append(refs, merge(M{}, ref))
		}
		if i > 0 {
			details = append(details, issue.reason)
		}
	}
	first := list[0]
	r := finding(point, "doubt", "rule", first.code, first.reason, first.suggestion, refs)
	if len(details) > 0 {
		r["reason_detail"] = strings.Join(details, "\n")
	}
	if rows := s.fileChecks(code); len(rows) > 0 {
		r["file_checks"] = rows
	}
	return r
}
