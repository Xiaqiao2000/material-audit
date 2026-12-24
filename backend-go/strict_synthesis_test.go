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

func TestStrictSynthesisCrossFileEvidence(t *testing.T) {
	p := M{"id": "check", "category": "contradiction", "requires_contract_basis": true}
	summary := factPassage("总结", "汇总记载两次巡检。", false)
	detail := factPassage("台账", "明细只有一次。", false)
	detail.seg["text"] = strings.Repeat("甲", 800) + detail.text
	detail.start = 800
	contract := factPassage("约定", "每期巡检两次。", true)
	set := evidenceSet{files: []M{summary.file, detail.file}, contracts: []M{contract.file}, reviewStage: "pre_signature"}
	for i, v := range []passage{summary, summary, summary, detail, contract} {
		if i < 2 {
			v.seg = M{"id": []string{"intro", "other"}[i], "text": "背景"}
			v.text = "背景"
		}
		set.reviewFacts = append(set.reviewFacts, reviewFact{original: v, offset: i, summary: "摘要不能替代原文"})
	}
	batches := []M{
		{"batch": 1, "first": 0, "marks": "NUS", "reason": "总结称两次。", "citations": []M{{"index": 3}}},
		{"batch": 2, "first": 3, "marks": "CS", "reason": "明细与约定需对照。", "citations": []M{{"index": 2}}},
	}
	prior := M{"reason": "原判通过", "verdict": "pass", "citations": []M{{"quote": "旧引文"}}}
	before := pack([]any{prior, batches})
	for _, fault := range []string{"valid", "id", "point", "duplicate", "forged", "range", "no_detail", "unresolved", "no_conflict", "resolved", "too_small", "bad_batch", "cancelled", "retry_cancelled"} {
		t.Run(fault, func(t *testing.T) {
			var calls atomic.Int32
			gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				var envelope struct{ Messages []M }
				if err := json.NewDecoder(r.Body).Decode(&envelope); err != nil || len(envelope.Messages) != 2 {
					t.Error("invalid gateway envelope")
					return
				}
				prompt := str(envelope.Messages[0], "content")
				body := str(envelope.Messages[1], "content")
				task := unpack(body)
				refs := maps(task["evidence"])
				links := maps(task["batch_findings"])
				if str(task, "task") != "strict_synthesis" || str(task, "point_id") != "check" || str(task, "review_id") == "" ||
					!strings.Contains(prompt, stageInstruction("pre_signature")) || !strings.Contains(prompt, "合成审核职责") ||
					str(object(task["original_result"]), "reason") != "原判通过" || strings.Contains(body, "旧引文") || strings.Contains(body, "摘要不能替代原文") ||
					len(maps(task["file_inventory"])) != 3 || len(links) != 2 || str(links[1], "reason") != "明细与约定需对照。" ||
					pack(links[0]["citation_indices"]) != "[1]" || pack(links[1]["citation_indices"]) != "[3]" ||
					len(refs) != 4 || str(refs[0], "text") != summary.text || str(refs[1], "text") != detail.text || str(refs[2], "text") != contract.text ||
					!flag(refs[2], "contract") || !flag(refs[1], "conflict") || str(refs[3], "text") != "背景" {
					t.Error("incomplete synthesis payload")
					return
				}
				reply := M{"point_id": p["id"], "review_id": task["review_id"], "verdict": "fail", "reason": "次数不一致。", "reason_detail": "总结两次，明细一次。", "suggestion": "核对留存明细。", "citations": []int{1, 2, 3}}
				switch fault {
				case "id", "retry_cancelled":
					reply["review_id"] = "other"
				case "point":
					reply["point_id"] = "other"
				case "duplicate":
					reply["citations"] = []int{1, 2, 2, 3}
				case "forged":
					reply["citations"] = []M{{"index": 1}, {"index": 2, "quote": "明细有十次。"}, {"index": 3}}
				case "range":
					reply["citations"] = []int{1, 2, 3, 5}
				case "no_detail":
					delete(reply, "reason_detail")
				case "unresolved":
					reply["verdict"] = "pass"
				case "no_conflict", "resolved":
					reply["verdict"], reply["conflict_resolution"] = "pass", "统计期间不同。"
					if fault == "no_conflict" {
						reply["citations"] = []int{1, 3}
					}
				}
				_ = json.NewEncoder(w).Encode(M{"choices": []M{{"message": M{"content": pack(reply)}}}})
			}))
			defer gateway.Close()
			model := M{"url": gateway.URL, "max_retries": 0, "audit_role": M{"content": "合成审核职责"}}
			input := maps(unpack(pack(M{"batches": batches}))["batches"])
			switch fault {
			case "too_small":
				model["context_window"] = 1800
			case "bad_batch":
				input[1]["first"] = 2
			case "retry_cancelled":
				model["max_retries"] = 1
			}
			row := (&Server{}).strictSynthesis(context.Background(), "owner", p, set, model, input, prior, func() bool { return fault != "cancelled" && calls.Load() == 0 })
			wantCalls := int32(1)
			if fault == "too_small" || fault == "bad_batch" || fault == "cancelled" {
				wantCalls = 0
			}
			if calls.Load() != wantCalls {
				t.Errorf("unexpected calls: %d", calls.Load())
			}
			switch fault {
			case "valid":
				refs := maps(row["citations"])
				if str(row, "verdict") != "fail" || len(refs) != 3 || num(refs[1], "start", -1) != 800 || str(refs[1], "quote") != detail.text {
					t.Error("lost verified cross-file evidence")
				}
			case "resolved":
				if str(row, "verdict") != "pass" || !strings.Contains(str(row, "reason_detail"), "统计期间不同。") {
					t.Error("resolution not retained")
				}
			default:
				if str(row, "verdict") != "incomplete" {
					t.Error("unverified synthesis accepted")
				}
			}
		})
	}
	if pack([]any{prior, batches}) != before {
		t.Error("source mutated")
	}
}

