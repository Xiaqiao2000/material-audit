package main

import (
	"bytes"
	"crypto/rand"
	"crypto/sha512"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"golang.org/x/crypto/nacl/box"
)

func sealedPasswordFixture(t *testing.T, challenge M, action string, body M) M {
	t.Helper()
	message := M{"challenge": challenge["challenge"], "action": action, "body": body}
	username, hasUsername := body["username"].(string)
	if hasUsername {
		fields := merge(M{}, body)
		delete(fields, "username")
		sum := sha512.Sum512([]byte(username))
		message["body"] = fields
		message["username_hash"] = base64.StdEncoding.EncodeToString(sum[:])
	}
	wrapped := sealPasswordMessage(t, challenge, message)
	if hasUsername {
		wrapped["username"] = username
	}
	return wrapped
}

func sealPasswordMessage(t *testing.T, challenge M, message M) M {
	t.Helper()
	nonceBytes, err := base64.StdEncoding.DecodeString(str(challenge, "challenge"))
	if err != nil || len(nonceBytes) != 24 {
		t.Fatal("invalid challenge")
	}
	nonce := [24]byte(nonceBytes)
	pubBytes, err := base64.StdEncoding.DecodeString(str(challenge, "server_public_key"))
	if err != nil || len(pubBytes) != 32 {
		t.Fatal("invalid server public key")
	}
	serverPub := [32]byte(pubBytes)
	pub, priv, err := box.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(message)
	if err != nil {
		t.Fatal(err)
	}
	cipher := box.Seal(nil, data, &nonce, &serverPub, priv)
	return M{"challenge": str(challenge, "challenge"), "client_public_key": base64.StdEncoding.EncodeToString(pub[:]), "ciphertext": base64.StdEncoding.EncodeToString(cipher)}
}

func passwordAPI(t *testing.T, handler http.Handler, method, path, raw string, status int, code string) M {
	t.Helper()
	r := httptest.NewRequest(method, path, strings.NewReader(raw))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-Forwarded-Proto", "https")
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	var reply M
	if w.Code != status || json.Unmarshal(w.Body.Bytes(), &reply) != nil || (code != "" && str(reply, "code") != code) {
		t.Fatalf("%s %s got HTTP %v (%s), expected %v (%s)", method, path, w.Code, str(reply, "code"), status, code)
	}
	if strings.HasSuffix(path, "/password-challenge") && w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("missing no-store")
	}
	data, _ := reply["data"].(M)
	return data
}

func TestPasswordEnvelopeHTTP(t *testing.T) {
	s := &Server{}
	h := s.router()
	const action = "POST /api/auth/login"
	next := func() M { return passwordAPI(t, h, "GET", "/api/auth/password-challenge", "", 200, "") }
	// The unmodified business handler will reject this empty account before accessing the DB.
	creds := M{"username": "", "password": " TEST  密码 "}
	first := next()
	again := next()
	if first["server_public_key"] != again["server_public_key"] || first["challenge"] == again["challenge"] {
		t.Fatal("key or nonce reuse error")
	}
	wrapped := sealedPasswordFixture(t, first, action, creds)
	passwordAPI(t, h, "POST", "/api/auth/login", pack(creds), 422, "password_envelope_required")
	passwordAPI(t, h, "POST", "https://service.invalid/api/auth/login", pack(creds), 401, "unauthenticated")
	passwordAPI(t, h, "POST", "/api/auth/login", pack(wrapped), 401, "unauthenticated")
	passwordAPI(t, h, "POST", "/api/auth/login", pack(wrapped), 422, "invalid_password_envelope")
	for _, wrongAction := range []string{"PUT /api/auth/login", "POST /api/auth/admin/login"} {
		p := next()
		passwordAPI(t, h, "POST", "/api/auth/login", pack(sealedPasswordFixture(t, p, wrongAction, creds)), 422, "invalid_password_envelope")
	}
	p := next()
	tampered := sealedPasswordFixture(t, p, action, creds)
	raw, _ := base64.StdEncoding.DecodeString(str(tampered, "ciphertext"))
	raw[0] ^= 1
	tampered["ciphertext"] = base64.StdEncoding.EncodeToString(raw)
	passwordAPI(t, h, "POST", "/api/auth/login", pack(tampered), 422, "invalid_password_envelope")
	passwordAPI(t, h, "POST", "/api/auth/login", pack(sealedPasswordFixture(t, p, action, creds)), 422, "invalid_password_envelope")
	wrapped = sealedPasswordFixture(t, next(), action, creds)
	wrapped["password"] = "extraneous fixture"
	passwordAPI(t, h, "POST", "/api/auth/login", pack(wrapped), 422, "invalid_password_envelope")
	passwordAPI(t, h, "POST", "https://service.invalid/api/auth/login", pack(wrapped), 422, "invalid_password_envelope")
	for _, payload := range []string{`{"challenge":"x","challenge":"y"}`, `{"password":"x"} {}`, `{"ciphertext":[]}`, `null`, `[]`} {
		passwordAPI(t, h, "POST", "/api/auth/login", payload, 422, "invalid_password_envelope")
	}
	passwordAPI(t, h, "POST", "/api/auth/login", strings.Repeat(" ", passwordRequestLimit+1), 413, "password_request_too_large")
	lowOrder := sealedPasswordFixture(t, next(), action, creds)
	lowOrder["client_public_key"] = base64.StdEncoding.EncodeToString(make([]byte, 32))
	passwordAPI(t, h, "POST", "/api/auth/login", pack(lowOrder), 422, "invalid_password_envelope")
}

