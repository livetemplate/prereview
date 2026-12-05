package execrun

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/livetemplate/prereview/internal/review"
)

const (
	// MaxSendBacks is how many times in a row a failed check sends the work
	// back to the agent before the reviewer is called.
	MaxSendBacks = 1
	// CheckTimeout bounds one check command.
	CheckTimeout = 10 * time.Minute
	// checkOutputTail is how much of a failed check's output the agent and the
	// reviewer are shown: its end, where the failure is.
	checkOutputTail = 4000

	pausedQuestion   = "exec-paused-"
	giveInstructions = "Give instructions"
	changeGoal       = "Change the goal"
	abandonRun       = "Abandon the run"
)

// build has the agent do the work. It is one "goal run": the agent works until
// it believes the goal holds, or stops on an exit condition with `exec pause`.
func (d Deps) build(ctx context.Context, r *Run) (Stage, error) {
	goal, err := os.ReadFile(d.path(r, goalFile))
	if err != nil {
		return "", err
	}
	data := map[string]any{"Run": r.ID, "Dir": r.Worktree, "GoalPath": d.path(r, goalFile), "PlanPath": "", "Checks": []string(nil)}
	if !r.NoPlan {
		data["PlanPath"] = d.path(r, planFile)
	}
	if !r.SkipChecks {
		data["Checks"] = ParseGoal(string(goal)).Checks()
	}
	if err := d.do(ctx, r, prompt("build", data)); err != nil {
		return "", err
	}
	r.GoalRuns++
	return StageCheck, nil
}

// check decides whether the work can go to the reviewer. It does not take the
// agent's word: it confirms the goal is still the one approved, that no file
// the goal protects has changed, and runs the goal's commands itself.
func (d Deps) check(ctx context.Context, r *Run) (Stage, error) {
	goal, err := os.ReadFile(d.path(r, goalFile))
	if err != nil {
		return "", err
	}
	g := ParseGoal(string(goal))
	if g.Hash() != r.GoalHash {
		return r.Pause("The goal was changed after you approved it. Nothing was checked against the changed goal."), nil
	}
	if changed := changedLocked(r); len(changed) > 0 {
		return r.Pause("The goal says these must stay as they are, and they changed: " + strings.Join(changed, ", ") + "."), nil
	}
	if r.SkipChecks {
		return StageCodeReview, nil
	}
	for _, cmd := range g.Checks() {
		out, err := runCheck(ctx, r.Worktree, cmd)
		if err == nil {
			fmt.Fprintf(d.Out, "CHECK  %s   ok\n", cmd)
			continue
		}
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		fmt.Fprintf(d.Out, "CHECK  %s   FAILED\n", cmd)
		failure := fmt.Sprintf("`%s` failed (%v). The end of its output:\n%s", cmd, err, out)
		if r.SendBacks < MaxSendBacks {
			// A failing check is work the agent can do: once, without the reviewer.
			r.SendBacks++
			r.Problems = []string{failure}
			return StageBuild, nil
		}
		return r.Pause(fmt.Sprintf("The agent said the work was done, and a check still fails after %d more attempt(s). %s", MaxSendBacks, failure)), nil
	}
	r.SendBacks = 0
	return StageCodeReview, nil
}

// runCheck runs one of the goal's commands in dir, as the reviewer would type
// it, and returns the end of its output.
func runCheck(ctx context.Context, dir, command string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, CheckTimeout)
	defer cancel()
	shell, flag := "sh", "-c"
	if runtime.GOOS == "windows" {
		shell, flag = "cmd", "/C"
	}
	cmd := exec.CommandContext(ctx, shell, flag, command)
	cmd.Dir = dir
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		err = fmt.Errorf("still running after %s", CheckTimeout)
	}
	tail := strings.TrimSpace(out.String())
	if len(tail) > checkOutputTail {
		tail = "…" + tail[len(tail)-checkOutputTail:]
	}
	return tail, err
}

var backtickRE = regexp.MustCompile("`([^`]+)`")

// lockedFiles is the files the goal's "Must stay true" part names in
// backticks, with their content's hash now. Only a path that is a file in the
// worktree counts: a folder, a test's name or a command is not one.
func lockedFiles(g Goal, worktree string) map[string]string {
	locked := map[string]string{}
	for _, line := range g.Must {
		for _, m := range backtickRE.FindAllStringSubmatch(line, -1) {
			rel := filepath.Clean(m[1])
			if filepath.IsAbs(rel) || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
				continue
			}
			if sum, ok := fileHash(filepath.Join(worktree, rel)); ok {
				locked[filepath.ToSlash(rel)] = sum
			}
		}
	}
	if len(locked) == 0 {
		return nil
	}
	return locked
}

