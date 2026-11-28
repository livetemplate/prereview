//go:build browser

package e2e

import (
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// requirePython returns python3's path, or skips: it plays the repo's dev
// server.
func requirePython(t *testing.T) string {
	t.Helper()
	py, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 not found; it plays the repo's dev server")
	}
	return py
}

// waitText waits up to 10s for src() to contain want.
func waitText(src func() string, want string) {
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline) && !strings.Contains(src(), want); time.Sleep(100 * time.Millisecond) {
	}
}

// serveFromRepo starts a static site whose working directory is dir, as a dev
// server run from the repo would be, and waits until it answers.
func serveFromRepo(t *testing.T, dir string) int {
	t.Helper()
	py := requirePython(t)
	port := freePort(t)
	cmd := exec.Command(py, "-m", "http.server", "--bind", "127.0.0.1", fmt.Sprint(port))
	cmd.Dir = dir
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		if resp, err := http.Get(fmt.Sprintf("http://127.0.0.1:%d/", port)); err == nil {
			resp.Body.Close()
			return port
		}
	}
	t.Fatal("the repo's site didn't start")
	return 0
}

// TestE2E_SiteRunningFound: #299. With no .prereview.yml, a site already
// running from inside the repo joins the review without --external.
func TestE2E_SiteRunningFound(t *testing.T) {
	repo := setupFixtureRepo(t)
	if err := os.WriteFile(filepath.Join(repo, "index.html"), []byte("<!doctype html><h1>RUNNING SITE</h1>"), 0o644); err != nil {
		t.Fatal(err)
	}
	serveFromRepo(t, repo)
	p := bootChromeAgainstRepo(t, repo, 1280, 900, "--agent")
	diag := captureDiag(t, p)
	p.waitReadyAt(1280, 900)
	waitJSDiag(t, p, `!!document.querySelector('button.live-toggle')`, "the running site joins the review", diag)
}

// TestE2E_TwoSitesRunningNeedADeclaration: two sites running from the repo
// (a site and its API, say) leave the review on the files, and stderr names
// both and says to declare one.
func TestE2E_TwoSitesRunningNeedADeclaration(t *testing.T) {
	repo := setupFixtureRepo(t)
	if err := os.WriteFile(filepath.Join(repo, "index.html"), []byte("<!doctype html><h1>SITE</h1>"), 0o644); err != nil {
		t.Fatal(err)
	}
	a, b := serveFromRepo(t, repo), serveFromRepo(t, repo)
	p := bootChromeAgainstRepo(t, repo, 1280, 900, "--agent")
	diag := captureDiag(t, p)
	p.waitReadyAt(1280, 900)
	waitText(p.stderr.String, "several sites are running")
	if s := p.stderr.String(); !strings.Contains(s, "several sites are running") || !strings.Contains(s, fmt.Sprint(a)) || !strings.Contains(s, fmt.Sprint(b)) {
		t.Errorf("stderr should name both sites (%d, %d) and ask for a declaration%s", a, b, diag())
	}
	if n := evalInt(t, p, `document.querySelectorAll('button.live-toggle').length`); n != 0 {
		t.Errorf("with two sites running, Live shouldn't guess one%s", diag())
	}
}
