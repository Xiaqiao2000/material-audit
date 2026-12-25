package main

import (
	"strings"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

const transferDomain = "contract-rule-transfer-v1"

// The client chooses rows and optional merge destinations. All rule text and
// references come from the immutable, confirmed operation in this workspace.
func (s *Server) transferContractRules(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	mode := c.Query("mode")
	if !has([]string{"preview", "commit"}, mode) {
		invalid("请选择预览或确认转入")
	}
	m, actor, owner := read(c), who(c), s.workspaceID(c)
	target := ruleImportTarget{
		tagID: required(m, "tag_id"), versionID: centerText(m, "version_id", 32),
		name: strings.TrimSpace(centerText(m, "version_name", 64)),
	}
	if (target.versionID == "") == (target.name == "") {
		invalid("请选择已有草稿或填写新版本名称")
	}
	selected := map[string]string{}
	input, okList := m["rows"].([]any)
	if !okList || len(input) == 0 {
		invalid("请至少选择一条已采纳的合同条款")
	}
	for _, raw := range input {
		r := object(raw)
		id := required(r, "id")
		if _, seen := selected[id]; seen {
			invalid("同一合同条款不可重复选择")
		}
		selected[id] = centerText(r, "merge_point_id", 32)
	}

	var result M
	tx(s.db, owner, func(d *gorm.DB) {
		var op Operation
		check(d.Where("id=? AND owner_id=? AND type=? AND deleted_at IS NULL", c.Param("id"), owner, contractRuleJob).Take(&op))
		c.Set("operation_id", op.ID)
		if op.ID != c.Param("id") {
			absent()
		}
		body := unpack(op.Body)
		body["id"] = op.ID
		if op.Status != "completed" || str(body, "stage") != "confirmed" || str(body, "confirmed_at") == "" {
			conflict("请先由项目经理确认项目规则")
		}
		tag, name, existing := target.resolve(d, owner)
		if flag(unpack(tag.Body), "is_global") {
			conflict("请选用具体组件，合同条款不能直接转入全局规则")
		}
		plan, writes := planContractTransfer(body, selected, existing)
		merge(plan, M{"tag_id": tag.ID, "tag_name": tag.Name, "version_id": target.versionID,
			"version_name": name, "existing": len(existing)})
		hash := digest([]byte(pack([]any{owner, op.ID, op.Body, selected, existing})))
		if mode == "preview" {
			if len(writes) > 0 {
				plan["preview_key"] = s.issueImportKey(transferDomain, actor.ID, hash, plan)
			}
			result = plan
			return
		}
		if len(writes) == 0 || !s.validImportKey(str(m, "preview_key"), transferDomain, actor.ID, hash, plan) {
			conflict("预览已过期、条款选择或目标草稿已变化，请重新预览")
		}
		id := target.draft(d, owner)
		for _, w := range writes {
			if w.point.ID == "" {
				w.body["version_id"] = id
				createEntity(d, owner, "point", id, str(w.body, "title"), w.body)
			} else {
				updateEntity(d, &w.point, w.body)
			}
		}
		s.logWorkspaceChange(d, actor, "transfer_rules", "version", id, name)
		result = pick(plan, "tag_id", "created", "merged", "skipped")
		result["version_id"] = id
	})
	ok(c, result)
}

type transferWrite struct {
	point Entity
	body  M
}

func containsContractStandard(existing, standard string) bool {
	return strings.Contains("\n"+strings.TrimSpace(existing)+"\n", "\n"+strings.TrimSpace(standard)+"\n")
}

func projectClauseID(draftID, standard, quote string) string {
	return digest([]byte(pack([]string{draftID, strings.Join(strings.Fields(standard), " "), strings.Join(strings.Fields(quote), " ")})))[:32]
}

// Prior contract quotations belong to the rule editor, not the evidence for
// another audit. Keep matching keys only for standards that are still intact.
func componentReviewPoint(e Entity) M {
	p := view(e)
	sources := maps(p["contract_sources"])
	delete(p, "contract_sources")
	var keys []string
	for _, src := range sources {
		if containsContractStandard(str(p, "standard"), str(src, "standard")) {
			keys = append(keys, projectClauseID(str(src, "draft_id"), str(src, "standard"), str(src, "quote")))
		}
	}
	if len(keys) > 0 {
		p["transferred_clauses"] = keys
	}
	return p
}

func contractStandard(row M) string {
	if decision := object(row["decision"]); str(decision, "action") == "edit" {
		return str(decision, "standard")
	}
	return str(row, "standard")
}

// Work in the contract's original order, even after filtering or pagination.
// Multiple clauses merged into one point share a single pending update.
func planContractTransfer(draft M, selected map[string]string, existing []Entity) (M, []*transferWrite) {
	targets := map[string]*transferWrite{}
	codes, titles, pairs, transferred := map[string]bool{}, map[string]bool{}, map[string]bool{}, map[string]bool{}
	key := func(title, standard string) string {
		return pack([]string{strings.TrimSpace(title), strings.TrimSpace(standard)})
	}
	for _, e := range existing {
		b := unpack(e.Body)
		targets[e.ID] = &transferWrite{e, b}
		codes[strings.ToLower(str(b, "code"))] = true
		titles[strings.TrimSpace(str(b, "title"))] = true
		pairs[key(str(b, "title"), str(b, "standard"))] = true
		for _, src := range maps(b["contract_sources"]) {
			if str(src, "draft_id") == str(draft, "id") {
				transferred[str(src, "row_id")] = true
			}
		}
	}
	rows := []M{}
	var writes []*transferWrite
	changed := map[string]bool{}
	created, merged, skipped := 0, 0, 0
	for i, r := range maps(draft["rows"]) {
		id := str(r, "id")
		mergeID, chosen := selected[id]
		if !chosen {
			continue
		}
		dec, cite := object(r["decision"]), object(r["citation"])
		if !flag(r, "verified") || !has([]string{"accept", "edit"}, str(dec, "action")) ||
			str(cite, "quote") == "" || str(cite, "quote") != str(r, "quote") {
			invalid("仅可转入引文已核验且已采纳的条款")
		}
		title, standard := strings.TrimSpace(str(r, "title")), strings.TrimSpace(contractStandard(r))
		if title == "" || standard == "" {
			invalid("条款缺少标题或核验标准")
		}
		dst := targets[mergeID]
		if mergeID != "" && dst == nil {
			invalid("合并目标须为该草稿内的审核点")
		}
		item := M{"id": id, "row": i + 1, "title": title, "standard": standard, "code": "", "message": ""}
		rows = append(rows, item)
		pair := key(title, standard)
		if transferred[id] || pairs[pair] {
			item["action"], item["message"] = "skip", "相同标题和标准已存在"
			if transferred[id] {
				item["message"] = "该条款已转入此草稿"
			}
			skipped++
			continue
		}
		var notes []string
		if str(r, "relation") == "conflict" || str(dec, "relation") == "conflict" {
			notes = append(notes, "原条款涉及冲突，请核对适用范围")
		}
		if dst == nil {
			if titles[strings.TrimSpace(title)] {
				notes = append(notes, "同名审核点的标准不同，请核对是否应合并")
			}
			code := "HT-" + digest([]byte(pack([]string{str(draft, "id"), id})))[:8]
			for codes[strings.ToLower(code)] {
				code = "HT-" + digest([]byte(code))[:8]
			}
			codes[strings.ToLower(code)] = true
			item["action"], item["code"] = "create", code
			item["title"] = truncateTitle(title)
			if item["title"] != title {
				notes = append(notes, "标题已缩短到 255 字")
			}
			dst = &transferWrite{body: M{"title": item["title"], "code": code, "standard": standard,
				"category": "合同履约", "rule_type": "custom", "severity": "major", "requires_contract_basis": true,
				"contract_basis": "请依据本次审核所选合同核实适用条款"}}
			writes = append(writes, dst)
			created++
		} else {
			b := dst.body
			if !changed[mergeID] {
				writes = append(writes, dst)
				changed[mergeID] = true
			}
			if !containsContractStandard(str(b, "standard"), standard) {
				b["standard"] = str(b, "standard") + "\n" + standard
			}
			b["requires_contract_basis"] = true
			item["action"], item["merge_point_id"] = "merge", mergeID
			item["code"], item["title"] = b["code"], b["title"]
			merged++
		}
		cites := rowCitations(r)
		if len(cites) == 0 {
			cites = []M{cite}
		}
		for _, rc := range cites {
			source := M{"draft_id": draft["id"], "row_id": id, "row": i + 1, "contract_name": object(draft["contract"])["name"],
				"locator_label": rc["locator_label"], "quote": rc["quote"], "standard": standard}
			dst.body["contract_sources"] = append(maps(dst.body["contract_sources"]), source)
		}
		item["message"] = strings.Join(notes, "；")
		titles[strings.TrimSpace(title)], pairs[pair] = true, true
	}
	if len(rows) != len(selected) {
		invalid("请只选择本次确认记录内的有效条款")
	}
	for _, row := range rows {
		if dst := targets[str(row, "merge_point_id")]; dst != nil {
			row["standard"] = dst.body["standard"]
		}
	}
	return M{"rows": rows, "created": created, "merged": merged, "skipped": skipped}, writes
}
