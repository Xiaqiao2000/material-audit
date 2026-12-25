package main

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

const contractRuleJob = "contract_rules"

func (s *Server) contractRuleRoutes(r *gin.RouterGroup) {
	templates := r.Group("/contract-rule-templates")
	templates.GET("", s.listContractTemplates)
	templates.POST("", s.changeContractTemplate("create"))
	templates.PUT("/:id", s.changeContractTemplate("edit"))
	templates.POST("/:id/restore", s.changeContractTemplate("restore_default"))
	templates.DELETE("/:id", s.changeContractTemplate("delete"))
	r.GET("/contract-rules", s.listContractRules)
	r.GET("/contract-rules/:id", s.getContractRules)
	r.POST("/contract-rules", s.createContractRules)
	r.POST("/contract-rules/:id/confirm", s.confirmContractRules)
	r.POST("/contract-rules/:id/transfer", s.transferContractRules)
	r.GET("/contract-rules/:id/original", func(c *gin.Context) {
		var op Operation
		check(s.visibleContractRules(c).Where("id=?", c.Param("id")).Take(&op))
		c.Set("operation_id", op.ID)
		f := object(unpack(op.Body)["contract"])
		s.download(c, op.OwnerID, str(f, "name"), str(f, "sha256"))
	})
}

func (s *Server) contractOptions(d *gorm.DB, owner string, m M, purpose string) M {
	project := approvalProject(d, s.sharedWorkspace, required(m, "project_id"), false)
	if !flag(unpack(project.Body), "formal") {
		invalid("请选择正式项目")
	}
	selections := []M{}
	for _, id := range unique(inputIDs(m, "version_ids")) {
		v := entity(d, owner, "version", id)
		ids := []string{}
		for _, p := range children(d, owner, "point", id) {
			ids = append(ids, p.ID)
		}
		selections = append(selections, M{"tag_id": v.ParentID, "version_id": id, "point_ids": ids})
	}
	points, versions := lockRules(d, owner, unpack(pack(M{"selections": selections})))
	primary := ""
	if purpose == "supplement" {
		choices := map[string]bool{}
		for _, prev := range confirmedContracts(d, owner, project.ID) {
			f := object(unpack(prev.Body)["contract"])
			if str(f, "purpose") == "contract" {
				choices[str(f, "id")] = true
			}
		}
		primary = str(m, "source_contract_id")
		if primary != "" && !choices[primary] {
			invalid("关联主合同未在本项目确认")
		}
		if primary == "" && len(choices) > 1 {
			invalid("项目有多份已确认的主合同，请选择本补充协议对应的一份")
		}
		if primary == "" && len(choices) == 1 {
			for id := range choices {
				primary = id
			}
		}
	}
	return M{"project_id": project.ID, "source_contract_id": primary, "project_name": project.Name, "base_points": points, "versions": versions, "model": modelSnapshot(d, owner, str(m, "model_id")), "extraction_prompt": newContractPrompt(m, workspaceContractTemplates(d, owner))}
}

func confirmedContracts(d *gorm.DB, owner, project string) []Operation {
	var rows []Operation
	check(d.Where("type=? AND owner_id=? AND parent_id=? AND status='completed' AND body->>'$.confirmed_at' IS NOT NULL", contractRuleJob, owner, project).Find(&rows))
	// Sort stable version metadata outside MySQL's limited JSON filesort buffer.
	dates := map[string]string{}
	for _, op := range rows {
		dates[op.ID] = str(unpack(op.Body), "confirmed_at")
	}
	sort.Slice(rows, func(i, j int) bool {
		if dates[rows[i].ID] == dates[rows[j].ID] {
			return rows[i].ID < rows[j].ID
		}
		return dates[rows[i].ID] < dates[rows[j].ID]
	})
	return rows
}

func contractTaskFingerprint(f M, basisIDs []string, model M, extractionPrompt any, deps []M) string {
	ids := append([]string(nil), basisIDs...)
	sort.Strings(ids)
	return digest([]byte(pack([]any{
		f["id"], f["revision_id"], f["parse_version_id"], ids,
		pick(model, "id", "model_id", "url", "base_url", "temperature", "max_tokens", "context_window", "text_protocol", "supports_json_mode"),
		extractionPrompt, deps,
	})))
}

func contractGroupBudget(model M, prompt string, lookup []M) int {
	overhead := utf8.RuneCountInString(prompt+pack(lookup)) + 500
	if str(model, "text_protocol") == textStream {
		overhead += utf8.RuneCountInString(pack(M{"output_format": streamJSONInstruction}))
	}
	return min(8000, (num(model, "context_window", 16000)-num(model, "max_tokens", 1600))/2-overhead)
}

