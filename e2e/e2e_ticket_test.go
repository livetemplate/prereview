//go:build browser

package e2e

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"

	"github.com/livetemplate/prereview/internal/execrun"
)

// TestE2E_ExecTicket: a run from an issue asks, on the goal and plan page,
// which state each step moves the issue to and whether to send the "started"
// update. Nothing touches the issue before the approval; Send then moves it
// and posts the note, through gh.
func TestE2E_ExecTicket(t *testing.T) {
	e := newExecRun(t)
	tools := t.TempDir()
	calls := filepath.Join(tools, "gh-calls")
	// A gh that records every call and never reaches GitHub.
	gh := `#!/bin/sh
echo "$*" >> '` + calls + `'
case "$1 $2" in
"issue view")
	case "$*" in
	*title,body*) printf '%s\n' '{"title":"Login fails after refresh","body":"The session drops."}' ;;
	*) printf '%s\n' '{"state":"OPEN","labels":[{"name":"bug"}],"comments":[]}' ;;
	esac ;;
"label list") printf 'bug\nin progress\nneeds review\n' ;;
"issue comment") cat > /dev/null ;;
"issue edit") ;;
*) exit 1 ;;
esac
`
	if err := os.WriteFile(filepath.Join(tools, "gh"), []byte(gh), 0o755); err != nil {
		t.Fatal(err)
	}
	e.env = append(e.env, "PATH="+tools+string(os.PathListSeparator)+os.Getenv("PATH"))
	out := e.start("--repo", e.repo, "https://github.com/acme/app/issues/412")
	p, diag := e.review(out, "goal-review.log")
	e.open(p, `.md-view`, diag)
	sent := func() string {
		data, _ := os.ReadFile(calls)
		var out []string
		for _, l := range strings.Split(string(data), "\n") {
			if strings.HasPrefix(l, "issue edit") || strings.HasPrefix(l, "issue comment") || strings.HasPrefix(l, "issue close") {
				out = append(out, l)
			}
		}
		return strings.Join(out, "\n")
	}

	// The mapping: three steps, the states that fit offered first.
	const mapCard, sendCard = `[id^="qs-exec-page-ticket-map-"]`, `[id^="qs-exec-page-ticket-started-"]`
	ctx, cancel := within(p, 30*time.Second)
	defer cancel()
	var mapText, sendText string
	if err := chromedp.Run(ctx, chromedp.WaitVisible(mapCard, chromedp.ByQuery), chromedp.Text(mapCard, &mapText, chromedp.ByQuery), chromedp.Text(sendCard, &sendText, chromedp.ByQuery)); err != nil {
		t.Fatalf("the ticket questions are not on the page: %v%s", err, diag())
	}
	if !strings.Contains(mapText, "in progress") || !strings.Contains(mapText, "Leave it") || !strings.Contains(sendText, "prereview: work on this has started.") {
		t.Errorf("map %q send %q", mapText, sendText)
	}
	opt := func(card string, n int) string {
		return card + ` .question-option-form:nth-of-type(` + string(rune('0'+n)) + `) button[name='pickQuestionOption']`
	}
	tapIn(t, p, opt(mapCard, 1), "started: in progress", diag)
	for _, step := range []string{"in review", "done"} {
		if err := chromedp.Run(ctx, chromedp.Sleep(300*time.Millisecond)); err != nil {
			t.Fatal(err)
		}
		tapIn(t, p, opt(mapCard, 1), step+": the first option", diag)
	}
	if err := chromedp.Run(ctx, chromedp.WaitVisible(mapCard+` button[name='sendQuestionAnswers']:not([disabled])`, chromedp.ByQuery)); err != nil {
		t.Fatalf("the mapping cannot be submitted: %v%s", err, diag())
	}
	tapIn(t, p, mapCard+` button[name='sendQuestionAnswers']:not([disabled])`, "submit the mapping", diag)
	if err := chromedp.Run(ctx, chromedp.WaitVisible(mapCard+`.is-sent`, chromedp.ByQuery), chromedp.WaitVisible(opt(sendCard, 1), chromedp.ByQuery)); err != nil {
		t.Fatalf("the mapping was not sent: %v%s", err, diag())
	}
	tapIn(t, p, opt(sendCard, 1), "Send", diag)
	if err := chromedp.Run(ctx, chromedp.WaitVisible(sendCard+`.is-sent`, chromedp.ByQuery)); err != nil {
		t.Fatalf("Send was not taken: %v%s", err, diag())
	}
	if s := sent(); s != "" {
		t.Fatalf("the issue was touched before the approval:\n%s", s)
	}
	e.end(p, "approveAndEnd", execrun.ReviewApproved, diag)
	out = e.exec("next", e.id)
	s := sent()
	if !strings.Contains(out, "TICKET Updated https://github.com/acme/app/issues/412 (started).") ||
		!strings.Contains(s, "issue edit https://github.com/acme/app/issues/412 --add-label in progress") ||
		!strings.Contains(s, "issue comment https://github.com/acme/app/issues/412 --body-file -") {
		t.Fatalf("after the approval:\n%s\ngh:\n%s", out, s)
	}
}
