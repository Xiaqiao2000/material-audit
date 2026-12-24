package main

import (
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"
)

// A checklist is evidence of what it says was delivered, never the content
// of an attached document. Keep both kinds of evidence separate.
type deliveryInventory struct {
	results    map[string][]inspectionResult
	coreChecks []M
}

type deliveryEntry struct {
	role, name, number, quantity, version, status string
	refs                                          []M
}

type deliveryScan struct {
	core      [5][]M
	entries   []deliveryEntry
	possible  map[string]bool
	guarantee map[string]M
	periods   map[string]deliveryPeriod
	qualified map[string]bool
	uncertain bool
}

type deliveryPeriod struct {
	inspectionSpan
	ambiguous bool
}

// A declaration such as 本期 is relative to its own document. Compare two
// files only with explicit identical period boundaries on both sides.
func deliveryPeriodFor(lines []passage) deliveryPeriod {
	var p deliveryPeriod
	for _, line := range lines {
		text := strings.TrimSpace(line.text)
		for _, m := range inspectionRange.FindAllStringSubmatchIndex(text, -1) {
			field := text[m[2]:m[3]]
			if !strings.HasPrefix(field, "验收") && !strings.HasPrefix(field, "服务") && !strings.HasPrefix(field, "统计") {
				continue
			}
			from, tail := inspectionDateAt(text[m[1]:], nil)
			sep := inspectionTo.FindString(tail)
			to, rest := inspectionDateAt(tail[len(sep):], nil)
			if m[0] != 0 || readingTableID(line) != "" || num(object(line.seg["locator_meta"]), "row", 0) > 0 ||
				from.at.IsZero() || from.clock || sep == "" || to.at.IsZero() || to.clock || from.at.After(to.at) ||
				strings.TrimSpace(strings.TrimSuffix(rest, "。")) != "" ||
				p.ref != nil && (p.from != from.at || p.to != to.at) {
				return deliveryPeriod{ambiguous: true}
			}
			ref, _ := citation(line, text)
			p.inspectionSpan = inspectionSpan{from.at, to.at, ref}
		}
	}
	return p
}

func (s *deliveryScan) samePeriod(left, right deliveryEntry) ([]M, bool) {
	a, b := str(left.refs[0], "snapshot_file_id"), str(right.refs[0], "snapshot_file_id")
	x, y := s.periods[a], s.periods[b]
	if x.ambiguous || y.ambiguous {
		return nil, false
	}
	if a == b {
		return nil, true
	}
	if x.ref == nil || y.ref == nil || x.from != y.from || x.to != y.to {
		return nil, false
	}
	return []M{x.ref, y.ref}, true
}

// These are existence checks only. Even an exact heading must have two
// populated, document-specific fields in the same section. A reference, an
// empty template or a filename cannot supply either field.
var coreDeliveries = [...]struct {
	name                 string
	title, first, second *regexp.Regexp
}{
	{"验收申请", regexp.MustCompile(`^验收申请(?:书|表|单)?$`), regexp.MustCompile(`^(?:申请单位|申请方|申请人|申请项目)[：:].+`), regexp.MustCompile(`^(?:申请日期|验收申请日期|申请验收期间|验收期间)[：:]20[0-9]{2}[-./年][0-9]`)},
	{"半年服务总结", regexp.MustCompile(`^(?:20[0-9]{2}年)?[上下]?半年(?:度)?(?:维护|维保|运维)?服务(?:工作)?总结(?:报告)?$`), regexp.MustCompile(`^(?:服务期间|统计期间|服务周期|验收期间)[：:]20[0-9]{2}[-./年][0-9]`), regexp.MustCompile(`^(?:巡检|服务|培训|工单|现场保障)(?:次数|数量|总数|合计|共计)?[：:](?:共|合计)?[0-9]+(?:次|场|单|项|件)$`)},
	{"服务商评分表", regexp.MustCompile(`^(?:服务商|服务供应商)(?:服务质量|服务|履约)?(?:考核)?评分表$`), regexp.MustCompile(`^(?:服务商|服务商名称|被考核单位|被评单位|评分项目|考核项目)[：:].+`), regexp.MustCompile(`^(?:实际得分|实得分|总得分|合计得分|最终得分|考核得分)[：:][0-9]+(?:\.[0-9]+)?分?$`)},
	{"验收报告", regexp.MustCompile(`^(?:服务|维护服务|维保服务)?验收报告(?:书)?$`), regexp.MustCompile(`^(?:验收内容|验收项目|验收对象|验收范围)[：:].+`), regexp.MustCompile(`^(?:验收结论|验收结果|验收意见)[：:].+`)},
	{"会议纪要", regexp.MustCompile(`^(?:项目)?(?:验收|服务|维保|工作|服务验收)?会议纪要$`), regexp.MustCompile(`^(?:会议日期|会议时间|开会时间)[：:]20[0-9]{2}[-./年][0-9]`), regexp.MustCompile(`^(?:会议议题|会议决议|会议内容|会议结论|决议事项)[：:].+`)},
}

