//go:build browser

// Browser tests for #304 M3: Checks and agent suggestions while you write.
//
// Run: go test -tags=browser -run 'TestE2E_Edit(Checks|Finding|Judge)' ./e2e/...

package e2e

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
)

// The marks of the selected check, in the editor.
const editFindingMarks = `.code.editing mark.check-finding`

// openEditorOnFinding opens notes.md of the Checks fixture in Editing mode with
// the filler-intensifiers check selected. That check's one finding is "very"
// on line 40, and only a selected check draws its marks in the text.
func openEditorOnFinding(t *testing.T) *editSession {
	t.Helper()
	repo := setupFixtureRepoChecks(t, "notes.md")
	p := bootChromeAgainstRepo(t, repo, 1200, 800)
	diag := captureDiag(t, p)
	p.waitReady()
	s := &editSession{runningPrereview: p, diag: diag, file: filepath.Join(repo, "notes.md")}
	row := pageRow("filler-intensifiers")
	s.run("show the check in the file",
		chromedp.Click(`.library-trigger`, chromedp.ByQuery),
		chromedp.Click(checksTab, chromedp.ByQuery),
		chromedp.WaitVisible(row, chromedp.ByQuery),
		chromedp.Click(row+` .ckp-row-head`, chromedp.ByQuery),
		chromedp.WaitVisible(row+` .ckp-file[data-key="ckp-file-notes.md"]`, chromedp.ByQuery),
		chromedp.Click(row+` .ckp-file[data-key="ckp-file-notes.md"] .ckp-show button`, chromedp.ByQuery),
		chromedp.WaitNotPresent(`.library`, chromedp.ByQuery),
		chromedp.WaitVisible(`.ck-strip:not(.is-idle)`, chromedp.ByQuery),
	)
	p.viewAction("toggleEditing")
	s.run("open the editor", chromedp.WaitVisible(`.code.editing > .line-row`, chromedp.ByQuery),
		chromedp.WaitVisible(editFindingMarks, chromedp.ByQuery))
	return s
}

// markedLines lists the text of each editor line that holds a finding mark.
func (s *editSession) markedLines() []string {
	s.t.Helper()
	var out []string
	s.run("read the marked lines", chromedp.Evaluate(`Array.from(document.querySelectorAll('`+editFindingMarks+`')).map(m => m.closest('.line-row').querySelector('.content').textContent)`, &out))
	return out
}

// Checks run on what the reviewer typed, a moment after the typing stops: the
// new finding is marked in the editor and the strip counts it.
func TestE2E_EditChecksAfterTyping(t *testing.T) {
	s := openEditorOnFinding(t)
	if got := s.markedLines(); len(got) != 1 || got[0] != "This is very good." {
		t.Fatalf("marks before typing: %q, want the one on line 40%s", got, s.diag())
	}
	s.run("type a word the check flags", s.caret(1, len("Plain line 2")), chromedp.KeyEvent(", very plain"))
	typed := time.Now()
	waitJSTrue(t, s.ctx, `document.querySelectorAll('`+editFindingMarks+`').length === 2`, time.Second, "the typed word is marked within a second")
	if took := time.Since(typed); took > 1500*time.Millisecond {
		t.Errorf("the mark took %v%s", took, s.diag())
	}
	if got := s.markedLines(); len(got) != 2 || got[0] != "Plain line 2, very plain." {
		t.Fatalf("marks after typing: %q%s", got, s.diag())
	}
	if got := textOf(t, s.runningPrereview, `.ck-strip .ck-pos-long`); !strings.HasSuffix(got, "of 2 in this file") {
		t.Fatalf("the strip counts %q, want 2 findings%s", got, s.diag())
	}
}

