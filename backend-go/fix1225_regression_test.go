package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func makeSyntheticTablePassage(file M, tid string, rowNum int, cols []string) passage {
	var parts []string
	var cells []M
	off := 0
	for i, txt := range cols {
		if txt == "" {
			continue
		}
		if len(parts) > 0 {
			parts = append(parts, " | ")
			off += 3
		}
		parts = append(parts, txt)
		start := off
		off += len([]rune(txt))
		cells = append(cells, M{"column": i + 1, "start": start, "end": off})
	}
	text := strings.Join(parts, "")
	grid := M{"id": tid, "width": len(cols), "row": rowNum, "cells": cells}
	meta := M{"row": rowNum, "table": grid}
	seg := M{
		"id":            fmt.Sprintf("%s-r%d", tid, rowNum),
		"text":          text,
		"locator_label": fmt.Sprintf("表1第%d行", rowNum),
		"locator_type":  "docx_table_row",
		"locator_meta":  meta,
	}
	return passage{file: file, seg: seg, text: text}
}

func TestFix1225MisalignedScoreHeadersAndNegativeControls(t *testing.T) {
	file := M{"id": "f-score", "name": "合成考评.docx", "parse_version_id": "pv-1"}

	// Misaligned/bogus headers ([1], [], [2], [1,3]) must ALL reject recorded scores.
	for _, h := range [][]int{{1}, {}, {2}, {1, 3}} {
		v := evidenceSet{files: []M{file}}
		for i, r := range [][]string{
			{"考核指标", "标准分", "实际得分"},
			{"按时", "10", "0"},
			{"记录", "12", "8"},
		} {
			v.passages = append(v.passages, makeSyntheticTablePassage(file, "tt-score", i+1, r))
		}
		grid := nativeTables(v)[0]
		_, err := grid.mapping(M{
			"kind":                  "ledger",
			"headers":               h,
			"other_numeric_columns": []int{2, 3},
			"reason":                "当作普通台账",
		})
		if err == nil {
			t.Errorf("headers=%v silently allowed recorded score table as ledger", h)
		}
	}

	// Negative control 1: blank score template with sequential column-number row "1 | 2 | 3".
	t.Run("blank_score_template_with_column_numbers_not_blocked", func(t *testing.T) {
		v := evidenceSet{files: []M{file}}
		for i, r := range [][]string{
			{"考核指标", "标准分", "实际得分"},
			{"1", "2", "3"},
			{"按时", "10", ""},
		} {
			v.passages = append(v.passages, makeSyntheticTablePassage(file, "tt-blank", i+1, r))
		}
		grid := nativeTables(v)[0]
		if _, err := grid.mapping(M{
			"kind":                  "form",
			"headers":               []int{1, 2},
			"other_numeric_columns": []int{1, 2, 3},
			"reason":                "空白评分模板，未填写实得分",
		}); err != nil {
			t.Fatalf("blank template unexpectedly rejected: %v", err)
		}
	})

	// Negative control 2: ordinary service-count ledger with headers=[2].
	t.Run("non_score_count_ledger_with_title_row_not_blocked", func(t *testing.T) {
		v := evidenceSet{files: []M{file}}
		for i, r := range [][]string{
			{"运维服务次数统计表", "", ""},
			{"服务事项", "计划次数", "完成次数"},
			{"月度巡检", "12", "12"},
		} {
			v.passages = append(v.passages, makeSyntheticTablePassage(file, "tt-count", i+1, r))
		}
		grid := nativeTables(v)[0]
		if _, err := grid.mapping(M{
			"kind":                  "ledger",
			"headers":               []int{2},
			"other_numeric_columns": []int{2, 3},
			"reason":                "普通运维次数统计表",
		}); err != nil {
			t.Fatalf("count ledger unexpectedly rejected: %v", err)
		}
	})
}

func TestFix1225ContractExceptionPrecisionAndRecall(t *testing.T) {
	routineNegative := []string{
		"乙方须按标准运维流程落实日常监控、故障处置与变更审批。",
		"配置变更需走变更管理流程并留存变更记录和变更工单。",
		"版本变更上线前须在变更窗口内完成回退验证与变更评审。",
		"乙方应按规范执行变更管理流程并留存变更记录和变更工单。",
		"在变更窗口内按变更评审与变更回退要求执行日常维护。",
		"乙方负责日常监控、故障处置与变更审批。",
	}
	for _, txt := range routineNegative {
		if matchContractException(txt) {
			t.Errorf("routine IT change management falsely flagged as contract exception: %s", txt)
		}
	}

	genuinePositive := []string{
		"第三方自建测试环境除外，不适用本条款。",
		"本合同条款变更须经双方书面签署变更协议后生效。",
		"原约定的巡检频次变更为每两月一次。",
		"经双方同意，自次月起变更单价，每次由两百元改为三百元。",
		"经双方确认，变更管理费，由每年八万元调至十万元。",
		"自下月起变更实施期限，由三个月延长至五个月。",
		"自下月起变更计划交付次数，由一次改为三次。",
		"经双方同意变更单价。",
		"经双方确认变更管理费。",
		"自下月起变更实施期限。",
		"自下月起变更计划交付次数。",
		"变更审批流程，乙方无需履行本条巡检。",
		"未经甲方书面同意，乙方不得擅自变更履约主体。",
		"如发生合同内容变更或履约延期，应另行约定交付节点。",
		"本条原约定自次月起撤销并作废，取消相应考核项。",
		"除不可抗力导致的停机外，其余故障均计入考核。",
	}
	for _, txt := range genuinePositive {
		if !matchContractException(txt) {
			t.Errorf("genuine contract exception/amendment missed: %s", txt)
		}
	}

	// Verify heavy contract window shape (8 groups, 23 units, ~16.5k runes, 64k/32k model)
	// splits into 2x4 rule batches instead of a single 1x8 request.
	t.Run("heavy_contract_batch24_shape_splits_to_2x4", func(t *testing.T) {
		w := strictWindow{
			compact: true,
			labels:  true,
			input:   M{"contract_batch": true, "summary": strings.Repeat("甲", 16500)},
			groups:  make([]evidenceGroup, 8),
			sources: make([]passage, 23),
		}
		m := M{"context_window": 65536, "max_tokens": 32768}
		pts := makeScalePoints8()
		groups := packRulesForWindowWithCosts(w, m, strings.Repeat("测", 1500), 0, packedRuneCount(w.input), pts, precomputePointCosts(pts, true))
		if len(groups) < 2 || len(groups[0]) > 4 {
			t.Fatalf("expected heavy Batch 24 contract window to split <=4 rules/job, got %d jobs (first=%d)", len(groups), len(groups[0]))
		}
	})
}