// Before the stream formatting allowance was added, an already queued retry
// could carry group numbers and L/R paths based on larger passages. Recognise
// only that exact snapshot. Never search old fingerprints for a new task.
func queuedContractBudget(b M, prompt string, lookup []M) (int, bool) {
	model := object(b["model"])
	budget := contractGroupBudget(model, prompt, lookup)
	if str(model, "text_protocol") != textStream || (len(object(b["chunks"])) == 0 && len(object(b["partial_chunks"])) == 0) {
		return budget, false
	}
	f := object(b["contract"])
	ids := []string{}
	for _, v := range maps(b["versions"]) {
		ids = append(ids, str(v, "id"))
	}
	sort.Strings(ids)
	oldModel := pick(model, "id", "model_id", "url", "base_url", "temperature", "max_tokens", "context_window", "text_protocol")
	old := digest([]byte(pack([]any{f["id"], f["revision_id"], f["parse_version_id"], ids, oldModel, b["extraction_prompt"], maps(b["dependencies"])})))
	if str(b, "fingerprint") != old {
		return budget, false
	}
	delete(oldModel, "text_protocol") // Only the budget calculation changes.
	return contractGroupBudget(oldModel, prompt, lookup), true
}

func (s *Server) enqueueContract(d *gorm.DB, owner string, actor M, file, options M) Operation {
	b := unpack(pack(options))
	b["extraction_prompt"] = frozenContractPrompt(b)
	f := pick(file, "id", "name", "revision_id", "parse_version_id", "sha256", "purpose", "warnings", "pages", "readability", "parse_status", "blank_page_reviews", "checkbox_state", "checkbox_review")
	b["contract"] = f
	b["checkbox_state"] = selectionState(f)
	b["actor"] = actor
	b["stage"] = "queued"
	project := str(b, "project_id")
	prior := confirmedContracts(d, owner, project)
	latest := map[string]string{}
	primary := str(b, "source_contract_id")
	for _, op := range prior {
		old := unpack(op.Body)
		id := str(object(old["contract"]), "id")
		if id == str(f, "id") {
			b["predecessor"] = op.ID
			continue
		}
		if primary != "" && (id == primary || str(old, "source_contract_id") == primary) {
			latest[id] = op.ID
		}
	}
	deps := []M{}
	points := maps(b["base_points"])
	for _, op := range prior {
		old := unpack(op.Body)
		if latest[str(object(old["contract"]), "id")] != op.ID {
			continue
		}
		deps = append(deps, M{"id": op.ID, "contract": old["contract"]})
		points = mergeDecisions(points, old)
	}
	b["dependencies"] = deps
	b["base_points"] = points
	basisIDs := []string{}
	for _, v := range maps(b["versions"]) {
		basisIDs = append(basisIDs, str(v, "id"))
	}
	fingerprint := contractTaskFingerprint(f, basisIDs, object(b["model"]), b["extraction_prompt"], deps)
	var op Operation
	check(d.Select("id").Where("owner_id=? AND parent_id=? AND type=? AND body->>'$.fingerprint'=? AND status IN ?", owner, project, contractRuleJob, fingerprint, []string{"queued", "running", "completed"}).Order("created_at DESC").Limit(1).Find(&op))
	if op.ID != "" {
		op = operation(d, owner, op.ID)
		if op.ID == str(b, "predecessor") || str(unpack(op.Body), "predecessor") == str(b, "predecessor") {
			return op
		}
	}
	// Reuse completed chunks only for the same input, model settings and extraction instructions.
	var failed Operation
	check(d.Select("id").Where("owner_id=? AND parent_id=? AND type=? AND body->>'$.fingerprint'=? AND status IN ?", owner, project, contractRuleJob, fingerprint, []string{"failed", "interrupted"}).Order("created_at DESC,id").Limit(1).Find(&failed))
	if failed.ID != "" {
		previous := unpack(operation(d, owner, failed.ID).Body)
		cached := object(previous["chunks"])
		b["chunks"] = cached
		b["resume_operation_id"] = failed.ID
		if parts := object(previous["partial_chunks"]); len(parts) > 0 {
			b["partial_chunks"] = parts
		}
	}
	b["done"] = len(object(b["chunks"]))
	b["fingerprint"] = fingerprint
	op = Operation{ID: uid(), Type: contractRuleJob, OwnerID: owner, ParentID: project, Title: truncateTitle("合同规则 · " + str(file, "name")), Status: "queued", Body: pack(b)}
	check(d.Create(&op))
	return op
}