// Between two runs a finding stays on its line when lines are added above it,
// and a line the reviewer changed shows no finding until the next run.
func TestE2E_EditFindingFollowsLine(t *testing.T) {
	// No run in this test: every result on screen is the last run's.
	t.Setenv("PREREVIEW_EDIT_CHECKS_QUIET", "5m")
	s := openEditorOnFinding(t)
	s.run("add two lines above the finding, one with a flagged word", s.caret(1, 0),
		chromedp.KeyEvent("A very new line."), chromedp.KeyEvent("\r"), chromedp.KeyEvent("\r"))
	var at struct {
		Row  int
		Text string
		N    int
	}
	s.run("find the mark", chromedp.Sleep(400*time.Millisecond), chromedp.Evaluate(`(() => {
		const marks = document.querySelectorAll('`+editFindingMarks+`');
		const row = marks.length ? marks[0].closest('.line-row') : null;
		return {N: marks.length, Row: row ? Array.from(row.parentElement.children).indexOf(row) + 1 : 0, Text: row ? row.querySelector('.content').textContent : ''};
	})()`, &at))
	if at.N != 1 || at.Row != 42 || at.Text != "This is very good." {
		t.Fatalf("the mark: %+v, want one mark on line 42 (was 40), and none on the new line before a run%s", at, s.diag())
	}
	s.run("change the line of the finding", s.caret(41, 0), chromedp.KeyEvent("So: "))
	waitJSTrue(t, s.ctx, `document.querySelectorAll('`+editFindingMarks+`').length === 0`, 3*time.Second, "a changed line shows no finding until the next run")
}

// A judge's verdict is about the text it read. The first edit makes it out of
// date, and nothing asks the agent for a new one: a judge run costs tokens, so
// only the reviewer starts it.
func TestE2E_EditJudgeOutOfDate(t *testing.T) {
	repo := setupFixtureRepoChecks(t, "notes.md")
	writeRule(t, repo, "reader-first.md", readerFirstJudge)
	p := bootChromeAgainstRepo(t, repo, 1200, 800, "--agent")
	diag := captureDiag(t, p)
	p.waitReady()
	s := &editSession{runningPrereview: p, diag: diag, file: filepath.Join(repo, "notes.md")}
	s.run("ask for the judge", runJudges(), chromedp.WaitVisible(judgesWaiting, chromedp.ByQuery))
	request := onlyComment(t, p)
	playJudge(t, p, repo, request.Body, "--file", "notes.md", "--judge", "reader-first", "--verdict", "pass",
		"--critique", "Leads with the action.", "--model", "test-model")
	waitJSTrue(t, p.ctx, `!document.querySelector('`+judgesWaiting+`')`, 10*time.Second, "the verdict arrives")

	p.viewAction("toggleEditing")
	s.run("edit the file", chromedp.WaitVisible(`.code.editing > .line-row`, chromedp.ByQuery),
		s.caret(1, len("Plain line 2")), chromedp.KeyEvent(" again"))
	s.run("open the Checks menu", chromedp.Click(`.checks-dropdown .checks-trigger`, chromedp.ByQuery))
	waitJSTrue(t, p.ctx, `(() => { const b = document.querySelector('`+runJudgesBtn+`'); return !!b && b.textContent.trim() === 'Re-run judges (1 stale)' })()`,
		5*time.Second, "one edit makes the verdict out of date (Re-run judges (1 stale))")
	// Still the one request from before the edit, and nothing waits on the agent.
	if after := onlyComment(t, p); after.ID != request.ID {
		t.Fatalf("a new request was queued: %+v%s", after, diag())
	}
	if n := countSel(t, p, judgesWaiting); n != 0 {
		t.Fatalf("the Checks button waits on the agent after an edit%s", diag())
	}
}

