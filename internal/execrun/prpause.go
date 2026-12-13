package execrun

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/livetemplate/prereview/internal/review"
)

// A pause on the pull request asks what to do with the pull request, not
// with the build: keep watching it, merge it, or have the agent change
// something first.
const (
	keepWatching = "Keep watching"
	mergeNow     = "Merge now"
	// leaveAsIs is the option the run adds to each question the agent asks
	// on the pull request: the reviewer can always decline its choices.
	leaveAsIs = "Leave it as it is"
)

// onPullRequest: the run paused while it fixed what was said on its pull
// request, it asks on the run's page with no work to comment on, and
// nothing protected changed. The question is then about the pull request.
func onPullRequest(r *Run, onPage bool) bool {
	return r.PausedAt == StageFix && r.PR != "" && onPage && len(r.PausedFiles) == 0
}

// prStatus says how the pull request stands, in a sentence or two, or ""
// when it cannot be read cheaply. A host that a model reads is not asked:
// a status line is not worth an agent's turn.
func (d Deps) prStatus(ctx context.Context, r *Run) string {
	host := d.prHost(ctx, &r.RepoState)
	if host == nil || byModel(host) {
		return ""
	}
	info, err := host.PR(ctx, r.Worktree, r.PR)
	if err != nil {
		return ""
	}
	waiting := len(newItems(r, info))
	var s []string
	switch {
	case waiting == 1:
		s = append(s, "One comment on it is new since the agent's last round.")
	case waiting > 1:
		s = append(s, fmt.Sprintf("%d comments on it are new since the agent's last round.", waiting))
	default:
		s = append(s, "Nothing said on it waits for a change.")
	}
	switch {
	case len(info.Failing) > 0:
		s = append(s, "These checks fail: "+strings.Join(info.Failing, ", ")+".")
	case info.Pending:
		s = append(s, "Some of its checks are still running.")
	default:
		s = append(s, "Its checks pass.")
	}
	return strings.Join(s, " ")
}

// prQuestion turns the paused question into one about the pull request: its
// status, and options that say what each does there.
func (d Deps) prQuestion(ctx context.Context, r *Run, q *review.QuestionSet) {
	step := &q.Steps[len(q.Steps)-1]
	step.Prompt = "The run is paused on " + r.PR + ". " + r.PausedReason
	if status := d.prStatus(ctx, r); status != "" {
		step.Prompt += " " + status
	}
	step.Prompt += " What should happen?"
	var options []review.QuestionOption
	for _, o := range step.Options {
		if o.Label != giveInstructions {
			options = append(options, o)
			continue
		}
		options = append(options,
			review.QuestionOption{Label: keepWatching, Detail: "Nothing changes now. The run waits for the checks and for new comments, and opens the merge review when nothing is left. To have the agent change something first, type it below: that work goes through the checks and a code review."},
			review.QuestionOption{Label: mergeNow, Detail: "The merge review opens now, without waiting for the checks. Merge there merges the pull request; the host may refuse while a required check fails or runs."})
	}
	step.Options = options
	// Each of the agent's own questions can be declined.
	for i := range q.Steps[:len(q.Steps)-1] {
		s := &q.Steps[i]
		if len(s.Options) < 4 && !slices.ContainsFunc(s.Options, func(o review.QuestionOption) bool { return o.Label == leaveAsIs }) {
			s.Options = append(s.Options, review.QuestionOption{Label: leaveAsIs, Detail: "The agent changes nothing for this."})
		}
	}
}

// changeAsked reports whether the reviewer picked or typed, on any of the
// agent's questions, something other than leaving it as it is: that is work
// for the agent.
func changeAsked(r *Run, answer func(step string) ([]string, string, error)) (bool, error) {
	for _, step := range r.AgentAsk {
		picked, typed, err := answer(step.ID)
		if err != nil {
			return false, err
		}
		if typed != "" || slices.ContainsFunc(picked, func(p string) bool { return p != leaveAsIs }) {
			return true, nil
		}
	}
	return false, nil
}
