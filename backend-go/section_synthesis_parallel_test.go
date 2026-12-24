package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func sectionParallelFixture(count int) (evidenceSet, M, []M) {
	rows := make([]M, 0, count)
	src := factPassage("合成记录", strings.Repeat("项", 560), false)
	set := evidenceSet{files: []M{src.file}}
	p := M{"id": "p-par"}
	for i := 1; i <= count; i++ {
		rows = append(rows, M{"unit": i, "group": (i + 1) / 2, "text": src.text, "file": 1, "batch": 1, "contract": false})
		set.reviewFacts = append(set.reviewFacts, reviewFact{original: src, offset: i - 1})
	}
	return set, p, rows
}

func TestSectionSynthesisParallel(t *testing.T) {
	t.Run("order_preservation_and_serialized_saves", func(t *testing.T) {
		set, p, rows := sectionParallelFixture(42)
		ctx := withAuditModelState(context.Background())
		var inFlight, peak, saveInFlight, savePeak, finalCalls atomic.Int32
		var seenOrder []int
		var finalInput M
		var mu sync.Mutex

		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var req struct{ Messages []M }
			if json.NewDecoder(r.Body).Decode(&req) != nil || len(req.Messages) != 2 {
				t.Error("bad messages")
				return
			}
			task := unpack(str(req.Messages[1], "content"))
			reply := pick(task, "point_id", "review_id", "section")
			evidence := maps(task["evidence"])
			if str(task, "task") == "strict_synthesis_section" {
				cur := inFlight.Add(1)
				for {
					prev := peak.Load()
					if cur <= prev || peak.CompareAndSwap(prev, cur) {
						break
					}
				}
				defer inFlight.Add(-1)
				sec := num(task, "section", 0)
				// Invert latency so later sections finish before earlier ones.
				delay := time.Duration(max(1, 7-sec)) * 12 * time.Millisecond
				select {
				case <-time.After(delay):
				case <-r.Context().Done():
					return
				}
				units := make([]int, len(evidence))
				for i, row := range evidence {
					units[i] = num(row, "unit", 0)
				}
				keyUnits := units[:1]
				conflictUnits := []int{}
				uncertainUnits := []int{}
				if sec == 2 && len(units) > 1 {
					conflictUnits = units[1:2]
				}
				if sec == 4 && len(units) > 1 {
					uncertainUnits = units[1:2]
				}
				merge(reply, M{
					"checked_units":   units,
					"facts":           fmt.Sprintf("第%d段事实", sec),
					"key_units":       keyUnits,
					"conflict_units":  conflictUnits,
					"uncertain_units": uncertainUnits,
				})
			} else {
				finalCalls.Add(1)
				mu.Lock()
				finalInput = task
				mu.Unlock()
				var refs []int
				for _, sf := range maps(task["section_findings"]) {
					seenOrder = append(seenOrder, num(sf, "section", 0))
					if indices, ok := sf["citation_indices"].([]any); ok && len(indices) > 0 {
						refs = append(refs, num(M{"n": indices[0]}, "n", 0))
					}
				}
				merge(reply, M{
					"verdict":                "doubt",
					"reason":                 "跨段核对完成",
					"reason_detail":          "各段已按序汇总核对。",
					"suggestion":             "人工复核冲突项。",
					"uncertainty_resolution": "已记录疑点。",
					"citations":              refs,
				})
			}
			_ = json.NewEncoder(w).Encode(M{"choices": []M{{"message": M{"content": pack(reply)}}}})
		}))
		defer server.Close()

		model := M{"context_window": 11000, "max_tokens": 2048, "url": server.URL, "max_retries": 0, "max_concurrency": 3}
		cache := M{}
		progress := sectionProgress{
			cache: cache,
			save: func(k string, rec M) bool {
				cur := saveInFlight.Add(1)
				for {
					prev := savePeak.Load()
					if cur <= prev || savePeak.CompareAndSwap(prev, cur) {
						break
					}
				}
				defer saveInFlight.Add(-1)
				time.Sleep(2 * time.Millisecond)
				cache[k] = rec
				return true
			},
		}
		input := M{"task": "strict_synthesis", "point_id": str(p, "id"), "point": p, "file_inventory": []M{{"ref": 1}}}
		fresh := maps(unpack(pack(M{"rows": rows}))["rows"])
		out := (&Server{}).sectionSynthesis(ctx, "owner", p, set, model, []M{{"first": 0, "reason": "核对记录。"}}, strictSynthesisPrompt+groupSynthesisPrompt, input, fresh, nil, progress)

		if !pointFinished(out) || finalCalls.Load() != 1 {
			t.Fatalf("parallel synthesis did not finish cleanly: verdict=%v diag=%v finals=%d", out["verdict"], out["diagnostic_code"], finalCalls.Load())
		}
		if peak.Load() < 2 || peak.Load() > 3 {
			t.Fatalf("expected bounded parallel execution in [2,3], got peak=%d", peak.Load())
		}
		if savePeak.Load() != 1 {
			t.Fatalf("progress.save ran concurrently: peak=%d", savePeak.Load())
		}
		sections := num(out, "synthesis_sections", 0)
		if sections < 4 || num(out, "synthesis_sections_done", 0) != sections {
			t.Fatalf("unexpected section counts: sections=%d done=%v", sections, out["synthesis_sections_done"])
		}
		if len(seenOrder) != sections {
			t.Fatalf("section_findings count=%d want=%d", len(seenOrder), sections)
		}
		for i, sec := range seenOrder {
			if sec != i+1 {
				t.Fatalf("section_findings out of order: got %v", seenOrder)
			}
		}
		var sawConflict, sawUncertain bool
		for _, ev := range maps(finalInput["evidence"]) {
			sawConflict = sawConflict || flag(ev, "conflict")
			sawUncertain = sawUncertain || flag(ev, "uncertain")
		}
		if !sawConflict || !sawUncertain {
			t.Fatalf("lost conflict/uncertain flags in parallel merge: conflict=%v uncertain=%v", sawConflict, sawUncertain)
		}
	})

	t.Run("streaming_forces_serial", func(t *testing.T) {
		set, p, rows := sectionParallelFixture(36)
		ctx := withAuditModelState(context.Background())
		var inFlight, peak atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var req struct{ Messages []M }
			if json.NewDecoder(r.Body).Decode(&req) != nil {
				t.Error("bad request")
				return
			}
			task := unpack(str(req.Messages[1], "content"))
			reply := pick(task, "point_id", "review_id", "section")
			if str(task, "task") == "strict_synthesis_section" {
				cur := inFlight.Add(1)
				for {
					prev := peak.Load()
					if cur <= prev || peak.CompareAndSwap(prev, cur) {
						break
					}
				}
				defer inFlight.Add(-1)
				time.Sleep(10 * time.Millisecond)
				var units []int
				for _, row := range maps(task["evidence"]) {
					units = append(units, num(row, "unit", 0))
				}
				merge(reply, M{"checked_units": units, "facts": "流式分段", "key_units": units[:1], "conflict_units": []int{}, "uncertain_units": []int{}})
			} else {
				merge(reply, M{"verdict": "doubt", "reason": "待核", "reason_detail": "核对流式。", "suggestion": "复核。", "citations": []int{1}})
			}
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte(sseContent(pack(reply)) + sseLine(M{}, "stop") + sseDone))
		}))
		defer server.Close()
		model := M{"context_window": 11000, "max_tokens": 2048, "url": server.URL, "max_retries": 0, "max_concurrency": 4, "text_protocol": textStream}
		input := M{"task": "strict_synthesis", "point_id": str(p, "id"), "point": p, "file_inventory": []M{{"ref": 1}}}
		fresh := maps(unpack(pack(M{"rows": rows}))["rows"])
		out := (&Server{}).sectionSynthesis(ctx, "owner", p, set, model, []M{{"first": 0, "reason": "核对。"}}, strictSynthesisPrompt+groupSynthesisPrompt, input, fresh, nil, sectionProgress{})
		if !pointFinished(out) || peak.Load() != 1 {
			t.Fatalf("streaming must remain serial: finished=%v peak=%d", pointFinished(out), peak.Load())
		}
	})

	t.Run("error_cancellation_stops_siblings", func(t *testing.T) {
		set, p, rows := sectionParallelFixture(48)
		ctx := withAuditModelState(context.Background())
		var started, cancelled, finalCalls atomic.Int32
		siblingInFlight := make(chan struct{})
		siblingCancelled := make(chan struct{}, 8)
		var markInFlight sync.Once
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var req struct{ Messages []M }
			if json.NewDecoder(r.Body).Decode(&req) != nil {
				return
			}
			task := unpack(str(req.Messages[1], "content"))
			if str(task, "task") != "strict_synthesis_section" {
				finalCalls.Add(1)
				return
			}
			started.Add(1)
			sec := num(task, "section", 0)
			if sec == 2 {
				select {
				case <-siblingInFlight:
				case <-r.Context().Done():
					return
				case <-time.After(500 * time.Millisecond):
				}
				w.WriteHeader(http.StatusPaymentRequired)
				return
			}
			markInFlight.Do(func() { close(siblingInFlight) })
			select {
			case <-r.Context().Done():
				cancelled.Add(1)
				siblingCancelled <- struct{}{}
			case <-time.After(2 * time.Second):
			}
		}))
		defer server.Close()
		model := M{"context_window": 11000, "max_tokens": 2048, "url": server.URL, "max_retries": 0, "max_concurrency": 3}
		input := M{"task": "strict_synthesis", "point_id": str(p, "id"), "point": p, "file_inventory": []M{{"ref": 1}}}
		fresh := maps(unpack(pack(M{"rows": rows}))["rows"])
		begin := time.Now()
		out := (&Server{}).sectionSynthesis(ctx, "owner", p, set, model, []M{{"first": 0, "reason": "核对。"}}, strictSynthesisPrompt+groupSynthesisPrompt, input, fresh, nil, sectionProgress{})
		elapsed := time.Since(begin)
		if pointFinished(out) || finalCalls.Load() != 0 {
			t.Fatalf("failed section synthesis must not proceed to final: verdict=%v finals=%d", out["verdict"], finalCalls.Load())
		}
		if elapsed > time.Second {
			t.Fatalf("sibling sections were not cancelled promptly: elapsed=%v", elapsed)
		}
		if started.Load() > 3 {
			t.Fatalf("dispatched extra sections after 402 stop: started=%d", started.Load())
		}
		// Wait for the server handler goroutine to observe the client-side
		// TCP/context cancellation while the server is still open.
		select {
		case <-siblingCancelled:
		case <-time.After(500 * time.Millisecond):
		}
		if cancelled.Load() == 0 {
			t.Fatalf("expected in-flight sibling request to be cancelled (started=%d)", started.Load())
		}
	})

	t.Run("validation_error_cancels_siblings_and_preserves_code", func(t *testing.T) {
		set, p, rows := sectionParallelFixture(48)
		ctx := withAuditModelState(context.Background())
		var started, cancelled, finalCalls atomic.Int32
		siblingInFlight := make(chan struct{})
		siblingCancelled := make(chan struct{}, 8)
		var markInFlight sync.Once
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var req struct{ Messages []M }
			if json.NewDecoder(r.Body).Decode(&req) != nil {
				return
			}
			task := unpack(str(req.Messages[1], "content"))
			if str(task, "task") != "strict_synthesis_section" {
				finalCalls.Add(1)
				return
			}
			started.Add(1)
			sec := num(task, "section", 0)
			if sec == 2 {
				select {
				case <-siblingInFlight:
				case <-r.Context().Done():
					return
				case <-time.After(500 * time.Millisecond):
				}
				reply := pick(task, "point_id", "review_id", "section")
				merge(reply, M{
					"checked_units":   []int{999999},
					"facts":           "越界原片",
					"key_units":       []int{999999},
					"conflict_units":  []int{},
					"uncertain_units": []int{},
				})
				_ = json.NewEncoder(w).Encode(M{"choices": []M{{"message": M{"content": pack(reply)}}}})
				return
			}
			markInFlight.Do(func() { close(siblingInFlight) })
			select {
			case <-r.Context().Done():
				cancelled.Add(1)
				siblingCancelled <- struct{}{}
			case <-time.After(2 * time.Second):
			}
		}))
		defer server.Close()
		model := M{"context_window": 11000, "max_tokens": 2048, "url": server.URL, "max_retries": 0, "max_concurrency": 3}
		input := M{"task": "strict_synthesis", "point_id": str(p, "id"), "point": p, "file_inventory": []M{{"ref": 1}}}
		fresh := maps(unpack(pack(M{"rows": rows}))["rows"])
		begin := time.Now()
		out := (&Server{}).sectionSynthesis(ctx, "owner", p, set, model, []M{{"first": 0, "reason": "核对。"}}, strictSynthesisPrompt+groupSynthesisPrompt, input, fresh, nil, sectionProgress{})
		elapsed := time.Since(begin)
		if pointFinished(out) || finalCalls.Load() != 0 {
			t.Fatalf("invalid section must not proceed to final: verdict=%v finals=%d", out["verdict"], finalCalls.Load())
		}
		if str(out, "synthesis_section_error") != "section_unit_range" {
			t.Fatalf("expected preserved section_unit_range error, got %q", str(out, "synthesis_section_error"))
		}
		if elapsed > time.Second {
			t.Fatalf("siblings were not cancelled promptly on validation error: elapsed=%v", elapsed)
		}
		select {
		case <-siblingCancelled:
		case <-time.After(500 * time.Millisecond):
		}
		if cancelled.Load() == 0 {
			t.Fatalf("expected in-flight sibling request to be cancelled on validation error (started=%d)", started.Load())
		}
	})

	t.Run("indexed_sections_preserve_repair_and_prefix_stop_order", func(t *testing.T) {
		for _, tc := range []struct {
			name         string
			retries      int
			wantFinished bool
			wantErr      string
			wantDone     int
			wantSeq      []int
		}{
			{name: "repair_order", retries: 1, wantFinished: true, wantSeq: []int{1, 2, 2, 3}},
			{name: "gap_prefix_stop", retries: 0, wantFinished: false, wantErr: "section_units_missing", wantDone: 1, wantSeq: []int{1, 2}},
			{name: "range_prefix_stop", retries: 0, wantFinished: false, wantErr: "section_unit_range", wantDone: 0, wantSeq: []int{1}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				set, p, rows := sectionParallelFixture(36)
				set.index = &evidenceIndex{}
				set.compact = true
				set.layered = true
				ctx := withAuditModelState(context.Background())
				var seqMu sync.Mutex
				var seenSections []int
				var finalCalls atomic.Int32
				cache := M{}
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					var req struct{ Messages []M }
					if json.NewDecoder(r.Body).Decode(&req) != nil {
						return
					}
					task := unpack(str(req.Messages[1], "content"))
					reply := pick(task, "point_id", "review_id", "section")
					if str(task, "task") == "strict_synthesis_section" {
						sec := num(task, "section", 0)
						seqMu.Lock()
						seenSections = append(seenSections, sec)
						attempt := len(seenSections)
						seqMu.Unlock()
						ev := maps(task["evidence"])
						checks := M{}
						facts := M{}
						for idx, row := range ev {
							slot := fmt.Sprintf("%d", idx+1)
							if idx == 0 {
								checks[slot] = "K"
								facts[slot] = fmt.Sprintf("原片%d事实。", num(row, "unit", 0))
							} else {
								checks[slot] = "R"
							}
						}
						if tc.name == "repair_order" && sec == 2 && attempt == 2 {
							delete(checks, fmt.Sprintf("%d", len(ev)))
						}
						if tc.name == "gap_prefix_stop" && sec == 2 && attempt == 2 {
							delete(checks, fmt.Sprintf("%d", len(ev)))
						}
						if tc.name == "range_prefix_stop" && sec == 1 {
							reply = pick(task, "point_id", "review_id", "section")
							merge(reply, M{
								"checked_units":   []int{999999},
								"facts":           "越界原片",
								"key_units":       []int{999999},
								"conflict_units":  []int{},
								"uncertain_units": []int{},
							})
							_ = json.NewEncoder(w).Encode(M{"choices": []M{{"message": M{"content": pack(reply)}}}})
							return
						}
						merge(reply, M{"checks": checks, "facts": facts})
					} else {
						finalCalls.Add(1)
						var refs []int
						for _, sf := range maps(task["section_findings"]) {
							if indices, ok := sf["citation_indices"].([]any); ok && len(indices) > 0 {
								refs = append(refs, num(M{"n": indices[0]}, "n", 0))
							}
						}
						merge(reply, M{
							"verdict":                "doubt",
							"reason":                 "分段核对完成",
							"reason_detail":          "各段已按序核对。",
							"suggestion":             "人工复核。",
							"uncertainty_resolution": "已记录。",
							"citations":              refs,
						})
					}
					_ = json.NewEncoder(w).Encode(M{"choices": []M{{"message": M{"content": pack(reply)}}}})
				}))
				defer server.Close()
				model := M{"context_window": 16384, "max_tokens": 2048, "url": server.URL, "max_retries": tc.retries, "max_concurrency": 2}
				progress := sectionProgress{
					cache: cache,
					save: func(k string, rec M) bool {
						cache[k] = rec
						return true
					},
				}
				input := M{"task": "strict_synthesis", "point_id": str(p, "id"), "point": p, "file_inventory": []M{{"ref": 1, "contract": false}}}
				fresh := maps(unpack(pack(M{"rows": rows}))["rows"])
				for idx, row := range fresh {
					row["start"] = idx * 10
					row["position"] = fmt.Sprintf("第%d段", idx+1)
				}
				out := (&Server{}).sectionSynthesis(ctx, "owner", p, set, model, []M{{"first": 0, "reason": "核对。"}}, strictSynthesisPrompt+groupSynthesisPrompt, input, fresh, nil, progress)
				if pointFinished(out) != tc.wantFinished {
					t.Fatalf("finished=%v want=%v diag=%v err=%v", pointFinished(out), tc.wantFinished, out["diagnostic_code"], out["synthesis_section_error"])
				}
				if !tc.wantFinished {
					if str(out, "synthesis_section_error") != tc.wantErr {
						t.Fatalf("synthesis_section_error=%q want=%q", str(out, "synthesis_section_error"), tc.wantErr)
					}
					if num(out, "synthesis_sections_done", -1) != tc.wantDone {
						t.Fatalf("synthesis_sections_done=%d want=%d", num(out, "synthesis_sections_done", -1), tc.wantDone)
					}
					if len(cache) != tc.wantDone {
						t.Fatalf("persisted cache entries=%d want=%d", len(cache), tc.wantDone)
					}
					if finalCalls.Load() != 0 {
						t.Fatalf("unexpected final synthesis call on failed section")
					}
				}
				if len(seenSections) < len(tc.wantSeq) {
					t.Fatalf("seenSections=%v shorter than want prefix %v", seenSections, tc.wantSeq)
				}
				for i, want := range tc.wantSeq {
					if seenSections[i] != want {
						t.Fatalf("seenSections=%v want prefix %v", seenSections, tc.wantSeq)
					}
				}
				if !tc.wantFinished && len(seenSections) != len(tc.wantSeq) {
					t.Fatalf("dispatched extra sections after failure: got=%v want=%v", seenSections, tc.wantSeq)
				}
				if tc.name == "gap_prefix_stop" {
					// Resume must reuse section 1 from cache and start at section 2.
					beforeCount := len(seenSections)
					input2 := M{"task": "strict_synthesis", "point_id": str(p, "id"), "point": p, "file_inventory": []M{{"ref": 1, "contract": false}}}
					fresh2 := maps(unpack(pack(M{"rows": rows}))["rows"])
					for idx, row := range fresh2 {
						row["start"] = idx * 10
						row["position"] = fmt.Sprintf("第%d段", idx+1)
					}
					out2 := (&Server{}).sectionSynthesis(ctx, "owner", p, set, model, []M{{"first": 0, "reason": "核对。"}}, strictSynthesisPrompt+groupSynthesisPrompt, input2, fresh2, nil, progress)
					if !pointFinished(out2) {
						t.Fatalf("resume did not finish: diag=%v err=%v", out2["diagnostic_code"], out2["synthesis_section_error"])
					}
					resumed := seenSections[beforeCount:]
					if len(resumed) == 0 || resumed[0] != 2 {
						t.Fatalf("resume did not reuse section 1 and start at section 2: resumed=%v", resumed)
					}
					for i, sec := range resumed {
						if sec != i+2 {
							t.Fatalf("resume sections out of order: %v", resumed)
						}
					}
				}
			})
		}
	})

	t.Run("dense_contract_s_units_flow_through_sections_while_cu_stay_direct", func(t *testing.T) {
		buildDense := func(allConflict bool) (evidenceSet, M, []M, []M) {
			deliv := factPassage("交付记录.docx", "2026年运维交付记录已完成并签认。", false)
			set := evidenceSet{
				files:   []M{deliv.file},
				index:   &evidenceIndex{},
				compact: true,
				layered: true,
			}
			rows := []M{}
			cites := []M{}
			// 4 short delivery units
			for i := 1; i <= 4; i++ {
				src := factPassage("交付记录.docx", fmt.Sprintf("2026年第%d月机房巡检记录正常完成。", i), false)
				src.file = deliv.file
				set.reviewFacts = append(set.reviewFacts, reviewFact{original: src, offset: len(set.reviewFacts)})
				rows = append(rows, M{
					"unit": i, "group": i, "file": 1, "batch": 1, "start": 0,
					"position": fmt.Sprintf("第%d段", i), "contract": false, "text": src.text,
				})
				cites = append(cites, M{"index": i, "class": "S"})
			}
			// 66 dense contract pages (~700 runes each => ~46k runes > 32k context)
			filler := strings.Repeat("乙方应严格落实信息安全与运维服务规范并留存完整可追溯台账。", 24)
			contractFile := factPassage("66页服务合同.pdf", "合同封面", true).file
			set.contracts = []M{contractFile}
			for page := 1; page <= 66; page++ {
				unit := 4 + page
				txt := fmt.Sprintf("第%d条 合同条款第%d页：%s", page, page, filler)
				if page == 5 {
					txt = fmt.Sprintf("第5条 除外条款：第三方测试环境不适用。%s", filler)
				}
				if page == 60 {
					txt = fmt.Sprintf("第60条 演练回执要求ZX91：须提供蓝色签章回执ZX91。%s", filler)
				}
				src := factPassage("66页服务合同.pdf", txt, true)
				src.file = contractFile
				set.reviewFacts = append(set.reviewFacts, reviewFact{original: src, offset: len(set.reviewFacts)})
				row := M{
					"unit": unit, "group": unit, "file": 2, "batch": 2, "start": 0,
					"position": fmt.Sprintf("第%d页", page), "contract": true, "text": txt,
				}
				cls := "S"
				if allConflict || page == 60 {
					row["conflict"] = true
					cls = "C"
				}
				rows = append(rows, row)
				cites = append(cites, M{"index": unit, "class": cls})
			}
			set.ledger = &contractLedger{ExceptionUnits: []int{4 + 5}}
			p := M{"id": "pt-dense", "requires_contract_basis": true}
			batches := []M{{"first": 0, "reason": "核对交付与合同。", "citations": cites}}
			return set, p, rows, batches
		}

		// Case 1: Dense S-marked contract + 1 C (page 60) + 1 exception (page 5) finishes cleanly.
		set, p, rows, batches := buildDense(false)
		seenInSections := map[int]bool{}
		seenInFinal := map[int]bool{}
		var finalCalls atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var req struct{ Messages []M }
			if json.NewDecoder(r.Body).Decode(&req) != nil {
				return
			}
			task := unpack(str(req.Messages[1], "content"))
			reply := pick(task, "point_id", "review_id", "section")
			if str(task, "task") == "strict_synthesis_section" {
				ev := maps(task["evidence"])
				checks := M{}
				facts := M{}
				picked := false
				for idx, row := range ev {
					u := num(row, "unit", 0)
					seenInSections[u] = true
					slot := fmt.Sprintf("%d", idx+1)
					if flag(row, "conflict") {
						checks[slot] = "C"
						facts[slot] = fmt.Sprintf("原片%d冲突。", u)
						picked = true
					} else if !picked {
						checks[slot] = "K"
						facts[slot] = fmt.Sprintf("原片%d关键依据。", u)
						picked = true
					} else {
						checks[slot] = "R"
					}
				}
				merge(reply, M{"checks": checks, "facts": facts})
			} else {
				finalCalls.Add(1)
				evRows := extractEvidenceRowsFromInput(task)
				var cites []int
				for _, row := range evRows {
					seenInFinal[num(row, "unit", 0)] = true
					if idx := num(row, "index", 0); idx > 0 {
						cites = append(cites, idx)
					}
				}
				merge(reply, M{
					"verdict":             "doubt",
					"reason":              "需核实第60页ZX91回执与除外条款。",
					"reason_detail":       "已对照全部66页合同分段核对结果及关键原件。",
					"suggestion":          "补充蓝色签章回执ZX91。",
					"conflict_resolution": "已逐项核实冲突条款。",
					"citations":           cites,
				})
			}
			_ = json.NewEncoder(w).Encode(M{"choices": []M{{"message": M{"content": pack(reply)}}}})
		}))
		defer server.Close()
		model := M{"context_window": 32768, "max_tokens": 4096, "url": server.URL, "max_retries": 0, "max_concurrency": 3}
		input := M{
			"task":           "strict_synthesis",
			"point_id":       str(p, "id"),
			"point":          p,
			"file_inventory": []M{{"ref": 1, "contract": false}, {"ref": 2, "contract": true}},
		}
		out := (&Server{}).sectionSynthesis(withAuditModelState(context.Background()), "owner", p, set, model, batches, strictSynthesisPrompt+groupSynthesisPrompt, input, rows, nil, sectionProgress{})
		if !pointFinished(out) || finalCalls.Load() != 1 {
			t.Fatalf("dense S contract should finish via sections: verdict=%v diag=%v finals=%d", out["verdict"], out["diagnostic_code"], finalCalls.Load())
		}
		if len(seenInSections) != 70 {
			t.Fatalf("expected all 70 originals (4 delivery + 66 contract) read verbatim in sections, got %d", len(seenInSections))
		}
		if !seenInFinal[4+60] || !seenInFinal[4+5] {
			t.Fatalf("expected conflict page 60 (unit 64) and exception page 5 (unit 9) pinned in final synthesis: p60=%v p5=%v", seenInFinal[4+60], seenInFinal[4+5])
		}

		// Case 2: All 66 contract pages marked conflict (C) MUST NOT be dropped and must fail section_final_too_large.
		set2, p2, rows2, batches2 := buildDense(true)
		planned := false
		out2 := (&Server{}).sectionSynthesis(withAuditModelState(context.Background()), "owner", p2, set2, model, batches2, strictSynthesisPrompt+groupSynthesisPrompt, input, rows2, nil, sectionProgress{
			plan: func(int) bool { planned = true; return true },
		})
		if pointFinished(out2) || str(out2, "diagnostic_code") != "section_final_too_large" || planned {
			t.Fatalf("all-conflict dense contract must fail pre-check section_final_too_large without dropping C: finished=%v diag=%v planned=%v", pointFinished(out2), out2["diagnostic_code"], planned)
		}
	})
}

