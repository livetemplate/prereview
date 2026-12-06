package review

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/livetemplate/prereview/internal/library"
)

// askHarness is a record harness with n rewrites recorded: lines 1 to n of a
// file of plain lines, each changed by the reviewer in its own window.
func askHarness(t *testing.T, n int) (*PrereviewController, PrereviewState, []library.EditRecord) {
	t.Helper()
	var body strings.Builder
	for i := 1; i <= 2*n; i++ {
		fmt.Fprintf(&body, "Line %d is in order to test.\n", i)
	}
	c, state := recordHarness(t, body.String())
	c.LibraryDir = filepath.Join(t.TempDir(), "library")
	for i := 0; i < n; i++ {
		state = editOps(t, c, state, map[string]any{"seq": i + 1, "set": state.EditIDs[2*i], "text": fmt.Sprintf("Line %d is to test.", 2*i+1)})
		c.closeEditWindows()
	}
	recs := library.LoadEditRecords(filepath.Dir(c.CSVPath))
	if len(recs) != n {
		t.Fatalf("%d records, want %d", len(recs), n)
	}
	return c, state, recs
}

// answer taps option i of the learner's question set, as the reviewer.
func answerOption(t *testing.T, c *PrereviewController, state PrereviewState, set QuestionSet, i int) PrereviewState {
	t.Helper()
	c.applyQuestions(&state)
	state, err := c.PickQuestionOption(state, checksCtx("pickQuestionOption", map[string]interface{}{"set": set.ID, "step": set.Steps[0].ID, "choice": i}))
	if err != nil {
		t.Fatal(err)
	}
	return state
}

// The reviewer's reason for an edit is evidence, and answering queues a
// learning job, so the learner reads it.
func TestLearnAsk_AnswerIsEvidence(t *testing.T) {
	c, state, recs := askHarness(t, 1)
	store := filepath.Dir(c.CSVPath)
	set, err := AskAboutEdit(store, "j1", recs[0].ID, []string{"Shorter is better", "Never write 'in order to'"})
	if err != nil {
		t.Fatal(err)
	}
	if n := len(set.Steps[0].Options); n != 3 || set.Steps[0].Options[2].Label != library.OneTimeFix || set.FromLine != 1 || set.File != "doc.md" {
		t.Fatalf("the question: %+v, want the two reasons and the one-time-fix option, on line 1", set)
	}
	if _, err := library.Resolve(store + ":" + set.ID); err == nil || !strings.Contains(err.Error(), "not answered") {
		t.Fatalf("an unanswered question resolved, or the reason is missing: %v", err)
	}
	answerOption(t, c, state, set, 1)
	ev, err := library.Resolve(store + ":" + set.ID)
	if err != nil {
		t.Fatal(err)
	}
	if ev.Kind != library.EvidenceAnswer || ev.Quote != "Never write 'in order to'" || ev.Before != recs[0].Before || ev.After != recs[0].After || ev.Line != 1 {
		t.Fatalf("the answer as evidence: %+v", ev)
	}
	jobs := library.OpenJobs(c.LibraryDir)
	if len(jobs) != 1 || len(jobs[0].Stores) != 1 || jobs[0].Stores[0] != store {
		t.Fatalf("learning jobs after the answer: %+v, want one for this review", jobs)
	}
	if p := library.ExtractionPrompt(jobs[0], nil); !strings.Contains(p, "question-answers.jsonl") || !strings.Contains(p, store) {
		t.Fatal("the job does not name the answers or the store")
	}
}

// "A one-time fix, no rule" marks the record: it is evidence of nothing and is
// never counted as a signal again.
func TestLearnAsk_OneTimeFixMarksNoRule(t *testing.T) {
	c, state, recs := askHarness(t, 1)
	store := filepath.Dir(c.CSVPath)
	if n := library.ReviewerSignals(store); n != 1 {
		t.Fatalf("%d signals before, want the one edit", n)
	}
	set, err := AskAboutEdit(store, "j1", recs[0].ID, []string{"Shorter is better", "Never write 'in order to'"})
	if err != nil {
		t.Fatal(err)
	}
	answerOption(t, c, state, set, 2)
	if got := library.LoadEditRecords(store); len(got) != 1 || !got[0].NoRule {
		t.Fatalf("the record after the answer: %+v, want it marked no_rule", got)
	}
	if n := library.ReviewerSignals(store); n != 0 {
		t.Fatalf("%d signals after a one-time fix, want none", n)
	}
	for _, id := range []string{set.ID, recs[0].ID} {
		if _, err := library.Resolve(store + ":" + id); err == nil || !strings.Contains(err.Error(), "one-time fix") {
			t.Fatalf("%s resolved after a one-time fix, or the reason is missing: %v", id, err)
		}
	}
	if jobs := library.OpenJobs(c.LibraryDir); len(jobs) != 0 {
		t.Fatalf("a one-time fix queued a learning job: %+v", jobs)
	}
}

