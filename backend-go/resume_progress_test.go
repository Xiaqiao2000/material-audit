package main

import (
	"errors"
	"testing"
)

func TestPendingGroupReadingProgress(t *testing.T) {
	for _, status := range []string{"running", "failed", "partial_success", "cancelled", "interrupted"} {
		body := M{"review_version": groupReviewVersion, "points": []M{{"id": "a"}, {"id": "b"}}}
		coverage := M{"state": "running", "total_segments": 8, "reviewed_segments": 2}
		initReadingReview(body, coverage, 9, true)
		if status != "running" {
			body = unpack(pack(body))
			fillUnverified(body, status, "读文未完成")
			updateRuleReview(body, true)
		}
		info := object(object(body["coverage"])["rule_review"])
		meta := M{"stage": "reading", "coverage_state": "running", "rule_review_state": info["state"], "percent": 12}
		copyStrictProgress(meta, info)
		op := Operation{Type: "retry", Status: status, Body: pack(meta)}
		if num(info, "total_units", 0) != 9 || strictComplete(info) || submittable(op) {
			t.Errorf("%s: pending groups lost original units or allowed approval", status)
		}
		for _, view := range []M{info, progressView(op), (&Server{}).taskProgress(op), recordView(op)} {
			if str(view, "review_unit") != "group" || num(view, "total_groups", -1) != 0 || num(view, "total_pairs", -1) != 0 ||
				num(view, "total_points", 0) != 2 || num(view, "checked_pairs", -1) != 0 || num(view, "synthesized_points", -1) != 0 {
				t.Errorf("%s: pending groups misrepresented as completed or per-unit work: %v", status, view)
				break
			}
		}
	}
	body := M{"review_version": unifiedReviewVersion, "points": []M{{"id": "a"}, {"id": "b"}}}
	initReadingReview(body, M{}, 9, false)
	info := object(object(body["coverage"])["rule_review"])
	if num(info, "total_pairs", 0) != 18 || str(info, "review_unit") == "group" {
		t.Fatal("per-unit plan changed")
	}
}

func TestInterruptedReviewKeepsSynthesisCandidates(t *testing.T) {
	for _, variant := range []M{{"review_version": unifiedReviewVersion}, {"review_version": groupReviewVersion}, {"strict_full_text": true}} {
		points := []M{{"id": "a"}, {"id": "b"}}
		window := strictWindow{sources: make([]passage, 2), key: "snapshot"}
		receipt := M{"first": 0, "point_id": "a", "marks": "SN", "citations": []M{{"index": 1}}}
		if groupVersion(variant) {
			window.groups = []evidenceGroup{{end: 2}}
			merge(receipt, M{"first_group": 0, "group_ends": []int{2}, "marks": "S", "citations": []M{{"index": 1, "class": "S"}}})
		}
		key := window.pointKey(points[0])
		receipt["hash"] = strictReceiptHash(key, receipt)
		completed := M{"point_id": "a", "verdict": "pass"}
		completed["strict_digest"] = strictDigest([]M{receipt}, completed)
		base := M{"points": points, "results": []M{completed, {"point_id": "b", "verdict": "incomplete"}}}
		cache := M{"a": M{key: receipt}}
		for _, stopped := range []string{"cancelled", "interrupted", "failed"} {
			body := merge(M{"mode": "retry", "resume_full_text": true, "strict_retry": true,
				"points": points, "retry_base": base, "point_batches": cache}, variant)
			fillUnverified(body, stopped, "审核中断")
			full := fullApprovalAudit(nil, "", Audit{ParentID: "parent", Body: pack(body)})
			if pointFinished(maps(full["results"])[0]) || strictReceipts(full, "a") != nil {
				t.Fatal("an unvalidated candidate was exposed as completed")
			}
			base = continuedReviewBase(full, true)
			cache = object(full["point_batches"])
			batch := window.cached(points[0], object(cache["a"]))
			if batch == nil || window.cached(M{"id": "a", "standard": "已变更"}, object(cache["a"])) != nil {
				t.Fatal("resume did not bind the receipt to the original point")
			}
			prior := priorFindings(M{"retry_base": base})
			if !pointFinished(prior["a"]) || str(prior["a"], "strict_digest") != strictDigest([]M{batch}, prior["a"]) || pointFinished(prior["b"]) {
				t.Errorf("%v %s: previous synthesis lost during resume", variant, stopped)
				break
			}
			full["strict_started"] = true
			current := continuedReviewBase(full, true)
			if pointFinished(maps(current["results"])[0]) {
				t.Fatal("discarded the newer run after validation started")
			}
		}
	}
}

