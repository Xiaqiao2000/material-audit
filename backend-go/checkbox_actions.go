package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

func scanFile(name string) bool {
	return has([]string{".pdf", ".png", ".jpg", ".jpeg", ".bmp", ".tiff", ".tif", ".webp"}, strings.ToLower(filepath.Ext(name)))
}

func embeddedImageReviewFile(name string) bool {
	return has([]string{".docx", ".xlsx", ".pptx"}, strings.ToLower(filepath.Ext(name)))
}

func checkboxReviewFile(name string) bool {
	return scanFile(name) || embeddedImageReviewFile(name)
}

func figureIndexOf(seg M) int {
	if n := num(object(seg["locator_meta"]), "figure_index", 0); n > 0 {
		return n
	}
	return figureNumber(str(seg, "locator_label"))
}

func figureIndexOfGap(gap M) int {
	if n := num(gap, "figure_index", 0); n > 0 {
		return n
	}
	return figureNumber(str(gap, "locator_label"))
}

func selectionFigures(parsed M) []int {
	var figures []int
	for _, w := range stringsOf(parsed["warnings"]) {
		if strings.Contains(w, "复选框待核（识读）") {
			if n := figureNumber(w); n > 0 {
				figures = append(figures, n)
			}
		}
	}
	for _, seg := range maps(parsed["segments"]) {
		meta := object(seg["locator_meta"])
		if embeddedImage(seg) && flag(meta, "checkbox_pending") {
			if n := figureIndexOf(seg); n > 0 {
				figures = append(figures, n)
			}
		}
	}
	for _, gap := range maps(parsed["scan_gaps"]) {
		if embeddedImage(gap) || num(gap, "page", 0) == 0 {
			if n := figureIndexOfGap(gap); n > 0 {
				figures = append(figures, n)
			}
		}
	}
	slices.Sort(figures)
	return slices.Compact(figures)
}

func figureLabelFor(parsed M, figure int) string {
	for _, seg := range maps(parsed["segments"]) {
		if embeddedImage(seg) && figureIndexOf(seg) == figure {
			if label := str(seg, "locator_label"); label != "" {
				return label
			}
		}
	}
	for _, gap := range maps(parsed["scan_gaps"]) {
		if figureIndexOfGap(gap) == figure {
			if label := str(gap, "locator_label"); label != "" {
				return label
			}
		}
	}
	return fmt.Sprintf("嵌入图片 %d", figure)
}

func selectionPages(parsed M) []int {
	var warnings []string
	for _, w := range stringsOf(parsed["warnings"]) {
		if strings.Contains(w, "复选框待核（识读）") {
			warnings = append(warnings, w)
		}
	}
	pages := manualReviewPages(warnings)
	for _, seg := range maps(parsed["segments"]) {
		meta := object(seg["locator_meta"])
		if page := num(meta, "page", 0); page > 0 && flag(meta, "checkbox_pending") {
			pages = append(pages, page)
		}
	}
	for _, gap := range maps(parsed["scan_gaps"]) {
		if page := num(gap, "page", 0); page > 0 {
			pages = append(pages, page)
		}
	}
	slices.Sort(pages)
	return slices.Compact(pages)
}

func decidedPages(parsed M) map[int]bool {
	out := map[int]bool{}
	for _, seg := range maps(parsed["segments"]) {
		meta := object(seg["locator_meta"])
		for _, box := range maps(meta["checkboxes"]) {
			if box["decision"] != nil {
				if page := num(meta, "page", 0); page > 0 && !embeddedImage(seg) {
					out[page] = true
				}
			}
		}
	}
	return out
}

func redetectPages(parsed M) []int {
	locked := decidedPages(parsed)
	return slices.DeleteFunc(selectionPages(parsed), func(page int) bool { return locked[page] })
}

func currentParse(d *gorm.DB, e Entity, version string) M {
	file := unpack(e.Body)
	if str(file, "pending_operation_id") != "" || !has([]string{"parsed", "parsed_with_warning"}, str(file, "parse_status")) || version == "" || version != str(file, "parse_version_id") {
		conflict("解析中或版本已变化，请刷新材料后核对")
	}
	return linkedParse(d, e, version)
}

