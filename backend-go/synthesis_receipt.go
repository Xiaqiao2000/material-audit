package main

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

const slotPrompt = sectionInstruction + `核对对象、期间、次数、明细和汇总差异、异常与闭环。合同仅界定要求。scope_only 只说明范围。跨段要对照的记录、反例和疑点须交给最终综合。只返回 JSON {"review_id":"原值","point_id":"原值","section":1,"facts":"300字以内具体事实和依据","checks":{"1":"K","2":"R"}}。section 原样返回。checks 的键是本次 evidence 中的 slot，必须逐个填全、每号恰好一次，不用 unit 或组号。每个值只写一个字母，C 冲突，U 疑点，K 关键原文，R 其余已核原片。多类并存按 C、U、K、R 顺序取第一类。至少一项为 C、U 或 K。已有冲突和疑点由系统另行保留。`

func checkSection(reply, input M) error {
	_, _, err := readSection(reply, input)
	return err
}

func sectionIssue(code, label string) error {
	return invalidResult("validation_failed", code, label, "")
}

func validateSectionEnvelope(reply, input M) ([]M, map[int]bool, bool, error) {
	if str(reply, "review_id") != str(input, "review_id") || str(input, "review_id") == "" {
		return nil, nil, false, sectionIssue("section_id_mismatch", "分段回执 review_id 不匹配")
	}
	if str(reply, "point_id") != str(input, "point_id") || str(input, "point_id") == "" {
		return nil, nil, false, sectionIssue("section_point_mismatch", "分段回执 point_id 不匹配")
	}
	if num(reply, "section", 0) != num(input, "section", -1) || num(input, "section", 0) < 1 {
		return nil, nil, false, sectionIssue("section_number_mismatch", "分段序号 section 不匹配")
	}
	// An older complete global-unit response is still unambiguous. Keep
	// the legacy 300-character guard and its full eight-field validator.
	// A slot-based answer, however, must bind each fact to its own slot.
	_, legacyText := reply["facts"].(string)
	structured := flag(input, "facts_by_slot") && !(legacyText && reply["checked_units"] != nil && reply["checks"] == nil)
	facts := strings.TrimSpace(str(reply, "facts"))
	if !structured && facts == "" {
		return nil, nil, false, sectionIssue("section_facts_empty", "分段事实 facts 缺失或为空")
	}
	if !structured && utf8.RuneCountInString(facts) > 300 {
		return nil, nil, false, sectionIssue("section_facts_long", "分段事实 facts 超过 300 字")
	}
	rows := maps(input["evidence"])
	available := make(map[int]bool, len(rows))
	for _, row := range rows {
		n := num(row, "unit", 0)
		if n < 1 || available[n] {
			return nil, nil, false, sectionIssue("section_source_invalid", "原片编号缺失或重复")
		}
		available[n] = true
	}
	return rows, available, structured, nil
}

func expandSectionSlotChecks(reply, input M, rows []M, structured bool) (M, error) {
	raw, exists := reply["checks"]
	if !exists {
		return reply, nil
	}
	checks := object(raw)
	if len(reply) != 5 || checks == nil {
		return nil, sectionIssue("section_schema_invalid", "分段回执须仅含 review_id、point_id、section、facts 和 checks 对象")
	}
	classes := map[string]string{"K": "key_units", "C": "conflict_units", "U": "uncertain_units", "R": ""}
	normalized := pick(reply, "review_id", "point_id", "section", "facts")
	byUnit := M{}
	merge(normalized, M{"checked_units": []any{}, "key_units": []any{}, "conflict_units": []any{}, "uncertain_units": []any{}})
	for slot := range checks {
		n, err := strconv.Atoi(slot)
		if err != nil || n < 1 || n > len(rows) || strconv.Itoa(n) != slot || num(rows[n-1], "slot", 0) != n {
			return nil, sectionIssue("section_slot_invalid", "分段 checks 只能使用本次原片的 slot 编号")
		}
	}
	for j, row := range rows {
		slot := strconv.Itoa(j + 1)
		if _, ok := checks[slot]; !ok {
			continue
		}
		label := str(checks, slot)
		if compactReview(input) {
			label = strings.TrimSpace(label)
		}
		field, ok := classes[label]
		if !ok {
			return nil, sectionIssue("section_slot_value", "分段 checks 每项只能填 C、U、K、R 中的一个字母")
		}
		n := num(row, "unit", 0)
		normalized["checked_units"] = append(normalized["checked_units"].([]any), n)
		if field != "" {
			normalized[field] = append(normalized[field].([]any), n)
			if structured {
				byUnit[strconv.Itoa(n)] = object(reply["facts"])[slot]
			}
		}
	}
	if structured {
		if len(byUnit) != len(object(reply["facts"])) {
			return nil, sectionIssue("section_schema_invalid", "每个关键、冲突或疑点原片须有独立事实，不能引用其他原片")
		}
		normalized["facts"] = byUnit
	}
	return normalized, nil
}

