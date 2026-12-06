//go:build browser

package e2e

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/cdproto/network"
	cdpruntime "github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"
)

// TestE2E_QueuePanelFitsMobileViewport is the regression guard for the reported
// bug "queue pane is trimmed on the left on mobile" (IMG_3941): the Queue
// dropdown, anchored right:0 to its trigger, was pushed off the left edge of a
// phone viewport because the trigger is inset from the viewport's right edge by
// the ⋮ overflow button — so a 22rem panel's left edge landed at a negative x
// and body{overflow-x:hidden} clipped the leading text ("Queued"→"eued",
// "QUEUED" badge→"EUED"). The fix pins .queue-panel to the VIEWPORT on mobile
// (position:fixed, both margins), like .more-menu. This asserts the open panel
// sits fully within the viewport horizontally.
//
// Run with: go test -tags=browser -run QueuePanelFitsMobileViewport ./e2e/...
func TestE2E_QueuePanelFitsMobileViewport(t *testing.T) {
	// Seed a queued comment on a LONG file path before boot. .queue-loc is
	// `flex: 0 0 auto` with no truncation, so a long "<file>:<line>" balloons the
	// panel out to its max-width (100vw − 1rem) — exactly what pushed it off the
	// left edge on the reporter's device (loc "zany-mixing-metcalfe.md:27"). A
	// short loc keeps the panel at its 22rem min-width, which fits and would NOT
	// exercise the bug. This is the deterministic trigger for the clip.
	repo := setupFixtureRepo(t)
	// The long-path file must actually EXIST in the repo. Since #171 a comment whose file is
	// gone is swept to outdated, and since #171's scope switch the queue shows the SELECTED
	// file's work — so a comment on a phantom file gave the panel nothing to measure. (Since
	// #203 an outdated comment renders as a "blocked" row rather than vanishing, but its file
	// still isn't selectable, so it would still never open.) Give it a real file, long enough
	// to carry line 27, and select it below.
	longPath := "notes/zany-mixing-metcalfe-configuration-details.md"
	if err := os.MkdirAll(filepath.Join(repo, "notes"), 0o755); err != nil {
		t.Fatal(err)
	}
	var doc strings.Builder
	doc.WriteString("# Zany mixing\n\n")
	for i := 3; i <= 40; i++ {
		fmt.Fprintf(&doc, "line %d of the configuration details\n", i)
	}
	if err := os.WriteFile(filepath.Join(repo, longPath), []byte(doc.String()), 0o644); err != nil {
		t.Fatal(err)
	}

	pdir := filepath.Join(repo, ".prereview")
	if err := os.MkdirAll(pdir, 0o755); err != nil {
		t.Fatal(err)
	}
	seed := "id,file,from_line,to_line,side,body,created_at,resolved,anchor,anchor_status,kind,area,url\n" +
		"q1,notes/zany-mixing-metcalfe-configuration-details.md,27,27,,please revise this line,2026-07-05T12:00:00Z,false,,,line,,\n"
	if err := os.WriteFile(filepath.Join(pdir, "comments.csv"), []byte(seed), 0o644); err != nil {
		t.Fatal(err)
	}

	// A narrow phone viewport is the whole point — 375×812 ≈ the iPhone that
	// produced the bug report (IMG_3941: 1125px physical / 3× = 375 CSS px).
	p := bootChromeAgainstRepo(t, repo, 400, 900, "--agent")

	var consoleLines []string
	chromedp.ListenTarget(p.ctx, func(ev any) {
		if e, ok := ev.(*cdpruntime.EventConsoleAPICalled); ok {
			consoleLines = append(consoleLines, string(e.Type))
		}
	})
	diag := func() string {
		var html string
		_ = chromedp.Run(p.ctx, chromedp.OuterHTML(`body`, &html, chromedp.ByQuery))
		return fmt.Sprintf("\n--- server ---\n%s\n--- console ---\n%s\n--- html ---\n%s",
			p.stderr.String(), strings.Join(consoleLines, "\n"), html)
	}

	// Force the mobile emulated viewport (headless otherwise pins 800×600
	// regardless of window size) and load the page.
	p.waitReadyAt(375, 812)
	// The queue shows the SELECTED file's work (#171), so select the file the queued comment
	// is on — otherwise the panel opens empty and there is no long .queue-loc to measure.
	p.clickFile(longPath)

	// Open the Queue dropdown and measure the panel against the viewport.
	var rect struct {
		Left, Right, Width, VW float64
	}
	if err := chromedp.Run(p.ctx,
		chromedp.WaitVisible(`.queue-dropdown .queue-trigger`, chromedp.ByQuery),
		chromedp.Click(`.queue-dropdown .queue-trigger`, chromedp.ByQuery),
		chromedp.WaitVisible(`.queue-panel .queue-row.queue-queued`, chromedp.ByQuery),
		chromedp.Evaluate(`(()=>{
			const r=document.querySelector('.queue-panel').getBoundingClientRect();
			return {Left:r.left,Right:r.right,Width:r.width,VW:window.innerWidth};
		})()`, &rect),
	); err != nil {
		t.Fatalf("open queue panel: %v%s", err, diag())
	}
	t.Logf("queue panel rect: left=%.1f right=%.1f width=%.1f viewport=%.1f", rect.Left, rect.Right, rect.Width, rect.VW)

	// Optional visual capture (set PREREVIEW_QUEUE_SHOTS=<dir>).
	if dir := os.Getenv("PREREVIEW_QUEUE_SHOTS"); dir != "" {
		var buf []byte
		if err := chromedp.Run(p.ctx, chromedp.FullScreenshot(&buf, 90)); err == nil {
			_ = os.WriteFile(filepath.Join(dir, "queue-panel-mobile.png"), buf, 0o644)
		}
	}

	// The load-bearing assertion: the panel's left edge must not be off-screen
	// (a ~1px rounding slack), and its right edge must stay within the viewport.
	// Pre-fix, Left was strongly negative (the trigger's right-edge inset).
	const slack = 1.0
	if rect.Left < -slack {
		t.Errorf("queue panel clipped on the LEFT: left=%.1f (want >= 0); rect=%+v%s", rect.Left, rect, diag())
	}
	if rect.Right > rect.VW+slack {
		t.Errorf("queue panel overflows on the RIGHT: right=%.1f > viewport %.1f; rect=%+v%s", rect.Right, rect.VW, rect, diag())
	}
	if rect.Width <= 0 {
		t.Errorf("queue panel has no width: %+v%s", rect, diag())
	}
}

