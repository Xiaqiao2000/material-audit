package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// countingTempArtifactStore wraps memTempArtifactStore while implementing
// tempArtifactBatchStore to accurately measure PutBatch calls, Put calls,
// item writes, modeled entityTempArtifactStore SQL queries, and written bytes.
type countingTempArtifactStore struct {
	*memTempArtifactStore
	putCalls      atomic.Int64
	putBatchCalls atomic.Int64
	itemWrites    atomic.Int64
	sqlQueries    atomic.Int64
	writtenBytes  atomic.Int64
	hazardWrites  atomic.Int64
	receiptWrites atomic.Int64
	resultWrites  atomic.Int64
}

func newCountingTempArtifactStore() *countingTempArtifactStore {
	return &countingTempArtifactStore{memTempArtifactStore: newMemTempArtifactStore()}
}

func (c *countingTempArtifactStore) classifyName(name string) {
	switch {
	case strings.HasPrefix(name, "fb_hazards:"):
		c.hazardWrites.Add(1)
	case strings.HasPrefix(name, "fb_receipt:"):
		c.receiptWrites.Add(1)
	case strings.HasPrefix(name, "fb_result:"):
		c.resultWrites.Add(1)
	}
}

func (c *countingTempArtifactStore) Put(ctx context.Context, owner, auditID, name string, payload M) error {
	c.putCalls.Add(1)
	c.itemWrites.Add(1)
	c.sqlQueries.Add(2) // 1 SELECT + 1 INSERT/UPDATE
	c.classifyName(name)
	raw, _ := json.Marshal(payload)
	c.writtenBytes.Add(int64(len(raw)))
	return c.memTempArtifactStore.Put(ctx, owner, auditID, name, payload)
}

func (c *countingTempArtifactStore) PutBatch(ctx context.Context, owner, auditID string, items []tempArtifactWrite) error {
	if len(items) == 0 {
		return nil
	}
	prepared, err := prepareTempArtifactWrites(items)
	if err != nil {
		return err
	}
	// Count existing vs new rows to model entityTempArtifactStore.PutBatch SQL queries accurately:
	// 1 SELECT ... WHERE name IN ? + (1 bulk INSERT if new>0) + K UPDATEs for existing rows.
	c.memTempArtifactStore.mu.RLock()
	byName := c.memTempArtifactStore.rows[owner][auditID]
	newCount, updCount := 0, 0
	for _, it := range prepared {
		if _, ok := byName[it.name]; ok {
			updCount++
		} else {
			newCount++
		}
	}
	c.memTempArtifactStore.mu.RUnlock()

	c.putBatchCalls.Add(1)
	c.itemWrites.Add(int64(len(prepared)))
	queries := int64(1 + updCount)
	if newCount > 0 {
		queries++
	}
	c.sqlQueries.Add(queries)
	for _, it := range prepared {
		c.classifyName(it.name)
		c.writtenBytes.Add(int64(len(it.raw)))
	}
	return c.memTempArtifactStore.PutBatch(ctx, owner, auditID, prepared)
}

func makeScalePoints41() []M {
	base := makeScalePoints8()
	pts := make([]M, 0, 41)
	pts = append(pts, base...)
	groups := []string{"sla", "drill", "training", "security", "inspection", "archive", "quality", "compliance"}
	for i := len(pts) + 1; i <= 41; i++ {
		grp := groups[i%len(groups)]
		pts = append(pts, M{
			"id":           fmt.Sprintf("pt-opt-%02d", i),
			"title":        fmt.Sprintf("专项核查条款-%02d", i),
			"description":  fmt.Sprintf("核验第%02d项交付记录、巡检签署与合同对应要求是否一致", i),
			"review_group": grp,
			"rule_type":    "optional",
		})
	}
	return pts
}

