package main

import (
	"bytes"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/livetemplate/handcar/internal/execrun"
	"github.com/livetemplate/handcar/internal/execrun/execruntest"
)

// treeState is every file under dir but .git, by path, with its content.
func treeState(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == ".git" {
				return filepath.SkipDir
			}
			return nil
		}
		data, err := os.ReadFile(p)
		rel, _ := filepath.Rel(dir, p)
		out[rel] = string(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func mustWrite(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestExecAdopt_Worktree: the run uses the worktree it adopts, and its
// branch, and makes no worktree of its own.
func TestExecAdopt_Worktree(t *testing.T) {
	repo := execRepo(t)
	wt := filepath.Join(t.TempDir(), "fix")
	execruntest.Git(t, repo, "worktree", "add", "-q", "-b", "fix-it", wt)
	mustWrite(t, filepath.Join(wt, "a.txt"), "one\ntwo\n")

	execOut(t, "--adopt", wt, "fix it")
	r := onlyRun(t)
	if r.Worktree != realDir(t, wt) || r.Branch != "fix-it" || r.Adopt == "" {
		t.Fatalf("run = worktree %q branch %q adopt %q", r.Worktree, r.Branch, r.Adopt)
	}
	if list := execruntest.Git(t, repo, "worktree", "list"); strings.Count(list, "\n") != 1 {
		t.Errorf("a second worktree was made:\n%s", list)
	}
	if got, _ := os.ReadFile(filepath.Join(r.Worktree, "a.txt")); string(got) != "one\ntwo\n" {
		t.Errorf("the adopted work changed: %q", got)
	}
}

// TestExecAdopt_CopiesUncommitted: a checkout's edits and new files reach the
// run's worktree, and the checkout stays byte for byte as it was.
func TestExecAdopt_CopiesUncommitted(t *testing.T) {
	repo := execRepo(t)
	mustWrite(t, filepath.Join(repo, "a.txt"), "one\nedited\n")
	mustWrite(t, filepath.Join(repo, "docs", "new.md"), "# New\n")
	before := treeState(t, repo)
	status := execruntest.Git(t, repo, "status", "--porcelain")

	execOut(t, "--adopt", repo, "fix it")
	r := onlyRun(t)
	if r.Worktree == "" || r.Worktree == realDir(t, repo) {
		t.Fatalf("worktree = %q", r.Worktree)
	}
	got := treeState(t, r.Worktree)
	for path, text := range before {
		if got[path] != text {
			t.Errorf("%s in the run's worktree = %q, want %q", path, got[path], text)
		}
	}
	if after := treeState(t, repo); !maps.Equal(before, after) {
		t.Errorf("the checkout changed:\nbefore %v\nafter  %v", before, after)
	}
	if s := execruntest.Git(t, repo, "status", "--porcelain"); s != status {
		t.Errorf("the checkout's status changed: %q, was %q", s, status)
	}
}

// TestExecAdopt_RefusesAnOpenRunsWorktree: the worktree of a run that is
// still open is that run's.
func TestExecAdopt_RefusesAnOpenRunsWorktree(t *testing.T) {
	repo := execRepo(t)
	execOut(t, "--repo", repo, "fix it")
	r := onlyRun(t)
	var out bytes.Buffer
	err := runExec([]string{"--adopt", r.Worktree, "fix it again"}, &out)
	if err == nil || !strings.Contains(err.Error(), r.ID) {
		t.Fatalf("err = %v", err)
	}
}

// TestExecDetach_KeepsWorktree: detach closes the run and keeps the
// worktree, the branch and what was approved.
func TestExecDetach_KeepsWorktree(t *testing.T) {
	repo := execRepo(t)
	execOut(t, "--repo", repo, "fix it")
	r := onlyRun(t)
	mustWrite(t, filepath.Join(r.Worktree, "a.txt"), "one\nwork\n")

	out := execOut(t, "detach", r.ID)
	if !strings.Contains(out, "detached") || !strings.Contains(out, r.Worktree) || !strings.Contains(out, "--adopt "+r.Worktree) {
		t.Errorf("detach said:\n%s", out)
	}
	got := onlyRun(t)
	if got.Stage != execrun.StageDetached || got.Worktree != r.Worktree || got.Branch != r.Branch {
		t.Errorf("run after detach = stage %q worktree %q branch %q", got.Stage, got.Worktree, got.Branch)
	}
	if data, _ := os.ReadFile(filepath.Join(r.Worktree, "a.txt")); string(data) != "one\nwork\n" {
		t.Errorf("detach changed the work: %q", data)
	}
	if b := execruntest.Git(t, repo, "branch", "--list", r.Branch); !strings.Contains(b, r.Branch) {
		t.Errorf("detach removed the branch: %q", b)
	}
}

// TestExecDetach_LeavesIssue: detaching leaves the ticket where the run last
// moved it; a run that moved none prints no TICKET line.
func TestExecDetach_LeavesIssue(t *testing.T) {
	repo := execRepo(t)
	execOut(t, "--repo", repo, "fix it")
	r := onlyRun(t)
	if out := execOut(t, "detach", r.ID); strings.Contains(out, "TICKET") {
		t.Errorf("detach spoke of a ticket the run never moved:\n%s", out)
	}
}

// TestExecDetach_Refused: a detached run does not go on: next and resume say
// there is nothing to continue and how to make it a run again, and list shows
// it as detached.
func TestExecDetach_Refused(t *testing.T) {
	repo := execRepo(t)
	execOut(t, "--repo", repo, "fix it")
	r := onlyRun(t)
	execOut(t, "detach", r.ID)
	for _, args := range [][]string{{"next", r.ID}, {"resume", r.ID}, {"--resume", r.ID}} {
		if got := execOut(t, args...); !strings.Contains(got, "detached; nothing to continue") || !strings.Contains(got, "--adopt "+r.Worktree) {
			t.Errorf("%v on a detached run said:\n%s", args, got)
		}
	}
	if got := onlyRun(t); got.Stage != execrun.StageDetached {
		t.Errorf("stage after next = %q", got.Stage)
	}
	if got := execOut(t, "list"); !strings.Contains(got, r.ID+"  detached") {
		t.Errorf("list = %q", got)
	}
}

// TestExecUpgradeDowngrade: one-off work becomes a run, goes back to one-off,
// and becomes a run again, and no change is lost on the way.
func TestExecUpgradeDowngrade(t *testing.T) {
	repo := execRepo(t)
	mustWrite(t, filepath.Join(repo, "a.txt"), "one\nstep one\n")

	execOut(t, "--adopt", repo, "fix it")
	first := onlyRun(t)
	mustWrite(t, filepath.Join(first.Worktree, "b.txt"), "step two\n")
	execOut(t, "detach", first.ID)

	mustWrite(t, filepath.Join(first.Worktree, "c.txt"), "step three, by hand\n")
	execOut(t, "--adopt", first.Worktree, "fix it")
	var second *execrun.Run
	runs, err := execRunsList(t)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range runs {
		if r.ID != first.ID {
			second = r
		}
	}
	if second == nil || second.Worktree != first.Worktree || second.Branch != first.Branch {
		t.Fatalf("second run = %+v, want the first's worktree %q", second, first.Worktree)
	}
	got := treeState(t, second.Worktree)
	for path, want := range map[string]string{"a.txt": "one\nstep one\n", "b.txt": "step two\n", "c.txt": "step three, by hand\n"} {
		if got[path] != want {
			t.Errorf("%s = %q, want %q", path, got[path], want)
		}
	}
}

func execRunsList(t *testing.T) ([]*execrun.Run, error) {
	t.Helper()
	store, err := execRuns()
	if err != nil {
		return nil, err
	}
	return store.List()
}

func realDir(t *testing.T, dir string) string {
	t.Helper()
	r, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	return r
}
