//go:build browser

package e2e

// #304 M2: review from the editor. A comment starts from the keyboard chord,
// the right-click menu, or the touch button, without leaving Editing mode.

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/device"
	"github.com/chromedp/chromedp/kb"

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
	// An agent session: the server then shows a suggestion live, which the
	// test uses as a render that arrives while the menu is open.
	s := openEditorAgent(t)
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
	s.wantLegible(`.code.editing > .edit-menu button[data-editor-cmd="comment"]`)
	// A render that arrives now must leave the menu open. The menu is server
	// markup, hidden in the template, and a live review renders often.
	submitSuggestions(t, s.binary, s.repo, `[{"id":"s9","file":"edited.go","from_line":1,"to_line":1,"original":"package other","proposed":"package x","note":"a render"}]`)
	var open bool
	// In the editor a suggestion arrives closed, as one line (M3).
	s.run("a render arrives", chromedp.WaitVisible(`.code.editing .edit-cards .sg-closed-line`, chromedp.ByQuery),
		chromedp.Evaluate(`(() => { const m = document.querySelector('.code.editing > .edit-menu'); return !m.hidden && m.getClientRects().length > 0 && m.style.left !== ''; })()`, &open))
	if !open {
		t.Fatalf("a render closed the menu%s", s.diag())
	}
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
		Comment, Undo                      bool
	}
	const barComment = `.edit-toolbar .edit-toolbar-comment`
	const barPlace = `(() => {
		const hit = (el) => { const r = el.getBoundingClientRect(); return el.contains(document.elementFromPoint(r.left + r.width / 2, r.top + r.height / 2)); };
		const bar = document.querySelector('.edit-toolbar'), r = bar.getBoundingClientRect();
		return {Bottom: r.bottom, Height: innerHeight, Left: r.left, Right: r.right, Width: innerWidth,
			Comment: hit(bar.querySelector('.edit-toolbar-comment')), Undo: hit(bar.querySelector('[data-editor-cmd="undo"]'))};
	})()`
	s.run("open the editor, select a word",
		chromedp.Click(`.file-head-actions button[name="toggleEditing"]`, chromedp.ByQuery),
		chromedp.WaitVisible(`.code.editing > .line-row`, chromedp.ByQuery),
		// The iOS model: a touch outside the selection clears it.
		chromedp.Evaluate(`document.addEventListener('touchstart', () => getSelection().removeAllRanges(), true)`, nil),
		s.selectInLine(3, "world"),
		chromedp.WaitVisible(barComment, chromedp.ByQuery),
		chromedp.Evaluate(barPlace, &place),
	)
	// The toolbar is the bottom strip of the screen, edge to edge, and its
	// buttons take a tap: nothing is painted over them.
	if math.Abs(place.Bottom-place.Height) > 1 || place.Left > 0 || place.Right < place.Width || !place.Comment || !place.Undo {
		t.Fatalf("toolbar on a phone %+v: want it across the bottom of the screen, Comment and Undo in reach%s", place, diag())
	}
	s.wantLegible(barComment)
	// The toolbar must stay inside the file's scroll area: iOS clips a fixed
	// element to the scroll area it is in, and Chromium does not, so a toolbar
	// over the page's footer looks fine here and shows only an edge on a phone.
	var inside struct {
		BarBottom, AreaBottom float64
		Footer                bool
	}
	s.run("measure the scroll area", chromedp.Evaluate(`(() => { const f = document.querySelector('.app-footer');
		return {BarBottom: document.querySelector('.edit-toolbar').getBoundingClientRect().bottom, AreaBottom: document.querySelector('main.viewer').getBoundingClientRect().bottom,
			Footer: !!f && f.getClientRects().length > 0}; })()`, &inside))
	if inside.Footer || inside.BarBottom > inside.AreaBottom+1 {
		t.Fatalf("the toolbar ends at %.0f and the file's scroll area at %.0f (footer shown: %v): want the toolbar inside it%s", inside.BarBottom, inside.AreaBottom, inside.Footer, diag())
	}
	// A keyboard covers the bottom of the screen without moving a fixed
	// element. CDP has no keyboard, so the visible height is cut by hand.
	var typing struct {
		Bottom, Height float64
		Hidden, Back   int
	}
	s.run("a keyboard opens", chromedp.Evaluate(`(() => {
		const kept = Object.getOwnPropertyDescriptor(VisualViewport.prototype, 'height');
		Object.defineProperty(visualViewport, 'height', {get: () => innerHeight - 300, configurable: true});
		visualViewport.dispatchEvent(new Event('resize'));
		// The strips above the text: the app toolbar and the file header.
		const strips = () => ['header.bar', 'header.file-head'].filter(q => document.querySelector(q).getClientRects().length > 0).length;
		const at = {Bottom: document.querySelector('.edit-toolbar').getBoundingClientRect().bottom, Height: innerHeight, Hidden: 2 - strips()};
		Object.defineProperty(visualViewport, 'height', kept);
		visualViewport.dispatchEvent(new Event('resize'));
		at.Back = strips();
		return at;
	})()`, &typing))
	if math.Abs(typing.Bottom-(typing.Height-300)) > 1 {
		t.Fatalf("with a keyboard 300px tall the toolbar's bottom is at %.0f of %.0f: want it on top of the keyboard%s", typing.Bottom, typing.Height, diag())
	}
	// iOS can move the visible area with no event from the visual viewport:
	// a page scroll is then the only signal, and the toolbar must follow it.
	var followed float64
	s.run("the visible area moves on a scroll", chromedp.Evaluate(`(() => {
		const kept = Object.getOwnPropertyDescriptor(VisualViewport.prototype, 'height');
		Object.defineProperty(visualViewport, 'height', {get: () => innerHeight - 250, configurable: true});
		document.querySelector('.code.editing').dispatchEvent(new Event('scroll'));
		const bottom = document.querySelector('.edit-toolbar').getBoundingClientRect().bottom;
		Object.defineProperty(visualViewport, 'height', kept);
		visualViewport.dispatchEvent(new Event('resize'));
		return innerHeight - bottom;
	})()`, &followed))
	if math.Abs(followed-250) > 1 {
		t.Fatalf("after a scroll with 250px covered the toolbar sits %.0fpx above the bottom of the screen%s", followed, diag())
	}
	if typing.Hidden != 2 || typing.Back != 2 {
		t.Fatalf("the app toolbar and the file header: %d of 2 hidden while the keyboard is open, %d of 2 back after it closed%s", typing.Hidden, typing.Back, diag())
	}
	// Comment opens the box at once: its shortcut chips are the one-tap
	// choices, so there is no menu in between. The target is read on the
	// tap's pointerdown, before iOS clears the selection.
	s.run("tap Comment", chromedp.Evaluate(`document.querySelector('`+barComment+`').dispatchEvent(
		new PointerEvent('pointerdown', {bubbles: true, cancelable: true, pointerType: 'touch'}))`, new(bool)))
	// The box takes the focus and is in view: on a phone it opens under its
	// line, where the keyboard is.
	var box struct {
		Focused             bool
		Top, Bottom         float64
		ViewT, ViewB        float64
		SaveRight, ViewWide float64
	}
	s.run("the comment box shows",
		chromedp.WaitVisible(`.code.editing .edit-cards .composer textarea`, chromedp.ByQuery),
		chromedp.Sleep(200*time.Millisecond),
		chromedp.Evaluate(`(() => { const c = document.querySelector('.code.editing .edit-cards .composer');
			const r = c.getBoundingClientRect(), v = visualViewport;
			return {Focused: document.activeElement === c.querySelector('textarea'), Top: r.top, Bottom: r.bottom,
				ViewT: v.offsetTop, ViewB: v.offsetTop + v.height,
				SaveRight: c.querySelector('button[name=addComment]').getBoundingClientRect().right, ViewWide: innerWidth}; })()`, &box))
	if !box.Focused || box.Top < box.ViewT || box.Bottom > box.ViewB || box.SaveRight > box.ViewWide {
		t.Fatalf("comment box %+v: want the focus in it and all of it in view, Save included%s", box, diag())
	}
	var chips int
	s.run("count the shortcut chips", chromedp.Evaluate(`document.querySelectorAll('.code.editing .edit-cards .composer .sc-chip').length`, &chips))
	if chips < 1 {
		t.Fatalf("the comment box has no shortcut chips: they are the phone's one-tap comments%s", diag())
	}
	s.saveComment("touch comment")
	row := s.commentRow("touch comment")
	from := strings.Index(editLine4, "world")
	if row[csv.ColKind] != "text" || row[csv.ColFromLine] != "4" || row[csv.ColFromCol] != fmt.Sprint(from) || row[csv.ColToCol] != fmt.Sprint(from+5) {
		t.Fatalf("comment from the touch button: %v%s", row, diag())
	}
}

