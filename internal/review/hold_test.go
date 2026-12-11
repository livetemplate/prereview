package review

// #304: the reviewer and the agent take turns. Driven through the real
// watcher (settleHarness) and asserted on the event log the agent reads.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/livetemplate/livetemplate"

	"github.com/livetemplate/prereview/csv"
)

// turnHarness is a settle harness whose controller can also persist comments
// and emit snapshots, with the turn timings shrunk.
func turnHarness(t *testing.T, hold, idle time.Duration) (*settleHarness, PrereviewState) {
	t.Helper()
	oldHold, oldIdle, oldDebounce := EditHold, AgentIdle, emitDebounce
	EditHold, AgentIdle, emitDebounce = hold, idle, 10*time.Millisecond
	h := newSettleHarness(t, time.Hour)
	// Registered after the harness, so it runs before the watcher stops. The hold
	// timer and a pending emit read these values: stop both, then restore.
	t.Cleanup(func() {
		h.c.endHold()
		h.c.stopPendingEmit()
		EditHold, AgentIdle, emitDebounce = oldHold, oldIdle, oldDebounce
	})
	h.c.CSVWriter = csv.NewWriter(h.c.CSVPath)
	state := PrereviewState{SelectedFile: "doc.md"}
	h.c.reloadLiveDiff(&state)
	h.c.setEditing(&state, true)
	return h, state
}

func (h *settleHarness) outsideNote() string {
	_, _, note := h.c.turnView()
	return note
}

// lockForBatch puts an agent in watch and sends it a batch: the editor locks.
func (h *settleHarness) lockForBatch() {
	h.t.Helper()
	h.watching()
	h.queueComment("c1") // saving it schedules the snapshot
	h.waitFor("the batch to lock the editor", 2*time.Second, h.c.agentHasTurn)
}

// agentTook stamps a watch that left with the batch.
func (h *settleHarness) agentTook() {
	h.t.Helper()
	err := WriteAgentCursor(filepath.Dir(h.c.CSVPath), AgentCursor{Mode: AgentCursorWatch, State: AgentCursorDelivered, DeliveredSeq: h.c.Emitter.LastSeq()})
	if err != nil {
		h.t.Fatal(err)
	}
}

func (h *settleHarness) events() []StreamEvent {
	h.t.Helper()
	b, err := os.ReadFile(EventsPath(h.c.CSVPath))
	if err != nil && !os.IsNotExist(err) {
		h.t.Fatal(err)
	}
	return decodeEvents(h.t, b)
}

// queueComment saves one comment for the agent, as the reviewer's Save does.
func (h *settleHarness) queueComment(id string) {
	h.t.Helper()
	if err := h.c.persist([]Comment{{ID: id, File: "doc.md", FromLine: 1, ToLine: 1, Side: "new", Body: "please fix", Created: fixedTS}}); err != nil {
		h.t.Fatal(err)
	}
}

func (h *settleHarness) typeLine(state PrereviewState, seq int, text string) (PrereviewState, error) {
	h.t.Helper()
	return h.c.Edit(state, editCtx("doc.md", map[string]any{"seq": seq, "set": state.EditIDs[0], "text": text}))
}

// agentBack stamps a `watch` that is blocked again, past every event so far.
func (h *settleHarness) agentBack() {
	h.t.Helper()
	err := WriteAgentCursor(filepath.Dir(h.c.CSVPath), AgentCursor{Mode: AgentCursorWatch, State: AgentCursorWaiting, DeliveredSeq: h.c.Emitter.LastSeq()})
	if err != nil {
		h.t.Fatal(err)
	}
}

