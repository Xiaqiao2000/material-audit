package main

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

func (s *Server) auditRoutes(r *gin.RouterGroup) {
	r.POST("/audits/recommend", s.recommend)
	r.POST("/audits", s.submit)
	r.POST("/audits/:id/retry", s.submit)
	r.POST("/audits/:id/resume", s.submit)
	r.POST("/audits/:id/reaudit", s.submit)
	r.GET("/audits/:id", s.report)
	r.GET("/audits/:id/progress", s.progress)
	r.POST("/audits/:id/cancel", s.cancel)
	r.GET("/audits/:id/lineage", s.lineage)
	r.GET("/audits/:id/snapshots/:file/text", s.snapshot)
	r.GET("/audits/:id/snapshots/:file/download", s.snapshot)
	r.GET("/records", s.records)
	r.GET("/records/:id", s.record)
	r.DELETE("/records/:id", s.recordAction)
	r.POST("/records/:id/restore", s.recordAction)
	r.DELETE("/records/:id/purge", s.recordAction)
}
func selectedMaterials(d *gorm.DB, o string, m M) ([]M, []M) {
	ids := inputIDs(m, "material_ids")
	visited := map[string]bool{}
	queue := inputIDs(m, "folder_ids")
	for len(queue) > 0 {
		id := queue[0]
		queue = queue[1:]
		if visited[id] {
			continue
		}
		visited[id] = true
		entity(d, o, "folder", id)
		for _, e := range children(d, o, "material", id) {
			ids = append(ids, e.ID)
		}
		for _, f := range children(d, o, "folder", id) {
			queue = append(queue, f.ID)
		}
	}
	contract := unique(inputIDs(m, "contract_material_ids"))
	selected := map[string]bool{}
	selectFiles := func(ids []string) []M {
		out := []M{}
		add := func(file M) {
			id := str(file, "id")
			if selected[id] {
				return
			}
			selected[id] = true
			delete(file, "revisions")
			file["snapshot_file_id"] = id
			out = append(out, file)
		}
		for _, id := range unique(ids) {
			if selected[id] {
				continue
			}
			e := entity(d, o, "material", id)
			file := materialView(e)
			add(file)
			if zipName(e.Name) {
				members := selectedZipMembers(d, o, file)
				file["snapshot_member_count"] = len(members)
				for _, member := range members {
					add(member)
				}
			}
		}
		return out
	}
	contracts := selectFiles(contract)
	candidates := selectFiles(ids)
	basisIDs := map[string]bool{}
	for _, file := range candidates {
		if has([]string{"contract", "supplement"}, str(file, "purpose")) {
			basisIDs[str(file, "id")] = true
			if zipName(str(file, "name")) {
				for _, member := range selectedZipMembers(d, o, file) {
					basisIDs[str(member, "id")] = true
				}
			}
		}
	}
	delivery := []M{}
	for _, file := range candidates {
		if basisIDs[str(file, "id")] {
			contracts = append(contracts, file)
		} else {
			delivery = append(delivery, file)
		}
	}
	if len(delivery) == 0 {
		invalid("至少选择一份验收材料")
	}
	return delivery, contracts
}

func deliverySources(materials []M) (int, []string) {
	archives := []string{}
	count := 0
	for _, file := range materials {
		name := str(file, "archive_name")
		if zipName(str(file, "name")) {
			if name == "" {
				name = str(file, "name")
			}
		} else {
			count++
		}
		if name != "" {
			archives = append(archives, name)
		}
	}
	return count, unique(archives)
}

// Inputs have already been expanded and deduplicated by material ID. Count
// each ZIP snapshot separately even when two folders use the same name.
func selectionCounts(materials, contracts []M) M {
	count, names := deliverySources(materials)
	basis, _ := deliverySources(contracts)
	return M{"material_count": count, "contract_count": basis, "archive_count": len(materials) + len(contracts) - count - basis, "source_archive_names": names}
}

func batchTitle(materials []M) string {
	count, archives := deliverySources(materials)
	if len(archives) == 1 {
		name := []rune(strings.TrimSuffix(archives[0], filepath.Ext(archives[0])))
		return "验收审核 · " + string(name[:min(len(name), 180)])
	}
	return fmt.Sprintf("验收审核 · %d 份材料", count)
}

func freezeFolderNames(d *gorm.DB, owner string, files []M) {
	cache := map[string][]string{"": {}}
	for _, file := range files {
		id := str(file, "folder_id")
		if _, exists := cache[id]; !exists {
			var chain []Entity
			seen := map[string]bool{}
			current := id
			for {
				if _, found := cache[current]; found {
					break
				}
				if seen[current] {
					conflict("资料目录存在循环，请先移出循环目录")
				}
				seen[current] = true
				folder := entity(d, owner, "folder", current)
				chain = append(chain, folder)
				current = folder.ParentID
			}
			for i := len(chain) - 1; i >= 0; i-- {
				f := chain[i]
				cache[f.ID] = append(append([]string{}, cache[f.ParentID]...), f.Name)
			}
		}
		file["folder_names"] = cache[id]
	}
}
func (s *Server) recommend(c *gin.Context) {
	o := s.workspaceID(c)
	d := s.db
	m := read(c)
	mats, contracts := selectedMaterials(d, o, m)
	files := append(append([]M{}, mats...), contracts...)
	text := ""
	marked := map[string]bool{}
	for _, file := range files {
		text += " " + str(file, "name") + " " + str(file, "archive_path")
		for _, id := range append(stringsOf(file["tag_ids"]), stringsOf(file["suggested_tag_ids"])...) {
			marked[id] = true
		}
		if pv := str(file, "parse_version_id"); pv != "" {
			a := maps(parseBody(d, o, pv)["segments"])
			for _, seg := range a[:min(4, len(a))] {
				r := []rune(str(seg, "text"))
				text += " " + string(r[:min(200, len(r))])
			}
		}
	}
	tags := []M{}
	for _, tag := range entities(d, o, "tag") {
		b := unpack(tag.Body)
		if flag(b, "is_global") || str(b, "status") != "active" {
			continue
		}
		reasons := []string{}
		if marked[tag.ID] {
			reasons = append(reasons, "材料标签匹配")
		}
		for _, kw := range unique(append(stringsOf(b["keywords"]), tag.Name)) {
			if kw != "" && matches(text, kw) {
				reasons = append(reasons, "命中关键词 "+kw)
			}
		}
		if len(reasons) == 0 {
			continue
		}
		versions := []M{}
		mandatory, custom := []M{}, []M{}
		latest := ""
		for _, v := range children(d, o, "version", tag.ID) {
			vb := view(v)
			if !has([]string{"published", "archived"}, str(vb, "status")) {
				continue
			}
			versions = append(versions, vb)
			if flag(vb, "is_latest") {
				latest = v.ID
				for _, p := range children(d, o, "point", v.ID) {
					point := componentReviewPoint(p)
					if str(point, "rule_type") == "mandatory" {
						mandatory = append(mandatory, point)
					} else {
						custom = append(custom, point)
					}
				}
			}
		}
		tags = append(tags, M{"tag_id": tag.ID, "tag_name": tag.Name, "confidence": min(0.99, 0.60+float64(len(reasons))*0.12), "match_reasons": reasons, "recommended_version_id": latest, "available_versions": versions, "mandatory_points": mandatory, "custom_points": custom})
	}
	basis := make([]M, 0, len(contracts))
	for _, file := range contracts {
		basis = append(basis, pick(file, "id", "name", "parse_version_id", "parse_status", "pages", "char_count", "warnings", "readability", "checkbox_state", "checkbox_review"))
	}
	ok(c, merge(selectionCounts(mats, contracts), M{"global_mandatory_points": globalPoints(d, o), "matched_tags": tags, "contract_files": basis}))
}
func ruleConflict(versions, points []string) {
	panic(problem{409, "rules_changed", "所选规则或版本已失效，请重新匹配", M{"invalid_version_ids": versions, "invalid_point_ids": points}})
}

