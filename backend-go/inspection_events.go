package main

import (
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// One immutable batch analysis. Source passages, including physical table rows,
// are examined in original order. A reference to a report is not a new visit.
type serviceEvents struct {
	ledger                      *visitLedger
	reportsByFile               map[string][]*inspectionEvent
	proof                       inspectionProof
	submissions                 submissionEvidence
	events                      []*inspectionEvent
	application, term, summary  []inspectionSpan
	results                     map[string][]inspectionResult
	checks                      map[string][]M
	workdays                    []M
	incomplete, contractPending bool
	calendarUnknown             map[string]bool
	cadence                     M
}

type inspectionDay struct {
	at    time.Time
	clock bool
	refs  []M
}
type inspectionSpan struct {
	from, to time.Time
	ref      M
}
type inspectionEvent struct {
	identity                             visitIdentity
	metrics                              inspectionMetrics
	file                                 M
	kind, slot, report                   string
	context                              []M
	days                                 map[string]inspectionDay
	observation                          inspectionSpan
	ambiguous, onsite, remote, unmatched bool
	embedded, explanation                bool
	clockContextUnclear                  bool // affects only same-visit clock prompts on new reviews
}
type inspectionResult struct {
	verdict, code, reason, suggestion string
	refs                              []M
}

var (
	inspectionForm         = regexp.MustCompile(`巡检(?:服务)?(?:记录(?:及|与)?)?评价表`)
	inspectionSection      = regexp.MustCompile(`^(?:(?:附件|附表)\s*[一二三四五六七八九十0-9]*[、.：:\s]*)?` + inspectionForm.String() + `$`)
	inspectionCancelled    = regexp.MustCompile(`(?:^|[（(，,。；;：:|\s])(?:本次|该次)?(?:现场)?(?:巡检|培训|会议|活动|服务)?(?:已取消|取消|未执行|未实施|未开展|未举行|未进行|未到场|已延期|作废)(?:$|[）)，,。；;：:|\s])`)
	inspectionPlanTitle    = regexp.MustCompile(`^(?:现场)?(?:巡检|会议|培训|活动|服务)?(?:计划|拟定安排|预定安排)[：:]?$`)
	inspectionVisitSummary = regexp.MustCompile(`巡检(?:服务)?总结报告`)
	inspectionReport       = regexp.MustCompile(`(?:巡检(?:服务|检查|分析|工作)?报告|` + inspectionVisitSummary.String() + `)`)
	inspectionOrdinal      = regexp.MustCompile(`^(.*` + inspectionReport.String() + `[-_ 　第]*)([0-9]{1,3})(期|次)?$`)
	inspectionVersion      = regexp.MustCompile(`(?i)[-_. 　]*(?:v|版本)[0-9]+(?:\.[0-9]+)*$`)
	inspectionOnsite       = regexp.MustCompile(`(?:^|[\s　|，,；;。:：（(])(?:本次|实际)?现场(?:巡检|培训|会议|开会|服务|实施|进行|$)|(?:服务方式|地点|形式|方式)[：:\s　|]*现场`)
	inspectionCadence      = regexp.MustCompile(`(?:^|[。；;，,：:\s|])每月(?:月中[、，,和与及]月[末底]|中[、，,和与及]月[末底])各(?:巡检)?[一1]次`)
	inspectionField        = regexp.MustCompile(`(?:^|[\s　|，,；;。:：（(])(?:本次|实际)?(?:现场)?(封面巡检|封面报告生成|巡检(?:执行)?|执行|(?:(?:服务商|服务)?工程师)?(?:到场|到达现场|抵达现场|离场|离开现场)|报告生成|生成|报告出具|评价|培训|会议|开会|验收签署|验收申请|签署|签字)(日期|时间|日)[：:\s　|为]*`)
	inspectionRange        = regexp.MustCompile(`(?:^|[\s　|，,；;。:：（(])(?:本次|本期)?(验收(?:服务)?(?:期间|周期|时段|期)|合同(?:服务)?(?:期限|周期|期)|服务(?:期限|期间|周期|期)|统计(?:期间|周期|时段)|观察周期|监控周期|数据周期|巡检周期)[：:\s　|自]*`)
	inspectionDate         = regexp.MustCompile(`^(20[0-9]{2}(?:[ 　]*年[ 　]*[0-9]{1,2}[ 　]*月[ 　]*[0-9]{1,2}(?:[ 　]*日)?|[-/.][0-9]{1,2}[-/.][0-9]{1,2}日?|[0-9]{4}))(?:[ T　]*(?:([0-9]{1,2})[:：]([0-9]{2})(?:[:：]([0-9]{2}))?|([0-9]{1,2})[ 　]*时[ 　]*([0-9]{1,2})[ 　]*分))?`)
	invalidVisitClock      = regexp.MustCompile(`^[ T　]*[0-9]+[ 　]*(?:时|[:：])`)
	inspectionTo           = regexp.MustCompile(`^[\s　]*(?:至|到|~|～|—|–|-)[\s　]*`)
	inspectionSlot         = regexp.MustCompile(`月中|月末|月底`)
	inspectionName         = regexp.MustCompile(`《([^《》\r\n]+)》|(?:^|[|：:，,；;\t])\s*([^|：:，,；;《》\t\r\n]+)`)
	inspectionException    = regexp.MustCompile(`(?:节假日|周末|休息日|非工作日|加班|调休).{0,32}(?:已|确认|说明|同意|审批|批准|安排)|(?:同意|安排|确认|批准).{0,32}(?:节假日|周末|休息日|非工作日|加班)|甲方(?:已)?(?:确认|同意|安排)|应甲方要求`)
)

func inspectionDateAt(raw string, ref []M) (inspectionDay, string) {
	m := inspectionDate.FindStringSubmatch(raw)
	if m == nil {
		return inspectionDay{}, raw
	}
	tail := raw[len(m[0]):]
	if tail != "" && (tail[0] >= '0' && tail[0] <= '9' || strings.HasPrefix(tail, ":") || strings.HasPrefix(tail, "：")) {
		return inspectionDay{}, raw
	}
	if m[5] != "" {
		m[2], m[3] = m[5], m[6]
	} else if m[2] == "" && invalidVisitClock.MatchString(tail) {
		return inspectionDay{}, raw
	}
	value := strings.Join(strings.Fields(m[1]), "")
	if len(value) == 8 && !strings.ContainsAny(value, "-/.年月") {
		value = value[:4] + "-" + value[4:6] + "-" + value[6:]
	}
	day := dateValue(value)
	h, _ := strconv.Atoi(m[2])
	minute, _ := strconv.Atoi(m[3])
	second, _ := strconv.Atoi(m[4])
	if day.IsZero() || h > 23 || minute > 59 || second > 59 {
		return inspectionDay{}, raw
	}
	return inspectionDay{day.Add(time.Duration(h*3600+minute*60+second) * time.Second), m[2] != "", ref}, tail
}

func (d inspectionDay) date() time.Time { return d.at.Truncate(24 * time.Hour) }
func (d inspectionDay) before(other inspectionDay) bool {
	if d.clock && other.clock {
		return d.at.Before(other.at)
	}
	return d.date().Before(other.date())
}

func inspectionAggregateTitle(name string) bool {
	return strings.Contains(name, "汇总") && strings.Contains(name, "巡检") ||
		strings.Contains(name, "总结") && containsAny(name, "半年", "年度", "全年", "年终", "季度")
}

// Title classification only. A single visit may itself be called a 总结报告.
// Such a title still needs a concrete visit in the body before it is counted.
func inspectionKind(name string) string {
	switch {
	case inspectionAggregateTitle(name) || strings.Contains(name, "总结") && !inspectionVisitSummary.MatchString(name):
		return "summary"
	case strings.Contains(name, "验收申请"):
		return "application"
	case strings.Contains(name, "维护报告") || strings.Contains(name, "维护服务报告"):
		return "maintenance"
	case inspectionForm.MatchString(name):
		return "form"
	case inspectionReport.MatchString(name):
		return "report"
	case strings.Contains(name, "培训"):
		return "training"
	case strings.Contains(name, "会议") || strings.Contains(name, "纪要"):
		return "meeting"
	}
	return ""
}

func inspectionFormTitle(text string) bool {
	return inspectionForm.MatchString(text) && !strings.ContainsAny(text, "《》见") &&
		(!strings.Contains(text, "附") || strings.HasPrefix(text, "附件") || strings.HasPrefix(text, "附表")) &&
		utf8.RuneCountInString(text) <= 70
}

func inspectionHasForms(sources []passage) bool {
	for _, p := range sources {
		if !inspectionForm.MatchString(p.text) {
			continue
		}
		for _, line := range strings.Split(p.text, "\n") {
			if inspectionFormTitle(strings.TrimSpace(line)) {
				return true
			}
		}
	}
	return false
}

func (v *inspectionEvent) setSlot(text string) {
	for _, s := range inspectionSlot.FindAllString(text, -1) {
		if s == "月底" {
			s = "月末"
		}
		if v.slot != "" && s != v.slot {
			v.ambiguous = true
		}
		v.slot = s
	}
}

func (v *inspectionEvent) execution() inspectionDay {
	if d, ok := v.days["巡检"]; ok {
		return d
	}
	return v.days["到场"]
}

// An original report and a separate, explicitly linked evaluation section
// may share a file. A renamed copy of that file is never another source.
func (v *inspectionEvent) distinctFrom(report *inspectionEvent) bool {
	if str(report.file, "id") == str(v.file, "id") {
		return v.embedded && v.report != "" && v.report == str(report.file, "id")
	}
	return evidenceIdentity(v.file) != evidenceIdentity(report.file)
}

// Only the whole name or its whole, unambiguous extensionless title can join
// records. In particular an ordinal and a version suffix are never stripped.
func inspectionTitle(name string) string {
	ext := filepath.Ext(name)
	if has([]string{".doc", ".docx", ".xls", ".xlsx", ".pdf", ".txt", ".html", ".ppt", ".pptx"}, strings.ToLower(ext)) {
		return strings.TrimSuffix(name, ext)
	}
	return name
}

func inspectServiceEvents(set evidenceSet) *serviceEvents {
	return inspectBatchEvents(set, false)
}

// A retry retains the inspection semantics frozen when the audit started.
func inspectBatchEvents(set evidenceSet, reconcile bool) *serviceEvents {
	e := &serviceEvents{results: map[string][]inspectionResult{}, checks: map[string][]M{}, calendarUnknown: map[string]bool{}}
	if reconcile {
		e.ledger = &visitLedger{}
	}
	byFile := map[string][]passage{}
	var documents []M
	reportNames := map[string]string{}
	seen := map[string]bool{}
	add := func(file M) {
		id, name := str(file, "id"), str(file, "name")
		if seen[id] {
			return
		}
		seen[id] = true
		documents = append(documents, file)
		// The body of a renamed file may still identify a report. A
		// reference is accepted later only if its actual role agrees.
		if reconcile || inspectionKind(name) == "report" {
			for _, k := range unique([]string{name, inspectionTitle(name)}) {
				if _, ok := reportNames[k]; ok {
					reportNames[k] = ""
				} else {
					reportNames[k] = id
				}
			}
		}
	}
	for _, f := range set.files {
		add(f)
	}
	for _, p := range set.passages {
		if p.contract {
			if fileNeedsManualReview(p.file) {
				e.contractPending = true
				continue
			}
			for _, line := range inspectionLines(p) {
				quote, _ := citation(line, line.text)
				e.submissions.observe(line, quote)
				e.readPeriods(line.text, quote, "contract", nil)
				if reconcile && strings.Contains(line.text, "巡检") && containsAny(line.text, "每周", "每月", "每季", "每年", "每半年", "频次", "补做", "延期", "豁免") &&
					(!inspectionCadence.MatchString(line.text) || containsAny(line.text, "免", "不", "无", "改为", "调整", "变更", "延期")) {
					// The accepted specialty rule has fixed mid/end-of-month
					// slots. A variant clause needs the full contract review.
					e.ledger.unresolved = true
				}
				if inspectionCadence.MatchString(line.text) && inspectionReport.MatchString(line.text) && !inspectionAggregateTitle(line.text) && inspectionForm.MatchString(line.text) && !strings.ContainsAny(line.text, "免不无") {
					e.cadence = quote
				}
			}
			continue
		}
		add(p.file)
		id := str(p.file, "id")
		byFile[id] = append(byFile[id], p)
	}
	for _, file := range set.contracts {
		if fileNeedsManualReview(file) {
			e.contractPending = true
		}
	}
	// Map vertical headers through the existing validated sparse grid. Never
	// pair a date in an adjacent column merely because an empty cell vanished.
	rows := map[[2]string]*gridRow{}
	for _, t := range nativeTables(set) {
		if t.issue != "" {
			if t.contract {
				e.contractPending = true
			} else {
				e.incomplete = true
			}
			continue
		}
		for _, row := range t.rows {
			rows[[2]string{str(t.file, "id"), str(row.src.seg, "id")}] = row
		}
	}
	for _, f := range documents {
		id := str(f, "id")
		if zipName(str(f, "name")) && str(f, "parse_status") == "raw_only" && !fileNeedsManualReview(f) {
			continue
		}
		if len(byFile[id]) == 0 || fileNeedsManualReview(f) {
			e.incomplete = true
			if inspectionKind(str(f, "name")) == "application" {
				e.contractPending = true
			}
			continue
		}
		e.scanDocument(f, byFile[id], rows, reportNames)
	}
	if reconcile {
		e.reconcileVisits()
	}
	e.compareEvents()
	e.compareAdjacentPeriods()
	e.checkSubmissions(set)
	return e
}

func inspectionLines(p passage) []passage {
	var out []passage
	for _, text := range strings.Split(p.text, "\n") {
		if strings.TrimSpace(text) != "" {
			line := p
			line.text = text
			out = append(out, line)
		}
		p.start += utf8.RuneCountInString(text) + 1
	}
	return out
}

type inspectionColumn struct {
	field string
	ref   M
}

type inspectionReading struct {
	field string
	day   inspectionDay
	visit bool
}

// Read native coordinates before interpreting prose. Missing or invalid
// coordinates must not shift a value into the preceding empty field.
func readInspectionFields(text string, quote M, row *gridRow, physical bool, previous map[int]inspectionColumn, linkedSummary bool) (fields []inspectionReading, header map[int]inspectionColumn, uncertain bool) {
	header = previous
	read := func(field, value string, refs ...M) {
		d, tail := inspectionDateAt(value, refs)
		if d.at.IsZero() || inspectionTo.MatchString(tail) && !strings.HasPrefix(strings.TrimSpace(tail), "到场") && !strings.HasPrefix(strings.TrimSpace(tail), "到达现场") {
			uncertain = true
			return
		}
		_, short, engineer := strings.Cut(field, "工程师")
		if engineer {
			field = short
		}
		visit := field == "巡检" || field == "巡检执行" || engineer && (field == "到场" || field == "到达现场" || field == "抵达现场") &&
			row != nil && str(tableContext(row.src), "kind") == "checklist"
		switch field {
		case "执行", "巡检执行":
			field = "巡检"
		case "抵达现场", "到达现场":
			field = "到场"
		case "离开现场":
			field = "离场"
		case "报告生成", "报告出具":
			field = "生成"
		case "开会":
			field = "会议"
		case "签字":
			field = "签署"
		}
		fields = append(fields, inspectionReading{field, d, visit})
	}
	if row != nil {
		labels := map[int]inspectionColumn{}
		for _, c := range row.cells {
			if c.pending {
				uncertain = true
				continue
			}
			if strings.TrimSpace(c.text) == "服务时间" && len(row.cells) > 1 && !containsAny(text, "计划", "预计", "拟定", "预定", "预约", "延期", "取消") {
				labels[c.col] = inspectionColumn{"服务时间", quote}
			} else if m := inspectionField.FindStringSubmatch(c.text); m != nil && m[0] == c.text {
				labels[c.col] = inspectionColumn{m[1], quote}
				if next := row.at(c.lastCol + 1); next != nil && !next.pending && next.row == row.n && inspectionDate.MatchString(next.text) {
					read(m[1], next.text, quote)
				}
			} else if col, ok := header[c.col]; ok && inspectionDate.MatchString(c.text) {
				if col.field == "服务时间" {
					// Only the summary row explicitly naming this visit can
					// identify the date. A plan or a neighbouring row cannot.
					if linkedSummary {
						read("巡检", c.text, col.ref, quote)
					}
				} else {
					read(col.field, c.text, col.ref, quote)
				}
			}
		}
		if len(labels) > 0 {
			header = nil
			if len(fields) == 0 {
				header = labels
			}
		}
	}
	for _, m := range inspectionField.FindAllStringSubmatchIndex(text, -1) {
		if m[1] == len(text) || physical && strings.Contains(text[m[3]:m[1]], "|") {
			continue
		}
		read(text[m[2]:m[3]], text[m[1]:], quote)
	}
	return fields, header, uncertain
}

func (e *serviceEvents) scanDocument(file M, sources []passage, rows map[[2]string]*gridRow, names map[string]string) {
	name, id := str(file, "name"), str(file, "id")
	kind := inspectionKind(name)
	// A bound volume may be titled simply 系统维护. Require evidence of
	// the embedded form before treating its service period as a summary.
	if kind == "" && strings.Contains(name, "系统维护") && inspectionHasForms(sources) {
		kind = "maintenance"
	}
	verifyVisit := kind == "report" && inspectionVisitSummary.MatchString(name)
	visit := false
	var current *inspectionEvent
	open := func(role string, context ...M) {
		current = &inspectionEvent{file: file, kind: role, days: map[string]inspectionDay{}, context: context}
		if e.ledger == nil && (role == "report" || role == "form") {
			current.setSlot(name)
		}
		e.events = append(e.events, current)
	}
	open(kind)
	primary := current
	var header map[int]inspectionColumn
	var ids map[int]inspectionColumn
	lastTable := ""
	for _, p := range sources {
		table := readingTableID(p)
		if table == "" || table != lastTable {
			header = nil
			ids = nil
		}
		lastTable = table
		row := rows[[2]string{id, str(p.seg, "id")}]
		lines := inspectionLines(p)
		if row != nil && flag(p.seg, "_table_header") {
			// A line break inside a heading cannot shift its neighbouring
			// columns. Cite the full physical header along with each value.
			lines = []passage{p}
		} else if strings.Contains(p.text, "\n") {
			row = nil
			header = nil
			ids = nil
		}
		for _, src := range lines {
			text := strings.TrimSpace(src.text)
			quote, _ := citation(src, text)
			e.submissions.observe(src, quote)
			e.readPeriods(text, quote, kind, current)
			if current == primary && (kind == "" || verifyVisit && inspectionAggregateTitle(text)) && len(current.days) == 0 && !strings.ContainsAny(text, "：:|《》") && utf8.RuneCountInString(text) < 60 {
				if k := inspectionKind(text); k != "" {
					kind = k
					current.kind = k
					current.context = []M{quote}
					verifyVisit = k == "report" && inspectionVisitSummary.MatchString(text)
				}
			}
			title := inspectionFormTitle(text)
			if title && (kind != "report" || inspectionSection.MatchString(text)) && (kind != "form" || len(current.days) > 0) {
				open("form", quote)
				current.embedded = kind == "report"
				header = nil
				ids = nil
			}
			link := ""
			soleReference := false
			named := current.kind != "report" && (inspectionReport.MatchString(text) || e.ledger != nil && containsAny(text, "报告名称：", "报告名称:"))
			if named {
				for _, m := range inspectionName.FindAllStringSubmatch(text, -1) {
					key := strings.TrimSpace(m[1] + m[2])
					if target := names[key]; target != "" {
						if link != "" && link != target {
							link = ""
							current.ambiguous = true
							break
						}
						link = target
						label := strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(text, "报告名称："), "报告名称:"))
						soleReference = label == key || label == "《"+key+"》"
					}
				}
			}
			fields, next, uncertain := readInspectionFields(text, quote, row, table != "", header, kind == "summary" && link != "" && current.kind != "form")
			header = next
			var identity visitIdentity
			if e.ledger != nil {
				identity, ids = readVisitIdentity(text, quote, row, table != "", ids)
			}
			unmatched := named && link == "" && (strings.Contains(text, "报告名称") || strings.Contains(text, "《") || inspectionTitle(text) != text)
			if e.ledger != nil && current.newVisit(identity, fields) {
				// A bound report can carry several independently numbered
				// executions. Do not borrow the preceding record's fields.
				embedded := current.embedded
				open(current.kind)
				current.embedded = embedded
			} else if kind == "summary" && current.kind != "form" && (link != "" || unmatched || len(fields) > 0 && current.report == "" && (e.ledger == nil || !current.identity.numbered())) {
				open("summary")
			} else if current.kind == "form" && !title && len(current.days) > 0 && ((link != "" || unmatched) && (current.report != "" || current.unmatched) || len(header) > 0 && len(fields) > 0) {
				open("form")
			}
			if e.ledger != nil {
				current.observeVisit(identity, text, quote)
				// The inspection method can be in another row of this form.
				// Do not use it to change visit identity or service counts.
				current.clockContextUnclear = current.clockContextUnclear || unclearClockContext(text)
			}
			// A proposed or cancelled date cannot serve as proof of execution.
			planned := len(fields) > 0 && containsAny(text, "计划", "拟于", "拟定", "预计", "预定", "预约", "延期", "取消", "未执行", "未实施", "未开展")
			cancelled := inspectionCancelled.MatchString(text) && !inspectionItem.MatchString(text)
			current.ambiguous = current.ambiguous || uncertain || planned || cancelled || inspectionPlanTitle.MatchString(text)
			current.explanation = current.explanation || current.explainedBy(text)
			if unmatched {
				current.unmatched = true
				current.context = append(current.context, quote)
				if current.kind == "form" && e.ledger == nil {
					current.setSlot(text)
				}
			}
			if link != "" {
				if e.ledger != nil && current.report != "" && current.report != link {
					current.ambiguous = true
				}
				current.report = link
				current.context = append(current.context, quote)
			}
			if inspectionOnsite.MatchString(text) {
				current.onsite = true
				current.context = append(current.context, quote)
			}
			if containsAny(text, "远程", "线上", "非现场") {
				current.remote = true
			}
			if e.ledger == nil && (current.kind == "report" || current.kind == "form") && (title || len(fields) > 0 || link != "") {
				current.setSlot(text)
			}
			e.observeMetrics(current, src, quote, row, len(fields) > 0, soleReference && link != "")
			for _, f := range fields {
				visit = visit || current == primary && f.visit
				if old, ok := current.days[f.field]; ok {
					if !old.before(f.day) && !f.day.before(old) {
						continue
					}
					current.ambiguous = true
				}
				current.days[f.field] = f.day
			}
		}
	}
	// An unqualified 执行日期 may describe unrelated work. An explicit
	// inspection date or a named inspection target plus observations ties
	// the report to a visit. Otherwise leave the batch to semantic review.
	hasTarget := primary.metrics.subject.ref != nil && (len(primary.metrics.dimensions) > 0 || !primary.execution().at.IsZero())
	if verifyVisit && !visit && !hasTarget {
		primary.kind = ""
		e.incomplete = true
	}
}

