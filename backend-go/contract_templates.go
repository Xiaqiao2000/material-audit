package main

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

const contractTemplateKind = "contract_template"

// Overrides reference the stable preset id as parent. Named copies stand alone.
// A restore keeps only a new revision, so future embedded defaults still apply.
func workspaceContractTemplates(d *gorm.DB, owner string) []M {
	items := contractPromptTemplates()
	presets := byID(items)
	for _, item := range items {
		item["builtin"], item["modified"] = true, false
	}
	for _, e := range entities(d, owner, contractTemplateKind) {
		body := unpack(e.Body)
		if e.ParentID == "" {
			items = append(items, M{"id": e.ID, "name": e.Name, "content": str(body, "content"),
				"builtin": false, "modified": false, "revision": body["revision"]})
			continue
		}
		if item := presets[e.ParentID]; item != nil {
			item["revision"] = body["revision"]
			if content := str(body, "content"); content != "" {
				item["content"], item["modified"] = content, true
			}
		}
	}
	// Bind open forms to one workspace and invalidate them on preset or protocol updates.
	for _, item := range items {
		item["revision"] = digest([]byte(pack([]any{owner, item["id"], item["name"], item["content"], item["revision"], contractOutputProtocol})))
	}
	return items
}

func (s *Server) contractTemplateList(d *gorm.DB, owner string) M {
	return M{"scope": s.workspaceMode(), "protocol": strings.TrimSpace(contractOutputProtocol), "items": workspaceContractTemplates(d, owner)}
}

func (s *Server) listContractTemplates(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	ok(c, s.contractTemplateList(s.db, s.workspaceID(c)))
}

func contractTemplateEdit(m M, items []M, target M) (string, M) {
	name := strings.TrimSpace(str(m, "name"))
	if name == "" || utf8.RuneCountInString(name) > 80 || strings.IndexFunc(name, unicode.IsControl) >= 0 {
		invalid("模板名称须为 1 至 80 字，不能含控制字符")
	}
	if flag(target, "builtin") && name != str(target, "name") {
		invalid("内置模板不可改名")
	}
	for _, item := range items {
		if item["id"] != target["id"] && strings.EqualFold(str(item, "name"), name) {
			conflict("已有同名模板，请更换名称")
		}
	}
	content := str(m, "content")
	checkContractContent(content)
	body := M{"revision": uid()}
	if !flag(target, "builtin") || content != str(byID(contractPromptTemplates())[str(target, "id")], "content") {
		body["content"] = content
	}
	return name, body
}

func (s *Server) changeContractTemplate(action string) gin.HandlerFunc {
	return func(c *gin.Context) {
		m, id, owner := read(c), c.Param("id"), s.workspaceID(c)
		if required(m, "scope") != s.workspaceMode() {
			conflict("工作区范围已变化，请重新加载模板")
		}
		var result M
		tx(s.db, owner, func(d *gorm.DB) {
			items := workspaceContractTemplates(d, owner)
			target := byID(items)[id]
			if action != "create" {
				if target == nil {
					absent()
				}
				if id == "custom" {
					invalid("空白自定义仅供本次填写，请另存为新模板")
				}
				if required(m, "revision") != str(target, "revision") {
					conflict("模板已更新，请重新加载后再操作")
				}
			}
			name := str(target, "name")
			var body M
			if action == "create" || action == "edit" {
				name, body = contractTemplateEdit(m, items, target)
			} else if action == "restore_default" {
				body = M{"revision": uid()}
			}
			switch {
			case action == "create":
				id = createEntity(d, owner, contractTemplateKind, "", name, body).ID
			case flag(target, "builtin"):
				if action == "delete" {
					invalid("内置模板不可删除")
				}
				var e Entity
				check(d.Where("owner_id=? AND kind=? AND parent_id=?", owner, contractTemplateKind, id).Limit(1).Find(&e))
				if e.ID == "" {
					createEntity(d, owner, contractTemplateKind, id, name, body)
				} else {
					updateEntity(d, &e, body)
				}
			default:
				if action == "restore_default" {
					invalid("仅内置模板可恢复默认")
				}
				e := entity(d, owner, contractTemplateKind, id)
				if action == "delete" {
					check(d.Delete(&e))
				} else {
					e.Name = name
					updateEntity(d, &e, body)
				}
			}
			s.logWorkspaceChange(d, who(c), action, contractTemplateKind, id, name)
			result = s.contractTemplateList(d, owner)
			result["id"] = id
		})
		ok(c, result)
	}
}
