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

// execRun is one `prereview exec` run in an agent session, with the test
// playing the agent (the exec calls) and the reviewer (the browser).
type execRun struct {
	t      *testing.T
	binary string
	env    []string
	repo   string
	runs   string // the folder the runs are kept in
	id     string
	ctx    context.Context
}

func newExecRun(t *testing.T) *execRun {
	t.Helper()
	chromium := findChromium(t)
	repo := execruntest.GitRepo(t)
	e := &execRun{t: t, binary: prereviewBinary(t), env: prefsIsolatedEnv(repo), repo: repo, runs: filepath.Join(libraryDirFor(repo), "runs")}
	allocCtx, allocCancel := chromedp.NewExecAllocator(context.Background(), append(chromedp.DefaultExecAllocatorOptions[:],
		chromedp.ExecPath(chromium), chromedp.Flag("headless", true), chromedp.Flag("disable-gpu", true),
		chromedp.Flag("no-sandbox", true), chromedp.WindowSize(1200, 800))...)
	ctx, cancel := chromedp.NewContext(allocCtx)
	t.Cleanup(func() { cancel(); allocCancel() })
	e.ctx = ctx
	return e
}

// exec runs `prereview exec <args>` and returns what it printed.
func (e *execRun) exec(args ...string) string {
	e.t.Helper()
	cmd := exec.Command(e.binary, append([]string{"exec"}, args...)...)
	cmd.Env = e.env
	out, err := cmd.CombinedOutput()
	if err != nil {
		e.t.Fatalf("prereview exec %v: %v\n%s", args, err, out)
	}
	return string(out)
}

// field is the first word after key at the start of a line of out.
func (e *execRun) field(out, key string) string {
	e.t.Helper()
	m := regexp.MustCompile(`(?m)^` + key + `\s+(\S+)`).FindStringSubmatch(out)
	if m == nil {
		e.t.Fatalf("no %s line in:\n%s", key, out)
	}
	return m[1]
}

// review opens the review an exec call printed, and returns it with its
// diagnostics: the page's console, WebSocket frames and HTML, and the server's log.
func (e *execRun) review(out, logName string) (*runningPrereview, func() string) {
	e.t.Helper()
	url, store := e.field(out, "READY"), e.field(out, "STORE")
	if !strings.HasPrefix(url, "http://127.0.0.1:") {
		e.t.Fatalf("the review is not on 127.0.0.1:\n%s", out)
	}
	e.t.Cleanup(func() { // a review server outlives the exec call that started it
		var rec struct {
			PID int `json:"pid"`
		}
		if b, err := os.ReadFile(filepath.Join(store, "server.pid")); err == nil && json.Unmarshal(b, &rec) == nil && rec.PID > 0 {
			_ = syscall.Kill(rec.PID, syscall.SIGKILL)
		}
	})
	p := &runningPrereview{t: e.t, url: url, repo: filepath.Join(e.runs, e.id), store: store, binary: e.binary, stderr: newBytesBuf(), ctx: e.ctx}
	page := captureDiag(e.t, p)
	return p, func() string {
		b, _ := os.ReadFile(filepath.Join(e.runs, e.id, logName))
		return page() + "\nserver log:\n" + string(b)
	}
}

// open navigates to the review and waits for sel.
func (e *execRun) open(p *runningPrereview, sel string, diag func() string) {
	e.t.Helper()
	ctx, cancel := within(p, 30*time.Second)
	defer cancel()
	if err := chromedp.Run(ctx,
		chromedp.EmulateViewport(1200, 800),
		chromedp.Navigate(p.url),
		chromedp.WaitVisible(sel, chromedp.ByQuery),
		chromedp.Sleep(time.Second), // the client's WebSocket, as in waitReady
	); err != nil {
		e.t.Fatalf("open the review and find %s: %v%s", sel, err, diag())
	}
}

// end ends the review with the dialog's button named name, and waits for the
// server to record it.
func (e *execRun) end(p *runningPrereview, name string, want execrun.ReviewState, diag func() string) execrun.ReviewOutcome {
	e.t.Helper()
	ctx, cancel := within(p, 20*time.Second)
	defer cancel()
	if err := chromedp.Run(ctx,
		chromedp.Click(`.queue-dropdown .queue-trigger`, chromedp.ByQuery),
		chromedp.WaitVisible(`.queue-panel button[commandfor='confirm-end-session']`, chromedp.ByQuery),
		chromedp.Click(`.queue-panel button[commandfor='confirm-end-session']`, chromedp.ByQuery),
		chromedp.WaitVisible(`#confirm-end-session[open] button[name='`+name+`']`, chromedp.ByQuery),
		chromedp.Click(`#confirm-end-session button[name='`+name+`']`, chromedp.ByQuery),
	); err != nil {
		e.t.Fatalf("end the review with %s: %v%s", name, err, diag())
	}
	deadline := time.Now().Add(15 * time.Second)
	for {
		if out, _ := (execrun.BinReviews{}).Outcome(p.store); out.State == want {
			return out
		}
		if time.Now().After(deadline) {
			e.t.Fatalf("the review never ended as wanted%s", diag())
		}
		time.Sleep(150 * time.Millisecond)
	}
}

// start begins a run and writes the goal it is asked for; it returns what the
// call that opens the goal review printed.
func (e *execRun) start(args ...string) string {
	e.t.Helper()
	out := e.exec(append([]string{"--agent", "--host", "127.0.0.1"}, args...)...)
	e.id = e.field(out, "RUN")
	if !strings.Contains(out, "DO     goal-draft") {
		e.t.Fatalf("no goal-draft task:\n%s", out)
	}
	if err := os.WriteFile(filepath.Join(e.runs, e.id, "goal.md"), []byte(execGoal), 0o600); err != nil {
		e.t.Fatal(err)
	}
	out = e.exec("next", e.id)
	if !strings.Contains(out, "DO     goal-review") {
		e.t.Fatalf("goal review not handed out:\n%s", out)
	}
	return out
}

