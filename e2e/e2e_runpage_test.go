//go:build browser

// End-to-end for the run page of `handcar exec` (#310, milestone 2): one
// address for the whole run, a timeline when nothing waits, a header on every
// stop, and a page from an earlier stop that can no longer act.
// Run with: go test -tags=browser -run 'TestE2E_Run' ./e2e/...

package e2e

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"

	"github.com/livetemplate/handcar/internal/execrun"
)

func TestE2E_RunPage(t *testing.T) {
	e := newExecRun(t)
	e.goal = "## Done when\n- `test -f done.txt` exits 0.\n\n## Must stay true\n- The login still works.\n- `NewContext(request).WithTrustForwardedHeadersDisabledForTests()` keeps its name.\n"
	// The reviewer's saved look, which the timeline must share with the review.
	mustWrite(t, filepath.Dir(e.repo), "prereview-ui-prefs.json", `{"scheme_name":"catppuccin","theme_mode":"light"}`)
	out := e.start("--repo", e.repo, "retry the login once")
	p, diag := e.review(out, "goal-review.log")
	address := p.url
	full := func() string {
		b, _ := os.ReadFile(filepath.Join(e.runs, e.id, "page.log"))
		return diag() + "\nrun page log:\n" + string(b)
	}
	statuses := wsHandshakes(t, p.ctx)
	see := func(what, sel string, wants ...string) string {
		t.Helper()
		ctx, cancel := within(p, 30*time.Second)
		defer cancel()
		var body string
		if err := chromedp.Run(ctx, chromedp.WaitVisible(sel, chromedp.ByQuery), chromedp.Sleep(500*time.Millisecond), chromedp.Text(`body`, &body, chromedp.ByQuery)); err != nil {
			t.Fatalf("%s: %v%s", what, err, full())
		}
		for _, w := range wants {
			if !strings.Contains(body, w) {
				t.Errorf("%s does not show %q%s", what, w, full())
			}
		}
		return body
	}

	// The address opens the review that waits, with the run's next step on the toolbar,
	// at phone width, and the page is live.
	if err := chromedp.Run(p.ctx, chromedp.EmulateViewport(390, 844), chromedp.Navigate(address)); err != nil {
		t.Fatal(err)
	}
	see("the first stop", `header.bar .next-step-go[aria-label="Start building"]`) // an arrow on a phone: its label names it
	// A phone has no room for the run's step on the toolbar: it is first in
	// the ⋯ menu, with the page's title, and links to the timeline.
	if got := evalStr(t, p, `(() => { const a = document.querySelector('.more-menu a.menu-run'); return a ? a.getAttribute('href') + ' ' + a.textContent : '' })()`); !strings.HasPrefix(got, "/_run/ ") || !strings.Contains(got, "step 1 of 8") || !strings.Contains(got, "Review the goal and plan") {
		t.Errorf("the ⋯ menu's run entry = %q, want the timeline link with the step and the title%s", got, full())
	}
	waitUpgraded(t, statuses, "the run page's socket", full)
	// On a phone, the Queue button says it is the reviewer's turn; its menu says
	// what is waiting and holds the approval. The run takes no band of its own:
	// the toolbar stays one row.
	var height int
	if err := chromedp.Run(p.ctx, chromedp.WaitVisible(`.queue-trigger`, chromedp.ByQuery),
		chromedp.Evaluate(`document.querySelectorAll('.run-header, .next-step-bar').length * 1000 + document.querySelector('header.bar').offsetHeight`, &height),
		chromedp.Click(`.queue-trigger`, chromedp.ByQuery),
		chromedp.WaitVisible(`.queue-run-ready`, chromedp.ByQuery)); err != nil {
		t.Fatalf("no sign on the Queue button, or nothing in its menu: %v%s", err, full())
	}
	if height > 60 {
		t.Errorf("the toolbar with the next step takes %dpx of a phone screen, want one row and no band under it", height)
	}
	see("the queue menu", `.queue-run-ready`, "still to answer", "End session")
	// The menu ends the session only: the next step is on the header.
	if err := chromedp.Run(p.ctx, chromedp.Click(`.queue-end-btn`, chromedp.ByQuery),
		chromedp.WaitVisible(`#confirm-end-session button[name='endSession']`, chromedp.ByQuery),
		chromedp.Click(`#confirm-end-session button[command='close']`, chromedp.ByQuery),
		chromedp.WaitNotVisible(`#confirm-end-session button[name='endSession']`, chromedp.ByQuery)); err != nil {
		t.Fatalf("the menu does not open the End session dialog: %v%s", err, full())
	}
	if n := evalInt(t, p, `document.querySelectorAll('#confirm-end-session button[name="approveAndEnd"]').length`); n != 0 {
		t.Errorf("the End session dialog still approves%s", full())
	}
	answerGoalQuestion(t, p, 1, full)
	see("the answered question", `.question-noted`, "used when you approve")
	// The first run on this repository also asks how its pull requests are
	// written, once, beside the goal's question.
	const styleCard = `[id^="qs-exec-page-pr-style-"]`
	see("the pull request style question", styleCard, "How are pull requests written in", "handcar's guide", "Asked once")
	tapIn(t, p, styleCard+` .question-option-form:nth-of-type(1) button[name='pickQuestionOption']`, "pick handcar's guide", full)
	// And how changes are sent from it, asked once: this repository has no
	// GitHub remote and the plan proposed nothing, so the branch alone is offered.
	const sendCard = `[id^="qs-exec-page-send-"]`
	see("the way to send", sendCard, "How are changes sent for review from", "Push the branch only", "Asked once")
	tapIn(t, p, sendCard+` .question-option-form:nth-of-type(1) button[name='pickQuestionOption']`, "pick Push the branch only", full)
	if err := chromedp.Run(p.ctx, chromedp.Click(`.queue-trigger`, chromedp.ByQuery)); err != nil {
		t.Fatal(err)
	}
	see("nothing waiting", `.queue-run-ready`, "Nothing is waiting: Start building when it reads right.")
	if err := chromedp.Run(p.ctx, chromedp.Click(`.queue-trigger`, chromedp.ByQuery)); err != nil {
		t.Fatal(err)
	}
	var wide bool
	if err := chromedp.Run(p.ctx, chromedp.Evaluate(`document.documentElement.scrollWidth > 390`, &wide)); err != nil || wide {
		t.Errorf("the page is wider than the phone (%v)", err)
	}

	// A second tab keeps this first stop's page open while the run moves on.
	old, cancelOld := chromedp.NewContext(p.ctx)
	defer cancelOld()
	if err := chromedp.Run(old, chromedp.Navigate(address), chromedp.WaitVisible(`header.bar .next-step-go`, chromedp.ByQuery), chromedp.Sleep(time.Second)); err != nil {
		t.Fatalf("second tab: %v%s", err, full())
	}

	e.end(p, "approveAndEnd", execrun.ReviewApproved, full)
	out = e.exec("next", e.id)
	if !strings.Contains(out, "DO     build") {
		t.Fatalf("build not handed out:\n%s", out)
	}
	// Nothing waits: the same address shows the timeline.
	if err := chromedp.Run(p.ctx, chromedp.Navigate(address)); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if dir := os.Getenv("HANDCAR_SHOTS"); dir != "" {
			var png []byte
			if err := chromedp.Run(p.ctx, chromedp.CaptureScreenshot(&png)); err == nil {
				_ = os.WriteFile(filepath.Join(dir, "code-review.png"), png, 0o600)
			}
		}
	}()
	shot := func(name string) {
		if dir := os.Getenv("HANDCAR_SHOTS"); dir != "" {
			var png []byte
			if err := chromedp.Run(p.ctx, chromedp.CaptureScreenshot(&png)); err == nil {
				_ = os.WriteFile(filepath.Join(dir, name), png, 0o600)
			}
		}
	}
	see("the timeline during the build", `main.rp ol`, "Build", "working", "Nothing needs you", "Goal")
	// The timeline looks like the review: the reviewer's scheme and mode, not
	// the phone's system setting.
	var look string
	if err := chromedp.Run(p.ctx, chromedp.Evaluate(`(() => { const r = document.querySelector('.theme-root'); return r.dataset.scheme + '/' + (r.dataset.mode || 'system') })()`, &look)); err != nil || look != "catppuccin/light" {
		t.Errorf("the timeline's look is %q, want catppuccin/light (%v)%s", look, err, full())
	}
	shot("timeline.png")
	// The run's files open as rendered Markdown, not as source.
	if err := chromedp.Run(p.ctx, chromedp.Click(`a[href="/_run/goal"]`, chromedp.ByQuery)); err != nil {
		t.Fatalf("open the goal: %v%s", err, full())
	}
	see("the goal", `article.md-rendered h2`, "Done when", "The login still works.")
	var source bool
	if err := chromedp.Run(p.ctx, chromedp.Evaluate(`document.body.innerText.includes('## Done when') || !document.querySelector('article.md-rendered li code')`, &source)); err != nil || source {
		t.Errorf("the goal shows its Markdown source (%v)%s", err, full())
	}
	// A long code word wraps: nothing runs off a phone's screen.
	var over int
	if err := chromedp.Run(p.ctx, chromedp.Evaluate(`document.documentElement.scrollWidth - window.innerWidth`, &over)); err != nil || over > 0 {
		t.Errorf("the goal is %dpx wider than the phone (%v)%s", over, err, full())
	}
	shot("goal.png")
	if err := chromedp.Run(p.ctx, chromedp.Click(`a[href="/_run/"]`, chromedp.ByQuery)); err != nil {
		t.Fatalf("back to the timeline: %v%s", err, full())
	}
	see("the timeline again", `main.rp ol`, "Build")

	r := e.listed()
	if err := os.WriteFile(filepath.Join(r.Worktree, "done.txt"), []byte("ok\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out = e.exec("next", e.id)
	if !strings.Contains(out, "DO     code-review") {
		t.Fatalf("code review not handed out:\n%s", out)
	}
	if got := e.field(out, "READY"); got != address {
		t.Errorf("the address changed between stops: %s then %s", address, got)
	}
	store := e.field(out, "STORE")
	// The timeline page reloads itself into the review that now waits.
	see("the next stop, without a click", `header.bar .next-step-go[aria-label="Commit"]`)
	if got := evalStr(t, p, `(document.querySelector('.more-menu a.menu-run') || {textContent: ''}).textContent`); !strings.Contains(got, "step 4 of 8") || !strings.Contains(got, "Review the code") {
		t.Errorf("the ⋯ menu's run entry = %q, want step 4 of 8 and Review the code%s", got, full())
	}

	// The tab still showing the first stop cannot rule on this one.
	var clicked bool
	if err := chromedp.Run(old,
		chromedp.Evaluate(`(() => { const b = document.querySelector('button[name="approveAndEnd"]'); if (!b) return false; b.click(); return true })()`, &clicked),
		chromedp.Sleep(3*time.Second),
	); err != nil || !clicked {
		t.Fatalf("the old tab has no next step to press (%v), so this proves nothing%s", err, full())
	}
	events, _ := os.ReadFile(filepath.Join(store, "events.jsonl"))
	if strings.Contains(string(events), `"event":"end"`) {
		t.Fatalf("a page from the first stop ended the code review:\n%s%s", events, full())
	}
}
