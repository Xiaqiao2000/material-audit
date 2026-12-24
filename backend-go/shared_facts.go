package main

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// A locator is relative to the exact original passage, not its segment,
// normalized spelling, reading quote or model summary. It is never a verdict.
type sourceFact struct {
	Kind       string
	Start, End int // zero-based, half-open rune offsets in passage.text
}

func factLegend() string {
	return "O义务 F频次时限 S对象范围 N否定例外 D日期时间 I编号 E执行交付 A异常 L处置闭环 Q数量 M金额 P计分 X勾形 B空框 U待辨 G图例。仅定位线索，按原文核对条件、否定和表列含义，空框不等于否，图例不是作答，未命中仍须通读。"
}

// Match once per kind per clause. Retaining the clause instead of a bare
// token keeps signs, negations, units and surrounding qualifications intact.
// All kinds and patterns are static. Text and metadata cannot add a category.
var sourceClues = [...]struct {
	kind    string
	pattern *regexp.Regexp
}{
	{"O", regexp.MustCompile(`第[一二三四五六七八九十百千〇零0-9]+条|义务|约定|履约|承诺|负责|必须|须|需要|需按|需在|需提供|应当|应于|应在|应按|应向|应提供|应每|乙方应|不得|禁止|有权|交付要求|服务要求`)},
	{"F", regexp.MustCompile(`频率|频次|周期|时限|期限|每[个一二三四五六七八九十百两0-9自然工作半 ]{0,8}[日天周月季年次]|按[日周月季年]|次[/／][日天周月季年]|[0-9一二三四五六七八九十两][个 　]*(?:工作日|自然日|天|小时|分钟)内`)},
	{"S", regexp.MustCompile(`范围|对象|服务内容|服务项目|交付物|甲方|乙方|适用|涉及|包括|包含|清单|设备|系统|集群|节点|站点|地点|区域|标的`)},
	{"N", regexp.MustCompile(`[无未不非勿禁]|没有|缺少|缺乏|尚待|另有|另行|例外|除外|除非|除[^。；\r\n]{0,48}外|豁免|免于|无需|仅限|但|否则|变更|延期|取消|作废`)},
	{"D", regexp.MustCompile(dates.String() + `|(?:19|20)[0-9]{2}(?:[0-9]{4}|[ 　]*年)|[0-9]{1,2}[ 　]*月[ 　]*[0-9]{1,2}日|[0-9]{1,2}(?:[:：][0-9]{2}|[时点][0-9]{1,2}分)|日期|时间|服务期`)},
	{"I", regexp.MustCompile(`(?i)编号|(?:报告|订单|凭证|合同|工单|单据|发票|记录|流水|申请|回执|项目|任务|设备|序列|事件)(?:单)?(?:号|ID)|\b(?:ID|No\.)[：: ]|\b[A-Z]{1,12}[-_/][A-Z0-9]*[0-9]`)},
	{"E", regexp.MustCompile(`实际|执行|实施|发生|到场|离场|巡检|维护|培训|会议|演练|验收|提交|交付|签收|签字|签署|交接|出具|完成|开展|举行|服务记录`)},
	{"A", regexp.MustCompile(`异常|问题|隐患|告警|故障|超时|缺陷|中断|宕机|失败|投诉|不合格|不符合|违约|漏报`)},
	{"L", regexp.MustCompile(`整改|闭环|关闭|解决|处置|处理|修复|恢复|复查|复测|跟踪|销项|结单|未结|结案`)},
	{"Q", regexp.MustCompile(visitCountClaim.String() + `|数量|总数|项数|计数|[0-9零〇一二三四五六七八九十百千两][ 　]*(?:人次|小时|分钟|工作日|[个项条份单台套件张本场批人天家页处组%])|^[+负-]?[0-9]+(?:\.[0-9]+)?$`)},
	{"M", regexp.MustCompile(`金额|价款|单价|总价|报价|费用|付款|支付|款项|人民币|[￥¥$]|[0-9零一二三四五六七八九十百千万亿壹贰叁肆伍陆柒捌玖拾佰仟萬][ 　]*[元圆]`)},
	{"P", regexp.MustCompile(`(?i)得分|评分|计分|分值|扣分|加分|减分|总分|满分|权重|档位|考核|等级|score|(?:^|[^0-9时点:： 　])[ 　]*(?:[0-9]+|[零一二三四五六七八九十百]+)[ 　]*分(?:$|[^钟秒析类])`)},
}

// Index the source inventory once. Duplicates and inconsistent glyphs do
// not get resolved by taking whichever entry happened to arrive last.
func factControls(p passage, size int) map[int]M {
	raw, supplied := object(p.seg["locator_meta"])["checkboxes"]
	_, bound := p.seg["_table_answers"].(tableAnswers)
	if !supplied && !bound {
		return nil
	}
	// An explicit inventory is authoritative, even if empty or malformed.
	// maps() skips non-object elements. A partially decoded list must never
	// make a raw glyph look verified.
	out := make(map[int]M)
	entries := tableAnswerBoxes(p)
	if items, ok := raw.([]any); !bound && ok && len(items) != len(entries) {
		return out
	}
	for _, box := range entries {
		absolute := num(box, "offset", -1)
		if absolute < 0 {
			return map[int]M{} // unplaced controls cannot be paired by list order
		}
		offset := absolute - p.start
		if offset < 0 || offset >= size {
			continue
		}
		if _, seen := out[offset]; seen {
			box = nil
		}
		out[offset] = box
	}
	return out
}

