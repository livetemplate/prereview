package execrun

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/livetemplate/handcar/internal/library"
	"github.com/livetemplate/handcar/internal/review"
)

// Deps is what the stage actions work with. The agent differs between the two
// ways to run; everything else is shared, so a rule holds on both.
type Deps struct {
	Store Store
	// Out receives the lines each stage prints for the person, or the agent,
	// at the terminal.
	Out io.Writer
	// Agent does the agent stages. Nil stops the run at the first of them.
	Agent   Agent
	Forge   Forge
	Reviews Reviews
	// Notifier tells the reviewer at each stop. Nil sends nothing; the stop is
	// printed at the terminal either way.
	Notifier Notifier
	// Browser opens a link in the browser of the machine exec runs on. It is
	// called for a review whose address is this machine. Nil opens nothing.
	Browser func(link string) error
	// Poll is how often the pull request is read, Quiet how long nothing may
	// happen before the reviewer is asked, and MaxRounds how many fix rounds
	// run before they are. Zero means the default.
	Poll, Quiet time.Duration
	MaxRounds   int
	// AgentPoll is how often a host the agent serves is read: each read is a
	// model call. Zero means DefaultAgentPoll.
	AgentPoll time.Duration
	// Page is the run's one address, when it has a run page: reviews then bind
	// to this machine only and are reached through it. Nil prints each
	// review's own address.
	Page func(r *Run) (Review, error)
	// StopReview stops the review server running for store, if one is. It is
	// called for a review that a stop left open. Nil leaves the server running.
	StopReview func(store string)
	// Next is true for `handcar exec next`: the calling agent says it has
	// finished the task it was handed.
	Next bool
	// Check runs the reviewer's checks on a draft's text, as the kind of text
	// name is (goal.md, plan.md, pr.md), and returns what they find. Nil checks
	// nothing.
	Check func(name, text string) []string
	// Library is the folder learnings go to, and AutoAccept the reviewer's
	// "Accept automatically" setting. An empty Library learns nothing.
	Library    string
	AutoAccept bool
	// Trackers are the ticket trackers a run can keep up to date, in order;
	// nil keeps no ticket.
	Trackers []Tracker
	// QuizBlock is the reviewer's setting that a wrong quiz answer holds the
	// push (quiz: block); false shows the reason and lets it go (quiz: show).
	QuizBlock bool
}

// session reports whether the calling agent does the work.
func (d Deps) session() bool {
	_, ok := d.Agent.(Session)
	return ok
}

// ResumeCommand is the command that continues run id the way d runs it.
func (d Deps) ResumeCommand(id string) string {
	if d.session() {
		return Command + " exec resume --agent " + id
	}
	return Command + " exec resume " + id
}

// DefaultTurns is the turn limit a goal's exit conditions get when its draft
// names none.
const DefaultTurns = 20

const (
	inputFile = "input.md"
	goalFile  = "goal.md"
	planFile  = "plan.md"
	prFile    = "pr.md"
	pushFile  = "push.md"
	// decisionsFile is where the agent notes, while it builds, each decision
	// it made that the reviewer has not. The code review puts them to the reviewer.
	decisionsFile = "decisions.md"
	// checksQuestion starts the id of the question that shows the reviewer
	// which commands exec will run; runNothing is its second option.
	// ownQuestion opens the id of every question a run asks for itself.
	ownQuestion    = "exec-"
	checksQuestion = ownQuestion + "checks-"
	runNothing     = "Run nothing"
	runThem        = "Run them"
)

// Actions is what each stage does. A stage with no action here stops the run.
func Actions(d Deps) map[Stage]Action {
	acts := map[Stage]Action{
		StageInput:      d.input,
		StageGoalDraft:  d.goalDraft,
		StageGoalReview: d.goalReview,
		StagePlanDraft:  d.planDraft,
		StagePlanReview: d.planReview,
		StageGoalChange: d.goalChange,
		StageBuild:      d.build,
		StageCheck:      d.check,
		StageCodeReview: d.codeReviews,
		StageCommit:     d.commits,
		StagePushReview: d.lastReviews,
		StageWatch:      d.watch,
		StageFix:        d.fix,
		StageMerge:      d.merge,
		StagePaused:     d.paused,
	}
	for st, act := range acts {
		acts[st] = d.learnFirst(act)
	}
	return acts
}

func (d Deps) path(r *Run, name string) string { return filepath.Join(d.Store.Dir(r.ID), name) }

