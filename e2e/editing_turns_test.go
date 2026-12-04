//go:build browser

package e2e

// #304: the editor and other writers: another program's change, the reviewer
// and the agent taking turns, a save from another editor, Open in editor.

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"

	"github.com/livetemplate/prereview/internal/review"
)

// heldReplyDelay is how long a test holds server replies back, and
// drainHeldReplies is the wait before it stops holding them: a reply already
// held must land before a later one that is not held, or frames apply out of
// order, which a real socket never does.
const (
	// The selectors the turn tests share.
	useDiskTextButton = `.code.editing .edit-cards button[name="useDiskText"]`
	editorTurnNote    = `.file-turn`

	heldReplyDelay   = 2500
	drainHeldReplies = (heldReplyDelay + 700) * time.Millisecond
)

// openEditorAgent is openEditor in agent mode, where the server watches the
// reviewed files, with the slow-reply wrapper installed.
func openEditorAgent(t *testing.T) *editSession {
	t.Helper()
	p := bootChromeAgainstPrereview(t, 1200, 800, "--agent")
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
	s.run("open the editor", chromedp.WaitVisible(`.code.editing > .line-row`, chromedp.ByQuery))
	return s
}

// outsideWrite rewrites the file as another program does: it reads what is on
// disk and writes the whole file back with one change.
func (s *editSession) outsideWrite(change func(string) string) string {
	s.t.Helper()
	data, err := os.ReadFile(s.file)
	if err != nil {
		s.t.Fatal(err)
	}
	next := change(string(data))
	if err := os.WriteFile(s.file, []byte(next), 0o644); err != nil {
		s.t.Fatal(err)
	}
	return next
}

func (s *editSession) chord(shift bool) chromedp.Action {
	return chromedp.Evaluate(fmt.Sprintf(`document.querySelector('.code.editing').dispatchEvent(
		new KeyboardEvent('keydown', {key: 'z', ctrlKey: true, shiftKey: %v, bubbles: true, cancelable: true}))`, shift), new(bool))
}

// waitEditor waits for the editor to show want, without touching the disk.
func (s *editSession) waitEditor(want string) {
	s.t.Helper()
	var shown string
	for end := time.Now().Add(8 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		if shown = strings.Join(s.lines(), "\n") + "\n"; shown == want {
			return
		}
	}
	s.t.Fatalf("editor text:\n got %q\nwant %q%s", shown, want, s.diag())
}

// clash makes both writers change line 4: the reviewer types " big", another
// program rewrites the line to theirLine, and the reviewer types "!" before
// the editor has shown that change (server replies are held back meanwhile).
// It returns the file as the reviewer's text leaves it, once the card is up.
func (s *editSession) clash(theirLine string) (mine string) {
	s.t.Helper()
	s.run("type", s.caret(3, len("\treturn \"hello")), chromedp.KeyEvent(" big"))
	s.waitDisk(strings.Replace(editFixture, "hello world", "hello big world", 1))
	s.run("hold replies", chromedp.Evaluate(fmt.Sprintf(`window.__wsDelay = %d`, heldReplyDelay), nil))
	s.outsideWrite(func(text string) string {
		return strings.Replace(text, "\treturn \"hello big world\"", theirLine, 1)
	})
	s.run("type in the same line", chromedp.Sleep(1200*time.Millisecond), chromedp.KeyEvent("!"),
		chromedp.Sleep(drainHeldReplies),
		chromedp.Evaluate(`window.__wsDelay = 0`, nil),
		chromedp.WaitVisible(useDiskTextButton, chromedp.ByQuery))
	mine = strings.Replace(editFixture, "hello world", "hello big! world", 1)
	if got, _ := os.ReadFile(s.file); string(got) != mine {
		s.t.Fatalf("the reviewer's text did not stay on disk:\n got %q\nwant %q%s", got, mine, s.diag())
	}
	return mine
}

