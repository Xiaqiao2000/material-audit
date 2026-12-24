package main

import (
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode"
)

type crossUnitRef struct {
	FileID   string `json:"file_id"`
	FileName string `json:"file_name,omitempty"`
	Unit     int    `json:"unit"`
	Locator  string `json:"locator_label,omitempty"`
	Quote    string `json:"quote,omitempty"`
}

type obligationRef struct {
	ID         string      `json:"id"`
	FileID     string      `json:"file_id"`
	FileName   string      `json:"file_name,omitempty"`
	Unit       int         `json:"unit"`
	Locator    string      `json:"locator_label,omitempty"`
	Quote      string      `json:"quote"`
	RefType    string      `json:"ref_type"` // contract_obligation | summary_claim | promised_attachment | unresolved_anomaly
	Kind       string      `json:"kind"`     // inspection | drill | training | meeting | maintenance | retest | attachment | report | general
	TicketID   string      `json:"ticket_id,omitempty"`
	Entity     string      `json:"entity,omitempty"`
	Title      string      `json:"title,omitempty"`
	TargetPart string      `json:"target_part,omitempty"` // part:1 | part:2 | part:3 (for split-report forward refs)
	Period     crossPeriod `json:"period"`
	Outcome    string      `json:"outcome"` // claimed_done | required | promised | open_anomaly
}

type providedRef struct {
	ID       string      `json:"id"`
	FileID   string      `json:"file_id"`
	FileName string      `json:"file_name,omitempty"`
	Unit     int         `json:"unit"`
	Locator  string      `json:"locator_label,omitempty"`
	Quote    string      `json:"quote"`
	Kind     string      `json:"kind"` // inspection | drill | training | meeting | maintenance | retest | attachment | report | evaluation | general
	TicketID string      `json:"ticket_id,omitempty"`
	Entity   string      `json:"entity,omitempty"`
	Title    string      `json:"title,omitempty"`
	PartTag  string      `json:"part_tag,omitempty"` // part:1 | part:2 | part:3
	Period   crossPeriod `json:"period"`
	Outcome  string      `json:"outcome"` // completed | cancelled | failed | pending | retested | partial | unknown
}

// ObligationRef and ProvidedRef are exported aliases for cross-file interface consistency.
type ObligationRef = obligationRef
type ProvidedRef = providedRef

type crossBridge struct {
	Kind                 string         `json:"kind"` // matched_fulfillment | conflict_bridge | ambiguous_match | expired_alias_ambiguity | ambiguous_alias
	Tier                 int            `json:"tier"` // 1 (100), 2 (80), 3 (55), 0 (alias-only)
	Score                int            `json:"score"`
	Verdict              string         `json:"verdict"` // pass | fail | doubt
	Source               crossUnitRef   `json:"source"`
	Hops                 []aliasEdge    `json:"hops,omitempty"`
	Target               *crossUnitRef  `json:"target,omitempty"`
	Candidates           []crossUnitRef `json:"candidates,omitempty"`
	Chain                []crossUnitRef `json:"chain"`
	Reason               string         `json:"reason"`
	ManualReviewRequired bool           `json:"manual_review_required"`
	BlocksSilentPass     bool           `json:"blocks_silent_pass"`
}

type obligationMatchResult struct {
	Matches          []crossBridge   `json:"matches"`
	Conflicts        []crossBridge   `json:"conflicts"`
	AmbiguousBridges []crossBridge   `json:"ambiguous_bridges"`
	UnmatchedOpen    []obligationRef `json:"unmatched_open"`
	OrphanNegative   []providedRef   `json:"orphan_negative"`
	MandatoryUnits   []crossUnitRef  `json:"mandatory_units"`
}

var (
	crossTicketRe       = regexp.MustCompile(`(?i)(?:工单(?:编号|号|ID)|执行记录(?:编号|号|ID)|记录(?:编号|号|ID)|单号|报告(?:编号|号)|附件(?:编号|号)?|附表(?:编号|号)?)\s*[：:#]?\s*([A-Za-z0-9][A-Za-z0-9._-]{1,31})`)
	crossAttachmentNoRe = regexp.MustCompile(`(?:附件|附表)\s*([0-9A-Za-z一二三四五六七八九十]{1,8})`)
	crossEntityCodeRe   = regexp.MustCompile(`\b([A-Za-z]{2,12}[-_][A-Za-z0-9_-]*[0-9][A-Za-z0-9_-]*)\b`)
	crossClaimEntityRe  = regexp.MustCompile(`(?:^|[\s，,。；;：:|\t])([A-Za-z0-9\p{Han}_-]{2,20}?)(?:已于[^\s，,。]{0,16})?(?:已完成|已开展|已实施|已执行|已通过|已闭环|已整改|已交付|已提交|已演练|已巡检|已复测|已复查|已维护|已培训|已切换|已验收|已检查|已测试|应完成|须完成|需完成|应当完成|应开展|须开展|需开展|(?:应|须|需|未)?(?:应急演练|容灾演练|灾备切换|例行巡检|现场巡检|远程巡检|线上巡检|安全巡检|演练|巡检|复测|复查|维护|培训))`)
	crossPromisedDocRe  = regexp.MustCompile(`(?:详见|见另附|另附|参见|附见|配套提供|配套提交|附)\s*[《「]?([^《》「」，,。；;\r\n]{2,40})[》」]?`)
	crossSeePartDocRe   = regexp.MustCompile(`见\s*[《「]?((?:下册|下篇|下部|附件|附表)[^《》「」，,。；;\r\n]{0,36})[》」]?`)
	crossSplitPartRe    = regexp.MustCompile(`(?i)(?:[-_ 　]*[（(]?(?:上册|下册|中册|上篇|下篇|上部|下部|上|下|续|正本|副本|附件|附表|第[0-9一二三四五六七八九十]+部分|part\s*[0-9]+|vol\.?\s*[0-9]+)[）)]?)$`)
	crossSplitPart1Re   = regexp.MustCompile(`(?i)(?:上册|上篇|上部|第一部分|第1部分|part\s*1\b|vol\.?\s*1\b|[（(_\-]上[）)]?$|上$)`)
	crossSplitPart2Re   = regexp.MustCompile(`(?i)(?:下册|下篇|下部|第二部分|第2部分|part\s*2\b|vol\.?\s*2\b|[（(_\-](?:下|续)[）)]?$|(?:下|续)$)`)
	crossSplitPart3Re   = regexp.MustCompile(`(?i)(?:中册|中篇|第三部分|第3部分|part\s*3\b|vol\.?\s*3\b)`)
	checkboxPrefixRe    = regexp.MustCompile(`(☑|☒|✓|✔|√|■|●|☐|□|○|\[[xX✓√\s]?\]|[（(][✓√xX][）)])\s*([^\s☑☒✓✔√■●☐□○\[\]|;；,，。:：]{1,20})`)
	checkboxSuffixRe    = regexp.MustCompile(`([^\s☑☒✓✔√■●☐□○\[\]|;；,，。:：]{2,16})\s*(☑|☒|✓|✔|√|☐|□|○|\[[xX✓√\s]?\]|[（(][✓√xX\s][）)])`)
)

