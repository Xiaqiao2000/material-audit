package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"unicode/utf8"
)

// Independently expand the wire format as described to the reviewer. Use
// JSON values, so that tests also exercise number conversion and identity.
func unpackLedger(t *testing.T, payload M) []M {
	t.Helper()
	wire := unpack(pack(payload))
	files, defs := maps(wire["file_inventory"]), maps(wire["table_defs"])
	entries, ok := wire["evidence"].([]any)
	if !ok {
		t.Fatal("empty ledger")
	}
	var rows []M
	for i, raw := range entries {
		row := raw.([]any)
		at := row[3].([]any)
		file := int(at[1].(float64))
		if int(row[0].(float64)) != i+1 || file <= 0 || num(files[file-1], "ref", 0) != file {
			t.Fatal("misbound row")
		}
		r := M{"index": row[0], "text": row[1], "unit": at[0], "file": file, "batch": at[2], "start": at[3], "position": at[4], "contract": files[file-1]["contract"]}
		for _, code := range row[2].(string) {
			k := map[rune]string{'C': "conflict", 'G': "group_context", 'U': "uncertain", 'N': "scope_only"}[code]
			if k == "" || r[k] != nil {
				t.Fatal("bad flags")
			}
			r[k] = true
		}
		if len(row) > 4 && row[4] != nil {
			grid := row[4].([]any)
			ref := int(grid[0].(float64))
			def := defs[ref-1]
			if num(def, "file", 0) != file || num(def, "ref", 0) != ref {
				t.Fatal("foreign table")
			}
			g := pick(def, "id", "kind", "headers")
			g["row"] = grid[1]
			if len(grid) > 3 {
				merge(g, object(grid[3]))
			}
			var cells []any
			for _, rawCell := range grid[2].([]any) {
				c := rawCell.([]any)
				if len(c) == 5 {
					key := fmt.Sprintf("R%.0fC%.0f", grid[1], c[0])
					if g["through"] == nil {
						g["through"] = M{}
					}
					object(g["through"])[key] = c[3:]
				}
				cells = append(cells, c[:3])
			}
			g["cells"] = cells
			r["table"] = g
		}
		if len(row) == 6 {
			merge(r, object(row[5]))
		}
		rows = append(rows, r)
	}
	return rows
}

func TestLayeredLedgerRoundTrip(t *testing.T) {
	files := []M{{"ref": 1, "contract": false}, {"ref": 2, "contract": false}, {"ref": 3, "contract": true}}
	var rows []M
	for i := 1; i <= 356; i++ {
		f := 1 + (i-1)/142
		text := fmt.Sprintf("第%d行  √甲  □乙  ○丙  复核\n不通过  12.50%%", i)
		r := M{"index": i, "unit": i * 2, "batch": (i-1)/60 + 1, "file": f, "text": text, "start": i % 13, "position": fmt.Sprintf("第 %d 行", i), "contract": f == 3}
		if i%3 == 1 {
			r["uncertain"] = true
		}
		if i%4 == 1 {
			r["conflict"] = true
		}
		if i%7 == 0 {
			r["group_context"] = true
		}
		if i%23 == 0 {
			r["scope_only"] = true
		}
		if i%17 == 0 {
			r["checkbox_pending"] = true
			r["selection_columns"] = []M{{"row": i, "offset": 12, "column": "状态"}}
		}
		if f != 3 {
			grid := M{"id": "T1", "kind": "ledger", "row": i, "headers": []string{"R1C1=检查项", "R1C2=结果"}, "cells": [][3]int{{2, 0, 6}, {4, 7, 12}}, "through": M{"R1C1": []int{284, 1}, fmt.Sprintf("R%dC2", i): []int{i, 3}}, "merged": []string{"R1C1=分类"}}
			if i == 9 {
				grid["symbols"] = []string{"√表示发生", "○表示不涉及"}
				grid["legend_examples"] = []M{{"cell": "R9C2", "offset": 5}}
			}
			if i == 8 {
				grid["scores"] = []M{{"actual": "3.2", "cap": "4"}}
				grid["percent_columns"] = []int{4}
			}
			if i == 13 {
				grid["headers"] = []string{"另一套表头"}
				r["table_pending"] = true
			}
			r["table"] = grid
		}
		rows = append(rows, r)
	}
	data := M{"evidence": rows, "file_inventory": files, "batch_findings": []M{{"reason": "独立核验"}}, "comparisons": []M{{"different": [][]int{{1, 162}}}}}
	before := pack(data)
	r := synthesisRequest{"审核", data, data}.ledger()
	if len(maps(r.payload["table_defs"])) != 3 || pack(data) != before || pack(r.input) != before || pack(r.payload["comparisons"]) != pack(data["comparisons"]) {
		t.Fatal("changed source, table or comparison links")
	}
	if got := unpackLedger(t, r.payload); pack(got) != pack(rows) {
		t.Fatal("lost original, location, flags, geometry or cell properties")
	}
	if len(pack(r.payload)) >= len(before) {
		t.Fatal("did not reduce payload")
	}
}

