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

// mainMovesOn has main, in the run's remote, take a commit that clashes with
// the run's login.go. It returns main's new tip.
func mainMovesOn(t *testing.T, r *Run, bare string) string {
	t.Helper()
	clone := filepath.Join(t.TempDir(), "c")
	execruntest.Git(t, t.TempDir(), "clone", "-q", bare, clone)
	execruntest.Git(t, clone, "checkout", "-q", "-B", "main", r.Base)
	if err := os.WriteFile(filepath.Join(clone, "login.go"), []byte("package login\n\nconst Main = 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	execruntest.Git(t, clone, "add", "-A")
	execruntest.Git(t, clone, "commit", "-q", "-m", "Main's login")
	execruntest.Git(t, clone, "push", "-q", "-f", "origin", "main")
	execruntest.Git(t, bare, "symbolic-ref", "HEAD", "refs/heads/main")
	return execruntest.Git(t, clone, "rev-parse", "HEAD")
}

// toBaseMerge is a watched run whose pull request conflicts with main, at the
// fix task that resolves it.
func toBaseMerge(t *testing.T) (*session, *Run, string, string) {
	t.Helper()
	s, r, bare := toWatch(t)
	tip := mainMovesOn(t, r, bare)
	s.forge.info.Conflicting, s.forge.info.Base = true, "main"
	out, r, err := s.call(true)
	if !errors.Is(err, ErrHandedOff) || r.Stage != StageFix || r.MergeTip != tip || r.ReviewBase == "" {
		t.Fatalf("stage %q tip %q review base %q err %v\n%s", r.Stage, r.MergeTip, r.ReviewBase, err, out)
	}
	if _, err := git(context.Background(), r.Worktree, "rev-parse", "--verify", "MERGE_HEAD"); err != nil {
		t.Fatalf("no merge in progress: %v", err)
	}
	if page := s.read(commentsFile); !strings.Contains(page, "conflicts with main") || !strings.Contains(page, "login.go") || !strings.Contains(page, "Do not commit") {
		t.Errorf("the fix task does not name the conflict:\n%s", page)
	}
	return s, r, bare, tip
}

// commitMerge is the agent making the one merge commit and writing the pull
// request's description.
func commitMerge(t *testing.T, s *session, r *Run) {
	t.Helper()
	execruntest.Git(t, r.Worktree, "add", "-A", "--", ".", ":(exclude).prereview")
	execruntest.Git(t, r.Worktree, "commit", "-q", "--no-edit")
	s.write(prFile, "# Retry the login once\n\nIt retries.\n")
}

// toMergeCommitted is a base merge resolved, reviewed and committed, at the
// commit task's next step.
func toMergeCommitted(t *testing.T) (*session, *Run, string, string) {
	t.Helper()
	s, r, bare, tip := toBaseMerge(t)
	work(t, r, "login.go", "package login\n\nconst Main = 1\n")
	if _, r, _ = s.call(true); r.Stage != StageCodeReview {
		t.Fatalf("stage %q", r.Stage)
	}
	s.approve()
	if _, r, _ = s.call(true); r.Stage != StageCommit {
		t.Fatalf("stage %q", r.Stage)
	}
	commitMerge(t, s, r)
	return s, r, bare, tip
}

// A conflict starts the merge whatever the run has seen, and the merge review
// waits until it is gone.
func TestWatch_ConflictStartsABaseMerge(t *testing.T) {
	s, r, _ := toWatch(t)
	s.forge.info.Conflicting = true // with no base branch named
	// A run from before base merges marked the conflict as seen.
	r.Seen = append(r.Seen, "conflict@"+r.Pushed)
	if err := s.store.Save(r); err != nil {
		t.Fatal(err)
	}
	// No base to fetch: the run pauses, and never offers the merge.
	s.quiet = 50 * time.Millisecond
	if _, r, _ = s.call(true); r.Stage != StagePaused || !strings.Contains(r.PausedReason, "conflicts with its base branch") {
		t.Fatalf("stage %q reason %q", r.Stage, r.PausedReason)
	}
	r.Stage, s.forge.info.Conflicting = StageWatch, false
	if err := s.store.Save(r); err != nil {
		t.Fatal(err)
	}
	if _, r, _ = s.call(true); r.Stage != StageMerge {
		t.Errorf("stage %q once resolved", r.Stage)
	}
}

// The code review shows only what the agent resolved; the commit task makes
// one merge commit; the push is plain, and the run's base moves to main.
func TestBaseMerge_ReviewShowsOnlyTheResolution(t *testing.T) {
	s, r, bare, tip := toBaseMerge(t)
	work(t, r, "login.go", "package login\n\nconst Main = 1\n")
	out, r, err := s.call(true)
	if !errors.Is(err, ErrHandedOff) || r.Stage != StageCodeReview {
		t.Fatalf("stage %q err %v\n%s", r.Stage, err, out)
	}
	if base := s.reviews.bases[len(s.reviews.bases)-1]; base != r.ReviewBase {
		t.Errorf("the code review diffs against %q, not the automatic merge %q", base, r.ReviewBase)
	}
	files, err := changedFiles(context.Background(), r)
	if err != nil || strings.Join(files, ",") != "login.go" {
		t.Errorf("the review lists %v (err %v), not only the resolved file", files, err)
	}

	s.approve()
	out, r, err = s.call(true)
	if !errors.Is(err, ErrHandedOff) || r.Stage != StageCommit || !strings.Contains(out, "merge commit") {
		t.Fatalf("stage %q err %v\n%s", r.Stage, err, out)
	}
	commitMerge(t, s, r)
	merge := execruntest.Git(t, r.Worktree, "rev-parse", "HEAD")
	out, r, err = s.ship()
	if !errors.Is(err, ErrHandedOff) || r.Stage != StageWatch || r.Pushed != merge {
		t.Fatalf("stage %q pushed %q err %v\n%s", r.Stage, r.Pushed, err, out)
	}
	if remoteHead(t, bare, r) != merge || r.Base != tip || r.MergeTip != "" || r.ReviewBase != "" {
		t.Errorf("remote %s base %q tip %q review base %q", remoteHead(t, bare, r), r.Base, r.MergeTip, r.ReviewBase)
	}
}

// Anything but the one merge commit of the last push and the fetched base is
// refused, with how to start again.
func TestBaseMerge_OtherCommitsRefused(t *testing.T) {
	s, r, _, _ := toMergeCommitted(t)
	execruntest.Git(t, r.Worktree, "commit", "-q", "--allow-empty", "-m", "Another")
	out, r, _ := s.call(true)
	if r.Stage != StageCommit || !strings.Contains(out, "one merge commit with no other") {
		t.Errorf("stage %q\n%s", r.Stage, out)
	}
}

// The release check compares the squash on main with Base..Pushed: after a
// base merge, that is the run's change alone.
func TestRelease_AfterABaseMerge(t *testing.T) {
	s, r, bare, tip := toMergeCommitted(t)
	if _, r, _ = s.ship(); r.Stage != StageWatch || r.Base != tip {
		t.Fatalf("stage %q base %q", r.Stage, r.Base)
	}
	// The host squashes the pull request onto main.
	clone := filepath.Join(t.TempDir(), "c")
	execruntest.Git(t, t.TempDir(), "clone", "-q", "-b", "main", bare, clone)
	execruntest.Git(t, clone, "fetch", "-q", "origin", r.Branch)
	execruntest.Git(t, clone, "merge", "-q", "--squash", "FETCH_HEAD")
	execruntest.Git(t, clone, "commit", "-q", "-m", "Retry the login once (#1)")
	execruntest.Git(t, clone, "push", "-q", "origin", "main")
	if err := releaseClone(context.Background(), r, bare, filepath.Join(t.TempDir(), "rel")); err != nil {
		t.Errorf("the release refuses the squash of a branch that merged main: %v", err)
	}
}

// The worktree's configuration is the agent's to write. A merge driver there
// does not change the automatic merge the reviewer's diff starts from, and a
// url rewrite does not change where the base is fetched from.
func TestBaseMerge_AgentConfigIgnored(t *testing.T) {
	s, r, bare := toWatch(t)
	mainMovesOn(t, r, bare)
	attrs := execruntest.Git(t, r.Worktree, "rev-parse", "--path-format=absolute", "--git-path", "info/attributes")
	if err := os.MkdirAll(filepath.Dir(attrs), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(attrs, []byte("login.go merge=keep\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	execruntest.Git(t, r.Worktree, "config", "merge.keep.driver", "true")
	s.forge.info.Conflicting, s.forge.info.Base = true, "main"
	out, r, err := s.call(true)
	if !errors.Is(err, ErrHandedOff) || r.Stage != StageFix {
		t.Fatalf("stage %q err %v\n%s", r.Stage, err, out)
	}
	if auto := execruntest.Git(t, r.Worktree, "show", r.ReviewBase+":login.go"); !strings.Contains(auto, "<<<<<<<") {
		t.Errorf("the automatic merge took the agent's merge driver:\n%s", auto)
	}

	s, r, bare = toWatch(t)
	mainMovesOn(t, r, bare)
	execruntest.Git(t, r.Worktree, "config", "url."+t.TempDir()+".insteadOf", bare)
	s.forge.info.Conflicting, s.forge.info.Base = true, "main"
	out, r, err = s.call(true)
	var stop *StopError
	if r.MergeTip != "" || !errors.As(err, &stop) || !strings.Contains(stop.Reason, "rewrite the address") {
		t.Errorf("fetched through the agent's url rewrite: tip %q err %v\n%s", r.MergeTip, err, out)
	}
}
