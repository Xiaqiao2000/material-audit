package main

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// A dimension needs its own observed result. Headings, generic "all normal"
// prose and duplicated rows cannot supply another dimension's evidence.
var inspectionDimensions = []string{"集群", "节点", "索引", "分片", "CPU", "内存", "磁盘", "IO", "日志", "备份", "安全"}
var (
	inspectionItem          = regexp.MustCompile(`(?i)^(?:[0-9]+\s*\|\s*)?(集群|节点|索引|分片|CPU|内存|磁盘|I/?O|日志|备份|安全)(?:运行状态|状态|健康度|检查结果|检查|负载|使用率|利用率|占用率)?\s*[：:|]\s*(.*)$`)
	inspectionNumber        = regexp.MustCompile(`(?i)^([0-9]+(?:\.[0-9]+)?)\s*([%％]|GB|MB|TB|IOPS|MB/S|KB/S|个)$`)
	inspectionIdentifier    = regexp.MustCompile(`^(封面)?(?:本次|实际)?(巡检对象编号|巡检对象ID|巡检对象|巡检集群编号|实际巡检系统|异常项数|巡检异常项数)\s*[：:|]\s*([0-9A-Za-z._\-\p{Han}]+)$`)
	inspectionAllClear      = regexp.MustCompile(`^本期(?:巡检)?(?:问题、)?异常、隐患(?:、|和|及)未结问题(?:均为[0零]|均为[0零]项|均无)[。]?$`)
	inspectionTicketTrigger = regexp.MustCompile(`(?:^|[，,；; ：:|])(?:(?:隐患|异常|问题|故障)工单(?:号|编号)[：:]|(?:问题详情|扣分原因|故障现象|异常事项|隐患描述)[：:][^无未不0\s])`)
	inspectionNoDeduction   = regexp.MustCompile(`^本期(?:无扣分项|扣分项(?:数)?[：:为]\s*0项?)[。]?$`)
)

type inspectionMetric struct {
	label, value string
	ref          M
}

type inspectionMetrics struct {
	subject, cover, count inspectionMetric
	reportClear           M
	dimensions            map[string]inspectionMetric
	unknown, conflicting  bool
}

type inspectionTicket struct {
	id, field     string
	cutoff        time.Time
	clock, closed bool
}
type inspectionTicketSource struct {
	event *inspectionEvent
	ref   M
}

type inspectionProof struct {
	allClear, noDeduction M
	uncertain             bool
	tickets               map[inspectionTicket]inspectionTicketSource
}

// A text mark alone cannot confirm a selected status. Require exactly one
// option backed by the source's selection inventory and its literal caption.
func inspectionSelected(value string, src passage, extended bool) string {
	seq := selectionSequence(src)
	marks := selectionMark.FindAllStringIndex(value, -1)
	if len(marks) == 0 && seq == "" {
		return value
	}
	if len(marks) > 3 || len(marks) != len(seq) || len(marks) == 0 || marks[0][0] != 0 || strings.Contains(seq, "?") || strings.Count(seq, "1") != 1 {
		return ""
	}
	var selected string
	start := strings.LastIndex(src.text, value)
	if start < 0 {
		return ""
	}
	base := src.start + utf8.RuneCountInString(src.text[:start])
	var offsets []int
	for _, box := range maps(object(src.seg["locator_meta"])["checkboxes"]) {
		if pos := num(box, "offset", -1); pos >= base && pos < base+utf8.RuneCountInString(value) {
			offsets = append(offsets, pos)
		}
	}
	if len(offsets) != len(marks) {
		return ""
	}
	for i, m := range marks {
		if offsets[i] != base+utf8.RuneCountInString(value[:m[0]]) {
			return ""
		}
		end := len(value)
		if i+1 < len(marks) {
			end = marks[i+1][0]
		}
		label := strings.TrimSpace(value[m[1]:end])
		if !has([]string{"正常", "异常", "已检查", "未检查", "无异常"}, label) {
			return ""
		}
		symbol := value[m[0]:m[1]]
		if extended {
			// Use the parser's inventory vocabulary, but never promote an
			// empty row to a selected result or disagree with its offsets.
			if seq[i] == '1' && scanState(symbol) == "checked" {
				selected = label
			} else if seq[i] != '0' || scanState(symbol) != "unchecked" {
				return ""
			}
			continue
		}
		if seq[i] == '1' {
			if !has([]string{"☑", "☒", "✓", "✔", "√", "✅", "[x]", "[X]"}, symbol) {
				return ""
			}
			selected = label
		} else if !has([]string{"☐", "□", "▢", "[ ]"}, symbol) {
			return ""
		}
	}
	return selected
}

