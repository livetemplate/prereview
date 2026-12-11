//go:build browser

// End-to-end for a `prereview exec` run across two repositories (#310): the
// plan names them, one code review in the browser shows both, one last
// review shows both, and only its approval pushes them and opens a pull
// request in each. Then the watch puts each merge to the reviewer in merge
// order; the first one's review offers its release, which runs only once they
// approve it. A fake gh plays GitHub.
// Run with: go test -tags=browser -run TestE2E_ExecTwoRepos ./e2e/...

package e2e

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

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
		runCmd(t, tools, "git", "init", "-q", "--bare", "-b", "main", remotes[name])
		runCmd(t, repo, "git", "remote", "add", "origin", remotes[name])
		runCmd(t, repo, "git", "push", "-q", "origin", "main")
	}
	// A merge squashes the pull request's branch onto the remote's main, as
	// GitHub does.
	calls := filepath.Join(tools, "gh-calls")
	gh := `#!/bin/sh
d='` + tools + `'
echo "$(basename "$PWD") $*" >> "$d/gh-calls"
name=$(echo "$3" | cut -d/ -f5)
case "$1 $2" in
"pr create") cat >/dev/null; echo "https://github.com/acme/$(basename "$PWD")/pull/1" ;;
"pr edit") cat >/dev/null ;;
"pr view")
	state=OPEN; [ -f "$d/merged-$name" ] && state=MERGED
	head=$(git -C "$d/$name.git" for-each-ref --format='%(objectname)' refs/heads/exec | head -1)
	printf '{"state":"%s","headRefOid":"%s","statusCheckRollup":[]}\n' "$state" "$head" ;;
"api --paginate") echo '[[]]' ;;
"pr merge")
	tmp=$(mktemp -d)
	git clone -q "$d/$name.git" "$tmp/c" && cd "$tmp/c" || exit 1
	branch=$(git for-each-ref --format='%(refname:short)' refs/remotes/origin/exec | head -1)
	git merge -q --squash "$branch" && git -c user.name=t -c user.email=t@example.com commit -qm "squashed" && git push -q origin HEAD:main || exit 1
	touch "$d/merged-$name" ;;
"run list") ;;
*) exit 1 ;;
esac
`
	if err := os.WriteFile(filepath.Join(tools, "gh"), []byte(gh), 0o755); err != nil {
		t.Fatal(err)
	}
	e.env = append(e.env, "PATH="+tools+string(os.PathListSeparator)+os.Getenv("PATH"), "PREREVIEW_EXEC_POLL=200ms")
	// client is released by a command the reviewer gave on an earlier run,
	// kept for the repository. It records where it ran.
	released := filepath.Join(tools, "released-client")
	release := "pwd > " + released
	lib := libraryDirFor(e.repo)
	if err := os.MkdirAll(lib, 0o755); err != nil {
		t.Fatal(err)
	}
	kept, _ := json.Marshal(map[string]map[string]string{remotes["client"]: {"release": release}})
	mustWrite(t, lib, "exec-repos.json", string(kept))
	e.sendsByPR(remotes["client"])
	e.sendsByPR(remotes["app"])
	e.plan = "# Plan\n\nBoth change.\n\n## Repositories\n1. client\n2. app\n"
	e.goal = "## Done when\n- `test -f client/done.txt && test -f app/done.txt` exits 0.\n\n## Must stay true\n- Both still work.\n"

	out := e.start("--repo", ws, "change both")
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

	// One code review shows both repositories, each under its name.
	p, diag = e.review(out, "code-review.log")
	e.open(p, `#files-drawer button.file-btn`, diag)
	for _, name := range []string{"client", "app"} {
		p.clickFile(name + "/done.txt")
		addLineComment(t, p, 0, 1, "say more in "+name)
	}
	// The review shows a copy: Edit is off, and says where the files are.
	waitJSDiag(t, p, `(() => { const f = document.querySelector('form.file-head-edit'); return !!f && f.querySelector('button[name=toggleEditing]').disabled && f.title.includes('this review shows a copy') && f.title.includes('`+root+`'); })()`, "Edit is off on the copy", diag)
	// Each comment names its file under the run's folder: the agent edits the
	// worktree there, never the review's copy.
	agent := func(args ...string) string {
		t.Helper()
		cmd := exec.Command(e.binary, args...)
		cmd.Env = e.env
		b, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("prereview %v: %v\n%s%s", args, err, b, diag())
		}
		return string(b)
	}
	var comments []struct {
		ID   string `json:"id"`
		File string `json:"file"`
	}
	for deadline := time.Now().Add(10 * time.Second); len(comments) < 2; time.Sleep(150 * time.Millisecond) {
		if err := json.Unmarshal([]byte(agent("comments", "--out", p.store, "--json")), &comments); err != nil {
			t.Fatalf("comments: %v", err)
		}
		if time.Now().After(deadline) {
			t.Fatalf("the comments never reached the agent%s", diag())
		}
	}
	agent("status", "--out", p.store, "working", "Saying more")
	for _, c := range comments {
		name := strings.TrimSuffix(c.File, "/done.txt")
		if got, err := os.ReadFile(filepath.Join(root, c.File)); err != nil || string(got) != "ok "+name+"\n" {
			t.Fatalf("%s does not lead to %s's worktree: %q %v", c.File, name, got, err)
		}
		mustWrite(t, filepath.Join(root, name), "done.txt", "ok "+name+", and more\n")
		agent("done", "--out", p.store, c.ID)
	}
	agent("status", "--out", p.store, "done", "Said more in both")

	// The copy follows the worktrees: the reviewer refreshes and sees the edit.
	ctx, cancel := within(p, 30*time.Second)
	defer cancel()
	if err := chromedp.Run(ctx,
		chromedp.WaitVisible(`button[name='refreshDiff']`, chromedp.ByQuery),
		chromedp.Click(`button[name='refreshDiff']`, chromedp.ByQuery),
		chromedp.WaitNotPresent(`button[name='refreshDiff']`, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("refresh to see the agent's edits: %v%s", err, diag())
	}
	p.clickFile("client/done.txt")
	if err := chromedp.Run(ctx, chromedp.WaitVisible(`//*[contains(@class,"content")][contains(., "ok client, and more")]`, chromedp.BySearch)); err != nil {
		t.Fatalf("the edit is not on the review: %v%s", err, diag())
	}

	// The commit question asks once for each repository.
	const shipCard = `[id^="qs-exec-ship-"]`
	p.clickFile("app/done.txt")
	if err := chromedp.Run(ctx, chromedp.WaitVisible(shipCard, chromedp.ByQuery)); err != nil {
		t.Fatalf("no commit question: %v%s", err, diag())
	}
	if n := evalInt(t, p, `document.querySelectorAll('`+shipCard+` .question-steps [role=tab]').length`); n != 2 {
		t.Fatalf("the commit question has %d steps, want one per repository%s", n, diag())
	}
	for _, name := range []string{"client", "app"} {
		waitJSDiag(t, p, `document.querySelector('`+shipCard+` .question-prompt').innerText.includes('changes to `+name+`')`, "the step for "+name, diag)
		tapIn(t, p, shipCard+` .question-option-form:nth-of-type(1) button[name='pickQuestionOption']`, "allow the commit to "+name, diag)
	}
	tapIn(t, p, shipCard+` button[name='sendQuestionAnswers']:not([disabled])`, "send the answers", diag)
	if err := chromedp.Run(ctx, chromedp.WaitVisible(shipCard+`.is-sent`, chromedp.ByQuery)); err != nil {
		t.Fatalf("not sent: %v%s", err, diag())
	}
	e.end(p, "approveAndEnd", execrun.ReviewApproved, diag)
	out = e.exec("next", e.id)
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
	for _, want := range []string{"Repository: client", "Repository: app", "Why client.", "Why app.", "ok client, and more", "ok app, and more"} {
		if !strings.Contains(page, want) {
			t.Errorf("the last review does not show %q%s", want, diag())
		}
	}
	e.submitQuiz(p.store)
	answerQuiz(t, p, diag)
	e.end(p, "approveAndEnd", execrun.ReviewApproved, diag)
	out = e.exec("next", e.id)
	if !strings.Contains(out, "https://github.com/acme/client/pull/1") || !strings.Contains(out, "https://github.com/acme/app/pull/1") || !strings.Contains(out, "DO     watch") {
		t.Fatalf("no pull requests:\n%s%s", out, diag())
	}
	for name, bare := range remotes {
		if got, err := exec.Command("git", "-C", bare, "show", "exec/"+e.id+":done.txt").Output(); err != nil || string(got) != "ok "+name+", and more\n" {
			t.Errorf("%s pushed %q, %v", name, got, err)
		}
	}
	// The reviewer's checkouts are as they were.
	for _, name := range []string{"client", "app"} {
		if _, err := os.Stat(filepath.Join(ws, name, "done.txt")); err == nil {
			t.Errorf("%s's checkout was changed", name)
		}
	}

	// Quiet: client's merge is put to the reviewer first, with its release.
	out = e.exec("next", e.id)
	if !strings.Contains(out, "DO     merge") {
		t.Fatalf("no merge review:\n%s", out)
	}
	p, diag = e.review(out, "merge.log")
	e.open(p, `.run-header`, diag)
	const releaseCard = `[id^="qs-exec-page-release-now-"]`
	if err := chromedp.Run(p.ctx, chromedp.WaitVisible(releaseCard, chromedp.ByQuery)); err != nil {
		t.Fatalf("no release question on the merge review: %v%s", err, diag())
	}
	var card string
	if err := chromedp.Run(p.ctx, chromedp.Text(releaseCard, &card, chromedp.ByQuery)); err != nil || !strings.Contains(card, release) || !strings.Contains(card, "fresh clone of "+remotes["client"]) {
		t.Errorf("the release question does not show the command and where it runs: %q %v%s", card, err, diag())
	}
	if _, err := os.Stat(released); err == nil {
		t.Fatal("released before the approval")
	}
	if c, _ := os.ReadFile(calls); strings.Contains(string(c), "pr merge") {
		t.Fatal("merged before the approval")
	}
	tapIn(t, p, releaseCard+` .question-option-form:nth-of-type(1) button[name='pickQuestionOption']`, "release it", diag)
	if err := chromedp.Run(p.ctx, chromedp.WaitVisible(releaseCard+`.is-sent`, chromedp.ByQuery)); err != nil {
		t.Fatalf("not sent: %v%s", err, diag())
	}
	e.end(p, "approveAndEnd", execrun.ReviewApproved, diag)
	out = e.exec("next", e.id)
	// Released in a fresh clone of the remote, after the merge, and the other
	// pull request's failed checks were rerun.
	if where, err := os.ReadFile(released); err != nil || !strings.HasSuffix(strings.TrimSpace(string(where)), "release-client-clone") {
		t.Fatalf("the release did not run in a fresh clone: %q %v\n%s", where, err, out)
	}
	if c, _ := os.ReadFile(calls); !strings.Contains(string(c), "pr merge https://github.com/acme/client/pull/1") || !strings.Contains(string(c), "run list --commit") {
		t.Errorf("gh calls:\n%s", c)
	}
	if !strings.Contains(out, "DO     merge") {
		out += e.exec("next", e.id)
	}
	if !strings.Contains(out, "DO     merge") {
		t.Fatalf("no merge review for app:\n%s", out)
	}

	// app's merge has no release to offer: nothing is merged after it.
	p, diag = e.review(out, "merge.log")
	e.open(p, `.run-header`, diag)
	if n := evalInt(t, p, `document.querySelectorAll('`+releaseCard+`').length`); n != 0 {
		t.Errorf("app's merge review offers a release%s", diag())
	}
	e.end(p, "approveAndEnd", execrun.ReviewApproved, diag)
	e.exec("next", e.id)
	if got := e.listed(); got.Stage != execrun.StageDone {
		t.Errorf("run = %+v", got)
	}
	if c, _ := os.ReadFile(calls); !strings.Contains(string(c), "pr merge https://github.com/acme/app/pull/1") {
		t.Errorf("app was not merged:\n%s", c)
	}
}