func TestStrictSynthesisUniformEvidenceAndBudget(t *testing.T) {
	for _, test := range []struct{ mark, verdict, want, basis string }{
		{"S", "pass", "pass", ""}, {"N", "pass", "incomplete", ""}, {"N", "fail", "incomplete", ""},
		{"N", "doubt", "doubt", ""}, {"N", "missing", "missing", ""}, {"N", "not_applicable", "not_applicable", ""},
		{"S", "missing", "incomplete", "  "}, {"S", "missing", "missing", "清单明确标为未提交，其余记录是交付前的计划。"},
	} {
		t.Run(test.mark+"_"+test.verdict+"_"+test.want, func(t *testing.T) {
			source := factPassage("单份材料", strings.Repeat("甲", 800), false)
			set := evidenceSet{files: []M{source.file}}
			for i := 0; i < 10; i++ {
				v := source
				v.seg = M{"id": uid(), "text": v.text}
				set.reviewFacts = append(set.reviewFacts, reviewFact{offset: i, original: v})
			}
			batch := M{"batch": 1, "first": 0, "marks": strings.Repeat(test.mark, 10), "reason": "合成分批意见。", "citations": []M{}}
			if test.mark == "S" {
				batch["citations"] = []M{{"index": 10}}
			}
			gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var req struct{ Messages []M }
				if err := json.NewDecoder(r.Body).Decode(&req); err != nil || len(req.Messages) != 2 {
					t.Error("invalid request")
					return
				}
				task := unpack(str(req.Messages[1], "content"))
				refs := maps(task["evidence"])
				if len(refs) == 0 || str(refs[0], "text") != source.text || flag(refs[0], "scope_only") != (test.mark == "N") {
					t.Error("scope anchor mismatch")
				}
				if test.mark == "S" && (len(refs) >= 10 || len(refs)+num(task, "omitted_related", 0) != 10) {
					t.Error("optional evidence budget not reported")
				}
				reply := M{"review_id": task["review_id"], "point_id": "check", "verdict": test.verdict, "reason": "合成判断。", "reason_detail": "合成说明。", "suggestion": "核实原文。", "citations": []M{{"index": 1}}, "missing_basis": test.basis}
				_ = json.NewEncoder(w).Encode(M{"choices": []M{{"message": M{"content": pack(reply)}}}})
			}))
			defer gateway.Close()
			row := (&Server{}).strictSynthesis(context.Background(), "owner", M{"id": "check"}, set, M{"url": gateway.URL, "context_window": 4096, "max_tokens": 1024, "max_retries": 0}, []M{batch}, nil, nil)
			if str(row, "verdict") != test.want {
				t.Errorf("got %s want %s", str(row, "verdict"), test.want)
			}
			if test.want != "incomplete" {
				detail := str(row, "reason_detail")
				if strings.Contains(detail, "【系统说明】") != (test.mark == "S") || strings.Contains(detail, "【范围说明】") != (test.mark == "N") ||
					!strings.Contains(detail, "合成说明。") || !strings.Contains(detail, test.basis) {
					t.Error("missing original reason, limitation or direct evidence explanation")
				}
			}
		})
	}
}
