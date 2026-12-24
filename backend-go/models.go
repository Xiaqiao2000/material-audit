package main

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

func (s *Server) crypt(o, value string, encrypt bool) string {
	if value == "" {
		return ""
	}
	block, e := aes.NewCipher(s.key)
	must(e)
	g, e := cipher.NewGCM(block)
	must(e)
	if encrypt {
		nonce := make([]byte, g.NonceSize())
		_, e = rand.Read(nonce)
		must(e)
		return base64.RawStdEncoding.EncodeToString(g.Seal(nonce, nonce, []byte(value), []byte(o)))
	}
	buf, e := base64.RawStdEncoding.DecodeString(value)
	must(e)
	if len(buf) < g.NonceSize() {
		panic("invalid encrypted configuration")
	}
	plain, e := g.Open(nil, buf[:g.NonceSize()], buf[g.NonceSize():], []byte(o))
	must(e)
	return string(plain)
}
func modelGatewayURL(raw string) *url.URL {
	u, e := url.Parse(strings.TrimSpace(raw))
	if e != nil || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Hostname() == "" || (u.Scheme != "https" && u.Scheme != "http") {
		invalid("模型网关地址无效")
	}
	if port := u.Port(); port != "" {
		n, err := strconv.ParseUint(port, 10, 16)
		if err != nil || n == 0 {
			invalid("模型网关端口无效")
		}
	} else if strings.HasSuffix(u.Host, ":") {
		invalid("模型网关端口无效")
	}
	return u
}
func modelEndpoint(model M) string {
	if endpoint := str(model, "url"); endpoint != "" {
		return endpoint
	}
	if base := str(model, "base_url"); base != "" {
		return strings.TrimRight(base, "/") + "/chat/completions"
	}
	return ""
}
func baseModel() M {
	return M{"provider": "openai_compatible", "enabled": true, "capabilities": M{"supports_text": true}, "temperature": 0.0, "max_tokens": 1600, "context_window": 16000, "timeout_sec": 60, "max_retries": 1, "max_concurrency": 3, "supports_json_mode": true}
}
func capab(m M, k string) bool { caps, _ := m["capabilities"].(map[string]any); return flag(caps, k) }
func (s *Server) composeModel(o string, e Entity, m M) M {
	b := baseModel()
	if e.ID != "" {
		merge(b, unpack(e.Body))
		b["name"] = e.Name
	}
	oldEndpoint := modelEndpoint(b)
	merge(b, pick(m, strings.Fields("name provider base_url model_id capabilities is_default_audit is_default_vision enabled temperature max_tokens context_window timeout_sec max_retries max_concurrency supports_json_mode text_protocol")...))
	if _, present := b["text_protocol"]; present && str(b, "text_protocol") != textStandard && str(b, "text_protocol") != textStream {
		invalid("请选择流式或非流式")
	}
	_, suppliedURL := m["url"]
	exactURL := suppliedURL || str(b, "url") != ""
	if suppliedURL {
		b["base_url"] = required(m, "url")
	}
	address := required(b, "base_url")
	if !exactURL {
		address = strings.TrimRight(address, "/")
	}
	gateway := modelGatewayURL(address)
	b["base_url"] = gateway.String()
	if exactURL {
		b["url"] = gateway.String()
	}
	if strings.TrimSpace(str(b, "name")) == "" {
		b["name"] = gateway.Host
	}
	if b["model_id"] == nil || b["model_id"] == "" {
		b["model_id"] = ""
	} else {
		b["model_id"] = required(b, "model_id")
	}
	if raw := m["api_key"]; raw != nil {
		if value, ok := raw.(string); !ok || strings.ContainsAny(strings.TrimSpace(value), "\r\n\x00") {
			invalid("API Key 格式无效")
		}
	}
	key := strings.TrimSpace(str(m, "api_key"))
	if oldEndpoint != "" && oldEndpoint != modelEndpoint(b) && str(b, "secret") != "" && key == "" {
		invalid("修改网关地址须重新填写密钥")
	}
	if key != "" {
		b["secret"] = s.crypt(o, key, true)
	}
	if exactURL && str(b, "secret") == "" {
		invalid("请填写 API Key")
	}
	for _, k := range []string{"enabled", "supports_json_mode", "is_default_audit", "is_default_vision"} {
		if value, exists := b[k]; exists {
			if _, ok := value.(bool); !ok {
				invalid(k + " 须为布尔值")
			}
		}
	}
	caps := object(b["capabilities"])
	if caps == nil {
		invalid("模型能力配置无效")
	}
	for _, k := range []string{"supports_text", "supports_vision", "supports_embedding"} {
		if value, exists := caps[k]; exists {
			if _, ok := value.(bool); !ok {
				invalid(k + " 须为布尔值")
			}
		}
	}
	if t, ok := b["temperature"].(float64); !ok || t < 0 || t > 2 {
		invalid("采样温度应在 0 至 2 之间")
	}
	for k, rangev := range map[string][2]int{"max_tokens": {1, 131072}, "context_window": {256, 2000000}, "timeout_sec": {1, 600}, "max_retries": {0, 5}, "max_concurrency": {1, 32}} {
		n := num(b, k, -1)
		if n < rangev[0] || n > rangev[1] {
			invalid("参数超出范围：" + k)
		}
	}
	if num(b, "max_tokens", 0) >= num(b, "context_window", 0) {
		invalid("最大输出须小于上下文窗口，请为输入材料留出空间")
	}
	return b
}
func (s *Server) modelBody(d *gorm.DB, o string, e Entity, m M) M {
	b := s.composeModel(o, e, m)
	if role, present := m["audit_role"]; present {
		b["audit_role"] = checkedAuditRole(role)
	} else if b["audit_role"] == nil {
		b["audit_role"] = defaultAuditRole()
	}
	for k, cap := range map[string]string{"is_default_audit": "supports_text", "is_default_vision": "supports_vision"} {
		if !flag(b, "enabled") {
			b[k] = false
		}
		if flag(b, k) {
			if !capab(b, cap) {
				invalid("默认模型缺少对应能力")
			}
			for _, other := range entities(d, o, "model") {
				old := unpack(other.Body)
				if other.ID != e.ID && flag(old, k) {
					old[k] = false
					updateEntity(d, &other, old)
				}
			}
		}
	}
	return b
}

