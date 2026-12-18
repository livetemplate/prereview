//go:build browser

// End-to-end for the pull request loop of `handcar exec` (#310, milestone
// 2): after the push, a bot's comment is fixed and pushed with no review and
// the run page says so; then the reviewer approves the merge in the browser,
// and the run's branch and worktree are removed. A fake gh plays GitHub.
// Run with: go test -tags=browser -run TestE2E_ExecWatch ./e2e/...

package e2e

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"

	"github.com/livetemplate/handcar/internal/execrun"
)

// watchedRun is an exec run through its goal, code and push reviews, whose
// pull request the run now watches. A fake gh plays GitHub: it reports the
// pull request as merged once the file merged exists in tools.
type watchedRun struct {
	e                  *execRun
	tools, bare, calls string
	r                  execrun.Run
	p                  *runningPrereview
	diag               func() string
	out                string // what exec printed once watching
}

func toWatchedRun(t *testing.T) watchedRun {
	t.Helper()
	w := toSentRun(t, func(e *execRun, _, bare string) { e.sendsByPR(bare) })
	if !strings.Contains(w.out, "https://github.com/acme/app/pull/431") {
		t.Fatalf("no pull request:\n%s", w.out)
	}
	return w
}

// toSentRun is an exec run through its goal, code and push reviews, sent and
// watched. setup runs once the remote exists, before the run starts: it
// keeps what the reviewer would have answered about the repository.
func toSentRun(t *testing.T, setup func(e *execRun, tools, bare string)) watchedRun {
	t.Helper()
	e := newExecRun(t)
	e.goal = "## Done when\n- `test -f done.txt` exits 0.\n\n## Must stay true\n- The login works.\n"
	tools := t.TempDir()
	bare := filepath.Join(tools, "origin.git")
	runCmd(t, tools, "git", "init", "-q", "--bare", bare)
	runCmd(t, e.repo, "git", "remote", "add", "origin", bare)
	runCmd(t, e.repo, "git", "config", "user.name", "t")
	runCmd(t, e.repo, "git", "config", "user.email", "t@example.com")
	calls := filepath.Join(tools, "gh-calls")
	gh := `#!/bin/sh
d='` + tools + `'
echo "$*" >> "$d/gh-calls"
case "$1 $2" in
"pr create") cat >/dev/null; echo https://github.com/acme/app/pull/431 ;;
"pr view")
	state=OPEN; [ -f "$d/merged" ] && state=MERGED
	head=$(git -C "$d/origin.git" for-each-ref --format='%(objectname)' refs/heads/exec | head -1)
	printf '{"state":"%s","headRefOid":"%s","statusCheckRollup":[]}\n' "$state" "$head" ;;
"api --paginate")
	case "$4" in
	*issues*) if [ -f "$d/comments.json" ]; then cat "$d/comments.json"; else echo '[[]]'; fi ;;
	*) echo '[[]]' ;;
	esac ;;
"pr edit") cat >/dev/null ;;
"pr merge") touch "$d/merged" ;;
*) exit 1 ;;
esac
`
	if err := os.WriteFile(filepath.Join(tools, "gh"), []byte(gh), 0o755); err != nil {
		t.Fatal(err)
	}
	e.env = append(e.env, "PATH="+tools+string(os.PathListSeparator)+os.Getenv("PATH"), "HANDCAR_EXEC_POLL=200ms")
	setup(e, tools, bare)

	out := e.start("--no-plan", "--repo", e.repo, "retry the login once")
	p, diag := e.review(out, "goal-review.log")
	e.open(p, checksCard, diag)
	e.end(p, "approveAndEnd", execrun.ReviewApproved, diag)
	e.exec("next", e.id)
	r := e.listed()
	mustWrite(t, r.Worktree, "done.txt", "ok\n")
	mustWrite(t, r.Worktree, "login.go", "package login\n")
	out = e.exec("next", e.id)

	p, diag = e.review(out, "code-review.log")
	e.open(p, `#files-drawer button.file-btn`, diag)
	p.clickFile("done.txt")
	e.approveOnHeader(p, "Commit", diag)
	e.exec("next", e.id)
	runCmd(t, r.Worktree, "git", "add", "-A")
	runCmd(t, r.Worktree, "git", "commit", "-q", "-m", "Retry the login once")
	mustWrite(t, filepath.Join(e.runs, e.id), "pr.md", "Retry the login once\n\nA failed login now retries.\n")
	out = e.exec("next", e.id)
	p, diag = e.review(out, "push-review.log")
	e.open(p, `.md-view`, diag)
	e.submitQuiz(p.store)
	answerQuiz(t, p, diag)
	e.end(p, "approveAndEnd", execrun.ReviewApproved, diag)
	out = e.exec("next", e.id)
	if !strings.Contains(out, "DO     watch") {
		t.Fatalf("not watching:\n%s", out)
	}

	return watchedRun{e, tools, bare, calls, r, p, diag, out}
}