func BenchmarkSectionSynthesisParallel(b *testing.B) {
	set, p, rows := sectionParallelFixture(48)
	const sectionLatency = 20 * time.Millisecond
	for _, tc := range []struct {
		name        string
		concurrency int
	}{
		{"Serial", 1},
		{"Parallel3", 3},
	} {
		b.Run(tc.name, func(b *testing.B) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var req struct{ Messages []M }
				if json.NewDecoder(r.Body).Decode(&req) != nil {
					return
				}
				task := unpack(str(req.Messages[1], "content"))
				reply := pick(task, "point_id", "review_id", "section")
				if str(task, "task") == "strict_synthesis_section" {
					time.Sleep(sectionLatency)
					var units []int
					for _, row := range maps(task["evidence"]) {
						units = append(units, num(row, "unit", 0))
					}
					merge(reply, M{"checked_units": units, "facts": "合成事实", "key_units": units[:1], "conflict_units": []int{}, "uncertain_units": []int{}})
				} else {
					var refs []int
					for _, sf := range maps(task["section_findings"]) {
						if indices, ok := sf["citation_indices"].([]any); ok && len(indices) > 0 {
							refs = append(refs, num(M{"n": indices[0]}, "n", 0))
						}
					}
					merge(reply, M{"verdict": "pass", "reason": "合成", "reason_detail": "核对记录。", "citations": refs})
				}
				_ = json.NewEncoder(w).Encode(M{"choices": []M{{"message": M{"content": pack(reply)}}}})
			}))
			defer server.Close()
			model := M{"context_window": 11000, "max_tokens": 2048, "url": server.URL, "max_retries": 0, "max_concurrency": tc.concurrency}
			s := &Server{}
			b.ResetTimer()
			for b.Loop() {
				ctx := withAuditModelState(context.Background())
				input := M{"task": "strict_synthesis", "point_id": str(p, "id"), "point": p, "file_inventory": []M{{"ref": 1}}}
				fresh := make([]M, len(rows))
				for i, row := range rows {
					fresh[i] = merge(M{}, row)
				}
				out := s.sectionSynthesis(ctx, "owner", p, set, model, []M{{"first": 0, "reason": "核对。"}}, strictSynthesisPrompt+groupSynthesisPrompt, input, fresh, nil, sectionProgress{})
				if !pointFinished(out) {
					b.Fatalf("benchmark synthesis failed: %v", out["diagnostic_code"])
				}
			}
		})
	}
}

