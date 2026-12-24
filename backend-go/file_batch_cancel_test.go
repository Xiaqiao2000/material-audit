package main

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

func makeSyntheticGroupedPoints(n int) []M {
	points := make([]M, 0, n)
	for i := 1; i <= n; i++ {
		points = append(points, M{
			"id":          fmt.Sprintf("pt-%02d", i),
			"title":       fmt.Sprintf("审核点-%02d", i),
			"description": "核对材料完整性与一致性",
			"rule_type":   "mandatory",
		})
	}
	return points
}

// buildSynthetic1282Receipts creates valid grouped strict receipts totaling
// exactly 1282 verified group-rule pairs across 41 points, 91 groups, 1013 units
// (31 full groups across all 41 points = 1271, plus 1 extra group on the first 11 points = 1282).
func buildSynthetic1282Receipts(points []M) M {
	ends := func(n int) []int {
		out := make([]int, n)
		for i := range out {
			out[i] = i + 1
		}
		return out
	}
	// 5 completed batches spanning 31 groups: 6 + 6 + 6 + 6 + 7 = 31 groups.
	batchSizes := []int{6, 6, 6, 6, 7}
	pb := M{}
	for idx, p := range points {
		pid := str(p, "id")
		entries := M{}
		offset := 0
		for bi, sz := range batchSizes {
			entries[fmt.Sprintf("b-%d", bi+1)] = M{
				"first_group": offset,
				"first":       offset,
				"marks":       strings.Repeat("N", sz),
				"group_ends":  ends(sz),
			}
			offset += sz
		}
		// Partial batch 6: 11 points received 1 extra group => 1271 + 11 = 1282.
		if idx < 11 {
			entries["b-6"] = M{
				"first_group": offset,
				"first":       offset,
				"marks":       "N",
				"group_ends":  []int{1},
			}
		}
		pb[pid] = entries
	}
	return pb
}

