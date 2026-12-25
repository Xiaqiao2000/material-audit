package main

import (
	"os"
	"sort"
	"strings"
	"unicode/utf8"
)

const (
	fileBatchVersion          = 1
	fileBatchMaxFilesPerBatch = 2
	fileBatchStandardGroups   = 16
	fileBatchStreamGroups     = 10
	fileBatchMaxGroupUnits    = 12
	fileBatchMaxGroupRunes    = 1800
	fileBatchMaxInputRunes    = 21000
	fileBatchStreamCapTokens  = 16384
	fileBatchStreamHeadroom   = 0.55
)

var mandatoryBatchRules = []string{"completeness", "timeline", "contradiction", "scope"}

// fileBatchReview reports whether a frozen audit snapshot uses the v6 additive
// file-batch engine (leaving v1-v6/LAYER/SHARE snapshots untouched).
func fileBatchReview(b M) bool {
	return sharedEvidenceReview(b) && num(b, "file_batch_version", 0) == fileBatchVersion
}

// fileBatchEnabledFromEnv reads AUDIT_FILE_BATCH (default enabled for new v6
// audits; set to "0" or "false" for instant rollback).
func fileBatchEnabledFromEnv() bool {
	v := strings.TrimSpace(strings.ToLower(os.Getenv("AUDIT_FILE_BATCH")))
	return v != "0" && v != "false" && v != "off" && v != "no"
}

// fileBatchMaxGroups enforces <=16 groups on standard models and <=10 on stream.
func fileBatchMaxGroups(model M) int {
	capGroups := fileBatchStandardGroups
	if str(model, "text_protocol") == textStream {
		capGroups = fileBatchStreamGroups
	}
	byOutput := max(1, (fileBatchOutputBudget(model)-200)/80)
	return min(capGroups, byOutput)
}

// fileBatchOutputBudget computes effective output capacity, using adaptive
// thinking headroom 0.55 * min(tokens, 16384) on stream instead of double halving.
func fileBatchOutputBudget(model M) int {
	tokens := num(model, "max_tokens", 1600)
	if str(model, "text_protocol") == textStream {
		capped := min(tokens, fileBatchStreamCapTokens)
		return max(512, int(float64(capped)*fileBatchStreamHeadroom))
	}
	return max(512, tokens)
}

// fileBatchInputBudget bounds Stage-1 delivery batch input runes to
// min(21000, available*2/3), accounting for the stable [Rules + Contract Ledger]
// KV prefix and file inventory.
func fileBatchInputBudget(model M, prompt string, prefixRunes, inventoryRunes int) int {
	available := synthesisBudget(model, prompt) - prefixRunes - inventoryRunes - 512
	if available <= 0 {
		return 512
	}
	return min(fileBatchMaxInputRunes, max(512, available*2/3))
}

func activeDeliveryCount(files []M) int {
	archives := snapshotArchives(files)
	count := 0
	for _, f := range files {
		if archiveContainer(f, archives) {
			continue
		}
		count++
	}
	return count
}

func hasPendingTablesInSet(set evidenceSet) bool {
	if set.index != nil {
		for _, u := range set.index.units {
			if u.pending {
				return true
			}
		}
	}
	for _, g := range set.grids {
		if g != nil && g.issue != "" {
			return true
		}
	}
	return false
}

func hasManualFilesInSet(set evidenceSet) bool {
	for _, group := range [][]M{set.files, set.contracts} {
		for _, f := range group {
			if fileNeedsManualReview(f) {
				return true
			}
		}
	}
	return false
}

// shouldUseFileBatch returns false for clean short packages (<=4 deliveries,
// no aligned families, no pending tables, no manual-review files, and fits
// fullOriginalRequest), keeping them on the existing direct fast path with zero
// extra calls.
func shouldUseFileBatch(set evidenceSet, model M) bool {
	if len(set.files) == 0 || len(set.reviewFacts) == 0 {
		return false
	}
	if activeDeliveryCount(set.files) > 4 {
		return true
	}
	if set.index != nil && len(set.index.families) > 0 {
		return true
	}
	if hasPendingTablesInSet(set) || hasManualFilesInSet(set) {
		return true
	}
	// Check whether the package fits the existing fullOriginalRequest direct path.
	if set.index != nil {
		windows := groupWindows(set, model, compactGroupPrompt)
		loc := &sharedLocations{kinds: make([]string, len(set.index.units)), anchors: map[string][][3]int{}}
		if _, _, fits := fullOriginalRequest(set, model, windows, loc); fits {
			return false
		}
		return true
	}
	// Lightweight exact-equivalent check when index has not been materialized yet.
	limit := synthesisBudget(finalSynthesisModel(model), fullPointPrompt)
	totalRunes := 0
	for _, f := range set.reviewFacts {
		totalRunes += utf8.RuneCountInString(f.original.text)
	}
	output := num(model, "max_tokens", 1600)
	if str(model, "text_protocol") == textStream {
		output /= 2
	}
	approxGroups := max(1, (len(set.reviewFacts)+fileBatchMaxGroupUnits-1)/fileBatchMaxGroupUnits)
	if totalRunes > limit*3/4 || output < 1600+36*approxGroups+120+5*len(set.reviewFacts) {
		return true
	}
	return false
}

