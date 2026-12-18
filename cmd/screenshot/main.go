// Screenshot dev helper. Connects to a running handcar server and captures
// PNGs at iPhone and laptop viewports so visual bugs can be checked without
// asking the user to refresh and screenshot.
//
// Usage:
//
//	go run ./cmd/screenshot --url http://127.0.0.1:8765 --out /tmp/handcar
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/chromedp/cdproto/input"
	"github.com/chromedp/chromedp"

	"github.com/livetemplate/handcar/internal/library"
)

func main() {
	url := flag.String("url", "http://127.0.0.1:8765", "running handcar URL")
	outDir := flag.String("out", "/tmp/handcar-shots", "directory to write PNGs")
	debug := flag.Bool("debug", false, "also dump hamburger HTML + computed style to stdout")
	readme := flag.Bool("readme", false, "capture the curated README screenshot set (needs a demo-repo server; see `make screenshots`)")
	gifFlow := flag.String("gif", "", "capture a single animated GIF flow (markdown, external, …); needs a demo-repo server")
	repo := flag.String("repo", "", "demo repo working tree, for flows that edit its files")
	bin := flag.String("bin", "", "handcar binary, for flows that drive agent-side subcommands (status/reply) — versions/thread")
	timeline := flag.Bool("timeline", false, "write run-timeline.gif in --out from the run captures there (see `make shots`); no browser")
	hero := flag.Bool("hero", false, "write hero.gif in --out from the scene GIFs there (see `make gifs`); no browser")
	dump := flag.String("dump", "", "decode this GIF's frames to PNGs in --out, then exit (no browser)")
	skipFirstLaunch := flag.Bool("skip-first-launch", false, "answer the first-launch offer (Not now) in $HANDCAR_LIBRARY_DIR, then exit (no browser)")
	flag.Parse()
	defer exitOnFailure()

	// The capture's library is fresh, so a later demo server would find an
	// earlier one's review in the shared session list and show "Learn from your
	// past reviews" in every frame. The answer is what Not now writes.
	if *skipFirstLaunch {
		if err := library.MarkBootstrapped(library.Dir(), "dismissed"); err != nil {
			log.Fatalf("skip first launch: %v", err)
		}
		return
	}

	if *timeline {
		runTimeline(*outDir)
		return
	}
	if *hero {
		runHero(*outDir)
		return
	}
	if *dump != "" {
		if err := dumpGIF(*dump, *outDir); err != nil {
			log.Fatalf("dump: %v", err)
		}
		return
	}

	if err := os.MkdirAll(*outDir, 0o755); err != nil {
		log.Fatalf("mkdir: %v", err)
	}

	chromium := findChromium()
	if chromium == "" {
		log.Fatal("no chromium binary found")
	}

	allocOpts := append(chromedp.DefaultExecAllocatorOptions[:],
		chromedp.ExecPath(chromium),
		chromedp.Flag("headless", true),
		chromedp.Flag("disable-gpu", true),
		chromedp.Flag("no-sandbox", true),
	)
	allocCtx, allocCancel := chromedp.NewExecAllocator(context.Background(), allocOpts...)
	defer allocCancel()

	if *readme {
		runReadmeShots(allocCtx, *url, *outDir)
		return
	}

	if *gifFlow != "" {
		runGif(allocCtx, *url, *gifFlow, *repo, *bin, *outDir)
		return
	}

	ctx, cancel := chromedp.NewContext(allocCtx)
	defer cancel()

	ctx, tCancel := context.WithTimeout(ctx, 60*time.Second)
	defer tCancel()

	if *debug {
		var dump, dump2 string
		_ = dump2
		if err := chromedp.Run(ctx,
			chromedp.EmulateViewport(375, 812),
			chromedp.Navigate(*url),
			chromedp.WaitVisible(`.hamburger`, chromedp.ByQuery),
			chromedp.Sleep(300*time.Millisecond),
			chromedp.Click(`.hamburger`, chromedp.ByQuery),
			chromedp.Sleep(500*time.Millisecond),
			chromedp.Click(`//button[@name='selectFile' and contains(., 'handcar.tmpl')]`, chromedp.BySearch),
			chromedp.Sleep(700*time.Millisecond),
			chromedp.Evaluate(`(() => {
				const ic = document.querySelector('.inline-comment');
				if (ic) ic.scrollIntoView({block:'center'});
			})()`, nil),
			chromedp.Sleep(300*time.Millisecond),
			chromedp.Evaluate(`(() => {
				const ic = document.querySelector('.inline-comment');
				const actions = ic ? ic.querySelector('.ic-actions') : null;
				return JSON.stringify({
					found_inline_comment: !!ic,
					ic_outer: ic ? ic.outerHTML : null,
					actions_html: actions ? actions.innerHTML.slice(0, 500) : null,
				}, null, 2);
			})()`, &dump),
		); err != nil {
			log.Fatalf("debug fail: %v", err)
		}
		fmt.Println("=== X CLOSE ===")
		fmt.Println(dump)
		fmt.Println("=== BACKDROP CLICK ===")
		fmt.Println(dump2)
		return
	}

	shots := []struct {
		name  string
		w, h  int
		setup []chromedp.Action
	}{
		{"iphone-closed", 375, 812, nil},
		{"iphone-overflow-menu-closed", 375, 812, nil},
		{"iphone-overflow-menu-open", 375, 812, []chromedp.Action{
			chromedp.Click(`.more-trigger`, chromedp.ByQuery),
			chromedp.Sleep(300 * time.Millisecond),
		}},
		{"iphone-overflow-menu-with-file", 375, 812, []chromedp.Action{
			chromedp.Click(`.hamburger`, chromedp.ByQuery),
			chromedp.Sleep(300 * time.Millisecond),
			chromedp.Click(`(//button[@name='selectFile'])[1]`, chromedp.BySearch),
			chromedp.Sleep(500 * time.Millisecond),
			chromedp.Click(`.more-trigger`, chromedp.ByQuery),
			chromedp.Sleep(300 * time.Millisecond),
		}},
		{"iphone-file-view-on", 375, 812, []chromedp.Action{
			chromedp.Click(`.hamburger`, chromedp.ByQuery),
			chromedp.Sleep(300 * time.Millisecond),
			chromedp.Click(`(//button[@name='selectFile'])[1]`, chromedp.BySearch),
			chromedp.Sleep(500 * time.Millisecond),
			chromedp.Click(`.more-trigger`, chromedp.ByQuery),
			chromedp.Sleep(300 * time.Millisecond),
			chromedp.Click(`.more-menu button[name='toggleFileView']`, chromedp.ByQuery),
			chromedp.Sleep(500 * time.Millisecond),
		}},
		{"iphone-drawer-open", 375, 812, []chromedp.Action{
			chromedp.Click(`.hamburger`, chromedp.ByQuery),
			chromedp.Sleep(400 * time.Millisecond),
		}},
		{"iphone-composer-typing", 375, 812, []chromedp.Action{
			chromedp.Click(`.hamburger`, chromedp.ByQuery),
			chromedp.Sleep(400 * time.Millisecond),
			chromedp.Click(`(//button[@name='selectFile'])[5]`, chromedp.BySearch),
			chromedp.Sleep(500 * time.Millisecond),
			// pick a line so the composer appears
			chromedp.Evaluate(`(() => {
				const b = document.querySelector('.code button.line');
				if (b) b.click();
			})()`, nil),
			chromedp.Sleep(400 * time.Millisecond),
			chromedp.SendKeys(`.composer textarea`, "test comment", chromedp.ByQuery),
			chromedp.Sleep(200 * time.Millisecond),
			// scroll composer into view
			scrollTo(`.composer`),
			chromedp.Sleep(200 * time.Millisecond),
		}},
		{"iphone-drawer-with-selection", 375, 812, []chromedp.Action{
			chromedp.Click(`.hamburger`, chromedp.ByQuery),
			chromedp.Sleep(400 * time.Millisecond),
			// pick csv/writer.go (index 5) so it auto-closes
			chromedp.Click(`(//button[@name='selectFile'])[5]`, chromedp.BySearch),
			chromedp.Sleep(700 * time.Millisecond),
			// reopen drawer — now csv/writer.go should show the selected highlight
			chromedp.Click(`.hamburger`, chromedp.ByQuery),
			chromedp.Sleep(700 * time.Millisecond),
			chromedp.Evaluate(`document.querySelector('#files-drawer').scrollTop = 0`, nil),
			chromedp.Sleep(200 * time.Millisecond),
		}},
		{"iphone-after-file-pick", 375, 812, []chromedp.Action{
			chromedp.Click(`.hamburger`, chromedp.ByQuery),
			chromedp.Sleep(200 * time.Millisecond),
			chromedp.WaitVisible(`#files-drawer button.file-btn`, chromedp.ByQuery),
			chromedp.Click(`(//button[@name='selectFile'])[7]`, chromedp.BySearch),
			chromedp.Sleep(400 * time.Millisecond),
		}},
		{"iphone-sticky-gutter", 375, 812, []chromedp.Action{
			chromedp.Click(`.hamburger`, chromedp.ByQuery),
			chromedp.Sleep(200 * time.Millisecond),
			chromedp.Click(`(//button[@name='selectFile'])[7]`, chromedp.BySearch),
			chromedp.Sleep(400 * time.Millisecond),
			// Scroll the .code container horizontally by 200px so the gutter
			// must stay sticky on the left.
			chromedp.Evaluate(`document.querySelector('.code').scrollLeft = 200`, nil),
			chromedp.Sleep(300 * time.Millisecond),
		}},
		{"iphone-resumed-comment", 375, 812, []chromedp.Action{
			chromedp.Click(`.hamburger`, chromedp.ByQuery),
			chromedp.Sleep(200 * time.Millisecond),
			// csv/writer.go is at index 5
			chromedp.Click(`(//button[@name='selectFile'])[5]`, chromedp.BySearch),
			chromedp.Sleep(400 * time.Millisecond),
			// scroll to whatever inline comment exists
			chromedp.Evaluate(`(() => { const c = document.querySelectorAll('.inline-comment'); if (c.length) c[0].scrollIntoView({block:'center'}); })()`, nil),
			chromedp.Sleep(200 * time.Millisecond),
		}},
		{"laptop", 1280, 800, nil},
		{"laptop-file-selected", 1280, 800, []chromedp.Action{
			chromedp.Click(`(//button[@name='selectFile'])[1]`, chromedp.BySearch),
			chromedp.Sleep(500 * time.Millisecond),
		}},
		{"laptop-unchanged-file", 1280, 800, []chromedp.Action{
			// Pick a file without a diff status (no [M]/[A] badge). The
			// drawer is sorted alphabetically, so we filter to "history" — a
			// known-unchanged file in the handcar repo's working tree.
			chromedp.SendKeys(`#files-drawer input[name='filter']`, "history", chromedp.ByQuery),
			chromedp.Sleep(400 * time.Millisecond),
			chromedp.Click(`(//button[@name='selectFile'])[1]`, chromedp.BySearch),
			chromedp.Sleep(500 * time.Millisecond),
		}},
		{"laptop-file-view-on", 1280, 800, []chromedp.Action{
			chromedp.Click(`(//button[@name='selectFile'])[1]`, chromedp.BySearch),
			chromedp.Sleep(400 * time.Millisecond),
			chromedp.Click(`header.file-head button[name='toggleFileView']`, chromedp.ByQuery),
			chromedp.Sleep(400 * time.Millisecond),
		}},
		{"laptop-composer-typing", 1280, 800, []chromedp.Action{
			chromedp.Click(`(//button[@name='selectFile'])[1]`, chromedp.BySearch),
			chromedp.Sleep(400 * time.Millisecond),
			chromedp.Evaluate(`(() => {
				const b = document.querySelector('.code button.line');
				if (b) b.click();
			})()`, nil),
			chromedp.Sleep(300 * time.Millisecond),
			chromedp.SendKeys(`.composer textarea`, "this could be simpler", chromedp.ByQuery),
			chromedp.Sleep(200 * time.Millisecond),
		}},
		{"laptop-base-picker-error", 1280, 800, []chromedp.Action{
			chromedp.Click(`.base-custom summary`, chromedp.ByQuery),
			chromedp.SendKeys(`#base-custom-input`, "definitely-not-a-ref", chromedp.ByQuery),
			chromedp.Click(`.base-custom button[name='setBase']`, chromedp.ByQuery),
			chromedp.Sleep(400 * time.Millisecond),
		}},
		{"laptop-base-picker-head1", 1280, 800, []chromedp.Action{
			chromedp.Evaluate(`(() => {
				const s = document.querySelector('#base-input');
				s.value = "HEAD~1";
				s.dispatchEvent(new Event("change", {bubbles: true}));
			})()`, nil),
			chromedp.Sleep(500 * time.Millisecond),
		}},
		{"laptop-all-comments-view", 1280, 800, []chromedp.Action{
			// Open the inline comments-pill (only renders when there are
			// existing comments — the repo's handcar.tmpl has a real one).
			chromedp.Sleep(400 * time.Millisecond),
			clickJS(`.toolbar-inline button[name="toggleCommentList"]`),
			chromedp.Sleep(500 * time.Millisecond),
		}},
		// NOTE: mutating scenarios (clicking Done, adding comments, opening
		// delete dialog) are intentionally omitted — they overwrite the live
		// repo's .handcar/comments.csv. Enable them only against a throwaway
		// test repo.
	}

	for _, s := range shots {
		// Fresh chromedp context per scenario — prevents stale CSS or DOM
		// state from one scenario bleeding into the next.
		shotCtx, shotCancel := chromedp.NewContext(allocCtx)
		shotCtx, shotTCancel := context.WithTimeout(shotCtx, 30*time.Second)

		actions := []chromedp.Action{
			chromedp.EmulateViewport(int64(s.w), int64(s.h)),
			chromedp.Navigate(*url),
			chromedp.WaitVisible(`#files-drawer`, chromedp.ByQuery),
			chromedp.Sleep(300 * time.Millisecond),
		}
		actions = append(actions, s.setup...)

		var buf []byte
		actions = append(actions, chromedp.CaptureScreenshot(&buf))

		if err := chromedp.Run(shotCtx, actions...); err != nil {
			fail("[%s] failed: %v", s.name, err)
			shotTCancel()
			shotCancel()
			continue
		}
		path := filepath.Join(*outDir, s.name+".png")
		if err := os.WriteFile(path, buf, 0o644); err != nil {
			fail("[%s] write: %v", s.name, err)
		} else {
			fmt.Printf("wrote %s (%d bytes)\n", path, len(buf))
		}
		shotTCancel()
		shotCancel()
	}
}

