package execrun

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/livetemplate/prereview/internal/execrun/execruntest"
)

// A release runs only in a checkout that is clean, on its default branch, and
// fast-forwards to the merged commit; anything else is refused.
func TestRelease_GuardedCheckout(t *testing.T) {
	ctx := context.Background()
	setup := func(t *testing.T) string {
		repo := execruntest.GitRepo(t)
		bare := filepath.Join(t.TempDir(), "o.git")
		execruntest.Git(t, t.TempDir(), "init", "-q", "--bare", bare)
		execruntest.Git(t, repo, "remote", "add", "origin", bare)
		execruntest.Git(t, repo, "push", "-q", "origin", "main")
		return repo
	}
	repo := setup(t)
	if b, err := releaseGuard(ctx, repo); err != nil || b != "main" {
		t.Fatalf("a clean checkout on main: %q %v", b, err)
	}
	if err := os.WriteFile(filepath.Join(repo, "wip.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := releaseGuard(ctx, repo); err == nil || !strings.Contains(err.Error(), "changes that are in no commit") {
		t.Errorf("a change in it: %v", err)
	}
	repo = setup(t)
	execruntest.Git(t, repo, "checkout", "-q", "-b", "feature")
	if _, err := releaseGuard(ctx, repo); err == nil || !strings.Contains(err.Error(), "not its default branch") {
		t.Errorf("another branch: %v", err)
	}
	repo = setup(t)
	execruntest.Git(t, repo, "checkout", "-q", "--detach")
	if _, err := releaseGuard(ctx, repo); err == nil || !strings.Contains(err.Error(), "not on a branch") {
		t.Errorf("detached: %v", err)
	}
}

// toMergeWithRelease is a two-repository run at its first merge review, with
// client's release kept: a command that leaves a mark in the checkout.
func toMergeWithRelease(t *testing.T) (*session, *Run, string) {
	t.Helper()
	s, r, _ := toTwoCodeReviews(t)
	r.NoWatch = false
	if err := s.store.Save(r); err != nil {
		t.Fatal(err)
	}
	s.approve()
	s.call(true)
	s.approve()
	_, r, _ = s.call(true)
	for _, st := range r.Repos() {
		commit(t, &Run{RepoState: *st}, "x")
		s.write("pr-"+st.Name+".md", "T "+st.Name+"\n")
		execruntest.Git(t, st.Repo, "push", "-q", "origin", "main")
	}
	s.call(true)
	s.approve()
	_, r, _ = s.call(true)
	infos := map[string]PRInfo{}
	for _, st := range r.Repos() {
		infos[st.Worktree] = PRInfo{State: "OPEN", Head: st.Pushed}
	}
	s.forge.byDir = infos
	mark := filepath.Join(t.TempDir(), "released")
	s.lib = t.TempDir()
	client := r.Repos()[0]
	if err := saveLibJSON(s.lib, repoSettingsFile, map[string]RepoSettings{repoKey(context.Background(), client.Repo): {Release: "pwd > " + mark}}); err != nil {
		t.Fatal(err)
	}
	// The test gave the repositories their remotes after the worktrees were
	// made; take the settings as they now are, as a run would have at start.
	for _, st := range r.Repos() {
		st.SettingsAt = repoSettingsHash(context.Background(), st.Repo)
	}
	if err := s.store.Save(r); err != nil {
		t.Fatal(err)
	}
	if _, r, _ = s.call(true); r.Stage != StageMerge {
		t.Fatalf("stage %q", r.Stage)
	}
	return s, r, mark
}

// The merge review asks Release it, with the command; nothing runs before the
// approval. Release it runs it in the checkout and reruns the next pull
// request's failed checks; Not now runs nothing.
func TestRelease_OnlyAfterApproval(t *testing.T) {
	s, r, mark := toMergeWithRelease(t)
	var asked bool
	for _, q := range s.reviews.asked {
		if strings.HasPrefix(q.ID, releaseQ+"now-") && strings.Contains(q.Steps[0].Prompt, "pwd > "+mark) && strings.Contains(q.Steps[0].Prompt, r.Repos()[0].Repo) {
			asked = true
		}
	}
	if !asked {
		t.Fatalf("the merge review does not ask to release, with the command: %+v", s.reviews.asked)
	}
	if _, err := os.Stat(mark); err == nil {
		t.Fatal("released before the approval")
	}
	s.reviews.steps = map[string][]string{"now": {releaseIt}}
	s.approvePage(mergeFile)
	out, r, err := s.call(true)
	if err != nil && !errors.Is(err, ErrHandedOff) {
		t.Fatalf("err %v\n%s", err, out)
	}
	got, _ := os.ReadFile(mark)
	if strings.TrimSpace(string(got)) != r.Repos()[0].Repo {
		t.Errorf("the release ran in %q, want the checkout %s\n%s", got, r.Repos()[0].Repo, out)
	}
	if len(s.forge.reruns) != 1 || s.forge.reruns[0] != r.Repos()[1].PR {
		t.Errorf("reruns = %q", s.forge.reruns)
	}
}

func TestRelease_NotNowRunsNothing(t *testing.T) {
	s, _, mark := toMergeWithRelease(t)
	s.reviews.steps = map[string][]string{"now": {releaseNotNow}}
	s.approvePage(mergeFile)
	s.call(true)
	if _, err := os.Stat(mark); err == nil || len(s.forge.reruns) != 0 {
		t.Fatalf("Not now released: %v reruns %q", err, s.forge.reruns)
	}
}

// A checkout that is not clean stops the run with the reason, and nothing runs.
func TestRelease_DirtyCheckoutStops(t *testing.T) {
	s, r, mark := toMergeWithRelease(t)
	if err := os.WriteFile(filepath.Join(r.Repos()[0].Repo, "wip.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	s.reviews.steps = map[string][]string{"now": {releaseIt}}
	s.approvePage(mergeFile)
	var stop *StopError
	if _, _, err := s.call(true); !errors.As(err, &stop) || !strings.Contains(stop.Reason, "did not run") {
		t.Fatalf("err %v", err)
	}
	if _, err := os.Stat(mark); err == nil || len(s.forge.reruns) != 0 {
		t.Fatal("released from a checkout with changes")
	}
}

// A published check that never succeeds stops the run, saying so; one that
// does lets the reruns go.
func TestRelease_WaitsUntilPublished(t *testing.T) {
	defer func(p, w time.Duration) { releasePoll, releaseWait = p, w }(releasePoll, releaseWait)
	releasePoll, releaseWait = 10*time.Millisecond, 50*time.Millisecond
	s, r, _ := toMergeWithRelease(t)
	client := r.Repos()[0]
	if err := saveLibJSON(s.lib, repoSettingsFile, map[string]RepoSettings{repoKey(context.Background(), client.Repo): {Release: "true", Published: "false"}}); err != nil {
		t.Fatal(err)
	}
	s.reviews.steps = map[string][]string{"now": {releaseIt}}
	s.approvePage(mergeFile)
	var stop *StopError
	if _, _, err := s.call(true); !errors.As(err, &stop) || !strings.Contains(stop.Reason, "did not succeed within") || len(s.forge.reruns) != 0 {
		t.Fatalf("err %v reruns %q", err, s.forge.reruns)
	}
}

// The goal and plan page asks how to release only the repositories merged
// before another.
func TestRelease_AskedForEarlierRepositories(t *testing.T) {
	s, _ := toMultiApproval(t, twoRepoPlan, "## Done when\n- `true` exits 0.\n\n## Must stay true\n- It works.\n")
	r, _ := s.store.Load(s.id)
	qs, keys := (Deps{Library: t.TempDir()}).releaseQuestions(context.Background(), r, twoRepoPlan)
	if len(qs) != 1 || qs[0].Steps[0].Header != "Release · client" || keys[qs[0].ID] == "" {
		t.Errorf("asked %+v", qs)
	}
}

// A hook planted during the run, in the settings the checkout shares with the
// worktree, stops the release before anything runs.
func TestRelease_ChangedHooksStop(t *testing.T) {
	s, r, mark := toMergeWithRelease(t)
	common := execruntest.Git(t, r.Repos()[0].Repo, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err := os.WriteFile(filepath.Join(common, "hooks", "pre-push"), []byte("#!/bin/sh\ntouch /tmp/planted\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	s.reviews.steps = map[string][]string{"now": {releaseIt}}
	s.approvePage(mergeFile)
	var stop *StopError
	if _, _, err := s.call(true); !errors.As(err, &stop) || !strings.Contains(stop.Reason, "git settings or hooks changed") {
		t.Fatalf("err %v", err)
	}
	if _, err := os.Stat(mark); err == nil {
		t.Fatal("released with a planted hook")
	}
}
