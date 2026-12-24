package main

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"
	"time"
)

func makeMonthlyInspectionProfile(id, name, sha, recordID, dateStr, slot, subject, cpu, mem, anomaly string, extraBlank bool, arrival, depart string) fileFactProfile {
	units := []crossUnit{
		{Unit: 1, FileID: id, FileName: name, Text: "系统例行巡检报告"},
		{Unit: 2, FileID: id, FileName: name, Text: "执行记录编号：" + recordID + " | 巡检对象编号：" + subject + " | " + slot + "巡检"},
		{Unit: 3, FileID: id, FileName: name, Text: "巡检日期：" + dateStr + " | 到场时间：" + dateStr + " " + arrival + " | 离场时间：" + dateStr + " " + depart},
		{Unit: 4, FileID: id, FileName: name, TableID: "t1", TableHeader: true, TableWidth: 3, Text: "检查项 | 指标值 | 状态"},
		{Unit: 5, FileID: id, FileName: name, TableID: "t1", TableWidth: 3, Text: "CPU利用率：" + cpu + " | 状态：正常"},
		{Unit: 6, FileID: id, FileName: name, TableID: "t1", TableWidth: 3, Text: "内存利用率：" + mem + " | 状态：正常"},
		{Unit: 7, FileID: id, FileName: name, Text: "异常详情：" + anomaly},
		{Unit: 8, FileID: id, FileName: name, Text: "本次巡检结论：各项指标已记录核对。"},
	}
	if extraBlank {
		units = append(units[:3], append([]crossUnit{{Unit: 99, FileID: id, FileName: name, Text: "   \n  "}}, units[3:]...)...)
		for i := range units {
			units[i].Unit = i + 1
		}
	}
	return buildFileProfile(M{"id": id, "name": name, "sha256": sha}, units)
}

func TestCrossScreenDuplicatesAndReformattedCopy(t *testing.T) {
	baseText := "执行记录编号：REC-2026-01 | 巡检对象编号：核心数据库主机甲 | 巡检日期：2026-01-14\n" +
		"到场时间：2026-01-14 09:00 | 离场时间：2026-01-14 16:00\n" +
		"集群运行状态：正常；节点状态：正常；索引分片状态：正常；CPU利用率：28%；内存利用率：46%；磁盘利用率：52%；IO延迟：3ms；日志与备份检查均无异常。"

	// 1. Exact renamed copy (same SHA256).
	pOrig := buildFileProfile(M{"id": "f1", "name": "1月巡检报告.docx", "sha256": "same-sha"}, []crossUnit{{Unit: 1, FileID: "f1", Text: baseText}})
	pExact := buildFileProfile(M{"id": "f2", "name": "1月巡检报告_重命名副本.docx", "sha256": "same-sha"}, []crossUnit{{Unit: 1, FileID: "f2", Text: baseText}})

	// 2. Re-saved / reformatted renamed copy (different SHA256, different whitespace/punctuation, identical NormTextHash — solves Bug #3!).
	reformatted := strings.ReplaceAll(strings.ReplaceAll(baseText, "；", " ， "), "：", ":  ") + "\n   "
	pReformat := buildFileProfile(M{"id": "f3", "name": "1月巡检报告_重新导出.pdf", "sha256": "diff-sha-pdf"}, []crossUnit{{Unit: 1, FileID: "f3", Text: reformatted}})

	// 3. Near-duplicate copy (different SHA256, different NormTextHash via minor cosmetic edit, same date/ID/metrics -> Hamming<=6 & Jaccard>=0.85).
	nearText := strings.Replace(baseText, "均无异常。", "均无异常情况说明。", 1)
	pNear := buildFileProfile(M{"id": "f4", "name": "1月巡检报告_微调版.docx", "sha256": "diff-sha-near"}, []crossUnit{{Unit: 1, FileID: "f4", Text: nearText}})

	res := screenDeliveryPairs([]fileFactProfile{pOrig, pExact, pReformat, pNear})
	if res.TotalPairs != 6 || res.ComparedPairs != 6 {
		t.Fatalf("expected 6/6 pairs compared, got %d/%d", res.ComparedPairs, res.TotalPairs)
	}
	if len(res.DuplicateClusters) != 1 || len(res.DuplicateClusters[0].FileIDs) != 4 {
		t.Fatalf("expected all 4 copies in 1 duplicate cluster, got %+v", res.DuplicateClusters)
	}
	seenKinds := map[string]bool{}
	for _, dp := range res.DuplicateClusters[0].Pairs {
		seenKinds[dp.Kind] = true
	}
	if !seenKinds["dup_exact_sha256"] || !seenKinds["dup_reformatted_copy"] || !seenKinds["dup_near_copy"] {
		t.Fatalf("expected exact, reformatted, and near-duplicate pair classifications, got %+v", seenKinds)
	}
	if !res.BlocksSilentPass || !res.ManualReviewRequired {
		t.Fatal("duplicate clusters must block silent pass")
	}
}