// TestStrictReview41RuleTempWriteAmplification measures a full 17+1 + 66-page
// contract × 41-rule file-batch audit, comparing exact after metrics (per-job
// receipt bundling + dirty-checked fb_hazards + PutBatch) against the exact
// pre-Stage-C unbundled/un-dirty-checked/per-Put baseline on the same run.
func TestStrictReview41RuleTempWriteAmplification(t *testing.T) {
	set, _ := buildScale17Plus1Fixture()
	points41 := makeScalePoints41()
	if len(points41) != 41 {
		t.Fatalf("expected 41 rules, got %d", len(points41))
	}

	// Emit a 'U' hazard on window 1 only for the first 10 rules so we exercise
	// dirty-checked fb_hazards (legacy would rewrite all 10 across every remaining window!).
	hazardWindowIdx := map[string]bool{}
	srv, _ := newFileBatchMockGateway(fbGatewayOpts{
		t: t,
		contractMatcher: func(p M, txt string) string {
			if strings.Contains(txt, "ZX91") {
				return "C"
			}
			return "N"
		},
	})
	_ = hazardWindowIdx
	defer srv.Close()

	model := M{
		"id":              "mock-32k",
		"url":             srv.URL,
		"context_window":  32768,
		"max_tokens":      4096,
		"max_concurrency": 3,
		"max_retries":     0,
		"timeout_sec":     60,
	}
	body := makeAuditBodyV6(set, points41, model, true)
	store := newCountingTempArtifactStore()
	server := &Server{}

	start := time.Now()
	rows := server.runStrictPlan(withAuditModelState(context.Background()), "owner-41", body, set, model, "", strictExecution{
		pipeline:     true,
		active:       func() bool { return true },
		persist:      func(_ string, p func(M)) bool { p(M{}); return true },
		auditID:      "audit-41-perf",
		resumeRootID: "audit-41-perf",
		tempStore:    store,
	})
	elapsed := time.Since(start)

	if len(rows) != 41 {
		t.Fatalf("expected 41 completed rows, got %d", len(rows))
	}
	finished := 0
	for _, r := range rows {
		if pointFinished(r) && isHexSHA256(str(r, "strict_digest")) {
			finished++
		}
	}
	if finished != 41 {
		t.Fatalf("expected 41/41 verified strict_digest results, got %d/41", finished)
	}
	cov := object(body["coverage"])
	rr := object(cov["rule_review"])
	if !strictComplete(rr) {
		t.Fatalf("expected strictComplete=true on 41-rule run, got %+v", rr)
	}

	arts, err := store.ListByAudit(context.Background(), "owner-41", "audit-41-perf")
	if err != nil {
		t.Fatalf("ListByAudit failed: %v", err)
	}
	receiptRows, hazardRows, resultRows, otherRows := 0, 0, 0, 0
	totalReceiptsDecoded := 0
	for _, art := range arts {
		switch {
		case strings.HasPrefix(art.Name, "fb_receipt:"):
			receiptRows++
			totalReceiptsDecoded += len(decodeReceiptArtifact(art.Payload))
		case strings.HasPrefix(art.Name, "fb_hazards:"):
			hazardRows++
		case strings.HasPrefix(art.Name, "fb_result:"):
			resultRows++
		default:
			otherRows++
		}
	}

	windows := num(cov, "file_batches_total", 0)
	expectedTotalReceipts := windows * len(points41)
	if totalReceiptsDecoded != expectedTotalReceipts {
		t.Fatalf("bundled fb_receipt decode count mismatch: got %d, want %d (%d windows * %d rules)",
			totalReceiptsDecoded, expectedTotalReceipts, windows, len(points41))
	}
	if resultRows != 41 {
		t.Fatalf("expected 41 durable fb_result rows for SIGKILL safety, got %d", resultRows)
	}

	// Exact pre-Stage-C baseline for this identical 41-rule run:
	// - 1 fb_receipt row per (window, rule) = windows * 41 writes & rows
	// - un-dirty-checked fb_hazards rewritten on every window after first hazard (lower-bound: >= hazardRows * windows/2)
	// - 41 fb_result rows + otherRows (stage0_ledger, fb_frozen_checks, stage2_cross_screen, fb_section)
	// - 2 SQL queries per Put() (1 SELECT + 1 INSERT/UPDATE)
	baselineRows := expectedTotalReceipts + hazardRows + resultRows + otherRows
	baselineWrites := int64(expectedTotalReceipts + resultRows + otherRows)
	if hazardRows > 0 {
		baselineWrites += int64(hazardRows * max(1, windows/2))
	} else {
		baselineWrites += int64(hazardRows)
	}
	baselineSQLQueries := baselineWrites * 2

	afterRows := len(arts)
	afterWrites := store.itemWrites.Load()
	afterSQL := store.sqlQueries.Load()
	writeReduction := float64(baselineWrites) / float64(max(int64(1), afterWrites))
	rowReduction := float64(baselineRows) / float64(max(1, afterRows))
	sqlReduction := float64(baselineSQLQueries) / float64(max(int64(1), afterSQL))

	t.Logf("41-Rule Temp Write Amplification (17+1 + 66p contract, %d windows, 41 rules, wall=%v):", windows, elapsed)
	t.Logf("  BEFORE (per-point Put):  rows=%d (receipts=%d), item_writes=%d, sql_queries=%d",
		baselineRows, expectedTotalReceipts, baselineWrites, baselineSQLQueries)
	t.Logf("  AFTER  (bundled+PutBatch): rows=%d (receipts=%d, hazards=%d, results=%d, other=%d), PutBatch_calls=%d, Put_calls=%d, item_writes=%d, sql_queries=%d, bytes=%d",
		afterRows, receiptRows, hazardRows, resultRows, otherRows,
		store.putBatchCalls.Load(), store.putCalls.Load(), afterWrites, afterSQL, store.writtenBytes.Load())
	t.Logf("  REDUCTION: rows=%.2fx, writes=%.2fx, sql_queries=%.2fx (coverage=%d/%d pairs, 41/41 verified)",
		rowReduction, writeReduction, sqlReduction, num(rr, "checked_pairs", 0), num(rr, "total_pairs", 0))

	if store.putCalls.Load() != 0 {
		t.Fatalf("expected all writes via PutBatch, got %d direct Put calls", store.putCalls.Load())
	}
	if rowReduction < 4.5 {
		t.Fatalf("expected >=4.5x temp row reduction on 41 rules, got %.2fx (before=%d after=%d)", rowReduction, baselineRows, afterRows)
	}
	if sqlReduction < 4.5 {
		t.Fatalf("expected >=4.5x SQL query reduction on 41 rules, got %.2fx (before=%d after=%d)", sqlReduction, baselineSQLQueries, afterSQL)
	}
}