func TestFix1225LayeredReducePinningAndStrictReceiptValidation(t *testing.T) {
	// 1. Pinning + strict receipt validation across all malformed modes.
	modes := []string{
		"normal", "duplicate", "foreign", "overlap", "badfact", "badkey",
		"omitted", "extra", "scope_only_only", "contract_only_rep", "missing_fact", "null_array",
	}
	for _, mode := range modes {
		t.Run(mode, func(t *testing.T) {
			set := evidenceSet{
				layered:   true,
				compact:   true,
				fileBatch: true,
				ledger: &contractLedger{
					ExceptionUnits:  []int{4},
					SupplementUnits: []int{5},
					Confirmed:       []confirmedClauseEntry{{Unit: 6, Title: "已确认条款"}},
				},
			}
			by := map[int]M{}
			var rows []M
			direct := map[int]bool{}
			for i := 1; i <= 6; i++ {
				v := factPassage("交付", "第"+strconv.Itoa(i)+"条合成证据", i >= 3)
				if i >= 3 {
					v.file["id"] = "合同"
				}
				r := M{"file": 1, "unit": i, "batch": 1, "position": "行", "start": 0, "text": v.text, "contract": i >= 3}
				if i >= 3 {
					r["file"] = 2
				}
				if i == 2 {
					r["uncertain"] = true
				}
				if mode == "scope_only_only" && i == 1 {
					r["scope_only"] = true
				}
				set.reviewFacts = append(set.reviewFacts, reviewFact{original: v, offset: i - 1})
				by[i] = r
				rows = append(rows, r)
				direct[i] = true
			}
			feeds := []M{{"section": 1, "units": []int{1, 2, 3, 4, 5, 6}, "facts": M{"2": "待核"}}}
			base := M{
				"task":           "strict_synthesis",
				"point_id":       "p",
				"point":          M{"id": "p"},
				"file_inventory": []M{{"ref": 1}, {"ref": 2, "contract": true}},
			}
			gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var e struct{ Messages []M }
				_ = json.NewDecoder(r.Body).Decode(&e)
				q := unpack(str(e.Messages[1], "content"))
				reply := pick(q, "review_id", "point_id", "cluster")
				merge(reply, M{
					"checked_units":   []int{1, 2, 3, 4, 5, 6},
					"keep_units":      []int{1, 3},
					"conflict_units":  []int{},
					"uncertain_units": []int{},
					"facts":           M{"1": "交付依据", "3": "合同依据"},
					"summary":         "本簇跨段归并小结",
				})
				switch mode {
				case "duplicate":
					reply["keep_units"] = []int{1, 3, 3}
				case "foreign":
					reply["keep_units"] = []int{1, 3, 7}
				case "overlap":
					reply["conflict_units"] = []int{3}
				case "badfact":
					reply["facts"] = "非结构化"
				case "badkey":
					reply["facts"] = M{"01_SECRET_KEY": "伪造"}
				case "omitted":
					delete(reply, "facts")
				case "extra":
					reply["verdict"] = "pass"
				case "scope_only_only":
					reply["keep_units"] = []int{1}
					reply["facts"] = M{"1": "仅范围"}
				case "contract_only_rep":
					reply["keep_units"] = []int{3}
					reply["facts"] = M{"3": "仅合同替代交付"}
				case "missing_fact":
					reply["facts"] = M{"1": "缺合同事实"}
				case "null_array":
					reply["conflict_units"] = nil
				}
				_ = json.NewEncoder(w).Encode(M{"choices": []M{{"message": M{"content": pack(reply)}}}})
			}))
			defer gw.Close()
			m := M{"url": gw.URL, "context_window": 65536, "max_tokens": 8192, "max_retries": 0}
			out := (&Server{}).runMultiLevelLayeredReduce(
				withAuditModelState(context.Background()), "o", M{"id": "p"}, set, m,
				nil, "", base, rows, by, direct, feeds,
				irreduciblePinnedUnits(rows, by, set), nil, nil, sectionProgress{},
			)
			if mode != "normal" {
				if out.errCode == "" {
					t.Fatalf("malformed receipt mode=%s was silently accepted", mode)
				}
				if mode == "badkey" && strings.Contains(out.errMsg, "01_SECRET_KEY") {
					t.Fatalf("raw invalid facts key leaked into diagnostic: %s", out.errMsg)
				}
				return
			}
			if out.errCode != "" {
				t.Fatalf("normal mode failed: %s %s", out.errCode, out.errMsg)
			}
			seen := map[int]bool{}
			for _, r := range maps(out.request.input["evidence"]) {
				seen[num(r, "unit", 0)] = true
			}
			for _, u := range []int{1, 2, 3, 4, 5, 6} {
				if !seen[u] {
					t.Errorf("lost mandatory unit %d in final evidence", u)
				}
			}
		})
	}

	// 2. Abnormal checkbox deterministic detection vs ordinary normal checked boxes.
	t.Run("abnormal_checkbox_detection", func(t *testing.T) {
		normalCases := []M{
			{"text": "机房温度巡检 | ☑正常 □异常"},
			{"text": "电源状态 | 正常☑ 异常□"},
			{"text": "安全检查 | ☑合格 □不合格"},
			{"text": "普通文字无复选框"},
		}
		for _, r := range normalCases {
			if isAbnormalCheckboxRow(r) {
				t.Errorf("normal checkbox row falsely flagged abnormal: %s", str(r, "text"))
			}
		}
		abnormalCases := []M{
			{"text": "机房温度巡检 | □正常 □异常"},
			{"text": "机房温度巡检 | □正常 ☑异常"},
			{"text": "电源状态 | 正常□ 异常☑"},
			{"text": "机房温度巡检 | ☑正常 ☑异常"},
			{"text": "机房温度巡检 | 【复选框待核】正常"},
			{"text": "机房温度巡检 | ☑正常", "checkbox_pending": true},
		}
		for _, r := range abnormalCases {
			if !isAbnormalCheckboxRow(r) {
				t.Errorf("abnormal checkbox row missed: %s", str(r, "text"))
			}
		}
	})

	// 3. Split sub-cluster feed facts filtering consistency.
	t.Run("split_subcluster_feed_facts_isolated", func(t *testing.T) {
		f := M{
			"section":          1,
			"units":            []int{1, 2, 3, 4},
			"facts":            M{"1": "事实1", "2": "事实2", "3": "事实3", "4": "事实4"},
			"citation_indices": []int{1, 2, 3, 4},
		}
		sub := filterFeedForUnits(f, []int{3, 4})
		if sub["citation_indices"] != nil {
			t.Fatalf("stale citation_indices not cleared on split feed")
		}
		facts := object(sub["facts"])
		if len(facts) != 2 || facts["3"] != "事实3" || facts["4"] != "事实4" || facts["1"] != nil || facts["2"] != nil {
			t.Fatalf("unexpected filtered facts: %v", facts)
		}
	})
}

