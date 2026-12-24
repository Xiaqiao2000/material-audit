package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// Bind a synthetic edition without storing a user's published rule text.
// The production registry is restored before any parallel tests can start.
func syntheticDomain(t *testing.T, code string) M {
	t.Helper()
	d, ok := reviewDomains[code]
	if !ok {
		t.Fatalf("missing domain %s", code)
	}
	p := M{"id": "test-" + code, "title": d.titleKey, "code": code, "standard": d.guidance, "category": d.group, "suggestion": "核对原件"}
	if !strings.HasPrefix(code, "R-") {
		p["builtin"] = code
	}
	t.Cleanup(func() { reviewDomains[code] = d })
	v := d
	v.revision = domainRevision(p)
	reviewDomains[code] = v
	return p
}

func TestTenScopeKeepsEachSelectedRule(t *testing.T) {
	var points []M
	groups, ids := map[string]int{}, map[string]bool{}
	for code, d := range reviewDomains {
		if d.group == "" || d.guidance == "" || len(d.revision) != 32 {
			t.Fatalf("invalid profile %s", code)
		}
		points = append(points, syntheticDomain(t, code))
	}
	freezeReviewGroups(points)
	for _, p := range points {
		id := str(p, "id")
		groups[str(p, "review_group")]++
		if ids[id] || str(p, "standard") != str(p, "execution_guidance") || reviewedDomain(p) != str(p, "code") {
			t.Fatalf("lost rule %s", id)
		}
		ids[id] = true
	}
	if len(groups) != 10 || len(points) != 34 || len(ids) != 34 || groups["日期与频次"] != 6 || groups["评分核算"] != 3 {
		t.Fatal(groups)
	}
	original := points[0]
	for _, field := range []string{"title", "standard", "evidence_guidance", "contract_basis", "requires_contract_basis", "basis_scope", "project_contract_point"} {
		p := merge(M{}, original)
		p[field] = "其他审核义务"
		if field == "requires_contract_basis" || field == "project_contract_point" {
			p[field] = true
		}
		if field == "basis_scope" {
			p[field] = "project_contract"
		}
		freezeReviewGroups([]M{p})
		if reviewedDomain(p) != "" || str(p, "execution_guidance") != "" || sharedSelection([]M{p}) {
			t.Errorf("semantic change reused profile: %s", field)
		}
	}
}

func TestTenContractAndSelectionCannotSilentlyNarrowScope(t *testing.T) {
	p := syntheticDomain(t, "R-E02")
	e := syntheticDomain(t, "R-E03")
	b := M{"review_version": sharedReviewVersion, "points": []M{p}}
	if needsScoreEvidence(b) {
		t.Fatal("a computation became a subjective review")
	}
	b["retry_base"] = M{"points": []M{p, e}}
	if !needsScoreEvidence(b) {
		t.Fatal("partial retry forgot selected evidence")
	}
	delete(b, "retry_base")
	for _, tc := range []struct {
		p    M
		want bool
	}{
		{M{"code": "R-E03", "title": "工单详情", "standard": "核对工单编号。"}, false},
		{M{"title": "计分", "standard": "只按表内得分复核合计，无需评分佐证。"}, false},
		{M{"standard": "核对每项扣分的支撑工单。"}, true},
		{M{"title": "考核事实", "basis_scope": "project_contract", "contract_basis": "每项扣分须核实原始流水"}, true},
		{merge(merge(M{}, p), M{"standard": "核算评分并核对依据。"}), true},
	} {
		b["points"] = []M{tc.p}
		if needsScoreEvidence(b) != tc.want {
			t.Errorf("wrong scoring scope for %v", tc.p)
		}
	}
	contract := M{"id": "c", "builtin": "scope", "basis_scope": "project_contract", "requires_contract_basis": true}
	set := inspectionSample(factPassage("主协议", "合同排除系统：甲系统", true), factPassage("补充约定", "甲系统已纳入本次维护", true), factPassage("应用", "本次服务对象：甲系统", false))
	if str(ruleFinding(contract, set), "diagnostic_code") != "excluded_system" {
		t.Fatal("invalid fixture")
	}
	plan := &sharedPlan{}
	if plan.explicitFinding(contract, set) != nil {
		t.Fatal("old exclusion superseded manager confirmation")
	}
	set.contracts = nil
	if str(plan.explicitFinding(contract, set), "diagnostic_code") != "contract_required" {
		t.Fatal("missing contract was waived")
	}
}

