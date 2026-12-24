package main

import (
	"context"
	"strings"
	"unicode/utf8"
)

// A single fenced object is a presentation choice. The object itself must
// still pass the same strict schema, duplicate key and form evidence checks.
func (out *transcription) validateVision(raw string, img M) error {
	response, err := strictObject(unwrapJSONFence(raw))
	if err != nil {
		if reason, _ := validationFailure(err); reason == "duplicate" {
			return invalidResult("duplicate", "vision_json_duplicate_key", "视觉模型返回的 JSON 含重复字段", "")
		}
		return invalidResult("result_json", "vision_json_invalid", "视觉模型未返回完整的 JSON 对象", "")
	}
	state := str(response, "status")
	switch state {
	case "unreadable":
		return invalidResult("validation_failed", "vision_unreadable", "视觉模型未读出可核验文字", "")
	case "readable", "partial":
	default:
		return invalidResult("validation_failed", "vision_status_invalid", "视觉模型返回的识读状态无效", "")
	}
	text := strings.TrimSpace(str(response, "text"))
	if text == "" {
		return invalidResult("validation_failed", "vision_empty_text", "视觉模型返回的页面正文为空", "")
	}
	out.text, out.source = text, "vlm"
	out.partial = state == "partial"
	if flag(img, "check_selections") || out.pending || response["checkboxes"] != nil {
		if num(img, "detector_version", 0) == 2 {
			out.boxes, out.reason, out.gap = reconcileScan(text, response, img)
			if out.reason != "" {
				out.text, _ = rewriteMarks(text, out.boxes)
			}
		} else {
			out.boxes, out.reason = visionSelections(text, response, img)
		}
		out.pending = out.reason != ""
		if out.pending {
			if len(out.boxes) == 0 {
				out.text = selectionMark.ReplaceAllString(text, unknownSelection)
			}
			if _, ok := response["checkboxes"].([]any); !ok {
				return invalidResult("checkbox_mismatch", "vision_checkboxes_missing", "视觉模型未返回复选框清单", "")
			}
			if num(img, "detector_version", 0) == 2 {
				return scanMismatch(out.reason)
			}
			return invalidResult("checkbox_mismatch", "vision_checkboxes_mismatch", "复选框清单与原页或文字不一致，需人工核实", "")
		}
	}
	if state == "partial" {
		return invalidResult("validation_failed", "vision_partial", "视觉模型仅识读到部分文字", "")
	}
	out.complete = true
	return nil
}

// The code and label are both closed sets. Neither the transcription nor
// model-supplied labels or coordinates belong in diagnostics.
func scanMismatch(reason string) error {
	code, label := "vision_checkbox_uncertain", "原件勾选状态未能核实，请核对原件"
	switch reason {
	case badCaption, reusedCaption:
		code, label = "vision_checkbox_label", "清单选项与相邻原文或表头未能一一对应"
	case shortInventory, longInventory, shortLocations, truncatedLocations:
		code, label = "vision_checkbox_count", "复选框数量未对齐或位置清单不完整"
	case badState, conflictingState:
		code, label = "vision_checkbox_state", "原件、正文与清单的勾选状态不一致"
	case badOrder, badPosition, missingLocations:
		code, label = "vision_checkbox_location", "复选框顺序或位置与原件未能一一对应"
	}
	return invalidResult("checkbox_mismatch", code, label, "")
}

// The page can still be recovered by OCR after a model failure. Record the
// actual outcome separately, without copying any text, warning or image.
func (s *Server) logScanPage(ctx context.Context, page int, t transcription, configured bool) {
	level, reason := "warn", "no_text"
	switch {
	case !configured:
		reason = "no_reader"
	case t.complete:
		level, reason = "info", "ok"
	case t.text != "" && t.pending:
		reason = "checkbox_pending"
	case t.text != "":
		reason = "partial"
	}
	s.event(atStage(ctx, "vision"), "vision.page", level, M{
		"page": page, "reason": reason, "source": t.source, "text_chars": utf8.RuneCountInString(t.text),
		"complete": t.complete, "checkbox_pending": t.pending,
	})
}
