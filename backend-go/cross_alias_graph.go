package main

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// aliasEdge represents a typed, temporally-scoped entity/code mapping extracted
// from a frozen source unit (or Stage-1 verbatim-verified tag).
type aliasEdge struct {
	FromRaw   string    `json:"from_raw"`
	ToRaw     string    `json:"to_raw"`
	FromNorm  string    `json:"from_norm"`
	ToNorm    string    `json:"to_norm"`
	Kind      string    `json:"kind"` // exact_alias | code_mapping | rename | parent_child
	ValidFrom time.Time `json:"valid_from,omitempty"`
	ValidTo   time.Time `json:"valid_to,omitempty"`
	Status    string    `json:"status"` // active | expired | superseded | draft_or_example | invalid_validity
	FileID    string    `json:"file_id"`
	FileName  string    `json:"file_name,omitempty"`
	Unit      int       `json:"unit"`
	Locator   string    `json:"locator_label,omitempty"`
	Quote     string    `json:"quote"`
}

// AliasEdge is an exported alias for cross-file interface consistency.
type AliasEdge = aliasEdge

// aliasResolution is the deterministic output of bounded cycle-safe BFS over aliasGraph.
type aliasResolution struct {
	QueryNorm            string        `json:"query_norm"`
	ClaimPeriod          crossPeriod   `json:"claim_period"`
	Status               string        `json:"status"` // valid_bridge | expired_alias_ambiguity | ambiguous_alias | not_found
	Targets              []string      `json:"targets,omitempty"`
	Paths                [][]aliasEdge `json:"paths,omitempty"`
	PartialPaths         [][]aliasEdge `json:"partial_paths,omitempty"`
	ExpiredPaths         [][]aliasEdge `json:"expired_paths,omitempty"`
	ConflictTargets      []string      `json:"conflict_targets,omitempty"`
	Reason               string        `json:"reason,omitempty"`
	ManualReviewRequired bool          `json:"manual_review_required"`
	BlocksSilentPass     bool          `json:"blocks_silent_pass"`
}

type aliasGraph struct {
	edges []aliasEdge
	adj   map[string][]aliasEdge
	seen  map[string]bool
}

const defaultAliasMaxHops = 3

