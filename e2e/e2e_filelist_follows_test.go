//go:build browser

package e2e

import (
	"fmt"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
)

// rowInView reports whether path's row is inside the file list's visible area.
func rowInView(t *testing.T, p *runningPrereview, path string) bool {
	t.Helper()
	return evalInt(t, p, fmt.Sprintf(`(() => {
	  const row = document.querySelector('#files-drawer button[name="selectFile"][title=%q]');
	  const box = document.querySelector('#files-drawer .drawer-body');
	  if (!row || !box) return 0;
	  const r = row.getBoundingClientRect(), b = box.getBoundingClientRect();
	  return r.top >= b.top - 1 && r.bottom <= b.bottom + 1 ? 1 : 0;
	})()`, path)) == 1
}

// TestE2E_FileListFollowsOpenFile: the file list scrolls to the open file when
// it opens other than by a tap in the list: on page load (a deep link or a
// reload) and with the previous/next keys.
func TestE2E_FileListFollowsOpenFile(t *testing.T) {
	dir := t.TempDir()
	runCmd(t, dir, "git", "init", "-q", "-b", "main")
	runCmd(t, dir, "git", "config", "user.email", "test@example.com")
	runCmd(t, dir, "git", "config", "user.name", "Test")
	runCmd(t, dir, "git", "config", "commit.gpgsign", "false")
	mustWrite(t, dir, "x.txt", "x\n")
	runCmd(t, dir, "git", "add", "-A")
	runCmd(t, dir, "git", "commit", "-q", "-m", "seed")
	for i := 0; i < 40; i++ {
		mustWrite(t, dir, fmt.Sprintf("f%02d.go", i), "package f\n")
	}
	p := bootChromeAgainstRepo(t, dir, 1280, 700)
	diag := captureDiag(t, p)
	p.waitReady()

	settle := func(nav chromedp.Action) {
		t.Helper()
		if err := chromedp.Run(p.ctx, nav,
			chromedp.WaitVisible(`#files-drawer button.file-btn`, chromedp.ByQuery),
			chromedp.Sleep(time.Second)); err != nil {
			t.Fatalf("load: %v%s", err, diag())
		}
	}
	// A deep link to the last file (waitReadyAt would drop the hash).
	settle(chromedp.Navigate(p.url + "#f39.go"))
	waitJSDiag(t, p, `document.querySelector('header.file-head .file-head-name')?.getAttribute('title') === 'f39.go'`, "f39.go open", diag)
	time.Sleep(300 * time.Millisecond)
	if !rowInView(t, p, "f39.go") {
		t.Errorf("after a deep link, the list isn't scrolled to f39.go%s", diag())
	}

	// A reload keeps it in view.
	settle(chromedp.Reload())
	time.Sleep(300 * time.Millisecond)
	if !rowInView(t, p, "f39.go") {
		t.Errorf("after a reload, the list isn't scrolled to f39.go%s", diag())
	}

	// Scroll the list to the top, then step back a file with k.
	if err := chromedp.Run(p.ctx, chromedp.Evaluate(`document.querySelector('#files-drawer .drawer-body').scrollTop = 0`, nil), chromedp.KeyEvent("k")); err != nil {
		t.Fatal(err)
	}
	waitJSDiag(t, p, `document.querySelector('header.file-head .file-head-name')?.getAttribute('title') === 'f38.go'`, "k opens f38.go", diag)
	time.Sleep(300 * time.Millisecond)
	if !rowInView(t, p, "f38.go") {
		t.Errorf("after k, the list isn't scrolled to f38.go%s", diag())
	}
}
