package execrun

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/livetemplate/prereview/internal/execrun/execruntest"
)

// scripted is an agent prereview starts, played by the test: it does each
// task the way a real one would, and returns when the task is finished.
type scripted struct {
	t     *testing.T
	s     *session
	tasks []Task
	// review is what the reviewer does while a review is open; nil approves.
	review func(t Task)
	// build fails the build with this, once.
	buildErr error
}

func (a *scripted) Do(_ context.Context, t Task) error {
	a.tasks = append(a.tasks, t)
	switch {
	case t.Kind == TaskReview:
		if a.review != nil {
			a.review(t)
		} else {
			if t.Stage == StagePushReview && t.First != "" {
				// The agent writes the quiz it was asked for first; the
				// reviewer answers it, then approves.
				a.s.answeredQuiz(t.Store, 0)
			}
			a.s.approve()
		}
	case t.Kind == TaskDraft:
		return os.WriteFile(t.Output, []byte(buildGoal), 0o600)
	case t.Kind == TaskGoal:
		if err := a.buildErr; err != nil {
			a.buildErr = nil
			return err
		}
		for name, text := range map[string]string{"done.txt": "ok\n", "login.go": "package login\n"} {
			if err := os.WriteFile(filepath.Join(t.Dir, name), []byte(text), 0o644); err != nil {
				return err
			}
		}
	case t.Stage == StageCommit:
		execruntest.Git(a.t, t.Dir, "add", "-A", "--", ".", ":(exclude).prereview")
		execruntest.Git(a.t, t.Dir, "commit", "-q", "-m", "Retry the login once")
		return os.WriteFile(t.Output, []byte("Retry the login once\n\nIt retries.\n"), 0o600)
	}
	return nil
}

// headless drives the run with agent until it stops, as a bare `prereview
// exec` does. It returns what was printed, the run, and the stops told.
func (s *session) headless(agent Agent) (string, *Run, error, int) {
	s.t.Helper()
	s.out.Reset()
	stops := 0
	d := Deps{Store: s.store, Out: &s.out, Agent: agent, Forge: s.forge, Reviews: s.reviews, Notifier: s.notes}
	m := Machine{Store: s.store, Actions: Actions(d), MaxRedos: 2, Resume: d.ResumeCommand}
	r, err := m.Drive(context.Background(), s.id)
	if errors.As(err, new(*StopError)) { // as the exec command does for a headless stop
		stops++
		d.NotifyStop(context.Background(), r)
	}
	saved, lerr := s.store.Load(s.id)
	if lerr != nil {
		s.t.Fatal(lerr)
	}
	return s.out.String(), saved, err, stops
}

// A headless run goes from the prompt to an open pull request in one call:
// the agent is started for each task and nothing calls `exec next`. Each task
// tells the agent where to work and what it may do.
func TestHeadless_RunToPullRequest(t *testing.T) {
	s := newSession(t, "fix the login", Options{NoPlan: true})
	r0, _ := s.store.Load(s.id)
	bare := origin(t, r0)
	a := &scripted{t: t, s: s}
	out, r, err, stops := s.headless(a)
	if err != nil || r.Stage != StageDone || r.PR == "" || stops != 0 {
		t.Fatalf("stage %q err %v stops %d\n%s", r.Stage, err, stops, out)
	}
	var kinds []TaskKind
	for _, task := range a.tasks {
		kinds = append(kinds, task.Kind)
		if task.Dir != r.Worktree || task.RunDir != s.store.Dir(s.id) {
			t.Errorf("%s: dir %q run dir %q", task.Stage, task.Dir, task.RunDir)
		}
	}
	if want := []TaskKind{TaskDraft, TaskReview, TaskGoal, TaskReview, TaskWork, TaskReview}; !slices.Equal(kinds, want) {
		t.Errorf("task kinds = %v, want %v", kinds, want)
	}
	if build := a.tasks[2]; !strings.Contains(build.Goal, "## Done when") || !strings.Contains(build.Text, "Do not commit or push") {
		t.Errorf("the build task: goal %q text %q", build.Goal, build.Text)
	}
	// The code review says how to work a batch of comments; the goal review too.
	for _, i := range []int{1, 3} {
		if b := a.tasks[i].Batch; !strings.Contains(b, "comments --out") || !strings.Contains(b, a.tasks[i].Store) || strings.Contains(b, "<no value>") {
			t.Errorf("task %d has no batch instructions: %q", i, b)
		}
	}
	if pushed := execruntest.Git(t, bare, "log", "-1", "--format=%s", r.Branch); pushed != "Retry the login once" {
		t.Errorf("pushed %q", pushed)
	}
	if strings.Contains(out, "DO     ") || strings.Contains(out, "exec next") {
		t.Errorf("a headless run handed a task to a session:\n%s", out)
	}
}

