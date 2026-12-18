package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// The Claude Code plugin is installed as the plugin/ folder alone, so it holds
// copies of the skill and of install.sh. A copy that differs is a plugin whose
// skill describes another program than the one its launcher downloads.
func TestPluginSkillMatches(t *testing.T) {
	for src, dst := range map[string]string{
		"skill/SKILL.md":     "plugin/skills/handcar/SKILL.md",
		"skill/reference.md": "plugin/skills/handcar/reference.md",
		"install.sh":         "plugin/bin/install.sh",
	} {
		want, err := os.ReadFile(src)
		if err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(dst)
		if err != nil {
			t.Errorf("%s is missing: run `make plugin` (%v)", dst, err)
			continue
		}
		if !bytes.Equal(want, got) {
			t.Errorf("%s differs from %s: run `make plugin`", dst, src)
		}
	}
}

// The marketplace file, the manifest and VERSION name one plugin and one
// release: the launcher downloads VERSION, and Claude Code offers an update
// when the manifest's version changes, so the two must move together.
func TestPluginManifest(t *testing.T) {
	var market struct {
		Name    string
		Plugins []struct{ Name, Source string }
	}
	readJSON(t, ".claude-plugin/marketplace.json", &market)
	if market.Name != "handcar" || len(market.Plugins) != 1 || market.Plugins[0].Name != "handcar" || market.Plugins[0].Source != "./plugin" {
		t.Errorf("marketplace.json = %+v, want the one plugin handcar at ./plugin (the README's install lines name handcar@handcar)", market)
	}
	var manifest struct{ Name, Version string }
	readJSON(t, "plugin/.claude-plugin/plugin.json", &manifest)
	if manifest.Name != "handcar" {
		t.Errorf("plugin.json name = %q, want handcar", manifest.Name)
	}
	version, err := os.ReadFile("plugin/VERSION")
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(string(version)); got != "v"+manifest.Version {
		t.Errorf("plugin/VERSION is %q and plugin.json's version is %q: release.sh writes both", got, manifest.Version)
	}
	if info, err := os.Stat("plugin/bin/handcar"); err != nil || (runtime.GOOS != "windows" && info.Mode()&0o111 == 0) {
		t.Errorf("plugin/bin/handcar must exist and be executable (err=%v)", err)
	}
}

func readJSON(t *testing.T, path string, v any) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, v); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
}

// The launcher, against a release in a local folder: it downloads the release
// VERSION names and no other, keeps it, starts it with the caller's arguments,
// and runs nothing when the archive does not match its checksum.
func TestPluginLauncher(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the launcher is a POSIX shell script; on Windows it runs under Git Bash")
	}
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("no sh")
	}
	const tag = "v9.9.9"
	if runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64" {
		t.Skipf("no release is built for %s", runtime.GOARCH)
	}
	archive := fmt.Sprintf("handcar_9.9.9_%s_%s.tar.gz", runtime.GOOS, runtime.GOARCH)

	// A plugin folder as Claude Code installs it, naming the test's release.
	plugin := filepath.Join(t.TempDir(), "plugin")
	for _, f := range []string{"bin/handcar", "bin/install.sh"} {
		b, err := os.ReadFile(filepath.Join("plugin", f))
		if err != nil {
			t.Fatal(err)
		}
		mustWriteFile(t, filepath.Join(plugin, f), b)
		if err := os.Chmod(filepath.Join(plugin, f), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	mustWriteFile(t, filepath.Join(plugin, "VERSION"), []byte(tag+"\n"))

	// The release: a program that prints its arguments, and its checksum, or
	// the checksum of other bytes.
	release := func(t *testing.T, wrongSum bool) string {
		dir := t.TempDir()
		tgz := tarGz(t, "handcar", []byte("#!/bin/sh\necho \"fake handcar: $*\"\n"))
		sum := sha256.Sum256(tgz)
		if wrongSum {
			sum = sha256.Sum256(append(tgz, 'x'))
		}
		mustWriteFile(t, filepath.Join(dir, archive), tgz)
		mustWriteFile(t, filepath.Join(dir, "checksums.txt"), []byte(fmt.Sprintf("%x  %s\n", sum, archive)))
		return dir
	}
	launch := func(home, mirror string, args ...string) (string, error) {
		cmd := exec.Command(filepath.Join(plugin, "bin", "handcar"), args...)
		cmd.Env = append(os.Environ(), "HANDCAR_PLUGIN_HOME="+home, "HANDCAR_BASE_URL="+mirror, "HANDCAR_VERSION=v0.0.1", "HANDCAR_INSTALL_DIR=")
		out, err := cmd.CombinedOutput()
		return string(out), err
	}

	t.Run("downloads the named release once and passes the arguments on", func(t *testing.T) {
		home := t.TempDir()
		mirror := release(t, false)
		out, err := launch(home, mirror, "--agent", "my doc.md")
		if err != nil || !strings.Contains(out, "fake handcar: --agent my doc.md") {
			t.Fatalf("first call: err=%v\n%s", err, out)
		}
		if _, err := os.Stat(filepath.Join(home, tag, "handcar")); err != nil {
			t.Fatalf("the program is not kept under %s: %v", tag, err)
		}
		// The second call has no release to download from, and needs none.
		out, err = launch(home, filepath.Join(home, "gone"), "--version")
		if err != nil || strings.TrimSpace(out) != "fake handcar: --version" {
			t.Fatalf("second call: err=%v\n%s", err, out)
		}
		leftovers, _ := filepath.Glob(filepath.Join(home, ".*"))
		if len(leftovers) > 0 {
			t.Errorf("the launcher left staging files behind: %v", leftovers)
		}
	})

	t.Run("runs nothing when the checksum differs", func(t *testing.T) {
		home := t.TempDir()
		mirror := release(t, true)
		out, err := launch(home, mirror, "--version")
		if err == nil {
			t.Fatalf("the launcher exited 0 on a changed archive\n%s", out)
		}
		if strings.Contains(out, "fake handcar") {
			t.Errorf("the launcher ran a program whose checksum differs\n%s", out)
		}
		if !strings.Contains(out, "checksum mismatch") {
			t.Errorf("the failure does not say why\n%s", out)
		}
		if entries, _ := os.ReadDir(home); len(entries) > 0 {
			t.Errorf("the launcher kept files after a failed download: %v", entries)
		}
	})
}

func tarGz(t *testing.T, name string, body []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: int64(len(body))}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(body); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}
