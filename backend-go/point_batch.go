package main

import (
	"context"
	"errors"
	"fmt"
)

// A reusable receipt belongs to an exact prompt, frozen model, window and
// source positions. Identical text can occur on different pages or rows.
func pointBatchKey(prompt string, payload M, sources []passage, model M) string {
	positions := make([][]any, len(sources))
	for i, v := range sources {
		positions[i] = []any{v.file["id"], v.file["parse_version_id"], v.seg["id"], v.start}
	}
	settings := pick(model, "id", "model_id", "url", "base_url", "temperature", "max_tokens", "context_window", "supports_json_mode", "text_protocol")
	return digest([]byte(pack([]any{prompt, payload, positions, settings})))
}

// Check both live and cached replies against the actual numbered sources.
// Invalid citations share the gateway retry budget with missing unit checks.
func (s *Server) reviewPointBatch(ctx context.Context, owner string, p M, set evidenceSet, model M, prompt string, payload M, key string, sources []passage, needsContract bool, count int) (M, []byte) {
	point := str(p, "id")
	var row, receipt M
	var checks []byte
	var rejected error
	validate := func(raw string) error {
		row, receipt, checks, rejected = nil, nil, nil, nil
		result, err := jsonObject(raw)
		if err != nil || str(result, "point_id") != point {
			return errors.New("审核点编号不符或回复无法解析")
		}
		if str(result, "batch_id") != str(payload, "batch_id") {
			return errors.New("逐段判定与当前审核批次不符")
		}
		checks, err = checkedClasses(result, count)
		if err != nil {
			return err
		}
		row = checkedModelFinding(p, sources, needsContract, raw)
		if str(row, "verdict") == "incomplete" {
			rejected = errors.New(str(row, "reason"))
			return rejected
		}
		receipt = pick(result, "batch_id", "point_id", "segment_checks", "verdict", "reason", "suggestion", "reason_detail", "suggestion_detail", "citations")
		return nil
	}
	opts := chatOptions{wantJSON: true, retries: num(model, "max_retries", 1)}
	if count > 0 {
		opts.validateResponse = validate
	}
	cached := object(object(set.pointBatches[point])[key])
	if count == 0 || cached == nil || validate(pack(cached)) != nil {
		raw, err := s.requestChat(atStage(ctx, "point_review"), owner, model, []M{{"role": "system", "content": prompt}, {"role": "user", "content": pack(payload)}}, opts)
		if err != nil {
			if err == rejected {
				return row, nil
			}
			return finding(p, "incomplete", "ai", "model_error", fmt.Sprintf("第 %d/%d 批未完成，%s", num(payload, "batch", 1), num(payload, "batches", 1), err.Error()), "检查模型返回的逐段判定或网关状态后局部重跑。", nil), nil
		}
		if count == 0 {
			return checkedModelFinding(p, sources, needsContract, raw), nil
		}
	}
	if set.saveBatch != nil && !set.saveBatch(point, key, receipt) {
		return finding(p, "incomplete", "ai", "cancelled", "核验已停止。", "请重新核验。", nil), nil
	}
	return row, checks
}
