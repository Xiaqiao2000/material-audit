package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math/bits"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Role bitmask constants for fast same-role / cross-role screening.
const (
	roleUnknown     uint32 = 0
	roleReport      uint32 = 1 << iota // 巡检报告/服务报告/维护报告/检测报告
	roleForm                           // 评价表/记录表/签到表/验收单
	roleSummary                        // 总结/汇总/月报/季报/半年报/年报
	roleInventory                      // 清单/台账/资产表/配置表/映射表
	roleDrillLog                       // 演练记录/应急演练/演练日志
	roleApplication                    // 验收申请
	roleMeeting                        // 会议纪要/审批单
	roleTraining                       // 培训记录/培训报告
	roleRetest                         // 复查/复测/整改报告
	roleContract                       // 合同/协议/补充协议
)

type crossUnit struct {
	Unit        int
	LocalIdx    int
	FileID      string
	FileName    string
	SegmentID   string
	Locator     string
	Text        string
	TableID     string
	TableHeader bool
	TableRow    int
	TableWidth  int
	Contract    bool
}

// CrossUnit is an exported alias for cross-file interface consistency.
type CrossUnit = crossUnit

type crossPeriod struct {
	From    time.Time `json:"from,omitempty"`
	To      time.Time `json:"to,omitempty"`
	HasDate bool      `json:"has_date"`
	Raw     string    `json:"raw,omitempty"`
	Unit    int       `json:"unit,omitempty"`
}

type crossIdentifier struct {
	Kind  string `json:"kind"` // record | work | ticket | attachment | subject | code
	Value string `json:"value"`
	Raw   string `json:"raw"`
	Unit  int    `json:"unit"`
	Quote string `json:"quote,omitempty"`
}

type crossClockEvent struct {
	Unit        int
	Locator     string
	Quote       string
	Inspection  time.Time
	Arrival     time.Time
	Departure   time.Time
	HasInspect  bool
	HasArrival  bool
	HasDepart   bool
	Remote      bool
	Mode        string // onsite | remote | ambiguous | unknown
	ModeUnit    int
	ModeLocator string
	ModeQuote   string
	Inverted    bool
	InversionBy string
}

type crossAnomaly struct {
	Unit    int
	Locator string
	Norm    string
	Quote   string
}

type fileFactProfile struct {
	FileID       string
	FileName     string
	FileRef      int
	SHA256       string
	NormTextHash string
	SemanticSig  string
	SimHash64    uint64
	Shingles     []uint64
	LayoutHash   string
	HeaderSig    []string
	UnitDigests  []string
	Units        []crossUnit
	RoleMask     uint32
	Period       crossPeriod
	Dates        []time.Time
	Subject      string
	Slot         string
	DaySlot      string
	IsRemote     bool
	Clocks       []crossClockEvent
	Anomalies    []crossAnomaly
	Identifiers  []crossIdentifier
	OpenRefs     []obligationRef
	ProvidedRefs []providedRef
	AliasDefs    []aliasEdge
}

type duplicatePair struct {
	FileA   string  `json:"file_a"`
	FileB   string  `json:"file_b"`
	Kind    string  `json:"kind"` // dup_exact_sha256 | dup_reformatted_copy | dup_near_copy
	Hamming int     `json:"hamming"`
	Jaccard float64 `json:"jaccard"`
}

type duplicateCluster struct {
	Kind           string          `json:"kind"`
	FileIDs        []string        `json:"file_ids"`
	Pairs          []duplicatePair `json:"pairs"`
	MandatoryUnits []crossUnitRef  `json:"mandatory_units,omitempty"`
}

type familyVariantRow struct {
	FileID       string            `json:"file_id"`
	FileName     string            `json:"file_name,omitempty"`
	Period       crossPeriod       `json:"period"`
	Subject      string            `json:"subject,omitempty"`
	Slot         string            `json:"slot,omitempty"`
	Identifiers  []crossIdentifier `json:"identifiers,omitempty"`
	VariantUnits []crossUnitRef    `json:"variant_units,omitempty"`
}

type familyOutlier struct {
	FileID   string        `json:"file_id"`
	Kind     string        `json:"kind"` // clock_inversion | frozen_anomaly | duplicate_period
	Reason   string        `json:"reason"`
	Unit     crossUnitRef  `json:"unit"`
	ModeUnit *crossUnitRef `json:"mode_unit,omitempty"`
}

type familyDiffMatrix struct {
	FamilyID                 string             `json:"family_id"`
	Classification           string             `json:"classification"` // normal_multi_period | family_duplicate_period | family_outlier
	ProtectedFromForgeryFlag bool               `json:"protected_from_forgery_flag"`
	FileIDs                  []string           `json:"file_ids"`
	SharedSkeletonUnits      int                `json:"shared_skeleton_units"`
	VariantRows              []familyVariantRow `json:"variant_rows"`
	ConflictPairs            [][2]string        `json:"conflict_pairs,omitempty"`
	Outliers                 []familyOutlier    `json:"outliers,omitempty"`
	MandatoryUnits           []crossUnitRef     `json:"mandatory_units,omitempty"`
}

type crossScreenResult struct {
	FileCount            int                   `json:"file_count"`
	TotalPairs           int                   `json:"total_pairs"`
	ComparedPairs        int                   `json:"compared_pairs"`
	DuplicateClusters    []duplicateCluster    `json:"duplicate_clusters"`
	Families             []familyDiffMatrix    `json:"families"`
	Obligations          obligationMatchResult `json:"obligations"`
	UnmatchedFiles       []string              `json:"unmatched_files"`
	MandatoryUnits       []crossUnitRef        `json:"mandatory_units"`
	BlocksSilentPass     bool                  `json:"blocks_silent_pass"`
	ManualReviewRequired bool                  `json:"manual_review_required"`
	Reasons              []string              `json:"reasons,omitempty"`
	Digest               string                `json:"digest"`
}

var (
	crossDateRangeRe       = regexp.MustCompile(`(20[0-9]{2}[-/.年][0-9]{1,2}[-/.月][0-9]{1,2}日?)\s*(?:至|到|~|～|—|–|-)\s*(20[0-9]{2}[-/.年][0-9]{1,2}[-/.月][0-9]{1,2}日?)`)
	crossQuarterRe         = regexp.MustCompile(`(20[0-9]{2})\s*年?\s*(?:第)?(?:Q([1-4])|([一二三四1-4])\s*季度)`)
	crossHalfYearRe        = regexp.MustCompile(`(20[0-9]{2})\s*年?\s*(上半年|下半年)`)
	crossYearMonthRe       = regexp.MustCompile(`(20[0-9]{2})\s*(?:年|[-/.])\s*(0?[1-9]|1[0-2])\s*月?(?:$|[^0-9日/-])`)
	crossYearOnlyRe        = regexp.MustCompile(`(20[0-9]{2})\s*年(?:度)?`)
	crossAnomalyKVRe       = regexp.MustCompile(`(?:异常详情|异常描述|问题详情|故障现象|隐患描述|异常事项|未结问题|扣分原因)\s*[：:]\s*([^\r\n|;；]+)`)
	crossRecordKVRe        = regexp.MustCompile(`(?:执行记录编号|执行单号|巡检记录编号|服务记录编号)\s*[：:]\s*([A-Za-z0-9._-]+)`)
	crossWorkKVRe          = regexp.MustCompile(`(?:巡检|服务)?工单(?:编号|号|ID)\s*[：:]\s*([A-Za-z0-9._-]+)`)
	crossSubjectKVRe       = regexp.MustCompile(`(?:巡检对象(?:编号|ID)?|服务对象(?:编号|ID)?|设备(?:编号|ID)|巡检集群编号)\s*[：:]\s*([A-Za-z0-9._\-\p{Han}]+)`)
	crossHeaderLineRe      = regexp.MustCompile(`^(?:第[一二三四五六七八九十0-9]+[章节部分条]|[0-9]+(?:\.[0-9]+)*[\s、.])`)
	crossAMTokenRe         = regexp.MustCompile(`(?i)(?:^|[^A-Za-z])AM(?:$|[^A-Za-z])`)
	crossPMTokenRe         = regexp.MustCompile(`(?i)(?:^|[^A-Za-z])PM(?:$|[^A-Za-z])`)
	crossModeKVRe          = regexp.MustCompile(`(?:巡检方式|服务方式|维护方式|执行方式|检查方式|作业方式|运维方式|巡检形式|服务形式)\s*(?:[：:]\s*([^\r\n|;；。]+)|\|\s*([^\r\n|;；。]+))`)
	crossCheckedRemoteRe   = regexp.MustCompile(`[☑☒✓✔√■●]\s*(?:远程|线上|在线|非现场|电话|视频|云端)(?:巡检|维护|服务)?`)
	crossCheckedOnsiteRe   = regexp.MustCompile(`[☑☒✓✔√■●]\s*(?:现场|驻场|实地|上门|线下)(?:人工)?(?:巡检|维护|服务)?`)
	crossUncheckedRemoteRe = regexp.MustCompile(`[☐□○◯]\s*(?:远程|线上|在线|非现场|电话|视频|云端)(?:巡检|维护|服务)?`)
	crossUncheckedOnsiteRe = regexp.MustCompile(`[☐□○◯]\s*(?:现场|驻场|实地|上门|线下)(?:人工)?(?:巡检|维护|服务)?`)
	crossVisitHeaderLineRe = regexp.MustCompile(`^(?:(?:附件|附表)\s*[一二三四五六七八九十0-9]*[、.：:\s]*)?(?:第\s*[一二三四五六七八九十0-9]+\s*(?:次|期)\s*)?(?:现场|远程|线上|例行|月度|季度|年度)?(?:巡检|维护|运维)(?:服务)?(?:记录|评价|签到|工单)?(?:评价|记录|服务)?(?:表|单|记录)$`)
	crossVisitOrdinalRe    = regexp.MustCompile(`^第\s*[一二三四五六七八九十0-9]+\s*(?:次|期)\s*(?:现场|远程|线上|例行)?巡检$`)
)

func crossUnitsFromPassages(passages []passage) map[string][]crossUnit {
	out := map[string][]crossUnit{}
	for i, p := range passages {
		fid := str(p.file, "id")
		meta := object(p.seg["locator_meta"])
		tbl := object(meta["table"])
		out[fid] = append(out[fid], crossUnit{
			Unit:        i + 1,
			LocalIdx:    len(out[fid]) + 1,
			FileID:      fid,
			FileName:    str(p.file, "name"),
			SegmentID:   str(p.seg, "id"),
			Locator:     str(p.seg, "locator_label"),
			Text:        p.text,
			TableID:     readingTableID(p),
			TableHeader: flag(p.seg, "_table_header"),
			TableRow:    num(tbl, "row", 0),
			TableWidth:  num(tbl, "width", 0),
			Contract:    p.contract,
		})
	}
	return out
}

