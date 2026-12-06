package review

import (
	"os"
	"strings"
	"testing"
	"time"
)

const acceptDoc = "one\ntwo\nthree\nfour\n"

// acceptHarness is a review of doc.md holding acceptDoc and the suggestions sgs,
// with the editor closed.
func acceptHarness(t *testing.T, sgs ...Suggestion) (*settleHarness, PrereviewState) {
	t.Helper()
	h, state := turnHarness(t, time.Hour, time.Hour)
	h.c.setEditing(&state, false)
	if err := os.WriteFile(h.doc, []byte(acceptDoc), 0o644); err != nil {
		t.Fatal(err)
	}
	rows := make([]any, len(sgs))
	for i := range sgs {
		sgs[i].File, sgs[i].Side = "doc.md", "new"
		rows[i] = sgs[i]
	}
	if err := AppendJSONL(SuggestionPath(h.c.CSVPath), rows...); err != nil {
		t.Fatal(err)
	}
	h.c.reloadLiveDiff(&state)
	h.c.applySuggestions(&state)
	if len(state.Suggestions) != len(sgs) {
		t.Fatalf("loaded %d suggestions, want %d", len(state.Suggestions), len(sgs))
	}
	return h, state
}

func (h *settleHarness) docText() string {
	h.t.Helper()
	b, err := os.ReadFile(h.doc)
	if err != nil {
		h.t.Fatal(err)
	}
	return string(b)
}

// lastFilesChanged returns the newest files_changed event with cause.
func (h *settleHarness) lastFilesChanged(cause string) *StreamEvent {
	evs := h.events()
	for i := len(evs) - 1; i >= 0; i-- {
		if evs[i].Event == "files_changed" && evs[i].Cause == cause {
			return &evs[i]
		}
	}
	return nil
}

// Accept on lines that still hold the original text writes the file and
// records the suggestion as applied by prereview. Revert puts the text back.
func TestAccept_WritesTheFile(t *testing.T) {
	h, state := acceptHarness(t, Suggestion{ID: "s1", FromLine: 2, ToLine: 2, OriginalText: "two", ProposedText: "TWO\nand a half"})
	state, err := h.c.AcceptSuggestion(state, decisionCtx("acceptSuggestion", "s1"))
	if err != nil {
		t.Fatal(err)
	}
	if got, want := h.docText(), "one\nTWO\nand a half\nthree\nfour\n"; got != want {
		t.Fatalf("file after Accept = %q, want %q", got, want)
	}
	if !state.Applied["s1"] || state.DecisionsBySuggestion()["s1"].Verdict != verdictAccept {
		t.Fatalf("after Accept: applied=%v decision=%+v", state.Applied["s1"], state.DecisionsBySuggestion()["s1"])
	}
	marks, _ := os.ReadFile(AppliedPath(h.c.CSVPath))
	if !strings.Contains(string(marks), `"by":"prereview"`) {
		t.Fatalf("applied.jsonl does not say who applied it: %s", marks)
	}
	ev := h.lastFilesChanged(FilesChangedAccept)
	if ev == nil || len(ev.Files) != 1 || ev.Files[0] != "doc.md" || len(ev.Ranges["doc.md"]) != 1 || ev.Ranges["doc.md"][0] != [2]int{2, 3} {
		t.Fatalf("files_changed for the accept = %+v", ev)
	}

	state, err = h.c.RequestRevert(state, decisionCtx("requestRevert", "s1"))
	if err != nil {
		t.Fatal(err)
	}
	if got := h.docText(); got != acceptDoc {
		t.Fatalf("file after Revert = %q, want the original", got)
	}
	if state.Applied["s1"] || state.DecisionsBySuggestion()["s1"].Verdict != "" {
		t.Fatalf("after Revert: applied=%v decision=%+v, want undecided", state.Applied["s1"], state.DecisionsBySuggestion()["s1"])
	}
	if ev := h.lastFilesChanged(FilesChangedRevert); ev == nil || ev.Ranges["doc.md"][0] != [2]int{2, 2} {
		t.Fatalf("files_changed for the revert = %+v", ev)
	}
}

