package main

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestDirectoryImport(t *testing.T) {
	db := openTestDatabase(t, "AUDIT_APPROVAL_TEST_DSN")
	if err := migrateSchema(db); err != nil {
		t.Fatal(err)
	}
	d := db.Begin()
	check(d)
	defer d.Rollback()
	python := os.Getenv("AUDIT_PYTHON")
	if python == "" {
		t.Skip("set AUDIT_PYTHON to the document parser interpreter")
	}
	s := Server{db: d, directory: &testEmployeeDirectory{}, sharedWorkspace: true, emergencyUser: "rescue", key: make([]byte, 32),
		python: python, parser: filepath.Join("..", "parser-py", "parser_cli.py")}
	t.Setenv("AUDIT_ADMIN_PASSWORD", fixturePass)
	s.bootstrap()
	api := s.router()
	login := func(name string, expected int) (string, M) {
		res := identityRequest(t, api, "POST", "/auth/login", M{"username": name, "password": fixturePass}, "", expected)
		return str(res, "access_token"), object(res["user"])
	}
	admin, _ := login("rescue", 200)
	member, user := login("member", 200)
	xlsx := func(rows [][]string) []byte {
		t.Helper()
		cmd := exec.Command(python, "-B", "-c", `import sys,json,io
from openpyxl import Workbook
b=Workbook()
s=b.active
s.title="人员导入"
s.append(["账号","角色","姓名","部门"])
for r in json.load(sys.stdin): s.append(r)
f=io.BytesIO()
b.save(f)
sys.stdout.buffer.write(f.getvalue())`)
		cmd.Stdin = bytes.NewReader([]byte(pack(rows)))
		data, err := cmd.Output()
		if err != nil {
			t.Fatal("cannot create in-memory workbook")
		}
		return data
	}
	submit := func(token string, data []byte, key string, confirm bool, expected int) M {
		t.Helper()
		mode := "preview"
		buf := new(bytes.Buffer)
		form := multipart.NewWriter(buf)
		if key != "" {
			mode = "commit"
			must(form.WriteField("preview_key", key))
		}
		if confirm {
			must(form.WriteField("confirm_admin", "true"))
		}
		part, err := form.CreateFormFile("file", "people.xlsx")
		must(err)
		_, err = part.Write(data)
		must(err)
		must(form.Close())
		req := httptest.NewRequest("POST", "https://service.invalid/api/admin/users/import?mode="+mode, buf)
		req.Header.Set("Content-Type", form.FormDataContentType())
		req.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		api.ServeHTTP(w, req)
		if w.Code != expected {
			t.Fatalf("import %s HTTP %d, expected %d", mode, w.Code, expected)
		}
		var res struct{ Data M }
		must(json.Unmarshal(w.Body.Bytes(), &res))
		return res.Data
	}
	bad := xlsx([][]string{{"rescue", "admin"}, {"two", "manager"}, {"TWO", "user"}, {"invalid@domain", "user"}, {"one", "unknown"}, {"admin", "user"}})
	submit(member, bad, "", false, 403)
	invalid := submit(admin, bad, "", false, 200)
	if num(invalid, "errors", 0) != 6 || invalid["preview_key"] != nil {
		t.Fatal("预览未拦截受保护账号、重复和非法输入")
	}
	good := xlsx([][]string{{"New.Mgr", "项目经理", "不可写入", "运维部"}, {"Member", "系统管理员", "忽略", "管理组"}})
	preview := submit(admin, good, "", false, 200)
	key := str(preview, "preview_key")
	if key == "" || num(preview, "created", 0) != 1 || num(preview, "updated", 0) != 1 || num(preview, "admin_changes", 0) != 1 {
		t.Fatal("预览汇总错误")
	}
	submit(admin, good, key, false, 422)
	submit(admin, bad, key, true, 409)
	list := func(q string) []M {
		return maps(identityRequest(t, api, "GET", "/admin/users?q="+q, nil, admin, 200)["items"])
	}
	if len(list("New.Mgr")) != 0 {
		t.Fatal("预览或失败提交写入数据")
	}
	memberPath := "/admin/users/" + str(user, "id")
	identityRequest(t, api, "PUT", memberPath, M{"role": "manager"}, admin, 200)
	submit(admin, good, key, true, 409)
	if len(list("New.Mgr")) != 0 {
		t.Fatal("过期预览部分写入")
	}
	key = str(submit(admin, good, "", false, 200), "preview_key")
	receipt := submit(admin, good, key, true, 200)
	submit(admin, good, key, true, 409)
	identityRequest(t, api, "GET", "/auth/me", nil, member, 401)
	_, u := login("member", 200)
	if u["role"] != "admin" || u["display_name"] != "测试员工" {
		t.Fatal("域姓名或管理员角色异常")
	}
	row := list("New.Mgr")[0]
	if row["status"] != "pending" || row["department"] != "运维部" || row["display_name"] != "" {
		t.Fatal("预授权资料不正确")
	}
	if matching := list("运维部&role=manager&status=pending"); len(matching) != 1 || matching[0]["id"] != row["id"] || len(list("运维部&role=user")) != 0 {
		t.Fatal("按部门、角色和状态筛选不正确")
	}
	if len(maps(identityRequest(t, api, "GET", "/approval-admin/managers", nil, admin, 200)["items"])) != 0 {
		t.Fatal("域认证前已获得指派资格")
	}
	path := "/admin/users/" + str(row, "id")
	identityRequest(t, api, "PUT", path, M{"status": "disabled"}, admin, 200)
	login("new.mgr", 401)
	identityRequest(t, api, "PUT", path, M{"status": "active"}, admin, 200)
	if list("New.Mgr")[0]["status"] != "pending" {
		t.Fatal("重新启用绕过了待认证状态")
	}
	identityRequest(t, api, "POST", "/auth/login", M{"username": "new.mgr", "password": "incorrect"}, "", 401)
	if list("New.Mgr")[0]["status"] != "pending" {
		t.Fatal("认证失败时激活账号")
	}
	token, u := login("NEW.MGR", 200)
	if u["role"] != "manager" || u["status"] != "active" || u["display_name"] != "测试员工" || u["id"] != row["id"] {
		t.Fatal("首次域认证未应用预授权")
	}
	if num(submit(admin, good, "", false, 200), "unchanged", 0) != 2 {
		t.Fatal("相同数据重复导入应无变更")
	}
	batch := "/records?type=change&q=" + str(receipt, "batch_id")
	changes := maps(identityRequest(t, api, "GET", batch, nil, admin, 200)["items"])
	if len(changes) != 2 || len(maps(identityRequest(t, api, "GET", batch, nil, token, 200)["items"])) != 0 {
		t.Fatal("导入批次范围或访问控制错误")
	}
	found := 0
	for _, event := range changes {
		path := "/records/" + str(event, "id")
		body := identityRequest(t, api, "GET", path, nil, admin, 200)
		if body["action"] == "import_users" {
			found++
			if body["batch_id"] == nil || body["actor"] == nil || body["role"] == nil || str(event, "retention_reason") == "" || str(body, "retention_reason") == "" {
				t.Fatal("导入审计信息不完整")
			}
			identityRequest(t, api, "DELETE", path, nil, admin, 409)
			identityRequest(t, api, "GET", path, nil, token, 404)
			identityRequest(t, api, "DELETE", path, nil, token, 404)
		}
	}
	if found != 2 {
		t.Fatal("导入审计数量错误")
	}
}
