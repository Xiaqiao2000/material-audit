package main

import (
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

func checkedDecisions(m M, key string, old M) M {
	raw, ok := m[key]
	if !ok {
		return old
	}
	entries := object(raw)
	if entries == nil {
		invalid("处置清单格式无效")
	}
	out := M{}
	for id, v := range entries {
		row := object(v)
		if row == nil {
			invalid("处置内容格式无效")
		}
		fields := M{}
		for k, n := range map[string]int{"action": 32, "note": 4000, "evidence_file_id": 32, "stage": 128, "owner": 150, "due": 10} {
			if _, ok := row[k]; ok {
				fields[k] = strings.TrimSpace(centerText(row, k, n))
			}
		}
		out[id] = fields
	}
	return out
}

func validateExceptionTerms(row M) {
	if str(row, "stage") == "" || str(row, "note") == "" {
		invalid("例外须填写放行原因及适用阶段")
	}
	owner, due := str(row, "owner"), str(row, "due")
	if (owner == "") != (due == "") {
		invalid("补件责任人与期限须一起填写")
	}
	if due != "" {
		if _, err := time.Parse("2006-01-02", due); err != nil {
			invalid("补件期限须为有效日期")
		}
	}
}

func validateApprovalDecision(row M, files map[string]M) {
	if str(row, "note") == "" || files[str(row, "evidence_file_id")] == nil {
		invalid("人工核实或核销须填写意见并选择本次送审的证据")
	}
}

// Validate the submitted set as a whole at signature time. Drafts can be
// incomplete, but may never reference another report's file or finding.
func validateApprovalItems(b, decisions M, sign bool) bool {
	exception := false
	files := byID(maps(b["files"]))
	items := map[string]M{}
	for _, item := range maps(b["items"]) {
		id := str(item, "key")
		items[id] = item
		if sign && flag(item, "required") && object(decisions[id]) == nil {
			invalid("请先处置全部必审项")
		}
	}
	for key, v := range decisions {
		item := items[key]
		row := object(v)
		if item == nil {
			invalid("处置项不属于本次送审报告")
		}
		if file := str(row, "evidence_file_id"); file != "" && files[file] == nil {
			invalid("依据文件不属于本次送审快照")
		}
		switch str(row, "action") {
		case "verified":
			if sign {
				validateApprovalDecision(row, files)
			}
		case "rectify":
			if sign {
				invalid("仍有要求整改的审核项")
			}
		case "exception":
			if flag(item, "unverified") {
				invalid("未核验项须先人工核实或重新审核")
			}
			if sign {
				validateExceptionTerms(row)
			}
			exception = true
		default:
			invalid("无效的审核项处置结论")
		}
	}
	return exception
}

func validatePriorExceptions(rows []Entity, prior M, files map[string]M, sign bool) bool {
	renew := false
	open := map[string]bool{}
	for _, e := range rows {
		open[e.ID] = true
		if sign && object(prior[e.ID]) == nil {
			conflict("项目仍有未处置的历史例外，请刷新并逐项核销或续批")
		}
	}
	for id, v := range prior {
		if !open[id] {
			conflict("项目例外状态已更新，请刷新")
		}
		row := object(v)
		if f := str(row, "evidence_file_id"); f != "" && files[f] == nil {
			invalid("核销依据不属于本次送审快照")
		}
		switch str(row, "action") {
		case "close":
			if sign {
				validateApprovalDecision(row, files)
			}
		case "renew":
			if sign {
				validateExceptionTerms(row)
			}
			renew = true
		default:
			invalid("历史例外须选择核销或续批")
		}
	}
	return renew
}

func sealApprovalExceptions(d *gorm.DB, e Entity, b M, open []Entity, actor M) []M {
	out := []M{}
	prior := object(b["prior_exceptions"])
	for _, entry := range open {
		v := unpack(entry.Body)
		fields := object(prior[entry.ID])
		if str(fields, "action") == "close" {
			v["status"] = "closed"
		} else {
			for _, k := range []string{"stage", "owner", "due", "note"} {
				v[k] = str(fields, k)
			}
		}
		addApprovalEvent(v, str(fields, "action"), actor, str(fields, "note"), merge(pick(fields, "stage", "owner", "due", "evidence_file_id"), M{"approval_id": e.ID}))
		updateEntity(d, &entry, v)
		out = append(out, view(entry))
	}
	decisions := object(b["decisions"])
	for _, item := range maps(b["items"]) {
		row := object(decisions[str(item, "key")])
		if str(row, "action") != "exception" {
			continue
		}
		fields := merge(pick(row, "note", "stage", "owner", "due"), M{"title": str(item, "title"), "item_key": str(item, "key"), "approval_id": e.ID, "project_id": e.ParentID, "submitter_id": actorID(b["submitter"]), "status": "open"})
		addApprovalEvent(fields, "open", actor, str(row, "note"), M{"approval_id": e.ID})
		entry := createEntity(d, e.OwnerID, "approval_exception", e.ParentID, truncateTitle(str(item, "title")), fields)
		out = append(out, view(entry))
	}
	return out
}

func ledgerRevision(rows []Entity) string {
	keys := []string{}
	for _, e := range rows {
		keys = append(keys, e.ID+":"+digest([]byte(e.Body)))
	}
	return digest([]byte(strings.Join(keys, ";")))
}
func pendingReplacement(d *gorm.DB, e Entity) bool {
	var count int64
	check(d.Model(&Operation{}).Where("owner_id=? AND status IN ? AND body->>'$.replaces_approval_id'=?", e.OwnerID, []string{"queued", "running"}, e.ID).Count(&count))
	return count > 0
}

func (s *Server) approvalAction(c *gin.Context) {
	m := read(c)
	action := centerChoice(m, "action", "", "draft", "approve", "return", "withdraw")
	c.Set("approval_action", action)
	e := approvalRow(s.db, s.sharedWorkspace, c.Param("id"), false)
	txUsers(s.db, []string{e.OwnerID, who(c).ID}, func(d *gorm.DB, users map[string]User) {
		u := users[who(c).ID]
		if u.Status != "active" {
			reject(403, "forbidden", "账号已停用")
		}
		p := approvalProject(d, s.sharedWorkspace, e.ParentID, true)
		e = approvalRow(d, s.sharedWorkspace, e.ID, true)
		b := unpack(e.Body)
		s.routeApproval(d, unpack(p.Body), b)
		if !approvalParticipant(b, u) {
			reject(403, "forbidden", "无权处理该审批")
		}
		if !approvalOpen(b) || num(m, "version", -1) != num(b, "version", 0) {
			conflict("审批状态已变化，请刷新")
		}
		note := strings.TrimSpace(centerText(m, "note", 4000))
		actor := actorSnapshot(u)
		if action == "withdraw" {
			if actorID(b["submitter"]) != u.ID {
				reject(403, "forbidden", "仅提交人可撤回")
			}
			b["status"] = "withdrawn"
		} else {
			if u.Role != "manager" || str(b, "assignee_id") != u.ID {
				reject(403, "forbidden", "仅当前指派的项目经理可处理")
			}
			if pendingReplacement(d, e) {
				conflict("新版审核正在运行，请等待新版结果")
			}
			if action != "draft" && note == "" {
				invalid("请填写签批意见")
			}
			decisions := checkedDecisions(m, "decisions", object(b["decisions"]))
			prior := checkedDecisions(m, "prior_exceptions", object(b["prior_exceptions"]))
			sign := action == "approve"
			exception := validateApprovalItems(b, decisions, sign)
			open := approvalExceptions(d, p.ID, true)
			renew := validatePriorExceptions(open, prior, byID(maps(b["files"])), sign)
			if sign {
				revision := str(m, "ledger_revision")
				// Older clients label this same action as a request for another
				// manager's review. Require the updated form for a final release.
				if (exception || renew) && revision == "" {
					conflict("例外现由项目经理直接批准，请重新加载页面后确认签批")
				}
				if revision != "" && revision != ledgerRevision(open) {
					conflict("项目例外台账已更新，请刷新后签批")
				}
			}
			b["decisions"] = decisions
			b["prior_exceptions"] = prior
			switch action {
			case "draft": // Keep the current assignee.
			case "return":
				b["status"] = "returned"
			case "approve":
				b["status"] = "approved"
				if exception || renew {
					b["status"] = "approved_with_exception"
				}
				b["self_approved"] = u.ID == actorID(b["submitter"])
				b["exceptions"] = sealApprovalExceptions(d, e, b, open, actor)
			default:
				invalid("请选择审批操作")
			}
		}
		b["note"] = note
		addApprovalEvent(b, action, actor, note, nil)
		saveApproval(d, &e, b)
	})
	ok(c, s.approvalView(s.db, e, who(c), true))
}
