package main

import "fmt"

// Absence of the marker freezes the older wire format, capacity, legend
// interpretation, retry plan and receipt validation for historical reports.
func layeredReview(b M) bool {
	return compactReview(b) && flag(b, "group_labels") && flag(b, "layered_synthesis")
}

// Only the final synthesis may use the extra room. Never update the model
// configuration, change output limits, disable reasoning or widen a proxy.
const finalContextLimit = 131072

func finalSynthesisModel(model M) M {
	size := num(model, "context_window", 0)
	if size >= 65536 && size < finalContextLimit && str(model, "text_protocol") != textStream && fastModel(model) {
		m := merge(M{}, model)
		m["context_window"] = finalContextLimit
		return m
	}
	return model
}

const layeredPrompt = " 按原文顺序核对全部相关原片和对照组，核对同一对象、同一时段的合同要求及实际记录。批次理由只作线索。引文只用 evidence 的 index，切勿误用全局原片号、行号或文件号。只列关键依据和需要逐条核实的分歧，不重复抄表。"
const directBatchPrompt = " 通过或不适用须在有相关原片的每个批次各引至少一条相关原文。"
const ledgerPrompt = " evidence 是明细表。每行依次为 [index,原文text,标记,[全局unit,file,batch,start,原件位置],可选表格,可选原片属性]。引用只用每行首列 index。标记 C=conflict，U=uncertain，G=group_context，N=scope_only，可并存，空串为其余原文。按 file_inventory 的 file 编号核实 contract。表格为 [表定义ref,物理行号,cells,可选行属性]，在同文件 table_defs 中取该 ref 的表头和类型。cells 中每格为 [列,起,止]，合并起点可另带第4、5值即末行、末列。其余 through、merged、scores、symbols 均按本行处理。判通过或不适用须逐一引用并解释所有 C 和 U。"

// A wire-only representation. Rows never share text, state, cell coordinates
// or references. A heading belongs to one physical table in one file. Keep
// the independent, unmodified canonical request for all server-side checks.
func (r synthesisRequest) ledger() synthesisRequest {
	files, rows := maps(r.input["file_inventory"]), maps(r.input["evidence"])
	definitions, refs := []M{}, map[string]int{}
	wire := make([][]any, len(rows))
	for i, row := range rows {
		file, ok := validEvidenceFileRef(row, files, false)
		if !ok || num(row, "index", 0) != i+1 || num(row, "unit", 0) < 1 || num(row, "batch", 0) < 1 ||
			row["position"] == nil || num(row, "start", -1) < 0 || row["at"] != nil || row["grid"] != nil {
			return r
		}
		item := merge(M{}, row)
		var gridValues []any
		at := []any{row["unit"], file, row["batch"], row["start"], row["position"]}
		mark := ""
		for j, k := range []string{"conflict", "uncertain", "group_context", "scope_only"} {
			if flag(row, k) {
				mark += "CUGN"[j : j+1]
				delete(item, k)
			}
		}
		for _, k := range []string{"index", "text", "unit", "file", "batch", "start", "position", "contract"} {
			delete(item, k)
		}
		if grid := object(row["table"]); str(grid, "id") != "" && num(grid, "row", 0) > 0 && grid["cells"] != nil {
			ref, _, _, ok := internTableDef(&definitions, refs, file, grid)
			if !ok {
				return r
			}
			details := tableRowDetails(grid)
			gridValues = []any{ref, grid["row"], ledgerCells(grid, details)}
			if len(details) > 0 {
				gridValues = append(gridValues, details)
			}
			delete(item, "table")
		}
		wire[i] = []any{row["index"], row["text"], mark, at}
		if gridValues != nil || len(item) > 0 {
			wire[i] = append(wire[i], gridValues)
		}
		if len(item) > 0 {
			wire[i] = append(wire[i], item)
		}
	}
	body := merge(M{}, r.input)
	body["evidence"] = wire
	if len(definitions) > 0 {
		body["table_defs"] = definitions
	}
	return synthesisRequest{r.prompt + ledgerPrompt, r.input, body}
}

// A local origin is already identified by the row and physical column.
// Append its exact terminal coordinates there. Inherited origins keep their
// original R...C... reference and range, even if the origin row is absent.
func ledgerCells(grid, details M) any {
	cells, ok := grid["cells"].([][3]int)
	if !ok || len(object(details["through"])) == 0 {
		return grid["cells"]
	}
	remaining := merge(M{}, object(details["through"]))
	packed := make([][]int, len(cells))
	for i, c := range cells {
		packed[i] = []int{c[0], c[1], c[2]}
		key := fmt.Sprintf("R%dC%d", num(grid, "row", 0), c[0])
		if end, ok := remaining[key].([]int); ok && len(end) == 2 {
			packed[i] = append(packed[i], end...)
			delete(remaining, key)
		}
	}
	if len(remaining) == 0 {
		delete(details, "through")
	} else {
		details["through"] = remaining
	}
	return packed
}

func (r synthesisRequest) fitsFast(model M) bool {
	return packedRuneCount(r.payload)+40 <= synthesisBudget(model, r.prompt)
}

