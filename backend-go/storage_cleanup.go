package main

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

const (
	storageCleanupPreviewDomain = "storage-cleanup-v1"
	storageCleanupPreviewTTL    = 15 * time.Minute
	defaultFailedTempDays       = 7
	defaultTrashDays            = 7
	maxStoragePreviewEntries    = 512
	maxOlderThanDays            = 36500
)

type storageRetentionPolicy struct {
	FailedTempDays     int  `json:"failed_temp_days"`
	TrashDays          int  `json:"trash_days"`
	AutoCleanupEnabled bool `json:"auto_cleanup_enabled"`
}

var (
	storagePolicyMu       sync.RWMutex
	storagePolicySet      bool
	storagePolicyVal      = defaultStorageRetentionPolicy()
	storageFallbackKeyMu  sync.Once
	storageFallbackKeyVal []byte

	storagePreviewStoreGlobal = newStoragePreviewStore()
	storageTestBackends       sync.Map // *Server -> storageCleanupBackend
)

func defaultStorageRetentionPolicy() storageRetentionPolicy {
	return storageRetentionPolicy{
		FailedTempDays:     defaultFailedTempDays,
		TrashDays:          defaultTrashDays,
		AutoCleanupEnabled: false,
	}
}

func parseStorageRetentionPolicyFromEnv() (storageRetentionPolicy, error) {
	p := defaultStorageRetentionPolicy()
	if v := strings.TrimSpace(os.Getenv("AUDIT_FAILED_TEMP_DAYS")); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > maxOlderThanDays {
			return p, errors.New("AUDIT_FAILED_TEMP_DAYS must be an integer between 1 and 36500")
		}
		p.FailedTempDays = n
	}
	if v := strings.TrimSpace(os.Getenv("AUDIT_TRASH_DAYS")); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > maxOlderThanDays {
			return p, errors.New("AUDIT_TRASH_DAYS must be an integer between 1 and 36500")
		}
		p.TrashDays = n
	}
	if v := strings.TrimSpace(os.Getenv("AUDIT_AUTO_CLEANUP_TEMP")); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			return p, errors.New("AUDIT_AUTO_CLEANUP_TEMP must be a boolean")
		}
		p.AutoCleanupEnabled = b
	}
	return p, nil
}

func parseFileBatchFlagFromEnv() (bool, error) {
	v := strings.TrimSpace(os.Getenv("AUDIT_FILE_BATCH"))
	if v == "" {
		return true, nil
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		return false, errors.New("AUDIT_FILE_BATCH must be a boolean")
	}
	return b, nil
}

func configureStorageRetentionPolicy(p storageRetentionPolicy) {
	if p.FailedTempDays < 1 {
		p.FailedTempDays = defaultFailedTempDays
	}
	if p.TrashDays < 1 {
		p.TrashDays = defaultTrashDays
	}
	storagePolicyMu.Lock()
	storagePolicyVal = p
	storagePolicySet = true
	storagePolicyMu.Unlock()
}

func resetStorageRetentionPolicyForTest() {
	storagePolicyMu.Lock()
	storagePolicyVal = defaultStorageRetentionPolicy()
	storagePolicySet = false
	storagePolicyMu.Unlock()
}

func currentStorageRetentionPolicy() storageRetentionPolicy {
	storagePolicyMu.RLock()
	if storagePolicySet {
		p := storagePolicyVal
		storagePolicyMu.RUnlock()
		return p
	}
	storagePolicyMu.RUnlock()
	if p, err := parseStorageRetentionPolicyFromEnv(); err == nil {
		return p
	}
	return defaultStorageRetentionPolicy()
}

func (s *Server) storageHMACKey() []byte {
	if s != nil && len(s.key) > 0 {
		return s.key
	}
	storageFallbackKeyMu.Do(func() {
		storageFallbackKeyVal = make([]byte, 32)
		_, _ = rand.Read(storageFallbackKeyVal)
	})
	return storageFallbackKeyVal
}

func (s *Server) storageRoutes(r *gin.RouterGroup) {
	r.GET("/storage/stats", s.storageStats)
	r.GET("/storage/summary", s.storageStats)
	r.POST("/storage/cleanup/preview", s.storageCleanupPreview)
	r.POST("/storage/cleanup/execute", s.storageCleanupExecute)
	r.POST("/storage/cleanup/commit", s.storageCleanupExecute)
}

// --- Inventory & Classification Model ---

type storageBlobInfo struct {
	Sha256  string
	Bytes   int64
	ModTime time.Time
}

type storageParseInfo struct {
	ID         string
	MaterialID string
	Sha256     string
	Bytes      int64
	CreatedAt  time.Time
}

type storageOperationInfo struct {
	Operation
	BodyBytes int64
}

type storageAuditInfo struct {
	ID                 string
	OperationID        string
	ParentID           string
	ParentAuditID      string
	ResumeRootID       string
	BodyBytes          int64
	CreatedAt          time.Time
	Body               M // populated for audits with temp artifacts or legacy checks
	IsLegacyRetryChild bool
	ReferencedFileSHAs []string
	ReferencedParseIDs []string
	HasActiveChild     bool
}

type storageApprovalInfo struct {
	ID          string
	OperationID string
	SourceID    string
	Status      string
	BodyBytes   int64
	FileSHAs    []string
	ParseIDs    []string
}

type storageInventory struct {
	Owner              string
	Materials          map[string]bool // live material IDs
	ActiveMaterialSHAs map[string]bool // blobs referenced by live materials or dc_attachments
	AllReferencedSHAs  map[string]bool // full keep-set (materials, attachments, approvals, doc_review, contract_rules, parses, audits)
	ReferencedParseIDs map[string]bool // parses referenced by audits, approvals, doc_review, contract_rules
	DiskBlobs          []storageBlobInfo
	Parses             []storageParseInfo
	Operations         []storageOperationInfo
	Audits             map[string]storageAuditInfo
	Approvals          []storageApprovalInfo
	TempGroups         []tempArtifactGroup
	ApprovalGuards     map[string]approvalRetention // operation_id -> retention
	LegacyRetryParents map[string]bool              // audit_id -> true if depended on by legacy retry child
	ActiveResumeRoots  map[string]bool              // audit_id / resume_root_id with queued/running op
}

type cleanupPreviewOptions struct {
	Categories    map[string]bool
	OlderThanDays *int
	IncludeTrash  bool
}

type cleanupTarget struct {
	ID               string    `json:"id"`
	Kind             string    `json:"kind"`     // "temp_artifacts" | "trash" | "orphan_blob" | "orphan_parse"
	Category         string    `json:"category"` // "temp_artifacts" | "trash" | "orphan_blobs"
	Title            string    `json:"title"`
	Bytes            int64     `json:"bytes"`
	CreatedAt        time.Time `json:"created_at"`
	Status           string    `json:"status"` // "reclaimable" | "protected"
	ProtectionReason string    `json:"protection_reason,omitempty"`
	ProtectionDetail string    `json:"protection_detail,omitempty"`
	TempRowIDs       []string  `json:"-"`
}

type storageEvaluation struct {
	Stats            M
	PreviewItems     []cleanupTarget
	Reclaimable      []cleanupTarget
	ProtectedSummary map[string]int
	TotalReclaimable int64
	ProtectedCount   int
}

// storageCleanupBackend abstracts MySQL transactions for production while
// enabling deterministic in-memory unit tests (including concurrency races)
// without requiring a live MySQL instance or modifying core.go.
type storageCleanupBackend interface {
	LoadInventory(owner string) storageInventory
	ExecuteCleanup(owner string, actor User, previewID string, candidates []cleanupTarget, opts cleanupPreviewOptions, policy storageRetentionPolicy, now time.Time) cleanupExecutionResult
}

type cleanupExecutionResult struct {
	FreedBytes   int64 `json:"freed_bytes"`
	DeletedCount int   `json:"deleted_count"`
	SkippedCount int   `json:"skipped_count"`
	DeletedItems []M   `json:"deleted_items"`
	SkippedItems []M   `json:"skipped_items"`
}

