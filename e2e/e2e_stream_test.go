//go:build browser

// End-to-end test for `handcar --agent`: the real binary emits a
// continuous JSON event stream (stdout + .handcar/events.jsonl) across
// multiple handoff rounds, with monotonic seq, a resolve-pruned snapshot, and
// a terminating end that shuts the server down.
// Run with: go test -tags=browser -run TestE2E_Stream ./...
package e2e

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	cdpruntime "github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"

	"github.com/livetemplate/handcar/internal/review"
)

// startPrereviewStream launches the binary with --agent and captures
// ALL stdout (not just READY) into a bytesBuf so the test can read the JSON
// event lines as they arrive. Returns once READY prints.
func startPrereviewStream(t *testing.T, binary, repo string) (url string, cmd *exec.Cmd, stderr, stdoutBuf *bytesBuf) {
	t.Helper()
	cmd = exec.Command(binary,
		"--base", "HEAD", "--port", "0", "--host", "127.0.0.1", "--no-update",
		"--agent", repo)
	cmd.Env = prefsIsolatedEnv(repo)
	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("stdout pipe: %v", err)
	}
	stderr = newBytesBuf()
	stdoutBuf = newBytesBuf()
	cmd.Stderr = stderr
	if err := cmd.Start(); err != nil {
		t.Fatalf("start binary: %v", err)
	}
	urlCh := make(chan string, 1)
	go func() {
		sc := bufio.NewScanner(stdoutPipe)
		for sc.Scan() {
			line := sc.Text()
			t.Logf("handcar stdout: %s", line)
			_, _ = stdoutBuf.Write([]byte(line + "\n")) // capture everything (preamble + JSON events)
			if strings.HasPrefix(line, "READY ") {
				select {
				case urlCh <- strings.TrimPrefix(line, "READY "):
				default:
				}
			}
		}
	}()
	select {
	case url := <-urlCh:
		return url, cmd, stderr, stdoutBuf
	case <-time.After(10 * time.Second):
		_ = cmd.Process.Kill()
		t.Fatalf("handcar never printed READY\nstderr: %s", stderr.String())
	}
	return "", nil, nil, nil
}

// bootChromeStream boots `--agent` against the fixture repo, wires a
// headless chrome, and returns the running session, the stdout capture buffer,
// and a channel that delivers the process's exit (single-owner Wait, so the
// test can detect End-session shutdown without racing t.Cleanup).
func bootChromeStream(t *testing.T) (*runningPrereview, *bytesBuf, <-chan error) {
	return bootChromeStreamRepo(t, setupFixtureRepo(t))
}

// bootChromeStreamRepo is bootChromeStream against a caller-supplied repo (e.g.
// setupSuggestionRepo for the suggestion round-trip). Sets runningPrereview.binary
// so the test can invoke `handcar suggest`.
func bootChromeStreamRepo(t *testing.T, repo string) (*runningPrereview, *bytesBuf, <-chan error) {
	t.Helper()
	chromium := findChromium(t)
	binary := prereviewBinary(t)
	url, srv, stderr, stdoutBuf := startPrereviewStream(t, binary, repo)

	waitCh := make(chan error, 1)
	go func() { waitCh <- srv.Wait() }()

	allocOpts := append(chromedp.DefaultExecAllocatorOptions[:],
		chromedp.ExecPath(chromium),
		chromedp.Flag("headless", true),
		chromedp.Flag("disable-gpu", true),
		chromedp.Flag("no-sandbox", true),
		chromedp.WindowSize(1200, 800),
	)
	allocCtx, allocCancel := chromedp.NewExecAllocator(context.Background(), allocOpts...)
	ctx, cancel := chromedp.NewContext(allocCtx)
	ctx, tcancel := context.WithTimeout(ctx, 75*time.Second)
	t.Cleanup(func() {
		tcancel()
		cancel()
		allocCancel()
		_ = srv.Process.Kill() // the Wait goroutine reaps it
	})
	return &runningPrereview{t: t, url: url, repo: repo, binary: binary, cmd: srv, stderr: stderr, ctx: ctx, cancel: cancel}, stdoutBuf, waitCh
}

// parseStreamEvents extracts the JSON event lines from a stdout capture,
// tolerating the plaintext READY/ALT/REPO preamble (non-`{` lines).
func parseStreamEvents(s string) []review.StreamEvent {
	var evs []review.StreamEvent
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "{") {
			continue
		}
		var ev review.StreamEvent
		if err := json.Unmarshal([]byte(line), &ev); err == nil {
			evs = append(evs, ev)
		}
	}
	return evs
}

