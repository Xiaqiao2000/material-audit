package main

import (
	"bytes"
	"net/http/httptest"
	"os"
	"sync"
	"testing"
	"time"

	"gorm.io/gorm"
)

func TestReportDeletionPolicy(t *testing.T) {
	var none approvalRetention
	for _, kind := range []string{"audit", "retry", "reaudit"} {
		for _, status := range []string{"queued", "running", "", "unknown"} {
			if none.blockReason(kind, status, false) == "" {
				t.Fatalf("未确认完成的 %s/%s 可被删除", kind, status)
			}
		}
		for _, status := range []string{"failed", "interrupted", "cancelled", "partial_success", "completed"} {
			if none.blockReason(kind, status, false) != "" || none.blockReason(kind, status, true) != "" {
				t.Fatalf("无送审记录的 %s/%s 不可清理", kind, status)
			}
		}
		for _, status := range []string{"approved", "approved_with_exception", "returned", "withdrawn", "superseded"} {
			g := none.withApproval(status)
			if !g.submitted || g.blockReason(kind, "completed", false) != "" || g.blockReason(kind, "completed", true) == "" {
				t.Fatalf("终态审批 %s 的报告只允许移入回收站", status)
			}
			if g.blockReason("doc_review", "completed", false) == "" {
				t.Fatalf("不能删除已送审的单文档 %s", status)
			}
			for _, pending := range []string{"pending_assignment", "pending_approval", "pending_review", "", "future"} {
				for _, combined := range []approvalRetention{g.withApproval(pending), none.withApproval(pending).withApproval(status)} {
					if combined.blockReason(kind, "completed", false) == "" || combined.blockReason(kind, "completed", true) == "" {
						t.Fatalf("不能绕过未终结审批 %s", pending)
					}
				}
			}
		}
	}
}

func TestReportDeletionMetadata(t *testing.T) {
	op := Operation{ID: uid(), Type: "audit", AuditID: uid(), Status: "failed"}
	row := recordView(op)
	var none approvalRetention
	none.markRecord(row)
	if !flag(row, "can_delete") || flag(row, "has_approval") || str(row, "delete_block_reason") != "" {
		t.Fatal("失败的自检报告应可移入回收站")
	}
	none.withApproval("pending_approval").markRecord(row)
	if flag(row, "can_delete") || !flag(row, "has_approval") || str(row, "delete_block_reason") == "" {
		t.Fatal("送审中的报告应说明保护原因")
	}
	now := time.Now()
	op.DeletedAt = &now
	recycled := recordView(op)
	none.withApproval("returned").markRecord(recycled)
	if flag(recycled, "can_delete") || !flag(recycled, "has_approval") || str(recycled, "delete_block_reason") == "" {
		t.Fatal("回收站中的报告不能再次删除")
	}
}

func deletionTestReport(d *gorm.DB, owner string, u User) Operation {
	op := makeOp(d, owner, u, "audit", "合成报告", M{})
	op.AuditID, op.Status = uid(), "completed"
	check(d.Save(&op))
	body := M{"mode": "audit", "title": op.Title, "materials": []M{}, "contracts": []M{},
		"points":  []M{{"id": "p", "title": "合成点"}},
		"results": []M{{"point_id": "p", "title": "合成点", "verdict": "pass", "reason": "合成快照"}}}
	check(d.Create(&Audit{ID: op.AuditID, OwnerID: owner, OperationID: op.ID, Body: pack(body)}))
	return op
}

