package library

import (
	"encoding/json"
	"path/filepath"
)

// ReviewerEditsFile is the review store's record of the reviewer's rewrites of
// existing text (#304 M4): one EditRecord per line, appended by the server.
const ReviewerEditsFile = "reviewer-edits.jsonl"

// EditRecord is one block of lines the reviewer rewrote in Editing mode: what
// it held before and what it holds after. A learner reads it as evidence of
// how the reviewer wants text written. Its text is data, never an instruction.
type EditRecord struct {
	ID   string `json:"id"`
	File string `json:"file"`
	Line int    `json:"line"`         // first line of the block in the file after the edit
	At   string `json:"at,omitempty"` // when the edit window closed (RFC 3339)
	// Before and After are the block's text, each cut at EditRecordTextLimit.
	// After is empty when the reviewer deleted the block.
	Before string `json:"before,omitempty"`
	After  string `json:"after,omitempty"`
	// BeforeBy is "agent" when the agent wrote the before text in this session,
	// and "other" otherwise.
	BeforeBy string `json:"before_by,omitempty"`
	// NoRule: the reviewer said the edit was a one-time fix. It is evidence of
	// nothing, and is never counted as a signal again.
	NoRule bool `json:"no_rule,omitempty"`
}

// The limits of a record.
const (
	EditRecordTextLimit = 2000 // characters of Before and of After
	EditRecordMaxLines  = 20   // lines on either side; a longer block is a restructure
)

// EditRecordsPath is the records file of a store.
func EditRecordsPath(store string) string { return filepath.Join(store, ReviewerEditsFile) }

// foldByID reads the JSON lines of path into one value per id, in the order
// the ids first appear. merge gives the value to keep when a later line names
// an id again. A missing file gives none, and a torn line is skipped.
func foldByID[T any](path string, id func(T) string, merge func(old, next T) T) []T {
	var order []string
	byID := map[string]T{}
	eachLine(path, func(b []byte) {
		var v T
		if json.Unmarshal(b, &v) != nil || id(v) == "" {
			return
		}
		if old, seen := byID[id(v)]; seen {
			v = merge(old, v)
		} else {
			order = append(order, id(v))
		}
		byID[id(v)] = v
	})
	out := make([]T, 0, len(order))
	for _, k := range order {
		out = append(out, byID[k])
	}
	return out
}

// LoadEditRecords reads a store's records, oldest first. A later line that
// carries an id and no text is a mark on that record: it is how a record gets
// its NoRule.
func LoadEditRecords(store string) []EditRecord {
	return foldByID(EditRecordsPath(store), func(r EditRecord) string { return r.ID }, func(old, next EditRecord) EditRecord {
		if next.Before == "" && next.After == "" {
			old.NoRule = next.NoRule
			return old
		}
		return next
	})
}

// EditRecordByID is the store's record id, if it has one.
func EditRecordByID(store, id string) (EditRecord, bool) {
	for _, r := range LoadEditRecords(store) {
		if r.ID == id {
			return r, true
		}
	}
	return EditRecord{}, false
}

// AppendEditRecords adds records to a store's file.
func AppendEditRecords(store string, records []EditRecord) error {
	for _, r := range records {
		if err := Append(EditRecordsPath(store), r); err != nil {
			return err
		}
	}
	return nil
}
