package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/gin-gonic/gin"
)

// The provider URL is needed for the eligibility check only. This transport
// never delegates to a network transport, including on an unexpected request.
type fastWorkflowTransport func(*http.Request) (*http.Response, error)

func (f fastWorkflowTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func TestFastReviewWorkflow(t *testing.T) {
	db := openTestDatabase(t, "AUDIT_WORKSPACE_TEST_DSN")
	if err := migrateSchema(db); err != nil {
		t.Fatal(err)
	}
	d := db.Begin()
	check(d)
	defer d.Rollback()
	ensureSharedWorkspace(d)
	s := Server{db: d, sharedWorkspace: true}
	// Full-text continuations recheck the active employee inside the transaction.
	actor := User{ID: uid(), Username: "fast-test", DisplayName: "合成测试", Status: "active", Role: "user", AuthSource: "ad"}
	check(d.Create(&actor))
	project := createEntity(d, sharedWorkspaceID, "dc_project", "", "合成项目", M{"formal": true})
	model := createEntity(d, sharedWorkspaceID, "model", "", "合成联审", merge(baseModel(), M{
		"base_url": "https://api.deepseek.com/v1", "model_id": "deepseek-flash",
		"max_concurrency": 1, "max_tokens": 4096, "max_retries": 0, "context_window": 65536,
		"audit_role": M{"content": "仅核对合成材料。"},
	}))
	// A long segment splits at rune 800. The two other files must follow its
	// second slice, including the final contractual requirement.
	texts := []string{strings.Repeat("甲", 799) + "巡", "检记录仅一次。", "总结记载巡检两次。", "合同要求每期巡检两次。"}
	material := func(name, purpose, text string) string {
		sha, version := digest([]byte(text)), uid()
		file := createEntity(d, sharedWorkspaceID, "material", "", name, M{
			"purpose": purpose, "revision_id": uid(), "sha256": sha, "parse_status": "parsed",
			"parse_version_id": version, "char_count": len([]rune(text)),
		})
		segments := []M{{"id": "s1", "text": text, "locator_type": "text_line", "locator_label": "第 1 行"}}
		check(d.Create(&Parse{ID: version, OwnerID: sharedWorkspaceID, MaterialID: file.ID, Sha256: sha, Body: pack(M{"segments": segments})}))
		return file.ID
	}
	files := []string{
		material("台账.txt", "delivery", texts[0]+texts[1]),
		material("总结.txt", "delivery", texts[2]),
		material("约定.txt", "contract", texts[3]),
	}
	units := [][]any{{1, 1, texts[0]}, {2, 1, texts[1]}, {3, 2, texts[2]}, {4, 3, texts[3]}}
	ids := map[string]string{}
	for _, p := range globalPoints(d, sharedWorkspaceID) {
		ids[str(p, "category")] = str(p, "id")
	}
	type receipt struct {
		checks, marks, verdict string
		refs                   []int
	}
	answers := map[string]receipt{
		"completeness":  {"S3 N4", "SSSN", "pass", []int{1}},
		"timeline":      {"N1 U2 S3 N4", "NUSN", "doubt", []int{2}},
		"contradiction": {"N1 C2 S3 N4", "NCSN", "doubt", []int{2, 3}},
		"scope":         {"N1 S2 N3 S4", "NSNS", "pass", []int{2, 4}},
	}
	var calls atomic.Int32
	previous := http.DefaultTransport
	defer func() { http.DefaultTransport = previous }()
	http.DefaultTransport = fastWorkflowTransport(func(req *http.Request) (*http.Response, error) {
		defer req.Body.Close()
		attempt := calls.Add(1)
		var body M
		if req.Method != http.MethodPost || req.URL.String() != "https://api.deepseek.com/v1/chat/completions" ||
			json.NewDecoder(req.Body).Decode(&body) != nil || str(body, "model") != "deepseek-flash" ||
			str(object(body["thinking"]), "type") != "disabled" {
			t.Error("unexpected fast model request")
			return nil, fmt.Errorf("unexpected request")
		}
		messages := maps(body["messages"])
		var payload M
		if len(messages) != 2 || json.Unmarshal([]byte(str(messages[1], "content")), &payload) != nil ||
			str(payload, "task") != "fast_full_text" || str(payload, "batch_id") == "" ||
			num(payload, "unit_count", 0) != 4 || pack(payload["units"]) != pack(units) {
			t.Error("joint review did not include every original slice in order")
			return nil, fmt.Errorf("invalid joint review")
		}
		points := maps(payload["points"])
		if attempt == 2 && len(points) != 1 || attempt != 2 && len(points) != 4 {
			t.Errorf("request %d included %d points", attempt, len(points))
		}
		seen := map[string]bool{}
		var results []M
		for i, p := range points {
			category := str(p, "category")
			answer, ok := answers[category]
			if !ok || seen[category] || p["id"] != ids[category] || num(p, "slot", 0) != i+1 || attempt == 2 && category != "timeline" {
				t.Error("unexpected point in joint request")
				return nil, fmt.Errorf("wrong point selection")
			}
			seen[category] = true
			if attempt == 1 && category == "timeline" {
				continue
			}
			var refs []M
			for _, index := range answer.refs {
				refs = append(refs, M{"index": index})
			}
			row := M{"slot": i + 1, "checks": answer.checks, "verdict": answer.verdict, "citations": refs,
				"reason": fmt.Sprintf("第%d次联审。", attempt), "reason_detail": "已对照台账、总结及合同。"}
			if answer.verdict == "doubt" {
				row["suggestion"] = "核实台账与总结。"
			}
			results = append(results, row)
		}
		reply := pack(M{"batch_id": payload["batch_id"], "results": results})
		raw := pack(M{"choices": []M{{"message": M{"content": reply}}}})
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(raw))}, nil
	})

	router := gin.New()
	router.Use(func(c *gin.Context) {
		defer func() {
			if cause := recover(); cause != nil {
				if p, ok := cause.(problem); ok {
					c.AbortWithStatus(p.status)
					return
				}
				panic(cause)
			}
		}()
		c.Set("actor", actor)
		c.Next()
	})
	api := router.Group("/api")
	s.auditRoutes(api)
	s.approvalRoutes(api)
	request := func(path string, data M, want int) M {
		t.Helper()
		method := http.MethodGet
		if data != nil {
			method = http.MethodPost
		}
		req := httptest.NewRequest(method, "/api"+path, strings.NewReader(pack(data)))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Idempotency-Key", uid())
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Fatalf("%s %s got %d, want %d", method, path, rec.Code, want)
		}
		if want >= 400 {
			return nil
		}
		return object(unpack(rec.Body.String())["data"])
	}
	start := M{"material_ids": files[:2], "contract_material_ids": files[2:], "project_id": project.ID,
		"fast_full_text": true, "auto_submit": false, "model_id": model.ID}
	// Seed queued snapshots from the previous release. Current requests
	// must not be able to create them, even for the official Flash model.
	archived := func(path string, data M) M {
		t.Helper()
		request(path, data, 422)
		input := unpack(pack(start))
		delete(input, "fast_full_text")
		job := request("/audits", input, 202)
		a, op := auditRow(d, sharedWorkspaceID, str(job, "audit_id"))
		body, meta := unpack(a.Body), unpack(op.Body)
		if !unifiedReview(body) || flag(body, "fast_full_text") || flag(body, "strict_full_text") || str(meta, "synthesis_state") != "running" {
			t.Fatal("current Flash requests must use the same full review")
		}
		delete(body, "review_version")
		body["fast_full_text"], meta["fast_full_text"] = true, true
		body["coverage"] = queuedCoverage(nil, len(maps(body["points"])))
		for _, field := range []string{"synthesis_state", "checked_pairs", "total_pairs", "synthesized_points"} {
			delete(meta, field)
		}
		if path != "/audits" {
			parent := strings.Split(path, "/")[2]
			old, _ := auditRow(d, sharedWorkspaceID, parent)
			a.ParentID, op.ParentID, op.Type = parent, parent, "retry"
			body["mode"], body["fast_retry"] = "retry", true
			body["retry_base"] = pick(unpack(old.Body), "points", "results", "cross_findings", "non_contract_items")
		}
		a.Body, op.Body = pack(body), pack(meta)
		check(d.Save(&a))
		check(d.Save(&op))
		return job
	}
	run := func(path string, data M, attempt int32) Audit {
		t.Helper()
		job := archived(path, data)
		id := str(job, "audit_id")
		_, op := auditRow(d, sharedWorkspaceID, id)
		if op.Status != "queued" || op.ID != job["operation_id"] {
			t.Fatal("fast review was not queued")
		}
		op.Status = "running"
		check(d.Save(&op))
		s.verifyAudit(context.Background(), op)
		a, op := auditRow(d, sharedWorkspaceID, id)
		report := request("/audits/"+id, nil, 200)
		progress := request("/audits/"+id+"/progress", nil, 200)
		if calls.Load() != attempt || !flag(report, "fast_full_text") || report["auto_submit"] != false ||
			!flag(progress, "fast_full_text") || str(report, "project_id") != project.ID {
			t.Fatalf("unexpected routing or request count after call %d", attempt)
		}
		for _, field := range []string{"unit_checks", "text_checks", "point_batches", "retry_base"} {
			if strings.Contains(pack(report), fmt.Sprintf("%q:", field)) {
				t.Errorf("internal %s exposed", field)
			}
		}
		partial := attempt == 1
		review := object(object(report["coverage"])["rule_review"])
		if num(review, "total_units", 0) != 4 || num(review, "total_points", 0) != 4 || num(review, "local_points", -1) != 0 {
			t.Fatal("unexpected review matrix dimensions")
		}
		if partial {
			if op.Status != "partial_success" || progress["percent"] != nil || str(review, "state") != "screening" || str(progress, "rule_review_state") != "screening" ||
				num(review, "completed_points", 0) != 3 || num(object(report["summary"]), "incomplete", 0) != 1 || flag(report, "can_fast_review") || !flag(report, "can_strict_review") {
				t.Fatal("missing point lost valid work or incorrectly counted as complete")
			}
		} else if op.Status != "completed" || progress["percent"] != nil || str(review, "state") != "screening" || str(progress, "rule_review_state") != "screening" ||
			num(review, "completed_points", 0) != 4 || num(progress, "reviewed_segments", 0) != 3 || flag(report, "can_fast_review") {
			t.Fatal("fully checked joint review did not complete")
		}
		rows := maps(report["results"])
		if len(rows) != 4 {
			t.Fatal("missing result rows")
		}
		for _, row := range rows {
			category := str(row, "category")
			if partial && category == "timeline" {
				if str(row, "verdict") != "incomplete" {
					t.Fatal("missing timeline result accepted")
				}
				continue
			}
			answer := answers[category]
			refs := maps(row["citations"])
			if str(row, "verdict") != answer.verdict || len(refs) != len(answer.refs) {
				t.Fatalf("wrong judgement for %s", category)
			}
			for i, n := range answer.refs {
				if str(refs[i], "quote") != texts[n-1] || n == 2 && num(refs[i], "start", -1) != 800 {
					t.Fatal("citation changed its original text or rune position")
				}
			}
		}
		columns := snapshotPointChecks(unpack(a.Body))
		status := map[byte]string{'S': "support", 'C': "conflict", 'U': "uncertain", 'N': "unrelated"}
		unit := 0
		for _, file := range files {
			page := request("/audits/"+id+"/snapshots/"+file+"/text", nil, 200)
			segments := maps(page["items"])
			if len(segments) != 1 {
				t.Fatal("missing snapshot segment")
			}
			text := []rune(str(segments[0], "text"))
			start := 0
			for _, part := range maps(segments[0]["review_parts"]) {
				end := num(part, "end", -1)
				if unit >= len(texts) || num(part, "start", -1) != start || end <= start || end > len(text) || string(text[start:end]) != texts[unit] {
					t.Fatal("snapshot did not retain exact contiguous original slices")
				}
				checks := maps(part["point_checks"])
				if len(checks) != 4 || pack(checks) != pack(columns.at(unit)) {
					t.Fatal("snapshot and stored matrix disagree")
				}
				for _, item := range checks {
					category := str(item, "code")
					want := status[answers[category].marks[unit]]
					if partial && category == "timeline" {
						want = "pending"
					}
					if !flag(item, "screening") || item["point_id"] != ids[category] || str(item, "status") != want {
						t.Fatalf("slice %d point %s: want %s", unit+1, category, want)
					}
				}
				start, unit = end, unit+1
			}
			if start != len(text) {
				t.Fatal("snapshot omitted the tail")
			}
		}
		if unit != 4 {
			t.Fatal("missing snapshot slices")
		}
		approval := "/approval-source/audit/" + id
		if submittable(op) || flag(request(approval, nil, 200), "can_submit") {
			t.Fatal("fast self-check was marked submittable")
		}
		request(approval, M{"project_id": project.ID}, 409)
		if latestApproval(d, sharedWorkspaceID, op.ID).ID != "" {
			t.Fatal("self-check created an approval")
		}
		return a
	}
	request("/audits", merge(unpack(pack(start)), M{"auto_submit": true}), 422)
	parent := run("/audits", start, 1)
	retry := M{"fast_full_text": true, "auto_submit": false}
	child := run("/audits/"+parent.ID+"/retry", retry, 2)
	frozen, _ := auditRow(d, sharedWorkspaceID, parent.ID)
	if child.ParentID != parent.ID || frozen.Body != parent.Body {
		t.Fatal("retry changed its parent snapshot")
	}
	original := maps(unpack(parent.Body)["results"])
	for i, row := range maps(unpack(child.Body)["results"]) {
		if str(row, "category") != "timeline" && pack(row) != pack(original[i]) {
			t.Fatal("retry changed a previously successful point")
		}
	}
	request("/audits/"+child.ID+"/retry", retry, 422)
	run("/audits", start, 3)
	stopped := archived("/audits", start)
	_, op := auditRow(d, sharedWorkspaceID, str(stopped, "audit_id"))
	op.Status = "cancelled"
	check(d.Save(&op))
	s.verifyAudit(context.Background(), op)
	if calls.Load() != 3 {
		t.Fatal("cancelled job contacted gateway")
	}

	// Upgrade the frozen screening snapshot. Never reuse range labels as
	// checks, even when every class in the new response happens to match.
	if !flag(request("/audits/"+child.ID, nil, 200), "can_strict_review") {
		t.Fatal("cannot upgrade a screen")
	}
	var reading, verifying, synthesis atomic.Int32
	http.DefaultTransport = fastWorkflowTransport(func(req *http.Request) (*http.Response, error) {
		defer req.Body.Close()
		var body M
		if json.NewDecoder(req.Body).Decode(&body) != nil || body["thinking"] != nil {
			t.Error("invalid strict request")
			return nil, fmt.Errorf("invalid request")
		}
		input := unpack(str(maps(body["messages"])[1], "content"))
		reply := M{"batch_id": input["batch_id"]}
		switch str(input, "task") {
		case "full_text_review":
			reading.Add(1)
			reviews := []M{}
			for _, u := range maps(input["units"]) {
				reviews = append(reviews, M{"index": u["index"], "summary": "合成事实", "quote": string([]rune(str(u, "text"))[:1])})
			}
			reply["reviews"] = reviews
		case "strict_review":
			verifying.Add(1)
			originals := maps(input["units"])
			if len(originals) != 4 || len(maps(input["points"])) != 4 {
				t.Error("missing original slices or points")
			}
			for i, u := range originals {
				if str(u, "text") != texts[i] {
					t.Error("different original sent")
				}
			}
			results := []M{}
			for _, p := range maps(input["points"]) {
				results = append(results, M{"point_id": p["id"], "reason": "本批逐片核对。", "citations": []int{1, 2, 3, 4}, "segment_checks": M{"support": []int{1, 2, 3, 4}, "unrelated": []int{}, "conflict": []int{}, "uncertain": []int{}}})
			}
			reply["results"] = results
		case "strict_synthesis":
			n := synthesis.Add(1)
			if len(maps(input["evidence"])) != 4 || object(input["original_result"]) == nil {
				t.Error("missing originals or prior")
			}
			reply = M{"review_id": input["review_id"], "point_id": input["point_id"], "verdict": "doubt", "reason": "合成待核。", "reason_detail": "汇总和明细口径需确认。", "suggestion": "请核对登记范围。", "citations": []int{2, 3, 4}}
			if n == 4 {
				reply["review_id"] = "wrong"
			}
		default:
			t.Error("unexpected task")
		}
		raw := pack(M{"choices": []M{{"message": M{"content": pack(reply)}}}})
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(raw))}, nil
	})
	strictRun := func(id string, cancel bool) M {
		t.Helper()
		job := request("/audits/"+id+"/retry", M{"resume_full_text": true, "auto_submit": false}, 202)
		path := "/audits/" + str(job, "audit_id")
		if cancel {
			request(path+"/cancel", M{}, 200)
		} else {
			_, op := auditRow(d, sharedWorkspaceID, str(job, "audit_id"))
			op.Status = "running"
			check(d.Save(&op))
			s.verifyAudit(context.Background(), op)
		}
		return request(path, nil, 200)
	}
	partial := strictRun(child.ID, false)
	if str(partial, "status") != "partial_success" || reading.Load() != 3 || verifying.Load() != 1 || synthesis.Load() != 4 {
		t.Fatalf("wrong upgrade stages %s %d %d %d", str(partial, "status"), reading.Load(), verifying.Load(), synthesis.Load())
	}
	paused := strictRun(str(partial, "id"), true)
	if str(paused, "status") != "cancelled" || num(object(object(paused["coverage"])["rule_review"]), "checked_pairs", -1) != 0 {
		t.Fatal("queued checkpoint counted as validated")
	}
	completed := strictRun(str(paused, "id"), false)
	if str(completed, "status") != "completed" || reading.Load() != 3 || verifying.Load() != 1 || synthesis.Load() != 5 {
		t.Fatalf("unexpected retry calls %d %d %d", reading.Load(), verifying.Load(), synthesis.Load())
	}
	for _, r := range maps(completed["results"]) {
		if str(r, "verdict") != "doubt" || len(maps(object(r["original_result"])["citations"])) == 0 {
			t.Fatal("lost prior evidence")
		}
	}
	saved, _ := auditRow(d, sharedWorkspaceID, child.ID)
	if saved.Body != child.Body {
		t.Fatal("screening snapshot mutated")
	}
}