func TestReportDeletionLifecycle(t *testing.T) {
	db := openTestDatabase(t, "AUDIT_APPROVAL_TEST_DSN")
	if err := migrateSchema(db); err != nil {
		t.Fatal(err)
	}
	d := db.Begin()
	check(d)
	defer d.Rollback()
	s := Server{db: d, storage: t.TempDir()}
	u, peer, manager := tagTestUser(d), tagTestUser(d), tagTestUser(d)
	check(d.Model(&manager).Update("role", "manager"))
	token, other, signer := issueSession(d, u.ID, "local"), issueSession(d, peer.ID, "local"), issueSession(d, manager.ID, "local")
	project := createEntity(d, u.ID, "dc_project", "", "合成项目", M{"formal": true})
	api := s.router()
	op := deletionTestReport(d, u.ID, u)
	record, report := "/records/"+op.ID, "/audits/"+op.AuditID
	source := "/approval-source/audit/" + op.AuditID
	call := func(method, path string, m M, status int) M {
		t.Helper()
		return identityRequest(t, api, method, path, m, token, status)
	}
	verify := func(canDelete, submitted, recycled bool) {
		t.Helper()
		path := "/records?view=audit"
		if recycled {
			path += "&deleted=true"
		}
		list := byID(maps(call("GET", path, nil, 200)["items"]))
		for _, view := range []M{list[op.ID], call("GET", record, nil, 200), call("GET", report, nil, 200)} {
			if view["can_delete"] != canDelete || view["has_approval"] != submitted ||
				(str(view, "delete_block_reason") == "") != canDelete {
				t.Fatalf("报告权限不一致，应允许删除=%t，已送审=%t，回收站=%t", canDelete, submitted, recycled)
			}
		}
	}
	verify(true, false, false)
	identityRequest(t, api, "GET", record, nil, other, 404)
	identityRequest(t, api, "POST", report+"/cancel", M{}, other, 404)
	identityRequest(t, api, "DELETE", record, nil, other, 404)
	call("DELETE", "/records/"+op.AuditID, nil, 404)
	job := call("POST", source, M{"project_id": project.ID}, 200)
	if str(job, "status") != "pending_assignment" {
		t.Fatal("应先进入待分派审批")
	}
	verify(false, true, false)
	call("DELETE", record, nil, 409)
	call("POST", "/approvals/"+str(job, "id")+"/action", M{"action": "withdraw", "version": job["version"]}, 200)
	verify(true, true, false)
	call("DELETE", record, nil, 200)
	call("DELETE", record, nil, 200)
	verify(false, true, true)
	call("DELETE", record+"/purge", nil, 409)
	call("POST", source, M{"project_id": project.ID}, 409)
	call("POST", record+"/restore", nil, 200)
	call("POST", record+"/restore", nil, 200)
	updateEntity(d, &project, M{"formal": true, "manager_id": manager.ID})
	second := call("POST", source, M{"project_id": project.ID}, 200)
	if str(second, "status") != "pending_approval" || second["previous_id"] != job["id"] {
		t.Fatal("恢复后重送应保留原审批链")
	}
	verify(false, true, false)
	call("DELETE", record, nil, 409)
	approval := "/approvals/" + str(second, "id")
	identityRequest(t, api, "POST", approval+"/action", M{"action": "approve", "note": "合成签批", "version": second["version"]}, signer, 200)
	verify(true, true, false)
	// An older approval may only contain the audit reference.
	legacy := createEntity(d, u.ID, "approval", project.ID, "历史待审", M{"source_id": op.AuditID, "status": "pending_review"})
	verify(false, true, false)
	call("DELETE", record, nil, 409)
	updateEntity(d, &legacy, M{"source_id": op.AuditID, "status": "returned"})
	frozen := call("GET", approval, nil, 200)
	if frozen["status"] != "approved" || len(maps(frozen["items"])) != 1 {
		t.Fatal("缺少审批快照")
	}
	call("DELETE", record, nil, 200)
	call("DELETE", record+"/purge", nil, 409)
	if pack(call("GET", approval, nil, 200)) != pack(frozen) {
		t.Fatal("移入回收站不得改变签批历史")
	}
	call("POST", record+"/restore", nil, 200)
	verify(true, true, false)
}

