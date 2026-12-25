package main

import (
	"strings"
	"testing"
)

func TestRule1225DefaultTemplateAndPromptGuidance(t *testing.T) {
	templates := contractPromptTemplates()
	if len(templates) < 4 || str(templates[0], "id") != "delivery" || !flag(templates[0], "default") {
		t.Fatalf("expected delivery as first default template, got %v", templates[0])
	}
	content := str(templates[0], "content")
	for _, must := range []string{"人数", "每班", "review_tier", "mandatory", "conditional", "review_needed", "reference", "中文数字", "人员纪律"} {
		if !strings.Contains(content, must) {
			t.Errorf("default delivery prompt missing required guidance %q", must)
		}
	}
	// Custom template & general/maintenance templates remain available.
	by := byID(templates)
	for _, id := range []string{"delivery", "general", "maintenance", "custom"} {
		if by[id] == nil {
			t.Errorf("missing expected builtin template %q", id)
		}
	}
	// Legacy snapshot remains byte-identical.
	legacy := frozenContractPrompt(M{})
	if !flag(legacy, "legacy") || digest([]byte(str(legacy, "system_prompt"))) != "cef11ceeaf317aea83c03d716b59ecc084af582b98e2e30de9bddbffc58cc236" {
		t.Fatalf("legacy prompt hash changed unexpectedly")
	}
}

func TestRule1225CitationSupportGuards(t *testing.T) {
	cases := []struct {
		name     string
		quote    string
		standard string
		wantOK   bool
		wantCode string
	}{
		{
			name:     "chinese_numeral_headcount_supported",
			quote:    "乙方须安排两名驻场运维工程师，每班不少于一人，保障核心系统稳定。",
			standard: "驻场运维工程师不少于2名，每班不少于1人。",
			wantOK:   true,
		},
		{
			name:     "chinese_numeral_range_and_bounds_supported",
			quote:    "项目组配备三至五名专职工程师，节假日重保期间每班增派二人。",
			standard: "项目组配备3至5名专职工程师，重保期间每班增派2人。",
			wantOK:   true,
		},
		{
			name:     "quarterly_implies_unit_1",
			quote:    "乙方应每季度提供巡检报告。",
			standard: "每季度提交1份巡检报告。",
			wantOK:   true,
		},
		{
			name:     "fabricated_number_rejected",
			quote:    "乙方应每季度提供巡检报告。",
			standard: "每季度提交3份巡检报告，并在5个工作日内归档。",
			wantOK:   false,
			wantCode: "unsupported_number",
		},
		{
			name:     "fabricated_headcount_rejected",
			quote:    "乙方须安排驻场工程师负责日常运维。",
			standard: "驻场工程师不少于3名。",
			wantOK:   false,
			wantCode: "unsupported_number",
		},
		{
			name:     "fabricated_deliverable_rejected",
			quote:    "乙方应开展机房例行维护工作。",
			standard: "每次维护须提交巡检报告、现场照片和甲方签收单。",
			wantOK:   false,
			wantCode: "unsupported_deliverable",
		},
		{
			name:     "fabricated_signature_rejected",
			quote:    "乙方应每季度提交巡检报告。",
			standard: "每季度提交经甲方签字盖章的巡检报告。",
			wantOK:   false,
			wantCode: "unsupported_signature",
		},
		{
			name:     "negated_signature_not_falsely_rejected",
			quote:    "乙方应每季度提交巡检报告。",
			standard: "送签前核对每季度巡检报告，不检查签字盖章。",
			wantOK:   true,
		},
		{
			name:     "on_demand_turned_into_fixed_frequency_rejected",
			quote:    "乙方应根据甲方需要按需提供现场应急支持服务。",
			standard: "每月提供现场应急支持服务。",
			wantOK:   false,
			wantCode: "on_demand_to_fixed",
		},
		{
			name:     "on_demand_preserving_condition_accepted",
			quote:    "乙方应根据甲方需要按需提供现场应急支持服务。",
			standard: "应甲方要求提供现场应急支持时，核对实际服务记录。",
			wantOK:   true,
		},
		{
			name:     "fabricated_fixed_frequency_rejected",
			quote:    "乙方须提交系统维护报告。",
			standard: "每月提交系统维护报告。",
			wantOK:   false,
			wantCode: "unsupported_frequency",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			src := []passage{{file: M{"id": "f"}, seg: M{"id": "s1", "locator_label": "第 1 页"}, text: tc.quote}}
			raw := pack(M{"items": []M{{
				"segment":  1,
				"target":   0,
				"relation": "new",
				"title":    "核验项",
				"standard": tc.standard,
				"quote":    tc.quote,
			}}})
			rows, err := contractRows(raw, src, nil)
			if err != nil || len(rows) != 1 {
				t.Fatalf("contractRows failed: %v %v", rows, err)
			}
			gotOK := flag(rows[0], "verified")
			if gotOK != tc.wantOK {
				t.Fatalf("verified=%v, want %v (codes=%v issues=%v)", gotOK, tc.wantOK, rows[0]["verification_codes"], rows[0]["verification_issues"])
			}
			if !tc.wantOK {
				codes := stringsOf(rows[0]["verification_codes"])
				if !has(codes, tc.wantCode) {
					t.Errorf("expected verification code %q, got %v", tc.wantCode, codes)
				}
				if str(rows[0], "review_tier") != reviewTierReviewNeeded {
					t.Errorf("unverified row must be review_needed, got %s", str(rows[0], "review_tier"))
				}
			}
		})
	}
}

