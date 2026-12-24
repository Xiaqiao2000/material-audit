package main

import (
	"fmt"
	"strings"
	"time"
)

// This index belongs to one frozen evidenceSet. Documents, independent
// executions and the number of linked evaluations are different quantities.
type visitLedger struct {
	groups     []*visitGroup
	links      map[*inspectionEvent]*inspectionEvent
	confirmed  map[*inspectionEvent]bool
	unresolved bool
	notes      []M
}

type visitGroup struct {
	key                      string
	reports, forms, mentions []*inspectionEvent
	subject, work, slot      string
	date                     time.Time
	arrival, departure       inspectionDay
	reportOrigins            map[string]string
	issue                    string
	disputedMonth            bool
	unlinkedClockOnly        bool
}

func (e *serviceEvents) visitReport(v *inspectionEvent, reports map[string]*inspectionEvent) *inspectionEvent {
	if e.ledger != nil {
		return e.ledger.links[v]
	}
	if list := e.reportsByFile[v.report]; len(list) > 0 {
		if len(list) == 1 {
			return list[0]
		}
		return matchBoundReportVisit(v, list, nil)
	}
	return reports[v.report]
}

// matchBoundReportVisit resolves a specific visit inside a multi-visit bound
// report file without overwriting earlier visits. Returns nil when ambiguous.
func matchBoundReportVisit(v *inspectionEvent, candidates []*inspectionEvent, orders map[string]string) *inspectionEvent {
	if len(candidates) == 0 {
		return nil
	}
	pickUnique := func(match func(*inspectionEvent) bool) *inspectionEvent {
		var found *inspectionEvent
		for _, c := range candidates {
			if !match(c) {
				continue
			}
			if found != nil {
				return nil
			}
			found = c
		}
		return found
	}
	if vk := v.visitKey(orders); vk != "" {
		if r := pickUnique(func(c *inspectionEvent) bool { return c.visitKey(orders) == vk }); r != nil {
			return r
		}
	}
	if v.identity.record != "" {
		return pickUnique(func(c *inspectionEvent) bool { return c.identity.record == v.identity.record })
	}
	if v.identity.work != "" {
		if r := pickUnique(func(c *inspectionEvent) bool { return c.identity.work == v.identity.work }); r != nil {
			return r
		}
	}
	if ck := v.clockIntervalKey(); ck != "" {
		if r := pickUnique(func(c *inspectionEvent) bool { return c.clockIntervalKey() == ck }); r != nil {
			return r
		}
	}
	if d := v.execution(); !d.at.IsZero() {
		day := d.date()
		return pickUnique(func(c *inspectionEvent) bool {
			if c.execution().at.IsZero() || c.execution().date() != day {
				return false
			}
			if v.identity.subject != "" && c.identity.subject != "" && v.identity.subject != c.identity.subject {
				return false
			}
			if v.slot != "" && c.slot != "" && v.slot != c.slot {
				return false
			}
			return true
		})
	}
	return nil
}

func (v *inspectionEvent) clockIntervalKey() string {
	a, b := v.days["到场"], v.days["离场"]
	if v.identity.subject != "" && a.clock && b.clock && a.before(b) {
		return "到离场/" + v.identity.subject + "/" + a.at.Format("20060102-150405") + "/" + b.at.Format("20060102-150405")
	}
	return ""
}

func (v *inspectionEvent) visitSources() []M {
	refs := append([]M{}, v.context...)
	for _, k := range []string{"巡检", "到场", "离场"} {
		refs = append(refs, v.days[k].refs...)
	}
	return refs
}

// An order can stand in for an execution number only when a single original
// explicitly binds both. Never extend this alias through another document.
func (v *inspectionEvent) visitKey(orders map[string]string) string {
	id := v.identity
	if id.record != "" {
		return "记录/" + id.record
	}
	if id.work != "" {
		if record := orders[id.work]; record != "" {
			return "记录/" + record
		}
		return "工单/" + id.work
	}
	// Unnumbered rows need a subject and an independent, matching onsite
	// interval. A date alone is insufficient. Unnumbered forms without an
	// explicit report title still join candidate matching by clock interval
	// (held for verification rather than aborting reconciliation).
	if ck := v.clockIntervalKey(); ck != "" && (v.kind == "report" || v.kind == "form" || v.report != "") {
		return ck
	}
	return ""
}