func (s *Server) cleanupBackend() storageCleanupBackend {
	if s != nil {
		if v, ok := storageTestBackends.Load(s); ok {
			return v.(storageCleanupBackend)
		}
	}
	return &mysqlStorageBackend{s: s}
}

func registerTestStorageBackend(s *Server, b storageCleanupBackend) func() {
	storageTestBackends.Store(s, b)
	return func() {
		storageTestBackends.Delete(s)
	}
}

// --- Pure Protection & Capacity Evaluator ---

func defaultPreviewOptions() cleanupPreviewOptions {
	return cleanupPreviewOptions{
		Categories: map[string]bool{
			"temp_artifacts": true,
			"trash":          true,
			"orphan_blobs":   true,
		},
		IncludeTrash: true,
	}
}

func parseStrictNonNegativeInt(raw any, maxVal int) (int, bool) {
	switch v := raw.(type) {
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) || v != math.Trunc(v) {
			return 0, false
		}
		if v < 0 || v > float64(maxVal) {
			return 0, false
		}
		return int(v), true
	case int:
		if v < 0 || v > maxVal {
			return 0, false
		}
		return v, true
	case int64:
		if v < 0 || v > int64(maxVal) {
			return 0, false
		}
		return int(v), true
	default:
		return 0, false
	}
}

func parseCleanupPreviewOptions(body M) cleanupPreviewOptions {
	opts := defaultPreviewOptions()
	if rawInclude, exists := body["include_trash"]; exists {
		inc, ok := rawInclude.(bool)
		if !ok {
			invalid("include_trash 须为布尔值")
		}
		opts.IncludeTrash = inc
	}
	if rawDays, exists := body["older_than_days"]; exists && rawDays != nil {
		days, valid := parseStrictNonNegativeInt(rawDays, maxOlderThanDays)
		if !valid {
			invalid("older_than_days 须为 0 至 36500 之间的整数")
		}
		opts.OlderThanDays = &days
	}
	if rawCats, exists := body["categories"]; exists && rawCats != nil {
		var list []string
		switch a := rawCats.(type) {
		case []string:
			list = a
		case []any:
			for _, item := range a {
				s, ok := item.(string)
				if !ok {
					invalid("categories 须为字符串数组")
				}
				list = append(list, s)
			}
		default:
			invalid("categories 须为字符串数组")
		}
		if len(list) == 0 {
			invalid("categories 不能为空")
		}
		selected := map[string]bool{}
		for _, cat := range list {
			switch cat {
			case "temp_artifacts", "trash", "orphan_blobs":
				selected[cat] = true
			case "originals", "parses", "formal_records":
				invalid("正式原件、解析缓存与审核记录不可直接清理")
			default:
				invalid("未知清理分类: " + cat)
			}
		}
		opts.Categories = selected
		if !opts.IncludeTrash {
			delete(opts.Categories, "trash")
		}
	} else if !opts.IncludeTrash {
		delete(opts.Categories, "trash")
	}
	return opts
}

