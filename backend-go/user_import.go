package main

import (
	"strings"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

const pendingCredential = "!pending"

func (s *Server) userTemplate(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	c.Header("Content-Disposition", "attachment; filename=people.xlsx")
	c.Data(200, "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet", s.workbook(c, "people_excel.py", "template", nil))
}

func (s *Server) importUsers(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	mode := c.Query("mode")
	if mode != "preview" && mode != "commit" {
		invalid("请选择预览或确认导入")
	}
	rows, fileHash := s.workbookRows(c, "people_excel.py", "preview_key", "confirm_admin")
	if len(rows) == 0 || len(rows) > 1000 {
		invalid("请填写 1 至 1000 行人员信息")
	}
	actor := who(c)
	owner := s.workspaceID(c)
	names := []string{}
	for _, r := range rows {
		names = append(names, str(r, "username"))
	}
	var targets []User
	check(s.db.Select("id,username,display_name,auth_source,role,status").Where("username IN ?", names).Find(&targets))
	if mode == "preview" {
		plan := s.planImport(s.db, actor, rows, targets)
		if num(plan, "errors", 0) == 0 {
			plan["preview_key"] = s.issueImportKey("user-import-v1", actor.ID, fileHash, plan)
		}
		ok(c, plan)
		return
	}

	ids := []string{owner, actor.ID}
	for _, u := range targets {
		ids = append(ids, u.ID)
	}
	var out M
	txUsers(s.db, ids, func(d *gorm.DB, users map[string]User) {
		admin := users[actor.ID]
		if admin.Role != "admin" || admin.Status != "active" {
			reject(403, "forbidden", "仅在用系统管理员可导入人员")
		}
		for i, u := range targets {
			targets[i] = users[u.ID]
		}
		plan := s.planImport(d, admin, rows, targets)
		if !s.validImportKey(c.PostForm("preview_key"), "user-import-v1", actor.ID, fileHash, plan) {
			conflict("预览已过期、文件或人员信息已变化，请重新预览并确认")
		}
		if num(plan, "admin_changes", 0) > 0 && c.PostForm("confirm_admin") != "true" {
			invalid("请单独确认系统管理员权限变更")
		}
		batch := uid()
		for _, row := range maps(plan["rows"]) {
			if str(row, "action") != "unchanged" {
				s.applyImportRow(d, owner, admin, users[str(row, "id")], row, batch)
			}
		}
		out = merge(pick(plan, "created", "updated", "unchanged"), M{"batch_id": batch})
	})
	ok(c, out)
}

// Department is administrative metadata only. Each user's row lock serializes
// changes to their department, independently of their personal/shared workspace.
func userDepartments(d *gorm.DB, users []User) map[string]Entity {
	ids := []string{}
	for _, u := range users {
		ids = append(ids, u.ID)
	}
	out := map[string]Entity{}
	if len(ids) > 0 {
		var rows []Entity
		check(d.Where("kind='user_department' AND owner_id IN ?", ids).Find(&rows))
		for _, row := range rows {
			out[row.OwnerID] = row
		}
	}
	return out
}

var importRoles = map[string]string{
	"普通成员": "user", "项目经理": "manager", "系统管理员": "admin",
	"user": "user", "manager": "manager", "admin": "admin",
}

func (s *Server) planImport(d *gorm.DB, actor User, input []M, targets []User) M {
	departments := userDepartments(d, targets)
	existing := map[string]User{}
	for _, u := range targets {
		existing[strings.ToLower(u.Username)] = u
	}
	counts := map[string]int{}
	for _, r := range input {
		counts[strings.ToLower(str(r, "username"))]++
	}
	rows := []M{}
	stats := M{"created": 0, "updated": 0, "unchanged": 0, "errors": 0, "admin_changes": 0}
	for _, r := range input {
		name := str(r, "username")
		key := strings.ToLower(name)
		u := existing[key]
		dept := departments[u.ID]
		role := importRoles[str(r, "role")]
		display := str(r, "display_name")
		if s.directory != nil || display == "" {
			display = u.DisplayName
		}
		department := str(r, "department")
		if department == "" {
			department = dept.Name
		}
		message := str(r, "error")
		switch {
		case message != "":
		case name == "":
			message = "请填写账号"
		case s.protectedName(name) || u.ID == actor.ID || strings.EqualFold(name, actor.Username):
			message = "本人、应急管理员和保留账号不可导入"
		case s.directory != nil && !directoryShortName.MatchString(name):
			message = "请填写域短账号，不含域名或邮箱后缀"
		case counts[key] > 1:
			message = "表内账号重复（不区分大小写）"
		case role == "":
			message = "角色须为普通成员、项目经理或系统管理员"
		case u.ID != "" && u.AuthSource != s.authMode():
			message = "账号来源与当前登录模式不符"
		case u.Status == "disabled":
			message = "账号已停用，请先单独核实"
		case s.directory == nil && display == "":
			message = "新增本地账号必须填写姓名"
		}
		action := "updated"
		switch {
		case message != "":
			action = "errors"
		case u.ID == "":
			action = "created"
		case u.Role == role && u.DisplayName == display && dept.Name == department:
			action = "unchanged"
		}
		stats[action] = num(stats, action, 0) + 1
		if message == "" && u.Role != role && (role == "admin" || u.Role == "admin") {
			stats["admin_changes"] = num(stats, "admin_changes", 0) + 1
		}
		rows = append(rows, M{
			"row": r["row"], "id": u.ID, "username": name, "display_name": display,
			"previous_name": u.DisplayName, "previous_role": u.Role, "role": role,
			"previous_department": dept.Name, "department": department, "department_id": dept.ID,
			"status": u.Status, "error": message, "action": action,
		})
	}
	stats["rows"] = rows
	return stats
}

func (s *Server) applyImportRow(d *gorm.DB, owner string, admin, u User, row M, batch string) {
	oldRole := u.Role
	u.Role = str(row, "role")
	u.DisplayName = str(row, "display_name")
	if u.ID == "" {
		u.ID, u.Username = uid(), str(row, "username")
		u.AuthSource, u.Status, u.PasswordHash = s.authMode(), "pending", pendingCredential
		if err := d.Create(&u).Error; duplicate(err) {
			conflict("账号已被创建，请重新预览")
		} else {
			must(err)
		}
		if s.directory == nil {
			seedRules(d, u.ID)
		}
	} else {
		check(d.Save(&u))
		if oldRole != u.Role {
			check(d.Model(&Session{}).Where("user_id=? AND revoked=0", u.ID).Update("revoked", true))
		}
	}
	department := str(row, "department")
	if department != str(row, "previous_department") {
		if id := str(row, "department_id"); id != "" {
			check(d.Model(&Entity{}).Where("id=? AND owner_id=? AND kind='user_department'", id, u.ID).Update("name", department))
		} else {
			createEntity(d, u.ID, "user_department", "", department, M{})
		}
	}
	body := M{"actor": actorSnapshot(admin), "action": "import_users", "batch_id": batch, "target_type": "user",
		"target_id": u.ID, "target_name": u.Username, "previous_role": oldRole, "role": u.Role, "status": u.Status,
		"department_changed": department != str(row, "previous_department"), "row": row["row"]}
	check(d.Create(&Operation{ID: uid(), OwnerID: owner, Type: "change", Status: "completed", Title: "批量导入人员 · " + u.Username, Body: pack(body)}))
}
