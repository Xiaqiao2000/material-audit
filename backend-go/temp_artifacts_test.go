package main

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

func TestMemTempArtifactStoreCRUDAndIsolation(t *testing.T) {
	ctx := context.Background()
	store := newMemTempArtifactStore()
	base := time.Date(2026, 12, 10, 8, 0, 0, 0, time.UTC)
	now := base
	store.now = func() time.Time { return now }

	// Validation errors.
	if err := store.Put(ctx, "", "a1", "k1", M{}); err == nil {
		t.Fatal("expected error for empty owner")
	}
	if err := store.Put(ctx, "o1", "a1", strings.Repeat("x", 256), M{}); err == nil {
		t.Fatal("expected error for >255 rune name")
	}

	// Put & Get + deep-copy isolation.
	if err := store.Put(ctx, "owner1", "audit1", "contract_ledger", M{"clauses": 12, "nested": M{"v": "old"}}); err != nil {
		t.Fatalf("Put failed: %v", err)
	}
	got, ok, err := store.Get(ctx, "owner1", "audit1", "contract_ledger")
	if err != nil || !ok {
		t.Fatalf("Get failed: ok=%v err=%v", ok, err)
	}
	if num(got.Payload, "clauses", 0) != 12 || got.Bytes <= 0 {
		t.Fatalf("unexpected artifact: %+v", got)
	}
	// Mutating returned payload must not corrupt stored bytes.
	got.Payload["clauses"] = 999
	object(got.Payload["nested"])["v"] = "mutated"
	got2, ok, err := store.Get(ctx, "owner1", "audit1", "contract_ledger")
	if err != nil || !ok || num(got2.Payload, "clauses", 0) != 12 || str(object(got2.Payload["nested"]), "v") != "old" {
		t.Fatalf("store payload was mutated through returned map: %+v", got2.Payload)
	}

	// Upsert updates existing row without duplicating.
	now = base.Add(2 * time.Hour)
	if err := store.Put(ctx, "owner1", "audit1", "contract_ledger", M{"clauses": 18}); err != nil {
		t.Fatalf("upsert Put failed: %v", err)
	}
	if err := store.Put(ctx, "owner1", "audit1", "file_batch:01", M{"marks": "NNCU"}); err != nil {
		t.Fatalf("second Put failed: %v", err)
	}
	now = base.Add(48 * time.Hour)
	if err := store.Put(ctx, "owner1", "audit2", "cross_screen", M{"pairs": 136}); err != nil {
		t.Fatalf("audit2 Put failed: %v", err)
	}
	if err := store.Put(ctx, "owner2", "audit1", "contract_ledger", M{"other": true}); err != nil {
		t.Fatalf("owner2 Put failed: %v", err)
	}

	list, err := store.ListByAudit(ctx, "owner1", "audit1")
	if err != nil || len(list) != 2 || list[0].Name != "contract_ledger" || list[1].Name != "file_batch:01" {
		t.Fatalf("unexpected ListByAudit: len=%d err=%v items=%+v", len(list), err, list)
	}
	if num(list[0].Payload, "clauses", 0) != 18 || !list[0].CreatedAt.Equal(base) || !list[0].UpdatedAt.Equal(base.Add(2*time.Hour)) {
		t.Fatalf("upsert metadata mismatch: %+v", list[0])
	}

	// StatsByOwner isolates owners.
	stats, err := store.StatsByOwner(ctx, "owner1")
	if err != nil || stats.AuditCount != 2 || stats.ItemCount != 3 || stats.TotalBytes <= 0 {
		t.Fatalf("unexpected stats: %+v err=%v", stats, err)
	}
	if stats.ByAudit["audit1"] <= 0 || stats.ByAudit["audit2"] <= 0 {
		t.Fatalf("missing per-audit breakdown: %+v", stats.ByAudit)
	}

	// ReclaimableByOwner respects olderThan and excludeAudits.
	groups, err := store.ReclaimableByOwner(ctx, "owner1", base.Add(24*time.Hour), nil)
	if err != nil || len(groups) != 1 || groups[0].AuditID != "audit1" || groups[0].ItemCount != 2 {
		t.Fatalf("expected only audit1 older than 24h, got %+v err=%v", groups, err)
	}
	groupsExcl, err := store.ReclaimableByOwner(ctx, "owner1", time.Time{}, map[string]bool{"audit1": true})
	if err != nil || len(groupsExcl) != 1 || groupsExcl[0].AuditID != "audit2" {
		t.Fatalf("excludeAudits failed: %+v err=%v", groupsExcl, err)
	}

	// DeleteByAudit removes only target owner+audit.
	deleted, err := store.DeleteByAudit(ctx, "owner1", "audit1")
	if err != nil || deleted != 2 {
		t.Fatalf("DeleteByAudit expected 2, got %d err=%v", deleted, err)
	}
	if _, found, _ := store.Get(ctx, "owner1", "audit1", "contract_ledger"); found {
		t.Fatal("deleted artifact still found")
	}
	if _, found, _ := store.Get(ctx, "owner2", "audit1", "contract_ledger"); !found {
		t.Fatal("other owner's artifact was unexpectedly deleted")
	}
}

