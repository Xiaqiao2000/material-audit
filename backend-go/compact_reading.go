package main

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// A file without any usable body does not appear in reviewFacts at all.
// Compare against the frozen inventory, including the reference contracts.
func missingOriginal(set evidenceSet, scope scopeIndex) bool {
	for _, group := range [][]M{set.files, set.contracts} {
		archives := snapshotArchives(group)
		for _, f := range group {
			if archiveContainer(f, archives) {
				continue
			}
			id := str(f, "id")
			if id == "" || scope.files[id] == nil {
				return true
			}
		}
	}
	return false
}

// Direct synthesis is safe only if it can read the originals with their
// structural context. A missing page, unresolved form or unidentified text
// still gets the full windowed review and the existing submission checks.
func structuredDossier(set evidenceSet) bool {
	for _, f := range set.reviewFacts {
		if groupKey(f.original) == "" || fileNeedsManualReview(f.original.file) {
			return false
		}
		if _, pending := readingSelections(f.original); pending {
			return false
		}
	}
	return len(set.reviewFacts) != 0
}

// A source-confirmed blank is a value, not a prediction. The reader has
// nothing to transcribe for a row consisting entirely of verified blanks.
// In particular neither an absent control nor an unknown is a blank. Bind
// every mark to its actual position and keep the captions in the original.
func confirmedBlanks(p passage) int {
	seq, pending := readingSelections(p)
	if seq == "" || strings.Trim(seq, "0") != "" || pending || fileNeedsManualReview(p.file) {
		return 0
	}
	marks := selectionMark.FindAllStringIndex(p.text, -1)
	end := p.start + utf8.RuneCountInString(p.text)
	// A mixed header still has to account for every raw mark. Only the
	// reader's original binding can identify a non-answer in this slice.
	answers, bound := p.seg["_table_answers"].(tableAnswers)
	examples := 0
	for pos := range answers.examples {
		if pos >= p.start && pos < end {
			examples++
		}
	}
	if len(marks) != len(seq)+examples {
		return 0
	}
	n := 0
	for _, box := range maps(object(p.seg["locator_meta"])["checkboxes"]) {
		pos := num(box, "offset", -1)
		if pos < p.start || pos >= end {
			continue
		}
		if n >= len(marks) || pos != p.start+utf8.RuneCountInString(p.text[:marks[n][0]]) {
			return 0
		}
		glyph := p.text[marks[n][0]:marks[n][1]]
		n++
		if expected, ok := answers.examples[pos]; ok {
			if glyph != expected || !legendTick(box, glyph) {
				return 0
			}
			examples--
			continue
		}
		if scanState(glyph) != "unchecked" || (bound || p.layered) && str(box, "state") != "unchecked" {
			return 0
		}
		// Vision and native controls may omit a glyph. A text mark, or any
		// explicitly supplied symbol, must match its position exactly.
		symbol := str(box, "symbol")
		if symbol != glyph && (bound && symbol != "" || p.layered && (str(box, "source") == "text" || box["symbol"] != nil)) {
			return 0
		}
	}
	if n != len(marks) || examples != 0 {
		return 0
	}
	return len(seq)
}

// Split at local/remote boundaries before restoring any checkpoint. A single
// ambiguous row cannot invalidate its neighbours. Every run keeps the original
// offsets, table context and all physical rows. No run borrows another's
// selection, quote or index.
func planCompactReading(files []*readingFile) {
	for _, f := range files {
		var planned []readingBatch
		for _, b := range f.batches {
			local := make([]bool, len(b.units))
			if !fileNeedsManualReview(f.file) {
				for i := range b.units {
					_, local[i] = b.anchorFact(i)
				}
			}
			for start := 0; start < len(b.units); {
				end := start + 1
				for end < len(b.units) && local[end] == local[start] {
					end++
				}
				next := b
				if end-start != len(b.units) {
					next, _ = b.selectReading(func(i int) bool { return i >= start && i < end })
					next.first = b.first + start
				}
				next.compact = true
				rows := append([]M(nil), maps(next.input["units"])...)
				for i, unit := range next.units {
					if n := confirmedBlanks(unit.source); n > 0 {
						row := merge(M{}, rows[i])
						row["verified_unchecked"] = n
						delete(row, "checkbox_count")
						rows[i] = row
					}
				}
				next.id = digest([]byte(pack([]any{compactReviewVersion, b.id, start, end, rows})))[:24]
				next.input = merge(pick(next.input, "task", "file"), M{"batch_id": next.id, "units": rows})
				planned = append(planned, next)
				start = end
			}
		}
		f.batches = planned
	}
}

