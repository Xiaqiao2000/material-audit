package main

import "testing"

func TestCompactLayeredBlankSymbol(t *testing.T) {
	p := factPassage("f", "☐甲 □乙", false)
	boxes := []M{{"offset": 0, "symbol": "☐", "state": "unchecked"}, {"offset": 3, "symbol": "☐", "state": "unchecked"}}
	p.seg["locator_meta"] = M{"checkboxes": boxes}
	p.seg["layered"] = true
	if confirmedBlanks(p) != 2 {
		t.Fatal("a user field changed the legacy reader")
	}
	p.layered = true
	if confirmedBlanks(p) != 0 {
		t.Fatal("second empty mark does not match its inventory")
	}
	boxes[1]["symbol"] = "□"
	if confirmedBlanks(p) != 2 {
		t.Fatal("verified blanks rejected")
	}
	delete(boxes[1], "symbol")
	if confirmedBlanks(p) != 2 {
		t.Fatal("an optional symbol is absent, but both original glyphs and offsets are visible")
	}
	boxes[1]["state"] = "unknown"
	if confirmedBlanks(p) != 0 {
		t.Fatal("unknown was treated as a verified blank")
	}
}

func TestCompactLayeredQuoteBoundaries(t *testing.T) {
	for _, tc := range []struct {
		full, quote string
		split       bool
	}{
		{"没有验收", "验收", true}, {"无法核实", "核实", true}, {"不能通过", "通过", true},
		{"不得延期", "延期", true}, {"不可 确认", "确认", true}, {"缺少凭据", "凭据", true},
		{"缺乏支持", "支持", true}, {"合格率 99.8%", "99.8", true}, {"预算 ４５ ％", "４５", true},
		{"比例 30％", "30％", false}, {"比例 20 %", "20 %", false},
		{"情况 没有验收", "没有验收", false}, {"审核通过", "通过", false},
	} {
		for _, layered := range []bool{false, true} {
			src := factPassage("f", tc.full, false)
			src.layered = layered
			r := M{"point_id": "p", "reason": "合成引文", "verdict": "pass", "citations": []any{M{"index": 1, "quote": tc.quote}}}
			got := checkedFinding(M{"id": "p"}, []passage{src}, false, r, nil, []M{{"table": M{"id": "t"}}})
			want := "pass"
			if layered && tc.split {
				want = "doubt"
			}
			if str(got, "verdict") != want || want == "doubt" && str(got, "diagnostic_code") != "partial_source_value" ||
				len(maps(got["citations"])) != 1 || str(maps(got["citations"])[0], "quote") != tc.full {
				t.Errorf("%q → %q layered=%v got %s, %s", tc.full, tc.quote, layered, str(got, "verdict"), str(got, "diagnostic_code"))
			}
		}
	}
}