type modelError struct{ status int }

func (e modelError) Error() string { return fmt.Sprintf("网关返回 HTTP %d", e.status) }

type keyLimit struct {
	inUse   int
	waiters int
	notify  chan struct{}
}

type limitsState struct {
	sync.Mutex
	keys map[string]*keyLimit
}

var calls = limitsState{keys: map[string]*keyLimit{}}

func acquire(ctx context.Context, key string, maxCalls int) (func(), error) {
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		calls.Lock()
		if calls.keys == nil {
			calls.keys = map[string]*keyLimit{}
		}
		kl := calls.keys[key]
		if kl == nil {
			kl = &keyLimit{}
			calls.keys[key] = kl
		}
		if kl.inUse < maxCalls {
			kl.inUse++
			calls.Unlock()
			var once sync.Once
			return func() {
				once.Do(func() {
					calls.Lock()
					if cur := calls.keys[key]; cur != nil {
						cur.inUse--
						if cur.notify != nil {
							close(cur.notify)
							cur.notify = nil
						}
						if cur.inUse == 0 && cur.waiters == 0 {
							delete(calls.keys, key)
						}
					}
					calls.Unlock()
				})
			}, nil
		}
		if kl.notify == nil {
			kl.notify = make(chan struct{})
		}
		ch := kl.notify
		kl.waiters++
		calls.Unlock()

		select {
		case <-ctx.Done():
			calls.Lock()
			kl.waiters--
			if kl.inUse == 0 && kl.waiters == 0 && calls.keys[key] == kl {
				delete(calls.keys, key)
			}
			calls.Unlock()
			return nil, ctx.Err()
		case <-ch:
			calls.Lock()
			kl.waiters--
			if kl.inUse == 0 && kl.waiters == 0 && calls.keys[key] == kl {
				delete(calls.keys, key)
			}
			calls.Unlock()
		}
	}
}

type outputLimitError struct{ retriesLeft int }

