package main

import (
	"testing"
	"time"
)

func TestCrossObligationsThreeTiersAndSplitReportWithoutTicketID(t *testing.T) {
	// Tier 1: Exact TicketID / AttachmentNo match (score 100) across FileA != FileB.
	p1 := buildFileProfile(
		M{"id": "summary1", "name": "2026年1月运维汇总.docx", "sha256": "s1"},
		[]crossUnit{{Unit: 1, FileID: "summary1", Text: "2026-01-20 工单号：WO-2026-009 已完成整改闭环。"}},
	)
	p2 := buildFileProfile(
		M{"id": "retest1", "name": "整改复测报告.docx", "sha256": "s2"},
		[]crossUnit{{Unit: 1, FileID: "retest1", Text: "2026-01-21 工单号：WO-2026-009 复测通过。"}},
	)

	// Tier 3: Split report WITHOUT ticket IDs matched by normalized Title Jaccard >= 0.5 + Period (score 55).
	p3 := buildFileProfile(
		M{"id": "splitA", "name": "核心系统月度巡检报告_上.pdf", "sha256": "s3"},
		[]crossUnit{{Unit: 1, FileID: "splitA", Text: "2026年03月核心系统月度巡检（上册）\n性能指标详情详见《核心系统月度巡检报告_下》"}},
	)
	p4 := buildFileProfile(
		M{"id": "splitB", "name": "核心系统月度巡检报告_下.pdf", "sha256": "s4"},
		[]crossUnit{{Unit: 1, FileID: "splitB", Text: "2026年03月核心系统月度巡检（下册）\n磁盘及内存指标均正常，已完成检查。"}},
	)

	res := screenDeliveryPairs([]fileFactProfile{p1, p2, p3, p4})
	var gotTier1, gotTier3 bool
	for _, m := range res.Obligations.Matches {
		if m.Tier == 1 && m.Score == 100 && m.Source.FileID == "summary1" && m.Target != nil && m.Target.FileID == "retest1" {
			gotTier1 = true
		}
		if m.Tier == 3 && m.Score == 55 && m.Source.FileID == "splitA" && m.Target != nil && m.Target.FileID == "splitB" {
			gotTier3 = true
		}
	}
	if !gotTier1 {
		t.Fatalf("expected Tier-1 exact TicketID match, got matches=%+v unmatched=%+v", res.Obligations.Matches, res.Obligations.UnmatchedOpen)
	}
	if !gotTier3 {
		t.Fatalf("expected Tier-3 split-report Title Jaccard match without ticket ID, got matches=%+v unmatched=%+v", res.Obligations.Matches, res.Obligations.UnmatchedOpen)
	}
}

func TestCrossObligationsTier2PeriodToleranceAndPolarityConflict(t *testing.T) {
	// Open claim on 2026-02-10, provided record on 2026-02-15 (within ±7 days) with failed outcome.
	open := obligationRef{
		ID:       "A:O1",
		FileID:   "fileA",
		FileName: "月度总结.docx",
		Unit:     2,
		Quote:    "2026-02-10 支付集群已完成巡检",
		RefType:  "summary_claim",
		Kind:     "inspection",
		Entity:   "支付集群",
		Period:   crossPeriod{From: time.Date(2026, 2, 10, 0, 0, 0, 0, time.UTC), To: time.Date(2026, 2, 10, 0, 0, 0, 0, time.UTC), HasDate: true},
		Outcome:  "claimed_done",
	}
	prov := providedRef{
		ID:       "B:P1",
		FileID:   "fileB",
		FileName: "巡检记录.docx",
		Unit:     4,
		Quote:    "2026-02-15 支付集群巡检未通过",
		Kind:     "inspection",
		Entity:   "支付集群",
		Period:   crossPeriod{From: time.Date(2026, 2, 15, 0, 0, 0, 0, time.UTC), To: time.Date(2026, 2, 15, 0, 0, 0, 0, time.UTC), HasDate: true},
		Outcome:  "failed",
	}
	m := matchObligations(nil, newAliasGraph(), []obligationRef{open}, []providedRef{prov})
	if len(m.Conflicts) != 1 || m.Conflicts[0].Tier != 2 || m.Conflicts[0].Score != 80 || m.Conflicts[0].Kind != "conflict_bridge" {
		t.Fatalf("expected Tier-2 polarity conflict, got %+v", m)
	}

	// Same pair 20 days apart (outside ±7d tolerance) must NOT match and must land in UnmatchedOpen + OrphanNegative!
	provFar := prov
	provFar.Period = crossPeriod{From: time.Date(2026, 3, 5, 0, 0, 0, 0, time.UTC), To: time.Date(2026, 3, 5, 0, 0, 0, 0, time.UTC), HasDate: true}
	mFar := matchObligations(nil, newAliasGraph(), []obligationRef{open}, []providedRef{provFar})
	if len(mFar.Conflicts) != 0 || len(mFar.Matches) != 0 {
		t.Fatalf("out-of-window pair should not match: %+v", mFar)
	}
	if len(mFar.UnmatchedOpen) != 1 || len(mFar.OrphanNegative) != 1 {
		t.Fatalf("expected fallback unmatched collector to retain both UnmatchedOpen and OrphanNegative, got %+v", mFar)
	}
}

