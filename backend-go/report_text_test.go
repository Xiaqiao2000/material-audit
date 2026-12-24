package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestReportTextFromGateway(t *testing.T) {
	const roleText = "保留用户自定义的职责正文。"
	const source = "一月两次，二月一次。"
	const reason = "二月仅巡检一次。"
	const action = "补交二月第二次巡检的记录。"
	for _, tc := range []struct {
		name, verdict, suggestion, quote, diagnostic string
		omitAction                                   bool
	}{
		{name: "通过可留空", verdict: "pass"},
		{name: "不适用可省略改法", verdict: "not_applicable", omitAction: true},
		{name: "缺项写清改法", verdict: "missing", suggestion: action},
		{name: "旧网关含建议和逐字引文", verdict: "pass", suggestion: "归档本期记录。", quote: source},
		{name: "缺项仍需改法", verdict: "missing", diagnostic: "invalid_result"},
		{name: "存疑仍需核实办法", verdict: "doubt", diagnostic: "invalid_result"},
		{name: "不符仍需改法", verdict: "fail", diagnostic: "invalid_result"},
		{name: "通过仍核对原文", verdict: "pass", quote: "并不存在的引文", diagnostic: "quote_mismatch"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var req struct{ Messages []M }
				if err := json.NewDecoder(r.Body).Decode(&req); err != nil || len(req.Messages) != 2 {
					http.Error(w, "invalid messages", 400)
					return
				}
				prompt := str(req.Messages[0], "content")
				if !strings.Contains(prompt, roleText) || !strings.Contains(prompt, "reason 用一句话") || !strings.Contains(prompt, "suggestion 返回空字符串") || !strings.Contains(prompt, "最多45个字") || !strings.Contains(prompt, "禁止建议补签或倒签") || strings.Contains(prompt, "也需写明下一步") {
					t.Errorf("gateway received conflicting report instructions")
				}
				citation := M{"index": 1}
				if tc.quote != "" {
					citation["quote"] = tc.quote
				}
				result := M{"point_id": "p", "verdict": tc.verdict, "reason": reason, "citations": []M{citation}}
				if !tc.omitAction {
					result["suggestion"] = tc.suggestion
				}
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(M{"choices": []M{{"message": M{"content": pack(result)}}}})
			}))
			defer server.Close()
			s := Server{}
			p := factPassage("巡检表", source, false)
			set := evidenceSet{files: []M{p.file}, passages: []passage{p}}
			model := M{"base_url": server.URL, "audit_role": M{"content": roleText}, "max_retries": 0}
			r := s.verifyPoint(context.Background(), "owner", M{"id": "p", "title": "巡检"}, set, model, "")
			if str(r, "diagnostic_code") != tc.diagnostic {
				t.Fatalf("got %s", str(r, "diagnostic_code"))
			}
			if tc.diagnostic != "" {
				if str(r, "verdict") != "incomplete" || str(r, "text_source") != "diagnostic" {
					t.Fatal("invalid response accepted")
				}
				return
			}
			if str(r, "verdict") != tc.verdict || str(r, "reason") != reason || str(r, "suggestion") != tc.suggestion || str(r, "text_source") != "model" {
				t.Fatal("verdict or report text changed")
			}
			refs := maps(r["citations"])
			if len(refs) != 1 || str(refs[0], "quote") != source {
				t.Fatal("verbatim evidence was lost")
			}
		})
	}
}

func TestReportWordingIsFirstGatewayResponseVerbatim(t *testing.T) {
	const source = "试运行收到巡检表。"
	firstReply := M{
		"point_id": "p", "verdict": "fail", "citations": []M{{"index": 1, "quote": source}, {"index": 2}},
		"reason":            "  一月未见回执。\n二月是否送达待核。　",
		"suggestion":        strings.Repeat("调取当期送达记录，", 6) + "与经办人核实。  ",
		"reason_detail":     "　表格记载“已发”。\n邮件标题是 \"A/B\"。 ",
		"suggestion_detail": " 🗂  调取归档副本。\n",
	}
	calls := 0
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		_ = json.NewEncoder(w).Encode(M{"choices": []M{{"message": M{"content": pack(firstReply)}}}})
	}))
	defer gateway.Close()
	s := Server{}
	p := factPassage("测试表", source, false)
	point := M{"id": "p", "category": "contradiction"}
	other := factPassage("收件登记", "试运行未收到巡检表。", false)
	set := evidenceSet{files: []M{p.file, other.file}, passages: []passage{p, other}}
	row := s.verifyPoint(context.Background(), "owner", point, set, M{"base_url": gateway.URL}, "")
	report := M{}
	summarizeResults(report, []M{row})
	persisted := unpack(pack(report))
	special := maps(persisted["cross_findings"])[0]
	result := maps(persisted["results"])[0]
	for _, item := range []M{result, special} {
		for _, key := range []string{"reason", "suggestion", "reason_detail", "suggestion_detail"} {
			if str(item, key) != str(firstReply, key) {
				t.Errorf("%s changed between gateway and stored report", key)
			}
		}
		if !flag(item, "reason_needs_expand") || !flag(item, "suggestion_needs_expand") || str(item, "text_source") != "model" {
			t.Error("missing display metadata")
		}
	}
	refs := maps(result["citations"])
	if calls != 1 || str(result, "verdict") != "fail" || len(refs) != 2 || str(refs[0], "quote") != source {
		t.Fatal("altered the verdict, citations, or issued another gateway call")
	}
}