func TestRule1225TierClassificationAndPersonnelScope(t *testing.T) {
	cases := []struct {
		name     string
		title    string
		quote    string
		standard string
		relation string
		target   int
		wantTier string
	}{
		{
			name:     "personnel_headcount_chinese_mandatory",
			title:    "驻场人数要求",
			quote:    "乙方须派驻两名专职驻场工程师，每班至少一人。",
			standard: "核对驻场工程师不少于2名、每班至少1人。",
			relation: "new",
			wantTier: reviewTierMandatory,
		},
		{
			name:     "personnel_headcount_conditional_trigger",
			title:    "重保期间增派人数",
			quote:    "重保期间应甲方要求每班至少增派两名值守工程师。",
			standard: "重保期间应甲方要求时，核对每班至少增派2名值守工程师。",
			relation: "new",
			wantTier: reviewTierConditional,
		},
		{
			name:     "personnel_discipline_resume_qualification_folded_reference",
			title:    "人员纪律与简历要求",
			quote:    "乙方人员须遵守机房行为规范与人员纪律，并具备相关简历及资质背景。",
			standard: "核对人员遵守行为规范与人员纪律并具备资质背景。",
			relation: "new",
			wantTier: reviewTierReference,
		},
		{
			name:     "ordinary_confidentiality_payment_ip_folded_reference",
			title:    "保密与知识产权条款",
			quote:    "双方对项目涉及的商业秘密与知识产权负有保密义务，违约须承担违约责任。",
			standard: "履行保密与知识产权保护义务。",
			relation: "new",
			wantTier: reviewTierReference,
		},
		{
			name:     "subsequent_final_signoff_folded_reference",
			title:    "最终验收签章",
			quote:    "项目终验通过后办理最终验收签章及付款结算。",
			standard: "后续签署最终验收签章。",
			relation: "new",
			wantTier: reviewTierReference,
		},
		{
			name:     "explicit_current_period_confidentiality_proof_kept_mandatory",
			title:    "本期必交保密证明",
			quote:    "本期验收时须提交全员签署的保密协议证明材料。",
			standard: "本期验收须提交保密协议证明材料。",
			relation: "new",
			wantTier: reviewTierMandatory,
		},
		{
			name:     "conflict_clause_kept_review_needed",
			title:    "巡检周期冲突",
			quote:    "乙方须每季度提交巡检报告。",
			standard: "每季度提交巡检报告。",
			relation: "conflict",
			target:   1,
			wantTier: reviewTierReviewNeeded,
		},
		{
			name:     "exception_clause_never_folded_reference",
			title:    "保密适用除外条款",
			quote:    "除公开资料外，第三方测试环境除外，不适用本保密考核条款。",
			standard: "第三方测试环境除外，不适用本考核条款。",
			relation: "new",
			wantTier: reviewTierMandatory,
		},
		{
			name:     "on_demand_emergency_drill_conditional",
			title:    "应急故障处置",
			quote:    "如发生重大故障，乙方须在2小时内提交故障分析报告。",
			standard: "实际发生重大故障时，核对2小时内提交故障分析报告。",
			relation: "new",
			wantTier: reviewTierConditional,
		},
	}

	base := []M{{"id": "pt-base-1", "title": "月度巡检", "standard": "每月提交巡检报告"}}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			src := []passage{{file: M{"id": "f"}, seg: M{"id": "s1", "locator_label": "第 1 页"}, text: tc.quote}}
			raw := pack(M{"items": []M{{
				"segment":  1,
				"target":   tc.target,
				"relation": tc.relation,
				"title":    tc.title,
				"standard": tc.standard,
				"quote":    tc.quote,
			}}})
			rows, err := contractRows(raw, src, base)
			if err != nil || len(rows) != 1 {
				t.Fatalf("contractRows failed: %v %v", rows, err)
			}
			if !flag(rows[0], "verified") {
				t.Fatalf("expected verified=true, got issues=%v", rows[0]["verification_issues"])
			}
			if got := str(rows[0], "review_tier"); got != tc.wantTier {
				t.Errorf("review_tier=%q, want %q (reason=%q)", got, tc.wantTier, str(rows[0], "tier_reason"))
			}
		})
	}
}