// deliveryFileRole classifies a delivery file into a coarse normalized role so
// only compact same-role delivery files can be paired in a 2-file batch.
func deliveryFileRole(file M) string {
	purpose := strings.ToLower(strings.TrimSpace(str(file, "purpose")))
	if purpose != "" && purpose != "delivery" && purpose != "material" {
		return purpose
	}
	name := strings.ToLower(str(file, "name"))
	switch {
	case containsAny(name, "巡检", "点检", "inspection", "patrol"):
		return "inspection"
	case containsAny(name, "评分", "考核", "打分", "score"):
		return "score"
	case containsAny(name, "总结", "汇总", "月报", "季报", "年报", "summary"):
		return "summary"
	case containsAny(name, "培训", "签到", "课件", "training"):
		return "training"
	case containsAny(name, "手册", "应急", "演练", "方案", "manual", "drill"):
		return "manual"
	case containsAny(name, "纪要", "会议", "meeting"):
		return "meeting"
	case containsAny(name, "台账", "清单", "inventory", "ledger"):
		return "inventory"
	default:
		return "general"
	}
}

func mandatoryRuleRank(p M) int {
	code := str(p, "builtin")
	if code == "" {
		code = str(p, "code")
	}
	for i, name := range mandatoryBatchRules {
		if code == name {
			return i
		}
	}
	return -1
}

func isMandatoryBatchRule(p M) bool {
	return mandatoryRuleRank(p) >= 0
}

// missingMandatoryRules returns any of the 4 mandatory rules absent from points.
func missingMandatoryRules(points []M) []string {
	present := map[string]bool{}
	for _, p := range points {
		if r := mandatoryRuleRank(p); r >= 0 {
			present[mandatoryBatchRules[r]] = true
		}
	}
	var missing []string
	for _, name := range mandatoryBatchRules {
		if !present[name] {
			missing = append(missing, name)
		}
	}
	return missing
}

// orderedBatchPoints orders the 4 mandatory rules (completeness, timeline,
// contradiction, scope) first in canonical order, followed by selected optional
// rules in groupedPointOrder.
func orderedBatchPoints(points []M) ([]M, int) {
	if len(points) == 0 {
		return nil, 0
	}
	mandatory := make([]M, 0, len(mandatoryBatchRules))
	optional := make([]M, 0, len(points))
	for _, p := range points {
		if isMandatoryBatchRule(p) {
			mandatory = append(mandatory, p)
		} else {
			optional = append(optional, p)
		}
	}
	sort.SliceStable(mandatory, func(i, j int) bool {
		return mandatoryRuleRank(mandatory[i]) < mandatoryRuleRank(mandatory[j])
	})
	optional = groupedPointOrder(optional)
	ordered := make([]M, 0, len(mandatory)+len(optional))
	ordered = append(ordered, mandatory...)
	ordered = append(ordered, optional...)
	return ordered, len(mandatory)
}

func precomputePointCosts(points []M, labels bool) []int {
	costs := make([]int, len(points))
	for i, p := range points {
		n := utf8.RuneCountInString(pack(scopeInputPoint(p))) + 1
		if labels {
			n += pointLabelReserve
		}
		costs[i] = n
	}
	return costs
}

// packRulesForWindow packs ordered points into multi-rule batches bounded by
// both effectiveOutput and remaining input budget, keeping each rule's receipt
// independent.
func packRulesForWindow(w strictWindow, model M, prompt string, prefixRunes int, points []M) [][]M {
	if len(points) == 0 {
		return nil
	}
	inputRunes := w.inputRunes
	if inputRunes <= 0 {
		inputRunes = utf8.RuneCountInString(pack(w.input))
	}
	return packRulesForWindowWithCosts(w, model, prompt, prefixRunes, inputRunes, points, precomputePointCosts(points, w.labels))
}

func packRulesForWindowWithCosts(w strictWindow, model M, prompt string, prefixRunes, windowInputRunes int, points []M, pointCosts []int) [][]M {
	if len(points) == 0 {
		return nil
	}
	output := fileBatchOutputBudget(model)
	maxByOutput := max(1, min(len(reviewDomains), (output-64)/(180+18*len(w.groups)+3*len(w.sources))))
	// Keep heavy contract Stage-1 windows (e.g. >=8 groups & >=20 units & >=12k
	// window runes, matching the 52KB real timeout cliff) below reasoning latency
	// limits without weakening normal delivery packing or sparse contract benchmarks.
	if w.input != nil && flag(w.input, "contract_batch") && len(w.groups) >= 8 && len(w.sources) >= 20 && windowInputRunes >= 12000 {
		maxByOutput = min(maxByOutput, 4)
	}
	extraPrefix := prefixRunes
	if w.input != nil && w.input["contract_ledger"] != nil {
		extraPrefix = 0
	}
	room := synthesisBudget(model, prompt) - extraPrefix - windowInputRunes - 128
	if room < 0 {
		room = 0
	}
	onlyGroupsReserve := 0
	if w.compact && len(w.groups) > 1 {
		onlyGroupsReserve = 20 + len(w.groups)*4
	}
	var batches [][]M
	var cur []M
	cost := 0
	for i, p := range points {
		n := pointCosts[i] + onlyGroupsReserve
		if len(cur) > 0 && (len(cur) >= maxByOutput || cost+n > room) {
			batches = append(batches, cur)
			cur = nil
			cost = 0
		}
		cur = append(cur, p)
		cost += n
	}
	if len(cur) > 0 {
		batches = append(batches, cur)
	}
	return batches
}

