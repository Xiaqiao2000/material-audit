package main

import (
	"testing"

	"github.com/gin-gonic/gin"
)

func TestRuleVersionDeletionPolicy(t *testing.T) {
	for _, tc := range []struct {
		status             string
		latest             any
		builtin, canDelete bool
	}{
		{"draft", false, true, true},
		{"published", true, false, false},
		{"archived", false, false, false},
		{"disabled", true, false, false},
		{"disabled", nil, false, false},
		{"disabled", false, true, false},
		{"disabled", false, false, true},
		{"future", false, false, false},
	} {
		if canDeleteVersion(M{"status": tc.status, "is_latest": tc.latest}, tc.builtin) != tc.canDelete {
			t.Fatalf("规则删除策略有误 %v", tc)
		}
	}
}

func TestDisabledRuleVersionDeletion(t *testing.T) {
	db := openTestDatabase(t, "AUDIT_TAG_TEST_DSN")
	if err := migrateSchema(db); err != nil {
		t.Fatal(err)
	}
	d := db.Begin()
	check(d)
	defer d.Rollback()
	s := Server{db: d, storage: t.TempDir()}
	u, outsider := tagTestUser(d), tagTestUser(d)
	seedRules(d, u.ID)
	token, other := issueSession(d, u.ID, "local"), issueSession(d, outsider.ID, "local")
	api := s.router()
	call := func(method, path string, m M, status int) M {
		t.Helper()
		return identityRequest(t, api, method, path, m, token, status)
	}
	baseline := entities(d, u.ID, "version")[0]
	cloneDraft := call("POST", "/rule-versions", M{"tag_id": baseline.ParentID, "name": "未发布通用草稿", "clone_from_id": baseline.ID}, 200)
	clonePath := "/rule-versions/" + str(cloneDraft, "id")
	call("POST", clonePath+"/disable", M{}, 409)
	if v := call("GET", clonePath, nil, 200); str(v, "status") != "draft" || !flag(v, "can_delete") {
		t.Fatal("克隆的通用草稿不得被停用后锁死")
	}
	call("DELETE", clonePath, M{}, 200)
	call("POST", "/rule-versions/"+baseline.ID+"/disable", M{}, 409)
	tag := str(call("POST", "/tags", M{"name": "历史组件"}, 200), "id")
	draft := call("POST", "/rule-versions", M{"tag_id": tag, "name": "历史版本"}, 200)
	id := str(draft, "id")
	path := "/rule-versions/" + id
	if !flag(draft, "can_delete") {
		t.Fatal("草稿应可删除")
	}
	call("POST", path+"/disable", M{}, 409)
	point := call("POST", path+"/points", M{"code": "p", "title": "历史标准", "rule_type": "custom",
		"standard": "需留存签收记录", "severity": "major"}, 200)
	p := entity(d, u.ID, "point", str(point, "id"))
	updateEntity(d, &p, merge(unpack(p.Body), M{"contract_sources": []M{{"draft_id": uid(), "quote": "合成合同证据"}}}))
	if flag(call("POST", path+"/publish", M{}, 200), "can_delete") {
		t.Fatal("当前版本不应可删")
	}
	call("DELETE", path, M{}, 409)
	selection := M{"selections": []M{{"tag_id": tag, "version_id": id, "point_ids": []string{p.ID}, "selection_mode": "explicit"}}}
	points, versions := lockRules(d, u.ID, unpack(pack(selection)))
	if len(points) != 5 || byID(versions)[id] == nil {
		t.Fatal("缺少通用基线或选用版本")
	}
	frozen := M{"title": "原报告", "mode": "audit", "points": points, "rule_versions": versions,
		"materials": []M{}, "contracts": []M{}, "model": M{}, "review_version": indexedReviewVersion}
	op := makeOp(d, u.ID, u, "audit", "历史报告", M{})
	op.AuditID, op.Status = uid(), "interrupted"
	check(d.Save(&op))
	a := Audit{ID: op.AuditID, OwnerID: u.ID, OperationID: op.ID, Body: pack(frozen)}
	check(d.Create(&a))
	history := makeOp(d, u.ID, u, contractRuleJob, "原合同", M{"versions": versions, "points": points})
	live := call("POST", "/rule-versions", M{"tag_id": tag, "name": "新版本", "clone_from_id": id}, 200)
	livePath := "/rule-versions/" + str(live, "id")
	call("POST", livePath+"/publish", M{}, 200)
	call("DELETE", path, M{}, 409)
	if !flag(call("POST", path+"/disable", M{}, 200), "can_delete") {
		t.Fatal("已停用的历史版本应可删除")
	}
	call("POST", path+"/disable", M{}, 409)
	list := func() map[string]M {
		return byID(maps(call("GET", "/rule-versions?tag_id="+tag, nil, 200)["items"]))
	}
	before := list()
	if !flag(before[id], "can_delete") || flag(before[str(live, "id")], "can_delete") ||
		!flag(call("GET", path, nil, 200), "can_delete") {
		t.Fatal("列表及详情权限不一致")
	}
	identityRequest(t, api, "DELETE", path, M{}, other, 404)
	call("DELETE", path, M{}, 200)
	call("DELETE", path, M{}, 404)
	call("GET", path, nil, 404)
	call("GET", path+"/points", nil, 404)
	call("PUT", "/points/"+p.ID, M{"standard": "越权修改"}, 404)
	call("POST", "/rule-versions", M{"tag_id": tag, "name": "旧版克隆", "clone_from_id": id}, 404)
	if after := list(); len(after) != 1 || after[id] != nil || !flag(after[str(live, "id")], "is_latest") {
		t.Fatal("应仅移除目标版本，克隆失败不得残留空草稿")
	}
	if rows := maps(call("GET", livePath+"/points", nil, 200)["items"]); len(rows) != 1 || str(rows[0], "id") == p.ID {
		t.Fatal("新版本的独立审核点受到影响")
	}
	if pack(unpack(entity(d, u.ID, "deleted_point", p.ID).Body)) != pack(unpack(p.Body)) ||
		pack(unpack(operation(d, u.ID, history.ID).Body)) != pack(unpack(history.Body)) {
		t.Fatal("旧审核点来源或合同快照被修改")
	}
	if view := call("GET", "/audits/"+a.ID, nil, 200); byID(maps(view["rule_versions"]))[id] == nil ||
		str(byID(maps(view["points"]))[p.ID], "standard") != "需留存签收记录" {
		t.Fatal("旧报告丢失版本或审核点")
	}
	// A continuation must read the original snapshot, without looking up
	// or substituting a currently published rule in the management catalog.
	route := gin.New()
	route.Use(s.logRequest, func(c *gin.Context) {
		c.Set("actor", u)
		c.Request.Header.Set("Idempotency-Key", uid())
	})
	s.auditRoutes(route.Group("/api"))
	child := identityRequest(t, route, "POST", "/audits/"+a.ID+"/resume", M{}, "", 202)
	retry, _ := auditRow(d, u.ID, str(child, "audit_id"))
	body := unpack(retry.Body)
	if pack(body["points"]) != pack(points) || pack(body["rule_versions"]) != pack(versions) {
		t.Fatal("续核未沿用原始规则快照")
	}
	clone := call("POST", "/rule-versions", M{"tag_id": baseline.ParentID, "name": "通用新版本", "clone_from_id": baseline.ID}, 200)
	call("POST", "/rule-versions/"+str(clone, "id")+"/publish", M{}, 200)
	globalPath := "/rule-versions/" + baseline.ID
	if call("POST", globalPath+"/disable", M{}, 200)["can_delete"] != false {
		t.Fatal("历史内置通用基线应受保护")
	}
	call("DELETE", globalPath, M{}, 409)
	if len(globalPoints(d, u.ID)) != 4 {
		t.Fatal("当前通用基线丢失")
	}
}

