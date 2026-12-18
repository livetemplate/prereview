//go:build browser

// End-to-end for git hosts in `handcar exec` (#310, milestone 5): the
// plan's proposal is asked on the plan page and kept; a run with no host is
// watched with git until its change lands; a kept adapter program carries a
// run through the merge.
// Run with: go test -tags=browser -run 'TestE2E_ExecHost|TestE2E_ExecNoHost' ./e2e/...

package e2e

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chromedp/chromedp"

	"github.com/livetemplate/handcar/internal/execrun"
	"github.com/livetemplate/handcar/internal/execrun/execruntest"
)

const hostCard = `[id^="qs-exec-page-host-"]`

// keptRepos is the library's exec-repos.json for repo, by remote.
func keptRepos(t *testing.T, repo string) map[string]map[string]string {
	t.Helper()
	kept := map[string]map[string]string{}
	if data, err := os.ReadFile(filepath.Join(libraryDirFor(repo), "exec-repos.json")); err == nil {
		if err := json.Unmarshal(data, &kept); err != nil {
			t.Fatal(err)
		}
	}
	return kept
}

// keepRepo keeps value under key for remote in repo's exec-repos.json, as the
// reviewer's earlier answer would.
func keepRepo(t *testing.T, repo, remote, key, value string) {
	t.Helper()
	kept := keptRepos(t, repo)
	if kept[remote] == nil {
		kept[remote] = map[string]string{}
	}
	kept[remote][key] = value
	data, err := json.Marshal(kept)
	if err != nil {
		t.Fatal(err)
	}
	mustWrite(t, libraryDirFor(repo), "exec-repos.json", string(data))
}