var (
	aliasCodeTokenRe      = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9._-]*[0-9][A-Za-z0-9._-]*$`)
	aliasEqRe             = regexp.MustCompile(`([A-Za-z0-9\p{Han}_-]{2,32})\s*(?:=|＝|->|→|=>|⇒)\s*([A-Za-z0-9\p{Han}._-]{2,32})`)
	aliasVerbRe           = regexp.MustCompile(`([A-Za-z0-9\p{Han}_-]{2,24})\s*(?:别名(?:为|是)?|简称(?:为|是)?|对应的?(?:编号|编码|代码|资产编号|设备编号|系统编号|实例编号|设备|资产|系统|实例|主机)?(?:为|是)?|映射(?:为|至)?|更名为|改名为|原名(?:为)?)\s*[：:]?\s*([A-Za-z0-9\p{Han}._-]{2,32})`)
	aliasParenRe          = regexp.MustCompile(`([A-Za-z0-9\p{Han}_-]{2,24})\s*[（(]\s*(?:(?:简称|别名|编号|编码|代码|ID|资产编号|设备编号|系统编号|以下简称)[：:\s]*)?([A-Za-z0-9\p{Han}._-]{2,32})\s*[）)]`)
	aliasYearlessPeriodRe = regexp.MustCompile(`(?:(?:自|从)\s*[0-9]{1,2}\s*月(?:\s*[0-9]{1,2}\s*[日号]?)?\s*(?:起|开始|生效)|(?:至|截至|截止至?)\s*[0-9]{1,2}\s*月(?:\s*[0-9]{1,2}\s*[日号]?)?\s*(?:止|前有效|前)?|(?:有效期|有效期间|生效期|适用期)[：:\s为]*(?:第\s*[一二三四1-4]\s*季度?|Q\s*[1-4]|[0-9]{1,2}\s*月))`)
)

type aliasPeriodToken struct {
	start   time.Time
	end     time.Time
	invalid bool
	kind    string // date | quarter | half_year | month | year | bare_year
	raw     string
}

type locatedAliasPeriodToken struct {
	tok   aliasPeriodToken
	start int
	end   int
}

var (
	aliasUpperPrefixCues = []string{
		"有效期间至", "有效截止至", "有效期至", "有效截止", "有效截至", "有效至",
		"截止日期", "截止时间", "截至日期", "截止至", "截止", "截至",
		"失效日期", "失效时间", "到期日期", "到期时间", "到期日", "终止日期", "终止时间", "止于", "至",
	}
	aliasUpperSuffixCues = []string{
		"之前有效", "前有效", "截止", "截至", "失效", "到期", "止",
	}
	aliasLowerPrefixCues = []string{
		"生效日期", "生效时间", "生效年度", "起始日期", "起始时间", "起始年度",
		"启用日期", "启用时间", "开始日期", "开始时间", "起于", "自", "从",
	}
	aliasLowerSuffixCues = []string{
		"起生效", "开始生效", "起开始", "开始", "生效", "起",
	}
	aliasBoundedPrefixCues = []string{
		"有效期间", "有效年度", "有效周期", "有效时间", "有效期",
		"生效期间", "生效期", "适用期间", "适用年度", "适用周期", "适用期",
	}
	aliasBoundedSuffixCues = []string{
		"期间有效", "内有效", "有效", "适用",
	}
	aliasExplicitValidityCues = []string{
		"有效期间至", "有效截止至", "有效期至", "有效截止", "有效截至", "有效至",
		"有效期间", "有效年度", "有效周期", "有效时间", "有效期",
		"生效日期", "生效时间", "生效期间", "生效年度", "生效期",
		"起始日期", "起始时间", "起始年度", "启用日期", "启用时间", "开始日期", "开始时间",
		"截止日期", "截止时间", "截至日期", "截止至", "截至",
		"失效日期", "失效时间", "到期日期", "到期时间", "到期日", "终止日期", "终止时间",
		"适用期间", "适用年度", "适用周期", "适用期",
	}
	aliasIndefiniteMarkers = []string{
		"长期有效", "长期", "永久有效", "永久", "无期限", "无限期", "不限", "持续有效", "一直有效",
		"本合同期内", "合同期内", "项目期内", "服务期内", "有效",
	}
)

func normalizeAliasValidityText(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch {
		case r >= '０' && r <= '９':
			b.WriteRune('0' + (r - '０'))
		case r >= 'Ａ' && r <= 'Ｚ':
			b.WriteRune('A' + (r - 'Ａ'))
		case r >= 'ａ' && r <= 'ｚ':
			b.WriteRune('a' + (r - 'ａ'))
		case r == '：':
			b.WriteByte(':')
		case r == '－' || r == '−':
			b.WriteByte('-')
		case r == '／':
			b.WriteByte('/')
		case r == '．':
			b.WriteByte('.')
		case r == '～':
			b.WriteByte('~')
		case r == '\n' || r == '\r':
			b.WriteRune(r)
		case unicode.IsSpace(r):
			b.WriteByte(' ')
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

func isASCIIDigit(b byte) bool {
	return b >= '0' && b <= '9'
}

func isASCIIAlpha(b byte) bool {
	return (b >= 'A' && b <= 'Z') || (b >= 'a' && b <= 'z')
}

func isASCIIAlphaNum(b byte) bool {
	return isASCIIDigit(b) || isASCIIAlpha(b)
}

func skipASCIISpaces(s string, i int) int {
	for i < len(s) && s[i] == ' ' {
		i++
	}
	return i
}

func readASCIIDigits(s string, i int) (val int, digits int, next int) {
	start := i
	for i < len(s) && isASCIIDigit(s[i]) {
		i++
	}
	if i == start {
		return 0, 0, start
	}
	v, err := strconv.Atoi(s[start:i])
	if err != nil {
		return -1, i - start, i
	}
	return v, i - start, i
}

func looksLikeYearStart(s string, pos int) bool {
	if pos+4 > len(s) {
		return false
	}
	if !((s[pos] == '1' && s[pos+1] == '9') || (s[pos] == '2' && s[pos+1] == '0')) {
		return false
	}
	if !isASCIIDigit(s[pos+2]) || !isASCIIDigit(s[pos+3]) {
		return false
	}
	if pos+4 < len(s) && isASCIIDigit(s[pos+4]) {
		return false
	}
	return true
}

func looksLikeYearPeriodAhead(s string, pos int) bool {
	if !looksLikeYearStart(s, pos) {
		return false
	}
	j := skipASCIISpaces(s, pos+4)
	if j >= len(s) {
		return false
	}
	return strings.HasPrefix(s[j:], "年") || s[j] == '-' || s[j] == '/' || s[j] == '.' || s[j] == 'Q' || s[j] == 'q'
}

func isValidCalendarDate(y, m, d int) (time.Time, bool) {
	if y < 1900 || y > 2100 || m < 1 || m > 12 || d < 1 || d > 31 {
		return time.Time{}, false
	}
	t := time.Date(y, time.Month(m), d, 0, 0, 0, 0, time.UTC)
	if t.Year() != y || int(t.Month()) != m || t.Day() != d {
		return time.Time{}, false
	}
	return t, true
}

func quarterRange(yr, q int) (time.Time, time.Time) {
	start := time.Date(yr, time.Month((q-1)*3+1), 1, 0, 0, 0, 0, time.UTC)
	end := start.AddDate(0, 3, -1)
	return start, end
}

func parseQuarterAfterYear(s string, k int, yr int, pos int) (aliasPeriodToken, int, bool) {
	if k >= len(s) {
		return aliasPeriodToken{}, 0, false
	}
	// Q-style: Q1..Q4, q1..q4, optional spaces, optional 季度/季
	if s[k] == 'Q' || s[k] == 'q' {
		k2 := skipASCIISpaces(s, k+1)
		if k2 < len(s) && isASCIIDigit(s[k2]) {
			q, _, k3 := readASCIIDigits(s, k2)
			endIdx := k3
			k4 := skipASCIISpaces(s, k3)
			if strings.HasPrefix(s[k4:], "季度") {
				endIdx = k4 + len("季度")
			} else if strings.HasPrefix(s[k4:], "季") {
				endIdx = k4 + len("季")
			}
			if q >= 1 && q <= 4 {
				st, ed := quarterRange(yr, q)
				return aliasPeriodToken{start: st, end: ed, kind: "quarter", raw: s[pos:endIdx]}, endIdx, true
			}
			return aliasPeriodToken{invalid: true, kind: "quarter", raw: s[pos:endIdx]}, endIdx, true
		}
		// Chinese numeral right after Q (e.g. Q一)
		if r, size := utf8.DecodeRuneInString(s[k2:]); size > 0 {
			if q, ok := chineseQuarterNumeral(r); ok {
				endIdx := k2 + size
				if q >= 1 && q <= 4 {
					st, ed := quarterRange(yr, q)
					return aliasPeriodToken{start: st, end: ed, kind: "quarter", raw: s[pos:endIdx]}, endIdx, true
				}
				return aliasPeriodToken{invalid: true, kind: "quarter", raw: s[pos:endIdx]}, endIdx, true
			}
		}
		return aliasPeriodToken{}, 0, false
	}

	// Chinese "第 [一二三四五六七八九十0-9] 季(度)"
	if strings.HasPrefix(s[k:], "第") {
		k2 := skipASCIISpaces(s, k+len("第"))
		q := -1
		k3 := k2
		if k2 < len(s) && isASCIIDigit(s[k2]) {
			q, _, k3 = readASCIIDigits(s, k2)
		} else if r, size := utf8.DecodeRuneInString(s[k2:]); size > 0 {
			if v, ok := chineseQuarterNumeral(r); ok {
				q = v
				k3 = k2 + size
			}
		}
		if q >= 0 {
			k4 := skipASCIISpaces(s, k3)
			endIdx := 0
			if strings.HasPrefix(s[k4:], "季度") {
				endIdx = k4 + len("季度")
			} else if strings.HasPrefix(s[k4:], "季") {
				endIdx = k4 + len("季")
			}
			if endIdx > 0 {
				if q >= 1 && q <= 4 {
					st, ed := quarterRange(yr, q)
					return aliasPeriodToken{start: st, end: ed, kind: "quarter", raw: s[pos:endIdx]}, endIdx, true
				}
				return aliasPeriodToken{invalid: true, kind: "quarter", raw: s[pos:endIdx]}, endIdx, true
			}
		}
	}

	// Short Chinese "[一二三四]季度"
	if r, size := utf8.DecodeRuneInString(s[k:]); size > 0 {
		if q, ok := chineseQuarterNumeral(r); ok {
			k2 := skipASCIISpaces(s, k+size)
			if strings.HasPrefix(s[k2:], "季度") {
				endIdx := k2 + len("季度")
				if q >= 1 && q <= 4 {
					st, ed := quarterRange(yr, q)
					return aliasPeriodToken{start: st, end: ed, kind: "quarter", raw: s[pos:endIdx]}, endIdx, true
				}
				return aliasPeriodToken{invalid: true, kind: "quarter", raw: s[pos:endIdx]}, endIdx, true
			}
		}
	}

	// Half-year: 上半年 / 下半年
	if strings.HasPrefix(s[k:], "上半年") {
		endIdx := k + len("上半年")
		return aliasPeriodToken{
			start: time.Date(yr, 1, 1, 0, 0, 0, 0, time.UTC),
			end:   time.Date(yr, 6, 30, 0, 0, 0, 0, time.UTC),
			kind:  "half_year",
			raw:   s[pos:endIdx],
		}, endIdx, true
	}
	if strings.HasPrefix(s[k:], "下半年") {
		endIdx := k + len("下半年")
		return aliasPeriodToken{
			start: time.Date(yr, 7, 1, 0, 0, 0, 0, time.UTC),
			end:   time.Date(yr, 12, 31, 0, 0, 0, 0, time.UTC),
			kind:  "half_year",
			raw:   s[pos:endIdx],
		}, endIdx, true
	}

	return aliasPeriodToken{}, 0, false
}

func chineseQuarterNumeral(r rune) (int, bool) {
	switch r {
	case '一':
		return 1, true
	case '二':
		return 2, true
	case '三':
		return 3, true
	case '四':
		return 4, true
	case '五':
		return 5, true
	case '六':
		return 6, true
	case '七':
		return 7, true
	case '八':
		return 8, true
	case '九':
		return 9, true
	case '十':
		return 10, true
	case '零', '〇':
		return 0, true
	default:
		return 0, false
	}
}

// scanAliasPeriodToken parses a single date/period token starting at byte offset pos
// in normalized text s, strictly from MOST specific (full calendar date) to LEAST
// specific (quarter / half-year -> year-month -> year -> bare year), validating real
// calendar dates and flagging invalid dates/months/quarters instead of silently
// truncating to year bounds.
func scanAliasPeriodToken(s string, pos int) (aliasPeriodToken, int, bool) {
	if !looksLikeYearStart(s, pos) {
		return aliasPeriodToken{}, 0, false
	}
	if pos > 0 && isASCIIAlphaNum(s[pos-1]) {
		return aliasPeriodToken{}, 0, false
	}
	// Never mistake asset/ticket identifiers like WO-2026-99 or ID_2026_01 for dates.
	if pos >= 2 && (s[pos-1] == '-' || s[pos-1] == '_') && isASCIIAlpha(s[pos-2]) {
		return aliasPeriodToken{}, 0, false
	}

	yr, err := strconv.Atoi(s[pos : pos+4])
	if err != nil || yr < 1900 || yr > 2100 {
		return aliasPeriodToken{}, 0, false
	}

	afterYear := pos + 4
	j := skipASCIISpaces(s, afterYear)

	// 1. Chinese "YYYY年 ..." forms: full date -> quarter/half-year -> year-month -> bare YYYY年(度)
	if strings.HasPrefix(s[j:], "年") {
		afterNian := j + len("年")
		k := skipASCIISpaces(s, afterNian)

		if tok, endIdx, ok := parseQuarterAfterYear(s, k, yr, pos); ok {
			return tok, endIdx, true
		}

		if k < len(s) && isASCIIDigit(s[k]) {
			m, _, k2 := readASCIIDigits(s, k)
			k3 := skipASCIISpaces(s, k2)
			if strings.HasPrefix(s[k3:], "月") {
				afterMonth := k3 + len("月")
				k4 := skipASCIISpaces(s, afterMonth)
				if k4 < len(s) && isASCIIDigit(s[k4]) && !looksLikeYearPeriodAhead(s, k4) {
					d, _, k5 := readASCIIDigits(s, k4)
					k6 := skipASCIISpaces(s, k5)
					endIdx := k5
					if strings.HasPrefix(s[k6:], "日") {
						endIdx = k6 + len("日")
					} else if strings.HasPrefix(s[k6:], "号") {
						endIdx = k6 + len("号")
					}
					if t, valid := isValidCalendarDate(yr, m, d); valid {
						return aliasPeriodToken{start: t, end: t, kind: "date", raw: s[pos:endIdx]}, endIdx, true
					}
					return aliasPeriodToken{invalid: true, kind: "date", raw: s[pos:endIdx]}, endIdx, true
				}
				if m >= 1 && m <= 12 {
					st := time.Date(yr, time.Month(m), 1, 0, 0, 0, 0, time.UTC)
					ed := st.AddDate(0, 1, -1)
					return aliasPeriodToken{start: st, end: ed, kind: "month", raw: s[pos:afterMonth]}, afterMonth, true
				}
				return aliasPeriodToken{invalid: true, kind: "month", raw: s[pos:afterMonth]}, afterMonth, true
			}
		}

		endIdx := afterNian
		if strings.HasPrefix(s[afterNian:], "度") {
			endIdx = afterNian + len("度")
		}
		return aliasPeriodToken{
			start: time.Date(yr, 1, 1, 0, 0, 0, 0, time.UTC),
			end:   time.Date(yr, 12, 31, 0, 0, 0, 0, time.UTC),
			kind:  "year",
			raw:   s[pos:endIdx],
		}, endIdx, true
	}

	// 2. Quarter / half-year without "年": 2026Q1, 2026 Q2, 2026-Q2, 2026/Q1, 2026第一季度, 2026上半年
	if tok, endIdx, ok := parseQuarterAfterYear(s, j, yr, pos); ok {
		return tok, endIdx, true
	}
	if j < len(s) && (s[j] == '-' || s[j] == '/') {
		qPos := skipASCIISpaces(s, j+1)
		if qPos < len(s) && (s[qPos] == 'Q' || s[qPos] == 'q') {
			if tok, endIdx, ok := parseQuarterAfterYear(s, qPos, yr, pos); ok {
				return tok, endIdx, true
			}
		}
	}

	// 3. ASCII-separated YYYY[-/.]M([-/.]D)? (with optional spaces around separators)
	if j < len(s) && (s[j] == '-' || s[j] == '/' || s[j] == '.') {
		sep1 := s[j]
		k1 := skipASCIISpaces(s, j+1)
		// Guard: "2025-2026" is a range of two years, not year + invalid month 2026.
		if !(sep1 == '-' && looksLikeYearStart(s, k1)) && k1 < len(s) && isASCIIDigit(s[k1]) {
			m, _, k2 := readASCIIDigits(s, k1)
			k3 := skipASCIISpaces(s, k2)
			if k3 < len(s) && (s[k3] == '-' || s[k3] == '/' || s[k3] == '.') {
				sep2 := s[k3]
				k4 := skipASCIISpaces(s, k3+1)
				// Guard: "2026-01-2026-03" is a range of two year-months.
				if !(sep2 == '-' && looksLikeYearStart(s, k4)) {
					if k4 < len(s) && isASCIIDigit(s[k4]) {
						d, _, k5 := readASCIIDigits(s, k4)
						k6 := skipASCIISpaces(s, k5)
						endIdx := k5
						if strings.HasPrefix(s[k6:], "日") {
							endIdx = k6 + len("日")
						} else if strings.HasPrefix(s[k6:], "号") {
							endIdx = k6 + len("号")
						}
						if t, valid := isValidCalendarDate(yr, m, d); valid {
							return aliasPeriodToken{start: t, end: t, kind: "date", raw: s[pos:endIdx]}, endIdx, true
						}
						return aliasPeriodToken{invalid: true, kind: "date", raw: s[pos:endIdx]}, endIdx, true
					}
					// Trailing separator without day (e.g. "2026-02-") -> malformed date.
					return aliasPeriodToken{invalid: true, kind: "date", raw: s[pos : k3+1]}, k3 + 1, true
				}
			}
			// Year-Month (e.g. "2026-03", "2026/02", "2026.02", or "2026-03月")
			endIdx := k2
			if strings.HasPrefix(s[k3:], "月") {
				endIdx = k3 + len("月")
			}
			if m >= 1 && m <= 12 {
				st := time.Date(yr, time.Month(m), 1, 0, 0, 0, 0, time.UTC)
				ed := st.AddDate(0, 1, -1)
				return aliasPeriodToken{start: st, end: ed, kind: "month", raw: s[pos:endIdx]}, endIdx, true
			}
			return aliasPeriodToken{invalid: true, kind: "month", raw: s[pos:endIdx]}, endIdx, true
		}
	}

	// 4. Bare 4-digit year (accepted only with explicit cue, range, or dedicated validity column)
	return aliasPeriodToken{
		start: time.Date(yr, 1, 1, 0, 0, 0, 0, time.UTC),
		end:   time.Date(yr, 12, 31, 0, 0, 0, 0, time.UTC),
		kind:  "bare_year",
		raw:   s[pos:afterYear],
	}, afterYear, true
}

func scanAllAliasPeriodTokens(norm string) []locatedAliasPeriodToken {
	var out []locatedAliasPeriodToken
	for i := 0; i < len(norm); {
		if norm[i] == '1' || norm[i] == '2' {
			if tok, endIdx, ok := scanAliasPeriodToken(norm, i); ok {
				out = append(out, locatedAliasPeriodToken{tok: tok, start: i, end: endIdx})
				i = endIdx
				continue
			}
		}
		i++
	}
	return out
}

func isRangeSeparator(gap string) bool {
	g := strings.TrimSpace(gap)
	switch g {
	case "至", "到", "~", "—", "–", "-", "--", "——":
		return true
	}
	return false
}

func trimValidityPrefixDecorators(pre string) string {
	s := pre
	for {
		trimmed := strings.TrimRight(s, " :")
		trimmed = strings.TrimSuffix(trimmed, "为")
		if trimmed == s {
			return s
		}
		s = trimmed
	}
}

func hasAnySuffix(s string, suffixes []string) bool {
	for _, suf := range suffixes {
		if strings.HasSuffix(s, suf) {
			return true
		}
	}
	return false
}

func hasAnyPrefix(s string, prefixes []string) bool {
	for _, pre := range prefixes {
		if strings.HasPrefix(s, pre) {
			return true
		}
	}
	return false
}

func isIndefiniteValidityCell(norm string) bool {
	s := strings.TrimSpace(norm)
	if s == "" || s == "-" || s == "--" || s == "/" || s == "—" || s == "无" {
		return true
	}
	for _, m := range aliasIndefiniteMarkers {
		if s == m {
			return true
		}
	}
	return false
}

func hasExplicitIndefiniteCue(norm string) bool {
	for _, cue := range aliasExplicitValidityCues {
		idx := strings.Index(norm, cue)
		if idx < 0 {
			continue
		}
		rest := strings.TrimLeft(norm[idx+len(cue):], " :为")
		for _, m := range aliasIndefiniteMarkers {
			if strings.HasPrefix(rest, m) {
				return true
			}
		}
	}
	return false
}

func hasUnclearValidityCue(norm string) bool {
	if hasExplicitIndefiniteCue(norm) {
		return false
	}
	for _, cue := range aliasExplicitValidityCues {
		if strings.Contains(norm, cue) {
			return true
		}
	}
	return aliasYearlessPeriodRe.MatchString(norm)
}

var aliasStopWords = map[string]bool{
	"无": true, "否": true, "是": true, "正常": true, "异常": true, "合格": true, "不合格": true,
	"备注": true, "说明": true, "合计": true, "小计": true, "总计": true, "状态": true, "有效期": true,
	"有效": true, "无效": true, "已失效": true, "已过期": true, "已废止": true, "作废": true, "草稿": true,
	"示例": true, "样例": true, "模板": true, "名称": true, "编号": true, "代码": true, "编码": true,
	"系统名称": true, "设备名称": true, "资产编号": true, "设备编号": true, "巡检日期": true, "巡检时间": true,
	"到场时间": true, "离场时间": true, "异常项数": true, "执行记录编号": true, "工单号": true, "服务类型": true,
	"通过": true, "未通过": true, "已完成": true, "未完成": true, "已取消": true, "取消": true, "延期": true,
	"NA": true, "N.A": true, "NONE": true, "NULL": true, "TBD": true,
}

func normalizeEntityKey(s string) string {
	s = strings.TrimSpace(s)
	s = strings.Trim(s, "《》「」『』“”\"'‘’()（）[]【】,:：;；。")
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(s))
	lastSpace := false
	for _, r := range s {
		if r >= '０' && r <= '９' {
			r = '0' + (r - '０')
		} else if r >= 'Ａ' && r <= 'Ｚ' {
			r = 'A' + (r - 'Ａ')
		} else if r >= 'ａ' && r <= 'ｚ' {
			r = 'A' + (r - 'ａ')
		} else if r >= 'a' && r <= 'z' {
			r = r - 'a' + 'A'
		} else if unicode.IsSpace(r) {
			if !lastSpace && b.Len() > 0 {
				b.WriteByte(' ')
				lastSpace = true
			}
			continue
		}
		lastSpace = false
		b.WriteRune(r)
	}
	out := strings.TrimSpace(b.String())
	if utf8.RuneCountInString(out) < 2 {
		return ""
	}
	if aliasStopWords[out] {
		return ""
	}
	// Reject pure numbers or pure date strings as entity keys.
	allDigitPunct := true
	for _, r := range out {
		if !unicode.IsDigit(r) && !strings.ContainsRune("-/.:年月日%％", r) {
			allDigitPunct = false
			break
		}
	}
	if allDigitPunct {
		return ""
	}
	return out
}

func isLikelyCodeToken(norm string) bool {
	return aliasCodeTokenRe.MatchString(norm)
}

func parseAliasValidityAndStatus(text string, fallbackPeriod crossPeriod) (validFrom, validTo time.Time, status string) {
	return parseAliasValidityAndStatusOpts(text, fallbackPeriod, false)
}

func parseAliasValidityAndStatusOpts(text string, fallbackPeriod crossPeriod, allowBarePeriod bool) (validFrom, validTo time.Time, status string) {
	status = "active"
	statusText := strings.ReplaceAll(strings.ReplaceAll(text, "失效日期", ""), "失效时间", "")
	switch {
	case containsAny(text, "草稿", "示例", "样例", "模板", "仅供演示", "填写说明", "测试数据"):
		status = "draft_or_example"
	case containsAny(statusText, "已废止", "已失效", "已过期", "已停用", "作废", "失效", "历史版本"):
		status = "expired"
	case containsAny(text, "已更名", "已替代", "已替换", "被替代", "已作废并由"):
		status = "superseded"
	}

	norm := normalizeAliasValidityText(text)
	toks := scanAllAliasPeriodTokens(norm)

	// 1. Range expressions: <P1> (至|到|~|—|–|-) <P2>
	for i := 0; i+1 < len(toks); i++ {
		gap := norm[toks[i].end:toks[i+1].start]
		if !isRangeSeparator(gap) {
			continue
		}
		// Guard against bare-year hyphenated identifiers unless in explicit validity context.
		if toks[i].tok.kind == "bare_year" && toks[i+1].tok.kind == "bare_year" && !allowBarePeriod && strings.TrimSpace(gap) == "-" {
			preCue := trimValidityPrefixDecorators(norm[:toks[i].start])
			sufCue := strings.TrimLeft(norm[toks[i+1].end:], " ")
			if !hasAnySuffix(preCue, aliasBoundedPrefixCues) && !hasAnySuffix(preCue, aliasLowerPrefixCues) && !hasAnyPrefix(sufCue, aliasBoundedSuffixCues) {
				continue
			}
		}
		if toks[i].tok.invalid || toks[i+1].tok.invalid {
			if status == "active" {
				status = "invalid_validity"
			}
			return time.Time{}, time.Time{}, status
		}
		vf, vt := toks[i].tok.start, toks[i+1].tok.end
		if vf.After(vt) {
			if status == "active" {
				status = "invalid_validity"
			}
			return time.Time{}, time.Time{}, status
		}
		return vf, vt, status
	}

	// 2. Directional (lower-bound / upper-bound) and bounded validity cues around tokens.
	var hasFrom, hasTo, hasBounded bool
	for _, lt := range toks {
		preCue := trimValidityPrefixDecorators(norm[:lt.start])
		sufCue := strings.TrimLeft(norm[lt.end:], " ")

		isUpperPre := hasAnySuffix(preCue, aliasUpperPrefixCues)
		isUpperSuf := hasAnyPrefix(sufCue, aliasUpperSuffixCues)
		isLowerPre := !isUpperPre && hasAnySuffix(preCue, aliasLowerPrefixCues)
		isLowerSuf := !isUpperSuf && hasAnyPrefix(sufCue, aliasLowerSuffixCues)
		isBoundPre := !isUpperPre && !isLowerPre && hasAnySuffix(preCue, aliasBoundedPrefixCues)
		isBoundSuf := !isUpperSuf && !isLowerSuf && hasAnyPrefix(sufCue, aliasBoundedSuffixCues)

		switch {
		case isUpperPre || isUpperSuf:
			if lt.tok.invalid {
				if status == "active" {
					status = "invalid_validity"
				}
				return time.Time{}, time.Time{}, status
			}
			validTo = lt.tok.end
			hasTo = true
		case isLowerPre || isLowerSuf:
			if lt.tok.invalid {
				if status == "active" {
					status = "invalid_validity"
				}
				return time.Time{}, time.Time{}, status
			}
			validFrom = lt.tok.start
			hasFrom = true
		case isBoundPre || isBoundSuf:
			if lt.tok.invalid {
				if status == "active" {
					status = "invalid_validity"
				}
				return time.Time{}, time.Time{}, status
			}
			if !hasFrom {
				validFrom = lt.tok.start
			}
			if !hasTo {
				validTo = lt.tok.end
			}
			hasBounded = true
		}
	}
	if hasFrom || hasTo || hasBounded {
		if !validFrom.IsZero() && !validTo.IsZero() && validFrom.After(validTo) {
			if status == "active" {
				status = "invalid_validity"
			}
			return time.Time{}, time.Time{}, status
		}
		return validFrom, validTo, status
	}

	// 3. Any invalid calendar date/month/quarter token fails closed (never defaults to unbounded active).
	for _, lt := range toks {
		if lt.tok.invalid {
			if status == "active" {
				status = "invalid_validity"
			}
			return time.Time{}, time.Time{}, status
		}
	}

	// 4. Bare period inside a dedicated table validity/start/end column.
	if allowBarePeriod {
		if len(toks) > 0 {
			return toks[0].tok.start, toks[0].tok.end, status
		}
		trimmed := strings.TrimSpace(norm)
		if !isIndefiniteValidityCell(trimmed) && status == "active" {
			// Dedicated validity column contains an unparseable/unclear constraint (e.g. "待定", "3月1日起").
			if containsAny(trimmed, "年", "月", "日", "季", "Q", "q", "待", "未", "不详", "未知", "暂") ||
				strings.ContainsAny(trimmed, "0123456789") {
				return time.Time{}, time.Time{}, "invalid_validity"
			}
		}
		if trimmed != "" && isIndefiniteValidityCell(trimmed) && trimmed != "-" && trimmed != "--" && trimmed != "/" && trimmed != "—" && trimmed != "无" {
			return time.Time{}, time.Time{}, status
		}
	} else if status == "active" && hasUnclearValidityCue(norm) {
		// Explicit validity boundary declaration (e.g. "生效日期：待定", "自3月1日起") that failed to resolve -> fail closed!
		return time.Time{}, time.Time{}, "invalid_validity"
	}

	if validFrom.IsZero() && validTo.IsZero() && status == "active" && fallbackPeriod.HasDate {
		validFrom = fallbackPeriod.From
		validTo = fallbackPeriod.To
	}
	return validFrom, validTo, status
}

func classifyAliasKind(fromNorm, toNorm, rawLine string) string {
	if containsAny(rawLine, "更名为", "改名为", "原名", "更名") {
		return "rename"
	}
	if containsAny(rawLine, "隶属", "所属", "下属", "子节点", "子系统") {
		return "parent_child"
	}
	if isLikelyCodeToken(fromNorm) != isLikelyCodeToken(toNorm) {
		return "code_mapping"
	}
	return "exact_alias"
}

type aliasTableHeader struct {
	tableID   string
	nameCol   int
	codeCol   int
	validCol  int
	startCol  int
	endCol    int
	statusCol int
}

func detectAliasTableHeader(tableID string, cells []string) *aliasTableHeader {
	h := &aliasTableHeader{tableID: tableID, nameCol: -1, codeCol: -1, validCol: -1, startCol: -1, endCol: -1, statusCol: -1}
	for i, raw := range cells {
		c := strings.TrimSpace(raw)
		switch {
		case h.nameCol < 0 && containsAny(c, "系统名称", "业务名称", "对象名称", "设备名称", "资产名称", "简称", "别名", "原名称", "名称"):
			h.nameCol = i
		case h.codeCol < 0 && containsAny(c, "资产编号", "设备编号", "系统编号", "实例编号", "对应编号", "映射编号", "现名称", "编码", "编号", "代码", "主机名", "ID"):
			h.codeCol = i
		case h.startCol < 0 && containsAny(c, "生效日期", "生效时间", "开始日期", "开始时间", "起始日期", "起始时间", "启用日期", "启用时间", "有效期起", "有效起期", "生效起"):
			h.startCol = i
		case h.endCol < 0 && containsAny(c, "截止日期", "截止时间", "截至日期", "失效日期", "失效时间", "结束日期", "结束时间", "有效期至", "到期日期", "到期日", "到期时间", "终止日期", "终止时间", "有效期止", "有效止期"):
			h.endCol = i
		case h.validCol < 0 && containsAny(c, "有效期", "有效期间", "生效期", "适用期", "周期"):
			h.validCol = i
		case h.statusCol < 0 && containsAny(c, "状态", "备注"):
			h.statusCol = i
		}
	}
	if h.nameCol >= 0 && h.codeCol >= 0 && h.nameCol != h.codeCol {
		return h
	}
	return nil
}

func parseAliasStartEndColumns(startCell, endCell string, fallbackPeriod crossPeriod, fallbackInvalid bool) (vf, vt time.Time, st string) {
	st = "active"
	var sawRowBound bool

	if startTrim := strings.TrimSpace(startCell); startTrim != "" {
		normStart := normalizeAliasValidityText(startTrim)
		if !isIndefiniteValidityCell(normStart) {
			sawRowBound = true
			sf, _, sSt := parseAliasValidityAndStatusOpts(startTrim, crossPeriod{}, true)
			if sSt != "active" {
				st = sSt
			} else if !sf.IsZero() {
				vf = sf
			}
		} else if normStart != "-" && normStart != "--" && normStart != "/" && normStart != "—" && normStart != "无" {
			sawRowBound = true
		}
	}

	if endTrim := strings.TrimSpace(endCell); endTrim != "" {
		normEnd := normalizeAliasValidityText(endTrim)
		if !isIndefiniteValidityCell(normEnd) {
			sawRowBound = true
			ef, et, eSt := parseAliasValidityAndStatusOpts(endTrim, crossPeriod{}, true)
			if eSt != "active" {
				if st == "active" || eSt == "draft_or_example" || eSt == "expired" || eSt == "superseded" {
					st = eSt
				}
			} else if !et.IsZero() {
				vt = et
			} else if !ef.IsZero() {
				vt = ef
			}
		} else if normEnd != "-" && normEnd != "--" && normEnd != "/" && normEnd != "—" && normEnd != "无" {
			sawRowBound = true
		}
	}

	if st == "invalid_validity" {
		return time.Time{}, time.Time{}, st
	}
	if st == "active" && !vf.IsZero() && !vt.IsZero() && vf.After(vt) {
		return time.Time{}, time.Time{}, "invalid_validity"
	}
	if !sawRowBound && st == "active" {
		if fallbackInvalid {
			return time.Time{}, time.Time{}, "invalid_validity"
		}
		if fallbackPeriod.HasDate {
			return fallbackPeriod.From, fallbackPeriod.To, st
		}
	}
	return vf, vt, st
}

func lineDefinesParentheticalAlias(line string) bool {
	if !strings.ContainsAny(line, "（(") {
		return false
	}
	for _, m := range aliasParenRe.FindAllStringSubmatch(line, -1) {
		fn, tn := normalizeEntityKey(m[1]), normalizeEntityKey(m[2])
		if fn == "" || tn == "" || fn == tn {
			continue
		}
		if isLikelyCodeToken(fn) != isLikelyCodeToken(tn) || containsAny(m[0], "简称", "别名", "编号", "编码", "代码", "ID") {
			return true
		}
	}
	return false
}

func isStandaloneValidityHeading(u crossUnit, line string) bool {
	if u.TableID != "" {
		return false
	}
	if strings.ContainsAny(line, "=＝→>⇒|") {
		return false
	}
	if containsAny(line, "对应", "映射", "别名", "简称", "更名为", "改名为") {
		return false
	}
	if lineDefinesParentheticalAlias(line) {
		return false
	}
	return true
}

// extractAliasEdges deterministically parses alias definitions from tables, KV
// pairs, and parenthetical expressions in a file's units.
func extractAliasEdges(file M, units []crossUnit) []aliasEdge {
	fileID := str(file, "id")
	fileName := str(file, "name")
	fileDraft := containsAny(fileName, "草稿", "示例", "样例", "模板")
	fileExpired := containsAny(fileName, "历史", "废止", "过期", "旧版")

	// Extract file-level default validity from filename using the full precision-ordered parser.
	var filePeriod crossPeriod
	var fileInvalid bool
	if vf, vt, st := parseAliasValidityAndStatus(fileName, crossPeriod{}); st == "invalid_validity" {
		fileInvalid = true
	} else if !vf.IsZero() || !vt.IsZero() {
		filePeriod = crossPeriod{From: vf, To: vt, HasDate: true}
	}

	var out []aliasEdge
	var activeHdr *aliasTableHeader
	seen := map[string]bool{}

	emit := func(fromRaw, toRaw, kind string, vf, vt time.Time, status string, unit int, locator, quote string) {
		fn := normalizeEntityKey(fromRaw)
		tn := normalizeEntityKey(toRaw)
		if fn == "" || tn == "" || fn == tn {
			return
		}
		if fileDraft {
			status = "draft_or_example"
		} else if fileExpired && status == "active" {
			status = "expired"
		}
		key := fmt.Sprintf("%s|%s|%s|%s|%d|%d|%s", fn, tn, kind, status, vf.Unix(), vt.Unix(), fileID)
		if seen[key] {
			return
		}
		seen[key] = true
		out = append(out, aliasEdge{
			FromRaw:   strings.TrimSpace(fromRaw),
			ToRaw:     strings.TrimSpace(toRaw),
			FromNorm:  fn,
			ToNorm:    tn,
			Kind:      kind,
			ValidFrom: vf,
			ValidTo:   vt,
			Status:    status,
			FileID:    fileID,
			FileName:  fileName,
			Unit:      unit,
			Locator:   locator,
			Quote:     strings.TrimSpace(quote),
		})
	}

	// Pre-scan first 3 non-empty file-local standalone heading units (NEVER global package u.Unit!)
	// for a file-level validity header (e.g. "有效期2025年", "有效期：2026年3月", "生效日期：2026-02-30")
	// so file ordering in the package has zero effect and table rows never pollute other rows.
	nonEmptyHeader := 0
	for _, u := range units {
		text := strings.TrimSpace(u.Text)
		if text == "" {
			continue
		}
		nonEmptyHeader++
		if nonEmptyHeader > 3 || filePeriod.HasDate || fileInvalid {
			break
		}
		if isStandaloneValidityHeading(u, text) {
			vf, vt, st := parseAliasValidityAndStatus(text, crossPeriod{})
			if st == "invalid_validity" {
				fileInvalid = true
			} else if !vf.IsZero() || !vt.IsZero() {
				filePeriod = crossPeriod{From: vf, To: vt, HasDate: true, Unit: u.Unit}
			}
		}
	}

	sectionPeriod := filePeriod
	sectionInvalid := fileInvalid

	applySectionFallback := func(vf, vt time.Time, st string, raw string, allowBare bool) (time.Time, time.Time, string) {
		if st == "active" && vf.IsZero() && vt.IsZero() && sectionInvalid {
			norm := normalizeAliasValidityText(strings.TrimSpace(raw))
			if allowBare && isIndefiniteValidityCell(norm) && norm != "" && norm != "-" && norm != "--" && norm != "/" && norm != "—" && norm != "无" {
				return vf, vt, st
			}
			if !allowBare && hasExplicitIndefiniteCue(norm) {
				return vf, vt, st
			}
			return time.Time{}, time.Time{}, "invalid_validity"
		}
		return vf, vt, st
	}

	for _, u := range units {
		text := strings.TrimSpace(u.Text)
		if text == "" {
			continue
		}

		for _, line := range strings.Split(text, "\n") {
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}

			// Standalone non-table heading/title lines update the active section validity scope
			// for subsequent alias lines without letting one table row or alias line pollute another.
			if isStandaloneValidityHeading(u, line) {
				vf, vt, st := parseAliasValidityAndStatus(line, crossPeriod{})
				if st == "invalid_validity" {
					sectionPeriod = crossPeriod{}
					sectionInvalid = true
				} else if !vf.IsZero() || !vt.IsZero() {
					sectionPeriod = crossPeriod{From: vf, To: vt, HasDate: true, Unit: u.Unit}
					sectionInvalid = false
				}
			}

			// 1. Table row parsing (pipe-delimited cells).
			if strings.Contains(line, "|") {
				cells := strings.Split(line, "|")
				for i := range cells {
					cells[i] = strings.TrimSpace(cells[i])
				}
				if hdr := detectAliasTableHeader(u.TableID, cells); hdr != nil {
					activeHdr = hdr
					continue
				}
				if activeHdr != nil && (u.TableID == "" || activeHdr.tableID == u.TableID) {
					if activeHdr.nameCol < len(cells) && activeHdr.codeCol < len(cells) {
						var vf, vt time.Time
						var st string
						switch {
						case activeHdr.startCol >= 0 || activeHdr.endCol >= 0:
							var startCell, endCell string
							if activeHdr.startCol >= 0 && activeHdr.startCol < len(cells) {
								startCell = cells[activeHdr.startCol]
							}
							if activeHdr.endCol >= 0 && activeHdr.endCol < len(cells) {
								endCell = cells[activeHdr.endCol]
							}
							vf, vt, st = parseAliasStartEndColumns(startCell, endCell, sectionPeriod, sectionInvalid)
						case activeHdr.validCol >= 0 && activeHdr.validCol < len(cells):
							validCell := cells[activeHdr.validCol]
							vf, vt, st = parseAliasValidityAndStatusOpts(validCell, sectionPeriod, true)
							vf, vt, st = applySectionFallback(vf, vt, st, validCell, true)
						default:
							vf, vt, st = parseAliasValidityAndStatus(line, sectionPeriod)
							vf, vt, st = applySectionFallback(vf, vt, st, line, false)
						}
						if activeHdr.statusCol >= 0 && activeHdr.statusCol < len(cells) {
							_, _, st2 := parseAliasValidityAndStatus(cells[activeHdr.statusCol], crossPeriod{})
							if st2 == "draft_or_example" || st2 == "expired" || st2 == "superseded" || (st == "active" && st2 != "active") {
								st = st2
							}
						}
						fromRaw, toRaw := cells[activeHdr.nameCol], cells[activeHdr.codeCol]
						kind := classifyAliasKind(normalizeEntityKey(fromRaw), normalizeEntityKey(toRaw), line)
						emit(fromRaw, toRaw, kind, vf, vt, st, u.Unit, u.Locator, line)
						continue
					}
				}
				// Inline labelled KV pipe row: "名称：核心库 | 编号：DB-03 | 有效期：2026年"
				var kvName, kvCode, kvValid, kvStart, kvEnd string
				for _, cell := range cells {
					if idx := strings.IndexAny(cell, "：:"); idx > 0 {
						k := strings.TrimSpace(cell[:idx])
						v := strings.TrimSpace(cell[idx+1:])
						if kvName == "" && containsAny(k, "名称", "简称", "别名", "系统", "对象") && !containsAny(k, "编号", "编码", "代码", "ID") {
							kvName = v
						} else if kvCode == "" && containsAny(k, "资产编号", "设备编号", "系统编号", "实例编号", "对应编号", "映射编号", "编码", "代码", "ID") {
							kvCode = v
						} else if kvStart == "" && containsAny(k, "生效日期", "生效时间", "开始日期", "起始日期", "启用日期") {
							kvStart = v
						} else if kvEnd == "" && containsAny(k, "截止日期", "截止时间", "截至日期", "失效日期", "结束日期", "有效期至", "到期日", "终止日期") {
							kvEnd = v
						} else if kvValid == "" && containsAny(k, "有效期", "生效", "适用期") {
							kvValid = v
						}
					}
				}
				if kvName != "" && kvCode != "" {
					var vf, vt time.Time
					var st string
					if kvStart != "" || kvEnd != "" {
						vf, vt, st = parseAliasStartEndColumns(kvStart, kvEnd, sectionPeriod, sectionInvalid)
					} else if kvValid != "" {
						vf, vt, st = parseAliasValidityAndStatusOpts(kvValid, sectionPeriod, true)
						vf, vt, st = applySectionFallback(vf, vt, st, kvValid, true)
					} else {
						vf, vt, st = parseAliasValidityAndStatus(line, sectionPeriod)
						vf, vt, st = applySectionFallback(vf, vt, st, line, false)
					}
					if st == "active" {
						_, _, stLine := parseAliasValidityAndStatus(line, crossPeriod{})
						if stLine == "draft_or_example" || stLine == "expired" || stLine == "superseded" {
							st = stLine
						}
					}
					emit(kvName, kvCode, classifyAliasKind(normalizeEntityKey(kvName), normalizeEntityKey(kvCode), line), vf, vt, st, u.Unit, u.Locator, line)
				}
			} else if u.TableID == "" {
				activeHdr = nil
			}

			// 2. Equality / arrow KV expressions: "核心库=DB-03，有效期2026年"
			if strings.ContainsAny(line, "=＝→>⇒") || strings.Contains(line, "->") {
				if matches := aliasEqRe.FindAllStringSubmatch(line, -1); len(matches) > 0 {
					vf, vt, st := parseAliasValidityAndStatus(line, sectionPeriod)
					vf, vt, st = applySectionFallback(vf, vt, st, line, false)
					for _, m := range matches {
						fn, tn := normalizeEntityKey(m[1]), normalizeEntityKey(m[2])
						emit(m[1], m[2], classifyAliasKind(fn, tn, line), vf, vt, st, u.Unit, u.Locator, line)
					}
				}
			}

			// 3. Explicit alias verbs: "核心库对应编号：DB-03", "核心库对应 DB-03", "核心库更名为DB-03"
			if containsAny(line, "别名", "简称", "对应", "映射", "更名为", "改名为", "原名") {
				if matches := aliasVerbRe.FindAllStringSubmatch(line, -1); len(matches) > 0 {
					vf, vt, st := parseAliasValidityAndStatus(line, sectionPeriod)
					vf, vt, st = applySectionFallback(vf, vt, st, line, false)
					for _, m := range matches {
						fn, tn := normalizeEntityKey(m[1]), normalizeEntityKey(m[2])
						emit(m[1], m[2], classifyAliasKind(fn, tn, line), vf, vt, st, u.Unit, u.Locator, line)
					}
				}
			}

			// 4. Parenthetical code/alias mapping: "核心库（DB-03）" or "DB-03（核心库）"
			if strings.ContainsAny(line, "（(") {
				if matches := aliasParenRe.FindAllStringSubmatch(line, -1); len(matches) > 0 {
					vf, vt, st := parseAliasValidityAndStatus(line, sectionPeriod)
					vf, vt, st = applySectionFallback(vf, vt, st, line, false)
					for _, m := range matches {
						fn, tn := normalizeEntityKey(m[1]), normalizeEntityKey(m[2])
						if fn == "" || tn == "" {
							continue
						}
						// Require either an explicit code token on one side OR an alias cue word
						// inside the parenthetical so ordinary prose notes like "巡检（现场）" are skipped.
						if isLikelyCodeToken(fn) != isLikelyCodeToken(tn) || containsAny(m[0], "简称", "别名", "编号", "编码", "代码", "ID") {
							emit(m[1], m[2], classifyAliasKind(fn, tn, line), vf, vt, st, u.Unit, u.Locator, line)
						}
					}
				}
			}
		}
	}
	return out
}

func newAliasGraph(edges ...aliasEdge) *aliasGraph {
	g := &aliasGraph{
		adj:  map[string][]aliasEdge{},
		seen: map[string]bool{},
	}
	for _, e := range edges {
		g.addEdge(e)
	}
	return g
}

func buildAliasGraph(profiles []fileFactProfile, extraAliases []aliasEdge) *aliasGraph {
	g := newAliasGraph()
	unitTexts := map[[2]string]string{}
	for _, p := range profiles {
		for _, u := range p.Units {
			unitTexts[[2]string{p.FileID, strconv.Itoa(u.Unit)}] = u.Text
		}
		for _, e := range p.AliasDefs {
			g.addEdge(e)
		}
	}
	if len(extraAliases) > 0 {
		g.addVerifiedAliases(extraAliases, unitTexts)
	}
	return g
}

// addVerifiedAliases ingests Stage-1 LLM-extracted alias tags ONLY if their
// verbatim Quote actually appears in the referenced frozen unit text.
func (g *aliasGraph) addVerifiedAliases(edges []aliasEdge, unitTexts map[[2]string]string) {
	for _, e := range edges {
		if e.Quote == "" || e.FileID == "" || e.Unit <= 0 {
			continue
		}
		if src, ok := unitTexts[[2]string{e.FileID, strconv.Itoa(e.Unit)}]; !ok || !strings.Contains(src, e.Quote) {
			continue
		}
		if e.FromNorm == "" {
			e.FromNorm = normalizeEntityKey(e.FromRaw)
		}
		if e.ToNorm == "" {
			e.ToNorm = normalizeEntityKey(e.ToRaw)
		}
		if e.Status == "" {
			e.Status = "active"
		}
		if e.Kind == "" {
			e.Kind = classifyAliasKind(e.FromNorm, e.ToNorm, e.Quote)
		}
		g.addEdge(e)
	}
}

func (g *aliasGraph) addEdge(e aliasEdge) {
	if e.FromNorm == "" {
		e.FromNorm = normalizeEntityKey(e.FromRaw)
	}
	if e.ToNorm == "" {
		e.ToNorm = normalizeEntityKey(e.ToRaw)
	}
	if e.FromNorm == "" || e.ToNorm == "" || e.FromNorm == e.ToNorm {
		return
	}
	if e.Status == "" {
		e.Status = "active"
	}
	if e.Kind == "" {
		e.Kind = "exact_alias"
	}
	key := fmt.Sprintf("%s|%s|%s|%s|%d|%d|%s|%d", e.FromNorm, e.ToNorm, e.Kind, e.Status, e.ValidFrom.Unix(), e.ValidTo.Unix(), e.FileID, e.Unit)
	if g.seen[key] {
		return
	}
	g.seen[key] = true
	g.edges = append(g.edges, e)
	g.adj[e.FromNorm] = append(g.adj[e.FromNorm], e)
	// Reverse traversal edge preserves original provenance & quote.
	rev := e
	rev.FromRaw, rev.ToRaw = e.ToRaw, e.FromRaw
	rev.FromNorm, rev.ToNorm = e.ToNorm, e.FromNorm
	g.adj[rev.FromNorm] = append(g.adj[rev.FromNorm], rev)
}

// edgeTemporalState checks whether an alias edge covers period.
// Returns:
//   - "draft": example/template/draft edge (always ignored)
//   - "expired": explicitly expired/superseded OR strictly disjoint from period
//   - "partial": overlaps period, but period extends outside [ValidFrom, ValidTo] (ambiguous boundary)
//   - "active": period is completely contained inside [ValidFrom, ValidTo] (or no period/bounds)
func edgeTemporalState(e aliasEdge, period crossPeriod) string {
	if e.Status == "draft_or_example" {
		return "draft"
	}
	if e.Status == "expired" || e.Status == "superseded" || e.Status == "invalid_validity" {
		return "expired"
	}
	if !e.ValidFrom.IsZero() && !e.ValidTo.IsZero() && e.ValidFrom.After(e.ValidTo) {
		return "expired"
	}
	if period.HasDate {
		if !e.ValidTo.IsZero() && !period.From.IsZero() && period.From.After(e.ValidTo) {
			return "expired"
		}
		if !e.ValidFrom.IsZero() && !period.To.IsZero() && period.To.Before(e.ValidFrom) {
			return "expired"
		}
		// Partial boundary overlap: e.g. claim is 2026Q1 while alias is "自2026-03-01起" or "有效期至2026-01-31".
		if (!e.ValidFrom.IsZero() && !period.From.IsZero() && period.From.Before(e.ValidFrom)) ||
			(!e.ValidTo.IsZero() && !period.To.IsZero() && period.To.After(e.ValidTo)) {
			return "partial"
		}
	}
	return "active"
}

// pathValidForBridge verifies EVERY alias hop on a multi-hop bridge against BOTH
// the claim period (File A / Contract) AND the actual event date/period (File C).
// Out-of-range or ambiguous boundary dates MUST return false so they escalate to
// expired_alias_ambiguity (doubt + manual_review_required), NEVER silent pass.
func pathValidForBridge(hops []aliasEdge, claimPeriod, eventPeriod crossPeriod) bool {
	for _, h := range hops {
		claimSt := edgeTemporalState(h, claimPeriod)
		if claimSt == "draft" || claimSt == "expired" {
			return false
		}
		if eventPeriod.HasDate {
			// Actual event date/period must be completely inside the alias validity window!
			if edgeTemporalState(h, eventPeriod) != "active" {
				return false
			}
		} else if claimPeriod.HasDate && claimSt != "active" {
			// Without a concrete event date, an ambiguous boundary overlap cannot silently pass.
			return false
		}
	}
	return true
}

func edgePeriodsOverlap(a, b aliasEdge) bool {
	if a.ValidFrom.IsZero() && a.ValidTo.IsZero() || b.ValidFrom.IsZero() && b.ValidTo.IsZero() {
		return true
	}
	if !a.ValidTo.IsZero() && !b.ValidFrom.IsZero() && a.ValidTo.Before(b.ValidFrom) {
		return false
	}
	if !b.ValidTo.IsZero() && !a.ValidFrom.IsZero() && b.ValidTo.Before(a.ValidFrom) {
		return false
	}
	return true
}

func (g *aliasGraph) directlyActiveLinked(a, b string, claimPeriod crossPeriod) bool {
	for _, e := range g.adj[a] {
		st := edgeTemporalState(e, claimPeriod)
		if e.ToNorm == b && (st == "active" || st == "partial") {
			return true
		}
	}
	return false
}

// nodeActiveConflicts checks whether node has >=2 conflicting active unvisited
// targets whose validity periods overlap (e.g. 核心库=DB-03 and 核心库=DB-05 in 2026)
// and that are not themselves aliased to each other. Nodes already on the current
// BFS path (visited) are excluded so multi-hop chains do not flag the parent edge.
func (g *aliasGraph) nodeActiveConflicts(node string, visited map[string]bool, claimPeriod crossPeriod) ([]string, []aliasEdge) {
	edges := g.adj[node]
	if len(edges) < 2 {
		return nil, nil
	}
	var active []aliasEdge
	for _, e := range edges {
		if e.Kind == "parent_child" || visited[e.ToNorm] {
			continue
		}
		st := edgeTemporalState(e, claimPeriod)
		if st == "active" || st == "partial" {
			active = append(active, e)
		}
	}
	if len(active) < 2 {
		return nil, nil
	}
	conflictTargets := map[string]bool{}
	var conflictEdges []aliasEdge
	for i := 0; i < len(active); i++ {
		for j := i + 1; j < len(active); j++ {
			a, b := active[i], active[j]
			if a.ToNorm == b.ToNorm {
				continue
			}
			if !edgePeriodsOverlap(a, b) {
				continue
			}
			// If targets are mutually aliased (e.g., DB-03 <-> CORE-DB-03), not a conflict.
			if g.directlyActiveLinked(a.ToNorm, b.ToNorm, claimPeriod) {
				continue
			}
			conflictTargets[a.ToNorm] = true
			conflictTargets[b.ToNorm] = true
			conflictEdges = append(conflictEdges, a, b)
		}
	}
	if len(conflictTargets) == 0 {
		return nil, nil
	}
	targets := make([]string, 0, len(conflictTargets))
	for t := range conflictTargets {
		targets = append(targets, t)
	}
	sort.Strings(targets)
	conflictEdges = dedupAliasEdges(conflictEdges)
	return targets, conflictEdges
}

func dedupAliasEdges(in []aliasEdge) []aliasEdge {
	sortAliasEdges(in)
	out := make([]aliasEdge, 0, len(in))
	seen := map[string]bool{}
	for _, e := range in {
		k := fmt.Sprintf("%s|%s|%s|%d|%s", e.FromNorm, e.ToNorm, e.FileID, e.Unit, e.Status)
		if !seen[k] {
			seen[k] = true
			out = append(out, e)
		}
	}
	return out
}

func sortAliasEdges(edges []aliasEdge) {
	sort.Slice(edges, func(i, j int) bool {
		if edges[i].FileID != edges[j].FileID {
			return edges[i].FileID < edges[j].FileID
		}
		if edges[i].Unit != edges[j].Unit {
			return edges[i].Unit < edges[j].Unit
		}
		if edges[i].FromNorm != edges[j].FromNorm {
			return edges[i].FromNorm < edges[j].FromNorm
		}
		return edges[i].ToNorm < edges[j].ToNorm
	})
}

// resolve performs bounded cycle-safe BFS (maxHops <= 3) from entity against claimPeriod.
// - Active + overlapping + unambiguous -> valid_bridge
// - Conflicting overlapping aliases -> ambiguous_alias (forces doubt + manual_review_required)
// - Only expired/out-of-window aliases -> expired_alias_ambiguity (forces doubt + manual_review_required)
func (g *aliasGraph) resolve(entity string, claimPeriod crossPeriod, maxHops int) aliasResolution {
	start := normalizeEntityKey(entity)
	res := aliasResolution{QueryNorm: start, ClaimPeriod: claimPeriod, Status: "not_found"}
	if g == nil || start == "" {
		return res
	}
	if maxHops <= 0 || maxHops > defaultAliasMaxHops {
		maxHops = defaultAliasMaxHops
	}

	type bfsNode struct {
		node    string
		path    []aliasEdge
		state   int // 0=active, 1=partial, 2=expired
		visited map[string]bool
	}

	queue := []bfsNode{{node: start, visited: map[string]bool{start: true}}}
	activeByTarget := map[string][]aliasEdge{}
	partialByTarget := map[string][]aliasEdge{}
	expiredByTarget := map[string][]aliasEdge{}
	conflictTargetsSet := map[string]bool{}
	var conflictPaths [][]aliasEdge
	checkedConflict := map[string]bool{}

	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]

		if cur.state < 2 && !checkedConflict[cur.node] {
			checkedConflict[cur.node] = true
			if cTargets, cEdges := g.nodeActiveConflicts(cur.node, cur.visited, claimPeriod); len(cTargets) > 0 {
				for _, t := range cTargets {
					conflictTargetsSet[t] = true
				}
				for _, ce := range cEdges {
					p := append(append([]aliasEdge(nil), cur.path...), ce)
					conflictPaths = append(conflictPaths, p)
				}
			}
		}

		if len(cur.path) >= maxHops {
			continue
		}

		neighbors := append([]aliasEdge(nil), g.adj[cur.node]...)
		sortAliasEdges(neighbors)
		for _, e := range neighbors {
			if cur.visited[e.ToNorm] {
				continue // cycle-safe
			}
			st := edgeTemporalState(e, claimPeriod)
			if st == "draft" {
				continue
			}
			edgeState := 0
			switch st {
			case "partial":
				edgeState = 1
			case "expired":
				edgeState = 2
			}
			nextState := cur.state
			if edgeState > nextState {
				nextState = edgeState
			}
			nextPath := append(append([]aliasEdge(nil), cur.path...), e)

			switch nextState {
			case 0:
				if prev, ok := activeByTarget[e.ToNorm]; !ok || len(nextPath) < len(prev) {
					activeByTarget[e.ToNorm] = nextPath
				}
			case 1:
				if prev, ok := partialByTarget[e.ToNorm]; !ok || len(nextPath) < len(prev) {
					partialByTarget[e.ToNorm] = nextPath
				}
			default:
				if prev, ok := expiredByTarget[e.ToNorm]; !ok || len(nextPath) < len(prev) {
					expiredByTarget[e.ToNorm] = nextPath
				}
			}

			if len(nextPath) < maxHops {
				nextVisited := make(map[string]bool, len(cur.visited)+1)
				for k, v := range cur.visited {
					nextVisited[k] = v
				}
				nextVisited[e.ToNorm] = true
				queue = append(queue, bfsNode{
					node:    e.ToNorm,
					path:    nextPath,
					state:   nextState,
					visited: nextVisited,
				})
			}
		}
	}

	// Collect partial & expired paths deterministically so callers can also inspect
	// per-event-date validity when claimPeriod is broad (e.g. 2026Q1 vs 2026-02-15).
	collectPaths := func(m map[string][]aliasEdge) ([]string, [][]aliasEdge) {
		if len(m) == 0 {
			return nil, nil
		}
		targets := make([]string, 0, len(m))
		for t := range m {
			targets = append(targets, t)
		}
		sort.Strings(targets)
		paths := make([][]aliasEdge, 0, len(targets))
		for _, t := range targets {
			paths = append(paths, m[t])
		}
		return targets, paths
	}
	partialTargets, partialPaths := collectPaths(partialByTarget)
	expiredTargets, expiredPaths := collectPaths(expiredByTarget)

	// 1. Conflicting active overlapping aliases always escalate to ambiguous_alias.
	if len(conflictTargetsSet) > 0 {
		res.Status = "ambiguous_alias"
		res.ManualReviewRequired = true
		res.BlocksSilentPass = true
		for t := range conflictTargetsSet {
			res.ConflictTargets = append(res.ConflictTargets, t)
		}
		sort.Strings(res.ConflictTargets)
		res.Paths = conflictPaths
		res.PartialPaths = partialPaths
		res.ExpiredPaths = expiredPaths
		res.Reason = fmt.Sprintf("实体 %s 在重叠有效期内存在冲突映射（%s），需人工核实原件。", start, strings.Join(res.ConflictTargets, " / "))
		return res
	}

	// 2. Active unambiguous bridges.
	if len(activeByTarget) > 0 {
		res.Status = "valid_bridge"
		res.Targets, res.Paths = collectPaths(activeByTarget)
		res.PartialPaths = partialPaths
		res.ExpiredPaths = expiredPaths
		return res
	}

	// 3. Only partial-boundary or expired/out-of-window aliases exist -> force doubt + manual review!
	if len(partialByTarget) > 0 || len(expiredByTarget) > 0 {
		res.Status = "expired_alias_ambiguity"
		res.ManualReviewRequired = true
		res.BlocksSilentPass = true
		targetSet := map[string]bool{}
		for _, t := range partialTargets {
			targetSet[t] = true
		}
		for _, t := range expiredTargets {
			targetSet[t] = true
		}
		targets := make([]string, 0, len(targetSet))
		for t := range targetSet {
			targets = append(targets, t)
		}
		sort.Strings(targets)
		res.Targets = targets
		res.PartialPaths = partialPaths
		res.ExpiredPaths = append(append([][]aliasEdge(nil), partialPaths...), expiredPaths...)
		res.Reason = fmt.Sprintf("实体 %s 的映射关系（%s）已过期、未生效、有效期非法或边界无法覆盖全部期间，需人工核实。", start, strings.Join(targets, " / "))
		return res
	}

	return res
}

// findBridge checks whether fromEntity bridges to toEntity within maxHops against claimPeriod.
func (g *aliasGraph) findBridge(fromEntity, toEntity string, claimPeriod crossPeriod, maxHops int) aliasResolution {
	fromNorm := normalizeEntityKey(fromEntity)
	toNorm := normalizeEntityKey(toEntity)
	if fromNorm == "" || toNorm == "" {
		return aliasResolution{QueryNorm: fromNorm, ClaimPeriod: claimPeriod, Status: "not_found"}
	}
	if fromNorm == toNorm {
		return aliasResolution{QueryNorm: fromNorm, ClaimPeriod: claimPeriod, Status: "valid_bridge", Targets: []string{toNorm}}
	}
	full := g.resolve(fromNorm, claimPeriod, maxHops)
	if full.Status == "ambiguous_alias" {
		return full
	}
	if full.Status == "valid_bridge" {
		for _, path := range full.Paths {
			if len(path) > 0 && path[len(path)-1].ToNorm == toNorm {
				return aliasResolution{
					QueryNorm:   fromNorm,
					ClaimPeriod: claimPeriod,
					Status:      "valid_bridge",
					Targets:     []string{toNorm},
					Paths:       [][]aliasEdge{path},
				}
			}
		}
	}
	// Check partial/expired paths even if another active target existed.
	for _, path := range full.PartialPaths {
		if len(path) > 0 && path[len(path)-1].ToNorm == toNorm {
			reason := full.Reason
			if reason == "" {
				reason = fmt.Sprintf("实体 %s 到 %s 的映射有效期边界无法覆盖全部期间，需人工核实。", fromNorm, toNorm)
			}
			return aliasResolution{
				QueryNorm:            fromNorm,
				ClaimPeriod:          claimPeriod,
				Status:               "expired_alias_ambiguity",
				Targets:              []string{toNorm},
				PartialPaths:         [][]aliasEdge{path},
				ExpiredPaths:         [][]aliasEdge{path},
				Reason:               reason,
				ManualReviewRequired: true,
				BlocksSilentPass:     true,
			}
		}
	}
	for _, path := range full.ExpiredPaths {
		if len(path) > 0 && path[len(path)-1].ToNorm == toNorm {
			reason := full.Reason
			if reason == "" {
				reason = fmt.Sprintf("实体 %s 到 %s 的映射已过期、未生效或有效期非法，需人工核实。", fromNorm, toNorm)
			}
			return aliasResolution{
				QueryNorm:            fromNorm,
				ClaimPeriod:          claimPeriod,
				Status:               "expired_alias_ambiguity",
				Targets:              []string{toNorm},
				ExpiredPaths:         [][]aliasEdge{path},
				Reason:               reason,
				ManualReviewRequired: true,
				BlocksSilentPass:     true,
			}
		}
	}
	return aliasResolution{QueryNorm: fromNorm, ClaimPeriod: claimPeriod, Status: "not_found"}
}
