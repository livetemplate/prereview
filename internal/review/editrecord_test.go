package review

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/livetemplate/prereview/csv"
	"github.com/livetemplate/prereview/internal/library"
)

// recordHarness opens doc.md, holding body, in Editing mode on a review with
// no git, and gives the controller and the state.
func recordHarness(t *testing.T, body string) (*PrereviewController, PrereviewState) {
	t.Helper()
	repo := t.TempDir()
	if err := os.WriteFile(filepath.Join(repo, "doc.md"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	store := filepath.Join(repo, ".prereview")
	if err := os.MkdirAll(store, 0o755); err != nil {
		t.Fatal(err)
	}
	csvPath := filepath.Join(store, "comments.csv")
	c := &PrereviewController{RepoPath: repo, NoGit: true, SingleFile: "doc.md", CSVPath: csvPath, CSVWriter: csv.NewWriter(csvPath),
		UIPrefsPath: filepath.Join(repo, "ui-prefs.json")}
	state := PrereviewState{SelectedFile: "doc.md"}
	c.reloadLiveDiff(&state)
	c.setEditing(&state, true)
	t.Cleanup(c.endHold)
	return c, state
}

// editOps applies ops to doc.md as the reviewer's typing.
func editOps(t *testing.T, c *PrereviewController, state PrereviewState, ops ...map[string]any) PrereviewState {
	t.Helper()
	state, err := c.Edit(state, editCtx("doc.md", ops...))
	if err != nil {
		t.Fatal(err)
	}
	return state
}

// closedRecords closes the edit windows and returns the store's records.
func closedRecords(t *testing.T, c *PrereviewController) []library.EditRecord {
	t.Helper()
	c.closeEditWindows()
	return library.LoadEditRecords(filepath.Dir(c.CSVPath))
}

const recordDoc = "# Title\n\nRun it in order to start the review.\n\nThe second paragraph stays.\n"

// A changed sentence gives one record, with the sentence before and after.
func TestEditRecord_RewriteRecorded(t *testing.T) {
	c, state := recordHarness(t, recordDoc)
	// Two steps to the final text: the record holds the ends, not the steps.
	state = editOps(t, c, state, map[string]any{"seq": 1, "set": state.EditIDs[2], "text": "Run it to start the revie"})
	editOps(t, c, state, map[string]any{"seq": 2, "set": state.EditIDs[2], "text": "Run it to start the review."})
	recs := closedRecords(t, c)
	if len(recs) != 1 {
		t.Fatalf("records: %+v, want one", recs)
	}
	r := recs[0]
	if r.File != "doc.md" || r.Line != 3 || r.Before != "Run it in order to start the review." || r.After != "Run it to start the review." ||
		r.BeforeBy != byOther || r.ID == "" || r.At == "" || r.NoRule {
		t.Fatalf("the record: %+v", r)
	}
	// A second close writes nothing more: the window is gone.
	if again := closedRecords(t, c); len(again) != 1 {
		t.Fatalf("a second close wrote more records: %+v", again)
	}
}

// Text typed new is not a rewrite: no record.
func TestEditRecord_NewTextSkipped(t *testing.T) {
	c, state := recordHarness(t, recordDoc)
	editOps(t, c, state, map[string]any{"seq": 1, "after": state.EditIDs[4], "insert": []any{
		map[string]any{"id": "n1", "text": ""}, map[string]any{"id": "n2", "text": "A new paragraph, typed by the reviewer."},
	}})
	if recs := closedRecords(t, c); len(recs) != 0 {
		t.Fatalf("a new paragraph gave records: %+v", recs)
	}
}

// An edit and its undo inside one window leave the text as it was: no record.
func TestEditRecord_UndoInsideWindowSkipped(t *testing.T) {
	c, state := recordHarness(t, recordDoc)
	state = editOps(t, c, state, map[string]any{"seq": 1, "set": state.EditIDs[2], "text": "Changed."})
	editOps(t, c, state, map[string]any{"seq": 2, "set": state.EditIDs[2], "text": "Run it in order to start the review."})
	if recs := closedRecords(t, c); len(recs) != 0 {
		t.Fatalf("an edit that was undone gave records: %+v", recs)
	}
}

// A block the agent also wrote in is not the reviewer's alone: no record.
// The reviewer's rewrite elsewhere in the same window is still recorded.
func TestEditRecord_AgentLinesSkipped(t *testing.T) {
	c, state := recordHarness(t, recordDoc)
	state = editOps(t, c, state, map[string]any{"seq": 1, "set": state.EditIDs[4], "text": "The second paragraph stays, said the reviewer."})
	// The agent rewrites line 3 on disk while it has the turn.
	c.turns.mu.Lock()
	c.turns.turn = turnAgentWorks
	c.turns.mu.Unlock()
	full := filepath.Join(c.RepoPath, "doc.md")
	data, _ := os.ReadFile(full)
	if err := os.WriteFile(full, []byte(strings.Replace(string(data), "in order to", "so as to", 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	c.reloadLiveDiff(&state) // the buffer takes the agent's write
	recs := closedRecords(t, c)
	if len(recs) != 1 || recs[0].Line != 5 || !strings.Contains(recs[0].After, "said the reviewer") {
		t.Fatalf("records: %+v, want the reviewer's rewrite of line 5 alone", recs)
	}
}

// A suggestion the reviewer accepts is written by prereview: no record. The
// decision is evidence already.
func TestEditRecord_AcceptSkipped(t *testing.T) {
	c, state := recordHarness(t, recordDoc)
	// A reviewer edit opens the window; then prereview writes line 3 itself.
	editOps(t, c, state, map[string]any{"seq": 1, "after": state.EditIDs[4], "insert": []any{map[string]any{"id": "n1", "text": "new"}}})
	full := filepath.Join(c.RepoPath, "doc.md")
	if err := c.swapLines([]lineSwap{{file: "doc.md", full: full, from: 3, to: 3, want: "Run it in order to start the review.", text: "Run it to start the review."}}); err != nil {
		t.Fatal(err)
	}
	if recs := closedRecords(t, c); len(recs) != 0 {
		t.Fatalf("an accepted suggestion gave records: %+v", recs)
	}
}

// A rewrite of a line the agent wrote in this session says so.
func TestEditRecord_BeforeByAgent(t *testing.T) {
	c, state := recordHarness(t, recordDoc)
	c.turns.mu.Lock()
	c.turns.turn = turnAgentWorks
	c.turns.mu.Unlock()
	full := filepath.Join(c.RepoPath, "doc.md")
	if err := os.WriteFile(full, []byte(strings.Replace(recordDoc, "The second paragraph stays.", "The agent utilizes this line.", 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	c.reloadLiveDiff(&state)
	c.turns.mu.Lock()
	c.turns.turn = turnIdle
	c.turns.mu.Unlock()
	editOps(t, c, state, map[string]any{"seq": 1, "set": state.EditIDs[4], "text": "The agent uses this line."})
	recs := closedRecords(t, c)
	if len(recs) != 1 || recs[0].BeforeBy != byAgent || recs[0].Before != "The agent utilizes this line." {
		t.Fatalf("records: %+v, want one whose before text is the agent's", recs)
	}
}

// A change of white space alone is no rewrite, and a block over 20 lines is a
// restructure: neither gives a record. A long text is cut.
func TestEditRecord_WhitespaceAndSizeLimits(t *testing.T) {
	var long strings.Builder
	for i := 0; i < 25; i++ {
		long.WriteString("line of the long block\n")
	}
	// An untouched line between the three, so that each is a block of its own.
	c, state := recordHarness(t, "keep  two  spaces\nstays\n"+long.String()+"stays\n"+strings.Repeat("x", 2500)+"\n")
	ops := []map[string]any{{"seq": 1, "set": state.EditIDs[0], "text": "keep two spaces  "}}
	for i := 2; i <= 26; i++ {
		ops = append(ops, map[string]any{"seq": i, "set": state.EditIDs[i], "text": "rewritten"})
	}
	ops = append(ops, map[string]any{"seq": 27, "set": state.EditIDs[28], "text": strings.Repeat("y", 2500)})
	editOps(t, c, state, ops...)
	recs := closedRecords(t, c)
	if len(recs) != 1 || recs[0].Line != 29 {
		t.Fatalf("records: %d (%+v), want the long line alone: not the white-space change, not the 25-line block", len(recs), recs)
	}
	if n := len([]rune(recs[0].Before)); n != library.EditRecordTextLimit || len([]rune(recs[0].After)) != library.EditRecordTextLimit {
		t.Fatalf("before is %d characters, want it cut at %d", n, library.EditRecordTextLimit)
	}
}

// With "Learn from my edits" off, a rewrite writes no record.
func TestEditRecord_SettingOff(t *testing.T) {
	c, state := recordHarness(t, recordDoc)
	if err := saveUIPrefs(c.UIPrefsPath, UIPrefs{LearnEditsOff: true}); err != nil {
		t.Fatal(err)
	}
	editOps(t, c, state, map[string]any{"seq": 1, "set": state.EditIDs[2], "text": "Run it to start the review."})
	if recs := closedRecords(t, c); len(recs) != 0 {
		t.Fatalf("records with the setting off: %+v", recs)
	}
}

// The buffer reads a file another program wrote when a tab next needs it,
// which can be after the agent's turn has ended. Such a write is not taken for
// the reviewer's, so it is never recorded as a rewrite of theirs. A save the
// watcher took for the reviewer's own, from their editor, is.
func TestEditRecord_DiskWriteIsTheReviewersOnlyWhenTheWatcherSaidSo(t *testing.T) {
	c, state := recordHarness(t, recordDoc)
	full := filepath.Join(c.RepoPath, "doc.md")
	write := func(old, new string) {
		t.Helper()
		data, _ := os.ReadFile(full)
		if err := os.WriteFile(full, []byte(strings.Replace(string(data), old, new, 1)), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// Nobody has the turn, and the watcher has said nothing about this write.
	write("in order to", "so as to")
	c.reloadLiveDiff(&state)
	if recs := closedRecords(t, c); len(recs) != 0 {
		t.Fatalf("a write nobody can name gave records: %+v", recs)
	}
	c.editMu.Lock()
	by := c.buffers[full].Lines()[2].By
	c.editMu.Unlock()
	if by != byOther {
		t.Fatalf("the line is marked %q, want a writer nobody can name", by)
	}
	// The watcher takes the next save for the reviewer's, from their own editor.
	write("The second paragraph stays.", "The second paragraph was rewritten.")
	c.editMu.Lock()
	c.reviewerSaves = map[string]string{full: statusFingerprint(full)}
	c.editMu.Unlock()
	c.reloadLiveDiff(&state)
	recs := closedRecords(t, c)
	if len(recs) != 1 || recs[0].After != "The second paragraph was rewritten." {
		t.Fatalf("records: %+v, want the reviewer's save from their own editor", recs)
	}
}

// An id names one record for good: evidence and answers cite it. Records closed
// in the same millisecond must not share one, because the store folds records by
// id and the second would replace the first. On CI that cost
// TestLearnAsk_Limits one of its three records. The clock is held still here, so
// every record is closed in the same millisecond.
func TestEditRecord_IDsAreUniqueWithinOneMillisecond(t *testing.T) {
	still := time.Now()
	recordClock = func() time.Time { return still }
	t.Cleanup(func() { recordClock = time.Now })
	_, _, recs := askHarness(t, 3)
	seen := map[string]bool{}
	for _, r := range recs {
		if seen[r.ID] {
			t.Fatalf("id %s is on two records", r.ID)
		}
		seen[r.ID] = true
	}
}
