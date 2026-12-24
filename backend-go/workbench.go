package main

import (
	"sort"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

type workbenchItem struct {
	ID            string    `json:"id"`
	Kind          string    `json:"kind"`
	Title         string    `json:"title"`
	ProjectID     string    `json:"project_id"`
	ProjectName   string    `json:"project_name"`
	Status        string    `json:"status"`
	UpdatedAt     time.Time `json:"updated_at"`
	Action        string    `json:"action,omitempty"`
	ScopeStage    string    `json:"scope_stage,omitempty"`
	ClauseCount   *int      `json:"clause_count,omitempty"`
	SubmitterName string    `json:"submitter_name,omitempty"`
	ReturnNote    string    `json:"return_note,omitempty"`
	DocumentID    string    `json:"document_id,omitempty"`
}

type workbenchProject struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Relation string `json:"relation"`
}

type workbenchResult struct {
	Todos       []workbenchItem    `json:"todos"`
	Submissions []workbenchItem    `json:"submissions"`
	Projects    []workbenchProject `json:"projects"`
}

type workbenchProjectInfo struct {
	ID, Name, OwnerID, CreatorID, EditorID, ManagerID string
}

func (s *Server) workbench(c *gin.Context) {
	var result workbenchResult
	must(s.db.WithContext(c.Request.Context()).Transaction(func(d *gorm.DB) error {
		result = s.workbenchData(d, who(c), s.workspaceID(c))
		return nil
	}))
	ok(c, result)
}

func (s *Server) workbenchData(d *gorm.DB, u User, owner string) workbenchResult {
	result := workbenchResult{[]workbenchItem{}, []workbenchItem{}, []workbenchProject{}}
	projects := map[string]workbenchProjectInfo{}
	managed := []string{}
	source := "local"
	if s.sharedWorkspace {
		source = "ad"
	}
	// Personal project details belong to their workspace. Only registered
	// projects may connect participants in different personal workspaces.
	var directory []workbenchProjectInfo
	check(sameApprovalMode(d.Model(&Entity{}), s.sharedWorkspace).
		Where("kind='dc_project' AND (owner_id=? OR body->>'$.formal'='true')", owner).
		Select(`id,name,owner_id,body->>'$.created_by.id' AS creator_id,body->>'$.updated_by.id' AS editor_id,
		(SELECT u.id FROM ma_users u WHERE u.id=ma_entities.body->>'$.manager_id' AND u.role='manager'
		  AND u.status='active' AND u.auth_source=?) AS manager_id`, source).Order("name,id").Scan(&directory))
	for _, p := range directory {
		projects[p.ID] = p
		if p.ManagerID == u.ID {
			managed = append(managed, p.ID)
		}
	}
	participated := map[string]bool{}
	submittedOps := s.workbenchApprovals(d, u, managed, projects, participated, &result)
	s.workbenchOperations(d, u, owner, managed, projects, submittedOps, participated, &result)
	if s.sharedWorkspace {
		// In a personal workspace all maintenance entries already belong to
		// the project owner. In AD an employee may contribute individual
		// documents, inspection records, items or attachments to a project.
		var ids []string
		check(d.Raw(`SELECT DISTINCT COALESCE(CASE e.kind
		  WHEN 'dc_project' THEN e.id
		  WHEN 'dc_document' THEN e.body->>'$.project_id' WHEN 'dc_record' THEN e.parent_id
		  WHEN 'dc_item' THEN parent.parent_id WHEN 'dc_attachment' THEN record.parent_id END,'') AS project_id
		  FROM ma_entities e LEFT JOIN ma_entities parent ON parent.id=e.parent_id AND parent.owner_id=e.owner_id
		  LEFT JOIN ma_entities record ON record.id=parent.parent_id AND record.owner_id=e.owner_id
		  WHERE e.owner_id=? AND e.kind IN ('dc_project','dc_document','dc_record','dc_item','dc_attachment')
		  AND (e.body->>'$.created_by.id'=? OR e.body->>'$.updated_by.id'=? OR e.id IN (
		    SELECT o.body->>'$.target_id' FROM ma_operations o WHERE o.owner_id=? AND o.type='change'
		    AND o.body->>'$.actor.id'=? AND o.body->>'$.action' IN ('create','edit')
		  ))`, owner, u.ID, u.ID, owner, u.ID).Scan(&ids))
		for _, id := range ids {
			participated[id] = true
		}
	}
	for _, p := range directory {
		relation := ""
		switch {
		case p.ManagerID == u.ID:
			relation = "项目经理"
		case p.CreatorID == u.ID || p.CreatorID == "" && p.OwnerID == u.ID:
			relation = "创建人"
		case participated[p.ID] || p.EditorID == u.ID:
			relation = "参与人"
		default:
			continue
		}
		result.Projects = append(result.Projects, workbenchProject{p.ID, p.Name, relation})
	}
	for _, items := range [][]workbenchItem{result.Todos, result.Submissions} {
		sort.Slice(items, func(i, j int) bool {
			if items[i].UpdatedAt.Equal(items[j].UpdatedAt) {
				return items[i].ID > items[j].ID
			}
			return items[i].UpdatedAt.After(items[j].UpdatedAt)
		})
	}
	return result
}

