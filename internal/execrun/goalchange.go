package execrun

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/livetemplate/handcar/internal/library"
	"github.com/livetemplate/handcar/internal/review"
)

// A run's goal is approved before the work, and the work can show it was
// wrong. It can then be changed, only by the reviewer's approval: the agent
// proposes, and a change repeats no stage the run has passed.

const (
	// approvalFile is the one page a run with a plan is approved on: the goal,
	// then the plan. goal.md and plan.md are written from it on approval.
	approvalFile = "plan-and-goal.md"
	changeFile   = "goal-change.md"
	proposalFile = "goal-proposal.md"
	reasonFile   = "goal-proposal.reason"

	// planMarker divides the goal from the plan on the approval page. It is a
	// heading, so the reviewer sees where the locked goal ends.
	planMarker = "# The plan (not locked: it can change while the agent builds)"
	// goalTitle opens the goal's part of the page, so the two read as two.
	goalTitle = "# The goal (locked when you approve: what must be true at the end)"
	// goalMarker divides what prereview says about a change from the goal
	// that approving it accepts.
	goalMarker = "<!-- handcar: the new goal starts below this line -->"
	// oldGoalMarker is the line a page written by prereview, the tool's old
	// name, carries; cutGoal reads it too, so a run open across the upgrade
	// goes on.
	oldGoalMarker = "<!-- prereview: the new goal starts below this line -->"
)

// RequestGoalChange records the agent's proposed goal for run id. Like a pause
// request it takes no lock: a headless exec holds it while its agent works.
func (s Store) RequestGoalChange(id, goal, reason string) error {
	r, err := s.Load(id)
	if err != nil {
		return err
	}
	if r.Stage != StageBuild && r.Stage != StageCodeReview && r.Stage != StageFix {
		return fmt.Errorf("run %s is at %s; a goal change can be proposed during the build or the code review", id, r.Stage)
	}
	if r.GoalHash == "" {
		return fmt.Errorf("run %s has no approved goal to change", id)
	}
	// A proposal is the goal alone: it has no banner to excuse.
	if strings.Contains(goal, bannerEnd) {
		return errors.New("the proposed goal holds the line that ends a banner; send the goal alone")
	}
	if problems := goalProblems(goal); len(problems) > 0 {
		return fmt.Errorf("the proposed goal cannot be used: %s", strings.Join(problems, " "))
	}
	if strings.TrimSpace(reason) == "" {
		return errors.New("say why the goal must change")
	}
	if err := library.WriteFileAtomic(filepath.Join(s.Dir(id), reasonFile), []byte(strings.TrimSpace(reason)), 0o600); err != nil {
		return err
	}
	return library.WriteFileAtomic(filepath.Join(s.Dir(id), proposalFile), []byte(strings.TrimSpace(goal)+"\n"), 0o600)
}

// bannerShape is a banner exactly as withBanner writes one, at the very top:
// the title line, the quoted line, and the line that ends it.
var bannerShape = regexp.MustCompile(`^(# [^\n]*\n\n> [^\n]*\n\n)` + regexp.QuoteMeta(bannerEnd) + `\n`)

// goalProblems is every reason the goal in text cannot be used: its parts, and
// anything in it that a page does not show. A banner is excused only in its
// own shape at the top, and its words are searched too. Anywhere else the line
// that ends one is refused, like any other hidden text.
func goalProblems(text string) []string {
	problems := ParseGoal(text).Validate()
	head, body := "", text
	if m := bannerShape.FindStringSubmatch(text); m != nil {
		head, body = m[1], text[len(m[0]):]
	}
	for _, part := range []string{head, body} {
		if hidden := hiddenText(part); hidden != "" {
			return append(problems, "The goal holds something a page does not show. "+hidden)
		}
	}
	return problems
}

// pendingChange reports whether the agent has proposed a goal.
func (d Deps) pendingChange(r *Run) bool {
	_, err := os.Stat(d.path(r, proposalFile))
	return err == nil
}

// changeGoalFrom sends the run to the review of a goal change, to come back to
// where it was. Any change file from an earlier round is dropped.
func (d Deps) changeGoalFrom(r *Run, from Stage) Stage {
	_ = os.Remove(d.path(r, changeFile))
	r.ChangeFrom = from
	return StageGoalChange
}

// goalLines is the goal's lines that say something, headings left out.
func goalLines(text string) []string {
	var out []string
	g := ParseGoal(text)
	for _, part := range []struct {
		name  string
		lines []string
	}{{headDone, g.Done}, {headMust, g.Must}, {headCons, g.Constraints}, {headStop, g.Stop}} {
		for _, l := range part.lines {
			out = append(out, part.name+": "+l)
		}
	}
	return out
}

