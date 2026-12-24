package main

import (
	"os"
	"path/filepath"
	"strings"

	"gorm.io/gorm"
)

func zipName(name string) bool { return strings.EqualFold(filepath.Ext(name), ".zip") }

func archiveSource(root Entity, relative string) (string, string) {
	b := unpack(root.Body)
	if parent, prefix := str(b, "archive_name"), str(b, "archive_path"); parent != "" || prefix != "" {
		if parent == "" || prefix == "" {
			return "", ""
		}
		return parent, prefix + "/" + relative
	}
	return root.Name, relative
}

// A direct reparse of a nested ZIP starts at the nested file's own bytes.
// Recover its original member IDs once, even if a user has since changed a
// display name. Recheck the exact revision and owner under the write lock.
func priorArchiveMembers(d *gorm.DB, root Entity) map[string]M {
	old := str(unpack(root.Body), "parse_version_id")
	if old == "" {
		return nil
	}
	refs := maps(linkedParse(d, root, old)["zip_members"])
	if len(refs) == 0 {
		return nil
	}
	ids := make([]string, 0, len(refs))
	byID := map[string]M{}
	for _, ref := range refs {
		id := str(ref, "material_id")
		ids = append(ids, id)
		byID[id] = ref
	}
	var children []Entity
	check(d.Select("id,body").Where("owner_id=? AND kind='material' AND id IN ?", root.OwnerID, ids).Find(&children))
	out := map[string]M{}
	for _, child := range children {
		path := str(unpack(child.Body), "archive_path")
		if path == "" {
			continue
		}
		if _, seen := out[path]; seen {
			out[path] = M{} // Ambiguity may not fall through to another material.
		} else {
			out[path] = byID[child.ID]
		}
	}
	return out
}

// The old parse remains the current version for the entire reservation.
// No half-built archive or temporary member list is persisted on cancellation.
type stagedArchive struct {
	parse              Parse
	data, row          M
	previous, revision string
}

func (a *stagedArchive) owns(e Entity, operationID string) bool {
	if a == nil || e.ID != a.parse.MaterialID || e.OwnerID != a.parse.OwnerID {
		return false
	}
	b := unpack(e.Body)
	return str(b, "pending_operation_id") == operationID && str(b, "parse_status") == "parsing" &&
		str(b, "sha256") == a.parse.Sha256 && str(b, "revision_id") == a.revision && str(b, "parse_version_id") == a.previous
}

