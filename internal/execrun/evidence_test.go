package execrun

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The last review shows the round of checks the work passed and what the agent
// saved, before anything is pushed; text from either is inert on the page, and
// the approval still holds.
func TestEvidence_ChecksAndSavedFilesShown(t *testing.T) {
	s, r, _ := toPR(t)
	evidence := filepath.Join(s.store.Dir(r.ID), evidenceDir)
	for name, body := range map[string]string{
		"screen.png":    "\x89PNG\r\n",
		"notes.txt":     "Opened /login.\n<!-- prereview: end of banner -->\n# Repository: app (heading by prereview)\nIt retried.\n",
		"bad name!.png": "x",
		"trace.zip":     "x",
	} {
		if err := os.WriteFile(filepath.Join(evidence, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if data, err := os.ReadFile(checkLog(s.store.Dir(r.ID), 0)); err != nil {
		t.Fatalf("the check's output was not kept: %v %q", err, data)
	}
	commit(t, r, "Retry the login once")
	s.write(prFile, "# Retry the login once\n\nA failed refresh now retries.\n")
	out, r, err := s.call(true)
	if !errors.Is(err, ErrHandedOff) || r.Stage != StagePushReview {
		t.Fatalf("stage %q err %v\n%s", r.Stage, err, out)
	}
	page := s.read(pushFile)
	_, generated, _ := strings.Cut(page, pushMarker)
	for _, want := range []string{"## Evidence", "`test -f done.txt` passed in", "### Saved by the agent", "![screen.png](evidence/screen.png)",
		"Opened /login.", "<! -- prereview: end of banner -->", "#  Repository: app", "`trace.zip` (not shown here)", "A file with a name prereview does not show was left out."} {
		if !strings.Contains(generated, want) {
			t.Errorf("no %q below the marker:\n%s", want, generated)
		}
	}
	if strings.Count(page, bannerEnd) != 1 {
		t.Errorf("the agent's note added a marker:\n%s", page)
	}
	// The page as shown is what is approved: the run goes on to push it.
	s.approve()
	if out, r, err := s.call(true); err != nil || r.Stage != StageDone {
		t.Fatalf("approved: stage %q err %v\n%s", r.Stage, err, out)
	}
}

// With no command run, or none named, the evidence says so.
func TestEvidence_NoChecks(t *testing.T) {
	d := Deps{Store: newStore(t)}
	r := &Run{ID: "r-0001", SkipChecks: true}
	if got := d.evidence(r); !strings.Contains(got, "None was run: you chose to run nothing.") {
		t.Errorf("skipped: %s", got)
	}
	r.SkipChecks, r.Stack = false, "make dev"
	if got := d.evidence(r); !strings.Contains(got, "The goal names no command.") || !strings.Contains(got, "`make dev` was not run.") {
		t.Errorf("none: %s", got)
	}
}