func (outputLimitError) Error() string { return "模型输出超过长度限制" }

type slowBodyError struct{ retriesLeft int }

func (slowBodyError) Error() string { return "读取网关响应超时" }

type chatOptions struct {
	wantJSON, splitOnLength, resubmission, fast bool
	frozenSystem                                bool
	scopedRetry                                 bool // the validator may replace the original manifest
	splitSlowBody                               func() bool
	canSplitLength                              func() bool // dynamic strict point list, nil keeps the frozen policy
	retries                                     int
	validateResponse                            func(string) error
	checkFinal                                  func(string) error
	allowRequest                                func() bool
}

func (s *Server) chat(ctx context.Context, o string, model M, messages []M, wantJSON bool) (string, error) {
	return s.requestChat(ctx, o, model, messages, chatOptions{wantJSON: wantJSON, retries: num(model, "max_retries", 1)})
}

func (s *Server) requestChat(ctx context.Context, o string, model M, messages []M, opts chatOptions) (string, error) {
	endpoint := modelGatewayURL(modelEndpoint(model))
	rawURL := endpoint.String()
	call := planModelCall(model, opts)
	callID, streaming := call.id, call.streaming
	details := call.fields(model)
	details["endpoint_shape"] = endpointShape(endpoint.Path)
	details["max_retries"], details["resubmission"] = opts.retries, opts.resubmission
	details["has_model_id"] = str(model, "model_id") != ""
	s.event(ctx, "model.queue", "info", details)
	queued := time.Now()
	activity, _ := ctx.Value(modelActivityKey{}).(*modelActivity)
	activity.change(1, 0, 0)
	release, e := acquire(ctx, o+":"+rawURL+":"+str(model, "model_id"), call.concurrency)
	if e != nil {
		activity.change(-1, 0, 0)
		reason, _ := transportFailure(ctx, e, "acquire_connection")
		s.event(ctx, "model.queue_cancelled", "warn", M{"call_id": callID, "reason": reason, "queue_ms": time.Since(queued).Milliseconds()})
		return "", e
	}
	queueMS := time.Since(queued).Milliseconds()
	defer release()
	activity.change(-1, 1, 0)
	defer activity.change(0, -1, 0)
	payload := chatPayload(model, messages, opts, streaming)
	fallback := prepareJSONFallback(ctx, o, model, payload, opts)
	state, _ := ctx.Value(auditModelKey{}).(*auditModelState)
	secret := s.crypt(o, str(model, "secret"), false)
	client := http.Client{Timeout: call.total, CheckRedirect: func(req *http.Request, via []*http.Request) error { return http.ErrUseLastResponse }}
	tries := opts.retries
	sent := opts.resubmission
	sequence := 0
	var retryHint, prevReason, prevValidationCode string
	for attempt := 0; ; attempt++ {
		// A batch validator can replace the user message with just the
		// unresolved points. Decorate the current batch, never a stale copy.
		outgoing := messages
		if streaming && !opts.frozenSystem {
			outgoing = streamMessages(outgoing)
		}
		if retryHint != "" {
			if opts.validateResponse != nil || streaming {
				outgoing = withReviewHint(outgoing, retryHint)
			} else {
				outgoing = append(append([]M{}, outgoing...), M{"role": "user", "content": retryHint})
			}
		}
		payload["messages"] = outgoing
		req, e := http.NewRequestWithContext(ctx, "POST", rawURL, bytes.NewBufferString(pack(payload)))
		if e != nil {
			s.event(ctx, "model.invalid_endpoint", "error", M{"call_id": callID})
			return "", safeModelMessage{"网关地址无效"}
		}
		req.Header.Set("Content-Type", "application/json")
		if secret != "" {
			req.Header.Set("Authorization", "Bearer "+secret)
		}
		// A gateway may require dropping response_format. That resubmission
		// counts as a real request even though it doesn't use the retry budget.
		if opts.allowRequest != nil && !opts.allowRequest() {
			s.event(ctx, "model.skipped", "warn", M{"call_id": callID, "reason": "request_guard"})
			return "", context.Canceled
		}
		// Check at dispatch, including after a blocking request guard.
		if stopped := auditStopCode(ctx); stopped != 0 {
			reason, _ := auditStopReason(stopped)
			s.event(ctx, "model.skipped", "warn", M{"call_id": callID, "reason": reason})
			return "", modelError{stopped}
		}
		if sent {
			activity.change(0, 0, 1)
		}
		sent = true
		sequence++
		fields := call.fields(model)
		fields["attempt"], fields["retries_left"] = sequence, tries-attempt
		fields["request_bytes"], fields["json_mode"] = req.ContentLength, payload["response_format"] != nil
		if fallback.reused {
			fields["json_mode_reused"] = true
		}
		merge(fields, requestShapeFields(payload, outgoing))
		if streaming {
			fields["thinking_requested"] = flag(object(payload["extra_body"]), "enable_thinking")
		} else if opts.fast {
			fields["thinking_requested"] = false
		}
		if sequence > 1 && prevReason != "" {
			fields["retry_of_reason"] = prevReason
			if prevValidationCode != "" {
				fields["retry_of_code"] = prevValidationCode
			}
		}
		if sequence == 1 {
			fields["queue_ms"] = queueMS
		}
		s.event(ctx, "model.start", "info", merge(M{}, fields))
		var out gatewayReply
		resp, data, phase, transportErr := receiveModel(&client, req, fields, streaming, call.idle, &out, s.progressFor(ctx, call, sequence))
		fields["phase"] = phase
		delay := time.Duration(attempt+1) * 250 * time.Millisecond
		retry := func(reason, message string, allowed bool) bool {
			next := "stop"
			if allowed && ctx.Err() == nil {
				next = "exhausted"
				if attempt < tries {
					s.attemptResult(ctx, fields, reason, message, "retry", delay)
					prevReason, prevValidationCode = reason, str(fields, "validation_code")
					return true
				}
			}
			s.attemptResult(ctx, fields, reason, message, next, 0)
			return false
		}
		if state != nil && resp != nil && (resp.StatusCode == http.StatusPaymentRequired ||
			state.stopOnAccess && (resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden)) {
			state.stopStatus.CompareAndSwap(0, int32(resp.StatusCode))
			fields["phase"] = "http"
			reason, msg := auditStopReason(resp.StatusCode)
			s.attemptResult(ctx, fields, reason, msg, "stop", 0)
			return "", modelError{resp.StatusCode}
		}
		if transportErr != nil {
			if resp != nil && resp.StatusCode == 400 {
				recordHTTP400(fields, resp, data, true)
			}
			reason, message := transportFailure(ctx, transportErr, phase)
			// A cut stream has not reached any validator. Discard every fragment
			// before retrying, and use only the existing request budget.
			allowed := resp == nil || opts.validateResponse != nil && (resp.StatusCode >= 200 && resp.StatusCode < 300 || resp.StatusCode == 429 || resp.StatusCode >= 500)
			if streaming {
				allowed = retryableStreamFailure(reason, resp)
			} else if allowed && reason == "timeout" && phase == "read_body" && resp != nil && resp.StatusCode == http.StatusOK &&
				ctx.Err() == nil && attempt < tries && opts.splitSlowBody != nil && opts.splitSlowBody() {
				// No response fragment has been decoded. Give each unresolved
				// point only its remaining budget, in smaller serial requests.
				s.attemptResult(ctx, fields, reason, message, "split_points", 0)
				return "", slowBodyError{retriesLeft: tries - attempt}
			}
			if !retry(reason, message, allowed) {
				if ctx.Err() != nil {
					return "", ctx.Err()
				}
				return "", safeModelMessage{message}
			}
		} else if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			fields["phase"] = "http"
			if resp.StatusCode == 400 {
				safeLabel := recordHTTP400(fields, resp, data, false)
				if payload["response_format"] != nil && (state == nil || canProbeJSONFallback(fields)) {
					s.attemptResult(ctx, fields, "json_mode_400", "携带 JSON 模式时网关返回 HTTP 400", "without_json_mode", 0)
					prevReason, prevValidationCode = "json_mode_400", ""
					delete(payload, "response_format")
					attempt--
					continue
				}
				if !retry("http_rejected", safeLabel, false) {
					return "", modelError{resp.StatusCode}
				}
			} else {
				reason, message := gatewayFailure(resp.StatusCode)
				if !retry(reason, message, resp.StatusCode == 429 || resp.StatusCode >= 500) {
					return "", modelError{resp.StatusCode}
				}
			}
		} else {
			fields["phase"] = "decode"
			var responseErr error
			var reason, message string
			allowed := opts.wantJSON
			switch {
			case len(data) > 4<<20:
				reason, message, allowed = "response_too_large", "网关响应超过 4 MiB", false
			case !streaming && len(bytes.TrimSpace(data)) == 0:
				reason, message = "empty_body", "网关返回空响应"
			case !streaming && decodeStandardReply(data, &out, fields) != nil:
				reason, message, allowed = "invalid_envelope", "网关响应格式无效", false
			case out.Choices == nil:
				reason, message, allowed = "missing_choices", "网关响应缺少候选结果", false
			case len(out.Choices) == 0:
				reason, message = "empty_choices", "网关响应缺少候选结果"
			case out.Choices[0].Finish == "content_filter" || out.Choices[0].Message.Refusal != "":
				reason, message, allowed = "refused", "模型未接受本次识读或审核请求", false
				if out.Choices[0].Finish == "content_filter" {
					reason = "content_filter"
				}
			case out.Choices[0].Finish == "length" || out.Choices[0].Finish == "max_tokens":
				if len(messages) > 0 {
					if _, imageRequest := messages[len(messages)-1]["content"].([]M); imageRequest {
						s.attemptResult(ctx, fields, "output_limit", "页面转录被截断", "stop", 0)
						return "", safeModelMessage{"页面转录被截断"}
					}
				}
				if attempt >= tries || opts.splitOnLength && (opts.canSplitLength == nil || opts.canSplitLength()) {
					next := "exhausted"
					if attempt < tries {
						next = "check_split"
					}
					s.attemptResult(ctx, fields, "output_limit", "模型输出超过长度限制", next, 0)
					return "", outputLimitError{retriesLeft: tries - attempt}
				}
				s.attemptResult(ctx, fields, "output_limit", "模型输出超过长度限制", "shorter_reply", 0)
				prevReason, prevValidationCode = "output_limit", ""
				retryHint = "请在本次生成上限内精简理由与引文，保留完整 JSON 结构。"
				continue
			case strings.TrimSpace(out.Choices[0].Message.Content) == "":
				reason, message = "empty_content", "模型返回空内容"
				if data := out.Choices[0].Message.ReasoningContent; num(fields, "reasoning_chars", 0) > 0 || len(data) > 0 && !bytes.Equal(data, []byte("null")) && !bytes.Equal(data, []byte("\"\"")) {
					reason = "reasoning_only"
					message = "模型只返回了推理内容，未返回答案"
					responseErr = safeModelMessage{message}
				}
			default:
				content := out.Choices[0].Message.Content
				fields["phase"] = "validate"
				validationStart := time.Now()
				if streaming {
					content, responseErr = streamObject(content)
					if opts.checkFinal != nil {
						allowed = false
					}
				} else if fallback.memory != nil && payload["response_format"] == nil && strings.Contains(content, "```") {
					// After the v3 format probe, including subsequent batches,
					// accept one presentation fence around a single strict JSON
					// object. The normal receipt checks must still pass.
					content = unwrapJSONFence(content)
					_, responseErr = strictObject(content)
					if opts.checkFinal != nil {
						allowed = false
					}
				}
				if responseErr == nil && opts.validateResponse != nil {
					responseErr = opts.validateResponse(content)
				}
				if responseErr == nil && opts.checkFinal != nil {
					// Preserve the caller's single final validation: invalid
					// rows never spend an extra request.
					responseErr = opts.checkFinal(content)
					allowed = false
				}
				if streaming || opts.validateResponse != nil || opts.checkFinal != nil {
					fields["validation_ms"] = time.Since(validationStart).Milliseconds()
					fields["validation_status"] = "passed"
					if responseErr != nil {
						fields["validation_status"] = "failed"
					}
				}
				if responseErr == nil {
					fields["phase"] = "complete"
					fallback.remember(ctx, prevReason, out.Choices[0].Finish, content)
					s.attemptResult(ctx, fields, "ok", "", "complete", 0)
					return content, nil
				}
				if errors.Is(responseErr, context.Canceled) || errors.Is(responseErr, context.DeadlineExceeded) {
					allowed = false
				}
				var validationCode string
				reason, validationCode, message = validationDetail(responseErr)
				addTableValidationFields(fields, responseErr)
				if validationCode != "" {
					fields["validation_code"] = validationCode
				}
			}
			if responseErr == nil {
				responseErr = safeModelMessage{message}
			}
			if !retry(reason, message, allowed) {
				return "", responseErr
			}
			if opts.validateResponse != nil {
				retryHint = "上次校验失败：" + responseErr.Error() + "。请按原协议重新核对整批，逐项检查编号和引用。"
				if opts.scopedRetry {
					retryHint = "上次校验未通过：" + message + "。只核对本次列出的内容，按本次批次号、编号和原文返回，禁止重复已完成项。"
				}
			}
		}
		select {
		case <-ctx.Done():
			s.event(ctx, "model.retry_cancelled", "warn", M{"call_id": callID, "attempt": sequence})
			return "", ctx.Err()
		case <-time.After(delay):
		}
	}
}

