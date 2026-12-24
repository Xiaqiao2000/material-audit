package main

import (
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

func seedRules(d *gorm.DB, o string) {
	t := createEntity(d, o, "tag", "", "通用", M{"is_global": true, "status": "active", "keywords": []string{}})
	v := createEntity(d, o, "version", t.ID, "通用基线 v1", M{"tag_id": t.ID, "status": "published", "is_latest": true})
	for _, p := range [][]string{{"completeness", "材料齐备性", "核对所交文件、空白扫描页、无法解析附件及合同约定交付物。"}, {"timeline", "时间链", "检查材料覆盖期间、巡检和签署日期的先后顺序。"}, {"contradiction", "跨材料矛盾", "核对清单、总结和佐证文件中的对象、数值与闭环状态。"}, {"scope", "合同范围", "对照合同服务对象及验收周期，列出不属于合同范围的内容。"}} {
		createEntity(d, o, "point", v.ID, p[1], M{"title": p[1], "version_id": v.ID, "code": p[0], "builtin": p[0], "category": p[0], "standard": p[2], "severity": "major", "rule_type": "mandatory", "requires_contract_basis": p[0] == "scope", "contract_basis": "", "suggestion": "补充对应原文或更正不一致的记录。"})
	}
	for _, name := range []string{"ES", "Doris"} {
		createEntity(d, o, "tag", "", name, M{"status": "active", "is_global": false, "keywords": []string{name}})
	}
}
func (s *Server) catalogRoutes(r *gin.RouterGroup) {
	for _, item := range []struct{ path, kind string }{{"folders", "folder"}, {"tags", "tag"}, {"rule-versions", "version"}, {"models", "model"}} {
		kind := item.kind
		base := "/" + item.path
		r.GET(base, func(c *gin.Context) { s.catalog(c, kind, "list") })
		r.POST(base, func(c *gin.Context) { s.catalog(c, kind, "create") })
		r.GET(base+"/:id", func(c *gin.Context) { s.catalog(c, kind, "get") })
		r.PUT(base+"/:id", func(c *gin.Context) { s.catalog(c, kind, "edit") })
		r.DELETE(base+"/:id", func(c *gin.Context) { s.catalog(c, kind, "delete") })
	}
	r.POST("/rule-versions/:id/publish", func(c *gin.Context) { s.catalog(c, "version", "publish") })
	r.POST("/rule-versions/:id/disable", func(c *gin.Context) { s.catalog(c, "version", "disable") })
	r.GET("/rule-versions/:id/points", func(c *gin.Context) { s.catalog(c, "point", "list") })
	r.POST("/rule-versions/:id/points", func(c *gin.Context) { s.catalog(c, "point", "create") })
	r.PUT("/points/:id", func(c *gin.Context) { s.catalog(c, "point", "edit") })
	r.DELETE("/points/:id", func(c *gin.Context) { s.catalog(c, "point", "delete") })
	r.GET("/rules/mandatory", func(c *gin.Context) { ok(c, M{"items": globalPoints(s.db, s.workspaceID(c))}) })
	r.GET("/rules/import/template", s.ruleTemplate)
	r.POST("/rules/import", s.importRules)
	r.POST("/models/test", s.testModel)
	r.GET("/audit-roles", s.listAuditRoles)
	r.POST("/audit-roles", s.saveAuditRole)
}
func children(d *gorm.DB, o, kind, parent string) []Entity {
	v := []Entity{}
	check(d.Where("owner_id=? AND kind=? AND parent_id=?", o, kind, parent).Order("created_at,id").Find(&v))
	return v
}
func globalPoints(d *gorm.DB, o string) []M {
	a := []M{}
	for _, t := range entities(d, o, "tag") {
		if !flag(unpack(t.Body), "is_global") {
			continue
		}
		for _, v := range children(d, o, "version", t.ID) {
			if flag(unpack(v.Body), "is_latest") {
				for _, p := range children(d, o, "point", v.ID) {
					if str(unpack(p.Body), "rule_type") == "mandatory" {
						a = append(a, view(p))
					}
				}
			}
		}
	}
	return a
}
func publicEntity(e Entity) M {
	m := view(e)
	if e.Kind == "tag" {
		m["can_delete"] = canDeleteTag(m)
		m["is_global"] = flag(m, "is_global")
		delete(m, "ever_used")
	}
	if e.Kind == "version" {
		// Use the same parent as publication, even for older serialized data.
		m["tag_id"] = e.ParentID
	}
	if e.Kind == "model" {
		m["text_protocol"] = textProtocol(m)
		if object(m["capabilities"]) == nil {
			m["capabilities"] = M{}
		}
		if m["audit_role"] == nil {
			m["audit_role"] = defaultAuditRole()
		}
		m["has_api_key"] = str(m, "secret") != ""
		delete(m, "secret")
	}
	return m
}
func editable(d *gorm.DB, o, id string) {
	if str(unpack(entity(d, o, "version", id).Body), "status") != "draft" {
		conflict("只有草稿版本可编辑")
	}
}

func canDeleteVersion(v M, protected bool) bool {
	if flag(v, "is_latest") {
		return false
	}
	switch str(v, "status") {
	case "draft":
		return true
	case "disabled":
		return v["is_latest"] == false && !protected
	}
	return false
}

// seedRules creates the first version before the workspace becomes usable.
// Historical clones copied builtin but did not save their source version.
// Require an unambiguous first version and a distinct, active successor,
// each with all four built-in mandatory points, before retiring a clone.
func removableGlobalVersions(d *gorm.DB, owner, tag string) map[string]bool {
	versions := children(d, owner, "version", tag)
	if len(versions) < 3 || versions[0].CreatedAt.IsZero() || !versions[0].CreatedAt.Before(versions[1].CreatedAt) {
		return nil
	}
	seed := versions[0]
	original := unpack(seed.Body)
	if original["is_latest"] != false || !has([]string{"archived", "disabled"}, str(original, "status")) {
		return nil
	}
	var current string
	eligible := map[string]bool{}
	for _, v := range versions {
		b := unpack(v.Body)
		published := str(b, "status") == "published"
		if flag(b, "is_latest") != published {
			return nil
		}
		if published {
			if current != "" {
				return nil
			}
			current = v.ID
		}
		if v.ID != seed.ID && str(b, "status") == "disabled" && b["is_latest"] == false {
			eligible[v.ID] = true
		}
	}
	if current == "" || len(eligible) == 0 {
		return nil
	}
	var intact []string
	builtins := []string{"completeness", "timeline", "contradiction", "scope"}
	check(d.Model(&Entity{}).Where("owner_id=? AND kind='point' AND parent_id IN ?", owner, []string{seed.ID, current}).
		Where("body->>'$.rule_type'='mandatory' AND body->>'$.builtin' IN ?", builtins).
		Group("parent_id").Having("COUNT(DISTINCT body->>'$.builtin')=?", len(builtins)).Pluck("parent_id", &intact))
	if len(intact) != 2 {
		return nil
	}
	return eligible
}

func markVersionDeletion(d *gorm.DB, owner string, rows []M) {
	var tagIDs []string
	for _, row := range rows {
		if str(row, "status") == "disabled" {
			tagIDs = append(tagIDs, str(row, "tag_id"))
		}
	}
	components := map[string]bool{}
	var global []string
	if len(tagIDs) > 0 {
		var tags []Entity
		check(d.Where("owner_id=? AND kind='tag' AND id IN ?", owner, unique(tagIDs)).Find(&tags))
		for _, tag := range tags {
			if flag(unpack(tag.Body), "is_global") {
				global = append(global, tag.ID)
			} else {
				components[tag.ID] = true
			}
		}
	}
	var removable map[string]bool
	if len(global) == 1 {
		removable = removableGlobalVersions(d, owner, global[0])
	}
	for _, row := range rows {
		protected := !components[str(row, "tag_id")] && !removable[str(row, "id")]
		row["can_delete"] = canDeleteVersion(row, protected)
	}
}

func catalogItem(d *gorm.DB, e Entity) M {
	row := publicEntity(e)
	if e.Kind == "version" {
		markVersionDeletion(d, e.OwnerID, []M{row})
	}
	return row
}

func deleteRuleVersion(d *gorm.DB, e Entity) {
	row := catalogItem(d, e)
	if !flag(row, "can_delete") {
		conflict("仅可删除草稿或已停用的非当前版本，须保留原始通用基线及有效的后继版本")
	}
	points := d.Model(&Entity{}).Where("owner_id=? AND kind='point' AND parent_id=?", e.OwnerID, e.ID)
	if str(row, "status") == "disabled" {
		// Remove both kinds from all live queries (including cloning and
		// imports) without altering the identifiers, sources or frozen bodies.
		check(points.Update("kind", "deleted_point"))
		check(d.Model(&e).Update("kind", "deleted_version"))
		return
	}
	check(points.Delete(&Entity{}))
	check(d.Delete(&e))
}

func (s *Server) catalog(c *gin.Context, kind, action string) {
	o := s.workspaceID(c)
	id := c.Param("id")
	if action == "get" {
		ok(c, catalogItem(s.db, entity(s.db, o, kind, id)))
		return
	}
	if action == "list" {
		var arr []Entity
		if kind == "point" {
			entity(s.db, o, "version", id)
			arr = children(s.db, o, kind, id)
		} else {
			arr = entities(s.db, o, kind)
		}
		out := []M{}
		for _, e := range arr {
			if tag := c.Query("tag_id"); tag != "" && e.ParentID != tag {
				continue
			}
			if !matches(e.Name, c.Query("q")) {
				continue
			}
			out = append(out, publicEntity(e))
		}
		page := listPage(c, out)
		if kind == "version" {
			markVersionDeletion(s.db, o, maps(page["items"]))
		}
		ok(c, page)
		return
	}
	m := read(c)
	out := M{}
	tx(s.db, o, func(d *gorm.DB) {
		var e Entity
		b := M{}
		if action != "create" {
			e = entity(d, o, kind, id)
			b = unpack(e.Body)
			b["name"] = e.Name
		}
		if action == "publish" || action == "disable" {
			status := str(b, "status")
			tag := entity(d, o, "tag", e.ParentID)
			if action == "publish" {
				if status != "draft" {
					conflict("仅可发布草稿")
				}
				points := children(d, o, "point", id)
				if len(points) == 0 {
					conflict("请先添加审核点")
				}
				if flag(unpack(tag.Body), "is_global") && !slices.ContainsFunc(points, func(p Entity) bool {
					return str(unpack(p.Body), "rule_type") == "mandatory"
				}) {
					conflict("通用版本至少需要一个强制审核点")
				}
				for _, v := range children(d, o, "version", e.ParentID) {
					old := unpack(v.Body)
					if flag(old, "is_latest") {
						old["is_latest"] = false
						old["status"] = "archived"
						updateEntity(d, &v, old)
					}
				}
				b["status"] = "published"
				b["is_latest"] = true
			} else {
				if status != "published" && status != "archived" {
					conflict("仅可停用已发布或已归档的版本")
				}
				if flag(unpack(tag.Body), "is_global") && flag(b, "is_latest") {
					conflict("请先发布新的通用强制版本")
				}
				b["is_latest"] = false
				b["status"] = "disabled"
			}
			updateEntity(d, &e, b)
			out = catalogItem(d, e)
			s.logWorkspaceChange(d, who(c), action, kind, e.ID, e.Name)
			return
		}
		if action == "delete" {
			switch kind {
			case "point":
				editable(d, o, e.ParentID)
			case "tag":
				if flag(b, "is_global") {
					conflict("通用标签受保护")
				}
				if !canDeleteTag(b) {
					conflict("内置或使用过的组件标签只能停用")
				}
			case "folder":
				var counts struct{ Files, Folders int64 }
				check(d.Model(&Entity{}).Where("owner_id=? AND parent_id=? AND kind IN ?", o, e.ID, []string{"material", "folder"}).
					Select("COUNT(CASE WHEN kind='material' THEN 1 END) AS files, COUNT(CASE WHEN kind='folder' THEN 1 END) AS folders").Scan(&counts))
				if counts.Files+counts.Folders > 0 {
					message := fmt.Sprintf("当前目录直接包含 %d 个文件、%d 个子目录。请先移出这些内容，再删除目录。", counts.Files, counts.Folders)
					panic(problem{409, "conflict", message, M{"file_count": counts.Files, "subfolder_count": counts.Folders}})
				}
			}
			if kind == "version" {
				deleteRuleVersion(d, e)
			} else {
				check(d.Delete(&e))
			}
			s.logWorkspaceChange(d, who(c), action, kind, e.ID, e.Name)
			return
		}
		var keys []string
		switch kind {
		case "folder":
			keys = []string{"name", "kind", "parent_id"}
			if action == "create" {
				b["kind"] = "folder"
			}
		case "tag":
			keys = []string{"name", "keywords", "description", "status"}
			if action == "create" {
				b["status"] = "active"
				b["keywords"] = []string{}
			}
		case "version":
			keys = []string{"name"}
			if action == "create" {
				tag := entity(d, o, "tag", required(m, "tag_id"))
				e.ParentID = tag.ID
				markTagsUsed(d, o, []string{tag.ID})
				b = M{"tag_id": tag.ID, "is_latest": false, "status": "draft"}
			} else {
				editable(d, o, e.ID)
			}
		case "point":
			keys = pointFields
			if action == "create" {
				e.ParentID = id
				b["version_id"] = id
			}
			editable(d, o, e.ParentID)
			if value, present := m["evidence_guidance"]; present {
				guidance, ok := value.(string)
				guidance = strings.TrimSpace(guidance)
				if !ok || utf8.RuneCountInString(guidance) > 2000 {
					invalid("取证说明应为不超过2000字的文本")
				}
				m["evidence_guidance"] = guidance
			}
		case "model":
			b = s.modelBody(d, o, e, m)
			keys = []string{}
		}
		if kind == "point" && action == "edit" {
			if stamp, supplied := m["expected_updated_at"]; supplied && pack(stamp) != pack(e.UpdatedAt) {
				conflict("审核点已更新，请刷新草稿后重新编辑")
			}
			for _, k := range []string{"title", "standard", "category", "requires_contract_basis", "contract_basis"} {
				if val, ok := m[k]; ok && pack(val) != pack(b[k]) {
					delete(b, "builtin")
				}
			}
		}
		merge(b, pick(m, keys...))
		name := str(b, "name")
		if kind == "point" {
			name = required(b, "title")
			required(b, "code")
			if len(maps(b["contract_sources"])) > 0 {
				// Confirmed standards may be up to 4000 characters each. Merging
				// several of them must not make an otherwise valid draft uneditable.
				limit := max(4000, utf8.RuneCountInString(str(unpack(e.Body), "standard")))
				if strings.TrimSpace(centerText(b, "standard", limit)) == "" {
					invalid("请填写判定标准")
				}
			} else {
				required(b, "standard")
			}
			if !has([]string{"mandatory", "custom"}, str(b, "rule_type")) {
				invalid("规则性质无效")
			}
			if !has([]string{"critical", "major", "normal", "info"}, str(b, "severity")) {
				invalid("严重等级无效")
			}
			for _, p := range children(d, o, "point", e.ParentID) {
				if p.ID != e.ID && str(unpack(p.Body), "code") == str(b, "code") {
					conflict("同版本规则编号重复")
				}
			}
		} else {
			name = required(b, "name")
		}
		if kind == "folder" {
			if !has([]string{"folder", "collection"}, str(b, "kind")) {
				invalid("目录类型无效")
			}
			validName(name)
			if _, supplied := m["parent_id"]; supplied {
				if _, ok := m["parent_id"].(string); !ok {
					invalid("上级目录标识无效")
				}
			}
			e.ParentID = str(b, "parent_id")
			seen := map[string]bool{e.ID: true}
			for p := e.ParentID; p != ""; {
				if seen[p] {
					conflict("目录不能移入自身或存在循环的子目录")
				}
				seen[p] = true
				p = entity(d, o, "folder", p).ParentID
			}
			var count int64
			check(d.Model(&Entity{}).Where("owner_id=? AND kind='folder' AND parent_id=? AND name=? AND id<>?", o, e.ParentID, name, e.ID).Count(&count))
			if count != 0 {
				conflict("此位置已有同名目录，请更换名称或选择其他位置")
			}
		}
		if kind == "tag" && (!has([]string{"active", "disabled"}, str(b, "status")) || (flag(b, "is_global") && str(b, "status") != "active")) {
			invalid("标签状态无效")
		}
		delete(b, "name")
		if action == "create" {
			e = createEntity(d, o, kind, e.ParentID, name, b)
			if kind == "version" && str(m, "clone_from_id") != "" {
				src := entity(d, o, "version", str(m, "clone_from_id"))
				if src.ParentID != e.ParentID {
					invalid("只能克隆同一标签下的版本")
				}
				for _, p := range children(d, o, "point", src.ID) {
					vals := unpack(p.Body)
					vals["version_id"] = e.ID
					createEntity(d, o, "point", e.ID, p.Name, vals)
				}
			}
		} else {
			e.Name = name
			updateEntity(d, &e, b)
		}
		out = catalogItem(d, e)
		s.logWorkspaceChange(d, who(c), action, kind, e.ID, e.Name)
	})
	ok(c, out)
}
