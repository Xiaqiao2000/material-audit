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

func TestFastChecksAbsoluteEndpoints(t *testing.T) {
	for _, tc := range []struct{ encoded, want string }{
		{"S1", "S"},
		{"C4", "CCCC"},
		{"N12 S14 C15 U20", strings.Repeat("N", 12) + "SSCUUUUU"},
		{" \tU1  S3\nN4\r\nC6 ", "USSNCC"},
	} {
		got, err := fastChecks(tc.encoded, len(tc.want))
		if err != nil || string(got) != tc.want {
			t.Errorf("fastChecks(%q) = %q, %v; want %q", tc.encoded, got, err, tc.want)
		}
	}
}

func TestFastChecksRejectMalformedOrIncompleteRanges(t *testing.T) {
	for _, tc := range []struct {
		encoded string
		count   int
	}{
		{"", 0}, {"", 2}, {" \n\t", 2}, {"1 2", 2}, {"S", 2}, {"N 2", 2},
		{"n2", 2}, {"X2", 2}, {"SS2", 2}, {"S0 N2", 2}, {"C-1 N2", 2},
		{"N+2", 2}, {"U2.0", 2}, {"S1.5 N2", 2}, {"S2e0", 2}, {"U２", 2},
		{"C3", 2}, {"N1", 2}, {"N1 S1 C2", 2}, {"N2 U1 C3", 3},
		{"S1U2", 2}, {"S1,U2", 2}, {"N1, C2", 2}, {"S1 U2!", 2},
		{"S1 U2 C", 2}, {"S1 U2 N3", 2}, {"N9999999999999999999999999999", 2},
	} {
		if got, err := fastChecks(tc.encoded, tc.count); err == nil {
			t.Errorf("accepted %q for %d units as %q", tc.encoded, tc.count, got)
		}
	}
}

func TestFastModelExactEndpointAndID(t *testing.T) {
	const host = "https://api.deepseek.com"
	const endpoint = host + "/v1/chat/completions"
	const id = "deepseek-flash"
	for _, cfg := range []M{
		{"url": endpoint, "model_id": id},
		{"url": host + "/chat/completions", "model_id": id},
		{"base_url": host + "/v1", "model_id": id},
		{"base_url": host, "model_id": id},
	} {
		if !fastModel(cfg) {
			t.Errorf("rejected allowed endpoint %q", modelEndpoint(cfg))
		}
	}
	for _, url := range []string{
		"", host, host + "/v1", endpoint + "/", endpoint + "?mode=fast", endpoint + "#test",
		"http://api.deepseek.com/v1/chat/completions", host + ":443/v1/chat/completions",
		host + ".invalid/v1/chat/completions", "https://other.api.deepseek.com/chat/completions",
		"https://API.DEEPSEEK.COM/chat/completions", "https://example.invalid/chat/completions",
		host + "/other/chat/completions", host + "/v1//chat/completions", " " + endpoint,
	} {
		if fastModel(M{"url": url, "model_id": id}) {
			t.Errorf("accepted non-exact endpoint %q", url)
		}
	}
	for _, other := range []string{"", "deepseek-chat", "DEEPSEEK-FLASH", "deepseek-flash-v2", id + " "} {
		if fastModel(M{"url": endpoint, "model_id": other}) {
			t.Errorf("accepted model %q", other)
		}
	}
	if fastModel(M{"base_url": host + "/v1", "url": "https://example.invalid/chat/completions", "model_id": id}) {
		t.Error("allowed base URL masked a different effective endpoint")
	}
}