// Another writer changes other lines of the open file. The editor shows them
// with no reload and no notice to tap; the caret and the undo history stay.
func TestE2E_EditAgentWritesMeanwhile(t *testing.T) {
	s := openEditorAgent(t)
	s.run("type", s.caret(3, len("\treturn \"hello")), chromedp.KeyEvent(" big"))
	typed := strings.Replace(editFixture, "hello world", "hello big world", 1)
	s.waitDisk(typed)

	agent := s.outsideWrite(func(text string) string {
		return strings.Replace(text, "package edited\n", "// Package edited greets.\npackage edited\n", 1) + "// the end\n"
	})
	s.waitEditor(agent)
	var notice bool
	s.run("no refresh notice", chromedp.Evaluate(`!!document.querySelector('button[name="refreshDiff"]')`, &notice))
	if notice {
		t.Fatalf("the editor shows the refresh notice for a change it already took%s", s.diag())
	}

	// The caret did not move: it is still in the line's text, after " big".
	var where string
	s.run("read the caret", chromedp.Evaluate(`(() => {
		const sel = getSelection(), n = sel.focusNode;
		const el = n && (n.nodeType === 1 ? n : n.parentElement);
		if (!el) return 'no selection';
		const c = el.closest('.content'), row = el.closest('.line-row');
		if (!c) return 'outside a line text: ' + el.className + ' in row ' + (row ? row.getAttribute('data-key') : 'none') + ', active=' + document.activeElement.className;
		const r = document.createRange(); r.selectNodeContents(c); r.setEnd(n, sel.focusOffset);
		return c.textContent.slice(0, r.toString().length);
	})()`, &where))
	if where != "\treturn \"hello big" {
		t.Fatalf("the caret moved when the outside change landed: %q%s", where, s.diag())
	}
	s.run("type again", chromedp.KeyEvent("!"))
	withBang := strings.Replace(agent, "hello big world", "hello big! world", 1)
	s.waitDisk(withBang)

	// Undo takes back the reviewer's key and keeps the other writer's lines;
	// one more undo takes back the other writer's change.
	s.run("undo the key", s.chord(false))
	s.waitDisk(agent)
	s.run("undo the outside change", s.chord(false))
	s.waitDisk(typed)
}

// Another writer changes the line the reviewer is typing in, and the reviewer's
// next keys go out before the editor has shown that change. The reviewer's
// text stays in the file, and the other text is offered on a card.
func TestE2E_EditSameLineClash(t *testing.T) {
	s := openEditorAgent(t)
	s.clash("\treturn \"written by the agent\"")

	var card struct{ Text, Row string }
	s.run("the card shows under the line",
		chromedp.Evaluate(`(() => {
			const c = document.querySelector('.code.editing .edit-cards .inline-suggestion');
			return {Text: c.textContent, Row: c.closest('.line-row').querySelector('.content').textContent};
		})()`, &card))
	if !strings.Contains(card.Text, "written by the agent") || !strings.Contains(card.Text, "changed on disk") || !strings.Contains(card.Row, "hello big! world") {
		t.Fatalf("clash card: text=%q under row %q%s", card.Text, card.Row, s.diag())
	}
	record, _ := os.ReadFile(filepath.Join(s.store, "suggestions.jsonl"))
	if !strings.Contains(string(record), `"origin":"clash"`) || !strings.Contains(string(record), "written by the agent") {
		t.Fatalf("suggestions.jsonl has no clash record: %s%s", record, s.diag())
	}

	// After one more edit of the line, the card no longer matches the file: its
	// button is off.
	s.run("edit the line again", s.caret(3, len("\treturn \"hello big!")), chromedp.KeyEvent("?"),
		chromedp.WaitNotPresent(useDiskTextButton, chromedp.ByQuery))
}

// "Use the text from disk" writes the other writer's line, and Undo brings the
// reviewer's text back.
func TestE2E_EditClashUseAgentText(t *testing.T) {
	s := openEditorAgent(t)
	mine := s.clash("\treturn \"written by the agent\"")

	s.run("use the text from disk", chromedp.Click(useDiskTextButton, chromedp.ByQuery))
	theirs := strings.Replace(mine, "\treturn \"hello big! world\"", "\treturn \"written by the agent\"", 1)
	s.waitDisk(theirs)
	s.run("the card is gone", chromedp.WaitNotPresent(`.code.editing .edit-cards .inline-suggestion`, chromedp.ByQuery))

	s.run("undo", chromedp.Evaluate(`document.querySelector('.code.editing').focus()`, nil), s.chord(false))
	s.waitDisk(mine)
}

// agentCursor stamps agent-cursor.json as `prereview watch` does: waiting (a
// blocked watch, attached) or delivered (it took a batch and left).
func (s *editSession) agentCursor(state string, deliveredSeq int) {
	s.t.Helper()
	stampCursor(s.t, s.runningPrereview, review.AgentCursor{Mode: review.AgentCursorWatch, State: state, DeliveredSeq: deliveredSeq})
}