// stage1PayloadFits verifies the exact Stage-1 wire-size invariant enforced by
// strict_batch.go:292 (prompt + compact.payload(points) + batch_id + 128 <= context_window - max_tokens).
func stage1PayloadFits(w strictWindow, points []M, prompt string, model M) bool {
	capRunes := num(model, "context_window", 16000) - num(model, "max_tokens", 1600)
	promptRunes := utf8.RuneCountInString(prompt)
	ps := make([]M, len(points))
	for i, p := range points {
		ps[i] = scopeInputPoint(p)
	}
	var pay M
	var id string
	if w.compact && len(w.groups) > 0 {
		pay, id = newCompactRequest(w).payload(ps)
	} else {
		pay = merge(M{"points": ps}, w.input)
		id = digest([]byte(w.key + pack(ps)))[:24]
	}
	pay["batch_id"] = id
	return promptRunes+packedRuneCount(pay)+128 <= capRunes
}

// ensureRuleGroupsFit guarantees that any multi-rule group whose exact wire
// payload exceeds the Stage-1 cap is split into smaller rule groups without
// dropping any rule or weakening strict_batch.go:292.
func ensureRuleGroupsFit(w strictWindow, ruleGroups [][]M, prompt string, model M) [][]M {
	if len(ruleGroups) == 0 {
		return nil
	}
	var out [][]M
	var fitGroup func(rg []M)
	fitGroup = func(rg []M) {
		if len(rg) <= 1 || stage1PayloadFits(w, rg, prompt, model) {
			out = append(out, rg)
			return
		}
		mid := len(rg) / 2
		fitGroup(rg[:mid])
		fitGroup(rg[mid:])
	}
	for _, rg := range ruleGroups {
		fitGroup(rg)
	}
	return out
}

func fileBatchShellRunes(inventoryFiles []M, compactLedger M, contractBatch bool) int {
	shell := M{
		"task":        "strict_review",
		"file_batch":  true,
		"batch":       999,
		"first_unit":  9999,
		"files":       inventoryFiles,
		"batch_files": []int{999, 999},
		"units":       []M{},
		"unit_count":  999,
		"groups":      []M{},
		"first_group": 999,
		"review_unit": "group",
	}
	if contractBatch {
		shell["contract_batch"] = true
	}
	if compactLedger != nil {
		shell["contract_ledger"] = compactLedger
	}
	return packedRuneCount(shell)
}

func effectiveFileBatchInputBudget(model M, prompt string, inventoryFiles []M, compactLedger M, prefixRunes, invRunes int, pointCosts []int, contractBatch bool) int {
	inputBudget := fileBatchInputBudget(model, prompt, prefixRunes, invRunes)
	largestPoint := 0
	for _, c := range pointCosts {
		if c > largestPoint {
			largestPoint = c
		}
	}
	hardBudget := synthesisBudget(model, prompt) - fileBatchShellRunes(inventoryFiles, compactLedger, contractBatch) - largestPoint - 128
	if hardBudget < inputBudget {
		return max(512, hardBudget)
	}
	return inputBudget
}

func buildFileBatchUnitItem(p passage, unitIndex, fileRef int, headers any, headersJSON *string, compact bool, gIdx, rIdx int) M {
	item := selectionContext(M{
		"index":    unitIndex,
		"text":     p.text,
		"file":     fileRef,
		"position": p.seg["locator_label"],
	}, p)
	if compact {
		item["ref"] = sourceAlias(gIdx, rIdx)
	} else {
		item["group"] = gIdx + 1
	}
	if t := tableContext(p); headers != nil && t != nil && sameTableHeaders(headers, headersJSON, t["headers"]) {
		ct := merge(M{}, t)
		delete(ct, "headers")
		item["table"] = ct
	}
	return item
}

func chunkPlannedFiles(files []plannedDeliveryFile, blocks []plannedGroupBlock) []plannedDeliveryFile {
	if len(files) <= 1 {
		return files
	}
	present := make(map[int]bool, len(files))
	for _, blk := range blocks {
		present[blk.fileRef] = true
	}
	out := make([]plannedDeliveryFile, 0, len(files))
	for _, df := range files {
		if present[df.fileRef] {
			out = append(out, df)
		}
	}
	if len(out) == 0 {
		return files[:1]
	}
	return out
}

func splitOversizedSingleBlock(blk plannedGroupBlock) (plannedGroupBlock, plannedGroupBlock) {
	mid := len(blk.sources) / 2
	left := blk
	left.sources = blk.sources[:mid]
	right := blk
	right.firstSrc = blk.firstSrc + mid
	right.sources = blk.sources[mid:]
	return left, right
}

