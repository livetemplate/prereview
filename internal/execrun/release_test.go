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

// toMergeWithRelease is a two-repository run at its first merge review, with
// client's release kept: a command that leaves a mark in the checkout.
func toMergeWithRelease(t *testing.T) (*session, *Run, string) {
	s, r, mark, _ := toMergeWithReleaseRemotes(t)
	return s, r, mark
}

// squashOnRemote merges branch into bare's main as one commit, as the forge
// does on a squash merge.
func squashOnRemote(t *testing.T, bare, branch string) {
	t.Helper()
	tmp := filepath.Join(t.TempDir(), "c")
	execruntest.Git(t, filepath.Dir(tmp), "clone", "-q", bare, tmp)
	execruntest.Git(t, tmp, "config", "user.name", "t")
	execruntest.Git(t, tmp, "config", "user.email", "t@example.com")
	execruntest.Git(t, tmp, "merge", "-q", "--squash", "origin/"+branch)
	execruntest.Git(t, tmp, "commit", "-qm", "squashed")
	execruntest.Git(t, tmp, "push", "-q", "origin", "HEAD:main")
}

func toMergeWithReleaseRemotes(t *testing.T) (*session, *Run, string, []string) {
	return toMergeWithKept(t, func(mark string) RepoSettings { return RepoSettings{Release: "pwd > " + mark} })
}

