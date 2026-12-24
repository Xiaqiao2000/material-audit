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

func TestReadingRepairSparseResumeAndSnapshot(t *testing.T) {
	set := testReadingSet("开头", strings.Repeat("甲", 800)+strings.Repeat("乙", 800)+"尾", "结束")
	model := baseModel()
	files := planReading(set, model)
	f := files[0]
	b := f.batches[0]
	b.first = 17
	body := M{"review_version": sharedReviewVersion, "model": model, "review_stage": "standard"}
	rows := []M{
		{"index": 1, "summary": "开始", "quote": "开头"},
		{"index": 2, "summary": "首片", "quote": "甲"},
		{"index": 3, "summary": "中间", "quote": "非原文"},
		{"index": 4, "summary": "末片", "quote": "尾"},
		{"index": 5, "summary": "完成", "quote": "结束"},
	}
	reply := M{"batch_id": b.id, "reviews": rows}
	parts, err := b.readingParts(reply)
	if err == nil || len(parts) != 5 || parts[2].summary != "" || parts[3].offset != 20 {
		t.Fatal("bad quote or wrong absolute offset")
	}
	saved := b.receipt(parts)
	saved["first_unit"] = b.first
	saved["reading_stamp"] = b.readingStamp(saved, body)
	old := merge(unpack(pack(body)), M{"review_version": indexedReviewVersion})
	if b.checkedReading(unpack(pack(saved)), body) == nil || b.checkedReading(saved, old) != nil {
		t.Fatal("sparse receipt must be bound to the new protocol")
	}
	for _, change := range []func(M){
		func(m M) { maps(m["reviews"])[0]["summary"] = "篡改" },
		func(m M) { maps(m["reviews"])[0]["index"] = 2 },
		func(m M) { maps(m["reviews"])[1]["start"] = 1 },
		func(m M) { m["first_unit"] = 0 },
		func(m M) { m["reading_stamp"] = "" },
	} {
		changed := unpack(pack(saved))
		change(changed)
		if b.checkedReading(changed, body) != nil {
			t.Fatal("corrupt or misaligned partial checkpoint accepted")
		}
	}
	for _, incompatible := range []M{{"model": M{"id": "other"}}, {"review_stage": "post_signature"}} {
		if b.checkedReading(saved, merge(unpack(pack(body)), incompatible)) != nil {
			t.Fatal("changed run reused the receipt")
		}
	}
	if f.replaceReading(b, nil, saved) != 4 {
		t.Fatal("wrong number of reusable pieces")
	}
	coverage := readingCoverage(files, true)
	progress := M{"review_unit": "unit", "total_points": 1, "checked_pairs": 5, "total_pairs": 5, "synthesized_points": 1,
		"synthesis_state": "complete", "rule_review_state": "complete", "total_segments": 3, "reviewed_segments": 2}
	if str(coverage, "state") != "incomplete" || num(coverage, "reviewed_segments", -1) != 2 ||
		pack(maps(coverage["files"])[0]["pending_ranges"]) != `["2"]` || !readingCanAdvance(coverage, progress, true) ||
		readingCanAdvance(coverage, M{}, false) || readingCanAdvance(M{}, M{}, true) {
		t.Fatal("split paragraph counted as complete or a run without usable receipts advanced")
	}
	if !flag(progress, "reading_failed") || submittable(Operation{Status: "partial_success", Body: pack(progress)}) {
		t.Fatal("continued rules let a missing piece bypass submission checks")
	}
	ordered := b.orderedReading(saved)
	gap := ordered[2]
	if gap.offset != 19 || gap.summary != "" || gap.original.text != strings.Repeat("乙", 800) ||
		gap.source.text != gap.original.text || gap.source.start != 800 || ordered[3].source.start != 1600 {
		t.Fatal("lost original or fabricated evidence for missing slice")
	}
	if allMissing := b.orderedReading(nil); len(allMissing) != 5 || allMissing[4].offset != 21 || allMissing[4].summary != "" {
		t.Fatal("an entirely missing batch shifted later offsets")
	}
	body["text_checks"], body["points"], body["strict_started"] = M{b.id: saved}, []M{{"id": "p"}}, true
	body["point_batches"] = M{"p": M{"one": M{"first": b.first, "marks": "SSNCS"}}}
	seg := M{"id": "1"}
	addReadingReceipts(M{"items": []M{seg}}, body, "example")
	visible := maps(seg["review_parts"])
	if len(visible) != 2 || num(visible[1], "start", 0) != 1600 || str(maps(visible[1]["point_checks"])[0], "status") != "conflict" {
		t.Fatal("snapshot included fabricated evidence or shifted a point classification")
	}
	rows[2]["quote"] = "乙"
	whole, ok := b.validate(reply)
	if !ok {
		t.Fatal("valid reply rejected")
	}
	receipt := b.receipt(whole)
	f.replaceReading(b, saved, receipt)
	complete := readingCoverage(files, true)
	if str(complete, "state") != "complete" || !readingCanAdvance(complete, progress, false) || flag(progress, "reading_failed") {
		t.Fatal("replacing the sparse receipt double-counted an accepted slice")
	}
	receipt["first_unit"] = b.first
	receipt["reading_method"] = "local"
	receipt["reading_stamp"] = b.readingStamp(receipt, body)
	if b.checkedReading(receipt, body) != nil || b.checkedReading(receipt, old) != nil {
		t.Fatal("local extraction accepted as a model checkpoint")
	}
	body["text_checks"] = M{b.id: receipt}
	seg = M{"id": "1"}
	addReadingReceipts(M{"items": []M{seg}}, body, "example")
	if str(maps(seg["review_parts"])[0], "reading_method") != "local" {
		t.Fatal("local provenance lost on snapshot")
	}
	delete(receipt, "reading_method")
	if b.checkedReading(receipt, body) != nil {
		t.Fatal("removed local provenance must invalidate its stamp")
	}
}