func (e *serviceEvents) readMetricIdentity(m *inspectionMetrics, text string, quote M) bool {
	a := inspectionIdentifier.FindStringSubmatch(text)
	if a == nil {
		return false
	}
	target := &m.subject
	switch {
	case a[1] != "":
		target = &m.cover
	case strings.HasSuffix(a[2], "异常项数"):
		target = &m.count
	}
	if target == &m.count {
		n, err := strconv.ParseUint(a[3], 10, 32)
		if err != nil {
			m.unknown = true
			e.proof.uncertain = true
			return true
		}
		a[3] = strconv.FormatUint(n, 10)
	} else if has([]string{"无", "无记录", "不详", "未填", "未知", "待定", "无数据", "-", "--", "N.A", "NA"}, a[3]) {
		m.unknown = true
		e.proof.uncertain = true
		return true
	}
	if target.ref != nil && (target.label != a[2] || target.value != a[3]) {
		m.conflicting = true
	}
	*target = inspectionMetric{a[2], a[3], quote}
	return true
}

func (e *serviceEvents) observeMetrics(v *inspectionEvent, src passage, quote M, row *gridRow, dateLine, soleReference bool) {
	text := strings.TrimSpace(src.text)
	m := &v.metrics
	if flag(object(src.seg["locator_meta"]), "checkbox_pending") || flag(object(src.seg["locator_meta"]), "partial_text") {
		m.unknown, e.proof.uncertain = true, true
		return
	}
	if v.kind == "summary" && inspectionAllClear.MatchString(text) {
		e.proof.allClear = quote
		return
	}
	if containsAny(str(v.file, "name"), "考核表", "评分表") && inspectionNoDeduction.MatchString(text) {
		e.proof.noDeduction = quote
		return
	}
	if inspectionTicketTrigger.MatchString(text) && ticketID.MatchString(text) {
		e.observeTicket(v, text, quote)
	}
	if readingTableID(src) != "" {
		// A blank intermediate cell must never promote an adjacent comment.
		if row == nil || len(row.cells) < 2 || len(row.cells) > 3 {
			e.proof.uncertain = true
			return
		}
		for i, c := range row.cells {
			if c.pending || c.col != i+1 || c.lastCol != c.col || c.row != c.lastRow {
				e.proof.uncertain = true
				return
			}
		}
	}
	if v.kind == "report" || v.report != "" || e.ledger != nil && (v.kind == "form" || v.kind == "summary") {
		if e.readMetricIdentity(m, text, quote) {
			return
		}
		if strings.Contains(text, "|") && row == nil {
			// A plain text record may carry several labelled fields. Do not
			// project across blank or merged cells in a native table.
			for _, field := range strings.Split(text, "|") {
				e.readMetricIdentity(m, strings.TrimSpace(field), quote)
			}
		}
	}
	if v.kind == "report" {
		if has([]string{"本次巡检结论：未发现异常", "本次巡检结论：无异常", "本次巡检结论：全部正常"}, strings.TrimSuffix(text, "。")) {
			m.reportClear = quote
			return
		}
		if a := inspectionItem.FindStringSubmatch(text); a != nil {
			label := strings.ToUpper(strings.ReplaceAll(a[1], "/", ""))
			value := inspectionSelected(strings.TrimSpace(a[2]), src, e.ledger != nil)
			if m.dimensions == nil {
				m.dimensions = map[string]inspectionMetric{}
			}
			if old, ok := m.dimensions[label]; ok && old.value != value {
				m.unknown = true
			}
			m.dimensions[label] = inspectionMetric{label, value, quote}
			return
		}
	}
	// Unknown prose can qualify a clean statement. Do not infer “none” from
	// a missing keyword, or an unrecognized source, anywhere else in the batch.
	if dateLine {
		if pos := inspectionField.FindStringIndex(text); pos != nil && pos[0] == 0 {
			if d, tail := inspectionDateAt(text[pos[1]:], nil); !d.at.IsZero() && strings.TrimSpace(tail) == "" {
				return
			}
		}
	}
	if pos := inspectionRange.FindStringIndex(text); pos != nil && pos[0] == 0 {
		d, tail := inspectionDateAt(text[pos[1]:], nil)
		if sep := inspectionTo.FindString(tail); sep != "" && !d.at.IsZero() {
			if end, rest := inspectionDateAt(tail[len(sep):], nil); !end.at.IsZero() && strings.TrimSpace(rest) == "" {
				return
			}
		}
	}
	if inspectionForm.FindString(text) == text || soleReference {
		return
	}
	e.proof.uncertain = true
}