// ---- Accept writes the file ----

// An exact suggestion for line 4 of the fixture: its original is the whole line.
const exactSuggestion = `[{"id":"s1","file":"edited.go","from_line":4,"to_line":4,"original":"\treturn \"hello world\"","proposed":"\treturn \"hi\"","note":"shorter"}]`

var acceptedFixture = strings.Replace(editFixture, "hello world", "hi", 1)

// reviewWithSuggestion opens edited.go in Reviewing mode with the exact
// suggestion on line 4. No agent is attached: nothing runs `watch`.
func reviewWithSuggestion(t *testing.T) *editSession {
	t.Helper()
	// --agent: the server then watches the store, so the suggestion shows live.
	p := bootChromeAgainstPrereview(t, 1200, 800, "--agent")
	diag := captureDiag(t, p)
	p.waitReady()
	p.clickFile("edited.go")
	s := &editSession{runningPrereview: p, diag: diag, file: filepath.Join(p.repo, "edited.go")}
	submitSuggestions(t, p.binary, p.repo, exactSuggestion)
	s.run("the suggestion shows", chromedp.WaitVisible(`.inline-suggestion button[name='acceptSuggestion']`, chromedp.ByQuery))
	return s
}

// waitFile waits for the reviewed file to hold want. Unlike waitDisk it does not
// read the editor, which is closed in Reviewing mode.
func (s *editSession) waitFile(want string) {
	s.t.Helper()
	var got []byte
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(25 * time.Millisecond) {
		if got, _ = os.ReadFile(s.file); string(got) == want {
			return
		}
	}
	s.t.Fatalf("disk file:\n got %q\nwant %q%s", got, want, s.diag())
}

