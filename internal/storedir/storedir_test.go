package storedir

import (
	"os"
	"path/filepath"
	"testing"
)

func TestStoreDir_UsesExistingPrereview(t *testing.T) {
	root := t.TempDir()
	if got := In(root); got != Name {
		t.Fatalf("a repository with neither folder gets %q, want %q", got, Name)
	}
	if err := os.Mkdir(filepath.Join(root, Old), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := In(root); got != Old {
		t.Fatalf("a repository with only .prereview gets %q, want %q", got, Old)
	}
	if Both(root) {
		t.Fatal("Both with one folder")
	}
	if err := os.Mkdir(filepath.Join(root, Name), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := In(root); got != Name || !Both(root) {
		t.Fatalf("with both folders In = %q, Both = %v; want %q, true", got, Both(root), Name)
	}
}

func TestStoreDir_Is(t *testing.T) {
	for seg, want := range map[string]bool{".handcar": true, ".prereview": true, ".prereviewrc": false, ".git": false} {
		if Is(seg) != want {
			t.Errorf("Is(%q) = %v", seg, !want)
		}
	}
}
