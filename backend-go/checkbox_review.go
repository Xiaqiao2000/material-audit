package main

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

const selectionInstructions = "\n逐个核对复选框与相邻选项、行列标题。☑/☒/✓/✔/√/✅/[x]为勾选，☐/□/▢/[ ]为未勾选。先按适用规则和表头区分单选、多选与必选项，不自行假设互斥或必选。必选未选、互斥项多选、标有 checkbox_pending 的识读片段或【复选框待核】不能推断执行或正常，涉及该结论须待核。引用须连续包含状态符号及对应选项。分开核对是否执行和执行结果，按同一对象、期间比对汇总、明细、异常及整改证据，冲突保留双方原文。"

const legacySelectionWarning = "旧版解析未核对复选框，请重新解析原件并发起新审核，原报告快照不会改变。"
const unknownSelection = "【复选框待核】"

func legacySelections(name string, file M) bool {
	if num(object(file["checkbox_review"]), "version", 0) >= 1 || str(file, "parse_version_id") == "" ||
		!has([]string{"parsed", "parsed_with_warning"}, str(file, "parse_status")) {
		return false
	}
	switch strings.ToLower(filepath.Ext(name)) {
	case ".doc", ".docx", ".pdf", ".xls", ".xlsx", ".ppt", ".pptx", ".html", ".htm",
		".png", ".jpg", ".jpeg", ".bmp", ".tiff", ".tif", ".webp":
		return true
	}
	return false
}

func selectionPageNumbers(v any) []int {
	if a, ok := v.([]int); ok {
		return a
	}
	var out []int
	if a, ok := v.([]any); ok {
		for _, raw := range a {
			if page, ok := raw.(float64); ok && page >= 1 {
				out = append(out, int(page))
			}
		}
	}
	return out
}

func selectionState(file M) string {
	review := object(file["checkbox_review"])
	if len(selectionPageNumbers(review["pending_pages"])) > 0 || len(selectionPageNumbers(review["pending_figures"])) > 0 || num(review, "pending_items", 0) > 0 || num(review, "unknown", 0) > 0 || num(review, "pending_images", 0) > 0 {
		return "pending"
	}
	if str(file, "checkbox_state") == "pending" {
		return "pending"
	}
	if str(file, "checkbox_state") == "legacy" || legacySelections(str(file, "name"), file) {
		return "legacy"
	}
	for _, w := range stringsOf(file["warnings"]) {
		if strings.Contains(w, "复选框待核") {
			return "pending"
		}
	}
	return "complete"
}

func selectionSummary(groups ...[]M) string {
	state := "complete"
	for _, group := range groups {
		for _, file := range group {
			switch selectionState(file) {
			case "pending":
				return "pending"
			case "legacy":
				state = "legacy"
			}
		}
	}
	return state
}

// Applied to response copies and new snapshots, never to the stored old parse.
func exposeSelections(file M) {
	state := selectionState(file)
	file["checkbox_state"] = state
	if state == "legacy" {
		file["warnings"] = unique(append(stringsOf(file["warnings"]), legacySelectionWarning))
	}
}

// Older text-only reports have no selection receipt. Preserve this absence
// on display and retry, instead of making a new per-file claim about them.
// Pending options and older Office, image and PDF scans still need review.
func exposeAuditSelections(file M) {
	if file["checkbox_state"] == nil && file["checkbox_review"] == nil &&
		strings.EqualFold(filepath.Ext(str(file, "name")), ".txt") && selectionState(file) == "complete" {
		return
	}
	exposeSelections(file)
}

// Recognize only the notation for a selection. Meaning and disposition of
// the option stay with the reviewer. This grammar mirrors checkboxes.py.
var selectionMark = regexp.MustCompile("【复选框待核】|\\[[ xX?✓✔√]\\]|[☑☐☒□▢✔✓✅√🗹🗷🗵❑❒]")

func captionBreak(r rune) bool {
	return unicode.IsSpace(r) || strings.ContainsRune("|，,。；;、：:（）()/／！？!?", r)
}

func visionLabelMatches(line, label string) bool {
	line = strings.TrimLeft(line, " \t　")
	if label == "" || !strings.HasPrefix(line, label) || strings.ContainsAny(label, "\r\n") {
		return false
	}
	if len(line) == len(label) {
		return true
	}
	r, _ := utf8.DecodeRuneInString(line[len(label):])
	return captionBreak(r)
}

