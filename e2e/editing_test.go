//go:build browser

package e2e

// #304 Editing mode: the open file as an editor. These drive the real page with
// real key events and read the file on disk, which is where a direct edit goes.

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"
)

const editFixture = "package edited\n\nfunc Hello() string {\n\treturn \"hello world\"\n}\n"

// editCaretJS puts the caret in line i (0-based) of the editor at column col.
const editCaretJS = `((i, col) => {
	const host = document.querySelector('.code.editing');
	const c = host.querySelectorAll(':scope > .line-row')[i].querySelector('.content');
	const w = document.createTreeWalker(c, NodeFilter.SHOW_TEXT);
	let n, left = col, target = [c, 0];
	while ((n = w.nextNode())) { target = [n, Math.min(left, n.length)]; if (left <= n.length) break; left -= n.length; }
	host.focus();
	const r = document.createRange(); r.setStart(target[0], target[1]); r.collapse(true);
	const s = getSelection(); s.removeAllRanges(); s.addRange(r);
	return true;
})`

const editLinesJS = `Array.from(document.querySelectorAll('.code.editing > .line-row')).map(r => r.querySelector('.content').textContent)`

type editSession struct {
	*runningPrereview
	diag func() string
	file string
}

func openEditor(t *testing.T, w, h int) *editSession {
	t.Helper()
	p := bootChromeAgainstPrereview(t, w, h)
	diag := captureDiag(t, p)
	p.waitReady()
	p.clickFile("edited.go")
	p.viewAction("toggleEditing")
	ctx, cancel := context.WithTimeout(p.ctx, 10*time.Second)
	defer cancel()
	if err := chromedp.Run(ctx, chromedp.WaitVisible(`.code.editing > .line-row`, chromedp.ByQuery)); err != nil {
		t.Fatalf("edit view did not open: %v%s", err, diag())
	}
	return &editSession{runningPrereview: p, diag: diag, file: filepath.Join(p.repo, "edited.go")}
}

func (s *editSession) run(what string, actions ...chromedp.Action) {
	s.t.Helper()
	ctx, cancel := context.WithTimeout(s.ctx, 15*time.Second)
	defer cancel()
	if err := chromedp.Run(ctx, actions...); err != nil {
		s.t.Fatalf("%s: %v%s", what, err, s.diag())
	}
}

func (s *editSession) caret(line, col int) chromedp.Action {
	return chromedp.Evaluate(fmt.Sprintf("%s(%d, %d)", editCaretJS, line, col), new(bool))
}

func (s *editSession) lines() []string {
	s.t.Helper()
	var out []string
	s.run("read editor lines", chromedp.Evaluate(editLinesJS, &out))
	return out
}

// waitDisk waits for the file on disk to equal want, and for the editor to
// show the same text: the two must never part.
func (s *editSession) waitDisk(want string) {
	s.t.Helper()
	var got []byte
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(25 * time.Millisecond) {
		got, _ = os.ReadFile(s.file)
		if string(got) == want {
			break
		}
	}
	if string(got) != want {
		s.t.Fatalf("disk file:\n got %q\nwant %q%s", got, want, s.diag())
	}
	if shown := strings.Join(s.lines(), "\n") + "\n"; shown != want {
		s.t.Fatalf("editor text differs from the disk file:\n editor %q\n   disk %q%s", shown, want, s.diag())
	}
}

func TestE2E_EditTypeAndSave(t *testing.T) {
	s := openEditor(t, 1200, 800)
	s.run("type a word", s.caret(3, len("\treturn \"hello")), chromedp.KeyEvent(" big"))
	s.waitDisk(strings.Replace(editFixture, "hello world", "hello big world", 1))

	// The server highlights the line and sends it back; the caret stays where
	// the typing left it, so the next key lands right after "big".
	s.run("wait for the highlighted row", chromedp.Sleep(400*time.Millisecond), chromedp.KeyEvent("!"))
	s.waitDisk(strings.Replace(editFixture, "hello world", "hello big! world", 1))
	var spans int
	s.run("count highlight spans", chromedp.Evaluate(`document.querySelectorAll('.code.editing > .line-row')[3].querySelectorAll('.content span').length`, &spans))
	if spans == 0 {
		t.Fatalf("the edited line has no highlighting after the server reply%s", s.diag())
	}
}

