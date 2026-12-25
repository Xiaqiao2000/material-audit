package main

import (
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

const (
	reviewTierMandatory    = "mandatory"
	reviewTierConditional  = "conditional"
	reviewTierReviewNeeded = "review_needed"
	reviewTierReference    = "reference"
)

func validReviewTier(tier string) bool {
	switch tier {
	case reviewTierMandatory, reviewTierConditional, reviewTierReviewNeeded, reviewTierReference:
		return true
	}
	return false
}

var (
	contractArabicNumRe    = regexp.MustCompile(`\d+(?:\.\d+)?%?`)
	contractChineseNumRe   = regexp.MustCompile(`[零〇一二两三四五六七八九十百千]+(?:\.[零〇一二三四五六七八九]+)?`)
	contractQuantChineseRe = regexp.MustCompile(`(?:(?:不少于|不得少于|至少|不低于|不多于|不得多于|不超过|不得超过|最多|最少|至多|每班|每班次|每日|每天|每周|每月|每季|每季度|每半年|每年|每次|共|计|合计|总计|总数|配备|配置|驻场|投入|安排|增派|另派|达到|满|超过|低于|高于|约|连续|累计|提前|内)\s*([一二两三四五六七八九十百千]+)|([一二两三四五六七八九十百千]+)\s*(?:名|人|位|人次|份|套|次|项|台|个工作日|工作日|个自然日|自然日|天|日|周|个月|月|季|季度|年|小时|分钟|秒|页|篇|册|本|班|班次|组|条|倍|%|百分))`)
	contractTypedNumRe     = regexp.MustCompile(`(\d+(?:\.\d+)?|[零〇一二两三四五六七八九十百千]+)\s*(个工作日|工作日|个自然日|自然日|小时|分钟|人次|班次|个月|季度|名|人|位|年|月|周|天|日|分|秒|次|份|套|项|台|页|篇|册|本|班|组|条|%)`)
	contractArticleNumRe   = regexp.MustCompile(`第\s*([0-9一二两三四五六七八九十百千]+)\s*[条款项章节页组批]`)
	contractDateRe         = regexp.MustCompile(`\d{4}[-/.年]\d{1,2}(?:[-/.月]\d{1,2}日?)?`)
	contractSignNegRe      = regexp.MustCompile(`(?:无需|不要求|不检查|免予|免于|不涉及|不含|未要求|不把最终验收)(?:甲方|乙方|双方)?(?:签字盖章|签章|签字|盖章|公章|印章|签认|签署|双签|手签)`)
)

func parseChineseNumber(raw string) (float64, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, false
	}
	digits := map[rune]float64{
		'零': 0, '〇': 0, '一': 1, '二': 2, '两': 2, '三': 3, '四': 4,
		'五': 5, '六': 6, '七': 7, '八': 8, '九': 9,
	}
	units := map[rune]float64{'十': 10, '百': 100, '千': 1000}
	var total, current float64
	hasDigit := false
	for _, r := range s {
		if d, ok := digits[r]; ok {
			current = d
			hasDigit = true
			continue
		}
		if u, ok := units[r]; ok {
			if !hasDigit && u == 10 {
				current = 1
			}
			total += current * u
			current = 0
			hasDigit = false
			continue
		}
		return 0, false
	}
	total += current
	if total == 0 && !strings.ContainsAny(s, "零〇") {
		return 0, false
	}
	return total, true
}

func parseAnyNumber(raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", false
	}
	if v, err := strconv.ParseFloat(raw, 64); err == nil {
		return formatNormNumber(v), true
	}
	if v, ok := parseChineseNumber(raw); ok {
		return formatNormNumber(v), true
	}
	return "", false
}

func formatNormNumber(v float64) string {
	if math.Abs(v-math.Round(v)) < 1e-9 {
		return strconv.FormatInt(int64(math.Round(v)), 10)
	}
	return strconv.FormatFloat(v, 'f', -1, 64)
}

func unitCategory(unit string) string {
	switch unit {
	case "名", "人", "位", "人次":
		return "person"
	case "年":
		return "year"
	case "个月", "月":
		return "month"
	case "季", "季度":
		return "quarter"
	case "周":
		return "week"
	case "个工作日", "工作日", "个自然日", "自然日", "天", "日":
		return "day"
	case "小时", "分钟", "分", "秒":
		return "time"
	case "次", "份", "套", "项", "台", "页", "篇", "册", "本", "班", "班次", "组", "条":
		return "count"
	case "%":
		return "percent"
	default:
		return ""
	}
}

type typedNum struct {
	val string
	cat string
}

