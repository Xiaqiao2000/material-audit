package main

import (
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"
)

// Table layout is a separate sidecar. Only text is a valid quote target.
type centerPart struct {
	text   string
	tables []M
}

func centerParts(parsed M, capacity int, layout bool) ([]centerPart, error) {
	if !layout {
		var parts []centerPart
		for _, s := range centerChunks(parsed, capacity) {
			parts = append(parts, centerPart{text: s})
		}
		return parts, nil
	}
	var parts []centerPart
	var part centerPart
	used, offset := 0, 0
	flush := func() {
		if part.text != "" {
			parts = append(parts, part)
		}
		part, used, offset = centerPart{}, 0, 0
	}
	for _, seg := range maps(parsed["segments"]) {
		raw := []rune(str(seg, "text"))
		if len(raw) == 0 {
			continue
		}
		for start := 0; start < len(raw); {
			var entry M
			cost := 0
			if grid := object(seg["_table_context"]); grid != nil {
				entry = M{"offset": offset, "start": start, "table": grid, "position": seg["locator_label"]}
				cost = utf8.RuneCountInString(pack(entry)) + 24
			}
			if used > 0 && used+cost+len(raw)-start+1 > capacity {
				flush()
				continue
			}
			if capacity-cost < 1 {
				return nil, errors.New("表格定位信息与原文超过上下文，请调整模型设置后重审")
			}
			end := selectionBoundary(raw, start, min(len(raw), start+capacity-cost))
			if end <= start {
				return nil, errors.New("单个选项和表格上下文过长，未截断原文")
			}
			if used > 0 {
				part.text += "\n"
				used++
				offset++
			}
			if entry != nil {
				entry["offset"], entry["end"] = offset, offset+end-start
				part.tables = append(part.tables, entry)
			}
			part.text += string(raw[start:end])
			used += cost + end - start
			offset += end - start
			start = end
			if start < len(raw) {
				flush()
			}
		}
	}
	flush()
	return parts, nil
}

// A single-document question does not authorize adding outside records.
// Keep arithmetic separate from the batch workflow's independent evidence review.
func (report *centerReport) collectTables(run *tableRun) {
	if len(run.tables) == 0 {
		return
	}
	review := run.finalizeTables(false)
	diffs, pending := num(review, "differences", 0), num(review, "pending_tables", 0)
	for _, r := range run.reports {
		if str(r, "state") != "complete" {
			report.Warnings = append(report.Warnings, str(r, "position")+" 表格待核。"+strings.Join(stringsOf(r["pending"]), "；"))
		}
		for _, rows := range [][]M{maps(r["items"]), maps(r["totals"])} {
			for _, row := range rows {
				issues := stringsOf(row["differences"])
				if len(issues) == 0 {
					continue
				}
				ref := object(row["citation"])
				if refs := maps(row["citations"]); len(refs) >= 2 {
					ref = refs[1]
				}
				report.Findings = append(report.Findings, centerFinding{Issue: strings.Join(issues, "；"), Severity: "high",
					Basis: "本次解析的原始单元格与表内复算结果不一致。", Suggestion: "核实评分标准、实得分和汇总范围。",
					Quote: str(ref, "quote"), SegmentID: str(ref, "segment_id"), LocatorLabel: str(ref, "locator_label"), LocatorMeta: object(ref["locator_meta"])})
			}
		}
	}
	if pending > 0 || diffs > 0 {
		if report.Conclusion == "pass" {
			report.Conclusion = "review"
		}
		report.Summary = fmt.Sprintf("表格核验发现 %d 处计分差异，%d 张表待核，需对照原件。\n%s", diffs, pending, report.Summary)
	}
	report.Tables = pick(review, "state", "tables", "total_items", "total_items_known", "differences", "pending_tables")
	report.Tables["scope"] = "document"
}