// While the reviewer edits, a line above the text says that the agent waits.
// It goes when the hold runs out.
func TestE2E_EditHoldPill(t *testing.T) {
	t.Setenv("PREREVIEW_EDIT_HOLD", "2s")
	s := openEditorAgent(t)
	var note string
	s.run("no note before the first edit", chromedp.Evaluate(`(document.querySelector('`+editorTurnNote+`') || {textContent: ''}).textContent`, &note))
	if note != "" {
		t.Fatalf("turn note before any edit: %q%s", note, s.diag())
	}
	s.run("type", s.caret(3, len("\treturn \"hello")), chromedp.KeyEvent(" big"),
		chromedp.WaitVisible(editorTurnNote, chromedp.ByQuery),
		chromedp.Evaluate(`document.querySelector('`+editorTurnNote+`').textContent`, &note))
	if !strings.Contains(note, "The agent waits while you write") {
		t.Fatalf("turn note while editing: %q%s", note, s.diag())
	}
	s.run("the note goes when the hold ends", chromedp.WaitNotVisible(editorTurnNote, chromedp.ByQuery))
	// The typed text and the caret are untouched by the note coming and going.
	s.run("type again", chromedp.KeyEvent("!"))
	s.waitDisk(strings.Replace(editFixture, "hello world", "hello big! world", 1))
}

// While the agent works on a batch the Edit button is off with the reason, and
// an open editor is read-only. Both open again with no reload: when the agent
// goes quiet, and when it comes back for more.
func TestE2E_EditLockedWhileAgentWorks(t *testing.T) {
	t.Setenv("PREREVIEW_AGENT_IDLE", "3s")
	p := bootChromeAgainstPrereview(t, 1200, 800, "--agent")
	diag := captureDiag(t, p)
	p.waitReady()
	p.clickFile("edited.go")
	s := &editSession{runningPrereview: p, diag: diag, file: filepath.Join(p.repo, "edited.go")}
	editButton := func() (title string, disabled bool) {
		t.Helper()
		var out struct {
			Title    string
			Disabled bool
		}
		s.run("read the Edit button", chromedp.Evaluate(`(() => {
			// While the agent works, the Edit button is the lock (askUnlock).
			const lock = document.querySelector('.file-head-actions button[name="askUnlock"]');
			const b = lock || document.querySelector('.file-head-actions button[name="toggleEditing"]');
			return {Title: b.closest('form').title, Disabled: !!lock || b.disabled};
		})()`, &out))
		return out.Title, out.Disabled
	}

	// An agent is blocked in watch; the reviewer saves a comment; the batch goes out.
	s.agentCursor(review.AgentCursorWaiting, -1)
	s.run("let the server see the agent", chromedp.Sleep(1500*time.Millisecond))
	p.clickLine(0, 4)
	s.run("save a comment",
		chromedp.WaitVisible(`.composer textarea`, chromedp.ByQuery),
		chromedp.SendKeys(`.composer textarea`, "please rename this", chromedp.ByQuery),
		chromedp.Click(`button[name='addComment']`, chromedp.ByQuery),
		chromedp.WaitVisible(`.inline-comment`, chromedp.ByQuery),
	)
	// The batch goes out to the attached agent after the save's debounce, and
	// the turn passes with it. Only then does the watch leave with the batch.
	var title string
	var off bool
	for end := time.Now().Add(6 * time.Second); time.Now().Before(end) && !off; time.Sleep(100 * time.Millisecond) {
		title, off = editButton()
	}
	s.agentCursor(review.AgentCursorDelivered, 1)
	// A phone shows no tooltip: the reason is also a line under the file header,
	// in Reviewing mode too, and the pencil turns into a lock.
	var shown struct {
		Note string
		Lock bool
	}
	s.run("read the lock's signs", chromedp.Evaluate(`({
		Note: (document.querySelector('.file-turn') || {textContent: ''}).textContent,
		Lock: (document.querySelector('.file-head-actions button[name="askUnlock"] svg path') || {getAttribute: () => ''}).getAttribute('d').startsWith('M7 11V8'),
	})`, &shown))
	if !strings.Contains(shown.Note, "Editing is locked") || !shown.Lock {
		t.Fatalf("in Reviewing mode with the agent working: note=%q lock icon=%v%s", shown.Note, shown.Lock, diag())
	}
	if !off || !strings.Contains(title, "The agent is working") {
		events, _ := os.ReadFile(filepath.Join(s.store, "events.jsonl"))
		t.Fatalf("Edit while the agent works: disabled=%v title=%q\nevents: %s%s", off, title, events, diag())
	}

	// No sign of work for PREREVIEW_AGENT_IDLE: the button turns on by itself.
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end) && off; time.Sleep(100 * time.Millisecond) {
		title, off = editButton()
	}
	if off {
		t.Fatalf("Edit stayed off after the agent went quiet: %q%s", title, diag())
	}

	// The reviewer opens the editor; the agent then writes late. The editor
	// locks in place: read-only, with the reason above the text.
	p.viewAction("toggleEditing")
	s.run("open the editor", chromedp.WaitVisible(`.code.editing > .line-row`, chromedp.ByQuery))
	s.outsideWrite(func(text string) string { return text + "// written late by the agent\n" })
	var locked struct {
		Editable, Note string
	}
	s.run("the editor locks",
		chromedp.WaitVisible(`.code.editing.is-locked`, chromedp.ByQuery),
		chromedp.Evaluate(`({Editable: document.querySelector('.code.editing').getAttribute('data-locked') || '', Note: (document.querySelector('`+editorTurnNote+`') || {textContent: ''}).textContent})`, &locked))
	if locked.Editable != "1" || !strings.Contains(locked.Note, "The agent is working") {
		t.Fatalf("locked editor: data-locked=%q note=%q%s", locked.Editable, locked.Note, diag())
	}
	before, _ := os.ReadFile(s.file)
	// Keys do nothing: no text, and no page shortcut either (z, j and e are all
	// shortcuts when the caret is not in a text field).
	shownBefore := strings.Join(s.lines(), "\n")
	s.run("typing does nothing", s.caret(0, 0), chromedp.KeyEvent("zje"), chromedp.Sleep(600*time.Millisecond))
	if after, _ := os.ReadFile(s.file); string(after) != string(before) {
		t.Fatalf("typing changed the file while the editor was locked: %q%s", after, diag())
	}
	if shown := strings.Join(s.lines(), "\n"); shown != shownBefore {
		t.Fatalf("typing changed the locked editor's text:\n got %q\nwant %q%s", shown, shownBefore, diag())
	}

	// The agent runs watch again: the editor opens in place.
	s.agentCursor(review.AgentCursorWaiting, 1000)
	var stillLocked bool
	s.run("the editor opens",
		chromedp.WaitNotPresent(`.code.editing.is-locked`, chromedp.ByQuery),
		chromedp.Evaluate(`document.querySelector('.code.editing').hasAttribute('data-locked')`, &stillLocked))
	if stillLocked {
		t.Fatalf("after the agent came back the editor is still locked%s", diag())
	}
	s.run("typing works again", s.caret(0, 0), chromedp.KeyEvent("// "))
	s.waitDisk("// " + string(before))
}

