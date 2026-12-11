package main

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/livetemplate/prereview/internal/execrun"
	"github.com/livetemplate/prereview/internal/execrun/execruntest"
	"github.com/livetemplate/prereview/internal/flock"
)

// execRepo makes a git repository with one commit, and points the per-user
// folder at a temp dir so the test never touches the developer's own runs.
func execRepo(t *testing.T) string {
	t.Helper()
	t.Setenv("PREREVIEW_LIBRARY_DIR", filepath.Join(t.TempDir(), "library"))
	// No test starts the real Claude Code: a run without --agent finds none.
	t.Setenv("PREREVIEW_EXEC_CLAUDE", filepath.Join(t.TempDir(), "no-claude"))
	t.Setenv("PREREVIEW_EXEC_NO_PAGE", "1") // nor start a server that outlives it
	t.Setenv("PREREVIEW_EXEC_NO_OPEN", "1") // a test must not open the developer's browser
	return execruntest.GitRepo(t)
}

func execOut(t *testing.T, args ...string) string {
	t.Helper()
	var out bytes.Buffer
	if err := runExec(args, &out); err != nil {
		t.Fatalf("exec %v: %v\n%s", args, err, out.String())
	}
	return out.String()
}

func onlyRun(t *testing.T) *execrun.Run {
	t.Helper()
	var runs []*execrun.Run
	if err := json.Unmarshal([]byte(execOut(t, "list", "--json")), &runs); err != nil {
		t.Fatal(err)
	}
	if len(runs) != 1 {
		t.Fatalf("%d runs, want 1", len(runs))
	}
	return runs[0]
}

// TestExecCmd_ListAndAbandon: a new run gets a worktree and shows in `list`;
// `abandon` closes it and keeps the branch and the worktree.
func TestExecCmd_ListAndAbandon(t *testing.T) {
	repo := execRepo(t)

	if got := execOut(t, "list"); got != "" {
		t.Errorf("list with no runs printed %q", got)
	}
	if got := strings.TrimSpace(execOut(t, "list", "--json")); got != "[]" {
		t.Errorf("list --json with no runs = %q, want []", got)
	}

	// Flags may follow the prompt, and the prompt may be several words.
	out := execOut(t, "--repo", repo, "login", "fails after refresh", "--no-plan", "--notify", "https://ntfy.example/t")
	r := onlyRun(t)
	if !strings.Contains(out, "RUN    "+r.ID+"   worktree "+r.Worktree+"   branch exec/"+r.ID) {
		t.Errorf("no RUN line in:\n%s", out)
	}
	if !strings.Contains(out, "prereview exec resume --agent "+r.ID) {
		t.Errorf("the stop does not say how to continue:\n%s", out)
	}
	if r.Input != "login fails after refresh" || !r.NoPlan || r.Notify != "https://ntfy.example/t" || r.Stage != execrun.StageGoalDraft {
		t.Errorf("run = %+v", r)
	}
	if _, err := os.Stat(filepath.Join(r.Worktree, "a.txt")); err != nil {
		t.Errorf("worktree: %v", err)
	}
	if got := execOut(t, "list"); !strings.Contains(got, r.ID+"  goal-draft") || !strings.Contains(got, "login fails after refresh") {
		t.Errorf("list = %q", got)
	}

	out = execOut(t, "abandon", r.ID)
	if !strings.Contains(out, "abandoned") || !strings.Contains(out, r.Worktree) {
		t.Errorf("abandon said:\n%s", out)
	}
	if got := onlyRun(t); got.Stage != execrun.StageAbandoned {
		t.Errorf("stage after abandon = %q", got.Stage)
	}
	if _, err := os.Stat(filepath.Join(r.Worktree, "a.txt")); err != nil {
		t.Errorf("abandon removed the worktree: %v", err)
	}
	if b := execruntest.Git(t, repo, "branch", "--list", "exec/"+r.ID); !strings.Contains(b, "exec/"+r.ID) {
		t.Errorf("abandon removed the branch: %q", b)
	}
	// An abandoned run does not start again.
	for _, args := range [][]string{{"--resume", r.ID}, {"resume", r.ID}} {
		if got := execOut(t, args...); !strings.Contains(got, "nothing to continue") {
			t.Errorf("%v on an abandoned run said %q", args, got)
		}
	}
}