func TestHold_StartsOnFirstEdit(t *testing.T) {
	h, state := turnHarness(t, 300*time.Millisecond, time.Hour)
	state, err := h.typeLine(state, 1, "typed by the reviewer")
	if err != nil || !h.c.reviewerHasTurn() {
		t.Fatalf("first edit: err=%v holding=%v", err, h.c.reviewerHasTurn())
	}
	// The edit's own reply carries the note: the tab that typed does not depend
	// on the fan-out to learn that the agent now waits.
	if !state.HoldOn || state.TurnNote() == "" {
		t.Fatalf("the reply to the first edit: HoldOn=%v note=%q", state.HoldOn, state.TurnNote())
	}
	// A comment saved during the hold makes no snapshot.
	h.queueComment("c1")
	h.c.emitSnapshot()
	if evs := h.events(); len(evs) != 0 {
		t.Fatalf("events during the hold: %+v", evs)
	}
	// A second edit restarts the clock.
	time.Sleep(200 * time.Millisecond)
	if _, err := h.typeLine(state, 2, "typed more"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	if !h.c.reviewerHasTurn() {
		t.Fatal("the hold ended 400 ms after the first edit although an edit came at 200 ms")
	}

	h.waitFor("the hold to end and the queue to go out", 3*time.Second, func() bool { return len(h.events()) >= 2 })
	evs := h.events()
	first, second := evs[0], evs[1]
	if first.Event != "files_changed" || first.Cause != FilesChangedReviewerEdit || !first.HoldEnded ||
		!reflect.DeepEqual(first.Files, []string{"doc.md"}) || !reflect.DeepEqual(first.Ranges, map[string][][2]int{"doc.md": {{1, 1}}}) {
		t.Fatalf("first event after the hold: %+v", first)
	}
	if got := second.CommentList(); second.Event != "snapshot" || len(got) != 1 || got[0].ID != "c1" {
		t.Fatalf("second event after the hold: %+v", second)
	}
	if h.c.reviewerHasTurn() {
		t.Fatal("still holding")
	}
}

func TestHold_DoneReleasesAtOnce(t *testing.T) {
	h, state := turnHarness(t, time.Hour, time.Hour)
	state, err := h.typeLine(state, 1, "typed")
	if err != nil {
		t.Fatal(err)
	}
	h.c.setAgentPaused(true) // the reviewer's own Pause, set before Done
	h.queueComment("c1")
	h.c.setEditing(&state, false)
	if h.c.reviewerHasTurn() || state.HoldOn {
		t.Fatal("Done did not end the hold")
	}
	evs := h.events()
	if len(evs) != 1 || evs[0].Cause != FilesChangedReviewerEdit {
		t.Fatalf("events after Done: %+v", evs)
	}
	// Pause is the reviewer's own switch: the hold's end does not flip it, and
	// the queue stays with the reviewer.
	time.Sleep(100 * time.Millisecond)
	if !h.c.isPaused() || len(h.events()) != 1 {
		t.Fatalf("paused=%v events=%d: the hold's end released a paused queue", h.c.isPaused(), len(h.events()))
	}
}

func TestLock_WhileBatchOpen(t *testing.T) {
	h, state := turnHarness(t, time.Hour, time.Hour)
	h.lockForBatch()
	if _, err := h.typeLine(state, 1, "typed under the agent"); !errors.Is(err, errAgentHasTurn) {
		t.Fatalf("edit while locked: %v", err)
	}
	if data, _ := os.ReadFile(h.doc); string(data) != "v0" {
		t.Fatalf("the locked edit reached the file: %q", data)
	}
	// The agent comes back for more: the lock opens.
	h.agentBack()
	h.waitFor("the lock to open", 2*time.Second, func() bool { return !h.c.agentHasTurn() })
	if _, err := h.typeLine(state, 2, "typed after the agent"); err != nil {
		t.Fatalf("edit after the lock opened: %v", err)
	}
}

func TestLock_NoAgentNoLock(t *testing.T) {
	h, _ := turnHarness(t, time.Hour, time.Hour)
	h.queueComment("c1")
	h.waitFor("the snapshot", 2*time.Second, func() bool { return len(h.events()) == 1 })
	if h.c.agentHasTurn() {
		t.Fatal("a batch with no agent attached locked the editor")
	}
}

func TestLock_BatchAndFirstEditRace(t *testing.T) {
	h, _ := turnHarness(t, time.Hour, time.Hour)
	for round := 0; round < 200; round++ {
		h.c.turns.mu.Lock()
		h.c.turns.turn = turnIdle
		h.c.turns.mu.Unlock()
		var edited, sent bool
		var wg sync.WaitGroup
		wg.Add(2)
		go func() { defer wg.Done(); edited = h.c.beginEdit("doc.md", h.doc) }()
		go func() { defer wg.Done(); sent, _ = h.c.claimBatch(true, true, round) }()
		wg.Wait()
		if edited && sent {
			t.Fatalf("round %d: the reviewer got the turn and the batch went out", round)
		}
		if !edited && !sent {
			t.Fatalf("round %d: nobody got the turn", round)
		}
		if h.c.reviewerHasTurn() == h.c.agentHasTurn() {
			t.Fatalf("round %d: holding=%v working=%v", round, h.c.reviewerHasTurn(), h.c.agentHasTurn())
		}
	}
}

func TestLock_OpensOnAgentIdle(t *testing.T) {
	h, _ := turnHarness(t, time.Hour, 600*time.Millisecond)
	h.lockForBatch()
	// The agent took the batch: its watch is gone.
	h.agentTook()
	// A sign of work at 300 ms moves the deadline.
	time.Sleep(300 * time.Millisecond)
	h.status(`{"state":"working","message":"on it"}`)
	time.Sleep(450 * time.Millisecond)
	if !h.c.agentHasTurn() {
		t.Fatal("the lock opened 750 ms after the batch although the agent signalled at 300 ms")
	}
	h.waitFor("the lock to open on idle", 2*time.Second, func() bool { return !h.c.agentHasTurn() })
}

func TestLock_ClosesOnLateWrite(t *testing.T) {
	lockThenIdle := func(t *testing.T) (*settleHarness, PrereviewState) {
		h, state := turnHarness(t, time.Hour, 200*time.Millisecond)
		h.watching()
		h.queueComment("c1")
		h.waitFor("the batch to lock the editor", 2*time.Second, h.c.agentHasTurn)
		h.agentTook()
		h.waitFor("the lock to open on idle", 2*time.Second, func() bool { return !h.c.agentHasTurn() })
		return h, state
	}
	t.Run("the reviewer did not type", func(t *testing.T) {
		h, _ := lockThenIdle(t)
		h.edit("the agent writes late")
		h.waitFor("the lock to close again", 2*time.Second, h.c.agentHasTurn)
	})
	t.Run("the reviewer typed", func(t *testing.T) {
		h, state := lockThenIdle(t)
		if _, err := h.typeLine(state, 1, "typed by the reviewer"); err != nil {
			t.Fatal(err)
		}
		h.edit("the agent writes late")
		time.Sleep(300 * time.Millisecond)
		if h.c.agentHasTurn() || !h.c.reviewerHasTurn() {
			t.Fatalf("working=%v holding=%v: the reviewer's turn was taken", h.c.agentHasTurn(), h.c.reviewerHasTurn())
		}
	})
}

// A hold keeps the queue from the agent; it does not keep the agent's
// suggestions from the reviewer, because a suggestion writes no file.
func TestHold_SuggestionsPass(t *testing.T) {
	h, state := turnHarness(t, time.Hour, time.Hour)
	state, err := h.typeLine(state, 1, "typed by the reviewer")
	if err != nil {
		t.Fatal(err)
	}
	line := `{"id":"sg1","file":"doc.md","from_line":1,"to_line":1,"side":"new","original":"typed by the reviewer","proposed":"written by the reviewer"}` + "\n"
	if err := os.WriteFile(h.c.suggestionsPath(), []byte(line), 0o644); err != nil {
		t.Fatal(err)
	}
	state, err = h.c.LLMStatusChanged(state, livetemplate.NewContext(context.TODO(), "LLMStatusChanged", nil))
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Suggestions) != 1 || state.Suggestions[0].ID != "sg1" || !state.HoldOn || !h.c.reviewerHasTurn() {
		t.Fatalf("suggestions=%+v holdOn=%v holding=%v", state.Suggestions, state.HoldOn, h.c.reviewerHasTurn())
	}
	if lines := state.EditLines(); len(lines) != 1 || !lines[0].HasCards {
		t.Fatalf("the suggestion has no card on its line in the editor: %+v", lines)
	}
}

