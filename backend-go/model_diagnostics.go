package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"
)

// httptrace callbacks can run on different goroutines, including after Do
// returns. Never hold request, header, address or response data in this trace.
type modelTiming struct {
	mu                            sync.Mutex
	start                         time.Time
	phase                         string
	firstByte, connected, written time.Time
	reused                        bool
}

func (t *modelTiming) mark(phase string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.connected.IsZero() {
		t.phase = phase
	}
}
func (t *modelTiming) attach(req *http.Request, progress modelProgress) *http.Request {
	trace := &httptrace.ClientTrace{
		DNSStart:          func(httptrace.DNSStartInfo) { t.mark("dns") },
		ConnectStart:      func(string, string) { t.mark("connect") },
		TLSHandshakeStart: func() { t.mark("tls") },
		GotConn: func(info httptrace.GotConnInfo) {
			t.mu.Lock()
			first := t.connected.IsZero()
			t.connected, t.reused, t.phase = time.Now(), info.Reused, "send"
			elapsed := t.connected.Sub(t.start).Milliseconds()
			t.mu.Unlock()
			if first {
				progress.mark("connected", elapsed)
			}
		},
		WroteRequest: func(info httptrace.WroteRequestInfo) {
			t.mu.Lock()
			defer t.mu.Unlock()
			if info.Err == nil {
				t.written = time.Now()
				if t.firstByte.IsZero() {
					t.phase = "wait_response"
				}
			}
		},
		GotFirstResponseByte: func() {
			t.mu.Lock()
			defer t.mu.Unlock()
			t.firstByte, t.phase = time.Now(), "read_headers"
		},
	}
	t.start, t.phase = time.Now(), "acquire_connection"
	return req.WithContext(httptrace.WithClientTrace(req.Context(), trace))
}

func (t *modelTiming) snapshot(out M) string {
	t.mu.Lock()
	defer t.mu.Unlock()
	out["duration_ms"] = time.Since(t.start).Milliseconds()
	if !t.connected.IsZero() {
		out["connected_ms"] = t.connected.Sub(t.start).Milliseconds()
		out["connection_reused"] = t.reused
	}
	if !t.written.IsZero() {
		out["sent_ms"] = t.written.Sub(t.start).Milliseconds()
	}
	if !t.firstByte.IsZero() {
		out["first_byte_ms"] = t.firstByte.Sub(t.start).Milliseconds()
	}
	return t.phase
}

func endpointShape(path string) string {
	switch p := strings.TrimRight(path, "/"); {
	case strings.HasSuffix(p, "/chat/completions"):
		return "chat_completions"
	case strings.HasSuffix(p, "/v1"):
		return "v1_only"
	case p == "":
		return "root"
	default:
		return "custom"
	}
}

var phaseLabels = map[string]string{
	"acquire_connection": "获取网关连接", "dns": "解析网关域名", "connect": "连接网关", "tls": "建立 TLS 连接",
	"send": "发送模型请求", "wait_response": "等待网关首字节", "read_headers": "读取网关响应头", "read_body": "读取网关响应",
}

var streamFailureCodes = []struct {
	err  error
	code string
}{
	{errStreamCut, "stream_incomplete"}, {errStreamFormat, "invalid_sse"},
	{errStreamRejected, "stream_error"}, {errStreamMismatch, "stream_mismatch"},
	{errStreamLimit, "response_too_large"}, {errStreamUnfinished, "stream_unfinished"},
}

