package main

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

func buildLargeContractFixture(pages int, unitsPerPage int) (evidenceSet, M) {
	contractFile := M{
		"id":               "contract-66p",
		"name":             "运维服务主合同.pdf",
		"purpose":          "contract",
		"sha256":           digest([]byte("contract-66p-v1")),
		"revision_id":      "rev-1",
		"parse_version_id": "parse-c66-v1",
		"parse_status":     "parsed",
		"char_count":       pages * unitsPerPage * 80,
		"checkbox_review":  M{"version": 1},
		"checkbox_state":   "complete",
	}
	suppFile := M{
		"id":               "contract-supp-1",
		"name":             "运维服务补充协议.pdf",
		"purpose":          "supplement",
		"sha256":           digest([]byte("contract-supp-1")),
		"revision_id":      "rev-1",
		"parse_version_id": "parse-supp-1",
		"parse_status":     "parsed",
		"char_count":       1200,
		"checkbox_review":  M{"version": 1},
		"checkbox_state":   "complete",
	}
	deliveryFile := M{
		"id":               "deliv-1",
		"name":             "1月巡检报告.docx",
		"purpose":          "delivery",
		"sha256":           digest([]byte("deliv-1")),
		"revision_id":      "rev-1",
		"parse_version_id": "parse-d1",
		"parse_status":     "parsed",
		"char_count":       500,
		"checkbox_review":  M{"version": 1},
		"checkbox_state":   "complete",
	}

	set := evidenceSet{
		compact:     true,
		layered:     true,
		reviewStage: "standard",
		files:       []M{deliveryFile},
		contracts:   []M{contractFile, suppFile},
	}

	// Add 2 delivery units first so contract units do not start at 1.
	for i := 0; i < 2; i++ {
		text := fmt.Sprintf("2026年1月巡检记录第%d条，系统运行正常，编号 WO-%03d。", i+1, i+1)
		seg := M{"id": fmt.Sprintf("dseg-%d", i+1), "text": text, "locator_label": fmt.Sprintf("第%d段", i+1), "locator_type": "docx_paragraph"}
		p := passage{file: deliveryFile, seg: seg, text: text, contract: false, layered: true}
		set.passages = append(set.passages, p)
		set.reviewFacts = append(set.reviewFacts, reviewFact{offset: len(set.reviewFacts), original: p, source: p, summary: text})
	}

	// Populate main contract units across all pages.
	totalUnits := pages * unitsPerPage
	for i := 0; i < totalUnits; i++ {
		page := i/unitsPerPage + 1
		var text string
		switch i % 6 {
		case 0:
			text = fmt.Sprintf("第%d条 乙方应每月巡检核心系统不少于2次，并在3个工作日内提交巡检报告，费用上限￥12,000元。", i/6+1)
		case 1:
			text = fmt.Sprintf("除法定节假日及甲方书面豁免外，上述第%d条巡检要求不得延期或取消。", i/6+1)
		case 2:
			text = fmt.Sprintf("服务对象范围包括核心库集群、节点A及站点B，工单编号按 WO-2026-%03d 归档。", i+1)
		case 3:
			text = fmt.Sprintf("考核总分100分，每次漏报扣5分，得分低于85分视为不合格。")
		case 4:
			text = fmt.Sprintf("一般背景说明：本页第%d页记录常规联络方式与服务背景说明。", page)
		default:
			text = fmt.Sprintf("甲方有权在2026年12月31日前对交付物清单及闭环整改情况开展复测验收。")
		}
		seg := M{
			"id":            fmt.Sprintf("cseg-%d", i+1),
			"text":          text,
			"locator_label": fmt.Sprintf("第%d页第%d段", page, i%unitsPerPage+1),
			"locator_type":  "pdf_page",
		}
		p := passage{file: contractFile, seg: seg, text: text, contract: true, layered: true}
		set.passages = append(set.passages, p)
		set.reviewFacts = append(set.reviewFacts, reviewFact{offset: len(set.reviewFacts), original: p, source: p, summary: text})
	}

	// Populate supplement agreement units referencing 第1条.
	suppTexts := []string{
		"补充协议说明：本补充协议与主合同冲突时以本补充协议为准。",
		"第1条 变更约定：核心系统巡检频次调整为每季度不少于1次，取代主合同每月2次要求。",
		"附则：本补充协议自2026年1月1日起生效。",
	}
	for i, text := range suppTexts {
		seg := M{
			"id":            fmt.Sprintf("sseg-%d", i+1),
			"text":          text,
			"locator_label": fmt.Sprintf("补充第%d段", i+1),
			"locator_type":  "pdf_page",
		}
		p := passage{file: suppFile, seg: seg, text: text, contract: true, layered: true}
		set.passages = append(set.passages, p)
		set.reviewFacts = append(set.reviewFacts, reviewFact{offset: len(set.reviewFacts), original: p, source: p, summary: text})
	}

	set.index = buildEvidenceIndex(set, nil)
	return set, contractFile
}