func evaluateStorageInventory(inv storageInventory, opts cleanupPreviewOptions, policy storageRetentionPolicy, now time.Time) storageEvaluation {
	// Build operation lookup by audit_id and by operation id.
	opByAudit := map[string]storageOperationInfo{}
	for _, op := range inv.Operations {
		if op.AuditID != "" {
			opByAudit[op.AuditID] = op
		}
	}

	// Client older_than_days can only tighten (lengthen) retention, NEVER shorten
	// the server retention floor (policy.FailedTempDays / policy.TrashDays).
	tempDays := policy.FailedTempDays
	if tempDays < 1 {
		tempDays = defaultFailedTempDays
	}
	trashDays := policy.TrashDays
	if trashDays < 1 {
		trashDays = defaultTrashDays
	}
	if opts.OlderThanDays != nil {
		if *opts.OlderThanDays > tempDays {
			tempDays = *opts.OlderThanDays
		}
		if *opts.OlderThanDays > trashDays {
			trashDays = *opts.OlderThanDays
		}
	}
	tempCutoff := now.Add(-time.Duration(tempDays) * 24 * time.Hour)
	trashCutoff := now.Add(-time.Duration(trashDays) * 24 * time.Hour)

	// 1. Originals (active vs report-retained vs orphan blobs on disk).
	var activeBlobBytes, retainedBlobBytes, orphanBlobBytes int64
	var activeBlobCount, retainedBlobCount, orphanBlobCount int
	var orphanItems []cleanupTarget
	for _, b := range inv.DiskBlobs {
		if inv.AllReferencedSHAs[b.Sha256] {
			if inv.ActiveMaterialSHAs[b.Sha256] {
				activeBlobBytes += b.Bytes
				activeBlobCount++
			} else {
				retainedBlobBytes += b.Bytes
				retainedBlobCount++
			}
			continue
		}
		orphanBlobBytes += b.Bytes
		orphanBlobCount++
		orphanItems = append(orphanItems, cleanupTarget{
			ID:        b.Sha256,
			Kind:      "orphan_blob",
			Category:  "orphan_blobs",
			Title:     "孤立原件文件 " + shortID(b.Sha256),
			Bytes:     b.Bytes,
			CreatedAt: b.ModTime,
			Status:    "reclaimable",
		})
	}
	formalBlobBytes := activeBlobBytes + retainedBlobBytes
	formalBlobCount := activeBlobCount + retainedBlobCount

	// 2. Parses (referenced formal parses vs orphan parses).
	var formalParseBytes, orphanParseBytes int64
	var formalParseCount, orphanParseCount int
	for _, p := range inv.Parses {
		referenced := inv.Materials[p.MaterialID] || inv.ReferencedParseIDs[p.ID]
		if referenced {
			formalParseBytes += p.Bytes
			formalParseCount++
			continue
		}
		orphanParseBytes += p.Bytes
		orphanParseCount++
		orphanItems = append(orphanItems, cleanupTarget{
			ID:        p.ID,
			Kind:      "orphan_parse",
			Category:  "orphan_blobs",
			Title:     "孤立解析缓存 " + shortID(p.ID),
			Bytes:     p.Bytes,
			CreatedAt: p.CreatedAt,
			Status:    "reclaimable",
		})
	}

	// 3. Temp artifacts (`ma_entities` kind='audit_temp') — evaluated before trash
	// so trash classification enforces dependent temp-artifact retention, approval,
	// in-flight, and category-selection protections without cascade deletion.
	var tempTotalBytes, tempReclaimableBytes int64
	var tempItemCount, tempProtectedCount int
	var inFlightBytes, resumableBytes int64
	var inFlightCount, resumableCount, tempReclaimableCount int
	var tempItems []cleanupTarget
	tempTargetByAudit := map[string]cleanupTarget{}

	for _, g := range inv.TempGroups {
		tempTotalBytes += g.Bytes
		tempItemCount++
		op, hasOp := opByAudit[g.AuditID]
		audit, hasAudit := inv.Audits[g.AuditID]
		title := "临时审核产物 " + shortID(g.AuditID)
		if hasOp && op.Title != "" {
			title = op.Title + "（临时产物）"
		}
		target := cleanupTarget{
			ID:         g.AuditID,
			Kind:       "temp_artifacts",
			Category:   "temp_artifacts",
			Title:      title,
			Bytes:      g.Bytes,
			CreatedAt:  g.OldestAt,
			Status:     "reclaimable",
			TempRowIDs: append([]string(nil), g.RowIDs...),
		}
		reason, detail, bucket := classifyTempArtifactProtection(g, op, hasOp, audit, hasAudit, inv, tempCutoff)
		if reason != "" {
			target.Status = "protected"
			target.ProtectionReason = reason
			target.ProtectionDetail = detail
			tempProtectedCount++
			if bucket == "in_flight" {
				inFlightBytes += g.Bytes
				inFlightCount++
			} else {
				resumableBytes += g.Bytes
				resumableCount++
			}
		} else {
			tempReclaimableBytes += g.Bytes
			tempReclaimableCount++
		}
		tempItems = append(tempItems, target)
		tempTargetByAudit[g.AuditID] = target
	}

	// 4. Formal records vs Trash records.
	var formalRecBytes int64
	var formalRecCount int
	var trashBytes, trashReclaimableBytes int64
	var trashCount, trashProtectedCount int
	var trashApprovalProtected, trashRetentionProtected, trashReferencedProtected, trashInFlightProtected, trashPurgeableCount int
	var trashItems []cleanupTarget
	countedAudits := map[string]bool{}

	for _, ap := range inv.Approvals {
		formalRecBytes += ap.BodyBytes
		formalRecCount++
	}

	for _, op := range inv.Operations {
		itemBytes := op.BodyBytes
		if op.AuditID != "" {
			if a, ok := inv.Audits[op.AuditID]; ok {
				itemBytes += a.BodyBytes
				countedAudits[op.AuditID] = true
			}
		}
		if op.DeletedAt == nil {
			formalRecBytes += itemBytes
			formalRecCount++
			continue
		}
		trashBytes += itemBytes
		trashCount++
		target := cleanupTarget{
			ID:        op.ID,
			Kind:      "trash",
			Category:  "trash",
			Title:     op.Title,
			Bytes:     itemBytes,
			CreatedAt: *op.DeletedAt,
			Status:    "reclaimable",
		}
		if target.Title == "" {
			target.Title = "回收站记录 " + shortID(op.ID)
		}
		reason, detail := classifyTrashProtection(op, inv, trashCutoff)
		if reason == "" && op.AuditID != "" {
			if depTemp, hasDepTemp := tempTargetByAudit[op.AuditID]; hasDepTemp {
				if depTemp.Status != "reclaimable" {
					reason = depTemp.ProtectionReason
					if reason == "" {
						reason = "retention_policy"
					}
					detail = "关联的临时审核产物受保护（" + depTemp.ProtectionDetail + "），记录暂不可清空"
				} else if !opts.Categories["temp_artifacts"] {
					reason = "referenced"
					detail = "存在未纳入本次预览的关联临时审核产物，请一并勾选临时审核产物后再清空"
				}
			}
		}
		if reason != "" {
			target.Status = "protected"
			target.ProtectionReason = reason
			target.ProtectionDetail = detail
			trashProtectedCount++
			switch reason {
			case "approval_locked":
				trashApprovalProtected++
			case "referenced":
				trashReferencedProtected++
			case "in_flight":
				trashInFlightProtected++
			default:
				trashRetentionProtected++
			}
		} else {
			trashPurgeableCount++
			trashReclaimableBytes += itemBytes
		}
		trashItems = append(trashItems, target)
	}
	for id, a := range inv.Audits {
		if !countedAudits[id] {
			formalRecBytes += a.BodyBytes
			formalRecCount++
		}
	}

	orphanTotalBytes := orphanBlobBytes + orphanParseBytes
	orphanTotalCount := orphanBlobCount + orphanParseCount

	categories := []M{
		{
			"key":               "originals",
			"label":             "原件与附件",
			"kind":              "formal",
			"bytes":             formalBlobBytes,
			"item_count":        formalBlobCount,
			"protected_count":   formalBlobCount,
			"reclaimable_bytes": int64(0),
			"breakdown": M{
				"active_bytes":   activeBlobBytes,
				"active_count":   activeBlobCount,
				"retained_bytes": retainedBlobBytes,
				"retained_count": retainedBlobCount,
				"orphan_bytes":   orphanBlobBytes,
				"orphan_count":   orphanBlobCount,
			},
		},
		{
			"key":               "parses",
			"label":             "文档解析缓存",
			"kind":              "formal",
			"bytes":             formalParseBytes,
			"item_count":        formalParseCount,
			"protected_count":   formalParseCount,
			"reclaimable_bytes": int64(0),
		},
		{
			"key":               "formal_records",
			"label":             "正式审核与审批记录",
			"kind":              "formal",
			"bytes":             formalRecBytes,
			"item_count":        formalRecCount,
			"protected_count":   formalRecCount,
			"reclaimable_bytes": int64(0),
		},
		{
			"key":               "temp_artifacts",
			"label":             "临时审核产物",
			"kind":              "temporary",
			"bytes":             tempTotalBytes,
			"item_count":        tempItemCount,
			"protected_count":   tempProtectedCount,
			"reclaimable_bytes": tempReclaimableBytes,
			"breakdown": M{
				"in_flight_bytes":       inFlightBytes,
				"in_flight_count":       inFlightCount,
				"resumable_draft_bytes": resumableBytes,
				"resumable_draft_count": resumableCount,
				"reclaimable_bytes":     tempReclaimableBytes,
				"reclaimable_count":     tempReclaimableCount,
			},
		},
		{
			"key":               "trash",
			"label":             "回收站记录",
			"kind":              "temporary",
			"bytes":             trashBytes,
			"item_count":        trashCount,
			"protected_count":   trashProtectedCount,
			"reclaimable_bytes": trashReclaimableBytes,
			"breakdown": M{
				"approval_protected_count":   trashApprovalProtected,
				"retention_protected_count":  trashRetentionProtected,
				"referenced_protected_count": trashReferencedProtected,
				"in_flight_protected_count":  trashInFlightProtected,
				"purgeable_count":            trashPurgeableCount,
				"purgeable_bytes":            trashReclaimableBytes,
			},
		},
		{
			"key":               "orphan_blobs",
			"label":             "孤立原件与解析缓存",
			"kind":              "temporary",
			"bytes":             orphanTotalBytes,
			"item_count":        orphanTotalCount,
			"protected_count":   0,
			"reclaimable_bytes": orphanTotalBytes,
			"breakdown": M{
				"orphan_blob_bytes":  orphanBlobBytes,
				"orphan_blob_count":  orphanBlobCount,
				"orphan_parse_bytes": orphanParseBytes,
				"orphan_parse_count": orphanParseCount,
			},
		},
	}

	formalBytes := formalBlobBytes + formalParseBytes + formalRecBytes
	tempBytes := tempTotalBytes + trashBytes + orphanTotalBytes
	totalBytes := formalBytes + tempBytes
	reclaimableTotal := tempReclaimableBytes + trashReclaimableBytes + orphanTotalBytes

	stats := M{
		"total_bytes":       totalBytes,
		"formal_bytes":      formalBytes,
		"temp_bytes":        tempBytes,
		"reclaimable_bytes": reclaimableTotal,
		"categories":        categories,
		"retention_policy": M{
			"failed_temp_days":     policy.FailedTempDays,
			"trash_days":           policy.TrashDays,
			"auto_cleanup_enabled": policy.AutoCleanupEnabled,
		},
	}

	// Filter preview items by selected categories.
	var previewItems []cleanupTarget
	if opts.Categories["temp_artifacts"] {
		previewItems = append(previewItems, tempItems...)
	}
	if opts.Categories["trash"] {
		previewItems = append(previewItems, trashItems...)
	}
	if opts.Categories["orphan_blobs"] {
		previewItems = append(previewItems, orphanItems...)
	}
	sort.Slice(previewItems, func(i, j int) bool {
		if previewItems[i].Status != previewItems[j].Status {
			return previewItems[i].Status == "reclaimable"
		}
		if previewItems[i].Category != previewItems[j].Category {
			return previewItems[i].Category < previewItems[j].Category
		}
		if !previewItems[i].CreatedAt.Equal(previewItems[j].CreatedAt) {
			return previewItems[i].CreatedAt.Before(previewItems[j].CreatedAt)
		}
		return previewItems[i].ID < previewItems[j].ID
	})

	protectedSummary := map[string]int{
		"in_flight":        0,
		"approval_locked":  0,
		"referenced":       0,
		"retention_policy": 0,
	}
	var reclaimable []cleanupTarget
	var previewReclaimableBytes int64
	protectedCount := 0
	for _, item := range previewItems {
		if item.Status == "reclaimable" {
			reclaimable = append(reclaimable, item)
			previewReclaimableBytes += item.Bytes
		} else {
			protectedCount++
			if item.ProtectionReason != "" {
				protectedSummary[item.ProtectionReason]++
			}
		}
	}

	return storageEvaluation{
		Stats:            stats,
		PreviewItems:     previewItems,
		Reclaimable:      reclaimable,
		ProtectedSummary: protectedSummary,
		TotalReclaimable: previewReclaimableBytes,
		ProtectedCount:   protectedCount,
	}
}