func transportFailure(ctx context.Context, err error, phase string) (string, string) {
	var dns *net.DNSError
	var timed net.Error
	var cert *tls.CertificateVerificationError
	var unknown x509.UnknownAuthorityError
	switch {
	case errors.Is(context.Cause(ctx), errOtherGroup):
		return "other_group_failed", "其他条款组先失败，本组随之取消"
	case errors.Is(ctx.Err(), context.Canceled) || errors.Is(err, context.Canceled):
		return "cancelled", "任务已取消或服务已停止"
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return "task_timeout", "任务总时限已到"
	case errors.Is(err, errStreamIdle):
		return "stream_idle", phaseLabels[phase] + "超时，流式等待已达上限"
	}
	for _, s := range streamFailureCodes {
		if errors.Is(err, s.err) {
			return s.code, s.err.Error()
		}
	}
	switch {
	case errors.Is(err, context.DeadlineExceeded) || errors.As(err, &timed) && timed.Timeout():
		return "timeout", phaseLabels[phase] + "超时"
	case errors.As(err, &dns):
		return "dns_error", "网关域名解析失败"
	case errors.As(err, &cert) || errors.As(err, &unknown):
		return "certificate_error", "TLS 证书校验失败"
	case errors.Is(err, syscall.ECONNREFUSED):
		return "connection_refused", "网关连接被拒绝"
	case errors.Is(err, syscall.ECONNRESET):
		return "connection_reset", "连接被对端重置"
	case errors.Is(err, syscall.ENETUNREACH) || errors.Is(err, syscall.EHOSTUNREACH):
		return "unreachable", "网关网络不可达"
	case errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF):
		return "unexpected_eof", phaseLabels[phase] + "时连接提前关闭"
	case phase == "read_body":
		return "read_failed", "网关响应读取失败"
	default:
		return "transport_error", phaseLabels[phase] + "失败"
	}
}

var gatewayStatusFailures = map[int][2]string{
	401: {"access_denied", "网关拒绝访问，请核对模型凭据和权限"},
	403: {"access_denied", "网关拒绝访问，请核对模型凭据和权限"},
	404: {"not_found", "网关未找到目标，请核对完整接口地址和模型名称"},
	408: {"gateway_timeout", "网关返回超时状态"},
	413: {"request_too_large", "网关拒绝过大的请求"},
	429: {"rate_limited", "网关限流"},
	504: {"gateway_timeout", "网关返回超时状态"},
}

func gatewayFailure(status int) (string, string) {
	if pair, ok := gatewayStatusFailures[status]; ok {
		return pair[0], pair[1]
	}
	if status >= 500 {
		return "gateway_error", "网关或上游服务异常"
	}
	if status >= 300 && status < 400 {
		return "redirect", "网关返回重定向，未跟随跳转"
	}
	return "http_rejected", "网关拒绝请求"
}

// validationIssue pairs a closed, sanitized diagnostic code/label with
// the retry-facing message. Never build code or label from external input.
type validationIssue struct {
	reason string
	code   string
	label  string
	msg    string
}

func (e validationIssue) Error() string { return e.msg }

func invalidResult(reason, code, label, msg string) validationIssue {
	if reason == "" {
		reason = "validation_failed"
	}
	if msg == "" {
		msg = label
	}
	return validationIssue{reason: reason, code: code, label: label, msg: msg}
}

// safeModelMessage wraps a fixed, sanitized Chinese diagnostic label from the
// gateway transport/decode path so callers can display it without ever leaking
// upstream response payloads.
type safeModelMessage struct{ msg string }

func (e safeModelMessage) Error() string { return e.msg }

var allowedRejectedParams = map[string]bool{
	"extra_body": true, "timeout": true, "stream_options": true, "enable_thinking": true,
	"thinking": true, "response_format": true, "stream": true, "temperature": true,
	"max_tokens": true, "messages": true, "model": true,
}

// Declarative HTTP 400 classification rules. Only complete, recognized codes
// map via http400CodeMap; generic wrappers (invalid_request_error, etc.) fall
// through to message or field rules.
type http400Rule struct {
	category, label, codes, exact, field, defaultParam string
	phrases                                            []string
	extra                                              func(string) bool
}