func TestCrossObligationsTiedCandidatesAndFallbackNeverDrop(t *testing.T) {
	period := crossPeriod{From: time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC), To: time.Date(2026, 4, 30, 0, 0, 0, 0, time.UTC), HasDate: true}
	openTied := obligationRef{
		ID: "sum:O1", FileID: "sum", Unit: 1, Quote: "核心系统已完成4月巡检",
		RefType: "summary_claim", Kind: "inspection", Entity: "核心系统", Period: period, Outcome: "claimed_done",
	}
	openUnmatched := obligationRef{
		ID: "sum:O2", FileID: "sum", Unit: 2, Quote: "灾备机房已完成4月演练",
		RefType: "summary_claim", Kind: "drill", Entity: "灾备机房", Period: period, Outcome: "claimed_done",
	}
	prov1 := providedRef{
		ID: "r1:P1", FileID: "r1", Unit: 1, Quote: "2026-04-10 核心系统巡检完成",
		Kind: "inspection", Entity: "核心系统", Period: crossPeriod{From: time.Date(2026, 4, 10, 0, 0, 0, 0, time.UTC), To: time.Date(2026, 4, 10, 0, 0, 0, 0, time.UTC), HasDate: true}, Outcome: "completed",
	}
	prov2 := providedRef{
		ID: "r2:P1", FileID: "r2", Unit: 1, Quote: "2026-04-20 核心系统巡检完成",
		Kind: "inspection", Entity: "核心系统", Period: crossPeriod{From: time.Date(2026, 4, 20, 0, 0, 0, 0, time.UTC), To: time.Date(2026, 4, 20, 0, 0, 0, 0, time.UTC), HasDate: true}, Outcome: "completed",
	}
	orphanCancel := providedRef{
		ID: "log:P1", FileID: "log", Unit: 5, Quote: "2026-04-18 边界防火墙应急演练已取消",
		Kind: "drill", Entity: "边界防火墙", Period: period, Outcome: "cancelled",
	}

	m := matchObligations(nil, newAliasGraph(), []obligationRef{openTied, openUnmatched}, []providedRef{prov1, prov2, orphanCancel})

	// Tied Tier-2 candidates (r1 & r2 both score 80) MUST produce ambiguous_match (doubt), never arbitrary tie-break!
	if len(m.AmbiguousBridges) != 1 || m.AmbiguousBridges[0].Kind != "ambiguous_match" || m.AmbiguousBridges[0].Verdict != "doubt" || len(m.AmbiguousBridges[0].Candidates) != 2 {
		t.Fatalf("expected ambiguous_match with 2 tied candidates, got %+v", m.AmbiguousBridges)
	}
	// Fallback collector must retain UnmatchedOpen (灾备机房) and OrphanNegative (边界防火墙取消).
	if len(m.UnmatchedOpen) != 1 || m.UnmatchedOpen[0].ID != "sum:O2" {
		t.Fatalf("expected UnmatchedOpen to retain sum:O2, got %+v", m.UnmatchedOpen)
	}
	if len(m.OrphanNegative) != 1 || m.OrphanNegative[0].ID != "log:P1" {
		t.Fatalf("expected OrphanNegative to retain log:P1, got %+v", m.OrphanNegative)
	}
	// All ambiguous, unmatched open, and orphan negative units must be in MandatoryUnits.
	if len(m.MandatoryUnits) < 5 {
		t.Fatalf("expected >=5 mandatory units (sum#1, r1#1, r2#1, sum#2, log#5), got %+v", m.MandatoryUnits)
	}
}