func TestLayeredOnlyExpandApprovedFinal(t *testing.T) {
	model := M{"model_id": "deepseek-flash", "base_url": "https://api.deepseek.com", "context_window": 65536, "max_tokens": 32768, "timeout_sec": 180, "max_concurrency": 2, "max_retries": 1}
	before := pack(model)
	request := func(n int) synthesisRequest {
		body := M{"point_id": "p", "file_inventory": []M{{"ref": 1, "contract": false}}, "evidence": []M{{"index": 1, "text": strings.Repeat("原", n), "unit": 1, "file": 1, "batch": 1, "position": "行1", "start": 0, "contract": false}}}
		return synthesisRequest{"按原文审核", body, body}
	}
	for _, tc := range []struct {
		length, want int
		override     M
	}{
		{80, 65536, nil}, {40000, 131072, nil}, {99000, 0, nil},
		{40000, 0, M{"model_id": "some-other-model"}}, {40000, 0, M{"base_url": "https://api.deepseek.com.example.org"}},
		{40000, 0, M{"text_protocol": textStream}}, {40000, 0, M{"context_window": 64000}}, {40000, 200000, M{"context_window": 200000}},
	} {
		m := merge(merge(M{}, model), tc.override)
		r, out, ok := request(tc.length).planFinal(m)
		if ok != (tc.want != 0) || ok && (num(out, "context_window", 0) != tc.want || !r.fits(out)) {
			t.Fatalf("wrong plan for %+v", tc)
		}
		for _, field := range []string{"max_tokens", "timeout_sec", "max_concurrency", "max_retries", "model_id", "base_url"} {
			if out[field] != m[field] {
				t.Fatal("mutated", field)
			}
		}
	}
	if pack(model) != before {
		t.Fatal("configuration changed")
	}
	if layeredReview(M{"review_version": 6, "group_labels": true}) || layeredReview(M{"review_version": 5, "group_labels": true, "layered_synthesis": true}) || !layeredReview(M{"review_version": 6, "group_labels": true, "layered_synthesis": true}) {
		t.Fatal("historical routing")
	}
}

func TestLayeredFactSlotsAndReplay(t *testing.T) {
	in := M{"point_id": "p", "review_id": "x", "section": 2, "review_version": 6, "facts_by_slot": true, "evidence": sectionSlots([]M{{"unit": 75}, {"unit": 98}, {"unit": 109}})}
	good := merge(pick(in, "point_id", "review_id", "section"), M{"checks": M{"1": "U", "2": "C", "3": "R"}, "facts": M{"1": strings.Repeat("甲", 210), "2": strings.Repeat("乙", 211)}})
	r, missing, err := readSection(good, in)
	if err != nil || len(missing) > 0 || len(object(r["facts"])) != 2 || str(object(r["facts"]), "98") != str(object(good["facts"]), "2") {
		t.Fatalf("structured facts %v", err)
	}
	if err = checkSection(unpack(pack(r)), in); err != nil {
		t.Fatal(err)
	}
	for i, patch := range []M{
		{"facts": M{"1": "甲"}}, {"facts": M{"1": "甲", "3": "乙"}}, {"facts": M{"1": "甲", "2": " "}}, {"facts": "伪造概述"},
		{"facts": M{"1": "甲", "2": "乙", "99": "越组"}}, {"checks": M{"1": "U", "2": "C", "3": "X"}}, {"section": 3}, {"review_id": "old"}, {"extra": true},
	} {
		if err := checkSection(merge(merge(M{}, good), patch), in); err == nil {
			t.Fatalf("malformed receipt %d", i)
		}
	}
	delete(in, "facts_by_slot")
	if err := checkSection(merge(merge(M{}, good), M{"facts": strings.Repeat("旧", 301)}), in); err == nil {
		t.Fatal("changed legacy 300 limit")
	}
}

