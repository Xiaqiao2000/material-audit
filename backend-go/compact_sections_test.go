package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"unicode/utf8"
)

func compactSectionRows(count int) []M {
	var rows []M
	for i := 0; i < count; i++ {
		row := M{"file": 1 + i/30, "unit": i + 101, "group": i/5 + 1, "text": "第" + strconv.Itoa(i+1) + "行 ☑通过 ☐未通过",
			"table": M{"kind": "form", "id": "T1", "row": i + 3, "headers": []any{"第1列", "第2列", strings.Repeat("服务内容、对象、要求和时间", 25)}}}
		if i%13 == 0 {
			row["conflict"] = true
		}
		if i%16 == 0 {
			row["uncertain"] = true
		}
		rows = append(rows, row)
	}
	return rows
}

func TestCompactSectionHeaderPacking(t *testing.T) {
	rows := compactSectionRows(60)
	model := M{"context_window": 10300, "max_tokens": 1800}
	base := M{"point_id": "p", "task": "strict_synthesis_section"}
	before := pack(rows)
	old := sectionPlan(rows, model, sectionPrompt, base, true)
	base["review_version"] = compactReviewVersion
	parts := sectionPlan(rows, model, sectionPrompt+crossCheckPrompt, base, true)
	var seen []M
	for _, part := range parts {
		seen = append(seen, part...)
		if len(part) == 0 {
			t.Fatal("empty section")
		}
	}
	if pack(seen) != before || pack(rows) != before || len(parts) >= len(old) {
		t.Fatalf("missing reduction or evidence %d -> %d", len(old), len(parts))
	}
	t.Logf("same 60 table rows and 2 files, sections %d -> %d", len(old), len(parts))
}

func TestCompactSectionRepairRebindsHeaders(t *testing.T) {
	var calls atomic.Int32
	rows := compactSectionRows(5)
	before := pack(rows)
	var first string
	gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Messages []M }
		if json.NewDecoder(r.Body).Decode(&req) != nil || len(req.Messages) != 2 {
			t.Error("messages")
			return
		}
		n := calls.Add(1)
		task := unpack(str(req.Messages[1], "content"))
		reply := pick(task, "point_id", "section", "review_id")
		reply["facts"] = "对照末次检查情况。"
		claims := M{}
		e := maps(task["evidence"])
		if !strings.Contains(str(req.Messages[0], "content"), headingPrompt) {
			t.Error("header rule missing")
		}
		if n == 1 {
			first = str(task, "review_id")
			if len(e) != 5 {
				t.Error("first count")
				return
			}
		} else if n == 2 {
			if len(e) != 2 || num(e[0], "unit", 0) != 102 || num(e[1], "unit", 0) != 105 || str(task, "review_id") == first {
				t.Error("repair identity or gap selection")
				return
			}
		} else {
			t.Error("unexpected call")
			return
		}
		for i, row := range e {
			grid := object(row["table"])
			if i == 0 && grid["headers"] == nil || i > 0 && (grid["headers"] != nil || num(grid, "headers_from", 0) != num(e[0], "unit", 0)) {
				t.Error("header missing or stale")
			}
			if num(row, "slot", 0) != i+1 || str(row, "text") != str(rows[num(row, "unit", 0)-101], "text") {
				t.Error("wrong slot or text")
			}
			if n != 1 || i != 1 && i != 4 {
				claims[strconv.Itoa(i+1)] = " K "
			}
		}
		if utf8.RuneCountInString(str(req.Messages[1], "content")) > synthesisBudget(M{"context_window": 12000, "max_tokens": 1600}, str(req.Messages[0], "content")) {
			t.Error("oversized request")
		}
		reply["checks"] = claims
		_ = json.NewEncoder(w).Encode(M{"choices": []M{{"message": M{"content": pack(reply)}}}})
	}))
	defer gw.Close()
	m := M{"url": gw.URL, "model_id": "fake", "max_retries": 1, "context_window": 12000, "max_tokens": 1600}
	input := M{"review_version": compactReviewVersion, "point_id": "p", "section": 1, "evidence": rows}
	chk := sectionProgress{cache: M{}}
	chk.save = func(key string, rec M) bool { chk.cache[key] = unpack(pack(rec)); return true }
	var src []passage
	for _, row := range rows {
		src = append(src, factPassage("a", str(row, "text"), false))
	}
	for i := 0; i < 2; i++ {
		replies, err := (&Server{}).sectionReceipt(context.Background(), "test", m, sectionPrompt, input, src, nil, chk, &evidenceIndex{})
		if err != nil || len(replies) != 2 || pack(replies[0]["checked_units"]) != "[101,103,104]" || pack(replies[1]["checked_units"]) != "[102,105]" {
			t.Fatalf("incomplete %v", err)
		}
		if calls.Load() != 2 || pack(rows) != before {
			t.Fatal("checkpoint reissued or original mutated")
		}
	}
}

