package main

import (
	"strings"
	"unicode/utf8"
)

// Roles identify the form actually present in a document. They never
// establish service, delivery, timing or correctness on their own.
type documentRole uint16

const (
	reportRole documentRole = 1 << iota
	maintenanceRole
	summaryRole
	meetingRole
	trainingRole
	manualRole
	acceptanceRole
	scoreRole
	incidentRole
)

var documentLabels = []struct {
	role   documentRole
	labels []string
}{
	{reportRole, []string{"巡检报告", "巡检服务报告", "巡检检查报告", "巡检记录", "巡检评价表", "巡检服务评价表", "巡检分析报告"}},
	{maintenanceRole, []string{"维护报告", "维保报告", "维保服务报告", "维护服务报告", "运维服务报告", "服务清单", "交付物清单", "服务确认单", "服务评价表", "保障记录"}},
	{summaryRole, []string{"服务总结", "总结报告", "运行总结", "维护总结", "半年总结", "运维总结", "维保总结"}},
	{meetingRole, []string{"会议纪要", "会议记录", "参会签到", "会议签到", "例会签到", "签到表", "决策记录"}},
	{trainingRole, []string{"培训教材", "培训课件", "培训记录", "培训评价", "培训签到", "培训材料", "培训总结"}},
	{manualRole, []string{"技术手册", "维护手册", "运维手册", "安装手册", "部署手册", "操作手册", "使用手册", "排障手册", "应急手册", "应急预案", "应急文档", "安装指南", "运维指南"}},
	{acceptanceRole, []string{"验收申请", "验收报告", "验收确认", "验收单", "签收单", "交接单"}},
	{scoreRole, []string{"服务评分表", "服务考核表", "集采考核", "采购考核", "服务评价评分", "服务商评分表", "考核评分表", "考核评价表"}},
	{incidentRole, []string{"故障记录", "工单记录", "故障报告", "处置报告", "应急演练", "整改报告", "复测记录", "服务工单", "故障工单"}},
}

func documentRoles(text string) documentRole {
	var roles documentRole
	if inspectionKind(text) == "report" {
		roles |= reportRole
		// A single visit may have 总结 in the title. Keep a genuine
		// additional half-year summary in the same file as a separate role.
		text = inspectionVisitSummary.ReplaceAllString(text, "巡检报告")
	}
	for _, spec := range documentLabels {
		if containsAny(text, spec.labels...) {
			roles |= spec.role
		}
	}
	return roles
}

// Consider every embedded subject, even when it only appears in the last
// cell of an otherwise unrelated form. Unnamed and mixed documents remain
// candidates. No top-k, first-page filter or similarity threshold is used.
func referencedRoles(text string, v documentRole) documentRole {
	if containsAny(text, "巡检", "健康检查", "例行检查", "检查维度") {
		v |= reportRole
	}
	if containsAny(text, "附件", "明细", "清单", "交付", "确认单", "现场保障", "现场支持", "交接", "维护报告") {
		v |= maintenanceRole
	}
	if containsAny(text, "半年总结", "半年服务", "半年工作", "半年度", "季度总结", "年度总结", "汇总", "统计", "可用率", "可用性", "停机", "停运", "中断率", "故障数") {
		v |= summaryRole
	}
	if containsAny(text, "会议", "纪要", "决议", "参会", "签到", "签名", "签字", "签章", "盖章", "签署") {
		v |= meetingRole
	}
	if containsAny(text, "培训", "教材", "授课", "课件", "学员", "讲师", "保障", "驻场") {
		v |= trainingRole
	}
	if containsAny(text, "手册", "应急", "说明书", "指南", "技术资料", "操作步骤", "部署说明", "安装步骤", "排障", "配置参数") {
		v |= manualRole
	}
	if containsAny(text, "验收", "申请", "签收", "满意度", "评价", "甲方意见") {
		v |= acceptanceRole
	}
	if containsAny(text, "评分", "考核", "得分", "扣分", "给分", "档位", "评级", "分值", "满分", "实得", "打分", "计分", "加分", "分档", "总分") {
		v |= scoreRole
	}
	if containsAny(text, "故障", "工单", "异常", "问题", "复测", "隐患", "整治", "报警", "告警", "风险", "整改", "未解决", "失效", "不一致", "缺陷", "失败", "缺失", "不符", "漏检", "未完成", "逾期", "超时", "延误", "违规", "中断", "修复", "处置") {
		v |= incidentRole
	}
	return v
}