func (e *serviceEvents) readPeriods(text string, ref M, role string, v *inspectionEvent) {
	for _, m := range inspectionRange.FindAllStringSubmatchIndex(text, -1) {
		field := text[m[2]:m[3]]
		a, tail := inspectionDateAt(text[m[1]:], nil)
		sep := inspectionTo.FindString(tail)
		if a.at.IsZero() || sep == "" {
			continue
		}
		b, _ := inspectionDateAt(tail[len(sep):], nil)
		if b.at.IsZero() {
			continue
		}
		p := inspectionSpan{a.date(), b.date(), ref}
		switch {
		case role == "contract":
			if strings.HasPrefix(field, "合同") || strings.HasPrefix(field, "服务") {
				e.term = append(e.term, p)
			}
		case role == "application" && (strings.HasPrefix(field, "验收") || strings.HasPrefix(field, "服务")):
			e.application = append(e.application, p)
		case (role == "summary" || role == "maintenance") && (strings.HasPrefix(field, "验收") || strings.HasPrefix(field, "服务")):
			e.summary = append(e.summary, p)
		case role == "report" && (strings.HasPrefix(field, "统计") || field == "观察周期" || field == "数据周期" || field == "监控周期"):
			if v.observation.ref != nil && (v.observation.from != p.from || v.observation.to != p.to) {
				v.ambiguous = true
			}
			v.observation = p
		}
	}
}

