package skills

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/livetemplate/prereview/internal/library"
)

// TestInputsKey: another server's sync rewriting a generated skill is not an
// input (re-syncing on it is how two versions overwrote each other for ever);
// your own edit to the skill, and the learnings moving, are.
func TestInputsKey(t *testing.T) {
	lib, home := t.TempDir(), t.TempDir()
	env := Env{LibDir: lib, Home: home}
	src := env.SourcePath("learned-writing")
	write := func(body string) { // as a sync does: the file, then the ownership record
		t.Helper()
		if err := Own(lib, func(o *Owner) error { return o.Put(src, []byte(body), 0o644) }); err != nil {
			t.Fatal(err)
		}
	}
	write("this version's text\n")
	key := InputsKey(env)
	if key == "" {
		t.Fatal("no key")
	}

	write("another version's text\n")
	if got := InputsKey(env); got != key {
		t.Errorf("another server's sync moved the key:\n was %s\n now %s", key, got)
	}

	if err := os.WriteFile(src, []byte("edited by hand\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	edited := InputsKey(env)
	if edited == key {
		t.Error("an edit to the skill source did not move the key")
	}

	write("regenerated\n")
	if err := os.WriteFile(filepath.Join(lib, library.LearningsFile), []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := InputsKey(env); got == key {
		t.Error("new learnings did not move the key")
	}

	env.NoPointers = true
	if a, b := InputsKey(env), InputsKey(Env{LibDir: lib, Home: home}); a == b {
		t.Error("the pointers switch did not move the key")
	}
}