// A job asks two questions at most, and a record is asked about once.
func TestLearnAsk_Limits(t *testing.T) {
	c, _, recs := askHarness(t, 3)
	store := filepath.Dir(c.CSVPath)
	reasons := []string{"Shorter is better", "Never write 'in order to'"}
	for i := 0; i < 2; i++ {
		if _, err := AskAboutEdit(store, "j1", recs[i].ID, reasons); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := AskAboutEdit(store, "j1", recs[2].ID, reasons); err == nil || !strings.Contains(err.Error(), "limit") {
		t.Fatalf("a third question in one job: %v, want it refused", err)
	}
	if _, err := AskAboutEdit(store, "j2", recs[0].ID, reasons); err == nil || !strings.Contains(err.Error(), "asked about before") {
		t.Fatalf("a second question about one record: %v, want it refused", err)
	}
	if _, err := AskAboutEdit(store, "j2", recs[2].ID, []string{"only one reason"}); err == nil {
		t.Fatal("a question with one reason was written")
	}
	if _, err := AskAboutEdit(store, "j2", "e-none", reasons); err == nil {
		t.Fatal("a question about a record that does not exist was written")
	}
	if _, err := AskAboutEdit(store, "j2", recs[2].ID, reasons); err != nil {
		t.Fatalf("another job may ask about another record: %v", err)
	}
}

// The learner's question and its answer are for the learner. The agent's
// snapshot carries neither, and the Queue does not list the set.
func TestStream_LearnerQuestionNotInSnapshot(t *testing.T) {
	c, state, recs := askHarness(t, 1)
	store := filepath.Dir(c.CSVPath)
	set, err := AskAboutEdit(store, "j1", recs[0].ID, []string{"Shorter is better", "Never write 'in order to'"})
	if err != nil {
		t.Fatal(err)
	}
	state = answerOption(t, c, state, set, 0)
	c.applyQuestions(&state)
	if qs := state.streamQuestions(state.Threads()); len(qs) != 0 {
		t.Fatalf("the agent's snapshot carries the learner's question: %+v", qs)
	}
	if all, err := LoadQuestions(c.CSVPath, true); err != nil || len(all) != 0 {
		t.Fatalf("`prereview questions --all` lists the learner's question: %+v (%v)", all, err)
	}
	if sets := state.scopedQuestionSets(); len(sets) != 0 || len(state.shownQuestionSets()) != 1 {
		t.Fatalf("the agent's sets: %d, the sets with a card: %d; want 0 and 1", len(sets), len(state.shownQuestionSets()))
	}
	if !state.QuestionsDone[set.ID] {
		t.Fatal("an answered learner question is not done")
	}
}

// Leaving Editing mode after a rewrite starts a learning job at once, with one
// signal and not five: the learner may ask why, and the reviewer still knows.
// A sitting that rewrote nothing starts none, and neither does one with
// "Learn after each review" off.
func TestLearn_DoneAfterARewriteStartsAJob(t *testing.T) {
	c, state := recordHarness(t, recordDoc)
	c.LibraryDir = filepath.Join(t.TempDir(), "library")
	store := filepath.Dir(c.CSVPath)
	open := func() []library.Job { return library.OpenJobs(c.LibraryDir) }

	// New text only: no record, so no job.
	state = editOps(t, c, state, map[string]any{"seq": 1, "after": state.EditIDs[4], "insert": []any{map[string]any{"id": "n1", "text": "A new line."}}})
	c.setEditing(&state, false)
	if jobs := open(); len(jobs) != 0 {
		t.Fatalf("a sitting with no rewrite started a job: %+v", jobs)
	}

	// One rewrite, recorded when the edits settle and not at Done: still a job at Done.
	c.setEditing(&state, true)
	state = editOps(t, c, state, map[string]any{"seq": 2, "set": state.EditIDs[2], "text": "Run it to start the review."})
	c.closeEditWindows() // as the watcher does when the edits settle
	if jobs := open(); len(jobs) != 0 {
		t.Fatalf("a job started before the reviewer left Editing mode: %+v", jobs)
	}
	c.setEditing(&state, false)
	jobs := open()
	if len(jobs) != 1 || len(jobs[0].Stores) != 1 || jobs[0].Stores[0] != store {
		t.Fatalf("jobs after Done: %+v, want one for this review", jobs)
	}
	if err := library.FinishJob(c.LibraryDir, jobs[0].ID); err != nil {
		t.Fatal(err)
	}

	// The same with "Learn after each review" off: no job.
	if err := saveUIPrefs(c.UIPrefsPath, UIPrefs{AutoLearnOff: true}); err != nil {
		t.Fatal(err)
	}
	c.setEditing(&state, true)
	state = editOps(t, c, state, map[string]any{"seq": 3, "set": state.EditIDs[4], "text": "The second paragraph changed."})
	c.setEditing(&state, false)
	if jobs := open(); len(jobs) != 0 {
		t.Fatalf("a job started with the setting off: %+v", jobs)
	}
}