// A conflict between sources does not establish which file was wrong.
func (e *serviceEvents) dateConflict(a, b *inspectionEvent, reason string, refs []M) {
	refs = append(refs, a.context...)
	verdict := "fail"
	if b != nil {
		refs = append(refs, b.context...)
		verdict = "doubt"
	}
	keys := []string{"R-C02", "timeline"}
	if a.kind == "report" || b != nil && b.kind == "report" {
		keys = append(keys, "R-B03")
	}
	for _, key := range keys {
		e.results[key] = append(e.results[key], inspectionResult{"fail", "inspection_dates", reason, "请对照原始服务记录核实并更正日期。", refs})
		e.check(key, a, verdict, reason)
		if b != nil {
			e.check(key, b, verdict, reason)
		}
	}
}

func (e *serviceEvents) check(code string, v *inspectionEvent, verdict, reason string) {
	if fileNeedsManualReview(v.file) {
		return
	}
	e.checks[code] = append(e.checks[code], M{"file_id": v.file["id"], "verdict": verdict, "reason": reason})
}

func inspectionPeriod(periods []inspectionSpan) (inspectionSpan, bool) {
	if len(periods) == 0 || periods[0].from.After(periods[0].to) {
		return inspectionSpan{}, false
	}
	p := periods[0]
	for _, other := range periods[1:] {
		if p.from != other.from || p.to != other.to {
			return inspectionSpan{}, false
		}
	}
	return p, true
}