func (g *visitGroup) hold(reason string) {
	if g.issue == "" {
		g.issue = reason
	} else if !strings.Contains(g.issue, reason) {
		g.issue += "、" + reason
	}
}

// A date without a clock still constrains the calendar day. When both sides
// supplied a clock the times must agree as well.
func (d inspectionDay) conflicts(other inspectionDay) bool {
	return !d.at.IsZero() && !other.at.IsZero() && (d.before(other) || other.before(d))
}

func (g *visitGroup) independent(v *inspectionEvent) bool {
	origin, exists := g.reportOrigins[evidenceIdentity(v.file)]
	return !exists || origin != "" && v.embedded && v.report == origin && str(v.file, "id") == origin
}

func (g *visitGroup) add(v *inspectionEvent) {
	switch v.kind {
	case "report":
		g.reports = append(g.reports, v)
		if g.reportOrigins == nil {
			g.reportOrigins = map[string]string{}
		}
		key, file := evidenceIdentity(v.file), str(v.file, "id")
		if old, seen := g.reportOrigins[key]; seen && old != file {
			file = "" // the same bytes also occur in a different file
		}
		g.reportOrigins[key] = file
	case "form":
		g.forms = append(g.forms, v)
	default:
		g.mentions = append(g.mentions, v)
		return
	}
	d, a, b := v.execution(), v.days["到场"], v.days["离场"]
	if v.kind == "report" && !v.identity.mentioned && !v.identity.routine {
		// A document title cannot turn a generic work order into an
		// inspection. Multi-row records may refer back to a table header.
		explicit := false
		for _, ref := range v.visitSources() {
			explicit = explicit || containsAny(str(ref, "quote"), "巡检日期", "巡检时间", "巡检执行", "巡检工单", "巡检对象", "例行巡检")
		}
		if !explicit {
			g.hold("正文未明确例行巡检")
		}
	}
	if v.ambiguous || v.unmatched || v.identity.uncertain || d.at.IsZero() || v.identity.subject == "" {
		g.hold("场次、对象或执行依据待核")
	}
	if g.subject != "" && g.subject != v.identity.subject {
		g.hold("相同编号列出不同对象")
	}
	if g.work != "" && v.identity.work != "" && g.work != v.identity.work {
		g.hold("同一记录列出不同工单")
	}
	if !g.date.IsZero() && g.date != d.date() {
		g.hold("相同编号列出不同日期")
		if g.date.Year() != d.at.Year() || g.date.Month() != d.at.Month() {
			g.disputedMonth = true
		}
	}
	if g.slot != "" && v.slot != "" && g.slot != v.slot {
		g.hold("同一记录标注了不同场次")
	}
	if !a.at.IsZero() && (a.date() != d.date() || !b.at.IsZero() && b.before(a)) ||
		a.conflicts(g.arrival) || b.conflicts(g.departure) {
		g.hold("到离场记录不一致")
	}
	if a.clock || g.arrival.at.IsZero() {
		g.arrival = a
	}
	if b.clock || g.departure.at.IsZero() {
		g.departure = b
	}
	if g.date.IsZero() && !d.at.IsZero() {
		g.date = d.date()
	}
	if g.subject == "" {
		g.subject = v.identity.subject
	}
	if g.work == "" {
		g.work = v.identity.work
	}
	if g.slot == "" {
		g.slot = v.slot
	}
}

