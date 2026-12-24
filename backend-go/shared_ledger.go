package main

import (
	"bytes"
	"encoding/json"
	"strconv"
	"strings"
	"unicode/utf8"
)

const sharedLedgerPrompt = " evidence 每行前两项是唯一引用号 index 和逐字原文，index=unit，全部 group_context=true，start 默认0。source_ranges 每项[首index,末index,file,batch,表ref]含两端，按 file_inventory.ref 查 contract，表ref=0 是普通行。普通行后接 position 和可选原片属性。表行后接[物理行号,cells,可选表行属性,可选原片属性]各项。同文件 table_defs 按 ref 给出表头和类型，position 默认按 position_affixes 两串中间插入行号，原片属性优先。cells 若为三元组列表，每格[列,起,止]按原段字符左闭右开。若为整数n或列号列表，严格按原文分隔串“ | ”划格，依次对应1至n列或所列物理列，分隔串不计入格内。表行属性为数字时取本表 row_attrs 第几项（从1起）。逐行核实合并范围、计分、勾选和待核标记。判通过或不适用须逐一引用并解释所有 conflict 和 uncertain。"

func internTableDef(defs *[]M, refs map[string]int, file int, grid M) (int, M, bool, bool) {
	def := pick(grid, "id", "kind", "headers")
	def["file"] = file
	raw, err := json.Marshal(def)
	if err != nil {
		return 0, nil, false, false
	}
	key := string(raw)
	if ref := refs[key]; ref != 0 {
		return ref, (*defs)[ref-1], false, true
	}
	ref := len(*defs) + 1
	def["ref"] = ref
	refs[key] = ref
	*defs = append(*defs, def)
	return ref, def, true, true
}

func tableRowDetails(grid M) M {
	detail := M{}
	for k, v := range grid {
		switch k {
		case "id", "kind", "headers", "row", "cells":
		default:
			detail[k] = v
		}
	}
	return detail
}

// The caller selects this wire format only for a new, complete reading.
// Integrity checks and citations always operate on r.input. In particular a
// repeating template or literal never removes a copy of a source passage.
func (r synthesisRequest) sharedLedger() (synthesisRequest, bool) {
	files, rows := maps(r.input["file_inventory"]), maps(r.input["evidence"])
	// maps skips malformed JSON elements. Never renumber the remaining rows.
	for k, count := range map[string]int{"file_inventory": len(files), "evidence": len(rows)} {
		if raw, ok := r.input[k].([]any); count == 0 || ok && len(raw) != count {
			return r, false
		}
	}
	for _, key := range []string{"table_defs", "source_ranges"} {
		if _, exists := r.input[key]; exists {
			return r, false
		}
	}
	for i, f := range files {
		if _, ok := f["contract"].(bool); !ok || num(f, "ref", 0) != i+1 {
			return r, false
		}
	}
	wire := make([][]any, len(rows))
	var ranges [][5]int
	var defs []M
	refs := map[string]int{}
	type attributeKey struct {
		ref int
		raw string
	}
	// A positive value identifies the first literal row. A negative value
	// gives the 1-based entry assigned when it actually recurs in this table.
	attrs := map[attributeKey]int{}
	endRow, extent := 0, 0
	for i, row := range rows {
		n := i + 1
		file, ok := validEvidenceFileRef(row, files, true)
		batch, start := num(row, "batch", 0), num(row, "start", -1)
		text, pos := str(row, "text"), str(row, "position")
		if !ok || num(row, "index", 0) != n || num(row, "unit", 0) != n || !flag(row, "group_context") ||
			batch <= 0 || batch > len(rows) || start < 0 || start > 1<<53-1-len(text) ||
			text == "" || pos == "" || !utf8.ValidString(text) || !utf8.ValidString(pos) {
			return r, false
		}
		extra := M{}
		for k, value := range row {
			switch k {
			case "index", "unit", "text", "group_context", "batch", "file", "position", "contract", "table":
			case "start":
				if start != 0 {
					extra[k] = value
				}
			case "at", "grid", "loc", "text_parts", "text_prefix":
				return r, false
			default:
				extra[k] = value
			}
		}
		ref := 0
		if raw, table := row["table"]; table {
			g := object(raw)
			physical := num(g, "row", 0)
			if str(g, "id") == "" || physical <= 0 || physical > 1048576 || g["headers_from"] != nil ||
				!sharedLedgerSpans(g, physical) {
				return r, false
			}
			// A split row still uses absolute coordinates in the entire segment.
			// Do not bound its last cell against the first excerpt alone.
			if n > endRow {
				endRow, extent = n, start+utf8.RuneCountInString(text)
				for endRow < len(rows) {
					next := rows[endRow]
					other := object(next["table"])
					if num(next, "file", 0) != file || str(other, "id") != str(g, "id") || num(other, "row", 0) != physical {
						break
					}
					at, part := num(next, "start", -1), str(next, "text")
					if at < extent || at > 1<<53-1-len(part) {
						return r, false
					}
					extent = at + utf8.RuneCountInString(part)
					endRow++
				}
			}
			cells, valid := sharedLedgerCells(g["cells"], text, start, extent)
			if !valid {
				return r, false
			}
			var def M
			var created bool
			ref, def, created, ok = internTableDef(&defs, refs, file, g)
			if !ok {
				return r, false
			}
			number := strconv.Itoa(physical)
			if created {
				if at := strings.LastIndex(pos, number); at >= 0 {
					def["position_affixes"] = []string{pos[:at], pos[at+len(number):]}
				}
			}
			if affixes := stringsOf(def["position_affixes"]); len(affixes) != 2 || affixes[0]+number+affixes[1] != pos {
				extra["position"] = pos
			}
			detail := tableRowDetails(g)
			wire[i] = []any{n, text, physical, cells}
			if len(detail) > 0 {
				raw, err := json.Marshal(detail)
				if err != nil {
					return r, false
				}
				key := attributeKey{ref, string(raw)}
				previous := attrs[key]
				if previous == 0 {
					attrs[key] = n
					wire[i] = append(wire[i], detail)
				} else {
					if previous > 0 {
						dictionary := append(maps(def["row_attrs"]), detail)
						def["row_attrs"] = dictionary
						wire[previous-1][4] = len(dictionary)
						previous = -len(dictionary)
						attrs[key] = previous
					}
					wire[i] = append(wire[i], -previous)
				}
			} else if len(extra) > 0 {
				wire[i] = append(wire[i], nil)
			}
		} else {
			wire[i] = []any{n, text, pos}
		}
		if len(extra) > 0 {
			wire[i] = append(wire[i], extra)
		}
		last := len(ranges) - 1
		if last < 0 || ranges[last][2] != file || ranges[last][3] != batch || ranges[last][4] != ref {
			ranges = append(ranges, [5]int{n, n, file, batch, ref})
		} else {
			ranges[last][1] = n
		}
	}
	body := merge(M{}, r.input)
	body["evidence"], body["source_ranges"] = wire, ranges
	if len(defs) > 0 {
		body["table_defs"] = defs
	}
	return synthesisRequest{r.prompt + sharedLedgerPrompt, r.input, body}, true
}

