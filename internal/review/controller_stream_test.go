package review

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/livetemplate/handcar/csv"
)

// newStreamController returns an agent-mode controller whose emitter writes to
// an in-memory buffer (no file mirror), wired to a temp CSV store. External
// mode keeps region comments diff-free so flushSnapshot's relocateAll is a no-op.
func newStreamController(t *testing.T) (*HandcarController, *syncBuffer, chan struct{}) {
	t.Helper()
	dir := t.TempDir()
	csvPath := filepath.Join(dir, "comments.csv")
	buf := &syncBuffer{} // the debounced emit writes it from a timer goroutine
	shutdown := make(chan struct{}, 1)
	c := &HandcarController{
		ExternalMode: true,
		CSVPath:      csvPath,
		CSVWriter:    csv.NewWriter(csvPath),
		AgentMode:    true,
		Emitter:      NewEventStream(buf, ""),
		ShutdownReq:  shutdown,
	}
	return c, buf, shutdown
}

func regionComment(id, body string) Comment {
	return Comment{ID: id, Kind: commentKindRegion, URL: "/p", Area: Area{X: 0.1, Y: 0.1, W: 0.2, H: 0.1}, Body: body, Created: fixedTS}
}

// TestFlushHandoff_EmitsActionableSnapshot pins that a snapshot flush emits
// exactly one snapshot event whose snapshot is the actionable comments only —
// resolved and anchor-outdated rows are pruned.
func TestFlushHandoff_EmitsActionableSnapshot(t *testing.T) {
	c, buf, _ := newStreamController(t)
	st := HandcarState{Comments: []Comment{
		regionComment("keep", "fix this"),
		func() Comment { c := regionComment("resolved", "done"); c.Resolved = true; return c }(),
		func() Comment { c := regionComment("outdated", "gone"); c.AnchorStatus = anchorOutdated; return c }(),
	}}

	if err := c.flushSnapshot(&st); err != nil {
		t.Fatalf("flushSnapshot: %v", err)
	}

	evs := decodeEvents(t, buf.Bytes())
	if len(evs) != 1 || evs[0].Event != "snapshot" {
		t.Fatalf("want 1 snapshot event, got %+v", evs)
	}
	if evs[0].Seq != 0 {
		t.Errorf("first handoff seq = %d, want 0", evs[0].Seq)
	}
	if got := evs[0].CommentList(); len(got) != 1 || got[0].ID != "keep" {
		t.Fatalf("snapshot = %+v, want only [keep]", got)
	}
}

// TestFlushHandoff_SeqIncrements pins that successive handoff flushes emit
// distinguishable rounds (monotonic seq), and that resolving between rounds
// prunes the snapshot.
func TestFlushHandoff_SeqIncrements(t *testing.T) {
	c, buf, _ := newStreamController(t)
	st := HandcarState{Comments: []Comment{regionComment("a", "one"), regionComment("b", "two")}}

	if err := c.flushSnapshot(&st); err != nil {
		t.Fatalf("first flushSnapshot: %v", err)
	}
	// User resolves "a" in the UI, then hands off again.
	st.Comments[0].Resolved = true
	if err := c.flushSnapshot(&st); err != nil {
		t.Fatalf("second flushSnapshot: %v", err)
	}

	evs := decodeEvents(t, buf.Bytes())
	if len(evs) != 2 {
		t.Fatalf("want 2 snapshot events, got %d", len(evs))
	}
	if evs[0].Seq != 0 || evs[1].Seq != 1 {
		t.Errorf("seqs = (%d,%d), want (0,1)", evs[0].Seq, evs[1].Seq)
	}
	if got := evs[0].CommentList(); len(got) != 2 {
		t.Errorf("round 1 = %d comments, want 2", len(got))
	}
	if got := evs[1].CommentList(); len(got) != 1 || got[0].ID != "b" {
		t.Errorf("round 2 = %+v, want only [b] after resolving a", got)
	}
}

