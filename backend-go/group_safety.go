package main

import "context"

// Preserve explanations for inspection while keeping an unsafe positive
// decision out of the final verdict. Do not spend another model call trying
// to argue away a recorded uncertainty.
func groupDoubt(p, row M, code, reason string, refs []M) M {
	result := finding(p, "doubt", "ai", code, reason, "对照原件及整改凭证复核所列疑点。", refs)
	if detail := str(row, "reason_detail"); detail != "" {
		result["reason_detail"] = "模型原说明（证据不足，不能据此放行）\n" + detail
	}
	return result
}

func markGroupOmissions(p, row M, omitted int) M {
	if omitted > 0 && has([]string{"pass", "not_applicable"}, str(row, "verdict")) {
		row = groupDoubt(p, row, "group_context_incomplete", "综合时未能附入全部同组原文，暂不能确认通过或不适用。", maps(row["citations"]))
	}
	row["omitted_related"] = omitted
	return row
}

// Include inherited, unselected points on a partial retry. A newly reviewed
// point supersedes its previous value.
func requiresGroupReview(b M) bool {
	if cov := object(b["coverage"]); cov != nil {
		if cm := object(cov["cross_material"]); cm != nil {
			if flag(cm, "manual_review_required") || flag(cm, "blocks_silent_pass") {
				return true
			}
			for _, br := range maps(cm["bridge_evidence"]) {
				if st := str(br, "status"); st == "conflict" || st == "uncertain" {
					return true
				}
			}
		}
	}
	if !indexedReview(b) && str(object(object(b["coverage"])["rule_review"]), "review_unit") != "group" {
		return false
	}
	all := priorFindings(b)
	for _, row := range maps(b["results"]) {
		all[str(row, "point_id")] = row
	}
	for _, row := range all {
		if flag(row, "manual_review_required") || flag(row, "synthesis_review_required") || num(row, "omitted_related", 0) > 0 || str(row, "diagnostic_code") == "unresolved_group_evidence" {
			return true
		}
	}
	return false
}

// Round robin by file, then within each file by group. The order is for
// optional context only. Directly cited, conflicting and uncertain sources
// keep their original required positions at the head of the request.
func groupContextOrder(facts []reviewFact, batches []M, required []bool, marks []byte) []int {
	byFile := map[string][][]int{}
	var ids []string
	for _, b := range batches {
		off := num(b, "first", 0)
		start := 0
		for _, end := range groupEnds(b) {
			var group []int
			for j := start; j < end; j++ {
				if !required[off+j] && marks[off+j] == 'G' {
					group = append(group, off+j)
				}
			}
			start = end
			if len(group) == 0 {
				continue
			}
			file := str(facts[group[0]].original.file, "id")
			if _, ok := byFile[file]; !ok {
				ids = append(ids, file)
			}
			byFile[file] = append(byFile[file], group)
		}
	}
	var result []int
	for len(ids) > 0 {
		next := ids[:0]
		for _, id := range ids {
			groups := byFile[id]
			row := groups[0]
			result = append(result, row[0])
			groups = groups[1:]
			if len(row) > 1 {
				groups = append(groups, row[1:])
			}
			if len(groups) > 0 {
				next = append(next, id)
			}
			byFile[id] = groups
		}
		ids = next
	}
	return result
}

func auditPlanReason(b M, set evidenceSet, grouped bool) string {
	if grouped {
		return "group"
	}
	if !groupVersion(b) {
		return "legacy"
	}
	for _, files := range [][]M{set.files, set.contracts} {
		for _, file := range files {
			if fileNeedsManualReview(file) {
				return "manual_review"
			}
		}
	}
	if !groupEligible(b, set) {
		return "unstructured"
	}
	return "capacity_or_singletons"
}

func (s *Server) recordVerificationPlan(ctx context.Context, b M, set evidenceSet, groups, windows int) {
	s.event(ctx, "audit.verification_plan", "info", M{"reason": auditPlanReason(b, set, groups > 0), "groups": groups, "windows": windows, "units": len(set.reviewFacts)})
}
