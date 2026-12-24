package main

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

const hybridConflictReason = "原件视觉与原生表单勾选状态不一致"

type hybridNativeBox struct {
	state       string
	row         string
	captions    []string
	afterFull   string
	beforeFull  string
	used        bool
	raw         M
	inferredLbl string
}

type hybridResult struct {
	isHybrid       bool
	suppressVisual bool
	visualDeduped  bool
	mode           string
	conflictReason string
}

func (r hybridResult) applyVisualMeta(seg M) {
	if !r.isHybrid || seg == nil {
		return
	}
	meta := object(seg["locator_meta"])
	if meta == nil {
		meta = M{}
		seg["locator_meta"] = meta
	}
	meta["hybrid_page"] = true
	meta["native_text_kept"] = true
	meta["visual_deduped"] = r.visualDeduped
	if r.mode != "" {
		meta["visual_dedup_mode"] = r.mode
	}
}

func hybridNativeSegments(segments []M, page int, img M) []M {
	if page <= 0 || (img != nil && embeddedImage(img)) {
		return nil
	}
	var out []M
	if img != nil {
		if id := str(img, "native_segment_id"); id != "" {
			for _, seg := range segments {
				if str(seg, "id") == id && str(seg, "parse_source") == "native" && strings.TrimSpace(str(seg, "text")) != "" {
					out = append(out, seg)
				}
			}
			if len(out) > 0 {
				return out
			}
		}
	}
	for _, seg := range segments {
		if str(seg, "parse_source") == "native" && num(object(seg["locator_meta"]), "page", 0) == page && strings.TrimSpace(str(seg, "text")) != "" {
			out = append(out, seg)
		}
	}
	return out
}

func markNativeHybrid(nativeSegs []M, deduped *bool, visualSource string) {
	for _, seg := range nativeSegs {
		meta := object(seg["locator_meta"])
		if meta == nil {
			meta = M{}
			seg["locator_meta"] = meta
		}
		meta["hybrid_page"] = true
		meta["native_text_kept"] = true
		if deduped != nil {
			meta["visual_deduped"] = *deduped
		}
		if visualSource != "" {
			meta["visual_source"] = visualSource
		}
	}
}

func normalizeHybridText(s string) string {
	s = strings.ReplaceAll(s, "\u3000", " ")
	return strings.Join(strings.Fields(s), " ")
}

func normalizeHybridCaption(s string) string {
	s = strings.Map(func(r rune) rune {
		if r == '\u3000' {
			return ' '
		}
		if r >= '！' && r <= '～' {
			return r - '！' + '!'
		}
		return unicode.ToLower(r)
	}, s)
	s = strings.Join(strings.Fields(s), " ")
	return strings.Trim(s, " \t:：。，,;；()（）[]【】")
}

func nativeSelectionSpans(text string) [][]int {
	raw := selectionMark.FindAllStringIndex(text, -1)
	out := make([][]int, 0, len(raw))
	for _, span := range raw {
		glyph := text[span[0]:span[1]]
		if glyph == "√" && span[1] < len(text) && strings.ContainsRune("0123456789.(", rune(text[span[1]])) {
			continue
		}
		out = append(out, span)
	}
	return out
}

