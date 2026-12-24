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

func TestSectionReceiptDiagnosticsAndLocalSlots(t *testing.T) {
	in := M{"review_id": "r", "point_id": "p", "section": 2, "evidence": []M{{"unit": 10999, "slot": 1}, {"unit": 25001, "slot": 2}}}
	base := M{"review_id": "r", "point_id": "p", "section": 2, "facts": "核实日期和异常。", "checks": M{"1": "C", "2": "K"}}
	if err := checkSection(base, in); err != nil {
		t.Fatal(err)
	}
	for code, patch := range map[string]M{
		"section_id_mismatch":     {"review_id": "other"},
		"section_point_mismatch":  {"point_id": "other"},
		"section_number_mismatch": {"section": 1},
		"section_facts_empty":     {"facts": "   "},
		"section_facts_long":      {"facts": strings.Repeat("甲", 301)},
		"section_schema_invalid":  {"checked_units": []any{10999, 25001}},
		"section_slot_invalid":    {"checks": M{"01": "C", "2": "K"}},
		"section_slot_value":      {"checks": M{"1": "do-not-echo", "2": "K"}},
		"section_no_key":          {"checks": M{"1": "R", "2": "R"}},
		"section_units_missing":   {"checks": M{"1": "K"}},
	} {
		t.Run(code, func(t *testing.T) {
			err := checkSection(merge(merge(M{}, base), patch), in)
			if err == nil {
				t.Fatal("accepted invalid receipt")
			}
			_, got, label := validationDetail(err)
			if code != got || strings.Contains(err.Error()+label, "do-not-echo") {
				t.Fatalf("got %s: %v", got, err)
			}
		})
	}
}

func TestIndexedSectionRepairsOnlyGapAndReplaysBoundReplies(t *testing.T) {
	for _, scenario := range []string{"gap", "foreign", "wrong_id", "bad_repair", "legacy_gap", "no_retry"} {
		t.Run(scenario, func(t *testing.T) {
			var calls atomic.Int32
			var firstID string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var req struct{ Messages []M }
				if err := json.NewDecoder(r.Body).Decode(&req); err != nil || len(req.Messages) != 2 {
					t.Error("bad request")
					return
				}
				n := calls.Add(1)
				task := unpack(str(req.Messages[1], "content"))
				reply := pick(task, "review_id", "point_id", "section")
				e := maps(task["evidence"])
				reply["facts"] = "第一轮核对记录。"
				if n == 1 {
					firstID = str(task, "review_id")
					if len(e) != 3 || num(e[2], "slot", 0) != 3 {
						t.Error("missing section slots")
					}
					reply["checks"] = M{"1": "C", "3": "U"}
					switch scenario {
					case "wrong_id":
						reply["review_id"] = "alien"
					case "foreign":
						reply["checks"] = M{"1": "C", "4": "K"}
					case "legacy_gap":
						delete(reply, "checks")
						merge(reply, M{"checked_units": []int{1, 3}, "key_units": []int{}, "conflict_units": []int{1}, "uncertain_units": []int{3}})
					}
				} else if scenario == "wrong_id" || scenario == "foreign" {
					if len(e) != 3 || str(task, "review_id") != firstID {
						t.Error("kept untrusted part")
					}
					reply["checks"] = M{"1": "C", "2": "K", "3": "U"}
				} else {
					if len(e) != 1 || str(task, "review_id") == firstID || num(e[0], "slot", 0) != 1 || num(e[0], "unit", 0) != 2 || str(e[0], "text") != "第二条记录" {
						t.Error("did not isolate missing unit")
					}
					reply["facts"] = "补核第二条。"
					reply["checks"] = M{"1": "K"}
					if scenario == "bad_repair" {
						reply["review_id"] = firstID
					}
				}
				_ = json.NewEncoder(w).Encode(M{"choices": []M{{"message": M{"content": pack(reply)}}}})
			}))
			defer server.Close()
			model := M{"url": server.URL, "max_retries": 1, "context_window": 9000, "max_tokens": 1600}
			if scenario == "no_retry" {
				model["max_retries"] = 0
			}
			cache := M{}
			progress := sectionProgress{cache: cache, save: func(k string, v M) bool { cache[k] = v; return true }}
			rows := []M{{"unit": 1, "text": "第一条记录"}, {"unit": 2, "text": "第二条记录"}, {"unit": 3, "text": "第三条记录"}}
			var sources []passage
			for _, e := range rows {
				sources = append(sources, factPassage("合成", str(e, "text"), false))
			}
			run := func() ([]M, error) {
				input := M{"task": "strict_synthesis_section", "point_id": "p", "section": 1, "evidence": rows}
				return (&Server{}).sectionReceipt(context.Background(), "user", model, sectionPrompt, input, sources, nil, progress, &evidenceIndex{})
			}
			out, err := run()
			if scenario == "bad_repair" || scenario == "no_retry" {
				if err == nil || len(cache) != 0 || calls.Load() != int32(1+num(model, "max_retries", 0)) {
					t.Fatal("invalid section persisted or retried beyond budget")
				}
				return
			}
			if err != nil || len(cache) != 1 || calls.Load() != 2 {
				t.Fatal(err, calls.Load())
			}
			if pack(out[0]["conflict_units"]) != "[1]" || pack(out[0]["uncertain_units"]) != "[3]" {
				t.Fatal("lost conflict or uncertainty")
			}
			if scenario == "gap" || scenario == "legacy_gap" {
				if len(out) != 2 || pack(out[0]["checked_units"]) != "[1,3]" || pack(out[1]["key_units"]) != "[2]" || str(out[1], "facts") != "补核第二条。" {
					t.Fatal("lost local repair evidence")
				}
			}
			cached, err := run()
			if err != nil || pack(cached) != pack(out) || calls.Load() != 2 {
				t.Fatal("did not reuse complete, validated checkpoint")
			}
		})
	}
}

