package main

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"mime/multipart"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

// This exercises the real MySQL constraints and transaction boundaries used by
// the HTTP handlers. Authentication is tested separately. The destination is a
// dedicated test database, and all business rows are rolled back after the test.
func TestSharedWorkspaceAttribution(t *testing.T) {
	db := openTestDatabase(t, "AUDIT_WORKSPACE_TEST_DSN")
	if err := migrateSchema(db); err != nil {
		t.Fatal(err)
	}
	d := db.Begin()
	check(d)
	defer d.Rollback()
	ensureSharedWorkspace(d)
	ensureSharedWorkspace(d)
	if n := len(globalPoints(d, sharedWorkspaceID)); n != 4 {
		t.Fatalf("got %d global points after two bootstraps", n)
	}
	s := Server{db: d, sharedWorkspace: true, key: make([]byte, 32)}
	alice := User{ID: uid(), Username: "alice", DisplayName: "甲"}
	bob := User{ID: uid(), Username: "bob", DisplayName: "乙"}
	aliceUpload := M{"uploaded_by": actorSnapshot(alice), "uploaded_at": time.Now().UTC()}
	bobUpload := M{"uploaded_by": actorSnapshot(bob), "uploaded_at": time.Now().UTC()}
	const name = "合同.txt"
	sum := digest([]byte("old contract"))
	file, _ := s.assignMaterial(d, sharedWorkspaceID, "", name, sum, 12, "", "", "contract", uid(), aliceUpload)
	markParsed := func(e *Entity) {
		body := unpack(e.Body)
		body["parse_status"] = "parsed"
		delete(body, "pending_operation_id")
		updateEntity(d, e, body)
	}
	markParsed(&file)
	duplicate, action := s.assignMaterial(d, sharedWorkspaceID, "", name, sum, 12, "", "", "contract", uid(), bobUpload)
	actorID := func(resource M, key string) string {
		t.Helper()
		person, ok := resource[key].(M)
		if !ok {
			t.Fatalf("missing %s in test resource", key)
		}
		return str(person, "id")
	}
	if action != "reused" || actorID(materialView(duplicate), "uploaded_by") != alice.ID {
		t.Fatal("duplicate upload changed the uploader")
	}
	delivery := createEntity(d, sharedWorkspaceID, "material", "", "交付件.txt", M{"purpose": "delivery", "parse_status": "parsed", "revision_id": uid()})
	model := createEntity(d, sharedWorkspaceID, "model", "", "测试模型", merge(baseModel(), M{"base_url": "https://gateway.invalid"}))
	body := M{"model_id": model.ID, "material_ids": []string{delivery.ID}, "contract_material_ids": []string{file.ID}}
	submit := func(actor User, path string) M {
		t.Helper()
		router := gin.New()
		router.Use(func(c *gin.Context) { c.Set("actor", actor) })
		s.auditRoutes(router.Group("/api"))
		req := httptest.NewRequest("POST", "/api"+path, bytes.NewBufferString(pack(body)))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Idempotency-Key", "same-browser-key")
		resp := httptest.NewRecorder()
		router.ServeHTTP(resp, req)
		var envelope struct{ Data M }
		if resp.Code/100 != 2 || json.Unmarshal(resp.Body.Bytes(), &envelope) != nil || envelope.Data == nil {
			t.Fatalf("audit submission failed (%d)", resp.Code)
		}
		return envelope.Data
	}
	first := submit(bob, "/audits")
	again := submit(bob, "/audits")
	other := submit(alice, "/audits")
	if first["audit_id"] != again["audit_id"] || !flag(again, "idempotent_replay") || first["audit_id"] == other["audit_id"] {
		t.Fatal("idempotency not scoped to submitting user")
	}
	a, op := auditRow(d, sharedWorkspaceID, str(first, "audit_id"))
	check(d.Model(&op).Update("status", "completed"))
	report := reportView(d, a, op)
	if actorID(report, "actor") != bob.ID || actorID(maps(report["contracts"])[0], "uploaded_by") != alice.ID {
		t.Fatal("report initiator or contract uploader incorrect")
	}
	rev, _ := s.assignMaterial(d, sharedWorkspaceID, "", name, digest([]byte("new contract")), 12, "", "", "contract", uid(), bobUpload)
	revision := materialView(rev)
	if actorID(revision, "uploaded_by") != bob.ID || actorID(maps(revision["revisions"])[0], "uploaded_by") != alice.ID {
		t.Fatal("revision lost original uploader")
	}
	child := submit(alice, "/audits/"+a.ID+"/reaudit")
	ca, cop := auditRow(d, sharedWorkspaceID, str(child, "audit_id"))
	cr := reportView(d, ca, cop)
	if actorID(cr, "actor") != alice.ID || actorID(cr["parent_audit"].(M), "actor") != bob.ID || actorID(maps(cr["contracts"])[0], "uploaded_by") != alice.ID {
		t.Fatal("reaudit lost initiator, parent initiator or frozen uploader")
	}
	t.Run("ZIP成员和重解析", func(t *testing.T) {
		var archive bytes.Buffer
		z := zip.NewWriter(&archive)
		f, err := z.Create("检查清单.txt")
		if err != nil {
			t.Fatal(err)
		}
		if _, err = f.Write([]byte("本次验收检查清单")); err != nil {
			t.Fatal(err)
		}
		if err = z.Close(); err != nil {
			t.Fatal(err)
		}
		var payload bytes.Buffer
		mp := multipart.NewWriter(&payload)
		part, err := mp.CreateFormFile("files", "交付.zip")
		if err != nil {
			t.Fatal(err)
		}
		if _, err = part.Write(archive.Bytes()); err != nil {
			t.Fatal(err)
		}
		if err = mp.Close(); err != nil {
			t.Fatal(err)
		}
		s.python, err = exec.LookPath("python3")
		if err != nil {
			t.Fatal(err)
		}
		s.parser, err = filepath.Abs("../parser-py/parser_cli.py")
		if err != nil {
			t.Fatal(err)
		}
		s.storage = t.TempDir()
		s.fileLimit, s.expanded, s.uploadLimit = 1<<20, 1<<20, 1<<20
		s.entries, s.depth = 10, 2
		ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
		ctx.Set("actor", alice)
		ctx.Request = httptest.NewRequest("POST", "/materials/upload", &payload)
		ctx.Request.Header.Set("Content-Type", mp.FormDataContentType())
		s.upload(ctx)
		run := func(kind string, actor User) Operation {
			t.Helper()
			var job Operation
			check(d.Where("owner_id=? AND type=? AND status='queued'", sharedWorkspaceID, kind).First(&job))
			job.Status = "running"
			check(d.Save(&job))
			s.processUpload(context.Background(), job)
			job = operation(d, sharedWorkspaceID, job.ID)
			if job.Status != "completed" || actorID(recordView(job), "actor") != actor.ID {
				t.Fatalf("%s did not complete with expected actor, status %s", kind, job.Status)
			}
			return job
		}
		upload := run("upload", alice)
		files := maps(unpack(upload.Body)["files"])
		if len(files) != 2 {
			t.Fatal("ZIP did not produce the expected member")
		}
		rootID := str(files[0], "material_id")
		childID := str(files[1], "material_id")
		ctx, _ = gin.CreateTestContext(httptest.NewRecorder())
		ctx.Set("actor", bob)
		ctx.Params = gin.Params{{Key: "id", Value: rootID}}
		ctx.Request = httptest.NewRequest("POST", "/materials/"+rootID+"/reparse", nil)
		s.reparse(ctx)
		run("reparse", bob)
		for _, id := range []string{rootID, childID} {
			if actorID(materialView(entity(d, sharedWorkspaceID, "material", id)), "uploaded_by") != alice.ID {
				t.Fatal("reparse changed ZIP uploader")
			}
		}
	})
	// Past personal jobs remain in their original queue when mode is switched.
	privateJob := Operation{ID: uid(), OwnerID: alice.ID, Type: "upload", Title: "旧个人任务", Status: "queued", Body: "{}"}
	check(d.Create(&privateJob))
	for _, tc := range []struct {
		shared bool
		want   int64
	}{{true, 0}, {false, 1}} {
		mode := Server{sharedWorkspace: tc.shared}
		var count int64
		check(mode.workQueue(d.Model(&Operation{})).Where("id=?", privateJob.ID).Count(&count))
		if count != tc.want {
			t.Fatal("worker queue unexpectedly crossed workspace boundary")
		}
	}
	// Use the model route to update its key, and check the recorded target
	// and actor without exposing either the key or its encrypted value.
	edit := func() {
		ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
		ctx.Params = gin.Params{{Key: "id", Value: model.ID}}
		ctx.Set("actor", bob)
		ctx.Request = httptest.NewRequest("PUT", "/models/"+model.ID, strings.NewReader(pack(M{"api_key": "fixture-key"})))
		ctx.Request.Header.Set("Content-Type", "application/json")
		s.catalog(ctx, "model", "edit")
	}
	check(d.SavePoint("before_model_edit"))
	edit()
	check(d.RollbackTo("before_model_edit"))
	edit()
	var changes []Operation
	check(d.Where("owner_id=? AND type=? AND body->>'$.target_id'=?", sharedWorkspaceID, "change", model.ID).Find(&changes))
	saved := unpack(entity(d, sharedWorkspaceID, "model", model.ID).Body)
	if s.crypt(sharedWorkspaceID, str(saved, "secret"), false) != "fixture-key" {
		t.Fatal("model key was not bound to the shared workspace")
	}
	if len(changes) != 1 || actorID(recordView(changes[0]), "actor") != bob.ID || strings.Contains(changes[0].Body, "fixture-key") || strings.Contains(changes[0].Body, str(saved, "secret")) {
		t.Fatal("change record was not transactional or contained model credentials")
	}
}
