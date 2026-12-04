package review

// #304 M1b: the reviewer and the agent take turns. Driven through the real
// watcher (settleHarness) and asserted on the event log the agent reads.

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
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
	// Registered after the harness, so it runs before the watcher stops... the
	// values are restored only once nothing reads them: stop the hold timer first.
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
	if err != nil || !h.c.Holding() {
		t.Fatalf("first edit: err=%v holding=%v", err, h.c.Holding())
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
	if !h.c.Holding() {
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
	if h.c.Holding() {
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
	if h.c.Holding() || state.HoldOn {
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
	h.watching()
	h.waitFor("the watcher to see the agent", time.Second, func() bool { p := h.c.presence.Load(); return p != nil && p.Attached })
	h.queueComment("c1") // saving it schedules the snapshot
	h.waitFor("the batch to lock the editor", 2*time.Second, h.c.AgentWorking)
	if _, err := h.typeLine(state, 1, "typed under the agent"); !errors.Is(err, errAgentHasTurn) {
		t.Fatalf("edit while locked: %v", err)
	}
	if data, _ := os.ReadFile(h.doc); string(data) != "v0" {
		t.Fatalf("the locked edit reached the file: %q", data)
	}
	// The agent comes back for more: the lock opens.
	h.agentBack()
	h.waitFor("the lock to open", 2*time.Second, func() bool { return !h.c.AgentWorking() })
	if _, err := h.typeLine(state, 2, "typed after the agent"); err != nil {
		t.Fatalf("edit after the lock opened: %v", err)
	}
}

func TestLock_NoAgentNoLock(t *testing.T) {
	h, _ := turnHarness(t, time.Hour, time.Hour)
	h.queueComment("c1")
	h.waitFor("the snapshot", 2*time.Second, func() bool { return len(h.events()) == 1 })
	if h.c.AgentWorking() {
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
		if h.c.Holding() == h.c.AgentWorking() {
			t.Fatalf("round %d: holding=%v working=%v", round, h.c.Holding(), h.c.AgentWorking())
		}
	}
}

func TestLock_OpensOnAgentIdle(t *testing.T) {
	h, _ := turnHarness(t, time.Hour, 600*time.Millisecond)
	h.watching()
	h.waitFor("the watcher to see the agent", time.Second, func() bool { p := h.c.presence.Load(); return p != nil && p.Attached })
	h.queueComment("c1")
	h.waitFor("the batch to lock the editor", 2*time.Second, h.c.AgentWorking)
	// The agent took the batch: its watch is gone.
	if err := WriteAgentCursor(filepath.Dir(h.c.CSVPath), AgentCursor{Mode: AgentCursorWatch, State: AgentCursorDelivered, DeliveredSeq: h.c.Emitter.LastSeq()}); err != nil {
		t.Fatal(err)
	}
	// A sign of work at 300 ms moves the deadline.
	time.Sleep(300 * time.Millisecond)
	h.status(`{"state":"working","message":"on it"}`)
	time.Sleep(450 * time.Millisecond)
	if !h.c.AgentWorking() {
		t.Fatal("the lock opened 750 ms after the batch although the agent signalled at 300 ms")
	}
	h.waitFor("the lock to open on idle", 2*time.Second, func() bool { return !h.c.AgentWorking() })
}

func TestLock_ClosesOnLateWrite(t *testing.T) {
	lockThenIdle := func(t *testing.T) (*settleHarness, PrereviewState) {
		h, state := turnHarness(t, time.Hour, 200*time.Millisecond)
		h.watching()
		h.waitFor("the watcher to see the agent", time.Second, func() bool { p := h.c.presence.Load(); return p != nil && p.Attached })
		h.queueComment("c1")
		h.waitFor("the batch to lock the editor", 2*time.Second, h.c.AgentWorking)
		if err := WriteAgentCursor(filepath.Dir(h.c.CSVPath), AgentCursor{Mode: AgentCursorWatch, State: AgentCursorDelivered, DeliveredSeq: h.c.Emitter.LastSeq()}); err != nil {
			t.Fatal(err)
		}
		h.waitFor("the lock to open on idle", 2*time.Second, func() bool { return !h.c.AgentWorking() })
		return h, state
	}
	t.Run("the reviewer did not type", func(t *testing.T) {
		h, _ := lockThenIdle(t)
		h.edit("the agent writes late")
		h.waitFor("the lock to close again", 2*time.Second, h.c.AgentWorking)
	})
	t.Run("the reviewer typed", func(t *testing.T) {
		h, state := lockThenIdle(t)
		if _, err := h.typeLine(state, 1, "typed by the reviewer"); err != nil {
			t.Fatal(err)
		}
		h.edit("the agent writes late")
		time.Sleep(300 * time.Millisecond)
		if h.c.AgentWorking() || !h.c.Holding() {
			t.Fatalf("working=%v holding=%v: the reviewer's turn was taken", h.c.AgentWorking(), h.c.Holding())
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
	if len(state.Suggestions) != 1 || state.Suggestions[0].ID != "sg1" || !state.HoldOn || !h.c.Holding() {
		t.Fatalf("suggestions=%+v holdOn=%v holding=%v", state.Suggestions, state.HoldOn, h.c.Holding())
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