func crossUnitsFromIndex(idx *evidenceIndex) map[string][]crossUnit {
	out := map[string][]crossUnit{}
	if idx == nil {
		return out
	}
	for i, u := range idx.units {
		if u.fact == nil {
			continue
		}
		p := u.fact.original
		fid := str(p.file, "id")
		meta := object(p.seg["locator_meta"])
		tbl := object(meta["table"])
		out[fid] = append(out[fid], crossUnit{
			Unit:        i + 1,
			LocalIdx:    len(out[fid]) + 1,
			FileID:      fid,
			FileName:    str(p.file, "name"),
			SegmentID:   str(p.seg, "id"),
			Locator:     str(p.seg, "locator_label"),
			Text:        p.text,
			TableID:     readingTableID(p),
			TableHeader: flag(p.seg, "_table_header"),
			TableRow:    num(tbl, "row", 0),
			TableWidth:  num(tbl, "width", 0),
			Contract:    p.contract,
		})
	}
	return out
}

func classifyFileRoleMask(fileName string, units []crossUnit) uint32 {
	var mask uint32
	apply := func(s string) {
		if containsAny(s, "合同", "协议", "补充协议") {
			mask |= roleContract
		}
		if containsAny(s, "验收申请", "申请表") {
			mask |= roleApplication
		}
		if containsAny(s, "总结", "汇总", "月报", "季报", "半年报", "年报") && (!strings.Contains(s, "总结报告") || !inspectionVisitSummary.MatchString(s)) {
			mask |= roleSummary
		}
		if containsAny(s, "清单", "台账", "资产表", "资产清单", "配置表", "映射表", "对应表", "设备清单") {
			mask |= roleInventory
		}
		if containsAny(s, "演练", "应急演练", "演练日志", "演练记录") {
			mask |= roleDrillLog
		}
		if containsAny(s, "评价表", "记录表", "考核表", "评分表", "签收单", "签到表") {
			mask |= roleForm
		}
		if containsAny(s, "巡检报告", "服务报告", "维护报告", "检测报告", "运维报告", "巡检记录", "总结报告") {
			mask |= roleReport
		}
		if containsAny(s, "会议", "纪要", "审批单", "变更单") {
			mask |= roleMeeting
		}
		if containsAny(s, "培训") {
			mask |= roleTraining
		}
		if containsAny(s, "复查", "复测", "整改报告", "整改闭环") {
			mask |= roleRetest
		}
	}
	apply(fileName)
	for i := 0; i < len(units) && i < 3; i++ {
		if units[i].Contract {
			mask |= roleContract
		}
		if mask == roleUnknown {
			apply(units[i].Text)
		}
	}
	return mask
}

func extractAllDates(text string) []time.Time {
	if !strings.Contains(text, "20") {
		return nil
	}
	var out []time.Time
	for _, m := range dates.FindAllString(text, -1) {
		if d := dateValue(m); !d.IsZero() {
			out = append(out, d)
		}
	}
	return out
}

func extractCrossPeriod(text string, unit int) crossPeriod {
	if !strings.Contains(text, "20") {
		return crossPeriod{}
	}
	if strings.ContainsAny(text, "至到~～—–-") {
		if m := crossDateRangeRe.FindStringSubmatch(text); m != nil {
			from, to := dateValue(m[1]), dateValue(m[2])
			if !from.IsZero() && !to.IsZero() && !to.Before(from) {
				return crossPeriod{From: from, To: to, HasDate: true, Raw: m[0], Unit: unit}
			}
		}
	}
	if ds := extractAllDates(text); len(ds) > 0 {
		minD, maxD := ds[0], ds[0]
		for _, d := range ds[1:] {
			if d.Before(minD) {
				minD = d
			}
			if d.After(maxD) {
				maxD = d
			}
		}
		return crossPeriod{From: minD, To: maxD, HasDate: true, Raw: minD.Format("2006-01-02"), Unit: unit}
	}
	if containsAny(text, "Q", "季度") {
		if m := crossQuarterRe.FindStringSubmatch(text); m != nil {
			yr, _ := strconv.Atoi(m[1])
			q := 0
			switch m[2] + m[3] {
			case "1", "一":
				q = 1
			case "2", "二":
				q = 2
			case "3", "三":
				q = 3
			case "4", "四":
				q = 4
			}
			if yr >= 2000 && q >= 1 && q <= 4 {
				from := time.Date(yr, time.Month((q-1)*3+1), 1, 0, 0, 0, 0, time.UTC)
				to := from.AddDate(0, 3, -1)
				return crossPeriod{From: from, To: to, HasDate: true, Raw: m[0], Unit: unit}
			}
		}
	}
	if strings.Contains(text, "半年") {
		if m := crossHalfYearRe.FindStringSubmatch(text); m != nil {
			yr, _ := strconv.Atoi(m[1])
			if yr >= 2000 {
				if m[2] == "上半年" {
					return crossPeriod{From: time.Date(yr, 1, 1, 0, 0, 0, 0, time.UTC), To: time.Date(yr, 6, 30, 0, 0, 0, 0, time.UTC), HasDate: true, Raw: m[0], Unit: unit}
				}
				return crossPeriod{From: time.Date(yr, 7, 1, 0, 0, 0, 0, time.UTC), To: time.Date(yr, 12, 31, 0, 0, 0, 0, time.UTC), HasDate: true, Raw: m[0], Unit: unit}
			}
		}
	}
	if strings.ContainsAny(text, "年-/.") {
		if m := crossYearMonthRe.FindStringSubmatch(text); m != nil {
			yr, _ := strconv.Atoi(m[1])
			mo, _ := strconv.Atoi(m[2])
			if yr >= 2000 && mo >= 1 && mo <= 12 {
				from := time.Date(yr, time.Month(mo), 1, 0, 0, 0, 0, time.UTC)
				to := from.AddDate(0, 1, -1)
				return crossPeriod{From: from, To: to, HasDate: true, Raw: m[0], Unit: unit}
			}
		}
	}
	if strings.Contains(text, "年") {
		if m := crossYearOnlyRe.FindStringSubmatch(text); m != nil {
			yr, _ := strconv.Atoi(m[1])
			if yr >= 2000 {
				return crossPeriod{
					From:    time.Date(yr, 1, 1, 0, 0, 0, 0, time.UTC),
					To:      time.Date(yr, 12, 31, 0, 0, 0, 0, time.UTC),
					HasDate: true,
					Raw:     m[0],
					Unit:    unit,
				}
			}
		}
	}
	return crossPeriod{}
}

func periodsOverlap(a, b crossPeriod) bool {
	if !a.HasDate || !b.HasDate {
		return false
	}
	return !a.To.Before(b.From) && !b.To.Before(a.From)
}

func periodsWithinDays(a, b crossPeriod, days int) bool {
	if !a.HasDate || !b.HasDate {
		return false
	}
	if periodsOverlap(a, b) {
		return true
	}
	tol := time.Duration(days) * 24 * time.Hour
	if a.To.Before(b.From) {
		return b.From.Sub(a.To) <= tol
	}
	return a.From.Sub(b.To) <= tol
}

func isPreservedBusinessSymbol(r rune) bool {
	switch r {
	case '☑', '☒', '☐', '□', '✓', '✔', '√', '✗', '✘', '×',
		'■', '●', '○', '◯', '★', '☆', '◆', '◇', '▲', '△',
		'+', '-', '±', '.', '%', '‰',
		'<', '>', '=', '≤', '≥', '≠', '≈',
		'/', '*', '÷', '¥', '$', '€', '£', '?':
		return true
	}
	return false
}

var asciiFingerprintRune [utf8.RuneSelf]int16

func init() {
	for b := 0; b < utf8.RuneSelf; b++ {
		r := rune(b)
		if r >= 'A' && r <= 'Z' {
			asciiFingerprintRune[b] = int16(r - 'A' + 'a')
			continue
		}
		if isPreservedBusinessSymbol(r) {
			asciiFingerprintRune[b] = int16(r)
			continue
		}
		if unicode.IsSpace(r) || unicode.IsPunct(r) || unicode.IsSymbol(r) {
			asciiFingerprintRune[b] = -1
			continue
		}
		// Preserve letters, digits, AND non-whitespace ASCII control bytes
		// (0x00..0x08, 0x0E..0x1F, 0x7F) exactly like unicode.IsSpace/IsPunct/IsSymbol.
		asciiFingerprintRune[b] = int16(r)
	}
}

// normalizeForFingerprint strips ONLY harmless layout whitespace/linebreaks and
// decorative/separator punctuation while preserving business symbols, numeric
// semantics (checkboxes ☑/☒/☐/□/✓/✗, signs +/-/±, decimals ., %, comparisons),
// and non-whitespace control separators.
func normalizeForFingerprint(s string, dst []rune) []rune {
	for i := 0; i < len(s); {
		b := s[i]
		if b < utf8.RuneSelf {
			// Fold ASCII checkbox literals [x]/[X]/[✓]/[√] -> ☑, [ ]/[] -> ☐, [?] -> ?
			if b == '[' && i+1 < len(s) {
				if s[i+1] == ']' {
					dst = append(dst, '☐')
					i += 2
					continue
				}
				r1, sz1 := utf8.DecodeRuneInString(s[i+1:])
				if i+1+sz1 < len(s) && s[i+1+sz1] == ']' {
					switch r1 {
					case 'x', 'X', '✓', '✔', '√':
						dst = append(dst, '☑')
						i += 2 + sz1
						continue
					case ' ', '\u3000':
						dst = append(dst, '☐')
						i += 2 + sz1
						continue
					case '?':
						dst = append(dst, '?')
						i += 2 + sz1
						continue
					}
				}
			}
			if k := asciiFingerprintRune[b]; k >= 0 {
				dst = append(dst, rune(k))
			}
			i++
			continue
		}
		r, sz := utf8.DecodeRuneInString(s[i:])
		i += sz
		// Fold full-width business symbols & alphanumeric characters.
		switch {
		case r >= '０' && r <= '９':
			r = '0' + (r - '０')
		case r >= 'Ａ' && r <= 'Ｚ':
			r = 'a' + (r - 'Ａ')
		case r >= 'ａ' && r <= 'ｚ':
			r = 'a' + (r - 'ａ')
		case r == '＋':
			r = '+'
		case r == '－' || r == '−':
			r = '-'
		case r == '％':
			r = '%'
		case r == '．':
			r = '.'
		case r == '＝':
			r = '='
		case r == '＜':
			r = '<'
		case r == '＞':
			r = '>'
		case r == '／':
			r = '/'
		case r == '？':
			r = '?'
		}
		if isPreservedBusinessSymbol(r) {
			dst = append(dst, r)
			continue
		}
		if unicode.IsSpace(r) || unicode.IsPunct(r) || unicode.IsSymbol(r) {
			continue
		}
		dst = append(dst, r)
	}
	return dst
}

