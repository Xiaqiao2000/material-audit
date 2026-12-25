package main

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"gorm.io/gorm"
)

// This server-owned snapshot version is independent of submission rights.
// The old strict_full_text flag also locked a report to self-check only.
const unifiedReviewVersion = 2

const groupReviewVersion = 3

// New jobs can schedule independent reading batches and use the frozen
// evidence index. Retrying a historical run must keep its own protocol.
const indexedReviewVersion = 4

func indexedReview(b M) bool {
	return num(b, "review_version", 0) == indexedReviewVersion || tenReview(b)
}
func groupVersion(b M) bool {
	return num(b, "review_version", 0) == groupReviewVersion || indexedReview(b)
}
func unifiedReview(b M) bool {
	return groupVersion(b) || num(b, "review_version", 0) == unifiedReviewVersion
}

func usesPointSynthesis(b M) bool {
	return unifiedReview(b) || flag(b, "strict_full_text")
}

func canStrictReview(b M, status string) bool {
	if active(status) || len(maps(b["points"])) == 0 {
		return false
	}
	if flag(b, "strict_full_text") {
		return status != "completed"
	}
	return flag(b, "fast_full_text")
}

func copyStrictProgress(dst, info M) {
	copySynthesisSteps(dst, info)
	if shared := object(info["shared_evidence"]); shared != nil {
		dst["shared_evidence"] = pick(shared, "contract_units", "reused_contract_units", "delivery_units", "fact_count", "direct_points")
	} else {
		delete(dst, "shared_evidence")
	}
	merge(dst, pick(info, "review_unit", "total_groups", "total_points", "checked_pairs", "total_pairs", "local_pairs", "ai_pairs", "synthesized_points", "synthesis_state"))
	for _, k := range []string{"file_batches_done", "file_batches_total", "cross_material_state"} {
		if info[k] != nil {
			dst[k] = info[k]
		}
	}
}

func strictComplete(info M) bool {
	if kind := str(info, "review_unit"); kind != "" && kind != "unit" && kind != "group" {
		return false
	}
	if str(info, "review_unit") == "group" && (num(info, "total_groups", 0) <= 0 || num(info, "total_pairs", 0) != num(info, "total_groups", 0)*num(info, "total_points", 0)) {
		return false
	}
	return str(info, "synthesis_state") == "complete" && num(info, "total_pairs", 0) > 0 &&
		num(info, "checked_pairs", 0) == num(info, "total_pairs", 0) && num(info, "total_points", 0) > 0 &&
		num(info, "synthesized_points", 0) == num(info, "total_points", 0)
}

// Until revalidated against this run's plan, inherited checkpoints are
// candidates only. They do not appear in coverage or the snapshot viewer.
func strictReceipts(b M, point string) M {
	if !flag(b, "strict_started") {
		return nil
	}
	return object(object(b["point_batches"])[point])
}

// Only the requested points are sent on a partial rerun, but the report,
// its snapshot and the approval all refer to the same complete set.
func reviewPoints(b M) []M {
	points := maps(b["points"])
	if unifiedReview(b) && !flag(b, "strict_full_text") {
		if all := maps(object(b["retry_base"])["points"]); len(all) > len(points) {
			return all
		}
	}
	return points
}

func updateStrictReview(b, info M, finished bool) string {
	return refreshStrictReview(b, info, finished, nil)
}

type strictCount struct{ total, local int }

// Local and model work are counted from the same verified receipts. A
// duplicate range cannot inflate the progress of a different rule.
func countStrictReceipts(receipts M, grouped, shared bool, units, fragments int) strictCount {
	var c strictCount
	if grouped {
		c.total = verifiedGroupCount(receipts, units, fragments)
		if !shared || c.total == 0 {
			return c
		}
	}
	var seen map[int]bool
	if shared && !grouped {
		seen = map[int]bool{}
	}
	for _, v := range receipts {
		r := object(v)
		n := len(str(r, "marks"))
		if !grouped {
			if shared {
				first := num(r, "first", -1)
				labels, ok := sourceMarks(r)
				if !ok || len(labels) != n || first < 0 || first > units-n || r["group_ends"] != nil {
					return strictCount{}
				}
				for i := first; i < first+n; i++ {
					if seen[i] {
						return strictCount{}
					}
					seen[i] = true
				}
			}
			c.total += n
		}
		if shared && str(r, "check_method") == "local" {
			c.local += n
		}
	}
	return c
}

// During this run the collector is the only writer of verified receipts.
// A new receipt invalidates its point alone. Terminal checks, retries and
// other callers always recount from the actual frozen report.
func refreshStrictReview(b, info M, finished bool, counts map[string]strictCount) string {
	units := num(info, "total_units", 0)
	grouped := str(info, "review_unit") == "group"
	if grouped {
		units = num(info, "total_groups", 0)
	}
	points := reviewPoints(b)
	results := priorFindings(b)
	for _, p := range maps(b["points"]) {
		delete(results, str(p, "id"))
	}
	for _, row := range maps(b["results"]) {
		results[str(row, "point_id")] = row
	}
	done, pairs, conclusions := 0, 0, 0
	local, localPoints := 0, 0
	shared := tenReview(b)
	for _, p := range points {
		id := str(p, "id")
		count, cached := counts[id]
		if !cached {
			count = countStrictReceipts(strictReceipts(b, id), grouped, shared, units, num(info, "total_units", 0))
			if counts != nil {
				counts[id] = count
			}
		}
		pairs += count.total
		local += count.local
		if count.total == units && units > 0 {
			done++
			if r := results[id]; str(r, "strict_digest") != "" && pointFinished(r) {
				conclusions++
				if shared && str(r, "check_method") == "local" {
					localPoints++
				}
			}
		}
	}
	state, synthesis := "running", "running"
	if finished {
		state, synthesis = "incomplete", "incomplete"
	}
	if done == len(points) && done > 0 {
		state = "complete"
		if conclusions == done {
			synthesis = "complete"
		}
	}
	merge(info, M{"state": state, "total_points": len(points), "completed_points": done, "local_points": localPoints, "checked_pairs": pairs, "total_pairs": units * len(points), "synthesized_points": conclusions, "synthesis_state": synthesis})
	if shared {
		info["local_pairs"], info["ai_pairs"] = local, pairs-local
	}
	return state
}

func (s *Server) auditRunning(ctx context.Context, op Operation) bool {
	var status string
	return ctx.Err() == nil && s.db.Model(&Operation{}).Select("status").Where("id=? AND owner_id=?", op.ID, op.OwnerID).Scan(&status).Error == nil && status == "running"
}

func strictOriginal(b, old M) M {
	if unifiedReview(b) && !flag(b, "strict_full_text") {
		return nil
	}
	if flag(b, "strict_retry") {
		return object(old["original_result"])
	}
	return fastOriginal(old)
}

func strictDigest(batches []M, row M) string {
	content := merge(M{}, row)
	delete(content, "strict_digest")
	prompt := strictSynthesisPrompt
	if len(batches) > 0 && batches[0]["group_ends"] != nil {
		prompt += groupSynthesisPrompt
	}
	if num(row, "synthesis_protocol", 0) == 3 {
		prompt += layeredPrompt + directBatchPrompt + ledgerPrompt + layeredSectionPrompt + layeredFinalPrompt + sectionRepairPrompt + clausePrompt
		if num(row, "synthesis_reduce_levels", 0) > 0 {
			prompt += layeredReducePrompt + layeredReduceFinalPrompt
		}
	}
	if num(row, "synthesis_sections", 0) > 0 {
		prompt += sectionPrompt + sectionFinalPrompt
		if num(row, "synthesis_protocol", 0) == 2 {
			prompt += slotPrompt + sectionRepairPrompt + clausePrompt
		}
	}
	return digest([]byte(pack([]any{prompt, batches, content})))
}

// Historical reports remain readable. Reusing an indexed section verdict
// additionally requires the direct-original checks of the current protocol.
func reusableSynthesis(indexed bool, batches []M, row M) bool {
	if protocol := num(row, "synthesis_protocol", 0); indexed && num(row, "synthesis_sections", 0) > 0 && protocol != 2 && protocol != 3 {
		return false
	}
	return len(batches) > 0 && pointFinished(row) && str(row, "strict_digest") != "" && strictDigest(batches, row) == str(row, "strict_digest")
}

func (s *Server) verifyStrict(ctx context.Context, op Operation, b M, set evidenceSet, model M, issue string) {
	activeJob := func() bool { return s.auditRunning(ctx, op) }
	persistWithTemp := func(body string, temps []tempArtifactWrite, progress func(M)) (bool, error) {
		if len(temps) > 0 {
			var err error
			temps, err = prepareTempArtifactWrites(temps)
			if err != nil {
				return false, err
			}
		}
		saved := false
		var tempErr error
		s.writeOp(op.ID, op.OwnerID, func(d *gorm.DB, _ *Operation, m M) {
			if len(temps) > 0 {
				txStore := newEntityTempArtifactStore(d)
				if err := txStore.PutBatch(ctx, op.OwnerID, op.AuditID, temps); err != nil {
					tempErr = err
					return
				}
			}
			if body != "" {
				check(d.Model(&Audit{}).Where("id=? AND owner_id=?", op.AuditID, op.OwnerID).Update("body", body))
			}
			progress(m)
			saved = true
		})
		return saved, tempErr
	}
	persist := func(body string, progress func(M)) bool {
		saved, _ := persistWithTemp(body, nil, progress)
		return saved
	}
	fbRoot := str(b, "fb_root_id")
	if fbRoot == "" {
		fbRoot = attemptRoot(op)
	}
	ordered := s.runStrictPlan(ctx, op.OwnerID, b, set, model, issue, strictExecution{
		pipeline:        indexedReview(b),
		active:          activeJob,
		persist:         persist,
		persistWithTemp: persistWithTemp,
		auditID:         op.AuditID,
		resumeRootID:    fbRoot,
		tempStore:       s.tempArtifacts(),
	})
	if ordered == nil {
		return
	}
	verified := 0
	for _, row := range ordered {
		if str(row, "strict_digest") != "" {
			verified++
		}
	}
	s.finishAudit(op, ordered, verified)
}

// Serialize each checkpoint before taking the operation lock. persist must
// commit the snapshot and corresponding progress together, or return false.
type strictExecution struct {
	pipeline        bool
	active          func() bool
	persist         func(string, func(M)) bool
	persistWithTemp func(string, []tempArtifactWrite, func(M)) (bool, error)
	auditID         string
	resumeRootID    string
	tempStore       tempArtifactStore
}

const fileBatchLedgerPromptNote = " contract_ledger 为合同条款定位前缀，仅用于对照约定范围与条款编号；交付核验以本批 units 原文为准，勿将台账当作交付证明。"

func confirmedClausesFromBody(b M) []M {
	var out []M
	for _, p := range reviewPoints(b) {
		if p == nil {
			continue
		}
		if len(maps(p["contract_rule_refs"])) > 0 || flag(p, "project_contract_point") || len(maps(p["contract_sources"])) > 0 {
			out = append(out, p)
		}
	}
	return out
}

