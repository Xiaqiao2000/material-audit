package main

import (
	"fmt"
	"reflect"
	"strings"

	"gorm.io/gorm"
)

// Walk retries only. Reaudits and new uploads are separate business versions.
func fullApprovalAudit(d *gorm.DB, owner string, a Audit) M {
	b := unpack(a.Body)
	if str(b, "mode") != "retry" || a.ParentID == "" || flag(b, "resume_full_text") || flag(b, "reconcile_disagreements") || flag(b, "fast_full_text") || flag(b, "strict_full_text") {
		return b
	}
	base := object(b["retry_base"])
	if base == nil {
		var parent Audit
		check(d.Where("owner_id=? AND id=?", owner, a.ParentID).Take(&parent))
		base = fullApprovalAudit(d, owner, parent)
	}
	full := merge(pick(b, "materials", "contracts", "coverage", "table_review", "table_state", "review_stage", "rule_versions", "model", "source_upload_operations", "title", "supersedes_id"), pick(base, "points", "results", "cross_findings", "non_contract_items"))
	oldResults := append([]M(nil), maps(full["results"])...)
	replaced := map[string]bool{}
	results := maps(full["results"])
	index := map[string]int{}
	for i, r := range results {
		index[str(r, "point_id")] = i
	}
	for _, r := range maps(b["results"]) {
		id := str(r, "point_id")
		if i, ok := index[id]; ok {
			results[i] = r
		} else {
			results = append(results, r)
		}
		replaced[id] = true
	}
	for _, k := range []string{"cross_findings", "non_contract_items"} {
		rows := []M{}
		for _, r := range maps(full[k]) {
			if !replaced[str(r, "point_id")] || !approvalMirror(r, oldResults) {
				rows = append(rows, r)
			}
		}
		full[k] = append(rows, maps(b[k])...)
	}
	full["results"] = results
	full["title"] = b["title"]
	return full
}

// Carry drafts only for unchanged items outside the selected rerun points.
func carryRetryDecisions(previous M, items, rerun []M) M {
	unchanged := map[string]M{}
	for _, item := range maps(previous["items"]) {
		unchanged[str(item, "key")] = item
	}
	for _, point := range rerun {
		delete(unchanged, "point:"+str(point, "id"))
	}
	drafts := object(previous["decisions"])
	out := M{}
	for _, item := range items {
		key := str(item, "key")
		if drafts[key] != nil && pack(item) == pack(unchanged[key]) {
			out[key] = drafts[key]
		}
	}
	return out
}

func approvalMirror(r M, rows []M) bool {
	for _, other := range rows {
		if str(r, "point_id") == "" || str(r, "point_id") != str(other, "point_id") {
			continue
		}
		same := true
		for _, k := range strings.Fields("reason suggestion reason_detail suggestion_detail citations") {
			if !reflect.DeepEqual(r[k], other[k]) {
				same = false
				break
			}
		}
		if same {
			return true
		}
	}
	return false
}

func approvalItem(key, title, verdict, reason, suggestion string, refs any) M {
	unverified := verdict == "incomplete"
	return M{"key": key, "title": title, "verdict": verdict, "reason": reason, "suggestion": suggestion, "required": verdict != "pass" && verdict != "not_applicable", "unverified": unverified, "citations": maps(refs)}
}

func batchApprovalSnapshot(b M) ([]M, []M) {
	files, items := []M{}, []M{}
	results := maps(b["results"])
	points := map[string]bool{}
	for i, r := range results {
		id := str(r, "point_id")
		points[id] = true
		key := fmt.Sprintf("result:%d", i)
		if id != "" {
			key = "point:" + id
		}
		v := approvalItem(key, str(r, "title"), str(r, "verdict"), str(r, "reason"), str(r, "suggestion"), r["citations"])
		merge(v, pick(r, "reason_detail", "suggestion_detail", "text_source"))
		items = append(items, v)
	}
	for _, p := range maps(b["points"]) {
		if !points[str(p, "id")] {
			items = append(items, approvalItem("point:"+str(p, "id"), str(p, "title"), "incomplete", "未取得此审核点结果。", "", nil))
		}
	}
	for _, k := range []string{"cross_findings", "non_contract_items"} {
		for i, r := range maps(b[k]) {
			if approvalMirror(r, results) {
				continue
			}
			v := approvalItem(fmt.Sprintf("%s:%d", k, i), str(r, "title"), "doubt", str(r, "reason"), str(r, "suggestion"), r["citations"])
			items = append(items, merge(v, pick(r, "reason_detail", "suggestion_detail")))
		}
	}
	items = append(items, tableApprovalItems(b)...)
	items = append(items, crossMaterialApprovalItems(b)...)
	for _, group := range []string{"materials", "contracts"} {
		groupFiles := maps(b[group])
		archives := snapshotArchives(groupFiles)
		for _, f := range groupFiles {
			id := str(f, "id")
			if v := str(f, "snapshot_file_id"); v != "" {
				id = v
			}
			file := merge(pick(f, "name", "sha256", "parse_version_id", "archive_path", "archive_name", "parse_status", "warnings", "snapshot_member_count", "checkbox_state", "checkbox_review"), M{"id": id, "type": group})
			exposeSelections(file)
			files = append(files, file)
			if archiveContainer(f, archives) {
				continue
			}
			read := readability(f)
			if fileNeedsManualReview(f) || has([]string{"unreadable", "unavailable", "partial"}, str(read, "state")) {
				pages := manualReviewPages(stringsOf(f["warnings"]))
				file["manual_review_pages"] = pages
				label := manualReviewPageLabel(pages)
				reason := "文件" + label + "含未核验内容，请下载送审原件人工复核或补齐材料。"
				switch str(file, "checkbox_state") {
				case "pending":
					reason = "文件" + label + "有复选框待核，请下载送审原件核对勾选状态、对应选项及行列。"
				case "legacy":
					reason = legacySelectionWarning
				}
				items = append(items, approvalItem("file:"+id, str(f, "name"), "incomplete", reason, "", []M{{"snapshot_file_id": id}}))
			}
		}
	}
	return files, items
}

