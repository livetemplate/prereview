package execrun

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/livetemplate/handcar/internal/execrun/execruntest"
	"github.com/livetemplate/handcar/internal/review"
)

// Each rule of the brief finds its line, on the side it sits.
func TestBrief_Rules(t *testing.T) {
	repo := execruntest.GitRepo(t)
	write := func(name, body string) {
		t.Helper()
		p := filepath.Join(repo, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("auth/login_test.go", "package auth\n\nfunc TestLogin(t *testing.T) {\n\tassert.True(t, ok)\n}\n")
	write("old_test.go", "package x\n\nfunc TestOld(t *testing.T) { assert.True(t, ok) }\n")
	write(".github/workflows/ci.yml", "on: push\n")
	write("go.mod", "module x\n\ngo 1.22\n")
	write(".githooks/pre-commit", "#!/bin/sh\n")
	execruntest.Git(t, repo, "add", ".")
	execruntest.Git(t, repo, "-c", "user.name=t", "-c", "user.email=t@e", "commit", "-qm", "base")
	base := execruntest.Git(t, repo, "rev-parse", "HEAD")

	write("auth/login_test.go", "package auth\n\nfunc TestLogin(t *testing.T) {\n\tt.Skip(\"flaky\")\n}\n")
	write("auth/login.go", "package auth\n\nfunc f() { //nolint:errcheck\n}\n")
	write(".github/workflows/ci.yml", "on: [push, pull_request]\n")
	write("go.mod", "module x\n\ngo 1.22\n\nrequire github.com/acme/retry v1.2.0\n")
	if err := os.Remove(filepath.Join(repo, "old_test.go")); err != nil {
		t.Fatal(err)
	}
	// A hook made executable: a mode change, with no line in the diff.
	if err := os.Chmod(filepath.Join(repo, ".githooks", "pre-commit"), 0o755); err != nil {
		t.Fatal(err)
	}
	r := &Run{RepoState: RepoState{Repo: repo, Worktree: repo, Base: base}}
	tree, err := workTree(context.Background(), filepath.Join(t.TempDir(), "i"), r)
	if err != nil {
		t.Fatal(err)
	}
	cards, err := briefFindings(context.Background(), r, tree)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]BriefCard{}
	hook := false
	for _, c := range cards {
		if c.File == ".githooks/pre-commit" {
			hook = c.Rule == "CI or hook change"
			continue
		}
		got[c.Rule] = c
	}
	if !hook {
		t.Error("a hook made executable got no card")
	}
	for rule, want := range map[string]BriefCard{
		"skipped test":      {High: true, File: "auth/login_test.go", Line: 4, Side: "new"},
		"removed assertion": {High: true, File: "auth/login_test.go", Line: 4, Side: "old"},
		"lint suppression":  {High: true, File: "auth/login.go", Line: 3, Side: "new"},
		"CI or hook change": {High: true, File: ".github/workflows/ci.yml"},
		"new dependency":    {File: "go.mod", Line: 5, Side: "new"},
		"deleted file":      {File: "old_test.go"},
	} {
		c, ok := got[rule]
		if !ok || c.High != want.High || c.File != want.File || c.Line != want.Line || c.Side != want.Side {
			t.Errorf("%s: got %+v (found %v)", rule, c, ok)
		}
	}
	if len(cards) != 7 {
		t.Errorf("%d cards: %+v", len(cards), cards)
	}
}

// The agent's decisions sit at the lines they name; past six cards, the rest
// go into one that lists them, high ones placed first.
func TestBrief_Limit(t *testing.T) {
	repo := execruntest.GitRepo(t)
	r := &Run{RepoState: RepoState{Repo: repo, Worktree: repo}}
	ds := briefDecisions(r, "- Kept the old API. a.txt:1\n- Chose a map over a slice.\n- Moved it. nowhere.go:3\n")
	if ds[0].File != "a.txt" || ds[0].Line != 1 || ds[1].File != "" || ds[2].File != "" || !ds[0].Agent {
		t.Fatalf("decisions = %+v", ds)
	}
	var found []BriefCard
	for i := 0; i < 7; i++ {
		found = append(found, BriefCard{Rule: "new dependency", File: "go.mod", Line: i + 1, Side: "new", Text: "x"})
	}
	found = append(found, BriefCard{Rule: "lint suppression", High: true, File: "a.go", Line: 9, Side: "new", Text: "y"})
	cards := r.briefCards(found, ds)
	if len(cards) != briefMax || !cards[0].High || cards[len(cards)-1].Rule != "more" || !strings.Contains(cards[len(cards)-1].Text, "Chose a map") {
		t.Fatalf("cards = %+v", cards)
	}
	// The rest is a list, one line each, an agent's decision with no label.
	more := cards[len(cards)-1]
	if lines := strings.Split(more.Text, "\n"); len(lines) < 2 || !slices.Contains(lines, "• Chose a map over a slice.") {
		t.Errorf("the card's list = %q", more.Text)
	}
	if p := more.question().Steps[0].Prompt; !strings.HasPrefix(p, "More for you to judge:\n• ") || !strings.HasSuffix(p, "\n\nFine as is?") {
		t.Errorf("the card's prompt = %q", p)
	}
	ids := map[string]bool{}
	for _, c := range cards {
		if ids[c.ID] || !strings.HasPrefix(c.ID, besideQuestion+"brief-") {
			t.Errorf("id %q", c.ID)
		}
		ids[c.ID] = true
	}
}

// An unanswered high card holds the code review's approval; Fine as is lets it
// go on, and Change it sends the work back with the card.
func TestBrief_UnansweredHoldsApproval(t *testing.T) {
	s, r := toBuild(t, buildGoal)
	work(t, r, "done.txt", "ok\n")
	work(t, r, "login.go", "package login\n\nfunc f() { //nolint\n}\n")
	if _, r, _ = s.call(true); r.Stage != StageCodeReview || len(r.Brief) != 1 || !r.Brief[0].High {
		t.Fatalf("stage %q brief %+v", r.Stage, r.Brief)
	}
	if !slices.ContainsFunc(s.reviews.asked, func(q review.QuestionSet) bool { return q.ID == r.Brief[0].ID && q.FromLine == 3 }) {
		t.Fatalf("the card is not on its line: %+v", s.reviews.asked)
	}
	s.approve()
	out, r, _ := s.call(true)
	if r.Stage != StageCodeReview || !strings.Contains(out, "BRIEF  1 marked card still to answer") {
		t.Fatalf("unanswered: stage %q\n%s", r.Stage, out)
	}
	s.reviews.steps = map[string][]string{"judge": {briefFine}}
	s.approve()
	if _, r, _ = s.call(true); r.Stage != StageCheck && r.Stage != StageCommit {
		t.Fatalf("answered: stage %q", r.Stage)
	}
}

func TestBrief_ChangeItGoesBack(t *testing.T) {
	s, r := toBuild(t, buildGoal)
	work(t, r, "done.txt", "ok\n")
	work(t, r, "login.go", "package login\n\nfunc f() { //nolint\n}\n")
	s.call(true)
	s.reviews.steps = map[string][]string{"judge": {briefChange}}
	s.approve()
	out, r, err := s.call(true)
	if !errors.Is(err, ErrHandedOff) || r.Stage != StageBuild || !strings.Contains(out, "The reviewer asked for a change at login.go:3 (lint suppression") {
		t.Fatalf("stage %q err %v\n%s", r.Stage, err, out)
	}
}

// An answer that sent the work back is used up: the next review asks the card
// again, so the old answer can't send the work back a second time.
func TestBrief_ChangeItAsksAgain(t *testing.T) {
	s, r := toBuild(t, buildGoal)
	work(t, r, "done.txt", "ok\n")
	work(t, r, "login.go", "package login\n\nfunc f() { //nolint\n}\n")
	_, r, _ = s.call(true)
	ids := []string{r.Brief[0].ID}
	for range 2 {
		s.reviews.steps = map[string][]string{"judge": {briefChange}}
		s.approve()
		if _, r, _ = s.call(true); r.Stage != StageBuild {
			t.Fatalf("Change it: stage %q", r.Stage)
		}
		if _, r, _ = s.call(true); r.Stage != StageCodeReview || len(r.Brief) != 1 {
			t.Fatalf("the next review: stage %q brief %+v", r.Stage, r.Brief)
		}
		id := r.Brief[0].ID
		if slices.Contains(ids, id) {
			t.Fatalf("the card came back as %q, which holds the used answer (%v)", id, ids)
		}
		if family := ids[0][:strings.LastIndex(ids[0], "-")+1]; !strings.HasPrefix(id, family) {
			t.Errorf("card %q is not of the family %q, so the earlier card stays open", id, family)
		}
		ids = append(ids, id)
	}
	s.reviews.steps = map[string][]string{"judge": {briefFine}}
	s.approve()
	if _, r, _ = s.call(true); r.Stage != StageCheck && r.Stage != StageCommit {
		t.Fatalf("Fine as is: stage %q", r.Stage)
	}
}

// fmt.Errorf ends in "t.Errorf", and is no assertion.
func TestBrief_AssertionPattern(t *testing.T) {
	for line, want := range map[string]bool{
		`	t.Errorf("got %d", n)`:            true,
		`	if err != nil { t.Fatal(err) }`:   true,
		`	return fmt.Errorf("GET %s", url)`: false,
		`	result.Error = "no such file"`:    false,
		`	assert.Equal(t, 1, n)`:            true,
	} {
		if got := assertRE.MatchString(line); got != want {
			t.Errorf("%q: assertion = %v, want %v", line, got, want)
		}
	}
}

// A line that needs a card, added while the review was open, opens the review
// again with the new card; the approval does not count.
func TestBrief_ChangedDuringReview(t *testing.T) {
	s, r := toBuild(t, buildGoal)
	work(t, r, "done.txt", "ok\n")
	work(t, r, "login.go", "package login\n")
	if _, r, _ = s.call(true); r.Stage != StageCodeReview || len(r.Brief) != 0 {
		t.Fatalf("stage %q brief %+v", r.Stage, r.Brief)
	}
	work(t, r, "login.go", "package login\n\nfunc f() { //nolint\n}\n")
	s.approve()
	out, r, _ := s.call(true)
	if r.Stage != StageCodeReview || !strings.Contains(out, "BRIEF  The work changed during the review") || len(r.Brief) != 1 {
		t.Fatalf("stage %q brief %+v\n%s", r.Stage, r.Brief, out)
	}
}

// A path git quotes is matched as the path it is.
func TestBrief_QuotedPath(t *testing.T) {
	if got := diffPath(`"b/.github/wf \"x\".yml"`, "b/"); got != `.github/wf "x".yml` {
		t.Errorf("diffPath = %q", got)
	}
	if !ciFileRE.MatchString(diffPath(`"b/.github/wf \"x\".yml"`, "b/")) {
		t.Error("a quoted CI path was not matched")
	}
}
