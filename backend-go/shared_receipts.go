package main

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"unicode"
)

// Model indices are global in the full request. Convert them to the old
// window-relative format only after validating each group's exact range.
func fullGroupPart(w strictWindow, i int, raw any) (groupPart, error) {
	first, end := w.groupBounds(i)
	low, high := w.first+first+1, w.first+end
	invalid := func() (groupPart, error) {
		return groupPart{}, invalidResult("validation_failed", "checks_group_invalid", "综合回执缺组、分类错误或原片越组",
			fmt.Sprintf("group_checks 第 %d 组只允许 N 或以 S/C/U 加 %d 至 %d 内具体原片编号，多个用空格分隔，不可重复", w.groupOffset+i+1, low, high))
	}
	value, ok := raw.(string)
	if !ok {
		return invalid()
	}
	value = strings.TrimSpace(value)
	if value == "N" {
		return groupPart{mark: 'N'}, nil
	}
	item := M{"group": i + 1}
	tokens := strings.FieldsFunc(value, func(c rune) bool { return unicode.IsSpace(c) || c == ',' || c == '，' || c == '、' })
	if len(tokens) == 0 || len(tokens) > high-low+1 {
		return invalid()
	}
	for _, token := range tokens {
		if len(token) < 2 {
			return invalid()
		}
		var kind string
		switch token[0] {
		case 'S':
			kind = "support"
		case 'U':
			kind = "uncertain"
		case 'C':
			kind = "conflict"
		default:
			return invalid()
		}
		idx, err := strconv.Atoi(token[1:])
		if err != nil || strconv.Itoa(idx) != token[1:] || idx < low || idx > high {
			return invalid()
		}
		ids, _ := item[kind].([]any)
		item[kind] = append(ids, idx-w.first)
	}
	part, err := w.readGroupEvidence(item, i)
	if err != nil {
		return invalid()
	}
	return part, nil
}

// No public coverage until a complete response is validated. Preserve any
// earlier, well-grounded counterevidence across a retry, even if a later
// response claims that the entire group was unrelated.
func (r *fullPointReview) classify(p, reply M) (M, map[int]bool, error) {
	r.batches = nil
	r.relatedDelivery = false
	checks := object(reply["group_checks"])
	// The gateway has authenticated both IDs. A missing explanation is
	// not grounds to forget an independently valid, located C or U.
	var firstError error
	notes, ok := reply["batch_notes"].([]any)
	if !ok || len(notes) != len(r.windows) {
		firstError = invalidResult("validation_failed", "checks_reason_missing", "综合回执缺少分批核对理由", fmt.Sprintf("batch_notes 按批号顺序给出恰好 %d 个非空字符串，每批一个", len(r.windows)))
	}
	for _, key := range []string{"checks", "ranges", "default", "other_checks", "unrelated", "segment_checks"} {
		if _, ok := reply[key]; ok {
			firstError = groupIssue("fields", "不要混入默认分类、区间或其他回执")
		}
	}
	originals := maps(r.request.input["evidence"])
	if len(originals) == 0 || len(originals) != len(r.sources) {
		return nil, nil, groupIssue("invalid", "缺少匹配的原文")
	}
	if r.hazards == nil {
		r.hazards = map[int]byte{}
	}
	evidence := make([]M, len(originals))
	conflicts := map[int]bool{}
	var batches []M
	count, covered := 0, 0
	for i, w := range r.windows {
		var note string
		if i < len(notes) {
			note, _ = notes[i].(string)
		}
		if strings.TrimSpace(note) == "" && firstError == nil {
			firstError = groupIssue("reason", "每批均须说明事实或无关原因")
		}
		if w.first != covered || w.first+len(w.sources) > len(originals) || w.groupOffset != count {
			return nil, nil, groupIssue("invalid", "分组位置不连续")
		}
		key := w.pointKey(p)
		marks := make([]byte, len(w.groups))
		bySource := make([]byte, len(w.sources))
		for j := range w.groups {
			count++
			part, err := fullGroupPart(w, j, checks[strconv.Itoa(count)])
			if err != nil {
				if firstError == nil {
					firstError = err
				}
				continue
			}
			marks[j] = part.mark
			for _, ref := range part.refs {
				n := num(ref, "index", 0) - 1
				code := str(ref, "class")[0]
				bySource[n] = code
				if hazardRank(code) >= hazardRank('U') && hazardRank(code) > hazardRank(r.hazards[w.first+n]) {
					r.hazards[w.first+n] = code
				}
			}
		}
		covered += len(w.sources)
		if firstError != nil {
			continue
		}
		refs := w.applySourceCodes(marks, func(n int) byte {
			code := bySource[n]
			if old := r.hazards[w.first+n]; hazardRank(old) > hazardRank(code) {
				code = old
			}
			return code
		})
		batch := w.buildGroupReceipt(i+1, key[:24], p["id"], marks, note, refs)
		labels, valid := sourceMarks(batch)
		if !valid || len(labels) != len(w.sources) {
			return nil, nil, groupIssue("invalid", "分组与原文不匹配")
		}
		batch["hash"] = strictReceiptHash(key, batch)
		batches = append(batches, batch)
		for j := range labels {
			index := w.first + j
			row := merge(M{}, originals[index])
			delete(row, "group_context")
			switch labels[j] {
			case 'C':
				row["conflict"] = true
				conflicts[index+1] = true
			case 'U':
				row["uncertain"] = true
			case 'G':
				row["group_context"] = true
			case 'N':
				row["scope_only"] = true
			}
			if !r.sources[index].contract && labels[j] != 'N' {
				r.relatedDelivery = true
			}
			evidence[index] = row
		}
	}
	if len(r.hazards) > 0 && r.saveHazards != nil && !r.saveHazards(r.openEvidence()) {
		return nil, nil, context.Canceled
	}
	if firstError != nil {
		return nil, nil, firstError
	}
	if len(checks) != count || count == 0 || covered != len(originals) || linkRuleEvidence(str(p, "id"), batches, covered) == nil {
		return nil, nil, groupIssue("count", "须逐一核对全部原片与组号，不能增删或跨组")
	}
	r.batches = batches
	return merge(merge(M{}, r.request.input), M{"evidence": evidence, "require_delivery_citation": r.relatedDelivery}), conflicts, nil
}

