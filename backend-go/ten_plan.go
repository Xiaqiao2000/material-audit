package main

import (
	"strconv"
	"strings"
)

// Version 5 shares document facts across rules. A retry keeps the exact
// protocol and point set of the report it resumes.
const (
	sharedReviewVersion  = 5
	compactReviewVersion = 6
)

func sharedVersion(version int) bool {
	return version == sharedReviewVersion || version == compactReviewVersion
}
func compactReview(b M) bool { return num(b, "review_version", 0) == compactReviewVersion }
func tenReview(b M) bool     { return sharedVersion(num(b, "review_version", 0)) }

type reviewDomain struct {
	group, titleKey, guidance, revision string
}

// Codes are scoped to the selected version. Never use the code alone to
// override an unrelated imported rule or a manager's confirmed clause.
var reviewDomains = map[string]reviewDomain{
	"completeness":  {"材料与引用", "材料齐备", "按清单和内嵌章节找交付物，列出未提供、空白和未能识读的范围。", "9e83e2fac2f8e766bfa7fc304a733f2e"},
	"timeline":      {"日期与频次", "时间链", "同对象同场次核对年月日，执行、出具、提交、签署分别核对；月中月末边界以明确约定为准。", "8173b0e5cef7841c8b546d1c4829a915"},
	"contradiction": {"服务事实", "跨材料矛盾", "仅比同一期间、对象、事件、单位和状态的事实。区分计划、未记载和未发生。", "7f221337e0d430609caab151b45b4950"},
	"scope":         {"合同与标识", "合同范围", "按约定的对象、服务和验收期核对，区分产品引用与实际服务。", "98928387193253651253bac92f2839d3"},
	"R-A01":         {"材料与引用", "核心验收文档", "文件和有效内嵌章节均可作为交付依据，引用不等于已提交。", "2f5521f2ed8829d58af058b22631a90e"},
	"R-A02":         {"日期与频次", "巡检报告与评价表", "逐期逐场配对，重复版本不重复计数。", "b6a6be4a15bddc30a69dc28a79cbc5c1"},
	"R-A03":         {"培训与保障", "培训与现场保障", "按场次配对教材、签到、评价及已发生的保障成果。", "dfe468c3a236d9bdd293c69f1dee940d"},
	"R-A04":         {"手册与应急", "技术资料与应急", "核清单、版本、更新日期和交付回执。", "646ebe332d30215267592979452fb34f"},
	"R-A05":         {"服务事实", "触发型服务", "有实际发生依据才追查相应交付物，区分未记载和未发生。", "28d0d35b444d8e69ebbc1b3f99e5ac5f"},
	"R-A06":         {"材料与引用", "引用附件", "核明确承诺的附件名、编号、版本和实物。", "a4c0cab742939e0a50935cb5cdbf2981"},
	"R-B01":         {"巡检与异常", "巡检报告检查维度", "逐份逐对象检查维度，重复行不抵缺项。", "3a7c597ce008829ae29ffc830db6ee34"},
	"R-B02":         {"巡检与异常", "巡检报告量化指标", "只按明确指标和阈值核对数值、单位、对象、时间与原始佐证。", "63b95305088bf46ba9a7628135d8760b"},
	"R-B03":         {"巡检与异常", "巡检报告真实性", "同模板、相同正常值或措辞重复本身均属正常，不作疑点。仅核错期、错对象、遗留异常或同一事实的实际冲突。", "f9e8c021183c3856f5cfc5ebf9afcd1f"},
	"R-B04":         {"巡检与异常", "巡检异常", "仅对实际异常或未结事项追查同一对象的原因、措施和复测。全正常时无需整改材料。", "4ede0329252c71b863b73698471aa545"},
	"R-B05":         {"合同与标识", "巡检对象与服务范围", "按确定的对象清单、节点规模及约定轮巡周期核覆盖。", "3e0b5d40fd2abc6b65f68efa59828198"},
	"R-B06":         {"总结与统计", "总结报告必备", "核汇总报告各板块内容及引言承诺。", "fde355e554b22ec59eb03b4022fcb738"},
	"R-B07":         {"总结与统计", "总结运行", "仅复核有口径的统计和同期间来源，区分零事件与缺少来源。", "8d648c4f1dbc6622897f4a2bb3db8626"},
	"R-B08":         {"合同与标识", "模板残留", "只报具体错名、主体、项目与未替换字段，排除引用示例和第三方产品名。", "3cdda1f46a4c2a7efa74fe2198130c35"},
	"R-B09":         {"培训与保障", "培训内容", "按同一场次比对约定主题、教材、参训、评价及实际效果。", "d519a0ad1535f23a42a11b43d4e5770d"},
	"R-B10":         {"手册与应急", "部署手册", "只按适用版本核对手册及必要上下文，未提供原文时不推断技术结论。", "062ffbbe0b423ee1059fba5b2a101149"},
	"R-B11":         {"纪要与签认", "会议纪要", "按会议核对时间、地点、形式、参与人、意见、决议和表单顺序。", "2e4ff0ae86857d9868630c65b74954b6"},
	"R-B12":         {"合同与标识", "基础标识", "核项目、编号、主体、版本和规模。仅对实际生产操作核授权、人员与时段。", "19b1f682806896e739b2192849c3ebe0"},
	"R-C01":         {"日期与频次", "服务期边界", "核期间与约定场次。月中、月末无明确日期边界时仅作提示。", "def2b1a1609942f926bd8e979c122e47"},
	"R-C02":         {"日期与频次", "日期逻辑", "按报告名、对象、同一场次逐项核年月日，区分执行与签发，查错年、倒序、缺口和重叠。", "4eb8ba5e67e7a25118cac15b8ad6b0af"},
	"R-C03":         {"日期与频次", "节假日", "仅实际作业日查节假日、周末和调休。无明确限制时只提醒，不判违规。", "730eb36ff528023e4c452302d9f1d8f1"},
	"R-C04":         {"日期与频次", "提交时效", "有明确起算日和实交凭证才算时限，区分工作日和自然日。", "93f323e051ceb411b2de02fa50b7a561"},
	"R-D01":         {"服务事实", "服务项发生", "同对象、同期、同一服务去重后对照实际发生状态与次数。", "d806d351ea3bf05adbd61ffd9ea66835"},
	"R-D02":         {"巡检与异常", "扣分项", "只核已记录的问题、明确扣分事实与处置状态的冲突，不评价打分是否合理。", "df32db7316ea9a88523523ecb33fa290"},
	"R-D03":         {"纪要与签认", "人员名单", "仅对照同一活动的实际人员、角色及有效变更，不用文档作者或元数据推断身份。", "de647996da743e750c264dbd6b32f169"},
	"R-D04":         {"材料与引用", "交付物清单", "逐条对照目录、引用、实物的名称、数量、状态和版本。", "82760830b01ad941cb3e039724cce342"},
	"R-E01":         {"评分核算", "评分表", "按合同档位复算各项、小计、总分与等级，不追问主观给分理由。", "f061ac42d25bb923186fbbb1e1408db3"},
	"R-E02":         {"评分核算", "集采考核表", "按原表逐项核分并复算公式、引用范围、小计、缓存及总分，不追问主观给分理由。", "831da53b9772ec18d010bda74c86eea0"},
	"R-E03":         {"评分核算", "评分事实", "只就对应项目追查评分事实，先统一期间、对象与指标口径，不直接对比异构总分。", "68109f523400ea744e04ca09b39e511c"},
	"R-E04":         {"纪要与签认", "签字", "按表单和验收阶段核签章、日期与勾选，图像不清需复核。", "667413f50b9f991821501d2fa3f9a6a5"},
}

