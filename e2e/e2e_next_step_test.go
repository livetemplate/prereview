//go:build browser

package e2e

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/device"
)

// TestE2E_NextStep (#278): the agent's next step (--next) is one small button
// under the toolbar, and it is the only way to approve. On a phone it fits the
// screen and reads clearly in every scheme; End session stays in the Queue
// menu, and its dialog offers no approval. Tapping the step writes an `end` event carrying
// approved:true and says the agent goes on. (A plain End session's `end` has
// no approved field: TestE2E_StreamHandoff.)
func TestE2E_NextStep(t *testing.T) {
	p := bootChromeAgainstPrereview(t, 390, 844, "--agent", "--next", "Start building")
	diag := captureDiag(t, p)
	p.waitReadyAt(390, 844)
	if err := chromedp.Run(p.ctx, chromedp.Emulate(device.IPhone11), chromedp.Sleep(300*time.Millisecond)); err != nil {
		t.Fatalf("emulate phone: %v", err)
	}
	ctx, cancel := within(p, 20*time.Second)
	defer cancel()
	const step = `header.bar .next-step button[name='approveAndEnd']`
	if err := chromedp.Run(ctx, chromedp.WaitVisible(step, chromedp.ByQuery)); err != nil {
		t.Fatalf("no next step on the page: %v%s", err, diag())
	}
	// Small, and inside the screen; End session is not beside it but in the
	// Queue menu.
	got := evalStr(t, p, `(() => {
		const b = document.querySelector("`+step+`").getBoundingClientRect();
		return [Math.round(b.left), Math.round(b.right), Math.round(b.height), window.innerWidth,
			document.querySelectorAll('.next-step button[name="endSession"]').length + document.querySelectorAll('.next-step-bar').length].join(',') })()`)
	var left, right, height, w, ends int
	if _, err := fmt.Sscanf(got, "%d,%d,%d,%d,%d", &left, &right, &height, &w, &ends); err != nil || left < 0 || right > w || height > 40 || ends != 0 {
		t.Errorf("the next step should be one small button within the screen, End session elsewhere (left, right, height, width, ends = %s)%s", got, diag())
	}
	if text := evalStr(t, p, `document.querySelector("`+step+`").textContent.trim()`); text != "Start building" {
		t.Errorf("the next step reads %q", text)
	}

	// Every button's label is readable on its own background, in every scheme
	// and mode.
	for _, look := range []string{"solarized light", "solarized dark", "gruvbox light", "gruvbox dark", "catppuccin light", "catppuccin dark"} {
		scheme, mode, _ := strings.Cut(look, " ")
		if err := chromedp.Run(ctx,
			chromedp.Evaluate(`(() => { const r = document.querySelector('.theme-root'); r.dataset.scheme = `+"`"+scheme+"`"+`; r.dataset.mode = `+"`"+mode+"`"+`; })()`, nil),
			chromedp.Sleep(350*time.Millisecond), // the 100–140ms colour transitions
		); err != nil {
			t.Fatalf("switch to %s: %v", look, err)
		}
		if low := evalStr(t, p, `(() => {
	  `+wcagLumJS+`
	  const opaque = c => { const m = c.match(/[\d.]+/g); return m && (m.length<4 || Number(m[3])>0.5); };
	  const bg = el => { for (let n = el; n; n = n.parentElement) { const b = getComputedStyle(n).backgroundColor; if (opaque(b)) return b; } return 'rgb(255,255,255)'; };
	  return [...document.querySelectorAll('.next-step button, #confirm-end-session footer button')].map(b => {
	    const a = lum(getComputedStyle(b).color), c = lum(bg(b));
	    const ratio = (Math.max(a,c)+0.05)/(Math.min(a,c)+0.05);
	    return ratio < 4.5 ? b.textContent.trim() + ' ' + ratio.toFixed(2) : '' }).filter(Boolean).join('; ') })()`); low != "" {
			t.Errorf("%s: buttons below 4.5:1 contrast: %s%s", look, low, diag())
		}
	}

	// The End session dialog ends the session only: approving is the step.
	if n := evalInt(t, p, `document.querySelectorAll('#confirm-end-session button[name="approveAndEnd"]').length`); n != 0 {
		t.Errorf("the End session dialog still offers an approval%s", diag())
	}

	tapIn(t, p, step, "tap Start building", diag)
	waitJSTrueDiag(t, p.ctx, `(document.querySelector('.banner-stopping') || {textContent: ''}).textContent.includes('Start building: the agent goes on. Session ended')`,
		5*time.Second, "the ended banner", diag)

	events := filepath.Join(p.store, "events.jsonl")
	deadline := time.Now().Add(5 * time.Second)
	var last string
	for time.Now().Before(deadline) {
		b, _ := os.ReadFile(events)
		lines := strings.Split(strings.TrimSpace(string(b)), "\n")
		if last = lines[len(lines)-1]; strings.Contains(last, `"event":"end"`) {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !strings.Contains(last, `"event":"end"`) || !strings.Contains(last, `"approved":true`) {
		t.Errorf("the last event should be end with approved:true, got %s%s", last, diag())
	}
}

// TestE2E_ApproveWithoutNextStep: an agent that named no next step still gets
// an approval from the page. The button reads Approve, and tapping it ends the
// review with approved:true. A review no agent waits on has no button.
func TestE2E_ApproveWithoutNextStep(t *testing.T) {
	p := bootChromeAgainstPrereview(t, 1280, 900, "--agent")
	diag := captureDiag(t, p)
	p.waitReadyAt(1280, 900)
	const step = `header.bar .next-step button[name='approveAndEnd']`
	if text := evalStr(t, p, `(document.querySelector("`+step+`") || {textContent: ''}).textContent.trim()`); text != "Approve" {
		t.Fatalf("the approve button reads %q, want Approve%s", text, diag())
	}
	tapIn(t, p, step, "tap Approve", diag)
	waitJSTrueDiag(t, p.ctx, `(document.querySelector('.banner-stopping') || {textContent: ''}).textContent.includes('Approved: the agent goes on. Session ended')`,
		5*time.Second, "the ended banner", diag)
	events := filepath.Join(p.store, "events.jsonl")
	deadline := time.Now().Add(5 * time.Second)
	var last string
	for time.Now().Before(deadline) {
		b, _ := os.ReadFile(events)
		lines := strings.Split(strings.TrimSpace(string(b)), "\n")
		if last = lines[len(lines)-1]; strings.Contains(last, `"event":"end"`) {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !strings.Contains(last, `"event":"end"`) || !strings.Contains(last, `"approved":true`) {
		t.Errorf("the last event should be end with approved:true, got %s%s", last, diag())
	}

	// No agent waits on a plain review: nothing to approve.
	plain := bootChromeAgainstPrereview(t, 1280, 900)
	plain.waitReadyAt(1280, 900)
	if n := evalInt(t, plain, `document.querySelectorAll('.next-step, button[name="approveAndEnd"]').length`); n != 0 {
		t.Errorf("a review with no agent offers %d way(s) to approve%s", n, captureDiag(t, plain)())
	}
}

// ⌘/Ctrl+D takes the next step: the chord ends the review approved, and the
// button stays one word, with the key in the ? help only. (CDP cannot deliver a Ctrl chord, so the keydown is
// dispatched as the browser would.)
func TestE2E_NextStepShortcut(t *testing.T) {
	p := bootChromeAgainstPrereview(t, 1280, 900, "--agent", "--next", "Commit")
	diag := captureDiag(t, p)
	p.waitReadyAt(1280, 900)
	const step = `header.bar .next-step button[name='approveAndEnd']`
	if text := evalStr(t, p, `document.querySelector("`+step+`").textContent.trim()`); text != "Commit" {
		t.Errorf("the next step's button reads %q%s", text, diag())
	}
	var prevented bool
	if err := chromedp.Run(p.ctx, chromedp.Evaluate(`(() => { const e = new KeyboardEvent('keydown', {key: 'd', ctrlKey: true, bubbles: true, cancelable: true}); window.dispatchEvent(e); return e.defaultPrevented })()`, &prevented)); err != nil {
		t.Fatalf("press Ctrl+D: %v%s", err, diag())
	}
	if !prevented {
		t.Error("Ctrl+D also reached the browser's bookmark key")
	}
	waitJSTrueDiag(t, p.ctx, `(document.querySelector('.banner-stopping') || {textContent: ''}).textContent.includes('Commit: the agent goes on.')`,
		5*time.Second, "the review ended by the shortcut", diag)
}

// While a fork waits on the reviewer's pick, the next step asks first, in a
// dialog that says what is open: Go back leaves the review as it was, and
// Commit anyway ends it approved.
func TestE2E_NextStepAsksFirst(t *testing.T) {
	p := bootChromeAgainstPrereview(t, 390, 844, "--agent", "--next", "Commit")
	diag := captureDiag(t, p)
	p.waitReadyAt(390, 844)
	p.clickFile("edited.go")
	orig := jsQuote(lineOf(t, p, "edited.go", 3))
	submitSuggestions(t, p.binary, p.repo, `[{"id":"alt1","file":"edited.go","from_line":3,"to_line":3,"original":`+orig+`,"proposed":"// one"},`+
		`{"id":"alt2","file":"edited.go","from_line":3,"to_line":3,"original":`+orig+`,"proposed":"// two"}]`)
	waitJSDiag(t, p, `!!document.querySelector(".inline-suggestion[data-key='sg-alt1']")`, "the fork", diag)

	const dialog = `#confirm-next-step[open]`
	if !tapNextStep(t, p, false, diag) {
		t.Fatalf("the next step did not ask first%s", diag())
	}
	if text := evalStr(t, p, `document.querySelector("`+dialog+` header").textContent.trim()`); text != "Still open: 1 fork to pick" {
		t.Errorf("the dialog reads %q%s", text, diag())
	}
	// Its buttons fit the phone's screen.
	if n := evalInt(t, p, `[...document.querySelectorAll("`+dialog+` button")].filter(b => { const r = b.getBoundingClientRect(); return r.left < 0 || r.right > window.innerWidth; }).length`); n != 0 {
		t.Errorf("%d dialog button(s) off the screen%s", n, diag())
	}
	tapIn(t, p, dialog+` button[name='cancelNextStep']`, "go back", diag)
	waitJSDiag(t, p, `!document.querySelector("#confirm-next-step") && !!document.querySelector(".next-step")`, "the dialog closes and the review stays open", diag)

	if !tapNextStep(t, p, true, diag) {
		t.Fatalf("the next step did not ask the second time%s", diag())
	}
	waitJSTrueDiag(t, p.ctx, `(document.querySelector('.banner-stopping') || {textContent: ''}).textContent.includes('Commit: the agent goes on.')`,
		5*time.Second, "the review ended approved", diag)
}

// While the agent's question waits on the reviewer, the next step is not
// offered; once it is sent, the button shows but can't be tapped until the
// agent has done that work, nor while the agent works.
func TestE2E_NextStepHeldAndWaiting(t *testing.T) {
	p := bootChromeAgainstPrereview(t, 390, 844, "--agent", "--next", "Commit")
	diag := captureDiag(t, p)
	p.waitReadyAt(390, 844)
	p.clickFile("edited.go")
	runAgentVerb(t, p, "ask", oneTapSet)
	card := `.question-card[data-key='question-q1']`
	waitJSDiag(t, p, `!!document.querySelector("`+card+`")`, "the question", diag)

	waitJSDiag(t, p, `(() => { const h = document.querySelector('.next-step-hold'); return !!h && h.textContent.includes('Answer the open question to go on') && !document.querySelector(".next-step button[name='approveAndEnd']"); })()`,
		"no Commit while the question waits, and a note says why", diag)
	// A phone's bar has no room for the note: the ⋯ menu carries it.
	if got := evalStr(t, p, `(() => { const n = document.querySelector('header.bar .next-step-hold'), m = document.querySelector('.more-menu .menu-next-why'); return (n.checkVisibility() ? 'bar shows it' : 'bar hides it') + ': ' + (m ? m.textContent : 'no menu line') })()`); got != "bar hides it: Answer the open question to go on" {
		t.Errorf("on a phone the reason = %q, want it in the ⋯ menu only%s", got, diag())
	}

	tapIn(t, p, card+` button[name='pickQuestionOption']`, "answer it", diag)
	waitJSDiag(t, p, `(() => { const b = document.querySelector(".next-step button[name='approveAndEnd']"); const w = document.querySelector('.next-step-why'); return !!b && b.disabled && !!w && w.textContent.includes('Waiting on the agent'); })()`,
		"Commit shows, off, while the agent owes the answer's work", diag)

	agent := func(args ...string) {
		t.Helper()
		if _, errb, code := runCLI(t, 10*time.Second, p.binary, args...); code != 0 {
			t.Fatalf("handcar %v: %s%s", args, errb, diag())
		}
	}
	agent("status", "--out", p.store, "working", "Acting on your answer")
	waitJSDiag(t, p, `(() => { const w = document.querySelector('.next-step-why'); return !!w && w.textContent.includes('The agent is working'); })()`,
		"off while the agent works", diag)
	agent("done", "--out", p.store, "q1")
	agent("status", "--out", p.store, "done", "Did what you picked")
	waitJSDiag(t, p, `(() => { const b = document.querySelector(".next-step button[name='approveAndEnd']"); return !!b && !b.disabled && !document.querySelector('.next-step-why'); })()`,
		"Commit can be tapped once the agent is done", diag)
	// A phone's bar shows the step as an arrow; the ⋯ menu names it.
	if got := evalStr(t, p, `(() => { const b = document.querySelector("header.bar .next-step-go"), r = b.getBoundingClientRect();
	  return [b.querySelector('svg').checkVisibility() ? 'arrow' : 'no arrow', b.querySelector('.next-step-label').checkVisibility() ? 'name shows' : 'name hidden',
	    b.getAttribute('aria-label') === b.querySelector('.next-step-label').textContent ? 'labelled' : 'not labelled', r.width <= 48 ? 'small' : 'wide ' + Math.round(r.width),
	    document.querySelector('.more-menu .menu-next-label').textContent === b.getAttribute('aria-label') ? 'menu names it' : 'menu does not name it'].join(', ') })()`); got != "arrow, name hidden, labelled, small, menu names it" {
		t.Errorf("on a phone the next step's button = %q, want an arrow the ⋯ menu names%s", got, diag())
	}
}