func hasActiveResumeLink(op storageOperationInfo, inv storageInventory) bool {
	if active(op.Status) {
		return true
	}
	if op.ID != "" && inv.ActiveResumeRoots[op.ID] {
		return true
	}
	if op.AuditID != "" {
		if inv.ActiveResumeRoots[op.AuditID] {
			return true
		}
		if audit, ok := inv.Audits[op.AuditID]; ok && audit.HasActiveChild {
			return true
		}
	}
	if root := attemptRoot(op.Operation); root != "" && inv.ActiveResumeRoots[root] {
		return true
	}
	return false
}

func approvalGuardForAudit(op storageOperationInfo, hasOp bool, auditID string, inv storageInventory) approvalRetention {
	var guard approvalRetention
	if hasOp {
		guard = inv.ApprovalGuards[op.ID]
	}
	for _, ap := range inv.Approvals {
		if (hasOp && op.ID != "" && ap.OperationID == op.ID) || (auditID != "" && ap.SourceID == auditID) {
			guard = guard.withApproval(ap.Status)
		}
	}
	return guard
}

func classifyTrashProtection(op storageOperationInfo, inv storageInventory, trashCutoff time.Time) (string, string) {
	// Protection 1: In-flight task or active resume child/root chain.
	if active(op.Status) {
		return "in_flight", "任务尚未结束"
	}
	if hasActiveResumeLink(op, inv) {
		return "in_flight", "存在进行中的续审任务，记录与临时产物受保护"
	}
	// Protection 3: Contract rules & role/assignment change logs.
	if op.Type == contractRuleJob || op.Type == "change" {
		if reason := recordRetentionReason(op.Type, unpack(op.Body)); reason != "" {
			return "retention_policy", reason
		}
	}
	// Protection 2: Approval-locked records (submitted or unsettled).
	if op.AuditID != "" || op.Type == "doc_review" {
		guard := approvalGuardForAudit(op, true, op.AuditID, inv)
		if guard.submitted || guard.unsettled {
			detail := guard.blockReason(op.Type, op.Status, true)
			if detail == "" {
				detail = "已送审或审批未完结的记录须保留"
			}
			return "approval_locked", detail
		}
		if reason := guard.blockReason(op.Type, op.Status, true); reason != "" {
			return "retention_policy", reason
		}
	}
	// Protection 5: Legacy retry parent dependency.
	if op.AuditID != "" && inv.LegacyRetryParents[op.AuditID] {
		return "referenced", "旧版局部重跑依赖本报告快照"
	}
	// Protection 3b: Trash retention window not elapsed.
	if op.DeletedAt != nil && op.DeletedAt.After(trashCutoff) {
		return "retention_policy", "回收站保留期未满"
	}
	return "", ""
}

func classifyTempArtifactProtection(
	g tempArtifactGroup,
	op storageOperationInfo, hasOp bool,
	audit storageAuditInfo, hasAudit bool,
	inv storageInventory,
	tempCutoff time.Time,
) (reason string, detail string, bucket string) {
	// Protection 2a: Pending / unsettled approval ALWAYS locks temp artifacts, even if old.
	guard := approvalGuardForAudit(op, hasOp, g.AuditID, inv)
	if guard.unsettled {
		return "approval_locked", "报告正在送审或审批尚未完结，临时产物受保护", "resumable_draft"
	}
	// Orphaned temp artifacts (audit already purged and no active operation) are reclaimable.
	if !hasOp && !hasAudit {
		if guard.submitted {
			return "approval_locked", "已送审报告的临时产物受保护", "resumable_draft"
		}
		return "", "", "reclaimable"
	}
	// Protection 1: In-flight task or active resume child.
	if hasOp && active(op.Status) {
		return "in_flight", "审核任务进行中，临时产物受保护", "in_flight"
	}
	activeChild := audit.HasActiveChild || inv.ActiveResumeRoots[g.AuditID]
	if hasOp {
		if root := attemptRoot(op.Operation); root != "" && inv.ActiveResumeRoots[root] {
			activeChild = true
		}
	}
	if activeChild {
		return "in_flight", "存在进行中的续审任务，临时产物受保护", "in_flight"
	}
	// If the operation completed, enforce all 5 strict post-completion release gates.
	if hasOp && op.Status == "completed" {
		if ok, gateReason := canReleaseTempArtifactsWithChild(op.Status, audit.Body, activeChild); ok {
			return "", "", "reclaimable"
		} else {
			if gateReason == "active_resume_child" {
				return "in_flight", "存在进行中的续审子任务，临时产物受保护", "in_flight"
			}
			if guard.submitted {
				return "approval_locked", "已送审报告未通过全部释放门禁，保留临时产物", "resumable_draft"
			}
			return "retention_policy", "正式报告未通过全部释放门禁（" + gateReason + "），保留临时产物", "resumable_draft"
		}
	}
	// Non-completed submitted approval also stays approval_locked regardless of age.
	if guard.submitted {
		return "approval_locked", "已送审报告的临时产物受保护", "resumable_draft"
	}
	// Interrupted / failed / partial_success / cancelled: protect within retention window for resume.
	ts := g.NewestAt
	if ts.IsZero() {
		ts = g.OldestAt
	}
	if ts.After(tempCutoff) {
		return "retention_policy", "可续审临时产物仍在保留期内，暂不清理", "resumable_draft"
	}
	return "", "", "reclaimable"
}

func shortID(id string) string {
	if len(id) <= 12 {
		return id
	}
	return id[:12]
}

// --- Preview Token & Idempotency Store ---

type storagePreviewEntry struct {
	ID         string
	Token      string
	Owner      string
	Actor      string
	ExpiresAt  time.Time
	Opts       cleanupPreviewOptions
	Candidates []cleanupTarget
	Used       bool
}

type storageIdempotencyEntry struct {
	PreviewKey string
	Result     cleanupExecutionResult
	ExpiresAt  time.Time
}

type storageIdempotencyInFlight struct {
	previewKey string
	done       chan struct{}
}

type storagePreviewStore struct {
	mu          sync.Mutex
	entries     map[string]*storagePreviewEntry        // token -> entry
	idempotency map[string]*storageIdempotencyEntry    // owner|actor|idemKey -> entry
	inFlight    map[string]*storageIdempotencyInFlight // owner|actor|idemKey -> executing
}

func newStoragePreviewStore() *storagePreviewStore {
	return &storagePreviewStore{
		entries:     map[string]*storagePreviewEntry{},
		idempotency: map[string]*storageIdempotencyEntry{},
		inFlight:    map[string]*storageIdempotencyInFlight{},
	}
}

func (ps *storagePreviewStore) issue(key []byte, owner, actor string, opts cleanupPreviewOptions, candidates []cleanupTarget, now time.Time) (string, time.Time) {
	expiresAt := now.Add(storageCleanupPreviewTTL).UTC()
	expiresUnix := strconv.FormatInt(expiresAt.Unix(), 10)
	nonce := uid()[:16]
	sig := signStoragePreviewToken(key, owner, actor, expiresUnix, nonce)
	token := expiresUnix + "." + nonce + "." + sig

	copied := append([]cleanupTarget(nil), candidates...)
	ps.mu.Lock()
	defer ps.mu.Unlock()
	ps.evictExpiredLocked(now)
	if len(ps.entries) >= maxStoragePreviewEntries {
		// Evict oldest entry to keep memory strictly bounded.
		var oldestKey string
		var oldestExp time.Time
		for k, e := range ps.entries {
			if oldestKey == "" || e.ExpiresAt.Before(oldestExp) {
				oldestKey, oldestExp = k, e.ExpiresAt
			}
		}
		if oldestKey != "" {
			delete(ps.entries, oldestKey)
		}
	}
	ps.entries[token] = &storagePreviewEntry{
		ID:         nonce,
		Token:      token,
		Owner:      owner,
		Actor:      actor,
		ExpiresAt:  expiresAt,
		Opts:       opts,
		Candidates: copied,
	}
	return token, expiresAt
}