// Global mandatory points are already frozen. Older component selections
// only listed optional IDs and require the original implicit baseline.
func selectedRulePoints(points []Entity, ids []string, global, explicit bool) []M {
	pending := map[string]bool{}
	for _, id := range ids {
		pending[id] = true
	}
	selected := []M{}
	for _, p := range points {
		switch str(unpack(p.Body), "rule_type") {
		case "mandatory":
			if global {
				if pending[p.ID] {
					invalid("通用强制点由系统统一装载")
				}
				continue
			}
			if explicit && !pending[p.ID] {
				continue
			}
		case "custom":
			if !pending[p.ID] {
				continue
			}
		default:
			continue
		}
		selected = append(selected, componentReviewPoint(p))
		delete(pending, p.ID)
	}
	if len(pending) != 0 {
		ruleConflict([]string{}, sortedKeys(pending))
	}
	return selected
}

func lockRules(d *gorm.DB, o string, m M) ([]M, []M) {
	pts := globalPoints(d, o)
	if len(pts) == 0 {
		conflict("当前通用版本缺少强制审核点，请先发布含强制审核点的通用版本")
	}
	versions := []M{}
	globalVersions := map[string]bool{}
	for _, p := range pts {
		if id := str(p, "version_id"); !globalVersions[id] {
			versions = append(versions, view(entity(d, o, "version", id)))
			globalVersions[id] = true
		}
	}
	tags := map[string]bool{}
	for _, sel := range inputSelections(m) {
		tag := entity(d, o, "tag", required(sel, "tag_id"))
		tb := unpack(tag.Body)
		if tags[tag.ID] {
			invalid("同一标签只能选择一个版本")
		}
		tags[tag.ID] = true
		id := required(sel, "version_id")
		var version Entity
		check(d.Where("owner_id=? AND kind='version' AND id=?", o, id).Limit(1).Find(&version))
		versionInfo := view(version)
		status := str(versionInfo, "status")
		if str(tb, "status") != "active" || version.ID != id || version.ParentID != tag.ID || !has([]string{"published", "archived"}, status) {
			ruleConflict([]string{id}, []string{})
		}
		global := flag(tb, "is_global")
		mode, explicit := sel["selection_mode"]
		if explicit && (global || mode != "explicit" || sel["point_ids"] == nil) {
			invalid("专项逐项选择须指定 explicit 和完整的 point_ids 列表")
		}
		if global {
			// Only the version that supplied this audit's baseline can add options.
			if !globalVersions[id] || status != "published" || !flag(versionInfo, "is_latest") {
				ruleConflict([]string{id}, []string{})
			}
		} else {
			if explicit {
				versionInfo["selection_mode"] = "explicit"
			}
			versionInfo["tag_name"] = tag.Name
			versions = append(versions, versionInfo)
		}
		ids := inputIDs(sel, "point_ids")
		pts = append(pts, selectedRulePoints(children(d, o, "point", id), ids, global, explicit)...)
	}
	return pts, versions
}
func auditRow(d *gorm.DB, o, id string) (Audit, Operation) {
	var a Audit
	check(d.Where("owner_id=? AND id=?", o, id).First(&a))
	return a, operation(d, o, a.OperationID)
}
func sources(d *gorm.DB, o string, files []M) []M {
	ids := byID(files)
	var ops []Operation
	check(d.Where("owner_id=? AND type='upload'", o).Order("created_at,id").Find(&ops))
	out := []M{}
	for _, op := range ops {
		for _, f := range maps(unpack(op.Body)["files"]) {
			if material, ok := ids[str(f, "material_id")]; ok && (str(f, "revision_id") == str(material, "revision_id") || (str(f, "revision_id") == "" && str(f, "sha256") != "" && str(f, "sha256") == str(material, "sha256"))) {
				out = append(out, M{"id": op.ID, "title": op.Title, "actor": unpack(op.Body)["actor"]})
				break
			}
		}
	}
	return out
}
func modelSnapshot(d *gorm.DB, o, id string) M {
	if id == "" {
		for _, e := range entities(d, o, "model") {
			if flag(unpack(e.Body), "is_default_audit") {
				id = e.ID
				break
			}
		}
	}
	if id == "" {
		invalid("请选择已启用的文本审核模型")
	}
	e := entity(d, o, "model", id)
	m := publicEntity(e)
	if !flag(m, "enabled") || !capab(m, "supports_text") {
		invalid("请选择已启用的文本审核模型")
	}
	delete(m, "has_api_key")
	return textModelForRun(m)
}

func continuedReviewBase(full M, strictRetry bool) M {
	if strictRetry && flag(full, "strict_retry") && !flag(full, "strict_started") {
		// The parent stopped before validating its inherited receipts.
		// Keep its candidates for validation, never its placeholders.
		if base := object(full["retry_base"]); base != nil {
			return base
		}
	}
	return pick(full, "points", "results", "cross_findings", "non_contract_items")
}

type submitRequest struct {
	owner, parent string
	body          M
	mode, scope   string
	continuation  bool
	resume        bool
	reconcile     bool
	fast          bool
	strict        bool
	key, hash     string
}

type submitPlan struct {
	unified        bool
	version        int
	groupLabels    bool
	layered        bool
	sharing        bool
	clocks         bool
	fileBatch      bool
	strict         bool
	mats           []M
	contracts      []M
	points         []M
	versions       []M
	uploads        []M
	model          M
	projectID      string
	supplement     string
	replaces       string
	retryBase      M
	textChecks     M
	tableChecks    M
	priorCoverage  M
	disagreements  int
	strictRetry    bool
	pointBatches   M
	sectionChecks  M
	attempt        M
	fbRootID       string
	notes          string
	retrySelfCheck bool
	reviewStage    string
	title          string
	auto           bool
}

func (s *Server) parseSubmitRequest(c *gin.Context) submitRequest {
	o := s.workspaceID(c)
	parent := c.Param("id")
	m := read(c)
	mode := "audit"
	if parent != "" {
		mode = strings.TrimPrefix(c.FullPath()[strings.LastIndex(c.FullPath(), "/"):], "/")
	} else if str(m, "mode") == "reaudit" {
		mode = "reaudit"
	}
	scope := mode + ":" + parent
	continuation := mode == "resume"
	if continuation {
		if len(m) != 0 {
			invalid("继续审核沿用原报告快照，请提交空对象")
		}
		mode = "retry"
	}
	resume := continuation || flag(m, "resume_full_text")
	reconcile := flag(m, "reconcile_disagreements")
	fast := flag(m, "fast_full_text")
	strict := flag(m, "strict_full_text")
	if raw, exists := m["strict_full_text"]; exists {
		if _, ok := raw.(bool); !ok {
			invalid("旧版自检标记须为布尔值")
		}
	}
	if strict && (fast || resume || reconcile || m["point_ids"] != nil || m["auto_submit"] != false || mode == "reaudit" || parent != "" && str(m, "project_id") != "" || str(m, "supersedes_id") != "") {
		invalid("旧版自检请求仅用于全部审核点的独立自检，请明确关闭自动送审，不能与其他重跑方式混用")
	}
	if raw, ok := m["fast_full_text"]; ok {
		if _, valid := raw.(bool); !valid {
			invalid("旧版初筛标记须为布尔值")
		}
	}
	if raw, ok := m["reconcile_disagreements"]; ok {
		if _, valid := raw.(bool); !valid || mode != "retry" {
			invalid("仅原报告可发起综合复核")
		}
	}
	if reconcile && (resume || m["point_ids"] != nil || flag(m, "auto_submit") || str(m, "project_id") != "") {
		invalid("综合复核仅处理原自检的分歧项，禁止指定部分审核点、项目或自动送审")
	}
	if raw, ok := m["resume_full_text"]; ok {
		if _, valid := raw.(bool); !valid || mode != "retry" {
			invalid("仅原报告可发起全文补审")
		}
	}
	if resume && (len(inputIDs(m, "point_ids")) > 0 || flag(m, "auto_submit") || str(m, "project_id") != "") {
		invalid("全文补审沿用原项目、全部审核点，生成自检报告")
	}
	key := c.GetHeader("Idempotency-Key")
	if len(key) < 1 || len(key) > 100 {
		invalid("缺少有效 Idempotency-Key")
	}
	if s.sharedWorkspace {
		// An idempotency key belongs to the employee who submitted it.
		key = who(c).ID + ":" + key
	}
	return submitRequest{
		owner:        o,
		parent:       parent,
		body:         m,
		mode:         mode,
		scope:        scope,
		continuation: continuation,
		resume:       resume,
		reconcile:    reconcile,
		fast:         fast,
		strict:       strict,
		key:          digest([]byte(key)),
		hash:         digest([]byte(pack(m))),
	}
}

