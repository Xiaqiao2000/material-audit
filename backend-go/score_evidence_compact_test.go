package main

import (
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"
)

func compactScoreSample(t testing.TB) (*scoreWork, []passage) {
	t.Helper()
	rubric := sampleGrid(t, []string{"考核指标", "满分", "实得分"}, []string{"巡查", "5", "4"}, []string{"响应", "5", "3"})
	rubric.file["name"] = "合成考核表"
	report := M{}
	if !rubric.tryLocalScore(report) {
		t.Fatal("missing synthetic rubric")
	}
	w := &scoreWork{table: rubric, report: report, items: maps(report["items"])}
	var sources []passage
	for f := 0; f < 3; f++ {
		rows := [][]string{{"项目分组与对象编号", "现场处理记录与执行日期", "责任人及签署情况", "是否在约定工作时段完成并由现场接收人验收", "服务数量及对应记录", "结果说明及异常后的整改情况"}}
		for n := 1; n <= 24; n++ {
			name := ""
			if n == 1 {
				name = "甲组"
			}
			rows = append(rows, []string{name, fmt.Sprintf("第%d天巡查", n), "合成记录人", "☑ 是 ☐ 否", "1", "情况已登记。"})
		}
		table := sampleGrid(t, rows...)
		table.file = M{"name": "合成项目运行服务记录与巡查工作单（第一期）.xlsx", "id": fmt.Sprintf("f%d", f), "parse_version_id": "v1"}
		table.cell(2, 1).lastRow = len(rows)
		table.bind()
		for _, r := range table.rows {
			r.src.contract = f == 2
			r.src.file = table.file
			r.src.seg["locator_label"] = fmt.Sprintf("第 %d 行", r.n)
			if r.n > 1 {
				meta := object(r.src.seg["locator_meta"])
				meta["checkboxes"] = []M{
					{"side": "column", "state": "checked", "offset": r.at(4).start, "row": r.n, "label": "是否完成"},
					{"side": "right", "state": "unchecked", "offset": r.at(4).start + 4, "label": "否"},
				}
			}
		}
		table.annotate(tableMapping{Kind: "ledger", Headers: []int{1}}, nil)
		for _, r := range table.rows {
			sources = append(sources, r.src)
		}
	}
	return w, sources
}

// Count the two serialized chat messages, including prompt, rubric,
// batch id and escaping. No gateway, model or rate estimate is involved.
func scoreWireBytes(jobs []tableJob) int {
	n := 0
	for _, j := range jobs {
		payload := merge(M{"batch_id": strings.Repeat("x", 24)}, j.input)
		prompt := tableReplyPrompt("table_evidence", j, M{"context_window": 100000})
		n += len(pack([]M{{"role": "system", "content": prompt}, {"role": "user", "content": pack(payload)}}))
	}
	return n
}

func scoreSampleRun(sources []passage) tableRun {
	a := tableRun{body: M{"review_version": sharedReviewVersion, "points": []M{{"id": "p", "code": "R-E03"}}}, scoreMode: "evidence"}
	seen := map[tableAddress]bool{}
	for _, p := range sources {
		k := tableAddress{str(p.file, "id"), str(p.file, "parse_version_id"), readingTableID(p)}
		if !seen[k] {
			a.reports = append(a.reports, M{"file_id": k.file, "parse_version_id": k.parse, "id": k.table, "kind": str(tableContext(p), "kind"), "state": "complete"})
			seen[k] = true
		}
	}
	return a
}