func TestContractLedgerClausesExceptionsSupplementsAndVerbatimPull(t *testing.T) {
	set, contractFile := buildLargeContractFixture(3, 6) // 18 main contract units (units 3..20) + 3 supp units (units 21..23)

	confirmed := []M{
		{
			"id":       "pt-1",
			"title":    "巡检频次核验",
			"standard": "按确认条款每月不少于2次",
			"contract_rule_refs": []M{
				{
					"draft_id": "d1",
					"row_id":   "r1",
					"citation": M{
						"snapshot_file_id": str(contractFile, "id"),
						"locator_label":    "第1页第1段",
						"quote":            "乙方应每月巡检核心系统不少于2次",
					},
				},
			},
		},
	}

	s := &Server{} // zero-value Server must lazily init ledgerCache without nil panic
	ledger := s.buildContractLedger("owner-1", set, confirmed)
	if ledger == nil || ledger.Key == "" {
		t.Fatal("expected non-empty contract ledger and key")
	}
	if ledger.ContractUnits != 21 || len(ledger.Files) != 2 {
		t.Fatalf("unexpected contract unit/file counts: units=%d files=%d", ledger.ContractUnits, len(ledger.Files))
	}
	if ledger.CacheMisses != 2 || ledger.CacheHits != 0 {
		t.Fatalf("expected 2 cold misses, got hits=%d misses=%d", ledger.CacheHits, ledger.CacheMisses)
	}
	if len(ledger.Confirmed) != 1 || ledger.Confirmed[0].Unit != 3 {
		t.Fatalf("expected confirmed clause bound to unit 3, got %+v", ledger.Confirmed)
	}
	if len(ledger.ExceptionUnits) == 0 || len(ledger.SupplementUnits) == 0 {
		t.Fatalf("expected exception and supplement pointers, got ex=%v sp=%v", ledger.ExceptionUnits, ledger.SupplementUnits)
	}
	if ledger.PrefixRunes <= 0 || ledger.PrefixRunes > 6000 {
		t.Fatalf("unexpected compact prefix size: %d runes", ledger.PrefixRunes)
	}

	// Second build on same server must hit cache for both contract files and produce identical key.
	ledger2 := s.buildContractLedger("owner-1", set, confirmed)
	if ledger2.CacheHits != 2 || ledger2.CacheMisses != 0 {
		t.Fatalf("expected 2 cache hits, got hits=%d misses=%d", ledger2.CacheHits, ledger2.CacheMisses)
	}
	if ledger2.Key != ledger.Key {
		t.Fatalf("ledger key drifted between cold and cache hit: %s vs %s", ledger.Key, ledger2.Key)
	}

	// Pull verbatim originals for hit unit 3 (第1条 in main contract):
	// Must pull unit 3 (hit), unit 4 (neighbor + exception), must NOT pull unit 2 (delivery file!),
	// AND must pull supplement unit 22 (第1条 in supplement) + its same-file neighbors 21 & 23!
	pulled := pullContractOriginals(ledger, []int{3})
	gotUnits := make([]int, 0, len(pulled))
	for _, u := range pulled {
		gotUnits = append(gotUnits, u.Unit)
		orig := set.reviewFacts[u.Unit-1].original
		if u.Passage.text != orig.text || u.Passage.start != orig.start || str(u.Passage.file, "id") != str(orig.file, "id") {
			t.Fatalf("pulled unit %d is not exact verbatim original", u.Unit)
		}
		if !u.Passage.contract {
			t.Fatalf("non-contract unit %d leaked into pullContractOriginals", u.Unit)
		}
		// Verify citation() works directly on pulled verbatim passage (Stage-3 checkedFinding compatibility).
		if _, ok := citation(u.Passage, u.Passage.text); !ok {
			t.Fatalf("verbatim citation failed for unit %d", u.Unit)
		}
	}
	for _, want := range []int{3, 4, 21, 22, 23} {
		if !slices.Contains(gotUnits, want) {
			t.Fatalf("expected unit %d in pulled originals, got %v", want, gotUnits)
		}
	}
	if slices.Contains(gotUnits, 2) {
		t.Fatalf("neighbor lookup crossed file boundary into delivery unit 2: %v", gotUnits)
	}

	// Boundary test: hitting unit 20 (last unit of main contract) must NOT pull unit 21 as a neighbor
	// (unit 21 belongs to the separate supplement file).
	pulledEnd := pullContractOriginals(ledger, []int{20})
	endUnits := make([]int, 0, len(pulledEnd))
	for _, u := range pulledEnd {
		endUnits = append(endUnits, u.Unit)
	}
	if !slices.Contains(endUnits, 19) || !slices.Contains(endUnits, 20) {
		t.Fatalf("expected units 19 and 20, got %v", endUnits)
	}
	if slices.Contains(endUnits, 21) {
		t.Fatalf("neighbor lookup crossed contract file boundary into unit 21: %v", endUnits)
	}
}

