package execrun

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/livetemplate/prereview/internal/execrun/execruntest"
	"github.com/livetemplate/prereview/internal/flock"
)

// fakeActions walks every stage in order and counts how often each one ran.
// crashIn makes that stage's action fail part-way, once, as a crash would.
type fakeActions struct {
	calls   map[Stage]int
	crashIn Stage
}

var errCrash = errors.New("crash")

func (f *fakeActions) actions() map[Stage]Action {
	acts := map[Stage]Action{}
	for i, st := range Stages[:len(Stages)-1] {
		next := Stages[i+1]
		acts[st] = func(_ context.Context, r *Run) (Stage, error) {
			f.calls[st]++
			if st == f.crashIn {
				f.crashIn = ""
				return "", errCrash
			}
			if st == StageBuild {
				r.GoalRuns++ // a field an action changes, saved with the next stage
			}
			return next, nil
		}
	}
	return acts
}

func newStore(t *testing.T) Store {
	t.Helper()
	return Store{Root: filepath.Join(t.TempDir(), "runs")}
}

// outcome is what two runs of the same work must agree on: everything but the
// id and the timestamps.
func outcome(r *Run) Run {
	c := *r
	c.ID, c.CreatedAt, c.UpdatedAt = "", time.Time{}, time.Time{}
	return c
}

// TestRun_ResumeAfterEachTransition: kill the driver after every transition
// and resume with a fresh one. The run ends in the same state as a run that
// was never interrupted, and no action runs twice.
func TestRun_ResumeAfterEachTransition(t *testing.T) {
	ctx := context.Background()

	whole := newStore(t)
	want, err := whole.Create("/repo", "fix it", Options{})
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeActions{calls: map[Stage]int{}}
	want, err = Machine{Store: whole, Actions: f.actions()}.Drive(ctx, want.ID)
	if err != nil || want.Stage != StageDone {
		t.Fatalf("uninterrupted run: stage %q, err %v", want.Stage, err)
	}

	// The kill lands before stage number killAfter and takes effect after it, so
	// the last stage it can interrupt is the one before the final action.
	for killAfter := 1; killAfter < len(Stages)-2; killAfter++ {
		s := newStore(t)
		r, err := s.Create("/repo", "fix it", Options{})
		if err != nil {
			t.Fatal(err)
		}
		f := &fakeActions{calls: map[Stage]int{}}
		// The process dies after killAfter transitions: the context it was
		// given is cancelled, as a signal would.
		kctx, kill := context.WithCancel(ctx)
		seen := 0
		m := Machine{Store: s, Actions: f.actions(), OnStage: func(*Run) {
			if seen == killAfter {
				kill()
			}
			seen++
		}}
		// OnStage runs before the action, so cancelling there still lets that
		// one action finish; Drive stops before the next.
		if _, err := m.Drive(kctx, r.ID); !errors.Is(err, context.Canceled) {
			t.Fatalf("kill after %d: want a cancelled drive, got %v", killAfter, err)
		}
		kill()

		got, err := Machine{Store: s, Actions: f.actions()}.Drive(ctx, r.ID)
		if err != nil {
			t.Fatalf("kill after %d: resume: %v", killAfter, err)
		}
		if !reflect.DeepEqual(outcome(got), outcome(want)) {
			t.Errorf("kill after %d: resumed run = %+v, want %+v", killAfter, outcome(got), outcome(want))
		}
		for st, n := range f.calls {
			if n != 1 {
				t.Errorf("kill after %d: stage %s ran %d times, want 1", killAfter, st, n)
			}
		}
	}
}