func extractNativeBoxes(nativeSegs []M) []hybridNativeBox {
	var out []hybridNativeBox
	for _, seg := range nativeSegs {
		text := str(seg, "text")
		boxes := maps(object(seg["locator_meta"])["checkboxes"])
		if len(boxes) == 0 {
			continue
		}
		spans := nativeSelectionSpans(text)
		spanByOffset := make(map[int]int, len(spans))
		last, offset := 0, 0
		for i, span := range spans {
			offset += utf8.RuneCountInString(text[last:span[0]])
			spanByOffset[offset] = i
			last = span[0]
		}
		for _, b := range boxes {
			nb := hybridNativeBox{state: str(b, "state"), row: normalizeHybridCaption(str(b, "row")), raw: b}
			seen := map[string]bool{}
			addCap := func(v string) {
				n := normalizeHybridCaption(v)
				if n != "" && !seen[n] {
					seen[n] = true
					nb.captions = append(nb.captions, n)
					if nb.inferredLbl == "" {
						nb.inferredLbl = strings.TrimSpace(v)
					}
				}
			}
			if lbl := str(b, "label"); lbl != "" {
				addCap(lbl)
			}
			if idx, ok := spanByOffset[num(b, "offset", -1)]; ok {
				span := spans[idx]
				if header, row := cellCaption(text, span[0]); header != "" {
					if nb.row == "" {
						nb.row = normalizeHybridCaption(row)
					}
					addCap(header)
					addCap(row + "|" + header)
					addCap(row + " " + header)
				}
				left := strings.LastIndexByte(text[:span[0]], '\n') + 1
				if idx > 0 && spans[idx-1][1] > left {
					left = spans[idx-1][1]
				}
				right := len(text)
				if nl := strings.IndexByte(text[span[1]:], '\n'); nl >= 0 {
					right = span[1] + nl
				}
				if idx+1 < len(spans) && spans[idx+1][0] < right {
					right = spans[idx+1][0]
				}
				afterRaw := strings.TrimSpace(text[span[1]:right])
				beforeRaw := strings.TrimSpace(text[left:span[0]])
				nb.afterFull = normalizeHybridCaption(afterRaw)
				nb.beforeFull = normalizeHybridCaption(beforeRaw)
				// First token after mark (matching selectionTokenEnd).
				if afterRaw != "" {
					tok := afterRaw
					if k := strings.IndexFunc(tok, captionBreak); k > 0 {
						tok = tok[:k]
					}
					addCap(tok)
					addCap(afterRaw)
					if strings.Contains(afterRaw, "/") {
						for _, part := range strings.Split(afterRaw, "/") {
							addCap(part)
						}
					}
				}
				// Trailing token before mark (matching selectionBounds).
				if beforeRaw != "" {
					tok := beforeRaw
					if k := strings.LastIndexFunc(tok, captionBreak); k >= 0 {
						_, size := utf8.DecodeRuneInString(tok[k:])
						tok = tok[k+size:]
					}
					addCap(tok)
					addCap(beforeRaw)
				}
			}
			out = append(out, nb)
		}
	}
	return out
}

func hybridCaptionMatchesBoundary(full, label string, prefix bool) bool {
	if full == "" || label == "" {
		return false
	}
	if full == label {
		return true
	}
	if prefix {
		if !strings.HasPrefix(full, label) {
			return false
		}
		r, _ := utf8.DecodeRuneInString(full[len(label):])
		return captionBreak(r)
	}
	if !strings.HasSuffix(full, label) {
		return false
	}
	r, _ := utf8.DecodeLastRuneInString(full[:len(full)-len(label)])
	return captionBreak(r)
}

func nativeBoxMatchesVisual(nb hybridNativeBox, vb M) bool {
	vLabel := normalizeHybridCaption(str(vb, "label"))
	if vLabel == "" {
		return false
	}
	vRow := normalizeHybridCaption(str(vb, "row"))
	if vRow != "" && nb.row != "" && nb.row != vRow {
		return false
	}
	for _, c := range nb.captions {
		if c == vLabel {
			return true
		}
	}
	if hybridCaptionMatchesBoundary(nb.afterFull, vLabel, true) || hybridCaptionMatchesBoundary(nb.beforeFull, vLabel, false) {
		return true
	}
	return false
}

var hybridStampCues = []string{
	"公章", "印章", "签章", "盖章", "专用章", "签字", "签名", "手写", "批注",
	"审核章", "合同专用章", "财务专用章", "（章）", "(章)", "stamp", "seal", "signed",
}

func hasNovelStampCue(normLine string, nativeLines map[string]bool) bool {
	if nativeLines[normLine] {
		return false
	}
	lower := strings.ToLower(normLine)
	for _, cue := range hybridStampCues {
		if strings.Contains(lower, cue) {
			return true
		}
	}
	return false
}

func isNativeTextDuplicate(normLine string, nativeLines map[string]bool, nativeWholeNorm string) bool {
	if normLine == "" {
		return true
	}
	if nativeLines[normLine] {
		return true
	}
	if utf8.RuneCountInString(normLine) >= 4 && strings.Contains(nativeWholeNorm, " "+normLine+" ") {
		return true
	}
	return false
}

type hybridVisualLine struct {
	raw        string
	norm       string
	startRune  int
	endRune    int
	isTable    bool
	isBlank    bool
	hasLiveBox bool
	duplicate  bool
	boxIndices []int
}

func isLiveVisualBox(b M) bool {
	if b["decision"] != nil || str(b, "state") == "unknown" {
		return true
	}
	return !flag(b, "deduped_native")
}