func TestFix1225RelaxDenseContractDirectProtectsMandatoryClauses(t *testing.T) {
	// Verify relaxDenseContractDirect NEVER drops Confirmed, ExceptionUnits,
	// SupplementUnits, ambiguousSuppUnits, or crossScreen contract anchors.
	set := evidenceSet{
		layered:   true,
		compact:   true,
		fileBatch: true,
		ledger: &contractLedger{
			ExceptionUnits:     []int{2},
			SupplementUnits:    []int{3},
			Confirmed:          []confirmedClauseEntry{{Unit: 4, Title: "已确认条款"}},
			ambiguousSuppUnits: map[int]bool{5: true},
		},
		crossScreen: &crossScreenResult{
			Obligations: obligationMatchResult{
				Conflicts: []crossBridge{{
					Source: crossUnitRef{Unit: 6},
				}},
			},
		},
	}
	byUnit := map[int]M{}
	var rows []M
	direct := map[int]bool{}
	filler := strings.Repeat("通用常规服务保障条款文本。", 80)
	for i := 1; i <= 10; i++ {
		v := factPassage("合同", fmt.Sprintf("第%d条 %s", i, filler), true)
		if i == 1 {
			v = factPassage("交付", "交付材料记录", false)
		}
		r := M{"file": 2, "unit": i, "batch": 1, "position": fmt.Sprintf("第%d页", i), "start": 0, "text": v.text, "contract": i >= 2}
		if i == 1 {
			r["file"] = 1
		}
		set.reviewFacts = append(set.reviewFacts, reviewFact{original: v, offset: i - 1})
		byUnit[i] = r
		rows = append(rows, r)
		direct[i] = true
	}
	input := M{"task": "strict_synthesis", "point_id": "p", "point": M{"id": "p"}, "file_inventory": []M{{"ref": 1}, {"ref": 2, "contract": true}}}
	model := M{"context_window": 32768, "max_tokens": 4096}
	relaxed := relaxDenseContractDirect("", input, rows, byUnit, direct, map[int]bool{}, set, 2, model, true)
	if relaxed == nil {
		t.Fatalf("expected non-nil relaxed set for plain S contract pages 7..10")
	}
	for _, must := range []int{1, 2, 3, 4, 5, 6} {
		if !relaxed[must] {
			t.Errorf("relaxDenseContractDirect dropped mandatory unit %d", must)
		}
	}
	// When mandatory clauses themselves exceed a tiny context window, relaxDenseContractDirect
	// must return nil instead of dropping ledger/confirmed clauses.
	tinyModel := M{"context_window": 4096, "max_tokens": 1024}
	if got := relaxDenseContractDirect("", input, rows, byUnit, direct, map[int]bool{}, set, 2, tinyModel, true); got != nil {
		t.Fatalf("relaxDenseContractDirect illegally relaxed mandatory clauses under tiny window: %v", got)
	}
}