// TestCrossObligationsOutcomeCheckboxesUnknownPartialAndLegend proves Codex X3a:
// "状态：未知", "部分完成", "□已完成 □已取消", and unrecognized checkboxes MUST be
// unknown/partial/pending (NEVER completed or cancelled); "☑已完成 □已取消" MUST
// be completed (NEVER cancelled); legend lines are ignored.
func TestCrossObligationsOutcomeCheckboxesUnknownPartialAndLegend(t *testing.T) {
	directCases := []struct {
		text string
		want string
	}{
		{"2026-02-15 DB-03 状态：未知", "unknown"},
		{"2026-02-15 DB-03 部分完成", "partial"},
		{"2026-02-15 DB-03 □已完成 □已取消", "unknown"},
		{"2026-02-15 DB-03 ☐已完成 ☐已取消", "unknown"},
		{"2026-02-15 DB-03 ☑已完成 □已取消", "completed"},
		{"2026-02-15 DB-03 □已完成 ☑已取消", "cancelled"},
		{"2026-02-15 DB-03 ☑已完成 ☑已取消", "unknown"},
		{"2026-02-15 DB-03 " + unknownSelection + "已完成 □已取消", "unknown"},
		{"图例：☑表示已完成，□表示未勾选", "unknown"},
	}
	for _, tc := range directCases {
		if got := classifyProvidedOutcome(tc.text); got != tc.want {
			t.Fatalf("classifyProvidedOutcome(%q) = %q, want %q", tc.text, got, tc.want)
		}
	}

	// End-to-end 3-file screening with valid 2026 inventory.
	pSum := buildFileProfile(
		M{"id": "sum", "name": "2026年运维总结.docx", "sha256": "s-sum"},
		[]crossUnit{{Unit: 1, FileID: "sum", FileName: "2026年运维总结.docx", Text: "2026年Q1 核心库已完成应急演练。"}},
	)
	pInv := buildFileProfile(
		M{"id": "inv", "name": "系统资产台账.xlsx", "sha256": "s-inv"},
		[]crossUnit{{Unit: 2, FileID: "inv", FileName: "系统资产台账.xlsx", Text: "核心库=DB-03，有效期2026年"}},
	)

	doubtLines := []struct {
		name string
		line string
	}{
		{"status_unknown", "2026-02-15 DB-03 状态：未知"},
		{"partial_done", "2026-02-15 DB-03 部分完成"},
		{"unchecked_boxes", "2026-02-15 DB-03 □已完成 □已取消"},
		{"unrecognized_checkbox", "2026-02-15 DB-03 " + unknownSelection + "已完成 □已取消"},
	}
	for _, tc := range doubtLines {
		t.Run(tc.name, func(t *testing.T) {
			pLog := buildFileProfile(
				M{"id": "log", "name": "演练单.docx", "sha256": "s-log"},
				[]crossUnit{{Unit: 3, FileID: "log", FileName: "演练单.docx", Text: tc.line}},
			)
			res := screenDeliveryPairs([]fileFactProfile{pSum, pInv, pLog})
			if len(res.Obligations.Matches) != 0 || len(res.Obligations.Conflicts) != 0 {
				t.Fatalf("%s: must NOT be completed(match) or cancelled(conflict), got matches=%+v conflicts=%+v",
					tc.name, res.Obligations.Matches, res.Obligations.Conflicts)
			}
			if len(res.Obligations.AmbiguousBridges) != 1 || res.Obligations.AmbiguousBridges[0].Verdict != "doubt" || !res.BlocksSilentPass {
				t.Fatalf("%s: expected 1 doubt ambiguous_match blocking pass, got %+v", tc.name, res.Obligations.AmbiguousBridges)
			}
		})
	}

	// Checked completed + unchecked cancelled (+ legend line) MUST match as completed (NEVER cancelled!).
	pCheckedOK := buildFileProfile(
		M{"id": "log-ok", "name": "演练单.docx", "sha256": "s-log-ok"},
		[]crossUnit{
			{Unit: 3, FileID: "log-ok", FileName: "演练单.docx", Text: "图例：☑表示已完成，□表示未选"},
			{Unit: 4, FileID: "log-ok", FileName: "演练单.docx", Text: "2026-02-15 DB-03 ☑已完成 □已取消"},
		},
	)
	resOK := screenDeliveryPairs([]fileFactProfile{pSum, pInv, pCheckedOK})
	if len(resOK.Obligations.Conflicts) != 0 || len(resOK.Obligations.Matches) != 1 || resOK.BlocksSilentPass {
		t.Fatalf("☑已完成 □已取消 must match as completed (not cancelled), got matches=%+v conflicts=%+v ambiguous=%+v",
			resOK.Obligations.Matches, resOK.Obligations.Conflicts, resOK.Obligations.AmbiguousBridges)
	}
}