// Keep the final user message as the same machine-readable batch.
func withReviewHint(messages []M, hint string) []M {
	if len(messages) == 0 || str(messages[0], "role") != "system" {
		return messages
	}
	return append([]M{{"role": "system", "content": str(messages[0], "content") + "\n" + hint}}, messages[1:]...)
}
func jsonObject(raw string) (M, error) {
	var m M
	raw = strings.TrimSpace(raw)
	if i := strings.Index(raw, "{"); i >= 0 {
		if j := strings.LastIndex(raw, "}"); j >= i {
			raw = raw[i : j+1]
		}
	}
	e := json.Unmarshal([]byte(raw), &m)
	if m == nil && e == nil {
		e = errors.New("返回的不是 JSON 对象")
	}
	return m, e
}
func testSavedModel(e Entity) M {
	b := unpack(e.Body)
	if e.ID != "" {
		b["id"] = e.ID
	}
	return b
}

func (s *Server) testModelForm(o string, e Entity, m M) M {
	b := s.composeModel(o, e, m)
	if e.ID != "" {
		b["id"] = e.ID
	}
	return b
}

func (s *Server) runModelTest(ctx context.Context, o string, b M) M {
	b = textModelForRun(b)
	// A synchronous stream probe reports the first failure to the operator.
	// Background work keeps the configured retry budget.
	if str(b, "text_protocol") == textStream {
		b["max_retries"] = 0
	}
	start := time.Now()
	res, err := s.chat(atStage(ctx, "test_model"), o, b, []M{{"role": "user", "content": "请只返回 JSON 对象 {\"ok\":true}。"}}, true)
	_, decode := jsonObject(res)
	message := "连接成功"
	if err != nil {
		message = err.Error()
	} else if decode != nil {
		message = "连接成功，响应未遵循 JSON"
	}
	if err != nil || decode != nil {
		reason := "call_failed"
		if err == nil {
			reason = "test_json_invalid"
		}
		s.event(ctx, "model.test_failed", "warn", M{"reason": reason})
	}
	return M{"request_id": traceOf(ctx).request, "ok": err == nil, "json_ok": err == nil && decode == nil, "latency_ms": time.Since(start).Milliseconds(), "message": message}
}

func (s *Server) testModel(c *gin.Context) {
	m := read(c)
	o := s.workspaceID(c)
	var b M
	if _, hasURL := m["url"]; !hasURL && str(m, "base_url") == "" && str(m, "config_id") == "" {
		b = testSavedModel(entity(s.db, o, "model", required(m, "model_id")))
	} else {
		var e Entity
		if id := str(m, "config_id"); id != "" {
			e = entity(s.db, o, "model", id)
		}
		b = s.testModelForm(o, e, m)
	}
	ok(c, s.runModelTest(c.Request.Context(), o, b))
}