// ===== README screenshot set =================================================
//
// Captures the curated, captioned shots embedded in README.md against a demo
// repo (see cmd/screenshot/demo-repo.sh + `make screenshots`). Comments are
// created through the real UI — line, file, and image-area — so anchors are
// authentic and nothing shows as "outdated". handcar's deep-link hash
// (`#path`, `#path:Ln-Lm`) drives file/line navigation; clicks/drags handle the
// rest.

const saveBtn = `button.save-btn[name="addComment"]`

func runReadmeShots(allocCtx context.Context, url, outDir string) {
	// 1) Seed the comments the phone shot shows on payment.go: a line comment
	//    and a file comment, made through the real UI.
	seedLineComment(allocCtx, url, "payment.go:L13-L16",
		"Retry loop has no backoff or ctx — a failing gateway gets hammered.")
	seedFileComment(allocCtx, url, "payment.go",
		"Add a package doc comment summarizing the charge → gateway → refund flow.")

	// 2) Capture. review-mobile shows the live composing flow (an unsaved
	//    draft). Every other README image is an animated GIF (`make gifs`).
	shots := []struct {
		name  string
		w, h  int
		frag  string
		setup []chromedp.Action
	}{
		{"review-mobile", 390, 844, "payment.go:L18", []chromedp.Action{
			typeComposer("Surface the gateway's real error here, not a generic string."),
		}},
		{"toolbar", 1280, 560, "payment.go", []chromedp.Action{
			chromedp.WaitVisible(`header.file-head .file-head-view`, chromedp.ByQuery),
			labelGroups(toolbarGroups),
			chromedp.Sleep(200 * time.Millisecond),
		}},
	}
	for _, s := range shots {
		captureShot(allocCtx, url, s.name, s.w, s.h, s.frag, s.setup, outDir)
	}
}

