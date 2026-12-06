//go:build browser

package e2e

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	cdpruntime "github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"

	"github.com/livetemplate/prereview/csv"
	"github.com/livetemplate/prereview/internal/library"
)

// seedReviewStore writes another review's store (a .prereview with comments)
// under root, as a past review would have left it: the evidence a learning cites.
func seedReviewStore(t *testing.T, root string, rows ...csv.Row) string {
	t.Helper()
	store := filepath.Join(root, ".prereview")
	if err := os.MkdirAll(store, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := csv.NewWriter(filepath.Join(store, "comments.csv")).Write(rows); err != nil {
		t.Fatal(err)
	}
	return store
}

// learnPropose runs `prereview learn propose` the way the agent does, against the
// same library the server reads, and returns the new learning's id.
// learnProposeErr runs `prereview learn propose` and returns its output and error.
func learnProposeErr(p *runningPrereview, args ...string) (string, error) {
	cmd := exec.Command(p.binary, append([]string{"learn", "propose"}, args...)...)
	cmd.Env = prefsIsolatedEnv(p.repo) // the same library as the server
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func learnPropose(t *testing.T, p *runningPrereview, args ...string) string {
	t.Helper()
	cmd := exec.Command(p.binary, append([]string{"learn", "propose"}, args...)...)
	cmd.Env = prefsIsolatedEnv(p.repo) // the same library (and checks, scan home) as the server
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("prereview learn propose: %v: %s", err, out)
	}
	m := regexp.MustCompile(`(?:proposed|accepted) (l[0-9a-f]+)`).FindSubmatch(out)
	if m == nil {
		t.Fatalf("no id in %q", out)
	}
	return string(m[1])
}

// learnCard selects a learning's card; learnChip a status chip; learnAct a
// card's action button.
func learnCard(id string) string { return `.lib-card[data-key="learn-` + id + `"]` }
func learnChip(status string) string {
	return `.lib-filters form:has(input[name="status"][value="` + status + `"]) button`
}
func learnAct(id, act string) string {
	return learnCard(id) + ` form:has(input[name="act"][value="` + act + `"]) button`
}

// TestE2E_LibraryLearnings: the agent proposes a learning (the real CLI) and it
// shows up live in the open Library with the toolbar badge; Accept moves it to
// Accepted; a second proposal that --replaces it carries the conflict note, and
// accepting it supersedes the first; Restore swaps them back. Phone width.
func TestE2E_LibraryLearnings(t *testing.T) {
	const w, h = 390, 844
	repo := setupFixtureRepoChecks(t, "notes.md")
	past := seedReviewStore(t, filepath.Join(t.TempDir(), "notes"),
		csv.Row{ID: "c1", File: "plan.md", FromLine: 4, ToLine: 4, Body: "Drop “basically”: it adds nothing.", CreatedAt: time.Now().Add(-48 * time.Hour)},
		csv.Row{ID: "c2", File: "plan.md", FromLine: 9, ToLine: 9, Body: "Steps want numbers.", CreatedAt: time.Now().Add(-24 * time.Hour)})
	p := bootChromeAgainstRepo(t, repo, w, h, "--agent")
	diag := captureDiag(t, p)
	p.waitReadyAt(w, h)
	ctx, cancel := within(p, 40*time.Second)
	defer cancel()

	if err := chromedp.Run(ctx,
		chromedp.Click(`.library-trigger`, chromedp.ByQuery),
		chromedp.WaitVisible(`.lib-tabs form:has(input[value="learnings"]) button.is-on`, chromedp.ByQuery),
		chromedp.WaitVisible(`.library .ckp-empty`, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("open the Library on Learnings: %v%s", err, diag())
	}

	// Ungrounded evidence writes nothing.
	bad := exec.Command(p.binary, "learn", "propose", "--text", "x", "--evidence", past+":ghost")
	bad.Env = prefsIsolatedEnv(p.repo)
	if out, err := bad.CombinedOutput(); err == nil || !strings.Contains(string(out), "ghost") {
		t.Fatalf("a proposal citing a missing record was accepted: %v %s", err, out)
	}

	old := learnPropose(t, p, "--text", "Cut filler words.", "--scope", "Technical docs", "--evidence", past+":c1")
	if err := chromedp.Run(ctx,
		chromedp.WaitVisible(learnCard(old)+`.is-proposed`, chromedp.ByQuery),
		chromedp.WaitVisible(`.library-trigger .lib-badge`, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("the proposal didn't show up live: %v%s", err, diag())
	}
	if got := textOf(t, p, learnCard(old)+` .lc-evidence`); !strings.Contains(got, "basically") || !strings.Contains(got, "plan.md L4") {
		t.Errorf("evidence row = %q, want the cited comment and where it is%s", got, diag())
	}
	if got := textOf(t, p, `.library-trigger .lib-badge`); got != "1" {
		t.Errorf("badge = %q, want 1%s", got, diag())
	}

	if err := chromedp.Run(ctx,
		chromedp.Click(learnAct(old, "accept"), chromedp.ByQuery),
		chromedp.WaitNotPresent(learnCard(old), chromedp.ByQuery),
		chromedp.WaitNotPresent(`.library-trigger .lib-badge`, chromedp.ByQuery),
		chromedp.Click(learnChip("accepted"), chromedp.ByQuery),
		chromedp.WaitVisible(learnCard(old)+`.is-accepted`, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("Accept: %v%s", err, diag())
	}

	nu := learnPropose(t, p, "--text", "Cut filler words: basically, really, very.", "--scope", "Technical docs",
		"--evidence", past+":c1", "--evidence", past+":c2", "--replaces", old)
	if err := chromedp.Run(ctx,
		chromedp.Click(learnChip("proposed"), chromedp.ByQuery),
		chromedp.WaitVisible(learnCard(nu)+` .lc-conflict`, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("the replacing proposal: %v%s", err, diag())
	}
	if got := textOf(t, p, learnCard(nu)+` .lc-conflict`); !strings.Contains(got, "Cut filler words.") {
		t.Errorf("conflict note = %q, want it to name the learning it replaces%s", got, diag())
	}

	if err := chromedp.Run(ctx,
		chromedp.Click(learnAct(nu, "accept"), chromedp.ByQuery),
		chromedp.WaitNotPresent(learnCard(nu), chromedp.ByQuery),
		chromedp.Click(learnChip("superseded"), chromedp.ByQuery),
		chromedp.WaitVisible(learnCard(old)+`.is-superseded`, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("accepting the replacement didn't supersede the old one: %v%s", err, diag())
	}
	if got := textOf(t, p, learnCard(old)+` header`); !strings.Contains(got, "basically, really") {
		t.Errorf("superseded header = %q, want it to name what superseded it%s", got, diag())
	}

	if err := chromedp.Run(ctx,
		chromedp.Click(learnAct(old, "restore"), chromedp.ByQuery),
		chromedp.WaitNotPresent(learnCard(old), chromedp.ByQuery),
		chromedp.WaitVisible(learnCard(nu)+`.is-superseded`, chromedp.ByQuery),
		chromedp.Click(learnChip("accepted"), chromedp.ByQuery),
		chromedp.WaitVisible(learnCard(old)+`.is-accepted`, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("Restore: %v%s", err, diag())
	}

	// Edit text and scope on the card.
	if err := chromedp.Run(ctx,
		chromedp.Click(learnCard(old)+` button[name="editLearning"]`, chromedp.ByQuery),
		chromedp.WaitVisible(learnCard(old)+` .lc-edit textarea`, chromedp.ByQuery),
		chromedp.SetValue(learnCard(old)+` .lc-edit textarea`, "Cut filler words, always.", chromedp.ByQuery),
		chromedp.Click(learnCard(old)+` button[name="saveLearning"]`, chromedp.ByQuery),
		chromedp.WaitNotPresent(learnCard(old)+` .lc-edit`, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("Edit: %v%s", err, diag())
	}
	if got := textOf(t, p, learnCard(old)+` .lc-text`); got != "Cut filler words, always." {
		t.Errorf("edited text = %q%s", got, diag())
	}

	noHorizontalScroll(t, p, diag)
}

// TestE2E_LibraryLiveAcrossSessions: two reviews (two servers) share the per-user
// library; accepting a learning in one updates the other without a reload.
func TestE2E_LibraryLiveAcrossSessions(t *testing.T) {
	repoA := setupFixtureRepoChecks(t, "notes.md")
	repoB := setupFixtureRepoChecks(t, "plan.md") // a sibling temp dir: the same library
	if libraryDirFor(repoA) != libraryDirFor(repoB) {
		t.Fatalf("the two reviews don't share a library: %s vs %s", libraryDirFor(repoA), libraryDirFor(repoB))
	}
	past := seedReviewStore(t, filepath.Join(t.TempDir(), "notes"),
		csv.Row{ID: "c1", File: "plan.md", FromLine: 4, ToLine: 4, Body: "Drop it.", CreatedAt: time.Now()})
	a := bootChromeAgainstRepo(t, repoA, 1200, 800)
	b := bootChromeAgainstRepo(t, repoB, 390, 844)
	diagA, diagB := captureDiag(t, a), captureDiag(t, b)
	a.waitReady()
	b.waitReadyAt(390, 844)
	id := learnPropose(t, a, "--text", "Cut filler words.", "--evidence", past+":c1")
	for _, s := range []struct {
		p    *runningPrereview
		diag func() string
	}{{a, diagA}, {b, diagB}} {
		ctx, cancel := within(s.p, 20*time.Second)
		err := chromedp.Run(ctx,
			chromedp.WaitVisible(`.library-trigger .lib-badge`, chromedp.ByQuery), // live, before opening
			chromedp.Click(`.library-trigger`, chromedp.ByQuery),
			chromedp.WaitVisible(learnCard(id)+`.is-proposed`, chromedp.ByQuery),
		)
		cancel()
		if err != nil {
			t.Fatalf("%s: the proposal didn't reach this review: %v%s", s.p.repo, err, s.diag())
		}
	}
	ctxA, cancelA := within(a, 20*time.Second)
	defer cancelA()
	if err := chromedp.Run(ctxA, chromedp.Click(learnAct(id, "accept"), chromedp.ByQuery)); err != nil {
		t.Fatalf("accept in A: %v%s", err, diagA())
	}
	ctxB, cancelB := within(b, 20*time.Second)
	defer cancelB()
	if err := chromedp.Run(ctxB,
		chromedp.WaitNotPresent(learnCard(id), chromedp.ByQuery),
		chromedp.WaitNotPresent(`.library-trigger .lib-badge`, chromedp.ByQuery),
		chromedp.Click(learnChip("accepted"), chromedp.ByQuery),
		chromedp.WaitVisible(learnCard(id)+`.is-accepted`, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("B didn't see A's accept: %v%s", err, diagB())
	}
}

// TestE2E_FirstLaunch: on a machine that hasn't answered the offer, the review
// lists the past reviews found under $HOME (here a seeded fake home), each
// ticked; "Read with my agent" queues ONE learning job naming exactly the ticked
// stores (no comment). The background learner then answers it as written —
// citing a thread reply by the job's `<target_id>@<at>` format — and the
// learning, accepted on arrival, is announced and shows in the Library.
func TestE2E_FirstLaunch(t *testing.T) {
	const w, h = 390, 844
	repo := setupFixtureRepoChecks(t, "notes.md")
	home := scanHomeFor(repo)
	notes := seedReviewStore(t, filepath.Join(home, "notes"),
		csv.Row{ID: "c1", File: "plan.md", FromLine: 4, ToLine: 4, Body: "Drop “basically”.", CreatedAt: time.Now()})
	const replyAt = int64(1762000000000000000)
	if err := os.WriteFile(filepath.Join(notes, "reviewer-replies.jsonl"),
		[]byte(`{"target_id":"c1","body":"still filler","at":1762000000000000000}`+"\n"+
			`{"target_id":"qz1:q2","body":"ask about the edge case instead","at":1763000000000000000}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// A quiz question: the agent's text (context), which the reviewer replied on.
	if err := os.WriteFile(filepath.Join(notes, "quiz.jsonl"),
		[]byte(`{"id":"qz1","file":"plan.md","questions":[{"id":"q2","prompt":"What changed?","from_line":4}]}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	app := seedReviewStore(t, filepath.Join(home, "code", "app"),
		csv.Row{ID: "a1", File: "README.md", FromLine: 1, ToLine: 1, Body: "Say what it does first.", CreatedAt: time.Now()},
		csv.Row{ID: "a2", File: "README.md", FromLine: 2, ToLine: 2, Body: "Shorter.", CreatedAt: time.Now()})
	private := seedReviewStore(t, filepath.Join(home, "private"),
		csv.Row{ID: "p1", File: "diary.md", FromLine: 1, ToLine: 1, Body: "personal", CreatedAt: time.Now()})
	seedReviewStore(t, filepath.Join(home, "proj", "node_modules", "dep"), // skipped by the scan
		csv.Row{ID: "n1", File: "x.md", FromLine: 1, ToLine: 1, Body: "never listed", CreatedAt: time.Now()})

	p := bootChromeAgainstRepo(t, repo, w, h, "--agent")
	diag := captureDiag(t, p)
	p.waitReadyAt(w, h)
	ctx, cancel := within(p, 40*time.Second)
	defer cancel()
	item := func(store string) string { return `.boot-list li[data-key="boot-` + store + `"] button` }
	if err := chromedp.Run(ctx,
		chromedp.WaitVisible(`.boot`, chromedp.ByQuery),
		chromedp.WaitVisible(item(notes)+`[aria-checked="true"]`, chromedp.ByQuery),
		chromedp.WaitVisible(item(app)+`[aria-checked="true"]`, chromedp.ByQuery),
		chromedp.WaitVisible(item(private)+`[aria-checked="true"]`, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("the first-launch offer didn't list the past reviews: %v%s", err, diag())
	}
	if n := countSel(t, p, `.boot-list li`); n != 3 {
		t.Errorf("listed %d past reviews, want 3 (node_modules is skipped)%s", n, diag())
	}
	if err := chromedp.Run(ctx,
		chromedp.Click(item(private), chromedp.ByQuery),
		chromedp.WaitVisible(item(private)+`[aria-checked="false"]`, chromedp.ByQuery),
		chromedp.Click(`button[name="readPastReviews"]`, chromedp.ByQuery),
		// The offer leaves the file; the progress shows on Library → Learnings.
		chromedp.WaitNotPresent(`.boot`, chromedp.ByQuery),
		learningsShowProgress(),
	); err != nil {
		t.Fatalf("Read with my agent: %v%s", err, diag())
	}

	// The read is a learning job for the background learner: nothing on the file.
	rows, err := csv.Read(filepath.Join(p.store, "comments.csv"))
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		if r.IsRequest() {
			t.Fatalf("queued a request comment (%s); a learning job is not a comment%s", r.Request, diag())
		}
	}
	out := learnCLI(t, p, "wait", "--timeout", "0")
	head, req, _ := strings.Cut(out, "\n\n")
	job := strings.TrimPrefix(head, "job ")
	if job == head {
		t.Fatalf("no learning job to claim: %q%s", out, diag())
	}
	if !strings.Contains(req, "`"+notes+"`") || !strings.Contains(req, "`"+app+"`") || strings.Contains(req, private) {
		t.Fatalf("the job must name exactly the ticked stores:\n%s", req)
	}
	if !strings.Contains(req, "<target_id>@<at>") || !strings.Contains(req, "prereview learn propose --job "+job) {
		t.Fatalf("the job doesn't say how to cite a reply or what to run:\n%s", req)
	}

	// The learner answers as the job says; with auto-accept on (the default) the
	// learning is accepted on arrival and announced.
	id := learnPropose(t, p, "--job", job, "--text", "Cut filler words.", "--evidence", notes+":c1",
		"--evidence", fmt.Sprintf("%s:c1@%d", notes, replyAt), "--evidence", notes+":qz1:q2@1763000000000000000")
	learnCLI(t, p, "finish", job)
	if err := chromedp.Run(ctx,
		chromedp.WaitVisible(`.learn-toast`, chromedp.ByQuery),
		chromedp.WaitVisible(`.library-trigger .lib-badge`, chromedp.ByQuery),
		chromedp.Click(`.learn-toast button[name="reviewLearned"]`, chromedp.ByQuery),
		chromedp.WaitVisible(learnCard(id)+`.is-accepted`, chromedp.ByQuery),
		chromedp.WaitNotPresent(`.learn-toast`, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("the learner's learning didn't show: %v%s", err, diag())
	}
	if got := textOf(t, p, learnCard(id)+` .lc-evidence`); !strings.Contains(got, "still filler") {
		t.Errorf("the reply evidence didn't resolve: %q%s", got, diag())
	}
	if got := textOf(t, p, learnCard(id)+` .lc-evidence`); !strings.Contains(got, "reply on a quiz question · plan.md L4") ||
		!strings.Contains(got, "ask about the edge case instead") {
		t.Errorf("the reply on a quiz question didn't resolve with its place: %q%s", got, diag())
	}

	// The answer is recorded for the machine (applyLibrary hides the offer once
	// bootstrap.json exists; the state unit test pins that).
	if _, err := os.Stat(filepath.Join(libraryDirFor(repo), "bootstrap.json")); err != nil {
		t.Errorf("the answer wasn't recorded: %v", err)
	}
}

// bootProgress is a learning job's progress card (Library → Learnings only).
const bootProgress = `.boot[aria-label="Learning from your reviews"]`

// learningsShowProgress opens the Library, waits for the progress card on the
// Learnings tab, and closes it again (the notice hides while Learnings shows).
func learningsShowProgress() chromedp.Action {
	return chromedp.Tasks{
		chromedp.Click(`.library-trigger`, chromedp.ByQuery),
		chromedp.WaitVisible(bootProgress, chromedp.ByQuery),
		chromedp.Click(`.library-trigger`, chromedp.ByQuery),
		chromedp.WaitNotPresent(`.lib-tabs`, chromedp.ByQuery),
	}
}

// TestE2E_LearnStalledDot: a learning job waiting with no learner running shows
// no card above the file, only a warning dot on the Library button; the
// Learnings tab says what's wrong, and the dot goes once a learner is waiting.
func TestE2E_LearnStalledDot(t *testing.T) {
	const w, h = 390, 844
	repo := setupFixtureRepoChecks(t, "notes.md")
	dir := libraryDirFor(repo)
	if err := library.MarkBootstrapped(dir, "dismissed"); err != nil { // no first-launch offer
		t.Fatal(err)
	}
	p := bootChromeAgainstRepo(t, repo, w, h, "--agent")
	diag := captureDiag(t, p)
	p.waitReadyAt(w, h)

	// Queued an hour ago and never claimed: stalled at once (no learner.json).
	job := library.Job{ID: "jstalled", Op: library.JobQueued, Stores: []string{p.store},
		Server: p.store, At: time.Now().Add(-time.Hour).UTC().Format(time.RFC3339Nano), Machine: library.Machine()}
	if err := library.Append(filepath.Join(dir, library.LearnJobsFile), job); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := within(p, 30*time.Second)
	defer cancel()
	if err := chromedp.Run(ctx, chromedp.WaitVisible(`.library-trigger .agent-dot.is-stalled`, chromedp.ByQuery)); err != nil {
		t.Fatalf("no warning dot on the Library button: %v%s", err, diag())
	}
	if n := countSel(t, p, `.boot`); n != 0 {
		t.Fatalf("the stalled job shows a card above the file%s", diag())
	}
	if err := chromedp.Run(ctx,
		chromedp.Click(`.library-trigger`, chromedp.ByQuery),
		chromedp.WaitVisible(bootProgress, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("the Learnings tab doesn't show the job: %v%s", err, diag())
	}
	if got := textOf(t, p, `.boot`); !strings.Contains(got, "Waiting for your agent's learner") {
		t.Errorf("the card doesn't say the learner isn't running: %q%s", got, diag())
	}
	if err := library.TouchLearner(dir); err != nil {
		t.Fatal(err)
	}
	if err := chromedp.Run(ctx, chromedp.WaitNotPresent(`.library-trigger .agent-dot.is-stalled`, chromedp.ByQuery)); err != nil {
		t.Fatalf("the dot stayed with a learner waiting: %v%s", err, diag())
	}
	noHorizontalScroll(t, p, diag)
}

// TestE2E_LibraryVersions: an edit to a rule file on disk becomes a version in
// that check's history on the Library's Checks tab, with its diff; Restore brings
// the old content back (as a new version); Review in prereview opens a review of
// the library folder whose Versions panel shows the same timeline.
func TestE2E_LibraryVersions(t *testing.T) {
	repo := setupFixtureRepoChecks(t, "notes.md")
	// A failing rule (the fixture's "Plain line N" lines), so its row is listed:
	// the page folds categories where every check passes.
	const v1 = "extends: existence\nname: House\ncategory: Style\ntokens: [Plain]\n"
	writeRule(t, repo, "house.yml", v1)
	rule := filepath.Join(checksDirFor(repo), "house.yml")
	t.Cleanup(func() { killLibraryReview(t, repo) })

	p := bootChromeAgainstRepo(t, repo, 1200, 800)
	diag := captureDiag(t, p)
	p.waitReady()
	ctx, cancel := within(p, 60*time.Second)
	defer cancel()
	history := pageRow("house") + ` .ckp-history`
	if err := chromedp.Run(ctx,
		chromedp.Click(`.library-trigger`, chromedp.ByQuery),
		chromedp.Click(checksTab, chromedp.ByQuery),
		chromedp.Click(pageRow("house")+` .ckp-row-head`, chromedp.ByQuery),
		chromedp.WaitVisible(history+` li[data-key="ckp-v0"]`, chromedp.ByQuery),
	); err != nil {
		var row string
		_ = chromedp.Run(p.ctx, chromedp.Evaluate(`(document.querySelector('.library')||{outerHTML:'no library'}).outerHTML.slice(0, 6000)`, &row))
		t.Fatalf("the rule's first version: %v\n%s%s", err, row, diag())
	}

	if err := os.WriteFile(rule, []byte(strings.Replace(v1, "[Plain]", "[Plain, good]", 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := chromedp.Run(ctx, chromedp.WaitVisible(history+` li:nth-child(2)[data-key="ckp-v0"]`, chromedp.ByQuery)); err != nil {
		t.Fatalf("the edit didn't become a version: %v%s", err, diag())
	}
	if got := textOf(t, p, history+` li:first-child .lc-diff`); !strings.Contains(got, "+ tokens: [Plain, good]") || !strings.Contains(got, "− tokens: [Plain]") {
		t.Errorf("the new version's diff = %q%s", got, diag())
	}

	if err := chromedp.Run(ctx,
		chromedp.Click(history+` li[data-key="ckp-v0"] button[name="restoreRuleVersion"]`, chromedp.ByQuery),
		chromedp.WaitVisible(history+` li:nth-child(3)[data-key="ckp-v0"]`, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("Restore: %v%s", err, diag())
	}
	if b, _ := os.ReadFile(rule); string(b) != v1 {
		t.Fatalf("after Restore the rule reads %q, want the first version back", b)
	}

	// Review in prereview: the same tab follows the link (a new tab is the real
	// thing; the redirect and the review behind it are what's under test).
	var href string
	if err := chromedp.Run(ctx,
		chromedp.AttributeValue(`a.lib-review`, "href", &href, nil, chromedp.ByQuery),
		chromedp.Evaluate(`(() => { const a = document.querySelector('a.lib-review'); a.removeAttribute('target'); a.click(); })()`, nil),
		chromedp.WaitVisible(`#files-drawer button.file-btn[title="checks/house.yml"]`, chromedp.ByQuery),
	); err != nil {
		var loc string
		_ = chromedp.Run(p.ctx, chromedp.Location(&loc))
		t.Fatalf("Review in prereview (%s → %s): %v%s", href, loc, err, diag())
	}
	var loc string
	if err := chromedp.Run(ctx, chromedp.Location(&loc)); err != nil || strings.HasPrefix(loc, baseURL(p.url)) {
		t.Fatalf("still on the review (%s, %v)", loc, err)
	}
	if err := chromedp.Run(ctx,
		chromedp.Sleep(time.Second), // the new page's socket (clicks before it are lost)
		chromedp.Click(`#files-drawer button.file-btn[title="checks/house.yml"]`, chromedp.ByQuery),
		chromedp.WaitVisible(`.versions-count`, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("open the rule in the library review: %v%s", err, diag())
	}
	if got := textOf(t, p, `.versions-count`); got != "3" {
		t.Errorf("the library review shows %s versions of the rule, want the same 3%s", got, diag())
	}
}

// killLibraryReview stops the reviews this repo's server started from the
// Library (Review in prereview, and Edit on a row). Every review records itself
// under the library's running/ folder; the ones whose store is not this repo's
// are the children.
func killLibraryReview(t *testing.T, repo string) {
	recs, _ := filepath.Glob(filepath.Join(libraryDirFor(repo), "running", "*.json"))
	for _, path := range recs {
		var rec struct {
			PID   int    `json:"pid"`
			Store string `json:"store"`
		}
		b, err := os.ReadFile(path)
		if err != nil || json.Unmarshal(b, &rec) != nil || rec.PID <= 0 || strings.HasPrefix(rec.Store, repo) {
			continue
		}
		if proc, err := os.FindProcess(rec.PID); err == nil {
			_ = proc.Kill()
		}
	}
}

// TestE2E_LibraryExportImport: Export downloads this machine's learnings; Import
// (a plain form post with the file) merges another machine's — a second import of
// the same file adds nothing — and an imported accepted learning waits in
// Proposed: a file never changes your skills or checks without your accept here.
func TestE2E_LibraryExportImport(t *testing.T) {
	const w, h = 390, 844
	repo := setupFixtureRepoChecks(t, "notes.md")
	past := seedReviewStore(t, filepath.Join(t.TempDir(), "notes"),
		csv.Row{ID: "c1", File: "plan.md", FromLine: 4, ToLine: 4, Body: "Drop it.", CreatedAt: time.Now()})
	p := bootChromeAgainstRepo(t, repo, w, h)
	diag := captureDiag(t, p)
	p.waitReadyAt(w, h)
	mine := learnPropose(t, p, "--text", "Mine.", "--evidence", past+":c1")
	ctx, cancel := within(p, 40*time.Second)
	defer cancel()

	var exported string
	if err := chromedp.Run(ctx,
		chromedp.Click(`.library-trigger`, chromedp.ByQuery),
		chromedp.WaitVisible(learnCard(mine), chromedp.ByQuery),
		chromedp.Evaluate(`fetch(document.querySelector('.lib-io a[href="/_library-export"]').href).then(r => r.text())`, &exported,
			func(p *cdpruntime.EvaluateParams) *cdpruntime.EvaluateParams { return p.WithAwaitPromise(true) }),
	); err != nil {
		t.Fatalf("export: %v%s", err, diag())
	}
	if !strings.Contains(exported, `"id":"`+mine+`"`) {
		t.Fatalf("the export lacks this machine's learning:\n%s", exported)
	}

	theirs := filepath.Join(t.TempDir(), "laptop.jsonl")
	line := `{"id":"lfromlaptop","text":"Theirs.","scope":"Email","evidence":[],"status":"accepted","created_at":"2026-11-10T00:00:00Z","updated_at":"2026-11-10T00:00:00Z","machine":"laptop"}` + "\n"
	if err := os.WriteFile(theirs, []byte(line), 0o644); err != nil {
		t.Fatal(err)
	}
	importOnce := func() string {
		t.Helper()
		var res string
		p.waitReadyAt(w, h)
		if err := chromedp.Run(ctx,
			chromedp.Click(`.library-trigger`, chromedp.ByQuery),
			chromedp.WaitVisible(`.lib-import input[type="file"]`, chromedp.ByQuery),
			chromedp.SetUploadFiles(`.lib-import input[type="file"]`, []string{theirs}, chromedp.ByQuery),
			chromedp.Click(`.lib-import button`, chromedp.ByQuery),
			chromedp.WaitVisible(`.import-result`, chromedp.ByQuery),
			chromedp.Text(`.import-result`, &res, chromedp.ByQuery),
		); err != nil {
			t.Fatalf("import: %v%s", err, diag())
		}
		return res
	}
	if got := importOnce(); !strings.HasPrefix(got, "Imported 1 learning. 1 of them wait for your accept") {
		t.Errorf("first import: %q", got)
	}
	if got := importOnce(); !strings.HasPrefix(got, "Nothing new") {
		t.Errorf("importing the same file again: %q", got)
	}
	if err := chromedp.Run(ctx,
		chromedp.Click(`a[href="/"]`, chromedp.ByQuery),
		chromedp.WaitVisible(`.library-trigger`, chromedp.ByQuery),
		chromedp.Sleep(time.Second),
		chromedp.Click(`.library-trigger`, chromedp.ByQuery),
		chromedp.WaitVisible(learnCard("lfromlaptop")+`.is-proposed`, chromedp.ByQuery), // accepted there, waits for you here
	); err != nil {
		t.Fatalf("the imported learning isn't waiting in Proposed: %v%s", err, diag())
	}
}
