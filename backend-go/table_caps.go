package main

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

// Match an entire score label or a delimited value, never an isolated number
// inside a condition. Extract from the original bytes so full-width characters
// and spaces retain their exact spelling and coordinates.
const (
	capSpace  = `[\t \x{3000}\x{a0}]*`
	capLabel  = `(?:满分|分值上限|上限|最高得分|最高分|(?:最高|最多)可?得|分值)` + capSpace + `(?:为|是|[:：])?` + capSpace
	capPoints = `[0-9０-９]+(?:[.．][0-9０-９]+)?` + capSpace + `[分点]`
)

var (
	capPhrase    = regexp.MustCompile(`[（(【\[]` + capSpace + `(?:` + capLabel + `)?` + capPoints + capSpace + `[）)】\]]|` + capLabel + capPoints)
	capCondition = regexp.MustCompile(`(?:最低|最少|下限|每次|每项|扣除|扣减|扣|减|加|奖励|奖|罚|得|给|不超过|不低于|不足|低于|超过)[分点]?[\t \x{3000}：:]*$`)
	capBrackets  = map[rune]rune{'（': '）', '(': ')', '【': '】', '[': ']'}
)

func embeddedCap(text string) string {
	var quote string
	last := 0
	for _, span := range capPhrase.FindAllStringIndex(text, -1) {
		start, end := span[0], span[1]
		prefix, part := text[last:start], text[start:end]
		last = end
		if capCondition.MatchString(prefix) {
			continue
		}
		// A generic 分值 attached to a qualifier (e.g. 最低分值) is
		// not an independent statement of the maximum.
		if strings.HasPrefix(part, "分值") && !strings.HasPrefix(part, "分值上限") && start > 0 {
			prev, _ := utf8.DecodeLastRuneInString(text[:start])
			if !strings.ContainsRune(" \t\r\n　，,。；;：:、", prev) {
				continue
			}
		}
		if quote != "" {
			return ""
		}
		first, _ := utf8.DecodeRuneInString(part)
		if closer, bracket := capBrackets[first]; bracket {
			if !strings.HasSuffix(part, string(closer)) {
				return ""
			}
		} else if next, _ := utf8.DecodeRuneInString(text[end:]); end < len(text) && !strings.ContainsRune(" \t\r\n　，,。；;：:、）)】]", next) {
			// For example, a duration ending in 分钟 is not a score.
			return ""
		}
		quote = part
	}
	if quotedCap(text, quote) == nil {
		return ""
	}
	return quote
}

// Each lane is aligned to its own row addresses. Even a missing or shifted
// caps array cannot borrow a quote from a neighbouring row or another lane.
func (t *nativeTable) bindEmbeddedCaps(m tableMapping) {
	for i := range m.Groups {
		g := &m.Groups[i]
		if g.Limit != 0 || (len(g.Levels) != 0 && len(g.Caps) == 0) {
			continue
		}
		g.Caps = make([]string, len(g.Rows))
		for j, n := range g.Rows {
			if item := t.cell(n, g.Item); item != nil && !item.pending {
				g.Caps[j] = embeddedCap(item.text)
			}
		}
	}
}
