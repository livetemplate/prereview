package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/livetemplate/handcar/internal/review"
	"github.com/livetemplate/handcar/internal/storedir"
)

// TestLoadSiteConfig: #299. .prereview.yml declares the live site; a missing
// file or one with no url declares none, and a url off this machine is refused,
// so a checked-in file can't point the review at someone else's site.
func TestLoadSiteConfig(t *testing.T) {
	for _, tc := range []struct {
		name, file string
		ok         bool
		errHas     string
	}{
		{"no file", "", false, ""},
		{"no url", "external:\n  ready: /\n", false, ""},
		{"loopback", "external:\n  url: http://127.0.0.1:8084\n  ready: /health\n", true, ""},
		{"localhost", "external:\n  url: http://localhost:3000\n", true, ""},
		{"a remote host", "external:\n  url: https://example.com\n", false, "must be on this machine"},
		{"not http", "external:\n  url: ftp://127.0.0.1\n", false, siteConfigName},
		{"bad yaml", "external: [\n", false, siteConfigName},
		{"ready is a URL", "external:\n  url: http://127.0.0.1:8084\n  ready: https://evil.example/\n", false, "must be a path"},
		{"ready is //host", "external:\n  url: http://127.0.0.1:8084\n  ready: //evil.example/x\n", false, "must be a path"},
	} {
		repo := t.TempDir()
		if tc.file != "" {
			if err := os.WriteFile(filepath.Join(repo, siteConfigName), []byte(tc.file), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		site, err := loadSiteConfig(repo)
		if ok := site != nil; ok != tc.ok {
			t.Errorf("%s: ok = %v, want %v (err %v)", tc.name, ok, tc.ok, err)
		}
		if tc.errHas != "" && (err == nil || !strings.Contains(err.Error(), tc.errHas)) {
			t.Errorf("%s: err = %v, want it to mention %q", tc.name, err, tc.errHas)
		}
		if tc.errHas == "" && err != nil {
			t.Errorf("%s: unexpected err %v", tc.name, err)
		}
		if site != nil && (site.target == nil || site.probe == nil || site.probe.Host != site.target.Host) {
			t.Errorf("%s: the probe must go to the site's own host: %+v", tc.name, site)
		}
	}
}

// TestSiteConfig_OldName: a repository that still has only .prereview.yml keeps
// its live site; when both files exist, .handcar.yml is the one read.
func TestSiteConfig_OldName(t *testing.T) {
	repo := t.TempDir()
	write := func(name, port string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(repo, name), []byte("external:\n  url: http://127.0.0.1:"+port+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(storedir.OldConfig, "8001")
	if site, err := loadSiteConfig(repo); err != nil || site == nil || site.target.Port() != "8001" {
		t.Fatalf("only .prereview.yml: site %+v, err %v", site, err)
	}
	write(storedir.Config, "8002")
	if site, err := loadSiteConfig(repo); err != nil || site == nil || site.target.Port() != "8002" {
		t.Fatalf("both files: site %+v, err %v; want .handcar.yml's port", site, err)
	}
}

// TestHold_Setting: the two turn timings come from .prereview.yml, and an
// environment value wins over the file.
func TestHold_Setting(t *testing.T) {
	oldHold, oldIdle := review.EditHold, review.AgentIdle
	t.Cleanup(func() { review.EditHold, review.AgentIdle = oldHold, oldIdle })
	write := func(body string) string {
		t.Helper()
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, siteConfigName), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		return dir
	}

	if err := applyTurnTimings(write("edit_hold: 10s\nagent_idle: 2m\n")); err != nil {
		t.Fatal(err)
	}
	if review.EditHold != 10*time.Second || review.AgentIdle != 2*time.Minute {
		t.Fatalf("from the file: hold=%v idle=%v", review.EditHold, review.AgentIdle)
	}

	// The environment is this launch's own choice (main applies it first).
	t.Setenv("PREREVIEW_EDIT_HOLD", "25s")
	review.ApplyAgentTimingEnv()
	if err := applyTurnTimings(write("edit_hold: 10s\nagent_idle: 3m\n")); err != nil {
		t.Fatal(err)
	}
	if review.EditHold != 25*time.Second || review.AgentIdle != 3*time.Minute {
		t.Fatalf("with the env set: hold=%v idle=%v", review.EditHold, review.AgentIdle)
	}

	// A value that is no duration is named and skipped; the other still applies.
	t.Setenv("PREREVIEW_EDIT_HOLD", "")
	err := applyTurnTimings(write("edit_hold: soon\nagent_idle: 45s\n"))
	if err == nil || !strings.Contains(err.Error(), "edit_hold") || review.AgentIdle != 45*time.Second || review.EditHold != 25*time.Second {
		t.Fatalf("bad value: err=%v hold=%v idle=%v", err, review.EditHold, review.AgentIdle)
	}
	// No file, and a file with only a site: nothing changes, no error.
	if err := applyTurnTimings(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	if err := applyTurnTimings(write("external:\n  url: http://127.0.0.1:3000\n")); err != nil || review.AgentIdle != 45*time.Second {
		t.Fatalf("site-only file: err=%v idle=%v", err, review.AgentIdle)
	}
}
