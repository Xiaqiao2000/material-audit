package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func sharedFixture() (M, evidenceSet, M) {
	var points []M
	for i := 0; i < 8; i++ {
		points = append(points, M{"id": fmt.Sprintf("p%d", i), "title": fmt.Sprintf("核对事项 %d", i), "standard": fmt.Sprintf("第%d项逐行核对发生日期及约定。", i+1), "requires_contract_basis": true})
	}
	set := evidenceSet{compact: true, layered: true, reviewStage: "standard"}
	for d := 0; d < 3; d++ {
		id := fmt.Sprintf("f%d", d)
		file := M{"id": id, "name": id + ".docx", "sha256": digest([]byte(id)), "parse_version_id": "v" + id, "parse_status": "parsed", "char_count": 800, "checkbox_review": M{"version": 1}, "checkbox_state": "complete"}
		if d == 2 {
			set.contracts = append(set.contracts, file)
		} else {
			set.files = append(set.files, file)
		}
		for i := 0; i < 48; i++ {
			text := fmt.Sprintf("第%d次巡检在2026年1月完成，编号 A-%d。", i+1, d)
			if d == 2 {
				text = fmt.Sprintf("第%d条，乙方应每月巡检两次，异常须闭环。", i+1)
			}
			seg := M{"id": fmt.Sprintf("%s-%d", id, i), "text": text, "locator_label": fmt.Sprintf("第%d段", i+1), "locator_type": "docx_paragraph"}
			src := passage{file: file, seg: seg, text: text, contract: d == 2, layered: true}
			set.passages = append(set.passages, src)
			set.reviewFacts = append(set.reviewFacts, reviewFact{offset: len(set.reviewFacts), original: src, source: src, summary: text})
		}
	}
	b := M{"review_version": compactReviewVersion, "group_labels": true, "layered_synthesis": true, "shared_evidence_version": sharedEvidenceVersion, "points": points, "materials": set.files, "contracts": set.contracts, "coverage": M{"state": "complete", "rule_review": M{"total_units": len(set.reviewFacts)}}}
	model := M{"context_window": 32768, "max_tokens": 16384, "max_concurrency": 2, "max_retries": 0, "timeout_sec": 6}
	return b, set, model
}

func sharedTestPlan(s *Server, b M, set evidenceSet, m M) (*sharedPlan, []strictWindow, M) {
	set.index = buildEvidenceIndex(set, object(b["table_review"]))
	prompt, w, _ := verificationPlan(b, set, m)
	set.index.bindWindows(w)
	bindLayeredWindows(w)
	p := makeSharedPlan(b, set, m, "")
	info := M{}
	s.planSharedEvidence("owner", b, set, m, prompt, w, p, info)
	return p, w, object(info["shared_evidence"])
}

