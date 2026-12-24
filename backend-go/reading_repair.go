package main

const paymentStopMessage = "模型返回 HTTP 402，已停止后续批次。请核对额度与计费状态后补审。"

// A verified piece is useful even when its long paragraph still has a gap.
// Only the v5 reader records this count, after outstanding workers drain.
func interruptedReading(progress, body M, message string) {
	verified := 0
	for _, v := range object(body["text_checks"]) {
		verified += len(maps(object(v)["reviews"]))
	}
	if verified > 0 {
		progress["reviewed_units"] = verified
		// Keep the original reason on unreviewed points. partial_success is
		// an operation status, never a diagnostic or a verdict on any point.
		fillUnverified(body, "text_incomplete", message)
	}
}

func modelStopStatus(progress M) string {
	if str(progress, "stage") == "reading" && flag(progress, "reading_failed") && num(progress, "reviewed_units", 0) > 0 {
		return "partial_success"
	}
	return "failed"
}

// Continuing unrelated rules never waives the missing-text submission gate.
// Manual review flags (for example, unresolved checkboxes) remain separate.
func readingCanAdvance(coverage, progress M, usableParts bool) bool {
	total := num(coverage, "total_segments", 0)
	if total > 0 && num(coverage, "reviewed_segments", 0) == total {
		delete(progress, "reading_failed")
		return true
	}
	progress["reading_failed"] = true
	return total > 0 && usableParts
}

// Repair only unresolved rows. Compact indices are private to this request.
// All checkpoints and snapshot joins use slots in the original frozen batch.
func (b readingBatch) missingReading(facts []reviewFact) (readingBatch, []int) {
	return b.selectReading(func(i int) bool { return facts == nil || facts[i].summary == "" })
}

// Keep the real header and source of each selected row, even when the
// preceding row is resolved locally or in a previous gateway response.
func (b readingBatch) selectReading(include func(int) bool) (readingBatch, []int) {
	slots := make([]int, 0, len(b.units))
	for i := range b.units {
		if include(i) {
			slots = append(slots, i)
		}
	}
	if len(slots) == len(b.units) {
		return b, slots
	}
	next := readingBatch{input: pick(b.input, "task", "file"), compact: b.compact}
	rows := make([]M, 0, len(slots))
	lead := ""
	for i, original := range maps(b.input["units"]) {
		if i == 0 || !groupCompatible(b.units[i-1].source, b.units[i].source) {
			lead = ""
		}
		if v := str(original, "context"); v != "" {
			lead = v
		}
		if !include(i) {
			continue
		}
		row := merge(M{}, original)
		row["index"] = len(rows) + 1
		// A skipped row may own the only context or header in this table.
		// Restore the frozen header before making any new local references.
		if lead != "" {
			row["context"], lead = lead, ""
		}
		if object(row["table"])["headers_from"] != nil {
			row["table"] = tableContext(b.units[i].source)
		}
		rows = append(rows, row)
		next.units = append(next.units, b.units[i])
	}
	if b.sharedHeaders {
		rows, next.sharedHeaders = referenceHeaders(rows, "index", readingHeadingPrompt)
	}
	next.id = digest([]byte(pack([]any{b.id, slots, rows})))[:24]
	next.input["batch_id"], next.input["units"] = next.id, rows
	return next, slots
}

// The collector swaps cumulative checkpoints. A segment is complete only
// when all of its original pieces, even across batches, have been accepted.
func (f *readingFile) replaceReading(b readingBatch, prior, next M) int {
	rows := maps(next["reviews"])
	if prior == nil && len(rows) == len(b.units) {
		f.accept(b)
		return len(rows)
	}
	for _, row := range maps(prior["reviews"]) {
		f.pending[b.units[num(row, "index", 0)-1].ordinal]++
	}
	for _, row := range rows {
		f.pending[b.units[num(row, "index", 0)-1].ordinal]--
	}
	return len(rows)
}

// Keep absolute offsets stable in subsequent rule checks. An unresolved
// position holds the original input only, never an invented quote or summary.
func (b readingBatch) orderedReading(saved M) []reviewFact {
	facts, _ := b.readingParts(saved)
	if facts == nil {
		facts = make([]reviewFact, len(b.units))
	}
	for i, u := range b.units {
		if facts[i].summary == "" {
			facts[i] = reviewFact{source: u.source, original: u.source, offset: b.first + i}
		}
	}
	return facts
}
