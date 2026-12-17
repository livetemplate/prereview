package execrun

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/livetemplate/handcar/internal/review"
)

const (
	// maxSendBacks is how many times in a row failed checks send the work back
	// to the agent before the reviewer is called.
	maxSendBacks = 1
	// DefaultCheckLimit bounds one check command when the run sets no limit of
	// its own: long enough for a full browser suite, short of a hung command.
	DefaultCheckLimit = time.Hour
	// checkOutputTail is how much of a failed check's output the agent and the
	// reviewer are shown: its end, where the failure is.
	checkOutputTail = 4000

	pausedQuestion   = "exec-paused-"
	shipQuestion     = "exec-ship-"
	allowChange      = "Allow the change"
	giveInstructions = "Carry on"
	noRoundLimit     = "Carry on, no round limit"
	changeGoal       = "Change the goal"
	abandonRun       = "Abandon the run"
)

// goal reads the run's goal as it is on disk.
func (d Deps) goal(r *Run) (Goal, error) {
	data, err := os.ReadFile(d.path(r, goalFile))
	return ParseGoal(string(data)), err
}

// build has the agent do the work. It is one "goal run": the agent works until
// it believes the goal holds, or stops on an exit condition with `exec pause`.
func (d Deps) build(ctx context.Context, r *Run) (Stage, error) {
	g, err := d.goal(r)
	if err != nil {
		return "", err
	}
	var repos []string
	if r.multi() {
		for _, st := range r.Repos() {
			repos = append(repos, st.Name)
		}
	}
	data := map[string]any{"Run": r.ID, "Cmd": Command, "Repos": strings.Join(repos, ", "), "Dir": r.Dir(), "GoalPath": d.path(r, goalFile), "PlanPath": "", "Checks": []string(nil), "DecisionsPath": d.path(r, decisionsFile), "PlanFirst": r.PlanFirst,
		"Stack": r.Stack, "Evidence": d.path(r, evidenceDir),
		"BuildRules": r.rulesFor(whenBuild), "ReviewRules": r.rulesFor(whenReview), "HouseChecks": d.houseChecks(r)}
	if !r.NoPlan {
		data["PlanPath"] = d.path(r, planFile)
	}
	if !r.SkipChecks {
		data["Checks"] = g.Checks()
	}
	if !(r.Handed && d.Next) {
		// A request left over from an earlier round does not pause this one.
		d.Store.takePauseRequest(r.ID)
		_ = os.Remove(d.path(r, proposalFile))
		// The agent is about to change the work: what was approved no longer stands.
		for _, st := range r.Repos() {
			st.CodeApproved, st.Ship = "", ""
		}
	}
	err = d.do(ctx, r, Task{Kind: TaskGoal, Goal: withoutBanner(g.Text), Text: prompt("build", data)}) // the banner is for the reviewer
	var failed *AgentError
	if err != nil && !errors.As(err, &failed) {
		return "", err
	}
	r.GoalRuns++
	if d.pendingChange(r) {
		d.Store.takePauseRequest(r.ID)
		return d.changeGoalFrom(r, StageBuild), nil
	}
	if reason, asked := d.Store.takePauseRequest(r.ID); reason != "" {
		return r.pauseAsking("The agent stopped: "+reason, asked), nil
	}
	if failed != nil {
		// An agent that failed or ran into a limit pauses the run: the reviewer
		// rules on the work so far.
		return r.Pause("The agent did not finish the work: " + failed.Reason), nil
	}
	return StageCheck, nil
}

