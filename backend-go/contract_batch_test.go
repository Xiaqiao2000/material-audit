package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// Use the regular grouping, budgeting and checkpoint paths. The last
// four shorter pieces in the second fixture form one complete group.
func contractBatchFixture(t *testing.T, pieces, count int) (string, strictGroup, M) {
	t.Helper()
	model := M{"context_window": 65536, "max_tokens": 8192, "max_concurrency": 2, "timeout_sec": 180, "max_retries": 1}
	file := M{"id": "terms", "parse_version_id": "v1", "parse_status": "parsed"}
	set := evidenceSet{contracts: []M{file}}
	for i := 0; i < pieces; i++ {
		size := 540
		if pieces%3 == 1 && i >= pieces-4 {
			size = 420
		}
		body := strings.Repeat("应", size-10) + fmt.Sprintf("义务%03d，例外条款", i+1)
		p := passage{contract: true, file: file, text: body, seg: M{"id": fmt.Sprint(i), "locator_type": "pdf_page", "locator_label": fmt.Sprintf("第%d页", i+1), "text": body}}
		set.passages = append(set.passages, p)
		set.reviewFacts = append(set.reviewFacts, reviewFact{original: p, offset: i})
	}
	var points []M
	selected := map[string]int{}
	for i := 0; i < count; i++ {
		id := fmt.Sprintf("rule-%02d", i)
		selected[id] = i
		points = append(points, M{"id": id, "standard": "核对合同约定与原件"})
	}
	b := M{"review_version": compactReviewVersion, "group_labels": true, "points": points}
	prompt, windows, groups := verificationPlan(b, set, model)
	jobs, _, _ := planStrictChecks(prompt, windows, groups > 0, model, points, selected, nil, nil)
	if len(jobs) != 1 || groups == 0 || len(jobs[0].points) != count || !jobs[0].window.labels {
		t.Fatalf("fixture should start as one compact check, got %d jobs/%d groups", len(jobs), groups)
	}
	return prompt, jobs[0], model
}

// Both halves use r1…r4. The mock returns them out of order and omits
// only r1's last group. Each r1 must keep its own first-group conflict.
func TestContractBatchParallelGapRepair(t *testing.T) {
	for _, retries := range []int{0, 1} {
		t.Run(fmt.Sprintf("retries-%d", retries), func(t *testing.T) {
			prompt, job, model := contractBatchFixture(t, 27, 8)
			w := job.window
			var initial, repairs atomic.Int32
			parallel := make(chan struct{})
			gw := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, req *http.Request) {
				var payload M
				if json.NewDecoder(req.Body).Decode(&payload) != nil || len(maps(payload["messages"])) != 2 || payload["thinking"] != nil {
					t.Error("model request changed")
					return
				}
				body := unpack(str(maps(payload["messages"])[1], "content"))
				points := maps(body["points"])
				var rows []M
				switch len(points) {
				case 4:
					if pack(body["units"]) != pack(w.input["units"]) || pack(body["groups"]) != pack(w.input["groups"]) {
						t.Error("missing original contract text")
					}
					if initial.Add(1) == 2 {
						close(parallel)
					}
					select {
					case <-parallel:
					case <-req.Context().Done():
						t.Error("second worker did not run")
						return
					}
					for i := len(points) - 1; i >= 0; i-- {
						m := blankChecks(w)
						delete(m, "A")
						m["A1"] = "C"
						if i == 0 {
							delete(m, "I")
						}
						rows = append(rows, M{"point_ref": points[i]["point_ref"], "reason": "反例 " + str(points[i], "id"), "checks": m})
					}
				case 1:
					repairs.Add(1)
					p := points[0]
					if p["point_ref"] != "r1" || pack(p["only_groups"]) != `["I"]` || len(maps(body["units"])) != 3 {
						t.Error("rechecked accepted groups")
					}
					rows = []M{{"point_ref": "r1", "reason": "补核 " + str(p, "id"), "checks": M{"I3": "U"}}}
				default:
					t.Error("unplanned reissue")
					return
				}
				answer := M{"batch_id": body["batch_id"], "results": rows}
				_ = json.NewEncoder(rw).Encode(M{"choices": []M{{"message": M{"content": pack(answer)}}}})
			}))
			defer gw.Close()
			model["max_retries"], model["url"] = retries, gw.URL
			jobs := planContractBatches([]strictGroup{job}, model)
			if len(jobs) != 2 {
				t.Fatal("expected two jobs")
			}
			cache := M{}
			ctx, cancel := context.WithTimeout(withAuditModelState(context.Background()), 5*time.Second)
			defer cancel()
			q := newStrictPipeline(jobs, 0)
			remaining := len(jobs)
			ok := q.run(ctx, 2, func(work context.Context, task strictTask, commit func(strictCommit) bool) {
				saved := func(a strictAnswer) bool {
					return commit(func() bool {
						for _, p := range task.check.points {
							id := str(p, "id")
							if rec := a.accepted[id]; rec != nil {
								cache[id] = M{w.pointKey(p): rec}
							}
						}
						return true
					})
				}
				got := (&Server{}).strictBatch(work, "test", model, prompt, *task.check, nil, saved)
				saved(got)
				commit(func() bool {
					remaining--
					if remaining == 0 {
						close(q.ready)
					}
					return true
				})
			})
			if !ok || initial.Load() != 2 || int(repairs.Load()) != 2*retries {
				t.Fatalf("unexpected request count: %d initial, %d retries", initial.Load(), repairs.Load())
			}
			selected := map[string]int{}
			for i, point := range job.points {
				id := str(point, "id")
				selected[id] = i
				r := w.cached(point, object(cache[id]))
				if i%4 == 0 && retries == 0 {
					if r != nil {
						t.Fatal("counted a missing group")
					}
					continue
				}
				marks, valid := sourceMarks(r)
				if !valid || len(marks) != len(w.sources) || marks[0] != 'C' || i%4 == 0 && marks[len(marks)-1] != 'U' ||
					!strings.HasSuffix(str(r, "reason"), id) {
					t.Fatalf("crossed point, lost a conflict or wrong source: %s", id)
				}
			}
			recheck, _, seen := planStrictChecks(prompt, []strictWindow{w}, true, model, job.points, selected, cache, nil)
			if seen != len(cache) || len(planContractBatches(recheck, model)) != 1-retries || retries == 0 && len(recheck[0].points) != 2 {
				t.Fatal("resumed a completed rule or lost an unresolved one")
			}
		})
	}
}