// readInput is the title and text of the ticket or pull request the run's
// input links to: read by the tracker that owns the link, and otherwise by
// the built-in host adapter, which also reads a pull request.
func (d Deps) readInput(ctx context.Context, r *Run) (title, body string, err error) {
	if t, _, ok := d.tracker(r); ok {
		if tk, err := t.Read(ctx, r.Input); err == nil && tk.Title != "" {
			return tk.Title, tk.Body, nil
		}
	}
	if d.Forge == nil {
		return "", "", fmt.Errorf("nothing here can read %s; paste the text as the prompt", r.Input)
	}
	return d.Forge.Issue(ctx, r.Input)
}

// input gives the run its worktree and writes the task to a file the agent
// reads: the prompt as given, or the issue a link points at.
func (d Deps) input(ctx context.Context, r *Run) (Stage, error) {
	// With a workspace the repositories are not known until the plan names
	// them, so no worktree yet.
	if r.Workspace == "" {
		ensure := EnsureWorktree
		if r.Adopt != "" {
			ensure = adopt
		}
		if err := ensure(ctx, r); err != nil {
			return "", err
		}
	}
	if r.SeedPlan != "" {
		if err := d.seedPlan(r); err != nil {
			return "", err
		}
	}
	text := r.Input + "\n"
	if IsURL(r.Input) {
		title, body, err := d.readInput(ctx, r)
		if err != nil {
			return "", err
		}
		text = "# " + title + "\n\n" + strings.TrimSpace(body) + "\n\nSource: " + r.Input + "\n"
	}
	if err := library.WriteFileAtomic(d.path(r, inputFile), []byte(text), 0o600); err != nil {
		return "", err
	}
	if r.Workspace == "" {
		fmt.Fprintf(d.Out, "RUN    %s   worktree %s   branch %s\n", r.ID, r.Worktree, r.Branch)
	} else {
		fmt.Fprintf(d.Out, "RUN    %s   workspace %s: %s\n", r.ID, r.Workspace, strings.Join(Repositories(r.Workspace), ", "))
	}
	if r.PlanFirst {
		return StagePlanDraft, nil
	}
	return StageGoalDraft, nil
}

// do has the agent carry out the stage's task t, unless the calling agent says
// it already has (`exec next` on a task that was handed out). It returns nil
// when the work is done and what it left can be checked. In a session the
// first call returns ErrHandedOff, which ends the call. An agent handcar
// started that did not finish stops the run, with an AgentError inside.
func (d Deps) do(ctx context.Context, r *Run, t Task) error {
	if r.Handed && d.Next {
		return nil
	}
	if d.Agent == nil {
		return &StopError{Err: ErrNoAgent, Reason: fmt.Sprintf(
			"%s needs an agent. Without --agent handcar starts Claude Code itself, and `claude` was not found. The run is saved. Install Claude Code, or from an agent session:  %s exec resume --agent %s", r.Stage, Command, r.ID)}
	}
	t.Run, t.Stage, t.Notes, t.Dir, t.RunDir = r.ID, r.Stage, r.Notes, r.readDir(), d.Store.Dir(r.ID)
	r.Notes = nil
	err := d.Agent.Do(ctx, t)
	var failed *AgentError
	if errors.As(err, &failed) {
		// The notes were not acted on: the next attempt gets them again.
		r.Notes = t.Notes
		return &StopError{Err: failed, Reason: fmt.Sprintf("The agent did not finish %s: %s Continue with `%s`.", r.Stage, failed.Reason, r.resume)}
	}
	return err
}

// readDir is where an agent reads the code: the run's own folder, or before it
// has one, the workspace.
func (r *Run) readDir() string {
	if dir := r.Dir(); dir != "" {
		return dir
	}
	return r.Workspace
}

// again repeats the stage with what was wrong, for the agent to fix.
func again(r *Run, problems ...string) (Stage, error) {
	r.Notes = append([]string{"The last attempt was not accepted:"}, problems...)
	return r.Stage, nil
}

// draftKeys are every input of the draft prompts (goal, plan, commit). The
// prompts fail on a missing key, so each one starts empty here.
var draftKeys = []string{
	"InputPath", "GoalPath", "Dir", "Output", "Repos", "PlanPath", "SeedPlan", "Skills", "Guide",
	"SendResearch", "HostResearch", "HostContract", "HouseRules", "KnownRules", "SendRules", "Merge",
}

// draftFill is the inputs of a draft prompt: set, over every key empty.
func draftFill(set map[string]string) map[string]string {
	fill := make(map[string]string, len(draftKeys)+len(set))
	for _, k := range draftKeys {
		fill[k] = ""
	}
	maps.Copy(fill, set)
	return fill
}

