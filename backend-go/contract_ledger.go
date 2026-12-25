package main

import (
	"fmt"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"unicode/utf8"
)

const (
	contractLedgerVersion           = 1
	contractLedgerMaxEntries        = 8
	contractLedgerMaxBytes          = 4 << 20 // 4 MiB serialized cap
	contractLedgerPrefixMaxRunes    = 4800    // compact ~3-5 KB KV prefix budget
	contractLedgerSnippetMaxRunes   = 64
	contractLedgerAnchorsPerUnitMax = 8
)

var (
	contractClauseHeadingRe     = regexp.MustCompile(`^第[一二三四五六七八九十百千〇零两0-9]+[章节条款项]|^[(]?[一二三四五六七八九十0-9]+(?:\.[0-9]+){0,3}[)、.．]`)
	contractTopArticleHeadingRe = regexp.MustCompile(`^第([一二三四五六七八九十百千〇零两0-9]+)(条|章|节)`)
	contractArticleRefRe        = regexp.MustCompile(`第([一二三四五六七八九十百千〇零两0-9]+)(条|章|节)`)
	contractBookTitleRe         = regexp.MustCompile(`《([^《》\r\n]{2,64})》`)
	contractTrailingPageSuffix  = regexp.MustCompile(`(?:[_-]\d+页|\(\d+页\)|[（]\d+页[）])$`)
)

func isClauseNumRune(r rune) bool {
	if r >= '0' && r <= '9' {
		return true
	}
	switch r {
	case '一', '二', '三', '四', '五', '六', '七', '八', '九', '十', '百', '千', '〇', '零', '两':
		return true
	}
	return false
}

// hasPrefixBoundedCue reports whether s contains prefix followed by 0..maxRunes
// non-(。；\r\n) runes and then any of targets.
func hasPrefixBoundedCue(s, prefix string, maxRunes int, targets ...string) bool {
	for start := 0; start < len(s); {
		idx := strings.Index(s[start:], prefix)
		if idx < 0 {
			return false
		}
		pos := start + idx + len(prefix)
		rest := s[pos:]
		for count := 0; count <= maxRunes; count++ {
			for _, t := range targets {
				if strings.HasPrefix(rest, t) {
					return true
				}
			}
			if rest == "" || count == maxRunes {
				break
			}
			r, sz := utf8.DecodeRuneInString(rest)
			if r == '。' || r == '；' || r == '\r' || r == '\n' {
				break
			}
			rest = rest[sz:]
		}
		start = pos
	}
	return false
}

// hasPrefixOptionalYiSuffix reports whether s contains prefix, optional "一",
// followed by a rune in suffixes.
func hasPrefixOptionalYiSuffix(s, prefix, suffixes string) bool {
	for start := 0; start < len(s); {
		idx := strings.Index(s[start:], prefix)
		if idx < 0 {
			return false
		}
		pos := start + idx + len(prefix)
		rest := s[pos:]
		if strings.HasPrefix(rest, "一") {
			rest = rest[len("一"):]
		}
		if rest != "" {
			r, _ := utf8.DecodeRuneInString(rest)
			if strings.ContainsRune(suffixes, r) {
				return true
			}
		}
		start = pos
	}
	return false
}

// matchContractContinuation is a zero-regex exact equivalent of:
// \(续\)|续上|接上|承上|续前|续第[一二三四五六七八九十百千〇零两0-9]+[章节条款项]
func matchContractContinuation(norm string) bool {
	if !strings.ContainsAny(norm, "续接承") {
		return false
	}
	if containsAny(norm, "(续)", "续上", "接上", "承上", "续前") {
		return true
	}
	for start := 0; start < len(norm); {
		idx := strings.Index(norm[start:], "续第")
		if idx < 0 {
			return false
		}
		pos := start + idx + len("续第")
		rest := norm[pos:]
		digits := 0
		for rest != "" {
			r, sz := utf8.DecodeRuneInString(rest)
			if isClauseNumRune(r) {
				digits++
				rest = rest[sz:]
				continue
			}
			if digits > 0 && (r == '章' || r == '节' || r == '条' || r == '款' || r == '项') {
				return true
			}
			break
		}
		start = pos
	}
	return false
}

// matchContractForwardRef is a zero-regex exact equivalent of:
// 次[条款项节]|下[一]?[条款项节文述列]|后[一]?[条款项节文]|见[下后次]|详见[下后次]|如下|以下|本节以下
func matchContractForwardRef(norm string) bool {
	if containsAny(norm, "如下", "以下", "见下", "见后", "见次", "次条", "次款", "次项", "次节") {
		return true
	}
	if strings.Contains(norm, "下") && hasPrefixOptionalYiSuffix(norm, "下", "条款项节文述列") {
		return true
	}
	if strings.Contains(norm, "后") && hasPrefixOptionalYiSuffix(norm, "后", "条款项节文") {
		return true
	}
	return false
}

// matchContractBackwardScopeCue is a zero-regex exact equivalent of:
// 前[一]?[条款项节述文]|上[一]?[条款项节述文]|本[条款项]|依前|按前|仅限|仅适用|只适用|仅针对|只针对|仅用于|只用于|不适用|除外|例外|除非|豁免|免于|但书|另有约定|另行约定|以本[^。；\r\n]{0,16}为准|调整为|变更为|修订|补充协议|补充说明|变更协议
func matchContractBackwardScopeCue(norm string) bool {
	if containsAny(norm,
		"本条", "本款", "本项", "依前", "按前", "仅限", "仅适用", "只适用",
		"仅针对", "只针对", "仅用于", "只用于", "不适用", "除外", "例外", "除非",
		"豁免", "免于", "但书", "另有约定", "另行约定", "调整为", "变更为",
		"修订", "补充协议", "补充说明", "变更协议") {
		return true
	}
	if strings.Contains(norm, "前") && hasPrefixOptionalYiSuffix(norm, "前", "条款项节述文") {
		return true
	}
	if strings.Contains(norm, "上") && hasPrefixOptionalYiSuffix(norm, "上", "条款项节述文") {
		return true
	}
	if strings.Contains(norm, "以本") && strings.Contains(norm, "为准") {
		return hasPrefixBoundedCue(norm, "以本", 16, "为准")
	}
	return false
}

func isRoutineChangeBoundary(s string) bool {
	if s == "" {
		return true
	}
	r, _ := utf8.DecodeRuneInString(s)
	switch r {
	case ' ', '\t', '\r', '\n', '　', '。', '，', ',', '；', ';', '：', ':', '、',
		'）', ')', '》', '」', '”', '"', '】', ']', '！', '!', '？', '?', '|', '/':
		return true
	}
	for _, tail := range []string{"流程", "制度", "规范", "台账", "记录", "机制", "要求", "工作", "工单", "日志", "窗口", "评审", "回退", "验证", "测试", "上线", "发布", "内", "及", "和", "与", "等", "的"} {
		if strings.HasPrefix(s, tail) {
			return true
		}
	}
	return false
}

func isTechChangeAfterAllowed(s string) bool {
	if isRoutineChangeBoundary(s) {
		return true
	}
	for _, lead := range []string{"需", "须", "应", "前", "后", "时", "中", "由", "按", "经", "走", "审批", "管理", "操作", "实施", "申请"} {
		if strings.HasPrefix(s, lead) {
			return true
		}
	}
	return false
}