func domainSample(items ...passage) evidenceSet {
	s := inspectionSample(items...)
	for i, p := range s.passages {
		p.seg["locator_type"] = "docx_paragraph"
		s.reviewFacts = append(s.reviewFacts, reviewFact{original: p, source: p, offset: i, summary: "合成取证"})
	}
	return s
}

func TestTenScopeKeepsEmbeddedAndAmbiguousMaterial(t *testing.T) {
	cases := []struct {
		name, body, code string
		include          bool
	}{
		{"巡检报告", "巡检报告 巡检日期：2026-01-21 服务可用性：98% 系统停机 2 小时", "R-B07", true},
		{"巡检报告", "巡检报告 巡检时间：2026-01-14 运维总结 服务期间：2026-01-01至2026-06-30", "R-B06", true},
		{"巡检报告", "巡检报告\n巡检日期：2026-01-01\n服务总结\n服务期间：2026-01-01至2026-06-30", "R-B06", true},
		{"巡检服务总结报告", "巡检服务总结报告 巡检时间：2026-01-14", "R-B06", false},
		{"巡检报告", "巡检报告 巡检日期：2026-01-21 文末附培训教材", "R-B09", true},
		{"巡检报告", "巡检报告 巡检日期：2026-01-21", "R-B10", false},
		{"会议纪要", "会议纪要 末行 服务评分表", "R-E02", true},
		{"会议纪要", "会议纪要 事项已确认", "R-E02", false},
		{"未知附件", "参照附件办理。", "R-E02", true},
		{"巡检报告", "无法确认内容", "R-B09", true},
	}
	for _, tc := range cases {
		s := domainSample(factPassage(tc.name, tc.body, false))
		d := indexScope(s).files[tc.name]
		if d.includes(tc.code) != tc.include {
			t.Errorf("incorrect role for %s / %s", tc.name, tc.code)
		}
		for _, code := range []string{"scope", "timeline", "completeness", "contradiction", "custom"} {
			if !d.includes(code) {
				t.Fatalf("unscoped rule omitted file: %s", code)
			}
		}
	}
}

func TestTenScopeUsesUnsplitOriginal(t *testing.T) {
	const left = "巡检报告\n巡检日期：2026-01-01\n本期应"
	const right = "急预案：未更新"
	for _, raw := range []string{left + right, ""} {
		s := domainSample(factPassage("巡检报告", left+right, false))
		f := s.reviewFacts[0]
		f.original.seg["text"] = raw
		f.original.text = right
		f.original.start = len([]rune(left))
		f.offset = 1
		s.reviewFacts[0].original.text = left
		s.reviewFacts = append(s.reviewFacts, f)
		x := indexScope(s)
		if !x.files["巡检报告"].includes("R-A04") || len(x.missing) != 2 || x.missing[0] || x.missing[1] {
			t.Fatalf("split evidence lost, original available=%v", raw != "")
		}
	}
}

func TestTenReadingAndOriginalBindings(t *testing.T) {
	p := syntheticDomain(t, "R-B10")
	b := M{"review_version": sharedReviewVersion, "points": []M{p}}
	s := domainSample(factPassage("部署手册", "页眉\n唯一原文 2026-01-21\n页眉", false))
	u := readingBatch{id: "fixture", units: []readingUnit{{source: s.passages[0]}}}
	for _, v := range []int{groupReviewVersion, indexedReviewVersion, sharedReviewVersion} {
		b["review_version"] = v
		r := localReading(u, b)
		if v != sharedReviewVersion {
			if r != nil {
				t.Fatal("historical reading changed")
			}
			continue
		}
		f, ok := u.validate(r)
		if !ok || len(f) != 1 || f[0].original.text != s.passages[0].text || f[0].source.text != "唯一原文 2026-01-21" || u.checkedReading(r, b) != nil {
			t.Fatal("reading lost original, caption or provenance")
		}
	}
	s.passages[0].file["checkbox_state"] = "pending"
	if localReading(u, b) != nil {
		t.Fatal("unresolved mark bypassed reading")
	}
}