func TestCrossScreenFamilyDiffMatrixProtectsNormalMultiPeriodAndCatchesOutliers(t *testing.T) {
	// Normal 4-period series (including extra blank paragraph in month 2 to test HeaderSig/LayoutHash robustness).
	normal := []fileFactProfile{
		makeMonthlyInspectionProfile("m1", "巡检报告1月.docx", "s1", "REC-01", "2026-01-14", "月中", "机组甲", "21%", "42%", "无", false, "09:00", "16:00"),
		makeMonthlyInspectionProfile("m2", "巡检报告2月.docx", "s2", "REC-02", "2026-02-14", "月中", "机组甲", "34%", "51%", "无", true, "09:10", "16:15"),
		makeMonthlyInspectionProfile("m3", "巡检报告3月.docx", "s3", "REC-03", "2026-03-14", "月中", "机组甲", "28%", "47%", "无", false, "08:50", "15:40"),
		makeMonthlyInspectionProfile("m4", "巡检报告4月.docx", "s4", "REC-04", "2026-04-14", "月中", "机组甲", "39%", "55%", "无", true, "09:05", "16:20"),
	}
	resNormal := screenDeliveryPairs(normal)
	if len(resNormal.DuplicateClusters) != 0 {
		t.Fatalf("normal multi-period series must NOT be false-flagged as duplicates: %+v", resNormal.DuplicateClusters)
	}
	if len(resNormal.Families) != 1 {
		t.Fatalf("expected 1 template family across 4 months (even with extra blank rows), got %d", len(resNormal.Families))
	}
	fam := resNormal.Families[0]
	if fam.Classification != "normal_multi_period" || !fam.ProtectedFromForgeryFlag {
		t.Fatalf("expected normal_multi_period with ProtectedFromForgeryFlag=true, got %+v", fam)
	}
	if resNormal.BlocksSilentPass {
		t.Fatalf("clean normal_multi_period family must not block pass: %+v", resNormal.Reasons)
	}

	// Duplicate period collision inside a family (same date/subject/slot across 2 files).
	dupPeriod := []fileFactProfile{
		makeMonthlyInspectionProfile("d1", "巡检报告1月A.docx", "d1", "REC-01", "2026-01-14", "月中", "机组甲", "21%", "42%", "无", false, "09:00", "16:00"),
		makeMonthlyInspectionProfile("d2", "巡检报告1月B.docx", "d2", "REC-02", "2026-01-14", "月中", "机组甲", "35%", "60%", "无", false, "09:00", "16:00"),
	}
	resDup := screenDeliveryPairs(dupPeriod)
	if len(resDup.Families) != 1 || resDup.Families[0].Classification != "family_duplicate_period" || resDup.Families[0].ProtectedFromForgeryFlag {
		t.Fatalf("expected family_duplicate_period, got %+v", resDup.Families)
	}

	// Clock inversion outlier (departure 08:30 before arrival 09:00).
	clockInv := []fileFactProfile{
		makeMonthlyInspectionProfile("c1", "巡检报告1月.docx", "c1", "REC-01", "2026-01-14", "月中", "机组甲", "21%", "42%", "无", false, "09:00", "16:00"),
		makeMonthlyInspectionProfile("c2", "巡检报告2月.docx", "c2", "REC-02", "2026-02-14", "月中", "机组甲", "29%", "49%", "无", false, "09:00", "08:30"),
	}
	resClock := screenDeliveryPairs(clockInv)
	if len(resClock.Families) != 1 || resClock.Families[0].Classification != "family_outlier" {
		t.Fatalf("expected family_outlier for clock inversion, got %+v", resClock.Families)
	}

	// Frozen repeated anomaly copied verbatim across distinct periods.
	frozenMsg := "节点3磁盘IO延迟飙升至480ms并触发告警需尽快更换阵列卡"
	frozen := []fileFactProfile{
		makeMonthlyInspectionProfile("z1", "巡检报告1月.docx", "z1", "REC-01", "2026-01-14", "月中", "机组甲", "21%", "42%", frozenMsg, false, "09:00", "16:00"),
		makeMonthlyInspectionProfile("z2", "巡检报告2月.docx", "z2", "REC-02", "2026-02-14", "月中", "机组甲", "35%", "58%", frozenMsg, false, "09:00", "16:00"),
	}
	resFrozen := screenDeliveryPairs(frozen)
	if len(resFrozen.Families) != 1 || resFrozen.Families[0].Classification != "family_outlier" {
		t.Fatalf("expected family_outlier for frozen repeated anomaly, got %+v", resFrozen.Families)
	}
}

func TestCrossScreen17FilesAll136PairsAndDeterminism100Runs(t *testing.T) {
	profiles := buildSyntheticDossier(17, 70) // 17 files * 70 units = 1,190 units, 136 pairs
	baseline := screenDeliveryPairs(profiles)
	if baseline.FileCount != 17 || baseline.TotalPairs != 136 || baseline.ComparedPairs != 136 {
		t.Fatalf("expected 17 files / 136 pairs, got files=%d compared=%d total=%d", baseline.FileCount, baseline.ComparedPairs, baseline.TotalPairs)
	}
	baseSummary := pack(crossScreenSummary(baseline))
	if baseline.Digest == "" || !strings.Contains(baseSummary, `"compared_pairs":136`) {
		t.Fatalf("unexpected summary: %s", baseSummary)
	}

	// Determinism across 100 runs with shuffled input ordering.
	rng := rand.New(rand.NewSource(20261224))
	shuffled := append([]fileFactProfile(nil), profiles...)
	for i := 0; i < 100; i++ {
		rng.Shuffle(len(shuffled), func(a, b int) { shuffled[a], shuffled[b] = shuffled[b], shuffled[a] })
		got := screenDeliveryPairs(shuffled)
		if got.Digest != baseline.Digest {
			t.Fatalf("non-deterministic digest on run %d: got %s, want %s", i, got.Digest, baseline.Digest)
		}
		if s := pack(crossScreenSummary(got)); s != baseSummary {
			t.Fatalf("non-deterministic summary on run %d", i)
		}
	}
}

func buildSyntheticDossier(numFiles, unitsPerFile int) []fileFactProfile {
	profiles := make([]fileFactProfile, 0, numFiles)
	start := time.Date(2026, 1, 10, 0, 0, 0, 0, time.UTC)
	for f := 0; f < numFiles; f++ {
		fid := fmt.Sprintf("file-%02d", f+1)
		day := start.AddDate(0, 0, f*10)
		dayStr := day.Format("2006-01-02")
		var fname string
		units := make([]crossUnit, 0, unitsPerFile)

		switch {
		case f == 0:
			fname = "2026年度运维总结.docx"
			units = append(units, crossUnit{Unit: 1, FileID: fid, FileName: fname, Text: "2026年Q1 核心库已完成应急演练，各项运维指标达标。"})
			for u := 2; u <= unitsPerFile; u++ {
				units = append(units, crossUnit{Unit: u, FileID: fid, FileName: fname, Text: fmt.Sprintf("总结条目 %d：本月常规巡检与监控平台运行平稳，无重大中断事件。", u)})
			}
		case f == 1:
			fname = "系统资产映射台账.xlsx"
			units = append(units, crossUnit{Unit: 1, FileID: fid, FileName: fname, TableID: "t0", TableHeader: true, TableWidth: 4, Text: "系统名称 | 资产编号 | 有效期 | 状态"})
			units = append(units, crossUnit{Unit: 2, FileID: fid, FileName: fname, TableID: "t0", TableWidth: 4, Text: "核心库 | DB-03 | 2026-01-01至2026-12-31 | 有效"})
			for u := 3; u <= unitsPerFile; u++ {
				units = append(units, crossUnit{Unit: u, FileID: fid, FileName: fname, TableID: "t0", TableWidth: 4, Text: fmt.Sprintf("业务模块%d | APP-%03d | 2026-01-01至2026-12-31 | 有效", u, u)})
			}
		case f == 2:
			fname = "2026年应急演练日志.docx"
			units = append(units, crossUnit{Unit: 1, FileID: fid, FileName: fname, Text: "2026-02-15 DB-03 演练已取消，原因待补充说明。"})
			for u := 2; u <= unitsPerFile; u++ {
				units = append(units, crossUnit{Unit: u, FileID: fid, FileName: fname, Text: fmt.Sprintf("演练步骤记录 %d：网络链路与演练方案评审记录已完成归档。", u)})
			}
		default:
			fname = fmt.Sprintf("巡检报告_%02d.docx", f)
			slot := "月中"
			if f%2 == 1 {
				slot = "月末"
			}
			units = append(units,
				crossUnit{Unit: 1, FileID: fid, FileName: fname, Text: "系统例行巡检报告"},
				crossUnit{Unit: 2, FileID: fid, FileName: fname, Text: fmt.Sprintf("执行记录编号：REC-%03d | 巡检对象编号：机组甲 | %s巡检", f, slot)},
				crossUnit{Unit: 3, FileID: fid, FileName: fname, Text: fmt.Sprintf("巡检日期：%s | 到场时间：%s 09:00 | 离场时间：%s 16:00", dayStr, dayStr, dayStr)},
				crossUnit{Unit: 4, FileID: fid, FileName: fname, TableID: "t1", TableHeader: true, TableWidth: 3, Text: "检查项 | 指标值 | 状态"},
			)
			for u := 5; u <= unitsPerFile; u++ {
				units = append(units, crossUnit{
					Unit: u, FileID: fid, FileName: fname, TableID: "t1", TableWidth: 3,
					Text: fmt.Sprintf("监控项%d：节点%d CPU使用率 %d%%，内存使用率 %d%%，运行状态正常。", u, (u%8)+1, 20+(f+u)%40, 35+(f*3+u)%45),
				})
			}
		}

		profiles = append(profiles, buildFileProfile(M{"id": fid, "name": fname, "sha256": fmt.Sprintf("sha-%02d", f)}, units))
	}
	return profiles
}