// TestEndSession_FlushesThenTerminatesAndShutsDown pins the terminator
// sequence: End session flushes a final snapshot (so comments left
// since the last Hand off still reach the consumer — the footgun fix), then
// emits end, sets the SessionEnded banner flag, and requests a
// graceful shutdown.
func TestEndSession_FlushesThenTerminatesAndShutsDown(t *testing.T) {
	c, buf, shutdown := newStreamController(t)

	// A comment exists that was never explicitly handed off.
	st, err := c.EndSession(HandcarState{Comments: []Comment{regionComment("late", "left at the end")}}, regionCtx("endSession", nil))
	if err != nil {
		t.Fatalf("EndSession: %v", err)
	}
	if !st.SessionEnded {
		t.Error("EndSession should set SessionEnded")
	}

	evs := decodeEvents(t, buf.Bytes())
	if len(evs) != 2 {
		t.Fatalf("want [handoff, end], got %+v", evs)
	}
	if h := evs[0].CommentList(); evs[0].Event != "snapshot" || len(h) != 1 || h[0].ID != "late" {
		t.Errorf("End session should flush the pending comment first, got %+v", evs[0])
	}
	if evs[1].Event != "end" {
		t.Errorf("terminator must be end, got %q", evs[1].Event)
	}

	select {
	case <-shutdown:
	case <-time.After(2 * time.Second):
		t.Fatal("EndSession did not request shutdown")
	}
}

// TestApproveAndEnd (#278): Approve and end runs End session's sequence (final
// snapshot, then end, then shutdown) and its end carries approved:true; a plain
// End session's end has no approved field and leaves SessionApproved false.
func TestApproveAndEnd(t *testing.T) {
	c, buf, shutdown := newStreamController(t)
	st, err := c.ApproveAndEnd(HandcarState{NextStep: "Commit", Comments: []Comment{regionComment("late", "left at the end")}}, regionCtx("approveAndEnd", nil))
	if err != nil {
		t.Fatalf("ApproveAndEnd: %v", err)
	}
	if !st.SessionEnded || !st.SessionApproved {
		t.Errorf("ended %v approved %v, want both", st.SessionEnded, st.SessionApproved)
	}
	evs := decodeEvents(t, buf.Bytes())
	if len(evs) != 2 || evs[0].Event != "snapshot" || evs[1].Event != "end" || !evs[1].Approved {
		t.Fatalf("want [snapshot, end approved], got %+v", evs)
	}
	if !strings.Contains(buf.String(), `"approved":true`) {
		t.Errorf("the end line lacks approved:true:\n%s", buf.String())
	}
	select {
	case <-shutdown:
	case <-time.After(2 * time.Second):
		t.Fatal("ApproveAndEnd did not request shutdown")
	}

	c2, buf2, _ := newStreamController(t)
	st2, err := c2.EndSession(HandcarState{}, regionCtx("endSession", nil))
	if err != nil {
		t.Fatal(err)
	}
	if st2.SessionApproved || strings.Contains(buf2.String(), "approved") {
		t.Errorf("a plain End session must not say approved: %v\n%s", st2.SessionApproved, buf2.String())
	}
}

// TestFlushHandoff_NilEmitterSafe pins the default (non-agent) regression: a nil
// emitter is safe — flushSnapshot persists the CSV and emits nothing rather than
// panicking.
func TestFlushHandoff_NilEmitterSafe(t *testing.T) {
	dir := t.TempDir()
	csvPath := filepath.Join(dir, "comments.csv")
	c := &HandcarController{
		ExternalMode: true,
		CSVPath:      csvPath,
		CSVWriter:    csv.NewWriter(csvPath),
		// Emitter nil, AgentMode false.
	}
	st := HandcarState{Comments: []Comment{regionComment("a", "x")}}
	if err := c.flushSnapshot(&st); err != nil {
		t.Fatalf("flushSnapshot with nil emitter: %v", err)
	}
}