func (b readingBatch) selectionCheck(i int, row M) error {
	u := b.units[i]
	seq := selectionSequence(u.source)
	got, valid := row["selections"].(string)
	if !b.compact {
		if got != seq {
			return fmt.Errorf("第 %d 段复选框回执缺失或勾选顺序、状态不符", u.ordinal+1)
		}
		return nil
	}
	if valid && got == seq || seq == "" && row["selections"] == nil {
		return nil
	}
	if seq != "" && (!valid || got == "") {
		rows := maps(b.input["units"])
		if (valid || row["selections"] == nil) && i < len(rows) && num(rows[i], "verified_unchecked", 0) == len(seq) && confirmedBlanks(u.source) == len(seq) {
			return nil
		}
		return invalidResult("checkbox_mismatch", "reading_selection_missing", "全文回执缺少复选框状态", fmt.Sprintf("第 %d 项须按原顺序回传 %d 个复选框状态，空框也须写 0，待核写 ?", i+1, len(seq)))
	}
	if len(got) != len(seq) {
		return invalidResult("checkbox_mismatch", "reading_selection_count", "全文回执复选框数量不符", fmt.Sprintf("第 %d 项应逐框回传 %d 位勾选状态", i+1, len(seq)))
	}
	return invalidResult("checkbox_mismatch", "reading_selection_state", "全文回执勾选顺序或状态不符", "请按原文位置核对已勾选、未勾选和无法辨认三种状态")
}

func (b readingBatch) requestPrompt() string {
	prompt := b.prompt()
	if b.compact {
		for _, u := range maps(b.input["units"]) {
			if num(u, "verified_unchecked", 0) > 0 {
				return prompt + "\nverified_unchecked 是原文中已逐框核实的未勾选数量，该行可省略 selections，仍须逐行核对全文、摘要和引文。未选不等于否，必填项未答属于业务问题。"
			}
		}
	}
	return prompt
}

// An optional quotation is not allowed to turn 不合格 into 合格 or 13次
// into 3次. A risky boundary warrants review, never an inferred verdict.
func splitsSourceValue(text, quote string, layered bool) bool {
	if text == quote || quote == "" {
		return false
	}
	if layered {
		quote = strings.TrimSpace(quote)
		if quote == "" {
			return false
		}
	}
	first, _ := utf8.DecodeRuneInString(quote)
	last, _ := utf8.DecodeLastRuneInString(quote)
	for start := 0; start < len(text); {
		at := strings.Index(text[start:], quote)
		if at < 0 {
			break
		}
		at += start
		left, right := text[:at], text[at+len(quote):]
		prefix := strings.TrimRightFunc(left, unicode.IsSpace)
		prior, _ := utf8.DecodeLastRuneInString(prefix)
		if strings.ContainsRune("不非未无勿禁", prior) {
			return true
		}
		if layered {
			for _, negative := range []string{"没有", "无法", "不能", "不得", "不可", "缺少", "缺乏"} {
				if strings.HasSuffix(prefix, negative) {
					return true
				}
			}
		}
		if unicode.IsDigit(first) {
			prev, _ := utf8.DecodeLastRuneInString(left)
			if unicode.IsDigit(prev) || strings.ContainsRune("-−负", prev) {
				return true
			}
			if strings.ContainsRune(".,．，", prev) {
				d, _ := utf8.DecodeLastRuneInString(strings.TrimSuffix(left, string(prev)))
				if unicode.IsDigit(d) {
					return true
				}
			}
		}
		if unicode.IsDigit(last) {
			if layered {
				unit, _ := utf8.DecodeRuneInString(strings.TrimLeftFunc(right, unicode.IsSpace))
				if unit == '%' || unit == '％' {
					return true
				}
			}
			next, width := utf8.DecodeRuneInString(right)
			if unicode.IsDigit(next) {
				return true
			}
			if strings.ContainsRune(".,．，", next) {
				d, _ := utf8.DecodeRuneInString(right[width:])
				if unicode.IsDigit(d) {
					return true
				}
			}
		}
		_, width := utf8.DecodeRuneInString(text[at:])
		start = at + width
	}
	return false
}
