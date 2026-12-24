package main

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"log"
	"net"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type directoryAuthenticator interface {
	Authenticate(context.Context, string, string) (directoryIdentity, error)
}

func configuredDirectory() (directoryAuthenticator, error) {
	switch env("AUDIT_AUTH_MODE", "local") {
	case "ad":
		client, err := loadDirectoryConfig()
		if err != nil {
			return nil, err
		}
		if client == nil {
			return nil, errors.New("AD 模式需要 LDAP 连接配置")
		}
		return client, nil
	case "local":
		legacy, err := directoryLegacyEnabled()
		if err != nil {
			return nil, err
		}
		if legacy {
			return nil, errors.New("启用域控旧签名兼容需要 AUDIT_AUTH_MODE=ad")
		}
		for _, key := range []string{"LDAP_URL", "LDAP_BASE_DN", "LDAP_BIND_FORMAT", "LDAP_START_TLS", "LDAP_CA_FILE"} {
			if os.Getenv(key) != "" {
				return nil, errors.New("检测到 LDAP 配置，请显式设置 AUDIT_AUTH_MODE=ad")
			}
		}
		return nil, nil
	default:
		return nil, errors.New("AUDIT_AUTH_MODE 仅支持 local 或 ad")
	}
}

func (s *Server) authMode() string {
	if s.directory != nil {
		return "ad"
	}
	return "local"
}

func trustedProxies(raw string) ([]netip.Prefix, error) {
	var prefixes []netip.Prefix
	for _, v := range strings.FieldsFunc(raw, func(r rune) bool { return r == ',' || r == ' ' }) {
		prefix, err := netip.ParsePrefix(v)
		if err != nil {
			addr, e := netip.ParseAddr(v)
			if e != nil {
				return nil, errors.New("AUDIT_TRUSTED_PROXIES 包含无效地址")
			}
			addr = addr.Unmap()
			prefix = netip.PrefixFrom(addr, addr.BitLen())
		}
		if prefix.Bits() == 0 {
			return nil, errors.New("受信任代理须限定为受控地址")
		}
		prefixes = append(prefixes, prefix.Masked())
	}
	return prefixes, nil
}

// Only a configured immediate proxy may attest to browser-side TLS.
func (s *Server) requireLoginTransport(c *gin.Context) {
	if s.directory == nil || s.allowHTTP || c.Request.TLS != nil {
		return
	}
	scheme := c.Request.Header.Values("X-Forwarded-Proto")
	peer, _, err := net.SplitHostPort(c.Request.RemoteAddr)
	if err == nil && len(scheme) == 1 && scheme[0] == "https" {
		ip, err := netip.ParseAddr(peer)
		if err == nil {
			for _, prefix := range s.trustedIngress {
				if prefix.Contains(ip.Unmap()) {
					return
				}
			}
		}
	}
	reject(403, "https_required", "域账号登录和会话访问需要 HTTPS")
}

func denyLogin() { reject(401, "unauthenticated", "用户名或密码错误") }

func (s *Server) protectedName(name string) bool {
	return strings.EqualFold(name, "admin") || strings.EqualFold(name, s.emergencyUser) || strings.EqualFold(name, sharedWorkspaceUsername)
}

