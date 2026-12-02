//go:build browser

package e2e

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
)

// TestE2E_AnnotatePhoneBar: on a phone, a file's Annotate is on the bar (the
// file header's controls are hidden there), not in the ⋯ menu. It stays in
// place on every file, disabled where it can't act, and arms on an image. A
// desktop keeps it on the file header only.
func TestE2E_AnnotatePhoneBar(t *testing.T) {
	repo := setupFixtureRepo(t)
	png, err := os.ReadFile(filepath.Join("testdata", "areacomments", "diagram.png"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "diagram.png"), png, 0o644); err != nil {
		t.Fatal(err)
	}
	p := bootChromeAgainstRepo(t, repo, 375, 812)
	diag := captureDiag(t, p)
	ctx, cancel := context.WithTimeout(p.ctx, 90*time.Second) // a stuck wait fails with diagnostics
	defer cancel()
	p.ctx = ctx
	p.waitReadyAt(375, 812)

	// bar reports the bar's Annotate: missing, hidden, disabled or enabled.
	const bar = `(()=>{const b=document.querySelector('header.bar .tb-file-annotate button');if(!b)return 'missing';if(!b.checkVisibility())return 'hidden';return b.disabled?'disabled':'enabled'})()`
	const rowH = `document.querySelector('header.bar').offsetHeight`

	p.clickFile("edited.go")
	if got := evalStr(t, p, bar); got != "disabled" {
		t.Errorf("Go file: bar Annotate %s, want disabled%s", got, diag())
	}
	if evalInt(t, p, `document.querySelector('.more-menu [name="toggleRegionSelect"]') ? 1 : 0`) == 1 {
		t.Errorf("Annotate is still in the ⋯ menu%s", diag())
	}

	p.clickFile("diagram.png")
	if err := chromedp.Run(p.ctx, chromedp.WaitVisible(`.binary-image img`, chromedp.ByQuery)); err != nil {
		t.Fatalf("image: %v%s", err, diag())
	}
	if got := evalStr(t, p, bar); got != "enabled" {
		t.Errorf("image: bar Annotate %s, want enabled%s", got, diag())
	}
	if h := evalInt(t, p, rowH); h > 70 {
		t.Errorf("the phone bar wrapped: %dpx tall%s", h, diag())
	}
	if err := chromedp.Run(p.ctx,
		chromedp.Evaluate(`document.querySelector('header.bar .tb-file-annotate button').click()`, nil),
		chromedp.WaitVisible(`.image-with-areas.is-armed`, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("tapping the bar's Annotate didn't arm the image: %v%s", err, diag())
	}

	// A desktop has it on the file header, not the bar.
	if err := chromedp.Run(p.ctx, chromedp.EmulateViewport(1200, 800), chromedp.Sleep(300*time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	if got := evalStr(t, p, bar); got != "hidden" {
		t.Errorf("desktop: bar Annotate %s, want hidden%s", got, diag())
	}
	if evalInt(t, p, `document.querySelector('.file-head-view .region-toggle button').checkVisibility() ? 1 : 0`) != 1 {
		t.Errorf("desktop: the file header's Annotate isn't shown%s", diag())
	}
}
