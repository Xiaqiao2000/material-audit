package main

import "strings"

const fileFindingPrompt = " 仅在能独立判断某份交付件时，附加 file_checks 数组，每份一条，含 index（本次 citations 里直接支持该文件结论的原文编号）、verdict（pass、fail 或 doubt）、reason（本文件依据）。不得由批次结论反推文件合格，不确定可省略。"

// Optional file-level conclusions are bound to the SAME direct quotes
// already verified for the rule. The model cannot supply file identifiers.
// Missing or malformed extras never get promoted to a document pass.
func attachFileFindings(p, row, reply, input M, sources []passage) M {
	if str(row, "diagnostic_code") != "" || !pointFinished(row) || len(maps(reply["file_checks"])) == 0 {
		return row
	}
	evidence := maps(input["evidence"])
	if len(evidence) != len(sources) {
		return row
	}
	cited := map[int]bool{}
	anchors, ok := citationEntries(reply["citations"])
	if !ok {
		return row
	}
	for _, a := range anchors {
		cited[num(a, "index", 0)] = true
	}
	disputed := map[string]bool{}
	for i, s := range sources {
		r := evidence[i]
		_, pending := readingSelections(s)
		if flag(r, "conflict") || flag(r, "uncertain") || flag(r, "table_pending") || pending {
			disputed[str(s.file, "id")] = true
		}
	}
	seen := map[string]int{}
	var checks []M
	for _, f := range maps(reply["file_checks"]) {
		n := num(f, "index", 0)
		if !cited[n] || n < 1 || n > len(sources) {
			continue
		}
		s, r := sources[n-1], evidence[n-1]
		id := str(s.file, "id")
		if id == "" || s.contract || flag(r, "scope_only") || flag(r, "table_pending") || fileNeedsManualReview(s.file) {
			continue
		}
		verdict, why := str(f, "verdict"), strings.TrimSpace(str(f, "reason"))
		if !has([]string{"pass", "fail", "doubt"}, verdict) || why == "" || len([]rune(why)) > 240 {
			continue
		}
		if verdict == "pass" && (disputed[id] || num(input, "indirect_units", 0) > 0 || num(input, "omitted_related", 0) > 0) {
			continue
		}
		checks = mergeFileCheck(checks, seen, M{"file_id": id, "verdict": verdict, "reason": why})
	}
	return withFileChecks(p, row, checks)
}

func withFileChecks(p, row M, checks []M) M {
	if has([]string{"pass", "not_applicable"}, str(row, "verdict")) {
		for _, f := range checks {
			if str(f, "verdict") != "pass" {
				out := groupDoubt(p, row, "file_verdict_conflict", "文件核验结果与整批结论冲突，需对照引文核实。", maps(row["citations"]))
				row = merge(merge(M{}, row), out)
				row["synthesis_review_required"] = true
				break
			}
		}
	}
	if len(checks) > 0 {
		row["file_checks"] = checks
	}
	return row
}

// Keep the adverse observation when a second analysis of the same file
// disagrees. One positive statement cannot cancel contrary direct evidence.
func mergeFileCheck(rows []M, seen map[string]int, check M) []M {
	id := str(check, "file_id")
	if i, ok := seen[id]; ok {
		if str(rows[i], "verdict") == "pass" && str(check, "verdict") != "pass" {
			rows[i] = check
		}
		return rows
	}
	seen[id] = len(rows)
	return append(rows, check)
}
