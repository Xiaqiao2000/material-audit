package main

import (
	"regexp"
	"strings"
)

// A report number is a document key, never proof of a service. Record and
// order numbers retain their own namespaces even when the strings coincide.
type visitIdentity struct {
	record, work, subject, slot          string
	uncertain, other, routine, exception bool
	mentioned                            bool
	refs                                 []M
}

func (id visitIdentity) numbered() bool { return id.record != "" || id.work != "" }

func (current *inspectionEvent) newVisit(next visitIdentity, fields []inspectionReading) bool {
	id := current.identity
	if !id.numbered() || !next.numbered() || current.execution().at.IsZero() ||
		!has([]string{"report", "form", "summary"}, current.kind) {
		return false
	}
	for _, f := range fields {
		if f.field == "巡检" || f.field == "到场" && next.subject != "" {
			// The next self-contained execution may use a different kind
			// of identifier. Never turn two rows into a new alias.
			return true
		}
	}
	// A second label on the same visit (a record plus a work order) is
	// not a second execution. Repeated, complete rows remain separate
	// evidence until the batch-level identity check.
	return id.record != "" && next.record != "" && (id.record != next.record || len(fields) > 0) ||
		id.record == "" && next.record == "" && id.work != "" && next.work != "" && (id.work != next.work || len(fields) > 0)
}

var visitField = regexp.MustCompile(`^(?:本次|实际)?((?:巡检)?(?:执行记录|执行单|巡检记录|服务记录)(?:编号|号|ID)|(?:巡检|服务)?工单(?:编号|号|ID)|巡检对象(?:编号|ID)?|巡检集群编号|设备(?:编号|ID)|服务对象(?:编号|ID)?|服务类型|活动类型|作业类型|巡检类型|服务项目|场次)\s*(?:[：:]\s*(.*))?$`)
var visitCountClaim = regexp.MustCompile(`[0-9０-９〇零一二三四五六七八九十百千两]+[\s　]*次|巡检次数`)

func visitValue(value string) bool {
	return serviceSubject.MatchString(value) && !has([]string{"无", "无记录", "不详", "未填", "未知", "待定", "同上", "不适用", "未提供", "无数据", "N.A", "NA", "全部", "其他"}, value) &&
		!containsAny(value, "模板", "示例", "样例", "待补", "未确认", "作废", "取消", "延期")
}

func (id *visitIdentity) put(label, value string, refs ...M) {
	id.refs = append(id.refs, refs...)
	if !visitValue(value) {
		id.uncertain = true
		return
	}
	switch {
	case strings.Contains(label, "工单"):
		id.set(&id.work, value)
	case containsAny(label, "执行", "记录"):
		id.set(&id.record, value)
	case containsAny(label, "对象", "设备", "集群"):
		// A display name and an equipment identifier are not comparable
		// just because their values look alike.
		id.set(&id.subject, strings.ReplaceAll(label, "ID", "编号")+"："+value)
	case label == "场次":
		switch value {
		case "月中", "月中巡检":
			id.set(&id.slot, "月中")
		case "月末", "月末巡检", "月底", "月底巡检":
			id.set(&id.slot, "月末")
		default:
			id.uncertain = true
		}
	case has([]string{"巡检", "例行巡检", "月中巡检", "月末巡检", "现场巡检", "定期巡检", "常规巡检"}, value):
		id.routine = true
	case has([]string{"故障复查", "故障处理", "整改复查", "应急响应", "故障复测", "培训", "应急演练"}, value):
		id.other = true
	default:
		id.uncertain = true
	}
}

func (id *visitIdentity) set(dst *string, value string) {
	if value == "" {
		return
	}
	if *dst != "" && *dst != value {
		id.uncertain = true
		return
	}
	*dst = value
}

// The physical column wins. Never slide a numbered field across a blank,
// a merged cell, a formula, an unknown selection or a new table boundary.
func readVisitIdentity(text string, quote M, row *gridRow, physical bool, header map[int]inspectionColumn) (visitIdentity, map[int]inspectionColumn) {
	var id visitIdentity
	if !physical {
		for _, part := range strings.FieldsFunc(text, func(r rune) bool { return strings.ContainsRune("|，,；;。\t", r) }) {
			part = strings.TrimSpace(part)
			if m := visitField.FindStringSubmatch(part); m != nil && m[2] != "" {
				id.put(m[1], strings.TrimSpace(m[2]), quote)
			} else if has([]string{"月中", "月末", "月底", "月中巡检", "月末巡检", "月底巡检"}, part) {
				id.put("场次", part, quote)
			}
		}
		return id, nil
	}
	if row == nil {
		return id, nil
	}
	valid := func(c *gridCell) bool {
		return c != nil && c.row == row.n && c.row == c.lastRow && c.col == c.lastCol && len(c.sums) == 0 && !c.pending
	}
	var labels map[int]inspectionColumn
	for _, c := range row.cells {
		if m := visitField.FindStringSubmatch(strings.TrimSpace(c.text)); m != nil {
			if !valid(c) {
				id.uncertain = true
				continue
			}
			if m[2] != "" {
				id.put(m[1], strings.TrimSpace(m[2]), quote)
				continue
			}
			if len(row.cells) == 2 && c == row.cells[0] {
				other := row.at(c.col + 1)
				if valid(other) && visitField.FindString(other.text) == "" && !inspectionField.MatchString(other.text) && !flag(row.src.seg, "_table_header") {
					id.put(m[1], strings.TrimSpace(other.text), quote)
					continue
				}
			}
			if labels == nil {
				labels = map[int]inspectionColumn{}
			}
			labels[c.col] = inspectionColumn{m[1], quote}
		} else if col, ok := header[c.col]; ok {
			if !valid(c) {
				id.uncertain = true
				continue
			}
			id.put(col.field, strings.TrimSpace(c.text), col.ref, quote)
		}
	}
	if labels != nil {
		return visitIdentity{}, labels
	}
	if len(row.inherited) > 0 {
		id.uncertain = true
	}
	return id, header
}

func (v *inspectionEvent) observeVisit(next visitIdentity, text string, quote M) {
	id := &v.identity
	id.set(&id.record, next.record)
	id.set(&id.work, next.work)
	id.set(&id.subject, next.subject)
	id.uncertain = id.uncertain || next.uncertain
	id.other = id.other || next.other
	id.routine = id.routine || next.routine
	id.mentioned = id.mentioned || containsAny(text, "巡检日期", "巡检时间", "巡检执行", "巡检工单", "巡检记录", "巡检次数", "巡检结果", "巡检对象")
	if len(next.refs) > 0 {
		v.context = append(v.context, next.refs...)
		v.setSlot(next.slot)
	}
	if v.kind == "summary" && strings.Contains(text, "巡检") && strings.Contains(text, "次") && (!next.numbered() || visitCountClaim.MatchString(text)) {
		// An aggregate claim is not an execution. Leave its scope and
		// relationship to individual rows for full semantic comparison.
		id.uncertain = true
		v.context = append(v.context, quote)
	}
	if containsAny(text, "故障复查", "故障复测", "延期", "补做", "补检", "补巡", "改期", "更正", "撤销", "作废", "待审批", "未批准", "未执行", "未开展", "未到场", "计划巡检", "拟巡检", "未实施", "样例", "示例") ||
		containsAny(str(v.file, "name"), "作废", "延期", "样例", "示例", "模板", "计划", "草稿", "故障复查") {
		id.uncertain = true
		if containsAny(text, "巡检", "补检", "改期", "延期") {
			id.exception = true
		}
		v.context = append(v.context, quote)
	}
}
