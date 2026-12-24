package main

import "gorm.io/gorm"

// seedRules has always stored is_global, including false for its component
// tags. User-created tags omit that key and the catalog input whitelist has
// never allowed setting it. Renaming a tag does not change its origin.
func canDeleteTag(body M) bool {
	_, seeded := body["is_global"].(bool)
	return !seeded && !flag(body, "ever_used")
}

// All callers hold the same workspace lock as tag deletion. Once referenced,
// the tag stays protected even if its material, version or report is removed.
func markTagsUsed(d *gorm.DB, owner string, ids []string) {
	if len(ids) != 0 {
		check(d.Model(&Entity{}).Where("kind='tag' AND owner_id=? AND id IN ?", owner, ids).
			Where("NOT JSON_CONTAINS_PATH(body,'one','$.is_global','$.ever_used')").
			UpdateColumn("body", gorm.Expr("JSON_SET(body,'$.ever_used',CAST('true' AS JSON))")))
	}
}

// Backfill only existing, verifiable references using IDs in this workspace.
// JSON_EXTRACT with multiple paths emits the matching scalar IDs as an array.
// UNION deduplicates references and materializes the derived update source.
// Both ID columns of every branch are binary. JSON_TABLE otherwise derives
// its text collation from the connection, which may differ from the schema.
const componentTagUsageSQL = `UPDATE ma_entities AS t
JOIN (
 SELECT CAST(owner_id AS BINARY) AS owner_id,CAST(parent_id AS BINARY) AS tag_id FROM ma_entities WHERE kind='version'
 UNION
 SELECT CAST(e.owner_id AS BINARY),CAST(j.tag_id AS BINARY) FROM ma_entities e
 JOIN JSON_TABLE(COALESCE(JSON_EXTRACT(e.body,'$.tag_ids[*]','$.suggested_tag_ids[*]'),JSON_ARRAY()),
  '$[*]' COLUMNS(tag_id VARCHAR(100) PATH '$')) j
 WHERE e.kind='material'
 UNION
 SELECT CAST(a.owner_id AS BINARY),CAST(j.tag_id AS BINARY) FROM ma_audits a
 JOIN JSON_TABLE(COALESCE(JSON_EXTRACT(a.body,'$.rule_versions[*].tag_id',
  '$.materials[*].tag_ids[*]','$.materials[*].suggested_tag_ids[*]',
  '$.contracts[*].tag_ids[*]','$.contracts[*].suggested_tag_ids[*]'),JSON_ARRAY()),
  '$[*]' COLUMNS(tag_id VARCHAR(100) PATH '$')) j
 UNION
 SELECT CAST(o.owner_id AS BINARY),CAST(j.tag_id AS BINARY) FROM ma_operations o
 JOIN JSON_TABLE(COALESCE(JSON_EXTRACT(o.body,'$.versions[*].tag_id','$.contract_rule_options.versions[*].tag_id'),JSON_ARRAY()),
  '$[*]' COLUMNS(tag_id VARCHAR(100) PATH '$')) j
 WHERE o.type IN ('contract_rules','upload','reparse')
) used ON t.owner_id=used.owner_id AND t.id=used.tag_id
SET t.body=JSON_SET(t.body,'$.ever_used',CAST('true' AS JSON))
WHERE t.kind='tag' AND NOT JSON_CONTAINS_PATH(t.body,'one','$.is_global','$.ever_used')`