// Try the frozen budget first, including lossless packing. The larger window
// is a last resort for the final call. Never change the budget of a section.
func (r synthesisRequest) planFinal(model M) (synthesisRequest, M, bool) {
	if headers, ok := compactHeaders(maps(r.input["evidence"])); ok {
		wire := merge(merge(M{}, r.input), M{"evidence": headers})
		if c := (synthesisRequest{r.prompt + headingPrompt, r.input, wire}); c.fitsFast(model) {
			return c, model, true
		}
	}
	rRunes := packedRuneCount(r.payload)
	if rRunes+40 <= synthesisBudget(model, r.prompt) {
		return r, model, true
	}
	packed := r.ledger()
	packedRunes := packedRuneCount(packed.payload)
	if packedRunes+40 <= synthesisBudget(model, packed.prompt) {
		return packed, model, true
	}
	larger := finalSynthesisModel(model)
	if packedRunes+40 <= synthesisBudget(larger, packed.prompt) {
		return packed, larger, true
	}
	if rRunes+40 <= synthesisBudget(larger, r.prompt) {
		return r, larger, true
	}
	return r, model, false
}

func recordLayeredResult(row, model M, units, direct int) {
	row["synthesis_protocol"] = 3
	row["synthesis_context_window"] = num(model, "context_window", 16000)
	row["synthesis_units"] = units
	row["synthesis_direct_units"] = direct
	if str(row, "diagnostic_code") == "unresolved_group_evidence" {
		row["synthesis_review_required"] = true
	}
}

// Each section nominates the exact slots checked. Facts are short statements
// attached to those slots, never replacements for the corresponding originals.
const layeredSectionPrompt = sectionInstruction + `核对对象、期间、次数、明细和汇总、异常与闭环，合同只界定要求，scope_only 只说明范围。本段若有非范围原片，至少标出其中一条为 C、U 或 K。返回且只返回 JSON {"review_id":"原值","point_id":"原值","section":1,"checks":{"1":"K","2":"R"},"facts":{"1":"该原片的具体事实或分歧"}}。section 原样返回。checks 用本段 slot 逐号覆盖所有原片，每项一个字母，C 冲突，U 疑点，K 关键原文，R 其余已核。多类并存按 C、U、K、R 优先。保留全部反例和疑点，至少一条 C、U 或 K。facts 只列每个 C、U、K 的 slot 及对应简短事实，每项一句且不超过300字，避免誊抄整行，不能将无关定位当成证据。不能使用 unit 或组号。`

const layeredFinalPrompt = " section_findings.facts 对象的键是全局 unit，值为该原片的单条核对意见。旧式文本意见仅适用于本段 units。按相同 unit 回查 evidence 原文，意见不得代替引文。各段有非 scope_only 原文时须优先引用。范围原文可附作对照，但不能作为履约证据，通过或不符必须另引实际交付记录。"

// Never rebind a new run to results of a different synthesis protocol.
func bindLayeredWindows(windows []strictWindow) {
	for i := range windows {
		windows[i].key = digest([]byte("layered-v1:" + windows[i].key))
	}
}

// A lower bound only: exclude all shareable prose, new nominations and
// section findings. Never send this probe or treat it as reviewed coverage.
func mandatoryEvidenceFits(prompt string, input M, rows []M, direct map[int]bool, model M) bool {
	files := maps(input["file_inventory"])
	var originals []M
	for _, row := range rows {
		if direct[num(row, "unit", 0)] && !textShareable(row, files) {
			originals = append(originals, merge(merge(M{}, row), M{"index": len(originals) + 1}))
		}
	}
	if len(originals) == 0 {
		return true
	}
	body := pick(input, "task", "point", "point_id", "review_version", "file_inventory", "comparisons", "original_result")
	body["evidence"] = originals
	probe := synthesisRequest{prompt + sectionFinalPrompt + layeredFinalPrompt, body, body}
	_, _, ok := probe.planFinal(model)
	return ok
}

// After section checks, exact shared endings/clauses remain available.
// Use a larger final window only after checking the original one.
func (r synthesisRequest) planSectionFinal(model M) (synthesisRequest, M) {
	choices := []M{model}
	if larger := finalSynthesisModel(model); num(larger, "context_window", 0) > num(model, "context_window", 0) {
		choices = append(choices, larger)
	}
	for _, candidate := range choices {
		if r.fitsFast(candidate) {
			return r, candidate
		}
		if wire := r.ledger(); wire.fitsFast(candidate) {
			return wire, candidate
		}
		origins := r.compactOrigins()
		if origins.fitsFast(candidate) {
			return origins, candidate
		}
		endings := origins.shareEndings()
		if endings.fitsFast(candidate) {
			return endings, candidate
		}
		if combined := endings.shareClauses(); combined.fitsFast(candidate) {
			return combined, candidate
		}
		if endings.payload["shared_endings"] != nil {
			if clauses := origins.shareClauses(); clauses.fitsFast(candidate) {
				return clauses, candidate
			}
		}
	}
	return r, model
}

// The direct final sees all relevant originals at once. A positive finding
// must still give the reviewer at least one anchor for every related batch.
func checkBatchSupport(p, row, reply M, evidence []M) M {
	if !has([]string{"pass", "not_applicable"}, str(row, "verdict")) {
		return row
	}
	open := map[int]bool{}
	for _, e := range evidence {
		if !flag(e, "scope_only") {
			open[num(e, "batch", 0)] = true
		}
	}
	refs, _ := citationEntries(reply["citations"])
	for _, ref := range refs {
		n := num(ref, "index", 0)
		if n > 0 && n <= len(evidence) && !flag(evidence[n-1], "scope_only") {
			delete(open, num(evidence[n-1], "batch", 0))
		}
	}
	if len(open) > 0 {
		return groupDoubt(p, row, "unresolved_group_evidence", "综合结论缺少部分相关批次的原文依据，尚不能确认通过或不适用。", maps(row["citations"]))
	}
	return row
}