// check decides whether the work can go to the reviewer. It does not take the
// agent's word: it confirms the goal is still the one approved, that no file
// the goal protects has changed, and runs the goal's commands itself.
func (d Deps) check(ctx context.Context, r *Run) (Stage, error) {
	g, err := d.goal(r)
	if err != nil {
		return "", err
	}
	if g.Hash() != r.GoalHash {
		return r.Pause("The goal was changed after you approved it. Nothing was checked against the changed goal."), nil
	}
	if changed := changedLocked(r); len(changed) > 0 {
		return r.Pause("The goal says these must stay as they are, and they changed: " + strings.Join(changed, ", ") + "."), nil
	}
	// Every command runs, so the agent is told of all the failures at once and
	// its one send-back is not spent on the first of them.
	var failures []string
	if !r.SkipChecks {
		var round []CheckRecord
		defer func() { r.CheckRound = round }()
		_ = os.MkdirAll(filepath.Join(d.Store.Dir(r.ID), recordsDir), 0o700)
		for i, cmd := range g.Checks() {
			limit := r.checkLimit()
			logPath := checkLog(d.Store.Dir(r.ID), i)
			var full io.Writer // the whole output, for the evidence; none if it cannot be written
			log, lerr := os.Create(logPath)
			if lerr == nil {
				full = log
			}
			began := time.Now()
			out, err := runCheck(ctx, r.Dir(), cmd, limit, full)
			if lerr == nil {
				_ = log.Close()
			}
			round = append(round, CheckRecord{Command: cmd, OK: err == nil, Seconds: time.Since(began).Seconds(), Log: filepath.Base(logPath)})
			if ctx.Err() != nil {
				return "", ctx.Err()
			}
			if errors.Is(err, errCheckTimedOut) {
				// Not something the agent can fix: whoever runs exec raises the limit.
				fmt.Fprintf(d.Out, "CHECK  %s   TIMED OUT\n", cmd)
				return "", &StopError{Reason: fmt.Sprintf("`%s` was still running after %s, the limit for one check, and was stopped. Run `%s --check-timeout %s` to give it longer (0 for no limit).", cmd, limit, r.resume, 2*limit)}
			}
			if err == nil {
				fmt.Fprintf(d.Out, "CHECK  %s   ok\n", cmd)
				continue
			}
			fmt.Fprintf(d.Out, "CHECK  %s   FAILED\n", cmd)
			failures = append(failures, fmt.Sprintf("`%s` failed (%v). The end of its output:\n%s", cmd, err, out))
		}
	}
	if r.multi() {
		changed, err := d.changedRepos(ctx, r, "")
		if err != nil {
			return "", err
		}
		if changed == nil {
			return r.Pause("The agent said the work was done, and no repository has changed."), nil
		}
		for _, st := range r.Repos() {
			if st.Merged && slices.Contains(changed, st.Name) {
				// Pushed to a merged branch, the commits would be lost at cleanup.
				return r.Pause("The work now changes " + st.Name + ", whose pull request is already merged. This run cannot send that: undo it, or take it as a new task."), nil
			}
		}
	}
	if problem := d.stackProblem(ctx, r); problem != "" {
		failures = append(failures, problem)
	}
	if problem := d.houseChecksProblem(r); problem != "" {
		failures = append(failures, problem)
	}
	if missing := missingPlanned(ctx, r); missing != nil {
		failures = append(failures, "The plan's Guards table says the work adds these, and they are not in the code: `"+strings.Join(missing, "`, `")+"`.")
	}
	links, err := d.localLinks(ctx, r)
	if err != nil {
		return "", err
	}
	if links != nil {
		failures = append(failures, "These lines link the repositories by a folder on this machine, and must be undone before the review:\n"+strings.Join(links, "\n"))
	}
	switch {
	case len(failures) == 0:
		r.SendBacks = 0
		unasked := ""
		for i := range r.Repos() {
			if err := r.on(i, func() error {
				u, err := unaskedCommit(ctx, r)
				if u != "" {
					unasked = u
				}
				return err
			}); err != nil {
				return "", err
			}
		}
		if unasked != "" {
			if r.Unasked >= maxSendBacks {
				return r.Pause("The agent committed without your approval, and did so again after it was told to undo it."), nil
			}
			r.Unasked++
			r.Notes = []string{unasked}
			return StageBuild, nil
		}
		r.Unasked = 0
		approved := r.CodeApproved != ""
		if r.multi() {
			var err error
			if approved, err = d.approvedAll(ctx, r); err != nil {
				return "", err
			}
		}
		if approved {
			// The reviewer approved this code and it still passes: on to the pull request.
			return StageCommit, nil
		}
		return StageCodeReview, nil
	case r.SendBacks < maxSendBacks:
		// A failing check is work the agent can do: once, without the reviewer.
		r.SendBacks++
		r.Notes = append([]string{"The last attempt was not accepted:"}, failures...)
		return StageBuild, nil
	}
	return r.Pause("The agent said the work was done, and the checks still fail after another attempt. " + strings.Join(failures, "\n")), nil
}