func TestTenFileConclusionsRequireAnExplicitDirectSource(t *testing.T) {
	p := M{"id": "p"}
	s := domainSample(factPassage("a", "甲文件", false), factPassage("b", "乙文件", false), factPassage("c", "协议", true))
	input := M{"evidence": []M{{}, {}, {}}}
	row := finding(p, "pass", "ai", "", "合成", "", nil)
	reply := unpack(`{"citations":[1,3],"file_checks":[{"index":1,"file_id":"b","verdict":"fail","reason":"附件不符"},{"index":2,"verdict":"pass","reason":"未引用"},{"index":3,"verdict":"pass","reason":"合同非交付"}]}`)
	got := attachFileFindings(p, row, reply, input, s.passages)
	if str(got, "verdict") != "doubt" || !flag(got, "synthesis_review_required") || len(maps(got["file_checks"])) != 1 || str(maps(got["file_checks"])[0], "file_id") != "a" {
		t.Fatal("unverified file verdict or unsafe batch pass")
	}
	reply = unpack(`{"citations":[1],"file_checks":[{"index":1,"verdict":"pass","reason":"已确认"}]}`)
	for _, key := range []string{"scope_only", "table_pending", "uncertain", "conflict"} {
		input["evidence"] = []M{{key: true}, {}, {}}
		if got := attachFileFindings(p, row, reply, input, s.passages); got["file_checks"] != nil {
			t.Fatal("unsupported file pass from", key)
		}
	}
}

func runDomainPlan(t *testing.T, b M, s evidenceSet, model M) ([]M, M) {
	t.Helper()
	meta := M{}
	initLiveAudit(meta, maps(b["points"]))
	ctx, cancel := context.WithTimeout(withAuditModelState(context.Background()), 8*time.Second)
	defer cancel()
	rows := (&Server{}).runStrictPlan(ctx, "test", b, s, model, "", strictExecution{pipeline: true, active: func() bool { return ctx.Err() == nil }, persist: func(snapshot string, progress func(M)) bool {
		if snapshot != pack(b) {
			t.Error("inconsistent checkpoint")
		}
		progress(meta)
		return true
	}})
	return rows, meta
}

