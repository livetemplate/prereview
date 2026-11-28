//go:build browser

package e2e

import (
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
)

// siteAnswers reports whether something answers on port.
func siteUp(port int) bool {
	c := http.Client{Timeout: 500 * time.Millisecond}
	resp, err := c.Get(fmt.Sprintf("http://127.0.0.1:%d/", port))
	if err != nil {
		return false
	}
	resp.Body.Close()
	return true
}

// stopPrereview ends the server the way Ctrl-C does and waits for it.
func stopPrereview(t *testing.T, p *runningPrereview) {
	t.Helper()
	_ = p.cmd.Process.Signal(syscall.SIGTERM)
	done := make(chan struct{})
	go func() { _ = p.cmd.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(15 * time.Second):
		t.Fatal("prereview didn't stop")
	}
}

// TestE2E_SiteRunNeedsTrust: #299. .prereview.yml's run: commands start only
// after Run in the page; the trust holds for the next launch of the same
// commands, a changed command asks again, and ending the review stops the site.
func TestE2E_SiteRunNeedsTrust(t *testing.T) {
	py, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 not found; it plays the repo's dev server")
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close()

	repo := setupFixtureRepo(t)
	if err := os.WriteFile(filepath.Join(repo, "index.html"), []byte("<!doctype html><h1>STARTED SITE</h1>"), 0o644); err != nil {
		t.Fatal(err)
	}
	writeCfg := func(extra string) {
		cfg := fmt.Sprintf("external:\n  url: http://127.0.0.1:%d\n  run:\n    - %s -m http.server --bind 127.0.0.1 %d%s\n", port, py, port, extra)
		if err := os.WriteFile(filepath.Join(repo, ".prereview.yml"), []byte(cfg), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	writeCfg("")

	// First launch: the page asks, and nothing runs until Run.
	p := bootChromeAgainstRepo(t, repo, 1280, 900, "--agent")
	diag := captureDiag(t, p)
	p.waitReadyAt(1280, 900)
	waitJSDiag(t, p, `!!document.querySelector('.site-run-prompt button[name="trustSiteRun"]')`, "the page asks before running the commands", diag)
	time.Sleep(1500 * time.Millisecond)
	if siteUp(port) {
		t.Fatalf("the site started before Run%s", diag())
	}
	if err := chromedp.Run(p.ctx, chromedp.Click(`.site-run-prompt button[name="trustSiteRun"]`, chromedp.ByQuery)); err != nil {
		t.Fatalf("tap Run: %v%s", err, diag())
	}
	waitJSDiag(t, p, `!document.querySelector('.site-run-prompt') && !!document.querySelector('button.live-toggle')`, "Run starts the site and Live attaches", diag)
	stopPrereview(t, p)
	for deadline := time.Now().Add(5 * time.Second); siteUp(port) && time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
	}
	if siteUp(port) {
		t.Fatalf("the site still runs after the review ended")
	}

	// Second launch, same commands: trusted, so they run without asking.
	p2 := bootChromeAgainstRepo(t, repo, 1280, 900, "--agent")
	diag2 := captureDiag(t, p2)
	p2.waitReadyAt(1280, 900)
	waitJSDiag(t, p2, `!!document.querySelector('button.live-toggle')`, "a trusted run starts without asking", diag2)
	if n := evalInt(t, p2, `document.querySelectorAll('.site-run-prompt').length`); n != 0 {
		t.Errorf("asked again for trusted commands%s", diag2())
	}
	stopPrereview(t, p2)

	// A changed command asks again.
	writeCfg(" --directory .")
	p3 := bootChromeAgainstRepo(t, repo, 1280, 900, "--agent")
	diag3 := captureDiag(t, p3)
	p3.waitReadyAt(1280, 900)
	waitJSDiag(t, p3, `!!document.querySelector('.site-run-prompt')`, "a changed command asks again", diag3)
}