func extractTypedNumbers(text string) []typedNum {
	cleaned := contractDateRe.ReplaceAllString(text, " ")
	cleaned = contractArticleNumRe.ReplaceAllString(cleaned, " ")
	var out []typedNum
	seen := map[typedNum]bool{}
	add := func(val, cat string) {
		if val == "" || cat == "" {
			return
		}
		tn := typedNum{val: val, cat: cat}
		if !seen[tn] {
			seen[tn] = true
			out = append(out, tn)
		}
	}
	for _, sub := range contractTypedNumRe.FindAllStringSubmatch(cleaned, -1) {
		val, ok := parseAnyNumber(sub[1])
		if !ok {
			continue
		}
		cat := unitCategory(sub[2])
		add(val, cat)
		// Support 0.5h <-> 30min equivalence.
		if sub[2] == "小时" && val == "0.5" {
			add("30", "time")
		} else if (sub[2] == "分钟" || sub[2] == "分") && val == "30" {
			add("0.5", "time")
		}
	}
	if strings.Contains(cleaned, "半小时") {
		add("0.5", "time")
		add("30", "time")
	}
	if strings.Contains(cleaned, "半年") {
		add("0.5", "year")
		add("6", "month")
	}
	return out
}

// extractQuoteNumbers extracts all normalized numeric tokens from quote (Arabic
// and Chinese, including article numbers and dates).
func extractQuoteNumbers(quote string) map[string]bool {
	nums := map[string]bool{}
	for _, m := range contractArabicNumRe.FindAllString(quote, -1) {
		isPct := strings.HasSuffix(m, "%")
		raw := strings.TrimSuffix(m, "%")
		if v, err := strconv.ParseFloat(raw, 64); err == nil {
			key := formatNormNumber(v)
			nums[key] = true
			if isPct {
				nums[key+"%"] = true
			}
		}
	}
	for _, m := range contractChineseNumRe.FindAllString(quote, -1) {
		if v, ok := parseChineseNumber(m); ok {
			nums[formatNormNumber(v)] = true
		}
	}
	if strings.Contains(quote, "半小时") {
		nums["0.5"] = true
		nums["30"] = true
	}
	if strings.Contains(quote, "半年") {
		nums["0.5"] = true
		nums["6"] = true
		nums["1"] = true
	}
	if containsAny(quote, "每季", "每月", "每周", "每日", "每天", "每年", "每次", "每班", "按季", "按月", "按周", "按年") {
		nums["1"] = true
	}
	if strings.Contains(quote, "百分之") {
		for _, m := range contractChineseNumRe.FindAllString(quote, -1) {
			if v, ok := parseChineseNumber(m); ok {
				nums[formatNormNumber(v)+"%"] = true
			}
		}
	}
	return nums
}

// extractStandardQuantNumbers extracts quantitative numeric claims asserted in
// standard (Arabic numbers and unit-anchored Chinese numerals).
func extractStandardQuantNumbers(standard string) []string {
	seen := map[string]bool{}
	var out []string
	add := func(k string) {
		if k != "" && !seen[k] {
			seen[k] = true
			out = append(out, k)
		}
	}
	cleaned := contractDateRe.ReplaceAllStringFunc(standard, func(s string) string {
		for _, part := range contractArabicNumRe.FindAllString(s, -1) {
			if v, err := strconv.ParseFloat(part, 64); err == nil {
				add(formatNormNumber(v))
			}
		}
		return " "
	})
	cleaned = contractArticleNumRe.ReplaceAllString(cleaned, " ")
	for _, m := range contractArabicNumRe.FindAllString(cleaned, -1) {
		isPct := strings.HasSuffix(m, "%")
		raw := strings.TrimSuffix(m, "%")
		if v, err := strconv.ParseFloat(raw, 64); err == nil {
			key := formatNormNumber(v)
			if isPct {
				add(key + "%")
			} else {
				add(key)
			}
		}
	}
	for _, sub := range contractQuantChineseRe.FindAllStringSubmatch(cleaned, -1) {
		tok := sub[1]
		if tok == "" {
			tok = sub[2]
		}
		if v, ok := parseChineseNumber(tok); ok {
			add(formatNormNumber(v))
		}
	}
	slices.Sort(out)
	return out
}

type deliverableFamily struct {
	name          string
	standardTerms []string
	quoteTerms    []string
}