// goalDiff is the lines one goal drops ("- ") and the other adds ("+ "),
// nil when they say the same. The page's summary and the run's ruling on an
// unchanged goal both use it, so they cannot disagree.
func goalDiff(now, proposed string) []string {
	was, is := goalLines(now), goalLines(proposed)
	var diff []string
	for _, l := range was {
		if !slices.Contains(is, l) {
			diff = append(diff, "- "+l)
		}
	}
	for _, l := range is {
		if !slices.Contains(was, l) {
			diff = append(diff, "+ "+l)
		}
	}
	return diff
}

// changeSummary is what prereview says above a new goal: why, what differs,
// and which files stop being protected.
func changeSummary(r *Run, now, proposed, reason string) string {
	var b strings.Builder
	if reason != "" {
		// In a block, so the agent's words are text and nothing else; wrapped,
		// because a block does not wrap them on a phone.
		b.WriteString("## Why\n\n" + fenced("", wrap(reason, 48)) + "\n")
	}
	b.WriteString("## What changes\n\n")
	diff := goalDiff(now, proposed)
	if diff == nil {
		b.WriteString("Nothing yet. Comment on the goal below to change it. Approved as it is, the goal stays and the run goes back to where it was.\n\n")
	} else {
		b.WriteString(fenced("diff", strings.Join(diff, "\n")) + "\n")
	}
	// A lock the new goal drops accepts what has already changed under it.
	next := lockedFiles(ParseGoal(proposed), r.Dir())
	var dropped []string
	for _, f := range slices.Sorted(maps.Keys(r.Locked)) {
		if _, ok := next[f]; !ok {
			if sum, _ := fileHash(filepath.Join(r.Dir(), filepath.FromSlash(f))); sum != r.Locked[f] {
				f += " (already changed)"
			}
			dropped = append(dropped, f)
		}
	}
	if dropped != nil {
		b.WriteString("These files are no longer protected:\n\n" + fenced("", strings.Join(dropped, "\n")) + "\n")
	}
	return b.String()
}

// changeBanner opens the page of a goal change.
func changeBanner(r *Run, text string) string {
	return withBanner("Goal change: do you accept the new goal?",
		"Run "+r.ID+" asks to change the goal you approved. **"+nextStepAt(r, StageGoalChange)+"** accepts the goal at the bottom of this page. **End session** keeps the old one.", text)
}

// changePage is the whole page a change from now to proposed is approved on.
func changePage(r *Run, now, proposed, reason string) string {
	return changeBanner(r, changeSummary(r, now, proposed, reason)+goalMarker+"\n\n"+strings.TrimSpace(proposed))
}

