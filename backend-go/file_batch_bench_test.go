package main

import (
	"context"
	"encoding/json"
	"errors"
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

type fbGatewayOpts struct {
	stream           bool
	latency          time.Duration
	interruptAfter   int32
	cancel           context.CancelFunc
	failStatusAfter  int32
	failHTTPStatus   int
	forceVerdict     string
	conflictText     string
	downgradeToN     bool
	failSynthPointID string
	rawBodyHook      func(task string, rawContent string, input M)
	contractMatcher  func(point M, unitText string) string
	t                testing.TB
}

type fbGatewayMetrics struct {
	totalCalls           atomic.Int32
	reviewCalls          atomic.Int32
	sectionCalls         atomic.Int32
	synthesisCalls       atomic.Int32
	fullCalls            atomic.Int32
	contractInputBytes   atomic.Int64
	reviewContractBytes  atomic.Int64
	sectionContractBytes atomic.Int64
	synthContractBytes   atomic.Int64
	totalInputBytes      atomic.Int64
	totalHTTPBytes       atomic.Int64
	inFlight             atomic.Int32
	maxInFlight          atomic.Int32
	mu                   sync.Mutex
	synthesisSeenUnits   map[string][]int
}

func (m *fbGatewayMetrics) recordInFlight(delta int32) {
	cur := m.inFlight.Add(delta)
	if delta > 0 {
		for {
			prev := m.maxInFlight.Load()
			if cur <= prev || m.maxInFlight.CompareAndSwap(prev, cur) {
				break
			}
		}
	}
}

func writeGatewayReply(w http.ResponseWriter, stream bool, reply M) {
	raw := pack(reply)
	if stream {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, sseContent(raw)+sseDone)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(M{"choices": []M{{"message": M{"content": raw}}}})
}

func measureContractBytesInInput(input M) int64 {
	var total int64
	if cl := input["contract_ledger"]; cl != nil {
		total += int64(len(pack(cl)))
	}
	contractFiles := map[int]bool{}
	for _, f := range maps(input["files"]) {
		if flag(f, "contract") {
			contractFiles[num(f, "ref", 0)] = true
		}
	}
	for _, f := range maps(input["file_inventory"]) {
		if flag(f, "contract") {
			contractFiles[num(f, "ref", 0)] = true
		}
	}
	for _, u := range maps(input["units"]) {
		if contractFiles[num(u, "file", 0)] {
			total += int64(len(str(u, "text")))
		}
	}
	if ev, ok := input["evidence"].([]any); ok {
		for _, item := range ev {
			switch row := item.(type) {
			case map[string]any:
				if flag(row, "contract") || contractFiles[num(row, "file", 0)] {
					total += int64(len(str(row, "text")))
					total += int64(len(str(row, "text_prefix")))
					if tp, ok := row["text_parts"].([]any); ok {
						total += int64(len(pack(tp)))
					}
				}
			case []any:
				// Ledger wire format: [index, text, mark, [unit, file, batch, start, pos], ...]
				if len(row) >= 4 {
					if at, ok := row[3].([]any); ok && len(at) >= 2 {
						fRef := num(M{"n": at[1]}, "n", 0)
						if contractFiles[fRef] {
							if txt, ok := row[1].(string); ok {
								total += int64(len(txt))
							}
						}
					}
				}
			}
		}
	}
	// Honestly count every byte of any intra-request shared pool belonging to
	// a contract file so shared pool bytes are never hidden from metrics.
	if sc := object(input["shared_clauses"]); sc != nil {
		for fRefStr, pool := range sc {
			if fRef, err := strconv.Atoi(fRefStr); err == nil && contractFiles[fRef] {
				total += int64(len(pack(pool)))
			}
		}
	}
	if se := object(input["shared_endings"]); se != nil {
		for fRefStr, tail := range se {
			if fRef, err := strconv.Atoi(fRefStr); err == nil && contractFiles[fRef] {
				total += int64(len(pack(tail)))
			}
		}
	}
	return total
}

func extractEvidenceRowsFromInput(input M) []M {
	ev, ok := input["evidence"].([]any)
	if !ok {
		return nil
	}
	contractFiles := map[int]bool{}
	for _, f := range maps(input["file_inventory"]) {
		if flag(f, "contract") {
			contractFiles[num(f, "ref", 0)] = true
		}
	}
	out := make([]M, 0, len(ev))
	for _, item := range ev {
		switch row := item.(type) {
		case map[string]any:
			out = append(out, row)
		case []any:
			if len(row) >= 4 {
				at, _ := row[3].([]any)
				idx := num(M{"n": row[0]}, "n", 0)
				txt, _ := row[1].(string)
				mark, _ := row[2].(string)
				unit := 0
				fRef := 0
				batch := 0
				if len(at) >= 3 {
					unit = num(M{"n": at[0]}, "n", 0)
					fRef = num(M{"n": at[1]}, "n", 0)
					batch = num(M{"n": at[2]}, "n", 0)
				}
				m := M{
					"index":    idx,
					"text":     txt,
					"unit":     unit,
					"file":     fRef,
					"batch":    batch,
					"contract": contractFiles[fRef],
				}
				if strings.Contains(mark, "C") {
					m["conflict"] = true
				}
				if strings.Contains(mark, "U") {
					m["uncertain"] = true
				}
				if strings.Contains(mark, "N") {
					m["scope_only"] = true
				}
				out = append(out, m)
			}
		}
	}
	return out
}

func newFileBatchMockGateway(opts fbGatewayOpts) (*httptest.Server, *fbGatewayMetrics) {
	metrics := &fbGatewayMetrics{synthesisSeenUnits: map[string][]int{}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		metrics.recordInFlight(1)
		defer metrics.recordInFlight(-1)

		rawHTTPBody, err := io.ReadAll(r.Body)
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		var req struct {
			Messages []M  `json:"messages"`
			Stream   bool `json:"stream"`
		}
		if err := json.Unmarshal(rawHTTPBody, &req); err != nil || len(req.Messages) != 2 {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		metrics.totalHTTPBytes.Add(int64(len(rawHTTPBody)))
		callNum := metrics.totalCalls.Add(1)
		if opts.failHTTPStatus > 0 && opts.failStatusAfter > 0 && callNum >= opts.failStatusAfter {
			w.WriteHeader(opts.failHTTPStatus)
			_, _ = w.Write([]byte(`{"error":{"message":"mock auth/billing stop"}}`))
			return
		}
		if opts.latency > 0 {
			time.Sleep(opts.latency)
		}
		rawContent := str(req.Messages[1], "content")
		metrics.totalInputBytes.Add(int64(len(rawContent)))
		input := unpack(rawContent)
		cb := measureContractBytesInInput(input)
		metrics.contractInputBytes.Add(cb)
		switch str(input, "task") {
		case "strict_review":
			metrics.reviewContractBytes.Add(cb)
		case "strict_synthesis_section":
			metrics.sectionContractBytes.Add(cb)
		case "strict_synthesis":
			metrics.synthContractBytes.Add(cb)
		}
		if opts.rawBodyHook != nil {
			opts.rawBodyHook(str(input, "task"), rawContent, input)
		}

		var reply M
		switch str(input, "task") {
		case "strict_review":
			metrics.reviewCalls.Add(1)
			units := maps(input["units"])
			groups := maps(input["groups"])
			pts := maps(input["points"])
			contractFiles := map[int]bool{}
			for _, f := range maps(input["files"]) {
				if flag(f, "contract") {
					contractFiles[num(f, "ref", 0)] = true
				}
			}
			results := make([]M, 0, len(pts))
			for _, p := range pts {
				pRef := str(p, "point_ref")
				onlySet := map[string]bool{}
				for _, gname := range stringsOf(p["only_groups"]) {
					onlySet[gname] = true
				}
				checks := M{}
				for _, g := range groups {
					key := str(g, "key")
					if len(onlySet) > 0 && !onlySet[key] {
						continue
					}
					first := num(g, "first", 1)
					last := num(g, "last", first)
					if opts.downgradeToN {
						checks[key] = "N"
						continue
					}
					groupMarks := M{}
					for uIdx := first; uIdx <= last && uIdx <= len(units); uIdx++ {
						u := units[uIdx-1]
						ref := str(u, "ref")
						txt := str(u, "text")
						if opts.contractMatcher != nil && contractFiles[num(u, "file", 0)] {
							if mk := opts.contractMatcher(p, txt); mk != "" && mk != "N" {
								groupMarks[ref] = mk
							}
						} else if opts.conflictText != "" && strings.Contains(txt, opts.conflictText) {
							groupMarks[ref] = "C"
						} else if uIdx == first {
							groupMarks[ref] = "S"
						}
					}
					if len(groupMarks) == 0 {
						checks[key] = "N"
					} else {
						checks[key] = groupMarks
					}
				}
				resRow := M{
					"checks": checks,
					"reason": "已完成本批原文核对。",
				}
				if pRef != "" {
					resRow["point_ref"] = pRef
				} else {
					resRow["point_id"] = str(p, "id")
				}
				results = append(results, resRow)
			}
			reply = M{"batch_id": input["batch_id"], "results": results}

		case "strict_synthesis_section":
			metrics.sectionCalls.Add(1)
			rows := maps(input["evidence"])
			checks := M{}
			facts := M{}
			pickedKey := false
			for j, row := range rows {
				slot := strconv.Itoa(num(row, "slot", j+1))
				switch {
				case flag(row, "conflict"):
					checks[slot] = "C"
					facts[slot] = "发现冲突原文，提交最终综合核实。"
					pickedKey = true
				case flag(row, "uncertain"):
					checks[slot] = "U"
					facts[slot] = "存在待核疑点，提交最终综合核实。"
					pickedKey = true
				case !pickedKey && !flag(row, "scope_only"):
					checks[slot] = "K"
					facts[slot] = "保留关键交付/合同原件供最终综合对照。"
					pickedKey = true
				default:
					checks[slot] = "R"
				}
			}
			if !pickedKey && len(rows) > 0 {
				slot := strconv.Itoa(num(rows[0], "slot", 1))
				checks[slot] = "K"
				facts[slot] = "保留代表性原件。"
			}
			reply = M{
				"review_id": input["review_id"],
				"point_id":  input["point_id"],
				"section":   input["section"],
				"checks":    checks,
				"facts":     facts,
			}

		case "strict_synthesis":
			rows := extractEvidenceRowsFromInput(input)
			pid := str(input, "point_id")
			if opts.failSynthPointID != "" && pid == opts.failSynthPointID {
				metrics.synthesisCalls.Add(1)
				writeGatewayReply(w, opts.stream || req.Stream, M{})
				return
			}
			metrics.mu.Lock()
			seenUnits := make([]int, 0, len(rows))
			for _, row := range rows {
				if u := num(row, "unit", 0); u > 0 {
					seenUnits = append(seenUnits, u)
				}
			}
			metrics.synthesisSeenUnits[pid] = seenUnits
			metrics.mu.Unlock()

			// Check if this is fullOriginalRequest (has expected_groups & group_ranges).
			isFull := num(input, "expected_groups", 0) > 0 && input["group_ranges"] != nil
			if isFull {
				metrics.fullCalls.Add(1)
			} else {
				metrics.synthesisCalls.Add(1)
			}

			verdict := "pass"
			if opts.forceVerdict != "" {
				verdict = opts.forceVerdict
			}

			// Collect citations covering every batch/section + contract + conflicts/uncertains.
			cites := []int{}
			citedSet := map[int]bool{}
			addCite := func(idx int) {
				if idx > 0 && !citedSet[idx] {
					citedSet[idx] = true
					cites = append(cites, idx)
				}
			}

			seenBatch := map[int]bool{}
			hasDelivery := false
			hasContract := false
			hasConflict := false
			hasUncertain := false
			for _, row := range rows {
				idx := num(row, "index", 0)
				if flag(row, "conflict") {
					addCite(idx)
					hasConflict = true
					if !flag(row, "contract") && !flag(row, "scope_only") {
						hasDelivery = true
					}
				}
				if flag(row, "uncertain") {
					addCite(idx)
					hasUncertain = true
					if !flag(row, "contract") && !flag(row, "scope_only") {
						hasDelivery = true
					}
				}
				if !flag(row, "scope_only") {
					bNum := num(row, "batch", 0)
					if bNum > 0 && !seenBatch[bNum] {
						seenBatch[bNum] = true
						addCite(idx)
						if flag(row, "contract") {
							hasContract = true
						} else {
							hasDelivery = true
						}
					}
				}
			}
			// Cover section_findings if sectioned.
			for _, sf := range maps(input["section_findings"]) {
				if rawRefs, ok := sf["citation_indices"].([]any); ok {
					picked := false
					for _, raw := range rawRefs {
						idx := num(M{"n": raw}, "n", 0)
						if idx >= 1 && idx <= len(rows) && !flag(rows[idx-1], "scope_only") {
							addCite(idx)
							picked = true
							if flag(rows[idx-1], "contract") {
								hasContract = true
							} else {
								hasDelivery = true
							}
							break
						}
					}
					if !picked && len(rawRefs) > 0 {
						addCite(num(M{"n": rawRefs[0]}, "n", 0))
					}
				}
			}
			// Guarantee at least one delivery and one contract citation if available.
			if !hasDelivery {
				for _, row := range rows {
					if !flag(row, "contract") && !flag(row, "scope_only") {
						addCite(num(row, "index", 0))
						hasDelivery = true
						break
					}
				}
				if !hasDelivery && len(rows) > 0 {
					addCite(num(rows[0], "index", 0))
				}
			}
			if !hasContract {
				for _, row := range rows {
					if flag(row, "contract") && !flag(row, "scope_only") {
						addCite(num(row, "index", 0))
						hasContract = true
						break
					}
				}
			}
			if len(cites) == 0 && len(rows) > 0 {
				addCite(num(rows[0], "index", 0))
			}

			reason := "经对照合同条款与全部交付原件，本项满足验收要求。"
			suggestion := ""
			if verdict == "fail" || verdict == "doubt" || verdict == "missing" {
				reason = "经跨材料核验存在需核实的分歧或不符。"
				suggestion = "请对照原件核实并补充说明。"
			}
			reply = M{
				"point_id":      pid,
				"review_id":     input["review_id"],
				"verdict":       verdict,
				"reason":        reason,
				"reason_detail": "已逐份核对交付记录与合同条款，无遗漏。",
				"suggestion":    suggestion,
				"citations":     cites,
			}
			if hasConflict {
				reply["conflict_resolution"] = "已逐条核对冲突原文并确认最终处理依据。"
			}
			if hasUncertain {
				reply["uncertainty_resolution"] = "已逐条核实疑点原文并确认依据充分。"
			}
			if isFull {
				groupChecks := M{}
				if rawGR, ok := input["group_ranges"].([]any); ok {
					for _, raw := range rawGR {
						triple, _ := raw.([]any)
						if len(triple) == 3 {
							gNo := num(M{"n": triple[0]}, "n", 0)
							firstIdx := num(M{"n": triple[1]}, "n", 0)
							groupChecks[strconv.Itoa(gNo)] = fmt.Sprintf("S%d", firstIdx)
						}
					}
				}
				expBatches := num(input, "expected_batches", 1)
				notes := make([]string, expBatches)
				for i := range notes {
					notes[i] = fmt.Sprintf("第%d批已完整核验。", i+1)
				}
				reply["group_checks"] = groupChecks
				reply["batch_notes"] = notes
			}
		default:
			w.WriteHeader(http.StatusBadRequest)
			return
		}

		writeGatewayReply(w, opts.stream || req.Stream, reply)
		if opts.interruptAfter > 0 && opts.cancel != nil && callNum >= opts.interruptAfter {
			opts.cancel()
		}
	}))
	return srv, metrics
}

func makeScalePoints8() []M {
	return []M{
		{
			"id": "pt-completeness", "code": "G-01", "builtin": "completeness",
			"title": "交付材料齐备性", "category": "completeness", "rule_type": "mandatory",
			"standard":       "按合同第1条与第3条核对月度巡检报告、系统维护报告、总结报告及演练记录齐备性。",
			"contract_basis": "第 1 页至第 3 页", "requires_contract_basis": true, "severity": "major",
		},
		{
			"id": "pt-timeline", "code": "G-02", "builtin": "timeline",
			"title": "服务时间链一致性", "category": "timeline", "rule_type": "mandatory",
			"standard":       "核对全部交付材料中的服务期间、巡检日期和频次是否满足合同第2条要求。",
			"contract_basis": "第 2 页", "requires_contract_basis": true, "severity": "major",
		},
		{
			"id": "pt-contradiction", "code": "G-03", "builtin": "contradiction",
			"title": "跨材料事实矛盾核查", "category": "contradiction", "rule_type": "mandatory",
			"standard":       "核对汇总总结、资产台账、巡检报告与应急演练记录间是否存在跨文件矛盾。",
			"contract_basis": "第 4 页", "requires_contract_basis": true, "severity": "critical",
		},
		{
			"id": "pt-scope", "code": "G-04", "builtin": "scope",
			"title": "合同服务范围核查", "category": "scope", "rule_type": "mandatory",
			"standard":       "核对交付物覆盖的系统对象与服务内容是否在合同第5条约定范围及除外条款内。",
			"contract_basis": "第 5 页", "requires_contract_basis": true, "severity": "major",
		},
		{
			"id": "pt-opt-sla", "code": "C-01", "title": "SLA响应时限达标",
			"category": "custom", "rule_type": "custom", "review_group": "sla",
			"standard":       "核对故障响应时间是否符合合同第12条约定的30分钟响应要求。",
			"contract_basis": "第 12 页", "requires_contract_basis": true, "severity": "normal",
		},
		{
			"id": "pt-opt-drill", "code": "C-02", "title": "应急演练频次与记录",
			"category": "custom", "rule_type": "custom", "review_group": "drill",
			"standard":       "核对应急演练记录是否满足合同第20条每半年至少开展一次的要求。",
			"contract_basis": "第 20 页", "requires_contract_basis": true, "severity": "normal",
		},
		{
			"id": "pt-opt-training", "code": "C-03", "title": "运维培训交付核验",
			"category": "custom", "rule_type": "custom", "review_group": "training",
			"standard":       "核对运维培训签到记录与课件是否符合合同第35条要求。",
			"contract_basis": "第 35 页", "requires_contract_basis": true, "severity": "normal",
		},
		{
			"id": "pt-opt-security", "code": "C-04", "title": "信息安全与保密合规",
			"category": "custom", "rule_type": "custom", "review_group": "security",
			"standard":       "核对运维交付记录是否满足合同第50条安全审计与保密义务。",
			"contract_basis": "第 50 页", "requires_contract_basis": true, "severity": "normal",
		},
	}
}