// A suggestion that arrives while the reviewer writes shows as one line under
// its text, and the caret stays where it was. Show opens the card. The toolbar's
// button turns the asking off, for this user.
func TestE2E_EditSuggestionArrivesClosed(t *testing.T) {
	s := openEditorAgent(t)
	// caretAt reads the caret as its editor line (1-based) and the text before
	// it in that line.
	const caretAt = `(() => { const sel = getSelection(), row = sel.anchorNode && (sel.anchorNode.nodeType === 1 ? sel.anchorNode : sel.anchorNode.parentElement).closest('.line-row');
		if (!row) return {Line: 0, Before: ''};
		const r = document.createRange(); r.selectNodeContents(row.querySelector('.content')); r.setEnd(sel.anchorNode, sel.anchorOffset);
		return {Line: Array.from(row.parentElement.children).indexOf(row) + 1, Before: r.toString()}; })()`
	type caret struct {
		Line   int
		Before string
	}
	var before, after caret
	s.run("put the caret in line 4", s.caret(3, len("\treturn")), chromedp.Evaluate(caretAt, &before))
	if before.Line != 4 || before.Before != "\treturn" {
		t.Fatalf("the caret before the suggestion: %+v%s", before, s.diag())
	}
	submitSuggestions(t, s.binary, s.repo, exactSuggestion)
	var line struct {
		Height float64
		Text   string
		Cards  int
	}
	s.run("the suggestion arrives", chromedp.WaitVisible(`.code.editing .sg-closed-line`, chromedp.ByQuery),
		chromedp.Evaluate(`(() => { const l = document.querySelector('.code.editing .sg-closed-line');
			return {Height: l.getBoundingClientRect().height, Text: l.textContent.trim(), Cards: document.querySelectorAll('.code.editing .inline-suggestion').length}; })()`, &line),
		chromedp.Evaluate(caretAt, &after))
	if line.Height > 40 || line.Cards != 0 || !strings.Contains(line.Text, "Agent suggests") || !strings.Contains(line.Text, "Show") {
		t.Fatalf("the arrived suggestion: %+v, want one line that says who suggests, and no open card%s", line, s.diag())
	}
	if after != before {
		t.Fatalf("the caret moved from %+v to %+v when the suggestion arrived%s", before, after, s.diag())
	}
	s.wantLegible(`.code.editing .sg-closed-line button[name="openSuggestion"]`)
	s.run("Show opens the card",
		chromedp.Click(`.code.editing .sg-closed-line button[name="openSuggestion"]`, chromedp.ByQuery),
		chromedp.WaitVisible(`.code.editing .inline-suggestion button[name='acceptSuggestion']`, chromedp.ByQuery),
		chromedp.WaitNotPresent(`.code.editing .sg-closed-line`, chromedp.ByQuery))

	// The open card's Hide button is where Show was. A second tap on that spot
	// right after Show (a double tap, or the tap a phone repeats) must not hide
	// the card the reviewer has just asked to see.
	const card, hide = `.code.editing .inline-suggestion`, `.code.editing .inline-suggestion button[name='hideSuggestion']`
	const marker = `.code.editing .sg-hidden-marker:not(.sg-closed-line)`
	s.run("tap the same spot again at once", chromedp.Click(hide, chromedp.ByQuery), chromedp.Sleep(600*time.Millisecond))
	if n := countSel(t, s.runningPrereview, card); n != 1 {
		t.Fatalf("a second tap right after Show hid the card%s", s.diag())
	}
	// A Hide that is meant still hides, and in the editor too the marker
	// brings the suggestion back.
	s.run("hide the card, then show it again", chromedp.Sleep(500*time.Millisecond),
		chromedp.Click(hide, chromedp.ByQuery),
		chromedp.WaitVisible(marker, chromedp.ByQuery),
		chromedp.WaitNotPresent(card, chromedp.ByQuery),
		chromedp.Click(marker+` button[name="unhideSuggestions"]`, chromedp.ByQuery),
		chromedp.WaitVisible(card, chromedp.ByQuery))

	// The toggle: on by default, and its state is kept for the user.
	const toggle = `.edit-toolbar button[name="toggleSuggestAsIWrite"]`
	read := func() (out struct{ Pressed, Text string }) {
		t.Helper()
		s.run("read the toggle", chromedp.Evaluate(`(() => { const b = document.querySelector('`+toggle+`'); return {Pressed: b.getAttribute('aria-pressed'), Text: b.textContent.trim()}; })()`, &out))
		return out
	}
	if got := read(); got.Pressed != "true" || got.Text != "Suggestions on" {
		t.Fatalf("the toggle at first: %+v, want on%s", got, s.diag())
	}
	s.wantLegible(toggle)
	s.run("turn suggestions off", chromedp.Click(toggle, chromedp.ByQuery))
	waitJSTrue(t, s.ctx, `document.querySelector('`+toggle+`').getAttribute('aria-pressed') === 'false'`, 3*time.Second, "the toggle shows off")
	if got := read(); got.Text != "Suggestions off" {
		t.Fatalf("the toggle after a tap: %+v%s", got, s.diag())
	}
	prefs, err := os.ReadFile(filepath.Join(filepath.Dir(s.repo), "prereview-ui-prefs.json"))
	if err != nil || !strings.Contains(string(prefs), `"suggest_off":true`) {
		t.Fatalf("the preference was not saved (%v): %s%s", err, prefs, s.diag())
	}
}