func TestFix1225Scale17Plus1MultiLevel8of8AndIrreducibleOverflow(t *testing.T) {
	// Build a 17+1-scale ~900-unit dossier with 13 checkbox-heavy inspection reports
	// (~60 checkbox rows each = 780 checkbox rows), 4 other delivery files, and a
	// 66-page contract with confirmed/exception/supplement clauses.
	// Inject 4 section-level new U units + 2 abnormal checkboxes + 2 C conflicts.
	// Verify:
	// 1. All 8 rules complete (8/8) with 0 section_final_too_large and synthesis_reduce_levels >= 1.
	// 2. Zero dropped C conflicts, new U units, abnormal checkboxes, or confirmed/exception/supplement clauses.
	// 3. Resume cache reuses verified Level-2 cluster receipts with 0 extra reduce calls.
	// 4. Adversarial irreducible overflow (hundreds of C conflicts > 131k budget) fails safely with section_final_too_large.
	buildLargeCheckboxDossier := func(massiveConflicts bool) (evidenceSet, []M, map[int]bool, []int) {
		var files, contracts []M
		var passages []passage
		abnormalUnits := map[int]bool{}
		addFile := func(id, name string, contract bool, texts []string) {
			f := M{
				"id": id, "snapshot_file_id": id, "name": name,
				"purpose": "delivery", "sha256": digest([]byte(id + name)),
				"parse_version_id": "pv-" + id, "parse_status": "parsed",
				"checkbox_state":  "complete",
				"checkbox_review": M{"version": 1, "checked": len(texts), "unchecked": 0, "unknown": 0},
			}
			if contract {
				f["purpose"] = "contract"
				contracts = append(contracts, f)
			} else {
				files = append(files, f)
			}
			for i, txt := range texts {
				seg := M{
					"id":            fmt.Sprintf("%s-s%d", id, i+1),
					"locator_type":  "docx_table_row",
					"locator_label": fmt.Sprintf("第 %d 项", i+1),
					"locator_meta":  M{"row": i + 1},
					"text":          txt,
					"parse_source":  "text",
				}
				passages = append(passages, passage{file: f, seg: seg, text: txt, contract: contract})
			}
		}

		pad := strings.Repeat("机房日常运维设备运行状态核查记录说明，核对电源温湿度与存储阵列运行正常。", 3)
		for m := 1; m <= 13; m++ {
			rows := make([]string, 60)
			for r := 0; r < 60; r++ {
				unitNo := len(passages) + r + 1
				if massiveConflicts {
					rows[r] = fmt.Sprintf("巡检报告%02d-项%02d | 冲突反例CONFLICT_%d | %s", m, r+1, unitNo, strings.Repeat(pad, 3))
				} else if m == 1 && r == 4 {
					rows[r] = fmt.Sprintf("巡检报告%02d-项%02d | 异常空选☐正常 ☐异常 | %s", m, r+1, pad)
					abnormalUnits[unitNo] = true
				} else if m == 2 && r == 9 {
					rows[r] = fmt.Sprintf("巡检报告%02d-项%02d | 勾选异常□正常 ☑异常 | %s", m, r+1, pad)
					abnormalUnits[unitNo] = true
				} else {
					rows[r] = fmt.Sprintf("巡检报告%02d-项%02d | ☑正常 □异常 | %s", m, r+1, pad)
				}
			}
			addFile(fmt.Sprintf("ins-%02d", m), fmt.Sprintf("2026年%02d月巡检报告.docx", m), false, rows)
		}
		for k := 1; k <= 4; k++ {
			addFile(fmt.Sprintf("doc-%02d", k), fmt.Sprintf("运维交付文档%02d.docx", k), false, []string{
				fmt.Sprintf("运维交付文档%02d正文：覆盖核心生产集群年度巡检、维护与演练汇总。%s", k, pad),
			})
		}
		contractPages := make([]string, 20)
		for p := 1; p <= 20; p++ {
			switch p {
			case 1:
				contractPages[p-1] = "第一条 交付材料齐备性要求：乙方应提交完整月度巡检与运维记录。" + pad
			case 2:
				contractPages[p-1] = "第二条 除外条款：第三方测试环境除外，不适用本条款考核。" + pad
			case 3:
				contractPages[p-1] = "第三条 补充协议条款：本补充协议优先适用，调整巡检响应时限。" + pad
			default:
				contractPages[p-1] = fmt.Sprintf("第%d条 常规运维要求（第%d页）：落实日常监控、故障处置与变更审批。%s", p, p, pad)
			}
		}
		addFile("contract-main", "运维服务合同.pdf", true, contractPages)

		facts := make([]reviewFact, len(passages))
		for i, ps := range passages {
			facts[i] = reviewFact{offset: i, original: ps, summary: "原文", source: passage{text: localAnchor(ps.text)}}
		}
		set := evidenceSet{
			passages:    passages,
			files:       files,
			contracts:   contracts,
			reviewStage: "standard",
			compact:     true,
			layered:     true,
			fileBatch:   true,
			reviewFacts: facts,
		}
		set.index = buildEvidenceIndex(set, nil)
		set.ledger = buildContractLedger("test-owner", set, nil)
		// Mark contract page 1 as confirmed clause.
		if len(set.ledger.Clauses) > 0 {
			set.ledger.Confirmed = []confirmedClauseEntry{{
				Unit:     set.ledger.Clauses[0].Unit,
				RuleID:   "p-complete",
				Title:    "交付材料齐备性",
				Standard: "提交完整月度巡检记录",
			}}
		}
		sectionNewU := []int{7, 43, 192, 444}
		return set, makeScalePoints8(), abnormalUnits, sectionNewU
	}

	t.Run("large_checkbox_dossier_reduces_and_preserves_all_pinned", func(t *testing.T) {
		set, points, abnormalUnits, sectionNewU := buildLargeCheckboxDossier(false)
		newUSet := map[int]bool{}
		for _, u := range sectionNewU {
			newUSet[u] = true
		}

		var mu sync.Mutex
		reduceCalls := 0
		finalSeenUnits := map[string]map[int]bool{}

		gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var req struct{ Messages []M }
			_ = json.NewDecoder(r.Body).Decode(&req)
			input := unpack(str(req.Messages[1], "content"))
			var reply M
			switch str(input, "task") {
			case "strict_synthesis_section":
				rows := maps(input["evidence"])
				checks := M{}
				facts := M{}
				picked := false
				for j, row := range rows {
					slot := strconv.Itoa(num(row, "slot", j+1))
					u := num(row, "unit", 0)
					switch {
					case newUSet[u]:
						checks[slot] = "U"
						facts[slot] = "分段发现新疑点，须保留进入终审。"
						picked = true
					case flag(row, "conflict"):
						checks[slot] = "C"
						facts[slot] = "分段冲突。"
						picked = true
					case !picked && !flag(row, "scope_only"):
						checks[slot] = "K"
						facts[slot] = "本段关键代表原片。"
						picked = true
					default:
						checks[slot] = "R"
					}
				}
				reply = M{
					"review_id": input["review_id"],
					"point_id":  input["point_id"],
					"section":   input["section"],
					"checks":    checks,
					"facts":     facts,
				}
			case "strict_synthesis_reduce":
				mu.Lock()
				reduceCalls++
				mu.Unlock()
				ev := extractEvidenceRowsFromInput(input)
				checked := make([]int, 0, len(ev))
				var firstDelivery int
				for _, row := range ev {
					u := num(row, "unit", 0)
					checked = append(checked, u)
					if firstDelivery == 0 && !flag(row, "contract") && !flag(row, "scope_only") {
						firstDelivery = u
					}
				}
				if firstDelivery == 0 && len(checked) > 0 {
					firstDelivery = checked[0]
				}
				// Intentionally nominate ONLY firstDelivery so server-side pinning MUST preserve
				// all section new U, abnormal checkboxes, C conflicts, and mandatory contract clauses!
				reply = M{
					"review_id":       input["review_id"],
					"point_id":        input["point_id"],
					"cluster":         input["cluster"],
					"checked_units":   checked,
					"keep_units":      []int{firstDelivery},
					"conflict_units":  []int{},
					"uncertain_units": []int{},
					"facts":           M{strconv.Itoa(firstDelivery): "本簇自有交付代表。"},
					"summary":         "本簇已完成全部原片跨段归并核对。",
				}
			case "strict_synthesis":
				ev := extractEvidenceRowsFromInput(input)
				pid := str(input, "point_id")
				seen := map[int]bool{}
				var cits []M
				for _, row := range ev {
					seen[num(row, "unit", 0)] = true
					if len(cits) < 2 && !flag(row, "scope_only") {
						cits = append(cits, M{"index": num(row, "index", 1)})
					}
				}
				if len(cits) == 0 && len(ev) > 0 {
					cits = append(cits, M{"index": 1})
				}
				mu.Lock()
				finalSeenUnits[pid] = seen
				mu.Unlock()
				reply = M{
					"review_id":     input["review_id"],
					"point_id":      pid,
					"verdict":       "doubt",
					"reason":        "存在待核疑点与异常勾选，需人工复核。",
					"reason_detail": "已核对全部分段及归并簇原文，发现新增疑点与异常勾选记录，故判待核。",
					"suggestion":    "请核实待核项与异常勾选记录原件。",
					"citations":     cits,
				}
			}
			_ = json.NewEncoder(w).Encode(M{"choices": []M{{"message": M{"content": pack(reply)}}}})
		}))
		defer gw.Close()

		// Use 65536/32768 (32768 base input budget, finalContextLimit=131072 -> 98304 final budget
		// for deepseek-flash) OR 32768/8192 so 800+ checkbox rows overflow single final synthesis
		// and trigger Level-2 lossless cluster reduction cleanly.
		model := M{
			"id":              "mock-64k",
			"url":             gw.URL,
			"context_window":  65536,
			"max_tokens":      32768,
			"max_concurrency": 1,
			"max_retries":     1,
			"timeout_sec":     60,
		}
		server := &Server{}
		ctx := withAuditModelState(context.Background())

		// Build uniform Stage-1 marks (all S, plus unit 12 = C) and run sectionSynthesis for all 8 rules.
		allRows := make([]M, len(set.reviewFacts))
		fileRefs := map[string]int{}
		var inv []M
		for role, grp := range [][]M{set.files, set.contracts} {
			for _, f := range grp {
				fileRefs[str(f, "id")] = len(inv) + 1
				inv = append(inv, M{"ref": len(inv) + 1, "name": f["name"], "contract": role == 1})
			}
		}
		for i, f := range set.reviewFacts {
			v := f.original
			row := selectionContext(M{
				"index":    i + 1,
				"unit":     i + 1,
				"file":     fileRefs[str(v.file, "id")],
				"batch":    1,
				"start":    v.start,
				"position": v.seg["locator_label"],
				"contract": v.contract,
				"text":     v.text,
			}, v)
			if i+1 == 12 {
				row["conflict"] = true
			}
			allRows[i] = row
		}
		batches := []M{{"batch": 1, "first": 0, "reason": "全部原片已逐批核验", "citations": []M{{"index": 1, "class": "S"}, {"index": 12, "class": "C"}}}}

		sharedCache := M{}
		for _, p := range points {
			rowsCopy := make([]M, len(allRows))
			for i, r := range allRows {
				rowsCopy[i] = merge(M{}, r)
			}
			input := M{
				"task":                      "strict_synthesis",
				"review_version":            compactReviewVersion,
				"synthesis_protocol":        3,
				"point_id":                  p["id"],
				"point":                     pick(p, "id", "title", "standard"),
				"file_inventory":            inv,
				"evidence":                  rowsCopy,
				"require_delivery_citation": true,
			}
			res := server.sectionSynthesis(ctx, "owner", p, set, model, batches, strictSynthesisPrompt+layeredPrompt, input, rowsCopy, nil, sectionProgress{
				cache: sharedCache,
				save:  func(k string, v M) bool { sharedCache[k] = v; return true },
			})
			if !pointFinished(res) {
				t.Fatalf("point %s did not finish: verdict=%s code=%s reason=%s", str(p, "id"), str(res, "verdict"), str(res, "diagnostic_code"), str(res, "reason"))
			}
			if num(res, "synthesis_reduce_levels", 0) < 1 {
				t.Fatalf("point %s expected multi-level reduce to activate, got levels=%d", str(p, "id"), num(res, "synthesis_reduce_levels", 0))
			}
			seen := finalSeenUnits[str(p, "id")]
			// Assert 100% preservation of C conflict (12), all 4 section new U, all abnormal checkboxes,
			// and all ledger exception/supplement/confirmed contract clauses.
			mustHave := []int{12}
			mustHave = append(mustHave, sectionNewU...)
			for u := range abnormalUnits {
				mustHave = append(mustHave, u)
			}
			mustHave = append(mustHave, set.ledger.ExceptionUnits...)
			mustHave = append(mustHave, set.ledger.SupplementUnits...)
			for _, cc := range set.ledger.Confirmed {
				mustHave = append(mustHave, cc.Unit)
			}
			for _, u := range mustHave {
				if !seen[u] {
					t.Errorf("point %s lost mandatory pinned unit %d in final synthesis", str(p, "id"), u)
				}
			}
		}

		// Verify durable JSON restart replay: round-tripping sharedCache through
		// unpack(pack(sharedCache)) (simulating DB/disk persistence across process
		// restart) must reuse every verified section/reduce receipt with ZERO extra
		// reduce calls!
		callsBefore := reduceCalls
		persistedCache := unpack(pack(sharedCache))
		rowsCopy := make([]M, len(allRows))
		for i, r := range allRows {
			rowsCopy[i] = merge(M{}, r)
		}
		input0 := M{
			"task":                      "strict_synthesis",
			"review_version":            compactReviewVersion,
			"synthesis_protocol":        3,
			"point_id":                  points[0]["id"],
			"point":                     pick(points[0], "id", "title", "standard"),
			"file_inventory":            inv,
			"evidence":                  rowsCopy,
			"require_delivery_citation": true,
		}
		reusedCnt := 0
		resResume := server.sectionSynthesis(ctx, "owner", points[0], set, model, batches, strictSynthesisPrompt+layeredPrompt, input0, rowsCopy, nil, sectionProgress{
			cache:  persistedCache,
			save:   func(k string, v M) bool { persistedCache[k] = v; return true },
			reused: func() bool { reusedCnt++; return true },
		})
		if !pointFinished(resResume) {
			t.Fatalf("resume run failed: %v", resResume)
		}
		if reduceCalls != callsBefore {
			t.Fatalf("expected 0 extra reduce calls on durable JSON cache resume, got +%d", reduceCalls-callsBefore)
		}
		if reusedCnt == 0 {
			t.Fatalf("expected reused callback to fire for cached section/reduce receipts")
		}
	})

	t.Run("irreducible_conflict_overflow_fails_safely", func(t *testing.T) {
		set, points, _, _ := buildLargeCheckboxDossier(true)
		allRows := make([]M, len(set.reviewFacts))
		fileRefs := map[string]int{}
		var inv []M
		for role, grp := range [][]M{set.files, set.contracts} {
			for _, f := range grp {
				fileRefs[str(f, "id")] = len(inv) + 1
				inv = append(inv, M{"ref": len(inv) + 1, "name": f["name"], "contract": role == 1})
			}
		}
		for i, f := range set.reviewFacts {
			v := f.original
			row := M{
				"index": i + 1, "unit": i + 1, "file": fileRefs[str(v.file, "id")],
				"batch": 1, "start": v.start, "position": v.seg["locator_label"],
				"contract": v.contract, "text": v.text, "conflict": !v.contract,
			}
			allRows[i] = row
		}
		input := M{
			"task": "strict_synthesis", "review_version": compactReviewVersion, "synthesis_protocol": 3,
			"point_id": points[0]["id"], "point": pick(points[0], "id", "title", "standard"),
			"file_inventory": inv, "evidence": allRows,
		}
		model := M{"id": "mock-64k", "url": "http://127.0.0.1:1", "context_window": 65536, "max_tokens": 32768}
		res := (&Server{}).sectionSynthesis(withAuditModelState(context.Background()), "owner", points[0], set, model, nil, strictSynthesisPrompt+layeredPrompt, input, allRows, nil, sectionProgress{})
		if str(res, "verdict") != "incomplete" || str(res, "diagnostic_code") != "section_final_too_large" {
			t.Fatalf("expected safe section_final_too_large on irreducible conflict overflow, got verdict=%s code=%s", str(res, "verdict"), str(res, "diagnostic_code"))
		}
	})
}

