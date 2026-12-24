package main

import (
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"
)

// A short lead, a sparse table and a checkbox in a later group. The physical
// grid survives a mapping failure and must not acquire inferred column names.
func groupPlanningTable(t *testing.T, mapping string) evidenceSet {
	t.Helper()
	rows := [][]string{{"记录🗂", "", "是否闭环"}}
	for i := 1; i <= 39; i++ {
		rows = append(rows, []string{fmt.Sprintf("巡检项%d", i), "", "无"})
	}
	rows[20][2] = "☑"
	table := sampleGrid(t, rows...)
	table.file["name"], table.file["parse_status"] = "记录.docx", "parsed"
	table.file["checkbox_review"] = M{"version": 1, "checked": 1}
	if mapping != "" {
		h := 1
		if mapping == "uncertain" {
			h = 3 // actual data row, not a verified header
		}
		table.annotate(tableMapping{Kind: mapping, Headers: []int{h}}, nil)
	}
	title := "十一月巡检"
	set := evidenceSet{files: []M{table.file}, passages: []passage{{file: table.file, text: title,
		seg: M{"id": "title", "text": title, "locator_type": "docx_paragraph"}}}}
	for _, r := range table.rows {
		p := r.src
		p.seg["locator_type"], p.seg["locator_label"] = "docx_paragraph", fmt.Sprintf("表第 %d 行", r.n)
		if r.n == 21 {
			meta := object(p.seg["locator_meta"])
			meta["checkboxes"] = []M{{"offset": r.cells[1].start, "state": "checked", "side": "column", "row": r.n, "label": "是否闭环"}}
		}
		set.passages = append(set.passages, p)
	}
	for i, p := range set.passages {
		set.reviewFacts = append(set.reviewFacts, reviewFact{original: p, offset: i})
	}
	return set
}

func TestGroupPlanningSelectionsOnlyInReading(t *testing.T) {
	set := groupPlanningTable(t, "ledger")
	model := groupReadingModel()
	f := planReading(set, model)
	fitGroupReading(f, nil, model)
	checked := 0
	for _, b := range f[0].batches {
		for _, row := range maps(b.input["units"]) {
			checked += num(row, "checkbox_count", 0)
		}
	}
	if checked != 1 {
		t.Fatal("reading count lost")
	}
	prompt, windows, total := verificationPlan(M{"review_version": 3}, set, model)
	if total == 0 || !strings.Contains(prompt, selectionInstructions) || strings.Contains(prompt, selectionReceipt) {
		t.Fatal("wrong group prompt")
	}
	seen := 0
	for _, w := range windows {
		for _, row := range maps(w.input["units"]) {
			if _, ok := row["checkbox_count"]; ok {
				t.Fatal("reading receipt leaked into group protocol")
			}
			if strings.Contains(str(row, "text"), "☑") {
				cols := maps(row["selection_columns"])
				if len(cols) != 1 || str(cols[0], "column") != "是否闭环" || num(cols[0], "row", 0) != 21 ||
					num(cols[0], "offset", -1) != utf8.RuneCountInString(str(row, "text"))-1 {
					t.Fatal("column or original Unicode selection offset lost")
				}
				seen++
			}
		}
	}
	if seen != 1 {
		t.Fatal("selection duplicated or dropped")
	}
}

func TestGroupPlanningSplitTableContext(t *testing.T) {
	for _, kind := range []string{"", "uncertain", "ledger"} {
		t.Run("mapping_"+kind, func(t *testing.T) {
			set := groupPlanningTable(t, kind)
			model := groupReadingModel()
			before := pack(set.passages[1].seg)
			files := planReading(set, model)
			fitGroupReading(files, nil, model)
			if len(files[0].batches) < 2 {
				t.Fatal("expected a split table")
			}
			for _, b := range files[0].batches {
				if !strings.Contains(b.prompt(), tableInstructions) || !strings.Contains(pack(b.input), "十一月巡检") ||
					!strings.Contains(pack(b.input), "是否闭环") || utf8.RuneCountInString(pack(b.input)) > synthesisBudget(model, b.prompt())/2 {
					t.Fatal("missing title, column context or excessive reading batch")
				}
			}
			prompt, windows, n := verificationPlan(M{"review_version": 3, "table_state": "pending"}, set, model)
			if n < 4 || !strings.Contains(prompt, tableInstructions) {
				t.Fatal("physical table instructions missing")
			}
			count := 0
			for _, w := range windows {
				units := maps(w.input["units"])
				for _, g := range maps(w.input["groups"]) {
					start := num(g, "first", 0) - 1
					if readingTableID(w.sources[start]) == "" {
						continue
					}
					count++
					if !strings.Contains(str(g, "context"), "十一月巡检") {
						t.Fatal("split table lost its original lead")
					}
					if kind == "ledger" {
						if !strings.Contains(pack(g["headers"]), "R1C3=是否闭环") {
							t.Fatal("mapped headers lost")
						}
					} else if g["headers"] != nil || !strings.Contains(str(g, "context"), "待核") ||
						!strings.Contains(str(g, "context"), "记录🗂") || !strings.Contains(str(g, "context"), "是否闭环") {
						t.Fatal("unmapped columns lost or promoted to confirmed headers")
					}
					for _, row := range units[start:num(g, "last", 0)] {
						ct := object(row["table"])
						if ct["headers"] != nil || str(ct, "id") != "sheet:X" || !strings.Contains(pack(ct["cells"]), "[3,") {
							t.Fatal("wrong or missing sparse physical coordinates")
						}
						if kind == "uncertain" && !strings.Contains(pack(ct["unverified_headers"]), "R3C1=巡检项2") {
							t.Fatal("candidate header discarded instead of distinguished from verified columns")
						}
					}
				}
			}
			if count < 4 || pack(set.passages[1].seg) != before {
				t.Fatal("context not tested or snapshot modified")
			}
		})
	}
}