func verifyMarksAlignment(text string, boxes []M) bool {
	spans := selectionMark.FindAllStringIndex(text, -1)
	if len(spans) != len(boxes) {
		return false
	}
	checkCopy := make([]M, len(boxes))
	for i, b := range boxes {
		checkCopy[i] = merge(M{}, b)
	}
	_, ok := rewriteMarks(text, checkCopy)
	return ok
}

func buildNativeLookup(nativeSegs []M) (map[string]bool, string) {
	lines := map[string]bool{}
	var all []string
	for _, seg := range nativeSegs {
		text := str(seg, "text")
		if n := normalizeHybridText(text); n != "" {
			all = append(all, n)
		}
		for _, line := range strings.Split(text, "\n") {
			if n := normalizeHybridText(line); n != "" {
				lines[n] = true
			}
		}
	}
	whole := " " + strings.Join(all, " ") + " "
	return lines, whole
}

// Reconcile a visual transcription against companion native segment(s) on the
// same physical PDF page. Fail-closed on any checkbox disagreement, and never
// drop tables, stamps, novel raster text, or scan gaps.
func reconcileHybridTranscription(segments []M, page int, img M, t *transcription) hybridResult {
	nativeSegs := hybridNativeSegments(segments, page, img)
	if len(nativeSegs) == 0 {
		return hybridResult{}
	}
	res := hybridResult{isHybrid: true}
	// Case C: visual failed or unconfigured (no text).
	if strings.TrimSpace(t.text) == "" {
		deduped := false
		markNativeHybrid(nativeSegs, &deduped, "")
		return res
	}

	// Step 2: Fail-closed native vs visual checkbox reconciliation.
	nativeBoxes := extractNativeBoxes(nativeSegs)
	conflict := false
	dedupedBoxes := 0
	for _, vb := range t.boxes {
		vState := str(vb, "state")
		delete(vb, "deduped_native")
		matchedIdx := -1
		for i := range nativeBoxes {
			if !nativeBoxes[i].used && nativeBoxMatchesVisual(nativeBoxes[i], vb) {
				matchedIdx = i
				break
			}
		}
		if matchedIdx < 0 {
			continue
		}
		nativeBoxes[matchedIdx].used = true
		nb := nativeBoxes[matchedIdx]
		if nb.state == vState && (nb.state == "checked" || nb.state == "unchecked") && vb["decision"] == nil {
			vb["deduped_native"] = true
			dedupedBoxes++
			continue
		}
		// Conflicting state or unknown: NEVER dedup. Force fail-closed review.
		if nb.state != vState {
			conflict = true
			if vb["decision"] == nil {
				if vState != "unknown" && str(vb, "machine_state") == "" {
					vb["machine_state"] = vState
				}
				vb["state"] = "unknown"
				vb["reason"] = hybridConflictReason
				if str(vb, "review_id") == "" && str(vb, "label") != "" && !flag(vb, "position_conflict") {
					if _, ok := scanRect(vb["bbox"]); ok {
						vb["review_id"] = uid()
					}
				}
			}
		}
	}
	if conflict {
		if updated, ok := rewriteMarks(t.text, t.boxes); ok {
			t.text = updated
		}
		t.pending = true
		t.complete = false
		t.reason = hybridConflictReason
		res.conflictReason = hybridConflictReason
	}

	// Step 3: Line/block-level lossless text dedup.
	nativeLines, nativeWholeNorm := buildNativeLookup(nativeSegs)
	rawLines := strings.Split(t.text, "\n")
	vLines := make([]hybridVisualLine, len(rawLines))
	runeCursor := 0
	for i, raw := range rawLines {
		nRunes := utf8.RuneCountInString(raw)
		vLines[i] = hybridVisualLine{
			raw:       raw,
			norm:      normalizeHybridText(raw),
			startRune: runeCursor,
			endRune:   runeCursor + nRunes,
			isTable:   strings.ContainsAny(raw, "|\t"),
			isBlank:   strings.TrimSpace(raw) == "",
		}
		runeCursor += nRunes + 1 // +1 for '\n'
	}
	for bi, vb := range t.boxes {
		off := num(vb, "offset", -1)
		for li := range vLines {
			if off >= vLines[li].startRune && off < vLines[li].endRune {
				vLines[li].boxIndices = append(vLines[li].boxIndices, bi)
				if isLiveVisualBox(vb) {
					vLines[li].hasLiveBox = true
				}
				break
			}
		}
	}
	for li := range vLines {
		if vLines[li].isBlank {
			continue
		}
		if len(vLines[li].boxIndices) == 0 && selectionMark.MatchString(vLines[li].raw) {
			vLines[li].hasLiveBox = true
		}
		if !vLines[li].hasLiveBox && !hasNovelStampCue(vLines[li].norm, nativeLines) && isNativeTextDuplicate(vLines[li].norm, nativeLines, nativeWholeNorm) {
			vLines[li].duplicate = true
		}
	}
	// Keep contiguous table blocks atomic: if any row in a table block is
	// novel or has a live box, keep the entire table block (including header).
	for i := 0; i < len(vLines); {
		if !vLines[i].isTable {
			i++
			continue
		}
		j := i + 1
		for j < len(vLines) && vLines[j].isTable {
			j++
		}
		allDup := true
		for k := i; k < j; k++ {
			if !vLines[k].isBlank && !vLines[k].duplicate {
				allDup = false
				break
			}
		}
		if !allDup {
			for k := i; k < j; k++ {
				vLines[k].duplicate = false
			}
		}
		i = j
	}

	novelLines, dupLines, liveBoxes := 0, 0, 0
	for _, vb := range t.boxes {
		if isLiveVisualBox(vb) {
			liveBoxes++
		}
	}
	for _, ln := range vLines {
		if ln.isBlank {
			continue
		}
		if ln.duplicate {
			dupLines++
		} else {
			novelLines++
		}
	}

	// Case A: Full duplicate suppression.
	if t.complete && !t.pending && !t.partial && novelLines == 0 && liveBoxes == 0 {
		deduped := true
		markNativeHybrid(nativeSegs, &deduped, t.source)
		res.suppressVisual = true
		res.visualDeduped = true
		return res
	}

	// Case B (or partial/pending Case C with text): keep native untouched, emit visual supplement.
	if !t.complete || t.partial {
		deduped := false
		markNativeHybrid(nativeSegs, &deduped, "")
	} else {
		markNativeHybrid(nativeSegs, nil, "")
	}

	if dupLines > 0 && novelLines > 0 {
		var keptIndices []int
		for i, ln := range vLines {
			if !ln.isBlank && !ln.duplicate {
				keptIndices = append(keptIndices, i)
			}
		}
		var sb strings.Builder
		newBoxes := make([]M, 0, len(t.boxes))
		newRuneCursor := 0
		for ki, li := range keptIndices {
			if ki > 0 {
				sb.WriteByte('\n')
				newRuneCursor++
			}
			ln := vLines[li]
			sb.WriteString(ln.raw)
			for _, bi := range ln.boxIndices {
				copied := merge(M{}, t.boxes[bi])
				copied["offset"] = num(t.boxes[bi], "offset", 0) - ln.startRune + newRuneCursor
				newBoxes = append(newBoxes, copied)
			}
			newRuneCursor += ln.endRune - ln.startRune
		}
		prunedText := sb.String()
		keptLive, keptDecisions, origDecisions := 0, 0, 0
		for _, vb := range t.boxes {
			if vb["decision"] != nil {
				origDecisions++
			}
		}
		for _, nb := range newBoxes {
			if isLiveVisualBox(nb) {
				keptLive++
			}
			if nb["decision"] != nil {
				keptDecisions++
			}
		}
		if strings.TrimSpace(prunedText) != "" && keptLive == liveBoxes && keptDecisions == origDecisions && verifyMarksAlignment(prunedText, newBoxes) {
			t.text = prunedText
			t.boxes = newBoxes
			res.visualDeduped = true
			res.mode = "supplement_only"
			return res
		}
		// Safe fallback: keep unpruned visual text with deduped_native flags intact.
		res.visualDeduped = dedupedBoxes > 0
		res.mode = "unmerged"
		return res
	}

	res.visualDeduped = dedupedBoxes > 0
	if dedupedBoxes > 0 {
		res.mode = "supplement_only"
	} else {
		res.mode = "unmerged"
	}
	return res
}