// draft has the agent write the run's file name from the prompt, and returns
// its text: empty when the agent left none. kind is TaskDraft when the task
// only reads, and TaskWork when it also changes the worktree.
func (d Deps) draft(ctx context.Context, r *Run, name, promptName string, kind TaskKind) (string, error) {
	out := d.path(r, name)
	fill := draftFill(map[string]string{
		"InputPath": d.path(r, inputFile), "GoalPath": d.path(r, goalFile), "Dir": r.readDir(), "Output": out,
		// Set while the plan has still to say which repositories it needs.
		"Repos": "",
		// PlanPath is set once there is a plan written ahead of the goal.
		"PlanPath": "",
		// SeedPlan is the user's plan the run started from, which the draft completes.
		"SeedPlan": r.SeedPlan,
		// The reviewer's learned skills for this kind of text.
		"Skills": d.skillsFor(name),
		// How this repository's pull requests are written (the commit task).
		"Guide": d.guideFor(ctx, r),
		// Whether the plan must find out how changes are sent here.
		"SendResearch": d.sendResearch(ctx, r),
		// Whether the plan must find the git host's adapter, and its contract.
		"HostResearch": d.hostResearch(ctx, r), "HostContract": hostContractDoc,
		// Whether the plan lists the house rules, and those kept from earlier runs.
		"HouseRules": "", "KnownRules": "",
		// The approved rules for writing the change request (the commit task).
		"SendRules": r.rulesFor(whenSend),
		// A base merge in progress, which the commit task finishes.
		"Merge": r.mergeNote(),
	})
	if r.M4 && promptName == "plan-draft" {
		fill["HouseRules"], fill["KnownRules"] = "yes", d.knownRules(ctx, r)
	}
	if r.PlanFirst {
		fill["PlanPath"] = d.path(r, planFile)
	}
	if r.Workspace != "" && r.Dir() == "" {
		fill["Repos"] = strings.Join(Repositories(r.Workspace), ", ")
	}
	t := Task{Kind: kind, Output: out, Text: prompt(promptName, fill)}
	if err := d.do(ctx, r, t); err != nil {
		return "", err
	}
	data, err := os.ReadFile(out)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	return strings.TrimSpace(string(data)), err
}

func (d Deps) goalDraft(ctx context.Context, r *Run) (Stage, error) {
	text, err := d.draft(ctx, r, goalFile, "goal-draft", TaskDraft)
	if err != nil {
		return "", err
	}
	if text == "" {
		return again(r, "There is no goal at "+d.path(r, goalFile)+".")
	}
	// Every goal has a way out, even when its draft named none.
	g := ParseGoal(text + "\n").WithStop(DefaultTurns)
	// Before the banner, which shows what the checks still find.
	if found := d.checkDraft(r, goalFile, goalFile, g.Text); found != nil {
		return again(r, found...)
	}
	if !r.PlanFirst {
		next := "plan the work"
		if r.NoPlan {
			next = "build"
		}
		g = ParseGoal(withBanner("Goal: what must be true when the work is done",
			"You are reviewing the goal of run "+r.ID+". Tap **"+nextStepAt(r, StageGoalReview)+"** when it reads right, and the agent goes on to "+next+". Comment on a line to change it."+r.stillFound(), g.Text))
	}
	if err := library.WriteFileAtomic(d.path(r, goalFile), []byte(g.Text), 0o600); err != nil {
		return "", err
	}
	if problems := goalProblems(g.Text); problems != nil {
		return again(r, problems...)
	}
	_ = os.Remove(d.path(r, approvalFile)) // built again from this draft
	return StageGoalReview, nil
}

func (d Deps) goalReview(ctx context.Context, r *Run) (Stage, error) {
	if r.PlanFirst {
		return d.approvePlanAndGoal(ctx, r)
	}
	path := d.path(r, goalFile)
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	// The reviewer may edit the goal in the review, so the goal from here on is
	// the text they approved, not the draft read above.
	if r.M3 && r.StackFound == "" {
		r.StackFound = findStack(ctx, checkouts(r, ""))
	}
	approved, err := d.reviewStage(ctx, r, path, "the goal", goalQuestion(r, ParseGoal(string(data))), "")
	if err != nil {
		return "", err
	}
	g := ParseGoal(approved)
	if problems := goalProblems(approved); problems != nil {
		r.Notes = append([]string{"The goal the reviewer approved cannot be used:"}, problems...)
		return StageGoalDraft, nil
	}
	if err := d.acceptGoal(ctx, r, g, goalQuestion(r, g)); err != nil {
		return "", err
	}
	if r.NoPlan {
		return StageBuild, nil
	}
	return StagePlanDraft, nil
}