var (
	deliveryTitlePrefix = regexp.MustCompile(`^(?:(?:附件|附录|第)[一二三四五六七八九十0-9A-Z]+(?:章|节)?[、.：:]?|[一二三四五六七八九十0-9]+[、.])`)
	deliveryBoundary    = regexp.MustCompile(`^(?:附录|附件|第[一二三四五六七八九十0-9]+[章节]|[一二三四五六七八九十0-9]+[、.])`)
	deliveryRegister    = regexp.MustCompile(`^(?:本期|本次|本半年度)(半年(?:度)?(?:服务)?总结(?:报告)?交付明细|服务清单|用户确认单附件|实交目录|实际交付目录|交付物清单|交付清单|应交材料|应交交付物)(?:[：:](.*))?$`)
	deliveryAttachment  = regexp.MustCompile(`^(?:本期|本次|本半年度)(?:承诺(?:随文)?(?:交付|提交)|须(?:随文)?(?:交付|提交)|随文提交|随附)(?:的)?附件([一二三四五六七八九十0-9A-Z]+)?[：:](.+)$`)
	deliveryState       = regexp.MustCompile(`^([^，,；;：:|]{1,96})(?:[：:]|[，,](?:交付状态|状态)[：:]?)(未交付|未提交|未提供|未附|缺失|已交付|已提交|已提供|未更新)$`)
	deliveryService     = regexp.MustCompile(`^(?:本次|本期|本半年度)(?:已|实际)(?:开展|实施|完成)(?:现场|专项)?保障(?:[1-9][0-9]*次)?$`)
	deliveryNegative    = regexp.MustCompile(`^(未提交|未提供|未交付|未更新)([^，,；;：:|]{1,96})$`)
	deliveryCurrent     = regexp.MustCompile(`^(?:本次|本期|本半年度)`)
	deliveryCount       = regexp.MustCompile(`^[0-9]+(?:份|套|册|件|个)?$`)
	deliveryRevision    = regexp.MustCompile(`^[Vv]?[0-9]+(?:\.[0-9]+)*$`)
)

func deliveryTitle(raw string) string {
	return strings.Trim(strings.TrimSpace(inspectionTitle(strings.Trim(strings.TrimSpace(raw), "《》"))), "《》")
}

func coreDeliveryIndex(title string) int {
	for i, spec := range coreDeliveries {
		if spec.title.MatchString(title) {
			return i
		}
	}
	return -1
}

func (s *deliveryScan) remember(title string) {
	title = deliveryTitle(title)
	s.possible[strings.ToLower(title)] = true
	if i := coreDeliveryIndex(title); i >= 0 {
		s.possible[coreDeliveries[i].name] = true
	}
}