var errCheckTimedOut = errors.New("the check ran past its limit")

// checkLimit is how long one of the run's checks may take; 0 is no limit.
func (r *Run) checkLimit() time.Duration {
	if r.CheckLimit == "" {
		return DefaultCheckLimit
	}
	d, err := time.ParseDuration(r.CheckLimit)
	if err != nil {
		return DefaultCheckLimit
	}
	return d
}

// runCheck runs one of the goal's commands in dir, as the reviewer would type
// it, and returns the end of its output.
func runCheck(ctx context.Context, dir, command string, limit time.Duration, full io.Writer) (string, error) {
	cancel := func() {}
	if limit > 0 {
		ctx, cancel = context.WithTimeout(ctx, limit)
	}
	defer cancel()
	cmd := shellCmd(ctx, dir, command)
	out := &tailWriter{max: checkOutputTail}
	var w io.Writer = out
	if full != nil {
		w = io.MultiWriter(out, full)
	}
	cmd.Stdout, cmd.Stderr = w, w
	err := cmd.Run()
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		err = errCheckTimedOut
	} else if errors.Is(err, exec.ErrWaitDelay) {
		err = nil // the command succeeded; something it started kept the output
	}
	return out.String(), err
}

// tailWriter keeps the last max bytes written to it. A test suite can print
// far more than anyone will read, and only its end says what failed.
type tailWriter struct {
	max     int
	buf     []byte
	dropped bool
}

func (w *tailWriter) Write(p []byte) (int, error) {
	w.buf = append(w.buf, p...)
	// Trim only once the buffer is twice the size kept, so a stream of small
	// writes does not copy the tail on every one.
	if len(w.buf) > 2*w.max {
		w.buf = append(w.buf[:0], w.buf[len(w.buf)-w.max:]...)
		w.dropped = true
	}
	return len(p), nil
}

func (w *tailWriter) String() string {
	b := w.buf
	dropped := w.dropped
	if len(b) > w.max {
		b, dropped = b[len(b)-w.max:], true
	}
	// A cut can land inside a character: start at the next whole one.
	for len(b) > 0 && !utf8.RuneStart(b[0]) {
		b = b[1:]
	}
	s := strings.TrimSpace(string(b))
	if dropped {
		s = "…" + s
	}
	return s
}

// namesFile reports whether a goal's protecting parts name rel in backticks,
// whether or not it is a file now.
func namesFile(g Goal, rel string) bool {
	for _, line := range slices.Concat(g.Must, g.Constraints) {
		for _, m := range backtickRE.FindAllStringSubmatch(line, -1) {
			if filepath.ToSlash(filepath.Clean(m[1])) == filepath.ToSlash(rel) {
				return true
			}
		}
	}
	return false
}

var backtickRE = regexp.MustCompile("`([^`]+)`")