var http400Rules = []http400Rule{
	{"content_policy", "内容安全限制", "content_policy content_policy_violation data_inspection_failed content_filter content_management_policy sensitive_words moderation inappropriate_content", "", "", "",
		[]string{"data_inspection_failed", "content_policy", "content policy", "content filter", "content_filter", "inappropriate content", "sensitive word", "sensitive content", "safety policy", "unsafe content", "violates our usage", "risk control", "内容安全", "敏感词", "合规审核", "安全拦截", "违规内容", "风控拦截"}, nil},
	{"auth_error", "鉴权或密钥参数无效", "invalid_api_key authentication_error unauthorized invalid_auth access_denied permission_denied account_suspended", "invalid token", "", "",
		[]string{"invalid api key", "invalid_api_key", "incorrect api key", "api key is invalid", "api key invalid", "authentication failed", "unauthorized", "invalid bearer token", "invalid access token", "token expired", "permission denied", "access denied", "鉴权失败", "密钥无效", "无权访问"}, nil},
	{"quota_or_billing", "额度或配额不足", "insufficient_quota quota_exceeded billing_hard_limit_reached account_deactivated arrearage insufficient_balance balance_not_enough allocationquota", "", "", "",
		[]string{"insufficient_quota", "insufficient quota", "exceeded your current quota", "quota exceeded", "insufficient balance", "out of credits", "billing", "arrearage", "payment required", "余额不足", "额度不足", "配额不足", "配额已用尽", "欠费"}, nil},
	{"headers_too_large", "请求头或 Cookie 过大", "", "", "", "",
		[]string{"request header or cookie too large", "request headers too large", "request header fields too large"}, nil},
	{"request_too_large", "请求体过大", "request_too_large payload_too_large entity_too_large body_too_large", "", "", "",
		[]string{"request too large", "request body too large", "payload too large", "entity too large", "body size limit", "request size exceeds", "请求体过大"}, nil},
	{"malformed_json", "请求格式无效", "json_invalid invalid_json malformed_json json_parse_error", "", "", "",
		[]string{"could not parse the json body", "invalid json", "malformed json", "json decode", "json parse", "json syntax", "unexpected end of json", "expecting value", "invalid control character", "control character", "unterminated string", "invalid escape", "无法解析 json", "json 格式错误"}, nil},
	{"context_length", "上下文长度超限", "context_length_exceeded max_context_length_exceeded input_too_long prompt_too_long", "", "", "",
		[]string{"context_length_exceeded", "maximum context length", "context length exceeded", "context window exceeded", "exceeds the context", "too many input tokens", "prompt is too long", "prompt too long", "max_model_len", "maximum input length", "reduce the length of the messages", "上下文长度超限", "超过最大上下文", "输入长度超限", "超出模型最大长度"}, nil},
	{"unsupported_param", "不支持的请求参数", "extra_forbidden unsupported_parameter unsupported_param unknown_parameter unrecognized_request_argument", "", "", "",
		[]string{"extra inputs are not permitted", "extra_forbidden", "unrecognized request argument", "unknown field", "unknown parameter", "unsupported parameter", "unexpected keyword argument", "additional properties are not allowed", "多余字段", "未知参数", "不支持的参数", "不支持该参数"}, nil},
	{"max_tokens_invalid", "最大输出参数超限或无效", "max_tokens_invalid invalid_max_tokens max_tokens_exceeded", "", "max_tokens", "max_tokens", nil, nil},
	{"invalid_model", "模型标识无效或缺失", "model_not_found invalid_model model_not_exist unknown_model", "", "model", "model",
		[]string{"model_not_found", "invalid model", "unknown model", "model not found", "model does not exist", "no such model", "unsupported model", "missing required parameter: 'model'", "missing field `model`", "模型不存在", "无效的模型", "未指定模型"},
		func(text string) bool {
			return containsIdentifier(text, "model") && strings.Contains(text, "does not exist")
		}},
	{"invalid_messages", "消息结构或角色不受支持", "invalid_messages invalid_role messages_invalid", "", "messages", "",
		[]string{"system role", "invalid role", "role must", "role is not supported", "messages must", "messages cannot be empty", "empty messages", "invalid messages", "message content", "user and assistant roles must alternate", "不支持 system", "消息格式无效", "消息角色"}, nil},
}

