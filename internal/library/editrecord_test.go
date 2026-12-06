package library

import (
	"fmt"
	"strings"
	"testing"
)

// An edit record resolves as evidence, with its text on both sides. A made-up
// id is refused, and so is a record the reviewer called a one-time fix.
func TestEvidence_ResolveEdit(t *testing.T) {
	store := t.TempDir()
	recs := []EditRecord{
		{ID: "e-1-1", File: "docs/usage.md", Line: 12, At: "2026-12-06T10:00:00Z", Before: "Run it in order to start.", After: "Run it to start.", BeforeBy: "agent"},
		{ID: "e-1-2", File: "docs/usage.md", Line: 20, Before: "v1.2", After: "v1.3"},
	}
	if err := AppendEditRecords(store, recs); err != nil {
		t.Fatal(err)
	}
	ev, err := Resolve(store + ":e-1-1")
	if err != nil {
		t.Fatal(err)
	}
	if ev.Kind != EvidenceEdit || ev.File != "docs/usage.md" || ev.Line != 12 || ev.Before != "Run it in order to start." || ev.After != "Run it to start." ||
		!strings.Contains(ev.Quote, "→") {
		t.Fatalf("evidence: %+v", ev)
	}
	if _, err := Resolve(store + ":e-9-9"); err == nil {
		t.Fatal("a made-up edit id resolved")
	}
	// The reviewer marks the second one a one-time fix: a line with the id and the mark.
	if err := AppendEditRecords(store, []EditRecord{{ID: "e-1-2", NoRule: true}}); err != nil {
		t.Fatal(err)
	}
	if _, err := Resolve(store + ":e-1-2"); err == nil || !strings.Contains(err.Error(), "one-time fix") {
		t.Fatalf("a one-time fix resolved, or the reason is missing: %v", err)
	}
	if got := LoadEditRecords(store); len(got) != 2 || !got[1].NoRule || got[1].Before != "v1.2" {
		t.Fatalf("records after the mark: %+v, want two, the second marked and with its text", got)
	}
}

// Five rewrites and no comment are five signals: enough for a learning job. A
// one-time fix is not counted.
func TestExtract_EditSignalsCount(t *testing.T) {
	store := t.TempDir()
	var recs []EditRecord
	for i := 1; i <= 5; i++ {
		recs = append(recs, EditRecord{ID: fmt.Sprintf("e-1-%d", i), File: "a.md", Line: i, Before: "in order to", After: "to"})
	}
	if err := AppendEditRecords(store, recs); err != nil {
		t.Fatal(err)
	}
	if n := ReviewerSignals(store); n != 5 {
		t.Fatalf("%d signals from five edit records, want 5", n)
	}
	if err := AppendEditRecords(store, []EditRecord{{ID: "e-1-3", NoRule: true}}); err != nil {
		t.Fatal(err)
	}
	if n := ReviewerSignals(store); n != 4 {
		t.Fatalf("%d signals after one edit was called a one-time fix, want 4", n)
	}
	if p := ExtractionPrompt(Job{ID: "j1", Stores: []string{store}}, nil); !strings.Contains(p, "reviewer-edits.jsonl") || !strings.Contains(p, "two or more edits with the same pattern") {
		t.Fatal("the learning job does not tell the learner about edit records")
	}
}