func linkedParse(d *gorm.DB, e Entity, version string) M {
	file := unpack(e.Body)
	var p Parse
	check(d.Where("owner_id=? AND material_id=? AND id=? AND sha256=?", e.OwnerID, e.ID, version, str(file, "sha256")).First(&p))
	if p.ID != version || p.OwnerID != e.OwnerID || p.MaterialID != e.ID || p.Sha256 != str(file, "sha256") {
		absent()
	}
	return unpack(p.Body)
}

// Only server-issued identifiers on the current segment are addressable.
func reviewBox(parsed M, id string) (M, M) {
	if !internalID.MatchString(id) {
		absent()
	}
	for _, seg := range maps(parsed["segments"]) {
		meta := object(seg["locator_meta"])
		if str(seg, "parse_source") != "vlm" || num(meta, "detector_version", 0) != 2 {
			continue
		}
		for _, b := range maps(meta["checkboxes"]) {
			if _, ok := scanRect(b["bbox"]); ok && str(b, "review_id") == id && str(b, "label") != "" {
				return seg, b
			}
		}
	}
	absent()
	return nil, nil
}

// Regions with no reliable text binding may be inspected, never written.
// Derive a version-specific opaque ID. No crop coordinates come from HTTP.
func unboundRegions(parsed M, version string) []M {
	var regions []M
	add := func(meta M, label string, embedded bool) {
		page := num(meta, "page", 0)
		fig := 0
		if embedded {
			page = 0
			fig = num(meta, "figure_index", 0)
			if fig == 0 {
				fig = figureNumber(label)
			}
			if label == "" && fig > 0 {
				label = fmt.Sprintf("嵌入图片 %d", fig)
			}
		}
		bound := map[string]bool{}
		for _, b := range maps(meta["checkboxes"]) {
			if str(b, "review_id") != "" || str(b, "state") != "unknown" {
				bound[pack(b["bbox"])] = true
			}
		}
		for _, c := range maps(meta["candidates"]) {
			if _, ok := scanRect(c["bbox"]); !ok || bound[pack(c["bbox"])] {
				continue
			}
			var id string
			if embedded {
				id = digest([]byte(pack([]any{version, 0, label, c["bbox"]})))[:32]
			} else {
				id = digest([]byte(pack([]any{version, page, c["bbox"]})))[:32]
			}
			row := M{"id": id, "page": page, "bbox": c["bbox"], "reason_code": "unbound_region", "reason": "图像中有疑似标记，未能与文字对应", "state": "unknown", "source": c["source"], "can_preview": true, "can_confirm": false, "can_revoke": false}
			if embedded {
				row["locator_label"] = label
				if fig > 0 {
					row["figure_index"] = fig
				}
			}
			regions = append(regions, row)
		}
	}
	for _, seg := range maps(parsed["segments"]) {
		if meta := object(seg["locator_meta"]); flag(meta, "checkbox_pending") {
			add(meta, str(seg, "locator_label"), embeddedImage(seg))
		}
	}
	for _, gap := range maps(parsed["scan_gaps"]) {
		add(gap, str(gap, "locator_label"), embeddedImage(gap) || num(gap, "page", 0) == 0)
	}
	return regions
}

func previewRegion(parsed M, version, id string) (int, int, rect) {
	if !internalID.MatchString(id) {
		absent()
	}
	for _, item := range unboundRegions(parsed, version) {
		if str(item, "id") == id {
			area, _ := scanRect(item["bbox"])
			return num(item, "page", 0), num(item, "figure_index", 0), area
		}
	}
	seg, b := reviewBox(parsed, id)
	area, _ := scanRect(b["bbox"])
	if embeddedImage(seg) {
		return 0, figureIndexOf(seg), area
	}
	return num(object(seg["locator_meta"]), "page", 0), 0, area
}