// Headless too, approving the code sends nothing without the reviewer's word:
// the run stops, and the stop is told, since nobody is at the terminal.
func TestHeadless_NothingAllowedStopsAndTells(t *testing.T) {
	s := newSession(t, "fix the login", Options{NoPlan: true})
	r0, _ := s.store.Load(s.id)
	bare := origin(t, r0)
	a := &scripted{t: t, s: s}
	a.review = func(task Task) {
		if task.Stage == StageCodeReview {
			s.reviews.picked = []string{} // approved, the question left unanswered
		}
		s.approve()
	}
	_, r, err, stops := s.headless(a)
	var stop *StopError
	if !errors.As(err, &stop) || r.Stage != StageCodeReview || stops != 1 || !strings.Contains(stop.Reason, "exec resume "+s.id) || strings.Contains(stop.Reason, "--agent") {
		t.Fatalf("stage %q err %v stops %d", r.Stage, err, stops)
	}
	last := s.notes.notices[len(s.notes.notices)-1]
	if last.Summary != "The run stopped and needs you." || strings.Contains(last.Text, r.Worktree) {
		t.Errorf("the stop's notice = %+v", last)
	}
	if head := execruntest.Git(t, r.Worktree, "rev-parse", "HEAD"); head != r.Base {
		t.Errorf("a commit was made")
	}
	if pushed := execruntest.Git(t, bare, "branch", "--list", r.Branch); pushed != "" {
		t.Errorf("the branch was pushed")
	}
}

// An agent that fails or hits a limit during the build pauses the run: the
// reviewer rules on the work so far. During a draft it stops the run.
func TestBuild_ExitErrorPauses(t *testing.T) {
	s := newSession(t, "fix the login", Options{NoPlan: true})
	a := &scripted{t: t, s: s, buildErr: &AgentError{Reason: "claude ended with an error after 3 turn(s): error_max_budget_usd."}}
	a.review = func(task Task) {
		if task.Stage == StagePaused {
			if task.Batch != "" {
				t.Errorf("a paused review must not have its comments worked: %q", task.Batch)
			}
			s.reviews.state, s.reviews.picked = ReviewEndedUnapproved, []string{abandonRun}
			return
		}
		s.approve()
	}
	out, r, err, _ := s.headless(a)
	if err != nil || r.Stage != StageAbandoned || r.GoalRuns != 1 {
		t.Fatalf("stage %q err %v\n%s", r.Stage, err, out)
	}
	q := s.reviews.asked[len(s.reviews.asked)-1]
	if !strings.HasPrefix(q.ID, pausedQuestion) || !strings.Contains(q.Steps[0].Prompt, "error_max_budget_usd") {
		t.Errorf("the pause question = %+v", q)
	}
}

// A stage whose result is not accepted is asked for again, but not without
// end: headless, the run stops for a person after three tries.
func TestHeadless_RedoLimitStops(t *testing.T) {
	s := newSession(t, "fix the login", Options{NoPlan: true})
	empty := agentFunc(func(_ context.Context, task Task) error {
		return os.WriteFile(task.Output, []byte("no parts here\n"), 0o600)
	})
	_, r, err, stops := s.headless(empty)
	var stop *StopError
	if !errors.As(err, &stop) || r.Stage != StageGoalDraft || stops != 1 || !strings.Contains(stop.Reason, "not accepted 3 times in a row") {
		t.Fatalf("stage %q err %v stops %d", r.Stage, err, stops)
	}
}

type agentFunc func(context.Context, Task) error

func (f agentFunc) Do(ctx context.Context, t Task) error { return f(ctx, t) }