func signStoragePreviewToken(key []byte, owner, actor, expiresUnix, nonce string) string {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(pack([]string{storageCleanupPreviewDomain, owner, actor, expiresUnix, nonce})))
	return hex.EncodeToString(mac.Sum(nil))
}

func verifyStoragePreviewTokenSignature(key []byte, token, owner, actor string, now time.Time) bool {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return false
	}
	expUnix, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil || expUnix <= now.Unix() {
		return false
	}
	expected := signStoragePreviewToken(key, owner, actor, parts[0], parts[1])
	return hmac.Equal([]byte(parts[2]), []byte(expected))
}

type idempotencyAcquireOutcome int

const (
	idemAcquireProceed idempotencyAcquireOutcome = iota
	idemAcquireReplay
	idemAcquireConflict
	idemAcquireInvalidPreview
)

type idempotencyReservation struct {
	compositeKey string
	previewKey   string
	flight       *storageIdempotencyInFlight
}

// acquireExecution atomically serializes idempotency check, in-flight
// reservation, and preview_key claim under ps.mu so concurrent requests with
// the same Idempotency-Key can NEVER execute twice:
//   - same Idempotency-Key + different preview_key -> immediate 409 Conflict
//   - same Idempotency-Key + same preview_key (in-flight or completed) -> waits & replays result
func (ps *storagePreviewStore) acquireExecution(key []byte, owner, actor, idemKey, previewKey string, now time.Time) (
	outcome idempotencyAcquireOutcome,
	entry storagePreviewEntry,
	replayed cleanupExecutionResult,
	reservation *idempotencyReservation,
) {
	compositeKey := ""
	if idemKey != "" {
		compositeKey = owner + "|" + actor + "|" + idemKey
	}

	ps.mu.Lock()
	for {
		ps.evictExpiredLocked(now)
		if compositeKey != "" {
			if prev, ok := ps.idempotency[compositeKey]; ok {
				if prev.PreviewKey != previewKey {
					ps.mu.Unlock()
					return idemAcquireConflict, storagePreviewEntry{}, cleanupExecutionResult{}, nil
				}
				res := prev.Result
				ps.mu.Unlock()
				return idemAcquireReplay, storagePreviewEntry{}, res, nil
			}
			if flight, ok := ps.inFlight[compositeKey]; ok {
				if flight.previewKey != previewKey {
					ps.mu.Unlock()
					return idemAcquireConflict, storagePreviewEntry{}, cleanupExecutionResult{}, nil
				}
				done := flight.done
				ps.mu.Unlock()
				<-done
				now = time.Now().UTC()
				ps.mu.Lock()
				continue
			}
		}

		// Validate signature and claim preview token atomically with idempotency reservation.
		if !verifyStoragePreviewTokenSignature(key, previewKey, owner, actor, now) {
			ps.mu.Unlock()
			return idemAcquireInvalidPreview, storagePreviewEntry{}, cleanupExecutionResult{}, nil
		}
		pe, ok := ps.entries[previewKey]
		if !ok || pe.Used || pe.Owner != owner || pe.Actor != actor || !pe.ExpiresAt.After(now) {
			ps.mu.Unlock()
			return idemAcquireInvalidPreview, storagePreviewEntry{}, cleanupExecutionResult{}, nil
		}
		pe.Used = true

		entryCopy := *pe
		entryCopy.Candidates = append([]cleanupTarget(nil), pe.Candidates...)
		if pe.Opts.Categories != nil {
			cats := make(map[string]bool, len(pe.Opts.Categories))
			for k, v := range pe.Opts.Categories {
				cats[k] = v
			}
			entryCopy.Opts.Categories = cats
		}

		var resv *idempotencyReservation
		if compositeKey != "" {
			flight := &storageIdempotencyInFlight{
				previewKey: previewKey,
				done:       make(chan struct{}),
			}
			ps.inFlight[compositeKey] = flight
			resv = &idempotencyReservation{
				compositeKey: compositeKey,
				previewKey:   previewKey,
				flight:       flight,
			}
		} else {
			resv = &idempotencyReservation{
				previewKey: previewKey,
			}
		}
		ps.mu.Unlock()
		return idemAcquireProceed, entryCopy, cleanupExecutionResult{}, resv
	}
}

func (ps *storagePreviewStore) completeExecution(resv *idempotencyReservation, res cleanupExecutionResult, now time.Time) {
	if resv == nil {
		return
	}
	ps.mu.Lock()
	defer ps.mu.Unlock()
	if resv.compositeKey != "" {
		ps.idempotency[resv.compositeKey] = &storageIdempotencyEntry{
			PreviewKey: resv.previewKey,
			Result:     res,
			ExpiresAt:  now.Add(storageCleanupPreviewTTL),
		}
		if resv.flight != nil && ps.inFlight[resv.compositeKey] == resv.flight {
			delete(ps.inFlight, resv.compositeKey)
			close(resv.flight.done)
		}
	}
}

func (ps *storagePreviewStore) abortExecution(resv *idempotencyReservation) {
	if resv == nil {
		return
	}
	ps.mu.Lock()
	defer ps.mu.Unlock()
	if pe, ok := ps.entries[resv.previewKey]; ok {
		pe.Used = false
	}
	if resv.compositeKey != "" && resv.flight != nil && ps.inFlight[resv.compositeKey] == resv.flight {
		delete(ps.inFlight, resv.compositeKey)
		close(resv.flight.done)
	}
}

func (ps *storagePreviewStore) evictExpiredLocked(now time.Time) {
	for k, e := range ps.entries {
		if !e.ExpiresAt.After(now) {
			delete(ps.entries, k)
		}
	}
	for k, e := range ps.idempotency {
		if !e.ExpiresAt.After(now) {
			delete(ps.idempotency, k)
		}
	}
}

// --- HTTP Handlers ---

func (s *Server) storageStats(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	owner := s.workspaceID(c)
	policy := currentStorageRetentionPolicy()
	inv := s.cleanupBackend().LoadInventory(owner)
	eval := evaluateStorageInventory(inv, defaultPreviewOptions(), policy, time.Now().UTC())
	ok(c, eval.Stats)
}

func (s *Server) storageCleanupPreview(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	body := read(c)
	opts := parseCleanupPreviewOptions(body)
	owner := s.workspaceID(c)
	actor := who(c)
	policy := currentStorageRetentionPolicy()
	now := time.Now().UTC()

	inv := s.cleanupBackend().LoadInventory(owner)
	eval := evaluateStorageInventory(inv, opts, policy, now)
	previewKey, expiresAt := storagePreviewStoreGlobal.issue(s.storageHMACKey(), owner, actor.ID, opts, eval.Reclaimable, now)

	items := make([]M, 0, len(eval.PreviewItems))
	for _, it := range eval.PreviewItems {
		row := M{
			"id":         it.ID,
			"kind":       it.Kind,
			"category":   it.Category,
			"title":      it.Title,
			"bytes":      it.Bytes,
			"created_at": it.CreatedAt,
			"status":     it.Status,
		}
		if it.ProtectionReason != "" {
			row["protection_reason"] = it.ProtectionReason
			row["protection_detail"] = it.ProtectionDetail
		}
		items = append(items, row)
	}
	ok(c, M{
		"preview_key":             previewKey,
		"expires_at":              expiresAt.Format(time.RFC3339),
		"total_reclaimable_bytes": eval.TotalReclaimable,
		"candidate_count":         len(eval.Reclaimable),
		"protected_count":         eval.ProtectedCount,
		"protected_summary":       eval.ProtectedSummary,
		"items":                   items,
	})
}

