package names

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestEnvName_Fallback(t *testing.T) {
	t.Setenv("HANDCAR_X", "")
	t.Setenv("PREREVIEW_X", "old")
	if got := Env("X"); got != "old" {
		t.Fatalf("with only the old name set, Env = %q, want old", got)
	}
	t.Setenv("HANDCAR_X", "new")
	if got := Env("X"); got != "new" {
		t.Fatalf("with both set, Env = %q, want new", got)
	}
}

func TestEnvPairs(t *testing.T) {
	if got := EnvPairs("BRANCH", "b"); !slices.Equal(got, []string{"HANDCAR_BRANCH=b", "PREREVIEW_BRANCH=b"}) {
		t.Fatalf("EnvPairs = %v", got)
	}
}

func TestStoreDir_UsesExistingPrereview(t *testing.T) {
	root := t.TempDir()
	if got := StoreDirIn(root); got != StoreDir {
		t.Fatalf("a repository with neither folder gets %q, want %q", got, StoreDir)
	}
	mkdir(t, root, OldStoreDir)
	if got := StoreDirIn(root); got != OldStoreDir || BothStoreDirs(root) {
		t.Fatalf("only .prereview: StoreDirIn = %q, Both = %v", got, BothStoreDirs(root))
	}
	mkdir(t, root, StoreDir)
	if got := StoreDirIn(root); got != StoreDir || !BothStoreDirs(root) {
		t.Fatalf("both folders: StoreDirIn = %q, Both = %v", got, BothStoreDirs(root))
	}
}

func TestIsStoreDir(t *testing.T) {
	for seg, want := range map[string]bool{".handcar": true, ".prereview": true, ".prereviewrc": false, ".git": false} {
		if IsStoreDir(seg) != want {
			t.Errorf("IsStoreDir(%q) = %v", seg, !want)
		}
	}
}

func TestUserDir_UsesExistingPrereview(t *testing.T) {
	base := t.TempDir()
	if got := UserDir(base); got != filepath.Join(base, "handcar") {
		t.Fatalf("fresh machine: %q", got)
	}
	mkdir(t, base, "prereview")
	if got := UserDir(base); got != filepath.Join(base, "prereview") {
		t.Fatalf("a machine with a prereview library: %q", got)
	}
}

func mkdir(t *testing.T, root, name string) {
	t.Helper()
	if err := os.Mkdir(filepath.Join(root, name), 0o755); err != nil {
		t.Fatal(err)
	}
}