func TestRule1225CrossGroupMergeMultiCitationAndAntiSwallow(t *testing.T) {
	base := []M{
		{"id": "pt-inspect", "title": "巡检报告", "standard": "定期提交巡检报告"},
		{"id": "pt-maint", "title": "维护报告", "standard": "定期提交维护报告"},
	}

	// 1. Same obligation across body (seg1: "每季度提交巡检报告", partial -> pt-inspect)
	//    and appendix (seg2: "每季提交巡检报告，含设备清单", new -> target=0)
	//    MUST merge into 1 row, retain BOTH citations, keep existing target_id="pt-inspect" and richer standard!
	t.Run("cross_group_same_obligation_merges_and_keeps_both_citations_and_target", func(t *testing.T) {
		p1 := passage{file: M{"id": "c1", "name": "主合同.pdf"}, seg: M{"id": "body-p2", "locator_label": "第 2 页"}, text: "乙方应每季度提交巡检报告。"}
		p2 := passage{file: M{"id": "c1", "name": "主合同.pdf"}, seg: M{"id": "app-p18", "locator_label": "附件第 18 页"}, text: "附件要求：乙方须每季提交巡检报告，清单随附。"}
		r1, err := contractRows(pack(M{"items": []M{{
			"segment": 1, "target": 1, "relation": "partial", "title": "季度巡检报告",
			"standard": "每季度提交巡检报告", "quote": "乙方应每季度提交巡检报告", "difference": "正文约定季度提交",
		}}}), []passage{p1}, base)
		if err != nil {
			t.Fatal(err)
		}
		r2, err := contractRows(pack(M{"items": []M{{
			"segment": 1, "target": 0, "relation": "new", "title": "巡检报告交付",
			"standard": "每季提交巡检报告", "quote": "乙方须每季提交巡检报告", "difference": "附件重申季度巡检",
		}}}), []passage{p2}, base)
		if err != nil {
			t.Fatal(err)
		}
		merged := mergeExtractedContractRows(append(r1, r2...))
		if len(merged) != 1 {
			t.Fatalf("expected 1 merged row for 每季/每季度巡检报告, got %d: %v", len(merged), merged)
		}
		row := merged[0]
		if str(row, "target_id") != "pt-inspect" || str(row, "relation") != "partial" {
			t.Fatalf("lost existing rule link on cross-group merge: target=%s relation=%s", str(row, "target_id"), str(row, "relation"))
		}
		cites := maps(row["citations"])
		if len(cites) != 2 || num(row, "merged_count", 0) != 2 {
			t.Fatalf("expected 2 preserved citations, got len=%d merged_count=%d", len(cites), num(row, "merged_count", 0))
		}
		// Verify multi-citation propagation into mergeDecisions & planContractTransfer!
		row["decision"] = M{"action": "accept"}
		draft := M{"id": "draft-merge", "contract": M{"name": "主合同.pdf"}, "base_points": base, "rows": []M{row}}
		points := mergeDecisions([]M{merge(M{}, base[0])}, draft)
		if len(points) != 1 || len(maps(points[0]["contract_rule_refs"])) != 2 {
			t.Fatalf("mergeDecisions lost multi-citation refs: %v", points)
		}
		for idx, refWrap := range maps(points[0]["contract_rule_refs"]) {
			if _, leaked := object(refWrap["citation"])["context"]; leaked {
				t.Fatalf("audit contract_rule_refs[%d].citation leaked display context: %v", idx, refWrap["citation"])
			}
		}
		// Draft's own merged citations still retain display context without mutation.
		if str(maps(row["citations"])[0], "context") == "" || str(maps(row["citations"])[1], "context") == "" {
			t.Fatalf("draft merged citations lost display context: %v", row["citations"])
		}
		// Also verify single-citation row with context does not leak context into audit refs.
		singleDraft := M{"id": "draft-single", "contract": M{"name": "主合同.pdf"}, "base_points": base, "rows": []M{{
			"id": "r-single", "verified": true, "relation": "new", "title": "单引文", "standard": "每季巡检",
			"quote": "每季巡检", "context": "整段上下文不应进入审核引文",
			"citation": M{"segment_id": "s1", "locator_label": "第 1 页", "quote": "每季巡检"},
			"decision": M{"action": "accept"},
		}}}
		singlePts := mergeDecisions(nil, singleDraft)
		if len(singlePts) != 1 || len(maps(singlePts[0]["contract_rule_refs"])) != 1 {
			t.Fatalf("single row mergeDecisions failed: %v", singlePts)
		}
		if _, leaked := object(maps(singlePts[0]["contract_rule_refs"])[0]["citation"])["context"]; leaked {
			t.Fatalf("single citation leaked context into contract_rule_refs: %v", singlePts[0]["contract_rule_refs"])
		}
		if !strings.Contains(str(points[0], "contract_basis"), "第 2 页") || !strings.Contains(str(points[0], "contract_basis"), "附件第 18 页") {
			t.Fatalf("contract_basis missing both merged locators: %s", str(points[0], "contract_basis"))
		}
		_, writes := planContractTransfer(draft, map[string]string{str(row, "id"): ""}, nil)
		if len(writes) != 1 || len(maps(writes[0].body["contract_sources"])) != 2 {
			t.Fatalf("planContractTransfer lost multi-citation contract_sources: %v", writes)
		}
	})

	// 2. Anti-swallow: SAME segment, SAME quote, SAME title, SAME target, DIFFERENT standards
	//    MUST produce 2 distinct rows with distinct IDs and NEVER be swallowed!
	t.Run("same_quote_title_target_different_standard_never_swallowed", func(t *testing.T) {
		p := passage{file: M{"id": "c1"}, seg: M{"id": "s1", "locator_label": "第 3 页"}, text: "乙方应每季度提交巡检报告并附设备清单。"}
		rows, err := contractRows(pack(M{"items": []M{
			{"segment": 1, "target": 1, "relation": "partial", "title": "季度巡检", "standard": "每季度提交巡检报告", "quote": "乙方应每季度提交巡检报告并附设备清单"},
			{"segment": 1, "target": 1, "relation": "partial", "title": "季度巡检", "standard": "巡检报告须附设备清单", "quote": "乙方应每季度提交巡检报告并附设备清单"},
		}}), []passage{p}, base)
		if err != nil {
			t.Fatal(err)
		}
		if len(rows) != 2 || str(rows[0], "id") == str(rows[1], "id") {
			t.Fatalf("same quote/title/target with different standards collided or swallowed: %v", rows)
		}
		merged := mergeExtractedContractRows(rows)
		if len(merged) != 2 {
			t.Fatalf("same-segment distinct standards were swallowed by merge: %d", len(merged))
		}
	})

	// 3. Distinct object / frequency / trigger / numbers / conflict / target MUST NOT merge!
	t.Run("distinct_object_freq_trigger_numbers_conflict_target_never_merge", func(t *testing.T) {
		mk := func(segID, title, std, quote, rel string, tgt int) M {
			p := passage{file: M{"id": "c1"}, seg: M{"id": segID, "locator_label": segID}, text: quote}
			rs, err := contractRows(pack(M{"items": []M{{
				"segment": 1, "target": tgt, "relation": rel, "title": title, "standard": std, "quote": quote,
			}}}), []passage{p}, base)
			if err != nil || len(rs) != 1 || !flag(rs[0], "verified") {
				t.Fatalf("setup failed for %s: %v %v", segID, rs, err)
			}
			return rs[0]
		}
		all := []M{
			mk("s-q", "季度巡检报告", "每季度提交巡检报告", "每季度提交巡检报告", "new", 0),
			mk("s-m", "月度巡检报告", "每月提交巡检报告", "每月提交巡检报告", "new", 0),           // different frequency
			mk("s-obj", "季度维护报告", "每季度提交维护报告", "每季度提交维护报告", "new", 0),       // different object
			mk("s-cond", "按需巡检报告", "应甲方要求提交巡检报告", "应甲方要求提交巡检报告", "new", 0),  // different trigger
			mk("s-conf", "季度巡检冲突", "每季度提交巡检报告", "每季度提交巡检报告", "conflict", 1), // conflict vs non-conflict
			mk("s-n2", "驻场人数2名", "驻场运维工程师2名", "驻场运维工程师2名", "new", 0),        // number 2
			mk("s-n4", "驻场人数4名", "驻场运维工程师4名", "驻场运维工程师4名", "new", 0),        // number 4
			mk("s-t1", "定期报告A", "每季度提交报告", "每季度提交报告", "partial", 1),         // target 1
			mk("s-t2", "定期报告B", "每季度提交报告", "每季度提交报告", "partial", 2),         // target 2
		}
		merged := mergeExtractedContractRows(all)
		if len(merged) != len(all) {
			t.Fatalf("distinct obligations were falsely merged: got %d want %d", len(merged), len(all))
		}
	})
}

