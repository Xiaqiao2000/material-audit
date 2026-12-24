package main

import (
	"bytes"
	"net/http/httptest"

	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func transferTestRow(id, title, standard string) M {
	return M{"id": id, "title": title, "standard": standard, "relation": "new", "verified": true,
		"quote": "仅限原合同", "citation": M{"quote": "仅限原合同"}, "decision": M{"action": "accept"}}
}

func TestTransferExactStandards(t *testing.T) {
	a := transferTestRow("source01", "吞吐量", "10 Mb/s")
	b := transferTestRow("source02", "带宽下限", "10 Mb/s")
	existing := []Entity{{ID: "point", Body: pack(M{"code": "A1", "title": "吞吐量", "standard": "10 MB/s"})}}
	draft := M{"id": "draft", "rows": []M{a, b}}
	plan, _ := planContractTransfer(draft, map[string]string{"source01": ""}, existing)
	if num(plan, "created", 0) != 1 {
		t.Fatal("case-sensitive units cannot be treated as an identical standard")
	}
	_, changes := planContractTransfer(draft, map[string]string{"source01": "point", "source02": "point"}, existing)
	if len(changes) != 1 || str(changes[0].body, "standard") != "10 MB/s\n10 Mb/s" || len(maps(changes[0].body["contract_sources"])) != 2 {
		t.Fatal("merge must keep both sources, both distinct units, and no repeated paragraph")
	}
	point := componentReviewPoint(Entity{ID: "point", Body: pack(changes[0].body)})
	if applied := mergeDecisions([]M{point}, draft); len(applied) != 1 || len(maps(applied[0]["contract_rule_refs"])) != 2 {
		t.Fatal("a merged standard must keep both project citations on the selected point")
	}
}

func TestTransferNoCrossProjectQuoteOrRepeatedNewPoint(t *testing.T) {
	draft := M{"id": "draft", "rows": []M{transferTestRow("newpoint01", "组件服务", "每月检查")}}
	_, writes := planContractTransfer(draft, map[string]string{"newpoint01": ""}, nil)
	e := Entity{ID: "component", Body: pack(writes[0].body)}
	selected := componentReviewPoint(e)
	if strings.Contains(pack(selected), "仅限原合同") || selected["contract_sources"] != nil {
		t.Fatal("prior quotes cannot be exported as evidence for another audit")
	}
	applied := mergeDecisions([]M{selected}, draft)
	if len(applied) != 1 || applied[0]["id"] != "component" || len(maps(applied[0]["contract_rule_refs"])) != 1 || !strings.Contains(str(applied[0], "contract_basis"), "仅限原合同") {
		t.Fatal("the original contract must attach evidence to the chosen point once")
	}
	writes[0].body["standard"] = "每周检查"
	e.Body = pack(writes[0].body)
	if len(mergeDecisions([]M{componentReviewPoint(e)}, draft)) != 2 {
		t.Fatal("an edited component point must not suppress the confirmed contract standard")
	}
}

func TestTransferTeamDraftAttribution(t *testing.T) {
	db := openTestDatabase(t, "AUDIT_WORKSPACE_TEST_DSN")
	if err := migrateSchema(db); err != nil {
		t.Fatal(err)
	}
	d := db.Begin()
	check(d)
	defer d.Rollback()
	ensureSharedWorkspace(d)
	s := Server{db: d, sharedWorkspace: true, key: []byte(uid())}
	a, b := User{ID: uid(), Username: "alice"}, User{ID: uid(), Username: "bob"}
	tag := createEntity(d, sharedWorkspaceID, "tag", "", "测试组件", M{"status": "active"})
	r := transferTestRow(uid(), "组件服务", "每月检查")
	op := makeOp(d, sharedWorkspaceID, a, contractRuleJob, "测试合同", M{"stage": "confirmed", "confirmed_at": "2026-01-01", "rows": []M{r}})
	check(d.Model(&op).Update("status", "completed"))
	data := M{"tag_id": tag.ID, "version_name": "合成草稿", "rows": []M{{"id": r["id"]}}}
	request := func(mode string) M {
		t.Helper()
		router := gin.New()
		router.Use(func(c *gin.Context) { c.Set("actor", b) })
		s.contractRuleRoutes(router.Group("/api"))
		req := httptest.NewRequest("POST", "/api/contract-rules/"+op.ID+"/transfer?mode="+mode, bytes.NewBufferString(pack(data)))
		req.Header.Set("Content-Type", "application/json")
		resp := httptest.NewRecorder()
		router.ServeHTTP(resp, req)
		if resp.Code != 200 {
			t.Fatalf("transfer %s returned %d", mode, resp.Code)
		}
		return object(unpack(resp.Body.String())["data"])
	}
	data["preview_key"] = request("preview")["preview_key"]
	version := str(request("commit"), "version_id")
	if len(children(d, sharedWorkspaceID, "point", version)) != 1 {
		t.Fatal("shared transfer did not create one shared point")
	}
	var changes []Operation
	check(d.Where("owner_id=? AND type='change'", sharedWorkspaceID).Find(&changes))
	if len(changes) != 1 {
		t.Fatal("expected one attributed change")
	}
	change := unpack(changes[0].Body)
	if str(change, "target_id") != version || str(change, "action") != "transfer_rules" || str(object(change["actor"]), "id") != b.ID || strings.Contains(changes[0].Body, str(r, "quote")) {
		t.Fatal("incorrect target, actor or sensitive content in change log")
	}
}