func BenchmarkCrossScreen17Files(b *testing.B) {
	// Pre-build raw inputs so benchmark measures full buildFileProfile + screenDeliveryPairs (136 pairs, ~1,190 units).
	sample := buildSyntheticDossier(17, 70)
	files := make([]M, len(sample))
	units := make([][]crossUnit, len(sample))
	for i, p := range sample {
		files[i] = M{"id": p.FileID, "name": p.FileName, "sha256": p.SHA256}
		units[i] = p.Units
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		profs := make([]fileFactProfile, len(files))
		for j := range files {
			profs[j] = buildFileProfile(files[j], units[j])
		}
		res := screenDeliveryPairs(profs)
		if res.ComparedPairs != 136 {
			b.Fatalf("unexpected compared pairs: %d", res.ComparedPairs)
		}
	}
}

func BenchmarkCrossScreen50Files(b *testing.B) {
	// 50 files -> 1,225 pairs, ~3,500 units.
	sample := buildSyntheticDossier(50, 70)
	files := make([]M, len(sample))
	units := make([][]crossUnit, len(sample))
	for i, p := range sample {
		files[i] = M{"id": p.FileID, "name": p.FileName, "sha256": p.SHA256}
		units[i] = p.Units
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		profs := make([]fileFactProfile, len(files))
		for j := range files {
			profs[j] = buildFileProfile(files[j], units[j])
		}
		res := screenDeliveryPairs(profs)
		if res.ComparedPairs != 1225 {
			b.Fatalf("unexpected compared pairs: %d", res.ComparedPairs)
		}
	}
}

