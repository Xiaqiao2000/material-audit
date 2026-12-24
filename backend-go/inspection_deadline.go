package main

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Keep receipts independent from document dates and storage metadata. A
// partially understood exception or competing deadline needs semantic review.
type submissionEvidence struct {
	rules                 []submissionRule
	receipts              map[string][]M
	blocked, usedCalendar bool
}

type submissionRule struct {
	target, trigger, unit string
	count                 int
	ref                   M
}

var (
	submissionTarget  = `(?:《[^《》]+》|会议纪要|半年(?:度)?(?:服务)?总结报告|验收申请(?:书|表)?|` + inspectionReport.String() + `|` + inspectionForm.String() + `)`
	submissionName    = regexp.MustCompile(`^(?:报告名称|文件名|文件名称|材料名称)[：:]\s*`)
	submissionClause  = regexp.MustCompile(`^(?:乙方)?(` + submissionTarget + `)?(?:应当|应|须|必须)?(?:于|在)?(?:(巡检|会议|验收期结束|服务期结束)(?:后|次日起)\s*([1-9][0-9]{0,2}|[一二三四五六七八九十])\s*个?(工作日|自然日)内|(当场))(?:向甲方)?提交(` + submissionTarget + `)?[。.]?$`)
	submissionReceipt = regexp.MustCompile(`^(?:材料)?(?:提交|交付|实交|签收|接收)回执[-_0-9]*$`)
	submissionFields  = regexp.MustCompile(`^(?:(?:报告名称|文件名|文件名称|材料名称)[：:]\s*)?(?:《([^《》]+)》|([^|，,；;《》]+))\s*[|，,；;]\s*(巡检|会议|验收期结束|服务期结束)(?:日期|时间|日)[：:]\s*([^|，,；;]+)[|，,；;]\s*(?:实际提交|实交)(?:日期|时间|日)[：:]\s*(.+?)[。]?$`)
)

func (s *submissionEvidence) observe(p passage, ref M) {
	if s.blocked {
		return
	}
	text, name := strings.TrimSpace(p.text), str(p.file, "name")
	if containsAny(text, "延期", "顺延", "宽限", "时限变更", "豁免", "另行约定", "另有约定", "变更提交", "延长提交", "补充协议", "推迟", "改至", "延后", "调整至", "延长至") ||
		containsAny(name, "延期", "顺延", "批准函", "补充协议", "豁免", "变更") {
		s.blocked = true
		return
	}
	if p.contract {
		if containsAny(name+text, "草案", "草稿", "示例", "样例", "作废", "失效", "未生效", "拟签", "计划服务期", "暂定", "除外", "例外", "含当日", "首日", "当日起算", "工作日按", "工作日指", "工作日是指") {
			s.blocked = true
			return
		}
		if !strings.Contains(text, "提交") {
			return
		}
		m := submissionClause.FindStringSubmatch(text)
		if m == nil || (m[1] == "") == (m[6] == "") {
			if containsAny(text, "当场", "日", "时限", "截止", "期限", "变更") {
				s.blocked = true
			}
			return
		}
		n, err := strconv.Atoi(m[3])
		if err != nil && m[3] != "" {
			n = 1 + strings.Index("一二三四五六七八九十", m[3])/len("一")
		}
		s.rules = append(s.rules, submissionRule{m[1] + m[6], m[2], m[4] + m[5], n, ref})
		return
	}
	if !strings.Contains(name, "回执") || !submissionReceipt.MatchString(inspectionTitle(name)) {
		if containsAny(text, "实际提交日期", "实际提交时间", "实交日期", "实交时间") {
			s.blocked = true
		}
		if label := submissionName.FindString(text); label != "" && inspectionKind(name) == "report" {
			declared := strings.Trim(text[len(label):], " 《》。")
			if declared != name && declared != inspectionTitle(name) {
				s.blocked = true
			}
		}
		return
	}
	if text == inspectionTitle(name) {
		return
	}
	if s.receipts == nil {
		s.receipts = map[string][]M{}
	}
	id := str(p.file, "id")
	s.receipts[id] = append(s.receipts[id], ref)
}