var (
	http400Labels        = map[string]string{"gateway_non_json": "网关拒绝请求（非 JSON 错误响应）", "empty_error_body": "网关拒绝请求（空错误响应）", "unknown": "网关拒绝请求"}
	http400CodeMap       = map[string]string{}
	http400FieldCategory = map[string]string{}
	http400DefaultParam  = map[string]string{}
)

func init() {
	for _, r := range http400Rules {
		http400Labels[r.category] = "网关拒绝请求（" + r.label + "）"
		for _, code := range strings.Fields(r.codes) {
			http400CodeMap[code] = r.category
		}
		if r.field != "" {
			http400FieldCategory[r.field] = r.category
		}
		if r.defaultParam != "" {
			http400DefaultParam[r.category] = r.defaultParam
		}
	}
}

func isHTMLBody(trimmed []byte) bool {
	if len(trimmed) == 0 || trimmed[0] != '<' {
		return false
	}
	prefix := strings.ToLower(string(trimmed[:min(len(trimmed), 256)]))
	for _, marker := range []string{"<!doctype html", "<html", "<head", "<title", "<body", "<h1", "<center"} {
		if strings.Contains(prefix, marker) {
			return true
		}
	}
	return false
}

func isPrintableText(data []byte) bool {
	if !utf8.Valid(data) {
		return false
	}
	sample := data[:min(len(data), 512)]
	for len(sample) > 0 {
		r, n := utf8.DecodeRune(sample)
		sample = sample[n:]
		if r == 0 || (r < 0x20 && r != '\t' && r != '\n' && r != '\r') {
			return false
		}
	}
	return true
}

func responseContentType(resp *http.Response, trimmed []byte) string {
	if len(trimmed) == 0 {
		return "empty"
	}
	ct := ""
	if resp != nil {
		ct = strings.ToLower(strings.TrimSpace(strings.Split(resp.Header.Get("Content-Type"), ";")[0]))
	}
	if (trimmed[0] == '{' || trimmed[0] == '[') && json.Valid(trimmed) {
		return "json"
	}
	if strings.Contains(ct, "html") || isHTMLBody(trimmed) {
		return "html"
	}
	if strings.HasPrefix(ct, "text/") || (ct == "" && isPrintableText(trimmed)) {
		return "text"
	}
	if strings.Contains(ct, "json") {
		return "json"
	}
	return "other"
}

type http400Signals struct {
	multiple       bool
	codes          []string
	explicitParams []string
	messages       []string
}

func (g *http400Signals) collectObject(m map[string]any, depth int) {
	if m == nil || depth > 3 {
		return
	}
	collectLower := func(dst *[]string, keys ...string) {
		for _, k := range keys {
			if v, ok := m[k].(string); ok {
				if s := strings.ToLower(strings.TrimSpace(v)); s != "" {
					*dst = append(*dst, s)
				}
			}
		}
	}
	collectLower(&g.codes, "code", "type", "error_code", "err_code")
	collectLower(&g.messages, "message", "msg", "error_msg", "error_description")
	for _, k := range []string{"param", "field"} {
		if v, ok := m[k].(string); ok && strings.TrimSpace(v) != "" {
			g.explicitParams = append(g.explicitParams, strings.TrimSpace(v))
		}
	}
	if loc, ok := m["loc"].([]any); ok {
		// A nested location identifies one field, not several separate errors.
		var path []string
		for _, elem := range loc {
			if s, ok := elem.(string); ok {
				s = strings.TrimSpace(s)
				if low := strings.ToLower(s); s != "" && low != "body" && low != "query" && low != "header" && low != "path" {
					path = append(path, s)
				}
			}
		}
		if len(path) > 0 {
			g.explicitParams = append(g.explicitParams, strings.Join(path, "."))
		}
	}
	for _, key := range []string{"error", "detail"} {
		switch v := m[key].(type) {
		case string:
			if s := strings.ToLower(strings.TrimSpace(v)); s != "" {
				if key == "error" && internalCode.MatchString(s) {
					g.codes = append(g.codes, s)
				} else {
					g.messages = append(g.messages, s)
				}
			}
		case map[string]any:
			g.collectObject(v, depth+1)
		case []any:
			if key == "detail" {
				g.multiple = g.multiple || len(v) > 1
				for _, item := range v {
					if sub, ok := item.(map[string]any); ok {
						g.collectObject(sub, depth+1)
					}
				}
			}
		}
	}
}