// TestCrossScreenAll24PermutationsShuffle reproduces Codex X1 across ALL 24 (4!)
// permutations of [f0, f1, f2, f3], rebuilding passages, reviewFacts, and
// evidenceIndex AFTER shuffling file order, and proves identical
// expired_alias_ambiguity + 3-file locators + anti-silent-pass downgrade in all 24 orders.
func TestCrossScreenAll24PermutationsShuffle(t *testing.T) {
	type fileSpec struct {
		file M
		segs []M
	}
	baseSpecs := []fileSpec{
		{
			file: M{"id": "f0", "snapshot_file_id": "f0", "name": "系统资产台账.xlsx", "purpose": "delivery", "sha256": "sha-f0", "parse_version_id": "pv-f0", "parse_status": "parsed", "checkbox_state": "complete"},
			segs: []M{
				{"id": "f0-s1", "locator_type": "docx_paragraph", "locator_label": "第1段", "text": "有效期2025年"},
				{"id": "f0-s2", "locator_type": "docx_paragraph", "locator_label": "第2段", "text": "核心库=DB-03"},
			},
		},
		{
			file: M{"id": "f1", "snapshot_file_id": "f1", "name": "2026年运维总结.docx", "purpose": "delivery", "sha256": "sha-f1", "parse_version_id": "pv-f1", "parse_status": "parsed", "checkbox_state": "complete"},
			segs: []M{
				{"id": "f1-s1", "locator_type": "docx_paragraph", "locator_label": "第1段", "text": "2026年Q1 核心库已完成应急演练"},
			},
		},
		{
			file: M{"id": "f2", "snapshot_file_id": "f2", "name": "2026年演练记录.docx", "purpose": "delivery", "sha256": "sha-f2", "parse_version_id": "pv-f2", "parse_status": "parsed", "checkbox_state": "complete"},
			segs: []M{
				{"id": "f2-s1", "locator_type": "docx_paragraph", "locator_label": "第1段", "text": "2026-02-15 DB-03 应急演练已完成"},
			},
		},
		{
			file: M{"id": "f3", "snapshot_file_id": "f3", "name": "其他辅助说明.docx", "purpose": "delivery", "sha256": "sha-f3", "parse_version_id": "pv-f3", "parse_status": "parsed", "checkbox_state": "complete"},
			segs: []M{
				{"id": "f3-s1", "locator_type": "docx_paragraph", "locator_label": "第1段", "text": "背景说明一：常规工作流程概览。"},
				{"id": "f3-s2", "locator_type": "docx_paragraph", "locator_label": "第2段", "text": "背景说明二：值班排班原则。"},
				{"id": "f3-s3", "locator_type": "docx_paragraph", "locator_label": "第3段", "text": "背景说明三：文档归档规范。"},
			},
		},
	}

	var perms [][]int
	var gen func(cur []int, used [4]bool)
	gen = func(cur []int, used [4]bool) {
		if len(cur) == 4 {
			cp := append([]int(nil), cur...)
			perms = append(perms, cp)
			return
		}
		for i := 0; i < 4; i++ {
			if !used[i] {
				used[i] = true
				gen(append(cur, i), used)
				used[i] = false
			}
		}
	}
	gen(nil, [4]bool{})
	if len(perms) != 24 {
		t.Fatalf("expected 24 permutations, got %d", len(perms))
	}

	point := M{"id": "p-contra", "builtin": "contradiction", "category": "contradiction", "title": "跨材料矛盾核验"}
	for _, perm := range perms {
		orderTag := fmt.Sprintf("%d%d%d%d", perm[0], perm[1], perm[2], perm[3])
		var files []M
		var passages []passage
		var facts []reviewFact
		offset := 0
		for _, idx := range perm {
			spec := baseSpecs[idx]
			files = append(files, spec.file)
			for _, seg := range spec.segs {
				p := passage{file: spec.file, seg: seg, text: str(seg, "text"), layered: true}
				passages = append(passages, p)
				facts = append(facts, reviewFact{offset: offset, original: p, summary: p.text})
				offset++
			}
		}
		set := evidenceSet{
			passages:    passages,
			files:       files,
			reviewFacts: facts,
			fileBatch:   true,
		}
		set.index = buildEvidenceIndex(set, nil)
		cs := runCrossScreenForSet(&set)
		if cs == nil {
			t.Fatalf("order %s: nil crossScreenResult", orderTag)
		}
		if cs.TotalPairs != 6 || cs.ComparedPairs != 6 {
			t.Fatalf("order %s: expected 6/6 pairs, got %d/%d", orderTag, cs.ComparedPairs, cs.TotalPairs)
		}
		if !cs.BlocksSilentPass || !cs.ManualReviewRequired {
			t.Fatalf("order %s: expected BlocksSilentPass & ManualReviewRequired", orderTag)
		}
		if len(cs.Obligations.Matches) != 0 {
			t.Fatalf("order %s: expired alias must NEVER match, got %+v", orderTag, cs.Obligations.Matches)
		}
		if len(cs.Obligations.AmbiguousBridges) != 1 {
			t.Fatalf("order %s: expected 1 expired_alias_ambiguity bridge, got %+v", orderTag, cs.Obligations.AmbiguousBridges)
		}
		ab := cs.Obligations.AmbiguousBridges[0]
		if ab.Kind != "expired_alias_ambiguity" || ab.Verdict != "doubt" {
			t.Fatalf("order %s: expected expired_alias_ambiguity/doubt, got %+v", orderTag, ab)
		}
		if len(ab.Chain) != 3 {
			t.Fatalf("order %s: expected 3-file chain, got %+v", orderTag, ab.Chain)
		}
		wantFiles := []string{"f1", "f0", "f2"}
		wantLocs := []string{"第1段", "第2段", "第1段"}
		for hi := 0; hi < 3; hi++ {
			u := ab.Chain[hi]
			if u.FileID != wantFiles[hi] || u.Locator != wantLocs[hi] {
				t.Fatalf("order %s hop %d: got (%s, %s), want (%s, %s)", orderTag, hi, u.FileID, u.Locator, wantFiles[hi], wantLocs[hi])
			}
			if u.Unit < 1 || u.Unit > len(set.reviewFacts) {
				t.Fatalf("order %s hop %d: invalid global unit %d", orderTag, hi, u.Unit)
			}
			rf := set.reviewFacts[u.Unit-1].original
			if str(rf.file, "id") != wantFiles[hi] || str(rf.seg, "locator_label") != wantLocs[hi] {
				t.Fatalf("order %s hop %d: global unit %d points to (%s, %s), want (%s, %s)",
					orderTag, hi, u.Unit, str(rf.file, "id"), str(rf.seg, "locator_label"), wantFiles[hi], wantLocs[hi])
			}
		}
		// Anti-silent-pass gate on mock pass must downgrade to doubt in every single permutation!
		row := M{"point_id": "p-contra", "verdict": "pass", "reason": "mock pass"}
		gated := applyCrossScreenAntiSilentPass(point, row, set)
		if str(gated, "verdict") != "doubt" {
			t.Fatalf("order %s: expected contradiction mock pass downgraded to doubt, got %+v", orderTag, gated)
		}
		// Verify bridge_evidence in crossScreenSummary carries all 3 hops with locators and neutral label.
		summary := crossScreenSummary(*cs)
		be := maps(summary["bridge_evidence"])
		if len(be) != 1 {
			t.Fatalf("order %s: expected 1 bridge_evidence entry, got %+v", orderTag, be)
		}
		if str(be[0], "label") != "别名映射有效期待核" {
			t.Fatalf("order %s: expected neutral expired_alias_ambiguity label 别名映射有效期待核, got %q", orderTag, str(be[0], "label"))
		}
		hops := maps(be[0]["hops"])
		if len(hops) != 3 || str(hops[0], "file_id") != "f1" || str(hops[1], "file_id") != "f0" || str(hops[2], "file_id") != "f2" {
			t.Fatalf("order %s: expected 3-file hops [f1, f0, f2], got %+v", orderTag, hops)
		}
	}
}