// toolbarGroups are the control groups toolbar.png labels, in reading order.
// labelGroup is one outlined, numbered control group on a labelled shot.
type labelGroup struct{ Sel, Label string }

var toolbarGroups = []labelGroup{
	{`header.bar .search-btn`, "Search the files' names and contents (⌘K)"},
	{`.toolbar-inline .tb-annot`, "Annotations: every comment, suggestion and question in one list"},
	{`.toolbar-inline .tb-views`, "View: Understand (a walkthrough of the change, and a quiz) and Focus"},
	{`.toolbar-inline .tb-nav`, "The previous and next file"},
	{`.toolbar-inline .tb-prefs`, "Settings: colour scheme, light or dark, shortcuts and the guide"},
	{`.library-trigger`, "The Library: your learnings, skills and checks"},
	{`.queue-trigger`, "The Queue: whether your agent is connected, and what it's working on"},
	{`header.file-head .file-head-view`, "This file: Preview or Raw, Diff, Whitespace, Fold, Annotate, Boxes"},
	{`header.file-head .file-head-actions`, "This file: reading, a comment on the whole file, checks and versions"},
}

// labelGroups outlines each group with a numbered box and draws a key of the
// numbers over the code below them. It is drawn into the page for the shot
// only, and fails when a group's element is missing, so a moved control
// breaks `make screenshots` instead of leaving a label on nothing.
func labelGroups(groups []labelGroup) chromedp.Action {
	items, _ := json.Marshal(groups)
	return chromedp.ActionFunc(func(ctx context.Context) error {
		var missing string
		err := chromedp.Run(ctx, chromedp.Evaluate(fmt.Sprintf(`(()=>{
  const groups = %s, ink = '#d33682';
  const layer = document.createElement('div');
  layer.style.cssText = 'position:fixed;inset:0;pointer-events:none;z-index:99999;font:600 14px/1.35 system-ui,sans-serif';
  const key = document.createElement('div');
  key.style.cssText = 'position:absolute;right:24px;bottom:24px;max-width:560px;padding:12px 16px;border-radius:10px;background:#fff;color:#222;border:2px solid '+ink+';box-shadow:0 4px 16px rgba(0,0,0,.18)';
  const badge = n => '<span style="display:inline-flex;align-items:center;justify-content:center;width:22px;height:22px;border-radius:50%%;background:'+ink+';color:#fff;font-size:13px;margin-right:8px;flex:none">'+n+'</span>';
  for (const [i, g] of groups.entries()) {
    const el = document.querySelector(g.Sel);
    if (!el) return g.Sel;
    const r = el.getBoundingClientRect(), n = i + 1;
    const box = document.createElement('div');
    box.style.cssText = 'position:absolute;border:2px solid '+ink+';border-radius:8px;left:'+(r.left-3)+'px;top:'+(r.top-3)+'px;width:'+(r.width+2)+'px;height:'+(r.height+2)+'px';
    box.innerHTML = '<span style="position:absolute;left:-11px;bottom:-11px">'+badge(n)+'</span>';
    layer.append(box);
    const row = document.createElement('div');
    row.style.cssText = 'display:flex;align-items:center;margin:4px 0';
    row.innerHTML = badge(n) + '<span>' + g.Label + '</span>';
    key.append(row);
  }
  layer.append(key);
  document.body.append(layer);
  return '';
})()`, items), &missing))
		if err != nil {
			return err
		}
		if missing != "" {
			return fmt.Errorf("labelGroups: no element for %s", missing)
		}
		return nil
	})
}

