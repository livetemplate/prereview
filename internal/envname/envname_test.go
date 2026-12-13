package envname

import (
	"slices"
	"testing"
)

func TestEnvName_Fallback(t *testing.T) {
	t.Setenv("HANDCAR_X", "")
	t.Setenv("PREREVIEW_X", "old")
	if got := Get("X"); got != "old" {
		t.Fatalf("with only the old name set, Get = %q, want old", got)
	}
	t.Setenv("HANDCAR_X", "new")
	if got := Get("X"); got != "new" {
		t.Fatalf("with both set, Get = %q, want new", got)
	}
}

func TestEnvName_Pairs(t *testing.T) {
	got := Pairs("BRANCH", "b")
	if !slices.Equal(got, []string{"HANDCAR_BRANCH=b", "PREREVIEW_BRANCH=b"}) {
		t.Fatalf("Pairs = %v", got)
	}
}