// computeSemanticSig extracts a compact hash of all business-critical numeric,
// sign, comparison, and checkbox-label tokens from normRunes so dup_near_copy
// never merges two files whose numbers, signs, or checkbox states contradict.
func computeSemanticSig(normRunes []rune) string {
	if len(normRunes) == 0 {
		return ""
	}
	buf := make([]byte, 0, min(len(normRunes), 256))
	appendToken := func(rs []rune) {
		if len(buf) > 0 {
			buf = append(buf, '|')
		}
		for _, r := range rs {
			buf = utf8.AppendRune(buf, r)
		}
	}
	isCheckboxRune := func(r rune) bool {
		switch r {
		case '☑', '☒', '☐', '□', '✓', '✔', '√', '✗', '✘', '■', '●', '○', '◯':
			return true
		}
		return false
	}
	isNumStart := func(idx int) bool {
		r := normRunes[idx]
		if r >= '0' && r <= '9' {
			return true
		}
		if (r == '+' || r == '-' || r == '±') && idx+1 < len(normRunes) && normRunes[idx+1] >= '0' && normRunes[idx+1] <= '9' {
			return true
		}
		return false
	}
	for i := 0; i < len(normRunes); {
		r := normRunes[i]
		if isCheckboxRune(r) {
			end := i + 1
			for end < len(normRunes) && end-i <= 5 && !isCheckboxRune(normRunes[end]) && !isNumStart(end) {
				end++
			}
			appendToken(normRunes[i:end])
			i = end
			continue
		}
		if isNumStart(i) {
			end := i + 1
			for end < len(normRunes) {
				nr := normRunes[end]
				if (nr >= '0' && nr <= '9') || nr == '.' || nr == '%' || nr == '‰' {
					end++
					continue
				}
				break
			}
			appendToken(normRunes[i:end])
			i = end
			continue
		}
		if r == '<' || r == '>' || r == '=' || r == '≤' || r == '≥' || r == '≠' {
			appendToken(normRunes[i : i+1])
		}
		i++
	}
	if len(buf) == 0 {
		return ""
	}
	h := sha256.Sum256(buf)
	return hex.EncodeToString(h[:16])
}

const (
	fnvOffset64 uint64 = 14695981039346656037
	fnvPrime64  uint64 = 1099511628211
)

func hashRuneFNV1aStep(h uint64, r rune) uint64 {
	u := uint64(r)
	h ^= u & 0xff
	h *= fnvPrime64
	if u > 0xff {
		h ^= (u >> 8) & 0xff
		h *= fnvPrime64
		h ^= (u >> 16) & 0xff
		h *= fnvPrime64
	}
	return h
}

func hashRunesFNV1a(runes []rune) uint64 {
	h := fnvOffset64
	for _, r := range runes {
		h = hashRuneFNV1aStep(h, r)
	}
	return h
}

func computeSimHash64AndShingles(normRunes []rune) (uint64, []uint64) {
	var acc [64]int32
	n := len(normRunes)
	if n == 0 {
		return 0, nil
	}
	if n < 3 {
		h := hashRunesFNV1a(normRunes)
		return h, []uint64{h}
	}
	var shingles []uint64
	if n >= 4 {
		shingles = make([]uint64, n-3)
	}
	// Single-pass 3-gram SimHash64 + 4-gram FNV-1a shingles (branchless bit update).
	limit3 := n - 3
	for i := 0; i <= limit3; i++ {
		h := hashRuneFNV1aStep(hashRuneFNV1aStep(hashRuneFNV1aStep(fnvOffset64, normRunes[i]), normRunes[i+1]), normRunes[i+2])
		if i < limit3 {
			shingles[i] = hashRuneFNV1aStep(h, normRunes[i+3])
		}
		x := h
		for b := 0; b < 64; b++ {
			acc[b] += int32(x&1)*2 - 1
			x >>= 1
		}
	}
	var sim uint64
	for b := uint(0); b < 64; b++ {
		if acc[b] > 0 {
			sim |= 1 << b
		}
	}
	if n < 4 {
		return sim, []uint64{hashRunesFNV1a(normRunes)}
	}
	slices.Sort(shingles)
	shingles = slices.Compact(shingles)
	return sim, shingles
}

func hamming64(a, b uint64) int {
	return bits.OnesCount64(a ^ b)
}

func shingleJaccard(a, b []uint64) float64 {
	if len(a) == 0 || len(b) == 0 {
		return 0
	}
	i, j, inter := 0, 0, 0
	for i < len(a) && j < len(b) {
		switch {
		case a[i] == b[j]:
			inter++
			i++
			j++
		case a[i] < b[j]:
			i++
		default:
			j++
		}
	}
	union := len(a) + len(b) - inter
	if union == 0 {
		return 0
	}
	return float64(inter) / float64(union)
}

func headerSigJaccard(a, b []string) float64 {
	if len(a) == 0 || len(b) == 0 {
		return 0
	}
	i, j, inter := 0, 0, 0
	for i < len(a) && j < len(b) {
		switch {
		case a[i] == b[j]:
			inter++
			i++
			j++
		case a[i] < b[j]:
			i++
		default:
			j++
		}
	}
	union := len(a) + len(b) - inter
	if union == 0 {
		return 0
	}
	return float64(inter) / float64(union)
}

type visitInspectionMode uint8

const (
	visitModeUnknown visitInspectionMode = iota
	visitModeOnsite
	visitModeRemote
	visitModeAmbiguous
)

func (m visitInspectionMode) String() string {
	switch m {
	case visitModeOnsite:
		return "onsite"
	case visitModeRemote:
		return "remote"
	case visitModeAmbiguous:
		return "ambiguous"
	default:
		return "unknown"
	}
}

func mergeVisitMode(cur, next visitInspectionMode) visitInspectionMode {
	if next == visitModeUnknown {
		return cur
	}
	if cur == visitModeUnknown {
		return next
	}
	if cur == next {
		return cur
	}
	return visitModeAmbiguous
}

func hasRemoteInspectionSignal(s string) bool {
	if !containsAny(s, "远程", "线上", "在线", "非现场", "电话", "视频", "云端") {
		return false
	}
	if containsAny(s, "远程巡检", "线上巡检", "非现场巡检", "在线巡检", "云端巡检", "电话巡检", "视频巡检",
		"远程维护", "线上维护", "非现场维护", "远程服务", "线上服务", "非现场服务", "电话服务", "远程执行", "线上执行", "云端维护",
		"本次远程", "本次线上", "本次非现场", "采用远程", "采用线上", "通过远程", "通过电话") {
		return true
	}
	if containsAny(s, "方式", "形式") && strings.ContainsAny(s, "：:|") {
		for _, m := range crossModeKVRe.FindAllStringSubmatch(s, -1) {
			val := strings.TrimSpace(m[1] + m[2])
			if containsAny(val, "远程", "线上", "在线", "非现场", "电话", "视频", "云端") {
				return true
			}
		}
	}
	return false
}

func hasOnsiteInspectionSignal(s string) bool {
	if !containsAny(s, "现场", "驻场", "到场", "实地", "上门", "线下") {
		return false
	}
	// Strip "非现场" so "非现场巡检" never falsely matches "现场巡检".
	clean := s
	if strings.Contains(clean, "非现场") {
		clean = strings.ReplaceAll(clean, "非现场", "")
		if !containsAny(clean, "现场", "驻场", "到场", "实地", "上门", "线下") {
			return false
		}
	}
	if containsAny(clean, "现场巡检", "现场人工巡检", "人工现场巡检", "现场维护", "现场服务", "现场实施", "现场执行", "现场检查",
		"驻场巡检", "驻场服务", "到场巡检", "实地巡检", "实地检查", "实地服务", "上门巡检", "上门服务", "上门维护", "线下巡检") {
		return true
	}
	if strings.Contains(clean, "现场") && inspectionOnsite.MatchString(clean) {
		return true
	}
	if containsAny(clean, "方式", "形式") && strings.ContainsAny(clean, "：:|") {
		for _, m := range crossModeKVRe.FindAllStringSubmatch(clean, -1) {
			val := strings.TrimSpace(m[1] + m[2])
			if containsAny(val, "现场", "驻场", "实地", "上门", "线下") {
				return true
			}
		}
	}
	return false
}

func detectUnitInspectionMode(s string) visitInspectionMode {
	if s == "" {
		return visitModeUnknown
	}
	// Fast zero-alloc pre-guard: every checked/unchecked/prose/KV mode signal
	// requires at least one remote or onsite cue keyword.
	hasRemCue := containsAny(s, "远程", "线上", "在线", "非现场", "电话", "视频", "云端")
	hasOnsCue := containsAny(s, "现场", "驻场", "到场", "实地", "上门", "线下")
	if !hasRemCue && !hasOnsCue {
		return visitModeUnknown
	}
	if strings.ContainsAny(s, "☑☒✓✔√■●") {
		chkRemote := hasRemCue && crossCheckedRemoteRe.MatchString(s)
		chkOnsite := hasOnsCue && crossCheckedOnsiteRe.MatchString(s)
		if chkRemote || chkOnsite {
			switch {
			case chkRemote && chkOnsite:
				return visitModeAmbiguous
			case chkRemote:
				return visitModeRemote
			default:
				return visitModeOnsite
			}
		}
	}
	// Strip unfilled checkbox options (e.g. "□现场巡检 □远程巡检") before text scanning.
	scan := s
	if strings.ContainsAny(scan, "☐□○◯") {
		if hasRemCue {
			scan = crossUncheckedRemoteRe.ReplaceAllString(scan, " ")
		}
		if hasOnsCue {
			scan = crossUncheckedOnsiteRe.ReplaceAllString(scan, " ")
		}
	}
	rem := hasRemCue && hasRemoteInspectionSignal(scan)
	ons := hasOnsCue && hasOnsiteInspectionSignal(scan)
	switch {
	case rem && ons:
		return visitModeAmbiguous
	case rem:
		return visitModeRemote
	case ons:
		return visitModeOnsite
	default:
		return visitModeUnknown
	}
}

func isRemoteInspectionText(s string) bool {
	return detectUnitInspectionMode(s) == visitModeRemote
}