func TestE2E_ExecWatch(t *testing.T) {
	w := toWatchedRun(t)
	e, tools, bare, calls, r, p, diag := w.e, w.tools, w.bare, w.calls, w.r, w.p, w.diag
	var out string

	// A bot speaks. Its fix is committed by the agent and pushed with no review.
	mustWrite(t, tools, "comments.json", `[[{"id":7,"body":"Close the login.","updated_at":"2026-12-07T10:00:00Z","user":{"login":"claude[bot]","type":"Bot"}}]]`)
	out = e.exec("next", e.id)
	if !strings.Contains(out, "DO     fix") || !strings.Contains(out, "1 from bots and checks, 0 from people") {
		t.Fatalf("no fix task:\n%s", out)
	}
	mustWrite(t, r.Worktree, "login.go", "package login\n\nfunc Close() {}\n")
	runCmd(t, r.Worktree, "git", "commit", "-qam", "Close the login")
	out = e.exec("next", e.id)
	if !strings.Contains(out, "without a review") || !strings.Contains(out, "DO     watch") {
		t.Fatalf("not pushed by itself:\n%s", out)
	}
	if pushed, _ := exec.Command("git", "-C", bare, "show", "exec/"+e.id+":login.go").Output(); !strings.Contains(string(pushed), "func Close") {
		t.Fatalf("the fix is not on the remote: %q", pushed)
	}
	address := p.url
	if err := chromedp.Run(p.ctx, chromedp.Navigate(address), chromedp.WaitVisible(`main.rp ol`, chromedp.ByQuery)); err != nil {
		t.Fatalf("timeline: %v%s", err, diag())
	}
	var body string
	if err := chromedp.Run(p.ctx, chromedp.Text(`body`, &body, chromedp.ByQuery)); err != nil || !strings.Contains(body, "Pushed a fix for a bot without a review") {
		t.Errorf("the run page does not tell of the unreviewed push: %v\n%s", err, body)
	}

	// Quiet: the merge is put to the reviewer, at the same address.
	out = e.exec("next", e.id)
	if !strings.Contains(out, "DO     merge") {
		t.Fatalf("no merge review:\n%s", out)
	}
	p, diag = e.review(out, "merge.log")
	e.open(p, `header.bar .tb-run-step`, diag)
	if c, _ := os.ReadFile(calls); strings.Contains(string(c), "pr merge") {
		t.Fatal("merged before the approval")
	}
	e.approveOnHeader(p, "Merge", diag)
	out = e.exec("next", e.id)
	if !strings.Contains(out, "MERGE  ") || !strings.Contains(out, "removed the worktree and the branch") {
		t.Fatalf("after the merge approval:\n%s%s", out, diag())
	}
	c, _ := os.ReadFile(calls)
	if !strings.Contains(string(c), "pr merge https://github.com/acme/app/pull/431 --squash --match-head-commit") || strings.Contains(string(c), "--admin") || strings.Contains(string(c), "--method POST") {
		t.Errorf("gh calls:\n%s", c)
	}
	time.Sleep(100 * time.Millisecond)
	if _, err := os.Stat(r.Worktree); !os.IsNotExist(err) {
		t.Errorf("the worktree stays: %v", err)
	}
	if got := e.listed(); got.Stage != execrun.StageDone {
		t.Errorf("run = %+v", got)
	}
}

