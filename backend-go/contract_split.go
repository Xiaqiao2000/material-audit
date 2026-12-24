package main

import (
	"context"
	"strings"
	"unicode/utf8"
)

// Keep segment boundaries whenever possible. A single long segment retains its
// original identity and rune offsets, including when it was already sliced.
func splitContractGroup(group []passage) ([]passage, []passage) {
	if len(group) > 1 {
		total := 0
		for _, p := range group {
			total += utf8.RuneCountInString(p.text)
		}
		cut, used := 1, 0
		for i, p := range group[:len(group)-1] {
			size := utf8.RuneCountInString(p.text)
			if i > 0 && 2*used+size > total {
				break
			}
			used += size
			cut = i + 1
		}
		return group[:cut], group[cut:]
	}
	left, right := group[0], group[0]
	text := []rune(left.text)
	mid := len(text) / 2
	cut := mid
	for i := 0; i < mid/2; i++ {
		if strings.ContainsRune("。；！？;\n", text[mid-1-i]) {
			cut = mid - i
			break
		}
		if strings.ContainsRune("。；！？;\n", text[mid+i]) {
			cut = mid + i + 1
			break
		}
	}
	cut = selectionBoundary(text, 0, cut)
	left.text, right.text = string(text[:cut]), string(text[cut:])
	if strings.TrimSpace(left.text) == "" || strings.TrimSpace(right.text) == "" {
		return nil, nil
	}
	right.start += cut
	return []passage{left}, []passage{right}
}

type contractGroupReader struct {
	server        *Server
	owner, prompt string
	model, saved  M
	base, lookup  []M
	save          func(path string, part M)
}

// L/R paths are relative to one original group, never to another draft.
// Each split consumes one retry level. Limit fan-out to four leaves and
// process siblings sequentially so splitting cannot exceed model concurrency.
func (r contractGroupReader) read(ctx context.Context, group []passage, path string, retries int) ([]M, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	t := traceOf(ctx)
	t.part = path
	ctx = withTrace(ctx, t)
	saved := object(r.saved[path])
	if saved == nil {
		input := make([]M, 0, len(group))
		for i, part := range group {
			input = append(input, selectionContext(M{"segment": i + 1, "text": part.text}, part))
		}
		// The system prompt is a frozen, user-visible contract template. Keep it
		// byte-identical and put transport-specific formatting in the task.
		task := M{"rules": r.lookup, "document": input}
		if str(r.model, "text_protocol") == textStream {
			task["output_format"] = streamJSONInstruction
		}
		messages := []M{{"role": "system", "content": r.prompt}, {"role": "user", "content": pack(task)}}
		var rows []M
		_, err := r.server.requestChat(ctx, r.owner, r.model, messages, chatOptions{
			wantJSON: true, frozenSystem: true, splitOnLength: true, resubmission: path != "", retries: retries,
			checkFinal: func(raw string) error { var e error; rows, e = contractRows(raw, group, r.base); return e },
		})
		if err == nil {
			return rows, nil
		}
		limit, truncated := err.(outputLimitError)
		if !truncated || limit.retriesLeft <= 0 || len(path) >= 2 {
			if truncated {
				r.server.event(ctx, "contract.split_stopped", "warn", M{"retries_left": limit.retriesLeft, "depth": len(path)})
			}
			return nil, err
		}
		retries = limit.retriesLeft
	}
	left, right := splitContractGroup(group)
	if len(left) == 0 {
		r.server.event(ctx, "contract.split_stopped", "warn", M{"reason": "unsplittable"})
		return nil, outputLimitError{}
	}
	if saved == nil {
		r.save(path, M{"split": true})
	}
	next := max(0, retries-1)
	r.server.event(ctx, "contract.split", "info", M{"retries_left": next, "resumed": saved != nil})
	// A verified empty extraction is also a completed half.
	rows, complete := saved["left"]
	if !complete {
		extracted, err := r.read(ctx, left, path+"L", next)
		if err != nil {
			return nil, err
		}
		rows = extracted
		r.save(path, M{"left": extracted})
	}
	tail, err := r.read(ctx, right, path+"R", next)
	if err != nil {
		return nil, err
	}
	return append(maps(rows), tail...), nil
}
