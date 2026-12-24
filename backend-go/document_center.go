package main

import (
	"mime/multipart"
	"net/http"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

func (s *Server) documentCenterRoutes(biz *gin.RouterGroup) {
	r := biz.Group("/document-center")
	r.GET("/projects", s.centerProjects)
	r.POST("/projects", s.saveCenterProject)
	r.GET("/projects/:id", func(c *gin.Context) { ok(c, view(entity(s.db, s.workspaceID(c), "dc_project", c.Param("id")))) })
	r.PUT("/projects/:id", s.saveCenterProject)
	r.PATCH("/projects/:id/status", s.saveCenterProject)
	r.GET("/projects/:id/records", s.centerRecords)
	r.POST("/projects/:id/records", s.saveCenterRecord)
	r.PUT("/projects/:id/records/:record", s.saveCenterRecord)
	r.GET("/records/:id", s.centerRecord)
	r.POST("/records/:id/items", s.saveCenterItem)
	r.PUT("/records/:id/items/:item", s.saveCenterItem)
	r.POST("/items/:id/attachments", s.addCenterAttachment)
	r.GET("/attachments/:id/download", func(c *gin.Context) {
		o := s.workspaceID(c)
		e := entity(s.db, o, "dc_attachment", c.Param("id"))
		s.download(c, o, e.Name, str(unpack(e.Body), "sha256"))
	})
	r.GET("/documents", s.centerDocuments)
	r.POST("/documents", s.uploadCenterDocument)
	r.POST("/documents/link", s.linkCenterDocument)
	r.GET("/documents/:id", s.centerDocument)
	r.PUT("/documents/:id", s.changeCenterDocument)
	r.DELETE("/documents/:id", s.changeCenterDocument)
	r.POST("/documents/:id/reviews", s.submitCenterReview)
	r.GET("/reviews/:id", s.centerReview)
	r.GET("/reviews/:id/text", s.centerReviewFile)
	r.GET("/reviews/:id/download", s.centerReviewFile)
}

func centerText(m M, key string, limit int) string {
	v, present := m[key]
	if !present {
		return ""
	}
	value, ok := v.(string)
	if !ok || utf8.RuneCountInString(value) > limit {
		invalid(key + " 内容无效或过长")
	}
	return value
}

func centerChoice(m M, key, fallback string, allowed ...string) string {
	if _, ok := m[key]; !ok {
		return fallback
	}
	value := centerText(m, key, 40)
	if !has(allowed, value) {
		invalid(key + " 选项无效")
	}
	return value
}

func centerDates(b M, start, end string, mandatory bool) {
	first, last := str(b, start), str(b, end)
	for _, v := range []string{first, last} {
		if v != "" {
			if _, err := time.Parse("2006-01-02", v); err != nil {
				invalid("日期格式应为 YYYY-MM-DD")
			}
		}
	}
	if mandatory && first == "" {
		invalid("请填写实际到场日期")
	}
	if first != "" && last != "" && last < first {
		invalid("结束日期早于开始日期")
	}
}

func centerChild(d *gorm.DB, o, kind, parent, id string) Entity {
	e := entity(d, o, kind, id)
	if e.ParentID != parent {
		absent()
	}
	return e
}

// Apply validated form fields and record the actor in the same workspace transaction.
func (s *Server) saveCenterEntity(c *gin.Context, d *gorm.DB, kind, parent, id, name string, fields M) Entity {
	o, actor := s.workspaceID(c), who(c)
	fields["updated_by"] = actorSnapshot(actor)
	var e Entity
	action := "create"
	if id == "" {
		fields["created_by"] = fields["updated_by"]
		e = createEntity(d, o, kind, parent, name, fields)
	} else {
		action = "edit"
		e = centerChild(d, o, kind, parent, id)
		e.Name = name
		updateEntity(d, &e, merge(unpack(e.Body), fields))
	}
	s.logWorkspaceChange(d, actor, action, kind, e.ID, e.Name)
	return e
}

func (s *Server) centerProjects(c *gin.Context) {
	rows := []M{}
	for _, e := range entities(s.db, s.workspaceID(c), "dc_project") {
		b := view(e)
		if matches(e.Name+" "+str(b, "contract_number"), c.Query("q")) && (c.Query("status") == "" || c.Query("status") == str(b, "status")) {
			rows = append(rows, b)
		}
	}
	ok(c, listPage(c, rows))
}

func (s *Server) saveCenterProject(c *gin.Context) {
	m, o, id := read(c), s.workspaceID(c), c.Param("id")
	var e Entity
	tx(s.db, o, func(d *gorm.DB) {
		b := M{}
		if id != "" {
			b = view(entity(d, o, "dc_project", id))
		}
		if c.Request.Method == "PATCH" {
			required(m, "status")
			m = pick(m, "status")
		}
		merge(b, m)
		name := required(b, "name")
		fields := M{"status": centerChoice(b, "status", "active", "active", "stopped"), "service_frequency": centerChoice(b, "service_frequency", "", "", "weekly", "monthly", "quarterly", "semiannual", "annual", "as_needed"), "description": centerText(b, "description", 4000)}
		for _, k := range strings.Fields("contract_number client_name provider_name service_system service_location manager contract_start contract_end") {
			fields[k] = centerText(b, k, 128)
		}
		centerDates(fields, "contract_start", "contract_end", false)
		e = s.saveCenterEntity(c, d, "dc_project", "", id, name, fields)
	})
	ok(c, view(e))
}

func (s *Server) centerRecords(c *gin.Context) {
	o, id := s.workspaceID(c), c.Param("id")
	entity(s.db, o, "dc_project", id)
	rows := []M{}
	for _, e := range children(s.db, o, "dc_record", id) {
		rows = append(rows, view(e))
	}
	sort.SliceStable(rows, func(i, j int) bool { return str(rows[i], "arrival_date") > str(rows[j], "arrival_date") })
	ok(c, M{"items": rows})
}

func (s *Server) saveCenterRecord(c *gin.Context) {
	m, o, parent := read(c), s.workspaceID(c), c.Param("id")
	b := M{"service_type": centerChoice(m, "service_type", "inspection", "inspection"), "arrival_date": centerText(m, "arrival_date", 10), "departure_date": centerText(m, "departure_date", 10), "lead_person": required(m, "lead_person"), "description": centerText(m, "description", 4000), "project_id": parent}
	centerDates(b, "arrival_date", "departure_date", true)
	var e Entity
	tx(s.db, o, func(d *gorm.DB) {
		entity(d, o, "dc_project", parent)
		e = s.saveCenterEntity(c, d, "dc_record", parent, c.Param("record"), str(b, "arrival_date")+" 巡检", b)
	})
	ok(c, view(e))
}

func (s *Server) centerRecord(c *gin.Context) {
	o, id := s.workspaceID(c), c.Param("id")
	b := view(entity(s.db, o, "dc_record", id))
	items := []M{}
	for _, item := range children(s.db, o, "dc_item", id) {
		v := view(item)
		attachments := []M{}
		for _, a := range children(s.db, o, "dc_attachment", item.ID) {
			attachments = append(attachments, M{"id": a.ID, "name": a.Name})
		}
		v["attachments"] = attachments
		items = append(items, v)
	}
	b["items"] = items
	ok(c, b)
}

func (s *Server) centerForm(c *gin.Context) *multipart.Form {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, s.uploadLimit)
	if err := c.Request.ParseMultipartForm(2 << 20); err != nil || c.Request.MultipartForm == nil {
		reject(413, "invalid_upload", "上传内容无效或超出限制")
	}
	return c.Request.MultipartForm
}

