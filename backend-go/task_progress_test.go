package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestTaskModelActivity(t *testing.T) {
	s := Server{key: make([]byte, 32)}
	a := &modelActivity{}
	s.modelActivity.Store("job", a)
	ctx := context.WithValue(context.Background(), modelActivityKey{}, a)
	var calls atomic.Int32
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := calls.Add(1)
		state := s.taskProgress(Operation{ID: "job", Status: "running"})
		if num(state, "model_running", 0) != 1 || num(state, "model_retries", 0) != int(n)-1 || state["model_since"] == nil {
			t.Error("网关执行状态或累计重试次数错误")
		}
		if n == 1 {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if n == 2 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		fmt.Fprint(w, `{"choices":[{"message":{"content":"ok"}}]}`)
	}))
	defer gateway.Close()
	cfg := s.composeModel("team", Entity{}, M{"base_url": gateway.URL + "/v1", "model_id": "fixture", "max_retries": 1})
	if _, err := s.chat(ctx, "team", cfg, nil, true); err != nil {
		t.Fatal(err)
	}
	out := M{}
	s.addActivity("job", out, false)
	if len(out) != 1 || num(out, "model_retries", 0) != 2 || calls.Load() != 3 {
		t.Fatal("终态仅可保存重试次数")
	}
}

func TestMyAITasks(t *testing.T) {
	db := openTestDatabase(t, "AUDIT_APPROVAL_TEST_DSN")
	if err := migrateSchema(db); err != nil {
		t.Fatal(err)
	}
	d := db.Begin()
	check(d)
	defer d.Rollback()
	s := Server{db: d, sharedWorkspace: true, directory: &testEmployeeDirectory{}}
	api := s.router()
	login := func(name string) (string, User) {
		res := identityRequest(t, api, "POST", "/auth/login", M{"username": name, "password": fixturePass}, "", 200)
		return str(res, "access_token"), lockedUser(d, actorID(res["user"]))
	}
	token, person := login("initiator")
	_, peer := login("peer")
	const private = "DO-NOT-EXPOSE"
	op := makeOp(d, sharedWorkspaceID, person, contractRuleJob, "条款对照", M{"stage": "comparing", "done": 2, "total": 5, "model": M{"secret": private}, "contract": private})
	op.Status = "running"
	check(d.Save(&op))
	makeOp(d, sharedWorkspaceID, peer, "audit", private, M{})
	makeOp(d, person.ID, person, "audit", private, M{})
	makeOp(d, sharedWorkspaceID, person, "change", private, M{})
	old := makeOp(d, sharedWorkspaceID, person, "doc_review", "历史", M{"report": private})
	old.Status = "completed"
	doc := createEntity(d, sharedWorkspaceID, "dc_document", "", "合成文档", M{})
	old.ParentID = doc.ID
	check(d.Save(&old))
	deleted := makeOp(d, sharedWorkspaceID, person, "reparse", private, M{})
	deleted.DeletedAt = &op.CreatedAt
	check(d.Save(&deleted))
	expires := time.Now().UTC().Add(time.Hour).Truncate(time.Second)
	check(d.Model(&Session{}).Where("user_id=?", person.ID).Update("expires_at", expires))
	for path, expected := range map[string]int{"/ai-tasks": 1, "/ai-tasks?recent=1": 2} {
		out := identityRequest(t, api, "GET", path, nil, token, 200)
		rows := maps(out["items"])
		if strings.Contains(pack(out), private) || len(rows) != expected || str(rows[0], "id") != op.ID || num(rows[0], "done", 0) != 2 || num(rows[0], "total", 0) != 5 {
			t.Fatal("任务范围、进度或数据最小化不符")
		}
		if expected == 2 && str(rows[1], "document_id") != old.ParentID {
			t.Fatal("文档跳转缺失")
		}
	}
	check(d.Delete(&doc))
	recent := maps(identityRequest(t, api, "GET", "/ai-tasks?recent=1", nil, token, 200)["items"])
	if len(recent) != 2 || str(recent[1], "id") != old.ID || str(recent[1], "document_id") != "" {
		t.Fatal("文档移除后，任务仍应能查看原操作记录，不应跳转到已移除的工作台")
	}
	var session Session
	check(d.Where("user_id=?", person.ID).Take(&session))
	if !session.ExpiresAt.Equal(expires) {
		t.Fatal("后台读取个人任务不应延长登录有效期")
	}
}