func TestMemTempArtifactStorePutBatch(t *testing.T) {
	ctx := context.Background()
	store := newMemTempArtifactStore()
	base := time.Date(2026, 12, 10, 8, 0, 0, 0, time.UTC)
	now := base
	store.now = func() time.Time { return now }

	// Pre-marshaled raw bytes + intra-batch deduplication (last write wins).
	rawBytes := []byte(`{"step":2,"tag":"pre"}`)
	items := []tempArtifactWrite{
		{name: "k1", payload: M{"step": 1}},
		{name: "k2", payload: M{"v": "init"}},
		{name: "k1", payload: M{"step": 2, "tag": "pre"}, raw: rawBytes},
	}
	if err := store.PutBatch(ctx, "o1", "a1", items); err != nil {
		t.Fatalf("PutBatch failed: %v", err)
	}
	// Mutating caller raw slice must not mutate stored bytes.
	rawBytes[0] = 'X'

	got1, ok, err := store.Get(ctx, "o1", "a1", "k1")
	if err != nil || !ok || num(got1.Payload, "step", 0) != 2 || str(got1.Payload, "tag") != "pre" {
		t.Fatalf("unexpected k1 after PutBatch: ok=%v err=%v art=%+v", ok, err, got1)
	}
	if !got1.CreatedAt.Equal(base) || !got1.UpdatedAt.Equal(base) {
		t.Fatalf("unexpected timestamps on insert: %+v", got1)
	}

	// Upsert k1 and insert k3 in a second batch; k1 keeps CreatedAt and advances UpdatedAt.
	now = base.Add(time.Hour)
	if err := store.PutBatch(ctx, "o1", "a1", []tempArtifactWrite{
		{name: "k1", payload: M{"step": 3}},
		{name: "k3", payload: M{"v": "new"}},
	}); err != nil {
		t.Fatalf("second PutBatch failed: %v", err)
	}
	got1Upd, ok, err := store.Get(ctx, "o1", "a1", "k1")
	if err != nil || !ok || num(got1Upd.Payload, "step", 0) != 3 {
		t.Fatalf("unexpected updated k1: ok=%v err=%v art=%+v", ok, err, got1Upd)
	}
	if !got1Upd.CreatedAt.Equal(base) || !got1Upd.UpdatedAt.Equal(base.Add(time.Hour)) {
		t.Fatalf("upsert timestamps mismatch: created=%v updated=%v", got1Upd.CreatedAt, got1Upd.UpdatedAt)
	}
	list, err := store.ListByAudit(ctx, "o1", "a1")
	if err != nil || len(list) != 3 {
		t.Fatalf("expected 3 rows, got len=%d err=%v", len(list), err)
	}

	// Validation & canceled context.
	if err := store.PutBatch(ctx, "", "a1", []tempArtifactWrite{{name: "x", payload: M{}}}); err == nil {
		t.Fatal("expected error for empty owner")
	}
	if err := store.PutBatch(ctx, "o1", "a1", []tempArtifactWrite{{name: strings.Repeat("a", 256), payload: M{}}}); err == nil {
		t.Fatal("expected error for >255 rune name")
	}
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if err := store.PutBatch(cctx, "o1", "a1", []tempArtifactWrite{{name: "x", payload: M{}}}); err == nil {
		t.Fatal("expected error for canceled context")
	}

	// Wrapper embedding tempArtifactStore (without PutBatch) must fall back to Put.
	type putOnlyWrapper struct {
		tempArtifactStore
		puts int
	}
	w := &putOnlyWrapper{tempArtifactStore: newMemTempArtifactStore()}
	if _, ok := tempArtifactStore(w).(tempArtifactBatchStore); ok {
		t.Fatal("putOnlyWrapper must not satisfy tempArtifactBatchStore")
	}
	if _, err := putTempArtifactBatch(ctx, w, "o1", "a1", []tempArtifactWrite{
		{name: "p1", payload: M{"ok": true}},
		{name: "p2", payload: M{"ok": true}},
	}); err != nil {
		t.Fatalf("putTempArtifactBatch fallback failed: %v", err)
	}
	gotList, _ := w.ListByAudit(ctx, "o1", "a1")
	if len(gotList) != 2 {
		t.Fatalf("expected 2 fallback rows, got %d", len(gotList))
	}
}

