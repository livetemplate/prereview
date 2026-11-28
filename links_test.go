package main

import (
	"bufio"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// isolatedEnv points every per-user path at dir, so a test server never reads
// or writes the developer's own library, prefs or agent folders.
func isolatedEnv(dir string) []string {
	return append(os.Environ(),
		"PREREVIEW_LIBRARY_DIR="+filepath.Join(dir, "library"),
		"PREREVIEW_UI_PREFS_PATH="+filepath.Join(dir, "prefs.json"),
		"PREREVIEW_CHECKS_DIR="+filepath.Join(dir, "checks"),
		"PREREVIEW_SCAN_HOME="+filepath.Join(dir, "scan"),
		"PREREVIEW_HOME="+filepath.Join(dir, "home"),
		"PREREVIEW_NO_UPDATE=1",
	)
}

// TestLinksListsTheRunningReview: #292. A running review records the links it
// printed, privately, and `prereview links` prints them back; once the review
// ends, it prints nothing and the record is gone.
func TestLinksListsTheRunningReview(t *testing.T) {
	home := t.TempDir()
	repo := t.TempDir()
	if err := os.WriteFile(filepath.Join(repo, "notes.md"), []byte("# Notes\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	env := isolatedEnv(home)
	srv := exec.Command(prereviewBin(t), "--port", "0", "--host", "127.0.0.1", repo)
	srv.Env = env
	stdout, err := srv.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Process.Kill(); _ = srv.Wait() })

	var ready, store string
	sc := bufio.NewScanner(stdout)
	deadline := time.Now().Add(20 * time.Second)
	for store == "" && time.Now().Before(deadline) && sc.Scan() {
		line := sc.Text()
		if v, ok := strings.CutPrefix(line, "READY "); ok {
			ready = v
		}
		if v, ok := strings.CutPrefix(line, "STORE "); ok {
			store = v
		}
	}
	if ready == "" || store == "" {
		t.Fatalf("server didn't print READY and STORE (ready=%q store=%q)", ready, store)
	}
	go func() { // keep draining, so the server never blocks on stdout
		for sc.Scan() {
		}
	}()

	links := func(args ...string) string {
		t.Helper()
		cmd := exec.Command(prereviewBin(t), append([]string{"links"}, args...)...)
		cmd.Env = env
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("links %v: %v", args, err)
		}
		return string(out)
	}
	if got := links(); !strings.Contains(got, "READY "+ready) {
		t.Fatalf("links = %q, want the READY line %q", got, ready)
	}
	if got := links("--out", store, "--json"); !strings.Contains(got, `"ready": "`+ready+`"`) {
		t.Errorf("links --out --json = %q", got)
	}
	if got := links("--out", t.TempDir()); strings.Contains(got, "READY") {
		t.Errorf("links --out for another store = %q, want nothing", got)
	}
	recs, _ := filepath.Glob(filepath.Join(home, "library", "running", "*.json"))
	if len(recs) != 1 {
		t.Fatalf("records = %v, want one", recs)
	}
	if fi, err := os.Stat(recs[0]); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("record mode = %v (%v), want 0600: it holds the token", fi.Mode().Perm(), err)
	}

	// End the review: the record goes, and links prints nothing.
	_ = srv.Process.Signal(syscall.SIGTERM)
	done := make(chan struct{})
	go func() { _ = srv.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(15 * time.Second):
		t.Fatal("server didn't stop on SIGTERM")
	}
	if got := links(); strings.TrimSpace(got) != "" {
		t.Errorf("links after the review ended = %q, want nothing", got)
	}
	if recs, _ := filepath.Glob(filepath.Join(home, "library", "running", "*.json")); len(recs) != 0 {
		t.Errorf("records left after the review ended: %v", recs)
	}
}