// TestRun_TransitionWrittenBeforeAction: the stage on disk names the action
// being run, so a crash in the middle of an action resumes at that action.
func TestRun_TransitionWrittenBeforeAction(t *testing.T) {
	ctx := context.Background()
	for _, crashIn := range Stages[:len(Stages)-1] {
		s := newStore(t)
		r, err := s.Create("/repo", "fix it", Options{})
		if err != nil {
			t.Fatal(err)
		}
		f := &fakeActions{calls: map[Stage]int{}, crashIn: crashIn}
		acts := f.actions()
		// While the action runs, the file already says so.
		inner := acts[crashIn]
		acts[crashIn] = func(ctx context.Context, run *Run) (Stage, error) {
			if onDisk, err := s.Load(r.ID); err != nil || onDisk.Stage != crashIn {
				t.Errorf("during %s the file says %q (err %v)", crashIn, onDisk.Stage, err)
			}
			return inner(ctx, run)
		}
		if _, err := (Machine{Store: s, Actions: acts}).Drive(ctx, r.ID); !errors.Is(err, errCrash) {
			t.Fatalf("crash in %s: got %v", crashIn, err)
		}
		if onDisk, _ := s.Load(r.ID); onDisk.Stage != crashIn {
			t.Fatalf("after a crash in %s the file says %q", crashIn, onDisk.Stage)
		}
		got, err := Machine{Store: s, Actions: acts}.Drive(ctx, r.ID)
		if err != nil || got.Stage != StageDone {
			t.Fatalf("resume after a crash in %s: stage %q, err %v", crashIn, got.Stage, err)
		}
		if f.calls[crashIn] != 2 {
			t.Errorf("stage %s ran %d times, want 2 (the crash, then the retry)", crashIn, f.calls[crashIn])
		}
	}
}

// A stage with no action stops the run where it is, for a later version.
func TestRun_StageNotBuiltKeepsTheRun(t *testing.T) {
	s := newStore(t)
	r, _ := s.Create("/repo", "fix it", Options{})
	acts := map[Stage]Action{StageInput: func(context.Context, *Run) (Stage, error) { return StageGoalDraft, nil }}
	got, err := Machine{Store: s, Actions: acts}.Drive(context.Background(), r.ID)
	if !errors.Is(err, ErrNotBuilt) || got.Stage != StageGoalDraft {
		t.Fatalf("stage %q, err %v", got.Stage, err)
	}
	if onDisk, _ := s.Load(r.ID); onDisk.Stage != StageGoalDraft {
		t.Errorf("file says %q", onDisk.Stage)
	}
}

// A pause is a stage like any other: its action is the reviewer's ruling, and
// it names the stage that follows.
func TestRun_PauseIsAStage(t *testing.T) {
	s := newStore(t)
	r, _ := s.Create("/repo", "fix it", Options{})
	paused := false
	acts := (&fakeActions{calls: map[Stage]int{}}).actions()
	build := acts[StageBuild]
	acts[StageBuild] = func(ctx context.Context, run *Run) (Stage, error) {
		if !paused {
			paused = true
			return run.Pause("needs a credential"), nil
		}
		return build(ctx, run)
	}
	// With no ruling available the run waits at the pause, with its reason.
	m := Machine{Store: s, Actions: acts}
	got, err := m.Drive(context.Background(), r.ID)
	if !errors.Is(err, ErrNotBuilt) || got.Stage != StagePaused || got.PausedAt != StageBuild || got.PausedReason != "needs a credential" {
		t.Fatalf("got %+v, err %v", got, err)
	}
	// The reviewer gives instructions: back to the stage that paused.
	acts[StagePaused] = func(_ context.Context, run *Run) (Stage, error) { return run.PausedAt, nil }
	got, err = m.Drive(context.Background(), r.ID)
	if err != nil || got.Stage != StageDone || got.PausedAt != "" || got.PausedReason != "" {
		t.Fatalf("after the ruling: %+v, err %v", got, err)
	}
}

// Two processes cannot work on one run; the second is told, and does not wait.
func TestRun_SecondDriverIsRefused(t *testing.T) {
	s := newStore(t)
	r, _ := s.Create("/repo", "fix it", Options{})
	unlock, err := flock.TryLock(filepath.Join(s.Dir(r.ID), lockFile))
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	if _, err := (Machine{Store: s}).Drive(context.Background(), r.ID); !errors.Is(err, ErrActive) {
		t.Errorf("Drive: %v, want ErrActive", err)
	}
	if _, err := s.Abandon(r.ID); !errors.Is(err, ErrActive) {
		t.Errorf("Abandon: %v, want ErrActive", err)
	}
}

func TestStore_LoadRefusesPathsAndUnknownStages(t *testing.T) {
	s := newStore(t)
	r, _ := s.Create("/repo", "fix it", Options{})
	for _, id := range []string{"", ".", "..", "../" + r.ID, r.ID + "/x", "r-none"} {
		if _, err := s.Load(id); !errors.Is(err, ErrNoRun) {
			t.Errorf("Load(%q): %v, want ErrNoRun", id, err)
		}
	}
	r.Stage = "from-the-future"
	if err := s.Save(r); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Load(r.ID); err == nil || !strings.Contains(err.Error(), "unknown stage") {
		t.Errorf("Load of an unknown stage: %v", err)
	}
	if runs, _ := s.List(); len(runs) != 0 {
		t.Errorf("List kept an unreadable run: %d", len(runs))
	}
}