func TestE2E_AcceptWritesFile(t *testing.T) {
	s := reviewWithSuggestion(t)
	s.run("accept", chromedp.Click(`button[name='acceptSuggestion']`, chromedp.ByQuery))
	s.waitFile(acceptedFixture)
	s.peekRow(4)
	var badge string
	s.run("the card says applied",
		chromedp.WaitVisible(`.inline-suggestion.is-applied .sg-verdict-badge.sg-accept`, chromedp.ByQuery),
		chromedp.Text(`.inline-suggestion.is-applied .sg-verdict-badge.sg-accept`, &badge, chromedp.ByQuery))
	if strings.TrimSpace(badge) != "applied" {
		t.Fatalf("badge = %q, want applied%s", badge, s.diag())
	}
	marks, _ := os.ReadFile(filepath.Join(s.store, "applied.jsonl"))
	if !strings.Contains(string(marks), `"by":"prereview"`) {
		t.Fatalf("applied.jsonl = %q, want the mark by prereview%s", marks, s.diag())
	}
}

func TestE2E_RevertRestoresOriginal(t *testing.T) {
	s := reviewWithSuggestion(t)
	s.run("accept", chromedp.Click(`button[name='acceptSuggestion']`, chromedp.ByQuery))
	s.waitFile(acceptedFixture)
	s.peekRow(4)
	s.run("revert",
		chromedp.WaitVisible(`button[name='requestRevert']`, chromedp.ByQuery),
		chromedp.Click(`button[name='requestRevert']`, chromedp.ByQuery))
	s.waitFile(editFixture)
	// Undecided again: the card offers Accept, on the restored line.
	s.run("the card is open for a decision again",
		chromedp.WaitVisible(`.inline-suggestion:not(.is-applied):not(.is-decided) button[name='acceptSuggestion']`, chromedp.ByQuery))
}

