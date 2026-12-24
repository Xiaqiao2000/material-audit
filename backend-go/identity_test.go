package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

type testEmployeeDirectory struct{ calls atomic.Uint32 }

const fixturePass = " employee fixture password "

func (f *testEmployeeDirectory) Authenticate(_ context.Context, name, password string) (directoryIdentity, error) {
	f.calls.Add(1)
	if name == "outage" {
		return directoryIdentity{}, errors.New("测试目录暂不可用")
	}
	if password != fixturePass {
		return directoryIdentity{}, errDirectoryDenied
	}
	return directoryIdentity{strings.ToLower(name), "测试员工"}, nil
}

func TestDirectoryModeConfiguration(t *testing.T) {
	for _, key := range []string{"AUDIT_AUTH_MODE", "LDAP_URL", "LDAP_BASE_DN", "LDAP_BIND_FORMAT", "LDAP_START_TLS", "LDAP_CA_FILE", "LDAP_TLS_ALLOW_LEGACY_SIGNATURES"} {
		t.Setenv(key, "")
	}
	if d, e := configuredDirectory(); e != nil || d != nil {
		t.Fatal("旧部署应沿用本地登录")
	}
	t.Run("legacy signatures only in AD mode", func(t *testing.T) {
		t.Setenv("LDAP_TLS_ALLOW_LEGACY_SIGNATURES", "false")
		if d, err := configuredDirectory(); d != nil || err != nil {
			t.Fatal("disabled switch interfered with local login")
		}
		t.Setenv("LDAP_TLS_ALLOW_LEGACY_SIGNATURES", "true")
		if _, err := configuredDirectory(); err == nil {
			t.Fatal("accepted legacy directory configuration in local mode")
		}
	})
	t.Setenv("LDAP_URL", "ldaps://dc.example.invalid")
	if _, e := configuredDirectory(); e == nil {
		t.Fatal("部分 AD 配置被当作本地模式")
	}
	t.Setenv("AUDIT_AUTH_MODE", "ad")
	if _, e := configuredDirectory(); e == nil {
		t.Fatal("未拒绝缺失的 AD 配置")
	}
	t.Setenv("LDAP_BASE_DN", "OU=Staff,DC=example,DC=invalid")
	t.Setenv("LDAP_BIND_FORMAT", "{username}@example.invalid")
	if _, e := configuredDirectory(); e != nil {
		t.Fatal(e)
	}
}

