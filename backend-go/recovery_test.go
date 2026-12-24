package main

import (
	"strings"
	"testing"
)

func TestReadingLayoutSpacingMustReturnVerbatim(t *testing.T) {
	for _, tc := range []struct{ raw, model, want string }{
		{"表头：巡  检   记录    完成。", "巡检记录 完成", "巡  检   记录    完成"},
		{"第1行   服务　时间：6 月", "服务时间：6月", "服务　时间：6 月"},
		{"签收 单  号 AAA  BBB", "签收单号 AAA BBB", "签收 单  号 AAA  BBB"},
		{"确认  记录🟢服务 闭环", "🟢服务闭环", "🟢服务 闭环"},
		{"汇总：巡 检 通过，巡 检通过。", "巡检通过", ""},
		{"台账：设备 12 34 次", "设备1234次", ""},
		{"记录：设备 A 23 号", "设备A23号", ""},
		{"型号：AB CD", "型号：ABCD", ""},
		{"巡 检：3 次", "巡检：8次", ""},
		{"巡\n检", "巡检", ""},
		{"巡\t检", "巡检", ""},
		{"明 细，完成", "明细完成", ""},
		{"明 细，完成", "明细,完成", ""},
	} {
		b := planReading(testReadingSet(tc.raw), baseModel())[0].batches[0]
		out, ok := b.validate(M{"batch_id": b.id, "reviews": []M{{"index": 1, "summary": "核对记录", "quote": tc.model}}})
		if ok != (tc.want != "") {
			t.Errorf("unexpected match for %q to %q", tc.model, tc.raw)
			continue
		}
		if ok {
			r := out[0].source
			if r.text != tc.want || !strings.HasPrefix(string([]rune(tc.raw)[r.start:]), tc.want) {
				t.Fatal("receipt was normalized or offset changed")
			}
			if ref, valid := indexedCitation(b.units[0].source, M{"quote": tc.model}); !valid || ref["quote"] != tc.want || ref["start"] != r.start {
				t.Error("point did not anchor to original")
			}
		}
	}
}
