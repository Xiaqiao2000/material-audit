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

func TestPointBatchKeyScope(t *testing.T) {
	const prompt = "合成审核要求"
	src := factPassage("台账", "巡检完成。", false)
	payload := M{"point": M{"id": "p"}, "evidence": []M{{"index": 1, "text": src.text}}, "batch": 1}
	model := merge(baseModel(), M{"id": "model-A", "model_id": "fixture", "base_url": "http://127.0.0.1/v1"})
	key := pointBatchKey(prompt, payload, []passage{src}, model)
	if key == "" || key != pointBatchKey(prompt, unpack(pack(payload)), []passage{src}, unpack(pack(model))) {
		t.Fatal("checkpoint changed after a JSON round trip")
	}
	if key == pointBatchKey(prompt+"修订", payload, []passage{src}, model) {
		t.Error("prompt not bound")
	}
	changed := unpack(pack(payload))
	maps(changed["evidence"])[0]["text"] = "巡检待核。"
	if key == pointBatchKey(prompt, changed, []passage{src}, model) {
		t.Error("evidence payload not bound")
	}
	for field, value := range (M{
		"id": "model-B", "model_id": "other", "url": "http://127.0.0.1/infer",
		"base_url": "http://127.0.0.1/v2", "temperature": 0.5, "max_tokens": 2048,
		"context_window": 64000, "supports_json_mode": false,
	}) {
		cfg := merge(unpack(pack(model)), M{field: value})
		if key == pointBatchKey(prompt, payload, []passage{src}, cfg) {
			t.Errorf("model field %s not bound", field)
		}
	}
	for field, change := range map[string]func(*passage){
		"file":    func(p *passage) { p.file["id"] = "other" },
		"version": func(p *passage) { p.file["parse_version_id"] = "v2" },
		"segment": func(p *passage) { p.seg["id"] = "s2" },
		"offset":  func(p *passage) { p.start++ },
	} {
		p := factPassage("台账", src.text, false)
		change(&p)
		if key == pointBatchKey(prompt, payload, []passage{p}, model) {
			t.Errorf("source %s not bound", field)
		}
	}
	for _, dummy := range []string{"placeholder-A", "placeholder-B"} {
		model["secret"], model["api_key"] = dummy, dummy
		if key != pointBatchKey(prompt, payload, []passage{src}, model) {
			t.Error("credential rotation invalidated a frozen batch")
		}
	}
}

