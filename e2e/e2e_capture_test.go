//go:build browser

// Screenshots for the landing page and the README, taken from the browser
// tests that already drive each page: `make shots` sets HANDCAR_CAPTURE_DIR
// to docs/, and each named page is saved there as a PNG. Unset, nothing is
// saved and the tests run as usual.

package e2e

import (
	"context"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
)

// Scripts that frame a shot.
const (
	// dismissBanners taps the one-time banners away: "Not now" on the
	// past-reviews offer, "Dismiss" on "lines changed since you last looked".
	dismissBanners = `[...document.querySelectorAll('button')].filter(b => ['Not now', 'Dismiss'].includes(b.textContent.trim())).forEach(b => b.click())`
	// toGoal scrolls the goal and plan page to the goal.
	toGoal = `[...document.querySelectorAll('.md-view h1, .md-view h2')].find(h => h.textContent.startsWith('The goal'))?.scrollIntoView({block: 'start'})`
)

// captureShot saves the page in ctx as <HANDCAR_CAPTURE_DIR>/<name>.png, when
// that folder is set. prep, if any, is a script run first to frame the shot:
// it dismisses one-time banners, or scrolls to what the shot is about.
func captureShot(t *testing.T, ctx context.Context, name string, prep ...string) {
	t.Helper()
	dir := os.Getenv("HANDCAR_CAPTURE_DIR")
	if dir == "" {
		return
	}
	for _, js := range prep {
		if err := chromedp.Run(ctx, chromedp.Evaluate(js, nil), chromedp.Sleep(400*time.Millisecond)); err != nil {
			t.Fatalf("frame %s: %v", name, err)
		}
	}
	var png []byte
	if err := chromedp.Run(ctx, chromedp.Sleep(500*time.Millisecond), chromedp.CaptureScreenshot(&png)); err != nil {
		t.Fatalf("capture %s: %v", name, err)
	}
	if err := os.WriteFile(filepath.Join(dir, name+".png"), png, 0o644); err != nil {
		t.Fatal(err)
	}
}

// captureTimeline saves the run page's own timeline, the page every review's
// header links to, as <HANDCAR_CAPTURE_DIR>/<name>.png. pageURL is any address
// on the run's page that the browser already holds the cookie for. It opens a
// tab of its own, so the review under test stays as it was.
func captureTimeline(t *testing.T, ctx context.Context, pageURL, name string) {
	t.Helper()
	if os.Getenv("HANDCAR_CAPTURE_DIR") == "" {
		return
	}
	u, err := url.Parse(pageURL)
	if err != nil {
		t.Fatal(err)
	}
	u.Path, u.RawQuery = "/_run/", ""
	tab, cancel := chromedp.NewContext(ctx)
	defer cancel()
	if err := chromedp.Run(tab, chromedp.EmulateViewport(1200, 800), chromedp.Navigate(u.String()), chromedp.WaitVisible(`ol`, chromedp.ByQuery)); err != nil {
		t.Fatalf("open the run's timeline for %s: %v", name, err)
	}
	captureShot(t, tab, name)
}

// TestCapture_PullRequestReview: someone else's pull request, its GitHub
// review comments brought in with `handcar import`, read on one page. Only
// when capturing.
func TestCapture_PullRequestReview(t *testing.T) {
	if os.Getenv("HANDCAR_CAPTURE_DIR") == "" {
		t.Skip("set HANDCAR_CAPTURE_DIR to capture")
	}
	dir := t.TempDir()
	runCmd(t, dir, "git", "init", "-q", "-b", "main")
	runCmd(t, dir, "git", "config", "user.email", "test@example.com")
	runCmd(t, dir, "git", "config", "user.name", "Test")
	runCmd(t, dir, "git", "config", "commit.gpgsign", "false")
	mustWrite(t, dir, "session.go", "package auth\n\nfunc Refresh(t Token) (Token, error) {\n\treturn exchange(t)\n}\n")
	runCmd(t, dir, "git", "add", "-A")
	runCmd(t, dir, "git", "commit", "-q", "-m", "seed")
	mustWrite(t, dir, "session.go", "package auth\n\nimport \"time\"\n\n// Refresh exchanges t for a new token, retrying once after a short wait.\nfunc Refresh(t Token) (Token, error) {\n\tnext, err := exchange(t)\n\tif err != nil {\n\t\ttime.Sleep(200 * time.Millisecond)\n\t\tnext, err = exchange(t)\n\t}\n\treturn next, err\n}\n")

	p := bootChromeAgainstRepo(t, dir, 1200, 800, "--agent")
	p.waitReady()
	runImportCmd(t, p, `[
		{"remote_id":"101","source":"GitHub","author":"maya","url":"https://github.com/acme/app/pull/412#discussion_r101","file":"session.go","quote":"\t\ttime.Sleep(200 * time.Millisecond)","body":"A fixed sleep in the request path? Backoff with jitter would be safer."},
		{"remote_id":"102","source":"GitHub","author":"dev-lee","url":"https://github.com/acme/app/pull/412#discussion_r102","file":"session.go","quote":"\treturn next, err","body":"If both attempts fail, which error do we return? The first one is usually the useful one."}
	]`)
	p.clickFile("session.go")
	waitJSTrue(t, p.ctx, `document.querySelectorAll('.source-badge').length === 2`, 10*time.Second, "the two GitHub comments show")
	if got := textOf(t, p, `.source-badge a`); !strings.Contains(got, "GitHub") {
		t.Fatalf("badge %q", got)
	}
	captureShot(t, p.ctx, "pr-review")
}