func navURL(url, frag string) string {
	if frag == "" {
		return url
	}
	return url + "#" + frag
}

// base navigates to url[#frag] at the given viewport and waits for the
// livetemplate client to connect over WebSocket and apply the hash.
func base(url, frag string, w, h int) []chromedp.Action {
	return []chromedp.Action{
		chromedp.EmulateViewport(int64(w), int64(h)),
		chromedp.Navigate(navURL(url, frag)),
		chromedp.WaitVisible(`#files-drawer`, chromedp.ByQuery),
		chromedp.Sleep(1000 * time.Millisecond),
	}
}

func withCtx(allocCtx context.Context, label string, fn func(context.Context) error) {
	ctx, cancel := chromedp.NewContext(allocCtx)
	defer cancel()
	ctx, tcancel := context.WithTimeout(ctx, 45*time.Second)
	defer tcancel()
	if err := fn(ctx); err != nil {
		fail("[%s] %v", label, err)
	}
}

func seedLineComment(allocCtx context.Context, url, frag, body string) {
	withCtx(allocCtx, "seed-line:"+frag, func(ctx context.Context) error {
		acts := base(url, frag, 1280, 800)
		acts = append(acts,
			chromedp.WaitVisible(`.composer textarea`, chromedp.ByQuery),
			chromedp.SendKeys(`.composer textarea`, body, chromedp.ByQuery),
			chromedp.Sleep(150*time.Millisecond),
			chromedp.Click(saveBtn, chromedp.ByQuery),
			chromedp.Sleep(600*time.Millisecond),
		)
		return chromedp.Run(ctx, acts...)
	})
}