func (s *Server) newSubmitPlan(req submitRequest) submitPlan {
	plan := submitPlan{
		unified:      req.mode != "retry",
		version:      compactReviewVersion,
		groupLabels:  true,
		layered:      true,
		sharing:      true,
		clocks:       true,
		fileBatch:    fileBatchEnabledFromEnv(),
		strict:       req.strict,
		projectID:    centerText(req.body, "project_id", 32),
		supplement:   centerText(req.body, "supersedes_id", 32),
		pointBatches: M{},
		notes:        str(req.body, "notes"),
		reviewStage:  "standard",
		title:        strings.TrimSpace(str(req.body, "title")),
	}
	if s.legacyReviewForNewAudits {
		plan.version = sharedReviewVersion
	}
	if plan.strict {
		plan.version = unifiedReviewVersion
	}
	if plan.supplement != "" && (req.parent != "" || plan.projectID == "") {
		invalid("补件审核须从原审批选择正式项目和本次材料")
	}
	return plan
}

func (s *Server) resolveRetryParent(c *gin.Context, d *gorm.DB, req submitRequest, plan *submitPlan) {
	a, p := auditRow(d, req.owner, req.parent)
	if p.DeletedAt != nil || active(p.Status) {
		conflict("请选择已结束并处于活跃列表的原报告")
	}
	b := unpack(a.Body)
	proto := auditProtocolFlags(b)
	// A single continuation action also handles archived self-checks.
	// Their original submission restrictions survive the upgrade.
	if req.resume && (proto.StrictFullText || proto.FastFullText) {
		if req.body["auto_submit"] != false {
			invalid("历史自检报告继续审核时须明确关闭自动送审")
		}
		plan.strict = true
	}
	old := latestApproval(d, req.owner, p.ID)
	// Earlier clients requested the same operation with resume_full_text.
	// Both routes must serialize on the same parent and approval history.
	if req.continuation || req.resume && proto.Indexed {
		if a.ID != req.parent {
			absent()
		}
		if actorID(submissionActor(d, p)) != who(c).ID {
			reject(403, "forbidden", "仅原提交人可继续审核")
		}
		if reason := resumeBlocker(p, b, old, hasContinuation(d, p)); reason != "" {
			conflict(reason)
		}
		plan.attempt = nextAttempt(p)
		plan.title, plan.notes = str(b, "title"), str(b, "notes")
	}
	if req.mode == "retry" && plan.projectID != "" {
		inherited := str(b, "project_id")
		if old.ID != "" {
			inherited = old.ParentID
		}
		if plan.projectID != inherited {
			conflict("原报告重跑须沿用原项目")
		}
	}
	if !plan.strict && old.ID == "" && req.mode == "retry" && actorID(submissionActor(d, p)) == who(c).ID {
		plan.supplement = str(b, "supersedes_id")
	}
	if old.ID != "" && (req.mode == "retry" || req.mode == "reaudit") {
		prior := unpack(old.Body)
		if plan.projectID == "" {
			plan.projectID = old.ParentID
		}
		if plan.projectID == old.ParentID && actorID(prior["submitter"]) == who(c).ID {
			plan.replaces = old.ID
		}
	}
	if plan.projectID == "" {
		plan.projectID = str(b, "project_id")
	}
	if previous := str(b, "review_stage"); previous != "" {
		plan.reviewStage = previous
	}
	if request, ok := req.body["review_stage"]; ok && request != plan.reviewStage {
		invalid("历史快照复审沿用原审核阶段；签章版本请从资料库选择")
	}
	plan.mats = maps(b["materials"])
	plan.contracts = maps(b["contracts"])
	plan.uploads = maps(b["source_upload_operations"])
	if req.mode == "reaudit" {
		// Only layout, never business decisions, may follow a frozen
		// original into a new ruleset. Revalidate version, inputs and
		// model settings in tableRun.execute before counting a hit.
		plan.tableChecks = M{}
		for k, v := range object(b["table_checks"]) {
			if str(object(v), "kind") != "" {
				plan.tableChecks[k] = v
			}
		}
	}
	if req.mode != "retry" {
		if plan.title == "" {
			plan.title = "资料复审 · " + str(b, "title")
		}
		return
	}
	// Inherit routing from the actual run, including when its results were partial.
	// A manually submitted parent continues its own approval chain.
	if auto, recorded := b["auto_submit"].(bool); recorded {
		plan.retrySelfCheck = !auto && plan.replaces == ""
	}
	coverage := object(b["coverage"])
	// Keep existing, partial historical snapshots on their original
	// protocol. A full restart can check every point from scratch.
	plan.unified = !req.reconcile && (proto.Unified || req.resume || plan.strict)
	if proto.Grouped {
		plan.version = proto.ReviewVersion
		if plan.version == 0 {
			plan.version = groupReviewVersion
		}
		plan.groupLabels = proto.GroupLabels
		plan.layered = proto.Layered
		plan.sharing = proto.SharedEvidence
		plan.clocks = proto.InspectionClock
		plan.fileBatch = proto.FileBatch
	} else {
		plan.version = unifiedReviewVersion
		plan.fileBatch = false
	}
	if plan.strict {
		if !canStrictReview(b, p.Status) {
			conflict("请选择可以继续审核的原报告")
		}
		plan.strictRetry = proto.StrictFullText
		if plan.strictRetry {
			plan.pointBatches = object(b["point_batches"])
		}
		if plan.title == "" {
			plan.title = "材料自检 · " + str(b, "title")
			if plan.strictRetry {
				plan.title = str(b, "title")
			}
			if utf8.RuneCountInString(plan.title) > 240 {
				plan.title = string([]rune(plan.title)[:240])
			}
		}
	} else if proto.StrictFullText || proto.FastFullText {
		conflict("请从原自检报告继续审核")
	} else if plan.unified && !req.resume && tableGap(b) {
		conflict("原报告表格核验尚未完成，请先补审表格与全文")
	}
	if req.reconcile {
		plan.disagreements = reconciliationCount(b, p.Status)
		plan.priorCoverage = coverage
		if plan.disagreements == 0 {
			conflict("需要已完整核验且存在批次分歧的自检报告，或尚有复核未完成的综合报告")
		}
		plan.retrySelfCheck = true
		if plan.title == "" {
			plan.title = "分歧项综合复核 · " + str(b, "title")
			if utf8.RuneCountInString(plan.title) > 240 {
				plan.title = string([]rune(plan.title)[:240])
			}
		}
	} else if !plan.strict && flag(b, "reconcile_disagreements") {
		conflict("综合复核请仅续跑未完成的分歧项。重新逐点审核请从原自检报告发起。")
	}
	if !req.resume && !plan.strict && (object(coverage["rule_review"]) == nil || num(coverage, "total_segments", 0) == 0 || num(coverage, "reviewed_segments", 0) != num(coverage, "total_segments", 0)) {
		conflict("原报告缺少逐规则原文核对记录或仍有未审段落，请先发起全文核验")
	}
	if plan.fileBatch && s.db != nil {
		if p.Status != "cancelled" && !flag(b, "fb_frozen_on_cancel") && hydrateAuditFromTempStore(c.Request.Context(), newEntityTempArtifactStore(d), req.owner, a.ID, b) {
			// Keep local snapshot in sync so fullApprovalAudit(d, o, a)
			// sees hydrated verified results (with strict_digest) instead
			// of overwriting them from unhydrated a.Body after a SIGKILL.
			a.Body = pack(b)
		}
		plan.fbRootID = str(b, "fb_root_id")
		if plan.fbRootID == "" {
			plan.fbRootID = attemptRoot(p)
		}
		if plan.fbRootID == "" {
			plan.fbRootID = a.ID
		}
	}
	plan.textChecks = object(b["text_checks"])
	plan.tableChecks = object(b["table_checks"])
	if !plan.strict && proto.Unified {
		plan.pointBatches = object(b["point_batches"])
		if proto.Grouped {
			plan.sectionChecks = object(b["section_checks"])
		}
		plan.strictRetry = true
	} else if !req.resume && !req.reconcile && !plan.strict {
		plan.pointBatches = merge(plan.pointBatches, object(b["point_batches"]))
	}
	snapshot := b
	b = fullApprovalAudit(d, req.owner, a)
	selected := unique(inputIDs(req.body, "point_ids"))
	if req.resume || req.reconcile || plan.strict {
		if req.reconcile || plan.strict || plan.strictRetry {
			plan.retryBase = continuedReviewBase(b, plan.strictRetry)
		}
		plan.retrySelfCheck = true
		for _, point := range maps(b["points"]) {
			selected = append(selected, str(point, "id"))
		}
	} else {
		plan.retryBase = pick(b, "points", "results", "cross_findings", "non_contract_items")
	}
	if len(selected) == 0 {
		selected = unfinishedPointIDs(snapshot, b)
	}
	for _, pt := range maps(b["points"]) {
		if has(selected, str(pt, "id")) {
			plan.points = append(plan.points, pt)
		}
	}
	if len(plan.points) == 0 || len(plan.points) != len(selected) {
		invalid("请选择原报告中的待重跑审核点")
	}
	if plan.unified && !req.resume && !plan.strict {
		// Re-run a completed point on explicit request. Failed points
		// keep their valid windows, including a pending synthesis.
		for _, row := range maps(b["results"]) {
			id := str(row, "point_id")
			if has(selected, id) && pointFinished(row) {
				delete(plan.pointBatches, id)
				delete(plan.sectionChecks, id)
			}
		}
	}
	plan.versions = maps(b["rule_versions"])
	plan.model, _ = b["model"].(map[string]any)
	if plan.title == "" && req.resume {
		plan.title = "全文核验 · " + str(b, "title")
		if utf8.RuneCountInString(plan.title) > 240 {
			plan.title = string([]rune(plan.title)[:240])
		}
	}
	if plan.title == "" {
		plan.title = "局部重跑 · " + str(b, "title")
	}
}

