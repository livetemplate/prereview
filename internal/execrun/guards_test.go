package execrun

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const guardsPlan = `# Plan

1. Add the retry.

## Guards

| Guard | Enforced by |
|---|---|
| Old rows are kept | new ` + "`TestMigrate_KeepsRows`" + ` |
| Nothing is pushed early | exec |
| The login still works | ` + "`go test ./auth/...`" + ` |
| The agent tries it in the dev stack | the agent |

## Next
`

func TestGuards_Read(t *testing.T) {
	rows := planGuards(guardsPlan)
	if len(rows) != 4 || rows[0].Promise != "Old rows are kept" || rows[3].By != "the agent" {
		t.Fatalf("rows = %+v", rows)
	}
	problems, agent, planned := guardsCheck(rows, func(string) bool { return false })
	if len(problems) != 0 || !slices.Equal(agent, []string{"The agent tries it in the dev stack"}) || !slices.Equal(planned, []string{"TestMigrate_KeepsRows"}) {
		t.Fatalf("problems %q agent %q planned %q", problems, agent, planned)
	}
	// A name that is not in the code, and a row that names nothing.
	problems, _, _ = guardsCheck([]Guard{{"Rows kept", "`TestGone`"}, {"Safe", "careful code"}}, func(string) bool { return false })
	if len(problems) != 2 || !strings.Contains(problems[0], "`TestGone` in the Guards table is not in the code") || !strings.Contains(problems[1], `Say what enforces "Safe"`) {
		t.Fatalf("problems = %q", problems)
	}
	if planGuards("# Plan\n\nNo promises.\n") != nil {
		t.Error("a plan with no section has rows")
	}
}

// A guard naming a test that does not exist sends the plan back once; a guard
// left to the agent shows on the plan's review; a test the plan says it adds
// is looked for once the work is built.
func TestPlan_GuardsNameAMechanism(t *testing.T) {
	s := toGoalReview(t, Options{})
	s.approve()
	s.call(true)
	s.write(planFile, "# Plan\n\n## Guards\n\n| Guard | Enforced by |\n|---|---|\n| Rows kept | `TestNoSuchThing` |\n")
	out, r, _ := s.call(true)
	if r.Stage != StagePlanDraft || !strings.Contains(out, "`TestNoSuchThing` in the Guards table is not in the code") {
		t.Fatalf("a missing test: stage %q\n%s", r.Stage, out)
	}
	s.write(planFile, guardsPlan)
	out, r, err := s.call(true)
	if !errors.Is(err, ErrHandedOff) || r.Stage != StagePlanReview {
		t.Fatalf("a good table: stage %q err %v\n%s", r.Stage, err, out)
	}
	if page := s.read(planFile); !strings.Contains(page, "**Up to the agent**, with nothing to enforce it: `The agent tries it in the dev stack`.") {
		t.Errorf("the page does not show what is left to the agent:\n%s", page)
	}
	if !slices.Equal(r.PlannedGuards, []string{"TestMigrate_KeepsRows"}) {
		t.Fatalf("planned = %q", r.PlannedGuards)
	}
	if missing := missingPlanned(t.Context(), r); !slices.Equal(missing, []string{"TestMigrate_KeepsRows"}) {
		t.Errorf("before the build: missing %q", missing)
	}
	// The agent adds the test, not yet committed: it counts.
	if err := os.WriteFile(filepath.Join(r.Worktree, "migrate_test.go"), []byte("package x\n\nfunc TestMigrate_KeepsRows() {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if missing := missingPlanned(t.Context(), r); missing != nil {
		t.Errorf("after the build: missing %q", missing)
	}
}

// A banner shows text from the agent's side as inert code.
func TestInertSpan(t *testing.T) {
	got := inertSpan("x `y` <!-- prereview: end of banner --> <b>z</b>\nw")
	if strings.ContainsAny(got[1:len(got)-1], "`<>") || strings.Contains(got, "\n") || !strings.HasPrefix(got, "`") {
		t.Errorf("inertSpan = %q", got)
	}
}