// acceptGoal takes g as the run's goal, as the reviewer just approved it: its
// hash, its locked files, and what they answered on asked, the question the
// page put to them: whether its commands are run and, when it asked, the
// stack to try the change in.
func (d Deps) acceptGoal(ctx context.Context, r *Run, g Goal, asked *review.QuestionSet) error {
	// The question the reviewer saw listed the draft's commands. If the goal
	// they approved names different ones (it was edited during the review),
	// they have not been shown that list: open the review again, which asks
	// about the new one. Its id differs, so the old answer does not carry over.
	// A step left unanswered keeps what the run has: an earlier "Run nothing"
	// is not overturned by a later review nobody answered.
	if q := asked; q != nil {
		if q.ID != r.AskedQuestion {
			return &StopError{Reason: "The commands in the goal changed during its review, so the reviewer has not been shown the list that would run. `" + r.resume + "` opens the review again with the new list."}
		}
		skip, stack, err := d.checksAnswer(r, q)
		if err != nil {
			// Not knowing the answer must not turn into running the commands.
			return err
		}
		r.SkipChecks, r.Stack = skip, stack
	}
	if r.Stack != "" {
		fmt.Fprintf(d.Out, "STACK  the change is tried in `%s` before the code review\n", r.Stack)
	}
	r.GoalHash, r.Locked = g.Hash(), lockedFiles(g, r.Dir())
	if len(r.Locked) > 0 {
		// Said out loud: the lock is read from the goal's wording, and the
		// reviewer should see what it caught.
		fmt.Fprintf(d.Out, "GOAL   a change to these pauses the run: %s\n", strings.Join(slices.Sorted(maps.Keys(r.Locked)), ", "))
	}
	if checks := g.Checks(); len(checks) > 0 && !r.SkipChecks {
		fmt.Fprintf(d.Out, "GOAL   approved; %d check(s) will be run: `%s`\n", len(checks), strings.Join(checks, "`, `"))
	} else {
		fmt.Fprintln(d.Out, "GOAL   approved; no command will be run to check it")
	}
	return nil
}

// approvalBanner opens the page a plan and its goal are approved on.
func approvalBanner(r *Run, text string) string {
	return withBanner("Goal and plan",
		"Run "+r.ID+". Two parts: the **goal** is what must be true at the end, and is locked. The **plan** below it is how the agent means to get there, and may change. Comment on a line to change either."+r.seedNote()+r.upToAgent()+r.stillFound(), text)
}