func resolveFreshInputs(d *gorm.DB, req submitRequest, plan *submitPlan) {
	if req.parent == "" {
		if requested, present := req.body["review_stage"]; present {
			stage, ok := requested.(string)
			if !ok || !has([]string{"standard", "pre_signature", "post_signature"}, stage) {
				invalid("审核阶段无效")
			}
			plan.reviewStage = stage
		}
		plan.mats, plan.contracts = selectedMaterials(d, req.owner, req.body)
		files := append(append([]M{}, plan.mats...), plan.contracts...)
		for _, v := range files {
			if has([]string{"queued", "parsing"}, str(v, "parse_status")) {
				conflict("材料正在解析，请稍后提交")
			}
		}
		freezeFolderNames(d, req.owner, files)
		plan.uploads = sources(d, req.owner, files)
	}
	if req.mode != "retry" {
		plan.points, plan.versions = lockRules(d, req.owner, req.body)
		plan.model = modelSnapshot(d, req.owner, str(req.body, "model_id"))
	}
}

func (s *Server) applySubmitApprovalRouting(c *gin.Context, d *gorm.DB, req submitRequest, plan *submitPlan) {
	if plan.title == "" {
		plan.title = batchTitle(plan.mats)
	}
	if utf8.RuneCountInString(plan.title) > 240 {
		invalid("审核标题过长")
	}
	plan.auto = plan.projectID != "" && !plan.retrySelfCheck && !plan.strict
	if raw, exists := req.body["auto_submit"]; exists {
		var valid bool
		plan.auto, valid = raw.(bool)
		if !valid {
			invalid("auto_submit 须为布尔值")
		}
	}
	if plan.projectID != "" {
		p := approvalProject(d, s.sharedWorkspace, plan.projectID, true)
		if !flag(unpack(p.Body), "formal") {
			invalid("请选择正式项目")
		}
		if req.mode != "retry" {
			plan.points, plan.versions = applyContractRules(d, req.owner, plan.projectID, plan.contracts, plan.points, plan.versions)
		}
	} else if plan.auto {
		invalid("自动送审需要选择正式项目")
	}
	if plan.supplement != "" {
		plan.replaces = plan.supplement
	}
	if plan.replaces != "" && (plan.auto || plan.supplement != "") {
		old := approvalRow(d, s.sharedWorkspace, plan.replaces, true)
		prior := unpack(old.Body)
		if plan.supplement != "" && !validSupplement(old, prior, req.owner, plan.projectID, who(c).ID) {
			conflict("补件须关联当前提交人在原项目下已退回或已撤回的批量审批")
		}
		if pendingReplacement(d, old) || str(prior, "status") == "superseded" || approvalSuccessor(d, old, prior) != "" {
			conflict("此审批已有更新版本")
		}
	}
	if !plan.auto {
		plan.replaces = ""
	}
	if req.mode != "retry" && sharedVersion(plan.version) {
		freezeReviewGroups(plan.points)
	}
}

func persistSubmittedAudit(c *gin.Context, d *gorm.DB, req submitRequest, plan *submitPlan) M {
	totalPoints := len(plan.points)
	if plan.unified && !plan.strict {
		totalPoints = max(totalPoints, len(maps(plan.retryBase["points"])))
	}
	coverage := queuedCoverage(plan.priorCoverage, totalPoints)
	for _, group := range [][]M{plan.mats, plan.contracts} {
		for _, file := range group {
			exposeAuditSelections(file)
		}
	}
	counters := M{"coverage_state": coverage["state"], "rule_review_state": "running", "resume_full_text": req.resume,
		"checkbox_state":          selectionSummary(plan.mats, plan.contracts),
		"reconcile_disagreements": req.reconcile, "replaces_approval_id": plan.replaces, "stage": "queued", "percent": 0,
		"checked_batches": 0, "done_points": 0, "total_points": totalPoints}
	if plan.strict {
		counters["strict_full_text"] = true
	}
	if plan.unified {
		if sharedVersion(plan.version) {
			counters["local_units"] = 0
		}
		info := object(coverage["rule_review"])
		merge(info, M{"checked_pairs": 0, "total_pairs": 0, "synthesized_points": 0, "synthesis_state": "running"})
		clearSynthesisSteps(info)
		copyStrictProgress(counters, info)
		if (plan.version == indexedReviewVersion || sharedVersion(plan.version)) && !plan.strict {
			initLiveAudit(counters, plan.points)
		}
	}
	merge(counters, pick(coverage, "total_segments", "reviewed_segments", "total_files", "reviewed_files"))
	merge(counters, plan.attempt)
	op := makeRequestOp(c, d, req.owner, req.mode, plan.title, counters)
	a := Audit{ID: uid(), OwnerID: req.owner, OperationID: op.ID, ParentID: req.parent}
	body := M{
		"coverage": coverage, "text_checks": plan.textChecks, "table_checks": plan.tableChecks, "point_batches": plan.pointBatches,
		"strict_full_text": plan.strict, "strict_retry": plan.strictRetry, "reconcile_disagreements": req.reconcile, "disagreement_count": plan.disagreements, "resume_full_text": req.resume,
		"project_id": plan.projectID, "supersedes_id": plan.supplement, "auto_submit": plan.auto, "retry_base": plan.retryBase,
		"review_stage": plan.reviewStage, "title": plan.title, "notes": plan.notes, "mode": req.mode,
		"materials": plan.mats, "contracts": plan.contracts, "rule_versions": plan.versions, "points": plan.points, "model": plan.model,
		"results": []M{}, "summary": M{}, "cross_findings": []M{}, "non_contract_items": []M{}, "source_upload_operations": plan.uploads,
	}
	if plan.unified {
		body["review_version"] = plan.version
		if plan.version == compactReviewVersion && plan.groupLabels {
			body["group_labels"] = true
			if plan.layered {
				body["layered_synthesis"] = true
				if plan.sharing {
					body["shared_evidence_version"] = sharedEvidenceVersion
					if plan.clocks {
						body["inspection_clock_check"] = true
					}
					if plan.fileBatch && auditProtocolFlags(body).SharedEvidence {
						body["file_batch_version"] = fileBatchVersion
						fbRootID := plan.fbRootID
						if fbRootID == "" {
							fbRootID = a.ID
						}
						body["fb_root_id"] = fbRootID
						if req.parent != "" && req.mode == "retry" {
							body["_parent_audit_id"] = req.parent
						}
					}
				}
			}
		}
		if len(plan.sectionChecks) > 0 {
			body["section_checks"] = plan.sectionChecks
		}
	}
	a.Body = pack(body)
	check(d.Create(&a))
	op.ParentID = req.parent
	op.AuditID = a.ID
	check(d.Save(&op))
	check(d.Create(&Submission{req.owner, req.scope, req.key, req.hash, a.ID, op.ID}))
	return M{"audit_id": a.ID, "operation_id": op.ID, "idempotent_replay": false}
}

