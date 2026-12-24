package main

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func makeBatchTestPoints() []M {
	return []M{
		{"id": "opt-b02", "code": "R-B02", "title": "巡检报告量化指标", "standard": "核对指标", "review_group": "巡检与异常"},
		{"id": "m-scope", "builtin": "scope", "code": "scope", "title": "合同范围", "standard": "核对范围", "review_group": "合同与标识"},
		{"id": "opt-a01", "code": "R-A01", "title": "核心验收文档", "standard": "核对核心文档", "review_group": "材料与引用"},
		{"id": "m-comp", "builtin": "completeness", "code": "completeness", "title": "材料齐备", "standard": "核对材料齐备", "review_group": "材料与引用"},
		{"id": "opt-b01", "code": "R-B01", "title": "巡检报告检查维度", "standard": "核对维度", "review_group": "巡检与异常"},
		{"id": "m-contra", "builtin": "contradiction", "code": "contradiction", "title": "跨材料矛盾", "standard": "核对矛盾", "review_group": "服务事实"},
		{"id": "m-time", "builtin": "timeline", "code": "timeline", "title": "时间链", "standard": "核对时间链", "review_group": "日期与频次"},
	}
}

func makeDeliveryFixture(deliverySpecs []struct {
	id, name, purpose string
	units             int
	unitLen           int
	manual            bool
	tableRows         int
	scoreTable        bool
	pendingTable      bool
}, contractUnits int) (evidenceSet, M) {
	set := evidenceSet{compact: true, layered: true, reviewStage: "standard"}
	var reviewTables []M
	for _, sp := range deliverySpecs {
		f := M{
			"id":               sp.id,
			"name":             sp.name,
			"purpose":          sp.purpose,
			"sha256":           digest([]byte(sp.id)),
			"revision_id":      "rev-1",
			"parse_version_id": "pv-" + sp.id,
			"parse_status":     "parsed",
			"char_count":       max(100, sp.units*max(20, sp.unitLen)),
			"checkbox_review":  M{"version": 1},
			"checkbox_state":   "complete",
		}
		if sp.manual {
			f["warnings"] = []string{"第 1 页扫描件模糊待核"}
		}
		set.files = append(set.files, f)
		for i := 0; i < sp.units; i++ {
			pad := ""
			if sp.unitLen > 20 {
				pad = strings.Repeat("文", sp.unitLen-20)
			}
			text := fmt.Sprintf("%s 第%d段 2026年1月巡检记录 %s", sp.name, i+1, pad)
			seg := M{"id": fmt.Sprintf("%s-p%d", sp.id, i+1), "text": text, "locator_label": fmt.Sprintf("第%d段", i+1), "locator_type": "docx_paragraph"}
			p := passage{file: f, seg: seg, text: text, contract: false, layered: true}
			set.passages = append(set.passages, p)
			set.reviewFacts = append(set.reviewFacts, reviewFact{offset: len(set.reviewFacts), original: p, source: p, summary: text})
		}
		if sp.tableRows > 0 {
			tid := "tbl-" + sp.id
			kind := "ledger"
			if sp.scoreTable {
				kind = "score"
			}
			state := "complete"
			if sp.pendingTable {
				state = "pending"
			}
			reviewTables = append(reviewTables, M{"file_id": sp.id, "parse_version_id": "pv-" + sp.id, "id": tid, "kind": kind, "state": state})
			for r := 1; r <= sp.tableRows; r++ {
				text := fmt.Sprintf("指标%d | 正常 | 5", r)
				seg := M{
					"id":            fmt.Sprintf("%s-t%d", sp.id, r),
					"text":          text,
					"locator_label": fmt.Sprintf("表1第%d行", r),
					"locator_type":  "docx_paragraph",
					"_table_context": M{
						"id":      tid,
						"row":     r,
						"kind":    kind,
						"headers": []string{"R1C1=指标", "R1C2=状态", "R1C3=得分"},
						"cells":   [][3]int{{1, 0, 3}, {2, 6, 8}, {3, 11, 12}},
					},
				}
				p := passage{file: f, seg: seg, text: text, contract: false, layered: true}
				set.passages = append(set.passages, p)
				set.reviewFacts = append(set.reviewFacts, reviewFact{offset: len(set.reviewFacts), original: p, source: p, summary: text})
			}
		}
	}

	if contractUnits > 0 {
		cf := M{
			"id":               "contract-main",
			"name":             "服务合同.pdf",
			"purpose":          "contract",
			"sha256":           digest([]byte("contract-main")),
			"revision_id":      "rev-1",
			"parse_version_id": "pv-c1",
			"parse_status":     "parsed",
			"char_count":       contractUnits * 60,
			"checkbox_review":  M{"version": 1},
			"checkbox_state":   "complete",
		}
		set.contracts = append(set.contracts, cf)
		for i := 0; i < contractUnits; i++ {
			text := fmt.Sprintf("第%d条 乙方应每月巡检2次，除法定节假日外不得延期。", i+1)
			seg := M{"id": fmt.Sprintf("c-%d", i+1), "text": text, "locator_label": fmt.Sprintf("第%d段", i+1), "locator_type": "pdf_page"}
			p := passage{file: cf, seg: seg, text: text, contract: true, layered: true}
			set.passages = append(set.passages, p)
			set.reviewFacts = append(set.reviewFacts, reviewFact{offset: len(set.reviewFacts), original: p, source: p, summary: text})
		}
	}

	tableReview := M{"tables": reviewTables}
	set.index = buildEvidenceIndex(set, tableReview)
	return set, tableReview
}

