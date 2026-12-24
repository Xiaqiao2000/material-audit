package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

// memStorageBackend simulates MySQL transactional inventory & cleanup execution
// so HTTP endpoints, HMAC preview_key validation, and race re-verification can
// be thoroughly tested with -race and zero MySQL dependency.
type memStorageBackend struct {
	mu           sync.Mutex
	storageRoot  string
	inv          storageInventory
	changeEvents []M
}

func (m *memStorageBackend) LoadInventory(owner string) storageInventory {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.cloneInventoryLocked(owner)
}

func (m *memStorageBackend) cloneInventoryLocked(owner string) storageInventory {
	cp := storageInventory{
		Owner:              owner,
		Materials:          map[string]bool{},
		ActiveMaterialSHAs: map[string]bool{},
		AllReferencedSHAs:  map[string]bool{},
		ReferencedParseIDs: map[string]bool{},
		Audits:             map[string]storageAuditInfo{},
		ApprovalGuards:     map[string]approvalRetention{},
		LegacyRetryParents: map[string]bool{},
		ActiveResumeRoots:  map[string]bool{},
	}
	for k, v := range m.inv.Materials {
		cp.Materials[k] = v
	}
	for k, v := range m.inv.ActiveMaterialSHAs {
		cp.ActiveMaterialSHAs[k] = v
	}
	for k, v := range m.inv.AllReferencedSHAs {
		cp.AllReferencedSHAs[k] = v
	}
	for k, v := range m.inv.ReferencedParseIDs {
		cp.ReferencedParseIDs[k] = v
	}
	for k, v := range m.inv.Audits {
		cp.Audits[k] = v
	}
	for k, v := range m.inv.ApprovalGuards {
		cp.ApprovalGuards[k] = v
	}
	for k, v := range m.inv.LegacyRetryParents {
		cp.LegacyRetryParents[k] = v
	}
	for k, v := range m.inv.ActiveResumeRoots {
		cp.ActiveResumeRoots[k] = v
	}
	cp.Parses = append([]storageParseInfo(nil), m.inv.Parses...)
	cp.Operations = append([]storageOperationInfo(nil), m.inv.Operations...)
	cp.Approvals = append([]storageApprovalInfo(nil), m.inv.Approvals...)
	cp.TempGroups = append([]tempArtifactGroup(nil), m.inv.TempGroups...)
	if m.storageRoot != "" {
		cp.DiskBlobs = scanOwnerDiskBlobs(m.storageRoot, owner)
	} else {
		cp.DiskBlobs = append([]storageBlobInfo(nil), m.inv.DiskBlobs...)
	}
	// Include approval-referenced SHAs and parse IDs (matching Bug #7 fix).
	for _, ap := range cp.Approvals {
		for _, sha := range ap.FileSHAs {
			cp.AllReferencedSHAs[sha] = true
		}
		for _, pid := range ap.ParseIDs {
			cp.ReferencedParseIDs[pid] = true
		}
	}
	return cp
}

func (m *memStorageBackend) ExecuteCleanup(owner string, actor User, previewID string, candidates []cleanupTarget, opts cleanupPreviewOptions, policy storageRetentionPolicy, now time.Time) cleanupExecutionResult {
	m.mu.Lock()
	defer m.mu.Unlock()

	live := m.cloneInventoryLocked(owner)
	eval := evaluateStorageInventory(live, opts, policy, now)
	liveByKey := map[string]cleanupTarget{}
	for _, it := range eval.PreviewItems {
		liveByKey[it.Kind+":"+it.ID] = it
	}

	res := cleanupExecutionResult{
		DeletedItems: []M{},
		SkippedItems: []M{},
	}
	for _, cand := range candidates {
		key := cand.Kind + ":" + cand.ID
		current, exists := liveByKey[key]
		if !exists {
			res.SkippedCount++
			res.SkippedItems = append(res.SkippedItems, M{
				"id":                cand.ID,
				"kind":              cand.Kind,
				"title":             cand.Title,
				"protection_reason": "referenced",
				"protection_detail": "对象已变更或已被引用，已跳过清理",
			})
			continue
		}
		if current.Status != "reclaimable" {
			res.SkippedCount++
			res.SkippedItems = append(res.SkippedItems, M{
				"id":                current.ID,
				"kind":              current.Kind,
				"title":             current.Title,
				"protection_reason": current.ProtectionReason,
				"protection_detail": current.ProtectionDetail,
			})
			continue
		}
		switch current.Kind {
		case "temp_artifacts":
			var kept []tempArtifactGroup
			for _, g := range m.inv.TempGroups {
				if g.AuditID != current.ID {
					kept = append(kept, g)
				}
			}
			m.inv.TempGroups = kept
		case "trash":
			var targetOp *storageOperationInfo
			for i := range m.inv.Operations {
				if m.inv.Operations[i].ID == current.ID {
					targetOp = &m.inv.Operations[i]
					break
				}
			}
			if targetOp != nil && targetOp.AuditID != "" {
				hasRemainingTemp := false
				for _, g := range m.inv.TempGroups {
					if g.AuditID == targetOp.AuditID {
						hasRemainingTemp = true
						break
					}
				}
				if hasRemainingTemp {
					res.SkippedCount++
					res.SkippedItems = append(res.SkippedItems, M{
						"id":                current.ID,
						"kind":              current.Kind,
						"title":             current.Title,
						"protection_reason": "referenced",
						"protection_detail": "存在未清理或新增的关联临时审核产物，已跳过清空回收站",
					})
					continue
				}
			}
			var keptOps []storageOperationInfo
			for _, op := range m.inv.Operations {
				if op.ID == current.ID {
					if op.AuditID != "" {
						delete(m.inv.Audits, op.AuditID)
					}
					continue
				}
				keptOps = append(keptOps, op)
			}
			m.inv.Operations = keptOps
		case "orphan_parse":
			var keptParses []storageParseInfo
			for _, p := range m.inv.Parses {
				if p.ID != current.ID {
					keptParses = append(keptParses, p)
				}
			}
			m.inv.Parses = keptParses
		case "orphan_blob":
			if m.storageRoot != "" {
				p := filepath.Join(m.storageRoot, owner, "blobs", current.ID[:2], current.ID)
				_ = os.Remove(p)
			} else {
				var keptBlobs []storageBlobInfo
				for _, b := range m.inv.DiskBlobs {
					if b.Sha256 != current.ID {
						keptBlobs = append(keptBlobs, b)
					}
				}
				m.inv.DiskBlobs = keptBlobs
			}
		}
		res.DeletedCount++
		res.FreedBytes += current.Bytes
		res.DeletedItems = append(res.DeletedItems, M{"id": current.ID, "kind": current.Kind, "title": current.Title, "bytes": current.Bytes})
	}
	if res.DeletedCount > 0 {
		m.changeEvents = append(m.changeEvents, M{
			"actor":         actorSnapshot(actor),
			"action":        "storage_cleanup",
			"preview_id":    previewID,
			"deleted_count": res.DeletedCount,
			"skipped_count": res.SkippedCount,
			"freed_bytes":   res.FreedBytes,
		})
	}
	return res
}

func newStorageTestRouter(s *Server, actor User) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(func(c *gin.Context) {
		defer func() {
			if rec := recover(); rec != nil {
				if p, ok := rec.(problem); ok {
					c.AbortWithStatusJSON(p.status, M{"code": p.status, "error": p.code, "message": p.message})
					return
				}
				panic(rec)
			}
		}()
		c.Set("actor", actor)
		c.Next()
	})
	s.storageRoutes(r.Group("/api"))
	return r
}

func storageAPIRequest(t *testing.T, r *gin.Engine, method, path string, body M, headers map[string]string, wantStatus int) M {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatal(err)
		}
	}
	req := httptest.NewRequest(method, path, &buf)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != wantStatus {
		t.Fatalf("%s %s returned status %d (want %d): %s", method, path, rec.Code, wantStatus, rec.Body.String())
	}
	var resp M
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("invalid JSON response: %v body=%s", err, rec.Body.String())
	}
	if wantStatus == 200 {
		return object(resp["data"])
	}
	return resp
}

func writeTestBlob(t *testing.T, root, owner, content string) (string, int64) {
	t.Helper()
	sha := digest([]byte(content))
	dir := filepath.Join(root, owner, "blobs", sha[:2])
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, sha), []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	return sha, int64(len(content))
}

func TestStorageRetentionPolicyDefaultsAndEnv(t *testing.T) {
	resetStorageRetentionPolicyForTest()
	t.Cleanup(resetStorageRetentionPolicyForTest)

	// Default policy: failed_temp_days=7, trash_days=7, auto_cleanup_enabled=false.
	t.Setenv("AUDIT_FAILED_TEMP_DAYS", "")
	t.Setenv("AUDIT_TRASH_DAYS", "")
	t.Setenv("AUDIT_AUTO_CLEANUP_TEMP", "")
	t.Setenv("AUDIT_FILE_BATCH", "")

	p := currentStorageRetentionPolicy()
	if p.FailedTempDays != 7 || p.TrashDays != 7 || p.AutoCleanupEnabled {
		t.Fatalf("unexpected default retention policy: %+v", p)
	}
	fb, err := parseFileBatchFlagFromEnv()
	if err != nil || !fb {
		t.Fatalf("AUDIT_FILE_BATCH should default to true, got %v err=%v", fb, err)
	}

	// Explicit overrides work.
	t.Setenv("AUDIT_FAILED_TEMP_DAYS", "14")
	t.Setenv("AUDIT_TRASH_DAYS", "30")
	t.Setenv("AUDIT_AUTO_CLEANUP_TEMP", "true")
	t.Setenv("AUDIT_FILE_BATCH", "0")
	p2, err := parseStorageRetentionPolicyFromEnv()
	if err != nil || p2.FailedTempDays != 14 || p2.TrashDays != 30 || !p2.AutoCleanupEnabled {
		t.Fatalf("env override failed: %+v err=%v", p2, err)
	}
	fb2, err := parseFileBatchFlagFromEnv()
	if err != nil || fb2 {
		t.Fatalf("AUDIT_FILE_BATCH=0 should disable file batch, got %v err=%v", fb2, err)
	}

	// Invalid values rejected.
	t.Setenv("AUDIT_FAILED_TEMP_DAYS", "0")
	if _, err := parseStorageRetentionPolicyFromEnv(); err == nil {
		t.Fatal("expected error for AUDIT_FAILED_TEMP_DAYS=0")
	}
	t.Setenv("AUDIT_FAILED_TEMP_DAYS", "7")
	t.Setenv("AUDIT_AUTO_CLEANUP_TEMP", "notabool")
	if _, err := parseStorageRetentionPolicyFromEnv(); err == nil {
		t.Fatal("expected error for invalid AUDIT_AUTO_CLEANUP_TEMP")
	}
}