// fitStage1Chunks verifies that every materialized Stage-1 job in blocks fits
// strict_batch.go:292 on the wire; if any dense metadata/table/checkbox payload
// still exceeds the cap, it splits cleanly across group (or unit) boundaries
// without dropping or truncating any original text.
func fitStage1Chunks(
	files []plannedDeliveryFile,
	blocks []plannedGroupBlock,
	inventoryFiles []M,
	compactLedger M,
	prefixRunes int,
	model M,
	prompt string,
	compact bool,
	labels bool,
	contractBatch bool,
	orderedPoints []M,
	pointCosts []int,
) [][]plannedGroupBlock {
	if len(blocks) == 0 {
		return nil
	}
	probe := materializeFileBatch(
		999,
		chunkPlannedFiles(files, blocks),
		blocks,
		inventoryFiles,
		compactLedger,
		prefixRunes,
		model,
		prompt,
		compact,
		labels,
		contractBatch,
		9999,
		orderedPoints,
		pointCosts,
		len(files) == 1,
		99,
		99,
		false,
	)
	allFit := true
	for _, rg := range probe.RuleGroups {
		if !stage1PayloadFits(probe.Window, rg, prompt, model) {
			allFit = false
			break
		}
	}
	if allFit {
		return [][]plannedGroupBlock{blocks}
	}
	if len(blocks) > 1 {
		mid := len(blocks) / 2
		left := fitStage1Chunks(files, blocks[:mid], inventoryFiles, compactLedger, prefixRunes, model, prompt, compact, labels, contractBatch, orderedPoints, pointCosts)
		right := fitStage1Chunks(files, blocks[mid:], inventoryFiles, compactLedger, prefixRunes, model, prompt, compact, labels, contractBatch, orderedPoints, pointCosts)
		return append(left, right...)
	}
	if len(blocks[0].sources) > 1 {
		lBlk, rBlk := splitOversizedSingleBlock(blocks[0])
		left := fitStage1Chunks(files, []plannedGroupBlock{lBlk}, inventoryFiles, compactLedger, prefixRunes, model, prompt, compact, labels, contractBatch, orderedPoints, pointCosts)
		right := fitStage1Chunks(files, []plannedGroupBlock{rBlk}, inventoryFiles, compactLedger, prefixRunes, model, prompt, compact, labels, contractBatch, orderedPoints, pointCosts)
		return append(left, right...)
	}
	return [][]plannedGroupBlock{blocks}
}

// fileBatch represents one Stage-1 delivery-bounded window (1-2 delivery files,
// never mixing delivery and contract) together with its multi-rule batches.
type fileBatch struct {
	Index      int
	Files      []M
	FileRefs   []int
	Role       string
	Window     strictWindow
	RuleGroups [][]M
	Isolated   bool
	HasTable   bool
	SplitPart  int
	SplitTotal int
	InputRunes int
}

// fileBatchPlan is the complete Stage-1 execution plan produced by planFileBatches.
type fileBatchPlan struct {
	Batches         []fileBatch
	ContractUnits   []int
	OrderedPoints   []M
	MandatoryCount  int
	LedgerKey       string
	Streaming       bool
	MaxGroups       int
	EffectiveOutput int
	InputBudget     int
}

type plannedGroupBlock struct {
	fileRef  int
	file     M
	tableID  string
	firstSrc int // 0-based index in set.reviewFacts
	sources  []passage
	headers  any
	context  string
	runes    int
	pending  bool
	isScore  bool
}

type plannedDeliveryFile struct {
	fileRef     int
	file        M
	role        string
	firstSrc    int
	groups      []plannedGroupBlock
	totalRunes  int
	hasTable    bool
	hasPending  bool
	complexTbl  bool
	manual      bool
	mustIsolate bool
}

// planFileBatches packs delivery files into 1-2 file bounded windows with
// unbroken physical tables where possible, compact contract ledger KV prefix,
// adaptive stream headroom, and multi-rule batching.
func planFileBatches(set evidenceSet, model M, prompt string, ledger *contractLedger, points []M) fileBatchPlan {
	return planFileBatchesInternal(set, model, prompt, ledger, points, true)
}

