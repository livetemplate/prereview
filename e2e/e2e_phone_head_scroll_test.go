//go:build browser

package e2e

import (
	"strings"
	"testing"

	"github.com/chromedp/chromedp"
)

// TestE2E_PhoneBarNeverCoversHeader: on a phone the file header is one row
// (name, then the actions as icons) and only the open-items bar sticks; the
// header scrolls away with the file. When the two-row header stuck too, the
// bar slid over it and the two swapped places as you scrolled (v0.38).
func TestE2E_PhoneBarNeverCoversHeader(t *testing.T) {
	p := bootChromeAgainstPrereview(t, 390, 844)
	diag := captureDiag(t, p)
	p.waitReadyAt(390, 844)
	p.clickFile("edited.go")
	addLineComment(t, p, 0, 1, "a comment so the bar shows")
	waitNavLabel(t, p, "1 open", "the bar", diag)

	// One row: the name and the actions share it, and nothing runs off the
	// screen. A long path makes the name give way, not the actions.
	var row string
	rowJS := `(() => {
	  const base = document.querySelector('header.file-head .fh-base');
	  base.textContent = 'a-very-long-file-name-that-would-push-everything-off-the-screen.md';
	  const name = document.querySelector('header.file-head .file-head-name').getBoundingClientRect();
	  const acts = document.querySelector('header.file-head .file-head-actions').getBoundingClientRect();
	  const head = document.querySelector('header.file-head').getBoundingClientRect();
	  const out = [];
	  if (Math.abs((name.top + name.bottom) / 2 - (acts.top + acts.bottom) / 2) > 6) out.push('name at ' + Math.round(name.top) + ', actions at ' + Math.round(acts.top) + ': two rows');
	  if (acts.right > innerWidth + 0.5) out.push('actions end at ' + Math.round(acts.right) + ' past the ' + innerWidth + 'px screen');
	  if (name.right > acts.left + 0.5) out.push('name runs under the actions');
	  if (head.height > 56) out.push('header is ' + Math.round(head.height) + 'px tall');
	  return out.join('\n');
	})()`
	if err := chromedp.Run(p.ctx, chromedp.Evaluate(rowJS, &row)); err != nil {
		t.Fatalf("measure row: %v%s", err, diag())
	}
	if row != "" {
		t.Errorf("the phone file header isn't one row:\n%s%s", row, diag())
	}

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
