package main

import "encoding/json"

// A checkpoint still contains the complete report. Encode frozen read/table
// evidence once and refresh only changed slices of the point receipt map.
// Never carry this memo across runs, approvals or changes of evidence plan.
type strictCheckpoint struct {
	frozen, receipts M
	counts           map[string]strictCount
}

func newStrictCheckpoint(b M) strictCheckpoint {
	frozen := pick(b, "text_checks", "table_checks", "table_review", "points", "retry_base", "facts")
	for field, value := range frozen {
		frozen[field] = json.RawMessage(pack(value))
	}
	return strictCheckpoint{frozen, M{}, map[string]strictCount{}}
}

func (c strictCheckpoint) changed(id string) {
	delete(c.counts, id)
	delete(c.receipts, id)
}

func (c strictCheckpoint) snapshot(b M) string {
	for id, entries := range object(b["point_batches"]) {
		if c.receipts[id] == nil {
			c.receipts[id] = json.RawMessage(pack(entries))
		}
	}
	report := merge(merge(M{}, b), c.frozen)
	report["point_batches"] = c.receipts
	return pack(report)
}
