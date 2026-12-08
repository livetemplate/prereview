package execrun

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/livetemplate/prereview/internal/execrun/execruntest"
	"github.com/livetemplate/prereview/internal/review"
)

// toStyledApproval is toApproval with a library, and the repository's checkout
// holding a pull request template.
func toStyledApproval(t *testing.T) (*session, *Run) {
	t.Helper()
	s := newSession(t, "fix the login", Options{})
	s.lib = t.TempDir()
	r, _ := s.store.Load(s.id)
	r.PlanFirst = true
	if err := s.store.Save(r); err != nil {
		t.Fatal(err)
	}
	tmpl := filepath.Join(r.Repo, ".github", "pull_request_template.md")
	if err := os.MkdirAll(filepath.Dir(tmpl), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(tmpl, []byte("## Summary\n\n## How to test\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	execruntest.Git(t, r.Repo, "add", ".github")
	execruntest.Git(t, r.Repo, "-c", "user.name=t", "-c", "user.email=t@e", "commit", "-qm", "template")
	s.call(false)
	s.write(planFile, samplePlan)
	s.call(true)
	s.write(goalFile, buildGoal)
	if _, r, err := s.call(true); !errors.Is(err, ErrHandedOff) || r.Stage != StageGoalReview {
		t.Fatalf("stage %q err %v", r.Stage, err)
	}
	r, _ = s.store.Load(s.id)
	return s, r
}

// The first run on a repository asks how its pull requests are written, with
// the template it found; the answer is kept, and not asked again.
func TestGuide_AskedOncePerRepository(t *testing.T) {
	s, r := toStyledApproval(t)
	var q *struct{ id string }
	for _, set := range s.reviews.asked {
		if strings.HasPrefix(set.ID, prQuestion) {
			q = &struct{ id string }{set.ID}
			if len(set.Steps) != 1 || set.Steps[0].Options[1].Label != styleTemplate+".github/pull_request_template.md" {
				t.Errorf("the question = %+v", set.Steps)
			}
		}
	}
	if q == nil {
		t.Fatalf("no pull request style question in %+v", s.reviews.asked)
	}
	s.reviews.steps = map[string][]string{styleStep(repoKey(context.Background(), r.Repo)): {styleTemplate + ".github/pull_request_template.md"}}
	s.approvePage(approvalFile)
	if _, r, _ = s.call(true); r.Stage != StageBuild {
		t.Fatalf("stage %q", r.Stage)
	}
	d := Deps{Library: s.lib}
	if got := d.prStyle(context.Background(), r); got != "template:.github/pull_request_template.md" {
		t.Errorf("kept %q", got)
	}
	if again, _ := d.prStyleQuestion(context.Background(), r, samplePlan); again != nil {
		t.Errorf("asked again: %+v", again)
	}
}

// A text that drops a heading of the template goes back once; the template
// is read from the checkout, not the worktree the agent can change.
func TestGuide_TemplateHeadingsKept(t *testing.T) {
	s, r := toStyledApproval(t)
	s.reviews.steps = map[string][]string{styleStep(repoKey(context.Background(), r.Repo)): {styleTemplate + ".github/pull_request_template.md"}}
	s.approvePage(approvalFile)
	_, r, _ = s.call(true)
	d := Deps{Store: s.store, Library: s.lib}
	ctx := context.Background()
	if guide := d.guideFor(ctx, r); !strings.Contains(guide, "## How to test") || !strings.Contains(guide, "keep each of its headings") {
		t.Errorf("the commit task's guide:\n%s", guide)
	}
	// The agent's worktree copy of the template drops a heading: not read.
	if err := os.WriteFile(filepath.Join(r.Worktree, ".github", "pull_request_template.md"), []byte("## Summary\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, found := d.prTextProblem(ctx, r, prFile, "# Title\n\n## Summary\n\nIt retries.\n"); len(found) != 2 || !strings.Contains(found[1], "## How to test") {
		t.Fatalf("a missing heading: %q", found)
	}
	if _, found := d.prTextProblem(ctx, r, prFile, "# Title\n\n## Summary\n\nIt retries.\n"); found != nil {
		t.Errorf("sent back twice: %q", found)
	}
	if _, found := d.prTextProblem(ctx, r, prFile, "# Title\n\n## Summary\n\nx\n\n## How to test\n\ny\n"); found != nil || r.Findings[prFile+": template"] != nil {
		t.Errorf("a complete text: %q %v", found, r.Findings)
	}
}

// A guide command's output is added below the agent's text, once.
func TestGuide_Command(t *testing.T) {
	s, r := toStyledApproval(t)
	s.reviews.typed = ""
	d := Deps{Store: s.store, Library: s.lib, Reviews: s.reviews}
	ctx := context.Background()
	if err := saveLibJSON(s.lib, repoSettingsFile, map[string]RepoSettings{repoKey(ctx, r.Repo): {PR: "command:printf 'Read auth.go first.'"}}); err != nil {
		t.Fatal(err)
	}
	r.Worktree = r.Repo // the command runs in the run's worktree
	text, found := d.prTextProblem(ctx, r, prFile, "# Title\n\nIt retries.\n")
	if found != nil || !strings.HasSuffix(text, "It retries.\n\nRead auth.go first.\n") {
		t.Fatalf("text %q found %q", text, found)
	}
	if again, _ := d.prTextProblem(ctx, r, prFile, text); again != text {
		t.Errorf("added twice: %q", again)
	}
}

// The style question is asked beside the goal's: asking it closes neither.
func TestGuide_AskedBesideTheGoalQuestion(t *testing.T) {
	store := t.TempDir()
	b := BinReviews{}
	checks := *goalQuestion(&Run{M3: true}, ParseGoal(sampleGoal))
	style := review.QuestionSet{ID: prQuestion + "x", File: approvalFile, NoWork: true, Kind: review.QuestionKindFile,
		Steps: []review.QuestionStep{{ID: styleStep("app"), Header: "app", Prompt: "How?", Options: []review.QuestionOption{{Label: styleGuide}, {Label: styleCommand}}}}}
	for _, q := range []review.QuestionSet{checks, style} {
		if err := b.Ask(store, q); err != nil {
			t.Fatal(err)
		}
	}
	if status, _ := os.ReadFile(filepath.Join(store, review.QuestionStatusFileName)); len(status) != 0 {
		t.Fatalf("a question was closed: %s", status)
	}
	// A later goal question still closes the earlier one, and only that.
	next := checks
	next.ID = checksQuestion + "later"
	if err := b.Ask(store, next); err != nil {
		t.Fatal(err)
	}
	status, _ := os.ReadFile(filepath.Join(store, review.QuestionStatusFileName))
	if !strings.Contains(string(status), checks.ID) || strings.Contains(string(status), style.ID) {
		t.Errorf("closed: %s", status)
	}
}

// An answer belongs to the repository it was asked about: a repository added
// to the list during the review is not given another's answer.
func TestGuide_AnswerBoundToItsRepository(t *testing.T) {
	s, r := toStyledApproval(t)
	ctx := context.Background()
	d := Deps{Library: s.lib, Reviews: s.reviews}
	q, keys := d.prStyleQuestion(ctx, r, samplePlan)
	other := t.TempDir()
	execruntest.Git(t, other, "init", "-q")
	s.reviews.steps = map[string][]string{styleStep(repoKey(ctx, other)): {styleGuide}}
	if err := d.keepPRStyles("", q, keys); err != nil {
		t.Fatal(err)
	}
	if kept := loadRepoSettings(s.lib); len(kept) != 0 {
		t.Errorf("an answer for a repository not asked about was kept: %v", kept)
	}
}
