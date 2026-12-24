package main

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestCrossAliasGraphThreeFileCounterexample(t *testing.T) {
	fileA := M{"id": "fileA", "name": "2026年第一季度运维总结.docx", "sha256": "sha-a"}
	unitsA := []crossUnit{
		{Unit: 1, FileID: "fileA", FileName: "2026年第一季度运维总结.docx", Text: "2026年Q1 核心库已完成应急演练，各项演练目标达成。"},
	}

	fileB := M{"id": "fileB", "name": "系统资产台账.xlsx", "sha256": "sha-b"}
	unitsB := []crossUnit{
		{Unit: 1, FileID: "fileB", FileName: "系统资产台账.xlsx", Text: "核心库=DB-03，有效期2026年"},
	}

	fileC := M{"id": "fileC", "name": "2026年2月应急演练日志.docx", "sha256": "sha-c"}
	unitsC := []crossUnit{
		{Unit: 1, FileID: "fileC", FileName: "2026年2月应急演练日志.docx", Text: "2026-02-15 DB-03 演练已取消，未开展现场切换。"},
	}

	pA := buildFileProfile(fileA, unitsA)
	pB := buildFileProfile(fileB, unitsB)
	pC := buildFileProfile(fileC, unitsC)

	res := screenDeliveryPairs([]fileFactProfile{pA, pB, pC})
	if len(res.Obligations.Conflicts) != 1 {
		t.Fatalf("expected 1 conflict_bridge across 3 files, got conflicts=%d ambiguous=%d unmatched=%d",
			len(res.Obligations.Conflicts), len(res.Obligations.AmbiguousBridges), len(res.Obligations.UnmatchedOpen))
	}
	cb := res.Obligations.Conflicts[0]
	if cb.Kind != "conflict_bridge" || cb.Verdict != "fail" || !cb.BlocksSilentPass || !cb.ManualReviewRequired {
		t.Fatalf("unexpected conflict_bridge metadata: %+v", cb)
	}
	if len(cb.Chain) != 3 {
		t.Fatalf("expected 3-file chain [FileA -> FileB -> FileC], got %d: %+v", len(cb.Chain), cb.Chain)
	}
	if cb.Chain[0].FileID != "fileA" || cb.Chain[1].FileID != "fileB" || cb.Chain[2].FileID != "fileC" {
		t.Fatalf("wrong chain order/files: %+v", cb.Chain)
	}
	if !strings.Contains(cb.Chain[0].Quote, "核心库已完成应急演练") ||
		!strings.Contains(cb.Chain[1].Quote, "核心库=DB-03") ||
		!strings.Contains(cb.Chain[2].Quote, "DB-03 演练已取消") {
		t.Fatalf("missing verbatim quotes in 3-file chain: %+v", cb.Chain)
	}
	if !res.BlocksSilentPass || !res.ManualReviewRequired {
		t.Fatal("3-file conflict must block silent pass and require manual review")
	}
}

func TestCrossAliasGraphExpiredAliasForcesDoubt(t *testing.T) {
	fileA := M{"id": "fileA", "name": "2026年度运维总结.docx", "sha256": "sha-a"}
	unitsA := []crossUnit{
		{Unit: 1, FileID: "fileA", FileName: "2026年度运维总结.docx", Text: "2026年Q1 核心库已完成应急演练。"},
	}
	fileB := M{"id": "fileB", "name": "2025年资产映射表.xlsx", "sha256": "sha-b"}
	unitsB := []crossUnit{
		{Unit: 1, FileID: "fileB", FileName: "2025年资产映射表.xlsx", Text: "核心库=DB-03，有效期2025年"},
	}
	fileC := M{"id": "fileC", "name": "2026年演练日志.docx", "sha256": "sha-c"}
	unitsC := []crossUnit{
		{Unit: 1, FileID: "fileC", FileName: "2026年演练日志.docx", Text: "2026-02-15 DB-03 应急演练已完成。"},
	}

	res := screenDeliveryPairs([]fileFactProfile{
		buildFileProfile(fileA, unitsA),
		buildFileProfile(fileB, unitsB),
		buildFileProfile(fileC, unitsC),
	})
	if len(res.Obligations.Matches) != 0 {
		t.Fatalf("expired alias must NEVER produce silent pass match, got %+v", res.Obligations.Matches)
	}
	if len(res.Obligations.AmbiguousBridges) != 1 {
		t.Fatalf("expected 1 expired_alias_ambiguity bridge, got %+v", res.Obligations.AmbiguousBridges)
	}
	ab := res.Obligations.AmbiguousBridges[0]
	if ab.Kind != "expired_alias_ambiguity" || ab.Verdict != "doubt" || !ab.ManualReviewRequired || !ab.BlocksSilentPass {
		t.Fatalf("expired alias must force doubt + manual_review_required: %+v", ab)
	}
	if !res.BlocksSilentPass || !res.ManualReviewRequired {
		t.Fatal("expired alias ambiguity must block silent pass")
	}
}

