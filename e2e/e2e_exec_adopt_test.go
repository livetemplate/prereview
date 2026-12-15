//go:build browser

package e2e

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chromedp/chromedp"
)

// TestE2E_ExecAdoptedPlan: one-off work upgraded to a run with a plan the
// reviewer already approved in a review. The goal and plan page says so, in a
// real browser, and shows that plan.
func TestE2E_ExecAdoptedPlan(t *testing.T) {
	e := newExecRun(t)
	plan := "# Plan\n\nADOPTED-PLAN retry inside the refresh call.\n"
	e.plan = plan // what the agent leaves in the run's plan: the seed, unchanged

	dir := t.TempDir()
	file := filepath.Join(dir, "PLAN-login.md")
	mustWrite(t, dir, "PLAN-login.md", plan)
	sum := sha256.Sum256([]byte(plan))
	store := filepath.Join(dir, ".handcar", "files", "PLAN-login.md-1")
	if err := os.MkdirAll(store, 0o755); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, store, "events.jsonl", `{"event":"end","seq":2,"ts":"2026-12-14T09:00:00Z","approved":true,"approved_files":{"PLAN-login.md":"`+hex.EncodeToString(sum[:])+`"}}`+"\n")

	// The agent's edits so far, uncommitted in the checkout.
	mustWrite(t, e.repo, "a.txt", "one\nby hand\n")
	out := e.start("--adopt", e.repo, "--plan", file, "sign the user out when a refresh fails")
	p, diag := e.review(out, "goal-review.log")
	e.open(p, checksCard, diag)
	var body string
	if err := chromedp.Run(p.ctx, chromedp.Text(`body`, &body, chromedp.ByQuery)); err != nil {
		t.Fatalf("read the page: %v%s", err, diag())
	}
	if !strings.Contains(body, "You approved the plan in a review on 2026-12-14") {
		t.Errorf("the page does not say the plan was approved%s", diag())
	}
	if !strings.Contains(body, "ADOPTED-PLAN") {
		t.Errorf("the page does not show the adopted plan%s", diag())
	}
	r := e.listed()
	if got, _ := os.ReadFile(filepath.Join(r.Worktree, "a.txt")); string(got) != "one\nby hand\n" {
		t.Errorf("the run's worktree lacks the edits from the checkout: %q", got)
	}
}