func isRoutineITChangeAt(text string, abs int) bool {
	const needle = "变更"
	before := text[:abs]
	after := text[abs+len(needle):]
	// Only narrow well-bounded routine IT operations change-management terms
	// (never unbounded prefixes like "单"/"管理"/"实施"/"计划" that could mask
	// "变更单价", "变更管理费", "变更实施期限", or "变更计划交付次数").
	for _, suf := range []string{"审批", "管理", "流程", "记录", "工单", "台账", "日志", "窗口", "评审", "回退"} {
		if strings.HasPrefix(after, suf) {
			rest := after[len(suf):]
			if isRoutineChangeBoundary(rest) {
				return true
			}
		}
	}
	for _, pre := range []string{"配置", "版本", "代码"} {
		if strings.HasSuffix(before, pre) && isTechChangeAfterAllowed(after) {
			return true
		}
	}
	return false
}

func hasNonRoutineContractChange(text string) bool {
	if containsAny(text,
		"变更协议", "变更条款", "变更约定", "变更为", "合同变更", "协议变更",
		"条款变更", "内容变更", "范围变更", "期限变更", "金额变更", "费用变更",
		"主体变更", "书面变更", "协商变更", "重大变更", "擅自变更",
		"改为", "调至", "调整为", "延长至", "缩短至", "减少至", "增加至") {
		return true
	}
	const needle = "变更"
	for pos := 0; pos < len(text); {
		idx := strings.Index(text[pos:], needle)
		if idx < 0 {
			return false
		}
		abs := pos + idx
		if !isRoutineITChangeAt(text, abs) {
			return true
		}
		pos = abs + len(needle)
	}
	return false
}

// matchContractException recalls genuine contract exceptions, revocations,
// deferrals, and term amendments while avoiding false recall on bounded routine
// IT operations change-management phrases (e.g. "故障处置与变更审批").
func matchContractException(text string) bool {
	if containsAny(text,
		"除外", "例外", "除非", "豁免", "免于", "无需",
		"另有约定", "另行约定", "但是", "延期", "取消", "作废", "撤销", "不适用") {
		return true
	}
	if strings.Contains(text, "变更") && hasNonRoutineContractChange(text) {
		return true
	}
	if strings.Contains(text, "除") && strings.Contains(text, "外") && hasPrefixBoundedCue(text, "除", 48, "外") {
		return true
	}
	if strings.Contains(text, "但") && containsAny(text, "不计入", "免除", "另行") && hasPrefixBoundedCue(text, "但", 24, "不计入", "免除", "另行") {
		return true
	}
	return false
}

// matchContractSupplement is a zero-regex exact equivalent of:
// 补充协议|补充约定|补充说明|变更协议|修订|修正|附则|附件|以本[补充变更]*协议为准|以[^。；\r\n]{0,24}为准|取代|替代|优先适用
func matchContractSupplement(text string) bool {
	if containsAny(text,
		"补充协议", "补充约定", "补充说明", "变更协议", "修订", "修正",
		"附则", "附件", "取代", "替代", "优先适用") {
		return true
	}
	if strings.Contains(text, "以") && strings.Contains(text, "为准") {
		if hasPrefixBoundedCue(text, "以", 24, "为准") {
			return true
		}
		for start := 0; start < len(text); {
			idx := strings.Index(text[start:], "以本")
			if idx < 0 {
				break
			}
			pos := start + idx + len("以本")
			rest := text[pos:]
			for rest != "" {
				r, sz := utf8.DecodeRuneInString(rest)
				if r == '补' || r == '充' || r == '变' || r == '更' {
					rest = rest[sz:]
					continue
				}
				break
			}
			if strings.HasPrefix(rest, "协议为准") {
				return true
			}
			start = pos
		}
	}
	return false
}

// contractUnitMeta holds strictly rule-independent offsets and metadata for
// one contract unit relative to its own contract file. It contains no source
// text, no delivery evidence, and no verdicts.
type contractUnitMeta struct {
	RelUnit               int      `json:"u"`
	Kinds                 string   `json:"k,omitempty"`
	ClauseTag             string   `json:"c,omitempty"`
	IsTopArticle          bool     `json:"ta,omitempty"`
	CanonicalClause       string   `json:"cc,omitempty"`
	BodyRefs              []string `json:"br,omitempty"`
	EndsMidSentence       bool     `json:"ms,omitempty"`
	HasContinuationMarker bool     `json:"cm,omitempty"`
	HasForwardRef         bool     `json:"fr,omitempty"`
	HasBackwardOrScopeCue bool     `json:"bs,omitempty"`
	HasMainContractRef    bool     `json:"mr,omitempty"`
	HasException          bool     `json:"ex,omitempty"`
	IsSupplement          bool     `json:"sp,omitempty"`
	FirstAnchor           [2]int   `json:"fa,omitempty"`
	Anchors               [][2]int `json:"an,omitempty"`
}

// contractFileIndex is the cached, rule-independent Stage-0 index of a single
// contract file, keyed by contractKey. A server restart empties the cache.
type contractFileIndex struct {
	Version            int                `json:"v"`
	UnitCount          int                `json:"n"`
	FactCount          int                `json:"fc"`
	Entries            []contractUnitMeta `json:"e"`
	ExceptionRelUnits  []int              `json:"ex,omitempty"`
	SupplementRelUnits []int              `json:"sp,omitempty"`
}

type contractLedgerCacheEntry struct {
	key   string
	bytes int
	index *contractFileIndex
}

// contractLedgerCache is a byte-bounded LRU cache (max 8 contracts, max 4 MiB
// serialized cap) storing rule-independent contract offsets and metadata only.
type contractLedgerCache struct {
	mu         sync.Mutex
	maxEntries int
	maxBytes   int
	usedBytes  int
	entries    []contractLedgerCacheEntry
}

func newContractLedgerCache() *contractLedgerCache {
	return &contractLedgerCache{
		maxEntries: contractLedgerMaxEntries,
		maxBytes:   contractLedgerMaxBytes,
	}
}

func (c *contractLedgerCache) limits() (int, int) {
	maxEntries := c.maxEntries
	if maxEntries <= 0 {
		maxEntries = contractLedgerMaxEntries
	}
	maxBytes := c.maxBytes
	if maxBytes <= 0 {
		maxBytes = contractLedgerMaxBytes
	}
	return maxEntries, maxBytes
}

