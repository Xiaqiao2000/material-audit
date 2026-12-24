package main

import (
	"testing"

	"gorm.io/gorm"
)

func TestApprovalUnverifiedAndDistinctFindings(t *testing.T) {
	result := M{"point_id": "p1", "title": "待核验", "verdict": "incomplete", "reason": "未识读", "citations": []M{}}
	_, items := batchApprovalSnapshot(M{"points": []M{{"id": "p1"}, {"id": "p2", "title": "无结果"}}, "results": []M{result},
		"cross_findings": []M{result, {"point_id": "p1", "title": "独立问题", "reason": "时间冲突"}},
		"materials":      []M{{"id": "source", "name": "缺页合同.pdf", "parse_status": "failed"}}})
	if len(items) != 4 {
		t.Fatalf("应保留结果、缺项、非镜像矛盾与不可读文件，实际 %d", len(items))
	}
	b := M{"items": items, "files": []M{{"id": "source"}}}
	decisions := M{}
	for _, row := range items {
		decisions[str(row, "key")] = M{"action": "verified", "note": "核对原件", "evidence_file_id": "source"}
	}
	if validateApprovalItems(b, decisions, true) {
		t.Fatal("有依据的人工核验无需例外")
	}
	for _, bad := range []M{{"action": "exception", "note": "暂缓", "stage": "standard"}, {"action": "rectify"}, {"action": "verified", "note": "无效引用", "evidence_file_id": "other"}} {
		decisions["file:source"] = bad
		func() {
			defer func() {
				p, ok := recover().(problem)
				if !ok || p.status != 422 {
					t.Error("未拦截不符合审批条件的情况")
				}
			}()
			validateApprovalItems(b, decisions, true)
		}()
	}
}

func TestADApprovalByAssignedManager(t *testing.T) {
	db := openTestDatabase(t, "AUDIT_APPROVAL_TEST_DSN")
	if err := migrateSchema(db); err != nil {
		t.Fatal(err)
	}
	d := db.Begin()
	check(d)
	defer d.Rollback()
	s := Server{db: d, sharedWorkspace: true, directory: &testEmployeeDirectory{}, emergencyUser: "rescue"}
	t.Setenv("AUDIT_ADMIN_PASSWORD", "local-test-fixture")
	s.bootstrap()
	api := s.router()
	request := func(method, path string, body M, token string, status int) M {
		t.Helper()
		return identityRequest(t, api, method, path, body, token, status)
	}
	login := func(name, password string) (string, M) {
		res := request("POST", "/auth/login", M{"username": name, "password": password}, "", 200)
		return str(res, "access_token"), object(res["user"])
	}
	admin, adminUser := login("rescue", "local-test-fixture")
	person, sub := login("employee", fixturePass)
	primary, first := login("first", fixturePass)
	peer, second := login("second", fixturePass)
	other, _ := login("other", fixturePass)
	for _, u := range []M{sub, first, second} {
		if str(u, "role") != "user" {
			t.Fatal("域账号首次即普通成员")
		}
	}
	// Manager qualification alone does not grant decision rights on a project.
	for _, u := range []M{sub, first, second} {
		request("PUT", "/admin/users/"+str(u, "id"), M{"role": "manager"}, admin, 200)
	}
	proj := str(request("POST", "/document-center/projects", M{"name": "共享测试项目"}, person, 200), "id")
	// Workspace ownership and the editable manager label don't prove creation.
	assignment := "/approval-projects/" + proj + "/assignment"
	request("PUT", assignment, M{"manager_id": adminUser["id"]}, admin, 422)
	request("PUT", "/document-center/projects/"+proj, M{"manager": first["display_name"], "created_by": first}, primary, 200)
	request("PUT", assignment, M{"manager_id": first["id"]}, primary, 403)
	request("PUT", assignment, M{"manager_id": sub["id"]}, other, 403)
	request("PUT", assignment, M{"manager_id": first["id"]}, person, 403)
	request("PUT", assignment, M{}, person, 403)
	own := str(request("POST", "/document-center/projects", M{"name": "本人登记项目"}, primary, 200), "id")
	pathSelf := "/approval-projects/" + own + "/assignment"
	binding := request("PUT", pathSelf, M{"manager_id": first["id"]}, primary, 200)
	if !flag(binding, "formal") || binding["manager_id"] != first["id"] {
		t.Fatal("本人创建的项目应同时登记并绑定本人")
	}
	request("PUT", pathSelf, M{"manager_id": second["id"], "note": "越权改派"}, primary, 403)
	request("PUT", pathSelf, M{"manager_id": second["id"], "note": "管理员改派"}, admin, 200)
	request("PUT", pathSelf, M{"manager_id": first["id"], "note": "尝试接管"}, primary, 409)
	legacy := createEntity(d, sharedWorkspaceID, "dc_project", "", "缺少创建人", M{})
	request("PUT", "/approval-projects/"+legacy.ID+"/assignment", M{"manager_id": first["id"]}, primary, 403)
	request("PUT", "/approval-projects/"+proj+"/assignment", M{"manager_id": first["id"]}, admin, 200)
	var op Operation
	tx(d, sharedWorkspaceID, func(tdb *gorm.DB) {
		u := lockedUser(tdb, str(sub, "id"))
		op = makeOp(tdb, sharedWorkspaceID, u, "doc_review", "合成报告", M{"material_id": uid(), "report": M{"conclusion": "review", "summary": "项待核对"}})
		op.Status = "completed"
		check(tdb.Save(&op))
	})
	source := "/approval-source/document/" + op.ID
	request("POST", source, M{"project_id": proj}, other, 403)
	a := request("POST", source, M{"project_id": proj}, person, 200)
	path := "/approvals/" + str(a, "id")
	decisions := M{"document:summary": M{"action": "exception", "stage": "standard", "note": "待补件"}}
	for _, token := range []string{person, peer, admin} {
		request("POST", path+"/action", M{"action": "approve", "note": "核准", "version": 1}, token, 403)
	}
	detail := request("GET", path, nil, primary, 200)
	signed := request("POST", path+"/action", M{"action": "approve", "decisions": decisions, "note": "核准例外", "version": 1, "ledger_revision": detail["ledger_revision"]}, primary, 200)
	if str(signed, "status") != "approved_with_exception" || len(maps(signed["exceptions"])) != 1 || str(signed, "assignee_id") != str(first, "id") {
		t.Fatal("项目经理签批后应立即形成例外台账")
	}
	request("GET", path, nil, other, 404)
	hidden := request("GET", source, nil, other, 200)
	if !flag(hidden, "has_approval") || hidden["approval"] != nil || flag(hidden, "can_submit") {
		t.Fatal("共享来源须区分受限审批与未送审")
	}
	if !flag(request("GET", "/records/"+op.ID, nil, other, 200), "has_approval") {
		t.Fatal("共享记录未展示实际送审情况")
	}
}