func (s *Server) submit(c *gin.Context) {
	req := s.parseSubmitRequest(c)
	out := M{}
	status := 202
	locks := []string{req.owner}
	if req.resume {
		locks = append(locks, who(c).ID)
	}
	txUsers(s.db, locks, func(d *gorm.DB, users map[string]User) {
		if req.resume && users[who(c).ID].Status != "active" {
			reject(403, "forbidden", "当前账号不可继续审核")
		}
		var old Submission
		check(d.Where("owner_id=? AND scope=? AND request_key=?", req.owner, req.scope, req.key).Limit(1).Find(&old))
		if old.AuditID != "" {
			if old.Digest != req.hash {
				conflict("同一提交标识的请求内容已改变")
			}
			c.Set("operation_id", old.OperationID)
			c.Set("reused_operation", true)
			out = M{"audit_id": old.AuditID, "operation_id": old.OperationID, "idempotent_replay": true}
			status = 200
			return
		}
		// An old idempotency key can still retrieve its original submission.
		// Never create a new range-based screening job.
		if req.fast {
			invalid("已统一为材料审核，请刷新页面后重新提交")
		}
		plan := s.newSubmitPlan(req)
		if req.parent != "" {
			s.resolveRetryParent(c, d, req, &plan)
		}
		resolveFreshInputs(d, req, &plan)
		s.applySubmitApprovalRouting(c, d, req, &plan)
		out = persistSubmittedAudit(c, d, req, &plan)
	})
	c.Set("http_status", status)
	ok(c, out)
}
func progressView(op Operation) M {
	b := unpack(op.Body)
	stage := str(b, "stage")
	labels := map[string]string{"queued": "排队中", "loading": "装载材料", "extracting": "结构化提取", "table_mapping": "表格结构与列含义核对", "table_evidence": "逐项核对评分佐证", "table_synthesis": "综合评分证据", "table_review": "汇总计分核验", "reading": "逐份核验全文", "mandatory": "通用强制校验", "verifying": "AI 逐点核验", "synthesizing": "跨材料综合判断", "report": "生成报告", "finished": "任务已结束"}
	if b["local_units"] != nil || b["local_pairs"] != nil {
		labels["verifying"] = "逐点核验"
	}
	out := M{"status": op.Status, "stage": stage, "stage_label": labels[stage], "percent": num(b, "percent", 0), "done_points": num(b, "done_points", 0), "total_points": num(b, "total_points", 0), "updated_at": op.UpdatedAt, "poll_after_ms": 1000, "error_message": str(b, "error_message")}
	addAuditProgress(out, op, b)
	merge(out, liveAuditFields(b))
	return out
}
func (s *Server) progress(c *gin.Context) {
	// The report body contains all evidence and grows with each completed point.
	// The polling endpoint only needs the linked operation.
	owner := s.workspaceID(c)
	var audit Audit
	check(s.db.Select("operation_id").Where("owner_id=? AND id=?", owner, c.Param("id")).Take(&audit))
	op := operation(s.db, owner, audit.OperationID)
	c.Set("operation_id", op.ID)
	ok(c, merge(progressView(op), s.taskProgress(op)))
}
func (s *Server) cancel(c *gin.Context) {
	o := s.workspaceID(c)
	var out M
	tx(s.db, o, func(d *gorm.DB) {
		a, op := auditRow(d, o, c.Param("id"))
		c.Set("operation_id", op.ID)
		if active(op.Status) {
			if op.AuditID != "" {
				report := unpack(a.Body)
				if auditProtocolFlags(report).FileBatch {
					hydrateAuditFromTempStore(c.Request.Context(), newEntityTempArtifactStore(d), o, a.ID, report)
					syncFileBatchProgressFromOp(report, unpack(op.Body), true)
					report["fb_frozen_on_cancel"] = true
					check(d.Model(&a).Update("body", pack(report)))
				}
			}
			s.markStopped(d, op, "cancelled", "用户已取消")
			s.logWorkspaceChange(d, who(c), "cancel", "audit", op.AuditID, op.Title)
			op = operation(d, o, op.ID)
		}
		out = progressView(op)
	})
	ok(c, out)
}
func parentView(d *gorm.DB, o, id string) M {
	if id == "" {
		return nil
	}
	var op Operation
	check(d.Where("owner_id=? AND audit_id=?", o, id).Limit(1).Find(&op))
	m := M{"id": id, "is_purged": op.ID == "", "is_deleted": op.ID == "" || op.DeletedAt != nil}
	if op.ID != "" {
		m["title"] = op.Title
		m["status"] = op.Status
		m["actor"] = unpack(op.Body)["actor"]
	}
	return m
}
func reportView(d *gorm.DB, a Audit, op Operation) M {
	return reportBodyView(d, a, op, unpack(a.Body))
}
func reportBodyView(d *gorm.DB, a Audit, op Operation, b M) M {
	merge(b, selectionCounts(maps(b["materials"]), maps(b["contracts"])))
	meta := unpack(op.Body)
	exposeLiveAudit(b, meta, op.Status)
	if count := reconciliationCount(b, op.Status); count > 0 {
		b["can_reconcile"], b["disagreement_count"] = true, count
	}
	base := object(b["retry_base"])
	delete(b, "text_checks")
	delete(b, "table_checks")
	delete(b, "point_batches")
	delete(b, "section_checks")
	delete(b, "strict_started")
	if op.DeletedAt == nil && canStrictReview(b, op.Status) {
		b["can_strict_review"] = true
	}
	coverage := object(b["coverage"])
	if coverage == nil {
		coverage = M{"state": "legacy", "files": []M{}}
		b["coverage"] = coverage
	}
	applySelectionCoverage(b, coverage)
	applyTableCoverage(b, coverage, !active(op.Status))
	if !active(op.Status) && str(coverage, "state") == "running" {
		coverage["state"] = "incomplete"
	}
	if !active(op.Status) && str(coverage, "cross_material_state") == "running" {
		coverage["cross_material_state"] = "incomplete"
	}
	if cm := object(coverage["cross_material"]); cm != nil && !active(op.Status) && str(cm, "state") == "running" {
		cm["state"] = "incomplete"
	}
	ruleReview := object(coverage["rule_review"])
	if ruleReview == nil {
		ruleReview = M{"state": "legacy"}
		coverage["rule_review"] = ruleReview
	} else if !active(op.Status) {
		if str(ruleReview, "state") == "running" {
			ruleReview["state"] = "incomplete"
		}
		if str(ruleReview, "cross_material_state") == "running" {
			ruleReview["cross_material_state"] = "incomplete"
		}
	}
	if flag(b, "fast_full_text") {
		ruleReview["state"] = "screening"
	}
	b["rule_review_state"] = ruleReview["state"]
	copySynthesisSteps(b, ruleReview)
	if op.Status == "completed" && str(b, "mode") == "retry" && b["auto_submit"] == false &&
		str(coverage, "state") == "complete" && str(ruleReview, "state") == "complete" &&
		len(maps(base["points"])) > len(maps(b["points"])) {
		b["can_combine"] = true
	}
	// A stopped checkpoint may lack some rows. Use its own protocol and
	// retry base before removing internal fields, including on restored rows.
	if has([]string{"cancelled", "interrupted", "failed"}, op.Status) {
		fillUnverified(b, op.Status, str(meta, "error_message"))
	}
	for _, result := range maps(b["results"]) {
		if flag(b, "fast_full_text") {
			if label := uniformCheck(str(result, "unit_checks"), num(ruleReview, "total_units", 0)); label != "" {
				result["uniform_check"] = label
			}
		}
		delete(result, "strict_digest")
		delete(result, "fast_evidence_checked")
		delete(result, "unit_checks")
		delete(result, "cross_screen_digest")
		delete(result, "pulled_contract_units")
	}
	b["coverage_state"] = coverage["state"]
	// The report may be shared. Only approval-source exposes a return link
	// to the person authorised to submit it.
	delete(b, "supersedes_id")
	b["actor"] = meta["actor"]
	if briefs, ok := meta["finding_briefs"].(map[string]any); ok {
		b["finding_briefs"] = briefs
	}
	if issues := maps(meta["model_issues"]); len(issues) > 0 {
		b["model_issues"] = issues
		if meta["model_issues_omitted"] != nil {
			b["model_issues_omitted"] = num(meta, "model_issues_omitted", 0)
		}
	}
	if retries := num(meta, "model_retries", 0); retries > 0 {
		b["model_retries"] = retries
	}
	for _, group := range []string{"contracts", "materials"} {
		for _, file := range maps(b[group]) {
			exposeAuditSelections(file)
			file["readability"] = readability(file)
		}
	}
	markReviewCoverage(b)
	delete(b, "retry_base")
	delete(b, "fast_retry")
	delete(b, "strict_retry")
	delete(b, "review_version")
	delete(b, "group_labels")
	delete(b, "layered_synthesis")
	delete(b, "shared_evidence_version")
	delete(b, "inspection_clock_check")
	delete(b, "file_batch_version")
	delete(b, "fb_root_id")
	delete(b, "_parent_audit_id")
	delete(b, "fb_frozen_on_cancel")
	kids := []Operation{}
	if d != nil {
		check(d.Where("owner_id=? AND parent_id=?", a.OwnerID, a.ID).Order("created_at").Find(&kids))
	}
	child := []M{}
	for _, v := range kids {
		child = append(child, M{"id": v.AuditID, "actor": unpack(v.Body)["actor"], "operation_id": v.ID, "title": v.Title, "mode": v.Type, "status": v.Status, "is_deleted": v.DeletedAt != nil})
	}
	if d != nil {
		for _, src := range maps(b["source_upload_operations"]) {
			var source Operation
			check(d.Where("owner_id=? AND id=?", a.OwnerID, str(src, "id")).Limit(1).Find(&source))
			src["is_deleted"] = source.ID == "" || source.DeletedAt != nil
			src["is_purged"] = source.ID == ""
			if source.ID == "" {
				delete(src, "title")
			}
		}
	}
	merge(b, M{"id": a.ID, "status": op.Status, "operation_id": op.ID, "parent_audit_id": a.ParentID, "parent_audit": parentView(d, a.OwnerID, a.ParentID), "child_audits": child, "created_at": a.CreatedAt, "finished_at": nil})
	if !active(op.Status) {
		if end := meta["finished_at"]; end != nil {
			b["finished_at"] = end
		} else {
			b["finished_at"] = op.UpdatedAt
		}
		b["elapsed_ms"] = meta["elapsed_ms"]
	}
	return b
}
func (s *Server) report(c *gin.Context) {
	// A newer operation version paired with older results would make the
	// client acknowledge an update without displaying the corresponding rows.
	// Run kids/parent/source_upload and combined fullApprovalAudit lookups
	// inside the same RepeatableRead snapshot transaction to prevent torn views
	// during concurrent retry/resume.
	owner := s.workspaceID(c)
	wantCombined := c.Query("view") == "combined"
	var op Operation
	var view M
	must(s.db.Transaction(func(d *gorm.DB) error {
		var a Audit
		a, op = auditRow(d, owner, c.Param("id"))
		body := unpack(a.Body)
		if auditProtocolFlags(body).FileBatch && op.Status != "cancelled" && !flag(body, "fb_frozen_on_cancel") && (active(op.Status) || has([]string{"interrupted", "failed", "partial_success"}, op.Status)) {
			hydrateAuditFromTempStore(c.Request.Context(), newEntityTempArtifactStore(d), owner, a.ID, body)
			syncFileBatchProgressFromOp(body, unpack(op.Body), !active(op.Status))
			if op.Status == "running" {
				if info := object(object(body["coverage"])["rule_review"]); info != nil && flag(body, "strict_started") {
					refreshStrictReview(body, info, false, nil)
				}
			}
		}
		attempts := s.resumeDetails(d, a, op, body, who(c))
		record := recordView(op)
		markSubmittedRecords(d, owner, []M{record})
		merge(body, pick(record, "can_delete", "delete_block_reason", "has_approval"))
		view = merge(reportBodyView(d, a, op, body), attempts)
		if wantCombined && flag(view, "can_combine") {
			// Use only this report's frozen retry base. Never change the stored
			// selection, summary, progress, or submission and approval semantics.
			var selected []string
			for _, p := range maps(view["points"]) {
				selected = append(selected, str(p, "id"))
			}
			full := fullApprovalAudit(d, a.OwnerID, a)
			rows := maps(full["results"])
			for _, row := range rows {
				delete(row, "unit_checks")
				delete(row, "strict_digest")
				delete(row, "cross_screen_digest")
				delete(row, "pulled_contract_units")
			}
			view["combined"], view["rerun_point_ids"], view["points"] = true, selected, full["points"]
			summarizeResults(view, rows)
		}
		return nil
	}, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true}))
	if op.Status == "running" {
		if v, ok := s.modelActivity.Load(op.ID); ok {
			act := v.(*modelActivity)
			act.mu.Lock()
			act.copyIssues(view)
			if act.retries > 0 {
				view["model_retries"] = act.retries
			}
			act.mu.Unlock()
		}
	}
	exposeEvidenceIndex(view)
	ok(c, view)
}
func (s *Server) snapshot(c *gin.Context) {
	o := s.workspaceID(c)
	a, op := auditRow(s.db, o, c.Param("id"))
	b := unpack(a.Body)
	if auditProtocolFlags(b).FileBatch && op.Status != "cancelled" && !flag(b, "fb_frozen_on_cancel") {
		hydrateAuditFromTempStore(c.Request.Context(), s.tempArtifacts(), o, a.ID, b)
	}
	for _, k := range []string{"materials", "contracts"} {
		for _, f := range maps(b[k]) {
			if str(f, "snapshot_file_id") == c.Param("file") {
				if strings.HasSuffix(c.FullPath(), "/download") {
					s.download(c, o, str(f, "name"), str(f, "sha256"))
				} else {
					page := segmentPage(c, s.db, o, str(f, "parse_version_id"))
					addReadingReceipts(page, b, str(f, "id"))
					ok(c, page)
				}
				return
			}
		}
	}
	absent()
}
func (s *Server) lineage(c *gin.Context) {
	o, id := s.workspaceID(c), c.Param("id")
	auditRow(s.db, o, id)
	var all []Operation
	check(s.db.Where("owner_id=? AND audit_id<>''", o).Order("created_at,id").Find(&all))
	tree := map[string][]string{}
	for _, v := range all {
		if v.ParentID != "" {
			tree[v.ParentID] = append(tree[v.ParentID], v.AuditID)
			tree[v.AuditID] = append(tree[v.AuditID], v.ParentID)
		}
	}
	seen := map[string]bool{}
	queue := []string{id}
	for len(queue) > 0 {
		k := queue[0]
		queue = queue[1:]
		if !seen[k] {
			seen[k] = true
			queue = append(queue, tree[k]...)
		}
	}
	items := []M{}
	for _, op := range all {
		if seen[op.AuditID] {
			items = append(items, M{"id": op.AuditID, "actor": unpack(op.Body)["actor"], "title": op.Title, "mode": op.Type, "parent_audit_id": op.ParentID, "status": op.Status, "is_deleted": op.DeletedAt != nil, "is_purged": false})
			delete(seen, op.AuditID)
		}
	}
	for _, key := range sortedKeys(seen) {
		items = append(items, parentView(s.db, o, key))
	}
	ok(c, M{"items": items})
}