func TestStorageStatsAndSummaryAliases(t *testing.T) {
	resetStorageRetentionPolicyForTest()
	t.Cleanup(resetStorageRetentionPolicyForTest)

	owner := uid()
	actor := User{ID: owner, Username: "alice", DisplayName: "Alice", Role: "manager"}
	tmp := t.TempDir()

	activeSHA, activeSize := writeTestBlob(t, tmp, owner, "active-material-bytes-12345")
	approvalSHA, approvalSize := writeTestBlob(t, tmp, owner, "approval-retained-snapshot-bytes-67890")
	orphanSHA, orphanSize := writeTestBlob(t, tmp, owner, "orphan-blob-reclaimable-bytes")

	oldDeleted := time.Now().UTC().Add(-10 * 24 * time.Hour)
	backend := &memStorageBackend{
		storageRoot: tmp,
		inv: storageInventory{
			Owner:              owner,
			Materials:          map[string]bool{"m1": true},
			ActiveMaterialSHAs: map[string]bool{activeSHA: true},
			AllReferencedSHAs:  map[string]bool{activeSHA: true},
			ReferencedParseIDs: map[string]bool{"parse-live": true},
			Approvals: []storageApprovalInfo{
				{ID: "ap1", OperationID: "op-formal", SourceID: "a-formal", Status: "approved", BodyBytes: 500, FileSHAs: []string{approvalSHA}, ParseIDs: []string{"parse-ap"}},
			},
			Parses: []storageParseInfo{
				{ID: "parse-live", MaterialID: "m1", Sha256: activeSHA, Bytes: 2048, CreatedAt: oldDeleted},
				{ID: "parse-ap", MaterialID: "m-deleted", Sha256: approvalSHA, Bytes: 1024, CreatedAt: oldDeleted},
				{ID: "parse-orphan", MaterialID: "m-gone", Sha256: orphanSHA, Bytes: 512, CreatedAt: oldDeleted},
			},
			Operations: []storageOperationInfo{
				{Operation: Operation{ID: "op-formal", OwnerID: owner, Type: "audit", Title: "正式报告", Status: "completed", AuditID: "a-formal"}, BodyBytes: 300},
				{Operation: Operation{ID: "op-trash", OwnerID: owner, Type: "audit", Title: "过期回收站", Status: "failed", AuditID: "a-trash", DeletedAt: &oldDeleted}, BodyBytes: 400},
			},
			Audits: map[string]storageAuditInfo{
				"a-formal": {ID: "a-formal", OperationID: "op-formal", BodyBytes: 4000, Body: makeCompletedAuditBodyForRelease()},
				"a-trash":  {ID: "a-trash", OperationID: "op-trash", BodyBytes: 1200},
			},
			TempGroups: []tempArtifactGroup{
				{AuditID: "a-formal", ItemCount: 4, Bytes: 8192, OldestAt: oldDeleted, NewestAt: oldDeleted},
			},
		},
	}

	s := &Server{storage: tmp, key: make([]byte, 32)}
	defer registerTestStorageBackend(s, backend)()
	router := newStorageTestRouter(s, actor)

	stats := storageAPIRequest(t, router, "GET", "/api/storage/stats", nil, nil, 200)
	summary := storageAPIRequest(t, router, "GET", "/api/storage/summary", nil, nil, 200)

	if pack(stats) != pack(summary) {
		t.Fatalf("/api/storage/stats and /api/storage/summary diverged:\nstats=%s\nsummary=%s", pack(stats), pack(summary))
	}

	// Verify exact byte accounting and approval-referenced blob protection.
	wantFormal := activeSize + approvalSize + 2048 + 1024 + 500 + 300 + 4000
	wantTemp := int64(8192) + (400 + 1200) + orphanSize + 512
	if int64(num(stats, "formal_bytes", -1)) != wantFormal {
		t.Fatalf("formal_bytes=%d, want %d", num(stats, "formal_bytes", -1), wantFormal)
	}
	if int64(num(stats, "temp_bytes", -1)) != wantTemp {
		t.Fatalf("temp_bytes=%d, want %d", num(stats, "temp_bytes", -1), wantTemp)
	}
	if int64(num(stats, "total_bytes", -1)) != wantFormal+wantTemp {
		t.Fatalf("total_bytes mismatch: got %d want %d", num(stats, "total_bytes", -1), wantFormal+wantTemp)
	}
	if int64(num(stats, "reclaimable_bytes", -1)) != wantTemp {
		t.Fatalf("reclaimable_bytes=%d, want %d", num(stats, "reclaimable_bytes", -1), wantTemp)
	}
	pol := object(stats["retention_policy"])
	if num(pol, "failed_temp_days", 0) != 7 || num(pol, "trash_days", 0) != 7 || flag(pol, "auto_cleanup_enabled") {
		t.Fatalf("unexpected retention_policy: %+v", pol)
	}
	cats := maps(stats["categories"])
	if len(cats) != 6 {
		t.Fatalf("expected 6 categories, got %d", len(cats))
	}
}

