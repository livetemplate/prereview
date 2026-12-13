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
	keepWatching = "Merge when checks pass"
	mergeNow     = "Merge now"
	// leaveAsIs is the option the run adds to each question the agent asks
	// on the pull request: the reviewer can always decline its choices.
	leaveAsIs = "Leave it as it is"
)

// onPullRequest: the run paused while it fixed what was said on its pull
// request, it asks on the run's page with no new work to show, and nothing
// protected changed. The question is then about the pull request, on the
// page and in a review the reviewer opens from it.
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
	s := []string{"no comment waits for a change"}
	if n := len(newItems(r, info)); n == 1 {
		s[0] = "1 new comment"
	} else if n > 1 {
		s[0] = fmt.Sprintf("%d new comments", n)
	}
	switch {
	case len(info.Failing) > 0:
		s = append(s, "failing: "+strings.Join(info.Failing, ", "))
	case info.Pending:
		s = append(s, "checks still running")
	default:
		s = append(s, "checks pass")
	}
	return strings.Join(s, " · ")
}

// prName is the pull request as a short name: "#597" for a link that ends
// in its number, else the link.
func prName(url string) string {
	n := url[strings.LastIndex(url, "/")+1:]
	if n != "" && strings.Trim(n, "0123456789") == "" {
		return "#" + n
	}
	return url
}

// prQuestion turns the paused question into one about the pull request: its
// status, and options that say what each does there.
//
// In the review the reviewer opens from the page, their comments are the
// instructions: Carry on hands them to the agent, and the merge options say
// that comments are not acted on.
func (d Deps) prQuestion(ctx context.Context, r *Run, q *review.QuestionSet, onPage bool) {
	// The agent's own question carries its point; the run's step is short:
	// where the pull request stands, and what to do with it.
	step := &q.Steps[len(q.Steps)-1]
	step.Header = "Pull request"
	step.Prompt = "Paused on " + prName(r.PR)
	if status := d.prStatus(ctx, r); status != "" {
		step.Prompt += " · " + status
	}
	step.Prompt += "."
	if len(q.Steps) == 1 {
		step.Prompt += " " + r.PausedReason
	}
	if onPage {
		step.Options = []review.QuestionOption{
			{Label: keepWatching, Detail: "The agent fixes new comments; the merge review opens when the checks pass. To have it change something first, type it below."},
			{Label: mergeNow, Detail: "The merge review opens now."},
			{Label: changeGoal, Detail: "Comment on the goal. Nothing approved is redone."},
			{Label: abandonRun, Detail: "Nothing is merged. The branch is kept."},
		}
	} else {
		step.Options = []review.QuestionOption{
			{Label: giveInstructions, Detail: "The agent works on your comments here, then the checks and a code review."},
			{Label: keepWatching, Detail: "Your comments here are not acted on. The merge review opens when the checks pass."},
			{Label: mergeNow, Detail: "Your comments here are not acted on. The merge review opens now."},
			{Label: abandonRun, Detail: "Nothing is merged. The branch is kept."},
		}
	}
	// Each of the agent's own questions can be declined.
	for i := range q.Steps[:len(q.Steps)-1] {
		s := &q.Steps[i]
		if len(s.Options) < 4 && !slices.ContainsFunc(s.Options, func(o review.QuestionOption) bool { return o.Label == leaveAsIs }) {
			s.Options = append(s.Options, review.QuestionOption{Label: leaveAsIs, Detail: "No change."})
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

// ReleasePause is a pause where a check on Repo's pull request PR fails after
// the pull requests of Merged were merged: the change may need a release, and
// Repo may need to require it.
type ReleasePause struct {
	Repo   string   `json:"repo"`
	PR     string   `json:"pr"`
	Checks []string `json:"checks,omitempty"`
	Merged []string `json:"merged,omitempty"`
}

const (
	updateDependency = "Update the dependency"
	waitForRelease   = "Wait for a release"
)

// releaseQuestion turns the paused question into one about the failing check:
// what fails and why, and what can be done about it.
func releaseQuestion(rel *ReleasePause, q *review.QuestionSet) {
	merged := strings.Join(rel.Merged, " and ")
	step := &q.Steps[len(q.Steps)-1]
	step.Header = "Failing check"
	step.Prompt = fmt.Sprintf("Paused on %s %s · %s fails after %s merged. %s may build against the released %s, which does not have the change yet.",
		rel.Repo, prName(rel.PR), strings.Join(rel.Checks, ", "), merged, rel.Repo, merged)
	step.Options = []review.QuestionOption{
		{Label: updateDependency, Detail: fmt.Sprintf("The agent makes %s require the newest release of %s, then the checks and a code review. Release %s first.", rel.Repo, merged, merged)},
		{Label: waitForRelease, Detail: "The run goes on watching. Nothing re-runs the check by itself: after the release, re-run it on the host."},
		{Label: changeGoal, Detail: "Comment on the goal. Nothing approved is redone."},
		{Label: abandonRun, Detail: "Nothing more is merged. The branches are kept."},
	}
}

// dependencyNote is the agent's task for Update the dependency.
func dependencyNote(rel *ReleasePause) string {
	merged := strings.Join(rel.Merged, " and ")
	return fmt.Sprintf("A check on %s (%s) fails after %s was merged: %s builds against the released %s. Make %s require the newest released version of %s, in its module or package file and lock file, and change nothing else. If no release has the merged change yet, stop with exec pause and say so.",
		rel.PR, strings.Join(rel.Checks, ", "), merged, rel.Repo, merged, rel.Repo, merged)
}