func TestSharedPlanBoundsAndVersion(t *testing.T) {
	s := &Server{}
	b, set, m := sharedFixture()
	p, w, info := sharedTestPlan(s, b, set, m)
	for _, point := range maps(b["points"]) {
		if !p.points[str(point, "id")].readsEverything(len(set.reviewFacts)) {
			t.Fatal("point missing from full plan")
		}
	}
	if len(p.points) != 8 || p.points["p0"].full == nil || len(w) < 2 {
		t.Fatalf("expected independent full review with multiple windows, got %v windows=%d", info, len(w))
	}
	if num(info, "reused_contract_units", -1) != 0 || num(info, "contract_units", 0) != 48 || num(info, "delivery_units", 0) != 96 || num(info, "fact_count", 0) < 144 {
		t.Fatal(info)
	}
	for _, reason := range []string{"history", "v5", "unknown", "pending", "manual", "missing", "missing-segment", "position", "table", "receipt", "stale", "unread"} {
		t.Run(reason, func(t *testing.T) {
			b, set, m := sharedFixture()
			switch reason {
			case "history":
				delete(b, "shared_evidence_version")
			case "v5":
				b["review_version"] = 5
			case "unknown":
				b["shared_evidence_version"] = 2
			case "pending":
				set.files[0]["checkbox_state"] = "pending"
			case "manual":
				set.files[0]["warnings"] = []string{"内容待核实"}
			case "missing":
				set.reviewFacts[4].summary = ""
			case "missing-segment":
				set.reviewFacts = append(set.reviewFacts[:22], set.reviewFacts[23:]...)
				for i := range set.reviewFacts {
					set.reviewFacts[i].offset = i
				}
			case "position":
				set.reviewFacts[9].original.start = 1
			case "table":
				b["table_review"] = M{"pending_tables": 1}
			case "receipt":
				set.reviewFacts[20].offset = 19
			case "stale":
				set.reviewFacts[1].original.seg["text"] = "其他内容"
			case "unread":
				set.reviewFacts[120].original.text = ""
			}
			p, _, info := sharedTestPlan(s, b, set, m)
			if info != nil || p.points["p0"] != nil && p.points["p0"].full != nil {
				t.Fatal("ineligible full review", info)
			}
		})
	}
	_, warm, info := sharedTestPlan(s, b, set, m)
	if num(info, "reused_contract_units", 0) != 48 || w[0].key != warm[0].key {
		t.Fatal("warm index changed result binding", info)
	}
	for _, reason := range []string{"sha256", "parse_version_id", "id", "revision_id", "locator_label", "table-answers", "middle", "delivery", "point"} {
		t.Run(reason, func(t *testing.T) {
			b, set, m := sharedFixture()
			want := 0
			switch reason {
			case "table-answers":
				set.passages[112].seg["_table_answers"] = tableAnswers{examples: map[int]string{0: "√"}}
			case "locator_label":
				set.passages[112].seg[reason] = "新页码"
			case "middle", "delivery":
				i := 112
				if reason == "delivery" {
					i, want = 2, 48
				}
				set.passages[i].seg["text"] = "服务改为每周两次。"
				set.passages[i].text = str(set.passages[i].seg, "text")
				set.reviewFacts[i].original = set.passages[i]
			case "point":
				maps(b["points"])[2]["standard"] = "新要求"
				want = 48
			default:
				set.contracts[0][reason] = "new"
			}
			_, changed, stats := sharedTestPlan(s, b, set, m)
			if num(stats, "reused_contract_units", -1) != want {
				t.Fatal("wrong contract hit", stats)
			}
			if (reason == "point" || reason == "middle" || reason == "delivery") && w[0].key == changed[0].key {
				t.Fatal("stale full request binding")
			}
		})
	}
	set.index = buildEvidenceIndex(set, nil)
	if n := num(s.locateSharedFacts("other", set).info, "reused_contract_units", -1); n != 0 {
		t.Fatal("another workspace's index was reused")
	}
	for _, cap := range []int{3800, 13000} {
		cfg := merge(merge(M{}, m), M{"context_window": cap, "max_tokens": min(cap/2, 6400)})
		p, _, _ := sharedTestPlan(s, b, set, cfg)
		if p.points["p0"].full != nil {
			t.Fatal("oversized request bypassed normal windows", cap)
		}
	}
}

// Only the local fixture understands this format. Reconstruct all references
// from the actual JSON arriving at the simulated endpoint.
func sharedTestReply(body M) (M, error) {
	var wire struct {
		Evidence [][]any  `json:"evidence"`
		Groups   [][3]int `json:"group_ranges"`
		Batches  [][3]int `json:"batch_ranges"`
	}
	if json.Unmarshal([]byte(pack(body)), &wire) != nil || len(wire.Evidence) != 144 || len(wire.Groups) == 0 || len(wire.Batches) == 0 || len(object(body["fact_index"])) == 0 {
		return nil, fmt.Errorf("incomplete evidence or original plan")
	}
	_, expected, _ := sharedFixture()
	for i, row := range wire.Evidence {
		if len(row) < 2 || row[0] != float64(i+1) || row[1] != expected.passages[i].text {
			return nil, fmt.Errorf("source %d changed or omitted", i)
		}
	}
	checks := M{}
	var refs []int
	var notes []string
	last := 0
	for i, g := range wire.Groups {
		if g[0] != i+1 || g[1] != last+1 || g[2] < g[1] {
			return nil, fmt.Errorf("gap at group %d", i)
		}
		last = g[2]
		checks[strconv.Itoa(i+1)] = "S" + strconv.Itoa(g[1])
		refs = append(refs, g[1])
	}
	if last != len(wire.Evidence) {
		return nil, fmt.Errorf("missing terminal source")
	}
	for i := range wire.Batches {
		notes = append(notes, fmt.Sprintf("第%d批存在巡检记录或条款。", i+1))
	}
	verdict := "pass"
	if str(body, "point_id") == "p1" {
		checks["1"] = "C1"
		verdict = "fail"
	}
	return unpack(pack(M{"group_checks": checks, "batch_notes": notes, "point_id": body["point_id"], "review_id": body["review_id"], "verdict": verdict, "reason": "已核对记录。", "reason_detail": "按每月两次核对。", "suggestion": "核对归档。", "citations": refs})), nil
}