func TestMonotonicHazardRetention(t *testing.T) {
	if !(hazardRank('C') > hazardRank('U') && hazardRank('U') > hazardRank('S') &&
		hazardRank('S') == hazardRank('G') && hazardRank('G') > hazardRank('N') && hazardRank('N') > hazardRank('-')) {
		t.Fatal("hazardRank ordering violated")
	}
	if hazardRank('X') != -1 || hazardRank(0) != -1 {
		t.Fatal("invalid mark must have rank -1")
	}

	for _, tc := range []struct {
		prev, next, want string
		ok               bool
	}{
		{"CUGSN-", "NNNNN-", "", false}, // invalid '-' in next
		{"CUGSN-", "NNNNNS", "CUGSNS", true},
		{"CCCC", "UUSN", "CCCC", true},
		{"UUUU", "CSGN", "CUUU", true},
		{"SSSS", "CUGN", "CUSS", true},
		{"GGGG", "CUSN", "CUSG", true},
		{"----", "CUSN", "CUSN", true},
		{"CC", "N", "", false},
		{"XZ", "NN", "", false},
	} {
		got, ok := mergeMonotonicMarks([]byte(tc.prev), []byte(tc.next))
		if ok != tc.ok || (ok && string(got) != tc.want) {
			t.Errorf("mergeMonotonicMarks(%q, %q) = (%q, %v), want (%q, %v)", tc.prev, tc.next, got, ok, tc.want, tc.ok)
		}
	}

	// Grouped receipt: C and U survive retries claiming N/S; newer C upgrades older U.
	src := factPassage("f", "内容", false)
	w := strictWindow{
		first:       10,
		groupOffset: 2,
		groups:      []evidenceGroup{{end: 2}, {end: 4}},
		sources:     []passage{src, src, src, src},
		key:         "win-key",
	}
	p := M{"id": "p1"}
	key := w.pointKey(p)
	receipt := M{
		"batch":       1,
		"batch_id":    key[:24],
		"point_id":    "p1",
		"first":       10,
		"first_group": 2,
		"group_ends":  []int{2, 4},
		"marks":       "NC",
		"reason":      "重试回执",
		"citations":   []M{{"index": 3, "class": "C"}},
	}
	receipt["hash"] = strictReceiptHash(key, receipt)
	prior := map[int]byte{10: 'C', 11: 'U', 12: 'U', 13: 'S'} // 10:C>N, 11:U>N, 12:U<C(keep C), 13:S ignored
	out := retainFileBatchAlerts(w, key, receipt, prior)
	if out == nil {
		t.Fatal("retainFileBatchAlerts returned nil for valid grouped receipt")
	}
	labels, ok := sourceMarks(out)
	if !ok || labels != "CUCG" || str(out, "marks") != "CC" {
		t.Fatalf("unexpected grouped retained marks: labels=%q ok=%v marks=%q", labels, ok, str(out, "marks"))
	}
	if str(out, "hash") != strictReceiptHash(key, out) {
		t.Fatal("retained receipt hash mismatch")
	}
	if retainWindowAlerts(w, key, receipt, prior) == nil {
		t.Fatal("retainWindowAlerts failed on valid grouped window")
	}

	// Tampered receipt must be rejected.
	tampered := merge(M{}, receipt)
	tampered["hash"] = "bad"
	if retainFileBatchAlerts(w, key, tampered, prior) != nil {
		t.Fatal("accepted tampered receipt")
	}

	// Unit-level (ungrouped) receipt: C/U retained and citations updated monotonically.
	uw := strictWindow{first: 4, sources: []passage{src, src, src}, key: "unit-key"}
	ukey := uw.pointKey(p)
	ureceipt := M{
		"batch":     1,
		"batch_id":  ukey[:24],
		"point_id":  "p1",
		"first":     4,
		"marks":     "NNN",
		"reason":    "无相关内容",
		"citations": []M{},
	}
	ureceipt["hash"] = strictReceiptHash(ukey, ureceipt)
	uout := retainFileBatchAlerts(uw, ukey, ureceipt, map[int]byte{4: 'U', 6: 'C'})
	if uout == nil {
		t.Fatal("retainFileBatchAlerts returned nil for valid unit-level receipt")
	}
	if str(uout, "marks") != "UNC" || str(uout, "hash") != strictReceiptHash(ukey, uout) {
		t.Fatalf("unexpected unit-level retained receipt: marks=%q", str(uout, "marks"))
	}
	if refs := maps(uout["citations"]); len(refs) != 2 || num(refs[0], "index", 0) != 1 || num(refs[1], "index", 0) != 3 {
		t.Fatalf("unexpected unit-level retained citations: %v", refs)
	}
}

