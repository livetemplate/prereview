//go:build browser

package e2e

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"

	"github.com/livetemplate/prereview/internal/execrun"
)

// TestE2E_ExecBrief: the code review carries the decisions brief. A line
// that turns a lint check off gets a card on that line, at phone width; it
// holds the approval until answered, and Fine as is lets the work go on.
func TestE2E_ExecBrief(t *testing.T) {
	e := newExecRun(t)
	e.goal = "## Done when\n- `test -f done.txt` exits 0.\n\n## Must stay true\n- `a.txt` stays as it is.\n"
	out := e.start("--no-watch", "--no-plan", "--repo", e.repo, "retry the login once")
	p, diag := e.review(out, "goal-review.log")
	e.open(p, checksCard, diag)
	e.end(p, "approveAndEnd", execrun.ReviewApproved, diag)
	if out = e.exec("next", e.id); !strings.Contains(out, "DO     build") {
		t.Fatalf("build not handed out:\n%s", out)
	}
	r := e.listed()
	mustWrite(t, r.Worktree, "done.txt", "ok\n")
	mustWrite(t, r.Worktree, "login.go", "package login\n\nfunc Login() { //nolint:errcheck\n}\n")
	mustWrite(t, filepath.Join(e.runs, e.id), "decisions.md", "- Kept the name Login. login.go:3\n- Chose a map over a slice.\n- Rounded the lifetime up.\n")
	if out = e.exec("next", e.id); !strings.Contains(out, "DO     code-review") {
		t.Fatalf("code review not opened:\n%s", out)
	}
	p, diag = e.review(out, "code-review.log")
	e.open(p, `#files-drawer button.file-btn`, diag)
	if err := chromedp.Run(p.ctx, chromedp.EmulateViewport(390, 844)); err != nil {
		t.Fatal(err)
	}
	p.clickFile("login.go")
	const card = `[id^="qs-exec-page-brief-"]`
	ctx, cancel := within(p, 30*time.Second)
	defer cancel()
	var cards string
	if err := chromedp.Run(ctx, chromedp.WaitVisible(card, chromedp.ByQuery), chromedp.Evaluate(`[...document.querySelectorAll('`+card+`')].map(c => c.innerText.replace(/\n/g, ' ')).join(' | ')`, &cards)); err != nil {
		t.Fatalf("no brief card on the review: %v%s", err, diag())
	}
	if !strings.Contains(cards, "lint suppression: This line turns a lint check off.") || !strings.Contains(cards, "The agent decided: Kept the name Login.") || !strings.Contains(cards, "L3") {
		t.Errorf("cards: %s", cards)
	}
	// Decisions with no line of their own share one card, one line each.
	var more string
	if err := chromedp.Run(ctx, chromedp.Evaluate(`(() => { const p = [...document.querySelectorAll('`+card+` .question-prompt')].find(p => p.innerText.startsWith('More for you to judge')); return p ? p.innerText : '' })()`, &more)); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(more, "\n• Chose a map over a slice.\n• Rounded the lifetime up.") {
		t.Errorf("the shared card is not a list: %q%s", more, diag())
	}
	// Approved with the high card unanswered: the review opens again, saying why.
	if err := chromedp.Run(p.ctx, chromedp.EmulateReset()); err != nil {
		t.Fatal(err)
	}
	e.end(p, "approveAndEnd", execrun.ReviewApproved, diag)
	if out = e.exec("next", e.id); !strings.Contains(out, "BRIEF  1 marked card still to answer") {
		t.Fatalf("the approval counted with a card unanswered:\n%s", out)
	}
	p, diag = e.review(out, "code-review.log")
	e.open(p, `#files-drawer button.file-btn`, diag)
	p.clickFile("login.go")
	high := card + `:not(.is-sent)`
	if err := chromedp.Run(ctx, chromedp.WaitVisible(high, chromedp.ByQuery)); err != nil {
		t.Fatalf("the card is not on the reopened review: %v%s", err, diag())
	}
	// Answer each card Fine as is, allow the commit, approve: the work goes on.
	for i := 0; i < 2; i++ {
		tapIn(t, p, high+` .question-option-form:nth-of-type(1) button[name='pickQuestionOption']`, "Fine as is", diag)
		_ = chromedp.Run(ctx, chromedp.Sleep(400*time.Millisecond))
	}
	p.clickFile("done.txt")
	e.approveOnHeader(p, "Commit", diag)
	if out = e.exec("next", e.id); strings.Contains(out, "BRIEF ") || !strings.Contains(out, "CODE   approved") {
		t.Fatalf("after answering:\n%s", out)
	}
}
