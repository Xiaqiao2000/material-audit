package main

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

// Bind a cell only to its own column and a nonempty row header. A nearby
// word in another column is not evidence for a standalone control.
func cellCaption(text string, pos int) (string, string) {
	start := strings.LastIndexByte(text[:pos], '\n') + 1
	row, _, _ := strings.Cut(text[start:], "\n")
	for _, sep := range []string{"|", "\t"} {
		cells := strings.Split(strings.Trim(row, " \t|"), sep)
		col := strings.Count(strings.TrimLeft(text[start:pos], " |\t"), sep)
		if col < 1 || col >= len(cells) || strings.TrimSpace(cells[0]) == "" {
			continue
		}
		cell := strings.TrimSpace(cells[col])
		if cell == "" || selectionMark.FindString(cell) != cell {
			continue
		}
		prefix := strings.TrimSuffix(text[:start], "\n")
		for n := 0; n < 32 && prefix != ""; n++ {
			j := strings.LastIndexByte(prefix, '\n') + 1
			line := strings.Trim(prefix[j:], " \t|\r")
			headers := strings.Split(line, sep)
			if len(headers) != len(cells) {
				break
			}
			if !selectionMark.MatchString(line) && strings.Trim(line, "-: |\t") != "" {
				return strings.TrimSpace(headers[col]), strings.TrimSpace(cells[0])
			}
			prefix = prefix[:max(0, j-1)]
		}
	}
	return "", ""
}

func bindCaption(text string, spans [][]int, i int, label string) (string, string) {
	if label == "" || strings.ContainsAny(label, "\r\n") || selectionMark.MatchString(label) || utf8.RuneCountInString(label) > 160 {
		return "", ""
	}
	pos, end := spans[i][0], spans[i][1]
	left, right := 0, len(text)
	if i > 0 {
		left = spans[i-1][1]
	}
	if i+1 < len(spans) {
		right = spans[i+1][0]
	}
	if header, row := cellCaption(text, pos); header != "" {
		if label == header || label == row+"|"+header || label == row+" "+header {
			return "column", row
		}
		return "", ""
	}
	if !strings.HasPrefix(strings.TrimLeft(text[end:right], " 　"), "\t") && visionLabelMatches(text[end:right], label) {
		return "after", ""
	}
	before := strings.TrimRight(text[left:pos], " 　")
	if strings.HasSuffix(before, label) {
		prefix := before[:len(before)-len(label)]
		r, _ := utf8.DecodeLastRuneInString(prefix)
		if prefix == "" || captionBreak(r) {
			return "before", ""
		}
	}
	return "", ""
}

// Only the adjacent pair can overlap. Equal labels on separate rows are valid.
func overlapsPrevious(text string, spans [][]int, i int, boxes []M, label, side string) bool {
	if i == 0 || side != "before" || str(boxes[i-1], "side") != "after" {
		return false
	}
	between := strings.TrimSpace(text[spans[i-1][1]:spans[i][0]])
	return len(str(boxes[i-1], "label"))+len(label) > len(between)
}

func inferredCaption(text string, spans [][]int, i int) (string, string, string) {
	span := spans[i]
	if header, row := cellCaption(text, span[0]); header != "" {
		return header, "column", row
	}
	// Old transcriptions were explicitly requested in mark-first order.
	label := strings.TrimSpace(text[span[1]:selectionTokenEnd(text, spans, i)])
	if label != "" && utf8.RuneCountInString(label) <= 60 {
		return label, "after", ""
	}
	return "", "", ""
}

func scanState(glyph string) string {
	switch glyph {
	case "☑", "☒", "✔", "✓", "✅", "√", "🗹", "🗷", "🗵", "[x]", "[X]", "[✓]", "[✔]", "[√]":
		return "checked"
	case "☐", "□", "▢", "❑", "❒", "[ ]":
		return "unchecked"
	}
	return "unknown"
}

func stateGlyph(state string) string {
	switch state {
	case "checked":
		return "☑"
	case "unchecked":
		return "☐"
	}
	return unknownSelection
}