func (e *serviceEvents) compareEvents() {
	window, accepted := inspectionPeriod(e.application)
	term, agreed := inspectionPeriod(e.term)
	summary, stated := inspectionPeriod(e.summary)
	agreed = agreed && !e.contractPending
	within := accepted && agreed && !window.from.Before(term.from) && !window.to.After(term.to)
	if accepted && agreed && !within {
		e.results["R-C01"] = append(e.results["R-C01"], inspectionResult{"fail", "inspection_term", "申请列出的验收期间超出合同明示的服务期限。", "请核实本次申请期间及有效合同变更依据。", []M{window.ref, term.ref}})
	}
	if within && stated && (window.from != summary.from || window.to != summary.to) {
		e.results["R-C01"] = append(e.results["R-C01"], inspectionResult{"fail", "inspection_scope", "申请与本批汇总材料标注的服务期间不一致。", "请核实汇总材料对应的验收周期。", []M{window.ref, term.ref, summary.ref}})
	}
	reports := map[string]*inspectionEvent{}
	e.reportsByFile = map[string][]*inspectionEvent{}
	for _, v := range e.events {
		if v.kind == "report" {
			fid := str(v.file, "id")
			e.reportsByFile[fid] = append(e.reportsByFile[fid], v)
			if _, exists := reports[fid]; !exists {
				reports[fid] = v
			}
		}
	}
	e.linkApprovals(reports)
	for _, v := range e.events {
		if fileNeedsManualReview(v.file) || v.ambiguous || e.ledger != nil && v.identity.other && (v.kind == "report" || v.kind == "form") {
			e.calendarUnknown[str(v.file, "id")] = true
			continue
		}
		d := v.execution()
		if v.kind == "report" || v.kind == "form" || v.kind == "summary" && (v.report != "" || e.ledger != nil && e.ledger.links[v] != nil) {
			check := func(earlier, later inspectionDay, reason string) {
				if !earlier.at.IsZero() && !later.at.IsZero() && later.before(earlier) {
					e.dateConflict(v, nil, reason, append(earlier.refs, later.refs...))
				}
			}
			for _, f := range []string{"巡检", "报告生成"} {
				cover, body := v.days["封面"+f], v.days[f]
				if f == "报告生成" {
					body = v.days["生成"]
				}
				if !cover.at.IsZero() && !body.at.IsZero() && cover.date() != body.date() {
					e.dateConflict(v, nil, "封面与正文的"+f+"日期不一致。", append(cover.refs, body.refs...))
				}
			}
			check(v.days["到场"], v.days["离场"], "同次巡检的离场时间早于到场时间。")
			check(d, v.days["生成"], "报告生成日期早于所载的巡检日期。")
			check(d, v.days["评价"], "巡检评价日期早于本次服务日期。")
			if arrival := v.days["到场"]; !arrival.at.IsZero() && arrival.date() != d.date() {
				e.dateConflict(v, nil, "同次巡检的执行日期与到场日期不一致。", append(d.refs, arrival.refs...))
			}
			if p := v.observation; p.ref != nil {
				if p.to.Before(p.from) {
					e.dateConflict(v, nil, "报告所列统计周期的起始日晚于截止日。", []M{p.ref})
				}
				check(inspectionDay{at: p.to, refs: []M{p.ref}}, v.days["生成"], "报告生成日期早于已统计数据的截止日期。")
			}
			if r := e.visitReport(v, reports); r != nil && !v.unmatched && !r.ambiguous && !fileNeedsManualReview(r.file) && v.distinctFrom(r) {
				pairs := [][2]string{{"巡检", "执行日期"}, {"到场", "到场时间"}, {"离场", "离场时间"}, {"生成", "报告生成日期"}, {"评价", "评价日期"}}
				for _, pair := range pairs {
					a, b := v.days[pair[0]], r.days[pair[0]]
					if pair[0] == "巡检" {
						a, b = d, r.execution()
					}
					if a.at.IsZero() || b.at.IsZero() {
						continue
					}
					if a.date() != b.date() || pair[0] != "巡检" && a.clock && b.clock && a.at != b.at {
						e.dateConflict(v, r, "同一巡检报告在原件与关联材料中的"+pair[1]+"不一致。", append(a.refs, b.refs...))
					}
				}
			}
		}
		if signed, applied := v.days["验收签署"], v.days["验收申请"]; !signed.at.IsZero() && !applied.at.IsZero() && signed.before(applied) && v.kind == "application" {
			reason := "验收签署时间早于本次验收申请时间。"
			e.results["timeline"] = append(e.results["timeline"], inspectionResult{"fail", "acceptance_order", reason, "请对照申请和签署记录核实实际先后顺序。", append(applied.refs, signed.refs...)})
			e.check("timeline", v, "fail", reason)
		}
		activity := "巡检"
		switch v.kind {
		case "training":
			activity, d = "培训", v.days["培训"]
		case "meeting":
			activity, d = "会议", v.days["会议"]
		case "form", "report":
		default:
			if v.onsite && len(v.days) > 0 {
				e.calendarUnknown[str(v.file, "id")] = true
			}
			continue
		}
		if d.at.IsZero() {
			e.calendarUnknown[str(v.file, "id")] = true
			continue
		}
		if within && (d.date().Before(window.from) || d.date().After(window.to)) {
			reason := activity + "发生日" + d.at.Format("2006-01-02") + "不在本次申请的验收期内。"
			e.results["R-C01"] = append(e.results["R-C01"], inspectionResult{"fail", "inspection_outside", reason, "请核实该次活动的归属期间或补充变更依据。", append([]M{term.ref, window.ref}, d.refs...)})
			e.check("R-C01", v, "fail", reason)
		}
		e.calendar(v, d, activity)
	}
	if accepted || len(e.application) == 0 && stated {
		if !accepted {
			window = summary
		}
		if e.ledger != nil {
			e.visitFrequency(window)
		} else {
			e.frequency(window)
		}
		if within && e.cadence != nil && len(e.results["R-C01"]) == 0 && len(e.results["R-A02"]) > 0 && e.results["R-A02"][0].verdict == "missing" {
			for _, issue := range e.results["R-A02"] {
				issue.refs = append([]M{term.ref, e.cadence}, issue.refs...)
				e.results["R-C01"] = append(e.results["R-C01"], issue)
			}
		}
	}
	e.compareMetrics(reports)
	if !e.incomplete && len(e.calendarUnknown) == 0 && len(e.workdays) > 0 && len(e.results["R-C03"]) == 0 {
		e.results["R-C03"] = []inspectionResult{{"pass", "inspection_calendar", "现场活动日期按放假调休安排核对，均为工作日。", "", e.workdays}}
	}
}

