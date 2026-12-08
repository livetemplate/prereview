package execrun

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/livetemplate/prereview/internal/library"
	"github.com/livetemplate/prereview/internal/skills"
)

// learnTries is how many times a learning task is handed out before the run
// goes on without it.
const learnTries = 2

// learnFrom notes an approved review to learn from, once.
func (r *Run) learnFrom(store string) {
	if !r.Learns || store == "" || slices.ContainsFunc(r.ToLearn, func(l ToLearn) bool { return l.Store == store }) {
		return
	}
	r.ToLearn = append(r.ToLearn, ToLearn{Store: store, Stage: r.Stage})
}

// learnFirst has every approved review learned from before act runs.
func (d Deps) learnFirst(act Action) Action {
	return func(ctx context.Context, r *Run) (Stage, error) {
		if err := d.learn(ctx, r); err != nil {
			return "", err
		}
		return act(ctx, r)
	}
}

// learn works the run's learning jobs, oldest first. A job is learned from by
// a task of its own: in a session the agent is handed it; headless, Claude
// Code runs it able to read and run the `prereview learn` commands and nothing
// else. Learning never stops the run: a task that does not finish is handed
// out once more, then noted on the timeline and left.
func (d Deps) learn(ctx context.Context, r *Run) error {
	for len(r.ToLearn) > 0 {
		l := &r.ToLearn[0]
		if l.Handed {
			// `exec next` after the learning task: that hand-off is settled.
			l.Handed, r.Handed = false, false
		}
		if d.Library == "" {
			r.ToLearn = nil
			return nil
		}
		if l.Job == "" {
			id, ok, err := d.claimLearning(l.Store)
			if err != nil {
				d.learnSkipped(r, "Learning from the review at "+string(l.Stage)+" could not start: "+err.Error())
				continue
			}
			if !ok {
				// Another learner holds the job, or it is done: it is in hand.
				r.ToLearn = r.ToLearn[1:]
				continue
			}
			l.Job = id
		}
		if j, ok := library.JobByID(d.Library, l.Job); !ok || j.Op != library.JobDone {
			if l.Tries >= learnTries {
				d.learnSkipped(r, "Learning from the review at "+string(l.Stage)+" did not finish; the run went on.")
				continue
			}
			l.Tries++
			if err := d.learnTask(ctx, r, *l); err != nil {
				if errors.Is(err, ErrHandedOff) {
					l.Handed = true
				}
				return err
			}
			continue // look at the job again
		}
		d.Store.record(r.ID, Entry{Note: "Learned from your review at " + string(l.Stage) + "."})
		r.ToLearn = r.ToLearn[1:]
	}
	return nil
}

// claimLearning takes the open job for store, queuing one when the review
// server has not.
func (d Deps) claimLearning(store string) (string, bool, error) {
	j, ok := library.OpenJobFor(d.Library, store)
	if !ok {
		var err error
		if j, _, err = library.QueueJob(d.Library, library.Job{Stores: []string{store}, AutoAccept: d.AutoAccept, Server: store}, false); err != nil {
			return "", false, err
		}
		if err := library.RecordExtraction(d.Library, store, library.ReviewerSignals(store)); err != nil {
			return "", false, err
		}
	}
	claimed, ok, err := library.ClaimJobByID(d.Library, j.ID)
	return claimed.ID, ok, err
}

// learnTask hands out or runs the task for l. A task the agent failed is not
// an error: the job is looked at again, and tried once more.
func (d Deps) learnTask(ctx context.Context, r *Run, l ToLearn) error {
	j, ok := library.JobByID(d.Library, l.Job)
	if !ok {
		return nil
	}
	// The stage's own notes are for the stage's task, not this one.
	notes := r.Notes
	r.Notes = nil
	err := d.do(ctx, r, Task{Kind: TaskLearn, Store: l.Store, Library: d.Library,
		Text: library.ExtractionPrompt(j, library.LoadLearnings(d.Library))})
	r.Notes = notes
	var failed *AgentError
	if errors.As(err, &failed) {
		return nil
	}
	return err
}

func (d Deps) learnSkipped(r *Run, note string) {
	d.Store.record(r.ID, Entry{Note: note})
	r.ToLearn = r.ToLearn[1:]
}

// draftKinds is which kind of learned text each draft is.
var draftKinds = map[string]string{goalFile: library.GoalText.Kind, planFile: library.PlanText.Kind, prFile: library.PRText.Kind}

// skillsFor names the reviewer's learned skills to load before writing the
// file name: Writing, then the kind's own. Empty when there are none.
func (d Deps) skillsFor(name string) string {
	if d.Library == "" {
		return ""
	}
	return strings.Join(skills.WriteWithFor(d.Library)[draftKinds[name]], ", ")
}