// approvePlanAndGoal is the one review of a plan-first run: the goal, then the
// plan. Only the goal is held to its approved text.
func (d Deps) approvePlanAndGoal(ctx context.Context, r *Run) (Stage, error) {
	path := d.path(r, approvalFile)
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		goal, gerr := os.ReadFile(d.path(r, goalFile))
		if gerr != nil {
			return "", gerr
		}
		plan, perr := os.ReadFile(d.path(r, planFile))
		if perr != nil {
			return "", perr
		}
		data = []byte(approvalBanner(r, goalTitle+"\n\n"+strings.TrimSpace(withoutBanner(string(goal)))+"\n\n---\n\n"+planMarker+"\n\n"+strings.TrimSpace(string(plan))))
		err = library.WriteFileAtomic(path, data, 0o600)
	}
	if err != nil {
		return "", err
	}
	top, planText, _ := strings.Cut(string(data), planMarker)
	if r.M3 && r.StackFound == "" {
		r.StackFound = findStack(ctx, checkouts(r, planText))
	}
	ask := goalQuestion(r, ParseGoal(top))
	if ask != nil {
		ask.File = approvalFile
	}
	// The first time a repository is used: how its pull requests are written.
	var also []review.QuestionSet
	prQ, prKeys := d.prStyleQuestion(ctx, r, planText)
	if prQ != nil {
		also = append(also, *prQ)
	}
	ticketQs := d.ticketQuestions(ctx, r)
	also = append(also, ticketQs...)
	sendQs, sendKeys, sendProps := d.sendWayQuestion(ctx, r, planText)
	if sendQs != nil {
		also = append(also, *sendQs)
	}
	hostQs, hostAsks := d.hostQuestion(ctx, r, planText)
	if hostQs != nil {
		also = append(also, *hostQs)
	}
	releaseQs, releaseKeys := d.releaseQuestions(ctx, r, planText)
	also = append(also, releaseQs...)
	approved, _, err := d.reviewWith(ctx, r, path, "the goal and the plan", ask,
		"The goal is above the heading `"+planMarker+"` and the plan below it. Keep that heading, and the banner at the top.", false, also)
	if err != nil {
		return "", err
	}
	top, plan, found := strings.Cut(approved, planMarker)
	if !found || strings.Contains(plan, planMarker) || !keptBanner(top, approvalBanner(r, "")) {
		return "", &StopError{Reason: "The page lost its banner or the heading between the goal and the plan, so what was approved cannot be told apart. Delete " + path + " and run `" + r.resume + "`."}
	}
	if hidden := hiddenText(plan); hidden != "" {
		return "", &StopError{Reason: "The plan on the page holds something it does not show. " + hidden + " Delete " + path + " and run `" + r.resume + "`."}
	}
	// The page's own heading and rule are not part of the goal.
	body, titled := strings.CutPrefix(withoutBanner(top), goalTitle)
	if !titled {
		return "", &StopError{Reason: "The page lost the goal's heading. Delete " + path + " and run `" + r.resume + "`."}
	}
	goal := strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(body), "---")) + "\n"
	g := ParseGoal(goal)
	if problems := goalProblems(goal); len(problems) > 0 {
		r.Notes = append([]string{"The goal the reviewer approved cannot be used:"}, problems...)
		return StageGoalDraft, nil
	}
	if r.Workspace != "" && r.Dir() == "" {
		// The repositories are taken once: not while the approval can still be
		// sent back for its commands.
		if q := goalQuestion(r, g); q != nil && q.ID != r.AskedQuestion {
			return "", &StopError{Reason: "The commands in the goal changed during its review, so the reviewer has not been shown the list that would run. `" + r.resume + "` opens the review again with the new list."}
		}
		if err := takeRepositories(ctx, r, plan); err != nil {
			return "", &StopError{Reason: err.Error() + " Fix the list and run `" + r.resume + "`."}
		}
		for _, st := range r.Repos() {
			fmt.Fprintf(d.Out, "REPO   %s   worktree %s\n", filepath.Base(st.Repo), st.Worktree)
		}
	}
	if err := d.acceptGoal(ctx, r, g, goalQuestion(r, g)); err != nil {
		return "", err
	}
	if err := d.keepPRStyles(r.ReviewStore, prQ, prKeys); err != nil {
		fmt.Fprintf(d.Out, "NOTE   the pull request styles were not kept: %v\n", err)
	}
	d.keepTicketAnswers(ctx, r, r.ReviewStore, ticketQs)
	if err := d.keepSend(r.ReviewStore, sendQs, sendKeys, sendProps); err != nil {
		fmt.Fprintf(d.Out, "NOTE   how the changes are sent was not kept: %v\n", err)
	}
	// From the plan as approved: an adapter program is kept as the reviewer
	// saw it, not as the agent first wrote it.
	if err := d.keepHost(r.ReviewStore, hostQs, hostAsks, plan); err != nil {
		fmt.Fprintf(d.Out, "NOTE   the git host was not kept: %v\n", err)
	}
	if err := d.keepRelease(r.ReviewStore, releaseQs, releaseKeys); err != nil {
		fmt.Fprintf(d.Out, "NOTE   how the repositories are released was not kept: %v\n", err)
	}
	d.ticketStep(ctx, r, r.ReviewStore, stepStarted, nil)
	if r.M4 {
		r.Rules = planRules(plan)
		if err := d.keepRules(ctx, r); err != nil {
			fmt.Fprintf(d.Out, "NOTE   the house rules were not kept: %v\n", err)
		}
	}
	for name, text := range map[string]string{goalFile: goal, planFile: strings.TrimSpace(plan) + "\n"} {
		if err := library.WriteFileAtomic(d.path(r, name), []byte(text), 0o600); err != nil {
			return "", err
		}
	}
	return StageBuild, nil
}

// checksQuestionFor is the commands part alone: a goal change asks only that.
// checksAnswer is what the reviewer's answer to the goal's question q makes of
// the run's commands and stack. A step they left unanswered keeps the run's.
func (d Deps) checksAnswer(r *Run, q *review.QuestionSet) (skip bool, stack string, err error) {
	skip, stack = r.SkipChecks, r.Stack
	for _, step := range q.Steps {
		picked, typed, err := d.Reviews.StepAnswer(r.ReviewStore, q.ID, step.ID)
		if err != nil {
			return false, "", err
		}
		if len(picked) == 0 && typed == "" {
			continue
		}
		switch step.ID {
		case "run":
			// Only "Run them" runs commands: typed words alone are not consent.
			skip = !slices.Contains(picked, runThem)
		case stackStep:
			stack = stackFrom(picked, typed)
		}
	}
	return skip, stack, nil
}

