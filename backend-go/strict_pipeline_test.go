package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// The first four points share two full windows with each other, and the
// last window with five more points. No scheduling change may split them.
func TestStrictPipelineGateway(t *testing.T) {
	for _, version := range []int{indexedReviewVersion, groupReviewVersion} {
		t.Run(fmt.Sprint(version), func(t *testing.T) {
			strictGatewayRun(t, version, version == indexedReviewVersion, 0)
		})
	}
}

// Exercise both schedules with identical v4 requests and simulated latency.
// The timer starts at verification planning and ends at the last checkpoint.
// There is no file parsing, table work, DB or external service in this timing.
func BenchmarkStrictPipelineGateway(b *testing.B) {
	for _, mode := range []string{"Staged", "Pipelined"} {
		b.Run(mode, func(b *testing.B) {
			var first, total time.Duration
			for b.Loop() {
				f, d := strictGatewayRun(b, indexedReviewVersion, mode == "Pipelined", 10*time.Millisecond)
				first += f
				total += d
			}
			b.ReportMetric(float64(first.Microseconds())/float64(b.N)/1000, "ms/first")
			b.ReportMetric(float64(total.Microseconds())/float64(b.N)/1000, "ms/total")
		})
	}
}

func strictGatewayRun(t testing.TB, version int, pipeline bool, latency time.Duration) (first, total time.Duration) {
	const units, count, checkCalls = 130, 34, 22
	withGap := latency == 0
	var points []M
	for i := 0; i < count; i++ {
		points = append(points, M{"id": fmt.Sprintf("p%02d", i), "standard": "核对记录"})
	}
	file := M{"id": "a", "name": "合成.txt", "parse_version_id": "v1", "checkbox_state": "pending"}
	set := evidenceSet{files: []M{file}}
	for i := 0; i < units; i++ {
		item := factPassage("a", fmt.Sprintf("第 %d 项核对记录", i+1), false)
		item.file, item.seg["id"] = file, fmt.Sprint(i)
		set.passages = append(set.passages, item)
		set.reviewFacts = append(set.reviewFacts, reviewFact{offset: i, original: item})
	}
	body := M{"review_version": version, "points": points, "materials": set.files,
		"coverage": M{"state": "complete", "rule_review": M{"total_units": units}}}
	ctx, cancel := context.WithTimeout(withAuditModelState(context.Background()), 10*time.Second)
	defer cancel()
	meta := M{}
	initLiveAudit(meta, points)
	var active, reads, syntheses atomic.Int32
	var retry atomic.Bool
	var mu sync.Mutex
	checked := map[string][]int{}
	durable := map[string]bool{}
	gate := make(chan struct{})
	var begin time.Time
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if active.Add(1) > 2 {
			t.Error("combined model concurrency exceeded")
		}
		defer active.Add(-1)
		var request struct{ Messages []M }
		if json.NewDecoder(r.Body).Decode(&request) != nil || len(request.Messages) != 2 {
			t.Error("invalid gateway request")
			return
		}
		task := unpack(str(request.Messages[1], "content"))
		time.Sleep(latency)
		var reply M
		switch str(task, "task") {
		case "strict_review":
			reads.Add(1)
			group := maps(task["points"])
			if pipeline && withGap && str(group[0], "id") >= "p04" {
				select {
				case <-gate:
				case <-ctx.Done():
					t.Error("first conclusion waited for unrelated checks")
					return
				}
			}
			start := num(task, "first_unit", 0)
			originals := maps(task["units"])
			var unrelated []int
			for i := range originals {
				if str(originals[i], "text") != set.reviewFacts[start-1+i].original.text {
					t.Error("original text changed")
				}
				if i > 0 {
					unrelated = append(unrelated, i+1)
				}
			}
			var rows []M
			for _, p := range group {
				id := str(p, "id")
				mu.Lock()
				if checked[id] == nil {
					checked[id] = make([]int, units)
				}
				for i := range originals {
					checked[id][start-1+i]++
				}
				mu.Unlock()
				if retry.Load() {
					if id != "p03" || start != 1 || len(group) != 1 {
						t.Error("rechecked a completed window")
					}
				} else if withGap && id == "p03" && start == 1 {
					continue // Missing row must never reach synthesis.
				}
				rows = append(rows, M{"point_id": id, "reason": "本批有记录", "citations": []int{1},
					"segment_checks": M{"support": []int{1}, "uncertain": []int{}, "conflict": []int{}, "unrelated": unrelated}})
			}
			reply = M{"batch_id": task["batch_id"], "results": rows}
		case "strict_synthesis":
			syntheses.Add(1)
			id := str(task, "point_id")
			mu.Lock()
			saved := durable[id]
			mu.Unlock()
			if !saved || withGap && (id == "p03") != retry.Load() || len(maps(task["batch_findings"])) != 3 {
				t.Error("synthesis consumed incomplete, stale or uncommitted receipts")
			}
			refs := maps(task["evidence"])
			if len(refs) != 3 || num(refs[0], "unit", 0) != 1 || num(refs[1], "unit", 0) != 65 || num(refs[2], "unit", 0) != 129 {
				t.Error("synthesis lost or reordered sources")
			}
			reply = M{"point_id": id, "review_id": task["review_id"], "verdict": "doubt", "reason": "需要核对",
				"reason_detail": "核对记录明细", "suggestion": "核对原件", "citations": []int{1, 2, 3}}
		default:
			t.Error("unexpected request")
			return
		}
		_ = json.NewEncoder(w).Encode(M{"choices": []M{{"message": M{"content": pack(reply)}}}})
	}))
	defer server.Close()
	model := M{"url": server.URL, "max_tokens": 1900, "context_window": 65536, "max_concurrency": 2, "max_retries": 0}
	commit := func(snapshot string, progress func(M)) bool {
		if withGap && snapshot != pack(body) {
			t.Error("checkpoint does not match current report")
		}
		frozen := body
		if withGap {
			frozen = unpack(snapshot)
		}
		before := num(meta, "percent", 0)
		progress(meta)
		mu.Lock()
		for _, p := range points {
			id := str(p, "id")
			durable[id] = len(strictReceipts(frozen, id)) == 3
		}
		mu.Unlock()
		info := object(object(frozen["coverage"])["rule_review"])
		if withGap && (updateStrictReview(frozen, info, false) != meta["rule_review_state"] || info["checked_pairs"] != meta["checked_pairs"] ||
			info["synthesized_points"] != meta["synthesized_points"] || num(meta, "percent", 0) < before) {
			t.Error("checkpoint projection diverged from full recount")
		}
		if first == 0 && num(meta, "synthesized_points", 0) > 0 {
			first = time.Since(begin)
			close(gate)
			if pipeline {
				states := maps(meta["point_states"])
				if meta["stage"] != "verifying" || states[count-1]["state"] != "checking" || num(meta, "checked_pairs", 0) >= count*units-64 {
					t.Error("no early publication or inaccurate mixed point states")
				}
			} else if meta["stage"] != "synthesizing" || reads.Load() != checkCalls {
				t.Error("historical job changed ordering")
			}
		}
		return true
	}
	s := &Server{}
	begin = time.Now()
	rows := s.runStrictPlan(ctx, "owner", body, set, model, "", strictExecution{pipeline: pipeline, persist: commit})
	total = time.Since(begin)
	if first == 0 || len(rows) != count || reads.Load() != checkCalls || num(meta, "results_version", -1) != count {
		t.Fatalf("unexpected run, checks=%d syntheses=%d completed=%d", reads.Load(), syntheses.Load(), num(meta, "synthesized_points", 0))
	}
	if withGap && (pointFinished(rows[3]) || syntheses.Load() != count-1 ||
		num(meta, "remaining_points", 0) != 1 || num(meta, "checked_pairs", 0) != count*units-64 ||
		num(meta, "synthesized_points", 0) != count-1) {
		t.Fatalf("unexpected partial run, checks=%d syntheses=%d completed=%d", reads.Load(), syntheses.Load(), num(meta, "synthesized_points", 0))
	}
	for i, p := range points {
		id := str(p, "id")
		if rows[i]["point_id"] != id || len(checked[id]) != units {
			t.Fatal("lost point order or source windows")
		}
		for _, n := range checked[id] {
			if n != 1 {
				t.Fatal("omitted or repeated original")
			}
		}
	}
	if !withGap {
		if !strictComplete(meta) || num(meta, "checked_pairs", 0) != count*units || syntheses.Load() != count {
			t.Fatal("benchmark did not complete every point and original")
		}
		return first, total
	}
	retry.Store(true)
	body = unpack(pack(body))
	body["strict_retry"] = true
	body["retry_base"] = pick(body, "points", "results")
	body["points"] = points[3:4]
	meta = M{}
	initLiveAudit(meta, points[3:4])
	rows = s.runStrictPlan(ctx, "owner", body, set, model, "", strictExecution{pipeline: pipeline, persist: commit})
	if len(rows) != 1 || !livePointComplete(rows[0]) || reads.Load() != checkCalls+1 || syntheses.Load() != count ||
		!strictComplete(meta) || num(meta, "results_version", 0) != 1 || num(meta, "remaining_points", -1) != 0 {
		t.Errorf("partial retry lost frozen points or repeated validated work: reads=%d syntheses=%d", reads.Load(), syntheses.Load())
	}
	return first, total
}

