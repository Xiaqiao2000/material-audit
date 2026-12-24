package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

func (s *Server) materialRoutes(r *gin.RouterGroup) {
	r.POST("/materials/upload", s.upload)
	r.POST("/materials/adopt-suggestions", s.adoptMaterialSuggestions)
	r.GET("/materials", s.materialList)
	r.GET("/materials/:id", s.materialGet)
	r.PUT("/materials/:id", s.materialChange)
	r.DELETE("/materials/:id", s.materialChange)
	r.PUT("/materials/:id/blank-pages/:page", s.reviewBlankPage)
	r.GET("/materials/:id/checkbox-review", s.listCheckboxes)
	r.GET("/materials/:id/checkbox-review/:item/preview", s.checkboxPreview)
	r.PUT("/materials/:id/checkbox-review/:item", s.decideCheckbox)
	r.POST("/materials/:id/checkbox-review/retry", s.reparse)
	r.POST("/materials/:id/reparse", s.reparse)
	r.POST("/materials/:id/pages/:page/reparse", s.reparse)
	r.GET("/materials/:id/text", s.materialText)
	r.GET("/materials/:id/download", s.materialDownload)
}
func (s *Server) blobPath(o, sha string) string {
	if len(sha) != 64 || len(o) != 32 {
		absent()
	}
	if _, e := hex.DecodeString(sha); e != nil {
		absent()
	}
	return filepath.Join(s.storage, o, "blobs", sha[:2], sha)
}
func (s *Server) storeBlob(o string, r io.Reader) (string, int64) {
	dir := filepath.Join(s.storage, o, "staging")
	must(os.MkdirAll(dir, 0700))
	f, e := os.CreateTemp(dir, "incoming-")
	must(e)
	defer os.Remove(f.Name())
	defer f.Close()
	h := sha256.New()
	n, e := io.Copy(io.MultiWriter(h, f), io.LimitReader(r, s.fileLimit+1))
	must(e)
	if n > s.fileLimit {
		reject(413, "file_too_large", "文件超出限制")
	}
	must(f.Close())
	sum := hex.EncodeToString(h.Sum(nil))
	dest := s.blobPath(o, sum)
	must(os.MkdirAll(filepath.Dir(dest), 0700))
	if _, e = os.Stat(dest); os.IsNotExist(e) {
		must(os.Rename(f.Name(), dest))
	} else {
		must(e)
	}
	return sum, n
}
func validName(n string) {
	if n == "" || n == "." || n == ".." || len([]rune(n)) > 255 || strings.ContainsAny(n, "/\\\x00\r\n") {
		invalid("文件名无效")
	}
}
func (s *Server) assignMaterial(d *gorm.DB, o, folder, name, sha string, size int64, archive, path, purpose, opid string, uploadInfo M) (Entity, string) {
	original := materialAt(d, o, folder, name, archive, path, uploadInfo)
	return s.assignOriginal(d, original, o, folder, name, sha, size, archive, path, purpose, opid, uploadInfo)
}

func materialAt(d *gorm.DB, o, folder, name, archive, path string, uploadInfo M) Entity {
	validName(name)
	var options []Entity
	check(d.Where("owner_id=? AND kind='material' AND parent_id=? AND name=?", o, folder, name).Find(&options))
	for _, cand := range options {
		data := unpack(cand.Body)
		if flag(uploadInfo, "document_center_upload") || flag(data, "document_center_upload") {
			continue
		}
		if str(data, "archive_path") == path && str(data, "archive_name") == archive {
			return cand
		}
	}
	return Entity{}
}