func seedFileComment(allocCtx context.Context, url, frag, body string) {
	withCtx(allocCtx, "seed-file:"+frag, func(ctx context.Context) error {
		acts := base(url, frag, 1280, 800)
		acts = append(acts,
			chromedp.Click(`button[name="openFileComment"]`, chromedp.ByQuery),
			chromedp.WaitVisible(`.composer textarea`, chromedp.ByQuery),
			chromedp.SendKeys(`.composer textarea`, body, chromedp.ByQuery),
			chromedp.Sleep(150*time.Millisecond),
			chromedp.Click(saveBtn, chromedp.ByQuery),
			chromedp.Sleep(600*time.Millisecond),
		)
		return chromedp.Run(ctx, acts...)
	})
}

// mouseDrag presses, glides, and releases the left button — the gesture the
// image area-select directive listens for.
func mouseDrag(ctx context.Context, x1, y1, x2, y2 float64) error {
	if err := input.DispatchMouseEvent(input.MousePressed, x1, y1).
		WithButton(input.Left).WithClickCount(1).Do(ctx); err != nil {
		return err
	}
	const steps = 10
	for i := 1; i <= steps; i++ {
		x := x1 + (x2-x1)*float64(i)/steps
		y := y1 + (y2-y1)*float64(i)/steps
		if err := input.DispatchMouseEvent(input.MouseMoved, x, y).
			WithButton(input.Left).Do(ctx); err != nil {
			return err
		}
		time.Sleep(25 * time.Millisecond)
	}
	return input.DispatchMouseEvent(input.MouseReleased, x2, y2).
		WithButton(input.Left).WithClickCount(1).Do(ctx)
}

