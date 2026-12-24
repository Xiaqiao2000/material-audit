package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestHTTP400ConflictingSignals(t *testing.T) {
	cases := []struct {
		name, body, category, param, source string
	}{
		{"code_before_token_words", `{"error":{"code":"context_length_exceeded","message":"Invalid token count: maximum context length exceeded"}}`, "context_length", "", "code"},
		{"code_before_policy_words", `{"error":{"code":"unsupported_parameter","param":"timeout","message":"Content policy model does not support timeout"}}`, "unsupported_param", "timeout", "code"},
		{"auth_code_before_context", `{"error":{"code":"invalid_api_key","message":"maximum context length exceeded"}}`, "auth_error", "", "code"},
		{"token_count_is_not_auth", `{"error":{"message":"Invalid token count: maximum context length exceeded"}}`, "context_length", "", "message"},
		{"ambiguous_token_count", `{"error":{"message":"Invalid token count"}}`, "unknown", "", "unknown"},
		{"unsupported_max_tokens", `{"error":{"param":"max_tokens","message":"max_tokens is not supported"}}`, "unsupported_param", "max_tokens", "message"},
		{"max_tokens_limit", `{"error":{"param":"max_tokens","message":"max_tokens exceeds the output token limit"}}`, "max_tokens_invalid", "max_tokens", "field"},
		{"unsupported_by_code", `{"error":{"code":"unsupported_parameter","message":"Unsupported parameter: 'max_tokens'"}}`, "unsupported_param", "max_tokens", "code"},
		{"quota_before_output", `{"error":{"code":"insufficient_quota","message":"max_tokens exceeds the token limit"}}`, "quota_or_billing", "", "code"},
		{"context_and_output", `{"error":{"message":"max_tokens is too large for this model's maximum context length"}}`, "context_length", "", "message"},
		{"conflicting_codes", `{"detail":[{"type":"context_length_exceeded"},{"type":"extra_forbidden","loc":["body","timeout"]}]}`, "unknown", "", "unknown"},
		{"conflicting_text", `{"error":{"message":"invalid API key; maximum context length exceeded"}}`, "unknown", "", "unknown"},
		{"conflicting_fields", `{"error":{"param":"timeout","message":"Unsupported parameter: 'extra_body'"}}`, "unsupported_param", "", "message"},
		{"nested_loc", `{"detail":[{"type":"extra_forbidden","loc":["body","extra_body","enable_thinking"]}]}`, "unsupported_param", "enable_thinking", "code"},
		{"different_errors", `{"detail":[{"type":"context_length_exceeded"},{"type":"missing","loc":["body","timeout"]}]}`, "context_length", "", "code"},
		{"different_array_errors", `[{"type":"extra_forbidden"},{"loc":["body","timeout"]}]`, "unsupported_param", "", "code"},
		{"different_array_fields", `[{"type":"missing"},{"loc":["body","max_tokens"]}]`, "unknown", "", "unknown"},
		{"headers", "Request Header Or Cookie Too Large", "headers_too_large", "", "message"},
		{"multiple_fields", `{"detail":[{"type":"extra_forbidden","loc":["body","timeout"]},{"type":"extra_forbidden","loc":["body","extra_body"]}]}`, "unsupported_param", "", "code"},
		{"no_vendor_substring", `{"error":{"code":"private_invalid_api_key_note"}}`, "unknown", "", "unknown"},
		{"opaque_error_string", `{"error":"private_invalid_api_key_note"}`, "unknown", "", "unknown"},
		{"field_only", `{"error":{"type":"invalid_request_error","param":"messages[0].content"}}`, "invalid_messages", "messages", "field"},
		{"no_unknown_param_echo", `{"error":{"code":"unknown_parameter","param":"private_field","message":"Unknown field private_field in stream"}}`, "unsupported_param", "", "code"},
		{"text_context", "maximum context length exceeded", "context_length", "", "message"},
		{"text_param", "Unsupported parameter: 'stream_options'", "unsupported_param", "stream_options", "message"},
		{"text_unknown_param", "Unknown parameter: private_field", "unsupported_param", "", "message"},
		{"text_opaque", "Bad Request private_field", "gateway_non_json", "", "format"},
		{"empty", " ", "empty_error_body", "", "format"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, cat, param, label, source := classifyHTTP400Detail(nil, []byte(tc.body))
			if cat != tc.category || param != tc.param || label != http400Labels[tc.category] || source != tc.source {
				t.Fatalf("got (%q, %q, %q, %q), want category=%q param=%q source=%q", cat, param, label, source, tc.category, tc.param, tc.source)
			}
		})
	}
}