func TestFix1225CitationRangeRecoveryAndStrictRejection(t *testing.T) {
	v := factPassage("交付.docx", "2026年巡检记录已完成。", false)
	sources := []passage{v, v}
	evidence := []M{
		{"index": 1, "unit": 412, "file": 1, "batch": 1, "start": 0, "position": "第1段", "contract": false, "text": v.text},
		{"index": 2, "unit": 415, "file": 1, "batch": 1, "start": 0, "position": "第2段", "contract": false, "text": v.text},
	}
	baseInput := func() M {
		return M{
			"task":                      "strict_synthesis",
			"review_version":            compactReviewVersion,
			"synthesis_protocol":        3,
			"point_id":                  "GEN-02-04",
			"point":                     M{"id": "GEN-02-04", "title": "日期与时间规范"},
			"file_inventory":            []M{{"ref": 1, "name": "交付.docx", "contract": false}},
			"evidence":                  evidence,
			"require_delivery_citation": true,
		}
	}

	t.Run("out_of_range_and_duplicate_recovers_with_targeted_hint", func(t *testing.T) {
		var calls int
		var secondSysPrompt string
		gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls++
			var req struct{ Messages []M }
			_ = json.NewDecoder(r.Body).Decode(&req)
			sys := str(req.Messages[0], "content")
			q := unpack(str(req.Messages[1], "content"))
			if calls == 1 {
				if !strings.Contains(sys, "1..2") {
					t.Errorf("initial prompt missing explicit 1..N citation range hint")
				}
				reply := M{
					"review_id":     q["review_id"],
					"point_id":      "GEN-02-04",
					"verdict":       "pass",
					"reason":        "格式正常",
					"reason_detail": "已核对原文。",
					"suggestion":    "",
					"citations":     []M{{"index": 412}, {"index": 1}, {"index": 1}},
				}
				_ = json.NewEncoder(w).Encode(M{"choices": []M{{"message": M{"content": pack(reply)}}}})
				return
			}
			secondSysPrompt = sys
			reply := M{
				"review_id":     q["review_id"],
				"point_id":      "GEN-02-04",
				"verdict":       "pass",
				"reason":        "格式正常",
				"reason_detail": "已核对原文并按合法编号引用。",
				"suggestion":    "",
				"citations":     []M{{"index": 1}, {"index": 2}},
			}
			_ = json.NewEncoder(w).Encode(M{"choices": []M{{"message": M{"content": pack(reply)}}}})
		}))
		defer gw.Close()

		in := baseInput()
		model := M{"url": gw.URL, "context_window": 32768, "max_tokens": 4096, "max_retries": 1}
		res := (&Server{}).requestSynthesis(withAuditModelState(context.Background()), "o", M{"id": "GEN-02-04", "title": "日期与时间规范"}, model, synthesisRequest{strictSynthesisPrompt + layeredPrompt, in, in}, sources, nil, nil)
		if str(res, "verdict") != "pass" {
			t.Fatalf("expected recovery to pass on attempt 2, got verdict=%s code=%s reason=%s", str(res, "verdict"), str(res, "diagnostic_code"), str(res, "reason"))
		}
		if calls != 2 {
			t.Fatalf("expected 2 calls, got %d", calls)
		}
		if !strings.Contains(secondSysPrompt, "1..2") || !strings.Contains(secondSysPrompt, "[412]") || !strings.Contains(secondSysPrompt, "[1]") {
			t.Fatalf("retry hint missing exact range or integer diagnostics: %s", secondSysPrompt)
		}
	})

	t.Run("persistent_forged_index_still_strictly_rejected", func(t *testing.T) {
		gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var req struct{ Messages []M }
			_ = json.NewDecoder(r.Body).Decode(&req)
			q := unpack(str(req.Messages[1], "content"))
			reply := M{
				"review_id":     q["review_id"],
				"point_id":      "GEN-02-04",
				"verdict":       "pass",
				"reason":        "伪造编号",
				"reason_detail": "持续返回越界编号。",
				"suggestion":    "",
				"citations":     []M{{"index": 999}},
			}
			_ = json.NewEncoder(w).Encode(M{"choices": []M{{"message": M{"content": pack(reply)}}}})
		}))
		defer gw.Close()

		in := baseInput()
		model := M{"url": gw.URL, "context_window": 32768, "max_tokens": 4096, "max_retries": 1}
		res := (&Server{}).requestSynthesis(withAuditModelState(context.Background()), "o", M{"id": "GEN-02-04", "title": "日期与时间规范"}, model, synthesisRequest{strictSynthesisPrompt + layeredPrompt, in, in}, sources, nil, nil)
		if str(res, "verdict") != "incomplete" || str(res, "diagnostic_code") != "layered_final_invalid" {
			t.Fatalf("forged citation was not strictly rejected: verdict=%s code=%s", str(res, "verdict"), str(res, "diagnostic_code"))
		}
	})
}

