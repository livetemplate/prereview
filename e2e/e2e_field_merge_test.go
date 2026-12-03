//go:build browser

// End-to-end for two tabs on one review: a tab can't undo another tab's change
// by saving. The second tab sees the first's resolve live, then saves its whole
// copy; persist's per-field merge (TestPersist_FieldMerge) covers a copy that is
// still stale when it saves.
//
// Run: go test -tags=browser -run 'TestE2E_StaleTabKeepsOthersResolve' ./e2e/...

package e2e

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/livetemplate/prereview/csv"
)

func TestE2E_StaleTabKeepsOthersResolve(t *testing.T) {
	repo := setupFixtureRepo(t)
	now := time.Now().UTC()
	seedReviewStore(t, repo,
		csv.Row{ID: "x", File: "edited.go", FromLine: 3, ToLine: 3, Side: "new", Body: "first", CreatedAt: now, Kind: "line"},
		csv.Row{ID: "y", File: "edited.go", FromLine: 4, ToLine: 4, Side: "new", Body: "second", CreatedAt: now, Kind: "line"})
	p := bootChromeAgainstRepo(t, repo, 1200, 800)
	diag := captureDiag(t, p)
	p.waitReady()
	card := func(id string) string { return `.inline-comment[data-key="` + id + `"]` }
	// The second tab opens before anything changes.
	tabB, closeB := chromedp.NewContext(p.ctx)
	defer closeB()
	if err := chromedp.Run(tabB, chromedp.Navigate(p.url), chromedp.WaitVisible(card("y"), chromedp.ByQuery)); err != nil {
		t.Fatalf("open the second tab: %v%s", err, diag())
	}
	// Tab A resolves x.
	if err := chromedp.Run(p.ctx,
		chromedp.WaitVisible(card("x"), chromedp.ByQuery),
		chromedp.Click(card("x")+` button[name="toggleResolved"]`, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("resolve x in tab A: %v%s", err, diag())
	}
	waitRows(t, p, func(rows []csv.Row) bool { return len(rows) == 2 && rows[0].Resolved }, "tab A's resolve of x wasn't saved", diag)

	// Tab B catches up with A's save without a reload (W1 D6: a save reaches
	// every tab), then resolves y, saving its whole copy. A copy that is still
	// stale when it saves is persist's per-field merge, covered by its unit tests.
	waitJSTrueDiag(t, tabB, `document.querySelector('`+card("x")+`').classList.contains('is-resolved')`, 10*time.Second,
		"tab B never showed tab A's resolve of x", diag)
	if err := chromedp.Run(tabB, chromedp.Click(card("y")+` button[name="toggleResolved"]`, chromedp.ByQuery)); err != nil {
		t.Fatalf("resolve y in tab B: %v%s", err, diag())
	}
	waitRows(t, p, func(rows []csv.Row) bool { return len(rows) == 2 && rows[1].Resolved }, "tab B's resolve of y wasn't saved", diag)
	rows, err := csv.Read(filepath.Join(p.store, "comments.csv"))
	if err != nil || len(rows) != 2 || !rows[0].Resolved {
		t.Errorf("tab B's save undid tab A's resolve of x: %+v (%v)%s", rows, err, diag())
	}
}
