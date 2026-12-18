//go:build browser

// End-to-end for `handcar exec` in an agent session (#310): the test plays
// the agent. It starts a run, writes the goal it was asked for, and says so;
// exec opens a review of the goal. The reviewer (the browser) sees the commands
// exec would run, answers, and approves; the next call moves the run on.
//
// Run: go test -tags=browser -run TestE2E_ExecGoalReview ./e2e/...

package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/chromedp/chromedp"

	"github.com/livetemplate/handcar/internal/execrun"
	"github.com/livetemplate/handcar/internal/execrun/execruntest"
)

const execGoal = "## Done when\n" +
	"- `go test ./auth/...` exits 0, and the output is shown.\n" +
	"- A failed refresh signs the user out.\n\n" +
	"## Must stay true\n" +
	"- No test in `auth/` is deleted.\n"

// execRun is one `handcar exec` run in an agent session, with the test
// playing the agent (the exec calls) and the reviewer (the browser).
type execRun struct {
	learned int // learning jobs the test finished, as the agent
	t       *testing.T
	binary  string
	env     []string
	plan    string // the plan the agent writes; empty for the default
	repo    string
	runs    string // the folder the runs are kept in
	goal    string // what the "agent" writes when asked for the goal
	id      string
	ctx     context.Context
}

func newExecRun(t *testing.T) *execRun {
	t.Helper()
	chromium := findChromium(t)
	repo := execruntest.GitRepo(t)
	e := &execRun{t: t, binary: prereviewBinary(t), env: append(prefsIsolatedEnv(repo), "HANDCAR_EXEC_NO_OPEN=1"), repo: repo, goal: execGoal, runs: filepath.Join(libraryDirFor(repo), "runs")}
	// exec starts each review as a server of its own, which outlives the call
	// that started it. Stop every one this test's runs started: each names a
	// path under this test's library.
	t.Cleanup(func() { _ = exec.Command("pkill", "-f", libraryDirFor(repo)).Run() })
	allocCtx, allocCancel := chromedp.NewExecAllocator(context.Background(), append(chromedp.DefaultExecAllocatorOptions[:],
		chromedp.ExecPath(chromium), chromedp.Flag("headless", true), chromedp.Flag("disable-gpu", true),
		chromedp.Flag("no-sandbox", true), chromedp.WindowSize(1200, 800))...)
	ctx, cancel := chromedp.NewContext(allocCtx)
	t.Cleanup(func() { cancel(); allocCancel() })
	e.ctx = ctx
	return e
}

// exec runs `handcar exec <args>` and returns what it printed.
func (e *execRun) exec(args ...string) string {
	e.t.Helper()
	cmd := exec.Command(e.binary, append([]string{"exec"}, args...)...)
	cmd.Env = e.env
	out, err := cmd.CombinedOutput()
	if err != nil {
		// A review that failed to start names its log: show it.
		var logs string
		if m := regexp.MustCompile(`see (\S+\.log)`).FindStringSubmatch(string(out)); m != nil {
			b, _ := os.ReadFile(m[1])
			logs = "\n--- " + m[1] + " ---\n" + string(b)
		}
		e.t.Fatalf("handcar exec %v: %v\n%s%s", args, err, out, logs)
	}
	// After an approval exec hands out learning from that review. The test is
	// the agent: it finishes the job, as `handcar learn finish` would after
	// proposing lessons, and says so; what that call prints follows.
	if m := learnJob.FindStringSubmatch(string(out)); m != nil && strings.Contains(string(out), "DO     learn from the review you approved") {
		finish := exec.Command(e.binary, "learn", "finish", m[1])
		finish.Env = e.env
		if fout, err := finish.CombinedOutput(); err != nil {
			e.t.Fatalf("handcar learn finish %s: %v\n%s", m[1], err, fout)
		}
		e.learned++
		return string(out) + e.exec("next", e.id)
	}
	return string(out)
}

// asking is an exec call that waits on a question on the run's page.
type asking struct {
	e    *execRun
	out  *bytesBuf
	done chan error
}

// execAsking starts an exec call that stops to ask on the run's page, and
// returns once it asks, with the page's address.
func (e *execRun) execAsking(args ...string) (*asking, string) {
	e.t.Helper()
	cmd := exec.Command(e.binary, append([]string{"exec"}, args...)...)
	cmd.Env = e.env
	a := &asking{e: e, out: newBytesBuf(), done: make(chan error, 1)}
	cmd.Stdout, cmd.Stderr = a.out, a.out
	if err := cmd.Start(); err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(func() { _ = cmd.Process.Kill() })
	go func() { a.done <- cmd.Wait() }()
	ready := regexp.MustCompile(`(?s)ASK    on the run's page.*?\nREADY  (\S+)`)
	deadline := time.Now().Add(60 * time.Second)
	for time.Now().Before(deadline) {
		if m := ready.FindStringSubmatch(a.out.String()); m != nil {
			return a, m[1]
		}
		select {
		case err := <-a.done:
			e.t.Fatalf("handcar exec %v ended before it asked: %v\n%s", args, err, a.out)
		case <-time.After(50 * time.Millisecond):
		}
	}
	e.t.Fatalf("handcar exec %v never asked on the run's page:\n%s", args, a.out)
	return nil, ""
}

// wait is what the call printed, once the answer let it finish.
func (a *asking) wait() string {
	a.e.t.Helper()
	select {
	case err := <-a.done:
		if err != nil {
			a.e.t.Fatalf("handcar exec: %v\n%s", err, a.out)
		}
	case <-time.After(60 * time.Second):
		a.e.t.Fatalf("handcar exec still waits after the answer:\n%s", a.out)
	}
	return a.out.String()
}