// Open-ended rules (including the four global ones) never exclude a
// document by role. More specific rules also retain ancillary evidence,
// e.g. an incident or the confirmation attached to a maintenance report.
func reviewRoles(code string) documentRole {
	switch code {
	case "R-A01":
		return maintenanceRole | summaryRole | meetingRole | acceptanceRole | scoreRole
	case "R-A02", "R-C02":
		return reportRole | maintenanceRole | summaryRole | acceptanceRole | meetingRole | trainingRole
	case "R-A03", "R-B09":
		return trainingRole | maintenanceRole | summaryRole | meetingRole | acceptanceRole
	case "R-A04", "R-B10":
		return manualRole | maintenanceRole | summaryRole
	case "R-B01", "R-B02", "R-B03", "R-B04", "R-B05":
		return reportRole | incidentRole | maintenanceRole | summaryRole
	case "R-B06":
		return summaryRole
	case "R-B07":
		return reportRole | summaryRole | maintenanceRole | incidentRole
	case "R-B11":
		return meetingRole | maintenanceRole | acceptanceRole
	case "R-E01", "R-E02":
		return scoreRole
	}
	return 0
}

type documentScope struct {
	original, embedded                      documentRole
	known, contract, manual                 bool
	singleVisit, indexVisit, inspectionData bool
	otherForms                              documentRole
}

type scopeIndex struct {
	files   map[string]*documentScope
	cost    []int
	missing []bool
}

// Classify the entire original segment once. A keyword split by the
// reading budget still belongs to this file. Count and validate each piece
// separately, including any missing receipts after the first piece.
func (d *documentScope) inspectSegment(p passage, text string) {
	// OCR and merged headings often put spaces inside a label.
	text = strings.Join(strings.Fields(text), "")
	forms := documentRoles(text)
	roles := referencedRoles(text, forms)
	d.embedded |= roles
	d.known = d.known || d.original&forms != 0
	d.indexVisit = d.indexVisit || inspectionReport.MatchString(text)
	d.inspectionData = d.inspectionData || containsAny(text, "巡检时间", "巡检日期", "巡检对象", "巡检内容", "检查项", "报告生成日期", "巡检结果", "集群状态", "索引状态")
	d.otherForms |= roles & (trainingRole | manualRole | scoreRole)
	d.otherForms |= forms & (meetingRole | summaryRole | acceptanceRole | maintenanceRole)
	if containsAny(text, "会议", "例会", "参会", "纪要", "决议", "确认单", "议程", "签到人") {
		d.otherForms |= meetingRole
	}
	if containsAny(text, "汇总", "季度总结", "季度统计", "年度统计", "半年度", "半年", "年度总结", "总结报告目录", "运行总结", "维护总结", "运维总结", "维保总结", "服务总结明细", "服务总结汇总") {
		d.otherForms |= summaryRole
	}
	if containsAny(text, "验收申请", "验收报告", "申请验收", "审批表", "验收单") {
		d.otherForms |= acceptanceRole
	}
	if containsAny(text, "交付", "回执", "附件", "签收", "清单", "承诺", "保障", "收件") {
		d.otherForms |= maintenanceRole
	}
	if h := tableContext(p)["headers"]; h != nil {
		header := pack(h)
		labels := referencedRoles(header, documentRoles(header))
		d.embedded |= labels
		d.otherForms |= labels & (summaryRole | maintenanceRole | trainingRole | manualRole | scoreRole | meetingRole | acceptanceRole)
	}
}