// Use the same retention rules for the operation list and the write endpoint.
func recordRetentionReason(kind string, b M) string {
	if kind == contractRuleJob {
		return "合同规则及经理确认历史须保留"
	}
	if kind == "change" && (str(b, "action") == "assign" || (str(b, "target_type") == "user" && str(b, "role") != "")) {
		return "角色授权和项目经理指派记录须保留"
	}
	return ""
}

func recordView(op Operation) M {
	b := unpack(op.Body)
	parentAuditID := op.ParentID
	if op.Type == "doc_review" || op.Type == contractRuleJob {
		parentAuditID = ""
	}
	out := M{"id": op.ID, "actor": b["actor"], "type": op.Type, "title": op.Title, "status": op.Status, "created_at": op.CreatedAt, "updated_at": op.UpdatedAt, "deleted_at": op.DeletedAt, "audit_id": op.AuditID, "parent_audit_id": parentAuditID, "error_message": str(b, "error_message")}
	addAuditProgress(out, op, b)
	if counts := object(b["published_counts"]); active(op.Status) && counts != nil {
		out["summary"] = counts
	}
	if reason := recordRetentionReason(op.Type, b); reason != "" {
		out["retention_reason"] = reason
	}
	return out
}

func reportListSummary(b, published M) M {
	// A live checkpoint can contain diagnostics not yet published. Match
	// exposeLiveAudit while retaining independent file and table warnings.
	if published != nil {
		delete(object(b["summary"]), "manual_review_required")
		delete(object(b["summary"]), "synthesis_incomplete")
	}
	markReviewCoverage(b)
	return merge(object(b["summary"]), published)
}

