package main

import (
	"fmt"
	"strings"
)

// The domain checkers consume the same frozen evidence. A nil result means
// the original rule still needs semantic review; it is never a default pass.
type domainChecker interface {
	finding(string, M) M
	fileChecks(string) []M
}

type pointReviewPlan struct {
	local          M
	explicit       M
	files          []M
	inScope        []bool
	direct         bool
	full           *fullPointReview // requires a validated model receipt for every group
	fallbackAlerts map[int]byte     // non-nil only on a verified continuation after truncation
}

type sharedPlan struct {
	compact bool
	scope   scopeIndex
	blocked map[string]bool
	points  map[string]*pointReviewPlan
}

func makeSharedPlan(b M, set evidenceSet, model M, issue string) *sharedPlan {
	proto := auditProtocolFlags(b)
	if !proto.Ten || set.index == nil || len(set.reviewFacts) == 0 {
		return nil
	}
	points := reviewPoints(b)
	enabled := proto.Compact
	for _, p := range points {
		if strings.HasPrefix(reviewedDomain(p), "R-") {
			enabled = true
			break
		}
	}
	plan := &sharedPlan{compact: proto.Compact, scope: indexScope(set), points: map[string]*pointReviewPlan{}, blocked: map[string]bool{}}
	// A rule that needs an unread piece cannot finish. Retain valid
	// reading receipts, and spend the model budget on independent rules.
	for i, missing := range plan.scope.missing {
		if !missing {
			continue
		}
		doc := plan.scope.files[str(set.reviewFacts[i].original.file, "id")]
		for _, p := range points {
			if !enabled || doc.includes(reviewedDomain(p)) {
				plan.blocked[str(p, "id")] = true
			}
		}
	}
	if !enabled || issue != "" {
		return plan
	}
	noBody := plan.compact && missingOriginal(set, plan.scope)
	mayReadDirect := !plan.compact || !noBody && !tableGap(b) && structuredDossier(set)
	var events *serviceEvents
	var inventory, scores, services domainChecker
	for _, p := range points {
		code := reviewedDomain(p)
		if code == "" && !proto.Compact {
			continue
		}
		var checker domainChecker
		switch code {
		case "timeline", "R-A02", "R-C01", "R-C02", "R-C03", "R-C04", "R-B01", "R-B03", "R-B04", "R-D02":
			if events == nil {
				events = inspectBatchEvents(set, proto.Compact)
			}
			checker = events
		case "completeness", "R-A01", "R-A03", "R-A04", "R-A06", "R-D04":
			if inventory == nil {
				inventory = inspectDeliveries(set)
			}
			checker = inventory
		case "contradiction", "R-D01", "R-B07":
			if services == nil {
				services = inspectServiceFacts(set)
			}
			checker = services
		case "R-E01", "R-E02", "R-E03":
			if scores == nil {
				scores = inspectScoreRules(b, set)
			}
			checker = scores
		}
		id := str(p, "id")
		task := &pointReviewPlan{inScope: make([]bool, len(set.reviewFacts))}
		cost := 0
		unresolved := map[string]bool{}
		for i, f := range set.reviewFacts {
			file := str(f.original.file, "id")
			doc := plan.scope.files[file]
			if !doc.includes(code) {
				continue
			}
			task.inScope[i] = true
			cost += plan.scope.cost[i]
			if doc.manual || plan.scope.missing[i] {
				unresolved[file] = true
			}
		}
		if checker != nil {
			for _, row := range checker.fileChecks(code) {
				file := str(row, "file_id")
				if doc := plan.scope.files[file]; doc != nil && !doc.contract && !unresolved[file] && doc.includes(code) {
					task.files = append(task.files, row)
				}
			}
			if !noBody && len(unresolved) == 0 {
				task.local = checker.finding(code, p)
			}
		}
		// Existing explicit checks can only raise an issue. A warning or
		// unreadable form does not replace the semantic review.
		task.explicit = ruleFinding(p, set)
		if contractOverride(p) && !has([]string{"contract_required", "contract_unreadable", "unreadable_material"}, str(task.explicit, "diagnostic_code")) {
			task.explicit = nil
		}
		if proto.Compact && !strings.HasPrefix(code, "R-") {
			// A date reversal or missing attachment proves a particular
			// defect, not that the rest of an open-ended rule was checked.
			// Keep the issue, but still require full independent synthesis.
			task.explicit = compactIssues(task.explicit, task.local)
			if code == "timeline" && proto.InspectionClock {
				if warning := events.clockOrder(p, set.passages); warning != nil {
					task.explicit = compactIssues(task.explicit, warning)
					task.explicit["synthesis_review_required"] = true
				}
			}
			task.local = nil
		} else if r := task.explicit; r != nil {
			switch str(r, "diagnostic_code") {
			case "contract_required", "contract_unreadable":
				task.local = r
			default:
				if task.local != nil || str(r, "verdict") == "fail" {
					task.local = r
				}
			}
		}
		if noBody {
			// Preserve adverse observations, but do not certify the full dossier locally.
			task.local = nil
		}
		// For a bounded, verified dossier the synthesis can read every
		// applicable original directly. Larger sets retain windowed semantic
		// classification with the existing section and conflict safeguards.
		task.direct = mayReadDirect && len(unresolved) == 0 && cost > 0 && cost+len(pack(strictInputPoint(p)))+2048 < synthesisBudget(model, strictSynthesisPrompt)*2/3
		plan.points[id] = task
	}
	return plan
}