// A save from another editor is the reviewer's own: the page shows it with no
// reload and no refresh notice, in Reviewing mode and in Editing mode, and the
// file header says where the edit came from.
func TestE2E_OutsideEditShowsLive(t *testing.T) {
	t.Setenv("PREREVIEW_EDIT_HOLD", "4s")
	p := bootChromeAgainstPrereview(t, 1200, 800, "--agent")
	diag := captureDiag(t, p)
	p.waitReady()
	p.clickFile("edited.go")
	s := &editSession{runningPrereview: p, diag: diag, file: filepath.Join(p.repo, "edited.go")}
	type header struct {
		Note    string
		Refresh bool
		Text    string
	}
	read := func(textJS string) header {
		t.Helper()
		var h header
		s.run("read the page", chromedp.Evaluate(fmt.Sprintf(`({
			Note: (document.querySelector('.file-turn') || {textContent: ''}).textContent,
			Refresh: !!document.querySelector('button[name="refreshDiff"]'),
			Text: %s,
		})`, textJS), &h))
		return h
	}
	const reviewText = `Array.from(document.querySelectorAll('.code .line.add [data-line-text], .code .line.ctx [data-line-text]')).map(e => e.textContent).join('\n')`
	const editText = `Array.from(document.querySelectorAll('.code.editing > .line-row > .content')).map(e => e.textContent).join('\n')`

	// Reviewing mode. An agent is blocked in watch, so the save cannot be its own.
	s.agentCursor(review.AgentCursorWaiting, -1)
	s.run("let the server see the agent", chromedp.Sleep(1500*time.Millisecond))
	s.outsideWrite(func(text string) string { return text + "// saved in vim\n" })
	var h header
	for end := time.Now().Add(6 * time.Second); time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
		if h = read(reviewText); strings.Contains(h.Text, "// saved in vim") {
			break
		}
	}
	if !strings.Contains(h.Text, "// saved in vim") || h.Refresh || !strings.Contains(h.Note, "Edited in another editor") {
		t.Fatalf("Reviewing mode after an outside save: note=%q refresh notice=%v text=%q%s", h.Note, h.Refresh, h.Text, diag())
	}

	// Editing mode: the same, and the note goes when the hold ends.
	p.viewAction("toggleEditing")
	s.run("open the editor", chromedp.WaitVisible(`.code.editing > .line-row`, chromedp.ByQuery))
	s.agentCursor(review.AgentCursorWaiting, -1) // a fresh heartbeat
	s.run("let the server see the heartbeat", chromedp.Sleep(1200*time.Millisecond))
	s.outsideWrite(func(text string) string { return text + "// saved again\n" })
	for end := time.Now().Add(6 * time.Second); time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
		if h = read(editText); strings.Contains(h.Text, "// saved again") {
			break
		}
	}
	if !strings.Contains(h.Text, "// saved again") || h.Refresh || !strings.Contains(h.Note, "Edited in another editor") {
		t.Fatalf("Editing mode after an outside save: note=%q refresh notice=%v text=%q%s", h.Note, h.Refresh, h.Text, diag())
	}
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end) && h.Note != ""; time.Sleep(200 * time.Millisecond) {
		h = read(editText)
	}
	if h.Note != "" {
		t.Fatalf("the note stayed after the hold ended: %q%s", h.Note, diag())
	}
}

