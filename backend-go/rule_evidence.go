package main

import (
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

const indexPrompt = " table_pending 表示表格核验尚未完成，不能单凭该表认定通过、不符、缺项或不适用。"
const comparisonPrompt = " comparisons 按相同结构归集交付文件。files 对应文件编号，same 和 different 各行均按 files 顺序列出对应的全局 unit。逐行比对日期、对象、数量、勾选、异常和签认，注意共用模板与重复计数。文字相同不能证明同一次履约，差异也不等于矛盾。必须回到各自原文和上下文。"
const headingPrompt = " table.headers_from 指同一文件同一张表在本请求中给出完整表头的 evidence.unit，须按该表头核对当前行。"
const plainUncertaintyPrompt = " 有疑点的原文判通过或不适用须逐一引用，并在 uncertainty_resolution 解释如何排除疑点。"
const originPrompt = " origins 与 evidence 按顺序一一对应，每项为 [unit,批次号,段内起点,原位置,疑点标记]，末项 1 表示 uncertain=true。按 file 对照 file_inventory.ref 的 contract 区分合同与交付。引用仍用 index。"
const endingPrompt = " 含 text_prefix 的每条原片，原文是该前缀紧接同一 file 的 shared_endings 全文，无额外分隔。须逐条核对完整内容，引用各自 index，模板文字不能证明履约。"
const clausePrompt = " text_parts 为原文各部分，字符串原样保留，整数取 shared_clauses 中同一 file 下从 1 开始的第几段原文。按顺序无间隔拼接后逐条核对，引用各自 index，不能将文字相同当作同一次履约。"

// Bind the decision to the comparison plan as well as the verified original
// window. In particular, an interrupted table check may finish on a resume.
func (idx *evidenceIndex) bindWindows(windows []strictWindow) {
	var layout []any
	for _, f := range idx.families {
		layout = append(layout, []any{f.refs, f.starts, f.shared})
	}
	key := digest([]byte(indexPrompt + comparisonPrompt + headingPrompt + plainUncertaintyPrompt + originPrompt + endingPrompt + pack(layout)))
	for i, w := range windows {
		var pending []int
		for j := range w.sources {
			if idx.units[w.first+j].pending {
				pending = append(pending, j)
			}
		}
		windows[i].key = digest([]byte(key + idx.tableWindowKey(w) + pack(pending)))
	}
}

// When many short paragraphs compete with the original text for space,
// send their repeated field names once. Keep the independent full objects
// for the server-side citation, scope and uncertainty checks.
func (r synthesisRequest) compactOrigins() synthesisRequest {
	if r.input["comparisons"] != nil {
		return r.inlineLocations()
	}
	var origins [][]any
	var evidence []M
	files := maps(r.input["file_inventory"])
	for _, row := range maps(r.input["evidence"]) {
		if row["table"] != nil {
			return r.inlineLocations()
		}
		if _, ok := validEvidenceFileRef(row, files, true); !ok {
			return r
		}
		uncertain := 0
		if flag(row, "uncertain") {
			uncertain = 1
		}
		origins = append(origins, []any{row["unit"], row["batch"], row["start"], row["position"], uncertain})
		e := merge(M{}, row)
		for _, k := range []string{"unit", "batch", "start", "position", "uncertain", "contract"} {
			delete(e, k)
		}
		evidence = append(evidence, e)
	}
	r.prompt += originPrompt
	r.payload = merge(merge(M{}, r.input), M{"origins": origins, "evidence": evidence})
	return r
}

func hasSectionSelections(e M) bool {
	return e["selection_columns"] != nil || flag(e, "checkbox_pending") || selectionMark.MatchString(str(e, "text"))
}

func validEvidenceFileRef(row M, files []M, strictContract bool) (int, bool) {
	file := num(row, "file", 0)
	if file < 1 || file > len(files) || num(files[file-1], "ref", 0) != file {
		return 0, false
	}
	if strictContract {
		_, ok := files[file-1]["contract"].(bool)
		return file, ok && row["contract"] == files[file-1]["contract"]
	}
	return file, flag(files[file-1], "contract") == flag(row, "contract")
}

func textShareable(e M, files []M) bool {
	_, ok := validEvidenceFileRef(e, files, true)
	return ok && e["contract"] == false && e["table"] == nil && !hasSectionSelections(e) &&
		!flag(e, "scope_only") && !flag(e, "table_pending")
}

// Only after every original has been examined verbatim in a section.
// Share exact trailing text within one delivery. Prefer a clause boundary.
// The canonical evidence used to check citations never changes.
func (r synthesisRequest) shareEndings() synthesisRequest {
	if r.input["section_findings"] == nil {
		return r
	}
	groups := map[int][]int{}
	files := maps(r.input["file_inventory"])
	original := maps(r.input["evidence"])
	for i, e := range original {
		if textShareable(e, files) {
			f := num(e, "file", 0)
			groups[f] = append(groups[f], i)
		}
	}
	rows := append([]M(nil), maps(r.payload["evidence"])...)
	endings := M{}
	for file, ids := range groups {
		if len(ids) < 3 {
			continue
		}
		common := []rune(str(original[ids[0]], "text"))
		for _, i := range ids[1:] {
			other := []rune(str(original[i], "text"))
			n := 0
			for n < len(common) && n < len(other) && common[len(common)-n-1] == other[len(other)-n-1] {
				n++
			}
			common = common[len(common)-n:]
			if len(common) < 160 {
				break
			}
		}
		// A long uninterrupted paragraph may have no punctuation before
		// the slice boundary. Never split a number, Latin word or emoji.
		cut := -1
		for i, c := range common {
			if len(common)-i <= 160 {
				break
			}
			if strings.ContainsRune("，。；：！？\n", c) {
				cut = i + 1
				break
			}
			if cut < 0 && unicode.Is(unicode.Han, c) && unicode.Is(unicode.Han, common[i+1]) {
				cut = i + 1
			}
		}
		if cut < 0 || len(common)-cut < 160 {
			continue
		}
		tail := string(common[cut:])
		endings[strconv.Itoa(file)] = tail
		for _, i := range ids {
			e := merge(M{}, rows[i])
			e["text_prefix"] = strings.TrimSuffix(str(e, "text"), tail)
			delete(e, "text")
			rows[i] = e
		}
	}
	if len(endings) != 0 {
		r.prompt += endingPrompt
		r.payload = merge(merge(M{}, r.payload), M{"shared_endings": endings, "evidence": rows})
	}
	return r
}

// A point is joined only to its own verified receipt stream. All slices
// remain in marks, including unrelated ones. Reviewers can distinguish a
// directly classified slice from context supplied by another group member.
type ruleEvidence struct {
	marks    []byte
	batchOf  []int
	required []bool
}

func linkRuleEvidence(id string, batches []M, units int) *ruleEvidence {
	r := &ruleEvidence{make([]byte, 0, units), make([]int, units), make([]bool, units)}
	for i, b := range batches {
		first := num(b, "first", -1)
		labels, valid := sourceMarks(b)
		if !valid || first != len(r.marks) || num(b, "batch", 0) != i+1 || first+len(labels) > units || strings.TrimSpace(str(b, "reason")) == "" ||
			(id != "" && str(b, "point_id") != id) {
			return nil
		}
		local := str(b, "check_method") == "local"
		for j := range labels {
			r.batchOf[first+j] = i + 1
			if local && labels[j] == 'G' {
				r.required[first+j] = true
			}
		}
		for _, ref := range maps(b["citations"]) {
			j := num(ref, "index", 0) - 1
			if j < 0 || j >= len(labels) || labels[j] == 'N' || r.required[first+j] {
				return nil
			}
			r.required[first+j] = true
		}
		r.marks = append(r.marks, labels...)
	}
	if units == 0 || len(r.marks) != units {
		return nil
	}
	return r
}

// Explicit peer links use global unit numbers so they survive sectioning
// and reordering. A counterpart marked unrelated remains scope_only. It
// never changes the classification, checked count or entitlement to cite.
// Always keep both sides of a difference for the final comparison.
func (idx *evidenceIndex) comparisons(r *ruleEvidence) []M {
	var plans []M
	for _, f := range idx.families {
		same, different := [][]int{}, [][]int{}
		for j, common := range f.shared {
			relevant, direct := false, false
			for _, start := range f.starts {
				m := r.marks[start+j]
				relevant = relevant || m != 'N'
				direct = direct || m == 'C' || m == 'U' || r.required[start+j]
			}
			if !relevant || (common && !direct) {
				continue
			}
			units := make([]int, len(f.starts))
			for k, start := range f.starts {
				r.required[start+j] = true
				units[k] = start + j + 1
			}
			if common {
				same = append(same, units)
			} else {
				different = append(different, units)
			}
		}
		if len(same)+len(different) > 0 {
			plans = append(plans, M{"files": f.refs, "same": same, "different": different})
		}
	}
	return plans
}

// Reference only headers already present verbatim in this same request.
// Never share table identities across files, collapse texts or reuse model
// verdicts. Original unit text, cell offsets, symbols and merges are intact.
func compactHeaders(rows []M) ([]M, bool) {
	return referenceHeaders(rows, "unit", headingPrompt)
}

func referenceHeaders(rows []M, reference, prompt string) ([]M, bool) {
	type heading struct {
		file     int
		id, text string
	}
	first := map[heading]int{}
	var out []M
	saved := 0
	for i, row := range rows {
		t := object(row["table"])
		if t["headers"] == nil || str(t, "id") == "" || flag(row, "table_pending") ||
			!has([]string{"form", "ledger"}, str(t, "kind")) || flag(t, "symbol_pending") {
			continue
		}
		k := heading{num(row, "file", 0), str(t, "id"), pack(t["headers"])}
		if first[k] == 0 {
			first[k] = num(row, reference, 0)
			continue
		}
		if out == nil {
			out = append([]M(nil), rows...)
		}
		copyTable := merge(M{}, t)
		delete(copyTable, "headers")
		copyTable["headers_from"] = first[k]
		out[i] = merge(merge(M{}, row), M{"table": copyTable})
		saved += utf8.RuneCountInString(k.text) - len(pack(first[k])) - 5
	}
	if saved <= utf8.RuneCountInString(prompt) {
		return rows, false
	}
	return out, true
}

// A failed mapping leaves an evidence gap. A contract or file-scope
// anchor alone cannot fill that gap.
func checkTableBasis(p, row, reply, input M) M {
	if !has([]string{"missing", "fail", "pass", "not_applicable"}, str(row, "verdict")) {
		return row
	}
	evidence := maps(input["evidence"])
	refs, _ := citationEntries(reply["citations"])
	pending := false
	for _, ref := range refs {
		i := num(ref, "index", 0) - 1
		if i < 0 || i >= len(evidence) {
			continue
		}
		e := evidence[i]
		if flag(e, "contract") || flag(e, "scope_only") {
			continue
		}
		if !flag(e, "table_pending") {
			return row
		}
		pending = true
	}
	if !pending {
		return row
	}
	out := finding(p, "doubt", "ai", "unresolved_group_evidence", "交付引文均来自尚未核清的表格，依据不足，暂不能下结论。", "请核对原表列义和独立交付凭证，再复核本项。", maps(row["citations"]))
	out["synthesis_review_required"] = true
	out["reason_detail"] = "表格核验未完成。以下为模型原说明，仅供复核。\n" + str(row, "reason_detail")
	return out
}

// Lossless intra-request exact-clause pooling within the same file.
func poolExactClauses(rows []M, eligible func(i int) bool, minRunes int) ([]M, map[string][]string) {
	type clause struct {
		file int
		text string
	}
	pieces := make([][]clause, len(rows))
	counts := map[clause]int{}
	for i, row := range rows {
		if !eligible(i) {
			continue
		}
		text, file, start := str(row, "text"), num(row, "file", 0), 0
		take := func(end int) {
			if end <= start {
				return
			}
			part := clause{file, text[start:end]}
			pieces[i] = append(pieces[i], part)
			if utf8.RuneCountInString(part.text) >= minRunes {
				counts[part]++
			}
			start = end
		}
		for pos, ch := range text {
			if strings.ContainsRune("。；！？\n", ch) {
				take(pos + utf8.RuneLen(ch))
			}
		}
		take(len(text))
	}
	dict, ids := map[string][]string{}, map[clause]int{}
	out := append([]M(nil), rows...)
	for i, parts := range pieces {
		var refs []any
		var plain strings.Builder
		flush := func() {
			if plain.Len() > 0 {
				refs = append(refs, plain.String())
				plain.Reset()
			}
		}
		for _, part := range parts {
			if counts[part] < 2 {
				plain.WriteString(part.text)
				continue
			}
			flush()
			if ids[part] == 0 {
				fkey := strconv.Itoa(part.file)
				dict[fkey] = append(dict[fkey], part.text)
				ids[part] = len(dict[fkey])
			}
			refs = append(refs, ids[part])
		}
		if len(refs) > 0 {
			flush()
			row := merge(M{}, out[i])
			delete(row, "text")
			row["text_parts"] = refs
			out[i] = row
		}
	}
	if len(dict) == 0 {
		return nil, nil
	}
	return out, dict
}

// Reuse exact whole clauses within one delivery after section review.
func (r synthesisRequest) shareClauses() synthesisRequest {
	if r.input["section_findings"] == nil || r.payload["shared_clauses"] != nil {
		return r
	}
	files, orig, rows := maps(r.input["file_inventory"]), maps(r.input["evidence"]), maps(r.payload["evidence"])
	if len(orig) != len(rows) {
		return r
	}
	out, dict := poolExactClauses(rows, func(i int) bool { return textShareable(orig[i], files) && rows[i]["text"] != nil }, 64)
	if len(dict) == 0 {
		return r
	}
	r.prompt += clausePrompt
	r.payload = merge(merge(M{}, r.payload), M{"shared_clauses": dict, "evidence": out})
	return r
}