// A run started with --max-rounds 1 pauses after one round of fixes. The
// pause page offers to carry on with no limit; one tap, and the next bot
// comment is fixed with no further pause.
// A person's comment, and the agent's fix for it: the round's code review
// lists only the file the fix changed, not the work approved before. A card
// shows the agent's commit message, and one tap on Commit and push commits
// and pushes the fix, with no last review.
func TestE2E_ExecFixRound(t *testing.T) {
	w := toWatchedRun(t)
	e, tools, r, bare := w.e, w.tools, w.r, w.bare
	mustWrite(t, tools, "comments.json", `[[{"id":8,"body":"Say why it retries.","updated_at":"2026-12-07T10:00:00Z","user":{"login":"sam","type":"User"}}]]`)
	out := e.exec("next", e.id)
	if !strings.Contains(out, "DO     fix") || !strings.Contains(out, "0 from bots and checks, 1 from people") || !strings.Contains(out, "commit.txt") {
		t.Fatalf("no fix task, or no place for its message:\n%s", out)
	}
	mustWrite(t, r.Worktree, "why.go", "package login\n\n// Why: the first try can fail.\n")
	mustWrite(t, filepath.Join(e.runs, e.id), "commit.txt", "Say why the login retries\n")
	out = e.exec("next", e.id)
	p, diag := e.review(out, "code-review.log")
	e.open(p, `#files-drawer button.file-btn`, diag)
	var files []string
	if err := chromedp.Run(p.ctx, chromedp.Evaluate(`[...document.querySelectorAll('#files-drawer button.file-btn')].map(b => b.textContent.trim())`, &files)); err != nil {
		t.Fatalf("files: %v%s", err, diag())
	}
	if len(files) != 1 || !strings.Contains(files[0], "why.go") {
		t.Errorf("the review lists %q, not only the round's why.go%s", files, diag())
	}
	p.clickFile("why.go")
	card := evalStr(t, p, `[...document.querySelectorAll('.question-prompt')].map(e => e.innerText).find(t => t.startsWith('To be committed and pushed')) || ''`)
	if !strings.Contains(card, "Commit: Say why the login retries") {
		t.Errorf("no card with the commit message: %q%s", card, diag())
	}
	e.approveOnHeader(p, "Commit and push", diag)
	if out = e.exec("next", e.id); !strings.Contains(out, "DO     watch") || strings.Contains(out, "DO     commit") || strings.Contains(out, "DO     push-review") {
		t.Fatalf("not pushed in one tap:\n%s%s", out, diag())
	}
	if msg, err := exec.Command("git", "-C", bare, "log", "-1", "--format=%s", "exec/"+e.id).Output(); err != nil || strings.TrimSpace(string(msg)) != "Say why the login retries" {
		t.Errorf("the remote's last commit = %q (%v)", msg, err)
	}
}