func (s *Server) createContractRules(c *gin.Context) {
	owner, m := s.workspaceID(c), read(c)
	var op Operation
	tx(s.db, owner, func(d *gorm.DB) {
		f := materialView(entity(d, owner, "material", required(m, "material_id")))
		if !has([]string{"contract", "supplement"}, str(f, "purpose")) {
			invalid("请选择标记为合同主文或补充协议的资料")
		}
		if str(f, "parse_version_id") == "" || has([]string{"queued", "parsing"}, str(f, "parse_status")) {
			conflict("请等待合同完成解析")
		}
		options := s.contractOptions(d, owner, m, str(f, "purpose"))
		options["request_id"] = traceOf(c.Request.Context()).request
		op = s.enqueueContract(d, owner, actorSnapshot(who(c)), f, options)
		c.Set("operation_id", op.ID)
		c.Set("reused_operation", str(unpack(op.Body), "request_id") != str(options, "request_id"))
	})
	ok(c, M{"id": op.ID})
}

func (s *Server) visibleContractRules(c *gin.Context) *gorm.DB {
	u := who(c)
	q := s.workQueue(s.db).Where("type=?", contractRuleJob)
	if u.Role == "manager" {
		assigned := sameApprovalMode(s.db.Model(&Entity{}), s.sharedWorkspace).Select("id").Where("kind='dc_project' AND body->>'$.manager_id'=?", u.ID)
		return q.Where("(owner_id=? OR parent_id IN (?))", s.workspaceID(c), assigned)
	}
	return q.Where("owner_id=?", s.workspaceID(c))
}
func (s *Server) listContractRules(c *gin.Context) {
	var rows []struct {
		Operation
		ProjectName, Stage, ContractID, Purpose string
	}
	check(s.visibleContractRules(c).Model(&Operation{}).Select("id,owner_id,parent_id,title,status,created_at,body->>'$.contract.id' AS contract_id,body->>'$.contract.purpose' AS purpose,body->>'$.project_name' AS project_name,body->>'$.stage' AS stage").Find(&rows))
	sort.Slice(rows, func(i, j int) bool { return operationNewer(rows[i].Operation, rows[j].Operation) })
	out := []M{}
	for _, op := range rows {
		out = append(out, M{"id": op.ID, "name": op.Title, "project_name": op.ProjectName, "project_id": op.ParentID, "contract_id": op.ContractID, "purpose": op.Purpose, "own_workspace": op.OwnerID == s.workspaceID(c), "stage": op.Stage, "status": op.Status, "created_at": op.CreatedAt})
	}
	ok(c, M{"items": out})
}
func (s *Server) getContractRules(c *gin.Context) {
	var op Operation
	check(s.visibleContractRules(c).Where("id=?", c.Param("id")).Take(&op))
	c.Set("operation_id", op.ID)
	b := unpack(op.Body)
	p := approvalProject(s.db, s.sharedWorkspace, op.ParentID, false)
	if op.Status == "running" {
		if v, ok := s.modelActivity.Load(op.ID); ok {
			a := v.(*modelActivity)
			a.mu.Lock()
			a.copyIssues(b)
			a.mu.Unlock()
		}
	}
	b["own_workspace"] = op.OwnerID == s.workspaceID(c)
	b["manager_name"] = unpack(p.Body)["manager_name"]
	b["extraction_prompt"] = frozenContractPrompt(b)
	b["can_confirm"] = who(c).Role == "manager" && who(c).ID == str(unpack(p.Body), "manager_id") && op.Status == "completed" && str(b, "confirmed_at") == ""
	ok(c, merge(pick(b, "stage", "own_workspace", "project_name", "contract", "extraction_prompt", "base_points", "rows", "unmatched", "can_confirm", "manager_name", "confirmed_by", "confirmed_at", "done", "total", "error_message", "model_issues", "model_issues_omitted", "warnings_reviewed"), s.taskProgress(op)))
}

