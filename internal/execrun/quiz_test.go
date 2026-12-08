package execrun

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/livetemplate/prereview/internal/execrun/execruntest"
	"github.com/livetemplate/prereview/internal/review"
)

// toLastReview takes a run to its open last review, approved by no one yet.
func toLastReview(t *testing.T) (*session, *Run, string) {
	t.Helper()
	s, r, _ := toPR(t)
	commit(t, r, "Retry the login once")
	s.write(prFile, "# Retry the login once\n\nA failed refresh now retries.\n")
	out, r, err := s.call(true)
	if !errors.Is(err, ErrHandedOff) || r.Stage != StagePushReview {
		t.Fatalf("stage %q err %v\n%s", r.Stage, err, out)
	}
	return s, r, out
}

// The last review starts with the agent writing a quiz; the push waits for it,
// then for every answer.
func TestQuiz_UnansweredReopens(t *testing.T) {
	s, r, out := toLastReview(t)
	if !strings.Contains(out, "write a quiz for the reviewer") || !strings.Contains(out, `quiz --out "`+r.ReviewStore+`"`) || !strings.Contains(out, `file "push.md"`) {
		t.Fatalf("the last review does not ask for the quiz:\n%s", out)
	}
	// Approved with no quiz written: the review opens again and asks again.
	s.noQuiz = true
	s.approve()
	out, r, err := s.call(true)
	if !errors.Is(err, ErrHandedOff) || r.Stage != StagePushReview || !strings.Contains(out, "QUIZ   The agent has not written the quiz yet") || !strings.Contains(out, "write a quiz for the reviewer") {
		t.Fatalf("no quiz: stage %q err %v\n%s", r.Stage, err, out)
	}
	if len(s.forge.prs) != 0 {
		t.Fatal("pushed without a quiz")
	}
	// The quiz is there, unanswered: the page says so, and nothing is pushed.
	q := review.Quiz{ID: "q2", File: pushFile, Questions: []review.Question{{ID: "a", Kind: "line", Probe: "rationale", Prompt: "Why?", Options: []string{"x", "y"}, Why: "z", FromLine: 1, ToLine: 1, Side: "new"}}}
	if err := review.AppendJSONL(filepath.Join(r.ReviewStore, review.QuizFileName), q); err != nil {
		t.Fatal(err)
	}
	s.approve()
	out, r, _ = s.call(true)
	if r.Stage != StagePushReview || !strings.Contains(out, "1 quiz question still to answer") || strings.Contains(out, "write a quiz for the reviewer") {
		t.Fatalf("unanswered: stage %q\n%s", r.Stage, out)
	}
	if page := s.read(pushFile); !strings.Contains(page, "**Nothing was pushed: 1 quiz question still to answer. Then approve.**") {
		t.Errorf("the page does not say why:\n%s", page)
	}
	// Answered: the push goes on.
	if err := review.AppendJSONL(filepath.Join(r.ReviewStore, review.QuizAnswersFileName), review.QuizAnswer{QuizID: "q2", QuestionID: "a", Choice: 1, At: 1}); err != nil {
		t.Fatal(err)
	}
	s.approve()
	if out, r, err := s.call(true); err != nil || r.Stage != StageDone || r.QuizNote != "" {
		t.Fatalf("answered: stage %q err %v\n%s", r.Stage, err, out)
	}
}

// quiz: show lets a wrong answer through; quiz: block, from the reviewer or
// the repository, holds the push until it is right.
func TestQuiz_Setting(t *testing.T) {
	for _, c := range []struct {
		name   string
		block  bool
		repo   string
		pushed bool
	}{{"show", false, "", true}, {"block", true, "", false}, {"the repository says show", true, "quiz: show\n", true}, {"the repository says block", false, "quiz: block\n", false}} {
		t.Run(c.name, func(t *testing.T) {
			s, r, _ := toLastReview(t)
			if c.repo != "" {
				// Committed in the reviewer's checkout; the run's worktree is
				// the agent's, and is not read for it.
				if err := os.WriteFile(filepath.Join(r.Repo, ".prereview.yml"), []byte(c.repo), 0o600); err != nil {
					t.Fatal(err)
				}
				execruntest.Git(t, r.Repo, "add", ".prereview.yml")
				execruntest.Git(t, r.Repo, "-c", "user.name=t", "-c", "user.email=t@e", "commit", "-qm", "settings")
			}
			s.quizBlock = c.block
			s.noQuiz = true
			s.approve()
			s.answeredQuiz(r.ReviewStore, 1) // the wrong answer
			out, r, _ := s.call(true)
			if pushed := r.Stage == StageDone; pushed != c.pushed {
				t.Fatalf("pushed %v, want %v: stage %q\n%s", pushed, c.pushed, r.Stage, out)
			}
			if !c.pushed && !strings.Contains(out, "1 answer to get right (your setting is quiz: block)") {
				t.Errorf("no reason:\n%s", out)
			}
		})
	}
}

// An agent that never writes the quiz does not hold the push for ever.
func TestQuiz_NeverWrittenGoesOn(t *testing.T) {
	s, _, _ := toLastReview(t)
	s.noQuiz = true
	for i := 0; i < quizTries; i++ {
		s.approve()
		if _, r, _ := s.call(true); r.Stage != StagePushReview {
			t.Fatalf("try %d: stage %q", i+1, r.Stage)
		}
	}
	s.approve()
	if out, r, err := s.call(true); err != nil || r.Stage != StageDone {
		t.Fatalf("stage %q err %v\n%s", r.Stage, err, out)
	}
}

// The agent cannot turn the block off by writing the setting into its worktree.
func TestQuiz_WorktreeSettingIsNotRead(t *testing.T) {
	s, r, _ := toLastReview(t)
	if err := os.WriteFile(filepath.Join(r.Worktree, ".prereview.yml"), []byte("quiz: show\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if !(Deps{QuizBlock: true}).quizBlocks(t.Context(), r) {
		t.Fatal("the worktree's setting was read")
	}
	_ = s
}
