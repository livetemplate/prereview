//go:build browser

package e2e

import (
	"strings"
	"testing"

	"github.com/chromedp/chromedp"
)

// TestE2E_PhoneBarNeverCoversHeader: on a phone the file header is one row
// of the file's actions as icons, with no name, and only the open-items bar sticks; the
// header scrolls away with the file. When the two-row header stuck too, the
// bar slid over it and the two swapped places as you scrolled (v0.38).
func TestE2E_PhoneBarNeverCoversHeader(t *testing.T) {
	p := bootChromeAgainstPrereview(t, 390, 844)
	diag := captureDiag(t, p)
	p.waitReadyAt(390, 844)
	p.clickFile("edited.go")
	addLineComment(t, p, 0, 1, "a comment so the bar shows")
	waitNavLabel(t, p, "1 open", "the bar", diag)

	// One row of actions, no name (the file list names the open file), and
	// nothing runs off the screen.
	var row string
	rowJS := `(() => {
	  const name = document.querySelector('header.file-head .file-head-name');
	  const acts = document.querySelector('header.file-head .file-head-actions').getBoundingClientRect();
	  const head = document.querySelector('header.file-head').getBoundingClientRect();
	  const out = [];
	  if (name && name.getBoundingClientRect().width > 0) out.push('the header shows the file name');
	  if (acts.right > innerWidth + 0.5) out.push('actions end at ' + Math.round(acts.right) + ' past the ' + innerWidth + 'px screen');
	  if (head.height > 56) out.push('header is ' + Math.round(head.height) + 'px tall');
	  return out.join('\n');
	})()`
	if err := chromedp.Run(p.ctx, chromedp.Evaluate(rowJS, &row)); err != nil {
		t.Fatalf("measure row: %v%s", err, diag())
	}
	if row != "" {
		t.Errorf("the phone file header isn't one row of actions:\n%s%s", row, diag())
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

// phoneToastProblemsJS measures a shown toast on a phone: it must sit on the
// screen and clear the file header's actions, the bottom prompts and the
// footer. It then adds a stand-in Undo bar at the bottom of the viewer and
// checks the toast rises above it. One evaluation, so a 3s flash is still up.
const phoneToastProblemsJS = `(() => {
  const out = [];
  const hits = (a, b) => a.left < b.right && b.left < a.right && a.top < b.bottom && b.top < a.bottom;
  const check = (label) => {
    const t = document.querySelector('.toast.flash-toast');
    if (!t) { out.push(label + ': no flash toast'); return; }
    const r = t.getBoundingClientRect();
    if (r.top < 0 || r.bottom > innerHeight || r.left < 0 || r.right > innerWidth) out.push(label + ': toast off screen');
    const others = [...document.querySelectorAll('header.file-head .file-head-actions button, main.viewer > .undo-toast, main.viewer > .reanchor-prompt, footer')];
    for (const o of others) {
      const b = o.getBoundingClientRect();
      if (b.width && b.height && hits(r, b)) out.push(label + ': toast ' + Math.round(r.top) + '..' + Math.round(r.bottom) + ' covers ' + (o.className || o.tagName) + ' ' + Math.round(b.top) + '..' + Math.round(b.bottom));
    }
  };
  check('alone');
  const bar = document.createElement('div');
  bar.className = 'undo-toast';
  bar.innerHTML = '<span>Resolved 2 comments</span><span class="toast-actions"><button>Undo</button></span>';
  document.querySelector('main.viewer').appendChild(bar);
  check('with an Undo bar');
  bar.remove();
  return out.join('\n');
})()`
