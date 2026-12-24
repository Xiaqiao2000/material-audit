package main

import (
	"path/filepath"
	"strconv"
	"strings"
	"unicode"
)

func officeMaterial(name string) bool {
	return legacyOffice(name) || has([]string{".docx", ".xlsx", ".pptx"}, strings.ToLower(filepath.Ext(name)))
}

// Preserve the ordinal without turning an Office figure into a page.
// Legacy image gaps had only a page field; all new ones carry the label.
func figureNumber(label string) int {
	s, ok := strings.CutPrefix(label, "嵌入图片 ")
	if !ok {
		return 0
	}
	end := strings.IndexFunc(s, func(r rune) bool { return r < '0' || r > '9' })
	if end >= 0 {
		s = s[:end]
	}
	n, _ := strconv.Atoi(s)
	return n
}

// A pending inventory can have text but no aligned boxes. The detector
// regions in that case are independent evidence, just like a scan gap.
// Compare in reading order and never reuse a new region for two old ones.
func retainsCandidates(before, after, segment M) bool {
	prior := maps(before["candidates"])
	minimum := max(len(prior), num(before, "min_checkboxes", 0))
	if minimum == 0 && !flag(before, "detector_truncated") {
		return true
	}
	candidates, boxes := maps(after["candidates"]), maps(after["checkboxes"])
	symbols := len(boxes) == 0 && str(segment, "parse_source") == "vlm" &&
		!flag(after, "partial_text") && !flag(after, "checkbox_pending") && str(after, "inventory_gap") == "" &&
		embeddedSymbolsOnly(str(segment, "text"), candidates, merge(pick(after, "min_checkboxes", "detector_truncated"), pick(segment, "locator_label")))
	locations := boxes
	if symbols || segment == nil || flag(after, "checkbox_pending") && len(candidates) > 0 {
		locations = candidates
	}
	if len(locations) < minimum || flag(before, "detector_truncated") && !flag(after, "detector_truncated") && len(locations) <= len(prior) {
		return false
	}
	j := 0
	for _, c := range prior {
		expected, ok := scanRect(c["bbox"])
		if !ok {
			return false
		}
		for j < len(locations) && !expected.matches(locations[j]["bbox"]) {
			j++
		}
		if j == len(locations) {
			return false
		}
		got := locations[j]
		j++
		state := str(c, "state")
		// A verified legend may explain an empty rectangular swatch, never
		// a confirmed tick. Its old region must still be present above.
		if str(c, "tier") == "strong" && (state == "checked" || state == "unchecked" && !symbols) &&
			(str(got, "tier") != "strong" || str(got, "state") != state) {
			return false
		}
	}
	return true
}

func losesOfficeLocations(old, next M) bool {
	locations := map[int]M{}
	segments := map[int]M{}
	nextImageGaps := map[int]M{}
	for _, warning := range stringsOf(next["warnings"]) {
		if n := figureNumber(warning); n > 0 {
			locations[n] = M{}
		}
	}
	for _, gap := range maps(next["image_gaps"]) {
		n := num(gap, "figure_index", 0)
		if n == 0 {
			n = figureNumber(str(gap, "locator_label"))
		}
		if n > 0 {
			nextImageGaps[n] = gap
			if _, exists := locations[n]; !exists {
				locations[n] = gap
			}
		}
	}
	for _, gap := range maps(next["scan_gaps"]) {
		locations[figureNumber(str(gap, "locator_label"))] = gap
	}
	for _, seg := range maps(next["segments"]) {
		if n := figureNumber(str(seg, "locator_label")); n > 0 {
			locations[n] = object(seg["locator_meta"])
			segments[n] = seg
		}
	}
	for _, warning := range stringsOf(old["warnings"]) {
		if n := figureNumber(warning); n > 0 {
			if _, exists := locations[n]; !exists {
				return true
			}
		}
	}
	for _, gap := range maps(old["scan_gaps"]) {
		n := figureNumber(str(gap, "locator_label"))
		if n == 0 {
			n = num(gap, "page", 0)
		}
		replacement := locations[n]
		if n == 0 || replacement == nil || !retainsCandidates(gap, replacement, segments[n]) {
			return true
		}
	}
	for _, gap := range maps(old["image_gaps"]) {
		n := num(gap, "figure_index", 0)
		if n == 0 {
			n = figureNumber(str(gap, "locator_label"))
		}
		if n == 0 {
			return true
		}
		if nextImageGaps[n] != nil {
			continue
		}
		seg := segments[n]
		if seg == nil || str(seg, "parse_source") != "vlm" || strings.TrimSpace(str(seg, "text")) == "" || flag(object(seg["locator_meta"]), "partial_text") {
			return true
		}
	}
	return false
}

// A pre-detector Office reader emitted exactly one synthetic unknown marker
// when it could not decode a picture. This is not a license to drop an
// unlabelled, unconfirmed real control or an unresolved image.
func resolvedOfficePlaceholder(seg, replacement, next M) bool {
	before, after := object(seg["locator_meta"]), object(replacement["locator_meta"])
	items := maps(before["checkboxes"])
	n := figureNumber(str(seg, "locator_label"))
	if n == 0 || str(seg, "locator_type") != "image" || str(seg, "text") != unknownSelection || len(items) != 1 ||
		len(maps(before["candidates"])) > 0 || num(before, "min_checkboxes", 0) != 0 || flag(before, "checkbox_pending") || flag(before, "detector_truncated") {
		return false
	}
	box := items[0]
	if str(box, "source") != "office_picture" || str(box, "state") != "unknown" || num(box, "offset", -1) != 0 || box["decision"] != nil ||
		str(box, "label") != "" || str(box, "review_id") != "" || box["bbox"] != nil {
		return false
	}
	text := str(replacement, "text")
	if str(replacement, "parse_source") != "vlm" || strings.TrimSpace(text) == "" || num(after, "detector_version", 0) != 2 ||
		flag(after, "partial_text") || flag(after, "checkbox_pending") || flag(after, "detector_truncated") || str(after, "inventory_gap") != "" ||
		len(maps(after["checkboxes"])) != 0 || selectionMark.MatchString(text) || optionHint(text) || candidateCount(after) != 0 {
		return false
	}
	for _, warning := range stringsOf(next["warnings"]) {
		if figureNumber(warning) == n {
			return false
		}
	}
	return true
}