func TestStorageCleanupPreviewExecuteAndCommitAlias(t *testing.T) {
	resetStorageRetentionPolicyForTest()
	t.Cleanup(resetStorageRetentionPolicyForTest)

	owner := uid()
	actor := User{ID: owner, Username: "alice", DisplayName: "Alice", Role: "admin"}
	tmp := t.TempDir()
	orphanSHA, orphanSize := writeTestBlob(t, tmp, owner, "reclaimable-orphan-blob-data")
	keepSHA, _ := writeTestBlob(t, tmp, owner, "protected-approval-blob-data")

	oldTime := time.Now().UTC().Add(-10 * 24 * time.Hour)
	backend := &memStorageBackend{
		storageRoot: tmp,
		inv: storageInventory{
			Owner:              owner,
			Materials:          map[string]bool{},
			ActiveMaterialSHAs: map[string]bool{},
			AllReferencedSHAs:  map[string]bool{},
			ReferencedParseIDs: map[string]bool{},
			Approvals: []storageApprovalInfo{
				{ID: "ap-keep", OperationID: "op-ap", SourceID: "a-ap", Status: "approved", FileSHAs: []string{keepSHA}},
			},
			Operations: []storageOperationInfo{
				{Operation: Operation{ID: "op-done", OwnerID: owner, Type: "audit", Title: "已完成报告", Status: "completed", AuditID: "a-done"}, BodyBytes: 300},
				{Operation: Operation{ID: "op-trash", OwnerID: owner, Type: "audit", Title: "可清空回收站", Status: "failed", AuditID: "a-trash", DeletedAt: &oldTime}, BodyBytes: 500},
			},
			Audits: map[string]storageAuditInfo{
				"a-done":  {ID: "a-done", OperationID: "op-done", BodyBytes: 2000, Body: makeCompletedAuditBodyForRelease()},
				"a-trash": {ID: "a-trash", OperationID: "op-trash", BodyBytes: 900},
			},
			TempGroups: []tempArtifactGroup{
				{AuditID: "a-done", ItemCount: 5, Bytes: 4096, OldestAt: oldTime, NewestAt: oldTime},
			},
		},
	}

	s := &Server{storage: tmp, key: make([]byte, 32)}
	defer registerTestStorageBackend(s, backend)()
	router := newStorageTestRouter(s, actor)

	// Formal categories cannot be selected for cleanup preview.
	storageAPIRequest(t, router, "POST", "/api/storage/cleanup/preview", M{"categories": []string{"originals"}}, nil, 422)

	// Preview all temporary categories.
	preview := storageAPIRequest(t, router, "POST", "/api/storage/cleanup/preview", M{}, nil, 200)
	previewKey := str(preview, "preview_key")
	if previewKey == "" || str(preview, "expires_at") == "" {
		t.Fatalf("missing preview_key/expires_at: %+v", preview)
	}
	if num(preview, "candidate_count", 0) != 3 {
		t.Fatalf("expected 3 reclaimable candidates (temp+trash+orphan_blob), got %d items=%+v", num(preview, "candidate_count", 0), preview["items"])
	}
	wantBytes := int64(4096) + (500 + 900) + orphanSize
	if int64(num(preview, "total_reclaimable_bytes", 0)) != wantBytes {
		t.Fatalf("total_reclaimable_bytes=%d, want %d", num(preview, "total_reclaimable_bytes", 0), wantBytes)
	}

	// Execute with Idempotency-Key.
	idem := map[string]string{"Idempotency-Key": "cleanup-idem-1"}
	execRes := storageAPIRequest(t, router, "POST", "/api/storage/cleanup/execute", M{"preview_key": previewKey}, idem, 200)
	if num(execRes, "deleted_count", 0) != 3 || num(execRes, "skipped_count", 0) != 0 || int64(num(execRes, "freed_bytes", 0)) != wantBytes {
		t.Fatalf("unexpected execute result: %+v", execRes)
	}
	// Idempotent retry returns exact same result.
	replay := storageAPIRequest(t, router, "POST", "/api/storage/cleanup/commit", M{"preview_key": previewKey}, idem, 200)
	if pack(execRes) != pack(replay) {
		t.Fatalf("idempotent replay diverged: %+v vs %+v", execRes, replay)
	}
	// Orphan blob deleted on disk, approval-referenced blob preserved on disk!
	if _, err := os.Stat(filepath.Join(tmp, owner, "blobs", orphanSHA[:2], orphanSHA)); !os.IsNotExist(err) {
		t.Fatalf("orphan blob should have been removed, stat err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(tmp, owner, "blobs", keepSHA[:2], keepSHA)); err != nil {
		t.Fatalf("approval-referenced blob must be preserved, stat err=%v", err)
	}
	if len(backend.changeEvents) != 1 {
		t.Fatalf("expected 1 workspace audit event, got %d", len(backend.changeEvents))
	}

	// Reusing consumed preview_key without idempotency key returns 409.
	storageAPIRequest(t, router, "POST", "/api/storage/cleanup/commit", M{"preview_key": previewKey}, nil, 409)
}

func TestStorageCleanupExpiredAndInvalidPreviewKey409(t *testing.T) {
	resetStorageRetentionPolicyForTest()
	t.Cleanup(resetStorageRetentionPolicyForTest)

	owner := uid()
	actorA := User{ID: owner, Username: "alice", Role: "manager"}
	actorB := User{ID: uid(), Username: "bob", Role: "manager"}
	backend := &memStorageBackend{inv: storageInventory{Owner: owner}}
	s := &Server{storage: t.TempDir(), key: make([]byte, 32)}
	defer registerTestStorageBackend(s, backend)()

	routerA := newStorageTestRouter(s, actorA)
	routerB := newStorageTestRouter(s, actorB)

	// Missing preview_key -> 409.
	storageAPIRequest(t, routerA, "POST", "/api/storage/cleanup/execute", M{}, nil, 409)
	// Garbage preview_key -> 409.
	storageAPIRequest(t, routerA, "POST", "/api/storage/cleanup/execute", M{"preview_key": "123.abc.deadbeef"}, nil, 409)

	// Valid preview for actorA cannot be executed by actorB -> 409.
	prev := storageAPIRequest(t, routerA, "POST", "/api/storage/cleanup/preview", M{}, nil, 200)
	keyA := str(prev, "preview_key")
	storageAPIRequest(t, routerB, "POST", "/api/storage/cleanup/execute", M{"preview_key": keyA}, nil, 409)

	// Expired preview_key -> 409.
	pastNow := time.Now().UTC().Add(-20 * time.Minute)
	expiredKey, _ := storagePreviewStoreGlobal.issue(s.storageHMACKey(), owner, actorA.ID, defaultPreviewOptions(), nil, pastNow)
	storageAPIRequest(t, routerA, "POST", "/api/storage/cleanup/execute", M{"preview_key": expiredKey}, nil, 409)
}

func TestStorageCleanupRaceApprovalCreatedBetweenPreviewAndExecute(t *testing.T) {
	resetStorageRetentionPolicyForTest()
	t.Cleanup(resetStorageRetentionPolicyForTest)

	owner := uid()
	actor := User{ID: owner, Username: "alice", Role: "manager"}
	oldDeleted := time.Now().UTC().Add(-15 * 24 * time.Hour)

	backend := &memStorageBackend{
		inv: storageInventory{
			Owner: owner,
			Operations: []storageOperationInfo{
				{
					Operation: Operation{
						ID:        "op-race",
						OwnerID:   owner,
						Type:      "audit",
						Title:     "竞态送审报告",
						Status:    "completed",
						AuditID:   "a-race",
						DeletedAt: &oldDeleted,
					},
					BodyBytes: 600,
				},
			},
			Audits: map[string]storageAuditInfo{
				"a-race": {ID: "a-race", OperationID: "op-race", BodyBytes: 2400},
			},
			ApprovalGuards: map[string]approvalRetention{},
		},
	}

	s := &Server{storage: t.TempDir(), key: make([]byte, 32)}
	defer registerTestStorageBackend(s, backend)()
	router := newStorageTestRouter(s, actor)

	// Step 1: Preview sees op-race as reclaimable.
	preview := storageAPIRequest(t, router, "POST", "/api/storage/cleanup/preview", M{"categories": []string{"trash"}}, nil, 200)
	if num(preview, "candidate_count", 0) != 1 {
		t.Fatalf("expected 1 candidate in preview, got %+v", preview)
	}
	previewKey := str(preview, "preview_key")

	// Step 2: Concurrently before execute, an approval is submitted for op-race!
	backend.mu.Lock()
	backend.inv.ApprovalGuards["op-race"] = approvalRetention{submitted: true, unsettled: true}
	backend.mu.Unlock()

	// Step 3: Execute MUST re-verify inside tx and SKIP op-race with approval_locked!
	res := storageAPIRequest(t, router, "POST", "/api/storage/cleanup/execute", M{"preview_key": previewKey}, nil, 200)
	if num(res, "deleted_count", -1) != 0 || num(res, "skipped_count", -1) != 1 || num(res, "freed_bytes", -1) != 0 {
		t.Fatalf("race protection failed! expected 0 deleted / 1 skipped, got %+v", res)
	}
	skipped := maps(res["skipped_items"])
	if len(skipped) != 1 || str(skipped[0], "id") != "op-race" || str(skipped[0], "protection_reason") != "approval_locked" {
		t.Fatalf("unexpected skipped_items: %+v", skipped)
	}
	// Verify op-race and a-race are STILL intact!
	if len(backend.inv.Operations) != 1 || backend.inv.Audits["a-race"].ID != "a-race" {
		t.Fatal("approval-locked record was deleted during race!")
	}
}

func TestStorageCleanupAllFiveProtections(t *testing.T) {
	resetStorageRetentionPolicyForTest()
	t.Cleanup(resetStorageRetentionPolicyForTest)

	owner := uid()
	actor := User{ID: owner, Username: "alice", Role: "admin"}
	now := time.Now().UTC()
	oldTime := now.Add(-14 * 24 * time.Hour)
	recentTime := now.Add(-2 * 24 * time.Hour)

	inFlightAudit := "a-running"
	resumableAudit := "a-interrupted-recent"
	incompleteGateAudit := "a-completed-missing-index"
	legacyParentAudit := "a-legacy-parent"

	incompleteBody := makeCompletedAuditBodyForRelease()
	delete(incompleteBody, "evidence_index") // Fails Gate 4!

	refBlobSHA := digest([]byte("referenced-by-approval"))

	backend := &memStorageBackend{
		inv: storageInventory{
			Owner:              owner,
			Materials:          map[string]bool{"m1": true},
			ActiveMaterialSHAs: map[string]bool{},
			AllReferencedSHAs:  map[string]bool{},
			ReferencedParseIDs: map[string]bool{},
			DiskBlobs: []storageBlobInfo{
				{Sha256: refBlobSHA, Bytes: 4096, ModTime: oldTime},
			},
			Approvals: []storageApprovalInfo{
				{ID: "ap1", OperationID: "op-approved", SourceID: "a-approved", Status: "approved", FileSHAs: []string{refBlobSHA}, ParseIDs: []string{"p-ref-ap"}},
			},
			Parses: []storageParseInfo{
				{ID: "p-ref-ap", MaterialID: "m-deleted", Sha256: refBlobSHA, Bytes: 1024, CreatedAt: oldTime},
			},
			Operations: []storageOperationInfo{
				// 1. In-flight task (running)
				{Operation: Operation{ID: "op-run", OwnerID: owner, Type: "audit", Title: "运行中任务", Status: "running", AuditID: inFlightAudit}, BodyBytes: 200},
				// 2. Approval-locked trash
				{Operation: Operation{ID: "op-approved", OwnerID: owner, Type: "audit", Title: "已送审回收站", Status: "completed", AuditID: "a-approved", DeletedAt: &oldTime}, BodyBytes: 200},
				// 3. Contract rules log (recordRetentionReason)
				{Operation: Operation{ID: "op-contract", OwnerID: owner, Type: contractRuleJob, Title: "合同规则确认", Status: "completed", DeletedAt: &oldTime}, BodyBytes: 200},
				// 3b. Role assignment change log (recordRetentionReason)
				{Operation: Operation{ID: "op-role", OwnerID: owner, Type: "change", Title: "角色授权变更", Status: "completed", Body: pack(M{"target_type": "user", "role": "manager"}), DeletedAt: &oldTime}, BodyBytes: 200},
				// 3c. Recent resumable interrupted task (<7d)
				{Operation: Operation{ID: "op-interrupted", OwnerID: owner, Type: "audit", Title: "中断可续审任务", Status: "interrupted", AuditID: resumableAudit}, BodyBytes: 200},
				// 3d. Completed task failing Gate 4 (evidence_index missing)
				{Operation: Operation{ID: "op-bad-gate", OwnerID: owner, Type: "audit", Title: "未过门禁任务", Status: "completed", AuditID: incompleteGateAudit}, BodyBytes: 200},
				// 3e. Recent trash (<7d)
				{Operation: Operation{ID: "op-recent-trash", OwnerID: owner, Type: "audit", Title: "未满保留期回收站", Status: "failed", AuditID: "a-recent", DeletedAt: &recentTime}, BodyBytes: 200},
				// 5. Legacy retry parent in trash
				{Operation: Operation{ID: "op-legacy-parent", OwnerID: owner, Type: "audit", Title: "旧版重跑父报告", Status: "completed", AuditID: legacyParentAudit, DeletedAt: &oldTime}, BodyBytes: 200},
			},
			Audits: map[string]storageAuditInfo{
				inFlightAudit:       {ID: inFlightAudit, OperationID: "op-run", BodyBytes: 1000},
				resumableAudit:      {ID: resumableAudit, OperationID: "op-interrupted", BodyBytes: 1000},
				incompleteGateAudit: {ID: incompleteGateAudit, OperationID: "op-bad-gate", BodyBytes: 1000, Body: incompleteBody},
				legacyParentAudit:   {ID: legacyParentAudit, OperationID: "op-legacy-parent", BodyBytes: 1000},
			},
			TempGroups: []tempArtifactGroup{
				{AuditID: inFlightAudit, ItemCount: 2, Bytes: 3000, OldestAt: oldTime, NewestAt: oldTime},
				{AuditID: resumableAudit, ItemCount: 2, Bytes: 3000, OldestAt: recentTime, NewestAt: recentTime},
				{AuditID: incompleteGateAudit, ItemCount: 2, Bytes: 3000, OldestAt: oldTime, NewestAt: oldTime},
			},
			ApprovalGuards: map[string]approvalRetention{
				"op-approved": {submitted: true},
			},
			LegacyRetryParents: map[string]bool{
				legacyParentAudit: true,
			},
			ActiveResumeRoots: map[string]bool{
				inFlightAudit: true,
			},
		},
	}

	s := &Server{storage: t.TempDir(), key: make([]byte, 32)}
	defer registerTestStorageBackend(s, backend)()
	router := newStorageTestRouter(s, actor)

	preview := storageAPIRequest(t, router, "POST", "/api/storage/cleanup/preview", M{}, nil, 200)
	if num(preview, "candidate_count", -1) != 0 || num(preview, "total_reclaimable_bytes", -1) != 0 {
		t.Fatalf("NONE of the protected items should be reclaimable! got %+v", preview)
	}
	if num(preview, "protected_count", 0) != 8 {
		t.Fatalf("expected 8 protected items in preview, got %d items=%+v", num(preview, "protected_count", 0), preview["items"])
	}

	reasons := map[string]string{}
	for _, it := range maps(preview["items"]) {
		if str(it, "status") != "protected" {
			t.Fatalf("expected protected status for %+v", it)
		}
		reasons[str(it, "id")] = str(it, "protection_reason")
	}
	expected := map[string]string{
		inFlightAudit:       "in_flight",
		resumableAudit:      "retention_policy",
		incompleteGateAudit: "retention_policy",
		"op-approved":       "approval_locked",
		"op-contract":       "retention_policy",
		"op-role":           "retention_policy",
		"op-recent-trash":   "retention_policy",
		"op-legacy-parent":  "referenced",
	}
	for id, wantReason := range expected {
		if got := reasons[id]; got != wantReason {
			t.Fatalf("item %s protection_reason=%q, want %q", id, got, wantReason)
		}
	}
}

func TestRemoveUnreferencedBlobsContinuesOnError(t *testing.T) {
	tmp := t.TempDir()
	owner := uid()
	blobsRoot := filepath.Join(tmp, owner, "blobs")

	keepSHA, _ := writeTestBlob(t, tmp, owner, "approval-referenced-keep-blob")
	orphan1, _ := writeTestBlob(t, tmp, owner, "orphan-one-removable")
	orphan2, _ := writeTestBlob(t, tmp, owner, "orphan-two-removable")

	// Create a read-only directory containing an unreferenced blob whose removal fails
	// (if running as non-root) to verify WalkDir continues removing other blobs.
	lockedDir := filepath.Join(blobsRoot, "zz")
	if err := os.MkdirAll(lockedDir, 0700); err != nil {
		t.Fatal(err)
	}
	stuckSHA := "zz" + digest([]byte("stuck"))[2:]
	stuckPath := filepath.Join(lockedDir, stuckSHA)
	if err := os.WriteFile(stuckPath, []byte("stuck"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(lockedDir, 0500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(lockedDir, 0700) })

	removed, _ := removeUnreferencedBlobs(blobsRoot, map[string]bool{keepSHA: true})
	if removed < 2 {
		t.Fatalf("expected at least 2 removable orphan blobs deleted despite locked dir, got %d", removed)
	}
	if _, err := os.Stat(filepath.Join(blobsRoot, keepSHA[:2], keepSHA)); err != nil {
		t.Fatalf("kept blob must remain intact: %v", err)
	}
	if _, err := os.Stat(filepath.Join(blobsRoot, orphan1[:2], orphan1)); !os.IsNotExist(err) {
		t.Fatalf("orphan1 should be removed, err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(blobsRoot, orphan2[:2], orphan2)); !os.IsNotExist(err) {
		t.Fatalf("orphan2 should be removed, err=%v", err)
	}
}

func TestStorageCleanupS1ExactScopeEmptyCandidatesZeroSideEffects(t *testing.T) {
	resetStorageRetentionPolicyForTest()
	t.Cleanup(resetStorageRetentionPolicyForTest)

	owner := uid()
	actor := User{ID: owner, Username: "alice", DisplayName: "Alice", Role: "manager"}
	tmp := t.TempDir()

	keepSHA, _ := writeTestBlob(t, tmp, owner, "live-material-referenced-blob")
	orphan1SHA, orphan1Size := writeTestBlob(t, tmp, owner, "unrelated-unreferenced-blob-one")

	backend := &memStorageBackend{
		storageRoot: tmp,
		inv: storageInventory{
			Owner:              owner,
			Materials:          map[string]bool{"m1": true},
			ActiveMaterialSHAs: map[string]bool{keepSHA: true},
			AllReferencedSHAs:  map[string]bool{keepSHA: true},
		},
	}
	s := &Server{storage: tmp, key: make([]byte, 32)}
	defer registerTestStorageBackend(s, backend)()
	router := newStorageTestRouter(s, actor)

	// Step 1: Preview ONLY temp_artifacts (0 candidates) while orphan1SHA exists on disk.
	prevEmpty := storageAPIRequest(t, router, "POST", "/api/storage/cleanup/preview", M{"categories": []string{"temp_artifacts"}}, nil, 200)
	if num(prevEmpty, "candidate_count", -1) != 0 || num(prevEmpty, "total_reclaimable_bytes", -1) != 0 {
		t.Fatalf("expected 0 candidates for temp_artifacts, got %+v", prevEmpty)
	}
	execEmpty := storageAPIRequest(t, router, "POST", "/api/storage/cleanup/execute", M{"preview_key": str(prevEmpty, "preview_key")}, nil, 200)
	if num(execEmpty, "deleted_count", -1) != 0 || num(execEmpty, "freed_bytes", -1) != 0 || num(execEmpty, "skipped_count", -1) != 0 {
		t.Fatalf("expected zero side effects for empty preview, got %+v", execEmpty)
	}
	// Unrelated orphan blob MUST NOT be swept!
	if _, err := os.Stat(filepath.Join(tmp, owner, "blobs", orphan1SHA[:2], orphan1SHA)); err != nil {
		t.Fatalf("unrelated unreferenced blob was swept during empty temp_artifacts cleanup: %v", err)
	}
	if _, err := os.Stat(filepath.Join(tmp, owner, "blobs", keepSHA[:2], keepSHA)); err != nil {
		t.Fatalf("referenced blob missing: %v", err)
	}
	if len(backend.changeEvents) != 0 {
		t.Fatalf("empty execute must not create workspace log, got %d", len(backend.changeEvents))
	}

	// Step 2: Preview orphan_blobs (captures orphan1SHA), then add orphan2SHA AFTER preview.
	prevOrphan := storageAPIRequest(t, router, "POST", "/api/storage/cleanup/preview", M{"categories": []string{"orphan_blobs"}}, nil, 200)
	if num(prevOrphan, "candidate_count", 0) != 1 {
		t.Fatalf("expected 1 previewed orphan blob, got %+v", prevOrphan)
	}
	orphan2SHA, _ := writeTestBlob(t, tmp, owner, "post-preview-new-orphan-blob-two")

	execOrphan := storageAPIRequest(t, router, "POST", "/api/storage/cleanup/execute", M{"preview_key": str(prevOrphan, "preview_key")}, nil, 200)
	if num(execOrphan, "deleted_count", 0) != 1 || int64(num(execOrphan, "freed_bytes", 0)) != orphan1Size {
		t.Fatalf("expected exact 1 deleted (%d B), got %+v", orphan1Size, execOrphan)
	}
	if _, err := os.Stat(filepath.Join(tmp, owner, "blobs", orphan1SHA[:2], orphan1SHA)); !os.IsNotExist(err) {
		t.Fatalf("previewed orphan1SHA should be deleted, err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(tmp, owner, "blobs", orphan2SHA[:2], orphan2SHA)); err != nil {
		t.Fatalf("post-preview orphan2SHA MUST NOT be deleted, err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(tmp, owner, "blobs", keepSHA[:2], keepSHA)); err != nil {
		t.Fatalf("referenced keepSHA must remain intact, err=%v", err)
	}
}

func TestStorageCleanupS2RetentionFloorCannotBeShortened(t *testing.T) {
	resetStorageRetentionPolicyForTest()
	t.Cleanup(resetStorageRetentionPolicyForTest)

	owner := uid()
	actor := User{ID: owner, Username: "alice", Role: "manager"}
	now := time.Now().UTC()
	justNow := now.Add(-2 * time.Minute)
	threeDaysAgo := now.Add(-3 * 24 * time.Hour)
	tenDaysAgo := now.Add(-10 * 24 * time.Hour)

	backend := &memStorageBackend{
		inv: storageInventory{
			Owner: owner,
			Operations: []storageOperationInfo{
				{Operation: Operation{ID: "op-trash-new", OwnerID: owner, Type: "audit", Title: "刚删除记录", Status: "failed", AuditID: "a-trash-new", DeletedAt: &justNow}, BodyBytes: 300},
				{Operation: Operation{ID: "op-trash-3d", OwnerID: owner, Type: "audit", Title: "3天回收站", Status: "failed", AuditID: "a-trash-3d", DeletedAt: &threeDaysAgo}, BodyBytes: 300},
				{Operation: Operation{ID: "op-trash-10d", OwnerID: owner, Type: "audit", Title: "10天回收站", Status: "failed", AuditID: "a-trash-10d", DeletedAt: &tenDaysAgo}, BodyBytes: 300},
				{Operation: Operation{ID: "op-fail-3d", OwnerID: owner, Type: "audit", Title: "3天失败任务", Status: "failed", AuditID: "a-fail-3d"}, BodyBytes: 300},
				{Operation: Operation{ID: "op-fail-10d", OwnerID: owner, Type: "audit", Title: "10天失败任务", Status: "failed", AuditID: "a-fail-10d"}, BodyBytes: 300},
			},
			Audits: map[string]storageAuditInfo{
				"a-trash-new": {ID: "a-trash-new", OperationID: "op-trash-new", BodyBytes: 500},
				"a-trash-3d":  {ID: "a-trash-3d", OperationID: "op-trash-3d", BodyBytes: 500},
				"a-trash-10d": {ID: "a-trash-10d", OperationID: "op-trash-10d", BodyBytes: 500},
				"a-fail-3d":   {ID: "a-fail-3d", OperationID: "op-fail-3d", BodyBytes: 500},
				"a-fail-10d":  {ID: "a-fail-10d", OperationID: "op-fail-10d", BodyBytes: 500},
			},
			TempGroups: []tempArtifactGroup{
				{AuditID: "a-fail-3d", ItemCount: 2, Bytes: 2048, OldestAt: threeDaysAgo, NewestAt: threeDaysAgo},
				{AuditID: "a-fail-10d", ItemCount: 2, Bytes: 2048, OldestAt: tenDaysAgo, NewestAt: tenDaysAgo},
			},
		},
	}
	s := &Server{storage: t.TempDir(), key: make([]byte, 32)}
	defer registerTestStorageBackend(s, backend)()
	router := newStorageTestRouter(s, actor)

	// Default auto_cleanup_enabled MUST be false.
	stats := storageAPIRequest(t, router, "GET", "/api/storage/stats", nil, nil, 200)
	pol := object(stats["retention_policy"])
	if flag(pol, "auto_cleanup_enabled") || num(pol, "failed_temp_days", 0) != 7 || num(pol, "trash_days", 0) != 7 {
		t.Fatalf("unexpected default retention_policy: %+v", pol)
	}

	// Reject negative, fractional, out-of-range, and non-numeric older_than_days with 422.
	for _, bad := range []any{-1, -100, 1.5, 0.1, 36501, 999999, "7", true} {
		storageAPIRequest(t, router, "POST", "/api/storage/cleanup/preview", M{"older_than_days": bad}, nil, 422)
	}

	// Valid integer < server floor (0 and 3 when server floor is 7) MUST NEVER shorten retention.
	for _, clientDays := range []int{0, 3} {
		prev := storageAPIRequest(t, router, "POST", "/api/storage/cleanup/preview", M{"older_than_days": clientDays}, nil, 200)
		byItem := map[string]M{}
		for _, it := range maps(prev["items"]) {
			byItem[str(it, "id")] = it
		}
		for _, protectedID := range []string{"op-trash-new", "op-trash-3d", "a-fail-3d"} {
			it := byItem[protectedID]
			if str(it, "status") != "protected" || str(it, "protection_reason") != "retention_policy" {
				t.Fatalf("older_than_days=%d shortened server floor for %s: got %+v", clientDays, protectedID, it)
			}
		}
		for _, reclaimableID := range []string{"op-trash-10d", "a-fail-10d"} {
			it := byItem[reclaimableID]
			if str(it, "status") != "reclaimable" {
				t.Fatalf("older_than_days=%d should keep 10d item %s reclaimable, got %+v", clientDays, reclaimableID, it)
			}
		}
		if num(prev, "candidate_count", -1) != 2 {
			t.Fatalf("older_than_days=%d expected 2 reclaimable candidates, got %d", clientDays, num(prev, "candidate_count", -1))
		}
	}

	// Client older_than_days > server floor (30 > 7) MAY lengthen retention (protecting 10d items too).
	prev30 := storageAPIRequest(t, router, "POST", "/api/storage/cleanup/preview", M{"older_than_days": 30}, nil, 200)
	if num(prev30, "candidate_count", -1) != 0 {
		t.Fatalf("older_than_days=30 should protect 10d items too, got candidate_count=%d", num(prev30, "candidate_count", -1))
	}
	// Max boundary 36500 is accepted.
	prevMax := storageAPIRequest(t, router, "POST", "/api/storage/cleanup/preview", M{"older_than_days": 36500}, nil, 200)
	if num(prevMax, "candidate_count", -1) != 0 {
		t.Fatalf("older_than_days=36500 expected 0 candidates, got %+v", prevMax)
	}
}

func TestStorageCleanupS3aActiveResumeProtectsOldTrashedParent(t *testing.T) {
	resetStorageRetentionPolicyForTest()
	t.Cleanup(resetStorageRetentionPolicyForTest)

	owner := uid()
	actor := User{ID: owner, Username: "alice", Role: "manager"}
	now := time.Now().UTC()
	eightDaysAgo := now.Add(-8 * 24 * time.Hour)
	nineDaysAgo := now.Add(-9 * 24 * time.Hour)

	// Case 1: 8-day-old trashed interrupted audit A ALREADY has ActiveResumeRoots[A]=true before preview.
	inv := storageInventory{
		Owner: owner,
		Operations: []storageOperationInfo{
			{
				Operation: Operation{
					ID:        "op-parent-a",
					OwnerID:   owner,
					Type:      "audit",
					Title:     "8天前中断父审核A",
					Status:    "interrupted",
					AuditID:   "audit-a",
					DeletedAt: &eightDaysAgo,
				},
				BodyBytes: 400,
			},
		},
		Audits: map[string]storageAuditInfo{
			"audit-a": {ID: "audit-a", OperationID: "op-parent-a", BodyBytes: 1200},
		},
		TempGroups: []tempArtifactGroup{
			{AuditID: "audit-a", ItemCount: 3, Bytes: 4096, OldestAt: eightDaysAgo, NewestAt: eightDaysAgo},
		},
		ActiveResumeRoots: map[string]bool{
			"audit-a": true,
		},
	}

	trashReason, _ := classifyTrashProtection(inv.Operations[0], inv, now.Add(-7*24*time.Hour))
	if trashReason != "in_flight" {
		t.Fatalf("classifyTrashProtection must return in_flight for trashed audit with ActiveResumeRoots[A]=true, got %q", trashReason)
	}
	tempReason, _, _ := classifyTempArtifactProtection(inv.TempGroups[0], inv.Operations[0], true, inv.Audits["audit-a"], true, inv, now.Add(-7*24*time.Hour))
	if tempReason != "in_flight" {
		t.Fatalf("classifyTempArtifactProtection must return in_flight, got %q", tempReason)
	}

	// Case 2: 9-day-old trashed interrupted audit B has NO active resume at preview,
	// then resume child starts BEFORE execute -> execute MUST skip both trash & temp_artifacts!
	backend := &memStorageBackend{
		inv: storageInventory{
			Owner: owner,
			Operations: []storageOperationInfo{
				{
					Operation: Operation{
						ID:        "op-parent-b",
						OwnerID:   owner,
						Type:      "audit",
						Title:     "9天前中断父审核B",
						Status:    "interrupted",
						AuditID:   "audit-b",
						DeletedAt: &nineDaysAgo,
					},
					BodyBytes: 400,
				},
			},
			Audits: map[string]storageAuditInfo{
				"audit-b": {ID: "audit-b", OperationID: "op-parent-b", BodyBytes: 1200},
			},
			TempGroups: []tempArtifactGroup{
				{AuditID: "audit-b", ItemCount: 2, Bytes: 3072, OldestAt: nineDaysAgo, NewestAt: nineDaysAgo},
			},
			ActiveResumeRoots: map[string]bool{},
		},
	}
	s := &Server{storage: t.TempDir(), key: make([]byte, 32)}
	defer registerTestStorageBackend(s, backend)()
	router := newStorageTestRouter(s, actor)

	prev := storageAPIRequest(t, router, "POST", "/api/storage/cleanup/preview", M{"categories": []string{"trash", "temp_artifacts"}}, nil, 200)
	if num(prev, "candidate_count", 0) != 2 {
		t.Fatalf("expected 2 reclaimable candidates before resume starts, got %+v", prev)
	}

	// Resume child becomes running between preview and execute!
	backend.mu.Lock()
	backend.inv.ActiveResumeRoots["audit-b"] = true
	backend.mu.Unlock()

	execRes := storageAPIRequest(t, router, "POST", "/api/storage/cleanup/execute", M{"preview_key": str(prev, "preview_key")}, nil, 200)
	if num(execRes, "deleted_count", -1) != 0 || num(execRes, "skipped_count", -1) != 2 || num(execRes, "freed_bytes", -1) != 0 {
		t.Fatalf("expected 0 deleted / 2 skipped after resume started, got %+v", execRes)
	}
	for _, sk := range maps(execRes["skipped_items"]) {
		if str(sk, "protection_reason") != "in_flight" {
			t.Fatalf("expected in_flight skip reason, got %+v", sk)
		}
	}
	if len(backend.inv.Operations) != 1 || len(backend.inv.TempGroups) != 1 {
		t.Fatal("trashed parent or its temp artifacts were deleted while resume was running!")
	}
}

func TestStorageCleanupS3bApprovalParseRefCollectionHelper(t *testing.T) {
	body := M{
		"files": []M{
			{"id": "m1", "name": "contract.pdf", "parse_version_id": "pv-files-only"},
		},
		"snapshot": M{
			"files": []M{
				{"id": "m2", "parse_version_id": "pv-snapshot-file"},
			},
		},
		"parent_audit": M{
			"materials": []M{
				{"id": "m3", "parse_version_id": "pv-parent-mat"},
			},
			"contracts": []M{
				{"id": "c1", "parse_version_id": "pv-parent-con", "sha256": digest([]byte("parent-con"))},
			},
		},
		"items": []M{
			{
				"parse_version_id": "pv-item",
				"citations": []M{
					{"parse_version_id": "pv-citation"},
				},
			},
		},
		"report": M{
			"parse_version_id": "pv-report",
		},
	}
	parseKeep := map[string]bool{}
	blobKeep := map[string]bool{}
	collectApprovalParseRefs(body, parseKeep)
	collectApprovalBlobSHAs(body, blobKeep)

	for _, want := range []string{"pv-files-only", "pv-snapshot-file", "pv-parent-mat", "pv-parent-con", "pv-item", "pv-citation", "pv-report"} {
		if !parseKeep[want] {
			t.Fatalf("expected parse_version_id %q in keep set, got %+v", want, parseKeep)
		}
	}
	wantSHA := digest([]byte("parent-con"))
	if !blobKeep[wantSHA] {
		t.Fatalf("expected parent_audit contract sha256 %q in blob keep set, got %+v", wantSHA, blobKeep)
	}
}

type blockingStorageBackend struct {
	inner   *memStorageBackend
	calls   atomic.Int32
	entered chan struct{}
	release chan struct{}
	once    sync.Once
}

func (b *blockingStorageBackend) LoadInventory(owner string) storageInventory {
	return b.inner.LoadInventory(owner)
}

func (b *blockingStorageBackend) ExecuteCleanup(owner string, actor User, previewID string, candidates []cleanupTarget, opts cleanupPreviewOptions, policy storageRetentionPolicy, now time.Time) cleanupExecutionResult {
	b.calls.Add(1)
	b.once.Do(func() {
		if b.entered != nil {
			close(b.entered)
		}
		if b.release != nil {
			<-b.release
		}
	})
	return b.inner.ExecuteCleanup(owner, actor, previewID, candidates, opts, policy, now)
}

func TestStorageCleanupS3cConcurrentIdempotencySerialization(t *testing.T) {
	resetStorageRetentionPolicyForTest()
	t.Cleanup(resetStorageRetentionPolicyForTest)

	owner := uid()
	actor := User{ID: owner, Username: "alice", Role: "admin"}
	oldTime := time.Now().UTC().Add(-10 * 24 * time.Hour)

	makeInner := func() *memStorageBackend {
		return &memStorageBackend{
			inv: storageInventory{
				Owner: owner,
				Operations: []storageOperationInfo{
					{Operation: Operation{ID: "op-t1", OwnerID: owner, Type: "audit", Title: "过期1", Status: "failed", AuditID: "a-t1", DeletedAt: &oldTime}, BodyBytes: 256},
				},
				Audits: map[string]storageAuditInfo{
					"a-t1": {ID: "a-t1", OperationID: "op-t1", BodyBytes: 512},
				},
			},
		}
	}

	t.Run("same_key_different_preview_409", func(t *testing.T) {
		backend := &blockingStorageBackend{
			inner:   makeInner(),
			entered: make(chan struct{}),
			release: make(chan struct{}),
		}
		s := &Server{storage: t.TempDir(), key: make([]byte, 32)}
		defer registerTestStorageBackend(s, backend)()
		router := newStorageTestRouter(s, actor)

		p1 := str(storageAPIRequest(t, router, "POST", "/api/storage/cleanup/preview", M{"categories": []string{"trash"}}, nil, 200), "preview_key")
		p2 := str(storageAPIRequest(t, router, "POST", "/api/storage/cleanup/preview", M{"categories": []string{"trash"}}, nil, 200), "preview_key")
		if p1 == "" || p2 == "" || p1 == p2 {
			t.Fatalf("expected two distinct preview keys, got p1=%q p2=%q", p1, p2)
		}

		idemKey := "idem-concurrent-diff-" + uid()[:8]
		var wg sync.WaitGroup
		var res1 M
		wg.Add(1)
		go func() {
			defer wg.Done()
			res1 = storageAPIRequest(t, router, "POST", "/api/storage/cleanup/execute", M{"preview_key": p1}, map[string]string{"Idempotency-Key": idemKey}, 200)
		}()

		// Wait until Request 1 is actively executing inside ExecuteCleanup.
		<-backend.entered

		// Concurrent Request 2 with SAME Idempotency-Key and DIFFERENT preview_key MUST get 409 immediately!
		storageAPIRequest(t, router, "POST", "/api/storage/cleanup/execute", M{"preview_key": p2}, map[string]string{"Idempotency-Key": idemKey}, 409)

		close(backend.release)
		wg.Wait()

		if backend.calls.Load() != 1 {
			t.Fatalf("ExecuteCleanup must run exactly once, ran %d times", backend.calls.Load())
		}
		if num(res1, "deleted_count", 0) != 1 {
			t.Fatalf("unexpected request 1 result: %+v", res1)
		}

		// Subsequent request with same key and different preview_key also gets 409.
		storageAPIRequest(t, router, "POST", "/api/storage/cleanup/execute", M{"preview_key": p2}, map[string]string{"Idempotency-Key": idemKey}, 409)
		if backend.calls.Load() != 1 {
			t.Fatalf("ExecuteCleanup must still be 1, got %d", backend.calls.Load())
		}
	})

	t.Run("same_key_same_preview_concurrent_replay", func(t *testing.T) {
		backend := &blockingStorageBackend{
			inner:   makeInner(),
			entered: make(chan struct{}),
			release: make(chan struct{}),
		}
		s := &Server{storage: t.TempDir(), key: make([]byte, 32)}
		defer registerTestStorageBackend(s, backend)()
		router := newStorageTestRouter(s, actor)

		p1 := str(storageAPIRequest(t, router, "POST", "/api/storage/cleanup/preview", M{"categories": []string{"trash"}}, nil, 200), "preview_key")
		idemKey := "idem-concurrent-same-" + uid()[:8]

		var wg sync.WaitGroup
		var res1, res2 M
		wg.Add(2)
		go func() {
			defer wg.Done()
			res1 = storageAPIRequest(t, router, "POST", "/api/storage/cleanup/execute", M{"preview_key": p1}, map[string]string{"Idempotency-Key": idemKey}, 200)
		}()
		<-backend.entered
		go func() {
			defer wg.Done()
			res2 = storageAPIRequest(t, router, "POST", "/api/storage/cleanup/execute", M{"preview_key": p1}, map[string]string{"Idempotency-Key": idemKey}, 200)
		}()

		// Give goroutine 2 a brief moment to park on inFlight.done, then release.
		time.Sleep(25 * time.Millisecond)
		close(backend.release)
		wg.Wait()

		if backend.calls.Load() != 1 {
			t.Fatalf("concurrent same-key same-preview must execute once, ran %d times", backend.calls.Load())
		}
		if pack(res1) != pack(res2) {
			t.Fatalf("replayed result diverged: %+v vs %+v", res1, res2)
		}
	})

	t.Run("concurrent_storm_same_key_distinct_previews", func(t *testing.T) {
		backend := &blockingStorageBackend{inner: makeInner()}
		s := &Server{storage: t.TempDir(), key: make([]byte, 32)}
		defer registerTestStorageBackend(s, backend)()
		router := newStorageTestRouter(s, actor)

		const n = 8
		keys := make([]string, n)
		for i := 0; i < n; i++ {
			keys[i] = str(storageAPIRequest(t, router, "POST", "/api/storage/cleanup/preview", M{"categories": []string{"trash"}}, nil, 200), "preview_key")
		}
		idemKey := "idem-storm-" + uid()[:8]
		start := make(chan struct{})
		var okCount, conflictCount atomic.Int32
		var wg sync.WaitGroup
		for i := 0; i < n; i++ {
			pk := keys[i]
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				var buf bytes.Buffer
				_ = json.NewEncoder(&buf).Encode(M{"preview_key": pk})
				req := httptest.NewRequest("POST", "/api/storage/cleanup/execute", &buf)
				req.Header.Set("Content-Type", "application/json")
				req.Header.Set("Idempotency-Key", idemKey)
				rec := httptest.NewRecorder()
				router.ServeHTTP(rec, req)
				switch rec.Code {
				case 200:
					okCount.Add(1)
				case 409:
					conflictCount.Add(1)
				default:
					t.Errorf("unexpected HTTP status %d: %s", rec.Code, rec.Body.String())
				}
			}()
		}
		close(start)
		wg.Wait()

		if okCount.Load() != 1 || conflictCount.Load() != n-1 || backend.calls.Load() != 1 {
			t.Fatalf("expected 1x200, %dx409, 1 execution; got 200=%d 409=%d exec=%d",
				n-1, okCount.Load(), conflictCount.Load(), backend.calls.Load())
		}
	})
}

func storageMySQLRequest(t *testing.T, api *gin.Engine, token, method, path string, body M, extraHeaders map[string]string, wantStatus int) M {
	t.Helper()
	headers := map[string]string{"Authorization": "Bearer " + token}
	for k, v := range extraHeaders {
		headers[k] = v
	}
	return storageAPIRequest(t, api, method, "/api"+path, body, headers, wantStatus)
}

func TestStorageCleanupMySQLS1ExactScopeAndTrashSpecificBlobs(t *testing.T) {
	resetStorageRetentionPolicyForTest()
	t.Cleanup(resetStorageRetentionPolicyForTest)

	db := openTestDatabase(t, "AUDIT_APPROVAL_TEST_DSN")
	if err := migrateSchema(db); err != nil {
		t.Fatal(err)
	}
	d := db.Begin()
	check(d)
	defer d.Rollback()

	tmp := t.TempDir()
	s := &Server{db: d, storage: tmp, key: make([]byte, 32)}
	u := tagTestUser(d)
	token := issueSession(d, u.ID, "local")
	api := s.router()

	// Seed a live material + parse + referenced blob on disk.
	keepSHA, _ := writeTestBlob(t, tmp, u.ID, "mysql-s1-live-referenced-material-content")
	matLive := createEntity(d, u.ID, "material", "", "live.txt", M{"sha256": keepSHA, "parse_version_id": "pv-live"})
	check(d.Create(&Parse{ID: "pv-live", OwnerID: u.ID, MaterialID: matLive.ID, Sha256: keepSHA, Body: pack(M{"segments": []M{}})}))

	// Drop an unrelated unreferenced orphan blob on disk.
	orphan1SHA, orphan1Size := writeTestBlob(t, tmp, u.ID, "mysql-s1-unreferenced-orphan-blob-1")

	// 1. Preview ONLY temp_artifacts (0 candidates) -> execute MUST have zero DB/disk side effects.
	prevEmpty := storageMySQLRequest(t, api, token, "POST", "/storage/cleanup/preview", M{"categories": []string{"temp_artifacts"}}, nil, 200)
	if num(prevEmpty, "candidate_count", -1) != 0 || num(prevEmpty, "total_reclaimable_bytes", -1) != 0 {
		t.Fatalf("expected 0 candidates for temp_artifacts, got %+v", prevEmpty)
	}
	execEmpty := storageMySQLRequest(t, api, token, "POST", "/storage/cleanup/execute", M{"preview_key": str(prevEmpty, "preview_key")}, nil, 200)
	if num(execEmpty, "deleted_count", -1) != 0 || num(execEmpty, "freed_bytes", -1) != 0 {
		t.Fatalf("empty execute must report 0/0, got %+v", execEmpty)
	}
	if _, err := os.Stat(filepath.Join(tmp, u.ID, "blobs", orphan1SHA[:2], orphan1SHA)); err != nil {
		t.Fatalf("S1 REGRESSION: unreferenced blob deleted on empty temp_artifacts cleanup: %v", err)
	}
	if _, err := os.Stat(filepath.Join(tmp, u.ID, "blobs", keepSHA[:2], keepSHA)); err != nil {
		t.Fatalf("referenced blob missing: %v", err)
	}
	var changeCount int64
	check(d.Model(&Operation{}).Where("owner_id=? AND type='change' AND body->>'$.action'='storage_cleanup'", u.ID).Count(&changeCount))
	if changeCount != 0 {
		t.Fatalf("empty execute must not log workspace cleanup change, got %d", changeCount)
	}

	// 2. Preview orphan_blobs (only orphan1SHA), add orphan2SHA after preview -> execute removes ONLY orphan1SHA.
	prevOrphan := storageMySQLRequest(t, api, token, "POST", "/storage/cleanup/preview", M{"categories": []string{"orphan_blobs"}}, nil, 200)
	if num(prevOrphan, "candidate_count", 0) != 1 {
		t.Fatalf("expected 1 previewed orphan blob, got %+v", prevOrphan)
	}
	orphan2SHA, _ := writeTestBlob(t, tmp, u.ID, "mysql-s1-post-preview-orphan-blob-2")

	execOrphan := storageMySQLRequest(t, api, token, "POST", "/storage/cleanup/execute", M{"preview_key": str(prevOrphan, "preview_key")}, nil, 200)
	if num(execOrphan, "deleted_count", 0) != 1 || int64(num(execOrphan, "freed_bytes", 0)) != orphan1Size {
		t.Fatalf("expected deleted_count=1 freed_bytes=%d, got %+v", orphan1Size, execOrphan)
	}
	if _, err := os.Stat(filepath.Join(tmp, u.ID, "blobs", orphan1SHA[:2], orphan1SHA)); !os.IsNotExist(err) {
		t.Fatalf("orphan1SHA should be removed, err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(tmp, u.ID, "blobs", orphan2SHA[:2], orphan2SHA)); err != nil {
		t.Fatalf("post-preview orphan2SHA MUST stay on disk, err=%v", err)
	}
	var logOp Operation
	check(d.Where("owner_id=? AND type='change' AND body->>'$.action'='storage_cleanup'", u.ID).Order("created_at DESC").First(&logOp))
	logBody := unpack(logOp.Body)
	if num(logBody, "deleted_count", 0) != 1 || int64(num(logBody, "freed_bytes", 0)) != orphan1Size {
		t.Fatalf("workspace log mismatch: %+v", logBody)
	}

	// 3. Purge an expired trash audit -> deletes ONLY the trashed audit's newly unreferenced blob, NOT orphan2SHA!
	trashBlobSHA, _ := writeTestBlob(t, tmp, u.ID, "mysql-s1-trashed-audit-specific-blob")
	oldDeleted := time.Now().UTC().Add(-9 * 24 * time.Hour)
	trashMatID := uid()
	trashParseID := uid()
	check(d.Create(&Parse{ID: trashParseID, OwnerID: u.ID, MaterialID: trashMatID, Sha256: trashBlobSHA, Body: pack(M{"segments": []M{}})}))
	trashAuditID := uid()
	trashOp := Operation{
		ID:        uid(),
		OwnerID:   u.ID,
		Type:      "audit",
		Title:     "9天前过期回收站",
		Status:    "failed",
		AuditID:   trashAuditID,
		Body:      pack(M{}),
		DeletedAt: &oldDeleted,
	}
	check(d.Create(&trashOp))
	check(d.Create(&Audit{
		ID:          trashAuditID,
		OwnerID:     u.ID,
		OperationID: trashOp.ID,
		Body: pack(M{
			"materials": []M{{"id": trashMatID, "name": "old.txt", "sha256": trashBlobSHA, "parse_version_id": trashParseID}},
		}),
	}))

	prevTrash := storageMySQLRequest(t, api, token, "POST", "/storage/cleanup/preview", M{"categories": []string{"trash"}}, nil, 200)
	if num(prevTrash, "candidate_count", 0) != 1 {
		t.Fatalf("expected 1 reclaimable trash item, got %+v", prevTrash)
	}
	execTrash := storageMySQLRequest(t, api, token, "POST", "/storage/cleanup/execute", M{"preview_key": str(prevTrash, "preview_key")}, nil, 200)
	if num(execTrash, "deleted_count", 0) != 1 {
		t.Fatalf("expected 1 deleted trash item, got %+v", execTrash)
	}
	if _, err := os.Stat(filepath.Join(tmp, u.ID, "blobs", trashBlobSHA[:2], trashBlobSHA)); !os.IsNotExist(err) {
		t.Fatalf("purged trash item's specific unreferenced blob should be deleted, err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(tmp, u.ID, "blobs", orphan2SHA[:2], orphan2SHA)); err != nil {
		t.Fatalf("unrelated orphan2SHA MUST NOT be touched by trash purge, err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(tmp, u.ID, "blobs", keepSHA[:2], keepSHA)); err != nil {
		t.Fatalf("referenced keepSHA MUST remain on disk, err=%v", err)
	}
}

func TestStorageCleanupMySQLS2RetentionFloorAndValidation(t *testing.T) {
	resetStorageRetentionPolicyForTest()
	t.Cleanup(resetStorageRetentionPolicyForTest)

	db := openTestDatabase(t, "AUDIT_APPROVAL_TEST_DSN")
	if err := migrateSchema(db); err != nil {
		t.Fatal(err)
	}
	d := db.Begin()
	check(d)
	defer d.Rollback()

	s := &Server{db: d, storage: t.TempDir(), key: make([]byte, 32)}
	u := tagTestUser(d)
	token := issueSession(d, u.ID, "local")
	api := s.router()

	// Create a freshly trashed record via DELETE /api/records/:id and a recent failed audit with temp artifacts.
	op := deletionTestReport(d, u.ID, u)
	storageMySQLRequest(t, api, token, "DELETE", "/records/"+op.ID, nil, nil, 200)

	failAuditID := uid()
	failOp := Operation{ID: uid(), OwnerID: u.ID, Type: "audit", Title: "近期失败任务", Status: "failed", AuditID: failAuditID, Body: pack(M{})}
	check(d.Create(&failOp))
	check(d.Create(&Audit{ID: failAuditID, OwnerID: u.ID, OperationID: failOp.ID, Body: pack(M{})}))
	store := newEntityTempArtifactStore(d)
	if err := store.Put(context.Background(), u.ID, failAuditID, "fb_receipt:01", M{"marks": "NNNN"}); err != nil {
		t.Fatal(err)
	}

	// Default policy: auto_cleanup_enabled=false, floor=7/7.
	stats := storageMySQLRequest(t, api, token, "GET", "/storage/stats", nil, nil, 200)
	pol := object(stats["retention_policy"])
	if flag(pol, "auto_cleanup_enabled") || num(pol, "trash_days", 0) != 7 || num(pol, "failed_temp_days", 0) != 7 {
		t.Fatalf("unexpected MySQL retention_policy: %+v", pol)
	}

	// Invalid values rejected.
	for _, bad := range []any{-1, 1.5, 999999} {
		storageMySQLRequest(t, api, token, "POST", "/storage/cleanup/preview", M{"older_than_days": bad}, nil, 422)
	}

	// older_than_days=0 MUST NOT turn fresh trash or recent failed temp into reclaimable!
	prev := storageMySQLRequest(t, api, token, "POST", "/storage/cleanup/preview", M{
		"categories":      []string{"trash", "temp_artifacts"},
		"older_than_days": 0,
	}, nil, 200)
	if num(prev, "candidate_count", -1) != 0 {
		t.Fatalf("S2 REGRESSION: older_than_days=0 bypassed 7-day floor! prev=%+v", prev)
	}
	items := map[string]M{}
	for _, it := range maps(prev["items"]) {
		items[str(it, "id")] = it
	}
	for _, id := range []string{op.ID, failAuditID} {
		if str(items[id], "status") != "protected" || str(items[id], "protection_reason") != "retention_policy" {
			t.Fatalf("item %s must be protected(retention_policy), got %+v", id, items[id])
		}
	}
}

func TestStorageCleanupMySQLS3aActiveResumeAndS3bApprovalParseOnly(t *testing.T) {
	resetStorageRetentionPolicyForTest()
	t.Cleanup(resetStorageRetentionPolicyForTest)

	db := openTestDatabase(t, "AUDIT_APPROVAL_TEST_DSN")
	if err := migrateSchema(db); err != nil {
		t.Fatal(err)
	}
	d := db.Begin()
	check(d)
	defer d.Rollback()

	tmp := t.TempDir()
	s := &Server{db: d, storage: tmp, key: make([]byte, 32)}
	u := tagTestUser(d)
	token := issueSession(d, u.ID, "local")
	api := s.router()
	store := newEntityTempArtifactStore(d)

	oldTime := time.Now().UTC().Add(-9 * 24 * time.Hour)
	seedOldInterruptedTrashed := func(title string) (Operation, string) {
		auditID := uid()
		op := Operation{
			ID:        uid(),
			OwnerID:   u.ID,
			Type:      "audit",
			Title:     title,
			Status:    "interrupted",
			AuditID:   auditID,
			Body:      pack(M{}),
			DeletedAt: &oldTime,
		}
		check(d.Create(&op))
		check(d.Create(&Audit{ID: auditID, OwnerID: u.ID, OperationID: op.ID, Body: pack(M{})}))
		if err := store.Put(context.Background(), u.ID, auditID, "stage1_receipt", M{"marks": "NCU"}); err != nil {
			t.Fatal(err)
		}
		check(d.Model(&Entity{}).
			Where("owner_id=? AND kind=? AND parent_id=?", u.ID, tempArtifactKind, auditID).
			Updates(map[string]any{"created_at": oldTime, "updated_at": oldTime}))
		return op, auditID
	}

	// --- S3a Part 1: 9-day-old trashed interrupted parent A with running resume child BEFORE preview ---
	opA, auditA := seedOldInterruptedTrashed("9天前中断审核A")
	childA := Operation{
		ID:      uid(),
		OwnerID: u.ID,
		Type:    "retry",
		Title:   "续核子任务A",
		Status:  "running",
		AuditID: uid(),
		Body:    pack(M{"resume_root_id": auditA}),
	}
	check(d.Create(&childA))
	check(d.Create(&Audit{ID: childA.AuditID, OwnerID: u.ID, OperationID: childA.ID, ParentID: auditA, Body: pack(M{"resume_root_id": auditA})}))

	prevA := storageMySQLRequest(t, api, token, "POST", "/storage/cleanup/preview", M{"categories": []string{"trash", "temp_artifacts"}}, nil, 200)
	byIDA := map[string]M{}
	for _, it := range maps(prevA["items"]) {
		byIDA[str(it, "id")] = it
	}
	if str(byIDA[opA.ID], "status") != "protected" || str(byIDA[opA.ID], "protection_reason") != "in_flight" {
		t.Fatalf("S3a: trashed parent A must be protected(in_flight) in preview, got %+v", byIDA[opA.ID])
	}
	if str(byIDA[auditA], "status") != "protected" || str(byIDA[auditA], "protection_reason") != "in_flight" {
		t.Fatalf("S3a: parent A temp artifacts must be protected(in_flight) in preview, got %+v", byIDA[auditA])
	}

	// --- S3a Part 2: 9-day-old trashed interrupted parent B where resume child turns running AFTER preview ---
	opB, auditB := seedOldInterruptedTrashed("9天前中断审核B")
	prevB := storageMySQLRequest(t, api, token, "POST", "/storage/cleanup/preview", M{"categories": []string{"trash", "temp_artifacts"}}, nil, 200)
	if num(prevB, "candidate_count", 0) != 2 {
		t.Fatalf("expected 2 candidates for parent B before resume child starts, got %+v", prevB)
	}

	// Resume child starts between preview and execute (linked via parent_audit_id in body)!
	childB := Operation{
		ID:      uid(),
		OwnerID: u.ID,
		Type:    "retry",
		Title:   "续核子任务B",
		Status:  "running",
		AuditID: uid(),
		Body:    pack(M{"parent_audit_id": auditB}),
	}
	check(d.Create(&childB))
	check(d.Create(&Audit{ID: childB.AuditID, OwnerID: u.ID, OperationID: childB.ID, Body: pack(M{"parent_audit_id": auditB})}))

	execB := storageMySQLRequest(t, api, token, "POST", "/storage/cleanup/execute", M{"preview_key": str(prevB, "preview_key")}, nil, 200)
	if num(execB, "deleted_count", -1) != 0 || num(execB, "skipped_count", -1) != 2 {
		t.Fatalf("S3a REGRESSION: execute must skip parent B trash + temp when resume started after preview, got %+v", execB)
	}
	for _, sk := range maps(execB["skipped_items"]) {
		if str(sk, "protection_reason") != "in_flight" {
			t.Fatalf("expected in_flight skip reason, got %+v", sk)
		}
	}
	var opBCount, tempBCount int64
	check(d.Model(&Operation{}).Where("owner_id=? AND id=?", u.ID, opB.ID).Count(&opBCount))
	check(d.Model(&Entity{}).Where("owner_id=? AND kind=? AND parent_id=?", u.ID, tempArtifactKind, auditB).Count(&tempBCount))
	if opBCount != 1 || tempBCount != 1 {
		t.Fatalf("S3a REGRESSION: parent B op (%d) or audit_temp (%d) was deleted!", opBCount, tempBCount)
	}

	// --- S3b: Unrelated approval referencing ONLY files[].parse_version_id (NO sha256) ---
	// Old trashed audit P references deleted material matP (parseP + blobPSHA).
	// Purging P MUST keep BOTH parseP in ma_parses AND blobPSHA on disk!
	matP := uid()
	parseP := uid()
	blobPSHA, _ := writeTestBlob(t, tmp, u.ID, "mysql-s3b-approval-parse-only-protected-blob")
	check(d.Create(&Parse{
		ID:         parseP,
		OwnerID:    u.ID,
		MaterialID: matP,
		Sha256:     blobPSHA,
		Body:       pack(M{"segments": []M{{"index": 1, "text": "审批快照引用的原文"}}}),
	}))
	// Unrelated approval referencing ONLY parse_version_id (explicitly NO sha256!).
	createEntity(d, u.ID, "approval", "", "无关审批单", M{
		"status":       "approved",
		"operation_id": uid(),
		"source_id":    uid(),
		"files": []M{
			{"id": matP, "name": "contract.pdf", "parse_version_id": parseP},
		},
	})
	// Old 10-day-old trashed audit P referencing matP / parseP / blobPSHA.
	tenDaysAgo := time.Now().UTC().Add(-10 * 24 * time.Hour)
	auditP := uid()
	opP := Operation{
		ID:        uid(),
		OwnerID:   u.ID,
		Type:      "audit",
		Title:     "10天前旧审核P",
		Status:    "failed",
		AuditID:   auditP,
		Body:      pack(M{}),
		DeletedAt: &tenDaysAgo,
	}
	check(d.Create(&opP))
	check(d.Create(&Audit{
		ID:          auditP,
		OwnerID:     u.ID,
		OperationID: opP.ID,
		Body: pack(M{
			"materials": []M{{"id": matP, "name": "contract.pdf", "sha256": blobPSHA, "parse_version_id": parseP}},
		}),
	}))

	prevP := storageMySQLRequest(t, api, token, "POST", "/storage/cleanup/preview", M{"categories": []string{"trash"}}, nil, 200)
	if num(prevP, "candidate_count", 0) != 1 {
		t.Fatalf("expected 1 reclaimable trash item (opP), got %+v", prevP)
	}
	execP := storageMySQLRequest(t, api, token, "POST", "/storage/cleanup/execute", M{"preview_key": str(prevP, "preview_key")}, nil, 200)
	if num(execP, "deleted_count", 0) != 1 {
		t.Fatalf("expected opP purged, got %+v", execP)
	}

	// Verify parseP STILL exists in ma_parses AND blobPSHA STILL exists on disk!
	var parseCount int64
	check(d.Model(&Parse{}).Where("owner_id=? AND id=?", u.ID, parseP).Count(&parseCount))
	if parseCount != 1 {
		t.Fatalf("S3b REGRESSION: approval-referenced parse_version_id %s was deleted!", parseP)
	}
	if _, err := os.Stat(filepath.Join(tmp, u.ID, "blobs", blobPSHA[:2], blobPSHA)); err != nil {
		t.Fatalf("S3b REGRESSION: original blob %s for approval parse_version_id was deleted: %v", blobPSHA, err)
	}
	if !approvalReferencedParseVersions(d, u.ID)[parseP] {
		t.Fatalf("approvalReferencedParseVersions missing %s", parseP)
	}
	if !referencedBlobHashes(d, u.ID)[blobPSHA] {
		t.Fatalf("referencedBlobHashes missing %s", blobPSHA)
	}
	// Neither parseP nor blobPSHA may show up as orphan_blobs after purging P!
	prevAfter := storageMySQLRequest(t, api, token, "POST", "/storage/cleanup/preview", M{"categories": []string{"orphan_blobs"}}, nil, 200)
	if num(prevAfter, "candidate_count", -1) != 0 {
		t.Fatalf("S3b REGRESSION: approval-backed parse or blob leaked into orphan_blobs: %+v", prevAfter)
	}

	// Verify referencedBlobHashes resolves blob even if Parse.Sha256 column is empty and sha256 lives in Parse.Body!
	parseMetaOnly := uid()
	metaBlobSHA, _ := writeTestBlob(t, tmp, u.ID, "mysql-s3b-parse-body-sha256-fallback")
	check(d.Create(&Parse{
		ID:         parseMetaOnly,
		OwnerID:    u.ID,
		MaterialID: uid(),
		Sha256:     "",
		Body:       pack(M{"sha256": metaBlobSHA}),
	}))
	createEntity(d, u.ID, "approval", "", "仅含snapshot解析引用审批单", M{
		"status": "approved",
		"snapshot": M{
			"files": []M{{"parse_version_id": parseMetaOnly}},
		},
	})
	if !referencedBlobHashes(d, u.ID)[metaBlobSHA] {
		t.Fatalf("referencedBlobHashes failed to resolve sha256 from Parse.Body for approval snapshot parse_version_id")
	}
}

func TestStorageCleanupCaseD_CaseE_PendingApprovalTemp(t *testing.T) {
	resetStorageRetentionPolicyForTest()
	t.Cleanup(resetStorageRetentionPolicyForTest)
	configureStorageRetentionPolicy(storageRetentionPolicy{
		FailedTempDays:     14,
		TrashDays:          7,
		AutoCleanupEnabled: false,
	})

	owner := uid()
	actor := User{ID: owner, Username: "alice", Role: "admin"}
	now := time.Now().UTC()
	nineDaysAgo := now.Add(-9 * 24 * time.Hour)
	sixteenDaysAgo := now.Add(-16 * 24 * time.Hour)

	t.Run("case_d_dependent_temp_retention_asymmetry", func(t *testing.T) {
		backend := &memStorageBackend{
			inv: storageInventory{
				Owner: owner,
				Operations: []storageOperationInfo{
					{
						Operation: Operation{
							ID:        "op-d",
							OwnerID:   owner,
							Type:      "audit",
							Title:     "9天前中断审核D",
							Status:    "interrupted",
							AuditID:   "audit-d",
							DeletedAt: &nineDaysAgo,
						},
						BodyBytes: 400,
					},
				},
				Audits: map[string]storageAuditInfo{
					"audit-d": {ID: "audit-d", OperationID: "op-d", BodyBytes: 1200},
				},
				TempGroups: []tempArtifactGroup{
					{AuditID: "audit-d", ItemCount: 2, Bytes: 2048, OldestAt: nineDaysAgo, NewestAt: nineDaysAgo},
				},
			},
		}
		s := &Server{storage: t.TempDir(), key: make([]byte, 32)}
		defer registerTestStorageBackend(s, backend)()
		router := newStorageTestRouter(s, actor)

		// temp_artifacts preview: 9d < 14d -> protected(retention_policy).
		prevTemp := storageAPIRequest(t, router, "POST", "/api/storage/cleanup/preview", M{"categories": []string{"temp_artifacts"}}, nil, 200)
		if num(prevTemp, "candidate_count", -1) != 0 {
			t.Fatalf("Case D: expected 0 temp candidates, got %+v", prevTemp)
		}
		// trash-only preview: MUST ALSO protect op-d because its dependent temp row is protected (9 < 14)!
		prevTrash := storageAPIRequest(t, router, "POST", "/api/storage/cleanup/preview", M{"categories": []string{"trash"}}, nil, 200)
		if num(prevTrash, "candidate_count", -1) != 0 {
			t.Fatalf("Case D REGRESSION: trash preview must protect op-d when dependent temp is protected, got %+v", prevTrash)
		}
		items := maps(prevTrash["items"])
		if len(items) != 1 || str(items[0], "status") != "protected" || str(items[0], "protection_reason") != "retention_policy" {
			t.Fatalf("Case D: unexpected trash preview items: %+v", items)
		}
		execTrash := storageAPIRequest(t, router, "POST", "/api/storage/cleanup/execute", M{"preview_key": str(prevTrash, "preview_key")}, nil, 200)
		if num(execTrash, "deleted_count", -1) != 0 || len(backend.inv.Operations) != 1 || len(backend.inv.TempGroups) != 1 {
			t.Fatalf("Case D REGRESSION: op-d or its temp row was deleted: exec=%+v", execTrash)
		}
	})

	t.Run("case_e_unselected_temp_and_post_preview_fresh_temp", func(t *testing.T) {
		backend := &memStorageBackend{
			inv: storageInventory{
				Owner: owner,
				Operations: []storageOperationInfo{
					// E1: 9d in trash, ALREADY has a 16d temp row.
					{Operation: Operation{ID: "op-e1", OwnerID: owner, Type: "audit", Title: "审核E1", Status: "interrupted", AuditID: "audit-e1", DeletedAt: &nineDaysAgo}, BodyBytes: 300},
					// E2: 9d in trash, 0 temp rows at preview; fresh temp row added AFTER preview.
					{Operation: Operation{ID: "op-e2", OwnerID: owner, Type: "audit", Title: "审核E2", Status: "interrupted", AuditID: "audit-e2", DeletedAt: &nineDaysAgo}, BodyBytes: 300},
				},
				Audits: map[string]storageAuditInfo{
					"audit-e1": {ID: "audit-e1", OperationID: "op-e1", BodyBytes: 900},
					"audit-e2": {ID: "audit-e2", OperationID: "op-e2", BodyBytes: 900},
				},
				TempGroups: []tempArtifactGroup{
					{AuditID: "audit-e1", ItemCount: 1, Bytes: 1024, OldestAt: sixteenDaysAgo, NewestAt: sixteenDaysAgo},
				},
			},
		}
		s := &Server{storage: t.TempDir(), key: make([]byte, 32)}
		defer registerTestStorageBackend(s, backend)()
		router := newStorageTestRouter(s, actor)

		// Trash-only preview: E1 MUST be protected (unselected dependent temp), E2 is reclaimable (no temp yet).
		prevTrash := storageAPIRequest(t, router, "POST", "/api/storage/cleanup/preview", M{"categories": []string{"trash"}}, nil, 200)
		byID := map[string]M{}
		for _, it := range maps(prevTrash["items"]) {
			byID[str(it, "id")] = it
		}
		if str(byID["op-e1"], "status") != "protected" || str(byID["op-e1"], "protection_reason") != "referenced" {
			t.Fatalf("Case E1 REGRESSION: trash-only preview must protect audit with unselected temp row, got %+v", byID["op-e1"])
		}
		if str(byID["op-e2"], "status") != "reclaimable" || num(prevTrash, "candidate_count", 0) != 1 {
			t.Fatalf("Case E2: expected op-e2 reclaimable alone, got %+v", prevTrash)
		}

		// Insert a fresh temp row for E2 AFTER preview and BEFORE execute!
		backend.mu.Lock()
		backend.inv.TempGroups = append(backend.inv.TempGroups, tempArtifactGroup{
			AuditID: "audit-e2", ItemCount: 1, Bytes: 512, OldestAt: now, NewestAt: now,
		})
		backend.mu.Unlock()

		execTrash := storageAPIRequest(t, router, "POST", "/api/storage/cleanup/execute", M{"preview_key": str(prevTrash, "preview_key")}, nil, 200)
		if num(execTrash, "deleted_count", -1) != 0 || num(execTrash, "skipped_count", -1) != 1 {
			t.Fatalf("Case E2 REGRESSION: execute must skip op-e2 after fresh temp row inserted, got %+v", execTrash)
		}
		if len(backend.inv.Operations) != 2 || len(backend.inv.TempGroups) != 2 {
			t.Fatalf("Case E REGRESSION: expected both ops and both temp rows intact, ops=%d temps=%d", len(backend.inv.Operations), len(backend.inv.TempGroups))
		}
	})

	t.Run("pending_approval_with_16_day_old_temp_row", func(t *testing.T) {
		backend := &memStorageBackend{
			inv: storageInventory{
				Owner: owner,
				Operations: []storageOperationInfo{
					{Operation: Operation{ID: "op-pend", OwnerID: owner, Type: "audit", Title: "待审批16天任务", Status: "interrupted", AuditID: "audit-pend", DeletedAt: &sixteenDaysAgo}, BodyBytes: 300},
				},
				Audits: map[string]storageAuditInfo{
					"audit-pend": {ID: "audit-pend", OperationID: "op-pend", BodyBytes: 900},
				},
				TempGroups: []tempArtifactGroup{
					{AuditID: "audit-pend", ItemCount: 2, Bytes: 2048, OldestAt: sixteenDaysAgo, NewestAt: sixteenDaysAgo},
				},
				Approvals: []storageApprovalInfo{
					{ID: "ap-pend", OperationID: "op-pend", SourceID: "audit-pend", Status: "pending"},
				},
				ApprovalGuards: map[string]approvalRetention{
					"op-pend": {submitted: true, unsettled: true},
				},
			},
		}
		s := &Server{storage: t.TempDir(), key: make([]byte, 32)}
		defer registerTestStorageBackend(s, backend)()
		router := newStorageTestRouter(s, actor)

		prev := storageAPIRequest(t, router, "POST", "/api/storage/cleanup/preview", M{"categories": []string{"temp_artifacts", "trash"}}, nil, 200)
		if num(prev, "candidate_count", -1) != 0 || num(prev, "protected_count", 0) != 2 {
			t.Fatalf("pending approval + 16d temp must be 0 reclaimable / 2 protected, got %+v", prev)
		}
		for _, it := range maps(prev["items"]) {
			if str(it, "status") != "protected" || str(it, "protection_reason") != "approval_locked" {
				t.Fatalf("expected approval_locked for %+v", it)
			}
		}

		// Also verify race: pending approval created AFTER preview of 16d temp + trash.
		backend.mu.Lock()
		backend.inv.Approvals = nil
		backend.inv.ApprovalGuards = map[string]approvalRetention{}
		backend.mu.Unlock()

		prevRace := storageAPIRequest(t, router, "POST", "/api/storage/cleanup/preview", M{"categories": []string{"temp_artifacts", "trash"}}, nil, 200)
		if num(prevRace, "candidate_count", 0) != 2 {
			t.Fatalf("expected 2 candidates before approval created, got %+v", prevRace)
		}
		backend.mu.Lock()
		backend.inv.Approvals = []storageApprovalInfo{{ID: "ap-race", OperationID: "op-pend", SourceID: "audit-pend", Status: "pending"}}
		backend.inv.ApprovalGuards["op-pend"] = approvalRetention{submitted: true, unsettled: true}
		backend.mu.Unlock()

		execRace := storageAPIRequest(t, router, "POST", "/api/storage/cleanup/execute", M{"preview_key": str(prevRace, "preview_key")}, nil, 200)
		if num(execRace, "deleted_count", -1) != 0 || num(execRace, "skipped_count", -1) != 2 {
			t.Fatalf("expected 0 deleted / 2 skipped after pending approval created, got %+v", execRace)
		}
		for _, sk := range maps(execRace["skipped_items"]) {
			if str(sk, "protection_reason") != "approval_locked" {
				t.Fatalf("expected approval_locked skip reason, got %+v", sk)
			}
		}
	})
}

func TestStorageCleanupMySQLCaseD_CaseE_PendingApprovalTemp(t *testing.T) {
	resetStorageRetentionPolicyForTest()
	t.Cleanup(resetStorageRetentionPolicyForTest)
	configureStorageRetentionPolicy(storageRetentionPolicy{
		FailedTempDays:     14,
		TrashDays:          7,
		AutoCleanupEnabled: false,
	})

	db := openTestDatabase(t, "AUDIT_APPROVAL_TEST_DSN")
	if err := migrateSchema(db); err != nil {
		t.Fatal(err)
	}
	d := db.Begin()
	check(d)
	defer d.Rollback()

	s := &Server{db: d, storage: t.TempDir(), key: make([]byte, 32)}
	u := tagTestUser(d)
	token := issueSession(d, u.ID, "local")
	api := s.router()
	store := newEntityTempArtifactStore(d)

	now := time.Now().UTC()
	nineDaysAgo := now.Add(-9 * 24 * time.Hour)
	sixteenDaysAgo := now.Add(-16 * 24 * time.Hour)
	twentyDaysAgo := now.Add(-20 * 24 * time.Hour)

	seedAuditWithTemp := func(title string, deletedAt time.Time, tempAge *time.Time, tempName string) (Operation, string) {
		auditID := uid()
		op := Operation{
			ID:        uid(),
			OwnerID:   u.ID,
			Type:      "audit",
			Title:     title,
			Status:    "interrupted",
			AuditID:   auditID,
			Body:      pack(M{}),
			DeletedAt: &deletedAt,
		}
		check(d.Create(&op))
		check(d.Create(&Audit{ID: auditID, OwnerID: u.ID, OperationID: op.ID, Body: pack(M{})}))
		if tempAge != nil {
			if err := store.Put(context.Background(), u.ID, auditID, tempName, M{"marks": "NCU"}); err != nil {
				t.Fatal(err)
			}
			check(d.Model(&Entity{}).
				Where("owner_id=? AND kind=? AND parent_id=? AND name=?", u.ID, tempArtifactKind, auditID, tempName).
				Updates(map[string]any{"created_at": *tempAge, "updated_at": *tempAge}))
		}
		return op, auditID
	}

	// --- Case D: failed_temp_days=14, trash_days=7, audit D & temp row are 9 days old ---
	opD, auditD := seedAuditWithTemp("CaseD-9天中断审核", nineDaysAgo, &nineDaysAgo, "d_temp_1")
	prevDTemp := storageMySQLRequest(t, api, token, "POST", "/storage/cleanup/preview", M{"categories": []string{"temp_artifacts"}}, nil, 200)
	if num(prevDTemp, "candidate_count", -1) != 0 {
		t.Fatalf("Case D MySQL: temp_artifacts must protect 9d temp under 14d floor, got %+v", prevDTemp)
	}
	prevDTrash := storageMySQLRequest(t, api, token, "POST", "/storage/cleanup/preview", M{"categories": []string{"trash"}}, nil, 200)
	if num(prevDTrash, "candidate_count", -1) != 0 {
		t.Fatalf("Case D MySQL REGRESSION: trash preview must protect opD when dependent temp is 9d<14d, got %+v", prevDTrash)
	}
	execD := storageMySQLRequest(t, api, token, "POST", "/storage/cleanup/execute", M{"preview_key": str(prevDTrash, "preview_key")}, nil, 200)
	if num(execD, "deleted_count", -1) != 0 {
		t.Fatalf("Case D MySQL: expected 0 deleted, got %+v", execD)
	}
	var dOpCnt, dTempCnt int64
	check(d.Model(&Operation{}).Where("owner_id=? AND id=?", u.ID, opD.ID).Count(&dOpCnt))
	check(d.Model(&Entity{}).Where("owner_id=? AND kind=? AND parent_id=?", u.ID, tempArtifactKind, auditD).Count(&dTempCnt))
	if dOpCnt != 1 || dTempCnt != 1 {
		t.Fatalf("Case D MySQL REGRESSION: opD (%d) or temp (%d) deleted!", dOpCnt, dTempCnt)
	}

	// --- Case E1: 9d trashed audit E1 with 16d temp row, preview ONLY trash -> MUST protect E1 & keep temp row ---
	opE1, auditE1 := seedAuditWithTemp("CaseE1-16天旧临时行", nineDaysAgo, &sixteenDaysAgo, "e1_temp_old")
	prevE1Trash := storageMySQLRequest(t, api, token, "POST", "/storage/cleanup/preview", M{"categories": []string{"trash"}}, nil, 200)
	itemsE1 := map[string]M{}
	for _, it := range maps(prevE1Trash["items"]) {
		itemsE1[str(it, "id")] = it
	}
	if str(itemsE1[opE1.ID], "status") != "protected" || str(itemsE1[opE1.ID], "protection_reason") != "referenced" {
		t.Fatalf("Case E1 MySQL REGRESSION: trash-only preview must not reclaim opE1 with unpreviewed temp row, got %+v", itemsE1[opE1.ID])
	}

	// --- Case E2: 9d trashed audit E2 with 0 temp rows -> preview trash -> insert fresh temp row AFTER preview ---
	opE2, auditE2 := seedAuditWithTemp("CaseE2-预览后新增临时行", nineDaysAgo, nil, "")
	prevE2Trash := storageMySQLRequest(t, api, token, "POST", "/storage/cleanup/preview", M{"categories": []string{"trash"}}, nil, 200)
	if num(prevE2Trash, "candidate_count", 0) != 1 {
		t.Fatalf("Case E2 MySQL: expected only opE2 reclaimable in trash-only preview, got %+v", prevE2Trash)
	}
	// Insert a fresh temp row for E2 AFTER preview!
	if err := store.Put(context.Background(), u.ID, auditE2, "e2_post_preview_fresh", M{"marks": "C"}); err != nil {
		t.Fatal(err)
	}
	execE2 := storageMySQLRequest(t, api, token, "POST", "/storage/cleanup/execute", M{"preview_key": str(prevE2Trash, "preview_key")}, nil, 200)
	if num(execE2, "deleted_count", -1) != 0 || num(execE2, "skipped_count", -1) != 1 {
		t.Fatalf("Case E2 MySQL REGRESSION: execute must skip opE2 after fresh temp row added, got %+v", execE2)
	}
	var e2OpCnt, e2TempCnt int64
	check(d.Model(&Operation{}).Where("owner_id=? AND id=?", u.ID, opE2.ID).Count(&e2OpCnt))
	check(d.Model(&Entity{}).Where("owner_id=? AND kind=? AND parent_id=?", u.ID, tempArtifactKind, auditE2).Count(&e2TempCnt))
	if e2OpCnt != 1 || e2TempCnt != 1 {
		t.Fatalf("Case E2 MySQL REGRESSION: opE2 (%d) or fresh temp (%d) deleted!", e2OpCnt, e2TempCnt)
	}

	// --- Case E3: preview BOTH trash + temp_artifacts for E1, then insert a NEW post-preview backdated temp row ---
	prevE1Both := storageMySQLRequest(t, api, token, "POST", "/storage/cleanup/preview", M{"categories": []string{"trash", "temp_artifacts"}}, nil, 200)
	if num(prevE1Both, "candidate_count", 0) != 2 {
		t.Fatalf("Case E3 MySQL: expected 2 candidates (temp+trash for E1), got %+v", prevE1Both)
	}
	if err := store.Put(context.Background(), u.ID, auditE1, "e1_post_preview_unseen", M{"marks": "U"}); err != nil {
		t.Fatal(err)
	}
	check(d.Model(&Entity{}).
		Where("owner_id=? AND kind=? AND parent_id=? AND name=?", u.ID, tempArtifactKind, auditE1, "e1_post_preview_unseen").
		Updates(map[string]any{"created_at": twentyDaysAgo, "updated_at": twentyDaysAgo}))

	execE1Both := storageMySQLRequest(t, api, token, "POST", "/storage/cleanup/execute", M{"preview_key": str(prevE1Both, "preview_key")}, nil, 200)
	// Exact previewed temp row (e1_temp_old) is deleted, post-preview unseen row survives, and opE1 trash purge is skipped!
	var unseenCnt, e1OpCnt int64
	check(d.Model(&Entity{}).Where("owner_id=? AND kind=? AND parent_id=? AND name=?", u.ID, tempArtifactKind, auditE1, "e1_post_preview_unseen").Count(&unseenCnt))
	check(d.Model(&Operation{}).Where("owner_id=? AND id=?", u.ID, opE1.ID).Count(&e1OpCnt))
	if unseenCnt != 1 || e1OpCnt != 1 || num(execE1Both, "skipped_count", 0) < 1 {
		t.Fatalf("Case E3 MySQL REGRESSION: post-preview temp (%d) or opE1 (%d) must survive! exec=%+v", unseenCnt, e1OpCnt, execE1Both)
	}

	// --- Case E4 (happy path): preview & execute BOTH temp_artifacts + trash with no post-preview mutation ---
	opE4, auditE4 := seedAuditWithTemp("CaseE4-正常联合清理", nineDaysAgo, &sixteenDaysAgo, "e4_temp_old")
	prevE4 := storageMySQLRequest(t, api, token, "POST", "/storage/cleanup/preview", M{"categories": []string{"trash", "temp_artifacts"}}, nil, 200)
	// E1's unseen old temp + opE1 + E4's old temp + opE4 are all reclaimable now (4 items).
	execE4 := storageMySQLRequest(t, api, token, "POST", "/storage/cleanup/execute", M{"preview_key": str(prevE4, "preview_key")}, nil, 200)
	if num(execE4, "deleted_count", 0) < 2 {
		t.Fatalf("Case E4 MySQL: expected E4 temp + trash cleaned, got %+v", execE4)
	}
	var e4OpCnt, e4TempCnt int64
	check(d.Model(&Operation{}).Where("owner_id=? AND id=?", u.ID, opE4.ID).Count(&e4OpCnt))
	check(d.Model(&Entity{}).Where("owner_id=? AND kind=? AND parent_id=?", u.ID, tempArtifactKind, auditE4).Count(&e4TempCnt))
	if e4OpCnt != 0 || e4TempCnt != 0 {
		t.Fatalf("Case E4 MySQL: expected E4 op (%d) and temp (%d) cleaned cleanly", e4OpCnt, e4TempCnt)
	}

	// --- Pending Approval + 16-day-old temp row (> failed_temp_days=14) ---
	opPend, auditPend := seedAuditWithTemp("待审批16天审核G", sixteenDaysAgo, &sixteenDaysAgo, "pend_temp_16d")
	createEntity(d, u.ID, "approval", "", "待审批单G", M{
		"status":       "pending",
		"operation_id": opPend.ID,
		"source_id":    auditPend,
	})
	prevPend := storageMySQLRequest(t, api, token, "POST", "/storage/cleanup/preview", M{"categories": []string{"temp_artifacts", "trash"}}, nil, 200)
	byIDPend := map[string]M{}
	for _, it := range maps(prevPend["items"]) {
		byIDPend[str(it, "id")] = it
	}
	if str(byIDPend[auditPend], "status") != "protected" || str(byIDPend[auditPend], "protection_reason") != "approval_locked" {
		t.Fatalf("Pending Approval MySQL REGRESSION: 16d temp row must be protected(approval_locked), got %+v", byIDPend[auditPend])
	}
	if str(byIDPend[opPend.ID], "status") != "protected" || str(byIDPend[opPend.ID], "protection_reason") != "approval_locked" {
		t.Fatalf("Pending Approval MySQL REGRESSION: 16d trash op must be protected(approval_locked), got %+v", byIDPend[opPend.ID])
	}
}