func TestContractLedgerCacheLRUAndByteCap(t *testing.T) {
	cache := newContractLedgerCache()
	for i := 0; i < 10; i++ {
		key := fmt.Sprintf("k-%d", i)
		idx := &contractFileIndex{
			Version:   contractLedgerVersion,
			UnitCount: 5,
			Entries:   []contractUnitMeta{{RelUnit: 0, Kinds: "OF", ClauseTag: "第1条"}},
		}
		if !cache.put(key, idx) {
			t.Fatalf("put failed for %s", key)
		}
		// Touch k-0 on iteration 4 so it stays MRU while k-1 gets evicted first.
		if i == 4 {
			if _, ok := cache.get("k-0"); !ok {
				t.Fatal("expected k-0 hit")
			}
		}
	}
	entries, used := cache.stats()
	if entries != contractLedgerMaxEntries {
		t.Fatalf("expected max %d entries, got %d", contractLedgerMaxEntries, entries)
	}
	if used <= 0 || used > contractLedgerMaxBytes {
		t.Fatalf("used bytes %d outside (0, %d]", used, contractLedgerMaxBytes)
	}
	if _, ok := cache.get("k-1"); ok {
		t.Fatal("expected k-1 to be evicted by LRU")
	}
	if _, ok := cache.get("k-0"); !ok {
		t.Fatal("expected recently touched k-0 to remain cached")
	}

	// Test byte-cap eviction and oversized single-entry rejection.
	small := &contractLedgerCache{maxEntries: 8, maxBytes: 1024}
	bigEntries := make([]contractUnitMeta, 30)
	for i := range bigEntries {
		bigEntries[i] = contractUnitMeta{RelUnit: i, Kinds: "OFSND", ClauseTag: fmt.Sprintf("第%d条", i+1)}
	}
	if small.put("too-big", &contractFileIndex{Version: 1, UnitCount: 30, Entries: bigEntries}) {
		t.Fatal("oversized entry exceeding maxBytes must be rejected")
	}
	med := &contractFileIndex{Version: 1, UnitCount: 5, Entries: bigEntries[:5]}
	for i := 0; i < 6; i++ {
		if !small.put(fmt.Sprintf("m-%d", i), med) {
			t.Fatalf("medium entry %d should fit", i)
		}
	}
	_, smallBytes := small.stats()
	if smallBytes > 1024 {
		t.Fatalf("byte budget violated: %d > 1024", smallBytes)
	}
}