func checksQuestionFor(g Goal) *review.QuestionSet { return goalQuestion(&Run{}, g) }

// goalQuestion is the question on the goal's "Done when" line: which commands
// run (when the goal has any) and, for a run on milestone 3, whether to try the
// change in a dev or test stack. Nil when there is nothing to ask.
func goalQuestion(r *Run, g Goal) *review.QuestionSet {
	checks := g.Checks()
	var steps []review.QuestionStep
	if len(checks) > 0 {
		rec := 0
		steps = append(steps, review.QuestionStep{
			ID: "run", Header: "Checks",
			Prompt: "After each round of work, handcar will run these commands on this machine to check the goal: `" +
				strings.Join(checks, "`, `") + "`. Run them?",
			Options: []review.QuestionOption{
				{Label: runThem, Detail: "The work reaches you only when they pass."},
				{Label: runNothing, Detail: "No command is run. You judge the work at the code review."},
			},
			Recommended: &rec,
		})
	}
	if r.M3 {
		steps = append(steps, stackQuestion(r.StackFound))
	}
	if steps == nil {
		return nil
	}
	// The id names this exact list and offer, so an answer belongs to what it
	// was given for. With no stack offered it is the id it always was, so a
	// saved run's open question keeps its answer.
	key := strings.Join(checks, "\n")
	if r.StackFound != "" {
		key += "\n" + r.StackFound
	}
	return &review.QuestionSet{
		ID: checksQuestion + hashBytes([]byte(key))[:8], File: goalFile, NoWork: true, Kind: review.QuestionKindLine, FromLine: g.DoneLine, ToLine: g.DoneLine, Side: "new",
		Steps: steps,
	}
}

func (d Deps) planDraft(ctx context.Context, r *Run) (Stage, error) {
	text, err := d.draft(ctx, r, planFile, "plan-draft", TaskDraft)
	if err != nil {
		return "", err
	}
	if text == "" {
		return again(r, "There is no plan at "+d.path(r, planFile)+".")
	}
	if r.PlanFirst {
		if hidden := hiddenText(text); hidden != "" {
			return again(r, "The plan holds something a page does not show. "+hidden)
		}
		if r.Workspace != "" && r.Dir() == "" {
			if problem := listProblem(r.Workspace, text); problem != "" {
				return again(r, problem)
			}
		}
		if found := d.planProblems(ctx, r, text); found != nil {
			return again(r, found...)
		}
		if err := library.WriteFileAtomic(d.path(r, planFile), []byte(text+"\n"), 0o600); err != nil {
			return "", err
		}
		return StageGoalDraft, nil
	}
	if found := d.planProblems(ctx, r, text); found != nil {
		return again(r, found...)
	}
	text = withBanner("Plan: how the agent will do the work",
		"You are reviewing the plan of run "+r.ID+". Tap **"+nextStepAt(r, StagePlanReview)+"** when it reads right. Comment on a line to change it."+r.upToAgent()+r.stillFound(), text)
	if err := library.WriteFileAtomic(d.path(r, planFile), []byte(text), 0o600); err != nil {
		return "", err
	}
	return StagePlanReview, nil
}

func (d Deps) planReview(ctx context.Context, r *Run) (Stage, error) {
	if _, err := d.reviewStage(ctx, r, d.path(r, planFile), "the plan", nil, ""); err != nil {
		return "", err
	}
	fmt.Fprintln(d.Out, "PLAN   approved")
	return StageBuild, nil
}

// reviewStage stops the run at a review of file, and returns the text the
// reviewer approved.
//
// What they approved is what the review recorded at the moment of approval,
// not whatever the file holds when exec next looks: an edit that lands after
// the approval (the agent applying one more comment, say) is not approved, and
// the run stops instead of taking it.
//
// extra is added to what the agent is told about working the review.
func (d Deps) reviewStage(ctx context.Context, r *Run, file, what string, ask *review.QuestionSet, extra string) (string, error) {
	text, _, err := d.reviewOutcome(ctx, r, file, what, ask, extra)
	return text, err
}

// reviewOutcome is reviewStage that also says how the review ended. A review
// ended without approval returns the stop error and that state.
func (d Deps) reviewOutcome(ctx context.Context, r *Run, file, what string, ask *review.QuestionSet, extra string) (string, ReviewState, error) {
	return d.reviewWith(ctx, r, file, what, ask, extra, false, nil)
}