func (s *Server) assignOriginal(d *gorm.DB, e Entity, o, folder, name, sha string, size int64, archive, path, purpose, opid string, uploadInfo M) (Entity, string) {
	b, action := M{}, "created"
	if e.ID != "" {
		b, action = unpack(e.Body), "revised"
	}
	if pending := str(b, "pending_operation_id"); pending != "" && pending != opid {
		if archive != "" {
			return e, "busy" // A ZIP may not take over a pending member.
		}
		if str(b, "sha256") == sha || zipName(name) {
			conflict("同一份原件已有解析任务，请等待当前任务完成")
		}
	}
	if archive != "" && e.ID != "" && str(b, "sha256") == sha && num(object(b["checkbox_review"]), "confirmed", 0) > 0 {
		return e, "reused"
	}
	if e.ID != "" && str(b, "sha256") == sha && str(b, "parse_status") != "failed" && str(b, "parse_status") != "queued" && str(b, "parse_status") != "parsing" {
		retryScan := str(b, "parse_status") == "parsed_with_warning" && num(b, "char_count", -1) == 0 && num(readability(b), "pending_scan_pages", 0) > 0
		if (archive == "" && zipName(name)) || retryScan || legacySelections(name, b) {
			b["parse_status"] = "queued"
			b["pending_operation_id"] = opid
			updateEntity(d, &e, b)
		}
		return e, "reused"
	}
	if e.ID != "" && str(b, "sha256") == sha && str(b, "pending_operation_id") == opid {
		return e, "reused"
	}
	revision := str(b, "revision_id")
	if e.ID != "" && str(b, "sha256") != sha {
		hist := maps(b["revisions"])
		hist = append(hist, pick(b, "revision_id", "sha256", "parse_version_id", "size", "parse_status", "uploaded_by", "uploaded_at"))
		delete(b, "blank_page_reviews")
		delete(b, "checkbox_review")
		delete(b, "image_gaps")
		b["revisions"] = hist
		revision = ""
	}
	if revision == "" {
		revision = uid()
		merge(b, uploadInfo)
	}
	if purpose == "" {
		purpose = str(b, "purpose")
	}
	if purpose == "" {
		purpose = "delivery"
	}
	merge(b, M{"sha256": sha, "size": size, "folder_id": folder, "purpose": purpose, "archive_name": archive, "archive_path": path, "parse_status": "queued", "pending_operation_id": opid, "parse_version_id": "", "revision_id": revision, "warnings": []string{}, "pages": 0, "char_count": 0})
	if b["tag_ids"] == nil {
		b["tag_ids"] = []string{}
	}
	if e.ID == "" {
		e = createEntity(d, o, "material", folder, name, b)
	} else {
		updateEntity(d, &e, b)
	}
	return e, action
}

func manualReviewPages(warnings []string) []int {
	pages := []int{}
	seen := map[int]bool{}
	for _, warning := range warnings {
		number, detail, ok := strings.Cut(strings.TrimPrefix(warning, "第 "), " 页")
		page, err := strconv.Atoi(number)
		if !ok || !strings.HasPrefix(warning, "第 ") || err != nil || page < 1 || seen[page] {
			continue
		}
		if detail == "需要视觉模型或 OCR 识读" || strings.HasPrefix(detail, "扫描内容待人工复核") || strings.HasPrefix(detail, "解析异常") || strings.HasPrefix(detail, "复选框待核（识读）") {
			seen[page] = true
			pages = append(pages, page)
		}
	}
	sort.Ints(pages)
	return pages
}

// Use the selected revision's metadata so later reparses do not change frozen reports.
func readability(file M) M {
	pages, chars := num(file, "pages", -1), num(file, "char_count", -1)
	warnings := stringsOf(file["warnings"])
	pending := manualReviewPages(warnings)
	reason := ""
	for _, warning := range warnings {
		if strings.Contains(warning, "复选框") {
			reason = warning
			break
		}
		if strings.HasPrefix(warning, "扫描识读") || reason == "" && (strings.Contains(warning, "扫描内容待人工复核") || strings.Contains(warning, "解析异常") || strings.Contains(warning, "无法解码") || strings.Contains(warning, "未读取图片内容")) {
			reason = warning
		}
	}
	imageGaps := maps(file["image_gaps"])
	if reason == "" && len(imageGaps) > 0 {
		reason = str(imageGaps[0], "reason")
	}
	state := "unavailable"
	switch str(file, "parse_status") {
	case "queued", "parsing":
		state = "processing"
	case "parsed", "parsed_with_warning":
		switch {
		case chars == 0:
			state = "unreadable"
		case chars > 0 && (str(file, "parse_status") == "parsed_with_warning" || len(warnings) > 0 || len(imageGaps) > 0):
			state = "partial"
		case chars > 0:
			state = "readable"
		}
	}
	return M{"state": state, "pages": pages, "char_count": chars, "pending_scan_pages": len(pending), "manual_review_pages": pending, "reason": reason}
}

func manualReviewPageLabel(pages []int) string {
	parts := make([]string, len(pages))
	for i, page := range pages {
		parts[i] = strconv.Itoa(page)
	}
	if len(parts) == 0 {
		return ""
	}
	return "第 " + strings.Join(parts, "、") + " 页"
}

