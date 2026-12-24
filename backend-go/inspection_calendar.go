package main

import (
	"strings"
	"time"
)

// National schedule, 国办发明电〔2025〕7号 (2025-11-04).
// https://www.beijing.gov.cn/zhengce/zhengcefagui/202511/t20251104_4258873.html
// The weekends that became working days take precedence. An unverified year
// is never treated as an ordinary workweek, including Saturdays and Sundays.
func inspectionCalendar(day time.Time) (string, bool) {
	if day.Year() != 2026 {
		return "", false
	}
	n := int(day.Month())*100 + day.Day()
	switch n {
	case 104, 214, 228, 509, 920, 1010:
		return "调休工作日", true
	}
	for _, r := range [][2]int{{101, 103}, {215, 223}, {404, 406}, {501, 505}, {619, 621}, {925, 927}, {1001, 1007}} {
		if n >= r[0] && n <= r[1] {
			return "节假日", true
		}
	}
	if day.Weekday() == time.Saturday || day.Weekday() == time.Sunday {
		return "周末", true
	}
	return "工作日", true
}

// A statement about training cannot explain a weekend inspection in the
// same file. Different documents and different forms have separate events.
func (v *inspectionEvent) explainedBy(text string) bool {
	if !inspectionException.MatchString(text) {
		return false
	}
	for _, clause := range strings.FieldsFunc(text, func(r rune) bool { return strings.ContainsRune("，,。；;|", r) }) {
		if !inspectionException.MatchString(clause) || containsAny(clause, "未确认", "待确认", "尚未", "未批准", "未同意", "未审批", "待审批", "未说明", "无说明") {
			continue
		}
		if !containsAny(clause, "培训", "会议", "开会", "巡检") {
			return true
		}
		switch v.kind {
		case "training":
			return strings.Contains(clause, "培训")
		case "meeting":
			return containsAny(clause, "会议", "开会")
		case "form", "report", "summary":
			return strings.Contains(clause, "巡检")
		}
	}
	return false
}

// Share an explanation only across exactly linked, same-day accounts of
// the same visit. Resolve links before issuing reminders, in either order.
func (e *serviceEvents) linkApprovals(reports map[string]*inspectionEvent) {
	var linked []*inspectionEvent
	for _, v := range e.events {
		r := e.visitReport(v, reports)
		if r == nil || v.kind != "form" && v.kind != "summary" || v.ambiguous || v.unmatched || r.ambiguous ||
			!v.distinctFrom(r) || v.execution().at.IsZero() || v.execution().date() != r.execution().date() ||
			e.ledger != nil && !e.ledger.confirmed[v] {
			continue
		}
		r.explanation = r.explanation || v.explanation
		linked = append(linked, v)
	}
	for _, v := range linked {
		v.explanation = e.visitReport(v, reports).explanation
	}
}

func (e *serviceEvents) calendar(v *inspectionEvent, d inspectionDay, activity string) {
	kind, known := inspectionCalendar(d.at)
	if !known || v.remote || !v.onsite && v.days["到场"].at.IsZero() {
		e.calendarUnknown[str(v.file, "id")] = true
		return
	}
	when := d.at.Format("2006-01-02")
	if kind == "周末" || kind == "节假日" {
		if v.explanation {
			e.calendarUnknown[str(v.file, "id")] = true
			return
		}
		reason := "现场" + activity + "日期" + when + "为" + kind + "，请核实安排。"
		e.results["R-C03"] = append(e.results["R-C03"], inspectionResult{"doubt", "inspection_rest_day", reason, "请核实当次现场安排说明或甲方确认记录。", append(d.refs, v.context...)})
		e.check("R-C03", v, "doubt", reason)
		return
	}
	e.check("R-C03", v, "pass", when+"为"+kind+"（国办发明电〔2025〕7号）。")
	e.workdays = append(append(e.workdays, d.refs...), v.context...)
}