func TestChallengeQuotasExpiryAndConcurrency(t *testing.T) {
	var state passwordChallenges
	now := time.Now()
	var last [24]byte
	for i := 0; i < passwordChallengePerIP; i++ {
		var issued bool
		last, _, issued = state.issue("ip1", now)
		if !issued {
			t.Fatal("unexpected early limit")
		}
	}
	if _, _, issued := state.issue("ip1", now); issued {
		t.Fatal("missed IP quota")
	}
	var used atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if state.consume(last, now) != nil {
				used.Add(1)
			}
		}()
	}
	wg.Wait()
	if used.Load() != 1 {
		t.Fatal("challenge concurrently consumed more than once")
	}
	restored, _, issued := state.issue("ip1", now)
	if !issued {
		t.Fatal("used challenge did not free capacity")
	}
	for i := passwordChallengePerIP; i < passwordChallengeLimit; i++ {
		if _, _, issued := state.issue(strconv.Itoa(i/passwordChallengePerIP), now); !issued {
			t.Fatal("unexpected early global limit")
		}
	}
	if _, _, issued := state.issue("other", now); issued {
		t.Fatal("missed global quota")
	}
	if state.consume(restored, now.Add(passwordChallengeTTL)) != nil {
		t.Fatal("expired challenge accepted")
	}
	if _, _, issued := state.issue("ip1", now.Add(passwordChallengeTTL)); !issued || len(state.issued) != 1 || len(state.byIP) != 1 {
		t.Fatal("expired reservations not reclaimed")
	}
}

func TestPasswordBodyPreservesValuesAndBindsConcreteRoute(t *testing.T) {
	s := &Server{}
	h := s.router()
	path := "/test/users/7/reset-password"
	fields := M{"username": " DOMAIN\\周 ", "old_password": "   🗝️ 旧口令。\t", "new_password": " 新口令01234：\" \n"}
	h.POST("/test/users/:id/reset-password", func(c *gin.Context) {
		if !reflect.DeepEqual(s.passwordBody(c), fields) {
			t.Error("decryption changed request fields")
		}
		ok(c, M{})
	})
	newEnvelope := func() M {
		ch := passwordAPI(t, h, "GET", "/api/auth/password-challenge", "", 200, "")
		return sealedPasswordFixture(t, ch, "POST "+path, fields)
	}
	wrapped := newEnvelope()
	if len(wrapped) != 4 || wrapped["username"] != fields["username"] {
		t.Fatal("expected the unchanged UTF-8 username alongside the three encrypted envelope fields")
	}
	passwordAPI(t, h, "POST", path, pack(wrapped), 200, "")
	passwordAPI(t, h, "POST", path, pack(wrapped), 422, "invalid_password_envelope")
	passwordAPI(t, h, "POST", "/test/users/8/reset-password", pack(newEnvelope()), 422, "invalid_password_envelope")
}

