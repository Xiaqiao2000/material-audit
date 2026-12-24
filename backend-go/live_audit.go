package main

// Keep the polling projection on the operation. Reports may contain megabytes
// of evidence that the progress endpoint should never read or decode.
func initLiveAudit(meta M, points []M) {
	states := make([]M, 0, len(points))
	for _, p := range points {
		states = append(states, M{"point_id": p["id"], "state": "queued"})
	}
	meta["point_states"], meta["results_version"] = states, 0
	meta["remaining_points"], meta["pending_tables"] = len(states), 0
	meta["published_counts"] = emptyVerdictCounts()
}

func liveAuditFields(meta M) M {
	if meta["results_version"] == nil {
		return nil
	}
	return pick(meta, "results_version", "point_states", "remaining_points", "pending_tables")
}

// table_done and table_total can refer to batches or score items.
func liveAuditTables(meta, report M) {
	if meta["results_version"] == nil {
		return
	}
	pending := 0
	for _, table := range maps(object(report["table_review"])["tables"]) {
		if str(table, "state") != "complete" {
			pending++
		}
	}
	meta["pending_tables"] = pending
}

func livePointComplete(row M) bool {
	// A local warning can coexist with a failed model synthesis.
	// Partial 1-2 file batch receipts must never count as settled conclusions.
	return pointFinished(row) && str(row, "strict_digest") != "" && !flag(row, "file_batch_partial")
}

// liveCrossMaterialReady reports whether cross-material screening has completed
// (or is not applicable / absent for legacy protocols). Partial file-batch runs
// prior to full cross-material screening must never publish completed rules.
func liveCrossMaterialReady(report M) bool {
	cov := object(report["coverage"])
	if cov == nil {
		return true
	}
	state := str(cov, "cross_material_state")
	if state == "" {
		if cm := object(cov["cross_material"]); cm != nil {
			state = str(cm, "state")
		}
	}
	if state == "" {
		return true
	}
	return state == "complete" || state == "not_applicable"
}

// Called in the transaction that persists results. Count a settled row once.
// Partial windows, section checkpoints and repeated saves do not advance the
// version. On a partial retry only the current selection is tracked.
func updateLiveAudit(meta, report M, stage string) {
	updateLivePoints(meta, report, stage, nil)
}

// Some points can already be in synthesis while others are still checking
// their source windows. The overall stage stays monotone in either case.
func updateLivePoints(meta, report M, stage string, ready map[string]bool) {
	if meta["results_version"] == nil {
		return
	}
	liveAuditTables(meta, report)
	rows := make(map[string]M)
	for _, row := range maps(report["results"]) {
		rows[str(row, "point_id")] = row
	}
	version := num(meta, "results_version", 0)
	states := maps(meta["point_states"])
	remaining := len(states)
	counts := emptyVerdictCounts()
	crossReady := liveCrossMaterialReady(report)
	for _, item := range states {
		row := rows[str(item, "point_id")]
		next := "checking"
		switch {
		case !crossReady && stage != "finished":
			// Never publish a rule or increment results_version prior to full
			// cross-material screening + synthesis.
			if stage == "synthesizing" || ready[str(item, "point_id")] {
				next = "synthesizing"
			}
		case crossReady && livePointComplete(row):
			next = "completed"
			remaining--
			verdict := str(row, "verdict")
			counts[verdict] = num(counts, verdict, 0) + 1
		case flag(row, "file_batch_partial") && stage != "finished":
			// Partial 1-2 file batch rows stay in checking until synthesis settles.
			next = "checking"
		case row != nil || stage == "finished":
			next = "failed"
		case stage == "synthesizing" || ready[str(item, "point_id")]:
			next = "synthesizing"
		}
		if (next == "completed" || next == "failed") && item["state"] != next {
			version++
		}
		item["state"] = next
	}
	meta["results_version"], meta["remaining_points"] = version, remaining
	if stage == "finished" {
		delete(meta, "published_counts")
	} else {
		meta["published_counts"] = counts
	}
}

func exposeLiveAudit(report, meta M, status string) {
	if meta["results_version"] == nil {
		return
	}
	merge(report, liveAuditFields(meta))
	if active(status) {
		// Diagnostics remain in the checkpoint and terminal report. Publish
		// only verified rows and their matching summary while running, and
		// never publish prior to cross-material screening completion.
		var published []M
		if liveCrossMaterialReady(report) {
			for _, row := range maps(report["results"]) {
				if livePointComplete(row) {
					published = append(published, row)
				}
			}
		}
		summarizeResults(report, published)
	}
}
