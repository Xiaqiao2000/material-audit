package main

import (
	"fmt"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"
)

// This reads only the transmitted JSON, never the encoder's rows, helper
// functions, or input. Expand each cell independently in Unicode offsets.
func decodeSharedLedger(t *testing.T, payload M) []M {
	t.Helper()
	data := unpack(pack(payload))
	files, defs := maps(data["file_inventory"]), maps(data["table_defs"])
	rows := data["evidence"].([]any)
	out := make([]M, 0, len(rows))
	for _, raw := range data["source_ranges"].([]any) {
		loc := raw.([]any)
		if len(loc) != 5 {
			t.Fatal("wrong range width")
		}
		c := make([]int, len(loc))
		for j, num := range loc {
			c[j] = int(num.(float64))
		}
		begin, end, file, batch, ref := c[0], c[1], c[2], c[3], c[4]
		if begin != len(out)+1 || end < begin || end > len(rows) || batch < 1 || num(files[file-1], "ref", 0) != file {
			t.Fatal("missing, repeated or foreign range")
		}
		for i := begin; i <= end; i++ {
			item := rows[i-1].([]any)
			if item[0].(float64) != float64(i) {
				t.Fatal("displaced index")
			}
			text := item[1].(string)
			r := M{"index": i, "unit": i, "file": file, "batch": batch, "contract": files[file-1]["contract"], "group_context": true, "start": 0, "text": text}
			if ref == 0 {
				r["position"] = item[2].(string)
				if len(item) == 4 {
					merge(r, item[3].(M))
				} else if len(item) != 3 {
					t.Fatal("wrong plain row length")
				}
			} else {
				def := defs[ref-1]
				if num(def, "ref", 0) != ref || num(def, "file", 0) != file || len(item) < 4 || len(item) > 6 {
					t.Fatal("wrong table binding")
				}
				grid := pick(def, "id", "kind", "headers")
				grid["row"] = item[2]
				if a, ok := def["position_affixes"].([]any); ok {
					r["position"] = a[0].(string) + strconv.Itoa(int(item[2].(float64))) + a[1].(string)
				}
				var cols []int
				switch coding := item[3].(type) {
				case float64:
					for j := 1; j <= int(coding); j++ {
						cols = append(cols, j)
					}
				case []any:
					if _, literal := coding[0].([]any); literal {
						grid["cells"] = coding
					} else {
						for _, col := range coding {
							cols = append(cols, int(col.(float64)))
						}
					}
				}
				if len(cols) > 0 {
					parts := strings.Split(text, " | ")
					if len(parts) != len(cols) {
						t.Fatal("ambiguous cell boundaries")
					}
					pos := 0
					var cells [][]int
					for j, part := range parts {
						end := pos + len([]rune(part))
						cells = append(cells, []int{cols[j], pos, end})
						pos = end + 3
					}
					grid["cells"] = cells
				}
				if len(item) > 4 && item[4] != nil {
					if index, ok := item[4].(float64); ok {
						merge(grid, maps(def["row_attrs"])[int(index)-1])
					} else {
						merge(grid, item[4].(M))
					}
				}
				if len(item) == 6 {
					merge(r, item[5].(M))
				}
				r["table"] = grid
			}
			out = append(out, r)
		}
	}
	if len(out) != len(rows) {
		t.Fatal("missing final range")
	}
	return out
}