// changedLocked lists the locked files that no longer have the content they
// had at approval, deleted ones included.
func changedLocked(r *Run) []string {
	var changed []string
	for rel, want := range r.Locked {
		if got, _ := fileHash(filepath.Join(r.Worktree, filepath.FromSlash(rel))); got != want {
			changed = append(changed, rel)
		}
	}
	slices.Sort(changed)
	return changed
}

func fileHash(path string) (string, bool) {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return "", false
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", false
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), true
}

// paused is the stop where the reviewer rules on a run that could not go on.
// It opens a review of the work so far with one question, and the answer names
// the stage that follows: back to the work, back to the goal, or the end.
func (d Deps) paused(ctx context.Context, r *Run) (Stage, error) {
	if !(r.Handed && d.Next) {
		anchor, err := anchorFile(ctx, r)
		if err != nil {
			return "", err
		}
		rv, err := d.Reviews.Open(ctx, OpenRequest{Target: r.Worktree, Base: r.Base, Host: r.Host, Log: d.path(r, "paused.log")})
		if err != nil {
			return "", err
		}
		// One question per pause: an answer to an earlier pause must not rule on this one.
		sum := sha256.Sum256(fmt.Appendf(nil, "%d\x00%s", r.GoalRuns, r.PausedReason))
		q := pausedQuestionFor(pausedQuestion+hex.EncodeToString(sum[:4]), anchor, r.PausedReason)
		if err := d.Reviews.Ask(rv.Store, q); err != nil {
			return "", err
		}
		r.ReviewStore, r.ReviewLink, r.AskedQuestion = rv.Store, rv.Link(), q.ID
		d.printLinks(rv)
	}
	if err := d.do(ctx, r, prompt("paused", map[string]string{
		"Reason": r.PausedReason, "Link": r.ReviewLink, "Store": r.ReviewStore,
	})); err != nil {
		return "", err
	}
	out, err := d.Reviews.Outcome(r.ReviewStore)
	if err != nil {
		return "", err
	}
	if out.State == ReviewOpen {
		return "", &StopError{Reason: "The review is still open. Keep working it until its end event, then run `prereview exec next " + r.ID + "`."}
	}
	picked, typed, err := d.Reviews.Answer(r.ReviewStore, r.AskedQuestion)
	if err != nil {
		return "", err
	}
	switch {
	case slices.Contains(picked, abandonRun):
		fmt.Fprintf(d.Out, "RUN    %s   abandoned by the reviewer. Kept: worktree %s, branch %s\n", r.ID, r.Worktree, r.Branch)
		return StageAbandoned, nil
	case slices.Contains(picked, changeGoal):
		// The goal is no longer approved: it goes through its review again.
		r.GoalHash, r.Locked, r.SendBacks = "", nil, 0
		return StageGoalReview, nil
	case slices.Contains(picked, giveInstructions), typed != "":
		r.SendBacks = 0
		r.Problems = []string{"The run was paused: " + r.PausedReason, "The reviewer's instructions are their comments in the review at " + r.ReviewStore + " (`prereview comments --out` lists them)."}
		if typed != "" {
			r.Problems = append(r.Problems, "The reviewer wrote: "+typed)
		}
		return StageBuild, nil
	}
	return "", &StopError{Reason: "The reviewer ended the review without saying what should happen to the paused run. Ask them. `prereview exec resume --agent " + r.ID + "` opens the review again."}
}

func pausedQuestionFor(id, file, reason string) review.QuestionSet {
	rec := 0
	return review.QuestionSet{
		ID: id, File: file, Kind: review.QuestionKindFile, Side: "new",
		Steps: []review.QuestionStep{{
			ID: "next", Header: "Paused",
			Prompt: "The run is paused. " + reason + " What should happen?",
			Options: []review.QuestionOption{
				{Label: giveInstructions, Detail: "Comment on the work, or type what to do here. The agent carries on from where it stopped."},
				{Label: changeGoal, Detail: "The goal goes back to its review, with its current text."},
				{Label: abandonRun, Detail: "Nothing is merged. The branch and the worktree are kept."},
			},
			Recommended: &rec,
		}},
	}
}

// anchorFile is a file in the review of the work so far to put the pause
// question on: the first one the run changed, or any file when it changed none.
func anchorFile(ctx context.Context, r *Run) (string, error) {
	for _, args := range [][]string{
		{"diff", "--name-only", r.Base},
		{"ls-files", "--others", "--exclude-standard"},
		{"ls-files"},
	} {
		out, err := git(ctx, r.Worktree, args...)
		if err != nil {
			return "", err
		}
		if first, _, _ := strings.Cut(out, "\n"); first != "" {
			return first, nil
		}
	}
	return "", errors.New("the worktree has no file to review")
}