type recordingSQLDriver struct {
	mu           sync.Mutex
	queries      []string
	existingRows [][]driver.Value
}

func (d *recordingSQLDriver) Open(string) (driver.Conn, error) { return &recordingSQLConn{drv: d}, nil }

type recordingSQLConn struct{ drv *recordingSQLDriver }

func (c *recordingSQLConn) Prepare(string) (driver.Stmt, error) { return nil, driver.ErrSkip }
func (c *recordingSQLConn) Close() error                        { return nil }
func (c *recordingSQLConn) Begin() (driver.Tx, error)           { return &recordingSQLTx{}, nil }

type recordingSQLResult int64

func (r recordingSQLResult) LastInsertId() (int64, error) { return 0, nil }
func (r recordingSQLResult) RowsAffected() (int64, error) { return int64(r), nil }

func (c *recordingSQLConn) ExecContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Result, error) {
	c.drv.mu.Lock()
	c.drv.queries = append(c.drv.queries, query)
	c.drv.mu.Unlock()
	return recordingSQLResult(1), nil
}

func (c *recordingSQLConn) QueryContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Rows, error) {
	c.drv.mu.Lock()
	c.drv.queries = append(c.drv.queries, query)
	rows := append([][]driver.Value(nil), c.drv.existingRows...)
	c.drv.mu.Unlock()
	return &recordingSQLRows{
		cols: []string{"id", "name", "created_at"},
		rows: rows,
	}, nil
}

type recordingSQLTx struct{}

func (recordingSQLTx) Commit() error   { return nil }
func (recordingSQLTx) Rollback() error { return nil }

type recordingSQLRows struct {
	cols []string
	rows [][]driver.Value
	idx  int
}

func (r *recordingSQLRows) Columns() []string { return r.cols }
func (r *recordingSQLRows) Close() error      { return nil }
func (r *recordingSQLRows) Next(dest []driver.Value) error {
	if r.idx >= len(r.rows) {
		return io.EOF
	}
	copy(dest, r.rows[r.idx])
	r.idx++
	return nil
}