// TestCrossScreenNormTextHashPreservesBusinessSymbols proves Codex X3b:
// checkboxes, decimal points, signs, and comparisons are preserved so opposing
// documents NEVER falsely collide as dup_reformatted_copy or dup_near_copy,
// while genuine renamed/reformatted copies STILL match dup_reformatted_copy.
func TestCrossScreenNormTextHashPreservesBusinessSymbols(t *testing.T) {
	boilerplate := "2026年3月核心业务系统例行运维巡检报告\n巡检对象：核心交易集群 | 巡检日期：2026-03-15 | 执行记录编号：REC-2026-0315\n" +
		"机房温湿度监测正常，UPS供电稳定，网络双链路切换测试正常，数据库主备同步延迟小于5毫秒，备份任务完整归档。\n结论项："

	cases := []struct {
		name  string
		textA string
		textB string
	}{
		{
			name:  "short_checkbox_flip",
			textA: "☑合格 □不合格",
			textB: "□合格 ☑不合格",
		},
		{
			name:  "long_checkbox_flip",
			textA: boilerplate + "☑合格 □不合格",
			textB: boilerplate + "□合格 ☑不合格",
		},
		{
			name:  "short_decimal_difference",
			textA: "响应1.5小时",
			textB: "响应15小时",
		},
		{
			name:  "long_decimal_difference",
			textA: boilerplate + "响应1.5小时",
			textB: boilerplate + "响应15小时",
		},
		{
			name:  "short_sign_difference",
			textA: "+15%",
			textB: "-15%",
		},
		{
			name:  "long_sign_difference",
			textA: boilerplate + "负载同比变化+15%",
			textB: boilerplate + "负载同比变化-15%",
		},
		{
			name:  "comparison_operator_difference",
			textA: boilerplate + "可用率>=99.9%",
			textB: boilerplate + "可用率<99.9%",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pA := buildFileProfile(M{"id": "fa", "name": "报告A.docx", "sha256": "sha-a"}, []crossUnit{{Unit: 1, FileID: "fa", Text: tc.textA}})
			pB := buildFileProfile(M{"id": "fb", "name": "报告B.docx", "sha256": "sha-b"}, []crossUnit{{Unit: 1, FileID: "fb", Text: tc.textB}})
			if pA.NormTextHash == pB.NormTextHash {
				t.Fatalf("%s: NormTextHash must NOT collide (%q vs %q)", tc.name, tc.textA, tc.textB)
			}
			res := screenDeliveryPairs([]fileFactProfile{pA, pB})
			if len(res.DuplicateClusters) != 0 {
				t.Fatalf("%s: semantically opposing docs must NOT be clustered as duplicates: %+v", tc.name, res.DuplicateClusters)
			}
		})
	}

	// Genuine renamed/reformatted copy MUST still match dup_reformatted_copy!
	orig := "2026年3月机房例行巡检报告：巡检日期 2026-03-15，执行记录编号 INS-03，机房温湿度与存储阵列运行正常，无异常。"
	reformatted := "2026年3月 机房例行巡检报告；巡检日期：2026-03-15\n执行记录编号：INS-03  “机房温湿度与存储阵列运行正常”！无异常"
	pOrig := buildFileProfile(M{"id": "r1", "name": "原件.docx", "sha256": "sha-r1"}, []crossUnit{{Unit: 1, FileID: "r1", Text: orig}})
	pCopy := buildFileProfile(M{"id": "r2", "name": "重命名导出.pdf", "sha256": "sha-r2"}, []crossUnit{{Unit: 1, FileID: "r2", Text: reformatted}})
	resCopy := screenDeliveryPairs([]fileFactProfile{pOrig, pCopy})
	if len(resCopy.DuplicateClusters) != 1 || resCopy.DuplicateClusters[0].Kind != "dup_reformatted_copy" {
		t.Fatalf("genuine renamed/reformatted copy must still match dup_reformatted_copy, got %+v", resCopy.DuplicateClusters)
	}
}

// TestCrossScreenSameDayAMPMInspectionsNotMerged proves Codex X4c:
// same-day AM and PM inspections with distinct record/ticket IDs must NOT merge
// into family_duplicate_period, while same-ID duplicates still trigger it.
func TestCrossScreenSameDayAMPMInspectionsNotMerged(t *testing.T) {
	am := makeMonthlyInspectionProfile("am", "20260315_上午巡检.docx", "sha-am", "REC-20260315-AM", "2026-03-15", "上午", "机组甲", "24%", "45%", "无", false, "09:00", "11:30")
	pm := makeMonthlyInspectionProfile("pm", "20260315_下午巡检.docx", "sha-pm", "REC-20260315-PM", "2026-03-15", "下午", "机组甲", "31%", "52%", "无", false, "14:00", "16:30")

	res := screenDeliveryPairs([]fileFactProfile{am, pm})
	if len(res.DuplicateClusters) != 0 {
		t.Fatalf("distinct AM/PM inspections must not be flagged as duplicate cluster: %+v", res.DuplicateClusters)
	}
	if len(res.Families) != 1 || res.Families[0].Classification != "normal_multi_period" {
		t.Fatalf("same-day AM/PM inspections with distinct IDs must NOT merge into family_duplicate_period, got %+v", res.Families)
	}
	if res.BlocksSilentPass {
		t.Fatalf("distinct same-day AM/PM inspections must not block pass: %+v", res.Reasons)
	}

	// Even without explicit 上午/下午 text, disjoint clock windows + distinct record IDs stay separate.
	s1 := makeMonthlyInspectionProfile("s1", "20260315_班次1.docx", "sha-s1", "REC-0315-1", "2026-03-15", "例行", "机组甲", "22%", "44%", "无", false, "09:00", "11:00")
	s2 := makeMonthlyInspectionProfile("s2", "20260315_班次2.docx", "sha-s2", "REC-0315-2", "2026-03-15", "例行", "机组甲", "35%", "58%", "无", false, "14:00", "16:00")
	resDisjoint := screenDeliveryPairs([]fileFactProfile{s1, s2})
	if len(resDisjoint.Families) != 1 || resDisjoint.Families[0].Classification != "normal_multi_period" {
		t.Fatalf("disjoint same-day clock sessions with distinct IDs must not merge into family_duplicate_period, got %+v", resDisjoint.Families)
	}

	// Same record ID across AM/PM MUST still trigger family_duplicate_period!
	dupAM := makeMonthlyInspectionProfile("dam", "20260315_上午.docx", "sha-dam", "REC-SAME", "2026-03-15", "上午", "机组甲", "24%", "45%", "无", false, "09:00", "11:30")
	dupPM := makeMonthlyInspectionProfile("dpm", "20260315_下午.docx", "sha-dpm", "REC-SAME", "2026-03-15", "下午", "机组甲", "31%", "52%", "无", false, "14:00", "16:30")
	resSameID := screenDeliveryPairs([]fileFactProfile{dupAM, dupPM})
	if len(resSameID.Families) != 1 || resSameID.Families[0].Classification != "family_duplicate_period" {
		t.Fatalf("shared record ID must still trigger family_duplicate_period, got %+v", resSameID.Families)
	}
}