func (c *contractLedgerCache) get(key string) (*contractFileIndex, bool) {
	if c == nil || key == "" {
		return nil, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for i, e := range c.entries {
		if e.key == key {
			if i > 0 {
				copy(c.entries[1:i+1], c.entries[:i])
				c.entries[0] = e
			}
			return e.index, true
		}
	}
	return nil, false
}

func (c *contractLedgerCache) put(key string, idx *contractFileIndex) bool {
	if c == nil || key == "" || idx == nil {
		return false
	}
	size := len(pack(idx)) + len(key)
	c.mu.Lock()
	defer c.mu.Unlock()
	maxEntries, maxBytes := c.limits()
	if size > maxBytes {
		return false
	}
	for i, e := range c.entries {
		if e.key == key {
			c.usedBytes += size - e.bytes
			e.bytes = size
			e.index = idx
			if i > 0 {
				copy(c.entries[1:i+1], c.entries[:i])
			}
			c.entries[0] = e
			for len(c.entries) > 1 && c.usedBytes > maxBytes {
				tail := c.entries[len(c.entries)-1]
				c.entries = c.entries[:len(c.entries)-1]
				c.usedBytes -= tail.bytes
			}
			return true
		}
	}
	for len(c.entries) > 0 && (len(c.entries) >= maxEntries || c.usedBytes+size > maxBytes) {
		tail := c.entries[len(c.entries)-1]
		c.entries = c.entries[:len(c.entries)-1]
		c.usedBytes -= tail.bytes
	}
	c.entries = append(c.entries, contractLedgerCacheEntry{})
	copy(c.entries[1:], c.entries)
	c.entries[0] = contractLedgerCacheEntry{key: key, bytes: size, index: idx}
	c.usedBytes += size
	return true
}

func (c *contractLedgerCache) stats() (entries, usedBytes int) {
	if c == nil {
		return 0, 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.entries), c.usedBytes
}

func (c *contractLedgerCache) reset() {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.entries = nil
	c.usedBytes = 0
}

// contractLedgerFile describes one contract or supplement file indexed by the ledger.
type contractLedgerFile struct {
	Ref         int    `json:"ref"`
	FileID      string `json:"file_id"`
	Name        string `json:"name"`
	Purpose     string `json:"purpose"`
	ContractKey string `json:"contract_key"`
	FirstUnit   int    `json:"first_unit"`
	LastUnit    int    `json:"last_unit"`
	Cached      bool   `json:"cached"`
}

// contractClauseEntry is one compact clause anchor in the Stage-0 ledger.
type contractClauseEntry struct {
	Unit                     int      `json:"unit"`
	FileRef                  int      `json:"file_ref"`
	FileID                   string   `json:"file_id"`
	Position                 string   `json:"position"`
	ClauseRef                string   `json:"clause_ref,omitempty"`
	IsTopArticle             bool     `json:"is_top_article,omitempty"`
	CanonicalClause          string   `json:"canonical_clause,omitempty"`
	BodyRefs                 []string `json:"body_refs,omitempty"`
	EndsMidSentence          bool     `json:"ends_mid_sentence,omitempty"`
	HasContinuationMarker    bool     `json:"has_continuation_marker,omitempty"`
	HasForwardRef            bool     `json:"has_forward_ref,omitempty"`
	HasBackwardOrScopeCue    bool     `json:"has_backward_or_scope_cue,omitempty"`
	HasMainContractRef       bool     `json:"has_main_contract_ref,omitempty"`
	Kinds                    string   `json:"kinds"`
	Snippet                  string   `json:"snippet,omitempty"`
	HasException             bool     `json:"has_exception,omitempty"`
	IsSupplement             bool     `json:"is_supplement,omitempty"`
	ExceptionUnits           []int    `json:"exception_units,omitempty"`
	SupplementUnits          []int    `json:"supplement_units,omitempty"`
	AmbiguousSupplementUnits []int    `json:"ambiguous_supplement_units,omitempty"`
	TargetFileRefs           []int    `json:"target_file_refs,omitempty"`
	AmbiguousTarget          bool     `json:"ambiguous_target,omitempty"`
	Anchors                  [][3]int `json:"anchors,omitempty"`
}

// confirmedClauseEntry binds a manager-confirmed contract rule/clause to its
// verbatim contract unit when present in the current dossier.
type confirmedClauseEntry struct {
	RuleID   string `json:"rule_id,omitempty"`
	Title    string `json:"title,omitempty"`
	Standard string `json:"standard,omitempty"`
	Quote    string `json:"quote,omitempty"`
	FileID   string `json:"file_id,omitempty"`
	Locator  string `json:"locator,omitempty"`
	Unit     int    `json:"unit,omitempty"`
}

// contractOriginalUnit is a verbatim original contract passage pulled on demand
// for Stage-3 synthesis and checkedFinding quote verification.
type contractOriginalUnit struct {
	Unit    int
	FileRef int
	Passage passage
	Reason  string // "hit", "exception", "supplement", "confirmed", "neighbor"
}

// contractLedger is the Stage-0 compact contract ledger used as a stable KV
// prefix in Stage-1 file batches and as the exact verbatim lookup index in Stage 3.
type contractLedger struct {
	Version                  int                    `json:"version"`
	Key                      string                 `json:"key"`
	Files                    []contractLedgerFile   `json:"files"`
	Clauses                  []contractClauseEntry  `json:"clauses"`
	Confirmed                []confirmedClauseEntry `json:"confirmed_clauses,omitempty"`
	ExceptionUnits           []int                  `json:"exception_units,omitempty"`
	SupplementUnits          []int                  `json:"supplement_units,omitempty"`
	AmbiguousSupplementUnits []int                  `json:"ambiguous_supplement_units,omitempty"`
	PrefixPayload            M                      `json:"prefix_payload"`
	PrefixRunes              int                    `json:"prefix_runes"`
	ContractUnits            int                    `json:"contract_units"`
	CacheHits                int                    `json:"cache_hits"`
	CacheMisses              int                    `json:"cache_misses"`

	originals          map[int]passage
	unitFileRef        map[int]int
	unitFileID         map[int]string
	fileIsSupplement   map[int]bool
	suppTargetRefs     map[int]map[int]bool // supplement unit -> target main contract fileRefs (exact match)
	ambiguousSuppUnits map[int]bool         // supplement units with ambiguous attribution across >=2 main contracts
	unitBounds         map[int][2]int
	clauseByUnit       map[int]*contractClauseEntry
	tagUnits           map[string][]int
	canonUnits         map[string][]int
	refByCanon         map[string][]int
	confirmedByU       map[int]bool
}

func contractLedgerFileCacheKey(baseKey, purpose, fileName string) string {
	if baseKey == "" {
		return ""
	}
	return digest([]byte(pack([]any{contractLedgerVersion, baseKey, purpose, fileName})))
}

func isSupplementContractFile(purpose, name string) bool {
	if purpose == "supplement" {
		return true
	}
	return name != "" && containsAny(name, "补充", "变更协议", "修订", "附则", "附件", "增补")
}

func (l *contractLedger) sameContractFile(u, v int) bool {
	if l == nil {
		return false
	}
	if fu, ok := l.unitFileRef[u]; !ok || fu != l.unitFileRef[v] {
		return false
	}
	if idu := l.unitFileID[u]; idu != "" {
		return idu == l.unitFileID[v]
	}
	return true
}

// isCrossFileSupplementUnit reports whether contract unit v belongs to a
// genuine supplement/addendum file or explicitly amends a referenced main/prior
// contract (never an unrelated independent contract referring to "本合同").
func (l *contractLedger) isCrossFileSupplementUnit(v int) bool {
	if l == nil {
		return false
	}
	if l.fileIsSupplement[l.unitFileRef[v]] {
		return true
	}
	if c := l.clauseByUnit[v]; c != nil && c.IsSupplement && c.HasMainContractRef {
		return true
	}
	return false
}

// supplementAppliesToUnit reports whether cross-file supplement unit suppUnit
// unambiguously applies to targetUnit's contract file, OR is attribution-ambiguous
// across >=2 main contracts (returns applies, ambiguous).
func (l *contractLedger) supplementAppliesToUnit(suppUnit, targetUnit int) (applies bool, ambiguous bool) {
	if l == nil || !l.isCrossFileSupplementUnit(suppUnit) {
		return false, false
	}
	if l.sameContractFile(suppUnit, targetUnit) {
		return true, false
	}
	targetRef := l.unitFileRef[targetUnit]
	if targetRef <= 0 || l.fileIsSupplement[targetRef] {
		return false, false
	}
	if l.ambiguousSuppUnits[suppUnit] {
		return false, true
	}
	targets := l.suppTargetRefs[suppUnit]
	if len(targets) > 0 {
		return targets[targetRef], false
	}
	return false, false
}

func contractTitleCandidates(fileName, firstUnitText string) []string {
	seen := map[string]bool{}
	var out []string
	add := func(raw string) {
		n := normalizeForClauseMatch(strings.TrimSpace(raw))
		if n == "" || seen[n] {
			return
		}
		// Avoid overly short generic tokens that could falsely match pronouns/generic words.
		rlen := utf8.RuneCountInString(n)
		if rlen < 3 || n == "原合同" || n == "主合同" || n == "本合同" || n == "原协议" || n == "主协议" || n == "补充协议" || n == "合同" || n == "协议" {
			return
		}
		seen[n] = true
		out = append(out, n)
	}
	if fileName != "" {
		stem := fileName
		if dot := strings.LastIndexByte(stem, '.'); dot > 0 {
			stem = stem[:dot]
		}
		add(stem)
		if stripped := contractTrailingPageSuffix.ReplaceAllString(normalizeForClauseMatch(stem), ""); stripped != "" {
			add(stripped)
		}
	}
	if firstUnitText != "" {
		for _, m := range contractBookTitleRe.FindAllStringSubmatch(firstUnitText, 4) {
			if len(m) >= 2 {
				add(m[1])
			}
		}
	}
	return out
}

func matchContractTargets(text string, mainCandidates map[int][]string) []int {
	if text == "" || len(mainCandidates) == 0 {
		return nil
	}
	norm := normalizeForClauseMatch(text)
	// Extract explicit 《...》 references first for highest-precision matching.
	var quoted []string
	for _, m := range contractBookTitleRe.FindAllStringSubmatch(norm, -1) {
		if len(m) >= 2 && m[1] != "" {
			quoted = append(quoted, m[1])
		}
	}
	matched := map[int]bool{}
	if len(quoted) > 0 {
		for fRef, cands := range mainCandidates {
			for _, q := range quoted {
				for _, cand := range cands {
					if q == cand || strings.Contains(q, cand) || strings.Contains(cand, q) {
						matched[fRef] = true
						break
					}
				}
				if matched[fRef] {
					break
				}
			}
		}
		if len(matched) > 0 {
			return sortedIntKeys(matched)
		}
	}
	for fRef, cands := range mainCandidates {
		for _, cand := range cands {
			if strings.Contains(norm, cand) {
				matched[fRef] = true
				break
			}
		}
	}
	return sortedIntKeys(matched)
}

func filterLedgerKinds(facts []sourceFact) (string, [][2]int, [2]int) {
	const allowed = "OFSNDIQMP"
	var seen [256]bool
	var kinds strings.Builder
	var anchors [][2]int
	var first [2]int
	hasFirst := false
	for _, f := range facts {
		if len(f.Kind) != 1 || !strings.Contains(allowed, f.Kind) {
			continue
		}
		if !seen[f.Kind[0]] {
			seen[f.Kind[0]] = true
			kinds.WriteByte(f.Kind[0])
		}
		if !hasFirst {
			first = [2]int{f.Start, f.End}
			hasFirst = true
		}
		if len(anchors) < contractLedgerAnchorsPerUnitMax {
			dup := false
			for _, a := range anchors {
				if a[0] == f.Start && a[1] == f.End {
					dup = true
					break
				}
			}
			if !dup {
				anchors = append(anchors, [2]int{f.Start, f.End})
			}
		}
	}
	return kinds.String(), anchors, first
}

// parseChineseOrArabicNum normalizes Arabic ("20") and Chinese ("二十", "二十一",
// "一百零五") clause numerals into a positive integer so "第二十条" and "第20条"
// share the exact same canonical clause identity.
func parseChineseOrArabicNum(s string) (int, bool) {
	if s == "" {
		return 0, false
	}
	// Pure ASCII digits.
	allDigits := true
	val := 0
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			allDigits = false
			break
		}
		val = val*10 + int(s[i]-'0')
	}
	if allDigits {
		return val, val > 0
	}
	// Positional or unit-based Chinese numerals.
	digitMap := map[rune]int{
		'零': 0, '〇': 0, '一': 1, '二': 2, '两': 2, '三': 3, '四': 4,
		'五': 5, '六': 6, '七': 7, '八': 8, '九': 9,
	}
	unitMap := map[rune]int{'十': 10, '百': 100, '千': 1000}
	hasUnit := false
	for _, r := range s {
		if unitMap[r] > 0 {
			hasUnit = true
			break
		}
	}
	if !hasUnit {
		total := 0
		for _, r := range s {
			d, ok := digitMap[r]
			if !ok {
				return 0, false
			}
			total = total*10 + d
		}
		return total, total > 0
	}
	total, cur := 0, 0
	for _, r := range s {
		if d, ok := digitMap[r]; ok {
			cur = d
			continue
		}
		if u := unitMap[r]; u > 0 {
			if cur == 0 {
				cur = 1
			}
			total += cur * u
			cur = 0
			continue
		}
		return 0, false
	}
	total += cur
	return total, total > 0
}