func TestSharedReviewEndToEnd(t *testing.T) {
	for _, mode := range []string{"standard", "stream", "cut", "length", "gap", "scope", "scope-only", "scope-missing", "scope-na", "scope-doubt", "duplicate", "conflict", "uncertain", "foreign", "badquote", "cross", "notes", "retry", "retry-conflict", "retry-foreign"} {
		t.Run(mode, func(t *testing.T) {
			b, set, model := sharedFixture()
			s := &Server{}
			if mode != "standard" && mode != "stream" {
				b["points"] = maps(b["points"])[:1]
			}
			if mode == "stream" || mode == "cut" || mode == "length" {
				model["text_protocol"] = textStream
				model["max_concurrency"] = 1
			}
			if strings.HasPrefix(mode, "retry") {
				model["max_retries"] = 1
			}
			var calls atomic.Int32
			var mu sync.Mutex
			seenIDs := map[string]string{}
			gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				turn := calls.Add(1)
				var packet M
				if json.NewDecoder(req.Body).Decode(&packet) != nil {
					t.Error("malformed request")
					return
				}
				msgs := maps(packet["messages"])
				body := unpack(str(msgs[len(msgs)-1], "content"))
				id := str(body, "point_id")
				if str(body, "task") != "strict_synthesis" || id == "" || num(body, "shared_evidence_version", 0) != 1 || str(body, "review_id") == "" || str(object(body["point"]), "id") != id || num(packet, "max_tokens", 0) != 16384 || flag(packet, "stream") != (str(model, "text_protocol") == textStream) {
					t.Error("unexpected task or settings", str(body, "task"))
					return
				}
				mu.Lock()
				reviewID := str(body, "review_id")
				if old := seenIDs[reviewID]; old != "" && old != id {
					t.Error("mixed point IDs")
				}
				seenIDs[reviewID] = id
				mu.Unlock()
				reply, err := sharedTestReply(body)
				if err != nil {
					t.Error(err)
					return
				}
				groups := object(reply["group_checks"])
				switch mode {
				case "gap":
					delete(groups, "2")
				case "scope":
					groups["1"] = "N"
				case "scope-missing", "scope-na", "scope-doubt", "scope-only":
					groups["1"] = "N"
					reply["verdict"] = map[string]string{"scope-missing": "missing", "scope-na": "not_applicable", "scope-doubt": "doubt", "scope-only": "missing"}[mode]
					reply["citations"] = []int{1, 97}
					if mode == "scope-only" {
						for key := range groups {
							groups[key] = "N"
						}
						reply["verdict"] = "doubt"
					}
				case "duplicate":
					groups["1"] = "S1 U1"
				case "conflict":
					groups["1"] = "C1"
				case "uncertain":
					groups["1"] = "U1"
				case "foreign":
					reply["point_id"] = "p8"
				case "badquote":
					reply["citations"] = []M{{"index": 1, "quote": "伪造"}}
				case "cross":
					groups["1"] = "S144"
				case "notes":
					reply["batch_notes"] = []string{"少一批"}
				case "retry":
					if turn == 1 {
						delete(groups, "3")
					}
				case "retry-conflict", "retry-foreign":
					if turn == 1 {
						groups["1"] = "C1"
						delete(reply, "batch_notes")
						if mode == "retry-foreign" {
							reply["review_id"] = "wrong"
						}
					}
				}
				if flag(packet, "stream") {
					w.Header().Set("Content-Type", "text/event-stream")
					raw := pack(reply)
					io.WriteString(w, sseContent(raw[:15])+sseContent(raw[15:]))
					if mode == "length" {
						io.WriteString(w, sseLine(M{}, "length")+sseDone)
					} else if mode != "cut" {
						io.WriteString(w, sseLine(M{}, "stop")+sseDone)
					}
					return
				}
				json.NewEncoder(w).Encode(M{"choices": []M{{"message": M{"content": pack(reply)}, "finish_reason": "stop"}}})
			}))
			defer gateway.Close()
			model["url"] = gateway.URL
			issue := ""
			run := func(b M) []M {
				ctx, cancel := context.WithTimeout(withAuditModelState(context.Background()), 15*time.Second)
				defer cancel()
				persist := func(raw string, project func(M)) bool {
					meta := M{}
					project(meta)
					snap := unpack(raw)
					info := object(object(snap["coverage"])["rule_review"])
					if pack(info["shared_evidence"]) != pack(meta["shared_evidence"]) {
						t.Error("projection mismatch")
					}
					if num(meta, "checked_pairs", 0) != num(info, "synthesized_points", 0)*num(info, "total_groups", 0) {
						t.Error("premature coverage")
					}
					return true
				}
				return s.runStrictPlan(ctx, "owner", b, set, model, issue, strictExecution{pipeline: true, persist: persist})
			}
			rows := run(b)
			info := object(object(b["coverage"])["rule_review"])
			success := mode == "scope-only" || mode == "standard" || mode == "stream" || mode == "retry" || mode == "retry-foreign" || mode == "uncertain"
			if len(rows) != len(maps(b["points"])) || strictComplete(info) != success || int(calls.Load()) != len(rows)+num(model, "max_retries", 0) {
				t.Fatalf("calls=%d received=%d coverage=%v", calls.Load(), len(rows), info)
			}
			if !success {
				if pointFinished(rows[0]) || len(strictReceipts(b, "p0")) > 0 || str(rows[0], "strict_digest") != "" {
					t.Fatal("invalid receipt credited")
				}
				return
			}
			if mode == "scope-only" {
				if rows[0]["verdict"] != "doubt" || !strings.Contains(str(rows[0], "reason_detail"), "【范围说明】") {
					t.Fatal("missing scope notice", rows[0]["verdict"])
				}
				for _, receipt := range strictReceipts(b, "p0") {
					if pack(object(receipt)["citations"]) != "[]" {
						t.Fatal("all N group requires [] citations")
					}
				}
				return
			}
			if mode == "uncertain" {
				if rows[0]["verdict"] != "doubt" || !flag(rows[0], "synthesis_review_required") {
					t.Fatal("unresolved uncertainty credited")
				}
				return
			}
			if rows[0]["verdict"] != "pass" || len(rows) > 1 && rows[1]["verdict"] != "fail" {
				t.Fatal("verdict crossed point boundary", rows[0]["diagnostic_code"])
			}
			if len(rows) != 8 {
				return
			}
			if num(info, "local_pairs", -1) != 0 || num(info, "ai_pairs", 0) != 8*num(info, "total_groups", 0) {
				t.Fatal("misreported model coverage")
			}
			retry := func(parent M, all bool) M {
				b, _, _ := sharedFixture()
				b["retry_base"] = pick(parent, "points", "results")
				b["strict_retry"] = true
				b["resume_full_text"] = all
				b["point_batches"] = unpack(pack(parent["point_batches"]))
				if !all {
					b["points"] = maps(b["points"])[2:3]
					delete(object(b["point_batches"]), "p2")
				}
				return b
			}
			paused := retry(b, true)
			delete(object(paused["point_batches"]), "p2")
			issue = "model temporarily unavailable"
			stopped := run(paused)
			pausedInfo := object(object(paused["coverage"])["rule_review"])
			if len(stopped) != 8 || calls.Load() != 8 || num(pausedInfo, "synthesized_points", 0) != 7 || pointFinished(stopped[2]) || num(pausedInfo, "checked_pairs", 0) != 7*num(pausedInfo, "total_groups", 0) {
				t.Fatalf("lost frozen work or contacted unavailable model: calls=%d, done=%v", calls.Load(), pausedInfo["synthesized_points"])
			}
			issue = ""
			resumed := retry(b, true)
			if got := run(resumed); len(got) != 8 || calls.Load() != 8 || !strictComplete(object(object(resumed["coverage"])["rule_review"])) {
				t.Fatal("valid resume did not reuse the eight frozen decisions")
			}
			single := retry(b, false)
			if got := run(single); len(got) != 1 || calls.Load() != 9 || !strictComplete(object(object(single["coverage"])["rule_review"])) {
				t.Fatal("single-point recheck failed", calls.Load())
			}
			changed := retry(b, true)
			maps(object(changed["retry_base"])["results"])[2]["reason"] = "篡改"
			if got := run(changed); len(got) != 8 || calls.Load() != 10 || got[2]["reason"] == "篡改" {
				t.Fatal("stale result reused")
			}
		})
	}
}