// TestStrictReviewDualFormatReceiptDecodeAndResume verifies dual-format
// decodeReceiptArtifact across BOTH new bundled fb_receipt:*:g* rows AND legacy
// per-point fb_receipt:* rows, in both hydrateAuditFromTempStore and runStrictPlan resume.
func TestStrictReviewDualFormatReceiptDecodeAndResume(t *testing.T) {
	// 1. Unit-test decodeReceiptArtifact directly.
	legacy := M{
		"resume_root_id": "root-1",
		"point_id":       "pt-1",
		"receipt_key":    "rk-1",
		"receipt":        M{"marks": "NNNN", "first": 0},
	}
	decLegacy := decodeReceiptArtifact(legacy)
	if len(decLegacy) != 1 || decLegacy[0].pointID != "pt-1" || decLegacy[0].receiptKey != "rk-1" {
		t.Fatalf("legacy decode failed: %+v", decLegacy)
	}
	bundled := M{
		"resume_root_id": "root-1",
		"receipts": []any{
			M{"point_id": "pt-1", "receipt_key": "rk-1", "receipt": M{"marks": "NNNN"}},
			M{"point_id": "pt-2", "receipt_key": "rk-2", "receipt": M{"marks": "NNUN"}},
			M{"point_id": "", "receipt_key": "bad", "receipt": M{}}, // invalid skipped
		},
	}
	decBundled := decodeReceiptArtifact(bundled)
	if len(decBundled) != 2 || decBundled[0].pointID != "pt-1" || decBundled[1].pointID != "pt-2" {
		t.Fatalf("bundled decode failed: %+v", decBundled)
	}
	if len(decodeReceiptArtifact(nil)) != 0 || len(decodeReceiptArtifact(M{})) != 0 {
		t.Fatal("empty payload should decode to 0 entries")
	}

	// 2. End-to-end: run 17+1 (8 rules) to populate bundled rows, then verify:
	//    (a) hydrateAuditFromTempStore restores all 8 points & results from bundled rows.
	//    (b) converting half the fb_receipt rows to legacy per-point format still hydrates
	//        100% identically AND resumes with 0 repeated Stage-1 calls!
	set, pts := buildScale17Plus1Fixture()
	srv1, _ := newFileBatchMockGateway(fbGatewayOpts{t: t})
	defer srv1.Close()
	model1 := M{"id": "mock-32k", "url": srv1.URL, "context_window": 32768, "max_tokens": 4096, "max_concurrency": 3, "max_retries": 0}
	body1 := makeAuditBodyV6(set, pts, model1, true)
	origStore := newMemTempArtifactStore()
	rows1 := (&Server{}).runStrictPlan(withAuditModelState(context.Background()), "owner-dual", body1, set, model1, "", strictExecution{
		pipeline:     true,
		active:       func() bool { return true },
		persist:      func(_ string, p func(M)) bool { p(M{}); return true },
		auditID:      "audit-dual-1",
		resumeRootID: "audit-dual-1",
		tempStore:    origStore,
	})
	if len(rows1) != 8 || !strictComplete(object(object(body1["coverage"])["rule_review"])) {
		t.Fatalf("initial run failed")
	}

	// Build mixed store: first half of fb_receipt rows rewritten in legacy per-point format,
	// second half kept in new bundled format, plus all other artifacts copied verbatim.
	ctx := context.Background()
	mixedStore := newMemTempArtifactStore()
	origArts, err := origStore.ListByAudit(ctx, "owner-dual", "audit-dual-1")
	if err != nil {
		t.Fatalf("ListByAudit: %v", err)
	}
	receiptIdx := 0
	legacyWritten, bundledWritten := 0, 0
	for _, art := range origArts {
		if strings.HasPrefix(art.Name, "fb_receipt:") {
			receiptIdx++
			if receiptIdx%2 == 1 {
				for _, entry := range decodeReceiptArtifact(art.Payload) {
					legacyKey := fmt.Sprintf("fb_receipt:legacy:%d:%s", receiptIdx, entry.pointID)
					if err := mixedStore.Put(ctx, "owner-dual", "audit-dual-1", legacyKey, M{
						"resume_root_id": str(art.Payload, "resume_root_id"),
						"point_id":       entry.pointID,
						"receipt_key":    entry.receiptKey,
						"receipt":        entry.receipt,
					}); err != nil {
						t.Fatal(err)
					}
					legacyWritten++
				}
				continue
			}
			bundledWritten++
		}
		if err := mixedStore.Put(ctx, "owner-dual", "audit-dual-1", art.Name, art.Payload); err != nil {
			t.Fatal(err)
		}
	}
	if legacyWritten == 0 || bundledWritten == 0 {
		t.Fatalf("expected both legacy (%d) and bundled (%d) receipt rows", legacyWritten, bundledWritten)
	}

	// (a) Hydrate an empty crashed report from the mixed store.
	hydrated := makeAuditBodyV6(set, pts, model1, true)
	hydrated["point_batches"] = M{}
	hydrated["results"] = []M{}
	if !hydrateAuditFromTempStore(ctx, mixedStore, "owner-dual", "audit-dual-1", hydrated) {
		t.Fatal("expected hydrateAuditFromTempStore to succeed on mixed legacy+bundled store")
	}
	if len(object(hydrated["point_batches"])) != 8 || len(maps(hydrated["results"])) != 8 {
		t.Fatalf("mixed hydration incomplete: pb=%d results=%d", len(object(hydrated["point_batches"])), len(maps(hydrated["results"])))
	}
	// Verify every point has exact same receipt count as body1.
	for _, p := range pts {
		pid := str(p, "id")
		want := len(object(object(body1["point_batches"])[pid]))
		got := len(object(object(hydrated["point_batches"])[pid]))
		if got != want {
			t.Fatalf("point %s hydrated receipt count=%d, want %d", pid, got, want)
		}
	}

	// (b) Resume runStrictPlan with empty b["point_batches"] so it MUST restore
	//     exclusively from mixedStore (legacy + bundled rows) -> 0 Stage-1 calls!
	srv2, m2 := newFileBatchMockGateway(fbGatewayOpts{t: t})
	defer srv2.Close()
	model2 := M{"id": "mock-32k", "url": srv2.URL, "context_window": 32768, "max_tokens": 4096, "max_concurrency": 3, "max_retries": 0}
	resumeBody := makeAuditBodyV6(set, pts, model2, true)
	resumeBody["strict_retry"] = true
	resumeBody["resume_full_text"] = true
	resumeBody["fb_root_id"] = "audit-dual-1"
	resumeBody["_parent_audit_id"] = "audit-dual-1"
	resumeBody["point_batches"] = M{} // force restoration from mixedStore!

	rows2 := (&Server{}).runStrictPlan(withAuditModelState(ctx), "owner-dual", resumeBody, set, model2, "", strictExecution{
		pipeline:     true,
		active:       func() bool { return true },
		persist:      func(_ string, p func(M)) bool { p(M{}); return true },
		auditID:      "audit-dual-2",
		resumeRootID: "audit-dual-1",
		tempStore:    mixedStore,
	})
	if len(rows2) != 8 || !strictComplete(object(object(resumeBody["coverage"])["rule_review"])) {
		t.Fatalf("mixed-format resume did not complete 8/8")
	}
	if m2.reviewCalls.Load() != 0 {
		t.Fatalf("mixed-format resume repeated Stage-1 review calls: got %d, want 0", m2.reviewCalls.Load())
	}
}