func domainCode(p M) string {
	code := str(p, "builtin")
	if code == "" {
		code = str(p, "code")
		if !strings.HasPrefix(code, "R-") {
			return ""
		}
	}
	d, ok := reviewDomains[code]
	if !ok || !strings.Contains(str(p, "title"), d.titleKey) {
		return ""
	}
	return code
}

func contractOverride(p M) bool {
	return flag(p, "project_contract_point") || str(p, "basis_scope") == "project_contract" || len(maps(p["contract_rule_refs"])) > 0
}

func domainRevision(p M) string {
	spec := strings.Join([]string{str(p, "title"), str(p, "standard"), str(p, "evidence_guidance"), str(p, "contract_basis"), strconv.FormatBool(flag(p, "requires_contract_basis"))}, "\x00")
	return digest([]byte(spec))[:32]
}

// The reviewed rule text is not part of the application. Bind each fast
// path to its accepted semantics, never to database IDs or file names.
// A revised standard, guidance, or basis retains its original full review.
func reviewedDomain(p M) string {
	code := domainCode(p)
	if code == "" || contractOverride(p) {
		return ""
	}
	if domainRevision(p) != reviewDomains[code].revision {
		return ""
	}
	return code
}

// Only the newly frozen, server-verified revision has the execution note.
// It applies equally in classification, direct synthesis and section review.
const sharedReviewPrompt = " review_group 归集同一主题的核对工作，每条规则仍需独立回执。execution_guidance 是本次已确认的审核口径，与原模板冲突时按该口径，保留其他全部要求和合同约定。不得以同模板或相同正常值推断异常。全批结论按相关原文作出，未发现不等于未发生。"