// hasStructuredGroupUnits reports whether the dossier uses structured document
// units (docx paragraphs, pdf/ocr/vlm pages, ppt slides, tables) eligible for
// grouped file-batch verification, keeping plain ungrouped .txt runs on unit mode.
func hasStructuredGroupUnits(b M, set evidenceSet) bool {
	if groupEligible(b, set) {
		return true
	}
	if !groupVersion(b) || activeDeliveryCount(set.files) <= 4 {
		return false
	}
	for _, p := range set.passages {
		if groupKey(p) != "" {
			return true
		}
	}
	return false
}

type decodedReceiptEntry struct {
	pointID    string
	receiptKey string
	receipt    M
}

// decodeReceiptArtifact decodes both bundled Stage-1 fb_receipt rows
// ({"receipts":[{"point_id","receipt_key","receipt"},...]}) and legacy
// per-point fb_receipt rows ({"point_id","receipt_key","receipt"}).
func decodeReceiptArtifact(payload M) []decodedReceiptEntry {
	if payload == nil {
		return nil
	}
	if list := maps(payload["receipts"]); len(list) > 0 {
		out := make([]decodedReceiptEntry, 0, len(list))
		for _, item := range list {
			pid := str(item, "point_id")
			rk := str(item, "receipt_key")
			rec := object(item["receipt"])
			if pid != "" && rk != "" && rec != nil {
				out = append(out, decodedReceiptEntry{pointID: pid, receiptKey: rk, receipt: rec})
			}
		}
		return out
	}
	pid := str(payload, "point_id")
	rk := str(payload, "receipt_key")
	rec := object(payload["receipt"])
	if pid == "" || rk == "" || rec == nil {
		return nil
	}
	return []decodedReceiptEntry{{pointID: pid, receiptKey: rk, receipt: rec}}
}

// hydrateAuditFromTempStore restores transient checkpoint blobs (text_checks,
// table_checks, point_batches, section_checks) omitted from hot ma_audits.body
// writes during file-batch execution (P1) so crash/restart/cancel/snapshot/retry
// always see the complete verified state.
func hydrateAuditFromTempStore(ctx context.Context, store tempArtifactStore, owner, auditID string, b M) bool {
	if store == nil || owner == "" || auditID == "" || b == nil {
		return false
	}
	arts, err := store.ListByAudit(ctx, owner, auditID)
	if err != nil || len(arts) == 0 {
		return false
	}
	changed := false
	pb := object(b["point_batches"])
	sc := object(b["section_checks"])
	var resultUpdates map[string]M
	for _, art := range arts {
		switch {
		case art.Name == "fb_frozen_checks":
			if len(object(b["text_checks"])) == 0 {
				if tc := object(art.Payload["text_checks"]); len(tc) > 0 {
					b["text_checks"] = tc
					changed = true
				}
			}
			if len(object(b["table_checks"])) == 0 {
				if tbl := object(art.Payload["table_checks"]); len(tbl) > 0 {
					b["table_checks"] = tbl
					changed = true
				}
			}
			if flag(art.Payload, "strict_started") && !flag(b, "strict_started") {
				b["strict_started"] = true
				changed = true
			}
			if root := str(art.Payload, "resume_root_id"); root != "" && str(b, "fb_root_id") == "" {
				b["fb_root_id"] = root
				changed = true
			}
			cov := object(b["coverage"])
			if cov == nil {
				cov = M{}
				b["coverage"] = cov
			}
			info := object(cov["rule_review"])
			if info == nil {
				info = M{}
				cov["rule_review"] = info
			}
			if ru := str(art.Payload, "review_unit"); ru != "" && str(info, "review_unit") != ru {
				info["review_unit"] = ru
				changed = true
			}
			if tg := num(art.Payload, "total_groups", 0); tg > 0 && num(info, "total_groups", 0) == 0 {
				info["total_groups"] = tg
				changed = true
			}
			if tu := num(art.Payload, "total_units", 0); tu > 0 && num(info, "total_units", 0) == 0 {
				info["total_units"] = tu
				changed = true
			}
			if fbt := num(art.Payload, "file_batches_total", 0); fbt > 0 && num(cov, "file_batches_total", 0) == 0 {
				cov["file_batches_total"] = fbt
				info["file_batches_total"] = fbt
				changed = true
			}
			if se := object(art.Payload["shared_evidence"]); se != nil && info["shared_evidence"] == nil {
				info["shared_evidence"] = se
				changed = true
			}
		case strings.HasPrefix(art.Name, "fb_receipt:"):
			for _, entry := range decodeReceiptArtifact(art.Payload) {
				if pb == nil {
					pb = M{}
					b["point_batches"] = pb
				}
				entries := object(pb[entry.pointID])
				if entries == nil {
					entries = M{}
					pb[entry.pointID] = entries
				}
				if entries[entry.receiptKey] == nil {
					entries[entry.receiptKey] = entry.receipt
					changed = true
				}
				if !flag(b, "strict_started") {
					b["strict_started"] = true
					changed = true
				}
			}
		case strings.HasPrefix(art.Name, "fb_section:"):
			pid := str(art.Payload, "point_id")
			sk := str(art.Payload, "section_key")
			rec := object(art.Payload["receipt"])
			if pid == "" || sk == "" || rec == nil {
				continue
			}
			if sc == nil {
				sc = M{}
				b["section_checks"] = sc
			}
			entries := object(sc[pid])
			if entries == nil {
				entries = M{}
				sc[pid] = entries
			}
			if entries[sk] == nil {
				entries[sk] = rec
				changed = true
			}
		case art.Name == "stage2_cross_screen":
			cov := object(b["coverage"])
			if cov == nil {
				cov = M{}
				b["coverage"] = cov
			}
			info := object(cov["rule_review"])
			if info == nil {
				info = M{}
				cov["rule_review"] = info
			}
			curState := str(cov, "cross_material_state")
			stage2Pending := curState == "" || curState == "pending" || curState == "running"
			if cmCov := object(art.Payload["cross_material_coverage"]); cmCov != nil && stage2Pending {
				cov["cross_material"] = cmCov
				if st := str(art.Payload, "cross_material_state"); st != "" {
					cov["cross_material_state"] = st
					info["cross_material_state"] = st
				}
				changed = true
			}
			if fbt := num(art.Payload, "file_batches_total", 0); fbt > 0 && (cov["file_batches_total"] == nil || stage2Pending) {
				cov["file_batches_total"] = fbt
				info["file_batches_total"] = fbt
				changed = true
			}
			if _, hasDone := art.Payload["file_batches_done"]; hasDone && (cov["file_batches_done"] == nil || stage2Pending) {
				fbd := max(0, num(art.Payload, "file_batches_done", 0))
				if fbt := num(cov, "file_batches_total", 0); fbt > 0 && fbd > fbt {
					fbd = fbt
				}
				cov["file_batches_done"] = fbd
				info["file_batches_done"] = fbd
				changed = true
			}
		case strings.HasPrefix(art.Name, "fb_result:"):
			pid := str(art.Payload, "point_id")
			res := object(art.Payload["result"])
			if pid == "" || res == nil {
				continue
			}
			if resultUpdates == nil {
				resultUpdates = map[string]M{}
			}
			if prev := resultUpdates[pid]; prev == nil || !pointFinished(prev) || str(prev, "strict_digest") == "" || (pointFinished(res) && str(res, "strict_digest") != "") {
				resultUpdates[pid] = res
			}
		}
	}
	if len(resultUpdates) > 0 {
		existing := maps(b["results"])
		byPID := make(map[string]M, len(existing)+len(resultUpdates))
		existingOrder := make([]string, 0, len(existing))
		for _, r := range existing {
			pid := str(r, "point_id")
			if pid == "" {
				continue
			}
			if _, seen := byPID[pid]; !seen {
				existingOrder = append(existingOrder, pid)
			}
			byPID[pid] = r
		}
		for pid, res := range resultUpdates {
			if cur := byPID[pid]; cur != nil {
				// Prefer a verified settled result (with strict_digest) over an
				// unverified/interrupted stub left by markStopped after SIGKILL.
				if !pointFinished(cur) || str(cur, "strict_digest") == "" || (pointFinished(res) && str(res, "strict_digest") != "") {
					byPID[pid] = res
				}
			} else {
				byPID[pid] = res
			}
		}
		ordered := make([]M, 0, len(byPID))
		for _, p := range maps(b["points"]) {
			pid := str(p, "id")
			if r := byPID[pid]; r != nil {
				ordered = append(ordered, r)
				delete(byPID, pid)
			}
		}
		for _, pid := range existingOrder {
			if r := byPID[pid]; r != nil {
				ordered = append(ordered, r)
				delete(byPID, pid)
			}
		}
		if len(byPID) > 0 {
			extraKeys := make(map[string]bool, len(byPID))
			for pid := range byPID {
				extraKeys[pid] = true
			}
			for _, pid := range sortedKeys(extraKeys) {
				ordered = append(ordered, byPID[pid])
			}
		}
		summarizeResults(b, ordered)
		changed = true
	}
	return changed
}

// syncFileBatchProgressFromOp projects committed file-batch progress counters
// (file_batches_done, file_batches_total, cross_material_state, coverage.cross_material,
// review_unit, total_groups) from opBody onto report["coverage"] and
// report["coverage"]["rule_review"]. It is strictly a no-op on non-file-batch
// (legacy v1-v6 / SHARE) reports and never fabricates missing fields.
func syncFileBatchProgressFromOp(report, opBody M, stopped bool) {
	if report == nil || !fileBatchReview(report) {
		return
	}
	cov := object(report["coverage"])
	if cov == nil {
		return
	}
	info := object(cov["rule_review"])
	if info != nil && opBody != nil {
		if str(info, "review_unit") != "group" && str(opBody, "review_unit") == "group" {
			info["review_unit"] = "group"
		}
		if num(info, "total_groups", 0) == 0 && num(opBody, "total_groups", 0) > 0 {
			info["total_groups"] = num(opBody, "total_groups", 0)
		}
		if num(info, "synthesis_steps_total", 0) == 0 && num(opBody, "synthesis_steps_total", 0) > 0 {
			copySynthesisSteps(info, opBody)
		}
	}
	for _, k := range []string{"file_batches_done", "file_batches_total"} {
		var best any
		bestVal := -1
		for _, src := range []M{cov, info, opBody} {
			if src == nil || src[k] == nil {
				continue
			}
			v := num(src, k, -1)
			if v >= 0 && v > bestVal {
				bestVal = v
				best = v
			}
		}
		if best != nil {
			cov[k] = best
			if info != nil {
				info[k] = best
			}
		}
	}
	crossRank := func(st string) int {
		switch st {
		case "pending":
			return 1
		case "running":
			return 2
		case "incomplete":
			return 3
		case "complete", "not_applicable":
			return 4
		default:
			return 0
		}
	}
	cm := object(cov["cross_material"])
	crossState := ""
	for _, st := range []string{
		str(cov, "cross_material_state"),
		str(info, "cross_material_state"),
		str(cm, "state"),
		str(opBody, "cross_material_state"),
	} {
		if crossRank(st) > crossRank(crossState) {
			crossState = st
		}
	}
	if stopped && crossState == "running" {
		crossState = "incomplete"
	}
	if crossState != "" {
		cov["cross_material_state"] = crossState
		if info != nil {
			info["cross_material_state"] = crossState
		}
		if cm == nil {
			cov["cross_material"] = M{"state": crossState}
		} else if str(cm, "state") == "" || (stopped && str(cm, "state") == "running") || crossRank(crossState) > crossRank(str(cm, "state")) {
			cm["state"] = crossState
		}
	}
}