// First collect direct references without date or quantity filters. A typo
// in the year must not prevent comparison of an otherwise unique pair.
func (e *serviceEvents) reconcileVisits() {
	l := e.ledger
	l.links = map[*inspectionEvent]*inspectionEvent{}
	l.confirmed = map[*inspectionEvent]bool{}
	byFile := map[string][]*inspectionEvent{}
	orders := map[string]string{}
	orderFromReport := map[string]bool{}
	claims := map[string]string{}
	for _, v := range e.events {
		id := v.identity
		if id.other {
			continue
		}
		if v.kind == "report" {
			byFile[str(v.file, "id")] = append(byFile[str(v.file, "id")], v)
		}
		if id.work != "" && id.record != "" && has([]string{"report", "form", "summary"}, v.kind) {
			// Any claim across report/form/summary can establish a candidate
			// alias or invalidate a conflicting one. Aliases backed only by
			// form/summary bridge events for conflict detection but are held
			// for verification rather than granting a silent pass.
			if old, seen := claims[id.work]; seen && old != id.record {
				claims[id.work] = ""
			} else {
				claims[id.work] = id.record
			}
			if !id.uncertain && !v.ambiguous {
				if v.kind == "report" {
					orders[id.work] = id.record
					orderFromReport[id.work] = true
				} else if _, exists := orders[id.work]; !exists {
					orders[id.work] = id.record
				}
			}
		}
	}
	for work, record := range claims {
		if record == "" {
			orders[work] = ""
			orderFromReport[work] = false
		}
	}
	byKey := map[string]*visitGroup{}
	byClock := map[string][]*visitGroup{}
	// First pass: register reports (and numbered/explicitly linked events) so
	// unnumbered forms with clock intervals can join matching numbered reports.
	for _, v := range e.events {
		id := v.identity
		if id.other {
			if v.kind == "report" || v.kind == "form" || v.kind == "summary" && id.numbered() {
				l.unresolved = l.unresolved || id.routine
				l.notes = append(l.notes, v.visitSources()...)
			}
			continue
		}
		if v.kind != "report" && v.kind != "form" && v.kind != "summary" {
			if id.numbered() && !v.execution().at.IsZero() || id.exception || id.mentioned {
				l.unresolved = true
			}
			continue
		}
		if v.kind == "form" && !id.numbered() && v.report == "" && v.clockIntervalKey() != "" {
			continue // handled in second pass after report groups are indexed
		}
		key := v.visitKey(orders)
		if key == "" {
			if v.kind != "summary" || v.unmatched || v.ambiguous || id.uncertain || v.report == "" && !v.execution().at.IsZero() {
				l.unresolved = true
			}
			continue
		}
		g := byKey[key]
		if g == nil {
			g = &visitGroup{key: key}
			byKey[key] = g
			l.groups = append(l.groups, g)
		}
		if r, seen := orders[id.work]; seen && r == "" {
			g.hold("同一工单指向不同执行记录")
		} else if id.work != "" && id.record == "" && orders[id.work] != "" && !orderFromReport[id.work] {
			g.hold("工单与执行记录映射仅见于关联材料")
		}
		g.add(v)
		if v.kind == "report" {
			if ck := v.clockIntervalKey(); ck != "" {
				already := false
				for _, existing := range byClock[ck] {
					if existing == g {
						already = true
						break
					}
				}
				if !already {
					byClock[ck] = append(byClock[ck], g)
				}
			}
		}
	}
	formCandidateGroup := map[*inspectionEvent]*visitGroup{}
	for _, v := range e.events {
		id := v.identity
		if id.other || v.kind != "form" || id.numbered() || v.report != "" {
			continue
		}
		ck := v.clockIntervalKey()
		if ck == "" {
			continue
		}
		var g *visitGroup
		if matches := byClock[ck]; len(matches) == 1 {
			g = matches[0]
		} else {
			g = byKey[ck]
			if g == nil {
				g = &visitGroup{key: ck}
				byKey[ck] = g
				l.groups = append(l.groups, g)
			}
		}
		formCandidateGroup[v] = g
		g.add(v)
		if len(g.reports) > 0 && !g.reports[0].identity.numbered() {
			g.unlinkedClockOnly = true
		}
		g.hold("评价未注明报告名称或执行编号，仅按到离场时段候选匹配")
	}
	for _, v := range e.events {
		if v.kind != "form" && v.kind != "summary" || v.identity.other {
			continue
		}
		g := formCandidateGroup[v]
		if g == nil {
			g = byKey[v.visitKey(orders)]
		}
		named := byFile[v.report]
		if v.report != "" && len(named) == 0 {
			l.unresolved = true
		}
		if v.unmatched || v.ambiguous || v.identity.uncertain {
			if v.kind == "summary" {
				l.unresolved = true
			}
			continue
		}
		if v.kind == "summary" {
			comparison := g
			if comparison == nil {
				if len(named) == 1 {
					comparison = byKey[named[0].visitKey(orders)]
				} else if matched := matchBoundReportVisit(v, named, orders); matched != nil {
					comparison = byKey[matched.visitKey(orders)]
				}
			}
			if comparison != nil {
				if v.slot != "" && comparison.slot != "" && v.slot != comparison.slot {
					comparison.hold("汇总与原件标注的场次不一致")
				}
				if v.days["到场"].conflicts(comparison.arrival) || v.days["离场"].conflicts(comparison.departure) {
					comparison.hold("汇总与原件的到离场记录不一致")
				}
				if comparison != g {
					comparison.mentions = append(comparison.mentions, v)
				}
			}
		}
		var r *inspectionEvent
		if len(named) == 1 {
			r = named[0]
		} else if len(named) > 1 {
			r = matchBoundReportVisit(v, named, orders)
		}
		order, seen := orders[v.identity.work]
		unclearOrder := seen && order == "" && v.identity.record == ""
		if g != nil && !unclearOrder && len(g.reports) == 1 && v.identity.subject != "" && g.reports[0].identity.subject == v.identity.subject {
			if v.report != "" && v.report != str(g.reports[0].file, "id") {
				g.hold("明示报告与执行编号指向不同记录")
				continue
			}
			r = g.reports[0]
		}
		if r == nil {
			if v.kind == "summary" && (v.report != "" || g != nil) {
				l.unresolved = true
			}
			continue
		}
		if v.embedded && str(v.file, "id") == str(r.file, "id") {
			v.report = str(r.file, "id")
		}
		if source := byKey[r.visitKey(orders)]; source != nil && !source.independent(v) {
			source.hold("关联材料与报告来源不独立")
			continue
		}
		x, y := v.identity, r.identity
		different := func(a, b string) bool { return a != "" && b != "" && a != b }
		if different(x.record, y.record) || different(x.work, y.work) || different(x.subject, y.subject) {
			if g != nil {
				g.hold("关联报告与记录编号或对象不一致")
			} else {
				l.unresolved = true
			}
			kindX, _, _ := strings.Cut(x.subject, "：")
			kindY, _, _ := strings.Cut(y.subject, "：")
			comparable := different(x.record, y.record) || different(x.work, y.work) || kindX == kindY && strings.HasSuffix(kindX, "编号")
			if comparable && !y.uncertain && !r.ambiguous && v.distinctFrom(r) {
				e.metricConflict(v, r, "明确引用的巡检报告与记录所列执行编号或对象不一致。", append(v.visitSources(), r.visitSources()...)...)
			}
			continue
		}
		l.links[v] = r
		if v.kind == "summary" && !v.execution().at.IsZero() && v.execution().date() != r.execution().date() {
			if g != nil {
				g.hold("汇总与原件的执行日期不一致")
			} else {
				l.unresolved = true
			}
		}
	}
	for _, g := range l.groups {
		if len(g.reports) == 0 {
			continue
		}
		first := g.reports[0]
		files := map[string]bool{}
		for _, v := range g.reports {
			files[str(v.file, "id")] = true
			if v.identity.record != "" && v.identity.record == first.identity.record && v.identity.subject != "" && v.identity.subject == first.identity.subject &&
				!v.ambiguous && !first.ambiguous && !v.identity.uncertain && !first.identity.uncertain &&
				!v.execution().at.IsZero() && !first.execution().at.IsZero() && v.execution().date() != first.execution().date() {
				e.dateConflict(v, first, "同一对象的同一执行记录编号列出了不同的巡检日期。", append(v.visitSources(), first.visitSources()...))
			}
		}
		for _, f := range g.forms {
			if f.report != "" && !files[f.report] || !g.independent(f) {
				g.hold("评价未能独立对应报告")
			}
		}
		if len(g.reports) > 1 {
			e.compareVisitCopies(g)
		}
		if g.issue == "" {
			for _, v := range g.forms {
				l.confirmed[v] = true
			}
			for _, v := range g.mentions {
				if l.links[v] != nil && v.identity.subject == g.subject {
					l.confirmed[v] = true
				}
			}
		}
	}
}