func TestHTTP400DesensitizedClassification(t *testing.T) {
	t.Setenv("AUDIT_DEFAULT_TEXT_PROTOCOL", "")
	const secretBody = "private-doc-secret"
	const secretKey = "sk-private-token"

	cases := []struct {
		name         string
		contentType  string
		body         string
		wantCT       string
		wantCategory string
		wantParam    string
		wantLabel    string
	}{
		{
			name:         "context_length_openai",
			contentType:  "application/json",
			body:         `{"error":{"code":"context_length_exceeded","type":"invalid_request_error","message":"This model's maximum context length is 18000 tokens for ` + secretBody + `"}}`,
			wantCT:       "json",
			wantCategory: "context_length",
			wantLabel:    "网关拒绝请求（上下文长度超限）",
		},
		{
			name:         "max_tokens_invalid_param",
			contentType:  "application/json",
			body:         `{"error":{"type":"invalid_request_error","param":"max_tokens","message":"max_tokens 16384 exceeds 8192 ` + secretBody + `"}}`,
			wantCT:       "json",
			wantCategory: "max_tokens_invalid",
			wantParam:    "max_tokens",
			wantLabel:    "网关拒绝请求（最大输出参数超限或无效）",
		},
		{
			name:         "unsupported_param_extra_body_pydantic",
			contentType:  "application/json",
			body:         `{"detail":[{"loc":["body","extra_body"],"type":"extra_forbidden","msg":"Extra inputs are not permitted ` + secretBody + `"}]}`,
			wantCT:       "json",
			wantCategory: "unsupported_param",
			wantParam:    "extra_body",
			wantLabel:    "网关拒绝请求（不支持的请求参数）",
		},
		{
			name:         "unsupported_param_unknown_field_omitted",
			contentType:  "application/json",
			body:         `{"detail":[{"loc":["body","private_custom_field"],"type":"extra_forbidden","msg":"Extra inputs are not permitted for model ` + secretBody + `"}]}`,
			wantCT:       "json",
			wantCategory: "unsupported_param",
			wantParam:    "",
			wantLabel:    "网关拒绝请求（不支持的请求参数）",
		},
		{
			name:         "content_policy_dashscope",
			contentType:  "application/json",
			body:         `{"error":{"code":"data_inspection_failed","message":"Input data may contain inappropriate content ` + secretBody + `"}}`,
			wantCT:       "json",
			wantCategory: "content_policy",
			wantLabel:    "网关拒绝请求（内容安全限制）",
		},
		{
			name:         "content_policy_waf_html",
			contentType:  "text/html; charset=utf-8",
			body:         `<html><body><h1>400</h1><p>WAF 安全拦截: ` + secretBody + `</p></body></html>`,
			wantCT:       "html",
			wantCategory: "content_policy",
			wantLabel:    "网关拒绝请求（内容安全限制）",
		},
		{
			name:         "invalid_model",
			contentType:  "application/json",
			body:         `{"error":{"code":"model_not_found","message":"The model '` + secretBody + `' does not exist"}}`,
			wantCT:       "json",
			wantCategory: "invalid_model",
			wantParam:    "model",
			wantLabel:    "网关拒绝请求（模型标识无效或缺失）",
		},
		{
			name:         "invalid_messages_system_role",
			contentType:  "application/json",
			body:         `{"error":{"param":"messages","message":"system role not supported ` + secretBody + `"}}`,
			wantCT:       "json",
			wantCategory: "invalid_messages",
			wantParam:    "messages",
			wantLabel:    "网关拒绝请求（消息结构或角色不受支持）",
		},
		{
			name:         "request_too_large",
			contentType:  "application/json",
			body:         `{"error":{"code":"request_too_large","message":"Request body too large ` + secretBody + `"}}`,
			wantCT:       "json",
			wantCategory: "request_too_large",
			wantLabel:    "网关拒绝请求（请求体过大）",
		},
		{
			name:         "malformed_json",
			contentType:  "application/json",
			body:         `{"error":{"type":"invalid_request_error","message":"We could not parse the JSON body: invalid control character ` + secretBody + `"}}`,
			wantCT:       "json",
			wantCategory: "malformed_json",
			wantLabel:    "网关拒绝请求（请求格式无效）",
		},
		{
			name:         "quota_or_billing",
			contentType:  "application/json",
			body:         `{"error":{"code":"insufficient_quota","message":"You exceeded your current quota ` + secretBody + `"}}`,
			wantCT:       "json",
			wantCategory: "quota_or_billing",
			wantLabel:    "网关拒绝请求（额度或配额不足）",
		},
		{
			name:         "auth_error",
			contentType:  "application/json",
			body:         `{"error":{"code":"invalid_api_key","message":"Incorrect API key ` + secretKey + `"}}`,
			wantCT:       "json",
			wantCategory: "auth_error",
			wantLabel:    "网关拒绝请求（鉴权或密钥参数无效）",
		},
		{
			name:         "gateway_non_json_html",
			contentType:  "text/html",
			body:         `<html><head><title>400 Bad Request</title></head><body>nginx ` + secretBody + `</body></html>`,
			wantCT:       "html",
			wantCategory: "gateway_non_json",
			wantLabel:    "网关拒绝请求（非 JSON 错误响应）",
		},
		{
			name:         "gateway_non_json_text",
			contentType:  "text/plain; charset=utf-8",
			body:         `400 Bad Request: ` + secretBody,
			wantCT:       "text",
			wantCategory: "gateway_non_json",
			wantLabel:    "网关拒绝请求（非 JSON 错误响应）",
		},
		{
			name:         "gateway_non_json_other_binary",
			contentType:  "application/octet-stream",
			body:         "\x00\x01\x02" + secretBody,
			wantCT:       "other",
			wantCategory: "gateway_non_json",
			wantLabel:    "网关拒绝请求（非 JSON 错误响应）",
		},
		{
			name:         "empty_error_body",
			contentType:  "application/json",
			body:         "   \r\n",
			wantCT:       "empty",
			wantCategory: "empty_error_body",
			wantLabel:    "网关拒绝请求（空错误响应）",
		},
		{
			name:         "unknown_keeps_default_message",
			contentType:  "application/json",
			body:         `{"error":{"code":"mystery_vendor_code","message":"opaque error ` + secretBody + `"}}`,
			wantCT:       "json",
			wantCategory: "unknown",
			wantParam:    "",
			wantLabel:    "网关拒绝请求",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if tc.contentType != "" {
					w.Header().Set("Content-Type", tc.contentType)
				}
				w.WriteHeader(http.StatusBadRequest)
				_, _ = io.WriteString(w, tc.body)
			}))
			defer gateway.Close()

			s := &Server{runtime: newRuntimeLog(t.TempDir()), key: make([]byte, 32)}
			a := &modelActivity{capture: true}
			ctx := context.WithValue(
				withTrace(context.Background(), traceInfo{request: uid(), operation: uid(), kind: contractRuleJob, stage: "contract_rules", group: 1, groups: 1}),
				modelActivityKey{}, a,
			)
			model := textModelForRun(s.composeModel("team", Entity{}, M{
				"url": gateway.URL + "/" + secretBody + "/chat/completions", "model_id": secretBody,
				"api_key": secretKey, "context_window": 32768, "text_protocol": textStream, "max_retries": 2,
			}))
			_, err := s.requestChat(ctx, "team", model, []M{
				{"role": "system", "content": "system " + secretBody},
				{"role": "user", "content": "user " + secretBody},
			}, chatOptions{wantJSON: true, frozenSystem: true, retries: 2})
			if !errors.Is(err, modelError{400}) {
				t.Fatalf("expected modelError{400}, got %v", err)
			}
			rows := readEvents(t, s.runtime)
			serialized := pack(rows) + pack(a.issues) + err.Error()
			if strings.Contains(serialized, "private-") || strings.Contains(serialized, secretKey) || strings.Contains(serialized, gateway.URL) {
				t.Fatalf("sensitive text leaked into diagnostics: %s", serialized)
			}
			var attempt M
			for _, row := range rows {
				if row["event"] == "model.attempt" {
					attempt = row
				}
			}
			if attempt == nil || attempt["reason"] != "http_rejected" || attempt["next"] != "stop" ||
				attempt["response_content_type"] != tc.wantCT || attempt["http_error_category"] != tc.wantCategory ||
				str(attempt, "rejected_param") != tc.wantParam || attempt["message"] != tc.wantLabel {
				t.Fatalf("unexpected attempt row: %+v", attempt)
			}
			if tc.wantParam == "" && attempt["rejected_param"] != nil {
				t.Fatalf("expected rejected_param to be omitted, got %v", attempt["rejected_param"])
			}
			if len(a.issues) != 1 || a.issues[0]["http_error_category"] != tc.wantCategory ||
				str(a.issues[0], "rejected_param") != tc.wantParam || a.issues[0]["stage"] != "contract_rules" ||
				a.issues[0]["message"] != tc.wantLabel {
				t.Fatalf("unexpected model_issues: %+v", a.issues)
			}
		})
	}

	t.Run("all_11_allowlisted_params", func(t *testing.T) {
		allowlist := []string{
			"extra_body", "timeout", "stream_options", "enable_thinking", "thinking",
			"response_format", "stream", "temperature", "max_tokens", "messages", "model",
		}
		for _, param := range allowlist {
			body := fmt.Sprintf(`{"detail":[{"loc":["body","%s"],"type":"extra_forbidden","msg":"Extra inputs are not permitted"}]}`, param)
			resp := &http.Response{Header: http.Header{"Content-Type": []string{"application/json"}}}
			ct, cat, gotParam, _ := classifyHTTP400(resp, []byte(body))
			if ct != "json" || cat != "unsupported_param" || gotParam != param {
				t.Fatalf("param=%s got ct=%s cat=%s param=%s", param, ct, cat, gotParam)
			}
		}
		resp := &http.Response{Header: http.Header{"Content-Type": []string{"application/json"}}}
		_, cat, gotParam, _ := classifyHTTP400(resp, []byte(`{"error":{"type":"invalid_request_error","message":"Unrecognized request argument supplied: private_custom_field"}}`))
		if cat != "unsupported_param" || gotParam != "" {
			t.Fatalf("unknown param must be omitted: cat=%s param=%q", cat, gotParam)
		}
	})

	t.Run("standard_json_mode_400_compatibility", func(t *testing.T) {
		var calls atomic.Int32
		gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			if calls.Add(1) == 1 {
				_, _ = io.WriteString(w, `{"error":{"param":"response_format","message":"response_format is not supported `+secretBody+`"}}`)
				return
			}
			_, _ = io.WriteString(w, `{"error":{"code":"data_inspection_failed","message":"blocked `+secretBody+`"}}`)
		}))
		defer gateway.Close()

		s := &Server{runtime: newRuntimeLog(t.TempDir()), key: make([]byte, 32)}
		a := &modelActivity{capture: true}
		ctx := context.WithValue(
			withTrace(context.Background(), traceInfo{request: uid(), operation: uid(), kind: contractRuleJob, stage: "contract_rules", group: 1, groups: 1}),
			modelActivityKey{}, a,
		)
		model := textModelForRun(s.composeModel("team", Entity{}, M{
			"url": gateway.URL, "api_key": secretKey, "model_id": "m",
			"text_protocol": textStandard, "supports_json_mode": true, "max_retries": 1,
		}))
		_, err := s.chat(ctx, "team", model, []M{{"role": "user", "content": secretBody}}, true)
		if !errors.Is(err, modelError{400}) || calls.Load() != 2 {
			t.Fatalf("expected downgrade then stop: calls=%d err=%v", calls.Load(), err)
		}
		var attempts []M
		for _, row := range readEvents(t, s.runtime) {
			if row["event"] == "model.attempt" {
				attempts = append(attempts, row)
			}
		}
		if len(attempts) != 2 {
			t.Fatalf("expected 2 attempts, got %d", len(attempts))
		}
		if attempts[0]["reason"] != "json_mode_400" || attempts[0]["next"] != "without_json_mode" ||
			attempts[0]["http_error_category"] != "unsupported_param" || attempts[0]["rejected_param"] != "response_format" {
			t.Fatalf("unexpected first attempt: %+v", attempts[0])
		}
		if attempts[1]["reason"] != "http_rejected" || attempts[1]["next"] != "stop" ||
			attempts[1]["http_error_category"] != "content_policy" || attempts[1]["retry_of_reason"] != "json_mode_400" {
			t.Fatalf("unexpected second attempt: %+v", attempts[1])
		}
		if strings.Contains(pack(attempts)+pack(a.issues), "private-") {
			t.Fatal("leaked secret in json_mode_400 diagnostics")
		}
	})
}