func isVisitHeaderUnit(trimmed string) bool {
	if !containsAny(trimmed, "巡检", "维护", "运维") {
		return false
	}
	for rest := trimmed; ; {
		var line string
		nl := strings.IndexByte(rest, '\n')
		if nl < 0 {
			line = rest
		} else {
			line = rest[:nl]
		}
		line = strings.TrimSpace(line)
		if line != "" && containsAny(line, "巡检", "维护", "运维") {
			if strings.Contains(line, "评价表") && strings.Contains(line, "巡检") && inspectionFormTitle(line) {
				return true
			}
			if !strings.ContainsAny(line, "《》见|") && utf8.RuneCountInString(line) <= 40 {
				if (strings.HasSuffix(line, "表") || strings.HasSuffix(line, "单") || strings.HasSuffix(line, "记录")) &&
					crossVisitHeaderLineRe.MatchString(line) {
					return true
				}
				if strings.HasPrefix(line, "第") && strings.HasSuffix(line, "巡检") &&
					crossVisitOrdinalRe.MatchString(line) {
					return true
				}
			}
		}
		if nl < 0 {
			break
		}
		rest = rest[nl+1:]
	}
	return false
}

func findInspectionSlotFast(s string) string {
	bestIdx := -1
	bestVal := ""
	for _, needle := range [3]string{"月中", "月末", "月底"} {
		if idx := strings.Index(s, needle); idx >= 0 && (bestIdx < 0 || idx < bestIdx) {
			bestIdx = idx
			bestVal = needle
		}
	}
	if bestVal == "月底" {
		return "月末"
	}
	return bestVal
}

func extractDaySlot(s string) string {
	switch {
	case containsAny(s, "上午", "早班", "上午场") || ((strings.Contains(s, "AM") || strings.Contains(s, "am")) && crossAMTokenRe.MatchString(s)):
		return "AM"
	case containsAny(s, "下午", "午后", "中班", "下午场") || ((strings.Contains(s, "PM") || strings.Contains(s, "pm")) && crossPMTokenRe.MatchString(s)):
		return "PM"
	case containsAny(s, "晚班", "夜班", "夜间", "晚上"):
		return "NIGHT"
	case containsAny(s, "白班"):
		return "DAY"
	case containsAny(s, "凌晨"):
		return "DAWN"
	}
	return ""
}

func extractRawUnitClockEvent(u crossUnit) (crossClockEvent, bool) {
	if !containsAny(u.Text, "到场", "离场", "抵达", "离开", "巡检时间", "执行时间") {
		return crossClockEvent{}, false
	}
	if !strings.Contains(u.Text, ":") && !strings.Contains(u.Text, "：") && !strings.Contains(u.Text, "时") {
		return crossClockEvent{}, false
	}
	if unclearClockContext(u.Text) || containsAny(u.Text, "示例", "样例", "模板", "计划", "预计", "拟定", "预约") {
		return crossClockEvent{}, false
	}
	var ev crossClockEvent
	ev.Unit = u.Unit
	ev.Locator = u.Locator
	ev.Quote = strings.TrimSpace(u.Text)
	for _, m := range inspectionField.FindAllStringSubmatchIndex(u.Text, -1) {
		field := u.Text[m[2]:m[3]]
		d, _ := inspectionDateAt(u.Text[m[1]:], nil)
		if !d.clock || d.at.IsZero() {
			continue
		}
		switch {
		case field == "巡检" || field == "巡检执行" || field == "执行":
			ev.Inspection = d.at
			ev.HasInspect = true
		case containsAny(field, "到场", "到达现场", "抵达现场"):
			ev.Arrival = d.at
			ev.HasArrival = true
		case containsAny(field, "离场", "离开现场"):
			ev.Departure = d.at
			ev.HasDepart = true
		}
	}
	return ev, ev.HasInspect || ev.HasArrival || ev.HasDepart
}

func applyClockVisitMode(ev *crossClockEvent, mode visitInspectionMode, modeUnit int, modeLocator, modeQuote string, unclearContext bool) {
	ev.Mode = mode.String()
	ev.Remote = mode == visitModeRemote
	ev.ModeUnit = modeUnit
	ev.ModeLocator = modeLocator
	ev.ModeQuote = modeQuote
	ev.Inverted = false
	ev.InversionBy = ""

	// Suppress clock-inversion alerts when the visit is remote, its mode is ambiguous
	// (conflicting remote + onsite on the same visit or unseparated ambiguity), or
	// the visit's clock context is unclear (e.g., automatic collection / demo).
	if mode == visitModeRemote || mode == visitModeAmbiguous || unclearContext {
		return
	}
	if ev.HasArrival && ev.HasDepart && ev.Departure.Before(ev.Arrival) {
		ev.Inverted = true
		ev.InversionBy = "离场时间早于到场时间"
	} else if ev.HasInspect && ev.HasArrival && ev.Inspection.Truncate(24*time.Hour).Equal(ev.Arrival.Truncate(24*time.Hour)) && ev.Inspection.Before(ev.Arrival) {
		ev.Inverted = true
		ev.InversionBy = "巡检时间早于到场时间"
	}
}

func extractUnitClockEvent(u crossUnit, remoteScope bool) (crossClockEvent, bool) {
	ev, ok := extractRawUnitClockEvent(u)
	if !ok {
		return crossClockEvent{}, false
	}
	mode := detectUnitInspectionMode(u.Text)
	modeUnit, modeLoc, modeQuote := 0, "", ""
	if mode != visitModeUnknown {
		modeUnit, modeLoc, modeQuote = u.Unit, u.Locator, strings.TrimSpace(u.Text)
	}
	if remoteScope {
		mode = mergeVisitMode(visitModeRemote, mode)
		if mode == visitModeUnknown {
			mode = visitModeRemote
		}
	}
	applyClockVisitMode(&ev, mode, modeUnit, modeLoc, modeQuote, false)
	return ev, true
}

type visitUnitSignal struct {
	unit     int
	locator  string
	quote    string
	isHeader bool
	recID    string
	workID   string
	mode     visitInspectionMode
	unclear  bool
	hasClock bool
	clock    crossClockEvent
}

type crossVisitState struct {
	explicitBoundary bool
	hasHeader        bool
	recID            string
	workID           string
	mode             visitInspectionMode
	modeUnit         int
	modeLocator      string
	modeQuote        string
	unclearContext   bool
	clocks           []crossClockEvent
}

func nextClockBeforeVisitBoundary(signals []visitUnitSignal, idx int, curRecID, curWorkID string) bool {
	for j := idx + 1; j < len(signals); j++ {
		s := signals[j]
		if s.isHeader {
			return false
		}
		if (s.recID != "" && curRecID != "" && s.recID != curRecID) ||
			(s.workID != "" && curWorkID != "" && s.workID != curWorkID) {
			return false
		}
		if s.hasClock {
			return true
		}
	}
	return false
}

// resolveVisitClocksAndRemote scopes remote/onsite inspection modes strictly per visit,
// preventing a remote visit from suppressing clock-inversion detection on onsite visits
// in mixed documents while staying conservative on unclear/conflicting same-visit modes.
func resolveVisitClocksAndRemote(fileNameMode visitInspectionMode, signals []visitUnitSignal) ([]crossClockEvent, bool) {
	var visits []*crossVisitState
	var cur *crossVisitState

	openVisit := func(explicit, header bool) {
		cur = &crossVisitState{
			explicitBoundary: explicit,
			hasHeader:        header,
		}
		visits = append(visits, cur)
	}

	anyUnitRemote := false
	anyUnitOnsite := false
	anyUnitAmbiguous := false
	hasAnyExplicitBoundary := false

	for i, sig := range signals {
		switch sig.mode {
		case visitModeRemote:
			anyUnitRemote = true
		case visitModeOnsite:
			anyUnitOnsite = true
		case visitModeAmbiguous:
			anyUnitAmbiguous = true
		}

		curHasContent := cur != nil && (cur.hasHeader || len(cur.clocks) > 0 || cur.mode != visitModeUnknown || cur.recID != "" || cur.workID != "" || cur.unclearContext)
		newID := cur != nil && ((sig.recID != "" && cur.recID != "" && sig.recID != cur.recID) ||
			(sig.workID != "" && cur.workID != "" && sig.workID != cur.workID) ||
			(len(cur.clocks) > 0 && (sig.recID != "" || sig.workID != "")))
		newModeAfterClock := cur != nil && len(cur.clocks) > 0 &&
			(sig.mode != visitModeUnknown || sig.unclear) &&
			(sig.hasClock || nextClockBeforeVisitBoundary(signals, i, cur.recID, cur.workID))

		switch {
		case sig.isHeader:
			if cur == nil || curHasContent {
				openVisit(true, true)
			} else {
				cur.explicitBoundary = true
				cur.hasHeader = true
			}
			hasAnyExplicitBoundary = true
		case newID:
			openVisit(true, false)
			hasAnyExplicitBoundary = true
		case newModeAfterClock:
			openVisit(false, false)
		case cur == nil:
			explicit := sig.recID != "" || sig.workID != ""
			if explicit {
				hasAnyExplicitBoundary = true
			}
			openVisit(explicit, false)
		}

		if sig.recID != "" && cur.recID == "" {
			cur.recID = sig.recID
			cur.explicitBoundary = true
			hasAnyExplicitBoundary = true
		}
		if sig.workID != "" && cur.workID == "" {
			cur.workID = sig.workID
			cur.explicitBoundary = true
			hasAnyExplicitBoundary = true
		}
		if sig.mode != visitModeUnknown {
			cur.mode = mergeVisitMode(cur.mode, sig.mode)
			cur.modeUnit = sig.unit
			cur.modeLocator = sig.locator
			cur.modeQuote = sig.quote
		}
		if sig.unclear {
			cur.unclearContext = true
		}
		if sig.hasClock {
			cur.clocks = append(cur.clocks, sig.clock)
		}
	}

	var clocks []crossClockEvent
	allClocksRemote := true
	for vi, v := range visits {
		if len(v.clocks) == 0 {
			continue
		}
		effective := v.mode
		if effective == visitModeUnknown {
			switch fileNameMode {
			case visitModeRemote:
				effective = visitModeRemote
			case visitModeAmbiguous:
				effective = visitModeAmbiguous
			case visitModeOnsite:
				effective = visitModeOnsite
			default:
				if vi+1 < len(visits) && !visits[vi+1].explicitBoundary &&
					(visits[vi+1].mode == visitModeRemote || visits[vi+1].mode == visitModeAmbiguous || visits[vi+1].unclearContext) {
					// No visit separator between this clock and the following remote/unclear line.
					effective = visitModeAmbiguous
				} else if !hasAnyExplicitBoundary && anyUnitRemote && !anyUnitOnsite && !anyUnitAmbiguous {
					// Unsegmented file with remote declarations and zero onsite declarations.
					effective = visitModeRemote
				}
			}
		}
		for _, ck := range v.clocks {
			applyClockVisitMode(&ck, effective, v.modeUnit, v.modeLocator, v.modeQuote, v.unclearContext)
			if !ck.Remote {
				allClocksRemote = false
			}
			clocks = append(clocks, ck)
		}
	}

	// File-level IsRemote is true ONLY when the file is purely remote:
	// - Never true when any onsite or ambiguous mode declaration exists.
	// - When clocks exist, true iff ALL clocks resolved to remote.
	// - When no clocks exist, true iff filename or body declared remote with zero onsite/ambiguous declarations.
	isPureRemote := false
	if !anyUnitOnsite && !anyUnitAmbiguous && fileNameMode != visitModeOnsite && fileNameMode != visitModeAmbiguous {
		if len(clocks) > 0 {
			isPureRemote = allClocksRemote
		} else {
			isPureRemote = fileNameMode == visitModeRemote || anyUnitRemote
		}
	}
	return clocks, isPureRemote
}