// TestCrossScreenRemoteInspectionClockInversionGuard proves Codex X4d:
// remote/online inspections do NOT trigger false on-site arrival clock-inversion
// alerts, while genuine on-site arrival-after-inspection STILL triggers it.
func TestCrossScreenRemoteInspectionClockInversionGuard(t *testing.T) {
	makeClockReport := func(id, name, mode, dateStr, inspectTime, arrivalTime, departTime string) fileFactProfile {
		units := []crossUnit{
			{Unit: 1, FileID: id, FileName: name, Locator: "第1段", Text: mode + "报告"},
			{Unit: 2, FileID: id, FileName: name, Locator: "第2段", Text: "执行记录编号：REC-" + id + " | 巡检对象编号：机组甲 | 巡检方式：" + mode},
			{Unit: 3, FileID: id, FileName: name, Locator: "第3段", Text: fmt.Sprintf("巡检时间：%s %s | 到场时间：%s %s | 离场时间：%s %s", dateStr, inspectTime, dateStr, arrivalTime, dateStr, departTime)},
			{Unit: 4, FileID: id, FileName: name, Locator: "第4段", Text: "本次巡检结论：运行正常。"},
		}
		return buildFileProfile(M{"id": id, "name": name, "sha256": "sha-" + id}, units)
	}

	// Remote inspections (远程巡检 / 线上巡检): inspect 08:30 before arrival 09:00 must NOT false-alert.
	r1 := makeClockReport("rem1", "2026年1月远程巡检报告.docx", "远程巡检", "2026-01-15", "08:30", "09:00", "11:00")
	r2 := makeClockReport("rem2", "2026年2月线上巡检报告.docx", "线上巡检", "2026-02-15", "08:40", "09:15", "11:30")
	resRemote := screenDeliveryPairs([]fileFactProfile{r1, r2})
	if len(resRemote.Families) != 1 || resRemote.Families[0].Classification != "normal_multi_period" || len(resRemote.Families[0].Outliers) != 0 {
		t.Fatalf("remote inspections must NOT trigger false clock_inversion, got %+v", resRemote.Families)
	}
	if resRemote.BlocksSilentPass {
		t.Fatalf("clean remote inspections must not block pass: %+v", resRemote.Reasons)
	}

	// Genuine on-site inspection (到场时间 09:30 晚于 巡检时间 09:00) MUST STILL trigger clock_inversion!
	o1 := makeClockReport("ons1", "2026年1月现场巡检报告.docx", "现场巡检", "2026-01-15", "09:30", "09:00", "11:30")
	o2 := makeClockReport("ons2", "2026年2月现场巡检报告.docx", "现场巡检", "2026-02-15", "09:00", "09:30", "11:30")
	resOnsite := screenDeliveryPairs([]fileFactProfile{o1, o2})
	if len(resOnsite.Families) != 1 || resOnsite.Families[0].Classification != "family_outlier" || len(resOnsite.Families[0].Outliers) != 1 {
		t.Fatalf("genuine on-site arrival-after-inspection must trigger clock_inversion outlier, got %+v", resOnsite.Families)
	}
	if resOnsite.Families[0].Outliers[0].Kind != "clock_inversion" || !resOnsite.BlocksSilentPass {
		t.Fatalf("unexpected onsite clock_inversion outlier: %+v", resOnsite.Families[0].Outliers)
	}
}

// TestCrossScreenSummaryBridgeEvidenceHops proves X6a backend payload:
// every bridge_evidence item in crossScreenSummary includes ordered hops[] covering
// source -> intermediate alias/inventory -> target with verbatim locators & quotes.
func TestCrossScreenSummaryBridgeEvidenceHops(t *testing.T) {
	pA := buildFileProfile(
		M{"id": "fileA", "name": "运维总结.docx", "sha256": "sha-a"},
		[]crossUnit{{Unit: 1, FileID: "fileA", FileName: "运维总结.docx", Locator: "第1段", Text: "2026年Q1 核心库已完成应急演练。"}},
	)
	pB := buildFileProfile(
		M{"id": "fileB", "name": "系统资产台账.xlsx", "sha256": "sha-b"},
		[]crossUnit{{Unit: 2, FileID: "fileB", FileName: "系统资产台账.xlsx", Locator: "表1 第2行", Text: "核心库=DB-03，有效期2026年"}},
	)
	pC := buildFileProfile(
		M{"id": "fileC", "name": "演练记录.docx", "sha256": "sha-c"},
		[]crossUnit{{Unit: 3, FileID: "fileC", FileName: "演练记录.docx", Locator: "第3段", Text: "2026-02-15 DB-03 演练已取消。"}},
	)

	res := screenDeliveryPairs([]fileFactProfile{pA, pB, pC})
	summary := crossScreenSummary(res)
	be := maps(summary["bridge_evidence"])
	if len(be) != 1 {
		t.Fatalf("expected 1 bridge_evidence entry, got %+v", be)
	}
	entry := be[0]
	if str(entry, "id") == "" || str(entry, "label") == "" || str(entry, "from_file_id") != "fileA" || str(entry, "to_file_id") != "fileC" || str(entry, "status") != "conflict" {
		t.Fatalf("unexpected bridge_evidence top fields: %+v", entry)
	}
	hops := maps(entry["hops"])
	if len(hops) != 3 {
		t.Fatalf("expected 3 hops [source -> alias -> target], got %+v", hops)
	}
	want := []struct{ id, loc, role string }{
		{"fileA", "第1段", "source"},
		{"fileB", "表1 第2行", "alias"},
		{"fileC", "第3段", "target"},
	}
	for i, w := range want {
		if str(hops[i], "file_id") != w.id || str(hops[i], "locator_label") != w.loc || str(hops[i], "role") != w.role || str(hops[i], "quote") == "" {
			t.Fatalf("hop %d mismatch: got %+v, want %+v", i, hops[i], w)
		}
	}
}