func TestTestModelVsContractGroupPayloadParity(t *testing.T) {
	t.Setenv("AUDIT_DEFAULT_TEXT_PROTOCOL", "")
	for _, proto := range []string{textStream, textStandard} {
		t.Run(proto, func(t *testing.T) {
			type captured struct {
				headers http.Header
				body    M
			}
			var got []captured
			gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body M
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Errorf("decode request: %v", err)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				got = append(got, captured{headers: r.Header.Clone(), body: body})
				if flag(body, "stream") {
					w.Header().Set("Content-Type", "text/event-stream")
					_, _ = io.WriteString(w, sseContent(`{"ok":true,"items":[]}`)+sseLine(M{}, "stop")+sseDone)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"{\"ok\":true,\"items\":[]}"},"finish_reason":"stop"}]}`)
			}))
			defer gateway.Close()

			s := &Server{runtime: newRuntimeLog(t.TempDir()), key: make([]byte, 32)}
			cfgID := uid()
			storedBody := s.composeModel("team", Entity{}, M{
				"base_url": gateway.URL + "/v1", "api_key": "fixture-secret", "model_id": "fixture-model",
				"context_window": 32768, "max_tokens": 4096, "temperature": 0.0,
				"supports_json_mode": true, "text_protocol": proto, "max_retries": 1, "max_concurrency": 2,
			})
			savedEntity := Entity{ID: cfgID, Name: "测试模型", Body: pack(storedBody)}

			// 1) testSavedModel + runModelTest
			savedRes := s.runModelTest(context.Background(), "team", testSavedModel(savedEntity))
			if !flag(savedRes, "ok") || !flag(savedRes, "json_ok") {
				t.Fatalf("testSavedModel failed: %+v", savedRes)
			}
			// 2) testModelForm (with saved entity) + runModelTest
			formRes := s.runModelTest(context.Background(), "team", s.testModelForm("team", savedEntity, M{"config_id": cfgID}))
			if !flag(formRes, "ok") || !flag(formRes, "json_ok") {
				t.Fatalf("testModelForm failed: %+v", formRes)
			}
			// 3) contractGroupReader.read with the same frozen model snapshot
			contractModel := textModelForRun(testSavedModel(savedEntity))
			reader := contractGroupReader{
				server: s, owner: "team", model: contractModel,
				prompt: "提取合同条款协议。", base: []M{{"id": "p1"}},
				lookup: []M{{"target": 1, "title": "巡检", "standard": "按月巡检"}},
				save:   func(string, M) {},
			}
			groupCtx := withTrace(context.Background(), traceInfo{request: uid(), operation: uid(), kind: contractRuleJob, stage: "contract_rules", group: 1, groups: 1})
			if _, err := reader.read(groupCtx, []passage{{file: M{"id": "f1"}, seg: M{"id": "s1", "locator_label": "第 1 页"}, text: "乙方按月巡检并提交报告。\x07"}}, "", 1); err != nil {
				t.Fatalf("contractGroupReader failed: %v", err)
			}

			if len(got) != 3 {
				t.Fatalf("expected 3 requests, got %d", len(got))
			}
			testReq, contractReq := got[0], got[2]
			if testReq.headers.Get("Content-Type") != contractReq.headers.Get("Content-Type") ||
				testReq.headers.Get("Authorization") != contractReq.headers.Get("Authorization") {
				t.Fatal("headers differ between testModel and contractGroupReader")
			}

			keysOf := func(m M) string {
				cp := merge(M{}, m)
				delete(cp, "messages")
				return pack(cp)
			}
			if keysOf(testReq.body) != keysOf(contractReq.body) {
				t.Fatalf("non-message payload mismatch:\ntest=%s\ncontract=%s", keysOf(testReq.body), keysOf(contractReq.body))
			}

			events := readEvents(t, s.runtime)
			var queues, starts []M
			for _, ev := range events {
				switch ev["event"] {
				case "model.queue":
					queues = append(queues, ev)
				case "model.start":
					starts = append(starts, ev)
				}
			}
			if len(queues) != 3 || len(starts) != 3 {
				t.Fatalf("expected 3 queues and 3 starts, got %d/%d", len(queues), len(starts))
			}
			wantMaxTokens := 4096
			if proto == textStream {
				wantMaxTokens = 16384
			}
			for i, q := range queues {
				if str(q, "config_id") != cfgID || num(q, "context_window", 0) != 32768 ||
					num(q, "max_tokens", 0) != wantMaxTokens || str(q, "text_protocol") != proto || !flag(q, "has_model_id") {
					t.Fatalf("queue[%d] metadata mismatch: %+v", i, q)
				}
			}
			testStart, contractStart := starts[0], starts[2]
			if num(testStart, "max_tokens", 0) != wantMaxTokens || num(contractStart, "max_tokens", 0) != wantMaxTokens ||
				num(testStart, "context_window", 0) != 32768 || num(contractStart, "context_window", 0) != 32768 {
				t.Fatalf("start missing max_tokens/context_window: test=%+v contract=%+v", testStart, contractStart)
			}
			if !flag(contractStart, "has_control_chars") || flag(testStart, "has_control_chars") {
				t.Fatalf("control char flag mismatch: test=%v contract=%v", testStart["has_control_chars"], contractStart["has_control_chars"])
			}
			if proto == textStream {
				if testReq.body["response_format"] != nil || testReq.body["temperature"] != nil {
					t.Fatal("stream mode must omit response_format and temperature")
				}
				if num(testStart, "messages_count", 0) != 2 || !flag(testStart, "has_system") ||
					num(contractStart, "messages_count", 0) != 2 || !flag(contractStart, "has_system") ||
					!flag(contractStart, "has_extra_body") || !flag(contractStart, "has_stream_options") || !flag(contractStart, "has_body_timeout") {
					t.Fatalf("unexpected stream start metadata: test=%+v contract=%+v", testStart, contractStart)
				}
			} else {
				if testReq.body["extra_body"] != nil || testReq.body["stream_options"] != nil || testReq.body["timeout"] != nil {
					t.Fatal("standard mode must omit stream extension keys")
				}
				if num(testStart, "messages_count", 0) != 1 || flag(testStart, "has_system") {
					t.Fatalf("standard testModel must log messages_count=1 has_system=false: %+v", testStart)
				}
				if num(contractStart, "messages_count", 0) != 2 || !flag(contractStart, "has_system") ||
					flag(contractStart, "has_extra_body") || flag(contractStart, "has_stream_options") || flag(contractStart, "has_body_timeout") {
					t.Fatalf("standard contract_rules must log messages_count=2 has_system=true: %+v", contractStart)
				}
			}
		})
	}
}

func TestTestModelPassesButContractGroupReturns400Scenarios(t *testing.T) {
	t.Setenv("AUDIT_DEFAULT_TEXT_PROTOCOL", "")

	runScenario := func(t *testing.T, proto string, contractText string, handler http.HandlerFunc) (M, error, []M, []M) {
		t.Helper()
		gateway := httptest.NewServer(handler)
		defer gateway.Close()

		s := &Server{runtime: newRuntimeLog(t.TempDir()), key: make([]byte, 32)}
		cfgID := uid()
		stored := s.composeModel("team", Entity{}, M{
			"base_url": gateway.URL + "/v1", "api_key": "sk-private-key", "model_id": "fixture-model",
			"context_window": 32768, "max_tokens": 4096, "text_protocol": proto,
			"supports_json_mode": false, "max_retries": 1,
		})
		saved := Entity{ID: cfgID, Body: pack(stored)}
		testOut := s.runModelTest(context.Background(), "team", testSavedModel(saved))

		act := &modelActivity{capture: true}
		ctx := context.WithValue(
			withTrace(context.Background(), traceInfo{request: uid(), operation: uid(), kind: contractRuleJob, stage: "contract_rules", group: 1, groups: 1}),
			modelActivityKey{}, act,
		)
		reader := contractGroupReader{
			server: s, owner: "team", model: textModelForRun(testSavedModel(saved)),
			prompt: "请对照提取合同条款。", base: []M{{"id": "p1"}},
			lookup: []M{{"target": 1, "title": "验收", "standard": "按期验收"}},
			save:   func(string, M) {},
		}
		_, err := reader.read(ctx, []passage{{file: M{"id": "f1"}, seg: M{"id": "s1", "locator_label": "第 1 页"}, text: contractText}}, "", 1)
		return testOut, err, readEvents(t, s.runtime), act.issues
	}

	t.Run("context_length_exceeded", func(t *testing.T) {
		testOut, err, rows, issues := runScenario(t, textStream, strings.Repeat("合", 2400), func(w http.ResponseWriter, r *http.Request) {
			var req M
			_ = json.NewDecoder(r.Body).Decode(&req)
			promptTokens := len(pack(req["messages"])) / 2
			if promptTokens+num(req, "max_tokens", 0) > 18000 {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusBadRequest)
				_, _ = io.WriteString(w, `{"error":{"code":"context_length_exceeded","message":"This model's maximum context length is 18000 tokens. private-overflow"}}`)
				return
			}
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, sseContent(`{"ok":true}`)+sseLine(M{}, "stop")+sseDone)
		})
		if !flag(testOut, "ok") || !errors.Is(err, modelError{400}) {
			t.Fatalf("expected test ok and contract 400: test=%+v err=%v", testOut, err)
		}
		lastAttempt := rows[len(rows)-1]
		if lastAttempt["http_error_category"] != "context_length" || num(lastAttempt, "max_tokens", 0) != 16384 ||
			num(lastAttempt, "context_window", 0) != 32768 || num(lastAttempt, "user_chars", 0) <= 1000 {
			t.Fatalf("unexpected context_length diagnostics: %+v", lastAttempt)
		}
		if len(issues) != 1 || issues[0]["http_error_category"] != "context_length" || num(issues[0], "max_tokens", 0) != 16384 || !flag(issues[0], "stream") {
			t.Fatalf("unexpected issues: %+v", issues)
		}
		if strings.Contains(pack(rows)+pack(issues), "private-") {
			t.Fatal("leaked private error")
		}
	})

	t.Run("content_policy_blocked", func(t *testing.T) {
		testOut, err, rows, issues := runScenario(t, textStream, "本合同包含 SYNTHETIC_POLICY_TRIGGER 条款。", func(w http.ResponseWriter, r *http.Request) {
			raw, _ := io.ReadAll(r.Body)
			if strings.Contains(string(raw), "SYNTHETIC_POLICY_TRIGGER") {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusBadRequest)
				_, _ = io.WriteString(w, `{"error":{"code":"data_inspection_failed","message":"private-blocked"}}`)
				return
			}
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, sseContent(`{"ok":true}`)+sseLine(M{}, "stop")+sseDone)
		})
		if !flag(testOut, "ok") || !errors.Is(err, modelError{400}) {
			t.Fatalf("expected test ok and contract 400: test=%+v err=%v", testOut, err)
		}
		if len(issues) != 1 || issues[0]["http_error_category"] != "content_policy" {
			t.Fatalf("expected content_policy issue: %+v", issues)
		}
		if strings.Contains(pack(rows)+pack(issues), "private-blocked") {
			t.Fatal("leaked upstream policy message")
		}
	})

	t.Run("standard_rejects_system_role", func(t *testing.T) {
		testOut, err, rows, issues := runScenario(t, textStandard, "普通合同正文。", func(w http.ResponseWriter, r *http.Request) {
			var req M
			_ = json.NewDecoder(r.Body).Decode(&req)
			for _, msg := range maps(req["messages"]) {
				if str(msg, "role") == "system" {
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(http.StatusBadRequest)
					_, _ = io.WriteString(w, `{"error":{"param":"messages","message":"system role not supported private-sys"}}`)
					return
				}
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"{\"ok\":true}"},"finish_reason":"stop"}]}`)
		})
		if !flag(testOut, "ok") || !errors.Is(err, modelError{400}) {
			t.Fatalf("expected standard test ok and contract 400: test=%+v err=%v", testOut, err)
		}
		lastAttempt := rows[len(rows)-1]
		if lastAttempt["http_error_category"] != "invalid_messages" || lastAttempt["rejected_param"] != "messages" || !flag(lastAttempt, "has_system") {
			t.Fatalf("unexpected invalid_messages attempt: %+v", lastAttempt)
		}
		if len(issues) != 1 || issues[0]["http_error_category"] != "invalid_messages" || issues[0]["rejected_param"] != "messages" {
			t.Fatalf("unexpected issues: %+v", issues)
		}
	})

	t.Run("strict_gateway_rejects_extra_body", func(t *testing.T) {
		_, err, rows, issues := runScenario(t, textStream, "合同正文。", func(w http.ResponseWriter, r *http.Request) {
			var req M
			_ = json.NewDecoder(r.Body).Decode(&req)
			if req["extra_body"] != nil {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusBadRequest)
				_, _ = io.WriteString(w, `{"detail":[{"loc":["body","extra_body"],"type":"extra_forbidden","msg":"Extra inputs are not permitted"}]}`)
				return
			}
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, sseContent(`{"ok":true}`)+sseLine(M{}, "stop")+sseDone)
		})
		if !errors.Is(err, modelError{400}) {
			t.Fatalf("expected 400 error, got %v", err)
		}
		lastAttempt := rows[len(rows)-1]
		if lastAttempt["http_error_category"] != "unsupported_param" || lastAttempt["rejected_param"] != "extra_body" || !flag(lastAttempt, "has_extra_body") {
			t.Fatalf("unexpected unsupported_param attempt: %+v", lastAttempt)
		}
		if len(issues) != 1 || issues[0]["http_error_category"] != "unsupported_param" || issues[0]["rejected_param"] != "extra_body" {
			t.Fatalf("unexpected issues: %+v", issues)
		}
	})
}