func TestFileBatchProtocolGateAndCoreHelpers(t *testing.T) {
	baseV6 := M{"review_version": compactReviewVersion, "group_labels": true, "layered_synthesis": true, "shared_evidence_version": sharedEvidenceVersion}
	if fileBatchReview(baseV6) {
		t.Fatal("v6 SHARE without file_batch_version must stay on SHARE path")
	}
	fb := merge(merge(M{}, baseV6), M{"file_batch_version": fileBatchVersion})
	if !fileBatchReview(fb) {
		t.Fatal("expected fileBatchReview=true for v6 + file_batch_version=1")
	}
	v5 := M{"review_version": sharedReviewVersion, "file_batch_version": fileBatchVersion}
	if fileBatchReview(v5) {
		t.Fatal("v5 must never activate fileBatchReview")
	}

	flags := auditProtocolFlags(fb)
	if !flags.SharedEvidence || !flags.FileBatch || !flags.Layered || !flags.Compact || flags.ReviewVersion != 6 {
		t.Fatalf("unexpected auditProtocolFlags: %+v", flags)
	}

	t.Setenv("AUDIT_FILE_BATCH", "")
	if !fileBatchEnabledFromEnv() {
		t.Fatal("AUDIT_FILE_BATCH default should be enabled")
	}
	t.Setenv("AUDIT_FILE_BATCH", "0")
	if fileBatchEnabledFromEnv() {
		t.Fatal("AUDIT_FILE_BATCH=0 should disable file batch")
	}
	t.Setenv("AUDIT_FILE_BATCH", "1")
	if !fileBatchEnabledFromEnv() {
		t.Fatal("AUDIT_FILE_BATCH=1 should enable file batch")
	}

	// Test buildFileInventory and dedupCitationList in core.go.
	inv := buildFileInventory(
		[]M{{"id": "d1", "name": "报告1.docx", "purpose": "delivery", "parse_status": "parsed", "char_count": 100, "checkbox_state": "complete"}},
		[]M{{"id": "c1", "name": "合同.pdf", "purpose": "contract", "parse_status": "parsed", "char_count": 200, "checkbox_state": "complete"}},
	)
	if len(inv) != 2 || num(inv[0], "ref", 0) != 1 || flag(inv[0], "contract") || num(inv[1], "ref", 0) != 2 || !flag(inv[1], "contract") {
		t.Fatalf("unexpected buildFileInventory: %+v", inv)
	}
	cits := dedupCitationList([]M{
		{"snapshot_file_id": "f1", "segment_id": "s1", "start": 0, "end": 10, "quote": "a"},
		{"snapshot_file_id": "f1", "segment_id": "s1", "start": 0, "end": 10, "quote": "a"},
		nil,
		{"snapshot_file_id": "f1", "segment_id": "s2", "start": 0, "end": 5, "quote": "b"},
	})
	if len(cits) != 2 || str(cits[0], "segment_id") != "s1" || str(cits[1], "segment_id") != "s2" {
		t.Fatalf("unexpected dedupCitationList: %+v", cits)
	}
}