// A bare period or the date printed on a manual is not a delivery receipt.
// A guarantee obligation is conditional on a recorded service occurrence.
func deliveryPoint(name string) string {
	if coreDeliveryIndex(name) >= 0 {
		return "R-A01"
	}
	switch name {
	case "培训记录", "培训签到表", "培训教材", "培训评价", "培训评价表", "现场保障记录", "现场保障评价", "现场保障评价表", "现场保障成果", "保障记录", "保障评价表", "保障产出":
		return "R-A03"
	case "运维手册", "安装手册", "排障手册", "故障排查手册", "应急文档", "应急预案", "应急手册":
		return "R-A04"
	}
	return ""
}

func deliveryStatus(v string) string {
	switch v {
	case "已交付", "已提交", "已提供":
		return "present"
	case "未交付", "未提交", "未提供", "未附", "缺失":
		return "missing"
	}
	return ""
}

func (s *deliveryScan) readEntry(role, number, text string, ref M) {
	item := deliveryEntry{role: role, number: number, refs: []M{ref}}
	if m := deliveryNegative.FindStringSubmatch(text); m != nil && role == "" {
		text = m[2] + "：" + m[1]
	}
	if m := deliveryState.FindStringSubmatch(text); m != nil {
		item.name, item.status = m[1], deliveryStatus(m[2])
		if m[2] == "未更新" && deliveryPoint(m[1]) == "R-A04" && strings.HasPrefix(str(ref, "quote"), "本半年度") {
			item.status = "outdated"
		}
	} else {
		parts := strings.FieldsFunc(text, func(r rune) bool { return strings.ContainsRune("，,；;|", r) })
		if len(parts) == 0 || role == "" {
			return
		}
		item.name = strings.TrimSpace(parts[0])
		for _, part := range parts[1:] {
			k, v, ok := strings.Cut(strings.ReplaceAll(strings.TrimSpace(part), "：", ":"), ":")
			if !ok {
				return
			}
			switch k {
			case "实交数量", "数量":
				if item.quantity != "" || !deliveryCount.MatchString(v) {
					return
				}
				item.quantity = v
			case "交付版本", "版本", "版本号":
				if item.version != "" || !deliveryRevision.MatchString(v) {
					return
				}
				item.version = v
			case "交付状态", "状态":
				if item.status != "" || deliveryStatus(v) == "" {
					return
				}
				item.status = deliveryStatus(v)
			default:
				return
			}
		}
	}
	item.name = strings.Trim(strings.TrimSpace(item.name), "《》")
	if role == "" && deliveryPoint(deliveryTitle(item.name)) == "" {
		return
	}
	s.addEntry(item)
}

func (s *deliveryScan) addEntry(e deliveryEntry) {
	if e.name == "" || strings.ContainsAny(e.name, "。；;，,：:|\r\n") || containsAny(e.name, "示例", "参考", "按需", "可选", "如需", "不适用", "无需", "暂缓", "取消", "上期", "往期", "草稿", "模板", "免交") {
		return
	}
	if e.status == "present" {
		s.remember(e.name)
	}
	s.entries = append(s.entries, e)
}

