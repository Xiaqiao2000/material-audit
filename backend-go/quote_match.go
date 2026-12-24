package main

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// Models often collapse layout spaces in Chinese forms. We can use a folded
// string for locating a quote, but only the original slice is evidence.
// Keep separators between tokens such as "AB 12" and "1 234" significant.
// Tabs, line breaks and punctuation are never folded.
func layoutKey(text string) (string, []int) {
	var buf strings.Builder
	var offsets []int
	var prev rune
	space := -1
	for pos, r := range text {
		if unicode.Is(unicode.Zs, r) {
			if space < 0 {
				space = pos
			}
			continue
		}
		if space >= 0 && prev != 0 && !unicode.Is(unicode.Han, prev) && !unicode.Is(unicode.Han, r) {
			buf.WriteByte(' ')
			offsets = append(offsets, space)
		}
		buf.WriteRune(r)
		offsets = append(offsets, pos)
		prev, space = r, -1
	}
	return buf.String(), offsets
}

// Return the byte position and a continuous original substring. A unique
// match is required for any recovery, including overlapping occurrences.
func originalQuote(text, quote string) (int, string) {
	if strings.TrimSpace(quote) == "" {
		return -1, ""
	}
	if pos := strings.Index(text, quote); pos >= 0 {
		return pos, quote
	}
	key, offsets := layoutKey(text)
	q, _ := layoutKey(quote)
	if q == "" || strings.ContainsAny(q, "\n\r\t") {
		return -1, ""
	}
	at := strings.Index(key, q)
	if at < 0 || strings.Contains(key[at+1:], q) {
		return -1, ""
	}
	start := utf8.RuneCountInString(key[:at])
	last := offsets[start+utf8.RuneCountInString(q)-1]
	_, n := utf8.DecodeRuneInString(text[last:])
	return offsets[start], text[offsets[start] : last+n]
}