// TestRun_ChangesHands: a run started in a session is finished headless, and
// one started headless is finished in a session. The state on disk is the same.
func TestRun_ChangesHands(t *testing.T) {
	// Session first: the goal draft is handed out, then the run goes headless.
	s := newSession(t, "fix the login", Options{NoPlan: true})
	r0, _ := s.store.Load(s.id)
	origin(t, r0)
	if out, r, err := s.call(false); !errors.Is(err, ErrHandedOff) || r.Stage != StageGoalDraft || !r.Handed || !strings.Contains(out, "DO     goal-draft") {
		t.Fatalf("session start: stage %q err %v", r.Stage, err)
	}
	if _, r, err, _ := s.headless(&scripted{t: t, s: s}); err != nil || r.Stage != StageDone {
		t.Fatalf("finished headless: stage %q err %v", r.Stage, err)
	}

	// Headless first, stopped when the build's agent fails to start; then a session.
	s = newSession(t, "fix the login", Options{NoPlan: true})
	a := &scripted{t: t, s: s}
	a.review = func(task Task) {
		if task.Stage == StagePaused {
			s.reviews.state, s.reviews.picked = ReviewEndedUnapproved, []string{giveInstructions}
			return
		}
		s.approve()
	}
	stopAtBuild := agentFunc(func(ctx context.Context, task Task) error {
		if task.Kind == TaskGoal {
			return context.Canceled // the terminal was closed
		}
		return a.Do(ctx, task)
	})
	if _, r, err, _ := s.headless(stopAtBuild); !errors.Is(err, context.Canceled) || r.Stage != StageBuild {
		t.Fatalf("headless start: stage %q err %v", r.Stage, err)
	}
	out, r, err := s.call(false)
	if !errors.Is(err, ErrHandedOff) || r.Stage != StageBuild || !strings.Contains(out, "DO     build") {
		t.Fatalf("picked up in a session: stage %q err %v\n%s", r.Stage, err, out)
	}
	work(t, r, "done.txt", "ok\n")
	if out, r, _ = s.call(true); r.Stage != StageCodeReview || !strings.Contains(out, "DO     code-review") {
		t.Fatalf("session build: stage %q\n%s", r.Stage, out)
	}
}