func inferCrossKind(text string, roleMask uint32) string {
	switch {
	case containsAny(text, "应急演练", "演练", "灾备切换", "容灾演练"):
		return "drill"
	case containsAny(text, "复查", "复测", "整改复验", "回归测试"):
		return "retest"
	case containsAny(text, "巡检", "例行检查"):
		return "inspection"
	case containsAny(text, "培训", "宣贯"):
		return "training"
	case containsAny(text, "会议", "纪要", "评审会"):
		return "meeting"
	case containsAny(text, "维护", "维保", "运维"):
		return "maintenance"
	case containsAny(text, "评价表", "评分表", "考核表", "签收单"):
		return "evaluation"
	case containsAny(text, "附件", "附表", "清单", "台账"):
		return "attachment"
	}
	switch {
	case roleMask&roleDrillLog != 0:
		return "drill"
	case roleMask&roleRetest != 0:
		return "retest"
	case roleMask&roleForm != 0:
		return "evaluation"
	case roleMask&roleTraining != 0:
		return "training"
	case roleMask&roleMeeting != 0:
		return "meeting"
	case roleMask&roleReport != 0:
		return "report"
	}
	return "general"
}

func extractTicketOrAttachmentID(text string) string {
	if !containsAny(text, "工单", "编号", "单号", "附件", "附表") {
		return ""
	}
	if m := crossTicketRe.FindStringSubmatch(text); m != nil {
		return normalizeEntityKey(m[1])
	}
	if m := crossAttachmentNoRe.FindStringSubmatch(text); m != nil {
		return normalizeEntityKey("附件" + m[1])
	}
	return ""
}

func extractCrossEntity(text string) string {
	if strings.ContainsAny(text, "-_") {
		if m := crossEntityCodeRe.FindStringSubmatch(text); m != nil {
			if k := normalizeEntityKey(m[1]); k != "" {
				return k
			}
		}
	}
	// Check labelled entity fields first.
	if strings.ContainsAny(text, "：:") && containsAny(text, "对象", "系统", "设备", "集群", "节点", "库", "主机", "资产") {
		for _, seg := range strings.FieldsFunc(text, func(r rune) bool { return strings.ContainsRune("|，,；;。\t", r) }) {
			seg = strings.TrimSpace(seg)
			if idx := strings.IndexAny(seg, "：:"); idx > 0 {
				label := strings.TrimSpace(seg[:idx])
				val := strings.TrimSpace(seg[idx+1:])
				if containsAny(label, "对象", "系统", "设备", "集群", "节点", "库", "主机", "资产") && !containsAny(label, "日期", "时间", "次数", "项数") {
					if k := normalizeEntityKey(val); k != "" {
						return k
					}
				}
			}
		}
	}
	if containsAny(text, "已", "应", "须", "需", "演练", "巡检", "复测", "复查", "维护", "培训") {
		if m := crossClaimEntityRe.FindStringSubmatch(text); m != nil {
			candidate := strings.TrimSpace(m[1])
			// Strip leading period/quarter prefixes like "2026年Q1" or "本期" or "本月".
			candidate = stripLeadingTemporalPrefix(candidate)
			candidate = strings.TrimRight(candidate, "已应须需未")
			if k := normalizeEntityKey(candidate); k != "" && !has([]string{"本期", "本月", "本年", "本次", "年度", "季度", "全部", "所有", "各项", "相关", "应急", "现场", "例行", "系统", "乙方", "甲方", "服务方", "供应商", "承包方", "承建方", "项目组", "运维方", "维保方", "双方"}, k) {
				return k
			}
		}
	}
	return ""
}

func stripLeadingTemporalPrefix(s string) string {
	s = strings.TrimSpace(s)
	// Strip leading date/quarter/year prefix if attached to entity name.
	prefixes := []string{"本期", "本月", "本季度", "本年度", "今年", "本次", "实际", "现场", "第一季度", "第二季度", "第三季度", "第四季度", "上半年", "下半年"}
	for {
		trimmed := s
		for _, p := range prefixes {
			trimmed = strings.TrimPrefix(trimmed, p)
		}
		// Strip leading YYYY年 / Q1-Q4 / MM月 / YYYY-MM-DD
		if len(trimmed) >= 4 && trimmed[0] == '2' && trimmed[1] == '0' && trimmed[2] >= '0' && trimmed[2] <= '9' && trimmed[3] >= '0' && trimmed[3] <= '9' {
			i := 4
			for i < len(trimmed) {
				r := rune(trimmed[i])
				if unicode.IsDigit(r) || r == '-' || r == '/' || r == '.' || r == 'Q' || r == 'q' || r == ' ' {
					i++
					continue
				}
				if strings.HasPrefix(trimmed[i:], "年") || strings.HasPrefix(trimmed[i:], "月") || strings.HasPrefix(trimmed[i:], "日") || strings.HasPrefix(trimmed[i:], "度") {
					i += len("年")
					continue
				}
				break
			}
			trimmed = strings.TrimSpace(trimmed[i:])
		}
		if trimmed == s {
			break
		}
		s = trimmed
	}
	return s
}

func detectSplitPartTag(raw string) string {
	s := strings.TrimSpace(raw)
	ext := strings.ToLower(filepath.Ext(s))
	if has([]string{".pdf", ".doc", ".docx", ".xls", ".xlsx", ".ppt", ".pptx", ".txt", ".html"}, ext) {
		s = strings.TrimSuffix(s, filepath.Ext(s))
	}
	s = strings.Trim(s, "《》「」『』")
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	switch {
	case crossSplitPart2Re.MatchString(s):
		return "part:2"
	case crossSplitPart1Re.MatchString(s):
		return "part:1"
	case crossSplitPart3Re.MatchString(s):
		return "part:3"
	default:
		return ""
	}
}

func normalizeDocTitle(raw string) string {
	s := strings.TrimSpace(raw)
	ext := strings.ToLower(filepath.Ext(s))
	if has([]string{".pdf", ".doc", ".docx", ".xls", ".xlsx", ".ppt", ".pptx", ".txt", ".html"}, ext) {
		s = strings.TrimSuffix(s, filepath.Ext(s))
	}
	s = strings.Trim(s, "《》「」『』()（）[]【】")
	s = crossSplitPartRe.ReplaceAllString(s, "")
	s = strings.TrimSpace(s)
	return s
}

func titleTokenSet(title string) map[string]struct{} {
	norm := normalizeDocTitle(title)
	if norm == "" {
		return nil
	}
	out := map[string]struct{}{}
	var han []rune
	var latin []rune
	flushHan := func() {
		if len(han) == 1 {
			out[string(han)] = struct{}{}
		} else {
			for i := 0; i+1 < len(han); i++ {
				out[string(han[i:i+2])] = struct{}{}
			}
		}
		han = han[:0]
	}
	flushLatin := func() {
		if len(latin) > 0 {
			out[strings.ToLower(string(latin))] = struct{}{}
			latin = latin[:0]
		}
	}
	for _, r := range norm {
		if unicode.Is(unicode.Han, r) {
			flushLatin()
			han = append(han, r)
		} else if unicode.IsLetter(r) || unicode.IsDigit(r) {
			flushHan()
			latin = append(latin, r)
		} else {
			flushHan()
			flushLatin()
		}
	}
	flushHan()
	flushLatin()
	return out
}