// Only compare adjacent ordinal numbers within an unambiguous report series.
// Rolling statistics need not tile a calendar. The caller opts into a reminder
// only when the selected rule actually asks to check continuity.
func (e *serviceEvents) compareAdjacentPeriods() {
	type member struct {
		family string
		n      int
	}
	series := map[member]*inspectionEvent{}
	var order []member
	for _, v := range e.events {
		if v.kind != "report" {
			continue
		}
		name := inspectionTitle(str(v.file, "name"))
		m := inspectionOrdinal.FindStringSubmatch(name)
		if m == nil {
			continue
		}
		n, _ := strconv.Atoi(m[2])
		k := member{filepath.Dir(str(v.file, "archive_path")) + "/" + m[1] + m[3], n}
		if _, duplicate := series[k]; duplicate || v.ambiguous || fileNeedsManualReview(v.file) || v.observation.ref == nil || v.execution().at.IsZero() {
			series[k] = nil
			continue
		}
		series[k] = v
		order = append(order, k)
	}
	for _, k := range order {
		a, b := series[member{k.family, k.n - 1}], series[k]
		if a == nil || b == nil || !a.execution().before(b.execution()) || evidenceIdentity(a.file) == evidenceIdentity(b.file) {
			continue
		}
		p, q := a.observation, b.observation
		if q.from == p.to || q.from == p.to.AddDate(0, 0, 1) {
			continue
		}
		problem := "存在空档"
		if q.from.Before(p.to) {
			problem = "存在重叠"
		}
		reason := fmt.Sprintf("第%d、%d份巡检报告的统计周期%s，需核实取数口径。", k.n-1, k.n, problem)
		e.results["adjacent"] = append(e.results["adjacent"], inspectionResult{"doubt", "inspection_intervals", reason, "请核实相邻两期是否采用连续统计或滚动窗口。", []M{p.ref, q.ref}})
	}
}