// A numeric result can establish that a dimension was examined only if the
// unit is meaningful for that dimension. Thresholds are reviewed separately.
func inspectionMeasurement(label, value string) bool {
	m := inspectionNumber.FindStringSubmatch(value)
	if m == nil {
		return false
	}
	switch strings.ToUpper(m[2]) {
	case "个":
		return !strings.Contains(m[1], ".") && has([]string{"节点", "索引", "分片"}, label)
	case "%", "％":
		return has([]string{"CPU", "内存", "磁盘", "IO"}, label)
	case "MB", "GB", "TB":
		return label == "磁盘" || label == "内存"
	case "IOPS", "MB/S", "KB/S":
		return label == "IO"
	}
	return false
}

func (e *serviceEvents) observeTicket(v *inspectionEvent, text string, ref M) {
	ids, states, asofs := ticketID.FindAllStringSubmatchIndex(text, -1), ticketStatus.FindAllStringSubmatchIndex(text, -1), asOf.FindAllStringSubmatchIndex(text, -1)
	if len(ids) != 1 || len(states) != 1 || len(asofs) != 1 {
		return
	}
	for _, m := range [][]int{ids[0], states[0]} {
		if tail := text[m[1]:]; tail != "" && strings.IndexAny(tail, "　 |，,；;。\t") != 0 {
			return
		}
	}
	m := asofs[0]
	d, tail := inspectionDateAt(text[m[2]:], nil)
	if d.at.IsZero() || tail != "" && strings.IndexAny(tail, "　 |，,；;。\t") != 0 {
		return
	}
	field := strings.TrimRight(text[m[0]:m[2]], ":： \t")
	if field == "状态日期" && !d.clock {
		return
	}
	if e.proof.tickets == nil {
		e.proof.tickets = map[inspectionTicket]inspectionTicketSource{}
	}
	closed := strings.HasPrefix(text[states[0][2]:states[0][3]], "已")
	key := inspectionTicket{text[ids[0][2]:ids[0][3]], field, d.at, d.clock, !closed}
	if other := e.proof.tickets[key]; other.event != nil && evidenceIdentity(other.event.file) != evidenceIdentity(v.file) {
		reason := "同一问题工单在同一统计时点分别记为已关闭和未关闭。"
		e.results["R-D02"] = append(e.results["R-D02"], inspectionResult{"fail", "inspection_issue_status", reason, "请按该时点的工单流水核对两份处置记录。", []M{other.ref, ref}})
		e.check("R-D02", v, "doubt", reason)
		e.check("R-D02", other.event, "doubt", reason)
	}
	key.closed = closed
	e.proof.tickets[key] = inspectionTicketSource{v, ref}
}

func (e *serviceEvents) metricConflict(a, b *inspectionEvent, reason string, evidence ...M) {
	refs := append(evidence, a.context...)
	verdict := "fail"
	if b != nil {
		refs = append(refs, b.context...)
		e.check("R-B03", b, "doubt", reason)
		verdict = "doubt"
	}
	e.results["R-B03"] = append(e.results["R-B03"], inspectionResult{"fail", "inspection_field_conflict", reason, "请对照同次巡检的原始记录核实并统一相关字段。", refs})
	e.check("R-B03", a, verdict, reason)
}