func titleJaccard(a, b string) float64 {
	sa, sb := titleTokenSet(a), titleTokenSet(b)
	if len(sa) == 0 || len(sb) == 0 {
		return 0
	}
	inter := 0
	for k := range sa {
		if _, ok := sb[k]; ok {
			inter++
		}
	}
	union := len(sa) + len(sb) - inter
	if union == 0 {
		return 0
	}
	return float64(inter) / float64(union)
}

type parsedCheckboxOption struct {
	checked bool
	label   string
}

func isCheckboxLegendLine(text string) bool {
	if !containsAny(text, "图例", "勾选说明", "符号说明", "填写说明", "标注说明", "注：", "注:", "说明：", "说明:") {
		return false
	}
	if containsAny(text, "表示", "代表", "为已", "为未", "已勾选", "未勾选", "已选", "未选", "=") {
		return true
	}
	return false
}

func isCheckedMark(mark string) bool {
	m := strings.TrimSpace(mark)
	switch m {
	case "☑", "☒", "✓", "✔", "√", "■", "●":
		return true
	case "☐", "□", "○", "[]", "[ ]", "[　]", "()", "( )", "（）", "（　）":
		return false
	}
	return strings.ContainsAny(m, "xX✓✔√")
}

func parseCheckboxOptions(text string) []parsedCheckboxOption {
	if !strings.ContainsAny(text, "☑☒✓✔√■●☐□○[]") && !containsAny(text, "(✓)", "(√)", "（✓）", "（√）", "(x)", "(X)") {
		return nil
	}
	var out []parsedCheckboxOption
	if matches := checkboxPrefixRe.FindAllStringSubmatch(text, -1); len(matches) > 0 {
		for _, m := range matches {
			lbl := strings.TrimSpace(m[2])
			if lbl == "" {
				continue
			}
			out = append(out, parsedCheckboxOption{checked: isCheckedMark(m[1]), label: lbl})
		}
		if len(out) > 0 {
			return out
		}
	}
	if matches := checkboxSuffixRe.FindAllStringSubmatch(text, -1); len(matches) > 0 {
		for _, m := range matches {
			lbl := strings.TrimSpace(m[1])
			if lbl == "" {
				continue
			}
			out = append(out, parsedCheckboxOption{checked: isCheckedMark(m[2]), label: lbl})
		}
	}
	return out
}

func classifyPlainOutcome(text string) string {
	switch {
	case strings.Contains(text, unknownSelection) || containsAny(text, "[?]", "未识别", "无法识别", "复选框待核"):
		return "unknown"
	case containsAny(text, "部分完成", "部分已完成", "部分实施", "部分开展", "部分执行", "部分通过", "部分达标", "仅完成部分", "完成部分"):
		return "partial"
	case containsAny(text, "状态：未知", "状态:未知", "状态未知", "未知", "不详", "未明", "不明", "待确认", "待核实", "无法确认", "待查", "未填写", "空白", "N/A", "TBD"):
		return "unknown"
	case containsAny(text, "已取消", "取消", "未执行", "未实施", "未开展", "未举行", "未进行", "作废", "撤销"):
		return "cancelled"
	case containsAny(text, "演练失败", "复测不通过", "复查不合格", "不合格", "未通过", "不通过", "失败", "异常未恢复"):
		return "failed"
	case containsAny(text, "延期", "推迟", "暂缓", "待定", "待审批", "待执行", "待补测", "未完成", "待闭环", "未关闭", "计划中", "拟于"):
		return "pending"
	case containsAny(text, "复测通过", "复查合格", "复验通过", "已复测"):
		return "retested"
	case containsAny(text, "已完成", "已执行", "已开展", "已实施", "已演练", "已巡检", "已通过", "已闭环", "已关闭", "已修复", "合格", "正常", "无异常", "通过"):
		return "completed"
	default:
		// NEVER default unrecognized/ambiguous text to completed!
		return "unknown"
	}
}

func classifyProvidedOutcome(text string) string {
	if isCheckboxLegendLine(text) {
		return "unknown"
	}
	if strings.Contains(text, unknownSelection) || containsAny(text, "[?]", "未识别", "无法识别", "复选框待核") {
		return "unknown"
	}
	if opts := parseCheckboxOptions(text); len(opts) > 0 {
		var checkedOutcomes []string
		for _, opt := range opts {
			if !opt.checked {
				continue
			}
			checkedOutcomes = append(checkedOutcomes, classifyPlainOutcome(opt.label))
		}
		if len(checkedOutcomes) == 0 {
			// Empty/unchecked boxes (e.g. "□已完成 □已取消") -> never completed or cancelled!
			return "unknown"
		}
		first := checkedOutcomes[0]
		for _, o := range checkedOutcomes[1:] {
			if o != first {
				// Conflicting boxes checked simultaneously (e.g. "☑已完成 ☑已取消") -> ambiguous/unknown!
				return "unknown"
			}
		}
		return first
	}
	return classifyPlainOutcome(text)
}

func isSelfDocForwardRef(rawTarget string) bool {
	t := strings.TrimSpace(strings.Trim(rawTarget, "《》「」『』()（）[]【】"))
	return has([]string{"本文", "上文", "下文", "上述", "前述", "如下", "以下", "本表", "本页", "本节", "本章", "本条", "下表", "上表", "下图", "上图", "如上"}, t)
}