// Decode only from the request. Compare the result to the original row
// and independently verify the frozen source of each direct backward link.
func assertScoreEvidenceRows(t testing.TB, j tableJob, sources []passage) {
	t.Helper()
	rows := maps(unpack(pack(j.input))["evidence"])
	if len(rows) != len(sources) || len(j.sources) != len(sources)+len(maps(j.input["items"])) {
		t.Fatal("source count changed")
	}
	for i, raw := range rows {
		row := merge(M{}, raw)
		p := sources[i]
		source := j.sources[len(j.sources)-len(rows)+i]
		if pack(source.file) != pack(p.file) || pack(source.seg) != pack(p.seg) || source.contract != p.contract || source.text != p.text || source.start != p.start {
			t.Fatal("source identity or position changed")
		}
		resolve := func(index int) M {
			if index < 1 || index > i || !strings.HasSuffix(j.prompt, scoreReferencePrompt) {
				t.Fatal("invalid request-local reference")
			}
			origin := sources[index-1]
			if pack(origin.file) != pack(p.file) || origin.contract != p.contract {
				t.Fatal("crossed frozen file, parse or contract boundary")
			}
			return rows[index-1]
		}
		if raw["file_from"] != nil {
			first := resolve(num(raw, "file_from", 0))
			if first["file"] == nil || raw["file"] != nil {
				t.Fatal("ambiguous or chained reference")
			}
			row["file"] = first["file"]
			delete(row, "file_from")
		}
		if grid := object(raw["table"]); grid["headers_from"] != nil {
			first := object(resolve(num(grid, "headers_from", 0))["table"])
			if first["headers"] == nil || grid["headers"] != nil || first["id"] != grid["id"] || first["kind"] != grid["kind"] {
				t.Fatal("crossed a table boundary or lost the complete origin")
			}
			h := merge(M{}, grid)
			h["headers"] = first["headers"]
			delete(h, "headers_from")
			row["table"] = h
		}
		if pack(row) != pack(evidenceRow(p, i+1)) {
			t.Fatalf("evidence row %d changed after reconstruction", i+1)
		}
	}
}

func TestScoreEvidenceWireSize(t *testing.T) {
	for _, room := range []int{2600, 11000, 64000} {
		w, sources := compactScoreSample(t)
		jobs := w.windows(room, w.scoreInput(), sources)
		if len(jobs) == 0 || w.failed {
			t.Fatal("synthetic ledger missing")
		}
		a := scoreSampleRun(sources)
		w.layouts = a.scoreLayouts()
		next := w.windows(room, w.scoreInput(), sources)
		t.Logf("%d rows, %d chars: %d requests, %d bytes -> %d requests, %d bytes", len(sources), room, len(jobs), scoreWireBytes(jobs), len(next), scoreWireBytes(next))
		if len(next) == 0 || w.failed || len(next) > len(jobs) || scoreWireBytes(next) >= scoreWireBytes(jobs) || room == 11000 && len(next) >= len(jobs) {
			t.Fatal("no material improvement")
		}
		at := 0
		for _, j := range next {
			end := at + len(maps(j.input["evidence"]))
			assertScoreEvidenceRows(t, j, sources[at:end])
			if pack(j.input["rubric"]) != pack(w.rubric()) || pack(j.input["items"]) != pack(jobs[0].input["items"]) {
				t.Fatal("scoring criteria changed")
			}
			at = end
			extra := strings.TrimPrefix(j.prompt, scorePrompt+tableInstructions+selectionInstructions)
			if used := utf8.RuneCountInString(pack(j.input["evidence"])+extra) - 1; used > room {
				t.Fatal("oversized payload")
			}
		}
		if at != len(sources) {
			t.Fatal("not all evidence reached review")
		}
	}
}