func fileNeedsManualReview(file M) bool {
	status := str(file, "parse_status")
	if status == "raw_only" && zipName(str(file, "name")) && len(stringsOf(file["warnings"])) == 0 {
		return false
	}
	return selectionState(file) != "complete" || len(stringsOf(file["warnings"])) > 0 || len(maps(file["image_gaps"])) > 0 || has([]string{"failed", "raw_only", "parsed_with_warning"}, status) ||
		status == "parsed" && num(file, "char_count", -1) == 0
}

func materialView(e Entity) M {
	b := view(e)
	exposeSelections(b)
	delete(b, "pending_operation_id")
	if purpose := str(b, "purpose"); has([]string{"contract", "supplement"}, purpose) {
		b["suggested_purpose"] = purpose
	}
	b["readability"] = readability(b)
	return b
}

// Only the live library needs the task link. Do not copy it into audit snapshots.
func (s *Server) liveMaterialView(e Entity) M {
	file := materialView(e)
	if has([]string{"queued", "parsing"}, str(file, "parse_status")) {
		file["parse_operation_id"] = str(unpack(e.Body), "pending_operation_id")
	} else if zipName(e.Name) {
		// Keep the operation visible while its final receipts are being recorded.
		s.parseProgress.Range(func(key, value any) bool {
			if value.(parseProgress).MaterialID != e.ID {
				return true
			}
			file["parse_operation_id"] = key
			return false
		})
	}
	return file
}