// extractFileObligationsAndProvided scans a file's units once to produce OpenRefs
// (claims/obligations/promised attachments/unresolved anomalies) and ProvidedRefs
// (actual execution/drill/evaluation/attachment evidence).
func extractFileObligationsAndProvided(file M, units []crossUnit, roleMask uint32, filePeriod crossPeriod) ([]obligationRef, []providedRef) {
	fileID := str(file, "id")
	fileName := str(file, "name")
	baseTitle := normalizeDocTitle(fileName)
	filePartTag := detectSplitPartTag(fileName)
	if filePartTag == "" {
		for i := 0; i < len(units) && i < 2; i++ {
			if t := detectSplitPartTag(strings.Split(strings.TrimSpace(units[i].Text), "\n")[0]); t != "" {
				filePartTag = t
				break
			}
		}
	}
	var opens []obligationRef
	var provs []providedRef

	isSummary := roleMask&roleSummary != 0
	isContract := roleMask&roleContract != 0
	isInventoryOnly := roleMask&roleInventory != 0 && (roleMask&(roleReport|roleDrillLog|roleForm|roleRetest|roleTraining|roleMeeting)) == 0

	openIdx := 0
	provIdx := 0
	seenProv := map[string]bool{}
	hasForwardRef := false
	hasSubstantiveLine := false

	for _, u := range units {
		text := strings.TrimSpace(u.Text)
		if text == "" {
			continue
		}
		if u.Contract {
			isContract = true
		}
		for _, line := range strings.Split(text, "\n") {
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			if isCheckboxLegendLine(line) {
				continue
			}

			// Fast trigger classification before invoking heavy extractors.
			hasPromisedCue := containsAny(line, "详见", "见另附", "另附", "参见", "附见", "配套提供", "配套提交", "见下册", "见下篇", "见下部", "见附件", "见附表")
			hasContractCue := (isContract || u.Contract) && containsAny(line, "应完成", "须完成", "需完成", "应当完成", "应提供", "须提交", "需提交", "应开展", "须开展")

			hasSummaryCue := false
			if isSummary || roleMask&roleApplication != 0 {
				if opts := parseCheckboxOptions(line); len(opts) > 0 {
					out := classifyProvidedOutcome(line)
					hasSummaryCue = out == "completed" || out == "retested"
				} else if containsAny(line, "已完成", "已开展", "已实施", "已执行", "已通过", "已闭环", "已整改", "已交付", "已提交", "已演练", "已巡检", "已复测", "已复查", "已维护", "已培训", "已切换", "已验收", "已检查", "已测试") &&
					!containsAny(line, "未完成", "未开展", "未实施", "未执行", "未演练", "未巡检", "未复测", "已取消", "取消", "部分完成", "部分已完成") {
					hasSummaryCue = true
				}
			}
			hasUnresolvedCue := containsAny(line, "未闭环", "未关闭", "未整改", "待整改", "遗留问题", "待复测", "待复查", "需后续跟进")

			canProvide := !(isContract || u.Contract || isInventoryOnly || isSummary)
			hasCheckboxCue := canProvide && (strings.ContainsAny(line, "☑☒☐□✓✔√") || strings.Contains(line, unknownSelection) || containsAny(line, "[x]", "[X]", "[ ]", "[?]"))
			hasUncertainSignal := canProvide && (hasCheckboxCue || containsAny(line, "未知", "部分完成", "部分已完成", "未识别", "无法识别", "不详", "待确认", "待核实"))
			hasNegativeSignal := canProvide && containsAny(line, "已取消", "取消", "未执行", "未实施", "未开展", "作废", "失败", "未通过", "不合格", "延期", "推迟", "暂缓", "未完成", "待补测", "待审批")
			hasPositiveSignal := canProvide && !hasNegativeSignal && containsAny(line, "已完成", "已执行", "已开展", "已实施", "已演练", "已巡检", "已通过", "已闭环", "已关闭", "已修复", "正常", "无异常", "复测通过", "复查合格", "合格")
			hasTicketCue := containsAny(line, "工单", "编号", "单号", "附件", "附表")
			hasEventCue := canProvide && containsAny(line, "演练", "巡检", "复测", "复查", "评价表")

			if !hasPromisedCue && !hasContractCue && !hasSummaryCue && !hasUnresolvedCue && !hasUncertainSignal && !hasNegativeSignal && !hasPositiveSignal && !hasTicketCue && !hasEventCue {
				continue
			}

			linePeriod := filePeriod
			if strings.Contains(line, "20") {
				if lp := extractCrossPeriod(line, u.Unit); lp.HasDate {
					linePeriod = lp
				}
			}
			kind := inferCrossKind(line, roleMask)
			ticket := ""
			if hasTicketCue {
				ticket = extractTicketOrAttachmentID(line)
			}
			entity := ""
			entityLoaded := false
			getEntity := func() string {
				if !entityLoaded {
					entityLoaded = true
					entity = extractCrossEntity(line)
				}
				return entity
			}

			// A. OpenRefs extraction:
			// 1. Promised attachments / split-report cross-references (forward-ref ONLY, NEVER a ProvidedRef!)
			if hasPromisedCue {
				m := crossPromisedDocRe.FindStringSubmatch(line)
				if m == nil {
					m = crossSeePartDocRe.FindStringSubmatch(line)
				}
				if m != nil && !isSelfDocForwardRef(m[1]) {
					openIdx++
					hasForwardRef = true
					rawTarget := strings.TrimSpace(m[1])
					targetPart := detectSplitPartTag(rawTarget)
					promisedTitle := normalizeDocTitle(rawTarget)
					if promisedTitle == "" && targetPart != "" {
						promisedTitle = baseTitle
					}
					refTicket := ticket
					if refTicket == "" {
						refTicket = extractTicketOrAttachmentID(rawTarget)
					}
					opens = append(opens, obligationRef{
						ID:         fmt.Sprintf("%s:O%d", fileID, openIdx),
						FileID:     fileID,
						FileName:   fileName,
						Unit:       u.Unit,
						Locator:    u.Locator,
						Quote:      line,
						RefType:    "promised_attachment",
						Kind:       inferCrossKind(rawTarget, roleMask),
						TicketID:   refTicket,
						Entity:     getEntity(),
						Title:      promisedTitle,
						TargetPart: targetPart,
						Period:     linePeriod,
						Outcome:    "promised",
					})
					// Forward-reference line is strictly an OpenRef, NEVER a ProvidedRef!
					continue
				}
			}

			// 2. Contract obligations
			if hasContractCue {
				openIdx++
				opens = append(opens, obligationRef{
					ID:       fmt.Sprintf("%s:O%d", fileID, openIdx),
					FileID:   fileID,
					FileName: fileName,
					Unit:     u.Unit,
					Locator:  u.Locator,
					Quote:    line,
					RefType:  "contract_obligation",
					Kind:     kind,
					TicketID: ticket,
					Entity:   getEntity(),
					Title:    baseTitle,
					Period:   linePeriod,
					Outcome:  "required",
				})
				continue
			}

			// 3. Summary claims (positive claims in summary/application docs)
			if hasSummaryCue {
				openIdx++
				ent := getEntity()
				title := baseTitle
				if ent != "" {
					title = ent + " " + kind
				}
				opens = append(opens, obligationRef{
					ID:       fmt.Sprintf("%s:O%d", fileID, openIdx),
					FileID:   fileID,
					FileName: fileName,
					Unit:     u.Unit,
					Locator:  u.Locator,
					Quote:    line,
					RefType:  "summary_claim",
					Kind:     kind,
					TicketID: ticket,
					Entity:   ent,
					Title:    title,
					Period:   linePeriod,
					Outcome:  "claimed_done",
				})
				continue
			}

			// 4. Unresolved anomalies
			if hasUnresolvedCue {
				openIdx++
				opens = append(opens, obligationRef{
					ID:       fmt.Sprintf("%s:O%d", fileID, openIdx),
					FileID:   fileID,
					FileName: fileName,
					Unit:     u.Unit,
					Locator:  u.Locator,
					Quote:    line,
					RefType:  "unresolved_anomaly",
					Kind:     kind,
					TicketID: ticket,
					Entity:   getEntity(),
					Title:    baseTitle,
					Period:   linePeriod,
					Outcome:  "open_anomaly",
				})
			}

			// B. ProvidedRefs extraction (delivery evidence rows — skip contracts, pure alias inventories, and bare title lines):
			if !canProvide {
				continue
			}
			if hasUncertainSignal || hasNegativeSignal || hasPositiveSignal || ticket != "" {
				ent := getEntity()
				outcome := classifyProvidedOutcome(line)
				hasSubstantiveLine = true
				// Deduplicate identical positive monitoring rows within the same file.
				if outcome == "completed" {
					pk := fmt.Sprintf("%s|%s|%s|%s|%d", kind, ticket, ent, outcome, linePeriod.From.Unix())
					if seenProv[pk] {
						continue
					}
					seenProv[pk] = true
				}
				provIdx++
				provs = append(provs, providedRef{
					ID:       fmt.Sprintf("%s:P%d", fileID, provIdx),
					FileID:   fileID,
					FileName: fileName,
					Unit:     u.Unit,
					Locator:  u.Locator,
					Quote:    line,
					Kind:     kind,
					TicketID: ticket,
					Entity:   ent,
					Title:    baseTitle,
					PartTag:  filePartTag,
					Period:   linePeriod,
					Outcome:  outcome,
				})
			}
		}
	}

	// File-level fallback ProvidedRef for delivery reports/attachments that have no
	// line-level signal (e.g., split report part 2 with data tables only).
	// NEVER emit a fallback ProvidedRef when the file only contains forward references (e.g. "详见下册")!
	if len(provs) == 0 && !hasForwardRef && !hasSubstantiveLine && !isContract && !isSummary && !isInventoryOnly && len(units) > 0 && baseTitle != "" {
		var first crossUnit
		for _, u := range units {
			if strings.TrimSpace(u.Text) != "" {
				first = u
				break
			}
		}
		if first.Unit > 0 {
			provs = append(provs, providedRef{
				ID:       fmt.Sprintf("%s:P0", fileID),
				FileID:   fileID,
				FileName: fileName,
				Unit:     first.Unit,
				Locator:  first.Locator,
				Quote:    truncateRunes(strings.TrimSpace(first.Text), 120),
				Kind:     inferCrossKind(fileName, roleMask),
				TicketID: extractTicketOrAttachmentID(fileName),
				Entity:   extractCrossEntity(fileName),
				Title:    baseTitle,
				PartTag:  filePartTag,
				Period:   filePeriod,
				Outcome:  "completed",
			})
		}
	}

	return opens, provs
}

