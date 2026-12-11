//go:build browser

// End-to-end for a base merge in `prereview exec` (#310, milestone 4, Phase
// 7): the base branch moves on and clashes with the watched pull request. The run merges
// main in with no commit, the agent resolves the conflict, the code review
// lists only the resolved file, and the one merge commit is pushed.
// Run with: go test -tags=browser -run TestE2E_ExecBaseMerge ./e2e/...

package e2e

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/chromedp/chromedp"

	"github.com/livetemplate/prereview/internal/execrun"
	"github.com/livetemplate/prereview/internal/execrun/execruntest"
)

func TestE2E_ExecBaseMerge(t *testing.T) {
	w := toWatchedRun(t)
	e, bare, diag := w.e, w.bare, w.diag
	r := e.listed() // with the first push recorded

	// The base branch takes its own login.go on the remote. Only git sees the
	// conflict: the fake gh knows nothing of it.
	if r.BaseBranch == "" {
		t.Fatal("the run did not record the branch it was cut from")
	}
	runCmd(t, e.repo, "git", "checkout", "-q", "-B", "base-moves", r.Base)
	mustWrite(t, e.repo, "login.go", "package login\n\nconst Main = 1\n")
	runCmd(t, e.repo, "git", "add", "login.go")
	runCmd(t, e.repo, "git", "commit", "-q", "-m", "The base's login")
	runCmd(t, e.repo, "git", "push", "-q", "-f", "origin", "HEAD:refs/heads/"+r.BaseBranch)
	tip := execruntest.Git(t, e.repo, "rev-parse", "HEAD")

	out := e.exec("next", e.id)
	if !strings.Contains(out, "conflicts with "+r.BaseBranch+": merging") || !strings.Contains(out, "DO     fix") {
		t.Fatalf("no base merge:\n%s", out)
	}
	execruntest.Git(t, r.Worktree, "rev-parse", "--verify", "MERGE_HEAD") // a merge is in progress

	// The agent resolves it; the code review lists only the resolved file.
	mustWrite(t, r.Worktree, "login.go", "package login\n\nconst Main = 1\n")
	out = e.exec("next", e.id)
	p, diag := e.review(out, "merge-code-review.log")
	e.open(p, `#files-drawer button.file-btn`, diag)
	var files []string
	if err := chromedp.Run(p.ctx, chromedp.Evaluate(`[...document.querySelectorAll('#files-drawer button.file-btn')].map(b => b.textContent.trim())`, &files)); err != nil {
		t.Fatalf("files: %v%s", err, diag())
	}
	if len(files) != 1 || !strings.Contains(files[0], "login.go") {
		t.Errorf("the review lists %q, not only the resolved login.go%s", files, diag())
	}
	p.clickFile("login.go")
	const shipCard = `[id^="qs-exec-ship-"]`
	if err := chromedp.Run(p.ctx, chromedp.WaitVisible(shipCard, chromedp.ByQuery)); err != nil {
		t.Fatalf("no commit question: %v%s", err, diag())
	}
	tapIn(t, p, shipCard+` .question-option-form:nth-of-type(1) button[name='pickQuestionOption']`, "allow the commit", diag)
	if err := chromedp.Run(p.ctx, chromedp.WaitVisible(shipCard+`.is-sent`, chromedp.ByQuery)); err != nil {
		t.Fatalf("answer not sent: %v%s", err, diag())
	}
	e.end(p, "approveAndEnd", execrun.ReviewApproved, diag)

	// The commit task asks for the one merge commit.
	out = e.exec("next", e.id)
	if !strings.Contains(out, "merge commit") {
		t.Fatalf("the commit task does not ask for the merge commit:\n%s", out)
	}
	runCmd(t, r.Worktree, "git", "add", "-A")
	runCmd(t, r.Worktree, "git", "commit", "-q", "--no-edit")
	merge := execruntest.Git(t, r.Worktree, "rev-parse", "HEAD")
	mustWrite(t, filepath.Join(e.runs, e.id), "pr.md", "Retry the login once\n\nA failed login now retries.\n")
	out = e.exec("next", e.id)
	p, diag = e.review(out, "merge-push-review.log")
	// The quiz the reviewer answered on the first push stays in the run's
	// review, so no new one is asked for.
	e.open(p, `.md-view`, diag)
	e.end(p, "approveAndEnd", execrun.ReviewApproved, diag)
	out = e.exec("next", e.id)
	if !strings.Contains(out, "DO     watch") {
		t.Fatalf("not watching after the merge push:\n%s%s", out, diag())
	}

	// The remote holds the one merge commit, of the last push and main.
	head := execruntest.Git(t, bare, "rev-parse", "refs/heads/exec/"+e.id)
	parents := strings.Fields(execruntest.Git(t, bare, "rev-list", "--parents", "-n", "1", head))
	if head != merge || len(parents) != 3 || parents[1] != r.Pushed || parents[2] != tip {
		t.Errorf("remote head %s parents %v; want merge %s of %s and %s", head, parents, merge, r.Pushed, tip)
	}
	if got := e.listed(); got.Base != tip || got.MergeTip != "" {
		t.Errorf("after the push: base %q merge tip %q, want base %q", got.Base, got.MergeTip, tip)
	}
}