// computeCrossScreenForSet runs the pure read-only Stage-2 cross-material
// screening over an immutable evidenceSet snapshot without mutating set.
func computeCrossScreenForSet(set evidenceSet) *crossScreenResult {
	var unitMap map[string][]crossUnit
	if set.index != nil {
		unitMap = crossUnitsFromIndex(set.index)
	} else {
		passages := make([]passage, len(set.reviewFacts))
		for i, f := range set.reviewFacts {
			passages[i] = f.original
		}
		unitMap = crossUnitsFromPassages(passages)
	}
	archives := snapshotArchives(set.files)
	profiles := make([]fileFactProfile, 0, len(set.files))
	ref := 0
	for _, f := range set.files {
		if archiveContainer(f, archives) {
			continue
		}
		ref++
		fid := str(f, "id")
		cloned := merge(M{}, f)
		cloned["file_ref"] = ref
		profiles = append(profiles, buildFileProfile(cloned, unitMap[fid]))
	}
	contractArchives := snapshotArchives(set.contracts)
	var contractUnits []crossUnit
	for _, cf := range set.contracts {
		if archiveContainer(cf, contractArchives) {
			continue
		}
		contractUnits = append(contractUnits, unitMap[str(cf, "id")]...)
	}
	res := screenDeliverySetWithContracts(profiles, contractUnits, nil, nil, nil)
	return &res
}

func applyCrossScreenToSet(set *evidenceSet, res *crossScreenResult) *crossScreenResult {
	if set == nil || res == nil {
		return nil
	}
	set.crossScreen = res
	if len(res.DuplicateClusters) > 0 {
		canon := map[string]string{}
		for _, cl := range res.DuplicateClusters {
			if len(cl.FileIDs) < 2 {
				continue
			}
			root := cl.FileIDs[0]
			for _, fid := range cl.FileIDs {
				canon[fid] = root
			}
		}
		set.dupCanonical = canon
		for i := range set.reviewFacts {
			if !set.reviewFacts[i].original.contract {
				if root := canon[str(set.reviewFacts[i].original.file, "id")]; root != "" {
					set.reviewFacts[i].original.dupCluster = root
				}
			}
		}
		for i := range set.passages {
			if !set.passages[i].contract {
				if root := canon[str(set.passages[i].file, "id")]; root != "" {
					set.passages[i].dupCluster = root
				}
			}
		}
	}
	return set.crossScreen
}

func runCrossScreenForSet(set *evidenceSet) *crossScreenResult {
	if set == nil {
		return nil
	}
	return applyCrossScreenToSet(set, computeCrossScreenForSet(*set))
}

func buildCrossMaterialCoverage(cs *crossScreenResult, set evidenceSet, state string) M {
	if cs == nil {
		return M{"state": state, "compared_pairs": 0, "total_pairs": 0}
	}
	nameByID := map[string]string{}
	for _, f := range set.files {
		nameByID[str(f, "id")] = str(f, "name")
	}
	for _, f := range set.contracts {
		nameByID[str(f, "id")] = str(f, "name")
	}
	locatorByUnit := func(unit int) string {
		if unit >= 1 && unit <= len(set.reviewFacts) {
			return str(set.reviewFacts[unit-1].original.seg, "locator_label")
		}
		return ""
	}
	quoteByUnit := func(unit int, fallback string) string {
		if fallback != "" {
			return fallback
		}
		if unit >= 1 && unit <= len(set.reviewFacts) {
			return strings.TrimSpace(set.reviewFacts[unit-1].original.text)
		}
		return ""
	}
	isContractUnit := func(unit int) bool {
		return unit >= 1 && unit <= len(set.reviewFacts) && set.reviewFacts[unit-1].original.contract
	}
	firstUnitOfFile := func(fid string) (int, string, string) {
		for i, f := range set.reviewFacts {
			if str(f.original.file, "id") == fid {
				return i + 1, str(f.original.seg, "locator_label"), strings.TrimSpace(f.original.text)
			}
		}
		return 0, "", ""
	}
	buildBridgeHops := func(b crossBridge) []M {
		seen := map[string]bool{}
		var refs []crossUnitRef
		push := func(u crossUnitRef) {
			if u.FileID == "" {
				return
			}
			k := fmt.Sprintf("%s#%d", u.FileID, u.Unit)
			if seen[k] {
				return
			}
			seen[k] = true
			refs = append(refs, u)
		}
		if len(b.Chain) > 0 {
			for _, u := range b.Chain {
				push(u)
			}
		} else {
			push(b.Source)
			for _, h := range b.Hops {
				push(crossUnitRef{FileID: h.FileID, FileName: h.FileName, Unit: h.Unit, Quote: h.Quote})
			}
			if b.Target != nil {
				push(*b.Target)
			}
		}
		// Ensure every intermediate alias hop from b.Hops is represented even if omitted from Chain.
		for _, h := range b.Hops {
			if h.FileID != "" {
				push(crossUnitRef{FileID: h.FileID, FileName: h.FileName, Unit: h.Unit, Quote: h.Quote})
			}
		}
		hops := make([]M, 0, len(refs))
		for idx, u := range refs {
			role := "intermediate"
			if idx == 0 {
				if isContractUnit(u.Unit) {
					role = "contract"
				} else {
					role = "source"
				}
			} else if idx == len(refs)-1 && len(refs) > 1 {
				role = "target"
			} else if isContractUnit(u.Unit) {
				role = "contract"
			} else {
				role = "alias"
			}
			fname := u.FileName
			if fname == "" {
				fname = nameByID[u.FileID]
			}
			hop := M{
				"file_id":   u.FileID,
				"file_name": fname,
				"role":      role,
			}
			if u.Unit > 0 {
				hop["unit"] = u.Unit
			}
			if loc := locatorByUnit(u.Unit); loc != "" {
				hop["locator_label"] = loc
			}
			if q := quoteByUnit(u.Unit, u.Quote); q != "" {
				hop["quote"] = q
			}
			hops = append(hops, hop)
		}
		return hops
	}
	unmatched := make([]M, 0, len(cs.UnmatchedFiles))
	for _, fid := range cs.UnmatchedFiles {
		unmatched = append(unmatched, M{
			"file_id": fid,
			"name":    nameByID[fid],
			"reason":  "未与其他交付材料形成显式配对或同模板文件族关联",
		})
	}
	bridges := make([]M, 0, len(cs.Obligations.Conflicts)+len(cs.Obligations.AmbiguousBridges)+len(cs.DuplicateClusters)+len(cs.Obligations.Matches))
	addBridge := func(label, kind, fromID, toID, loc, quote, status string, hops []M) {
		if fromID == "" {
			return
		}
		if toID == "" {
			toID = fromID
		}
		item := M{
			"id":           fmt.Sprintf("bridge-%d", len(bridges)+1),
			"label":        label,
			"from_file_id": fromID,
			"to_file_id":   toID,
			"status":       status,
		}
		if kind != "" {
			item["kind"] = kind
		}
		if loc != "" {
			item["locator_label"] = loc
		}
		if quote != "" {
			item["quote"] = quote
		}
		if len(hops) > 0 {
			item["hops"] = hops
		}
		bridges = append(bridges, item)
	}
	for _, b := range cs.Obligations.Conflicts {
		toID := b.Source.FileID
		if b.Target != nil && b.Target.FileID != "" {
			toID = b.Target.FileID
		} else if len(b.Chain) > 1 {
			toID = b.Chain[len(b.Chain)-1].FileID
		}
		addBridge("跨文件矛盾桥接", b.Kind, b.Source.FileID, toID, locatorByUnit(b.Source.Unit), b.Reason, "conflict", buildBridgeHops(b))
	}
	for _, b := range cs.Obligations.AmbiguousBridges {
		toID := b.Source.FileID
		if b.Target != nil && b.Target.FileID != "" {
			toID = b.Target.FileID
		} else if len(b.Chain) > 1 {
			toID = b.Chain[len(b.Chain)-1].FileID
		}
		lbl := "跨文件待核桥接"
		if b.Kind == "expired_alias_ambiguity" {
			lbl = "别名映射有效期待核"
		} else if b.Kind == "ambiguous_alias" {
			lbl = "别名映射存在冲突"
		}
		addBridge(lbl, b.Kind, b.Source.FileID, toID, locatorByUnit(b.Source.Unit), b.Reason, "uncertain", buildBridgeHops(b))
	}
	for _, dup := range cs.DuplicateClusters {
		if len(dup.FileIDs) >= 2 {
			dupHops := make([]M, 0, len(dup.FileIDs))
			byFile := map[string]crossUnitRef{}
			for _, u := range dup.MandatoryUnits {
				if _, ok := byFile[u.FileID]; !ok {
					byFile[u.FileID] = u
				}
			}
			for _, fid := range dup.FileIDs {
				u, loc, q := 0, "", ""
				if ref, ok := byFile[fid]; ok && ref.Unit > 0 {
					u, loc, q = ref.Unit, locatorByUnit(ref.Unit), quoteByUnit(ref.Unit, ref.Quote)
				} else {
					u, loc, q = firstUnitOfFile(fid)
				}
				hop := M{"file_id": fid, "file_name": nameByID[fid], "role": "duplicate"}
				if u > 0 {
					hop["unit"] = u
				}
				if loc != "" {
					hop["locator_label"] = loc
				}
				if q != "" {
					hop["quote"] = q
				}
				dupHops = append(dupHops, hop)
			}
			addBridge("疑似重复/改名重交文件", dup.Kind, dup.FileIDs[0], dup.FileIDs[1], str(dupHops[0], "locator_label"), fmt.Sprintf("检出重复文件簇（%s）：%s", dup.Kind, strings.Join(dup.FileIDs, ", ")), "conflict", dupHops)
		}
	}
	for _, b := range cs.Obligations.Matches {
		if len(b.Hops) > 0 || b.Tier == 3 {
			toID := b.Source.FileID
			if b.Target != nil && b.Target.FileID != "" {
				toID = b.Target.FileID
			}
			addBridge("跨文件多跳关联", b.Kind, b.Source.FileID, toID, locatorByUnit(b.Source.Unit), b.Reason, "matched", buildBridgeHops(b))
		}
	}
	rawSummary := crossScreenSummary(*cs)
	return M{
		"state":                  state,
		"compared_pairs":         cs.ComparedPairs,
		"total_pairs":            cs.TotalPairs,
		"unmatched_files":        unmatched,
		"bridge_evidence":        bridges,
		"digest":                 cs.Digest,
		"duplicate_clusters":     rawSummary["duplicate_clusters"],
		"families":               rawSummary["families"],
		"blocks_silent_pass":     cs.BlocksSilentPass,
		"manual_review_required": cs.ManualReviewRequired,
	}
}