func TestEntityTempArtifactStorePutBatchSQLCount(t *testing.T) {
	drv := &recordingSQLDriver{}
	drvName := fmt.Sprintf("recording_temp_batch_%d", time.Now().UnixNano())
	sql.Register(drvName, drv)
	sqlDB, err := sql.Open(drvName, "")
	if err != nil {
		t.Fatalf("sql.Open: %v", err)
	}
	defer sqlDB.Close()

	gdb, err := gorm.Open(mysql.New(mysql.Config{
		Conn:                      sqlDB,
		SkipInitializeWithVersion: true,
	}), &gorm.Config{SkipDefaultTransaction: true})
	if err != nil {
		t.Fatalf("gorm.Open: %v", err)
	}

	store := newEntityTempArtifactStore(gdb)
	ctx := context.Background()

	// Batch of 12 brand-new rows must issue exactly 2 SQL statements:
	// 1 SELECT ... WHERE name IN (...) + 1 bulk INSERT (vs 24 sequential queries).
	batch12 := make([]tempArtifactWrite, 12)
	for i := range batch12 {
		batch12[i] = tempArtifactWrite{name: fmt.Sprintf("fb_receipt:1:win:g%d", i), payload: M{"i": i}}
	}
	if err := store.PutBatch(ctx, "owner-sql", "audit-sql", batch12); err != nil {
		t.Fatalf("PutBatch 12 new rows failed: %v", err)
	}
	if len(drv.queries) != 2 {
		t.Fatalf("expected exactly 2 SQL queries (1 SELECT IN + 1 bulk INSERT) for 12 new rows, got %d: %v", len(drv.queries), drv.queries)
	}
	if !strings.Contains(strings.ToUpper(drv.queries[0]), "SELECT") || !strings.Contains(strings.ToUpper(drv.queries[0]), " IN ") {
		t.Fatalf("first query should be SELECT ... IN: %s", drv.queries[0])
	}
	if !strings.Contains(strings.ToUpper(drv.queries[1]), "INSERT") {
		t.Fatalf("second query should be bulk INSERT: %s", drv.queries[1])
	}

	// Mixed batch: 1 existing row (with 1 duplicate to clean up) + 2 new rows ->
	// 1 SELECT + 1 bulk INSERT (2 rows) + 1 UPDATE (1 row) + 1 DELETE (dup) = 4 queries.
	drv.queries = nil
	now := time.Now().UTC()
	drv.existingRows = [][]driver.Value{
		{"id-keep", "fb_hazards:pt-1", now},
		{"id-dup", "fb_hazards:pt-1", now.Add(time.Second)},
	}
	mixed := []tempArtifactWrite{
		{name: "fb_hazards:pt-1", payload: M{"hazards": M{"1": "C"}}},
		{name: "fb_receipt:2:win:g0", payload: M{"receipts": []M{}}},
		{name: "fb_result:pt-1", payload: M{"point_id": "pt-1"}},
	}
	if err := store.PutBatch(ctx, "owner-sql", "audit-sql", mixed); err != nil {
		t.Fatalf("PutBatch mixed failed: %v", err)
	}
	if len(drv.queries) != 4 {
		t.Fatalf("expected 4 SQL queries (SELECT + bulk INSERT + UPDATE + dup DELETE), got %d: %v", len(drv.queries), drv.queries)
	}
}

func makeCompletedAuditBodyForRelease() M {
	d1 := digest([]byte("point-1-strict-digest"))
	d2 := digest([]byte("point-2-strict-digest"))
	return M{
		"points": []M{
			{"id": "p1", "title": "交付完整性"},
			{"id": "p2", "title": "时间线一致性"},
		},
		"results": []M{
			{
				"point_id":      "p1",
				"verdict":       "pass",
				"strict_digest": d1,
				"citations":     []M{{"snapshot_file_id": "f1", "quote": "已完成验收"}},
			},
			{
				"point_id":      "p2",
				"verdict":       "fail",
				"strict_digest": d2,
				"citations":     []M{{"snapshot_file_id": "f2", "quote": "日期倒挂 2026-01-05"}},
			},
		},
		"coverage": M{
			"state": "complete",
			"rule_review": M{
				"state":              "complete",
				"review_unit":        "group",
				"total_groups":       10,
				"total_points":       2,
				"total_pairs":        20,
				"checked_pairs":      20,
				"synthesized_points": 2,
				"synthesis_state":    "complete",
			},
		},
		"evidence_index": M{
			"version":      1,
			"source_units": 40,
			"source_files": 4,
			"rules": []M{
				{"point_id": "p1", "checked_units": 40},
				{"point_id": "p2", "checked_units": 40},
			},
		},
	}
}