func TestRule1225ConfirmReferenceFoldingRestoreAndAuditSafety(t *testing.T) {
	// Verify that:
	// - Folded reference rows omitted from decisions default to ignore (NEVER enter audit or transfer).
	// - Restored reference rows explicitly accepted DO enter audit and transfer.
	// - Unverified rows can NEVER enter audit or transfer.
	refRow := M{
		"id": "row-ref-1", "title": "通用保密", "standard": "保守商业秘密", "quote": "双方保守商业秘密",
		"relation": "new", "verified": true, "review_tier": reviewTierReference,
		"citation": M{"segment_id": "s1", "locator_label": "第 5 页", "quote": "双方保守商业秘密"},
		"decision": M{"action": "ignore"},
	}
	restoredRef := M{
		"id": "row-ref-2", "title": "恢复的参考项", "standard": "保留接口日志", "quote": "保留接口日志",
		"relation": "new", "verified": true, "review_tier": reviewTierReference,
		"citation": M{"segment_id": "s2", "locator_label": "第 6 页", "quote": "保留接口日志"},
		"decision": M{"action": "accept"},
	}
	unverifiedRow := M{
		"id": "row-bad-1", "title": "伪造数字", "standard": "每季度提交3份报告", "quote": "每季度提交报告",
		"relation": "new", "verified": false, "review_tier": reviewTierReviewNeeded,
		"citation": M{"segment_id": "s3", "locator_label": "第 7 页", "quote": "每季度提交报告"},
		"decision": M{"action": "accept"}, // even if corrupted, mergeDecisions MUST ignore unverified!
	}
	draft := M{"id": "draft-1", "contract": M{"name": "合同.pdf"}, "rows": []M{refRow, restoredRef, unverifiedRow}}
	points := mergeDecisions(nil, draft)
	if len(points) != 1 || str(points[0], "title") != "恢复的参考项" {
		t.Fatalf("only verified accepted row may enter audit, got %v", points)
	}
}

