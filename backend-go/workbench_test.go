package main

import (
	"testing"
	"time"
)

func TestWorkbenchPermissionsAndResubmission(t *testing.T) {
	db := openTestDatabase(t, "AUDIT_APPROVAL_TEST_DSN")
	if err := migrateSchema(db); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"local", "ad"} {
		t.Run(mode, func(t *testing.T) {
			d := db.Begin()
			check(d)
			defer d.Rollback()
			s := Server{db: d, sharedWorkspace: mode == "ad"}
			ensureSharedWorkspace(d)
			addUser := func(role, method string) (User, string) {
				u := User{ID: uid(), Username: "workbench-" + uid(), Role: role, DisplayName: role, Status: "active", AuthSource: method, PasswordHash: "!"}
				if method == "emergency" {
					u.AuthSource = "local"
					s.emergencyUser = u.Username
				}
				check(d.Create(&u))
				return u, issueSession(d, u.ID, method)
			}
			adminMode := mode
			if s.sharedWorkspace {
				s.directory = &testEmployeeDirectory{}
				adminMode = "emergency"
			}
			_, adminToken := addUser("admin", adminMode)
			person, submitToken := addUser("user", mode)
			manager, managerToken := addUser("manager", mode)
			peer, peerToken := addUser("manager", mode)
			owner, otherOwner := person.ID, peer.ID
			if s.sharedWorkspace {
				owner, otherOwner = sharedWorkspaceID, sharedWorkspaceID
			}
			project := createEntity(d, otherOwner, "dc_project", "", "正式项目", M{"created_by": actorSnapshot(peer), "formal": true, "manager_id": manager.ID})
			ownProject := createEntity(d, owner, "dc_project", "", "我的项目", M{"created_by": actorSnapshot(person)})
			otherProject := createEntity(d, otherOwner, "dc_project", "", "其他人的内部项目", M{"created_by": actorSnapshot(peer)})
			ap := s.router()
			request := func(method, path, token string, b M) M {
				t.Helper()
				return identityRequest(t, ap, method, path, b, token, 200)
			}
			get := func(token string) M { t.Helper(); return request("GET", "/workbench", token, nil) }
			row := func(w M, list, id string) M {
				t.Helper()
				r, ok := w[list].([]any)
				if !ok {
					t.Fatalf("%s must be an array", list)
				}
				return byID(maps(r))[id]
			}
			requireRow := func(w M, list, id, field, want string) {
				t.Helper()
				if got := row(w, list, id); got == nil || str(got, field) != want {
					t.Fatalf("%s/%s %s = %v; want %s", list, id, field, got, want)
				}
			}
			exclude := func(w M, list string, ids ...string) {
				t.Helper()
				for _, id := range ids {
					if row(w, list, id) != nil {
						t.Fatalf("unexpected %s/%s", list, id)
					}
				}
			}
			identityRequest(t, ap, "GET", "/workbench", nil, "", 401)
			// Both modes can submit against another creator's formal project.
			// Only the originating employee can claim a shared operation.
			docID := uid()
			document := makeOp(d, owner, person, "doc_review", "文档审核", M{"document_id": docID, "project_id": project.ID, "material_id": uid(), "report": M{"conclusion": "pass"}})
			document.Status = "completed"
			check(d.Save(&document))
			contract := makeOp(d, owner, person, contractRuleJob, "合同草稿", M{"stage": "review", "rows": []M{{}, {}}})
			contract.ParentID, contract.Status = project.ID, "completed"
			check(d.Save(&contract))
			auditOp := makeOp(d, owner, person, "reaudit", "复审任务", M{})
			audit := Audit{ID: uid(), OwnerID: owner, OperationID: auditOp.ID, Body: pack(M{"project_id": project.ID})}
			check(d.Create(&audit))
			auditOp.AuditID = audit.ID
			check(d.Save(&auditOp))
			legacy := Operation{ID: uid(), OwnerID: owner, Type: "doc_review", Title: "无操作人历史版本", Status: "completed", Body: "{}"}
			check(d.Create(&legacy))
			trash := makeOp(d, owner, person, "doc_review", "已删除报告", M{})
			now := time.Now()
			check(d.Model(&trash).Update("deleted_at", now))
			w := get(submitToken)
			requireRow(w, "projects", project.ID, "relation", "参与人")
			requireRow(w, "projects", ownProject.ID, "relation", "创建人")
			exclude(w, "projects", otherProject.ID)
			requireRow(w, "submissions", document.ID, "kind", "document")
			requireRow(w, "submissions", document.ID, "document_id", docID)
			requireRow(w, "submissions", audit.ID, "project_name", project.Name)
			requireRow(w, "submissions", contract.ID, "status", "review")
			exclude(w, "submissions", trash.ID)
			if s.sharedWorkspace {
				exclude(w, "submissions", legacy.ID)
				visit := createEntity(d, owner, "dc_record", otherProject.ID, "巡检记录", M{"created_by": actorSnapshot(peer)})
				s.logWorkspaceChange(d, person, "edit", "dc_record", visit.ID, visit.Name)
				requireRow(get(submitToken), "projects", otherProject.ID, "relation", "参与人")
			} else {
				requireRow(w, "submissions", legacy.ID, "kind", "document")
			}
			mw := get(managerToken)
			requireRow(mw, "projects", project.ID, "relation", "项目经理")
			requireRow(mw, "todos", contract.ID, "action", "confirm")
			if num(row(mw, "todos", contract.ID), "clause_count", -1) != 2 {
				t.Fatal("草稿条款数错误")
			}
			exclude(mw, "submissions", contract.ID, document.ID, audit.ID, legacy.ID)
			peerWork := get(peerToken)
			exclude(peerWork, "todos", contract.ID)
			exclude(peerWork, "submissions", document.ID, audit.ID, legacy.ID)
			// Exercise normal submission, return, and re-submission entry points.
			source := "/approval-source/document/" + document.ID
			first := str(request("POST", source, submitToken, M{"project_id": project.ID}), "id")
			w = get(submitToken)
			requireRow(w, "submissions", first, "scope_stage", "standard")
			requireRow(w, "submissions", first, "document_id", docID)
			exclude(w, "submissions", document.ID)
			requireRow(get(managerToken), "todos", first, "action", "decide")
			request("POST", "/approvals/"+first+"/action", managerToken, M{"action": "return", "note": "请补正", "version": 1})
			requireRow(get(submitToken), "todos", first, "action", "rectify")
			requireRow(get(submitToken), "todos", first, "return_note", "请补正")
			second := str(request("POST", source, submitToken, M{"project_id": project.ID}), "id")
			w = get(submitToken)
			exclude(w, "todos", first)
			exclude(w, "submissions", document.ID, first)
			requireRow(w, "submissions", second, "status", "pending_approval")
			replace := makeOp(d, owner, person, "retry", "新版正在处理", M{"replaces_approval_id": second})
			exclude(get(managerToken), "todos", second)
			check(d.Model(&replace).Update("status", "failed"))
			requireRow(get(managerToken), "todos", second, "action", "decide")
			exclude(get(adminToken), "todos", second)
			// Role revocation may leave the stored approval status stale.
			check(d.Model(&manager).Update("status", "disabled"))
			w = get(adminToken)
			requireRow(w, "todos", second, "action", "assign")
			exclude(w, "projects", project.ID, otherProject.ID)
			requireRow(get(submitToken), "submissions", second, "status", "pending_assignment")
			check(d.Model(&manager).Update("status", "active"))
			request("PUT", "/approval-projects/"+project.ID+"/assignment", adminToken, M{"manager_id": peer.ID, "note": "改派"})
			exclude(get(managerToken), "todos", contract.ID, second)
			mw = get(peerToken)
			requireRow(mw, "todos", contract.ID, "action", "confirm")
			requireRow(mw, "todos", second, "action", "decide")
			b := unpack(contract.Body)
			b["stage"], b["confirmed_at"] = "confirmed", now.UTC().Format(time.RFC3339)
			check(d.Model(&contract).Update("body", pack(b)))
			exclude(get(peerToken), "todos", contract.ID)
			requireRow(get(submitToken), "submissions", contract.ID, "status", "confirmed")
			failed := makeOp(d, owner, person, contractRuleJob, "已中断", M{"stage": "comparing"})
			failed.Status, failed.ParentID = "interrupted", project.ID
			check(d.Save(&failed))
			requireRow(get(submitToken), "submissions", failed.ID, "status", "interrupted")
			exclude(get(peerToken), "todos", failed.ID)
			// Never conflate the actual user with a different workspace mode.
			foreignOwner := sharedWorkspaceID
			if s.sharedWorkspace {
				foreignOwner = person.ID
			}
			foreign := makeOp(d, foreignOwner, person, contractRuleJob, "另一工作区模式", M{"stage": "review"})
			foreign.Status, foreign.ParentID = "completed", project.ID
			check(d.Save(&foreign))
			exclude(get(peerToken), "todos", foreign.ID)
			exclude(get(submitToken), "submissions", foreign.ID)
		})
	}
}