func TestGroupPlanningManualSelectionKeepsIndividualReview(t *testing.T) {
	set := groupPlanningTable(t, "ledger")
	object(set.files[0]["checkbox_review"])["pending_items"] = 1
	object(set.passages[21].seg["locator_meta"])["checkbox_pending"] = true
	prompt, windows, n := verificationPlan(M{"review_version": 3}, set, groupReadingModel())
	if n != 0 || !strings.Contains(prompt, pendingSelectionInstructions) {
		t.Fatal("pending option bypassed individual review")
	}
	seen := 0
	for _, w := range windows {
		for _, row := range maps(w.input["units"]) {
			if flag(row, "checkbox_pending") && len(maps(row["selection_columns"])) == 1 && row["table"] != nil && row["checkbox_count"] == nil {
				seen++
			}
		}
	}
	if seen != 1 {
		t.Fatal("individual review lost pending checkbox or column context")
	}
}

func TestGroupPlanningBudget(t *testing.T) {
	for _, tc := range []struct{ window, output, capacity int }{{65536, 32768, 32}, {16000, 4096, 21}, {8192, 4096, 21}} {
		model := M{"context_window": tc.window, "max_tokens": tc.output}
		files := planReading(groupedRows(80, "docx_paragraph"), model)
		fitGroupReading(files, nil, model)
		if len(files[0].batches[0].units) != tc.capacity {
			t.Fatalf("window=%d output=%d, got %d first rows", tc.window, tc.output, len(files[0].batches[0].units))
		}
		next := 0
		for _, b := range files[0].batches {
			if next != b.first || len(b.units)*190+64 > tc.output || utf8.RuneCountInString(pack(b.input)) > synthesisBudget(model, b.prompt())/2 {
				t.Fatal("batch exceeded budget or coverage gap")
			}
			next += len(b.units)
		}
		if next != 80 {
			t.Fatal("lost rows")
		}
	}
}

func TestGroupPlanningWindowNumbersAndRuleBudget(t *testing.T) {
	set := groupPlanningTable(t, "")
	model := M{"context_window": 8192, "max_tokens": 4096}
	point := M{"id": "p", "standard": strings.Repeat("核", 1450)}
	body := M{"review_version": 3, "points": []M{point}}
	prompt, windows, groups := verificationPlan(body, set, model)
	if groups == 0 || len(windows) < 2 {
		t.Fatal("a long rule that fits smaller windows forced a global fallback")
	}
	at, offset := 0, 0
	for _, w := range windows {
		full := merge(M{"batch_id": strings.Repeat("x", 24), "points": []M{strictInputPoint(point)}}, w.input)
		if utf8.RuneCountInString(pack(full)) > synthesisBudget(model, prompt) || w.first != at || w.groupOffset != offset {
			t.Fatal("window boundary or rule allowance incorrect")
		}
		units := maps(w.input["units"])
		first := 0
		for i, g := range maps(w.input["groups"]) {
			end := num(g, "last", 0)
			if num(g, "group", 0) != i+1 || num(g, "first", 0) != first+1 || end != w.groups[i].end {
				t.Fatal("local group indices disagree")
			}
			for j := first; j < end; j++ {
				if num(units[j], "group", 0) != i+1 || num(units[j], "index", 0) != j+1 || str(units[j], "text") != set.passages[at].text {
					t.Fatal("unit assigned to the wrong group, lost or reordered")
				}
				at++
			}
			offset++
			first = end
		}
	}
	if at != len(set.passages) || offset != groups {
		t.Fatal("coverage gap")
	}
}

func TestGroupPlanningInvalidGridAndTitleBoundaries(t *testing.T) {
	set := groupPlanningTable(t, "")
	meta := object(set.passages[1].seg["locator_meta"])
	maps(object(meta["table"])["cells"])[0]["end"] = 9000
	// A previous file or a different slide cannot supply a table title.
	for _, prev := range []passage{
		{seg: M{}, file: M{"id": "other"}, text: "别的文件"},
		{seg: M{}, file: set.files[0], contract: true, text: "合同标题"},
		{seg: M{"locator_meta": M{"slide": 2}}, file: set.files[0], text: "前一张幻灯片"},
	} {
		set.reviewFacts[0].original = prev
		for _, w := range groupWindows(set, groupReadingModel(), groupPrompt) {
			for _, group := range maps(w.input["groups"]) {
				if readingTableID(w.sources[num(group, "first", 0)-1]) == "" {
					continue
				}
				lead := str(group, "context")
				if group["headers"] != nil || strings.Contains(lead, prev.text) || !strings.Contains(lead, "待核") || !strings.Contains(lead, set.passages[1].text) {
					t.Fatal("fabricated title, discarded opening or trusted invalid coordinates")
				}
			}
		}
	}
}

func TestGroupPlanningSmallBudgetKeepsWholeTable(t *testing.T) {
	set := groupedRows(18, "docx_paragraph")
	for i := 6; i < 12; i++ {
		set.passages[i].seg["_table_context"] = M{"id": "word:3", "row": i - 5, "headers": []string{"R1C1=项目"}}
	}
	files := planReading(set, baseModel())
	fitGroupReading(files, nil, baseModel())
	b := files[0].batches
	if len(b) != 3 || b[1].first > 6 || b[1].first+len(b[1].units) < 12 {
		t.Fatal("small table split by a fixed small-output cutoff")
	}
	for _, v := range b {
		if len(v.units)*190+64 > 1600 {
			t.Fatal("small model output limit exceeded")
		}
	}
}