// Coverage and hazards are independent: a rejected response is never a
// completed group, yet its valid C/U must survive a newly created operation.
func TestSharedHazardContinuation(t *testing.T) {
	for _, why := range []string{"missing-notes", "empty-note", "no-detail", "wrong-group", "default", "no-explanation", "wrong-id", "uncertainty"} {
		t.Run(why, func(t *testing.T) {
			s := &Server{}
			first, set, model := sharedFixture()
			first["points"] = maps(first["points"])[:1]
			var calls atomic.Int32
			gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				var packet M
				if json.NewDecoder(req.Body).Decode(&packet) != nil {
					t.Error("bad request")
					return
				}
				msgs := maps(packet["messages"])
				body := unpack(str(msgs[len(msgs)-1], "content"))
				reply, err := sharedTestReply(body)
				if err != nil {
					t.Error(err)
					return
				}
				checks := object(reply["group_checks"])
				if calls.Add(1) == 1 {
					checks["1"] = "C1"
					switch why {
					case "missing-notes":
						delete(reply, "batch_notes")
					case "empty-note":
						reply["batch_notes"].([]any)[0] = " "
					case "no-detail":
						delete(reply, "reason_detail")
					case "wrong-group":
						delete(checks, "2")
					case "default":
						reply["default"] = "S"
					case "wrong-id":
						reply["point_id"] = "foreign"
					case "uncertainty":
						checks["1"] = "U1"
						delete(reply, "reason_detail")
					}
				} else {
					checks["1"] = "N"
					reply["citations"] = reply["citations"].([]any)[1:]
				}
				json.NewEncoder(w).Encode(M{"choices": []M{{"message": M{"content": pack(reply)}, "finish_reason": "stop"}}})
			}))
			defer gateway.Close()
			model["url"] = gateway.URL
			run := func(b M) M {
				ctx, cancel := context.WithTimeout(withAuditModelState(context.Background()), 8*time.Second)
				defer cancel()
				rows := s.runStrictPlan(ctx, "owner", b, set, model, "", strictExecution{pipeline: true, persist: func(raw string, project func(M)) bool {
					snapshot := unpack(raw)
					if len(object(object(snapshot["section_checks"])["p0"])) > 0 && len(strictReceipts(snapshot, "p0")) > 0 {
						t.Error("credited pending evidence")
					}
					return true
				}})
				if len(rows) != 1 {
					t.Fatal("missing result")
				}
				return rows[0]
			}
			if got := run(first); pointFinished(got) || len(strictReceipts(first, "p0")) != 0 {
				t.Fatal("initial invalid response credited")
			}
			pending := unpack(pack(object(first["section_checks"])))
			record := object(object(pending["p0"])[openEvidenceKey])
			if (record == nil) != (why == "wrong-id") {
				t.Fatal("wrong hazard persistence", why)
			}
			next, _, _ := sharedFixture()
			next["points"] = first["points"]
			next["retry_base"] = pick(first, "points", "results")
			next["strict_retry"] = true
			next["resume_full_text"] = true
			next["section_checks"] = pending
			got := run(next)
			if why == "wrong-id" && got["verdict"] != "pass" {
				t.Fatal("foreign mark carried forward")
			}
			if why == "uncertainty" && (got["verdict"] != "doubt" || !flag(got, "synthesis_review_required")) {
				t.Fatal("uncertainty disappeared")
			}
			if why != "wrong-id" && why != "uncertainty" && (pointFinished(got) || strictComplete(object(object(next["coverage"])["rule_review"]))) {
				t.Fatalf("lost previous counterexample: %s", str(got, "verdict"))
			}
			if calls.Load() != 2 {
				t.Fatal("wrong number of calls")
			}
		})
	}
}