func (s *Server) storageCleanupExecute(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	body := read(c)
	previewKey := strings.TrimSpace(str(body, "preview_key"))
	if previewKey == "" {
		conflict("缺少有效的清理预览凭证 preview_key，请先预览")
	}
	owner := s.workspaceID(c)
	actor := who(c)
	idemKey := strings.TrimSpace(c.GetHeader("Idempotency-Key"))
	now := time.Now().UTC()

	outcome, entry, replayed, reservation := storagePreviewStoreGlobal.acquireExecution(
		s.storageHMACKey(), owner, actor.ID, idemKey, previewKey, now,
	)
	switch outcome {
	case idemAcquireConflict:
		conflict("Idempotency-Key 已被其他清理请求使用")
	case idemAcquireReplay:
		ok(c, formatCleanupExecutionResult(replayed))
		return
	case idemAcquireInvalidPreview:
		conflict("清理预览已过期或无效，请重新预览")
	}

	policy := currentStorageRetentionPolicy()
	completed := false
	defer func() {
		if !completed {
			storagePreviewStoreGlobal.abortExecution(reservation)
		}
	}()

	s.fileMu.Lock()
	defer s.fileMu.Unlock()
	execNow := time.Now().UTC()
	res := s.cleanupBackend().ExecuteCleanup(owner, actor, entry.ID, entry.Candidates, entry.Opts, policy, execNow)
	completed = true
	storagePreviewStoreGlobal.completeExecution(reservation, res, execNow)
	ok(c, formatCleanupExecutionResult(res))
}

func formatCleanupExecutionResult(res cleanupExecutionResult) M {
	deletedItems := res.DeletedItems
	if deletedItems == nil {
		deletedItems = []M{}
	}
	skippedItems := res.SkippedItems
	if skippedItems == nil {
		skippedItems = []M{}
	}
	return M{
		"freed_bytes":   res.FreedBytes,
		"deleted_count": res.DeletedCount,
		"skipped_count": res.SkippedCount,
		"deleted_items": deletedItems,
		"skipped_items": skippedItems,
	}
}

// --- MySQL Production Backend ---

type mysqlStorageBackend struct {
	s *Server
}

func (b *mysqlStorageBackend) LoadInventory(owner string) storageInventory {
	return b.loadInventoryWithDB(b.s.db, owner)
}

func (b *mysqlStorageBackend) loadInventoryWithDB(d *gorm.DB, owner string) storageInventory {
	inv := storageInventory{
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

	// 1. Live materials & dc_attachments.
	for _, e := range entities(d, owner, "material") {
		inv.Materials[e.ID] = true
		body := unpack(e.Body)
		if hash := str(body, "sha256"); len(hash) == 64 {
			inv.ActiveMaterialSHAs[hash] = true
			inv.AllReferencedSHAs[hash] = true
		}
		for _, v := range maps(body["revisions"]) {
			if hash := str(v, "sha256"); len(hash) == 64 {
				inv.ActiveMaterialSHAs[hash] = true
				inv.AllReferencedSHAs[hash] = true
			}
		}
	}
	for _, att := range entities(d, owner, "dc_attachment") {
		if hash := str(unpack(att.Body), "sha256"); len(hash) == 64 {
			inv.ActiveMaterialSHAs[hash] = true
			inv.AllReferencedSHAs[hash] = true
		}
	}

	// 2. Approvals (using lightweight projection + OCTET_LENGTH).
	var approvalRows []struct {
		ID          string
		BodyBytes   int64
		FilesJSON   string
		OperationID string
		SourceID    string
		Status      string
	}
	check(d.Model(&Entity{}).
		Select("id, OCTET_LENGTH(body) AS body_bytes, COALESCE(CAST(JSON_EXTRACT(body, '$.files') AS CHAR), '[]') AS files_json, COALESCE(body->>'$.operation_id', '') AS operation_id, COALESCE(body->>'$.source_id', '') AS source_id, COALESCE(body->>'$.status', '') AS status").
		Where("owner_id=? AND kind='approval'", owner).
		Scan(&approvalRows))
	for _, r := range approvalRows {
		info := storageApprovalInfo{
			ID:          r.ID,
			OperationID: r.OperationID,
			SourceID:    r.SourceID,
			Status:      r.Status,
			BodyBytes:   r.BodyBytes,
		}
		var files []M
		if r.FilesJSON != "" && r.FilesJSON != "null" {
			_ = json.Unmarshal([]byte(r.FilesJSON), &files)
		}
		for _, f := range files {
			if sha := str(f, "sha256"); len(sha) == 64 {
				info.FileSHAs = append(info.FileSHAs, sha)
				inv.AllReferencedSHAs[sha] = true
			}
			if pid := str(f, "parse_version_id"); pid != "" {
				info.ParseIDs = append(info.ParseIDs, pid)
				inv.ReferencedParseIDs[pid] = true
			}
		}
		inv.Approvals = append(inv.Approvals, info)
	}
	approvalSHAs, approvalParseIDs := approvalReferencedRefs(d, owner)
	for sha := range approvalSHAs {
		inv.AllReferencedSHAs[sha] = true
	}
	for pid := range approvalParseIDs {
		inv.ReferencedParseIDs[pid] = true
	}

	// 3. Operations.
	var opRows []struct {
		Operation
		BodyBytes int64
	}
	check(d.Model(&Operation{}).
		Select("id, owner_id, type, title, status, audit_id, parent_id, body, created_at, updated_at, deleted_at, OCTET_LENGTH(body) AS body_bytes").
		Where("owner_id=?", owner).
		Scan(&opRows))
	var retentionInput []M
	for _, r := range opRows {
		inv.Operations = append(inv.Operations, storageOperationInfo{Operation: r.Operation, BodyBytes: r.BodyBytes})
		if active(r.Status) {
			opBody := unpack(r.Body)
			for _, ref := range []string{
				r.ID,
				r.AuditID,
				r.ParentID,
				attemptRoot(r.Operation),
				str(opBody, "resume_root_id"),
				str(opBody, "parent_audit_id"),
				str(opBody, "parent_id"),
			} {
				if ref != "" {
					inv.ActiveResumeRoots[ref] = true
				}
			}
		}
		if r.Type == "doc_review" || r.Type == contractRuleJob {
			body := unpack(r.Body)
			if r.Type == "doc_review" {
				if sha := str(body, "sha256"); len(sha) == 64 {
					inv.AllReferencedSHAs[sha] = true
				}
				if pid := str(body, "parse_version_id"); pid != "" {
					inv.ReferencedParseIDs[pid] = true
				}
			} else {
				c := object(body["contract"])
				if sha := str(c, "sha256"); len(sha) == 64 {
					inv.AllReferencedSHAs[sha] = true
				}
				if pid := str(c, "parse_version_id"); pid != "" {
					inv.ReferencedParseIDs[pid] = true
				}
			}
		}
		if r.AuditID != "" || r.Type == "doc_review" {
			retentionInput = append(retentionInput, M{"id": r.ID, "audit_id": r.AuditID, "type": r.Type})
		}
	}
	if len(retentionInput) > 0 {
		inv.ApprovalGuards = approvalRetentions(d, owner, retentionInput)
	}

	// 4. Temp artifact groups (indexed SQL aggregation, zero full-body scan).
	store := newEntityTempArtifactStore(d)
	groups, err := store.ReclaimableByOwner(d.Statement.Context, owner, time.Time{}, nil)
	must(err)
	if len(groups) > 0 {
		var tempRowMeta []struct {
			ID       string
			ParentID string
		}
		check(d.Model(&Entity{}).
			Select("id, parent_id").
			Where("owner_id=? AND kind=?", owner, tempArtifactKind).
			Order("id ASC").
			Scan(&tempRowMeta))
		rowIDsByAudit := map[string][]string{}
		for _, rm := range tempRowMeta {
			rowIDsByAudit[rm.ParentID] = append(rowIDsByAudit[rm.ParentID], rm.ID)
		}
		for i := range groups {
			groups[i].RowIDs = rowIDsByAudit[groups[i].AuditID]
		}
	}
	inv.TempGroups = groups
	tempAuditIDs := map[string]bool{}
	for _, g := range groups {
		tempAuditIDs[g.AuditID] = true
	}

	// 5. Audits (lightweight projection for all audits + full body only for audits owning temp artifacts).
	var auditRows []struct {
		ID             string
		OperationID    string
		ParentID       string
		ParentAuditID  string
		ResumeRootID   string
		CreatedAt      time.Time
		BodyBytes      int64
		ContractsJSON  string
		MaterialsJSON  string
		Mode           string
		ResumeFullText string
		RetryBaseType  string
	}
	check(d.Model(&Audit{}).
		Select("id, operation_id, parent_id, COALESCE(body->>'$.parent_audit_id', '') AS parent_audit_id, COALESCE(body->>'$.resume_root_id', '') AS resume_root_id, created_at, OCTET_LENGTH(body) AS body_bytes, COALESCE(CAST(JSON_EXTRACT(body, '$.contracts') AS CHAR), '[]') AS contracts_json, COALESCE(CAST(JSON_EXTRACT(body, '$.materials') AS CHAR), '[]') AS materials_json, COALESCE(body->>'$.mode', '') AS mode, COALESCE(body->>'$.resume_full_text', 'false') AS resume_full_text, COALESCE(JSON_TYPE(JSON_EXTRACT(body, '$.retry_base')), 'NULL') AS retry_base_type").
		Where("owner_id=?", owner).
		Scan(&auditRows))
	for _, r := range auditRows {
		info := storageAuditInfo{
			ID:            r.ID,
			OperationID:   r.OperationID,
			ParentID:      r.ParentID,
			ParentAuditID: r.ParentAuditID,
			ResumeRootID:  r.ResumeRootID,
			BodyBytes:     r.BodyBytes,
			CreatedAt:     r.CreatedAt,
		}
		if r.ParentID != "" && r.Mode == "retry" && r.ResumeFullText != "true" && r.RetryBaseType == "NULL" {
			info.IsLegacyRetryChild = true
			inv.LegacyRetryParents[r.ParentID] = true
		}
		for _, raw := range []string{r.ContractsJSON, r.MaterialsJSON} {
			if raw == "" || raw == "null" {
				continue
			}
			var files []M
			if json.Unmarshal([]byte(raw), &files) == nil {
				for _, f := range files {
					if sha := str(f, "sha256"); len(sha) == 64 {
						info.ReferencedFileSHAs = append(info.ReferencedFileSHAs, sha)
						inv.AllReferencedSHAs[sha] = true
					}
					if pid := str(f, "parse_version_id"); pid != "" {
						info.ReferencedParseIDs = append(info.ReferencedParseIDs, pid)
						inv.ReferencedParseIDs[pid] = true
					}
				}
			}
		}
		inv.Audits[r.ID] = info
	}
	// Propagate active resume child links up audit parent/root chains so trashed
	// parent audits with running/queued children are always marked in_flight.
	for id, info := range inv.Audits {
		if !inv.ActiveResumeRoots[id] && !inv.ActiveResumeRoots[info.OperationID] {
			continue
		}
		queue := []string{info.ParentID, info.ParentAuditID, info.ResumeRootID}
		seen := map[string]bool{id: true}
		for len(queue) > 0 {
			parentID := queue[0]
			queue = queue[1:]
			if parentID == "" || seen[parentID] {
				continue
			}
			seen[parentID] = true
			inv.ActiveResumeRoots[parentID] = true
			if parent, ok := inv.Audits[parentID]; ok {
				parent.HasActiveChild = true
				inv.Audits[parentID] = parent
				queue = append(queue, parent.ParentID, parent.ParentAuditID, parent.ResumeRootID)
			}
		}
	}
	// Load full body ONLY for audits that actually hold temp artifacts so the 5-gate release check is exact.
	if len(tempAuditIDs) > 0 {
		ids := sortedKeys(tempAuditIDs)
		var tempAudits []Audit
		check(d.Select("id, body").Where("owner_id=? AND id IN ?", owner, ids).Find(&tempAudits))
		for _, a := range tempAudits {
			info := inv.Audits[a.ID]
			info.Body = unpack(a.Body)
			inv.Audits[a.ID] = info
		}
	}

	// 6. Parses (OCTET_LENGTH only, never scanning LONGTEXT body).
	var parseRows []struct {
		ID         string
		MaterialID string
		Sha256     string
		CreatedAt  time.Time
		BodyBytes  int64
	}
	check(d.Model(&Parse{}).
		Select("id, material_id, COALESCE(NULLIF(sha256, ''), COALESCE(body->>'$.sha256', '')) AS sha256, created_at, OCTET_LENGTH(body) AS body_bytes").
		Where("owner_id=?", owner).
		Scan(&parseRows))
	for _, r := range parseRows {
		inv.Parses = append(inv.Parses, storageParseInfo{
			ID:         r.ID,
			MaterialID: r.MaterialID,
			Sha256:     r.Sha256,
			Bytes:      r.BodyBytes,
			CreatedAt:  r.CreatedAt,
		})
		if len(r.Sha256) == 64 {
			inv.AllReferencedSHAs[r.Sha256] = true
		}
	}

	// 7. Disk blobs under storage/<owner>/blobs.
	inv.DiskBlobs = scanOwnerDiskBlobs(b.s.storage, owner)
	return inv
}

func scanOwnerDiskBlobs(storageRoot, owner string) []storageBlobInfo {
	if storageRoot == "" || owner == "" {
		return nil
	}
	root := filepath.Join(storageRoot, owner, "blobs")
	var blobs []storageBlobInfo
	_ = filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if entry.Type().IsRegular() && len(entry.Name()) == 64 {
			if info, statErr := entry.Info(); statErr == nil {
				blobs = append(blobs, storageBlobInfo{
					Sha256:  entry.Name(),
					Bytes:   info.Size(),
					ModTime: info.ModTime().UTC(),
				})
			}
		}
		return nil
	})
	return blobs
}