func TestContractFactCacheByteBudget66Pages(t *testing.T) {
	// Bug #9 regression: a dense 66-page contract with >40,000 facts previously
	// exceeded size > 32768 and was silently dropped on every put.
	var cache contractFactCache
	dense := make([][]sourceFact, 400)
	totalItems := 0
	for i := range dense {
		row := make([]sourceFact, 100)
		for j := range row {
			row[j] = sourceFact{Kind: "O", Start: j, End: j + 4}
		}
		dense[i] = row
		totalItems += len(row)
	}
	if totalItems <= 32768 {
		t.Fatalf("test fixture must exceed old 32768 item drop threshold, got %d", totalItems)
	}

	cache.put("contract-66p-dense", dense)
	got := cache.get("contract-66p-dense")
	if got == nil || len(got) != 400 {
		t.Fatal("dense 66-page contract (>32768 facts) was silently dropped instead of cached")
	}

	// Verify >4 MiB single entry is rejected without corrupting existing cached entry.
	huge := make([][]sourceFact, 1400)
	for i := range huge {
		huge[i] = make([]sourceFact, 100) // 140,000 * 32B ~= 4.48 MiB > 4 MiB cap
	}
	cache.put("contract-oversized", huge)
	if cache.get("contract-oversized") != nil {
		t.Fatal("entry exceeding 4 MiB per-entry cap must not be cached")
	}
	if cache.get("contract-66p-dense") == nil {
		t.Fatal("existing cached contract should remain intact")
	}

	// Verify total 16 MiB cap evicts LRU entries cleanly (and allows >8 small contracts).
	for i := 0; i < 12; i++ {
		small := [][]sourceFact{{{Kind: "F", Start: 0, End: 5}}}
		cache.put(fmt.Sprintf("small-%d", i), small)
	}
	if cache.get("small-0") == nil || cache.get("small-11") == nil {
		t.Fatal("12 small contracts well under 16 MiB should not thrash an arbitrary 8-slot limit")
	}
	if cache.usedBytes > contractFactCacheMaxBytes {
		t.Fatalf("cache exceeded 16 MiB budget: %d", cache.usedBytes)
	}
}

func BenchmarkContractLedger66Pages(b *testing.B) {
	set, _ := buildLargeContractFixture(66, 6) // 396 contract units across 66 pages + supplement

	b.Run("cold", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			ledger := buildContractLedger("owner-bench", set, nil)
			if ledger.ContractUnits != 399 || ledger.PrefixRunes == 0 {
				b.Fatalf("unexpected ledger stats: units=%d prefix=%d", ledger.ContractUnits, ledger.PrefixRunes)
			}
		}
	})

	b.Run("cache_hit", func(b *testing.B) {
		cache := newContractLedgerCache()
		warm := buildContractLedgerWithCache(cache, "owner-bench", set, nil)
		if warm.CacheMisses != 2 {
			b.Fatalf("expected 2 initial misses, got %d", warm.CacheMisses)
		}
		_, bytes := cache.stats()
		if bytes > contractLedgerMaxBytes {
			b.Fatalf("cache bytes %d exceeded 4 MiB cap", bytes)
		}
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			ledger := buildContractLedgerWithCache(cache, "owner-bench", set, nil)
			if ledger.CacheHits != 2 || !strings.HasPrefix(ledger.Key, warm.Key[:8]) {
				b.Fatalf("expected warm cache hit, got hits=%d", ledger.CacheHits)
			}
		}
	})
}