func matchAllowlistedParam(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	if allowedRejectedParams[s] {
		return s
	}
	parts := strings.FieldsFunc(s, func(r rune) bool {
		return r == '.' || r == '[' || r == ']' || r == '/' || r == ':' || r == ' '
	})
	for i := len(parts) - 1; i >= 0; i-- {
		if allowedRejectedParams[parts[i]] {
			return parts[i]
		}
	}
	return ""
}

func containsIdentifier(text, ident string) bool {
	isWord := func(b byte) bool {
		return (b >= 'a' && b <= 'z') || (b >= '0' && b <= '9') || b == '_'
	}
	for off := 0; off < len(text); {
		idx := strings.Index(text[off:], ident)
		if idx < 0 {
			return false
		}
		start := off + idx
		end := start + len(ident)
		leftOK := start == 0 || !isWord(text[start-1])
		rightOK := end == len(text) || !isWord(text[end])
		if leftOK && rightOK {
			return true
		}
		off = start + 1
	}
	return false
}

func findAllowlistedParamInText(text string) string {
	// Prefer the explicitly named argument. Never guess another field from
	// surrounding prose if that argument is outside the allowlist.
	for _, marker := range []string{"unsupported parameter", "unknown parameter", "unknown field", "unrecognized request argument supplied", "unexpected keyword argument"} {
		if _, tail, ok := strings.Cut(text, marker); ok {
			words := strings.Fields(strings.TrimLeft(tail, " :："))
			if len(words) > 0 {
				name := strings.Trim(words[0], "\"'`.,:;")
				if allowedRejectedParams[name] {
					return name
				}
				return ""
			}
		}
	}
	var matched string
	for _, key := range []string{"extra_body", "stream_options", "enable_thinking", "response_format", "max_tokens", "temperature", "thinking", "timeout", "stream"} {
		if containsIdentifier(text, key) {
			if matched != "" {
				return ""
			}
			matched = key
		}
	}
	return matched
}

func containsAny(s string, needles ...string) bool {
	for _, n := range needles {
		if strings.Contains(s, n) {
			return true
		}
	}
	return false
}

func http400CodeCategory(code string) string { return http400CodeMap[code] }

func http400MessageCategory(text, param string) string {
	// A token count is not an access token. A parameter can be unsupported
	// even when the parameter itself normally represents a numeric limit.
	if internalCode.MatchString(text) {
		return http400CodeCategory(text)
	}
	category := ""
	for _, rule := range http400Rules {
		matched := (rule.exact != "" && text == rule.exact) ||
			(len(rule.phrases) > 0 && containsAny(text, rule.phrases...)) ||
			(rule.extra != nil && rule.extra(text))
		if !matched {
			continue
		}
		if category != "" && category != rule.category {
			category = "unknown"
		} else {
			category = rule.category
		}
	}
	if category != "" {
		return category
	}
	switch {
	case containsAny(text, "is not allowed", "not supported", "does not support", "unsupported option", "不支持") && (param != "" || findAllowlistedParamInText(text) != ""):
		return "unsupported_param"
	case param == "" && containsIdentifier(text, "max_tokens") && containsAny(text, "invalid", "exceed", "too large", "too high", "must be", "out of range", "上限", "超限", "无效"):
		return "max_tokens_invalid"
	}
	return ""
}