// The gutter shows how each line differs from the base: a new line, a changed
// line, and where lines were deleted.
func TestE2E_EditChangeBars(t *testing.T) {
	s := openEditor(t, 1200, 800)
	// classes lists the change classes of each editor row, in order.
	classes := func() []string {
		t.Helper()
		var out []string
		s.run("read the rows", chromedp.Evaluate(`Array.from(document.querySelectorAll('.code.editing > .line-row')).map(r => Array.from(r.classList).filter(c => c.startsWith('chg-')).join(' '))`, &out))
		return out
	}
	waitClasses := func(what string, ok func([]string) bool) []string {
		t.Helper()
		var got []string
		for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
			if got = classes(); ok(got) {
				return got
			}
		}
		t.Fatalf("%s: rows %q%s", what, got, s.diag())
		return nil
	}
	start := classes()

	s.run("change a line", s.caret(3, len("\treturn \"hello")), chromedp.KeyEvent(" big"))
	waitClasses("an edited line is marked as changed", func(c []string) bool { return len(c) == len(start) && c[3] == "chg-mod" })

	s.run("add a line", s.caret(0, len("package edited")), chromedp.KeyEvent("\r"), chromedp.KeyEvent("// new"))
	got := waitClasses("a new line is marked as new", func(c []string) bool { return len(c) == len(start)+1 && c[1] == "chg-add" })
	if got[4] != "chg-mod" {
		t.Fatalf("the changed line lost its mark when a line came in above: %q%s", got, s.diag())
	}

	// Delete the last line of the file: a marker shows where it was.
	last := len(got) - 1
	var lastLen int
	s.run("measure the last line", chromedp.Evaluate(`document.querySelectorAll('.code.editing > .line-row')[`+fmt.Sprint(last)+`].querySelector('.content').textContent.length`, &lastLen))
	keys := []chromedp.Action{s.caret(last, lastLen)}
	for i := 0; i <= lastLen; i++ {
		keys = append(keys, chromedp.KeyEvent("\b"))
	}
	s.run("delete the last line", keys...)
	waitClasses("a deleted line leaves a marker", func(c []string) bool {
		return len(c) == last && strings.Contains(strings.Join(c, " "), "chg-del-")
	})
	// The bar is painted: the gutter of the new line has a shadow of its own.
	var shadow string
	s.run("read the bar", chromedp.Evaluate(`getComputedStyle(document.querySelector('.code.editing > .line-row.chg-add > .gutter')).boxShadow`, &shadow))
	if shadow == "" || shadow == "none" {
		t.Fatalf("a new line's gutter has no bar (box-shadow %q)%s", shadow, s.diag())
	}
}