func buildScale17Plus1Fixture() (evidenceSet, []M) {
	var files, contracts []M
	var passages []passage

	addFile := func(id, name, purpose string, contract bool, segs []struct {
		page int
		text string
	}) {
		f := M{
			"id":               id,
			"snapshot_file_id": id,
			"name":             name,
			"purpose":          purpose,
			"sha256":           digest([]byte(id + ":" + name + fmt.Sprintf(":%d", len(segs)))),
			"parse_version_id": "pv-" + id,
			"parse_status":     "parsed",
			"checkbox_state":   "complete",
			"checkbox_review":  M{"version": 1, "checked": 0, "unchecked": 0, "unknown": 0},
		}
		if contract {
			contracts = append(contracts, f)
		} else {
			files = append(files, f)
		}
		for idx, sg := range segs {
			locType := "docx_paragraph"
			locLabel := fmt.Sprintf("第 %d 段", idx+1)
			meta := M{"paragraph": idx + 1}
			if contract {
				locType = "pdf_page"
				locLabel = fmt.Sprintf("第 %d 页", sg.page)
				meta = M{"page": sg.page}
			}
			seg := M{
				"id":            fmt.Sprintf("%s-s%d", id, idx+1),
				"locator_type":  locType,
				"locator_label": locLabel,
				"locator_meta":  meta,
				"text":          sg.text,
				"parse_source":  "text",
			}
			passages = append(passages, passage{
				file:     f,
				seg:      seg,
				text:     sg.text,
				contract: contract,
				layered:  true,
			})
		}
	}

	// 12 distinct monthly inspection reports (12 delivery files).
	for m := 1; m <= 12; m++ {
		dateStr := fmt.Sprintf("2026-%02d-15", m)
		segs := []struct {
			page int
			text string
		}{
			{1, fmt.Sprintf("2026年%d月机房例行巡检报告\n巡检日期：%s\n执行记录编号：INS-2026-%02d\n巡检对象：核心生产集群", m, dateStr, m)},
			{1, fmt.Sprintf("到场时间：%s 09:00 | 离场时间：%s 11:30 | 巡检状态：正常，已完成全部12项例行检查，无异常项。", dateStr, dateStr)},
			{1, fmt.Sprintf("2026年%d月巡检结论：机房供电、温湿度、存储阵列及核心业务节点运行稳定，满足合同月度巡检要求。", m)},
		}
		addFile(fmt.Sprintf("deliv-ins-%02d", m), fmt.Sprintf("2026年%02d月巡检报告.docx", m), "delivery", false, segs)
	}

	// 5 additional diverse delivery files -> 17 total delivery files (C(17,2)=136 pairs).
	addFile("deliv-summary", "2026年度半年服务总结.docx", "delivery", false, []struct {
		page int
		text string
	}{
		{1, "2026年上半年运维服务总结报告\n服务期间：2026-01-01 至 2026-06-30\n累计完成12次例行巡检。"},
		{1, "本期已完成系统维护升级，并在2026-03-20顺利完成业务容灾演练与运维培训。"},
	})
	addFile("deliv-maint", "系统维护报告.docx", "delivery", false, []struct {
		page int
		text string
	}{
		{1, "2026年上半年系统维护与补丁升级报告\n维护工单号：WO-2026-088\n维护对象：核心生产集群"},
		{1, "维护日期：2026-04-10，响应时间15分钟，已完成版本升级并复测通过，系统运行正常。"},
	})
	addFile("deliv-inv", "资产清单台账2026.docx", "delivery", false, []struct {
		page int
		text string
	}{
		{1, "2026年度运维资产清单台账（有效期：2026年）"},
		{1, "系统名称 | 资产编号 | 有效期 | 状态\n业务交易库 | DB-01 | 2026年 | 有效"},
	})
	addFile("deliv-drill", "2026年应急演练记录.docx", "delivery", false, []struct {
		page int
		text string
	}{
		{1, "2026年上半年应急演练记录\n演练日期：2026-03-20\n演练对象：DB-01"},
		{1, "演练结果：DB-01 容灾切换演练已完成并验证通过，RTO 12分钟满足合同要求。"},
	})
	addFile("deliv-train", "2026年运维培训签到记录.docx", "delivery", false, []struct {
		page int
		text string
	}{
		{1, "2026年运维技术培训记录与签到表\n培训日期：2026-05-18\n参训人数：18人"},
		{1, "培训内容涵盖系统安全审计、保密规范与日常运维操作手册，培训已完成并签认。"},
	})

	// 1 large 66-page contract (~850 runes/page => ~56,000 runes ≈ 45k tokens, matching #63).
	filler := strings.Repeat("乙方应严格按照国家信息安全与数据中心运维规范执行服务保障，留存完整可追溯的纸质及电子台账记录并接受甲方抽查复核。", 12)
	contractSegs := make([]struct {
		page int
		text string
	}, 66)
	for p := 1; p <= 66; p++ {
		var body string
		switch p {
		case 1:
			body = "第一条 交付材料齐备性要求：乙方应按期提交月度巡检报告、系统维护报告、半年服务总结及应急演练记录。" + filler
		case 2:
			body = "第二条 服务周期与频次：服务期限为2026-01-01至2026-12-31，乙方须每月开展不少于一次现场巡检。" + filler
		case 3:
			body = "第三条 验收文档提交规范：全部验收材料应包含完整签认、日期与执行编号。" + filler
		case 4:
			body = "第四条 跨材料一致性要求：汇总总结、台账清单与单次执行记录的数据应保持一致。" + filler
		case 5:
			body = "第五条 合同服务范围与除外条款：本合同覆盖核心生产集群及配套资产清单；第三方自建测试环境除外，不适用本条款。" + filler
		case 12:
			body = "第十二条 SLA响应时限：重大故障须在30分钟内响应，4小时内恢复。" + filler
		case 20:
			body = "第二十条 应急演练义务：乙方每半年应至少开展一次核心数据库容灾应急演练并提交演练记录。" + filler
		case 35:
			body = "第三十五条 运维培训要求：乙方应于服务期内组织不少于一次运维技术培训并提交签到记录。" + filler
		case 50:
			body = "第五十条 信息安全与保密合规：乙方运维人员须遵守安全审计与保密规范，严禁违规导出敏感数据。" + filler
		default:
			body = fmt.Sprintf("第%d条 通用服务保障与考核细则（第%d页）：乙方须按标准运维流程落实日常监控、故障处置与变更审批。%s", p, p, filler)
		}
		contractSegs[p-1] = struct {
			page int
			text string
		}{page: p, text: body}
	}
	addFile("contract-66p", "2026年度运维服务合同_66页.pdf", "contract", true, contractSegs)

	facts := make([]reviewFact, len(passages))
	for i, p := range passages {
		facts[i] = reviewFact{
			offset:   i,
			original: p,
			summary:  "完整原文切片",
			source:   passage{text: localAnchor(p.text)},
		}
	}
	set := evidenceSet{
		passages:    passages,
		files:       files,
		contracts:   contracts,
		reviewStage: "standard",
		compact:     true,
		layered:     true,
		reviewFacts: facts,
	}
	return set, makeScalePoints8()
}

func makeAuditBodyV6(set evidenceSet, points []M, model M, fileBatch bool) M {
	body := M{
		"review_version":          compactReviewVersion,
		"group_labels":            true,
		"layered_synthesis":       true,
		"shared_evidence_version": sharedEvidenceVersion,
		"inspection_clock_check":  true,
		"checkbox_state":          "complete",
		"materials":               set.files,
		"contracts":               set.contracts,
		"points":                  points,
		"model":                   model,
		"results":                 []M{},
		"summary":                 M{},
		"coverage": M{
			"state":             "complete",
			"total_segments":    len(set.reviewFacts),
			"reviewed_segments": len(set.reviewFacts),
			"total_files":       len(set.files) + len(set.contracts),
			"reviewed_files":    len(set.files) + len(set.contracts),
			"rule_review": M{
				"state":       "running",
				"total_units": len(set.reviewFacts),
			},
		},
	}
	if fileBatch {
		body["file_batch_version"] = fileBatchVersion
	}
	return body
}

// TestFileBatchScale17Plus1Comparison proves end-to-end scale improvement of
// file_batch_version=1 vs legacy file_batch_version=0 on 17 deliveries +
// 66-page contract + 8 rules (4 mandatory + 4 optional).
func TestFileBatchScale17Plus1Comparison(t *testing.T) {
	const mockLatency = 12 * time.Millisecond

	runMode := func(useFileBatch bool) (ordered []M, body M, metrics *fbGatewayMetrics, elapsed time.Duration, tempStore *memTempArtifactStore) {
		set, points := buildScale17Plus1Fixture()
		srv, m := newFileBatchMockGateway(fbGatewayOpts{latency: mockLatency, t: t})
		defer srv.Close()

		model := M{
			"id":              "mock-32k",
			"url":             srv.URL,
			"context_window":  32768,
			"max_tokens":      4096,
			"max_concurrency": 3,
			"max_retries":     0,
			"timeout_sec":     60,
		}
		body = makeAuditBodyV6(set, points, model, useFileBatch)
		tempStore = newMemTempArtifactStore()
		server := &Server{}
		ctx := withAuditModelState(context.Background())

		start := time.Now()
		ordered = server.runStrictPlan(ctx, "owner-bench", body, set, model, "", strictExecution{
			pipeline:     true,
			active:       func() bool { return true },
			persist:      func(_ string, progress func(M)) bool { progress(M{}); return true },
			auditID:      fmt.Sprintf("audit-scale-%v", useFileBatch),
			resumeRootID: fmt.Sprintf("audit-scale-%v", useFileBatch),
			tempStore:    tempStore,
		})
		elapsed = time.Since(start)
		return ordered, body, m, elapsed, tempStore
	}

	legacyRows, legacyBody, legacyMetrics, legacyElapsed, _ := runMode(false)
	fbRows, fbBody, fbMetrics, fbElapsed, fbTemp := runMode(true)

	countTooLarge := func(rows []M) int {
		n := 0
		for _, r := range rows {
			if str(r, "diagnostic_code") == "section_final_too_large" {
				n++
			}
		}
		return n
	}
	countFinished := func(rows []M) int {
		n := 0
		for _, r := range rows {
			if pointFinished(r) && isHexSHA256(str(r, "strict_digest")) {
				n++
			}
		}
		return n
	}

	legacyTooLarge := countTooLarge(legacyRows)
	fbTooLarge := countTooLarge(fbRows)
	legacyDone := countFinished(legacyRows)
	fbDone := countFinished(fbRows)

	legacyContractBytes := legacyMetrics.contractInputBytes.Load()
	fbContractBytes := fbMetrics.contractInputBytes.Load()
	reductionPct := 0.0
	if legacyContractBytes > 0 {
		reductionPct = float64(legacyContractBytes-fbContractBytes) / float64(legacyContractBytes) * 100
	}
	speedup := float64(legacyElapsed) / float64(max(int64(1), int64(fbElapsed)))

	legacyTotalInputBytes := legacyMetrics.totalInputBytes.Load()
	fbTotalInputBytes := fbMetrics.totalInputBytes.Load()
	legacyTotalHTTPBytes := legacyMetrics.totalHTTPBytes.Load()
	fbTotalHTTPBytes := fbMetrics.totalHTTPBytes.Load()
	totalWireReductionPct := 0.0
	if legacyTotalInputBytes > 0 {
		totalWireReductionPct = float64(legacyTotalInputBytes-fbTotalInputBytes) / float64(legacyTotalInputBytes) * 100
	}
	httpReductionPct := 0.0
	if legacyTotalHTTPBytes > 0 {
		httpReductionPct = float64(legacyTotalHTTPBytes-fbTotalHTTPBytes) / float64(legacyTotalHTTPBytes) * 100
	}

	t.Logf("17+1 Scale Comparison (8 rules, 66p contract, 12ms mock latency):")
	t.Logf("  LEGACY (AUDIT_FILE_BATCH=0): done=%d/8, section_final_too_large=%d, calls=%d (review=%d, section=%d, synth=%d), contract_bytes=%d (review=%d, section=%d, synth=%d), user_bytes=%d, http_body_bytes=%d, wall=%v",
		legacyDone, legacyTooLarge, legacyMetrics.totalCalls.Load(), legacyMetrics.reviewCalls.Load(), legacyMetrics.sectionCalls.Load(), legacyMetrics.synthesisCalls.Load(),
		legacyContractBytes, legacyMetrics.reviewContractBytes.Load(), legacyMetrics.sectionContractBytes.Load(), legacyMetrics.synthContractBytes.Load(),
		legacyTotalInputBytes, legacyTotalHTTPBytes, legacyElapsed)
	t.Logf("  BATCH1 (AUDIT_FILE_BATCH=1): done=%d/8, section_final_too_large=%d, calls=%d (review=%d, section=%d, synth=%d), contract_bytes=%d (review=%d, section=%d, synth=%d), user_bytes=%d, http_body_bytes=%d, wall=%v",
		fbDone, fbTooLarge, fbMetrics.totalCalls.Load(), fbMetrics.reviewCalls.Load(), fbMetrics.sectionCalls.Load(), fbMetrics.synthesisCalls.Load(),
		fbContractBytes, fbMetrics.reviewContractBytes.Load(), fbMetrics.sectionContractBytes.Load(), fbMetrics.synthContractBytes.Load(),
		fbTotalInputBytes, fbTotalHTTPBytes, fbElapsed)
	t.Logf("  IMPROVEMENT: contract_bytes_reduction=%.1f%%, user_bytes_reduction=%.1f%%, http_body_reduction=%.1f%%, wall_speedup=%.2fx", reductionPct, totalWireReductionPct, httpReductionPct, speedup)
	if fbTooLarge != 0 {
		t.Fatalf("expected 0 section_final_too_large in file_batch_version=1, got %d", fbTooLarge)
	}
	if fbDone != 8 {
		for _, r := range fbRows {
			t.Logf("row %s: verdict=%s code=%s reason=%s", str(r, "point_id"), str(r, "verdict"), str(r, "diagnostic_code"), str(r, "reason"))
		}
		t.Fatalf("expected 8/8 complete rules in file_batch_version=1, got %d/8", fbDone)
	}
	if reductionPct < 60.0 {
		t.Fatalf("expected >= 60%% contract input bytes reduction, got %.1f%% (legacy=%d, fb=%d)", reductionPct, legacyContractBytes, fbContractBytes)
	}
	if fbTotalInputBytes >= legacyTotalInputBytes || fbTotalHTTPBytes >= legacyTotalHTTPBytes {
		t.Fatalf("expected actual HTTP wire bytes reduction (fb < legacy), got user=%d/%d http=%d/%d",
			fbTotalInputBytes, legacyTotalInputBytes, fbTotalHTTPBytes, legacyTotalHTTPBytes)
	}
	if fbElapsed >= legacyElapsed {
		t.Fatalf("expected wall-clock speedup under 12ms mock latency, got fb=%v >= legacy=%v", fbElapsed, legacyElapsed)
	}

	// Verify 100% continuous segment/unit coverage & 136-pair cross-material coverage.
	cov := object(fbBody["coverage"])
	rr := object(cov["rule_review"])
	if !strictComplete(rr) {
		t.Fatalf("expected strictComplete=true, got rule_review=%+v", rr)
	}
	cm := object(cov["cross_material"])
	if str(cm, "state") != "complete" || num(cm, "compared_pairs", 0) != 136 || num(cm, "total_pairs", 0) != 136 {
		t.Fatalf("expected 136/136 cross_material complete, got %+v", cm)
	}
	if num(cov, "file_batches_total", 0) <= 0 || num(cov, "file_batches_done", 0) != num(cov, "file_batches_total", 0) {
		t.Fatalf("expected file_batches_done == file_batches_total > 0, got %v/%v", cov["file_batches_done"], cov["file_batches_total"])
	}

	// Verify Stage-0/1/2 temp artifacts were persisted and 5-gate release logic works.
	arts, err := fbTemp.ListByAudit(context.Background(), "owner-bench", "audit-scale-true")
	if err != nil || len(arts) == 0 {
		t.Fatalf("expected temp artifacts checkpointed during run, got len=%d err=%v", len(arts), err)
	}
	if okRel, reason := canReleaseTempArtifactsWithChild("interrupted", fbBody, false); okRel || reason != "operation_not_completed" {
		t.Fatalf("interrupted audit must retain temp artifacts, got ok=%v reason=%s", okRel, reason)
	}
	if okRel, reason := canReleaseTempArtifactsWithChild("completed", fbBody, true); okRel || reason != "active_resume_child" {
		t.Fatalf("active resume child must block temp artifact release, got ok=%v reason=%s", okRel, reason)
	}
	if okRel, reason := canReleaseTempArtifactsWithChild("completed", fbBody, false); !okRel {
		t.Fatalf("completed 8/8 audit should satisfy all 5 temp artifact release gates, got reason=%s", reason)
	}

	// Verify reportBodyView strips internal file_batch_version & digest markers while keeping UI coverage visible.
	view := reportBodyView(nil, Audit{ID: "audit-scale-true", OwnerID: "owner-bench"}, Operation{ID: "op-1", Status: "completed"}, unpack(pack(fbBody)))
	if view["file_batch_version"] != nil {
		t.Fatalf("reportBodyView must strip internal file_batch_version")
	}
	for _, r := range maps(view["results"]) {
		if r["strict_digest"] != nil || r["cross_screen_digest"] != nil || r["pulled_contract_units"] != nil {
			t.Fatalf("reportBodyView must strip internal result markers: %+v", r)
		}
	}
	viewCov := object(view["coverage"])
	if object(viewCov["cross_material"]) == nil || num(viewCov, "file_batches_total", 0) == 0 {
		t.Fatalf("reportBodyView must keep coverage.cross_material and file_batches_* visible: %+v", viewCov)
	}
	_ = legacyBody
}

// TestFileBatchCleanShort3Plus1FastPath proves a clean short 3+1 package stays
// on the existing direct fast path with 0 extra LLM calls vs SHARE-1223.
func TestFileBatchCleanShort3Plus1FastPath(t *testing.T) {
	buildShort3Plus1 := func() (evidenceSet, []M) {
		var files, contracts []M
		var passages []passage
		add := func(id, name, text string, contract bool) {
			f := M{
				"id": id, "snapshot_file_id": id, "name": name,
				"purpose":          map[bool]string{true: "contract", false: "delivery"}[contract],
				"sha256":           digest([]byte(id + text)),
				"parse_version_id": "pv-" + id,
				"parse_status":     "parsed",
				"checkbox_state":   "complete",
				"checkbox_review":  M{"version": 1, "checked": 0, "unchecked": 0, "unknown": 0},
			}
			if contract {
				contracts = append(contracts, f)
			} else {
				files = append(files, f)
			}
			seg := M{"id": id + "-s1", "locator_type": "docx_paragraph", "locator_label": "第 1 段", "locator_meta": M{"paragraph": 1}, "text": text, "parse_source": "text"}
			passages = append(passages, passage{file: f, seg: seg, text: text, contract: contract, layered: true})
		}
		add("f1", "2026年01月巡检报告.docx", "巡检日期：2026-01-15，执行记录编号：INS-01，到场时间：2026-01-15 09:00，离场时间：2026-01-15 10:00，系统运行正常。", false)
		add("f2", "2026年02月系统维护报告.docx", "维护日期：2026-02-20，维护工单号：WO-02，已完成版本升级并复测通过。", false)
		add("f3", "2026年培训签到记录.docx", "培训日期：2026-03-05，参训人数：12人，运维培训已完成并签认。", false)
		add("c1", "简化服务合同.pdf", "第一条 乙方应按期开展巡检、维护及运维培训并提交对应记录。", true)
		facts := make([]reviewFact, len(passages))
		for i, p := range passages {
			facts[i] = reviewFact{offset: i, original: p, summary: "短包原文", source: passage{text: localAnchor(p.text)}}
		}
		pts := makeScalePoints8()[:4]
		return evidenceSet{passages: passages, files: files, contracts: contracts, reviewStage: "standard", compact: true, layered: true, reviewFacts: facts}, pts
	}

	runShort := func(fileBatch bool) (int32, int32, int32, []M, M) {
		set, pts := buildShort3Plus1()
		srv, m := newFileBatchMockGateway(fbGatewayOpts{t: t})
		defer srv.Close()
		model := M{"id": "mock-64k", "url": srv.URL, "context_window": 65536, "max_tokens": 8192, "max_concurrency": 2, "max_retries": 0}
		if fileBatch {
			set.index = buildEvidenceIndex(set, nil)
			if shouldUseFileBatch(set, model) {
				t.Fatalf("clean short 3+1 package must return shouldUseFileBatch=false")
			}
		}
		body := makeAuditBodyV6(set, pts, model, fileBatch)
		rows := (&Server{}).runStrictPlan(withAuditModelState(context.Background()), "owner-short", body, set, model, "", strictExecution{
			pipeline: true,
			active:   func() bool { return true },
			persist:  func(_ string, p func(M)) bool { p(M{}); return true },
		})
		return m.totalCalls.Load(), m.reviewCalls.Load(), m.synthesisCalls.Load() + m.fullCalls.Load(), rows, body
	}

	callsLegacy, revLegacy, directLegacy, rowsLegacy, _ := runShort(false)
	callsFB, revFB, directFB, rowsFB, bodyFB := runShort(true)

	t.Logf("Clean Short 3+1 Fast Path: legacy_calls=%d (review=%d, direct=%d), file_batch_calls=%d (review=%d, direct=%d)",
		callsLegacy, revLegacy, directLegacy, callsFB, revFB, directFB)
	if callsFB != callsLegacy {
		t.Fatalf("clean short 3+1 must incur 0 extra LLM calls: legacy=%d, file_batch=%d", callsLegacy, callsFB)
	}
	if revFB != 0 || directFB != 4 || len(rowsFB) != 4 || len(rowsLegacy) != 4 {
		t.Fatalf("expected all 4 rules on 1-call-per-rule direct fast path: review=%d direct=%d", revFB, directFB)
	}
	cm := object(object(bodyFB["coverage"])["cross_material"])
	if str(cm, "state") != "complete" || num(cm, "compared_pairs", 0) != 3 {
		t.Fatalf("expected pure-Go 3/3 cross_material on short package, got %+v", cm)
	}
}