// The writer whose lines did not stay learns of it at once, hold or not.
func TestClash_TellsTheAgent(t *testing.T) {
	h, state := turnHarness(t, time.Hour, time.Hour)
	state, err := h.typeLine(state, 1, "typed")
	if err != nil {
		t.Fatal(err)
	}
	h.edit("written by the agent")
	if _, err := h.c.Edit(state, editCtx("doc.md", map[string]any{"seq": 2, "set": state.EditIDs[0], "text": "typed again", "was": "typed"})); err != nil {
		t.Fatal(err)
	}
	evs := h.events()
	if len(evs) != 1 || evs[0].Event != "files_changed" || evs[0].Cause != FilesChangedClash ||
		!reflect.DeepEqual(evs[0].Ranges, map[string][][2]int{"doc.md": {{1, 1}}}) {
		t.Fatalf("events after a clash during a hold: %+v", evs)
	}
}

func TestChangedRanges(t *testing.T) {
	got := changedRanges("f.md", []byte("a\nb\nc\nd\ne\n"), []byte("a\nB\nC\nd\ne\nf\n"))
	if want := [][2]int{{2, 3}, {6, 6}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("ranges %v, want %v", got, want)
	}
	if got := changedRanges("f.md", []byte("a\n"), []byte("a\n")); got != nil {
		t.Fatalf("no change gave %v", got)
	}
}

