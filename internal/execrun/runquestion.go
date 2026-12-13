package execrun

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/livetemplate/prereview/internal/library"
	"github.com/livetemplate/prereview/internal/review"
)

// A stop that changed nothing has nothing to review: its question is asked on
// the run's page, under the timeline, and no review opens for it. The run
// writes the question to QuestionFile in its folder and waits; the page writes
// the reviewer's answer to AnswerFile.
const (
	QuestionFile = "question.json"
	AnswerFile   = "answer.json"
)

// StepPick is the answer to one step of a question: the option labels picked,
// and what the reviewer typed instead.
type StepPick struct {
	Picked []string `json:"picked,omitempty"`
	Typed  string   `json:"typed,omitempty"`
}

// PageAnswer is the reviewer's answer to the question set ID, by step id.
// Review: instead of answering, the reviewer asked to see the code first; the
// question then opens in a review of the branch.
type PageAnswer struct {
	ID     string              `json:"id"`
	Steps  map[string]StepPick `json:"steps,omitempty"`
	Review bool                `json:"review,omitempty"`
}

// ReviewQuestion records that the reviewer wants question qid, which run id
// waits on, asked in a review of the code instead of on the page.
func (s Store) ReviewQuestion(id, qid string) error {
	if q, ok := s.PendingQuestion(id); !ok || q.ID != qid {
		return ErrStaleQuestion
	}
	return writeJSON(filepath.Join(s.Dir(id), AnswerFile), PageAnswer{ID: qid, Review: true})
}

// ErrStaleQuestion is an answer to a question the run no longer asks.
var ErrStaleQuestion = errors.New("the run no longer asks that question")

// PendingQuestion is the question run id waits on at its page, if it waits on
// one: set, and not yet answered.
func (s Store) PendingQuestion(id string) (review.QuestionSet, bool) {
	q := s.question(id)
	return q, q.ID != "" && s.pageAnswer(id).ID != q.ID
}

// question is the question last put on run id's page, answered or not; the
// zero set when there is none.
func (s Store) question(id string) review.QuestionSet {
	return library.ReadJSON[review.QuestionSet](filepath.Join(s.Dir(id), QuestionFile))
}

// pageAnswer is the answer last given on run id's page.
func (s Store) pageAnswer(id string) PageAnswer {
	return library.ReadJSON[PageAnswer](filepath.Join(s.Dir(id), AnswerFile))
}

// AnswerQuestion records the reviewer's answer to question qid, which run id
// waits on; pick reads each step's answer. Every step needs an option or
// typed text, and an option must be one the step offers. An answer to any
// other question is ErrStaleQuestion: a page loaded for one question must not
// rule on the next.
func (s Store) AnswerQuestion(id, qid string, pick func(step string) StepPick) error {
	q, ok := s.PendingQuestion(id)
	if !ok || q.ID != qid {
		return ErrStaleQuestion
	}
	a := PageAnswer{ID: qid, Steps: map[string]StepPick{}}
	for _, step := range q.Steps {
		got := pick(step.ID)
		got.Typed = strings.TrimSpace(got.Typed)
		if len(got.Picked) == 0 && got.Typed == "" {
			return fmt.Errorf("%s: pick an option or type an answer", step.Header)
		}
		if len(got.Picked) > 1 && !step.Multi {
			return fmt.Errorf("%s: pick one option", step.Header)
		}
		for _, p := range got.Picked {
			if !slices.ContainsFunc(step.Options, func(o review.QuestionOption) bool { return o.Label == p }) {
				return fmt.Errorf("%s: %q is not an option", step.Header, p)
			}
		}
		a.Steps[step.ID] = got
	}
	return writeJSON(filepath.Join(s.Dir(id), AnswerFile), a)
}

// askOnPage puts q on the run's page and waits for the answer. A question
// already waiting there keeps its id, so an answer given while exec was not
// running still counts when it comes back.
func (d Deps) askOnPage(ctx context.Context, r *Run, q review.QuestionSet) (PageAnswer, error) {
	if old := d.Store.question(r.ID); old.ID != "" && sameSteps(old, q) {
		q.ID = old.ID
	}
	if a := d.Store.pageAnswer(r.ID); a.ID == q.ID {
		return a, d.answered(r)
	}
	if err := writeJSON(d.path(r, QuestionFile), q); err != nil {
		return PageAnswer{}, err
	}
	// The run page reads the question from the run's folder, and shows no
	// review: an earlier stop's is closed.
	if r.ReviewStore != "" {
		d.stopReview(r.ReviewStore)
	}
	page, err := d.Page(r)
	if err != nil {
		return PageAnswer{}, err
	}
	r.ReviewStore, r.ReviewLink, r.AskedQuestion, r.ShownLink = "", "", "", page.Link()
	if err := d.Store.Save(r); err != nil {
		return PageAnswer{}, err
	}
	fmt.Fprintf(d.Out, "ASK    on the run's page; this waits for the answer\n")
	d.announce(ctx, r, page)
	every := d.Poll
	if every <= 0 || every > time.Second {
		every = time.Second
	}
	for {
		if a := d.Store.pageAnswer(r.ID); a.ID == q.ID {
			return a, d.answered(r)
		}
		select {
		case <-ctx.Done():
			return PageAnswer{}, &StopError{Err: ctx.Err(), Reason: "The run stopped while its question waited on its page. `" + r.resume + "` asks it again; an answer given meanwhile counts."}
		case <-time.After(every):
		}
	}
}

// writeJSON writes v to path, private to the user.
func writeJSON(path string, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return library.WriteFileAtomic(path, data, 0o600)
}

// answered takes the question off the run's page.
func (d Deps) answered(r *Run) error {
	err := os.Remove(d.path(r, QuestionFile))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// sameSteps reports whether two questions ask the same thing.
func sameSteps(a, b review.QuestionSet) bool {
	x, _ := json.Marshal(a.Steps)
	y, _ := json.Marshal(b.Steps)
	return string(x) == string(y)
}

// nothingToReview reports whether the run has no new work to show: no
// repository holds a change it has not pushed, or, during a base merge, one
// the merge git makes on its own does not have. A bot's fix pushed unseen
// waits for the next code review or the merge page.
func nothingToReview(ctx context.Context, r *Run) (bool, error) {
	for i := range r.Repos() {
		var files []string
		if err := r.on(i, func() (err error) { files, err = changedFiles(ctx, r, r.unpushedFrom()); return err }); err != nil {
			return false, err
		}
		if len(files) > 0 {
			return false, nil
		}
	}
	return true, nil
}