// TestFileBatchAdversarial3FileAliasBridgeAndAntiSilentPass verifies:
// (a1) Active 3-file alias bridge (Summary <-> Valid Inventory <-> Drill Log)
//
//	forces all 3 units verbatim and prevents silent pass,
//
// (a2) Expired alias forces doubt + manual_review_required (never silent pass),
// (a3) Conflicting overlapping aliases force doubt + manual_review_required.
func TestFileBatchAdversarial3FileAliasBridgeAndAntiSilentPass(t *testing.T) {
	cases := []struct {
		name           string
		invFiles       []struct{ id, name, text string }
		modelVerdict   string
		wantDiagCode   string
		wantMinCiteCnt int
	}{
		{
			name: "active_3file_conflict_bridge_blocks_silent_pass",
			invFiles: []struct{ id, name, text string }{
				{"f-inv", "资产台账2026.docx", "系统名称 | 资产编号 | 有效期 | 状态\n核心库 | DB-03 | 2026年 | 有效"},
			},
			modelVerdict:   "pass",
			wantDiagCode:   "conflict_bridge",
			wantMinCiteCnt: 3,
		},
		{
			name: "expired_alias_forces_doubt_manual_review",
			invFiles: []struct{ id, name, text string }{
				{"f-inv-exp", "资产台账2024.docx", "核心库=DB-03，有效期2024年"},
			},
			modelVerdict:   "pass",
			wantDiagCode:   "expired_alias_ambiguity",
			wantMinCiteCnt: 2,
		},
		{
			name: "conflicting_overlapping_aliases_force_doubt_manual_review",
			invFiles: []struct{ id, name, text string }{
				{"f-inv-a", "资产台账A_2026.docx", "核心库=DB-03，有效期：2026年"},
				{"f-inv-b", "资产台账B_2026.docx", "核心库=DB-05，有效期：2026年"},
			},
			modelVerdict:   "not_applicable",
			wantDiagCode:   "ambiguous_alias",
			wantMinCiteCnt: 2,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var files, contracts []M
			var passages []passage
			add := func(id, name, text string, contract bool) {
				f := M{
					"id": id, "snapshot_file_id": id, "name": name,
					"purpose":          map[bool]string{true: "contract", false: "delivery"}[contract],
					"sha256":           digest([]byte(id + ":" + text)),
					"parse_version_id": "pv-" + id,
					"parse_status":     "parsed",
					"checkbox_state":   "complete",
					"checkbox_review":  M{"version": 1, "checked": 0, "unchecked": 0, "unknown": 0},
				}
				if contract {
					contracts = append(contracts, f)
				} else {
					files = append(files, f)
				}
				seg := M{"id": id + "-s1", "locator_type": "docx_paragraph", "locator_label": "第 1 段", "locator_meta": M{"paragraph": 1}, "text": text, "parse_source": "text"}
				passages = append(passages, passage{file: f, seg: seg, text: text, contract: contract, layered: true})
			}

			add("f-sum", "2026年半年服务总结.docx", "2026年Q1服务总结：核心库已完成应急演练并验证通过。", false)
			for _, inv := range tc.invFiles {
				add(inv.id, inv.name, inv.text, false)
			}
			add("f-drill", "2026年应急演练记录.docx", "2026-03-15 应急演练日志：DB-03 应急演练已取消，未执行。", false)
			// Add 2 extra ordinary delivery files so activeDeliveryCount > 4 triggers full Stage 0->1->2->3 file-batch path.
			add("f-extra1", "2026年01月巡检报告.docx", "巡检日期：2026-01-10，执行记录编号：INS-101，机房巡检正常。", false)
			add("f-extra2", "2026年02月巡检报告.docx", "巡检日期：2026-02-10，执行记录编号：INS-102，机房巡检正常。", false)
			add("c-main", "运维服务合同.pdf", "第一条 乙方应确保汇总总结、资产台账与应急演练记录一致，不得虚报演练完成。", true)

			facts := make([]reviewFact, len(passages))
			for i, p := range passages {
				facts[i] = reviewFact{offset: i, original: p, summary: "原文", source: passage{text: localAnchor(p.text)}}
			}
			set := evidenceSet{passages: passages, files: files, contracts: contracts, reviewStage: "standard", compact: true, layered: true, reviewFacts: facts}
			pts := []M{
				{
					"id": "pt-contradiction", "code": "G-03", "builtin": "contradiction",
					"title": "跨材料事实矛盾核查", "category": "contradiction", "rule_type": "mandatory",
					"standard": "核对汇总总结、台账与演练日志是否存在矛盾。", "requires_contract_basis": true, "severity": "critical",
				},
			}
			srv, metrics := newFileBatchMockGateway(fbGatewayOpts{forceVerdict: tc.modelVerdict, t: t})
			defer srv.Close()
			model := M{"id": "mock-32k", "url": srv.URL, "context_window": 32768, "max_tokens": 4096, "max_concurrency": 2, "max_retries": 0}
			body := makeAuditBodyV6(set, pts, model, true)

			rows := (&Server{}).runStrictPlan(withAuditModelState(context.Background()), "owner-adv", body, set, model, "", strictExecution{
				pipeline: true,
				active:   func() bool { return true },
				persist:  func(_ string, p func(M)) bool { p(M{}); return true },
			})
			if len(rows) != 1 {
				t.Fatalf("expected 1 row, got %d", len(rows))
			}
			row := rows[0]
			if str(row, "verdict") != "doubt" {
				t.Fatalf("anti-silent-pass failed: expected verdict=doubt, got %q (code=%q reason=%q)", str(row, "verdict"), str(row, "diagnostic_code"), str(row, "reason"))
			}
			if !flag(row, "manual_review_required") || !flag(row, "synthesis_review_required") {
				t.Fatalf("expected manual_review_required=true & synthesis_review_required=true, got %+v", row)
			}
			if str(row, "diagnostic_code") != tc.wantDiagCode {
				t.Fatalf("expected diagnostic_code=%s, got %s", tc.wantDiagCode, str(row, "diagnostic_code"))
			}
			cites := maps(row["citations"])
			distinctFiles := map[string]bool{}
			for _, c := range cites {
				distinctFiles[str(c, "snapshot_file_id")] = true
			}
			if len(distinctFiles) < tc.wantMinCiteCnt {
				t.Fatalf("expected citations from >=%d distinct files, got %d (%v)", tc.wantMinCiteCnt, len(distinctFiles), distinctFiles)
			}
			// Verify Stage-3 synthesis received the bridge units verbatim!
			seen := metrics.synthesisSeenUnits["pt-contradiction"]
			seenSet := map[int]bool{}
			for _, u := range seen {
				seenSet[u] = true
			}
			if !seenSet[1] || !seenSet[2] {
				t.Fatalf("expected bridge source & inventory units forced verbatim into Stage-3 synthesis, got units=%v", seen)
			}
			// Verify markReviewCoverage propagates manual_review_required to summary.
			markReviewCoverage(body)
			if !flag(object(body["summary"]), "manual_review_required") {
				t.Fatalf("expected summary.manual_review_required=true")
			}
		})
	}
}

// TestFileBatchAdversarialRenamedReformattedCopyBlocked proves that a renamed,
// reformatted copy (different sha256, different filename, same normalized text)
// is clustered by Stage-2 crossScreen and blocked from counting as 2 independent
// delivery files in checkedFinding / evidenceIdentity.
func TestFileBatchAdversarialRenamedReformattedCopyBlocked(t *testing.T) {
	f1 := M{"id": "dup-a", "snapshot_file_id": "dup-a", "name": "2026年03月巡检报告_原件.docx", "purpose": "delivery", "sha256": digest([]byte("raw-bytes-A")), "parse_version_id": "pv-a", "parse_status": "parsed", "checkbox_state": "complete"}
	f2 := M{"id": "dup-b", "snapshot_file_id": "dup-b", "name": "2026年03月巡检报告_重命名重排.docx", "purpose": "delivery", "sha256": digest([]byte("raw-bytes-B-reformatted")), "parse_version_id": "pv-b", "parse_status": "parsed", "checkbox_state": "complete"}
	c1 := M{"id": "c-dup", "snapshot_file_id": "c-dup", "name": "服务合同.pdf", "purpose": "contract", "sha256": digest([]byte("contract")), "parse_version_id": "pv-c", "parse_status": "parsed", "checkbox_state": "complete"}

	textA := "2026年3月机房例行巡检报告：巡检日期 2026-03-15，执行记录编号 INS-03，机房温湿度与存储阵列运行正常，无异常。"
	textB := "2026年3月 机房例行巡检报告；巡检日期：2026-03-15  执行记录编号：INS-03  机房温湿度与存储阵列运行正常！无异常"
	textC := "第一条 乙方须提交真实独立的交付记录。"

	p1 := passage{file: f1, seg: M{"id": "s1", "locator_type": "docx_paragraph", "locator_label": "第1段", "text": textA}, text: textA, layered: true}
	p2 := passage{file: f2, seg: M{"id": "s2", "locator_type": "docx_paragraph", "locator_label": "第1段", "text": textB}, text: textB, layered: true}
	pc := passage{file: c1, seg: M{"id": "sc", "locator_type": "pdf_page", "locator_label": "第1页", "text": textC}, text: textC, contract: true, layered: true}

	set := evidenceSet{
		passages:  []passage{p1, p2, pc},
		files:     []M{f1, f2},
		contracts: []M{c1},
		fileBatch: true,
		reviewFacts: []reviewFact{
			{offset: 0, original: p1, summary: "原件A"},
			{offset: 1, original: p2, summary: "重排副本B"},
			{offset: 2, original: pc, summary: "合同"},
		},
	}
	set.index = buildEvidenceIndex(set, nil)

	cs := runCrossScreenForSet(&set)
	if len(cs.DuplicateClusters) != 1 || cs.DuplicateClusters[0].Kind != "dup_reformatted_copy" {
		t.Fatalf("expected dup_reformatted_copy cluster, got %+v", cs.DuplicateClusters)
	}
	if set.reviewFacts[0].original.dupCluster == "" || set.reviewFacts[0].original.dupCluster != set.reviewFacts[1].original.dupCluster {
		t.Fatalf("expected identical dupCluster stamped on both reformatted copies, got %q vs %q",
			set.reviewFacts[0].original.dupCluster, set.reviewFacts[1].original.dupCluster)
	}

	// Also verify evidenceIdentity directly respects _dup_cluster.
	f1Cloned := merge(merge(M{}, f1), M{"_dup_cluster": "dup-a"})
	f2Cloned := merge(merge(M{}, f2), M{"_dup_cluster": "dup-a"})
	if evidenceIdentity(f1Cloned) != evidenceIdentity(f2Cloned) {
		t.Fatalf("evidenceIdentity must collapse same _dup_cluster files")
	}

	// checkedFinding for contradiction citing BOTH reformatted copies must downgrade fail -> doubt (insufficient_cross_evidence)!
	point := M{"id": "pt-contra", "builtin": "contradiction", "category": "contradiction", "title": "跨材料矛盾"}
	sources := []passage{set.reviewFacts[0].original, set.reviewFacts[1].original, set.reviewFacts[2].original}
	modelReply := M{
		"point_id":   "pt-contra",
		"verdict":    "fail",
		"reason":     "两份巡检报告存在矛盾。",
		"suggestion": "核对两份报告原件。",
		"citations":  []any{M{"index": 1}, M{"index": 2}},
	}
	checked := checkedFinding(point, sources, false, modelReply, nil, nil)
	if str(checked, "verdict") != "doubt" || str(checked, "diagnostic_code") != "insufficient_cross_evidence" {
		t.Fatalf("renamed reformatted copy must NOT satisfy len(delivery)>=2: got verdict=%s code=%s",
			str(checked, "verdict"), str(checked, "diagnostic_code"))
	}
}

// TestFileBatchAdversarialInterruptResumeAndMonotonicHazards verifies:
// (c) interrupting mid-batch -> resuming with same resumeRootID skips completed
// batches AND monotonically preserves verified C/U hazards even if the model
// tries to downgrade them on retry.
func TestFileBatchAdversarialInterruptResumeAndMonotonicHazards(t *testing.T) {
	set, _ := buildScale17Plus1Fixture()
	pts := makeScalePoints8()[:2] // 2 mandatory rules for focused multi-batch resume test
	tempStore := newMemTempArtifactStore()

	// Phase 1: Run and interrupt mid-Stage-1 after 4 calls, injecting a 'C' conflict on "2026-01-15".
	ctx1, cancel1 := context.WithCancel(withAuditModelState(context.Background()))
	defer cancel1()
	srv1, m1 := newFileBatchMockGateway(fbGatewayOpts{
		interruptAfter: 4,
		cancel:         cancel1,
		conflictText:   "2026-01-15",
		t:              t,
	})
	defer srv1.Close()

	model1 := M{"id": "mock-32k", "url": srv1.URL, "context_window": 32768, "max_tokens": 4096, "max_concurrency": 1, "max_retries": 0}
	body1 := makeAuditBodyV6(set, pts, model1, true)
	server := &Server{}
	res1 := server.runStrictPlan(ctx1, "owner-res", body1, set, model1, "", strictExecution{
		pipeline:     true,
		active:       func() bool { return ctx1.Err() == nil },
		persist:      func(_ string, p func(M)) bool { p(M{}); return true },
		auditID:      "audit-root-1",
		resumeRootID: "audit-root-1",
		tempStore:    tempStore,
	})
	if res1 != nil {
		t.Fatalf("expected interrupted run to return nil, got %d rows", len(res1))
	}
	phase1ReviewCalls := m1.reviewCalls.Load()
	doneAfterInterrupt := num(object(body1["coverage"]), "file_batches_done", 0)
	totalBatches := num(object(body1["coverage"]), "file_batches_total", 0)
	if doneAfterInterrupt == 0 || doneAfterInterrupt >= totalBatches {
		t.Fatalf("expected mid-batch interrupt (0 < done < total), got %d/%d (reviewCalls=%d)", doneAfterInterrupt, totalBatches, phase1ReviewCalls)
	}
	arts, err := tempStore.ListByAudit(context.Background(), "owner-res", "audit-root-1")
	if err != nil || len(arts) == 0 {
		t.Fatalf("expected checkpointed temp artifacts preserved on interrupt, got len=%d err=%v", len(arts), err)
	}

	// Verify monotonic hazard C was persisted in tempStore!
	hasPersistedC := false
	for _, art := range arts {
		if strings.HasPrefix(art.Name, "fb_hazards:") {
			for _, v := range object(art.Payload["hazards"]) {
				if v == "C" {
					hasPersistedC = true
				}
			}
		}
	}
	if !hasPersistedC {
		t.Fatalf("expected persisted C hazard in tempStore after Phase 1")
	}

	// Phase 2: Resume with same resumeRootID, child auditID="audit-child-2", and model trying to downgrade to 'N'!
	srv2, m2 := newFileBatchMockGateway(fbGatewayOpts{
		downgradeToN: true,
		t:            t,
	})
	defer srv2.Close()
	model2 := M{"id": "mock-32k", "url": srv2.URL, "context_window": 32768, "max_tokens": 4096, "max_concurrency": 2, "max_retries": 0}
	body2 := makeAuditBodyV6(set, pts, model2, true)
	body2["strict_retry"] = true
	body2["resume_full_text"] = true
	body2["point_batches"] = unpack(pack(body1["point_batches"]))
	body2["_parent_audit_id"] = "audit-root-1"

	res2 := server.runStrictPlan(withAuditModelState(context.Background()), "owner-res", body2, set, model2, "", strictExecution{
		pipeline:     true,
		active:       func() bool { return true },
		persist:      func(_ string, p func(M)) bool { p(M{}); return true },
		auditID:      "audit-child-2",
		resumeRootID: "audit-root-1",
		tempStore:    tempStore,
	})
	if len(res2) != 2 {
		t.Fatalf("expected resumed run to complete 2/2 points, got %d", len(res2))
	}
	for _, r := range res2 {
		if !pointFinished(r) || !isHexSHA256(str(r, "strict_digest")) {
			t.Fatalf("resumed point not completed cleanly: %+v", r)
		}
	}
	// Completed batches from Phase 1 must have been SKIPPED on resume!
	phase2ReviewCalls := m2.reviewCalls.Load()
	if phase2ReviewCalls >= int32(totalBatches) {
		t.Fatalf("expected resume to skip %d completed batches: phase2ReviewCalls=%d, totalBatches=%d",
			doneAfterInterrupt, phase2ReviewCalls, totalBatches)
	}
	// Verify the C mark from Phase 1 survived monotonically in body2["point_batches"]!
	foundMonotonicC := false
	for _, entries := range object(body2["point_batches"]) {
		for _, rec := range object(entries) {
			if strings.Contains(str(object(rec), "marks"), "C") {
				foundMonotonicC = true
			}
		}
	}
	if !foundMonotonicC {
		t.Fatalf("expected C hazard to be preserved monotonically across resume")
	}
	t.Logf("Interrupt/Resume: phase1_done=%d/%d (calls=%d), phase2_remaining_review_calls=%d, monotonic_C=%v",
		doneAfterInterrupt, totalBatches, phase1ReviewCalls, phase2ReviewCalls, foundMonotonicC)
}

// TestFileBatchAdversarialFreshAuditZeroCrossTaskReuse proves a fresh audit on
// the exact same files has 0 cross-task verdict/receipt reuse.
func TestFileBatchAdversarialFreshAuditZeroCrossTaskReuse(t *testing.T) {
	set, _ := buildScale17Plus1Fixture()
	pts := makeScalePoints8()[:2]
	tempStore := newMemTempArtifactStore()
	server := &Server{}

	srv1, m1 := newFileBatchMockGateway(fbGatewayOpts{t: t})
	defer srv1.Close()
	model1 := M{"id": "mock-32k", "url": srv1.URL, "context_window": 32768, "max_tokens": 4096, "max_concurrency": 2, "max_retries": 0}
	body1 := makeAuditBodyV6(set, pts, model1, true)
	rows1 := server.runStrictPlan(withAuditModelState(context.Background()), "owner-iso", body1, set, model1, "", strictExecution{
		pipeline:     true,
		active:       func() bool { return true },
		persist:      func(_ string, p func(M)) bool { p(M{}); return true },
		auditID:      "audit-fresh-1",
		resumeRootID: "audit-fresh-1",
		tempStore:    tempStore,
	})
	if len(rows1) != 2 {
		t.Fatalf("audit 1 failed")
	}

	// Fresh Audit 2 on the EXACT same files, even sharing tempStore and attempting to inject audit 1's point_batches!
	srv2, m2 := newFileBatchMockGateway(fbGatewayOpts{t: t})
	defer srv2.Close()
	model2 := M{"id": "mock-32k", "url": srv2.URL, "context_window": 32768, "max_tokens": 4096, "max_concurrency": 2, "max_retries": 0}
	body2 := makeAuditBodyV6(set, pts, model2, true)
	body2["point_batches"] = unpack(pack(body1["point_batches"])) // adversarial leak attempt
	rows2 := server.runStrictPlan(withAuditModelState(context.Background()), "owner-iso", body2, set, model2, "", strictExecution{
		pipeline:     true,
		active:       func() bool { return true },
		persist:      func(_ string, p func(M)) bool { p(M{}); return true },
		auditID:      "audit-fresh-2",
		resumeRootID: "audit-fresh-2",
		tempStore:    tempStore,
	})
	if len(rows2) != 2 {
		t.Fatalf("audit 2 failed")
	}
	if m2.reviewCalls.Load() != m1.reviewCalls.Load() || m2.synthesisCalls.Load() != m1.synthesisCalls.Load() {
		t.Fatalf("fresh audit must have 0 cross-task reuse: audit1=(review=%d,synth=%d) vs audit2=(review=%d,synth=%d)",
			m1.reviewCalls.Load(), m1.synthesisCalls.Load(), m2.reviewCalls.Load(), m2.synthesisCalls.Load())
	}
}

// TestFileBatchAdversarialStreamingConcurrencyOne verifies streaming protocol
// completes cleanly with strict concurrency=1 and <=10 groups per batch.
func TestFileBatchAdversarialStreamingConcurrencyOne(t *testing.T) {
	set, _ := buildScale17Plus1Fixture()
	pts := makeScalePoints8()[:4]
	// On a 32k/16k streaming model (only ~12k input runes available for final
	// synthesis), match the actual relevant contract clauses per rule while
	// still sending all 66/66 contract pages verbatim in Stage 1.
	srv, metrics := newFileBatchMockGateway(fbGatewayOpts{
		stream:  true,
		latency: 5 * time.Millisecond,
		contractMatcher: func(p M, txt string) string {
			switch str(p, "id") {
			case "pt-completeness":
				if strings.Contains(txt, "第一条") || strings.Contains(txt, "第三条") {
					return "S"
				}
			case "pt-timeline":
				if strings.Contains(txt, "第二条") {
					return "S"
				}
			case "pt-contradiction":
				if strings.Contains(txt, "第四条") {
					return "S"
				}
			case "pt-scope":
				if strings.Contains(txt, "第五条") {
					return "S"
				}
			}
			return "N"
		},
		t: t,
	})
	defer srv.Close()

	// Intentionally pass max_concurrency=4 with text_protocol=stream to prove runtime clamps to 1!
	model := M{
		"id":              "mock-stream",
		"url":             srv.URL,
		"text_protocol":   textStream,
		"context_window":  32768,
		"max_tokens":      16384,
		"max_concurrency": 4,
		"max_retries":     0,
	}
	body := makeAuditBodyV6(set, pts, model, true)
	rows := (&Server{}).runStrictPlan(withAuditModelState(context.Background()), "owner-stream", body, set, model, "", strictExecution{
		pipeline:     true,
		active:       func() bool { return true },
		persist:      func(_ string, p func(M)) bool { p(M{}); return true },
		auditID:      "audit-stream-1",
		resumeRootID: "audit-stream-1",
		tempStore:    newMemTempArtifactStore(),
	})
	if len(rows) != 4 {
		t.Fatalf("expected 4 completed rows on stream, got %d", len(rows))
	}
	for _, r := range rows {
		if !pointFinished(r) || !isHexSHA256(str(r, "strict_digest")) {
			t.Fatalf("streaming point failed: %+v", r)
		}
	}
	if metrics.maxInFlight.Load() != 1 {
		t.Fatalf("streaming protocol must enforce max_concurrency=1, observed maxInFlight=%d", metrics.maxInFlight.Load())
	}
	if !strictComplete(object(object(body["coverage"])["rule_review"])) {
		t.Fatalf("expected strictComplete=true on stream")
	}
}