// "G" means context to be read in full at synthesis, not support for a
// verdict. Only server-produced local receipts can contain this mark.
// "N" is restricted to excluded document types. No missing reading earns
// credit for an in-scope unit, including on retries.
func (plan *sharedPlan) window(w strictWindow, p M) (receipt M, blocked bool) {
	if plan == nil {
		return nil, false
	}
	id := str(p, "id")
	if plan.blocked[id] {
		return nil, true
	}
	task := plan.points[id]
	n := len(w.sources)
	if w.first < 0 || w.first+n > len(plan.scope.missing) || n == 0 {
		return nil, true
	}
	related := 0
	partial := false
	for i := w.first; i < w.first+n; i++ {
		if task == nil || task.inScope[i] {
			if plan.scope.missing[i] {
				return nil, true
			}
			related++
		} else if plan.scope.missing[i] {
			partial = true
		}
	}
	// A mixed window can contain an unrelated unread segment. Never give
	// it to the classifier. Require every applicable original at synthesis.
	if task == nil || related > 0 && task.local == nil && !task.direct && !partial {
		return nil, false
	}
	mark := func(start, end int) byte {
		for _, ok := range task.inScope[w.first+start : w.first+end] {
			if ok {
				return 'G'
			}
		}
		return 'N'
	}
	var marks []byte
	reason := "已对照文档类型、正文和内嵌表，本批原片不属于该项的取证范围。"
	if related > 0 {
		reason = fmt.Sprintf("已匹配 %d 片相关原文，保留完整上下文供本项综合核验。", related)
		if task.local != nil {
			reason = "已按本项核对原始记录，详见本项结论与引文。"
		}
	}
	key := w.pointKey(p)
	r := M{"batch": w.input["batch"], "batch_id": key[:24], "point_id": id, "first": w.first, "check_method": "local", "reason": reason, "citations": []M{}}
	if len(w.groups) > 0 {
		start := 0
		for _, g := range w.groups {
			if g.end <= start || g.end > n {
				return nil, true
			}
			marks = append(marks, mark(start, g.end))
			start = g.end
		}
		if start != n {
			return nil, true
		}
		r["first_group"], r["group_ends"] = w.groupOffset, w.groupEnds()
	} else {
		for j := range w.sources {
			marks = append(marks, mark(j, j+1))
		}
	}
	r["marks"] = string(marks)
	r["hash"] = strictReceiptHash(key, r)
	if labels, ok := sourceMarks(r); !ok || len(labels) != n {
		return nil, true
	}
	return r, false
}

func (plan *sharedPlan) explicitFinding(p M, set evidenceSet) M {
	if plan != nil {
		if t := plan.points[str(p, "id")]; t != nil {
			return t.explicit
		}
		if contractOverride(p) {
			// Conflicting main and supplemental clauses require a reading
			// of the manager's confirmed terms. Old exclusions alone cannot
			// supersede a later amendment.
			r := ruleFinding(p, set)
			if !has([]string{"contract_required", "contract_unreadable", "unreadable_material"}, str(r, "diagnostic_code")) {
				return nil
			}
			return r
		}
	}
	return ruleFinding(p, set)
}

