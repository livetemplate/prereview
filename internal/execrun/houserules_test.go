package execrun

import (
	"context"
	"os"
	"strings"
	"testing"
)

const rulesPlan = `# Plan

## House rules

| Rule or skill | Where found | When |
|---|---|---|
| Tests beside the code | CONTRIBUTING.md | build |
| /code-checks | ~/.claude/skills/code-checks | before the code review |
| /make-change-request | ~/.claude/skills/make-change-request | Before sending |

## Guards

| Guard | Enforced by |
|---|---|
| Rows are kept | new ` + "`TestKeep`" + ` |
`

// The table is read with When taken loosely, and the Guards table beside it
// still reads as before.
func TestHouseRules_FromThePlan(t *testing.T) {
	got := planRules(rulesPlan)
	want := []HouseRule{
		{Rule: "Tests beside the code", Where: "CONTRIBUTING.md", When: whenBuild},
		{Rule: "/code-checks", Where: "~/.claude/skills/code-checks", When: whenReview},
		{Rule: "/make-change-request", Where: "~/.claude/skills/make-change-request", When: whenSend},
	}
	if len(got) != len(want) {
		t.Fatalf("got %+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("row %d = %+v, want %+v", i, got[i], want[i])
		}
	}
	if g := planGuards(rulesPlan); len(g) != 1 || g[0].Promise != "Rows are kept" {
		t.Errorf("guards = %+v", g)
	}
}

// The work goes to the code review only once the record has a part for every
// check rule.
func TestHouseRules_ChecksRecordRequired(t *testing.T) {
	d, r := Deps{Store: newStore(t)}, &Run{ID: "r-1", Rules: planRules(rulesPlan)}
	if err := os.MkdirAll(d.Store.Dir(r.ID), 0o700); err != nil {
		t.Fatal(err)
	}
	if p := d.houseChecksProblem(r); !strings.Contains(p, "/code-checks") || strings.Contains(p, "make-change-request") {
		t.Fatalf("no record: %q", p)
	}
	if err := os.WriteFile(d.path(r, houseChecksFile), []byte("# Checks\n\n## /code-checks\n\nTwo findings, both fixed.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if p := d.houseChecksProblem(r); p != "" {
		t.Errorf("with the record: %q", p)
	}
	if p := d.houseChecksProblem(&Run{ID: "r-1"}); p != "" {
		t.Errorf("a run with no check rules: %q", p)
	}
}

// The approved rows are kept for the repository and handed to its next plan.
func TestHouseRules_KeptForTheNextPlan(t *testing.T) {
	ctx := context.Background()
	repo := gitRepo(t)
	d := Deps{Library: t.TempDir()}
	r := &Run{M4: true, RepoState: RepoState{Repo: repo}, Rules: planRules(rulesPlan)}
	if err := d.keepRules(ctx, r); err != nil {
		t.Fatal(err)
	}
	next := &Run{M4: true, RepoState: RepoState{Repo: repo}}
	if got := d.knownRules(ctx, next); !strings.Contains(got, "| /code-checks | ~/.claude/skills/code-checks | before the code review |") {
		t.Errorf("known = %q", got)
	}
	if p := prompt("plan-draft", map[string]string{"InputPath": "i", "GoalPath": "g", "Dir": "d", "Output": "o", "PlanPath": "", "Repos": "", "Skills": "", "SendResearch": "", "HostResearch": "", "HostContract": "", "HouseRules": "yes", "KnownRules": d.knownRules(ctx, next), "SendRules": ""}); !strings.Contains(p, "## House rules") || !strings.Contains(p, "/code-checks") {
		t.Errorf("the plan task is not asked for the rules, with the kept ones:\n%s", p)
	}
	next.M4 = false
	if got := d.knownRules(ctx, next); got != "" {
		t.Errorf("a run before milestone 4 is handed rules: %q", got)
	}
}

// Through a run: the approved rules reach the build task, the work is sent
// back until the check record answers each check rule, and the code review
// task points at that record.
func TestHouseRules_ThroughARun(t *testing.T) {
	s := newSession(t, "fix the login", Options{})
	r, err := s.store.Load(s.id)
	if err != nil {
		t.Fatal(err)
	}
	r.PlanFirst, r.M4 = true, true
	if err := s.store.Save(r); err != nil {
		t.Fatal(err)
	}
	s.call(false)
	plan, _, _ := strings.Cut(rulesPlan, "## Guards")
	s.write(planFile, plan)
	s.call(true)
	s.write(goalFile, buildGoal)
	s.call(true)
	s.approvePage(approvalFile)
	out, r, _ := s.call(true)
	flat := strings.Join(strings.Fields(out), " ")
	if r.Stage != StageBuild || len(r.Rules) != 3 || !strings.Contains(flat, "Follow them while you work: - Tests beside the code (CONTRIBUTING.md)") || !strings.Contains(flat, "- /code-checks") || strings.Contains(flat, "make-change-request") {
		t.Fatalf("build: stage %q rules %+v\n%s", r.Stage, r.Rules, out)
	}
	work(t, r, "done.txt", "ok\n")
	work(t, r, "login.go", "package login\n")
	out, r, _ = s.call(true)
	if r.Stage != StageBuild || !strings.Contains(strings.Join(strings.Fields(out), " "), "no part headed with their name: /code-checks") {
		t.Fatalf("no record: stage %q\n%s", r.Stage, out)
	}
	s.write(houseChecksFile, "## /code-checks\n\nOne finding, fixed.\n")
	out, r, _ = s.call(true)
	if r.Stage != StageCodeReview || !strings.Contains(out, "holds what the house checks found") {
		t.Fatalf("with the record: stage %q\n%s", r.Stage, out)
	}
}
