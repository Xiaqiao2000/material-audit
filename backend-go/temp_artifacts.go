package main

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm"
)

const tempArtifactKind = "audit_temp"

type tempArtifact struct {
	ID        string    `json:"id"`
	OwnerID   string    `json:"owner_id"`
	AuditID   string    `json:"audit_id"`
	Name      string    `json:"name"`
	Payload   M         `json:"payload,omitempty"`
	Bytes     int64     `json:"bytes"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

type tempArtifactStats struct {
	TotalBytes int64            `json:"total_bytes"`
	ItemCount  int              `json:"item_count"`
	AuditCount int              `json:"audit_count"`
	ByAudit    map[string]int64 `json:"by_audit,omitempty"`
}

type tempArtifactGroup struct {
	AuditID   string    `json:"audit_id"`
	ItemCount int       `json:"item_count"`
	Bytes     int64     `json:"bytes"`
	OldestAt  time.Time `json:"oldest_at"`
	NewestAt  time.Time `json:"newest_at"`
	RowIDs    []string  `json:"-"`
}

type tempArtifactWrite struct {
	name    string
	payload M
	raw     []byte // optional pre-marshaled JSON encoded outside lock
}

// tempArtifactStore persists per-audit intermediate review artifacts (contract
// ledger, file-batch receipts, cross-screen digests, hazard lattices) outside
// ma_audits.body so checkpoints stay O(1) and cleanly separated from formal
// reports without adding DDL migrations.
type tempArtifactStore interface {
	Put(ctx context.Context, owner, auditID, name string, payload M) error
	Get(ctx context.Context, owner, auditID, name string) (tempArtifact, bool, error)
	ListByAudit(ctx context.Context, owner, auditID string) ([]tempArtifact, error)
	DeleteByAudit(ctx context.Context, owner, auditID string) (int64, error)
	StatsByOwner(ctx context.Context, owner string) (tempArtifactStats, error)
	ReclaimableByOwner(ctx context.Context, owner string, olderThan time.Time, excludeAudits map[string]bool) ([]tempArtifactGroup, error)
}

// tempArtifactBatchStore is an optional fast-path interface implemented by
// concrete stores (entityTempArtifactStore, memTempArtifactStore) to upsert a
// batch of pre-marshaled artifacts in a single SELECT + bulk INSERT. Custom
// test doubles that only override Put continue to use per-item Put calls.
type tempArtifactBatchStore interface {
	PutBatch(ctx context.Context, owner, auditID string, items []tempArtifactWrite) error
}

func validateTempArtifactName(name string) error {
	if strings.TrimSpace(name) == "" {
		return errors.New("owner, auditID, and artifact name are required")
	}
	if len([]rune(name)) > 255 {
		return errors.New("artifact name exceeds 255 characters")
	}
	return nil
}

func validateTempArtifactKey(owner, auditID, name string) error {
	if strings.TrimSpace(owner) == "" || strings.TrimSpace(auditID) == "" || strings.TrimSpace(name) == "" {
		return errors.New("owner, auditID, and artifact name are required")
	}
	if len([]rune(name)) > 255 {
		return errors.New("artifact name exceeds 255 characters")
	}
	return nil
}

// prepareTempArtifactWrites validates artifact names, deduplicates by name
// (keeping the latest write), and pre-marshals JSON payloads so callers can
// encode outside database/workspace locks before invoking PutBatch.
func prepareTempArtifactWrites(items []tempArtifactWrite) ([]tempArtifactWrite, error) {
	if len(items) == 0 {
		return nil, nil
	}
	dedup := make([]tempArtifactWrite, 0, len(items))
	idxByName := make(map[string]int, len(items))
	for _, item := range items {
		if err := validateTempArtifactName(item.name); err != nil {
			return nil, err
		}
		if prevIdx, ok := idxByName[item.name]; ok {
			dedup[prevIdx] = item
			continue
		}
		idxByName[item.name] = len(dedup)
		dedup = append(dedup, item)
	}
	for i := range dedup {
		if len(dedup[i].raw) == 0 {
			payload := dedup[i].payload
			if payload == nil {
				payload = M{}
			}
			raw, err := json.Marshal(payload)
			if err != nil {
				return nil, err
			}
			dedup[i].raw = raw
		}
	}
	return dedup, nil
}

func putTempArtifactBatch(ctx context.Context, store tempArtifactStore, owner, auditID string, items []tempArtifactWrite) (string, error) {
	if len(items) == 0 {
		return "", nil
	}
	if bs, ok := store.(tempArtifactBatchStore); ok {
		return "", bs.PutBatch(ctx, owner, auditID, items)
	}
	for _, tw := range items {
		if err := store.Put(ctx, owner, auditID, tw.name, tw.payload); err != nil {
			return tw.name, err
		}
	}
	return "", nil
}

// entityTempArtifactStore stores each temporary artifact as an indexed row in
// the existing ma_entities table (kind='audit_temp', parent_id=audit_id,
// name=<artifact_key>), using existing INDEX(owner_id,kind,parent_id) and
// INDEX(owner_id,kind,name) with zero DDL changes.
type entityTempArtifactStore struct {
	db *gorm.DB
}

func newEntityTempArtifactStore(db *gorm.DB) *entityTempArtifactStore {
	return &entityTempArtifactStore{db: db}
}

func (s *Server) tempArtifacts() tempArtifactStore {
	if s == nil || s.db == nil {
		return nil
	}
	return newEntityTempArtifactStore(s.db)
}

func (e *entityTempArtifactStore) Put(ctx context.Context, owner, auditID, name string, payload M) error {
	if e == nil || e.db == nil {
		return errors.New("temp artifact store has no database")
	}
	if err := validateTempArtifactKey(owner, auditID, name); err != nil {
		return err
	}
	if payload == nil {
		payload = M{}
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	d := e.db.WithContext(ctx)
	var existing []Entity
	if err := d.Select("id,created_at").
		Where("owner_id=? AND kind=? AND parent_id=? AND name=?", owner, tempArtifactKind, auditID, name).
		Order("created_at ASC, id ASC").
		Find(&existing).Error; err != nil {
		return err
	}
	if len(existing) > 0 {
		keepID := existing[0].ID
		if err := d.Model(&Entity{}).
			Where("id=? AND owner_id=? AND kind=?", keepID, owner, tempArtifactKind).
			Updates(map[string]any{"body": string(raw), "updated_at": now}).Error; err != nil {
			return err
		}
		if len(existing) > 1 {
			extra := make([]string, 0, len(existing)-1)
			for _, dup := range existing[1:] {
				extra = append(extra, dup.ID)
			}
			if err := d.Where("owner_id=? AND kind=? AND id IN ?", owner, tempArtifactKind, extra).Delete(&Entity{}).Error; err != nil {
				return err
			}
		}
		return nil
	}
	row := Entity{
		ID:        uid(),
		OwnerID:   owner,
		Kind:      tempArtifactKind,
		ParentID:  auditID,
		Name:      name,
		Body:      string(raw),
		CreatedAt: now,
		UpdatedAt: now,
	}
	return d.Create(&row).Error
}

// PutBatch upserts multiple temp artifacts for one audit using a single
// SELECT ... WHERE name IN ? query, a single bulk INSERT for new rows, and
// targeted UPDATEs only for existing rows. Pre-marshaled item.raw bytes are
// used directly so JSON marshaling happens outside workspace/DB locks.
func (e *entityTempArtifactStore) PutBatch(ctx context.Context, owner, auditID string, items []tempArtifactWrite) error {
	if len(items) == 0 {
		return nil
	}
	if e == nil || e.db == nil {
		return errors.New("temp artifact store has no database")
	}
	if strings.TrimSpace(owner) == "" || strings.TrimSpace(auditID) == "" {
		return errors.New("owner, auditID, and artifact name are required")
	}
	prepared, err := prepareTempArtifactWrites(items)
	if err != nil {
		return err
	}
	names := make([]string, len(prepared))
	for i, item := range prepared {
		names[i] = item.name
	}
	now := time.Now().UTC()
	d := e.db.WithContext(ctx)

	var existing []Entity
	if err := d.Select("id,name,created_at").
		Where("owner_id=? AND kind=? AND parent_id=? AND name IN ?", owner, tempArtifactKind, auditID, names).
		Order("created_at ASC, id ASC").
		Find(&existing).Error; err != nil {
		return err
	}

	keepByName := make(map[string]string, len(existing))
	var extraIDs []string
	for _, row := range existing {
		if _, seen := keepByName[row.Name]; !seen {
			keepByName[row.Name] = row.ID
		} else {
			extraIDs = append(extraIDs, row.ID)
		}
	}

	toInsert := make([]Entity, 0, len(prepared))
	type pendingUpdate struct {
		id  string
		raw []byte
	}
	var toUpdate []pendingUpdate
	for _, item := range prepared {
		if keepID, ok := keepByName[item.name]; ok {
			toUpdate = append(toUpdate, pendingUpdate{id: keepID, raw: item.raw})
			continue
		}
		toInsert = append(toInsert, Entity{
			ID:        uid(),
			OwnerID:   owner,
			Kind:      tempArtifactKind,
			ParentID:  auditID,
			Name:      item.name,
			Body:      string(item.raw),
			CreatedAt: now,
			UpdatedAt: now,
		})
	}

	if len(toInsert) > 0 {
		if err := d.Create(&toInsert).Error; err != nil {
			return err
		}
	}
	for _, upd := range toUpdate {
		if err := d.Model(&Entity{}).
			Where("id=? AND owner_id=? AND kind=?", upd.id, owner, tempArtifactKind).
			Updates(map[string]any{"body": string(upd.raw), "updated_at": now}).Error; err != nil {
			return err
		}
	}
	if len(extraIDs) > 0 {
		if err := d.Where("owner_id=? AND kind=? AND id IN ?", owner, tempArtifactKind, extraIDs).Delete(&Entity{}).Error; err != nil {
			return err
		}
	}
	return nil
}

func (e *entityTempArtifactStore) Get(ctx context.Context, owner, auditID, name string) (tempArtifact, bool, error) {
	if e == nil || e.db == nil {
		return tempArtifact{}, false, errors.New("temp artifact store has no database")
	}
	if err := validateTempArtifactKey(owner, auditID, name); err != nil {
		return tempArtifact{}, false, err
	}
	var rows []Entity
	if err := e.db.WithContext(ctx).
		Where("owner_id=? AND kind=? AND parent_id=? AND name=?", owner, tempArtifactKind, auditID, name).
		Order("updated_at DESC, id DESC").
		Limit(1).
		Find(&rows).Error; err != nil {
		return tempArtifact{}, false, err
	}
	if len(rows) == 0 {
		return tempArtifact{}, false, nil
	}
	art, err := entityToTempArtifact(rows[0])
	if err != nil {
		return tempArtifact{}, false, err
	}
	return art, true, nil
}

func (e *entityTempArtifactStore) ListByAudit(ctx context.Context, owner, auditID string) ([]tempArtifact, error) {
	if e == nil || e.db == nil {
		return nil, errors.New("temp artifact store has no database")
	}
	if strings.TrimSpace(owner) == "" || strings.TrimSpace(auditID) == "" {
		return nil, errors.New("owner and auditID are required")
	}
	var rows []Entity
	if err := e.db.WithContext(ctx).
		Where("owner_id=? AND kind=? AND parent_id=?", owner, tempArtifactKind, auditID).
		Order("name ASC, id ASC").
		Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]tempArtifact, 0, len(rows))
	for _, row := range rows {
		art, err := entityToTempArtifact(row)
		if err != nil {
			return nil, err
		}
		out = append(out, art)
	}
	return out, nil
}

func (e *entityTempArtifactStore) DeleteByAudit(ctx context.Context, owner, auditID string) (int64, error) {
	if e == nil || e.db == nil {
		return 0, errors.New("temp artifact store has no database")
	}
	if strings.TrimSpace(owner) == "" || strings.TrimSpace(auditID) == "" {
		return 0, errors.New("owner and auditID are required")
	}
	res := e.db.WithContext(ctx).
		Where("owner_id=? AND kind=? AND parent_id=?", owner, tempArtifactKind, auditID).
		Delete(&Entity{})
	return res.RowsAffected, res.Error
}

func deleteTempArtifactsTx(d *gorm.DB, owner, auditID string) int64 {
	if d == nil || owner == "" || auditID == "" {
		return 0
	}
	res := d.Where("owner_id=? AND kind=? AND parent_id=?", owner, tempArtifactKind, auditID).Delete(&Entity{})
	check(res)
	return res.RowsAffected
}

func deleteTempArtifactIDsTx(d *gorm.DB, owner, auditID string, ids []string) (int64, int64) {
	if d == nil || owner == "" || auditID == "" || len(ids) == 0 {
		return 0, 0
	}
	var bytes int64
	check(d.Model(&Entity{}).
		Select("COALESCE(SUM(OCTET_LENGTH(body)), 0)").
		Where("owner_id=? AND kind=? AND parent_id=? AND id IN ?", owner, tempArtifactKind, auditID, ids).
		Scan(&bytes))
	res := d.Where("owner_id=? AND kind=? AND parent_id=? AND id IN ?", owner, tempArtifactKind, auditID, ids).Delete(&Entity{})
	check(res)
	return res.RowsAffected, bytes
}

type tempArtifactAggRow struct {
	AuditID   string
	ItemCount int
	Bytes     int64
	OldestAt  time.Time
	NewestAt  time.Time
}

func (e *entityTempArtifactStore) aggregateByAudit(ctx context.Context, owner string) ([]tempArtifactAggRow, error) {
	if e == nil || e.db == nil {
		return nil, errors.New("temp artifact store has no database")
	}
	if strings.TrimSpace(owner) == "" {
		return nil, errors.New("owner is required")
	}
	var rows []tempArtifactAggRow
	err := e.db.WithContext(ctx).
		Model(&Entity{}).
		Select("parent_id AS audit_id, COUNT(*) AS item_count, COALESCE(SUM(OCTET_LENGTH(body)), 0) AS bytes, MIN(created_at) AS oldest_at, MAX(updated_at) AS newest_at").
		Where("owner_id=? AND kind=?", owner, tempArtifactKind).
		Group("parent_id").
		Order("oldest_at ASC, parent_id ASC").
		Scan(&rows).Error
	return rows, err
}

func (e *entityTempArtifactStore) StatsByOwner(ctx context.Context, owner string) (tempArtifactStats, error) {
	rows, err := e.aggregateByAudit(ctx, owner)
	if err != nil {
		return tempArtifactStats{}, err
	}
	stats := tempArtifactStats{ByAudit: map[string]int64{}}
	for _, r := range rows {
		stats.TotalBytes += r.Bytes
		stats.ItemCount += r.ItemCount
		stats.AuditCount++
		stats.ByAudit[r.AuditID] = r.Bytes
	}
	return stats, nil
}

func (e *entityTempArtifactStore) ReclaimableByOwner(ctx context.Context, owner string, olderThan time.Time, excludeAudits map[string]bool) ([]tempArtifactGroup, error) {
	rows, err := e.aggregateByAudit(ctx, owner)
	if err != nil {
		return nil, err
	}
	out := make([]tempArtifactGroup, 0, len(rows))
	for _, r := range rows {
		if excludeAudits[r.AuditID] {
			continue
		}
		if !olderThan.IsZero() && r.NewestAt.After(olderThan) {
			continue
		}
		out = append(out, tempArtifactGroup{
			AuditID:   r.AuditID,
			ItemCount: r.ItemCount,
			Bytes:     r.Bytes,
			OldestAt:  r.OldestAt,
			NewestAt:  r.NewestAt,
		})
	}
	return out, nil
}

func entityToTempArtifact(row Entity) (tempArtifact, error) {
	payload := M{}
	if row.Body != "" {
		if err := json.Unmarshal([]byte(row.Body), &payload); err != nil {
			return tempArtifact{}, err
		}
	}
	return tempArtifact{
		ID:        row.ID,
		OwnerID:   row.OwnerID,
		AuditID:   row.ParentID,
		Name:      row.Name,
		Payload:   payload,
		Bytes:     int64(len(row.Body)),
		CreatedAt: row.CreatedAt,
		UpdatedAt: row.UpdatedAt,
	}, nil
}

// memTempArtifactStore is an in-memory implementation of tempArtifactStore for
// pure-Go unit tests and benchmarks without MySQL.
type memTempArtifactStore struct {
	mu   sync.RWMutex
	now  func() time.Time
	rows map[string]map[string]map[string]memTempRow // owner -> auditID -> name -> row
}

type memTempRow struct {
	id        string
	body      []byte
	createdAt time.Time
	updatedAt time.Time
}

func newMemTempArtifactStore() *memTempArtifactStore {
	return &memTempArtifactStore{
		now:  func() time.Time { return time.Now().UTC() },
		rows: map[string]map[string]map[string]memTempRow{},
	}
}

func (m *memTempArtifactStore) Put(ctx context.Context, owner, auditID, name string, payload M) error {
	if ctx != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	if err := validateTempArtifactKey(owner, auditID, name); err != nil {
		return err
	}
	if payload == nil {
		payload = M{}
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	ts := m.now()
	m.mu.Lock()
	defer m.mu.Unlock()
	byAudit := m.rows[owner]
	if byAudit == nil {
		byAudit = map[string]map[string]memTempRow{}
		m.rows[owner] = byAudit
	}
	byName := byAudit[auditID]
	if byName == nil {
		byName = map[string]memTempRow{}
		byAudit[auditID] = byName
	}
	if prev, ok := byName[name]; ok {
		prev.body = raw
		prev.updatedAt = ts
		byName[name] = prev
		return nil
	}
	byName[name] = memTempRow{
		id:        uid(),
		body:      raw,
		createdAt: ts,
		updatedAt: ts,
	}
	return nil
}

func (m *memTempArtifactStore) PutBatch(ctx context.Context, owner, auditID string, items []tempArtifactWrite) error {
	if ctx != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	if len(items) == 0 {
		return nil
	}
	if strings.TrimSpace(owner) == "" || strings.TrimSpace(auditID) == "" {
		return errors.New("owner, auditID, and artifact name are required")
	}
	prepared, err := prepareTempArtifactWrites(items)
	if err != nil {
		return err
	}
	ts := m.now()
	m.mu.Lock()
	defer m.mu.Unlock()
	byAudit := m.rows[owner]
	if byAudit == nil {
		byAudit = map[string]map[string]memTempRow{}
		m.rows[owner] = byAudit
	}
	byName := byAudit[auditID]
	if byName == nil {
		byName = map[string]memTempRow{}
		byAudit[auditID] = byName
	}
	for _, item := range prepared {
		rawCopy := append([]byte(nil), item.raw...)
		if prev, ok := byName[item.name]; ok {
			prev.body = rawCopy
			prev.updatedAt = ts
			byName[item.name] = prev
			continue
		}
		byName[item.name] = memTempRow{
			id:        uid(),
			body:      rawCopy,
			createdAt: ts,
			updatedAt: ts,
		}
	}
	return nil
}

func (m *memTempArtifactStore) Get(ctx context.Context, owner, auditID, name string) (tempArtifact, bool, error) {
	if ctx != nil && ctx.Err() != nil {
		return tempArtifact{}, false, ctx.Err()
	}
	if err := validateTempArtifactKey(owner, auditID, name); err != nil {
		return tempArtifact{}, false, err
	}
	m.mu.RLock()
	row, ok := m.rows[owner][auditID][name]
	m.mu.RUnlock()
	if !ok {
		return tempArtifact{}, false, nil
	}
	payload := M{}
	if err := json.Unmarshal(row.body, &payload); err != nil {
		return tempArtifact{}, false, err
	}
	return tempArtifact{
		ID:        row.id,
		OwnerID:   owner,
		AuditID:   auditID,
		Name:      name,
		Payload:   payload,
		Bytes:     int64(len(row.body)),
		CreatedAt: row.createdAt,
		UpdatedAt: row.updatedAt,
	}, true, nil
}

func (m *memTempArtifactStore) ListByAudit(ctx context.Context, owner, auditID string) ([]tempArtifact, error) {
	if ctx != nil && ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if strings.TrimSpace(owner) == "" || strings.TrimSpace(auditID) == "" {
		return nil, errors.New("owner and auditID are required")
	}
	m.mu.RLock()
	byName := m.rows[owner][auditID]
	names := make([]string, 0, len(byName))
	copied := make(map[string]memTempRow, len(byName))
	for name, row := range byName {
		names = append(names, name)
		copied[name] = row
	}
	m.mu.RUnlock()
	sort.Strings(names)
	out := make([]tempArtifact, 0, len(names))
	for _, name := range names {
		row := copied[name]
		payload := M{}
		if err := json.Unmarshal(row.body, &payload); err != nil {
			return nil, err
		}
		out = append(out, tempArtifact{
			ID:        row.id,
			OwnerID:   owner,
			AuditID:   auditID,
			Name:      name,
			Payload:   payload,
			Bytes:     int64(len(row.body)),
			CreatedAt: row.createdAt,
			UpdatedAt: row.updatedAt,
		})
	}
	return out, nil
}

func (m *memTempArtifactStore) DeleteByAudit(ctx context.Context, owner, auditID string) (int64, error) {
	if ctx != nil && ctx.Err() != nil {
		return 0, ctx.Err()
	}
	if strings.TrimSpace(owner) == "" || strings.TrimSpace(auditID) == "" {
		return 0, errors.New("owner and auditID are required")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	byAudit := m.rows[owner]
	if byAudit == nil {
		return 0, nil
	}
	n := int64(len(byAudit[auditID]))
	delete(byAudit, auditID)
	if len(byAudit) == 0 {
		delete(m.rows, owner)
	}
	return n, nil
}

func (m *memTempArtifactStore) StatsByOwner(ctx context.Context, owner string) (tempArtifactStats, error) {
	if ctx != nil && ctx.Err() != nil {
		return tempArtifactStats{}, ctx.Err()
	}
	if strings.TrimSpace(owner) == "" {
		return tempArtifactStats{}, errors.New("owner is required")
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	stats := tempArtifactStats{ByAudit: map[string]int64{}}
	for auditID, byName := range m.rows[owner] {
		if len(byName) == 0 {
			continue
		}
		var auditBytes int64
		for _, row := range byName {
			auditBytes += int64(len(row.body))
			stats.ItemCount++
		}
		stats.TotalBytes += auditBytes
		stats.AuditCount++
		stats.ByAudit[auditID] = auditBytes
	}
	return stats, nil
}

func (m *memTempArtifactStore) ReclaimableByOwner(ctx context.Context, owner string, olderThan time.Time, excludeAudits map[string]bool) ([]tempArtifactGroup, error) {
	if ctx != nil && ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if strings.TrimSpace(owner) == "" {
		return nil, errors.New("owner is required")
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	var groups []tempArtifactGroup
	for auditID, byName := range m.rows[owner] {
		if len(byName) == 0 || excludeAudits[auditID] {
			continue
		}
		g := tempArtifactGroup{AuditID: auditID, ItemCount: len(byName)}
		for _, row := range byName {
			g.Bytes += int64(len(row.body))
			if g.OldestAt.IsZero() || row.createdAt.Before(g.OldestAt) {
				g.OldestAt = row.createdAt
			}
			if g.NewestAt.IsZero() || row.updatedAt.After(g.NewestAt) {
				g.NewestAt = row.updatedAt
			}
		}
		if !olderThan.IsZero() && g.NewestAt.After(olderThan) {
			continue
		}
		groups = append(groups, g)
	}
	sort.Slice(groups, func(i, j int) bool {
		if !groups[i].OldestAt.Equal(groups[j].OldestAt) {
			return groups[i].OldestAt.Before(groups[j].OldestAt)
		}
		return groups[i].AuditID < groups[j].AuditID
	})
	return groups, nil
}

func isHexSHA256(v string) bool {
	if len(v) != 64 {
		return false
	}
	_, err := hex.DecodeString(v)
	return err == nil
}

func hasActiveResumeChild(d *gorm.DB, op Operation) bool {
	if d == nil || (op.ID == "" && op.AuditID == "") {
		return false
	}
	root := attemptRoot(op)
	refs := unique([]string{op.ID, op.AuditID, root})
	if len(refs) == 0 {
		return false
	}
	var activeOps []Operation
	check(d.Select("id, audit_id, parent_id, body").
		Where("owner_id=? AND id<>? AND status IN ?", op.OwnerID, op.ID, []string{"queued", "running"}).
		Find(&activeOps))
	if len(activeOps) == 0 {
		return false
	}
	refSet := map[string]bool{}
	for _, r := range refs {
		refSet[r] = true
	}
	activeAuditIDs := map[string]bool{}
	for _, ao := range activeOps {
		if refSet[ao.ParentID] || (ao.AuditID != "" && ao.AuditID != op.AuditID && refSet[ao.AuditID]) {
			return true
		}
		ab := unpack(ao.Body)
		for _, k := range []string{"resume_root_id", "parent_audit_id", "parent_id"} {
			if v := str(ab, k); v != "" && refSet[v] {
				return true
			}
		}
		if ao.AuditID != "" {
			activeAuditIDs[ao.AuditID] = true
		}
	}
	if len(activeAuditIDs) == 0 || op.AuditID == "" {
		return false
	}
	var audits []struct {
		ID            string
		ParentID      string
		ParentAuditID string
		ResumeRootID  string
	}
	check(d.Model(&Audit{}).
		Select("id, parent_id, COALESCE(body->>'$.parent_audit_id', '') AS parent_audit_id, COALESCE(body->>'$.resume_root_id', '') AS resume_root_id").
		Where("owner_id=?", op.OwnerID).
		Scan(&audits))
	type auditParentNode struct {
		parent      string
		parentAudit string
		resumeRoot  string
	}
	byID := make(map[string]auditParentNode, len(audits))
	for _, a := range audits {
		byID[a.ID] = auditParentNode{a.ParentID, a.ParentAuditID, a.ResumeRootID}
	}
	queue := sortedKeys(activeAuditIDs)
	seen := map[string]bool{}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		if seen[cur] {
			continue
		}
		seen[cur] = true
		node, ok := byID[cur]
		if !ok {
			continue
		}
		for _, next := range []string{node.parent, node.parentAudit, node.resumeRoot} {
			if next == "" {
				continue
			}
			if refSet[next] {
				return true
			}
			if !seen[next] {
				queue = append(queue, next)
			}
		}
	}
	return false
}

// canReleaseTempArtifacts enforces all 5 strict post-completion release gates:
// (1) opStatus == "completed" (always retain for interrupted/failed/partial_success so resume works),
// (2) all required results persisted with valid strict_digest and pointFinished,
// (3) coverage.state == "complete" and strictComplete(coverage.rule_review),
// (4) evidence_index (or persisted index_summary) and final citations persisted,
// (5) no active resume child (active_resume_child == false).
func canReleaseTempArtifacts(opStatus string, b M) (bool, string) {
	activeChild := flag(b, "active_resume_child") || flag(b, "has_active_resume_child")
	if resume := object(b["resume"]); resume != nil && flag(resume, "active_child") {
		activeChild = true
	}
	return canReleaseTempArtifactsWithChild(opStatus, b, activeChild)
}

func canReleaseTempArtifactsWithChild(opStatus string, b M, activeResumeChild bool) (bool, string) {
	// Gate 1: Only release once the operation is strictly completed.
	if opStatus != "completed" {
		return false, "operation_not_completed"
	}
	if b == nil {
		return false, "missing_audit_body"
	}

	// Gate 5: Never release while a resume child is active.
	if activeResumeChild {
		return false, "active_resume_child"
	}

	// Gate 2: All points have persisted, finished results with valid strict_digest.
	points := maps(b["points"])
	if len(points) == 0 {
		return false, "missing_points"
	}
	if retryHasOutstandingPoints(b) {
		return false, "outstanding_retry_points"
	}
	resultsByID := map[string]M{}
	for _, row := range maps(b["results"]) {
		if id := str(row, "point_id"); id != "" {
			resultsByID[id] = row
		}
	}
	for _, p := range points {
		id := str(p, "id")
		row := resultsByID[id]
		if row == nil || !pointFinished(row) {
			return false, "unfinished_result"
		}
		if !isHexSHA256(str(row, "strict_digest")) {
			return false, "invalid_strict_digest"
		}
	}

	// Gate 3: coverage.state == "complete" and strictComplete(rule_review).
	cov := object(b["coverage"])
	if cov == nil || str(cov, "state") != "complete" {
		return false, "coverage_incomplete"
	}
	rr := object(cov["rule_review"])
	if rr == nil || str(rr, "state") != "complete" || !strictComplete(rr) {
		return false, "rule_review_incomplete"
	}

	// Gate 4: evidence_index (or persisted index_summary) and final citations persisted.
	idx := object(b["evidence_index"])
	if idx == nil {
		idx = object(b["index_summary"])
	}
	if idx == nil || num(idx, "version", 0) < 1 || num(idx, "source_units", 0) <= 0 {
		return false, "evidence_index_missing"
	}
	indexedRules := map[string]M{}
	for _, r := range maps(idx["rules"]) {
		if id := str(r, "point_id"); id != "" {
			indexedRules[id] = r
		}
	}
	for _, p := range points {
		id := str(p, "id")
		ruleStats := indexedRules[id]
		if ruleStats == nil || num(ruleStats, "checked_units", 0) <= 0 {
			return false, "evidence_index_incomplete"
		}
		row := resultsByID[id]
		rawCites, hasCites := row["citations"]
		if !hasCites {
			return false, "citations_missing"
		}
		switch rawCites.(type) {
		case []M, []any:
		default:
			return false, "citations_missing"
		}
		verdict := str(row, "verdict")
		if verdict == "fail" || verdict == "doubt" {
			cites := maps(rawCites)
			if len(cites) == 0 {
				return false, "citations_missing"
			}
			validCite := false
			for _, c := range cites {
				if strings.TrimSpace(str(c, "quote")) != "" ||
					str(c, "snapshot_file_id") != "" ||
					str(c, "material_id") != "" ||
					str(c, "file_id") != "" {
					validCite = true
					break
				}
			}
			if !validCite {
				return false, "citations_missing"
			}
		}
	}

	return true, ""
}