// A vision response must contain the same number of marks in text and in a
// numbered inventory. Compute offsets locally; never trust model-provided ones.
func visionSelections(text string, response, image M) ([]M, string) {
	list, ok := response["checkboxes"].([]any)
	if !ok {
		return nil, "未返回复选框清单"
	}
	marks := []M{}
	last, offset := 0, 0
	issue := ""
	indices := selectionMark.FindAllStringIndex(text, -1)
	if len(indices) != len(list) {
		return nil, "清单数量与正文不符"
	}
	for i, span := range indices {
		pos, end := span[0], span[1]
		box := object(list[i])
		state := scanState(text[pos:end])
		if state == "unknown" {
			issue = "有选项勾选不清"
		}
		label := strings.TrimSpace(str(box, "label"))
		side, row := bindCaption(text, indices, i, label)
		if num(box, "index", 0) != i+1 || str(box, "state") != state || side == "" || overlapsPrevious(text, indices, i, marks, label, side) {
			return nil, "清单编号、勾选状态或选项与正文不一致"
		}
		offset += utf8.RuneCountInString(text[last:pos])
		marks = append(marks, M{"offset": offset, "state": state, "source": "vision", "label": label, "side": side, "row": row})
		last = pos
	}
	if minimum := num(image, "min_checkboxes", 0); len(marks) < minimum {
		return nil, fmt.Sprintf("检测到至少 %d 个疑似框，只定位到 %d 个", minimum, len(marks))
	}
	return marks, issue
}

type transcription struct {
	text, source, reason, gap string
	partial                   bool
	complete, pending         bool
	boxes                     []M
}

// The parser uses page as an iteration ordinal for embedded Office images.
// It is not a rendered page number and must not enable PDF page actions.
func embeddedImage(img M) bool {
	return strings.HasPrefix(str(img, "locator_label"), "嵌入图片 ")
}

func scanLabel(img M) string {
	if label := str(img, "locator_label"); label != "" {
		return label
	}
	return fmt.Sprintf("第 %d 页", num(img, "page", 1))
}

func physicalScanPage(img M) int {
	if embeddedImage(img) {
		return 0
	}
	return num(img, "page", 1)
}

func (t transcription) segment(img M) M {
	page := num(img, "page", 1)
	meta := M{"page": page}
	if embeddedImage(img) {
		delete(meta, "page")
		meta["figure_index"] = num(img, "figure_index", page)
		if part := str(img, "media_part"); part != "" {
			meta["media_part"] = part
		}
	}
	if num(img, "detector_version", 0) == 2 {
		meta["detector_version"] = 2
		// Keep the original regions for disambiguated Office symbols, too.
		// A later reparse must account for each earlier unresolved location.
		if t.pending || (embeddedImage(img) && len(t.boxes) == 0 && len(maps(img["candidates"])) > 0) {
			meta["candidates"] = img["candidates"]
			if img["min_checkboxes"] != nil {
				meta["min_checkboxes"] = img["min_checkboxes"]
			}
		}
		if flag(img, "detector_truncated") {
			meta["detector_truncated"] = true
		}
	}
	if t.gap != "" {
		meta["inventory_gap"] = t.gap
	}
	if t.partial {
		meta["partial_text"] = true
	}
	if len(t.boxes) > 0 {
		meta["checkboxes"] = t.boxes
	}
	if t.pending {
		meta["checkbox_pending"] = true
	}
	if num(img, "min_checkboxes", 0) > 0 {
		meta["min_checkboxes"] = img["min_checkboxes"]
	}
	return M{"id": fmt.Sprintf("image-%d", page), "text": t.text, "locator_type": t.source + "_page",
		"locator_label": scanLabel(img), "locator_meta": meta, "parse_source": t.source}
}

// Re-count from the saved segments after a page is replaced. Retain native
// controls which could not be attached to a text segment.
func refreshSelections(parsed M) {
	review := object(parsed["checkbox_review"])
	if review == nil {
		return
	}
	counts := map[string]int{"checked": 0, "unchecked": 0, "unknown": num(review, "unlocated", 0), "pending_images": 0, "confirmed": 0, "pending_items": 0}
	pages := selectionPages(parsed)
	figures := selectionFigures(parsed)
	review["pending_pages"] = pages
	if len(figures) > 0 {
		review["pending_figures"] = figures
	} else {
		delete(review, "pending_figures")
	}
	review["can_redetect"] = len(redetectPages(parsed)) > 0
	for _, seg := range maps(parsed["segments"]) {
		for _, item := range maps(object(seg["locator_meta"])["checkboxes"]) {
			state := str(item, "state")
			if flag(item, "deduped_native") && state != "unknown" && item["decision"] == nil {
				continue
			}
			counts[state]++
			if item["decision"] != nil {
				counts["confirmed"]++
			}
			if state == "unknown" && str(item, "review_id") != "" {
				counts["pending_items"]++
			}
		}
	}
	for _, warning := range stringsOf(parsed["warnings"]) {
		if strings.Contains(warning, "复选框待核（识读）") {
			counts["pending_images"]++
		}
	}
	counts["pending_images"] = max(len(pages)+len(figures), counts["pending_images"])
	for key, n := range counts {
		review[key] = n
	}
}

