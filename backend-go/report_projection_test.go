package main

import "testing"

func TestReportProjectionRetainsPartialFindings(t *testing.T) {
	b := M{
		"review_version": compactReviewVersion, "group_labels": true, "layered_synthesis": true,
		"points":   []M{{"id": "local"}, {"id": "other"}},
		"coverage": M{"state": "complete", "rule_review": M{"state": "incomplete"}},
	}
	local := M{
		"point_id": "local", "verdict": "fail", "diagnostic_code": "date_order",
		"synthesis_incomplete": true, "synthesis_protocol": 3, "synthesis_section_error": "missing_citation",
		"reason_detail": "本地发现及未完成原因", "unit_checks": "U", "strict_digest": "local-only",
	}
	other := M{"point_id": "other", "verdict": "doubt", "strict_digest": "settled"}
	if !flag(summarizeResults(b, []M{local, other}), "manual_review_required") {
		t.Fatal("fixture must have a stored warning")
	}
	checkSummary := func(t *testing.T, summary M) {
		t.Helper()
		if !flag(summary, "manual_review_required") || !flag(summary, "synthesis_incomplete") || num(summary, "fail", -1) != 1 ||
			num(summary, "doubt", -1) != 1 || num(summary, "incomplete", -1) != 0 {
			t.Fatalf("lost warning or changed business counts: %v", summary)
		}
	}
	t.Run("report and record detail", func(t *testing.T) {
		view := reportView(nil, Audit{Body: pack(b)}, Operation{Status: "partial_success"})
		checkSummary(t, object(view["summary"]))
		row := maps(view["results"])[0]
		if str(row, "diagnostic_code") != "date_order" || str(row, "synthesis_section_error") != "missing_citation" ||
			!flag(row, "synthesis_incomplete") || row["reason_detail"] != local["reason_detail"] || row["strict_digest"] != nil || row["unit_checks"] != nil {
			t.Fatal("the two distinct findings must remain readable without internal receipts")
		}
	})
	t.Run("record summary without result rows", func(t *testing.T) {
		snapshot := pick(unpack(pack(b)), "summary", "table_state", "review_stage", "materials", "contracts")
		checkSummary(t, reportListSummary(snapshot, nil))
	})
	t.Run("combined with unchanged local finding", func(t *testing.T) {
		retry := M{
			"mode": "retry", "auto_submit": false, "retry_base": b,
			"coverage": M{"state": "complete", "rule_review": M{"state": "complete"}},
			"points":   []M{{"id": "other"}}, "results": []M{other},
		}
		view := reportView(nil, Audit{Body: pack(retry)}, Operation{Status: "completed"})
		if !flag(view, "can_combine") {
			t.Fatal("the completed partial retry must be combinable")
		}
		full := fullApprovalAudit(nil, "", Audit{ParentID: "base", Body: pack(retry)})
		checkSummary(t, summarizeResults(view, maps(full["results"])))
	})
	t.Run("published and recovered rows", func(t *testing.T) {
		meta := M{}
		initLiveAudit(meta, maps(b["points"]))
		updateLiveAudit(meta, b, "synthesizing")
		op := Operation{Status: "running", Body: pack(meta)}
		view := reportView(nil, Audit{Body: pack(b)}, op)
		if flag(object(view["summary"]), "manual_review_required") || len(maps(view["results"])) != 1 {
			t.Fatal("unpublished local finding leaked or ordinary doubt became a technical error")
		}
		published := object(recordView(op)["summary"])
		snapshot := pick(unpack(pack(b)), "summary")
		summary := reportListSummary(snapshot, published)
		if flag(summary, "manual_review_required") || flag(summary, "synthesis_incomplete") || num(summary, "fail", -1) != 0 || num(summary, "doubt", -1) != 1 {
			t.Fatal("live list disagrees with the published details")
		}
		snapshot["table_state"] = "pending"
		if !flag(reportListSummary(snapshot, published), "manual_review_required") {
			t.Fatal("publishing counts suppressed an independent table warning")
		}
		if flag(summarizeResults(unpack(pack(b)), []M{{"point_id": "local", "verdict": "fail"}, other}), "manual_review_required") {
			t.Fatal("fresh results inherited a resolved warning")
		}
	})
}

func TestReportProjectionLegacyRetry(t *testing.T) {
	b := M{
		"strict_full_text": true, "strict_retry": true, "points": []M{{"id": "p"}},
		"retry_base": M{"results": []M{{
			"point_id": "p", "verdict": "incomplete",
			"original_result": M{"point_id": "p", "verdict": "doubt", "diagnostic_code": "prior"},
		}}},
	}
	view := reportView(nil, Audit{Body: pack(b)}, Operation{Status: "cancelled"})
	row := maps(view["results"])[0]
	if str(object(row["original_result"]), "diagnostic_code") != "prior" || str(row, "verdict") != "incomplete" ||
		view["retry_base"] != nil || view["strict_retry"] != nil {
		t.Fatal("legacy retry lost the original result or exposed its private snapshot")
	}
	ordinary := M{"results": []M{{"verdict": "doubt", "synthesis_review_required": true}}}
	view = reportView(nil, Audit{Body: pack(ordinary)}, Operation{Status: "completed"})
	if flag(object(view["summary"]), "manual_review_required") || view["review_version"] != nil {
		t.Fatal("ordinary historical doubt inferred a technical gap or protocol")
	}
}

func TestReportProjectionTerminalUsesFrozenProtocol(t *testing.T) {
	for _, status := range []string{"failed", "cancelled", "interrupted"} {
		t.Run(status, func(t *testing.T) {
			b := M{
				"review_version": compactReviewVersion, "group_labels": true, "layered_synthesis": true, "shared_evidence_version": sharedEvidenceVersion, "inspection_clock_check": true,
				"points": []M{{"id": "p"}}, "coverage": M{"state": "complete"},
				"retry_base": M{"results": []M{{"point_id": "p", "verdict": "pass"}}},
			}
			view := reportView(nil, Audit{Body: pack(b)}, Operation{Status: status})
			result := maps(view["results"])[0]
			if str(result, "suggestion") != "请继续审核未完成项。" || str(result, "verdict") != "incomplete" || result["original_result"] != nil {
				t.Fatalf("missing row used the wrong retry protocol: %v", result)
			}
			for _, key := range []string{"retry_base", "review_version", "group_labels", "layered_synthesis", "shared_evidence_version", "inspection_clock_check", "strict_retry", "fast_retry"} {
				if _, exists := view[key]; exists {
					t.Fatalf("%s leaked into the report", key)
				}
			}
		})
	}
}