func TestSharedHazardBinding(t *testing.T) {
	b, set, m := sharedFixture()
	p, _, _ := sharedTestPlan(&Server{}, b, set, m)
	a := p.points["p0"].full
	a.hazards = map[int]byte{0: 'U', 12: 'C'}
	saved := unpack(pack(a.openEvidence()))
	other := p.points["p1"].full
	if !other.restoreHazards(saved) || len(other.hazards) != 0 {
		t.Fatal("constraints crossed points")
	}
	a.hazards = nil
	if !a.restoreHazards(saved) || a.hazards[0] != 'U' || a.hazards[12] != 'C' {
		t.Fatal("valid constraint lost")
	}
	saved["marks"] = strings.Repeat("-", len(a.sources))
	if a.restoreHazards(saved) {
		t.Fatal("accepted altered marks")
	}
	m["temperature"] = 0.9
	altered, _, _ := sharedTestPlan(&Server{}, b, set, m)
	fresh := altered.points["p0"].full
	if !fresh.restoreHazards(saved) || len(fresh.hazards) != 0 {
		t.Fatal("stale model binding reused")
	}
}

func TestSharedStreamLimits(t *testing.T) {
	b, set, m := sharedFixture()
	// Keep 16,384 input characters, while 2,800 usable output tokens fall below the required 2,992.
	m["context_window"], m["max_tokens"] = 21984, 5600
	s := &Server{}
	ordinary, _, _ := sharedTestPlan(s, b, set, m)
	m["text_protocol"] = textStream
	stream, _, _ := sharedTestPlan(s, b, set, m)
	if ordinary.points["p0"].full == nil || stream.points["p0"].full != nil {
		t.Fatal("streaming must reserve half the output budget for thinking")
	}
	r := synthesisRequest{prompt: "核对", payload: M{"text": strings.Repeat("甲", synthesisBudget(m, "核对")-70)}}
	if !r.fits(m) || r.fitsShared(m) {
		t.Fatal("lost streaming retry margin")
	}
	stale := M{"shared_evidence": M{"contract_units": 4}}
	copyStrictProgress(stale, M{})
	if _, ok := stale["shared_evidence"]; ok {
		t.Fatal("stale projection")
	}
}