// fakeClaude writes a claude that records its arguments and folder, and
// answers as script (a shell fragment) says.
func fakeClaude(t *testing.T, script string) (bin, calls string) {
	t.Helper()
	dir := t.TempDir()
	bin, calls = filepath.Join(dir, "claude"), filepath.Join(dir, "calls")
	body := "#!/bin/sh\n{ pwd; for a in \"$@\"; do printf '%s\\n' \"$a\"; done; echo ---; } >> '" + calls + "'\n" + script + "\n"
	if err := os.WriteFile(bin, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return bin, calls
}

const claudeOK = `printf '%s\n' '{"result":"## Done when\n- it works","is_error":false,"subtype":"success","num_turns":2,"total_cost_usd":0.12}'`

// TestAgentClaude_Args: a draft runs read-only; a build runs in auto with a
// spend limit, the approved goal as the /goal condition and its instructions
// in a system prompt file; permissions are never bypassed.
func TestAgentClaude_Args(t *testing.T) {
	bin, calls := fakeClaude(t, claudeOK)
	run, dir := t.TempDir(), t.TempDir()
	var out strings.Builder
	c := Claude{Bin: bin, Out: &out, BudgetUSD: 3}
	draft := Task{Kind: TaskDraft, Stage: StageGoalDraft, Text: "Draft the goal.", Notes: []string{"last time it had no parts"}, Dir: dir, RunDir: run, Output: filepath.Join(run, "goal.md")}
	build := Task{Kind: TaskGoal, Stage: StageBuild, Text: "Do the work. Do not commit.", Goal: "## Done when\n- `true` exits 0.\n", Dir: dir, RunDir: run}
	prTask := Task{Kind: TaskWork, Stage: StageCommit, Text: "Commit the work.", Dir: dir, RunDir: run}
	for _, task := range []Task{draft, build, prTask} {
		if err := c.Do(context.Background(), task); err != nil {
			t.Fatalf("%s: %v", task.Stage, err)
		}
	}
	data, _ := os.ReadFile(calls)
	got := strings.Split(strings.TrimSuffix(string(data), "---\n"), "---\n")
	if len(got) != 3 {
		t.Fatalf("claude was called %d times:\n%s", len(got), data)
	}
	want := [][]string{
		{"--permission-mode\nplan\n", "Read this first:\n- last time it had no parts", "Draft the goal.", "Reply with the file's full text", "--max-budget-usd\n3.00\n", "--add-dir\n" + run + "\n"},
		{"-p\n/goal ## Done when\n- `true` exits 0.\n", "--permission-mode\nauto\n", "--max-budget-usd\n3.00\n", "--append-system-prompt-file\n" + filepath.Join(run, "build-task.md") + "\n"},
		{"-p\nCommit the work.\n", "--permission-mode\nauto\n"},
	}
	for i, call := range got {
		if !strings.HasPrefix(call, dir+"\n") && !strings.Contains(call, filepath.Base(dir)) {
			t.Errorf("call %d did not run in the worktree:\n%s", i, call)
		}
		for _, w := range want[i] {
			if !strings.Contains(call, w) {
				t.Errorf("call %d has no %q:\n%s", i, w, call)
			}
		}
		if strings.Contains(call, "bypassPermissions") || strings.Contains(call, "dangerously") {
			t.Errorf("call %d bypasses permissions:\n%s", i, call)
		}
	}
	if strings.Contains(got[0], "append-system-prompt") || strings.Contains(got[2], "/goal") {
		t.Errorf("a draft or a commit task ran as a goal run")
	}
	// The read-only draft's reply became the file; the build's instructions are in its file.
	if goal, _ := os.ReadFile(draft.Output); string(goal) != "## Done when\n- it works\n" {
		t.Errorf("goal.md = %q", goal)
	}
	if task, _ := os.ReadFile(filepath.Join(run, "build-task.md")); !strings.Contains(string(task), "Do not commit.") {
		t.Errorf("build-task.md = %q", task)
	}
	if !strings.Contains(out.String(), "AGENT  build   finished") || !strings.Contains(out.String(), "2 turn(s), $0.12") {
		t.Errorf("progress:\n%s", out.String())
	}
}

// TestBuild_TimeLimitPauses: an agent still running at the time limit is
// stopped, and the run pauses.
func TestBuild_TimeLimitPauses(t *testing.T) {
	bin, _ := fakeClaude(t, "case \"$*\" in *'/goal #'*) exec sleep 30;; esac\n"+strings.Replace(claudeOK, `## Done when\n- it works`, strings.ReplaceAll(strings.TrimSpace(buildGoal), "\n", `\n`), 1))
	s := newSession(t, "fix the login", Options{NoPlan: true})
	c := Claude{Bin: bin, Out: &s.out, Reviews: s.reviews, TimeLimit: 300 * time.Millisecond}
	reviews := 0
	agent := agentFunc(func(ctx context.Context, task Task) error {
		if task.Kind == TaskReview {
			if reviews++; task.Stage == StagePaused {
				s.reviews.state, s.reviews.picked = ReviewEndedUnapproved, []string{abandonRun}
			} else {
				s.approve()
			}
			return nil
		}
		return c.Do(ctx, task)
	})
	out, r, err, _ := s.headless(agent)
	if err != nil || r.Stage != StageAbandoned {
		t.Fatalf("stage %q err %v\n%s", r.Stage, err, out)
	}
	if q := s.reviews.asked[len(s.reviews.asked)-1]; !strings.Contains(q.Steps[0].Prompt, "time limit of 300ms") {
		t.Errorf("the pause does not name the time limit: %q", q.Steps[0].Prompt)
	}
}

// An agent that exits with an error, or is not installed, is a failure with a
// reason a person can act on.
func TestAgentClaude_Failures(t *testing.T) {
	var out strings.Builder
	task := Task{Kind: TaskWork, Stage: StageCommit, Text: "x", Dir: t.TempDir(), RunDir: t.TempDir()}
	var failed *AgentError

	bin, _ := fakeClaude(t, `printf '%s\n' '{"is_error":true,"subtype":"error_max_budget_usd","num_turns":7}'; exit 1`)
	if err := (Claude{Bin: bin, Out: &out}).Do(context.Background(), task); !errors.As(err, &failed) || !strings.Contains(failed.Reason, "error_max_budget_usd") || !strings.Contains(failed.Reason, "7 turn(s)") {
		t.Errorf("a failed run: %v", err)
	}
	bin, _ = fakeClaude(t, `echo "not logged in" >&2; exit 1`)
	if err := (Claude{Bin: bin, Out: &out}).Do(context.Background(), task); !errors.As(err, &failed) || !strings.Contains(failed.Reason, "not logged in") {
		t.Errorf("no result: %v", err)
	}
	if err := (Claude{Bin: filepath.Join(t.TempDir(), "none"), Out: &out}).Do(context.Background(), task); !errors.As(err, &failed) || !strings.Contains(failed.Reason, "was not found") {
		t.Errorf("not installed: %v", err)
	}
	// Interrupted is not a failure of the agent: the run is not paused for it.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := (Claude{Bin: bin, Out: &out}).Do(ctx, task); !errors.Is(err, context.Canceled) || errors.As(err, new(*AgentError)) {
		t.Errorf("interrupted: %v", err)
	}
}