// A suggestion whose original is not the lines exactly (here it lacks the
// indent) still anchors, and prereview cannot write it. In the editor Accept is
// off and says why. In Reviewing mode Accept records the decision and leaves
// the file to the agent.
func TestE2E_AcceptEditedOriginalFallsBack(t *testing.T) {
	s := openEditorAgent(t)
	submitSuggestions(t, s.binary, s.repo, strings.Replace(exactSuggestion, `"original":"\t`, `"original":"`, 1))
	const accept = `.code.editing .inline-suggestion button[name='acceptSuggestion']`
	var off bool
	s.run("in the editor Accept is off, with the reason in view",
		// A suggestion arrives closed while the reviewer writes (M3): open it.
		chromedp.Click(`.code.editing .sg-closed-line button[name="openSuggestion"]`, chromedp.ByQuery),
		chromedp.WaitVisible(`.code.editing .inline-suggestion .sg-off-note`, chromedp.ByQuery),
		chromedp.Evaluate(`document.querySelector("`+accept+`").disabled`, &off))
	if !off {
		t.Fatalf("Accept is on for a suggestion prereview cannot write%s", s.diag())
	}
	s.viewAction("toggleEditing")
	s.run("accept in Reviewing mode",
		chromedp.WaitNotPresent(`.code.editing`, chromedp.ByQuery),
		chromedp.WaitVisible(`.inline-suggestion button[name='acceptSuggestion']:not([disabled])`, chromedp.ByQuery),
		chromedp.Click(`.inline-suggestion button[name='acceptSuggestion']`, chromedp.ByQuery))
	s.peekRow(4)
	var badge string
	s.run("the card says accepted",
		chromedp.WaitVisible(`.inline-suggestion .sg-verdict-badge.sg-accept`, chromedp.ByQuery),
		chromedp.Text(`.inline-suggestion .sg-verdict-badge.sg-accept`, &badge, chromedp.ByQuery))
	if strings.TrimSpace(badge) != "accepted" {
		t.Fatalf("badge = %q, want accepted (the agent applies it)%s", badge, s.diag())
	}
	if got, _ := os.ReadFile(s.file); string(got) != editFixture {
		t.Fatalf("the file changed on a fallback Accept: %q%s", got, s.diag())
	}
}

// ---- Keys and toolbar ----

const (
	keysMarkdown = "plain words\n- item\nlast\n"
	keysYAML     = "a:\n  b: 1\nc: 2\n"
)

// openEditorOn opens name in the editor, in a repo that holds a Markdown file,
// a YAML file indented by two spaces, and a Go file indented by tabs.
func openEditorOn(t *testing.T, name string) *editSession {
	t.Helper()
	dir := t.TempDir()
	runCmd(t, dir, "git", "init", "-q", "-b", "main")
	runCmd(t, dir, "git", "config", "user.email", "test@example.com")
	runCmd(t, dir, "git", "config", "user.name", "Test")
	runCmd(t, dir, "git", "config", "commit.gpgsign", "false")
	mustWrite(t, dir, "seed.txt", "seed\n")
	runCmd(t, dir, "git", "add", "-A")
	runCmd(t, dir, "git", "commit", "-q", "-m", "seed")
	mustWrite(t, dir, "notes.md", keysMarkdown)
	mustWrite(t, dir, "conf.yaml", keysYAML)
	mustWrite(t, dir, "edited.go", editFixture)
	p := bootChromeAgainstRepo(t, dir, 1200, 800)
	diag := captureDiag(t, p)
	p.waitReady()
	p.clickFile(name)
	p.viewAction("toggleEditing")
	s := &editSession{runningPrereview: p, diag: diag, file: filepath.Join(dir, name)}
	s.run("the editor opens", chromedp.WaitVisible(`.code.editing > .line-row`, chromedp.ByQuery))
	return s
}

