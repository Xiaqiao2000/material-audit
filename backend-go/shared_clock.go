package main

import (
	"fmt"
	"strings"
	"time"
)

// The earlier shared reports did not compare within-day start and
// arrival times. Keep their original interpretation on retry.
func inspectionClockReview(b M) bool {
	return sharedEvidenceReview(b) && flag(b, "inspection_clock_check")
}

func unclearClockContext(text string) bool {
	return containsAny(text, "自动采集", "自动巡检", "定时任务", "定时采集", "仅供演示", "填写示例",
		"巡检示范", "模拟巡检", "时区", "估计值", "估算时间", "预计时间") ||
		strings.Contains(text, "巡检") && containsAny(text, "自动执行", "自动进行", "自动完成")
}

// A single paragraph (or a multi-line cell) can hold several records.
// Require one adjacent pair of literal fields. The existing date parser
// intentionally accepts trailing prose, so check the delimiters as well:
// "09:08 PM", "09:08Z", or "09:08 以后" are not absolute local times.
func plainVisitClocks(text string, start, arrival inspectionDay) bool {
	if containsAny(text, "自动", "定时任务", "示例", "例如", "填写说明", "样例", "时区", "演示", "模拟", "作废", "撤销", "取消", "预约", "计划", "预计", "预定", "上午", "下午", "凌晨", "晚上") || visitCountClaim.MatchString(text) {
		return false
	}
	const separators = " \t\r\n　|，,；;。"
	last, seen := -1, 0
	for _, m := range inspectionField.FindAllStringSubmatchIndex(text, -1) {
		name := text[m[2]:m[3]]
		var want inspectionDay
		var bit int
		switch {
		case name == "巡检" || name == "巡检执行":
			want, bit = start, 1
		case containsAny(name, "到场", "到达现场", "抵达现场"):
			want, bit = arrival, 2
		default:
			continue
		}
		if seen&bit != 0 || last > m[0] || last >= 0 && strings.Trim(text[last:m[0]], separators) != "" {
			return false
		}
		value, tail := inspectionDateAt(text[m[1]:], nil)
		if !value.clock || !value.at.Equal(want.at) {
			return false
		}
		last = len(text) - len(tail)
		rest := strings.TrimLeft(tail, " 　")
		// Between the fields, even a single space can be the entire
		// delimiter. It is checked above when we reach the second label.
		if seen != 0 && rest != "" && strings.TrimLeft(rest, separators) == rest {
			return false
		}
		seen |= bit
	}
	return seen == 3
}

// An automatic check may precede an engineer's arrival. Flag the stated
// times for a human to verify, never infer a breach or a service count.
// The two literal labels must be part of the very same visit AND segment.
func (e *serviceEvents) clockOrder(p M, sources []passage) M {
	if e == nil {
		return nil
	}
	originals := map[[3]string]string{}
	for _, s := range sources {
		if !s.contract {
			originals[[3]string{str(s.file, "id"), str(s.file, "parse_version_id"), str(s.seg, "id")}] = s.text
		}
	}
	var shortest, longest time.Duration
	seen := map[string]bool{}
	var refs []M
	for _, v := range e.events {
		if (v.kind != "form" && v.kind != "report") || v.ambiguous || v.remote || v.clockContextUnclear || v.identity.uncertain || v.identity.other || fileNeedsManualReview(v.file) {
			continue
		}
		start, arrival := v.days["巡检"], v.days["到场"]
		if !start.clock || !arrival.clock || start.date() != arrival.date() || !start.at.Before(arrival.at) || len(start.refs) != 1 || len(arrival.refs) != 1 {
			continue
		}
		a, b := start.refs[0], arrival.refs[0]
		id, parse, seg := str(a, "snapshot_file_id"), str(a, "parse_version_id"), str(a, "segment_id")
		if id == "" || parse == "" || seg == "" || id != str(v.file, "id") || parse != str(v.file, "parse_version_id") || id != str(b, "snapshot_file_id") || parse != str(b, "parse_version_id") || seg != str(b, "segment_id") {
			continue
		}
		if !plainVisitClocks(originals[[3]string{id, parse, seg}], start, arrival) {
			continue
		}
		key := pack([]any{id, parse, seg, a["start"], b["start"]})
		if seen[key] {
			continue
		}
		seen[key] = true
		gap := arrival.at.Sub(start.at)
		if shortest == 0 || gap < shortest {
			shortest = gap
		}
		longest = max(longest, gap)
		refs = append(refs, a)
		if a["start"] != b["start"] || a["end"] != b["end"] {
			refs = append(refs, b)
		}
	}
	if len(seen) == 0 {
		return nil
	}
	unit, label := time.Minute, "分钟"
	if shortest%time.Minute != 0 || longest%time.Minute != 0 {
		unit, label = time.Second, "秒"
	}
	duration := fmt.Sprint(int(shortest / unit))
	if shortest != longest {
		duration += fmt.Sprintf("–%d", longest/unit)
	}
	reason := fmt.Sprintf("有 %d 处记录的巡检时间早于到场时间 %s %s，需核实两项时间的含义。", len(seen), duration, label)
	row := finding(p, "doubt", "rule", "inspection_clock_order", reason, "对照作业日志和到场记录，确认巡检时间指自动采集还是现场操作。时间差本身不能证明违规。", refs)
	row["synthesis_review_required"] = true
	return row
}