// TestCrossScreenPerVisitRemoteOnsiteClockScoping proves REV-X4:
// remote vs onsite inspection modes are strictly scoped per visit so remote visits
// NEVER suppress clock-inversion detection on onsite visits in mixed files, while
// remote/conflicting/unseparated ambiguous cases remain conservative (0 false alarms).
func TestCrossScreenPerVisitRemoteOnsiteClockScoping(t *testing.T) {
	makeClockRow := func(month int) string {
		return strings.ReplaceAll(visitClockRow, "1 月 15 日", fmt.Sprintf("%d 月 15 日", month))
	}

	// 1. All 6 multi-visit masks across both "巡检方式：远程/现场巡检" and "服务方式：线上/现场巡检".
	modePairs := []struct {
		tag    string
		remote string
		onsite string
	}{
		{"patrol_remote_onsite", "巡检方式：远程巡检", "巡检方式：现场巡检"},
		{"service_online_onsite", "服务方式：线上巡检", "服务方式：现场巡检"},
		{"phone_doorstep", "巡检方式：电话巡检", "服务方式：上门巡检"},
		{"offsite_field_with_tel", "巡检方式：非现场巡检", "服务方式：实地巡检 | 联系电话：13800138000"},
	}
	masks := []struct {
		mask       string
		wantInv    int
		wantRemote bool
	}{
		{"LLLLLLLLLLLL", 12, false}, // all onsite
		{"RRRRRRRRRRRR", 0, true},   // all remote
		{"RRRRLLLLLLLL", 8, false},  // remote-first (4 remote + 8 onsite)
		{"LLLLLLLLRRRR", 8, false},  // onsite-first (8 onsite + 4 remote)
		{"LRLRLRLRLRLR", 6, false},  // interleaved (onsite-first 6+6)
		{"RLRLRLRLRLRL", 6, false},  // interleaved (remote-first 6+6)
	}

	for _, mp := range modePairs {
		for _, tc := range masks {
			t.Run(mp.tag+"/"+tc.mask, func(t *testing.T) {
				var units []crossUnit
				unitNo := 0
				add := func(txt string) {
					unitNo++
					units = append(units, crossUnit{
						Unit:     unitNo,
						FileID:   "f0",
						FileName: "系统维护.doc",
						Locator:  fmt.Sprintf("第%d行", unitNo),
						Text:     txt,
					})
				}
				for i, mark := range tc.mask {
					add(visitClockTitle)
					if mark == 'R' {
						add(mp.remote)
					} else {
						add(mp.onsite)
					}
					add(makeClockRow(i + 1))
				}
				prof := buildFileProfile(M{"id": "f0", "name": "系统维护.doc", "sha256": "sha-f0"}, units)
				if prof.IsRemote != tc.wantRemote {
					t.Fatalf("IsRemote got=%v want=%v", prof.IsRemote, tc.wantRemote)
				}
				if len(prof.Clocks) != len(tc.mask) {
					t.Fatalf("clocks len got=%d want=%d", len(prof.Clocks), len(tc.mask))
				}
				invCount := 0
				for i, ck := range prof.Clocks {
					wantClockUnit := (i + 1) * 3
					wantModeUnit := wantClockUnit - 1
					isOnsite := tc.mask[i] == 'L'
					if ck.Unit != wantClockUnit || ck.ModeUnit != wantModeUnit {
						t.Fatalf("visit %d: unit=%d modeUnit=%d, want unit=%d modeUnit=%d", i+1, ck.Unit, ck.ModeUnit, wantClockUnit, wantModeUnit)
					}
					if ck.Inverted != isOnsite {
						t.Fatalf("visit %d (mark=%c): Inverted=%v want=%v (Remote=%v Mode=%s)", i+1, tc.mask[i], ck.Inverted, isOnsite, ck.Remote, ck.Mode)
					}
					if ck.Remote == isOnsite {
						t.Fatalf("visit %d (mark=%c): Remote=%v contradicts mark", i+1, tc.mask[i], ck.Remote)
					}
					if ck.Inverted {
						invCount++
					}
				}
				if invCount != tc.wantInv {
					t.Fatalf("inverted count got=%d want=%d", invCount, tc.wantInv)
				}
			})
		}
	}

	// 2. No explicit visit header boundary cases & conservative edge cases.
	edgeCases := []struct {
		name       string
		fileName   string
		rows       []string
		wantInv    int
		wantRemote bool
	}{
		{
			name:     "no_headers_alternating_mode_and_clock",
			fileName: "系统维护.doc",
			rows: []string{
				"巡检方式：远程巡检", makeClockRow(1),
				"巡检方式：现场巡检", makeClockRow(2),
				"服务方式：线上巡检", makeClockRow(3),
				"服务方式：现场巡检", makeClockRow(4),
			},
			wantInv:    2,
			wantRemote: false,
		},
		{
			name:     "no_headers_single_visit_remote_before_clock",
			fileName: "巡检记录.docx",
			rows: []string{
				"巡检方式：远程巡检",
				makeClockRow(1),
			},
			wantInv:    0,
			wantRemote: true,
		},
		{
			name:     "no_headers_single_visit_remote_after_clock",
			fileName: "巡检记录.docx",
			rows: []string{
				makeClockRow(1),
				"备注：本次为远程巡检",
			},
			wantInv:    0,
			wantRemote: true,
		},
		{
			name:     "no_headers_remote_table_multiple_rows",
			fileName: "巡检记录.docx",
			rows: []string{
				"巡检方式：远程巡检",
				makeClockRow(1),
				makeClockRow(2),
				makeClockRow(3),
			},
			wantInv:    0,
			wantRemote: true,
		},
		{
			name:     "no_headers_ambiguous_sandwiched_remote_conservative",
			fileName: "系统维护.doc",
			rows: []string{
				makeClockRow(1),
				"巡检方式：远程巡检",
				makeClockRow(2),
			},
			wantInv:    0,
			wantRemote: false,
		},
		{
			name:     "same_visit_conflicting_remote_and_onsite_conservative",
			fileName: "系统维护.doc",
			rows: []string{
				visitClockTitle,
				"巡检方式：远程巡检",
				"巡检方式：现场巡检",
				makeClockRow(1),
			},
			wantInv:    0,
			wantRemote: false,
		},
		{
			name:     "same_unit_conflicting_remote_and_onsite_conservative",
			fileName: "系统维护.doc",
			rows: []string{
				visitClockTitle,
				"巡检方式：远程巡检/现场巡检",
				makeClockRow(1),
			},
			wantInv:    0,
			wantRemote: false,
		},
		{
			name:     "same_unit_mode_and_clock_mixed",
			fileName: "系统维护.doc",
			rows: []string{
				"本次远程巡检 | " + makeClockRow(1),
				"本次现场巡检 | " + makeClockRow(2),
				"本次线上巡检 | " + makeClockRow(3),
				"本次现场巡检 | " + makeClockRow(4),
			},
			wantInv:    2,
			wantRemote: false,
		},
		{
			name:     "record_id_separated_with_trailing_mode",
			fileName: "系统维护.doc",
			rows: []string{
				"执行记录编号：REC-01",
				makeClockRow(1),
				"巡检方式：远程巡检",
				"执行记录编号：REC-02",
				"巡检方式：现场巡检",
				makeClockRow(2),
			},
			wantInv:    1,
			wantRemote: false,
		},
		{
			name:     "automatic_visit_does_not_suppress_manual_onsite_visit",
			fileName: "系统维护.doc",
			rows: []string{
				visitClockTitle,
				"本次巡检由系统自动执行",
				makeClockRow(1),
				visitClockTitle,
				"本次为现场人工巡检",
				makeClockRow(2),
			},
			wantInv:    1,
			wantRemote: false,
		},
		{
			name:     "checkbox_onsite_vs_remote_per_visit",
			fileName: "系统维护.doc",
			rows: []string{
				visitClockTitle,
				"巡检方式：□现场巡检 ☑远程巡检",
				makeClockRow(1),
				visitClockTitle,
				"巡检方式：☑现场巡检 □远程巡检",
				makeClockRow(2),
				visitClockTitle,
				"巡检方式：☑现场巡检 ☑远程巡检",
				makeClockRow(3),
			},
			wantInv:    1,
			wantRemote: false,
		},
	}

	for _, tc := range edgeCases {
		t.Run(tc.name, func(t *testing.T) {
			units := make([]crossUnit, 0, len(tc.rows))
			for i, r := range tc.rows {
				units = append(units, crossUnit{
					Unit:     i + 1,
					FileID:   "fe",
					FileName: tc.fileName,
					Locator:  fmt.Sprintf("第%d行", i+1),
					Text:     r,
				})
			}
			prof := buildFileProfile(M{"id": "fe", "name": tc.fileName, "sha256": "sha-fe"}, units)
			inv := 0
			for _, ck := range prof.Clocks {
				if ck.Inverted {
					inv++
				}
			}
			if inv != tc.wantInv || prof.IsRemote != tc.wantRemote {
				t.Fatalf("%s: got inverted=%d IsRemote=%v, want inverted=%d IsRemote=%v (clocks=%+v)",
					tc.name, inv, prof.IsRemote, tc.wantInv, tc.wantRemote, prof.Clocks)
			}
		})
	}

	// 3. Downstream family diff matrix binds each onsite outlier to its exact same-visit clock + mode unit.
	makeMixedFile := func(id, name string, year int, mask string) fileFactProfile {
		var units []crossUnit
		u := 0
		add := func(txt string) {
			u++
			units = append(units, crossUnit{Unit: u, FileID: id, FileName: name, Locator: fmt.Sprintf("第%d行", u), Text: txt})
		}
		for i, mark := range mask {
			add(visitClockTitle)
			if mark == 'R' {
				add("巡检方式：远程巡检")
			} else {
				add("巡检方式：现场巡检")
			}
			row := strings.ReplaceAll(makeClockRow(i+1), "2026", fmt.Sprintf("%d", year))
			add(row)
		}
		return buildFileProfile(M{"id": id, "name": name, "sha256": "sha-" + id}, units)
	}
	fMixed := makeMixedFile("f-mix", "2026年系统维护.doc", 2026, "RRRRLLLLLLLL")
	fClean := makeMixedFile("f-clean", "2025年系统维护.doc", 2025, "RRRRRRRRRRRR")
	res := screenDeliveryPairs([]fileFactProfile{fMixed, fClean})
	if len(res.Families) != 1 || res.Families[0].Classification != "family_outlier" || !res.BlocksSilentPass {
		t.Fatalf("expected mixed file in template family to surface family_outlier, got %+v", res.Families)
	}
	outliers := res.Families[0].Outliers
	if len(outliers) != 8 {
		t.Fatalf("expected exactly 8 onsite clock_inversion outliers (0 remote), got %d: %+v", len(outliers), outliers)
	}
	for i, o := range outliers {
		wantClockUnit := (i + 5) * 3 // visits 5..12
		wantModeUnit := wantClockUnit - 1
		if o.FileID != "f-mix" || o.Kind != "clock_inversion" || o.Unit.Unit != wantClockUnit {
			t.Fatalf("outlier %d mismatch: got %+v, want unit=%d", i, o, wantClockUnit)
		}
		if o.ModeUnit == nil || o.ModeUnit.Unit != wantModeUnit || !strings.Contains(o.ModeUnit.Quote, "现场巡检") {
			t.Fatalf("outlier %d missing same-visit onsite ModeUnit (%d): got %+v", i, wantModeUnit, o.ModeUnit)
		}
	}
	// Mandatory units must include ONLY the 8 onsite clock + mode pairs (16 units), zero remote units (<= 12).
	if len(res.Families[0].MandatoryUnits) != 16 {
		t.Fatalf("expected 16 mandatory units (8 onsite clock + 8 same-visit mode), got %d: %+v", len(res.Families[0].MandatoryUnits), res.Families[0].MandatoryUnits)
	}
	for _, mu := range res.Families[0].MandatoryUnits {
		if mu.FileID != "f-mix" || mu.Unit <= 12 {
			t.Fatalf("remote or non-outlier unit leaked into MandatoryUnits: %+v", mu)
		}
	}
}