func TestSharedLengthResume(t *testing.T) {
	b, set, m := sharedFixture()
	b["points"] = maps(b["points"])[:1]
	m["text_protocol"], m["max_concurrency"], m["max_retries"] = textStream, 1, 1
	s := &Server{}
	var fullCalls, parts, finals, received atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		var packet M
		if json.NewDecoder(req.Body).Decode(&packet) != nil || !flag(packet, "stream") {
			t.Error("invalid protocol")
			return
		}
		messages := maps(packet["messages"])
		body := unpack(str(messages[len(messages)-1], "content"))
		var reply M
		reason := "stop"
		switch {
		case body["shared_evidence_version"] != nil:
			reply, _ = sharedTestReply(body)
			if fullCalls.Add(1) == 1 {
				object(reply["group_checks"])["1"] = "C1 U2"
				delete(reply, "batch_notes")
			} else {
				reason = "length"
			}
		case body["task"] == "strict_review":
			parts.Add(1)
			received.Add(int32(len(maps(body["units"]))))
			checks := M{}
			for i := range maps(body["groups"]) {
				checks[groupLetter(i)] = "N"
			}
			if num(body, "first_unit", 0)+num(body, "unit_count", 0) == 145 {
				n := len(checks) - 1
				delete(checks, groupLetter(n))
				checks[sourceAlias(n, 0)] = "S"
			}
			reply = M{"batch_id": body["batch_id"], "results": []M{{"point_ref": "r1", "checks": checks, "reason": "已核对该批原文。"}}}
		case body["task"] == "strict_synthesis":
			finals.Add(1)
			raw := maps(body["evidence"])
			if len(raw) < 3 || !flag(raw[0], "conflict") || !flag(raw[1], "uncertain") || !flag(raw[len(raw)-1], "contract") {
				t.Error("earlier C/U or contract missing on fallback")
				return
			}
			reply = M{"point_id": "p0", "review_id": body["review_id"], "verdict": "doubt", "reason": "仍有冲突", "reason_detail": "原文存疑，待核实。", "suggestion": "核实记录", "citations": []int{1, 2, len(raw)}}
		default:
			t.Error("unexpected task")
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, sseContent(pack(reply))+sseLine(M{}, reason)+sseDone)
	}))
	defer server.Close()
	m["url"] = server.URL
	run := func(b M) []M {
		ctx, cancel := context.WithTimeout(withAuditModelState(context.Background()), 10*time.Second)
		defer cancel()
		return s.runStrictPlan(ctx, "owner", b, set, m, "", strictExecution{pipeline: true, persist: func(_ string, project func(M)) bool { project(M{}); return true }})
	}
	rows := run(b)
	section := object(object(b["section_checks"])["p0"])
	if len(rows) != 1 || pointFinished(rows[0]) || fullCalls.Load() != 2 || parts.Load() != 0 || str(section, fullLimitKey) == "" || section[openEvidenceKey] == nil || len(strictReceipts(b, "p0")) > 0 {
		t.Fatal("overrun accepted or not recorded", fullCalls.Load(), parts.Load())
	}
	resumed, _, _ := sharedFixture()
	resumed["points"] = b["points"]
	resumed["section_checks"] = unpack(pack(b["section_checks"]))
	resumed["retry_base"] = pick(b, "points", "results")
	resumed["strict_retry"], resumed["resume_full_text"] = true, true
	rows = run(resumed)
	info := object(object(resumed["coverage"])["rule_review"])
	if fullCalls.Load() != 2 || received.Load() != 144 || parts.Load() < 2 || finals.Load() != 1 || len(rows) != 1 || rows[0]["verdict"] != "doubt" || !strictComplete(info) || len(object(resumed["section_checks"])) != 0 || num(object(info["shared_evidence"]), "direct_points", -1) != 0 {
		t.Fatalf("expected full window coverage after length; full=%d units=%d parts=%d finals=%d coverage=%v", fullCalls.Load(), received.Load(), parts.Load(), finals.Load(), info)
	}
	if !flag(rows[0], "synthesis_review_required") || !requiresGroupReview(resumed) {
		t.Fatal("viewing fewer rows after truncation lost the manual review warning")
	}
}