func TestPackEliminationByteIdentical(t *testing.T) {
	set, model, points, _, cache := planAndPackFixture()
	ws := groupWindows(set, model, compactGroupPrompt)
	for _, w := range ws {
		if w.groupEndsPacked() != pack(w.groupEnds()) {
			t.Fatalf("groupEndsJSON mismatch: got %q want %q", w.groupEndsPacked(), pack(w.groupEnds()))
		}
		if w.inputSize() != utf8RuneCount(pack(w.input)) {
			t.Fatalf("inputSize mismatch: got %d want %d", w.inputSize(), utf8RuneCount(pack(w.input)))
		}
		for _, p := range points[:4] {
			wantKey := digest([]byte(w.key + pack(strictInputPoint(p))))
			if got := w.pointKey(p); got != wantKey {
				t.Fatalf("pointKey diverged: got %s want %s", got, wantKey)
			}
			prev := object(cache[str(p, "id")])
			if w.cached(p, prev) == nil || w.cachedByKey(p, wantKey, prev) == nil {
				t.Fatalf("cached lookup missed valid entry for %s", str(p, "id"))
			}
		}
	}
	var cachedJSON string
	if !sameTableHeaders([]string{"a", "b"}, &cachedJSON, []string{"a", "b"}) ||
		sameTableHeaders([]string{"a", "b"}, &cachedJSON, []string{"a", "c"}) ||
		!sameTableHeaders([]string{"a", "b"}, &cachedJSON, []any{"a", "b"}) {
		t.Fatal("sameTableHeaders mismatch")
	}
}