// A save from another editor is the reviewer's edit when the agent cannot have
// made it: it starts the hold, becomes a reviewer-edit version, and raises no
// refresh notice. The same write while the agent has the turn is the agent's.
func TestWriter_OutsideEditIsReviewer(t *testing.T) {
	t.Run("agent blocked in watch", func(t *testing.T) {
		h, state := turnHarness(t, 400*time.Millisecond, time.Hour)
		h.c.setEditing(&state, false)
		h.watching()
		h.edit("saved in vim")
		h.waitFor("the hold to start", 2*time.Second, h.c.reviewerHasTurn)
		if note := h.outsideNote(); note == "" || h.c.editsSettling.Load() || h.c.reviewedGen.Load() != 0 {
			t.Fatalf("note=%q settling=%v gen=%d: the save was not taken as the reviewer's", note, h.c.editsSettling.Load(), h.c.reviewedGen.Load())
		}
		// A tab in Reviewing mode shows the new text with no notice.
		state, _ = h.c.LLMStatusChanged(state, livetemplate.NewContext(context.TODO(), "LLMStatusChanged", nil))
		if state.PendingRefresh || state.OutsideEditNote == "" || state.CurrentDiff == nil || len(state.CurrentDiff.Lines) == 0 || state.CurrentDiff.Lines[len(state.CurrentDiff.Lines)-1].Content != "saved in vim" {
			t.Fatalf("tab after the save: refresh=%v note=%q diff=%+v", state.PendingRefresh, state.OutsideEditNote, state.CurrentDiff)
		}
		// When the hold ends the agent gets the ranges, as for an edit in prereview.
		h.waitFor("the hold to end", 3*time.Second, func() bool { return len(h.events()) >= 1 })
		if ev := h.events()[0]; ev.Cause != FilesChangedReviewerEdit || !reflect.DeepEqual(ev.Ranges, map[string][][2]int{"doc.md": {{1, 1}}}) {
			t.Fatalf("event at the end of the hold: %+v", ev)
		}
		if h.outsideNote() != "" {
			t.Fatal("the note outlived the hold")
		}
	})
	t.Run("no agent in watch", func(t *testing.T) {
		// An agent that never runs watch edits files too: with none attached
		// the writer is unknown, and the edit settles toward a refresh notice.
		h, state := turnHarness(t, time.Hour, time.Hour)
		h.c.setEditing(&state, false)
		h.edit("written by someone")
		h.waitFor("the edit to count as another writer's", 2*time.Second, h.c.editsSettling.Load)
		if h.c.reviewerHasTurn() {
			t.Fatal("a write with no agent in watch started the reviewer's hold")
		}
	})
	t.Run("the agent has the turn", func(t *testing.T) {
		h, state := turnHarness(t, time.Hour, time.Hour)
		h.c.setEditing(&state, false)
		h.watching()
		h.queueComment("c1")
		h.waitFor("the batch to lock the editor", 2*time.Second, h.c.agentHasTurn)
		h.edit("written by the agent")
		h.waitFor("the edit to count as another writer's", 2*time.Second, h.c.editsSettling.Load)
		if h.c.reviewerHasTurn() || h.outsideNote() != "" {
			t.Fatal("the agent's write started the reviewer's hold")
		}
	})
	t.Run("the agent took a batch and is not in watch", func(t *testing.T) {
		h, state := turnHarness(t, time.Hour, time.Hour)
		h.c.setEditing(&state, false)
		if err := WriteAgentCursor(filepath.Dir(h.c.CSVPath), AgentCursor{Mode: AgentCursorWatch, State: AgentCursorDelivered, DeliveredSeq: 3}); err != nil {
			t.Fatal(err)
		}
		h.waitFor("the watcher to see the cursor", time.Second, func() bool { p := h.c.presence.Load(); return p != nil && p.PickedUp })
		h.edit("written by the agent")
		h.waitFor("the edit to count as another writer's", 2*time.Second, h.c.editsSettling.Load)
		if h.c.reviewerHasTurn() {
			t.Fatal("a write with the agent out of watch started the reviewer's hold")
		}
	})
}

