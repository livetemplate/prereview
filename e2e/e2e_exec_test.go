//go:build browser

// End-to-end for `prereview exec` in an agent session (#310): the test plays
// the agent. It starts a run, writes the goal it was asked for, and says so;
// exec opens a review of the goal. The reviewer (the browser) sees the commands
// exec would run, answers, and approves; the next call moves the run on.
//
// Run: go test -tags=browser -run TestE2E_ExecGoalReview ./e2e/...

package e2e

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/chromedp/chromedp"

	"github.com/livetemplate/prereview/internal/execrun"
	"github.com/livetemplate/prereview/internal/execrun/execruntest"
)

const execGoal = "## Done when\n" +
	"- `go test ./auth/...` exits 0, and the output is shown.\n" +
	"- A failed refresh signs the user out.\n\n" +
	"## Must stay true\n" +
	"- No test in `auth/` is deleted.\n"

func TestE2E_ExecGoalReview(t *testing.T) {
	chromium := findChromium(t)
	binary := prereviewBinary(t)
	repo := execruntest.GitRepo(t)
	env := prefsIsolatedEnv(repo)
	runs := filepath.Join(libraryDirFor(repo), "runs")

	execCmd := func(args ...string) string {
		t.Helper()
		cmd := exec.Command(binary, append([]string{"exec"}, args...)...)
		cmd.Env = env
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("prereview exec %v: %v\n%s", args, err, out)
		}
		return string(out)
	}
	field := func(out, key string) string {
		t.Helper()
		m := regexp.MustCompile(`(?m)^` + key + `\s+(\S+)`).FindStringSubmatch(out)
		if m == nil {
			t.Fatalf("no %s line in:\n%s", key, out)
		}
		return m[1]
	}

	// The agent starts the run and is handed the goal draft.
	out := execCmd("--agent", "--host", "127.0.0.1", "--repo", repo, "sign the user out when a refresh fails")
	id := field(out, "RUN")
	if !strings.Contains(out, "DO     goal-draft") {
		t.Fatalf("no goal-draft task:\n%s", out)
	}
	goal := filepath.Join(runs, id, "goal.md")
	if err := os.WriteFile(goal, []byte(execGoal), 0o600); err != nil {
		t.Fatal(err)
	}

	// It says the draft is done: exec opens the review and prints its link.
	out = execCmd("next", id)
	url, store := field(out, "READY"), field(out, "STORE")
	t.Cleanup(func() { // the review server outlives the exec call that started it
		var rec struct {
			PID int `json:"pid"`
		}
		if b, err := os.ReadFile(filepath.Join(store, "server.pid")); err == nil && json.Unmarshal(b, &rec) == nil && rec.PID > 0 {
			_ = syscall.Kill(rec.PID, syscall.SIGKILL)
		}
	})
	if !strings.Contains(out, "DO     goal-review") || !strings.HasPrefix(url, "http://127.0.0.1:") {
		t.Fatalf("goal review not handed out on 127.0.0.1:\n%s", out)
	}

	allocCtx, allocCancel := chromedp.NewExecAllocator(context.Background(), append(chromedp.DefaultExecAllocatorOptions[:],
		chromedp.ExecPath(chromium), chromedp.Flag("headless", true), chromedp.Flag("disable-gpu", true),
		chromedp.Flag("no-sandbox", true), chromedp.WindowSize(1200, 800))...)
	ctx, cancel := chromedp.NewContext(allocCtx)
	t.Cleanup(func() { cancel(); allocCancel() })
	p := &runningPrereview{t: t, url: url, repo: filepath.Dir(goal), store: store, binary: binary, stderr: newBytesBuf(), ctx: ctx, cancel: cancel}
	serverLog := func() string {
		b, _ := os.ReadFile(filepath.Join(runs, id, "goal-review.log"))
		return "\nserver log:\n" + string(b)
	}
	pageDiag := captureDiag(t, p)
	diag := func() string { return pageDiag() + serverLog() }

	// The link opens the goal, with the commands exec would run shown on it.
	const card = `[id^="qs-exec-checks-"]`
	var body, question string
	wctx, wcancel := within(p, 30*time.Second)
	defer wcancel()
	if err := chromedp.Run(wctx,
		chromedp.EmulateViewport(1200, 800),
		chromedp.Navigate(url),
		chromedp.WaitVisible(card, chromedp.ByQuery),
		chromedp.Sleep(time.Second), // the client's WebSocket, as in waitReady
		chromedp.Text(`body`, &body, chromedp.ByQuery),
		chromedp.Text(card, &question, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("open the goal review: %v%s", err, diag())
	}
	if !strings.Contains(body, "Must stay true") || !strings.Contains(body, "Stop and ask when") {
		t.Errorf("the page does not show the goal with its added exit conditions%s", diag())
	}
	if !strings.Contains(question, "go test ./auth/...") || !strings.Contains(question, "Run them") {
		t.Errorf("the checks question = %q", question)
	}

	// The reviewer says no command should run, then approves the goal.
	tapIn(t, p, card+` .question-option-form:nth-of-type(2) button[name='pickQuestionOption']`, "pick Run nothing", diag)
	if err := chromedp.Run(wctx,
		chromedp.WaitVisible(card+`.is-sent`, chromedp.ByQuery),
		chromedp.Click(`.queue-dropdown .queue-trigger`, chromedp.ByQuery),
		chromedp.WaitVisible(`.queue-panel button[commandfor='confirm-end-session']`, chromedp.ByQuery),
		chromedp.Click(`.queue-panel button[commandfor='confirm-end-session']`, chromedp.ByQuery),
		chromedp.WaitVisible(`#confirm-end-session[open] button[name='approveAndEnd']`, chromedp.ByQuery),
		chromedp.Click(`#confirm-end-session button[name='approveAndEnd']`, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("answer and approve: %v%s", err, diag())
	}
	deadline := time.Now().Add(15 * time.Second)
	for {
		if out, _ := (execrun.BinReviews{}).Outcome(store); out.State == execrun.ReviewApproved {
			// The review recorded exactly what was approved.
			if out.Files["goal.md"] == "" {
				t.Fatalf("the end event names no approved goal: %v%s", out.Files, diag())
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the review never ended as approved%s", diag())
		}
		time.Sleep(150 * time.Millisecond)
	}

	// The agent says the review is over: the run moves on to the plan draft,
	// with the goal locked and the reviewer's answer kept.
	out = execCmd("next", id)
	if !strings.Contains(out, "GOAL   approved; no command will be run") || !strings.Contains(out, "DO     plan-draft") {
		t.Fatalf("after approval:\n%s%s", out, diag())
	}
	var listed []execrun.Run
	if err := json.Unmarshal([]byte(execCmd("list", "--json")), &listed); err != nil || len(listed) != 1 {
		t.Fatalf("list: %v (%d runs)", err, len(listed))
	}
	if r := listed[0]; r.Stage != execrun.StagePlanDraft || !r.SkipChecks || r.GoalHash == "" {
		t.Errorf("run = %+v", r)
	}
}