func checkSharedLedger(t *testing.T, data M) synthesisRequest {
	t.Helper()
	before := pack(data)
	base := synthesisRequest{"逐条核对原文与对照组。", data, M{"stale": true}}
	wire, ok := base.sharedLedger()
	if !ok || !strings.HasPrefix(wire.prompt, base.prompt) || pack(wire.input) != before || pack(data) != before || flag(wire.payload, "stale") {
		t.Fatal("canonical input changed or rejected")
	}
	decoded := decodeSharedLedger(t, wire.payload)
	rows := maps(data["evidence"])
	if len(rows) != len(decoded) {
		t.Fatal("lost evidence")
	}
	for i, row := range rows {
		if pack(row) != pack(decoded[i]) {
			t.Fatalf("row %d did not round-trip", i+1)
		}
	}
	original := merge(M{}, wire.payload)
	delete(original, "source_ranges")
	delete(original, "table_defs")
	original["evidence"] = decoded
	if pack(original) != before {
		t.Fatal("lost unrelated top-level fields")
	}
	if again, ok := base.sharedLedger(); !ok || pack(again.payload) != pack(wire.payload) {
		t.Fatal("nondeterministic wire")
	}
	return wire
}

func sharedLedgerFixture(n int) M {
	files := []M{{"ref": 1, "contract": false}, {"ref": 2, "contract": false}, {"ref": 3, "contract": false}, {"ref": 4, "contract": true}}
	var rows []M
	for i := 1; i <= n; i++ {
		file := min(4, 1+(i-1)/96)
		r := M{"index": i, "unit": i, "batch": 1 + (i-1)/40, "group_context": true, "file": file, "contract": file == 4, "start": 0}
		line := 1 + (i-1)%24
		block := 1 + (i-1)%96/24
		if file == 4 || line == 24 {
			r["text"] = strings.Repeat("约定数量与服务要求以双方确认记录为准。", 14)
			r["position"] = fmt.Sprintf("第 %d 页", 1+(i-1)/3)
			r["start"] = ((i - 1) % 3) * utf8.RuneCountInString(str(r, "text"))
		} else {
			parts := []string{fmt.Sprintf("第%d项", line), "设备甲", strings.Repeat("核对设备和检查结果，", 10), "☐未答", "5.00%"}
			var cells [][3]int
			pos := 0
			for j, part := range parts {
				end := pos + utf8.RuneCountInString(part)
				cells = append(cells, [3]int{j + 1, pos, end})
				pos = end + 3
			}
			r["position"] = fmt.Sprintf("表块 %d 第 %d 行", block, line)
			r["text"] = strings.Join(parts, " | ")
			g := M{"id": fmt.Sprintf("word:%d", block), "kind": "checklist", "headers": []string{"R1C2=对象", "R1C3=检查内容", "R1C4=结果", "R1C5=权重"}, "row": line, "cells": cells, "percent_columns": []int{5}}
			if line%5 == 0 {
				g["scores"] = []M{{"actual": "1.00", "cap": "2.50", "column": 5}}
			}
			if line%7 == 0 {
				r["selection_columns"] = []M{{"row": line, "column": "结果", "offset": cells[3][1]}}
			}
			if line%11 == 0 {
				r["checkbox_pending"] = true
				g["symbol_pending"] = true
			}
			r["table"] = g
		}
		rows = append(rows, r)
	}
	return M{"evidence": rows, "file_inventory": files, "task": "shared", "comparisons": []M{{"files": []int{1, 2}, "same": [][]int{{1, 97}}, "different": [][]int{{2, 98}}}}, "other": M{"enabled": false, "empty": []int{}, "nil": nil}}
}

func TestSharedLedgerFullTextAndSize(t *testing.T) {
	data := sharedLedgerFixture(356)
	wire := checkSharedLedger(t, data)
	checkSharedLedger(t, unpack(pack(data)))
	old := synthesisRequest{"逐条核对原文与对照组。", data, data}.ledger()
	chars := func(req synthesisRequest) int {
		return utf8.RuneCountInString(req.prompt) + utf8.RuneCountInString(pack(req.payload))
	}
	total := 0
	for _, r := range maps(data["evidence"]) {
		total += utf8.RuneCountInString(str(r, "text"))
	}
	prev, next := chars(old), chars(wire)
	t.Logf("356 units, %d original runes: ledger %d, shared %d incl prompts, %.2f%% saved", total, prev, next, 100*float64(prev-next)/float64(prev))
	if len(maps(wire.payload["table_defs"])) != 12 || next*100 > prev*85 {
		t.Fatal("unexpected table sharing or size")
	}
}