func TestLayeredStepCounters(t *testing.T) {
	s := synthesisSteps{}
	info := M{"total_points": 2, "synthesized_points": 0}
	s.plan("a", 3)
	s.advance("a")
	n := s.project(info)
	if n <= 0 || num(info, "synthesis_steps_done", 0) != 1 || num(info, "synthesis_steps_total", 0) != 4 || strictComplete(info) {
		t.Fatal("section counted as verdict")
	}
	s.plan("b", 7)
	if s.project(info) != n || num(info, "synthesis_steps_total", 0) != 12 {
		t.Fatal("added plan went backwards")
	}
	for i := 0; i < 3; i++ {
		s.advance("a")
	}
	info["synthesized_points"] = 1
	if s.project(info) != 9 {
		t.Fatal("point fraction")
	}
	for i := 0; i < 10; i++ {
		s.advance("b")
	}
	info["synthesized_points"] = 2
	if s.project(info) != 18 || num(info, "synthesis_steps_done", 0) != 12 {
		t.Fatal("step cap")
	}
	meta := M{}
	copyStrictProgress(meta, unpack(pack(info)))
	if num(meta, "synthesis_steps_done", 0) != 12 || num(meta, "synthesis_planned_points", 0) != 2 {
		t.Fatal("counter projection")
	}
	clearSynthesisSteps(info)
	if info["synthesis_steps_done"] != nil || num(info, "synthesized_points", 0) != 2 {
		t.Fatal("stale counters")
	}
}

// Simulated gateway only. A missing source is repaired under new local
// slot numbers. The next run must replay the entire authenticated chain.
func TestLayeredSectionGapAndResume(t *testing.T) {
	calls, finals := atomic.Int32{}, atomic.Int32{}
	seen := map[int]int{}
	var gap int
	set, bs := synthesisFixture(72, 6, func(n int) string { return fmt.Sprintf("服务项%03d，%s。", n, strings.Repeat("甲", 285)) }, false)
	set.layered, set.compact = true, true
	model := M{"context_window": 19000, "max_tokens": 4096, "max_retries": 1, "timeout_sec": 4}
	gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		var envelope struct{ Messages []M }
		if json.NewDecoder(req.Body).Decode(&envelope) != nil || len(envelope.Messages) != 2 {
			t.Error("request")
			return
		}
		raw, prompt := str(envelope.Messages[1], "content"), str(envelope.Messages[0], "content")
		task := unpack(raw)
		reply := pick(task, "point_id", "review_id", "section")
		if utf8.RuneCountInString(raw) > synthesisBudget(model, prompt) || strings.Contains(raw, "禁止将摘要送作证据") {
			t.Error("budget or summary")
		}
		switch str(task, "task") {
		case "strict_synthesis_section":
			n := calls.Add(1)
			rows := maps(task["evidence"])
			if !flag(task, "facts_by_slot") || !strings.Contains(prompt, layeredSectionPrompt) || len(rows) < 1 {
				t.Error("section format")
				return
			}
			if n == 2 && (len(rows) != 1 || num(rows[0], "unit", 0) != gap || num(rows[0], "slot", 0) != 1) {
				t.Error("retried more than the single gap")
			}
			checks := M{}
			facts := M{}
			for i, row := range rows {
				u := num(row, "unit", 0)
				if u < 1 || u > len(set.reviewFacts) || str(row, "text") != set.reviewFacts[u-1].original.text {
					t.Error("foreign original")
					return
				}
				if n == 1 && i == len(rows)-1 {
					gap = u
					continue
				}
				seen[u]++
				key := strconv.Itoa(i + 1)
				checks[key] = "R"
				if i == 0 {
					checks[key] = "K"
					facts[key] = "本项记录有服务依据。"
				}
			}
			reply["checks"] = checks
			reply["facts"] = facts
		case "strict_synthesis":
			finals.Add(1)
			e := maps(task["evidence"])
			if len(e) == 0 {
				e = unpackLedger(t, task)
			}
			parts := maps(task["section_findings"])
			if len(parts) < 3 || len(seen) != 72 || !strings.Contains(prompt, layeredFinalPrompt) {
				t.Errorf("incomplete section input %d parts, %d sources", len(parts), len(seen))
			}
			for _, f := range parts {
				for key := range object(f["facts"]) {
					match := false
					for _, row := range e {
						if strconv.Itoa(num(row, "unit", 0)) == key {
							match = true
						}
					}
					if !match {
						t.Error("final omitted nominated evidence")
					}
				}
			}
			merge(reply, M{"verdict": "doubt", "reason": "存在待核记录", "reason_detail": "对照原片后存在分歧", "suggestion": "复核明细", "citations": []int{1}})
		default:
			t.Error("unknown task")
		}
		_ = json.NewEncoder(w).Encode(M{"choices": []M{{"message": M{"content": pack(reply)}}}})
	}))
	defer gw.Close()
	model["url"] = gw.URL
	progress := sectionProgress{cache: M{}}
	planned, saved, reused := 0, 0, 0
	progress.plan = func(n int) bool { planned = n; return true }
	progress.save = func(k string, r M) bool { progress.cache[k] = unpack(pack(r)); saved++; return true }
	progress.reused = func() bool { reused++; return true }
	for i := 0; i < 2; i++ {
		row := (&Server{}).strictSynthesis(context.Background(), "x", M{"id": "p"}, set, model, bs, nil, nil, progress)
		if str(row, "verdict") != "doubt" || num(row, "synthesis_protocol", 0) != 3 || num(row, "synthesis_sections_done", 0) != planned || planned < 2 || int(calls.Load()) != planned+1 || saved != planned || reused != i*planned || int(finals.Load()) != i+1 {
			t.Fatalf("result %s %s %s plan=%d saved=%d calls=%d reused=%d", str(row, "verdict"), str(row, "diagnostic_code"), str(row, "reason"), planned, saved, calls.Load(), reused)
		}
		row["strict_digest"] = strictDigest(bs, row)
		if !reusableSynthesis(true, bs, unpack(pack(row))) {
			t.Fatal("valid result not reusable")
		}
		row["synthesis_units"] = 1
		if reusableSynthesis(true, bs, row) {
			t.Fatal("modified result reused")
		}
	}
	for u := 1; u <= 72; u++ {
		if seen[u] != 1 {
			t.Fatal("source coverage", u, seen[u])
		}
	}
}

