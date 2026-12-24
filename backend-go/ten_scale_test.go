package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync/atomic"
	"testing"
)

// Same scale as the 17+1 comparison, using generated files only. Put a
// disagreement in two different files, one after the last split boundary.
// The loopback responder is a protocol fixture, not an accuracy benchmark.
func TestTenFullScaleOriginalsAndIndependentResults(t *testing.T) {
	var codes []string
	for code := range reviewDomains {
		codes = append(codes, code)
	}
	sort.Strings(codes)
	var points []M
	for _, code := range codes {
		p := syntheticDomain(t, code)
		points = append(points, p)
	}
	var originals []passage
	const a = "甲服务本期实际执行三次"
	const b = "甲服务本期实际执行五次"
	add := func(name string, count int, contract bool) {
		for j := 0; j < count; j++ {
			text := fmt.Sprintf("第%d行 例行记录", j+1)
			if j == 0 {
				text = name + " " + text
			}
			if j == 1 && strings.Contains(name, "巡检报告") {
				text = "巡检日期见原件"
			}
			if len(originals) < 866 {
				text = "☑ " + text
			}
			if j == count-1 {
				if !strings.Contains(name, "巡检报告") || len(originals) == 50 {
					text += " " + strings.Repeat("合成正常正文", 133)
				}
				switch name {
				case "半年服务总结":
					text += " " + a
				case "系统维护报告":
					text += " " + b
				}
			}
			p := factPassage(name, text, contract)
			if len(originals) < 866 {
				p.seg["locator_meta"] = M{"checkboxes": []M{{"state": "checked", "offset": 0}}}
			}
			originals = append(originals, p)
		}
	}
	for i := 1; i <= 12; i++ {
		add(fmt.Sprintf("巡检报告%02d", i), 51, false)
	}
	add("半年服务总结", 76, false)
	add("系统维护报告", 219, false)
	add("操作手册", 14, false)
	add("会议纪要", 8, false)
	add("培训教材", 19, false)
	add("合成合同", 65, true)
	s := domainSample(originals...)
	s.reviewFacts = nil
	var readings, checks, syntheses atomic.Int32
	var payloadBytes atomic.Int64
	var sawBoth atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Messages []M }
		if json.NewDecoder(r.Body).Decode(&req) != nil || len(req.Messages) != 2 {
			t.Error("bad gateway input")
			return
		}
		payloadBytes.Add(int64(len(pack(req.Messages))))
		input := unpack(str(req.Messages[1], "content"))
		var reply M
		switch str(input, "task") {
		case "full_text_review":
			readings.Add(1)
			var observations []M
			for _, u := range maps(input["units"]) {
				text := str(u, "text")
				item := M{"index": u["index"], "summary": "合成记录", "quote": localAnchor(text)}
				if strings.HasPrefix(text, "☑") {
					item["selections"] = "1"
				}
				observations = append(observations, item)
			}
			reply = M{"batch_id": input["batch_id"], "reviews": observations}
		case "strict_review":
			checks.Add(1)
			var results []M
			units := maps(input["units"])
			first := num(input, "first_unit", 0) - 1
			for i, u := range units {
				if str(u, "text") != s.reviewFacts[first+i].original.text {
					t.Error("original changed")
				}
			}
			for _, p := range maps(input["points"]) {
				unrelated, evidence := []int{}, []M{}
				for _, group := range maps(input["groups"]) {
					n := num(group, "group", 0)
					var refs []int
					for j := num(group, "first", 0); j <= num(group, "last", 0); j++ {
						if containsAny(str(units[j-1], "text"), a, b) {
							refs = append(refs, j)
						}
					}
					if len(refs) > 0 {
						evidence = append(evidence, M{"group": n, "conflict": refs})
					} else {
						unrelated = append(unrelated, n)
					}
				}
				results = append(results, M{"point_id": p["id"], "unrelated": unrelated, "evidence": evidence, "reason": "核对本期实际执行次数。"})
			}
			reply = M{"batch_id": input["batch_id"], "results": results}
		case "strict_synthesis":
			syntheses.Add(1)
			refs := []int{}
			hasA, hasB := false, false
			for _, u := range maps(input["evidence"]) {
				text := str(u, "text")
				if !flag(u, "scope_only") && containsAny(text, a, b) {
					hasA = hasA || strings.Contains(text, a)
					hasB = hasB || strings.Contains(text, b)
					refs = append(refs, num(u, "index", 0))
				}
			}
			verdict := "doubt"
			if input["point_id"] == "test-contradiction" {
				if !hasA || !hasB || len(refs) != 2 {
					t.Error("missing one side of a cross-file conflict")
				}
				sawBoth.Store(hasA && hasB)
				verdict = "fail"
			}
			if len(refs) == 0 {
				refs = []int{1}
			}
			reply = M{"point_id": input["point_id"], "review_id": input["review_id"], "verdict": verdict, "reason": "同一期间的次数需核对。", "reason_detail": "应核实原始记录。", "suggestion": "核实执行次数。", "citations": refs}
		default:
			t.Errorf("unexpected request %s", str(input, "task"))
			return
		}
		_ = json.NewEncoder(w).Encode(M{"choices": []M{{"message": M{"content": pack(reply)}}}})
	}))
	defer server.Close()
	model := M{"url": server.URL, "context_window": 65536, "max_tokens": 32768, "max_concurrency": 2, "max_retries": 0}
	body := M{"review_version": sharedReviewVersion, "points": points, "materials": s.files, "contracts": s.contracts, "coverage": M{"state": "complete", "rule_review": M{"total_units": 1020}}}
	files := planReading(s, model)
	fitGroupReading(files, nil, model)
	compactReadingHeaders(files)
	batches, boxes := 0, 0
	legacy := s
	ctx := withAuditModelState(context.Background())
	for _, file := range files {
		for _, batch := range file.batches {
			batches++
			saved, problem := (&Server{}).reviewBatch(ctx, "test", model, batch, true, nil, nil, nil)
			old, valid := batch.validate(saved)
			if !valid || problem != "" {
				t.Fatalf("legacy reading: %s", problem)
			}
			legacy.reviewFacts = append(legacy.reviewFacts, old...)
			receipt := localReading(batch, body)
			if batch.checkedReading(receipt, body) != nil {
				t.Fatal("a local index was accepted as an AI reading")
			}
			facts, ok := batch.validate(receipt)
			if !ok {
				t.Fatal("missing original reading receipt")
			}
			for _, f := range facts {
				boxes += len(selectionSequence(f.original))
			}
			s.reviewFacts = append(s.reviewFacts, facts...)
		}
	}
	if len(files) != 18 || len(s.passages) != 1013 || len(s.reviewFacts) != 1020 || boxes != 866 {
		t.Fatalf("wrong coverage %d/%d/%d/%d", len(files), len(s.passages), len(s.reviewFacts), boxes)
	}
	prior := M{"review_version": indexedReviewVersion, "points": points, "materials": s.files, "contracts": s.contracts, "coverage": M{"state": "complete", "rule_review": M{"total_units": 1020}}}
	priorRows, priorProgress := runDomainPlan(t, prior, legacy, model)
	if !strictComplete(priorProgress) || len(priorRows) != 34 || !sawBoth.Swap(false) || len(legacy.reviewFacts) != len(s.reviewFacts) {
		t.Fatal("baseline must also complete every check and cite both documents")
	}
	beforeRead, beforeCheck, beforeFinal, beforeBytes := readings.Swap(0), checks.Swap(0), syntheses.Swap(0), payloadBytes.Swap(0)
	if beforeRead != int32(batches) || beforeFinal != 34 {
		t.Fatal("baseline is missing requests")
	}
	freezeReviewGroups(points)
	rows, progress := runDomainPlan(t, body, s, model)
	if !strictComplete(progress) || len(rows) != 34 || !sawBoth.Load() || readings.Load() != 0 || checks.Load() >= beforeCheck || syntheses.Load() != 34 || payloadBytes.Load() >= beforeBytes {
		t.Fatalf("coverage or reduction failed: calls %d vs %d, completed %d", checks.Load(), beforeCheck, num(progress, "synthesized_points", 0))
	}
	pairs := num(progress, "checked_pairs", 0)
	if pairs != num(progress, "total_pairs", 0) || pairs != num(progress, "total_groups", 0)*34 || pairs != num(progress, "local_pairs", 0)+num(progress, "ai_pairs", 0) {
		t.Fatalf("inconsistent classifications %v", progress)
	}
	ids := map[string]bool{}
	for i, row := range rows {
		if priorRows[i]["point_id"] != row["point_id"] || priorRows[i]["verdict"] != row["verdict"] {
			t.Fatal("lost result or changed fixture verdict")
		}
		id := str(row, "point_id")
		if ids[id] || !pointFinished(row) || str(row, "strict_digest") == "" || str(row, "review_group") == "" {
			t.Fatalf("incomplete or duplicate result %s", id)
		}
		ids[id] = true
		if id == "test-contradiction" && (row["verdict"] != "fail" || len(maps(row["citations"])) != 2) {
			t.Error("contradiction not cited")
		}
		covered := 0
		for _, v := range strictReceipts(body, id) {
			labels, ok := sourceMarks(object(v))
			if !ok {
				t.Fatal("invalid original marks")
			}
			covered += len(labels)
		}
		if covered != 1020 {
			t.Fatalf("rule %s covered %d originals", id, covered)
		}
	}
	t.Logf("synthetic read/check/synthesize calls: %d/%d/%d -> %d/%d/%d, serialized messages %d -> %d bytes, %d pairs, %d original positions", beforeRead, beforeCheck, beforeFinal, readings.Load(), checks.Load(), syntheses.Load(), beforeBytes, payloadBytes.Load(), pairs, len(rows)*len(s.reviewFacts))
}