// Readers hold fileMu until both blob storage and database references are committed.
func (s *Server) centerFileTransaction(c *gin.Context, f func(*gorm.DB)) {
	o := s.workspaceID(c)
	s.fileMu.RLock()
	committed := false
	defer func() {
		s.fileMu.RUnlock()
		if !committed {
			s.fileMu.Lock()
			defer s.fileMu.Unlock()
			s.sweepBlobs(o)
		}
	}()
	tx(s.db, o, f)
	committed = true
}

func (s *Server) centerBlob(o string, h *multipart.FileHeader, extensions []string) (string, int64) {
	validName(h.Filename)
	if !has(extensions, strings.ToLower(filepath.Ext(h.Filename))) {
		invalid("不支持此文件格式")
	}
	if h.Size == 0 {
		invalid("文件不能为空")
	}
	f, err := h.Open()
	must(err)
	defer f.Close()
	return s.storeBlob(o, f)
}

func (s *Server) saveAttachment(c *gin.Context, d *gorm.DB, parent string, h *multipart.FileHeader) M {
	sha, size := s.centerBlob(s.workspaceID(c), h, strings.Fields(".doc .docx .xls .xlsx .pdf .txt .md .png .jpg .jpeg .webp"))
	e := s.saveCenterEntity(c, d, "dc_attachment", parent, "", h.Filename, M{"sha256": sha, "size": size})
	return M{"id": e.ID, "name": e.Name}
}

func (s *Server) saveCenterItem(c *gin.Context) {
	parent := c.Param("id")
	m := M{}
	var files []*multipart.FileHeader
	if c.ContentType() == "multipart/form-data" {
		form := s.centerForm(c)
		defer form.RemoveAll()
		for _, k := range strings.Fields("name description result remark") {
			if v := form.Value[k]; len(v) > 0 {
				m[k] = v[0]
			}
		}
		files = form.File["files"]
		if len(files) > s.entries {
			invalid("凭证文件过多")
		}
	} else {
		m = read(c)
	}
	name := required(m, "name")
	fields := M{"description": centerText(m, "description", 4000), "result": centerChoice(m, "result", "pending", "pending", "normal", "abnormal"), "remark": centerText(m, "remark", 4000)}
	var out M
	s.centerFileTransaction(c, func(d *gorm.DB) {
		entity(d, s.workspaceID(c), "dc_record", parent)
		item := s.saveCenterEntity(c, d, "dc_item", parent, c.Param("item"), name, fields)
		for _, h := range files {
			s.saveAttachment(c, d, item.ID, h)
		}
		out = view(item)
	})
	ok(c, out)
}

func (s *Server) addCenterAttachment(c *gin.Context) {
	form := s.centerForm(c)
	defer form.RemoveAll()
	files := form.File["file"]
	if len(files) != 1 {
		invalid("请选择一份凭证")
	}
	var out M
	s.centerFileTransaction(c, func(d *gorm.DB) {
		item := entity(d, s.workspaceID(c), "dc_item", c.Param("id"))
		out = s.saveAttachment(c, d, item.ID, files[0])
	})
	ok(c, out)
}