func (s *deliveryScan) scanFile(lines []passage) {
	kind, span := -1, 0
	var scoreTable string
	var title, first, second M
	for _, line := range lines {
		if readingTableID(line) != "" || num(object(line.seg["locator_meta"]), "row", 0) > 0 {
			// The score reviewer publishes scores only for physically verified
			// rows. Reuse that mapping, retaining the original header and row,
			// without interpreting an empty form or a column limit as a score.
			ctx := tableContext(line)
			if kind >= 0 && coreDeliveries[kind].name == "服务商评分表" && str(ctx, "kind") == "score" && str(ctx, "id") != "" && (scoreTable == "" || scoreTable == str(ctx, "id")) && line.text == str(line.seg, "text") {
				if scoreTable == "" {
					first = nil
				}
				scoreTable = str(ctx, "id")
				if flag(line.seg, "_table_header") {
					first, _ = citation(line, line.text)
				} else if first != nil && len(maps(ctx["scores"])) > 0 {
					second, _ = citation(line, line.text)
					if second != nil {
						if s.core[kind] != nil {
							s.uncertain = true
						}
						s.core[kind] = []M{title, first, second}
					}
					kind = -1
				}
				continue
			}
			kind = -1
			continue // grid semantics require validated physical columns
		}
		if scoreTable != "" {
			kind = -1
			scoreTable = ""
		}
		raw := strings.TrimSpace(line.text)
		if utf8.RuneCountInString(raw) > 240 || selectionMark.MatchString(raw) {
			kind = -1
			continue
		}
		text := strings.TrimSuffix(raw, "。")
		ref, ok := citation(line, raw)
		if !ok {
			continue
		}
		if deliveryService.MatchString(text) {
			s.guarantee[str(line.file, "id")] = ref
		}
		if m := deliveryRegister.FindStringSubmatch(text); m != nil {
			kind = -1
			s.readEntry(m[1], "", m[2], ref)
			continue
		}
		if m := deliveryAttachment.FindStringSubmatch(text); m != nil {
			kind = -1
			s.readEntry("附件", m[1], m[2], ref)
			continue
		}
		if prefix := deliveryCurrent.FindString(text); prefix != "" {
			s.readEntry("", "", text[len(prefix):], ref)
		}
		clean := tableSpacing.Replace(text)
		name := strings.Trim(deliveryTitlePrefix.ReplaceAllString(clean, ""), "《》")
		if i := coreDeliveryIndex(name); i >= 0 {
			s.remember(name)
			if s.core[i] != nil {
				s.uncertain = true
			}
			kind, span, title, first, second = i, 0, ref, nil, nil
			continue
		}
		if utf8.RuneCountInString(name) < 100 && !strings.ContainsAny(name, "，,。；;：:|") {
			s.remember(name)
		}
		span++
		if kind < 0 || span > 20 || deliveryBoundary.MatchString(clean) || containsAny(clean, "示例", "样表", "模板", "上期", "待填写", "未填写", "另附", "见附件") {
			kind = -1
			continue
		}
		_, value, ok := strings.Cut(strings.ReplaceAll(clean, "：", ":"), ":")
		if !ok || utf8.RuneCountInString(value) < 2 || strings.Trim(value, "_-—/…×Xx.□") == "" || containsAny(value, "待定", "待补", "待签", "待确认", "不适用", "未提交", "未提供", "未交付", "详见", "参见", "参考", "待填", "填入", "见下") {
			continue
		}
		if coreDeliveries[kind].first.MatchString(clean) {
			first = ref
		}
		if coreDeliveries[kind].second.MatchString(clean) {
			second = ref
		}
		if first != nil && second != nil {
			if s.core[kind] != nil {
				s.uncertain = true
			}
			s.core[kind] = []M{title, first, second}
			kind = -1
		}
	}
}

// Use the physical anchor of every named column. A sparse, merged or
// unrecognised row cannot silently borrow a neighbouring quantity or status.
func (s *deliveryScan) scanRegister(t *nativeTable, role string, heading M) {
	var cols map[string]int
	var header M
	for _, row := range t.rows {
		line := strings.TrimSpace(row.src.text)
		if len(row.cells) == 1 {
			if m := deliveryRegister.FindStringSubmatch(line); m != nil && m[2] == "" {
				role, heading = m[1], t.reference(row.cells[0])
				cols = nil
				continue
			}
		}
		if role == "" || heading == nil || utf8.RuneCountInString(line) > 240 || selectionMark.MatchString(line) {
			continue
		}
		if cols == nil {
			columns := map[string]int{}
			ambiguous := false
			for _, c := range row.cells {
				key := ""
				switch tableSpacing.Replace(c.text) {
				case "交付物名称", "材料名称", "文件名称", "附件名称", "文档名称":
					key = "name"
				case "实交数量", "交付数量", "数量":
					key = "quantity"
				case "版本号", "版本", "交付版本":
					key = "version"
				case "提交状态", "交付状态":
					key = "status"
				case "备注", "说明", "交付说明":
					key = "note"
				case "序号":
					continue
				default:
					ambiguous = true
				}
				if columns[key] != 0 || c.pending || c.col != c.lastCol || c.row != c.lastRow {
					ambiguous = true
				}
				columns[key] = c.col
			}
			if !ambiguous && columns["name"] != 0 && columns["status"] != 0 {
				cols = columns
				header, _ = citation(row.src, line)
			}
			continue
		}
		field := func(key string) string {
			c := t.anchor(row.n, cols[key])
			if c == nil || c.pending || c.col != c.lastCol || c.row != c.lastRow {
				return ""
			}
			return strings.TrimSpace(c.text)
		}
		name, status := field("name"), deliveryStatus(field("status"))
		// An inherited or pending remark can qualify a seemingly definitive
		// status. Do not infer an obligation by ignoring that cell.
		if note := row.at(cols["note"]); note != nil && (note.pending || strings.TrimSpace(note.text) != "") {
			s.qualified[deliveryTitle(name)] = true
			continue
		}
		if name == "" || status == "" || header == nil {
			continue
		}
		v, q := field("version"), field("quantity")
		if v != "" && !deliveryRevision.MatchString(v) || q != "" && !deliveryCount.MatchString(q) {
			continue
		}
		ref, ok := citation(row.src, line)
		if ok {
			s.addEntry(deliveryEntry{role: role, name: strings.Trim(name, "《》"), quantity: q, version: v, status: status, refs: []M{heading, header, ref}})
		}
	}
}

