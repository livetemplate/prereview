//go:build browser

package e2e

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
)

// TestE2E_SiteDeclaredAttaches: #299. A repo that declares its site in
// .prereview.yml gets the live site without --external. When the site starts
// after the review, the open tab gains the Live toggle without a reload, on the
// same link, and the framed site loads through the proxy.
func TestE2E_SiteDeclaredAttaches(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close() // free until the site starts

	repo := setupFixtureRepo(t)
	if err := os.WriteFile(filepath.Join(repo, ".prereview.yml"), []byte(fmt.Sprintf("external:\n  url: http://127.0.0.1:%d\n", port)), 0o644); err != nil {
		t.Fatal(err)
	}
	out := newBytesBuf()
	p := bootChromeAgainstRepoStdout(t, repo, 1280, 900, func(r io.ReadCloser) { _, _ = io.Copy(out, r) }, "--agent")
	diag := captureDiag(t, p)
	p.waitReadyAt(1280, 900)
	if n := evalInt(t, p, `document.querySelectorAll('button.live-toggle').length`); n != 0 {
		t.Fatalf("Live shows before the site is up%s", diag())
	}
	if err := chromedp.Run(p.ctx, chromedp.Evaluate(`window.__sameTab = 1`, nil)); err != nil {
		t.Fatal(err)
	}

	// The site comes up after the review.
	siteLn, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		t.Fatalf("start the site: %v", err)
	}
	site := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<!doctype html><h1>DECLARED SITE</h1>`))
	})}
	go func() { _ = site.Serve(siteLn) }()
	t.Cleanup(func() { _ = site.Close() })

	waitJSDiag(t, p, `!!document.querySelector('button.live-toggle')`, "the Live toggle appears once the site answers", diag)
	if n := evalInt(t, p, `window.__sameTab || 0`); n != 1 {
		t.Errorf("the tab reloaded to show Live%s", diag())
	}
	pickSurface(t, p, true, diag)
	waitFramedPage(t, p, "/", diag)
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) && !strings.Contains(out.String(), "PROXY http") {
		time.Sleep(100 * time.Millisecond)
	}
	if !strings.Contains(out.String(), "PROXY http") {
		t.Errorf("no PROXY line on stdout once the site attached%s", diag())
	}
}

// TestE2E_NoExternalKeepsFilesOnly: --no-external leaves out a declared site
// that is already running.
func TestE2E_NoExternalKeepsFilesOnly(t *testing.T) {
	app := newLiveApp(t)
	repo := setupFixtureRepo(t)
	if err := os.WriteFile(filepath.Join(repo, ".prereview.yml"), []byte("external:\n  url: "+app.srv.URL+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	p := bootChromeAgainstRepo(t, repo, 1280, 900, "--agent", "--no-external")
	diag := captureDiag(t, p)
	p.waitReadyAt(1280, 900)
	time.Sleep(3 * time.Second) // longer than the site poll, so an attach would have happened
	if n := evalInt(t, p, `document.querySelectorAll('button.live-toggle').length`); n != 0 {
		t.Errorf("--no-external still added the live site%s", diag())
	}
}