func TestSharedLedgerCoordinates(t *testing.T) {
	data := sharedLedgerFixture(6)
	rows := maps(data["evidence"])
	row := func(i, number, start int, text string, cells [][3]int, extra M) {
		g := merge(M{"id": "表 👁", "kind": "form", "row": number, "headers": []string{"R1C1=逐项复核"}, "cells": cells}, extra)
		merge(rows[i-1], M{"position": fmt.Sprintf("甲 第 %d 行", number), "start": start, "text": text, "table": g})
	}
	row(1, 1, 0, "甲🙂 | 嵌 | 套", [][3]int{{1, 0, 2}, {4, 5, 10}}, M{"through": M{"R1C1": []int{3, 2}}})
	row(2, 2, 0, "☐ | ", [][3]int{{3, 0, 1}, {5, 4, 7}}, M{"through": M{"R1C1": []int{3, 2}}, "merged": []string{"R1C1=甲🙂"}})
	row(3, 2, 4, "甲乙√", [][3]int{{3, 0, 1}, {5, 4, 7}}, M{"through": M{"R1C1": []int{3, 2}}, "merged": []string{"R1C1=甲🙂"}})
	rows[2]["position"] = "换页 第 2 页"
	rows[2]["batch"] = 2
	row(4, 3, 0, "√表示发生 | ☐待选", [][3]int{{3, 0, 5}, {6, 8, 11}}, M{"symbols": []M{{"column": 3, "symbol": "√"}}, "legend_examples": []M{{"offset": 0, "symbol": "√"}}, "legend_note": "图例不计作勾选", "through": M{"R1C1": []int{3, 2}}})
	row(5, 4, 0, "第1列 ☑甲 | 第3列 □乙", [][3]int{{1, 4, 6}, {3, 13, 15}}, M{"headers": []string{"新表头"}, "through": M{"R4C1": []int{4, 2}}})
	merge(rows[4], M{"conflict": true, "uncertain": true, "scope_only": false, "selection_columns": []M{{"offset": 4, "column": "甲"}}, "table_pending": true})
	delete(rows[5], "table")
	merge(rows[5], M{"file": 4, "contract": true, "start": 47, "position": "第 8 页", "text": " \n输入 \"<>& 😀\u0000\t\u2028\u2029\r\n  ", "scope_only": true, "other": nil})
	wire := checkSharedLedger(t, data)
	checkSharedLedger(t, unpack(pack(data)))
	items := wire.payload["evidence"].([][]any)
	if pack(items[0][3]) != "[[1,0,2],[4,5,10]]" || pack(items[3][3]) != "[3,6]" || pack(items[4][3]) != "[[1,4,6],[3,13,15]]" {
		t.Fatal("bad delimiter or column encoding")
	}
}