func TestSyncFileBatchProgressFromOpMatrix(t *testing.T) {
	t.Run("mid_verifying_running_and_stopped_preserve_5_of_13_and_pending", func(t *testing.T) {
		for _, stopped := range []bool{false, true} {
			report := M{
				"review_version":          compactReviewVersion,
				"group_labels":            true,
				"layered_synthesis":       true,
				"shared_evidence_version": sharedEvidenceVersion,
				"file_batch_version":      fileBatchVersion,
				"coverage": M{
					"state":              "complete",
					"total_segments":     1013,
					"reviewed_segments":  1013,
					"file_batches_total": 13,
					"rule_review": M{
						"state":              "running",
						"total_units":        1013,
						"file_batches_total": 13,
					},
				},
			}
			opBody := M{
				"review_unit":          "group",
				"total_groups":         91,
				"file_batches_done":    5,
				"file_batches_total":   13,
				"cross_material_state": "pending",
			}
			syncFileBatchProgressFromOp(report, opBody, stopped)
			cov := object(report["coverage"])
			info := object(cov["rule_review"])
			cm := object(cov["cross_material"])
			if num(cov, "file_batches_done", -1) != 5 || num(cov, "file_batches_total", -1) != 13 {
				t.Fatalf("stopped=%v: coverage file_batches mismatch: %+v", stopped, cov)
			}
			if num(info, "file_batches_done", -1) != 5 || num(info, "file_batches_total", -1) != 13 {
				t.Fatalf("stopped=%v: rule_review file_batches mismatch: %+v", stopped, info)
			}
			if str(cov, "cross_material_state") != "pending" || str(info, "cross_material_state") != "pending" {
				t.Fatalf("stopped=%v: cross_material_state must stay pending, got cov=%q info=%q", stopped, str(cov, "cross_material_state"), str(info, "cross_material_state"))
			}
			if cm == nil || str(cm, "state") != "pending" {
				t.Fatalf("stopped=%v: coverage.cross_material.state must be pending, got %+v", stopped, cm)
			}
			if str(info, "review_unit") != "group" || num(info, "total_groups", 0) != 91 {
				t.Fatalf("stopped=%v: review_unit/total_groups not synced: %+v", stopped, info)
			}
		}
	})

	t.Run("zero_done_batches_is_preserved", func(t *testing.T) {
		report := M{
			"review_version":          compactReviewVersion,
			"group_labels":            true,
			"layered_synthesis":       true,
			"shared_evidence_version": sharedEvidenceVersion,
			"file_batch_version":      fileBatchVersion,
			"coverage": M{
				"state":       "complete",
				"rule_review": M{"state": "running"},
			},
		}
		opBody := M{
			"file_batches_done":    0,
			"file_batches_total":   13,
			"cross_material_state": "pending",
		}
		syncFileBatchProgressFromOp(report, opBody, true)
		cov := object(report["coverage"])
		info := object(cov["rule_review"])
		if cov["file_batches_done"] == nil || num(cov, "file_batches_done", -1) != 0 {
			t.Fatalf("expected coverage.file_batches_done=0, got %+v", cov["file_batches_done"])
		}
		if info["file_batches_done"] == nil || num(info, "file_batches_done", -1) != 0 {
			t.Fatalf("expected rule_review.file_batches_done=0, got %+v", info["file_batches_done"])
		}
	})

	t.Run("running_cross_material_coerces_to_incomplete_only_when_stopped", func(t *testing.T) {
		makeRep := func() M {
			return M{
				"review_version":          compactReviewVersion,
				"group_labels":            true,
				"layered_synthesis":       true,
				"shared_evidence_version": sharedEvidenceVersion,
				"file_batch_version":      fileBatchVersion,
				"coverage": M{
					"state": "complete",
					"cross_material": M{
						"state":          "running",
						"compared_pairs": 0,
						"total_pairs":    136,
					},
					"rule_review": M{"state": "complete"},
				},
			}
		}
		opBody := M{"file_batches_done": 13, "file_batches_total": 13, "cross_material_state": "running"}

		running := makeRep()
		syncFileBatchProgressFromOp(running, opBody, false)
		if str(object(running["coverage"]), "cross_material_state") != "running" || str(object(object(running["coverage"])["cross_material"]), "state") != "running" {
			t.Fatalf("running cross_material_state should remain running while active: %+v", running["coverage"])
		}

		stopped := makeRep()
		syncFileBatchProgressFromOp(stopped, opBody, true)
		cov := object(stopped["coverage"])
		cm := object(cov["cross_material"])
		if str(cov, "cross_material_state") != "incomplete" || str(object(cov["rule_review"]), "cross_material_state") != "incomplete" || str(cm, "state") != "incomplete" {
			t.Fatalf("stopped running cross_material_state must coerce to incomplete: %+v", cov)
		}
		if num(cm, "total_pairs", 0) != 136 {
			t.Fatalf("existing cross_material fields must be preserved, got %+v", cm)
		}
	})

	t.Run("complete_cross_material_not_downgraded_and_fields_kept", func(t *testing.T) {
		report := M{
			"review_version":          compactReviewVersion,
			"group_labels":            true,
			"layered_synthesis":       true,
			"shared_evidence_version": sharedEvidenceVersion,
			"file_batch_version":      fileBatchVersion,
			"coverage": M{
				"state":                "complete",
				"file_batches_done":    13,
				"file_batches_total":   13,
				"cross_material_state": "complete",
				"cross_material": M{
					"state":          "complete",
					"compared_pairs": 136,
					"total_pairs":    136,
					"bridge_evidence": []M{
						{"id": "bridge-1", "label": "跨文件矛盾桥接"},
					},
				},
				"rule_review": M{"state": "complete"},
			},
		}
		syncFileBatchProgressFromOp(report, M{"file_batches_done": 5, "file_batches_total": 13, "cross_material_state": "pending"}, true)
		cov := object(report["coverage"])
		if num(cov, "file_batches_done", 0) != 13 || str(cov, "cross_material_state") != "complete" {
			t.Fatalf("must never downgrade committed complete progress: %+v", cov)
		}
		if len(maps(object(cov["cross_material"])["bridge_evidence"])) != 1 {
			t.Fatalf("must preserve existing cross_material bridge_evidence: %+v", cov["cross_material"])
		}
	})

	t.Run("pre_stage1_and_legacy_reports_never_fabricate_fields", func(t *testing.T) {
		// Pre-Stage-1 file-batch report (no counters on opBody yet)
		preStage1 := M{
			"review_version":          compactReviewVersion,
			"group_labels":            true,
			"layered_synthesis":       true,
			"shared_evidence_version": sharedEvidenceVersion,
			"file_batch_version":      fileBatchVersion,
			"coverage":                M{"state": "running", "rule_review": M{"state": "running"}},
		}
		syncFileBatchProgressFromOp(preStage1, M{"stage": "reading"}, true)
		cov := object(preStage1["coverage"])
		if cov["file_batches_done"] != nil || cov["file_batches_total"] != nil || cov["cross_material_state"] != nil || cov["cross_material"] != nil {
			t.Fatalf("pre-Stage-1 report must not fabricate file_batch fields: %+v", cov)
		}

		// Legacy v6/SHARE report (no file_batch_version)
		legacy := M{
			"review_version":          compactReviewVersion,
			"group_labels":            true,
			"layered_synthesis":       true,
			"shared_evidence_version": sharedEvidenceVersion,
			"coverage":                M{"state": "complete", "rule_review": M{"state": "running"}},
		}
		syncFileBatchProgressFromOp(legacy, M{
			"file_batches_done":    5,
			"file_batches_total":   13,
			"cross_material_state": "pending",
		}, true)
		lcov := object(legacy["coverage"])
		linfo := object(lcov["rule_review"])
		if lcov["file_batches_done"] != nil || lcov["file_batches_total"] != nil || lcov["cross_material_state"] != nil || lcov["cross_material"] != nil ||
			linfo["file_batches_done"] != nil || linfo["file_batches_total"] != nil || linfo["cross_material_state"] != nil {
			t.Fatalf("legacy report must NEVER gain file_batch or cross_material fields: %+v", lcov)
		}
	})
}

