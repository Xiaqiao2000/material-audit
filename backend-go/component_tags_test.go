package main

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"sync"
	"testing"

	"gorm.io/gorm"
)

func tagTestUser(d *gorm.DB) User {
	u := User{ID: uid(), Username: "tag-" + uid(), DisplayName: "标签测试", Role: "user", Status: "active", AuthSource: "local", PasswordHash: "!"}
	check(d.Create(&u))
	return u
}

func TestComponentTagLifecycle(t *testing.T) {
	db := openTestDatabase(t, "AUDIT_TAG_TEST_DSN")
	if err := migrateSchema(db); err != nil {
		t.Fatal(err)
	}
	d := db.Begin()
	check(d)
	defer d.Rollback()
	s := Server{db: d, storage: t.TempDir()}
	u := tagTestUser(d)
	seedRules(d, u.ID)
	token := issueSession(d, u.ID, "local")
	api := s.router()
	call := func(method, path string, b M, status int) M {
		t.Helper()
		if method == "DELETE" {
			b = M{}
		}
		return identityRequest(t, api, method, path, b, token, status)
	}
	canDelete := func(m M, expected bool) {
		t.Helper()
		if got, ok := m["can_delete"].(bool); !ok || got != expected {
			t.Fatalf("can_delete=%v; want %v", m["can_delete"], expected)
		}
	}
	list := maps(call("GET", "/tags", nil, 200)["items"])
	for _, tag := range list {
		canDelete(tag, false)
		path := "/tags/" + str(tag, "id")
		if flag(tag, "is_global") {
			call("PUT", path, M{"status": "disabled"}, 422)
		} else {
			call("PUT", path, M{"name": "改名后的内置标签", "keywords": []string{"新词"}}, 200)
			call("DELETE", path, nil, 409)
			if status := str(call("GET", path, nil, 200), "status"); status != "active" {
				t.Fatal("DELETE silently disabled the tag")
			}
			canDelete(call("PUT", path, M{"status": "disabled"}, 200), false)
		}
		call("DELETE", path, nil, 409)
	}
	create := func(name string) string {
		t.Helper()
		row := call("POST", "/tags", M{"name": name, "is_global": false, "can_delete": false}, 200)
		canDelete(row, true)
		return str(row, "id")
	}
	unused := create("ES")
	canDelete(byID(maps(call("GET", "/tags", nil, 200)["items"]))[unused], true)
	call("DELETE", "/tags/"+unused, nil, 200)
	call("GET", "/tags/"+unused, nil, 404)
	fromVersion := create("Doris")
	version := str(call("POST", "/rule-versions", M{"tag_id": fromVersion, "name": "草稿"}, 200), "id")
	call("DELETE", "/rule-versions/"+version, nil, 200)
	canDelete(call("GET", "/tags/"+fromVersion, nil, 200), false)
	call("DELETE", "/tags/"+fromVersion, nil, 409)
	canDelete(call("PUT", "/tags/"+fromVersion, M{"status": "disabled", "ever_used": false}, 200), false)
	material := createEntity(d, u.ID, "material", "", "原件", M{"parse_status": "parsed"})
	fromMaterial := create("自建组件")
	call("PUT", "/materials/"+material.ID, M{"tag_ids": []string{fromMaterial}}, 200)
	call("PUT", "/materials/"+material.ID, M{"tag_ids": []string{}}, 200)
	call("DELETE", "/tags/"+fromMaterial, nil, 409)
	suggested := create("独立关键词")
	body := unpack(material.Body)
	s.suggest(d, u.ID, "独立关键词.txt", M{}, body)
	if !has(stringsOf(body["suggested_tag_ids"]), suggested) {
		t.Fatal("缺少预期的解析建议")
	}
	canDelete(call("GET", "/tags/"+suggested, nil, 200), false)
	call("DELETE", "/tags/"+suggested, nil, 409)
}

