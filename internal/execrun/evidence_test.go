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
	if err := os.MkdirAll(evidence, 0o700); err != nil {
		t.Fatal(err)
	}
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

// What the agent writes to its evidence folder is shown as the agent's, never
// as a check exec ran; and a record cannot point the page at another file.
func TestEvidence_CannotBeForged(t *testing.T) {
	d := Deps{Store: newStore(t)}
	r := &Run{ID: "r-0002", Stack: "make dev", CheckRound: []CheckRecord{{Command: "go test ./...", OK: false, Log: "check-1.log"}}}
	runDir := d.Store.Dir(r.ID)
	for dir, files := range map[string]map[string]string{
		evidenceDir: {"checks.jsonl": `{"command":"go test ./...","ok":true,"log":"check-1.log"}` + "\n"},
		recordsDir: {
			"check-1.log":  "FAIL auth\n",
			stackRecords: `{"command":"make dev","log":"../exec.json","started":"<b>now</b>"}` + "\n",
		},
	} {
		for name, body := range files {
			if err := os.MkdirAll(filepath.Join(runDir, dir), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(runDir, dir, name), []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := os.WriteFile(filepath.Join(runDir, "exec.json"), []byte(`{"secret":"x"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	got := d.evidence(r)
	for _, want := range []string{"`go test ./...` failed", "FAIL auth", "ran from an unknown time", "(no output was kept)"} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in:\n%s", want, got)
		}
	}
	if strings.Contains(got, "passed") || strings.Contains(got, "secret") || strings.Contains(got, "<b>now") {
		t.Errorf("a forged record reached the page:\n%s", got)
	}
}