func planFileBatchesInternal(set evidenceSet, model M, prompt string, ledger *contractLedger, points []M, computeWindowKeys bool) fileBatchPlan {
	streaming := str(model, "text_protocol") == textStream
	maxGroups := fileBatchMaxGroups(model)
	effectiveOutput := fileBatchOutputBudget(model)
	inventoryFiles := buildFileInventory(set.files, set.contracts)
	var compactLedger M
	prefixRunes := 0
	ledgerKey := ""
	if ledger != nil {
		compactLedger, prefixRunes = compactDeliveryLedgerPayload(ledger)
		ledgerKey = ledger.Key
	}
	invRunes := utf8.RuneCountInString(pack(inventoryFiles))
	orderedPoints, mandatoryCount := orderedBatchPoints(points)
	pointCosts := precomputePointCosts(orderedPoints, set.compact)
	inputBudget := effectiveFileBatchInputBudget(model, prompt, inventoryFiles, compactLedger, prefixRunes, invRunes, pointCosts, false)

	plan := fileBatchPlan{
		OrderedPoints:   orderedPoints,
		MandatoryCount:  mandatoryCount,
		LedgerKey:       ledgerKey,
		Streaming:       streaming,
		MaxGroups:       maxGroups,
		EffectiveOutput: effectiveOutput,
		InputBudget:     inputBudget,
	}

	if len(set.reviewFacts) == 0 {
		return plan
	}

	refs := make(map[string]int, len(set.files)+len(set.contracts))
	for _, group := range [][]M{set.files, set.contracts} {
		for _, f := range group {
			refs[str(f, "id")] = len(refs) + 1
		}
	}

	allSources := make([]passage, len(set.reviewFacts))
	for i, f := range set.reviewFacts {
		allSources[i] = f.original
	}
	tableContexts := groupTableContexts(allSources)

	// Partition reviewFacts by delivery file (strictly separating contracts).
	var deliveryFiles []plannedDeliveryFile
	for i := 0; i < len(set.reviewFacts); {
		src := allSources[i]
		if src.contract {
			plan.ContractUnits = append(plan.ContractUnits, i+1)
			i++
			continue
		}
		fileID := str(src.file, "id")
		j := i + 1
		for j < len(set.reviewFacts) && !allSources[j].contract && str(allSources[j].file, "id") == fileID {
			j++
		}
		df := buildPlannedDeliveryFile(set, allSources, tableContexts, refs[fileID], i, j, maxGroups, inputBudget)
		deliveryFiles = append(deliveryFiles, df)
		i = j
	}

	// Pack delivery files: 1 isolated file (split if oversized) OR up to 2
	// compact same-role delivery files per batch.
	groupOffset := 0
	for i := 0; i < len(deliveryFiles); {
		cur := deliveryFiles[i]
		if cur.mustIsolate {
			rawChunks := splitDeliveryGroupsKeepingTables(cur.groups, maxGroups, inputBudget)
			var chunks [][]plannedGroupBlock
			for _, raw := range rawChunks {
				chunks = append(chunks, fitStage1Chunks([]plannedDeliveryFile{cur}, raw, inventoryFiles, compactLedger, prefixRunes, model, prompt, set.compact, set.compact, false, orderedPoints, pointCosts)...)
			}
			for partIdx, chunk := range chunks {
				fb := materializeFileBatch(
					len(plan.Batches)+1,
					[]plannedDeliveryFile{cur},
					chunk,
					inventoryFiles,
					compactLedger,
					prefixRunes,
					model,
					prompt,
					set.compact,
					set.compact,
					false,
					groupOffset,
					orderedPoints,
					pointCosts,
					true,
					partIdx+1,
					len(chunks),
					computeWindowKeys,
				)
				groupOffset += len(fb.Window.groups)
				plan.Batches = append(plan.Batches, fb)
			}
			i++
			continue
		}

		// Try pairing with the next adjacent compact same-role delivery file.
		paired := []plannedDeliveryFile{cur}
		combinedGroups := append([]plannedGroupBlock(nil), cur.groups...)
		if i+1 < len(deliveryFiles) && len(paired) < fileBatchMaxFilesPerBatch {
			next := deliveryFiles[i+1]
			if !next.mustIsolate &&
				next.role == cur.role &&
				len(cur.groups)+len(next.groups) <= maxGroups &&
				cur.totalRunes+next.totalRunes <= inputBudget {
				paired = append(paired, next)
				combinedGroups = append(combinedGroups, next.groups...)
				i++
			}
		}
		fitted := fitStage1Chunks(paired, combinedGroups, inventoryFiles, compactLedger, prefixRunes, model, prompt, set.compact, set.compact, false, orderedPoints, pointCosts)
		for partIdx, chunk := range fitted {
			chunkFiles := chunkPlannedFiles(paired, chunk)
			fb := materializeFileBatch(
				len(plan.Batches)+1,
				chunkFiles,
				chunk,
				inventoryFiles,
				compactLedger,
				prefixRunes,
				model,
				prompt,
				set.compact,
				set.compact,
				false,
				groupOffset,
				orderedPoints,
				pointCosts,
				len(chunkFiles) == 1 && (chunkFiles[0].hasTable || chunkFiles[0].manual || len(fitted) > 1),
				partIdx+1,
				len(fitted),
				computeWindowKeys,
			)
			groupOffset += len(fb.Window.groups)
			plan.Batches = append(plan.Batches, fb)
		}
		i++
	}

	return plan
}

// planContractWindows builds strictly contract-only Stage-1 windows for genuine
// model evaluation across rules (never fabricating local N receipts and never
// mixing contracts with delivery files). Physical contract tables are kept
// unbroken whenever they fit within maxGroups and inputBudget.
func planContractWindows(set evidenceSet, model M, prompt string, startBatch, startGroupOffset int, labels bool, orderedPoints []M) ([]fileBatch, int) {
	return planContractWindowsInternal(set, model, prompt, startBatch, startGroupOffset, labels, orderedPoints, true)
}