func TestReviewProgressRequiresKnownUnitAndSynthesis(t *testing.T) {
	valid := M{"percent": 100, "coverage_state": "complete", "checkbox_state": "complete", "rule_review_state": "complete",
		"total_points": 2, "synthesized_points": 2, "total_pairs": 6, "checked_pairs": 6, "total_groups": 3, "synthesis_state": "complete"}
	for _, kind := range []string{"group", "unit", "future"} {
		for _, present := range []bool{true, false} {
			meta := merge(M{"review_unit": kind}, valid)
			want := 100
			if !present {
				delete(meta, "synthesis_state")
			}
			if !present || kind == "future" {
				want = 99
			}
			op := Operation{Type: "audit", Status: "completed", Body: pack(meta)}
			for _, v := range []M{progressView(op), (&Server{}).taskProgress(op)} {
				if num(v, "percent", 0) != want || str(v, "review_unit") != kind {
					t.Errorf("%s synthesis=%v: expected %d%%, got %v%%", kind, present, want, v["percent"])
					break
				}
			}
		}
	}
}

func TestInterruptedReviewRetainsUnvisitedTableReceipts(t *testing.T) {
	model := M{"context_window": 16000, "max_tokens": 2048}
	job := tableJob{prompt: "原文字段", input: M{"task": "score_review"}}
	key := pointBatchKey(tableReplyPrompt("table_evidence", job, model), job.input, nil, model)
	receipt := M{"batch_id": key[:24], "results": []M{{"cell": "R2C2"}}}
	body := M{"review_version": groupReviewVersion, "table_checks": M{key: receipt, "obsolete": receipt}}
	jobs := []tableJob{job}
	for _, bad := range []string{"batch", "cell"} {
		j := tableJob{prompt: job.prompt, input: M{"task": "score_review", "field": bad}}
		badKey := pointBatchKey(tableReplyPrompt("table_evidence", j, model), j.input, nil, model)
		batch := badKey[:24]
		if bad == "batch" {
			batch = "wrong"
		}
		object(body["table_checks"])[badKey] = M{"batch_id": batch, "results": []M{{"cell": "R0C0"}}}
		j.validate = func(m M) error {
			if bad == "batch" {
				t.Error("wrong batch passed the envelope check")
			}
			return errors.New("invalid cell")
		}
		j.accept = func(m M, err error) {
			if err == nil || m != nil {
				t.Errorf("accepted invalid %s", bad)
			}
		}
		jobs = append(jobs, j)
	}
	var resumed tableRun
	var set evidenceSet
	for i := 0; i < 3; i++ {
		set = groupPlanningTable(t, "")
		resumed = tableRun{server: &Server{}, body: body, issue: "模型不可用", model: model}
		if !resumed.prepare(t.Context(), set) || len(resumed.tables) == 0 || len(resumed.checks) != 0 {
			t.Fatal("unverified candidates must not count as mapping receipts")
		}
		body = unpack(pack(body))
		if object(body["table_checks"])[key] == nil {
			t.Fatal("interruption during reading discarded a later-stage table receipt")
		}
	}
	checked, accepted := false, false
	jobs[0].validate = func(m M) error {
		checked = true
		if rows := maps(m["results"]); len(rows) != 1 || str(rows[0], "cell") != "R2C2" {
			return errors.New("invalid cell")
		}
		return nil
	}
	jobs[0].accept = func(m M, err error) { accepted = err == nil && m != nil }
	if !resumed.execute(t.Context(), "table_evidence", jobs) || !checked || !accepted {
		t.Fatal("valid candidate did not pass through verification after resume")
	}
	if !resumed.finish(t.Context(), set) {
		t.Fatal("did not finalize table checks")
	}
	if got := object(resumed.body["table_checks"]); len(got) != 1 || got[key] == nil {
		t.Fatal("final cache should contain only revalidated receipts")
	}
}