// Only shorten cell geometry if the literal separator yields exactly the
// same Unicode offsets for every physical anchor, including sparse columns.
func sharedLedgerCells(raw any, text string, start, extent int) (any, bool) {
	cells, ok := raw.([][3]int)
	if !ok {
		encoded, err := json.Marshal(raw)
		var list [][]int
		// Unmarshalling null into an int silently leaves zero. Only accept
		// numeric triples with a byte-for-byte canonical representation.
		if err != nil || json.Unmarshal(encoded, &list) != nil || !bytes.Equal(encoded, []byte(pack(list))) {
			return nil, false
		}
		cells = make([][3]int, len(list))
		for i, c := range list {
			if len(c) != 3 {
				return nil, false
			}
			cells[i] = [3]int(c)
		}
	}
	if len(cells) == 0 {
		return nil, false
	}
	literal, dense := start == 0 && utf8.RuneCountInString(text) == extent, true
	column, offset, consumed := 0, 0, 0
	for i, c := range cells {
		if c[0] <= column || c[0] > 16384 || c[1] < offset || c[2] < c[1] || c[2] > extent {
			return nil, false
		}
		column, offset = c[0], c[2]
		dense = dense && column == i+1
		if literal {
			part, rest, more := strings.Cut(text, " | ")
			literal = more == (i+1 < len(cells)) && c[1] == consumed && c[2] == consumed+utf8.RuneCountInString(part)
			text, consumed = rest, c[2]+3
		}
	}
	if !literal {
		return raw, true
	}
	if dense {
		return len(cells), true
	}
	cols := make([]int, len(cells))
	for i, c := range cells {
		cols[i] = c[0]
	}
	return cols, true
}

func sharedLedgerSpans(g M, row int) bool {
	v, exists := g["through"]
	if !exists {
		return true
	}
	spans := object(v)
	if spans == nil {
		return false
	}
	for anchor, raw := range spans {
		a, b, ok := strings.Cut(strings.TrimPrefix(anchor, "R"), "C")
		top, e1 := strconv.Atoi(a)
		left, e2 := strconv.Atoi(b)
		if !ok || e1 != nil || e2 != nil || top < 1 || top > row || left < 1 || anchor != "R"+strconv.Itoa(top)+"C"+strconv.Itoa(left) {
			return false
		}
		end, typed := raw.([]int)
		if !typed {
			b, err := json.Marshal(raw)
			if err != nil || json.Unmarshal(b, &end) != nil {
				return false
			}
		}
		if len(end) != 2 || end[0] < row || end[0] > 1048576 || end[1] < left || end[1] > 16384 {
			return false
		}
	}
	return true
}