func TestFix1225TimeoutSplitMissingGroupRepairAndUsageLogging(t *testing.T) {
	// Build a compact grouped window with 4 groups and 8 rules.
	// Attempt 1 (8 rules): stalls read_body beyond 1s timeout -> triggers slowBodyError -> splits 4+4.
	// Child 1 (4 rules): succeeds cleanly.
	// Child 2 (4 rules, opts.retries=0): accepts 3 rules, omits group 4 on rule 8 (checks_group_missing).
	// Bounded 1-pass repair: sends ONLY rule 8 with only_groups=["G4"] -> completes 8/8!
	buildWindowAndPoints := func() (strictWindow, []M) {
		file := M{"id": "c1", "name": "合同.pdf", "purpose": "contract", "parse_version_id": "pv-c1"}
		var sources []passage
		var groups []evidenceGroup
		var gRows []M
		var uRows []M
		for g := 1; g <= 4; g++ {
			first := len(sources) + 1
			for u := 1; u <= 2; u++ {
				txt := fmt.Sprintf("第%d组第%d条合成合同条款内容。", g, u)
				seg := M{"id": fmt.Sprintf("s-%d-%d", g, u), "text": txt, "locator_label": fmt.Sprintf("第%d页", len(sources)+1)}
				sources = append(sources, passage{file: file, seg: seg, text: txt, contract: true})
				uRows = append(uRows, M{"index": len(sources), "file": 1, "position": seg["locator_label"], "text": txt, "ref": sourceAlias(g-1, u-1)})
			}
			groups = append(groups, evidenceGroup{end: len(sources)})
			gRows = append(gRows, M{"key": groupLetter(g - 1), "first": first, "last": len(sources)})
		}
		w := strictWindow{
			first:   0,
			key:     "win-b24-test",
			sources: sources,
			groups:  groups,
			compact: true,
			labels:  true,
			layered: true,
			input: M{
				"task":        "strict_review",
				"batch":       24,
				"first_group": 0,
				"review_unit": "group",
				"files":       []M{{"ref": 1, "name": "合同.pdf", "contract": true}},
				"groups":      gRows,
				"units":       uRows,
				"unit_count":  len(sources),
			},
		}
		points := make([]M, 8)
		for i := 0; i < 8; i++ {
			points[i] = M{"id": fmt.Sprintf("pt-%d", i+1), "title": fmt.Sprintf("规则%d", i+1), "standard": "核对条款"}
		}
		return w, points
	}

	t.Run("timeout_split_then_bounded_only_groups_repair_completes_8of8", func(t *testing.T) {
		w, points := buildWindowAndPoints()
		var calls atomic.Int32
		var repairOnlyGroups []string
		var repairPointCount int
		var mu sync.Mutex

		gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			n := calls.Add(1)
			var req struct{ Messages []M }
			_ = json.NewDecoder(r.Body).Decode(&req)
			q := unpack(str(req.Messages[1], "content"))
			pts := maps(q["points"])
			grps := maps(q["groups"])

			// Call 1: 8-rule batch sends 200 OK headers then stalls body > 1s timeout!
			if n == 1 && len(pts) == 8 {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusOK)
				if fl, ok := w.(http.Flusher); ok {
					fl.Flush()
				}
				select {
				case <-r.Context().Done():
				case <-time.After(2 * time.Second):
				}
				return
			}

			results := make([]M, 0, len(pts))
			for idx, p := range pts {
				only := stringsOf(p["only_groups"])
				if len(only) > 0 {
					mu.Lock()
					repairOnlyGroups = append([]string(nil), only...)
					repairPointCount = len(pts)
					mu.Unlock()
				}
				checks := M{}
				for gIdx, g := range grps {
					key := str(g, "key")
					if len(only) > 0 && !has(only, key) {
						continue
					}
					// On split child 2 (call 3), omit the last group for the last rule!
					if n == 3 && idx == len(pts)-1 && gIdx == len(grps)-1 {
						continue
					}
					checks[key] = "N"
				}
				results = append(results, M{
					"point_ref": str(p, "point_ref"),
					"checks":    checks,
					"reason":    "已完成本批组核对",
				})
			}
			reply := M{"batch_id": q["batch_id"], "results": results}
			_ = json.NewEncoder(w).Encode(M{
				"choices": []M{{"message": M{"content": pack(reply)}, "finish_reason": "stop"}},
				"usage":   M{"prompt_tokens": 120, "completion_tokens": 45, "total_tokens": 165},
			})
		}))
		defer gw.Close()

		// Capture runtime telemetry JSONL log in temp dir to verify usage invariants!
		logDir := t.TempDir()
		srv := &Server{runtime: newRuntimeLog(logDir)}

		model := M{"url": gw.URL, "context_window": 32768, "max_tokens": 4096, "max_retries": 1, "timeout_sec": 1}
		ans := srv.strictBatch(withAuditModelState(context.Background()), "owner", model, compactGroupPrompt, strictGroup{w, points}, func() bool { return true }, func(strictAnswer) bool { return true })
		if ans.problem != "" || len(ans.accepted) != 8 {
			t.Fatalf("expected 8/8 accepted after split+repair, got accepted=%d problem=%q", len(ans.accepted), ans.problem)
		}
		if repairPointCount != 1 || len(repairOnlyGroups) != 1 || repairOnlyGroups[0] != "D" {
			t.Fatalf("expected bounded repair to request only 1 point and only_groups=[D], got points=%d only_groups=%v", repairPointCount, repairOnlyGroups)
		}
		if calls.Load() != 4 {
			t.Fatalf("expected exactly 4 calls (1 timeout + 2 split children + 1 bounded repair), got %d", calls.Load())
		}

		// Verify usage logging invariants:
		// (1) Timeout attempt has NO token usage fields (unknown, never logged as 0).
		// (2) Validation-failed attempt preserves exact non-zero usage tokens!
		sawTimeoutNoUsage := false
		sawValidationWithUsage := false
		entries, _ := os.ReadDir(logDir)
		for _, de := range entries {
			if de.IsDir() {
				continue
			}
			raw, err := os.ReadFile(filepath.Join(logDir, de.Name()))
			if err != nil {
				continue
			}
			for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
				if line == "" {
					continue
				}
				ev := unpack(line)
				if str(ev, "event") != "model.attempt" {
					continue
				}
				if str(ev, "reason") == "timeout" {
					if ev["prompt_tokens"] != nil || ev["completion_tokens"] != nil || ev["total_tokens"] != nil {
						t.Errorf("timeout attempt logged token usage instead of unknown/omitted: %v", ev)
					}
					sawTimeoutNoUsage = true
				}
				if str(ev, "validation_status") == "failed" {
					if num(ev, "prompt_tokens", 0) != 120 || num(ev, "completion_tokens", 0) != 45 || num(ev, "total_tokens", 0) != 165 {
						t.Errorf("validation-failed attempt dropped usage tokens: %v", ev)
					}
					sawValidationWithUsage = true
				}
			}
		}
		if !sawTimeoutNoUsage || !sawValidationWithUsage {
			t.Fatalf("missing expected telemetry assertions: sawTimeoutNoUsage=%v sawValidationWithUsage=%v", sawTimeoutNoUsage, sawValidationWithUsage)
		}
	})

	t.Run("exhausted_repair_stops_after_1_pass_and_preserves_7of8", func(t *testing.T) {
		w, points := buildWindowAndPoints()
		var calls atomic.Int32
		gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			n := calls.Add(1)
			var req struct{ Messages []M }
			_ = json.NewDecoder(r.Body).Decode(&req)
			q := unpack(str(req.Messages[1], "content"))
			pts := maps(q["points"])
			grps := maps(q["groups"])
			if n == 1 && len(pts) == 8 {
				w.WriteHeader(http.StatusOK)
				if fl, ok := w.(http.Flusher); ok {
					fl.Flush()
				}
				<-r.Context().Done()
				return
			}
			results := make([]M, 0, len(pts))
			for idx, p := range pts {
				only := stringsOf(p["only_groups"])
				checks := M{}
				for gIdx, g := range grps {
					key := str(g, "key")
					if len(only) > 0 && !has(only, key) {
						continue
					}
					// Always omit G4 on the last point (even during repair!) to test boundedness.
					if (n == 3 && idx == len(pts)-1 && gIdx == len(grps)-1) || len(only) > 0 {
						continue
					}
					checks[key] = "N"
				}
				results = append(results, M{"point_ref": str(p, "point_ref"), "checks": checks, "reason": "缺组"})
			}
			reply := M{"batch_id": q["batch_id"], "results": results}
			_ = json.NewEncoder(w).Encode(M{"choices": []M{{"message": M{"content": pack(reply)}}}})
		}))
		defer gw.Close()

		model := M{"url": gw.URL, "context_window": 32768, "max_tokens": 4096, "max_retries": 1, "timeout_sec": 1}
		ans := (&Server{}).strictBatch(withAuditModelState(context.Background()), "owner", model, compactGroupPrompt, strictGroup{w, points}, func() bool { return true }, func(strictAnswer) bool { return true })
		if ans.problem == "" || len(ans.accepted) != 7 {
			t.Fatalf("expected 7/8 preserved + clean failure on exhausted repair, got accepted=%d problem=%q", len(ans.accepted), ans.problem)
		}
		if calls.Load() != 4 {
			t.Fatalf("repair must be strictly bounded to 1 pass (4 total calls), got %d", calls.Load())
		}
	})

	t.Run("cancel_mid_repair_and_http500_never_trigger_repair", func(t *testing.T) {
		w, points := buildWindowAndPoints()
		var calls atomic.Int32
		active := atomic.Bool{}
		active.Store(true)
		gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			n := calls.Add(1)
			var req struct{ Messages []M }
			_ = json.NewDecoder(r.Body).Decode(&req)
			q := unpack(str(req.Messages[1], "content"))
			pts := maps(q["points"])
			grps := maps(q["groups"])
			if n == 1 && len(pts) == 8 {
				w.WriteHeader(http.StatusOK)
				if fl, ok := w.(http.Flusher); ok {
					fl.Flush()
				}
				<-r.Context().Done()
				return
			}
			if n == 2 {
				// HTTP 500 on child 1 must NOT trigger bounded group repair.
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = w.Write([]byte(`{"error":"upstream 500"}`))
				return
			}
			// Child 2 misses G4 and flips active=false before repair can run.
			active.Store(false)
			results := make([]M, 0, len(pts))
			for idx, p := range pts {
				checks := M{}
				for gIdx, g := range grps {
					if idx == len(pts)-1 && gIdx == len(grps)-1 {
						continue
					}
					checks[str(g, "key")] = "N"
				}
				results = append(results, M{"point_ref": str(p, "point_ref"), "checks": checks, "reason": "缺组"})
			}
			reply := M{"batch_id": q["batch_id"], "results": results}
			_ = json.NewEncoder(w).Encode(M{"choices": []M{{"message": M{"content": pack(reply)}}}})
		}))
		defer gw.Close()

		model := M{"url": gw.URL, "context_window": 32768, "max_tokens": 4096, "max_retries": 1, "timeout_sec": 1}
		ans := (&Server{}).strictBatch(withAuditModelState(context.Background()), "owner", model, compactGroupPrompt, strictGroup{w, points}, func() bool { return active.Load() }, func(strictAnswer) bool { return true })
		if ans.problem == "" {
			t.Fatalf("expected failure when HTTP 500 + cancelled")
		}
		// Exactly 3 calls: call 1 timeout, call 2 HTTP 500 (no repair!), call 3 missing group + cancelled (no repair!).
		if calls.Load() != 3 {
			t.Fatalf("expected exactly 3 calls (no repair on 500 or cancel), got %d", calls.Load())
		}
	})
}