func TestIdentityTransport(t *testing.T) {
	proxies, err := trustedProxies("127.0.0.1,::1/128")
	if err != nil {
		t.Fatal(err)
	}
	router := (&Server{directory: &testEmployeeDirectory{}, trustedIngress: proxies}).router()
	for _, tc := range []struct {
		remote string
		tls    bool
		proto  string
		code   int
	}{
		{"192.0.2.3:5400", false, "https", 403}, {"127.0.0.1:5400", false, "http", 403},
		{"127.0.0.1:5400", false, "https,http", 403}, {"127.0.0.1:5400", false, "https", 401},
		{"[::1]:5400", false, "https", 401}, {"192.0.2.3:5400", true, "", 401},
	} {
		r := httptest.NewRequest("GET", "/api/auth/me", nil)
		r.RemoteAddr = tc.remote
		r.Header.Set("X-Forwarded-Proto", tc.proto)
		if tc.tls {
			r.TLS = &tls.ConnectionState{}
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		if w.Code != tc.code {
			t.Errorf("TLS %v peer %s scheme %q got %d want %d", tc.tls, tc.remote, tc.proto, w.Code, tc.code)
		}
	}
}

func identityRequest(t *testing.T, h http.Handler, method, path string, body M, token string, expected int) M {
	t.Helper()
	for _, key := range []string{"password", "new_password", "old_password"} {
		if _, present := body[key]; present {
			challenge := identityRequest(t, h, "GET", "/auth/password-challenge", nil, "", 200)
			body = sealedPasswordFixture(t, challenge, method+" /api"+path, body)
			break
		}
	}
	b, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(method, "https://service.invalid/api"+path, bytes.NewReader(b))
	r.Header.Set("Content-Type", "application/json")
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != expected {
		t.Fatalf("%s %s status %d expected %d", method, path, w.Code, expected)
	}
	var payload struct{ Data M }
	if err := json.Unmarshal(w.Body.Bytes(), &payload); err != nil {
		t.Fatal("无效的 JSON 响应")
	}
	return payload.Data
}

func TestDirectoryIdentitySessions(t *testing.T) {
	db := openTestDatabase(t, "AUDIT_IDENTITY_TEST_DSN")
	var tables int
	if db.Raw("SELECT COUNT(*) FROM information_schema.tables WHERE table_schema=DATABASE()").Scan(&tables).Error != nil || tables != 0 {
		t.Fatal("dedicated empty identity database required")
	}
	if err := migrateSchema(db); err != nil {
		t.Fatal(err)
	}
	directory := &testEmployeeDirectory{}
	ad := &Server{db: db, directory: directory, sharedWorkspace: true, emergencyUser: "rescue"}
	local := &Server{db: db, emergencyUser: "rescue"}
	t.Setenv("AUDIT_ADMIN_PASSWORD", "fixture-admin-password")
	local.bootstrap()
	localAPI := local.router()
	creds := func(u, p string) M { return M{"username": u, "password": p} }
	// A deployed three-field client keeps its username inside the authenticated ciphertext.
	challenge := identityRequest(t, localAPI, "GET", "/auth/password-challenge", nil, "", 200)
	legacyLogin := sealPasswordMessage(t, challenge, M{
		"challenge": challenge["challenge"], "action": "POST /api/auth/login",
		"body": creds("rescue", "fixture-admin-password"),
	})
	oldAdmin := str(identityRequest(t, localAPI, "POST", "/auth/login", legacyLogin, "", 200), "access_token")
	identityRequest(t, localAPI, "GET", "/admin/users", nil, oldAdmin, 200)
	var oldMember User
	for _, name := range []string{"CaseMember", "Café", "OldAdmin"} {
		role := "user"
		if name == "OldAdmin" {
			role = "admin"
		}
		u := User{ID: uid(), Username: name, DisplayName: name, AuthSource: "local", PasswordHash: hashPassword("fixture-local-password"), Role: role, Status: "active"}
		if err := db.Create(&u).Error; err != nil {
			t.Fatal("fixture seed failed")
		}
		if name == "CaseMember" {
			oldMember = u
		}
	}
	oldToken := str(identityRequest(t, localAPI, "POST", "/auth/login", creds("CaseMember", "fixture-local-password"), "", 200), "access_token")
	ad.bootstrap()
	api := ad.router()
	for _, name := range []string{"admin", "RESCUE", "oLDadMin", sharedWorkspaceUsername} {
		identityRequest(t, api, "POST", "/auth/login", creds(name, fixturePass), "", 401)
	}
	identityRequest(t, api, "POST", "/auth/login", creds("person", ""), "", 401)
	if directory.calls.Load() != 0 {
		t.Fatal("保留名或空密码触发 AD 绑定")
	}
	rescueToken := str(identityRequest(t, api, "POST", "/auth/admin/login", creds("rescue", "fixture-admin-password"), "", 200), "access_token")
	identityRequest(t, api, "POST", "/auth/admin/login", creds("CaseMember", "fixture-local-password"), "", 401)
	identityRequest(t, api, "GET", "/auth/me", nil, oldAdmin, 401)
	identityRequest(t, api, "GET", "/auth/me", nil, oldToken, 401)
	identityRequest(t, localAPI, "GET", "/auth/me", nil, rescueToken, 401)
	identityRequest(t, api, "POST", "/auth/login", creds("outsider", "wrong"), "", 401)
	identityRequest(t, api, "POST", "/auth/login", creds("outage", fixturePass), "", 503)
	// MySQL's default accent-insensitive unique collation considers Cafe and
	// Café equivalent. Binding Cafe must not adopt the other person's identity.
	identityRequest(t, api, "POST", "/auth/login", creds("Cafe", fixturePass), "", 401)
	var count int64
	if db.Model(&User{}).Where("username in ?", []string{"outage", "outsider"}).Count(&count).Error != nil || count != 0 {
		t.Fatal("认证失败后生成了用户")
	}
	result := identityRequest(t, api, "POST", "/auth/login", creds("casemember", fixturePass), "", 200)
	member := str(result, "access_token")
	person := result["user"].(map[string]any)
	if str(person, "id") != oldMember.ID || str(person, "auth_source") != "ad" || str(person, "role") != "user" || str(person, "workspace_mode") != "shared" {
		t.Fatal("旧账号身份或共享权限不正确")
	}
	var adopted User
	if err := db.First(&adopted, "id=?", oldMember.ID).Error; err != nil || adopted.PasswordHash != "!" {
		t.Fatal("本地密码未退役")
	}
	identityRequest(t, localAPI, "GET", "/auth/me", nil, member, 401)
	identityRequest(t, localAPI, "GET", "/auth/me", nil, oldToken, 401)
	identityRequest(t, localAPI, "POST", "/auth/login", creds("CaseMember", "fixture-local-password"), "", 401)
	var group sync.WaitGroup
	for _, name := range []string{"NewUser", "NEWUSER", "newuser", "newUser"} {
		group.Add(1)
		go func() {
			defer group.Done()
			identityRequest(t, api, "POST", "/auth/login", creds(name, fixturePass), "", 200)
		}()
	}
	group.Wait()
	if db.Model(&User{}).Where("username=? AND auth_source='ad'", "newuser").Count(&count).Error != nil || count != 1 {
		t.Fatal("并发首次登录身份不唯一")
	}
	identityRequest(t, api, "GET", "/admin/users", nil, member, 403)
	ordinaryAdminLogin := str(identityRequest(t, api, "POST", "/auth/login", creds("rescue", "fixture-admin-password"), "", 200), "access_token")
	identityRequest(t, api, "PUT", "/admin/users/"+oldMember.ID, M{"role": "manager"}, ordinaryAdminLogin, 200)
	identityRequest(t, api, "GET", "/admin/users", nil, member, 403)
	identityRequest(t, api, "PUT", "/admin/users/"+oldMember.ID, M{"role": "admin"}, ordinaryAdminLogin, 200)
	identityRequest(t, api, "GET", "/admin/users", nil, member, 200)
	promoted := identityRequest(t, api, "POST", "/auth/login", creds("CaseMember", fixturePass), "", 200)
	if str(object(promoted["user"]), "role") != "admin" {
		t.Fatal("授权的域管理员应能从统一入口登录")
	}
	identityRequest(t, api, "GET", "/tags", nil, member, 200)
	identityRequest(t, api, "PUT", "/auth/password", M{}, member, 404)
	identityRequest(t, api, "POST", "/admin/users/"+oldMember.ID+"/reset-password", M{"new_password": "next fixture"}, rescueToken, 403)
	identityRequest(t, api, "PUT", "/admin/users/"+oldMember.ID, M{"status": "disabled"}, rescueToken, 200)
	identityRequest(t, api, "GET", "/tags", nil, member, 401)
	identityRequest(t, api, "POST", "/auth/login", creds("CaseMember", fixturePass), "", 401)
	identityRequest(t, api, "PUT", "/admin/users/"+oldMember.ID, M{"status": "active"}, rescueToken, 200)
	identityRequest(t, api, "GET", "/tags", nil, member, 401)
	member = str(identityRequest(t, api, "POST", "/auth/login", creds("CaseMember", fixturePass), "", 200), "access_token")
	identityRequest(t, api, "POST", "/auth/logout", nil, member, 200)
	identityRequest(t, api, "GET", "/auth/me", nil, member, 401)
	identityRequest(t, api, "GET", "/auth/me", nil, rescueToken, 200)
	local.bootstrap()
	ad.bootstrap()
	identityRequest(t, localAPI, "GET", "/auth/me", nil, oldAdmin, 401)
	identityRequest(t, api, "GET", "/auth/me", nil, rescueToken, 401)
}