func utf8RuneCount(s string) int { return len([]rune(s)) }

func planAndPackFixture() (evidenceSet, M, []M, map[string]int, M) {
	model := M{"context_window": 65536, "max_tokens": 8192, "max_concurrency": 2}
	set := evidenceSet{compact: true}
	headers := []string{"序号", "巡检对象", "巡检期间", "执行状态", "闭环说明"}
	for f := 0; f < 12; f++ {
		file := M{"id": fmt.Sprintf("f%02d", f), "name": fmt.Sprintf("巡检报告_%02d.docx", f+1), "parse_version_id": fmt.Sprintf("v%02d", f), "checkbox_state": "complete"}
		if f == 11 {
			set.contracts = append(set.contracts, file)
		} else {
			set.files = append(set.files, file)
		}
		for r := 1; r <= 100; r++ {
			text := fmt.Sprintf("第%d行 | 核心设备-%02d | 2026年%02d月 | ☑正常 | 已完成巡检并复核", r, f+1, (r%12)+1)
			seg := M{
				"id":            fmt.Sprintf("s%02d-%03d", f, r),
				"text":          text,
				"locator_type":  "docx_paragraph",
				"locator_label": fmt.Sprintf("表 1 第 %d 行", r),
				"locator_meta":  M{"table": M{"id": fmt.Sprintf("t%02d", f), "row": r}},
				"_table_context": M{
					"id":      fmt.Sprintf("t%02d", f),
					"kind":    "ledger",
					"row":     r,
					"headers": append([]string(nil), headers...),
				},
			}
			p := passage{seg: seg, file: file, contract: f == 11, text: text}
			set.passages = append(set.passages, p)
			set.reviewFacts = append(set.reviewFacts, reviewFact{original: p, offset: len(set.reviewFacts)})
		}
	}
	points := make([]M, 34)
	selected := make(map[string]int, 34)
	for i := 0; i < 34; i++ {
		id := fmt.Sprintf("pt-%02d", i+1)
		selected[id] = i
		points[i] = M{
			"id":                      id,
			"code":                    fmt.Sprintf("R%02d", i+1),
			"title":                   fmt.Sprintf("审核规则 %02d", i+1),
			"standard":                fmt.Sprintf("核对第 %d 项巡检频次、覆盖对象、异常处理与签认闭环记录。", i+1),
			"suggestion":              "请补充缺失周期记录并核对异常整改闭环凭证。",
			"contract_basis":          fmt.Sprintf("合同第 %d 条：乙方应按月度/季度要求提交完整巡检台账。", i+1),
			"requires_contract_basis": true,
			"evidence_guidance":       "逐行对照台账、报告与签收单。",
			"category":                "completeness",
			"review_group":            fmt.Sprintf("g%d", i%6),
			"execution_guidance":      "保留原文位置与具体差异。",
		}
	}
	windows := groupWindows(set, model, compactGroupPrompt)
	cache := M{}
	for _, p := range points {
		id := str(p, "id")
		entries := M{}
		for idx, w := range windows {
			key := w.pointKey(p)
			marks := strings.Repeat("N", len(w.groups))
			receipt := M{
				"batch":       idx + 1,
				"batch_id":    key[:24],
				"point_id":    id,
				"first":       w.first,
				"first_group": w.groupOffset,
				"group_ends":  w.groupEnds(),
				"marks":       marks,
				"reason":      "本批记录与该规则无关。",
				"citations":   []M{},
			}
			receipt["hash"] = strictReceiptHash(key, receipt)
			entries[key] = unpack(pack(receipt))
		}
		cache[id] = entries
	}
	return set, model, points, selected, cache
}