var contractDeliverableFamilies = []deliverableFamily{
	{
		name:          "签收/验收单",
		standardTerms: []string{"签收单", "验收单", "确认单", "签认单", "验收证明", "签收证明", "交接单"},
		quoteTerms:    []string{"签收", "验收单", "确认单", "签认", "验收证明", "交接单", "验收表", "验收报告"},
	},
	{
		name:          "签到/培训记录",
		standardTerms: []string{"签到表", "签到记录", "签到单", "培训课件", "培训记录", "培训报告", "培训证明"},
		quoteTerms:    []string{"签到", "课件", "培训记录", "培训报告", "培训证明", "培训资料", "培训文档", "培训材料", "培训"},
	},
	{
		name:          "演练报告/记录",
		standardTerms: []string{"演练报告", "演练记录", "演练方案", "演练总结"},
		quoteTerms:    []string{"演练报告", "演练记录", "演练方案", "演练总结", "演练文档", "演练材料", "演练"},
	},
	{
		name:          "测试/性能报告",
		standardTerms: []string{"测试报告", "压测报告", "性能报告", "性能分析报告", "评估报告", "检测报告", "扫描报告", "安全报告", "审计报告"},
		quoteTerms:    []string{"测试", "压测", "性能", "评估", "检测", "扫描", "安全报告", "审计报告", "报告"},
	},
	{
		name:          "会议/汇报纪要",
		standardTerms: []string{"会议纪要", "汇报纪要", "评审纪要"},
		quoteTerms:    []string{"纪要", "会议记录", "汇报记录", "会议"},
	},
	{
		name:          "影像/截图证明",
		standardTerms: []string{"现场照片", "照片", "截图", "录像", "视频", "录音"},
		quoteTerms:    []string{"照片", "拍照", "截图", "录像", "视频", "录音", "影像"},
	},
	{
		name:          "巡检报告/记录",
		standardTerms: []string{"巡检报告", "巡检记录", "巡检表", "点检表", "点检记录"},
		quoteTerms:    []string{"巡检报告", "巡检记录", "巡检表", "巡检清单", "点检", "巡检结果", "巡检文档", "巡检资料", "报告"},
	},
	{
		name:          "周期总结报告",
		standardTerms: []string{"月报", "季报", "年报", "周报", "半年报", "月度报告", "季度报告", "年度报告", "总结报告", "服务报告", "运维报告"},
		quoteTerms:    []string{"月报", "季报", "年报", "周报", "半年报", "报告", "总结", "汇报"},
	},
	{
		name:          "工单/故障/变更记录",
		standardTerms: []string{"故障单", "故障报告", "故障分析报告", "工单记录", "服务工单", "变更单", "变更记录", "处置记录"},
		quoteTerms:    []string{"工单", "故障单", "故障报告", "故障分析", "变更单", "变更记录", "处置记录", "处理记录", "服务记录", "记录"},
	},
	{
		name:          "人员证明/花名册/排班",
		standardTerms: []string{"社保证明", "花名册", "人员名单", "人员清单", "简历", "排班表", "考勤表", "考勤记录", "资质证书", "资格证书", "无犯罪记录证明", "保密协议", "保密承诺书", "承诺书"},
		quoteTerms:    []string{"社保", "花名册", "名单", "清单", "简历", "排班", "考勤", "资质", "资格", "证书", "无犯罪", "保密协议", "承诺书", "证明"},
	},
	{
		name:          "台账/清单/手册",
		standardTerms: []string{"资产清单", "设备清单", "台账", "操作手册", "运维手册", "维护手册", "维护文档"},
		quoteTerms:    []string{"清单", "台账", "手册", "文档", "目录", "明细"},
	},
}

var (
	contractSignStandardCues = []string{
		"签字", "盖章", "签章", "公章", "印章", "签认", "签署", "双签", "手签",
	}
	contractSignQuoteCues = []string{
		"签字", "盖章", "签章", "公章", "印章", "签认", "签署", "双签", "手签", "签收", "盖公章",
	}
	contractOnDemandCues = []string{
		"按需", "根据需要", "根据甲方需要", "应甲方要求", "甲方要求时", "按甲方要求",
		"必要时", "视情况", "如发生", "发生时", "触发时", "经甲方通知", "接到通知",
		"临时", "不定期", "按实际发生", "实际发生", "出现故障", "发生故障", "严重故障",
		"重大故障", "紧急故障", "突发故障", "故障时", "应急情况",
		"如有重大活动", "重大活动", "演练期间", "灾备演练", "应急演练", "重保期间",
	}
	contractFixedFreqCues = []string{
		"每月", "每季度", "每季", "每周", "每日", "每天", "每年", "每半年",
		"按月", "按季", "按周", "按年", "定期", "固定频次", "固定周期", "每期必交",
	}
	contractQuoteAnyFreqCues = []string{
		"每月", "每季度", "每季", "每周", "每日", "每天", "每年", "每半年",
		"按月", "按季", "按周", "按年", "月度", "季度", "年度", "周度", "定期", "周期", "频次", "每班",
	}
	lowerBoundCues = []string{"不少于", "不得少于", "至少", "不低于", "不得低于", "最低", "≥", ">="}
	upperBoundCues = []string{"不超过", "不得超过", "不多于", "不得多于", "最多", "至多", "最高", "≤", "<="}
	shiftScopeCues = []string{"每班", "每班次", "单班", "每值"}
	totalScopeCues = []string{"总数", "总计", "共计", "合计"}
)

func hasStandardSignatureRequirement(standard string) bool {
	if !containsAny(standard, contractSignStandardCues...) {
		return false
	}
	s := contractSignNegRe.ReplaceAllString(standard, "")
	return containsAny(s, contractSignStandardCues...)
}

