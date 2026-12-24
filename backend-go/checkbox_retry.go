package main

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"
)

func scanBytes(tmp string, img M) []byte {
	path, err := privateFile(tmp, str(img, "blob"))
	if err != nil {
		return nil
	}
	info, err := os.Stat(path)
	if err != nil || info.Size() <= 0 || info.Size() > 12<<20 {
		return nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	return data
}

func scanSegment(parsed M, page int) M {
	for _, seg := range maps(parsed["segments"]) {
		if num(object(seg["locator_meta"]), "page", 0) == page && has([]string{"vlm", "ocr"}, str(seg, "parse_source")) {
			return seg
		}
	}
	return nil
}

// The old floor warning was emitted only after a well-formed array and
// exact mark/inventory validation. A missing list has a different warning.
func recoverLegacyScan(parsed M, seg, img M) (transcription, bool) {
	meta := object(seg["locator_meta"])
	text := str(seg, "text")
	if num(meta, "detector_version", 0) != 0 || num(img, "detector_version", 0) != 2 || str(seg, "parse_source") != "vlm" || !flag(meta, "checkbox_pending") || str(seg, "text") == "" || len(maps(meta["checkboxes"])) > 0 || flag(img, "detector_truncated") {
		return transcription{}, false
	}
	page := num(img, "page", 0)
	if candidateCount(img) == 0 && !selectionMark.MatchString(text) && !optionHint(text) {
		floor := num(meta, "min_checkboxes", 0)
		reason := fmt.Sprintf("检测到至少 %d 个疑似框，只定位到 0 个", floor)
		if floor > 0 && slices.Contains(stringsOf(parsed["warnings"]), scanWarning(page, reason)) {
			return transcription{text: text, source: "vlm", complete: true}, true
		}
	}
	spans := selectionMark.FindAllStringIndex(text, -1)
	if len(spans) == 0 || len(spans) != len(maps(img["candidates"])) {
		return transcription{}, false
	}
	list := []any{}
	for i, span := range spans {
		label, _, _ := inferredCaption(text, spans, i)
		if label == "" || text[span[0]:span[1]] != unknownSelection {
			return transcription{}, false
		}
		list = append(list, M{"label": label, "index": i + 1, "state": "unknown"})
	}
	boxes, reason, gap := reconcileScan(text, M{"checkboxes": list}, img)
	return transcription{text: text, source: "vlm", pending: true, boxes: boxes, reason: reason, gap: gap}, true
}

func retainsOptions(old, next M) bool {
	prev := maps(object(old["locator_meta"])["checkboxes"])
	boxes := maps(object(next["locator_meta"])["checkboxes"])
	if len(selectionMark.FindAllStringIndex(str(old, "text"), -1)) > len(boxes) {
		return false
	}
	j := 0
	for _, b := range prev {
		if str(b, "label") == "" && str(b, "state") == "unknown" && b["decision"] == nil {
			continue
		}
		for j < len(boxes) && (str(boxes[j], "label") != str(b, "label") || str(boxes[j], "row") != str(b, "row")) {
			j++
		}
		if j == len(boxes) || b["decision"] != nil || (str(b, "state") != "unknown" && str(b, "state") != str(boxes[j], "state")) {
			return false
		}
		j++
	}
	return true
}

func losesScanEvidence(old, next M) bool {
	for _, page := range selectionPages(old) {
		if scanSegment(next, page) == nil {
			combined, _, _ := hybridDedupedPageView(next, page)
			if combined == nil {
				return true
			}
		}
	}
	for _, gap := range maps(old["scan_gaps"]) {
		page := num(gap, "page", 0)
		seg := scanSegment(next, page)
		if seg == nil {
			_, nativeSeg, _ := hybridDedupedPageView(next, page)
			if !hybridGapResolvedByNative(gap, nativeSeg) {
				return true
			}
			continue
		}
		if !retainsCandidates(gap, object(seg["locator_meta"]), seg) {
			return true
		}
	}
	for _, seg := range maps(old["segments"]) {
		if !has([]string{"vlm", "ocr"}, str(seg, "parse_source")) {
			continue
		}
		meta := object(seg["locator_meta"])
		page := num(meta, "page", 0)
		replacement := scanSegment(next, page)
		combined, nativeSeg, visSeg := hybridDedupedPageView(next, page)
		if combined != nil {
			after := object(combined["locator_meta"])
			nativeSegs := hybridNativeSegments(maps(next["segments"]), page, nil)
			if !hybridRetainsOptions(seg, combined, nativeSegs, visSeg) {
				return true
			}
			if str(seg, "parse_source") == "vlm" && str(combined, "parse_source") != "vlm" ||
				!hybridRetainsParsedText(seg, combined, nativeSeg, visSeg) {
				return true
			}
			if flag(meta, "checkbox_pending") {
				if visSeg != nil {
					if !retainsCandidates(meta, object(visSeg["locator_meta"]), visSeg) {
						return true
					}
				} else if !hybridGapResolvedByNative(meta, nativeSeg) {
					return true
				}
			}
			if !flag(meta, "partial_text") && flag(after, "partial_text") ||
				!flag(meta, "checkbox_pending") && flag(after, "checkbox_pending") && !newSelectionRisk(old, meta, after) {
				return true
			}
			continue
		}
		if replacement == nil || !retainsOptions(seg, replacement) {
			return true
		}
		// Even a partial visual reading can be the only copy of a result.
		// An unresolved checkbox cannot make its surrounding text disposable.
		after := object(replacement["locator_meta"])
		if str(seg, "parse_source") == "vlm" && str(replacement, "parse_source") != "vlm" ||
			!retainsParsedText(seg, replacement) || flag(meta, "checkbox_pending") && !retainsCandidates(meta, after, replacement) {
			return true
		}
		if !flag(meta, "partial_text") && flag(after, "partial_text") ||
			!flag(meta, "checkbox_pending") && flag(after, "checkbox_pending") && !newSelectionRisk(old, meta, after) {
			return true
		}
	}
	return false
}

func (s *Server) retrySelections(ctx context.Context, op Operation, e Entity, tmp string, model M) (M, string) {
	job, file := unpack(op.Body), unpack(e.Body)
	if str(file, "parse_version_id") != str(job, "previous_parse_id") || str(model, "id") != str(job, "vision_config_id") {
		return nil, "解析版本或默认视觉模型已变化"
	}
	parsed := linkedParse(s.db, e, str(job, "previous_parse_id"))
	pages := redetectPages(parsed)
	if len(pages) == 0 {
		return nil, "待核页已变化"
	}
	path := s.checkedOriginal(e)
	applyBlankReviews(parsed, nil)
	budget, updated := documentCropBudget, 0
	// Limit temporary PNGs even for long scans. A failed batch cannot
	// commit a partial view of the original.
	for start := 0; start < len(pages); start += 8 {
		batch := pages[start:min(len(pages), start+8)]
		docs, err := s.parseFile(ctx, path, e.Name, tmp, 0, batch...)
		if err != nil || len(docs) != 1 || num(docs[0], "pages", 0) != num(parsed, "pages", 0) || len(maps(docs[0]["images"])) != len(batch) {
			return nil, "未能渲染指定疑点页"
		}
		for i, img := range maps(docs[0]["images"]) {
			page := batch[i]
			if num(img, "page", 0) != page || num(img, "detector_version", 0) != 2 || !flag(img, "check_selections") {
				return nil, "疑点页检测版本或位置不匹配"
			}
			s.parseProgress.Store(op.ID, parseProgress{MaterialID: e.ID, FileName: e.Name, Stage: "vision", Page: page, Pages: num(file, "pages", 0), Scans: len(pages), Processed: start + i, UpdatedAt: time.Now().UTC()})
			data := scanBytes(tmp, img)
			if len(data) == 0 {
				return nil, "疑点页图像不可用"
			}
			if name, err := privateFile(tmp, str(img, "blob")); err == nil {
				os.Remove(name)
			}
			prev := scanSegment(parsed, page)
			t, recovered := recoverLegacyScan(parsed, prev, img)
			if !recovered {
				meta := object(prev["locator_meta"])
				if model == nil || budget == 0 {
					continue
				}
				if num(meta, "detector_version", 0) == 2 && len(maps(meta["checkboxes"])) != 0 && str(meta, "inventory_gap") == "" && !flag(meta, "partial_text") && str(prev, "parse_source") == "vlm" && len(maps(img["candidates"])) == len(maps(meta["checkboxes"])) {
					t = transcription{source: "vlm", text: str(prev, "text"), pending: true, boxes: maps(meta["checkboxes"]), gap: str(meta, "inventory_gap"), reason: "仍有选项未核实"}
				} else {
					// No trustworthy local alignment (including OCR): require an
					// independent reading of this page, never transcribe other pages.
					budget--
					t = s.transcribeVision(ctx, op.OwnerID, model, data, img)
					if t.text == "" || t.partial {
						continue
					}
				}
			}
			s.refineScan(ctx, op.OwnerID, model, data, img, &t, &budget)
			if !recovered || model != nil && len(t.boxes) > 0 {
				s.logScanPage(ctx, page, t, model != nil)
			}
			if !recovered && !t.complete && !improvesLocalization(prev, t) {
				continue
			}
			next := t.segment(img)
			if !retainsOptions(prev, next) {
				continue
			}
			if !hybridRetryRetainsPrevText(prev, t.text, hybridNativeSegments(maps(parsed["segments"]), page, nil)) {
				continue
			}
			mergeScanPage(parsed, page, next)
			if t.pending {
				updateSelectionWarning(parsed, page, t.reason)
			}
			updated++
		}
	}
	if updated == 0 {
		return nil, "未取得更完整的选项证据"
	}
	parsed["name"] = e.Name
	return parsed, ""
}

func improvesLocalization(previous M, t transcription) bool {
	if t.partial || !t.pending || t.reason == "" {
		return false
	}
	known := func(boxes []M) (int, int) {
		count, located := 0, 0
		for _, b := range boxes {
			if str(b, "state") != "unknown" {
				count++
			}
			if str(b, "review_id") != "" {
				located++
			}
		}
		return count, located
	}
	oldCount, oldLocated := known(maps(object(previous["locator_meta"])["checkboxes"]))
	count, located := known(t.boxes)
	return count > oldCount || located > oldLocated
}

func isScanIssue(w string, page int) bool {
	return strings.HasPrefix(w, fmt.Sprintf("第 %d 页复选框待核（识读）", page))
}