func typeComposer(body string) chromedp.Action {
	return chromedp.ActionFunc(func(ctx context.Context) error {
		return chromedp.Run(ctx,
			chromedp.WaitVisible(`.composer textarea`, chromedp.ByQuery),
			chromedp.SendKeys(`.composer textarea`, body, chromedp.ByQuery),
			chromedp.Sleep(250*time.Millisecond),
			scrollTo(`.composer`),
			chromedp.Sleep(150*time.Millisecond),
		)
	})
}

// settled waits until the page has no running animations, so a frame doesn't
// catch a card mid-fade (lvt-fx:animate="fade" on new cards).
func settled() chromedp.Action {
	return chromedp.Poll(`document.getAnimations().every(a => a.playState !== 'running')`, nil,
		chromedp.WithPollingTimeout(5*time.Second))
}

// onNode runs body (with el bound) on the element the JS expression expr
// evaluates to, and fails when it evaluates to nothing. A click or scroll that
// silently does nothing would let a flow capture the wrong state with no error.
func onNode(expr, body string) chromedp.Action {
	return chromedp.ActionFunc(func(ctx context.Context) error {
		var found bool
		js := fmt.Sprintf(`(()=>{const el=(%s);if(!el)return false;%s;return true;})()`, expr, body)
		if err := chromedp.Run(ctx, chromedp.Evaluate(js, &found)); err != nil {
			return err
		}
		if !found {
			return fmt.Errorf("no element for %s", expr)
		}
		return nil
	})
}

// clickWhere clicks the element expr evaluates to.
func clickWhere(expr string) chromedp.Action { return onNode(expr, `el.click()`) }

func query(sel string) string { return fmt.Sprintf(`document.querySelector(%q)`, sel) }

// scrollTo centres the first element matching sel.
func scrollTo(sel string) chromedp.Action {
	return onNode(query(sel), `el.scrollIntoView({block:'center'})`)
}