// lastReviewStage is reviewStage for a last review: it carries the quiz.
func (d Deps) lastReviewStage(ctx context.Context, r *Run, file, what, extra string) (string, error) {
	var also []review.QuestionSet
	if _, _, ok := d.tracker(r); ok {
		also = append(also, sendQuestion(r, stepReview, nil, filepath.Base(file)))
	}
	text, _, err := d.reviewWith(ctx, r, file, what, nil, extra, true, also)
	return text, err
}

func (d Deps) reviewWith(ctx context.Context, r *Run, file, what string, ask *review.QuestionSet, extra string, quiz bool, also []review.QuestionSet) (string, ReviewState, error) {
	quizPage := ""
	if quiz {
		quizPage = filepath.Base(file)
	}
	out, err := d.review(ctx, r, OpenRequest{Target: file, Also: also}, ask, "review", map[string]string{"What": what, "Output": file, "Extra": extra},
		map[string]string{"Where": file, "Copy": "", "Code": ""}, false, quizPage)
	if err != nil {
		return "", ReviewOpen, err
	}
	if out.State == ReviewEndedUnapproved {
		return "", out.State, approved(r, out, what, nil)
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return "", out.State, err
	}
	if err := approved(r, out, what, map[string]string{filepath.Base(file): hashBytes(data)}); err != nil {
		return "", out.State, err
	}
	return string(data), out.State, nil
}

// approved returns nil when the reviewer approved, and the review vouches for
// every file in current (path to content hash) as it is now. It also holds the
// other way round: a file the review vouched for must still be that file.
// Anything else stops the run with what to tell the reviewer.
func approved(r *Run, out ReviewOutcome, what string, current map[string]string) error {
	reopen := " `" + r.resume + "` opens the review again."
	if out.State != ReviewApproved {
		return &StopError{Reason: "The reviewer ended the review of " + what + " without approving it. Ask them what should change." + reopen}
	}
	for file, hash := range current {
		if out.Files[file] != hash {
			return &LookAgain{File: file}
		}
	}
	return nil
}

// LookAgain is an approval that does not cover the work as it is now: a file
// differs from what the reviewer's page showed. Nothing is wrong that anyone
// has to act on outside the review, so the run does not stop: it opens the
// review again, showing the file as it is.
type LookAgain struct{ File string }

func (e *LookAgain) Error() string {
	return e.File + " is not as the reviewer last saw it"
}

