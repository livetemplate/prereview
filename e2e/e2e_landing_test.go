//go:build browser

package e2e

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"
)

// TestE2E_LandingPage renders site/ as checked in, its img and fonts symlinks
// included, at a phone and a desktop width. Nothing may scroll sideways, every image must load, and the console
// must stay free of errors. The page ships no script, so its hat tabs are radio
// inputs and CSS: each tab must show its own panel and no other.
func TestE2E_LandingPage(t *testing.T) {
	var (
		mu     sync.Mutex
		served []string
	)
	site := http.FileServer(http.Dir("../site"))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		served = append(served, r.URL.Path)
		mu.Unlock()
		site.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)

	chromium := findChromium(t)
	for _, vp := range []struct {
		name string
		w, h int
		dark bool
	}{{"phone", 390, 844, false}, {"desktop", 1280, 900, false}, {"phone-dark", 390, 844, true}} {
		t.Run(vp.name, func(t *testing.T) {
			alloc, cancelAlloc := chromedp.NewExecAllocator(context.Background(), append(chromedp.DefaultExecAllocatorOptions[:],
				chromedp.ExecPath(chromium), chromedp.Flag("headless", true), chromedp.Flag("no-sandbox", true),
				chromedp.WindowSize(vp.w, vp.h))...)
			ctx, cancel := chromedp.NewContext(alloc)
			defer func() { cancel(); cancelAlloc() }()
			ctx, cancelT := context.WithTimeout(ctx, 60*time.Second)
			defer cancelT()

			var console []string
			chromedp.ListenTarget(ctx, func(ev any) {
				switch e := ev.(type) {
				case *runtime.EventConsoleAPICalled:
					var parts []string
					for _, a := range e.Args {
						parts = append(parts, string(a.Value))
					}
					mu.Lock()
					console = append(console, string(e.Type)+": "+strings.Join(parts, " "))
					mu.Unlock()
				case *runtime.EventExceptionThrown:
					mu.Lock()
					console = append(console, "exception: "+e.ExceptionDetails.Text)
					mu.Unlock()
				}
			})
			var html string
			diag := func() string {
				_ = chromedp.Run(ctx, chromedp.OuterHTML("html", &html))
				mu.Lock()
				defer mu.Unlock()
				return fmt.Sprintf("\n--- console ---\n%s\n--- served ---\n%s\n--- html ---\n%.4000s", strings.Join(console, "\n"), strings.Join(served, "\n"), html)
			}

			var (
				overflow  bool
				broken    []string
				h1        string
				fontsDone bool
			)
			if err := chromedp.Run(ctx,
				chromedp.EmulateViewport(int64(vp.w), int64(vp.h)),
				chromedp.ActionFunc(func(ctx context.Context) error {
					scheme := "light"
					if vp.dark {
						scheme = "dark"
					}
					return emulation.SetEmulatedMedia().WithFeatures([]*emulation.MediaFeature{{Name: "prefers-color-scheme", Value: scheme}}).Do(ctx)
				}),
				chromedp.Navigate(srv.URL+"/"),
				chromedp.WaitVisible("h1", chromedp.ByQuery),
				// Lazy images load only near the viewport: load them all now.
				chromedp.Evaluate(`document.querySelectorAll('img[loading=lazy]').forEach(i => i.loading = 'eager')`, nil),
				chromedp.Poll(`[...document.images].every(i => i.complete)`, nil, chromedp.WithPollingTimeout(20*time.Second)),
				chromedp.Evaluate(`document.documentElement.scrollWidth > window.innerWidth`, &overflow),
				chromedp.Evaluate(`[...document.images].filter(i => !i.naturalWidth).map(i => i.getAttribute('src'))`, &broken),
				chromedp.Text("h1", &h1, chromedp.ByQuery),
				chromedp.Evaluate(`document.fonts.ready.then(() => document.fonts.check('16px Geist'))`, &fontsDone, func(p *runtime.EvaluateParams) *runtime.EvaluateParams { return p.WithAwaitPromise(true) }),
			); err != nil {
				t.Fatalf("load: %v%s", err, diag())
			}
			if overflow {
				var wide []string
				_ = chromedp.Run(ctx, chromedp.Evaluate(`[...document.querySelectorAll('body *')].filter(e => e.getBoundingClientRect().right > window.innerWidth + 1).map(e => e.tagName + '.' + e.className + ' ' + Math.round(e.getBoundingClientRect().right)).concat(['document ' + document.documentElement.scrollWidth])`, &wide))
				t.Errorf("the page scrolls sideways at %dpx; wider than the page: %v%s", vp.w, wide, diag())
			}
			if len(broken) > 0 {
				t.Errorf("images that did not load: %v%s", broken, diag())
			}
			if !strings.Contains(h1, "Refine your agent's work") {
				t.Errorf("h1 = %q%s", h1, diag())
			}
			var hats []string
			if err := chromedp.Run(ctx, chromedp.Evaluate(`[...document.querySelectorAll('.hats > input')].map(i => i.id)`, &hats)); err != nil || len(hats) == 0 {
				t.Fatalf("no hat tabs on the page (err=%v)%s", err, diag())
			}
			for _, hat := range hats {
				var shown []string
				var checked, wide bool
				if err := chromedp.Run(ctx,
					chromedp.Click(`label[for="`+hat+`"]`, chromedp.ByQuery),
					chromedp.Evaluate(`document.getElementById("`+hat+`").checked`, &checked),
					chromedp.Evaluate(`[...document.querySelectorAll('.hat-panel')].filter(p => p.offsetHeight > 0).map(p => p.id)`, &shown),
					chromedp.Evaluate(`document.documentElement.scrollWidth > window.innerWidth`, &wide),
				); err != nil {
					t.Fatalf("pick the %s tab: %v%s", hat, err, diag())
				}
				if want := "panel-" + strings.TrimPrefix(hat, "hat-"); !checked || len(shown) != 1 || shown[0] != want {
					t.Errorf("the %s tab: checked=%v, panels shown %q, want only %s%s", hat, checked, shown, want, diag())
				}
				if wide {
					t.Errorf("the page scrolls sideways at %dpx with the %s tab open%s", vp.w, hat, diag())
				}
			}
			var bg string
			_ = chromedp.Run(ctx, chromedp.Evaluate(`getComputedStyle(document.body).backgroundColor`, &bg))
			if want := map[bool]string{false: "rgb(253, 246, 227)", true: "rgb(0, 43, 54)"}[vp.dark]; bg != want {
				t.Errorf("background %s, want %s for dark=%v%s", bg, want, vp.dark, diag())
			}
			if dir := os.Getenv("HANDCAR_LANDING_SHOTS"); dir != "" {
				for _, at := range []string{"#top", "#agents"} {
					var png []byte
					if err := chromedp.Run(ctx, chromedp.ScrollIntoView(at, chromedp.ByQuery), chromedp.CaptureScreenshot(&png)); err == nil {
						_ = os.WriteFile(filepath.Join(dir, "landing-"+vp.name+"-"+at[1:]+".png"), png, 0o644)
					}
				}
			}
			if !fontsDone {
				t.Errorf("the Geist font did not load%s", diag())
			}
			mu.Lock()
			for _, c := range console {
				if strings.HasPrefix(c, "error") || strings.HasPrefix(c, "exception") {
					t.Errorf("console: %s", c)
				}
			}
			mu.Unlock()
		})
	}
}