// wantLegible fails when the label of the element at sel does not stand out
// from what is painted behind it. A button that is in the DOM, has a size and
// takes a click can still show nothing: its label had the colour of the page.
func (s *editSession) wantLegible(sel string) {
	s.t.Helper()
	var ratio float64
	s.run("measure the contrast of "+sel, chromedp.Evaluate(fmt.Sprintf(`(() => {
		const rgba = (c) => { const m = c.match(/[\d.]+/g).map(Number); return [m[0], m[1], m[2], m[3] ?? 1]; };
		const lum = ([r, g, b]) => { const f = (v) => { v /= 255; return v <= 0.03928 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4; };
			return 0.2126 * f(r) + 0.7152 * f(g) + 0.0722 * f(b); };
		const el = document.querySelector(%q);
		let back = [255, 255, 255, 1];
		for (let n = el; n; n = n.parentElement) {
			const c = rgba(getComputedStyle(n).backgroundColor);
			if (c[3] > 0.5) { back = c; break; }
		}
		const a = lum(rgba(getComputedStyle(el).color)), b = lum(back);
		return (Math.max(a, b) + 0.05) / (Math.min(a, b) + 0.05);
	})()`, sel), &ratio))
	if ratio < 3 {
		s.t.Fatalf("%s: contrast of the label on its background is %.2f, want 3 or more%s", sel, ratio, s.diag())
	}
}

// modKey dispatches Ctrl+key on the editor and reports whether the editor
// cancelled it. CDP cannot deliver a Ctrl chord as real keys.
func modKey(key string, cancelled *bool) chromedp.Action {
	return chromedp.Evaluate(fmt.Sprintf(`!document.querySelector('.code.editing').dispatchEvent(
		new KeyboardEvent('keydown', {key: %q, ctrlKey: true, bubbles: true, cancelable: true}))`, key), cancelled)
}

func TestE2E_EditMarkdownKeys(t *testing.T) {
	s := openEditorOn(t, "notes.md")
	var cancelled bool
	s.run("bold", s.selectInLine(0, "plain"), modKey("b", &cancelled))
	if !cancelled {
		t.Fatalf("Ctrl+B was left to the browser%s", s.diag())
	}
	s.waitDisk("**plain** words\n- item\nlast\n")

	s.run("paste a URL over a selection", s.selectInLine(0, "words"), chromedp.Evaluate(`(() => {
		const dt = new DataTransfer(); dt.setData('text/plain', 'https://example.com/a');
		document.querySelector('.code.editing').dispatchEvent(new InputEvent('beforeinput',
			{inputType: 'insertFromPaste', dataTransfer: dt, bubbles: true, cancelable: true}));
	})()`, nil))
	s.waitDisk("**plain** [words](https://example.com/a)\n- item\nlast\n")

	s.run("Enter continues the list", s.caret(1, len("- item")), chromedp.KeyEvent(kb.Enter), chromedp.KeyEvent("next"))
	s.waitDisk("**plain** [words](https://example.com/a)\n- item\n- next\nlast\n")

	s.run("Tab indents", s.caret(3, 0), chromedp.KeyEvent(kb.Tab))
	s.waitDisk("**plain** [words](https://example.com/a)\n- item\n- next\n  last\n")

	s.run("a bracket typed over a selection wraps it", s.selectInLine(3, "last"), chromedp.KeyEvent("("))
	s.waitDisk("**plain** [words](https://example.com/a)\n- item\n- next\n  (last)\n")
}