func TestSharedTemplateNeedsRelatedDelivery(t *testing.T) {
	for _, mode := range []string{"original", "scope-only", "actual", "contract-only"} {
		t.Run(mode, func(t *testing.T) {
			set := indexSample()
			set.compact, set.layered = true, true
			for i := range set.reviewFacts {
				set.reviewFacts[i].original.layered = true
			}
			set.index = buildEvidenceIndex(set, nil)
			if mode != "original" {
				set.index.locations = &sharedLocations{kinds: make([]string, 32)}
				set.index.requireDelivery = true
			}
			b := M{"point_id": "p", "batch": 1, "first": 0, "marks": "S" + strings.Repeat("N", 23) + "S" + strings.Repeat("N", 7), "reason": "已核各片", "citations": []M{{"index": 1}, {"index": 25}}}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				var packet M
				if json.NewDecoder(req.Body).Decode(&packet) != nil {
					t.Error("decode")
					return
				}
				messages := maps(packet["messages"])
				body := unpack(str(messages[len(messages)-1], "content"))
				evidence := maps(body["evidence"])
				if len(evidence) != 3 || flag(evidence[0], "scope_only") || !flag(evidence[1], "scope_only") || !flag(evidence[2], "contract") {
					t.Error("expected aligned evidence", len(evidence))
					return
				}
				refs := []int{2, 3}
				if mode == "actual" {
					refs = []int{1, 3}
				}
				if mode == "contract-only" {
					refs = []int{3}
				}
				reply := M{"review_id": body["review_id"], "point_id": "p", "verdict": "missing", "reason": "缺附件", "reason_detail": "请查阅原件。", "suggestion": "补充原件。", "citations": refs}
				json.NewEncoder(w).Encode(M{"choices": []M{{"message": M{"content": pack(reply)}, "finish_reason": "stop"}}})
			}))
			defer server.Close()
			model := M{"url": server.URL, "context_window": 65536, "max_tokens": 4096, "max_retries": 0, "timeout_sec": 4}
			row := (&Server{}).strictSynthesis(context.Background(), "owner", M{"id": "p"}, set, model, []M{b}, nil, nil)
			if (mode == "original" || mode == "actual") != (str(row, "verdict") == "missing") || ((mode == "scope-only" || mode == "contract-only") && pointFinished(row)) {
				t.Fatal(mode, row["verdict"], row["diagnostic_code"])
			}
		})
	}
}