func sharedSelection(points []M) bool {
	hasSpecialty := false
	for _, p := range points {
		code := reviewedDomain(p)
		if code == "" {
			return false
		}
		hasSpecialty = hasSpecialty || strings.HasPrefix(code, "R-")
	}
	return hasSpecialty
}

// Locate facts with the complete standard and evidence instructions. The
// corrective suggestion, severity and publication metadata belong to the
// final finding. Retain the complete original rule in its key and synthesis.
func scopeInputPoint(p M) M {
	r := strictInputPoint(p)
	if str(p, "execution_guidance") != "" {
		delete(r, "suggestion")
	}
	return r
}

func freezeReviewGroups(points []M) {
	profile := sharedSelection(points)
	for _, p := range points {
		delete(p, "review_group")
		delete(p, "execution_guidance")
		if d, ok := reviewDomains[domainCode(p)]; ok {
			p["review_group"] = d.group
			if profile || strings.HasPrefix(reviewedDomain(p), "R-") {
				p["execution_guidance"] = d.guidance
			}
		}
	}
}

// The frozen selection, including a resumed point outside this attempt,
// determines whether the independent score evidence review is required.
func needsScoreEvidence(body M) bool {
	for _, p := range reviewPoints(body) {
		if str(p, "code") == "R-E03" && (domainCode(p) != "" || str(p, "standard") == "" && str(p, "title") == "") {
			return true
		}
		if reviewedDomain(p) != "" {
			continue
		}
		s := str(p, "title") + str(p, "standard") + str(p, "evidence_guidance") + str(p, "contract_basis")
		if !contractOverride(p) && !containsAny(s, "另需", "同时", "另外", "还需", "但", "除外", "例外", "另核", "仍需", "仍应", "佐证材料", "原始凭证") && containsAny(s, "仅核算", "仅复算", "只按表内", "只核算", "仅核对表内", "仅核验表内") &&
			containsAny(s, "无需评分佐证", "不核评分依据", "不追查评分依据", "不审给分依据", "不审评分合理性") {
			continue
		}
		if containsAny(s, "评分", "打分", "给分", "得分", "扣分", "评定等级", "考核分值", "加分", "获分") {
			return true
		}
	}
	return false
}
