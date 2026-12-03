//go:build browser

package e2e

import (
	"context"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
)

// TestE2E_TwoPeople (W1 P4): a proxy-header team review with two people, each
// browser behind its own reverse proxy that names them in X-Forwarded-User, as
// oauth2-proxy would. ravi hosts (his settings.yml names ravi@acme.dev as him);
// sara is a teammate. Each sees the other's comment live with the right login,
// a draft stays its author's, prefs stay separate, "Who you are" names each,
// and sara's page offers none of the host's controls.
func TestE2E_TwoPeople(t *testing.T) {
	chromium := findChromium(t)
	binary := prereviewBinary(t)
	repo := setupFixtureRepo(t)
	if err := os.WriteFile(filepath.Join(filepath.Dir(repo), "settings.yml"), []byte("login: ravi\nidentities: [ravi@acme.dev]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Not startPrereview: it passes --host, which a team review refuses.
	ready, store, srv, stderr := launchPrereview(t, binary, repo, drainStdout,
		[]string{"--base", "HEAD", "--port", "0", "--no-update", "--identity", "proxy-header:X-Forwarded-User", repo})
	t.Cleanup(func() { _ = srv.Process.Kill(); _, _ = srv.Process.Wait() })
	if !strings.Contains(stderr.String(), "owner ravi") {
		t.Fatalf("startup didn't name the owner:\n%s", stderr.String())
	}
	target, err := url.Parse(ready)
	if err != nil {
		t.Fatal(err)
	}

	// browser opens the review as user, through a proxy that sets the header
	// (and the Origin prereview expects, as a proxy on --public-url would).
	browser := func(user string) *runningPrereview {
		rp := &httputil.ReverseProxy{Rewrite: func(r *httputil.ProxyRequest) {
			r.SetURL(&url.URL{Scheme: target.Scheme, Host: target.Host})
			r.Out.Host = target.Host
			r.Out.Header.Set("X-Forwarded-User", user)
			if r.In.Header.Get("Origin") != "" {
				r.Out.Header.Set("Origin", target.Scheme+"://"+target.Host)
			}
		}}
		front := httptest.NewServer(rp)
		t.Cleanup(front.Close)
		alloc, allocCancel := chromedp.NewExecAllocator(context.Background(), append(chromedp.DefaultExecAllocatorOptions[:],
			chromedp.ExecPath(chromium), chromedp.Flag("headless", true), chromedp.Flag("disable-gpu", true),
			chromedp.Flag("no-sandbox", true), chromedp.WindowSize(1200, 800))...)
		ctx, cancel := chromedp.NewContext(alloc)
		ctx, timeout := context.WithTimeout(ctx, 2*time.Minute) // a stuck wait fails with diagnostics, not a hang
		t.Cleanup(func() { timeout(); cancel(); allocCancel() })
		return &runningPrereview{t: t, url: front.URL + target.RequestURI(), repo: repo, store: store, binary: binary,
			cmd: srv, stderr: stderr, ctx: ctx, cancel: cancel}
	}
	ravi, sara := browser("ravi@acme.dev"), browser("sara@acme.dev")
	raviDiag, saraDiag := captureDiag(t, ravi), captureDiag(t, sara)
	diag := func() string { return "\n=== ravi ===" + raviDiag() + "\n=== sara ===" + saraDiag() }
	eval := func(p *runningPrereview, js string, out any) {
		t.Helper()
		if err := chromedp.Run(p.ctx, chromedp.Evaluate(js, out)); err != nil {
			t.Fatalf("eval %s: %v%s", js, err, diag())
		}
	}
	waitFor := func(p *runningPrereview, js, what string) {
		t.Helper()
		waitJSTrueDiag(t, p.ctx, js, 10*time.Second, what, diag)
	}
	for _, p := range []*runningPrereview{ravi, sara} {
		p.waitReady()
		p.clickFile("edited.go")
	}

	// Who you are, and the host's controls.
	var raviWho, saraWho string
	var raviLib, saraLib bool
	// On a desktop bar the initials are the right-most control, a round button
	// as tall as the Library button and centred on it, with no Pico chevron.
	var geo struct {
		Chevron        string
		Last           bool
		W, H, LibH, DY float64
	}
	eval(ravi, `(() => {
		const t = document.querySelector('.whoami-trigger').getBoundingClientRect();
		const l = document.querySelector('.library-trigger').getBoundingClientRect();
		const shown = [...document.querySelector('header.bar').children].filter(e => e.getBoundingClientRect().width > 0);
		return {Chevron: getComputedStyle(document.querySelector('.whoami-trigger'), '::after').display,
			Last: shown[shown.length-1].classList.contains('whoami'),
			W: t.width, H: t.height, LibH: l.height, DY: (t.top + t.height/2) - (l.top + l.height/2)};
	})()`, &geo)
	if geo.Chevron != "none" || !geo.Last || geo.W != geo.H || geo.H < geo.LibH-2 || geo.H > geo.LibH+2 || geo.DY < -1 || geo.DY > 1 {
		t.Errorf("initials button: %+v; want the last control, round, as tall as the Library button and centred on it%s", geo, diag())
	}
	eval(ravi, `document.querySelector('.whoami-trigger').title + ' | ' + document.querySelector('.whoami-panel').textContent`, &raviWho)
	eval(sara, `document.querySelector('.whoami-trigger').title + ' | ' + document.querySelector('.whoami-panel').textContent`, &saraWho)
	eval(ravi, `!!document.querySelector('.library-trigger')`, &raviLib)
	eval(sara, `!!document.querySelector('.library-trigger')`, &saraLib)
	if !strings.Contains(raviWho, "Who you are: ravi |") || !strings.Contains(raviWho, "you host this review") || !raviLib {
		t.Errorf("ravi: %q, library %v; want named ravi, the host, with the Library", raviWho, raviLib)
	}
	if !strings.Contains(saraWho, "Who you are: sara@acme.dev") || !strings.Contains(saraWho, "ravi hosts this review") || saraLib {
		t.Errorf("sara: %q, library %v; want named sara@acme.dev, ravi hosting, no Library", saraWho, saraLib)
	}

	// sara comments; ravi sees it live, named, with no Edit or Delete.
	sara.clickLine(3, 3)
	if err := chromedp.Run(sara.ctx,
		chromedp.WaitVisible(`.composer textarea`, chromedp.ByQuery),
		chromedp.SendKeys(`.composer textarea`, "sara thinks this is too friendly", chromedp.ByQuery),
		chromedp.Click(`button[name='addComment']`, chromedp.ByQuery),
		chromedp.WaitVisible(`.inline-comment`, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("sara's comment: %v%s", err, diag())
	}
	waitFor(ravi, `[...document.querySelectorAll('.inline-comment')].some(c => c.textContent.includes('too friendly') && c.querySelector('.comment-author')?.textContent === 'sara@acme.dev')`,
		"ravi never saw sara's comment, named, without a reload")
	var raviCanEdit bool
	eval(ravi, `[...document.querySelectorAll('.inline-comment')].some(c => c.textContent.includes('too friendly') && c.querySelector('button[name=editComment]'))`, &raviCanEdit)
	if raviCanEdit {
		t.Errorf("ravi's page offers Edit on sara's comment%s", diag())
	}

	// ravi replies to it the same way; sara sees ravi's comment named ravi.
	ravi.clickLine(0, 4)
	if err := chromedp.Run(ravi.ctx,
		chromedp.WaitVisible(`.composer textarea`, chromedp.ByQuery),
		chromedp.SendKeys(`.composer textarea`, "ravi agrees", chromedp.ByQuery),
		chromedp.Click(`button[name='addComment']`, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("ravi's comment: %v%s", err, diag())
	}
	waitFor(sara, `[...document.querySelectorAll('.inline-comment')].some(c => c.textContent.includes('ravi agrees') && c.querySelector('.comment-author')?.textContent === 'ravi')`,
		"sara never saw ravi's comment, named ravi")

	// A draft stays its author's: sara leaves text in a composer and switches
	// file, which keeps it as a draft. Line 5: clicking line 4, under ravi's
	// comment, opens a reply instead.
	sara.clickLine(5, 5)
	if err := chromedp.Run(sara.ctx,
		chromedp.WaitVisible(`.composer textarea`, chromedp.ByQuery),
		chromedp.SendKeys(`.composer textarea`, "sara's private draft", chromedp.ByQuery),
		chromedp.Sleep(800*time.Millisecond), // the draft autosave is debounced
	); err != nil {
		t.Fatalf("sara's draft: %v%s", err, diag())
	}
	sara.clickFile("fresh.go")
	deadline := time.Now().Add(5 * time.Second)
	for !strings.Contains(readFileString(filepath.Join(store, "comments.csv")), "private draft") {
		if time.Now().After(deadline) {
			t.Fatalf("sara's draft never reached comments.csv%s", diag())
		}
		time.Sleep(100 * time.Millisecond)
	}
	var raviSeesDraft bool
	if err := chromedp.Run(ravi.ctx, chromedp.Reload(), chromedp.WaitVisible(`#files-drawer button.file-btn`, chromedp.ByQuery)); err != nil {
		t.Fatalf("ravi reload: %v%s", err, diag())
	}
	ravi.clickFile("edited.go")
	eval(ravi, `document.body.textContent.includes("private draft")`, &raviSeesDraft)
	if raviSeesDraft {
		t.Errorf("ravi sees sara's draft%s", diag())
	}

	// On a phone the initials leave the bar for the ⋮ menu.
	var phone struct {
		BarShown bool
		Panel    string
	}
	if err := chromedp.Run(sara.ctx, chromedp.EmulateViewport(390, 844),
		chromedp.Click(`button.more-trigger`, chromedp.ByQuery),
		chromedp.WaitVisible(`.more-menu .menu-whoami summary`, chromedp.ByQuery),
		chromedp.Click(`.more-menu .menu-whoami summary`, chromedp.ByQuery),
		chromedp.WaitVisible(`.menu-whoami-panel`, chromedp.ByQuery),
		chromedp.Evaluate(`({BarShown: document.querySelector('header.bar .whoami').getBoundingClientRect().width > 0,
			Panel: document.querySelector('.menu-whoami').textContent})`, &phone),
		chromedp.Click(`button.more-trigger`, chromedp.ByQuery),
		chromedp.EmulateViewport(1200, 800),
	); err != nil {
		t.Fatalf("phone menu: %v%s", err, diag())
	}
	if phone.BarShown || !strings.Contains(phone.Panel, "Who you are: sara@acme.dev") || !strings.Contains(phone.Panel, "ravi hosts this review") {
		t.Errorf("phone: bar button shown %v, menu %q; want it only in the menu, naming sara", phone.BarShown, phone.Panel)
	}

	// Prefs stay separate: sara switches the mode; ravi's page doesn't follow.
	var before, saraMode, raviMode string
	eval(ravi, `document.querySelector('.theme-root').getAttribute('data-mode') || ''`, &before)
	eval(sara, `document.querySelector('button[name="cycleTheme"]').click()`, nil)
	waitFor(sara, `(document.querySelector('.theme-root').getAttribute('data-mode') || '') !== `+jsStr(before), "sara's mode didn't change")
	eval(sara, `document.querySelector('.theme-root').getAttribute('data-mode') || ''`, &saraMode)
	if err := chromedp.Run(ravi.ctx, chromedp.Reload(), chromedp.WaitVisible(`#files-drawer button.file-btn`, chromedp.ByQuery)); err != nil {
		t.Fatalf("ravi reload: %v%s", err, diag())
	}
	eval(ravi, `document.querySelector('.theme-root').getAttribute('data-mode') || ''`, &raviMode)
	if raviMode != before {
		t.Errorf("ravi's mode went from %q to %q when sara chose %q%s", before, raviMode, saraMode, diag())
	}
}

// readFileString is path's content, "" when it can't be read.
func readFileString(path string) string {
	b, _ := os.ReadFile(path)
	return string(b)
}
