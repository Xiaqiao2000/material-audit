package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func reconciliationFixture() (M, M, evidenceSet) {
	src := factPassage("合成台账", "合成台账，完成两次。", false)
	tail := factPassage("另一份记录", "合成附记，仅一次。", false)
	p := M{"id": "point"}
	first, _ := citation(src, "完成两次。")
	second, _ := citation(tail, "仅一次。")
	a := finding(p, "pass", "ai", "", "记录两次。", "", []M{first})
	b := finding(p, "fail", "ai", "", "附记仅一次。", "核实附记。", []M{first, second})
	old := combinePointReviews(p, []M{a, b})
	old["unit_checks"] = "SC"
	return p, unpack(pack(old)), evidenceSet{files: []M{src.file, tail.file}, reviewFacts: []reviewFact{{original: src, offset: 0}, {original: tail, offset: 1}}}
}

func TestReconciliationRequiresFrozenEvidence(t *testing.T) {
	_, prior, set := reconciliationFixture()
	sources, conflicts, err := reconciliationSources(prior, "SC", set.reviewFacts)
	if err != nil || len(sources) != 3 || len(conflicts) != 1 || !conflicts[3] || sources[2].text != set.reviewFacts[1].original.text {
		t.Fatal("missing conflicting source")
	}
	if sources[0].start != 5 || sources[0].text != "完成两次。" {
		t.Fatal("wrong original offset")
	}
	batches := maps(prior["batch_findings"])
	if len(batches) != 2 || batches[0]["verdict"] != "pass" || batches[1]["verdict"] != "fail" || pack(batches[1]["citation_indices"]) != "[1,2]" {
		t.Fatal("lost original batch references")
	}
	for field, value := range (M{"start": -1, "end": 32, "quote": "完成三次。", "snapshot_file_id": "其他资料", "parse_version_id": "v2", "segment_id": "另一段"}) {
		forged := unpack(pack(prior))
		maps(forged["citations"])[0][field] = value
		if _, _, e := reconciliationSources(forged, "SC", set.reviewFacts); e == nil {
			t.Errorf("accepted invalid %s", field)
		}
	}
	for _, marks := range []string{"S", "S?", "SCC"} {
		if _, _, e := reconciliationSources(prior, marks, set.reviewFacts); e == nil {
			t.Fatal("accepted invalid marks")
		}
	}
}

func TestReconciliationCannotClearAnUnexplainedConflict(t *testing.T) {
	p, prior, set := reconciliationFixture()
	before := pack(prior)
	for _, fault := range []string{"no_detail", "unresolved", "no_conflict_citation", "bad_point", "bad_review", "bad_citation", "no_contract", "legacy", "ok"} {
		t.Run(fault, func(t *testing.T) {
			p, prior := merge(M{}, p), merge(M{}, prior)
			expectedLinks := 2
			if fault == "legacy" {
				delete(prior, "batch_findings")
				expectedLinks = 0
			}
			if fault == "no_contract" {
				p["requires_contract_basis"] = true
			}
			gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var request struct{ Messages []M }
				if err := json.NewDecoder(r.Body).Decode(&request); err != nil || len(request.Messages) != 2 {
					t.Error("invalid request")
					return
				}
				task := unpack(str(request.Messages[1], "content"))
				if len(maps(task["evidence"])) != 3 || len(maps(task["batch_findings"])) != expectedLinks || !flag(maps(task["evidence"])[2], "conflict") || str(object(task["original_result"]), "reason_detail") != str(prior, "reason_detail") {
					t.Error("incomplete comparison")
				}
				reply := M{"point_id": p["id"], "review_id": task["review_id"], "verdict": "pass", "reason": "统计范围不同。", "reason_detail": "对照原件，统计范围不同。", "conflict_resolution": "已核实附记只含第一期。", "citations": []M{{"index": 1}, {"index": 3}}}
				switch fault {
				case "no_detail":
					delete(reply, "reason_detail")
				case "unresolved":
					delete(reply, "conflict_resolution")
				case "no_conflict_citation":
					reply["citations"] = []M{{"index": 1}}
				case "bad_point":
					reply["point_id"] = "another"
				case "bad_review":
					reply["review_id"] = "another"
				case "bad_citation":
					reply["citations"] = []M{{"index": 4}}
				}
				_ = json.NewEncoder(w).Encode(M{"choices": []M{{"message": M{"content": pack(reply)}}}})
			}))
			defer gateway.Close()
			model := M{"url": gateway.URL, "max_retries": 0}
			got := (&Server{}).reconcilePoint(context.Background(), "owner", p, prior, set, model, "")
			retainPrior(got, prior)
			if (fault != "legacy" && before != pack(prior)) || str(got, "unit_checks") != "SC" || object(got["original_result"])["unit_checks"] != nil || str(object(got["original_result"]), "verdict") != "doubt" {
				t.Fatal("lost original or leaked matrix")
			}
			if fault == "no_contract" {
				if str(got, "verdict") != "doubt" || str(got, "diagnostic_code") != "contract_basis_unsubstantiated" || !strings.Contains(str(got, "reason_detail"), "统计范围不同") {
					t.Fatal("insufficient contract evidence or explanation lost")
				}
			} else if fault != "ok" && fault != "legacy" {
				if str(got, "verdict") != "incomplete" || disputedResult(got) == nil {
					t.Fatal("accepted unverifiable resolution")
				}
			} else if str(got, "verdict") != "pass" || disputedResult(got) != nil || !strings.Contains(str(got, "reason_detail"), "已核实附记") {
				t.Fatal("valid resolution lost")
			}
		})
	}
}

func TestReconciliationResumesOnlyPendingDisputes(t *testing.T) {
	p, prior, _ := reconciliationFixture()
	unchanged := M{"point_id": "q", "verdict": "pass", "method": "ai", "unit_checks": "NN"}
	view := M{"auto_submit": false, "points": []M{p, {"id": "q"}}, "coverage": M{"state": "complete", "rule_review": M{"state": "complete", "total_units": 2, "total_points": 2}}, "results": []M{prior, unchanged}}
	if reconciliationCount(view, "completed") != 1 || reconciliationCount(view, "running") != 0 {
		t.Fatal("incorrect eligibility")
	}
	view["auto_submit"] = true
	if reconciliationCount(view, "completed") != 0 {
		t.Fatal("automatic submission accepted")
	}
	view["auto_submit"] = false
	view["retry_base"] = pick(view, "results", "points")
	view["reconcile_disagreements"] = true
	view["results"] = []M{}
	parent := object(view["coverage"])
	view["coverage"] = queuedCoverage(parent, 2)
	if str(object(parent["rule_review"]), "state") != "complete" || str(object(object(view["coverage"])["rule_review"]), "state") != "running" {
		t.Fatal("queue changed the parent or inherited completed findings")
	}
	fillUnverified(view, "cancelled", "中止")
	updateRuleReview(view, true)
	if reconciliationCount(view, "cancelled") != 1 || str(maps(view["results"])[1], "verdict") != "pass" || str(maps(view["results"])[0], "verdict") != "incomplete" {
		t.Fatal("cancellation dropped prior evidence or changed an unaffected point")
	}
}