func TestE2E_EditToolbarKeepsSelection(t *testing.T) {
	s := openEditorOn(t, "notes.md")
	var out struct {
		Cancelled bool
		Selected  string
		Buttons   int
	}
	s.run("tap Italic with a word selected",
		chromedp.WaitVisible(`.edit-toolbar [data-editor-cmd="italic"]`, chromedp.ByQuery),
		s.selectInLine(0, "plain"),
		chromedp.Evaluate(`(() => {
			const b = document.querySelector('.edit-toolbar [data-editor-cmd="italic"]');
			const ok = b.dispatchEvent(new PointerEvent('pointerdown', {bubbles: true, cancelable: true}));
			return {Cancelled: !ok, Selected: getSelection().toString(), Buttons: Array.from(document.querySelectorAll('.edit-toolbar button')).filter(b => b.getClientRects().length > 0).length};
		})()`, &out))
	if !out.Cancelled || out.Selected != "plain" || out.Buttons != 11 {
		t.Fatalf("toolbar tap: %+v, want it cancelled, \"plain\" still selected, 11 buttons%s", out, s.diag())
	}
	s.wantLegible(`.edit-toolbar [data-editor-cmd="italic"]`)
	s.waitDisk("_plain_ words\n- item\nlast\n")
	// The selection is still the word, so a second tap takes the marks off.
	s.run("tap again", chromedp.Evaluate(`document.querySelector('.edit-toolbar [data-editor-cmd="italic"]').dispatchEvent(
		new PointerEvent('pointerdown', {bubbles: true, cancelable: true}))`, new(bool)))
	s.waitDisk(keysMarkdown)
	// A phone has no Ctrl+Z: Undo and Redo are buttons.
	tap := func(cmd string) chromedp.Action {
		return chromedp.Evaluate(`document.querySelector('.edit-toolbar [data-editor-cmd="`+cmd+`"]').dispatchEvent(
			new PointerEvent('pointerdown', {bubbles: true, cancelable: true}))`, new(bool))
	}
	s.run("tap Undo", tap("undo"))
	s.waitDisk("_plain_ words\n- item\nlast\n")
	s.run("tap Redo", tap("redo"))
	s.waitDisk(keysMarkdown)
}

func TestE2E_EditTabUsesFileIndent(t *testing.T) {
	t.Run("a Go file gets a tab, and only Undo and Redo in the toolbar", func(t *testing.T) {
		s := openEditorOn(t, "edited.go")
		var buttons int
		s.run("Tab", s.caret(3, 0), chromedp.KeyEvent(kb.Tab),
			chromedp.Evaluate(`Array.from(document.querySelectorAll('.edit-toolbar button')).filter(b => b.getClientRects().length > 0).length`, &buttons))
		s.waitDisk(strings.Replace(editFixture, "\treturn", "\t\treturn", 1))
		if buttons != 2 {
			t.Fatalf("a Go file shows %d toolbar buttons, want Undo and Redo%s", buttons, s.diag())
		}
		// Esc then Tab leaves the editor and changes no text.
		var inEditor bool
		s.run("Esc, Tab", chromedp.KeyEvent(kb.Escape), chromedp.KeyEvent(kb.Tab), chromedp.Sleep(300*time.Millisecond),
			chromedp.Evaluate(`document.activeElement === document.querySelector('.code.editing')`, &inEditor))
		if inEditor {
			t.Fatalf("Esc then Tab kept the focus in the editor%s", s.diag())
		}
		s.waitDisk(strings.Replace(editFixture, "\treturn", "\t\treturn", 1))
	})
	t.Run("a file indented by two spaces gets two spaces", func(t *testing.T) {
		s := openEditorOn(t, "conf.yaml")
		s.run("Tab", s.caret(2, 0), chromedp.KeyEvent(kb.Tab))
		s.waitDisk("a:\n  b: 1\n  c: 2\n")
		s.run("Enter keeps the indent", s.caret(2, len("  c: 2")), chromedp.KeyEvent(kb.Enter), chromedp.KeyEvent("d: 3"))
		s.waitDisk("a:\n  b: 1\n  c: 2\n  d: 3\n")
	})
}

