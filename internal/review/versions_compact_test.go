package review

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// cpsOf builds a timeline from one letter per version: each letter is a state
// of one file, and an upper-case letter carries a changelog.
func cpsOf(states string) []Checkpoint {
	var cps []Checkpoint
	for i, r := range states {
		cp := Checkpoint{Seq: i, Files: []FileVersion{{Path: "f", SHA: strings.ToLower(string(r))}}}
		if r >= 'A' && r <= 'Z' {
			cp.Changelog = "described"
		}
		cps = append(cps, cp)
	}
	return cps
}

func TestWithoutCycles(t *testing.T) {
	cases := []struct{ name, in, want string }{
		{"no repeats", "abcd", "abcd"},
		{"edit and undo is kept", "abab", "abab"},
		{"two states, ends on the second", "xababababy", "xaby"},
		{"two states, ends on the first", "xabababay", "xabay"},
		{"three states", "abcabcabcab", "abcab"},
		{"four states, whole cycles", "abcdabcdabcd", "abcd"},
		{"a described version starts its own run", "abababAbababab", "abAb"},
		{"two loops back to back", "abababcdcdcdc", "abcdc"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cps := cpsOf(tc.in)
			var got strings.Builder
			for _, i := range withoutCycles(cps) {
				got.WriteByte(tc.in[i])
			}
			if got.String() != tc.want {
				t.Errorf("withoutCycles(%q) kept %q, want %q", tc.in, got.String(), tc.want)
			}
		})
	}
}

// A looped history is compacted in place: every distinct content stays
// restorable, seq stays the position, and the next version continues from it.
func TestVersionStore_Compact(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "skill.md")
	vs, err := NewVersionStore(filepath.Join(dir, "versions"))
	if err != nil {
		t.Fatal(err)
	}
	refs := []FileRef{{Path: "skill.md", AbsPath: file}}
	write := func(body string) {
		t.Helper()
		if err := os.WriteFile(file, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, _, err := vs.Checkpoint(refs, VersionTriggerFileEdit, ""); err != nil {
			t.Fatal(err)
		}
	}
	write("first")
	if n, err := vs.Compact(); err != nil || n != 0 {
		t.Fatalf("small history: Compact = %d, %v; want 0, nil", n, err)
	}
	// Two servers rewriting each other's output, long enough to pass the size floor.
	const flips = 9000
	for i := 0; i < flips; i++ {
		write([]string{"one server's text", "the other's"}[i%2])
	}
	write("last")
	if fi, _ := os.Stat(vs.timelinePath()); fi.Size() < compactMinBytes {
		t.Fatalf("fixture too small to compact: %d bytes", fi.Size())
	}

	dropped, err := vs.Compact()
	if err != nil {
		t.Fatal(err)
	}
	if want := flips - 2; dropped != want {
		t.Errorf("dropped %d versions, want %d", dropped, want)
	}
	hist, err := vs.FileHistory("skill.md")
	if err != nil {
		t.Fatal(err)
	}
	var bodies []string
	for i, h := range hist {
		if h.Seq != i {
			t.Errorf("version %d has seq %d; seq must stay the position", i, h.Seq)
		}
		data, err := vs.Restore("skill.md", h.Seq)
		if err != nil {
			t.Fatal(err)
		}
		bodies = append(bodies, string(data))
	}
	if want := []string{"first", "one server's text", "the other's", "last"}; !reflect.DeepEqual(bodies, want) {
		t.Errorf("history after compaction = %q, want %q", bodies, want)
	}
	if n, err := vs.Compact(); err != nil || n != 0 {
		t.Errorf("second Compact = %d, %v; want 0, nil", n, err)
	}
	write("after")
	if n, _ := vs.Len(); n != 5 {
		t.Errorf("Len after the next version = %d, want 5", n)
	}
	if data, err := vs.Restore("skill.md", 4); err != nil || string(data) != "after" {
		t.Errorf("Restore(4) = %q, %v; want the version recorded after compaction", data, err)
	}
}
