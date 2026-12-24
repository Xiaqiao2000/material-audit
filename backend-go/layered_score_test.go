package main

import "testing"

func TestLayeredScoreChoiceByLayout(t *testing.T) {
	for _, tc := range []struct {
		text, level         string
		pending, difference bool
	}{
		{"优秀☑ 良好☐", "优秀", false, false}, {"优秀☐ 良好☑", "良好", false, true},
		{"☑优秀 ☐良好", "优秀", false, false}, {"☐优秀☑良好", "良好", false, true},
		{"优秀 [X]、良好 [ ]", "优秀", false, false}, {"优秀", "优秀", false, false},
		{"优秀☑良好", "", true, false}, {"优秀☑ ☐良好", "", true, false},
		{"优秀☐ 良好☐", "", true, false}, {"优秀☑ 良好☑", "", true, false},
		{"优秀☑ 良好[?]", "", true, false}, {"☑优秀 ☐优秀", "", true, false},
		{"☑非优秀 ☐良好", "", true, false}, {"☑优秀 ☐未知", "", true, false},
	} {
		t.Run(tc.text, func(t *testing.T) {
			tab := sampleGrid(t, []string{"指标", "优秀", "良好", "选择", "实际"}, []string{"服务", "10", "8", tc.text, "10"}, []string{"总计", "", "", "", "10"})
			tab.index[2].src.layered = true
			m := tableMapping{Kind: "score", Calculation: "sum", Headers: []int{1}, Total: []int{3, 5}, Groups: []scoreGroup{{Item: 1, Actual: 5, Choice: 4, Levels: []int{3, 2}, Rows: []int{2}}}}
			out, err := tab.score(m)
			if err != nil || len(out.items) != 1 {
				t.Fatal("invalid table", err)
			}
			item := out.items[0]
			if str(item, "level") != tc.level || flag(item, "pending") != tc.pending || (len(stringsOf(item["differences"])) > 0) != tc.difference {
				t.Fatalf("level %q pending %t differences %d", str(item, "level"), flag(item, "pending"), len(stringsOf(item["differences"])))
			}
			if !tc.pending && (str(item, "level_source") != "selected" || len(maps(item["citations"])) < 3) {
				t.Fatal("missing original selection")
			}
		})
	}
}

func TestLayeredMergedChoiceNeedsOriginal(t *testing.T) {
	tab := sampleGrid(t, []string{"指标", "优秀", "良好", "选择", "实际"}, []string{"甲", "10", "8", "优秀☑ 良好☐", "10"}, []string{"乙", "10", "8", "", "8"}, []string{"总计", "", "", "", "18"})
	for _, row := range tab.rows {
		row.src.layered = true
	}
	tab.cell(2, 4).lastRow = 3
	tab.bind()
	if tab.cell(2, 4) != tab.cell(3, 4) {
		t.Fatal("fixture needs a shared physical choice")
	}
	m := tableMapping{Kind: "score", Calculation: "sum", Headers: []int{1}, Total: []int{4, 5}, Groups: []scoreGroup{{Item: 1, Actual: 5, Choice: 4, Levels: []int{2, 3}, Rows: []int{2, 3}}}}
	out, err := tab.score(m)
	if err != nil || len(out.items) != 2 || exactScore(out.amount) != "18" || len(out.pending) != 2 {
		t.Fatal("lost arithmetic or missing ambiguity", err)
	}
	for _, item := range out.items {
		if !flag(item, "pending") || str(item, "level") != "" || len(stringsOf(item["differences"])) != 0 {
			t.Fatal("a merged choice was used as an individual rating")
		}
	}
}