// buildFileProfile performs a single O(Runes) pass over file's units extracting
// cryptographic & fuzzy fingerprints, structural/header signatures, temporal
// period, clocks, anomalies, identifiers, obligations, provided refs, and aliases.
func buildFileProfile(file M, units []crossUnit) fileFactProfile {
	fid := str(file, "id")
	fname := str(file, "name")
	prof := fileFactProfile{
		FileID:   fid,
		FileName: fname,
		FileRef:  num(file, "file_ref", 0),
		SHA256:   str(file, "sha256"),
		Units:    units,
		RoleMask: classifyFileRoleMask(fname, units),
	}

	// Estimate rune capacity for single allocation.
	totalBytes := 0
	for _, u := range units {
		totalBytes += len(u.Text)
	}
	normRunes := make([]rune, 0, totalBytes/2+16)
	unitBuf := make([]rune, 0, 256)

	var layoutTokens []string
	headerSet := map[string]struct{}{}
	dateSet := map[time.Time]bool{}
	idSeen := map[string]bool{}
	prof.UnitDigests = make([]string, len(units))

	var unitBufBytes []byte
	hashUnit := func(rs []rune) string {
		unitBufBytes = unitBufBytes[:0]
		for _, r := range rs {
			unitBufBytes = utf8.AppendRune(unitBufBytes, r)
		}
		h := sha256.Sum256(unitBufBytes)
		return hex.EncodeToString(h[:8]) // 64-bit compact unit digest
	}

	addID := func(kind, val, raw string, unit int, quote string) {
		norm := normalizeEntityKey(val)
		if norm == "" {
			return
		}
		k := kind + "|" + norm
		if idSeen[k] {
			return
		}
		idSeen[k] = true
		prof.Identifiers = append(prof.Identifiers, crossIdentifier{
			Kind:  kind,
			Value: norm,
			Raw:   raw,
			Unit:  unit,
			Quote: quote,
		})
	}

	fileNameMode := detectUnitInspectionMode(fname)
	prof.DaySlot = extractDaySlot(fname)

	var visitSignals []visitUnitSignal
	var firstPeriod crossPeriod
	nonEmptyIdx := 0
	for i, u := range units {
		trimmed := strings.TrimSpace(u.Text)
		if trimmed == "" {
			continue // Ignore blank paragraphs for layout & header stability!
		}
		nonEmptyIdx++
		unitBuf = normalizeForFingerprint(trimmed, unitBuf[:0])
		normRunes = append(normRunes, unitBuf...)
		if len(unitBuf) > 0 {
			prof.UnitDigests[i] = hashUnit(unitBuf)
		}

		// Layout token & HeaderSig extraction (robust to blank lines & package file order).
		var rowLabels []string
		for rest := trimmed; ; {
			var line string
			nl := strings.IndexByte(rest, '\n')
			if nl < 0 {
				line = rest
			} else {
				line = rest[:nl]
			}
			line = strings.TrimSpace(line)
			if line != "" {
				if u.TableHeader {
					for crest := line; ; {
						var cell string
						pi := strings.IndexByte(crest, '|')
						if pi < 0 {
							cell = crest
						} else {
							cell = crest[:pi]
						}
						if c := normalizeEntityKey(cell); c != "" && utf8.RuneCountInString(c) <= 20 {
							headerSet["TH:"+c] = struct{}{}
							rowLabels = append(rowLabels, c)
						}
						if pi < 0 {
							break
						}
						crest = crest[pi+1:]
					}
				} else if strings.IndexByte(line, '|') >= 0 {
					for crest := line; ; {
						var cell string
						pi := strings.IndexByte(crest, '|')
						if pi < 0 {
							cell = crest
						} else {
							cell = crest[:pi]
						}
						cell = strings.TrimSpace(cell)
						if idx := strings.IndexAny(cell, "：:"); idx > 0 {
							lbl := strings.TrimSpace(cell[:idx])
							if n := utf8.RuneCountInString(lbl); n >= 2 && n <= 16 {
								headerSet["KV:"+lbl] = struct{}{}
								rowLabels = append(rowLabels, lbl)
							}
						}
						if pi < 0 {
							break
						}
						crest = crest[pi+1:]
					}
				} else if idx := strings.IndexAny(line, "：:"); idx > 0 {
					lbl := strings.TrimSpace(line[:idx])
					if n := utf8.RuneCountInString(lbl); n >= 2 && n <= 16 && !strings.ContainsAny(lbl, "。；;，,") {
						headerSet["KV:"+lbl] = struct{}{}
						rowLabels = append(rowLabels, lbl)
					}
				} else if utf8.RuneCountInString(line) <= 28 && (nonEmptyIdx <= 3 || (line[0] >= '0' && line[0] <= '9') || strings.HasPrefix(line, "第")) && (nonEmptyIdx <= 3 || crossHeaderLineRe.MatchString(line)) {
					if h := normalizeEntityKey(line); h != "" {
						headerSet["HD:"+h] = struct{}{}
					}
				}
			}
			if nl < 0 {
				break
			}
			rest = rest[nl+1:]
		}
		if u.TableID != "" {
			layoutTokens = append(layoutTokens, fmt.Sprintf("T:%d:%t:%s", u.TableWidth, u.TableHeader, strings.Join(rowLabels, ",")))
		} else if len(rowLabels) > 0 {
			layoutTokens = append(layoutTokens, "K:"+strings.Join(rowLabels, ","))
		} else {
			layoutTokens = append(layoutTokens, "P")
		}

		// Dates & Period.
		if strings.Contains(trimmed, "20") {
			for _, d := range extractAllDates(trimmed) {
				dateSet[d] = true
			}
			if len(dateSet) == 0 && !firstPeriod.HasDate {
				if p := extractCrossPeriod(trimmed, u.Unit); p.HasDate {
					firstPeriod = p
				}
			}
		}

		// Slot, DaySlot, Subject & Identifiers.
		if prof.Slot == "" && strings.Contains(trimmed, "月") {
			if s := findInspectionSlotFast(trimmed); s != "" {
				prof.Slot = s
			}
		}
		if prof.DaySlot == "" {
			if ds := extractDaySlot(trimmed); ds != "" {
				prof.DaySlot = ds
			}
		}
		unitRecID := ""
		unitWorkID := ""
		if strings.ContainsAny(trimmed, "：:") {
			if containsAny(trimmed, "记录编号", "执行单号") {
				if m := crossRecordKVRe.FindStringSubmatch(trimmed); m != nil {
					addID("record", m[1], m[0], u.Unit, trimmed)
					unitRecID = normalizeEntityKey(m[1])
				}
			}
			if containsAny(trimmed, "工单编号", "工单号", "工单ID") {
				if m := crossWorkKVRe.FindStringSubmatch(trimmed); m != nil {
					addID("work", m[1], m[0], u.Unit, trimmed)
					unitWorkID = normalizeEntityKey(m[1])
				}
			}
			if containsAny(trimmed, "巡检对象", "服务对象", "设备编号", "设备ID", "巡检集群编号") {
				if m := crossSubjectKVRe.FindStringSubmatch(trimmed); m != nil {
					addID("subject", m[1], m[0], u.Unit, trimmed)
					if prof.Subject == "" {
						prof.Subject = normalizeEntityKey(m[1])
					}
				}
			}
			if containsAny(trimmed, "异常详情", "异常描述", "问题详情", "故障现象", "隐患描述", "异常事项", "未结问题", "扣分原因") {
				if m := crossAnomalyKVRe.FindStringSubmatch(trimmed); m != nil {
					val := strings.TrimSpace(m[1])
					if val != "" && !has([]string{"无", "0", "0项", "正常", "无异常", "未发现", "NA", "-"}, val) && utf8.RuneCountInString(val) >= 6 {
						normA := string(normalizeForFingerprint(val, nil))
						if utf8.RuneCountInString(normA) >= 6 {
							prof.Anomalies = append(prof.Anomalies, crossAnomaly{Unit: u.Unit, Locator: u.Locator, Norm: normA, Quote: trimmed})
						}
					}
				}
			}
		}
		if containsAny(trimmed, "工单", "编号", "单号", "附件", "附表") {
			if m := crossTicketRe.FindStringSubmatch(trimmed); m != nil {
				addID("ticket", m[1], m[0], u.Unit, trimmed)
			}
		}

		// Per-visit mode, boundary, and clock signal extraction.
		isHdr := isVisitHeaderUnit(trimmed)
		uMode := detectUnitInspectionMode(trimmed)
		uUnclear := unclearClockContext(trimmed)
		rawClock, hasClock := extractRawUnitClockEvent(u)
		if isHdr || unitRecID != "" || unitWorkID != "" || uMode != visitModeUnknown || uUnclear || hasClock {
			visitSignals = append(visitSignals, visitUnitSignal{
				unit:     u.Unit,
				locator:  u.Locator,
				quote:    trimmed,
				isHeader: isHdr,
				recID:    unitRecID,
				workID:   unitWorkID,
				mode:     uMode,
				unclear:  uUnclear,
				hasClock: hasClock,
				clock:    rawClock,
			})
		}
	}

	prof.Clocks, prof.IsRemote = resolveVisitClocksAndRemote(fileNameMode, visitSignals)

	// Finalize NormTextHash, SemanticSig, SimHash64, Shingles.
	if len(normRunes) > 0 {
		rawBytes := make([]byte, 0, len(normRunes)*3)
		for _, r := range normRunes {
			rawBytes = utf8.AppendRune(rawBytes, r)
		}
		h := sha256.Sum256(rawBytes)
		prof.NormTextHash = hex.EncodeToString(h[:])
		prof.SemanticSig = computeSemanticSig(normRunes)
		prof.SimHash64, prof.Shingles = computeSimHash64AndShingles(normRunes)
	}

	// Finalize LayoutHash & HeaderSig.
	if len(layoutTokens) > 0 {
		lh := sha256.Sum256([]byte(strings.Join(layoutTokens, "\n")))
		prof.LayoutHash = hex.EncodeToString(lh[:16])
	}
	if len(headerSet) > 0 {
		prof.HeaderSig = make([]string, 0, len(headerSet))
		for k := range headerSet {
			prof.HeaderSig = append(prof.HeaderSig, k)
		}
		sort.Strings(prof.HeaderSig)
	}

	// Finalize Dates & Period.
	if len(dateSet) > 0 {
		prof.Dates = make([]time.Time, 0, len(dateSet))
		for d := range dateSet {
			prof.Dates = append(prof.Dates, d)
		}
		sort.Slice(prof.Dates, func(i, j int) bool { return prof.Dates[i].Before(prof.Dates[j]) })
		prof.Period = crossPeriod{
			From:    prof.Dates[0],
			To:      prof.Dates[len(prof.Dates)-1],
			HasDate: true,
			Raw:     prof.Dates[0].Format("2006-01-02"),
		}
	} else if firstPeriod.HasDate {
		prof.Period = firstPeriod
	} else if fp := extractCrossPeriod(fname, 0); fp.HasDate {
		prof.Period = fp
	}

	// Extract AliasDefs, OpenRefs, and ProvidedRefs.
	prof.AliasDefs = extractAliasEdges(file, units)
	prof.OpenRefs, prof.ProvidedRefs = extractFileObligationsAndProvided(file, units, prof.RoleMask, prof.Period)

	return prof
}