func canonicalClauseKey(numStr, kind string) string {
	n, ok := parseChineseOrArabicNum(numStr)
	if !ok || kind == "" {
		return ""
	}
	return fmt.Sprintf("%s:%d", kind, n)
}

// textEndsMidSentence reports whether a contract unit ends mid-sentence or with
// a forward lead-in colon, indicating syntactic continuity into the next unit.
func textEndsMidSentence(text string) bool {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return false
	}
	lastRune, _ := utf8.DecodeLastRuneInString(trimmed)
	switch lastRune {
	case '。', '！', '？', '；', '!', '?', ';':
		return false
	case '，', '、', '：', ':', ',', '—', '-':
		return true
	}
	// Find the last sentence terminator; if trailing content after it contains
	// any CJK rune or clause punctuation (e.g. "...。一级系统的"), the unit
	// ends mid-sentence. Pure ASCII marker suffixes after '。' (e.g. "。QA20KEY")
	// do not indicate a broken sentence.
	lastTerm := strings.LastIndexAny(trimmed, "。！？；!?;")
	if lastTerm < 0 {
		return true
	}
	tail := trimmed[lastTerm:]
	_, size := utf8.DecodeRuneInString(tail)
	tail = strings.TrimSpace(tail[size:])
	for _, r := range tail {
		if (r >= 0x4E00 && r <= 0x9FFF) || strings.ContainsRune("，、：:,", r) {
			return true
		}
	}
	return false
}