// Snapshots normally supply seg.text. For a piece-only source reconstruct
// consecutive offsets, or keep the whole document in scope on any gap.
func scopeSegment(facts []reviewFact) (text string, count int, complete bool) {
	p := facts[0].original
	raw := str(p.seg, "text")
	for count = 1; count < len(facts); count++ {
		q := facts[count].original
		if q.start == 0 || str(q.file, "id") != str(p.file, "id") || str(q.seg, "id") != str(p.seg, "id") {
			break
		}
	}
	if count == 1 && (raw == "" || raw == p.text) {
		return p.text, count, p.start == 0
	}
	// The reading plan only omits pieces that are entirely whitespace.
	// A complete copy in seg.text must not conceal a missing receipt.
	var pieces strings.Builder
	original := []rune(raw)
	end := 0
	for _, f := range facts[:count] {
		q := f.original
		next := q.start + utf8.RuneCountInString(q.text)
		if q.start < end || next < q.start {
			return raw, count, false
		}
		if raw == "" {
			if q.start != end {
				return "", count, false
			}
			pieces.WriteString(q.text)
		} else if next > len(original) || strings.TrimSpace(string(original[end:q.start])) != "" || string(original[q.start:next]) != q.text {
			return raw, count, false
		}
		end = next
	}
	if raw == "" {
		return pieces.String(), count, true
	}
	return raw, count, strings.TrimSpace(string(original[end:])) == ""
}

// Build once for the whole frozen selection. Keep the index partitioned by
// file ID even for byte-identical forms with different service dates.
func indexScope(set evidenceSet) scopeIndex {
	r := scopeIndex{files: map[string]*documentScope{}, cost: make([]int, len(set.reviewFacts)), missing: make([]bool, len(set.reviewFacts))}
	next := 0
	var complete bool
	for i, f := range set.reviewFacts {
		p := f.original
		id := str(p.file, "id")
		d := r.files[id]
		if d == nil {
			d = &documentScope{original: documentRoles(str(p.file, "name")), contract: p.contract, manual: fileNeedsManualReview(p.file)}
			r.files[id] = d
		}
		if i == next {
			var text string
			var n int
			text, n, complete = scopeSegment(set.reviewFacts[i:])
			next += n
			d.manual = d.manual || !complete
			d.inspectSegment(p, text)
		}
		// A physical score table overrides weak filename and prose cues.
		// Check both the row context and the table report on every piece.
		_, pending := readingSelections(p)
		d.manual = d.manual || pending
		score := str(tableContext(p), "kind") == "score"
		if set.index != nil && !score {
			_, score = set.index.scoreKeys[tableAddress{id, str(p.file, "parse_version_id"), readingTableID(p)}]
		}
		if score {
			d.embedded |= scoreRole
			d.otherForms |= scoreRole
		}
		r.missing[i] = !complete || f.summary == "" || f.offset != i || str(p.seg, "id") == "" || strings.TrimSpace(p.text) == ""
		if set.index != nil && i < len(set.index.units) {
			u := set.index.units[i]
			d.manual = d.manual || u.pending
			r.cost[i] = utf8.RuneCountInString(pack(u.payload)) + 80
		}
	}
	for _, d := range r.files {
		d.singleVisit = d.known && d.original == reportRole && d.indexVisit && d.inspectionData
	}
	return r
}

func (d *documentScope) includes(code string) bool {
	if d == nil || d.manual {
		return true
	}
	if d.contract {
		// These checks are confined to the delivered files themselves.
		// No contract-required, timing or scope decision uses this shortcut.
		switch code {
		case "R-A06", "R-D04", "R-E02":
			return false
		default:
			return true
		}
	}
	if d.singleVisit {
		// Signatures or a word like “summary” on an individual report
		// do not turn it into a meeting record or a half-year summary.
		switch code {
		case "R-A01":
			return d.otherForms&(summaryRole|meetingRole|acceptanceRole|scoreRole|maintenanceRole) != 0
		case "R-A03", "R-B09":
			return d.otherForms&(trainingRole|maintenanceRole|acceptanceRole|summaryRole|meetingRole) != 0
		case "R-A04", "R-B10":
			return d.otherForms&(manualRole|maintenanceRole|summaryRole) != 0
		case "R-B06":
			return d.otherForms&summaryRole != 0
		case "R-B11":
			return d.otherForms&meetingRole != 0
		}
	}
	target := reviewRoles(code)
	if target == 0 || !d.known {
		return true
	}
	return (d.original|d.embedded)&target != 0
}