const selectionReceipt = "\n若切片有 checkbox_count，还须在该条 reviews 回传 selections 字符串，按正文顺序每框一位，已勾选为1、未勾选为0、无法辨认为?。不许按常识补全，漏项、状态或顺序不符会拒收。"

func selectionSequence(p passage) string {
	boxes := tableAnswerBoxes(p)
	if len(boxes) == 0 {
		return ""
	}
	end := p.start + utf8.RuneCountInString(p.text)
	var seq strings.Builder
	for _, box := range boxes {
		pos := num(box, "offset", -1)
		if pos < p.start || pos >= end {
			continue
		}
		switch str(box, "state") {
		case "checked":
			seq.WriteByte('1')
		case "unchecked":
			seq.WriteByte('0')
		default:
			seq.WriteByte('?')
		}
	}
	return seq.String()
}

// Keep a contiguous mark and the adjacent caption together.
func selectionTokenEnd(text string, marks [][]int, n int) int {
	span := marks[n]
	limit := len(text)
	if n+1 < len(marks) {
		limit = marks[n+1][0]
	}
	caption := strings.TrimLeft(text[span[1]:limit], " \t　")
	tokenEnd := span[1]
	if caption != "" {
		k := strings.IndexFunc(caption, captionBreak)
		if k < 0 {
			k = len(caption)
		}
		if k > 0 {
			tokenEnd = limit - len(caption) + k
		}
	}
	return tokenEnd
}

// Move the cut before a nearby mark so a checkbox and a short option
// are read together. Do not remove any part of the original text.
func selectionBoundary(text []rune, start, end int) int {
	if end >= len(text) || end-start < 4 {
		return end
	}
	left := end - min(48, (end-start)/2)
	window := string(text[left:min(len(text), end+8)])
	marks := selectionMark.FindAllStringIndex(window, -1)
	for n := range marks {
		tokenStart, tokenEnd := selectionBounds(window, marks, n)
		pos := left + utf8.RuneCountInString(window[:tokenStart])
		if pos > start && pos < end && left+utf8.RuneCountInString(window[:tokenEnd]) > end {
			return pos
		}
	}
	return end
}

func selectionContext(row M, p passage) M {
	end := p.start + utf8.RuneCountInString(p.text)
	for _, box := range tableAnswerBoxes(p) {
		if j := num(box, "offset", -1); j >= p.start && j < end && str(box, "side") == "column" {
			row["selection_columns"] = append(maps(row["selection_columns"]), M{"offset": j - p.start, "row": box["row"], "column": box["label"]})
		}
	}
	if grid := tableContext(p); grid != nil {
		row["table"] = grid
		row["position"] = p.seg["locator_label"]
		if p.start > 0 {
			row["start"] = p.start
		}
	}
	if flag(object(p.seg["locator_meta"]), "checkbox_pending") {
		row["checkbox_pending"] = true
		row["position"] = p.seg["locator_label"]
	}
	return row
}

func readingInput(index int, p passage) M {
	row := selectionContext(M{"index": index, "text": p.text}, p)
	if seq := selectionSequence(p); seq != "" {
		row["checkbox_count"] = len(seq)
		row["position"] = p.seg["locator_label"]
	}
	return row
}

func (b readingBatch) prompt() string {
	boxes, grid := false, false
	for _, unit := range b.units {
		boxes = boxes || selectionSequence(unit.source) != "" || flag(object(unit.source.seg["locator_meta"]), "checkbox_pending")
		grid = grid || tableContext(unit.source) != nil
	}
	prompt := readingPrompt
	if boxes {
		prompt += selectionInstructions + selectionReceipt
	}
	if grid {
		prompt += tableInstructions
	}
	if b.sharedHeaders {
		prompt += readingHeadingPrompt
	}
	return prompt
}