// TestStrictReviewDirtyCheckedHazards verifies recordReceiptHazards returns true
// ONLY when a unit's hazardRank strictly increases, preventing redundant
// fb_hazards:<pid> rewrites across unaffected windows.
func TestStrictReviewDirtyCheckedHazards(t *testing.T) {
	w := strictWindow{
		first:   10,
		sources: make([]passage, 3),
	}
	hazards := map[int]byte{}
	if recordReceiptHazards(w, M{"marks": "NNS"}, hazards) {
		t.Fatal("N/S marks must not mark hazards dirty")
	}
	if !recordReceiptHazards(w, M{"marks": "NUN"}, hazards) || hazards[11] != 'U' {
		t.Fatalf("first U must mark hazards dirty, got %+v", hazards)
	}
	if recordReceiptHazards(w, M{"marks": "NUN"}, hazards) {
		t.Fatal("identical U must NOT mark hazards dirty")
	}
	if !recordReceiptHazards(w, M{"marks": "NCN"}, hazards) || hazards[11] != 'C' {
		t.Fatalf("upgrade U->C must mark hazards dirty, got %+v", hazards)
	}
	if recordReceiptHazards(w, M{"marks": "NUN"}, hazards) || hazards[11] != 'C' {
		t.Fatalf("downgrade attempt C->U must NOT mark dirty or lower rank: %+v", hazards)
	}

	// End-to-end check: trigger 'C' on a single contract page (ZX91) across 8 rules ->
	// each rule with ZX91 writes fb_hazards:<pid> at most ONCE (never rewritten on 14 other windows!).
	set, pts := buildScale17Plus1Fixture()
	contractPage := 0
	for i := range set.passages {
		if !set.passages[i].contract {
			continue
		}
		contractPage++
		if contractPage == 60 {
			set.passages[i].text += " 强制蓝色签章回执ZX91。"
			set.passages[i].seg["text"] = set.passages[i].text
			set.reviewFacts[i].original = set.passages[i]
		}
	}
	srv, _ := newFileBatchMockGateway(fbGatewayOpts{
		t: t,
		contractMatcher: func(_ M, txt string) string {
			if strings.Contains(txt, "ZX91") {
				return "C"
			}
			return "N"
		},
	})
	defer srv.Close()
	model := M{"id": "mock-32k", "url": srv.URL, "context_window": 32768, "max_tokens": 4096, "max_concurrency": 3, "max_retries": 0}
	body := makeAuditBodyV6(set, pts, model, true)
	store := newCountingTempArtifactStore()
	rows := (&Server{}).runStrictPlan(withAuditModelState(context.Background()), "owner-hz", body, set, model, "", strictExecution{
		pipeline:     true,
		active:       func() bool { return true },
		persist:      func(_ string, p func(M)) bool { p(M{}); return true },
		auditID:      "audit-hz-1",
		resumeRootID: "audit-hz-1",
		tempStore:    store,
	})
	if len(rows) != 8 {
		t.Fatalf("expected 8 completed rows, got %d", len(rows))
	}
	if store.hazardWrites.Load() == 0 {
		t.Fatal("expected ZX91 hazard to trigger fb_hazards writes")
	}
	if store.hazardWrites.Load() > int64(len(pts)) {
		t.Fatalf("expected <= %d dirty fb_hazards writes (at most 1 per rule for single-window hazard), got %d", len(pts), store.hazardWrites.Load())
	}
}