func (g http400Signals) classify() (category, param, source string) {
	for _, raw := range g.explicitParams {
		field := matchAllowlistedParam(raw)
		if field == "" || (param != "" && param != field) {
			// Never pair one entry's failure with another entry's field.
			param = ""
			break
		}
		param = field
	}
	if g.multiple {
		// Error arrays may name a field only in a different entry.
		param = ""
	}
	for _, code := range g.codes {
		if c := http400CodeCategory(code); c != "" {
			if category != "" && category != c {
				return "unknown", "", "unknown"
			}
			category, source = c, "code"
		}
	}
	if category == "" {
		for _, text := range g.messages {
			if c := http400MessageCategory(text, param); c != "" {
				if c == "unknown" || category != "" && category != c {
					return "unknown", "", "unknown"
				}
				category, source = c, "message"
			}
		}
	}
	if category == "" {
		if c := http400FieldCategory[param]; c != "" {
			return c, param, "field"
		}
		return "unknown", param, "unknown"
	}
	if g.multiple {
		return category, "", source
	}
	if category == "unsupported_param" {
		named := findAllowlistedParamInText(strings.Join(g.messages, " "))
		if len(g.explicitParams) == 0 {
			param = named
		} else if named != "" && named != param {
			param = ""
		}
	} else if len(g.explicitParams) == 0 {
		if def := http400DefaultParam[category]; def != "" {
			param = def
		} else if category == "invalid_messages" && containsIdentifier(strings.Join(g.messages, " "), "messages") {
			param = "messages"
		}
	}
	return category, param, source
}

// Only closed-set enums and fixed labels leave this classifier. The source
// describes how the category was selected, not a gateway-provided value.
func classifyHTTP400Detail(resp *http.Response, data []byte) (contentType, category, rejectedParam, safeLabel, source string) {
	trimmed := bytes.TrimSpace(data)
	contentType = responseContentType(resp, trimmed)
	var sig http400Signals
	switch contentType {
	case "empty":
		return contentType, "empty_error_body", "", http400Labels["empty_error_body"], "format"
	case "json":
		var raw any
		if json.Unmarshal(trimmed, &raw) != nil {
			return contentType, "gateway_non_json", "", http400Labels["gateway_non_json"], "format"
		}
		switch v := raw.(type) {
		case map[string]any:
			sig.collectObject(v, 0)
		case []any:
			sig.multiple = len(v) > 1
			for _, item := range v {
				if sub, ok := item.(map[string]any); ok {
					sig.collectObject(sub, 0)
				}
			}
		}
	case "text", "html":
		text := strings.ToLower(string(trimmed[:min(len(trimmed), 8192)]))
		switch {
		case containsIdentifier(text, "waf") || containsAny(text, "blocked by security", "安全审核"):
			category = "content_policy"
		case containsAny(text, "body too large", "client_max_body_size"):
			category = "request_too_large"
		default:
			sig.messages = []string{text}
			category, rejectedParam, _ = sig.classify()
		}
		if category == "content_policy" || category == "request_too_large" || category == "headers_too_large" ||
			contentType == "text" && (category == "context_length" || category == "unsupported_param" || category == "max_tokens_invalid") {
			return contentType, category, rejectedParam, http400Labels[category], "message"
		}
		fallthrough
	default:
		return contentType, "gateway_non_json", "", http400Labels["gateway_non_json"], "format"
	}
	category, rejectedParam, source = sig.classify()
	return contentType, category, rejectedParam, http400Labels[category], source
}

func classifyHTTP400(resp *http.Response, data []byte) (contentType, category, rejectedParam, safeLabel string) {
	contentType, category, rejectedParam, safeLabel, _ = classifyHTTP400Detail(resp, data)
	return
}

