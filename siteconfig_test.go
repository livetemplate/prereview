package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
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