func TestStore_StateIsPrivate(t *testing.T) {
	s := newStore(t)
	r, _ := s.Create("/repo", "fix it", Options{})
	for path, want := range map[string]os.FileMode{s.Root: 0o700, s.Dir(r.ID): 0o700, filepath.Join(s.Dir(r.ID), stateFile): 0o600} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != want {
			t.Errorf("%s is %o, want %o", path, got, want)
		}
	}
}

// gitRepo is a one-commit repository with an uncommitted edit of the
// reviewer's in it, which must survive untouched.
func gitRepo(t *testing.T) string {
	t.Helper()
	repo := execruntest.GitRepo(t)
	if err := os.WriteFile(filepath.Join(repo, "a.txt"), []byte("one\ntwo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return repo
}

// TestWorktree_LeavesCheckoutUntouched: the run gets a worktree on its own
// branch, and the reviewer's checkout keeps its branch, commit and edits.
func TestWorktree_LeavesCheckoutUntouched(t *testing.T) {
	repo := gitRepo(t)
	head, branch, status := execruntest.Git(t, repo, "rev-parse", "HEAD"), execruntest.Git(t, repo, "rev-parse", "--abbrev-ref", "HEAD"), execruntest.Git(t, repo, "status", "--porcelain")

	r := &Run{ID: "r-0001", RepoState: RepoState{Repo: repo}}
	if err := EnsureWorktree(context.Background(), r); err != nil {
		t.Fatal(err)
	}
	if r.Base != head || r.Branch != "exec/r-0001" || r.Worktree != repo+"-r-0001" {
		t.Errorf("run = %+v", r)
	}
	if got := execruntest.Git(t, r.Worktree, "rev-parse", "--abbrev-ref", "HEAD"); got != r.Branch {
		t.Errorf("worktree is on %q", got)
	}
	// The worktree starts from the commit, without the reviewer's uncommitted edit.
	if data, _ := os.ReadFile(filepath.Join(r.Worktree, "a.txt")); string(data) != "one\n" {
		t.Errorf("worktree a.txt = %q", data)
	}
	if got := execruntest.Git(t, repo, "rev-parse", "HEAD"); got != head {
		t.Errorf("HEAD moved to %s", got)
	}
	if got := execruntest.Git(t, repo, "rev-parse", "--abbrev-ref", "HEAD"); got != branch {
		t.Errorf("checkout switched to %q", got)
	}
	if got := execruntest.Git(t, repo, "status", "--porcelain"); got != status {
		t.Errorf("git status changed:\n%s\nwas:\n%s", got, status)
	}
}

// A crash after git made the worktree but before the run was saved: the retry
// finds the worktree and records it, without failing or making a second one.
func TestWorktree_SafeToRepeat(t *testing.T) {
	repo := gitRepo(t)
	first := &Run{ID: "r-0002", RepoState: RepoState{Repo: repo}}
	if err := EnsureWorktree(context.Background(), first); err != nil {
		t.Fatal(err)
	}
	again := &Run{ID: "r-0002", RepoState: RepoState{Repo: repo}} // the unsaved fields are gone
	if err := EnsureWorktree(context.Background(), again); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(again, first) {
		t.Errorf("retry = %+v, want %+v", again, first)
	}
	if n := strings.Count(execruntest.Git(t, repo, "worktree", "list"), "\n") + 1; n != 2 {
		t.Errorf("%d worktrees, want 2", n)
	}
}

// A folder that is in the way is not taken over.
func TestWorktree_RefusesAForeignFolder(t *testing.T) {
	repo := gitRepo(t)
	if err := os.MkdirAll(repo+"-r-0003", 0o755); err != nil {
		t.Fatal(err)
	}
	err := EnsureWorktree(context.Background(), &Run{ID: "r-0003", RepoState: RepoState{Repo: repo}})
	if err == nil || !strings.Contains(err.Error(), "not this run's worktree") {
		t.Errorf("got %v", err)
	}
}