func TestContractFingerprintAndVisionIsolation(t *testing.T) {
	file := M{"id": "f1", "revision_id": "r1", "parse_version_id": "p1"}
	baseModelCfg := M{
		"id": uid(), "model_id": "m1", "base_url": "https://gateway.invalid/v1",
		"temperature": 0.0, "max_tokens": 4096, "context_window": 32768,
		"text_protocol": textStandard, "supports_json_mode": true,
	}
	fpTrue := contractTaskFingerprint(file, []string{"v1"}, baseModelCfg, M{"system_prompt": "p"}, nil)
	fpFalse := contractTaskFingerprint(file, []string{"v1"}, merge(merge(M{}, baseModelCfg), M{"supports_json_mode": false}), M{"system_prompt": "p"}, nil)
	if fpTrue == fpFalse {
		t.Fatal("supports_json_mode change must invalidate contract task fingerprint")
	}

	streamCfg := M{"context_window": 16000, "max_tokens": 4000, "text_protocol": textStream}
	stdCfg := M{"context_window": 16000, "max_tokens": 4000, "text_protocol": textStandard}
	bStream := contractGroupBudget(streamCfg, "系统提示词", []M{{"target": 1, "title": "甲", "standard": "乙"}})
	bStd := contractGroupBudget(stdCfg, "系统提示词", []M{{"target": 1, "title": "甲", "standard": "乙"}})
	if bStream >= bStd {
		t.Fatalf("stream budget (%d) should deduct output_format instruction relative to standard (%d)", bStream, bStd)
	}

	var gotBody M
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, `{"error":{"code":"request_too_large","message":"image too large private-vision"}}`)
	}))
	defer gateway.Close()

	s := &Server{runtime: newRuntimeLog(t.TempDir()), key: make([]byte, 32)}
	uploadAct := &modelActivity{capture: false}
	ctx := context.WithValue(
		withTrace(context.Background(), traceInfo{request: uid(), operation: uid(), kind: "upload"}),
		modelActivityKey{}, uploadAct,
	)
	visionModel := M{
		"id": uid(), "url": gateway.URL, "model_id": "vl-model",
		"text_protocol": textStream, "supports_json_mode": true,
		"max_tokens": 2048, "context_window": 16000, "max_retries": 0,
	}
	res := s.transcribeVision(ctx, "team", visionModel, []byte("png-bytes"), M{"page": 4})
	if res.complete || res.reason == "" {
		t.Fatalf("expected vision failure, got %+v", res)
	}
	if gotBody["stream"] != nil || gotBody["response_format"] != nil || gotBody["extra_body"] != nil {
		t.Fatalf("vision request must stay non-streaming without response_format: %+v", gotBody)
	}
	rows := readEvents(t, s.runtime)
	if strings.Contains(pack(rows), "private-vision") {
		t.Fatal("leaked private vision error")
	}
	var attempt M
	for _, row := range rows {
		if row["event"] == "model.attempt" {
			attempt = row
		}
	}
	if attempt == nil || attempt["stage"] != "vision" || num(attempt, "page", 0) != 4 ||
		flag(attempt, "stream") || flag(attempt, "json_mode") || !flag(attempt, "has_image") ||
		attempt["http_error_category"] != "request_too_large" || attempt["response_content_type"] != "json" {
		t.Fatalf("unexpected vision attempt row: %+v", attempt)
	}
	if len(uploadAct.issues) != 0 {
		t.Fatalf("vision upload failures must not write to model_issues: %+v", uploadAct.issues)
	}
}