func TestReportDeletionConcurrentSubmit(t *testing.T) {
	db := openTestDatabase(t, "AUDIT_APPROVAL_TEST_DSN")
	if err := migrateSchema(db); err != nil {
		t.Fatal(err)
	}
	u := tagTestUser(db)
	t.Cleanup(func() {
		check(db.Where("user_id=?", u.ID).Delete(&Session{}))
		check(db.Where("owner_id=?", u.ID).Delete(&Entity{}))
		check(db.Where("owner_id=?", u.ID).Delete(&Audit{}))
		check(db.Where("owner_id=?", u.ID).Delete(&Operation{}))
		check(db.Delete(&u))
	})
	api := (&Server{db: db, storage: t.TempDir()}).router()
	token := issueSession(db, u.ID, "local")
	project := createEntity(db, u.ID, "dc_project", "", "并发送审", M{"formal": true})
	request := func(method, path string, body M) int {
		req := httptest.NewRequest(method, "https://service.invalid/api"+path, bytes.NewBufferString(pack(body)))
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		api.ServeHTTP(w, req)
		return w.Code
	}
	for i := 0; i < 5; i++ {
		op := deletionTestReport(db, u.ID, u)
		start := make(chan struct{})
		var wg sync.WaitGroup
		var del, submit int
		wg.Add(2)
		go func() {
			defer wg.Done()
			<-start
			del = request("DELETE", "/records/"+op.ID, M{})
		}()
		go func() {
			defer wg.Done()
			<-start
			submit = request("POST", "/approval-source/audit/"+op.AuditID, M{"project_id": project.ID})
		}()
		close(start)
		wg.Wait()
		deleted := operation(db, u.ID, op.ID).DeletedAt != nil
		sent := latestApproval(db, u.ID, op.ID).ID != ""
		if !(del == 200 && submit == 409 && deleted && !sent || del == 409 && submit == 200 && !deleted && sent) {
			t.Fatalf("删除与送审必须互斥，删除 %d 送审 %d", del, submit)
		}
	}
}

func TestReportDeletionSharedAttribution(t *testing.T) {
	db := openTestDatabase(t, "AUDIT_WORKSPACE_TEST_DSN")
	if err := migrateSchema(db); err != nil {
		t.Fatal(err)
	}
	d := db.Begin()
	check(d)
	defer d.Rollback()
	ensureSharedWorkspace(d)
	member := func() (User, string) {
		u := tagTestUser(d)
		check(d.Model(&u).Update("auth_source", "ad"))
		return u, issueSession(d, u.ID, "ad")
	}
	a, submitter := member()
	b, colleague := member()
	api := (&Server{db: d, storage: t.TempDir(), sharedWorkspace: true, directory: &testEmployeeDirectory{}}).router()
	change := func(action, target string) string {
		t.Helper()
		var logs []Operation
		check(d.Where("owner_id=? AND type='change' AND body->>'$.action'=? AND body->>'$.target_id'=?", sharedWorkspaceID, action, target).Find(&logs))
		if len(logs) != 1 || actorID(unpack(logs[0].Body)["actor"]) != b.ID {
			t.Fatalf("%s 没有唯一记录实际操作人", action)
		}
		return "/records/" + logs[0].ID
	}
	running := deletionTestReport(d, sharedWorkspaceID, a)
	check(d.Model(&running).Update("status", "running"))
	identityRequest(t, api, "DELETE", "/records/"+running.ID, nil, colleague, 409)
	identityRequest(t, api, "POST", "/audits/"+running.AuditID+"/cancel", M{}, colleague, 200)
	cancelled := operation(d, sharedWorkspaceID, running.ID)
	if cancelled.Status != "cancelled" || actorID(unpack(cancelled.Body)["actor"]) != a.ID {
		t.Fatal("取消任务不得覆盖原提交人")
	}
	logPath := change("cancel", running.AuditID)
	identityRequest(t, api, "GET", logPath, nil, submitter, 200)
	identityRequest(t, api, "DELETE", logPath, nil, submitter, 200)
	identityRequest(t, api, "POST", logPath+"/restore", M{}, submitter, 200)
	protected := makeOp(d, sharedWorkspaceID, a, "change", "经理指派", M{"action": "assign"})
	check(d.Model(&protected).Update("status", "completed"))
	identityRequest(t, api, "DELETE", "/records/"+protected.ID, nil, colleague, 409)

	op := deletionTestReport(d, sharedWorkspaceID, a)
	project := createEntity(d, sharedWorkspaceID, "dc_project", "", "共享项目", M{"formal": true})
	body := M{"project_id": project.ID}
	source, record := "/approval-source/audit/"+op.AuditID, "/records/"+op.ID
	identityRequest(t, api, "POST", source, body, colleague, 403)
	job := identityRequest(t, api, "POST", source, body, submitter, 200)
	approval := "/approvals/" + str(job, "id")
	identityRequest(t, api, "GET", approval, nil, colleague, 404)
	identityRequest(t, api, "DELETE", record, nil, colleague, 409)
	identityRequest(t, api, "POST", approval+"/action", M{"action": "withdraw", "version": job["version"]}, submitter, 200)
	frozen := latestApproval(d, sharedWorkspaceID, op.ID)
	identityRequest(t, api, "DELETE", record, nil, colleague, 200)
	identityRequest(t, api, "DELETE", record+"/purge", nil, colleague, 409)
	identityRequest(t, api, "POST", record+"/restore", M{}, colleague, 200)
	change("trash", op.ID)
	change("restore", op.ID)
	if frozen.Body != latestApproval(d, sharedWorkspaceID, op.ID).Body ||
		actorID(unpack(operation(d, sharedWorkspaceID, op.ID).Body)["actor"]) != a.ID {
		t.Fatal("共享区的删除恢复改变了历史审批或原提交人")
	}
	identityRequest(t, api, "POST", source, body, colleague, 403)
	next := identityRequest(t, api, "POST", source, body, submitter, 200)
	if str(next, "previous_id") != frozen.ID || actorID(next["submitter"]) != a.ID {
		t.Fatal("恢复后原提交人重送未延续原审批链")
	}
}