func TestContractBatchKeepsCompleteWindows(t *testing.T) {
	for _, tc := range []struct{ pieces, groups, points int }{{27, 9, 8}, {16, 5, 8}, {21, 7, 7}} {
		t.Run(fmt.Sprintf("%d-pieces", tc.pieces), func(t *testing.T) {
			_, job, model := contractBatchFixture(t, tc.pieces, tc.points)
			if len(job.window.groups) != tc.groups {
				t.Fatalf("unexpected group count %d", len(job.window.groups))
			}
			before, original := pack(model), pack(job.window.input)
			got := planContractBatches([]strictGroup{job}, model)
			if len(got) != 2 || len(got[1].points)-len(got[0].points) > 1 {
				t.Fatalf("expected two balanced requests, got %d", len(got))
			}
			var ordered []M
			for _, part := range got {
				w := part.window
				if w.key != job.window.key || w.first != job.window.first || w.groupOffset != job.window.groupOffset ||
					pack(w.input) != original || !slices.Equal(w.groups, job.window.groups) || len(w.sources) != tc.pieces {
					t.Fatal("window, order or protocol changed")
				}
				for i, p := range w.sources {
					if !p.contract || p.text != job.window.sources[i].text || p.start != job.window.sources[i].start || p.seg["id"] != job.window.sources[i].seg["id"] {
						t.Fatal("changed a contract source or locator")
					}
				}
				ordered = append(ordered, part.points...)
			}
			if len(got[0].points) != tc.points/2 || pack(ordered) != pack(job.points) || pack(model) != before {
				t.Fatal("original point order, membership or model settings changed")
			}
		})
	}
}

func TestContractBatchRespectsPlannerAndDeadline(t *testing.T) {
	prompt, original, model := contractBatchFixture(t, 27, 8)
	selected := map[string]int{}
	for i, p := range original.points {
		selected[str(p, "id")] = i
	}
	// The normal output budget already limits this job to four points.
	limited := merge(merge(M{}, model), M{"max_tokens": 1900})
	packed, _, _ := planStrictChecks(prompt, []strictWindow{original.window}, true, limited, original.points, selected, nil, nil)
	if len(packed) != 2 || len(planContractBatches(packed, limited)) != 2 {
		t.Fatal("split an already balanced output-limited job")
	}
	for _, tc := range []struct {
		name string
		edit func(*strictGroup, M)
		want int
	}{
		{"old-v6", func(j *strictGroup, _ M) { j.window.labels = false }, 1},
		{"old-v5", func(j *strictGroup, _ M) { j.window.compact = false }, 1},
		{"ungrouped", func(j *strictGroup, _ M) { j.window.groups = nil }, 1},
		{"stream", func(_ *strictGroup, m M) { m["text_protocol"] = textStream }, 1},
		{"serial", func(_ *strictGroup, m M) { m["max_concurrency"] = 1 }, 1},
		{"long deadline", func(_ *strictGroup, m M) { m["timeout_sec"] = 360 }, 1},
		{"deadline exceeded", func(_ *strictGroup, m M) { m["timeout_sec"] = 359 }, 2},
		{"mixed tail", func(j *strictGroup, _ M) { j.window.sources[len(j.window.sources)-1].contract = false }, 1},
		{"short rows", func(j *strictGroup, _ M) {
			for i := range j.window.sources {
				j.window.sources[i].text = strings.Repeat("甲", 60)
			}
		}, 1},
		{"one point", func(j *strictGroup, _ M) { j.points = j.points[:1] }, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			j, m := original, merge(M{}, model)
			j.window.sources = slices.Clone(original.window.sources)
			tc.edit(&j, m)
			if rows := planContractBatches([]strictGroup{j}, m); len(rows) != tc.want {
				t.Fatalf("got %d requests, want %d", len(rows), tc.want)
			}
		})
	}
}