func TestTenDirectRecheckAndIndependentGap(t *testing.T) {
	manual := syntheticDomain(t, "R-B10")
	score := syntheticDomain(t, "R-E02")
	points := []M{manual, score}
	freezeReviewGroups(points)
	s := domainSample(factPassage("部署手册", "部署手册 先核版本", false), factPassage("部署手册", "末行 应用版本不一致", false),
		factPassage("集采考核表", "集采考核表 分值", false), factPassage("集采考核表", "实际得分 4", false))
	var calls atomic.Int32
	gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Messages []M }
		if json.NewDecoder(r.Body).Decode(&req) != nil || len(req.Messages) != 2 {
			t.Error("invalid request")
			return
		}
		input := unpack(str(req.Messages[1], "content"))
		if input["task"] != "strict_synthesis" {
			t.Error("redundant classification")
			return
		}
		id := str(input, "point_id")
		ev := maps(input["evidence"])
		if len(ev) != 2 {
			t.Errorf("applicable originals changed count %d", len(ev))
			return
		}
		want := []string{"先核版本", "末行"}
		if id == score["id"] {
			want = []string{"分值", "实际得分"}
		}
		parts := []string{str(ev[0], "text"), str(ev[1], "text")}
		sort.Strings(parts)
		for _, word := range want {
			if !strings.Contains(strings.Join(parts, " "), word) {
				t.Error("lost an applicable original")
			}
		}
		n := calls.Add(1)
		reply := M{"point_id": id, "review_id": input["review_id"], "verdict": "doubt", "reason": fmt.Sprintf("核对%d", n), "reason_detail": "本项需复核。", "suggestion": "核对原件", "citations": []int{1, 2}, "file_checks": []M{{"index": 1, "verdict": "doubt", "reason": "明细有疑点。"}}}
		_ = json.NewEncoder(w).Encode(M{"choices": []M{{"message": M{"content": pack(reply)}}}})
	}))
	defer gw.Close()
	model := M{"url": gw.URL, "max_tokens": 4096, "context_window": 65536, "max_concurrency": 2, "max_retries": 0}
	body := func() M {
		return M{"review_version": sharedReviewVersion, "points": points, "materials": s.files, "coverage": M{"state": "complete", "rule_review": M{"total_units": 4}}}
	}
	b := body()
	rows, progress := runDomainPlan(t, b, s, model)
	if len(rows) != 2 || calls.Load() != 2 || !strictComplete(progress) || num(progress, "local_pairs", 0) != 4 || num(progress, "ai_pairs", -1) != 0 {
		t.Fatalf("expected two syntheses and four local group classifications: %v", progress)
	}
	for _, r := range rows {
		if str(r, "check_method") != "hybrid" || len(maps(r["file_checks"])) != 1 || str(r, "strict_digest") == "" {
			t.Fatal("missing scope, document evidence or digest")
		}
	}
	// An explicit re-run must not accept a prior identical locally built scope.
	old := str(rows[0], "reason")
	child := body()
	child["mode"], child["strict_retry"], child["points"] = "retry", true, []M{manual}
	child["retry_base"] = M{"points": points, "results": rows}
	child["point_batches"] = M{str(score, "id"): strictReceipts(b, str(score, "id"))}
	fresh, progress := runDomainPlan(t, child, s, model)
	if len(fresh) != 1 || calls.Load() != 3 || str(fresh[0], "reason") == old || !strictComplete(progress) {
		t.Fatalf("stale manual rerun %v", progress)
	}
	// The manual is incomplete. The independently readable score table must
	// still reach synthesis. Neither this result nor a stale cache waives the gap.
	s.reviewFacts[1].summary = ""
	missing := body()
	missing["point_batches"] = b["point_batches"]
	gap, progress := runDomainPlan(t, missing, s, model)
	if len(gap) != 2 || pointFinished(gap[0]) || !pointFinished(gap[1]) || strictComplete(progress) || calls.Load() != 4 || len(strictReceipts(missing, str(manual, "id"))) != 0 {
		t.Fatalf("gap escaped scope or blocked independent files %v", progress)
	}
}

func TestTenFileChecksDisagree(t *testing.T) {
	p := syntheticDomain(t, "R-B10")
	id := str(p, "id")
	file := func(v string) M { return M{"file_id": "a", "verdict": v, "reason": "合成核验依据"} }
	task := &pointReviewPlan{files: []M{file("fail")}}
	plan := &sharedPlan{points: map[string]*pointReviewPlan{id: task}, scope: scopeIndex{files: map[string]*documentScope{"a": {}}}}
	row := finding(p, "pass", "ai", "", "模型判断", "", nil)
	row["file_checks"] = []M{file("pass")}
	plan.describe(row, p, M{})
	if str(row, "verdict") != "doubt" || !flag(row, "synthesis_review_required") || str(maps(row["file_checks"])[0], "verdict") != "fail" {
		t.Error("batch cleared an explicit local failure")
	}
	task.files = []M{file("pass")}
	row = finding(p, "fail", "ai", "", "模型判断", "", nil)
	row["file_checks"] = []M{file("fail")}
	plan.describe(row, p, M{})
	if str(row, "verdict") != "fail" || str(maps(row["file_checks"])[0], "verdict") == "pass" {
		t.Error("local pass concealed adverse file evidence")
	}
	reply := unpack(`{"citations":[1,2],"file_checks":[{"index":1,"verdict":"pass","reason":"已确认"},{"index":2,"verdict":"fail","reason":"末段发现问题"}]}`)
	row = finding(p, "pass", "ai", "", "本项通过", "", nil)
	s := domainSample(factPassage("a", "第一条", false), factPassage("a", "第二条", false))
	got := attachFileFindings(p, row, reply, M{"evidence": []M{{}, {}}}, s.passages)
	if str(got, "verdict") != "doubt" || !flag(got, "synthesis_review_required") {
		t.Error("duplicate file contradiction allowed a pass")
	}
}