func TestShouldUseFileBatchFastPathVsTriggers(t *testing.T) {
	model := M{"context_window": 32768, "max_tokens": 8192}

	// Clean short package (3 deliveries + 1 contract, distinct content -> no families, fits fullOriginalRequest).
	shortSet, _ := makeDeliveryFixture([]struct {
		id, name, purpose string
		units             int
		unitLen           int
		manual            bool
		tableRows         int
		scoreTable        bool
		pendingTable      bool
	}{
		{id: "f1", name: "巡检报告.docx", purpose: "delivery", units: 4},
		{id: "f2", name: "培训记录.docx", purpose: "delivery", units: 3},
		{id: "f3", name: "验收总结.docx", purpose: "delivery", units: 5},
	}, 6)
	if shouldUseFileBatch(shortSet, model) {
		t.Fatal("clean short package (<=4 deliveries, fits fullOriginalRequest) must stay on direct fast path")
	}

	// >4 deliveries -> must use file batch.
	fiveSet, _ := makeDeliveryFixture([]struct {
		id, name, purpose string
		units             int
		unitLen           int
		manual            bool
		tableRows         int
		scoreTable        bool
		pendingTable      bool
	}{
		{id: "f1", name: "1月巡检.docx", purpose: "delivery", units: 3},
		{id: "f2", name: "2月巡检.docx", purpose: "delivery", units: 3},
		{id: "f3", name: "3月巡检.docx", purpose: "delivery", units: 3},
		{id: "f4", name: "4月巡检.docx", purpose: "delivery", units: 3},
		{id: "f5", name: "5月巡检.docx", purpose: "delivery", units: 3},
	}, 4)
	if !shouldUseFileBatch(fiveSet, model) {
		t.Fatal(">4 deliveries must activate file batch")
	}

	// Manual-review file -> must use file batch.
	manualSet, _ := makeDeliveryFixture([]struct {
		id, name, purpose string
		units             int
		unitLen           int
		manual            bool
		tableRows         int
		scoreTable        bool
		pendingTable      bool
	}{
		{id: "f1", name: "扫描件.pdf", purpose: "delivery", units: 3, manual: true},
	}, 4)
	if !shouldUseFileBatch(manualSet, model) {
		t.Fatal("manual-review file must activate file batch")
	}

	// Pending table -> must use file batch.
	pendingTblSet, _ := makeDeliveryFixture([]struct {
		id, name, purpose string
		units             int
		unitLen           int
		manual            bool
		tableRows         int
		scoreTable        bool
		pendingTable      bool
	}{
		{id: "f1", name: "评分表.xlsx", purpose: "delivery", units: 1, tableRows: 5, scoreTable: true, pendingTable: true},
	}, 4)
	if !shouldUseFileBatch(pendingTblSet, model) {
		t.Fatal("pending table must activate file batch")
	}

	// Aligned family -> must use file batch.
	famSet := shortSet
	famIdx := *shortSet.index
	famIdx.families = []sourceFamily{{refs: []int{1, 2}, starts: []int{0, 4}, shared: []bool{true, true, false}}}
	famSet.index = &famIdx
	if !shouldUseFileBatch(famSet, model) {
		t.Fatal("aligned families must activate file batch")
	}
}