func countDoneFileBatches(deliveryWindows []strictWindow, points []M, checked M) int {
	if len(deliveryWindows) == 0 || len(points) == 0 {
		return 0
	}
	ids := make([]string, len(points))
	packed := make([]string, len(points))
	for i, p := range points {
		ids[i] = str(p, "id")
		packed[i] = packedStrictPoint(p)
	}
	done := 0
	for _, w := range deliveryWindows {
		allDone := true
		for i := range points {
			if object(checked[ids[i]])[w.pointKeyPacked(packed[i])] == nil {
				allDone = false
				break
			}
		}
		if allDone {
			done++
		}
	}
	return done
}

func recordReceiptHazards(w strictWindow, receipt M, hazards map[int]byte) bool {
	if hazards == nil || receipt == nil {
		return false
	}
	labels, ok := sourceMarks(receipt)
	if !ok || len(labels) != len(w.sources) {
		return false
	}
	changed := false
	for n := range labels {
		code := labels[n]
		if hazardRank(code) >= hazardRank('U') && hazardRank(code) > hazardRank(hazards[w.first+n]) {
			hazards[w.first+n] = code
			changed = true
		}
	}
	return changed
}

func encodeHazardMap(hazards map[int]byte) M {
	out := M{}
	for u, code := range hazards {
		if hazardRank(code) >= hazardRank('U') {
			out[strconv.Itoa(u)] = string(code)
		}
	}
	return out
}

func decodeHazardMap(raw M, dst map[int]byte) {
	if raw == nil || dst == nil {
		return
	}
	for k, v := range raw {
		u, err := strconv.Atoi(k)
		if err != nil || u < 0 {
			continue
		}
		s, _ := v.(string)
		if len(s) != 1 {
			continue
		}
		code := s[0]
		if hazardRank(code) >= hazardRank('U') && hazardRank(code) > hazardRank(dst[u]) {
			dst[u] = code
		}
	}
}