func TestReadingRepairBoundariesAndDuplicates(t *testing.T) {
	set := testReadingSet("首行", "☑已验 ☐未验", strings.Repeat("乙", 121), "末行")
	set.passages[1].seg["locator_meta"] = M{"checkboxes": []M{{"offset": 0, "state": "checked"}, {"offset": 4, "state": "unchecked"}}}
	b := planReading(set, baseModel())[0].batches[0]
	one := M{"index": 1, "summary": "首行", "quote": "首行"}
	good := M{"index": 2, "summary": "已验", "quote": "☑已验", "selections": "10"}
	tail := M{"index": 4, "summary": "末行", "quote": "末行"}
	for _, bad := range [][]M{
		{good, good, good},
		{merge(unpack(pack(good)), M{"selections": "01"})},
		{merge(unpack(pack(good)), M{"quote": "已验"})},
		{merge(unpack(pack(good)), M{"summary": strings.Repeat("字", 241)})},
		{{"index": 2, "summary": "缺勾选", "quote": "☑已验"}},
	} {
		rows := append([]M{one, {"index": 3, "summary": "过长", "quote": strings.Repeat("乙", 121)}, tail}, bad...)
		reply := M{"batch_id": b.id, "reviews": rows}
		parts, err := b.readingParts(reply)
		if err == nil || parts[1].summary != "" || parts[2].summary != "" || len(maps(b.receipt(parts)["reviews"])) != 2 {
			t.Fatal("bad index, selection, quote or summary was admitted")
		}
		if _, ok := b.validate(reply); ok {
			t.Fatal("legacy complete validation was weakened")
		}
	}
	for _, reply := range []M{
		{"batch_id": "other", "reviews": []M{one}},
		{"batch_id": b.id, "reviews": []any{one, nil}},
		{"batch_id": b.id, "reviews": []M{one, {"index": 5}}},
		{"batch_id": b.id, "reviews": []M{one, {"index": 1.5}}},
	} {
		if parts, err := b.readingParts(reply); err == nil || parts != nil {
			t.Fatal("ambiguous or unbound envelope yielded usable receipts")
		}
	}
}