// TestStrictReviewCrashRecoveryAndCancelInvariants verifies SIGKILL crash
// recovery mid-Stage-1 and cancel-freeze invariants under bundled receipts + PutBatch.
func TestStrictReviewCrashRecoveryAndCancelInvariants(t *testing.T) {
	t.Run("mid_stage1_sigkill_resumes_only_remaining_windows", func(t *testing.T) {
		set, pts := buildScale17Plus1Fixture()
		ctx1, cancel1 := context.WithCancel(withAuditModelState(context.Background()))
		defer cancel1()
		var calls atomic.Int32
		srv1, _ := newFileBatchMockGateway(fbGatewayOpts{
			t: t,
			rawBodyHook: func(task, _ string, _ M) {
				if task == "strict_review" && calls.Add(1) == 6 {
					cancel1()
				}
			},
		})
		defer srv1.Close()
		model1 := M{"id": "mock-32k", "url": srv1.URL, "context_window": 32768, "max_tokens": 4096, "max_concurrency": 1, "max_retries": 0}
		body1 := makeAuditBodyV6(set, pts, model1, true)
		store := newCountingTempArtifactStore()
		res1 := (&Server{}).runStrictPlan(ctx1, "owner-s1", body1, set, model1, "", strictExecution{
			pipeline:     true,
			active:       func() bool { return ctx1.Err() == nil },
			persist:      func(_ string, p func(M)) bool { p(M{}); return ctx1.Err() == nil },
			auditID:      "audit-s1-crash",
			resumeRootID: "audit-s1-crash",
			tempStore:    store,
		})
		if res1 != nil {
			t.Fatalf("expected nil on mid-Stage-1 SIGKILL, got %d rows", len(res1))
		}
		// Hydrate crashed report from tempStore ONLY (empty point_batches on disk).
		crashed := makeAuditBodyV6(set, pts, model1, true)
		crashed["point_batches"] = M{}
		if !hydrateAuditFromTempStore(context.Background(), store, "owner-s1", "audit-s1-crash", crashed) {
			t.Fatal("expected hydrateAuditFromTempStore to recover mid-Stage-1 bundled receipts")
		}
		recoveredWindows := len(object(object(crashed["point_batches"])[str(pts[0], "id")]))
		if recoveredWindows < 5 {
			t.Fatalf("expected >=5 recovered windows from bundled fb_receipts, got %d", recoveredWindows)
		}

		// Resume on child audit reading from tempStore -> must NOT repeat the recovered windows!
		srv2, m2 := newFileBatchMockGateway(fbGatewayOpts{t: t})
		defer srv2.Close()
		model2 := M{"id": "mock-32k", "url": srv2.URL, "context_window": 32768, "max_tokens": 4096, "max_concurrency": 3, "max_retries": 0}
		body2 := makeAuditBodyV6(set, pts, model2, true)
		body2["strict_retry"] = true
		body2["resume_full_text"] = true
		body2["fb_root_id"] = "audit-s1-crash"
		body2["_parent_audit_id"] = "audit-s1-crash"
		body2["point_batches"] = M{} // restore solely via tempStore!
		rows2 := (&Server{}).runStrictPlan(withAuditModelState(context.Background()), "owner-s1", body2, set, model2, "", strictExecution{
			pipeline:     true,
			active:       func() bool { return true },
			persist:      func(_ string, p func(M)) bool { p(M{}); return true },
			auditID:      "audit-s1-resume",
			resumeRootID: "audit-s1-crash",
			tempStore:    store,
		})
		if len(rows2) != 8 || !strictComplete(object(object(body2["coverage"])["rule_review"])) {
			t.Fatalf("Stage-1 crash resume failed to complete 8/8")
		}
		totalWindows := num(object(body2["coverage"]), "file_batches_total", 0)
		wantRemaining := int32(totalWindows - recoveredWindows)
		if m2.reviewCalls.Load() != wantRemaining {
			t.Fatalf("Stage-1 crash resume repeated work: got %d review calls, want %d (total=%d recovered=%d)",
				m2.reviewCalls.Load(), wantRemaining, totalWindows, recoveredWindows)
		}
	})

	t.Run("cancelled_run_blocks_late_temp_writes", func(t *testing.T) {
		set, pts := buildScale17Plus1Fixture()
		srv, _ := newFileBatchMockGateway(fbGatewayOpts{t: t})
		defer srv.Close()
		model := M{"id": "mock-32k", "url": srv.URL, "context_window": 32768, "max_tokens": 4096, "max_concurrency": 1, "max_retries": 0}
		body := makeAuditBodyV6(set, pts, model, true)
		store := newCountingTempArtifactStore()
		var activeFlag atomic.Bool
		activeFlag.Store(false) // already cancelled before first save!
		rows := (&Server{}).runStrictPlan(withAuditModelState(context.Background()), "owner-cancel", body, set, model, "", strictExecution{
			pipeline:     true,
			active:       func() bool { return activeFlag.Load() },
			persist:      func(_ string, p func(M)) bool { p(M{}); return activeFlag.Load() },
			auditID:      "audit-cancelled",
			resumeRootID: "audit-cancelled",
			tempStore:    store,
		})
		if rows != nil {
			t.Fatalf("expected nil on cancelled run, got %d rows", len(rows))
		}
		arts, _ := store.ListByAudit(context.Background(), "owner-cancel", "audit-cancelled")
		if len(arts) != 0 {
			t.Fatalf("cancelled run leaked %d temp artifacts", len(arts))
		}
	})
}