func (e *serviceEvents) compareMetrics(reports map[string]*inspectionEvent) {
	complete, normal := !e.incomplete && len(reports) > 0, true
	var refs, counts []M
	for _, v := range e.events {
		m := v.metrics
		if r := e.visitReport(v, reports); r != nil && !v.unmatched && !r.ambiguous && !v.ambiguous && !m.unknown && !r.metrics.unknown && !m.conflicting && !r.metrics.conflicting && v.distinctFrom(r) {
			x, y := m.subject, r.metrics.subject
			if x.ref != nil && y.ref != nil && x.label == y.label && containsAny(x.label, "编号", "ID") {
				if x.value != y.value {
					e.metricConflict(v, r, "原件与同名巡检记录列出了不同的巡检对象编号。", x.ref, y.ref)
				} else if a, b := m.count, r.metrics.count; a.ref != nil && b.ref != nil && a.label == b.label && a.value != b.value && !v.execution().at.IsZero() && v.execution().date() == r.execution().date() {
					linked := append([]M{a.ref, b.ref, x.ref, y.ref}, v.execution().refs...)
					linked = append(linked, r.execution().refs...)
					e.metricConflict(v, r, "同一对象同次巡检的异常项数在两份材料中不一致。", linked...)
				}
			}
		}
		if v.kind != "report" {
			continue
		}
		if e.ledger != nil && (v.identity.other || v.identity.uncertain) {
			complete = false
			continue
		}
		if !m.unknown && !m.conflicting && m.cover.ref != nil && m.cover.label == m.subject.label && containsAny(m.cover.label, "编号", "ID") && m.cover.value != m.subject.value {
			e.metricConflict(v, nil, "巡检报告封面与正文的对象编号不一致。", m.cover.ref, m.subject.ref)
			complete = false
		}
		if v.ambiguous || m.conflicting || m.unknown || m.cover.ref != nil && m.cover.value != m.subject.value {
			complete = false
			continue
		}
		ready := m.subject.ref != nil && !v.execution().at.IsZero()
		if ready && m.reportClear != nil && m.count.ref != nil && strings.HasPrefix(str(m.count.ref, "quote"), "本次") && m.count.value != "0" {
			e.metricConflict(v, nil, "本次巡检结论称无异常，与同份报告列出的非零异常项数不符。", m.reportClear, m.count.ref, m.subject.ref)
		}
		for _, label := range inspectionDimensions {
			item := m.dimensions[label]
			switch item.value {
			case "正常", "无异常", "运行正常", "检查正常", "健康":
			case "异常", "已检查":
				normal = false
			case "未检查", "未巡检", "未执行":
				reason := "巡检报告明确记录" + label + "未检查。"
				e.results["R-B01"] = append(e.results["R-B01"], inspectionResult{"missing", "inspection_dimension", reason, "请核对该项适用约定并补充本次实际检查记录。", []M{item.ref}})
				e.check("R-B01", v, "missing", reason)
				ready = false
			default:
				if !inspectionMeasurement(label, item.value) {
					ready = false
				}
				normal = false
			}
			if item.ref != nil {
				refs = append(refs, item.ref)
			}
		}
		if !ready {
			complete = false
			continue
		}
		refs = append(refs, m.subject.ref)
		refs = append(refs, v.execution().refs...)
		e.check("R-B01", v, "pass", "该次巡检的集群、节点、索引分片、四类资源及日志、备份、安全均有检查记录。")
		if m.count.value != "0" {
			normal = false
		} else {
			counts = append(counts, m.count.ref)
		}
	}
	if !complete {
		return
	}
	e.results["R-B01"] = []inspectionResult{{"pass", "inspection_dimensions", fmt.Sprintf("%d 份巡检报告均有明确对象和各项检查记录。", len(reports)), "", refs}}
	coverage := e.results["R-A02"]
	if !normal || e.proof.uncertain || e.proof.allClear == nil || len(e.results["R-B03"]) > 0 || len(coverage) == 0 || coverage[0].verdict != "pass" {
		return
	}
	refs = append(append(refs, counts...), e.proof.allClear)
	refs = append(refs, coverage[0].refs...)
	e.results["R-B04"] = []inspectionResult{{"not_applicable", "inspection_all_clear", "各次检查明确正常且异常项数为零，汇总确认无隐患或未结问题。", "", refs}}
	if e.proof.noDeduction != nil && strings.Contains(str(e.proof.allClear, "quote"), "问题、异常") && len(e.results["R-D02"]) == 0 {
		e.results["R-D02"] = []inspectionResult{{"not_applicable", "inspection_no_deductions", "本期无问题、隐患或未结事项，考核材料明确无扣分项。", "", append(refs, e.proof.noDeduction)}}
	}
}