func TestSharedLedgerRejectsInvalid(t *testing.T) {
	for _, tc := range []struct {
		name, scope, key string
		bad              any
	}{
		{"no inventory", "input", "file_inventory", nil}, {"empty rows", "input", "evidence", []M{}},
		{"invalid row omitted by maps", "input", "evidence", []any{maps(sharedLedgerFixture(1)["evidence"])[0], nil}},
		{"invalid file omitted by maps", "input", "file_inventory", []any{M{"ref": 1, "contract": false}, 42}},
		{"range collision", "input", "source_ranges", nil}, {"table collision", "input", "table_defs", []M{}},
		{"wrong reference", "file", "ref", 3}, {"missing file role", "file", "contract", nil},
		{"missing role", "row", "contract", nil}, {"wrong role", "row", "contract", true},
		{"not a group", "row", "group_context", false}, {"unknown group value", "row", "group_context", "true"},
		{"repeated index", "row", "index", 1}, {"noncontiguous unit", "row", "unit", 4}, {"fractional batch", "row", "batch", 1.2},
		{"zero batch", "row", "batch", 0}, {"oversized batch", "row", "batch", 4}, {"wrong file", "row", "file", 5},
		{"negative offset", "row", "start", -1}, {"unsafe offset", "row", "start", int64(1 << 53)}, {"unset position", "row", "position", nil},
		{"not text", "row", "text", 32}, {"invalid UTF-8", "row", "text", string([]byte{0xff})}, {"prior packing", "row", "text_parts", []int{1}},
		{"missing table ID", "grid", "id", ""}, {"negative row", "grid", "row", -1}, {"large row", "grid", "row", 1048577},
		{"empty cells", "grid", "cells", [][3]int{}}, {"large column", "grid", "cells", [][3]int{{16385, 0, 1}}},
		{"crossed cells", "grid", "cells", [][3]int{{1, 0, 4}, {2, 3, 5}}}, {"same physical column", "grid", "cells", [][3]int{{2, 0, 3}, {2, 3, 5}}},
		{"negative origin", "grid", "cells", [][3]int{{1, -1, 3}}}, {"beyond text", "grid", "cells", [][3]int{{1, 0, 300}}},
		{"wrong dimensions", "grid", "cells", [][]int{{1, 0, 3, 4}}}, {"null offset", "grid", "cells", []any{[]any{1, nil, 3}}},
		{"inverted merge", "grid", "through", M{"R2C3": []int{3, 2}}}, {"foreign merge", "grid", "through", M{"R3C1": []int{6, 2}}},
		{"malformed merge", "grid", "through", M{"2C1": []int{6, 2}}}, {"merge bounds", "grid", "through", M{"R2C3": []int{4, 18000}}},
		{"dangling headers", "grid", "headers_from", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := sharedLedgerFixture(3)
			row := maps(input["evidence"])[1]
			target := map[string]M{"input": input, "row": row, "file": maps(input["file_inventory"])[0], "grid": object(row["table"])}[tc.scope]
			target[tc.key] = tc.bad
			old := pack(input)
			s := synthesisRequest{"完整原文", input, M{"original": true}}
			if out, ok := s.sharedLedger(); ok || out.prompt != s.prompt || pack(out.input) != old || pack(input) != old || pack(out.payload) != pack(s.payload) {
				t.Fatal("invalid request was transformed")
			}
		})
	}
}

func TestSharedLedgerPlainAndAttributeIsolation(t *testing.T) {
	data := sharedLedgerFixture(4)
	rows := maps(data["evidence"])
	for i, row := range rows {
		delete(row, "table")
		row["text"] = "同样的原文，必须各有一份"
		row["file"] = i + 1
		row["contract"] = i == 3
		row["position"] = "第 010 页"
		row["start"] = 4
	}
	wire := checkSharedLedger(t, data)
	if wire.payload["table_defs"] != nil || len(wire.payload["source_ranges"].([][5]int)) != 4 {
		t.Fatal("lost file boundary")
	}
	wire.payload["review_id"] = "computed at send time"
	if data["review_id"] != nil {
		t.Fatal("payload aliases input")
	}
}

func TestSharedLedgerConcurrent(t *testing.T) {
	input := sharedLedgerFixture(32)
	input["group_ranges"] = [][3]int{{1, 1, 10}, {2, 11, 20}, {3, 21, 32}}
	input["batch_ranges"] = [][3]int{{1, 1, 3}}
	input["fact_index"] = M{"date": []int{2, 17, 32}}
	rows := maps(input["evidence"])
	delete(object(rows[0]["table"]), "percent_columns")
	delete(object(rows[1]["table"]), "percent_columns")
	rows[1]["checkbox_pending"] = true
	rows[2]["position"] = "另一页"
	rows[3]["position"] = "另页，需核原件"
	for i := 0; i < 6; i++ {
		t.Run(strconv.Itoa(i), func(t *testing.T) {
			t.Parallel()
			wire := checkSharedLedger(t, input)
			items := wire.payload["evidence"].([][]any)
			if len(items[0]) != 4 || len(items[1]) != 6 || items[1][4] != nil || !flag(object(items[1][5]), "checkbox_pending") {
				t.Fatal("optional properties displaced the pending checkbox")
			}
		})
	}
}