func cloneMap(m M) M {
	return unpack(pack(m))
}

func TestCanReleaseTempArtifactsAllFiveGates(t *testing.T) {
	// Baseline: all 5 gates satisfied.
	good := makeCompletedAuditBodyForRelease()
	if ok, reason := canReleaseTempArtifacts("completed", good); !ok || reason != "" {
		t.Fatalf("expected release allowed when all 5 gates hold, got ok=%v reason=%q", ok, reason)
	}

	// Persisted index_summary (pre-projection ma_audits.body) is also accepted for Gate 4.
	withIndexSummary := cloneMap(good)
	withIndexSummary["index_summary"] = withIndexSummary["evidence_index"]
	delete(withIndexSummary, "evidence_index")
	if ok, reason := canReleaseTempArtifacts("completed", withIndexSummary); !ok || reason != "" {
		t.Fatalf("expected release allowed with persisted index_summary, got ok=%v reason=%q", ok, reason)
	}

	// Gate 1: non-completed statuses MUST retain temp artifacts for resume.
	for _, status := range []string{"queued", "running", "interrupted", "failed", "partial_success", "cancelled"} {
		if ok, reason := canReleaseTempArtifacts(status, cloneMap(good)); ok || reason != "operation_not_completed" {
			t.Fatalf("Gate 1 failed for status=%q: ok=%v reason=%q", status, ok, reason)
		}
	}

	// Gate 2a: unfinished result / incomplete verdict.
	g2Incomplete := cloneMap(good)
	maps(g2Incomplete["results"])[1]["verdict"] = "incomplete"
	if ok, reason := canReleaseTempArtifacts("completed", g2Incomplete); ok || reason != "unfinished_result" {
		t.Fatalf("Gate 2a failed: ok=%v reason=%q", ok, reason)
	}

	// Gate 2b: synthesis_incomplete flag.
	g2SynthIncomplete := cloneMap(good)
	maps(g2SynthIncomplete["results"])[0]["synthesis_incomplete"] = true
	if ok, reason := canReleaseTempArtifacts("completed", g2SynthIncomplete); ok || reason != "unfinished_result" {
		t.Fatalf("Gate 2b failed: ok=%v reason=%q", ok, reason)
	}

	// Gate 2c: invalid strict_digest.
	g2BadDigest := cloneMap(good)
	maps(g2BadDigest["results"])[0]["strict_digest"] = "not-a-sha256"
	if ok, reason := canReleaseTempArtifacts("completed", g2BadDigest); ok || reason != "invalid_strict_digest" {
		t.Fatalf("Gate 2c failed: ok=%v reason=%q", ok, reason)
	}

	// Gate 2d: missing result for one point.
	g2MissingPoint := cloneMap(good)
	g2MissingPoint["results"] = maps(g2MissingPoint["results"])[:1]
	if ok, reason := canReleaseTempArtifacts("completed", g2MissingPoint); ok || reason != "unfinished_result" {
		t.Fatalf("Gate 2d failed: ok=%v reason=%q", ok, reason)
	}

	// Gate 3a: coverage.state != "complete".
	g3Cov := cloneMap(good)
	object(g3Cov["coverage"])["state"] = "incomplete"
	if ok, reason := canReleaseTempArtifacts("completed", g3Cov); ok || reason != "coverage_incomplete" {
		t.Fatalf("Gate 3a failed: ok=%v reason=%q", ok, reason)
	}

	// Gate 3b: strictComplete(rule_review) == false (checked_pairs < total_pairs).
	g3Rule := cloneMap(good)
	object(object(g3Rule["coverage"])["rule_review"])["checked_pairs"] = 19
	if ok, reason := canReleaseTempArtifacts("completed", g3Rule); ok || reason != "rule_review_incomplete" {
		t.Fatalf("Gate 3b failed: ok=%v reason=%q", ok, reason)
	}

	// Gate 4a: missing evidence_index / index_summary.
	g4NoIndex := cloneMap(good)
	delete(g4NoIndex, "evidence_index")
	if ok, reason := canReleaseTempArtifacts("completed", g4NoIndex); ok || reason != "evidence_index_missing" {
		t.Fatalf("Gate 4a failed: ok=%v reason=%q", ok, reason)
	}

	// Gate 4b: evidence_index missing a point or checked_units == 0.
	g4PartialIndex := cloneMap(good)
	maps(object(g4PartialIndex["evidence_index"])["rules"])[1]["checked_units"] = 0
	if ok, reason := canReleaseTempArtifacts("completed", g4PartialIndex); ok || reason != "evidence_index_incomplete" {
		t.Fatalf("Gate 4b failed: ok=%v reason=%q", ok, reason)
	}

	// Gate 4c: fail verdict missing citations.
	g4NoCite := cloneMap(good)
	maps(g4NoCite["results"])[1]["citations"] = []M{}
	if ok, reason := canReleaseTempArtifacts("completed", g4NoCite); ok || reason != "citations_missing" {
		t.Fatalf("Gate 4c failed: ok=%v reason=%q", ok, reason)
	}

	// Gate 5: active resume child blocks release.
	g5Child := cloneMap(good)
	g5Child["active_resume_child"] = true
	if ok, reason := canReleaseTempArtifacts("completed", g5Child); ok || reason != "active_resume_child" {
		t.Fatalf("Gate 5 failed via map flag: ok=%v reason=%q", ok, reason)
	}
	if ok, reason := canReleaseTempArtifactsWithChild("completed", cloneMap(good), true); ok || reason != "active_resume_child" {
		t.Fatalf("Gate 5 failed via explicit param: ok=%v reason=%q", ok, reason)
	}
}