func kindsCompatible(a, b string) bool {
	if a == b {
		return true
	}
	if a == "" || b == "" || a == "general" || b == "general" {
		return true
	}
	if (a == "report" || a == "attachment") && (b == "inspection" || b == "maintenance" || b == "report" || b == "attachment" || b == "evaluation") {
		return true
	}
	if (b == "report" || b == "attachment") && (a == "inspection" || a == "maintenance" || a == "report" || a == "attachment" || a == "evaluation") {
		return true
	}
	if (a == "inspection" && b == "evaluation") || (a == "evaluation" && b == "inspection") {
		return true
	}
	return false
}

func periodsCompatibleForMatch(a, b crossPeriod) bool {
	if !a.HasDate || !b.HasDate {
		return true
	}
	return periodsWithinDays(a, b, 7)
}

func buildBridgeChain(src crossUnitRef, hops []aliasEdge, dst *crossUnitRef) []crossUnitRef {
	chain := []crossUnitRef{src}
	for _, h := range hops {
		chain = append(chain, crossUnitRef{
			FileID:   h.FileID,
			FileName: h.FileName,
			Unit:     h.Unit,
			Locator:  h.Locator,
			Quote:    h.Quote,
		})
	}
	if dst != nil {
		chain = append(chain, *dst)
	}
	return chain
}

func checkOutcomePolarity(openOutcome, provOutcome string) (bridgeKind, verdict string, manual, blocksPass bool, reason string) {
	switch openOutcome {
	case "claimed_done":
		switch provOutcome {
		case "cancelled", "failed", "pending":
			return "conflict_bridge", "fail", true, true, fmt.Sprintf("汇总/声称已完成，但关联交付物记录状态为 %s。", provOutcome)
		case "partial", "unknown":
			return "ambiguous_match", "doubt", true, true, fmt.Sprintf("汇总/声称已完成，但关联交付物记录状态为 %s（未完整确认或勾选未明确），需人工核实。", provOutcome)
		default:
			return "matched_fulfillment", "pass", false, false, "汇总声称与交付物执行记录一致。"
		}
	case "required":
		switch provOutcome {
		case "cancelled", "failed":
			return "conflict_bridge", "fail", true, true, fmt.Sprintf("合同/义务要求完成，但关联交付物记录状态为 %s。", provOutcome)
		case "pending", "partial", "unknown":
			return "ambiguous_match", "doubt", true, true, fmt.Sprintf("合同/义务要求完成，但关联交付物仍处于 %s 状态，需人工核实。", provOutcome)
		default:
			return "matched_fulfillment", "pass", false, false, "义务项与交付物记录匹配。"
		}
	case "promised":
		switch provOutcome {
		case "cancelled", "failed":
			return "conflict_bridge", "fail", true, true, fmt.Sprintf("引用附件/分册状态为 %s。", provOutcome)
		case "pending", "partial", "unknown":
			return "ambiguous_match", "doubt", true, true, fmt.Sprintf("引用附件/分册状态为 %s，需人工核实。", provOutcome)
		default:
			return "matched_fulfillment", "pass", false, false, "跨文件附件/分册引用已匹配。"
		}
	case "open_anomaly":
		switch provOutcome {
		case "retested", "completed":
			return "matched_fulfillment", "pass", false, false, "未结异常已有对应整改/复测闭环记录。"
		case "partial", "unknown":
			return "ambiguous_match", "doubt", true, true, fmt.Sprintf("未结异常的关联处置记录状态为 %s，需人工核实。", provOutcome)
		default:
			return "conflict_bridge", "fail", true, true, fmt.Sprintf("未结异常的关联处置记录状态仍为 %s。", provOutcome)
		}
	default:
		if provOutcome == "unknown" || provOutcome == "partial" {
			return "ambiguous_match", "doubt", true, true, fmt.Sprintf("跨文件关联记录状态为 %s，需人工核实。", provOutcome)
		}
		return "matched_fulfillment", "pass", false, false, "跨文件记录已匹配。"
	}
}

func periodDayGap(a, b crossPeriod) int {
	if !a.HasDate || !b.HasDate {
		return 0
	}
	if periodsOverlap(a, b) {
		return 0
	}
	if a.To.Before(b.From) {
		return int(b.From.Sub(a.To).Hours() / 24)
	}
	return int(a.From.Sub(b.To).Hours() / 24)
}