// verifyContractRowSupport validates that the extracted standard is faithfully
// grounded in its verbatim quote: blocks fabricated numbers, unit/scope swaps
// (e.g. 5年 -> 5人, 每班2人 -> 总数2人), bound direction inversions (不得少于 ->
// 不得超过), frequency mismatches (每季度 -> 每月), fabricated deliverables,
// fabricated signatures/stamps, and on-demand-to-fixed distortions.
func verifyContractRowSupport(standard, quote string) (codes []string, issues []string) {
	std := strings.TrimSpace(standard)
	qt := strings.TrimSpace(quote)
	if std == "" || qt == "" {
		return nil, nil
	}
	if std == qt {
		return nil, nil
	}

	// 1. Unsupported numbers (supports Arabic <-> Chinese numeral equivalence).
	quoteNums := extractQuoteNumbers(qt)
	stdNums := extractStandardQuantNumbers(std)
	var badNums []string
	for _, n := range stdNums {
		if quoteNums[n] {
			continue
		}
		if strings.HasSuffix(n, "%") && quoteNums[strings.TrimSuffix(n, "%")] {
			continue
		}
		badNums = append(badNums, n)
	}
	if len(badNums) > 0 {
		codes = append(codes, "unsupported_number")
		issues = append(issues, fmt.Sprintf("标准包含原文未出现的数值或时限（%s）", strings.Join(badNums, "、")))
	}

	// 1b. Unit-typed number binding (prevents rebinding e.g. "期限为5年" -> "驻场5人").
	quoteTyped := extractTypedNumbers(qt)
	stdTyped := extractTypedNumbers(std)
	if len(stdTyped) > 0 && len(quoteTyped) > 0 {
		quoteByCat := map[string]map[string]bool{}
		quoteCatsByVal := map[string]map[string]bool{}
		for _, tn := range quoteTyped {
			if quoteByCat[tn.cat] == nil {
				quoteByCat[tn.cat] = map[string]bool{}
			}
			quoteByCat[tn.cat][tn.val] = true
			if quoteCatsByVal[tn.val] == nil {
				quoteCatsByVal[tn.val] = map[string]bool{}
			}
			quoteCatsByVal[tn.val][tn.cat] = true
		}
		var swapped []string
		for _, st := range stdTyped {
			if st.val == "1" && st.cat == "count" && containsAny(qt, "每季", "每月", "每周", "每日", "每天", "每年", "每次", "按季", "按月", "按周", "按年") {
				continue
			}
			if quoteByCat[st.cat][st.val] {
				continue
			}
			// If this exact number existed in quote ONLY under a different unit category
			// (e.g. 5年 vs 5人), flag a unit-binding mismatch!
			if len(quoteCatsByVal[st.val]) > 0 {
				swapped = append(swapped, st.val)
			}
		}
		if len(swapped) > 0 {
			codes = append(codes, "number_unit_mismatch")
			issues = append(issues, fmt.Sprintf("标准中的数值与原文计量单位/口径不一致（%s）", strings.Join(swapped, "、")))
		}
	}

	// 1c. Bound direction inversion (e.g. "不得少于4人" -> "不得超过4人" or vice versa).
	qtLower, qtUpper := containsAny(qt, lowerBoundCues...), containsAny(qt, upperBoundCues...)
	stdLower, stdUpper := containsAny(std, lowerBoundCues...), containsAny(std, upperBoundCues...)
	if (qtLower && !qtUpper && stdUpper) || (qtUpper && !qtLower && stdLower) {
		codes = append(codes, "bound_direction_inverted")
		issues = append(issues, "标准反转了原文的上下限约束方向（如不少于改写为不超过）")
	}

	// 1d. Per-shift vs total staffing scope distortion (e.g. "每班至少2名" -> "总数2名").
	qtShift, stdShift := containsAny(qt, shiftScopeCues...), containsAny(std, shiftScopeCues...)
	qtTotal, stdTotal := containsAny(qt, totalScopeCues...), containsAny(std, totalScopeCues...)
	if (qtShift && !stdShift) || (qtShift && !qtTotal && stdTotal) || (!qtShift && stdShift) {
		codes = append(codes, "scope_unit_mismatch")
		issues = append(issues, "标准改变了原文的每班/总数人员口径")
	}

	// 1e. Workday vs calendar-day swap.
	if (strings.Contains(qt, "工作日") && !strings.Contains(qt, "自然日") && strings.Contains(std, "自然日")) ||
		(strings.Contains(qt, "自然日") && !strings.Contains(qt, "工作日") && strings.Contains(std, "工作日")) {
		codes = append(codes, "day_type_mismatch")
		issues = append(issues, "标准改变了原文的工作日/自然日口径")
	}

	// 1f. Staffing role/scene-to-headcount binding (prevents swapping counts between
	// roles or onsite/remote scenes, e.g. 1 PM + 2 dev -> 2 PM + 1 dev).
	if swappedRoles := findSwappedRoleHeadcounts(qt, std); len(swappedRoles) > 0 {
		codes = append(codes, "staff_role_count_mismatch")
		issues = append(issues, fmt.Sprintf("标准中岗位或场景对应人数与原文不符（%s）", strings.Join(swappedRoles, "、")))
	}

	// 2. Unsupported concrete deliverable / proof artifact.
	var badDeliv []string
	for _, fam := range contractDeliverableFamilies {
		if containsAny(std, fam.standardTerms...) && !containsAny(qt, fam.quoteTerms...) {
			badDeliv = append(badDeliv, fam.name)
		}
	}
	if len(badDeliv) > 0 {
		codes = append(codes, "unsupported_deliverable")
		issues = append(issues, fmt.Sprintf("标准新增原文未提及的交付物或证明形式（%s）", strings.Join(badDeliv, "、")))
	}

	// 3. Unsupported signature / stamp requirement.
	if hasStandardSignatureRequirement(std) && !containsAny(qt, contractSignQuoteCues...) {
		codes = append(codes, "unsupported_signature")
		issues = append(issues, "标准新增原文未要求的签字或盖章条件")
	}

	// 4. Frequency distortion & on-demand turned into fixed cadence.
	qtFreq, stdFreq := canonicalFrequency(qt), canonicalFrequency(std)
	quoteOnDemand := containsAny(qt, contractOnDemandCues...)
	quoteHasFixed := containsAny(qt, contractQuoteAnyFreqCues...)
	stdHasFixed := containsAny(std, contractFixedFreqCues...)
	stdKeepsCond := containsAny(std, contractOnDemandCues...) || containsAny(std, "触发", "按需", "如发生", "发生时", "应要求", "按实际")
	if qtFreq != "" && stdFreq != "" && qtFreq != stdFreq {
		codes = append(codes, "frequency_mismatch")
		issues = append(issues, "标准改变了原文约定的周期频率")
	} else if quoteOnDemand && !quoteHasFixed && stdHasFixed && !stdKeepsCond {
		codes = append(codes, "on_demand_to_fixed")
		issues = append(issues, "标准将原文按需或条件触发条款改写为固定频次")
	} else if !quoteHasFixed && containsAny(std, "每月", "每季度", "每季", "每周", "每日", "每天", "每年", "每半年") {
		codes = append(codes, "unsupported_frequency")
		issues = append(issues, "标准新增原文未约定的固定周期频次")
	}

	return codes, issues
}