func TestPasswordEnvelopeUsernameBinding(t *testing.T) {
	s := &Server{}
	h := s.router()
	const path = "/test/bound-password"
	const name = " 计审/e\u0301 "
	const password = " \t 密码🔐\n"
	h.POST(path, func(c *gin.Context) {
		want := M{"new_password": password}
		ok(c, M{"preserved": reflect.DeepEqual(s.passwordBody(c), want)})
	})
	next := func() M { return passwordAPI(t, h, "GET", "/api/auth/password-challenge", "", 200, "") }
	noUser := sealedPasswordFixture(t, next(), "POST "+path, M{"new_password": password})
	if len(noUser) != 3 {
		t.Fatal("expected a three-field envelope for a password reset without a username")
	}
	if got := passwordAPI(t, h, "POST", path, pack(noUser), 200, ""); !flag(got, "preserved") {
		t.Fatal("a request without a username changed during decryption")
	}

	sum := sha512.Sum512([]byte(name))
	for _, tc := range []struct {
		label string
		alter func(inner, outer M)
	}{
		{"removed username", func(_, outer M) { delete(outer, "username") }},
		{"changed Unicode normalization", func(_, outer M) { outer["username"] = " 计审/é " }},
		{"trimmed username", func(_, outer M) { outer["username"] = strings.TrimSpace(name) }},
		{"null username", func(_, outer M) { outer["username"] = nil }},
		{"incorrect digest", func(inner, _ M) {
			inner["username_hash"] = base64.StdEncoding.EncodeToString(make([]byte, sha512.Size))
		}},
		{"missing digest", func(inner, _ M) { delete(inner, "username_hash") }},
		{"same username in both places", func(inner, _ M) { inner["body"].(M)["username"] = name }},
		{"legacy payload with extra outer username", func(inner, _ M) {
			delete(inner, "username_hash")
			inner["body"].(M)["username"] = name
		}},
	} {
		t.Run(tc.label, func(t *testing.T) {
			ch := next()
			inner := M{"challenge": ch["challenge"], "action": "POST " + path, "body": M{"new_password": password}, "username_hash": base64.StdEncoding.EncodeToString(sum[:])}
			outer := M{"username": name}
			tc.alter(inner, outer)
			merge(outer, sealPasswordMessage(t, ch, inner))
			passwordAPI(t, h, "POST", path, pack(outer), 422, "invalid_password_envelope")
		})
	}
}

func TestHTTPOptInPreservesDirectoryAuthenticationAndLimits(t *testing.T) {
	h := (&Server{directory: &testEmployeeDirectory{}, allowHTTP: true, emergencyUser: "rescue"}).router()
	for i := 0; i < maxAccountFailures; i++ {
		ch := passwordAPI(t, h, "GET", "/api/auth/password-challenge", "", 200, "")
		sealed := sealedPasswordFixture(t, ch, "POST /api/auth/login", M{"username": "admin", "password": " invalid 密码 "})
		passwordAPI(t, h, "POST", "/api/auth/login", pack(sealed), 401, "unauthenticated")
	}
	ch := passwordAPI(t, h, "GET", "/api/auth/password-challenge", "", 200, "")
	sealed := sealedPasswordFixture(t, ch, "POST /api/auth/login", M{"username": "admin", "password": "invalid"})
	passwordAPI(t, h, "POST", "/api/auth/login", pack(sealed), 429, "login_rate_limit")
	passwordAPI(t, h, "POST", "/api/auth/admin/login", `{"username":"rescue","password":"invalid"}`, 422, "password_envelope_required")
	for _, path := range []string{"/api/auth/me", "/api/admin/users"} {
		passwordAPI(t, h, "GET", path, "", 401, "unauthenticated")
	}
	passwordAPI(t, h, "PUT", "/api/auth/password", "{}", 404, "not_found")
	passwordAPI(t, h, "POST", "/api/admin/users/user-id/reset-password", "{}", 401, "unauthenticated")
	protected := (&Server{directory: &testEmployeeDirectory{}}).router()
	w := httptest.NewRecorder()
	protected.ServeHTTP(w, httptest.NewRequest("GET", "/api/auth/password-challenge", bytes.NewReader(nil)))
	if w.Code != 403 {
		t.Fatal("default directory HTTP transport changed")
	}
}