func TestE2E_ExecRoundLimit(t *testing.T) {
	w := toWatchedRun(t)
	e, tools, r := w.e, w.tools, w.r

	mustWrite(t, tools, "comments.json", `[[{"id":7,"body":"Close the login.","updated_at":"2026-12-07T10:00:00Z","user":{"login":"claude[bot]","type":"Bot"}}]]`)
	out := e.exec("next", e.id, "--max-rounds", "1")
	if !strings.Contains(out, "DO     fix") {
		t.Fatalf("no first round:\n%s", out)
	}
	mustWrite(t, r.Worktree, "login.go", "package login\n\nfunc Close() {}\n")
	runCmd(t, r.Worktree, "git", "commit", "-qam", "Close the login")
	if out = e.exec("next", e.id); !strings.Contains(out, "DO     watch") {
		t.Fatalf("not pushed:\n%s", out)
	}

	// A second bot comment: the one round is used, so the run asks. Everything
	// is pushed, so there is nothing to review: the question is on the run's
	// page, under the timeline, and no review opens.
	mustWrite(t, tools, "comments.json", `[[{"id":7,"body":"Close the login.","updated_at":"2026-12-07T10:00:00Z","user":{"login":"claude[bot]","type":"Bot"}},{"id":8,"body":"Name the error.","updated_at":"2026-12-07T11:00:00Z","user":{"login":"claude[bot]","type":"Bot"}}]]`)
	ask, url := e.execAsking("next", e.id)
	p, diag := e.runPage(url)
	if err := chromedp.Run(p.ctx, chromedp.EmulateViewport(390, 1100), chromedp.Navigate(url), chromedp.WaitVisible(`form.ask`, chromedp.ByQuery)); err != nil {
		t.Fatalf("no question on the run's page: %v%s", err, diag())
	}
	question := evalStr(t, p, `document.querySelector('form.ask').innerText`)
	for _, want := range []string{"1 round of fixes, the limit", "Carry on, no round limit", "type it below"} {
		if !strings.Contains(question, want) {
			t.Errorf("the question does not show %q: %q%s", want, question, diag())
		}
	}
	if strings.Contains(question, "comment on the work") {
		t.Errorf("the page asks for comments, and has nothing to comment on: %q", question)
	}
	if _, err := os.Stat(filepath.Join(e.runs, e.id, "paused.log")); !os.IsNotExist(err) {
		t.Errorf("a review opened for the pause: %v", err)
	}
	// The form fits a phone, and reloads nothing under the reviewer.
	if n := evalInt(t, p, `[...document.querySelectorAll('form.ask label, form.ask button')].filter(el => el.getBoundingClientRect().right > window.innerWidth).length`); n != 0 {
		t.Errorf("%d part(s) of the form run off a phone's screen%s", n, diag())
	}
	// Each option's words sit below its name, not over it.
	if n := evalInt(t, p, `[...document.querySelectorAll('form.ask .question-option-detail')].filter(s => s.getBoundingClientRect().top < s.closest('label').querySelector('.question-option-label').getBoundingClientRect().bottom - 1).length`); n != 0 {
		t.Errorf("%d option description(s) overlap their option's name%s", n, diag())
	}
	// The page is a review's page in every part it shares with one: the
	// toolbar, the theme buttons, and the question's card, which is drawn
	// over the page's own surface from edge to edge (no unthemed strip).
	if got := evalStr(t, p, `(()=>{
	  const out = [], cs = e => getComputedStyle(e);
	  const card = document.querySelector('.question-card'), root = document.querySelector('.theme-root');
	  if (!card || !card.contains(document.querySelector('form.ask'))) return 'the question is not in a question card';
	  if (!document.querySelector('header.bar button[name=cycle][value=scheme]') || !document.querySelector('header.bar button[name=cycle][value=mode]')) out.push('no theme buttons on the toolbar');
	  if (cs(document.body).backgroundColor !== cs(root).backgroundColor && root.getBoundingClientRect().bottom < document.documentElement.scrollHeight - 1) out.push('the page shows below its themed surface');
	  if (root.scrollWidth > innerWidth + 1) out.push('the page is wider than the phone: ' + root.scrollWidth);
	  if (!cs(root).fontFamily.startsWith('Geist') || !document.fonts.check('14px Geist')) out.push('the page is not in the review\'s font: ' + cs(root).fontFamily);
	  const run = document.querySelector('header.bar .rp-run');
	  if (!run || !run.getBoundingClientRect().width || !/^r-\S+ · branch \S/.test(run.textContent)) out.push('the run\'s id and branch are not on the toolbar: ' + (run && run.textContent));
	  if (run && run.getBoundingClientRect().bottom > document.querySelector('header.bar').getBoundingClientRect().bottom + 1) out.push('the run\'s id wraps under the toolbar');
	  const opt = card.querySelector('.question-option');
	  if (cs(opt).backgroundColor !== cs(root).backgroundColor) out.push('an option is ' + cs(opt).backgroundColor + ', the surface ' + cs(root).backgroundColor);
	  const ws = [...new Set([...card.querySelectorAll('.question-option')].map(o => Math.round(o.getBoundingClientRect().width)))];
	  if (ws.length > 1) out.push('the options differ in width: ' + ws.join(', '));
	  if (Math.round(opt.getBoundingClientRect().height) < 44) out.push('an option is ' + opt.getBoundingClientRect().height + 'px tall');
	  return out.join('; ');
	})()`); got != "" {
		t.Errorf("the run's page does not look like a review: %s%s", got, diag())
	}
	// A theme button changes the look, and the question is still there.
	before := evalStr(t, p, `document.querySelector('.theme-root').dataset.scheme`)
	if err := chromedp.Run(p.ctx, chromedp.Click(`header.bar button[name=cycle][value=scheme]`, chromedp.ByQuery), chromedp.Sleep(300*time.Millisecond), chromedp.WaitVisible(`form.ask`, chromedp.ByQuery)); err != nil {
		t.Fatalf("the scheme button: %v%s", err, diag())
	}
	if after := evalStr(t, p, `document.querySelector('.theme-root').dataset.scheme`); after == before || after == "" {
		t.Errorf("the scheme button left the scheme at %q%s", after, diag())
	}
	if n := evalInt(t, p, `document.querySelectorAll('meta[http-equiv="refresh"]').length`); n != 0 {
		t.Errorf("the page reloads itself while it asks%s", diag())
	}
	if err := chromedp.Run(p.ctx,
		chromedp.Click(`//form[contains(@class,"ask")]//label[.//input[@value="Carry on, no round limit"]]`, chromedp.BySearch),
		chromedp.Click(`form.ask button[type=submit]`, chromedp.ByQuery),
		chromedp.WaitNotPresent(`form.ask`, chromedp.ByQuery)); err != nil {
		t.Fatalf("send the answer: %v%s", err, diag())
	}
	if out = ask.wait(); !strings.Contains(out, "DO     watch") {
		t.Fatalf("not watching after the answer:\n%s%s", out, diag())
	}
	if out = e.exec("next", e.id); !strings.Contains(out, "DO     fix") {
		t.Fatalf("no fix past the old limit:\n%s%s", out, diag())
	}
	if got := e.listed(); got.MaxRounds != "0" {
		t.Errorf("the run's limit = %q", got.MaxRounds)
	}
	// The timeline reloads itself again, and says what the answer did.
	var body string
	if err := chromedp.Run(p.ctx, chromedp.Navigate(url), chromedp.WaitVisible(`main.rp ol`, chromedp.ByQuery), chromedp.Text(`body`, &body, chromedp.ByQuery)); err != nil || !strings.Contains(body, "with no round limit") {
		t.Errorf("the answer was not acknowledged on the page: %v %q%s", err, body, diag())
	}
	if n := evalInt(t, p, `document.querySelectorAll('meta[http-equiv="refresh"]').length`); n != 1 {
		t.Errorf("the timeline no longer reloads itself after the answer%s", diag())
	}
}