func TestPlanFileBatchesPackingTablesStreamAndMandatoryRules(t *testing.T) {
	specs := []struct {
		id, name, purpose string
		units             int
		unitLen           int
		manual            bool
		tableRows         int
		scoreTable        bool
		pendingTable      bool
	}{
		// 2 compact same-role inspection files -> should pair into 1 batch.
		{id: "insp-1", name: "1月巡检报告.docx", purpose: "delivery", units: 6},
		{id: "insp-2", name: "2月巡检报告.docx", purpose: "delivery", units: 6},
		// 1 different-role summary file -> must NOT pair with next training file.
		{id: "sum-1", name: "季度总结报告.docx", purpose: "delivery", units: 6},
		{id: "trn-1", name: "运维培训记录.docx", purpose: "delivery", units: 6},
		// 1 manual-review file -> strictly isolated (1 file/batch).
		{id: "man-1", name: "3月巡检扫描.pdf", purpose: "delivery", units: 4, manual: true},
		// 1 file with a 24-row physical table (2 table groups) -> isolated & table kept unbroken!
		{id: "tbl-1", name: "4月巡检台账.xlsx", purpose: "delivery", units: 4, tableRows: 24, scoreTable: true},
	}
	set, _ := makeDeliveryFixture(specs, 20)
	ledger := buildContractLedger("owner", set, nil)
	points := makeBatchTestPoints()

	for _, proto := range []string{textStandard, textStream} {
		t.Run(proto, func(t *testing.T) {
			model := M{"context_window": 32768, "max_tokens": 16384, "text_protocol": proto}
			plan := planFileBatches(set, model, compactGroupPrompt, ledger, points)

			if len(plan.ContractUnits) != 20 {
				t.Fatalf("expected 20 contract units separated from delivery batches, got %d", len(plan.ContractUnits))
			}
			if plan.MandatoryCount != 4 || len(missingMandatoryRules(plan.OrderedPoints)) != 0 {
				t.Fatalf("expected all 4 mandatory rules present, count=%d", plan.MandatoryCount)
			}
			// Verify canonical mandatory rule order first.
			for i, want := range mandatoryBatchRules {
				if str(plan.OrderedPoints[i], "builtin") != want {
					t.Fatalf("ordered point %d = %s, want %s", i, str(plan.OrderedPoints[i], "builtin"), want)
				}
			}

			// Verify stream headroom and group ceiling.
			if proto == textStream {
				if plan.MaxGroups > fileBatchStreamGroups {
					t.Fatalf("stream max groups %d > %d", plan.MaxGroups, fileBatchStreamGroups)
				}
				wantOut := 9011 // int(float64(16384) * 0.55)
				if plan.EffectiveOutput != wantOut {
					t.Fatalf("stream effective output %d != %d", plan.EffectiveOutput, wantOut)
				}
			} else if plan.MaxGroups > fileBatchStandardGroups {
				t.Fatalf("standard max groups %d > %d", plan.MaxGroups, fileBatchStandardGroups)
			}

			// Check every batch invariant.
			tableBatches := map[string]map[int]bool{}
			seenDeliveryUnits := 0
			for _, fb := range plan.Batches {
				if len(fb.Files) < 1 || len(fb.Files) > fileBatchMaxFilesPerBatch {
					t.Fatalf("batch %d has %d files (must be 1-2)", fb.Index, len(fb.Files))
				}
				if len(fb.Window.groups) == 0 || len(fb.Window.groups) > plan.MaxGroups {
					t.Fatalf("batch %d groups=%d outside [1, %d]", fb.Index, len(fb.Window.groups), plan.MaxGroups)
				}
				if fb.Window.input["contract_ledger"] == nil {
					t.Fatalf("batch %d missing compact contract_ledger KV prefix", fb.Index)
				}
				if len(fb.RuleGroups) == 0 {
					t.Fatalf("batch %d has empty RuleGroups", fb.Index)
				}
				// Verify every rule appears once across RuleGroups.
				ruleCount := 0
				for _, rg := range fb.RuleGroups {
					ruleCount += len(rg)
				}
				if ruleCount != len(points) {
					t.Fatalf("batch %d rule groups cover %d rules, want %d", fb.Index, ruleCount, len(points))
				}
				for _, src := range fb.Window.sources {
					if src.contract {
						t.Fatalf("batch %d mixed contract passage into delivery window!", fb.Index)
					}
					if tid := readingTableID(src); tid != "" {
						if tableBatches[tid] == nil {
							tableBatches[tid] = map[int]bool{}
						}
						tableBatches[tid][fb.Index] = true
					}
					seenDeliveryUnits++
				}
			}

			// Confirm all delivery units were covered exactly once.
			wantDelivery := len(set.reviewFacts) - len(plan.ContractUnits)
			if seenDeliveryUnits != wantDelivery {
				t.Fatalf("covered %d delivery units, want %d", seenDeliveryUnits, wantDelivery)
			}

			// Confirm insp-1 + insp-2 paired in batch 1, sum-1 and trn-1 did NOT pair, man-1 isolated, tbl-1 isolated & unbroken.
			if len(plan.Batches[0].Files) != 2 || str(plan.Batches[0].Files[0], "id") != "insp-1" || str(plan.Batches[0].Files[1], "id") != "insp-2" {
				t.Fatalf("expected insp-1 and insp-2 paired in batch 1, got %d files", len(plan.Batches[0].Files))
			}
			for _, fb := range plan.Batches {
				ids := make([]string, len(fb.Files))
				for i, f := range fb.Files {
					ids[i] = str(f, "id")
				}
				if slices.Contains(ids, "sum-1") && slices.Contains(ids, "trn-1") {
					t.Fatal("different-role files sum-1 and trn-1 must not be paired")
				}
				if slices.Contains(ids, "man-1") && len(ids) != 1 {
					t.Fatalf("manual-review file man-1 must be isolated, got %v", ids)
				}
				if slices.Contains(ids, "tbl-1") && len(ids) != 1 {
					t.Fatalf("score-table file tbl-1 must be isolated, got %v", ids)
				}
			}
			if len(tableBatches["tbl-tbl-1"]) != 1 {
				t.Fatalf("physical table tbl-tbl-1 was split across %d batches despite fitting in 1 batch", len(tableBatches["tbl-tbl-1"]))
			}
		})
	}
}