func inspectDeliveries(set evidenceSet) *deliveryInventory {
	d := &deliveryInventory{results: map[string][]inspectionResult{}}
	s := deliveryScan{possible: map[string]bool{}, guarantee: map[string]M{}, periods: map[string]deliveryPeriod{}, qualified: map[string]bool{}}
	for _, f := range set.reviewFacts {
		if f.summary == "" {
			return d
		}
	}
	files := map[string][]passage{}
	var order []string
	type register struct {
		role string
		ref  M
	}
	heads := map[[2]string]register{}
	for _, p := range set.passages {
		if p.contract || p.start != 0 {
			continue
		}
		if original := str(p.seg, "text"); original != "" {
			p.text = original
		}
		if strings.TrimSpace(p.text) == "" {
			continue
		}
		id := str(p.file, "id")
		if id == "" || str(p.seg, "id") == "" || fileNeedsManualReview(p.file) || flag(object(p.seg["locator_meta"]), "checkbox_pending") || strings.Contains(p.text, unknownSelection) {
			return d
		}
		if containsAny(str(p.file, "name"), "示例", "模板", "样表") || containsAny(p.text, "填写示例", "以下为示例", "以下为模板", "仅供参考", "上期材料如下", "以下为样表") {
			return d
		}
		if len(files[id]) == 0 {
			order = append(order, id)
			s.remember(str(p.file, "name"))
		}
		if table := readingTableID(p); table != "" && len(files[id]) > 0 {
			previous := files[id][len(files[id])-1]
			if readingTableID(previous) == "" {
				line := strings.TrimSpace(previous.text)
				if m := deliveryRegister.FindStringSubmatch(line); m != nil && m[2] == "" {
					ref, _ := citation(previous, line)
					heads[[2]string{id, table}] = register{m[1], ref}
				}
			}
		}
		files[id] = append(files[id], inspectionLines(p)...)
	}
	archives := snapshotArchives(set.files)
	for _, f := range set.files {
		if archiveContainer(f, archives) {
			continue
		}
		if fileNeedsManualReview(f) || len(files[str(f, "id")]) == 0 {
			return d
		}
		s.remember(str(f, "name"))
	}
	for _, id := range order {
		s.periods[id] = deliveryPeriodFor(files[id])
		s.scanFile(files[id])
	}
	for _, t := range nativeTables(set) {
		if t.contract {
			continue
		}
		if t.issue != "" {
			return d
		}
		head := heads[[2]string{str(t.file, "id"), t.id}]
		s.scanRegister(t, head.role, head.ref)
	}
	d.evaluate(&s)
	// A confirmed noncompliance takes precedence over a missing item, but
	// neither may erase the other. Resolve ties independently of input order.
	priority := map[string]int{"fail": 0, "missing": 1, "pass": 2}
	for _, rows := range d.results {
		sort.SliceStable(rows, func(i, j int) bool {
			a, b := rows[i], rows[j]
			if a.verdict != b.verdict {
				return priority[a.verdict] < priority[b.verdict]
			}
			if a.reason != b.reason {
				return a.reason < b.reason
			}
			return str(a.refs[0], "snapshot_file_id") < str(b.refs[0], "snapshot_file_id")
		})
	}
	return d
}