func TestReadingRepairRestoresTableContext(t *testing.T) {
	set := groupedRows(6, "docx_paragraph")
	model := groupReadingModel()
	set.passages[0].seg["text"] = "逐项检查记录"
	for i, p := range set.passages[1:] {
		p.seg["_table_context"] = M{"id": "form", "kind": "form", "row": i + 1, "headers": []string{strings.Repeat("原始列名", 36)}}
	}
	files := planReading(set, model)
	fitGroupReading(files, nil, model)
	compactReadingHeaders(files)
	b := files[0].batches[0]
	frozen := pack(b.input)
	if len(b.units) != 6 || !b.sharedHeaders || num(object(maps(b.input["units"])[3]["table"]), "headers_from", 0) != 2 {
		t.Fatal("invalid compact table fixture")
	}
	facts := make([]reviewFact, 6)
	for _, i := range []int{0, 1, 2, 4} {
		facts[i].summary = "已核"
	}
	got, slots := b.missingReading(facts)
	rows := maps(got.input["units"])
	if pack(slots) != "[3,5]" || len(rows) != 2 || got.id == b.id || got.id == "" || str(rows[0], "context") != "逐项检查记录" ||
		object(rows[0]["table"])["headers"] == nil || num(object(rows[1]["table"]), "headers_from", 0) != 1 ||
		num(object(rows[1]["table"]), "row", 0) != 5 || pack(b.input) != frozen {
		t.Fatal("repair lost or mutated the header, source row, or adjacent context")
	}
	same, _ := b.missingReading(facts)
	if pack(same.input) != pack(got.input) {
		t.Fatal("resume did not recreate the same frozen subset")
	}
	// A nominally identical table with a changed mapping must never inherit
	// a receipt, even if an older table planner used the same short batch ID.
	body := M{"review_version": sharedReviewVersion, "model": model, "points": []M{{"code": "R-A01", "title": "核心验收文档"}}}
	if localReading(b, body) != nil {
		t.Fatal("an unrelated rule with a matching title was locally approved")
	}
	local := extractReading(b, body)
	if str(local, "reading_method") != "local" || b.checkedReading(local, body) != nil || len(maps(local["reviews"])) != 6 {
		t.Fatal("local reading became a reusable model receipt")
	}
	if facts, ok := b.validate(local); !ok || facts[3].original.text != b.units[3].source.text {
		t.Fatal("local extraction did not retain verifiable anchored originals")
	}
	approved, err := b.readingFact(1, M{"summary": "原表", "quote": b.units[1].source.text})
	if err != nil {
		t.Fatal(err)
	}
	saved := b.receipt([]reviewFact{{}, approved})
	saved["first_unit"] = b.first
	saved["reading_stamp"] = b.readingStamp(saved, body)
	changed := b
	changed.input = unpack(frozen)
	object(maps(changed.input["units"])[1]["table"])["headers"] = []string{"已变化"}
	if b.checkedReading(saved, body) == nil || changed.checkedReading(saved, body) != nil {
		t.Fatal("receipt binding missed a change in original table headers")
	}
}

func TestReadingRepairGateway(t *testing.T) {
	for _, mode := range []string{"repair", "resume", "legacy", "cancel", "payment", "gateway", "duplicate-key"} {
		t.Run(mode, func(t *testing.T) {
			set := testReadingSet("开头", "待补引文", "☑已验 ☐未验", "重复号", "收尾", "漏项")
			set.passages[2].seg["locator_meta"] = M{"checkboxes": []M{{"offset": 0, "state": "checked"}, {"offset": 4, "state": "unchecked"}}}
			model := baseModel()
			b := planReading(set, model)[0].batches[0]
			ctx, cancel := context.WithCancel(withAuditModelState(context.Background()))
			defer cancel()
			var calls, commits atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var req M
				if json.NewDecoder(r.Body).Decode(&req) != nil {
					t.Error("invalid request")
					return
				}
				n := calls.Add(1)
				batch := unpack(str(maps(req["messages"])[1], "content"))
				units := maps(batch["units"])
				want := []int{0, 1, 2, 3, 4, 5}
				if n > 1 && mode != "legacy" && mode != "duplicate-key" {
					want = []int{1, 2, 3, 5}
					if n == 3 && mode == "resume" {
						want = []int{2}
					}
					if commits.Load() != n-1 || str(batch, "batch_id") == b.id {
						t.Error("retry was not bound to a new subset after a durable checkpoint")
					}
				}
				if len(units) != len(want) {
					t.Errorf("call %d got %d rows; expected %d", n, len(units), len(want))
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				if n == 2 && mode == "payment" {
					w.WriteHeader(http.StatusPaymentRequired)
					return
				}
				if n == 2 && mode == "gateway" {
					w.WriteHeader(http.StatusServiceUnavailable)
					return
				}
				var reviews []M
				for i, u := range units {
					src := b.units[want[i]].source
					if str(u, "text") != src.text || num(u, "index", 0) != i+1 || num(u, "checkbox_count", 0) != len(selectionSequence(src)) {
						t.Error("wrong source, index, or selection count")
					}
					row := M{"index": i + 1, "summary": "合成核验", "quote": src.text, "selections": selectionSequence(src)}
					if n == 1 {
						switch i {
						case 1:
							row["quote"] = "错误引文"
						case 2:
							row["selections"] = "01"
						case 3:
							reviews = append(reviews, row)
						case 5:
							continue
						}
					} else if mode == "resume" && n == 2 && want[i] == 2 {
						row["quote"] = "已验"
					}
					reviews = append(reviews, row)
				}
				raw := pack(M{"batch_id": batch["batch_id"], "reviews": reviews})
				if mode == "duplicate-key" && n == 1 {
					raw = strings.Replace(raw, `"index":1`, `"index":1,"index":1`, 1)
				}
				_ = json.NewEncoder(w).Encode(M{"choices": []M{{"message": M{"content": raw}}}})
			}))
			defer server.Close()
			model["url"] = server.URL
			if mode == "payment" {
				model["max_retries"] = 2
			}
			body := M{"review_version": sharedReviewVersion, "model": model}
			var saved M
			commit := func(receipt M) bool {
				n := commits.Add(1)
				if got := len(maps(receipt["reviews"])); n == 1 && got != 2 || n == 2 && got != 5 {
					t.Errorf("checkpoint %d has %d accepted rows", n, got)
				}
				receipt["first_unit"] = b.first
				receipt["reading_stamp"] = b.readingStamp(receipt, body)
				saved = b.checkedReading(unpack(pack(receipt)), body)
				if saved == nil {
					t.Fatal("cannot restore sparse receipt")
				}
				if mode == "cancel" {
					cancel()
					return false
				}
				return true
			}
			if mode == "legacy" {
				commit = nil
			}
			review := func() (M, string) {
				return (&Server{}).reviewBatch(ctx, "synthetic", model, b, true, func() bool { return ctx.Err() == nil }, saved, commit)
			}
			got, message := review()
			if mode == "cancel" || mode == "payment" || mode == "gateway" {
				if calls.Load() != map[string]int32{"cancel": 1, "payment": 2, "gateway": 2}[mode] ||
					message == "" || got != nil || saved == nil || auditModelStopped(ctx) != (mode == "payment") {
					t.Fatal("stop/retry budget or preceding progress not preserved")
				}
				return
			}
			if calls.Load() != 2 {
				t.Fatal("wrong retry budget")
			}
			if mode == "resume" {
				if message == "" || got != nil || commits.Load() != 2 || b.orderedReading(saved)[2].summary != "" {
					t.Fatal("exhausted batch did not preserve exactly its five verified rows")
				}
				got, message = review()
				if calls.Load() != 3 {
					t.Fatal("resume repeated an already verified request")
				}
			}
			if mode == "duplicate-key" && commits.Load() != 0 {
				t.Fatal("strict JSON duplicate key yielded a partial checkpoint")
			}
			facts, ok := b.validate(got)
			if !ok || message != "" || len(facts) != 6 || facts[2].source.text != "☑已验 ☐未验" || facts[5].offset != 5 {
				t.Fatal("merged result is not a complete batch", message)
			}
		})
	}
}

