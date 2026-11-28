//go:build browser

package e2e

import (
	"strings"
	"testing"

	"github.com/chromedp/chromedp"
)

// TestE2E_PhoneBarNeverCoversHeader: on a phone only the open-items bar
// sticks; the two-row file header scrolls away with the file. When the
// header stuck too, the one-row bar slid over it and left the actions row
// half covered (the README phone shot showed it through v0.39).
func TestE2E_PhoneBarNeverCoversHeader(t *testing.T) {
	p := bootChromeAgainstPrereview(t, 390, 844)
	diag := captureDiag(t, p)
	p.waitReadyAt(390, 844)
	p.clickFile("edited.go")
	addLineComment(t, p, 0, 1, "a comment so the bar shows")
	waitNavLabel(t, p, "1 open", "the bar", diag)

	// The fixture file is short; pad the article so the viewer can scroll.
	var problems string
	js := `(() => {
	  const sc = document.querySelector('main.viewer');
	  const pad = document.createElement('div'); pad.style.height = '3000px';
	  document.querySelector('main.viewer > article').appendChild(pad);
	  const out = [];
	  for (const y of [0, 10, 20, 40, 60, 100, 400]) {
	    sc.scrollTop = y;
	    const bar = document.querySelector('.ann-nav').getBoundingClientRect();
	    const head = document.querySelector('header.file-head').getBoundingClientRect();
	    if (head.bottom > bar.top + 0.5) out.push('scrollTop ' + y + ': header ' + Math.round(head.top) + '..' + Math.round(head.bottom) + ' runs under the bar at ' + Math.round(bar.top));
	  }
	  pad.remove();
	  return out.join('\n');
	})()`
	if err := chromedp.Run(p.ctx, chromedp.Evaluate(js, &problems)); err != nil {
		t.Fatalf("measure: %v%s", err, diag())
	}
	if strings.TrimSpace(problems) != "" {
		t.Errorf("the bar covers the file header on a phone:\n%s%s", problems, diag())
	}
}