var (
	personnelUnitRe        = regexp.MustCompile(`(?:[0-9一二两三四五六七八九十百千]+)\s*(?:名|人|位|人次)`)
	personnelCountNounCues = []string{"人数", "驻场人数", "每班人数", "岗位人数", "人数上限", "人数下限", "人员数量", "配员数量", "最低人数", "最高人数"}
	personnelNonCountCues  = []string{
		"人员纪律", "劳动纪律", "纪律", "行为规范", "管理制度", "规章制度", "遵守甲方",
		"简历", "学历", "年经验", "工作经验", "从业经验",
		"背景审查", "背景调查", "政审", "资质", "资格证书", "认证证书", "考勤制度", "着装",
		"职业道德", "廉洁", "培训合格证", "归还工牌", "工牌", "门禁卡", "离场前",
	}
	referenceTopicCues = []string{
		"保密", "商业秘密", "知识产权", "著作权", "专利", "商标",
		"付款", "支付", "开票", "发票", "结算账户", "银行账号",
		"违约金", "违约责任", "赔偿", "不可抗力", "争议解决", "仲裁", "诉讼", "管辖",
		"通知送达", "联系方式", "通用管理", "合同生效", "份数", "签章生效",
		"最终验收签章", "终验签章", "最终验收单签字", "最终验收通过后", "终验通过后",
		"签署验收单", "后续签署", "终验签字",
	}
	explicitCurrentProofRe   = regexp.MustCompile(`(?:本期|本次|送签|验收时|随交付|随验收|交付时)[^。；\r\n]{0,16}(?:必交|必须提交|须提交|提交|提供|出具|交付|附)[^。；\r\n]{0,16}(?:证明|凭证|协议|承诺书|声明|回执|确认书|材料|清单|报告|记录|证书)`)
	substantiveDeliverableRe = regexp.MustCompile(`(?:提交|提供|出具|交付|报送|附)[^。；\r\n]{0,14}(?:报告|记录|清单|台账|手册|纪要|方案|证明|承诺书|保函|凭证|验收资料|交付物)`)
	exceptionConflictCues    = []string{"除外", "例外", "不适用", "优先适用", "以本", "免除", "豁免", "替代", "取代"}
	ambiguousValueCues       = []string{"口径不明", "待核", "待明确", "空缺", "未明确", "未约定", "矛盾", "不一致", "冲突", "详见空白"}
	conditionalTierCues      = []string{
		"实际发生", "如发生", "发生时", "按需", "应甲方要求", "甲方要求时", "按甲方要求",
		"根据甲方需要", "根据需要", "必要时", "视情况", "触发", "临时", "重保", "重保期间",
		"重大故障", "严重故障", "紧急故障", "突发故障", "故障时", "重大活动", "如有", "如遇", "应急", "接到通知", "不定期",
		"演练期间", "灾备演练", "应急演练", "活动期间", "保障期间", "特殊时期", "增派", "另派",
	}
)

type staffRoleDef struct {
	label string
	cues  []string
}

var staffRoleDefs = []staffRoleDef{
	{"项目经理", []string{"项目经理", "经理"}},
	{"负责人", []string{"项目负责人", "负责人", "组长", "主管"}},
	{"开发", []string{"开发工程师", "开发人员", "研发人员", "研发", "开发"}},
	{"运维", []string{"运维工程师", "运维人员", "运维"}},
	{"技术", []string{"技术人员", "技术工程师", "技术支持"}},
	{"值班", []string{"值班员", "值守人员", "值守"}},
	{"测试", []string{"测试工程师", "测试人员", "测试"}},
	{"数据库", []string{"数据库工程师", "DBA", "数据库"}},
	{"网络", []string{"网络工程师", "网络"}},
	{"安全", []string{"安全工程师", "安全"}},
	{"驻场", []string{"驻场", "派驻", "现场"}},
	{"远程", []string{"远程", "二线", "后台"}},
	{"团队", []string{"服务团队", "技术团队", "项目组", "团队"}},
}