func TestScoreEvidenceLinksIsolation(t *testing.T) {
	w, sources := compactScoreSample(t)
	sources[2].file = merge(merge(M{}, sources[2].file), M{"parse_version_id": "v2"})
	sources[3].contract = true
	tableContext(sources[4])["id"] = "another"
	tableContext(sources[5])["headers"] = []string{"变更后的列头"}
	tableContext(sources[6])["symbol_pending"] = true
	object(sources[7].seg["locator_meta"])["checkbox_pending"] = true
	sources[8].file = merge(merge(M{}, sources[8].file), M{"id": ""})
	tableContext(sources[9])["kind"] = "checklist"
	sources[10].start = 1
	sources[10].text = string([]rune(sources[10].text)[1:])
	a := scoreSampleRun(sources)
	for _, r := range a.reports {
		if str(r, "file_id") == "f1" {
			r["state"] = "pending"
		}
	}
	w.layouts = a.scoreLayouts()
	before := func() string {
		var rows []M
		for i, p := range sources {
			rows = append(rows, evidenceRow(p, i+1))
		}
		return pack(rows)
	}
	original := before()
	job := w.windows(64000, w.scoreInput(), sources)[0]
	if original != before() {
		t.Fatal("mutated canonical metadata")
	}
	assertScoreEvidenceRows(t, job, sources)
	rows := maps(job.input["evidence"])
	for _, i := range []int{0, 2, 3, 4, 5, 6, 7, 8, 9, 25, 26, 49, 50} {
		if object(rows[i]["table"])["headers"] == nil {
			t.Errorf("unsafe reference on row %d", i+1)
		}
	}
	if num(object(rows[1]["table"]), "headers_from", 0) != 1 || num(object(rows[51]["table"]), "headers_from", 0) != 51 {
		t.Fatal("missing eligible direct header links")
	}
	if len(maps(rows[10]["selection_columns"])) != 1 || num(rows[10], "start", 0) != 1 || object(rows[10]["table"])["through"] == nil {
		t.Fatal("selection context, offsets or merge information missing")
	}
	decision := func(refs ...int) M {
		var results []M
		for _, item := range w.items {
			results = append(results, M{"cell": item["cell"], "reason": "合成判断", "judgment": "support", "sources": refs})
		}
		return M{"results": results}
	}
	for _, refs := range [][]int{{1}, {4}, {7}, {52}, {2, 2}, {0}, {76}} {
		if job.validate(decision(refs...)) == nil {
			t.Fatal("invalid or non-independent proof accepted")
		}
	}
	if err := job.validate(decision(2, 8)); err != nil {
		t.Fatal(err)
	}
	job.accept(nil, nil)
	if w.batches[0].decisions[0].Judgment != "uncertain" {
		t.Fatal("a pending checkbox was treated as support")
	}
}

func TestScoreEvidenceLegacyAndBudget(t *testing.T) {
	w, sources := compactScoreSample(t)
	a := scoreSampleRun(sources)
	base := w.scoreInput()
	for _, version := range []int{1, 2, 3, 4, sharedReviewVersion} {
		a.body["review_version"] = version
		if version == sharedReviewVersion {
			a.scoreMode = "arithmetic"
		}
		w.layouts = a.scoreLayouts()
		if w.layouts != nil {
			t.Fatal("enabled references for an ineligible protocol")
		}
		jobs := w.windows(11000, base, sources)
		at := 0
		for _, job := range jobs {
			var rows []M
			size := 0
			for _, p := range sources[at:] {
				row := evidenceRow(p, len(rows)+1)
				n := utf8.RuneCountInString(pack(row)) + 1
				if len(rows) > 0 && size+n > 11000 {
					break
				}
				rows = append(rows, row)
				size += n
			}
			if job.prompt != scorePrompt+tableInstructions+selectionInstructions || pack(job.input) != pack(merge(M{"evidence": rows}, base)) {
				t.Fatal("legacy prompt, evidence, or partition changed")
			}
			at += len(rows)
		}
		if at != len(sources) {
			t.Fatal("incomplete legacy review")
		}
	}
	a.scoreMode = "evidence"
	w.layouts = a.scoreLayouts()
	one := sources[:1]
	limit := utf8.RuneCountInString(pack(evidenceRow(one[0], 1))) + 1
	for _, src := range [][]passage{nil, one} {
		jobs := w.windows(limit, base, src)
		if len(jobs) != 1 || jobs[0].prompt != scorePrompt+tableInstructions+selectionInstructions || jobs[0].input["evidence"] == nil {
			t.Fatal("imposed format cost on a request with no duplicates")
		}
	}
	if jobs := w.windows(limit-1, base, one); len(jobs) > 0 || !w.failed || str(w.report, "state") != "pending" {
		t.Fatal("oversized source was truncated or silently ignored")
	}
}