// Reconcile an already-built visual segment (used by mergeScanPage on single-page
// retry / checkbox redetect). Returns (nil, "") if Case A suppressed the visual
// segment, or (updatedSeg, conflictReason) otherwise.
func reconcileHybridSegment(segments []M, page int, visualSeg M) (M, string) {
	if visualSeg == nil || page <= 0 {
		return visualSeg, ""
	}
	nativeSegs := hybridNativeSegments(segments, page, nil)
	if len(nativeSegs) == 0 {
		return visualSeg, ""
	}
	meta := object(visualSeg["locator_meta"])
	if meta == nil {
		meta = M{}
		visualSeg["locator_meta"] = meta
	}
	t := transcription{
		text:     str(visualSeg, "text"),
		source:   str(visualSeg, "parse_source"),
		gap:      str(meta, "inventory_gap"),
		partial:  flag(meta, "partial_text"),
		pending:  flag(meta, "checkbox_pending"),
		complete: !flag(meta, "partial_text") && !flag(meta, "checkbox_pending") && str(meta, "inventory_gap") == "",
		boxes:    maps(meta["checkboxes"]),
	}
	res := reconcileHybridTranscription(segments, page, nil, &t)
	if res.suppressVisual {
		return nil, ""
	}
	visualSeg["text"] = t.text
	if len(t.boxes) > 0 {
		meta["checkboxes"] = t.boxes
	} else {
		delete(meta, "checkboxes")
	}
	if t.pending {
		meta["checkbox_pending"] = true
	}
	res.applyVisualMeta(visualSeg)
	return visualSeg, res.conflictReason
}