var staffClauseSplitRe = regexp.MustCompile(`[，,。；;：:、]|另有|以及|其中|并且|且|及|和|与`)

func extractRoleHeadcounts(text string) map[string]map[string]bool {
	out := map[string]map[string]bool{}
	for _, chunk := range staffClauseSplitRe.Split(text, -1) {
		chunk = strings.TrimSpace(chunk)
		if chunk == "" {
			continue
		}
		var counts []string
		for _, tn := range extractTypedNumbers(chunk) {
			if tn.cat == "person" {
				counts = append(counts, tn.val)
			}
		}
		if len(counts) == 0 {
			continue
		}
		for _, rd := range staffRoleDefs {
			if containsAny(chunk, rd.cues...) {
				if out[rd.label] == nil {
					out[rd.label] = map[string]bool{}
				}
				for _, c := range counts {
					out[rd.label][c] = true
				}
			}
		}
	}
	return out
}

func findSwappedRoleHeadcounts(quote, standard string) []string {
	qRoles := extractRoleHeadcounts(quote)
	if len(qRoles) == 0 {
		return nil
	}
	sRoles := extractRoleHeadcounts(standard)
	var bad []string
	for role, sCounts := range sRoles {
		qCounts := qRoles[role]
		if len(qCounts) == 0 {
			continue
		}
		for c := range sCounts {
			if !qCounts[c] {
				bad = append(bad, role)
				break
			}
		}
	}
	slices.Sort(bad)
	return bad
}

func hasPersonnelHeadcountSpec(title, standard, quote string) bool {
	combined := title + " " + standard + " " + quote
	if personnelUnitRe.MatchString(combined) {
		return true
	}
	return containsAny(combined, personnelCountNounCues...)
}

func hasSubstantiveDeliverable(quote, standard string) bool {
	if explicitCurrentProofRe.MatchString(quote) || explicitCurrentProofRe.MatchString(standard) {
		return true
	}
	// Exclude subsequent final acceptance signoff ("最终验收通过后双方签署验收单").
	if containsAny(quote, "最终验收通过后", "终验通过后", "后续签署", "最终验收签章") {
		return false
	}
	return substantiveDeliverableRe.MatchString(quote) || substantiveDeliverableRe.MatchString(standard)
}

// classifyContractRowTier assigns the deterministic 4-tier review bucket
// (mandatory / conditional / review_needed / reference) and human-readable reason.
// Retain quantitative staffing requirements (headcount, role/on-site/per-shift
// counts and bounds) while folding general discipline/experience/boilerplate
// into reference unless explicit current-period deliverables or conflicts apply.
func classifyContractRowTier(row M, modelTier string) (string, string) {
	if !flag(row, "verified") {
		issues := stringsOf(row["verification_issues"])
		if len(issues) > 0 {
			return reviewTierReviewNeeded, issues[0]
		}
		return reviewTierReviewNeeded, "引文或规则关联未通过校验"
	}
	if str(row, "relation") == "conflict" {
		return reviewTierReviewNeeded, "与已有审核规则存在冲突，需经理明确适用口径"
	}
	title := str(row, "title")
	standard := str(row, "standard")
	quote := str(row, "quote")
	combined := title + " " + standard + " " + quote

	if containsAny(standard+" "+str(row, "difference"), ambiguousValueCues...) {
		return reviewTierReviewNeeded, "原文口径或数值待确认"
	}

	hasException := containsAny(combined, exceptionConflictCues...)
	hasExplicitProof := explicitCurrentProofRe.MatchString(combined) ||
		(containsAny(quote, "本期", "本次验收", "验收时须提交", "验收时提交", "须提交", "必须提交") && containsAny(quote, "证明", "承诺书", "保密协议", "资质证明", "验收材料"))
	hasDeliverable := hasSubstantiveDeliverable(quote, standard)
	hasFixedFreq := canonicalFrequency(quote) != "" || canonicalFrequency(standard) != ""

	// 1. Quantitative staffing requirements (headcount / role / on-site / per-shift bounds).
	if hasPersonnelHeadcountSpec(title, standard, quote) {
		if containsAny(quote+" "+standard, conditionalTierCues...) && !hasFixedFreq {
			return reviewTierConditional, "按条件触发的人员数量/岗位配置要求"
		}
		return reviewTierMandatory, "明确的人员数量/岗位/驻场/每班人数配置要求"
	}

	// 2. Explicit current-period proof or substantive periodic deliverable overrides reference topics
	//    (e.g. "付款以乙方每月提交运维报告为前提" or "乙方须在本期验收时提交保密承诺书").
	if hasExplicitProof || (hasDeliverable && hasFixedFreq) {
		if containsAny(quote+" "+standard, conditionalTierCues...) && !hasFixedFreq {
			return reviewTierConditional, "按条件触发的交付或证明要求"
		}
		return reviewTierMandatory, ""
	}

	// 3. Fold pure non-count personnel discipline/experience/badge & boilerplate reference clauses.
	if !hasException && !hasDeliverable {
		if containsAny(combined, personnelNonCountCues...) {
			return reviewTierReference, "人员纪律/简历/经验/资质/离场类条款，不含人数配置且未要求本期必交证明"
		}
		if containsAny(combined, referenceTopicCues...) {
			return reviewTierReference, "通用保密/知识产权/付款/管理/后续签章等参考条款，未要求本期必交证明"
		}
	}
	if !hasException && containsAny(quote, "最终验收通过后", "终验通过后", "最终验收签章", "后续签署") {
		return reviewTierReference, "最终验收或后续签章类条款，不构成送签前缺件"
	}

	// 4. Conditional / event-triggered clauses (without unconditional periodic cadence).
	if !hasException && containsAny(quote+" "+standard, conditionalTierCues...) && !hasFixedFreq {
		return reviewTierConditional, "按需或事件触发条款，未发生不判缺件"
	}

	// 5. Honor valid model tier ONLY when it does not fold a substantive deliverable,
	//    periodic obligation, headcount, exception, or explicit proof into reference.
	if validReviewTier(modelTier) {
		if modelTier == reviewTierReference {
			if hasException || hasExplicitProof || hasDeliverable || hasFixedFreq {
				return reviewTierMandatory, "含明确交付、周期或例外要求，保留为本期必审"
			}
			return reviewTierReference, "一般参考条款，默认折叠免逐条确认"
		}
		switch modelTier {
		case reviewTierConditional:
			return reviewTierConditional, "条件触发条款"
		case reviewTierReviewNeeded:
			return reviewTierReviewNeeded, "需经理确认适用口径"
		default:
			return reviewTierMandatory, ""
		}
	}

	return reviewTierMandatory, ""
}

