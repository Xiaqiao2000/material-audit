package main

import (
	_ "embed"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

//go:embed roles/交付材料审核.md
var deliveryRole string

//go:embed roles/整改复核.md
var rectificationRole string

func defaultAuditRole() M {
	return M{"name": "交付材料审核.md", "content": deliveryRole}
}

func builtinAuditRoles() []M {
	return []M{
		merge(defaultAuditRole(), M{"id": "builtin-delivery", "builtin": true}),
		{"id": "builtin-rectification", "name": "整改复核.md", "content": rectificationRole, "builtin": true},
	}
}

func checkedAuditRole(value any) M {
	role, _ := value.(M)
	name := strings.TrimSpace(str(role, "name"))
	if name == "" || utf8.RuneCountInString(name) > 255 || strings.ContainsAny(name, "/\\") || strings.IndexFunc(name, unicode.IsControl) >= 0 {
		invalid("请填写有效的职责文件名")
	}
	content := str(role, "content")
	if strings.TrimSpace(content) == "" || strings.ContainsRune(content, 0) || utf8.RuneCountInString(content) > 8000 {
		invalid("审核职责须为 1 至 8000 字的正文")
	}
	return M{"name": name, "content": content}
}

func (s *Server) listAuditRoles(c *gin.Context) {
	rows := builtinAuditRoles()
	for _, e := range entities(s.db, s.workspaceID(c), "audit_role") {
		rows = append(rows, M{"id": e.ID, "builtin": false, "name": e.Name, "content": str(unpack(e.Body), "content")})
	}
	ok(c, listPage(c, rows))
}

func (s *Server) saveAuditRole(c *gin.Context) {
	role := checkedAuditRole(read(c))
	name := str(role, "name")
	for _, preset := range builtinAuditRoles() {
		if strings.EqualFold(str(preset, "name"), name) {
			conflict("已有同名职责文件")
		}
	}
	owner := s.workspaceID(c)
	tx(s.db, owner, func(d *gorm.DB) {
		var count int64
		check(d.Model(&Entity{}).Where("owner_id=? AND kind=? AND name=?", owner, "audit_role", name).Count(&count))
		if count != 0 {
			conflict("已有同名职责文件")
		}
		e := createEntity(d, owner, "audit_role", "", name, M{"content": role["content"]})
		role["id"], role["builtin"] = e.ID, false
		s.logWorkspaceChange(d, who(c), "create", "audit_role", e.ID, e.Name)
	})
	ok(c, role)
}
