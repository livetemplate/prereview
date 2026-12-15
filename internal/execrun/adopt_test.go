package execrun

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/livetemplate/handcar/internal/execrun/execruntest"
)

// approvedPlan writes samplePlan to a file a handcar review approved as it
// is, and returns the file's path.
func approvedPlan(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	plan := filepath.Join(dir, "PLAN-login.md")
	if err := os.WriteFile(plan, []byte(samplePlan), 0o644); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(samplePlan))
	store := filepath.Join(dir, ".handcar", "files", "PLAN-login.md-1234")
	if err := os.MkdirAll(store, 0o755); err != nil {
		t.Fatal(err)
	}
	end, _ := json.Marshal(map[string]any{"event": "end", "seq": 3, "ts": time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC),
		"approved": true, "approved_files": map[string]string{"PLAN-login.md": hex.EncodeToString(sum[:])}})
	if err := os.WriteFile(filepath.Join(store, "events.jsonl"), append(end, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
	return plan
}

// toSeededApproval drives a plan-first run that starts from plan to its goal
// and plan page, and returns the page's text.
func toSeededApproval(t *testing.T, plan string) (*session, string) {
	t.Helper()
	s := newSession(t, "fix the login", Options{Plan: plan})
	r, err := s.store.Load(s.id)
	if err != nil {
		t.Fatal(err)
	}
	r.PlanFirst = true
	if err := s.store.Save(r); err != nil {
		t.Fatal(err)
	}
	out, r, err := s.call(false)
	if !errors.Is(err, ErrHandedOff) || r.Stage != StagePlanDraft || !strings.Contains(out, "A plan is already written") || !strings.Contains(out, plan) {
		t.Fatalf("plan task: stage %q err %v\n%s", r.Stage, err, out)
	}
	seeded, _ := os.ReadFile(plan)
	if got := s.read(planFile); got != string(seeded) {
		t.Fatalf("the run's plan = %q, want the seed %q", got, seeded)
	}
	if _, r, err = s.call(true); !errors.Is(err, ErrHandedOff) || r.Stage != StageGoalDraft {
		t.Fatalf("goal task: stage %q err %v", r.Stage, err)
	}
	s.write(goalFile, buildGoal)
	if _, r, err = s.call(true); !errors.Is(err, ErrHandedOff) || r.Stage != StageGoalReview {
		t.Fatalf("approval page: stage %q err %v", r.Stage, err)
	}
	return s, s.read(approvalFile)
}

// TestExecAdopt_ApprovedPlan: a plan a review approved, unchanged since,
// says so on the goal and plan page.
func TestExecAdopt_ApprovedPlan(t *testing.T) {
	_, page := toSeededApproval(t, approvedPlan(t))
	banner, _, _ := strings.Cut(page, bannerEnd)
	if !strings.Contains(banner, "You approved the plan in a review on 2026-12-14") {
		t.Errorf("the page does not say the plan was approved:\n%s", banner)
	}
	if !strings.Contains(page, "Retry in the refresh call.") {
		t.Errorf("the page lost the seed plan:\n%s", page)
	}
}

// TestExecAdopt_PlanChangedSinceApproval: an edit after the approval means
// the page asks as usual, with no claim of an earlier approval.
func TestExecAdopt_PlanChangedSinceApproval(t *testing.T) {
	plan := approvedPlan(t)
	if err := os.WriteFile(plan, []byte(samplePlan+"\nOne more step.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, page := toSeededApproval(t, plan)
	if strings.Contains(page, "You approved the plan") {
		t.Errorf("an edited plan is shown as approved:\n%s", page)
	}
}

// TestExecAdopt_PassingBuild: adopted work that already meets the goal goes
// from the build straight to the code review.
func TestExecAdopt_PassingBuild(t *testing.T) {
	s := newSession(t, "fix the login", Options{NoPlan: true})
	r, err := s.store.Load(s.id)
	if err != nil {
		t.Fatal(err)
	}
	// The work done by hand, before the run: the file the goal checks for.
	if err := os.WriteFile(filepath.Join(r.Repo, "done.txt"), []byte("done\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r.Adopt = r.Repo
	if err := s.store.Save(r); err != nil {
		t.Fatal(err)
	}
	s.call(false)
	s.write(goalFile, buildGoal)
	s.call(true)
	s.approve()
	if _, r, err = s.call(true); !errors.Is(err, ErrHandedOff) || r.Stage != StageBuild {
		t.Fatalf("build: stage %q err %v", r.Stage, err)
	}
	if _, err := os.Stat(filepath.Join(r.Worktree, "done.txt")); err != nil {
		t.Fatalf("the adopted work is not in the run's worktree: %v", err)
	}
	out, r, err := s.call(true)
	if r.Stage != StageCodeReview {
		t.Fatalf("stage %q err %v, want the code review\n%s", r.Stage, err, out)
	}
}

// TestExecAdopt_Workspace: a run of several repositories takes over the work
// in one of them, in the run's own folder beside the others, and leaves the
// checkout as it was.
func TestExecAdopt_Workspace(t *testing.T) {
	ws := workspaceOf(t, "app", "client")
	app := filepath.Join(ws, "app")
	if err := os.WriteFile(filepath.Join(app, "a.txt"), []byte("one\nby hand\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r := &Run{ID: "r-0a0a", Workspace: ws, Adopt: app}
	if err := takeRepositories(context.Background(), r, "## Repositories\n\n1. app\n2. client\n"); err != nil {
		t.Fatal(err)
	}
	if r.Name != "app" || r.Worktree != filepath.Join(r.Root, "app") || len(r.More) != 1 {
		t.Fatalf("run = %+v", r.RepoState)
	}
	if got, _ := os.ReadFile(filepath.Join(r.Worktree, "a.txt")); string(got) != "one\nby hand\n" {
		t.Errorf("the adopted work is not in the run's folder: %q", got)
	}
	if got, _ := os.ReadFile(filepath.Join(r.More[0].Worktree, "a.txt")); string(got) != "one\n" {
		t.Errorf("client's worktree = %q", got)
	}
	if got, _ := os.ReadFile(filepath.Join(app, "a.txt")); string(got) != "one\nby hand\n" {
		t.Errorf("the checkout changed: %q", got)
	}
}

// TestExecAdopt_WorkspaceNeedsTheAdoptedRepository: a plan that leaves out the
// repository the work was taken from is refused, so that work is not lost.
func TestExecAdopt_WorkspaceNeedsTheAdoptedRepository(t *testing.T) {
	ws := workspaceOf(t, "app", "client")
	r := &Run{ID: "r-0b0b", Workspace: ws, Adopt: filepath.Join(ws, "app")}
	err := takeRepositories(context.Background(), r, "## Repositories\n\n1. client\n")
	if err == nil || !strings.Contains(err.Error(), "app") {
		t.Fatalf("err = %v", err)
	}
}

// adoptedOnRemote is a run that adopted the worktree of a branch "fix-it",
// which is also on the remote with a commit someone else pushed.
func adoptedOnRemote(t *testing.T) (*Run, string, string) {
	t.Helper()
	repo := execruntest.GitRepo(t)
	r := &Run{RepoState: RepoState{Repo: repo}}
	bare := origin(t, r)
	execruntest.Git(t, repo, "push", "-q", "origin", "main")
	// Someone else's work on fix-it, pushed from a clone.
	other := filepath.Join(t.TempDir(), "other")
	execruntest.Git(t, t.TempDir(), "clone", "-q", bare, other)
	execruntest.Git(t, other, "checkout", "-q", "-b", "fix-it")
	if err := os.WriteFile(filepath.Join(other, "theirs.txt"), []byte("theirs\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	execruntest.Git(t, other, "add", ".")
	execruntest.Git(t, other, "-c", "user.name=o", "-c", "user.email=o@example.com", "commit", "-q", "-m", "their work")
	execruntest.Git(t, other, "push", "-q", "origin", "fix-it")
	theirs := execruntest.Git(t, other, "rev-parse", "HEAD")
	// The agent's own worktree on a local fix-it, cut from main.
	wt := filepath.Join(t.TempDir(), "fix")
	execruntest.Git(t, repo, "worktree", "add", "-q", "-b", "fix-it", wt)
	r.Adopt = wt
	if err := adopt(context.Background(), r); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wt, "mine.txt"), []byte("mine\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	commit(t, r, "my work")
	return r, bare, theirs
}

// TestExecAdopt_AdoptedBranchNotForced: the first push of a branch the run
// took over is not forced, so it can't overwrite someone else's commits.
func TestExecAdopt_AdoptedBranchNotForced(t *testing.T) {
	r, bare, theirs := adoptedOnRemote(t)
	if !r.AdoptedBranch {
		t.Fatal("the run does not record that it took over the branch")
	}
	head := execruntest.Git(t, r.Worktree, "rev-parse", "HEAD")
	if _, err := (Deps{}).push(context.Background(), r, head); err == nil {
		t.Fatal("a push that would drop someone else's commit was not refused")
	}
	if got := execruntest.Git(t, bare, "rev-parse", "fix-it"); got != theirs {
		t.Errorf("the remote fix-it moved to %s; their commit %s is lost", got, theirs)
	}
}

// TestExecAdopt_CleanUpKeepsAdopted: after the merge, a branch and worktree
// the run took over stay, since they were there before the run.
func TestExecAdopt_CleanUpKeepsAdopted(t *testing.T) {
	r, _, _ := adoptedOnRemote(t)
	r.Merged, r.PR = true, "https://example.com/pr/1"
	var out strings.Builder
	(Deps{Out: &out}).cleanUp(context.Background(), r)
	if _, err := os.Stat(r.Worktree); err != nil {
		t.Errorf("the adopted worktree is gone: %v", err)
	}
	if !strings.Contains(out.String(), "they were there before the run") {
		t.Errorf("clean-up said %q", out.String())
	}
}

// TestExecAdopt_ApprovalIgnoresPlantedStores: a review log committed to the
// repository, or one in a folder above it, can't claim an approval.
func TestExecAdopt_ApprovalIgnoresPlantedStores(t *testing.T) {
	parent := t.TempDir()
	repo := filepath.Join(parent, "app")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	execruntest.Git(t, repo, "init", "-q", "-b", "main")
	plan := filepath.Join(repo, "PLAN.md")
	if err := os.WriteFile(plan, []byte(samplePlan), 0o644); err != nil {
		t.Fatal(err)
	}
	end := `{"event":"end","seq":1,"ts":"2026-12-14T09:00:00Z","approved":true,"approved_files":{"PLAN.md":"` + hashBytes([]byte(samplePlan)) + `"}}` + "\n"
	plant := func(dir string) {
		store := filepath.Join(dir, ".handcar", "files", "PLAN.md-1")
		if err := os.MkdirAll(store, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(store, "events.jsonl"), []byte(end), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	plant(parent) // above the repository
	if _, ok := planApproval(plan, []byte(samplePlan)); ok {
		t.Error("a store above the repository was trusted")
	}
	plant(repo)
	execruntest.Git(t, repo, "add", "-f", ".handcar")
	execruntest.Git(t, repo, "-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "-m", "plant")
	if _, ok := planApproval(plan, []byte(samplePlan)); ok {
		t.Error("a store committed to the repository was trusted")
	}
	execruntest.Git(t, repo, "rm", "-r", "-q", "--cached", ".handcar")
	if _, ok := planApproval(plan, []byte(samplePlan)); !ok {
		t.Error("the user's own, untracked store was not read")
	}
}

// TestLastReview_ChangedWorkGoesBack: the agent changes the work while the
// last review is open. Its next `exec next` ends that review and takes the
// work back to the code review, with no step by the reviewer.
func TestLastReview_ChangedWorkGoesBack(t *testing.T) {
	s, r, _ := toLastReview(t)
	work(t, r, "fix.txt", "a fix a review asked for\n")
	work(t, r, "a.txt", "one\nedited\n") // a tracked file: its status line starts with a space
	out, got, err := s.call(true)
	if got.Stage != StageCodeReview || !strings.Contains(out, "BACK   The work changed during the last review (a.txt, fix.txt)") {
		t.Fatalf("stage %q err %v\n%s", got.Stage, err, out)
	}
	if len(s.stopped) == 0 || s.stopped[len(s.stopped)-1] != r.ReviewStore {
		t.Errorf("the last review was not ended: stopped %v, want %s", s.stopped, r.ReviewStore)
	}
}