func handoffEvents(evs []review.StreamEvent) []review.StreamEvent {
	var out []review.StreamEvent
	for _, e := range evs {
		if e.Event == "snapshot" {
			out = append(out, e)
		}
	}
	return out
}

// waitStream polls the stdout capture until pred is satisfied or it times out.
func waitStream(t *testing.T, buf *bytesBuf, pred func([]review.StreamEvent) bool, what string, diag func() string) {
	t.Helper()
	waitEvents(t, "stdout", buf.String, pred, what, diag)
}

// waitEvents polls src (a JSONL event source: captured stdout, or events.jsonl)
// until pred holds over its parsed events, or fails with the source and diag.
func waitEvents(t *testing.T, name string, src func() string, pred func([]review.StreamEvent) bool, what string, diag func() string) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		if pred(parseStreamEvents(src())) {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("timeout waiting for %s\n--- %s ---\n%s%s", what, name, clipFrame(src(), 4000), diag())
}

// endSession clicks Queue ▾ → End session → confirm, as the reviewer would. End
// session lives INSIDE the Queue dropdown (#119 toolbar move) and goes through a
// confirm dialog (#58), so this fires the real endSession action.
func endSession(t *testing.T, p *runningPrereview, diag func() string) {
	t.Helper()
	endSessionWith(t, p, "endSession", diag)
}

// tapNextStep taps the next step's button. When something on the page still
// waits on the reviewer the button asks first; anyway goes on from that
// dialog, and reports whether it opened.
func tapNextStep(t *testing.T, p *runningPrereview, anyway bool, diag func() string) bool {
	t.Helper()
	// The button is held back or off while the agent's questions or work are
	// open: fail with what the header says, rather than wait for it forever.
	waitJSTrueDiag(t, p.ctx, `(() => { const b = document.querySelector(".next-step button[name='approveAndEnd']"); return !!b && !b.disabled; })()`,
		10*time.Second, "the next step's button, shown and on (header: "+headerText(p)+")", diag)
	tapIn(t, p, `.next-step button[name='approveAndEnd']`, "tap the next step", diag)
	const dialog = `#confirm-next-step[open]`
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		var state string
		if err := chromedp.Run(p.ctx, chromedp.Evaluate(`document.querySelector("`+dialog+`") ? "dialog" : (document.querySelector(".next-step") ? "" : "gone")`, &state)); err != nil {
			t.Fatalf("read the page after the next step: %v%s", err, diag())
		}
		switch state {
		case "gone":
			return false
		case "dialog":
			if anyway {
				tapIn(t, p, dialog+` button[name='approveAndEnd']`, "go on anyway", diag)
			}
			return true
		}
		time.Sleep(100 * time.Millisecond)
	}
	// The session may end and the page stay as it was; the caller checks the
	// outcome.
	return false
}

