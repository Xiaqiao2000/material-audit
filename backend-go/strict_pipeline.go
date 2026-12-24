package main

import (
	"context"
	"sort"
	"unicode/utf8"
)

// Retain the frozen report order. In a shared review, keep checks on the
// same subject adjacent in the model request, independently of tag order.
func groupedPointOrder(points []M) []M {
	order := map[string]int{}
	for i, p := range points {
		key := str(p, "review_group")
		if _, ok := order[key]; !ok {
			order[key] = i
		}
	}
	out := append([]M(nil), points...)
	sort.SliceStable(out, func(i, j int) bool {
		return order[str(out[i], "review_group")] < order[str(out[j], "review_group")]
	})
	return out
}

// Skip serialization and hashing for absent inherited checkpoints.
func planStrictChecks(prompt string, windows []strictWindow, grouped bool, model M, all []M, selected map[string]int, cache M, plan *sharedPlan) ([]strictGroup, M, int) {
	checked := M{}
	pointCosts := make(map[string]int, len(selected))
	for _, p := range all {
		id := str(p, "id")
		checked[id] = M{}
		if _, ok := selected[id]; ok {
			pointCosts[id] = utf8.RuneCountInString(pack(scopeInputPoint(p))) + 1
		}
	}
	var jobs []strictGroup
	tokens := num(model, "max_tokens", 1600)
	output := tokens
	if grouped && str(model, "text_protocol") == textStream {
		output /= 2
	}
	limit := 12
	if grouped && plan != nil && sharedSelection(all) {
		// Cost both input and output. Known compact domains can share the
		// original window, with the same per-rule validation and retry budget.
		limit = len(reviewDomains)
		all = groupedPointOrder(all)
	}
	room := num(model, "context_window", 16000) - tokens - utf8.RuneCountInString(prompt) - 256
	packedPoints := make([]string, len(all))
	pointKeyFor := func(w strictWindow, pi int, p M) string {
		if packedPoints[pi] == "" {
			packedPoints[pi] = packedStrictPoint(p)
		}
		return w.pointKeyPacked(packedPoints[pi])
	}
	checkedBatches := 0
	for _, w := range windows {
		size := max(1, min(12, (tokens-64)/(180+4*len(w.sources))))
		if grouped {
			size = max(1, min(limit, (output-64)/(180+18*len(w.groups)+3*len(w.sources))))
		}
		budget := room - w.inputSize()
		group := strictGroup{window: w}
		cost := 0
		for pi, p := range all {
			id := str(p, "id")
			if plan != nil && plan.points[id] != nil && plan.points[id].full != nil {
				// Only an authenticated complete prior synthesis may keep
				// these. Fresh full requests register nothing in advance.
				if previous := object(cache[id]); len(previous) > 0 {
					key := pointKeyFor(w, pi, p)
					if saved := w.cachedByKey(p, key, previous); saved != nil && str(saved, "check_method") != "local" {
						object(checked[id])[key] = saved
						checkedBatches++
					}
				}
				continue
			}
			if local, blocked := plan.window(w, p); blocked {
				continue
			} else if local != nil {
				object(checked[id])[pointKeyFor(w, pi, p)] = local
				checkedBatches++
				continue
			}
			if previous := object(cache[id]); len(previous) > 0 {
				key := pointKeyFor(w, pi, p)
				if receipt := w.cachedByKey(p, key, previous); receipt != nil && str(receipt, "check_method") != "local" {
					object(checked[id])[key] = receipt
					checkedBatches++
					continue
				}
			}
			n, ok := pointCosts[id]
			if !ok {
				continue
			}
			if w.labels {
				n += pointLabelReserve
			}
			if len(group.points) > 0 && (len(group.points) >= size || cost+n > budget) {
				jobs = append(jobs, group)
				group = strictGroup{window: w}
				cost = 0
			}
			cost += n
			group.points = append(group.points, p)
		}
		if len(group.points) > 0 {
			jobs = append(jobs, group)
		}
	}
	return jobs, checked, checkedBatches
}

func strictBatches(windows []strictWindow, checked, p M) []M {
	entries := object(checked[str(p, "id")])
	if len(entries) != len(windows) {
		return nil
	}
	packed := packedStrictPoint(p)
	batches := make([]M, len(windows))
	for i, w := range windows {
		batches[i] = object(entries[w.pointKeyPacked(packed)])
		if batches[i] == nil {
			return nil
		}
	}
	return batches
}

func strictBatchesByKeys(keys []string, entries M) []M {
	if len(entries) != len(keys) {
		return nil
	}
	batches := make([]M, len(keys))
	for i, key := range keys {
		batches[i] = object(entries[key])
		if batches[i] == nil {
			return nil
		}
	}
	return batches
}

// Keep every model request and its original point list intact. The frozen
// order begins with common rules, so finish their windows first, including
// any other points that fit in the same requests.
func prioritizeStrictJobs(jobs []strictGroup, points []M) {
	order := make(map[string]int, len(points))
	for i, point := range points {
		order[str(point, "id")] = i
	}
	sort.SliceStable(jobs, func(i, j int) bool {
		return order[str(jobs[i].points[0], "id")] < order[str(jobs[j].points[0], "id")]
	})
}

// A check carries the original window and points. A synthesis receives
// only the immutable, revalidated receipts for one point in source order.
type strictTask struct {
	check   *strictGroup
	point   int
	batches []M
}

type strictPipeline struct {
	checks chan strictTask
	ready  chan strictTask
}

func newStrictPipeline(jobs []strictGroup, points int) strictPipeline {
	q := strictPipeline{make(chan strictTask, len(jobs)), make(chan strictTask, points)}
	for i := range jobs {
		q.checks <- strictTask{check: &jobs[i]}
	}
	return q
}

func (q strictPipeline) next(ctx context.Context) (strictTask, bool) {
	// Give a settled point the next free slot. The other workers may still
	// be waiting on long requests for unrelated windows.
	select {
	case job, ok := <-q.ready:
		return job, ok
	default:
	}
	// The checks queue is fixed. Closing ready after the last check (and
	// only then) releases workers even if some points never became ready.
	select {
	case job := <-q.checks:
		return job, true
	case job, ok := <-q.ready:
		return job, ok
	case <-ctx.Done():
		return strictTask{}, false
	}
}

type strictCommit func() bool

// Both paths share the original worker cap and serialized commits. The
// producer queues at most one synthesis per selected point after its save
// succeeds, so a commit never has to wait for a worker to accept a task.
func (q strictPipeline) run(ctx context.Context, limit int, run func(context.Context, strictTask, func(strictCommit) bool)) bool {
	workers := min(limit, cap(q.checks)+cap(q.ready))
	// A payment stop may leave a claimed check undispatched. Wake idle
	// workers without cancelling the commits of other in-flight requests.
	dispatch, stop := context.WithCancel(ctx)
	defer stop()
	return reviewParallel(ctx, workers, workers, func(work context.Context, _ int, commit func(strictCommit) bool) {
		defer stop()
		for work.Err() == nil && !auditModelStopped(work) {
			job, ok := q.next(dispatch)
			if !ok || work.Err() != nil || auditModelStopped(work) {
				return
			}
			run(work, job, commit)
		}
	}, func(_ int, apply strictCommit) bool { return apply() }) && !auditModelStopped(ctx)
}