func TestLayeredRejectsImpossibleBeforeCalls(t *testing.T) {
	set, bs := synthesisFixture(60, 6, func(n int) string { return fmt.Sprintf("☐ 记录%d %s", n, strings.Repeat("甲", 330)) }, false)
	set.layered, set.compact = true, true
	planned := false
	progress := sectionProgress{plan: func(_ int) bool { planned = true; return false }}
	model := M{"context_window": 11000, "max_tokens": 2048, "max_retries": 0}
	row := (&Server{}).strictSynthesis(context.Background(), "x", M{"id": "p"}, set, model, bs, nil, nil, progress)
	if planned || pointFinished(row) || str(row, "diagnostic_code") != "section_final_too_large" {
		t.Fatal("doomed sections requested", str(row, "diagnostic_code"))
	}
	bs[0]["first"] = 1
	if row = (&Server{}).strictSynthesis(context.Background(), "x", M{"id": "p"}, set, model, bs, nil, nil, progress); str(row, "diagnostic_code") != "layered_evidence_incomplete" || pointFinished(row) {
		t.Fatal("missing unit accepted")
	}
}

// A direct final can use ordinary objects or the ledger. The same originals
// and same answer must pass the same citation and cross-batch guards.
func TestLayeredDirectGuards(t *testing.T) {
	for _, packed := range []bool{false, true} {
		for _, scenario := range []string{"complete", "one-sided", "not-applicable", "bad-quote", "wrong-id", "pending", "contradiction"} {
			t.Run(fmt.Sprintf("ledger=%t/%s", packed, scenario), func(t *testing.T) {
				set := evidenceSet{layered: true, compact: true}
				var batches []M
				for i := 0; i < 8; i++ {
					f := factPassage(fmt.Sprintf("文件%d", i/4), fmt.Sprintf("2026年%d月巡检两次。", i+1), false)
					f.seg["id"] = strconv.Itoa(i + 1)
					f.seg["locator_label"] = fmt.Sprintf("台账第%d行", i+1)
					if i%4 == 0 {
						set.files = append(set.files, f.file)
						batches = append(batches, M{"point_id": "p", "batch": i/4 + 1, "first": i, "marks": "SSSS", "citations": []M{{"index": 1}}, "reason": "核实巡检次数"})
					}
					set.reviewFacts = append(set.reviewFacts, reviewFact{offset: i, original: f})
				}
				set.index = buildEvidenceIndex(set, nil)
				for i, u := range set.index.units {
					u.payload["table"] = M{"kind": "checklist", "id": "T1", "headers": []string{strings.Repeat("核可见原件", 450)}, "row": i%4 + 1, "cells": [][3]int{{1, 0, 12}}}
					if scenario == "pending" {
						u.payload["table_pending"] = true
					}
				}
				var calls atomic.Int32
				gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					calls.Add(1)
					var envelope struct{ Messages []M }
					if json.NewDecoder(r.Body).Decode(&envelope) != nil || len(envelope.Messages) != 2 {
						t.Error("missing messages")
						return
					}
					task := unpack(str(envelope.Messages[1], "content"))
					if str(task, "task") != "strict_synthesis" || num(task, "synthesis_protocol", 0) != 3 || len(task["evidence"].([]any)) != 8 || (task["table_defs"] != nil) != packed || num(task, "omitted_related", -1) != 0 {
						t.Error("wrong wire or scope")
						return
					}
					reply := pick(task, "review_id", "point_id")
					merge(reply, M{"verdict": "pass", "reason": "逐批核对。", "reason_detail": "两组原文均有检查记录。", "suggestion": "核实明细。", "citations": []int{1, 5}})
					switch scenario {
					case "one-sided":
						reply["citations"] = []int{1}
					case "not-applicable":
						reply["verdict"] = "not_applicable"
						reply["citations"] = []int{1}
					case "bad-quote":
						reply["citations"] = []M{{"index": 1, "quote": "原文不存在的句子"}}
					case "wrong-id":
						reply["review_id"] = "foreign"
					case "contradiction":
						reply["verdict"] = "fail"
						reply["citations"] = []int{1, 2}
					}
					_ = json.NewEncoder(w).Encode(M{"choices": []M{{"message": M{"content": pack(reply)}}}})
				}))
				defer gw.Close()
				model := M{"url": gw.URL, "context_window": 65536, "max_tokens": 2048, "max_retries": 0, "timeout_sec": 5}
				if packed {
					model["context_window"] = 14000
				}
				point := M{"id": "p", "category": "contradiction"}
				row := (&Server{}).strictSynthesis(context.Background(), "test", point, set, model, batches, nil, nil)
				if calls.Load() != 1 || num(row, "synthesis_units", 0) != 8 || num(row, "synthesis_direct_units", 0) != 8 {
					t.Fatalf("unexpected synthesis: calls=%d code=%s", calls.Load(), str(row, "diagnostic_code"))
				}
				verdict, code := str(row, "verdict"), str(row, "diagnostic_code")
				switch scenario {
				case "complete":
					if verdict != "pass" || len(maps(row["citations"])) != 2 || flag(row, "synthesis_review_required") {
						t.Fatalf("grounded finding %s/%s", verdict, code)
					}
				case "one-sided", "not-applicable", "pending":
					if verdict != "doubt" || code != "unresolved_group_evidence" || !flag(row, "synthesis_review_required") || !requiresGroupReview(M{"review_version": 6, "results": []M{row}}) {
						t.Fatalf("unsupported verdict %s/%s", verdict, code)
					}
				case "contradiction":
					if verdict != "doubt" || code != "insufficient_cross_evidence" {
						t.Fatalf("one file passed for two: %s/%s", verdict, code)
					}
				default:
					expected := map[string]string{"bad-quote": "quote_mismatch", "wrong-id": "synthesis_id_mismatch"}[scenario]
					if pointFinished(row) || code != expected || str(row, "synthesis_section_error") != "layered_final_invalid" {
						t.Fatalf("wrong diagnostic %s/%s", code, str(row, "synthesis_section_error"))
					}
					local := combineRuleFinding(row, M{"verdict": "fail", "diagnostic_code": "date_order", "reason": "时间顺序不一致"})
					if pointFinished(local) || !flag(local, "synthesis_incomplete") || str(local, "diagnostic_code") != "date_order" || str(local, "synthesis_section_error") != expected {
						t.Error("lost local or technical finding")
					}
				}
			})
		}
	}
}