func folderPath(d *gorm.DB, o, folder, path string) string {
	if path == "" {
		return folder
	}
	parts := strings.Split(filepath.ToSlash(path), "/")
	for _, name := range parts[:len(parts)-1] {
		validName(name)
		var f Entity
		res := d.Where("owner_id=? AND kind='folder' AND parent_id=? AND name=?", o, folder, name).Limit(1).Find(&f)
		check(res)
		if f.ID == "" {
			f = createEntity(d, o, "folder", folder, name, M{"parent_id": folder, "kind": "folder"})
		}
		folder = f.ID
	}
	return folder
}
func (s *Server) upload(c *gin.Context) {
	o := s.workspaceID(c)
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, s.uploadLimit)
	if e := c.Request.ParseMultipartForm(2 << 20); e != nil {
		reject(413, "invalid_upload", "上传数据无效或超出容量限制")
	}
	form := c.Request.MultipartForm
	if form == nil {
		invalid("请选择文件")
	}
	defer form.RemoveAll()
	headers := form.File["files"]
	if len(headers) == 0 || len(headers) > s.entries {
		invalid("文件数无效")
	}
	folder, purpose := c.PostForm("folder_id"), c.PostForm("purpose")
	if folder != "" {
		entity(s.db, o, "folder", folder)
	}
	var options M
	if raw := c.PostForm("contract_rule_options"); raw != "" {
		if !has([]string{"contract", "supplement"}, purpose) || json.Unmarshal([]byte(raw), &options) != nil || options == nil {
			invalid("合同规则生成参数无效")
		}
		for _, h := range headers {
			if zipName(h.Filename) {
				invalid("请单独选择合同主文或补充协议文件")
			}
		}
	}
	var paths []string
	if v := c.PostForm("relative_paths"); v != "" {
		if json.Unmarshal([]byte(v), &paths) != nil || len(paths) != len(headers) {
			invalid("relative_paths 无效")
		}
	}
	// Validate the full batch before persisting any blobs.
	for i, h := range headers {
		validName(h.Filename)
		if h.Size > s.fileLimit {
			reject(413, "file_too_large", "文件超出限制")
		}
		if len(paths) > 0 && paths[i] != "" {
			parts := strings.Split(paths[i], "/")
			for _, part := range parts {
				validName(part)
			}
		}
	}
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
	raw := []M{}
	for i, h := range headers {
		f, e := h.Open()
		must(e)
		sum, size := func() (string, int64) { defer f.Close(); return s.storeBlob(o, f) }()
		p := ""
		if len(paths) > 0 {
			p = paths[i]
		}
		raw = append(raw, M{"name": h.Filename, "sha256": sum, "size": size, "path": p})
	}
	var op Operation
	rows := []M{}
	tx(s.db, o, func(d *gorm.DB) {
		if folder != "" {
			entity(d, o, "folder", folder)
		}
		op = makeRequestOp(c, d, o, "upload", fmt.Sprintf("上传 %s 等 %d 份资料", headers[0].Filename, len(headers)), M{})
		uploadInfo := M{"uploaded_by": actorSnapshot(who(c)), "uploaded_at": op.CreatedAt}
		for _, v := range raw {
			dest := folderPath(d, o, folder, str(v, "path"))
			e, a := s.assignMaterial(d, o, dest, str(v, "name"), str(v, "sha256"), v["size"].(int64), "", "", purpose, op.ID, uploadInfo)
			if purpose != "" && a == "reused" && str(unpack(e.Body), "purpose") != purpose {
				b := unpack(e.Body)
				b["purpose"] = purpose
				updateEntity(d, &e, b)
			}
			rows = append(rows, M{"material_id": e.ID, "name": e.Name, "status": str(unpack(e.Body), "parse_status"), "action": a, "archive_path": "", "sha256": v["sha256"], "revision_id": unpack(e.Body)["revision_id"]})
		}
		body := merge(unpack(op.Body), M{"files": rows})
		if options != nil {
			body["contract_rule_options"] = s.contractOptions(d, o, options, purpose)
		}
		op.Body = pack(body)
		check(d.Save(&op))
	})
	committed = true
	c.Set("http_status", 202)
	ok(c, M{"operation_id": op.ID, "files": rows})
}
func (s *Server) materialList(c *gin.Context) {
	o := s.workspaceID(c)
	filter := c.Query("readability")
	if filter != "" && !has([]string{"attention", "unreadable", "partial", "readable"}, filter) {
		invalid("未知的识读筛选条件")
	}
	includeSuggestions := c.Query("include_suggestions") == "1"
	var tags map[string]bool
	if includeSuggestions {
		tags = activeComponentTags(s.db, o)
	}
	suggestions := []string{}
	arr := []M{}
	for _, e := range entities(s.db, o, "material") {
		b := s.liveMaterialView(e)
		if !matchesMaterialReadability(filter, str(b["readability"].(M), "state"), str(b, "parse_status")) {
			continue
		}
		skip := !dateMatch(e.CreatedAt, c)
		for _, k := range []string{"folder_id", "purpose", "parse_status", "archive_name"} {
			if v, found := c.GetQuery(k); found && str(b, k) != v {
				skip = true
			}
		}
		if tag := c.Query("tag_id"); tag != "" && !has(stringsOf(b["tag_ids"]), tag) {
			skip = true
		}
		if skip {
			continue
		}
		if q := c.Query("q"); q != "" && !matches(e.Name+" "+str(b, "archive_name")+" "+str(b, "archive_path"), q) {
			found := false
			if id := str(b, "parse_version_id"); id != "" {
				for _, seg := range maps(parseBody(s.db, o, id)["segments"]) {
					if matches(str(seg, "text"), q) {
						found = true
						break
					}
				}
			}
			if !found {
				continue
			}
		}
		arr = append(arr, b)
		if includeSuggestions && len(suggestedMaterialChanges(b, tags)) != 0 {
			suggestions = append(suggestions, e.ID)
		}
	}
	page := listPage(c, arr)
	if includeSuggestions {
		page["suggestion_ids"] = suggestions
	}
	ok(c, page)
}

func matchesMaterialReadability(filter, state, status string) bool {
	if filter == "attention" {
		return state == "unreadable" || state == "partial" || status == "failed"
	}
	return filter == "" || state == filter
}

func activeComponentTags(d *gorm.DB, owner string) map[string]bool {
	active := map[string]bool{}
	for _, tag := range entities(d, owner, "tag") {
		b := unpack(tag.Body)
		if !flag(b, "is_global") && str(b, "status") != "disabled" {
			active[tag.ID] = true
		}
	}
	return active
}

func suggestedMaterialChanges(b M, activeTags map[string]bool) M {
	changes := M{}
	purpose, suggested := str(b, "purpose"), str(b, "suggested_purpose")
	if suggested != "" && purpose != suggested && purpose != "contract" && purpose != "supplement" {
		changes["purpose"] = suggested
	}
	tags := stringsOf(b["tag_ids"])
	for _, id := range stringsOf(b["suggested_tag_ids"]) {
		if activeTags[id] && !has(tags, id) {
			tags = append(tags, id)
			changes["tag_ids"] = tags
		}
	}
	return changes
}

