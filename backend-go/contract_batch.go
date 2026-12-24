package main

import "unicode/utf8"

// Only a layered snapshot reaches this step, after regular packing and cache
// checks. All jobs retain the same frozen input and per-point retry budget.
func planContractBatches(jobs []strictGroup, model M) []strictGroup {
	timeout := num(model, "timeout_sec", 60)
	parallel := timeout > 0 && str(model, "text_protocol") != textStream && num(model, "max_concurrency", 2) >= 2
	planned := make([]strictGroup, 0, len(jobs))
	for _, job := range jobs {
		job.window.layered = job.window.compact && job.window.labels
		parts := 1
		if parallel && job.window.layered {
			parts = contractBatchCount(job, timeout)
		}
		// Partition the original point list once. Do not feed the children
		// back into the estimator or split a single original evidence group.
		for i, start := 0, 0; i < parts; i++ {
			end := (i + 1) * len(job.points) / parts
			planned = append(planned, strictGroup{job.window, job.points[start:end:end]})
			start = end
		}
	}
	return planned
}

func contractBatchCount(job strictGroup, timeout int) int {
	w, points := job.window, len(job.points)
	if len(w.groups) < 2 || points < 2 || timeout <= 0 {
		return 1
	}
	// A delivery tail can share a window with terms, but groupCompatible
	// never crosses the role boundary. Count only complete contract groups
	// and require a majority by both group count and original text volume.
	start, groups, chars, other := 0, 0, 0, 0
	for _, group := range w.groups {
		if group.end <= start || group.end > len(w.sources) {
			return 1
		}
		contract := w.sources[start].contract
		if contract {
			groups++
		}
		for _, p := range w.sources[start:group.end] {
			if p.contract != contract {
				return 1
			}
			if contract {
				chars += utf8.RuneCountInString(p.text)
			} else {
				other += utf8.RuneCountInString(p.text)
			}
		}
		start = group.end
	}
	if start != len(w.sources) || groups*2 <= len(w.groups) || chars <= other {
		return 1
	}
	// The measured successful contract retries took 3.15–4.58 seconds
	// per point/group pair. Round up for scheduling, not as a model limit.
	// Discount sparse tables by capping effective groups at one per full
	// reading unit's worth of text (the 800-rune ceiling in planReading).
	const secondsPerPair, fullUnit = 5, 800
	load := points * min(groups*fullUnit, chars) * secondsPerPair
	budget := timeout * fullUnit
	if load <= budget {
		return 1
	}
	// Prefer two workers. Require another full deadline's worth of work
	// before paying for a third or fourth copy of the complete input.
	return min(points, 4, max(2, load/budget))
}
