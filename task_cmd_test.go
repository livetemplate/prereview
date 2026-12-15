package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestBareTask: a sentence or a link is a task; a path, a subcommand or a
// review flag keeps its meaning.
func TestBareTask(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "two words.md"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		args []string
		want bool
	}{
		{[]string{"Fix the crash when a guest checks out with an empty cart"}, true},
		{[]string{"https://github.com/acme/app/issues/88"}, true},
		{[]string{"--agent", "Fix the crash when a guest checks out"}, true},
		{[]string{filepath.Join(dir, "two words.md")}, false}, // a file, though it has a space
		{[]string{"docs"}, false},                              // one word: a path, or a mistyped one
		{[]string{"done"}, false},
		{[]string{"--agent", "."}, false},
		{[]string{"--host", "127.0.0.1", "Fix the crash please"}, false}, // a review flag
		{[]string{"Fix the crash", "and more"}, false},
		{nil, false},
	} {
		if got := bareTask(tc.args); got != tc.want {
			t.Errorf("bareTask(%q) = %v, want %v", tc.args, got, tc.want)
		}
	}
}

// TestBareTask_StartsARun: `handcar --agent "<sentence>"` in a repository
// starts a run, as `handcar exec --agent` does.
func TestBareTask_StartsARun(t *testing.T) {
	repo := execRepo(t)
	res := runBinIn(t, repo, "--agent", "Fix the crash when a guest checks out with an empty cart")
	if res.exit != 0 || !strings.Contains(res.stdout, "RUN    r-") || !strings.Contains(res.stdout, "DO     plan-draft") {
		t.Fatalf("exit %d\nstdout: %s\nstderr: %s", res.exit, res.stdout, res.stderr)
	}
	if r := onlyRun(t); r.Input != "Fix the crash when a guest checks out with an empty cart" {
		t.Errorf("run input = %q", r.Input)
	}
}

// runBinIn is runBin with dir as the working directory.
func runBinIn(t *testing.T, dir string, args ...string) runResult {
	t.Helper()
	cmd := exec.Command(prereviewBin(t), args...)
	cmd.Dir = dir
	var outBuf, errBuf strings.Builder
	cmd.Stdout, cmd.Stderr = &outBuf, &errBuf
	exit := 0
	if err := cmd.Run(); err != nil {
		ee, ok := err.(*exec.ExitError)
		if !ok {
			t.Fatalf("run %v: %v", args, err)
		}
		exit = ee.ExitCode()
	}
	return runResult{outBuf.String(), errBuf.String(), exit}
}