func TestFileBatchRunningDetailAndCancelParityNoDB(t *testing.T) {
	points := makeSyntheticGroupedPoints(41)
	pb := buildSynthetic1282Receipts(points)
	baseReport := func() M {
		return M{
			"review_version":          compactReviewVersion,
			"group_labels":            true,
			"layered_synthesis":       true,
			"shared_evidence_version": sharedEvidenceVersion,
			"file_batch_version":      fileBatchVersion,
			"fb_root_id":              "audit-root-1",
			"strict_started":          true,
			"points":                  points,
			"point_batches":           pb,
			"results":                 []M{},
			"materials":               []M{},
			"contracts":               []M{},
			"coverage": M{
				"state":             "complete",
				"total_files":       18,
				"reviewed_files":    18,
				"total_segments":    1013,
				"reviewed_segments": 1013,
				"rule_review": M{
					"state":        "running",
					"review_unit":  "group",
					"total_groups": 91,
					"total_units":  1013,
				},
			},
		}
	}
	opBody := M{
		"stage":                "verifying",
		"percent":              47,
		"coverage_state":       "complete",
		"rule_review_state":    "running",
		"checkbox_state":       "complete",
		"review_unit":          "group",
		"total_groups":         91,
		"total_points":         41,
		"checked_pairs":        1282,
		"total_pairs":          3731,
		"synthesized_points":   0,
		"synthesis_state":      "running",
		"file_batches_done":    5,
		"file_batches_total":   13,
		"cross_material_state": "pending",
		"results_version":      0,
		"remaining_points":     41,
	}

	// (a) Running /detail vs /progress parity
	runningReport := baseReport()
	syncFileBatchProgressFromOp(runningReport, opBody, false)
	refreshStrictReview(runningReport, object(object(runningReport["coverage"])["rule_review"]), false, nil)
	op := Operation{ID: "op-run", Type: "audit", Status: "running", AuditID: "audit-root-1", Body: pack(opBody)}
	prog := progressView(op)
	detail := reportBodyView(nil, Audit{ID: "audit-root-1", OwnerID: "o1", OperationID: op.ID}, op, runningReport)
	detailCov := object(detail["coverage"])
	detailRR := object(detailCov["rule_review"])
	for _, pair := range []struct {
		name string
		got  int
		want int
	}{
		{"checked_pairs", num(detailRR, "checked_pairs", -1), num(prog, "checked_pairs", -2)},
		{"total_pairs", num(detailRR, "total_pairs", -1), num(prog, "total_pairs", -2)},
		{"cov.file_batches_done", num(detailCov, "file_batches_done", -1), num(prog, "file_batches_done", -2)},
		{"cov.file_batches_total", num(detailCov, "file_batches_total", -1), num(prog, "file_batches_total", -2)},
		{"rr.file_batches_done", num(detailRR, "file_batches_done", -1), num(prog, "file_batches_done", -2)},
		{"rr.file_batches_total", num(detailRR, "file_batches_total", -1), num(prog, "file_batches_total", -2)},
	} {
		if pair.got != pair.want {
			t.Fatalf("running /detail vs /progress mismatch on %s: detail=%d progress=%d", pair.name, pair.got, pair.want)
		}
	}
	if num(detailRR, "checked_pairs", 0) != 1282 || num(detailRR, "total_pairs", 0) != 3731 {
		t.Fatalf("expected 1282/3731 on running detail, got %v/%v", detailRR["checked_pairs"], detailRR["total_pairs"])
	}
	if str(detailCov, "cross_material_state") != "pending" || str(detailRR, "cross_material_state") != "pending" || str(object(detailCov["cross_material"]), "state") != "pending" {
		t.Fatalf("running detail missing pending cross_material state: cov=%+v", detailCov)
	}
	if len(maps(detail["results"])) != 0 {
		t.Fatalf("running detail must not publish results while cross_material_state=pending")
	}
}

