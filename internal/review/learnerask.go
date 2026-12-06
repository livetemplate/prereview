package review

import (
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/livetemplate/prereview/internal/library"
)

// The learner asks why (#304 M4).
//
// An edit record says what the reviewer changed and not why. When the learner
// sees two lessons that fit one edit, or an edit with nothing beside it, a
// guess would put a wrong rule into everything the agent writes afterwards. So
// it asks: `prereview learn ask` puts a question card on the edited line, with
// two or three reasons to tap. The answer is evidence for a lesson. The last
// option, which the server adds, says the edit was a one-time fix: the record
// is then marked and never counted again.

// The limits of the learner's questions.
const (
	// LearnAskPerJob is how many questions one learning job may ask: more than
	// that after a writing session is a quiz, not help.
	LearnAskPerJob   = 2
	learnAskMinGiven = 2 // reasons the learner gives; the server adds the last option
	learnAskMaxGiven = 3
)

// learnAskPrompt is the question on the card.
const learnAskPrompt = "Why did you change this?"

// AskAboutEdit writes the question the learning job asks about edit record
// editID of store: a card on the edited line, with reasons as its options and
// the one-time-fix option after them. It refuses a job that has asked
// LearnAskPerJob questions, a record that was asked about before, and a record
// the reviewer already called a one-time fix.
func AskAboutEdit(store, job, editID string, reasons []string) (QuestionSet, error) {
	var rec library.EditRecord
	found := false
	for _, r := range library.LoadEditRecords(store) {
		if r.ID == editID {
			rec, found = r, true
		}
	}
	switch {
	case !found:
		return QuestionSet{}, fmt.Errorf("no edit record %s in %s", editID, store)
	case rec.NoRule:
		return QuestionSet{}, fmt.Errorf("the reviewer said edit %s was a one-time fix; there is nothing to ask", editID)
	case len(reasons) < learnAskMinGiven || len(reasons) > learnAskMaxGiven:
		return QuestionSet{}, fmt.Errorf("give %d or %d reasons with --option, each a lesson the edit could mean (got %d)", learnAskMinGiven, learnAskMaxGiven, len(reasons))
	}
	asked := 0
	for _, q := range library.LearnerQuestions(store) {
		if q.Edit == editID {
			return QuestionSet{}, fmt.Errorf("edit %s was asked about before (question %s); a record is asked about once", editID, q.ID)
		}
		if q.Job == job {
			asked++
		}
	}
	if asked >= LearnAskPerJob {
		return QuestionSet{}, fmt.Errorf("job %s has asked %d questions, which is the limit for one job", job, asked)
	}
	step := QuestionStep{Prompt: learnAskPrompt}
	for _, r := range reasons {
		r = strings.TrimSpace(r)
		if r == "" || strings.EqualFold(r, library.OneTimeFix) {
			return QuestionSet{}, errors.New("an --option is empty, or repeats the one-time-fix option that is always added")
		}
		step.Options = append(step.Options, QuestionOption{Label: r})
	}
	step.Options = append(step.Options, QuestionOption{Label: library.OneTimeFix})
	last := rec.Line + max(strings.Count(rec.After, "\n"), 0)
	set := NormalizeQuestionSet(QuestionSet{File: rec.File, Kind: QuestionKindLine, FromLine: rec.Line, ToLine: last, Side: "new",
		Steps: []QuestionStep{step}, CreatedAt: time.Now().UTC().Format(time.RFC3339Nano), Edit: editID, Job: job})
	if err := ValidateQuestionSet(set); err != nil {
		return QuestionSet{}, err
	}
	if err := AppendJSONL(filepath.Join(store, QuestionsFileName), set); err != nil {
		return QuestionSet{}, err
	}
	return set, nil
}

// learnerAnswered runs when the reviewer answers a question the learner asked.
// The one-time-fix option marks the edit's record, so it is evidence of
// nothing from now on. Any other answer is a reason, which is evidence: a
// learning job is queued for this review, so the learner reads it.
func (c *PrereviewController) learnerAnswered(set QuestionSet, a QuestionAnswer) {
	if c.CSVPath == "" || len(set.Steps) == 0 {
		return
	}
	store := filepath.Dir(c.CSVPath)
	opts := set.Steps[0].Options
	if a.Other == "" && len(a.Picked) == 1 && a.Picked[0] == len(opts)-1 && opts[a.Picked[0]].Label == library.OneTimeFix {
		if err := library.AppendEditRecords(store, []library.EditRecord{{ID: set.Edit, NoRule: true}}); err != nil {
			slog.Warn("mark edit record as a one-time fix", "err", err)
		}
		return
	}
	if c.LibraryDir == "" || slices.ContainsFunc(c.openJobs(), func(j library.Job) bool { return slices.Contains(j.Stores, store) }) {
		return // no library to learn into, or an open job already reads this review
	}
	prefs := loadUIPrefs(c.UIPrefsPath)
	if _, err := c.queueLearnJob([]string{store}, map[string]int{store: library.ReviewerSignals(store)}, !prefs.AutoAcceptOff, false); err != nil {
		slog.Warn("queue a learning job for the reviewer's answer", "err", err)
	}
}