func TestCrossAliasGraphConflictingOverlappingAliasesForceDoubt(t *testing.T) {
	fileA := M{"id": "fileA", "name": "2026年总结.docx", "sha256": "sha-a"}
	unitsA := []crossUnit{
		{Unit: 1, FileID: "fileA", FileName: "2026年总结.docx", Text: "2026年Q1 核心库已完成应急演练。"},
	}
	fileB1 := M{"id": "fileB1", "name": "资产台账甲.xlsx", "sha256": "sha-b1"}
	unitsB1 := []crossUnit{
		{Unit: 1, FileID: "fileB1", FileName: "资产台账甲.xlsx", Text: "核心库=DB-03，有效期2026年"},
	}
	fileB2 := M{"id": "fileB2", "name": "资产台账乙.xlsx", "sha256": "sha-b2"}
	unitsB2 := []crossUnit{
		{Unit: 1, FileID: "fileB2", FileName: "资产台账乙.xlsx", Text: "核心库=DB-05，有效期2026年"},
	}
	fileC := M{"id": "fileC", "name": "2026年演练日志.docx", "sha256": "sha-c"}
	unitsC := []crossUnit{
		{Unit: 1, FileID: "fileC", FileName: "2026年演练日志.docx", Text: "2026-02-15 DB-03 应急演练已完成。"},
	}

	res := screenDeliveryPairs([]fileFactProfile{
		buildFileProfile(fileA, unitsA),
		buildFileProfile(fileB1, unitsB1),
		buildFileProfile(fileB2, unitsB2),
		buildFileProfile(fileC, unitsC),
	})
	if len(res.Obligations.Matches) != 0 {
		t.Fatalf("conflicting aliases must NEVER silently pass: %+v", res.Obligations.Matches)
	}
	if len(res.Obligations.AmbiguousBridges) != 1 {
		t.Fatalf("expected 1 ambiguous_alias bridge, got %+v", res.Obligations.AmbiguousBridges)
	}
	ab := res.Obligations.AmbiguousBridges[0]
	if ab.Kind != "ambiguous_alias" || ab.Verdict != "doubt" || !ab.ManualReviewRequired || !ab.BlocksSilentPass {
		t.Fatalf("conflicting alias must force doubt + manual_review_required: %+v", ab)
	}
	if len(ab.Hops) < 2 {
		t.Fatalf("expected both conflicting alias edges cited in hops, got %+v", ab.Hops)
	}
}