func TestPendingReviewMigration(t *testing.T) {
	db := openTestDatabase(t, "AUDIT_APPROVAL_TEST_DSN")
	if err := migrateSchema(db); err != nil {
		t.Fatal(err)
	}
	d := db.Begin()
	check(d)
	defer d.Rollback()
	manager := User{ID: uid(), Username: "legacy-" + uid(), DisplayName: "历史项目经理", Role: "manager", Status: "active", AuthSource: "local", PasswordHash: "!"}
	check(d.Create(&manager))
	project := createEntity(d, manager.ID, "dc_project", "", "待迁移项目", M{"manager_id": manager.ID, "alternate_id": uid()})
	makeCase := func(status string) Entity {
		b := M{"version": 4, "status": status, "assignee_id": "former-reviewer", "note": "保留原签批意见", "decisions": M{"finding": M{"action": "exception"}}}
		addApprovalEvent(b, "request_review", actorSnapshot(manager), "原流转记录", nil)
		return createEntity(d, manager.ID, "approval", project.ID, "送审记录", b)
	}
	open := makeCase("pending_review")
	closed := makeCase("approved_with_exception")
	migrate := func() {
		t.Helper()
		check(d.Exec(singleManagerApprovalsSQL, sharedWorkspaceID))
		check(d.Exec(singleManagerProjectsSQL))
	}
	migrate()
	migrate()
	b := unpack(entity(d, manager.ID, "approval", open.ID).Body)
	if str(b, "status") != "pending_approval" || str(b, "assignee_id") != manager.ID || num(b, "version", 0) != 5 ||
		len(maps(b["history"])) != 2 || str(b, "note") != "保留原签批意见" || str(object(object(b["decisions"])["finding"]), "action") != "exception" {
		t.Fatal("待二审单应一次性退回项目经理并保留历史及处置")
	}
	if pack(unpack(entity(d, manager.ID, "approval", closed.ID).Body)) != pack(unpack(closed.Body)) {
		t.Fatal("已签批的历史被改写")
	}
	check(d.Model(&manager).Update("status", "disabled"))
	unassigned := makeCase("pending_review")
	migrate()
	b = unpack(entity(d, manager.ID, "approval", unassigned.ID).Body)
	if str(b, "status") != "pending_assignment" || str(b, "assignee_id") != "" {
		t.Fatal("未指派有效项目经理时应回到待指派队列")
	}
}
