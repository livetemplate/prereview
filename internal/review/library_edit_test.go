package review

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/livetemplate/livetemplate"
	"github.com/livetemplate/prereview/internal/bench"
)

// A link from the Library ends in ":edit": the file opens in Editing mode. The
// same link without it leaves the mode alone.
func TestURLHash_EditTurnsEditingOn(t *testing.T) {
	c, state := recordHarness(t, "one\ntwo\n")
	c.setEditing(&state, false)
	hash := func(h string) PrereviewState {
		t.Helper()
		out, err := c.SetURLHash(state, livetemplate.NewContext(context.TODO(), "setURLHash", map[string]interface{}{"hash": h}))
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	if out := hash("doc.md"); out.Editing {
		t.Error("a plain link turned Editing mode on")
	}
	if out := hash("doc.md:L2"); out.Editing {
		t.Error("a line link turned Editing mode on")
	}
	out := hash("doc.md:edit")
	if !out.Editing || len(out.EditIDs) != 2 {
		t.Errorf("doc.md:edit: Editing = %v with %d lines, want the editor open on 2 lines", out.Editing, len(out.EditIDs))
	}
	// ":edit" alone: the file this page has open.
	if out := hash(":edit"); !out.Editing || out.SelectedFile != "doc.md" {
		t.Errorf(":edit: Editing = %v on %q, want the editor on doc.md", out.Editing, out.SelectedFile)
	}
	// No such file: nothing opens.
	if out := hash("nope.md:edit"); out.Editing {
		t.Error("a link to a missing file turned Editing mode on")
	}
	// The agent has the turn: the link opens the file and leaves the lock.
	state.AgentWorks = true
	if out := hash("doc.md:edit"); out.Editing {
		t.Error("the link opened the editor while the agent works")
	}
}

// The Edit route resolves a row to a file. It gives no file for a row the
// Library does not list, or for one the editor cannot hold.
func TestLibraryEditTarget(t *testing.T) {
	lib := t.TempDir()
	c := &PrereviewController{LibraryDir: lib}
	write := func(id string, data []byte) string {
		t.Helper()
		p := bench.DefPath(lib, id)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, data, 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	want := write("notes", []byte("name: Notes\n"))
	write("big", []byte(strings.Repeat("x", MaxEditBytes+1)))
	write("binary", []byte{'a', 0, 'b'})

	got, key, err := c.LibraryEditTarget(LibEditBench, "notes")
	if err != nil || got != want || key != "benchmarks/notes/benchmark.yml" {
		t.Errorf("notes: %q, key %q, %v; want %q in the library's review", got, key, err, want)
	}
	for _, tc := range []struct{ kind, id, why string }{
		{LibEditBench, "missing", "no such benchmark"},
		{LibEditBench, "", "no id"},
		{LibEditBench, "../notes", "an id that leaves the folder"},
		{LibEditBench, "big", "over 1 MB"},
		{LibEditBench, "binary", "not text"},
		{LibEditCheck, "notes", "no such check"},
		{LibEditSkill, "notes", "no such skill"},
		{LibEditImport, "notes", "no such import"},
		{"path", want, "a path is not a row"},
	} {
		if got, _, err := c.LibraryEditTarget(tc.kind, tc.id); err == nil {
			t.Errorf("%s (%s %q): got %q, want no file", tc.why, tc.kind, tc.id, got)
		}
	}
	if u := libraryEditURL(LibEditBench, "notes", want); u != "/_library-edit?id=notes&k=&kind=bench" {
		t.Errorf("edit link = %q", u)
	}
	if u := libraryEditURL(LibEditBench, "big", bench.DefPath(lib, "big")); u != "" {
		t.Errorf("a file over 1 MB got an edit link: %q", u)
	}
	// A file outside the library folder has no key: it gets a review of its own.
	outside := filepath.Join(t.TempDir(), "SKILL.md")
	if err := os.WriteFile(outside, []byte("Be brief.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if key := c.libraryKey(outside); key != "" {
		t.Errorf("a file outside the library has the key %q", key)
	}
}