func TestCrossAliasGraphBoundedMultiHopAndCycleSafe(t *testing.T) {
	y2026From := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	y2026To := time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC)
	y2025From := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	y2025To := time.Date(2025, 12, 31, 0, 0, 0, 0, time.UTC)
	claim2026 := crossPeriod{From: time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC), To: time.Date(2026, 2, 28, 0, 0, 0, 0, time.UTC), HasDate: true}

	// 4-hop chain + cycle + non-overlapping 2025 edge:
	// 核心库 -> DB-03 -> CLUSTER-01 -> NODE-A9 -> RACK-7 (hop 4 must not be reached)
	// plus cycle NODE-A9 -> 核心库 is excluded by hop limit, and DB-03 -> 核心库 cycle is safe.
	g := newAliasGraph(
		aliasEdge{FromRaw: "核心库", ToRaw: "DB-01", Kind: "code_mapping", ValidFrom: y2025From, ValidTo: y2025To, Status: "active", FileID: "f0", Unit: 1, Quote: "核心库=DB-01"},
		aliasEdge{FromRaw: "核心库", ToRaw: "DB-03", Kind: "code_mapping", ValidFrom: y2026From, ValidTo: y2026To, Status: "active", FileID: "f1", Unit: 1, Quote: "核心库=DB-03"},
		aliasEdge{FromRaw: "DB-03", ToRaw: "CLUSTER-01", Kind: "exact_alias", ValidFrom: y2026From, ValidTo: y2026To, Status: "active", FileID: "f2", Unit: 1, Quote: "DB-03=CLUSTER-01"},
		aliasEdge{FromRaw: "CLUSTER-01", ToRaw: "NODE-A9", Kind: "exact_alias", ValidFrom: y2026From, ValidTo: y2026To, Status: "active", FileID: "f3", Unit: 1, Quote: "CLUSTER-01=NODE-A9"},
		aliasEdge{FromRaw: "NODE-A9", ToRaw: "RACK-7", Kind: "exact_alias", ValidFrom: y2026From, ValidTo: y2026To, Status: "active", FileID: "f4", Unit: 1, Quote: "NODE-A9=RACK-7"},
		aliasEdge{FromRaw: "核心库", ToRaw: "DB-DEMO", Kind: "code_mapping", ValidFrom: y2026From, ValidTo: y2026To, Status: "draft_or_example", FileID: "f5", Unit: 1, Quote: "示例：核心库=DB-DEMO"},
	)

	// 3-hop bridge succeeds cleanly (2025 DB-01 does not conflict with 2026 DB-03, draft DB-DEMO ignored).
	r3 := g.findBridge("核心库", "NODE-A9", claim2026, 3)
	if r3.Status != "valid_bridge" || len(r3.Paths) != 1 || len(r3.Paths[0]) != 3 {
		t.Fatalf("expected 3-hop valid_bridge to NODE-A9, got %+v", r3)
	}
	// 4th hop must NOT be reached under maxHops=3.
	r4 := g.findBridge("核心库", "RACK-7", claim2026, 3)
	if r4.Status != "not_found" {
		t.Fatalf("expected hop-4 RACK-7 not_found under maxHops=3, got %+v", r4)
	}
	// Draft edge must never be returned.
	rDraft := g.findBridge("核心库", "DB-DEMO", claim2026, 3)
	if rDraft.Status != "not_found" {
		t.Fatalf("draft_or_example edge must be ignored, got %+v", rDraft)
	}

	// Explicit cycle test: A -> B -> C -> A must terminate without looping.
	cyc := newAliasGraph(
		aliasEdge{FromRaw: "系统甲", ToRaw: "SYS-B", Kind: "exact_alias", Status: "active", FileID: "c1", Unit: 1},
		aliasEdge{FromRaw: "SYS-B", ToRaw: "SYS-C", Kind: "exact_alias", Status: "active", FileID: "c2", Unit: 1},
		aliasEdge{FromRaw: "SYS-C", ToRaw: "系统甲", Kind: "exact_alias", Status: "active", FileID: "c3", Unit: 1},
	)
	rc := cyc.resolve("系统甲", crossPeriod{}, 3)
	if rc.Status != "valid_bridge" || len(rc.Targets) == 0 {
		t.Fatalf("cycle-safe BFS failed: %+v", rc)
	}
}

func TestCrossAliasTableAndVerifiedTagIngestion(t *testing.T) {
	file := M{"id": "inv1", "name": "资产映射台账.xlsx"}
	units := []crossUnit{
		{Unit: 1, FileID: "inv1", TableID: "t1", TableHeader: true, Text: "系统名称 | 资产编号 | 有效期 | 状态"},
		{Unit: 2, FileID: "inv1", TableID: "t1", Text: "支付网关 | PAY-GW-01 | 2026-01-01至2026-12-31 | 有效"},
		{Unit: 3, FileID: "inv1", Text: "账务中心（ACCT-02），有效期2026年"},
	}
	edges := extractAliasEdges(file, units)
	if len(edges) < 2 {
		t.Fatalf("expected >=2 extracted edges from table + parenthetical, got %+v", edges)
	}

	g := newAliasGraph(edges...)
	unitTexts := map[[2]string]string{
		{"inv1", "3"}: units[2].Text,
	}
	// Stage-1 tag verification: accept verbatim quote, reject hallucinated quote.
	g.addVerifiedAliases([]aliasEdge{
		{FromRaw: "账务中心", ToRaw: "ACCT-02", FileID: "inv1", Unit: 3, Quote: "账务中心（ACCT-02）"},
		{FromRaw: "账务中心", ToRaw: "FAKE-99", FileID: "inv1", Unit: 3, Quote: "不存在的引文"},
	}, unitTexts)

	claim := crossPeriod{From: time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC), To: time.Date(2026, 3, 31, 0, 0, 0, 0, time.UTC), HasDate: true}
	if r := g.findBridge("支付网关", "PAY-GW-01", claim, 3); r.Status != "valid_bridge" {
		t.Fatalf("table alias failed: %+v", r)
	}
	if r := g.findBridge("账务中心", "FAKE-99", claim, 3); r.Status != "not_found" {
		t.Fatalf("hallucinated Stage-1 alias tag was not rejected: %+v", r)
	}
}

