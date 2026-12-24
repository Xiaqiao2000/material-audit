package main

import (
	"bytes"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestTeamContractTemplatesAndQueuedSnapshot(t *testing.T) {
	db := openTestDatabase(t, "AUDIT_WORKSPACE_TEST_DSN")
	if err := migrateSchema(db); err != nil {
		t.Fatal(err)
	}
	d := db.Begin()
	check(d)
	defer d.Rollback()
	ensureSharedWorkspace(d)
	s := Server{db: d, sharedWorkspace: true}
	alice, bob := User{ID: uid(), Username: "alice"}, User{ID: uid(), Username: "bob"}
	request := func(actor User, method, suffix string, data M) M {
		t.Helper()
		router := gin.New()
		router.Use(func(c *gin.Context) { c.Set("actor", actor) })
		s.contractRuleRoutes(router.Group("/api"))
		req := httptest.NewRequest(method, "/api/contract-rule-templates"+suffix, bytes.NewBufferString(pack(data)))
		req.Header.Set("Content-Type", "application/json")
		resp := httptest.NewRecorder()
		router.ServeHTTP(resp, req)
		if resp.Code != 200 {
			t.Fatalf("%s %s returned %d", method, suffix, resp.Code)
		}
		return object(unpack(resp.Body.String())["data"])
	}
	before := request(alice, "GET", "", nil)
	if str(before, "scope") != "shared" {
		t.Fatal("shared scope missing")
	}
	general := byID(maps(before["items"]))["general"]
	const content = "合成测试：仅核验例行检查清单。"
	request(alice, "PUT", "/general", M{"scope": "shared", "revision": general["revision"], "name": general["name"], "content": content, "protocol": "非法覆盖"})
	readBack := request(bob, "GET", "", nil)
	modified := byID(maps(readBack["items"]))["general"]
	if str(modified, "content") != content || !flag(modified, "modified") || str(readBack, "protocol") != strings.TrimSpace(contractOutputProtocol) {
		t.Fatal("team override or fixed protocol incorrect")
	}
	var changes []Operation
	check(d.Where("owner_id=? AND type='change'", sharedWorkspaceID).Find(&changes))
	if len(changes) != 1 || str(object(unpack(changes[0].Body)["actor"]), "id") != alice.ID || strings.Contains(changes[0].Body, content) {
		t.Fatal("incorrect team attribution or template body in log")
	}
	// Freeze options at upload time. Parsing may finish after someone restores the template.
	model := createEntity(d, sharedWorkspaceID, "model", "", "测试模型", merge(baseModel(), M{"base_url": "https://gateway.invalid"}))
	project := createEntity(d, sharedWorkspaceID, "dc_project", "", "合成项目", M{"formal": true})
	options := s.contractOptions(d, sharedWorkspaceID, M{"project_id": project.ID, "model_id": model.ID}, "contract")
	restored := request(bob, "POST", "/general/restore", M{"scope": "shared", "revision": modified["revision"]})
	fresh := byID(maps(restored["items"]))["general"]
	if fresh["content"] != general["content"] || fresh["revision"] == general["revision"] || flag(fresh, "modified") {
		t.Fatal("restore must return to the shipped defaults with a fresh revision")
	}
	job := s.enqueueContract(d, sharedWorkspaceID, actorSnapshot(alice), M{"id": uid(), "name": "合成.txt", "purpose": "contract"}, options)
	frozen := frozenContractPrompt(unpack(job.Body))
	if job.Status != "queued" || str(frozen, "system_prompt") != content+"\n\n"+str(before, "protocol") {
		t.Fatal("queued draft did not retain upload-time prompt")
	}
}
