package main

import (
	"errors"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strings"

	"gorm.io/gorm"
)

func isSafeBlobHash(hash string) bool {
	if len(hash) != 64 {
		return false
	}
	if filepath.Base(hash) != hash || strings.Contains(hash, "..") || strings.ContainsAny(hash, `/\`) {
		return false
	}
	return true
}

func collectParseRefsFromObject(obj M, keep map[string]bool) {
	if obj == nil {
		return
	}
	add := func(v string) {
		if v = strings.TrimSpace(v); v != "" {
			keep[v] = true
		}
	}
	add(str(obj, "parse_version_id"))
	for _, k := range []string{"files", "materials", "contracts"} {
		for _, f := range maps(obj[k]) {
			add(str(f, "parse_version_id"))
		}
	}
	for _, it := range maps(obj["items"]) {
		add(str(it, "parse_version_id"))
		for _, c := range maps(it["citations"]) {
			add(str(c, "parse_version_id"))
		}
	}
}

func collectApprovalParseRefs(body M, keep map[string]bool) {
	if body == nil {
		return
	}
	collectParseRefsFromObject(body, keep)
	for _, nested := range []string{"snapshot", "parent_audit", "report"} {
		collectParseRefsFromObject(object(body[nested]), keep)
	}
}

func collectBlobSHAsFromObject(obj M, keep map[string]bool) {
	if obj == nil {
		return
	}
	if hash := str(obj, "sha256"); isSafeBlobHash(hash) {
		keep[hash] = true
	}
	for _, k := range []string{"files", "materials", "contracts"} {
		for _, f := range maps(obj[k]) {
			if hash := str(f, "sha256"); isSafeBlobHash(hash) {
				keep[hash] = true
			}
		}
	}
}

func collectApprovalBlobSHAs(body M, keep map[string]bool) {
	if body == nil {
		return
	}
	collectBlobSHAsFromObject(body, keep)
	for _, nested := range []string{"snapshot", "parent_audit", "report"} {
		collectBlobSHAsFromObject(object(body[nested]), keep)
	}
}

func approvalReferencedRefs(d *gorm.DB, owner string) (blobSHAs map[string]bool, parseIDs map[string]bool) {
	blobSHAs = map[string]bool{}
	parseIDs = map[string]bool{}
	if d == nil || owner == "" {
		return blobSHAs, parseIDs
	}
	for _, approval := range entities(d, owner, "approval") {
		ab := unpack(approval.Body)
		collectApprovalBlobSHAs(ab, blobSHAs)
		collectApprovalParseRefs(ab, parseIDs)
	}
	return blobSHAs, parseIDs
}

// approvalReferencedParseVersions returns all parse_version_id values still
// referenced by approval snapshots (files, snapshot, parent_audit, report,
// items/citations) for the given owner so trash/material cleanup never deletes
// approval-backed parses.
func approvalReferencedParseVersions(d *gorm.DB, owner string) map[string]bool {
	_, parseIDs := approvalReferencedRefs(d, owner)
	return parseIDs
}

// referencedBlobHashes returns all blob sha256 values still referenced by
// materials, attachments, approvals (including blobs resolved from approval
// parse_version_id references even when sha256 is omitted on the approval file
// entry), review operations, parses, or audits.
func referencedBlobHashes(d *gorm.DB, owner string) map[string]bool {
	keep := map[string]bool{}
	if d == nil || owner == "" {
		return keep
	}
	for _, e := range entities(d, owner, "material") {
		b := unpack(e.Body)
		if hash := str(b, "sha256"); len(hash) == 64 {
			keep[hash] = true
		}
		for _, v := range maps(b["revisions"]) {
			if hash := str(v, "sha256"); len(hash) == 64 {
				keep[hash] = true
			}
		}
	}
	for _, attachment := range entities(d, owner, "dc_attachment") {
		if hash := str(unpack(attachment.Body), "sha256"); len(hash) == 64 {
			keep[hash] = true
		}
	}
	approvalSHAs, approvalParseIDs := approvalReferencedRefs(d, owner)
	for hash := range approvalSHAs {
		keep[hash] = true
	}
	var reviewHashes []string
	// Older snapshots may reference the original and the parse independently.
	// A missing JSON path yields SQL NULL and cannot be scanned into a string.
	check(d.Model(&Operation{}).Where("owner_id=? AND type IN ?", owner, []string{"doc_review", contractRuleJob}).
		Pluck("COALESCE(IF(type='doc_review', body->>'$.sha256', body->>'$.contract.sha256'), '')", &reviewHashes))
	for _, hash := range reviewHashes {
		if len(hash) == 64 {
			keep[hash] = true
		}
	}
	var hashes []string
	check(d.Model(&Parse{}).Where("owner_id=?", owner).Distinct().Pluck("sha256", &hashes))
	for _, hash := range hashes {
		if len(hash) == 64 {
			keep[hash] = true
		}
	}
	if len(approvalParseIDs) > 0 {
		var resolved []string
		check(d.Model(&Parse{}).
			Where("owner_id=? AND id IN ?", owner, sortedKeys(approvalParseIDs)).
			Pluck("COALESCE(NULLIF(sha256, ''), COALESCE(body->>'$.sha256', ''))", &resolved))
		for _, hash := range resolved {
			if isSafeBlobHash(hash) {
				keep[hash] = true
			}
		}
	}
	var audits []Audit
	check(d.Select("body").Where("owner_id=?", owner).Find(&audits))
	for _, a := range audits {
		b := unpack(a.Body)
		for _, k := range []string{"contracts", "materials"} {
			for _, v := range maps(b[k]) {
				if hash := str(v, "sha256"); len(hash) == 64 {
					keep[hash] = true
				}
			}
		}
	}
	return keep
}

// collectUnusedParsesForTrashPurge deletes Parse rows for a purged material
// that are no longer referenced by any live material, audit, doc_review,
// contract rule job, or approval snapshot. It returns the sha256 hashes of any
// deleted Parse rows so the caller can remove only those newly unreferenced blobs.
func collectUnusedParsesForTrashPurge(d *gorm.DB, owner, materialID string) []string {
	if d == nil || owner == "" || materialID == "" {
		return nil
	}
	var live int64
	check(d.Model(&Entity{}).Where("owner_id=? AND kind='material' AND id=?", owner, materialID).Count(&live))
	if live > 0 {
		return nil
	}
	keepSet := approvalReferencedParseVersions(d, owner)
	var docParses []string
	check(d.Model(&Operation{}).Where("owner_id=? AND type='doc_review' AND body->>'$.material_id'=?", owner, materialID).
		Where("JSON_TYPE(body->'$.parse_version_id')='STRING'").
		Pluck("JSON_UNQUOTE(JSON_EXTRACT(body,'$.parse_version_id'))", &docParses))
	for _, pid := range docParses {
		if pid != "" {
			keepSet[pid] = true
		}
	}
	var draftParses []string
	check(d.Model(&Operation{}).Where("owner_id=? AND type=? AND body->>'$.contract.id'=?", owner, contractRuleJob, materialID).
		Where("JSON_TYPE(body->'$.contract.parse_version_id')='STRING'").
		Pluck("JSON_UNQUOTE(JSON_EXTRACT(body,'$.contract.parse_version_id'))", &draftParses))
	for _, pid := range draftParses {
		if pid != "" {
			keepSet[pid] = true
		}
	}
	var audits []Audit
	check(d.Select("body").Where("owner_id=?", owner).Find(&audits))
	for _, a := range audits {
		m := unpack(a.Body)
		for _, k := range []string{"materials", "contracts"} {
			for _, v := range maps(m[k]) {
				if str(v, "id") == materialID {
					if pid := str(v, "parse_version_id"); pid != "" {
						keepSet[pid] = true
					}
				}
			}
		}
	}
	keep := sortedKeys(keepSet)
	q := d.Model(&Parse{}).Where("owner_id=? AND material_id=?", owner, materialID)
	if len(keep) > 0 {
		q = q.Where("id NOT IN ?", keep)
	}
	var deletedSHAs []string
	check(q.Distinct().Pluck("sha256", &deletedSHAs))
	delQ := d.Where("owner_id=? AND material_id=?", owner, materialID)
	if len(keep) > 0 {
		delQ = delQ.Where("id NOT IN ?", keep)
	}
	check(delQ.Delete(&Parse{}))
	var out []string
	for _, h := range deletedSHAs {
		if isSafeBlobHash(h) {
			out = append(out, h)
		}
	}
	return out
}

type specificBlobRemovalResult struct {
	RemovedBytes map[string]int64
	Referenced   map[string]bool
	Missing      map[string]bool
	Failed       map[string]error
}

// removeSpecificUnreferencedBlobs removes ONLY the explicitly named blob hashes
// under dir (storage/<owner>/blobs) that are still unreferenced in the database
// at execution time, returning each removed file's actual byte size on disk.
func removeSpecificUnreferencedBlobs(d *gorm.DB, owner, dir string, hashes []string) specificBlobRemovalResult {
	res := specificBlobRemovalResult{
		RemovedBytes: map[string]int64{},
		Referenced:   map[string]bool{},
		Missing:      map[string]bool{},
		Failed:       map[string]error{},
	}
	seen := map[string]bool{}
	var targets []string
	for _, h := range hashes {
		if !isSafeBlobHash(h) || seen[h] {
			continue
		}
		seen[h] = true
		targets = append(targets, h)
	}
	if len(targets) == 0 {
		return res
	}
	keep := referencedBlobHashes(d, owner)
	for _, h := range targets {
		if keep[h] {
			res.Referenced[h] = true
			continue
		}
		p := filepath.Join(dir, h[:2], h)
		info, err := os.Stat(p)
		if err != nil {
			if os.IsNotExist(err) {
				res.Missing[h] = true
				continue
			}
			res.Failed[h] = err
			log.Printf("specific blob stat error (%s): %v", h, err)
			continue
		}
		if !info.Mode().IsRegular() {
			res.Failed[h] = errors.New("blob path is not a regular file")
			continue
		}
		if rmErr := os.Remove(p); rmErr != nil {
			if os.IsNotExist(rmErr) {
				res.Missing[h] = true
				continue
			}
			res.Failed[h] = rmErr
			log.Printf("specific blob remove error (%s): %v", h, rmErr)
			continue
		}
		res.RemovedBytes[h] = info.Size()
	}
	return res
}

// removeUnreferencedBlobs walks the owner's blob directory and deletes any
// regular 64-char blob file not present in keep. Transient removal errors are
// logged and skipped rather than aborting the walk.
func removeUnreferencedBlobs(root string, keep map[string]bool) (removed int, failed int) {
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			if os.IsNotExist(err) {
				return nil
			}
			failed++
			log.Printf("unreferenced blob walk error (%s): %v", path, err)
			return nil
		}
		if entry.Type().IsRegular() && len(entry.Name()) == 64 && !keep[entry.Name()] {
			if rmErr := os.Remove(path); rmErr != nil && !os.IsNotExist(rmErr) {
				failed++
				log.Printf("unreferenced blob remove error (%s): %v", entry.Name(), rmErr)
				return nil
			}
			removed++
		}
		return nil
	})
	if err != nil && !os.IsNotExist(err) {
		failed++
		log.Printf("unreferenced blob sweep walk error: %v", err)
	}
	if failed > 0 {
		log.Print("unreferenced blob cleanup requires retry")
	}
	return removed, failed
}

// Call after the database transaction commits with fileMu held exclusively.
// A blob may be shared by several same-owner materials and historical reports.
func (s *Server) sweepBlobs(owner string) {
	keep := referencedBlobHashes(s.db, owner)
	root := filepath.Join(s.storage, owner, "blobs")
	removeUnreferencedBlobs(root, keep)
}