// A repeated execution number does not identify a particular file. Compare
// only facts unanimous across all originals, with a directly numbered,
// independent account. Keep each citation without taking a Cartesian
// product of duplicate files and repeated evaluations.
func (e *serviceEvents) compareVisitCopies(g *visitGroup) {
	first := g.reports[0]
	id, day := first.identity, first.execution().date()
	if id.record == "" || id.subject == "" || day.IsZero() {
		return
	}
	var refs, counts []M
	comparable := func(v *inspectionEvent) bool {
		return v.identity.record == id.record && v.identity.subject == id.subject &&
			!v.ambiguous && !v.unmatched && !v.identity.uncertain && !v.execution().at.IsZero()
	}
	countable := func(v *inspectionEvent) bool {
		m := v.metrics
		return !m.unknown && !m.conflicting && m.subject.ref != nil &&
			containsAny(m.subject.label, "编号", "ID") && m.subject.label == first.metrics.subject.label &&
			m.count.ref != nil && m.count.label == first.metrics.count.label
	}
	sameCount := true
	for _, r := range g.reports {
		if !comparable(r) || r.execution().date() != day {
			return
		}
		refs = append(refs, r.visitSources()...)
		sameCount = sameCount && countable(r) && r.metrics.count.value == first.metrics.count.value
		counts = append(counts, r.metrics.count.ref)
	}
	var wrongDay, wrongCount []*inspectionEvent
	for _, rows := range [][]*inspectionEvent{g.forms, g.mentions} {
		for _, v := range rows {
			if v.report != "" || !comparable(v) || !g.independent(v) {
				continue // explicit titles already have their own comparison
			}
			if v.execution().date() != day {
				wrongDay = append(wrongDay, v)
			} else if sameCount && countable(v) && v.metrics.count.value != first.metrics.count.value {
				wrongCount = append(wrongCount, v)
				counts = append(counts, v.metrics.count.ref)
			}
		}
	}
	compare := func(others []*inspectionEvent, reason string, dates bool) {
		if len(others) == 0 {
			return
		}
		evidence := append([]M{}, refs...)
		for _, v := range others {
			evidence = append(evidence, v.visitSources()...)
		}
		keys := []string{"R-B03"}
		if dates {
			keys = append(keys, "timeline", "R-C02")
			e.dateConflict(others[0], first, reason, evidence)
		} else {
			e.metricConflict(others[0], first, reason, append(evidence, counts...)...)
		}
		for _, rows := range [][]*inspectionEvent{g.reports[1:], others[1:]} {
			for _, v := range rows {
				for _, key := range keys {
					e.check(key, v, "doubt", reason)
				}
			}
		}
	}
	compare(wrongDay, "同一执行记录在多份巡检报告中的执行日期一致，与关联材料不符。", true)
	compare(wrongCount, "同一对象同次巡检在多份报告中的异常项数一致，与关联材料不符。", false)
}