// A reading unit never carries the omitted tail of its segment. Without
// seg.text, missing spaces and missing words of equal length look identical
// to the ledger. Keep the coordinate check and the normal windowed path.
func TestSharedLedgerTableWhitespaceBoundary(t *testing.T) {
	const width = 800
	first := strings.Repeat("甲", width-utf8.RuneCountInString("编号 | "))
	spaces := "\t　 "
	var blankTail, missingTail string
	for _, tc := range []struct {
		name, tail                               string
		chunks                                   int
		omitLast, replaceFirst, complete, direct bool
	}{
		{name: "trimmed native row", tail: strings.TrimSpace(spaces), chunks: 1, complete: true, direct: true},
		{name: "legacy blank tail", tail: spaces, chunks: 1, complete: true},
		{name: "visible tail", tail: "未完成", chunks: 2, complete: true, direct: true},
		{name: "missing visible tail", tail: "未完成", chunks: 2, omitLast: true},
		{name: "changed visible text", chunks: 1, replaceFirst: true},
		{name: "blank middle slice", tail: strings.Repeat("　", width) + "未完成", chunks: 2, complete: true, direct: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b, set, model := sharedFixture()
			grid := sampleGrid(t, []string{"编号", first + tc.tail})
			grid.annotate(tableMapping{Kind: "ledger"}, nil)
			src := grid.rows[0].src
			src.file, src.layered = set.files[0], true
			merge(src.seg, M{"id": set.passages[0].seg["id"], "locator_label": "表块 1 第 1 行", "locator_type": "docx_paragraph", "parse_source": "native"})
			set.passages[0] = src
			var parts []reviewFact
			reading := planReading(evidenceSet{files: []M{src.file}, passages: []passage{src}}, model)
			for _, batch := range reading[0].batches {
				for _, unit := range batch.units {
					p := unit.source
					parts = append(parts, reviewFact{original: p, source: p, summary: "合成表格片段"})
				}
			}
			if len(parts) != tc.chunks || utf8.RuneCountInString(parts[0].original.text) != width {
				t.Fatalf("unexpected split count %d", len(parts))
			}
			if tc.omitLast {
				parts = parts[:len(parts)-1]
			}
			if tc.replaceFirst {
				parts[0].original.text = strings.Replace(parts[0].original.text, "甲", "乙", 1)
			}
			if _, count, complete := scopeSegment(parts); count != len(parts) || complete != tc.complete {
				t.Fatal("the source check missed a changed or absent nonblank character")
			}
			set.reviewFacts = append(parts, set.reviewFacts[1:]...)
			for i := range set.reviewFacts {
				set.reviewFacts[i].offset = i
			}
			if tc.complete && !tc.direct || tc.omitLast {
				entry := buildEvidenceIndex(set, nil).units[0].payload
				merge(entry, M{"index": 1, "group_context": true, "batch": 1})
				input := M{"file_inventory": []M{{"ref": 1, "contract": false}}, "evidence": []M{entry}}
				if _, ok := (synthesisRequest{input: input}).sharedLedger(); ok {
					t.Fatal("a cell ending beyond the supplied text was accepted")
				}
				if tc.omitLast {
					missingTail = pack(entry)
				} else {
					blankTail = pack(entry)
				}
			}
			p, windows, info := sharedTestPlan(&Server{}, b, set, model)
			if (info != nil) != tc.complete || (p.points["p0"] != nil && p.points["p0"].full != nil) != tc.direct {
				t.Fatalf("complete=%v direct_points=%d", info != nil, num(info, "direct_points", 0))
			}
			if tc.complete && !tc.direct {
				count := 0
				for _, w := range windows {
					for _, src := range w.sources {
						if count >= len(set.reviewFacts) {
							t.Fatal("duplicate source in fallback")
						}
						want := set.reviewFacts[count].original
						if src.start != want.start || src.text != want.text || src.seg["id"] != want.seg["id"] || src.file["id"] != want.file["id"] {
							t.Fatalf("fallback changed source %d", count+1)
						}
						count++
					}
				}
				if num(info, "direct_points", 0) != 0 || len(windows) < 2 || count != len(set.reviewFacts) {
					t.Fatal("fallback did not retain every original reading unit")
				}
			}
		})
	}
	if blankTail == "" || blankTail != missingTail {
		t.Fatal("fixture must present the very same ledger row for both omissions")
	}
}