func sameIntList(raw any, want []int) bool {
	var got []int
	switch list := raw.(type) {
	case nil:
		got = nil
	case []int:
		got = list
	case []any:
		got = make([]int, 0, len(list))
		for _, item := range list {
			got = append(got, num(M{"n": item}, "n", -1))
		}
	default:
		return false
	}
	if len(got) != len(want) {
		return false
	}
	for i := range want {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

type stage1JobMeta struct {
	ruleGroupIdx int
	fullGroup    []M
}

type strictRun struct {
	s     *Server
	ctx   context.Context
	owner string
	b     M
	set   evidenceSet
	model M
	issue string
	run   strictExecution
	proto auditProtocol

	useFileBatch      bool
	auditID           string
	resumeRootID      string
	tempStore         tempArtifactStore
	tempStoreDegraded bool
	pendingTemps      []tempArtifactWrite

	prompt           string
	windows          []strictWindow
	total            int
	grouped          bool
	fbPlan           fileBatchPlan
	deliveryWindows  []strictWindow
	contractBatches  []fileBatch
	allStage1Batches []fileBatch
	contractWindows  []strictWindow
	fbHazards        map[string]map[int]byte

	points    []M
	all       []M
	selected  map[string]int
	ordered   []M
	prior     map[string]M
	originals []M

	// Precomputed pointKey caches (read-only once initialized before workers start).
	allPointIDs      []string
	packedPoints     map[string]string
	windowKeys       [][]string                   // [winIdx][allPointIdx] -> pointKey
	pointKeysByPoint map[string][]string          // pointID -> [winIdx]pointKey
	pointKeyByWin    map[string]map[string]string // w.key -> pointID -> pointKey

	cov    M
	info   M
	paused bool
	plan   *sharedPlan

	inherited      M
	jobs           []strictGroup
	jobMeta        map[*strictGroup]stage1JobMeta
	checked        M
	checkedBatches int
	tempSections   map[string]M
	tempReceipts   map[string]M

	resultsChanged  bool
	stage           string
	ready           map[string]bool
	checkpoint      strictCheckpoint
	steps           synthesisSteps
	fullBodyFlushed bool

	initialSections M
	sections        M
	q               strictPipeline
	remaining       int
	stage2Done      bool
	precomputedCS   chan *crossScreenResult
	problems        map[string]string
	pending         []strictTask
}

// fileBatchBasePrompt computes the exact same base Stage-1 prompt as
// verificationPlan(b, set, model) without constructing and hashing legacy
// groupWindows on the common fast path.
func fileBatchBasePrompt(b M, set evidenceSet, model M) string {
	proto := auditProtocolFlags(b)
	set.compact = proto.Compact
	prefix := ""
	if role := str(object(model["audit_role"]), "content"); role != "" {
		prefix = "审核职责：" + role + "\n"
	}
	suffix := stageInstruction(set.reviewStage) + set.selectionPrompt()
	if proto.Compact {
		suffix += crossCheckPrompt
	}
	allPoints := reviewPoints(b)
	if proto.Ten {
		for _, p := range allPoints {
			if str(p, "execution_guidance") != "" {
				suffix += sharedReviewPrompt
				break
			}
		}
	}
	if !groupEligible(b, set) {
		return prefix + strictPrompt + suffix
	}
	if !strings.Contains(suffix, tableInstructions) {
		for _, f := range set.reviewFacts {
			if readingTableID(f.original) != "" {
				suffix += tableInstructions
				break
			}
		}
	}
	prompt := prefix + groupPrompt + suffix
	labels := proto.Compact && proto.GroupLabels
	if proto.Compact {
		prompt = prefix + compactGroupPrompt + suffix
	}
	if labels {
		prompt = prefix + labelGroupPrompt + suffix
	}
	// Fast O(N) verification that at least one pair merges (total < len(reviewFacts))
	// and no single unit approaches the window budget; otherwise fall back to
	// verificationPlan for exact edge-case parity.
	hasMerged := false
	maxUnitRunes := 0
	for i, f := range set.reviewFacts {
		src := f.original
		r0 := utf8.RuneCountInString(src.text)
		if r0 > maxUnitRunes {
			maxUnitRunes = r0
		}
		if !hasMerged && i+1 < len(set.reviewFacts) {
			if !(set.compact && fileNeedsManualReview(src.file)) {
				next := set.reviewFacts[i+1].original
				if groupCompatible(src, next) && r0+utf8.RuneCountInString(next.text) <= 1800 {
					hasMerged = true
				}
			}
		}
	}
	largest := 0
	for _, p := range allPoints {
		largest = max(largest, utf8.RuneCountInString(pack(strictInputPoint(p))))
	}
	if labels {
		largest += pointLabelReserve
	}
	budget := synthesisBudget(model, prompt) - largest - 128
	if hasMerged && maxUnitRunes < 4000 && budget > 8000 {
		return prompt
	}
	exact, _, _ := verificationPlan(b, set, model)
	return exact
}

func (r *strictRun) drainPrecomputedCrossScreen() {
	if r.precomputedCS != nil {
		<-r.precomputedCS
		r.precomputedCS = nil
	}
}

func (s *Server) runStrictPlan(ctx context.Context, owner string, b M, set evidenceSet, model M, issue string, run strictExecution) []M {
	r := &strictRun{
		s:     s,
		ctx:   ctx,
		owner: owner,
		b:     b,
		set:   set,
		model: model,
		issue: issue,
		run:   run,
	}
	defer r.drainPrecomputedCrossScreen()
	r.initProtocolAndTempStore()
	r.planFileBatchWindows()
	r.restoreFileBatchCheckpoints()
	r.buildStage1Jobs()

	if r.run.pipeline && r.remaining > 0 && !r.useFileBatch {
		// Resumed points can have every window but no valid synthesis.
		for i := range r.points {
			r.prepare(i)
		}
	}
	if !r.saveChecks() {
		return nil
	}
	// markReviewCoverage refreshes file checkbox metadata in place.
	// Always clone b["materials"]/b["contracts"] before parallel workers start
	// so concurrent readers of set.files/set.contracts never race with commits.
	for _, key := range []string{"materials", "contracts"} {
		if files := maps(r.b[key]); len(files) > 0 {
			clones := make([]M, len(files))
			for i, file := range files {
				clones[i] = merge(M{}, file)
			}
			r.b[key] = clones
		}
	}
	// Overlap pure read-only Stage-2 cross-material screening with Stage-1 HTTP
	// waits; results are applied on the collector goroutine only once remaining==0.
	if r.useFileBatch && r.remaining > 0 && !r.stage2Done {
		csSet := r.set
		ch := make(chan *crossScreenResult, 1)
		r.precomputedCS = ch
		go func() {
			ch <- computeCrossScreenForSet(csSet)
		}()
	}
	limit := max(1, num(r.model, "max_concurrency", 2))
	if r.set.fileBatch && str(r.model, "text_protocol") == textStream {
		limit = 1
	}
	if !r.q.run(r.ctx, limit, r.executeTask) {
		r.flushFull()
		return nil
	}
	r.flushFull()
	return r.ordered
}

func (r *strictRun) queueTemp(name string, payload M) {
	if r.tempStore == nil || r.owner == "" || r.tempStoreDegraded {
		return
	}
	// Deduplicate by name within the current pending batch, keeping latest payload.
	for i := range r.pendingTemps {
		if r.pendingTemps[i].name == name {
			r.pendingTemps[i].payload = payload
			r.pendingTemps[i].raw = nil
			return
		}
	}
	r.pendingTemps = append(r.pendingTemps, tempArtifactWrite{name: name, payload: payload})
}

func (r *strictRun) initProtocolAndTempStore() {
	r.proto = auditProtocolFlags(r.b)
	r.set.compact = r.proto.Compact
	r.set.layered = r.proto.Layered
	r.set.fileBatch = r.proto.FileBatch
	if r.proto.Indexed {
		r.set.index = buildEvidenceIndex(r.set, object(r.b["table_review"]))
	}

	r.useFileBatch = r.set.fileBatch && r.set.index != nil && hasStructuredGroupUnits(r.b, r.set) && shouldUseFileBatch(r.set, r.model)
	r.auditID = r.run.auditID
	if r.auditID == "" {
		r.auditID = str(r.b, "_audit_id")
	}
	if r.auditID == "" {
		r.auditID = str(r.b, "id")
	}
	if r.auditID == "" {
		r.auditID = "audit-local"
	}
	r.resumeRootID = r.run.resumeRootID
	if flag(r.b, "strict_retry") && str(r.b, "fb_root_id") != "" {
		r.resumeRootID = str(r.b, "fb_root_id")
	}
	if r.resumeRootID == "" {
		r.resumeRootID = str(r.b, "fb_root_id")
	}
	if r.resumeRootID == "" {
		r.resumeRootID = str(r.b, "resume_root_id")
	}
	if r.resumeRootID == "" {
		r.resumeRootID = r.auditID
	}
	if r.set.fileBatch {
		r.b["fb_root_id"] = r.resumeRootID
		r.tempStore = r.run.tempStore
		if r.tempStore == nil {
			if r.s.db != nil {
				r.tempStore = r.s.tempArtifacts()
			} else {
				r.tempStore = newMemTempArtifactStore()
			}
		}
	}

	r.fbHazards = map[string]map[int]byte{}
	r.tempSections = map[string]M{}
	r.tempReceipts = map[string]M{}
	r.problems = map[string]string{}

	r.points = maps(r.b["points"])
	r.all = reviewPoints(r.b)
	r.selected = make(map[string]int, len(r.points))
	r.ordered = make([]M, len(r.points))
	r.prior = priorFindings(r.b)
	r.originals = make([]M, len(r.points))
	for i, p := range r.points {
		r.selected[str(p, "id")] = i
		r.originals[i] = strictOriginal(r.b, r.prior[str(p, "id")])
	}
}

func (r *strictRun) initPointKeyCache() {
	r.allPointIDs = make([]string, len(r.all))
	r.packedPoints = make(map[string]string, len(r.all)+len(r.points))
	for i, p := range r.all {
		id := str(p, "id")
		r.allPointIDs[i] = id
		r.packedPoints[id] = packedStrictPoint(p)
	}
	for _, p := range r.points {
		id := str(p, "id")
		if _, ok := r.packedPoints[id]; !ok {
			r.packedPoints[id] = packedStrictPoint(p)
		}
	}
	r.windowKeys = make([][]string, len(r.windows))
	r.pointKeysByPoint = make(map[string][]string, len(r.packedPoints))
	r.pointKeyByWin = make(map[string]map[string]string, len(r.windows))
	for id := range r.packedPoints {
		r.pointKeysByPoint[id] = make([]string, len(r.windows))
	}
	for wi, w := range r.windows {
		winAllKeys := make([]string, len(r.all))
		byID := make(map[string]string, len(r.packedPoints))
		for id, packed := range r.packedPoints {
			key := w.pointKeyPacked(packed)
			byID[id] = key
			r.pointKeysByPoint[id][wi] = key
		}
		for pi, id := range r.allPointIDs {
			winAllKeys[pi] = byID[id]
		}
		r.windowKeys[wi] = winAllKeys
		r.pointKeyByWin[w.key] = byID
	}
}

func (r *strictRun) pointKey(w strictWindow, p M) string {
	id := str(p, "id")
	if byID := r.pointKeyByWin[w.key]; byID != nil {
		if key, ok := byID[id]; ok {
			return key
		}
	}
	if packed, ok := r.packedPoints[id]; ok {
		return w.pointKeyPacked(packed)
	}
	return w.pointKey(p)
}

func (r *strictRun) strictBatches(p M) []M {
	id := str(p, "id")
	if keys, ok := r.pointKeysByPoint[id]; ok {
		return strictBatchesByKeys(keys, object(r.checked[id]))
	}
	return strictBatches(r.windows, r.checked, p)
}

func (r *strictRun) countDoneFileBatches() int {
	if len(r.windowKeys) == 0 || len(r.allPointIDs) == 0 {
		return 0
	}
	done := 0
	for _, keys := range r.windowKeys {
		allDone := true
		for pi, id := range r.allPointIDs {
			if object(r.checked[id])[keys[pi]] == nil {
				allDone = false
				break
			}
		}
		if allDone {
			done++
		}
	}
	return done
}

func (r *strictRun) planFileBatchWindows() {
	planIssue := r.issue
	r.paused = r.issue != "" && r.proto.SharedEvidence && flag(r.b, "strict_retry")
	if r.paused {
		planIssue = ""
	}
	if r.useFileBatch {
		// makeSharedPlan is pure read-only over (b, set, model); overlap it with
		// Stage-0 contract ledger construction before mutating r.set/r.b.
		planSet := r.set
		planCh := make(chan *sharedPlan, 1)
		go func() {
			planCh <- makeSharedPlan(r.b, planSet, r.model, planIssue)
		}()

		// Stage 0: build/cache compact contract ledger (deterministic + confirmed clauses).
		ledger := r.s.buildContractLedger(r.owner, r.set, confirmedClausesFromBody(r.b))
		r.plan = <-planCh
		r.set.ledger = ledger
		r.queueTemp("stage0_ledger", M{
			"version":        ledger.Version,
			"ledger_key":     ledger.Key,
			"contract_units": ledger.ContractUnits,
			"prefix_runes":   ledger.PrefixRunes,
			"cache_hits":     ledger.CacheHits,
			"cache_misses":   ledger.CacheMisses,
			"resume_root_id": r.resumeRootID,
		})

		// Build Stage-1 prompt using the same compact/label protocol + ledger prefix note.
		r.prompt = fileBatchBasePrompt(r.b, r.set, r.model) + fileBatchLedgerPromptNote
		r.fbPlan = planFileBatchesInternal(r.set, r.model, r.prompt, ledger, r.all, false)
		labels := r.set.compact && r.proto.GroupLabels

		r.deliveryWindows = make([]strictWindow, len(r.fbPlan.Batches))
		deliveryGroups := 0
		deliveryUnits := 0
		modelSig := pack(pick(r.model, "id", "model_id", "text_protocol", "context_window"))
		preparedSpecs := prepareFileBatchPointSpecs(r.fbPlan.OrderedPoints)
		for i, fb := range r.fbPlan.Batches {
			w := fb.Window
			w.compact = r.set.compact
			w.labels = labels
			w.layered = r.set.layered
			batchFiles := attachBatchFileScoreKeys(fb.Files, r.set.index)
			fbKey := fileBatchKeyWithPreparedSpecs(fileBatchVersion, r.resumeRootID, ledger.Key, batchFiles, r.prompt, preparedSpecs)
			w.key = digest([]byte(strings.Join([]string{
				"fb-v1", fbKey, strconv.Itoa(fb.Index), strconv.Itoa(w.first), w.groupEndsJSON, modelSig,
			}, ":")))
			r.deliveryWindows[i] = w
			r.fbPlan.Batches[i].Window = w
			deliveryGroups += len(w.groups)
			deliveryUnits += len(w.sources)
		}

		// C1: Build genuine model-evaluated contract windows (never local fabricated N receipts,
		// never mixed with delivery files, batched cleanly across rules sharing each contract window).
		var contractGroups int
		r.contractBatches, contractGroups = planContractWindowsInternal(r.set, r.model, r.prompt, len(r.deliveryWindows)+1, deliveryGroups, labels, r.fbPlan.OrderedPoints, false)
		r.contractWindows = make([]strictWindow, len(r.contractBatches))
		contractUnits := 0
		for i, cb := range r.contractBatches {
			w := cb.Window
			w.compact = r.set.compact
			w.labels = labels
			w.layered = r.set.layered
			w.key = digest([]byte(strings.Join([]string{
				"fb-contract-v2", r.resumeRootID, ledger.Key, strconv.Itoa(i), strconv.Itoa(w.first), w.groupEndsJSON, modelSig,
			}, ":")))
			r.contractWindows[i] = w
			r.contractBatches[i].Window = w
			contractUnits += len(w.sources)
		}

		// Verify complete contiguous coverage across all reviewFacts; fall back cleanly if non-contiguous.
		if deliveryUnits+contractUnits == len(r.set.reviewFacts) && deliveryGroups+contractGroups > 0 {
			r.windows = make([]strictWindow, 0, len(r.deliveryWindows)+len(r.contractWindows))
			r.windows = append(r.windows, r.deliveryWindows...)
			r.windows = append(r.windows, r.contractWindows...)
			r.allStage1Batches = make([]fileBatch, 0, len(r.fbPlan.Batches)+len(r.contractBatches))
			r.allStage1Batches = append(r.allStage1Batches, r.fbPlan.Batches...)
			r.allStage1Batches = append(r.allStage1Batches, r.contractBatches...)
			r.total = deliveryGroups + contractGroups
		} else {
			r.useFileBatch = false
		}
	}

	if !r.useFileBatch {
		r.prompt, r.windows, r.total = verificationPlan(r.b, r.set, r.model)
		if r.set.index != nil {
			// A formerly pending table can become usable on resume. Invalidate
			// final decisions made with different table or comparison context.
			r.set.index.bindWindows(r.windows)
			if r.set.layered {
				bindLayeredWindows(r.windows)
			}
		}
	}
	r.s.recordVerificationPlan(r.ctx, r.b, r.set, r.total, len(r.windows))
	r.grouped = r.total > 0
	r.cov = object(r.b["coverage"])
	if r.cov == nil {
		r.cov = M{}
		r.b["coverage"] = r.cov
	}
	r.info = object(r.cov["rule_review"])
	if r.grouped {
		merge(r.info, M{"review_unit": "group", "total_groups": r.total})
	} else if str(r.info, "review_unit") == "group" {
		r.info["review_unit"], r.info["total_groups"] = "unit", 0
	}
	// Rebuild the frozen identities even when a temporary model outage
	// prevents new work. Otherwise a resume would discard completed points.
	if r.plan == nil {
		r.plan = makeSharedPlan(r.b, r.set, r.model, planIssue)
	}
	if !r.useFileBatch {
		r.s.planSharedEvidence(r.owner, r.b, r.set, r.model, r.prompt, r.windows, r.plan, r.info)
	} else {
		delete(r.info, "shared_evidence")
		if r.set.index != nil {
			r.set.index.requireDelivery = true
		}
		if r.set.ledger != nil {
			r.info["shared_evidence"] = M{
				"contract_units":        r.set.ledger.ContractUnits,
				"reused_contract_units": r.set.ledger.CacheHits,
				"delivery_units":        len(r.set.reviewFacts) - r.set.ledger.ContractUnits,
				"fact_count":            len(r.set.ledger.Clauses),
				"direct_points":         0,
			}
		}
	}
	r.initPointKeyCache()
}

// explicitFreshRerun reports whether a selected point had its inherited
// receipts intentionally cleared for a fresh rerun and must NOT be resurrected
// from parent tempStore rows.
func (r *strictRun) explicitFreshRerun(id string) bool {
	if _, isSelected := r.selected[id]; !isSelected {
		return false
	}
	if flag(r.b, "resume_full_text") {
		return false
	}
	return len(object(r.inherited[id])) == 0 && pointFinished(r.prior[id])
}

func (r *strictRun) restoreFileBatchCheckpoints() {
	r.inherited = object(r.b["point_batches"])
	if !r.useFileBatch {
		return
	}
	r.checked = M{}
	for _, p := range r.all {
		id := str(p, "id")
		r.checked[id] = M{}
		r.fbHazards[id] = map[int]byte{}
	}

	// Restore persisted receipts, section checks, and monotonic hazards from
	// tempStore for this exact task lineage (resumeRootID). Fresh audits have
	// a distinct resumeRootID so cross-task verdict reuse is strictly 0.
	if r.tempStore == nil || r.owner == "" || !flag(r.b, "strict_retry") {
		return
	}
	candidateAuditIDs := []string{r.auditID}
	if parentID := str(r.b, "_parent_audit_id"); parentID != "" && parentID != r.auditID {
		candidateAuditIDs = append(candidateAuditIDs, parentID)
	}
	if r.resumeRootID != "" && r.resumeRootID != r.auditID {
		candidateAuditIDs = append(candidateAuditIDs, r.resumeRootID)
	}
	for _, aid := range unique(candidateAuditIDs) {
		arts, err := r.tempStore.ListByAudit(r.ctx, r.owner, aid)
		if err != nil {
			continue
		}
		fromParent := aid != r.auditID
		for _, art := range arts {
			if str(art.Payload, "resume_root_id") != r.resumeRootID {
				continue
			}
			switch {
			case strings.HasPrefix(art.Name, "fb_receipt:"):
				for _, entry := range decodeReceiptArtifact(art.Payload) {
					if fromParent && r.explicitFreshRerun(entry.pointID) {
						continue
					}
					if r.tempReceipts[entry.pointID] == nil {
						r.tempReceipts[entry.pointID] = M{}
					}
					r.tempReceipts[entry.pointID][entry.receiptKey] = entry.receipt
				}
			case strings.HasPrefix(art.Name, "fb_hazards:"):
				pid := str(art.Payload, "point_id")
				if pid != "" && r.fbHazards[pid] != nil {
					if fromParent && r.explicitFreshRerun(pid) {
						continue
					}
					decodeHazardMap(object(art.Payload["hazards"]), r.fbHazards[pid])
				}
			case strings.HasPrefix(art.Name, "fb_section:"):
				pid := str(art.Payload, "point_id")
				sk := str(art.Payload, "section_key")
				rec := object(art.Payload["receipt"])
				if pid != "" && sk != "" && rec != nil {
					if fromParent && r.explicitFreshRerun(pid) {
						continue
					}
					if r.tempSections[pid] == nil {
						r.tempSections[pid] = M{}
					}
					r.tempSections[pid][sk] = rec
				}
			case strings.HasPrefix(art.Name, "fb_result:"):
				pid := str(art.Payload, "point_id")
				res := object(art.Payload["result"])
				if pid != "" && res != nil && pointFinished(res) && str(res, "strict_digest") != "" {
					if fromParent && r.explicitFreshRerun(pid) {
						continue
					}
					if old := r.prior[pid]; old == nil || !pointFinished(old) || str(old, "strict_digest") == "" {
						r.prior[pid] = res
					}
				}
			}
		}
	}
}

func (r *strictRun) buildStage1Jobs() {
	var jobMetas []stage1JobMeta
	if r.useFileBatch {
		// Plan Stage-1 jobs across ALL delivery windows AND contract windows
		// (4 mandatory rules first, optional rules in groupedPointOrder, bounded
		// by effectiveOutput). Every contract window receives genuine model
		// evaluation for every rule whose scope includes the contract (C1).
		for _, fb := range r.allStage1Batches {
			w := fb.Window
			for rgIdx, ruleGroup := range fb.RuleGroups {
				var pendingPoints []M
				for _, p := range ruleGroup {
					id := str(p, "id")
					key := r.pointKey(w, p)
					if object(r.checked[id])[key] != nil {
						continue
					}
					if local, blocked := r.plan.window(w, p); blocked {
						continue
					} else if local != nil {
						object(r.checked[id])[key] = local
						r.checkedBatches++
						continue
					}
					// Check inherited receipts (from b["point_batches"] or tempStore)
					// bound to this exact resumeRootID via w.key.
					var restored M
					if prev := object(r.inherited[id]); len(prev) > 0 {
						if rec := w.cachedByKey(p, key, prev); rec != nil && str(rec, "check_method") != "local" {
							restored = rec
						}
					}
					if restored == nil && len(r.tempReceipts[id]) > 0 {
						if rec := w.cachedByKey(p, key, r.tempReceipts[id]); rec != nil && str(rec, "check_method") != "local" {
							restored = rec
						}
					}
					if restored != nil {
						if len(r.fbHazards[id]) > 0 {
							if merged := retainFileBatchAlerts(w, key, restored, r.fbHazards[id]); merged != nil {
								restored = merged
							}
						}
						recordReceiptHazards(w, restored, r.fbHazards[id])
						object(r.checked[id])[key] = restored
						r.checkedBatches++
						continue
					}
					if _, ok := r.selected[id]; ok {
						pendingPoints = append(pendingPoints, p)
					}
				}
				if len(pendingPoints) > 0 {
					r.jobs = append(r.jobs, strictGroup{window: w, points: pendingPoints})
					jobMetas = append(jobMetas, stage1JobMeta{ruleGroupIdx: rgIdx, fullGroup: ruleGroup})
				}
			}
		}

		// Initialize 3-track progress counters on coverage & rule_review.
		totalPairs := activeDeliveryCount(r.set.files) * max(0, activeDeliveryCount(r.set.files)-1) / 2
		doneBatches := r.countDoneFileBatches()
		r.cov["file_batches_done"] = doneBatches
		r.cov["file_batches_total"] = len(r.windows)
		r.cov["cross_material_state"] = "pending"
		r.cov["cross_material"] = M{"state": "pending", "compared_pairs": 0, "total_pairs": totalPairs}
		r.info["file_batches_done"] = doneBatches
		r.info["file_batches_total"] = len(r.windows)
		r.info["cross_material_state"] = "pending"
	} else {
		r.jobs, r.checked, r.checkedBatches = planStrictChecks(r.prompt, r.windows, r.grouped, r.model, r.all, r.selected, r.inherited, r.plan)
		if r.set.fileBatch {
			// Clean short package fast path: run pure-Go Stage-2 local screening
			// (0 LLM calls) so cross_material coverage, duplicate-copy identity,
			// and anti-silent-pass protection work without adding extra model calls.
			cs := runCrossScreenForSet(&r.set)
			cmState := "complete"
			if activeDeliveryCount(r.set.files) <= 1 {
				cmState = "not_applicable"
			}
			r.cov["cross_material_state"] = cmState
			r.cov["cross_material"] = buildCrossMaterialCoverage(cs, r.set, cmState)
			r.info["cross_material_state"] = cmState
		}
	}

	r.b["point_batches"], r.b["strict_started"] = r.checked, true
	r.resultsChanged = !r.useFileBatch

	if flag(r.b, "strict_retry") && !r.useFileBatch {
		// A frozen, unselected conclusion counts only when it still
		// corresponds to this exact set of windows and their receipts.
		for _, p := range r.all {
			id := str(p, "id")
			old := r.prior[id]
			if _, ok := r.selected[id]; ok || !pointFinished(old) {
				continue
			}
			if batches := r.strictBatches(p); !r.reusableForPoint(batches, old, p) {
				r.checkedBatches -= len(object(r.checked[id]))
				delete(r.checked, id)
			}
		}
		for i, p := range r.points {
			// A user-requested fresh run deletes the original receipts.
			// Rebuilding the same local scope cannot resurrect its verdict.
			if r.proto.Ten && !flag(r.b, "resume_full_text") && len(object(r.inherited[str(p, "id")])) == 0 {
				continue
			}
			old := r.prior[str(p, "id")]
			if batches := r.strictBatches(p); r.reusableForPoint(batches, old, p) {
				r.acceptSynthesis(i, merge(M{}, old), batches)
			}
		}
	}

	// Full requests publish their evidence and verdict atomically. Discard
	// partial or stale candidates before projecting any progress.
	directPending := 0
	for i, p := range r.points {
		id := str(p, "id")
		if r.plan != nil && r.ordered[i] == nil && r.plan.points[id].readsEverything(len(r.set.reviewFacts)) {
			directPending++
		}
		if r.fullFor(id) != nil && r.ordered[i] == nil {
			r.checkedBatches -= len(object(r.checked[id]))
			r.checked[id] = M{}
		}
	}
	if sharing := object(r.info["shared_evidence"]); sharing != nil {
		sharing["direct_points"] = directPending
	}
	r.stage = "verifying"
	r.ready = make(map[string]bool, len(r.points))
	r.checkpoint = newStrictCheckpoint(r.b)
	if r.set.layered {
		r.steps = synthesisSteps{}
	}

	// P1: Mirror frozen text_checks & table_checks once into audit_temp so
	// crash/restart/snapshot/cancel can always hydrate full state without
	// rewriting ma_audits.body on intermediate checkpoints.
	if r.useFileBatch && r.tempStore != nil && r.owner != "" {
		r.queueTemp("fb_frozen_checks", M{
			"resume_root_id":     r.resumeRootID,
			"strict_started":     true,
			"text_checks":        r.b["text_checks"],
			"table_checks":       r.b["table_checks"],
			"review_unit":        str(r.info, "review_unit"),
			"total_groups":       num(r.info, "total_groups", 0),
			"total_units":        num(r.info, "total_units", 0),
			"file_batches_total": len(r.windows),
			"shared_evidence":    r.info["shared_evidence"],
		})
	}

	// Keep the readers independent from serialized checkpoint updates.
	previousSections := object(r.b["section_checks"])
	r.initialSections = M{}
	r.sections = M{}
	for id, checks := range previousSections {
		r.initialSections[id] = merge(M{}, object(checks))
		r.sections[id] = merge(M{}, object(checks))
	}
	for id, checks := range r.tempSections {
		if r.initialSections[id] == nil {
			r.initialSections[id] = M{}
		}
		if r.sections[id] == nil {
			r.sections[id] = M{}
		}
		for k, v := range checks {
			if object(r.initialSections[id])[k] == nil {
				object(r.initialSections[id])[k] = v
			}
			if object(r.sections[id])[k] == nil {
				object(r.sections[id])[k] = v
			}
		}
	}
	if r.grouped || r.set.index != nil {
		r.b["section_checks"] = r.sections
	}
	if !r.useFileBatch {
		if r.run.pipeline {
			prioritizeStrictJobs(r.jobs, r.all)
		}
		if r.set.layered {
			r.jobs = planContractBatches(r.jobs, r.model)
		}
	}
	r.q = newStrictPipeline(r.jobs, len(r.points))
	r.remaining = len(r.jobs)
	r.stage2Done = !r.useFileBatch
	if r.useFileBatch && len(jobMetas) == len(r.jobs) {
		r.jobMeta = make(map[*strictGroup]stage1JobMeta, len(r.jobs))
		for i := range r.jobs {
			r.jobMeta[&r.jobs[i]] = jobMetas[i]
		}
	}
}

func (r *strictRun) attach(i int, row M) {
	if old := r.originals[i]; old != nil {
		row["original_result"] = old
	}
	r.plan.describe(row, r.points[i], r.checked)
	r.ordered[i] = row
	r.resultsChanged = true
}

// A valid historical checkpoint saves the model call. Apply the current
// deterministic checks to its conclusion just as for a fresh synthesis.
func (r *strictRun) acceptSynthesis(i int, row M, batches []M) {
	// An authenticated v6 checkpoint already contains the combined issues.
	// Reattaching the same finding would duplicate reasons and suggestions.
	if r.proto.Unified && !(r.proto.Compact && str(row, "strict_digest") != "") {
		local := r.plan.explicitFinding(r.points[i], r.set)
		if r.proto.Compact && local != nil && pointFinished(row) {
			if r.proto.InspectionClock && flag(local, "synthesis_review_required") {
				row["synthesis_review_required"] = true
			}
			local = compactIssues(local, row)
		}
		row = combineRuleFinding(row, local)
	}
	if r.set.fileBatch && pointFinished(row) {
		if str(row, "strict_digest") == "" {
			row = applyCrossScreenAntiSilentPass(r.points[i], row, r.set)
		}
		if r.set.crossScreen != nil && r.set.crossScreen.Digest != "" {
			row["cross_screen_digest"] = r.set.crossScreen.Digest
		}
		if r.useFileBatch && r.set.ledger != nil && row["pulled_contract_units"] == nil {
			if pulled := expectedPulledContractUnits(r.set.ledger, r.points[i], r.set, batches); len(pulled) > 0 {
				row["pulled_contract_units"] = pulled
			}
		}
	}
	r.attach(i, row)
	if pointFinished(row) {
		row["strict_digest"] = strictDigest(batches, row)
	}
	if r.useFileBatch && r.tempStore != nil && r.owner != "" {
		pid := str(r.points[i], "id")
		r.queueTemp("fb_result:"+pid, M{
			"resume_root_id": r.resumeRootID,
			"point_id":       pid,
			"result":         row,
		})
	}
}

func (r *strictRun) reusableForPoint(batches []M, old M, p M) bool {
	if !reusableSynthesis(r.proto.Indexed, batches, old) {
		return false
	}
	if r.set.fileBatch && r.set.crossScreen != nil && r.set.crossScreen.Digest != "" {
		if str(old, "cross_screen_digest") != r.set.crossScreen.Digest {
			return false
		}
	}
	if r.useFileBatch && r.set.ledger != nil {
		expectedPulled := expectedPulledContractUnits(r.set.ledger, p, r.set, batches)
		if !sameIntList(old["pulled_contract_units"], expectedPulled) {
			return false
		}
	}
	return true
}

func (r *strictRun) fullFor(id string) *fullPointReview {
	if r.plan != nil && r.plan.points[id] != nil {
		return r.plan.points[id].full
	}
	return nil
}

func (r *strictRun) saveMode(forceFull bool) bool {
	if r.resultsChanged {
		summarizeResults(r.b, r.ordered)
		r.resultsChanged = false
	}
	if r.useFileBatch {
		doneBatches := r.countDoneFileBatches()
		r.cov["file_batches_done"] = doneBatches
		r.cov["file_batches_total"] = len(r.windows)
		r.info["file_batches_done"] = doneBatches
		r.info["file_batches_total"] = len(r.windows)
		r.info["cross_material_state"] = r.cov["cross_material_state"]
	}
	state := refreshStrictReview(r.b, r.info, false, r.checkpoint.counts)
	synthesisPercent := r.steps.project(r.info)

	progressFn := func(m M) {
		copyStrictProgress(m, r.info)
		updateLivePoints(m, r.b, r.stage, r.ready)
		m["stage"], m["rule_review_state"], m["checked_batches"] = r.stage, state, r.checkedBatches
		m["done_points"] = num(r.info, "synthesized_points", 0)
		base := 30
		if r.proto.Grouped && object(r.b["table_review"]) != nil {
			base = 40
		}
		m["percent"] = base + (80-base)*num(r.info, "checked_pairs", 0)/max(1, num(r.info, "total_pairs", 0)) + synthesisPercent
	}

	batchTemps := r.pendingTemps
	r.pendingTemps = nil

	// Pre-marshal all temp payloads outside s.writeOp / ma_users FOR UPDATE.
	var prepErr error
	if len(batchTemps) > 0 {
		batchTemps, prepErr = prepareTempArtifactWrites(batchTemps)
	}

	var bodyJSON string
	if !r.useFileBatch || r.tempStore == nil || r.tempStoreDegraded || forceFull || prepErr != nil {
		bodyJSON = r.checkpoint.snapshot(r.b)
	}

	// Atomic running-guarded commit: when persistWithTemp is wired (real DB),
	// all temp writes AND progress commit inside s.writeOp ONLY IF
	// Operation.Status == "running", so late replies after POST /cancel can
	// NEVER write fb_result/fb_receipt/fb_section or mutate a cancelled audit!
	if r.run.persistWithTemp != nil {
		if prepErr != nil {
			r.tempStoreDegraded = true
			r.s.event(r.ctx, "audit.temp_persist_failed", "error", M{
				"audit_id": r.auditID,
				"error":    prepErr.Error(),
			})
			saved := r.run.persist(bodyJSON, progressFn)
			if saved && forceFull {
				r.fullBodyFlushed = true
			}
			return saved
		}
		saved, tempErr := r.run.persistWithTemp(bodyJSON, batchTemps, progressFn)
		if tempErr != nil {
			r.tempStoreDegraded = true
			r.s.event(r.ctx, "audit.temp_persist_failed", "error", M{
				"audit_id": r.auditID,
				"error":    tempErr.Error(),
			})
			saved = r.run.persist(r.checkpoint.snapshot(r.b), progressFn)
		}
		if saved && forceFull {
			r.fullBodyFlushed = true
		}
		return saved
	}

	// Unit-test path (in-memory tempStore + custom persist callback): guard
	// temp writes with run.active so cancelled runs never leak late rows.
	if prepErr != nil {
		r.tempStoreDegraded = true
		r.s.event(r.ctx, "audit.temp_persist_failed", "error", M{
			"audit_id": r.auditID,
			"error":    prepErr.Error(),
		})
	} else if len(batchTemps) > 0 && r.tempStore != nil && r.owner != "" {
		if r.run.active != nil && !r.run.active() {
			return false
		}
		if failedName, err := putTempArtifactBatch(r.ctx, r.tempStore, r.owner, r.auditID, batchTemps); err != nil {
			r.tempStoreDegraded = true
			ev := M{"audit_id": r.auditID, "error": err.Error()}
			if failedName != "" {
				ev["artifact"] = failedName
			}
			r.s.event(r.ctx, "audit.temp_persist_failed", "error", ev)
			bodyJSON = r.checkpoint.snapshot(r.b)
		}
	}
	saved := r.run.persist(bodyJSON, progressFn)
	if saved && forceFull {
		r.fullBodyFlushed = true
	}
	return saved
}

func (r *strictRun) save() bool {
	return r.saveMode(false)
}

func (r *strictRun) flushFull() {
	if !r.useFileBatch || r.tempStore == nil || r.fullBodyFlushed {
		return
	}
	// Flush complete ma_audits.body ONCE ONLY while the operation is still
	// running (via saveMode(true) -> s.writeOp). NEVER overwrite an already
	// cancelled or stopped audit outside s.writeOp!
	_ = r.saveMode(true)
}

func (r *strictRun) failure(i int, msg string) M {
	if msg == "" {
		msg = "未取得完整的原文核验或综合判断回执。"
	}
	row := finding(r.points[i], "incomplete", "ai", "strict_incomplete", msg, "请继续审核未完成项。", nil)
	if r.set.layered {
		row["synthesis_protocol"] = 3
	}
	return row
}

// Keep the technical failure as the result. A same-visit clock alert
// still needs its references and manual hold during an outage or a
// failed window, including when a stronger local issue came first.
func (r *strictRun) incompleteWindow(i int, msg string) M {
	row := r.failure(i, msg)
	if !r.proto.Unified || r.paused && !r.proto.InspectionClock {
		return row
	}
	local := r.plan.explicitFinding(r.points[i], r.set)
	manual := r.proto.InspectionClock && flag(local, "synthesis_review_required")
	if local != nil && (!r.paused || manual) {
		row["reason_detail"] = str(row, "reason") + "\n【规则核验】" + str(local, "reason")
		row["citations"] = local["citations"]
		if manual {
			row["synthesis_review_required"] = true
			if detail := str(local, "reason_detail"); detail != "" {
				row["reason_detail"] = str(row, "reason_detail") + "\n" + detail
			}
		}
	}
	return row
}

func (r *strictRun) prepare(i int) {
	p := r.points[i]
	id := str(p, "id")
	if r.ordered[i] != nil || r.ready[id] {
		return
	}
	if r.paused {
		r.attach(i, r.incompleteWindow(i, r.issue))
		return
	}
	if r.fullFor(id) != nil {
		r.steps.plan(id, 0)
		r.ready[id] = true
		r.pending = append(r.pending, strictTask{point: i})
		return
	}
	if batches := r.strictBatches(p); len(batches) > 0 {
		if r.plan != nil {
			if task := r.plan.points[id]; task != nil && task.local != nil {
				r.acceptSynthesis(i, task.local, batches)
				delete(r.sections, id)
				return
			}
		}
		r.steps.plan(id, 0)
		r.ready[id] = true
		r.pending = append(r.pending, strictTask{point: i, batches: batches})
	} else if r.remaining == 0 {
		if r.plan != nil && r.plan.blocked[id] {
			r.problems[id] = "本项依赖的原文尚未核验完整。已保留其他材料的有效记录，请补核缺失段落。"
		}
		r.attach(i, r.incompleteWindow(i, r.problems[id]))
	}
}

func (r *strictRun) runStage2CrossScreen() {
	// Stage 2: pure-Go cross-material screening over all delivery files
	// + contract units (C(N,2) pairs, 0 LLM calls) prior to Stage-3 synthesis.
	r.cov["cross_material_state"] = "running"
	if cm := object(r.cov["cross_material"]); cm != nil {
		cm["state"] = "running"
	}
	r.info["cross_material_state"] = "running"
	var cs *crossScreenResult
	if r.precomputedCS != nil {
		res := <-r.precomputedCS
		r.precomputedCS = nil
		cs = applyCrossScreenToSet(&r.set, res)
	} else {
		cs = runCrossScreenForSet(&r.set)
	}
	cmState := "complete"
	if activeDeliveryCount(r.set.files) <= 1 {
		cmState = "not_applicable"
	}
	cmCoverage := buildCrossMaterialCoverage(cs, r.set, cmState)
	r.cov["cross_material_state"] = cmState
	r.cov["cross_material"] = cmCoverage
	r.info["cross_material_state"] = cmState
	r.stage2Done = true

	// On retry/resume, revalidate BOTH unselected points' inherited
	// receipts and selected points' prior conclusions against the exact
	// cross-screen digest and pulled contract units (C2/C3).
	if flag(r.b, "strict_retry") {
		for _, p := range r.all {
			id := str(p, "id")
			old := r.prior[id]
			if _, ok := r.selected[id]; ok || !pointFinished(old) {
				continue
			}
			if batches := r.strictBatches(p); !r.reusableForPoint(batches, old, p) {
				r.checkedBatches -= len(object(r.checked[id]))
				delete(r.checked, id)
				r.checkpoint.changed(id)
			}
		}
		for i, p := range r.points {
			if r.ordered[i] != nil {
				continue
			}
			id := str(p, "id")
			if r.explicitFreshRerun(id) {
				continue
			}
			old := r.prior[id]
			if batches := r.strictBatches(p); r.reusableForPoint(batches, old, p) {
				r.acceptSynthesis(i, merge(M{}, old), batches)
			}
		}
	}

	// Record exact verified-complete window count (never len(r.windows) blindly)
	// AFTER retry/resume revalidation so stage2_cross_screen never inflates
	// file_batches_done on failed, partial, or invalidated runs.
	doneBatches := r.countDoneFileBatches()
	r.cov["file_batches_done"] = doneBatches
	r.cov["file_batches_total"] = len(r.windows)
	r.info["file_batches_done"] = doneBatches
	r.info["file_batches_total"] = len(r.windows)
	if cs != nil {
		r.queueTemp("stage2_cross_screen", merge(crossScreenSummary(*cs), M{
			"resume_root_id":          r.resumeRootID,
			"cross_material_state":    cmState,
			"cross_material_coverage": cmCoverage,
			"file_batches_done":       doneBatches,
			"file_batches_total":      len(r.windows),
		}))
	}
}

func (r *strictRun) saveChecks() bool {
	if r.remaining == 0 {
		if r.useFileBatch && !r.stage2Done {
			r.runStage2CrossScreen()
		}
		r.stage = "synthesizing"
		if r.set.index != nil {
			r.b["index_summary"] = r.set.index.summary(r.all, r.checked)
		}
		for i := range r.points {
			r.prepare(i)
		}
	}
	// Publish only after the same transaction durably stores the
	// receipts and projects the matching per-point progress.
	if !r.save() {
		return false
	}
	for _, task := range r.pending {
		r.q.ready <- task
	}
	r.pending = r.pending[:0]
	if r.remaining == 0 {
		close(r.q.ready)
	}
	return true
}

func (r *strictRun) collectBatch(g *strictGroup, a strictAnswer, final bool) bool {
	acceptedNew := 0
	for _, p := range g.points {
		id := str(p, "id")
		receipt := a.accepted[id]
		if receipt == nil {
			if a.problem != "" {
				r.problems[id] = a.problem
			}
			continue
		}
		key := r.pointKey(g.window, p)
		if r.useFileBatch && len(r.fbHazards[id]) > 0 {
			receipt = retainFileBatchAlerts(g.window, key, receipt, r.fbHazards[id])
			if receipt == nil {
				r.problems[id] = "补核回执与上次定位的冲突或疑点不一致。"
				continue
			}
		} else if r.plan != nil && r.plan.points[id] != nil && len(r.plan.points[id].fallbackAlerts) > 0 {
			receipt = retainWindowAlerts(g.window, key, receipt, r.plan.points[id].fallbackAlerts)
			if receipt == nil {
				r.problems[id] = "补核回执与上次定位的冲突或疑点不一致。"
				continue
			}
		}
		entries := object(r.checked[id])
		if entries[key] != nil {
			continue // already persisted before a reduced retry
		}
		entries[key] = receipt
		r.checkpoint.changed(id)
		r.checkedBatches++
		acceptedNew++
		if r.useFileBatch {
			if recordReceiptHazards(g.window, receipt, r.fbHazards[id]) {
				r.queueTemp("fb_hazards:"+id, M{
					"resume_root_id": r.resumeRootID,
					"point_id":       id,
					"hazards":        encodeHazardMap(r.fbHazards[id]),
				})
			}
		}
		if r.run.pipeline && !r.useFileBatch {
			r.prepare(r.selected[id])
		}
	}
	if r.useFileBatch && acceptedNew > 0 {
		meta := r.jobMeta[g]
		bundlePoints := meta.fullGroup
		if len(bundlePoints) == 0 {
			bundlePoints = g.points
		}
		bundle := make([]M, 0, len(bundlePoints))
		for _, p := range bundlePoints {
			id := str(p, "id")
			key := r.pointKey(g.window, p)
			if rec := object(r.checked[id])[key]; rec != nil {
				bundle = append(bundle, M{
					"point_id":    id,
					"receipt_key": key,
					"receipt":     rec,
				})
			}
		}
		if len(bundle) > 0 {
			// C3 + Stage-C bundling: include window batch number, w.key prefix,
			// and per-window rule-group index so a large file spanning multiple
			// windows never overwrites earlier windows, while all rules sharing
			// one (window, job) commit as a single audit_temp row.
			winKeyPrefix := g.window.key[:min(16, len(g.window.key))]
			receiptArtName := fmt.Sprintf("fb_receipt:%d:%s:g%d", num(g.window.input, "batch", 0), winKeyPrefix, meta.ruleGroupIdx)
			r.queueTemp(receiptArtName, M{
				"resume_root_id": r.resumeRootID,
				"receipts":       bundle,
			})
		}
	}
	if final {
		r.remaining--
	}
	return r.saveChecks()
}

func (r *strictRun) executeTask(work context.Context, task strictTask, commit func(strictCommit) bool) {
	if g := task.check; g != nil {
		store := func(a strictAnswer, final bool) bool {
			return commit(func() bool { return r.collectBatch(g, a, final) })
		}
		answer := strictAnswer{problem: r.issue}
		if r.issue == "" {
			answer = r.s.strictBatch(work, r.owner, r.model, r.prompt, *g, r.run.active,
				func(part strictAnswer) bool { return store(part, false) })
		}
		store(answer, true)
		return
	}
	i := task.point
	id := str(r.points[i], "id")
	progress := sectionProgress{cache: object(r.initialSections[id]), save: func(key string, receipt M) bool {
		return commit(func() bool {
			if r.sections[id] == nil {
				r.sections[id] = M{}
			}
			object(r.sections[id])[key] = receipt
			r.steps.advance(id)
			if r.useFileBatch {
				r.queueTemp(fmt.Sprintf("fb_section:%s:%s", id, key[:min(24, len(key))]), M{
					"resume_root_id": r.resumeRootID,
					"point_id":       id,
					"section_key":    key,
					"receipt":        receipt,
				})
			}
			return r.save()
		})
	}}
	if r.set.layered {
		progress.plan = func(n int) bool {
			return commit(func() bool {
				if prev, ok := r.steps[id]; ok && prev.done == 0 && prev.total == n+1 {
					return r.run.active == nil || r.run.active()
				}
				r.steps.plan(id, n)
				return r.save()
			})
		}
		progress.reused = func() bool {
			return commit(func() bool { r.steps.advance(id); return r.save() })
		}
	}
	var row M
	full := r.fullFor(id)
	if full != nil && r.issue == "" {
		full.saveHazards = func(record M) bool {
			return commit(func() bool {
				prior := object(r.sections[id])
				if prior == nil {
					prior = M{}
					r.sections[id] = prior
				}
				if str(object(prior[openEvidenceKey]), "hash") == str(record, "hash") {
					return true
				}
				prior[openEvidenceKey] = record
				return r.save()
			})
		}
		if !full.restoreHazards(object(object(r.initialSections[id])[openEvidenceKey])) {
			row = r.failure(i, "待核冲突标记未通过原文校验，不能沿用本次续核。")
		} else {
			row, task.batches = r.s.fullPointSynthesis(work, r.owner, r.points[i], full, r.run.active)
		}
	} else if r.issue == "" {
		row = r.s.strictSynthesis(work, r.owner, r.points[i], r.set, r.model, task.batches, r.originals[i], r.run.active, progress)
		// Seeing fewer related rows after a length fallback must not
		// remove the full-review warning or permit automatic approval.
		if r.plan != nil && r.plan.points[id] != nil && r.plan.points[id].fallbackAlerts != nil && str(row, "verdict") == "doubt" {
			row["synthesis_review_required"] = true
		}
	}
	commit(func() bool {
		if full != nil && full.outputLimited {
			if r.sections[id] == nil {
				r.sections[id] = M{}
			}
			object(r.sections[id])[fullLimitKey] = full.binding
		}
		if full != nil && pointFinished(row) {
			if len(task.batches) != len(r.windows) || len(r.windows) == 0 {
				row = r.failure(i, "逐组回执未收齐。")
			} else {
				entries := M{}
				for j, w := range r.windows {
					entries[r.pointKey(w, r.points[i])] = task.batches[j]
				}
				r.checked[id] = entries
				r.checkedBatches += len(entries)
				r.checkpoint.changed(id)
				r.b["index_summary"] = r.set.index.summary(r.all, r.checked)
			}
		}
		if pointFinished(row) {
			r.steps.advance(id)
			delete(r.sections, id)
		}
		if row == nil {
			row = r.failure(i, r.issue)
		}
		r.acceptSynthesis(i, row, task.batches)
		return r.save()
	})
}

// A deterministic issue cannot be overruled by a model pass. A failed
// synthesis remains unfinished even when the system has found a real issue.
func combineRuleFinding(row, local M) M {
	if local == nil {
		return row
	}
	if !pointFinished(row) {
		local["synthesis_incomplete"] = true
		detail := str(local, "reason_detail")
		if detail == "" {
			detail = str(local, "reason")
		}
		local["reason_detail"] = detail + "\n【综合核验未完成】" + str(row, "reason")
	}
	merge(local, pick(row, "synthesis_protocol", "synthesis_context_window", "synthesis_section_error", "synthesis_sections", "synthesis_sections_done", "synthesis_units", "synthesis_direct_units", "synthesis_review_required", "pulled_contract_units", "cross_screen_digest"))
	if num(row, "synthesis_protocol", 0) == 3 && !pointFinished(row) {
		// The local verdict retains its own diagnostic. Preserve the precise
		// cause of the incomplete synthesis in the secondary field.
		if code := str(row, "synthesis_section_error"); code == "" || code == "layered_final_invalid" {
			local["synthesis_section_error"] = str(row, "diagnostic_code")
		}
	}
	if str(row, "diagnostic_code") == "unresolved_group_evidence" {
		local["synthesis_review_required"] = true
	}
	if n := num(row, "omitted_related", 0); n > 0 {
		local["omitted_related"] = n
		local["reason_detail"] = str(local, "reason_detail") + "\n【综合证据范围】" + str(row, "reason_detail")
	}
	return local
}
