package main

import (
	"fmt"
	"math"
	"regexp"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestCoreDedupAuditProtocolFlagsParity(t *testing.T) {
	versions := []any{nil, 0, 1, unifiedReviewVersion, groupReviewVersion, indexedReviewVersion, sharedReviewVersion, compactReviewVersion, 7, float64(compactReviewVersion), float64(6.5), "6"}
	bools := []bool{false, true}
	sharedVers := []int{0, sharedEvidenceVersion, 2}
	fbVers := []int{0, fileBatchVersion, 2}

	assertParity := func(label string, b M) {
		t.Helper()
		got := auditProtocolFlags(b)
		if got.ReviewVersion != num(b, "review_version", 0) {
			t.Fatalf("%s: ReviewVersion=%d want %d", label, got.ReviewVersion, num(b, "review_version", 0))
		}
		if got.Unified != unifiedReview(b) {
			t.Fatalf("%s: Unified=%v want %v", label, got.Unified, unifiedReview(b))
		}
		if got.Grouped != groupVersion(b) {
			t.Fatalf("%s: Grouped=%v want %v", label, got.Grouped, groupVersion(b))
		}
		if got.Indexed != indexedReview(b) {
			t.Fatalf("%s: Indexed=%v want %v", label, got.Indexed, indexedReview(b))
		}
		if got.Ten != tenReview(b) {
			t.Fatalf("%s: Ten=%v want %v", label, got.Ten, tenReview(b))
		}
		if got.Compact != compactReview(b) {
			t.Fatalf("%s: Compact=%v want %v", label, got.Compact, compactReview(b))
		}
		if got.GroupLabels != flag(b, "group_labels") {
			t.Fatalf("%s: GroupLabels=%v want %v", label, got.GroupLabels, flag(b, "group_labels"))
		}
		if got.Layered != layeredReview(b) {
			t.Fatalf("%s: Layered=%v want %v", label, got.Layered, layeredReview(b))
		}
		if got.SharedEvidence != sharedEvidenceReview(b) {
			t.Fatalf("%s: SharedEvidence=%v want %v", label, got.SharedEvidence, sharedEvidenceReview(b))
		}
		if got.FileBatch != fileBatchReview(b) {
			t.Fatalf("%s: FileBatch=%v want %v", label, got.FileBatch, fileBatchReview(b))
		}
		if got.InspectionClock != inspectionClockReview(b) {
			t.Fatalf("%s: InspectionClock=%v want %v", label, got.InspectionClock, inspectionClockReview(b))
		}
		if got.StrictFullText != flag(b, "strict_full_text") {
			t.Fatalf("%s: StrictFullText=%v want %v", label, got.StrictFullText, flag(b, "strict_full_text"))
		}
		if got.FastFullText != flag(b, "fast_full_text") {
			t.Fatalf("%s: FastFullText=%v want %v", label, got.FastFullText, flag(b, "fast_full_text"))
		}
		if got.usesPointSynthesis() != usesPointSynthesis(b) {
			t.Fatalf("%s: usesPointSynthesis=%v want %v", label, got.usesPointSynthesis(), usesPointSynthesis(b))
		}
	}

	assertParity("nil-body", nil)
	assertParity("empty-body", M{})

	for _, ver := range versions {
		for _, gl := range bools {
			for _, lay := range bools {
				for _, sv := range sharedVers {
					for _, fb := range fbVers {
						for _, clk := range bools {
							b := M{
								"group_labels":            gl,
								"layered_synthesis":       lay,
								"shared_evidence_version": sv,
								"file_batch_version":      fb,
								"inspection_clock_check":  clk,
							}
							if ver != nil {
								b["review_version"] = ver
							}
							assertParity(fmt.Sprintf("v=%v/gl=%v/lay=%v/sv=%d/fb=%d/clk=%v", ver, gl, lay, sv, fb, clk), b)
						}
					}
				}
			}
		}
	}

	for _, strict := range bools {
		for _, fast := range bools {
			for _, ver := range []int{0, 1, unifiedReviewVersion, compactReviewVersion} {
				b := M{"review_version": ver, "strict_full_text": strict, "fast_full_text": fast}
				assertParity(fmt.Sprintf("v=%d/strict=%v/fast=%v", ver, strict, fast), b)
			}
		}
	}

	// Explicit smoke check of full v6 LAYER+SHARE+CLOCK+FILE_BATCH snapshot.
	fullV6 := M{
		"review_version":          compactReviewVersion,
		"group_labels":            true,
		"layered_synthesis":       true,
		"shared_evidence_version": sharedEvidenceVersion,
		"inspection_clock_check":  true,
		"file_batch_version":      fileBatchVersion,
	}
	p := auditProtocolFlags(fullV6)
	if !(p.Unified && p.Grouped && p.Indexed && p.Ten && p.Compact && p.GroupLabels && p.Layered && p.SharedEvidence && p.InspectionClock && p.FileBatch) {
		t.Fatalf("expected all v6 file_batch flags true, got %+v", p)
	}
}

func TestCoreDedupBuildFileInventoryWithRefs(t *testing.T) {
	files := []M{
		{"id": "d1", "name": "巡检报告.pdf", "purpose": "delivery", "parse_status": "parsed"},
		{"id": "d2", "name": "评分表.xlsx", "purpose": "delivery", "parse_status": "parsed", "archive_name": "batch.zip", "archive_path": "a/评分表.xlsx"},
	}
	contracts := []M{
		{"id": "c1", "name": "主合同.pdf", "purpose": "contract", "parse_status": "parsed"},
	}

	inv, refs := buildFileInventoryWithRefs(files, contracts)
	if len(inv) != 3 {
		t.Fatalf("expected 3 inventory rows, got %d", len(inv))
	}
	if refs["d1"] != 1 || refs["d2"] != 2 || refs["c1"] != 3 {
		t.Fatalf("unexpected refs map: %+v", refs)
	}
	if inv[0]["ref"] != 1 || inv[0]["contract"] != false || inv[0]["name"] != "巡检报告.pdf" {
		t.Fatalf("unexpected row 0: %+v", inv[0])
	}
	if inv[1]["ref"] != 2 || inv[1]["contract"] != false || inv[1]["archive_name"] != "batch.zip" {
		t.Fatalf("unexpected row 1: %+v", inv[1])
	}
	if inv[2]["ref"] != 3 || inv[2]["contract"] != true || inv[2]["name"] != "主合同.pdf" {
		t.Fatalf("unexpected row 2: %+v", inv[2])
	}

	plain := buildFileInventory(files, contracts)
	if pack(plain) != pack(inv) {
		t.Fatalf("buildFileInventory mismatch:\nplain=%s\ninv=%s", pack(plain), pack(inv))
	}

	emptyInv, emptyRefs := buildFileInventoryWithRefs(nil, nil)
	if len(emptyInv) != 0 || len(emptyRefs) != 0 {
		t.Fatalf("expected empty inventory and refs, got %d / %d", len(emptyInv), len(emptyRefs))
	}
}

func TestCoreDedupCitationCoordKeyAndIndexCitations(t *testing.T) {
	// Equivalence: int vs int64 vs JSON float64 coordinates match the same key,
	// while extra metadata (quote, parse_version_id) does not alter the coord key.
	cInt := M{"snapshot_file_id": "f1", "segment_id": "s1", "start": 10, "end": 42, "quote": "原文A"}
	cFloat := M{"snapshot_file_id": "f1", "segment_id": "s1", "start": float64(10), "end": float64(42), "quote": "原文B", "parse_version_id": "pv2"}
	cInt64 := M{"snapshot_file_id": "f1", "segment_id": "s1", "start": int64(10), "end": int64(42)}
	cZero := M{"snapshot_file_id": "f1", "segment_id": "s1", "start": 0, "end": 0}
	cMissing := M{"snapshot_file_id": "f1", "segment_id": "s1"}
	cDiff := M{"snapshot_file_id": "f1", "segment_id": "s2", "start": 10, "end": 42}

	if citationCoordKey(cInt) != citationCoordKey(cFloat) || citationCoordKey(cInt) != citationCoordKey(cInt64) {
		t.Fatalf("expected int/float64/int64 coords to share key: %q vs %q vs %q",
			citationCoordKey(cInt), citationCoordKey(cFloat), citationCoordKey(cInt64))
	}
	if citationCoordKey(cZero) == citationCoordKey(cMissing) {
		t.Fatalf("expected explicit 0 coord to differ from missing coord")
	}
	if citationCoordKey(cInt) == citationCoordKey(cDiff) {
		t.Fatalf("expected different segments to produce distinct keys")
	}

	// Verify equivalence against legacy pack(pick(...)) partitioning.
	samples := []M{cInt, cFloat, cInt64, cZero, cMissing, cDiff, {"snapshot_file_id": "f2", "segment_id": "s1", "start": 10, "end": 42}}
	for i := range samples {
		for j := range samples {
			gotEq := citationCoordKey(samples[i]) == citationCoordKey(samples[j])
			wantEq := pack(pick(samples[i], "snapshot_file_id", "segment_id", "start", "end")) ==
				pack(pick(samples[j], "snapshot_file_id", "segment_id", "start", "end"))
			if gotEq != wantEq {
				t.Fatalf("pair (%d,%d): citationCoordKey eq=%v != pack(pick) eq=%v", i, j, gotEq, wantEq)
			}
		}
	}

	// indexCitations: preserves existing order, skips nil, deduplicates new & indices.
	existing := []M{cInt}
	add := []M{nil, cFloat, cDiff, cDiff, cZero}
	refs, indices := indexCitations(existing, add)
	if len(refs) != 3 {
		t.Fatalf("expected 3 unique citations, got %d", len(refs))
	}
	if !slices.Equal(indices, []int{1, 2, 3}) {
		t.Fatalf("expected indices [1 2 3], got %v", indices)
	}
	if refs[0]["quote"] != "原文A" {
		t.Fatalf("expected first-seen citation preserved, got %+v", refs[0])
	}

	// dedupCitationList preserves order and skips nil.
	deduped := dedupCitationList([]M{nil, cInt, cFloat, cDiff, cZero, cInt64})
	if len(deduped) != 3 || deduped[0]["quote"] != "原文A" || deduped[1]["segment_id"] != "s2" || deduped[2]["start"] != 0 {
		t.Fatalf("unexpected dedupCitationList output: %+v", deduped)
	}

	// Guardrail: ten_review.go compactIssues keeps its extra (parse_version_id, quote) key intact.
	p1 := M{"verdict": "fail", "reason": "问题1", "citations": []M{{"snapshot_file_id": "f1", "parse_version_id": "pv1", "segment_id": "s1", "start": 0, "end": 10, "quote": "甲"}}}
	p2 := M{"verdict": "fail", "reason": "问题2", "citations": []M{{"snapshot_file_id": "f1", "parse_version_id": "pv2", "segment_id": "s1", "start": 0, "end": 10, "quote": "乙"}}}
	merged := compactIssues(p1, p2)
	if got := maps(merged["citations"]); len(got) != 2 {
		t.Fatalf("expected compactIssues to retain both citations differing in parse_version_id/quote, got %d", len(got))
	}
}

func TestCoreDedupIntsOf(t *testing.T) {
	if got := intsOf([]int{3, 1, 4}); !slices.Equal(got, []int{3, 1, 4}) {
		t.Fatalf("[]int: got %v", got)
	}
	if got := intsOf([]any{float64(1), int(2), int64(3), float64(4.5), math.Inf(1), math.NaN(), "5", nil}); !slices.Equal(got, []int{1, 2, 3}) {
		t.Fatalf("[]any mixed: got %v want [1 2 3]", got)
	}
	if got := intsOf(nil); len(got) != 0 {
		t.Fatalf("nil: got %v want empty", got)
	}
	if got := intsOf("not-a-slice"); len(got) != 0 {
		t.Fatalf("string: got %v want empty", got)
	}
}

func BenchmarkCoreDedupCitationKey(b *testing.B) {
	refs := make([]M, 64)
	for i := range refs {
		refs[i] = M{
			"snapshot_file_id": fmt.Sprintf("file-%02d", i%8),
			"segment_id":       fmt.Sprintf("seg-%04d", i),
			"start":            i * 17,
			"end":              i*17 + 45,
			"quote":            "巡检记录原文示例内容",
		}
	}

	b.Run("ZeroJSON_citationCoordKey", func(b *testing.B) {
		b.ReportAllocs()
		var sink string
		for i := 0; i < b.N; i++ {
			sink = citationCoordKey(refs[i&63])
		}
		_ = sink
	})

	b.Run("Legacy_pack_pick", func(b *testing.B) {
		b.ReportAllocs()
		var sink string
		for i := 0; i < b.N; i++ {
			sink = pack(pick(refs[i&63], "snapshot_file_id", "segment_id", "start", "end"))
		}
		_ = sink
	})

	b.Run("ZeroJSON_indexCitations", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			_, _ = indexCitations(nil, refs)
		}
	})

	b.Run("Legacy_indexCitations_pack_pick", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			out := make([]M, 0, len(refs))
			seen := make(map[string]int, len(refs))
			indices := make([]int, 0, len(refs))
			for _, ref := range refs {
				k := pack(pick(ref, "snapshot_file_id", "segment_id", "start", "end"))
				if seen[k] == 0 {
					out = append(out, ref)
					seen[k] = len(out)
				}
				indices = append(indices, seen[k])
			}
			_ = out
			_ = indices
		}
	})
}