func BenchmarkPlanAndPackHotPath(b *testing.B) {
	set, model, points, selected, warmCache := planAndPackFixture()
	if len(set.reviewFacts) != 1200 || len(points) != 34 {
		b.Fatalf("unexpected fixture dimensions: units=%d points=%d", len(set.reviewFacts), len(points))
	}
	b.Run("Cold", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			ws := groupWindows(set, model, compactGroupPrompt)
			jobs, _, _ := planStrictChecks(compactGroupPrompt, ws, true, model, points, selected, M{}, nil)
			if len(jobs) == 0 {
				b.Fatal("expected planned jobs")
			}
		}
	})
	b.Run("WarmCache", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			ws := groupWindows(set, model, compactGroupPrompt)
			_, checked, hits := planStrictChecks(compactGroupPrompt, ws, true, model, points, selected, warmCache, nil)
			if hits != len(ws)*len(points) || len(strictBatches(ws, checked, points[0])) != len(ws) {
				b.Fatalf("cache miss: hits=%d want=%d", hits, len(ws)*len(points))
			}
		}
	})
	b.Run("PlanStrictChecksWarmOnly", func(b *testing.B) {
		ws := groupWindows(set, model, compactGroupPrompt)
		b.ReportAllocs()
		b.ResetTimer()
		for b.Loop() {
			_, checked, hits := planStrictChecks(compactGroupPrompt, ws, true, model, points, selected, warmCache, nil)
			if hits != len(ws)*len(points) || len(strictBatches(ws, checked, points[0])) != len(ws) {
				b.Fatalf("cache miss: hits=%d want=%d", hits, len(ws)*len(points))
			}
		}
	})
}