func TestReportDeletionLegacyDocumentReferences(t *testing.T) {
	db := openTestDatabase(t, "AUDIT_APPROVAL_TEST_DSN")
	if err := migrateSchema(db); err != nil {
		t.Fatal(err)
	}
	d := db.Begin()
	check(d)
	defer d.Rollback()
	s := Server{db: d, storage: t.TempDir(), fileLimit: 1024}
	u := tagTestUser(d)
	token := issueSession(d, u.ID, "local")
	api := s.router()
	material := createEntity(d, u.ID, "material", "", "合成材料", M{"parse_status": "parsed"})
	blob := func(content string) string {
		hash, _ := s.storeBlob(u.ID, bytes.NewBufferString(content))
		return hash
	}
	byHash := blob("仅单文档原件引用")
	contractHash := blob("仅合同原件引用")
	makeOp(d, u.ID, u, contractRuleJob, "旧合同快照", M{"contract": M{"id": material.ID, "sha256": contractHash}})
	byVersion := Parse{ID: uid(), OwnerID: u.ID, MaterialID: material.ID, Sha256: blob("仅正文引用"), Body: "{}"}
	unused := Parse{ID: uid(), OwnerID: u.ID, MaterialID: material.ID, Sha256: blob("无引用正文"), Body: "{}"}
	check(d.Create(&byVersion))
	check(d.Create(&unused))
	for _, fields := range []M{
		{}, {"sha256": nil, "parse_version_id": nil}, {"sha256": byHash}, {"parse_version_id": byVersion.ID},
	} {
		fields["material_id"] = material.ID
		op := makeOp(d, u.ID, u, "doc_review", "旧版单文档", fields)
		check(d.Model(&op).Update("status", "completed"))
	}
	t.Run("purge unrelated record", func(t *testing.T) {
		orphan := blob("无引用原件")
		job := makeOp(d, u.ID, u, "upload", "旧上传任务", M{})
		check(d.Model(&job).Update("status", "completed"))
		path := "/records/" + job.ID
		identityRequest(t, api, "DELETE", path, nil, token, 200)
		identityRequest(t, api, "DELETE", path+"/purge", nil, token, 200)
		if _, err := os.Stat(s.blobPath(u.ID, orphan)); !os.IsNotExist(err) {
			t.Fatal("旧单文档不应阻塞其他原件的清理")
		}
	})
	t.Run("collect material versions", func(t *testing.T) {
		identityRequest(t, api, "DELETE", "/materials/"+material.ID, M{}, token, 200)
		var rows []Parse
		check(d.Where("owner_id=? AND material_id=?", u.ID, material.ID).Find(&rows))
		if len(rows) != 1 || rows[0].ID != byVersion.ID {
			t.Fatal("应仅保留历史单文档实际引用的解析版本")
		}
		if _, err := os.Stat(s.blobPath(u.ID, unused.Sha256)); !os.IsNotExist(err) {
			t.Fatal("无引用解析版本的原件未清理")
		}
	})
	for _, hash := range []string{byHash, byVersion.Sha256, contractHash} {
		if _, err := os.Stat(s.blobPath(u.ID, hash)); err != nil {
			t.Fatal("仍有引用的单文档或合同原件被误删")
		}
	}
}
