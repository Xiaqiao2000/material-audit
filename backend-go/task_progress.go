package main

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
)

// Parallel checks share one set of counters for the lifetime of a claimed job.
// No prompts, document contents, addresses or model credentials are retained.
type modelActivityKey struct{}
type modelActivity struct {
	capture                   bool
	issues                    []M
	omitted                   int
	mu                        sync.Mutex
	waiting, running, retries int
	since, updated            time.Time
}

func (a *modelActivity) change(waiting, running, retries int) {
	if a == nil {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.running == 0 && running > 0 {
		a.since = time.Now().UTC()
	}
	a.waiting += waiting
	a.running += running
	a.retries += retries
	a.updated = time.Now().UTC()
}

func (s *Server) addActivity(id string, b M, live bool) {
	if value, ok := s.modelActivity.Load(id); ok {
		a := value.(*modelActivity)
		a.mu.Lock()
		defer a.mu.Unlock()
		if !live {
			a.copyIssues(b)
		}
		if a.retries > 0 {
			b["model_retries"] = a.retries
		}
		if live && !a.updated.IsZero() {
			b["model_updated_at"] = a.updated
			b["model_waiting"] = a.waiting
			b["model_running"] = a.running
			if a.running > 0 {
				b["model_since"] = a.since
			}
		}
	}
}

// Shared by individual progress responses and the current user's task drawer.
func (s *Server) taskProgress(op Operation) M {
	b := unpack(op.Body)
	out := pick(b, "stage", "percent", "done_points", "total_points", "done", "total", "model_retries", "retry_page", "elapsed_ms", "finished_at")
	for key, value := range out {
		if value == nil {
			delete(out, key)
		}
	}
	merge(out, M{"id": op.ID, "type": op.Type, "status": op.Status, "created_at": op.CreatedAt, "updated_at": op.UpdatedAt})
	if op.Status == "running" {
		s.addActivity(op.ID, out, true)
		if p, ok := s.parseProgress.Load(op.ID); ok {
			out["parse_progress"] = p
		}
	}
	if active(op.Status) {
		out["server_time"] = time.Now().UTC()
	}
	addAuditProgress(out, op, b)
	return out
}

// Only fetch counters. In particular, the operation body can include entire
// reports and frozen prompts. A personal workspace may have legacy actorless rows.
const taskProjection = `id,type,title,status,created_at,updated_at,audit_id,
	CASE WHEN type='doc_review' AND EXISTS (
		SELECT 1 FROM ma_entities doc WHERE doc.id=ma_operations.parent_id
		AND doc.owner_id=ma_operations.owner_id AND doc.kind='dc_document'
	) THEN parent_id ELSE '' END AS parent_id,
	JSON_OBJECT('stage',body->'$.stage','percent',body->'$.percent','checkbox_state',body->'$.checkbox_state',
    'table_state',body->'$.table_state','table_total',body->'$.table_total','table_done',body->'$.table_done',
	'strict_full_text',body->'$.strict_full_text','synthesis_state',body->'$.synthesis_state',
    'review_unit',body->'$.review_unit','total_groups',body->'$.total_groups','checked_pairs',body->'$.checked_pairs','local_units',body->'$.local_units','local_pairs',body->'$.local_pairs','ai_pairs',body->'$.ai_pairs','total_pairs',body->'$.total_pairs','synthesized_points',body->'$.synthesized_points',
    'synthesis_steps_done',body->'$.synthesis_steps_done','synthesis_steps_total',body->'$.synthesis_steps_total','synthesis_planned_points',body->'$.synthesis_planned_points','shared_evidence',body->'$.shared_evidence',
    'file_batches_done',body->'$.file_batches_done','file_batches_total',body->'$.file_batches_total','cross_material_state',body->'$.cross_material_state',
    'fast_full_text',body->'$.fast_full_text','reconcile_disagreements',body->'$.reconcile_disagreements','checked_batches',body->'$.checked_batches','coverage_state',body->'$.coverage_state','rule_review_state',body->'$.rule_review_state','resume_full_text',body->'$.resume_full_text',
	'total_segments',body->'$.total_segments','reviewed_segments',body->'$.reviewed_segments',
	'total_files',body->'$.total_files','reviewed_files',body->'$.reviewed_files',
	'done_points',body->'$.done_points','total_points',body->'$.total_points',
	'done',body->'$.done','total',body->'$.total','model_retries',body->'$.model_retries',
	'retry_page',body->'$.retry_page','elapsed_ms',body->'$.elapsed_ms','finished_at',body->'$.finished_at') AS body`

func (s *Server) aiTasks(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	owner, actor := s.workspaceID(c), who(c).ID
	items := []M{}
	seen := map[string]bool{}
	for _, recent := range []bool{false, true} {
		if recent && c.Query("recent") != "1" {
			break
		}
		q := s.db.Select(taskProjection).Where("owner_id=? AND deleted_at IS NULL AND type IN ?", owner,
			[]string{"upload", "reparse", contractRuleJob, "doc_review", "audit", "reaudit", "retry"}).
			Where("(body->>'$.actor.id'=? OR (owner_id=? AND COALESCE(body->>'$.actor.id','')=''))", actor, actor)
		if recent {
			q = q.Where("status NOT IN ('queued','running')").Order("created_at DESC,id DESC").Limit(12)
		} else {
			q = q.Where("status IN ('queued','running')").Order("created_at,id")
		}
		var ops []Operation
		check(q.Find(&ops))
		for _, op := range ops {
			// A running task can finish between the active and recent queries.
			if seen[op.ID] {
				continue
			}
			seen[op.ID] = true
			task := s.taskProgress(op)
			task["title"] = op.Title
			if op.Type == "doc_review" && op.ParentID != "" {
				task["document_id"] = op.ParentID
			} else if op.AuditID != "" {
				task["audit_id"] = op.AuditID
			}
			items = append(items, task)
		}
	}
	ok(c, M{"items": items})
}

// Old percentages measured completed requests only. Do not present them as
// a verified full-text percentage, including in task history and records.
func addAuditProgress(out M, op Operation, b M) {
	selections := str(b, "checkbox_state")
	if selections != "" {
		out["checkbox_state"] = selections
		if selections != "complete" && num(out, "percent", 0) >= 100 {
			out["percent"] = 99
		}
	}
	if str(b, "table_state") != "" {
		merge(out, pick(b, "table_state", "table_total", "table_done"))
		if tableGap(b) && !active(op.Status) {
			out["table_state"] = "pending"
		}
	}
	if tableGap(b) && num(out, "percent", 0) >= 100 {
		out["percent"] = 99
	}
	if !has([]string{"audit", "retry", "reaudit"}, op.Type) {
		return
	}
	if selections == "" {
		selections = "legacy"
		out["checkbox_state"] = selections
	}
	for _, k := range []string{"total_segments", "reviewed_segments", "total_files", "reviewed_files", "local_units", "resume_full_text", "reconcile_disagreements", "fast_full_text", "checked_batches", "file_batches_done", "file_batches_total", "cross_material_state", "cross_material"} {
		if b[k] != nil {
			out[k] = b[k]
		}
	}
	if str(out, "cross_material_state") == "running" && !active(op.Status) {
		out["cross_material_state"] = "incomplete"
	}
	state := str(b, "coverage_state")
	if state == "" {
		state = "legacy"
		delete(out, "percent")
	} else if state == "running" && !active(op.Status) {
		state = "incomplete"
	} else if state == "complete" && (selections != "complete" || tableGap(b) && !active(op.Status)) {
		// Old file counts did not check form state. Keep the original
		// operation frozen, but don't present its counts as full coverage.
		state = "incomplete"
		delete(out, "reviewed_files")
		delete(out, "total_files")
	}
	review := str(b, "rule_review_state")
	if review == "" {
		review = "legacy"
		delete(out, "percent")
	} else if review == "running" && !active(op.Status) {
		review = "incomplete"
	}
	out["rule_review_state"] = review
	out["coverage_state"] = state
	if flag(b, "fast_full_text") {
		out["rule_review_state"] = "screening"
		delete(out, "percent")
		return
	}
	strictGap := false
	if flag(b, "strict_full_text") {
		out["strict_full_text"] = true
	}
	if flag(b, "strict_full_text") || str(b, "synthesis_state") != "" || str(b, "review_unit") != "" {
		copyStrictProgress(out, b)
		strictGap = !strictComplete(b)
	}
	if str(out, "cross_material_state") == "running" && !active(op.Status) {
		out["cross_material_state"] = "incomplete"
	}
	crossGap := false
	if cm := str(out, "cross_material_state"); cm != "" && cm != "complete" && cm != "not_applicable" {
		crossGap = true
	}
	if num(out, "percent", 0) >= 100 && (selections != "complete" || tableGap(b) || strictGap || crossGap || state != "complete" || review != "complete" || op.Status != "completed") {
		out["percent"] = 99
	}
}

// Retain only abnormal attempts for authorised detail views. The complete history,
// including successful calls, stays in the server log, never the task drawer.
const maxModelIssues = 60

func (a *modelActivity) recordIssue(ctx context.Context, fields M) {
	if a == nil || !a.capture {
		return
	}
	t := traceOf(ctx)
	issue := pick(fields, "attempt", "phase", "reason", "message", "next", "duration_ms", "timeout_sec", "status", "delay_ms", "first_byte_ms", "retries_left", "stream", "json_mode", "request_bytes", "max_tokens")
	stage := t.stage
	if stage == "" {
		stage = str(fields, "stage")
	}
	if internalCode.MatchString(stage) {
		issue["stage"] = stage
	}
	for _, key := range []string{"http_error_category", "rejected_param", "validation_code", "retry_of_reason", "retry_of_code"} {
		if val := str(fields, key); internalCode.MatchString(val) {
			issue[key] = val
		}
	}
	issue["group"], issue["groups"], issue["part"] = t.group, t.groups, t.part
	if loc := t.table; loc.index > 0 && loc.batch > 0 {
		issue["message"] = fmt.Sprintf("第 %d 张表，第 %d/%d 批（第 %d 至 %d 行），%s", loc.index, loc.batch, loc.batches, loc.rowStart, loc.rowEnd, str(fields, "message"))
	}
	issue["at"] = time.Now().UTC()
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.issues) == maxModelIssues {
		a.omitted++
		a.issues = a.issues[1:]
	}
	a.issues = append(a.issues, issue)
}

func (a *modelActivity) copyIssues(b M) {
	if len(a.issues) > 0 {
		b["model_issues"] = append([]M(nil), a.issues...)
		b["model_issues_omitted"] = a.omitted
	}
}