// TestFileBatchAdversarialAuthBillingStopPreservesCheckpoints verifies HTTP
// 401/402/403 stops immediately while preserving all completed checkpoints.
func TestFileBatchAdversarialAuthBillingStopPreservesCheckpoints(t *testing.T) {
	for _, status := range []int{http.StatusUnauthorized, http.StatusPaymentRequired, http.StatusForbidden} {
		t.Run(fmt.Sprintf("HTTP_%d", status), func(t *testing.T) {
			set, _ := buildScale17Plus1Fixture()
			pts := makeScalePoints8()[:2]
			tempStore := newMemTempArtifactStore()

			srv, metrics := newFileBatchMockGateway(fbGatewayOpts{
				failStatusAfter: 3,
				failHTTPStatus:  status,
				t:               t,
			})
			defer srv.Close()

			model := M{"id": "mock-stop", "url": srv.URL, "context_window": 32768, "max_tokens": 4096, "max_concurrency": 1, "max_retries": 0}
			body := makeAuditBodyV6(set, pts, model, true)
			ctx := withAuditModelState(context.Background())
			ctx.Value(auditModelKey{}).(*auditModelState).stopOnAccess = true

			rows := (&Server{}).runStrictPlan(ctx, "owner-stop", body, set, model, "", strictExecution{
				pipeline:     true,
				active:       func() bool { return true },
				persist:      func(_ string, p func(M)) bool { p(M{}); return true },
				auditID:      fmt.Sprintf("audit-stop-%d", status),
				resumeRootID: fmt.Sprintf("audit-stop-%d", status),
				tempStore:    tempStore,
			})
			if rows != nil {
				t.Fatalf("expected nil return on HTTP %d stop, got %d rows", status, len(rows))
			}
			if !auditModelStopped(ctx) || auditStopCode(ctx) != status {
				t.Fatalf("expected auditStopCode=%d, got stopped=%v code=%d", status, auditModelStopped(ctx), auditStopCode(ctx))
			}
			// Must stop promptly without draining remaining batches.
			if calls := metrics.totalCalls.Load(); calls > 4 {
				t.Fatalf("expected immediate stop after HTTP %d on call 3, got %d total calls", status, calls)
			}
			// Prior completed batch receipts must be preserved in tempStore and point_batches.
			arts, err := tempStore.ListByAudit(context.Background(), "owner-stop", fmt.Sprintf("audit-stop-%d", status))
			if err != nil || len(arts) < 2 {
				t.Fatalf("expected preserved checkpoints in tempStore after HTTP %d, got len=%d err=%v", status, len(arts), err)
			}
			if num(object(body["coverage"]), "file_batches_done", 0) < 2 {
				t.Fatalf("expected >=2 completed file batches preserved before HTTP %d stop, got %v", status, object(body["coverage"])["file_batches_done"])
			}
		})
	}
}

// TestFileBatchLegacySnapshotsUntouchedAndLiveProgressGuard verifies:
// (g) v1-v6/SHARE legacy snapshots stay 100% untouched (no file_batches/cross_material fields),
// live_audit.go never publishes rules before cross-material screening completes,
// and task_progress.go projects 3-track fields & caps percent at 99 while pending.
func TestFileBatchLegacySnapshotsUntouchedAndLiveProgressGuard(t *testing.T) {
	// 1. Legacy v6/SHARE snapshot (file_batch_version absent) remains untouched.
	t.Setenv("AUDIT_FILE_BATCH", "0")
	if fileBatchEnabledFromEnv() {
		t.Fatalf("expected AUDIT_FILE_BATCH=0 to disable fileBatchEnabledFromEnv")
	}
	legacySnap := M{
		"review_version":          compactReviewVersion,
		"group_labels":            true,
		"layered_synthesis":       true,
		"shared_evidence_version": sharedEvidenceVersion,
		"materials":               []M{},
		"contracts":               []M{},
		"points":                  []M{{"id": "p1"}},
		"results":                 []M{{"point_id": "p1", "verdict": "pass", "strict_digest": digest([]byte("legacy"))}},
		"coverage":                M{"state": "complete", "rule_review": M{"state": "complete", "synthesis_state": "complete", "total_points": 1, "synthesized_points": 1, "total_pairs": 1, "checked_pairs": 1}},
	}
	if fileBatchReview(legacySnap) {
		t.Fatalf("legacy SHARE snapshot must NOT activate fileBatchReview")
	}
	legacyView := reportBodyView(nil, Audit{ID: "legacy-1", OwnerID: "o1"}, Operation{ID: "op-l1", Status: "completed"}, unpack(pack(legacySnap)))
	legacyCov := object(legacyView["coverage"])
	if legacyCov["cross_material"] != nil || legacyCov["file_batches_done"] != nil || legacyCov["file_batches_total"] != nil {
		t.Fatalf("legacy snapshot must not gain file_batch coverage fields: %+v", legacyCov)
	}

	// 2. live_audit.go must NEVER publish a rule or bump results_version prior to cross_material completion.
	meta := M{}
	initLiveAudit(meta, []M{{"id": "p1"}, {"id": "p2"}})
	partialReport := M{
		"coverage": M{
			"file_batches_done":    3,
			"file_batches_total":   10,
			"cross_material_state": "pending",
			"cross_material":       M{"state": "pending", "compared_pairs": 0, "total_pairs": 136},
		},
		"results": []M{
			{"point_id": "p1", "verdict": "pass", "strict_digest": digest([]byte("premature"))},
			{"point_id": "p2", "verdict": "pass", "strict_digest": digest([]byte("partial")), "file_batch_partial": true},
		},
	}
	updateLivePoints(meta, partialReport, "verifying", nil)
	if num(meta, "results_version", -1) != 0 {
		t.Fatalf("live_audit must NOT increment results_version before cross_material completes, got %v", meta["results_version"])
	}
	if num(meta, "remaining_points", -1) != 2 {
		t.Fatalf("live_audit must keep remaining_points=2 while cross_material is pending, got %v", meta["remaining_points"])
	}
	for _, st := range maps(meta["point_states"]) {
		if str(st, "state") == "completed" {
			t.Fatalf("live_audit must NOT mark point completed while cross_material is pending: %+v", st)
		}
	}
	liveView := unpack(pack(partialReport))
	exposeLiveAudit(liveView, meta, "running")
	if len(maps(liveView["results"])) != 0 {
		t.Fatalf("exposeLiveAudit must NOT publish results while cross_material is pending, got %d", len(maps(liveView["results"])))
	}

	// Once cross_material completes, p1 (with valid strict_digest and !file_batch_partial) publishes; p2 (file_batch_partial=true) stays in checking!
	object(partialReport["coverage"])["cross_material_state"] = "complete"
	object(object(partialReport["coverage"])["cross_material"])["state"] = "complete"
	updateLivePoints(meta, partialReport, "synthesizing", nil)
	if num(meta, "results_version", 0) != 1 {
		t.Fatalf("expected results_version=1 after cross_material complete (p1 completed, p2 partial stays checking), got %v", meta["results_version"])
	}
	if num(meta, "remaining_points", -1) != 1 {
		t.Fatalf("expected remaining_points=1 (p1 complete, p2 partial blocked), got %v", meta["remaining_points"])
	}

	// 3. task_progress.go projects file_batches_* and cross_material_state, caps percent at 99 while pending, and coerces running->incomplete when stopped.
	progOut := M{"percent": 100}
	opBody := M{
		"checkbox_state":       "complete",
		"coverage_state":       "complete",
		"rule_review_state":    "complete",
		"synthesis_state":      "complete",
		"review_unit":          "group",
		"total_groups":         10,
		"total_points":         2,
		"total_pairs":          20,
		"checked_pairs":        20,
		"synthesized_points":   2,
		"file_batches_done":    8,
		"file_batches_total":   10,
		"cross_material_state": "running",
	}
	addAuditProgress(progOut, Operation{Type: "audit", Status: "running"}, opBody)
	if num(progOut, "file_batches_done", 0) != 8 || num(progOut, "file_batches_total", 0) != 10 || str(progOut, "cross_material_state") != "running" {
		t.Fatalf("task_progress failed to project 3-track fields: %+v", progOut)
	}
	if num(progOut, "percent", 0) != 99 {
		t.Fatalf("task_progress must cap percent at 99 while cross_material_state=running, got %v", progOut["percent"])
	}
	stoppedOut := M{"percent": 100}
	addAuditProgress(stoppedOut, Operation{Type: "audit", Status: "interrupted"}, opBody)
	if str(stoppedOut, "cross_material_state") != "incomplete" || num(stoppedOut, "percent", 0) != 99 {
		t.Fatalf("stopped task must coerce cross_material_state running->incomplete and cap percent, got %+v", stoppedOut)
	}
}

// BenchmarkFileBatchScale17Plus1 benchmarks end-to-end 17 delivery files +
// 66-page contract + 8 rules comparing AUDIT_FILE_BATCH=0 vs AUDIT_FILE_BATCH=1.
func BenchmarkFileBatchScale17Plus1(b *testing.B) {
	for _, tc := range []struct {
		name      string
		fileBatch bool
	}{
		{"LegacyV6_FileBatch0", false},
		{"FileBatchV1_FileBatch1", true},
	} {
		b.Run(tc.name, func(b *testing.B) {
			var totalContractBytes int64
			var totalCalls int64
			var totalDone int64
			var totalTooLarge int64

			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				set, points := buildScale17Plus1Fixture()
				srv, m := newFileBatchMockGateway(fbGatewayOpts{t: b})
				model := M{
					"id":              "mock-32k",
					"url":             srv.URL,
					"context_window":  32768,
					"max_tokens":      4096,
					"max_concurrency": 3,
					"max_retries":     0,
					"timeout_sec":     60,
				}
				body := makeAuditBodyV6(set, points, model, tc.fileBatch)
				rows := (&Server{}).runStrictPlan(withAuditModelState(context.Background()), "owner-bench", body, set, model, "", strictExecution{
					pipeline:     true,
					active:       func() bool { return true },
					persist:      func(_ string, p func(M)) bool { p(M{}); return true },
					auditID:      fmt.Sprintf("bench-%s-%d", tc.name, i),
					resumeRootID: fmt.Sprintf("bench-%s-%d", tc.name, i),
					tempStore:    newMemTempArtifactStore(),
				})
				srv.Close()
				totalContractBytes += m.contractInputBytes.Load()
				totalCalls += int64(m.totalCalls.Load())
				for _, r := range rows {
					if pointFinished(r) {
						totalDone++
					}
					if str(r, "diagnostic_code") == "section_final_too_large" {
						totalTooLarge++
					}
				}
			}
			b.StopTimer()
			n := float64(max(1, b.N))
			b.ReportMetric(float64(totalContractBytes)/n, "contract-B/op")
			b.ReportMetric(float64(totalCalls)/n, "llm-calls/op")
			b.ReportMetric(float64(totalDone)/n, "done-rules/op")
			b.ReportMetric(float64(totalTooLarge)/n, "too-large/op")
		})
	}
}

// TestFileBatchC1ContractFullCoverageAndAdversarialCounterexamples reproduces
// Codex C1 + #118:
//  1. Page 60 (unit 106) ZX91 + ALL 66 page tails QApage001END..QApage066END
//     MUST be sent verbatim to the model per rule AND ZX91 cited/caught.
//  2. 3rd obligation (OBL3), distant exception (EX58), cross-contract supplement
//     (SUP99), and contract table row (TBL77) MUST all be sent verbatim to the
//     model AND pulled verbatim into Stage-3 synthesis without section_final_too_large.
func TestFileBatchC1ContractFullCoverageAndAdversarialCounterexamples(t *testing.T) {
	t.Run("page60_ZX91_and_all_66_page_tails", func(t *testing.T) {
		set, points := buildScale17Plus1Fixture()
		page60Unit := 0
		contractPage := 0
		for i := range set.passages {
			if !set.passages[i].contract {
				continue
			}
			contractPage++
			tail := fmt.Sprintf(" QApage%03dEND", contractPage)
			if contractPage == 60 {
				tail += " 规定乙方须在每次应急演练后提供蓝色签章回执ZX91。"
				page60Unit = i + 1
			}
			set.passages[i].text += tail
			set.passages[i].seg["text"] = set.passages[i].text
			set.reviewFacts[i].original = set.passages[i]
		}
		if contractPage != 66 || page60Unit != 106 {
			t.Fatalf("expected 66 contract pages with page 60 at unit 106, got pages=%d page60Unit=%d", contractPage, page60Unit)
		}

		var mu sync.Mutex
		seenPageTailsByPoint := map[string]map[string]bool{}
		seenZX91InReview := 0
		seenZX91InSynth := map[string]bool{}

		srv, _ := newFileBatchMockGateway(fbGatewayOpts{
			conflictText: "ZX91",
			rawBodyHook: func(task, rawContent string, input M) {
				mu.Lock()
				defer mu.Unlock()
				if task == "strict_review" {
					if strings.Contains(rawContent, "ZX91") {
						seenZX91InReview++
					}
					for _, p := range maps(input["points"]) {
						pid := str(p, "id")
						if seenPageTailsByPoint[pid] == nil {
							seenPageTailsByPoint[pid] = map[string]bool{}
						}
						for _, u := range maps(input["units"]) {
							txt := str(u, "text")
							for pg := 1; pg <= 66; pg++ {
								marker := fmt.Sprintf("QApage%03dEND", pg)
								if strings.Contains(txt, marker) {
									seenPageTailsByPoint[pid][marker] = true
								}
							}
						}
					}
				}
				if task == "strict_synthesis" {
					if strings.Contains(rawContent, "ZX91") {
						seenZX91InSynth[str(input, "point_id")] = true
					}
				}
			},
			t: t,
		})
		defer srv.Close()

		model := M{"id": "mock-32k", "url": srv.URL, "context_window": 32768, "max_tokens": 4096, "max_concurrency": 3, "max_retries": 0}
		body := makeAuditBodyV6(set, points, model, true)
		rows := (&Server{}).runStrictPlan(withAuditModelState(context.Background()), "owner-c1", body, set, model, "", strictExecution{
			pipeline:     true,
			active:       func() bool { return true },
			persist:      func(_ string, p func(M)) bool { p(M{}); return true },
			auditID:      "audit-c1-zx91",
			resumeRootID: "audit-c1-zx91",
			tempStore:    newMemTempArtifactStore(),
		})
		if len(rows) != 8 {
			t.Fatalf("expected 8 rows, got %d", len(rows))
		}
		if seenZX91InReview == 0 {
			t.Fatalf("ZX91 was NEVER sent to Stage-1 strict_review model requests!")
		}
		for _, p := range points {
			pid := str(p, "id")
			if got := len(seenPageTailsByPoint[pid]); got != 66 {
				t.Fatalf("rule %s received only %d/66 contract page tails verbatim in Stage-1 requests", pid, got)
			}
		}
		if !seenZX91InSynth["pt-opt-drill"] {
			t.Fatalf("ZX91 was NOT pulled verbatim into Stage-3 synthesis for pt-opt-drill!")
		}
		var drillRow M
		for _, r := range rows {
			if str(r, "diagnostic_code") == "section_final_too_large" {
				t.Fatalf("unexpected section_final_too_large on %s", str(r, "point_id"))
			}
			if !pointFinished(r) {
				t.Fatalf("rule %s did not finish: %+v", str(r, "point_id"), r)
			}
			if str(r, "point_id") == "pt-opt-drill" {
				drillRow = r
			}
		}
		citedZX91 := false
		for _, c := range maps(drillRow["citations"]) {
			if strings.Contains(str(c, "quote"), "ZX91") {
				citedZX91 = true
				break
			}
		}
		if !citedZX91 {
			t.Fatalf("expected pt-opt-drill to cite ZX91 verbatim, citations=%+v", drillRow["citations"])
		}
	})

	t.Run("third_obligation_distant_exception_supplement_and_table_row", func(t *testing.T) {
		set, points := buildScale17Plus1Fixture()
		// Inject:
		// 1) 3rd obligation on page 44 (OBL3),
		// 2) distant exception on page 58 (EX58),
		// 3) contract table row on page 55 (TBL77).
		contractPage := 0
		for i := range set.passages {
			if !set.passages[i].contract {
				continue
			}
			contractPage++
			switch contractPage {
			case 44:
				set.passages[i].text += " 第四十四条 乙方须按季提交第三方渗透测试报告OBL3。"
			case 55:
				set.passages[i].text = "序号 | 服务条款 | 频次 | 标记\n3 | 加密审计 | 每月一次 | TBL77"
				set.passages[i].seg["_table_context"] = M{
					"id":      "contract-tbl-1",
					"row":     3,
					"kind":    "ledger",
					"headers": []string{"R1C1=序号", "R1C2=服务条款", "R1C3=频次", "R1C4=标记"},
				}
			case 58:
				set.passages[i].text = "第二十条 除外说明：电力检修期间演练除外，须留存EX58审批单。"
			}
			set.passages[i].seg["text"] = set.passages[i].text
			set.reviewFacts[i].original = set.passages[i]
		}
		// 4) Cross-contract supplement file with SUP99.
		suppFile := M{
			"id":               "contract-supp-1",
			"snapshot_file_id": "contract-supp-1",
			"name":             "2026年度运维补充协议.pdf",
			"purpose":          "supplement",
			"sha256":           digest([]byte("contract-supp-1-SUP99")),
			"parse_version_id": "pv-contract-supp-1",
			"parse_status":     "parsed",
			"checkbox_state":   "complete",
			"checkbox_review":  M{"version": 1, "checked": 0, "unchecked": 0, "unknown": 0},
		}
		set.contracts = append(set.contracts, suppFile)
		suppText := "第二十条 补充协议：以本补充协议为准，演练频次调整为每季度一次SUP99。"
		suppSeg := M{
			"id":            "contract-supp-1-s1",
			"locator_type":  "pdf_page",
			"locator_label": "第 1 页",
			"locator_meta":  M{"page": 1},
			"text":          suppText,
			"parse_source":  "text",
		}
		suppPassage := passage{file: suppFile, seg: suppSeg, text: suppText, contract: true, layered: true}
		set.passages = append(set.passages, suppPassage)
		set.reviewFacts = append(set.reviewFacts, reviewFact{
			offset:   len(set.reviewFacts),
			original: suppPassage,
			summary:  "补充协议原文",
			source:   passage{text: localAnchor(suppText)},
		})

		markers := []string{"OBL3", "EX58", "SUP99", "TBL77"}
		var mu sync.Mutex
		seenInReview := map[string]bool{}
		seenInSynth := map[string]bool{}

		srv, _ := newFileBatchMockGateway(fbGatewayOpts{
			contractMatcher: func(p M, txt string) string {
				if str(p, "id") == "pt-opt-drill" {
					for _, mk := range markers {
						if strings.Contains(txt, mk) {
							return "C"
						}
					}
					if strings.Contains(txt, "第二十条") {
						return "S"
					}
				}
				return "N"
			},
			rawBodyHook: func(task, rawContent string, input M) {
				mu.Lock()
				defer mu.Unlock()
				for _, mk := range markers {
					if task == "strict_review" && strings.Contains(rawContent, mk) {
						seenInReview[mk] = true
					}
					if task == "strict_synthesis" && str(input, "point_id") == "pt-opt-drill" && strings.Contains(rawContent, mk) {
						seenInSynth[mk] = true
					}
				}
			},
			t: t,
		})
		defer srv.Close()

		model := M{"id": "mock-32k", "url": srv.URL, "context_window": 32768, "max_tokens": 4096, "max_concurrency": 3, "max_retries": 0}
		body := makeAuditBodyV6(set, points, model, true)
		rows := (&Server{}).runStrictPlan(withAuditModelState(context.Background()), "owner-c1-adv", body, set, model, "", strictExecution{
			pipeline:     true,
			active:       func() bool { return true },
			persist:      func(_ string, p func(M)) bool { p(M{}); return true },
			auditID:      "audit-c1-adv",
			resumeRootID: "audit-c1-adv",
			tempStore:    newMemTempArtifactStore(),
		})
		if len(rows) != 8 {
			t.Fatalf("expected 8 rows, got %d", len(rows))
		}
		for _, mk := range markers {
			if !seenInReview[mk] {
				t.Fatalf("contract counterexample marker %s was NEVER sent in Stage-1 strict_review", mk)
			}
			if !seenInSynth[mk] {
				t.Fatalf("contract counterexample marker %s was NOT pulled verbatim into Stage-3 synthesis", mk)
			}
		}
	})
}