func (s *Server) workbenchApprovals(d *gorm.DB, u User, managed []string, projects map[string]workbenchProjectInfo, participated map[string]bool, result *workbenchResult) map[string]bool {
	visible := d.Where("body->>'$.submitter.id'=?", u.ID)
	switch u.Role {
	case "admin":
		visible = visible.Or("body->>'$.status' IN ?", openApprovalStates)
	case "manager":
		visible = visible.Or("parent_id IN ? AND body->>'$.status' IN ?", managed, openApprovalStates).
			Or("body->>'$.assignee_id'=? AND body->>'$.status' NOT IN ?", u.ID, openApprovalStates).
			Or(`EXISTS (SELECT 1 FROM JSON_TABLE(body,'$.history[*]' COLUMNS (
			   actor_id CHAR(32) PATH '$.actor.id', event_action VARCHAR(32) PATH '$.action'
			)) AS h WHERE h.actor_id=? AND h.event_action IN ('draft','approve','return','request_review'))`, u.ID)
	}
	var rows []struct {
		ID, ProjectID, Title, ProjectName, Status, ScopeStage, SubmitterID, OperationID, PreviousID string
		SubmitterName, ReturnNote, DocumentID                                                       string
		UpdatedAt                                                                                   time.Time
		Replacing                                                                                   bool
	}
	check(sameApprovalMode(d.Model(&Entity{}), s.sharedWorkspace).Where("kind='approval'").Where(visible).
		Select(`id,parent_id AS project_id,name AS title,updated_at,body->>'$.status' AS status,
		body->>'$.project_name' AS project_name,body->>'$.scope_stage' AS scope_stage,body->>'$.submitter.id' AS submitter_id,
		body->>'$.operation_id' AS operation_id,body->>'$.previous_id' AS previous_id,
		body->>'$.submitter.display_name' AS submitter_name,body->>'$.document_id' AS document_id,
		CASE WHEN body->>'$.status'='returned' THEN LEFT(body->>'$.note',120) ELSE '' END AS return_note,
		EXISTS (SELECT 1 FROM ma_operations o WHERE o.owner_id=ma_entities.owner_id AND o.status IN ('queued','running')
		  AND o.body->>'$.replaces_approval_id'=ma_entities.id) AS replacing`).Scan(&rows))
	submittedOps, replaced := map[string]bool{}, map[string]bool{}
	for _, a := range rows {
		if a.SubmitterID == u.ID {
			submittedOps[a.OperationID] = true
			replaced[a.PreviousID] = true
		}
	}
	for _, a := range rows {
		p, known := projects[a.ProjectID]
		if !known {
			continue
		}
		mine := a.SubmitterID == u.ID
		open := has(openApprovalStates, a.Status)
		item := workbenchItem{ID: a.ID, Kind: "approval", Title: a.Title, ProjectID: p.ID, ProjectName: a.ProjectName, Status: a.Status, UpdatedAt: a.UpdatedAt, ScopeStage: a.ScopeStage}
		if item.ProjectName == "" {
			item.ProjectName = p.Name
		}
		if open {
			item.Status = "pending_assignment"
			if p.ManagerID != "" {
				item.Status = "pending_approval"
			}
		}
		if mine || u.Role == "manager" {
			participated[p.ID] = true
		}
		if replaced[a.ID] {
			continue
		}
		if mine {
			item.DocumentID = a.DocumentID
			if item.Status == "returned" {
				item.ReturnNote = a.ReturnNote
			}
			result.Submissions = append(result.Submissions, item)
		}
		switch {
		case item.Status == "pending_assignment" && u.Role == "admin":
			item.Action = "assign"
		case item.Status == "pending_approval" && p.ManagerID == u.ID && !a.Replacing:
			item.Action = "decide"
			item.SubmitterName = a.SubmitterName
		case item.Status == "returned" && mine:
			item.Action = "rectify"
		default:
			continue
		}
		result.Todos = append(result.Todos, item)
	}
	return submittedOps
}