// Build a synthetic combined page view for losesScanEvidence when next upgraded
// a hybrid page to a deduped 1-segment (or supplement-only) representation.
func hybridDedupedPageView(parsed M, page int) (combined M, nativeSeg M, visSeg M) {
	nativeSegs := hybridNativeSegments(maps(parsed["segments"]), page, nil)
	if len(nativeSegs) == 0 {
		return nil, nil, nil
	}
	nativeSeg = nativeSegs[0]
	visSeg = scanSegment(parsed, page)
	nativeMeta := object(nativeSeg["locator_meta"])
	visMeta := object(visSeg["locator_meta"])
	isDeduped := (flag(nativeMeta, "hybrid_page") && flag(nativeMeta, "visual_deduped")) ||
		(visSeg != nil && flag(visMeta, "hybrid_page") && flag(visMeta, "visual_deduped"))
	if !isDeduped {
		return nil, nil, nil
	}
	text := str(nativeSeg, "text")
	if visSeg != nil && strings.TrimSpace(str(visSeg, "text")) != "" {
		text = text + "\n" + str(visSeg, "text")
	}
	source := str(visSeg, "parse_source")
	if source == "" {
		source = str(nativeMeta, "visual_source")
	}
	if source == "" {
		source = "vlm"
	}
	combinedBoxes := []M{}
	for _, nb := range extractNativeBoxes(nativeSegs) {
		box := merge(M{}, nb.raw)
		if str(box, "label") == "" && nb.inferredLbl != "" {
			box["label"] = nb.inferredLbl
		}
		if str(box, "row") == "" && nb.row != "" {
			box["row"] = nb.row
		}
		combinedBoxes = append(combinedBoxes, box)
	}
	if visSeg != nil {
		for _, vb := range maps(visMeta["checkboxes"]) {
			if flag(vb, "deduped_native") && str(vb, "state") != "unknown" && vb["decision"] == nil {
				continue
			}
			combinedBoxes = append(combinedBoxes, vb)
		}
	}
	meta := M{"page": page, "hybrid_page": true, "visual_deduped": true}
	if len(combinedBoxes) > 0 {
		meta["checkboxes"] = combinedBoxes
	}
	if visSeg != nil {
		for _, k := range []string{"partial_text", "checkbox_pending", "candidates", "min_checkboxes", "detector_truncated", "inventory_gap", "detector_version"} {
			if visMeta[k] != nil {
				meta[k] = visMeta[k]
			}
		}
	}
	combined = M{"text": text, "parse_source": source, "locator_meta": meta}
	return combined, nativeSeg, visSeg
}

func hybridRetainsParsedText(oldSeg, combined, nativeSeg, visSeg M) bool {
	if retainsParsedText(oldSeg, combined) {
		return true
	}
	legacyMarks := len(maps(object(oldSeg["locator_meta"])["checkboxes"])) == 0 && selectionMark.MatchString(str(oldSeg, "text"))
	strip := func(s string) string {
		s = selectionMark.ReplaceAllStringFunc(s, func(glyph string) string {
			if state := scanState(glyph); legacyMarks && state != "unknown" {
				return stateGlyph(state)
			}
			return " "
		})
		return strings.Join(strings.Fields(strings.ReplaceAll(s, "\u3000", " ")), " ")
	}
	nativeText := " " + strip(str(nativeSeg, "text")) + " "
	visText := " " + strip(str(visSeg, "text")) + " "
	combinedText := " " + strip(str(combined, "text")) + " "
	for _, rawLine := range strings.Split(str(oldSeg, "text"), "\n") {
		norm := strip(rawLine)
		if norm == "" {
			continue
		}
		needle := " " + norm + " "
		if !strings.Contains(nativeText, needle) && !strings.Contains(visText, needle) && !strings.Contains(combinedText, needle) {
			return false
		}
	}
	return true
}