// Decide reuse before sending any pixels to a reader. Reserve the exact
// member revision but release both locks before the potentially slow call.
// A normal duplicate upload reuses a sound parse. A requested ZIP reparse
// refreshes the parser output, never the original or a human decision.
func (s *Server) beginArchiveMember(op Operation, root Entity, stage *stagedArchive, prior map[string]M, tmp string, doc M) M {
	name := str(doc, "name")
	archive, path := archiveSource(root, str(doc, "archive_path"))
	row := M{"name": name, "archive_path": path, "status": "failed", "action": "failed"}
	if archive == "" || path == "" || stage == nil {
		row["message"] = "原包来源或路径不完整，请核对原包"
		return row
	}
	file, err := privateFile(tmp, str(doc, "blob"))
	if err != nil {
		row["message"] = strings.Join(stringsOf(doc["warnings"]), "；")
		return row
	}
	// Pre-check operation status and archive ownership before writing any blob
	// to disk so cancelled or conflicting ZIP parses do not leak orphan blobs.
	var preStatus string
	check(s.db.Model(&Operation{}).Select("status").Where("id=? AND owner_id=?", op.ID, op.OwnerID).Scan(&preStatus))
	if preStatus != "running" {
		return row
	}
	var preCurrent Entity
	check(s.db.Where("owner_id=? AND kind='material' AND id=?", op.OwnerID, root.ID).Limit(1).Find(&preCurrent))
	if preCurrent.ID != root.ID || !stage.owns(preCurrent, op.ID) || preCurrent.Name != root.Name || preCurrent.ParentID != root.ParentID {
		row["message"] = "原包或目录已变化，请重新核对成员"
		return row
	}
	s.fileMu.RLock()
	stored := false
	linked := false
	defer func() {
		s.fileMu.RUnlock()
		if stored && !linked {
			s.fileMu.Lock()
			defer s.fileMu.Unlock()
			s.sweepBlobs(op.OwnerID)
		}
	}()
	f, err := os.Open(file)
	must(err)
	defer f.Close()
	sha, size := s.storeBlob(op.OwnerID, f)
	stored = true
	original := unpack(root.Body)
	tx(s.db, op.OwnerID, func(d *gorm.DB) {
		var status string
		check(d.Model(&Operation{}).Select("status").Where("id=? AND owner_id=?", op.ID, op.OwnerID).Scan(&status))
		if status != "running" {
			return
		}
		current := entity(d, op.OwnerID, "material", root.ID)
		if !stage.owns(current, op.ID) || current.Name != root.Name || current.ParentID != root.ParentID {
			row["message"] = "原包或目录已变化，请重新核对成员"
			return
		}
		info := pick(original, "uploaded_by", "uploaded_at")
		var match Entity
		if ref, known := prior[path]; known {
			check(d.Where("owner_id=? AND kind='material' AND id=?", op.OwnerID, str(ref, "material_id")).Limit(1).Find(&match))
			b := unpack(match.Body)
			if match.ID == "" || match.ID == root.ID || str(b, "archive_path") != path || str(b, "sha256") != sha ||
				str(ref, "sha256") != sha || str(ref, "revision_id") == "" || str(ref, "revision_id") != str(b, "revision_id") ||
				flag(b, "document_center_upload") {
				row["message"] = "原包成员已变化，请核对原件及修订"
				return
			}
		} else {
			match = materialAt(d, op.OwnerID, root.ParentID, name, archive, path, info)
			if op.Type == "reparse" && match.ID != "" && str(unpack(match.Body), "sha256") != sha {
				row["message"] = "同路径已有不同修订，已保留原件"
				return
			}
		}
		child, action := s.assignOriginal(d, match, op.OwnerID, root.ParentID, name, sha, size, archive, path,
			str(original, "purpose"), op.ID, info)
		if action == "busy" {
			row["message"] = "成员已有其他解析任务，请稍后重新解析原包"
			return
		}
		linked = true
		member := unpack(child.Body)
		merge(row, M{"action": action, "material_id": child.ID, "revision_id": member["revision_id"], "sha256": sha})
		if action == "reused" && str(member, "pending_operation_id") != op.ID {
			confirmed := num(object(member["checkbox_review"]), "confirmed", 0) > 0
			if confirmed || op.Type != "reparse" && !zipName(name) {
				merge(row, pick(member, "pages", "char_count", "warnings", "checkbox_review"))
				row["status"], row["readability"] = member["parse_status"], readability(member)
				if confirmed {
					row["message"] = "已保留本成员的人工复选框确认和原解析版本。"
				}
				return
			}
			// Nested ZIPs need a fresh index even during duplicate upload.
			// Never overwrite the member list in an existing Parse snapshot.
			member["pending_operation_id"], member["parse_status"] = op.ID, "parsing"
			updateEntity(d, &child, member)
		}
		if action == "reused" && op.Type == "reparse" {
			row["action"] = "revised"
		}
		row["status"] = "parsing"
	})
	return row
}

// Each ZIP parse owns a flat list of its descendants, including nested archives.
// Blob handles come from this single parser run, so a directory named "inner.zip"
// cannot be mistaken for a nested archive with the same name.
func (s *Server) saveZipMembers(d *gorm.DB, op Operation, parses map[string]*stagedArchive, docs, children []M) (success, failure int) {
	members := map[string][]M{}
	incomplete := map[string]bool{}
	ancestryUnknown := false
	for i, doc := range docs {
		blob := str(doc, "blob")
		failedArchive := zipName(str(doc, "name")) && str(doc, "status") == "failed"
		if failedArchive {
			incomplete[blob] = true
		}
		if i == 0 {
			continue
		}
		row := children[i-1]
		parents := stringsOf(doc["container_blobs"])
		if len(parents) == 0 {
			// Older parsers guarantee the top-level ZIP, but supply no nested ancestry.
			parents = []string{""}
			ancestryUnknown = true
		}
		for _, parent := range parents {
			if failedArchive || str(row, "material_id") == "" || str(row, "revision_id") == "" || str(row, "sha256") == "" {
				incomplete[parent] = true
			}
			members[parent] = append(members[parent], pick(row, "material_id", "revision_id", "sha256"))
		}
	}
	for blob, stage := range parses {
		file := entity(d, op.OwnerID, "material", stage.parse.MaterialID)
		if !stage.owns(file, op.ID) {
			conflict("ZIP 解析版本已变化，请重新核对")
		}
		current := unpack(file.Body)
		refs := members[blob]
		if incomplete[blob] || (ancestryUnknown && blob != "") {
			refs = nil
		} else if refs == nil {
			refs = []M{}
		}
		row, data := stage.row, stage.data
		if refs == nil && retainUsableParse(d, file, current, stage.parse.Sha256) {
			row["status"], row["message"] = "failed", "本次未取得完整成员清单，已保留原包的解析版本。"
			failure++
		} else {
			data["zip_members"] = refs
			stage.parse.Body = pack(data)
			check(d.Create(&stage.parse))
			merge(current, M{"parse_version_id": stage.parse.ID, "parse_status": data["status"], "char_count": 0,
				"pages": num(data, "pages", 0), "warnings": data["warnings"], "checkbox_review": data["checkbox_review"]})
			s.suggest(d, op.OwnerID, file.Name, data, current)
			merge(row, pick(current, "pages", "char_count", "warnings", "checkbox_review"))
			row["status"], row["readability"] = data["status"], readability(current)
			row["message"] = strings.Join(stringsOf(data["warnings"]), "；")
			if str(data, "status") == "failed" {
				failure++
			} else {
				success++
			}
		}
		delete(current, "pending_operation_id")
		updateEntity(d, &file, current)
	}
	return success, failure
}