// clickByText clicks the first element matching sel whose text contains text.
func clickByText(sel, text string) chromedp.Action {
	return clickWhere(fmt.Sprintf(`[...document.querySelectorAll(%q)].find(e=>e.textContent.includes(%q))`, sel, text))
}

// clickJS fires a DOM click on the first element matching sel, visible or not.
func clickJS(sel string) chromedp.Action { return clickWhere(query(sel)) }

// clickIfPresent clicks the first element matching sel when there is one: for
// a control that is shown only sometimes, such as a notice's close button.
func clickIfPresent(sel string) chromedp.Action {
	return chromedp.Evaluate(fmt.Sprintf(`%s?.click()`, query(sel)), nil)
}

// closeMenus closes any toolbar dropdown a DOM click left open: a click on a
// button inside one bubbles to its toggleClass and pops it open.
func closeMenus() chromedp.Action {
	return chromedp.Evaluate(`document.querySelectorAll('.tb-dropdown.open').forEach(d=>d.classList.remove('open'))`, nil)
}

// setTheme clicks the toolbar's scheme and mode buttons until .theme-root
// shows scheme and mode ("" is System). capture-gifs.sh deletes the saved
// prefs before each flow, so a flow's choice doesn't carry into the next.
func setTheme(scheme, mode string) chromedp.Action {
	return chromedp.Tasks{
		cycleUntil("data-scheme", scheme, "cycleScheme"),
		cycleUntil("data-mode", mode, "cycleTheme"),
		closeMenus(),
	}
}

// cycleUntil clicks the toolbar button until .theme-root's attr reads want,
// waiting after each click for the attribute to change.
func cycleUntil(attr, want, button string) chromedp.Action {
	return chromedp.ActionFunc(func(ctx context.Context) error {
		read := fmt.Sprintf(`document.querySelector('.theme-root').getAttribute(%q)||''`, attr)
		for i := 0; ; i++ {
			var got string
			if err := chromedp.Run(ctx, chromedp.Evaluate(read, &got)); err != nil {
				return err
			}
			if got == want {
				return nil
			}
			if i == 4 {
				return fmt.Errorf("setTheme: %s stuck at %q, want %q", attr, got, want)
			}
			if err := chromedp.Run(ctx,
				clickJS(fmt.Sprintf(`header.bar button[name=%q]`, button)),
				chromedp.Poll(fmt.Sprintf(`(%s) !== %q`, read, got), nil, chromedp.WithPollingTimeout(3*time.Second)),
			); err != nil {
				return err
			}
		}
	})
}

// saveComment clicks Save on the open composer and returns the new card's id.
func saveComment(ctx context.Context) string {
	step(ctx, clickJS(saveBtn))
	id := savedCommentID(ctx)
	step(ctx, chromedp.Sleep(300*time.Millisecond))
	return id
}

func captureShot(allocCtx context.Context, url, name string, w, h int, frag string, setup []chromedp.Action, outDir string) {
	start := len(failures)
	withCtx(allocCtx, "shot:"+name, func(ctx context.Context) error {
		acts := base(url, frag, w, h)
		acts = append(acts, setup...)
		var buf []byte
		acts = append(acts, chromedp.CaptureScreenshot(&buf))
		if err := chromedp.Run(ctx, acts...); err != nil {
			return err // nothing written: the old PNG is kept
		}
		return writeImage(filepath.Join(outDir, name+".png"), buf, len(failures)-start)
	})
}

// writeImage replaces path with data, atomically, unless failed steps went
// into it: then the old file is kept, so a broken capture never replaces a
// good image.
func writeImage(path string, data []byte, failed int) error {
	if failed > 0 {
		return fmt.Errorf("%s: not written, %d step(s) failed; the old file is kept", filepath.Base(path), failed)
	}
	if err := library.WriteFileAtomic(path, data, 0o644); err != nil {
		return err
	}
	log.Printf("wrote %s (%d KB)", path, len(data)/1024)
	return nil
}

func findChromium() string {
	for _, c := range []string{
		"/run/current-system/sw/bin/chromium",
		"/usr/bin/chromium",
		"/usr/bin/chromium-browser",
		"/usr/bin/google-chrome",
	} {
		if _, err := os.Stat(c); err == nil {
			return c
		}
	}
	if path, err := exec.LookPath("chromium"); err == nil {
		return path
	}
	return ""
}