func contractRows(raw string, group []passage, base []M) ([]M, error) {
	result, err := jsonObject(raw)
	if err != nil {
		return nil, errors.New("模型未返回有效 JSON")
	}
	items, ok := result["items"].([]any)
	if !ok {
		return nil, errors.New("模型缺少条款数组")
	}
	rows := []M{}
	for _, it := range items {
		item := object(it)
		seg, tgt := num(item, "segment", 0), num(item, "target", -1)
		rel := str(item, "relation")
		row := pick(item, "title", "standard", "quote", "difference", "relation")
		valid := has([]string{"covered", "partial", "new", "conflict"}, rel) && str(row, "standard") != "" && str(row, "title") != ""
		var codes, issues []string
		if !valid {
			codes = append(codes, "invalid_fields")
			issues = append(issues, "条款缺少有效标题、标准或分类")
		}
		quoteLocated := false
		if seg >= 1 && seg <= len(group) {
			ref, ok := citation(group[seg-1], str(item, "quote"))
			if ok && selectionQuote(group[seg-1].text, str(item, "quote")) {
				row["citation"] = ref
				row["context"] = group[seg-1].text
				quoteLocated = true
			} else {
				valid = false
				codes = append(codes, "quote_not_found")
				issues = append(issues, "引文未能在对应原段逐字定位")
			}
		} else {
			valid = false
			codes = append(codes, "segment_out_of_range")
			issues = append(issues, "引文段落编号超出本组范围")
		}
		if tgt > 0 && tgt <= len(base) {
			row["target_id"] = base[tgt-1]["id"]
		}
		if (rel == "new" && tgt != 0) || (rel != "new" && (tgt < 1 || tgt > len(base))) {
			valid = false
			codes = append(codes, "invalid_target")
			issues = append(issues, "分类与关联的已有规则编号不匹配")
		}
		// Backend citation-support guard: block fabricated numbers, deliverables,
		// signature/stamp requirements, and on-demand-to-fixed distortions.
		if quoteLocated && str(row, "standard") != "" {
			supCodes, supIssues := verifyContractRowSupport(str(row, "standard"), str(item, "quote"))
			if len(supCodes) > 0 {
				valid = false
				codes = append(codes, supCodes...)
				issues = append(issues, supIssues...)
			}
		}
		row["verified"] = valid
		if len(codes) > 0 {
			row["verification_codes"] = codes
			row["verification_issues"] = issues
		}
		tier, tierReason := classifyContractRowTier(row, str(item, "review_tier"))
		row["review_tier"] = tier
		if tierReason != "" {
			row["tier_reason"] = tierReason
		}
		// Include standard and relation in row ID so distinct standards extracted
		// from the same quote/title/target are never silently swallowed.
		row["id"] = digest([]byte(pack([]any{row["citation"], row["title"], row["target_id"], row["quote"], strings.TrimSpace(str(row, "standard")), rel})))[:24]
		rows = append(rows, row)
	}
	return rows, nil
}

func (s *Server) runContractRules(ctx context.Context, op Operation) {
	if err := s.extractContractRules(ctx, op); err != nil && ctx.Err() == nil {
		s.writeOp(op.ID, op.OwnerID, func(_ *gorm.DB, cur *Operation, b M) {
			cur.Status = "failed"
			b["stage"] = "finished"
			b["error_message"] = err.Error()
		})
	}
}

func (s *Server) extractContractRules(ctx context.Context, op Operation) error {
	b := unpack(op.Body)
	f := object(b["contract"])
	model := object(b["model"])
	base := maps(b["base_points"])
	live := entity(s.db, op.OwnerID, "model", str(model, "id"))
	cfg := unpack(live.Body)
	if !flag(cfg, "enabled") || !capab(cfg, "supports_text") || modelEndpoint(model) != modelEndpoint(cfg) {
		s.event(ctx, "contract.unavailable", "error", M{"reason": "model_changed"})
		return errors.New("模型已停用或更换网关")
	}
	model["secret"] = cfg["secret"]
	lookup := []M{}
	for i, p := range base {
		lookup = append(lookup, merge(pick(p, "title", "standard"), M{"target": i + 1}))
	}
	parsed := parseBody(s.db, op.OwnerID, str(f, "parse_version_id"))
	prompt := str(frozenContractPrompt(b), "system_prompt")
	if hasSelections(object(b["contract"])) {
		prompt += selectionInstructions
		if selectionState(f) != "complete" {
			prompt += pendingSelectionInstructions
		}
	}
	budget, legacyBudget := queuedContractBudget(b, prompt, lookup)
	if budget < 256 {
		s.event(ctx, "contract.unavailable", "error", M{"reason": "context_budget", "budget_chars": budget})
		return errors.New("模型上下文不足以容纳提取约束和所选规则，请缩短提示词或调整文本模型")
	}
	var groups [][]passage
	var group []passage
	used := 0
	for _, seg := range maps(parsed["segments"]) {
		chars := []rune(str(seg, "text"))
		for start := 0; start < len(chars); {
			end := selectionBoundary(chars, start, min(len(chars), start+budget-64))
			if used+end-start+64 > budget && len(group) > 0 {
				groups = append(groups, group)
				group = nil
				used = 0
			}
			if text := string(chars[start:end]); strings.TrimSpace(text) != "" {
				group = append(group, passage{file: f, seg: seg, text: text, start: start})
				used += end - start + 64
			}
			start = end
		}
	}
	if len(group) > 0 {
		groups = append(groups, group)
	}
	if len(groups) == 0 {
		s.event(ctx, "contract.unavailable", "error", M{"reason": "no_text"})
		if pages := manualReviewPageLabel(manualReviewPages(stringsOf(f["warnings"]))); pages != "" {
			return fmt.Errorf("合同没有可读取的正文，%s需下载原件人工复核。补充可读合同或重新识读后再生成草稿", pages)
		}
		return errors.New("合同没有可读取的正文，请补充识读后重新生成")
	}
	plan := M{"groups": len(groups), "budget_chars": budget, "cached_groups": len(object(b["chunks"])), "partial_groups": len(object(b["partial_chunks"])), "base_points": len(base)}
	if legacyBudget {
		plan["legacy_budget"] = true
	}
	if pages := num(f, "pages", 0); pages > 0 {
		plan["pages"] = pages
	}
	if id := str(b, "resume_operation_id"); internalID.MatchString(id) {
		plan["resume_operation_id"] = id
	}
	s.event(ctx, "contract.plan", "info", plan)
	s.writeOp(op.ID, op.OwnerID, func(_ *gorm.DB, _ *Operation, b M) { b["stage"] = "comparing"; b["total"] = len(groups) })
	rows := []M{}
	seen := map[string]bool{}
	matched := map[string]bool{}
	results, err := s.compareContractGroups(ctx, op, groups, base, lookup, model, prompt)
	if err != nil {
		return err
	}
	for _, extracted := range results {
		for _, r := range extracted {
			id := str(r, "id")
			if !seen[id] {
				rows = append(rows, r)
				seen[id] = true
			}
		}
	}
	rows = mergeExtractedContractRows(rows)
	for _, r := range rows {
		if flag(r, "verified") {
			matched[str(r, "target_id")] = true
		}
	}
	unmatched := []string{}
	for _, p := range base {
		if !matched[str(p, "id")] {
			unmatched = append(unmatched, str(p, "id"))
		}
	}
	s.writeOp(op.ID, op.OwnerID, func(_ *gorm.DB, cur *Operation, b M) {
		cur.Status = "completed"
		b["stage"] = "review"
		b["rows"] = rows
		delete(b, "chunks")
		delete(b, "partial_chunks")
		b["unmatched"] = unmatched
	})
	return nil
}

