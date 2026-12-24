package main

import (
	"strings"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

var pointFields = strings.Fields("code title standard rule_type category contract_basis requires_contract_basis severity suggestion evidence_guidance")

func (s *Server) ruleTemplate(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	c.Header("Content-Disposition", "attachment; filename=rules.xlsx")
	c.Data(200, "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet", s.workbook(c, "rules_excel.py", "template", nil))
}

type ruleImportTarget struct {
	tagID, versionID, name string
}

// A preview may append to an editable draft or create a new draft. Never
// replace existing points or promote a version as part of importing.
func (t ruleImportTarget) resolve(d *gorm.DB, owner string) (Entity, string, []Entity) {
	tag := entity(d, owner, "tag", t.tagID)
	if str(unpack(tag.Body), "status") != "active" {
		conflict("请选择启用中的组件标签")
	}
	name := t.name
	existing := []Entity{}
	if t.versionID != "" {
		v := entity(d, owner, "version", t.versionID)
		if v.ParentID != tag.ID || str(unpack(v.Body), "status") != "draft" {
			conflict("目标版本不属于所选标签或已不再是草稿，请重新选择")
		}
		name = v.Name
		existing = children(d, owner, "point", v.ID)
	} else {
		for _, v := range children(d, owner, "version", tag.ID) {
			if strings.EqualFold(strings.TrimSpace(v.Name), name) {
				conflict("该标签下已有同名版本，请更换版本名称或选择已有草稿")
			}
		}
	}
	return tag, name, existing
}

func (t ruleImportTarget) draft(d *gorm.DB, owner string) string {
	if t.versionID != "" {
		return t.versionID
	}
	markTagsUsed(d, owner, []string{t.tagID})
	return createEntity(d, owner, "version", t.tagID, t.name,
		M{"tag_id": t.tagID, "is_latest": false, "status": "draft"}).ID
}

func (t ruleImportTarget) plan(d *gorm.DB, owner string, input []M) M {
	tag, name, existing := t.resolve(d, owner)
	key := func(code string) string { return strings.ToLower(strings.TrimSpace(code)) }
	taken := map[string]bool{}
	for _, point := range existing {
		taken[key(str(unpack(point.Body), "code"))] = true
	}
	counts := map[string]int{}
	for _, row := range input {
		counts[key(str(row, "code"))]++
	}
	errors := 0
	rows := make([]M, 0, len(input))
	for _, row := range input {
		p := pick(row, pointFields...)
		p["row"] = row["row"]
		code := key(str(p, "code"))
		var issues []string
		if msg := str(row, "error"); msg != "" {
			issues = append(issues, msg)
		}
		switch {
		case code == "":
			issues = append(issues, "缺少要点编号")
		case counts[code] > 1:
			issues = append(issues, "表内编号重复")
		case taken[code]:
			issues = append(issues, "草稿已存在该编号")
		}
		if str(p, "title") == "" {
			issues = append(issues, "缺少要点标题")
		}
		if str(p, "standard") == "" {
			issues = append(issues, "缺少判定标准")
		}
		if !has([]string{"custom", "mandatory"}, str(p, "rule_type")) {
			issues = append(issues, "规则类型须为强制或自定义")
		}
		if !has([]string{"critical", "major", "normal", "info"}, str(p, "severity")) {
			issues = append(issues, "严重程度须为致命、重大、一般或提示")
		}
		if _, ok := p["requires_contract_basis"].(bool); !ok {
			issues = append(issues, "要求关联合同依据须为是或否")
		}
		if len(issues) > 0 {
			errors++
		}
		p["error"] = strings.Join(issues, "，")
		rows = append(rows, p)
	}
	return M{"tag_id": tag.ID, "tag_name": tag.Name, "version_id": t.versionID, "version_name": name,
		"existing": len(existing), "revision": digest([]byte(pack(existing))),
		"rows": rows, "errors": errors, "created": len(rows) - errors}
}

func (s *Server) importRules(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	mode := c.Query("mode")
	if mode != "preview" && mode != "commit" {
		invalid("请选择预览或确认导入")
	}
	rows, hash := s.workbookRows(c, "rules_excel.py", "tag_id", "version_id", "version_name", "preview_key")
	if len(rows) < 1 || len(rows) > 1000 {
		invalid("请填写 1 至 1000 条审核规则")
	}
	target := ruleImportTarget{tagID: c.PostForm("tag_id"), versionID: c.PostForm("version_id"), name: strings.TrimSpace(c.PostForm("version_name"))}
	if target.tagID == "" || (target.versionID == "") == (target.name == "") || utf8.RuneCountInString(target.name) > 64 {
		invalid("请选择标签和已有草稿，或填写 1 至 64 字的新版本名称")
	}
	owner, actor := s.workspaceID(c), who(c)
	const domain = "rule-import-v1"
	if mode == "preview" {
		plan := target.plan(s.db, owner, rows)
		if num(plan, "errors", 0) == 0 {
			plan["preview_key"] = s.issueImportKey(domain, actor.ID, hash, plan)
		}
		ok(c, plan)
		return
	}
	var result M
	tx(s.db, owner, func(d *gorm.DB) {
		plan := target.plan(d, owner, rows)
		if !s.validImportKey(c.PostForm("preview_key"), domain, actor.ID, hash, plan) {
			conflict("预览已过期、表格或目标草稿已变化，请重新预览")
		}
		id := target.draft(d, owner)
		for _, p := range maps(plan["rows"]) {
			b := pick(p, pointFields...)
			b["version_id"] = id
			createEntity(d, owner, "point", id, str(b, "title"), b)
		}
		s.logWorkspaceChange(d, actor, "import_rules", "version", id, str(plan, "version_name"))
		result = M{"tag_id": target.tagID, "version_id": id, "created": len(rows)}
	})
	ok(c, result)
}