func hybridRetainsOptions(oldSeg, combined M, nativeSegs []M, visSeg M) bool {
	prev := maps(object(oldSeg["locator_meta"])["checkboxes"])
	for _, b := range prev {
		if b["decision"] != nil {
			return false
		}
	}
	if retainsOptions(oldSeg, combined) {
		return true
	}
	// Fallback matching via normalized native box captions + live visual boxes.
	nativeBoxes := extractNativeBoxes(nativeSegs)
	var visBoxes []M
	if visSeg != nil {
		for _, vb := range maps(object(visSeg["locator_meta"])["checkboxes"]) {
			if !flag(vb, "deduped_native") || str(vb, "state") == "unknown" || vb["decision"] != nil {
				visBoxes = append(visBoxes, vb)
			}
		}
	}
	visUsed := make([]bool, len(visBoxes))
	if len(selectionMark.FindAllStringIndex(str(oldSeg, "text"), -1)) > len(nativeBoxes)+len(visBoxes) {
		return false
	}
	for _, b := range prev {
		if str(b, "label") == "" && str(b, "state") == "unknown" && b["decision"] == nil {
			continue
		}
		matched := false
		for i := range nativeBoxes {
			if nativeBoxes[i].used {
				continue
			}
			if nativeBoxMatchesVisual(nativeBoxes[i], b) {
				if str(b, "state") != "unknown" && str(b, "state") != nativeBoxes[i].state {
					return false
				}
				nativeBoxes[i].used = true
				matched = true
				break
			}
		}
		if matched {
			continue
		}
		for i, vb := range visBoxes {
			if visUsed[i] {
				continue
			}
			if str(vb, "label") == str(b, "label") && str(vb, "row") == str(b, "row") {
				if str(b, "state") != "unknown" && str(b, "state") != str(vb, "state") {
					return false
				}
				visUsed[i] = true
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
	}
	return true
}

func hybridGapResolvedByNative(gap M, nativeSeg M) bool {
	if nativeSeg == nil {
		return false
	}
	meta := object(nativeSeg["locator_meta"])
	if !flag(meta, "hybrid_page") || !flag(meta, "visual_deduped") {
		return false
	}
	boxes := maps(meta["checkboxes"])
	prior := maps(gap["candidates"])
	minimum := max(len(prior), num(gap, "min_checkboxes", 0))
	if len(boxes) < minimum {
		return false
	}
	needChecked, needUnchecked := 0, 0
	for _, c := range prior {
		if str(c, "tier") == "strong" {
			switch str(c, "state") {
			case "checked":
				needChecked++
			case "unchecked":
				needUnchecked++
			}
		}
	}
	gotChecked, gotUnchecked := 0, 0
	for _, b := range boxes {
		switch str(b, "state") {
		case "checked":
			gotChecked++
		case "unchecked":
			gotUnchecked++
		}
	}
	return gotChecked >= needChecked && gotUnchecked >= needUnchecked
}

func hybridRetryRetainsPrevText(prev M, nextText string, nativeSegs []M) bool {
	if prev == nil || str(prev, "parse_source") != "vlm" {
		return true
	}
	strip := func(s string) string {
		return strings.Join(strings.Fields(strings.ReplaceAll(selectionMark.ReplaceAllString(s, " "), "\u3000", " ")), " ")
	}
	if strings.Contains(selectionMark.ReplaceAllString(nextText, ""), selectionMark.ReplaceAllString(str(prev, "text"), "")) {
		return true
	}
	if len(nativeSegs) == 0 && !flag(object(prev["locator_meta"]), "hybrid_page") {
		return false
	}
	pool := " " + strip(nextText) + " "
	for _, ns := range nativeSegs {
		pool += strip(str(ns, "text")) + " "
	}
	for _, line := range strings.Split(str(prev, "text"), "\n") {
		norm := strip(line)
		if norm == "" {
			continue
		}
		if !strings.Contains(pool, " "+norm+" ") {
			return false
		}
	}
	return true
}