func (s *Server) compareContractGroups(ctx context.Context, op Operation, groups [][]passage, base, lookup []M, model M, prompt string) ([][]M, error) {
	ctx, cancel := context.WithCancelCause(atStage(ctx, "contract_rules"))
	defer cancel(nil)
	type result struct {
		index int
		rows  []M
		err   error
		path  string
		part  M
	}
	output := make([][]M, len(groups))
	jobs := make(chan int, len(groups))
	body := unpack(op.Body)
	cache := object(body["chunks"])
	partial := object(body["partial_chunks"])
	for i := range groups {
		if cached, ok := cache[strconv.Itoa(i)]; ok {
			output[i] = maps(cached)
			s.event(ctx, "contract.group_reused", "info", M{"group": i + 1, "groups": len(groups), "items": len(output[i])})
		} else {
			jobs <- i
		}
	}
	close(jobs)
	answers := make(chan result, len(groups))
	var workers sync.WaitGroup
	limit := min(len(jobs), max(1, num(model, "max_concurrency", 1)))
	for i := 0; i < limit; i++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for i := range jobs {
				if ctx.Err() != nil {
					return
				}
				answer := func() (answer result) {
					answer.index = i
					t := traceOf(ctx)
					t.group, t.groups = i+1, len(groups)
					groupCtx := withTrace(ctx, t)
					defer func() {
						if cause := recover(); cause != nil {
							s.event(groupCtx, "contract.panic", "error", failureSite(cause))
							answer.err = errors.New("模型配置或比对输入无效")
						}
					}()
					reader := contractGroupReader{
						server: s, owner: op.OwnerID, model: model, prompt: prompt, base: base, lookup: lookup,
						saved: object(partial[strconv.Itoa(i)]),
						save: func(path string, part M) {
							answers <- result{index: i, path: path, part: part}
						},
					}
					answer.rows, answer.err = reader.read(groupCtx, groups[i], "", num(model, "max_retries", 1))
					return
				}()
				answers <- answer
				if answer.err != nil {
					return
				}
			}
		}()
	}
	go func() { workers.Wait(); close(answers) }()
	var failure error
	for answer := range answers {
		if answer.err != nil {
			if failure == nil {
				failure = fmt.Errorf("第 %d/%d 组条款：%w", answer.index+1, len(groups), answer.err)
				cancel(errOtherGroup)
				s.event(ctx, "contract.first_failure", "error", M{"group": answer.index + 1, "groups": len(groups)})
			}
			continue
		}
		key := strconv.Itoa(answer.index)
		if answer.part != nil {
			saved := false
			s.writeOp(op.ID, op.OwnerID, func(_ *gorm.DB, _ *Operation, b M) {
				partial := object(b["partial_chunks"])
				if partial == nil {
					partial = M{}
					b["partial_chunks"] = partial
				}
				group := object(partial[key])
				if group == nil {
					group = M{}
					partial[key] = group
				}
				group[answer.path] = answer.part
				saved = true
			})
			if saved {
				s.event(ctx, "contract.checkpoint_saved", "info", M{"group": answer.index + 1, "groups": len(groups), "part": answer.path, "left_complete": answer.part["left"] != nil})
			}
			continue
		}
		output[answer.index] = answer.rows
		completed := 0
		s.writeOp(op.ID, op.OwnerID, func(_ *gorm.DB, _ *Operation, b M) {
			parts := object(b["chunks"])
			if parts == nil {
				parts = M{}
			}
			parts[key] = answer.rows
			delete(object(b["partial_chunks"]), key)
			b["chunks"] = parts
			completed = len(parts)
			b["done"] = completed
		})
		// writeOp only calls its callback for running jobs and returns after commit.
		if completed > 0 {
			verified := 0
			for _, r := range answer.rows {
				if flag(r, "verified") {
					verified++
				}
			}
			s.event(ctx, "contract.group_saved", "info", M{"group": answer.index + 1, "groups": len(groups), "items": len(answer.rows), "verified_items": verified, "completed_groups": completed})
		}
	}
	if failure != nil {
		return nil, failure
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return output, nil
}