func sha(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

// The plan proposes a program around the team's CLI. The plan page shows it
// with its hash; one tap keeps it, by that hash, for the repository.
func TestE2E_ExecHostFound(t *testing.T) {
	e := newExecRun(t)
	tools := t.TempDir()
	bare := filepath.Join(tools, "origin.git")
	runCmd(t, tools, "git", "init", "-q", "--bare", bare)
	runCmd(t, e.repo, "git", "remote", "add", "origin", bare)
	program := "#!/bin/sh\necho '{}'\n"
	e.plan = "# Plan\n\n1. Retry inside the refresh call.\n\n## Git host\n\nKind: program\nThe acme CLI is installed and logged in.\n\n```sh\n" + program + "```\n"

	out := e.start("--repo", e.repo, "retry the login once")
	p, diag := e.review(out, "goal-review.log")
	e.open(p, hostCard, diag)
	var card string
	if err := chromedp.Run(p.ctx, chromedp.Text(hostCard, &card, chromedp.ByQuery)); err != nil {
		t.Fatalf("read the host question: %v%s", err, diag())
	}
	if !strings.Contains(card, sha(program)[:12]) || !strings.Contains(card, "acme CLI") || !strings.Contains(card, "No host: git only") {
		t.Errorf("the host question = %q%s", card, diag())
	}
	tapIn(t, p, hostCard+` .question-option-form:nth-of-type(1) button[name='pickQuestionOption']`, "keep the plan's program", diag)
	if err := chromedp.Run(p.ctx, chromedp.WaitVisible(hostCard+`.is-sent`, chromedp.ByQuery)); err != nil {
		t.Fatalf("answer not sent: %v%s", err, diag())
	}
	answerGoalQuestion(t, p, 2, diag)
	e.end(p, "approveAndEnd", execrun.ReviewApproved, diag)
	e.exec("next", e.id)

	if host := keptRepos(t, e.repo)[bare]["host"]; host != "program:"+sha(program) {
		t.Fatalf("kept host %q", host)
	}
	if text, _ := os.ReadFile(filepath.Join(libraryDirFor(e.repo), "exec-hosts", sha(program))); string(text) != program {
		t.Errorf("the kept program = %q", text)
	}
}

// With no host, the branch is pushed and watched with git; the run page says
// it waits for someone to merge; once the base holds the change, the run
// cleans up and ends.
func TestE2E_ExecNoHost(t *testing.T) {
	w := toSentRun(t, func(*execRun, string, string) {})
	e, bare, p, diag := w.e, w.bare, w.p, w.diag
	r := e.listed()
	if !strings.Contains(w.out, "WATCH  no host") || r.PR != "" || r.SendWay != "push" {
		t.Fatalf("not sent with no host: way %q pr %q\n%s", r.SendWay, r.PR, w.out)
	}
	if err := chromedp.Run(p.ctx, chromedp.Navigate(p.url), chromedp.WaitVisible(`main.rp ol`, chromedp.ByQuery)); err != nil {
		t.Fatalf("run page: %v%s", err, diag())
	}
	var body string
	if err := chromedp.Run(p.ctx, chromedp.Text(`body`, &body, chromedp.ByQuery)); err != nil || !strings.Contains(body, "No host: the branch is pushed") {
		t.Errorf("the run page does not say the run waits for a merge: %v\n%s", err, body)
	}

	// Someone squashes the change onto the base branch, their own way.
	clone := filepath.Join(t.TempDir(), "c")
	execruntest.Git(t, t.TempDir(), "clone", "-q", bare, clone)
	execruntest.Git(t, clone, "config", "user.name", "t")
	execruntest.Git(t, clone, "config", "user.email", "t@example.com")
	execruntest.Git(t, clone, "checkout", "-q", "-B", r.BaseBranch, r.Base)
	execruntest.Git(t, clone, "merge", "-q", "--squash", "origin/"+r.Branch)
	execruntest.Git(t, clone, "commit", "-q", "-m", "Retry the login once (#7)")
	execruntest.Git(t, clone, "push", "-q", "-f", "origin", r.BaseBranch)

	out := e.exec("next", e.id)
	if !strings.Contains(out, "is on "+r.BaseBranch) || !strings.Contains(out, "CLEAN") {
		t.Fatalf("after the squash:\n%s", out)
	}
	if got := e.listed(); got.Stage != execrun.StageDone || !got.Merged {
		t.Errorf("run = stage %q merged %v", got.Stage, got.Merged)
	}
	if execruntest.Git(t, bare, "branch", "--list", r.Branch) != "" {
		t.Error("the run's branch stays on the remote")
	}
}

// A kept adapter program opens the pull request, reads it and merges it, as
// the reviewer approves on the merge page.
func TestE2E_ExecHostCommand(t *testing.T) {
	state := t.TempDir()
	var program string
	w := toSentRun(t, func(e *execRun, _, bare string) {
		program = `#!/bin/sh
d='` + state + `'
in=$(cat)
printf '%s %s\n' "$1" "$in" >> "$d/calls"
case "$1" in
open) echo '{"url": "https://git.example.com/acme/app/changes/7"}' ;;
read)
	st=open; [ -f "$d/merged" ] && st=merged
	head=$(git -C '` + bare + `' for-each-ref --format='%(objectname)' refs/heads/exec | head -1)
	printf '{"state": "%s", "head": "%s", "items": [], "failing": [], "pending": false}\n' "$st" "$head" ;;
comment) echo '{"key": "k1"}' ;;
edit) echo '{}' ;;
merge) touch "$d/merged"; echo '{}' ;;
rerun) echo '{"unsupported": true}' ;;
*) exit 2 ;;
esac
`
		lib := libraryDirFor(e.repo)
		if err := os.MkdirAll(filepath.Join(lib, "exec-hosts"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(lib, "exec-hosts", sha(program)), []byte(program), 0o700); err != nil {
			t.Fatal(err)
		}
		keepRepo(t, e.repo, bare, "host", "program:"+sha(program))
	})
	e := w.e
	if !strings.Contains(w.out, "https://git.example.com/acme/app/changes/7") {
		t.Fatalf("not opened through the program:\n%s", w.out)
	}

	out := e.exec("next", e.id)
	if !strings.Contains(out, "DO     merge") {
		t.Fatalf("no merge review:\n%s", out)
	}
	p, diag := e.review(out, "merge.log")
	e.open(p, `header.bar .tb-run-step`, diag)
	e.end(p, "approveAndEnd", execrun.ReviewApproved, diag)
	out = e.exec("next", e.id)
	if !strings.Contains(out, "MERGE  https://git.example.com/acme/app/changes/7") || !strings.Contains(out, "removed the worktree and the branch") {
		t.Fatalf("after the merge approval:\n%s%s", out, diag())
	}
	calls, _ := os.ReadFile(filepath.Join(state, "calls"))
	r := e.listed()
	if !strings.Contains(string(calls), `merge {"head":"`+r.Pushed+`"`) || !strings.Contains(string(calls), `open {"body":`) {
		t.Errorf("the program's requests:\n%s", calls)
	}
	if r.Stage != execrun.StageDone || r.PRHost != "program:"+sha(program) {
		t.Errorf("run = stage %q host %q", r.Stage, r.PRHost)
	}
}