// TestCrossAliasGraphValidityDatesAndEventDateChecking proves Codex X2a:
// open-ended "自2026-03-01起", "有效期至2026-01-31", full YYYY-MM-DD ranges, and
// table validity column "2025年" are checked against BOTH claim period (2026年Q1)
// AND actual event date (2026-02-15), escalating out-of-range or ambiguous
// boundary mappings to expired_alias_ambiguity (NEVER silent pass).
func TestCrossAliasGraphValidityDatesAndEventDateChecking(t *testing.T) {
	fileA := M{"id": "fileA", "name": "2026年运维总结.docx", "sha256": "sha-a"}
	unitsA := []crossUnit{{Unit: 1, FileID: "fileA", FileName: "2026年运维总结.docx", Locator: "第1段", Text: "2026年Q1 核心库已完成应急演练。"}}
	fileC := M{"id": "fileC", "name": "2026年演练记录.docx", "sha256": "sha-c"}
	unitsC := []crossUnit{{Unit: 3, FileID: "fileC", FileName: "2026年演练记录.docx", Locator: "第1段", Text: "2026-02-15 DB-03 应急演练已完成。"}}

	expiredCases := []struct {
		name     string
		invUnits []crossUnit
		logUnits []crossUnit
	}{
		{
			name:     "open_ended_future_start_2026_03_01",
			invUnits: []crossUnit{{Unit: 2, FileID: "fileB", FileName: "资产台账.xlsx", Locator: "第1段", Text: "核心库=DB-03，自2026-03-01起"}},
			logUnits: unitsC,
		},
		{
			name:     "open_ended_past_until_2026_01_31",
			invUnits: []crossUnit{{Unit: 2, FileID: "fileB", FileName: "资产台账.xlsx", Locator: "第1段", Text: "核心库=DB-03，有效期至2026-01-31"}},
			logUnits: unitsC,
		},
		{
			name: "table_validity_column_2025",
			invUnits: []crossUnit{
				{Unit: 2, FileID: "fileB", FileName: "资产台账.xlsx", TableID: "t1", TableHeader: true, Locator: "表1 表头", Text: "系统名称 | 资产编号 | 有效期 | 状态"},
				{Unit: 3, FileID: "fileB", FileName: "资产台账.xlsx", TableID: "t1", Locator: "表1 第2行", Text: "核心库 | DB-03 | 2025年 | 有效"},
			},
			logUnits: []crossUnit{{Unit: 4, FileID: "fileC", FileName: "2026年演练记录.docx", Locator: "第1段", Text: "2026-02-15 DB-03 应急演练已完成。"}},
		},
		{
			name:     "full_date_range_out_of_window",
			invUnits: []crossUnit{{Unit: 2, FileID: "fileB", FileName: "资产台账.xlsx", Locator: "第1段", Text: "核心库=DB-03，有效期2026-01-01至2026-01-31"}},
			logUnits: unitsC,
		},
		{
			name:     "ambiguous_boundary_without_concrete_event_date",
			invUnits: []crossUnit{{Unit: 2, FileID: "fileB", FileName: "资产台账.xlsx", Locator: "第1段", Text: "核心库=DB-03，自2026-03-01起"}},
			logUnits: []crossUnit{{Unit: 3, FileID: "fileC", FileName: "2026年演练记录.docx", Locator: "第1段", Text: "2026年Q1 DB-03 应急演练已完成。"}},
		},
	}

	for _, tc := range expiredCases {
		t.Run(tc.name, func(t *testing.T) {
			fileB := M{"id": "fileB", "name": "资产台账.xlsx", "sha256": "sha-b"}
			res := screenDeliveryPairs([]fileFactProfile{
				buildFileProfile(fileA, unitsA),
				buildFileProfile(fileB, tc.invUnits),
				buildFileProfile(fileC, tc.logUnits),
			})
			if len(res.Obligations.Matches) != 0 {
				t.Fatalf("%s: out-of-range/ambiguous alias must NEVER pass, got matches=%+v", tc.name, res.Obligations.Matches)
			}
			if len(res.Obligations.AmbiguousBridges) != 1 || res.Obligations.AmbiguousBridges[0].Kind != "expired_alias_ambiguity" {
				t.Fatalf("%s: expected 1 expired_alias_ambiguity, got %+v", tc.name, res.Obligations.AmbiguousBridges)
			}
			ab := res.Obligations.AmbiguousBridges[0]
			if ab.Verdict != "doubt" || !ab.BlocksSilentPass || !ab.ManualReviewRequired || !res.BlocksSilentPass || !res.ManualReviewRequired {
				t.Fatalf("%s: expected doubt + BlocksSilentPass + ManualReviewRequired, got %+v", tc.name, ab)
			}
			if len(ab.Chain) != 3 {
				t.Fatalf("%s: expected 3-file chain, got %+v", tc.name, ab.Chain)
			}
		})
	}

	// Positive control: open-ended "自2026-02-01起" DOES cover actual event date 2026-02-15.
	fileBValid := M{"id": "fileB", "name": "资产台账.xlsx", "sha256": "sha-b"}
	resValid := screenDeliveryPairs([]fileFactProfile{
		buildFileProfile(fileA, unitsA),
		buildFileProfile(fileBValid, []crossUnit{{Unit: 2, FileID: "fileB", FileName: "资产台账.xlsx", Text: "核心库=DB-03，自2026-02-01起"}}),
		buildFileProfile(fileC, unitsC),
	})
	if len(resValid.Obligations.Matches) != 1 || resValid.BlocksSilentPass {
		t.Fatalf("expected valid open-ended alias covering 2026-02-15 to match cleanly, got matches=%+v ambiguous=%+v",
			resValid.Obligations.Matches, resValid.Obligations.AmbiguousBridges)
	}
}