func makeRealisticAuditBodyForWriteAmp() M {
	// ~2.5 MB realistic ma_audits.body representing 17 delivery files + 66p contract
	// with text_checks, table_review, facts, and initial point_batches.
	textChecks := make([]M, 1200)
	sampleText := strings.Repeat("巡检记录表项核验内容与合同条款对照说明，含日期与签署信息。", 20)
	for i := range textChecks {
		textChecks[i] = M{
			"unit":          i + 1,
			"file_id":       fmt.Sprintf("file-%02d", (i%17)+1),
			"locator_label": fmt.Sprintf("第%d页", (i%66)+1),
			"digest":        digest([]byte(fmt.Sprintf("u-%d", i))),
			"summary":       sampleText[:180],
		}
	}
	facts := make([]M, 400)
	for i := range facts {
		facts[i] = M{
			"id":    fmt.Sprintf("fact-%03d", i),
			"kind":  "date_metric",
			"value": fmt.Sprintf("2026-03-%02d / 节点-%d / 指标值=%d", (i%28)+1, i, i*17),
			"note":  sampleText[:240],
		}
	}
	return M{
		"review_version":     6,
		"file_batch_version": 1,
		"title":              "17+1 大包审核快照",
		"text_checks":        textChecks,
		"facts":              facts,
		"point_batches":      M{},
		"coverage":           M{"state": "running"},
	}
}

func makeBatchArtifactReceipt(commitIdx int) M {
	cites := make([]M, 8)
	for i := range cites {
		cites[i] = M{
			"index": i + 1,
			"quote": fmt.Sprintf("批次 %02d 第 %d 条核验引文摘录内容，包含完整上下文与签署日期。", commitIdx, i+1),
		}
	}
	return M{
		"batch_key": fmt.Sprintf("fb:%02d", commitIdx),
		"marks":     strings.Repeat("NNCSUNNG", 8),
		"reason":    fmt.Sprintf("文件批次 %02d 核验完成，发现 2 处需跨文件核对事项。", commitIdx),
		"citations": cites,
		"open_refs": []M{{"ticket": fmt.Sprintf("TK-%04d", commitIdx), "status": "claimed_done"}},
	}
}