func TestSharedEvidenceEncoderHelpers(t *testing.T) {
	files := []M{{"ref": 1, "contract": false}, {"ref": 2, "contract": true}, {"ref": 3}}
	if f, ok := validEvidenceFileRef(M{"file": 1, "contract": false}, files, true); !ok || f != 1 {
		t.Fatal("valid strict delivery ref rejected")
	}
	if _, ok := validEvidenceFileRef(M{"file": 1}, files, true); ok {
		t.Fatal("strict mode accepted missing row contract")
	}
	if f, ok := validEvidenceFileRef(M{"file": 1}, files, false); !ok || f != 1 {
		t.Fatal("flag mode rejected implicit false contract")
	}
	if _, ok := validEvidenceFileRef(M{"file": 3, "contract": false}, files, true); ok {
		t.Fatal("strict mode accepted missing file contract")
	}
	if _, ok := validEvidenceFileRef(M{"file": 2, "contract": false}, files, false); ok {
		t.Fatal("mismatched contract role accepted")
	}
	var defs []M
	refs := map[string]int{}
	g1 := M{"id": "T1", "kind": "ledger", "headers": []string{"A", "B"}, "row": 1, "cells": [][3]int{{1, 0, 1}}, "scores": []M{{"actual": "1"}}}
	r1, d1, c1, ok1 := internTableDef(&defs, refs, 1, g1)
	r2, d2, c2, ok2 := internTableDef(&defs, refs, 1, g1)
	r3, _, c3, ok3 := internTableDef(&defs, refs, 2, g1)
	if !ok1 || !ok2 || !ok3 || !c1 || c2 || !c3 || r1 != 1 || r2 != 1 || r3 != 2 || len(defs) != 2 || pack(d1) != pack(d2) {
		t.Fatalf("unexpected internTableDef results: r=(%d,%d,%d) created=(%v,%v,%v) defs=%d", r1, r2, r3, c1, c2, c3, len(defs))
	}
	if det := tableRowDetails(g1); len(det) != 1 || det["scores"] == nil {
		t.Fatalf("unexpected tableRowDetails: %+v", det)
	}
	clause := "甲方与乙方约定巡检标准、设备维保周期、故障响应时限与整改验收闭环条款必须逐项核验。"
	rows := []M{
		{"file": 2, "contract": true, "text": clause + "第1条甲。"},
		{"file": 2, "contract": true, "text": clause + "第2条乙。"},
		{"file": 1, "contract": false, "text": clause + "交付条。"},
	}
	out, dict := poolExactClauses(rows, func(i int) bool { return sectionClauseShareable(rows[i], files) }, sectionSharedClauseMinRunes)
	if len(dict) != 1 || len(dict["2"]) != 1 || out[2]["text"] == nil || out[2]["text_parts"] != nil {
		t.Fatalf("poolExactClauses violated contract-only/file-local pooling: dict=%+v out=%+v", dict, out)
	}
	sc := M{"2": dict["2"]}
	for i := 0; i < 2; i++ {
		got, ok := reconstructSectionSlotText(out[i], sc)
		if !ok || got != str(rows[i], "text") {
			t.Fatalf("row %d reconstruction mismatch: ok=%v", i, ok)
		}
	}
}
