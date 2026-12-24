package main

import (
	"github.com/gin-gonic/gin"
	"testing"
)

func TestResumeDraftNeedsActualGap(t *testing.T) {
	b := M{"points": []M{{"id": "p"}}, "review_version": indexedReviewVersion,
		"coverage": M{"total_segments": 1, "reviewed_segments": 1, "rule_review": M{"total_groups": 1, "review_unit": "group", "total_pairs": 1, "checked_pairs": 1, "synthesis_state": "complete", "total_points": 1, "synthesized_points": 1}}}
	if resumableDraft(b, "partial_success") || resumableDraft(b, "completed") {
		t.Fatal("manual review alone must not cause a model request")
	}
	for _, status := range []string{"cancelled", "interrupted"} {
		if !resumableDraft(b, status) {
			t.Fatal("must allow finalization after last committed receipt")
		}
	}
	b["table_review"] = M{"total_items_known": false}
	if !resumableDraft(b, "partial_success") || submittable(Operation{Status: "partial_success", Body: pack(b)}) {
		t.Fatal("unresolved table must be continued before submission")
	}
	b["review_version"] = groupReviewVersion
	if resumableDraft(b, "interrupted") {
		t.Fatal("legacy protocol changed")
	}
}

func TestSharedResumeRequiresUnsubmittedOwnDraft(t *testing.T) {
	db := openTestDatabase(t, "AUDIT_WORKSPACE_TEST_DSN")
	if err := migrateSchema(db); err != nil {
		t.Fatal(err)
	}
	d := db.Begin()
	check(d)
	defer d.Rollback()
	ensureSharedWorkspace(d)
	s := Server{db: d, sharedWorkspace: true}
	owner := User{ID: uid(), Username: uid(), Role: "user", Status: "active", AuthSource: "ad"}
	peer := User{ID: uid(), Username: uid(), Role: "manager", Status: "active", AuthSource: "ad"}
	check(d.Create(&owner))
	check(d.Create(&peer))
	current := owner
	route := gin.New()
	route.Use(s.logRequest, func(c *gin.Context) {
		c.Set("actor", current)
		c.Request.Header.Set("Idempotency-Key", uid())
	})
	s.auditRoutes(route.Group("/api"))
	project := createEntity(d, sharedWorkspaceID, "dc_project", "", "合成项目", M{"formal": true})
	op := makeOp(d, sharedWorkspaceID, owner, "audit", "合成审核", M{"results_version": 7})
	op.Status = "interrupted"
	op.AuditID = uid()
	check(d.Save(&op))
	b := M{"title": op.Title, "project_id": project.ID, "points": []M{{"id": "p"}}, "review_version": indexedReviewVersion, "materials": []M{}, "model": M{}}
	a := Audit{ID: op.AuditID, OwnerID: sharedWorkspaceID, OperationID: op.ID, Body: pack(b)}
	check(d.Create(&a))
	path := "/audits/" + a.ID
	post := func(suffix string, body M, status int) M {
		return identityRequest(t, route, "POST", path+suffix, body, "", status)
	}
	view := func() bool { return flag(s.resumeDetails(d, a, op, b, current), "can_resume_in_place") }
	if !view() {
		t.Fatal("missing owner action")
	}
	current = peer
	if view() {
		t.Fatal("read access should not grant spending authority")
	}
	post("/resume", M{}, 403)
	post("/retry", M{"resume_full_text": true, "auto_submit": false}, 403)
	current = owner
	prev := createEntity(d, sharedWorkspaceID, "approval", project.ID, "退回补件", M{"operation_id": uid(), "source_kind": "audit", "status": "returned", "submitter": actorSnapshot(owner)})
	b["supersedes_id"] = prev.ID
	if !view() {
		t.Fatal("valid supplement")
	}
	check(d.Model(&prev).Update("body", pack(M{"status": "superseded"})))
	if view() {
		t.Fatal("stale supplement")
	}
	delete(b, "supersedes_id")
	old := createEntity(d, sharedWorkspaceID, "approval", project.ID, "历史报告", M{"operation_id": op.ID, "status": "withdrawn"})
	if view() {
		t.Fatal("withdrawal must retain history")
	}
	post("/resume", M{}, 409)
	check(d.Delete(&old))
	check(d.Model(&owner).Update("status", "disabled"))
	post("/resume", M{}, 403)
	check(d.Model(&owner).Update("status", "active"))
	check(d.Model(&project).Update("body", pack(M{"formal": false})))
	if view() {
		t.Fatal("project unavailable")
	}
	post("/resume", M{}, 422)
	check(d.Model(&project).Update("body", pack(M{"formal": true})))
	child := post("/resume", M{}, 202)
	if str(child, "audit_id") == "" || view() {
		t.Fatal("single attempt expected")
	}
	post("/retry", M{"resume_full_text": true, "auto_submit": false}, 409)
}