func TestRule1225AdversarialEdgesAndBounds(t *testing.T) {
	// Covers bound inversion, unit/scope swap, frequency mismatch, reference override
	// protection, conditional triggers, discipline/experience/badge/final-signoff folding,
	// and distinct subject preservation across cross-group merge.
	var separateTeams []M
	cases := [][4]string{
		{"驻场人员应遵守劳动纪律。", "", "", "reference"},
		{"驻场人员应具备5年经验。", "", "", "reference"},
		{"项目人员离场前必须归还工牌。", "", "", "reference"},
		{"最终验收通过后双方签署验收单。", "", "", "reference"},
		{"每月提供2名驻场人员。", "每月提供2名驻场人员。", "reference", "mandatory"},
		{"每季度提交巡检报告。", "", "reference", "mandatory"},
		{"付款以乙方每月提交运维报告为前提。", "", "", "mandatory"},
		{"乙方须在本期验收时提交保密承诺书。", "", "", "mandatory"},
		{"应甲方要求提供现场支持。", "提供现场支持。", "", "conditional"},
		{"如有重大活动，乙方应增派2人。", "", "", "conditional"},
		{"乙方在灾备演练期间应另派2名值守人员。", "", "", "conditional"},
		{"每季度提交巡检报告。", "每月提交巡检报告。", "", "invalid"},
		{"每班至少2名工程师。", "工程师总数2名。", "", "invalid"},
		{"驻场工程师不少于3人，期限为5年。", "驻场至少5人。", "", "invalid"},
		{"现场工程师不得少于4人。", "现场工程师不得超过4人。", "", "invalid"},
		{"乙方负责运维工作。", "安排两位工程师。", "", "invalid"},
		{"每季提交报告。", "每季度提交报告。", "", "mandatory"},
		{"乙方应配备2名驻场人员，其中1名负责网络。", "驻场人员3人。", "", "invalid"},
		{"乙方每月须提供报告。", "每月须提供报告。", "", "mandatory"},
		{"网络组应按季提交巡检报告。", "每季度提交巡检报告。", "", "mandatory"},
		{"数据库组应按季提交巡检报告。", "每季度提交巡检报告。", "", "mandatory"},
	}
	for i, c := range cases {
		q, s, mt, expect := c[0], c[1], c[2], c[3]
		if s == "" {
			s = q
		}
		rows, err := contractRows(
			pack(M{"items": []M{{"segment": 1, "target": 0, "relation": "new", "title": "履约", "quote": q, "standard": s, "review_tier": mt}}}),
			[]passage{{file: M{"id": "s"}, seg: M{"id": "seg-" + string(rune('a'+i))}, text: q}},
			nil,
		)
		if err != nil {
			t.Fatal(err)
		}
		r := rows[0]
		if i >= len(cases)-2 {
			separateTeams = append(separateTeams, r)
		}
		if expect == "invalid" {
			if flag(r, "verified") {
				t.Errorf("case %d (%s => %s): expected invalid, got verified=true tier=%s", i, q, s, str(r, "review_tier"))
			}
		} else {
			if !flag(r, "verified") || str(r, "review_tier") != expect {
				t.Errorf("case %d (%s => %s): got verified=%v tier=%s (issues=%v), want %s", i, q, s, r["verified"], str(r, "review_tier"), r["verification_issues"], expect)
			}
		}
	}
	if merged := mergeExtractedContractRows(separateTeams); len(merged) != 2 {
		t.Fatalf("two separate teams (网络组 vs 数据库组) collapsed into %d row(s)", len(merged))
	}
}