// --- Cross-group obligation merging with multi-citation preservation ---

type obligationSignature struct {
	conflict  bool
	trigger   string // "conditional" | "fixed"
	frequency string
	numbers   string
	object    string
	quoteCore string
}

func canonicalFrequency(text string) string {
	switch {
	case containsAny(text, "每季度", "每季", "按季度", "按季", "季报", "季度"):
		return "quarterly"
	case containsAny(text, "每半年", "半年报", "每半年度", "半年"):
		return "semiannual"
	case containsAny(text, "每月", "按月", "月报", "月度"):
		return "monthly"
	case containsAny(text, "每周", "按周", "周报", "周度"):
		return "weekly"
	case containsAny(text, "每日", "每天", "按日", "日报", "每天一次"):
		return "daily"
	case containsAny(text, "每年", "按年", "年报", "年度"):
		return "annual"
	default:
		return ""
	}
}

var obligationNoiseRe = regexp.MustCompile(`[，,。；;：:、（）()【】\[\]《》「」"'“”\s\-—·]+`)

var obligationStripWords = []string{
	"附件要求", "正文要求", "服务附件", "附件中", "正文中",
	"每季度", "每季", "按季度", "按季", "季度", "每月", "按月", "月度", "每周", "按周", "周度",
	"每日", "每天", "按日", "每年", "按年", "年度", "每半年", "半年",
	"供应商", "乙方", "服务方", "中标人", "承建方", "应当", "必须", "应该", "应", "须", "需",
	"按期", "定期", "及时", "按时", "向甲方", "向采购人", "甲方", "采购人",
	"提供", "提交", "出具", "交付", "报送", "呈交", "开展", "完成", "执行", "进行", "检查", "核对", "核验",
	"一份", "1份", "一次", "1次",
}

func canonicalTextCore(text string) string {
	s := obligationNoiseRe.ReplaceAllString(strings.TrimSpace(text), "")
	for _, w := range obligationStripWords {
		s = strings.ReplaceAll(s, w, "")
	}
	return strings.ToLower(strings.TrimSpace(s))
}

func canonicalObligationObject(title, standard string) string {
	base := strings.TrimSpace(standard)
	if base == "" {
		base = strings.TrimSpace(title)
	}
	return canonicalTextCore(base)
}

func buildObligationSignature(row M) obligationSignature {
	title, standard, quote := str(row, "title"), str(row, "standard"), str(row, "quote")
	combined := title + " " + standard
	freq := canonicalFrequency(standard)
	if freq == "" {
		freq = canonicalFrequency(quote)
	}
	if freq == "" {
		freq = canonicalFrequency(title)
	}
	trigger := "fixed"
	if str(row, "review_tier") == reviewTierConditional ||
		(containsAny(combined+" "+quote, conditionalTierCues...) && freq == "") {
		trigger = "conditional"
	}
	nums := extractStandardQuantNumbers(standard)
	filteredNums := make([]string, 0, len(nums))
	for _, n := range nums {
		if n == "1" && freq != "" {
			continue
		}
		filteredNums = append(filteredNums, n)
	}
	// Include canonical quote core so distinct subjects/teams/scopes in quote
	// (e.g. "网络组应按季提交巡检报告" vs "数据库组应按季提交巡检报告") never collapse
	// even when their normalized standard is identical!
	qCore := canonicalTextCore(quote)
	return obligationSignature{
		conflict:  str(row, "relation") == "conflict",
		trigger:   trigger,
		frequency: freq,
		numbers:   strings.Join(filteredNums, ","),
		object:    canonicalObligationObject(title, standard),
		quoteCore: qCore,
	}
}

