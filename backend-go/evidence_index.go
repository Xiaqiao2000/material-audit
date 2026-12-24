package main

import (
	"strings"
)

// All offsets refer to the frozen reading plan, never to the order in which
// responses arrive. The durable backing store is text_checks + point_batches
// and the immutable parse. No second copy of the original text is persisted.
type evidenceIndex struct {
	units           []indexedSource
	families        []sourceFamily
	files           int
	scoreKeys       map[tableAddress]string
	locations       *sharedLocations // hints for this review only, never an exclusion filter
	requireDelivery bool             // frozen shared protocol, including windowed fallback
}

type indexedSource struct {
	fact    *reviewFact
	file    int
	payload M // immutable, including physical cells and selection positions
	pending bool
}

type sourceFamily struct {
	refs   []int  // 1-based delivery references
	starts []int  // 0-based offsets in the reading plan
	shared []bool // aligned positions identical across every member
}

type tableAddress struct{ file, parse, table string }

func buildEvidenceIndex(set evidenceSet, review M) *evidenceIndex {
	idx := &evidenceIndex{units: make([]indexedSource, len(set.reviewFacts)), scoreKeys: map[tableAddress]string{}}
	pending := map[tableAddress]bool{}
	for _, t := range maps(review["tables"]) {
		address := tableAddress{str(t, "file_id"), str(t, "parse_version_id"), str(t, "id")}
		if str(t, "kind") == "score" || len(maps(t["items"])) > 0 {
			idx.scoreKeys[address] = digest([]byte(pack(pick(t, "state", "kind", "headers", "items", "totals", "differences", "symbols"))))
		}
		if str(t, "state") != "complete" {
			pending[address] = true
		}
	}
	refs := map[string]int{}
	for _, group := range [][]M{set.files, set.contracts} {
		for _, f := range group {
			refs[str(f, "id")] = len(refs) + 1
		}
	}
	var documents []sourceDocument
	for i := range set.reviewFacts {
		f := &set.reviewFacts[i]
		p := f.original
		key := tableAddress{str(p.file, "id"), str(p.file, "parse_version_id"), readingTableID(p)}
		file := refs[key.file]
		row := selectionContext(M{"file": file, "unit": i + 1, "start": p.start, "position": p.seg["locator_label"], "contract": p.contract, "text": p.text}, p)
		open := key.table != "" && pending[key]
		if open {
			row["table_pending"] = true
		}
		idx.units[i] = indexedSource{f, file, row, open}
		if i == 0 || idx.units[i-1].file != file {
			idx.files++
			if !p.contract && !fileNeedsManualReview(p.file) {
				documents = append(documents, sourceDocument{file: file, start: i})
			}
		}
		if len(documents) > 0 && documents[len(documents)-1].file == file && !p.contract {
			documents[len(documents)-1].append(p, row)
		}
	}
	idx.families = alignDocuments(documents)
	return idx
}

// Bind only affected windows to the score judgments and source references.
// Plain text and other tables retain their existing checkpoint keys.
func (idx *evidenceIndex) tableWindowKey(w strictWindow) string {
	if len(idx.scoreKeys) == 0 {
		return w.key
	}
	var scores []any
	var last tableAddress
	for i, p := range w.sources {
		address := tableAddress{str(p.file, "id"), str(p.file, "parse_version_id"), readingTableID(p)}
		if address != last && idx.scoreKeys[address] != "" {
			scores = append(scores, []any{i, idx.scoreKeys[address]})
		}
		last = address
	}
	if len(scores) == 0 {
		return w.key
	}
	return digest([]byte(w.key + pack(scores)))
}

// Only compare structurally aligned deliveries. An inserted row, a changed
// physical table boundary or a missing scan disables positional equivalence.
// Dates, numbers, polarity and selection states are never normalized away.
type sourceDocument struct {
	file, start             int
	layout, contents, kinds []string
	lastTable               string
}