func TestTenMixedWindowDoesNotSendUnreviewedOriginal(t *testing.T) {
	p := syntheticDomain(t, "R-B10")
	s := domainSample(factPassage("巡检报告", "巡检报告 巡检日期：2026-01-15", false), factPassage("部署手册", "部署手册 适用范围", false))
	s.reviewFacts[0].summary = ""
	s.index = buildEvidenceIndex(s, nil)
	plan := makeSharedPlan(M{"review_version": sharedReviewVersion, "points": []M{p}}, s, M{"context_window": 1600}, "")
	w := strictWindow{input: M{"batch": 1}, sources: s.passages, groups: []evidenceGroup{{end: 1}, {end: 2}}}
	receipt, blocked := plan.window(w, p)
	if blocked || str(receipt, "marks") != "NG" {
		t.Fatal("missing excluded report entered manual review")
	}
	links := linkRuleEvidence(str(p, "id"), []M{receipt}, 2)
	if links == nil || !links.required[1] || links.required[0] {
		t.Fatal("applicable original was optional")
	}
}

func TestTenRejectedCountersCannotBeCreditedToAnotherPoint(t *testing.T) {
	for _, grouped := range []bool{false, true} {
		r := M{"first": 0, "marks": "GG", "check_method": "local"}
		ok := M{"first": 0, "marks": "NN"}
		info := M{"total_units": 2}
		if grouped {
			for _, x := range []M{r, ok} {
				x["first_group"], x["group_ends"] = 0, []int{1, 2}
			}
			info["review_unit"], info["total_groups"] = "group", 2
		}
		body := M{"review_version": sharedReviewVersion, "strict_started": true, "points": []M{{"id": "a"}, {"id": "b"}},
			"point_batches": M{"a": M{"x": r, "y": r}, "b": M{"z": ok}}}
		if updateStrictReview(body, info, true) == "complete" || num(info, "checked_pairs", 0) != 2 || num(info, "local_pairs", -1) != 0 || num(info, "ai_pairs", -1) != 2 {
			t.Fatal(info)
		}
	}
}

func TestTenLocalScoreCompletesWithoutSemanticCall(t *testing.T) {
	for _, tc := range []struct{ code, variant, want string }{
		{"R-E01", "complete", "pass"}, {"R-E02", "complete", "pass"}, {"R-E02", "formula", "fail"}, {"R-E02", "cache", "fail"},
	} {
		t.Run(tc.code+"/"+tc.variant, func(t *testing.T) {
			b, s := scoreRuleFixture(t, tc.code, tc.variant)
			p := syntheticDomain(t, tc.code)
			b["points"] = []M{p}
			freezeReviewGroups(maps(b["points"]))
			b["materials"], b["contracts"] = s.files, s.contracts
			s.grids = nativeTables(s)
			for i, src := range s.passages {
				s.reviewFacts = append(s.reviewFacts, reviewFact{source: src, original: src, offset: i, summary: "合成评分表"})
			}
			b["coverage"] = M{"state": "complete", "rule_review": M{"total_units": len(s.reviewFacts)}}
			model := M{"max_tokens": 4096, "context_window": 65536, "max_retries": 0}
			rows, progress := runDomainPlan(t, b, s, model)
			if !strictComplete(progress) || num(progress, "ai_pairs", -1) != 0 || len(rows) != 1 || str(rows[0], "verdict") != tc.want ||
				len(maps(rows[0]["citations"])) == 0 || str(rows[0], "check_method") != "local" || len(maps(rows[0]["file_checks"])) != 1 {
				t.Fatalf("not a verified local decision: verdict=%s, ai_pairs=%d, done=%t", str(rows[0], "verdict"), num(progress, "ai_pairs", -1), strictComplete(progress))
			}
		})
	}
}

