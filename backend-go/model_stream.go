package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"
)

type gatewayChoice struct {
	Message struct {
		Content, Refusal string
		ReasoningContent json.RawMessage `json:"reasoning_content"`
	}
	Finish string `json:"finish_reason"`
}
type gatewayReply struct {
	Choices []gatewayChoice
	Usage   json.RawMessage
}

var (
	errStreamIdle       = errors.New("流式等待超时")
	errStreamCut        = errors.New("模型数据流中断，未收到 [DONE]")
	errStreamFormat     = errors.New("模型流式响应格式无效")
	errStreamRejected   = errors.New("网关在流中返回错误")
	errStreamMismatch   = errors.New("网关未返回流式数据，请检查接口或改用非流式")
	errStreamLimit      = errors.New("流式响应超出容量限制")
	errStreamUnfinished = errors.New("模型未正常完成流式输出")
)

type streamChunk struct {
	Error   json.RawMessage
	Choices []struct {
		Index  int
		Finish string `json:"finish_reason"`
		Delta  *struct {
			Content, Refusal, Reasoning string
			ReasoningContent            string            `json:"reasoning_content"`
			Tools                       []json.RawMessage `json:"tool_calls"`
			Function                    json.RawMessage   `json:"function_call"`
		}
	}
	Usage M
}

func recordModelUsage(usage M, fields M) {
	for _, k := range []string{"prompt_tokens", "completion_tokens", "total_tokens", "reasoning_tokens"} {
		obj := usage
		if k == "reasoning_tokens" {
			obj = object(usage["completion_tokens_details"])
		}
		if n := num(obj, k, -1); n >= 0 && n <= 100000000 {
			fields[k] = n
		}
	}
}

// A complete SSE reply is validated by the same business validators as a normal
// completion. Never concatenate reasoning or upstream error details into content.
func readChatStream(body io.Reader, start time.Time, fields M, idle *time.Timer, wait time.Duration, progress modelProgress) (gatewayReply, error) {
	const wireLimit = 12 << 20
	r := &io.LimitedReader{R: body, N: wireLimit + 1}
	scan := bufio.NewScanner(r)
	scan.Buffer(make([]byte, 16<<10), 4<<20)
	var answer strings.Builder
	var finish string
	var events, thoughts int
	var prev, gap int64
	fields["stream_done"] = false
	fields["stream_state"] = "waiting_event"
	lastActivity := time.Now()
	var lastData time.Time
	defer func() {
		fields["response_bytes"] = wireLimit + 1 - r.N
		fields["stream_events"] = events
		fields["reasoning_chars"] = thoughts
		fields["answer_chars"] = utf8.RuneCountInString(answer.String())
		fields["max_event_gap_ms"] = gap
		if !flag(fields, "stream_done") {
			end := time.Now()
			fields["idle_ms"] = end.Sub(lastActivity).Milliseconds()
			if !lastData.IsZero() {
				fields["since_last_event_ms"] = end.Sub(lastData).Milliseconds()
			}
		}
	}()
	for scan.Scan() {
		if r.N <= 0 {
			return gatewayReply{}, errStreamLimit
		}
		line := bytes.TrimSpace(scan.Bytes())
		if len(line) == 0 {
			continue
		}
		lastActivity = time.Now()
		idle.Reset(wait)
		if line[0] == ':' || bytes.HasPrefix(line, []byte("event:")) || bytes.HasPrefix(line, []byte("id:")) || bytes.HasPrefix(line, []byte("retry:")) {
			continue
		}
		if !bytes.HasPrefix(line, []byte("data:")) {
			if events == 0 && line[0] == '{' {
				return gatewayReply{}, errStreamMismatch
			}
			return gatewayReply{}, errStreamFormat
		}
		data := bytes.TrimSpace(line[5:])
		if len(data) == 0 {
			continue
		}
		lastData = lastActivity
		now := lastData.Sub(start).Milliseconds()
		if events == 0 {
			fields["first_event_ms"] = now
			fields["stream_state"] = "waiting_content"
			progress.mark("first_event", now)
		} else {
			gap = max(gap, now-prev)
		}
		prev = now
		if bytes.Equal(data, []byte("[DONE]")) {
			fields["stream_done"] = true
			fields["stream_state"] = "done"
			progress.mark("stream_done", now)
			var choice gatewayChoice
			choice.Finish = finish
			choice.Message.Content = answer.String()
			return gatewayReply{Choices: []gatewayChoice{choice}}, nil
		}
		events++
		var chunk streamChunk
		if !utf8.Valid(data) || json.Unmarshal(data, &chunk) != nil {
			return gatewayReply{}, errStreamFormat
		}
		if len(chunk.Error) > 0 && string(chunk.Error) != "null" {
			return gatewayReply{}, errStreamRejected
		}
		if chunk.Usage != nil {
			recordModelUsage(chunk.Usage, fields)
			if len(chunk.Choices) == 0 {
				continue
			}
		}
		if len(chunk.Choices) != 1 || chunk.Choices[0].Index != 0 || finish != "" {
			return gatewayReply{}, errStreamFormat
		}
		item := chunk.Choices[0]
		switch item.Finish {
		case "", "stop", "content_filter", "length":
			finish = item.Finish
		case "max_tokens":
			finish = "length"
		default:
			return gatewayReply{}, errStreamUnfinished
		}
		if finish != "" {
			fields["finish_reason"] = finish
			fields["stream_state"] = "waiting_done"
		}
		d := item.Delta
		if d == nil {
			if finish == "" {
				return gatewayReply{}, errStreamFormat
			}
			continue
		}
		if d.Refusal != "" || len(d.Tools) > 0 || len(d.Function) > 0 && string(d.Function) != "null" {
			return gatewayReply{}, errStreamRejected
		}
		if d.ReasoningContent != "" || d.Reasoning != "" {
			if thoughts == 0 {
				fields["first_reasoning_ms"] = now
				if finish == "" {
					fields["stream_state"] = "reasoning"
				}
				progress.mark("first_reasoning", now)
			}
			thoughts += utf8.RuneCountInString(d.ReasoningContent) + utf8.RuneCountInString(d.Reasoning)
		}
		if d.Content != "" {
			if _, seen := fields["first_answer_ms"]; !seen && strings.TrimSpace(d.Content) != "" {
				fields["first_answer_ms"] = now
				if finish == "" {
					fields["stream_state"] = "answer"
				}
				progress.mark("first_answer", now)
			}
			if answer.Len()+len(d.Content) > 4<<20 {
				return gatewayReply{}, errStreamLimit
			}
			answer.WriteString(d.Content)
		}
	}
	if r.N <= 0 || errors.Is(scan.Err(), bufio.ErrTooLong) {
		return gatewayReply{}, errStreamLimit
	}
	if scan.Err() != nil {
		return gatewayReply{}, scan.Err()
	}
	return gatewayReply{}, errStreamCut
}