func TestCoreDedupPackedRuneAndByteCountParity(t *testing.T) {
	check := func(label string, v any) {
		t.Helper()
		raw := pack(v)
		wantBytes := len(raw)
		wantRunes := utf8.RuneCountInString(raw)
		gotBytes := packedByteCount(v)
		gotRunes := packedRuneCount(v)
		if gotBytes != wantBytes || gotRunes != wantRunes {
			t.Fatalf("%s: packedSize=(%dB, %dR) want (%dB, %dR); json=%s", label, gotBytes, gotRunes, wantBytes, wantRunes, raw)
		}
	}

	// Exhaustive ASCII byte 0x00..0x7f coverage.
	for b := 0; b <= 0x7f; b++ {
		check(fmt.Sprintf("ascii-0x%02x", b), string([]byte{byte(b)}))
	}

	// Nasty string edge cases: HTML escapes, line/para separators, invalid UTF-8, CJK, emoji.
	nastyStrings := []string{
		"",
		"hello world",
		`quote"and\backslash` + "\n\r\t\b\f\x00\x01\x1f\x7f",
		"<script>&amp;></script>",
		"sep\u2028and\u2029and\ufffd",
		string([]byte{0xff}),
		string([]byte{'a', 0x80, 'b', 0xc3, 0x28, 0xfe, 0xff, 'c'}),
		"第二十条 现场巡检记录（一）☑已完成 □未完成 🚀🔥",
	}
	for i, s := range nastyStrings {
		check(fmt.Sprintf("str-%d", i), s)
	}

	// Numeric, bool, nil primitives.
	primitives := []any{
		nil, true, false,
		int(0), int(1), int(-1), int(42), int(-999999),
		int32(math.MinInt32), int32(math.MaxInt32),
		int64(math.MinInt64), int64(math.MaxInt64), int64(0),
		uint(0), uint(123456), uint64(math.MaxUint64),
		float64(0), math.Copysign(0, -1), float64(1), float64(-1), float64(3.1415926535),
		float64(1e-6), float64(1e-7), float64(1e20), float64(1e21), float64(-1e-12),
	}
	for i, v := range primitives {
		check(fmt.Sprintf("prim-%d", i), v)
	}

	// Nil vs empty vs populated containers + fallback struct.
	var nilMap M
	var nilStrSliceMap map[string][]string
	var nilStrMap map[string]string
	var nilIntMap map[string]int
	var nilBoolMap map[string]bool
	var nilMSlice []M
	var nilAnySlice []any
	var nilAny2Slice [][]any
	var nilStrSlice []string
	var nilIntSlice []int
	var nilInt2Slice [][]int
	var nilCells [][3]int
	type customStruct struct {
		A int    `json:"a"`
		B string `json:"b"`
	}

	complexPayload := M{
		"task":            "strict_synthesis_section",
		"review_version":  6,
		"facts_by_slot":   true,
		"null_val":        nil,
		"nil_map":         nilMap,
		"empty_map":       M{},
		"nil_ss_map":      nilStrSliceMap,
		"empty_ss_map":    map[string][]string{},
		"shared_clauses":  map[string][]string{"1": {"第一条<甲方>&乙方", "第二条\n\u2028续"}},
		"nil_s_map":       nilStrMap,
		"s_map":           map[string]string{"k1": "v1", "k<2>": "值"},
		"nil_i_map":       nilIntMap,
		"i_map":           map[string]int{"a": -10, "b": 0, "c": 999},
		"nil_b_map":       nilBoolMap,
		"b_map":           map[string]bool{"t": true, "f": false},
		"nil_m_slice":     nilMSlice,
		"empty_m_slice":   []M{},
		"nil_any_slice":   nilAnySlice,
		"empty_any_slice": []any{},
		"nil_any2":        nilAny2Slice,
		"ledger_wire": [][]any{
			{1, "巡检记录原文<A&B>", "CU", []any{10, 1, 2, 0, "第1页"}, []any{1, 3, [][3]int{{1, 0, 5}, {2, 6, 12}}}},
			{2, "普通原文", "", []any{11, 1, 2, 100, "第2页"}},
		},
		"nil_str_slice":  nilStrSlice,
		"str_slice":      []string{"甲", "a\"b\\c", ""},
		"nil_int_slice":  nilIntSlice,
		"int_slice":      []int{-100, 0, 1, 42},
		"nil_int2_slice": nilInt2Slice,
		"comparisons":    [][]int{{1, 2, 3}, {}, nil},
		"nil_cells":      nilCells,
		"cells":          [][3]int{{1, 0, 10}, {2, 11, 25}},
		"arr3":           [3]int{7, 8, 9},
		"arr2":           [2]int{-5, 12},
		"evidence": []M{
			{"index": 1, "unit": 1, "file": 1, "contract": true, "text": "合同正文\t\"测试\"<1>&2\u2029"},
			{"index": 2, "unit": 2, "file": 2, "contract": false, "text_parts": []any{"前缀", 1, "后缀"}},
		},
	}
	check("complex-payload", complexPayload)
	check("fallback-struct", M{"custom": customStruct{A: 7, B: "中文<>"}})

	// Verify 0 heap allocations on standard JSON tree.
	allocs := testing.AllocsPerRun(50, func() {
		_ = packedRuneCount(complexPayload)
		_ = packedByteCount(complexPayload)
	})
	if allocs != 0 {
		t.Fatalf("expected 0 allocs for packedRuneCount/packedByteCount, got %.1f", allocs)
	}
}