// TestE2E_QueuePanelLongQueueScrolls guards the report "with a lot of entries the
// queue dropdown does not scroll, so End session cannot be clicked". A long queue
// used to run the panel off the bottom of the window with End session as its last
// child. The panel now caps its height at the viewport and scrolls, and End session
// sits above the list, so it is on screen the moment the panel opens.
//
// Run with: go test -tags=browser -run QueuePanelLongQueueScrolls ./e2e/...
func TestE2E_QueuePanelLongQueueScrolls(t *testing.T) {
	for _, vp := range []struct {
		name string
		w, h int
	}{
		{"desktop", 1280, 720},
		{"phone", 375, 812},
	} {
		t.Run(vp.name, func(t *testing.T) {
			repo := setupFixtureRepo(t)
			const file = "notes/long-queue.md"
			if err := os.MkdirAll(filepath.Join(repo, "notes"), 0o755); err != nil {
				t.Fatal(err)
			}
			var doc, seed strings.Builder
			doc.WriteString("# Long queue\n\n")
			seed.WriteString("id,file,from_line,to_line,side,body,created_at,resolved,anchor,anchor_status,kind,area,url\n")
			const n = 60
			for i := 3; i < 3+n; i++ {
				fmt.Fprintf(&doc, "line %d of the document\n", i)
				fmt.Fprintf(&seed, "q%d,%s,%d,%d,,please revise line %d,2026-07-05T12:00:00Z,false,,,line,,\n", i, file, i, i, i)
			}
			if err := os.WriteFile(filepath.Join(repo, file), []byte(doc.String()), 0o644); err != nil {
				t.Fatal(err)
			}
			pdir := filepath.Join(repo, ".prereview")
			if err := os.MkdirAll(pdir, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(pdir, "comments.csv"), []byte(seed.String()), 0o644); err != nil {
				t.Fatal(err)
			}

			p := bootChromeAgainstRepo(t, repo, vp.w+25, vp.h+90, "--agent")
			var consoleLines, wsFrames []string
			chromedp.ListenTarget(p.ctx, func(ev any) {
				switch e := ev.(type) {
				case *cdpruntime.EventConsoleAPICalled:
					consoleLines = append(consoleLines, string(e.Type))
				case *network.EventWebSocketFrameReceived:
					wsFrames = append(wsFrames, fmt.Sprintf("recv %d bytes", len(e.Response.PayloadData)))
				case *network.EventWebSocketFrameSent:
					wsFrames = append(wsFrames, "sent "+e.Response.PayloadData)
				}
			})
			diag := func() string {
				var html string
				_ = chromedp.Run(p.ctx, chromedp.OuterHTML(`.queue-dropdown`, &html, chromedp.ByQuery))
				return fmt.Sprintf("\n--- server ---\n%s\n--- console ---\n%s\n--- ws ---\n%s\n--- html ---\n%s",
					p.stderr.String(), strings.Join(consoleLines, "\n"), strings.Join(wsFrames, "\n"), html)
			}

			p.waitReadyAt(vp.w, vp.h)
			p.clickFile(file)

			var m struct {
				Rows                       int
				PanelTop, PanelBottom, VH  float64
				ScrollHeight, ClientHeight float64
				EndBeforeRows, EndOnTop    bool
				ScrolledTo                 float64
				LastRowVisible             bool
			}
			if err := chromedp.Run(p.ctx,
				chromedp.WaitVisible(`.queue-dropdown .queue-trigger`, chromedp.ByQuery),
				chromedp.Click(`.queue-dropdown .queue-trigger`, chromedp.ByQuery),
				chromedp.WaitVisible(`.queue-panel .queue-row.queue-queued`, chromedp.ByQuery),
				chromedp.Evaluate(`(()=>{
					const panel=document.querySelector('.queue-panel');
					const rows=[...panel.querySelectorAll('.queue-row')];
					const end=panel.querySelector('.queue-end-btn');
					const pr=panel.getBoundingClientRect(), er=end.getBoundingClientRect();
					// What a tap at the button's centre actually lands on.
					const hit=document.elementFromPoint(er.left+er.width/2, er.top+er.height/2);
					const out={
						Rows:rows.length, PanelTop:pr.top, PanelBottom:pr.bottom, VH:window.innerHeight,
						ScrollHeight:panel.scrollHeight, ClientHeight:panel.clientHeight,
						EndBeforeRows:!!(end.compareDocumentPosition(rows[0]) & Node.DOCUMENT_POSITION_FOLLOWING),
						EndOnTop:hit===end,
					};
					panel.scrollTop=panel.scrollHeight;
					out.ScrolledTo=panel.scrollTop;
					const lr=rows[rows.length-1].getBoundingClientRect();
					out.LastRowVisible=lr.top>=pr.top && lr.bottom<=window.innerHeight;
					panel.scrollTop=0;
					return out;
				})()`, &m),
			); err != nil {
				t.Fatalf("open queue panel: %v%s", err, diag())
			}
			t.Logf("%+v", m)

			if dir := os.Getenv("PREREVIEW_QUEUE_SHOTS"); dir != "" {
				var buf []byte
				if err := chromedp.Run(p.ctx, chromedp.CaptureScreenshot(&buf)); err == nil {
					_ = os.WriteFile(filepath.Join(dir, "queue-panel-long-"+vp.name+".png"), buf, 0o644)
				}
			}

			if m.Rows != n {
				t.Fatalf("queue rows = %d, want %d%s", m.Rows, n, diag())
			}
			if m.PanelTop < 0 || m.PanelBottom > m.VH+1 {
				t.Errorf("panel runs off the window: top=%.1f bottom=%.1f viewport height=%.1f", m.PanelTop, m.PanelBottom, m.VH)
			}
			if m.ScrollHeight <= m.ClientHeight || m.ScrolledTo <= 0 {
				t.Errorf("panel does not scroll: scrollHeight=%.0f clientHeight=%.0f scrollTop after scrolling=%.0f", m.ScrollHeight, m.ClientHeight, m.ScrolledTo)
			}
			if !m.LastRowVisible {
				t.Errorf("the last queue row cannot be scrolled into view")
			}
			if !m.EndBeforeRows {
				t.Errorf("End session should sit above the queue rows")
			}
			if !m.EndOnTop {
				t.Errorf("End session is not on screen when the panel opens, so it cannot be clicked")
			}

			// Switching This file / All files changes what the list shows, so the
			// panel has to stay open through the switch, both ways.
			for _, want := range []string{"All files", "This file"} {
				var open bool
				if err := chromedp.Run(p.ctx,
					chromedp.Click(`.queue-scope-btn`, chromedp.ByQuery),
					chromedp.Poll(`document.querySelector('.queue-scope-opt.is-on')?.textContent === `+fmt.Sprintf("%q", want), nil, chromedp.WithPollingTimeout(10*time.Second)),
					chromedp.Evaluate(`(()=>{
						const r=document.querySelector('.queue-panel').getBoundingClientRect();
						return document.querySelector('.queue-dropdown').classList.contains('open') && r.height>0;
					})()`, &open),
				); err != nil {
					t.Fatalf("switch to %s: %v%s", want, err, diag())
				}
				if !open {
					t.Fatalf("the queue panel closed on switching to %s%s", want, diag())
				}
			}

			// The real click: End session opens its confirm dialog. Skipped when the
			// button is off screen, where chromedp would wait for it until the timeout.
			if !m.EndOnTop {
				t.Fatal(diag())
			}
			if err := chromedp.Run(p.ctx,
				chromedp.Click(`.queue-end-btn`, chromedp.ByQuery),
				chromedp.WaitVisible(`#confirm-end-session[open]`, chromedp.ByQuery),
			); err != nil {
				t.Fatalf("click End session: %v%s", err, diag())
			}
			if t.Failed() {
				t.Log(diag())
			}
		})
	}
}
