package main

// Only the serialized strict collector modifies this ledger. A section
// advances a fraction of one point. Adding another point's plan cannot
// decrease the percentage or turn a section receipt into a verdict.
type synthesisSteps map[string]struct{ done, total int }

func (s synthesisSteps) plan(id string, sections int) {
	if s != nil {
		s[id] = struct{ done, total int }{0, sections + 1}
	}
}

func (s synthesisSteps) advance(id string) {
	item, ok := s[id]
	if ok && item.done < item.total {
		item.done++
		s[id] = item
	}
}

func (s synthesisSteps) project(info M) int {
	points := num(info, "synthesized_points", 0)
	totalPoints := max(1, num(info, "total_points", 0))
	if len(s) == 0 {
		clearSynthesisSteps(info)
		return 18 * points / totalPoints
	}
	completed, planned, partial := 0, 0, 0
	for _, step := range s {
		completed += step.done
		planned += step.total
		if step.done < step.total {
			partial += 1000 * step.done / step.total
		}
	}
	info["synthesis_steps_done"] = completed
	info["synthesis_steps_total"] = planned
	info["synthesis_planned_points"] = len(s)
	return min(18, 18*(1000*points+partial)/(1000*totalPoints))
}

func clearSynthesisSteps(info M) {
	delete(info, "synthesis_steps_done")
	delete(info, "synthesis_steps_total")
	delete(info, "synthesis_planned_points")
}

func copySynthesisSteps(dst, src M) {
	if num(src, "synthesis_steps_total", 0) > 0 {
		merge(dst, pick(src, "synthesis_steps_done", "synthesis_steps_total", "synthesis_planned_points"))
	}
}