// TestCrossObligationsStrictOneToOneBipartiteMatching proves Codex X4a:
// two drill claims (2/14 & 2/16) vs a single execution record (2/15) MUST yield
// strictly 1 matched + 1 unmatched (never 2 matched sharing 1 execution record).
func TestCrossObligationsStrictOneToOneBipartiteMatching(t *testing.T) {
	pSum := buildFileProfile(
		M{"id": "sum", "name": "2026年2月运维总结.docx", "sha256": "s-sum"},
		[]crossUnit{
			{Unit: 1, FileID: "sum", FileName: "2026年2月运维总结.docx", Text: "2026-02-14 核心库已完成应急演练"},
			{Unit: 2, FileID: "sum", FileName: "2026年2月运维总结.docx", Text: "2026-02-16 核心库已完成应急演练"},
		},
	)
	pSingleLog := buildFileProfile(
		M{"id": "log1", "name": "演练记录.docx", "sha256": "s-log1"},
		[]crossUnit{{Unit: 3, FileID: "log1", FileName: "演练记录.docx", Text: "2026-02-15 核心库应急演练已完成"}},
	)

	res := screenDeliveryPairs([]fileFactProfile{pSum, pSingleLog})
	if len(res.Obligations.Matches) != 1 || len(res.Obligations.UnmatchedOpen) != 1 {
		t.Fatalf("strict 1-to-1 matching failed: expected 1 matched + 1 unmatched, got matches=%d unmatched=%d (matches=%+v unmatched=%+v)",
			len(res.Obligations.Matches), len(res.Obligations.UnmatchedOpen), res.Obligations.Matches, res.Obligations.UnmatchedOpen)
	}

	// With TWO distinct execution records (2/14 and 2/16), both match 1-to-1 cleanly!
	pLog1 := buildFileProfile(
		M{"id": "logA", "name": "演练记录1.docx", "sha256": "s-la"},
		[]crossUnit{{Unit: 3, FileID: "logA", FileName: "演练记录1.docx", Text: "2026-02-14 核心库应急演练已完成"}},
	)
	pLog2 := buildFileProfile(
		M{"id": "logB", "name": "演练记录2.docx", "sha256": "s-lb"},
		[]crossUnit{{Unit: 4, FileID: "logB", FileName: "演练记录2.docx", Text: "2026-02-16 核心库应急演练已完成"}},
	)
	resTwo := screenDeliveryPairs([]fileFactProfile{pSum, pLog1, pLog2})
	if len(resTwo.Obligations.Matches) != 2 || len(resTwo.Obligations.UnmatchedOpen) != 0 {
		t.Fatalf("expected 2 matched + 0 unmatched with 2 execution records, got matches=%d unmatched=%d",
			len(resTwo.Obligations.Matches), len(resTwo.Obligations.UnmatchedOpen))
	}
}

// TestCrossObligationsForwardReferenceGuardPart1Only proves Codex X4b:
// "详见下册" is strictly an OpenRef, NEVER a ProvidedRef; two Part-1 files each
// saying "详见下册" with no Part-2 file MUST produce 0 matches and 2 unmatched.
func TestCrossObligationsForwardReferenceGuardPart1Only(t *testing.T) {
	p1A := buildFileProfile(
		M{"id": "part1a", "name": "核心系统巡检报告_上册.pdf", "sha256": "sha-p1a"},
		[]crossUnit{{Unit: 1, FileID: "part1a", FileName: "核心系统巡检报告_上册.pdf", Text: "2026年03月核心系统巡检报告（上册）\n性能详情详见下册"}},
	)
	p1B := buildFileProfile(
		M{"id": "part1b", "name": "核心系统巡检报告_上册_补充.pdf", "sha256": "sha-p1b"},
		[]crossUnit{{Unit: 2, FileID: "part1b", FileName: "核心系统巡检报告_上册_补充.pdf", Text: "2026年03月核心系统巡检报告（上册）\n安全详情详见下册"}},
	)

	if len(p1A.ProvidedRefs) != 0 || len(p1B.ProvidedRefs) != 0 {
		t.Fatalf("forward-reference Part-1 files must emit 0 ProvidedRefs, got A=%+v B=%+v", p1A.ProvidedRefs, p1B.ProvidedRefs)
	}
	if len(p1A.OpenRefs) != 1 || len(p1B.OpenRefs) != 1 {
		t.Fatalf("expected 1 OpenRef per Part-1 file, got A=%+v B=%+v", p1A.OpenRefs, p1B.OpenRefs)
	}

	res := screenDeliveryPairs([]fileFactProfile{p1A, p1B})
	if len(res.Obligations.Matches) != 0 || len(res.Obligations.UnmatchedOpen) != 2 {
		t.Fatalf("two Part-1 files saying 详见下册 without Part-2 must yield 0 matches + 2 unmatched, got matches=%+v unmatched=%+v",
			res.Obligations.Matches, res.Obligations.UnmatchedOpen)
	}
}