// Only complete, fully readable months with an unambiguous execution ledger
// can finish locally. Unclassified records still require semantic review.
// Missing evidence never proves that a service did not take place.
func (e *serviceEvents) visitFrequency(period inspectionSpan) {
	l := e.ledger
	if e.incomplete || e.contractPending || l.unresolved || len(l.groups) == 0 || period.from.Day() != 1 || period.to.AddDate(0, 0, 1).Day() != 1 {
		return
	}
	owner := map[string]*visitGroup{}
	subject := ""
	allUnlinkedClockOnly := true
	for _, g := range l.groups {
		if !g.unlinkedClockOnly {
			allUnlinkedClockOnly = false
		}
		if g.disputedMonth || g.date.IsZero() || g.date.Before(period.from) || g.date.After(period.to) {
			return
		}
		// No approval to pool frequencies across distinct subjects.
		if g.issue == "" && g.subject != "" {
			if subject != "" && subject != g.subject {
				return
			}
			subject = g.subject
		}
		for _, r := range g.reports {
			k := evidenceIdentity(r.file)
			if old, used := owner[k]; used && old != g {
				owner[k] = nil
			} else {
				owner[k] = g
			}
		}
	}
	if allUnlinkedClockOnly {
		return
	}
	type monthVisits struct {
		confirmed, pending int
		slots              map[string]time.Time
	}
	months := map[time.Time]*monthVisits{}
	files := map[string]bool{}
	merged := false
	var detail []string
	refs := append([]M{period.ref}, l.notes...)
	total, pending := 0, 0
	for _, g := range l.groups {
		month := g.date.AddDate(0, 0, 1-g.date.Day())
		m := months[month]
		if m == nil {
			m = &monthVisits{slots: map[string]time.Time{}}
			months[month] = m
		}
		if len(g.reports) == 0 {
			g.hold("评价未找到独立报告")
		}
		if len(g.forms) == 0 {
			g.hold("报告未找到对应评价")
		}
		verdict := "pass"
		label := strings.Replace(g.key, "记录/", "执行记录 ", 1)
		label = strings.Replace(label, "工单/", "工单 ", 1)
		if strings.HasPrefix(g.key, "到离场/") {
			label = g.subject + " 到离场 " + g.arrival.at.Format("15:04") + " 至 " + g.departure.at.Format("01-02 15:04")
		}
		reason := fmt.Sprintf("%s %s，%d条报告记录和%d条评价对应同一场巡检。", g.date.Format("2006-01-02"), label, len(g.reports), len(g.forms))
		if g.issue != "" {
			verdict = "doubt"
			pending++
			m.pending++
			reason = fmt.Sprintf("%s %s，%s。", g.date.Format("2006-01-02"), label, g.issue)
		} else {
			m.confirmed++
			total++
			m.slots[g.slot] = g.date
		}
		detail = append(detail, reason)
		dedicated := false
		for _, r := range g.reports {
			files[str(r.file, "id")] = true
			dedicated = dedicated || owner[evidenceIdentity(r.file)] == g
		}
		merged = merged || g.issue == "" && !dedicated
		for _, rows := range [][]*inspectionEvent{g.reports, g.forms, g.mentions} {
			for _, v := range rows {
				refs = append(refs, v.visitSources()...)
				if v.kind != "summary" {
					e.check("R-A02", v, verdict, reason)
				}
			}
		}
	}
	if len(l.notes) > 0 {
		detail = append(detail, "另有不同服务类型的记录，保留原文，不计为例行巡检。")
	}
	verdict := "pass"
	for m := period.from; !m.After(period.to); m = m.AddDate(0, 1, 0) {
		item := months[m]
		if item == nil {
			item = &monthVisits{}
		}
		note := fmt.Sprintf("%s可证实%d场，待核%d条。", m.Format("2006年01月"), item.confirmed, item.pending)
		switch {
		case item.pending != 0 || item.confirmed > 2:
			verdict = "doubt"
		case item.confirmed < 2:
			note += "缺少独立场次凭证。"
			if verdict == "pass" {
				verdict = "missing"
			}
		case item.slots["月中"].IsZero() || item.slots["月末"].IsZero() || !item.slots["月中"].Before(item.slots["月末"]):
			verdict = "doubt"
			note += "月中、月末场次尚不能分别确认。"
		}
		detail = append(detail, note)
	}
	if merged {
		verdict = "doubt"
		detail = append(detail, "合并报告可记录多场巡检，需另核是否约定分次交付。")
	}
	reason := fmt.Sprintf("本批%d份巡检报告可证实%d场独立巡检。", len(files), total)
	switch {
	case pending > 0:
		reason += fmt.Sprintf("另有%d组凭证尚未配对或存在争议。", pending)
	case merged:
		reason += "合并报告是否满足分次交付要求待核。"
	case verdict == "missing":
		reason += "部分月份缺少独立场次凭证。"
	case verdict == "doubt":
		reason += "需按月核对场次归属。"
	}
	suggestion := ""
	if verdict != "pass" {
		suggestion = "请逐月核对原始执行记录、评价、分次交付及例外依据，凭证缺口不能直接认定未履约。"
	}
	e.results["R-A02"] = []inspectionResult{{verdict, "inspection_frequency", reason, suggestion, refs}, {verdict, "inspection_frequency", strings.Join(detail, "\n"), "", nil}}
}