// "后" and "次日起" start on the following day. A holiday calendar
// never supplies a default term or a default number of days.
func (r submissionRule) deadline(start time.Time) (time.Time, bool) {
	if r.unit == "自然日" {
		return start.AddDate(0, 0, r.count), true
	}
	if _, known := inspectionCalendar(start); !known {
		return time.Time{}, false
	}
	for remaining := r.count; remaining > 0; {
		start = start.AddDate(0, 0, 1)
		kind, known := inspectionCalendar(start)
		if !known {
			return time.Time{}, false
		}
		if kind == "工作日" || kind == "调休工作日" {
			remaining--
		}
	}
	return start, true
}

// readPeriods also serves date consistency checks and intentionally accepts
// surrounding prose. Deadlines require an unqualified, standalone period.
func submissionPeriod(span inspectionSpan) bool {
	raw := strings.TrimSpace(str(span.ref, "quote"))
	label := inspectionRange.FindString(raw)
	if label == "" || !strings.HasPrefix(raw, label) {
		return false
	}
	first, tail := inspectionDateAt(raw[len(label):], nil)
	sep := inspectionTo.FindString(tail)
	if sep == "" || first.clock || first.date() != span.from {
		return false
	}
	last, rest := inspectionDateAt(tail[len(sep):], nil)
	return !last.clock && last.date() == span.to && strings.Trim(rest, " 。.;；") == ""
}