// Rebuild from Unicode character offsets, never byte offsets or offsets from
// a model. Reject stale mappings instead of splicing a different control.
func rewriteMarks(text string, boxes []M) (string, bool) {
	spans := selectionMark.FindAllStringIndex(text, -1)
	if len(spans) != len(boxes) {
		return text, false
	}
	var out strings.Builder
	last, oldOffset, newOffset := 0, 0, 0
	for i, span := range spans {
		chunk := text[last:span[0]]
		n := utf8.RuneCountInString(chunk)
		oldOffset += n
		newOffset += n
		if num(boxes[i], "offset", -1) != oldOffset {
			return text, false
		}
		boxes[i]["offset"] = newOffset
		glyph := stateGlyph(str(boxes[i], "state"))
		out.WriteString(chunk)
		out.WriteString(glyph)
		oldOffset += utf8.RuneCountInString(text[span[0]:span[1]])
		newOffset += utf8.RuneCountInString(glyph)
		last = span[1]
	}
	out.WriteString(text[last:])
	return out.String(), true
}

const (
	missingInventory   = "未返回复选框清单"
	shortInventory     = "清单数量与正文不符"
	longInventory      = "清单中有正文未定位的选项"
	missingLocations   = "原件位置与正文选项未能逐一对应"
	shortLocations     = "原件疑似框数量超过可供核对的位置数"
	truncatedLocations = "原件疑似框过多，位置清单不完整"
	badCaption         = "选项与清单不一致"
	reusedCaption      = "同一位置的选项被重复绑定"
	badPosition        = "选项位置与原件不符"
	badOrder           = "复选框清单编号或顺序与正文不符"
	badState           = "清单勾选状态与正文不一致"
	conflictingState   = "原件勾选状态与正文不一致"
	uncertainState     = "勾选状态无法辨认"
)

// A model-only position can guide human inspection of a missed shape.
// It never counts as a machine-verified selection, even for readable pages.
func visionLocations(list []any, spans [][]int, img M) []M {
	if len(list) == 0 || len(list) != len(spans) || len(list) > 512 || candidateCount(img) > 0 || flag(img, "detector_truncated") {
		return nil
	}
	var out []M
	for _, raw := range list {
		item := object(raw)
		r, ok := scanRect(item["bbox"])
		if !ok || r[2]-r[0] > .25 || r[3]-r[1] > .25 {
			return nil
		}
		for _, other := range out {
			b, _ := scanRect(other["bbox"])
			if min(b[2], r[2]) > max(b[0], r[0]) && min(b[3], r[3]) > max(b[1], r[1]) {
				return nil
			}
		}
		out = append(out, M{"bbox": item["bbox"], "tier": "weak", "state": "unknown", "source": "vision"})
	}
	return out
}

// An inventory can be partially correct. Keep sound items even when a
// neighbour is missing or reversed. Never align a shifted list by count.
func reconcileScan(text string, response, img M) ([]M, string, string) {
	list, listed := response["checkboxes"].([]any)
	spans := selectionMark.FindAllStringIndex(text, -1)
	candidates := maps(img["candidates"])
	if listed && len(list) == 0 && len(spans) == 0 && str(response, "status") == "readable" && embeddedSymbolsOnly(text, candidates, img) {
		return nil, "", ""
	}
	if len(candidates) == 0 {
		candidates = visionLocations(list, spans, img)
	}
	issue, gap := "", ""
	if !listed {
		gap = missingInventory
	} else if len(list) > len(spans) {
		gap = longInventory
	} else if len(list) != len(spans) {
		gap = shortInventory
	}
	if gap == "" {
		switch {
		case flag(img, "detector_truncated"):
			gap = truncatedLocations
		case len(candidates) < num(img, "min_checkboxes", 0):
			gap = shortLocations
		case len(candidates) != len(spans):
			gap = missingLocations
		}
	}
	if gap == "" && len(spans) == 0 && optionHint(text) {
		gap = "正文存在选择提示，未能核对选项"
	}
	boxes := make([]M, 0, len(spans))
	offset, last := 0, 0
	for i, span := range spans {
		offset += utf8.RuneCountInString(text[last:span[0]])
		last = span[0]
		state := scanState(text[span[0]:span[1]])
		var entry M
		if i < len(list) {
			entry = object(list[i])
		}
		label := strings.TrimSpace(str(entry, "label"))
		side, row := bindCaption(text, spans, i, label)
		reason := ""
		if overlapsPrevious(text, spans, i, boxes, label, side) {
			gap = reusedCaption
			side = ""
			reason = gap
		} else if side == "" {
			label, side, row = inferredCaption(text, spans, i)
			reason = badCaption
		} else if num(entry, "index", 0) != i+1 {
			reason = badOrder
		} else if str(entry, "state") != state {
			reason = badState
		} else if state == "unknown" {
			reason = uncertainState
		}
		b := M{"offset": offset, "source": "vision", "label": label, "side": side, "state": state}
		if row != "" {
			b["row"] = row
		}
		if len(spans) == len(candidates) {
			c := candidates[i]
			rect, ok := scanRect(c["bbox"])
			if ok {
				b["bbox"] = c["bbox"]
				b["detected_state"] = c["state"]
				b["tier"] = c["tier"]
				b["location_source"] = c["source"]
			}
			if _, given := entry["bbox"]; given && !rect.matches(entry["bbox"]) {
				b["position_conflict"] = true
				gap = badPosition
				reason = gap
			}
			if reason == "" {
				switch {
				case !ok:
					reason = missingLocations
				case str(c, "tier") != "strong" || str(c, "state") == "unknown":
					reason = uncertainState
				case str(c, "state") != state:
					reason = conflictingState
				}
			}
		} else {
			reason = "未能核实原件位置"
		}
		if reason != "" {
			b["machine_state"], b["reason"], b["state"] = state, reason, "unknown"
			if side != "" && b["bbox"] != nil && !flag(b, "position_conflict") {
				b["review_id"] = uid()
			}
			issue = reason
		}
		boxes = append(boxes, b)
	}
	if gap != "" {
		issue = gap
	}
	return boxes, issue, gap
}