// endSessionWith is endSession with the dialog button named: endSession, or
// approveAndEnd (#278).
func endSessionWith(t *testing.T, p *runningPrereview, button string, diag func() string) {
	t.Helper()
	if button == "approveAndEnd" {
		// Approving is the next step's button, on the page; the dialog only ends.
		tapNextStep(t, p, true, diag)
		return
	}
	if err := chromedp.Run(p.ctx,
		chromedp.Click(`.queue-dropdown .queue-trigger`, chromedp.ByQuery),
		chromedp.WaitVisible(`.queue-panel button[commandfor='confirm-end-session']`, chromedp.ByQuery),
		chromedp.Click(`.queue-panel button[commandfor='confirm-end-session']`, chromedp.ByQuery),
		chromedp.WaitVisible(`#confirm-end-session[open] button[name='`+button+`']`, chromedp.ByQuery),
		chromedp.Click(`#confirm-end-session button[name='`+button+`']`, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("confirm End session with %s: %v%s", button, err, diag())
	}
}

// addLineComment selects a line on the open file and saves a comment.
func addLineComment(t *testing.T, p *runningPrereview, oldNum, newNum int, body string) {
	t.Helper()
	p.clickLine(oldNum, newNum)
	if err := chromedp.Run(p.ctx,
		chromedp.WaitVisible(`.composer textarea`, chromedp.ByQuery),
		chromedp.SendKeys(`.composer textarea`, body, chromedp.ByQuery),
		chromedp.Click(`button[name='addComment']`, chromedp.ByQuery),
		chromedp.WaitVisible(`.inline-comment`, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("add comment %q: %v\nstderr: %s", body, err, p.stderr.String())
	}
}

// TestE2E_StreamHandoff drives the real --agent binary through a browser under
// the continuous-enqueue model (#119): stream mode has NO Hand off button — every
// comment mutation auto-emits a full-snapshot snapshot event (debounced) with no
// click. Adding two comments emits snapshots with strictly increasing seq,
// resolving a comment prunes the next snapshot, the events also land in
// events.jsonl, and End session emits the terminator and shuts the server down.
func TestE2E_StreamHandoff(t *testing.T) {
	p, stdoutBuf, waitCh := bootChromeStream(t)

	var consoleLines []string
	chromedp.ListenTarget(p.ctx, func(ev any) {
		if e, ok := ev.(*cdpruntime.EventConsoleAPICalled); ok {
			consoleLines = append(consoleLines, string(e.Type))
		}
	})
	diag := func() string {
		var html string
		_ = chromedp.Run(p.ctx, chromedp.OuterHTML(`body`, &html, chromedp.ByQuery))
		return fmt.Sprintf("\n--- server ---\n%s\n--- console ---\n%s\n--- html ---\n%s",
			p.stderr.String(), strings.Join(consoleLines, "\n"), html)
	}

	p.waitReady()
	p.clickFile("edited.go")

	// Round 1: one comment → its persist auto-emits a snapshot carrying it (no
	// button click — continuous enqueue replaced the Hand off button in #119).
	addLineComment(t, p, 3, 3, "first round note")
	waitStream(t, stdoutBuf, func(evs []review.StreamEvent) bool {
		h := handoffEvents(evs)
		if len(h) < 1 {
			return false
		}
		c := h[len(h)-1].CommentList()
		return len(c) == 1 && strings.Contains(c[0].Body, "first round")
	}, "round 1 auto-emitted snapshot with the comment", diag)

	// Round 2: a second comment → the next snapshot is a FULL snapshot of BOTH.
	addLineComment(t, p, 0, 4, "second round note")
	waitStream(t, stdoutBuf, func(evs []review.StreamEvent) bool {
		h := handoffEvents(evs)
		return len(h) >= 2 && len(h[len(h)-1].CommentList()) == 2
	}, "round 2 snapshot with both comments", diag)

	// Resolve the first comment (line 3) → its persist auto-emits a pruned snapshot.
	if err := chromedp.Run(p.ctx,
		chromedp.Click(`.inline-comment button[name='toggleResolved']`, chromedp.ByQuery),
		chromedp.Sleep(150*time.Millisecond),
	); err != nil {
		t.Fatalf("resolve first comment: %v%s", err, diag())
	}
	waitStream(t, stdoutBuf, func(evs []review.StreamEvent) bool {
		h := handoffEvents(evs)
		if len(h) < 3 {
			return false
		}
		c := h[len(h)-1].CommentList()
		return len(c) == 1 && strings.Contains(c[0].Body, "second round")
	}, "snapshot after resolve prunes the resolved comment", diag)

	// seq is strictly increasing across rounds — the fix for idempotent DONE.
	h := handoffEvents(parseStreamEvents(stdoutBuf.String()))
	for i := 1; i < len(h); i++ {
		if h[i].Seq <= h[i-1].Seq {
			t.Errorf("handoff seqs not strictly increasing: %d then %d", h[i-1].Seq, h[i].Seq)
		}
	}

	// events.jsonl mirror: the real binary wired the file and the same handoff
	// events landed there (byte-parity itself is unit-tested).
	eventsPath := filepath.Join(p.repo, ".handcar", "events.jsonl")
	fileBytes, err := os.ReadFile(eventsPath)
	if err != nil {
		t.Fatalf("read events.jsonl: %v%s", err, diag())
	}
	if got := len(handoffEvents(parseStreamEvents(string(fileBytes)))); got < 3 {
		t.Errorf("events.jsonl has %d snapshot events, want >= 3", got)
	}

	endSession(t, p, diag)
	waitStream(t, stdoutBuf, func(evs []review.StreamEvent) bool {
		return len(evs) > 0 && evs[len(evs)-1].Event == "end"
	}, "end terminator", diag)
	if evs := parseStreamEvents(stdoutBuf.String()); evs[len(evs)-1].Approved {
		t.Errorf("a plain End session must not mark the end approved (#278)%s", diag())
	}

	select {
	case <-waitCh:
		// server exited — the background job completes, the second terminator.
	case <-time.After(5 * time.Second):
		t.Fatalf("server did not shut down after End session%s", diag())
	}
}

// headerText is what the toolbar says beside the next step, for a failure message.
func headerText(p *runningPrereview) string {
	var s string
	_ = chromedp.Run(p.ctx, chromedp.Evaluate(`(document.querySelector('.next-step-hold, .next-step-why') || {textContent: ''}).textContent`, &s))
	return s
}