// matchObligations executes strict 1-to-1 tiered weighted cross-file bipartite
// matching (FileA != FileB) with aliasGraph expansion, BOTH claim-period and
// event-date alias validity verification, outcome polarity checking, tie
// escalation (never arbitrary tie-break), and fallback unmatched-set collection.
func matchObligations(profiles []fileFactProfile, graph *aliasGraph, extraOpen []obligationRef, extraProvided []providedRef) obligationMatchResult {
	var opens []obligationRef
	var provs []providedRef
	for _, p := range profiles {
		opens = append(opens, p.OpenRefs...)
		provs = append(provs, p.ProvidedRefs...)
	}
	opens = append(opens, extraOpen...)
	provs = append(provs, extraProvided...)

	// Deterministic ordering of inputs.
	sort.Slice(opens, func(i, j int) bool {
		if opens[i].FileID != opens[j].FileID {
			return opens[i].FileID < opens[j].FileID
		}
		if opens[i].Unit != opens[j].Unit {
			return opens[i].Unit < opens[j].Unit
		}
		return opens[i].ID < opens[j].ID
	})
	sort.Slice(provs, func(i, j int) bool {
		if provs[i].FileID != provs[j].FileID {
			return provs[i].FileID < provs[j].FileID
		}
		if provs[i].Unit != provs[j].Unit {
			return provs[i].Unit < provs[j].Unit
		}
		return provs[i].ID < provs[j].ID
	})

	type candidateEdge struct {
		provIdx int
		prov    providedRef
		tier    int
		score   int
		dayGap  int
		hops    []aliasEdge
	}

	// Precompute title token sets once per unique title for fast Tier-3 Jaccard.
	titleTokensCache := map[string]map[string]struct{}{}
	getTitleTokens := func(t string) map[string]struct{} {
		if t == "" {
			return nil
		}
		if s, ok := titleTokensCache[t]; ok {
			return s
		}
		s := titleTokenSet(t)
		titleTokensCache[t] = s
		return s
	}
	fastTitleJaccard := func(a, b string) float64 {
		sa, sb := getTitleTokens(a), getTitleTokens(b)
		if len(sa) == 0 || len(sb) == 0 {
			return 0
		}
		if len(sa) > len(sb) {
			sa, sb = sb, sa
		}
		inter := 0
		for k := range sa {
			if _, ok := sb[k]; ok {
				inter++
			}
		}
		union := len(sa) + len(sb) - inter
		if union == 0 {
			return 0
		}
		return float64(inter) / float64(union)
	}

	res := obligationMatchResult{}
	matchedProvidedGlobal := map[string]bool{}
	mandatory := map[string]crossUnitRef{}
	addMandatory := func(ref crossUnitRef) {
		if ref.FileID == "" || ref.Unit <= 0 {
			return
		}
		k := fmt.Sprintf("%s#%d", ref.FileID, ref.Unit)
		if _, exists := mandatory[k]; !exists {
			mandatory[k] = ref
		}
	}

	// Partition opens into two strict 1-to-1 matching pools:
	// - contract_obligation pool (contract clauses each require a distinct execution record)
	// - delivery open pool (summary claims / promised attachments / unresolved anomalies each require a distinct execution record)
	var contractOpens []obligationRef
	var deliveryOpens []obligationRef
	for _, o := range opens {
		if o.RefType == "contract_obligation" {
			contractOpens = append(contractOpens, o)
		} else {
			deliveryOpens = append(deliveryOpens, o)
		}
	}

	runPool := func(poolOpens []obligationRef) {
		if len(poolOpens) == 0 {
			return
		}
		type openState struct {
			open         obligationRef
			srcRef       crossUnitRef
			cands        []candidateEdge
			expiredCands []candidateEdge
			aliasIssue   *aliasResolution
			resolved     bool
		}
		states := make([]openState, len(poolOpens))

		for oi, open := range poolOpens {
			srcRef := crossUnitRef{FileID: open.FileID, FileName: open.FileName, Unit: open.Unit, Locator: open.Locator, Quote: open.Quote}
			st := openState{open: open, srcRef: srcRef}

			// Resolve aliases on open.Entity and open.TicketID against open.Period.
			candidateEntities := map[string][]aliasEdge{}
			expiredEntities := map[string][]aliasEdge{}
			var aliasIssue *aliasResolution

			if open.Entity != "" {
				entNorm := normalizeEntityKey(open.Entity)
				if entNorm != "" {
					candidateEntities[entNorm] = nil
					if graph != nil {
						ar := graph.resolve(entNorm, open.Period, defaultAliasMaxHops)
						switch ar.Status {
						case "valid_bridge":
							for _, path := range ar.Paths {
								if len(path) > 0 {
									candidateEntities[path[len(path)-1].ToNorm] = path
								}
							}
							for _, path := range ar.PartialPaths {
								if len(path) > 0 {
									t := path[len(path)-1].ToNorm
									if _, ok := candidateEntities[t]; !ok {
										candidateEntities[t] = path
									}
								}
							}
							for _, path := range ar.ExpiredPaths {
								if len(path) > 0 {
									t := path[len(path)-1].ToNorm
									if _, ok := expiredEntities[t]; !ok {
										expiredEntities[t] = path
									}
								}
							}
						case "ambiguous_alias":
							arCopy := ar
							aliasIssue = &arCopy
						case "expired_alias_ambiguity":
							arCopy := ar
							aliasIssue = &arCopy
							for _, path := range ar.PartialPaths {
								if len(path) > 0 {
									candidateEntities[path[len(path)-1].ToNorm] = path
								}
							}
							for _, path := range ar.ExpiredPaths {
								if len(path) > 0 {
									t := path[len(path)-1].ToNorm
									if _, ok := expiredEntities[t]; !ok {
										expiredEntities[t] = path
									}
								}
							}
						}
					}
				}
			}

			candidateTickets := map[string][]aliasEdge{}
			expiredTickets := map[string][]aliasEdge{}
			if open.TicketID != "" {
				tNorm := normalizeEntityKey(open.TicketID)
				if tNorm != "" {
					candidateTickets[tNorm] = nil
					if graph != nil {
						ar := graph.resolve(tNorm, open.Period, defaultAliasMaxHops)
						switch ar.Status {
						case "valid_bridge":
							for _, path := range ar.Paths {
								if len(path) > 0 {
									candidateTickets[path[len(path)-1].ToNorm] = path
								}
							}
							for _, path := range ar.PartialPaths {
								if len(path) > 0 {
									t := path[len(path)-1].ToNorm
									if _, ok := candidateTickets[t]; !ok {
										candidateTickets[t] = path
									}
								}
							}
						case "ambiguous_alias":
							if aliasIssue == nil {
								arCopy := ar
								aliasIssue = &arCopy
							}
						case "expired_alias_ambiguity":
							if aliasIssue == nil {
								arCopy := ar
								aliasIssue = &arCopy
							}
							for _, path := range ar.PartialPaths {
								if len(path) > 0 {
									candidateTickets[path[len(path)-1].ToNorm] = path
								}
							}
							for _, path := range ar.ExpiredPaths {
								if len(path) > 0 {
									expiredTickets[path[len(path)-1].ToNorm] = path
								}
							}
						}
					}
				}
			}

			st.aliasIssue = aliasIssue

			// Conflicting active overlapping aliases immediately escalate to ambiguous_alias.
			if aliasIssue != nil && aliasIssue.Status == "ambiguous_alias" {
				var hops []aliasEdge
				for _, p := range aliasIssue.Paths {
					hops = append(hops, p...)
				}
				hops = dedupAliasEdges(hops)
				b := crossBridge{
					Kind:                 "ambiguous_alias",
					Tier:                 0,
					Score:                0,
					Verdict:              "doubt",
					Source:               srcRef,
					Hops:                 hops,
					Chain:                buildBridgeChain(srcRef, hops, nil),
					Reason:               aliasIssue.Reason,
					ManualReviewRequired: true,
					BlocksSilentPass:     true,
				}
				res.AmbiguousBridges = append(res.AmbiguousBridges, b)
				for _, u := range b.Chain {
					addMandatory(u)
				}
				st.resolved = true
				states[oi] = st
				continue
			}

			// Score all cross-file provided candidates (FileA != FileB).
			for pi, prov := range provs {
				if prov.FileID == open.FileID {
					continue
				}
				bestTier, bestScore := 0, 0
				var bestHops []aliasEdge
				var expiredHops []aliasEdge

				// Tier 1 (100): Exact or alias-expanded TicketID / AttachmentNo / RecordID.
				if prov.TicketID != "" && (len(candidateTickets) > 0 || len(expiredTickets) > 0) {
					pt := normalizeEntityKey(prov.TicketID)
					if hops, ok := candidateTickets[pt]; ok {
						if len(hops) == 0 || pathValidForBridge(hops, open.Period, prov.Period) {
							bestTier, bestScore, bestHops = 1, 100, hops
						} else if len(expiredHops) == 0 {
							expiredHops = hops
						}
					} else if hops, ok := expiredTickets[pt]; ok && len(expiredHops) == 0 {
						expiredHops = hops
					}
				}

				// Tier 2 (80): Alias-expanded Entity + Period(±7d/overlap) + compatible Kind.
				if bestScore < 80 && prov.Entity != "" && (len(candidateEntities) > 0 || len(expiredEntities) > 0) {
					pe := normalizeEntityKey(prov.Entity)
					if hops, ok := candidateEntities[pe]; ok && kindsCompatible(open.Kind, prov.Kind) && periodsCompatibleForMatch(open.Period, prov.Period) {
						if len(hops) == 0 || pathValidForBridge(hops, open.Period, prov.Period) {
							bestTier, bestScore, bestHops = 2, 80, hops
						} else if len(expiredHops) == 0 {
							expiredHops = hops
						}
					} else if hops, ok := expiredEntities[pe]; ok && kindsCompatible(open.Kind, prov.Kind) && len(expiredHops) == 0 {
						expiredHops = hops
					}
				}

				// Tier 3 (55): Normalized Title Jaccard >= 0.5 + Period (catches split reports WITHOUT ticket IDs).
				// Split-part guard: if open asks for "下册" (TargetPart="part:2"), prov MUST carry matching PartTag!
				if bestScore < 55 && open.Title != "" && prov.Title != "" && periodsCompatibleForMatch(open.Period, prov.Period) {
					partOK := open.TargetPart == "" || prov.PartTag == open.TargetPart
					if partOK && fastTitleJaccard(open.Title, prov.Title) >= 0.50 {
						bestTier, bestScore, bestHops = 3, 55, nil
					}
				}

				if bestScore > 0 {
					st.cands = append(st.cands, candidateEdge{
						provIdx: pi,
						prov:    prov,
						tier:    bestTier,
						score:   bestScore,
						dayGap:  periodDayGap(open.Period, prov.Period),
						hops:    bestHops,
					})
				} else if len(expiredHops) > 0 {
					st.expiredCands = append(st.expiredCands, candidateEdge{
						provIdx: pi,
						prov:    prov,
						tier:    0,
						score:   0,
						dayGap:  periodDayGap(open.Period, prov.Period),
						hops:    expiredHops,
					})
				}
			}

			states[oi] = st
		}

		// Strict 1-to-1 tiered matching across this pool (Tier 1 -> Tier 2 -> Tier 3).
		poolUsedProv := make([]bool, len(provs))

		for _, targetTier := range []int{1, 2, 3} {
			// Build available candidate list for each unresolved open at this tier.
			tierCands := make(map[int][]candidateEdge)
			provTouchingOpens := make(map[int]int) // provIdx -> number of unresolved opens that can match it at top weight
			openTopEdges := make(map[int][]candidateEdge)

			for oi := range states {
				if states[oi].resolved {
					continue
				}
				var list []candidateEdge
				for _, c := range states[oi].cands {
					if c.tier != targetTier || poolUsedProv[c.provIdx] {
						continue
					}
					list = append(list, c)
				}
				if len(list) == 0 {
					continue
				}
				sort.Slice(list, func(i, j int) bool {
					if list[i].score != list[j].score {
						return list[i].score > list[j].score
					}
					if list[i].dayGap != list[j].dayGap {
						return list[i].dayGap < list[j].dayGap
					}
					if list[i].prov.FileID != list[j].prov.FileID {
						return list[i].prov.FileID < list[j].prov.FileID
					}
					if list[i].prov.Unit != list[j].prov.Unit {
						return list[i].prov.Unit < list[j].prov.Unit
					}
					return list[i].prov.ID < list[j].prov.ID
				})
				// Collapse duplicate identical-file/period/outcome lines into one supply candidate.
				var collapsed []candidateEdge
				seenSame := map[string]bool{}
				for _, c := range list {
					k := fmt.Sprintf("%s|%s|%d|%d", c.prov.FileID, c.prov.Outcome, c.prov.Period.From.Unix(), c.prov.Period.To.Unix())
					if seenSame[k] {
						continue
					}
					seenSame[k] = true
					collapsed = append(collapsed, c)
				}
				tierCands[oi] = collapsed

				topScore, topGap := collapsed[0].score, collapsed[0].dayGap
				var top []candidateEdge
				for _, c := range collapsed {
					if c.score == topScore && c.dayGap == topGap {
						top = append(top, c)
						provTouchingOpens[c.provIdx]++
					}
				}
				openTopEdges[oi] = top
			}

			// 1. Escalate genuinely ambiguous ties (1 open with >=2 equal-score/equal-gap provs
			// where the number of competing opens touching those tied provs < len(tied)).
			for oi := range states {
				if states[oi].resolved {
					continue
				}
				top := openTopEdges[oi]
				if len(top) < 2 {
					continue
				}
				// Count distinct unresolved opens whose top edges overlap this tied prov set.
				tiedProvSet := map[int]bool{}
				for _, c := range top {
					tiedProvSet[c.provIdx] = true
				}
				competingOpens := 0
				for oj, oTop := range openTopEdges {
					if states[oj].resolved {
						continue
					}
					for _, c := range oTop {
						if tiedProvSet[c.provIdx] {
							competingOpens++
							break
						}
					}
				}
				if competingOpens < len(top) {
					var candRefs []crossUnitRef
					chain := []crossUnitRef{states[oi].srcRef}
					for _, c := range top {
						ref := crossUnitRef{FileID: c.prov.FileID, FileName: c.prov.FileName, Unit: c.prov.Unit, Locator: c.prov.Locator, Quote: c.prov.Quote}
						candRefs = append(candRefs, ref)
						for _, h := range c.hops {
							chain = append(chain, crossUnitRef{FileID: h.FileID, FileName: h.FileName, Unit: h.Unit, Locator: h.Locator, Quote: h.Quote})
						}
						chain = append(chain, ref)
						poolUsedProv[c.provIdx] = true
						matchedProvidedGlobal[c.prov.ID] = true
					}
					b := crossBridge{
						Kind:                 "ambiguous_match",
						Tier:                 top[0].tier,
						Score:                top[0].score,
						Verdict:              "doubt",
						Source:               states[oi].srcRef,
						Hops:                 top[0].hops,
						Candidates:           candRefs,
						Chain:                dedupCrossUnitRefs(chain),
						Reason:               fmt.Sprintf("存在 %d 条同分候选交付记录（Tier %d / %d 分），无法唯一对应，需人工核实。", len(top), top[0].tier, top[0].score),
						ManualReviewRequired: true,
						BlocksSilentPass:     true,
					}
					res.AmbiguousBridges = append(res.AmbiguousBridges, b)
					for _, u := range b.Chain {
						addMandatory(u)
					}
					states[oi].resolved = true
				}
			}

			// 2. Strict 1-to-1 augmenting-path bipartite matching on remaining unresolved opens in this tier.
			// Edges are already sorted by best (score desc, dayGap asc, deterministic IDs), so Kuhn's
			// augmenting-path matching assigns strictly at most 1 open per provided record.
			matchProvToOpen := map[int]int{} // provIdx -> openIdx
			matchOpenToEdge := map[int]candidateEdge{}

			var augment func(oi int, visitedProv map[int]bool) bool
			augment = func(oi int, visitedProv map[int]bool) bool {
				for _, c := range tierCands[oi] {
					if poolUsedProv[c.provIdx] || visitedProv[c.provIdx] {
						continue
					}
					visitedProv[c.provIdx] = true
					prevOpen, taken := matchProvToOpen[c.provIdx]
					if !taken || augment(prevOpen, visitedProv) {
						matchProvToOpen[c.provIdx] = oi
						matchOpenToEdge[oi] = c
						return true
					}
				}
				return false
			}

			// Process opens deterministically, preferring tighter date matches first (e.g. exact day gap 0 before gap > 0).
			var activeOpens []int
			for oi := range states {
				if !states[oi].resolved && len(tierCands[oi]) > 0 {
					activeOpens = append(activeOpens, oi)
				}
			}
			sort.Slice(activeOpens, func(i, j int) bool {
				ci := tierCands[activeOpens[i]][0]
				cj := tierCands[activeOpens[j]][0]
				if ci.score != cj.score {
					return ci.score > cj.score
				}
				if ci.dayGap != cj.dayGap {
					return ci.dayGap < cj.dayGap
				}
				return activeOpens[i] < activeOpens[j]
			})
			for _, oi := range activeOpens {
				visited := map[int]bool{}
				augment(oi, visited)
			}

			// Emit bridges for all 1-to-1 matched pairs in deterministic open order.
			for oi := range states {
				win, ok := matchOpenToEdge[oi]
				if !ok {
					continue
				}
				poolUsedProv[win.provIdx] = true
				matchedProvidedGlobal[win.prov.ID] = true
				// Also mark duplicate lines in the exact same file+period+outcome as consumed so they don't spawn ghost matches.
				for pi, p := range provs {
					if !poolUsedProv[pi] && p.FileID == win.prov.FileID && p.Outcome == win.prov.Outcome &&
						p.Period.From.Equal(win.prov.Period.From) && p.Period.To.Equal(win.prov.Period.To) &&
						p.Entity == win.prov.Entity && p.TicketID == win.prov.TicketID {
						poolUsedProv[pi] = true
						matchedProvidedGlobal[p.ID] = true
					}
				}
				states[oi].resolved = true

				dstRef := crossUnitRef{FileID: win.prov.FileID, FileName: win.prov.FileName, Unit: win.prov.Unit, Locator: win.prov.Locator, Quote: win.prov.Quote}
				bKind, verdict, manual, blocksPass, reason := checkOutcomePolarity(states[oi].open.Outcome, win.prov.Outcome)
				b := crossBridge{
					Kind:                 bKind,
					Tier:                 win.tier,
					Score:                win.score,
					Verdict:              verdict,
					Source:               states[oi].srcRef,
					Hops:                 win.hops,
					Target:               &dstRef,
					Chain:                buildBridgeChain(states[oi].srcRef, win.hops, &dstRef),
					Reason:               reason,
					ManualReviewRequired: manual,
					BlocksSilentPass:     blocksPass,
				}
				switch bKind {
				case "conflict_bridge":
					res.Conflicts = append(res.Conflicts, b)
					for _, u := range b.Chain {
						addMandatory(u)
					}
				case "ambiguous_match":
					res.AmbiguousBridges = append(res.AmbiguousBridges, b)
					for _, u := range b.Chain {
						addMandatory(u)
					}
				default:
					res.Matches = append(res.Matches, b)
					// Multi-hop bridges carry provenance units verbatim for auditability.
					if len(win.hops) > 0 {
						for _, u := range b.Chain {
							addMandatory(u)
						}
					}
				}
			}
		}

		// Handle remaining unresolved opens: check expired/out-of-window alias bridges first, else UnmatchedOpen.
		for oi := range states {
			st := states[oi]
			if st.resolved {
				continue
			}
			if len(st.expiredCands) > 0 || (st.aliasIssue != nil && st.aliasIssue.Status == "expired_alias_ambiguity") {
				var expiredHops []aliasEdge
				var targetRef *crossUnitRef
				if len(st.expiredCands) > 0 {
					ec := st.expiredCands[0]
					expiredHops = ec.hops
					t := crossUnitRef{FileID: ec.prov.FileID, FileName: ec.prov.FileName, Unit: ec.prov.Unit, Locator: ec.prov.Locator, Quote: ec.prov.Quote}
					targetRef = &t
					matchedProvidedGlobal[ec.prov.ID] = true
				} else if st.aliasIssue != nil && len(st.aliasIssue.ExpiredPaths) > 0 {
					expiredHops = st.aliasIssue.ExpiredPaths[0]
				}
				reason := ""
				if st.aliasIssue != nil && st.aliasIssue.Reason != "" {
					reason = st.aliasIssue.Reason
				} else {
					reason = fmt.Sprintf("实体 %s 的映射有效期与实际事件日期不覆盖或存在边界歧义，需人工核实。", st.open.Entity)
				}
				b := crossBridge{
					Kind:                 "expired_alias_ambiguity",
					Tier:                 0,
					Score:                0,
					Verdict:              "doubt",
					Source:               st.srcRef,
					Hops:                 expiredHops,
					Target:               targetRef,
					Chain:                buildBridgeChain(st.srcRef, expiredHops, targetRef),
					Reason:               reason,
					ManualReviewRequired: true,
					BlocksSilentPass:     true,
				}
				res.AmbiguousBridges = append(res.AmbiguousBridges, b)
				for _, u := range b.Chain {
					addMandatory(u)
				}
				continue
			}

			res.UnmatchedOpen = append(res.UnmatchedOpen, st.open)
			addMandatory(st.srcRef)
		}
	}

	runPool(contractOpens)
	runPool(deliveryOpens)

	// Fallback collector: NEVER drop unmatched negative provided records (cancelled/failed/pending).
	for _, prov := range provs {
		if matchedProvidedGlobal[prov.ID] {
			continue
		}
		if prov.Outcome == "cancelled" || prov.Outcome == "failed" || prov.Outcome == "pending" {
			res.OrphanNegative = append(res.OrphanNegative, prov)
			addMandatory(crossUnitRef{FileID: prov.FileID, FileName: prov.FileName, Unit: prov.Unit, Locator: prov.Locator, Quote: prov.Quote})
		}
	}

	res.MandatoryUnits = sortedCrossUnitRefs(mandatory)
	return res
}

func dedupCrossUnitRefs(in []crossUnitRef) []crossUnitRef {
	seen := map[string]bool{}
	var out []crossUnitRef
	for _, u := range in {
		if u.FileID == "" || u.Unit <= 0 {
			continue
		}
		k := fmt.Sprintf("%s#%d", u.FileID, u.Unit)
		if !seen[k] {
			seen[k] = true
			out = append(out, u)
		}
	}
	return out
}

func sortedCrossUnitRefs(m map[string]crossUnitRef) []crossUnitRef {
	out := make([]crossUnitRef, 0, len(m))
	for _, v := range m {
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].FileID != out[j].FileID {
			return out[i].FileID < out[j].FileID
		}
		return out[i].Unit < out[j].Unit
	})
	return out
}

func truncateRunes(s string, maxRunes int) string {
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	return string(r[:maxRunes])
}