func (s *Server) listCheckboxes(c *gin.Context) {
	e := entity(s.db, s.workspaceID(c), "material", c.Param("id"))
	file := unpack(e.Body)
	version := c.DefaultQuery("parse_version_id", str(file, "parse_version_id"))
	parsed := currentParse(s.db, e, version)
	items := []M{}
	locatedPages := map[int]bool{}
	locatedFigures := map[int]bool{}
	reviewable := checkboxReviewFile(e.Name)
	for _, seg := range maps(parsed["segments"]) {
		meta := object(seg["locator_meta"])
		embedded := embeddedImage(seg)
		page := num(meta, "page", 0)
		figure := 0
		if embedded {
			page = 0
			figure = figureIndexOf(seg)
		}
		text := []rune(str(seg, "text"))
		for _, b := range maps(meta["checkboxes"]) {
			if !reviewable || str(b, "review_id") == "" {
				continue
			}
			choice := object(b["decision"])
			item := pick(b, "bbox", "reason", "source", "machine_state", "state", "label")
			pos := num(b, "offset", 0)
			if pos < 0 || pos >= len(text) {
				continue
			}
			merge(item, M{"id": b["review_id"], "page": page, "reason_code": "selection_uncertain", "context": string(text[max(0, pos-42):min(len(text), pos+60)]), "can_confirm": choice == nil, "can_revoke": choice != nil, "can_preview": true})
			if embedded {
				item["locator_label"] = str(seg, "locator_label")
				item["figure_index"] = figure
			}
			if choice != nil {
				item["confirmed_at"], item["confirmed_by"], item["state"] = choice["at"], object(choice["actor"])["display_name"], choice["state"]
			}
			if str(b, "state") == "unknown" && str(meta, "inventory_gap") == "" {
				if embedded && figure > 0 {
					locatedFigures[figure] = true
				} else if page > 0 {
					locatedPages[page] = true
				}
			}
			items = append(items, item)
		}
	}
	if reviewable {
		for _, r := range unboundRegions(parsed, version) {
			items = append(items, r)
			if fig := num(r, "figure_index", 0); fig > 0 {
				locatedFigures[fig] = true
			} else if p := num(r, "page", 0); p > 0 {
				locatedPages[p] = true
			}
		}
	}
	for _, page := range selectionPages(parsed) {
		if !locatedPages[page] {
			items = append(items, M{"id": fmt.Sprintf("page-%d", page), "page": page, "reason_code": "inventory_gap", "reason": "选项清单或位置未能核实，请重新识读并对照原件。", "state": "unknown", "source": "scan", "can_confirm": false, "can_preview": false, "can_revoke": false})
		}
	}
	for _, figure := range selectionFigures(parsed) {
		if !locatedFigures[figure] {
			items = append(items, M{"id": fmt.Sprintf("figure-%d", figure), "page": 0, "locator_label": figureLabelFor(parsed, figure), "figure_index": figure, "reason_code": "inventory_gap", "reason": "选项清单或位置未能核实，请对照原件核对。", "state": "unknown", "source": "scan", "can_confirm": false, "can_preview": false, "can_revoke": false})
		}
	}
	slices.SortStableFunc(items, func(a, b M) int {
		if diff := num(a, "page", 0) - num(b, "page", 0); diff != 0 {
			return diff
		}
		return num(a, "figure_index", 0) - num(b, "figure_index", 0)
	})
	imageGaps := maps(parsed["image_gaps"])
	if imageGaps == nil {
		imageGaps = []M{}
	}
	c.Header("Cache-Control", "private, no-store")
	ok(c, M{"parse_version_id": version, "checkbox_review": file["checkbox_review"], "items": items, "image_gaps": imageGaps, "can_redetect": scanFile(e.Name) && len(redetectPages(parsed)) > 0})
}

func (s *Server) checkedOriginal(e Entity) string {
	sha := str(unpack(e.Body), "sha256")
	path := s.blobPath(e.OwnerID, sha)
	f, err := os.Open(path)
	if err != nil {
		conflict("原件不可读取，请重新核对材料")
	}
	defer f.Close()
	h := sha256.New()
	if n, err := io.Copy(h, io.LimitReader(f, s.fileLimit+1)); err != nil || n > s.fileLimit || hex.EncodeToString(h.Sum(nil)) != sha {
		conflict("原件与解析版本不符，请重新核对材料")
	}
	return path
}