func addReportSummaries(d *gorm.DB, owner string, rows []M) {
	byID := make(map[string]M, len(rows))
	ids := make([]string, 0, len(rows))
	for _, row := range rows {
		id := str(row, "audit_id")
		byID[id] = row
		ids = append(ids, id)
	}
	if len(ids) == 0 {
		return
	}
	// Use only this page's frozen inputs and totals, without loading findings or citations.
	var reports []Audit
	check(d.Select("id, JSON_OBJECT('summary', body->'$.summary','table_state',body->'$.table_state','review_stage', body->'$.review_stage', 'materials', body->'$.materials', 'contracts', body->'$.contracts') AS body").
		Where("owner_id=? AND id IN ?", owner, ids).Find(&reports))
	for _, report := range reports {
		b, row := unpack(report.Body), byID[report.ID]
		row["summary"] = reportListSummary(b, object(row["summary"]))
		row["checkbox_state"] = b["checkbox_state"]
		if (str(b, "checkbox_state") != "complete" || tableGap(b)) && str(row, "coverage_state") == "complete" {
			row["coverage_state"] = "incomplete"
		}
		if stage := str(b, "review_stage"); stage != "" {
			row["review_stage"] = stage
		}
		merge(row, selectionCounts(maps(b["materials"]), maps(b["contracts"])))
		unreadable := 0
		partial := false
		for _, file := range maps(b["contracts"]) {
			if zipName(str(file, "name")) {
				continue
			}
			state := str(readability(file), "state")
			if state == "unreadable" || str(file, "parse_status") == "failed" {
				unreadable++
			}
			partial = partial || state == "partial"
		}
		merge(row, M{"unreadable_contract_count": unreadable, "has_unreadable_contract": unreadable > 0, "has_partial_contract": partial})
	}
}

