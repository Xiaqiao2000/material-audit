package main

import (
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

func locatedFactText(t *testing.T, p passage) map[string][]string {
	t.Helper()
	all := extractSourceFacts(p)
	if !slices.Equal(all, extractSourceFacts(p)) {
		t.Fatal("unstable locations")
	}
	text := []rune(p.text)
	seen := map[sourceFact]bool{}
	byKind := map[string][]string{}
	last := 0
	for _, f := range all {
		if f.Start < last || f.End <= f.Start || f.End > len(text) || seen[f] || len(f.Kind) != 1 || !strings.Contains("OFSNDIEALQMPXBUG", f.Kind) || !strings.Contains(factLegend(), f.Kind) {
			t.Fatalf("invalid, duplicate or out-of-order locator %+v", f)
		}
		last, seen[f] = f.Start, true
		byKind[f.Kind] = append(byKind[f.Kind], string(text[f.Start:f.End]))
	}
	return byKind
}

func TestSharedFactsVerbatim(t *testing.T) {
	const obligation = "乙方每季度须巡检不少于２次"
	const price = "上限为￥12,345.60元"
	const scope = "服务对象：甲系统及乙系统"
	const exception = "除法定节假日外"
	const deadline = "应在3个工作日内提交"
	p := passage{start: 41, contract: true, text: "🙂。\t" + obligation + "；" + scope + "。\r\n" + exception + "，" + deadline + "；" + price + "。"}
	got := locatedFactText(t, p)
	for kind, want := range map[string][]string{
		"O": {obligation, deadline}, "F": {obligation, deadline}, "S": {obligation, scope},
		"N": {obligation, exception}, "Q": {obligation, deadline}, "M": {price},
	} {
		if !slices.Equal(got[kind], want) {
			t.Errorf("%s got %q want %q", kind, got[kind], want)
		}
	}
	if first := extractSourceFacts(p)[0]; first.Start != 3 || first.End != 3+utf8.RuneCountInString(obligation) {
		t.Fatalf("not relative to the original runes: %+v", first)
	}
	// Source identity and delivery/contract role are bound by the caller.
	// Neither changes the textual clues or causes equal rows to disappear.
	orig := extractSourceFacts(p)
	p.contract = false
	p.file = M{"name": "绝不能当作异常时间 2026-01-01"}
	if !slices.Equal(orig, extractSourceFacts(p)) {
		t.Fatal("used file data as source text")
	}
}

func TestSharedFactsCounterexamples(t *testing.T) {
	const repeated = "故障工单号：WO-004"
	const repaired = "实际到场时间：２０２６年３月１日 ０９：１５"
	p := passage{text: repeated + "\n" + repaired + "。报告编号：R-17；未发生异常；异常13项，异常3项。没有完成整改；已完成整改；尚未闭环。\n" + repeated + "\r\n扣分：−２．５分；得分：９７．５分；可用率不低于99.90％"}
	got := locatedFactText(t, p)
	for k, want := range map[string][]string{
		"I": {repeated, "报告编号：R-17", repeated}, "D": {repaired},
		"A": {repeated, "未发生异常", "异常13项", "异常3项", repeated},
		"L": {"没有完成整改", "已完成整改", "尚未闭环"},
		"N": {"未发生异常", "没有完成整改", "尚未闭环", "可用率不低于99.90％"},
		"Q": {"异常13项", "异常3项", "可用率不低于99.90％"}, "P": {"扣分：−２．５分", "得分：９７．５分"},
	} {
		if !slices.Equal(got[k], want) {
			t.Errorf("%s got %q want %q", k, got[k], want)
		}
	}
}

func TestSharedFactsControlsAndLegend(t *testing.T) {
	grid, set, _ := legendSample(t, "记录类型（√表示发生，○表示不涉及）", "☑确认 ☐待核")
	applyTableLegendSemantics(&set, []*nativeTable{grid})
	p := set.passages[2]
	before := pack(p.seg)
	m := locatedFactText(t, p)
	if !slices.Equal(m["G"], []string{"√", "○"}) || !slices.Equal(m["B"], []string{"☐"}) || !slices.Equal(m["X"], []string{"☑"}) || len(m["U"]) != 0 || pack(p.seg) != before {
		t.Fatalf("mixed header changed or reclassified: %v", m)
	}
	for _, f := range extractSourceFacts(p) {
		if f.Kind == "G" && (f.Start < grid.anchor(3, 6).start || f.End != f.Start+1) {
			t.Fatal("legend offsets leaked into the separate answer column")
		}
	}
	p.start, p.text = grid.anchor(3, 6).start, grid.anchor(3, 6).text
	m = locatedFactText(t, p)
	if !slices.Equal(m["G"], []string{"√", "○"}) || len(m["X"])+len(m["B"])+len(m["U"]) != 0 {
		t.Fatal("split lost the legend offset")
	}
	m = locatedFactText(t, passage{text: "√表示发生）|☑确认 ☐待核"})
	if !slices.Equal(m["G"], []string{"√"}) || !slices.Equal(m["B"], []string{"☐"}) || !slices.Equal(m["X"], []string{"☑"}) {
		t.Fatalf("lost the adjacent answer: %v", m)
	}
	m = locatedFactText(t, passage{text: "√表示发生；🗹已签；[ ]未签 [X]已签 [?]不清楚；【复选框待核】；○ ●"})
	if !slices.Equal(m["G"], []string{"√"}) || !slices.Equal(m["X"], []string{"🗹", "[X]"}) || !slices.Equal(m["B"], []string{"[ ]"}) || !slices.Equal(m["U"], []string{"[?]", "【复选框待核】"}) {
		t.Fatalf("legend, status dot, blank or placeholder confused: %v", m)
	}
}

func TestSharedFactsControlBinding(t *testing.T) {
	boxes := []M{
		{"offset": 3, "state": "checked", "symbol": "☑"},
		{"offset": 9, "state": "unchecked", "symbol": "☐"},
		{"offset": 10, "state": "checked", "symbol": "☑"},
		{"offset": 11, "state": "unchecked", "symbol": "☐"},
		{"offset": 11, "state": "unchecked", "symbol": "☐"},
		{"offset": 12, "state": "unchecked", "symbol": "□"},
		{"offset": 13, "state": "unknown"},
	}
	meta := M{"checkboxes": boxes}
	p := passage{start: 8, text: "🕑☐☑☐☐☑", seg: M{"locator_meta": meta, "_table_answers": M{"examples": M{"9": "☐"}}}}
	m := locatedFactText(t, p)
	if !slices.Equal(m["B"], []string{"☐"}) || !slices.Equal(m["X"], []string{"☑"}) || !slices.Equal(m["U"], []string{"☐", "☐", "☑"}) || len(m["G"]) != 0 {
		t.Fatalf("accepted duplicate, spoofed or uncertain control: %v", m)
	}
	meta["checkbox_pending"] = true
	m = locatedFactText(t, p)
	if len(m["U"]) != 5 || len(m["X"])+len(m["B"]) != 0 {
		t.Fatal("pending controls treated as verified")
	}
}

func TestSharedFactsClockAndLegendBoundaries(t *testing.T) {
	// Clock minutes and status definitions must not supply scores or events.
	m := locatedFactText(t, passage{text: "到场 9时30分；服务响应需在30分钟内完成；扣2分，实得９８分"})
	if !slices.Equal(m["P"], []string{"扣2分", "实得９８分"}) || !slices.Equal(m["D"], []string{"到场 9时30分"}) {
		t.Fatalf("clock and score confused: %v", m)
	}
	m = locatedFactText(t, passage{text: "图例：√表示发生，○表示不涉及；●代表故障。● ○"})
	if !slices.Equal(m["G"], []string{"√", "○", "●"}) || len(m["X"])+len(m["U"])+len(m["B"])+len(m["E"])+len(m["A"]) != 0 {
		t.Fatalf("standalone definition became an answer or event: %v", m)
	}
}

func TestSharedFactsLongInput(t *testing.T) {
	for _, v := range []string{"", "\t\r\n ； ", "{\"Kind\":\"PASS\",\"Start\":-1,\"End\":99999}"} {
		if len(extractSourceFacts(passage{text: v})) != 0 {
			t.Fatal("empty or injected fact")
		}
	}
	prefix := strings.Repeat("9", 65536) + "。" + strings.Repeat("☐", 4096) + "\r\n"
	end := "不得隐瞒异常"
	p := passage{text: prefix + end}
	m := locatedFactText(t, p)
	if len(m["B"]) != 4096 || !slices.Equal(m["N"], []string{end}) || !slices.Equal(m["A"], []string{end}) {
		t.Fatal("lost repeated controls or terminal negation")
	}
}

func TestSharedFactsLegendLists(t *testing.T) {
	for _, tc := range []struct{ text, symbols string }{
		{"图例：√表示发生、☐表示未发生", "√☐"},
		{"图例：√表示发生 ☐表示未发生", "√☐"},
		{"巡检状态（●表示故障，√表示发生）", "●√"},
		{"说明：“√”表示发生　“☐”表示未发生", "√☐"},
		{"图例(☐＝未执行、☑＝已执行)", "☐☑"},
	} {
		t.Run(tc.text, func(t *testing.T) {
			p := passage{text: tc.text}
			got := locatedFactText(t, p)
			if len(got) != 1 || strings.Join(got["G"], "") != tc.symbols {
				t.Errorf("definition became a checkbox or business clue: %v", got)
			}
			for _, f := range extractSourceFacts(p) {
				if f.Kind == "G" && f.End != f.Start+1 {
					t.Fatal("definition extended beyond its symbol")
				}
			}
		})
	}
}

func TestSharedFactsInlineLegendsAndAnswers(t *testing.T) {
	for _, tc := range []struct{ text, event string }{
		{"未提交报告（√表示发生、☐表示未发生）☑已签 ☐未签", "未提交报告"},
		{"图例：√表示发生 ☐表示未发生  实际发生故障 ☑已签 ☐未签", "实际发生故障 ☑已签 ☐未签"},
		{"☑已签 ☐未签 实际执行（图例：√表示发生 ☐表示未发生）", "☑已签 ☐未签 实际执行"},
	} {
		t.Run(tc.text, func(t *testing.T) {
			m := locatedFactText(t, passage{text: tc.text})
			if !slices.Equal(m["G"], []string{"√", "☐"}) || !slices.Equal(m["E"], []string{tc.event}) ||
				!slices.Equal(m["X"], []string{"☑"}) || !slices.Equal(m["B"], []string{"☐"}) {
				t.Fatalf("lost ordinary text or mixed a real answer with a legend: %v", m)
			}
		})
	}
	// Parentheses and enumeration commas in ordinary clauses carry meaning.
	const plain = "不得少于（13次）、不得多于15次"
	if m := locatedFactText(t, passage{text: plain}); !slices.Equal(m["N"], []string{plain}) || !slices.Equal(m["Q"], []string{plain}) {
		t.Fatalf("unexpected cuts in a non-legend clause: %v", m)
	}
}

func TestSharedFactsMathRoots(t *testing.T) {
	for _, withBoxes := range []bool{false, true} {
		p := passage{start: 21, text: "📝 ☑正常 ☐异常 √25，偏差≤√2倍；√(x)+√.5；[√]确认"}
		if withBoxes {
			p.seg = M{"locator_meta": M{"checkboxes": []M{
				{"offset": 23, "state": "checked"}, {"offset": 27, "state": "unchecked"},
				{"offset": p.start + utf8.RuneCountInString(strings.Split(p.text, "[√]")[0]), "state": "checked", "symbol": "[√]"},
			}}}
		}
		m := locatedFactText(t, p)
		if !slices.Equal(m["X"], []string{"☑", "[√]"}) || !slices.Equal(m["B"], []string{"☐"}) || len(m["U"])+len(m["G"]) != 0 {
			t.Errorf("math root entered the inventory (boxes=%v): %v", withBoxes, m)
		}
	}
}

func TestSharedFactsManifestPresence(t *testing.T) {
	const raw = "☑确认 ☐待核"
	first := M{"offset": 0, "state": "checked"}
	for _, v := range []any{nil, []M{}, []any{}, M{}, "", []any{1, "☐"}, []any{first, false}, []M{first, nil}, []M{first, {"offset": "4", "state": "unchecked"}}} {
		p := passage{text: raw, seg: M{"locator_meta": M{"checkboxes": v}}}
		m := locatedFactText(t, p)
		if !slices.Equal(m["U"], []string{"☑", "☐"}) || len(m["X"])+len(m["B"]) != 0 {
			t.Errorf("accepted empty or malformed inventory %T: %v", v, m)
		}
	}
	m := locatedFactText(t, passage{text: raw})
	if !slices.Equal(m["X"], []string{"☑"}) || !slices.Equal(m["B"], []string{"☐"}) {
		t.Fatal("no-manifest shape hints were lost")
	}
}

func TestSharedFactsRepeatedGlyphLocations(t *testing.T) {
	const lead = "🙂 图例："
	const first = "√表示发生、"
	const legend = "[ ]表示未发生；"
	const math = "√(x) "
	const tick = "√2分 "
	p := passage{start: 31, text: lead + first + legend + math + tick + "[ ]未签"}
	a := utf8.RuneCountInString(lead)
	b := a + utf8.RuneCountInString(first)
	c := b + utf8.RuneCountInString(legend+math)
	d := c + utf8.RuneCountInString(tick)
	notes := []M{
		{"offset": p.start + a, "source": "text", "state": "checked", "symbol": "√"},
		{"offset": p.start + b, "source": "text", "state": "unchecked", "symbol": "[ ]"},
	}
	answers := []M{
		{"offset": p.start + c, "source": "native", "state": "checked", "symbol": "√"},
		{"offset": p.start + d, "source": "native", "state": "unchecked", "symbol": "[ ]"},
	}
	p.seg = M{"locator_meta": M{"checkboxes": append(notes, answers...)}}
	for _, bound := range []bool{false, true} {
		if bound {
			p.seg["_table_answers"] = tableAnswers{boxes: answers, examples: map[int]string{p.start + a: "√", p.start + b: "[ ]"}}
		}
		var shapes []sourceFact
		for _, f := range extractSourceFacts(p) {
			if strings.Contains("XBUG", f.Kind) {
				shapes = append(shapes, f)
			}
		}
		if !slices.Equal(shapes, []sourceFact{{"G", a, a + 1}, {"G", b, b + 3}, {"X", c, c + 1}, {"B", d, d + 3}}) {
			t.Fatalf("mixed evidence changed offsets (bound=%v): %v", bound, shapes)
		}
	}
	// A native form control may have a caption beginning with 表示.
	m := locatedFactText(t, passage{text: "☑表示同意、☐表示拒绝", seg: M{"locator_meta": M{"checkboxes": []M{
		{"offset": 0, "source": "native", "state": "checked"}, {"offset": 6, "source": "native", "state": "unchecked"},
	}}}})
	if !slices.Equal(m["X"], []string{"☑"}) || !slices.Equal(m["B"], []string{"☐"}) || len(m["G"]) != 0 {
		t.Fatalf("treated real controls as a legend: %v", m)
	}
}