func validateSectionUnitsAndFacts(reply, input M, rows []M, available map[int]bool, structured bool) (M, []M, error) {
	if len(reply) != 8 {
		return nil, nil, sectionIssue("section_schema_invalid", "分段回执字段缺失或含多余字段")
	}
	checked, nominated := map[int]bool{}, map[int]bool{}
	for _, field := range []string{"checked_units", "key_units", "conflict_units", "uncertain_units"} {
		values, ok := reply[field].([]any)
		if !ok {
			return nil, nil, sectionIssue("section_array_invalid", "分段 "+field+" 须为整数数组")
		}
		seen := nominated
		if field == "checked_units" {
			seen = checked
		}
		for _, v := range values {
			n := num(M{"n": v}, "n", 0)
			if !available[n] {
				return nil, nil, sectionIssue("section_unit_range", "分段 "+field+" 含非整数或本段以外的原片号")
			}
			if seen[n] {
				return nil, nil, sectionIssue("section_unit_duplicate", "分段 "+field+" 存在重复原片号或分类交叉")
			}
			if field != "checked_units" && !checked[n] {
				return nil, nil, sectionIssue("section_unit_unchecked", "分段引用的原片未在 checked_units 中核验")
			}
			seen[n] = true
		}
	}
	if len(nominated) == 0 {
		return nil, nil, sectionIssue("section_no_key", "分段至少需一处关键、冲突或疑点原片")
	}
	if flag(input, "facts_by_slot") {
		related, selected := false, false
		for _, r := range rows {
			n := num(r, "unit", 0)
			if checked[n] && !flag(r, "scope_only") {
				related = true
				selected = selected || nominated[n]
			}
		}
		if related && !selected {
			return nil, nil, sectionIssue("section_no_key", "本段须标出至少一处非范围类原文作为关键证据、冲突或疑点")
		}
	}
	if structured {
		byUnit := object(reply["facts"])
		if len(byUnit) != len(nominated) {
			return nil, nil, sectionIssue("section_schema_invalid", "原片与事实对应不完整")
		}
		for unit := range nominated {
			fact := strings.TrimSpace(str(byUnit, strconv.Itoa(unit)))
			if fact == "" {
				return nil, nil, sectionIssue("section_facts_empty", "关键、冲突或疑点原片缺少对应事实")
			}
			if utf8.RuneCountInString(fact) > 300 {
				return nil, nil, sectionIssue("section_facts_long", "单个原片事实超过 300 字，请分原片说明")
			}
		}
	}
	var missing []M
	ordered := make([]any, 0, len(checked))
	for _, r := range rows {
		n := num(r, "unit", 0)
		if checked[n] {
			ordered = append(ordered, n)
		} else {
			missing = append(missing, r)
		}
	}
	result := merge(merge(M{}, reply), M{"checked_units": ordered})
	if len(missing) > 0 {
		msg := fmt.Sprintf("本段 %d 个原片中有 %d 个漏核，请逐个核对本次所列原片", len(rows), len(missing))
		return result, missing, invalidResult("validation_failed", "section_units_missing", "分段核验漏列原片", msg)
	}
	return result, nil, nil
}

// Only an unambiguous omission can be repaired locally. A bad envelope,
// foreign source or ambiguous classification invalidates this entire reply.
// Keep only normalized global references in the durable checkpoint.
func readSection(reply, input M) (M, []M, error) {
	rows, available, structured, err := validateSectionEnvelope(reply, input)
	if err != nil {
		return nil, nil, err
	}
	reply, err = expandSectionSlotChecks(reply, input, rows, structured)
	if err != nil {
		return nil, nil, err
	}
	return validateSectionUnitsAndFacts(reply, input, rows, available, structured)
}

func sectionSlotInstruction(prompt string, input M) string {
	instruction := slotPrompt
	if flag(input, "facts_by_slot") {
		instruction = layeredSectionPrompt
	}
	return strings.Replace(prompt, sectionPrompt, instruction, 1)
}

func sectionSlots(rows []M) []M {
	out := make([]M, len(rows))
	for i, r := range rows {
		out[i] = merge(merge(M{}, r), M{"slot": i + 1})
	}
	return out
}

// Use the exact wire size for oversized singletons. The immutable ID is
// computed after selecting the protocol and has 16 ASCII hex characters.
func sectionInput(model M, prompt string, input M, indexed bool) (string, M, bool) {
	fits := func(instruction string, body M) bool {
		const idSize = len(`,"review_id":"0000000000000000"`)
		return utf8.RuneCountInString(pack(body))+idSize <= synthesisBudget(model, instruction)
	}
	if indexed {
		compact := merge(merge(M{}, input), M{"evidence": sectionSlots(maps(input["evidence"]))})
		short := sectionSlotInstruction(prompt, input)
		if wire, shared := sectionWire(compact); shared && fits(short+headingPrompt, wire) {
			return short + headingPrompt, compact, true
		}
		if fits(short, compact) {
			return short, compact, true
		}
		if flag(input, "facts_by_slot") {
			return short, compact, false
		}
	}
	return prompt, input, fits(prompt, input)
}

