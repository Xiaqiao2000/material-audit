package main

import (
	"regexp"
	"strings"
)

// Only explicit fields support a deterministic finding. Free-form or ambiguous
// descriptions continue through retrieval and the point-specific model review.
var excludedSystem = regexp.MustCompile(`(?:合同排除系统|明确排除系统|不在合同范围的系统)[：:]\s*([[:alnum:]_\-\p{Han}]+)`)
var deliveredSystem = regexp.MustCompile(`(?:本次服务对象|服务系统|实际巡检系统)[：:]\s*([[:alnum:]_\-\p{Han}]+)`)
var ticketID = regexp.MustCompile(`(?:工单编号|工单号)[：:]\s*([A-Za-z0-9_-]+)`)
var ticketStatus = regexp.MustCompile(`(?:工单状态|闭环状态)[：:]\s*(已关闭|未关闭|已闭环|未闭环)`)
var asOf = regexp.MustCompile(`(?:状态日期|统计截至|截至日期)[：:]\s*(20[0-9]{2}[-年/.][0-9]{1,2}[-月/.][0-9]{1,2}日?)`)
var requiredFilename = regexp.MustCompile(`(?:必交文件名|指定交付文件名)[：:]\s*([^，。；;|\r\n/\\]{1,160}\.[[:alnum:]]{1,8})(?:[，。；;|\s]|$)`)

func exactChecks(point M, set evidenceSet) M {
	switch str(point, "builtin") {
	case "scope":
		excluded := map[string]M{}
		for _, v := range set.passages {
			if v.contract {
				for _, match := range excludedSystem.FindAllStringSubmatch(v.text, -1) {
					ref, _ := citation(v, match[0])
					excluded[strings.ToLower(match[1])] = ref
				}
			}
		}
		for _, v := range set.passages {
			if v.contract {
				continue
			}
			for _, match := range deliveredSystem.FindAllStringSubmatch(v.text, -1) {
				if ref, ok := excluded[strings.ToLower(match[1])]; ok {
					delivery, _ := citation(v, match[0])
					return finding(point, "fail", "rule", "excluded_system", "交付材料列出的服务系统 "+match[1]+" 被合同明确排除。", "核对材料归属或补充有效的范围变更协议。", []M{ref, delivery})
				}
			}
		}
	case "contradiction":
		type obs struct {
			file   string
			closed bool
			ref    M
		}
		found := map[string]obs{}
		for _, v := range set.passages {
			if v.contract {
				continue
			}
			for _, line := range strings.Split(v.text, "\n") {
				ticket := ticketID.FindStringSubmatch(line)
				date := asOf.FindStringSubmatch(line)
				state := ticketStatus.FindStringSubmatch(line)
				if len(ticket) < 2 || len(date) < 2 || len(state) < 2 {
					continue
				}
				day := dateValue(date[1])
				if day.IsZero() {
					continue
				}
				key := ticket[1] + "/" + day.Format("2006-01-02")
				ref, _ := citation(v, line)
				item := obs{evidenceIdentity(v.file), strings.HasPrefix(state[1], "已"), ref}
				if prev, ok := found[key]; ok && prev.file != item.file && prev.closed != item.closed {
					return finding(point, "fail", "rule", "conflicting_ticket_status", "不同材料对同一工单 "+ticket[1]+" 在同一统计日期的闭环状态记载相反。", "核对工单原始状态流水并统一两份材料的统计口径。", []M{prev.ref, ref})
				}
				found[key] = item
			}
		}
	case "completeness":
		actual := map[string]bool{}
		for _, f := range set.files {
			actual[strings.ToLower(str(f, "name"))] = true
		}
		for _, v := range set.passages {
			if v.contract {
				for _, match := range requiredFilename.FindAllStringSubmatch(v.text, -1) {
					name := strings.TrimSpace(match[1])
					if !actual[strings.ToLower(name)] {
						ref, _ := citation(v, match[0])
						return finding(point, "missing", "rule", "required_filename_missing", "本次材料清单中缺少合同明示文件名 "+name+"。", "补交该文件或提供双方认可的替代交付依据。", []M{ref})
					}
				}
			}
		}
	}
	return nil
}