// TestCrossAliasGraphShortNaturalPhrasing3FileConflict proves Codex X2b:
// short natural phrasing "核心库已演练" + "核心库对应 DB-03" + "DB-03 已取消"
// forms a 3-file conflict_bridge citing all 3 files verbatim.
func TestCrossAliasGraphShortNaturalPhrasing3FileConflict(t *testing.T) {
	pA := buildFileProfile(
		M{"id": "sum", "name": "运维总结.docx", "sha256": "s-a"},
		[]crossUnit{{Unit: 1, FileID: "sum", FileName: "运维总结.docx", Locator: "第1段", Text: "核心库已演练"}},
	)
	pB := buildFileProfile(
		M{"id": "inv", "name": "资产清单.xlsx", "sha256": "s-b"},
		[]crossUnit{{Unit: 2, FileID: "inv", FileName: "资产清单.xlsx", Locator: "第1行", Text: "核心库对应 DB-03"}},
	)
	pC := buildFileProfile(
		M{"id": "log", "name": "演练单.docx", "sha256": "s-c"},
		[]crossUnit{{Unit: 3, FileID: "log", FileName: "演练单.docx", Locator: "第1段", Text: "DB-03 已取消"}},
	)

	res := screenDeliveryPairs([]fileFactProfile{pA, pB, pC})
	if len(res.Obligations.Conflicts) != 1 {
		t.Fatalf("expected 1 conflict_bridge for short natural phrasing, got conflicts=%+v ambiguous=%+v unmatched=%+v",
			res.Obligations.Conflicts, res.Obligations.AmbiguousBridges, res.Obligations.UnmatchedOpen)
	}
	cb := res.Obligations.Conflicts[0]
	if cb.Kind != "conflict_bridge" || cb.Verdict != "fail" || !cb.BlocksSilentPass || !res.BlocksSilentPass {
		t.Fatalf("unexpected conflict_bridge: %+v", cb)
	}
	if len(cb.Chain) != 3 || cb.Chain[0].Quote != "核心库已演练" || cb.Chain[1].Quote != "核心库对应 DB-03" || cb.Chain[2].Quote != "DB-03 已取消" {
		t.Fatalf("expected all 3 verbatim quotes in chain, got %+v", cb.Chain)
	}
}