func planContractWindowsInternal(set evidenceSet, model M, prompt string, startBatch, startGroupOffset int, labels bool, orderedPoints []M, computeWindowKeys bool) ([]fileBatch, int) {
	if len(set.reviewFacts) == 0 {
		return nil, 0
	}
	firstContract := -1
	for i, f := range set.reviewFacts {
		if f.original.contract {
			firstContract = i
			break
		}
	}
	if firstContract < 0 {
		return nil, 0
	}
	for i := firstContract; i < len(set.reviewFacts); i++ {
		if !set.reviewFacts[i].original.contract {
			return nil, 0
		}
	}

	maxGroups := fileBatchMaxGroups(model)
	inventoryFiles := buildFileInventory(set.files, set.contracts)
	invRunes := utf8.RuneCountInString(pack(inventoryFiles))
	pointCosts := precomputePointCosts(orderedPoints, set.compact)
	inputBudget := effectiveFileBatchInputBudget(model, prompt, inventoryFiles, nil, 0, invRunes, pointCosts, true)

	refs := make(map[string]int, len(set.files)+len(set.contracts))
	for _, group := range [][]M{set.files, set.contracts} {
		for _, f := range group {
			refs[str(f, "id")] = len(refs) + 1
		}
	}
	allSources := make([]passage, len(set.reviewFacts))
	for i, f := range set.reviewFacts {
		allSources[i] = f.original
	}
	tableContexts := groupTableContexts(allSources)

	var contractFiles []plannedDeliveryFile
	for i := firstContract; i < len(set.reviewFacts); {
		src := allSources[i]
		fileID := str(src.file, "id")
		j := i + 1
		for j < len(set.reviewFacts) && allSources[j].contract && str(allSources[j].file, "id") == fileID {
			j++
		}
		cf := buildPlannedDeliveryFile(set, allSources, tableContexts, refs[fileID], i, j, maxGroups, inputBudget)
		contractFiles = append(contractFiles, cf)
		i = j
	}

	var batches []fileBatch
	groupOffset := startGroupOffset
	totalGroups := 0
	for _, cf := range contractFiles {
		rawChunks := splitDeliveryGroupsKeepingTables(cf.groups, maxGroups, inputBudget)
		var chunks [][]plannedGroupBlock
		for _, raw := range rawChunks {
			chunks = append(chunks, fitStage1Chunks([]plannedDeliveryFile{cf}, raw, inventoryFiles, nil, 0, model, prompt, set.compact, labels, true, orderedPoints, pointCosts)...)
		}
		for partIdx, chunk := range chunks {
			fb := materializeFileBatch(
				startBatch+len(batches),
				[]plannedDeliveryFile{cf},
				chunk,
				inventoryFiles,
				nil, // contract windows carry verbatim contract originals directly, no redundant ledger prefix
				0,
				model,
				prompt,
				set.compact,
				labels,
				true,
				groupOffset,
				orderedPoints,
				pointCosts,
				true,
				partIdx+1,
				len(chunks),
				computeWindowKeys,
			)
			fb.Window.layered = set.layered
			groupOffset += len(fb.Window.groups)
			totalGroups += len(fb.Window.groups)
			batches = append(batches, fb)
		}
	}
	return batches, totalGroups
}

func buildPlannedDeliveryFile(set evidenceSet, allSources []passage, tableContexts []string, fileRef, startIdx, endIdx, maxGroups, inputBudget int) plannedDeliveryFile {
	file := allSources[startIdx].file
	manual := fileNeedsManualReview(file)
	df := plannedDeliveryFile{
		fileRef:  fileRef,
		file:     file,
		role:     deliveryFileRole(file),
		firstSrc: startIdx,
		manual:   manual,
	}
	tableGroupCounts := map[string]int{}
	for pos := startIdx; pos < endIdx; {
		src := allSources[pos]
		tid := readingTableID(src)
		isolatedUnit := set.compact && manual
		lead := tableContexts[pos]
		if tid == "" {
			lead = groupLead(allSources, pos)
		}
		if isolatedUnit {
			lead = ""
		}
		var headers any
		isScore := false
		if tc := tableContext(src); tc != nil {
			headers = tc["headers"]
			isScore = str(tc, "kind") == "score"
		}
		gStub := M{"group": 99, "first": 9999, "last": 9999, "file": fileRef}
		if set.compact {
			gStub["key"] = "P"
		}
		if lead != "" {
			gStub["context"] = lead
		}
		if headers != nil {
			gStub["headers"] = headers
		}
		groupRunes := packedRuneCount(gStub) + 2
		var headersJSON string
		var groupSources []passage
		chars := 0
		pending := false
		for k := pos; k < endIdx; k++ {
			p := allSources[k]
			if len(groupSources) > 0 && (isolatedUnit || !groupCompatible(src, p) || len(groupSources) >= fileBatchMaxGroupUnits) {
				break
			}
			r := utf8.RuneCountInString(p.text)
			item := buildFileBatchUnitItem(p, 9999, fileRef, headers, &headersJSON, set.compact, fileBatchStandardGroups-1, fileBatchMaxGroupUnits-1)
			itemRunes := packedRuneCount(item) + 1
			if len(groupSources) > 0 && (chars+r > fileBatchMaxGroupRunes || groupRunes+itemRunes > inputBudget) {
				break
			}
			chars += r
			groupRunes += itemRunes
			if set.index != nil && k < len(set.index.units) && set.index.units[k].pending {
				pending = true
			}
			groupSources = append(groupSources, p)
		}
		blk := plannedGroupBlock{
			fileRef:  fileRef,
			file:     file,
			tableID:  tid,
			firstSrc: pos,
			sources:  groupSources,
			headers:  headers,
			context:  lead,
			runes:    groupRunes,
			pending:  pending,
			isScore:  isScore,
		}
		df.groups = append(df.groups, blk)
		df.totalRunes += groupRunes
		if tid != "" {
			df.hasTable = true
			tableGroupCounts[tid]++
			if tableGroupCounts[tid] > 1 || isScore {
				df.complexTbl = true
			}
		}
		if pending {
			df.hasPending = true
		}
		pos += len(groupSources)
	}
	// 1 file if large (>50% of any ceiling), complex/pending table, or manual review.
	df.mustIsolate = df.manual || df.hasPending || df.complexTbl ||
		len(df.groups) > max(1, maxGroups/2) ||
		df.totalRunes > max(1, inputBudget/2)
	return df
}

