package main

import (
	"fmt"
	"strings"
)

// In storage one byte per original slice keeps the point × slice matrix small.
// Neither the classification nor the summary may substitute for an original citation.
var checkClasses = [...]string{"support", "conflict", "uncertain", "unrelated"}

const checkCodes = "SCUN"

func checkedClasses(result M, count int) ([]byte, error) {
	groups := object(result["segment_checks"])
	if groups == nil {
		return nil, invalidResult("validation_failed", "checks_missing", "未返回逐段判定", "")
	}
	if len(groups) != len(checkClasses) {
		return nil, invalidResult("validation_failed", "checks_categories_invalid", "逐段判定的分类不完整或存在未知分类", "")
	}
	out := make([]byte, count)
	for k, key := range checkClasses {
		items, ok := groups[key].([]any)
		if !ok {
			return nil, invalidResult("validation_failed", "checks_groups_invalid", "逐段判定应包含四组切片编号", "")
		}
		for _, raw := range items {
			n, ok := raw.(float64)
			if !ok || n < 1 || n > float64(count) || n != float64(int(n)) {
				return nil, invalidResult("validation_failed", "checks_index_invalid", "逐段判定含无效切片编号", "")
			}
			i := int(n) - 1
			if out[i] != 0 {
				return nil, invalidResult("duplicate", "checks_duplicate", "同一切片被重复判定", fmt.Sprintf("切片 %d 重复判定", i+1))
			}
			out[i] = checkCodes[k]
		}
	}
	for i, v := range out {
		if v == 0 {
			return nil, invalidResult("validation_failed", "checks_incomplete", "部分切片缺少判定", fmt.Sprintf("切片 %d 缺少判定", i+1))
		}
	}
	return out, nil
}

// Shared context may be assessed in several windows. A difference is
// displayed as uncertainty rather than arbitrarily keeping the last answer.
func mergeClasses(dst []byte, facts []reviewFact, checks []byte) {
	for i, f := range facts {
		old := dst[f.offset]
		if old != 0 && old != checks[i] {
			dst[f.offset] = 'U'
		} else {
			dst[f.offset] = checks[i]
		}
	}
}

type pointColumn struct {
	point     M
	local     bool
	marks     string
	screening bool
	receipts  M
}
type checkColumns []pointColumn

// A partial rerun replaces only selected rows. While running, suppress the
// previous outcome of these rows until this attempt has fully verified them.
func snapshotPointChecks(report M) checkColumns {
	base := object(report["retry_base"])
	points := maps(report["points"])
	results := map[string]M{}
	if base != nil {
		for _, r := range maps(base["results"]) {
			results[str(r, "point_id")] = r
		}
		for _, p := range points {
			delete(results, str(p, "id"))
		}
		points = maps(base["points"])
	}
	for _, r := range maps(report["results"]) {
		results[str(r, "point_id")] = r
	}
	units := num(object(object(report["coverage"])["rule_review"]), "total_units", 0)
	columns := make(checkColumns, 0, len(points))
	for _, p := range points {
		r := results[str(p, "id")]
		column := pointColumn{point: p, screening: flag(report, "fast_full_text")}
		if usesPointSynthesis(report) {
			column.receipts = strictReceipts(report, str(p, "id"))
			columns = append(columns, column)
			continue
		}
		if verdict := str(r, "verdict"); verdict != "" && verdict != "incomplete" {
			if str(r, "method") == "rule" {
				column.local = true
			} else if marks := str(r, "unit_checks"); units > 0 && len(marks) == units && strings.Trim(marks, checkCodes) == "" {
				column.marks = marks
			}
		}
		columns = append(columns, column)
	}
	return columns
}

func (cols checkColumns) at(unit int) []M {
	out := make([]M, 0, len(cols))
	for _, c := range cols {
		status := "pending"
		if c.local {
			status = "local"
		} else if unit >= 0 && unit < len(c.marks) {
			status = checkClasses[strings.IndexByte(checkCodes, c.marks[unit])]
		}
		item := M{"point_id": c.point["id"], "code": str(c.point, "code"), "title": str(c.point, "title"), "status": status}
		if c.screening {
			item["screening"] = true
		}
		for _, v := range c.receipts {
			r := object(v)
			n := unit - num(r, "first", -1)
			marks := str(r, "marks")
			sourceIndex := n
			if ends := groupEnds(r); len(ends) > 0 && n >= 0 {
				n = 0
				for n < len(ends) && sourceIndex >= ends[n] {
					n++
				}
				if n < len(ends) {
					item["review_unit"] = "group"
					item["group"] = num(r, "first_group", 0) + n + 1
				}
			}
			if n < 0 || n >= len(marks) {
				continue
			}
			if str(r, "check_method") == "local" {
				item["status"] = "local"
				if marks[n] == 'N' {
					item["status"] = "unrelated"
				}
				merge(item, pick(r, "batch", "batch_id", "reason", "check_method"))
			} else if i := strings.IndexByte(checkCodes, marks[n]); i >= 0 {
				item["status"] = checkClasses[i]
				merge(item, pick(r, "batch", "batch_id", "reason"))
				item["cited"] = false
				for _, ref := range maps(r["citations"]) {
					if num(ref, "index", 0) == sourceIndex+1 {
						item["cited"] = true
						if k := str(ref, "class"); str(item, "review_unit") == "group" && len(k) == 1 {
							if j := strings.IndexByte(checkCodes, k[0]); j >= 0 && k != "N" {
								item["citation_class"] = checkClasses[j]
							}
						}
						break
					}
				}
			}
			break
		}
		out = append(out, item)
	}
	return out
}

func updateRuleReview(report M, finished bool) string {
	info := object(object(report["coverage"])["rule_review"])
	if info == nil {
		return "legacy"
	}
	if usesPointSynthesis(report) {
		return updateStrictReview(report, info, finished)
	}
	cols := snapshotPointChecks(report)
	done, local := 0, 0
	for _, c := range cols {
		if c.local {
			local++
		} else if c.marks != "" {
			done++
		}
	}
	state := "running"
	if finished {
		state = "incomplete"
		if done+local == len(cols) && len(cols) > 0 && num(info, "total_units", 0) > 0 {
			state = "complete"
		}
	}
	info["total_points"], info["completed_points"], info["local_points"], info["state"] = len(cols), done, local, state
	return state
}