// A run stopped at a stage picks up at the same stage, and does not make a
// second worktree.
func TestExecCmd_ResumeContinuesTheSameRun(t *testing.T) {
	repo := execRepo(t)
	execOut(t, "--repo", repo, "fix it")
	r := onlyRun(t)
	out := execOut(t, "resume", r.ID)
	if !strings.Contains(out, "STOP   plan-draft needs an agent") {
		t.Errorf("resume said:\n%s", out)
	}
	if got := onlyRun(t); got.Worktree != r.Worktree || got.Stage != execrun.StagePlanDraft {
		t.Errorf("after resume: %+v", got)
	}
	// A limit's value may be the next word; it is not read as a new prompt.
	out = execOut(t, "resume", r.ID, "--max-rounds", "0", "--check-timeout", "2h")
	if got := onlyRun(t); got.ID != r.ID || got.MaxRounds != "0" || got.CheckLimit != "2h" {
		t.Errorf("resume with limits: %+v\n%s", got, out)
	}
	if err := runExec([]string{"resume", r.ID, "--max-rounds", "-1"}, io.Discard); err == nil || !strings.Contains(err.Error(), "whole number") {
		t.Errorf("a bad round limit: %v", err)
	}
}

func TestExecCmd_Errors(t *testing.T) {
	repo := execRepo(t)
	notRepo := t.TempDir()
	for name, tc := range map[string]struct {
		args []string
		want string
	}{
		"no prompt":          {[]string{"--repo", repo}, "give a prompt"},
		"resume and prompt":  {[]string{"--resume", "r-0000", "fix it"}, "takes no prompt"},
		"unknown run":        {[]string{"--resume", "r-0000"}, "no such run"},
		"abandon unknown":    {[]string{"abandon", "r-0000"}, "no such run"},
		"abandon without id": {[]string{"abandon"}, "exactly one run id"},
		"resume without id":  {[]string{"resume"}, "exactly one run id"},
		"not a repository":   {[]string{"--repo", notRepo, "fix it"}, "is not a git repository, and a run needs one"},
		"mistyped flag":      {[]string{"--repo", repo, "--no-pln", "fix it"}, "not defined"},
		"dash prompt":        {[]string{"-x"}, "cannot start with a dash"},
	} {
		var out bytes.Buffer
		if err := runExec(tc.args, &out); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want it to contain %q", name, err, tc.want)
		}
	}
	// A failed start leaves no run behind.
	if got := strings.TrimSpace(execOut(t, "list", "--json")); got != "[]" {
		t.Errorf("failed starts left runs: %s", got)
	}
}

// A prompt may start with a subcommand's word: only `list` alone, or
// `abandon`/`resume` with one run id, is a subcommand.
func TestExecCmd_PromptStartingWithASubcommandWord(t *testing.T) {
	repo := execRepo(t)
	execOut(t, "--repo", repo, "list", "users", "is", "slow")
	if r := onlyRun(t); r.Input != "list users is slow" {
		t.Errorf("input = %q", r.Input)
	}
}

// A run another process is driving is not abandoned under it; the error says
// what to do.
func TestExecCmd_AbandonOfALiveRun(t *testing.T) {
	repo := execRepo(t)
	execOut(t, "--repo", repo, "fix it")
	r := onlyRun(t)
	store, _ := execRuns()
	unlock, err := flock.TryLock(filepath.Join(store.Dir(r.ID), "exec.lock"))
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	var out bytes.Buffer
	if err := runExec([]string{"abandon", r.ID}, &out); err == nil || !strings.Contains(err.Error(), "Ctrl-C") {
		t.Errorf("err = %v", err)
	}
}