func (e *serviceEvents) checkSubmissions(set evidenceSet) {
	s := &e.submissions
	term, ok := inspectionPeriod(e.term)
	if !ok || s.blocked || e.incomplete || e.contractPending || len(set.contracts) != 1 || len(s.rules) == 0 || len(s.receipts) == 0 ||
		!submissionPeriod(term) ||
		len(e.results["R-C01"])+len(e.results["R-C02"]) != 0 {
		return
	}
	// One complete receipt for each exact filename. A second receipt may
	// describe a resubmission, not the original delivery.
	type receipt struct {
		fields []string
		file   M
		refs   []M
	}
	byName := map[string]receipt{}
	counts := map[string]int{}
	for _, file := range set.files {
		counts[str(file, "name")]++
		refs := s.receipts[str(file, "id")]
		if len(refs) == 0 {
			continue
		}
		var parts []string
		for _, ref := range refs {
			parts = append(parts, strings.TrimSpace(str(ref, "quote")))
		}
		m := submissionFields.FindStringSubmatch(strings.Join(parts, "|"))
		if m == nil {
			return
		}
		name := strings.TrimSpace(m[1] + m[2])
		if _, exists := byName[name]; exists {
			return
		}
		byName[name] = receipt{m, file, refs}
	}
	contract := set.contracts[0]
	for _, v := range e.events {
		name := str(v.file, "name")
		rec, exists := byName[name]
		if !exists || counts[name] != 1 || v.ambiguous || v.embedded || v.unmatched || v.kind != inspectionKind(name) ||
			containsAny(name, "草稿", "计划", "样例", "模板", "作废", "回执") || evidenceIdentity(v.file) == evidenceIdentity(rec.file) ||
			evidenceIdentity(contract) == evidenceIdentity(v.file) || evidenceIdentity(contract) == evidenceIdentity(rec.file) {
			continue
		}
		var matches []submissionRule
		for _, r := range s.rules {
			if r.target == "《"+name+"》" || !strings.HasPrefix(r.target, "《") && inspectionKind(r.target) == v.kind && strings.Contains(name, r.target) {
				matches = append(matches, r)
			}
		}
		if len(matches) != 1 {
			continue
		}
		rule := matches[0]
		trigger := rec.fields[3]
		if rule.unit == "当场" && v.kind != "form" || rule.unit != "当场" && rule.trigger != trigger {
			continue
		}
		day, tail := inspectionDateAt(strings.TrimSpace(rec.fields[4]), nil)
		actual, end := inspectionDateAt(strings.TrimSpace(rec.fields[5]), nil)
		if tail != "" || end != "" || day.at.IsZero() || actual.at.IsZero() || actual.before(day) || day.date().Before(term.from) || day.date().After(term.to) {
			continue
		}
		var base inspectionDay
		pattern := "2006-01-02"
		switch {
		case v.kind == "report" && trigger == "巡检", v.kind == "meeting" && trigger == "会议":
			base = v.days[trigger]
			if len(base.refs) == 0 || !strings.Contains(str(base.refs[0], "quote"), trigger) {
				continue
			}
		case (v.kind == "application" || v.kind == "summary") && (trigger == "验收期结束" || trigger == "服务期结束"):
			periods := e.application
			if v.kind == "summary" {
				periods = e.summary
			}
			period, valid := inspectionPeriod(periods)
			if !valid || !submissionPeriod(period) || period.from.Before(term.from) || trigger == "服务期结束" && period.to != term.to ||
				!strings.HasPrefix(str(period.ref, "quote"), strings.TrimSuffix(trigger, "结束")) {
				continue
			}
			base = inspectionDay{at: period.to, refs: []M{period.ref}}
		case v.kind == "form" && trigger == "巡检" && rule.unit == "当场" && !v.remote:
			arrival, leave := v.days["到场"], v.days["离场"]
			if !arrival.clock || !leave.clock || !actual.clock || !arrival.before(leave) || arrival.date() != leave.date() || actual.before(arrival) {
				continue
			}
			base = leave
			base.refs = append(append([]M{}, arrival.refs...), leave.refs...)
			pattern = "2006-01-02 15:04:05"
		default:
			continue
		}
		if base.date() != day.date() || base.clock && day.clock && base.at != day.at ||
			!submissionSource(contract, term.ref, rule.ref) || !submissionSource(v.file, base.refs...) || !submissionSource(rec.file, rec.refs...) {
			continue
		}
		due := base.at
		if rule.unit != "当场" {
			if actual.before(base) || !v.days["生成"].at.IsZero() && actual.before(v.days["生成"]) {
				continue
			}
			due, ok = rule.deadline(day.date())
			if !ok || rule.unit == "工作日" && actual.at.Year() != due.Year() {
				continue
			}
			actual.at = actual.date()
		}
		verdict := "pass"
		basis := "合同要求当场提交，记录的离场时间为"
		if rule.unit != "当场" {
			basis = fmt.Sprintf("按合同自%s%s次日起算%d个%s，截止日为", day.date().Format(pattern), trigger, rule.count, rule.unit)
		}
		reason := fmt.Sprintf("《%s》%s%s，回执载明实际提交于%s。", name, basis, due.Format(pattern), actual.at.Format(pattern))
		if actual.at.After(due) {
			verdict = "fail"
			s.usedCalendar = s.usedCalendar || rule.unit == "工作日"
			refs := append([]M{term.ref, rule.ref}, base.refs...)
			e.results["R-C04"] = append(e.results["R-C04"], inspectionResult{"fail", "inspection_submission_late", reason, "请核实逾期原因及经批准的延期依据。", append(refs, rec.refs...)})
		}
		e.check("R-C04", v, verdict, reason)
	}
}

func submissionSource(file M, refs ...M) bool {
	for _, ref := range refs {
		if str(file, "id") == "" || str(file, "parse_version_id") == "" || str(file, "id") != str(ref, "snapshot_file_id") ||
			str(file, "parse_version_id") != str(ref, "parse_version_id") || str(ref, "segment_id") == "" {
			return false
		}
	}
	return len(refs) > 0
}
