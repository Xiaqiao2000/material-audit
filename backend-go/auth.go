package main

import (
	"os"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
)

func (s *Server) workspaceMode() string {
	if s.sharedWorkspace {
		return "shared"
	}
	return "personal"
}

func (s *Server) publicUser(u User) M {
	return M{"id": u.ID, "username": u.Username, "display_name": u.DisplayName, "role": u.Role, "status": u.Status, "auth_source": u.AuthSource, "workspace_mode": s.workspaceMode()}
}
func displayName(m M) string {
	name := required(m, "display_name")
	if len([]rune(name)) > 150 {
		invalid("显示名超出 150 字符")
	}
	return name
}
func hashPassword(pw string) string {
	if len(pw) < 8 || len(pw) > 72 {
		invalid("密码应为 8 至 72 字节")
	}
	h, e := bcrypt.GenerateFromPassword([]byte(pw), bcrypt.DefaultCost)
	must(e)
	return string(h)
}
func (s *Server) bootstrap() {
	must(s.db.Transaction(func(d *gorm.DB) error {
		admins := d.Model(&User{}).Where("role = ? AND auth_source = ?", "admin", "local")
		bootstrapAdmins := admins.Session(&gorm.Session{})
		if s.directory != nil {
			bootstrapAdmins = bootstrapAdmins.Where("username=?", s.emergencyUser)
		}
		var n int64
		check(bootstrapAdmins.Count(&n))
		if n == 0 {
			pw := os.Getenv("AUDIT_ADMIN_PASSWORD")
			if pw == "" {
				panic("首次初始化本地管理员须设置 AUDIT_ADMIN_PASSWORD")
			}
			u := User{ID: uid(), Username: s.emergencyUser, DisplayName: "系统管理员", Role: "admin", Status: "active", AuthSource: "local", PasswordHash: hashPassword(pw)}
			check(d.Create(&u))
		}
		// Retire sessions issued under a previous deployment mode, including
		// when a later restart returns to that earlier mode.
		sessions := d.Model(&Session{}).Where("revoked = 0")
		if s.directory != nil {
			check(sessions.Where("auth_method NOT IN ?", []string{"ad", "emergency"}).Update("revoked", true))
		} else {
			check(sessions.Where("auth_method <> ?", "local").Update("revoked", true))
		}
		if s.sharedWorkspace {
			ensureSharedWorkspace(d)
			return nil
		}
		var uninitialized []string
		tags := d.Model(&Entity{}).Select("1").Where("owner_id = ma_users.id AND kind = ?", "tag")
		check(admins.Where("NOT EXISTS (?)", tags).Pluck("id", &uninitialized))
		for _, id := range uninitialized {
			seedRules(d, id)
		}
		return nil
	}))
}
func (s *Server) authenticate(c *gin.Context) {
	raw, ok := strings.CutPrefix(c.GetHeader("Authorization"), "Bearer ")
	if !ok || len(raw) > 256 || raw == "" {
		reject(401, "unauthenticated", "请登录")
	}
	key := digest([]byte(raw))
	var ss Session
	if e := s.db.Where("token_hash=?", key).Take(&ss).Error; e != nil {
		if e != gorm.ErrRecordNotFound {
			must(e)
		}
		reject(401, "unauthenticated", "登录凭据无效")
	}
	var u User
	check(s.db.First(&u, "id=?", ss.UserID))
	now := time.Now().UTC()
	if ss.Revoked || u.Status != "active" || !s.sessionAllowed(ss.AuthMethod, u) {
		reject(401, "session_revoked", "会话已撤销")
	}
	if !now.Before(ss.ExpiresAt) || !now.Before(ss.AbsoluteAt) {
		reject(401, "session_expired", "登录已过期")
	}
	// Background task counts alone must not keep an idle session alive.
	if c.FullPath() != "/api/ai-tasks" && ss.ExpiresAt.Sub(now) < 110*time.Minute {
		expires := now.Add(2 * time.Hour)
		if expires.After(ss.AbsoluteAt) {
			expires = ss.AbsoluteAt
		}
		check(s.db.Model(&Session{}).Where("token_hash=? AND revoked=0 AND expires_at>?", key, now).Update("expires_at", expires))
	}
	c.Set("actor", u)
	c.Set("token", key)
	c.Next()
}
func (s *Server) logout(c *gin.Context) {
	check(s.db.Model(&Session{}).Where("token_hash=?", c.GetString("token")).Update("revoked", true))
	ok(c, M{})
}
func (s *Server) profile(c *gin.Context) {
	u := who(c)
	if u.AuthSource == "ad" {
		reject(403, "directory_managed", "域账号姓名由企业目录维护")
	}
	name := displayName(read(c))
	tx(s.db, u.ID, func(d *gorm.DB) {
		check(d.Model(&u).Update("display_name", name))
		s.logWorkspaceChange(d, u, "edit", "user", u.ID, u.Username)
	})
	u.DisplayName = name
	ok(c, s.publicUser(u))
}
func (s *Server) setPassword(d *gorm.DB, id, pw string) {
	check(d.Model(&User{}).Where("id=?", id).Update("password_hash", hashPassword(pw)))
	check(d.Model(&Session{}).Where("user_id=?", id).Update("revoked", true))
}
func (s *Server) users(c *gin.Context) {
	if c.Request.Method == "GET" {
		all := []User{}
		query := s.db.Select("id,username,display_name,auth_source,status,role,created_at").Where("id <> ?", sharedWorkspaceID).Order("created_at DESC,id")
		if status := c.Query("status"); status != "" {
			query = query.Where("status=?", status)
		}
		if role := c.Query("role"); role != "" {
			query = query.Where("role=?", role)
		}
		check(query.Find(&all))
		departments := userDepartments(s.db, all)
		rows := []M{}
		for _, u := range all {
			department := departments[u.ID].Name
			if matches(u.Username+" "+u.DisplayName+" "+department, c.Query("q")) {
				rows = append(rows, merge(s.publicUser(u), M{"created_at": u.CreatedAt, "department": department}))
			}
		}
		ok(c, listPage(c, rows))
		return
	}
	if s.directory != nil {
		reject(403, "directory_managed", "成员首次通过域账号登录后自动开通")
	}
	m := s.passwordBody(c)
	role := str(m, "role")
	if role == "" {
		role = "user"
	}
	if !has([]string{"user", "manager", "admin"}, role) {
		invalid("角色无效")
	}
	name := required(m, "username")
	if strings.EqualFold(name, sharedWorkspaceUsername) {
		invalid("用户名已保留")
	}
	if len([]rune(name)) > 100 {
		invalid("用户名过长")
	}
	u := User{ID: uid(), Username: name, DisplayName: displayName(m), PasswordHash: hashPassword(str(m, "password")), Role: role, Status: "active", AuthSource: "local"}
	must(s.db.Transaction(func(d *gorm.DB) error {
		admin := lockedUser(d, who(c).ID)
		if admin.Role != "admin" || admin.Status != "active" {
			reject(403, "forbidden", "仅在用系统管理员可创建账号")
		}
		var n int64
		check(d.Model(&User{}).Where("username=?", name).Count(&n))
		if n > 0 {
			conflict("用户名已存在")
		}
		e := d.Create(&u).Error
		if duplicate(e) {
			conflict("用户名已存在")
		}
		must(e)
		seedRules(d, u.ID)
		if u.Role != "user" {
			recordRoleChange(d, admin.ID, admin, u, "")
		}
		return nil
	}))
	ok(c, s.publicUser(u))
}
func (s *Server) adminUpdate(c *gin.Context) {
	id := c.Param("id")
	if id == sharedWorkspaceID {
		absent()
	}
	resetting := strings.HasSuffix(c.FullPath(), "/reset-password")
	var m M
	if resetting {
		m = s.passwordBody(c)
	} else {
		m = read(c)
		for _, key := range []string{"password", "new_password", "old_password", "ciphertext", "client_public_key", "challenge"} {
			if _, present := m[key]; present {
				invalid("修改账号资料不接收密码，请使用重置密码接口")
			}
		}
	}
	txUsers(s.db, []string{id, s.workspaceID(c), who(c).ID}, func(d *gorm.DB, users map[string]User) {
		if admin := users[who(c).ID]; admin.Role != "admin" || admin.Status != "active" {
			reject(403, "forbidden", "仅在用系统管理员可维护用户")
		}
		u := users[id]
		if s.directory != nil && u.AuthSource == "local" && (u.Role == "admin" || s.protectedName(u.Username)) {
			reject(403, "local_admin_protected", "本地账号由部署管理员维护")
		}
		if resetting {
			if s.directory != nil || u.AuthSource == "ad" {
				reject(403, "directory_managed", "域密码由企业目录维护")
			}
			s.setPassword(d, id, str(m, "new_password"))
			if u.Status == "pending" && u.PasswordHash == pendingCredential {
				check(d.Model(&User{}).Where("id=?", id).Update("status", "active"))
			}
			return
		}
		if _, ok := m["display_name"]; ok {
			name := displayName(m)
			if u.AuthSource == "ad" && name != u.DisplayName {
				reject(403, "directory_managed", "域账号姓名由企业目录维护")
			}
			u.DisplayName = name
		}
		action := "edit"
		oldRole := u.Role
		if value, present := m["role"]; present {
			role, valid := value.(string)
			if !valid || !has([]string{"user", "manager", "admin"}, role) {
				invalid("角色无效")
			}
			if role != u.Role && (id == who(c).ID || strings.EqualFold(u.Username, s.emergencyUser)) {
				conflict("不能更改本人或部署管理员的角色")
			}
			u.Role = role
		}
		if status := str(m, "status"); status != "" {
			if status != "active" && status != "disabled" {
				invalid("账号状态无效")
			}
			if status == "disabled" && (who(c).ID == id || strings.EqualFold(u.Username, s.emergencyUser)) {
				conflict("禁止停用本人账号")
			}
			u.Status = status
			if status == "active" && u.PasswordHash == pendingCredential {
				u.Status = "pending"
			}
			action = "enable"
			if status == "disabled" {
				action = "disable"
				check(d.Model(&Session{}).Where("user_id=?", id).Update("revoked", true))
			}
		}
		check(d.Save(&u))
		if oldRole != u.Role {
			recordRoleChange(d, s.workspaceID(c), who(c), u, oldRole)
		} else {
			s.logWorkspaceChange(d, who(c), action, "user", u.ID, u.Username)
		}
	})
	ok(c, M{})
}
func recordRoleChange(d *gorm.DB, owner string, actor, user User, previous string) {
	body := M{"actor": actorSnapshot(actor), "target_id": user.ID, "action": "edit", "target_type": "user", "target_name": user.Username, "previous_role": previous, "role": user.Role}
	check(d.Create(&Operation{ID: uid(), OwnerID: owner, Type: "change", Status: "completed", Title: "变更账号角色 · " + user.Username, Body: pack(body)}))
}
func duplicate(e error) bool { return e != nil && strings.Contains(e.Error(), "1062") }