// A suggestion quotes the text it wants to change. When the reviewer rewrites
// that text, the suggestion goes away on its own, with no marker left behind:
// it proposes a change to text that is gone.
func TestE2E_EditOutdatedSuggestionGoes(t *testing.T) {
	s := openEditorAgent(t)
	submitSuggestions(t, s.binary, s.repo, exactSuggestion)
	s.run("the suggestion arrives", chromedp.WaitVisible(`.code.editing .sg-closed-line`, chromedp.ByQuery))
	s.run("rewrite the line it quotes", s.caret(3, len("\treturn \"hello")), chromedp.KeyEvent(" big"))
	s.waitDisk(strings.Replace(editFixture, "hello world", "hello big world", 1))
	waitJSTrue(t, s.ctx, `document.querySelectorAll('.code.editing .sg-closed-line, .code.editing .inline-suggestion, .code.editing .sg-hidden-marker').length === 0`,
		3*time.Second, "the suggestion for the old text is gone, with no card and no marker")
	hidden, err := os.ReadFile(filepath.Join(s.store, "hidden-suggestions.jsonl"))
	if err != nil || !strings.Contains(string(hidden), `"gone":true`) {
		t.Fatalf("the store does not record it as gone (%v): %s%s", err, hidden, s.diag())
	}
	// Back in the review it stays out of view too.
	s.viewAction("toggleEditing")
	s.run("leave Editing mode", chromedp.WaitNotPresent(`.code.editing`, chromedp.ByQuery), chromedp.Sleep(300*time.Millisecond))
	if n := countSel(t, s.runningPrereview, `.inline-suggestion, .sg-hidden-marker`); n != 0 {
		t.Fatalf("the outdated suggestion shows again in the review (%d)%s", n, s.diag())
	}
}

// On a desktop the review's code view scrolls a long line sideways. The editor
// wraps it instead, at a comfortable width: text that runs off the edge cannot
// be written in.
func TestE2E_EditWrapsOnDesktop(t *testing.T) {
	dir := t.TempDir()
	doc := filepath.Join(dir, "plan.md")
	long := strings.TrimSpace(strings.Repeat("A long sentence of plain words that goes on. ", 12))
	if err := os.WriteFile(doc, []byte("# Title\n\n"+long+"\n\nShort.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	p := bootChromeAgainstRepo(t, doc, 1600, 900)
	diag := captureDiag(t, p)
	p.waitReady()
	s := &editSession{runningPrereview: p, diag: diag, file: doc}
	p.viewAction("toggleEditing")
	var at struct {
		Wide, Scroll, Client, LongH, ShortH, TextRight, CodeRight float64
	}
	s.run("measure the editor", chromedp.WaitVisible(`.code.editing > .line-row`, chromedp.ByQuery), chromedp.Sleep(300*time.Millisecond),
		chromedp.Evaluate(`(() => { const code = document.querySelector('.code.editing'), rows = code.querySelectorAll(':scope > .line-row');
			const r = code.getBoundingClientRect();
			return {Wide: r.width, Scroll: code.scrollWidth, Client: code.clientWidth, LongH: rows[2].getBoundingClientRect().height, ShortH: rows[4].getBoundingClientRect().height,
				TextRight: rows[2].querySelector('.content').getBoundingClientRect().right, CodeRight: r.right}; })()`, &at))
	if at.Scroll > at.Client+1 || at.TextRight > at.CodeRight+1 {
		t.Fatalf("the long line runs off the editor: %+v%s", at, diag())
	}
	if at.LongH < 2*at.ShortH {
		t.Fatalf("the long line did not wrap: it is %.0fpx tall, a short line %.0fpx%s", at.LongH, at.ShortH, diag())
	}
	// 60rem at the page's 16px: the measure of the rendered Markdown.
	if at.Wide > 962 {
		t.Fatalf("the editor is %.0fpx wide on a wide screen, want at most 60rem%s", at.Wide, diag())
	}
}