// runPage opens the run's page at url, with the page's console, socket frames
// and HTML, and the page server's log, for diagnostics.
func (e *execRun) runPage(url string) (*runningPrereview, func() string) {
	e.t.Helper()
	e.t.Cleanup(func() {
		var page struct {
			PID int `json:"pid"`
		}
		if b, err := os.ReadFile(filepath.Join(e.runs, e.id, "page.json")); err == nil && json.Unmarshal(b, &page) == nil && page.PID > 0 {
			_ = syscall.Kill(page.PID, syscall.SIGKILL)
		}
	})
	p := &runningPrereview{t: e.t, url: url, repo: filepath.Join(e.runs, e.id), binary: e.binary, stderr: newBytesBuf(), ctx: e.ctx}
	page := captureDiag(e.t, p)
	return p, func() string {
		b, _ := os.ReadFile(filepath.Join(e.runs, e.id, "page.log"))
		return page() + "\nrun page log:\n" + string(b)
	}
}

var learnJob = regexp.MustCompile(`handcar learn finish (j[0-9a-f]+)`)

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
	e.t.Cleanup(func() { // so does the run's page
		var page struct {
			PID int `json:"pid"`
		}
		if b, err := os.ReadFile(filepath.Join(e.runs, e.id, "page.json")); err == nil && json.Unmarshal(b, &page) == nil && page.PID > 0 {
			_ = syscall.Kill(page.PID, syscall.SIGKILL)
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
	endSessionWith(e.t, p, name, diag)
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

// approveOnHeader taps the next step's button on the toolbar, checks it
// reads label, waits for the review to end approved, and for the page to
// open the run's timeline.
func (e *execRun) approveOnHeader(p *runningPrereview, label string, diag func() string) execrun.ReviewOutcome {
	e.t.Helper()
	const button = `header.bar .next-step button[name='approveAndEnd']`
	var text string
	if err := chromedp.Run(p.ctx, chromedp.WaitVisible(button, chromedp.ByQuery),
		chromedp.Evaluate(`document.querySelector("`+button+`").firstChild.textContent`, &text)); err != nil {
		e.t.Fatalf("no next step on the toolbar: %v%s", err, diag())
	}
	if strings.TrimSpace(text) != label {
		e.t.Fatalf("the next step reads %q, not %q%s", text, label, diag())
	}
	out := e.end(p, "approveAndEnd", execrun.ReviewApproved, diag)
	// The page hands over to the run's timeline.
	waitJSDiag(e.t, p, `location.pathname === "/_run/" && !!document.querySelector("body")`, "the timeline after "+label, diag)
	return out
}

// start begins a run and writes the files it is asked for (a plan first unless
// --no-plan, then the goal); it returns what the call that opens the approval
// review printed.
func (e *execRun) start(args ...string) string {
	e.t.Helper()
	out := e.exec(append([]string{"--agent", "--host", "127.0.0.1"}, args...)...)
	e.id = e.field(out, "RUN")
	if strings.Contains(out, "DO     plan-draft") {
		plan := e.plan
		if plan == "" {
			plan = "# Plan\n\nRetry inside the refresh call.\n"
		}
		if err := os.WriteFile(filepath.Join(e.runs, e.id, "plan.md"), []byte(plan), 0o600); err != nil {
			e.t.Fatal(err)
		}
		out = e.exec("next", e.id)
	}
	if !strings.Contains(out, "DO     goal-draft") {
		e.t.Fatalf("no goal-draft task:\n%s", out)
	}
	if err := os.WriteFile(filepath.Join(e.runs, e.id, "goal.md"), []byte(e.goal), 0o600); err != nil {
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

func TestE2E_ExecPlanGoalReview(t *testing.T) {
	e := newExecRun(t)
	out := e.start("--repo", e.repo, "sign the user out when a refresh fails")
	p, diag := e.review(out, "goal-review.log")

	// The link opens one page, the goal above the plan, with the commands exec
	// would run shown on it.
	e.open(p, checksCard, diag)
	captureShot(t, p.ctx, "stop-goal-plan", dismissBanners, toGoal)
	var body, question string
	if err := chromedp.Run(p.ctx, chromedp.Text(`body`, &body, chromedp.ByQuery), chromedp.Text(checksCard, &question, chromedp.ByQuery)); err != nil {
		t.Fatalf("read the page: %v%s", err, diag())
	}
	if goal, plan := strings.Index(body, "Must stay true"), strings.Index(body, "Retry inside the refresh call."); goal < 0 || plan < goal || !strings.Contains(body, "Start building") || !strings.Contains(body, "The goal (locked when you approve") {
		t.Errorf("the page does not show the goal above the plan, saying what approving does%s", diag())
	}
	if !strings.Contains(body, "Must stay true") || !strings.Contains(body, "Stop and ask when") {
		t.Errorf("the page does not show the goal with its added exit conditions%s", diag())
	}
	if !strings.Contains(question, "go test ./auth/...") || !strings.Contains(question, "Run them") {
		t.Errorf("the checks question = %q", question)
	}

	// The reviewer says no command should run, then approves the goal. The
	// review records exactly what was approved.
	answerGoalQuestion(t, p, 2, diag)
	if ended := e.end(p, "approveAndEnd", execrun.ReviewApproved, diag); ended.Files["plan-and-goal.md"] == "" {
		t.Fatalf("the end event names no approved page: %v%s", ended.Files, diag())
	}

	// The agent says the review is over: the run builds, with the goal locked
	// and the reviewer's answer kept. There is no second review.
	out = e.exec("next", e.id)
	if !strings.Contains(out, "GOAL   approved; no command will be run") || !strings.Contains(out, "DO     build") {
		t.Fatalf("after approval:\n%s%s", out, diag())
	}
	// The approval was learned from, before the build was handed out.
	if e.learned != 1 || !strings.Contains(out, "DO     learn from the review you approved") {
		t.Errorf("learned %d times; the learning task was not handed out first:\n%s", e.learned, out)
	}
	if r := e.listed(); r.Stage != execrun.StageBuild || !r.SkipChecks || r.GoalHash == "" {
		t.Errorf("run = %+v", r)
	}

	// The agent proposes a new goal. The reviewer sees what differs and
	// approves; the run builds on against it.
	newGoal := filepath.Join(e.runs, e.id, "new-goal.md")
	mustWrite(t, filepath.Join(e.runs, e.id), "new-goal.md", "## Done when\n- The user is signed out after one retry.\n\n## Must stay true\n- A valid session stays.\n\n## Stop and ask when\n- Stuck.\n")
	e.exec("goal", e.id, "--file", newGoal, "--reason", "the retry count was wrong")
	out = e.exec("next", e.id)
	if !strings.Contains(out, "DO     goal-change") {
		t.Fatalf("no goal change review:\n%s", out)
	}
	p, diag = e.review(out, "goal-change.log")
	e.open(p, `.md-view`, diag)
	if err := chromedp.Run(p.ctx, chromedp.Text(`body`, &body, chromedp.ByQuery)); err != nil {
		t.Fatalf("read the change: %v%s", err, diag())
	}
	for _, want := range []string{"do you accept the new goal", "the retry count was wrong", "What changes", "The user is signed out after one retry."} {
		if !strings.Contains(body, want) {
			t.Errorf("the change page does not show %q%s", want, diag())
		}
	}
	e.end(p, "approveAndEnd", execrun.ReviewApproved, diag)
	out = e.exec("next", e.id)
	if !strings.Contains(out, "DO     build") || !strings.Contains(out, "The goal changed") {
		t.Fatalf("after the change:\n%s%s", out, diag())
	}
}

// TestE2E_ExecPaused: the agent doing the build cannot go on and says why. The
// reviewer sees the reason and three options on a review of the work so far;
// "Carry on" hands the build out again.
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
	for _, want := range []string{reason, "Carry on", "Change the goal", "Abandon the run"} {
		if !strings.Contains(question, want) {
			t.Errorf("the pause question has no %q: %q", want, question)
		}
	}
	if !strings.Contains(body, "retry once") {
		t.Errorf("the review does not show the work so far%s", diag())
	}

	// The reviewer answers, and does not end the review: the answer alone
	// sends the build out again. The queue does not count the answer as work.
	tapIn(t, p, card+` .question-option-form:nth-of-type(1) button[name='pickQuestionOption']`, "pick Carry on", diag)
	var queued int
	if err := chromedp.Run(p.ctx, chromedp.WaitVisible(card+`.is-sent`, chromedp.ByQuery),
		chromedp.Evaluate(`document.querySelectorAll('.queued-badge, .queue-kind-question').length`, &queued)); err != nil {
		t.Fatalf("the answer was not sent: %v%s", err, diag())
	}
	if queued != 0 {
		t.Errorf("the answer to exec's own question reads as queued work (%d element(s))%s", queued, diag())
	}
	out = e.exec("next", e.id)
	if !strings.Contains(out, "DO     build") || !strings.Contains(out, "The run was paused") || !strings.Contains(out, reason) {
		t.Fatalf("after the reviewer's answer:\n%s%s", out, diag())
	}
	// The page is still up, and the card says what the answer did.
	if err := chromedp.Run(p.ctx, chromedp.Poll(`document.querySelector('[id^="qs-exec-paused-"]')?.closest('body').innerText.includes('Your answer is in. The agent is carrying on')`, nil, chromedp.WithPollingTimeout(15*time.Second))); err != nil {
		t.Fatalf("the answer was not acknowledged on the page: %v%s", err, diag())
	}
	if r := e.listed(); r.Stage != execrun.StageBuild || r.PausedReason != "" {
		t.Errorf("run = %+v", r)
	}

	// The run pauses a second time. The review shows the new question only:
	// the first one is settled and its card is out of the way.
	out = e.exec("pause", e.id, "--reason", "the vault is sealed")
	if !strings.Contains(out, "DO     paused") {
		t.Fatalf("second pause:\n%s", out)
	}
	p, diag = e.review(out, "paused.log")
	e.open(p, card, diag)
	var cards int
	var text string
	if err := chromedp.Run(p.ctx, chromedp.Evaluate(`[...document.querySelectorAll('[id^="qs-exec-paused-"]')].filter(c => c.offsetParent !== null).length`, &cards),
		chromedp.Text(`body`, &text, chromedp.ByQuery)); err != nil {
		t.Fatalf("read the second pause: %v%s", err, diag())
	}
	if cards != 1 || !strings.Contains(text, "the vault is sealed") || strings.Contains(text, "Your answer is in") {
		t.Errorf("the second pause shows %d question card(s), want only the new one%s", cards, diag())
	}
}

// TestE2E_ExecCodeReview: a run from a prompt to a pull request. The agent
// builds; the reviewer comments on the work; the agent answers the comment;
// the reviewer refreshes and approves; exec checks the approved work; the agent
// commits it; exec pushes the branch and opens one pull request.
func TestE2E_ExecCodeReview(t *testing.T) {
	e := newExecRun(t)
	e.goal = "## Done when\n- `test -f done.txt` exits 0.\n\n## Must stay true\n- `a.txt` stays as it is.\n"

	// A remote to push to, an identity to commit with, and a gh that records
	// what it is asked instead of calling GitHub.
	tools := t.TempDir()
	bare := filepath.Join(tools, "origin.git")
	runCmd(t, tools, "git", "init", "-q", "--bare", bare)
	runCmd(t, e.repo, "git", "remote", "add", "origin", bare)
	e.sendsByPR(bare)
	runCmd(t, e.repo, "git", "config", "user.name", "t")
	runCmd(t, e.repo, "git", "config", "user.email", "t@example.com")
	gh := "#!/bin/sh\necho \"$*\" >> \"" + filepath.Join(tools, "gh-calls") + "\"\n" +
		"if [ \"$2\" = create ]; then cat > /dev/null; echo https://github.com/acme/app/pull/431; else exit 1; fi\n"
	if err := os.WriteFile(filepath.Join(tools, "gh"), []byte(gh), 0o755); err != nil {
		t.Fatal(err)
	}
	e.env = append(e.env, "PATH="+tools+string(os.PathListSeparator)+os.Getenv("PATH"))

	// Goal approved; the agent builds, and the checks pass.
	out := e.start("--no-watch", "--no-plan", "--repo", e.repo, "Retry a timed-out login once before showing an error")
	p, diag := e.review(out, "goal-review.log")
	e.open(p, checksCard, diag)
	captureTimeline(t, p.ctx, p.url, "timeline-1-goal")
	captureShot(t, p.ctx, "timeline-1b-goal-page", dismissBanners)
	e.end(p, "approveAndEnd", execrun.ReviewApproved, diag)
	runPage := p.url // the run's one address: its page serves every stop
	if out = e.exec("next", e.id); !strings.Contains(out, "DO     build") || !strings.Contains(out, "a change to these pauses the run: a.txt") {
		t.Fatalf("build not handed out:\n%s", out)
	}
	captureTimeline(t, p.ctx, runPage, "timeline-2-build")
	r := e.listed()
	mustWrite(t, r.Worktree, "done.txt", "ok\n")
	mustWrite(t, r.Worktree, "login.go", "package login\n\nfunc Login() {}\n")
	out = e.exec("next", e.id)
	if !strings.Contains(out, "CHECK  test -f done.txt   ok") || !strings.Contains(out, "DO     code-review") {
		t.Fatalf("code review not opened:\n%s", out)
	}

	// The reviewer sees the work and comments on it.
	p, diag = e.review(out, "code-review.log")
	e.open(p, `#files-drawer button.file-btn`, diag)
	p.clickFile("login.go")
	addLineComment(t, p, 0, 3, "retry once before giving up")

	// The agent answers the comment the way the skill says, then says so.
	agent := func(args ...string) string {
		t.Helper()
		cmd := exec.Command(e.binary, args...)
		cmd.Env = e.env
		b, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("handcar %v: %v\n%s%s", args, err, b, diag())
		}
		return string(b)
	}
	var comments []struct {
		ID string `json:"id"`
	}
	deadline := time.Now().Add(10 * time.Second)
	for len(comments) == 0 {
		if err := json.Unmarshal([]byte(agent("comments", "--out", p.store, "--json")), &comments); err != nil {
			t.Fatalf("comments: %v", err)
		}
		if time.Now().After(deadline) {
			t.Fatalf("the comment never reached the agent%s", diag())
		}
		time.Sleep(150 * time.Millisecond)
	}
	agent("status", "--out", p.store, "working", "Adding the retry")
	mustWrite(t, r.Worktree, "login.go", "package login\n\nfunc Login() { retry() }\n\nfunc retry() {}\n")
	agent("done", "--out", p.store, comments[0].ID)
	agent("status", "--out", p.store, "done", "Login retries once")

	// The reviewer refreshes to see the change, and approves what they see.
	ctx, cancel := within(p, 30*time.Second)
	defer cancel()
	if err := chromedp.Run(ctx,
		chromedp.WaitVisible(`button[name='refreshDiff']`, chromedp.ByQuery),
		chromedp.Click(`button[name='refreshDiff']`, chromedp.ByQuery),
		chromedp.WaitNotPresent(`button[name='refreshDiff']`, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("refresh to see the agent's change: %v%s", err, diag())
	}
	captureShot(t, p.ctx, "stop-code-review", dismissBanners)
	captureTimeline(t, p.ctx, p.url, "timeline-3-review")
	// The run is on the toolbar: its step, which links to the timeline and
	// names the page in its tooltip, and the call, one tap named for what it
	// allows. No band under the toolbar, no note, and no commit question.
	p.clickFile("done.txt")
	header := evalStr(t, p, `(() => {
	  const s = document.querySelector('header.bar a.tb-run-step'), b = document.querySelector('header.bar .next-step-go');
	  if (!s || !b || !s.checkVisibility() || !b.checkVisibility()) return 'missing';
	  return [s.getAttribute('href'), s.textContent.trim(), s.title, b.textContent.trim(), document.querySelectorAll('.run-header, .next-step-bar, header.bar .next-step-why, header.bar .next-step-hold').length].join('|') })()`)
	if f := strings.Split(header, "|"); len(f) != 5 || f[0] != "/_run/" || !strings.Contains(f[1], "step 4 of 8") || !strings.HasPrefix(f[2], "Review the code") || f[3] != "Commit" || f[4] != "0" {
		t.Errorf("the toolbar should hold the step (a link to the timeline, titled for the page) and Commit, and nothing else of the run: %q%s", header, diag())
	}
	if n := evalInt(t, p, `document.querySelectorAll('[id^="qs-exec-ship-"]').length`); n != 0 {
		t.Errorf("the commit question is still asked (%d)%s", n, diag())
	}
	if ended := e.approveOnHeader(p, "Commit", diag); ended.Files["login.go"] == "" {
		t.Fatalf("the approval names no login.go: %v%s", ended.Files, diag())
	}

	// exec checks the approved work again and asks for the pull request's text.
	out = e.exec("next", e.id)
	if !strings.Contains(out, "the reviewer allowed the commit") || !strings.Contains(out, "CHECK  test -f done.txt   ok") || !strings.Contains(out, "DO     commit") {
		t.Fatalf("after the code approval:\n%s%s", out, diag())
	}
	// The agent commits the approved work and writes the text. exec commits nothing.
	runCmd(t, r.Worktree, "git", "add", "-A")
	runCmd(t, r.Worktree, "git", "commit", "-q", "-m", "Retry the login once")
	head, _ := exec.Command("git", "-C", r.Worktree, "rev-parse", "HEAD").Output()
	mustWrite(t, filepath.Join(e.runs, e.id), "pr.md", "Retry the login once\n\nA failed login now retries. See [the issue](https://github.com/acme/app/issues/412).\n")
	// The agent saved a screenshot of what it saw, for the evidence.
	var shot bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 40, 20))
	for i := range img.Pix {
		img.Pix[i] = 200
	}
	if err := png.Encode(&shot, img); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, filepath.Join(e.runs, e.id, "evidence"), "login.png", shot.String())
	// The commit is not pushed. exec opens the last review: the pull request
	// text, the commit and the change, on one page.
	out = e.exec("next", e.id)
	if !strings.Contains(out, "COMMIT ") || !strings.Contains(out, "DO     push-review") || strings.Contains(out, "PUSH ") {
		t.Fatalf("after the commit:\n%s", out)
	}
	notPushed := func(when string) {
		t.Helper()
		if tip, _ := exec.Command("git", "-C", bare, "branch", "--list", "exec/"+e.id).Output(); len(strings.TrimSpace(string(tip))) != 0 {
			t.Fatalf("%s: the branch is on the remote", when)
		}
		if calls, _ := os.ReadFile(filepath.Join(tools, "gh-calls")); strings.Contains(string(calls), "pr create") {
			t.Fatalf("%s: a pull request was opened", when)
		}
	}
	notPushed("before the last review")
	p, diag = e.review(out, "push-review.log")
	e.open(p, `.md-view`, diag)
	captureShot(t, p.ctx, "stop-last-review", dismissBanners)
	captureTimeline(t, p.ctx, p.url, "timeline-4-last-review")
	var page string
	if err := chromedp.Run(p.ctx, chromedp.Text(`body`, &page, chromedp.ByQuery)); err != nil {
		t.Fatalf("read the last review: %v%s", err, diag())
	}
	for _, want := range []string{"Retry the login once", "A failed login now retries.", "To be pushed", strings.TrimSpace(string(head))[:7], "exec/" + e.id, "func retry() {}"} {
		if !strings.Contains(page, want) {
			t.Errorf("the last review does not show %q%s", want, diag())
		}
	}
	notPushed("while the last review is open")
	// The evidence is on the page, at phone width: what the agent saved, the
	// screenshot loaded through the run's one address.
	var loaded bool
	if err := chromedp.Run(p.ctx, chromedp.EmulateViewport(390, 844),
		chromedp.Poll(`(() => { const i = document.querySelector('.md-view img[src$="evidence/login.png"]'); return !!i && i.complete && i.naturalWidth === 40 })()`, &loaded, chromedp.WithPollingTimeout(15*time.Second))); err != nil || !loaded {
		t.Errorf("the saved screenshot does not load (%v)%s", err, diag())
	}
	for _, want := range []string{"Evidence", "Saved by the agent", "login.png"} {
		if !strings.Contains(page, want) {
			t.Errorf("the last review does not show %q%s", want, diag())
		}
	}
	// Back to the width the rest of this test drives the page at.
	if err := chromedp.Run(p.ctx, chromedp.EmulateReset()); err != nil {
		t.Fatal(err)
	}
	// The task asked the agent to write the quiz first. The test is the agent:
	// it submits one through handcar quiz, and the reviewer answers it on
	// the page. Approving before that answer would push nothing.
	if !strings.Contains(out, "write a quiz for the reviewer") {
		t.Fatalf("the last review does not ask for the quiz:\n%s", out)
	}
	e.submitQuiz(p.store)
	answerQuiz(t, p, diag)
	// A link out of the review opens in a new tab, so the review stays open.
	var target string
	if err := chromedp.Run(p.ctx, chromedp.AttributeValue(`.md-view a[href="https://github.com/acme/app/issues/412"]`, "target", &target, nil, chromedp.ByQuery)); err != nil || target != "_blank" {
		t.Errorf("the issue link opens in this tab (target %q, %v)%s", target, err, diag())
	}
	e.end(p, "approveAndEnd", execrun.ReviewApproved, diag)
	out = e.exec("next", e.id)
	if !strings.Contains(out, "PUSH ") || !strings.Contains(out, "DONE   https://github.com/acme/app/pull/431") {
		t.Fatalf("no pull request:\n%s", out)
	}
	captureTimeline(t, p.ctx, runPage, "timeline-5-done")

	// One pull request, for the pushed branch that holds the approved work.
	calls, _ := os.ReadFile(filepath.Join(tools, "gh-calls"))
	if n := strings.Count(string(calls), "pr create"); n != 1 || !strings.Contains(string(calls), "--head exec/"+e.id+" --title Retry the login once") {
		t.Errorf("gh was called %d time(s): %q", n, calls)
	}
	pushed, err := exec.Command("git", "-C", bare, "show", "exec/"+e.id+":login.go").Output()
	if err != nil || !strings.Contains(string(pushed), "retry()") {
		t.Errorf("the pushed branch does not hold the approved work: %q, %v", pushed, err)
	}
	if tip, _ := exec.Command("git", "-C", bare, "rev-parse", "exec/"+e.id).Output(); len(head) == 0 || string(tip) != string(head) {
		t.Errorf("pushed %q, want the agent's commit %s", tip, head)
	}
	if got := e.listed(); got.Stage != execrun.StageDone || got.PR == "" {
		t.Errorf("run = %+v", got)
	}
}

// TestE2E_ExecHeadless: a run with no agent session. One `handcar exec`
// process starts a (fake) Claude Code for each task and keeps going; only the
// reviewer, in the browser, moves it on. They approve the goal, comment on the
// work, allow the commit and the push, and approve. No `exec next` is called.
func TestE2E_ExecHeadless(t *testing.T) {
	e := newExecRun(t)
	tools := t.TempDir()
	bare := filepath.Join(tools, "origin.git")
	runCmd(t, tools, "git", "init", "-q", "--bare", bare)
	runCmd(t, e.repo, "git", "remote", "add", "origin", bare)
	e.sendsByPR(bare)
	runCmd(t, e.repo, "git", "config", "user.name", "t")
	runCmd(t, e.repo, "git", "config", "user.email", "t@example.com")
	gh := "#!/bin/sh\necho \"$*\" >> \"" + filepath.Join(tools, "gh-calls") + "\"\n" +
		"if [ \"$2\" = create ]; then cat > /dev/null; echo https://github.com/acme/app/pull/431; else exit 1; fi\n"
	if err := os.WriteFile(filepath.Join(tools, "gh"), []byte(gh), 0o755); err != nil {
		t.Fatal(err)
	}
	// The fake agent: what Claude Code would do for each kind of task.
	calls := filepath.Join(tools, "claude-calls")
	ok := `printf '%s\n' '{"result":"done","is_error":false,"subtype":"success","num_turns":1,"total_cost_usd":0.01}'`
	claude := `#!/bin/sh
echo "$*" >> '` + calls + `'
rundir=""; prev=""
for a in "$@"; do [ "$prev" = "--add-dir" ] && rundir="$a"; prev="$a"; done
case "$*" in
*"handcar learn finish"*)
	job=$(printf '%s' "$*" | grep -o 'handcar learn finish j[0-9a-f]*' | head -1 | sed 's/.* //')
	'` + e.binary + `' learn finish "$job" > /dev/null
	` + ok + ` ;;
*"write a quiz for the reviewer"*)
	store=$(printf '%s' "$2" | sed -n 's/.*quiz --out "\([^"]*\)" --file.*/\1/p' | head -1)
	printf '%s' '` + lastQuiz + `' > "$rundir/quiz.json"
	'` + e.binary + `' quiz --out "$store" --file "$rundir/quiz.json" > /dev/null
	` + ok + ` ;;
*"--permission-mode plan"*)
	printf '%s\n' '{"result":"## Done when\n- ` + "`test -f done.txt`" + ` exits 0.\n\n## Must stay true\n- ` + "`a.txt`" + ` stays as it is.","is_error":false,"num_turns":1,"total_cost_usd":0.01}' ;;
*"/goal #"*)
	echo ok > done.txt
	printf 'package login\n\nfunc Login() {}\n' > login.go
	` + ok + ` ;;
*"Work this one batch"*)
	store=$(printf '%s' "$2" | sed -n 's/.*comments --out "\([^"]*\)" --json.*/\1/p' | head -1)
	id=$('` + e.binary + `' comments --out "$store" --json | grep -o '"id": *"[^"]*"' | head -1 | sed 's/.*"\([^"]*\)"$/\1/')
	'` + e.binary + `' status --out "$store" working "Adding the retry" > /dev/null
	printf 'package login\n\nfunc Login() { retry() }\n\nfunc retry() {}\n' > login.go
	'` + e.binary + `' done --out "$store" "$id" > /dev/null
	'` + e.binary + `' status --out "$store" done "Login retries once" > /dev/null
	` + ok + ` ;;
*"pull request"*)
	git add -A && git commit -q -m "Retry the login once"
	printf 'Retry the login once\n\nA failed login now retries.\n' > "$rundir/pr.md"
	` + ok + ` ;;
*) echo "unexpected task" >&2; exit 1 ;;
esac
`
	if err := os.WriteFile(filepath.Join(tools, "claude"), []byte(claude), 0o755); err != nil {
		t.Fatal(err)
	}
	e.env = append(e.env, "PATH="+tools+string(os.PathListSeparator)+os.Getenv("PATH"), "HANDCAR_EXEC_CLAUDE="+filepath.Join(tools, "claude"))

	// One process for the whole run.
	logPath := filepath.Join(tools, "exec.out")
	logFile, err := os.Create(logPath)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(e.binary, "exec", "--host", "127.0.0.1", "--no-watch", "--no-plan", "--repo", e.repo, "retry the login once")
	cmd.Env, cmd.Stdout, cmd.Stderr = e.env, logFile, logFile
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	t.Cleanup(func() { _ = cmd.Process.Kill(); logFile.Close() })
	output := func() string { b, _ := os.ReadFile(logPath); return string(b) }
	// waitFor waits until the run has printed want n times, and returns the
	// output from the last of them on.
	waitFor := func(want string, n int) string {
		t.Helper()
		deadline := time.Now().Add(60 * time.Second)
		for {
			out := output()
			if strings.Count(out, want) >= n {
				return out[strings.LastIndex(out, want):]
			}
			select {
			case err := <-exited:
				t.Fatalf("exec ended (%v) before printing %q %d time(s):\n%s", err, want, n, output())
			default:
			}
			if time.Now().After(deadline) {
				t.Fatalf("exec never printed %q %d time(s):\n%s", want, n, out)
			}
			time.Sleep(150 * time.Millisecond)
		}
	}

	// The goal review: the agent drafted the goal read-only, exec saved it.
	waitFor("STORE ", 1)
	e.id = e.field(output(), "RUN")
	p, diag := e.review(output()[strings.LastIndex(output(), "READY "):], "goal-review.log")
	e.open(p, checksCard, diag)
	e.end(p, "approveAndEnd", execrun.ReviewApproved, diag)

	// The build runs and the checks pass with nobody calling exec; the code
	// review opens by itself.
	waitFor("STORE ", 2)
	if got := output(); !strings.Contains(got, "AGENT  build   finished") || !strings.Contains(got, "CHECK  test -f done.txt   ok") {
		t.Fatalf("the build did not run by itself:\n%s", got)
	}
	p, diag = e.review(output()[strings.LastIndex(output(), "READY "):], "code-review.log")
	e.open(p, `#files-drawer button.file-btn`, diag)
	p.clickFile("login.go")
	addLineComment(t, p, 0, 3, "retry once before giving up")

	// exec sees the comment and starts an agent for that batch.
	waitFor("REVIEW 1 comment(s) to work", 1)
	waitFor("AGENT  code-review   finished", 1)
	ctx, cancel := within(p, 30*time.Second)
	defer cancel()
	if err := chromedp.Run(ctx,
		chromedp.WaitVisible(`button[name='refreshDiff']`, chromedp.ByQuery),
		chromedp.Click(`button[name='refreshDiff']`, chromedp.ByQuery),
		chromedp.WaitNotPresent(`button[name='refreshDiff']`, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("refresh to see the agent's change: %v%s", err, diag())
	}
	p.clickFile("done.txt")
	e.approveOnHeader(p, "Commit", diag)

	// The agent commits. Nothing is pushed until the reviewer approves the
	// last review; then exec pushes, opens the pull request, and ends.
	waitFor("STORE ", 3)
	if tip, _ := exec.Command("git", "-C", bare, "branch", "--list", "exec/"+e.id).Output(); len(strings.TrimSpace(string(tip))) != 0 {
		t.Fatalf("the branch was pushed before the last review:\n%s", output())
	}
	p, diag = e.review(output()[strings.LastIndex(output(), "READY "):], "push-review.log")
	e.open(p, `.md-view`, diag)
	answerQuiz(t, p, diag) // the agent wrote it when the review opened
	e.end(p, "approveAndEnd", execrun.ReviewApproved, diag)
	select {
	case err := <-exited:
		if err != nil {
			t.Fatalf("exec failed: %v\n%s", err, output())
		}
	case <-time.After(60 * time.Second):
		t.Fatalf("exec did not finish:\n%s", output())
	}
	got := output()
	if !strings.Contains(got, "DONE   https://github.com/acme/app/pull/431") || strings.Contains(got, "DO     ") || strings.Contains(got, "exec next") {
		t.Errorf("the run's output:\n%s", got)
	}
	pushed, err := exec.Command("git", "-C", bare, "show", "exec/"+e.id+":login.go").Output()
	if err != nil || !strings.Contains(string(pushed), "retry()") {
		t.Errorf("the pushed branch does not hold the approved work: %q, %v", pushed, err)
	}
	agent, _ := os.ReadFile(calls)
	for want, n := range map[string]int{"--permission-mode plan": 1, "/goal #": 1, "Work this one batch": 1, "write the pull request's text": 1} {
		if c := strings.Count(string(agent), want); c != n {
			t.Errorf("the agent was started %d time(s) for %q, want %d", c, want, n)
		}
	}
	if strings.Contains(string(agent), "bypassPermissions") || strings.Contains(string(agent), "dangerously") {
		t.Errorf("the agent was started with permissions bypassed")
	}
}

// answerGoalQuestion answers the question on the goal: option checks (from 1)
// for the commands, then No stack for the dev stack, the step that follows,
// then submits both.
// The test repository has no stack to offer, so No stack is the second option.
func answerGoalQuestion(t *testing.T, p *runningPrereview, checks int, diag func() string) {
	t.Helper()
	opt := func(n int) string {
		return fmt.Sprintf(checksCard+` .question-option-form:nth-of-type(%d) button[name='pickQuestionOption']`, n)
	}
	tapIn(t, p, opt(checks), "answer the commands", diag)
	ctx, cancel := within(p, 30*time.Second)
	defer cancel()
	if err := chromedp.Run(ctx, chromedp.WaitVisible(checksCard+` .question-step.is-current`, chromedp.ByQuery),
		chromedp.Poll(`document.querySelector('`+checksCard+`').innerText.includes('No stack')`, nil, chromedp.WithPollingTimeout(20*time.Second))); err != nil {
		t.Fatalf("the dev stack step did not follow: %v%s", err, diag())
	}
	tapIn(t, p, opt(2), "pick No stack", diag)
	// Two questions in one card are sent together.
	submit := checksCard + ` button[name='sendQuestionAnswers']:not([disabled])`
	ctx1, cancel1 := within(p, 30*time.Second)
	defer cancel1()
	if err := chromedp.Run(ctx1, chromedp.WaitVisible(submit, chromedp.ByQuery)); err != nil {
		t.Fatalf("Submit did not become ready: %v%s", err, diag())
	}
	tapIn(t, p, submit, "submit both answers", diag)
	ctx2, cancel2 := within(p, 30*time.Second)
	defer cancel2()
	if err := chromedp.Run(ctx2, chromedp.WaitVisible(checksCard+`.is-sent`, chromedp.ByQuery)); err != nil {
		t.Fatalf("the answer was not sent: %v%s", err, diag())
	}
}

// lastQuiz is the quiz the test, as the agent, writes on a last review.
const lastQuiz = `{"id":"last","file":"push.md","questions":[{"id":"why","kind":"line","probe":"rationale","prompt":"Why does the login retry only once?","options":["A second failure means the token is bad","Retries are slow"],"answer":0,"why":"One retry covers a refresh race; a second failure is real.","from_line":1,"to_line":1,"side":"new"}]}`

// sendsByPR keeps, in the test's library, the reviewer's answer that changes
// to remote are sent as a pull request. A local remote is on no host, so
// with no answer kept a run pushes its branch.
func (e *execRun) sendsByPR(remote string) {
	e.t.Helper()
	keepRepo(e.t, e.repo, remote, "send", "github")
}

// submitQuiz submits lastQuiz to the review at store, as the agent does with
// handcar quiz.
func (e *execRun) submitQuiz(store string) {
	e.t.Helper()
	file := filepath.Join(e.t.TempDir(), "quiz.json")
	if err := os.WriteFile(file, []byte(lastQuiz), 0o600); err != nil {
		e.t.Fatal(err)
	}
	cmd := exec.Command(e.binary, "quiz", "--out", store, "--file", file)
	cmd.Env = e.env
	if out, err := cmd.CombinedOutput(); err != nil {
		e.t.Fatalf("handcar quiz: %v\n%s", err, out)
	}
}

// answerQuiz is the reviewer answering the last review's quiz on the page.
func answerQuiz(t *testing.T, p *runningPrereview, diag func() string) {
	t.Helper()
	answer := `.quiz-card .quiz-options li:nth-child(1) button[name='answerQuestion']`
	ctx, cancel := within(p, 30*time.Second)
	defer cancel()
	if err := chromedp.Run(ctx, chromedp.WaitVisible(answer, chromedp.ByQuery)); err != nil {
		t.Fatalf("the quiz is not on the last review: %v%s", err, diag())
	}
	tapIn(t, p, answer, "answer the quiz", diag)
	if err := chromedp.Run(ctx, chromedp.WaitVisible(`.quiz-card.is-answered`, chromedp.ByQuery)); err != nil {
		t.Fatalf("the answer was not taken: %v%s", err, diag())
	}
}

// TestE2E_ExecLongQuestion: the agent's notes are too long for a card. The
// code review's card keeps a short line and links to the run's page, which
// shows the notes in full and links back to the review.
func TestE2E_ExecLongQuestion(t *testing.T) {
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
	mustWrite(t, r.Worktree, "login.go", "package login\n\nfunc Login() {}\n")
	long := "Left: make test fails in its ./e2e package when E2E_BASE_URL is unset. " + strings.Repeat("Those tests then load the staging site, which does not serve this branch. ", 4)
	mustWrite(t, filepath.Join(e.runs, e.id), "decisions.md", "- Kept Login small. login.go:3\n- "+long+"\n")
	if out = e.exec("next", e.id); !strings.Contains(out, "DO     code-review") {
		t.Fatalf("code review not opened:\n%s", out)
	}
	p, diag = e.review(out, "code-review.log")
	if err := chromedp.Run(p.ctx, chromedp.EmulateViewport(390, 844)); err != nil {
		t.Fatal(err)
	}
	const link = `a.question-doc`
	e.open(p, `#files-drawer button.file-btn`, diag)
	p.clickFile("login.go")
	e.open(p, link, diag)
	prompt := evalStr(t, p, `document.querySelector('a.question-doc').closest('.question-prompt').innerText`)
	if !strings.HasPrefix(prompt, "More for you to judge. Fine as is?") || strings.Contains(prompt, "staging site") {
		t.Errorf("the card's prompt = %q%s", prompt, diag())
	}
	// The card fits a phone's screen without the notes.
	if h := evalInt(t, p, `Math.round(document.querySelector('a.question-doc').closest('[id^="qs-"]').getBoundingClientRect().height)`); h > 500 {
		t.Errorf("the card is %dpx tall on a phone%s", h, diag())
	}
	var body string
	if err := chromedp.Run(p.ctx, chromedp.Click(link, chromedp.ByQuery),
		chromedp.WaitVisible(`article.md-rendered`, chromedp.ByQuery),
		chromedp.Text(`main.rp`, &body, chromedp.ByQuery)); err != nil {
		t.Fatalf("open the notes: %v%s", err, diag())
	}
	if !strings.Contains(body, "questions.md") || !strings.Contains(body, "does not serve this branch") || !strings.Contains(body, "Back to the review") {
		t.Errorf("the run's page = %q%s", body, diag())
	}
	// The page lists the card's answers under the question, and its last
	// control goes back to the card to pick one.
	if !strings.Contains(body, "Answers") || !strings.Contains(body, "Fine as is") || !strings.Contains(body, "Change it") {
		t.Errorf("the run's page does not list the answers: %q%s", body, diag())
	}
	if last := evalStr(t, p, `[...document.querySelectorAll('main.rp a')].pop().textContent`); last != "Answer in the review" {
		t.Errorf("the page ends with %q, want the way back to the card%s", last, diag())
	}
	if err := chromedp.Run(p.ctx, chromedp.Click(`//a[normalize-space()="Answer in the review"]`, chromedp.BySearch),
		chromedp.WaitVisible(link, chromedp.ByQuery)); err != nil {
		t.Errorf("back to the review: %v%s", err, diag())
	}
}
