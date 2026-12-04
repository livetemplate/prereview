//go:build browser

package e2e

// #304 M1b: another writer changes the file while the editor is open.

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
)

// heldReplyDelay is how long a test holds server replies back, and
// drainHeldReplies is the wait before it stops holding them: a reply already
// held must land before a later one that is not held, or frames apply out of
// order, which a real socket never does.
const (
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
	s.run("type", s.caret(3, len("\treturn \"hello")), chromedp.KeyEvent(" big"))
	s.waitDisk(strings.Replace(editFixture, "hello world", "hello big world", 1))

	// Hold server replies back, so the editor cannot show the outside change
	// before the reviewer types again.
	s.run("hold replies", chromedp.Evaluate(fmt.Sprintf(`window.__wsDelay = %d`, heldReplyDelay), nil))
	s.outsideWrite(func(text string) string {
		return strings.Replace(text, "\treturn \"hello big world\"", "\treturn \"written by the agent\"", 1)
	})
	s.run("type in the same line", chromedp.Sleep(1200*time.Millisecond), chromedp.KeyEvent("!"))
	mine := strings.Replace(editFixture, "hello world", "hello big! world", 1)
	var got []byte
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(25 * time.Millisecond) {
		if got, _ = os.ReadFile(s.file); string(got) == mine {
			break
		}
	}
	if string(got) != mine {
		t.Fatalf("the reviewer's text did not stay on disk:\n got %q\nwant %q%s", got, mine, s.diag())
	}

	var card struct{ Text, Row string }
	s.run("the card shows under the line",
		chromedp.Sleep(drainHeldReplies),
		chromedp.Evaluate(`window.__wsDelay = 0`, nil),
		chromedp.WaitVisible(`.code.editing .edit-cards button[name="useDiskText"]`, chromedp.ByQuery),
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
		chromedp.WaitNotPresent(`.code.editing .edit-cards button[name="useDiskText"]`, chromedp.ByQuery))
}

// "Use the text from disk" writes the other writer's line, and Undo brings the
// reviewer's text back.
func TestE2E_EditClashUseAgentText(t *testing.T) {
	s := openEditorAgent(t)
	s.run("type", s.caret(3, len("\treturn \"hello")), chromedp.KeyEvent(" big"))
	mine := strings.Replace(editFixture, "hello world", "hello big world", 1)
	s.waitDisk(mine)
	s.run("hold replies", chromedp.Evaluate(fmt.Sprintf(`window.__wsDelay = %d`, heldReplyDelay), nil))
	s.outsideWrite(func(text string) string {
		return strings.Replace(text, "\treturn \"hello big world\"", "\treturn \"written by the agent\"", 1)
	})
	s.run("type in the same line", chromedp.Sleep(1200*time.Millisecond), chromedp.KeyEvent("!"),
		chromedp.Sleep(drainHeldReplies),
		chromedp.Evaluate(`window.__wsDelay = 0`, nil),
		chromedp.WaitVisible(`.code.editing .edit-cards button[name="useDiskText"]`, chromedp.ByQuery))
	mine = strings.Replace(mine, "hello big world", "hello big! world", 1)

	s.run("use the text from disk", chromedp.Click(`.code.editing .edit-cards button[name="useDiskText"]`, chromedp.ByQuery))
	theirs := strings.Replace(mine, "\treturn \"hello big! world\"", "\treturn \"written by the agent\"", 1)
	s.waitDisk(theirs)
	s.run("the card is gone", chromedp.WaitNotPresent(`.code.editing .edit-cards .inline-suggestion`, chromedp.ByQuery))

	s.run("undo", chromedp.Evaluate(`document.querySelector('.code.editing').focus()`, nil), s.chord(false))
	s.waitDisk(mine)
}