func TestStrictPipelineDrainsWorkers(t *testing.T) {
	for _, mode := range []string{"cancel", "stopped", "payment"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(withAuditModelState(context.Background()), 3*time.Second)
			defer cancel()
			q := newStrictPipeline([]strictGroup{{}}, 10)
			var calls atomic.Int32
			ok := q.run(ctx, 4, func(work context.Context, task strictTask, commit func(strictCommit) bool) {
				calls.Add(1)
				switch mode {
				case "payment":
					work.Value(auditModelKey{}).(*auditModelState).stopStatus.Store(402)
				case "stopped":
					commit(func() bool { return false })
				case "cancel":
					cancel()
				}
			})
			if ok || ctx.Err() == context.DeadlineExceeded || calls.Load() != 1 {
				t.Fatal("blocked idle workers or continued dispatch")
			}
		})
	}
}

func TestStrictPipelineRetainsInFlightCheckpointOnPaymentStop(t *testing.T) {
	ctx, cancel := context.WithTimeout(withAuditModelState(context.Background()), 3*time.Second)
	defer cancel()
	q := newStrictPipeline(make([]strictGroup, 5), 5)
	started, stopped := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	saved := false
	ok := q.run(ctx, 2, func(work context.Context, task strictTask, commit func(strictCommit) bool) {
		switch calls.Add(1) {
		case 1:
			close(started)
			select {
			case <-stopped:
				commit(func() bool {
					saved = true
					return true
				})
			case <-work.Done():
			}
		case 2:
			<-started
			work.Value(auditModelKey{}).(*auditModelState).stopStatus.Store(402)
			close(stopped)
		}
	})
	if ok || ctx.Err() != nil || calls.Load() != 2 || !saved {
		t.Fatal("payment stop dropped an in-flight success or dispatched more work")
	}
}