func TestSectionLegacyCheckpointAndScoreDependency(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var req struct{ Messages []M }
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || len(req.Messages) != 2 {
			t.Error("bad request")
			return
		}
		input := unpack(str(req.Messages[1], "content"))
		reply := merge(pick(input, "point_id", "review_id", "section"), M{"facts": "重新核对原表。", "checks": M{"1": "K"}})
		_ = json.NewEncoder(w).Encode(M{"choices": []M{{"message": M{"content": pack(reply)}}}})
	}))
	defer server.Close()
	model := M{"url": server.URL, "max_retries": 0}
	src := factPassage("合成原表", "记录 1", false)
	src.seg["_table_context"] = M{"id": "t1"}
	sources := []passage{src}
	input := M{"task": "strict_synthesis_section", "point_id": "p", "section": 1, "evidence": []M{{"unit": 2, "text": src.text}}}
	key := pointBatchKey(sectionPrompt, input, sources, model)
	legacy := M{"review_id": key[:16], "point_id": "p", "section": 1, "facts": "既有完整回执。", "checked_units": []any{2}, "key_units": []any{2}, "conflict_units": []any{}, "uncertain_units": []any{}}
	cache := M{key: M{"reply": legacy, "hash": digest([]byte(key + pack(legacy)))}}
	progress := sectionProgress{cache: cache, save: func(k string, v M) bool { cache[k] = unpack(pack(v)); return true }}
	idx := &evidenceIndex{scoreKeys: map[tableAddress]string{}}
	run := func(want int32) {
		t.Helper()
		out, err := (&Server{}).sectionReceipt(context.Background(), "user", model, sectionPrompt, input, sources, nil, progress, idx)
		if err != nil || len(out) != 1 || calls.Load() != want {
			t.Fatalf("wanted %d calls, got %d (%v)", want, calls.Load(), err)
		}
	}
	run(0)
	idx.scoreKeys[tableAddress{"合成原表", "v1", "t2"}] = "elsewhere"
	run(0)
	address := tableAddress{"合成原表", "v1", "t1"}
	idx.scoreKeys[address] = "current"
	run(1)
	run(1)
	idx.scoreKeys[address] = "changed"
	run(2)
}

func TestSectionPartialCheckpointMustCloseEveryGap(t *testing.T) {
	input := M{"review_id": "r", "point_id": "p", "section": 3, "evidence": []M{{"unit": 5, "slot": 1}, {"unit": 12, "slot": 2}}}
	first := M{"review_id": "r", "point_id": "p", "section": 3, "facts": "第一条。", "checked_units": []any{5}, "key_units": []any{5}, "conflict_units": []any{}, "uncertain_units": []any{}}
	reduced := sectionRemainder(input, maps(input["evidence"])[1:], "key")
	second := merge(merge(M{}, first), M{"review_id": reduced["review_id"], "checked_units": []any{12}, "key_units": []any{12}})
	check := func(parts []M) []M {
		cache := M{"key": M{"replies": parts, "hash": digest([]byte("key" + pack(parts)))}}
		return cachedSection(unpack(pack(cache)), "key", input)
	}
	if len(check([]M{first, second})) != 2 {
		t.Fatal("complete chain rejected")
	}
	for _, partial := range [][]M{{first}, {second, first}, {first, first}, {first, second, second}, {first, merge(merge(M{}, second), M{"key_units": []any{5}})}} {
		if check(partial) != nil {
			t.Fatal("malformed checkpoint accepted despite recomputed checksum")
		}
	}
}