// review stops the run at a review, and returns how the reviewer ended it.
//
// It has the shape of every agent stage: have the agent do the task, then look
// at the outcome. The task is to work the review until it ends. A session
// agent is handed that task and the call ends; `exec next` skips the task and
// reads the outcome. A review that is still open is not opened again, so the
// reviewer's link keeps working.
//
// o says what to review; ask is a question to put on it, or nil. The prompt
// gets data, plus the review's Link and Store.
//
// batch is the data for what an agent handcar starts is told for each batch
// of the reviewer's comments; nil when comments are not worked during the review.
//
// answerEnds says the reviewer's answer to ask is the whole decision: the stop
// is over once they answer, with the review still open. That review stays up
// to show them what their answer did, until the run's next review opens.
//
// quizPage, for a last review, is the page's file name: the agent is first
// asked to write a quiz on it, when the review has none.
func (d Deps) review(ctx context.Context, r *Run, o OpenRequest, ask *review.QuestionSet, promptName string, data, batch map[string]string, answerEnds bool, quizPage string) (ReviewOutcome, error) {
	if !(r.Handed && d.Next) {
		o.Host, o.Log = r.Host, d.path(r, string(r.Stage)+".log")
		// The header carries the next step's button, so it is there with or
		// without the run page.
		h := HeaderFor(r)
		o.Header = &h
		if d.Page != nil {
			// The run page is the only way in, so the review stays on loopback.
			o.Host = "127.0.0.1"
		}
		rv, err := d.Reviews.Open(ctx, o)
		if err != nil {
			return ReviewOutcome{}, err
		}
		// A stop that ended on an answer left its review open: close it now.
		if r.ReviewStore != "" && r.ReviewStore != rv.Store {
			d.stopReview(r.ReviewStore)
		}
		r.ReviewStore, r.ReviewLink, r.AskedQuestion, r.ShownLink = rv.Store, rv.Link(), "", ""
		if d.Page != nil {
			// A long prompt moves to a page of the run, which only the run's
			// page serves.
			sets := []*review.QuestionSet{ask}
			for i := range o.Also {
				sets = append(sets, &o.Also[i])
			}
			if err := d.fitQuestions(r, sets...); err != nil {
				return ReviewOutcome{}, err
			}
		}
		if ask != nil {
			if err := d.Reviews.Ask(rv.Store, *ask); err != nil {
				return ReviewOutcome{}, err
			}
			r.AskedQuestion = ask.ID
		} else if err := d.Reviews.Settle(rv.Store); err != nil {
			return ReviewOutcome{}, err
		}
		for _, q := range o.Also {
			if err := d.Reviews.Ask(rv.Store, q); err != nil {
				return ReviewOutcome{}, err
			}
		}
		if d.Page != nil {
			// The run page reads which review is current from the run's state.
			// The page reaches the review on loopback, by the address it is bound
			// to, not by a friendlier name that leads elsewhere.
			r.ReviewLink = rv.Ready
			if err := d.Store.Save(r); err != nil {
				return ReviewOutcome{}, err
			}
			page, err := d.Page(r)
			if err != nil {
				return ReviewOutcome{}, err
			}
			page.Store = rv.Store
			rv, r.ShownLink = page, page.Link()
		}
		d.announce(ctx, r, rv)
	}
	data["Link"], data["Store"] = r.ReviewLink, r.ReviewStore
	if r.ShownLink != "" {
		data["Link"] = r.ShownLink
	}
	// A last review starts with the agent writing its quiz, when it has none.
	var first string
	if quizPage != "" {
		if first = d.quizTask(r, r.ReviewStore, quizPage); first != "" {
			data["Extra"] = strings.TrimSpace(first + "\n\n" + data["Extra"])
		}
	}
	t := Task{Kind: TaskReview, Store: r.ReviewStore, Text: prompt(promptName, data), First: first}
	if answerEnds {
		t.Until = r.AskedQuestion
	}
	if batch != nil {
		batch["Store"], batch["Cmd"] = r.ReviewStore, Command
		t.Batch = prompt("batch", batch)
	}
	if err := d.do(ctx, r, t); err != nil {
		return ReviewOutcome{}, err
	}
	out, err := d.Reviews.Outcome(r.ReviewStore)
	if err == nil && out.State == ReviewOpen && answerEnds {
		if picked, typed, aerr := d.Reviews.Answer(r.ReviewStore, r.AskedQuestion); aerr == nil && (len(picked) > 0 || typed != "") {
			return out, nil
		}
	}
	if err == nil && out.State == ReviewOpen {
		err = &StopError{Reason: "The review is still open. Keep working it until its end event, then run `" + Command + " exec next " + r.ID + "`."}
	}
	if err == nil && out.State == ReviewApproved {
		r.learnFrom(r.ReviewStore)
	}
	return out, err
}

// reviewSummary is what a notification says for each review a run stops at.
// It names the stop and nothing from the work.
var reviewSummary = map[Stage]string{
	StageGoalReview: "The goal is ready for your review.",
	StagePlanReview: "The plan is ready for your review.",
	StageGoalChange: "A change to the goal needs your approval.",
	StageCodeReview: "The code is ready for your review.",
	StageMerge:      "The pull request is ready to merge.",
	StagePushReview: "The commits and the pull request text are ready for your last review. Nothing is pushed yet.",
	StagePaused:     "The run is paused and needs you.",
}

func (d Deps) stopReview(store string) {
	if d.StopReview != nil {
		d.StopReview(store)
	}
}

// openReview opens a new review in the browser when its address is this
// machine: the reviewer is then sitting at it. A review at any other address
// is reached from another device, which exec cannot open a browser on; its
// link is printed, and sent by the run's notifier.
func (d Deps) openReview(r *Run, rv Review) {
	if d.Browser == nil || r.NoOpen || !LocalLink(rv.Ready) {
		return
	}
	if err := d.Browser(rv.Ready); err == nil {
		fmt.Fprintln(d.Out, "OPENED the review in your browser")
	}
}

// announce tells the reviewer a stop waits for them at rv: its links, the
// browser when it is on this machine, and the run's notifier.
func (d Deps) announce(ctx context.Context, r *Run, rv Review) {
	d.printLinks(rv)
	d.openReview(r, rv)
	d.notifyReview(ctx, r, rv)
}

// printLinks prints a review's links the way a review prints them at launch,
// and its store when it has one: a question on the run's page has none.
func (d Deps) printLinks(rv Review) {
	fmt.Fprintf(d.Out, "READY  %s\n", rv.Ready)
	for _, a := range rv.Alt {
		fmt.Fprintf(d.Out, "ALT    %s\n", a)
	}
	if rv.Store == "" {
		return
	}
	fmt.Fprintf(d.Out, "STORE  %s\n", rv.Store)
}
