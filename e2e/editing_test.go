//go:build browser

package e2e

// #304 Editing mode: the open file as an editor. These drive the real page with
// real key events and read the file on disk, which is where a direct edit goes.

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/device"
	"github.com/chromedp/chromedp/kb"

	"github.com/livetemplate/prereview/csv"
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
	// A key the reviewer typed is in the editor before it is on disk. A write the
	// server made itself (a card's button) reaches the editor one render later.
	var shown string
	for end := time.Now().Add(3 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		if shown = strings.Join(s.lines(), "\n") + "\n"; shown == want {
			return
		}
	}
	s.t.Fatalf("editor text differs from the disk file:\n editor %q\n   disk %q%s", shown, want, s.diag())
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
			getComputedStyle(r).contentVisibility === 'visible' && // auto scopes the counter per row in WebKit
			getComputedStyle(r.querySelector('.gutter'), '::before').content === 'counter(edit-line)' &&
			!r.hasAttribute('data-line'));
	})()`, &numbered))
	if !numbered {
		t.Fatalf("rows are not numbered by the edit-line counter%s", s.diag())
	}
	s.run("Backspace joins the lines again", chromedp.KeyEvent(kb.Backspace), chromedp.KeyEvent(kb.Backspace), chromedp.KeyEvent(kb.Backspace))
	s.waitDisk(editFixture)
	if n := len(s.lines()); n != 5 {
		t.Fatalf("want 5 lines after the join, got %d%s", n, s.diag())
	}
}

// On a phone the Edit button sits in the file header, not in the ⋯ menu, and
// the page must not scroll sideways with the editor open.
func TestE2E_EditPhoneHeader(t *testing.T) {
	p := bootChromeAgainstPrereview(t, 390, 844)
	diag := captureDiag(t, p)
	p.waitReadyAt(390, 844)
	p.clickFile("edited.go")
	s := &editSession{runningPrereview: p, diag: diag, file: filepath.Join(p.repo, "edited.go")}
	var btn struct {
		Shown, InMenu bool
		Right, Width  float64
	}
	s.run("find the Edit button", chromedp.Evaluate(`(() => {
		const b = document.querySelector('.file-head-actions button[name="toggleEditing"]');
		const r = b.getBoundingClientRect();
		return {Shown: r.width > 0 && r.height > 0 && b.contains(document.elementFromPoint(r.left + r.width / 2, r.top + r.height / 2)),
			InMenu: !!document.querySelector('.menu-item[name="toggleEditing"]'), Right: r.right, Width: innerWidth};
	})()`, &btn))
	if !btn.Shown || btn.InMenu || btn.Right > btn.Width {
		t.Fatalf("Edit on a phone: shown in the header=%v, in the menu=%v, right edge %.0f of %.0f%s", btn.Shown, btn.InMenu, btn.Right, btn.Width, diag())
	}
	s.run("tap Edit",
		chromedp.Click(`.file-head-actions button[name="toggleEditing"]`, chromedp.ByQuery),
		chromedp.WaitVisible(`.code.editing > .line-row`, chromedp.ByQuery),
	)
	var overflow bool
	s.run("type", s.caret(3, len("\treturn \"hello")), chromedp.KeyEvent(" big"),
		chromedp.Evaluate(`document.documentElement.scrollWidth > innerWidth`, &overflow))
	s.waitDisk(strings.Replace(editFixture, "hello world", "hello big world", 1))
	if overflow {
		t.Fatalf("the page scrolls sideways in Editing mode at 390px%s", diag())
	}
	// On a phone the button is an icon alone; its name is in aria-label.
	var done struct {
		Label, Text string
		Icon        bool
	}
	s.run("button in Editing mode", chromedp.Evaluate(`(() => {
		const b = document.querySelector('.file-head-actions button[name="toggleEditing"]');
		const shown = Array.from(b.querySelectorAll('span, kbd')).filter(e => e.getClientRects().length > 0);
		return {Label: b.getAttribute('aria-label'), Text: shown.map(e => e.textContent).join(''), Icon: !!b.querySelector('svg')};
	})()`, &done))
	if done.Label != "Done editing" || done.Text != "" || !done.Icon {
		t.Fatalf("phone Edit button in Editing mode: aria-label=%q, visible text=%q, icon=%v; want an icon alone%s", done.Label, done.Text, done.Icon, diag())
	}
}

// countEditSendsJS counts the edit actions the page sends from now on.
const countEditSendsJS = `(() => {
	window.__editSends = 0;
	const send = WebSocket.prototype.send;
	WebSocket.prototype.send = function (m) {
		if (typeof m === 'string' && m.includes('"action":"edit"')) window.__editSends++;
		return send.apply(this, arguments);
	};
	return true;
})()`

func TestE2E_EditPasteMultiLine(t *testing.T) {
	s := openEditor(t, 1200, 800)
	pasted := make([]string, 50)
	for i := range pasted {
		pasted[i] = fmt.Sprintf("// pasted line %d", i+1)
	}
	// CDP cannot fill the system clipboard for a real paste, so the test fires
	// the event the browser fires, with the same data.
	paste := fmt.Sprintf(`(() => {
		const dt = new DataTransfer();
		dt.setData('text/plain', %q);
		document.querySelector('.code.editing').dispatchEvent(
			new InputEvent('beforeinput', {inputType: 'insertFromPaste', dataTransfer: dt, cancelable: true, bubbles: true}));
		return true;
	})()`, strings.Join(pasted, "\r\n")+"\n")
	var sends int
	s.run("paste 50 lines", s.caret(1, 0), chromedp.Evaluate(countEditSendsJS, new(bool)), chromedp.Evaluate(paste, new(bool)))
	want := "package edited\n" + strings.Join(pasted, "\n") + "\n\nfunc Hello() string {\n\treturn \"hello world\"\n}\n"
	s.waitDisk(want)
	s.run("count sends", chromedp.Sleep(300*time.Millisecond), chromedp.Evaluate(`window.__editSends`, &sends))
	if sends != 1 {
		t.Fatalf("a paste must go out as one batch, got %d sends%s", sends, s.diag())
	}
	// The caret is after the pasted text: the next key lands on the old empty line.
	s.run("type after the paste", chromedp.KeyEvent("x"))
	s.waitDisk(strings.Replace(want, "50\n\n", "50\nx\n", 1))
}

func TestE2E_EditUndoRedo(t *testing.T) {
	s := openEditor(t, 1200, 800)
	// CDP cannot deliver Ctrl chords as real keys, so they are dispatched.
	chord := func(shift bool) chromedp.Action {
		return chromedp.Evaluate(fmt.Sprintf(`document.querySelector('.code.editing').dispatchEvent(
			new KeyboardEvent('keydown', {key: 'z', ctrlKey: true, shiftKey: %v, bubbles: true, cancelable: true}))`, shift), new(bool))
	}
	split := strings.Replace(editFixture, "func Hello() string {", "func Hello()\n string {", 1)
	typed := strings.Replace(split, "\n string {", "\nab string {", 1)
	s.run("Enter, then type", s.caret(2, len("func Hello()")), chromedp.KeyEvent(kb.Enter), chromedp.KeyEvent("ab"))
	s.waitDisk(typed)

	s.run("undo the typing", chord(false))
	s.waitDisk(split)
	s.run("undo the Enter", chord(false))
	s.waitDisk(editFixture)
	// The caret is back where Enter was pressed: a key lands there.
	s.run("type at the restored caret", chromedp.KeyEvent("X"))
	s.waitDisk(strings.Replace(editFixture, "func Hello()", "func Hello()X", 1))
	s.run("undo it", chord(false))
	s.waitDisk(editFixture)

	s.run("redo it", chord(true))
	s.waitDisk(strings.Replace(editFixture, "func Hello()", "func Hello()X", 1))
}

// slowRepliesJS wraps WebSocket before the client connects, so a test can hold
// every server reply back by window.__wsDelay milliseconds.
const slowRepliesJS = `(() => {
	const Native = WebSocket;
	window.__wsDelay = 0;
	const late = (sock, fn) => fn && ((e) => {
		const d = window.__wsDelay;
		if (d) setTimeout(() => fn.call(sock, e), d); else fn.call(sock, e);
	});
	class Slow extends Native {
		addEventListener(type, fn, opts) {
			return super.addEventListener(type, type === 'message' ? late(this, fn) : fn, opts);
		}
		set onmessage(fn) { this.__onmessage = fn; super.onmessage = late(this, fn); }
		get onmessage() { return this.__onmessage; }
	}
	window.WebSocket = Slow;
})()`

// Server replies arrive 300 ms late, so each one lands while the reviewer is
// already typing more in the same line. No character may be lost and the
// caret must not move: every key goes in right after the one before. The
// editor must also have refused at least one stale render, or the test proved
// nothing about the guard.
func TestE2E_EditKeepsTypingUnderRender(t *testing.T) {
	p := bootChromeAgainstPrereview(t, 1200, 800)
	diag := captureDiag(t, p)
	if err := chromedp.Run(p.ctx, chromedp.ActionFunc(func(ctx context.Context) error {
		_, err := page.AddScriptToEvaluateOnNewDocument(slowRepliesJS).Do(ctx)
		return err
	}), chromedp.Reload()); err != nil {
		t.Fatalf("install the slow-reply wrapper: %v", err)
	}
	p.waitReady()
	p.clickFile("edited.go")
	p.viewAction("toggleEditing")
	s := &editSession{runningPrereview: p, diag: diag, file: filepath.Join(p.repo, "edited.go")}
	const text = "abcdefghijklmnopqrstuvwxyz0123456789ABCD" // 40 characters
	s.run("caret", chromedp.WaitVisible(`.code.editing > .line-row`, chromedp.ByQuery), s.caret(1, 0), chromedp.Evaluate(`(() => {
		window.__kept = 0;
		document.addEventListener('lvt:before-update', e => { if (e.defaultPrevented) window.__kept++; });
		window.__wsDelay = 300;
		return true;
	})()`, new(bool)))
	for i := 0; i < len(text); i += 5 {
		// One burst, then a pause just past the 150 ms send delay.
		s.run("type a burst", chromedp.KeyEvent(text[i:i+5]), chromedp.Sleep(200*time.Millisecond))
	}
	s.waitDisk(strings.Replace(editFixture, "package edited\n\n", "package edited\n"+text+"\n", 1))
	var kept int
	s.run("count kept rows", chromedp.Evaluate(`window.__kept`, &kept))
	if kept == 0 {
		t.Fatalf("no render was refused: the replies did not land under typing, so the guard was not exercised%s", diag())
	}
	// The last reply is in, the row is highlighted, and a key still lands at the end.
	s.run("type once more", chromedp.Sleep(500*time.Millisecond), chromedp.KeyEvent("!"))
	s.waitDisk(strings.Replace(editFixture, "package edited\n\n", "package edited\n"+text+"!\n", 1))
}

// One typed character and one Enter must cost little on the wire, however long
// the file is: rows are keyed by line id, so a new line renumbers nothing.
// Sizes are raw frame bytes; the socket compresses them further.
func TestE2E_EditWireBudget(t *testing.T) {
	repo := setupFixtureRepo(t)
	var big strings.Builder
	for i := 1; i <= 2000; i++ {
		fmt.Fprintf(&big, "Line %d of a long plan, with enough words to look like prose.\n", i)
	}
	mustWrite(t, repo, "big.md", big.String())
	p := bootChromeAgainstRepo(t, repo, 1200, 800)
	diag := captureDiag(t, p)

	var mu sync.Mutex
	received, replies := 0, 0
	chromedp.ListenTarget(p.ctx, func(ev any) {
		if f, ok := ev.(*network.EventWebSocketFrameReceived); ok {
			mu.Lock()
			received += len(f.Response.PayloadData)
			if strings.Contains(f.Response.PayloadData, `"action":"edit"`) {
				replies++
			}
			mu.Unlock()
		}
	})
	p.waitReady()
	p.clickFile("big.md")
	p.viewAction("toggleEditing")
	s := &editSession{runningPrereview: p, diag: diag, file: filepath.Join(repo, "big.md")}
	s.run("open", chromedp.WaitVisible(`.code.editing > .line-row`, chromedp.ByQuery), chromedp.Sleep(500*time.Millisecond))

	// measure runs one edit and totals every frame up to its reply.
	measure := func(what string, budget int, want string, actions ...chromedp.Action) {
		t.Helper()
		mu.Lock()
		received, replies = 0, 0
		mu.Unlock()
		start := time.Now()
		s.run(what, actions...)
		got, done := 0, false
		for end := time.Now().Add(10 * time.Second); time.Now().Before(end) && !done; time.Sleep(10 * time.Millisecond) {
			mu.Lock()
			got, done = received, replies > 0
			mu.Unlock()
		}
		if !done {
			t.Fatalf("%s: no reply to the edit%s", what, diag())
		}
		if data, _ := os.ReadFile(s.file); !strings.Contains(string(data), want) {
			t.Fatalf("%s: the disk file lacks %q%s", what, want, diag())
		}
		t.Logf("%s: %d bytes received (budget %d), reply after %v", what, got, budget, time.Since(start).Round(time.Millisecond))
		if got > budget {
			t.Fatalf("%s cost %d bytes of frames, over the %d budget%s", what, got, budget, diag())
		}
	}
	measure("one typed character", 2<<10, "Line 1000X of", s.caret(999, len("Line 1000")), chromedp.KeyEvent("X"))
	measure("Enter in a 2,000-line file", 4<<10, "Line 500\n of", s.caret(499, len("Line 500")), chromedp.KeyEvent(kb.Enter))

	var rows int
	s.run("count rows", chromedp.Evaluate(`document.querySelectorAll('.code.editing > .line-row').length`, &rows))
	if rows != 2001 {
		t.Fatalf("want 2001 rows after the Enter, got %d%s", rows, diag())
	}
}

// In Editing mode a click puts the caret and opens no comment box, and a
// single-letter shortcut types its letter. The e key enters the mode and
// Esc twice leaves it.
func TestE2E_EditClickDoesNotOpenComposer(t *testing.T) {
	p := bootChromeAgainstPrereview(t, 1200, 800)
	diag := captureDiag(t, p)
	p.waitReady()
	p.clickFile("edited.go")
	s := &editSession{runningPrereview: p, diag: diag, file: filepath.Join(p.repo, "edited.go")}
	key := func(k string) chromedp.Action {
		return chromedp.Evaluate(fmt.Sprintf(`(document.activeElement && document.activeElement !== document.body ? document.activeElement : document).dispatchEvent(
			new KeyboardEvent('keydown', {key: %q, bubbles: true, cancelable: true}))`, k), new(bool))
	}
	s.run("e opens the editor", chromedp.Evaluate(`document.activeElement.blur()`, nil), key("e"),
		chromedp.WaitVisible(`.code.editing > .line-row`, chromedp.ByQuery))

	var composers int
	var file string
	var focused bool
	s.run("click a line",
		chromedp.Sleep(300*time.Millisecond), // let the renders that follow the mode switch land
		chromedp.Click(`.code.editing > .line-row:nth-child(3) > .content`, chromedp.ByQuery),
		chromedp.Sleep(300*time.Millisecond),
		chromedp.Evaluate(`document.querySelectorAll('.composer, textarea[name="body"]').length`, &composers),
		chromedp.Evaluate(`document.activeElement === document.querySelector('.code.editing')`, &focused),
	)
	// Told apart on purpose: without focus the j below would be a shortcut, and
	// its failure would say nothing about the editor.
	if !focused {
		t.Fatalf("the click did not put focus in the editor%s", diag())
	}
	s.run("type j", chromedp.KeyEvent("j"))
	if composers != 0 {
		t.Fatalf("a click in Editing mode opened a comment box%s", diag())
	}
	var got []byte
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(25 * time.Millisecond) {
		if got, _ = os.ReadFile(s.file); strings.Count(string(got), "j") == 1 {
			break
		}
	}
	if !strings.Contains(string(got), "j") || strings.Count(string(got), "\n") != 5 {
		t.Fatalf("j did not type into the file: %q%s", got, diag())
	}
	s.run("still on the same file", chromedp.Evaluate(`document.querySelector('.code.editing').getAttribute('data-path')`, &file))
	if file != "edited.go" {
		t.Fatalf("j switched files while the caret was in the editor: %q%s", file, diag())
	}

	// One Esc keeps the editor; text typed just before it is not lost.
	var editing bool
	s.run("type, then Esc once", chromedp.KeyEvent("Q"), key("Escape"), chromedp.Sleep(400*time.Millisecond),
		chromedp.Evaluate(`!!document.querySelector('.code.editing')`, &editing))
	if !editing {
		t.Fatalf("one Esc left Editing mode%s", diag())
	}
	s.run("Esc again", key("Escape"), chromedp.WaitNotPresent(`.code.editing`, chromedp.ByQuery))
	if data, _ := os.ReadFile(s.file); !strings.Contains(string(data), "Q") {
		t.Fatalf("text typed before Esc was lost: %q%s", data, diag())
	}
}

// The Edit button says why it is off.
func TestE2E_EditOffReasons(t *testing.T) {
	repo := setupFixtureRepo(t)
	if err := os.WriteFile(filepath.Join(repo, "pic.png"), []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00"), 0o644); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, repo, "huge.txt", strings.Repeat("a line of text that repeats\n", 40000)) // over 1 MB
	p := bootChromeAgainstRepo(t, repo, 1200, 800)
	diag := captureDiag(t, p)
	p.waitReady()
	button := func(file string) (title string, disabled bool) {
		t.Helper()
		p.clickFile(file)
		var out struct {
			Title    string
			Disabled bool
		}
		ctx, cancel := context.WithTimeout(p.ctx, 10*time.Second)
		defer cancel()
		if err := chromedp.Run(ctx, chromedp.Sleep(300*time.Millisecond), chromedp.Evaluate(`(() => {
			const b = document.querySelector('.file-head-actions button[name="toggleEditing"]');
			return {Title: b.closest('form').title, Disabled: b.disabled};
		})()`, &out)); err != nil {
			t.Fatalf("read the Edit button for %s: %v%s", file, err, diag())
		}
		return out.Title, out.Disabled
	}
	if title, off := button("edited.go"); off || title != "Edit this file here (e)" {
		t.Fatalf("a text file: disabled=%v title=%q%s", off, title, diag())
	}
	if title, off := button("pic.png"); !off || title != "Editing is off for a binary file" {
		t.Fatalf("a binary file: disabled=%v title=%q%s", off, title, diag())
	}
	// Size is only read once Editing is asked for: turn it on from a text file,
	// then open the large one. The mode stays on, the editor does not open, and
	// the button says why.
	p.clickFile("edited.go")
	p.viewAction("toggleEditing")
	title, _ := button("huge.txt")
	var shown bool
	if err := chromedp.Run(p.ctx, chromedp.Evaluate(`!!document.querySelector('.code.editing')`, &shown)); err != nil {
		t.Fatal(err)
	}
	if shown || !strings.Contains(title, "over 1 MB") {
		t.Fatalf("a file over 1 MB: editor shown=%v title=%q%s", shown, title, diag())
	}
}

// A switch between Reviewing and Editing keeps the reviewer's place: the
// source line at the middle of one view is on screen in the other.
func TestE2E_EditModeSwitchKeepsPlace(t *testing.T) {
	repo := setupFixtureRepo(t)
	var doc strings.Builder
	for i := 1; i <= 200; i++ {
		fmt.Fprintf(&doc, "Paragraph %d of the plan.\n\n", i) // paragraph i is source line 2i-1
	}
	mustWrite(t, repo, "plan.md", doc.String())
	p := bootChromeAgainstRepo(t, repo, 1200, 800)
	diag := captureDiag(t, p)
	p.waitReady()
	p.clickFile("plan.md")
	s := &editSession{runningPrereview: p, diag: diag, file: filepath.Join(repo, "plan.md")}

	// onScreen reports whether the element is inside the viewport.
	const onScreen = `(el) => { if (!el) return false; const r = el.getBoundingClientRect(); return r.bottom > 0 && r.top < innerHeight; }`
	centre := func(sel string) chromedp.Action {
		return chromedp.Evaluate(fmt.Sprintf(`document.querySelector(%q).scrollIntoView({block: 'center'})`, sel), nil)
	}
	var ok bool
	// Reviewing (rendered Markdown): bring paragraph 100 (line 199) to the middle.
	s.run("scroll the rendered view",
		chromedp.WaitVisible(`.md-block[data-key^="MB-199-"]`, chromedp.ByQuery),
		centre(`.md-block[data-key^="MB-199-"]`),
		chromedp.Sleep(700*time.Millisecond), // the viewport report is debounced
	)
	p.viewAction("toggleEditing")
	s.run("the same line is on screen in the editor",
		chromedp.WaitVisible(`.code.editing > .line-row`, chromedp.ByQuery),
		chromedp.Sleep(400*time.Millisecond),
		chromedp.Evaluate(fmt.Sprintf(`(%s)(document.querySelectorAll('.code.editing > .line-row')[198])`, onScreen), &ok),
	)
	if !ok {
		t.Fatalf("line 199 is not on screen after the switch to Editing%s", diag())
	}

	// Editing: bring line 320, the blank line above paragraph 161, to the middle,
	// then switch back. A blank line is in no rendered block; the paragraph after
	// it is the place to keep.
	s.run("scroll the editor",
		chromedp.Evaluate(`document.querySelectorAll('.code.editing > .line-row')[319].scrollIntoView({block: 'center'})`, nil),
		chromedp.Sleep(700*time.Millisecond),
	)
	p.viewAction("toggleEditing")
	s.run("the same paragraph is on screen in the rendered view",
		chromedp.WaitNotPresent(`.code.editing`, chromedp.ByQuery),
		chromedp.Sleep(400*time.Millisecond),
		chromedp.Evaluate(fmt.Sprintf(`(%s)(document.querySelector('.md-block[data-key^="MB-321-"]'))`, onScreen), &ok),
	)
	if !ok {
		t.Fatalf("paragraph 161 (line 321) is not on screen after the switch back%s", diag())
	}
}

// The editor under phone emulation: a coarse pointer, touch events and a 390 px
// viewport. The text must be 16px or iOS zooms the page on focus; typing and
// Enter reach the disk; and a selection survives the render that follows an
// edit elsewhere in the file.
func TestE2E_EditTouch(t *testing.T) {
	p := bootChromeAgainstPrereview(t, 1200, 800)
	diag := captureDiag(t, p)
	p.waitReady()
	p.clickFile("edited.go")
	if err := chromedp.Run(p.ctx, chromedp.Emulate(device.IPhone11), chromedp.Sleep(300*time.Millisecond)); err != nil {
		t.Fatalf("emulate phone: %v", err)
	}
	s := &editSession{runningPrereview: p, diag: diag, file: filepath.Join(p.repo, "edited.go")}
	var coarse bool
	var fontPx float64
	s.run("open the editor with a tap",
		chromedp.Evaluate(`matchMedia('(pointer: coarse)').matches`, &coarse),
		chromedp.Click(`.file-head-actions button[name="toggleEditing"]`, chromedp.ByQuery),
		chromedp.WaitVisible(`.code.editing > .line-row`, chromedp.ByQuery),
		chromedp.Evaluate(`parseFloat(getComputedStyle(document.querySelector('.code.editing .content')).fontSize)`, &fontPx),
	)
	if !coarse {
		t.Fatalf("(pointer: coarse) is not active under device emulation, so the test would prove nothing%s", diag())
	}
	if fontPx < 16 {
		t.Fatalf("editor text is %.1fpx on a phone; under 16px iOS zooms the page on focus%s", fontPx, diag())
	}

	s.run("type and press Enter", s.caret(3, len("\treturn \"hello")), chromedp.KeyEvent(" big"), chromedp.KeyEvent(kb.Enter))
	s.waitDisk(strings.Replace(editFixture, "hello world", "hello big\n\t world", 1))

	// Select a word in another line, then let the reply to one more edit land.
	const selectWordJS = `(() => {
		const t = document.querySelectorAll('.code.editing > .line-row')[2].querySelector('.content');
		const r = document.createRange();
		const w = document.createTreeWalker(t, NodeFilter.SHOW_TEXT);
		let n;
		while ((n = w.nextNode())) {
			const i = n.data.indexOf('Hello');
			if (i >= 0) { r.setStart(n, i); r.setEnd(n, i + 5); break; }
		}
		const s = getSelection(); s.removeAllRanges(); s.addRange(r);
		return s.toString();
	})()`
	var before, after string
	var overflow bool
	s.run("select a word",
		chromedp.Evaluate(selectWordJS, &before),
		chromedp.Sleep(600*time.Millisecond),
		chromedp.Evaluate(`getSelection().toString()`, &after),
		chromedp.Evaluate(`document.documentElement.scrollWidth > innerWidth`, &overflow),
	)
	if before != "Hello" || after != "Hello" {
		t.Fatalf("selection before=%q after the render=%q, want Hello both times%s", before, after, diag())
	}
	if overflow {
		t.Fatalf("the page scrolls sideways with the editor open on a phone%s", diag())
	}
}

// csvField reads one column (a csv.Col* name) of the comment row whose body
// contains body.
func (s *editSession) csvField(body, column string) string {
	s.t.Helper()
	rows := s.readCSV()
	col, bodyCol := slices.Index(rows[0], column), slices.Index(rows[0], csv.ColBody)
	if col < 0 || bodyCol < 0 {
		s.t.Fatalf("comments.csv lacks the %q or the body column: %v", column, rows[0])
	}
	for _, row := range rows[1:] {
		if col < len(row) && bodyCol < len(row) && strings.Contains(row[bodyCol], body) {
			return row[col]
		}
	}
	s.t.Fatalf("no comment with body %q in %v", body, rows)
	return ""
}

// A comment follows its line by id when the reviewer adds lines above it
// : the card stays under the same text, and the anchor stays ok.
func TestE2E_EditCommentFollows(t *testing.T) {
	p := bootChromeAgainstPrereview(t, 1200, 800)
	diag := captureDiag(t, p)
	p.waitReady()
	p.clickFile("edited.go")
	p.clickLine(0, 4)
	s := &editSession{runningPrereview: p, diag: diag, file: filepath.Join(p.repo, "edited.go")}
	s.run("comment on line 4",
		chromedp.WaitVisible(`.composer textarea`, chromedp.ByQuery),
		chromedp.SendKeys(`.composer textarea`, "is this greeting right", chromedp.ByQuery),
		chromedp.Click(`button[name='addComment']`, chromedp.ByQuery),
		chromedp.WaitVisible(`.inline-comment`, chromedp.ByQuery),
	)
	// A card is laid out in the editor as in the review view. The editor's
	// plain-text field keeps the white space of its text, and a card that
	// inherits that shows the line breaks of its own markup.
	const cardHeight = `Math.round(document.querySelector('.inline-comment').getBoundingClientRect().height)`
	var reviewHeight, editHeight int
	s.run("measure the card in the review view", chromedp.Evaluate(cardHeight, &reviewHeight))
	p.viewAction("toggleEditing")
	s.run("measure the card in the editor", chromedp.WaitVisible(`.code.editing .edit-cards .inline-comment`, chromedp.ByQuery), chromedp.Evaluate(cardHeight, &editHeight))
	if editHeight > reviewHeight+4 {
		t.Fatalf("the card is %dpx tall in the editor and %dpx in the review view: its layout broke%s", editHeight, reviewHeight, diag())
	}

	// cardRow is the text of the row that holds the card, and its position.
	const cardRow = `(() => {
		const rows = Array.from(document.querySelectorAll('.code.editing > .line-row'));
		const i = rows.findIndex(r => r.querySelector('.edit-cards .inline-comment'));
		return i < 0 ? {Index: -1, Text: ''} : {Index: i, Text: rows[i].querySelector('.content').textContent};
	})()`
	var at struct {
		Index int
		Text  string
	}
	s.run("the card shows in the editor", chromedp.WaitVisible(`.code.editing .edit-cards .inline-comment`, chromedp.ByQuery), chromedp.Evaluate(cardRow, &at))
	if at.Index != 3 || !strings.Contains(at.Text, "hello world") {
		t.Fatalf("card at row %d (%q), want row 3 under the return line%s", at.Index, at.Text, diag())
	}

	s.run("add three lines above", s.caret(1, 0), chromedp.KeyEvent("// one"), chromedp.KeyEvent(kb.Enter),
		chromedp.KeyEvent("// two"), chromedp.KeyEvent(kb.Enter), chromedp.KeyEvent("// three"), chromedp.KeyEvent(kb.Enter))
	s.waitDisk("package edited\n// one\n// two\n// three\n\nfunc Hello() string {\n\treturn \"hello world\"\n}\n")
	s.run("read the card's row", chromedp.Sleep(500*time.Millisecond), chromedp.Evaluate(cardRow, &at))
	if at.Index != 6 || !strings.Contains(at.Text, "hello world") {
		t.Fatalf("after three new lines the card is at row %d (%q), want row 6 under the same line%s", at.Index, at.Text, diag())
	}
	if from, status := s.csvField("is this greeting right", csv.ColFromLine), s.csvField("is this greeting right", csv.ColAnchorStatus); from != "7" || status != "ok" {
		t.Fatalf("comments.csv: from_line=%q anchor_status=%q, want 7 and ok%s", from, status, diag())
	}

	// Editing the commented line itself keeps the comment ok: the reviewer
	// changed the text with the card in view.
	s.run("edit the commented line", s.caret(6, len("\treturn \"hello")), chromedp.KeyEvent(" big"))
	s.waitDisk("package edited\n// one\n// two\n// three\n\nfunc Hello() string {\n\treturn \"hello big world\"\n}\n")
	s.run("let the reply land", chromedp.Sleep(500*time.Millisecond))
	if status := s.csvField("is this greeting right", csv.ColAnchorStatus); status != "ok" {
		t.Fatalf("the reviewer's own edit marked the comment %q, want ok%s", status, diag())
	}
}

// Typing before a marked phrase on the same line keeps the mark on the phrase.
func TestE2E_EditTextCommentColumns(t *testing.T) {
	p := bootChromeAgainstPrereview(t, 1200, 800)
	diag := captureDiag(t, p)
	p.waitReady()
	p.clickFile("edited.go")
	s := &editSession{runningPrereview: p, diag: diag, file: filepath.Join(p.repo, "edited.go")}
	// Select "world" on line 4 in the Reviewing view and comment on it.
	const selectWorld = `(() => {
		const c = document.querySelector('.code [data-line="4"][data-side="new"] [data-line-text]');
		const w = document.createTreeWalker(c, NodeFilter.SHOW_TEXT);
		let n;
		while ((n = w.nextNode())) {
			const i = n.data.indexOf('world');
			if (i < 0) continue;
			const r = document.createRange(); r.setStart(n, i); r.setEnd(n, i + 5);
			const sel = getSelection(); sel.removeAllRanges(); sel.addRange(r);
			document.dispatchEvent(new Event('selectionchange'));
			return 'ok';
		}
		return 'not found';
	})()`
	var sel string
	s.run("comment on the phrase",
		chromedp.WaitVisible(`.code [data-line="4"] [data-line-text]`, chromedp.ByQuery),
		chromedp.Evaluate(selectWorld, &sel),
		chromedp.WaitVisible(`[data-lvt-text-select-button]`, chromedp.ByQuery),
		chromedp.Click(`[data-lvt-text-select-button]`, chromedp.ByQuery),
		chromedp.WaitVisible(`.composer textarea`, chromedp.ByQuery),
		chromedp.SendKeys(`.composer textarea`, "which world", chromedp.ByQuery),
		chromedp.Click(`button[name='addComment']`, chromedp.ByQuery),
		chromedp.WaitVisible(`.code mark.comment-span`, chromedp.ByQuery),
	)
	if sel != "ok" {
		t.Fatalf("select the phrase: %s%s", sel, diag())
	}
	p.viewAction("toggleEditing")
	const marked = `Array.from(document.querySelectorAll('.code.editing mark.comment-span')).map(m => m.textContent).join('')`
	var got string
	s.run("the mark shows in the editor", chromedp.WaitVisible(`.code.editing mark.comment-span`, chromedp.ByQuery), chromedp.Evaluate(marked, &got))
	if got != "world" {
		t.Fatalf("mark in the editor wraps %q, want world%s", got, diag())
	}
	s.run("type before the phrase", s.caret(3, len("\treturn \"")), chromedp.KeyEvent("big "))
	s.waitDisk(strings.Replace(editFixture, "hello world", "big hello world", 1))
	s.run("read the mark", chromedp.Sleep(600*time.Millisecond), chromedp.Evaluate(marked, &got))
	if got != "world" {
		t.Fatalf("after typing before it, the mark wraps %q, want world%s", got, diag())
	}
	if status := s.csvField("which world", csv.ColAnchorStatus); status != "ok" {
		t.Fatalf("anchor_status=%q, want ok%s", status, diag())
	}
}

// An empty line holds the caret and takes typed text, whether the caret came
// from a click or from Enter, and again after the line is emptied.
func TestE2E_EditEmptyLine(t *testing.T) {
	s := openEditor(t, 1200, 800)
	s.run("click the empty line and type",
		chromedp.Click(`.code.editing > .line-row:nth-child(2) > .content`, chromedp.ByQuery),
		chromedp.KeyEvent("// a"))
	s.waitDisk(strings.Replace(editFixture, "package edited\n\n", "package edited\n// a\n", 1))
	s.run("empty it and type again",
		chromedp.KeyEvent(kb.Backspace), chromedp.KeyEvent(kb.Backspace), chromedp.KeyEvent(kb.Backspace), chromedp.KeyEvent(kb.Backspace),
		chromedp.Sleep(400*time.Millisecond), // the server's empty row lands
		chromedp.KeyEvent("// b"))
	s.waitDisk(strings.Replace(editFixture, "package edited\n\n", "package edited\n// b\n", 1))
	// Three lines in a row, typed fast: each goes into its own new line.
	s.run("three fast lines", chromedp.KeyEvent(kb.Enter), chromedp.KeyEvent("// c"), chromedp.KeyEvent(kb.Enter),
		chromedp.KeyEvent("// d"), chromedp.KeyEvent(kb.Enter), chromedp.KeyEvent("// e"))
	s.waitDisk(strings.Replace(editFixture, "package edited\n\n", "package edited\n// b\n// c\n// d\n// e\n", 1))
	var stray int
	s.run("no text outside a line's text element", chromedp.Evaluate(`Array.from(document.querySelectorAll('.code.editing > .line-row')).filter(r =>
		Array.from(r.childNodes).some(n => n.nodeType === 3 && n.data.trim())).length`, &stray))
	if stray != 0 {
		t.Fatalf("%d rows hold text outside their text element%s", stray, s.diag())
	}
}