func (s *Server) confirmContractRules(c *gin.Context) {
	m := read(c)
	u := who(c)
	var init Operation
	check(s.visibleContractRules(c).Select("id,owner_id,parent_id").Where("id=?", c.Param("id")).Take(&init))
	c.Set("operation_id", init.ID)
	txUsers(s.db, []string{init.OwnerID, u.ID}, func(d *gorm.DB, users map[string]User) {
		project := approvalProject(d, s.sharedWorkspace, init.ParentID, true)
		if users[u.ID].Role != "manager" || users[u.ID].Status != "active" || str(unpack(project.Body), "manager_id") != u.ID {
			reject(403, "forbidden", "仅当前指派的项目经理可以确认")
		}
		op := operation(d, init.OwnerID, init.ID)
		b := unpack(op.Body)
		if op.Status != "completed" {
			conflict("请等待比对完成")
		}
		if str(b, "confirmed_at") != "" {
			conflict("这份规则已确认")
		}
		f := object(b["contract"])
		current := materialView(entity(d, op.OwnerID, "material", str(f, "id")))
		if !sameContractRevision(f, current) {
			conflict("合同已更新，请按最新修订生成草稿")
		}
		latest := map[string]string{}
		depsNow := map[string]bool{}
		primary := str(b, "source_contract_id")
		for _, prev := range confirmedContracts(d, op.OwnerID, op.ParentID) {
			old := unpack(prev.Body)
			id := str(object(old["contract"]), "id")
			latest[id] = prev.ID
			if id != str(f, "id") && primary != "" && (id == primary || str(old, "source_contract_id") == primary) {
				depsNow[id] = true
			}
		}
		if latest[str(f, "id")] != str(b, "predecessor") {
			conflict("已有更新的确认版本，请重新生成草稿")
		}
		if len(depsNow) != len(maps(b["dependencies"])) {
			conflict("关联的合同规则已更新，请重新比对补充协议")
		}
		for _, dep := range maps(b["dependencies"]) {
			if latest[str(object(dep["contract"]), "id")] != str(dep, "id") {
				conflict("关联的合同规则已更新，请重新比对补充协议")
			}
		}
		rows := maps(b["rows"])
		decisions := maps(m["decisions"])
		chosen := byID(decisions)
		if len(chosen) != len(decisions) {
			invalid("每个条款只能提交一个明确决定")
		}
		rowByID := byID(rows)
		for id := range chosen {
			if rowByID[id] == nil {
				invalid("包含不属于当前草稿的条款决定")
			}
		}
		for _, r := range rows {
			dec := chosen[str(r, "id")]
			if dec == nil {
				// Folded reference-only rows may be omitted and safely default to ignore
				// (never auto-accepted into audit). Active rows strictly require a decision.
				if str(r, "review_tier") == reviewTierReference {
					r["decision"] = M{"action": "ignore"}
					continue
				}
				invalid("每个条款都需要一个明确决定")
			}
			action := str(dec, "action")
			if !has([]string{"accept", "edit", "ignore"}, action) {
				invalid("请逐项采纳、修改或忽略")
			}
			effectiveRelation := str(r, "relation")
			if action == "edit" && dec["relation"] != nil {
				effectiveRelation = required(dec, "relation")
				target := str(dec, "target_id")
				if !has([]string{"covered", "partial", "new", "conflict"}, effectiveRelation) || (effectiveRelation == "new" && target != "") || (effectiveRelation != "new" && byID(maps(b["base_points"]))[target] == nil) {
					invalid("请选择与分类对应的已有规则")
				}
			}
			if action != "ignore" && !flag(r, "verified") {
				invalid("引文或关联规则未通过校验，请忽略或重新生成")
			}
			if action == "edit" && strings.TrimSpace(centerText(dec, "standard", 4000)) == "" {
				invalid("请填写修改后的标准")
			}
			if action != "ignore" && (effectiveRelation == "conflict" || str(r, "relation") == "conflict") && strings.TrimSpace(centerText(dec, "note", 2000)) == "" {
				invalid("请说明冲突的处理依据")
			}
			r["decision"] = pick(dec, "action", "note")
			if action == "edit" && dec["relation"] != nil {
				merge(object(r["decision"]), pick(dec, "relation", "target_id"))
			}
			if action == "edit" {
				object(r["decision"])["standard"] = strings.TrimSpace(str(dec, "standard"))
			}
		}
		if len(stringsOf(f["warnings"])) > 0 && !flag(m, "warnings_reviewed") {
			invalid("请先核对合同识读提示")
		}
		if raw, provided := m["manual"]; provided {
			list, ok := raw.([]any)
			if !ok || len(list) > 200 {
				invalid("补录条款列表无效")
			}
			parsed := parseBody(d, op.OwnerID, str(f, "parse_version_id"))
			for _, v := range list {
				item := object(v)
				if item == nil {
					invalid("补录条款无效")
				}
				row := manualContractRow(f, maps(parsed["segments"]), byID(maps(b["base_points"])), item)
				if chosen[str(row, "id")] != nil {
					invalid("重复补录同一条款")
				}
				rows = append(rows, row)
				chosen[str(row, "id")] = row
			}
		}
		accepted := map[string]bool{}
		for _, r := range rows {
			dec := object(r["decision"])
			if str(dec, "action") != "ignore" {
				target := str(r, "target_id")
				if dec["relation"] != nil {
					target = str(dec, "target_id")
				}
				accepted[target] = true
			}
		}
		unmatched := []string{}
		for _, p := range maps(b["base_points"]) {
			if !accepted[str(p, "id")] {
				unmatched = append(unmatched, str(p, "id"))
			}
		}
		b["unmatched"] = unmatched
		b["warnings_reviewed"] = flag(m, "warnings_reviewed")
		b["rows"] = rows
		b["confirmed_at"] = time.Now().UTC().Format("2006-01-02T15:04:05.000000000Z")
		b["confirmed_by"] = actorSnapshot(users[u.ID])
		b["stage"] = "confirmed"
		b["id"] = op.ID
		op.Body = pack(b)
		check(d.Save(&op))
	})
	ok(c, M{"id": init.ID})
}

