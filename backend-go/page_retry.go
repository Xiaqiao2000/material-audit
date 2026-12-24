package main

import (
	"context"

	"slices"
	"time"
)

func retryablePage(file M, page int) bool {
	return slices.Contains(manualReviewPages(stringsOf(file["warnings"])), page)
}

// Refuse a full-document manifest, including one from an older parser. Only
// the image carrying the requested physical page number may reach the model.
func (s *Server) retryScan(ctx context.Context, op Operation, e Entity, tmp string, docs []M, model M) (M, string) {
	job, file := unpack(op.Body), unpack(e.Body)
	page := num(job, "retry_page", 0)
	if str(file, "parse_version_id") != str(job, "previous_parse_id") || !retryablePage(file, page) {
		return nil, "待复核页已变化"
	}
	if model == nil || str(model, "id") != str(job, "vision_config_id") {
		return nil, "默认视觉模型已变化"
	}
	if len(docs) != 1 || num(docs[0], "pages", 0) != num(file, "pages", 0) {
		return nil, "未能渲染指定的 PDF 页面"
	}
	images := maps(docs[0]["images"])
	if len(images) != 1 || num(images[0], "page", 0) != page {
		return nil, "未取得唯一且页码匹配的图像"
	}
	image := scanBytes(tmp, images[0])
	if len(image) == 0 {
		return nil, "指定页图像无法读取或超限"
	}
	s.parseProgress.Store(op.ID, parseProgress{MaterialID: e.ID, FileName: e.Name,
		Stage: "vision", Page: page, Pages: num(file, "pages", 0), Scans: 1, UpdatedAt: time.Now().UTC()})
	img := images[0]
	img["check_selections"] = true
	parsed := linkedParse(s.db, e, str(job, "previous_parse_id"))
	previous := scanSegment(parsed, page)
	if decidedPages(parsed)[page] {
		return nil, "本页已有人工确认"
	}
	tr := traceOf(ctx)
	tr.page = page
	t := s.transcribeVision(withTrace(ctx, tr), op.OwnerID, model, image, img)
	budget := documentCropBudget
	s.refineScan(ctx, op.OwnerID, model, image, img, &t, &budget)
	s.logScanPage(ctx, page, t, true)
	if !t.complete {
		return nil, t.reason
	}
	next := t.segment(img)
	if !retainsOptions(previous, next) {
		return nil, "重新识读丢失或改变了已有选项证据"
	}
	mergeScanPage(parsed, page, next)
	parsed["name"] = e.Name
	return parsed, ""
}

func mergeScanPage(parsed M, page int, segment M) {
	// Work from the machine warnings. The common save path reapplies every
	// existing blank confirmation, which must still be reversible afterwards.
	applyBlankReviews(parsed, nil)
	parsed["scan_gaps"] = slices.DeleteFunc(maps(parsed["scan_gaps"]), func(m M) bool { return num(m, "page", 0) == page })
	checkboxOnly := slices.Contains(selectionPages(parsed), page) && !flag(object(scanSegment(parsed, page)["locator_meta"]), "partial_text")
	warnings := slices.DeleteFunc(stringsOf(parsed["warnings"]), func(w string) bool {
		if checkboxOnly {
			return isScanIssue(w, page)
		}
		return slices.Contains(manualReviewPages([]string{w}), page)
	})
	parsed["warnings"] = warnings
	parsed["status"] = "parsed_with_warning"
	if len(warnings) == 0 {
		parsed["status"] = "parsed"
	}
	segments := slices.DeleteFunc(maps(parsed["segments"]), func(seg M) bool {
		return num(object(seg["locator_meta"]), "page", 0) == page && has([]string{"vlm", "ocr"}, str(seg, "parse_source"))
	})
	mergedSeg, conflictReason := reconcileHybridSegment(segments, page, segment)
	if mergedSeg != nil {
		segments = append(segments, mergedSeg)
	}
	slices.SortStableFunc(segments, func(a, b M) int {
		return num(object(a["locator_meta"]), "page", 0) - num(object(b["locator_meta"]), "page", 0)
	})
	parsed["segments"] = segments
	if conflictReason != "" {
		updateSelectionWarning(parsed, page, conflictReason)
	} else {
		refreshSelections(parsed)
	}
}