// TestEmitSnapshot_PreservesQueueOrderAcrossEdit pins #207's order contract (see
// skill/reference.md) through the real path: save → comments.csv → emitSnapshot's
// reload. Saving an edit keeps the comment's place; an undone delete re-enters
// last. Ids run c, a, b so a sort by id fails too.
func TestEmitSnapshot_PreservesQueueOrderAcrossEdit(t *testing.T) {
	old := emitDebounce
	emitDebounce = time.Hour // no timer emit can interleave with the synchronous ones
	t.Cleanup(func() { emitDebounce = old })
	c, buf, _ := newStreamController(t)
	t.Cleanup(c.stopPendingEmit)
	lastSnapshot := func() []string {
		t.Helper()
		buf.Reset()
		c.emitSnapshot()
		evs := decodeEvents(t, buf.Bytes())
		if len(evs) != 1 {
			t.Fatalf("want 1 snapshot, got %d", len(evs))
		}
		return ids(evs[0].CommentList())
	}

	st := HandcarState{Comments: []Comment{regionComment("c", "first"), regionComment("a", "second"), regionComment("b", "third")}}
	if err := c.persist(st.Comments); err != nil {
		t.Fatal(err)
	}
	st.EditingCommentID, st.CommentMode, st.CurrentURL = "a", commentKindRegion, "/p"
	st.SelectionArea = Area{X: 0.3, Y: 0.3, W: 0.2, H: 0.1}
	var err error
	if st, err = c.addCommentBody(st, "second, reworded"); err != nil {
		t.Fatal(err)
	}
	if got, want := lastSnapshot(), []string{"c", "a", "b"}; !slices.Equal(got, want) {
		t.Fatalf("after saving an edit, snapshot = %v, want %v (#207: an edit must not move a comment)", got, want)
	}

	if st, err = c.DeleteComment(st, regionCtx("deleteComment", map[string]interface{}{"id": "c"})); err != nil {
		t.Fatal(err)
	}
	if _, err = c.UndoDelete(st, regionCtx("undoDelete", nil)); err != nil {
		t.Fatal(err)
	}
	if got, want := lastSnapshot(), []string{"a", "b", "c"}; !slices.Equal(got, want) {
		t.Fatalf("after delete + undo, snapshot = %v, want %v (the restored comment re-enters last)", got, want)
	}
}

// The approve button (ApproveLabel) ends a review only when an agent waits on
// it: a review with no agent is not ended by it, and an agent that named no
// next step is approved as with one. A question left unanswered asks first,
// and the dialog's "anyway" goes on.
func TestApproveAndEnd_NeedsAnAgent(t *testing.T) {
	c, buf, _ := newStreamController(t)
	got, err := c.ApproveAndEnd(HandcarState{}, regionCtx("approveAndEnd", nil))
	if err != nil || got.SessionEnded || got.Flash == "" || strings.Contains(buf.String(), `"end"`) {
		t.Errorf("no agent: ended %v flash %q err %v", got.SessionEnded, got.Flash, err)
	}
	ca, buf2, _ := newStreamController(t)
	got, err = ca.ApproveAndEnd(HandcarState{AgentMode: true}, regionCtx("approveAndEnd", nil))
	if err != nil || !got.SessionEnded || !strings.Contains(buf2.String(), `"approved":true`) {
		t.Errorf("an agent with no next step: ended %v err %v, events %s", got.SessionEnded, err, buf2.String())
	}
	// A setup question the asking tool reads for itself (NoWork) asks first;
	// the agent's own questions hold the button instead (TestNextStep_HoldAndBlock).
	waiting := HandcarState{NextStep: "Commit", QuestionSets: []QuestionSet{{ID: "q", NoWork: true, Steps: []QuestionStep{{ID: "s", Prompt: "Which?", Options: []QuestionOption{{Label: "a"}, {Label: "b"}}}}}}}
	if !waiting.NextStepWaits() {
		t.Error("an unanswered question does not show")
	}
	if got := waiting.NextStepWaitText(); got != "1 unanswered question" {
		t.Errorf("what waits: %q", got)
	}
	c2, _, _ := newStreamController(t)
	asked, err := c2.ApproveAndEnd(waiting, regionCtx("approveAndEnd", nil))
	if err != nil || asked.SessionEnded || !asked.ConfirmNextStep {
		t.Errorf("a question waiting did not ask first: ended %v asked %v err %v", asked.SessionEnded, asked.ConfirmNextStep, err)
	}
	if back, _ := c2.CancelNextStep(asked, regionCtx("cancelNextStep", nil)); back.ConfirmNextStep {
		t.Error("Go back left the dialog open")
	}
	if got, err := c2.ApproveAndEnd(asked, regionCtx("approveAndEnd", map[string]interface{}{"anyway": "1"})); err != nil || !got.SessionApproved || got.ConfirmNextStep {
		t.Errorf("anyway did not go on: approved %v err %v", got.SessionApproved, err)
	}
}