// goalChange is the reviewer's ruling on a new goal. Approved, the run goes on
// against it: no passed stage is repeated, the checks run again, and an
// approval of the code under the old goal no longer counts.
func (d Deps) goalChange(ctx context.Context, r *Run) (Stage, error) {
	path := d.path(r, changeFile)
	now, err := os.ReadFile(d.path(r, goalFile))
	if err != nil {
		return "", err
	}
	why, _ := os.ReadFile(d.path(r, reasonFile))
	// From a pause the reviewer writes the change themselves, in comments on
	// the goal as it is; from the agent there is a proposal.
	fromPause := !d.pendingChange(r) && r.ChangeFrom == StagePaused
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		proposed := withoutBanner(string(now))
		if p, perr := os.ReadFile(d.path(r, proposalFile)); perr == nil {
			proposed = string(p)
		}
		data = []byte(changePage(r, string(now), proposed, string(why)))
		err = library.WriteFileAtomic(path, data, 0o600)
	}
	if err != nil {
		return "", err
	}
	before, current, found := cutGoal(string(data))
	if !found {
		return "", &StopError{Reason: "The goal change page lost the line that starts the new goal. Delete " + path + " and run `" + r.resume + "`."}
	}
	proposed := ParseGoal(current)
	asked := checksQuestionFor(proposed)
	if asked != nil {
		asked.File = changeFile
		asked.FromLine = strings.Count(before, "\n") + proposed.DoneLine
		asked.ToLine = asked.FromLine
	}
	approvedText, outcome, err := d.reviewOutcome(ctx, r, path, "the goal change", asked,
		"Change the goal only below the line `"+goalMarker+"`, as their comments ask, and keep the lines above it.")
	if err != nil && outcome != ReviewEndedUnapproved {
		return "", err
	}
	back := r.ChangeFrom
	finish := func() {
		_ = os.Remove(d.path(r, proposalFile))
		_ = os.Remove(d.path(r, reasonFile))
		_ = os.Remove(path)
		r.ChangeFrom = ""
	}
	if outcome == ReviewEndedUnapproved {
		if fromPause {
			return "", &StopError{Reason: "The goal change was not approved, so the goal stands. `" + r.resume + "` opens it again."}
		}
		finish()
		r.Notes = []string{"The reviewer did not accept the goal change. The goal stands as it was: work to it, or stop with exec pause and say why you cannot."}
		fmt.Fprintln(d.Out, "GOAL   the change was not accepted; the goal stands")
		return StageBuild, nil
	}
	_, next, _ := cutGoal(approvedText)
	next = strings.TrimSpace(next) + "\n"
	if problems := goalProblems(next); len(problems) > 0 {
		return "", &StopError{Reason: "The new goal cannot be used: " + strings.Join(problems, " ") + " `" + r.resume + "` opens it again."}
	}
	// What the page said above the goal must be what is true of that goal: the
	// file is one the agent edits. If it is not, the page is written again.
	if page := changePage(r, string(now), next, string(why)); strings.TrimSpace(page) != strings.TrimSpace(approvedText) {
		if err := library.WriteFileAtomic(path, []byte(page), 0o600); err != nil {
			return "", err
		}
		fmt.Fprintln(d.Out, "GOAL   the page no longer matched its new goal; it is shown again")
		return StageGoalChange, nil
	}
	// Approved with no change, nothing is ruled on: the run goes back to where
	// it was, and a pause asks its question again. An answer about the commands
	// or the stack that differs from the run's is a ruling, and is applied below.
	same := goalDiff(withoutBanner(string(now)), next) == nil
	if same && asked != nil {
		var err error
		if same, err = d.answersStand(r, asked); err != nil {
			return "", err // not knowing the answer must not drop it
		}
	}
	if same {
		finish()
		fmt.Fprintln(d.Out, "GOAL   approved with no change; the goal stands")
		if fromPause {
			return StagePaused, nil
		}
		r.Notes = []string{"The goal change was approved with no change. The goal stands as it was: work to it, or stop with exec pause and say why you cannot."}
		return StageBuild, nil
	}
	// A file the old goal protected and the new one still names keeps the
	// content it had at approval: a change made since is not accepted unseen.
	was := r.Locked
	// The change asked about its commands only: the stack answer stands.
	if err := d.acceptGoal(ctx, r, ParseGoal(next), checksQuestionFor(ParseGoal(next))); err != nil {
		return "", err
	}
	for file, sum := range was {
		if _, kept := r.Locked[file]; kept || namesFile(ParseGoal(next), file) {
			if r.Locked == nil {
				r.Locked = map[string]string{}
			}
			r.Locked[file] = sum
		}
	}
	if err := library.WriteFileAtomic(d.path(r, goalFile), []byte(next), 0o600); err != nil {
		return "", err
	}
	finish()
	// No approval given under the old goal counts, in any repository.
	for _, st := range r.Repos() {
		st.CodeApproved, st.Ship = "", ""
	}
	r.PushApproved, r.SendBacks, r.At = "", 0, 0
	r.clearPause() // the new goal answers the pause
	r.Notes = []string{"The goal changed, with the reviewer's approval. Read " + d.path(r, goalFile) + " again."}
	if back == StageCodeReview {
		return StageCheck, nil
	}
	// The work may not be finished: the agent carries on, then the checks run.
	return StageBuild, nil
}

// answersStand reports whether the reviewer's answer to the question asked
// on the goal change leaves the run's commands and stack as they are.
func (d Deps) answersStand(r *Run, asked *review.QuestionSet) (bool, error) {
	if asked.ID != r.AskedQuestion {
		return false, nil // acceptGoal stops on it
	}
	skip, stack, err := d.checksAnswer(r, asked)
	return skip == r.SkipChecks && stack == r.Stack, err
}

// wrap breaks text into lines of at most width characters where it has spaces.
func wrap(text string, width int) string {
	var out []string
	for _, line := range strings.Split(text, "\n") {
		cur := ""
		for _, word := range strings.Fields(line) {
			if cur != "" && len([]rune(cur))+1+len([]rune(word)) > width {
				out, cur = append(out, cur), ""
			}
			if cur != "" {
				cur += " "
			}
			cur += word
		}
		out = append(out, cur)
	}
	return strings.Join(out, "\n")
}

// cutGoal splits a goal change page at its marker line, new or old.
func cutGoal(page string) (before, goal string, found bool) {
	if before, goal, found = strings.Cut(page, goalMarker); found {
		return before, goal, true
	}
	return strings.Cut(page, oldGoalMarker)
}