// TestFileBatchC2PartialRetryPreservesUnselectedAndRerunsSelected verifies C2:
// On /retry with subset point_ids, selected point_ids delete inherited receipts
// and re-run completely, while unselected points retain their already-verified
// parent window receipts & settled conclusions under the frozen lineage root so
// the retry finishes completed 100% (strictComplete=true).
func TestFileBatchC2PartialRetryPreservesUnselectedAndRerunsSelected(t *testing.T) {
	set, points := buildScale17Plus1Fixture()
	tempStore := newMemTempArtifactStore()
	server := &Server{}

	// Phase 1: Full parent run (8/8 points).
	srv1, m1 := newFileBatchMockGateway(fbGatewayOpts{t: t})
	defer srv1.Close()
	model1 := M{"id": "mock-32k", "url": srv1.URL, "context_window": 32768, "max_tokens": 4096, "max_concurrency": 3, "max_retries": 0}
	parentBody := makeAuditBodyV6(set, points, model1, true)
	parentRows := server.runStrictPlan(withAuditModelState(context.Background()), "owner-c2", parentBody, set, model1, "", strictExecution{
		pipeline:     true,
		active:       func() bool { return true },
		persist:      func(_ string, p func(M)) bool { p(M{}); return true },
		auditID:      "audit-c2-parent",
		resumeRootID: "audit-c2-parent",
		tempStore:    tempStore,
	})
	if len(parentRows) != 8 || !strictComplete(object(object(parentBody["coverage"])["rule_review"])) {
		t.Fatalf("parent run did not complete 8/8: rows=%d rr=%+v", len(parentRows), object(parentBody["coverage"])["rule_review"])
	}
	parentPairs := num(object(object(parentBody["coverage"])["rule_review"]), "total_pairs", 0)

	// Phase 2: Partial retry selecting ONLY 1 rule (pt-opt-drill).
	targetPoint := points[5] // pt-opt-drill
	inheritedPB := unpack(pack(parentBody["point_batches"]))
	delete(inheritedPB, str(targetPoint, "id")) // explicit rerun deletes selected point's inherited receipts

	srv2, m2 := newFileBatchMockGateway(fbGatewayOpts{t: t})
	defer srv2.Close()
	model2 := M{"id": "mock-32k", "url": srv2.URL, "context_window": 32768, "max_tokens": 4096, "max_concurrency": 3, "max_retries": 0}
	childBody := makeAuditBodyV6(set, []M{targetPoint}, model2, true)
	childBody["mode"] = "retry"
	childBody["strict_retry"] = true
	childBody["fb_root_id"] = str(parentBody, "fb_root_id")
	childBody["_parent_audit_id"] = "audit-c2-parent"
	childBody["point_batches"] = inheritedPB
	childBody["retry_base"] = M{
		"points":  maps(unpack(pack(M{"v": points}))["v"]),
		"results": maps(unpack(pack(M{"v": parentRows}))["v"]),
	}

	childRows := server.runStrictPlan(withAuditModelState(context.Background()), "owner-c2", childBody, set, model2, "", strictExecution{
		pipeline:     true,
		active:       func() bool { return true },
		persist:      func(_ string, p func(M)) bool { p(M{}); return true },
		auditID:      "audit-c2-child",
		resumeRootID: "audit-c2-child", // even if caller passes new child audit ID, fb_root_id preserves parent lineage!
		tempStore:    tempStore,
	})
	if len(childRows) != 1 || !pointFinished(childRows[0]) {
		t.Fatalf("expected 1 completed selected point row, got %+v", childRows)
	}
	if m2.reviewCalls.Load() == 0 || m2.synthesisCalls.Load() != 1 {
		t.Fatalf("selected point must re-run completely (review>0, synth=1), got review=%d synth=%d (parent review=%d)",
			m2.reviewCalls.Load(), m2.synthesisCalls.Load(), m1.reviewCalls.Load())
	}
	childRR := object(object(childBody["coverage"])["rule_review"])
	if !strictComplete(childRR) {
		t.Fatalf("partial retry must finish strictComplete=true (100%%), got %+v", childRR)
	}
	if num(childRR, "checked_pairs", 0) != parentPairs || num(childRR, "synthesized_points", 0) != 8 {
		t.Fatalf("expected checked_pairs=%d and synthesized_points=8, got %+v", parentPairs, childRR)
	}

	// Subtest: hybrid method="rule" points (completeness required_filename_missing
	// + scope excluded_system) MUST preserve pulled_contract_units and survive
	// BOTH partial /retry (100% complete) AND /resume (0 repeated syntheses)!
	t.Run("hybrid_rule_completeness_and_scope_preserved_on_retry_and_resume", func(t *testing.T) {
		hSet, hPoints := buildScale17Plus1Fixture()
		// Inject required_filename_missing on contract page 1 and excluded_system on contract page 5 + delivery 0.
		for i := range hSet.passages {
			if hSet.passages[i].contract {
				if strings.Contains(hSet.passages[i].text, "第一条") {
					hSet.passages[i].text += " 必交文件名：年度验收缺失件.pdf。"
					hSet.passages[i].seg["text"] = hSet.passages[i].text
					hSet.reviewFacts[i].original = hSet.passages[i]
				} else if strings.Contains(hSet.passages[i].text, "第五条") {
					hSet.passages[i].text += " 合同排除系统：测试外围库。"
					hSet.passages[i].seg["text"] = hSet.passages[i].text
					hSet.reviewFacts[i].original = hSet.passages[i]
				}
			} else if i == 0 {
				hSet.passages[i].text += " 本次服务对象：测试外围库。"
				hSet.passages[i].seg["text"] = hSet.passages[i].text
				hSet.reviewFacts[i].original = hSet.passages[i]
			}
		}
		hTemp := newMemTempArtifactStore()
		// Phase 1: fail only pt-opt-drill synthesis so 7/8 (including hybrid completeness & scope) succeed.
		hSrv1, _ := newFileBatchMockGateway(fbGatewayOpts{failSynthPointID: "pt-opt-drill", t: t})
		defer hSrv1.Close()
		hModel1 := M{"id": "mock-32k", "url": hSrv1.URL, "context_window": 32768, "max_tokens": 4096, "max_concurrency": 3, "max_retries": 0}
		hBody1 := makeAuditBodyV6(hSet, hPoints, hModel1, true)
		hRows1 := server.runStrictPlan(withAuditModelState(context.Background()), "owner-c2h", hBody1, hSet, hModel1, "", strictExecution{
			pipeline:     true,
			active:       func() bool { return true },
			persist:      func(_ string, p func(M)) bool { p(M{}); return true },
			auditID:      "audit-c2h-1",
			resumeRootID: "audit-c2h-1",
			tempStore:    hTemp,
		})
		hybridRuleCount := 0
		for _, r := range hRows1 {
			if (str(r, "point_id") == "pt-completeness" || str(r, "point_id") == "pt-scope") && str(r, "method") == "rule" {
				hybridRuleCount++
			}
		}
		if hybridRuleCount != 2 {
			t.Fatalf("expected both completeness and scope to have hybrid method=rule, got %d", hybridRuleCount)
		}

		// Phase 2 (Resume): MUST execute 0 Stage-1 calls and EXACTLY 1 Stage-3 synthesis (0 repeats of completeness/scope)!
		hSrv2, hM2 := newFileBatchMockGateway(fbGatewayOpts{t: t})
		defer hSrv2.Close()
		hModel2 := M{"id": "mock-32k", "url": hSrv2.URL, "context_window": 32768, "max_tokens": 4096, "max_concurrency": 3, "max_retries": 0}
		hBody2 := makeAuditBodyV6(hSet, hPoints, hModel2, true)
		hBody2["strict_retry"] = true
		hBody2["resume_full_text"] = true
		hBody2["fb_root_id"] = str(hBody1, "fb_root_id")
		hBody2["_parent_audit_id"] = "audit-c2h-1"
		hBody2["point_batches"] = unpack(pack(hBody1["point_batches"]))
		hBody2["retry_base"] = M{
			"points":  maps(unpack(pack(M{"v": hPoints}))["v"]),
			"results": maps(unpack(pack(M{"v": hRows1}))["v"]),
		}
		hRows2 := server.runStrictPlan(withAuditModelState(context.Background()), "owner-c2h", hBody2, hSet, hModel2, "", strictExecution{
			pipeline:     true,
			active:       func() bool { return true },
			persist:      func(_ string, p func(M)) bool { p(M{}); return true },
			auditID:      "audit-c2h-2",
			resumeRootID: "audit-c2h-1",
			tempStore:    hTemp,
		})
		if len(hRows2) != 8 || !strictComplete(object(object(hBody2["coverage"])["rule_review"])) {
			t.Fatalf("hybrid resume failed to complete 8/8: %+v", object(hBody2["coverage"])["rule_review"])
		}
		if hM2.reviewCalls.Load() != 0 || hM2.synthesisCalls.Load() != 1 {
			t.Fatalf("hybrid resume repeated syntheses! want review=0 synth=1, got review=%d synth=%d",
				hM2.reviewCalls.Load(), hM2.synthesisCalls.Load())
		}

		// Phase 3 (Partial Retry selecting 1 optional rule): completeness & scope MUST stay 100% preserved!
		hSrv3, hM3 := newFileBatchMockGateway(fbGatewayOpts{t: t})
		defer hSrv3.Close()
		hModel3 := M{"id": "mock-32k", "url": hSrv3.URL, "context_window": 32768, "max_tokens": 4096, "max_concurrency": 3, "max_retries": 0}
		pb3 := unpack(pack(hBody2["point_batches"]))
		delete(pb3, "pt-opt-sla")
		hBody3 := makeAuditBodyV6(hSet, []M{hPoints[4]}, hModel3, true)
		hBody3["mode"] = "retry"
		hBody3["strict_retry"] = true
		hBody3["fb_root_id"] = str(hBody2, "fb_root_id")
		hBody3["_parent_audit_id"] = "audit-c2h-2"
		hBody3["point_batches"] = pb3
		hBody3["retry_base"] = M{
			"points":  maps(unpack(pack(M{"v": hPoints}))["v"]),
			"results": maps(unpack(pack(M{"v": hRows2}))["v"]),
		}
		hRows3 := server.runStrictPlan(withAuditModelState(context.Background()), "owner-c2h", hBody3, hSet, hModel3, "", strictExecution{
			pipeline:     true,
			active:       func() bool { return true },
			persist:      func(_ string, p func(M)) bool { p(M{}); return true },
			auditID:      "audit-c2h-3",
			resumeRootID: "audit-c2h-3",
			tempStore:    hTemp,
		})
		if len(hRows3) != 1 || !pointFinished(hRows3[0]) || hM3.synthesisCalls.Load() != 1 {
			t.Fatalf("hybrid partial retry selected rule failed: rows=%d synth=%d", len(hRows3), hM3.synthesisCalls.Load())
		}
		rr3 := object(object(hBody3["coverage"])["rule_review"])
		if !strictComplete(rr3) || num(rr3, "synthesized_points", 0) != 8 {
			t.Fatalf("hybrid partial retry dropped completeness/scope! got %+v", rr3)
		}
	})
}

type failingTempArtifactStore struct {
	tempArtifactStore
	puts atomic.Int32
}

func (f *failingTempArtifactStore) Put(context.Context, string, string, string, M) error {
	f.puts.Add(1)
	return errors.New("simulated disk full")
}

// TestFileBatchC3MultiWindowTempKeysPutErrorAndDeterministicResume verifies C3:
//  1. A large delivery file spanning >=3 windows writes distinct fb_receipt keys
//     for every window (never overwriting earlier window rows).
//  2. tempStore.Put errors are NEVER silently ignored (degrades to full DB body
//     persistence cleanly so zero receipts are lost).
//  3. Resuming 1 missing synthesis executes ONLY that 1 synthesis (deterministic
//     strictDigest, expectedPulledContractUnits, cross_screen_digest).
func TestFileBatchC3MultiWindowTempKeysPutErrorAndDeterministicResume(t *testing.T) {
	t.Run("multi_window_large_file_no_temp_key_overwrite", func(t *testing.T) {
		// Build a single large delivery file with 40 long paragraphs so it splits
		// across >=3 windows (>16 groups / >21k runes).
		specs := []struct {
			id, name, purpose string
			units             int
			unitLen           int
			manual            bool
			tableRows         int
			scoreTable        bool
			pendingTable      bool
		}{
			{id: "big-file-1", name: "大型巡检汇总.docx", purpose: "delivery", units: 40, unitLen: 1500, manual: true},
		}
		set, _ := makeDeliveryFixture(specs, 2)
		pts := makeScalePoints8()[:1]
		tempStore := newMemTempArtifactStore()
		srv, _ := newFileBatchMockGateway(fbGatewayOpts{t: t})
		defer srv.Close()
		model := M{"id": "mock-32k", "url": srv.URL, "context_window": 32768, "max_tokens": 4096, "max_concurrency": 1, "max_retries": 0}
		body := makeAuditBodyV6(set, pts, model, true)

		rows := (&Server{}).runStrictPlan(withAuditModelState(context.Background()), "owner-c3", body, set, model, "", strictExecution{
			pipeline:     true,
			active:       func() bool { return true },
			persist:      func(_ string, p func(M)) bool { p(M{}); return true },
			auditID:      "audit-c3-big",
			resumeRootID: "audit-c3-big",
			tempStore:    tempStore,
		})
		if len(rows) != 1 || !pointFinished(rows[0]) {
			t.Fatalf("large multi-window file run failed: %+v", rows)
		}
		pbCount := len(object(object(body["point_batches"])[str(pts[0], "id")]))
		if pbCount < 4 {
			t.Fatalf("expected large file + contract to span >=4 windows, got %d", pbCount)
		}
		arts, err := tempStore.ListByAudit(context.Background(), "owner-c3", "audit-c3-big")
		if err != nil {
			t.Fatalf("ListByAudit failed: %v", err)
		}
		receiptArts := 0
		for _, art := range arts {
			if strings.HasPrefix(art.Name, "fb_receipt:") {
				receiptArts++
			}
		}
		if receiptArts != pbCount {
			t.Fatalf("multi-window fb_receipt key overwrite detected! expected %d distinct fb_receipt rows, got %d", pbCount, receiptArts)
		}
	})

	t.Run("temp_store_put_error_falls_back_cleanly", func(t *testing.T) {
		set, points := buildScale17Plus1Fixture()
		pts := points[:2]
		failStore := &failingTempArtifactStore{tempArtifactStore: newMemTempArtifactStore()}
		srv, _ := newFileBatchMockGateway(fbGatewayOpts{t: t})
		defer srv.Close()
		model := M{"id": "mock-32k", "url": srv.URL, "context_window": 32768, "max_tokens": 4096, "max_concurrency": 2, "max_retries": 0}
		body := makeAuditBodyV6(set, pts, model, true)
		fullBodyWrites := 0
		rows := (&Server{}).runStrictPlan(withAuditModelState(context.Background()), "owner-c3-err", body, set, model, "", strictExecution{
			pipeline: true,
			active:   func() bool { return true },
			persist: func(snap string, p func(M)) bool {
				if snap != "" {
					fullBodyWrites++
				}
				p(M{})
				return true
			},
			auditID:      "audit-c3-err",
			resumeRootID: "audit-c3-err",
			tempStore:    failStore,
		})
		if len(rows) != 2 || !pointFinished(rows[0]) || !pointFinished(rows[1]) {
			t.Fatalf("expected clean fallback completion when tempStore.Put fails, got %+v", rows)
		}
		if failStore.puts.Load() == 0 {
			t.Fatalf("expected failing tempStore.Put to be exercised")
		}
		if fullBodyWrites < 3 {
			t.Fatalf("expected tempStore.Put failure to degrade cleanly to full ma_audits.body persistence, got only %d writes", fullBodyWrites)
		}
	})

	t.Run("resume_one_missing_synthesis_executes_only_one", func(t *testing.T) {
		set, points := buildScale17Plus1Fixture()
		tempStore := newMemTempArtifactStore()
		server := &Server{}

		// Run 1: fail synthesis for pt-opt-drill only (7/8 succeed, 1/8 fails).
		srv1, m1 := newFileBatchMockGateway(fbGatewayOpts{failSynthPointID: "pt-opt-drill", t: t})
		defer srv1.Close()
		model1 := M{"id": "mock-32k", "url": srv1.URL, "context_window": 32768, "max_tokens": 4096, "max_concurrency": 3, "max_retries": 0}
		body1 := makeAuditBodyV6(set, points, model1, true)
		rows1 := server.runStrictPlan(withAuditModelState(context.Background()), "owner-c3-res", body1, set, model1, "", strictExecution{
			pipeline:     true,
			active:       func() bool { return true },
			persist:      func(_ string, p func(M)) bool { p(M{}); return true },
			auditID:      "audit-c3-res-1",
			resumeRootID: "audit-c3-res-1",
			tempStore:    tempStore,
		})
		if len(rows1) != 8 {
			t.Fatalf("expected 8 rows in run 1, got %d", len(rows1))
		}
		if m1.synthesisCalls.Load() != 8 {
			t.Fatalf("expected 8 synthesis calls in run 1, got %d", m1.synthesisCalls.Load())
		}

		// Run 2 (POST /resume): must execute 0 Stage-1 calls and ONLY 1 Stage-3 synthesis!
		srv2, m2 := newFileBatchMockGateway(fbGatewayOpts{t: t})
		defer srv2.Close()
		model2 := M{"id": "mock-32k", "url": srv2.URL, "context_window": 32768, "max_tokens": 4096, "max_concurrency": 3, "max_retries": 0}
		body2 := makeAuditBodyV6(set, points, model2, true)
		body2["strict_retry"] = true
		body2["resume_full_text"] = true
		body2["fb_root_id"] = str(body1, "fb_root_id")
		body2["_parent_audit_id"] = "audit-c3-res-1"
		body2["point_batches"] = unpack(pack(body1["point_batches"]))
		body2["retry_base"] = M{
			"points":  maps(unpack(pack(M{"v": points}))["v"]),
			"results": maps(unpack(pack(M{"v": rows1}))["v"]),
		}

		rows2 := server.runStrictPlan(withAuditModelState(context.Background()), "owner-c3-res", body2, set, model2, "", strictExecution{
			pipeline:     true,
			active:       func() bool { return true },
			persist:      func(_ string, p func(M)) bool { p(M{}); return true },
			auditID:      "audit-c3-res-2",
			resumeRootID: "audit-c3-res-1",
			tempStore:    tempStore,
		})
		if len(rows2) != 8 || !strictComplete(object(object(body2["coverage"])["rule_review"])) {
			t.Fatalf("resumed run did not complete 8/8 cleanly")
		}
		if m2.reviewCalls.Load() != 0 {
			t.Fatalf("expected 0 Stage-1 review calls on synthesis-only resume, got %d", m2.reviewCalls.Load())
		}
		if m2.synthesisCalls.Load() != 1 {
			t.Fatalf("expected EXACTLY 1 Stage-3 synthesis call on resume (8->9), got %d", m2.synthesisCalls.Load())
		}
	})
}