func (s *Server) login(c *gin.Context) {
	m := s.passwordBody(c)
	name, password := str(m, "username"), str(m, "password")
	method := s.authMode()
	if c.FullPath() == "/api/auth/admin/login" || (method == "ad" && strings.EqualFold(name, s.emergencyUser)) {
		method = "emergency"
	}

	// Name and source reservations also bound simultaneous attempts.
	// Only authenticated-denial outcomes charge the failure counters.
	finish, retry := s.loginLimits.begin(name, c.ClientIP())
	if finish == nil {
		c.Header("Retry-After", strconv.Itoa(max(1, int((retry+time.Second-1)/time.Second))))
		reject(429, "login_rate_limit", "尝试过于频繁，请稍后重试")
	}
	countFailure := false
	defer func() { finish(countFailure) }()
	if password == "" || name == "" || len(name) > 400 || strings.EqualFold(name, sharedWorkspaceUsername) {
		countFailure = true
		denyLogin()
	}

	var user User
	var raw string
	if method == "ad" {
		if s.protectedName(name) {
			countFailure = true
			denyLogin()
		}
		var localAdminCount int64
		check(s.db.Model(&User{}).Where("username=? AND auth_source='local' AND role='admin'", name).Count(&localAdminCount))
		if localAdminCount > 0 {
			countFailure = true
			denyLogin()
		}
		identity, err := s.directory.Authenticate(c.Request.Context(), name, password)
		if errors.Is(err, errDirectoryDenied) {
			countFailure = true
			denyLogin()
		}
		if err != nil {
			// The LDAP adapter returns only sanitized stage/category errors.
			log.Printf("directory unavailable: %s", err)
			reject(503, "directory_unavailable", "暂时无法验证域账号，请稍后重试")
		}
		must(s.db.Transaction(func(d *gorm.DB) error {
			user = s.directoryUser(d, identity)
			raw = issueSession(d, user.ID, method)
			return nil
		}))
	} else {
		if method == "emergency" && !strings.EqualFold(name, s.emergencyUser) {
			countFailure = true
			denyLogin()
		}
		q := s.db.Where("username=? AND auth_source='local'", name)
		if method == "emergency" {
			q = q.Where("role='admin'")
		}
		e := q.Take(&user).Error
		if errors.Is(e, gorm.ErrRecordNotFound) {
			countFailure = true
			denyLogin()
		}
		must(e)
		// bcrypt compares at most 72 bytes. Match the local password creation limit.
		if len(password) > 72 || !strings.EqualFold(user.Username, name) || (method == "emergency" && !strings.EqualFold(user.Username, s.emergencyUser)) || bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(password)) != nil {
			countFailure = true
			denyLogin()
		}
		tx(s.db, user.ID, func(d *gorm.DB) {
			locked := lockedUser(d, user.ID)
			if locked.PasswordHash != user.PasswordHash || locked.Status != "active" || !s.sessionAllowed(method, locked) {
				reject(401, "session_revoked", "账号状态已变更")
			}
			user = locked
			raw = issueSession(d, user.ID, method)
		})
	}
	c.Header("Cache-Control", "no-store")
	ok(c, M{"access_token": raw, "user": s.publicUser(user)})
}

// Insert first to serialize concurrent first logins against the unique username
// key, including an existing account created with another letter casing.
func (s *Server) directoryUser(d *gorm.DB, id directoryIdentity) User {
	proposed := User{ID: uid(), Username: id.Username, DisplayName: id.DisplayName, PasswordHash: "!", AuthSource: "ad", Role: "user", Status: "active"}
	check(d.Clauses(clause.OnConflict{DoNothing: true}).Create(&proposed))
	var u User
	check(d.Clauses(clause.Locking{Strength: "UPDATE"}).Where("username=?", id.Username).Take(&u))
	// Only a successful directory bind may activate an imported AD identity.
	pending := u.AuthSource == "ad" && u.Status == "pending" && u.PasswordHash == pendingCredential
	if pending {
		u.Status = "active"
	}
	if !strings.EqualFold(u.Username, id.Username) || u.ID == sharedWorkspaceID || u.Status != "active" || (u.AuthSource == "local" && u.Role == "admin") {
		denyLogin()
	}
	if pending || u.AuthSource != "ad" || u.DisplayName != id.DisplayName {
		if u.AuthSource != "ad" {
			check(d.Model(&Session{}).Where("user_id=? AND revoked=0", u.ID).Update("revoked", true))
		}
		if u.AuthSource != "ad" {
			u.Role = "user"
		}
		u.PasswordHash = "!"
		u.AuthSource = "ad"
		u.DisplayName = id.DisplayName
		check(d.Save(&u))
	}
	return u
}

func issueSession(d *gorm.DB, userID, method string) string {
	token := make([]byte, 32)
	_, err := rand.Read(token)
	must(err)
	raw := base64.RawURLEncoding.EncodeToString(token)
	now := time.Now().UTC()
	check(d.Create(&Session{TokenHash: digest([]byte(raw)), UserID: userID, AuthMethod: method, ExpiresAt: now.Add(2 * time.Hour), AbsoluteAt: now.Add(24 * time.Hour)}))
	return raw
}

func (s *Server) sessionAllowed(method string, u User) bool {
	if u.ID == sharedWorkspaceID {
		return false
	}
	switch method {
	case "local":
		return s.directory == nil && u.AuthSource == "local"
	case "ad":
		return s.directory != nil && u.AuthSource == "ad"
	case "emergency":
		return s.directory != nil && u.AuthSource == "local" && u.Role == "admin" && strings.EqualFold(u.Username, s.emergencyUser)
	}
	return false
}