func TestFastBatchValidatesEachSlotIndependently(t *testing.T) {
	const prompt = "逐点核验每段合成原文。"
	const batch = "fixture-batch"
	points := []M{{"id": "a", "title": "台账"}, {"id": "b", "title": "签收"}}
	sources := []passage{factPassage("合成材料", "已提交台账。", false), factPassage("合成材料", "签收日期待核。", false)}
	sources[1].seg["id"] = "s2"
	payload := M{
		"task": "fast_full_text", "batch_id": batch,
		"points": []M{{"slot": 1, "id": "a"}, {"slot": 2, "id": "b"}},
		"units":  [][]any{{1, 1, sources[0].text}, {2, 1, sources[1].text}},
	}
	input := pack(payload)
	// The gateway only echoes slots, never point IDs. Each slot cites a
	// distinct source so an accidental positional match is observable.
	a := M{"slot": 1, "checks": "S1 U2", "verdict": "pass", "reason": "已提交。",
		"reason_detail": "首段有台账。", "citations": []M{{"index": 1}}}
	b := M{"slot": 2, "checks": "N1 S2", "verdict": "doubt", "reason": "日期待核。",
		"reason_detail": "第二段未写明日期。", "suggestion": "核实签收日期。", "citations": []M{{"index": 2}}}
	for _, tc := range []struct {
		name, id string
		results  []M
		want     [2]string
	}{
		{"ordered", batch, []M{a, b}, [2]string{"SU", "NS"}},
		{"reversed", batch, []M{b, a}, [2]string{"SU", "NS"}},
		{"wrong batch", "other", []M{a, b}, [2]string{}},
		{"missing first", batch, []M{b}, [2]string{"", "NS"}},
		{"missing last", batch, []M{a}, [2]string{"SU", ""}},
		{"empty", batch, []M{}, [2]string{}},
		{"duplicate first", batch, []M{a, b, a}, [2]string{"", "NS"}},
		{"duplicate last", batch, []M{b, a, b}, [2]string{"SU", ""}},
		{"bad checks", batch, []M{merge(unpack(pack(a)), M{"checks": "S1"}), b}, [2]string{"", "NS"}},
		{"bad source", batch, []M{a, merge(unpack(pack(b)), M{"citations": []M{{"index": 3}}})}, [2]string{"SU", ""}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				var body M
				if r.Method != http.MethodPost || json.NewDecoder(r.Body).Decode(&body) != nil {
					http.Error(w, "invalid request", http.StatusBadRequest)
					return
				}
				if str(body, "model") != "deepseek-flash" || str(object(body["thinking"]), "type") != "disabled" {
					t.Error("fast batch must request the flash model with thinking disabled")
				}
				messages := maps(body["messages"])
				if len(messages) != 2 || str(messages[0], "role") != "system" || str(messages[0], "content") != prompt ||
					str(messages[1], "role") != "user" || str(messages[1], "content") != input {
					t.Error("original joint review payload or prompt changed")
				}
				reply := pack(M{"batch_id": tc.id, "results": tc.results})
				_ = json.NewEncoder(w).Encode(M{"choices": []M{{"message": M{"content": reply}}}})
			}))
			defer gateway.Close()
			model := M{"url": gateway.URL + "/v1/chat/completions", "model_id": "deepseek-flash", "max_retries": 0}
			rows := (&Server{}).fastBatch(context.Background(), "owner", model, prompt, payload, points, sources, nil)
			if calls.Load() != 1 || len(rows) != len(points) {
				t.Fatalf("calls=%d rows=%d, want one joint request and one result per point", calls.Load(), len(rows))
			}
			for i, row := range rows {
				if str(row, "point_id") != str(points[i], "id") || str(row, "unit_checks") != tc.want[i] {
					t.Errorf("slot %d has wrong point or coverage: %v", i+1, row)
				}
				if tc.want[i] == "" {
					if str(row, "verdict") != "incomplete" {
						t.Errorf("invalid slot %d was accepted", i+1)
					}
					continue
				}
				expected := []M{a, b}[i]
				for _, field := range []string{"verdict", "reason", "reason_detail"} {
					if str(row, field) != str(expected, field) {
						t.Errorf("slot %d changed %s", i+1, field)
					}
				}
				refs := maps(row["citations"])
				if len(refs) != 1 || str(refs[0], "segment_id") != str(sources[i].seg, "id") || str(refs[0], "quote") != sources[i].text {
					t.Errorf("slot %d lost its original citation", i+1)
				}
			}
		})
	}
}

func TestFastCoverageRequiresSources(t *testing.T) {
	src := factPassage("文件", "待核", false)
	src.file["parse_status"] = "parsed"
	model := M{"context_window": 1024, "max_tokens": 512}
	plan := prepareFast(M{}, evidenceSet{files: []M{src.file}, passages: []passage{src}}, model)
	if len(plan.sources) != 1 || plan.verified || num(plan.coverage(false), "reviewed_segments", -1) != 0 || str(plan.coverage(true), "state") != "complete" {
		t.Fatal("incorrect cold review planning")
	}
	empty := fastInput{files: []*readingFile{{file: src.file, pending: []int{1}}}}
	if got := empty.coverage(true); num(got, "reviewed_segments", -1) != 0 || str(got, "state") == "complete" {
		t.Fatal("credited an absent source")
	}
}