// Review the code on the run page's question opens the same question in a
// review of the branch's code: the timeline reloads into it, the branch's
// change is there to comment on, and the question asks for comments.
func TestE2E_ExecReviewTheCode(t *testing.T) {
	w := toWatchedRun(t)
	e, tools, r := w.e, w.tools, w.r

	mustWrite(t, tools, "comments.json", `[[{"id":7,"body":"Close the login.","updated_at":"2026-12-07T10:00:00Z","user":{"login":"claude[bot]","type":"Bot"}}]]`)
	if out := e.exec("next", e.id, "--max-rounds", "1"); !strings.Contains(out, "DO     fix") {
		t.Fatalf("no first round:\n%s", out)
	}
	mustWrite(t, r.Worktree, "login.go", "package login\n\nfunc Close() {}\n")
	runCmd(t, r.Worktree, "git", "commit", "-qam", "Close the login")
	if out := e.exec("next", e.id); !strings.Contains(out, "DO     watch") {
		t.Fatalf("not pushed:\n%s", out)
	}
	mustWrite(t, tools, "comments.json", `[[{"id":7,"body":"Close the login.","updated_at":"2026-12-07T10:00:00Z","user":{"login":"claude[bot]","type":"Bot"}},{"id":8,"body":"Name the error.","updated_at":"2026-12-07T11:00:00Z","user":{"login":"claude[bot]","type":"Bot"}}]]`)
	ask, url := e.execAsking("next", e.id)
	p, diag := e.runPage(url)
	if err := chromedp.Run(p.ctx, chromedp.EmulateViewport(390, 844), chromedp.Navigate(url), chromedp.WaitVisible(`form.ask button[name=review]`, chromedp.ByQuery)); err != nil {
		t.Fatalf("no Review the code on the question: %v%s", err, diag())
	}
	if n := evalInt(t, p, `[...document.querySelectorAll('form.ask button')].filter(el => el.getBoundingClientRect().right > window.innerWidth).length`); n != 0 {
		t.Errorf("%d button(s) run off a phone's screen%s", n, diag())
	}
	// No pick: the button asks for the review, not an answer.
	if err := chromedp.Run(p.ctx, chromedp.Click(`form.ask button[name=review]`, chromedp.ByQuery), chromedp.WaitNotPresent(`form.ask`, chromedp.ByQuery)); err != nil {
		t.Fatalf("tap Review the code: %v%s", err, diag())
	}
	out := ask.wait()
	if !strings.Contains(out, "DO     paused") {
		t.Fatalf("no review of the code after the tap:\n%s%s", out, diag())
	}
	// The timeline reloads into the review, which shows the branch's change and
	// the question, now asking for comments on the work.
	const card = `[id^="qs-exec-paused-"]`
	var question, files string
	if err := chromedp.Run(p.ctx, chromedp.WaitVisible(card, chromedp.ByQuery),
		chromedp.Text(card, &question, chromedp.ByQuery),
		chromedp.Evaluate(`document.body.innerHTML.includes('login.go') ? 'login.go' : ''`, &files)); err != nil {
		t.Fatalf("the timeline did not open the review: %v%s", err, diag())
	}
	if !strings.Contains(question, "comment on the work") || files == "" {
		t.Errorf("the review does not show the branch with the question: %q, file %q%s", question, files, diag())
	}
}