func TestScoreEvidenceCompactSynthesis(t *testing.T) {
	w, sources := compactScoreSample(t)
	w.batches = []scoreObservation{{evidence: sources[:25]}, {evidence: sources[25:50]}}
	first, second := str(w.items[0], "cell"), str(w.items[1], "cell")
	related := map[string][]relatedDecision{
		first: {
			{0, scoreDecision{first, "support", "支持记录", []int{2, 3, 4, 5}}},
			{1, scoreDecision{first, "conflict", "冲突记录", []int{2, 3, 4, 5}}},
		},
		second: {
			{0, scoreDecision{second, "support", "甲记录", []int{6}}},
			{1, scoreDecision{second, "support", "乙记录", []int{6}}},
		},
	}
	model := M{"context_window": 64000, "max_tokens": 1600}
	full := w.combine(model, w.items, related)
	if len(full) != 1 || full[0].prompt != scoreSynthesis+tableInstructions+selectionInstructions {
		t.Fatal("legacy synthesis changed")
	}
	// At one character below the original requirement only the uncompressed
	// payload should split. Each item must still have the same allowed sources.
	model["context_window"] = utf8.RuneCountInString(pack(full[0].input)+full[0].prompt) + 1600 + 128 + 47
	plain := w.combine(model, w.items, related)
	a := scoreSampleRun(sources)
	w.layouts = a.scoreLayouts()
	next := w.combine(model, w.items, related)
	if len(plain) != 2 || len(next) != 1 || scoreWireBytes(next) >= scoreWireBytes(plain) {
		t.Fatal("synthesis packing did not avoid splitting")
	}
	j := next[0]
	if pack(j.input["items"]) != pack(full[0].input["items"]) || pack(j.input["rubric"]) != pack(full[0].input["rubric"]) {
		t.Fatal("observations or their scope changed")
	}
	assertScoreEvidenceRows(t, j, full[0].sources[len(w.items):])
	answer := func(refs, other []int) M {
		return M{"results": []scoreDecision{{first, "conflict", "保留双方", refs}, {second, "support", "原件", other}}}
	}
	all := []int{1, 2, 3, 4, 5, 6, 7, 8}
	if j.validate(answer(all[:7], []int{9})) == nil || j.validate(answer(all, []int{2})) == nil {
		t.Fatal("missing conflict or cross-item source accepted")
	}
	valid := answer(all, []int{9, 10})
	if err := j.validate(valid); err != nil {
		t.Fatal(err)
	}
	j.accept(valid, nil)
	for _, item := range w.items {
		files := map[string]bool{}
		refs := maps(item["citations"])
		for _, n := range selectionPageNumbers(item["evidence_refs"]) {
			files[str(refs[n-1], "snapshot_file_id")] = true
		}
		if len(files) != 2 || !files["f0"] || !files["f1"] {
			t.Fatal("same-name original records conflated or lost")
		}
	}
	t.Logf("synthesis: %d requests, %d bytes -> %d request, %d bytes", len(plain), scoreWireBytes(plain), len(next), scoreWireBytes(next))
}

// Force the actual comparison through cache validation only. A missing or
// incorrectly keyed request cannot use a network fallback.
func TestScoreEvidenceCompactCompare(t *testing.T) {
	w, sources := compactScoreSample(t)
	a := scoreSampleRun(sources)
	a.server, a.issue = &Server{}, "测试禁用模型"
	a.reports = append([]M{w.report}, a.reports...)
	a.tables = []*nativeTable{w.table}
	a.previous, a.checks, a.body["table_checks"] = M{}, M{}, M{}
	set := evidenceSet{}
	for _, p := range sources {
		set.reviewFacts = append(set.reviewFacts, reviewFact{original: p})
	}
	w.layouts = a.scoreLayouts()
	base := w.scoreInput()
	const room = 11000
	a.model = M{"context_window": room + 4096 + 128 + 104 + utf8.RuneCountInString(pack(base)+scorePrompt+tableInstructions+selectionInstructions), "max_tokens": 4096}
	jobs := w.windows(room, base, sources)
	for _, j := range jobs {
		prompt := tableReplyPrompt("table_evidence", j, a.model)
		key := pointBatchKey(prompt, j.input, j.sources, a.model)
		reply := tenScoreUnrelated(j.input)
		reply["batch_id"] = key[:24]
		a.previous[key] = reply
	}
	if !a.compare(t.Context(), set) || len(a.checks) != len(jobs) || len(a.checks) != 3 || str(w.report, "state") == "pending" {
		t.Fatal("v5 comparison did not consume exactly the compact receipts")
	}
	for _, item := range w.items {
		if str(item, "judgment") != "uncertain" {
			t.Fatal("absence of evidence became support")
		}
	}
}