// Both editors stay open. A save from the other editor to the line the reviewer
// is typing in keeps the typed text and offers the saved text on a card.
func TestE2E_OutsideEditAndTypingClash(t *testing.T) {
	s := openEditorAgent(t)
	// An agent blocked in watch: the save is then the reviewer's, from another editor.
	s.agentCursor(review.AgentCursorWaiting, -1)
	s.run("let the server see the agent", chromedp.Sleep(1500*time.Millisecond))
	s.clash("\treturn \"saved in vim\"")
	var card, note string
	s.run("read the card", chromedp.Evaluate(`document.querySelector('.code.editing .edit-cards .inline-suggestion').textContent`, &card),
		chromedp.Evaluate(`(document.querySelector('.file-turn') || {textContent: ''}).textContent`, &note))
	if !strings.Contains(card, "saved in vim") || !strings.Contains(note, "Edited in another editor") {
		t.Fatalf("card=%q header note=%q%s", card, note, s.diag())
	}
}

// With an editor chosen, the file header links to the file in that editor at
// the line the reviewer is on, on a phone too. With none, there is no link.
func TestE2E_OpenInEditorLink(t *testing.T) {
	href := func(t *testing.T, editor string, w, h int) (link string, shown bool, repo string) {
		t.Helper()
		repo = setupFixtureRepo(t)
		if editor != "" {
			prefs := filepath.Join(filepath.Dir(repo), "prereview-ui-prefs.json")
			if err := os.WriteFile(prefs, []byte(fmt.Sprintf(`{"editor":%q}`, editor)), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		p := bootChromeAgainstRepo(t, repo, w, h)
		diag := captureDiag(t, p)
		p.waitReadyAt(w, h)
		p.clickFile("edited.go")
		var out struct {
			Href  string
			Shown bool
		}
		ctx, cancel := context.WithTimeout(p.ctx, 10*time.Second)
		defer cancel()
		if err := chromedp.Run(ctx, chromedp.Sleep(400*time.Millisecond), chromedp.Evaluate(`(() => {
			const a = document.querySelector('.file-head-actions a.file-head-open');
			if (!a) return {Href: '', Shown: false};
			const r = a.getBoundingClientRect();
			return {Href: a.getAttribute('href'), Shown: r.width > 0 && r.right <= innerWidth};
		})()`, &out)); err != nil {
			t.Fatalf("read the link: %v%s", err, diag())
		}
		return out.Href, out.Shown, repo
	}
	t.Run("no editor chosen", func(t *testing.T) {
		if link, _, _ := href(t, "", 1200, 800); link != "" {
			t.Fatalf("a link with no editor chosen: %q", link)
		}
	})
	for _, size := range [][2]int{{1200, 800}, {390, 844}} {
		t.Run(fmt.Sprintf("VS Code at %d", size[0]), func(t *testing.T) {
			link, shown, repo := href(t, "vscode", size[0], size[1])
			if want := "vscode://file" + filepath.Join(repo, "edited.go") + ":"; !strings.HasPrefix(link, want) || !shown {
				t.Fatalf("link=%q shown=%v, want prefix %q on screen", link, shown, want)
			}
		})
	}
}

// The lock is a button. Tapping it asks whether to pause the agent and edit
// now; "Pause and edit" opens the editor and shows the paused queue.
func TestE2E_EditUnlockPausesAgent(t *testing.T) {
	p := bootChromeAgainstPrereview(t, 390, 844, "--agent")
	diag := captureDiag(t, p)
	p.waitReadyAt(390, 844)
	p.clickFile("edited.go")
	s := &editSession{runningPrereview: p, diag: diag, file: filepath.Join(p.repo, "edited.go")}
	s.agentCursor(review.AgentCursorWaiting, -1)
	s.run("let the server see the agent", chromedp.Sleep(1500*time.Millisecond))
	addLineComment(t, p, 0, 4, "please rename this")

	const lockButton = `.file-head-actions button[name="askUnlock"]`
	var note string
	s.run("the lock shows, and tapping it asks",
		chromedp.WaitVisible(lockButton, chromedp.ByQuery),
		chromedp.Evaluate(`document.querySelector('.file-turn').textContent`, &note),
		chromedp.Click(lockButton, chromedp.ByQuery),
		chromedp.WaitVisible(`.unlock-prompt button[name="unlockAndPause"]`, chromedp.ByQuery),
	)
	if !strings.Contains(note, "Editing is locked") {
		t.Fatalf("turn line while locked: %q%s", note, diag())
	}
	// The two answers sit side by side at one height, each on one line of text,
	// inside the viewport.
	var box struct {
		Top1, Top2, H1, H2, Right, Width float64
		Lines1, Lines2                   int
	}
	s.run("measure the buttons", chromedp.Evaluate(`(() => {
		const a = document.querySelector('.unlock-prompt button[name="unlockAndPause"]').getBoundingClientRect();
		const b = document.querySelector('.unlock-prompt button[name="cancelUnlock"]').getBoundingClientRect();
		const lines = r => Math.round(r.height / 20);
		return {Top1: a.top, Top2: b.top, H1: a.height, H2: b.height, Right: b.right, Width: innerWidth, Lines1: lines(a), Lines2: lines(b)};
	})()`, &box))
	if box.Top1 != box.Top2 || box.H1 != box.H2 || box.H1 > 40 || box.Right > box.Width {
		t.Fatalf("unlock buttons: tops %.0f/%.0f heights %.0f/%.0f right %.0f of %.0f%s", box.Top1, box.Top2, box.H1, box.H2, box.Right, box.Width, diag())
	}
	if shot := os.Getenv("EDIT_SHOT"); shot != "" {
		var png []byte
		s.run("screenshot", chromedp.CaptureScreenshot(&png))
		_ = os.WriteFile(shot, png, 0o644)
	}

	// "Keep waiting" closes the question and keeps the lock.
	s.run("keep waiting",
		chromedp.Click(`.unlock-prompt button[name="cancelUnlock"]`, chromedp.ByQuery),
		chromedp.WaitNotPresent(`.unlock-prompt`, chromedp.ByQuery),
		chromedp.WaitVisible(lockButton, chromedp.ByQuery),
	)

	// The Unlock button on the turn line asks the same question.
	var locked bool
	s.run("pause and edit",
		chromedp.Click(`.file-turn button[name="askUnlock"]`, chromedp.ByQuery),
		chromedp.WaitVisible(`.unlock-prompt button[name="unlockAndPause"]`, chromedp.ByQuery),
		chromedp.Click(`.unlock-prompt button[name="unlockAndPause"]`, chromedp.ByQuery),
		chromedp.WaitVisible(`.code.editing > .line-row`, chromedp.ByQuery),
		chromedp.WaitVisible(`.paused-prompt`, chromedp.ByQuery),
		chromedp.Evaluate(`document.querySelector('.code.editing').hasAttribute('data-locked') || !!document.querySelector('.unlock-prompt')`, &locked),
	)
	if locked {
		t.Fatalf("after Pause and edit the editor is still locked, or the question is still open%s", diag())
	}
	s.run("type", s.caret(3, len("\treturn \"hello")), chromedp.KeyEvent(" big"))
	s.waitDisk(strings.Replace(editFixture, "hello world", "hello big world", 1))
}