func TestFileBatchKeyTaskLineageIsolationAndResume(t *testing.T) {
	f1 := M{"id": "f1", "sha256": "aaa", "revision_id": "r1", "parse_version_id": "p1", "checkbox_state": "complete"}
	f2 := M{"id": "f2", "sha256": "bbb", "revision_id": "r1", "parse_version_id": "p2", "checkbox_state": "complete"}
	pts := makeBatchTestPoints()[:4]

	if k := fileBatchKey(fileBatchVersion, "", "ledger-1", []M{f1}, "prompt", pts); k != "" {
		t.Fatalf("empty resumeRootID must return empty key, got %q", k)
	}

	kA1 := fileBatchKey(fileBatchVersion, "root-task-A", "ledger-1", []M{f1, f2}, "prompt", pts)
	kA1Reordered := fileBatchKey(fileBatchVersion, "root-task-A", "ledger-1", []M{f2, f1}, "prompt", slices.Clone(pts))
	if kA1 == "" || kA1 != kA1Reordered {
		t.Fatalf("key must be deterministic regardless of file slice order: %s vs %s", kA1, kA1Reordered)
	}

	// Different task lineage on identical files -> ZERO cross-task verdict reuse!
	kB1 := fileBatchKey(fileBatchVersion, "root-task-B", "ledger-1", []M{f1, f2}, "prompt", pts)
	if kB1 == kA1 {
		t.Fatal("cross-task key collision! Two separate tasks must never share a batch checkpoint key")
	}

	// Contract ledger change invalidates key.
	kLedgerDiff := fileBatchKey(fileBatchVersion, "root-task-A", "ledger-2", []M{f1, f2}, "prompt", pts)
	if kLedgerDiff == kA1 {
		t.Fatal("contract ledger change must invalidate batch key")
	}

	// Per-file table score key change invalidates ONLY the affected file's batch.
	idx1 := &evidenceIndex{scoreKeys: map[tableAddress]string{
		{file: "f1", parse: "p1", table: "t1"}: "score-v1",
		{file: "f2", parse: "p2", table: "t2"}: "score-v1",
	}}
	idx2 := &evidenceIndex{scoreKeys: map[tableAddress]string{
		{file: "f1", parse: "p1", table: "t1"}: "score-v1",
		{file: "f2", parse: "p2", table: "t2"}: "score-v2",
	}}
	kFile1Before := fileBatchKey(fileBatchVersion, "root-task-A", "ledger-1", attachBatchFileScoreKeys([]M{f1}, idx1), "prompt", pts)
	kFile1After := fileBatchKey(fileBatchVersion, "root-task-A", "ledger-1", attachBatchFileScoreKeys([]M{f1}, idx2), "prompt", pts)
	kFile2Before := fileBatchKey(fileBatchVersion, "root-task-A", "ledger-1", attachBatchFileScoreKeys([]M{f2}, idx1), "prompt", pts)
	kFile2After := fileBatchKey(fileBatchVersion, "root-task-A", "ledger-1", attachBatchFileScoreKeys([]M{f2}, idx2), "prompt", pts)
	if kFile1Before != kFile1After {
		t.Fatal("unrelated table change in f2 invalidated f1's batch key")
	}
	if kFile2Before == kFile2After {
		t.Fatal("table change in f2 must invalidate f2's batch key")
	}
}

