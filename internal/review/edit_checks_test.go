package review

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/livetemplate/prereview/csv"
	"github.com/livetemplate/prereview/internal/checks"
)

func bufLines(pairs ...string) []BufferLine {
	out := make([]BufferLine, 0, len(pairs)/2)
	for i := 0; i < len(pairs); i += 2 {
		out = append(out, BufferLine{ID: pairs[i], Text: pairs[i+1]})
	}
	return out
}

// Between two runs a finding follows its line by the line's id. A finding on a
// line that changed, or whose lines no longer sit together, is dropped.
func TestCarryFindings(t *testing.T) {
	pre := bufLines("a", "one", "b", "two very", "c", "three", "d", "four", "e", "five")
	fc := &FileChecks{ValeNotice: "n", Results: []checks.Result{
		{ID: "r1", Status: checks.StatusFail, Findings: []checks.Finding{
			{Line: 2, EndLine: 2, FromCol: 4, ToCol: 8},
			{Line: 3, EndLine: 4},
			{Line: 5, EndLine: 5},
		}},
		{ID: "r2", Status: checks.StatusPass},
	}}
	// A new line on top, line c changed, the rest as it was.
	post := bufLines("n", "new", "a", "one", "b", "two very", "c", "three!", "d", "four", "e", "five")
	got := carryFindings(fc, pre, post)
	if got == fc || got.ValeNotice != "n" || len(got.Results) != 2 {
		t.Fatalf("carried %+v: want a copy with both results", got)
	}
	f := got.Results[0].Findings
	if len(f) != 2 || f[0].Line != 3 || f[0].EndLine != 3 || f[0].FromCol != 4 || f[1].Line != 6 || f[1].EndLine != 6 {
		t.Fatalf("findings %+v: want the one on b at line 3, the one on e at line 6, and the one over the changed line c gone", f)
	}
	if len(fc.Results[0].Findings) != 3 || fc.Results[0].Findings[0].Line != 2 {
		t.Fatalf("the results it was given changed: %+v", fc.Results[0].Findings)
	}

	// The two lines of a finding moved apart: it goes.
	apart := bufLines("a", "one", "b", "two very", "c", "three", "x", "between", "d", "four", "e", "five")
	if f := carryFindings(fc, pre, apart).Results[0].Findings; len(f) != 2 || f[1].Line != 6 {
		t.Fatalf("findings %+v: want the one over c and d gone, since a line came between them", f)
	}
	if carryFindings(nil, pre, post) != nil {
		t.Fatal("no results in, no results out")
	}
}

// Vale reads the file from disk, so its run must come after the buffer's
// write, and only once the typing has stopped. The fake vale here records the
// file it was given.
func TestChecks_ValeAfterWrite(t *testing.T) {
	old := EditChecksQuiet
	EditChecksQuiet = 80 * time.Millisecond
	t.Cleanup(func() { EditChecksQuiet = old })

	bin := t.TempDir()
	seen := filepath.Join(t.TempDir(), "vale-saw")
	// vale --output=JSON --no-exit -- <file>: the file is the fourth argument.
	fake := "#!/bin/sh\ncat \"$4\" > '" + seen + ".tmp' && mv '" + seen + ".tmp' '" + seen + "'\nprintf '{}'\n"
	if err := os.WriteFile(filepath.Join(bin, "vale"), []byte(fake), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	repo := t.TempDir()
	doc := filepath.Join(repo, "doc.md")
	for name, body := range map[string]string{"doc.md": "one\ntwo\n", ".vale.ini": "StylesPath = styles\n"} {
		if err := os.WriteFile(filepath.Join(repo, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	csvPath := filepath.Join(repo, "comments.csv")
	c := &PrereviewController{RepoPath: repo, NoGit: true, SingleFile: "doc.md", CSVPath: csvPath, CSVWriter: csv.NewWriter(csvPath),
		UIPrefsPath: filepath.Join(repo, "ui-prefs.json"), ChecksDir: filepath.Join(repo, "checks")}
	state := PrereviewState{SelectedFile: "doc.md"}
	c.reloadLiveDiff(&state)
	state, _ = c.TrustVale(state, checksCtx("trustVale", nil))
	c.setEditing(&state, true)
	sawFile := func(want string) bool {
		got, err := os.ReadFile(seen)
		return err == nil && string(got) == want
	}
	waitUntil := func(what string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(5 * time.Second); !ok(); time.Sleep(10 * time.Millisecond) {
			if time.Now().After(end) {
				got, _ := os.ReadFile(seen)
				t.Fatalf("%s: vale last saw %q", what, got)
			}
		}
	}
	waitUntil("the first run, on the file as opened", func() bool { return sawFile("one\ntwo\n") })

	var err error
	if state, err = c.Edit(state, editCtx("doc.md", map[string]any{"seq": 1, "set": state.EditIDs[0], "text": "one very", "was": "one"})); err != nil {
		t.Fatal(err)
	}
	const written = "one very\ntwo\n"
	if got, _ := os.ReadFile(doc); string(got) != written {
		t.Fatalf("the edit wrote %q", got)
	}
	// The edit itself starts no run: the results on screen are the last run's.
	time.Sleep(EditChecksQuiet / 2)
	if !sawFile("one\ntwo\n") {
		got, _ := os.ReadFile(seen)
		t.Fatalf("vale ran before the typing stopped: it saw %q", got)
	}
	// The quiet period ends: every tab applies Checks, here by hand.
	waitUntil("the run after the quiet period, on the written bytes", func() bool {
		state, _ = c.ChecksUpdated(state, nil)
		return sawFile(written)
	})
}