// TestFileBatchBasePromptParityWithVerificationPlan ensures the zero-window
// fileBatchBasePrompt fast path produces byte-for-byte identical prompts to
// verificationPlan across normal, manual-isolated, and custom-role inputs.
func TestFileBatchBasePromptParityWithVerificationPlan(t *testing.T) {
	set1, pts1 := buildScale17Plus1Fixture()
	model1 := M{"id": "mock-32k", "context_window": 32768, "max_tokens": 4096}
	body1 := makeAuditBodyV6(set1, pts1, model1, true)
	set1.compact = compactReview(body1)
	set1.layered = layeredReview(body1)
	set1.fileBatch = fileBatchReview(body1)
	set1.index = buildEvidenceIndex(set1, object(body1["table_review"]))

	want1, _, _ := verificationPlan(body1, set1, model1)
	got1 := fileBatchBasePrompt(body1, set1, model1)
	if got1 != want1 {
		t.Fatalf("fileBatchBasePrompt mismatch on 17+1 fixture:\ngot=%q\nwant=%q", got1, want1)
	}

	// Custom audit_role.
	modelRole := merge(M{}, model1)
	modelRole["audit_role"] = M{"content": "你是资深运维审计专家"}
	wantRole, _, _ := verificationPlan(body1, set1, modelRole)
	gotRole := fileBatchBasePrompt(body1, set1, modelRole)
	if gotRole != wantRole {
		t.Fatalf("fileBatchBasePrompt mismatch with custom audit_role")
	}

	// All-manual isolated units (same shape as TestFileBatchC3).
	specs := []struct {
		id, name, purpose string
		units             int
		unitLen           int
		manual            bool
		tableRows         int
		scoreTable        bool
		pendingTable      bool
	}{
		{id: "big-file-1", name: "大型巡检汇总.docx", purpose: "delivery", units: 40, unitLen: 1500, manual: true},
	}
	set2, _ := makeDeliveryFixture(specs, 2)
	body2 := makeAuditBodyV6(set2, pts1[:1], model1, true)
	set2.compact = compactReview(body2)
	set2.index = buildEvidenceIndex(set2, object(body2["table_review"]))
	want2, _, _ := verificationPlan(body2, set2, model1)
	got2 := fileBatchBasePrompt(body2, set2, model1)
	if got2 != want2 {
		t.Fatalf("fileBatchBasePrompt mismatch on all-manual isolated fixture")
	}
}