// On a phone the open-items bar sticks to the top of the file, and so does the
// editor's toolbar. With both in the page the toolbar sits under the bar: it
// must not slide behind it when the file scrolls.
func TestE2E_EditPhoneToolbarWithStepper(t *testing.T) {
	p := bootChromeAgainstPrereview(t, 390, 844)
	diag := captureDiag(t, p)
	p.waitReadyAt(390, 844)
	p.clickFile("edited.go")
	p.clickLine(0, 4)
	s := &editSession{runningPrereview: p, diag: diag, file: filepath.Join(p.repo, "edited.go")}
	s.run("comment on line 4",
		chromedp.WaitVisible(`.composer textarea`, chromedp.ByQuery),
		chromedp.SendKeys(`.composer textarea`, "an open item", chromedp.ByQuery),
		chromedp.Click(`button[name='addComment']`, chromedp.ByQuery),
		chromedp.WaitVisible(`.inline-comment`, chromedp.ByQuery),
		chromedp.WaitVisible(`.ann-nav`, chromedp.ByQuery),
		chromedp.Click(`.file-head-actions button[name="toggleEditing"]`, chromedp.ByQuery),
		chromedp.WaitVisible(`.code.editing > .line-row`, chromedp.ByQuery),
	)
	// CDP cannot fill the clipboard, so the test fires the paste event itself.
	paste := fmt.Sprintf(`(() => {
		const dt = new DataTransfer();
		dt.setData('text/plain', %q);
		document.querySelector('.code.editing').dispatchEvent(
			new InputEvent('beforeinput', {inputType: 'insertFromPaste', dataTransfer: dt, cancelable: true, bubbles: true}));
		return true;
	})()`, strings.Repeat("// more\n", 120))
	s.run("paste 120 lines", s.caret(1, 0), chromedp.Evaluate(paste, new(bool)),
		chromedp.Poll(`document.querySelectorAll('.code.editing > .line-row').length > 100`, new(bool)))
	var seen struct {
		Scrolled           float64
		Undo, Stepper      bool
		UndoTop, NavBottom float64
	}
	s.run("scroll the file",
		chromedp.Evaluate(`(() => {
			let e = document.querySelector('.code.editing');
			while (e && !(e.scrollHeight > e.clientHeight + 50 && /auto|scroll/.test(getComputedStyle(e).overflowY))) e = e.parentElement;
			(e || document.scrollingElement).scrollTop = 600;
		})()`, nil),
		chromedp.Sleep(300*time.Millisecond),
		chromedp.Evaluate(`(() => {
			let e = document.querySelector('.code.editing');
			while (e && !(e.scrollTop > 0)) e = e.parentElement;
			const hit = (el) => { const r = el.getBoundingClientRect(); return el.contains(document.elementFromPoint(r.left + r.width / 2, r.top + r.height / 2)); };
			const undo = document.querySelector('.edit-toolbar [data-editor-cmd="undo"]');
			const nav = document.querySelector('.ann-nav');
			return {Scrolled: e ? e.scrollTop : 0, Undo: hit(undo), Stepper: hit(nav.querySelector('button')),
				UndoTop: undo.getBoundingClientRect().top, NavBottom: nav.getBoundingClientRect().bottom};
		})()`, &seen))
	if seen.Scrolled < 300 {
		t.Fatalf("the file did not scroll (%.0f)%s", seen.Scrolled, diag())
	}
	if !seen.Undo || !seen.Stepper || seen.UndoTop < seen.NavBottom-1 {
		t.Fatalf("after a scroll: Undo can be tapped=%v, the stepper can be tapped=%v, Undo top %.0f, bar bottom %.0f%s",
			seen.Undo, seen.Stepper, seen.UndoTop, seen.NavBottom, diag())
	}
}

