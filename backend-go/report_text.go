package main

import (
	"strings"
	"unicode/utf8"
)

const reportSentenceLimit = 45

// Chinese copy may omit its final stop. Periods inside a file name, date or
// decimal aren't sentence boundaries.
func reportSentence(text string) bool {
	if text == "" || utf8.RuneCountInString(text) > reportSentenceLimit || strings.ContainsAny(text, "\r\n\u2028\u2029") {
		return false
	}
	body := strings.TrimRight(strings.TrimSpace(text), "”’」』")
	if body == "" {
		return false
	}
	end, size := utf8.DecodeLastRuneInString(body)
	if strings.ContainsRune("。！？!?.", end) {
		body = body[:len(body)-size]
	}
	last, _ := utf8.DecodeLastRuneInString(body)
	return body != "" && !strings.ContainsAny(body, "。！？!?；;") &&
		!strings.Contains(body, ". ") && !strings.ContainsRune("….,:，、：", last)
}

// Values are copied directly from the first audit response. Layout hints never
// change a model sentence, even if the gateway ignored the length limit.
func copyModelReportText(row, result M) {
	row["text_source"] = "model"
	for _, key := range []string{"reason", "suggestion", "reason_detail", "suggestion_detail"} {
		value, ok := result[key].(string)
		if !ok {
			continue
		}
		row[key] = value
		if (key == "reason" || key == "suggestion") && value != "" && !reportSentence(value) {
			row[key+"_needs_expand"] = true
		}
	}
}
