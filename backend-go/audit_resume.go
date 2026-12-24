package main

import "gorm.io/gorm"

func attemptRoot(op Operation) string {
	if root := str(unpack(op.Body), "resume_root_id"); root != "" {
		return root
	}
	return op.AuditID
}

// Use the whole surviving chain, not only the direct child. Purging an
// intermediate retry must never reopen an older, superseded draft.
func attemptsQuery(d *gorm.DB, op Operation) *gorm.DB {
	root := attemptRoot(op)
	return d.Model(&Operation{}).Where("owner_id=? AND (audit_id=? OR (type='retry' AND body->>'$.resume_root_id'=?))", op.OwnerID, root, root).
		Order("CAST(COALESCE(body->>'$.resume_attempt','1') AS UNSIGNED) DESC, created_at DESC, id DESC")
}

func hasContinuation(d *gorm.DB, op Operation) bool {
	if op.AuditID == "" {
		return false
	}
	var current Operation
	check(attemptsQuery(d, op).Select("audit_id").Limit(1).Find(&current))
	return current.AuditID != "" && current.AuditID != op.AuditID
}

// Retain the original report and operation. Only the retry carries these
// fields. Older, explicit partial reruns keep independent version counters.
func nextAttempt(op Operation) M {
	meta := unpack(op.Body)
	return M{"resume_root_id": attemptRoot(op), "resume_attempt": num(meta, "resume_attempt", 1) + 1,
		"results_version": num(meta, "results_version", 0) + 1}
}

func resumableDraft(b M, status string) bool {
	if !indexedReview(b) || flag(b, "strict_full_text") || flag(b, "fast_full_text") || flag(b, "reconcile_disagreements") ||
		len(maps(b["points"])) == 0 || !has([]string{"interrupted", "cancelled", "failed", "partial_success"}, status) {
		return false
	}
	// A stop between the last durable receipt and finishAudit leaves a
	// fully checked but non-submittable report. Revalidate and finish it.
	if status == "interrupted" || status == "cancelled" {
		return true
	}
	c := object(b["coverage"])
	return tableGap(b) || num(c, "total_segments", 0) == 0 || num(c, "reviewed_segments", 0) != num(c, "total_segments", 0) ||
		!strictComplete(object(c["rule_review"])) || retryHasOutstandingPoints(b)
}

func resumeBlocker(op Operation, b M, old Entity, newer bool) string {
	switch {
	case op.DeletedAt != nil || !resumableDraft(b, op.Status):
		return "当前报告没有可继续的审核缺口"
	case old.ID != "":
		return "已送审的报告保留原审批记录，请另建复审"
	case newer:
		return "已有新的审核尝试，请打开最新记录"
	}
	return ""
}

func attemptSummary(op Operation) M {
	meta := unpack(op.Body)
	row := pick(meta, "remaining_points", "pending_tables", "error_message", "finished_at")
	if !active(op.Status) && row["finished_at"] == nil {
		row["finished_at"] = op.UpdatedAt
	}
	return merge(row, M{"audit_id": op.AuditID, "operation_id": op.ID, "status": op.Status, "created_at": op.CreatedAt, "is_deleted": op.DeletedAt != nil})
}

// Read only operation metadata for the history, in the same consistent
// snapshot as the selected audit. Never project a child's results onto it.
func (s *Server) resumeDetails(d *gorm.DB, a Audit, op Operation, b M, user User) M {
	if !indexedReview(b) {
		return nil
	}
	root := attemptRoot(op)
	out := M{"can_resume_in_place": false}
	draft := resumableDraft(b, op.Status)
	if !draft && root == a.ID {
		return out
	}
	var ops []Operation
	check(attemptsQuery(d, op).Find(&ops))
	if len(ops) == 0 {
		return out
	}
	attempts := make([]M, len(ops))
	for i, item := range ops {
		attempts[len(ops)-1-i] = attemptSummary(item)
	}
	merge(out, M{"resume_attempts": attempts, "resume_root_id": root, "current_attempt_id": ops[0].AuditID})
	if op.DeletedAt != nil || !draft {
		return out
	}
	if actorID(submissionActor(d, op)) != user.ID {
		out["resume_block_reason"] = "仅原提交人可继续审核"
		return out
	}
	if reason := resumeBlocker(op, b, latestApproval(d, a.OwnerID, op.ID), ops[0].AuditID != a.ID); reason != "" {
		out["resume_block_reason"] = reason
		return out
	}
	if id := str(b, "project_id"); id != "" {
		var p Entity
		check(sameApprovalMode(d, s.sharedWorkspace).Where("kind='dc_project' AND id=?", id).Limit(1).Find(&p))
		if p.ID != id || !flag(unpack(p.Body), "formal") {
			out["resume_block_reason"] = "原正式项目不可用"
			return out
		}
	}
	if id := str(b, "supersedes_id"); id != "" && !s.canSubmitSupplement(d, id, a.OwnerID, str(b, "project_id"), user.ID) {
		out["resume_block_reason"] = "补件关联已失效，请从当前审批重新选择"
		return out
	}
	out["can_resume_in_place"] = true
	return out
}