func TestAcquireSemaphoreConcurrencyAndImmediateCancel(t *testing.T) {
	key := "test-sem-" + uid()
	const capLimit = 3
	var active atomic.Int32
	var maxObserved atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 24; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rel, err := acquire(context.Background(), key, capLimit)
			if err != nil {
				t.Errorf("acquire failed: %v", err)
				return
			}
			cur := active.Add(1)
			for {
				prev := maxObserved.Load()
				if cur <= prev || maxObserved.CompareAndSwap(prev, cur) {
					break
				}
			}
			time.Sleep(2 * time.Millisecond)
			active.Add(-1)
			rel()
			rel() // double release must be safe no-op
		}()
	}
	wg.Wait()
	if maxObserved.Load() > capLimit {
		t.Fatalf("concurrency cap violated: observed %d > %d", maxObserved.Load(), capLimit)
	}

	// Verify immediate wakeup on release (must be << 75ms old poll interval).
	rel, err := acquire(context.Background(), key, 1)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	go func() {
		time.Sleep(5 * time.Millisecond)
		rel()
	}()
	rel2, err := acquire(context.Background(), key, 1)
	if err != nil {
		t.Fatal(err)
	}
	elapsed := time.Since(start)
	rel2()
	if elapsed > 45*time.Millisecond {
		t.Fatalf("acquire wakeup took %v, expected immediate channel wakeup << 75ms", elapsed)
	}

	// Verify immediate cancellation on ctx.Done().
	relHold, err := acquire(context.Background(), key, 1)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	cStart := time.Now()
	_, err = acquire(ctx, key, 1)
	cElapsed := time.Since(cStart)
	relHold()
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected DeadlineExceeded, got %v", err)
	}
	if cElapsed > 45*time.Millisecond {
		t.Fatalf("cancelled acquire took %v, expected immediate exit", cElapsed)
	}

	// Verify zero key leak in global map after all releases.
	calls.Lock()
	_, leaked := calls.keys[key]
	calls.Unlock()
	if leaked {
		t.Fatal("semaphore key leaked after all holders and waiters exited")
	}
}

func BenchmarkAcquireSemaphore(b *testing.B) {
	key := "bench-sem-" + uid()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		var wg sync.WaitGroup
		for g := 0; g < 32; g++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				rel, err := acquire(context.Background(), key, 4)
				if err != nil {
					b.Error(err)
					return
				}
				rel()
			}()
		}
		wg.Wait()
	}
}

