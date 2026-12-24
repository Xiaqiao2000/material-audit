package main

import (
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// Only a scan warning with no retained text on that page can be cleared as blank.
func blankWarningPage(warning string) int {
	number, detail, ok := strings.Cut(strings.TrimPrefix(warning, "第 "), " 页")
	if !ok || !strings.HasPrefix(warning, "第 ") || !(detail == "需要视觉模型或 OCR 识读" || strings.HasPrefix(detail, "扫描内容待人工复核")) {
		return 0
	}
	page, err := strconv.Atoi(number)
	if err != nil || page < 1 {
		return 0
	}
	return page
}

func blankCandidates(parsed M) []int {
	warnings := stringsOf(parsed["warnings"])
	pages := map[int]bool{}
	for _, warning := range warnings {
		if page := blankWarningPage(warning); page > 0 && page <= num(parsed, "pages", 0) {
			pages[page] = true
		}
	}
	for _, page := range selectionPageNumbers(object(parsed["checkbox_review"])["pending_pages"]) {
		delete(pages, page)
	}
	for _, page := range selectionPages(parsed) {
		delete(pages, page)
	}
	for _, seg := range maps(parsed["segments"]) {
		meta := object(seg["locator_meta"])
		if candidateCount(meta) > 0 || len(maps(meta["checkboxes"])) > 0 {
			delete(pages, num(meta, "page", 0))
		}
		if strings.TrimSpace(str(seg, "text")) != "" {
			delete(pages, num(object(seg["locator_meta"]), "page", 0))
		}
	}
	result := make([]int, 0, len(pages))
	for page := range pages {
		result = append(result, page)
	}
	sort.Ints(result)
	return result
}

// Regenerate the effective warnings from the machine output on every edit.
// Old reports continue to reference their own immutable parse.
func applyBlankReviews(parsed M, reviews []M) []M {
	if original, ok := parsed["machine_warnings"]; ok {
		parsed["warnings"], parsed["status"] = original, parsed["machine_status"]
		delete(parsed, "machine_warnings")
		delete(parsed, "machine_status")
	}
	delete(parsed, "blank_page_reviews")
	if len(reviews) == 0 {
		return nil
	}
	candidates := blankCandidates(parsed)
	active := []M{}
	confirmed := map[int]bool{}
	for _, review := range reviews {
		page := num(review, "page", 0)
		if slices.Contains(candidates, page) {
			active = append(active, review)
			confirmed[page] = true
		}
	}
	if len(active) > 0 {
		parsed["machine_warnings"], parsed["machine_status"] = parsed["warnings"], parsed["status"]
		remaining := []string{}
		for _, warning := range stringsOf(parsed["warnings"]) {
			if !confirmed[blankWarningPage(warning)] {
				remaining = append(remaining, warning)
			}
		}
		parsed["warnings"], parsed["blank_page_reviews"] = remaining, active
		if len(remaining) == 0 && str(parsed, "status") == "parsed_with_warning" {
			parsed["status"] = "parsed"
		}
	}
	return active
}

func materialReviewDetail(file, parsed M) M {
	if !has([]string{"parsed", "parsed_with_warning"}, str(file, "parse_status")) {
		return file
	}
	file["blank_page_candidates"] = blankCandidates(parsed)
	return file
}

func (s *Server) reviewBlankPage(c *gin.Context) {
	o, input := s.workspaceID(c), read(c)
	page, err := strconv.Atoi(c.Param("page"))
	confirmed, valid := input["confirmed"].(bool)
	if err != nil || page < 1 || !valid {
		invalid("请指定有效的页码和复核结论")
	}
	version := required(input, "parse_version_id")
	var result M
	tx(s.db, o, func(d *gorm.DB) {
		e := entity(d, o, "material", c.Param("id"))
		b := unpack(e.Body)
		parsed := currentParse(d, e, version)
		reviews := maps(parsed["blank_page_reviews"])
		index := slices.IndexFunc(reviews, func(r M) bool { return num(r, "page", 0) == page })
		if confirmed && index < 0 {
			if !slices.Contains(blankCandidates(parsed), page) {
				invalid("仅可将待复核且没有已识读正文的扫描页确认为空白")
			}
			reviews = append(reviews, M{"page": page, "actor": actorSnapshot(who(c)), "confirmed_at": time.Now().UTC()})
		} else if !confirmed && index >= 0 {
			reviews = slices.Delete(reviews, index, index+1)
		} else {
			result = materialReviewDetail(materialView(e), parsed)
			return
		}
		b["blank_page_reviews"] = applyBlankReviews(parsed, reviews)
		action := "撤销空白确认"
		if confirmed {
			action = "确认为空白"
		}
		parsed["page_review_event"] = M{"page": page, "confirmed": confirmed, "actor": actorSnapshot(who(c)), "at": time.Now().UTC(), "previous_parse_id": version}
		p := Parse{ID: uid(), OwnerID: o, MaterialID: e.ID, Sha256: str(b, "sha256"), Body: pack(parsed)}
		check(d.Create(&p))
		b["parse_version_id"], b["warnings"], b["parse_status"] = p.ID, parsed["warnings"], parsed["status"]
		updateEntity(d, &e, b)
		s.logWorkspaceChange(d, who(c), "edit", "material", e.ID, fmt.Sprintf("%s · 第 %d 页%s", e.Name, page, action))
		result = materialReviewDetail(materialView(e), parsed)
	})
	ok(c, result)
}