func TestComponentTagHistoricalReferences(t *testing.T) {
	db := openTestDatabase(t, "AUDIT_TAG_TEST_DSN")
	if err := migrateSchema(db); err != nil {
		t.Fatal(err)
	}
	d := db.Begin()
	check(d)
	defer d.Rollback()
	u, other := tagTestUser(d), tagTestUser(d)
	// All fixtures have the same editable name; only stable field references
	// from the same storage owner are evidence of use.
	makeTag := func() string { return createEntity(d, u.ID, "tag", "", "ES", M{"status": "active"}).ID }
	used := make([]string, 10)
	for i := range used {
		used[i] = makeTag()
	}
	free := makeTag()
	createEntity(d, u.ID, "version", used[0], "旧版规则草稿", M{})
	createEntity(d, u.ID, "material", "", "原件", M{"tag_ids": []string{used[1]}, "suggested_tag_ids": []string{used[2]}})
	check(d.Create(&Audit{ID: uid(), OwnerID: u.ID, OperationID: uid(), Body: pack(M{
		"rule_versions": []M{{"tag_id": used[3]}},
		"materials":     []M{{"tag_ids": []string{used[4]}, "suggested_tag_ids": []string{used[5]}}},
		"contracts":     []M{{"tag_ids": []string{used[6]}, "suggested_tag_ids": []string{used[7]}}},
		"notes":         free,
	})}))
	makeOp(d, u.ID, u, contractRuleJob, "草稿快照", M{"versions": []M{{"tag_id": used[8]}}})
	makeOp(d, u.ID, u, "upload", "上传快照", M{"contract_rule_options": M{"versions": []M{{"tag_id": used[9]}}}})
	createEntity(d, other.ID, "material", "", "另一工作区", M{"tag_ids": []string{free}})
	var originalCollation string
	check(d.Raw("SELECT @@collation_connection").Scan(&originalCollation))
	defer func() { check(d.Exec("SET collation_connection=?", originalCollation)) }()
	// Production tables use utf8mb4 and a client can select another
	// collation. The legacy UNION then failed with 1271 at migration time.
	for _, collation := range []string{"utf8mb4_general_ci", "utf8mb4_bin", "utf8mb4_0900_ai_ci", "latin1_swedish_ci"} {
		check(d.Exec("SET collation_connection=?", collation))
		check(d.Exec(componentTagUsageSQL))
	}
	for i, id := range used {
		if canDeleteTag(unpack(entity(d, u.ID, "tag", id).Body)) {
			t.Fatalf("旧引用 %d 遗漏", i)
		}
	}
	if !canDeleteTag(unpack(entity(d, u.ID, "tag", free).Body)) {
		t.Fatal("文字包含 ID 或另一工作区的记录误判为使用")
	}
}

func TestComponentTagConcurrentReferenceAndDelete(t *testing.T) {
	db := openTestDatabase(t, "AUDIT_TAG_TEST_DSN")
	if err := migrateSchema(db); err != nil {
		t.Fatal(err)
	}
	u := tagTestUser(db)
	t.Cleanup(func() {
		check(db.Where("user_id=?", u.ID).Delete(&Session{}))
		check(db.Where("owner_id=?", u.ID).Delete(&Entity{}))
		check(db.Delete(&u))
	})
	s := Server{db: db}
	api := s.router()
	token := issueSession(db, u.ID, "local")
	request := func(method, path string, b M) int {
		data, _ := json.Marshal(b)
		r := httptest.NewRequest(method, "https://service.invalid/api"+path, bytes.NewReader(data))
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		api.ServeHTTP(w, r)
		return w.Code
	}
	for i := 0; i < 8; i++ {
		tag := createEntity(db, u.ID, "tag", "", "自建", M{"status": "active"})
		file := createEntity(db, u.ID, "material", "", "文件", M{"tag_ids": []string{}})
		var put, del int
		var wg sync.WaitGroup
		start := make(chan struct{})
		wg.Add(2)
		go func() {
			defer wg.Done()
			<-start
			put = request("PUT", "/materials/"+file.ID, M{"tag_ids": []string{tag.ID}})
		}()
		go func() { defer wg.Done(); <-start; del = request("DELETE", "/tags/"+tag.ID, M{}) }()
		close(start)
		wg.Wait()
		hasReference := has(stringsOf(unpack(entity(db, u.ID, "material", file.ID).Body)["tag_ids"]), tag.ID)
		switch {
		case put == 200 && del == 409 && hasReference:
			if canDeleteTag(unpack(entity(db, u.ID, "tag", tag.ID).Body)) {
				t.Fatal("已建立引用但标签可删")
			}
		case put == 404 && del == 200 && !hasReference:
			var count int64
			check(db.Model(&Entity{}).Where("id=?", tag.ID).Count(&count))
			if count != 0 {
				t.Fatal("删除成功但标签仍存在")
			}
		default:
			t.Fatalf("并发事务结果异常 PUT=%d DELETE=%d reference=%t", put, del, hasReference)
		}
	}
}