func TestShareSectionClausesLosslessRoundTripAndNearDuplicateCounterexamples(t *testing.T) {
	boilerplate := "乙方应严格按照国家信息安全与数据中心运维规范执行服务保障，留存完整可追溯的纸质及电子台账记录并接受甲方抽查复核。"
	files := []M{
		{"ref": 1, "name": "交付件A.docx", "contract": false},
		{"ref": 2, "name": "运维主合同.pdf", "contract": true},
	}

	// 1. Exact round-trip reconstruction + near-duplicate counterexamples:
	//    - Dates: 2026-05-12 vs 2026-05-13 (must NOT merge)
	//    - Negations: 不得 vs 应当; 未完成 vs 已完成 (must NOT merge)
	//    - Numbers: 1.5 vs 15 (must NOT merge)
	//    - Checkboxes: ☑ vs ☐ (must stay plain verbatim text, never merged)
	//    - Conflict / uncertain / table / scope_only (must stay plain verbatim text)
	//    - Cross-file identical sentence (must NEVER merge file 1 with file 2)
	rows := []M{
		// Non-contract delivery rows with repeated boilerplate MUST NEVER be
		// rewritten or have their "text" key removed (preserves test_section_synthesis.py).
		{"unit": 1, "slot": 1, "file": 1, "contract": false, "text": "交付文件记录1：" + boilerplate + boilerplate},
		{"unit": 10, "slot": 2, "file": 1, "contract": false, "text": "交付文件记录2：" + boilerplate + boilerplate},
		{"unit": 2, "slot": 3, "file": 2, "contract": true, "text": "第一条 服务日期为2026-05-12，乙方应当按期完成巡检并确认已完成验收，响应阈值1.5小时。" + boilerplate + boilerplate},
		{"unit": 3, "slot": 4, "file": 2, "contract": true, "text": "第二条 服务日期为2026-05-13，乙方不得延期完成巡检且未完成验收不予付款，响应阈值15小时。" + boilerplate + boilerplate},
		{"unit": 4, "slot": 5, "file": 2, "contract": true, "text": "第三条 勾选核验：☑ 已签署确认单。" + boilerplate + boilerplate},
		{"unit": 5, "slot": 6, "file": 2, "contract": true, "text": "第四条 勾选核验：☐ 已签署确认单。" + boilerplate + boilerplate},
		{"unit": 6, "slot": 7, "file": 2, "contract": true, "conflict": true, "text": "第五条 冲突反例ZX91。" + boilerplate + boilerplate},
		{"unit": 7, "slot": 8, "file": 2, "contract": true, "uncertain": true, "text": "第六条 疑点条款。" + boilerplate + boilerplate},
		{"unit": 8, "slot": 9, "file": 2, "contract": true, "table": M{"id": "t1", "row": 1, "kind": "ledger"}, "text": "序号 | 条款 | TBL77\n" + boilerplate + boilerplate},
		{"unit": 9, "slot": 10, "file": 2, "contract": true, "scope_only": true, "text": "第七条 范围说明。" + boilerplate + boilerplate},
	}
	body := M{
		"task":           "strict_synthesis_section",
		"file_inventory": files,
		"evidence":       rows,
	}
	wire, wirePrompt, shared := shareSectionClauses(body, sectionPrompt)
	if !shared {
		t.Fatal("expected shareSectionClauses to activate on repeated >=32-rune exact sentences")
	}
	if !strings.Contains(wirePrompt, sectionClausePrompt) {
		t.Fatal("expected sectionClausePrompt appended when shared_clauses is active")
	}
	if len(pack(wire))+len(wirePrompt) >= len(pack(body))+len(sectionPrompt) {
		t.Fatalf("expected net wire size decrease: after=%d >= before=%d", len(pack(wire))+len(wirePrompt), len(pack(body))+len(sectionPrompt))
	}

	// Round-trip through JSON just like real HTTP wire transmission.
	wireParsed := unpack(pack(wire))
	sc := object(wireParsed["shared_clauses"])
	if sc["1"] != nil {
		t.Fatalf("file 1 appeared only once and must NEVER merge with file 2's pool: %+v", sc)
	}
	pool2Raw, ok := sc["2"].([]any)
	if !ok || len(pool2Raw) != 1 || pool2Raw[0] != boilerplate {
		t.Fatalf("expected shared_clauses[2] to contain ONLY exact repeated boilerplate, got %+v", sc["2"])
	}
	pool2 := []string{pool2Raw[0].(string)}

	wireRows := maps(wireParsed["evidence"])
	if len(wireRows) != len(rows) {
		t.Fatalf("row count mismatch: got %d want %d", len(wireRows), len(rows))
	}
	// Verify EVERY slot reconstructs 100% byte-for-byte identically to original text.
	for i, wr := range wireRows {
		got, ok := reconstructSectionSlotText(wr, sc)
		if !ok {
			t.Fatalf("slot %d failed reconstruction: %+v", i+1, wr)
		}
		want := str(rows[i], "text")
		if got != want {
			t.Fatalf("slot %d byte-exact round-trip mismatch:\n got=%q\nwant=%q", i+1, got, want)
		}
	}
	// Verify near-duplicate unique sentences stay inline verbatim and NEVER enter shared_clauses.
	for _, mustStayInline := range []string{"2026-05-12", "2026-05-13", "应当", "不得", "已完成", "未完成", "1.5小时", "15小时"} {
		for _, pooled := range pool2 {
			if strings.Contains(pooled, mustStayInline) {
				t.Fatalf("near-duplicate token %q erroneously entered shared_clauses pool: %q", mustStayInline, pooled)
			}
		}
	}
	// Verify file 1 (delivery rows even with repeats), checkboxes (☑/☐), conflict, uncertain, table, and scope_only remain plain "text".
	for _, idx := range []int{0, 1, 4, 5, 6, 7, 8, 9} {
		if wireRows[idx]["text_parts"] != nil || str(wireRows[idx], "text") != str(rows[idx], "text") {
			t.Fatalf("row %d must stay plain verbatim text, got %+v", idx+1, wireRows[idx])
		}
	}

	// Verify pure near-duplicate corpus (same length/structure, differing ONLY in date/negation/number/checkbox) NEVER merges!
	nearDupRows := []M{
		{"unit": 1, "slot": 1, "file": 2, "contract": true, "text": "合同约定服务截止日期为2026-05-12，乙方应当按期提交全部月度运维巡检验收报告且已完成签认，响应时限不超过1.5小时。"},
		{"unit": 2, "slot": 2, "file": 2, "contract": true, "text": "合同约定服务截止日期为2026-05-13，乙方不得逾期提交全部月度运维巡检验收报告且未完成签认，响应时限不超过15小时。"},
		{"unit": 3, "slot": 3, "file": 2, "contract": true, "text": "合同约定验收勾选状态：☑ 已完成全部现场核验并提交签章回执供甲方留存备查。"},
		{"unit": 4, "slot": 4, "file": 2, "contract": true, "text": "合同约定验收勾选状态：☐ 已完成全部现场核验并提交签章回执供甲方留存备查。"},
	}
	_, _, nearShared := shareSectionClauses(M{"file_inventory": files, "evidence": nearDupRows}, sectionPrompt)
	if nearShared {
		t.Fatal("near-duplicate clauses differing in date/negation/number/checkbox must NEVER merge!")
	}
}

