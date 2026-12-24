package main

import (
	"strings"
	"unicode/utf8"
)

// The parser's physical table identity survives a failed or pending semantic
// mapping. Never join two different physical tables by their column labels.
func readingTableID(p passage) string {
	if id := str(object(object(p.seg["locator_meta"])["table"]), "id"); id != "" {
		return id
	}
	return str(tableContext(p), "id")
}

// All parts of a split table get the same adjacent paragraph, never a data
// row from a preceding group or the tail of a different table. Prepare this
// once per contiguous table to keep planning linear for long ledgers.
func groupTableContexts(sources []passage) []string {
	contexts := make([]string, len(sources))
	for i := 0; i < len(sources); {
		if readingTableID(sources[i]) == "" {
			i++
			continue
		}
		end := i + 1
		for end < len(sources) && groupCompatible(sources[i], sources[end]) {
			end++
		}
		lead := groupLead(sources, i)
		if t := tableContext(sources[i]); t == nil || str(t, "kind") == "uncertain" {
			lead = strings.TrimSpace(lead + "\n" + physicalTableLead(sources[i:end]))
		}
		for j := i; j < end; j++ {
			contexts[j] = lead
		}
		i = end
	}
	return contexts
}

// Work only on planning copies. A failed mapping has no annotated cells;
// reconstruct those from the same checked grid used by the table reviewer.
// Even a validated first physical row is not necessarily a header.
func physicalTableLead(sources []passage) string {
	t := &nativeTable{id: readingTableID(sources[0]), file: sources[0].file, contract: sources[0].contract}
	for i := range sources {
		p := &sources[i]
		if i == 0 || p.start == 0 || p.seg["id"] != sources[i-1].seg["id"] {
			p.seg = merge(M{}, p.seg)
			if ctx := tableContext(*p); ctx != nil && ctx["headers"] != nil {
				ctx = merge(M{}, ctx)
				ctx["unverified_headers"] = ctx["headers"]
				delete(ctx, "headers")
				p.seg["_table_context"] = ctx
			}
			meta := object(p.seg["locator_meta"])
			t.add(*p, meta, object(meta["table"]))
		} else {
			p.seg = sources[i-1].seg
		}
	}
	if t.issue == "" {
		t.bind()
	}
	if t.issue != "" || len(t.rows) == 0 {
		return "表格列位置及表头待核，起始片段仅供定位：" + sources[0].text
	}
	if tableContext(sources[0]) == nil {
		m := tableMapping{Kind: "uncertain"}
		t.annotate(m, nil)
		t.attachSymbols(M{}, m)
	}
	first := t.rows[0]
	opening := []M{first.input()}
	// A merged title can occupy the entire first row. Include the following
	// physical row as well without assigning it a semantic role.
	if len(first.cells) == 1 && len(t.rows) > 1 {
		opening = append(opening, t.rows[1].input())
	}
	return "原表起始行（按物理列号，仅供定位，表头及列义待核）" + pack(opening)
}

func structuredReading(units []readingUnit) bool {
	for _, u := range units {
		if groupKey(u.source) != "" || str(tableContext(u.source), "id") != "" {
			return true
		}
	}
	return false
}

// Only adjacent rows of a physical table, pieces of one segment, or blocks
// on the same slide/page have a preferred boundary. No text-based guessing.
func sameReadingBlock(a, b readingUnit) bool {
	if a.ordinal == b.ordinal {
		return true
	}
	left, right := readingTableID(a.source), readingTableID(b.source)
	if left != "" || right != "" {
		return left == right && groupCompatible(a.source, b.source)
	}
	prev, next := object(a.source.seg["locator_meta"]), object(b.source.seg["locator_meta"])
	for _, key := range []string{"slide", "page"} {
		if n := num(prev, key, 0); n > 0 && n == num(next, key, 0) {
			return true
		}
	}
	return false
}