func TestDisabledGeneralCloneDeletion(t *testing.T) {
	db := openTestDatabase(t, "AUDIT_TAG_TEST_DSN")
	if err := migrateSchema(db); err != nil {
		t.Fatal(err)
	}
	d := db.Begin()
	check(d)
	defer d.Rollback()
	u := tagTestUser(d)
	seedRules(d, u.ID)
	token := issueSession(d, u.ID, "local")
	api := (&Server{db: d, storage: t.TempDir()}).router()
	call := func(method, path string, m M, status int) M {
		t.Helper()
		return identityRequest(t, api, method, path, m, token, status)
	}
	seed := entities(d, u.ID, "version")[0]
	const versions = "/rule-versions/"
	clone := func(src, name string) string {
		return str(call("POST", "/rule-versions", M{"tag_id": seed.ParentID, "name": name, "clone_from_id": src}, 200), "id")
	}
	v2 := clone(seed.ID, "第二版")
	point := call("POST", versions+v2+"/points", M{"code": "optional", "title": "自选测试", "rule_type": "custom",
		"standard": "合成标准", "severity": "normal"}, 200)
	call("POST", versions+v2+"/publish", M{}, 200)
	selection := M{"selections": []M{{"tag_id": seed.ParentID, "version_id": v2, "point_ids": []string{str(point, "id")}}}}
	points, frozenVersions := lockRules(d, u.ID, unpack(pack(selection)))
	if len(points) != 5 || byID(frozenVersions)[v2] == nil {
		t.Fatal("第二版的四条强制规则和自选点未完整冻结")
	}
	report := deletionTestReport(d, u.ID, u)
	snapshot, _ := auditRow(d, u.ID, report.AuditID)
	check(d.Model(&snapshot).Update("body", pack(merge(unpack(snapshot.Body), M{"points": points, "rule_versions": frozenVersions}))))
	v3 := clone(v2, "第三版")
	call("POST", versions+v3+"/publish", M{}, 200)
	call("DELETE", versions+v2, M{}, 409)
	call("DELETE", versions+v3, M{}, 409)
	call("POST", versions+seed.ID+"/disable", M{}, 200)
	call("DELETE", versions+seed.ID, M{}, 409)
	if !flag(call("POST", versions+v2+"/disable", M{}, 200), "can_delete") {
		t.Fatal("原始基线和当前版本都受保护时，已停用的第二版应可删除")
	}
	// A name or page of search results cannot identify the original seed.
	second := entity(d, u.ID, "version", v2)
	check(d.Model(&second).Update("name", seed.Name))
	list := byID(maps(call("GET", "/rule-versions?tag_id="+seed.ParentID, nil, 200)["items"]))
	if flag(list[seed.ID], "can_delete") || !flag(list[v2], "can_delete") || flag(list[v3], "can_delete") {
		t.Fatal("同名版本的保护范围有误")
	}
	secondCreated := second.CreatedAt
	check(d.Model(&second).UpdateColumn("created_at", seed.CreatedAt))
	call("DELETE", versions+v2, M{}, 409)
	call("DELETE", versions+seed.ID, M{}, 409)
	check(d.Model(&second).UpdateColumn("created_at", secondCreated))
	current := entity(d, u.ID, "version", v3)
	valid := unpack(current.Body)
	updateEntity(d, &current, merge(unpack(current.Body), M{"is_latest": false}))
	call("DELETE", versions+v2, M{}, 409)
	updateEntity(d, &current, valid)
	for _, id := range []string{seed.ID, v3} {
		var mandatory Entity
		check(d.Where("owner_id=? AND kind='point' AND parent_id=? AND body->>'$.builtin'='scope'", u.ID, id).Take(&mandatory))
		body := unpack(mandatory.Body)
		updateEntity(d, &mandatory, merge(unpack(mandatory.Body), M{"rule_type": "custom"}))
		call("DELETE", versions+v2, M{}, 409)
		updateEntity(d, &mandatory, body)
	}
	call("DELETE", versions+v2, M{}, 200)
	call("GET", versions+v2, nil, 404)
	call("DELETE", versions+seed.ID, M{}, 409)
	if len(globalPoints(d, u.ID)) != 4 || len(children(d, u.ID, "point", seed.ID)) != 4 ||
		len(children(d, u.ID, "point", v3)) != 5 || str(unpack(entity(d, u.ID, "deleted_point", str(point, "id")).Body), "standard") != "合成标准" {
		t.Fatal("原始基线、当前审核点或旧版本内容受到影响")
	}
	history := call("GET", "/audits/"+report.AuditID, nil, 200)
	if str(byID(maps(history["rule_versions"]))[v2], "name") != "第二版" ||
		str(byID(maps(history["points"]))[str(point, "id")], "standard") != "合成标准" {
		t.Fatal("删除已停用的通用测试版本改变了原报告")
	}
}