// normalizeForClauseMatch produces a matching-only normalized copy of text
// (folding full-width ASCII digits ０-９ -> 0-9, full-width parentheses -> (),
// and removing horizontal spaces/full-width spaces from PDF/OCR extraction)
// without ever mutating stored verbatim text, offsets, or citations.
func normalizeForClauseMatch(text string) string {
	// Zero-alloc fast path when text needs no normalization.
	firstMod := -1
	for i := 0; i < len(text); {
		b := text[i]
		if b < utf8.RuneSelf {
			if b == ' ' || b == '\t' {
				firstMod = i
				break
			}
			i++
			continue
		}
		r, sz := utf8.DecodeRuneInString(text[i:])
		if r == '\u3000' || r == '\u00A0' || (r >= '０' && r <= '９') || r == '（' || r == '）' {
			firstMod = i
			break
		}
		i += sz
	}
	if firstMod < 0 {
		return text
	}
	var b strings.Builder
	b.Grow(len(text))
	b.WriteString(text[:firstMod])
	for _, r := range text[firstMod:] {
		switch {
		case r == ' ' || r == '\t' || r == '\u3000' || r == '\u00A0':
			continue
		case r >= '０' && r <= '９':
			b.WriteRune('0' + (r - '０'))
		case r == '（':
			b.WriteByte('(')
		case r == '）':
			b.WriteByte(')')
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

func extractContractUnitMeta(i int, p passage, isSuppFile bool) (meta contractUnitMeta, factsCount int, hasMeta, hasExc, isSupp bool) {
	facts := extractSourceFacts(p)
	factsCount = len(facts)
	kinds, anchors, first := filterLedgerKinds(facts)
	trimmed := strings.TrimSpace(p.text)
	norm := normalizeForClauseMatch(trimmed)
	clauseTag := ""
	isTopArticle := false
	canonClause := ""
	bodyStart := 0
	if norm != "" {
		r, _ := utf8.DecodeRuneInString(norm)
		if r == '第' || r == '(' || (r >= '0' && r <= '9') || strings.ContainsRune("一二三四五六七八九十", r) {
			if loc := contractClauseHeadingRe.FindStringIndex(norm); loc != nil && loc[0] == 0 {
				clauseTag = norm[loc[0]:loc[1]]
				bodyStart = loc[1]
			}
			if m := contractTopArticleHeadingRe.FindStringSubmatchIndex(norm); m != nil && m[0] == 0 {
				isTopArticle = true
				canonClause = canonicalClauseKey(norm[m[2]:m[3]], norm[m[4]:m[5]])
				if m[1] > bodyStart {
					bodyStart = m[1]
				}
			}
		}
	}
	// Extract explicit body cross-clause references (e.g. "第二十条", "第20条",
	// "第２０条", "第 二 十 条") on the normalized matching copy, excluding the
	// unit's own leading article heading.
	var bodyRefs []string
	bodyText := norm[bodyStart:]
	if strings.ContainsRune(bodyText, '第') {
		seenRef := map[string]bool{}
		for _, m := range contractArticleRefRe.FindAllStringSubmatch(bodyText, -1) {
			if len(m) < 3 {
				continue
			}
			ck := canonicalClauseKey(m[1], m[2])
			if ck != "" && ck != canonClause && !seenRef[ck] {
				seenRef[ck] = true
				bodyRefs = append(bodyRefs, ck)
			}
		}
		sort.Strings(bodyRefs)
	}
	endsMid := textEndsMidSentence(trimmed)
	hasCont := matchContractContinuation(norm)
	hasFwd := matchContractForwardRef(norm)
	hasBackScope := matchContractBackwardScopeCue(norm)
	hasMainRef := containsAny(norm, "原合同", "主合同", "原协议", "主协议")
	hasExc = strings.Contains(kinds, "N") && matchContractException(p.text)
	isSupp = isSuppFile || matchContractSupplement(p.text)
	if kinds == "" && clauseTag == "" && !hasExc && !isSupp && len(bodyRefs) == 0 && !endsMid && !hasCont && !hasFwd && !hasBackScope && !hasMainRef {
		return meta, factsCount, false, hasExc, isSupp
	}
	if !hasFirstSpan(first) && len(p.text) > 0 {
		rlen := utf8.RuneCountInString(p.text)
		first = [2]int{0, min(rlen, contractLedgerSnippetMaxRunes)}
	}
	meta = contractUnitMeta{
		RelUnit:               i,
		Kinds:                 kinds,
		ClauseTag:             clauseTag,
		IsTopArticle:          isTopArticle,
		CanonicalClause:       canonClause,
		BodyRefs:              bodyRefs,
		EndsMidSentence:       endsMid,
		HasContinuationMarker: hasCont,
		HasForwardRef:         hasFwd,
		HasBackwardOrScopeCue: hasBackScope,
		HasMainContractRef:    hasMainRef,
		HasException:          hasExc,
		IsSupplement:          isSupp,
		FirstAnchor:           first,
		Anchors:               anchors,
	}
	return meta, factsCount, true, hasExc, isSupp
}

func extractContractFileIndex(units []indexedSource, purpose string) *contractFileIndex {
	idx := &contractFileIndex{
		Version:   contractLedgerVersion,
		UnitCount: len(units),
		Entries:   make([]contractUnitMeta, 0, len(units)),
	}
	isSuppFile := purpose == "supplement"
	workers := min(runtime.GOMAXPROCS(0), 4)
	if len(units) < 64 || workers <= 1 {
		for i, u := range units {
			meta, fc, hasMeta, hasExc, isSupp := extractContractUnitMeta(i, u.fact.original, isSuppFile)
			idx.FactCount += fc
			if hasExc {
				idx.ExceptionRelUnits = append(idx.ExceptionRelUnits, i)
			}
			if isSupp {
				idx.SupplementRelUnits = append(idx.SupplementRelUnits, i)
			}
			if hasMeta {
				idx.Entries = append(idx.Entries, meta)
			}
		}
		return idx
	}
	type unitOut struct {
		meta    contractUnitMeta
		facts   int
		hasMeta bool
		hasExc  bool
		isSupp  bool
	}
	results := make([]unitOut, len(units))
	var wg sync.WaitGroup
	chunk := (len(units) + workers - 1) / workers
	for w := 0; w < workers; w++ {
		start := w * chunk
		if start >= len(units) {
			break
		}
		end := min(len(units), start+chunk)
		wg.Add(1)
		go func(lo, hi int) {
			defer wg.Done()
			for i := lo; i < hi; i++ {
				meta, fc, hasMeta, hasExc, isSupp := extractContractUnitMeta(i, units[i].fact.original, isSuppFile)
				results[i] = unitOut{meta: meta, facts: fc, hasMeta: hasMeta, hasExc: hasExc, isSupp: isSupp}
			}
		}(start, end)
	}
	wg.Wait()
	for i, r := range results {
		idx.FactCount += r.facts
		if r.hasExc {
			idx.ExceptionRelUnits = append(idx.ExceptionRelUnits, i)
		}
		if r.isSupp {
			idx.SupplementRelUnits = append(idx.SupplementRelUnits, i)
		}
		if r.hasMeta {
			idx.Entries = append(idx.Entries, r.meta)
		}
	}
	return idx
}

func hasFirstSpan(span [2]int) bool {
	return span[1] > span[0]
}

func snippetFromSpan(text string, span [2]int, maxRunes int) string {
	runes := []rune(text)
	if len(runes) == 0 {
		return ""
	}
	start, end := span[0], span[1]
	if start < 0 || start >= len(runes) {
		start = 0
	}
	if end <= start || end > len(runes) {
		end = len(runes)
	}
	if end-start > maxRunes {
		end = start + maxRunes
	}
	return strings.TrimSpace(string(runes[start:end]))
}

func ledgerIndexedUnits(set evidenceSet) []indexedSource {
	if set.index != nil && len(set.index.units) == len(set.reviewFacts) {
		return set.index.units
	}
	refs := map[string]int{}
	for _, group := range [][]M{set.files, set.contracts} {
		for _, f := range group {
			refs[str(f, "id")] = len(refs) + 1
		}
	}
	units := make([]indexedSource, len(set.reviewFacts))
	for i := range set.reviewFacts {
		f := &set.reviewFacts[i]
		p := f.original
		fileRef := refs[str(p.file, "id")]
		if fileRef == 0 {
			fileRef = len(refs) + 1
			refs[str(p.file, "id")] = fileRef
		}
		units[i] = indexedSource{fact: f, file: fileRef}
	}
	return units
}

// buildContractLedger constructs the Stage-0 deterministic + confirmed-clause
// compact contract ledger without a shared server cache.
func buildContractLedger(owner string, set evidenceSet, confirmedClauses []M) *contractLedger {
	return buildContractLedgerWithCache(nil, owner, set, confirmedClauses)
}

// buildContractLedger constructs the Stage-0 compact contract ledger using the
// server's byte-bounded contractLedgerCache.
func (s *Server) buildContractLedger(owner string, set evidenceSet, confirmedClauses []M) *contractLedger {
	return buildContractLedgerWithCache(s.ledgerCache(), owner, set, confirmedClauses)
}

func buildContractLedgerWithCache(cache *contractLedgerCache, owner string, set evidenceSet, confirmedClauses []M) *contractLedger {
	units := ledgerIndexedUnits(set)
	est := len(units)
	ledger := &contractLedger{
		Version:            contractLedgerVersion,
		originals:          make(map[int]passage, est),
		unitFileRef:        make(map[int]int, est),
		unitFileID:         make(map[int]string, est),
		fileIsSupplement:   map[int]bool{},
		suppTargetRefs:     map[int]map[int]bool{},
		ambiguousSuppUnits: map[int]bool{},
		unitBounds:         make(map[int][2]int, est),
		clauseByUnit:       make(map[int]*contractClauseEntry, est),
		tagUnits:           map[string][]int{},
		canonUnits:         map[string][]int{},
		refByCanon:         map[string][]int{},
		confirmedByU:       map[int]bool{},
	}
	var fileKeys []string
	excSet := map[int]bool{}
	suppSet := map[int]bool{}
	fileExcUnits := map[int]map[int]bool{}
	fileSuppUnits := map[int]map[int]bool{}
	firstSpans := make(map[int][2]int, est)

	for i := 0; i < len(units); {
		j := i + 1
		for j < len(units) && units[j].file == units[i].file {
			j++
		}
		if !units[i].fact.original.contract {
			i = j
			continue
		}
		slice := units[i:j]
		f := slice[0].fact.original.file
		fileID := str(f, "id")
		fileRef := slice[0].file
		fileName := str(f, "name")
		purpose := str(f, "purpose")
		if purpose == "" {
			purpose = "contract"
		}
		isSuppFile := isSupplementContractFile(purpose, fileName)
		ledger.fileIsSupplement[fileRef] = isSuppFile
		firstUnit := i + 1
		lastUnit := j
		ledger.ContractUnits += len(slice)
		for k, u := range slice {
			unitNum := firstUnit + k
			ledger.originals[unitNum] = u.fact.original
			ledger.unitFileRef[unitNum] = fileRef
			ledger.unitFileID[unitNum] = fileID
			ledger.unitBounds[unitNum] = [2]int{firstUnit, lastUnit}
		}

		ck := contractLedgerFileCacheKey(contractKey(owner, slice), purpose, fileName)
		var fi *contractFileIndex
		cached := false
		if ck != "" && cache != nil {
			fi, cached = cache.get(ck)
		}
		if cached {
			ledger.CacheHits++
		} else {
			extractPurpose := purpose
			if isSuppFile {
				extractPurpose = "supplement"
			}
			fi = extractContractFileIndex(slice, extractPurpose)
			ledger.CacheMisses++
			if ck != "" && cache != nil {
				cache.put(ck, fi)
			}
		}
		keyForDigest := ck
		if keyForDigest == "" {
			// Fallback deterministic key for uncached/synthetic test fixtures.
			parts := make([]string, len(slice))
			for k, u := range slice {
				parts[k] = digest([]byte(fmt.Sprintf("%d:%d:%s", u.fact.original.start, k, u.fact.original.text)))
			}
			keyForDigest = digest([]byte(pack([]any{contractLedgerVersion, owner, fileID, fileName, purpose, parts})))
		}
		fileKeys = append(fileKeys, keyForDigest)
		ledger.Files = append(ledger.Files, contractLedgerFile{
			Ref:         fileRef,
			FileID:      fileID,
			Name:        str(f, "name"),
			Purpose:     purpose,
			ContractKey: keyForDigest,
			FirstUnit:   firstUnit,
			LastUnit:    lastUnit,
			Cached:      cached,
		})

		fExc := map[int]bool{}
		for _, rel := range fi.ExceptionRelUnits {
			u := firstUnit + rel
			excSet[u] = true
			fExc[u] = true
		}
		fileExcUnits[fileRef] = fExc

		fSupp := map[int]bool{}
		for _, rel := range fi.SupplementRelUnits {
			u := firstUnit + rel
			suppSet[u] = true
			fSupp[u] = true
		}
		fileSuppUnits[fileRef] = fSupp

		for _, meta := range fi.Entries {
			if meta.RelUnit < 0 || meta.RelUnit >= len(slice) {
				continue
			}
			uNum := firstUnit + meta.RelUnit
			src := slice[meta.RelUnit].fact.original
			absAnchors := make([][3]int, len(meta.Anchors))
			for aIdx, a := range meta.Anchors {
				absAnchors[aIdx] = [3]int{uNum, a[0], a[1]}
			}
			firstSpans[uNum] = meta.FirstAnchor
			entry := contractClauseEntry{
				Unit:                  uNum,
				FileRef:               fileRef,
				FileID:                fileID,
				Position:              str(src.seg, "locator_label"),
				ClauseRef:             meta.ClauseTag,
				IsTopArticle:          meta.IsTopArticle,
				CanonicalClause:       meta.CanonicalClause,
				BodyRefs:              meta.BodyRefs,
				EndsMidSentence:       meta.EndsMidSentence,
				HasContinuationMarker: meta.HasContinuationMarker,
				HasForwardRef:         meta.HasForwardRef,
				HasBackwardOrScopeCue: meta.HasBackwardOrScopeCue,
				HasMainContractRef:    meta.HasMainContractRef,
				Kinds:                 meta.Kinds,
				HasException:          meta.HasException,
				IsSupplement:          meta.IsSupplement,
				Anchors:               absAnchors,
			}
			if meta.ClauseTag != "" {
				ledger.tagUnits[meta.ClauseTag] = append(ledger.tagUnits[meta.ClauseTag], uNum)
			}
			if meta.CanonicalClause != "" {
				ledger.canonUnits[meta.CanonicalClause] = append(ledger.canonUnits[meta.CanonicalClause], uNum)
			}
			for _, ref := range meta.BodyRefs {
				ledger.refByCanon[ref] = append(ledger.refByCanon[ref], uNum)
			}
			ledger.Clauses = append(ledger.Clauses, entry)
		}
		i = j
	}

	// Build unit lookup and resolve supplement-to-main-contract target attribution
	// BEFORE linking cross-file SupplementUnits so a named supplement for Contract B
	// never leaks into Contract A, while an unattributed generic supplement across
	// >=2 main contracts is flagged ambiguous instead of dropped or falsely bound.
	for idx := range ledger.Clauses {
		c := &ledger.Clauses[idx]
		ledger.clauseByUnit[c.Unit] = c
	}
	mainContractRefs := []int{}
	mainCandidates := map[int][]string{}
	for _, lf := range ledger.Files {
		if !ledger.fileIsSupplement[lf.Ref] {
			mainContractRefs = append(mainContractRefs, lf.Ref)
			firstText := ""
			if orig, ok := ledger.originals[lf.FirstUnit]; ok {
				firstText = orig.text
			}
			mainCandidates[lf.Ref] = contractTitleCandidates(lf.Name, firstText)
		}
	}
	// Precompute file-level target matches for each supplement file.
	suppFileMatches := map[int][]int{}
	for _, lf := range ledger.Files {
		if !ledger.fileIsSupplement[lf.Ref] {
			continue
		}
		if m := matchContractTargets(lf.Name, mainCandidates); len(m) > 0 {
			suppFileMatches[lf.Ref] = m
			continue
		}
		var sb strings.Builder
		for u := lf.FirstUnit; u <= lf.LastUnit; u++ {
			if orig, ok := ledger.originals[u]; ok {
				sb.WriteString(orig.text)
				sb.WriteByte('\n')
			}
		}
		if m := matchContractTargets(sb.String(), mainCandidates); len(m) > 0 {
			suppFileMatches[lf.Ref] = m
		}
	}
	ambigSet := map[int]bool{}
	for u := range suppSet {
		if !ledger.isCrossFileSupplementUnit(u) {
			continue
		}
		var matched []int
		if orig, ok := ledger.originals[u]; ok {
			matched = matchContractTargets(orig.text, mainCandidates)
		}
		if len(matched) == 0 {
			matched = suppFileMatches[ledger.unitFileRef[u]]
		}
		if len(matched) == 0 {
			if len(mainContractRefs) == 1 {
				matched = []int{mainContractRefs[0]}
			} else if len(mainContractRefs) >= 2 {
				ledger.ambiguousSuppUnits[u] = true
				ambigSet[u] = true
				if c := ledger.clauseByUnit[u]; c != nil {
					c.AmbiguousTarget = true
				}
				continue
			}
		}
		if len(matched) > 0 {
			tmap := make(map[int]bool, len(matched))
			for _, ref := range matched {
				tmap[ref] = true
			}
			ledger.suppTargetRefs[u] = tmap
			if c := ledger.clauseByUnit[u]; c != nil {
				c.TargetFileRefs = matched
			}
		}
	}

	for idx := range ledger.Clauses {
		c := &ledger.Clauses[idx]
		bounds := ledger.unitBounds[c.Unit]
		var exUnits, spUnits, ambSpUnits []int
		addUnique := func(dst *[]int, seen map[int]bool, u int) {
			if u >= bounds[0] && u <= bounds[1] && !seen[u] {
				seen[u] = true
				*dst = append(*dst, u)
			}
		}
		exSeen := map[int]bool{}
		spSeen := map[int]bool{}
		ambSeen := map[int]bool{}
		fExc := fileExcUnits[c.FileRef]
		fSupp := fileSuppUnits[c.FileRef]
		for _, neighbor := range []int{c.Unit - 1, c.Unit, c.Unit + 1} {
			if fExc[neighbor] {
				addUnique(&exUnits, exSeen, neighbor)
			}
			if fSupp[neighbor] {
				addUnique(&spUnits, spSeen, neighbor)
			}
		}
		linkSuppPeer := func(peer int) {
			if !suppSet[peer] {
				return
			}
			if ledger.sameContractFile(c.Unit, peer) {
				if !spSeen[peer] {
					spSeen[peer] = true
					spUnits = append(spUnits, peer)
				}
				return
			}
			applies, ambiguous := ledger.supplementAppliesToUnit(peer, c.Unit)
			if applies && !spSeen[peer] {
				spSeen[peer] = true
				spUnits = append(spUnits, peer)
			} else if ambiguous && !ambSeen[peer] {
				ambSeen[peer] = true
				ambSpUnits = append(ambSpUnits, peer)
			}
		}
		if c.ClauseRef != "" {
			for _, peer := range ledger.tagUnits[c.ClauseRef] {
				sameFile := ledger.sameContractFile(c.Unit, peer)
				if excSet[peer] && sameFile && !exSeen[peer] {
					exSeen[peer] = true
					exUnits = append(exUnits, peer)
				}
				linkSuppPeer(peer)
			}
		}
		if c.CanonicalClause != "" {
			for _, peer := range ledger.canonUnits[c.CanonicalClause] {
				sameFile := ledger.sameContractFile(c.Unit, peer)
				if excSet[peer] && sameFile && !exSeen[peer] {
					exSeen[peer] = true
					exUnits = append(exUnits, peer)
				}
				linkSuppPeer(peer)
			}
			for _, peer := range ledger.refByCanon[c.CanonicalClause] {
				linkSuppPeer(peer)
			}
		}
		sort.Ints(exUnits)
		sort.Ints(spUnits)
		sort.Ints(ambSpUnits)
		c.ExceptionUnits = exUnits
		c.SupplementUnits = spUnits
		c.AmbiguousSupplementUnits = ambSpUnits
	}

	ledger.ExceptionUnits = sortedIntKeys(excSet)
	ledger.SupplementUnits = sortedIntKeys(suppSet)
	ledger.AmbiguousSupplementUnits = sortedIntKeys(ambigSet)
	ledger.Confirmed = extractConfirmedClauses(confirmedClauses, ledger)
	for _, cc := range ledger.Confirmed {
		if cc.Unit > 0 {
			ledger.confirmedByU[cc.Unit] = true
		}
	}

	ledger.Key = digest([]byte(pack([]any{contractLedgerVersion, fileKeys, ledger.Confirmed})))
	ledger.PrefixPayload = buildLedgerPrefixPayload(ledger, firstSpans)
	ledger.PrefixRunes = packedRuneCount(ledger.PrefixPayload)
	return ledger
}

func sortedIntKeys(m map[int]bool) []int {
	if len(m) == 0 {
		return nil
	}
	out := make([]int, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Ints(out)
	return out
}

func extractConfirmedClauses(inputs []M, ledger *contractLedger) []confirmedClauseEntry {
	if len(inputs) == 0 {
		return nil
	}
	var out []confirmedClauseEntry
	seen := map[string]bool{}
	matchUnit := func(fileID, locator, quote string) int {
		if quote == "" && locator == "" {
			return 0
		}
		// Prefer exact file + locator + quote match, then quote-only match.
		var units []int
		for u := range ledger.originals {
			units = append(units, u)
		}
		sort.Ints(units)
		best := 0
		for _, u := range units {
			p := ledger.originals[u]
			if fileID != "" && str(p.file, "id") != fileID {
				continue
			}
			if quote != "" && strings.Contains(p.text, quote) {
				if locator == "" || str(p.seg, "locator_label") == locator {
					return u
				}
				if best == 0 {
					best = u
				}
			}
		}
		return best
	}
	add := func(entry confirmedClauseEntry) {
		key := entry.RuleID + "\x00" + entry.FileID + "\x00" + entry.Locator + "\x00" + entry.Quote + "\x00" + entry.Standard
		if seen[key] {
			return
		}
		seen[key] = true
		if entry.Unit == 0 {
			entry.Unit = matchUnit(entry.FileID, entry.Locator, entry.Quote)
		}
		out = append(out, entry)
	}
	for _, item := range inputs {
		if item == nil {
			continue
		}
		// Support merged review points with contract_rule_refs (from mergeDecisions).
		if refs := maps(item["contract_rule_refs"]); len(refs) > 0 {
			for _, rr := range refs {
				cit := object(rr["citation"])
				add(confirmedClauseEntry{
					RuleID:   str(item, "id"),
					Title:    str(item, "title"),
					Standard: str(item, "standard"),
					Quote:    str(cit, "quote"),
					FileID:   str(cit, "snapshot_file_id"),
					Locator:  str(cit, "locator_label"),
				})
			}
			continue
		}
		// Support raw confirmed contract rule rows.
		dec := object(item["decision"])
		if dec != nil && !has([]string{"accept", "edit"}, str(dec, "action")) {
			continue
		}
		cit := object(item["citation"])
		quote := str(item, "quote")
		if quote == "" {
			quote = str(cit, "quote")
		}
		fileID := str(item, "file_id")
		if fileID == "" {
			fileID = str(cit, "snapshot_file_id")
		}
		locator := str(item, "locator")
		if locator == "" {
			locator = str(cit, "locator_label")
		}
		standard := str(item, "standard")
		if s := str(dec, "standard"); s != "" {
			standard = s
		}
		if quote == "" && standard == "" && str(item, "contract_basis") == "" {
			continue
		}
		if standard == "" {
			standard = str(item, "contract_basis")
		}
		add(confirmedClauseEntry{
			RuleID:   str(item, "id"),
			Title:    str(item, "title"),
			Standard: standard,
			Quote:    quote,
			FileID:   fileID,
			Locator:  locator,
			Unit:     num(item, "unit", 0),
		})
	}
	return out
}

func buildLedgerPrefixPayload(ledger *contractLedger, firstSpans map[int][2]int) M {
	files := make([]M, 0, len(ledger.Files))
	for _, f := range ledger.Files {
		files = append(files, M{
			"ref":        f.Ref,
			"name":       f.Name,
			"purpose":    f.Purpose,
			"first_unit": f.FirstUnit,
			"last_unit":  f.LastUnit,
		})
	}
	payload := M{
		"ledger_version": contractLedgerVersion,
		"ledger_key":     ledger.Key,
		"contract_files": files,
		"contract_units": ledger.ContractUnits,
		"note":           "合同台账仅作条款定位与索引前缀；具体引文和例外须回溯原文确认。",
	}
	if len(ledger.ExceptionUnits) > 0 {
		payload["exception_units"] = ledger.ExceptionUnits
	}
	if len(ledger.SupplementUnits) > 0 {
		payload["supplement_units"] = ledger.SupplementUnits
	}
	if len(ledger.Confirmed) > 0 {
		confirmed := make([]M, 0, len(ledger.Confirmed))
		for _, c := range ledger.Confirmed {
			row := M{"title": c.Title, "standard": snippetFromSpan(c.Standard, [2]int{0, 120}, 120)}
			if c.Unit > 0 {
				row["unit"] = c.Unit
			}
			if c.Locator != "" {
				row["locator"] = c.Locator
			}
			confirmed = append(confirmed, row)
		}
		payload["confirmed_clauses"] = confirmed
	}

	used := packedRuneCount(payload)
	budget := max(512, contractLedgerPrefixMaxRunes-used)

	// Pack clause anchors cleanly within budget, prioritizing obligations,
	// frequencies, exceptions, supplements, and headings first while keeping
	// deterministic ascending unit order in the emitted prefix.
	type scoredClause struct {
		idx   int
		score int
	}
	scored := make([]scoredClause, 0, len(ledger.Clauses))
	for i, c := range ledger.Clauses {
		sc := 0
		if c.HasException {
			sc += 5
		}
		if c.IsSupplement {
			sc += 5
		}
		if c.ClauseRef != "" {
			sc += 3
		}
		if strings.ContainsAny(c.Kinds, "OFMP") {
			sc += 2
		}
		if strings.ContainsAny(c.Kinds, "SNDIQ") {
			sc++
		}
		scored = append(scored, scoredClause{idx: i, score: sc})
	}
	sort.SliceStable(scored, func(i, j int) bool {
		if scored[i].score != scored[j].score {
			return scored[i].score > scored[j].score
		}
		return ledger.Clauses[scored[i].idx].Unit < ledger.Clauses[scored[j].idx].Unit
	})

	selected := make([]int, 0, min(len(ledger.Clauses), 64))
	spent := 0
	for _, sc := range scored {
		c := &ledger.Clauses[sc.idx]
		if c.Snippet == "" {
			if orig, ok := ledger.originals[c.Unit]; ok {
				c.Snippet = snippetFromSpan(orig.text, firstSpans[c.Unit], contractLedgerSnippetMaxRunes)
			}
		}
		// Estimate JSON rune cost directly without marshaling every candidate clause.
		cost := 28 + len(c.Kinds) + utf8.RuneCountInString(c.ClauseRef) + utf8.RuneCountInString(c.Snippet) +
			len(c.ExceptionUnits)*5 + len(c.SupplementUnits)*5
		if spent+cost > budget {
			if len(selected) > 0 {
				if budget-spent < 40 {
					break
				}
				continue
			}
		}
		spent += cost
		selected = append(selected, sc.idx)
	}
	sort.Ints(selected)
	anchors := make([]M, 0, len(selected))
	for _, idx := range selected {
		anchors = append(anchors, compactClauseRow(ledger.Clauses[idx]))
	}
	if len(anchors) > 0 {
		payload["clause_anchors"] = anchors
	}
	if len(anchors) < len(ledger.Clauses) {
		payload["total_clause_anchors"] = len(ledger.Clauses)
	}
	return payload
}

func compactClauseRow(c contractClauseEntry) M {
	row := M{"u": c.Unit, "k": c.Kinds}
	if c.ClauseRef != "" {
		row["c"] = c.ClauseRef
	}
	if c.Snippet != "" {
		row["s"] = c.Snippet
	}
	if len(c.ExceptionUnits) > 0 {
		row["ex"] = c.ExceptionUnits
	}
	if len(c.SupplementUnits) > 0 {
		row["sp"] = c.SupplementUnits
	}
	return row
}

// pullContractOriginals pulls exact verbatim contract originals for Stage-3
// synthesis and checkedFinding verification: each hit unit plus its same-file
// [u-1, u+1] neighbors, plus all linked exception/supplement units (and their
// same-file neighbors) so exceptions or amendments can never be missed.
func pullContractOriginals(ledger *contractLedger, hitUnits []int) []contractOriginalUnit {
	if ledger == nil || len(hitUnits) == 0 || len(ledger.originals) == 0 {
		return nil
	}
	priority := func(reason string) int {
		switch reason {
		case "hit":
			return 5
		case "exception":
			return 4
		case "supplement":
			return 3
		case "confirmed":
			return 2
		case "neighbor":
			return 1
		default:
			return 0
		}
	}
	reasons := map[int]string{}
	mark := func(u int, reason string) {
		if _, ok := ledger.originals[u]; !ok {
			return
		}
		if priority(reason) > priority(reasons[u]) {
			reasons[u] = reason
		}
	}
	markNeighbors := func(u int) {
		bounds, ok := ledger.unitBounds[u]
		if !ok {
			return
		}
		if u-1 >= bounds[0] {
			mark(u-1, "neighbor")
		}
		if u+1 <= bounds[1] {
			mark(u+1, "neighbor")
		}
	}

	for _, u := range hitUnits {
		if _, ok := ledger.originals[u]; !ok {
			continue
		}
		mark(u, "hit")
		markNeighbors(u)
		if c := ledger.clauseByUnit[u]; c != nil {
			for _, ex := range c.ExceptionUnits {
				mark(ex, "exception")
				markNeighbors(ex)
			}
			for _, sp := range c.SupplementUnits {
				mark(sp, "supplement")
				markNeighbors(sp)
			}
			for _, sp := range c.AmbiguousSupplementUnits {
				mark(sp, "supplement")
				markNeighbors(sp)
			}
			if c.ClauseRef != "" {
				for _, peer := range ledger.tagUnits[c.ClauseRef] {
					if peer == u {
						continue
					}
					sameFile := ledger.sameContractFile(u, peer)
					if pc := ledger.clauseByUnit[peer]; pc != nil && pc.IsSupplement {
						if sameFile {
							mark(peer, "supplement")
							markNeighbors(peer)
						} else if applies, ambiguous := ledger.supplementAppliesToUnit(peer, u); applies || ambiguous {
							mark(peer, "supplement")
							markNeighbors(peer)
						}
					} else if pc != nil && pc.HasException && sameFile {
						mark(peer, "exception")
						markNeighbors(peer)
					}
				}
			}
		}
		if ledger.confirmedByU[u] {
			mark(u, "confirmed")
			markNeighbors(u)
		}
	}

	units := make([]int, 0, len(reasons))
	for u := range reasons {
		units = append(units, u)
	}
	sort.Ints(units)
	out := make([]contractOriginalUnit, 0, len(units))
	for _, u := range units {
		out = append(out, contractOriginalUnit{
			Unit:    u,
			FileRef: ledger.unitFileRef[u],
			Passage: ledger.originals[u],
			Reason:  reasons[u],
		})
	}
	return out
}

// pullContractUnitSet returns the set of 1-based global contract unit numbers
// pulled verbatim by pullContractOriginals for quick membership checks.
func pullContractUnitSet(ledger *contractLedger, hitUnits []int) map[int]bool {
	pulled := pullContractOriginals(ledger, hitUnits)
	if len(pulled) == 0 {
		return nil
	}
	out := make(map[int]bool, len(pulled))
	for _, item := range pulled {
		out[item.Unit] = true
	}
	return out
}