func hasUnsafeControlChars(s string) bool {
	for _, r := range s {
		if r < 0x20 && r != '\t' && r != '\n' && r != '\r' {
			return true
		}
	}
	// Structured task payloads are pre-encoded via json.Marshal, which escapes C0
	// control characters as \u0000..\u001f. Detect those when preceded by an odd
	// number of backslashes (ignoring \u0009, \u000a, \u000d).
	for i := 0; i+5 < len(s); i++ {
		if s[i] != '\\' || (s[i+1] != 'u' && s[i+1] != 'U') || s[i+2] != '0' || s[i+3] != '0' {
			continue
		}
		slashes := 0
		for j := i; j >= 0 && s[j] == '\\'; j-- {
			slashes++
		}
		if slashes%2 == 0 {
			continue
		}
		hi, lo := s[i+4], s[i+5]
		if (hi == '0' || hi == '1') && ((lo >= '0' && lo <= '9') || (lo >= 'a' && lo <= 'f') || (lo >= 'A' && lo <= 'F')) {
			if hi == '0' && (lo == '9' || lo == 'a' || lo == 'A' || lo == 'd' || lo == 'D') {
				continue
			}
			return true
		}
	}
	return false
}

func requestShapeFields(payload M, outgoing []M) M {
	var hasSystem, hasImage, hasControlChars bool
	var systemChars, userChars int
	recordText := func(role, text string) {
		chars := utf8.RuneCountInString(text)
		switch role {
		case "system":
			systemChars += chars
		case "user":
			userChars += chars
		}
		if !hasControlChars && hasUnsafeControlChars(text) {
			hasControlChars = true
		}
	}
	for _, msg := range outgoing {
		role := str(msg, "role")
		hasSystem = hasSystem || role == "system"
		if content, ok := msg["content"].(string); ok {
			recordText(role, content)
			continue
		}
		for _, part := range maps(msg["content"]) {
			if str(part, "type") == "image_url" || part["image_url"] != nil {
				hasImage = true
			}
			if text := str(part, "text"); text != "" {
				recordText(role, text)
			}
		}
	}
	return M{
		"messages_count":     len(outgoing),
		"has_system":         hasSystem,
		"system_chars":       systemChars,
		"user_chars":         userChars,
		"has_image":          hasImage,
		"has_control_chars":  hasControlChars,
		"has_extra_body":     payload["extra_body"] != nil,
		"has_stream_options": payload["stream_options"] != nil,
		"has_body_timeout":   payload["timeout"] != nil,
	}
}

var validationWordRules = []struct{ word, reason, label string }{
	{"JSON", "result_json", "模型结果不是有效的 JSON"},
	{"条款数组", "missing_items", "模型结果缺少条款数组"},
	{"复选框", "checkbox_mismatch", "复选框状态或顺序校验未通过"},
	{"引文", "citation_mismatch", "引文校验未通过"},
	{"证据", "evidence_mismatch", "证据校验未通过"},
	{"编号", "id_mismatch", "返回的编号校验未通过"},
	{"批次", "batch_mismatch", "批次校验未通过"},
	{"重复", "duplicate", "返回了重复项"},
}

// Validation may contain arbitrary document or gateway text. Map it only
// to a fixed category, never include the original error in diagnostics.
func validationFailure(err error) (string, string) {
	reason, _, label := validationDetail(err)
	return reason, label
}

func validationDetail(err error) (string, string, string) {
	var issue validationIssue
	if errors.As(err, &issue) && internalCode.MatchString(issue.code) && issue.label != "" {
		reason := issue.reason
		if !internalCode.MatchString(reason) {
			reason = "validation_failed"
		}
		return reason, issue.code, issue.label
	}
	msg := err.Error()
	for _, v := range validationWordRules {
		if strings.Contains(msg, v.word) {
			return v.reason, "", v.label
		}
	}
	return "validation_failed", "", "模型结果未通过业务校验"
}

func (s *Server) attemptResult(ctx context.Context, fields M, reason, message, next string, delay time.Duration) {
	fields["reason"], fields["next"] = reason, next
	if delay > 0 {
		fields["delay_ms"] = delay.Milliseconds()
	}
	level := "info"
	if reason != "ok" {
		fields["message"] = message
		level = "warn"
		if next == "stop" || next == "exhausted" {
			level = "error"
		}
	}
	s.event(ctx, "model.attempt", level, fields)
	if reason != "ok" {
		activity, _ := ctx.Value(modelActivityKey{}).(*modelActivity)
		activity.recordIssue(ctx, fields)
	}
}