func crossMaterialApprovalItems(b M) []M {
	cov := object(b["coverage"])
	cm := object(cov["cross_material"])
	if cm == nil {
		return nil
	}
	blocking := flag(cm, "manual_review_required") || flag(cm, "blocks_silent_pass")
	var items []M
	for i, br := range maps(cm["bridge_evidence"]) {
		st := str(br, "status")
		if st != "conflict" && st != "uncertain" {
			continue
		}
		var refs []M
		seen := map[string]bool{}
		addRef := func(fid, loc, quote string) {
			if fid == "" {
				return
			}
			k := fid + "\x00" + loc + "\x00" + quote
			if seen[k] {
				return
			}
			seen[k] = true
			ref := M{"snapshot_file_id": fid}
			if loc != "" {
				ref["locator_label"] = loc
			}
			if quote != "" {
				ref["quote"] = quote
			}
			refs = append(refs, ref)
		}
		for _, hop := range maps(br["hops"]) {
			addRef(str(hop, "file_id"), str(hop, "locator_label"), str(hop, "quote"))
		}
		if len(refs) == 0 {
			addRef(str(br, "from_file_id"), str(br, "locator_label"), str(br, "quote"))
			addRef(str(br, "to_file_id"), "", "")
		}
		title := str(br, "label")
		if title == "" {
			title = "跨材料核验待核项"
		}
		reason := str(br, "quote")
		if reason == "" {
			reason = "跨材料核验发现需人工复核的桥接冲突或重复副本线索。"
		}
		key := fmt.Sprintf("cross_material:%s", str(br, "id"))
		if str(br, "id") == "" {
			key = fmt.Sprintf("cross_material:%d", i+1)
		}
		items = append(items, approvalItem(key, title, "doubt", reason, "请下载送审原件逐份核实跨材料关联及重复文件线索后再决定。", refs))
	}
	if blocking && len(items) == 0 {
		var refs []M
		for _, dup := range maps(cm["duplicate_clusters"]) {
			for _, fid := range stringsOf(dup["file_ids"]) {
				if fid != "" {
					refs = append(refs, M{"snapshot_file_id": fid})
				}
			}
		}
		items = append(items, approvalItem("cross_material:review", "跨材料核验待人工复核", "doubt", "跨材料核验存在阻断静默放行的线索（重复重排副本、矛盾桥接或待核别名），须人工复核。", "请对照送审原件人工复核后再决定。", refs))
	}
	return items
}

func documentApprovalSnapshot(b M) ([]M, []M) {
	id := str(b, "material_id")
	files := []M{merge(pick(b, "name", "sha256", "parse_version_id"), M{"id": id, "type": "materials"})}
	r := object(b["report"])
	items := []M{}
	for i, f := range maps(r["findings"]) {
		ref := M{"snapshot_file_id": id, "quote": str(f, "quote")}
		row := approvalItem(fmt.Sprintf("finding:%d", i+1), "文档审核问题", "doubt", str(f, "issue"), str(f, "suggestion"), []M{ref})
		items = append(items, merge(row, pick(f, "basis", "severity")))
	}
	for i, w := range stringsOf(r["warnings"]) {
		items = append(items, approvalItem(fmt.Sprintf("warning:%d", i+1), "核验提示", "incomplete", w, "", []M{{"snapshot_file_id": id}}))
	}
	verdict := str(r, "conclusion")
	if verdict == "" {
		conflict("文档缺少可送审的完成报告")
	}
	if len(maps(r["findings"])) == 0 || verdict == "pass" {
		items = append(items, approvalItem("document:summary", "文档审核结论", verdict, str(r, "summary"), "", nil))
	}
	return files, items
}