func (s *Server) adoptMaterialSuggestions(c *gin.Context) {
	owner := s.workspaceID(c)
	ids := unique(inputIDs(read(c), "material_ids"))
	if len(ids) == 0 {
		invalid("请选择有建议的资料")
	}
	applied := 0
	tx(s.db, owner, func(d *gorm.DB) {
		tags := activeComponentTags(d, owner)
		for _, id := range ids {
			e := entity(d, owner, "material", id)
			b := unpack(e.Body)
			if changes := suggestedMaterialChanges(b, tags); len(changes) != 0 {
				updateEntity(d, &e, merge(b, changes))
				s.logWorkspaceChange(d, who(c), "adopt", "material", e.ID, e.Name)
				applied++
			}
		}
	})
	ok(c, M{"applied": applied, "skipped": len(ids) - applied})
}
func (s *Server) materialGet(c *gin.Context) {
	o := s.workspaceID(c)
	file := s.liveMaterialView(entity(s.db, o, "material", c.Param("id")))
	if len(manualReviewPages(stringsOf(file["warnings"]))) > 0 {
		materialReviewDetail(file, parseBody(s.db, o, str(file, "parse_version_id")))
	}
	ok(c, file)
}
func (s *Server) materialChange(c *gin.Context) {
	o, id := s.workspaceID(c), c.Param("id")
	m := read(c)
	var out M
	removing := c.Request.Method == "DELETE"
	if removing {
		s.fileMu.Lock()
		defer s.fileMu.Unlock()
	}
	tx(s.db, o, func(d *gorm.DB) {
		e := entity(d, o, "material", id)
		b := unpack(e.Body)
		if c.Request.Method == "DELETE" {
			if str(b, "parse_status") == "parsing" || str(b, "parse_status") == "queued" {
				conflict("材料解析中")
			}
			if len(children(d, o, "dc_document", id)) > 0 {
				conflict("请先在文档审核中解除该资料的关联")
			}
			check(d.Delete(&e))
			s.logWorkspaceChange(d, who(c), "delete", "material", e.ID, e.Name)
			s.collectUnused(d, o, id, b)
			out = M{}
			return
		}
		oldName, oldFolder := e.Name, e.ParentID
		if _, ok := m["name"]; ok {
			e.Name = required(m, "name")
			validName(e.Name)
			if (scanFile(oldName) || embeddedImageReviewFile(oldName)) && !strings.EqualFold(filepath.Ext(oldName), filepath.Ext(e.Name)) && (selectionState(b) == "pending" || num(object(b["checkbox_review"]), "confirmed", 0) > 0 || str(b, "pending_operation_id") != "") {
				invalid("识读中或带有复选框复核记录的原件不能改变文件类型")
			}
			if zipName(oldName) != zipName(e.Name) {
				invalid("重命名不能改变压缩包类型，请重新上传正确格式的文件")
			}
		}
		if value, ok := m["folder_id"]; ok {
			if _, valid := value.(string); !valid {
				invalid("目标目录标识无效")
			}
			e.ParentID = str(m, "folder_id")
			if e.ParentID != "" {
				entity(d, o, "folder", e.ParentID)
			}
		}
		if (oldName != e.Name || oldFolder != e.ParentID) && zipName(oldName) && str(b, "pending_operation_id") != "" {
			conflict("ZIP 正在解析，请结束后再修改名称或目录")
		}
		if (oldName != e.Name || oldFolder != e.ParentID) && !flag(b, "document_center_upload") {
			var peers []Entity
			check(d.Where("owner_id=? AND kind='material' AND parent_id=? AND name=? AND id<>?", o, e.ParentID, e.Name, e.ID).Find(&peers))
			for _, peer := range peers {
				other := unpack(peer.Body)
				if !flag(other, "document_center_upload") && str(other, "archive_name") == str(b, "archive_name") && str(other, "archive_path") == str(b, "archive_path") {
					conflict("目标目录有同名同来源资料，请更换名称或选择其他目录")
				}
			}
		}
		if _, ok := m["tag_ids"]; ok {
			ids := unique(inputIDs(m, "tag_ids"))
			for _, id := range ids {
				entity(d, o, "tag", id)
			}
			m["tag_ids"] = ids
			markTagsUsed(d, o, ids)
		}
		merge(b, pick(m, "purpose", "tag_ids", "folder_id", "notes"))
		updateEntity(d, &e, b)
		out = materialView(e)
		s.logWorkspaceChange(d, who(c), "edit", "material", e.ID, e.Name)
	})
	if removing {
		s.sweepBlobs(o)
	}
	ok(c, out)
}
func parseBody(d *gorm.DB, o, id string) M {
	if id == "" {
		return M{"segments": []M{}}
	}
	var p Parse
	check(d.Where("owner_id=? AND id=?", o, id).First(&p))
	return unpack(p.Body)
}
func segmentPage(c *gin.Context, d *gorm.DB, o, id string) M {
	a := maps(parseBody(d, o, id)["segments"])
	addTableOrigins(a)
	if seg := c.Query("segment_id"); seg != "" {
		_, size := pageParams(c)
		for i, s := range a {
			if str(s, "id") == seg {
				return M{"items": a[max(0, i-1):min(len(a), i+2)], "total": len(a),
					"page": i/size + 1, "page_size": size, "parse_version_id": id}
			}
		}
		absent()
	}
	return merge(listPage(c, a), M{"parse_version_id": id})
}
func (s *Server) materialText(c *gin.Context) {
	o := s.workspaceID(c)
	b := unpack(entity(s.db, o, "material", c.Param("id")).Body)
	ok(c, segmentPage(c, s.db, o, str(b, "parse_version_id")))
}
func (s *Server) download(c *gin.Context, o, name, sha string) {
	file := s.blobPath(o, sha)
	f, e := os.Open(file)
	if e != nil {
		absent()
	}
	defer f.Close()
	stat, e := f.Stat()
	must(e)
	c.Header("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	c.Header("Content-Type", "application/octet-stream")
	c.Header("Cache-Control", "private, no-store")
	http.ServeContent(c.Writer, c.Request, name, stat.ModTime(), f)
}
func (s *Server) materialDownload(c *gin.Context) {
	o := s.workspaceID(c)
	e := entity(s.db, o, "material", c.Param("id"))
	s.download(c, o, e.Name, str(unpack(e.Body), "sha256"))
}
func (s *Server) reparse(c *gin.Context) {
	o := s.workspaceID(c)
	var id string
	var page int
	var version string
	redetect := strings.HasSuffix(c.FullPath(), "/checkbox-review/retry")
	if redetect {
		version = required(read(c), "parse_version_id")
	}
	if raw := c.Param("page"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 {
			invalid("页码无效")
		}
		page, version = n, required(read(c), "parse_version_id")
	}
	tx(s.db, o, func(d *gorm.DB) {
		e := entity(d, o, "material", c.Param("id"))
		b := unpack(e.Body)
		if has([]string{"queued", "parsing"}, str(b, "parse_status")) || str(b, "pending_operation_id") != "" {
			conflict("材料已有解析任务")
		}
		title := "重新解析 " + e.Name
		body := M{"files": []M{{"material_id": e.ID, "name": e.Name, "sha256": b["sha256"], "revision_id": b["revision_id"], "status": "queued", "action": "revised"}}}
		if redetect {
			parsed := currentParse(d, e, version)
			if !scanFile(e.Name) || len(redetectPages(parsed)) == 0 {
				conflict("没有可重新识读的疑点页，已人工确认的页面须先撤销")
			}
			body["checkbox_retry"], body["previous_parse_id"] = true, version
			body["vision_config_id"] = str(defaultVision(d, o), "id")
			title = "重新识读疑点 " + e.Name
		} else if page > 0 {
			if version != str(b, "parse_version_id") {
				conflict("材料解析版本已变化，请刷新后核对")
			}
			if decidedPages(currentParse(d, e, version))[page] {
				conflict("请先撤销本页的人工确认")
			}
			if !strings.EqualFold(filepath.Ext(e.Name), ".pdf") || str(b, "parse_status") != "parsed_with_warning" ||
				page > num(b, "pages", 0) || !retryablePage(b, page) {
				invalid("只能重试 PDF 中待复核的页面")
			}
			model := defaultVision(d, o)
			if model == nil {
				invalid("请先设置默认视觉模型")
			}
			body["retry_page"], body["previous_parse_id"] = page, version
			body["vision_config_id"] = model["id"]
			title = fmt.Sprintf("重新识读第 %d 页 · %s", page, e.Name)
		} else if num(object(b["checkbox_review"]), "confirmed", 0) > 0 {
			conflict("请先撤销复选框人工确认，或仅重新识读其他疑点页")
		}
		op := makeRequestOp(c, d, o, "reparse", truncateTitle(title), body)
		id = op.ID
		b["pending_operation_id"] = id
		b["parse_status"] = "queued"
		updateEntity(d, &e, b)
	})
	c.Set("http_status", 202)
	ok(c, M{"operation_id": id})
}