// Group the unmodified units from planReading. The same frozen source always
// produces the same boundaries and IDs, even with a partial or corrupt cache.
// readAuditText validates cached results only after planning. In this new
// protocol even fallback files use the cold legacy plan, never old boundaries
// inferred from the presence of a previous checkpoint.
func fitGroupReading(files []*readingFile, _ M, model M) {
	const maxUnits = 32
	// Keep half of the available input as headroom for tokenization. The
	// serialized rows include escaped text, headings, merges and cell spans.
	input := synthesisBudget(model, readingPrompt+tableInstructions+selectionInstructions+selectionReceipt) / 2
	output := num(model, "max_tokens", 1600) - 64
	if input < 512 || output < 190 {
		fitReadingBatches(files, nil)
		return
	}
	for _, f := range files {
		var units []readingUnit
		for _, batch := range f.batches {
			units = append(units, batch.units...)
		}
		if !structuredReading(units) {
			fitReadingBatches([]*readingFile{f}, nil)
			continue
		}
		sources := make([]passage, len(units))
		for i := range units {
			sources[i] = units[i].source
		}
		contexts := groupTableContexts(sources)
		first := f.batches[0].first
		base := pick(f.batches[0].input, "task", "file")
		overhead := utf8.RuneCountInString(pack(merge(M{"batch_id": "000000000000000000000000", "units": []M{}}, base)))
		type cost struct{ text, encoded, response int }
		totals := make([]cost, len(units)+1)
		rows := make([]M, len(units))
		leadCost := make([]int, len(units))
		// If an output-limited legacy plan already has identical boundaries
		// and no table or continuation metadata, its checkpoints remain valid.
		reuse := output/190 <= 16
		contextCost := 0
		for i, p := range sources {
			units[i].source = p
			reuse = reuse && p.start == 0 && p.seg["locator_meta"] == nil && tableContext(p) == nil
			row := readingInput(maxUnits, p) // widest index; renumbered at commit
			if label := str(p.seg, "locator_label"); label != "" {
				row["position"] = label
			}
			if p.start > 0 {
				row["start"] = p.start
			}
			rows[i] = row
			v := totals[i]
			v.text += utf8.RuneCountInString(p.text)
			v.encoded += utf8.RuneCountInString(pack(row)) + 1
			if contexts[i] != "" {
				if i == 0 || !groupCompatible(sources[i-1], p) {
					contextCost = utf8.RuneCountInString(pack(M{"context": contexts[i]}))
					v.encoded += contextCost
				} else {
					leadCost[i] = contextCost // continuation only pays for a lead if it starts a batch
				}
			}
			v.response += 190 + num(row, "checkbox_count", 0)
			totals[i+1] = v
		}
		fits := func(start, end int) bool {
			a, b := totals[start], totals[end]
			return end-start <= maxUnits && b.text-a.text <= 5000 &&
				b.encoded-a.encoded+overhead+leadCost[start] <= input && b.response-a.response <= output
		}

		original := f.batches
		f.batches = nil
		start := 0
		flush := func(end int) {
			if start == end {
				return
			}
			b := readingBatch{first: first + start, units: units[start:end]}
			for i := range b.units {
				rows[start+i]["index"] = i + 1
				if contexts[start+i] != "" && (i == 0 || leadCost[start+i] == 0) {
					rows[start+i]["context"] = contexts[start+i]
				}
			}
			b.input = merge(M{"units": rows[start:end]}, base)
			key := M{"group_reading": 1, "first": b.first, "input": b.input}
			b.id = pointBatchKey(b.prompt(), key, sources[start:end], model)[:24]
			b.input["batch_id"] = b.id
			f.batches = append(f.batches, b)
			start = end
		}

		for i := 0; i < len(units); {
			end := i + 1
			for end < len(units) && sameReadingBlock(units[end-1], units[end]) {
				end++
			}
			if fits(i, end) {
				if !fits(start, end) {
					// Move a short preceding Word paragraph with the table
					// when possible, without copying or classifying it as a title.
					cut := i
					if i > start && readingTableID(units[i].source) != "" && fits(i-1, end) {
						p := units[i-1].source
						if p.start == 0 && str(p.seg, "locator_type") == "docx_paragraph" &&
							readingTableID(p) == "" && utf8.RuneCountInString(p.text) <= 120 {
							cut--
						}
					}
					flush(cut)
				}
			} else {
				// Oversized block: keep each row/segment intact if it fits.
				// A single oversized unit remains subject to reviewBatch's
				// hard input check; it is never silently truncated or skipped.
				for j := i; j < end; {
					k := j + 1
					for k < end && units[k].ordinal == units[j].ordinal {
						k++
					}
					if !fits(j, k) {
						for part := j; part < k; part++ {
							if !fits(start, part+1) {
								flush(part)
							}
						}
					} else if !fits(start, k) {
						flush(j)
					}
					j = k
				}
			}
			i = end
		}
		flush(len(units))
		if reuse && len(original) == len(f.batches) {
			for i, b := range original {
				start := b.first - first
				reuse = reuse && len(b.units) == len(f.batches[i].units) &&
					totals[start+len(b.units)].text-totals[start].text <= 2400
			}
			if reuse {
				f.batches = original
			}
		}
	}
}
