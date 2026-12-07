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

// toTwoCodeReviews takes a two-repository run to its first code review, each
// repository with a change and a remote of its own.
func toTwoCodeReviews(t *testing.T) (*session, *Run, []string) {
	t.Helper()
	goal := "## Done when\n- `test -f client/done.txt && test -f app/done.txt` exits 0.\n\n## Must stay true\n- The login works.\n"
	s, _ := toMultiApproval(t, twoRepoPlan, goal)
	s.approvePage(approvalFile)
	_, r, _ := s.call(true)
	var remotes []string
	for _, st := range r.Repos() {
		bare := filepath.Join(t.TempDir(), "origin.git")
		execruntest.Git(t, t.TempDir(), "init", "-q", "--bare", bare)
		execruntest.Git(t, st.Repo, "remote", "add", "origin", bare)
		execruntest.Git(t, st.Repo, "config", "user.name", "t")
		execruntest.Git(t, st.Repo, "config", "user.email", "t@example.com")
		work(t, &Run{RepoState: *st}, "done.txt", "ok\n")
		remotes = append(remotes, bare)
	}
	_, r, _ = s.call(true)
	if r.Stage != StageCodeReview {
		t.Fatalf("stage %q", r.Stage)
	}
	return s, r, remotes
}

func (s *session) nothingPushed(r *Run, remotes []string, when string) {
	s.t.Helper()
	for _, bare := range remotes {
		if out := execruntest.Git(s.t, bare, "branch", "--list", r.Branch); out != "" {
			s.t.Fatalf("%s: pushed to %s", when, bare)
		}
	}
	if len(s.forge.prs) != 0 {
		s.t.Fatalf("%s: a pull request was opened", when)
	}
}

// Each repository has its own code review and commit answer; nothing is pushed
// until the one last review is approved, which then pushes both, opens both
// pull requests and links them.
func TestMultiRepo_NothingPushedUntilAllApproved(t *testing.T) {
	s, r, remotes := toTwoCodeReviews(t)
	if got := s.reviews.outs[len(s.reviews.outs)-1]; !strings.HasSuffix(got, "work-client") {
		t.Fatalf("first review: %s", got)
	}
	s.approve()
	out, r, err := s.call(true)
	if !errors.Is(err, ErrHandedOff) || r.Stage != StageCodeReview || r.At != 1 || !strings.HasSuffix(s.reviews.outs[len(s.reviews.outs)-1], "work-app") {
		t.Fatalf("second review: stage %q at %d err %v\n%s", r.Stage, r.At, err, out)
	}
	s.nothingPushed(r, remotes, "after one approval")
	s.approve()
	out, r, _ = s.call(true)
	if r.Stage != StageCommit || !strings.Contains(out, "client") || !strings.Contains(out, "pr-app.md") {
		t.Fatalf("commit: stage %q\n%s", r.Stage, out)
	}
	for _, st := range r.Repos() {
		commit(t, &Run{RepoState: *st}, "Add done to "+st.Name)
		s.write("pr-"+st.Name+".md", "Change "+st.Name+"\n\nWhy.\n")
	}
	_, r, _ = s.call(true)
	if r.Stage != StagePushReview {
		t.Fatalf("stage %q", r.Stage)
	}
	page := s.read(pushFile)
	for _, want := range []string{repoHeading("client"), repoHeading("app"), "Change client", "Change app", "+ok"} {
		if !strings.Contains(page, want) {
			t.Errorf("no %q on the last review:\n%s", want, page)
		}
	}
	s.nothingPushed(r, remotes, "while the last review is open")
	s.approve()
	out, r, err = s.call(true)
	if err != nil || r.Stage != StageDone || len(s.forge.prs) != 2 || len(s.forge.edits) != 2 {
		t.Fatalf("stage %q err %v prs %d\n%s", r.Stage, err, len(s.forge.prs), out)
	}
	for i, bare := range remotes {
		if execruntest.Git(t, bare, "rev-parse", r.Branch) != r.Repos()[i].Pushed || r.Repos()[i].Pushed == "" {
			t.Errorf("repository %d is not pushed", i)
		}
	}
	if !strings.Contains(s.forge.edits[0], "merged in this order") {
		t.Errorf("not linked: %q", s.forge.edits[0])
	}
}

// The second push fails after the first succeeded: a resume pushes only what
// is missing and does not ask again.
func TestMultiRepo_PartialPushResumes(t *testing.T) {
	s, r, remotes := toTwoCodeReviews(t)
	s.approve()
	s.call(true)
	s.approve()
	_, r, _ = s.call(true)
	for _, st := range r.Repos() {
		commit(t, &Run{RepoState: *st}, "x")
		s.write("pr-"+st.Name+".md", "T\n")
	}
	_, r, _ = s.call(true)
	if err := os.Rename(remotes[1], remotes[1]+".away"); err != nil {
		t.Fatal(err)
	}
	s.approve()
	var stop *StopError
	_, r, err := s.call(true)
	if !errors.As(err, &stop) || r.Stage != StagePushReview || r.Repos()[0].Pushed == "" || r.Repos()[1].Pushed != "" || r.Name != "client" {
		t.Fatalf("partial: stage %q err %v repos %+v", r.Stage, err, r.Repos())
	}
	if err := os.Rename(remotes[1]+".away", remotes[1]); err != nil {
		t.Fatal(err)
	}
	opens := s.reviews.opens
	if _, r, err = s.call(false); err != nil || r.Stage != StageDone || s.reviews.opens != opens || len(s.forge.prs) != 2 {
		t.Fatalf("resume: stage %q err %v prs %d", r.Stage, err, len(s.forge.prs))
	}
}

// A link where the run's folder or its go.work goes is not written through.
func TestMultiRepo_LinksAreNotWrittenThrough(t *testing.T) {
	ws, away := t.TempDir(), t.TempDir()
	if err := os.Symlink(away, filepath.Join(ws, "exec-r-1")); err != nil {
		t.Fatal(err)
	}
	if err := ownFolder(filepath.Join(ws, "exec-r-1")); err == nil {
		t.Error("a link was taken as the run's folder")
	}
	root := filepath.Join(ws, "run")
	if err := ownFolder(root); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "app"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "app", "go.mod"), []byte("module a\n\ngo 1.26\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(away, "mine")
	if err := os.WriteFile(target, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(root, "go.work")); err != nil {
		t.Fatal(err)
	}
	if err := writeGoWork(root, []string{"app"}); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(target); string(got) != "keep" {
		t.Errorf("written through the link: %q", got)
	}
}