// One write that is too large for a person, or touches too many files, starts
// no hold: a checkout or a formatter is not the reviewer writing.
func TestWriter_BulkChangeIsUnknown(t *testing.T) {
	t.Run("250 lines", func(t *testing.T) {
		h, state := turnHarness(t, time.Hour, time.Hour)
		h.c.setEditing(&state, false)
		h.watching() // a small save would now be the reviewer's
		h.edit(strings.Repeat("a line\n", 250))
		h.waitFor("the edit to count as another writer's", 2*time.Second, h.c.editsSettling.Load)
		if h.c.reviewerHasTurn() {
			t.Fatal("a 250-line write started a hold")
		}
	})
	t.Run("four files", func(t *testing.T) {
		h := newSettleHarness(t, time.Hour, "a.md", "b.md", "c.md")
		h.watching()
		// One write, as the watcher sees it: a tick between two of the files would
		// show it as two small saves, which is a reviewer's edit. Writing straight
		// after a tick leaves a whole poll interval for the four.
		tick := h.c.presence.Load()
		h.waitFor("the watcher's next tick", 2*time.Second, func() bool { return h.c.presence.Load() != tick })
		for _, name := range []string{"doc.md", "a.md", "b.md", "c.md"} {
			if err := os.WriteFile(filepath.Join(h.c.RepoPath, name), []byte("changed by a checkout\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		h.waitFor("the edit to count as another writer's", 2*time.Second, h.c.editsSettling.Load)
		if h.c.reviewerHasTurn() {
			t.Fatal("a write to four files started a hold")
		}
	})
}

// A write that changes a reviewed file and adds one is judged whole, though the
// watcher lists the folder only now and then: one small change to the reviewed
// file alone would be the reviewer's edit.
func TestWriter_ChangeWithNewFileIsUnknown(t *testing.T) {
	h := newSettleHarness(t, time.Hour, "a.md")
	h.watching()
	// Idle long enough for the watcher to stop listing on every tick.
	for range 4 {
		tick := h.c.presence.Load()
		h.waitFor("the watcher's next tick", 2*time.Second, func() bool { return h.c.presence.Load() != tick })
	}
	h.edit("one changed line\n")
	if err := os.WriteFile(filepath.Join(h.c.RepoPath, "new.md"), []byte("added by the same write\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	h.waitFor("the edit to count as another writer's", 2*time.Second, h.c.editsSettling.Load)
	if h.c.reviewerHasTurn() {
		t.Fatal("a write that also added a file started a hold")
	}
}

func TestFileEditorURL_Line(t *testing.T) {
	h, state := turnHarness(t, time.Hour, time.Hour)
	h.c.setEditing(&state, false)
	state.RepoPath = h.c.RepoPath
	if got := state.FileEditorURL(); got != "" {
		t.Fatalf("with no editor chosen: %q", got)
	}
	state.Editor = EditorVSCode
	abs := filepath.Join(h.c.RepoPath, "doc.md")
	if got, want := string(state.FileEditorURL()), "vscode://file"+abs+":1"; got != want {
		t.Fatalf("no cursor: %q, want %q", got, want)
	}
	state.CursorKey = "L7-12"
	if got, want := string(state.FileEditorURL()), "vscode://file"+abs+":12"; got != want {
		t.Fatalf("at the cursor line: %q, want %q", got, want)
	}
	state.CursorKey, state.ViewMid = "", viewMid{File: "doc.md", Line: 40}
	if got, want := string(state.FileEditorURL()), "vscode://file"+abs+":40"; got != want {
		t.Fatalf("at the middle of the view: %q, want %q", got, want)
	}
	state.EditorSSHHost = "devbox"
	if got, want := string(state.FileEditorURL()), "vscode://vscode-remote/ssh-remote+devbox"+abs+":40"; got != want {
		t.Fatalf("over SSH: %q, want %q", got, want)
	}
	state.ViewingVersion = true
	if got := state.FileEditorURL(); got != "" {
		t.Fatalf("for a past version: %q", got)
	}
}

// The lock button's question: "Pause and edit" pauses the queue, opens the
// editor at once, and the next edit lands. "Keep waiting" changes nothing.
func TestLock_UnlockPausesTheAgent(t *testing.T) {
	h, state := turnHarness(t, time.Hour, time.Hour)
	ctx := func(name string) *livetemplate.Context { return livetemplate.NewContext(context.TODO(), name, nil) }
	h.c.setEditing(&state, false)

	// With no lock there is nothing to ask.
	state, _ = h.c.AskUnlock(state, ctx("askUnlock"))
	if state.UnlockAsk {
		t.Fatal("the question opened with no lock on")
	}

	h.lockForBatch()
	state, _ = h.c.AskUnlock(state, ctx("askUnlock"))
	if !state.UnlockAsk || !state.AgentWorks {
		t.Fatalf("ask: UnlockAsk=%v AgentWorks=%v", state.UnlockAsk, state.AgentWorks)
	}
	state, _ = h.c.CancelUnlock(state, ctx("cancelUnlock"))
	if state.UnlockAsk || !h.c.agentHasTurn() || h.c.isPaused() {
		t.Fatalf("keep waiting: ask=%v locked=%v paused=%v", state.UnlockAsk, h.c.agentHasTurn(), h.c.isPaused())
	}

	state, _ = h.c.AskUnlock(state, ctx("askUnlock"))
	state, _ = h.c.UnlockAndPause(state, ctx("unlockAndPause"))
	if h.c.agentHasTurn() || !h.c.isPaused() || !state.AgentPaused || state.UnlockAsk || state.AgentWorks || !state.ShowEdit() {
		t.Fatalf("pause and edit: locked=%v paused=%v ask=%v works=%v editor=%v", h.c.agentHasTurn(), h.c.isPaused(), state.UnlockAsk, state.AgentWorks, state.ShowEdit())
	}
	if _, err := h.typeLine(state, 1, "typed after the unlock"); err != nil {
		t.Fatalf("edit after the unlock: %v", err)
	}
	// Paused: a new comment makes no snapshot, so the lock cannot come back.
	before := len(h.events())
	h.queueComment("c2")
	time.Sleep(150 * time.Millisecond)
	if h.c.agentHasTurn() || len(h.events()) != before {
		t.Fatalf("after the unlock: locked=%v, %d new events", h.c.agentHasTurn(), len(h.events())-before)
	}
}

// The editor's selectText names lines by id. The server turns them into line
// numbers, refuses a selection that is not the line's text, and opens a
// whole-line comment when there is no text.
func TestSelectText_FromTheEditor(t *testing.T) {
	h, state := turnHarness(t, time.Hour, time.Hour)
	state, err := h.typeLine(state, 1, "a😀b phrase here")
	if err != nil {
		t.Fatal(err)
	}
	id := state.EditIDs[0]
	sel := func(data map[string]any) (PrereviewState, error) {
		return h.c.SelectText(state, livetemplate.NewContext(context.TODO(), "selectText", data))
	}
	st, err := sel(map[string]any{"fromId": id, "toId": id, "fromCol": 4, "toCol": 10, "text": "phrase", "side": "new"})
	if err != nil || st.SelectionAnchor != 1 || st.SelectionEnd != 1 || st.SelectionFromCol != 4 || st.SelectionToCol != 10 ||
		st.SelectionText != "phrase" || st.CommentMode != commentKindText || st.SelectionSide != "new" {
		t.Fatalf("text selection: err=%v state=%+v", err, st.SelectionText)
	}
	if lines := st.EditLines(); len(lines) != 1 || !lines[0].Composer || !lines[0].HasCards {
		t.Fatalf("the comment box is not on the selected line: %+v", lines)
	}
	// Columns that do not hold that text: the editor and the server disagree.
	if _, err := sel(map[string]any{"fromId": id, "toId": id, "fromCol": 5, "toCol": 11, "text": "phrase"}); err == nil {
		t.Fatal("a selection that is not the line's text was accepted")
	}
	if _, err := sel(map[string]any{"fromId": "gone", "toId": "gone", "text": "x"}); err == nil {
		t.Fatal("an unknown line id was accepted")
	}
	// No text: a comment on the caret's line.
	st, err = sel(map[string]any{"fromId": id, "toId": id, "fromCol": 2, "toCol": 2, "text": ""})
	if err != nil || st.SelectionAnchor != 1 || st.CommentMode != "" || st.SelectionText != "" || st.SelectionFromCol != 0 {
		t.Fatalf("line comment: err=%v mode=%q text=%q", err, st.CommentMode, st.SelectionText)
	}
	// Outside Editing mode an id means nothing.
	state.Editing = false
	if _, err := sel(map[string]any{"fromId": id, "toId": id, "text": ""}); err == nil {
		t.Fatal("ids were accepted with the editor closed")
	}
}

// pauseHarness is a turn harness whose doc.md holds lines "l1" to "l12", with
// the reviewer's pause shrunk to quiet. The lines are typed in, so the hold is
// on and the first pause event (every line) is already in the log.
func pauseHarness(t *testing.T, quiet time.Duration) (*settleHarness, PrereviewState) {
	t.Helper()
	old := ReviewerEditQuiet
	ReviewerEditQuiet = quiet
	h, state := turnHarness(t, time.Hour, time.Hour)
	t.Cleanup(func() { h.c.endHold(); ReviewerEditQuiet = old }) // before turnHarness's own cleanup
	insert := make([]any, 11)
	for i := range insert {
		insert[i] = map[string]any{"id": fmt.Sprintf("n%d", i+2), "text": fmt.Sprintf("l%d", i+2)}
	}
	first := state.EditIDs[0]
	state, err := h.c.Edit(state, editCtx("doc.md",
		map[string]any{"seq": 1, "set": first, "text": "l1"},
		map[string]any{"seq": 2, "insert": insert, "after": first}))
	if err != nil {
		t.Fatal(err)
	}
	if len(state.EditIDs) != 12 {
		t.Fatalf("the seed edit left %d lines", len(state.EditIDs))
	}
	h.waitFor("the pause event of the seed edit", 3*time.Second, func() bool { return len(h.reviewerEdits()) == 1 })
	return h, state
}

// reviewerEdits is the reviewer_edit events in the log, oldest first.
func (h *settleHarness) reviewerEdits() []StreamEvent {
	h.t.Helper()
	var out []StreamEvent
	for _, ev := range h.events() {
		if ev.Event == "files_changed" && ev.Cause == FilesChangedReviewerEdit {
			out = append(out, ev)
		}
	}
	return out
}

// setLines types new text into several lines (1-based) in one batch of ops,
// so they are touched at the same moment.
func (h *settleHarness) setLines(state PrereviewState, seq int, texts map[int]string) PrereviewState {
	h.t.Helper()
	var ops []map[string]any
	for n, text := range texts {
		ops = append(ops, map[string]any{"seq": seq + len(ops), "set": state.EditIDs[n-1], "text": text})
	}
	state, err := h.c.Edit(state, editCtx("doc.md", ops...))
	if err != nil {
		h.t.Fatal(err)
	}
	return state
}

// setLine types text into line n (1-based) of the open file.
func (h *settleHarness) setLine(state PrereviewState, seq, n int, text string) PrereviewState {
	h.t.Helper()
	state, err := h.c.Edit(state, editCtx("doc.md", map[string]any{"seq": seq, "set": state.EditIDs[n-1], "text": text}))
	if err != nil {
		h.t.Fatal(err)
	}
	return state
}

// A pause in the reviewer's typing tells the agent which lines changed since
// the last such event: lines apart are separate ranges, lines that touch are one.
func TestStream_ReviewerEditRanges(t *testing.T) {
	h, state := pauseHarness(t, 80*time.Millisecond)
	if ev := h.reviewerEdits()[0]; !reflect.DeepEqual(ev.Ranges, map[string][][2]int{"doc.md": {{1, 12}}}) || ev.HoldEnded || ev.Version != 0 {
		t.Fatalf("the first pause event: %+v, want lines 1 to 12, the hold still on, and no version", ev)
	}

	state = h.setLines(state, 3, map[int]string{2: "l2 changed", 8: "l8 changed"})
	h.waitFor("the pause event of two edits apart", 3*time.Second, func() bool { return len(h.reviewerEdits()) == 2 })
	if ev := h.reviewerEdits()[1]; !reflect.DeepEqual(ev.Ranges, map[string][][2]int{"doc.md": {{2, 2}, {8, 8}}}) {
		t.Fatalf("two edits five lines apart: ranges %v, want [2,2] and [8,8], and none of the lines told before", ev.Ranges)
	}

	h.setLines(state, 5, map[int]string{4: "l4 changed", 5: "l5 changed"})
	h.waitFor("the pause event of two edits that touch", 3*time.Second, func() bool { return len(h.reviewerEdits()) == 3 })
	if ev := h.reviewerEdits()[2]; !reflect.DeepEqual(ev.Ranges, map[string][][2]int{"doc.md": {{4, 5}}}) {
		t.Fatalf("two edits on touching lines: ranges %v, want the one range [4,5]", ev.Ranges)
	}
	if !h.c.reviewerHasTurn() {
		t.Fatal("a pause event ended the hold")
	}

	// The hold ends: the file is listed, and no line is named a second time.
	h.c.endHold()
	evs := h.reviewerEdits()
	if last := evs[len(evs)-1]; len(evs) != 4 || !last.HoldEnded || len(last.Ranges) != 0 || !reflect.DeepEqual(last.Files, []string{"doc.md"}) {
		t.Fatalf("the event at the end of the hold: %+v (of %d), want doc.md, hold_ended and no ranges", last, len(evs))
	}
}

// The pause event asks for suggestions unless the reviewer turned them off or
// paused the queue. It is sent all the same: the agent's copy is stale either way.
func TestStream_ReviewerEditSuggestFlag(t *testing.T) {
	h, state := pauseHarness(t, 80*time.Millisecond)
	h.c.UIPrefsPath = filepath.Join(t.TempDir(), "ui-prefs.json")
	next := func(seq, n int, what string) StreamEvent {
		t.Helper()
		before := len(h.reviewerEdits())
		state = h.setLine(state, seq, n, what)
		h.waitFor("the pause event with "+what, 3*time.Second, func() bool { return len(h.reviewerEdits()) == before+1 })
		return h.reviewerEdits()[before]
	}
	if ev := next(3, 2, "the toggle on"); !ev.Suggest {
		t.Fatalf("the toggle is on by default and the queue runs: %+v, want suggest", ev)
	}
	if err := saveUIPrefs(h.c.UIPrefsPath, UIPrefs{SuggestOff: true}); err != nil {
		t.Fatal(err)
	}
	if ev := next(4, 3, "the toggle off"); ev.Suggest || len(ev.Ranges["doc.md"]) != 1 {
		t.Fatalf("the toggle is off: %+v, want the ranges and no suggest", ev)
	}
	if err := saveUIPrefs(h.c.UIPrefsPath, UIPrefs{}); err != nil {
		t.Fatal(err)
	}
	h.c.setAgentPaused(true)
	if ev := next(5, 4, "the queue paused"); ev.Suggest || len(ev.Ranges["doc.md"]) != 1 {
		t.Fatalf("the queue is paused: %+v, want the ranges and no suggest", ev)
	}
}

// The pause event records no version. The version comes when the edits settle,
// and that checkpoint sends the agent nothing: it was told at the pause.
func TestWatch_ReviewerEditNoVersionAt5s(t *testing.T) {
	oldQuiet, oldHold := ReviewerEditQuiet, EditHold
	ReviewerEditQuiet, EditHold = 60*time.Millisecond, time.Hour
	h := newSettleHarness(t, 400*time.Millisecond)
	t.Cleanup(func() { h.c.endHold(); ReviewerEditQuiet, EditHold = oldQuiet, oldHold })
	h.c.CSVWriter = csv.NewWriter(h.c.CSVPath)
	state := PrereviewState{SelectedFile: "doc.md"}
	h.c.reloadLiveDiff(&state)
	h.c.setEditing(&state, true)
	before := len(h.versions())
	h.setLine(state, 1, 1, "typed")

	h.waitFor("the pause event", 3*time.Second, func() bool { return len(h.reviewerEdits()) == 1 })
	if ev := h.reviewerEdits()[0]; ev.Version != 0 || len(h.versions()) != before {
		t.Fatalf("at the pause: event %+v, %d versions (was %d); want no version yet", ev, len(h.versions()), before)
	}
	h.waitFor("the version, once the edits settle", 3*time.Second, func() bool { return len(h.versions()) == before+1 })
	time.Sleep(100 * time.Millisecond) // an event the checkpoint sent would be in the log by now
	var changed []StreamEvent
	for _, ev := range h.events() {
		if ev.Event == "files_changed" {
			changed = append(changed, ev)
		}
	}
	if len(changed) != 1 {
		t.Fatalf("files_changed events: %+v, want the pause event alone", changed)
	}
}

// A line is told to the agent only once the reviewer has left it alone for the
// quiet period. A line they are still typing in waits, while a line they
// finished earlier goes out, and a line is never told half-written.
func TestStream_ReviewerEditWaitsForLine(t *testing.T) {
	const quiet = 300 * time.Millisecond
	h, state := pauseHarness(t, quiet)
	seeded := len(h.reviewerEdits())
	// linesTold is every line the events since the seed have named, in order.
	linesTold := func() []int {
		var out []int
		for _, ev := range h.reviewerEdits()[seeded:] {
			for _, r := range ev.Ranges["doc.md"] {
				for n := r[0]; n <= r[1]; n++ {
					out = append(out, n)
				}
			}
		}
		return out
	}
	state = h.setLine(state, 3, 2, "l2 done")
	// The reviewer keeps typing in line 8 for longer than the quiet period.
	for i, seq := 0, 4; i < 8; i, seq = i+1, seq+1 {
		time.Sleep(quiet / 4)
		state = h.setLine(state, seq, 8, fmt.Sprintf("l8 typing %d", i))
		if told := linesTold(); slices.Contains(told, 8) {
			t.Fatalf("line 8 was told while the reviewer was typing in it: lines %v", told)
		}
	}
	if told := linesTold(); !reflect.DeepEqual(told, []int{2}) {
		t.Fatalf("while line 8 was being typed: lines %v told, want line 2 alone, which was left long ago", told)
	}
	// The reviewer stops: line 8 goes out once, with its last text.
	h.waitFor("line 8, once it is left alone", 3*time.Second, func() bool { return slices.Contains(linesTold(), 8) })
	time.Sleep(2 * quiet)
	if told := linesTold(); !reflect.DeepEqual(told, []int{2, 8}) {
		t.Fatalf("after the reviewer stopped: lines %v told, want 2 and then 8, each once", told)
	}
}

// The watcher takes a file's fingerprint first and asks whose write it was
// afterwards. A second edit by the reviewer in between must not make the first
// look like a save from another editor, which would start a hold of its own.
func TestOwnWrite_AnEarlierOneIsStillOwn(t *testing.T) {
	c := &PrereviewController{}
	c.noteOwnWriteLocked("/r/doc.md", "fp1")
	c.noteOwnWriteLocked("/r/doc.md", "fp2")
	if !c.isOwnWriteLocked("/r/doc.md", "fp1") || !c.isOwnWriteLocked("/r/doc.md", "fp2") {
		t.Fatal("after two own writes, the first is no longer taken for the server's own")
	}
	if c.isOwnWriteLocked("/r/doc.md", "other") || c.isOwnWriteLocked("/r/else.md", "fp1") {
		t.Fatal("a state the server did not write is taken for its own")
	}
	for i := 0; i < 2*ownWritesKept; i++ {
		c.noteOwnWriteLocked("/r/doc.md", fmt.Sprintf("n%d", i))
	}
	if got := len(c.ownWrites["/r/doc.md"]); got != ownWritesKept {
		t.Fatalf("%d own writes kept, want the last %d", got, ownWritesKept)
	}
}
