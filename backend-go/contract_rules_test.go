package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestContractSplitPreservesOriginalLocations(t *testing.T) {
	group := []passage{{text: "甲"}, {text: "乙"}, {text: "丙丁"}, {text: "戊己庚辛"}}
	left, right := splitContractGroup(group)
	if len(left) != 3 || len(right) != 1 || right[0].text != "戊己庚辛" {
		t.Fatalf("expected a split between segments: %v %v", left, right)
	}
	for _, text := range []string{"甲方验收。乙方提交报告", "资料📄和清单按季度交付", "A。B；C\nD"} {
		p := passage{file: M{"id": "f"}, seg: M{"id": "seg", "locator_label": "第 3 页"}, text: text, start: 17}
		left, right = splitContractGroup([]passage{p})
		if len(left) != 1 || len(right) != 1 || left[0].text+right[0].text != text ||
			left[0].start != p.start || right[0].start != p.start+len([]rune(left[0].text)) {
			t.Fatalf("split lost original text or offsets: %v %v", left, right)
		}
		ref, ok := citation(right[0], right[0].text)
		if !ok || ref["segment_id"] != "seg" || ref["locator_label"] != "第 3 页" || ref["end"] != p.start+len([]rune(text)) {
			t.Fatal(ref)
		}
	}
}

func TestContractSplitBoundaries(t *testing.T) {
	for _, tc := range []struct {
		name, reason, text string
		retries, calls     int
	}{
		{"disabled", "length", "甲乙丙丁", 0, 1},
		{"unsplittable", "length", "甲", 2, 1},
		{"filtered", "content_filter", "甲乙丙丁", 2, 1},
		{"bounded", "length", "甲乙丙丁戊己庚辛", 5, 3},
		{"empty retry uses budget", "empty-then-length", "甲乙丙丁", 1, 2},
		{"nested", "split-twice", "甲乙丙丁戊己庚辛", 2, 7},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				n := calls.Add(1)
				var req M
				if json.NewDecoder(r.Body).Decode(&req) != nil || len(maps(req["messages"])) != 2 {
					t.Error("must retain the frozen prompt and exactly one document message")
					return
				}
				text := str(maps(unpack(str(maps(req["messages"])[1], "content"))["document"])[0], "text")
				switch {
				case tc.reason == "content_filter":
					fmt.Fprint(w, `{"choices":[{"finish_reason":"content_filter","message":{}}]}`)
				case tc.reason == "empty-then-length" && n == 1:
					fmt.Fprint(w, `{"choices":[]}`)
				case tc.reason == "split-twice" && len([]rune(text)) <= 2:
					item := M{"segment": 1, "target": 0, "title": text, "standard": text, "quote": text, "relation": "new"}
					fmt.Fprint(w, pack(M{"choices": []M{{"message": M{"content": pack(M{"items": []M{item}})}}}}))
				default:
					fmt.Fprint(w, `{"choices":[{"finish_reason":"length","message":{"content":"{}"}}]}`)
				}
			}))
			defer gateway.Close()
			activity := &modelActivity{}
			ctx := context.WithValue(context.Background(), modelActivityKey{}, activity)
			reader := contractGroupReader{server: &Server{}, owner: "test", model: M{"url": gateway.URL, "max_concurrency": 1},
				save: func(string, M) {}}
			rows, err := reader.read(ctx, []passage{{text: tc.text, start: 8}}, "", tc.retries)
			if int(calls.Load()) != tc.calls || activity.retries != tc.calls-1 || activity.running != 0 {
				t.Fatalf("calls=%d activity=%+v", calls.Load(), activity)
			}
			if tc.reason != "split-twice" {
				if err == nil || rows != nil {
					t.Fatalf("partial result accepted: %v", rows)
				}
				return
			}
			if err != nil || len(rows) != 4 {
				t.Fatalf("nested split: %v %v", err, rows)
			}
			for i, row := range rows {
				if !flag(row, "verified") || object(row["citation"])["start"] != 8+2*i ||
					row["quote"] != string([]rune(tc.text)[2*i:2*i+2]) {
					t.Fatal(row)
				}
			}
		})
	}
}

func TestContractRowsPinQuoteToSelectedSegment(t *testing.T) {
	src := []passage{{file: M{"id": "f"}, seg: M{"id": "p", "locator_label": "第 2 页"}, text: "甲方接收。每季巡检一次。", start: 5}}
	rows, err := contractRows(`{"items":[{"segment":1,"target":1,"relation":"partial","quote":"每季巡检一次","title":"巡检","standard":"每季巡检一次"},{"segment":1,"target":0,"relation":"new","quote":"每日巡检一次","title":"巡检","standard":"每日巡检一次"},{"segment":1,"target":9,"relation":"covered","quote":"甲方接收","title":"接收","standard":"接收"}]}`, src, []M{{"id": "point"}})
	if err != nil || len(rows) != 3 || !flag(rows[0], "verified") || flag(rows[1], "verified") || flag(rows[2], "verified") {
		t.Fatalf("unexpected citation checks: %v %v", rows, err)
	}
	ref := object(rows[0]["citation"])
	if str(ref, "segment_id") != "p" || num(ref, "start", -1) != 10 || num(ref, "end", -1) != 16 {
		t.Fatal(ref)
	}
	if _, err := contractRows(`{"unexpected":[]}`, src, nil); err == nil {
		t.Fatal("missing items accepted")
	}
}
func TestContractDecisionsKeepSinglePointAndTrace(t *testing.T) {
	base := []M{{"id": "p", "standard": "巡检", "rule_type": "mandatory"}}
	row := func(id, relation, target string) M {
		return M{"id": id, "verified": true, "standard": "按季巡检", "title": "巡检", "relation": relation, "target_id": target, "decision": M{"action": "accept"}, "citation": M{"quote": "按季巡检"}}
	}
	a, b, c := row("100000000", "covered", "p"), row("200000000", "partial", "p"), row("300000000", "new", "")
	c["decision"] = M{"action": "edit", "relation": "partial", "target_id": "p", "standard": "按季出具报告"}
	unverified := row("400000000", "new", "")
	unverified["verified"] = false
	applied := mergeDecisions(base, M{"id": "draft", "base_points": base, "rows": []M{a, b, c, unverified}})
	if len(applied) != 1 || len(maps(applied[0]["contract_rule_refs"])) != 3 || !strings.Contains(str(applied[0], "standard"), "按季出具报告") {
		t.Fatal(applied)
	}
}