// Accept a single JSON object, optionally inside the requested Markdown fence.
// A prefix, a second answer or an incomplete fence must never be treated as evidence.
func unwrapJSONFence(text string) string {
	s := strings.TrimSpace(text)
	if strings.HasPrefix(s, "```") && strings.HasSuffix(s, "```") && len(s) >= 6 {
		s = strings.TrimSpace(s[3 : len(s)-3])
		if len(s) >= 4 && strings.EqualFold(s[:4], "json") {
			s = strings.TrimSpace(s[4:])
		}
	}
	return s
}

func streamObject(text string) (string, error) {
	s := unwrapJSONFence(text)
	if !strings.HasPrefix(s, "{") || !json.Valid([]byte(s)) {
		return "", invalidResult("result_json", "stream_json_invalid", "模型未返回有效 JSON 对象", "模型未返回有效 JSON 对象")
	}
	return s, nil
}

func retryableStreamFailure(reason string, resp *http.Response) bool {
	if resp != nil && resp.StatusCode >= 300 && resp.StatusCode != 429 && resp.StatusCode < 500 {
		return false
	}
	switch reason {
	case "stream_incomplete", "stream_idle", "timeout", "unexpected_eof", "connection_reset", "read_failed", "connection_refused", "unreachable":
		return true
	}
	return false
}

func receiveModel(client *http.Client, req *http.Request, fields M, streaming bool, wait time.Duration, out *gatewayReply, progress modelProgress) (resp *http.Response, data []byte, phase string, err error) {
	var clock modelTiming
	var idle *time.Timer
	if streaming {
		var stop func()
		req, idle, stop = streamRequest(req, wait)
		defer stop()
	}
	resp, err = client.Do(clock.attach(req, progress))
	if err == nil {
		defer resp.Body.Close()
		fields["status"] = resp.StatusCode
		headersMS := time.Since(clock.start).Milliseconds()
		fields["headers_ms"] = headersMS
		progress.mark("headers", headersMS)
		if streaming && resp.StatusCode >= 200 && resp.StatusCode < 300 {
			idle.Reset(wait)
			*out, err = readChatStream(resp.Body, clock.start, fields, idle, wait, progress)
		} else {
			data, err = io.ReadAll(io.LimitReader(resp.Body, (4<<20)+1))
			fields["response_bytes"] = len(data)
		}
	}
	phase = clock.snapshot(fields)
	if resp != nil {
		phase = "read_body"
	}
	if streaming && context.Cause(req.Context()) == errStreamIdle {
		err = errStreamIdle
	}
	return
}
