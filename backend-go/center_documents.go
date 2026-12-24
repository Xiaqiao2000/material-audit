package main

import (
	"net/http"
	"path/filepath"
	"strings"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

var centerDocumentExtensions = []string{".docx", ".pdf", ".txt", ".md"}

const centerDefaultPrompt = "请核对文档中的事实、日期、数量及前后表述，指出有原文依据的问题，并给出具体修改建议。"

func checkCenterProject(d *gorm.DB, o, id string) {
	if id != "" {
		p := approvalProject(d, o == sharedWorkspaceID, id, false)
		if p.OwnerID != o && !flag(unpack(p.Body), "formal") {
			absent()
		}
	}
}

// A document references its material by parent_id. Project membership is optional.
func (s *Server) newCenterDocument(c *gin.Context, d *gorm.DB, material Entity, project string) Entity {
	if !has(centerDocumentExtensions, strings.ToLower(filepath.Ext(material.Name))) {
		invalid("文档审核支持 DOCX、PDF、TXT 和 MD")
	}
	o := s.workspaceID(c)
	checkCenterProject(d, o, project)
	if len(children(d, o, "dc_document", material.ID)) != 0 {
		conflict("该资料已在文档审核列表中")
	}
	return s.saveCenterEntity(c, d, "dc_document", material.ID, "", material.Name, M{"project_id": project, "material_id": material.ID, "prompt": centerDefaultPrompt})
}

func (s *Server) uploadCenterDocument(c *gin.Context) {
	form := s.centerForm(c)
	defer form.RemoveAll()
	files := form.File["file"]
	if len(files) != 1 {
		invalid("请选择一份文档")
	}
	h := files[0]
	o, project := s.workspaceID(c), c.PostForm("project_id")
	var doc Entity
	s.centerFileTransaction(c, func(d *gorm.DB) {
		checkCenterProject(d, o, project)
		sha, size := s.centerBlob(o, h, centerDocumentExtensions)
		op := makeRequestOp(c, d, o, "upload", "上传 "+h.Filename, M{})
		info := M{"uploaded_by": actorSnapshot(who(c)), "uploaded_at": op.CreatedAt, "document_center_upload": true}
		material, action := s.assignMaterial(d, o, "", h.Filename, sha, size, "", "", "delivery", op.ID, info)
		row := M{"material_id": material.ID, "name": material.Name, "status": "queued", "action": action, "sha256": sha, "revision_id": str(unpack(material.Body), "revision_id")}
		op.Body = pack(merge(unpack(op.Body), M{"files": []M{row}}))
		check(d.Save(&op))
		doc = s.newCenterDocument(c, d, material, project)
	})
	ok(c, merge(view(doc), M{"status": "pending", "parse_status": "queued", "latest_review_id": ""}))
}

func (s *Server) linkCenterDocument(c *gin.Context) {
	m, o := read(c), s.workspaceID(c)
	var doc Entity
	var parseStatus string
	tx(s.db, o, func(d *gorm.DB) {
		material := entity(d, o, "material", required(m, "material_id"))
		parseStatus = str(unpack(material.Body), "parse_status")
		doc = s.newCenterDocument(c, d, material, centerText(m, "project_id", 32))
	})
	ok(c, merge(view(doc), M{"status": "pending", "parse_status": parseStatus, "latest_review_id": ""}))
}

// Project only list metadata from the latest visible operation, never full report bodies.
func centerDocumentRows(d *gorm.DB, o string) *gorm.DB {
	return d.Table("ma_entities AS doc").
		Joins("JOIN ma_entities AS mat ON mat.id=doc.parent_id AND mat.owner_id=doc.owner_id AND mat.kind='material'").
		Joins("LEFT JOIN ma_entities AS project ON project.id=doc.body->>'$.project_id' AND (project.owner_id=doc.owner_id OR (project.body->>'$.formal'='true' AND (project.owner_id=?)=(doc.owner_id=?))) AND project.kind='dc_project'", sharedWorkspaceID, sharedWorkspaceID).
		Joins("LEFT JOIN ma_operations AS r ON r.id=(SELECT latest.id FROM ma_operations AS latest WHERE latest.owner_id=doc.owner_id AND latest.type='doc_review' AND latest.parent_id=doc.id AND latest.deleted_at IS NULL ORDER BY latest.created_at DESC,latest.id DESC LIMIT 1)").
		Where("doc.owner_id=? AND doc.kind='dc_document'", o)
}

type centerDocumentRow struct {
	HasApproval    bool   `json:"has_approval"`
	ID             string `json:"id"`
	Name           string `json:"name"`
	MaterialID     string `json:"material_id"`
	ProjectID      string `json:"project_id"`
	ProjectName    string `json:"project_name"`
	ParseStatus    string `json:"parse_status"`
	Status         string `json:"status"`
	Conclusion     string `json:"conclusion"`
	LatestReviewID string `json:"latest_review_id"`
	Uploader       string `json:"uploader"`
}

const centerDocumentSelect = "EXISTS(SELECT 1 FROM ma_entities AS a WHERE a.owner_id=doc.owner_id AND a.kind='approval' AND a.body->>'$.operation_id'=r.id) AS has_approval, doc.id, mat.name, mat.id AS material_id, doc.body->>'$.project_id' AS project_id, COALESCE(project.name,'') AS project_name, mat.body->>'$.parse_status' AS parse_status, COALESCE(r.status,'pending') AS status, COALESCE(r.body->>'$.report.conclusion','') AS conclusion, COALESCE(r.id,'') AS latest_review_id, COALESCE(mat.body->>'$.uploaded_by.display_name','') AS uploader"

func (s *Server) centerDocuments(c *gin.Context) {
	o := s.workspaceID(c)
	q := centerDocumentRows(s.db, o)
	if search := c.Query("q"); search != "" {
		q = q.Where("LOCATE(?,mat.name)>0", search)
	}
	if p := c.Query("project_id"); p != "" {
		if p == "unassigned" {
			p = ""
		}
		q = q.Where("doc.body->>'$.project_id'=?", p)
	}
	if status := c.Query("status"); status != "" {
		q = q.Where("COALESCE(r.status,'pending')=?", status)
	}
	if v := c.Query("conclusion"); v != "" {
		q = q.Where("r.body->>'$.report.conclusion'=?", v)
	}
	p, n := pageParams(c)
	var count int64
	check(q.Count(&count))
	rows := []centerDocumentRow{}
	check(q.Select(centerDocumentSelect).Order("doc.created_at DESC,doc.id").Offset((p - 1) * n).Limit(n).Scan(&rows))
	ok(c, M{"items": rows, "total": count, "page": p, "page_size": n})
}

func (s *Server) centerDocument(c *gin.Context) {
	o, id := s.workspaceID(c), c.Param("id")
	doc := entity(s.db, o, "dc_document", id)
	var row centerDocumentRow
	check(centerDocumentRows(s.db, o).Select(centerDocumentSelect).Where("doc.id=?", id).Take(&row))
	var reviews []Operation
	check(s.db.Select("id,status,created_at").Where("owner_id=? AND type='doc_review' AND parent_id=? AND deleted_at IS NULL", o, id).Order("created_at DESC,id DESC").Find(&reviews))
	history := []M{}
	for _, op := range reviews {
		history = append(history, M{"id": op.ID, "status": op.Status, "created_at": op.CreatedAt})
	}
	out := merge(view(doc), merge(unpack(pack(row)), M{"reviews": history}))
	if row.ParseStatus == "queued" || row.ParseStatus == "parsing" {
		file := entity(s.db, o, "material", row.MaterialID)
		if pending := str(unpack(file.Body), "pending_operation_id"); pending != "" {
			out["parse_task"] = s.taskProgress(operation(s.db, o, pending))
		}
	}
	ok(c, out)
}

func (s *Server) changeCenterDocument(c *gin.Context) {
	m, o, id := read(c), s.workspaceID(c), c.Param("id")
	out := M{}
	tx(s.db, o, func(d *gorm.DB) {
		doc := entity(d, o, "dc_document", id)
		if c.Request.Method == http.MethodDelete {
			var count int64
			check(d.Model(&Operation{}).Where("owner_id=? AND type='doc_review' AND parent_id=? AND status IN ?", o, id, []string{"queued", "running"}).Count(&count))
			if count > 0 {
				conflict("文档正在审核")
			}
			check(d.Delete(&doc))
			s.logWorkspaceChange(d, who(c), "delete", "dc_document", id, doc.Name)
			return
		}
		fields := M{}
		if _, ok := m["project_id"]; ok {
			project := centerText(m, "project_id", 32)
			checkCenterProject(d, o, project)
			fields["project_id"] = project
		}
		if _, ok := m["prompt"]; ok {
			fields["prompt"] = centerText(m, "prompt", 40000)
		}
		doc = s.saveCenterEntity(c, d, "dc_document", doc.ParentID, id, doc.Name, fields)
		out = view(doc)
	})
	ok(c, out)
}

func (s *Server) submitCenterReview(c *gin.Context) {
	o, id := s.workspaceID(c), c.Param("id")
	m := read(c)
	key := c.GetHeader("Idempotency-Key")
	if key == "" || len(key) > 100 {
		invalid("缺少有效 Idempotency-Key")
	}
	key = digest([]byte(who(c).ID + ":" + key))
	scope, hash := "doc_review:"+id, digest([]byte(pack(m)))
	out := M{}
	tx(s.db, o, func(d *gorm.DB) {
		doc := entity(d, o, "dc_document", id)
		var last Submission
		check(d.Where("owner_id=? AND scope=? AND request_key=?", o, scope, key).Limit(1).Find(&last))
		if last.OperationID != "" {
			if last.Digest != hash {
				conflict("同一提交标识的请求内容已改变")
			}
			op := operation(d, o, last.OperationID)
			c.Set("operation_id", op.ID)
			c.Set("reused_operation", true)
			out = M{"id": op.ID, "status": op.Status}
			return
		}
		var activeCount int64
		check(d.Model(&Operation{}).Where("owner_id=? AND type='doc_review' AND parent_id=? AND status IN ?", o, id, []string{"queued", "running"}).Count(&activeCount))
		if activeCount > 0 {
			conflict("该文档已有审核任务")
		}
		material := entity(d, o, "material", doc.ParentID)
		source := materialView(material)
		if !has([]string{"parsed", "parsed_with_warning"}, str(source, "parse_status")) {
			conflict("请等待文档解析成功后再审核")
		}
		prompt := str(unpack(doc.Body), "prompt")
		if strings.TrimSpace(prompt) == "" {
			invalid("请先填写文档审核提示词")
		}
		model := modelSnapshot(d, o, centerText(m, "model_id", 32))
		op := makeRequestOp(c, d, o, "doc_review", "文档审核 · "+material.Name, M{"document_id": id, "project_id": str(unpack(doc.Body), "project_id"), "name": material.Name, "material_id": material.ID, "checkbox_state": selectionState(source), "checkbox_review": source["checkbox_review"], "parse_version_id": source["parse_version_id"], "sha256": source["sha256"], "prompt": prompt, "model": model, "model_name": model["name"], "stage": "queued", "done": 0, "total": 0})
		op.ParentID = id
		check(d.Save(&op))
		check(d.Create(&Submission{OwnerID: o, Scope: scope, RequestKey: key, Digest: hash, OperationID: op.ID}))
		out = M{"id": op.ID, "status": op.Status}
		c.Set("http_status", 202)
	})
	ok(c, out)
}

func documentReviewOperation(db *gorm.DB, owner, id string) Operation {
	op := operation(db, owner, id)
	if op.Type != "doc_review" || op.DeletedAt != nil {
		absent()
	}
	return op
}

func (s *Server) centerReviewView(op Operation) M {
	b := unpack(op.Body)
	if op.Status == "running" {
		if v, ok := s.modelActivity.Load(op.ID); ok {
			act := v.(*modelActivity)
			act.mu.Lock()
			act.copyIssues(b)
			act.mu.Unlock()
		}
	}
	out := merge(b, s.taskProgress(op))
	delete(out, "model")
	return out
}

func (s *Server) centerReview(c *gin.Context) {
	op := documentReviewOperation(s.db, s.workspaceID(c), c.Param("id"))
	ok(c, s.centerReviewView(op))
}

func (s *Server) centerReviewFile(c *gin.Context) {
	owner := s.workspaceID(c)
	source := unpack(documentReviewOperation(s.db, owner, c.Param("id")).Body)
	if strings.HasSuffix(c.FullPath(), "/download") {
		sha := str(source, "sha256")
		if sha == "" {
			reject(404, "snapshot_unavailable", "本次审核没有留存原件版本")
		}
		s.download(c, owner, str(source, "name"), sha)
		return
	}
	version := str(source, "parse_version_id")
	if version == "" {
		reject(404, "snapshot_unavailable", "本次审核没有留存正文版本")
	}
	ok(c, segmentPage(c, s.db, owner, version))
}