// The agent is never handed a suggestion that prereview applied: no snapshot
// carries an accept for it, and the files_changed event names the lines.
func TestStream_AppliedByPrereview(t *testing.T) {
	h, state := acceptHarness(t, Suggestion{ID: "s1", FromLine: 3, ToLine: 3, OriginalText: "three", ProposedText: "3"})
	if _, err := h.c.AcceptSuggestion(state, decisionCtx("acceptSuggestion", "s1")); err != nil {
		t.Fatal(err)
	}
	h.waitFor("the files_changed event", 2*time.Second, func() bool { return h.lastFilesChanged(FilesChangedAccept) != nil })
	time.Sleep(5 * emitDebounce) // a snapshot the accept scheduled would be out by now
	for _, ev := range h.events() {
		if ev.Suggestions == nil {
			continue
		}
		for _, d := range *ev.Suggestions {
			if d.ID == "s1" {
				t.Fatalf("a snapshot handed the agent a suggestion prereview applied: %+v", d)
			}
		}
	}
}

// A changed line, or an agent at work, leaves the write to the agent: the
// decision is recorded and the file is untouched.
func TestAccept_FallsBackToTheAgent(t *testing.T) {
	t.Run("the text changed", func(t *testing.T) {
		h, state := acceptHarness(t, Suggestion{ID: "s1", FromLine: 2, ToLine: 2, OriginalText: "2", ProposedText: "TWO"})
		state, _ = h.c.AcceptSuggestion(state, decisionCtx("acceptSuggestion", "s1"))
		if h.docText() != acceptDoc || state.Applied["s1"] || state.DecisionsBySuggestion()["s1"].Verdict != verdictAccept {
			t.Fatalf("file=%q applied=%v decision=%+v", h.docText(), state.Applied["s1"], state.DecisionsBySuggestion()["s1"])
		}
	})
	t.Run("the agent has the turn", func(t *testing.T) {
		h, state := acceptHarness(t, Suggestion{ID: "s1", FromLine: 2, ToLine: 2, OriginalText: "two", ProposedText: "TWO"})
		h.lockForBatch()
		state, _ = h.c.AcceptSuggestion(state, decisionCtx("acceptSuggestion", "s1"))
		if h.docText() != acceptDoc || state.Applied["s1"] || state.DecisionsBySuggestion()["s1"].Verdict != verdictAccept {
			t.Fatalf("file=%q applied=%v decision=%+v", h.docText(), state.Applied["s1"], state.DecisionsBySuggestion()["s1"])
		}
	})
}

// A group is written whole or not at all: half of a rename is worse than none.
func TestRipple_AllOrNone(t *testing.T) {
	group := func(second string) []Suggestion {
		return []Suggestion{
			{ID: "r1", For: "c1", FromLine: 1, ToLine: 1, OriginalText: "one", ProposedText: "1\n1b"},
			{ID: "r2", For: "c1", FromLine: 3, ToLine: 3, OriginalText: second, ProposedText: "3"},
		}
	}
	t.Run("one member does not match", func(t *testing.T) {
		h, state := acceptHarness(t, group("not three")...)
		state, _ = h.c.AcceptRipple(state, rippleCtx("acceptRipple", "c1"))
		d := state.DecisionsBySuggestion()
		if h.docText() != acceptDoc || len(state.Applied) != 0 || d["r1"].Verdict != verdictAccept || d["r2"].Verdict != verdictAccept {
			t.Fatalf("file=%q applied=%v decisions=%+v: want no write, both left to the agent", h.docText(), state.Applied, d)
		}
	})
	t.Run("every member matches", func(t *testing.T) {
		h, state := acceptHarness(t, group("three")...)
		state, _ = h.c.AcceptRipple(state, rippleCtx("acceptRipple", "c1"))
		if got, want := h.docText(), "1\n1b\ntwo\n3\nfour\n"; got != want {
			t.Fatalf("file = %q, want %q", got, want)
		}
		if !state.Applied["r1"] || !state.Applied["r2"] {
			t.Fatalf("applied = %v", state.Applied)
		}
		// The second range is where the line sits after the first grew by one.
		if ev := h.lastFilesChanged(FilesChangedAccept); ev == nil || len(ev.Ranges["doc.md"]) != 2 || ev.Ranges["doc.md"][1] != [2]int{4, 4} {
			t.Fatalf("files_changed = %+v", ev)
		}
	})
}
