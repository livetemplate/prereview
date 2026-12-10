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

// The one code review of two repositories shows a copy of each under its
// name, diffed against their bases, and the copy follows the worktrees: a
// change, a new file and a deletion each reach it, read-only.
func TestReviewRepo_FollowsTheWorktrees(t *testing.T) {
	s, r, _ := toTwoCodeReviews(t)
	dir := filepath.Join(s.store.Dir(s.id), reviewDir)
	base := s.reviews.bases[len(s.reviews.bases)-1]
	diff := func() string {
		return execruntest.Git(t, dir, "-c", "core.quotepath=off", "diff", "--name-only", base)
	}
	if got := diff(); got != "app/done.txt\nclient/done.txt" {
		t.Fatalf("the review's changes: %q", got)
	}
	ask := s.reviews.asked[len(s.reviews.asked)-1]
	var steps []string
	for _, st := range ask.Steps {
		steps = append(steps, st.ID)
	}
	if !slices.Equal(steps, []string{"ship-client", "ship-app"}) {
		t.Errorf("the commit question asks %v", steps)
	}
	if st, err := os.Stat(filepath.Join(dir, "client", "done.txt")); err != nil || st.Mode().Perm()&0o222 != 0 {
		t.Errorf("the copy is writable: %v %v", st.Mode(), err)
	}

	client, app := r.Repos()[0], r.Repos()[1]
	work(t, &Run{RepoState: *client}, "done.txt", "changed\n")
	work(t, &Run{RepoState: *app}, "new/more.txt", "more\n")
	if err := os.Remove(filepath.Join(app.Worktree, "done.txt")); err != nil {
		t.Fatal(err)
	}
	if err := SyncReview(context.Background(), s.store, r); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(filepath.Join(dir, "client", "done.txt")); string(data) != "changed\n" {
		t.Errorf("a change did not reach the copy: %q", data)
	}
	if got := diff(); got != "app/new/more.txt\nclient/done.txt" {
		t.Errorf("after the edits: %q", got)
	}
}

// The approval is checked against each worktree, not the copy: work changed
// in one repository after the reviewer approved opens the review again, and a
// commit refused for one repository stops the run naming it.
func TestReviewRepo_ApprovalPerRepository(t *testing.T) {
	s, r, _ := toTwoCodeReviews(t)
	s.approve()
	work(t, &Run{RepoState: *r.Repos()[1]}, "done.txt", "edited after the approval\n")
	if out, r, err := s.call(true); !errors.Is(err, ErrHandedOff) || r.Stage != StageCodeReview || !strings.Contains(out, "REVIEW opens again: app/done.txt") {
		t.Fatalf("stage %q err %v\n%s", r.Stage, err, out)
	}

	s.approve()
	s.reviews.steps = map[string][]string{"ship-app": {shipNothing}}
	var stop *StopError
	_, r, err := s.call(true)
	if !errors.As(err, &stop) || !strings.Contains(stop.Reason, "changes to app may be committed") || strings.Contains(stop.Reason, "client,") {
		t.Fatalf("err %v", err)
	}
	if r.Repos()[1].Ship != "" {
		t.Error("app may be committed")
	}

	s.approve()
	s.reviews.steps = nil
	if _, r, _ = s.call(true); r.Stage != StageCommit {
		t.Fatalf("stage %q", r.Stage)
	}
	for _, st := range r.Repos() {
		if st.Ship != ShipCommit || st.CodeApproved == "" {
			t.Errorf("%s: ship %q approved %q", st.Name, st.Ship, st.CodeApproved)
		}
	}
}

// What git ignores in a worktree is not copied: the copy holds what a commit
// would.
func TestReviewRepo_IgnoredFilesLeftOut(t *testing.T) {
	s, r, _ := toTwoCodeReviews(t)
	client := &Run{RepoState: *r.Repos()[0]}
	work(t, client, ".gitignore", "secret.txt\n")
	work(t, client, "secret.txt", "a key\n")
	if err := SyncReview(context.Background(), s.store, r); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(s.store.Dir(s.id), reviewDir)
	if _, err := os.Stat(filepath.Join(dir, "client", "secret.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("an ignored file was copied: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "client", ".gitignore")); err != nil {
		t.Errorf("the new .gitignore was not copied: %v", err)
	}
}
