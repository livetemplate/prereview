//go:build browser

package e2e

import (
	"strings"
	"testing"

	"github.com/chromedp/chromedp"
)

// The review's short name (--name) is the toolbar's first item on a desktop
// and starts the tab's title; a phone has it in the title only.
func TestE2E_SessionName(t *testing.T) {
	p := bootChromeAgainstPrereview(t, 1280, 900, "--agent", "--name", "handcar")
	diag := captureDiag(t, p)
	p.waitReadyAt(1280, 900)
	got := evalStr(t, p, `(() => {
		const s = document.querySelector('header.bar .tb-session');
		if (!s || !s.checkVisibility()) return 'hidden';
		const r = s.getBoundingClientRect();
		const before = [...document.querySelectorAll('header.bar button')].filter(b => b.checkVisibility() && b.getBoundingClientRect().left < r.right).length;
		return s.textContent.trim() + (before === 0 && s.scrollWidth <= s.clientWidth ? ' first' : ' not first or cut') })()`)
	if got != "handcar first" {
		t.Errorf("desktop toolbar name = %q, want it first%s", got, diag())
	}
	if title := evalStr(t, p, `document.title`); !strings.HasPrefix(title, "handcar · prereview") {
		t.Errorf("tab title = %q%s", title, diag())
	}
	if err := chromedp.Run(p.ctx, chromedp.EmulateViewport(390, 844)); err != nil {
		t.Fatal(err)
	}
	waitJSDiag(t, p, `!document.querySelector('header.bar .tb-session').checkVisibility()`, "the name hides on a phone", diag)
}
