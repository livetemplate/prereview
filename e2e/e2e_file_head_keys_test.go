//go:build browser

package e2e

import (
	"testing"
	"time"

	"github.com/chromedp/chromedp"
)

// TestE2E_FileHeadKeysAndBadges: v switches Markdown between Preview and Raw;
// a new file's Diff is greyed out with its reason, and d leaves it alone; the
// header shows the file's status badge, not a "file added" note.
func TestE2E_FileHeadKeysAndBadges(t *testing.T) {
	dir := t.TempDir()
	runCmd(t, dir, "git", "init", "-q", "-b", "main")
	runCmd(t, dir, "git", "config", "user.email", "test@example.com")
	runCmd(t, dir, "git", "config", "user.name", "Test")
	runCmd(t, dir, "git", "config", "commit.gpgsign", "false")
	mustWrite(t, dir, "old.go", "package old\n")
	runCmd(t, dir, "git", "add", "-A")
	runCmd(t, dir, "git", "commit", "-q", "-m", "seed")
	mustWrite(t, dir, "old.go", "package old\n\nvar X = 1\n")
	mustWrite(t, dir, "notes.md", "# Notes\n\nSome text.\n")
	p := bootChromeAgainstRepo(t, dir, 1280, 800)
	diag := captureDiag(t, p)
	p.waitReady()

	// v: Preview ⇄ Raw.
	p.clickFile("notes.md")
	waitJSDiag(t, p, `!!document.querySelector('.md-view')`, "notes.md previews", diag)
	if err := chromedp.Run(p.ctx, chromedp.KeyEvent("v")); err != nil {
		t.Fatal(err)
	}
	waitJSDiag(t, p, `!document.querySelector('.md-view') && !!document.querySelector('.code')`, "v shows Raw", diag)
	if err := chromedp.Run(p.ctx, chromedp.KeyEvent("v")); err != nil {
		t.Fatal(err)
	}
	waitJSDiag(t, p, `!!document.querySelector('.md-view')`, "v shows Preview again", diag)

	// A new file: Diff greyed out, d does nothing.
	if err := chromedp.Run(p.ctx, chromedp.KeyEvent("v")); err != nil { // to Raw, which has a diff to mark
		t.Fatal(err)
	}
	waitJSDiag(t, p, `!!document.querySelector('.code')`, "notes.md in Raw", diag)
	diffBtn := `header.file-head button[name="toggleFileView"]`
	waitJSDiag(t, p, `document.querySelector('`+diffBtn+`').disabled && /new file/.test(document.querySelector('`+diffBtn+`').closest('form').title)`, "Diff is greyed out on a new file, saying why", diag)
	pressed := evalStr(t, p, `document.querySelector('`+diffBtn+`').getAttribute('aria-pressed')`)
	if err := chromedp.Run(p.ctx, chromedp.KeyEvent("d"), chromedp.Sleep(400*time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	if got := evalStr(t, p, `document.querySelector('`+diffBtn+`').getAttribute('aria-pressed')`); got != pressed {
		t.Errorf("d changed Diff on a new file (%s → %s)%s", pressed, got, diag())
	}

	// A changed file: Diff works.
	p.clickFile("old.go")
	waitJSDiag(t, p, `!document.querySelector('`+diffBtn+`').disabled`, "Diff works on a changed file", diag)

	// The status badge stands in for the note (shown with the name in Focus).
	p.clickFile("notes.md")
	if err := chromedp.Run(p.ctx, chromedp.KeyEvent(".")); err != nil {
		t.Fatal(err)
	}
	waitJSDiag(t, p, `(() => { const n = document.querySelector('header.file-head .file-head-name'); return n.checkVisibility() && !!n.querySelector('.status-badge.A, .status-badge.\\?') && !/file added/.test(n.textContent); })()`, "the header shows the status badge, not 'file added'", diag)
}