func profileRecordIDs(p fileFactProfile) map[string]bool {
	out := map[string]bool{}
	for _, id := range p.Identifiers {
		if id.Kind == "record" || id.Kind == "work" || id.Kind == "ticket" {
			out[id.Kind+":"+id.Value] = true
		}
	}
	return out
}

func profileClockSpan(p fileFactProfile) (start, end time.Time, ok bool) {
	for _, ck := range p.Clocks {
		for _, t := range []struct {
			has bool
			val time.Time
		}{
			{ck.HasArrival, ck.Arrival},
			{ck.HasInspect, ck.Inspection},
			{ck.HasDepart, ck.Departure},
		} {
			if !t.has || t.val.IsZero() {
				continue
			}
			if !ok {
				start, end, ok = t.val, t.val, true
			} else {
				if t.val.Before(start) {
					start = t.val
				}
				if t.val.After(end) {
					end = t.val
				}
			}
		}
	}
	return start, end, ok
}

func hasDisjointSameDayClocks(a, b fileFactProfile) bool {
	as, ae, aok := profileClockSpan(a)
	bs, be, bok := profileClockSpan(b)
	if !aok || !bok {
		return false
	}
	if !as.Truncate(24 * time.Hour).Equal(bs.Truncate(24 * time.Hour)) {
		return false
	}
	// Non-overlapping time intervals (e.g. 09:00-11:30 vs 14:00-16:30)
	if !ae.Equal(as) || !be.Equal(bs) {
		return !ae.After(bs) || !be.After(as)
	}
	// Single timestamps on opposite sides of noon (AM < 12:00 vs PM >= 12:00)
	return (as.Hour() < 12 && bs.Hour() >= 12) || (bs.Hour() < 12 && as.Hour() >= 12)
}

func isDistinctSameDaySession(a, b fileFactProfile) bool {
	if !a.Period.HasDate || !b.Period.HasDate || !a.Period.From.Equal(b.Period.From) || !a.Period.To.Equal(b.Period.To) {
		return false
	}
	idsA, idsB := profileRecordIDs(a), profileRecordIDs(b)
	for k := range idsA {
		if idsB[k] {
			return false
		}
	}
	distinctDaySlot := a.DaySlot != "" && b.DaySlot != "" && a.DaySlot != b.DaySlot
	disjointClocks := hasDisjointSameDayClocks(a, b)
	if !distinctDaySlot && !disjointClocks {
		return false
	}
	// Require distinct record/work/ticket IDs when present (or at least one side has no collision).
	return len(idsA) > 0 && len(idsB) > 0 || distinctDaySlot
}

func isNormalMultiPeriodPair(a, b fileFactProfile) bool {
	// Must have distinct, non-overlapping periods OR distinct same-day AM/PM sessions with different IDs!
	if !a.Period.HasDate || !b.Period.HasDate {
		return false
	}
	if periodsOverlap(a.Period, b.Period) && !isDistinctSameDaySession(a, b) {
		return false
	}
	// If both carry record/work/ticket IDs, they must not collide on any ID.
	idsA, idsB := profileRecordIDs(a), profileRecordIDs(b)
	for k := range idsA {
		if idsB[k] {
			return false
		}
	}
	// Must look like a same-template periodic series (same layout or high header sig overlap).
	sameTemplate := (a.LayoutHash != "" && a.LayoutHash == b.LayoutHash) ||
		(len(a.HeaderSig) >= 3 && len(b.HeaderSig) >= 3 && headerSigJaccard(a.HeaderSig, b.HeaderSig) >= 0.75)
	if !sameTemplate {
		return false
	}
	return true
}

func firstNonEmptyUnitRef(p fileFactProfile) crossUnitRef {
	for _, u := range p.Units {
		if strings.TrimSpace(u.Text) != "" {
			return crossUnitRef{FileID: p.FileID, FileName: p.FileName, Unit: u.Unit, Locator: u.Locator, Quote: truncateRunes(strings.TrimSpace(u.Text), 100)}
		}
	}
	return crossUnitRef{FileID: p.FileID, FileName: p.FileName, Unit: 1}
}

// screenDeliveryPairs screens ALL C(N,2) delivery file pairs locally (0 model calls),
// builds same-template family diff matrices, runs 3-file alias bridge resolution and
// 3-tier obligation matching, and collects all unmatched/mandatory units.
func screenDeliveryPairs(profiles []fileFactProfile) crossScreenResult {
	return screenDeliverySet(profiles, nil, nil, nil)
}

func screenDeliverySet(profiles []fileFactProfile, extraAliases []aliasEdge, extraOpen []obligationRef, extraProvided []providedRef) crossScreenResult {
	return screenDeliverySetInternal(profiles, nil, extraAliases, extraOpen, extraProvided)
}

// screenDeliverySetWithContracts runs full cross-file delivery screening while also
// extracting contract obligations and contract-defined aliases from contractUnits,
// WITHOUT ever entering contract files into delivery-pair duplicate screening.
func screenDeliverySetWithContracts(profiles []fileFactProfile, contractUnits []CrossUnit, extraAliases []AliasEdge, extraOpen []ObligationRef, extraProvided []ProvidedRef) crossScreenResult {
	if len(contractUnits) == 0 {
		return screenDeliverySetInternal(profiles, nil, extraAliases, extraOpen, extraProvided)
	}
	grouped := map[string][]crossUnit{}
	var fileIDs []string
	fileNames := map[string]string{}
	for _, cu := range contractUnits {
		cu.Contract = true
		fid := cu.FileID
		if fid == "" {
			fid = "contract"
			cu.FileID = fid
		}
		if _, exists := grouped[fid]; !exists {
			fileIDs = append(fileIDs, fid)
		}
		if cu.FileName != "" && fileNames[fid] == "" {
			fileNames[fid] = cu.FileName
		}
		grouped[fid] = append(grouped[fid], cu)
	}
	sort.Strings(fileIDs)
	contractProfiles := make([]fileFactProfile, 0, len(fileIDs))
	for _, fid := range fileIDs {
		units := grouped[fid]
		fname := fileNames[fid]
		if fname == "" {
			fname = fid
		}
		cp := buildFileProfile(M{"id": fid, "name": fname}, units)
		cp.RoleMask |= roleContract
		cp.ProvidedRefs = nil // Contracts NEVER act as delivery execution proof.
		contractProfiles = append(contractProfiles, cp)
	}
	return screenDeliverySetInternal(profiles, contractProfiles, extraAliases, extraOpen, extraProvided)
}

