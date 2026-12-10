package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/livetemplate/prereview/internal/execrun"
	"github.com/livetemplate/prereview/internal/review"
)

// askInput is a PreToolUse input as Claude Code sends it for AskUserQuestion
// (checked against a real session, plan D7).
func askInput(t *testing.T, cwd string) string {
	t.Helper()
	b, err := json.Marshal(map[string]any{
		"cwd": cwd, "hook_event_name": "PreToolUse", "tool_name": "AskUserQuestion",
		"tool_input": map[string]any{"questions": []map[string]any{{
			"question": "Pick A or B?", "header": "A or B", "multiSelect": false,
			"options": []map[string]string{{"label": "A", "description": "Choose A."}, {"label": "B (Recommended)", "description": "Choose B."}},
		}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// The options UI marks the option the agent would pick in its label; the card
// carries it as the recommended option, without the mark.
func TestAskHook_Steps(t *testing.T) {
	var in askHookInput
	if err := json.Unmarshal([]byte(askInput(t, "/x")), &in); err != nil {
		t.Fatal(err)
	}
	steps := in.steps()
	if len(steps) != 1 || steps[0].Prompt != "Pick A or B?" || steps[0].Header != "A or B" {
		t.Fatalf("steps %+v", steps)
	}
	if o := steps[0].Options; len(o) != 2 || o[1].Label != "B" || o[1].Detail != "Choose B." || steps[0].Recommended == nil || *steps[0].Recommended != 1 {
		t.Errorf("options %+v recommended %v", o, steps[0].Recommended)
	}
}

// The reviews whose folder holds the agent's come deepest first; a review of
// another folder is not one of them.
func TestAskHook_ReviewCandidates(t *testing.T) {
	root := t.TempDir()
	inner := filepath.Join(root, "app")
	if err := os.MkdirAll(filepath.Join(inner, "pkg"), 0o755); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	for _, rec := range []runningRecord{{PID: 1, Repo: root, Store: "outer"}, {PID: 1, Repo: inner, Store: "inner"}, {PID: 1, Repo: t.TempDir(), Store: "other"}} {
		b, _ := json.Marshal(rec)
		if err := os.WriteFile(runningPath(dir, rec.Store), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	recs := reviewCandidates(dir, filepath.Join(inner, "pkg"))
	if len(recs) != 2 || recs[0].Store != "inner" || recs[1].Store != "outer" {
		t.Errorf("candidates %+v", recs)
	}
	if recs := reviewCandidates(dir, t.TempDir()); len(recs) != 0 {
		t.Errorf("a folder no review shows matched %+v", recs)
	}
}

// The question shows in the terminal too, with its options and the
// recommended one marked.
func TestAskHook_TerminalText(t *testing.T) {
	var in askHookInput
	_ = json.Unmarshal([]byte(askInput(t, "/x")), &in)
	got := terminalText(in.steps())
	if !strings.Contains(got, "Pick A or B?") || !strings.Contains(got, "1. A: Choose A.") || !strings.Contains(got, "2. B (recommended): Choose B.") {
		t.Errorf("terminal text:\n%s", got)
	}
}

// The card goes on the file the reviewer looked at last, as a file question.
func TestAskHook_CardOnTheReview(t *testing.T) {
	store := t.TempDir()
	marks := map[string]review.FileMark{
		"old.go": {At: time.Now().Add(-time.Hour)},
		"new.md": {At: time.Now()},
	}
	b, _ := json.Marshal(marks)
	if err := os.WriteFile(filepath.Join(store, review.LastLookFileName), b, 0o600); err != nil {
		t.Fatal(err)
	}
	var in askHookInput
	_ = json.Unmarshal([]byte(askInput(t, "/x")), &in)
	id, file, err := askOnReview(runningRecord{Store: store, Repo: t.TempDir()}, in.steps())
	if err != nil || file != "new.md" || id == "" {
		t.Fatalf("id %q file %q err %v", id, file, err)
	}
	sets, err := review.LoadQuestions(filepath.Join(store, review.CommentsFileName), true)
	if err != nil || len(sets) != 1 || sets[0].ID != id || sets[0].File != "new.md" {
		t.Fatalf("sets %+v err %v", sets, err)
	}
}

// In an exec run's worktree during its build, the question pauses the run,
// and the hook blocks the tool with a message for the agent.
func TestAskHook_PausesTheRun(t *testing.T) {
	repo := execRepo(t) // and a library folder of its own
	lib := os.Getenv("PREREVIEW_LIBRARY_DIR")
	t.Setenv("PREREVIEW_ASK", "")
	store := execrun.Store{Root: filepath.Join(lib, "runs")}
	r, err := store.Create(repo, "a task", execrun.Options{})
	if err != nil {
		t.Fatal(err)
	}
	r.Worktree, r.Stage = repo, execrun.StageBuild
	if err := store.Save(r); err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	if err := runAskHook(strings.NewReader(askInput(t, repo)), &stderr); !errors.Is(err, errHookAsked) {
		t.Fatalf("err %v", err)
	}
	if !strings.Contains(stderr.String(), "run "+r.ID) {
		t.Errorf("stderr %q", stderr.String())
	}
	if _, err := os.Stat(filepath.Join(store.Dir(r.ID), "pause-request")); err != nil {
		t.Errorf("no pause was requested: %v", err)
	}

	// Asked to keep questions in the terminal, it does nothing.
	t.Setenv("PREREVIEW_ASK", "terminal")
	stderr.Reset()
	if err := runAskHook(strings.NewReader(askInput(t, repo)), &stderr); err != nil || stderr.Len() > 0 {
		t.Errorf("PREREVIEW_ASK=terminal: err %v stderr %q", err, stderr.String())
	}
}

// With no review and no run for the folder, the question opens in the
// terminal: exit 0, nothing written.
func TestAskHook_NothingRunningLetsItThrough(t *testing.T) {
	t.Setenv("PREREVIEW_LIBRARY_DIR", t.TempDir())
	t.Setenv("PREREVIEW_ASK", "")
	var stderr bytes.Buffer
	if err := runAskHook(strings.NewReader(askInput(t, t.TempDir())), &stderr); err != nil || stderr.Len() > 0 {
		t.Errorf("err %v stderr %q", err, stderr.String())
	}
	// Another tool is not its business.
	if err := runAskHook(strings.NewReader(`{"tool_name":"Bash","cwd":"/"}`), &stderr); err != nil {
		t.Errorf("another tool: %v", err)
	}
}