func TestStrictPipelineSectionProtocolBinding(t *testing.T) {
	batches := []M{{"group_ends": []int{2}}}
	base := strictSynthesisPrompt + groupSynthesisPrompt + sectionPrompt + sectionFinalPrompt
	row := M{"point_id": "p", "verdict": "pass", "synthesis_sections": 2}
	if strictDigest(batches, row) != digest([]byte(pack([]any{base, batches, row}))) {
		t.Fatal("historical section digest changed")
	}
	row["strict_digest"] = strictDigest(batches, row)
	if reusableSynthesis(true, batches, row) || !reusableSynthesis(false, batches, row) {
		t.Fatal("indexed evidence upgrade or historical compatibility lost")
	}
	delete(row, "strict_digest")
	row["synthesis_protocol"] = 2
	local := combineRuleFinding(row, M{"verdict": "fail", "point_id": "p"})
	want := base + slotPrompt + sectionRepairPrompt + clausePrompt
	if num(local, "synthesis_protocol", 0) != 2 || strictDigest(batches, local) != digest([]byte(pack([]any{want, batches, local}))) {
		t.Fatal("local finding lost the section protocol or its binding")
	}
}

// Same complete JSON snapshot on both paths, including unchanged text checks.
// One four-point batch is invalidated between writes. No database or network
// time is measured here.
func BenchmarkStrictPipelineCheckpoint(b *testing.B) {
	const windows = 20
	var points, text []M
	checked := M{}
	for i := 0; i < 34; i++ {
		id := fmt.Sprintf("point%02d", i)
		points = append(points, M{"id": id, "standard": "合成核验标准"})
		receipts := M{}
		checked[id] = receipts
		for j := 0; j < windows; j++ {
			key := digest([]byte(fmt.Sprintf("%s-%d", id, j)))
			receipts[key] = M{"point_id": id, "batch": j + 1, "first": 64 * j, "first_group": 16 * j, "reason": "核对合成记录",
				"group_ends": []int{4, 8, 12, 16, 20, 24, 28, 32, 36, 40, 44, 48, 52, 56, 60, 64},
				"marks":      "SNNNNNNNNNNNNNNN", "citations": []M{{"index": 1, "class": "S"}}}
		}
	}
	for i := 0; i < windows*64; i++ {
		text = append(text, M{"index": i + 1, "quote": "合成记录内容", "summary": "合成核验事实", "segment_id": fmt.Sprint(i + 1), "start": 0, "end": 6})
	}
	info := M{"review_unit": "group", "total_groups": windows * 16, "total_units": len(text)}
	body := M{"review_version": indexedReviewVersion, "points": points, "coverage": M{"rule_review": info},
		"point_batches": checked, "strict_started": true, "text_checks": M{"check": text}}
	updateStrictReview(body, info, false)
	c := newStrictCheckpoint(body)
	refreshStrictReview(body, info, false, c.counts)
	if num(info, "completed_points", 0) != 34 || c.snapshot(body) != pack(body) {
		b.Fatal("invalid checkpoint fixture")
	}
	b.Run("Full", func(b *testing.B) {
		for b.Loop() {
			updateStrictReview(body, info, false)
			pack(body)
		}
	})
	b.Run("Incremental", func(b *testing.B) {
		for b.Loop() {
			for _, p := range points[:4] {
				c.changed(str(p, "id"))
			}
			refreshStrictReview(body, info, false, c.counts)
			c.snapshot(body)
		}
	})
}