// TestCrossScreenWithContractsObligationConflict proves Codex X2c:
// contract obligation "2026年Q1 核心库应完成应急演练" + valid inventory "核心库=DB-03"
// + cancel log "DB-03 已取消" produces conflict_bridge + BlocksSilentPass=true,
// while contracts NEVER enter delivery-pair duplicate screening.
func TestCrossScreenWithContractsObligationConflict(t *testing.T) {
	inv := buildFileProfile(
		M{"id": "inv1", "name": "系统资产台账.xlsx", "sha256": "sha-inv"},
		[]crossUnit{{Unit: 1, FileID: "inv1", FileName: "系统资产台账.xlsx", Locator: "第1行", Text: "核心库=DB-03，有效期2026年"}},
	)
	cancel := buildFileProfile(
		M{"id": "log1", "name": "2026年2月演练单.docx", "sha256": "sha-log"},
		[]crossUnit{{Unit: 2, FileID: "log1", FileName: "2026年2月演练单.docx", Locator: "第1段", Text: "2026-02-15 DB-03 已取消"}},
	)
	contractUnits := []CrossUnit{
		{Unit: 3, FileID: "contract1", FileName: "年度运维服务合同.pdf", Locator: "第5页", Text: "2026年Q1 核心库应完成应急演练", Contract: true},
	}

	res := screenDeliverySetWithContracts([]fileFactProfile{inv, cancel}, contractUnits, nil, nil, nil)
	if res.FileCount != 2 || res.TotalPairs != 1 || res.ComparedPairs != 1 {
		t.Fatalf("contracts must NEVER enter delivery pair count: got files=%d pairs=%d/%d", res.FileCount, res.ComparedPairs, res.TotalPairs)
	}
	if len(res.DuplicateClusters) != 0 {
		t.Fatalf("contracts must NEVER trigger delivery duplicate clusters: %+v", res.DuplicateClusters)
	}
	if len(res.Obligations.Conflicts) != 1 {
		t.Fatalf("expected 1 contract conflict_bridge, got conflicts=%+v unmatched=%+v orphan=%+v",
			res.Obligations.Conflicts, res.Obligations.UnmatchedOpen, res.Obligations.OrphanNegative)
	}
	cb := res.Obligations.Conflicts[0]
	if cb.Kind != "conflict_bridge" || cb.Verdict != "fail" || !cb.BlocksSilentPass || !res.BlocksSilentPass || !res.ManualReviewRequired {
		t.Fatalf("expected blocking conflict_bridge, got %+v", cb)
	}
	if len(cb.Chain) != 3 || cb.Chain[0].FileID != "contract1" || cb.Chain[1].FileID != "inv1" || cb.Chain[2].FileID != "log1" {
		t.Fatalf("expected 3-file chain [contract1 -> inv1 -> log1], got %+v", cb.Chain)
	}
}

