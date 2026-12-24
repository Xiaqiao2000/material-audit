package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"
)

// Resolve only the already frozen request. Re-reading site defaults here would
// change the protocol of historical tasks, quick checks or vision calls.
type modelCall struct {
	id          string
	streaming   bool
	concurrency int
	total, idle time.Duration
}

func planModelCall(model M, opts chatOptions) modelCall {
	c := modelCall{
		id: uid(), streaming: opts.wantJSON && !opts.fast && str(model, "text_protocol") == textStream,
		concurrency: num(model, "max_concurrency", 3),
		total:       time.Duration(num(model, "timeout_sec", 60)) * time.Second,
	}
	if c.streaming {
		c.total, c.idle = streamTotalLimit, streamIdleLimit
	}
	return c
}

func (c modelCall) fields(model M) M {
	f := M{"call_id": c.id, "stream": c.streaming, "text_protocol": textStandard,
		"timeout_sec": int(c.total / time.Second), "max_concurrency": c.concurrency,
		"max_tokens": num(model, "max_tokens", 0), "context_window": num(model, "context_window", 0)}
	if id := str(model, "id"); internalID.MatchString(id) {
		f["config_id"] = id
	}
	if window, output := num(model, "context_window", 0), num(model, "max_tokens", 0); window > output && output > 0 {
		// Capacity reserved for input, not an estimate of tokens actually used.
		f["input_budget_tokens"] = window - output
	}
	if c.streaming {
		f["text_protocol"] = textStream
		f["request_timeout_sec"] = streamRequestSeconds
		f["idle_timeout_sec"] = int(c.idle / time.Second)
	}
	return f
}

// Never share the mutable attempt map with httptrace callbacks. Only publish
// transitions, not every fragment. No content, address or upstream IDs.
type modelProgress func(milestone string, elapsed int64)

func (s *Server) progressFor(ctx context.Context, call modelCall, attempt int) modelProgress {
	if !call.streaming || s.runtime == nil {
		return nil
	}
	return func(milestone string, elapsed int64) {
		s.event(ctx, "model.progress", "info", M{"call_id": call.id, "attempt": attempt, "milestone": milestone, "elapsed_ms": elapsed})
	}
}

func (p modelProgress) mark(milestone string, elapsed int64) {
	if p != nil {
		p(milestone, elapsed)
	}
}

// Ignore malformed or vendor-specific usage. These fields are optional and
// must not change the response schema accepted by existing tasks.
func decodeStandardReply(data []byte, out *gatewayReply, fields M) error {
	if err := json.Unmarshal(data, out); err != nil {
		return err
	}
	var usage M
	if len(out.Usage) > 0 && json.Unmarshal(out.Usage, &usage) == nil {
		recordModelUsage(usage, fields)
	}
	if len(out.Choices) > 0 {
		ch := out.Choices[0]
		switch ch.Finish {
		case "stop", "content_filter", "length", "max_tokens":
			fields["finish_reason"] = ch.Finish
		}
		fields["answer_chars"] = utf8.RuneCountInString(ch.Message.Content)
	}
	return nil
}

func recordHTTP400(fields M, resp *http.Response, data []byte, incomplete bool) string {
	if incomplete || len(data) > 4<<20 {
		fields["error_body_incomplete"] = true
		fields["http_error_category"], fields["http_error_source"] = "unknown", "unknown"
		return http400Labels["unknown"]
	}
	ct, category, param, label, source := classifyHTTP400Detail(resp, data)
	fields["response_content_type"], fields["http_error_category"], fields["http_error_source"] = ct, category, source
	if param != "" {
		fields["rejected_param"] = param
	}
	return label
}

// Opt in only for a new audit execution. Work contexts share the decisions
// until the run ends, never across a restart, resume or other operation.
type auditModelKey struct{}

// verifyAudit freezes one text model per execution. Only the JSON format
// decision varies by stage. Access and billing stops affect all remaining batches.
type auditModelState struct {
	fallback     sync.Map
	stopStatus   atomic.Int32
	stopOnAccess bool
}

func withAuditModelState(ctx context.Context) context.Context {
	return context.WithValue(ctx, auditModelKey{}, &auditModelState{})
}

func auditStopCode(ctx context.Context) int {
	state, _ := ctx.Value(auditModelKey{}).(*auditModelState)
	if state == nil {
		return 0
	}
	return int(state.stopStatus.Load())
}

func auditStopReason(status int) (string, string) {
	if status == http.StatusPaymentRequired {
		return "payment_required", paymentStopMessage
	}
	reason, message := gatewayFailure(status)
	return reason, fmt.Sprintf("模型返回 HTTP %d，已停止后续批次。%s，修复后可补审。", status, message)
}

type jsonFallback struct {
	memory *sync.Map
	key    string
	reused bool
}

// Dropping response_format cannot repair a different rejected field or
// a known limit, access or content failure. Gate only the v3 compatibility
// probe, leaving the original classified error intact when we decline it.
func canProbeJSONFallback(fields M) bool {
	if param := str(fields, "rejected_param"); param != "" && param != "response_format" {
		return false
	}
	switch str(fields, "http_error_category") {
	case "unsupported_param", "malformed_json", "unknown", "empty_error_body":
		return true
	}
	return false
}

// Called after acquiring a model slot so queued batches see the result of
// earlier calls. Never modify the frozen model or retain messages or secrets.
func prepareJSONFallback(ctx context.Context, owner string, model, payload M, opts chatOptions) jsonFallback {
	state, _ := ctx.Value(auditModelKey{}).(*auditModelState)
	if state == nil || payload["response_format"] == nil || opts.fast || (opts.validateResponse == nil && opts.checkFinal == nil) {
		return jsonFallback{}
	}
	memory := &state.fallback
	t := traceOf(ctx)
	if owner == "" || t.operation == "" || t.stage == "" || str(model, "id") == "" || !has([]string{"audit", "reaudit", "retry"}, t.kind) {
		return jsonFallback{}
	}
	settings := pick(model, "id", "provider", "model_id", "temperature", "max_tokens", "context_window", "timeout_sec", "max_retries", "max_concurrency", "supports_json_mode", "text_protocol")
	key := digest([]byte(pack([]any{owner, t.kind, t.operation, t.stage, modelEndpoint(model), settings})))
	_, reused := memory.Load(key)
	if reused {
		delete(payload, "response_format")
	}
	return jsonFallback{memory: memory, key: key, reused: reused}
}

// Called only after all business validators have succeeded. A later retry
// may contain revised instructions or a smaller batch, so it is not evidence
// that omitting response_format alone was sufficient.
func (f jsonFallback) remember(ctx context.Context, previous, finish, content string) {
	if f.memory == nil || previous != "json_mode_400" || (finish != "" && finish != "stop") || ctx.Err() != nil {
		return
	}
	if _, err := strictObject(content); err == nil {
		f.memory.Store(f.key, struct{}{})
	}
}
