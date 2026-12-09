package execrun

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// A check that rewrites a file with the same content does not make the stack's
// run look old: the gate compares the work's tree, not file times.
func TestStack_TreeNotTimes(t *testing.T) {
	s, r := toBuild(t, buildGoal)
	r.Stack = "echo up"
	if err := s.store.Save(r); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	work(t, r, "done.txt", "x")
	if err := RunStack(ctx, s.store, r.ID, io.Discard, time.Minute); err != nil {
		t.Fatal(err)
	}
	d := Deps{Store: s.store}
	// Rewritten as a formatter or a code generator would: same bytes, newer time.
	work(t, r, "done.txt", "x")
	later := time.Now().Add(time.Hour)
	if err := os.Chtimes(filepath.Join(r.Worktree, "done.txt"), later, later); err != nil {
		t.Fatal(err)
	}
	if p := d.stackProblem(ctx, r); p != "" {
		t.Fatalf("an unchanged tree sent the work back: %s", p)
	}
	// A real change still needs the stack again.
	work(t, r, "done.txt", "y")
	if d.stackProblem(ctx, r) == "" {
		t.Fatal("a changed tree passed")
	}
}

// A worktree kept only for files git ignores is said to be that, with them named.
func TestCleanup_NamesIgnoredFiles(t *testing.T) {
	got := onlyIgnored("!! node_modules/\n!! dist/app.js\n!! dist/app.css\n")
	if !slices.Equal(got, []string{"node_modules/", "dist/"}) {
		t.Errorf("ignored = %q", got)
	}
	if onlyIgnored("!! dist/\n?? notes.txt\n") != nil {
		t.Error("a new file counted as ignored")
	}
	if got := onlyIgnored("!! a\n!! b\n!! c\n!! d\n!! e\n"); len(got) != 5 || got[4] != "…" {
		t.Errorf("long list = %q", got)
	}
}

// Q5: after Change the goal at a pause, a run with an approved plan goes back
// to its work. The plan is not reviewed again.
func TestGoalChange_AtPauseReturnsToTheStage(t *testing.T) {
	s := toApproval(t)
	r := s.toBuildFromApproval()
	if err := s.store.RequestPause(s.id, "the goal names the wrong file"); err != nil {
		t.Fatal(err)
	}
	if _, r, _ = s.call(true); r.Stage != StagePaused {
		t.Fatalf("stage %q", r.Stage)
	}
	s.reviews.state, s.reviews.picked = ReviewEndedUnapproved, []string{changeGoal}
	if _, r, _ = s.call(true); r.Stage != StageGoalChange {
		t.Fatalf("stage %q", r.Stage)
	}
	s.write(changeFile, strings.Replace(s.read(changeFile), "`test -f done.txt`", "`test -f other.txt`", 1))
	s.approvePage(changeFile)
	s.call(true) // the page's summary is brought up to date and shown again
	s.approvePage(changeFile)
	out, r, err := s.call(true)
	if !errors.Is(err, ErrHandedOff) || r.Stage != StageBuild || strings.Contains(out, "plan-draft") || strings.Contains(out, "plan-review") {
		t.Fatalf("after the change: stage %q err %v\n%s", r.Stage, err, out)
	}
}
