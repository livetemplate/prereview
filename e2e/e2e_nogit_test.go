//go:build browser

// A folder of documents on a machine with no git program. handcar must open
// it, show a doc, an image and an HTML page, and save a comment, without ever
// running git: the reader this is for has no developer tools installed.
//
// Run: go test -tags=browser -run TestE2E_FolderReviewWithoutGit ./e2e/...

package e2e

import (
	"os/exec"
	"strings"
	"testing"

	"github.com/chromedp/chromedp"
)

func TestE2E_FolderReviewWithoutGit(t *testing.T) {
	// Found and built while PATH still has the Go tools; the server and the
	// browser then start with a PATH that holds no program at all.
	findChromium(t)
	prereviewBinary(t)
	t.Setenv("PATH", t.TempDir())
	if _, err := exec.LookPath("git"); err == nil {
		t.Fatal("git is still on PATH: the test would prove nothing")
	}

	dir := t.TempDir()
	mustWrite(t, dir, "roadmap.md", "# Q3 roadmap\n\nSaved searches ship in July.\n\nThe CSV export ships in August.\n")
	mustWrite(t, dir, "home.png", string(tinyPNG(t)))
	mustWrite(t, dir, "page.html", "<!doctype html><html><body><h1>Pricing</h1><p>Three plans.</p></body></html>\n")

	p := bootChromeAgainstRepo(t, dir, 1200, 800)

	diag := captureDiag(t, p)
	console := recordConsole(p)

	p.waitReady()

	var names []string
	if err := chromedp.Run(p.ctx, chromedp.Evaluate(
		`[...document.querySelectorAll('#files-drawer button.file-btn')].map(b => b.getAttribute('title'))`, &names)); err != nil {
		t.Fatalf("list files: %v%s", err, diag())
	}
	if got := strings.Join(names, " "); !strings.Contains(got, "roadmap.md") || !strings.Contains(got, "home.png") || !strings.Contains(got, "page.html") {
		t.Fatalf("files listed = %q, want the doc, the image and the page%s", names, diag())
	}

	// The doc renders, and a comment on one of its paragraphs is saved.
	p.clickFile("roadmap.md")
	if err := chromedp.Run(p.ctx, chromedp.WaitVisible(`.md-view .md-rendered`, chromedp.ByQuery)); err != nil {
		t.Fatalf("the doc did not render: %v%s", err, diag())
	}
	if !clickMdBlock(p, "CSV export ships in August") {
		t.Fatalf("no rendered block holds the August sentence%s", diag())
	}
	if err := chromedp.Run(p.ctx,
		chromedp.WaitVisible(`.composer textarea`, chromedp.ByQuery),
		chromedp.SendKeys(`.composer textarea`, "move this to Q4", chromedp.ByQuery),
		chromedp.Click(`button[name='addComment']`, chromedp.ByQuery),
		chromedp.WaitVisible(`.inline-comment`, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("comment on the doc: %v%s", err, diag())
	}
	rows := p.readCSV()
	if len(rows) != 2 || rows[1][1] != "roadmap.md" || !strings.Contains(strings.Join(rows[1], "|"), "move this to Q4") {
		t.Errorf("comments.csv = %v, want one comment on roadmap.md%s", rows, diag())
	}

	// The image shows, decoded.
	p.clickFile("home.png")
	var imgOK bool
	if err := chromedp.Run(p.ctx,
		chromedp.WaitVisible(`main.viewer img`, chromedp.ByQuery),
		chromedp.Evaluate(`(async () => { const i = document.querySelector('main.viewer img'); await i.decode().catch(() => {}); return i.naturalWidth > 0; })()`, &imgOK, awaitPromise),
	); err != nil || !imgOK {
		t.Errorf("the image did not show: err=%v decoded=%v%s", err, imgOK, diag())
	}

	// The HTML page shows in its preview frame.
	p.clickFile("page.html")
	if err := chromedp.Run(p.ctx, chromedp.WaitVisible(`.html-view iframe`, chromedp.ByQuery)); err != nil {
		t.Errorf("the HTML page did not show: %v%s", err, diag())
	}

	// handcar never tried to run git: a failed start names the program.
	if stderr := p.stderr.String(); strings.Contains(stderr, "executable file not found") || strings.Contains(stderr, "exec: \"git\"") {
		t.Errorf("the server tried to run a program that is not installed:\n%s", stderr)
	}
	for _, line := range console.matching("error ") {
		if strings.HasPrefix(line, "error ") {
			t.Errorf("browser console error: %s", line)
		}
	}
}