func (e *serviceEvents) frequency(period inspectionSpan) {
	if e.incomplete {
		return
	}
	byKind := map[string]map[time.Time]*inspectionEvent{"report": {}, "form": {}}
	var refs = []M{period.ref}
	positive := true
	seen := map[string]time.Time{}
	for _, v := range e.events {
		group := byKind[v.kind]
		if group == nil {
			continue
		}
		d := v.execution()
		if v.ambiguous || d.at.IsZero() {
			return
		}
		day := d.date()
		if day.Before(period.from) || day.After(period.to) {
			positive = false
			continue
		}
		if v.kind == "report" {
			title := inspectionTitle(str(v.file, "name"))
			for _, key := range []string{"sha:" + evidenceIdentity(v.file), "title:" + inspectionVersion.ReplaceAllString(title, "")} {
				if old, ok := seen[key]; ok && old != day {
					return
				}
				seen[key] = day
			}
		}
		if old := group[day]; old != nil {
			if old.slot != v.slot {
				return
			}
			positive = false
		}
		group[day] = v
		refs = append(refs, v.context...)
		refs = append(refs, d.refs...)
	}
	if len(byKind["report"])+len(byKind["form"]) == 0 {
		return
	}
	first := period.from
	if first.Day() != 1 {
		first = time.Date(first.Year(), first.Month()+1, 1, 0, 0, 0, 0, time.UTC)
		positive = false
	}
	var gaps []string
	months := 0
	for month := first; !month.AddDate(0, 1, -1).After(period.to); month = month.AddDate(0, 1, 0) {
		months++
		for _, key := range []string{"report", "form"} {
			label := "巡检报告"
			if key == "form" {
				label = "巡检评价表"
			}
			var days []time.Time
			slots := map[string]bool{}
			for d, v := range byKind[key] {
				if d.Year() != month.Year() || d.Month() != month.Month() {
					continue
				}
				days = append(days, d)
				slots[v.slot] = true
			}
			switch {
			case len(days) < 2:
				gaps = append(gaps, fmt.Sprintf("%s的%s仅能确认%d次", month.Format("2006年01月"), label, len(days)))
			case !slots[""] && (!slots["月中"] || !slots["月末"]):
				slot := "月中"
				if !slots["月末"] {
					slot = "月末"
				}
				gaps = append(gaps, month.Format("2006年01月")+slot+"未见"+label)
			case len(days) != 2 || slots[""]:
				positive = false
			default:
				sort.Slice(days, func(i, j int) bool { return days[i].Before(days[j]) })
				if byKind[key][days[0]].slot != "月中" {
					positive = false
				}
			}
		}
	}
	for _, report := range e.events {
		if report.kind != "report" {
			continue
		}
		day := report.execution().date()
		if byKind["report"][day] != report {
			continue
		}
		form := byKind["form"][day]
		if form == nil || form.unmatched || form.slot != report.slot || form.report != "" && form.report != str(report.file, "id") || !form.distinctFrom(report) {
			positive = false
			continue
		}
		e.check("R-A02", report, "pass", day.Format("2006-01-02")+"的巡检报告有对应日期的评价表。")
	}
	if len(gaps) > 0 {
		e.results["R-A02"] = append(e.results["R-A02"], inspectionResult{"missing", "inspection_frequency", "本批材料中" + gaps[0] + "。", "请核实并补充对应场次的报告或评价表，重复版本按同一次计。", refs})
		for _, gap := range gaps[1:] {
			e.results["R-A02"] = append(e.results["R-A02"], inspectionResult{"missing", "inspection_frequency", gap + "。", "", nil})
		}
	} else if positive && months > 0 && first.AddDate(0, months, -1) == period.to {
		reason := fmt.Sprintf("本期%d个月均有月中、月末各一次巡检报告及同日评价表。", months)
		e.results["R-A02"] = append(e.results["R-A02"], inspectionResult{"pass", "inspection_frequency", reason, "", refs})
	}
}

