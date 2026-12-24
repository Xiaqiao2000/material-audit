package main

import (
	"context"
	"errors"
)

// These numbers refer to the frozen report and the physical rows owned by
// this batch. Neither table names nor repeated context rows are identifiers.
type tableTrace struct {
	index, batch, batches int
	rowStart, rowEnd      int
}

func (t tableTrace) fields(out M) {
	if t.index == 0 {
		return
	}
	out["table_index"] = t.index
	if t.batches > 0 {
		out["table_batches"] = t.batches
	}
	if t.batch > 0 {
		out["table_batch"] = t.batch
	}
	if t.rowStart > 0 {
		out["row_start"], out["row_end"] = t.rowStart, t.rowEnd
	}
}

// Wrap the existing issue so validationDetail and safeTableRequestError still
// see exactly the same code, safe label and retry hint.
type tableValidationError struct {
	validationIssue
	unmapped                []int
	batch, rowStart, rowEnd int
}

func (e *tableValidationError) Unwrap() error { return e.validationIssue }

func addTableValidationFields(fields M, err error) {
	var detail *tableValidationError
	if !errors.As(err, &detail) {
		return
	}
	if len(detail.unmapped) > 0 {
		fields["unmapped_count"] = len(detail.unmapped)
		fields["unmapped_columns"] = detail.unmapped[:min(len(detail.unmapped), 32)]
	}
	if detail.batch > 0 {
		fields["table_batch"] = detail.batch
	}
	if detail.rowStart > 0 {
		fields["row_start"], fields["row_end"] = detail.rowStart, detail.rowEnd
	}
}

// No model attempt is made for preflight failures. Conversely a failed join
// must not turn successful model calls into failed attempts or consume retries.
func (s *Server) tableFailure(ctx context.Context, location tableTrace, phase string, err error) {
	if s == nil || location.index == 0 {
		return
	}
	event := "table.skipped"
	if phase == "finalize" {
		event = "table.validation_failed"
	}
	reason, code, message := validationDetail(err)
	if code == "" {
		code = "table_validation_failed"
	}
	fields := M{"phase": phase, "reason": reason, "validation_code": code, "message": message}
	location.fields(fields)
	addTableValidationFields(fields, err)
	s.event(atStage(ctx, "table_mapping"), event, "warn", fields)
}