// The section store is already private and copied only within the same
// audit lineage. This is a constraint on a retry, not a section receipt:
// it never awards coverage, advances a step or skips a model request.
const openEvidenceKey = "pending_full_evidence"
const fullLimitKey = "full_output_limit"

// hazardRank orders unit-level classifications monotonically:
// C(3) > U(2) > S(1)/G(1) > N(0). Unknown/absent bytes return -1.
func hazardRank(code byte) int {
	switch code {
	case 'C':
		return 3
	case 'U':
		return 2
	case 'S', 'G':
		return 1
	case 'N':
		return 0
	default:
		return -1
	}
}

// mergeMonotonicMarks combines prior and newly received unit marks without
// downgrading higher-ranked signals (C > U > S >= G > N). Prior entries may
// use '-' to denote an absent mark. Returns (nil, false) on length mismatch
// or invalid classification bytes.
func mergeMonotonicMarks(prev, next []byte) ([]byte, bool) {
	if len(prev) != len(next) {
		return nil, false
	}
	out := make([]byte, len(next))
	for i := range next {
		nr := hazardRank(next[i])
		if nr < 0 {
			return nil, false
		}
		p := prev[i]
		if p == '-' {
			out[i] = next[i]
			continue
		}
		pr := hazardRank(p)
		if pr < 0 {
			return nil, false
		}
		if pr > nr || (pr == nr && p == 'S' && next[i] == 'G') {
			out[i] = p
		} else {
			out[i] = next[i]
		}
	}
	return out, true
}

func (w strictWindow) applySourceCodes(marks []byte, codeAt func(n int) byte) []M {
	refs := []M{}
	for j := range w.groups {
		start, end := w.groupBounds(j)
		for n := start; n < end; n++ {
			code := codeAt(n)
			if code == 0 {
				continue
			}
			if hazardRank(code) > hazardRank(marks[j]) {
				marks[j] = code
			}
			refs = append(refs, M{"index": n + 1, "class": string(code)})
		}
	}
	return refs
}