func (e *serviceEvents) fileChecks(code string) []M {
	if e == nil {
		return nil
	}
	best := map[string]int{}
	var out []M
	for _, check := range e.checks[code] {
		id := str(check, "file_id")
		if id == "" || code == "R-C03" && str(check, "verdict") == "pass" && e.calendarUnknown[id] {
			continue
		}
		if n, ok := best[id]; ok {
			if str(out[n], "verdict") == "pass" || str(check, "verdict") == "fail" {
				out[n] = merge(M{}, check)
			}
		} else {
			best[id] = len(out)
			out = append(out, merge(M{}, check))
		}
	}
	return out
}

func (e *serviceEvents) finding(code string, point M) M {
	if e == nil || code == "adjacent" || flag(point, "requires_contract_basis") && code != "R-C01" && code != "R-C04" {
		return nil
	}
	list := e.results[code]
	if code == "R-C02" && containsAny(str(point, "standard")+str(point, "evidence_guidance"), "衔接", "连续", "缺口", "重叠") {
		list = append(append([]inspectionResult{}, list...), e.results["adjacent"]...)
	}
	if len(list) == 0 {
		return nil
	}
	main := list[0]
	var rawRefs []M
	var detail []string
	for _, issue := range list {
		if issue.reason != main.reason {
			detail = append(detail, issue.reason)
		}
		rawRefs = append(rawRefs, issue.refs...)
	}
	deduped, _ := indexCitations(nil, rawRefs)
	if len(deduped) == 0 {
		return nil
	}
	refs := make([]M, len(deduped))
	for i, ref := range deduped {
		refs[i] = merge(M{}, ref)
	}
	out := finding(point, main.verdict, "rule", main.code, main.reason, main.suggestion, refs)
	if len(detail) > 0 {
		out["reason_detail"] = strings.Join(unique(detail), "\n")
	}
	if code == "R-C03" || code == "R-C04" && e.submissions.usedCalendar {
		out["reason_detail"] = strings.TrimSpace(str(out, "reason_detail") + "\n日期依据为《国务院办公厅关于2026年部分节假日安排的通知》（国办发明电〔2025〕7号）。")
	}
	if checks := e.fileChecks(code); len(checks) > 0 {
		out["file_checks"] = checks
	}
	return out
}