func (d *deliveryInventory) record(code, verdict, diagnostic, reason, suggestion string, refs []M) {
	if len(refs) == 0 {
		return
	}
	d.results[code] = append(d.results[code], inspectionResult{verdict, diagnostic, reason, suggestion, refs})
}

func (d *deliveryInventory) evaluate(s *deliveryScan) {
	// Lists can disagree without proving which file is at fault. Require
	// the same declared item and comparable fields, in two different lists.
	lists := map[[2]string][]deliveryEntry{}
	promised := map[[2]string]deliveryEntry{}
	counts := map[[3]string]int{}
	scope := func(e deliveryEntry) string {
		return deliveryCurrent.FindString(strings.TrimSpace(str(e.refs[0], "quote")))
	}
	for _, e := range s.entries {
		counts[[3]string{scope(e), e.role, e.name}]++
	}
	for _, e := range s.entries {
		if s.qualified[deliveryTitle(e.name)] {
			continue
		}
		key := [2]string{scope(e), e.name}
		// Repeated names may refer to different events, versions or copies.
		// Leave one-to-many matches for the full review.
		if counts[[3]string{key[0], e.role, e.name}] != 1 {
			continue
		}
		if e.role == "附件" {
			promised[key] = e
			continue
		}
		if e.role == "" || e.status == "" {
			continue
		}
		for _, other := range lists[key] {
			if e.role == other.role {
				continue
			}
			diff := ""
			switch {
			case e.status != other.status:
				diff = "交付状态"
			case e.status != "present":
				continue
			case e.quantity != "" && other.quantity != "" && strings.TrimLeft(e.quantity, "0123456789") == strings.TrimLeft(other.quantity, "0123456789") && strings.TrimLeft(e.quantity, "0") != strings.TrimLeft(other.quantity, "0"):
				diff = "交付数量"
			case e.version != "" && other.version != "" && strings.TrimLeft(e.version, "Vv") != strings.TrimLeft(other.version, "Vv"):
				diff = "版本号"
			}
			if diff != "" {
				periods, ok := s.samePeriod(other, e)
				if !ok {
					continue
				}
				reason := "本期" + other.role + "与" + e.role + "对《" + e.name + "》的" + diff + "记载不一致。"
				d.record("R-D04", "fail", "delivery_register_conflict", reason, "请按本期签收记录核实并统一两份清单。", append(append(periods, other.refs...), e.refs...))
				break
			}
		}
		lists[key] = append(lists[key], e)
	}
	for _, e := range s.entries {
		if e.status != "missing" && e.status != "outdated" {
			continue
		}
		name := deliveryTitle(e.name)
		if s.qualified[name] || s.periods[str(e.refs[0], "snapshot_file_id")].ambiguous {
			continue
		}
		code := deliveryPoint(name)
		if i := coreDeliveryIndex(name); i >= 0 {
			s.uncertain = true
			name = coreDeliveries[i].name
		}
		if s.possible[strings.ToLower(name)] {
			continue
		}
		refs := e.refs
		if strings.Contains(name, "保障") {
			occurrence := s.guarantee[str(refs[0], "snapshot_file_id")]
			if occurrence == nil || deliveryCurrent.FindString(str(occurrence, "quote")) != scope(e) {
				continue
			}
			refs = append([]M{occurrence}, refs...)
		}
		if e.status == "outdated" {
			d.record("R-A04", "fail", "delivery_manual_update", "本半年度材料明确记载《"+e.name+"》未更新。", "请核对本半年度更新记录及实际交付凭证。", refs)
			continue
		}
		reason := "本期交付材料明确列明《" + e.name + "》尚未提交。"
		suggest := "请核实本期实交记录，补充原件或对应合订章节。"
		if code != "" {
			d.record(code, "missing", "delivery_declared_missing", reason, suggest, refs)
		}
		if e.role != "" {
			d.record("completeness", "missing", "delivery_declared_missing", reason, suggest, refs)
		}
		if promise, ok := promised[[2]string{scope(e), e.name}]; ok {
			periods, ok := s.samePeriod(promise, e)
			if !ok {
				continue
			}
			if promise.number != "" {
				reason = "本期承诺的附件" + promise.number + "《" + e.name + "》明确标为未提交。"
			}
			if e.role != "附件" {
				refs = append(append(periods, promise.refs...), refs...)
			}
			d.record("R-A06", "missing", "delivery_attachment_missing", reason, suggest, refs)
		}
	}
	if s.uncertain {
		return
	}
	var refs []M
	var checks []M
	byFile := map[string]int{}
	for i, found := range s.core {
		if found == nil {
			return
		}
		refs = append(refs, found...)
		id := str(found[0], "snapshot_file_id")
		if n, ok := byFile[id]; ok {
			checks[n]["reason"] = str(checks[n], "reason") + "、" + coreDeliveries[i].name
		} else {
			byFile[id] = len(checks)
			checks = append(checks, M{"file_id": id, "verdict": "pass", "reason": "已核到实填正文，包括" + coreDeliveries[i].name})
		}
	}
	d.record("R-A01", "pass", "delivery_core_documents", "验收申请、半年服务总结、服务商评分表、验收报告和会议纪要均有实填正文。", "", refs)
	d.coreChecks = checks
}