// TestFileBatchX5Short3Plus1ReformattedCopyAndSubmittableGates reproduces
// Codex X5:
//  1. Short 3+1 direct fast path with 2 reformatted copies blocks silent pass,
//     sets requiresGroupReview=true, and creates required approval items.
//  2. submittable(op) blocks cross_material_state in {pending,running,incomplete}
//     AND summary.synthesis_incomplete=true, while preserving legacy v1-v6 snapshots.
func TestFileBatchX5Short3Plus1ReformattedCopyAndSubmittableGates(t *testing.T) {
	var files, contracts []M
	var passages []passage
	add := func(id, name, text string, contract bool) {
		f := M{
			"id": id, "snapshot_file_id": id, "name": name,
			"purpose":          map[bool]string{true: "contract", false: "delivery"}[contract],
			"sha256":           digest([]byte(id + text)),
			"parse_version_id": "pv-" + id,
			"parse_status":     "parsed",
			"char_count":       len([]rune(text)),
			"checkbox_state":   "complete",
			"checkbox_review":  M{"version": 1, "checked": 0, "unchecked": 0, "unknown": 0},
		}
		if contract {
			contracts = append(contracts, f)
		} else {
			files = append(files, f)
		}
		seg := M{"id": id + "-s1", "locator_type": "docx_paragraph", "locator_label": "第 1 段", "locator_meta": M{"paragraph": 1}, "text": text, "parse_source": "text"}
		passages = append(passages, passage{file: f, seg: seg, text: text, contract: contract, layered: true})
	}
	// First 2 delivery files are renamed/reformatted copies (exact Codex X5 repro).
	textA := "2026年3月机房例行巡检报告：巡检日期 2026-03-15，执行记录编号 INS-03，机房温湿度与存储阵列运行正常，无异常。"
	textB := "2026年3月 机房例行巡检报告；巡检日期：2026-03-15  执行记录编号：INS-03  机房温湿度与存储阵列运行正常！无异常"
	add("f1", "2026年03月巡检报告_原件.docx", textA, false)
	add("f2", "2026年03月巡检报告_重命名重排.docx", textB, false)
	add("f3", "2026年培训签到记录.docx", "培训日期：2026-03-05，参训人数：12人，运维培训已完成并签认。", false)
	add("c1", "简化服务合同.pdf", "第一条 乙方应按期开展巡检及运维培训并提交独立真实记录。", true)

	facts := make([]reviewFact, len(passages))
	for i, p := range passages {
		facts[i] = reviewFact{offset: i, original: p, summary: "短包原文", source: passage{text: localAnchor(p.text)}}
	}
	set := evidenceSet{passages: passages, files: files, contracts: contracts, reviewStage: "standard", compact: true, layered: true, reviewFacts: facts}
	pts := makeScalePoints8()[:4]

	srv, _ := newFileBatchMockGateway(fbGatewayOpts{forceVerdict: "pass", t: t})
	defer srv.Close()
	model := M{"id": "mock-64k", "url": srv.URL, "context_window": 65536, "max_tokens": 8192, "max_concurrency": 2, "max_retries": 0}
	body := makeAuditBodyV6(set, pts, model, true)
	rows := (&Server{}).runStrictPlan(withAuditModelState(context.Background()), "owner-x5", body, set, model, "", strictExecution{
		pipeline: true,
		active:   func() bool { return true },
		persist:  func(_ string, p func(M)) bool { p(M{}); return true },
	})
	if len(rows) != 4 {
		t.Fatalf("expected 4 rows, got %d", len(rows))
	}
	for _, r := range rows {
		if str(r, "verdict") != "doubt" {
			t.Fatalf("X5 short 3+1 reformatted copy must block silent pass on %s, got verdict=%s", str(r, "point_id"), str(r, "verdict"))
		}
		if !flag(r, "manual_review_required") {
			t.Fatalf("expected manual_review_required=true on %s", str(r, "point_id"))
		}
	}
	if !requiresGroupReview(body) {
		t.Fatalf("expected requiresGroupReview(body)=true for reformatted copy short 3+1")
	}
	_, items := batchApprovalSnapshot(body)
	requiredCount := 0
	for _, it := range items {
		if flag(it, "required") {
			requiredCount++
		}
	}
	if requiredCount < 4 {
		t.Fatalf("expected >=4 required items in batchApprovalSnapshot, got %d (items=%+v)", requiredCount, items)
	}

	// X5b: submittable(op) gates.
	baseMeta := M{
		"review_unit":        "group",
		"total_segments":     36,
		"reviewed_segments":  36,
		"total_groups":       3,
		"total_points":       4,
		"total_pairs":        12,
		"checked_pairs":      12,
		"synthesized_points": 4,
		"rule_review_state":  "complete",
		"synthesis_state":    "complete",
	}
	for _, state := range []string{"pending", "running", "incomplete"} {
		op := Operation{Status: "partial_success", Body: pack(merge(merge(M{}, baseMeta), M{"cross_material_state": state}))}
		if submittable(op) {
			t.Fatalf("submittable must be false when cross_material_state=%s", state)
		}
	}
	synthIncompleteOp := Operation{Status: "completed", Body: pack(merge(merge(M{}, baseMeta), M{"summary": M{"synthesis_incomplete": true}}))}
	if submittable(synthIncompleteOp) {
		t.Fatalf("submittable must be false when summary.synthesis_incomplete=true")
	}
	legacyOp := Operation{Status: "completed", Body: pack(baseMeta)}
	if !submittable(legacyOp) {
		t.Fatalf("legacy v1-v6 snapshot without cross_material_state must stay submittable")
	}
	completeFBOp := Operation{Status: "completed", Body: pack(merge(merge(M{}, baseMeta), M{"cross_material_state": "complete"}))}
	if !submittable(completeFBOp) {
		t.Fatalf("complete file-batch snapshot must be submittable")
	}
}

// TestFileBatchX6BridgeEvidenceIncludesAllThreeHops verifies X6a backend:
// coverage.cross_material.bridge_evidence emits full hops[] covering source ->
// intermediate Asset Inventory -> target with file_id, file_name, locator_label,
// quote, and role.
func TestFileBatchX6BridgeEvidenceIncludesAllThreeHops(t *testing.T) {
	var files, contracts []M
	var passages []passage
	add := func(id, name, text string, contract bool) {
		f := M{
			"id": id, "snapshot_file_id": id, "name": name,
			"purpose":          map[bool]string{true: "contract", false: "delivery"}[contract],
			"sha256":           digest([]byte(id + text)),
			"parse_version_id": "pv-" + id,
			"parse_status":     "parsed",
			"checkbox_state":   "complete",
		}
		if contract {
			contracts = append(contracts, f)
		} else {
			files = append(files, f)
		}
		seg := M{"id": id + "-s1", "locator_type": "docx_paragraph", "locator_label": "第 1 段", "locator_meta": M{"paragraph": 1}, "text": text, "parse_source": "text"}
		passages = append(passages, passage{file: f, seg: seg, text: text, contract: contract, layered: true})
	}
	add("f-sum", "2026年半年服务总结.docx", "2026年Q1服务总结：核心库已完成应急演练并验证通过。", false)
	add("f-inv", "资产台账2026.docx", "系统名称 | 资产编号 | 有效期 | 状态\n核心库 | DB-03 | 2026年 | 有效", false)
	add("f-drill", "2026年应急演练记录.docx", "2026-03-15 应急演练日志：DB-03 应急演练已取消，未执行。", false)
	add("c-main", "运维服务合同.pdf", "第一条 乙方应确保汇总总结与演练记录一致。", true)
	facts := make([]reviewFact, len(passages))
	for i, p := range passages {
		facts[i] = reviewFact{offset: i, original: p, summary: "原文", source: passage{text: localAnchor(p.text)}}
	}
	set := evidenceSet{passages: passages, files: files, contracts: contracts, reviewStage: "standard", compact: true, layered: true, fileBatch: true, reviewFacts: facts}
	set.index = buildEvidenceIndex(set, nil)
	cs := runCrossScreenForSet(&set)
	cm := buildCrossMaterialCoverage(cs, set, "complete")
	bridges := maps(cm["bridge_evidence"])
	if len(bridges) == 0 {
		t.Fatalf("expected conflict bridge in bridge_evidence, got empty")
	}
	foundThreeHops := false
	for _, br := range bridges {
		hops := maps(br["hops"])
		if len(hops) >= 3 {
			ids := []string{str(hops[0], "file_id"), str(hops[1], "file_id"), str(hops[2], "file_id")}
			if ids[0] == "f-sum" && ids[1] == "f-inv" && ids[2] == "f-drill" {
				for _, h := range hops {
					if str(h, "file_name") == "" || str(h, "locator_label") == "" || str(h, "quote") == "" || str(h, "role") == "" {
						t.Fatalf("incomplete hop metadata: %+v", h)
					}
				}
				foundThreeHops = true
			}
		}
	}
	if !foundThreeHops {
		t.Fatalf("expected 3-hop chain [f-sum -> f-inv -> f-drill] in bridge_evidence.hops, got %+v", bridges)
	}
}

// TestFileBatchP1WriteAmplificationReductionAndCrashRecovery proves >=5x
// reduction in actual ma_audits.body bytes written during strict execution AND
// verifies crash/restart hydration from tempStore.
func TestFileBatchP1WriteAmplificationReductionAndCrashRecovery(t *testing.T) {
	runMeasure := func(useFileBatch bool) (writes int, totalBodyBytes int64, finalBody string, tempStore *memTempArtifactStore) {
		set, points := buildScale17Plus1Fixture()
		srv, _ := newFileBatchMockGateway(fbGatewayOpts{t: t})
		defer srv.Close()
		model := M{"id": "mock-32k", "url": srv.URL, "context_window": 32768, "max_tokens": 4096, "max_concurrency": 3, "max_retries": 0}
		body := makeAuditBodyV6(set, points, model, useFileBatch)
		// Populate realistic frozen text_checks (~100+ KB, matching real parsed dossiers).
		tc := M{}
		for i, f := range set.reviewFacts {
			tc[fmt.Sprintf("tc-%04d", i)] = M{
				"file_id":        str(f.original.file, "id"),
				"reading_method": "local",
				"first_unit":     i,
				"reviews": []M{{
					"index":      1,
					"segment_id": str(f.original.seg, "id"),
					"start":      0,
					"end":        len(f.original.text),
					"summary":    "完整读取核验回执",
					"quote":      localAnchor(f.original.text),
				}},
			}
		}
		body["text_checks"] = tc
		tempStore = newMemTempArtifactStore()
		(&Server{}).runStrictPlan(withAuditModelState(context.Background()), "owner-p1", body, set, model, "", strictExecution{
			pipeline: true,
			active:   func() bool { return true },
			persist: func(snap string, p func(M)) bool {
				if snap != "" {
					writes++
					totalBodyBytes += int64(len(snap))
					finalBody = snap
				}
				p(M{})
				return true
			},
			auditID:      fmt.Sprintf("audit-p1-%v", useFileBatch),
			resumeRootID: fmt.Sprintf("audit-p1-%v", useFileBatch),
			tempStore:    tempStore,
		})
		return writes, totalBodyBytes, finalBody, tempStore
	}

	legacyWrites, legacyBytes, _, _ := runMeasure(false)
	fbWrites, fbBytes, fbFinalBody, fbTemp := runMeasure(true)
	ratio := float64(legacyBytes) / float64(max(int64(1), fbBytes))
	t.Logf("P1 ma_audits.body Write Amplification: legacy=%d writes / %d B, file_batch=%d writes / %d B (%.2fx reduction)",
		legacyWrites, legacyBytes, fbWrites, fbBytes, ratio)

	if ratio < 5.0 {
		t.Fatalf("expected >=5x reduction in ma_audits.body bytes written, got %.2fx (legacy=%d B, fb=%d B)", ratio, legacyBytes, fbBytes)
	}
	// Final flushed ma_audits.body must contain complete point_batches and text_checks.
	finalParsed := unpack(fbFinalBody)
	if len(object(finalParsed["point_batches"])) != 8 || len(object(finalParsed["text_checks"])) == 0 {
		t.Fatalf("final flushed ma_audits.body must retain complete point_batches and text_checks")
	}
	// Simulate crash recovery: start from a hot body lacking point_batches/text_checks and hydrate from tempStore!
	hotRecovered := unpack(fbFinalBody)
	hotRecovered["point_batches"] = M{}
	hotRecovered["text_checks"] = M{}
	if !hydrateAuditFromTempStore(context.Background(), fbTemp, "owner-p1", "audit-p1-true", hotRecovered) {
		t.Fatalf("expected hydrateAuditFromTempStore to restore missing checks after simulated crash")
	}
	if len(object(hotRecovered["point_batches"])) != 8 || len(object(hotRecovered["text_checks"])) != len(object(finalParsed["text_checks"])) {
		t.Fatalf("hydrated body incomplete: pb=%d tc=%d vs expected pb=8 tc=%d",
			len(object(hotRecovered["point_batches"])), len(object(hotRecovered["text_checks"])), len(object(finalParsed["text_checks"])))
	}

	// Simulate sudden SIGKILL crash mid-Stage-3 after 3 verified syntheses:
	// ma_audits.body on disk has ONLY fillUnverified stubs (0 strict_digests),
	// while tempStore holds the 3 verified fb_result rows + all Stage-1 receipts.
	// Resuming via fullApprovalAudit + continuedReviewBase must execute ONLY the
	// remaining 5 syntheses (0 of 3 repeated, 0 Stage-1 calls)!
	t.Run("sigkill_mid_synthesis_resume_runs_only_remaining", func(t *testing.T) {
		cSet, cPoints := buildScale17Plus1Fixture()
		cTemp := newMemTempArtifactStore()
		ctx1, cancel1 := context.WithCancel(withAuditModelState(context.Background()))
		defer cancel1()

		var synthDone atomic.Int32
		cSrv1, _ := newFileBatchMockGateway(fbGatewayOpts{
			rawBodyHook: func(task, _ string, _ M) {
				if task == "strict_synthesis" {
					if synthDone.Add(1) == 4 {
						cancel1()
					}
				}
			},
			t: t,
		})
		defer cSrv1.Close()

		cModel1 := M{"id": "mock-32k", "url": cSrv1.URL, "context_window": 32768, "max_tokens": 4096, "max_concurrency": 1, "max_retries": 0}
		cBody1 := makeAuditBodyV6(cSet, cPoints, cModel1, true)
		// Initial persisted DB body before crash (empty results, simulating SIGKILL before flushFull).
		dbBodyBeforeCrash := pack(cBody1)
		_ = (&Server{}).runStrictPlan(ctx1, "owner-crash", cBody1, cSet, cModel1, "", strictExecution{
			pipeline:     true,
			active:       func() bool { return ctx1.Err() == nil },
			persist:      func(_ string, p func(M)) bool { p(M{}); return true },
			auditID:      "audit-crash-1",
			resumeRootID: "audit-crash-1",
			tempStore:    cTemp,
		})

		// Simulate jobs.go:interrupt -> markStopped -> fillUnverified on the unhydrated DB body!
		crashedReport := unpack(dbBodyBeforeCrash)
		fillUnverified(crashedReport, "interrupted", "服务重启，任务已中断")
		for _, r := range maps(crashedReport["results"]) {
			if str(r, "strict_digest") != "" {
				t.Fatalf("simulated crashed DB body should have 0 strict_digests before hydration")
			}
		}

		// Simulate audits.go POST /resume: hydrate -> update local a.Body -> fullApprovalAudit -> continuedReviewBase!
		if !hydrateAuditFromTempStore(context.Background(), cTemp, "owner-crash", "audit-crash-1", crashedReport) {
			t.Fatalf("expected hydration from tempStore after SIGKILL")
		}
		hydratedVerified := 0
		for _, r := range maps(crashedReport["results"]) {
			if pointFinished(r) && str(r, "strict_digest") != "" {
				hydratedVerified++
			}
		}
		if hydratedVerified != 3 {
			t.Fatalf("expected 3 verified hydrated results with strict_digest after crash, got %d", hydratedVerified)
		}
		parentAudit := Audit{ID: "audit-crash-1", OwnerID: "owner-crash", Body: pack(crashedReport)}
		full := fullApprovalAudit(nil, "owner-crash", parentAudit)
		retryBase := continuedReviewBase(full, true)

		cSrv2, cM2 := newFileBatchMockGateway(fbGatewayOpts{t: t})
		defer cSrv2.Close()
		cModel2 := M{"id": "mock-32k", "url": cSrv2.URL, "context_window": 32768, "max_tokens": 4096, "max_concurrency": 3, "max_retries": 0}
		resumeBody := makeAuditBodyV6(cSet, cPoints, cModel2, true)
		resumeBody["strict_retry"] = true
		resumeBody["resume_full_text"] = true
		resumeBody["fb_root_id"] = str(crashedReport, "fb_root_id")
		resumeBody["_parent_audit_id"] = "audit-crash-1"
		resumeBody["point_batches"] = unpack(pack(crashedReport["point_batches"]))
		resumeBody["section_checks"] = unpack(pack(crashedReport["section_checks"]))
		resumeBody["retry_base"] = retryBase

		resumedRows := (&Server{}).runStrictPlan(withAuditModelState(context.Background()), "owner-crash", resumeBody, cSet, cModel2, "", strictExecution{
			pipeline:     true,
			active:       func() bool { return true },
			persist:      func(_ string, p func(M)) bool { p(M{}); return true },
			auditID:      "audit-crash-2",
			resumeRootID: "audit-crash-1",
			tempStore:    cTemp,
		})
		if len(resumedRows) != 8 || !strictComplete(object(object(resumeBody["coverage"])["rule_review"])) {
			t.Fatalf("crash-resumed run did not complete 8/8: %+v", object(resumeBody["coverage"])["rule_review"])
		}
		if cM2.reviewCalls.Load() != 0 {
			t.Fatalf("crash resume repeated Stage-1 review calls: got %d, want 0", cM2.reviewCalls.Load())
		}
		if cM2.synthesisCalls.Load() != 5 {
			t.Fatalf("crash resume repeated settled syntheses: got %d, want exactly 5 (8 - 3 settled before crash)", cM2.synthesisCalls.Load())
		}
	})
}

// TestFileBatchC1AdjacentClauseExceptionAndSupplementPull reproduces Codex #161:
// When contractMatcher marks ONLY Clause 20 ("QA20KEY", unit 66) as 'S' and marks
// adjacent Clause 21 ("QA21EX", unit 67) as 'N', BOTH variants:
//
//	(1) Clause 21 Exception ("第二十一条 除外说明：前条约定的演练频次在电力检修期间不适用。QA21EX")
//	(2) Clause 21 Supplement ("第二十一条 补充协议：前条演练频次调整为每季度一次，以本补充协议为准。QA21EX")
//
// MUST be pulled verbatim into Stage-3 (both strict_synthesis_section AND final
// strict_synthesis) for pt-opt-drill regardless of having a different clause number.
func TestFileBatchC1AdjacentClauseExceptionAndSupplementPull(t *testing.T) {
	variants := []struct {
		name      string
		page21Txt string
	}{
		{
			name:      "clause21_exception_QA21EX_limits_clause20_QA20KEY",
			page21Txt: "第二十一条 除外说明：前条约定的演练频次在电力检修期间不适用。QA21EX",
		},
		{
			name:      "clause21_supplement_QA21EX_modifies_clause20_QA20KEY",
			page21Txt: "第二十一条 补充协议：前条演练频次调整为每季度一次，以本补充协议为准。QA21EX",
		},
	}

	for _, tc := range variants {
		t.Run(tc.name, func(t *testing.T) {
			set, points := buildScale17Plus1Fixture()
			contractPage := 0
			page20Unit, page21Unit := 0, 0
			for i := range set.passages {
				if !set.passages[i].contract {
					continue
				}
				contractPage++
				switch contractPage {
				case 20:
					set.passages[i].text = "第二十条 应急演练频次为每半年一次。QA20KEY"
					set.passages[i].seg["text"] = set.passages[i].text
					set.reviewFacts[i].original = set.passages[i]
					page20Unit = i + 1
				case 21:
					set.passages[i].text = tc.page21Txt
					set.passages[i].seg["text"] = set.passages[i].text
					set.reviewFacts[i].original = set.passages[i]
					page21Unit = i + 1
				}
			}
			if page20Unit != 66 || page21Unit != 67 {
				t.Fatalf("expected contract page 20/21 at units 66/67, got %d/%d", page20Unit, page21Unit)
			}

			var mu sync.Mutex
			seenReview20, seenReview21 := false, false
			seenSynth20, seenSynth21 := false, false

			srv, _ := newFileBatchMockGateway(fbGatewayOpts{
				contractMatcher: func(p M, txt string) string {
					if strings.Contains(txt, "QA20KEY") {
						return "S"
					}
					return "N"
				},
				rawBodyHook: func(task, rawContent string, input M) {
					mu.Lock()
					defer mu.Unlock()
					switch task {
					case "strict_review":
						if strings.Contains(rawContent, "QA20KEY") {
							seenReview20 = true
						}
						if strings.Contains(rawContent, "QA21EX") {
							seenReview21 = true
						}
					case "strict_synthesis":
						if str(input, "point_id") == "pt-opt-drill" {
							if strings.Contains(rawContent, "QA20KEY") {
								seenSynth20 = true
							}
							if strings.Contains(rawContent, "QA21EX") {
								seenSynth21 = true
							}
						}
					}
				},
				t: t,
			})
			defer srv.Close()

			model := M{"id": "mock-32k", "url": srv.URL, "context_window": 32768, "max_tokens": 4096, "max_concurrency": 3, "max_retries": 0}
			body := makeAuditBodyV6(set, points, model, true)
			rows := (&Server{}).runStrictPlan(withAuditModelState(context.Background()), "owner-c1-adj", body, set, model, "", strictExecution{
				pipeline:     true,
				active:       func() bool { return true },
				persist:      func(_ string, p func(M)) bool { p(M{}); return true },
				auditID:      "audit-c1-adj-" + tc.name,
				resumeRootID: "audit-c1-adj-" + tc.name,
				tempStore:    newMemTempArtifactStore(),
			})
			if len(rows) != 8 {
				t.Fatalf("expected 8 rows, got %d", len(rows))
			}
			for _, r := range rows {
				if !pointFinished(r) {
					t.Fatalf("rule %s did not finish: %+v", str(r, "point_id"), r)
				}
			}
			if !seenReview20 || !seenReview21 {
				t.Fatalf("Stage-1 strict_review must send both QA20KEY and QA21EX verbatim: 20=%v 21=%v", seenReview20, seenReview21)
			}
			if !seenSynth20 || !seenSynth21 {
				t.Fatalf("Stage-3 strict_synthesis for pt-opt-drill dropped adjacent clause! QA20KEY=%v QA21EX=%v", seenSynth20, seenSynth21)
			}
		})
	}
}