// retainFileBatchAlerts carries forward verified adverse signals (C/U) across
// grouped or unit-level file-batch retries/resumes. Previously verified C/U
// signals can never be downgraded, while a newer C upgrades an older U.
func retainFileBatchAlerts(w strictWindow, key string, receipt M, prior map[int]byte) M {
	labels, ok := sourceMarks(receipt)
	if !ok || len(labels) != len(w.sources) || str(receipt, "hash") != strictReceiptHash(key, receipt) {
		return nil
	}
	if len(prior) == 0 {
		return receipt
	}
	prev := make([]byte, len(w.sources))
	hasAlert := false
	for n := range w.sources {
		if alert := prior[w.first+n]; hazardRank(alert) >= hazardRank('U') {
			prev[n] = alert
			hasAlert = true
		} else {
			prev[n] = '-'
		}
	}
	if !hasAlert {
		return receipt
	}
	merged, ok := mergeMonotonicMarks(prev, []byte(labels))
	if !ok {
		return nil
	}
	if len(w.groups) > 0 {
		marks := []byte(str(receipt, "marks"))
		if len(marks) != len(w.groups) {
			return nil
		}
		refs := w.applySourceCodes(marks, func(n int) byte {
			if code := merged[n]; code != 'G' && code != 'N' {
				return code
			}
			return 0
		})
		out := merge(merge(M{}, receipt), M{"marks": string(marks), "citations": refs})
		out["hash"] = strictReceiptHash(key, out)
		if _, ok := sourceMarks(out); !ok {
			return nil
		}
		return out
	}
	cited := map[int]bool{}
	for _, ref := range maps(receipt["citations"]) {
		if idx := num(ref, "index", 0); idx >= 1 && idx <= len(merged) {
			cited[idx] = true
		}
	}
	for n, code := range merged {
		if hazardRank(code) >= hazardRank('U') {
			cited[n+1] = true
		}
	}
	refs := []M{}
	for n := 1; n <= len(merged); n++ {
		if cited[n] {
			refs = append(refs, M{"index": n})
		}
	}
	out := merge(merge(M{}, receipt), M{"marks": string(merged), "citations": refs})
	out["hash"] = strictReceiptHash(key, out)
	if _, ok := sourceMarks(out); !ok {
		return nil
	}
	return out
}

// Only after a valid ordinary window has been received, carry forward
// verified adverse evidence for this exact point. Do not give credit for
// any absent group, nor demote a newer conflict to an older uncertainty.
func retainWindowAlerts(w strictWindow, key string, receipt M, prior map[int]byte) M {
	if len(w.groups) == 0 {
		return nil
	}
	return retainFileBatchAlerts(w, key, receipt, prior)
}

func (r *fullPointReview) openEvidence() M {
	marks := []byte(strings.Repeat("-", len(r.sources)))
	for offset, code := range r.hazards {
		marks[offset] = code
	}
	return M{"binding": r.binding, "marks": string(marks), "hash": digest([]byte(r.binding + string(marks)))}
}

func (r *fullPointReview) restoreHazards(saved M) bool {
	if saved == nil || str(saved, "binding") != r.binding {
		return true
	}
	marks := str(saved, "marks")
	if len(marks) != len(r.sources) || strings.Trim(marks, "-CU") != "" || digest([]byte(r.binding+marks)) != str(saved, "hash") {
		return false
	}
	r.hazards = map[int]byte{}
	for i := range marks {
		if marks[i] != '-' {
			r.hazards[i] = marks[i]
		}
	}
	return true
}

func (s *Server) fullPointSynthesis(ctx context.Context, owner string, p M, r *fullPointReview, active func() bool) (M, []M) {
	req := r.request
	if len(r.hazards) > 0 {
		previous := M{}
		for i, kind := range r.hazards {
			previous[strconv.Itoa(i+1)] = string(kind)
		}
		reminders := synthesisRequest{req.prompt + " prior_alerts 按原片 index 给出同一点已定位的反例 C 和疑点 U，须连同本次发现逐一核实。", req.input, merge(merge(M{}, req.payload), M{"prior_alerts": previous})}
		// Keep enforcing saved hazards even at the context limit.
		if reminders.fitsShared(r.model) {
			req = reminders
		}
	}
	row := s.requestSynthesis(ctx, owner, p, r.model, req, r.sources, nil, active, r)
	recordLayeredResult(row, r.model, len(r.sources), len(r.sources))
	if str(row, "verdict") == "doubt" {
		row["synthesis_review_required"] = true
	}
	row = markGroupOmissions(p, row, 0)
	if !pointFinished(row) {
		return row, nil
	}
	if !r.relatedDelivery {
		noteScopeOnly(row)
	}
	return row, r.batches
}