func TestRule1225StaffRoleAndSceneCountBinding(t *testing.T) {
	cases := [][3]string{
		{"本项目应派驻至少三人，其中一人为项目负责人。", "驻场不少于3人，其中项目负责人1人", "mandatory"},
		{"至少安排两名工程师驻场。", "驻场工程师不得少于2名。", "mandatory"},
		{"每班至少两人。", "每班至少2人。", "mandatory"},
		{"每班安排2人，其中一人须持有证书。", "每班2人", "mandatory"},
		{"技术服务团队不少于五人，其中驻场2人。", "服务团队至少5人，驻场2人。", "mandatory"},
		{"现场服务人员不得多于十人。", "现场服务人员最多10人", "mandatory"},
		{"每班配置一名值班员和两名技术人员。", "每班1名值班员和2名技术人员。", "mandatory"},
		{"乙方应配备1名项目经理及2名开发工程师。", "配备2名项目经理及1名开发工程师。", "invalid"},
		{"驻场至少2名技术人员，另有远程支持3名。", "驻场至少3名技术人员，另有远程支持2名。", "invalid"},
		{"服务期间每月提供一次巡检。", "每月巡检1次", "mandatory"},
		{"发生严重故障时，应在2小时内提供服务。", "发生严重故障时，应在2小时内提供服务。", "conditional"},
		{"每月应提供应急演练报告。", "按月提供应急演练报告。", "mandatory"},
		{"甲方支付款项后5日内，乙方开具发票。", "甲方支付款项后5日内，乙方开具发票。", "reference"},
		{"乙方驻场团队成员须遵守甲方管理制度。", "乙方驻场团队成员须遵守甲方管理制度。", "reference"},
		{"甲方收到验收报告后应于3日内付款。", "甲方收到验收报告后应于3日内付款。", "reference"},
		{"乙方人员应提供完整简历。", "乙方人员应提供完整简历。", "reference"},
		{"乙方应于本期验收时提交人员资质证明。", "本期验收应提交人员资质证明。", "mandatory"},
		{"该服务要求提供巡检报告。", "提交加盖公章的巡检报告。", "invalid"},
		{"项目组共5人，含2人驻场。", "项目组共7人，含2人驻场。", "invalid"},
	}
	for i, c := range cases {
		q, s, expect := c[0], c[1], c[2]
		rows, err := contractRows(
			pack(M{"items": []M{{"segment": 1, "target": 0, "relation": "new", "title": "服务", "quote": q, "standard": s}}}),
			[]passage{{file: M{"id": "s"}, seg: M{"id": "a"}, text: q}},
			nil,
		)
		if err != nil {
			t.Fatal(err)
		}
		r := rows[0]
		if expect == "invalid" {
			if flag(r, "verified") {
				t.Errorf("case %d (%s => %s): expected invalid, got verified=true tier=%s", i, q, s, str(r, "review_tier"))
			}
		} else if !flag(r, "verified") || str(r, "review_tier") != expect {
			t.Errorf("case %d (%s => %s): got verified=%v tier=%s codes=%v, want %s", i, q, s, r["verified"], str(r, "review_tier"), r["verification_codes"], expect)
		}
	}
}