// TestFileBatchC1ContractContinuityAndCrossClause12Scenarios verifies all 12
// Codex 14:01 & 14:02 contract continuity/cross-reference scenarios (6 newly
// reproduced omissions + 5 kept scenarios + 1 unrelated top-level article
// control + keyword-free cross-clause ref & backward continuation), asserting
// BOTH stage3PulledContractUnits AND the real pt-opt-drill final
// strict_synthesis request evidence (exact unit + verbatim text).
func TestFileBatchC1ContractContinuityAndCrossClause12Scenarios(t *testing.T) {
	const defaultPage20 = "第二十条 应急演练频次为每半年一次。QA20KEY"

	scenarios := []struct {
		name          string
		page19Txt     string
		page20Txt     string
		page21Txt     string
		markPage21AsU bool
		contextUnit   int  // 65 (page 19) or 67 (page 21)
		wantContextIn bool // true for 11 related scenarios + bonus, false for unrelated control
	}{
		// --- 6 newly reproduced scenarios (Codex 14:01 & 14:02) ---
		{
			name:          "01_relative_backward_ref_qiantiao_scope",
			page20Txt:     defaultPage20,
			page21Txt:     "第二十一条 前条所列频次仅限一级系统，二级系统每月一次。QA21EX",
			contextUnit:   67,
			wantContextIn: true,
		},
		{
			name:          "02_subclause_paren_er_scope",
			page20Txt:     defaultPage20,
			page21Txt:     "（二）本款仅适用于一级系统，二级系统每月一次。QA21EX",
			contextUnit:   67,
			wantContextIn: true,
		},
		{
			name:          "03_explicit_chinese_numeral_cross_ref",
			page20Txt:     defaultPage20,
			page21Txt:     "第二十一条 第二十条所列频次仅限一级系统，二级系统每月一次。QA21EX",
			contextUnit:   67,
			wantContextIn: true,
		},
		{
			name:          "04_explicit_arabic_numeral_cross_ref",
			page20Txt:     defaultPage20,
			page21Txt:     "第二十一条 第20条所列频次仅限一级系统，二级系统每月一次。QA21EX",
			contextUnit:   67,
			wantContextIn: true,
		},
		{
			name:          "05_forward_ref_from_prev_unit_xiatiao",
			page19Txt:     "第十九条 下条所列频次仅限一级系统，二级系统每月一次。QA21EX",
			page20Txt:     defaultPage20,
			contextUnit:   65,
			wantContextIn: true,
		},
		{
			name:          "06_unheaded_continuation_walks_back_to_parent_heading",
			page19Txt:     "第二十条 QA21EX二级系统每月一次。一级系统的",
			page20Txt:     "应急演练频次为每半年一次。QA20KEY",
			contextUnit:   65,
			wantContextIn: true,
		},
		// --- 5 preserved scenarios ---
		{
			name:          "07_explicit_exception_chuwai",
			page20Txt:     defaultPage20,
			page21Txt:     "第二十一条 除外说明：前条约定的演练频次在电力检修期间不适用。QA21EX",
			contextUnit:   67,
			wantContextIn: true,
		},
		{
			name:          "08_explicit_supplement_buchong",
			page20Txt:     defaultPage20,
			page21Txt:     "第二十一条 补充协议：前条演练频次调整为每季度一次，以本补充协议为准。QA21EX",
			contextUnit:   67,
			wantContextIn: true,
		},
		{
			name:          "09_exception_marked_U",
			page20Txt:     defaultPage20,
			page21Txt:     "第二十一条 除外说明：电力检修期间不适用。QA21EX",
			markPage21AsU: true,
			contextUnit:   67,
			wantContextIn: true,
		},
		{
			name:          "10_unnumbered_benkuan_scope_restriction",
			page20Txt:     defaultPage20,
			page21Txt:     "本款仅适用于一级系统，二级系统每月一次。QA21EX",
			contextUnit:   67,
			wantContextIn: true,
		},
		{
			name:          "11_keyword_free_forward_unheaded_continuation",
			page20Txt:     defaultPage20,
			page21Txt:     "二级系统每月一次并留存纸质签字记录。QA21EX",
			contextUnit:   67,
			wantContextIn: true,
		},
		// --- 1 unrelated top-level article control ---
		{
			name:          "12_unrelated_independent_next_article_control",
			page20Txt:     defaultPage20,
			page21Txt:     "第二十一条 会议记录保存五年。QA21EX",
			contextUnit:   67,
			wantContextIn: false,
		},
		// --- Bonus: keyword-free cross-ref, backward continuation, & #172 4 blind variations ---
		{
			name:          "13_keyword_free_arabic_cross_ref_no_scope_words",
			page20Txt:     defaultPage20,
			page21Txt:     "第二十一条 参见第20条，二级系统每月一次。QA21EX",
			contextUnit:   67,
			wantContextIn: true,
		},
		{
			name:          "14_keyword_free_backward_unheaded_continuation_period_ended",
			page19Txt:     "第二十条 二级系统每月一次。QA21EX",
			page20Txt:     "一级系统每半年一次。QA20KEY",
			contextUnit:   65,
			wantContextIn: true,
		},
		{
			name:          "15_blind_same_clause_number_xu_continuation",
			page20Txt:     defaultPage20,
			page21Txt:     "第二十条（续） 每半年一次的要求只适用于甲类机房。QA21EX",
			contextUnit:   67,
			wantContextIn: true,
		},
		{
			name:          "16_blind_forward_ref_citiao_from_prev_unit",
			page19Txt:     "第十九条 次条约定的频次只针对一级系统，二级系统每月一次。QA21EX",
			page20Txt:     defaultPage20,
			contextUnit:   65,
			wantContextIn: true,
		},
		{
			name:          "17_blind_ocr_spaces_inside_clause_number",
			page20Txt:     "第 二 十 条 应急演练频次为每半年一次。QA20KEY",
			page21Txt:     "第 二 十 一 条 参见第 二 十 条，二级系统每月一次。QA21EX",
			contextUnit:   67,
			wantContextIn: true,
		},
		{
			name:          "18_blind_fullwidth_digits_in_clause_number",
			page20Txt:     defaultPage20,
			page21Txt:     "第二十一条 参见第２０条，二级系统每月一次。QA21EX",
			contextUnit:   67,
			wantContextIn: true,
		},
	}

	for _, sc := range scenarios {
		t.Run(sc.name, func(t *testing.T) {
			set, points := buildScale17Plus1Fixture()
			contractPage := 0
			for i := range set.passages {
				if !set.passages[i].contract {
					continue
				}
				contractPage++
				switch contractPage {
				case 19:
					if sc.page19Txt != "" {
						set.passages[i].text = sc.page19Txt
						set.passages[i].seg["text"] = sc.page19Txt
						set.reviewFacts[i].original = set.passages[i]
					}
				case 20:
					set.passages[i].text = sc.page20Txt
					set.passages[i].seg["text"] = sc.page20Txt
					set.reviewFacts[i].original = set.passages[i]
				case 21:
					if sc.page21Txt != "" {
						set.passages[i].text = sc.page21Txt
						set.passages[i].seg["text"] = sc.page21Txt
						set.reviewFacts[i].original = set.passages[i]
					}
				}
			}

			// 1. Direct unit check of stage3PulledContractUnits with unit 66=S, others N (or 67=U).
			ledger := buildContractLedger("owner-sc12", set, nil)
			marks := make([]byte, len(set.reviewFacts))
			for i := range marks {
				marks[i] = 'N'
			}
			marks[65] = 'S' // unit 66 (page 20)
			if sc.markPage21AsU {
				marks[66] = 'U' // unit 67 (page 21)
			}
			pulled := stage3PulledContractUnits(ledger, points[5], set, nil, marks)
			pulledHas66 := false
			pulledHasCtx := false
			for _, u := range pulled {
				if u == 66 {
					pulledHas66 = true
				}
				if u == sc.contextUnit {
					pulledHasCtx = true
				}
			}
			if !pulledHas66 {
				t.Fatalf("stage3PulledContractUnits missing hit unit 66: got %v", pulled)
			}
			if pulledHasCtx != sc.wantContextIn {
				t.Fatalf("stage3PulledContractUnits unit %d presence=%v, want %v (pulled=%v)", sc.contextUnit, pulledHasCtx, sc.wantContextIn, pulled)
			}

			// 2. Real end-to-end run checking pt-opt-drill final strict_synthesis.evidence!
			var mu sync.Mutex
			seenReviewKey, seenReviewCtx := false, false
			synthHasKey, synthHasCtx := false, false
			synthEvidenceUnits := map[int]string{}

			srv, _ := newFileBatchMockGateway(fbGatewayOpts{
				contractMatcher: func(_ M, txt string) string {
					if strings.Contains(txt, "QA20KEY") {
						return "S"
					}
					if sc.markPage21AsU && strings.Contains(txt, "QA21EX") {
						return "U"
					}
					return "N"
				},
				rawBodyHook: func(task, rawContent string, input M) {
					mu.Lock()
					defer mu.Unlock()
					switch task {
					case "strict_review":
						if strings.Contains(rawContent, "QA20KEY") {
							seenReviewKey = true
						}
						if strings.Contains(rawContent, "QA21EX") {
							seenReviewCtx = true
						}
					case "strict_synthesis":
						if str(input, "point_id") == "pt-opt-drill" {
							for _, row := range extractEvidenceRowsFromInput(input) {
								u := num(row, "unit", 0)
								txt := str(row, "text")
								synthEvidenceUnits[u] = txt
								if u == 66 && strings.Contains(txt, "QA20KEY") {
									synthHasKey = true
								}
								if u == sc.contextUnit && strings.Contains(txt, "QA21EX") {
									synthHasCtx = true
								}
							}
						}
					}
				},
				t: t,
			})
			defer srv.Close()

			model := M{"id": "mock-32k", "url": srv.URL, "context_window": 32768, "max_tokens": 4096, "max_concurrency": 3, "max_retries": 0}
			body := makeAuditBodyV6(set, points, model, true)
			rows := (&Server{}).runStrictPlan(withAuditModelState(context.Background()), "owner-sc12-e2e", body, set, model, "", strictExecution{
				pipeline:     true,
				active:       func() bool { return true },
				persist:      func(_ string, p func(M)) bool { p(M{}); return true },
				auditID:      "audit-sc12-" + sc.name,
				resumeRootID: "audit-sc12-" + sc.name,
				tempStore:    newMemTempArtifactStore(),
			})
			if len(rows) != 8 {
				t.Fatalf("expected 8 rows, got %d", len(rows))
			}
			for _, r := range rows {
				if !pointFinished(r) {
					t.Fatalf("rule %s did not finish: %+v", str(r, "point_id"), r)
				}
			}
			if !seenReviewKey || !seenReviewCtx {
				t.Fatalf("Stage-1 strict_review must send both QA20KEY and QA21EX verbatim: key=%v ctx=%v", seenReviewKey, seenReviewCtx)
			}
			if !synthHasKey {
				t.Fatalf("pt-opt-drill final strict_synthesis.evidence missing unit 66 QA20KEY (units=%v)", synthEvidenceUnits)
			}
			if synthHasCtx != sc.wantContextIn {
				t.Fatalf("pt-opt-drill final strict_synthesis.evidence unit %d QA21EX=%v, want %v", sc.contextUnit, synthHasCtx, sc.wantContextIn)
			}
		})
	}
}

