package library

import (
	"bufio"
	"encoding/json"
	"os"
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

// EditRecordsPath is the records file of the store at dir.
func EditRecordsPath(store string) string { return filepath.Join(store, ReviewerEditsFile) }

// LoadEditRecords reads a store's records, oldest first. A later line for an
// id replaces an earlier one, which is how a record gets its NoRule mark. A
// missing file gives none, and a torn line is skipped.
func LoadEditRecords(store string) []EditRecord {
	f, err := os.Open(EditRecordsPath(store))
	if err != nil {
		return nil
	}
	defer f.Close()
	var order []string
	byID := map[string]EditRecord{}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for sc.Scan() {
		var r EditRecord
		if err := json.Unmarshal(sc.Bytes(), &r); err != nil || r.ID == "" {
			continue
		}
		if old, seen := byID[r.ID]; seen {
			// A mark line carries the id and the mark alone: keep the texts.
			if r.Before == "" && r.After == "" {
				old.NoRule = r.NoRule
				r = old
			}
		} else {
			order = append(order, r.ID)
		}
		byID[r.ID] = r
	}
	out := make([]EditRecord, 0, len(order))
	for _, id := range order {
		out = append(out, byID[id])
	}
	return out
}

// AppendEditRecords adds records to a store's file.
func AppendEditRecords(store string, records []EditRecord) error {
	if len(records) == 0 {
		return nil
	}
	f, err := os.OpenFile(EditRecordsPath(store), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	w := bufio.NewWriter(f)
	for _, r := range records {
		line, err := json.Marshal(r)
		if err != nil {
			return err
		}
		w.Write(line)
		w.WriteByte('\n')
	}
	if err := w.Flush(); err != nil {
		return err
	}
	return f.Close()
}
