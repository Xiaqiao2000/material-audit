package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

// TestStage2CrossScreenBatchDoneCounterParity verifies that stage2_cross_screen
// always persists the exact verified-complete window count (never inflating to
// len(r.windows) on failure, partial completion, or post-revalidation invalidation)
// while keeping the 136-pair (17 deliveries) local cross-screening intact.
func TestStage2CrossScreenBatchDoneCounterParity(t *testing.T) {
	build17Plus1Set := func() (evidenceSet, []M) {
		specs := make([]struct {
			id, name, purpose string
			units             int
			unitLen           int
			manual            bool
			tableRows         int
			scoreTable        bool
			pendingTable      bool
		}, 17)
		for i := 0; i < 17; i++ {
			specs[i] = struct {
				id, name, purpose string
				units             int
				unitLen           int
				manual            bool
				tableRows         int
				scoreTable        bool
				pendingTable      bool
			}{
				id:      fmt.Sprintf("s2-deliv-%02d", i+1),
				name:    fmt.Sprintf("合成交付件%02d_运维巡检记录.docx", i+1),
				purpose: "delivery",
				units:   6,
				unitLen: 260,
			}
		}
		set, _ := makeDeliveryFixture(specs, 24)
		var pts []M
		for _, p := range makeBatchTestPoints() {
			if isMandatoryBatchRule(p) {
				pts = append(pts, p)
			}
		}
		return set, pts
	}

	makeBody := func(set evidenceSet, pts []M, auditID string) M {
		return M{
			"_audit_id":               auditID,
			"review_version":          compactReviewVersion,
			"group_labels":            true,
			"layered_synthesis":       true,
			"shared_evidence_version": sharedEvidenceVersion,
			"file_batch_version":      fileBatchVersion,
			"inspection_clock_check":  true,
			"materials":               set.files,
			"contracts":               set.contracts,
			"points":                  pts,
			"review_stage":            "standard",
			"coverage":                M{"state": "complete", "rule_review": M{"total_units": len(set.reviewFacts)}},
		}
	}

	makeGateway := func(t *testing.T, mode string, failTargetBatch int, failPointCode string) *httptest.Server {
		t.Helper()
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var req M
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			msgs := maps(req["messages"])
			in := unpack(str(msgs[len(msgs)-1], "content"))
			task := str(in, "task")
			if task == "strict_review" {
				if mode == "all_fail" {
					w.WriteHeader(http.StatusInternalServerError)
					_, _ = w.Write([]byte(`{"error":"synthetic failure"}`))
					return
				}
				batchNo := num(in, "batch", 0)
				groups := maps(in["groups"])
				pts := maps(in["points"])
				rows := make([]M, 0, len(pts))
				for _, p := range pts {
					checks := M{}
					for _, g := range groups {
						checks[str(g, "key")] = "N"
					}
					if mode == "partial" && batchNo == failTargetBatch && (str(p, "code") == failPointCode || str(p, "builtin") == failPointCode) {
						// Deliberately omit group A -> fails checks_group_missing on both attempts for this single point/batch.
						delete(checks, str(groups[0], "key"))
					}
					row := M{"checks": checks, "reason": "合成核验完成"}
					if ref := str(p, "point_ref"); ref != "" {
						row["point_ref"] = ref
					} else {
						row["point_id"] = str(p, "id")
					}
					rows = append(rows, row)
				}
				writeGatewayReply(w, false, M{"batch_id": in["batch_id"], "results": rows})
				return
			}
			// Synthesis reply
			writeGatewayReply(w, false, M{
				"review_id": in["review_id"],
				"point_id":  str(object(in["point"]), "id"),
				"verdict":   "pass",
				"reason":    "合成综合核验通过",
				"citations": []any{},
			})
		}))
	}

	runScenario := func(t *testing.T, mode string) (M, *memTempArtifactStore, int) {
		t.Helper()
		set, pts := build17Plus1Set()
		gw := makeGateway(t, mode, 1, "contradiction")
		defer gw.Close()

		s := &Server{runtime: newRuntimeLog(t.TempDir()), key: make([]byte, 32)}
		model := textModelForRun(s.composeModel("owner-s2", Entity{}, M{
			"url": gw.URL, "model_id": "mock-s2", "api_key": uid(),
			"context_window": 32768, "max_tokens": 16384,
			"max_concurrency": 2, "max_retries": 0, "supports_json_mode": true,
			"text_protocol": textStandard,
		}))

		auditID := "audit-s2-" + mode
		b := makeBody(set, pts, auditID)
		store := newMemTempArtifactStore()
		var latestBody string
		exec := strictExecution{
			pipeline:     true,
			auditID:      auditID,
			resumeRootID: auditID,
			tempStore:    store,
			persist: func(body string, _ func(M)) bool {
				if body != "" {
					latestBody = body
				}
				return true
			},
			persistWithTemp: func(body string, temps []tempArtifactWrite, _ func(M)) (bool, error) {
				if len(temps) > 0 {
					prepared, err := prepareTempArtifactWrites(temps)
					if err != nil {
						return false, err
					}
					if err := store.PutBatch(context.Background(), "owner-s2", auditID, prepared); err != nil {
						return false, err
					}
				}
				if body != "" {
					latestBody = body
				}
				return true, nil
			},
		}

		ordered := s.runStrictPlan(context.Background(), "owner-s2", b, set, model, "", exec)
		if len(ordered) != len(pts) {
			t.Fatalf("%s: expected %d ordered results, got %d", mode, len(pts), len(ordered))
		}
		finalBody := unpack(latestBody)
		if finalBody == nil {
			finalBody = b
		}
		totalWin := num(object(finalBody["coverage"]), "file_batches_total", 0)
		if totalWin <= 1 {
			t.Fatalf("%s: expected >1 file batch windows, got %d", mode, totalWin)
		}
		return finalBody, store, totalWin
	}

	assertStage2Temp := func(t *testing.T, label string, store *memTempArtifactStore, auditID string, wantDone, wantTotal int) M {
		t.Helper()
		arts, err := store.ListByAudit(context.Background(), "owner-s2", auditID)
		if err != nil {
			t.Fatalf("%s: ListByAudit failed: %v", label, err)
		}
		for _, art := range arts {
			if art.Name == "stage2_cross_screen" {
				gotDone := num(art.Payload, "file_batches_done", -1)
				gotTotal := num(art.Payload, "file_batches_total", -1)
				gotPairs := num(art.Payload, "compared_pairs", -1)
				if gotDone != wantDone || gotTotal != wantTotal {
					t.Fatalf("%s: stage2_cross_screen file_batches=%d/%d, want %d/%d", label, gotDone, gotTotal, wantDone, wantTotal)
				}
				if gotPairs != 136 {
					t.Fatalf("%s: stage2_cross_screen compared_pairs=%d, want 136 (C(17,2))", label, gotPairs)
				}
				return art.Payload
			}
		}
		t.Fatalf("%s: missing stage2_cross_screen temp artifact", label)
		return nil
	}

	// 1. All Stage-1 windows fail -> stage2_cross_screen must report 0/N (NOT N/N) and keep 136 compared pairs!
	t.Run("all_fail_0_of_N", func(t *testing.T) {
		body, store, totalWin := runScenario(t, "all_fail")
		cov := object(body["coverage"])
		if num(cov, "file_batches_done", -1) != 0 || num(object(cov["rule_review"]), "file_batches_done", -1) != 0 {
			t.Fatalf("expected 0/%d in coverage, got cov=%v rr=%v", totalWin, cov["file_batches_done"], object(cov["rule_review"])["file_batches_done"])
		}
		if num(object(cov["cross_material"]), "compared_pairs", -1) != 136 {
			t.Fatalf("expected 136 compared_pairs, got %v", object(cov["cross_material"])["compared_pairs"])
		}
		assertStage2Temp(t, "all_fail", store, "audit-s2-all_fail", 0, totalWin)

		// Verify crash-recovery hydration from stage2_cross_screen restores 0/N accurately (never leaves nil or inflates).
		crashBody := M{"coverage": M{"cross_material_state": "pending", "rule_review": M{}}}
		hydrateAuditFromTempStore(context.Background(), store, "owner-s2", "audit-s2-all_fail", crashBody)
		if num(object(crashBody["coverage"]), "file_batches_done", -1) != 0 || num(object(crashBody["coverage"]), "file_batches_total", -1) != totalWin {
			t.Fatalf("crash hydration expected 0/%d, got %v/%v", totalWin, object(crashBody["coverage"])["file_batches_done"], object(crashBody["coverage"])["file_batches_total"])
		}
	})

	// 2. Partial success (exact REAL-1224 shape: 1 point misses 1 window -> (N-1)/N) + resume completes to N/N!
	t.Run("partial_success_and_resume_to_full", func(t *testing.T) {
		body, store, totalWin := runScenario(t, "partial")
		cov := object(body["coverage"])
		if num(cov, "file_batches_done", -1) != totalWin-1 {
			t.Fatalf("partial coverage file_batches_done=%v, want %d", cov["file_batches_done"], totalWin-1)
		}
		if num(object(cov["cross_material"]), "compared_pairs", -1) != 136 {
			t.Fatalf("partial compared_pairs=%v, want 136", object(cov["cross_material"])["compared_pairs"])
		}
		assertStage2Temp(t, "partial", store, "audit-s2-partial", totalWin-1, totalWin)

		// Crash-recovery hydration of partial run must preserve (N-1)/N, NOT inflate to N/N.
		crashBody := M{"coverage": M{"cross_material_state": "running", "rule_review": M{}}}
		hydrateAuditFromTempStore(context.Background(), store, "owner-s2", "audit-s2-partial", crashBody)
		if num(object(crashBody["coverage"]), "file_batches_done", -1) != totalWin-1 {
			t.Fatalf("partial hydration inflated file_batches_done to %v, want %d", object(crashBody["coverage"])["file_batches_done"], totalWin-1)
		}

		// Now resume the partial snapshot with a healthy gateway -> must finish missing window and record N/N.
		set, pts := build17Plus1Set()
		gwOK := makeGateway(t, "full", 0, "")
		defer gwOK.Close()
		s := &Server{runtime: newRuntimeLog(t.TempDir()), key: make([]byte, 32)}
		model := textModelForRun(s.composeModel("owner-s2", Entity{}, M{
			"url": gwOK.URL, "model_id": "mock-s2", "api_key": uid(),
			"context_window": 32768, "max_tokens": 16384,
			"max_concurrency": 2, "max_retries": 0, "supports_json_mode": true,
			"text_protocol": textStandard,
		}))
		childID := "audit-s2-resume-child"
		childBody := merge(M{}, body)
		childBody["_audit_id"] = childID
		childBody["_parent_audit_id"] = "audit-s2-partial"
		childBody["fb_root_id"] = "audit-s2-partial"
		childBody["strict_retry"] = true
		childBody["resume_full_text"] = true
		childBody["retry_base"] = pick(body, "points", "results")
		var childLatest string
		childExec := strictExecution{
			pipeline:     true,
			auditID:      childID,
			resumeRootID: "audit-s2-partial",
			tempStore:    store,
			persist: func(raw string, _ func(M)) bool {
				if raw != "" {
					childLatest = raw
				}
				return true
			},
			persistWithTemp: func(raw string, temps []tempArtifactWrite, _ func(M)) (bool, error) {
				if len(temps) > 0 {
					prepared, err := prepareTempArtifactWrites(temps)
					if err != nil {
						return false, err
					}
					if err := store.PutBatch(context.Background(), "owner-s2", childID, prepared); err != nil {
						return false, err
					}
				}
				if raw != "" {
					childLatest = raw
				}
				return true, nil
			},
		}
		ordered := s.runStrictPlan(context.Background(), "owner-s2", childBody, set, model, "", childExec)
		if len(ordered) != len(pts) {
			t.Fatalf("resume expected %d results, got %d", len(pts), len(ordered))
		}
		finalChild := unpack(childLatest)
		if num(object(finalChild["coverage"]), "file_batches_done", -1) != totalWin {
			t.Fatalf("resumed coverage file_batches_done=%v, want %d", object(finalChild["coverage"])["file_batches_done"], totalWin)
		}
		assertStage2Temp(t, "resumed_full", store, childID, totalWin, totalWin)
	})

	// 3. Full success -> N/N in both coverage and stage2_cross_screen, 136 compared pairs.
	t.Run("full_success_N_of_N", func(t *testing.T) {
		body, store, totalWin := runScenario(t, "full")
		cov := object(body["coverage"])
		if num(cov, "file_batches_done", -1) != totalWin {
			t.Fatalf("full coverage file_batches_done=%v, want %d", cov["file_batches_done"], totalWin)
		}
		if num(object(cov["cross_material"]), "compared_pairs", -1) != 136 {
			t.Fatalf("full compared_pairs=%v, want 136", object(cov["cross_material"])["compared_pairs"])
		}
		assertStage2Temp(t, "full", store, "audit-s2-full", totalWin, totalWin)
	})

	// 4. Legacy buggy stage2_cross_screen artifact (25/25) MUST NOT overwrite an authoritative terminal 24/25 snapshot!
	t.Run("legacy_buggy_stage2_temp_never_clobbers_terminal_snapshot", func(t *testing.T) {
		terminalBody := M{
			"coverage": M{
				"file_batches_done":    24,
				"file_batches_total":   25,
				"cross_material_state": "complete",
				"cross_material":       M{"state": "complete", "compared_pairs": 136, "total_pairs": 136},
				"rule_review": M{
					"file_batches_done":    24,
					"file_batches_total":   25,
					"cross_material_state": "complete",
				},
			},
		}
		legacyStore := newMemTempArtifactStore()
		prepared, err := prepareTempArtifactWrites([]tempArtifactWrite{{
			name: "stage2_cross_screen",
			payload: M{
				"file_batches_done":       25,
				"file_batches_total":      25,
				"cross_material_state":    "complete",
				"cross_material_coverage": M{"state": "complete", "compared_pairs": 136, "total_pairs": 136},
			},
		}})
		if err != nil {
			t.Fatal(err)
		}
		if err := legacyStore.PutBatch(context.Background(), "owner-s2", "audit-legacy-24", prepared); err != nil {
			t.Fatal(err)
		}
		hydrateAuditFromTempStore(context.Background(), legacyStore, "owner-s2", "audit-legacy-24", terminalBody)
		cov := object(terminalBody["coverage"])
		rr := object(cov["rule_review"])
		if num(cov, "file_batches_done", -1) != 24 || num(rr, "file_batches_done", -1) != 24 {
			t.Fatalf("legacy stage2_cross_screen overwrote authoritative 24/25 snapshot: cov=%v rr=%v", cov["file_batches_done"], rr["file_batches_done"])
		}
	})

	// 5. Partial retry where an unselected point's inherited receipts fail revalidation in runStage2CrossScreen ->
	//    stage2_cross_screen must reflect the post-invalidation count (0/N), NOT len(r.windows).
	t.Run("retry_revalidation_invalidates_unselected_point_before_stage2_persist", func(t *testing.T) {
		set, allPts := build17Plus1Set()
		var calls atomic.Int32
		gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			var req M
			_ = json.NewDecoder(r.Body).Decode(&req)
			msgs := maps(req["messages"])
			in := unpack(str(msgs[len(msgs)-1], "content"))
			if str(in, "task") == "strict_review" {
				groups := maps(in["groups"])
				pts := maps(in["points"])
				rows := make([]M, 0, len(pts))
				for _, p := range pts {
					checks := M{}
					for _, g := range groups {
						checks[str(g, "key")] = "N"
					}
					row := M{"checks": checks, "reason": "合成核验"}
					if ref := str(p, "point_ref"); ref != "" {
						row["point_ref"] = ref
					} else {
						row["point_id"] = str(p, "id")
					}
					rows = append(rows, row)
				}
				writeGatewayReply(w, false, M{"batch_id": in["batch_id"], "results": rows})
				return
			}
			writeGatewayReply(w, false, M{
				"review_id": in["review_id"],
				"point_id":  str(object(in["point"]), "id"),
				"verdict":   "pass",
				"reason":    "合成综合通过",
				"citations": []any{},
			})
		}))
		defer gw.Close()

		s := &Server{runtime: newRuntimeLog(t.TempDir()), key: make([]byte, 32)}
		model := textModelForRun(s.composeModel("owner-s2", Entity{}, M{
			"url": gw.URL, "model_id": "mock-s2", "api_key": uid(),
			"context_window": 32768, "max_tokens": 16384,
			"max_concurrency": 2, "max_retries": 0, "supports_json_mode": true,
			"text_protocol": textStandard,
		}))

		// Run only 1 selected point while the other 3 unselected points have forged/stale prior conclusions
		// whose strict_digest fails reusableForPoint -> runStage2CrossScreen invalidates their receipts!
		selectedOnly := allPts[:1]
		staleResults := make([]M, 0, len(allPts))
		for _, p := range allPts {
			staleResults = append(staleResults, M{
				"point_id":      str(p, "id"),
				"verdict":       "pass",
				"reason":        "旧结论",
				"strict_digest": "stale-mismatch-digest",
			})
		}
		auditID := "audit-s2-reval"
		b := makeBody(set, selectedOnly, auditID)
		b["strict_retry"] = true
		b["retry_base"] = M{"points": allPts, "results": staleResults}
		store := newMemTempArtifactStore()
		exec := strictExecution{
			pipeline:     true,
			auditID:      auditID,
			resumeRootID: auditID,
			tempStore:    store,
			persist:      func(string, func(M)) bool { return true },
			persistWithTemp: func(_ string, temps []tempArtifactWrite, _ func(M)) (bool, error) {
				if len(temps) > 0 {
					prepared, err := prepareTempArtifactWrites(temps)
					if err != nil {
						return false, err
					}
					return true, store.PutBatch(context.Background(), "owner-s2", auditID, prepared)
				}
				return true, nil
			},
		}
		s.runStrictPlan(context.Background(), "owner-s2", b, set, model, "", exec)
		totalWin := num(object(b["coverage"]), "file_batches_total", 0)
		// Because unselected points had no valid receipts for all windows, file_batches_done MUST be 0 (not totalWin)!
		assertStage2Temp(t, "reval_invalidated", store, auditID, 0, totalWin)
	})
}