// A manual addition is grounded in the same frozen parse as the model rows.
func manualContractRow(file M, segments []M, base map[string]M, item M) M {
	title := strings.TrimSpace(centerText(item, "title", 240))
	standard := strings.TrimSpace(centerText(item, "standard", 4000))
	quote := strings.TrimSpace(centerText(item, "quote", 4000))
	locator := strings.TrimSpace(centerText(item, "locator", 240))
	if title == "" || standard == "" || quote == "" {
		invalid("补录须填写条款标题、核验标准和合同原文")
	}
	target := str(item, "target_id")
	relation := "new"
	if target != "" {
		if base[target] == nil {
			invalid("补录关联的规则无效")
		}
		relation = "partial"
	}
	var match M
	for _, seg := range segments {
		if locator != "" && str(seg, "locator_label") != locator {
			continue
		}
		body := str(seg, "text")
		ref, ok := citation(passage{file: file, seg: seg, text: body}, quote)
		if !ok {
			continue
		}
		if match != nil || strings.Count(body, quote) > 1 {
			invalid("补录引文有多个位置，请填写准确位置或延长引文")
		}
		match = M{"id": digest([]byte(pack([]any{ref, title, target, standard})))[:24], "title": title, "standard": standard, "quote": quote, "citation": ref, "context": body, "relation": relation, "target_id": target, "verified": true, "review_tier": reviewTierMandatory, "difference": "经理按合同原文补录", "manual": true, "decision": M{"action": "accept"}}
	}
	if match == nil {
		invalid("补录原文未能在合同快照逐字定位，请核对引文与位置")
	}
	return match
}

func sameContractRevision(file, other M) bool {
	return str(file, "id") != "" && str(file, "id") == str(other, "id") && str(file, "sha256") == str(other, "sha256") && str(file, "parse_version_id") != "" && str(file, "parse_version_id") == str(other, "parse_version_id") && str(file, "revision_id") == str(other, "revision_id")
}