func (plan *sharedPlan) describe(row M, p M, checked M) {
	if plan == nil {
		return
	}
	id := str(p, "id")
	checks := maps(row["file_checks"])
	delete(row, "file_checks")
	if g := str(p, "review_group"); g != "" {
		row["review_group"] = g
	}
	task := plan.points[id]
	if task != nil {
		// Never infer an outcome for an uncited file. Keep explicit local
		// evidence even if the batch could not finish.
		byFile := map[string]int{}
		var out []M
		for _, f := range task.files {
			out = mergeFileCheck(out, byFile, f)
		}
		if (str(row, "method") == "ai" || plan.compact) && pointFinished(row) {
			for _, f := range checks {
				file := str(f, "file_id")
				if doc := plan.scope.files[file]; doc != nil && !doc.contract && !doc.manual && doc.includes(reviewedDomain(p)) {
					out = mergeFileCheck(out, byFile, f)
				}
			}
		}
		if len(out) > 0 {
			merge(row, withFileChecks(p, row, out))
		}
	}
	hasLocal, hasAI := false, false
	for _, raw := range object(checked[id]) {
		if str(object(raw), "check_method") == "local" {
			hasLocal = true
		} else {
			hasAI = true
		}
	}
	if !hasLocal && !hasAI {
		if task != nil && len(task.files) > 0 {
			row["check_method"] = "local"
		}
		return
	}
	switch {
	case task != nil && task.local != nil && !hasAI:
		row["check_method"] = "local"
	case hasLocal || str(row, "method") == "rule" || task != nil && len(task.files) > 0:
		row["check_method"] = "hybrid"
	default:
		row["check_method"] = "ai"
	}
}

// Preserve the independent evidence of an additional defect. In particular a
// generic local doubt must not erase a concrete contradiction. An unmet
// contract prerequisite is always a limitation on the conclusion.
func compactIssues(primary, other M) M {
	isIssue := func(r M) bool { return has([]string{"fail", "missing", "doubt"}, str(r, "verdict")) }
	if !isIssue(other) {
		return primary
	}
	if !isIssue(primary) {
		return other
	}
	if has([]string{"contract_required", "contract_unreadable"}, str(primary, "diagnostic_code")) {
		// No model assertion can establish a requirement without its source.
		return merge(M{}, primary)
	}
	if str(primary, "verdict") == "doubt" && str(other, "verdict") != "doubt" {
		primary, other = other, primary
	}
	r := merge(M{}, primary)
	// Both findings have already been validated. Coalesce exact duplicate
	// lines only. A short line may be a distinct issue inside a longer one.
	combine := func(skip string, values ...string) string {
		seen := map[string]bool{"": true, skip: true}
		var lines []string
		for _, v := range values {
			for _, line := range strings.Split(v, "\n") {
				if !seen[line] {
					lines = append(lines, line)
					seen[line] = true
				}
			}
		}
		return strings.Join(lines, "\n")
	}
	if detail := combine(str(primary, "reason"), str(primary, "reason_detail"), str(other, "reason"), str(other, "reason_detail")); detail != "" {
		r["reason_detail"] = detail
	}
	r["suggestion"] = combine("", str(primary, "suggestion"), str(other, "suggestion"))
	if detail := combine("", str(primary, "suggestion_detail"), str(other, "suggestion_detail")); detail != "" {
		r["suggestion_detail"] = detail
	}
	if checks := maps(other["file_checks"]); len(checks) > 0 {
		r["file_checks"] = append(append([]M(nil), maps(primary["file_checks"])...), checks...)
	}
	refs := []M{}
	seen := map[string]bool{}
	for _, v := range []M{primary, other} {
		for _, ref := range maps(v["citations"]) {
			key := pack(pick(ref, "snapshot_file_id", "parse_version_id", "segment_id", "start", "end", "quote"))
			if !seen[key] {
				refs = append(refs, ref)
				seen[key] = true
			}
		}
	}
	r["citations"] = refs
	return r
}