func TestCoreDedupContractAndSelectionMatchersParity(t *testing.T) {
	origExc := regexp.MustCompile(`除外|例外|除非|除[^。；\r\n]{0,48}外|豁免|免于|无需|另有约定|另行约定|但是|但[^。；\r\n]{0,24}(?:除外|不适用|不计入|免除|另行)|变更|延期|取消|作废|不适用`)
	origSupp := regexp.MustCompile(`补充协议|补充约定|补充说明|变更协议|修订|修正|附则|附件|以本[补充变更]*协议为准|以[^。；\r\n]{0,24}为准|取代|替代|优先适用`)
	origCont := regexp.MustCompile(`\(续\)|续上|接上|承上|续前|续第[一二三四五六七八九十百千〇零两0-9]+[章节条款项]`)
	origFwd := regexp.MustCompile(`次[条款项节]|下[一]?[条款项节文述列]|后[一]?[条款项节文]|见[下后次]|详见[下后次]|如下|以下|本节以下`)
	origBack := regexp.MustCompile(`前[一]?[条款项节述文]|上[一]?[条款项节述文]|本[条款项]|依前|按前|仅限|仅适用|只适用|仅针对|只针对|仅用于|只用于|不适用|除外|例外|除非|豁免|免于|但书|另有约定|另行约定|以本[^。；\r\n]{0,16}为准|调整为|变更为|修订|补充协议|补充说明|变更协议`)

	samples := []string{
		"",
		"甲方应每月组织一次巡检服务。",
		"除不可抗力因素及法定节假日导致延误外，乙方须按期完成。",
		"除" + strings.Repeat("甲", 48) + "外",
		"除" + strings.Repeat("甲", 49) + "外",
		"除不可抗力。另外说明",
		"除不可抗力；另外说明",
		"除不可抗力\n另外说明",
		"但下列情形不计入考核",
		"但" + strings.Repeat("乙", 24) + "免除责任",
		"但" + strings.Repeat("乙", 25) + "免除责任",
		"但另有规定。另行处理",
		"但是需要提前通知",
		"本补充协议自签字起生效，以本补充变更协议为准",
		"以本" + strings.Repeat("补充变更", 10) + "协议为准",
		"以" + strings.Repeat("丙", 24) + "为准",
		"以" + strings.Repeat("丙", 25) + "为准",
		"以合同约定。为准",
		"第二十条(续) 续第二十一条 续第99款 续第项 接上 承上 续前 续上",
		"详见下条 见后款 见次节 如下 以下 本节以下 次款 下文 下一列 后一条 后文 下一个",
		"前条 前一款 上述 上一节 本条 本款 本项 依前 按前 仅限 仅适用 只针对 但书 调整为 变更为",
		"以本" + strings.Repeat("丁", 16) + "为准",
		"以本" + strings.Repeat("丁", 17) + "为准",
		"普通文本无复选框 [a] [ab] [] 【复选框待核】 [x] [X] [ ] [?] [✓] [✔] [√] ☑ ☐ ☒ □ ▢ ✔ ✓ ✅ √ 🗹 🗷 🗵 ❑ ❒",
		"普通文本 [a] [1] [xy]",
		"包含 [✓] 标记",
		"包含 [√] 标记",
		"包含 [x] 标记",
		"包含 [ ] 标记",
		"包含 [?] 标记",
		"包含 ☑ 标记",
		"包含 【复选框待核】 标记",
	}

	for i, s := range samples {
		if got, want := matchContractException(s), origExc.MatchString(s); got != want {
			t.Fatalf("sample %d exception: got %v want %v for %q", i, got, want, s)
		}
		if got, want := matchContractSupplement(s), origSupp.MatchString(s); got != want {
			t.Fatalf("sample %d supplement: got %v want %v for %q", i, got, want, s)
		}
		if got, want := matchContractContinuation(s), origCont.MatchString(s); got != want {
			t.Fatalf("sample %d continuation: got %v want %v for %q", i, got, want, s)
		}
		if got, want := matchContractForwardRef(s), origFwd.MatchString(s); got != want {
			t.Fatalf("sample %d forward: got %v want %v for %q", i, got, want, s)
		}
		if got, want := matchContractBackwardScopeCue(s), origBack.MatchString(s); got != want {
			t.Fatalf("sample %d backScope: got %v want %v for %q", i, got, want, s)
		}
		if got, want := hasSelectionMarkFast(s), selectionMark.MatchString(s); got != want {
			t.Fatalf("sample %d selectionMark: got %v want %v for %q", i, got, want, s)
		}
	}
}

func BenchmarkCoreDedupPackedRuneCount(b *testing.B) {
	rows := make([]M, 64)
	for i := range rows {
		rows[i] = M{
			"index":    i + 1,
			"unit":     i + 1,
			"file":     (i % 4) + 1,
			"batch":    (i / 8) + 1,
			"start":    i * 120,
			"position": fmt.Sprintf("第%d页", i+1),
			"contract": i%2 == 0,
			"text":     fmt.Sprintf("第%d条 服务商须每月完成核心集群巡检并出具巡检报告，核对<指标>&\"记录\"。", i+1),
		}
	}
	payload := M{
		"task":           "strict_synthesis_section",
		"review_version": 6,
		"section":        1,
		"evidence":       rows,
	}

	b.Run("ZeroAlloc_packedRuneCount", func(b *testing.B) {
		b.ReportAllocs()
		var sink int
		for i := 0; i < b.N; i++ {
			sink = packedRuneCount(payload)
		}
		_ = sink
	})

	b.Run("Legacy_utf8_pack", func(b *testing.B) {
		b.ReportAllocs()
		var sink int
		for i := 0; i < b.N; i++ {
			sink = utf8.RuneCountInString(pack(payload))
		}
		_ = sink
	})
}