// Older parses with no inventory never proved an absence of controls.
// A first, locatable risk is an improvement when the text also survives.
func newSelectionRisk(old, before, after M) bool {
	return num(object(old["checkbox_review"]), "version", 0) < 1 && num(before, "detector_version", 0) == 0 &&
		len(maps(before["checkboxes"])) == 0 && len(maps(before["candidates"])) == 0 && candidateCount(before) == 0 &&
		(len(maps(after["checkboxes"])) > 0 || candidateCount(after) > 0)
}

// Complete visual readings can correct isolated OCR substitutions within
// a Chinese line. Retain both neighbouring anchors, all numbers, identifiers,
// dates, polarity and outcome words. Never use total length as proof.
func correctsOCR(old, next string) bool {
	normalize := func(text string) []rune {
		return []rune(strings.Map(func(r rune) rune {
			if r >= '！' && r <= '～' {
				return r - '！' + '!'
			}
			return r
		}, text))
	}
	a, b := normalize(old), normalize(next)
	if len(a) != len(b) {
		return false
	}
	const protected = "零一二三四五六七八九十百千万亿年月日时分秒元角负正不未无否是有可必需应已须禁正常异常成功失败通过符合合格完成待确认暂缓拒绝缺少漏错正确故障启停上下开关增减高低对错同意拒绝"
	last := -12
	for i, r := range a {
		if r == b[i] {
			continue
		}
		if i < 2 || i+2 >= len(a) || i-last < 12 || !unicode.Is(unicode.Han, r) || !unicode.Is(unicode.Han, b[i]) ||
			strings.ContainsRune(protected, r) || strings.ContainsRune(protected, b[i]) {
			return false
		}
		for _, k := range []int{i - 2, i - 1, i + 1, i + 2} {
			if a[k] != b[k] || !unicode.Is(unicode.Han, a[k]) {
				return false
			}
		}
		last = i
	}
	return true
}

// A pre-inventory parse may carry its only known selections in the raw
// text. Otherwise their states and captions are checked by retainsOptions.
func retainsParsedText(old, next M) bool {
	if str(old, "text") == str(next, "text") {
		return true
	}
	legacyMarks := len(maps(object(old["locator_meta"])["checkboxes"])) == 0 && selectionMark.MatchString(str(old, "text"))
	content := func(seg M) string {
		text := selectionMark.ReplaceAllStringFunc(str(seg, "text"), func(glyph string) string {
			if state := scanState(glyph); legacyMarks && state != "unknown" {
				return stateGlyph(state)
			}
			return " "
		})
		return strings.Join(strings.Fields(text), " ")
	}
	// Keep token boundaries: changing 128 to 1280 is not adding evidence.
	text := content(old)
	newText := content(next)
	if text == "" || strings.Contains(" "+newText+" ", " "+text+" ") {
		return true
	}
	after := object(next["locator_meta"])
	return str(old, "parse_source") == "ocr" && str(next, "parse_source") == "vlm" &&
		!flag(after, "partial_text") && !flag(after, "checkbox_pending") && !legacyMarks && correctsOCR(text, newText)
}

// A larger character count does not prove that all figures or options
// survived. Match each old segment at its own locator, in occurrence order.
// Embedded images are addressed by their label even for earlier versions
// that also stored their ordinal as a physical page.
func losesOfficeEvidence(old, next M) bool {
	if !has([]string{"parsed", "parsed_with_warning"}, str(next, "status")) || losesOfficeLocations(old, next) {
		return true
	}
	key := func(seg M) string {
		label := str(seg, "locator_label")
		if embeddedImage(seg) {
			return strings.TrimSuffix(label, "（OCR）")
		}
		return str(seg, "locator_type") + "\x00" + label
	}
	byLocation := map[string][]M{}
	for _, seg := range maps(next["segments"]) {
		k := key(seg)
		byLocation[k] = append(byLocation[k], seg)
	}
	for _, seg := range maps(old["segments"]) {
		k := key(seg)
		rows := byLocation[k]
		if len(rows) == 0 {
			return true
		}
		replacement := rows[0]
		byLocation[k] = rows[1:]
		before, after := object(seg["locator_meta"]), object(replacement["locator_meta"])
		if (str(seg, "parse_source") == "vlm" && str(replacement, "parse_source") != "vlm") ||
			(!flag(before, "partial_text") && flag(after, "partial_text")) ||
			(!flag(before, "checkbox_pending") && flag(after, "checkbox_pending") && !newSelectionRisk(old, before, after)) {
			return true
		}
		if resolvedOfficePlaceholder(seg, replacement, next) {
			continue
		}
		if flag(before, "checkbox_pending") && !retainsCandidates(before, after, replacement) {
			return true
		}
		if !retainsParsedText(seg, replacement) {
			return true
		}
		if len(maps(before["checkboxes"])) > 0 && !retainsOptions(seg, replacement) {
			return true
		}
	}
	return false
}