func (s *Server) workbenchOperations(d *gorm.DB, u User, owner string, managed []string, projects map[string]workbenchProjectInfo, submittedOps, participated map[string]bool, result *workbenchResult) {
	// Legacy personal rows can be attributed to their owner. The shared AD
	// storage identity never identifies the person who initiated a job.
	visible := d.Where("owner_id=? AND (body->>'$.actor.id'=? OR (owner_id=? AND COALESCE(body->>'$.actor.id','')=''))", owner, u.ID, u.ID)
	if len(managed) > 0 {
		visible = visible.Or("type=? AND parent_id IN ? AND status='completed' AND COALESCE(body->>'$.confirmed_at','')=''", contractRuleJob, managed)
	}
	var rows []struct {
		ID, OwnerID, ActorID, Type, Title, Status, AuditID, ProjectID, DocumentID, Stage, ConfirmedAt string
		UpdatedAt                                                                                     time.Time
		ClauseCount                                                                                   int
	}
	check(s.workQueue(d.Model(&Operation{})).Where("deleted_at IS NULL AND (audit_id<>'' OR type IN ?)", []string{"doc_review", contractRuleJob}).Where(visible).
		Select(`id,owner_id,body->>'$.actor.id' AS actor_id,type,title,status,audit_id,updated_at,
		CASE WHEN type='contract_rules' THEN parent_id WHEN type='doc_review' THEN body->>'$.project_id'
		  ELSE (SELECT a.body->>'$.project_id' FROM ma_audits a WHERE a.id=ma_operations.audit_id AND a.owner_id=ma_operations.owner_id) END AS project_id,
		body->>'$.document_id' AS document_id,body->>'$.stage' AS stage,body->>'$.confirmed_at' AS confirmed_at,
		COALESCE(JSON_LENGTH(body,'$.rows'),0) AS clause_count`).Scan(&rows))
	for _, op := range rows {
		mine := op.OwnerID == owner && (op.ActorID == u.ID || op.ActorID == "" && op.OwnerID == u.ID)
		p := projects[op.ProjectID]
		if mine {
			participated[p.ID] = true
		}
		if submittedOps[op.ID] {
			continue
		}
		item := workbenchItem{ID: op.ID, Title: op.Title, ProjectID: p.ID, ProjectName: p.Name, Status: op.Status, UpdatedAt: op.UpdatedAt}
		switch op.Type {
		case contractRuleJob:
			item.Kind = "contract"
			item.ClauseCount = &op.ClauseCount
			if op.Stage != "" && has([]string{"queued", "running", "completed"}, op.Status) {
				item.Status = op.Stage
			}
			if op.Status == "completed" && op.ConfirmedAt == "" && p.ManagerID == u.ID {
				todo := item
				todo.Action = "confirm"
				result.Todos = append(result.Todos, todo)
			}
		case "doc_review":
			item.Kind = "document"
			item.DocumentID = op.DocumentID
		default:
			item.Kind = "audit"
			item.ID = op.AuditID
		}
		if mine {
			result.Submissions = append(result.Submissions, item)
		}
	}
}
