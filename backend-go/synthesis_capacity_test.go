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

// Build genuine grouped receipts. Only one source per group is required in
// the short-record case, so the remaining context must survive compaction.
func synthesisFixture(count, groupSize int, text func(int) string, all bool) (evidenceSet, []M) {
	set := evidenceSet{}
	batch := M{"point_id": "p", "first": 0, "batch": 1, "first_group": 0, "reason": "逐条核对记录与附件。"}
	var refs []M
	var ends []int
	marks := ""
	var mark string
	for n := 1; n <= count; n++ {
		v := factPassage("合成记录", text(n), false)
		v.seg["id"] = strconv.Itoa(n)
		v.seg["locator_label"] = fmt.Sprintf("第%d条", n)
		if n == 1 {
			set.files = []M{v.file}
		}
		set.reviewFacts = append(set.reviewFacts, reviewFact{offset: n - 1, original: v, summary: "禁止将摘要送作证据"})
		if (n-1)%groupSize == 0 || all && n != 2 {
			kind := "S"
			if n == 1 {
				kind = "C"
			}
			if n == groupSize+1 {
				kind = "U"
			}
			if (n-1)%groupSize == 0 {
				mark = kind
			}
			refs = append(refs, M{"index": n, "class": kind})
		}
		if n%groupSize == 0 {
			ends = append(ends, n)
			marks += mark
		}
	}
	merge(batch, M{"group_ends": ends, "marks": marks, "citations": refs})
	set.index = buildEvidenceIndex(set, nil)
	return set, []M{batch}
}