var previewSlots = make(chan struct{}, 2)

func (s *Server) checkboxPreview(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	c.Header("X-Content-Type-Options", "nosniff")
	version := required(M{"version": c.Query("parse_version_id")}, "version")
	e := entity(s.db, s.workspaceID(c), "material", c.Param("id"))
	if !checkboxReviewFile(e.Name) {
		absent()
	}
	parsed := currentParse(s.db, e, version)
	page, figure, area := previewRegion(parsed, version, c.Param("item"))
	embedded := embeddedImageReviewFile(e.Name)
	if embedded {
		if figure <= 0 {
			absent()
		}
	} else if page <= 0 || page > num(parsed, "pages", 0) {
		absent()
	}
	select {
	case previewSlots <- struct{}{}:
		defer func() { <-previewSlots }()
	default:
		reject(429, "preview_busy", "正在加载其他预览，请稍后重试")
	}
	tmp, err := os.MkdirTemp("", "material-review-")
	must(err)
	defer os.RemoveAll(tmp)
	ctx, cancel := context.WithTimeout(c.Request.Context(), 20*time.Second)
	defer cancel()
	var images []M
	if embedded {
		docs, err := s.parseOfficePicture(ctx, s.checkedOriginal(e), e.Name, tmp, figure)
		if err != nil || len(docs) != 1 || str(docs[0], "status") == "failed" {
			invalid("无法预览该嵌入图片")
		}
		images = maps(docs[0]["images"])
		if len(images) != 1 || num(images[0], "figure_index", num(images[0], "page", 0)) != figure {
			invalid("无法定位嵌入图片")
		}
	} else {
		docs, err := s.parseFile(ctx, s.checkedOriginal(e), e.Name, tmp, 0, page)
		if err != nil || len(docs) != 1 || num(docs[0], "pages", 0) != num(parsed, "pages", 0) {
			invalid("无法预览该页")
		}
		images = maps(docs[0]["images"])
		if len(images) != 1 || num(images[0], "page", 0) != page {
			invalid("无法定位原件页")
		}
	}
	data := scanBytes(tmp, images[0])
	preview := scanCrop(data, area, true)
	if len(preview) == 0 {
		invalid("局部图像不可用")
	}
	cur := entity(s.db, e.OwnerID, "material", e.ID)
	if cur.Name != e.Name || version != str(unpack(cur.Body), "parse_version_id") || str(unpack(cur.Body), "pending_operation_id") != "" {
		conflict("材料已变化，请刷新后重试")
	}
	c.Data(200, "image/png", preview)
}

func updateSelectionWarning(parsed M, page int, reason string) {
	prefix := fmt.Sprintf("第 %d 页复选框待核（识读）", page)
	warnings := slices.DeleteFunc(stringsOf(parsed["warnings"]), func(w string) bool { return strings.HasPrefix(w, prefix) })
	if reason != "" {
		warnings = append(warnings, scanWarning(page, reason))
	}
	parsed["warnings"], parsed["status"] = warnings, "parsed_with_warning"
	if len(warnings) == 0 && len(maps(parsed["image_gaps"])) == 0 {
		parsed["status"] = "parsed"
	}
	refreshSelections(parsed)
}

func updateEmbeddedSelectionWarning(parsed M, label, reason string) {
	prefix := label + "复选框待核（识读）"
	warnings := slices.DeleteFunc(stringsOf(parsed["warnings"]), func(w string) bool { return strings.HasPrefix(w, prefix) })
	if reason != "" {
		warnings = append(warnings, fmt.Sprintf("%s复选框待核（识读）：%s，请核对原件。", label, reason))
	}
	parsed["warnings"], parsed["status"] = warnings, "parsed_with_warning"
	if len(warnings) == 0 && len(maps(parsed["image_gaps"])) == 0 {
		parsed["status"] = "parsed"
	}
	refreshSelections(parsed)
}

