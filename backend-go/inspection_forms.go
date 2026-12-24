package main

import (
	"regexp"
	"strings"
)

// A named checklist is reusable as a layout, never as a service result.
// Examine every physical row of this particular file, including the footer.
// A score, an unresolved mark, a formula or a different type of register
// requires the existing semantic mapping. Never infer a form by its filename.
var serviceClock = regexp.MustCompile(`^(?:上午|下午|早上|晚上)?(?:[01]?[0-9]|2[0-3])(?:时|点|：|:)[0-5]?[0-9]分$`)
var datedServiceClock = regexp.MustCompile(`日(?:[01]?[0-9]|2[0-3])时[0-5]?[0-9]分`)
var formScoreValue = regexp.MustCompile(`(?:[0-9一二三四五六七八九十百零]+(?:[.][0-9]+)?(?:分(?:[^钟秒析类]|$)|点(?:[^钟]|$)|[/／][0-9]+)|(?:得分|实得|实获|打分|计分|评分|给分|扣分|加分|减分|分值|满分|分数|总分|合计|小计|权重|档位|考核|满档|平均分|分档|成绩|评级)|(?i:score|points?|weight|rating|grade))`)

// A time field may hold several full timestamps. Remove only explicit
// day + clock strings. A score on the same line must still go to mapping.
func serviceTimeValue(s string) bool {
	if !formScoreValue.MatchString(datedServiceClock.ReplaceAllString(s, "日")) {
		return true
	}
	if field := inspectionField.FindString(s); field != "" && strings.HasPrefix(s, field) {
		s = strings.TrimPrefix(s, field)
	}
	if day, rest := inspectionDateAt(s, nil); !day.at.IsZero() {
		return rest == "" || serviceClock.MatchString(rest)
	}
	return serviceClock.MatchString(s)
}

func (t *nativeTable) tryInspectionForm(report M) bool {
	if t.contract || t.issue != "" || len(t.symbols) != 0 || fileNeedsManualReview(t.file) || len(t.numberColumns()) > 0 {
		return false
	}
	var project, customer, overview, conclusion, staff, serviceType, serviceContent, serviceTime, evaluation bool
	questions := 0
	for _, r := range t.rows {
		src := r.src
		seq, pending := readingSelections(src)
		if pending {
			return false
		}
		text := strings.Join(strings.Fields(src.text), "")
		if alternativeScoreCalculation(text) {
			return false
		}
		timeField := false
		for _, c := range r.cells {
			if c.pending || c.percent || len(c.sums) > 0 {
				return false
			}
			value := strings.Map(plainNumber, strings.Join(strings.Fields(c.text), ""))
			label := strings.TrimRight(value, "：:")
			isTime := containsAny(label, "服务时间", "到场时间", "离场时间", "抵达现场时间", "离开现场时间")
			if formScoreValue.MatchString(value) && !((isTime || timeField) && serviceTimeValue(value)) {
				return false
			}
			timeField = isTime
			if role := scoreHeaderRole(label); role != "" && role != "item" && role != "group" {
				return false
			}
			customer = customer || strings.HasPrefix(label, "客户名称")
			staff = staff || strings.HasPrefix(label, "巡检人员")
			switch label {
			case "项目名称":
				project = true
			case "巡检概述":
				overview = true
			case "巡检结论":
				conclusion = true
			case "服务类型":
				serviceType = true
			case "服务内容", "服务内容描述":
				serviceContent = true
			case "服务时间", "服务时间记录":
				serviceTime = true
			}
		}
		if len(seq) == 2 && strings.Contains(text, "是否正常") {
			questions++
		}
		if len(seq) > 0 && strings.Contains(text, "巡检服务评价") {
			evaluation = true
		}
	}
	checklist := customer && project && overview && staff && conclusion && questions >= 2
	form := customer && serviceType && serviceContent && serviceTime && evaluation
	if checklist == form {
		return false
	}
	kind, why := "form", "逐行核对服务类型、内容、时间及巡检评价选项，属于非计分表单。"
	if checklist {
		kind, why = "checklist", "逐行识别巡检信息、状态选项和结论，属于非计分检查表。"
	}
	m, err := t.mapping(M{"kind": kind, "headers": []int{}, "reason": why})
	if err != nil {
		return false
	}
	t.recordMapping(report, m, nil)
	return true
}