func TestTenSameDomainChecksStayTogether(t *testing.T) {
	points := []M{syntheticDomain(t, "R-B10"), syntheticDomain(t, "R-B03"), syntheticDomain(t, "R-A04")}
	freezeReviewGroups(points)
	sel := map[string]int{}
	for i, p := range points {
		sel[str(p, "id")] = i
	}
	w := strictWindow{groups: []evidenceGroup{{end: 1}}, sources: []passage{factPassage("材料", "核对", false)}, input: M{}}
	jobs, _, _ := planStrictChecks("", []strictWindow{w}, true, M{"max_tokens": 8192, "context_window": 65536}, points, sel, M{}, &sharedPlan{scope: scopeIndex{missing: []bool{false}}})
	if len(jobs) != 1 || len(jobs[0].points) != 3 || jobs[0].points[1]["code"] != "R-A04" || points[1]["code"] != "R-B03" {
		t.Fatal("same subject split or original snapshot reordered")
	}
}

func TestTenMixedDocumentSignals(t *testing.T) {
	for _, tc := range []struct{ code, subject string }{
		{"R-B11", "例会签到表｜议程｜签到人｜决策记录"},
		{"R-B06", "第一季度汇总｜可用率100%｜停机时长0"},
		{"R-B09", "现 场 培 训 记 录，培 训 人 员"},
	} {
		s := domainSample(factPassage("巡检报告", "巡检报告 巡检时间为本周\n"+tc.subject, false))
		if !indexScope(s).files["巡检报告"].includes(tc.code) {
			t.Errorf("ignored independent appendix for %s", tc.code)
		}
	}
	for _, meta := range []bool{false, true} {
		p1, p2 := syntheticDomain(t, "R-E01"), syntheticDomain(t, "R-E02")
		a := factPassage("会议纪要", "会议纪要", false)
		b := factPassage("会议纪要", "指标 | 上限 | 优 | 良 | 中 | 差 | 实得", false)
		b.seg["id"] = "s2"
		b.seg["locator_meta"] = M{"table": M{"id": "tab"}}
		if meta {
			b.seg["_table_context"] = M{"id": "tab", "kind": "score"}
		}
		s := domainSample(a, b)
		s.reviewFacts[1].summary = ""
		r := M{}
		if !meta {
			r["tables"] = []M{{"id": "tab", "file_id": "会议纪要", "parse_version_id": "v1", "kind": "score", "state": "complete"}}
		}
		s.index = buildEvidenceIndex(s, r)
		plan := makeSharedPlan(M{"review_version": sharedReviewVersion, "points": []M{p1, p2}}, s, M{}, "")
		for _, p := range []M{p1, p2} {
			if !plan.scope.files["会议纪要"].includes(str(p, "code")) || !plan.blocked[str(p, "id")] {
				t.Errorf("unread score hidden (table context %v) for %s", meta, str(p, "code"))
			}
		}
	}
}

func TestTenUncertainSourceBlocksFilePass(t *testing.T) {
	p := M{"id": "p"}
	for _, pending := range []string{"checkbox_pending", "symbol_pending"} {
		a := factPassage("a", "已识读", false)
		b := factPassage("a", "待核验", false)
		b.seg["id"] = "s2"
		if pending == "checkbox_pending" {
			b.seg["locator_meta"] = M{pending: true}
		} else {
			b.seg["_table_context"] = M{pending: true}
		}
		s := domainSample(a, b)
		reply := unpack(`{"citations":[1],"file_checks":[{"index":1,"verdict":"pass","reason":"合成"}]}`)
		row := finding(p, "pass", "ai", "", "合成", "", nil)
		if got := attachFileFindings(p, row, reply, M{"evidence": []M{{}, {}}}, s.passages); got["file_checks"] != nil || !indexScope(s).files["a"].manual {
			t.Errorf("unresolved source allowed pass (%s)", pending)
		}
	}
}

func TestTenSourceOffsetsRequireAllOriginalContent(t *testing.T) {
	for _, tc := range []struct {
		start   int
		piece   string
		missing bool
	}{
		{3, "后两字", true}, {0, "前三字", true}, {0, "前三字后四字", true}, {0, "前三字后三字", false},
	} {
		p := factPassage("a", "前三字后三字", false)
		p.start, p.text = tc.start, tc.piece
		s := domainSample(p)
		x := indexScope(s)
		if x.missing[0] != tc.missing || x.files["a"].manual != tc.missing {
			t.Errorf("offset %d text %s incomplete=%v", tc.start, tc.piece, x.missing[0])
		}
	}
}