// Shape alone cannot distinguish a legend or status lamp from a form.
// Accept the parser's narrow colour-and-layout hints only when a complete
// transcription independently supports them. Mixed pages remain pending.
func embeddedSymbolsOnly(text string, candidates []M, img M) bool {
	if !embeddedImage(img) || len(candidates) < 2 || num(img, "min_checkboxes", -1) != 0 || flag(img, "detector_truncated") || optionHint(text) {
		return false
	}
	for _, hint := range []string{"勾选", "选项", "单选", "多选", "必选", "是否", "请选", "复选框", "填表", "打钩", "打√", "同意", "不同意"} {
		if strings.Contains(text, hint) {
			return false
		}
	}
	kind := str(candidates[0], "source")
	for _, c := range candidates {
		if _, ok := scanRect(c["bbox"]); !ok || str(c, "source") != kind || str(c, "state") != "unknown" || str(c, "tier") != "weak" {
			return false
		}
	}
	switch kind {
	case "status_dot":
		if !strings.Contains(text, "状态") {
			return false
		}
		for _, word := range []string{"完成", "成功", "在线", "正常", "进行中", "失败", "离线", "异常"} {
			if strings.Count(text, word) >= len(candidates) {
				return true
			}
		}
	case "chart_key":
		return len(candidates) == 2 && strings.ContainsAny(text, "0123456789") &&
			(strings.Contains(text, "图例") || strings.Contains(text, "柱状图") || strings.Contains(text, "计量单位") && (strings.Contains(text, "统计") || strings.Contains(text, "对比")))
	}
	return false
}

func optionHint(text string) bool {
	for _, s := range []string{"请勾选", "打勾", "请打钩", "请打√", "请在方框", "（单选）", "（多选）", "是/否", "是／否", "圈选"} {
		if strings.Contains(text, s) {
			return true
		}
	}
	return false
}

func scanWarning(page int, reason string) string {
	return fmt.Sprintf("第 %d 页复选框待核（识读）：%s，请核对原件。", page, reason)
}

// In plain-text excerpts, a terminal mark indicates a caption-first row.
// Keep the whole row for standalone table cells, including its row name.
func selectionBounds(text string, marks [][]int, n int) (int, int) {
	span := marks[n]
	start := strings.LastIndexByte(text[:span[0]], '\n') + 1
	rest, _, _ := strings.Cut(text[span[1]:], "\n")
	end := span[1] + len(rest)
	if header, _ := cellCaption(text, span[0]); header != "" {
		return start, end
	}
	last := n
	for last+1 < len(marks) && marks[last+1][0] < end {
		last++
	}
	if strings.Trim(text[marks[last][1]:end], " \t。；;，,）)") == "" {
		if n > 0 {
			start = max(start, marks[n-1][1])
		}
		caption := strings.TrimRight(text[start:span[0]], " \t　")
		if i := strings.LastIndexFunc(caption, captionBreak); i >= 0 {
			_, size := utf8.DecodeRuneInString(caption[i:])
			start += i + size
		}
		return start, span[1]
	}
	return span[0], selectionTokenEnd(text, marks, n)
}