func TestCheckpointWriteAmpReduction(t *testing.T) {
	const commits = 50
	ctx := context.Background()

	// Baseline: full ma_audits.body re-marshal per commit.
	body := makeRealisticAuditBodyForWriteAmp()
	batches := object(body["point_batches"])
	var fullWrittenBytes int64
	for i := 0; i < commits; i++ {
		batches[fmt.Sprintf("batch:%02d", i)] = makeBatchArtifactReceipt(i)
		fullWrittenBytes += int64(len(pack(body)))
	}

	// New: O(1) incremental artifact row encode per commit.
	store := newMemTempArtifactStore()
	var artifactWrittenBytes int64
	for i := 0; i < commits; i++ {
		rec := makeBatchArtifactReceipt(i)
		key := fmt.Sprintf("file_batch:%02d", i)
		if err := store.Put(ctx, "owner1", "audit1", key, rec); err != nil {
			t.Fatalf("Put failed: %v", err)
		}
		art, ok, err := store.Get(ctx, "owner1", "audit1", key)
		if err != nil || !ok {
			t.Fatalf("Get failed: ok=%v err=%v", ok, err)
		}
		artifactWrittenBytes += art.Bytes
	}

	ratio := float64(fullWrittenBytes) / float64(artifactWrittenBytes)
	t.Logf("50 commits write amplification: full_body=%d B, temp_artifact=%d B, reduction=%.1fx",
		fullWrittenBytes, artifactWrittenBytes, ratio)
	if ratio < 10.0 {
		t.Fatalf("expected >= 10x write-byte reduction, got %.2fx (full=%d, temp=%d)",
			ratio, fullWrittenBytes, artifactWrittenBytes)
	}
}

func BenchmarkCheckpointWriteAmp(b *testing.B) {
	const commits = 50
	receipts := make([]M, commits)
	for i := 0; i < commits; i++ {
		receipts[i] = makeBatchArtifactReceipt(i)
	}

	b.Run("FullBodyRewrite_50Commits", func(b *testing.B) {
		var totalWritten int64
		b.ResetTimer()
		for n := 0; n < b.N; n++ {
			body := makeRealisticAuditBodyForWriteAmp()
			batches := object(body["point_batches"])
			var iterBytes int64
			for i := 0; i < commits; i++ {
				batches[fmt.Sprintf("batch:%02d", i)] = receipts[i]
				iterBytes += int64(len(pack(body)))
			}
			totalWritten += iterBytes
		}
		b.StopTimer()
		bytesPerOp := totalWritten / int64(max(1, b.N))
		b.SetBytes(bytesPerOp)
		b.ReportMetric(float64(bytesPerOp), "written-B/op")
	})

	b.Run("TempArtifactRowUpsert_50Commits", func(b *testing.B) {
		ctx := context.Background()
		var totalWritten int64
		b.ResetTimer()
		for n := 0; n < b.N; n++ {
			store := newMemTempArtifactStore()
			for i := 0; i < commits; i++ {
				key := fmt.Sprintf("file_batch:%02d", i)
				if err := store.Put(ctx, "owner1", "audit1", key, receipts[i]); err != nil {
					b.Fatal(err)
				}
			}
			stats, err := store.StatsByOwner(ctx, "owner1")
			if err != nil {
				b.Fatal(err)
			}
			totalWritten += stats.TotalBytes
		}
		b.StopTimer()
		bytesPerOp := totalWritten / int64(max(1, b.N))
		b.SetBytes(bytesPerOp)
		b.ReportMetric(float64(bytesPerOp), "written-B/op")
	})
}
