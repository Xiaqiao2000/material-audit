package main

import (
	"unicode/utf8"
)

// Tables and file comparisons need the global unit beside each source.
// When the full request exceeds its budget, only pack the three location
// fields on that same row. Never move flags, cell geometry or contract role
// into a parallel array. The canonical rows still drive citation checks.
const locationPrompt = " 每条 evidence.loc 依次是该条的 [batch 批次号, start 段内字符偏移, position 原件位置]。原片号仍用 unit，引用仍用 index。"

func (r synthesisRequest) inlineLocations() synthesisRequest {
	if !compactReview(r.input) {
		return r
	}
	rows := maps(r.input["evidence"])
	out := make([]M, len(rows))
	for i, row := range rows {
		if row["loc"] != nil || num(row, "batch", 0) <= 0 || num(row, "start", -1) < 0 ||
			num(row, "unit", 0) < 1 || row["position"] == nil {
			return r
		}
		item := merge(M{}, row)
		item["loc"] = []any{row["batch"], row["start"], row["position"]}
		delete(item, "batch")
		delete(item, "start")
		delete(item, "position")
		out[i] = item
	}
	if utf8.RuneCountInString(pack(out))+utf8.RuneCountInString(locationPrompt) >= utf8.RuneCountInString(pack(rows)) {
		return r
	}
	r.prompt += locationPrompt
	r.payload = merge(merge(M{}, r.input), M{"evidence": out})
	return r
}

// Plan and cache against the complete rows. Only the current request may
// point to an earlier heading. In particular a repair has its own first row.
func sectionWire(input M) (M, bool) {
	if compactReview(input) {
		if rows, ok := compactHeaders(maps(input["evidence"])); ok {
			return merge(merge(M{}, input), M{"evidence": rows}), true
		}
	}
	return input, false
}

// The original packing bound remains valid. Extend a section only if the
// actual full slot request with shared headers still has the same headroom.
// The caller will prefer a whole group at the resulting boundary.
func extendSection(rows []M, start, end, limit, section int, model M, prompt string, base M) int {
	if !compactReview(base) || end >= len(rows) || end >= start+limit {
		return end
	}
	upper := min(len(rows), start+limit)
	if _, ok := compactHeaders(rows[start:upper]); !ok {
		return end
	}
	instruction := sectionSlotInstruction(prompt, base) + headingPrompt
	space := synthesisBudget(model, instruction) * 2 / 3
	fits := func(stop int) bool {
		packed, ok := compactHeaders(rows[start:stop])
		if !ok {
			return false
		}
		wire := merge(M{"section": section, "evidence": sectionSlots(packed), "review_id": "0000000000000000"}, base)
		return utf8.RuneCountInString(pack(wire)) <= space
	}
	// 'fits' is monotone once the first repeated header pays for its hint.
	// No savings before that point can extend the ordinary packing bound.
	lo, hi := end, upper
	for lo < hi {
		mid := (lo + hi + 1) / 2
		if fits(mid) {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	return lo
}