func screenDeliverySetInternal(profiles []fileFactProfile, contractProfiles []fileFactProfile, extraAliases []aliasEdge, extraOpen []obligationRef, extraProvided []providedRef) crossScreenResult {
	sorted := append([]fileFactProfile(nil), profiles...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].FileID < sorted[j].FileID })

	n := len(sorted)
	res := crossScreenResult{
		FileCount:  n,
		TotalPairs: n * (n - 1) / 2,
	}
	if n == 0 {
		res.Digest = computeCrossScreenDigest(res)
		return res
	}

	// Union-Find helpers for duplicate clusters and template families.
	makeUF := func(size int) ([]int, func(int) int, func(int, int)) {
		parent := make([]int, size)
		for i := range parent {
			parent[i] = i
		}
		var find func(int) int
		find = func(x int) int {
			for parent[x] != x {
				parent[x] = parent[parent[x]]
				x = parent[x]
			}
			return x
		}
		union := func(a, b int) {
			ra, rb := find(a), find(b)
			if ra != rb {
				if ra < rb {
					parent[rb] = ra
				} else {
					parent[ra] = rb
				}
			}
		}
		return parent, find, union
	}

	_, dupFind, dupUnion := makeUF(n)
	_, famFind, famUnion := makeUF(n)

	var dupPairs []duplicatePair
	dupFileSet := map[string]bool{}

	for i := 0; i < n; i++ {
		a := sorted[i]
		for j := i + 1; j < n; j++ {
			b := sorted[j]
			res.ComparedPairs++

			// 1. Duplicate / reformatted / near-duplicate screening.
			switch {
			case a.SHA256 != "" && a.SHA256 == b.SHA256:
				dupPairs = append(dupPairs, duplicatePair{FileA: a.FileID, FileB: b.FileID, Kind: "dup_exact_sha256", Hamming: 0, Jaccard: 1.0})
				dupUnion(i, j)
				dupFileSet[a.FileID], dupFileSet[b.FileID] = true, true
			case a.NormTextHash != "" && a.NormTextHash == b.NormTextHash:
				dupPairs = append(dupPairs, duplicatePair{FileA: a.FileID, FileB: b.FileID, Kind: "dup_reformatted_copy", Hamming: 0, Jaccard: 1.0})
				dupUnion(i, j)
				dupFileSet[a.FileID], dupFileSet[b.FileID] = true, true
			case len(a.Shingles) >= 8 && len(b.Shingles) >= 8:
				ham := hamming64(a.SimHash64, b.SimHash64)
				if ham <= 6 {
					jac := shingleJaccard(a.Shingles, b.Shingles)
					if jac >= 0.85 && a.SemanticSig == b.SemanticSig && !isNormalMultiPeriodPair(a, b) {
						dupPairs = append(dupPairs, duplicatePair{FileA: a.FileID, FileB: b.FileID, Kind: "dup_near_copy", Hamming: ham, Jaccard: jac})
						dupUnion(i, j)
						dupFileSet[a.FileID], dupFileSet[b.FileID] = true, true
					}
				}
			}

			// 2. Same-template family clustering (robust to extra blank paragraphs).
			// Skip contracts from delivery template family clustering.
			if (a.RoleMask&roleContract) != 0 || (b.RoleMask&roleContract) != 0 {
				continue
			}
			sameLayout := a.LayoutHash != "" && a.LayoutHash == b.LayoutHash && len(a.Units) >= 2 && len(b.Units) >= 2
			sameHeader := len(a.HeaderSig) >= 3 && len(b.HeaderSig) >= 3 &&
				((a.RoleMask&b.RoleMask) != 0 || (len(a.HeaderSig) >= 4 && len(b.HeaderSig) >= 4)) &&
				headerSigJaccard(a.HeaderSig, b.HeaderSig) >= 0.75
			if sameLayout || sameHeader {
				famUnion(i, j)
			}
		}
	}

	mandatoryMap := map[string]crossUnitRef{}
	addMandatory := func(u crossUnitRef) {
		if u.FileID == "" || u.Unit <= 0 {
			return
		}
		k := fmt.Sprintf("%s#%d", u.FileID, u.Unit)
		if _, ok := mandatoryMap[k]; !ok {
			mandatoryMap[k] = u
		}
	}

	// Build duplicate clusters.
	dupMembers := map[int][]int{}
	for i := 0; i < n; i++ {
		r := dupFind(i)
		dupMembers[r] = append(dupMembers[r], i)
	}
	var dupRoots []int
	for r, members := range dupMembers {
		if len(members) > 1 {
			dupRoots = append(dupRoots, r)
		}
	}
	sort.Ints(dupRoots)

	dupPairsByRoot := map[int][]duplicatePair{}
	idxByID := map[string]int{}
	for i, p := range sorted {
		idxByID[p.FileID] = i
	}
	for _, dp := range dupPairs {
		r := dupFind(idxByID[dp.FileA])
		dupPairsByRoot[r] = append(dupPairsByRoot[r], dp)
	}

	for _, r := range dupRoots {
		members := dupMembers[r]
		pairs := dupPairsByRoot[r]
		kind := "dup_near_copy"
		for _, dp := range pairs {
			if dp.Kind == "dup_exact_sha256" {
				kind = "dup_exact_sha256"
				break
			}
			if dp.Kind == "dup_reformatted_copy" {
				kind = "dup_reformatted_copy"
			}
		}
		var fids []string
		var mUnits []crossUnitRef
		for _, idx := range members {
			p := sorted[idx]
			fids = append(fids, p.FileID)
			ref := firstNonEmptyUnitRef(p)
			mUnits = append(mUnits, ref)
			addMandatory(ref)
		}
		res.DuplicateClusters = append(res.DuplicateClusters, duplicateCluster{
			Kind:           kind,
			FileIDs:        fids,
			Pairs:          pairs,
			MandatoryUnits: mUnits,
		})
		res.BlocksSilentPass = true
		res.ManualReviewRequired = true
		res.Reasons = append(res.Reasons, fmt.Sprintf("发现疑似重复/改名重交文件簇（%s）：%s", kind, strings.Join(fids, ", ")))
	}

	// Build same-template family diff matrices.
	famMembers := map[int][]int{}
	for i := 0; i < n; i++ {
		r := famFind(i)
		famMembers[r] = append(famMembers[r], i)
	}
	var famRoots []int
	for r, members := range famMembers {
		if len(members) > 1 {
			famRoots = append(famRoots, r)
		}
	}
	sort.Ints(famRoots)

	familyFileSet := map[string]bool{}
	for fi, r := range famRoots {
		members := famMembers[r]
		fam := buildFamilyDiffMatrix(fmt.Sprintf("F%02d", fi+1), sorted, members, dupFileSet)
		res.Families = append(res.Families, fam)
		for _, fid := range fam.FileIDs {
			familyFileSet[fid] = true
		}
		for _, mu := range fam.MandatoryUnits {
			addMandatory(mu)
		}
		if fam.Classification == "family_duplicate_period" || fam.Classification == "family_outlier" {
			res.BlocksSilentPass = true
			res.ManualReviewRequired = true
			res.Reasons = append(res.Reasons, fmt.Sprintf("同模板文件族 %s 检出 %s（%s）", fam.FamilyID, fam.Classification, strings.Join(fam.FileIDs, ", ")))
		}
	}

	// Build 3-file multi-hop alias graph (including contract aliases) and run 3-tier obligation matching.
	allAliasProfiles := sorted
	allExtraOpen := extraOpen
	if len(contractProfiles) > 0 {
		allAliasProfiles = make([]fileFactProfile, 0, len(sorted)+len(contractProfiles))
		allAliasProfiles = append(allAliasProfiles, sorted...)
		allAliasProfiles = append(allAliasProfiles, contractProfiles...)
		allExtraOpen = append([]obligationRef(nil), extraOpen...)
		for _, cp := range contractProfiles {
			allExtraOpen = append(allExtraOpen, cp.OpenRefs...)
		}
	}
	graph := buildAliasGraph(allAliasProfiles, extraAliases)
	res.Obligations = matchObligations(sorted, graph, allExtraOpen, extraProvided)
	for _, u := range res.Obligations.MandatoryUnits {
		addMandatory(u)
	}
	if len(res.Obligations.Conflicts) > 0 {
		res.BlocksSilentPass = true
		res.ManualReviewRequired = true
		res.Reasons = append(res.Reasons, fmt.Sprintf("跨文件核验检出 %d 处矛盾桥接（conflict_bridge）", len(res.Obligations.Conflicts)))
	}
	if len(res.Obligations.AmbiguousBridges) > 0 {
		res.BlocksSilentPass = true
		res.ManualReviewRequired = true
		res.Reasons = append(res.Reasons, fmt.Sprintf("跨文件核验检出 %d 处过期/冲突别名或候选歧义（需人工复核）", len(res.Obligations.AmbiguousBridges)))
	}
	if len(res.Obligations.OrphanNegative) > 0 {
		res.BlocksSilentPass = true
		res.ManualReviewRequired = true
		res.Reasons = append(res.Reasons, fmt.Sprintf("发现 %d 条未匹配负面记录（取消/失败/延期）", len(res.Obligations.OrphanNegative)))
	}

	// Collect files participating in any match/conflict/ambiguity/family/duplicate cluster.
	matchedFiles := map[string]bool{}
	for fid := range dupFileSet {
		matchedFiles[fid] = true
	}
	for fid := range familyFileSet {
		matchedFiles[fid] = true
	}
	for _, list := range [][]crossBridge{res.Obligations.Matches, res.Obligations.Conflicts, res.Obligations.AmbiguousBridges} {
		for _, b := range list {
			for _, u := range b.Chain {
				matchedFiles[u.FileID] = true
			}
		}
	}
	for _, p := range sorted {
		if (p.RoleMask & roleContract) != 0 {
			continue
		}
		if !matchedFiles[p.FileID] {
			res.UnmatchedFiles = append(res.UnmatchedFiles, p.FileID)
		}
	}

	res.MandatoryUnits = sortedCrossUnitRefs(mandatoryMap)
	res.Digest = computeCrossScreenDigest(res)
	return res
}

func buildFamilyDiffMatrix(familyID string, sorted []fileFactProfile, members []int, dupFileSet map[string]bool) familyDiffMatrix {
	fam := familyDiffMatrix{
		FamilyID:       familyID,
		Classification: "normal_multi_period",
	}

	// Set-based shared skeleton: unit digests present in ALL members of the family.
	digestCounts := map[string]int{}
	for _, idx := range members {
		p := sorted[idx]
		fam.FileIDs = append(fam.FileIDs, p.FileID)
		seenInFile := map[string]bool{}
		for _, d := range p.UnitDigests {
			if d != "" && !seenInFile[d] {
				seenInFile[d] = true
				digestCounts[d]++
			}
		}
	}
	shared := map[string]bool{}
	for d, cnt := range digestCounts {
		if cnt == len(members) {
			shared[d] = true
		}
	}
	fam.SharedSkeletonUnits = len(shared)

	mandatory := map[string]crossUnitRef{}
	addM := func(u crossUnitRef) {
		if u.FileID == "" || u.Unit <= 0 {
			return
		}
		k := fmt.Sprintf("%s#%d", u.FileID, u.Unit)
		mandatory[k] = u
	}

	// Build variant rows (skeleton stripped) & detect outliers.
	anomalyPeriods := map[string][]struct {
		fileID string
		period crossPeriod
		unit   crossUnitRef
	}{}

	for _, idx := range members {
		p := sorted[idx]
		row := familyVariantRow{
			FileID:      p.FileID,
			FileName:    p.FileName,
			Period:      p.Period,
			Subject:     p.Subject,
			Slot:        p.Slot,
			Identifiers: p.Identifiers,
		}
		for ui, u := range p.Units {
			d := p.UnitDigests[ui]
			if d == "" || shared[d] {
				continue
			}
			row.VariantUnits = append(row.VariantUnits, crossUnitRef{
				FileID:   p.FileID,
				FileName: p.FileName,
				Unit:     u.Unit,
				Locator:  u.Locator,
				Quote:    truncateRunes(strings.TrimSpace(u.Text), 120),
			})
		}
		fam.VariantRows = append(fam.VariantRows, row)

		// Clock inversion outlier check (strictly per-visit scoped; bind same-visit mode unit when present).
		for _, ck := range p.Clocks {
			if ck.Inverted {
				ref := crossUnitRef{FileID: p.FileID, FileName: p.FileName, Unit: ck.Unit, Locator: ck.Locator, Quote: truncateRunes(ck.Quote, 120)}
				out := familyOutlier{
					FileID: p.FileID,
					Kind:   "clock_inversion",
					Reason: ck.InversionBy,
					Unit:   ref,
				}
				if ck.ModeUnit > 0 && ck.ModeUnit != ck.Unit {
					mRef := crossUnitRef{
						FileID:   p.FileID,
						FileName: p.FileName,
						Unit:     ck.ModeUnit,
						Locator:  ck.ModeLocator,
						Quote:    truncateRunes(ck.ModeQuote, 120),
					}
					out.ModeUnit = &mRef
					addM(mRef)
				}
				fam.Outliers = append(fam.Outliers, out)
				addM(ref)
			}
		}

		// Collect non-trivial anomalies for frozen-repeated-anomaly detection across periods.
		for _, a := range p.Anomalies {
			ref := crossUnitRef{FileID: p.FileID, FileName: p.FileName, Unit: a.Unit, Locator: a.Locator, Quote: truncateRunes(a.Quote, 120)}
			anomalyPeriods[a.Norm] = append(anomalyPeriods[a.Norm], struct {
				fileID string
				period crossPeriod
				unit   crossUnitRef
			}{p.FileID, p.Period, ref})
		}
	}

	// Detect frozen repeated anomalies across >= 2 distinct periods in the same family.
	var anomalyKeys []string
	for k := range anomalyPeriods {
		anomalyKeys = append(anomalyKeys, k)
	}
	sort.Strings(anomalyKeys)
	for _, k := range anomalyKeys {
		occ := anomalyPeriods[k]
		if len(occ) < 2 {
			continue
		}
		hasDistinctPeriod := false
		for i := 0; i < len(occ) && !hasDistinctPeriod; i++ {
			for j := i + 1; j < len(occ); j++ {
				if occ[i].fileID != occ[j].fileID && occ[i].period.HasDate && occ[j].period.HasDate && !periodsOverlap(occ[i].period, occ[j].period) {
					hasDistinctPeriod = true
					break
				}
			}
		}
		if hasDistinctPeriod {
			for _, o := range occ {
				fam.Outliers = append(fam.Outliers, familyOutlier{
					FileID: o.fileID,
					Kind:   "frozen_anomaly",
					Reason: "不同周期的同模板报告出现逐字一致的异常描述，疑似复制粘贴未更新。",
					Unit:   o.unit,
				})
				addM(o.unit)
			}
		}
	}

	// Detect duplicate-period / duplicate-record collisions within the family.
	hasDupPeriod := false
	for i := 0; i < len(members); i++ {
		a := sorted[members[i]]
		idsA := profileRecordIDs(a)
		for j := i + 1; j < len(members); j++ {
			b := sorted[members[j]]
			idsB := profileRecordIDs(b)

			sharedRecord := false
			for k := range idsA {
				if idsB[k] {
					sharedRecord = true
					break
				}
			}
			sameDateAndSubject := a.Period.HasDate && b.Period.HasDate &&
				a.Period.From.Equal(b.Period.From) && a.Period.To.Equal(b.Period.To) &&
				(a.Subject == "" || b.Subject == "" || a.Subject == b.Subject) &&
				(a.Slot == "" || b.Slot == "" || a.Slot == b.Slot) &&
				!isDistinctSameDaySession(a, b)
			bothDupCluster := dupFileSet[a.FileID] && dupFileSet[b.FileID]

			if sharedRecord || sameDateAndSubject || bothDupCluster {
				hasDupPeriod = true
				fam.ConflictPairs = append(fam.ConflictPairs, [2]string{a.FileID, b.FileID})
				addM(firstNonEmptyUnitRef(a))
				addM(firstNonEmptyUnitRef(b))
			}
		}
	}

	switch {
	case hasDupPeriod:
		fam.Classification = "family_duplicate_period"
		fam.ProtectedFromForgeryFlag = false
	case len(fam.Outliers) > 0:
		fam.Classification = "family_outlier"
		fam.ProtectedFromForgeryFlag = false
	default:
		fam.Classification = "normal_multi_period"
		fam.ProtectedFromForgeryFlag = true
	}

	fam.MandatoryUnits = sortedCrossUnitRefs(mandatory)
	return fam
}