// On a phone the comment box opens under its line, which can be behind the
// toolbar and the keyboard. iOS then scrolls the focused field itself, only
// until its caret clears the keyboard, which leaves the box behind the
// toolbar. The box must come to rest above the toolbar all the same.
func TestE2E_EditPhoneCommentBoxAboveToolbar(t *testing.T) {
	p := bootChromeAgainstPrereview(t, 1200, 800)
	diag := captureDiag(t, p)
	p.waitReady()
	p.clickFile("edited.go")
	if err := chromedp.Run(p.ctx, chromedp.Emulate(device.IPhone11), chromedp.Sleep(300*time.Millisecond)); err != nil {
		t.Fatalf("emulate phone: %v", err)
	}
	s := &editSession{runningPrereview: p, diag: diag, file: filepath.Join(p.repo, "edited.go")}
	// CDP cannot fill the clipboard, so the test fires the paste event itself.
	paste := fmt.Sprintf(`(() => {
		const dt = new DataTransfer();
		dt.setData('text/plain', %q);
		document.querySelector('.code.editing').dispatchEvent(
			new InputEvent('beforeinput', {inputType: 'insertFromPaste', dataTransfer: dt, cancelable: true, bubbles: true}));
		return true;
	})()`, strings.Repeat("// more\n", 80))
	s.run("open the editor on a long file",
		chromedp.Click(`.file-head-actions button[name="toggleEditing"]`, chromedp.ByQuery),
		chromedp.WaitVisible(`.code.editing > .line-row`, chromedp.ByQuery),
		s.caret(1, 0), chromedp.Evaluate(paste, new(bool)),
		chromedp.Poll(`document.querySelectorAll('.code.editing > .line-row').length > 80`, new(bool)),
	)
	// The caret's line sits just above the toolbar, so the box opens behind
	// it. iosScroll is the model of iOS: once the box has the focus, the page
	// scrolls until the top of the box shows above the toolbar and no further.
	const iosScroll = `(() => {
		const bar = document.querySelector('.edit-toolbar');
		const under = (el) => el.getBoundingClientRect().top - bar.getBoundingClientRect().top;
		const scroller = (el) => { let e = el; while (e && !(e.scrollHeight > e.clientHeight + 50 && /auto|scroll/.test(getComputedStyle(e).overflowY))) e = e.parentElement; return e || document.scrollingElement; };
		const row = document.querySelectorAll('.code.editing > .line-row')[40];
		scroller(row).scrollTop += row.getBoundingClientRect().bottom - bar.getBoundingClientRect().top + 10;
		new MutationObserver((_, o) => {
			const box = document.querySelector('.code.editing .edit-cards .composer');
			if (!box) return;
			o.disconnect();
			setTimeout(() => { scroller(box).scrollTop += under(box) + 30; }, 60);
		}).observe(document.querySelector('.code.editing'), {childList: true, subtree: true});
		return true;
	})()`
	var at struct {
		Bottom, BarTop, Top, ViewT float64
		Undo                       bool
	}
	s.run("comment on a line by the toolbar",
		s.caret(40, 2), chromedp.Evaluate(iosScroll, new(bool)),
		chromedp.Evaluate(`document.querySelector('.edit-toolbar .edit-toolbar-comment').dispatchEvent(
			new PointerEvent('pointerdown', {bubbles: true, cancelable: true, pointerType: 'touch'}))`, new(bool)),
		chromedp.WaitVisible(editComposer, chromedp.ByQuery),
		chromedp.Sleep(900*time.Millisecond),
		chromedp.Evaluate(`(() => { const r = document.querySelector('.code.editing .edit-cards .composer').getBoundingClientRect();
			const undo = document.querySelector('.edit-toolbar [data-editor-cmd="undo"]'), u = undo.getBoundingClientRect();
			return {Bottom: r.bottom, Top: r.top, ViewT: visualViewport.offsetTop, BarTop: document.querySelector('.edit-toolbar').getBoundingClientRect().top,
				Undo: undo.contains(document.elementFromPoint(u.left + u.width / 2, u.top + u.height / 2))}; })()`, &at))
	if at.Bottom > at.BarTop+1 || at.Top < at.ViewT || !at.Undo {
		t.Fatalf("the comment box %+v: want all of it between the top of the screen and the toolbar, and the toolbar not covered%s", at, diag())
	}
}