// TestCrossAliasValidityPeriodParsingAndFailClosedGate verifies REV-X2:
// precision-ordered date/month/quarter/spaced/full-width parsing, invalid calendar date
// and reversed-range fail-closed gating, unclear boundary detection, heading/title/table/
// start-end-columns propagation without cross-row pollution, and multi-hop validity checks.
func TestCrossAliasValidityPeriodParsingAndFailClosedGate(t *testing.T) {
	fileA := M{"id": "fileA", "name": "2026年运维总结.docx", "sha256": "sha-a"}
	fileB := M{"id": "fileB", "name": "资产台账.xlsx", "sha256": "sha-b"}
	fileC := M{"id": "fileC", "name": "2026年演练记录.docx", "sha256": "sha-c"}
	makeProfile := func(f M, texts ...string) fileFactProfile {
		units := make([]crossUnit, 0, len(texts))
		for i, txt := range texts {
			u := crossUnit{
				Unit:     i + 1,
				FileID:   str(f, "id"),
				FileName: str(f, "name"),
				Locator:  fmt.Sprintf("第%d段", i+1),
				Text:     txt,
			}
			if strings.Contains(txt, "|") {
				u.TableID = "t1"
				u.TableHeader = i == 0
			}
			units = append(units, u)
		}
		return buildFileProfile(f, units)
	}
	assertOutcome := func(t *testing.T, label string, wantGood bool, wantChainLen int, obs crossScreenResult) {
		t.Helper()
		v := obs.Obligations
		if wantGood {
			if len(v.Matches) != 1 || obs.BlocksSilentPass {
				t.Fatalf("%s: expected clean match (1 match, BlocksSilentPass=false), got matches=%d ambiguous=%d block=%t manual=%t",
					label, len(v.Matches), len(v.AmbiguousBridges), obs.BlocksSilentPass, obs.ManualReviewRequired)
			}
			return
		}
		if len(v.Matches) != 0 || !obs.BlocksSilentPass || !obs.ManualReviewRequired || len(v.AmbiguousBridges) != 1 || len(v.AmbiguousBridges[0].Chain) != wantChainLen {
			t.Fatalf("%s: expected fail-closed (0 match, 1 ambiguous chain=%d, block=true, manual=true), got matches=%d ambiguous=%d block=%t manual=%t",
				label, wantChainLen, len(v.Matches), len(v.AmbiguousBridges), obs.BlocksSilentPass, obs.ManualReviewRequired)
		}
	}

	// 1. All 24 inline validity expressions + extra invalid calendar dates, reversed ranges,
	//    full-width digits, unclear boundaries, and indefinite positive controls.
	inlineCases := []struct {
		expr string
		good bool
	}{
		{"自2026-02-01起", true},
		{"自2026-03-01起", false},
		{"自2026年3月起", false},
		{"自2026年2月起", true},
		{"有效期至2026年1月", false},
		{"有效期至2026年2月", true},
		{"有效期2026年3月", false},
		{"有效期2026年2月", true},
		{"有效期2026年4月1日至2026年12月31日", false},
		{"有效期2026年1月1日至2026年12月31日", true},
		{"自2026年03月01日起", false},
		{"自2026年02月15日起", true},
		{"生效日期：2026-03-01", false},
		{"自2026年 3 月 1 日起", false},
		{"有效期至2026年 1 月 31 日", false},
		{"自2026年 2 月 1 日起", true},
		{"有效期2026年第二季度", false},
		{"有效期2026年第一季度", true},
		{"有效期2026年Q2", false},
		{"有效期2026年Q1", true},
		{"生效日期：2026-02-30", false},
		{"有效期至2026-02-15", true},
		{"有效期至2026-02-14", false},
		{"自2026-02-16起", false},
		// Additional inline invalid dates, reversed ranges, full-width, unclear & indefinite:
		{"生效日期：2026-04-31", false},
		{"生效日期：2026年2月29日", false},
		{"生效日期：2026年02月29日", false},
		{"生效日期：2026-13-05", false},
		{"自2026年0月1日起", false},
		{"有效期2026年13月", false},
		{"有效期2026年Q5", false},
		{"有效期2026-05-01至2026-02-01", false},
		{"2026-05-01至2026-02-01", false},
		{"自2026-05-01起，有效期至2026-02-01", false},
		{"自2026年02月16日生效", false},
		{"有效期自2026年2月1日至2026年2月14日", false},
		{"有效期自2026年2月1日至2026年2月15日", true},
		{"自２０２６年 ３ 月 １ 日起", false},
		{"自２０２６年 ２ 月 １ 日起", true},
		{"有效期２０２６年Ｑ２", false},
		{"有效期２０２６年Ｑ１", true},
		{"生效日期：２０２６－０２－３０", false},
		{"生效日期：待定", false},
		{"自3月1日起", false},
		{"有效期至2月15日", false},
		{"有效期：长期", true},
	}
	for _, tc := range inlineCases {
		t.Run("inline/"+tc.expr, func(t *testing.T) {
			obs := screenDeliveryPairs([]fileFactProfile{
				makeProfile(fileA, "2026年Q1 核心库已完成应急演练。"),
				makeProfile(fileB, "核心库=DB-03，"+tc.expr),
				makeProfile(fileC, "2026-02-15 DB-03 应急演练已完成。"),
			})
			assertOutcome(t, tc.expr, tc.good, 3, obs)
		})
	}

	// 2. Leap-year boundary sanity check (2024-02-29 valid vs 2026-02-29 invalid).
	vfLeap, vtLeap, stLeap := parseAliasValidityAndStatus("自2024年2月29日起", crossPeriod{})
	if stLeap != "active" || vfLeap.Format("2006-01-02") != "2024-02-29" || !vtLeap.IsZero() {
		t.Fatalf("leap-year 2024-02-29 should be valid, got %v %v %s", vfLeap, vtLeap, stLeap)
	}
	vfNonLeap, vtNonLeap, stNonLeap := parseAliasValidityAndStatus("自2026年2月29日起", crossPeriod{})
	if stNonLeap != "invalid_validity" || !vfNonLeap.IsZero() || !vtNonLeap.IsZero() {
		t.Fatalf("non-leap 2026-02-29 must fail closed as invalid_validity, got %v %v %s", vfNonLeap, vtNonLeap, stNonLeap)
	}

	// 3. Heading, filename title, single validity table column, and separate start/end columns.
	modeCases := []struct {
		mode string
		val  string
		good bool
	}{
		{"heading", "有效期：2026年3月", false},
		{"heading", "有效期：2026年2月", true},
		{"heading", "生效日期：2026-02-30", false},
		{"heading", "自2026年03月01日起", false},
		{"title", "有效期2026年第二季度", false},
		{"title", "有效期2026年第一季度", true},
		{"table", "2026年2月", true},
		{"table", "2026年3月", false},
		{"table", "2026-02-30", false},
		{"table", "2026年第二季度", false},
		{"table", "2026-02-01至2026-02-14", false},
		{"table", "2026-02-01至2026-02-15", true},
		{"table", "2026-05-01至2026-02-01", false},
		{"table", "长期", true},
		{"columns", "2026-01-01 | 2026-12-31", true},
		{"columns", "2026-01-01 | 2026-02-14", false},
		{"columns", "2026-02-15 | 2026-12-31", true},
		{"columns", "2026-02-16 | 2026-12-31", false},
		{"columns", "2026-02-30 | 2026-12-31", false},
		{"columns", "2026-05-01 | 2026-02-01", false},
	}
	for _, tc := range modeCases {
		t.Run(tc.mode+"/"+tc.val, func(t *testing.T) {
			bFile := M{"id": "fileB", "name": "资产台账.xlsx", "sha256": "sha-b"}
			var bTexts []string
			switch tc.mode {
			case "title":
				bFile["name"] = "资产台账（" + tc.val + "）.xlsx"
				bTexts = []string{"核心库=DB-03"}
			case "heading":
				bTexts = []string{tc.val, "核心库=DB-03"}
			case "table":
				bTexts = []string{"系统名称 | 资产编号 | 有效期 | 状态", "核心库 | DB-03 | " + tc.val + " | 有效"}
			case "columns":
				bTexts = []string{"系统名称 | 资产编号 | 生效日期 | 截止日期", "核心库 | DB-03 | " + tc.val}
			}
			obs := screenDeliveryPairs([]fileFactProfile{
				makeProfile(fileA, "2026年Q1 核心库已完成应急演练。"),
				makeProfile(bFile, bTexts...),
				makeProfile(fileC, "2026-02-15 DB-03 应急演练已完成。"),
			})
			assertOutcome(t, tc.mode+"/"+tc.val, tc.good, 3, obs)
		})
	}

	// 4. Multi-row table isolation: an expired/invalid earlier row must NEVER pollute a valid later row.
	t.Run("table_row_isolation", func(t *testing.T) {
		obs := screenDeliveryPairs([]fileFactProfile{
			makeProfile(fileA, "2026年Q1 核心库已完成应急演练。"),
			makeProfile(fileB,
				"系统名称 | 资产编号 | 生效日期 | 截止日期",
				"旧账务库 | DB-OLD | 2025-01-01 | 2025-12-31",
				"故障库 | DB-BAD | 2026-02-30 | 2026-12-31",
				"核心库 | DB-03 | 2026-01-01 | 2026-12-31",
			),
			makeProfile(fileC, "2026-02-15 DB-03 应急演练已完成。"),
		})
		assertOutcome(t, "table_row_isolation", true, 3, obs)
	})

	// 5. Multi-hop validity: 2-hop chain with valid hops passes; 2-hop chain with future-month
	//    or invalid-date second hop fails closed with full 4-party chain.
	t.Run("multi_hop_valid", func(t *testing.T) {
		b1 := M{"id": "fileB1", "name": "映射表1.xlsx", "sha256": "sha-b1"}
		b2 := M{"id": "fileB2", "name": "映射表2.xlsx", "sha256": "sha-b2"}
		obs := screenDeliveryPairs([]fileFactProfile{
			makeProfile(fileA, "2026年Q1 核心库已完成应急演练。"),
			makeProfile(b1, "核心库=DB-03，有效期2026年第一季度"),
			makeProfile(b2, "DB-03=NODE-A9，自2026年2月起"),
			makeProfile(fileC, "2026-02-15 NODE-A9 应急演练已完成。"),
		})
		assertOutcome(t, "multi_hop_valid", true, 4, obs)
	})
	for _, tc := range []struct {
		name string
		hop2 string
	}{
		{"multi_hop_future_month_hop2", "DB-03=NODE-A9，自2026年3月起"},
		{"multi_hop_invalid_date_hop2", "DB-03=NODE-A9，生效日期：2026-02-30"},
		{"multi_hop_quarter_out_hop2", "DB-03=NODE-A9，有效期2026年Q2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b1 := M{"id": "fileB1", "name": "映射表1.xlsx", "sha256": "sha-b1"}
			b2 := M{"id": "fileB2", "name": "映射表2.xlsx", "sha256": "sha-b2"}
			obs := screenDeliveryPairs([]fileFactProfile{
				makeProfile(fileA, "2026年Q1 核心库已完成应急演练。"),
				makeProfile(b1, "核心库=DB-03，有效期2026年第一季度"),
				makeProfile(b2, tc.hop2),
				makeProfile(fileC, "2026-02-15 NODE-A9 应急演练已完成。"),
			})
			assertOutcome(t, tc.name, false, 4, obs)
		})
	}
}