func (b *mysqlStorageBackend) ExecuteCleanup(owner string, actor User, previewID string, candidates []cleanupTarget, opts cleanupPreviewOptions, policy storageRetentionPolicy, now time.Time) cleanupExecutionResult {
	res := cleanupExecutionResult{
		DeletedItems: []M{},
		SkippedItems: []M{},
	}
	// Empty previewed candidate set MUST perform zero DB/disk mutations and zero side effects.
	if len(candidates) == 0 {
		return res
	}

	var orphanBlobsToCheck []cleanupTarget
	purgedTrashBlobSHAs := map[string]bool{}

	tx(b.s.db, owner, func(d *gorm.DB) {
		// Re-load live state and re-verify ALL 5 protections inside the locked transaction!
		live := b.loadInventoryWithDB(d, owner)
		eval := evaluateStorageInventory(live, opts, policy, now)
		liveByKey := map[string]cleanupTarget{}
		for _, it := range eval.PreviewItems {
			liveByKey[it.Kind+":"+it.ID] = it
		}

		for _, cand := range candidates {
			key := cand.Kind + ":" + cand.ID
			current, exists := liveByKey[key]
			if !exists {
				// Already removed or no longer eligible (e.g., blob became referenced or record restored).
				reason, detail := "referenced", "对象已变更或已被引用，已跳过清理"
				if cand.Kind == "orphan_blob" && live.AllReferencedSHAs[cand.ID] {
					reason, detail = "referenced", "原件文件已被新记录引用，已跳过清理"
				} else if cand.Kind == "orphan_parse" && live.ReferencedParseIDs[cand.ID] {
					reason, detail = "referenced", "解析缓存已被新记录引用，已跳过清理"
				}
				res.SkippedCount++
				res.SkippedItems = append(res.SkippedItems, M{
					"id":                cand.ID,
					"kind":              cand.Kind,
					"title":             cand.Title,
					"protection_reason": reason,
					"protection_detail": detail,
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
				var n int64
				freed := current.Bytes
				if len(cand.TempRowIDs) > 0 {
					n, freed = deleteTempArtifactIDsTx(d, owner, current.ID, cand.TempRowIDs)
				} else {
					n = deleteTempArtifactsTx(d, owner, current.ID)
				}
				if n > 0 {
					res.DeletedCount++
					res.FreedBytes += freed
					res.DeletedItems = append(res.DeletedItems, M{"id": current.ID, "kind": current.Kind, "title": current.Title, "bytes": freed})
				} else {
					res.SkippedCount++
					res.SkippedItems = append(res.SkippedItems, M{"id": current.ID, "kind": current.Kind, "title": current.Title, "protection_reason": "retention_policy", "protection_detail": "临时产物已不存在或已清理"})
				}
			case "trash":
				var op Operation
				check(d.Where("owner_id=? AND id=? AND deleted_at IS NOT NULL", owner, current.ID).Limit(1).Find(&op))
				if op.ID == "" {
					res.SkippedCount++
					res.SkippedItems = append(res.SkippedItems, M{"id": current.ID, "kind": current.Kind, "title": current.Title, "protection_reason": "retention_policy", "protection_detail": "记录已恢复或已移除"})
					continue
				}
				if active(op.Status) || hasActiveResumeChild(d, op) {
					res.SkippedCount++
					res.SkippedItems = append(res.SkippedItems, M{"id": current.ID, "kind": current.Kind, "title": current.Title, "protection_reason": "in_flight", "protection_detail": "存在进行中的续审任务，记录与临时产物受保护"})
					continue
				}
				// Never cascade-delete unpreviewed, protected, or post-preview newly added
				// audit_temp rows during trash purge: if any temp row still exists for this
				// audit (e.g. temp_artifacts unselected, protected, or inserted after preview),
				// skip purging the trashed audit altogether.
				if op.AuditID != "" {
					var remainingTemp int64
					check(d.Model(&Entity{}).
						Where("owner_id=? AND kind=? AND parent_id=?", owner, tempArtifactKind, op.AuditID).
						Count(&remainingTemp))
					if remainingTemp > 0 {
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
				var materialIDsToCollect []string
				if op.AuditID != "" {
					var a Audit
					check(d.Where("owner_id=? AND id=?", owner, op.AuditID).Limit(1).Find(&a))
					if a.ID != "" {
						ab := unpack(a.Body)
						for _, fkey := range []string{"materials", "contracts"} {
							for _, f := range maps(ab[fkey]) {
								if sha := str(f, "sha256"); isSafeBlobHash(sha) {
									purgedTrashBlobSHAs[sha] = true
								}
								if mid := str(f, "id"); mid != "" {
									materialIDsToCollect = append(materialIDsToCollect, mid)
								}
							}
						}
						check(d.Delete(&a))
						for _, mid := range unique(materialIDsToCollect) {
							for _, sha := range collectUnusedParsesForTrashPurge(d, owner, mid) {
								purgedTrashBlobSHAs[sha] = true
							}
						}
					}
				}
				check(d.Where("owner_id=? AND operation_id=?", owner, op.ID).Delete(&Submission{}))
				check(d.Delete(&op))
				if op.Type == "doc_review" {
					ob := unpack(op.Body)
					if sha := str(ob, "sha256"); isSafeBlobHash(sha) {
						purgedTrashBlobSHAs[sha] = true
					}
					for _, sha := range collectUnusedParsesForTrashPurge(d, owner, str(ob, "material_id")) {
						purgedTrashBlobSHAs[sha] = true
					}
				} else if op.Type == contractRuleJob {
					c := object(unpack(op.Body)["contract"])
					if sha := str(c, "sha256"); isSafeBlobHash(sha) {
						purgedTrashBlobSHAs[sha] = true
					}
					for _, sha := range collectUnusedParsesForTrashPurge(d, owner, str(c, "id")) {
						purgedTrashBlobSHAs[sha] = true
					}
				}
				res.DeletedCount++
				res.FreedBytes += current.Bytes
				res.DeletedItems = append(res.DeletedItems, M{"id": current.ID, "kind": current.Kind, "title": current.Title, "bytes": current.Bytes})
			case "orphan_parse":
				r := d.Where("owner_id=? AND id=?", owner, current.ID).Delete(&Parse{})
				check(r)
				if r.RowsAffected > 0 {
					res.DeletedCount++
					res.FreedBytes += current.Bytes
					res.DeletedItems = append(res.DeletedItems, M{"id": current.ID, "kind": current.Kind, "title": current.Title, "bytes": current.Bytes})
				} else {
					res.SkippedCount++
					res.SkippedItems = append(res.SkippedItems, M{"id": current.ID, "kind": current.Kind, "title": current.Title, "protection_reason": "retention_policy", "protection_detail": "解析缓存已不存在或已清理"})
				}
			case "orphan_blob":
				orphanBlobsToCheck = append(orphanBlobsToCheck, current)
			}
		}
	})

	// After DB commit (with fileMu still held exclusively), delete ONLY the exact
	// previewed orphan blobs and ONLY the specific blobs released by purged trash
	// items—NEVER calling global sweepBlobs(owner).
	blobsDir := filepath.Join(b.s.storage, owner, "blobs")
	orphanSet := map[string]bool{}
	if len(orphanBlobsToCheck) > 0 {
		orphanHashes := make([]string, 0, len(orphanBlobsToCheck))
		for _, blob := range orphanBlobsToCheck {
			orphanHashes = append(orphanHashes, blob.ID)
			orphanSet[blob.ID] = true
		}
		blobRes := removeSpecificUnreferencedBlobs(b.s.db, owner, blobsDir, orphanHashes)
		for _, blob := range orphanBlobsToCheck {
			if actualBytes, removed := blobRes.RemovedBytes[blob.ID]; removed {
				res.DeletedCount++
				res.FreedBytes += actualBytes
				res.DeletedItems = append(res.DeletedItems, M{"id": blob.ID, "kind": blob.Kind, "title": blob.Title, "bytes": actualBytes})
			} else if blobRes.Referenced[blob.ID] {
				res.SkippedCount++
				res.SkippedItems = append(res.SkippedItems, M{
					"id":                blob.ID,
					"kind":              blob.Kind,
					"title":             blob.Title,
					"protection_reason": "referenced",
					"protection_detail": "原件文件已被引用，已跳过清理",
				})
			} else if blobRes.Missing[blob.ID] {
				res.SkippedCount++
				res.SkippedItems = append(res.SkippedItems, M{
					"id":                blob.ID,
					"kind":              blob.Kind,
					"title":             blob.Title,
					"protection_reason": "retention_policy",
					"protection_detail": "原件文件已不存在或已被移除",
				})
			} else {
				res.SkippedCount++
				res.SkippedItems = append(res.SkippedItems, M{
					"id":                blob.ID,
					"kind":              blob.Kind,
					"title":             blob.Title,
					"protection_reason": "retention_policy",
					"protection_detail": "文件删除暂未完成，请稍后重试",
				})
			}
		}
	}

	if len(purgedTrashBlobSHAs) > 0 {
		trashHashes := make([]string, 0, len(purgedTrashBlobSHAs))
		for sha := range purgedTrashBlobSHAs {
			if !orphanSet[sha] {
				trashHashes = append(trashHashes, sha)
			}
		}
		if len(trashHashes) > 0 {
			removeSpecificUnreferencedBlobs(b.s.db, owner, blobsDir, trashHashes)
		}
	}

	// Record workspace audit event AFTER disk deletions so deleted_count,
	// freed_bytes, and audit log match actual deletions 1:1.
	if res.DeletedCount > 0 {
		tx(b.s.db, owner, func(d *gorm.DB) {
			title := fmt.Sprintf("清理存储空间 · %d 项", res.DeletedCount)
			check(d.Create(&Operation{
				ID:      uid(),
				OwnerID: owner,
				Type:    "change",
				Status:  "completed",
				Title:   truncateTitle(title),
				Body: pack(M{
					"actor":         actorSnapshot(actor),
					"action":        "storage_cleanup",
					"target_type":   "storage",
					"target_id":     previewID,
					"target_name":   title,
					"deleted_count": res.DeletedCount,
					"skipped_count": res.SkippedCount,
					"freed_bytes":   res.FreedBytes,
					"finished_at":   now,
				}),
			}))
		})
	}
	return res
}