// splitDeliveryGroupsKeepingTables splits a single file's group blocks into
// batches while keeping physical tables unbroken in one batch whenever the
// whole physical table fits within maxGroups and inputBudget.
func splitDeliveryGroupsKeepingTables(groups []plannedGroupBlock, maxGroups, inputBudget int) [][]plannedGroupBlock {
	if len(groups) == 0 {
		return nil
	}
	// Group consecutive blocks belonging to the same physical table into spans.
	type span struct {
		blocks []plannedGroupBlock
		runes  int
		table  bool
	}
	var spans []span
	for i := 0; i < len(groups); {
		tid := groups[i].tableID
		if tid == "" {
			spans = append(spans, span{blocks: groups[i : i+1], runes: groups[i].runes})
			i++
			continue
		}
		j := i + 1
		runes := groups[i].runes
		for j < len(groups) && groups[j].tableID == tid {
			runes += groups[j].runes
			j++
		}
		spans = append(spans, span{blocks: groups[i:j], runes: runes, table: true})
		i = j
	}

	var out [][]plannedGroupBlock
	var cur []plannedGroupBlock
	curRunes := 0
	flush := func() {
		if len(cur) > 0 {
			out = append(out, cur)
			cur = nil
			curRunes = 0
		}
	}

	for _, sp := range spans {
		// If the whole physical table fits in a single fresh batch, keep it unbroken.
		if len(sp.blocks) <= maxGroups && sp.runes <= inputBudget {
			if len(cur) > 0 && (len(cur)+len(sp.blocks) > maxGroups || curRunes+sp.runes > inputBudget) {
				flush()
			}
			cur = append(cur, sp.blocks...)
			curRunes += sp.runes
			continue
		}
		// Oversized physical table exceeding one batch: flush prior groups first,
		// then pack the table's groups sequentially within ceilings.
		flush()
		for _, blk := range sp.blocks {
			if len(cur) > 0 && (len(cur)+1 > maxGroups || curRunes+blk.runes > inputBudget) {
				flush()
			}
			cur = append(cur, blk)
			curRunes += blk.runes
		}
		flush()
	}
	flush()
	return out
}

func materializeFileBatch(
	batchIndex int,
	files []plannedDeliveryFile,
	blocks []plannedGroupBlock,
	inventoryFiles []M,
	compactLedger M,
	prefixRunes int,
	model M,
	prompt string,
	compact bool,
	labels bool,
	contractBatch bool,
	groupOffset int,
	orderedPoints []M,
	pointCosts []int,
	isolated bool,
	splitPart, splitTotal int,
	computeWindowKey bool,
) fileBatch {
	w := strictWindow{
		first:       blocks[0].firstSrc,
		groupOffset: groupOffset,
		compact:     compact,
		labels:      labels,
	}
	var units, groups []M
	hasTable := false
	for gIdx, blk := range blocks {
		if blk.tableID != "" {
			hasTable = true
		}
		g := M{"group": gIdx + 1, "first": len(units) + 1, "file": blk.fileRef}
		if compact {
			g["key"] = groupLetter(gIdx)
		}
		if blk.context != "" {
			g["context"] = blk.context
		}
		if blk.headers != nil {
			g["headers"] = blk.headers
		}
		var headersJSON string
		for rIdx, p := range blk.sources {
			item := buildFileBatchUnitItem(p, len(units)+1, blk.fileRef, blk.headers, &headersJSON, compact, gIdx, rIdx)
			units = append(units, item)
			w.sources = append(w.sources, p)
		}
		g["last"] = len(units)
		w.groups = append(w.groups, evidenceGroup{end: len(units)})
		groups = append(groups, g)
	}

	batchFiles := make([]M, 0, len(files))
	fileRefs := make([]int, 0, len(files))
	for _, df := range files {
		batchFiles = append(batchFiles, df.file)
		fileRefs = append(fileRefs, df.fileRef)
	}

	input := M{
		"task":        "strict_review",
		"file_batch":  true,
		"batch":       batchIndex,
		"first_unit":  w.first + 1,
		"files":       inventoryFiles,
		"batch_files": fileRefs,
		"units":       units,
		"unit_count":  len(units),
		"groups":      groups,
		"first_group": groupOffset + 1,
		"review_unit": "group",
	}
	if contractBatch {
		input["contract_batch"] = true
	}
	if compactLedger != nil {
		input["contract_ledger"] = compactLedger
	}
	w.input = input
	w.groupEndsJSON = pack(w.groupEnds())
	inputRunes := packedRuneCount(w.input)
	w.inputRunes = inputRunes
	if computeWindowKey {
		w.key = pointBatchKey(prompt, w.input, w.sources, model)
	}

	ruleGroups := ensureRuleGroupsFit(w, packRulesForWindowWithCosts(w, model, prompt, prefixRunes, inputRunes, orderedPoints, pointCosts), prompt, model)
	return fileBatch{
		Index:      batchIndex,
		Files:      batchFiles,
		FileRefs:   fileRefs,
		Role:       files[0].role,
		Window:     w,
		RuleGroups: ruleGroups,
		Isolated:   isolated,
		HasTable:   hasTable,
		SplitPart:  splitPart,
		SplitTotal: splitTotal,
		InputRunes: inputRunes,
	}
}