func TestGroupedSynthesisLosslessCapacity(t *testing.T) {
	for _, scenario := range []string{"origins", "clauses", "clauses_with_tail", "unique", "payment", "invalid"} {
		t.Run(scenario, func(t *testing.T) {
			n, width, window := 24, 2, 12288
			if scenario == "origins" {
				n, width, window = 72, 8, 14500
			}
			text := func(i int) string {
				if scenario == "origins" {
					return fmt.Sprintf("登记第%d项。", i)
				}
				if i == 2 {
					return "☐正常  ☑异常"
				}
				clause := strings.Repeat("原文记录的人员范围、操作时间与处置经过", 38)
				if scenario == "clauses_with_tail" {
					return fmt.Sprintf("明细%d。%s。第%d项记录%s。%s", i, strings.Repeat("共同核对正文", 95), i, []string{"正常", "未闭环"}[i%2], strings.Repeat("共同尾文", 46))
				}
				if scenario == "unique" {
					clause = strings.Repeat(string(rune('甲'+i)), 690)
				}
				return fmt.Sprintf("明细%d。%s。第%d项记录%s。", i, clause, i, []string{"正常", "未闭环"}[i%2])
			}
			set, batches := synthesisFixture(n, width, text, scenario != "origins")
			p := M{"id": "p"}
			cache := M{}
			progress := sectionProgress{cache: cache, save: func(key string, r M) bool { cache[key] = r; return true }}
			var parts, finals atomic.Int32
			model := M{"context_window": window, "max_tokens": 2048, "max_retries": 0}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var req struct{ Messages []M }
				if err := json.NewDecoder(r.Body).Decode(&req); err != nil || len(req.Messages) != 2 {
					t.Error("bad request")
					return
				}
				raw := str(req.Messages[1], "content")
				prompt := str(req.Messages[0], "content")
				task := unpack(raw)
				if strings.Contains(raw, "禁止将摘要送作证据") || utf8.RuneCountInString(raw) > synthesisBudget(model, prompt) {
					t.Error("oversized or summary-only request")
				}
				rows := maps(task["evidence"])
				reply := pick(task, "point_id", "section", "review_id")
				if str(task, "task") == "strict_synthesis_section" {
					attempt := parts.Add(1)
					if scenario == "payment" && attempt == 2 {
						w.WriteHeader(http.StatusPaymentRequired)
						return
					}
					checks := M{}
					for j, row := range rows {
						if num(row, "slot", 0) != j+1 || str(row, "text") != text(num(row, "unit", 0)) {
							t.Error("section dropped original")
						}
						checks[strconv.Itoa(j+1)] = "R"
					}
					checks["1"] = "K"
					if scenario == "invalid" && attempt == 2 {
						checks["2"] = "X"
					}
					merge(reply, M{"checks": checks, "facts": "合成核验。"})
				} else {
					finals.Add(1)
					origins, _ := task["origins"].([]any)
					if len(rows) != n || len(origins) != n {
						t.Errorf("lost required evidence: %d of %d", len(rows), n)
						return
					}
					var canonical []M
					for i, row := range rows {
						origin := origins[i].([]any)
						id := int(origin[0].(float64))
						original := text(id)
						reconstructed := str(row, "text")
						if parts, ok := row["text_parts"].([]any); ok {
							clauses := object(task["shared_clauses"])["1"].([]any)
							for _, part := range parts {
								if s, ok := part.(string); ok {
									reconstructed += s
								} else {
									reconstructed += clauses[int(part.(float64))-1].(string)
								}
							}
						}
						if reconstructed != original || id == 2 && str(row, "text") != original || num(row, "index", 0) != i+1 ||
							origin[3] != fmt.Sprintf("第%d条", id) || (origin[4] == float64(1)) != (id == width+1) || flag(row, "conflict") != (id == 1) {
							t.Error("changed original, checkbox, conflict, uncertainty or position", i)
						}
						e := merge(merge(M{}, row), M{"unit": id, "batch": origin[1], "start": origin[2], "position": origin[3], "contract": false, "text": original})
						if origin[4] == float64(1) {
							e["uncertain"] = true
						}
						delete(e, "text_parts")
						canonical = append(canonical, e)
					}
					for i, ref := range maps(batches[0]["citations"]) {
						idx := int(maps(task["batch_findings"])[0]["citation_indices"].([]any)[i].(float64))
						if num(canonical[idx-1], "unit", 0) != num(ref, "index", 0) {
							t.Error("citation lost")
						}
					}
					before := merge(merge(M{}, task), M{"evidence": canonical})
					delete(before, "origins")
					delete(before, "shared_clauses")
					unpacked := utf8.RuneCountInString(pack(before))
					budget := synthesisBudget(model, strings.ReplaceAll(strings.ReplaceAll(prompt, originPrompt, ""), clausePrompt, ""))
					if scenario == "origins" {
						budget = budget * 2 / 3
					}
					if unpacked <= budget {
						t.Error("baseline would already fit")
					}
					if strings.HasPrefix(scenario, "clauses") && (task["shared_clauses"] == nil || num(task, "indirect_units", -1) != 0) {
						t.Error("missing lossless shared text")
					}
					t.Logf("%d originals, canonical %d chars, previous limit %d, compressed %d chars, sections %d", n, unpacked, budget, utf8.RuneCountInString(raw), parts.Load())
					merge(reply, M{"verdict": "doubt", "reason": "需核实记录。", "reason_detail": "合成原文有疑点。", "suggestion": "核查记录。", "citations": []int{1}})
				}
				_ = json.NewEncoder(w).Encode(M{"choices": []M{{"message": M{"content": pack(reply)}}}})
			}))
			defer server.Close()
			model["url"] = server.URL
			ctx := withAuditModelState(context.Background())
			result := (&Server{}).strictSynthesis(ctx, "user", p, set, model, batches, nil, nil, progress)
			switch scenario {
			case "origins", "clauses", "clauses_with_tail":
				if !pointFinished(result) || str(result, "verdict") != "doubt" || finals.Load() != 1 || (parts.Load() == 0) != (scenario == "origins") {
					t.Fatal("lossless synthesis failed", str(result, "diagnostic_code"), str(result, "reason"), parts.Load(), finals.Load())
				}
			case "payment", "invalid":
				if pointFinished(result) || finals.Load() != 0 || parts.Load() != 2 || len(cache) != 1 || num(result, "synthesis_sections_done", 0) != 1 {
					t.Fatal("persisted or accepted an invalid or unpaid section")
				}
				if scenario == "payment" && !auditModelStopped(ctx) || scenario == "invalid" && str(result, "synthesis_section_error") != "section_slot_value" {
					t.Error("missing diagnostic")
				}
			case "unique":
				if pointFinished(result) || finals.Load() != 0 || parts.Load() < 2 || str(result, "diagnostic_code") != "section_final_too_large" {
					t.Fatal("dropped mandatory originals to fit")
				}
			}
		})
	}
}