func (d *deliveryInventory) fileChecks(code string) []M {
	if d == nil {
		return nil
	}
	var checks []M
	if code == "R-A01" && len(d.coreChecks) > 0 {
		for _, check := range d.coreChecks {
			checks = append(checks, merge(M{}, check))
		}
		return checks
	}
	reasons := map[string][]string{}
	for _, row := range d.results[code] {
		// A cross-list conflict alone cannot assign blame to either file.
		if row.verdict != "missing" && row.code != "delivery_manual_update" {
			continue
		}
		id := str(row.refs[len(row.refs)-1], "snapshot_file_id")
		if id == "" {
			continue
		}
		if len(reasons[id]) == 0 {
			checks = append(checks, M{"file_id": id, "verdict": row.verdict})
		}
		reasons[id] = append(reasons[id], row.reason)
	}
	for _, check := range checks {
		check["reason"] = strings.Join(unique(reasons[str(check, "file_id")]), "")
	}
	return checks
}

func (d *deliveryInventory) finding(code string, point M) M {
	if d == nil || flag(point, "requires_contract_basis") {
		return nil
	}
	rows := d.results[code]
	if len(rows) == 0 {
		return nil
	}
	r := rows[0]
	var rawRefs []M
	var detail, actions []string
	for _, row := range rows {
		if row.reason != r.reason {
			detail = append(detail, row.reason)
		}
		if row.suggestion != "" && row.suggestion != r.suggestion {
			actions = append(actions, row.suggestion)
		}
		rawRefs = append(rawRefs, row.refs...)
	}
	deduped, _ := indexCitations(nil, rawRefs)
	refs := make([]M, len(deduped))
	for i, ref := range deduped {
		refs[i] = merge(M{}, ref)
	}
	out := finding(point, r.verdict, "rule", r.code, r.reason, r.suggestion, refs)
	if len(detail) > 0 {
		out["reason_detail"] = strings.Join(unique(detail), "\n")
	}
	if len(actions) > 0 {
		out["suggestion_detail"] = strings.Join(unique(actions), "\n")
	}
	if checks := d.fileChecks(code); len(checks) > 0 {
		out["file_checks"] = checks
	}
	return out
}