func (s *Server) decideCheckbox(c *gin.Context) {
	owner, input := s.workspaceID(c), read(c)
	action, version := required(input, "action"), required(input, "parse_version_id")
	state := str(input, "state")
	for k := range input {
		if !has([]string{"action", "state", "parse_version_id"}, k) {
			invalid("只能提交选项状态与当前版本")
		}
	}
	if (action == "confirm" && !has([]string{"checked", "unchecked", "unreadable"}, state)) || (action != "confirm" && action != "revoke") || (action == "revoke" && input["state"] != nil) {
		invalid("请指定有效的复核结论")
	}
	var result M
	tx(s.db, owner, func(d *gorm.DB) {
		e := entity(d, owner, "material", c.Param("id"))
		if !checkboxReviewFile(e.Name) {
			absent()
		}
		file := unpack(e.Body)
		parsed := currentParse(d, e, version)
		seg, box := reviewBox(parsed, c.Param("item"))
		if (action == "confirm") != (box["decision"] == nil) {
			conflict("该选项已变化，请刷新后核对")
		}
		s.checkedOriginal(e)
		meta := object(seg["locator_meta"])
		embedded := embeddedImage(seg) || embeddedImageReviewFile(e.Name)
		page := num(meta, "page", 0)
		figure := 0
		label := str(seg, "locator_label")
		if embedded {
			page = 0
			figure = figureIndexOf(seg)
			if label == "" && figure > 0 {
				label = fmt.Sprintf("嵌入图片 %d", figure)
			}
		}
		reviews := maps(parsed["blank_page_reviews"])
		applyBlankReviews(parsed, nil)
		now := time.Now().UTC()
		actor := actorSnapshot(who(c))
		box["state"] = "unknown"
		if action == "confirm" {
			box["decision"] = M{"state": state, "actor": actor, "at": now}
			if state != "unreadable" {
				box["state"] = state
			}
		} else {
			delete(box, "decision")
		}
		boxes := maps(meta["checkboxes"])
		text, valid := rewriteMarks(str(seg, "text"), boxes)
		if !valid {
			conflict("选项位置不匹配，请重新识读")
		}
		seg["text"] = text
		reason := str(meta, "inventory_gap")
		for _, b := range boxes {
			if str(b, "state") == "unknown" {
				reason = str(b, "reason")
				if reason == "" {
					reason = "仍有未核实选项"
				}
				break
			}
		}
		if reason != "" {
			meta["checkbox_pending"] = true
		} else {
			delete(meta, "checkbox_pending")
		}
		if embedded {
			updateEmbeddedSelectionWarning(parsed, label, reason)
		} else {
			updateSelectionWarning(parsed, page, reason)
		}
		file["blank_page_reviews"] = applyBlankReviews(parsed, reviews)
		event := M{"action": action, "state": state, "item": c.Param("item"), "page": page, "actor": actor, "at": now, "previous_parse_id": version}
		if embedded {
			event["locator_label"] = label
			event["figure_index"] = figure
		}
		parsed["checkbox_review_event"] = event
		p := Parse{ID: uid(), OwnerID: owner, MaterialID: e.ID, Sha256: str(file, "sha256"), Body: pack(parsed)}
		check(d.Create(&p))
		count := 0
		for _, s := range maps(parsed["segments"]) {
			count += len([]rune(str(s, "text")))
		}
		merge(file, M{"parse_version_id": p.ID, "parse_status": parsed["status"], "char_count": count, "warnings": parsed["warnings"], "checkbox_review": parsed["checkbox_review"]})
		updateEntity(d, &e, file)
		if embedded {
			s.logWorkspaceChange(d, who(c), "edit", "material", e.ID, fmt.Sprintf("%s复选框 · %s %s", label, action, state))
		} else {
			s.logWorkspaceChange(d, who(c), "edit", "material", e.ID, fmt.Sprintf("第 %d 页复选框 · %s %s", page, action, state))
		}
		result = materialReviewDetail(materialView(e), parsed)
	})
	ok(c, result)
}
