package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestSectionReceiptIntegrity(t *testing.T) {
	in := M{"review_id": "r", "point_id": "p", "section": 3, "evidence": []M{{"unit": 19}}}
	good := unpack(pack(M{"review_id": "r", "point_id": "p", "section": 3, "checked_units": []int{19}, "facts": "本期日期待核", "key_units": []int{}, "uncertain_units": []int{19}, "conflict_units": []int{}}))
	if err := checkSection(good, in); err != nil {
		t.Fatal(err)
	}
	for name, patch := range map[string]M{
		"point": {"point_id": "q"}, "id": {"review_id": "other"}, "number": {"section": 1}, "gap": {"checked_units": []any{}},
		"wrong": {"checked_units": []any{20}}, "duplicate": {"checked_units": []any{19, 19}}, "foreign": {"conflict_units": []any{2}},
		"collision": {"conflict_units": []any{19}}, "no sources": {"uncertain_units": []any{}}, "partial": {"facts": " "},
		"unexpected": {"verdict": "pass"}, "oversized": {"facts": strings.Repeat("甲", 301)},
	} {
		t.Run(name, func(t *testing.T) {
			if checkSection(merge(merge(M{}, good), patch), in) == nil {
				t.Fatal("accepted invalid receipt")
			}
		})
	}
	input := M{"evidence": []M{{"index": 1}}, "indirect_units": 1}
	reply := unpack(`{"verdict":"missing","citations":[1]}`)
	if strictSynthesisCitations(reply, input) == nil {
		t.Fatal("missing requires direct proof even when all sections were reviewed")
	}
	reply["missing_basis"] = "签收单明确注明该项未提交。"
	if err := strictSynthesisCitations(reply, input); err != nil {
		t.Fatal(err)
	}
}

func TestSectionBoundariesAndSafety(t *testing.T) {
	rows := []M{}
	src := factPassage("合成记录", strings.Repeat("项", 720), false)
	set := evidenceSet{files: []M{src.file}}
	p := M{"id": "p"}
	for i := 1; i <= 26; i++ {
		rows = append(rows, M{"unit": i, "group": (i + 1) / 2, "text": src.text, "file": 1, "batch": 1, "contract": false})
		set.reviewFacts = append(set.reviewFacts, reviewFact{original: src, offset: i - 1})
	}
	for _, scenario := range []string{"all_conflict", "too_small", "payment", "interrupted", "reuse", "new_conflict", "new_uncertainty"} {
		t.Run(scenario, func(t *testing.T) {
			ctx := withAuditModelState(context.Background())
			var parts, final atomic.Int32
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
					parts.Add(1)
					if scenario == "payment" {
						w.WriteHeader(402)
						return
					}
					units := []int{}
					for _, r := range evidence {
						units = append(units, num(r, "unit", 0))
					}
					merge(reply, M{"checked_units": units, "facts": "合成事实", "key_units": units[:1], "conflict_units": []int{}, "uncertain_units": []int{}})
					switch scenario {
					case "all_conflict":
						reply["key_units"] = []int{}
						reply["conflict_units"] = units
					case "new_conflict", "new_uncertainty":
						if num(task, "section", 0) == 1 {
							key := "conflict_units"
							if scenario == "new_uncertainty" {
								key = "uncertain_units"
							}
							reply[key] = units[1:2]
						}
					}
				} else {
					final.Add(1)
					if num(task, "indirect_units", -1) != 26-len(evidence) || len(maps(task["section_findings"])) < 2 {
						t.Error("missing coverage")
					}
					merge(reply, M{"verdict": "pass", "reason": "合成", "reason_detail": "检查记录", "citations": []int{1}})
				}
				_ = json.NewEncoder(w).Encode(M{"choices": []M{{"message": M{"content": pack(reply)}}}})
			}))
			defer server.Close()
			model := M{"context_window": 11000, "max_tokens": 2048, "url": server.URL, "max_retries": 0}
			if scenario == "too_small" {
				model["context_window"] = 2100
			}
			cache := M{}
			run := func() M {
				input := M{"task": "strict_synthesis", "point_id": "p", "point": p, "file_inventory": []M{{"ref": 1}}}
				progress := sectionProgress{cache: cache, save: func(k string, r M) bool { cache[k] = r; return scenario != "interrupted" }}
				fresh := maps(unpack(pack(M{"rows": rows}))["rows"])
				return (&Server{}).sectionSynthesis(ctx, "owner", p, set, model, []M{{"first": 0, "reason": "核对记录。"}}, strictSynthesisPrompt+groupSynthesisPrompt, input, fresh, nil, progress)
			}
			out := run()
			switch scenario {
			case "reuse":
				old := parts.Load()
				if str(out, "verdict") != "doubt" || !flag(out, "synthesis_review_required") {
					t.Fatal("positive judgment ignored uncited sections")
				}
				if old < 2 || !pointFinished(out) || !pointFinished(run()) || parts.Load() != old || final.Load() != 2 {
					t.Fatal("validated cache not reused")
				}
				for _, v := range cache {
					object(v)["hash"] = "different"
					break
				}
				if !pointFinished(run()) || parts.Load() != old+1 {
					t.Fatal("changed cache reused")
				}
			case "new_conflict":
				if final.Load() != 1 || pointFinished(out) {
					t.Fatal("unexplained conflict allowed a pass")
				}
			case "new_uncertainty":
				if str(out, "verdict") != "doubt" || !flag(out, "synthesis_review_required") {
					t.Fatal("lost section uncertainty")
				}
				local := combineRuleFinding(out, M{"point_id": "p", "verdict": "fail"})
				if !requiresGroupReview(M{"coverage": M{"rule_review": M{"review_unit": "group"}}, "results": []M{local}}) {
					t.Fatal("local finding bypassed manual review")
				}
			default:
				if final.Load() != 0 || pointFinished(out) {
					t.Fatal("unsafe final judgment")
				}
				if scenario == "all_conflict" && str(out, "diagnostic_code") != "section_final_too_large" {
					t.Fatal("should report final capacity")
				}
				if scenario == "too_small" && (parts.Load() != 0 || str(out, "diagnostic_code") != "section_context_too_small") {
					t.Fatal("sent truncated request")
				}
				if (scenario == "payment" || scenario == "interrupted") && parts.Load() != 1 {
					t.Fatal("did not stop immediately")
				}
			}
		})
	}
}

func TestSectionPositiveRequiresCitationsAcrossSections(t *testing.T) {
	in := M{"section_findings": []M{{"citation_indices": []int{1, 2}}, {"citation_indices": []int{3, 4}}}}
	for _, v := range []string{"pass", "not_applicable"} {
		row := M{"verdict": v}
		got := checkSectionSupport(M{"id": "p"}, row, unpack(`{"citations":[2,3]}`), in)
		if str(got, "verdict") != v {
			t.Fatal("valid citations lost")
		}
		got = checkSectionSupport(M{"id": "p"}, row, unpack(`{"citations":[1,2]}`), in)
		if str(got, "verdict") != "doubt" {
			t.Fatal("ignored a section")
		}
	}
}