func legacyZipMembers(d *gorm.DB, owner string, zip M) []M {
	var ops []Operation
	check(d.Select("body,status").Where("owner_id=? AND type IN ? AND status IN ? AND JSON_CONTAINS(body->'$.files', ?)",
		owner, []string{"upload", "reparse"}, []string{"queued", "running", "completed"}, pack(M{"material_id": zip["id"]})).
		Order("created_at DESC,id DESC").Find(&ops))
	var proven []M
	for _, op := range ops {
		files := maps(unpack(op.Body)["files"])
		roots := 0
		match := false
		var refs []M
		for _, f := range files {
			if str(f, "archive_path") != "" {
				refs = append(refs, f)
				continue
			}
			if zipName(str(f, "name")) {
				roots++
				if str(f, "material_id") == str(zip, "id") && str(f, "revision_id") == str(zip, "revision_id") &&
					str(f, "sha256") == str(zip, "sha256") {
					match = true
				}
			}
		}
		// Historical multi-ZIP uploads interleave the roots and leave the child rows
		// unlabeled. Only a single archive-producing root is a trustworthy source.
		if match && active(op.Status) {
			conflict("ZIP 正在解析，请稍后重试")
		}
		if proven == nil && match && roots == 1 && len(refs) > 0 {
			proven = refs
		}
	}
	return proven
}

func selectedZipMembers(d *gorm.DB, owner string, zip M) []M {
	if has([]string{"queued", "parsing"}, str(zip, "parse_status")) {
		conflict("ZIP 正在解析，请稍后重试")
	}
	if str(zip, "parse_status") == "failed" {
		return nil
	}
	index, recorded := parseBody(d, owner, str(zip, "parse_version_id"))["zip_members"]
	refs := maps(index)
	if recorded && index != nil && len(refs) == 0 {
		return nil // A verified empty ZIP still belongs in the audit as a raw original.
	}
	if !recorded {
		refs = legacyZipMembers(d, owner, zip)
	}
	if len(refs) == 0 {
		conflict("ZIP 没有可核对的完整成员清单，请在解析结束后重试、重新解析原包或单独选择成员")
	}
	ids := make([]string, 0, len(refs))
	for _, ref := range refs {
		ids = append(ids, str(ref, "material_id"))
	}
	var entities []Entity
	check(d.Where("owner_id=? AND kind='material' AND id IN ?", owner, unique(ids)).Find(&entities))
	files := make(map[string]M, len(entities))
	for _, e := range entities {
		files[e.ID] = materialView(e)
	}
	out := make([]M, 0, len(refs))
	for _, ref := range refs {
		file := files[str(ref, "material_id")]
		if file == nil || str(ref, "revision_id") == "" || str(ref, "revision_id") != str(file, "revision_id") ||
			str(ref, "sha256") == "" || str(ref, "sha256") != str(file, "sha256") {
			conflict("ZIP 成员已移除或修订不一致，请重新解析原包或单独选择所需材料")
		}
		out = append(out, file)
	}
	return out
}

// Historical snapshots predate the frozen ZIP member count. A nested
// container is represented by the expanded members of its enclosing ZIP.
func snapshotArchives(group []M) map[string]bool {
	archives := map[string]bool{}
	for _, f := range group {
		if str(f, "archive_path") != "" {
			archives[str(f, "archive_name")] = true
		}
	}
	return archives
}

func archiveContainer(f M, archives map[string]bool) bool {
	count := num(f, "snapshot_member_count", -1)
	return zipName(str(f, "name")) && str(f, "parse_status") == "raw_only" && !fileNeedsManualReview(f) &&
		(count > 0 || count < 0 && (archives[str(f, "name")] || str(f, "archive_path") != ""))
}
