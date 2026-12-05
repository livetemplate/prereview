//go:build browser

package e2e

// #304 M2: review from the editor. A comment starts from the keyboard chord,
// the right-click menu, or the touch button, without leaving Editing mode.

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/device"

	"github.com/livetemplate/prereview/csv"
)

const (
	editComposer = `.code.editing .edit-cards .composer textarea`
	// The line the tests comment on: line 4 of the fixture.
	editLine4 = "\treturn \"hello world\""
)

// selectInLine selects word in editor line i (0-based).
func (s *editSession) selectInLine(i int, word string) chromedp.Action {
	return chromedp.Evaluate(fmt.Sprintf(`(() => {
		const host = document.querySelector('.code.editing');
		const c = host.querySelectorAll(':scope > .line-row')[%d].querySelector('.content');
		const w = document.createTreeWalker(c, NodeFilter.SHOW_TEXT);
		let n, at = 0;
		const text = c.textContent, from = text.indexOf(%q), to = from + %d;
		const r = document.createRange();
		while ((n = w.nextNode())) {
			if (from >= at && from <= at + n.length) r.setStart(n, from - at);
			if (to >= at && to <= at + n.length) { r.setEnd(n, to - at); break; }
			at += n.length;
		}
		host.focus();
		const sel = getSelection(); sel.removeAllRanges(); sel.addRange(r);
		return sel.toString();
	})()`, i, word, len(word)), new(string))
}

// commentChord dispatches Mod+Shift+M on the editor. CDP cannot deliver a Ctrl
// chord as real keys.
func commentChord() chromedp.Action {
	return chromedp.Evaluate(`document.querySelector('.code.editing').dispatchEvent(
		new KeyboardEvent('keydown', {key: 'M', ctrlKey: true, shiftKey: true, bubbles: true, cancelable: true}))`, new(bool))
}

// saveComment types body into the open comment box and saves it.
func (s *editSession) saveComment(body string) {
	s.t.Helper()
	s.run("save the comment",
		chromedp.WaitVisible(editComposer, chromedp.ByQuery),
		chromedp.SendKeys(editComposer, body, chromedp.ByQuery),
		chromedp.Click(`.code.editing .edit-cards button[name='addComment']`, chromedp.ByQuery),
		chromedp.WaitVisible(`.code.editing .edit-cards .inline-comment`, chromedp.ByQuery),
	)
}

// commentRow returns the CSV row of the comment whose body is body, by column name.
func (s *editSession) commentRow(body string) map[string]string {
	s.t.Helper()
	rows := s.readCSV()
	bodyCol := slices.Index(rows[0], csv.ColBody)
	for _, row := range rows[1:] {
		if bodyCol >= 0 && bodyCol < len(row) && row[bodyCol] == body {
			out := map[string]string{}
			for i, name := range rows[0] {
				if i < len(row) {
					out[name] = row[i]
				}
			}
			return out
		}
	}
	s.t.Fatalf("no comment %q in %v%s", body, rows, s.diag())
	return nil
}

func TestE2E_EditCommentChord(t *testing.T) {
	s := openEditor(t, 1200, 800)
	// Type first: the comment must be on the text as typed, not as loaded.
	s.run("type, select a phrase, press the chord",
		s.caret(3, len("\treturn \"hello")), chromedp.KeyEvent(" big"),
		s.selectInLine(3, "world"), commentChord())
	s.saveComment("which world")
	line := strings.Replace(editLine4, "hello world", "hello big world", 1)
	from := strings.Index(line, "world")
	row := s.commentRow("which world")
	want := map[string]string{csv.ColKind: "text", csv.ColFromLine: "4", csv.ColToLine: "4", csv.ColSide: "new",
		csv.ColFromCol: fmt.Sprint(from), csv.ColToCol: fmt.Sprint(from + 5)}
	for col, v := range want {
		if row[col] != v {
			t.Errorf("comments.csv %s = %q, want %q", col, row[col], v)
		}
	}
	var marked string
	s.run("the phrase is marked in the editor", chromedp.Evaluate(`Array.from(document.querySelectorAll('.code.editing mark.comment-span')).map(m => m.textContent).join('')`, &marked))
	if marked != "world" {
		t.Fatalf("mark wraps %q, want world%s", marked, s.diag())
	}
	// The typed text reached the file before the comment was placed.
	s.waitDisk(strings.Replace(editFixture, "hello world", "hello big world", 1))
}

// With no selection the chord comments on the caret's line; Esc closes the box
// and the caret is back where it was, so the next key lands there.
func TestE2E_EditEscReturnsCaret(t *testing.T) {
	s := openEditor(t, 1200, 800)
	var heading string
	s.run("chord with a bare caret", s.caret(3, len("\treturn \"hello")), commentChord(),
		chromedp.WaitVisible(editComposer, chromedp.ByQuery),
		chromedp.Evaluate(`document.querySelector('.code.editing .edit-cards .composer').closest('.line-row').querySelector('.content').textContent`, &heading))
	if heading != editLine4 {
		t.Fatalf("the comment box opened under %q, want the caret's line%s", heading, s.diag())
	}
	s.run("Esc closes the box",
		chromedp.Evaluate(`document.activeElement.dispatchEvent(new KeyboardEvent('keydown', {key: 'Escape', bubbles: true, cancelable: true}))`, new(bool)),
		chromedp.WaitNotPresent(`.code.editing .edit-cards .composer`, chromedp.ByQuery),
		chromedp.Sleep(200*time.Millisecond),
		chromedp.KeyEvent("!"))
	s.waitDisk(strings.Replace(editFixture, "hello world", "hello! world", 1))
	// No comment was saved: the store has no comments file, or one with no rows.
	if data, err := os.ReadFile(filepath.Join(s.store, "comments.csv")); err == nil && strings.Count(strings.TrimSpace(string(data)), "\n") > 0 {
		t.Fatalf("Esc saved a comment: %s%s", data, s.diag())
	}
}