// Scope can explain a comparison in a section. It must never prove
// performance, count as a contract clause or stand in for a second file.
func TestLayeredScopeAndActualEvidence(t *testing.T) {
	section := M{"point_id": "p", "review_id": "x", "section": 1, "review_version": 6, "facts_by_slot": true,
		"evidence": sectionSlots([]M{{"unit": 1, "scope_only": true}, {"unit": 2}})}
	reply := merge(pick(section, "point_id", "review_id", "section"), M{"checks": M{"1": "C", "2": "R"}, "facts": M{"1": "范围线索不符"}})
	if _, _, err := readSection(reply, section); err == nil {
		t.Fatal("scope alone nominated for a mixed section")
	}
	object(reply["checks"])["2"] = "K"
	object(reply["facts"])["2"] = "实际记录"
	if _, _, err := readSection(reply, section); err != nil {
		t.Fatal(err)
	}
	evidence := []M{{"index": 1, "scope_only": true, "conflict": true}, {"index": 2}, {"index": 3, "contract": true}}
	input := M{"synthesis_protocol": 3, "section_findings": []M{{"citation_indices": []int{1, 2}}, {"citation_indices": []int{3}}}, "evidence": evidence}
	sources := []passage{factPassage("范围", "服务范围A", false), factPassage("记录", "服务A已执行", false), factPassage("合同", "服务A须执行", true)}
	for i := range sources {
		sources[i].layered = true
	}
	p := M{"id": "p", "category": "contradiction"}
	answer := M{"point_id": "p", "verdict": "pass", "reason": "逐项检查", "reason_detail": "同一对象，对照项只有服务范围", "conflict_resolution": "范围不表示执行次数。", "citations": []any{1.0, 2.0, 3.0}}
	if err := strictSynthesisCitations(answer, input); err != nil {
		t.Fatal(err)
	}
	row := checkedFinding(p, sources, true, answer, nil, evidence)
	if str(checkSectionSupport(p, row, answer, input), "verdict") != "pass" {
		t.Fatal("valid comparison rejected")
	}
	answer["citations"] = []any{1.0, 3.0}
	if strictSynthesisCitations(answer, input) == nil || str(checkSectionSupport(p, row, answer, input), "verdict") != "doubt" {
		t.Fatal("scope supplied a missing delivery")
	}
	answer["citations"] = []any{1.0, 2.0, 3.0}
	answer["verdict"] = "fail"
	answer["suggestion"] = "核对原件"
	if got := checkedFinding(p, sources, false, answer, nil, evidence); str(got, "diagnostic_code") != "insufficient_cross_evidence" {
		t.Fatal("scope supplied second document")
	}
	answer["verdict"] = "pass"
	evidence[2]["scope_only"] = true
	if got := checkedFinding(p, sources, true, answer, nil, evidence); str(got, "diagnostic_code") != "contract_basis_unsubstantiated" {
		t.Fatal("scope supplied contract")
	}
	for _, verdict := range []string{"missing", "not_applicable"} {
		answer["verdict"] = verdict
		if got := checkedFinding(M{"id": "p"}, sources, true, answer, nil, evidence); str(got, "diagnostic_code") != "contract_basis_unsubstantiated" {
			t.Fatalf("scope supplied contract for %s", verdict)
		}
		if verdict == "missing" {
			if got := checkedFinding(p, sources, false, answer, nil, evidence); str(got, "diagnostic_code") != "insufficient_cross_evidence" {
				t.Fatal("scope supplied second delivery for missing")
			}
		}
	}
	answer["verdict"] = "pass"
	delete(input, "synthesis_protocol")
	if strictSynthesisCitations(answer, input) == nil {
		t.Fatal("legacy changed")
	}
}

func TestLayeredMissingSourcesPreserveLocalDetail(t *testing.T) {
	set, batches := synthesisFixture(6, 3, func(n int) string { return fmt.Sprintf("记录%d", n) }, false)
	set.layered, set.compact = true, true
	for _, code := range []string{"layered_evidence_incomplete", "missing_citation"} {
		if code == "layered_evidence_incomplete" {
			batches[0]["first"] = 1
		} else {
			batches[0]["first"] = 0
			set.contracts, set.files = set.files, nil
			for i := range set.reviewFacts {
				set.reviewFacts[i].original.contract = true
			}
		}
		row := (&Server{}).strictSynthesis(context.Background(), "x", M{"id": "p"}, set, M{}, batches, nil, nil)
		local := combineRuleFinding(row, M{"verdict": "fail", "diagnostic_code": "date_order", "reason": "时间错误", "reason_detail": "原始的日期说明"})
		if num(local, "synthesis_protocol", 0) != 3 || str(local, "synthesis_section_error") != code || !strings.Contains(str(local, "reason_detail"), "原始的日期说明") || pointFinished(local) {
			t.Fatalf("lost technical or local diagnosis %s", code)
		}
	}
}