func hasSelections(file M) bool {
	counts := object(file["checkbox_review"])
	return num(counts, "checked", 0)+num(counts, "unchecked", 0) > 0 || selectionState(file) != "complete"
}

const pendingSelectionInstructions = "\n存在勾选状态待核或旧版未检查的文件。涉及这些文件的选项，必须按已核实的标记取证，无法核实的选项不能作为通过依据。"

func (set evidenceSet) selectionPrompt() string {
	prompt := ""
	for _, group := range [][]M{set.files, set.contracts} {
		for _, file := range group {
			if selectionState(file) != "complete" {
				return selectionInstructions + pendingSelectionInstructions + tableHint(set)
			}
			if hasSelections(file) {
				prompt = selectionInstructions
			}
		}
	}
	return prompt + tableHint(set)
}

// An isolated word after a selection mark cannot show whether it was chosen.
// Keep verbatim reference by index available, even if a shorter quote is ambiguous.
func selectionQuote(text, quote string) bool {
	i := strings.Index(text, quote)
	if i < 0 || quote == "" {
		return false
	}
	if quote == text {
		return true
	}
	marks := selectionMark.FindAllStringIndex(text, -1)
	if len(marks) == 0 {
		return true
	}
	if strings.Contains(text[i+1:], quote) {
		return false
	}
	// An excerpt can omit a whole option, but cannot cut through its
	// mark or the adjacent caption. A full reference by index is preferred.
	end := i + len(quote)
	for n := range marks {
		tokenStart, tokenEnd := selectionBounds(text, marks, n)
		if i < tokenEnd && end > tokenStart && (i > tokenStart || end < tokenEnd) {
			return false
		}
	}
	return true
}

// Overlay only the returned historical report. Its input files, model verdicts,
// original operation and any signed approval continue to use their frozen data.
func applySelectionCoverage(report, coverage M) {
	groups := [][]M{maps(report["materials"]), maps(report["contracts"])}
	state := selectionSummary(groups...)
	if state == "complete" && report["checkbox_state"] == nil && coverage["checkbox_state"] == nil {
		return
	}
	coverage["checkbox_state"] = state
	byID := map[string]M{}
	for _, group := range groups {
		for _, file := range group {
			byID[str(file, "id")] = file
		}
	}
	complete := 0
	for _, row := range maps(coverage["files"]) {
		file := byID[str(row, "id")]
		if file != nil {
			row["checkbox_state"] = selectionState(file)
			row["checkbox_review"] = tableCoverageReview(report, file, row)
			if str(row, "checkbox_state") != "complete" {
				row["status"] = "manual"
				if str(row, "checkbox_state") == "legacy" {
					row["message"] = legacySelectionWarning
				}
			}
		}
		if str(row, "status") == "complete" {
			complete++
		}
	}
	if state != "complete" {
		if str(coverage, "state") == "complete" {
			coverage["state"] = "incomplete"
		}
		coverage["reviewed_files"] = complete
	}
}

// Check the native manifest before merging any external transcription. A
// mismatch must not be hidden later by recomputing counts after a page retry.
func nativeSelectionInventory(doc M) bool {
	stats := object(doc["checkbox_review"])
	if stats == nil {
		return true // Legacy parse versions are handled by legacySelections.
	}
	unplaced := num(stats, "unlocated", 0)
	if num(stats, "version", 0) != 1 || unplaced < 0 {
		return false
	}
	counts := map[string]int{"checked": 0, "unchecked": 0, "unknown": unplaced}
	for _, seg := range maps(doc["segments"]) {
		text := str(seg, "text")
		raw := object(seg["locator_meta"])["checkboxes"]
		boxes := maps(raw)
		if items, ok := raw.([]any); ok && len(items) != len(boxes) {
			return false
		}
		n, last, offset := 0, 0, 0
		for _, span := range selectionMark.FindAllStringIndex(text, -1) {
			glyph := text[span[0]:span[1]]
			if glyph == "√" && span[1] < len(text) && strings.ContainsRune("0123456789.(", rune(text[span[1]])) {
				continue // The parser preserves mathematical roots as plain text.
			}
			state := scanState(glyph)
			offset += utf8.RuneCountInString(text[last:span[0]])
			if n >= len(boxes) || str(boxes[n], "state") != state || num(boxes[n], "offset", -1) != offset {
				return false
			}
			last = span[0]
			counts[state]++
			n++
		}
		if n != len(boxes) {
			return false
		}
	}
	for state, count := range counts {
		if num(stats, state, -1) != count {
			return false
		}
	}
	return true
}
