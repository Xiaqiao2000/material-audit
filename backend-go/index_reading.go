package main

const readingHeadingPrompt = " table.headers_from 是本批同一张表内保留完整表头的 index。按该表头逐行核对，仍须每行单独回执。"

// Same-batch references only. The reader keeps all original rows and
// receipt positions. Each continuation starts with its own complete header.
func compactReadingHeaders(files []*readingFile) {
	for _, file := range files {
		if file.contract || fileNeedsManualReview(file.file) {
			continue
		}
		for i := range file.batches {
			b := &file.batches[i]
			rows, ok := referenceHeaders(maps(b.input["units"]), "index", readingHeadingPrompt)
			if !ok {
				continue
			}
			b.sharedHeaders = true
			b.input["units"] = rows
			b.id = digest([]byte(pack([]any{b.id, b.prompt(), rows})))[:24]
			b.input["batch_id"] = b.id
		}
	}
}

// Bind the normalized receipt to both the exact frozen request and output.
// This also protects older flat-text plans whose short batch ID does not
// include model configuration. Only public model settings are frozen.
func (b readingBatch) readingStamp(receipt, body M) string {
	sources := make([]passage, len(b.units))
	for i, u := range b.units {
		sources[i] = u.source
	}
	input := M{"request": b.input, "model": body["model"], "stage": body["review_stage"], "receipt": pick(receipt, "file_id", "first_unit", "batch_id", "reviews", "reading_method")}
	return pointBatchKey(b.requestPrompt(), input, sources, object(body["model"]))
}

func (b readingBatch) checkedReading(saved, body M) M {
	// Local extraction is cheap and tied to this run's checks. Never trust a
	// local result as a model receipt, including on legacy or changed rules.
	if _, marked := saved["reading_method"]; marked || len(maps(saved["reviews"])) == 0 {
		return nil
	}
	facts, err := b.readingParts(saved)
	if facts == nil || err != nil && !tenReview(body) {
		return nil
	}
	canonical := b.receipt(facts)
	canonical["first_unit"] = b.first
	if indexedReview(body) {
		// Canonical comparison also rejects any malformed row, duplicate or
		// reordered index. Only a stamped, genuinely sparse set can resume.
		canonical["reading_stamp"] = b.readingStamp(canonical, body)
		if pack(canonical) != pack(saved) {
			return nil
		}
	}
	return canonical
}

// A rule change on the same authorized snapshot may reuse the independent
// full-reading pass. A same-rule rerun is an explicit fresh assessment.
// No other report, workspace, changed model or newly uploaded file can seed it.
func readingCandidates(parent, body M) M {
	if !indexedReview(parent) || !indexedReview(body) || str(body, "mode") != "reaudit" ||
		str(object(parent["coverage"]), "state") != "complete" || tableGap(parent) ||
		str(parent, "checkbox_state") != "complete" || str(parent, "mode") == "retry" {
		return nil
	}
	for _, key := range []string{"model", "materials", "contracts", "project_id", "review_stage"} {
		if pack(parent[key]) != pack(body[key]) {
			return nil
		}
	}
	previous := map[string]bool{}
	for _, p := range maps(parent["points"]) {
		previous[str(p, "id")] = true
	}
	current := maps(body["points"])
	if len(previous) == len(current) {
		same := true
		for _, p := range current {
			same = same && previous[str(p, "id")]
		}
		if same {
			return nil
		}
	}
	return object(parent["text_checks"])
}