func (e *execRun) listed() execrun.Run {
	e.t.Helper()
	var runs []execrun.Run
	if err := json.Unmarshal([]byte(e.exec("list", "--json")), &runs); err != nil || len(runs) != 1 {
		e.t.Fatalf("list: %v (%d runs)", err, len(runs))
	}
	return runs[0]
}

const checksCard = `[id^="qs-exec-checks-"]`

func TestE2E_ExecGoalReview(t *testing.T) {
	e := newExecRun(t)
	out := e.start("--repo", e.repo, "sign the user out when a refresh fails")
	p, diag := e.review(out, "goal-review.log")

	// The link opens the goal, with the commands exec would run shown on it.
	e.open(p, checksCard, diag)
	var body, question string
	if err := chromedp.Run(p.ctx, chromedp.Text(`body`, &body, chromedp.ByQuery), chromedp.Text(checksCard, &question, chromedp.ByQuery)); err != nil {
		t.Fatalf("read the page: %v%s", err, diag())
	}
	if !strings.Contains(body, "Must stay true") || !strings.Contains(body, "Stop and ask when") {
		t.Errorf("the page does not show the goal with its added exit conditions%s", diag())
	}
	if !strings.Contains(question, "go test ./auth/...") || !strings.Contains(question, "Run them") {
		t.Errorf("the checks question = %q", question)
	}

	// The reviewer says no command should run, then approves the goal. The
	// review records exactly what was approved.
	tapIn(t, p, checksCard+` .question-option-form:nth-of-type(2) button[name='pickQuestionOption']`, "pick Run nothing", diag)
	if err := chromedp.Run(p.ctx, chromedp.WaitVisible(checksCard+`.is-sent`, chromedp.ByQuery)); err != nil {
		t.Fatalf("the answer was not sent: %v%s", err, diag())
	}
	if ended := e.end(p, "approveAndEnd", execrun.ReviewApproved, diag); ended.Files["goal.md"] == "" {
		t.Fatalf("the end event names no approved goal: %v%s", ended.Files, diag())
	}

	// The agent says the review is over: the run moves on to the plan draft,
	// with the goal locked and the reviewer's answer kept.
	out = e.exec("next", e.id)
	if !strings.Contains(out, "GOAL   approved; no command will be run") || !strings.Contains(out, "DO     plan-draft") {
		t.Fatalf("after approval:\n%s%s", out, diag())
	}
	if r := e.listed(); r.Stage != execrun.StagePlanDraft || !r.SkipChecks || r.GoalHash == "" {
		t.Errorf("run = %+v", r)
	}
}

// TestE2E_ExecPaused: the agent doing the build cannot go on and says why. The
// reviewer sees the reason and three options on a review of the work so far;
// "Give instructions" hands the build out again.
func TestE2E_ExecPaused(t *testing.T) {
	e := newExecRun(t)
	out := e.start("--no-plan", "--repo", e.repo, "sign the user out when a refresh fails")
	p, diag := e.review(out, "goal-review.log")
	e.open(p, checksCard, diag)
	e.end(p, "approveAndEnd", execrun.ReviewApproved, diag)
	if out = e.exec("next", e.id); !strings.Contains(out, "DO     build") {
		t.Fatalf("the build was not handed out:\n%s%s", out, diag())
	}

	// The agent does some work, then stops and asks.
	r := e.listed()
	if err := os.WriteFile(filepath.Join(r.Worktree, "a.txt"), []byte("one\nretry once\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	const reason = "the staging database needs a password"
	out = e.exec("pause", e.id, "--reason", reason)
	if !strings.Contains(out, "DO     paused") || !strings.Contains(out, reason) {
		t.Fatalf("pause:\n%s", out)
	}
	p, diag = e.review(out, "paused.log")

	// The review shows the work so far, the reason, and the three options.
	const card = `[id^="qs-exec-paused-"]`
	e.open(p, card, diag)
	var question, body string
	if err := chromedp.Run(p.ctx, chromedp.Text(card, &question, chromedp.ByQuery), chromedp.Text(`body`, &body, chromedp.ByQuery)); err != nil {
		t.Fatalf("read the page: %v%s", err, diag())
	}
	for _, want := range []string{reason, "Give instructions", "Change the goal", "Abandon the run"} {
		if !strings.Contains(question, want) {
			t.Errorf("the pause question has no %q: %q", want, question)
		}
	}
	if !strings.Contains(body, "retry once") {
		t.Errorf("the review does not show the work so far%s", diag())
	}

	// The reviewer gives instructions and ends the review: the build goes out again.
	tapIn(t, p, card+` .question-option-form:nth-of-type(1) button[name='pickQuestionOption']`, "pick Give instructions", diag)
	if err := chromedp.Run(p.ctx, chromedp.WaitVisible(card+`.is-sent`, chromedp.ByQuery)); err != nil {
		t.Fatalf("the answer was not sent: %v%s", err, diag())
	}
	e.end(p, "endSession", execrun.ReviewEndedUnapproved, diag)
	out = e.exec("next", e.id)
	if !strings.Contains(out, "DO     build") || !strings.Contains(out, "The run was paused") || !strings.Contains(out, reason) {
		t.Fatalf("after the reviewer's answer:\n%s%s", out, diag())
	}
	if r := e.listed(); r.Stage != execrun.StageBuild || r.PausedReason != "" {
		t.Errorf("run = %+v", r)
	}
}