// lockedFiles is the files the goal's "Must stay true" part names in
// backticks, with their content's hash now. Only a path that is a file in the
// worktree counts: a folder, a test's name or a command is not one.
//
// It reads the goal's wording, so it is a net, not a guarantee: a file named
// only in prose, or matched by a pattern, is not caught. What it catches is
// printed when the goal is approved.
func lockedFiles(g Goal, worktree string) map[string]string {
	locked := map[string]string{}
	for _, line := range slices.Concat(g.Must, g.Constraints) {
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
		if got, _ := fileHash(filepath.Join(r.Dir(), filepath.FromSlash(rel))); got != want {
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
	return hashBytes(data), true
}

// paused is the stop where the reviewer rules on a run that could not go on.
// It opens a review of the work so far with one question, and the answer names
// the stage that follows: back to the work, back to the goal, or the end.
func (d Deps) paused(ctx context.Context, r *Run) (next Stage, err error) {
	// The page shows one repository: the one whose protected file changed, else
	// the first with work in it.
	at := 0
	locked := changedLocked(r)
	for i, st := range r.Repos() {
		if r.multi() && len(locked) > 0 {
			if strings.HasPrefix(locked[0], st.Name+"/") {
				at = i
				break
			}
			continue
		}
		changed := false
		if r.multi() {
			_ = r.on(i, func() (err error) { changed, err = d.changed(ctx, r); return err })
		}
		if changed {
			at = i
			break
		}
	}
	// With nothing to review, the question is asked on the run's page.
	onPage := false
	if d.Page != nil && !(r.Handed && d.Next) {
		if onPage, err = nothingToReview(ctx, r); err != nil {
			return "", err
		}
	}
	err = r.on(at, func() (err error) {
		next, err = d.pausedOn(ctx, r, onPage)
		return err
	})
	return next, err
}

func (d Deps) pausedOn(ctx context.Context, r *Run, onPage bool) (Stage, error) {
	// Whatever paused the run, protected files that changed stand in its way:
	// the agent may have stopped to say so itself. Offer to allow them.
	r.PausedFiles = changedLocked(r)
	if r.multi() {
		// Only what this page shows can be allowed from it.
		r.PausedFiles = slices.DeleteFunc(r.PausedFiles, func(f string) bool { return !strings.HasPrefix(f, r.Name+"/") })
	}
	// pr: the question is about the pull request, on the page or in the review
	// the reviewer opens from it.
	pr := r.PausedOnPR || onPullRequest(r, onPage)
	r.PausedOnPR = pr
	question := func(anchor string, onPage bool) (review.QuestionSet, error) {
		// A new id for each pause: an answer to an earlier one must not rule on this.
		id, err := randomID()
		if err != nil {
			return review.QuestionSet{}, err
		}
		q := pausedQuestionFor(pausedQuestion+id, anchor, r.PausedReason, r.PausedFiles, r.AgentAsk, d.atRoundLimit(r), onPage)
		switch {
		case r.PausedRelease != nil && len(r.PausedFiles) == 0:
			releaseQuestion(r.PausedRelease, &q)
		case pr:
			d.prQuestion(ctx, r, &q, onPage)
		}
		return q, nil
	}
	var ask *review.QuestionSet
	if !(r.Handed && d.Next) {
		anchor := ""
		if !onPage {
			var err error
			if anchor, err = anchorFile(ctx, r); err != nil {
				return "", err
			}
		}
		q, err := question(anchor, onPage)
		if err != nil {
			return "", err
		}
		ask = &q
	}
	// The reviewer sees what their answer did: in the timeline, and on the
	// question's card when a review asked it.
	ack := func(what string) {
		d.Store.record(r.ID, Entry{Note: what})
		if onPage {
			return
		}
		if err := d.Reviews.Acknowledge(ctx, r.ReviewStore, r.AskedQuestion, "Your answer is in. "+what); err != nil {
			fmt.Fprintf(d.Out, "NOTE   the answer was not acknowledged on the review: %v\n", err)
		}
	}
	var answer func(step string) ([]string, string, error)
	open := d.workReview(r)
	if onPage {
		a, err := d.askOnPage(ctx, r, *ask)
		if err != nil {
			return "", err
		}
		if a.Review {
			// The reviewer asked to see the code first: the same question opens
			// in a review of the whole branch, where comments are instructions.
			onPage = false
			open.Base = r.Base
			anchor, err := firstChanged(ctx, r, r.Base)
			if err != nil {
				return "", err
			}
			q, err := question(anchor, false)
			if err != nil {
				return "", err
			}
			ask = &q
		} else {
			answer = func(step string) ([]string, string, error) { return a.Steps[step].Picked, a.Steps[step].Typed, nil }
		}
	}
	if !onPage {
		// The answer decides, not an approval: the stop is over once the reviewer
		// answers, and they need not end the review as well.
		if _, err := d.review(ctx, r, open, ask, "paused", map[string]string{"Reason": r.PausedReason, "Cmd": Command, "Run": r.ID}, nil, true, ""); err != nil {
			return "", err
		}
		answer = func(step string) ([]string, string, error) {
			return d.Reviews.StepAnswer(r.ReviewStore, r.AskedQuestion, step)
		}
	}
	// The run's own step decides; the agent's questions are answered beside it.
	picked, typed, err := answer(pausedStep)
	if err != nil {
		return "", err
	}
	answers, err := askAnswers(r, answer)
	if err != nil {
		return "", err
	}
	// On the pull request, a choice made on the agent's own question is work
	// for the agent, whichever of the run's options was picked with it.
	asked := false
	if pr {
		if asked, err = changeAsked(r, answer); err != nil {
			return "", err
		}
	}
	switch {
	case slices.Contains(picked, allowChange) && len(r.PausedFiles) > 0:
		// The reviewer saw the changes in this review and let them stand: the
		// files are no longer protected, and the check runs again.
		ack("The change to " + strings.Join(r.PausedFiles, ", ") + " is allowed. The checks run next, and you get a new link when the work is ready for review.")
		for _, f := range r.PausedFiles {
			delete(r.Locked, f)
		}
		fmt.Fprintf(d.Out, "GOAL   the reviewer allowed the change to: %s\n", strings.Join(r.PausedFiles, ", "))
		return r.PausedAt, nil
	case slices.Contains(picked, abandonRun):
		ack("The run is closed. The branch and the worktree are kept.")
		d.stopReview(r.ReviewStore)
		fmt.Fprintf(d.Out, "RUN    %s   abandoned by the reviewer. Kept: worktree %s, branch %s\n", r.ID, r.Worktree, r.Branch)
		return StageAbandoned, nil
	case slices.Contains(picked, changeGoal):
		ack("You get the link to the goal: comment on what to change. This page closes when it opens.")
		// No passed stage is repeated: only the goal is put to the reviewer.
		return d.changeGoalFrom(r, StagePaused), nil
	case pr && typed == "" && !asked && slices.Contains(picked, mergeNow):
		ack("The merge review opens next.")
		r.Notes = answers
		return StageMerge, nil
	case pr && typed == "" && !asked && slices.Contains(picked, keepWatching):
		// The agent's points stay as they are: back to watching, not to Build.
		ack("The run goes on watching the pull request.")
		r.Notes = answers
		return StageWatch, nil
	case r.PausedRelease != nil && slices.Contains(picked, updateDependency):
		ack("The agent updates the dependency. You get a new link when the work is ready for review.")
		r.SendBacks = 0
		r.Notes = []string{dependencyNote(r.PausedRelease)}
		if typed != "" {
			r.Notes = append(r.Notes, "The reviewer wrote: "+typed)
		}
		r.Notes = append(r.Notes, answers...)
		return StageBuild, nil
	case r.PausedRelease != nil && slices.Contains(picked, waitForRelease):
		ack("The run goes on watching the pull request.")
		r.Rounds = 0
		r.Notes = answers
		if typed != "" {
			r.Notes = append(r.Notes, "The reviewer wrote: "+typed)
		}
		return StageWatch, nil
	case r.PausedAt == StageWatch && slices.Contains(picked, noRoundLimit):
		ack("The run goes on watching the pull request, and fixes what is said on it with no round limit.")
		r.MaxRounds, r.Rounds = "0", 0
		r.Notes = answers
		if typed != "" {
			r.Notes = append(r.Notes, "The reviewer wrote: "+typed)
		}
		return StageWatch, nil
	case r.PausedAt == StageWatch && (slices.Contains(picked, giveInstructions) || typed != ""):
		ack("The run goes on watching the pull request.")
		r.Rounds = 0
		r.Notes = answers
		return StageWatch, nil
	case slices.Contains(picked, giveInstructions), typed != "", asked:
		ack("The agent is carrying on from where it stopped. You get a new link when the work is ready for review.")
		r.SendBacks = 0
		r.Notes = []string{"The run was paused. " + r.PausedReason}
		if !onPage {
			r.Notes = append(r.Notes, "The reviewer's instructions are their comments in the review at "+r.ReviewStore+" (`"+Command+" comments --out` lists them).")
		}
		if typed != "" {
			r.Notes = append(r.Notes, "The reviewer wrote: "+typed)
		}
		r.Notes = append(r.Notes, answers...)
		return StageBuild, nil
	}
	return "", &StopError{Reason: "The reviewer ended the review without saying what should happen to the paused run. Ask them. `" + r.resume + "` opens the review again."}
}

// randomID is a short random id for a question that must not share one with
// any asked before it.
func randomID() (string, error) {
	var id [4]byte
	if _, err := rand.Read(id[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(id[:]), nil
}

// pausedQuestionFor is the question a paused run asks. protected is the files
// the goal protects that the work has changed: the
// reviewer can then allow the change, and carrying on means undoing it.
//
// No option is recommended. A run pauses where only the reviewer can judge,
// and carrying on is wrong whenever the goal is: an agent that stopped on a
// line of its goal stops there again.
//
// asked is the agent's own questions (exec ask). They come first, and the
// answers go to the agent with the next task.
//
// onPage: the question is on the run's page, with no work to comment on, so
// what the agent should do is typed with the answer.
func pausedQuestionFor(id, file, reason string, protected []string, asked []review.QuestionStep, atRoundLimit, onPage bool) review.QuestionSet {
	tell := "To tell it what to do, comment on the work first, or type it here instead."
	if onPage {
		tell = "To tell it what to do, type it below."
	}
	carryOn := "The agent carries on from where it stopped, as soon as you pick this. " + tell
	var options []review.QuestionOption
	if len(protected) > 0 {
		options = append(options, review.QuestionOption{Label: allowChange, Detail: "The change stays, and the goal no longer protects " + strings.Join(protected, ", ") + ". The rest of the goal is as you approved it."})
		carryOn = "The agent puts " + strings.Join(protected, ", ") + " back as it was and carries on. To tell it more, comment on the work first, or type it here instead."
	}
	options = append(options, review.QuestionOption{Label: giveInstructions, Detail: carryOn})
	if atRoundLimit {
		options[len(options)-1].Detail = "The run goes on watching, with as many rounds of fixes again before it asks. " + tell
		options = append(options, review.QuestionOption{Label: noRoundLimit, Detail: "The run goes on watching and fixing what is said on the pull request, with no round limit for the rest of the run."})
	}
	options = append(options,
		review.QuestionOption{Label: changeGoal, Detail: "The goal opens for your comments. Nothing you have approved is repeated."},
		review.QuestionOption{Label: abandonRun, Detail: "Nothing is merged. The branch and the worktree are kept."})
	return review.QuestionSet{
		ID: id, File: file, Kind: review.QuestionKindFile, Side: "new", NoWork: true, Once: true,
		Steps: append(slices.Clone(asked), review.QuestionStep{
			ID: pausedStep, Header: "Paused",
			Prompt:  "The run is paused. " + reason + " What should happen?",
			Options: options,
		}),
	}
}

// pausedStep is the paused question's own step: what happens to the run.
const pausedStep = "next"

// askAnswers is what the reviewer answered to the agent's questions, as notes
// for its next task. answer reads one step's answer.
func askAnswers(r *Run, answer func(step string) ([]string, string, error)) ([]string, error) {
	var notes []string
	for _, step := range r.AgentAsk {
		picked, typed, err := answer(step.ID)
		if err != nil {
			return nil, err
		}
		if typed != "" {
			picked = append(picked, "they wrote: "+typed)
		}
		answer := strings.Join(picked, "; ")
		if answer == "" {
			answer = "nothing"
		}
		notes = append(notes, "You asked: "+step.Prompt+" The reviewer answered: "+answer)
	}
	return notes, nil
}

// anchorFile is a file in the review of the work so far to put the pause
// question on: the first one the run changed, or any file when it changed none.
func anchorFile(ctx context.Context, r *Run) (string, error) {
	return firstChanged(ctx, r, r.from())
}

// firstChanged is the first file the run changed since base, else the first
// file in the worktree: a question needs a file to sit on.
func firstChanged(ctx context.Context, r *Run, base string) (string, error) {
	changed, err := changedFiles(ctx, r, base)
	if err != nil {
		return "", err
	}
	if len(changed) > 0 {
		return changed[0], nil
	}
	out, err := git(ctx, r.Worktree, "-c", "core.quotepath=off", "ls-files")
	if err != nil {
		return "", err
	}
	if first, _, _ := strings.Cut(out, "\n"); first != "" {
		return first, nil
	}
	return "", errors.New("the worktree has no file to review")
}

// shellCmd runs command in the platform's shell from dir, the way the goal's
// checks and the stack run: with the run's Go setup, its whole process tree
// stopped with it, and no wait held open by a child that outlives the shell.
func shellCmd(ctx context.Context, dir, command string) *exec.Cmd {
	shell, flag := "sh", "-c"
	if runtime.GOOS == "windows" {
		shell, flag = "cmd", "/C"
	}
	cmd := exec.CommandContext(ctx, shell, flag, command)
	cmd.Dir = dir
	if env := goEnv(dir); env != nil {
		cmd.Env = append(os.Environ(), env...)
	}
	killsTree(cmd)
	cmd.WaitDelay = 10 * time.Second
	return cmd
}
