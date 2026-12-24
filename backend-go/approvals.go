package main

import (
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func approvalRow(d *gorm.DB, shared bool, id string, lock bool) Entity {
	q := sameApprovalMode(d, shared).Where("kind='approval' AND id=?", id)
	if lock {
		q = q.Clauses(clause.Locking{Strength: "UPDATE"})
	}
	var e Entity
	check(q.Take(&e))
	if e.ID != id {
		absent()
	}
	return e
}

// Older returns and withdrawals only stored the link on the newer approval.
// Preserve the original decision while closing the route to a second successor.
func approvalSuccessor(d *gorm.DB, e Entity, body M) string {
	if next := str(body, "next_id"); next != "" {
		return next
	}
	if !has([]string{"returned", "withdrawn"}, str(body, "status")) {
		return ""
	}
	var next Entity
	check(d.Select("id").Where("kind='approval' AND owner_id=? AND parent_id=? AND body->>'$.previous_id'=?", e.OwnerID, e.ParentID, e.ID).Order("created_at DESC,id DESC").Limit(1).Find(&next))
	return next.ID
}

func latestApproval(d *gorm.DB, owner, opID string) Entity {
	var e Entity
	check(d.Where("owner_id=? AND kind='approval' AND body->>'$.operation_id'=?", owner, opID).Order("created_at DESC,id DESC").Limit(1).Find(&e))
	return e
}

// A shared report can be visible without granting access to its approval.
// A later withdrawal must not mask another open approval for the same report.
type approvalRetention struct {
	submitted, unsettled bool
}

func (r approvalRetention) withApproval(status string) approvalRetention {
	r.submitted = true
	switch status {
	case "approved", "approved_with_exception", "returned", "withdrawn", "superseded":
	default:
		// Includes old pending_review, incomplete and future unknown states.
		r.unsettled = true
	}
	return r
}

func (r approvalRetention) blockReason(kind, status string, purge bool) string {
	if active(status) {
		return "任务尚未结束"
	}
	if r.submitted && (purge || kind == "doc_review") {
		return "已送审的记录须保留审批历史"
	}
	if r.unsettled {
		return "报告正在送审或审批状态尚未确认，暂不能删除"
	}
	if kind != "doc_review" && (!has([]string{"audit", "reaudit", "retry"}, kind) ||
		!has([]string{"completed", "partial_success", "failed", "cancelled", "interrupted"}, status)) {
		return "报告状态尚未确认，暂不能删除"
	}
	return ""
}

func (r approvalRetention) markRecord(row M) {
	row["has_approval"] = r.submitted
	if str(row, "audit_id") == "" {
		return
	}
	reason := r.blockReason(str(row, "type"), str(row, "status"), false)
	if deleted, _ := row["deleted_at"].(*time.Time); deleted != nil {
		reason = "报告已移入回收站"
	}
	row["can_delete"], row["delete_block_reason"] = reason == "", reason
}

// Only read the links and status, once per page. Match both stable references
// so a historical row missing one of them still protects the original.
func approvalRetentions(d *gorm.DB, owner string, rows []M) map[string]approvalRetention {
	result := map[string]approvalRetention{}
	sources := map[string]string{}
	var ids, refs []string
	for _, row := range rows {
		id, ref := str(row, "id"), str(row, "audit_id")
		if str(row, "type") == "doc_review" {
			ref = id
		}
		if ref != "" && id != "" {
			result[id] = approvalRetention{}
			sources[ref] = id
			ids, refs = append(ids, id), append(refs, ref)
		}
	}
	if len(ids) == 0 {
		return result
	}
	var links []struct{ OperationID, SourceID, Status string }
	check(d.Model(&Entity{}).
		Select("body->>'$.operation_id' AS operation_id, body->>'$.source_id' AS source_id, body->>'$.status' AS status").
		Where("owner_id=? AND kind='approval' AND (body->>'$.operation_id' IN ? OR body->>'$.source_id' IN ?)", owner, ids, refs).
		Scan(&links))
	for _, link := range links {
		for _, id := range []string{link.OperationID, sources[link.SourceID]} {
			if r, ok := result[id]; ok {
				result[id] = r.withApproval(link.Status)
			}
		}
	}
	return result
}

func markSubmittedRecords(d *gorm.DB, owner string, rows []M) {
	guards := approvalRetentions(d, owner, rows)
	for _, row := range rows {
		if r, ok := guards[str(row, "id")]; ok {
			r.markRecord(row)
		}
	}
}

func approvalSourceOperation(d *gorm.DB, owner, kind, id string) (Audit, Operation) {
	if kind == "audit" {
		return auditRow(d, owner, id)
	}
	if kind != "document" {
		absent()
	}
	op := operation(d, owner, id)
	if op.Type != "doc_review" {
		absent()
	}
	return Audit{}, op
}

func crossMaterialIncompleteState(state string) bool {
	return state != "" && state != "complete" && state != "not_applicable"
}

func auditBlockingIncomplete(b M) bool {
	if b == nil {
		return false
	}
	if flag(b, "synthesis_incomplete") || flag(object(b["summary"]), "synthesis_incomplete") {
		return true
	}
	if crossMaterialIncompleteState(str(b, "cross_material_state")) {
		return true
	}
	if cm := object(b["cross_material"]); cm != nil && crossMaterialIncompleteState(str(cm, "state")) {
		return true
	}
	if cov := object(b["coverage"]); cov != nil {
		if crossMaterialIncompleteState(str(cov, "cross_material_state")) {
			return true
		}
		if cm := object(cov["cross_material"]); cm != nil && crossMaterialIncompleteState(str(cm, "state")) {
			return true
		}
	}
	for _, r := range maps(b["results"]) {
		if flag(r, "synthesis_incomplete") {
			return true
		}
	}
	return false
}

func submittable(op Operation) bool {
	b := unpack(op.Body)
	if tableGap(b) || auditBlockingIncomplete(b) {
		return false
	}
	// A readable report with a checkbox warning remains eligible for explicit
	// manager review. Missing original text or group receipts cannot be waived.
	if str(b, "review_unit") == "group" && (num(b, "total_segments", 0) <= 0 || num(b, "reviewed_segments", 0) != num(b, "total_segments", 0) || str(b, "rule_review_state") != "complete" || !strictComplete(b)) {
		return false
	}
	return op.DeletedAt == nil && has([]string{"completed", "partial_success"}, op.Status) &&
		(str(b, "review_unit") == "" && str(b, "synthesis_state") == "" || strictComplete(b)) &&
		!flag(b, "reading_failed") && !flag(b, "reconcile_disagreements") && !flag(b, "fast_full_text") && !flag(b, "strict_full_text")
}

func submissionActor(d *gorm.DB, op Operation) M {
	actor := object(unpack(op.Body)["actor"])
	if actorID(actor) == "" && op.OwnerID != sharedWorkspaceID {
		var u User
		check(d.First(&u, "id=?", op.OwnerID))
		return actorSnapshot(u)
	}
	return actor
}

func validSupplement(old Entity, prior M, owner, project, submitter string) bool {
	return old.OwnerID == owner && old.ParentID == project && actorID(prior["submitter"]) == submitter &&
		str(prior, "source_kind") == "audit" && has([]string{"returned", "withdrawn"}, str(prior, "status"))
}

func (s *Server) canSubmitSupplement(d *gorm.DB, id, owner, project, user string) bool {
	var prev Entity
	check(sameApprovalMode(d, s.sharedWorkspace).Where("kind='approval' AND id=?", id).Limit(1).Find(&prev))
	if prev.ID != id {
		return false
	}
	prior := unpack(prev.Body)
	return validSupplement(prev, prior, owner, project, user) && approvalSuccessor(d, prev, prior) == "" && !pendingReplacement(d, prev)
}

func (s *Server) createApproval(d *gorm.DB, p Entity, kind string, a Audit, op Operation, previous string) Entity {
	if !flag(unpack(p.Body), "formal") {
		invalid("请选择已登记的正式项目")
	}
	if !submittable(op) {
		conflict("审核任务尚无可送审报告")
	}
	meta := unpack(op.Body)
	actor := submissionActor(d, op)
	if actorID(actor) == "" {
		conflict("报告缺少可核验的提交人")
	}
	source := op.ID
	stage := "standard"
	supplement := ""
	var files, items []M
	if kind == "audit" {
		source = a.ID
		b := fullApprovalAudit(d, op.OwnerID, a)
		if tableGap(b) || hasContinuation(d, op) || auditBlockingIncomplete(b) {
			conflict("请打开当前报告并完成待核表格、跨材料核验及综合判断后再送审")
		}
		supplement = str(b, "supersedes_id")
		if v := str(b, "review_stage"); v != "" {
			stage = v
		}
		files, items = batchApprovalSnapshot(b)
	} else {
		files, items = documentApprovalSnapshot(meta)
	}
	if len(items) == 0 {
		conflict("缺少可送审的审核结果")
	}
	old := latestApproval(d, op.OwnerID, op.ID)
	// A self-check keeps its return link even if a client omits it on POST.
	// Once submitted, a withdrawal or return belongs to this report's own chain.
	if old.ID == "" && supplement != "" {
		if previous != "" && previous != supplement {
			conflict("补件报告不能改关联其他审批")
		}
		previous = supplement
	}
	if old.ID != "" {
		switch str(unpack(old.Body), "status") {
		case "withdrawn", "returned":
			if previous != "" && previous != old.ID {
				conflict("重送时请关联该报告最近一次审批")
			}
			previous = old.ID
		default:
			conflict("该报告版本已经送审")
		}
	}
	var prev Entity
	if previous != "" {
		prev = approvalRow(d, s.sharedWorkspace, previous, true)
		prior := unpack(prev.Body)
		if old.ID == "" && supplement != "" && !validSupplement(prev, prior, op.OwnerID, p.ID, actorID(actor)) {
			conflict("原审批已不符合补件条件")
		}
		if prev.ParentID != p.ID || prev.OwnerID != op.OwnerID || actorID(prior["submitter"]) != actorID(actor) || str(prior, "source_kind") != kind {
			conflict("前次审批的项目、来源或提交人不一致")
		}
		if pendingReplacement(d, prev) && str(meta, "replaces_approval_id") != prev.ID {
			conflict("新版审核正在处理中")
		}
		if str(prior, "status") == "superseded" || approvalSuccessor(d, prev, prior) != "" {
			conflict("前次审批已被其他版本替代")
		}
	}
	body := M{"project_id": p.ID, "project_name": p.Name, "title": op.Title, "source_kind": kind, "source_id": source, "operation_id": op.ID, "scope_stage": stage, "status": "pending_assignment", "version": 1, "submitter": actor, "items": items, "files": files, "decisions": M{}, "prior_exceptions": M{}, "previous_id": previous}
	if prev.ID != "" && op.Type == "retry" && a.ParentID == str(unpack(prev.Body), "source_id") {
		prior := unpack(prev.Body)
		if approvalOpen(prior) {
			body["decisions"] = carryRetryDecisions(prior, items, maps(unpack(a.Body)["points"]))
		}
	}
	if kind == "document" {
		body["report"] = meta["report"]
		body["document_id"] = meta["document_id"]
	}
	s.routeApproval(d, unpack(p.Body), body)
	addApprovalEvent(body, "submit", actor, "", nil)
	e := createEntity(d, op.OwnerID, "approval", p.ID, op.Title, body)
	if prev.ID != "" {
		prior := unpack(prev.Body)
		if approvalOpen(prior) || has([]string{"returned", "withdrawn"}, str(prior, "status")) {
			if approvalOpen(prior) {
				prior["status"] = "superseded"
			}
			prior["next_id"] = e.ID
			addApprovalEvent(prior, "superseded", actor, "由新版本替代", M{"next_id": e.ID})
			saveApproval(d, &prev, prior)
		}
	}
	return e
}

func (s *Server) approvalSource(c *gin.Context) {
	o, kind, id := s.workspaceID(c), c.Param("kind"), c.Param("id")
	user := who(c)
	if c.Request.Method == "POST" {
		m := read(c)
		var created Entity
		tx(s.db, o, func(d *gorm.DB) {
			p := approvalProject(d, s.sharedWorkspace, required(m, "project_id"), true)
			a, op := approvalSourceOperation(d, o, kind, id)
			c.Set("operation_id", op.ID)
			if actorID(submissionActor(d, op)) != user.ID {
				reject(403, "forbidden", "仅报告提交人可送审")
			}
			created = s.createApproval(d, p, kind, a, op, centerText(m, "supersedes_id", 32))
		})
		ok(c, s.approvalView(s.db, created, user, true))
		return
	}
	a, op := approvalSourceOperation(s.db, o, kind, id)
	if op.DeletedAt != nil {
		absent()
	}
	old := latestApproval(s.db, o, op.ID)
	project := str(unpack(op.Body), "project_id")
	res := M{"approval": nil, "can_submit": submittable(op) && actorID(submissionActor(s.db, op)) == user.ID}
	if kind == "audit" {
		b := unpack(a.Body)
		project = str(b, "project_id")
		if flag(res, "can_submit") && (tableGap(b) || hasContinuation(s.db, op) || auditBlockingIncomplete(b)) {
			res["can_submit"] = false
		}
		if id := str(b, "supersedes_id"); id != "" && old.ID == "" && flag(res, "can_submit") {
			res["supersedes_id"] = id
			res["can_submit"] = s.canSubmitSupplement(s.db, id, o, project, user.ID)
		}
	}
	res["project_id"] = project
	if old.ID != "" {
		res["has_approval"] = true
		res["project_id"] = old.ParentID
		b := s.approvalView(s.db, old, user, true)
		if b != nil {
			res["approval"] = b
		}
		res["can_submit"] = b != nil && flag(b, "can_resubmit")
	}
	ok(c, res)
}

func approvalParticipant(b M, user User) bool {
	if actorID(b["submitter"]) == user.ID {
		return true
	}
	if user.Role != "manager" {
		return false
	}
	if str(b, "assignee_id") == user.ID {
		return true
	}
	for _, ev := range maps(b["history"]) {
		if has([]string{"draft", "approve", "return", "request_review"}, str(ev, "action")) && actorID(ev["actor"]) == user.ID {
			return true
		}
	}
	return false
}

func approvalExceptions(d *gorm.DB, project string, openOnly bool) []Entity {
	q := d.Where("parent_id=? AND kind='approval_exception'", project)
	if openOnly {
		q = q.Where("body->>'$.status'='open'")
	}
	// Writers serialize on the project row before taking a consistent read.
	var ex []Entity
	check(q.Order("created_at,id").Find(&ex))
	return ex
}

func (s *Server) projectExceptions(c *gin.Context) {
	p := approvalProject(s.db, s.sharedWorkspace, c.Param("id"), false)
	b := unpack(p.Body)
	if !flag(b, "formal") {
		absent()
	}
	u := who(c)
	manager := u.Role == "manager" && str(b, "manager_id") == u.ID
	if !manager && u.Role != "admin" {
		var count int64
		check(s.db.Model(&Entity{}).Where("kind='approval' AND parent_id=? AND body->>'$.submitter.id'=?", p.ID, u.ID).Count(&count))
		if count == 0 {
			reject(403, "forbidden", "仅项目审批参与人可查看项目例外")
		}
	}
	out := []M{}
	for _, e := range approvalExceptions(s.db, p.ID, false) {
		row := view(e)
		if manager || str(row, "submitter_id") == u.ID {
			out = append(out, row)
		} else if u.Role == "admin" {
			out = append(out, pick(row, "id", "project_id", "approval_id", "status", "stage", "due"))
		}
	}
	ok(c, M{"items": out})
}

func (s *Server) approvalView(d *gorm.DB, e Entity, u User, details bool) M {
	b := view(e)
	if approvalOpen(b) {
		s.routeApproval(d, unpack(approvalProject(d, s.sharedWorkspace, e.ParentID, false).Body), b)
	}
	reader := approvalParticipant(b, u)
	if !reader && u.Role != "admin" {
		return nil
	}
	out := pick(b, strings.Fields("id project_id project_name title source_kind source_id scope_stage status version submitter assignee_id assignee_name previous_id next_id created_at updated_at first_manager_id self_approved")...)
	out["can_decide"] = reader && u.Role == "manager" && approvalOpen(b) && str(b, "assignee_id") == u.ID
	out["can_withdraw"] = actorID(b["submitter"]) == u.ID && has([]string{"pending_approval", "pending_assignment"}, str(b, "status"))
	if details && reader {
		if next := approvalSuccessor(d, e, b); next != "" {
			out["next_id"] = next
		}
	}
	out["can_resubmit"] = str(out, "next_id") == "" && actorID(b["submitter"]) == u.ID && has([]string{"returned", "withdrawn"}, str(b, "status"))
	if details && flag(out, "can_resubmit") && pendingReplacement(d, e) {
		out["can_resubmit"] = false
		out["replacement_pending"] = true
	}
	out["can_view_evidence"] = reader
	if !reader || !details {
		return out
	}
	if str(b, "source_kind") == "document" && actorID(b["submitter"]) == u.ID {
		out["document_id"] = b["document_id"]
		if str(out, "document_id") == "" {
			var source struct{ DocumentID string }
			check(d.Model(&Operation{}).Select("body->>'$.document_id' AS document_id").Where("id=? AND owner_id=? AND type='doc_review'", str(b, "source_id"), e.OwnerID).Scan(&source))
			out["document_id"] = source.DocumentID
		}
	}
	merge(out, pick(b, "items", "files", "decisions", "prior_exceptions", "history", "report", "note", "exceptions"))
	// Earlier approval snapshots predate is_archive. Derive it on read only.
	for _, file := range maps(out["files"]) {
		if zipName(str(file, "name")) {
			file["is_archive"] = true
		}
	}
	if approvalOpen(b) {
		ex := []M{}
		open := approvalExceptions(d, e.ParentID, true)
		if flag(out, "can_decide") {
			out["ledger_revision"] = ledgerRevision(open)
		}
		for _, v := range open {
			// The assigned manager needs all outstanding project decisions.
			// Submitters see their own case history only.
			row := view(v)
			if flag(out, "can_decide") || str(row, "submitter_id") == u.ID {
				ex = append(ex, row)
			}
		}
		out["exceptions"] = ex
	}
	return out
}

func (s *Server) approvalList(c *gin.Context) {
	var rows []Entity
	u := who(c)
	q := sameApprovalMode(s.db, s.sharedWorkspace).Where("kind='approval'")
	if u.Role == "user" {
		q = q.Where("body->>'$.submitter.id'=?", u.ID)
	}
	// Queue rows need routing and actor history, not report bodies or evidence.
	check(q.Select("id,owner_id,parent_id,created_at,updated_at,JSON_REMOVE(body,'$.items','$.files','$.report','$.decisions','$.prior_exceptions','$.exceptions') AS body").Order("updated_at DESC,id").Find(&rows))
	out := []M{}
	next := map[string]string{}
	for _, e := range rows {
		if v := s.approvalView(s.db, e, u, false); v != nil {
			out = append(out, v)
			if id := str(v, "previous_id"); id != "" && next[id] == "" {
				next[id] = e.ID
			}
		}
	}
	for _, v := range out {
		if id := next[str(v, "id")]; id != "" && flag(v, "can_resubmit") {
			v["next_id"] = id
			v["can_resubmit"] = false
		}
	}
	ok(c, M{"items": out})
}
func (s *Server) approvalGet(c *gin.Context) {
	e := approvalRow(s.db, s.sharedWorkspace, c.Param("id"), false)
	v := s.approvalView(s.db, e, who(c), true)
	if v == nil {
		absent()
	}
	ok(c, v)
}
func (s *Server) approvalFile(c *gin.Context) {
	e := approvalRow(s.db, s.sharedWorkspace, c.Param("id"), false)
	b := unpack(e.Body)
	s.routeApproval(s.db, unpack(approvalProject(s.db, s.sharedWorkspace, e.ParentID, false).Body), b)
	if !approvalParticipant(b, who(c)) {
		absent()
	}
	f := byID(maps(b["files"]))[c.Param("file")]
	if f == nil {
		absent()
	}
	if strings.HasSuffix(c.FullPath(), "/text") {
		ok(c, segmentPage(c, s.db, e.OwnerID, str(f, "parse_version_id")))
		return
	}
	s.download(c, e.OwnerID, str(f, "name"), str(f, "sha256"))
}