// toMergeWithKept is toMergeWithReleaseRemotes with client's kept settings
// made by kept, from the mark's path.
func toMergeWithKept(t *testing.T, kept func(mark string) RepoSettings) (*session, *Run, string, []string) {
	t.Helper()
	s, r, remotes := toTwoCodeReviews(t)
	r.NoWatch = false
	if err := s.store.Save(r); err != nil {
		t.Fatal(err)
	}
	s.approve()
	_, r, _ = s.call(true)
	for _, st := range r.Repos() {
		commit(t, &Run{RepoState: *st}, "x")
		s.write("pr-"+st.Name+".md", "T "+st.Name+"\n")
		execruntest.Git(t, st.Repo, "push", "-q", "origin", "main")
	}
	for _, bare := range remotes {
		execruntest.Git(t, bare, "symbolic-ref", "HEAD", "refs/heads/main")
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
	if err := saveLibJSON(s.lib, repoSettingsFile, map[string]RepoSettings{repoKey(context.Background(), client.Repo): kept(mark)}); err != nil {
		t.Fatal(err)
	}
	if _, r, _ = s.call(true); r.Stage != StageMerge {
		t.Fatalf("stage %q", r.Stage)
	}
	return s, r, mark, remotes
}

// The merge review asks Release it, with the command; nothing runs before the
// approval. Release it runs it in the checkout and reruns the next pull
// request's failed checks; Not now runs nothing.
func TestRelease_OnlyAfterApproval(t *testing.T) {
	s, r, mark, remotes := toMergeWithReleaseRemotes(t)
	client := r.Repos()[0]
	before := execruntest.Git(t, client.Repo, "rev-parse", "HEAD")
	if err := os.WriteFile(filepath.Join(client.Repo, "wip.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	var asked bool
	for _, q := range s.reviews.asked {
		if strings.HasPrefix(q.ID, releaseQ+"now-") && strings.Contains(q.Steps[0].Prompt, "pwd > "+mark) && strings.Contains(q.Steps[0].Prompt, client.SendRemote) {
			asked = true
		}
	}
	if !asked {
		for _, q := range s.reviews.asked {
			if strings.HasPrefix(q.ID, releaseQ) {
				t.Logf("asked: %s", q.Steps[0].Prompt)
			}
		}
		t.Fatalf("the merge review does not ask to release, with the command and the remote %q", client.SendRemote)
	}
	if _, err := os.Stat(mark); err == nil {
		t.Fatal("released before the approval")
	}
	squashOnRemote(t, remotes[0], r.Branch)
	s.reviews.steps = map[string][]string{"now": {releaseIt}}
	s.approvePage("merge-client.md")
	out, r, err := s.call(true)
	if err != nil && !errors.Is(err, ErrHandedOff) {
		t.Fatalf("err %v\n%s", err, out)
	}
	got, _ := os.ReadFile(mark)
	if dir := strings.TrimSpace(string(got)); !strings.HasSuffix(dir, "release-client-clone") {
		t.Errorf("the release ran in %q, want a fresh clone\n%s", got, out)
	}
	if _, err := os.Stat(filepath.Join(client.Repo, "wip.txt")); err != nil || execruntest.Git(t, client.Repo, "rev-parse", "HEAD") != before {
		t.Error("the release touched the reviewer's checkout")
	}
	if len(s.forge.reruns) != 1 || s.forge.reruns[0] != r.Repos()[1].Pushed {
		t.Errorf("reruns = %q", s.forge.reruns)
	}
}

func TestRelease_NotNowRunsNothing(t *testing.T) {
	s, _, mark := toMergeWithRelease(t)
	s.reviews.steps = map[string][]string{"now": {releaseNotNow}}
	s.approvePage("merge-client.md")
	s.call(true)
	if _, err := os.Stat(mark); err == nil || len(s.forge.reruns) != 0 {
		t.Fatalf("Not now released: %v reruns %q", err, s.forge.reruns)
	}
}

// A default branch without the approved change stops the run, and nothing runs.
func TestRelease_ChangeNotOnMainStops(t *testing.T) {
	s, _, mark := toMergeWithRelease(t)
	s.reviews.steps = map[string][]string{"now": {releaseIt}}
	s.approvePage("merge-client.md")
	var stop *StopError
	if _, _, err := s.call(true); !errors.As(err, &stop) || !strings.Contains(stop.Reason, "is not the approved change") {
		t.Fatalf("err %v", err)
	}
	if _, err := os.Stat(mark); err == nil || len(s.forge.reruns) != 0 {
		t.Fatal("released without the change on main")
	}
}

// A published check that never succeeds stops the run, saying so; one that
// does lets the reruns go.
func TestRelease_WaitsUntilPublished(t *testing.T) {
	defer func(p, w time.Duration) { releasePoll, releaseWait = p, w }(releasePoll, releaseWait)
	releasePoll, releaseWait = 10*time.Millisecond, 50*time.Millisecond
	s, r, _, remotes := toMergeWithKept(t, func(string) RepoSettings { return RepoSettings{Release: "true", Published: "false"} })
	squashOnRemote(t, remotes[0], r.Branch)
	s.reviews.steps = map[string][]string{"now": {releaseIt}}
	s.approvePage("merge-client.md")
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

// The release that runs is the one the merge review showed: a kept command
// changed while the review is open is not run, and a repository whose address
// moved since is not released.
func TestRelease_RunsWhatTheReviewShowed(t *testing.T) {
	s, r, mark, remotes := toMergeWithReleaseRemotes(t)
	client := r.Repos()[0]
	other := filepath.Join(t.TempDir(), "other")
	if err := saveLibJSON(s.lib, repoSettingsFile, map[string]RepoSettings{repoKey(context.Background(), client.Repo): {Release: "touch " + other}}); err != nil {
		t.Fatal(err)
	}
	squashOnRemote(t, remotes[0], r.Branch)
	s.reviews.steps = map[string][]string{"now": {releaseIt}}
	s.approvePage("merge-client.md")
	s.call(true)
	if _, err := os.Stat(mark); err != nil {
		t.Errorf("the command the review showed did not run: %v", err)
	}
	if _, err := os.Stat(other); err == nil {
		t.Error("a command the review did not show ran")
	}
}

func TestRelease_AddressMovedStops(t *testing.T) {
	s, r, mark, remotes := toMergeWithReleaseRemotes(t)
	client := r.Repos()[0]
	squashOnRemote(t, remotes[0], r.Branch)
	execruntest.Git(t, client.Repo, "remote", "set-url", "origin", remotes[1])
	s.reviews.steps = map[string][]string{"now": {releaseIt}}
	s.approvePage("merge-client.md")
	var stop *StopError
	if _, _, err := s.call(true); !errors.As(err, &stop) || !strings.Contains(stop.Reason, "address changed") {
		t.Fatalf("err %v", err)
	}
	if _, err := os.Stat(mark); err == nil {
		t.Error("released after the address moved")
	}
}