// compactDeliveryLedgerPayload produces a compact Stage-1 delivery-window
// contract_ledger KV prefix retaining all clause unit IDs, clause headings,
// fact kinds, exception/supplement cross-links, and confirmed clauses, while
// keeping verbatim snippets only for exception, supplement, and confirmed
// clauses so delivery windows do not repeatedly carry generic contract filler.
func compactDeliveryLedgerPayload(ledger *contractLedger) (M, int) {
	if ledger == nil || ledger.PrefixPayload == nil {
		return nil, 0
	}
	src := ledger.PrefixPayload
	out := M{
		"ledger_version": src["ledger_version"],
		"ledger_key":     src["ledger_key"],
		"contract_files": src["contract_files"],
		"contract_units": src["contract_units"],
	}
	if ex := src["exception_units"]; ex != nil {
		out["exception_units"] = ex
	}
	if sp := src["supplement_units"]; sp != nil {
		out["supplement_units"] = sp
	}
	if cc := src["confirmed_clauses"]; cc != nil {
		out["confirmed_clauses"] = cc
	}
	if total := src["total_clause_anchors"]; total != nil {
		out["total_clause_anchors"] = total
	}
	if rawAnchors, ok := src["clause_anchors"].([]M); ok && len(rawAnchors) > 0 {
		anchors := make([]M, 0, len(rawAnchors))
		for _, row := range rawAnchors {
			u := num(row, "u", 0)
			compact := M{"u": u}
			if c := str(row, "c"); c != "" {
				compact["c"] = c
			}
			if k := str(row, "k"); k != "" {
				compact["k"] = k
			}
			if row["ex"] != nil {
				compact["ex"] = row["ex"]
			}
			if row["sp"] != nil {
				compact["sp"] = row["sp"]
			}
			if ledger.confirmedByU[u] {
				if s := str(row, "s"); s != "" {
					compact["s"] = s
				}
			} else if cl := ledger.clauseByUnit[u]; cl != nil && cl.IsSupplement {
				if s := str(row, "s"); s != "" {
					compact["s"] = s
				}
			}
			anchors = append(anchors, compact)
		}
		out["clause_anchors"] = anchors
	}
	return out, utf8.RuneCountInString(pack(out))
}

func prepareFileBatchPointSpecs(pointSpecs []M) []M {
	specs := make([]M, 0, len(pointSpecs))
	for _, p := range pointSpecs {
		if p == nil {
			continue
		}
		specs = append(specs, strictInputPoint(p))
	}
	sort.Slice(specs, func(i, j int) bool {
		return str(specs[i], "id") < str(specs[j], "id")
	})
	return specs
}

// fileBatchKey computes a deterministic, task-lineage-scoped per-file
// checkpoint key. Binding resumeRootID guarantees zero cross-task verdict reuse
// while preserving full intra-task resume skip for untouched files.
func fileBatchKey(version int, resumeRootID, ledgerKey string, files []M, prompt string, pointSpecs []M) string {
	return fileBatchKeyWithPreparedSpecs(version, resumeRootID, ledgerKey, files, prompt, prepareFileBatchPointSpecs(pointSpecs))
}

func fileBatchKeyWithPreparedSpecs(version int, resumeRootID, ledgerKey string, files []M, prompt string, specs []M) string {
	if strings.TrimSpace(resumeRootID) == "" || len(files) == 0 {
		return ""
	}
	fileRows := make([]M, 0, len(files))
	for _, f := range files {
		if f == nil {
			continue
		}
		row := pick(f, "id", "sha256", "revision_id", "parse_version_id", "checkbox_state", "checkbox_review")
		if scoreKeys := f["table_score_keys"]; scoreKeys != nil {
			row["table_score_keys"] = scoreKeys
		}
		fileRows = append(fileRows, row)
	}
	if len(fileRows) == 0 {
		return ""
	}
	sort.Slice(fileRows, func(i, j int) bool {
		if str(fileRows[i], "id") != str(fileRows[j], "id") {
			return str(fileRows[i], "id") < str(fileRows[j], "id")
		}
		if str(fileRows[i], "sha256") != str(fileRows[j], "sha256") {
			return str(fileRows[i], "sha256") < str(fileRows[j], "sha256")
		}
		return str(fileRows[i], "parse_version_id") < str(fileRows[j], "parse_version_id")
	})

	return digest([]byte(pack([]any{
		version,
		resumeRootID,
		ledgerKey,
		fileRows,
		prompt,
		specs,
	})))
}

// attachBatchFileScoreKeys copies per-file table score keys from an evidenceIndex
// onto cloned file descriptors so a table fix invalidates only its own file's
// checkpoint key.
func attachBatchFileScoreKeys(files []M, idx *evidenceIndex) []M {
	if idx == nil || len(idx.scoreKeys) == 0 {
		return files
	}
	out := make([]M, len(files))
	for i, f := range files {
		cloned := merge(M{}, f)
		fid, parseID := str(f, "id"), str(f, "parse_version_id")
		var keys []string
		for addr, sk := range idx.scoreKeys {
			if addr.file == fid && (parseID == "" || addr.parse == parseID) {
				keys = append(keys, addr.table+"="+sk)
			}
		}
		if len(keys) > 0 {
			sort.Strings(keys)
			cloned["table_score_keys"] = keys
		}
		out[i] = cloned
	}
	return out
}