// A repair carries only the missing originals and fresh local slots. Bind
// its ID to the full parent key and the exact ordered subset. The same
// function validates the chain again on resume.
func sectionRemainder(input M, missing []M, key string) M {
	if num(missing[0], "slot", 0) > 0 {
		missing = sectionSlots(missing)
	}
	return merge(merge(M{}, input), M{"evidence": missing, "review_id": digest([]byte(key + pack(missing)))[:16]})
}

func cachedSection(cache M, key string, input M) []M {
	entry := object(cache[key])
	if len(entry) != 2 {
		return nil
	}
	if reply := object(entry["reply"]); reply != nil {
		if reply["checked_units"] != nil && str(entry, "hash") == digest([]byte(key+pack(reply))) && checkSection(reply, input) == nil {
			return []M{reply}
		}
		return nil
	}
	replies := maps(entry["replies"])
	if len(replies) == 0 || str(entry, "hash") != digest([]byte(key+pack(entry["replies"]))) {
		return nil
	}
	if raw, ok := entry["replies"].([]any); ok && len(raw) != len(replies) {
		return nil
	}
	var result []M
	for i, r := range replies {
		part, missing, err := readSection(r, input)
		if part == nil || (err == nil) != (i == len(replies)-1) {
			return nil
		}
		result = append(result, part)
		if len(missing) > 0 {
			input = sectionRemainder(input, missing, key)
		}
	}
	return result
}

func (s *Server) sectionReceipt(ctx context.Context, owner string, model M, prompt string, input M, sources []passage, active func() bool, progress sectionProgress, idx *evidenceIndex) ([]M, error) {
	if ctx.Err() != nil || auditModelStopped(ctx) {
		return nil, context.Canceled
	}
	// Preserve compatible complete checkpoints written before local slots.
	boundKey := func() string {
		wire, _ := sectionWire(input)
		key := pointBatchKey(prompt, wire, sources, model)
		if idx != nil {
			key = idx.tableWindowKey(strictWindow{key: key, sources: sources})
		}
		return key
	}
	if idx != nil && len(progress.cache) > 0 {
		oldKey := boundKey()
		legacy := merge(merge(M{}, input), M{"review_id": oldKey[:16]})
		if replies := cachedSection(progress.cache, oldKey, legacy); replies != nil {
			if progress.reused != nil && !progress.reused() {
				return nil, context.Canceled
			}
			return replies, nil
		}
	}
	if idx != nil {
		var ok bool
		prompt, input, ok = sectionInput(model, prompt, input, true)
		if !ok && flag(input, "facts_by_slot") {
			return nil, invalidResult("validation_failed", "section_context_too_small", "完整分段输入超过模型容量", "")
		}
	}
	key := boundKey()
	input = merge(merge(M{}, input), M{"review_id": key[:16]})
	if replies := cachedSection(progress.cache, key, input); replies != nil {
		if progress.reused != nil && !progress.reused() {
			return nil, context.Canceled
		}
		return replies, nil
	}
	wire, _ := sectionWire(input)
	body := pack(wire)
	if utf8.RuneCountInString(body) > synthesisBudget(model, prompt) {
		if flag(input, "facts_by_slot") {
			return nil, invalidResult("validation_failed", "section_context_too_small", "分段输入超过模型容量", "")
		}
		return nil, errors.New("分段输入超过模型容量")
	}
	messages := []M{{"role": "system", "content": prompt}, {"role": "user", "content": body}}
	opts := chatOptions{wantJSON: true, retries: num(model, "max_retries", 1), scopedRetry: compactReview(input), allowRequest: active}
	var replies []M
	opts.validateResponse = func(raw string) error {
		if compactReview(input) {
			raw = unwrapJSONFence(raw)
		}
		r, err := strictObject(raw)
		if err != nil {
			return err
		}
		if flag(input, "facts_by_slot") && object(r["checks"]) == nil && r["checked_units"] == nil {
			return invalidResult("validation_failed", "section_schema_invalid", "分段核验缺少逐原片 checks 对象", "按本段 slot 逐个反馈 checks 和 facts")
		}
		part, missing, err := readSection(r, input)
		if err == nil {
			replies = append(replies, part)
		} else if idx != nil && len(missing) > 0 && opts.retries > 0 {
			// Staying inside requestChat shares the normal retry, cancellation
			// and payment guards. No partial checkpoint is ever published.
			replies = append(replies, part)
			input = sectionRemainder(input, missing, key)
			wire, _ := sectionWire(input)
			messages[1] = M{"role": "user", "content": pack(wire)}
		}
		return err
	}
	_, err := s.requestChat(atStage(ctx, "reconcile"), owner, model, messages, opts)
	if err != nil {
		return nil, err
	}
	if progress.save != nil {
		// Ordinary checkpoints retain the original single-reply layout.
		field, value := "replies", any(replies)
		if len(replies) == 1 {
			field, value = "reply", replies[0]
		}
		if !progress.save(key, M{field: value, "hash": digest([]byte(key + pack(value)))}) {
			return nil, context.Canceled
		}
	}
	return replies, nil
}