func TestStage3PulledContractUnitsAdjacentExceptionAndSupplement(t *testing.T) {
	cases := []struct {
		name      string
		page21Txt string
	}{
		{"adjacent_clause21_exception", "第二十一条 除外说明：前条约定的演练频次在电力检修期间不适用。QA21EX"},
		{"adjacent_clause21_supplement", "第二十一条 补充协议：前条演练频次调整为每季度一次，以本补充协议为准。QA21EX"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			set, points := buildScale17Plus1Fixture()
			contractPage := 0
			for i := range set.passages {
				if !set.passages[i].contract {
					continue
				}
				contractPage++
				switch contractPage {
				case 20:
					set.passages[i].text = "第二十条 应急演练频次为每半年一次。QA20KEY"
					set.passages[i].seg["text"] = set.passages[i].text
					set.reviewFacts[i].original = set.passages[i]
				case 21:
					set.passages[i].text = tc.page21Txt
					set.passages[i].seg["text"] = set.passages[i].text
					set.reviewFacts[i].original = set.passages[i]
				}
			}
			ledger := buildContractLedger("owner-u", set, nil)
			// Mark ONLY unit 66 (contract page 20, 0-based index 65) as 'S'; all others 'N'.
			marks := make([]byte, len(set.reviewFacts))
			for i := range marks {
				marks[i] = 'N'
			}
			marks[65] = 'S'

			pulled := stage3PulledContractUnits(ledger, points[5], set, nil, marks)
			if !slices.Contains(pulled, 66) || !slices.Contains(pulled, 67) {
				t.Fatalf("expected stage3PulledContractUnits to pull BOTH unit 66 (QA20KEY) and unit 67 (QA21EX), got %v", pulled)
			}

			// Verify ordinary non-exception/non-supplement distinct-clause N neighbor
			// (e.g. unit 48 = Clause 2 marked S; unit 49 = Clause 3 ordinary N) is NOT blindly pulled.
			marksOrdinary := make([]byte, len(set.reviewFacts))
			for i := range marksOrdinary {
				marksOrdinary[i] = 'N'
			}
			marksOrdinary[47] = 'S' // unit 48 = contract page 2 ("第二条 ...")
			pulledOrd := stage3PulledContractUnits(ledger, points[1], set, nil, marksOrdinary)
			if !slices.Contains(pulledOrd, 48) {
				t.Fatalf("expected S-marked unit 48 pulled, got %v", pulledOrd)
			}
			if slices.Contains(pulledOrd, 47) || slices.Contains(pulledOrd, 49) {
				t.Fatalf("ordinary non-exception N neighbors 47/49 should not be blindly pulled for plain S unit 48, got %v", pulledOrd)
			}

			// Verify compactDeliveryLedgerPayload stays compact while retaining keys & links.
			compact, runes := compactDeliveryLedgerPayload(ledger)
			if compact == nil || runes <= 0 || runes >= ledger.PrefixRunes {
				t.Fatalf("expected compactDeliveryLedgerPayload to reduce delivery prefix runes: compact=%d full=%d", runes, ledger.PrefixRunes)
			}
			if str(compact, "ledger_key") != ledger.Key || compact["contract_files"] == nil || compact["clause_anchors"] == nil {
				t.Fatalf("compactDeliveryLedgerPayload missing required metadata: %+v", compact)
			}
		})
	}
}
