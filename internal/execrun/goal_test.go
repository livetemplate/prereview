package execrun

import (
	"strings"
	"testing"

	"github.com/livetemplate/handcar/internal/names"
)

const sampleGoal = "# Goal\n\nSome framing the agent wrote.\n\n" +
	"## Done when\n" +
	"- `go test ./auth/...` exits 0, and the output is shown.\n" +
	"- A failed token refresh retries once, then signs the user out;\n" +
	"  `TestRefreshRetriesOnce` covers it.\n" +
	"- `make lint` is clean.\n\n" +
	"## Must stay true\n" +
	"- No test in `auth/` is deleted, skipped or loosened.\n" +
	"* No file outside `auth/` changes.\n\n" +
	"## Stop and ask when:\n" +
	"- 20 turns have passed.\n"

// TestGoal_ParseChecks: a "done when" line that opens with a backticked
// command is a check; a line that only mentions code is left to judgment.
func TestGoal_ParseChecks(t *testing.T) {
	g := ParseGoal(sampleGoal)
	if len(g.Done) != 3 || len(g.Must) != 2 || len(g.Stop) != 1 {
		t.Fatalf("parts = %d/%d/%d, want 3/2/1: %+v", len(g.Done), len(g.Must), len(g.Stop), g)
	}
	// The continuation line joined its bullet, and did not become a check.
	if want := "A failed token refresh retries once, then signs the user out; `TestRefreshRetriesOnce` covers it."; g.Done[1] != want {
		t.Errorf("Done[1] = %q", g.Done[1])
	}
	checks := g.Checks()
	if len(checks) != 2 || checks[0] != "go test ./auth/..." || checks[1] != "make lint" {
		t.Errorf("checks = %q", checks)
	}
	if g.Text != sampleGoal {
		t.Error("ParseGoal changed the text")
	}
}

// TestGoal_Validate: what the goal review refuses, and the part it adds.
func TestGoal_Validate(t *testing.T) {
	if p := ParseGoal(sampleGoal).Validate(); p != nil {
		t.Errorf("a good goal was refused: %q", p)
	}
	for name, tc := range map[string]struct{ text, want string }{
		"no done part":  {strings.Replace(sampleGoal, "## Done when", "## Finished when", 1), `no "Done when" part`},
		"no must part":  {strings.Replace(sampleGoal, "## Must stay true", "## Rules", 1), `no "Must stay true" part`},
		"no stop part":  {strings.Split(sampleGoal, "## Stop")[0], `no "Stop and ask when" part`},
		"numbered step": {sampleGoal + "\n1. Add the retry to refresh.go\n", "reads as a step"},
		"step N":        {sampleGoal + "\nStep 2: update the tests\n", "reads as a step"},
		"too long":      {sampleGoal + strings.Repeat("x", MaxGoalChars), "at most 4000"},
	} {
		got := strings.Join(ParseGoal(tc.text).Validate(), "\n")
		if !strings.Contains(got, tc.want) {
			t.Errorf("%s: problems = %q, want one containing %q", name, got, tc.want)
		}
	}

	// A draft with no exit gets one, and the rest of its text is untouched.
	draft := strings.Split(sampleGoal, "## Stop")[0]
	g := ParseGoal(draft).WithStop(20)
	if p := g.Validate(); p != nil {
		t.Errorf("after WithStop: %q", p)
	}
	if !strings.HasPrefix(g.Text, strings.TrimRight(draft, "\n")) || !strings.Contains(g.Text, "20 turns have passed.") {
		t.Errorf("WithStop text:\n%s", g.Text)
	}
	// A goal that has an exit keeps its own.
	if kept := ParseGoal(sampleGoal).WithStop(99); kept.Text != sampleGoal {
		t.Error("WithStop rewrote a goal that already had the part")
	}
}

// A condition that happens to hold a number is not a step.
func TestGoal_ConditionsAreNotSteps(t *testing.T) {
	for _, line := range []string{
		"- 20 turns have passed.",
		"- The API returns 200 for `/health`.",
		"- First paint is under 2 seconds.",
		"- `go test -run 'TestStep1' ./...` exits 0.",
	} {
		if looksLikeStep(line) {
			t.Errorf("%q was read as a step", line)
		}
	}
}

func TestGoal_HashTracksTheText(t *testing.T) {
	a, b := ParseGoal(sampleGoal), ParseGoal(sampleGoal+" ")
	if a.Hash() == b.Hash() || a.Hash() != ParseGoal(sampleGoal).Hash() || len(a.Hash()) != 64 {
		t.Errorf("hashes: %s / %s", a.Hash(), b.Hash())
	}
}

// TestGoalMarker_OldForm: a goal change page written by prereview, open across
// the upgrade, still splits at its marker.
func TestGoalMarker_OldForm(t *testing.T) {
	for _, marker := range []string{goalMarker, names.Old(goalMarker)} {
		before, goal, found := cutGoal("why\n" + marker + "\n\n# Goal\n")
		if !found || before != "why\n" || goal != "\n\n# Goal\n" {
			t.Errorf("%s: before %q goal %q found %v", marker, before, goal, found)
		}
	}
}