func operationNewer(a, b Operation) bool {
	if a.CreatedAt.Equal(b.CreatedAt) {
		return a.ID < b.ID
	}
	return a.CreatedAt.After(b.CreatedAt)
}
func (s *Server) records(c *gin.Context) {
	o := s.workspaceID(c)
	var ops []Operation
	q := s.db.Where("owner_id=?", o)
	if who(c).Role != "admin" {
		q = q.Where("(type<>'change' OR COALESCE(body->>'$.action','')<>'import_users')")
	}
	if c.Query("deleted") == "true" {
		q = q.Where("deleted_at IS NOT NULL")
	} else {
		q = q.Where("deleted_at IS NULL")
	}
	for _, k := range []string{"type", "status"} {
		if v := c.Query(k); v != "" {
			q = q.Where(k+"=?", v)
		}
	}
	if c.Query("view") == "audit" {
		q = q.Where("audit_id<>''")
	}
	check(q.Select(`id,owner_id,type,title,status,audit_id,parent_id,created_at,updated_at,deleted_at,
		JSON_OBJECT('checkbox_state',body->'$.checkbox_state','table_state',body->'$.table_state','strict_full_text',body->'$.strict_full_text','synthesis_state',body->'$.synthesis_state',
		'published_counts',body->'$.published_counts',
    'review_unit',body->'$.review_unit','total_groups',body->'$.total_groups','checked_pairs',body->'$.checked_pairs','local_units',body->'$.local_units','local_pairs',body->'$.local_pairs','ai_pairs',body->'$.ai_pairs','total_pairs',body->'$.total_pairs','synthesized_points',body->'$.synthesized_points',
    'synthesis_steps_done',body->'$.synthesis_steps_done','synthesis_steps_total',body->'$.synthesis_steps_total','synthesis_planned_points',body->'$.synthesis_planned_points','shared_evidence',body->'$.shared_evidence',
    'file_batches_done',body->'$.file_batches_done','file_batches_total',body->'$.file_batches_total','cross_material_state',body->'$.cross_material_state',
    'total_points',body->'$.total_points','fast_full_text',body->'$.fast_full_text','reconcile_disagreements',body->'$.reconcile_disagreements','checked_batches',body->'$.checked_batches','coverage_state',body->'$.coverage_state','rule_review_state',body->'$.rule_review_state','resume_full_text',body->'$.resume_full_text',
		'total_files',body->'$.total_files','reviewed_files',body->'$.reviewed_files',
		'total_segments',body->'$.total_segments','reviewed_segments',body->'$.reviewed_segments',
		'actor',body->'$.actor','error_message',body->'$.error_message','files',body->'$.files',
		'batch_id',body->'$.batch_id','action',body->'$.action','target_type',body->'$.target_type','role',body->'$.role') AS body`).Find(&ops))
	sort.Slice(ops, func(i, j int) bool { return operationNewer(ops[i], ops[j]) })
	out := []M{}
	for _, op := range ops {
		if !dateMatch(op.CreatedAt, c) {
			continue
		}
		text := op.Title + " " + op.ID + " #" + op.AuditID
		tag, version, model := c.Query("tag_id"), c.Query("version_id"), c.Query("model_id")
		if tag != "" || version != "" || model != "" || c.Query("q") != "" {
			if op.AuditID != "" {
				a, _ := auditRow(s.db, o, op.AuditID)
				b := unpack(a.Body)
				mdl, _ := b["model"].(map[string]any)
				if model != "" && str(mdl, "id") != model {
					continue
				}
				found := tag == "" && version == ""
				for _, v := range maps(b["rule_versions"]) {
					if (tag == "" || str(v, "tag_id") == tag) && (version == "" || str(v, "id") == version) {
						found = true
					}
				}
				if !found {
					continue
				}
				for _, key := range []string{"materials", "contracts"} {
					for _, f := range maps(b[key]) {
						text += " " + str(f, "name") + " " + str(f, "archive_name")
					}
				}
			} else {
				if tag != "" || version != "" || model != "" {
					continue
				}
				body := unpack(op.Body)
				if op.Type == "change" {
					text += " " + str(body, "batch_id")
				}
				for _, f := range maps(body["files"]) {
					text += " " + str(f, "name")
				}
			}
		}
		if matches(text, c.Query("q")) {
			out = append(out, recordView(op))
		}
	}
	page := listPage(c, out)
	markSubmittedRecords(s.db, o, maps(page["items"]))
	if c.Query("view") == "audit" {
		addReportSummaries(s.db, o, maps(page["items"]))
	}
	ok(c, page)
}
func (s *Server) record(c *gin.Context) {
	o := s.workspaceID(c)
	op := operation(s.db, o, c.Param("id"))
	m := merge(unpack(op.Body), recordView(op))
	delete(m, "published_counts")
	addAuditProgress(m, op, unpack(op.Body))
	if op.Type == "change" {
		if str(m, "action") == "import_users" && who(c).Role != "admin" {
			absent()
		}
		m["details"] = pick(m, "action", "target_type", "target_name", "target_id", "batch_id", "row", "previous_role", "role", "department_changed", "manager_id", "previous_assignment", "note")
	}
	if active(op.Status) {
		merge(m, s.taskProgress(op))
	}
	markSubmittedRecords(s.db, o, []M{m})
	delete(m, "finding_briefs")
	delete(m, "replaces_approval_id")
	ids := []string{}
	for _, f := range maps(m["files"]) {
		if id := str(f, "material_id"); id != "" {
			ids = append(ids, id)
		}
	}
	m["material_ids"] = unique(ids)
	related := []M{}
	if op.AuditID != "" {
		a, _ := auditRow(s.db, o, op.AuditID)
		report := reportView(s.db, a, op)
		merge(m, pick(report, "summary", "model", "contracts", "materials", "rule_versions", "source_upload_operations", "parent_audit", "child_audits"))
	} else if op.Type == "upload" {
		var audits []Audit
		check(s.db.Select("id").Where("owner_id=? AND JSON_CONTAINS(body->'$.source_upload_operations', ?)", o, pack(M{"id": op.ID})).Find(&audits))
		for _, a := range audits {
			related = append(related, parentView(s.db, o, a.ID))
		}
	}
	m["related_audits"] = related
	ok(c, m)
}
func (s *Server) recordAction(c *gin.Context) {
	purging := strings.HasSuffix(c.FullPath(), "/purge")
	if purging {
		s.fileMu.Lock()
		defer s.fileMu.Unlock()
	}
	o := s.workspaceID(c)
	tx(s.db, o, func(d *gorm.DB) {
		op := operation(d, o, c.Param("id"))
		if op.ID != c.Param("id") {
			absent()
		}
		if active(op.Status) {
			conflict("任务尚未结束")
		}
		if op.Type == contractRuleJob || op.Type == "change" {
			b := unpack(op.Body)
			if str(b, "action") == "import_users" && who(c).Role != "admin" {
				absent()
			}
			if reason := recordRetentionReason(op.Type, b); reason != "" && (op.Type == contractRuleJob || !strings.HasSuffix(c.FullPath(), "/restore")) {
				conflict(reason)
			}
		}
		if !strings.HasSuffix(c.FullPath(), "/restore") && (op.AuditID != "" || op.Type == "doc_review") {
			// Submission and approval decisions acquire this same workspace
			// lock. Never trust a deletion permission returned by an earlier GET.
			guard := approvalRetentions(d, o, []M{{"id": op.ID, "audit_id": op.AuditID, "type": op.Type}})[op.ID]
			if reason := guard.blockReason(op.Type, op.Status, purging); reason != "" {
				conflict(reason)
			}
			if purging && op.AuditID != "" {
				var children int64
				check(d.Model(&Audit{}).Where("owner_id=? AND parent_id=? AND body->>'$.mode'='retry' AND COALESCE(body->>'$.resume_full_text','false')<>'true' AND (JSON_EXTRACT(body,'$.retry_base') IS NULL OR JSON_TYPE(JSON_EXTRACT(body,'$.retry_base'))='NULL')", o, op.AuditID).Count(&children))
				if children > 0 {
					conflict("旧版局部重跑依赖本报告快照")
				}
			}
		}
		switch {
		case strings.HasSuffix(c.FullPath(), "/purge"):
			if op.DeletedAt == nil {
				conflict("须先移入回收站")
			}
			if op.AuditID != "" {
				a, _ := auditRow(d, o, op.AuditID)
				b := unpack(a.Body)
				deleteTempArtifactsTx(d, o, a.ID)
				check(d.Delete(&a))
				for _, key := range []string{"materials", "contracts"} {
					for _, f := range maps(b[key]) {
						s.collectUnused(d, o, str(f, "id"), f)
					}
				}
			}
			check(d.Where("owner_id=? AND operation_id=?", o, op.ID).Delete(&Submission{}))
			check(d.Delete(&op))
			if op.Type == "doc_review" {
				b := unpack(op.Body)
				s.collectUnused(d, o, str(b, "material_id"), b)
			}
			s.logWorkspaceChange(d, who(c), "purge", "record", op.ID, op.Title)
		case strings.HasSuffix(c.FullPath(), "/restore"):
			if op.DeletedAt != nil {
				check(d.Model(&op).Update("deleted_at", nil))
				s.logWorkspaceChange(d, who(c), "restore", "record", op.ID, op.Title)
			}
		default:
			if op.DeletedAt == nil {
				check(d.Model(&op).Update("deleted_at", time.Now().UTC()))
				s.logWorkspaceChange(d, who(c), "trash", "record", op.ID, op.Title)
			}
		}
	})
	if purging {
		s.sweepBlobs(o)
	}
	ok(c, M{})
}
func (s *Server) collectUnused(d *gorm.DB, o, id string, b M) {
	var live int64
	check(d.Model(&Entity{}).Where("owner_id=? AND kind='material' AND id=?", o, id).Count(&live))
	if live > 0 {
		return
	}
	var audits []Audit
	check(d.Where("owner_id=?", o).Find(&audits))
	var keep []string
	check(d.Model(&Operation{}).Where("owner_id=? AND type='doc_review' AND body->>'$.material_id'=?", o, id).
		Where("JSON_TYPE(body->'$.parse_version_id')='STRING'").
		Pluck("JSON_UNQUOTE(JSON_EXTRACT(body,'$.parse_version_id'))", &keep))
	var draftParses []string
	check(d.Model(&Operation{}).Where("owner_id=? AND type=? AND body->>'$.contract.id'=?", o, contractRuleJob, id).
		Where("JSON_TYPE(body->'$.contract.parse_version_id')='STRING'").
		Pluck("JSON_UNQUOTE(JSON_EXTRACT(body,'$.contract.parse_version_id'))", &draftParses))
	keep = append(keep, draftParses...)
	for _, a := range audits {
		m := unpack(a.Body)
		for _, k := range []string{"materials", "contracts"} {
			for _, v := range maps(m[k]) {
				if str(v, "id") == id {
					keep = append(keep, str(v, "parse_version_id"))
				}
			}
		}
	}
	for pvid := range approvalReferencedParseVersions(d, o) {
		keep = append(keep, pvid)
	}
	q := d.Where("owner_id=? AND material_id=?", o, id)
	if len(keep) > 0 {
		q = q.Where("id NOT IN ?", keep)
	}
	check(q.Delete(&Parse{}))
}