func TestPointBatchReceiptValidation(t *testing.T) {
	const prompt = "合成逐段比对"
	const invented = "模拟模型自造文本不得回传"
	const original = "安全巡   检"
	src := factPassage("台账", "本期"+original+"已完成，设备编号12 34。", false)
	src.start = 11
	other := factPassage("附表", "复核记录待确认。", false)
	sources := []passage{src, other}
	point := M{"id": "p"}
	valid := func(id, reason string) M {
		return M{"batch_id": id, "point_id": "p", "verdict": "pass", "reason": reason,
			"citations":      []M{{"index": 1, "quote": "安全巡检"}},
			"segment_checks": M{"support": []int{1}, "conflict": []int{}, "uncertain": []int{2}, "unrelated": []int{}}}
	}
	for _, tc := range []struct {
		name   string
		damage func(M)
		calls  int
	}{
		{"valid", nil, 0},
		{"wrong point", func(m M) { m["point_id"] = "other" }, 1},
		{"wrong batch", func(m M) { m["batch_id"] = "other" }, 1},
		{"missing class", func(m M) { object(m["segment_checks"])["uncertain"] = []int{} }, 1},
		{"duplicate unit", func(m M) { object(m["segment_checks"])["conflict"] = []int{1} }, 1},
		{"unknown source", func(m M) { maps(m["citations"])[0]["index"] = 3 }, 1},
		{"joined numbers", func(m M) { maps(m["citations"])[0]["quote"] = "设备编号1234" }, 1},
		{"wrong source", func(m M) { maps(m["citations"])[0]["index"] = 2 }, 1},
		{"invalid live citation then valid", func(m M) { delete(m, "citations") }, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			requests := make(chan []M, 2)
			gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				attempt := calls.Add(1)
				var req struct{ Messages []M }
				if err := json.NewDecoder(r.Body).Decode(&req); err != nil || len(req.Messages) != 2 || attempt > 2 {
					http.Error(w, "unexpected request", 422)
					return
				}
				requests <- req.Messages
				var data M
				if err := json.Unmarshal([]byte(str(req.Messages[1], "content")), &data); err != nil {
					http.Error(w, "missing JSON batch", 422)
					return
				}
				reply := valid(str(data, "batch_id"), "新核验")
				if tc.calls == 2 && attempt == 1 {
					reply["reason"] = invented
					maps(reply["citations"])[0]["quote"] = invented
				}
				_ = json.NewEncoder(w).Encode(M{"choices": []M{{"message": M{"content": pack(reply)}}}})
			}))
			defer gateway.Close()
			model := M{"url": gateway.URL, "max_retries": max(0, tc.calls-1)}
			payload := M{"point": point, "batch": 2, "batches": 3, "unit_count": 2,
				"evidence":     []M{{"index": 1, "text": src.text}, {"index": 2, "text": other.text}},
				"review_facts": []M{{"unit": 1, "index": 1}, {"unit": 2, "index": 2}}}
			key := pointBatchKey(prompt, payload, sources, model)
			payload["batch_id"] = key[:16]
			input := pack(payload)
			cached := valid(key[:16], "旧核验")
			if tc.damage != nil {
				tc.damage(cached)
			}
			set := evidenceSet{pointBatches: unpack(pack(M{"p": M{key: cached}}))}
			frozen := pack(set.pointBatches)
			var saved []M
			set.saveBatch = func(id, gotKey string, receipt M) bool {
				if id != "p" || gotKey != key {
					t.Error("saved receipt for wrong point or window")
				}
				saved = append(saved, receipt)
				return true
			}
			row, marks := (&Server{}).reviewPointBatch(context.Background(), "owner", point, set, model, prompt, payload, key, sources, false, 2)
			if int(calls.Load()) != tc.calls || len(requests) != tc.calls || len(saved) != 1 {
				t.Fatalf("gateway calls=%d, requests=%d, saved=%d", calls.Load(), len(requests), len(saved))
			}
			for i := 0; i < tc.calls; i++ {
				messages := <-requests
				system := str(messages[0], "content")
				if str(messages[0], "role") != "system" || str(messages[1], "role") != "user" ||
					str(messages[1], "content") != input || strings.Contains(pack(messages), invented) {
					t.Fatal("request changed the user batch or replayed rejected model text")
				}
				if i == 0 && system != prompt || i > 0 && (!strings.HasPrefix(system, prompt) || !strings.Contains(system, "引文")) {
					t.Error("unexpected initial prompt or missing local validation hint")
				}
			}
			reason := "新核验"
			if tc.calls == 0 {
				reason = "旧核验"
			}
			if pack(payload) != input || pack(set.pointBatches) != frozen {
				t.Error("original request or parent checkpoint changed")
			}
			if string(marks) != "SU" || str(row, "reason") != reason || pack(saved[0]) != pack(valid(key[:16], reason)) {
				t.Fatal("invalid receipt was retained or a valid receipt was lost")
			}
			refs := maps(row["citations"])
			start := src.start + len([]rune("本期"))
			if len(refs) != 1 || str(refs[0], "quote") != original || num(refs[0], "start", -1) != start ||
				num(refs[0], "end", -1) != start+len([]rune(original)) || str(refs[0], "snapshot_file_id") != "台账" {
				t.Fatal("citation did not recover the original text and rune offsets")
			}
		})
	}
}

func TestPointBatchRetryMessages(t *testing.T) {
	messages := []M{{"role": "system", "content": "合成提示"}, {"role": "user", "content": pack(M{"unit_count": 3})}}
	original := pack(messages)
	first := withReviewHint(messages, "首次反馈")
	second := withReviewHint(messages, "再次反馈")
	if pack(messages) != original || !strings.Contains(str(first[0], "content"), "首次反馈") ||
		str(second[0], "content") != "合成提示\n再次反馈" || pack(second[1:]) != pack(messages[1:]) {
		t.Fatal("review feedback mutated input messages or accumulated across attempts")
	}
}
