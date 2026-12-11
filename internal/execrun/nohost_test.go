package execrun

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/livetemplate/prereview/internal/execrun/execruntest"
)

// toNoHostWatch is a run whose remote no host serves: its branch is pushed,
// and the run watches it with git.
func toNoHostWatch(t *testing.T) (*session, *Run, string) {
	t.Helper()
	s, r, bare := toPR(t)
	s.forge.notHost = true
	r.NoWatch = false
	if err := s.store.Save(r); err != nil {
		t.Fatal(err)
	}
	commit(t, r, "Retry the login once")
	s.write(prFile, "# Retry the login once\n\nIt retries.\n")
	out, r, err := s.ship()
	if !errors.Is(err, ErrHandedOff) || r.Stage != StageWatch || r.SendWay != sendPush || r.PR != "" || len(s.forge.prs) != 0 || !strings.Contains(out, "watched with git") {
		t.Fatalf("stage %q way %q pr %q err %v\n%s", r.Stage, r.SendWay, r.PR, err, out)
	}
	return s, r, bare
}

// landOnBase has someone put the run's change on its base branch, in the
// remote, by how: "ff", "merge" or "squash".
func landOnBase(t *testing.T, r *Run, bare, how string) {
	t.Helper()
	clone := cloneAtBase(t, r, bare)
	switch how {
	case "ff":
		execruntest.Git(t, clone, "merge", "-q", "--ff-only", "origin/"+r.Branch)
	case "merge":
		if err := os.WriteFile(filepath.Join(clone, "other.txt"), []byte("other\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		execruntest.Git(t, clone, "add", "-A")
		execruntest.Git(t, clone, "commit", "-q", "-m", "Something else")
		execruntest.Git(t, clone, "merge", "-q", "--no-ff", "-m", "Merge the login", "origin/"+r.Branch)
	case "squash":
		execruntest.Git(t, clone, "merge", "-q", "--squash", "origin/"+r.Branch)
		execruntest.Git(t, clone, "commit", "-q", "-m", "Retry the login once (#7)")
	}
	execruntest.Git(t, clone, "push", "-q", "-f", "origin", r.BaseBranch)
}

// A fast-forward, a merge and a squash of the change each end the run, and
// the worktree and both branches are removed.
func TestNoHost_LandsOnBase(t *testing.T) {
	for _, how := range []string{"ff", "merge", "squash"} {
		t.Run(how, func(t *testing.T) {
			s, r, bare := toNoHostWatch(t)
			landOnBase(t, r, bare, how)
			out, r, err := s.call(true)
			if err != nil || r.Stage != StageDone || !r.Merged || !strings.Contains(out, "is on "+r.BaseBranch) || !strings.Contains(out, "CLEAN") {
				t.Fatalf("stage %q merged %v err %v\n%s", r.Stage, r.Merged, err, out)
			}
			if _, err := os.Stat(r.Worktree); !os.IsNotExist(err) {
				t.Errorf("the worktree stays: %v", err)
			}
			if execruntest.Git(t, bare, "branch", "--list", r.Branch) != "" {
				t.Error("the run's branch stays on the remote")
			}
		})
	}
}

// A branch deleted from the remote with its change not on the base ends the
// run, and keeps the worktree.
func TestNoHost_BranchDeleted(t *testing.T) {
	s, r, bare := toNoHostWatch(t)
	execruntest.Git(t, bare, "branch", "-D", r.Branch)
	out, r, err := s.call(true)
	if err != nil || r.Stage != StageDone || r.Merged || !strings.Contains(out, "was deleted from") {
		t.Fatalf("stage %q merged %v err %v\n%s", r.Stage, r.Merged, err, out)
	}
	if _, err := os.Stat(r.Worktree); err != nil {
		t.Errorf("the worktree is gone: %v", err)
	}
}

// A base that moved on and clashes starts a base merge, as with a host.
func TestNoHost_BaseConflict(t *testing.T) {
	s, r, bare := toNoHostWatch(t)
	tip := mainMovesOn(t, r, bare)
	out, r, err := s.call(true)
	if !errors.Is(err, ErrHandedOff) || r.Stage != StageFix || r.MergeTip != tip {
		t.Fatalf("stage %q tip %q err %v\n%s", r.Stage, r.MergeTip, err, out)
	}
}

// With nothing new, the run waits and offers no merge: with no host, someone
// else merges.
func TestNoHost_NoMergeOffered(t *testing.T) {
	s, _, _ := toNoHostWatch(t)
	s.quiet = 30 * time.Millisecond
	if out, r, _ := s.call(true); r.Stage != StagePaused || !strings.Contains(r.PausedReason, "Nothing has happened") {
		t.Errorf("stage %q reason %q\n%s", r.Stage, r.PausedReason, out)
	}
}
