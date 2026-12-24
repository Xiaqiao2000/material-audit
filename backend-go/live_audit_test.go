package main

import "testing"

func TestLiveAuditSnapshot(t *testing.T) {
	points := []M{{"id": "first"}, {"id": "second"}, {"id": "third"}}
	b := M{"points": points, "review_version": indexedReviewVersion, "coverage": M{"state": "complete", "rule_review": M{"state": "running"}}}
	m := M{"total_points": 3, "coverage_state": "complete", "rule_review_state": "running"}
	initLiveAudit(m, points)
	assert := func(status string, version, remaining, pending int, phases ...string) {
		t.Helper()
		op := Operation{Type: "audit", Status: status, Body: pack(m)}
		progress := progressView(op)
		detail := reportView(nil, Audit{Body: pack(b)}, op)
		for _, v := range []M{progress, detail} {
			if num(v, "results_version", -1) != version || num(v, "remaining_points", -1) != remaining || num(v, "pending_tables", -1) != pending {
				t.Fatalf("live counters mismatch: %v", liveAuditFields(v))
			}
			states := maps(v["point_states"])
			if len(states) != len(phases) {
				t.Fatal("missing states")
			}
			for i, z := range states {
				if z["point_id"] != points[i]["id"] || z["state"] != phases[i] {
					t.Fatalf("bad state: %v", z)
				}
			}
		}
		for _, k := range []string{"results", "points", "text_checks", "point_batches", "section_checks", "table_review"} {
			if _, exists := progress[k]; exists {
				t.Fatalf("progress includes %s", k)
			}
		}
	}
	assert("queued", 0, 3, 0, "queued", "queued", "queued")
	m = unpack(pack(m))
	tables := []M{{"state": "complete"}, {"state": "running"}, {"state": "pending"}}
	b["table_review"] = M{"tables": tables}
	liveAuditTables(m, b)
	assert("running", 0, 3, 2, "queued", "queued", "queued")
	tables[1]["state"] = "complete"
	updateLiveAudit(m, b, "verifying")
	assert("running", 0, 3, 1, "checking", "checking", "checking")
	updateLiveAudit(m, b, "synthesizing")
	assert("running", 0, 3, 1, "synthesizing", "synthesizing", "synthesizing")
	failed := M{"point_id": "first", "verdict": "doubt", "synthesis_incomplete": true, "diagnostic_code": "contract_required"}
	valid := M{"point_id": "second", "verdict": "fail", "strict_digest": "valid"}
	summarizeResults(b, []M{failed, valid})
	updateLiveAudit(m, b, "synthesizing")
	updateLiveAudit(m, b, "synthesizing")
	assert("running", 2, 2, 1, "failed", "completed", "synthesizing")
	activeView := reportView(nil, Audit{Body: pack(b)}, Operation{Type: "audit", Status: "running", Body: pack(m)})
	visible := maps(activeView["results"])
	if len(visible) != 1 || visible[0]["point_id"] != "second" || visible[0]["strict_digest"] != nil || num(object(activeView["summary"]), "fail", -1) != 1 || num(object(activeView["summary"]), "doubt", -1) != 0 {
		t.Fatal("unverified or internal row leaked")
	}
	fillUnverified(b, "cancelled", "用户取消")
	updateLiveAudit(m, b, "finished")
	assert("cancelled", 3, 2, 1, "failed", "completed", "failed")
	end := reportView(nil, Audit{Body: pack(b)}, Operation{Type: "audit", Status: "cancelled", Body: pack(m)})
	if len(maps(end["results"])) != 3 || !flag(maps(end["results"])[0], "synthesis_incomplete") {
		t.Fatal("lost diagnostics after cancellation")
	}
}

func TestLiveAuditLegacyAndRetry(t *testing.T) {
	m := M{}
	b := M{"points": []M{{"id": "p"}}, "results": []M{{"point_id": "p", "verdict": "pass"}}}
	updateLiveAudit(m, b, "finished")
	op := Operation{Type: "audit", Status: "completed", Body: pack(m)}
	if len(liveAuditFields(progressView(op))) != 0 || len(liveAuditFields(reportView(nil, Audit{Body: pack(b)}, op))) != 0 {
		t.Fatal("legacy state fabricated")
	}
	b["review_version"] = indexedReviewVersion
	b["retry_base"] = M{"points": []M{{"id": "p"}, {"id": "other"}}}
	initLiveAudit(m, maps(b["points"]))
	updateLiveAudit(m, b, "finished")
	if len(maps(m["point_states"])) != 1 || num(m, "remaining_points", 0) != 1 || maps(m["point_states"])[0]["state"] != "failed" {
		t.Fatal("unverified row marked complete or scope expanded")
	}
}