func TestSharedClausesAreVerbatimAndFileLocal(t *testing.T) {
	common := strings.Repeat("现场原文含数值123.45且状态待核", 10) + "。"
	rows := []M{}
	for i := 1; i <= 9; i++ {
		e := M{"unit": i, "index": i, "file": 1, "text": fmt.Sprintf("条目%d。%s第%d条。", i, common, i), "contract": false}
		switch i {
		case 3:
			e["file"] = 2
		case 4:
			e["table"] = M{"id": "表一"}
		case 5:
			e["scope_only"] = true
		case 6:
			e["table_pending"] = true
		case 7:
			e["selection_columns"] = []M{{"offset": 1}}
		case 8:
			e["checkbox_pending"] = true
		case 9:
			e["text"] = str(e, "text") + "☑异常"
		}
		rows = append(rows, e)
	}
	in := M{"file_inventory": []M{{"ref": 1, "contract": false}, {"ref": 2, "contract": false}}, "evidence": rows}
	r := synthesisRequest{"test", in, in}
	if r.shareClauses().payload["shared_clauses"] != nil {
		t.Fatal("shared text before section review")
	}
	in["section_findings"] = []M{{"section": 1}}
	before := pack(in)
	wire := unpack(pack(r.shareClauses().payload))
	dict := object(wire["shared_clauses"])
	if len(dict) != 1 || pack(dict["1"]) != pack([]string{common}) || pack(in) != before {
		t.Fatal("changed canonical evidence or mixed files")
	}
	for i, row := range maps(wire["evidence"]) {
		if i >= 2 {
			if pack(row) != pack(rows[i]) {
				t.Error("shared table, scope, unrelated file or checkbox", i)
			}
			continue
		}
		ref := row["text_parts"].([]any)
		if ref[1] != float64(1) || ref[0].(string)+common+ref[2].(string) != str(rows[i], "text") {
			t.Error("lossy clause encoding")
		}
	}
}

func TestSectionPlanSingleUnitBudget(t *testing.T) {
	for _, indexed := range []bool{false, true} {
		name := "legacy"
		if indexed {
			name = "slots"
		}
		t.Run(name, func(t *testing.T) {
			src := factPassage("合成", strings.Repeat("原文。", 250), false)
			base := M{"task": "strict_synthesis_section", "point_id": "p", "point": M{"id": "p"}, "file_inventory": []M{{"ref": 1, "contract": false}}}
			row := M{"unit": 123, "group": 2, "file": 1, "text": src.text}
			rows := []M{{"unit": 122, "group": 1, "file": 1, "text": "前文。"}, row, {"unit": 124, "group": 2, "file": 1, "text": "后文。"}}
			input := merge(M{"section": 2, "evidence": rows[1:2]}, base)
			expected := merge(merge(M{}, input), M{"review_id": "0000000000000000"})
			wirePrompt := sectionPrompt
			var idx *evidenceIndex
			if indexed {
				idx = &evidenceIndex{}
				wirePrompt = slotPrompt
				expected["evidence"] = sectionSlots(rows[1:2])
			}
			limit := utf8.RuneCountInString(pack(expected))
			model := M{"max_tokens": 2048, "context_window": 2048 + 128 + utf8.RuneCountInString(wirePrompt) + limit, "max_retries": 0}
			if synthesisBudget(model, wirePrompt) != limit || utf8.RuneCountInString(pack(row)) <= limit*2/3 {
				t.Fatal("fixture does not exercise the section reserve")
			}
			parts := sectionPlan(rows, model, sectionPrompt, base, indexed)
			if len(parts) != 3 || pack(parts[0]) != pack(rows[:1]) || pack(parts[1]) != pack(rows[1:2]) || pack(parts[2]) != pack(rows[2:]) {
				t.Fatal("a single intact original within the hard limit was rejected or regrouped")
			}
			var requests atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				var req struct {
					Messages []M
					Limit    int `json:"max_tokens"`
				}
				if err := json.NewDecoder(r.Body).Decode(&req); err != nil || len(req.Messages) != 2 {
					t.Error("bad request")
					return
				}
				raw := str(req.Messages[1], "content")
				task := unpack(raw)
				if req.Limit != 2048 || utf8.RuneCountInString(raw) != limit || pack(task["evidence"]) != pack(expected["evidence"]) || len(str(task, "review_id")) != 16 {
					t.Error("changed budget or clipped the original")
				}
				reply := merge(pick(task, "point_id", "section", "review_id"), M{"facts": "已核对原文", "checked_units": []int{123}, "key_units": []int{123}, "conflict_units": []int{}, "uncertain_units": []int{}})
				_ = json.NewEncoder(w).Encode(M{"choices": []M{{"message": M{"content": pack(reply)}}}})
			}))
			defer server.Close()
			model["url"] = server.URL
			run := func() error {
				_, err := (&Server{}).sectionReceipt(context.Background(), "user", model, sectionPrompt, input, []passage{src}, nil, sectionProgress{}, idx)
				return err
			}
			if err := run(); err != nil || requests.Load() != 1 {
				t.Fatal("whole original at hard limit", err)
			}
			model["context_window"] = num(model, "context_window", 0) - 1
			if sectionPlan(rows, model, sectionPrompt, base, indexed) != nil || run() == nil || requests.Load() != 1 {
				t.Fatal("oversized original was admitted")
			}
		})
	}
}
