package main

import (
	"context"
	"net/http"
	"time"
)

const (
	textStandard         = "standard"
	textStream           = "stream"
	streamRequestSeconds = 600
	streamTotalLimit     = 900 * time.Second
	streamIdleLimit      = (streamRequestSeconds + 30) * time.Second
)

// Resolve this only when displaying a configured model or freezing a new task.
// Historical task snapshots without a protocol must keep their original path.
func textProtocol(model M) string {
	if mode := str(model, "text_protocol"); mode != "" {
		return mode
	}
	if !capab(model, "supports_text") || fastModel(model) || env("AUDIT_DEFAULT_TEXT_PROTOCOL", "") == textStandard {
		return textStandard
	}
	return textStream
}

func textModelForRun(config M) M {
	model := merge(M{}, config)
	if textProtocol(config) == textStream && capab(config, "supports_text") {
		model["text_protocol"] = textStream
		model["timeout_sec"] = streamRequestSeconds
		model["max_tokens"] = min(16384, num(model, "context_window", 16000)/2)
		model["max_concurrency"] = 1
		model["supports_json_mode"] = false
	} else {
		// Preserve pre-upgrade keys for compatible non-streaming checkpoints.
		delete(model, "text_protocol")
	}
	return model
}

const streamJSONInstruction = "请用一个 ```json 代码块包裹完整 JSON 对象，以单独一行 ``` 结束。代码块外不输出解释或推理。"

func streamMessages(messages []M) []M {
	if len(messages) > 0 && str(messages[0], "role") == "system" {
		return withReviewHint(messages, streamJSONInstruction)
	}
	return append([]M{{"role": "system", "content": streamJSONInstruction}}, messages...)
}

func chatPayload(model M, messages []M, opts chatOptions, streaming bool) M {
	payload := M{"messages": messages, "max_tokens": model["max_tokens"]}
	if id := str(model, "model_id"); id != "" {
		payload["model"] = id
	}
	if streaming {
		payload["extra_body"] = M{"enable_thinking": true}
		payload["stream"] = true
		payload["stream_options"] = M{"include_usage": true}
		payload["timeout"] = streamRequestSeconds
		return payload
	}
	payload["temperature"] = model["temperature"]
	if opts.fast {
		payload["thinking"] = M{"type": "disabled"}
	}
	if opts.wantJSON && flag(model, "supports_json_mode") {
		payload["response_format"] = M{"type": "json_object"}
	}
	return payload
}

// Apply one absolute deadline and a separate inactivity timer to each stream.
// Cancelling its own child context interrupts a blocked Client.Do or Body.Read.
func streamRequest(req *http.Request, idle time.Duration) (*http.Request, *time.Timer, func()) {
	ctx, cancel := context.WithCancelCause(req.Context())
	timer := time.AfterFunc(idle, func() { cancel(errStreamIdle) })
	return req.WithContext(ctx), timer, func() { timer.Stop(); cancel(nil) }
}