func TestRepeatedNewContractClauseKeepsBothCitations(t *testing.T) {
	rows := []M{}
	for _, id := range []string{"100000000", "200000000"} {
		rows = append(rows, M{"id": id, "verified": true, "relation": "new", "standard": "每季巡检", "title": "季度巡检", "citation": M{"segment_id": id, "quote": "每季巡检"}, "decision": M{"action": "accept"}})
	}
	points := mergeDecisions(nil, M{"id": "draft", "rows": rows})
	if len(points) != 1 || len(maps(points[0]["contract_rule_refs"])) != 2 {
		t.Fatal(points)
	}
}

func TestContractPromptFallbackAndSnapshot(t *testing.T) {
	defaultPrompt := newContractPrompt(M{}, contractPromptTemplates())
	if defaultPrompt["template_id"] != "delivery" || str(defaultPrompt, "content") == "" {
		t.Fatal("requests without a template must default to compact delivery constraints")
	}
	generalPrompt := newContractPrompt(M{"extraction_prompt": M{"template_id": "general"}}, contractPromptTemplates())
	if generalPrompt["template_id"] != "general" || str(generalPrompt, "content") == "" {
		t.Fatal("general template must remain selectable")
	}
	compact := newContractPrompt(M{"extraction_prompt": M{"template_id": "delivery"}}, contractPromptTemplates())
	if !strings.Contains(str(compact, "content"), "同一组证据") ||
		!strings.HasSuffix(str(compact, "system_prompt"), strings.TrimSpace(contractOutputProtocol)) {
		t.Fatal("compact draft needs delivery constraints and the shared evidence protocol")
	}
	legacy := frozenContractPrompt(M{})
	if !flag(legacy, "legacy") || digest([]byte(str(legacy, "system_prompt"))) != "cef11ceeaf317aea83c03d716b59ecc084af582b98e2e30de9bddbffc58cc236" {
		t.Fatal("existing drafts and queued legacy jobs must retain their original system message")
	}
	snapshot := M{"template_name": "归档版", "content": "当时的约束", "system_prompt": "当时完整的提示词"}
	if got := frozenContractPrompt(M{"extraction_prompt": snapshot}); got["system_prompt"] != snapshot["system_prompt"] {
		t.Fatal("a saved snapshot must be read verbatim")
	}
}

// A retry already queued by 20261218.2 can carry both whole and split groups.
// Keep the old boundaries for that task only, without broadening cache lookup.
func TestQueuedStreamRetryKeepsGroupBoundaries(t *testing.T) {
	for _, versions := range [][]M{{}, {{"id": "b"}, {"id": "a"}}} {
		for _, key := range []string{"chunks", "partial_chunks"} {
			f := M{"id": "f", "revision_id": "r", "parse_version_id": "p"}
			model := M{"id": "m", "text_protocol": textStream, "supports_json_mode": false, "max_tokens": 1600, "context_window": 4734}
			snapshot := M{"system_prompt": "甲"}
			deps := []M{}
			ids := []string{}
			if len(versions) > 0 {
				ids = []string{"a", "b"}
			}
			old := digest([]byte(pack([]any{"f", "r", "p", ids, M{"id": "m", "text_protocol": textStream, "max_tokens": 1600, "context_window": 4734}, snapshot, deps})))
			b := unpack(pack(M{"contract": f, "model": model, "extraction_prompt": snapshot, "versions": versions, "dependencies": deps, "fingerprint": old, key: M{"0": M{"L": M{}}}}))
			budget, legacy := queuedContractBudget(b, "甲", []M{})
			if !legacy || budget != 1064 {
				t.Fatalf("old checkpoint moved: %d", budget)
			}
			b["fingerprint"] = contractTaskFingerprint(f, ids, model, snapshot, deps)
			if budget, legacy := queuedContractBudget(b, "甲", []M{}); legacy || budget >= 1064 || budget != contractGroupBudget(model, "甲", []M{}) {
				t.Fatal("new retry lost current budget")
			}
			b["fingerprint"] = old
			delete(b, key)
			if _, legacy := queuedContractBudget(b, "甲", []M{}); legacy {
				t.Fatal("legacy mode without a saved checkpoint")
			}
		}
	}
}