// Asking for help prints the usage and starts nothing.
func TestExecCmd_HelpStartsNoRun(t *testing.T) {
	execRepo(t)
	for _, arg := range []string{"-h", "--help", "help"} {
		if got := execOut(t, arg); !strings.Contains(got, "prereview exec next <run-id>") {
			t.Errorf("exec %s printed %q", arg, got)
		}
	}
	if got := strings.TrimSpace(execOut(t, "list", "--json")); got != "[]" {
		t.Errorf("help started a run: %s", got)
	}
}

// In a session the first call hands the calling agent the plan draft: a DO
// line, the task, and the command to run when it is done.
func TestExecCmd_AgentGetsATask(t *testing.T) {
	repo := execRepo(t)
	out := execOut(t, "--agent", "--repo", repo, "fix the login")
	r := onlyRun(t)
	for _, want := range []string{"DO     plan-draft", "Draft the plan", "Then run:  prereview exec next " + r.ID} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in:\n%s", want, out)
		}
	}
	if !r.Handed || r.Stage != execrun.StagePlanDraft {
		t.Errorf("run = %+v", r)
	}
	// `next` with no plan written says so and hands the task out again.
	out = execOut(t, "next", r.ID)
	if !strings.Contains(out, "There is no plan at") || !strings.Contains(out, "DO     plan-draft") {
		t.Errorf("next without a goal said:\n%s", out)
	}
}

// `exec pause` needs a run id and a reason, works only on a build, and does
// not swallow a prompt that starts with the word.
func TestExecCmd_Pause(t *testing.T) {
	repo := execRepo(t)
	execOut(t, "--agent", "--repo", repo, "pause", "the", "animation", "when", "hidden")
	r := onlyRun(t)
	if r.Input != "pause the animation when hidden" {
		t.Fatalf("input = %q", r.Input)
	}
	for name, tc := range map[string]struct {
		args []string
		want string
	}{
		"no reason":    {[]string{"pause", r.ID}, "--reason"},
		"not building": {[]string{"pause", r.ID, "--reason", "stuck"}, "only the build can be paused"},
		"unknown run":  {[]string{"pause", "r-0000", "--reason", "stuck"}, "no such run"},
	} {
		var out bytes.Buffer
		if err := runExec(tc.args, &out); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want it to contain %q", name, err, tc.want)
		}
	}
}

// Without --agent, exec starts Claude Code for each task and runs on until a
// person is needed: here the goal review, which the fake reviewer never ends.
func TestExec_HeadlessStartsClaude(t *testing.T) {
	repo := execRepo(t)
	dir := t.TempDir()
	calls := filepath.Join(dir, "calls")
	script := "#!/bin/sh\necho \"$*\" >> '" + calls + "'\n" +
		`printf '%s\n' '{"result":"no parts","is_error":false,"num_turns":1,"total_cost_usd":0.01}'` + "\n"
	if err := os.WriteFile(filepath.Join(dir, "claude"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PREREVIEW_EXEC_CLAUDE", filepath.Join(dir, "claude"))
	out := execOut(t, "--repo", repo, "--no-plan", "fix the login")
	r := onlyRun(t)
	// The fake's goal has no parts, so the draft is asked for three times, then the run stops.
	data, _ := os.ReadFile(calls)
	if n := strings.Count(string(data), "--permission-mode plan"); n != 3 {
		t.Errorf("claude was started %d times for the draft, want 3:\n%s", n, data)
	}
	if !strings.Contains(out, "AGENT  goal-draft   started (read-only") || !strings.Contains(out, "STOP   The agent's work at goal-draft was not accepted 3 times in a row") ||
		!strings.Contains(out, "prereview exec resume "+r.ID) || strings.Contains(out, "DO     ") {
		t.Errorf("out:\n%s", out)
	}
}
