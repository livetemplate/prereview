//go:build browser

// End-to-end for a `prereview exec` run across two repositories (#310): the
// plan names them, each has its own code review in the browser, one last
// review shows both, and only its approval pushes them and opens a pull
// request in each.
// Run with: go test -tags=browser -run TestE2E_ExecTwoRepos ./e2e/...

package e2e

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chromedp/chromedp"

	"github.com/livetemplate/prereview/internal/execrun"
)

func TestE2E_ExecTwoRepos(t *testing.T) {
	e := newExecRun(t)
	ws, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	tools := t.TempDir()
	remotes := map[string]string{}
	for _, name := range []string{"client", "app"} {
		repo := filepath.Join(ws, name)
		if err := os.MkdirAll(repo, 0o755); err != nil {
			t.Fatal(err)
		}
		runCmd(t, repo, "git", "init", "-q", "-b", "main")
		runCmd(t, repo, "git", "config", "user.name", "t")
		runCmd(t, repo, "git", "config", "user.email", "t@example.com")
		mustWrite(t, repo, "a.txt", name+"\n")
		runCmd(t, repo, "git", "add", "-A")
		runCmd(t, repo, "git", "commit", "-qm", "start")
		remotes[name] = filepath.Join(tools, name+".git")
		runCmd(t, tools, "git", "init", "-q", "--bare", remotes[name])
		runCmd(t, repo, "git", "remote", "add", "origin", remotes[name])
	}
	gh := "#!/bin/sh\necho \"$(basename \"$PWD\") $*\" >> \"" + filepath.Join(tools, "gh-calls") + "\"\n" +
		"case \"$1 $2\" in \"pr create\") cat >/dev/null; echo \"https://github.com/acme/$(basename \"$PWD\")/pull/1\" ;; \"pr edit\") cat >/dev/null ;; *) exit 1 ;; esac\n"
	if err := os.WriteFile(filepath.Join(tools, "gh"), []byte(gh), 0o755); err != nil {
		t.Fatal(err)
	}
	e.env = append(e.env, "PATH="+tools+string(os.PathListSeparator)+os.Getenv("PATH"))
	e.plan = "# Plan\n\nBoth change.\n\n## Repositories\n1. client\n2. app\n"
	e.goal = "## Done when\n- `test -f client/done.txt && test -f app/done.txt` exits 0.\n\n## Must stay true\n- Both still work.\n"

	out := e.start("--no-watch", "--repo", ws, "change both")
	p, diag := e.review(out, "goal-review.log")
	e.open(p, checksCard, diag)
	e.end(p, "approveAndEnd", execrun.ReviewApproved, diag)
	out = e.exec("next", e.id)
	if !strings.Contains(out, "REPO   client") || !strings.Contains(out, "REPO   app") || !strings.Contains(out, "DO     build") {
		t.Fatalf("after the approval:\n%s%s", out, diag())
	}
	root := filepath.Join(ws, "exec-"+e.id)
	for _, name := range []string{"client", "app"} {
		mustWrite(t, filepath.Join(root, name), "done.txt", "ok "+name+"\n")
	}
	out = e.exec("next", e.id)

	const shipCard = `[id^="qs-exec-ship-"]`
	for _, name := range []string{"client", "app"} {
		p, diag = e.review(out, "code-review.log")
		e.open(p, `.run-header`, diag)
		var header string
		if err := chromedp.Run(p.ctx, chromedp.Text(`.run-header`, &header, chromedp.ByQuery)); err != nil || !strings.Contains(header, name) {
			t.Fatalf("the review does not say it is %s: %q %v%s", name, header, err, diag())
		}
		p.clickFile("done.txt")
		if err := chromedp.Run(p.ctx, chromedp.WaitVisible(shipCard, chromedp.ByQuery)); err != nil {
			t.Fatalf("no commit question: %v%s", err, diag())
		}
		tapIn(t, p, shipCard+` .question-option-form:nth-of-type(1) button[name='pickQuestionOption']`, "allow the commit", diag)
		if err := chromedp.Run(p.ctx, chromedp.WaitVisible(shipCard+`.is-sent`, chromedp.ByQuery)); err != nil {
			t.Fatalf("not sent: %v%s", err, diag())
		}
		e.end(p, "approveAndEnd", execrun.ReviewApproved, diag)
		out = e.exec("next", e.id)
	}
	if !strings.Contains(out, "DO     commit") {
		t.Fatalf("no commit task:\n%s", out)
	}
	for _, name := range []string{"client", "app"} {
		runCmd(t, filepath.Join(root, name), "git", "add", "-A")
		runCmd(t, filepath.Join(root, name), "git", "commit", "-q", "-m", "Add done to "+name)
		mustWrite(t, filepath.Join(e.runs, e.id), "pr-"+name+".md", "Change "+name+"\n\nWhy "+name+".\n")
	}
	out = e.exec("next", e.id)
	notPushed := func(when string) {
		t.Helper()
		for name, bare := range remotes {
			if tip, _ := exec.Command("git", "-C", bare, "branch", "--list", "exec/"+e.id).Output(); len(strings.TrimSpace(string(tip))) != 0 {
				t.Fatalf("%s: %s is on the remote", when, name)
			}
		}
	}
	notPushed("before the last review")
	p, diag = e.review(out, "push-review.log")
	e.open(p, `.md-view`, diag)
	var page string
	if err := chromedp.Run(p.ctx, chromedp.Text(`body`, &page, chromedp.ByQuery)); err != nil {
		t.Fatalf("read: %v%s", err, diag())
	}
	for _, want := range []string{"Repository: client", "Repository: app", "Why client.", "Why app.", "ok client", "ok app"} {
		if !strings.Contains(page, want) {
			t.Errorf("the last review does not show %q%s", want, diag())
		}
	}
	e.submitQuiz(p.store)
	answerQuiz(t, p, diag)
	e.end(p, "approveAndEnd", execrun.ReviewApproved, diag)
	out = e.exec("next", e.id)
	if !strings.Contains(out, "DONE   https://github.com/acme/client/pull/1 https://github.com/acme/app/pull/1") {
		t.Fatalf("no pull requests:\n%s%s", out, diag())
	}
	for name, bare := range remotes {
		if got, err := exec.Command("git", "-C", bare, "show", "exec/"+e.id+":done.txt").Output(); err != nil || string(got) != "ok "+name+"\n" {
			t.Errorf("%s pushed %q, %v", name, got, err)
		}
	}
	// The reviewer's checkouts are as they were.
	for _, name := range []string{"client", "app"} {
		if _, err := os.Stat(filepath.Join(ws, name, "done.txt")); err == nil {
			t.Errorf("%s's checkout was changed", name)
		}
	}
}