func tierPriority(tier string) int {
	switch tier {
	case reviewTierReviewNeeded:
		return 4
	case reviewTierMandatory:
		return 3
	case reviewTierConditional:
		return 2
	case reviewTierReference:
		return 1
	default:
		return 3
	}
}

func rowCitationEntry(row M) M {
	cite := object(row["citation"])
	if cite == nil {
		return nil
	}
	entry := merge(M{}, cite)
	if ctx := str(row, "context"); ctx != "" && str(entry, "context") == "" {
		entry["context"] = ctx
	}
	return entry
}

func citationKey(cite M) string {
	if cite == nil {
		return ""
	}
	return fmt.Sprintf("%s:%d:%d:%s", str(cite, "segment_id"), num(cite, "start", -1), num(cite, "end", -1), str(cite, "quote"))
}

func rowCitations(row M) []M {
	if list := maps(row["citations"]); len(list) > 0 {
		return list
	}
	if c := rowCitationEntry(row); c != nil {
		return []M{c}
	}
	return nil
}

// mergeExtractedContractRows deduplicates identical obligations across different
// segments/groups (e.g. body "乙方每季度提交巡检报告" + appendix "乙方每季应提供巡检报告"),
// preserving ALL verbatim citations and existing rule links, while NEVER swallowing
// distinct standards on the same segment or collapsing different subjects/objects,
// frequencies, triggers, numeric thresholds, targets, or conflict vs non-conflict rows.
func mergeExtractedContractRows(rows []M) []M {
	if len(rows) <= 1 {
		return rows
	}
	var out []M
	type groupIndex struct {
		sig      obligationSignature
		targetID string
		segments map[string]bool
		rowIdx   int
	}
	var indexed []groupIndex

	for _, r := range rows {
		if !flag(r, "verified") {
			out = append(out, r)
			continue
		}
		cite := rowCitationEntry(r)
		segID := str(cite, "segment_id")
		sig := buildObligationSignature(r)
		targetID := str(r, "target_id")

		matchIdx := -1
		if sig.object != "" {
			for i := range indexed {
				g := &indexed[i]
				if g.sig != sig {
					continue
				}
				// Never merge rows from the SAME segment.
				if segID != "" && g.segments[segID] {
					continue
				}
				if g.targetID != "" && targetID != "" && g.targetID != targetID {
					continue
				}
				if sig.conflict && g.targetID != targetID {
					continue
				}
				matchIdx = i
				break
			}
		}

		if matchIdx < 0 {
			clone := merge(M{}, r)
			if cite != nil {
				clone["citations"] = []M{cite}
			}
			segs := map[string]bool{}
			if segID != "" {
				segs[segID] = true
			}
			indexed = append(indexed, groupIndex{
				sig:      sig,
				targetID: targetID,
				segments: segs,
				rowIdx:   len(out),
			})
			out = append(out, clone)
			continue
		}

		g := &indexed[matchIdx]
		dst := out[g.rowIdx]
		if segID != "" {
			g.segments[segID] = true
		}

		existingCites := rowCitations(dst)
		seenCite := map[string]bool{}
		for _, ec := range existingCites {
			seenCite[citationKey(ec)] = true
		}
		for _, nc := range rowCitations(r) {
			k := citationKey(nc)
			if k != "" && !seenCite[k] {
				seenCite[k] = true
				existingCites = append(existingCites, nc)
			}
		}
		dst["citations"] = existingCites
		if len(existingCites) > 1 {
			dst["merged_count"] = len(existingCites)
		}

		if g.targetID == "" && targetID != "" {
			g.targetID = targetID
			dst["target_id"] = targetID
			dst["relation"] = r["relation"]
		} else if str(dst, "relation") == "covered" && str(r, "relation") == "partial" && targetID == g.targetID {
			dst["relation"] = "partial"
		}

		dstStd, newStd := strings.TrimSpace(str(dst, "standard")), strings.TrimSpace(str(r, "standard"))
		if newStd != "" && newStd != dstStd {
			if strings.Contains(newStd, dstStd) {
				dst["standard"] = newStd
			} else if !strings.Contains(dstStd, newStd) && len([]rune(newStd)) > len([]rune(dstStd)) {
				dst["standard"] = newStd
			}
		}

		dstDiff, newDiff := strings.TrimSpace(str(dst, "difference")), strings.TrimSpace(str(r, "difference"))
		if newDiff != "" && !strings.Contains(dstDiff, newDiff) {
			if dstDiff == "" {
				dst["difference"] = newDiff
			} else {
				dst["difference"] = dstDiff + "；" + newDiff
			}
		}

		if tierPriority(str(r, "review_tier")) > tierPriority(str(dst, "review_tier")) {
			dst["review_tier"] = r["review_tier"]
			if reason := str(r, "tier_reason"); reason != "" {
				dst["tier_reason"] = reason
			}
		}
	}

	for _, r := range out {
		if cites := maps(r["citations"]); len(cites) <= 1 {
			delete(r, "citations")
			delete(r, "merged_count")
		}
	}
	return out
}