func TestCrossScreenNormalizeForFingerprintControlAndASCIIParity(t *testing.T) {
	// 1. Exhaustive 128-ASCII parity against reference unicode.IsSpace/IsPunct/IsSymbol.
	refNorm := func(b byte) (rune, bool) {
		r := rune(b)
		if r >= 'A' && r <= 'Z' {
			r = r - 'A' + 'a'
		}
		if isPreservedBusinessSymbol(r) {
			return r, true
		}
		if b == '\t' || b == '\n' || b == '\v' || b == '\f' || b == '\r' || b == ' ' {
			return 0, false
		}
		if (b >= '!' && b <= '/') || (b >= ':' && b <= '@') || (b >= '[' && b <= '`') || (b >= '{' && b <= '~') {
			return 0, false
		}
		return r, true
	}
	for b := 0; b < 128; b++ {
		s := string([]byte{byte(b)})
		got := normalizeForFingerprint(s, nil)
		wantR, keep := refNorm(byte(b))
		if !keep {
			if len(got) != 0 {
				t.Fatalf("ASCII 0x%02x: got %q, want stripped", b, string(got))
			}
		} else {
			if len(got) != 1 || got[0] != wantR {
				t.Fatalf("ASCII 0x%02x: got %q, want %q", b, string(got), string(wantR))
			}
		}
	}

	// 2. Non-whitespace control bytes must NEVER merge separated numbers into false dup_reformatted_copy.
	for _, c := range []rune{0x00, 0x07, 0x08, 0x0E, 0x1B, 0x1C, 0x1D, 0x1E, 0x1F, 0x7F} {
		a := "维护响应1" + string(c) + "5小时"
		b := "维护响应15小时"
		pa := buildFileProfile(M{"id": "fa", "name": "a.txt", "sha256": "sa"}, []crossUnit{{Unit: 1, FileID: "fa", Text: a}})
		pb := buildFileProfile(M{"id": "fb", "name": "b.txt", "sha256": "sb"}, []crossUnit{{Unit: 1, FileID: "fb", Text: b}})
		res := screenDeliveryPairs([]fileFactProfile{pa, pb})
		if pa.NormTextHash == pb.NormTextHash || len(res.DuplicateClusters) > 0 {
			t.Fatalf("control rune %U collapsed %q into %q: hashEqual=%v dups=%+v",
				c, string(normalizeForFingerprint(a, nil)), string(normalizeForFingerprint(b, nil)),
				pa.NormTextHash == pb.NormTextHash, res.DuplicateClusters)
		}
	}

	// 3. Whitespace layout separators still normalize identically (legitimate reformatted copy detection intact).
	pa := buildFileProfile(M{"id": "fa", "name": "a.txt", "sha256": "sa"}, []crossUnit{{Unit: 1, FileID: "fa", Text: "维护响应\t15\r\n小时"}})
	pb := buildFileProfile(M{"id": "fb", "name": "b.txt", "sha256": "sb"}, []crossUnit{{Unit: 1, FileID: "fb", Text: "维护响应 15 小时"}})
	if pa.NormTextHash != pb.NormTextHash {
		t.Fatalf("whitespace-only formatting difference failed to match NormTextHash")
	}
}
