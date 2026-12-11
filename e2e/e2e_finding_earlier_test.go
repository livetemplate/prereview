//go:build browser

// A queued judge finding reaches the agent marked as a finding (`check`), with
// the reviewer's settled comments on its file beside it (`earlier`), so the
// agent can fix the finding without undoing what those comments asked for.
//
// Run: go test -tags=browser -run 'TestE2E_FindingCarriesEarlierComments' ./e2e/...

package e2e

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/livetemplate/prereview/internal/review"
)

func TestE2E_FindingCarriesEarlierComments(t *testing.T) {
	repo := setupFixtureRepoChecks(t, "notes.md")
	writeRule(t, repo, "reader-first.md", readerFirstJudge)
	p := bootChromeAgainstRepo(t, repo, 1200, 800, "--agent")
	diag := captureDiag(t, p)
	p.waitReadyAt(1200, 800)
	ctx, cancel := within(p, 30*time.Second)
	defer cancel()

	// The reviewer comments on the file, and the agent addresses it.
	const asked = "keep the caveat about very good"
	if err := chromedp.Run(ctx,
		chromedp.KeyEvent("c"),
		chromedp.WaitVisible(`.fc-modal textarea[name="body"]`, chromedp.ByQuery),
		chromedp.SendKeys(`.fc-modal textarea[name="body"]`, asked, chromedp.ByQuery),
		chromedp.Click(`.fc-modal button[name="addComment"]`, chromedp.ByQuery),
		chromedp.WaitVisible(`.file-comments .inline-comment .body`, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("add file comment: %v%s", err, diag())
	}
	askedID := p.readCSV()[1][0]
	for _, args := range [][]string{
		{"reply", "--out", p.store, "--body", "Kept it.", askedID},
		{"done", "--out", p.store, askedID},
	} {
		if out, err := exec.Command(p.binary, args...).CombinedOutput(); err != nil {
			t.Fatalf("prereview %v: %v\n%s", args, err, out)
		}
	}
	if err := chromedp.Run(ctx, chromedp.WaitVisible(`.file-comments .inline-comment .processed-badge`, chromedp.ByQuery)); err != nil {
		t.Fatalf("the comment never read worked on: %v%s", err, diag())
	}

	// Run judges; the agent fails the file on a quoted passage; the reviewer
	// queues the critique.
	if err := chromedp.Run(ctx, runJudges(), chromedp.WaitVisible(judgesWaiting, chromedp.ByQuery)); err != nil {
		t.Fatalf("Run judges: %v%s", err, diag())
	}
	request := onlyComment(t, p)
	playJudge(t, p, repo, request.Body, "--file", "notes.md", "--judge", "reader-first", "--verdict", "fail",
		"--critique", "Buries what the reader must do.", "--quote", "This is very good.", "--model", "test-model")
	if out, err := exec.Command(p.binary, "done", "--out", p.store, request.ID).CombinedOutput(); err != nil {
		t.Fatalf("prereview done (request): %v\n%s", err, out)
	}
	if err := chromedp.Run(ctx, openCheckStrip(), chromedp.WaitVisible(`.ck-strip .ck-strip-pick button.is-judge`, chromedp.ByQuery)); err != nil {
		t.Fatalf("the verdict didn't render live: %v%s", err, diag())
	}
	clickStripPick(t, p, "Reader first", diag)
	if err := chromedp.Run(ctx, chromedp.WaitVisible(`.jv-card`, chromedp.ByQuery)); err != nil {
		t.Fatalf("no critique card: %v%s", err, diag())
	}
	queueJudgmentOnce(t, p, diag)

	log := func() string {
		b, _ := os.ReadFile(filepath.Join(p.store, "events.jsonl"))
		return string(b)
	}
	waitEvents(t, "events.jsonl", log, func(evs []review.StreamEvent) bool {
		snaps := handoffEvents(evs)
		if len(snaps) == 0 {
			return false
		}
		last := snaps[len(snaps)-1]
		finding := false
		for _, c := range last.CommentList() {
			if c.ID == askedID {
				return false // settled: it belongs in earlier, not in the queue
			}
			finding = finding || c.Check == "reader-first"
		}
		e := last.Earlier["notes.md"]
		return finding && len(e) == 1 && e[0].ID == askedID && e[0].Body == asked &&
			len(e[0].Thread) == 1 && e[0].Thread[0].Body == "Kept it."
	}, "a snapshot with the finding (check) and the reviewer's settled comment (earlier)", diag)
}