func TestE2E_EditContextMenu(t *testing.T) {
	s := openEditor(t, 1200, 800)
	// rightClick fires contextmenu on line 4 and reports whether the page
	// cancelled it (its own menu) and whether that menu shows.
	rightClick := func(shift bool) (cancelled, shown bool) {
		t.Helper()
		var out struct{ Cancelled, Shown bool }
		s.run("right-click", chromedp.Evaluate(fmt.Sprintf(`(() => {
			const el = document.querySelectorAll('.code.editing > .line-row')[3].querySelector('.content');
			const r = el.getBoundingClientRect();
			const ok = el.dispatchEvent(new MouseEvent('contextmenu', {bubbles: true, cancelable: true, shiftKey: %v, clientX: r.left + 40, clientY: r.top + 5}));
			const m = document.querySelector('.code.editing > .edit-menu');
			return {Cancelled: !ok, Shown: !m.hidden && m.getClientRects().length > 0};
		})()`, shift), &out))
		return out.Cancelled, out.Shown
	}
	s.run("select a phrase", s.selectInLine(3, "hello"))
	if cancelled, shown := rightClick(true); cancelled || shown {
		t.Fatalf("Shift + right-click: cancelled=%v menu shown=%v; the browser's menu must stay%s", cancelled, shown, s.diag())
	}
	if cancelled, shown := rightClick(false); !cancelled || !shown {
		t.Fatalf("right-click: cancelled=%v menu shown=%v%s", cancelled, shown, s.diag())
	}
	var items []string
	s.run("read the menu", chromedp.Evaluate(`Array.from(document.querySelectorAll('.code.editing > .edit-menu button')).map(b => b.firstChild.textContent.trim())`, &items))
	if len(items) < 1 || items[0] != "Comment" || len(items) > 5 {
		t.Fatalf("menu items %v: want Comment first, then at most four shortcuts%s", items, s.diag())
	}
	s.run("choose Comment", chromedp.Evaluate(`document.querySelector('.code.editing > .edit-menu button[data-editor-cmd="comment"]').dispatchEvent(
		new PointerEvent('pointerdown', {bubbles: true, cancelable: true}))`, new(bool)))
	s.saveComment("why hello")
	row := s.commentRow("why hello")
	from := strings.Index(editLine4, "hello")
	if row[csv.ColKind] != "text" || row[csv.ColFromLine] != "4" || row[csv.ColFromCol] != fmt.Sprint(from) || row[csv.ColToCol] != fmt.Sprint(from+5) {
		t.Fatalf("comment from the menu: %v%s", row, s.diag())
	}
	var hidden bool
	s.run("the menu closed", chromedp.Evaluate(`document.querySelector('.code.editing > .edit-menu').hidden`, &hidden))
	if !hidden {
		t.Fatalf("the menu stayed open after its item was chosen%s", s.diag())
	}
}

// On a phone a selection shows a Comment button at the bottom of the screen.
// iOS clears the selection on the tap, so the button must save the range it
// was shown for.
func TestE2E_EditCommentTouch(t *testing.T) {
	p := bootChromeAgainstPrereview(t, 1200, 800)
	diag := captureDiag(t, p)
	p.waitReady()
	p.clickFile("edited.go")
	if err := chromedp.Run(p.ctx, chromedp.Emulate(device.IPhone11), chromedp.Sleep(300*time.Millisecond)); err != nil {
		t.Fatalf("emulate phone: %v", err)
	}
	s := &editSession{runningPrereview: p, diag: diag, file: filepath.Join(p.repo, "edited.go")}
	var place struct {
		Bottom, Height, Left, Right, Width float64
	}
	s.run("open the editor, select a word",
		chromedp.Click(`.file-head-actions button[name="toggleEditing"]`, chromedp.ByQuery),
		chromedp.WaitVisible(`.code.editing > .line-row`, chromedp.ByQuery),
		// The iOS model: a touch outside the selection clears it.
		chromedp.Evaluate(`document.addEventListener('touchstart', () => getSelection().removeAllRanges(), true)`, nil),
		s.selectInLine(3, "world"),
		chromedp.WaitVisible(`.edit-comment-btn`, chromedp.ByQuery),
		chromedp.Evaluate(`(() => { const r = document.querySelector('.edit-comment-btn').getBoundingClientRect();
			return {Bottom: r.bottom, Height: innerHeight, Left: r.left, Right: r.right, Width: innerWidth}; })()`, &place),
	)
	if place.Bottom > place.Height || place.Bottom < place.Height*0.75 || place.Left < 0 || place.Right > place.Width {
		t.Fatalf("Comment button placement %+v: want the bottom quarter, inside the screen%s", place, diag())
	}
	s.run("tap Comment", chromedp.Click(`.edit-comment-btn`, chromedp.ByQuery))
	s.saveComment("touch comment")
	row := s.commentRow("touch comment")
	from := strings.Index(editLine4, "world")
	if row[csv.ColKind] != "text" || row[csv.ColFromLine] != "4" || row[csv.ColFromCol] != fmt.Sprint(from) || row[csv.ColToCol] != fmt.Sprint(from+5) {
		t.Fatalf("comment from the touch button: %v%s", row, diag())
	}
}