func TestFastCancelledRetainsImmediateDecision(t *testing.T) {
	completed := M{"fast_evidence_checked": true, "point_id": "p", "verdict": "pass", "unit_checks": "U", "original_result": M{"point_id": "p", "verdict": "doubt"}}
	for _, retry := range []bool{false, true} {
		report := M{"fast_full_text": true, "fast_retry": retry, "points": []M{{"id": "p"}}, "retry_base": M{"results": []M{completed}}}
		fillUnverified(report, "cancelled", "任务已取消")
		got := maps(report["results"])[0]
		if retry {
			if pack(got) != pack(completed) {
				t.Fatal("lost completed review")
			}
		} else if str(got, "verdict") != "incomplete" || str(object(got["original_result"]), "verdict") != "pass" {
			t.Fatal("lost immediate parent decision")
		}
	}
}

func TestFastEvidenceCannotBeUnrelated(t *testing.T) {
	for _, raw := range []string{
		`{"checks":"N3","citations":[2]}`,
		`{"checks":"U3","citations":[{"index":2,"class":"S"}]}`,
		`{"other_checks":"N3","citations":[{"index":1,"class":"N"}]}`,
		`{"other_checks":"N3","citations":[1]}`,
		`{"other_checks":"N3","citations":[{"index":1,"class":"U"},{"index":1,"class":"S"}]}`,
		`{"other_checks":"N2","citations":[{"index":3,"class":"S"}]}`,
		`{"other_checks":"N3","checks":"S3","citations":[{"index":3,"class":"U"}]}`,
	} {
		if _, e := fastPointChecks(unpack(raw), 3); e == nil {
			t.Errorf("accepted inconsistent evidence: %s", raw)
		}
	}
	got, e := fastPointChecks(unpack(`{"other_checks":"U2 N5","citations":[{"index":1,"class":"C"},{"index":4,"class":"S"}]}`), 5)
	if e != nil || string(got) != "CUNSN" {
		t.Fatalf("lost explicit per-unit marks: %s %v", got, e)
	}
}

func TestFastCancelledDuringRetry(t *testing.T) {
	var calls atomic.Int32
	gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		_ = json.NewEncoder(w).Encode(M{"choices": []M{{"message": M{"content": `{"batch_id":"b","results":[]}`}}}})
	}))
	defer gw.Close()
	points := []M{{"id": "a"}}
	rows := (&Server{}).fastBatch(context.Background(), "o", M{"url": gw.URL, "max_retries": 1}, "检查", M{"batch_id": "b", "points": points}, points, []passage{factPassage("台账", "合成", false)}, func() bool { return calls.Load() == 0 })
	if calls.Load() != 1 || str(rows[0], "verdict") != "incomplete" {
		t.Fatal("retried cancelled job")
	}
}

func TestFastFileEndpointsAndExplicitSpans(t *testing.T) {
	a, b := factPassage("交付", strings.Repeat("甲", 900), false), factPassage("合同", "乙", true)
	plan := prepareFast(M{}, evidenceSet{files: []M{a.file}, contracts: []M{b.file}, passages: []passage{a, b}}, M{})
	files := maps(plan.payload["files"])
	if num(files[0], "first", 0) != 1 || num(files[0], "last", 0) != 2 || num(files[1], "first", 0) != 3 || !strings.Contains(fastBoundaries(files), "?2 ?3") {
		t.Fatal("missing full file boundaries")
	}
	for _, bad := range []string{"S2-2 U3", "S1-2 N2-3", "N1-1 S3-3", "U1-3 N3", "S1-02 U3", "N1-2-3"} {
		if _, e := fastChecks(bad, 3); e == nil {
			t.Errorf("accepted invalid span %s", bad)
		}
	}
	marks, e := fastChecks("S1-2 U3-3", 3)
	if e != nil || string(marks) != "SSU" {
		t.Fatal("invalid explicit boundaries")
	}
}

func TestUniformCheckOnlyForCompleteMultiSliceResponses(t *testing.T) {
	for _, tc := range []struct {
		marks string
		n     int
		want  string
	}{{"S", 1, ""}, {"", 0, ""}, {"SS", 3, ""}, {"NU", 2, ""}, {"XX", 2, ""}, {"SSS", 3, "support"}, {"UU", 2, "uncertain"}, {"CC", 2, "conflict"}} {
		if got := uniformCheck(tc.marks, tc.n); got != tc.want {
			t.Errorf("%s/%d => %q", tc.marks, tc.n, got)
		}
	}
}