func TestCompactInlineTableLocations(t *testing.T) {
	const n = 60
	text := func(i int) string { return "检查" + strconv.Itoa(i) + " ☐通过 ☑异常" }
	set, batches := synthesisFixture(n, 5, text, true)
	set.compact = true
	// Even the second row is required: keep it in place and retain its
	// independent uncertainty, instead of relying on optional group context.
	refs := maps(batches[0]["citations"])
	refs = append(refs[:1:1], append([]M{{"index": 2, "class": "U"}}, refs[1:]...)...)
	batches[0]["citations"] = refs
	for i, src := range set.index.units {
		src.payload["table"] = M{"id": "t1", "kind": "ledger", "row": i + 1, "cells": [][3]int{{1, 0, 3}, {2, 4, 7}}}
	}
	var calls atomic.Int32
	var original, method atomic.Value
	gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Messages []M }
		if json.NewDecoder(r.Body).Decode(&req) != nil || len(req.Messages) != 2 {
			t.Error("wire")
			return
		}
		payload := unpack(str(req.Messages[1], "content"))
		if str(payload, "task") != "strict_synthesis" {
			t.Error("unexpected re-reading of table")
			w.WriteHeader(400)
			return
		}
		reply := pick(payload, "review_id", "point_id")
		delete(payload, "review_id")
		if calls.Add(1) == 1 {
			original.Store(pack(payload))
			method.Store(str(req.Messages[0], "content"))
		} else {
			if !strings.Contains(str(req.Messages[0], "content"), locationPrompt) {
				t.Error("location convention missing")
			}
			for _, row := range maps(payload["evidence"]) {
				at, _ := row["loc"].([]any)
				if len(at) != 3 || row["unit"] == nil || row["contract"] == nil || row["table"] == nil {
					t.Error("incomplete row")
					return
				}
				row["batch"], row["start"], row["position"] = at[0], at[1], at[2]
				delete(row, "loc")
			}
			if pack(payload) != original.Load().(string) {
				t.Error("an original, flag, location, or cell changed")
			}
		}
		merge(reply, M{"verdict": "doubt", "reason": "核对记录。", "reason_detail": "表中有疑点。", "suggestion": "请核实。", "citations": []int{1, 2, 31, n}})
		_ = json.NewEncoder(w).Encode(M{"choices": []M{{"message": M{"content": pack(reply)}}}})
	}))
	defer gw.Close()
	model := M{"url": gw.URL, "context_window": 100000, "max_tokens": 2048, "max_retries": 0}
	for trial := 0; trial < 2; trial++ {
		if trial == 1 {
			// The canonical request would now exceed capacity by 400 characters.
			model["context_window"] = 2048 + 128 + utf8.RuneCountInString(method.Load().(string)) + utf8.RuneCountInString(original.Load().(string)) - 400
		}
		got := (&Server{}).strictSynthesis(withAuditModelState(context.Background()), "u", M{"id": "p"}, set, model, batches, nil, nil)
		if !pointFinished(got) || len(maps(got["citations"])) != 4 || int(calls.Load()) != trial+1 {
			t.Fatalf("trial %d: %s, %d calls", trial, str(got, "diagnostic_code"), calls.Load())
		}
	}
}