// TestFileBatchMidCancelRunningParityAndResumeMySQL verifies all 5 MySQL-backed
// scenarios from Codex 13:18 & 13:24:
// (a) running /progress vs /detail parity (1282/3731, 5/13, pending);
// (b) mid-verifying manual /cancel preserving 5/13, pending, coverage.cross_material.state="pending",
//
//	1282/3731 across /progress, /detail, /records, /ai-tasks, with late replies blocked;
//
// (c) same-point crash/restart (interrupt -> markStopped "interrupted") preserving identical fields;
// (d) /resume after manual cancel preserving frozen parent & inheriting only committed receipts;
// (e) legacy v1-v6/SHARE cancelled report fabricating ZERO file_batches_* or cross_material fields.
func TestFileBatchMidCancelRunningParityAndResumeMySQL(t *testing.T) {
	db := openTestDatabase(t, "AUDIT_APPROVAL_TEST_DSN")
	if err := migrateSchema(db); err != nil {
		t.Fatal(err)
	}
	// Use a dedicated isolated actor/workspace (<=32 chars for MySQL CHAR(32))
	// so RepeatableRead transactions in report() see committed rows cleanly.
	actor := User{ID: uid(), Username: "fbc_" + uid()[:12], DisplayName: "测试提交人", Role: "user", Status: "active", AuthSource: "local"}
	ownerID := actor.ID
	check(db.Create(&actor))
	defer func() {
		db.Where("owner_id=?", ownerID).Delete(&Entity{})
		db.Where("owner_id=?", ownerID).Delete(&Audit{})
		db.Where("owner_id=?", ownerID).Delete(&Operation{})
		db.Where("owner_id=?", ownerID).Delete(&Submission{})
		db.Where("id=?", actor.ID).Delete(&User{})
	}()

	s := Server{db: db, sharedWorkspace: false}
	router := gin.New()
	router.Use(s.logRequest, func(c *gin.Context) {
		c.Set("actor", actor)
		c.Set("workspace_id", ownerID)
		if c.GetHeader("Idempotency-Key") == "" {
			c.Request.Header.Set("Idempotency-Key", uid())
		}
	})
	api := router.Group("/api")
	s.auditRoutes(api)
	api.GET("/ai-tasks", s.aiTasks)

	points := makeSyntheticGroupedPoints(41)
	receipts := buildSynthetic1282Receipts(points)

	seedMidVerifyingFileBatchAudit := func(title string) (string, string) {
		auditID := uid()
		opMeta := M{
			"actor":                actorSnapshot(actor),
			"stage":                "verifying",
			"percent":              47,
			"checkbox_state":       "complete",
			"coverage_state":       "complete",
			"rule_review_state":    "running",
			"review_unit":          "group",
			"total_groups":         91,
			"total_points":         41,
			"checked_pairs":        1282,
			"total_pairs":          3731,
			"synthesized_points":   0,
			"synthesis_state":      "running",
			"file_batches_done":    5,
			"file_batches_total":   13,
			"cross_material_state": "pending",
			"total_files":          18,
			"reviewed_files":       18,
			"total_segments":       1013,
			"reviewed_segments":    1013,
			"done_points":          0,
		}
		initLiveAudit(opMeta, points)
		op := makeOp(db, ownerID, actor, "audit", title, opMeta)
		op.Status = "running"
		op.AuditID = auditID
		check(db.Save(&op))

		// Simulate hot ma_audits.body before Stage 1 completes (un-flushed coverage: 0/0,
		// no file_batches_done, no cross_material_state, no point_batches in ma_audits.body).
		auditBody := M{
			"review_version":          compactReviewVersion,
			"group_labels":            true,
			"layered_synthesis":       true,
			"shared_evidence_version": sharedEvidenceVersion,
			"file_batch_version":      fileBatchVersion,
			"fb_root_id":              auditID,
			"title":                   title,
			"mode":                    "audit",
			"review_stage":            "standard",
			"auto_submit":             false,
			"materials":               []M{},
			"contracts":               []M{},
			"rule_versions":           []M{},
			"points":                  points,
			"model":                   M{"id": "mdl-1", "model_id": "fixture"},
			"results":                 []M{},
			"summary":                 M{},
			"cross_findings":          []M{},
			"non_contract_items":      []M{},
			"point_batches":           M{},
			"text_checks":             M{},
			"table_checks":            M{},
			"coverage": M{
				"state":             "complete",
				"total_files":       18,
				"reviewed_files":    18,
				"total_segments":    1013,
				"reviewed_segments": 1013,
				"rule_review": M{
					"state":              "running",
					"review_unit":        "group",
					"total_groups":       0,
					"total_units":        1013,
					"checked_pairs":      0,
					"total_pairs":        0,
					"synthesized_points": 0,
					"synthesis_state":    "running",
				},
			},
		}
		a := Audit{ID: auditID, OwnerID: ownerID, OperationID: op.ID, Body: pack(auditBody)}
		check(db.Create(&a))

		// Persist frozen checks + committed Stage-1 receipts in audit_temp (exactly as runStrictPlan does).
		store := newEntityTempArtifactStore(db)
		ctx := context.Background()
		if err := store.Put(ctx, ownerID, auditID, "fb_frozen_checks", M{
			"resume_root_id":     auditID,
			"strict_started":     true,
			"text_checks":        M{"f1": M{"ok": true}},
			"table_checks":       M{},
			"review_unit":        "group",
			"total_groups":       91,
			"total_units":        1013,
			"file_batches_total": 13,
		}); err != nil {
			t.Fatal(err)
		}
		for pid, rawEntries := range receipts {
			for rk, rec := range object(rawEntries) {
				if err := store.Put(ctx, ownerID, auditID, fmt.Sprintf("fb_receipt:%s:%s", rk, pid), M{
					"resume_root_id": auditID,
					"point_id":       pid,
					"receipt_key":    rk,
					"receipt":        rec,
				}); err != nil {
					t.Fatal(err)
				}
			}
		}
		return auditID, op.ID
	}

	assertAllViewsMatch := func(label, auditID, expectedStatus string) M {
		t.Helper()
		prog := identityRequest(t, router, "GET", "/audits/"+auditID+"/progress", nil, "", 200)
		detail := identityRequest(t, router, "GET", "/audits/"+auditID, nil, "", 200)
		records := maps(identityRequest(t, router, "GET", "/records?view=audit", nil, "", 200)["items"])
		tasks := maps(identityRequest(t, router, "GET", "/ai-tasks?recent=1", nil, "", 200)["items"])

		var recItem, taskItem M
		for _, r := range records {
			if str(r, "audit_id") == auditID {
				recItem = r
				break
			}
		}
		for _, tk := range tasks {
			if str(tk, "audit_id") == auditID {
				taskItem = tk
				break
			}
		}
		if recItem == nil || taskItem == nil {
			t.Fatalf("%s: missing record (%v) or ai-task (%v) for %s", label, recItem != nil, taskItem != nil, auditID)
		}
		for name, v := range map[string]M{"progress": prog, "records": recItem, "ai-tasks": taskItem} {
			if str(v, "status") != expectedStatus {
				t.Fatalf("%s/%s: expected status=%s, got %q", label, name, expectedStatus, str(v, "status"))
			}
			if num(v, "file_batches_done", -1) != 5 || num(v, "file_batches_total", -1) != 13 || str(v, "cross_material_state") != "pending" {
				t.Fatalf("%s/%s: expected 5/13 pending, got %v/%v %q", label, name, v["file_batches_done"], v["file_batches_total"], v["cross_material_state"])
			}
			if num(v, "checked_pairs", -1) != 1282 || num(v, "total_pairs", -1) != 3731 {
				t.Fatalf("%s/%s: expected 1282/3731, got %v/%v", label, name, v["checked_pairs"], v["total_pairs"])
			}
		}
		if str(detail, "status") != expectedStatus {
			t.Fatalf("%s/detail: expected status=%s, got %q", label, expectedStatus, str(detail, "status"))
		}
		cov := object(detail["coverage"])
		rr := object(cov["rule_review"])
		cm := object(cov["cross_material"])
		if num(cov, "file_batches_done", -1) != 5 || num(cov, "file_batches_total", -1) != 13 || str(cov, "cross_material_state") != "pending" {
			t.Fatalf("%s/detail coverage mismatch: %+v", label, cov)
		}
		if num(rr, "file_batches_done", -1) != 5 || num(rr, "file_batches_total", -1) != 13 || str(rr, "cross_material_state") != "pending" {
			t.Fatalf("%s/detail rule_review mismatch: %+v", label, rr)
		}
		if cm == nil || str(cm, "state") != "pending" {
			t.Fatalf("%s/detail coverage.cross_material.state must be pending, got %+v", label, cm)
		}
		if num(rr, "checked_pairs", -1) != 1282 || num(rr, "total_pairs", -1) != 3731 || str(rr, "review_unit") != "group" || num(rr, "total_groups", 0) != 91 {
			t.Fatalf("%s/detail rule_review counts mismatch: %+v", label, rr)
		}
		return detail
	}

	// (a) Running /progress vs /detail parity
	cancelAuditID, cancelOpID := seedMidVerifyingFileBatchAudit("取消对照测试")
	runningDetail := assertAllViewsMatch("running", cancelAuditID, "running")
	if len(maps(runningDetail["results"])) != 0 {
		t.Fatalf("running detail must keep results empty while cross_material_state=pending, got %d", len(maps(runningDetail["results"])))
	}

	// (b) Mid-verifying manual /cancel + late reply immunity
	cancelResp := identityRequest(t, router, "POST", "/audits/"+cancelAuditID+"/cancel", M{}, "", 200)
	if str(cancelResp, "status") != "cancelled" || num(cancelResp, "file_batches_done", -1) != 5 || str(cancelResp, "cross_material_state") != "pending" {
		t.Fatalf("cancel response lost progress: %+v", cancelResp)
	}
	// Late reply via s.writeOp MUST be ignored because op.Status != "running".
	lateExecuted := false
	s.writeOp(cancelOpID, ownerID, func(d *gorm.DB, _ *Operation, m M) {
		lateExecuted = true
		m["file_batches_done"] = 9
		m["checked_pairs"] = 2500
	})
	if lateExecuted {
		t.Fatalf("s.writeOp must not execute after cancel")
	}
	// Even if a rogue late temp row existed in audit_temp, fb_frozen_on_cancel must block hydration.
	if err := newEntityTempArtifactStore(db).Put(context.Background(), ownerID, cancelAuditID, "fb_receipt:late:pt-01", M{
		"resume_root_id": cancelAuditID,
		"point_id":       "pt-01",
		"receipt_key":    "b-late",
		"receipt":        M{"first_group": 32, "first": 32, "marks": "NNNNN", "group_ends": []int{1, 2, 3, 4, 5}},
	}); err != nil {
		t.Fatal(err)
	}
	cancelledDetail := assertAllViewsMatch("cancelled", cancelAuditID, "cancelled")
	if !flag(cancelledDetail, "can_resume_in_place") {
		t.Fatalf("cancelled detail should allow in-place resume")
	}
	var cancelledOp Operation
	check(db.Where("id=?", cancelOpID).Take(&cancelledOp))
	if submittable(cancelledOp) {
		t.Fatalf("cancelled audit at 5/13 pending must NOT be submittable")
	}
	frozenResultsJSON := pack(cancelledDetail["results"])

	// (c) Same-point crash/restart (interrupt -> markStopped "interrupted")
	crashAuditID, _ := seedMidVerifyingFileBatchAudit("崩溃重启对照测试")
	s.interrupt()
	interruptedDetail := assertAllViewsMatch("interrupted", crashAuditID, "interrupted")
	if num(object(interruptedDetail["coverage"]), "file_batches_done", -1) != num(object(cancelledDetail["coverage"]), "file_batches_done", -2) ||
		str(object(interruptedDetail["coverage"]), "cross_material_state") != str(object(cancelledDetail["coverage"]), "cross_material_state") ||
		str(object(object(interruptedDetail["coverage"])["cross_material"]), "state") != str(object(object(cancelledDetail["coverage"])["cross_material"]), "state") {
		t.Fatalf("cancelled and interrupted coverage diverged: cancel=%+v interrupt=%+v", cancelledDetail["coverage"], interruptedDetail["coverage"])
	}

	// (d) /resume after manual cancel inherits ONLY frozen committed receipts (1282 pairs, NOT rogue late row)
	resumed := identityRequest(t, router, "POST", "/audits/"+cancelAuditID+"/resume", M{}, "", 202)
	childID := str(resumed, "audit_id")
	if childID == "" {
		t.Fatalf("resume did not return child audit_id: %+v", resumed)
	}
	var child Audit
	check(db.Where("owner_id=? AND id=?", ownerID, childID).Take(&child))
	childBody := unpack(child.Body)
	if object(object(childBody["point_batches"])["pt-01"])["b-late"] != nil {
		t.Fatalf("resume must NOT resurrect post-cancel late temp receipt onto child point_batches")
	}
	// Verify child inherited exact 1282 committed pairs from frozen parent.
	childBody["strict_started"] = true
	childInfo := M{"review_unit": "group", "total_groups": 91, "total_units": 1013}
	refreshStrictReview(childBody, childInfo, false, nil)
	if num(childInfo, "checked_pairs", -1) != 1282 || num(childInfo, "total_pairs", -1) != 3731 {
		t.Fatalf("resume child expected 1282/3731 inherited pairs, got %v/%v", childInfo["checked_pairs"], childInfo["total_pairs"])
	}
	// Parent remains 100% immutable after resume submission.
	parentAfter := identityRequest(t, router, "GET", "/audits/"+cancelAuditID, nil, "", 200)
	if pack(parentAfter["results"]) != frozenResultsJSON {
		t.Fatalf("parent results mutated after resume")
	}

	// (e) Legacy v6/SHARE cancelled report fabricates ZERO file_batches_* or cross_material fields.
	legacyAuditID := uid()
	legacyMeta := M{
		"actor":             actorSnapshot(actor),
		"stage":             "verifying",
		"percent":           50,
		"checkbox_state":    "complete",
		"coverage_state":    "complete",
		"rule_review_state": "running",
		"review_unit":       "group",
		"total_groups":      10,
		"total_points":      1,
		"checked_pairs":     5,
		"total_pairs":       10,
	}
	legacyOp := makeOp(db, ownerID, actor, "audit", "旧版SHARE取消测试", legacyMeta)
	legacyOp.Status = "running"
	legacyOp.AuditID = legacyAuditID
	check(db.Save(&legacyOp))
	legacyBody := M{
		"review_version":          compactReviewVersion,
		"group_labels":            true,
		"layered_synthesis":       true,
		"shared_evidence_version": sharedEvidenceVersion,
		"title":                   "旧版SHARE取消测试",
		"mode":                    "audit",
		"materials":               []M{},
		"contracts":               []M{},
		"points":                  []M{{"id": "lp-1", "title": "旧规则"}},
		"results":                 []M{},
		"coverage": M{
			"state":             "complete",
			"total_segments":    20,
			"reviewed_segments": 20,
			"rule_review": M{
				"state":        "running",
				"review_unit":  "group",
				"total_groups": 10,
				"total_units":  20,
			},
		},
	}
	check(db.Create(&Audit{ID: legacyAuditID, OwnerID: ownerID, OperationID: legacyOp.ID, Body: pack(legacyBody)}))
	identityRequest(t, router, "POST", "/audits/"+legacyAuditID+"/cancel", M{}, "", 200)
	legacyDetail := identityRequest(t, router, "GET", "/audits/"+legacyAuditID, nil, "", 200)
	legacyProg := identityRequest(t, router, "GET", "/audits/"+legacyAuditID+"/progress", nil, "", 200)
	legacyCov := object(legacyDetail["coverage"])
	legacyRR := object(legacyCov["rule_review"])
	for _, k := range []string{"file_batches_done", "file_batches_total", "cross_material_state", "cross_material"} {
		if legacyCov[k] != nil || legacyRR[k] != nil || legacyProg[k] != nil {
			t.Fatalf("legacy cancelled report fabricated field %q: cov=%+v rr=%+v prog=%+v", k, legacyCov, legacyRR, legacyProg)
		}
	}
}