func TestE2E_EditEnterBackspace(t *testing.T) {
	s := openEditor(t, 1200, 800)
	s.run("Enter mid-line", s.caret(2, len("func Hello()")), chromedp.KeyEvent(kb.Enter))
	s.waitDisk(strings.Replace(editFixture, "func Hello() string {", "func Hello()\n string {", 1))
	// Typing goes into the new line, at its start.
	s.run("type in the new line", chromedp.KeyEvent("//"))
	s.waitDisk(strings.Replace(editFixture, "func Hello() string {", "func Hello()\n// string {", 1))

	// A CSS counter draws the numbers, so no row carries its number in markup
	// and a new line renumbers the rest for free. Script cannot read a counter's
	// value; assert the rule that produces it on every row.
	var numbered bool
	s.run("gutter numbers", chromedp.Evaluate(`(() => {
		const rows = Array.from(document.querySelectorAll('.code.editing > .line-row'));
		return rows.length === 6 && rows.every(r =>
			getComputedStyle(r).counterIncrement === 'edit-line 1' &&
			getComputedStyle(r.querySelector('.gutter'), '::before').content === 'counter(edit-line)' &&
			!r.hasAttribute('data-line'));
	})()`, &numbered))
	if !numbered {
		t.Fatalf("rows are not numbered by the edit-line counter%s", s.diag())
	}
	if shot := os.Getenv("EDIT_SHOT"); shot != "" {
		var png []byte
		s.run("screenshot", chromedp.CaptureScreenshot(&png))
		_ = os.WriteFile(shot, png, 0o644)
	}

	s.run("Backspace joins the lines again", chromedp.KeyEvent(kb.Backspace), chromedp.KeyEvent(kb.Backspace), chromedp.KeyEvent(kb.Backspace))
	s.waitDisk(editFixture)
	if n := len(s.lines()); n != 5 {
		t.Fatalf("want 5 lines after the join, got %d%s", n, s.diag())
	}
}

// On a phone the file header's view controls live in the ⋯ menu, so Edit must
// be there too, and the editor text must be 16px or iOS zooms the page on focus.
func TestE2E_EditPhoneMenu(t *testing.T) {
	p := bootChromeAgainstPrereview(t, 390, 844)
	diag := captureDiag(t, p)
	p.waitReadyAt(390, 844)
	p.clickFile("edited.go")
	s := &editSession{runningPrereview: p, diag: diag, file: filepath.Join(p.repo, "edited.go")}
	var headerShown bool
	s.run("open the editor from the menu",
		chromedp.Evaluate(`(() => { const b = document.querySelector('.file-head-view button[name="toggleEditing"]'); return !!b && b.getClientRects().length > 0; })()`, &headerShown),
		chromedp.Evaluate(`document.querySelector('button.menu-edit').click()`, nil),
		chromedp.WaitVisible(`.code.editing > .line-row`, chromedp.ByQuery),
	)
	if headerShown {
		t.Logf("the header Edit button also shows at 390px")
	}
	var overflow bool
	s.run("type", s.caret(3, len("\treturn \"hello")), chromedp.KeyEvent(" big"),
		chromedp.Evaluate(`document.documentElement.scrollWidth > innerWidth`, &overflow))
	s.waitDisk(strings.Replace(editFixture, "hello world", "hello big world", 1))
	if overflow {
		t.Fatalf("the page scrolls sideways in Editing mode at 390px%s", diag())
	}
	var checked string
	s.run("menu item state", chromedp.Evaluate(`document.querySelector('button.menu-edit').getAttribute('aria-checked')`, &checked))
	if checked != "true" {
		t.Fatalf("menu Edit item aria-checked=%q in Editing mode%s", checked, diag())
	}
}
