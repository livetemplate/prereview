package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// In a folder with no git repository, exec does not stop: in a session it
// hands the agent a task to ask the user and make one, with the command to run
// again. It makes no repository itself. Headless, it says so and stops.
func TestExec_NoGitAsksForARepository(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PREREVIEW_LIBRARY_DIR", t.TempDir())
	if err := os.WriteFile(filepath.Join(dir, "notes.md"), []byte("hi\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	var out bytes.Buffer
	if err := runExec([]string{"--agent", "tidy the notes"}, &out); err != nil {
		t.Fatalf("exec stopped: %v", err)
	}
	got := out.String()
	for _, want := range []string{"NOREPO " + dir + " is not a git repository", "DO     make-repository", "AskUserQuestion", "git init", ".env",
		"exec --agent 'tidy the notes'"} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in:\n%s", want, got)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
		t.Fatal("exec made the repository itself")
	}
	if err := runExec([]string{"tidy the notes"}, &out); err == nil || !strings.Contains(err.Error(), "From an agent session, exec asks you first") {
		t.Errorf("headless: %v", err)
	}
	// Made, but with no commit yet: exec says to commit first.
	if b, err := exec.Command("git", "-C", dir, "init", "-q").CombinedOutput(); err != nil {
		t.Fatal(err, string(b))
	}
	if err := runExec([]string{"--agent", "tidy the notes"}, &out); err == nil || !strings.Contains(err.Error(), "has no commit yet") {
		t.Errorf("no commit: %v", err)
	}
}
