//go:build browser

// End-to-end for `handcar withdraw`: the agent takes back a suggestion, a quiz
// question, a question set and a walkthrough step it added. Each card collapses
// live, with no reload, to one line carrying the agent's reason, and Show opens
// what it said.
//
// Run with: go test -tags=browser -run TestE2E_Withdraw ./e2e/...

package e2e

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
)

const withdrawQuiz = `{"id":"wq","file":"edited.go","questions":[
 {"id":"a","probe":"consequence","prompt":"WQ-A what breaks?","options":["x","y"],"answer":1,"why":"w","from_line":3,"to_line":3,"side":"new"},
 {"id":"b","probe":"localization","prompt":"WQ-B where?","options":["x","y"],"answer":0,"why":"w","from_line":1,"to_line":1,"side":"new"}]}`

const withdrawSet = `{"id":"wset","file":"edited.go","from_line":3,"to_line":3,
 "steps":[{"id":"s","prompt":"WSET which way?","options":[{"label":"Left"},{"label":"Right"}]}]}`

const withdrawWalk = `{"id":"wx","summary":"WX summary","steps":[
 {"id":"one","title":"WX-ONE start","anchors":[{"file":"edited.go","from_line":3}]},
 {"id":"two","title":"WX-TWO then","anchors":[{"file":"edited.go","from_line":1}]}]}`

func TestE2E_Withdraw(t *testing.T) {
	p := bootChromeAgainstPrereview(t, 1200, 800, "--agent")
	p.waitReady()
	diag := captureDiag(t, p)
	p.clickFile("edited.go")

	submitSuggestions(t, p.binary, p.repo, `[{"id":"wsg","file":"edited.go","from_line":3,"to_line":3,"original":`+
		jsQuote(lineOf(t, p, "edited.go", 3))+`,"proposed":"WSG-PROPOSED"}]`)
	submitQuiz(t, p, withdrawQuiz)
	runAgentVerb(t, p, "ask", withdrawSet)
	submitExplain(t, p, withdrawWalk)
	if err := chromedp.Run(p.ctx,
		chromedp.WaitVisible(`.inline-suggestion[data-key="sg-wsg"]`, chromedp.ByQuery),
		chromedp.WaitVisible(`.quiz-card[data-key='quiz-a']`, chromedp.ByQuery),
		chromedp.WaitVisible(`.question-card[data-key='question-wset']`, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("the agent's cards never appeared: %v%s", err, diag())
	}

	out, errOut, code := runCLI(t, 10*time.Second, p.binary, "withdraw", "--out", p.repo,
		"--reason", "WD-REASON the line was rewritten.", "wsg", "wq:a", "wset", "wx:two")
	if code != 0 {
		t.Fatalf("withdraw exit %d\n%s\n%s", code, out, errOut)
	}

	// Each card collapses to its line, live: no reload.
	for _, c := range []struct{ gone, line string }{
		{`.inline-suggestion[data-key="sg-wsg"]`, `.withdrawn-line[data-key="wd-sg-wsg"]`},
		{`.quiz-card[data-key='quiz-a']`, `.withdrawn-line[data-key="wd-qz-wq:a"]`},
		{`.question-card[data-key='question-wset']`, `.withdrawn-line[data-key="wd-qs-wset"]`},
	} {
		if err := chromedp.Run(p.ctx,
			chromedp.WaitNotPresent(c.gone, chromedp.ByQuery),
			chromedp.WaitVisible(c.line, chromedp.ByQuery),
		); err != nil {
			t.Fatalf("%s should collapse to %s: %v%s", c.gone, c.line, err, diag())
		}
	}
	// The other quiz question is untouched.
	if err := chromedp.Run(p.ctx, chromedp.WaitVisible(`.quiz-card[data-key='quiz-b']`, chromedp.ByQuery)); err != nil {
		t.Fatalf("withdrawing one question hid the other: %v%s", err, diag())
	}

	line := `.withdrawn-line[data-key="wd-sg-wsg"]`
	if txt := evalStr(t, p, `document.querySelector(`+jsQuote(line)+`).innerText`); !strings.Contains(txt, "WD-REASON") || strings.Contains(txt, "WSG-PROPOSED") {
		t.Errorf("the collapsed line should show the reason and hide the proposal until Show, got %q%s", txt, diag())
	}
	// Show opens what it said.
	if err := chromedp.Run(p.ctx,
		chromedp.Click(line+` summary`, chromedp.ByQuery),
		chromedp.WaitVisible(line+` .withdrawn-detail`, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("Show should open the withdrawn suggestion: %v%s", err, diag())
	}
	if txt := evalStr(t, p, `document.querySelector(`+jsQuote(line+` .withdrawn-detail`)+`).innerText`); !strings.Contains(txt, "WSG-PROPOSED") {
		t.Errorf("Show should reveal the proposal, got %q", txt)
	}

	// The walkthrough walks one step; the withdrawn one is listed after it.
	p.openUnderstandTab("walkthrough")
	if err := chromedp.Run(p.ctx,
		chromedp.WaitVisible(`.walk-step[data-key="step-one"]`, chromedp.ByQuery),
		chromedp.WaitVisible(`.withdrawn-line[data-key="wd-step-two"]`, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("the walkthrough should keep step one and collapse step two: %v%s", err, diag())
	}
	if n := evalInt(t, p, `document.querySelectorAll('.walk-step[data-key="step-two"]').length`); n != 0 {
		t.Errorf("the withdrawn step is still a walk stop%s", diag())
	}
}

// lineOf is line n of the fixture file, so the suggestion quotes it exactly.
func lineOf(t *testing.T, p *runningPrereview, file string, n int) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(p.repo, file))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(string(b), "\n")
	if n > len(lines) {
		t.Fatalf("%s has no line %d", file, n)
	}
	return lines[n-1]
}