func computeCrossScreenDigest(res crossScreenResult) string {
	summary := crossScreenSummaryRaw(res)
	return digest([]byte(pack(summary)))
}

func crossScreenSummaryRaw(res crossScreenResult) M {
	clusters := make([]M, 0, len(res.DuplicateClusters))
	for _, c := range res.DuplicateClusters {
		clusters = append(clusters, M{
			"kind":     c.Kind,
			"file_ids": c.FileIDs,
			"pairs":    len(c.Pairs),
		})
	}
	families := make([]M, 0, len(res.Families))
	for _, f := range res.Families {
		families = append(families, M{
			"family_id":                   f.FamilyID,
			"classification":              f.Classification,
			"protected_from_forgery_flag": f.ProtectedFromForgeryFlag,
			"file_ids":                    f.FileIDs,
			"shared_skeleton_units":       f.SharedSkeletonUnits,
			"conflict_pairs":              len(f.ConflictPairs),
			"outliers":                    len(f.Outliers),
		})
	}
	bridges := make([]M, 0, len(res.Obligations.Conflicts)+len(res.Obligations.AmbiguousBridges)+len(res.Obligations.Matches))
	for _, b := range res.Obligations.Conflicts {
		bridges = append(bridges, bridgeSummaryItem(b))
	}
	for _, b := range res.Obligations.AmbiguousBridges {
		bridges = append(bridges, bridgeSummaryItem(b))
	}
	for _, b := range res.Obligations.Matches {
		if len(b.Hops) > 0 || b.Tier == 3 {
			bridges = append(bridges, bridgeSummaryItem(b))
		}
	}
	mandatory := make([]M, 0, len(res.MandatoryUnits))
	for _, u := range res.MandatoryUnits {
		mandatory = append(mandatory, M{"file_id": u.FileID, "unit": u.Unit})
	}
	unmatched := res.UnmatchedFiles
	if unmatched == nil {
		unmatched = []string{}
	}
	return M{
		"file_count":             res.FileCount,
		"compared_pairs":         res.ComparedPairs,
		"total_pairs":            res.TotalPairs,
		"duplicate_clusters":     clusters,
		"families":               families,
		"unmatched_files":        unmatched,
		"bridges":                bridges,
		"bridge_evidence":        buildCrossBridgeEvidence(res),
		"matched_obligations":    len(res.Obligations.Matches),
		"conflict_bridges":       len(res.Obligations.Conflicts),
		"ambiguous_bridges":      len(res.Obligations.AmbiguousBridges),
		"unmatched_open_count":   len(res.Obligations.UnmatchedOpen),
		"orphan_negative_count":  len(res.Obligations.OrphanNegative),
		"mandatory_units":        mandatory,
		"blocks_silent_pass":     res.BlocksSilentPass,
		"manual_review_required": res.ManualReviewRequired,
	}
}

func makeBridgeHop(u crossUnitRef, role string) M {
	return M{
		"file_id":       u.FileID,
		"file_name":     u.FileName,
		"unit":          u.Unit,
		"locator_label": u.Locator,
		"quote":         u.Quote,
		"role":          role,
	}
}

func buildBridgeHops(b crossBridge) []M {
	hops := make([]M, 0, 1+len(b.Hops)+1+len(b.Candidates))
	if b.Source.FileID != "" {
		hops = append(hops, makeBridgeHop(b.Source, "source"))
	}
	for _, h := range b.Hops {
		hops = append(hops, makeBridgeHop(crossUnitRef{
			FileID:   h.FileID,
			FileName: h.FileName,
			Unit:     h.Unit,
			Locator:  h.Locator,
			Quote:    h.Quote,
		}, "alias"))
	}
	if b.Target != nil && b.Target.FileID != "" {
		hops = append(hops, makeBridgeHop(*b.Target, "target"))
	} else if len(b.Candidates) > 0 {
		for _, c := range b.Candidates {
			if c.FileID != "" {
				hops = append(hops, makeBridgeHop(c, "candidate"))
			}
		}
	}
	return hops
}

func buildCrossBridgeEvidence(res crossScreenResult) []M {
	evidence := make([]M, 0, len(res.Obligations.Conflicts)+len(res.Obligations.AmbiguousBridges)+len(res.DuplicateClusters)+len(res.Obligations.Matches))
	addEntry := func(label, kind, fromID, toID, loc, quote, status string, hops []M) {
		if fromID == "" {
			return
		}
		if toID == "" {
			toID = fromID
		}
		if hops == nil {
			hops = []M{}
		}
		item := M{
			"id":           fmt.Sprintf("bridge-%d", len(evidence)+1),
			"label":        label,
			"kind":         kind,
			"from_file_id": fromID,
			"to_file_id":   toID,
			"status":       status,
			"hops":         hops,
		}
		if loc != "" {
			item["locator_label"] = loc
		}
		if quote != "" {
			item["quote"] = quote
		}
		evidence = append(evidence, item)
	}
	for _, b := range res.Obligations.Conflicts {
		toID := b.Source.FileID
		if b.Target != nil && b.Target.FileID != "" {
			toID = b.Target.FileID
		} else if len(b.Chain) > 1 {
			toID = b.Chain[len(b.Chain)-1].FileID
		}
		addEntry("跨文件矛盾桥接", b.Kind, b.Source.FileID, toID, b.Source.Locator, b.Reason, "conflict", buildBridgeHops(b))
	}
	for _, b := range res.Obligations.AmbiguousBridges {
		toID := b.Source.FileID
		if b.Target != nil && b.Target.FileID != "" {
			toID = b.Target.FileID
		} else if len(b.Chain) > 1 {
			toID = b.Chain[len(b.Chain)-1].FileID
		}
		lbl := "跨文件待核桥接"
		if b.Kind == "expired_alias_ambiguity" {
			lbl = "别名映射有效期待核"
		} else if b.Kind == "ambiguous_alias" {
			lbl = "别名映射存在冲突"
		}
		addEntry(lbl, b.Kind, b.Source.FileID, toID, b.Source.Locator, b.Reason, "uncertain", buildBridgeHops(b))
	}
	for _, dup := range res.DuplicateClusters {
		if len(dup.FileIDs) >= 2 {
			hops := make([]M, 0, len(dup.MandatoryUnits))
			for _, u := range dup.MandatoryUnits {
				hops = append(hops, makeBridgeHop(u, "duplicate"))
			}
			loc := ""
			if len(dup.MandatoryUnits) > 0 {
				loc = dup.MandatoryUnits[0].Locator
			}
			addEntry("疑似重复/改名重交文件", dup.Kind, dup.FileIDs[0], dup.FileIDs[1], loc, fmt.Sprintf("检出重复文件簇（%s）：%s", dup.Kind, strings.Join(dup.FileIDs, ", ")), "conflict", hops)
		}
	}
	for _, b := range res.Obligations.Matches {
		if len(b.Hops) > 0 || b.Tier == 3 {
			toID := b.Source.FileID
			if b.Target != nil && b.Target.FileID != "" {
				toID = b.Target.FileID
			}
			addEntry("跨文件多跳关联", b.Kind, b.Source.FileID, toID, b.Source.Locator, b.Reason, "matched", buildBridgeHops(b))
		}
	}
	return evidence
}

func bridgeSummaryItem(b crossBridge) M {
	chain := make([]M, 0, len(b.Chain))
	for _, u := range b.Chain {
		chain = append(chain, M{"file_id": u.FileID, "unit": u.Unit})
	}
	return M{
		"kind":                   b.Kind,
		"tier":                   b.Tier,
		"score":                  b.Score,
		"verdict":                b.Verdict,
		"chain":                  chain,
		"reason":                 b.Reason,
		"manual_review_required": b.ManualReviewRequired,
		"blocks_silent_pass":     b.BlocksSilentPass,
	}
}

// crossScreenSummary produces compact deterministic coverage metadata suitable
// for audit persistence, strictDigest binding, and Stage-3 synthesis assembly.
func crossScreenSummary(result crossScreenResult) M {
	out := crossScreenSummaryRaw(result)
	d := result.Digest
	if d == "" {
		d = digest([]byte(pack(out)))
	}
	out["digest"] = d
	return out
}