func TestContractLedgerClauseNormalizationCrossRefsAndContinuity(t *testing.T) {
	numCases := []struct {
		in   string
		want int
		ok   bool
	}{
		{"1", 1, true},
		{"20", 20, true},
		{"105", 105, true},
		{"一", 1, true},
		{"十", 10, true},
		{"十一", 11, true},
		{"二十", 20, true},
		{"二十一", 21, true},
		{"一百零五", 105, true},
		{"二百三十四", 234, true},
		{"一〇二", 102, true},
		{"", 0, false},
	}
	for _, tc := range numCases {
		got, ok := parseChineseOrArabicNum(tc.in)
		if ok != tc.ok || got != tc.want {
			t.Fatalf("parseChineseOrArabicNum(%q) = (%d, %v), want (%d, %v)", tc.in, got, ok, tc.want, tc.ok)
		}
	}
	if canonicalClauseKey("二十", "条") != "条:20" || canonicalClauseKey("20", "条") != "条:20" {
		t.Fatalf("Chinese and Arabic clause 20 must normalize to identical key 条:20")
	}
	if !textEndsMidSentence("第二十条 QA21EX二级系统每月一次。一级系统的") {
		t.Fatal("expected mid-sentence Chinese tail to be detected as EndsMidSentence=true")
	}
	if !textEndsMidSentence("第一条 服务范围包括：") {
		t.Fatal("expected trailing colon lead-in to be detected as EndsMidSentence=true")
	}
	if textEndsMidSentence("第二十条 应急演练频次为每半年一次。QA20KEY") {
		t.Fatal("expected period + ASCII marker not to be treated as mid-sentence")
	}
	if textEndsMidSentence("第二十一条 会议记录保存五年。") {
		t.Fatal("expected period-terminated clause not to be treated as mid-sentence")
	}

	cf := M{"id": "c-norm", "name": "规范合同.pdf", "purpose": "contract", "sha256": digest([]byte("c-norm")), "parse_version_id": "pv-cn", "parse_status": "parsed", "checkbox_state": "complete"}
	texts := []string{
		"第十九条 次条约定的频次只针对一级系统，二级系统每月一次。",
		"第 二 十 条 应急演练频次为每半年一次。",
		"（二）本款仅适用于一级系统，二级系统每月一次。",
		"第二十一条 参见第２０条及第 二 十 条约定，二级系统每月一次。",
		"第二十条（续） 每半年一次的要求只适用于甲类机房。",
		"第二十二条 会议记录保存五年。",
	}
	set := evidenceSet{compact: true, layered: true, contracts: []M{cf}}
	for i, txt := range texts {
		p := passage{file: cf, seg: M{"id": fmt.Sprintf("s%d", i+1), "text": txt, "locator_label": fmt.Sprintf("第%d页", i+1), "locator_type": "pdf_page"}, text: txt, contract: true, layered: true}
		set.passages = append(set.passages, p)
		set.reviewFacts = append(set.reviewFacts, reviewFact{offset: i, original: p, source: p, summary: txt})
	}
	ledger := buildContractLedger("owner-norm", set, nil)
	if !ledger.clauseByUnit[1].IsTopArticle || !ledger.clauseByUnit[1].HasForwardRef {
		t.Fatalf("unit 1 (次条) should be top article with HasForwardRef: %+v", ledger.clauseByUnit[1])
	}
	if !ledger.clauseByUnit[2].IsTopArticle || ledger.clauseByUnit[2].CanonicalClause != "条:20" {
		t.Fatalf("unit 2 (第 二 十 条) should normalize to top article 条:20: %+v", ledger.clauseByUnit[2])
	}
	if ledger.clauseByUnit[3].IsTopArticle {
		t.Fatalf("sub-clause （二） must NEVER be classified as IsTopArticle: %+v", ledger.clauseByUnit[3])
	}
	if !slices.Contains(ledger.refByCanon["条:20"], 4) {
		t.Fatalf("unit 4 referencing 第２０条/第 二 十 条 must appear in refByCanon[条:20], got %v", ledger.refByCanon["条:20"])
	}
	if !ledger.clauseByUnit[5].HasContinuationMarker || ledger.clauseByUnit[5].CanonicalClause != "条:20" {
		t.Fatalf("unit 5 (第二十条（续）) should have HasContinuationMarker=true & CanonicalClause=条:20: %+v", ledger.clauseByUnit[5])
	}
	if ledger.originals[2].text != texts[1] {
		t.Fatalf("stored verbatim original text must NEVER be mutated by matching-copy normalization")
	}
	u6 := ledger.clauseByUnit[6]
	if !u6.IsTopArticle || u6.HasBackwardOrScopeCue || u6.HasForwardRef || u6.EndsMidSentence || u6.HasContinuationMarker || len(u6.BodyRefs) != 0 {
		t.Fatalf("unrelated unit 6 should be clean independent top article: %+v", u6)
	}

	// Verify multi-contract isolation: independent Contract B with matching 条:20
	// & "本合同第二十条" MUST NOT attach to Contract A's ExceptionUnits/SupplementUnits,
	// whereas a named supplement for Contract A attaches ONLY to A, a named supplement
	// for Contract B attaches ONLY to B, and a generic unattributed supplement across
	// 2 main contracts goes to AmbiguousSupplementUnits (never falsely claiming exclusive link).
	ca := M{"id": "ca", "name": "甲机房合同.pdf", "purpose": "contract", "sha256": digest([]byte("ca")), "parse_version_id": "pv-ca", "parse_status": "parsed", "checkbox_state": "complete"}
	cb := M{"id": "cb", "name": "乙机房合同.pdf", "purpose": "contract", "sha256": digest([]byte("cb")), "parse_version_id": "pv-cb", "parse_status": "parsed", "checkbox_state": "complete"}
	csA := M{"id": "csa", "name": "甲机房合同补充协议.pdf", "purpose": "supplement", "sha256": digest([]byte("csa")), "parse_version_id": "pv-csa", "parse_status": "parsed", "checkbox_state": "complete"}
	csB := M{"id": "csb", "name": "乙机房合同补充协议.pdf", "purpose": "supplement", "sha256": digest([]byte("csb")), "parse_version_id": "pv-csb", "parse_status": "parsed", "checkbox_state": "complete"}
	csAmb := M{"id": "csamb", "name": "补充协议.pdf", "purpose": "supplement", "sha256": digest([]byte("csamb")), "parse_version_id": "pv-csamb", "parse_status": "parsed", "checkbox_state": "complete"}
	mcSet := evidenceSet{compact: true, layered: true, contracts: []M{ca, cb, csA, csB, csAmb}}
	addMC := func(f M, id, txt string) {
		p := passage{file: f, seg: M{"id": id, "text": txt, "locator_label": id, "locator_type": "pdf_page"}, text: txt, contract: true, layered: true}
		mcSet.passages = append(mcSet.passages, p)
		mcSet.reviewFacts = append(mcSet.reviewFacts, reviewFact{offset: len(mcSet.reviewFacts), original: p, source: p, summary: txt})
	}
	addMC(ca, "a1", "第二十条 应急演练频次为每半年一次。")
	addMC(cb, "b1", "第二十条 除外说明：乙机房不适用本条款。")
	addMC(cb, "b2", "第三十条 本合同第二十条所列凭证按两年保管。")
	addMC(csA, "sa1", "第三十条 《甲机房合同》第二十条约定的演练频次调整为每月一次。")
	addMC(csB, "sb1", "第三十条 《乙机房合同》第二十条约定的记录保存期限改为三年。")
	addMC(csAmb, "samb1", "第三十条 原合同第二十条约定的记录保存期限改为三年。")
	mcLedger := buildContractLedger("owner-mc-unit", mcSet, nil)
	if slices.Contains(mcLedger.clauseByUnit[1].ExceptionUnits, 2) || slices.Contains(mcLedger.clauseByUnit[1].SupplementUnits, 2) ||
		slices.Contains(mcLedger.clauseByUnit[1].SupplementUnits, 3) || slices.Contains(mcLedger.clauseByUnit[1].SupplementUnits, 5) {
		t.Fatalf("independent Contract B or Contract B supplement leaked into Contract A: ex=%v sp=%v", mcLedger.clauseByUnit[1].ExceptionUnits, mcLedger.clauseByUnit[1].SupplementUnits)
	}
	if !slices.Contains(mcLedger.clauseByUnit[1].SupplementUnits, 4) {
		t.Fatalf("Contract A named supplement unit 4 must link into Contract A SupplementUnits, got %v", mcLedger.clauseByUnit[1].SupplementUnits)
	}
	if slices.Contains(mcLedger.clauseByUnit[1].SupplementUnits, 6) || !slices.Contains(mcLedger.clauseByUnit[1].AmbiguousSupplementUnits, 6) || !mcLedger.clauseByUnit[6].AmbiguousTarget {
		t.Fatalf("generic supplement unit 6 across 2 main contracts must be flagged ambiguous (not exclusive SupplementUnits): sp=%v amb=%v flag=%v",
			mcLedger.clauseByUnit[1].SupplementUnits, mcLedger.clauseByUnit[1].AmbiguousSupplementUnits, mcLedger.clauseByUnit[6].AmbiguousTarget)
	}

	// Verify cache key & ledger key invalidate when a contract file's name or purpose changes!
	cache := newContractLedgerCache()
	makeSingle := func(name, purpose string) evidenceSet {
		f := M{"id": "same-id", "name": name, "purpose": purpose, "sha256": digest([]byte("identical-bytes")), "parse_version_id": "pv-same", "parse_status": "parsed", "checkbox_state": "complete"}
		p := passage{file: f, seg: M{"id": "s1", "text": "第二十条 应急演练频次为每半年一次。", "locator_label": "第1页", "locator_type": "pdf_page"}, text: "第二十条 应急演练频次为每半年一次。", contract: true, layered: true}
		return evidenceSet{compact: true, layered: true, contracts: []M{f}, passages: []passage{p}, reviewFacts: []reviewFact{{offset: 0, original: p, source: p, summary: p.text}}}
	}
	l1 := buildContractLedgerWithCache(cache, "owner-ck", makeSingle("甲机房合同.pdf", "contract"), nil)
	l2 := buildContractLedgerWithCache(cache, "owner-ck", makeSingle("甲机房合同补充协议.pdf", "contract"), nil)
	l3 := buildContractLedgerWithCache(cache, "owner-ck", makeSingle("甲机房合同.pdf", "supplement"), nil)
	if l1.Key == l2.Key || l1.Key == l3.Key || l2.Key == l3.Key {
		t.Fatalf("changing contract filename or purpose MUST change ledger.Key: l1=%s l2=%s l3=%s", l1.Key, l2.Key, l3.Key)
	}
	if l2.CacheHits != 0 || l3.CacheHits != 0 {
		t.Fatalf("changing contract filename or purpose MUST NOT produce stale cache hit: l2.hits=%d l3.hits=%d", l2.CacheHits, l3.CacheHits)
	}
	if !l2.clauseByUnit[1].IsSupplement || !l3.clauseByUnit[1].IsSupplement || l1.clauseByUnit[1].IsSupplement {
		t.Fatalf("expected IsSupplement to reflect updated filename/purpose without stale cache: l1=%v l2=%v l3=%v",
			l1.clauseByUnit[1].IsSupplement, l2.clauseByUnit[1].IsSupplement, l3.clauseByUnit[1].IsSupplement)
	}
}
