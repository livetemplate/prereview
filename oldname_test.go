package main

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// TestRunAsPrereview_LinksHandcar: run under the old name, the notice goes to
// stderr only, and a prereview binary gets a handcar beside it once.
func TestRunAsPrereview_LinksHandcar(t *testing.T) {
	var stderr bytes.Buffer
	runAsOldName("/usr/local/bin/handcar", &stderr)
	if stderr.Len() != 0 {
		t.Fatalf("run as handcar printed %q", stderr.String())
	}
	runAsOldName("/usr/local/bin/prereview", &stderr)
	if !strings.Contains(stderr.String(), "run `handcar` instead") {
		t.Fatalf("run as prereview printed %q", stderr.String())
	}

	dir := t.TempDir()
	exe := filepath.Join(dir, "prereview")
	if err := os.WriteFile(exe, []byte("binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	made, err := addNewName(exe)
	if err != nil || made != filepath.Join(dir, "handcar") {
		t.Fatalf("addNewName = %q, %v", made, err)
	}
	if b, err := os.ReadFile(made); err != nil || string(b) != "binary" {
		t.Fatalf("handcar holds %q (%v), want the same binary", b, err)
	}
	if again, err := addNewName(exe); err != nil || again != "" {
		t.Fatalf("second run made %q (%v), want nothing", again, err)
	}
}

func TestReviewVerb(t *testing.T) {
	for _, tc := range []struct{ in, want []string }{
		{[]string{"handcar", "review", "docs"}, []string{"handcar", "docs"}},
		{[]string{"handcar", "review"}, []string{"handcar"}},
		{[]string{"handcar", "docs"}, []string{"handcar", "docs"}},
		{[]string{"handcar"}, []string{"handcar"}},
	} {
		if got := reviewVerb(slices.Clone(tc.in)); !slices.Equal(got, tc.want) {
			t.Errorf("reviewVerb(%v) = %v, want %v", tc.in, got, tc.want)
		}
	}
}