func mergeDecisions(points []M, b M) []M {
	index := byID(points)
	// If a selected component already checks this exact new clause, attach its
	// current project evidence to that point instead of creating a second one.
	for _, p := range points {
		for _, key := range stringsOf(p["transferred_clauses"]) {
			index[key] = p
		}
	}
	base := byID(maps(b["base_points"]))
	for _, row := range maps(b["rows"]) {
		dec := object(row["decision"])
		if !flag(row, "verified") || !has([]string{"accept", "edit"}, str(dec, "action")) {
			continue
		}
		id := str(row, "target_id")
		relation := str(row, "relation")
		if dec["relation"] != nil {
			relation = str(dec, "relation")
			id = str(dec, "target_id")
		}
		target := id
		p := index[id]
		standard := contractStandard(row)
		if id == "" {
			ref := object(row["citation"])
			id = projectClauseID(str(b, "id"), standard, str(ref, "quote"))
			if p = index[id]; p == nil {
				p = M{"id": id, "code": "HT-" + str(row, "id")[:8], "version_id": b["id"], "rule_type": "custom", "category": "合同履约", "severity": "major", "title": row["title"], "standard": standard, "project_contract_point": true}
			}
		} else if p == nil {
			p = base[id]
		}
		if p == nil {
			continue
		}
		if index[id] == nil {
			index[id] = p
			points = append(points, p)
		}
		cites := rowCitations(row)
		if len(cites) == 0 {
			if ref := object(row["citation"]); ref != nil {
				cites = []M{ref}
			}
		}
		for _, ref := range cites {
			basisLine := strings.TrimSpace(str(ref, "display_filename") + " " + str(ref, "locator_label") + "：" + str(ref, "quote"))
			if basisLine != "" && !strings.Contains(str(p, "contract_basis"), basisLine) {
				p["contract_basis"] = strings.TrimSpace(str(p, "contract_basis") + "\n" + basisLine)
			}
		}
		p["requires_contract_basis"] = true
		p["basis_scope"] = "project_contract"
		if target != "" && relation == "conflict" {
			p["standard"] = "既有检查标准：" + str(p, "standard") + "\n以上与本项目合同冲突之处，按经理确认的以下标准核验：" + standard
			p["evidence_guidance"] = str(p, "evidence_guidance") + "\n冲突部分的内部要求仅作内部检查，供应商义务以经理确认的合同条款为据。"
		}
		if target != "" && relation != "conflict" && (relation != "covered" || str(dec, "action") == "edit") {
			p["standard"] = str(p, "standard") + "\n本项目合同核验标准：" + standard
		}
		if note := str(dec, "note"); note != "" {
			p["evidence_guidance"] = str(p, "evidence_guidance") + "\n经理确认的适用口径：" + note
		}
		for _, ref := range cites {
			auditRef := merge(M{}, ref)
			delete(auditRef, "context")
			p["contract_rule_refs"] = append(maps(p["contract_rule_refs"]), M{"draft_id": b["id"], "row_id": row["id"], "citation": auditRef, "decision": dec})
		}
	}
	return points
}

func applyContractRules(d *gorm.DB, owner, project string, files, points, versions []M) ([]M, []M) {
	fileMap := byID(files)
	versionsByID := byID(versions)
	activeDocs := map[string]string{}
	ops := confirmedContracts(d, owner, project)
	for _, op := range ops {
		f := object(unpack(op.Body)["contract"])
		if sameContractRevision(f, fileMap[str(f, "id")]) {
			activeDocs[str(f, "id")] = op.ID
		}
	}
	for _, op := range ops {
		b := unpack(op.Body)
		f := object(b["contract"])
		if activeDocs[str(f, "id")] != op.ID {
			continue
		}
		for _, v := range maps(b["versions"]) {
			if versionsByID[str(v, "id")] == nil {
				conflict("当前项目合同规则所用的基准版本与本次选择不同，请选择相同版本或重新比对合同")
			}
		}
		for _, dep := range maps(b["dependencies"]) {
			if activeDocs[str(object(dep["contract"]), "id")] != str(dep, "id") {
				conflict("补充协议依赖的合同规则版本不同，请同时选择对应合同或重新比对")
			}
		}
		points = mergeDecisions(points, b)
		unmatched := map[string]bool{}
		for _, id := range stringsOf(b["unmatched"]) {
			unmatched[id] = true
		}
		for _, p := range points {
			if unmatched[str(p, "id")] {
				if str(p, "basis_scope") == "" {
					p["basis_scope"] = "internal_check"
				}
				p["evidence_guidance"] = str(p, "evidence_guidance") + "\n本次比对未在《" + str(f, "name") + "》定位此项。可按内部规则核验；认定供应商违约须另有明确合同引文。"
			}
		}
		versions = append(versions, M{"id": op.ID, "name": "项目合同 · " + str(f, "name"), "project_id": project, "contract": f, "confirmed_at": b["confirmed_at"], "confirmed_by": b["confirmed_by"]})
	}
	return points, versions
}