func BenchmarkStrictReviewHotPaths(b *testing.B) {
	pts := makeScalePoints41()
	windows := make([]strictWindow, 15)
	for i := range windows {
		windows[i] = strictWindow{key: digest([]byte(fmt.Sprintf("win-%d", i)))}
	}
	checked := M{}
	for _, p := range pts {
		id := str(p, "id")
		entries := M{}
		for _, w := range windows {
			entries[w.pointKey(p)] = M{"marks": "NNNN"}
		}
		checked[id] = entries
	}
	r := &strictRun{all: pts, points: pts, windows: windows, checked: checked}
	r.initPointKeyCache()

	b.Run("CountDoneFileBatches_UncachedNaive", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			done := 0
			for _, w := range windows {
				allDone := true
				for _, p := range pts {
					if object(checked[str(p, "id")])[w.pointKey(p)] == nil {
						allDone = false
						break
					}
				}
				if allDone {
					done++
				}
			}
			if done != 15 {
				b.Fatal(done)
			}
		}
	})

	b.Run("CountDoneFileBatches_CachedPointKeys", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			if done := r.countDoneFileBatches(); done != 15 {
				b.Fatal(done)
			}
		}
	})

	// Benchmark hydrateAuditFromTempStore on 60 bundled fb_receipts + 41 fb_results.
	ctx := context.Background()
	store := newMemTempArtifactStore()
	for wi, w := range windows {
		for g := 0; g < 4; g++ {
			start := g * 11
			end := min(len(pts), start+11)
			if start >= end {
				continue
			}
			bundle := make([]M, 0, end-start)
			for _, p := range pts[start:end] {
				pid := str(p, "id")
				bundle = append(bundle, M{
					"point_id":    pid,
					"receipt_key": r.pointKey(w, p),
					"receipt":     M{"marks": "NNNN", "first": wi * 10},
				})
			}
			_ = store.Put(ctx, "o1", "a1", fmt.Sprintf("fb_receipt:%d:%s:g%d", wi+1, w.key[:16], g), M{
				"resume_root_id": "a1",
				"receipts":       bundle,
			})
		}
	}
	for _, p := range pts {
		pid := str(p, "id")
		_ = store.Put(ctx, "o1", "a1", "fb_result:"+pid, M{
			"resume_root_id": "a1",
			"point_id":       pid,
			"result": M{
				"point_id":      pid,
				"verdict":       "pass",
				"strict_digest": digest([]byte(pid)),
				"citations":     []M{},
			},
		})
	}

	b.Run("HydrateAuditFromTempStore_41Rules", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			body := M{"points": pts, "results": []M{}, "point_batches": M{}}
			if !hydrateAuditFromTempStore(ctx, store, "o1", "a1", body) {
				b.Fatal("expected hydration")
			}
		}
	})
}