// Isolate only the definition, never the rest of its row. Do not split
// ordinary qualifiers, date lists or multi-rune controls on spaces, 、 or
// brackets. The captured group is the exact source glyph, without quotes.
var factDefinition = regexp.MustCompile(`[（(]?[ 　]*(?:(?:备注|注|说明|图例)[ 　]*[：:][ 　]*)?[“‘「『"']?(` +
	selectionMark.String() + `|[\p{So}\p{Sm}])[”’」』"']?[ 　]*(?:表示|代表|意为|指代|是指|=|＝|→)[ 　]*[\p{L}\p{N}]+[）)]?`)
var factLegendHeading = regexp.MustCompile(`^(?:巡检|执行|交付|服务|任务|验收|处理|完成)?(?:状态|类型|标记|图例|说明)$`)

// Keep exact mark spans, even for repeated glyphs and multi-rune controls.
// The reader's typed examples are authoritative only at the original
// position. A written definition is a legend cue, never a selected answer.
func factMarkKind(p passage, boxes map[int]M, pos int, glyph, clause string, single bool) string {
	a, bound := p.seg["_table_answers"].(tableAnswers)
	if expected, ok := a.examples[p.start+pos]; ok {
		if expected == glyph {
			return "G"
		}
		return "U"
	}
	state := scanState(glyph)
	if flag(object(p.seg["locator_meta"]), "checkbox_pending") || flag(tableContext(p), "symbol_pending") {
		return "U"
	}
	if box := boxes[pos]; bound || boxes != nil {
		if box == nil || str(box, "state") != state || (str(box, "source") == "text" || box["symbol"] != nil) && str(box, "symbol") != glyph {
			return "U"
		}
	}
	if !bound && single && (boxes == nil || legendTick(boxes[pos], glyph)) && legendClause(clause, glyph) != "" {
		return "G"
	}
	switch state {
	case "checked":
		return "X"
	case "unchecked":
		return "B"
	}
	return "U"
}

func extractSourceFacts(p passage) []sourceFact {
	text := []rune(p.text)
	boxes := factControls(p, len(text))
	var out []sourceFact
	ordinary := func(start, end int) {
		for start < end && unicode.IsSpace(text[start]) {
			start++
		}
		for start < end && unicode.IsSpace(text[end-1]) {
			end--
		}
		if start == end {
			return
		}
		raw := string(text[start:end])
		marks := selectionMark.FindAllStringIndex(raw, -1)
		key := strings.Map(plainNumber, raw) // matching only, never the returned text
		for _, clue := range sourceClues {
			if clue.pattern.MatchString(key) {
				out = append(out, sourceFact{clue.kind, start, end})
			}
		}
		at, previous := start, 0
		for _, span := range marks {
			at += utf8.RuneCountInString(raw[previous:span[0]])
			glyph := raw[span[0]:span[1]]
			stop := at + utf8.RuneCountInString(glyph)
			// Match the native parser's mathematical-root exception. Keep
			// explicitly located controls and bracketed ticks such as [√].
			_, listed := boxes[at]
			if listed || glyph != "√" || stop >= len(text) || !strings.ContainsRune("0123456789.(", text[stop]) {
				out = append(out, sourceFact{factMarkKind(p, boxes, at, glyph, raw, len(marks) == 1), at, stop})
			}
			at, previous = stop, span[1]
		}
	}
	add := func(start, end int) {
		raw := string(text[start:end])
		if !strings.ContainsAny(raw, "表代意指是=＝→") {
			ordinary(start, end)
			return
		}
		// Convert non-overlapping UTF-8 spans incrementally, including
		// rejected candidates, so a long symbol list remains linear.
		last, offset := 0, start
		for _, m := range factDefinition.FindAllStringSubmatchIndex(raw, -1) {
			from := offset + utf8.RuneCountInString(raw[last:m[0]])
			to := from + utf8.RuneCountInString(raw[m[0]:m[1]])
			last, offset = m[1], to
			bracket := text[from] == '（' || text[from] == '('
			if from > start && !bracket && !unicode.IsSpace(text[from]) && !strings.ContainsRune("、：:）)", text[from-1]) {
				continue
			}
			glyph := raw[m[2]:m[3]]
			phrase := raw[m[2]:m[1]]
			if len(glyph) == 1 || legendClause(phrase, glyph) == "" {
				continue
			}
			at := from + utf8.RuneCountInString(raw[m[0]:m[2]])
			if selectionMark.MatchString(glyph) && factMarkKind(p, boxes, at, glyph, phrase, true) != "G" {
				continue
			}
			if !bracket || !factLegendHeading.MatchString(strings.TrimSpace(string(text[start:from]))) {
				ordinary(start, from)
			}
			out = append(out, sourceFact{"G", at, at + utf8.RuneCountInString(glyph)})
			start = to
		}
		ordinary(start, end)
	}
	start := 0
	for i, r := range text {
		switch r {
		case ',', '，':
			if i > 0 && i+1 < len(text) && unicode.IsDigit(text[i-1]) && unicode.IsDigit(text[i+1]) {
				continue // e.g. ￥12,345.60
			}
		case '\n', '\r', '。', '！', '？', ';', '；', '|', '｜', '\t':
		default:
			continue
		}
		add(start, i)
		start = i + 1
	}
	add(start, len(text))
	return out
}