// During a review the agent is started once for each batch of comments, with
// the batch's instructions, and not when there is nothing to work.
func TestAgentClaude_ReviewWorksEachBatch(t *testing.T) {
	bin, calls := fakeClaude(t, claudeOK)
	var out strings.Builder
	rv := &fakeReviews{events: []ReviewEvents{{Comments: 2}, {Comments: 0}, {Comments: 1}, {Ended: true}}}
	c := Claude{Bin: bin, Out: &out, Reviews: rv}
	task := Task{Kind: TaskReview, Stage: StageCodeReview, Text: "Give them this link", Batch: "Work this one batch", Store: "/s", Dir: t.TempDir(), RunDir: t.TempDir()}
	if err := c.Do(context.Background(), task); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(calls)
	if n := strings.Count(string(data), "---\n"); n != 2 || strings.Count(string(data), "-p\nWork this one batch\n") != 2 || strings.Contains(string(data), "Give them this link") {
		t.Errorf("claude was called %d times:\n%s", n, data)
	}
	// With no batch instructions (a paused run), comments are left for the next build.
	rv.events, task.Batch = []ReviewEvents{{Comments: 3}, {Ended: true}}, ""
	if err := c.Do(context.Background(), task); err != nil {
		t.Fatal(err)
	}
	if data2, _ := os.ReadFile(calls); len(data2) != len(data) {
		t.Errorf("an agent worked a paused review's comments")
	}
}

func TestUnfence(t *testing.T) {
	for in, want := range map[string]string{
		"## Done when\n- x":                     "## Done when\n- x",
		"```markdown\n## Done when\n- x\n```":   "## Done when\n- x",
		"```\n## Done when\n```\n":              "## Done when",
		"## Done when\n- `go test` passes\n```": "## Done when\n- `go test` passes\n```",
	} {
		if got := unfence(in); got != want {
			t.Errorf("unfence(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestHeadless_RealClaude runs a whole headless run with the installed Claude
// Code: the draft, the build, the commit and the pull request text. The test
// plays only the reviewer and the code host. It spends real money, so it runs
// only when PREREVIEW_REAL_CLAUDE=1.
func TestHeadless_RealClaude(t *testing.T) {
	if os.Getenv("PREREVIEW_REAL_CLAUDE") != "1" {
		t.Skip("set PREREVIEW_REAL_CLAUDE=1 to run against the installed Claude Code")
	}
	s := newSession(t, "Add a file named hello.txt at the top of the repository whose only content is the line: hello", Options{NoPlan: true})
	r0, _ := s.store.Load(s.id)
	bare := origin(t, r0)
	c := Claude{Out: os.Stderr, Reviews: s.reviews, BudgetUSD: 3, TimeLimit: 10 * time.Minute}
	agent := agentFunc(func(ctx context.Context, task Task) error {
		if task.Kind == TaskReview {
			if goal, err := os.ReadFile(filepath.Join(task.RunDir, goalFile)); err == nil && task.Stage == StageGoalReview {
				t.Logf("the drafted goal:\n%s", goal)
			}
			s.approve()
			return nil
		}
		return c.Do(ctx, task)
	})
	out, r, err, _ := s.headless(agent)
	t.Logf("output:\n%s", out)
	if err != nil || r.Stage != StageDone {
		t.Fatalf("stage %q err %v notes %v", r.Stage, err, r.Notes)
	}
	if got := execruntest.Git(t, bare, "show", r.Branch+":hello.txt"); strings.TrimSpace(got) != "hello" {
		t.Errorf("pushed hello.txt = %q", got)
	}
	t.Logf("pushed: %s; pull request text: %q", execruntest.Git(t, bare, "log", "--format=%s", r.Base+".."+r.Branch), s.forge.prs)
}

// TestAgentClaude_ReviewEndsOnTheAnswer: headless, a review whose task names a
// question stops being watched once the reviewer answers it. They do not
// have to end the review as well.
func TestAgentClaude_ReviewEndsOnTheAnswer(t *testing.T) {
	open := []ReviewEvents{{}, {}, {}, {}, {}}
	rv := &fakeReviews{events: append([]ReviewEvents(nil), open...)}
	c := Claude{Bin: "unused", Out: &strings.Builder{}, Reviews: rv}
	rv.picked = []string{changeGoal}
	if err := c.Do(context.Background(), Task{Kind: TaskReview, Store: "s", Until: "exec-paused-1"}); err != nil || rv.watches != 1 {
		t.Fatalf("answered: err %v after %d watch(es), want the first", err, rv.watches)
	}
	// No question named: the same events are watched to the review's end.
	rv = &fakeReviews{events: append([]ReviewEvents(nil), open...), picked: []string{changeGoal}}
	c.Reviews = rv
	if err := c.Do(context.Background(), Task{Kind: TaskReview, Store: "s"}); err != nil || rv.watches != len(open)+1 {
		t.Fatalf("no question: err %v after %d watch(es), want %d", err, rv.watches, len(open)+1)
	}
}
