package main

import (
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func (s *Server) approvalRoutes(r *gin.RouterGroup) {
	r.GET("/approval-projects", s.approvalProjects)
	r.GET("/approval-admin/projects", role("admin"), s.approvalProjects)
	r.GET("/approval-admin/managers", role("admin"), s.approvalManagers)
	r.PUT("/approval-projects/:id/assignment", role("admin", "manager"), s.assignApprovalProject)
	r.GET("/approval-projects/:id/exceptions", s.projectExceptions)
	r.GET("/approval-source/:kind/:id", s.approvalSource)
	r.POST("/approval-source/:kind/:id", s.approvalSource)
	r.GET("/approvals", s.approvalList)
	r.GET("/approvals/:id", s.approvalGet)
	r.POST("/approvals/:id/action", s.approvalAction)
	r.GET("/approvals/:id/files/:file/text", s.approvalFile)
	r.GET("/approvals/:id/files/:file/download", s.approvalFile)
}

func sameApprovalMode(d *gorm.DB, shared bool) *gorm.DB {
	if shared {
		return d.Where("owner_id=?", sharedWorkspaceID)
	}
	return d.Where("owner_id<>?", sharedWorkspaceID)
}

func approvalProject(d *gorm.DB, shared bool, id string, lock bool) Entity {
	q := sameApprovalMode(d, shared).Where("kind='dc_project' AND id=?", id)
	if lock {
		q = q.Clauses(clause.Locking{Strength: "UPDATE"})
	}
	var e Entity
	check(q.Take(&e))
	if e.ID != id {
		absent()
	}
	return e
}

func projectDirectoryEntry(e Entity, workspaceID string) M {
	b := unpack(e.Body)
	return merge(pick(b, "status", "manager", "manager_id", "manager_name"), M{"id": e.ID, "name": e.Name, "formal": flag(b, "formal"), "own_workspace": e.OwnerID == workspaceID})
}

func (s *Server) approvalProjects(c *gin.Context) {
	q := sameApprovalMode(s.db, s.sharedWorkspace).Where("kind='dc_project'")
	if !strings.Contains(c.FullPath(), "/approval-admin/") {
		q = q.Where("body->>'$.formal'='true'")
	}
	var rows []Entity
	check(q.Order("name,id").Find(&rows))
	res := []M{}
	owner := s.workspaceID(c)
	for _, e := range rows {
		res = append(res, projectDirectoryEntry(e, owner))
	}
	ok(c, M{"items": res})
}

func (s *Server) eligibleManager(d *gorm.DB, id string) User {
	var u User
	if id != "" {
		source := "local"
		if s.sharedWorkspace {
			source = "ad"
		}
		check(d.Where("id=? AND role='manager' AND status='active' AND auth_source=?", id, source).Limit(1).Find(&u))
	}
	return u
}
func (s *Server) approvalManagers(c *gin.Context) {
	var rows []User
	source := "local"
	if s.sharedWorkspace {
		source = "ad"
	}
	check(s.db.Select("id,username,display_name").Where("status='active' AND role='manager' AND auth_source=?", source).Order("display_name,username").Find(&rows))
	out := []M{}
	for _, u := range rows {
		out = append(out, actorSnapshot(u))
	}
	ok(c, M{"items": out})
}

func addApprovalEvent(b M, action string, actor M, note string, extra M) {
	event := M{"action": action, "actor": actor, "note": note, "at": time.Now().UTC()}
	b["history"] = append(maps(b["history"]), merge(event, extra))
}
func object(v any) M       { m, _ := v.(map[string]any); return m }
func actorID(v any) string { return str(object(v), "id") }

func (s *Server) assignApprovalProject(c *gin.Context) {
	m := read(c)
	id := c.Param("id")
	// Use the same owner lock as edits on the existing project, then serialize
	// across personal workspaces on the project row for all approval mutations.
	p := approvalProject(s.db, s.sharedWorkspace, id, false)
	var out M
	txUsers(s.db, []string{p.OwnerID, who(c).ID}, func(d *gorm.DB, users map[string]User) {
		actor := users[who(c).ID]
		if actor.Status != "active" || actor.Role != who(c).Role {
			reject(403, "forbidden", "账号权限已变更，请刷新后重试")
		}
		p = approvalProject(d, s.sharedWorkspace, id, true)
		b := unpack(p.Body)
		priorAssignment := pick(b, "manager_id", "manager_name")
		note := strings.TrimSpace(centerText(m, "note", 4000))
		manager := centerText(m, "manager_id", 32)
		title := "指派项目审批经理"
		if actor.Role != "admin" {
			if actor.Role != "manager" || manager != actor.ID || actorID(b["created_by"]) != actor.ID || p.OwnerID != s.workspaceID(c) {
				reject(403, "forbidden", "项目经理只能为本人创建的项目指派自己")
			}
			if str(b, "manager_id") != "" {
				conflict("项目已有审批经理，请刷新查看。改派须由管理员处理")
			}
			title = "项目经理自助登记"
		}
		if old := str(b, "manager_id"); old != "" && old != manager && note == "" {
			invalid("更换已指派的经理须填写改派原因")
		}
		u := s.eligibleManager(d, manager)
		if manager != "" && u.ID != manager {
			invalid("请选择在用的项目经理账号")
		}
		b["manager_id"] = u.ID
		b["manager_name"] = u.DisplayName
		b["formal"] = true
		updateEntity(d, &p, b)
		check(d.Create(&Operation{ID: uid(), OwnerID: p.OwnerID, Type: "change", Status: "completed", Title: truncateTitle(title + " · " + p.Name), Body: pack(M{"target_type": "dc_project", "target_id": p.ID, "target_name": p.Name, "actor": actorSnapshot(actor), "action": "assign", "manager_id": manager, "previous_assignment": priorAssignment, "note": note})}))
		// Approval mutations on this project already hold its row lock. A range
		// lock here would unnecessarily lock other workspaces as well.
		var open []Entity
		check(d.Where("kind='approval' AND parent_id=? AND body->>'$.status' IN ?", p.ID, openApprovalStates).Find(&open))
		for _, e := range open {
			a := unpack(e.Body)
			before := pick(a, "assignee_id", "assignee_name")
			old := str(a, "assignee_id")
			s.routeApproval(d, b, a)
			if old != str(a, "assignee_id") {
				addApprovalEvent(a, "reassign", actorSnapshot(who(c)), note, merge(pick(a, "assignee_id", "assignee_name"), M{"previous_assignment": before}))
				saveApproval(d, &e, a)
			}
		}
		out = projectDirectoryEntry(p, s.workspaceID(c))
	})
	ok(c, out)
}

var openApprovalStates = []string{"pending_assignment", "pending_approval"}

func approvalOpen(b M) bool { return has(openApprovalStates, str(b, "status")) }
func saveApproval(d *gorm.DB, e *Entity, b M) {
	b["version"] = num(b, "version", 0) + 1
	updateEntity(d, e, b)
}

func (s *Server) routeApproval(d *gorm.DB, project, a M) {
	if !approvalOpen(a) {
		return
	}
	target := s.eligibleManager(d, str(project, "manager_id"))
	if target.ID == "" {
		a["status"] = "pending_assignment"
	} else {
		a["status"] = "pending_approval"
	}
	a["assignee_id"] = target.ID
	a["assignee_name"] = target.DisplayName
}