func TestAdverseFindingSources(t *testing.T) {
	a := factPassage("记录", "巡检一次。", false)
	b := factPassage("汇总", "巡检两次。", false)
	c := factPassage("合同", "每月两次。", true)
	duplicate := factPassage("记录副本", a.text, false)
	a.file["sha256"], duplicate.file["sha256"] = "same", "same"
	evidence := []passage{a, b, c, duplicate, factPassage("记录", "同一文件第二行。", false)}
	for _, tc := range []struct {
		category, verdict string
		indices           []int
		want              string
	}{
		{"contradiction", "fail", []int{1}, "doubt"},
		{"contradiction", "fail", []int{1, 1}, "doubt"},
		{"contradiction", "missing", []int{1, 3}, "doubt"},
		{"跨材料矛盾", "fail", []int{1, 4}, "doubt"},
		{"contradiction", "fail", []int{1, 5}, "doubt"},
		{"contradiction", "fail", []int{1, 2}, "fail"},
		{"contradiction", "pass", []int{1}, "pass"},
		{"scope", "fail", []int{1, 2}, "doubt"},
		{"非合同项", "missing", []int{1}, "doubt"},
		{"合同履约", "fail", []int{1}, "doubt"},
		{"scope", "fail", []int{1, 3}, "fail"},
		{"timeline", "fail", []int{1}, "fail"},
		{"contradiction", "fail", []int{1, 99}, "incomplete"},
	} {
		p := M{"id": "p", "category": tc.category}
		raw := pack(M{"point_id": "p", "verdict": tc.verdict, "reason": "模拟判断", "suggestion": "请核对", "citations": tc.indices})
		row := checkedModelFinding(p, evidence, false, raw)
		if str(row, "verdict") != tc.want {
			t.Errorf("%+v: got %s", tc, str(row, "verdict"))
		}
		if tc.want == "doubt" {
			data := M{}
			summarizeResults(data, []M{row})
			if str(row, "text_source") != "diagnostic" || len(maps(row["citations"])) != len(tc.indices) || len(maps(data["cross_findings"]))+len(maps(data["non_contract_items"])) != 0 {
				t.Errorf("%+v: invalid diagnostic or summary", tc)
			}
		}
	}
}

func TestReportDiagnosesAreNotAttributedToTheModel(t *testing.T) {
	p := factPassage("测试表", "服务完成。", false)
	point := M{"id": "p"}
	raw := pack(M{"point_id": "p", "verdict": "pass", "reason": "已通过。", "suggestion": "", "citations": []M{{"index": 1}}})
	row := checkedModelFinding(point, []passage{p}, true, raw)
	if str(row, "verdict") != "doubt" || str(row, "text_source") != "diagnostic" || str(row, "diagnostic_code") != "contract_basis_unsubstantiated" {
		t.Fatal("contract citation validation shown as model wording")
	}
	if str(ruleFinding(M{"id": "p", "requires_contract_basis": true}, evidenceSet{}), "text_source") != "rule" {
		t.Fatal("rule diagnostic shown as model wording")
	}
}

func TestSpecialFindingsIncludeAction(t *testing.T) {
	for _, tc := range []struct{ category, key string }{{"contradiction", "cross_findings"}, {"scope", "non_contract_items"}} {
		data := M{}
		f := finding(M{"id": "p", "category": tc.category}, "fail", "rule", "", "问题", "改法", []M{{"index": 1}})
		f["reason_detail"], f["suggestion_detail"], f["suggestion_needs_expand"] = "完整依据", "完整步骤", true
		summarizeResults(data, []M{f})
		items := maps(data[tc.key])
		if len(items) != 1 || str(items[0], "reason") != "问题" || str(items[0], "suggestion") != "改法" || len(maps(items[0]["citations"])) != 1 ||
			str(items[0], "reason_detail") != "完整依据" || str(items[0], "suggestion_detail") != "完整步骤" || !flag(items[0], "suggestion_needs_expand") {
			t.Error("special finding missing facts, action or evidence")
		}
	}
}

func TestReportSentence(t *testing.T) {
	for _, tc := range []struct {
		text string
		want bool
	}{
		{"", false}, {"。", false}, {strings.Repeat("核", 44) + "。", true}, {strings.Repeat("核", 45) + "。", false},
		{"调取 2026.06 的登记表.xlsx。", true}, {"查邮件。查回执。", false}, {"查邮件；查回执", false},
		{"先查邮件\n再查回执", false}, {"核对台账…", false}, {"Some evidence. More here.", false},
		{"登记4人，实到待核。", true}, {"调取回执，", false},
	} {
		if reportSentence(tc.text) != tc.want {
			t.Errorf("reportSentence(%q) should return %t", tc.text, tc.want)
		}
	}
}