// TestFileBatchC1MultiContractIsolationAndSupplementLink reproduces Codex 14:15:
//  1. Negative control: independent Contract B (distinct id/parse_version_id/sha256,
//     purpose="contract") containing "第二十条 ..." and "第三十条 本合同第二十条所列凭证按两年保管。QA21EX"
//     MUST NOT leak into Contract A's stage3PulledContractUnits or pt-opt-drill
//     final strict_synthesis.evidence when Contract A page 20 (unit 66, QA20KEY) is S.
//  2. Positive same-contract control: Contract A's own page 30 ("第三十条 本合同第二十条约定的演练由客户见证。QA21EX")
//     MUST be pulled verbatim into pt-opt-drill final strict_synthesis.evidence.
//  3. Positive cross-file supplement control: separate "补充协议.docx" modifying
//     "原合同第二十条 ... QA21SUP" MUST be pulled verbatim into pt-opt-drill
//     final strict_synthesis.evidence.
func TestFileBatchC1MultiContractIsolationAndSupplementLink(t *testing.T) {
	runCase := func(t *testing.T, name string, mutate func(set *evidenceSet) (targetUnit int, marker string, wantIn bool)) {
		t.Run(name, func(t *testing.T) {
			set, points := buildScale17Plus1Fixture()
			contractPage := 0
			for i := range set.passages {
				if !set.passages[i].contract {
					continue
				}
				contractPage++
				if contractPage == 20 {
					set.passages[i].text = "第二十条 应急演练频次为每半年一次。QA20KEY"
					set.passages[i].seg["text"] = set.passages[i].text
					set.reviewFacts[i].original = set.passages[i]
				}
			}
			targetUnit, marker, wantIn := mutate(&set)

			// 1. Direct unit check of stage3PulledContractUnits (unit 66=S, rest=N).
			ledger := buildContractLedger("owner-mc", set, nil)
			marks := make([]byte, len(set.reviewFacts))
			for i := range marks {
				marks[i] = 'N'
			}
			marks[65] = 'S' // unit 66 (Contract A page 20)
			pulled := stage3PulledContractUnits(ledger, points[5], set, nil, marks)
			pulledHasTarget := false
			for _, u := range pulled {
				if u == targetUnit {
					pulledHasTarget = true
				}
				// For independent Contract B negative control, verify NO Contract B unit leaked at all.
				if !wantIn && u > 112 {
					t.Fatalf("independent Contract B unit %d leaked into Contract A stage3PulledContractUnits: %v", u, pulled)
				}
			}
			if pulledHasTarget != wantIn {
				t.Fatalf("stage3PulledContractUnits target unit %d present=%v, want %v (pulled=%v)", targetUnit, pulledHasTarget, wantIn, pulled)
			}

			// 2. Real end-to-end check of pt-opt-drill final strict_synthesis.evidence.
			var mu sync.Mutex
			synthHasKey := false
			synthHasTarget := false
			leakedContractB := []int{}

			srv, _ := newFileBatchMockGateway(fbGatewayOpts{
				contractMatcher: func(_ M, txt string) string {
					if strings.Contains(txt, "QA20KEY") {
						return "S"
					}
					return "N"
				},
				rawBodyHook: func(task, _ string, input M) {
					if task != "strict_synthesis" || str(input, "point_id") != "pt-opt-drill" {
						return
					}
					mu.Lock()
					defer mu.Unlock()
					for _, row := range extractEvidenceRowsFromInput(input) {
						u := num(row, "unit", 0)
						txt := str(row, "text")
						if u == 66 && strings.Contains(txt, "QA20KEY") {
							synthHasKey = true
						}
						if u == targetUnit && strings.Contains(txt, marker) {
							synthHasTarget = true
						}
						if !wantIn && u > 112 {
							leakedContractB = append(leakedContractB, u)
						}
					}
				},
				t: t,
			})
			defer srv.Close()

			model := M{"id": "mock-32k", "url": srv.URL, "context_window": 32768, "max_tokens": 4096, "max_concurrency": 3, "max_retries": 0}
			body := makeAuditBodyV6(set, points, model, true)
			rows := (&Server{}).runStrictPlan(withAuditModelState(context.Background()), "owner-mc-e2e", body, set, model, "", strictExecution{
				pipeline:     true,
				active:       func() bool { return true },
				persist:      func(_ string, p func(M)) bool { p(M{}); return true },
				auditID:      "audit-mc-" + name,
				resumeRootID: "audit-mc-" + name,
				tempStore:    newMemTempArtifactStore(),
			})
			if len(rows) != 8 {
				t.Fatalf("expected 8 rows, got %d", len(rows))
			}
			for _, r := range rows {
				if !pointFinished(r) {
					t.Fatalf("rule %s did not finish: %+v", str(r, "point_id"), r)
				}
			}
			if !synthHasKey {
				t.Fatalf("pt-opt-drill final strict_synthesis.evidence missing unit 66 QA20KEY")
			}
			if synthHasTarget != wantIn {
				t.Fatalf("pt-opt-drill final strict_synthesis.evidence unit %d (%s) present=%v, want %v", targetUnit, marker, synthHasTarget, wantIn)
			}
			if len(leakedContractB) > 0 {
				t.Fatalf("independent Contract B units leaked into pt-opt-drill final strict_synthesis.evidence: %v", leakedContractB)
			}
		})
	}

	// 1. Negative control: independent Contract B must NOT leak into Contract A.
	runCase(t, "independent_contract_B_isolated_from_contract_A", func(set *evidenceSet) (int, string, bool) {
		cb := M{
			"id":               "contract-b-independent",
			"snapshot_file_id": "contract-b-independent",
			"name":             "乙机房维保合同.pdf",
			"purpose":          "contract",
			"sha256":           digest([]byte("contract-b-independent-v1")),
			"parse_version_id": "pv-contract-b",
			"parse_status":     "parsed",
			"checkbox_state":   "complete",
			"checkbox_review":  M{"version": 1, "checked": 0, "unchecked": 0, "unknown": 0},
		}
		set.contracts = append(set.contracts, cb)
		cbTexts := []string{
			"第十条 设备管理须知。",
			"第二十条 乙机房纸质凭证应在库房保存。",
			"第二十一条 乙机房消防设备定期盘点。",
			"第三十条 本合同第二十条所列凭证按两年保管。QA21EX",
			"第四十一条 乙机房防火制度。",
		}
		targetUnit := 0
		for idx, txt := range cbTexts {
			seg := M{"id": fmt.Sprintf("cb-s%d", idx+1), "locator_type": "pdf_page", "locator_label": fmt.Sprintf("第 %d 页", idx+1), "locator_meta": M{"page": idx + 1}, "text": txt, "parse_source": "text"}
			p := passage{file: cb, seg: seg, text: txt, contract: true, layered: true}
			set.passages = append(set.passages, p)
			set.reviewFacts = append(set.reviewFacts, reviewFact{offset: len(set.reviewFacts), original: p, summary: "独立合同B", source: passage{text: localAnchor(txt)}})
			if strings.Contains(txt, "QA21EX") {
				targetUnit = len(set.reviewFacts) // unit 116
			}
		}
		return targetUnit, "QA21EX", false
	})

	// 2. Positive same-contract control: Contract A's own page 30 referencing 本合同第二十条 MUST pull.
	runCase(t, "same_contract_A_page30_cross_ref_pulled", func(set *evidenceSet) (int, string, bool) {
		contractPage := 0
		targetUnit := 0
		for i := range set.passages {
			if !set.passages[i].contract {
				continue
			}
			contractPage++
			if contractPage == 30 {
				set.passages[i].text = "第三十条 本合同第二十条约定的演练由客户见证。QA21EX"
				set.passages[i].seg["text"] = set.passages[i].text
				set.reviewFacts[i].original = set.passages[i]
				targetUnit = i + 1
			}
		}
		return targetUnit, "QA21EX", true
	})

	// 3. Positive cross-file supplement control: separate 补充协议.docx modifying 原合同第二十条 MUST pull.
	runCase(t, "cross_file_supplement_docx_modifying_clause20_pulled", func(set *evidenceSet) (int, string, bool) {
		supp := M{
			"id":               "contract-supp-docx",
			"snapshot_file_id": "contract-supp-docx",
			"name":             "补充协议.docx",
			"purpose":          "contract",
			"sha256":           digest([]byte("contract-supp-docx-QA21SUP")),
			"parse_version_id": "pv-contract-supp-docx",
			"parse_status":     "parsed",
			"checkbox_state":   "complete",
			"checkbox_review":  M{"version": 1, "checked": 0, "unchecked": 0, "unknown": 0},
		}
		set.contracts = append(set.contracts, supp)
		txt := "第一条 原合同第二十条约定的应急演练频次调整为每季度一次，以本补充协议为准。QA21SUP"
		seg := M{"id": "supp-s1", "locator_type": "docx_paragraph", "locator_label": "第 1 段", "locator_meta": M{"paragraph": 1}, "text": txt, "parse_source": "text"}
		p := passage{file: supp, seg: seg, text: txt, contract: true, layered: true}
		set.passages = append(set.passages, p)
		set.reviewFacts = append(set.reviewFacts, reviewFact{offset: len(set.reviewFacts), original: p, summary: "补充协议", source: passage{text: localAnchor(txt)}})
		return len(set.reviewFacts), "QA21SUP", true
	})

	// 4-7. Stage A3 (Codex 14:21): 2 named main contracts (甲机房合同.pdf + 乙机房合同.pdf)
	// + 1 supplement file:
	//   - 乙机房合同补充协议.pdf referencing 《乙机房合同》第二十条 -> MUST NOT link/pull for 甲机房合同 (unit 66)
	//   - 甲机房合同补充协议.pdf referencing 《甲机房合同》第二十条 (both clause 30 & clause 20) -> MUST link/pull
	//   - Generic 补充协议.pdf naming neither -> MUST NOT falsely claim exclusive link in SupplementUnits,
	//     MUST conservatively preserve verbatim in Stage 3 with ambiguous_attribution=true & AmbiguousTarget=true!
	a3Cases := []struct {
		name               string
		suppName           string
		suppText           string
		wantInSuppUnits    bool
		wantInAmbigUnits   bool
		wantInPulledAndE2E bool
		wantAmbigFlag      bool
	}{
		{
			name:               "a3_contract_B_named_supplement_excluded_from_contract_A",
			suppName:           "乙机房合同补充协议.pdf",
			suppText:           "第三十条 《乙机房合同》第二十条约定的记录保存期限改为三年。QA21EX",
			wantInSuppUnits:    false,
			wantInAmbigUnits:   false,
			wantInPulledAndE2E: false,
			wantAmbigFlag:      false,
		},
		{
			name:               "a3_contract_A_named_supplement_clause30_included",
			suppName:           "甲机房合同补充协议.pdf",
			suppText:           "第三十条 《甲机房合同》第二十条约定的记录保存期限改为三年。QA21EX",
			wantInSuppUnits:    true,
			wantInAmbigUnits:   false,
			wantInPulledAndE2E: true,
			wantAmbigFlag:      false,
		},
		{
			name:               "a3_contract_A_named_supplement_clause20_included",
			suppName:           "甲机房合同补充协议.pdf",
			suppText:           "第二十条 《甲机房合同》的应急演练频次调整为每月一次。QA21EX",
			wantInSuppUnits:    true,
			wantInAmbigUnits:   false,
			wantInPulledAndE2E: true,
			wantAmbigFlag:      false,
		},
		{
			name:               "a3_ambiguous_generic_supplement_across_two_contracts_preserved_with_flag",
			suppName:           "补充协议.pdf",
			suppText:           "第三十条 原合同第二十条约定的记录保存期限改为三年。QA21EX",
			wantInSuppUnits:    false,
			wantInAmbigUnits:   true,
			wantInPulledAndE2E: true,
			wantAmbigFlag:      true,
		},
	}
	for _, tc := range a3Cases {
		t.Run(tc.name, func(t *testing.T) {
			set, points := buildScale17Plus1Fixture()
			// Rename Contract A to 甲机房合同.pdf & set page 20 = QA20KEY.
			set.contracts[0]["name"] = "甲机房合同.pdf"
			contractPage := 0
			for i := range set.passages {
				if !set.passages[i].contract {
					continue
				}
				set.passages[i].file = set.contracts[0]
				contractPage++
				if contractPage == 20 {
					set.passages[i].text = "第二十条 应急演练频次为每半年一次。QA20KEY"
					set.passages[i].seg["text"] = set.passages[i].text
				}
				set.reviewFacts[i].original = set.passages[i]
			}
			// Add independent Contract B (乙机房合同.pdf, file=19, 5 units -> units 113..117).
			cb := M{
				"id": "contract-b-yi", "snapshot_file_id": "contract-b-yi", "name": "乙机房合同.pdf",
				"purpose": "contract", "sha256": digest([]byte("contract-b-yi-v1")),
				"parse_version_id": "pv-contract-b-yi", "parse_status": "parsed",
				"checkbox_state": "complete", "checkbox_review": M{"version": 1, "checked": 0, "unchecked": 0, "unknown": 0},
			}
			set.contracts = append(set.contracts, cb)
			for idx, txt := range []string{
				"第十条 乙机房设备管理须知。",
				"第二十条 乙机房纸质凭证应在库房保存。",
				"第二十一条 乙机房消防设备定期盘点。",
				"第三十条 本合同第二十条所列凭证按两年保管。",
				"第四十一条 乙机房防火制度。",
			} {
				seg := M{"id": fmt.Sprintf("cby-s%d", idx+1), "locator_type": "pdf_page", "locator_label": fmt.Sprintf("第 %d 页", idx+1), "locator_meta": M{"page": idx + 1}, "text": txt, "parse_source": "text"}
				p := passage{file: cb, seg: seg, text: txt, contract: true, layered: true}
				set.passages = append(set.passages, p)
				set.reviewFacts = append(set.reviewFacts, reviewFact{offset: len(set.reviewFacts), original: p, summary: "乙机房合同", source: passage{text: localAnchor(txt)}})
			}
			// Add supplement file (file=20, unit 118).
			supp := M{
				"id": "contract-supp-a3", "snapshot_file_id": "contract-supp-a3", "name": tc.suppName,
				"purpose": "supplement", "sha256": digest([]byte(tc.name + ":" + tc.suppText)),
				"parse_version_id": "pv-supp-a3-" + tc.name, "parse_status": "parsed",
				"checkbox_state": "complete", "checkbox_review": M{"version": 1, "checked": 0, "unchecked": 0, "unknown": 0},
			}
			set.contracts = append(set.contracts, supp)
			sSeg := M{"id": "supp-a3-s1", "locator_type": "pdf_page", "locator_label": "第 1 页", "locator_meta": M{"page": 1}, "text": tc.suppText, "parse_source": "text"}
			sp := passage{file: supp, seg: sSeg, text: tc.suppText, contract: true, layered: true}
			set.passages = append(set.passages, sp)
			set.reviewFacts = append(set.reviewFacts, reviewFact{offset: len(set.reviewFacts), original: sp, summary: "补充协议", source: passage{text: localAnchor(tc.suppText)}})
			suppUnit := len(set.reviewFacts) // unit 118

			// 1. Check ledger linkage (SupplementUnits vs AmbiguousSupplementUnits) & stage3PulledContractUnits.
			ledger := buildContractLedger("owner-a3", set, nil)
			c66 := ledger.clauseByUnit[66]
			inSupp := false
			for _, u := range c66.SupplementUnits {
				if u == suppUnit {
					inSupp = true
				}
			}
			inAmbig := false
			for _, u := range c66.AmbiguousSupplementUnits {
				if u == suppUnit {
					inAmbig = true
				}
			}
			if inSupp != tc.wantInSuppUnits || inAmbig != tc.wantInAmbigUnits {
				t.Fatalf("ledger unit 66 linkage mismatch: inSupp=%v (want %v), inAmbig=%v (want %v); supp=%v ambig=%v",
					inSupp, tc.wantInSuppUnits, inAmbig, tc.wantInAmbigUnits, c66.SupplementUnits, c66.AmbiguousSupplementUnits)
			}
			if ledger.clauseByUnit[suppUnit].AmbiguousTarget != tc.wantAmbigFlag {
				t.Fatalf("supp unit AmbiguousTarget=%v, want %v", ledger.clauseByUnit[suppUnit].AmbiguousTarget, tc.wantAmbigFlag)
			}

			marks := make([]byte, len(set.reviewFacts))
			for i := range marks {
				marks[i] = 'N'
			}
			marks[65] = 'S'
			pulled := stage3PulledContractUnits(ledger, points[5], set, nil, marks)
			pulledHasSupp := false
			for _, u := range pulled {
				if u == suppUnit {
					pulledHasSupp = true
				}
				if u >= 113 && u <= 117 {
					t.Fatalf("independent Contract B unit %d leaked into Contract A pulled units: %v", u, pulled)
				}
			}
			if pulledHasSupp != tc.wantInPulledAndE2E {
				t.Fatalf("stage3PulledContractUnits suppUnit %d present=%v, want %v (pulled=%v)", suppUnit, pulledHasSupp, tc.wantInPulledAndE2E, pulled)
			}

			// 2. End-to-end check on pt-opt-drill final strict_synthesis.evidence.
			var mu sync.Mutex
			synthHasKey := false
			synthHasSupp := false
			synthSuppAmbigFlag := false

			srv, _ := newFileBatchMockGateway(fbGatewayOpts{
				contractMatcher: func(_ M, txt string) string {
					if strings.Contains(txt, "QA20KEY") {
						return "S"
					}
					return "N"
				},
				rawBodyHook: func(task, _ string, input M) {
					if task != "strict_synthesis" || str(input, "point_id") != "pt-opt-drill" {
						return
					}
					mu.Lock()
					defer mu.Unlock()
					for _, row := range extractEvidenceRowsFromInput(input) {
						u := num(row, "unit", 0)
						txt := str(row, "text")
						if u == 66 && strings.Contains(txt, "QA20KEY") {
							synthHasKey = true
						}
						if u == suppUnit && strings.Contains(txt, "QA21EX") {
							synthHasSupp = true
						}
					}
					// Inspect raw evidence rows (map or ledger wire) for ambiguous_attribution flag.
					if ev, ok := input["evidence"].([]any); ok {
						for _, item := range ev {
							switch row := item.(type) {
							case map[string]any:
								if num(row, "unit", 0) == suppUnit && flag(row, "ambiguous_attribution") {
									synthSuppAmbigFlag = true
								}
							case []any:
								if len(row) >= 4 {
									if at, ok := row[3].([]any); ok && len(at) >= 1 && num(M{"n": at[0]}, "n", 0) == suppUnit {
										if len(row) >= 6 {
											if attrs := object(row[5]); flag(attrs, "ambiguous_attribution") {
												synthSuppAmbigFlag = true
											}
										}
									}
								}
							}
						}
					}
				},
				t: t,
			})
			defer srv.Close()

			model := M{"id": "mock-32k", "url": srv.URL, "context_window": 32768, "max_tokens": 4096, "max_concurrency": 3, "max_retries": 0}
			body := makeAuditBodyV6(set, points, model, true)
			rows := (&Server{}).runStrictPlan(withAuditModelState(context.Background()), "owner-a3-e2e", body, set, model, "", strictExecution{
				pipeline:     true,
				active:       func() bool { return true },
				persist:      func(_ string, p func(M)) bool { p(M{}); return true },
				auditID:      "audit-a3-" + tc.name,
				resumeRootID: "audit-a3-" + tc.name,
				tempStore:    newMemTempArtifactStore(),
			})
			if len(rows) != 8 {
				t.Fatalf("expected 8 rows, got %d", len(rows))
			}
			for _, r := range rows {
				if !pointFinished(r) {
					t.Fatalf("rule %s did not finish: %+v", str(r, "point_id"), r)
				}
			}
			if !synthHasKey {
				t.Fatalf("pt-opt-drill final strict_synthesis.evidence missing unit 66 QA20KEY")
			}
			if synthHasSupp != tc.wantInPulledAndE2E {
				t.Fatalf("pt-opt-drill final strict_synthesis.evidence suppUnit %d present=%v, want %v", suppUnit, synthHasSupp, tc.wantInPulledAndE2E)
			}
			if tc.wantAmbigFlag && !synthSuppAmbigFlag {
				t.Fatalf("expected ambiguous_attribution=true on generic supplement unit %d in final strict_synthesis.evidence", suppUnit)
			}
		})
	}
}

// TestFileBatchSectionSharedClausesEndToEndByteExactReconstruction verifies
// Codex #158 (a)+(b) end-to-end on the full 17+1 dense 66-page contract fixture:
// every single slot of every strict_synthesis_section HTTP request reconstructs
// 100% byte-for-byte to the original verbatim passage, and measureContractBytesInInput
// honestly counts every shared_clauses & text_parts byte.
func TestFileBatchSectionSharedClausesEndToEndByteExactReconstruction(t *testing.T) {
	set, points := buildScale17Plus1Fixture()
	var mu sync.Mutex
	sectionReqs := 0
	sharedSectionReqs := 0
	verifiedSlots := 0

	srv, metrics := newFileBatchMockGateway(fbGatewayOpts{
		rawBodyHook: func(task, _ string, input M) {
			if task != "strict_synthesis_section" {
				return
			}
			mu.Lock()
			defer mu.Unlock()
			sectionReqs++
			sc := object(input["shared_clauses"])
			if len(sc) > 0 {
				sharedSectionReqs++
			}
			for _, row := range maps(input["evidence"]) {
				u := num(row, "unit", 0)
				if u < 1 || u > len(set.reviewFacts) {
					t.Errorf("invalid section unit %d", u)
					continue
				}
				got, ok := reconstructSectionSlotText(row, sc)
				if !ok {
					t.Errorf("failed to reconstruct section slot unit %d", u)
					continue
				}
				want := set.reviewFacts[u-1].original.text
				if got != want {
					t.Errorf("byte mismatch on unit %d: got len=%d want len=%d", u, len(got), len(want))
				}
				verifiedSlots++
			}
			if len(sc) > 0 && measureContractBytesInInput(input) <= 0 {
				t.Errorf("measureContractBytesInInput returned 0 for section with contract shared_clauses")
			}
		},
		t: t,
	})
	defer srv.Close()

	model := M{"id": "mock-32k", "url": srv.URL, "context_window": 32768, "max_tokens": 4096, "max_concurrency": 3, "max_retries": 0}
	body := makeAuditBodyV6(set, points, model, true)
	rows := (&Server{}).runStrictPlan(withAuditModelState(context.Background()), "owner-rt", body, set, model, "", strictExecution{
		pipeline:     true,
		active:       func() bool { return true },
		persist:      func(_ string, p func(M)) bool { p(M{}); return true },
		auditID:      "audit-rt-exact",
		resumeRootID: "audit-rt-exact",
		tempStore:    newMemTempArtifactStore(),
	})
	if len(rows) != 8 {
		t.Fatalf("expected 8 completed rows, got %d", len(rows))
	}
	if sectionReqs == 0 || sharedSectionReqs == 0 || verifiedSlots == 0 {
		t.Fatalf("expected shared sections exercised and verified: sectionReqs=%d shared=%d slots=%d", sectionReqs, sharedSectionReqs, verifiedSlots)
	}
	t.Logf("End-to-End Byte-Exact Section Reconstruction: %d/%d sections used shared_clauses, %d/%d slots reconstructed byte-for-byte verbatim, section_contract_bytes=%d",
		sharedSectionReqs, sectionReqs, verifiedSlots, verifiedSlots, metrics.sectionContractBytes.Load())
}

// TestFileBatchScale17Plus1Alternatives benchmarks realistic sparse contract
// relevance on the same 17+1 + 66-page contract + 8 rules (still 528/528
// verbatim Stage-1 page×rule coverage + page-60 ZX91 conflict), reporting
// per-stage contract bytes, total HTTP wire bytes, and wall speedup.
func TestFileBatchScale17Plus1Alternatives(t *testing.T) {
	const mockLatency = 12 * time.Millisecond
	matcher := func(p M, txt string) string {
		if strings.Contains(txt, "ZX91") {
			return "C"
		}
		switch str(p, "id") {
		case "pt-completeness":
			if strings.Contains(txt, "第一条") || strings.Contains(txt, "第三条") {
				return "S"
			}
		case "pt-timeline":
			if strings.Contains(txt, "第二条") {
				return "S"
			}
		case "pt-contradiction":
			if strings.Contains(txt, "第四条") {
				return "S"
			}
		case "pt-scope":
			if strings.Contains(txt, "第五条") {
				return "S"
			}
		case "pt-opt-sla":
			if strings.Contains(txt, "第十二条") {
				return "S"
			}
		case "pt-opt-drill":
			if strings.Contains(txt, "第二十条") {
				return "S"
			}
		case "pt-opt-training":
			if strings.Contains(txt, "第三十五条") {
				return "S"
			}
		case "pt-opt-security":
			if strings.Contains(txt, "第五十条") {
				return "S"
			}
		}
		return "N"
	}

	runSparse := func(useFileBatch bool) (*fbGatewayMetrics, time.Duration, int) {
		set, points := buildScale17Plus1Fixture()
		contractPage := 0
		for i := range set.passages {
			if !set.passages[i].contract {
				continue
			}
			contractPage++
			if contractPage == 60 {
				set.passages[i].text += " 规定乙方须在每次应急演练后提供蓝色签章回执ZX91。"
				set.passages[i].seg["text"] = set.passages[i].text
				set.reviewFacts[i].original = set.passages[i]
			}
		}
		srv, m := newFileBatchMockGateway(fbGatewayOpts{
			latency:         mockLatency,
			contractMatcher: matcher,
			t:               t,
		})
		defer srv.Close()
		model := M{"id": "mock-32k", "url": srv.URL, "context_window": 32768, "max_tokens": 4096, "max_concurrency": 3, "max_retries": 0, "timeout_sec": 60}
		body := makeAuditBodyV6(set, points, model, useFileBatch)
		start := time.Now()
		rows := (&Server{}).runStrictPlan(withAuditModelState(context.Background()), "owner-alt", body, set, model, "", strictExecution{
			pipeline:     true,
			active:       func() bool { return true },
			persist:      func(_ string, p func(M)) bool { p(M{}); return true },
			auditID:      fmt.Sprintf("audit-alt-%v", useFileBatch),
			resumeRootID: fmt.Sprintf("audit-alt-%v", useFileBatch),
			tempStore:    newMemTempArtifactStore(),
		})
		elapsed := time.Since(start)
		done := 0
		for _, r := range rows {
			if pointFinished(r) {
				done++
			}
		}
		return m, elapsed, done
	}

	legacyM, legacyElapsed, legacyDone := runSparse(false)
	fbM, fbElapsed, fbDone := runSparse(true)
	if legacyDone != 8 || fbDone != 8 {
		t.Fatalf("sparse 17+1 did not finish 8/8: legacy=%d fb=%d", legacyDone, fbDone)
	}
	redPct := float64(legacyM.contractInputBytes.Load()-fbM.contractInputBytes.Load()) / float64(legacyM.contractInputBytes.Load()) * 100
	wirePct := float64(legacyM.totalInputBytes.Load()-fbM.totalInputBytes.Load()) / float64(legacyM.totalInputBytes.Load()) * 100
	speedup := float64(legacyElapsed) / float64(max(int64(1), int64(fbElapsed)))
	t.Logf("17+1 Sparse Realistic Contract Relevance (8 rules, 66p contract + ZX91, 528/528 Stage-1 coverage):")
	t.Logf("  LEGACY: calls=%d (review=%d, section=%d, synth=%d), contract_bytes=%d (review=%d, section=%d, synth=%d), wire=%d, wall=%v",
		legacyM.totalCalls.Load(), legacyM.reviewCalls.Load(), legacyM.sectionCalls.Load(), legacyM.synthesisCalls.Load(),
		legacyM.contractInputBytes.Load(), legacyM.reviewContractBytes.Load(), legacyM.sectionContractBytes.Load(), legacyM.synthContractBytes.Load(),
		legacyM.totalInputBytes.Load(), legacyElapsed)
	t.Logf("  BATCH1: calls=%d (review=%d, section=%d, synth=%d), contract_bytes=%d (review=%d, section=%d, synth=%d), wire=%d, wall=%v",
		fbM.totalCalls.Load(), fbM.reviewCalls.Load(), fbM.sectionCalls.Load(), fbM.synthesisCalls.Load(),
		fbM.contractInputBytes.Load(), fbM.reviewContractBytes.Load(), fbM.sectionContractBytes.Load(), fbM.synthContractBytes.Load(),
		fbM.totalInputBytes.Load(), fbElapsed)
	stage1RedPct := float64(legacyM.reviewContractBytes.Load()-fbM.reviewContractBytes.Load()) / float64(legacyM.reviewContractBytes.Load()) * 100
	t.Logf("  SPARSE IMPROVEMENT: contract_bytes_reduction=%.1f%% (stage1_review_reduction=%.1f%%), total_wire_reduction=%.1f%%, wall_speedup=%.2fx", redPct, stage1RedPct, wirePct, speedup)
	if stage1RedPct < 60.0 {
		t.Fatalf("expected >= 60%% Stage-1 contract reduction on sparse relevance, got %.1f%%", stage1RedPct)
	}
	if fbM.contractInputBytes.Load() >= legacyM.contractInputBytes.Load() || fbM.totalInputBytes.Load() >= legacyM.totalInputBytes.Load() {
		t.Fatalf("expected contract and total wire byte reductions on sparse relevance")
	}
	if fbElapsed >= legacyElapsed {
		t.Fatalf("expected wall speedup on sparse relevance, got fb=%v >= legacy=%v", fbElapsed, legacyElapsed)
	}
}
