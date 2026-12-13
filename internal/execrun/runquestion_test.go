package execrun

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/livetemplate/prereview/internal/review"
)

// answerOnPage waits for the run to ask on its page, then answers as the
// page's form does.
func answerOnPage(t *testing.T, s *session, steps map[string]StepPick) <-chan error {
	t.Helper()
	done := make(chan error, 1)
	go func() {
		deadline := time.Now().Add(10 * time.Second)
		for time.Now().Before(deadline) {
			if q, ok := s.store.PendingQuestion(s.id); ok {
				done <- s.store.AnswerQuestion(s.id, q.ID, func(step string) StepPick { return steps[step] })
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
		done <- errors.New("the run never asked on its page")
	}()
	return done
}

// A pause with no work to show asks on the run's page: no review opens, the
// options say to type instructions rather than comment, and the answer moves
// the run on with what the reviewer typed and what they told the agent.
func TestPaused_NothingChangedAsksOnThePage(t *testing.T) {
	s := toApproval(t)
	s.toBuildFromApproval()
	s.page = true
	if err := s.store.RequestAsk(s.id, []review.QuestionStep{{Prompt: "Which cookie name?", Options: []review.QuestionOption{{Label: "session"}, {Label: "auth"}}}}); err != nil {
		t.Fatal(err)
	}
	opened := len(s.reviews.bases)
	answered := answerOnPage(t, s, map[string]StepPick{"agent-1": {Picked: []string{"auth"}}, pausedStep: {Picked: []string{giveInstructions}, Typed: "keep the old name as an alias"}})
	out, r, err := s.call(true)
	if aerr := <-answered; aerr != nil {
		t.Fatal(aerr)
	}
	if !errors.Is(err, ErrHandedOff) || r.Stage != StageBuild {
		t.Fatalf("after the answer: stage %q err %v\n%s", r.Stage, err, out)
	}
	if len(s.reviews.bases) != opened || len(s.reviews.acks) != 0 {
		t.Errorf("a review opened for a pause with nothing to show: %d opened, acks %v", len(s.reviews.bases)-opened, s.reviews.acks)
	}
	for _, want := range []string{"ASK    on the run's page", "READY  http://100.64.0.1:4000/?token=page", "You asked: Which cookie name? The reviewer answered: auth", "The reviewer wrote: keep the old name as an alias"} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, "comments --out") {
		t.Errorf("the task points at a review's comments, and there is none:\n%s", out)
	}
	if _, ok := s.store.PendingQuestion(s.id); ok {
		t.Error("the question stays on the page after it was answered")
	}
	if len(s.notes.notices) == 0 {
		t.Error("the reviewer was not told the run needs them")
	}
}

// The page's question tells the reviewer to type what the agent should do:
// there is nothing on it to comment on.
func TestPausedQuestion_OnPageSaysType(t *testing.T) {
	for _, d := range []review.QuestionOption{pausedQuestionFor("q", "", "why", nil, nil, false, true).Steps[0].Options[0], pausedQuestionFor("q", "", "why", nil, nil, true, true).Steps[0].Options[0]} {
		if strings.Contains(d.Detail, "comment on the work") || !strings.Contains(d.Detail, "type it below") {
			t.Errorf("%s: %q", d.Label, d.Detail)
		}
	}
}

// An answer is checked against the question it names.
func TestAnswerQuestion_Checks(t *testing.T) {
	s := toApproval(t)
	q := pausedQuestionFor("exec-paused-x", "", "why", nil, nil, false, true)
	if err := writeJSON(filepath.Join(s.store.Dir(s.id), QuestionFile), q); err != nil {
		t.Fatal(err)
	}
	answer := func(p StepPick) func(string) StepPick { return func(string) StepPick { return p } }
	for name, p := range map[string]StepPick{
		"empty":         {},
		"not an option": {Picked: []string{"Merge it"}},
		"two picks":     {Picked: []string{giveInstructions, abandonRun}},
	} {
		if err := s.store.AnswerQuestion(s.id, q.ID, answer(p)); err == nil || errors.Is(err, ErrStaleQuestion) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := s.store.AnswerQuestion(s.id, "exec-paused-y", answer(StepPick{Picked: []string{abandonRun}})); !errors.Is(err, ErrStaleQuestion) {
		t.Errorf("another question: %v", err)
	}
	if err := s.store.AnswerQuestion(s.id, q.ID, answer(StepPick{Typed: "  wait for the vault  "})); err != nil {
		t.Errorf("a typed answer: %v", err)
	}
	if got := s.store.pageAnswer(s.id).Steps[pausedStep].Typed; got != "wait for the vault" {
		t.Errorf("the typed answer is kept as %q", got)
	}
}
