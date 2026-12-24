package main

import (
	"context"
	"strings"
)

// Only whole, unambiguous groups may survive a failed point row. These parts
// are local to the request. Nothing is published or cached before completion.
type groupRepair struct {
	window    strictWindow
	parts     []groupPart
	slots     []int // compact group -> original group, zero based
	sourceIDs []int // compact source -> original index, one based
}

func (w strictWindow) missingGroups(row M) *groupRepair {
	unrelated, ok := row["unrelated"].([]any)
	evidence, valid := row["evidence"].([]any)
	if len(w.groups) < 2 || !ok || !valid || len(row) != 4 || str(row, "point_id") == "" || strings.TrimSpace(str(row, "reason")) == "" {
		return nil
	}
	r := &groupRepair{parts: make([]groupPart, len(w.groups))}
	seen := make([]bool, len(w.groups))
	claim := func(i int, item M) bool {
		if i < 0 || i >= len(w.groups) {
			return false
		}
		// Check even duplicate claims before discarding them. A malformed
		// reference can belong to a group we would otherwise keep.
		part := groupPart{mark: 'N'}
		if item != nil {
			var err error
			part, err = w.readGroupEvidence(item, i)
			if err != nil {
				return false
			}
		}
		if seen[i] {
			part = groupPart{}
		}
		r.parts[i] = part
		seen[i] = true
		return true
	}
	for _, id := range unrelated {
		if !claim(num(M{"n": id}, "n", 0)-1, nil) {
			return nil
		}
	}
	for _, value := range evidence {
		item := object(value)
		if !claim(num(item, "group", 0)-1, item) {
			return nil
		}
	}
	for i, part := range r.parts {
		if part.mark == 0 {
			r.slots = append(r.slots, i)
		}
	}
	if len(r.slots) == 0 || len(r.slots) == len(w.groups) {
		return nil
	}
	groups, units := maps(w.input["groups"]), maps(w.input["units"])
	if len(groups) != len(w.groups) || len(units) != len(w.sources) {
		return nil
	}
	var subset, rows []M
	for j, i := range r.slots {
		start, end := w.groupBounds(i)
		g := merge(M{}, groups[i])
		g["group"], g["first"] = j+1, len(rows)+1
		for n := start; n < end; n++ {
			u := merge(M{}, units[n])
			u["group"], u["index"] = j+1, len(rows)+1
			rows = append(rows, u)
			r.sourceIDs = append(r.sourceIDs, n+1)
			r.window.sources = append(r.window.sources, w.sources[n])
		}
		g["last"] = len(rows)
		subset = append(subset, g)
		r.window.groups = append(r.window.groups, evidenceGroup{end: len(rows)})
	}
	// A sparse subset is not a contiguous range. Use only local indices.
	r.window.input = merge(pick(w.input, "task", "batch", "files", "review_unit"), M{
		"groups": subset, "units": rows, "unit_count": len(rows),
	})
	r.window.key = digest([]byte(w.key + pack(r.slots)))
	return r
}

func (r *groupRepair) restore(w strictWindow, receipt M) (M, error) {
	marks, refs := assembleGroupParts(r.parts)
	for i, slot := range r.slots {
		marks[slot] = str(receipt, "marks")[i]
	}
	for _, ref := range maps(receipt["citations"]) {
		ref["index"] = r.sourceIDs[num(ref, "index", 0)-1]
		refs = append(refs, ref)
	}
	// The failed reply's free text might describe an invalid group. Pass only
	// checked citations and label the new explanation as covering the repair.
	out := w.buildGroupReceipt(receipt["batch"], str(receipt, "batch_id"), receipt["point_id"], marks, "原批次以核实的原片为据。补核部分："+str(receipt, "reason"), refs)
	if labels, ok := sourceMarks(out); !ok || len(labels) != len(w.sources) {
		return nil, invalidResult("validation_failed", "checks_group_invalid", "补核回执与原窗口不一致", "")
	}
	return out, nil
}

// One split consumes a retry level per point. Run at most four leaves
// sequentially, never increasing model concurrency or accepting cut JSON.
func (s *Server) splitPointBatch(ctx context.Context, owner string, model M, prompt string, g strictGroup, active func() bool, save func(strictAnswer) bool, out strictAnswer, left, depth int, parent *compactRequest) strictAnswer {
	var points []M
	for _, p := range g.points {
		if out.accepted[str(p, "id")] == nil {
			points = append(points, p)
		}
	}
	if len(points) < 2 {
		return out
	}
	next := merge(M{}, model)
	next["max_retries"] = left - 1
	mid := len(points) / 2
	for i, half := range [][]M{points[:mid], points[mid:]} {
		if ctx.Err() != nil || auditModelStopped(ctx) || active != nil && !active() {
			return out
		}
		child := s.strictAttempt(ctx, owner, next, prompt, strictGroup{g.window, half}, active, save, depth+1, parent)
		for id, rec := range child.accepted {
			out.accepted[id] = rec
		}
		if child.problem != "" {
			out.problem = child.problem
		}
		if i == 0 && len(child.accepted) > 0 && !save(strictAnswer{accepted: child.accepted}) {
			return out
		}
	}
	if len(out.accepted) == len(g.points) {
		out.problem = ""
	}
	return out
}
