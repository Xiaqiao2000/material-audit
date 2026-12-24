package main

import (
	"fmt"
	"regexp"
	"strings"
)

// A pending flag may exist without any recognized checkbox positions.
// Use the same decision for classification, reading and file verdicts.
func readingSelections(p passage) (seq string, pending bool) {
	seq = selectionSequence(p)
	return seq, flag(object(p.seg["locator_meta"]), "checkbox_pending") || flag(tableContext(p), "symbol_pending") || strings.Contains(seq, "?")
}

// Only native structure and explicitly located source fragments are reusable.
// Reviewers still get the full, unchanged passage, including its tail. A
// local reading is an index entry, never a semantic verdict or model result.
func localReading(batch readingBatch, body M) M {
	if !tenReview(body) || len(batch.units) == 0 || !structuredReading(batch.units) {
		return nil
	}
	if (!compactReview(body) && !sharedSelection(reviewPoints(body))) || fileNeedsManualReview(batch.units[0].source.file) {
		return nil
	}
	return extractReading(batch, body)
}

func extractReading(batch readingBatch, body M) M {
	facts := make([]reviewFact, len(batch.units))
	for i := range batch.units {
		f, ok := batch.anchorFact(i)
		if !ok {
			return nil
		}
		facts[i] = f
	}
	r := batch.receipt(facts)
	r["reading_method"] = "local"
	r["first_unit"] = batch.first
	r["reading_stamp"] = batch.readingStamp(r, body)
	return r
}

func (batch readingBatch) anchorFact(i int) (reviewFact, bool) {
	u := batch.units[i]
	p := u.source
	key := groupKey(p)
	if key == "" || str(p.seg, "id") == "" || strings.TrimSpace(p.text) == "" {
		return reviewFact{}, false
	}
	seq, pending := readingSelections(p)
	if pending {
		return reviewFact{}, false
	}
	kind := "正文"
	if strings.HasPrefix(key, "table:") {
		kind = "表格"
	} else if p.contract {
		kind = "条款"
	}
	field := indexFields.FindAllString(p.text, -1)
	if len(field) > 0 {
		kind += fmt.Sprintf("，含 %d 处日期或数值", len(field))
	}
	if seq != "" {
		kind += fmt.Sprintf("，%d 项勾选中已选 %d 项", len(seq), strings.Count(seq, "1"))
	}
	quote := localAnchor(p.text)
	if quote == "" {
		return reviewFact{}, false
	}
	fact, err := batch.readingFact(i, M{"summary": kind + " · " + quote, "quote": quote, "selections": seq})
	if err != nil {
		return reviewFact{}, false
	}
	return fact, true
}

var indexFields = regexp.MustCompile(`[0-9]+(?:[年./:-][0-9]+(?:[月./:-][0-9]+日?)?)?%?`)

// Repeated page headers are common in scanned contracts. Look for a unique
// verbatim line, keeping checkbox captions intact. Never invent a quote or
// discard a page that lacks a safe local anchor.
func localAnchor(original string) string {
	for _, line := range strings.FieldsFunc(original, func(r rune) bool { return r == '\n' || r == '\r' }) {
		text := []rune(strings.TrimSpace(line))
		if len(text) == 0 {
			continue
		}
		end := selectionBoundary(text, 0, min(80, len(text)))
		quote := strings.TrimSpace(string(text[:end]))
		pos := strings.Index(original, quote)
		if pos >= 0 && quote != "" && !strings.Contains(original[pos+1:], quote) && selectionQuote(original, quote) {
			return quote
		}
	}
	return ""
}
