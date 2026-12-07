package execrun

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/livetemplate/prereview/internal/execrun/execruntest"
)

// workspaceOf makes a folder holding the named repositories.
func workspaceOf(t *testing.T, names ...string) string {
	t.Helper()
	ws, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range names {
		if err := os.Rename(execruntest.GitRepo(t), filepath.Join(ws, n)); err != nil {
			t.Fatal(err)
		}
	}
	return ws
}

// The workspace is the folder holding the repository, found also from a linked
// worktree of it; from the folder itself it is that folder.
func TestWorkspace_Found(t *testing.T) {
	ctx := context.Background()
	ws := workspaceOf(t, "client", "app")
	tree := filepath.Join(ws, "app", ".worktrees", "feature")
	execruntest.Git(t, filepath.Join(ws, "app"), "worktree", "add", "-q", "-b", "feature", tree)
	for from, repo := range map[string]string{filepath.Join(ws, "app"): filepath.Join(ws, "app"), tree: tree, ws: ""} {
		got, r, err := FindWorkspace(ctx, from)
		if err != nil || got != ws || r != repo {
			t.Errorf("from %s: workspace %q repo %q err %v", from, got, r, err)
		}
	}
	execruntest.Git(t, filepath.Join(ws, "app"), "worktree", "add", "-q", "-b", "beside", filepath.Join(ws, "app-r-1"))
	if got := Repositories(ws); !slices.Equal(got, []string{"app", "client"}) {
		t.Errorf("repositories = %v: a linked worktree is not one", got)
	}
}

func TestPlanRepositories(t *testing.T) {
	plan := "# Plan\n\n## Repositories\n1. client\n2. `app/` (tested against)\n- client\n\n## Steps\n1. other\n"
	if got := planRepositories(plan); !slices.Equal(got, []string{"client", "app"}) {
		t.Errorf("got %v", got)
	}
}

const twoRepoPlan = "# Plan\n\nBoth change.\n\n## Repositories\n1. client\n2. app\n"

// toMultiApproval drives a workspace run to the page with its goal and plan.
func toMultiApproval(t *testing.T, plan, goal string) (*session, string) {
	t.Helper()
	ws := workspaceOf(t, "client", "app", "unrelated")
	s := &session{t: t, store: newStore(t), reviews: &fakeReviews{}, forge: &fakeForge{}, notes: &fakeNotifier{}}
	r, err := s.store.Create("", "fix both", Options{Workspace: ws, NoWatch: true})
	if err != nil {
		t.Fatal(err)
	}
	s.id = r.ID
	out, r, _ := s.call(false)
	if r.Stage != StagePlanDraft || r.Worktree != "" || !strings.Contains(out, "app, client, unrelated") {
		t.Fatalf("start: stage %q worktree %q\n%s", r.Stage, r.Worktree, out)
	}
	s.write(planFile, plan)
	if _, r, _ = s.call(true); r.Stage != StageGoalDraft {
		t.Fatalf("stage %q", r.Stage)
	}
	s.write(goalFile, goal)
	if _, r, _ = s.call(true); r.Stage != StageGoalReview {
		t.Fatalf("stage %q", r.Stage)
	}
	return s, ws
}

// Only the listed repositories get worktrees, side by side in the run's
// folder, so one reaches the other's copy by a relative path. Checks run from
// that folder, and a protected file is named from it. A later plan edit adds
// no repository.
func TestMultiRepo_WorktreesAndChecksFromTheRunFolder(t *testing.T) {
	goal := "## Done when\n- `test -f client/done.txt && test -f app/done.txt` exits 0.\n\n## Must stay true\n- `client/a.txt` stays as it is.\n"
	s, ws := toMultiApproval(t, twoRepoPlan, goal)
	s.approvePage(approvalFile)
	out, r, err := s.call(true)
	if !errors.Is(err, ErrHandedOff) || r.Stage != StageBuild {
		t.Fatalf("stage %q err %v\n%s", r.Stage, err, out)
	}
	root := filepath.Join(ws, "exec-"+r.ID)
	repos := r.Repos()
	if r.Root != root || r.Dir() != root || len(repos) != 2 || repos[0].Name != "client" || repos[1].Worktree != filepath.Join(root, "app") {
		t.Fatalf("run: root %q repos %+v", r.Root, repos)
	}
	for _, other := range []string{filepath.Join(root, "unrelated"), filepath.Join(ws, "unrelated-"+r.ID)} {
		if _, err := os.Stat(other); err == nil {
			t.Errorf("%s was made", other)
		}
	}
	if _, err := os.Stat(filepath.Join(repos[1].Worktree, "..", "client", "a.txt")); err != nil {
		t.Errorf("app cannot reach client's copy: %v", err)
	}
	if r.Locked["client/a.txt"] == "" {
		t.Errorf("locked = %v", r.Locked)
	}
	s.write(planFile, strings.Replace(twoRepoPlan, "2. app", "2. app\n3. unrelated", 1))
	for _, st := range repos {
		work(t, &Run{RepoState: *st}, "done.txt", "ok\n")
	}
	out, r, _ = s.call(true)
	if r.Stage != StageCodeReview || len(r.Repos()) != 2 || !strings.Contains(out, "ok") {
		t.Fatalf("stage %q repos %d\n%s", r.Stage, len(r.Repos()), out)
	}
}

// A name that is not a repository of the workspace sends the plan back.
func TestMultiRepo_UnknownNameIsRefused(t *testing.T) {
	ws := workspaceOf(t, "client", "app")
	for _, plan := range []string{"# Plan\n", "## Repositories\n1. ../../etc\n", "## Repositories\n1. nope\n"} {
		if listProblem(ws, plan) == "" {
			t.Errorf("accepted %q", plan)
		}
	}
}

// Under a go.work that lists only the reviewer's checkouts, a run folder gets
// its own, and a worktree of one gets GOWORK=off.
func TestGoWork_RunCopiesAreWhatGoBuilds(t *testing.T) {
	ws := t.TempDir()
	write := func(p, text string) {
		t.Helper()
		full := filepath.Join(ws, p)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("go.work", "go 1.26\n\nuse (\n\t./app\n)\n")
	write("app/go.mod", "module ex/app\n\ngo 1.26\n")
	write("app-r-1/go.mod", "module ex/app\n\ngo 1.26\n")
	write("exec-r-1/app/go.mod", "module ex/app\n\ngo 1.26\n")
	if got := goEnv(filepath.Join(ws, "app-r-1")); len(got) != 1 || got[0] != "GOWORK=off" {
		t.Errorf("a worktree beside: %v", got)
	}
	if got := goEnv(filepath.Join(ws, "app")); got != nil {
		t.Errorf("a listed module: %v", got)
	}
	if err := writeGoWork(filepath.Join(ws, "exec-r-1"), []string{"app"}); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(filepath.Join(ws, "exec-r-1", "go.work")); !strings.Contains(string(data), "./app") || !strings.Contains(string(data), "go 1.26") {
		t.Errorf("go.work = %q", data)
	}
}