func (d *sourceDocument) append(p passage, row M) {
	table := readingTableID(p)
	physical := object(object(p.seg["locator_meta"])["table"])
	shape := []any{p.seg["locator_type"], p.start, table != "", table != d.lastTable, physical["width"], physical["row"]}
	d.layout = append(d.layout, pack(shape))
	d.lastTable = table
	// Exclude only location. Identical row text under different headings,
	// merge spans or unresolved symbols must still be compared as a variant.
	ctx := merge(M{}, tableContext(p))
	delete(ctx, "id")
	// The same physical form can be described as a checklist on a
	// different delivery. Use either label to locate its counterpart, but
	// a change of kind is always a variant and must be shown to the model.
	kind := str(ctx, "kind")
	if kind == "form" || kind == "checklist" {
		ctx["kind"] = "form"
	}
	d.kinds = append(d.kinds, kind)
	d.contents = append(d.contents, digest([]byte(pack([]any{p.text, ctx, selectionSequence(p), row["selection_columns"], row["checkbox_pending"], row["table_pending"]}))))
}

func alignDocuments(docs []sourceDocument) []sourceFamily {
	type family struct {
		sourceFamily
		keys, kinds []string
		common      []bool
	}
	byLayout := map[string][]*family{}
	var order []*family
	for _, d := range docs {
		if len(d.contents) < 3 {
			continue
		}
		layout := digest([]byte(pack(d.layout)))
		var match *family
		for _, candidate := range byLayout[layout] {
			// Compare to the common core, not the previous member, so a
			// series of weak pairwise similarities cannot merge a whole set.
			hits := 0
			distinct := map[string]bool{}
			for j, key := range d.contents {
				if candidate.common[j] && candidate.keys[j] == key {
					hits++
					distinct[key] = true
				}
			}
			if len(distinct) >= 3 && hits*5 >= len(d.contents)*3 {
				match = candidate
				break
			}
		}
		if match == nil {
			match = &family{keys: d.contents, kinds: d.kinds, common: make([]bool, len(d.contents))}
			match.shared = make([]bool, len(d.contents))
			for i := range match.shared {
				match.shared[i], match.common[i] = true, true
			}
			order = append(order, match)
			byLayout[layout] = append(byLayout[layout], match)
		}
		match.refs = append(match.refs, d.file)
		match.starts = append(match.starts, d.start)
		for i, key := range d.contents {
			match.common[i] = match.common[i] && key == match.keys[i]
			match.shared[i] = match.shared[i] && match.common[i] && d.kinds[i] == match.kinds[i]
		}
	}
	var out []sourceFamily
	for _, f := range order {
		if len(f.refs) > 1 {
			out = append(out, f.sourceFamily)
		}
	}
	return out
}

// Derive report counts only from revalidated windows. Context G is related,
// but never a direct conflict or uncertainty. No receipt means no credit.
func (idx *evidenceIndex) summary(points []M, checked M) M {
	families, rules := []M{}, []M{}
	for _, f := range idx.families {
		common := 0
		for _, ok := range f.shared {
			if ok {
				common++
			}
		}
		families = append(families, M{"file_refs": f.refs, "shared_units": common * len(f.refs), "variant_units": (len(f.shared) - common) * len(f.refs)})
	}
	for _, p := range points {
		id := str(p, "id")
		count, related, conflict, uncertain := 0, 0, 0, 0
		for _, v := range object(checked[id]) {
			r := object(v)
			labels, ok := sourceMarks(r)
			if !ok || str(r, "point_id") != id {
				continue
			}
			count += len(labels)
			related += len(labels) - strings.Count(labels, "N")
			conflict += strings.Count(labels, "C")
			uncertain += strings.Count(labels, "U")
		}
		rules = append(rules, M{"point_id": id, "checked_units": count, "related_units": related, "conflict_units": conflict, "uncertain_units": uncertain})
	}
	return M{"version": 1, "source_units": len(idx.units), "source_files": idx.files, "families": families, "rules": rules}
}

// Combined and partial reports have different frozen point lists. Attach
// only the counters belonging to the selected view, never a retry's parent.
func exposeEvidenceIndex(view M) {
	stats := object(view["index_summary"])
	delete(view, "index_summary")
	if num(stats, "version", 0) != 1 {
		return
	}
	byID := map[string]M{}
	for _, r := range maps(stats["rules"]) {
		byID[str(r, "point_id")] = pick(r, "point_id", "checked_units", "related_units", "conflict_units", "uncertain_units")
	}
	rules, families := []M{}, []M{}
	for _, p := range maps(view["points"]) {
		if r := byID[str(p, "id")]; r != nil {
			rules = append(rules, r)
		}
	}
	for _, f := range maps(stats["families"]) {
		families = append(families, pick(f, "file_refs", "shared_units", "variant_units"))
	}
	view["evidence_index"] = merge(pick(stats, "version", "source_units", "source_files"), M{"rules": rules, "families": families})
}