func TestReadingPaymentStopKeepsOnlyVerifiedProgress(t *testing.T) {
	b := planReading(testReadingSet(strings.Repeat("甲", 800)+"尾"), baseModel())[0].batches[0]
	parts, err := b.readingParts(M{"batch_id": b.id, "reviews": []M{{"index": 2, "summary": "已核尾部", "quote": "尾"}}})
	if err == nil {
		t.Fatal("invalid split fixture")
	}
	for _, tt := range []struct {
		stage  string
		checks M
		want   string
	}{
		{"reading", M{}, "failed"},
		{"reading", M{b.id: M{"reviews": []M{}}}, "failed"},
		{"reading", M{b.id: b.receipt(parts)}, "partial_success"},
		{"table_mapping", M{b.id: b.receipt(parts)}, "failed"},
		{"table_evidence", M{b.id: b.receipt(parts)}, "failed"},
		{"verifying", M{b.id: b.receipt(parts)}, "failed"},
		{"synthesizing", M{b.id: b.receipt(parts)}, "failed"},
	} {
		m := M{"stage": tt.stage, "reviewed_segments": 0}
		body := M{"review_version": sharedReviewVersion, "text_checks": tt.checks, "points": []M{{"id": "p"}}, "coverage": M{"state": "incomplete", "reviewed_segments": 0, "total_segments": 1}}
		frozen := pack(tt.checks)
		interruptedReading(m, body, paymentStopMessage)
		readingCanAdvance(object(body["coverage"]), m, len(tt.checks) > 0)
		if got := modelStopStatus(unpack(pack(m))); got != tt.want || frozen != pack(body["text_checks"]) || submittable(Operation{Status: got, Body: pack(m)}) {
			t.Fatalf("stage %s status %s want %s, invalid submission or receipt", tt.stage, got, tt.want)
		}
		if tt.want == "partial_success" {
			row := maps(body["results"])[0]
			if num(m, "reviewed_units", 0) != 1 || num(m, "reviewed_segments", -1) != 0 || str(row, "verdict") != "incomplete" || str(row, "diagnostic_code") != "text_incomplete" || !strings.Contains(str(row, "reason"), "402") {
				t.Fatal("partial receipt advanced a segment or lost the payment reason")
			}
		}
	}
}
