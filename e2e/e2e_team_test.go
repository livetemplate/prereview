//go:build browser && tailnet

package e2e

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	cdpnetwork "github.com/chromedp/cdproto/network"
	cdpruntime "github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"

	"github.com/livetemplate/prereview/internal/netaddr"
)

// A team review named by the network kind, run as the real binary: it binds
// this host's tailnet IP and nothing else, says so at startup, and a browser on
// this host (a tailnet peer whois names) gets the page and a live WebSocket,
// which proves the upgrade passes the identity check. It needs a real tailnet,
// which CI runners don't have, so it builds only with the tailnet tag:
//
//	GOWORK=off go test -tags 'browser tailnet' -run TestE2E_NetworkTeam ./e2e/
//
// identity_test.go and whois_test.go cover the kind with a fake whois.
func TestE2E_NetworkTeam(t *testing.T) {
	tsIP, _ := netaddr.TailscaleIPv4()
	if tsIP == "" {
		t.Skip("no tailnet here")
	}
	if _, err := netaddr.Whois(tsIP); err != nil {
		t.Skipf("tailscaled can't name this host: %v", err)
	}
	chromium := findChromium(t)
	repo := setupFixtureRepo(t)
	ready, _, srv, stderr := launchPrereview(t, prereviewBinary(t), repo, drainStdout,
		[]string{"--base", "HEAD", "--port", "0", "--no-update", "--identity", "network", repo})
	defer func() {
		_ = srv.Process.Kill()
		_, _ = srv.Process.Wait()
	}()

	u, err := url.Parse(ready)
	if err != nil || u.Hostname() != tsIP {
		t.Fatalf("READY %s: want the tailnet IP %s\n%s", ready, tsIP, stderr.String())
	}
	if !strings.Contains(stderr.String(), "team review: people are named by your tailnet login (network, from --identity)") {
		t.Fatalf("no team startup note:\n%s", stderr.String())
	}
	// Bound to the tailnet IP only: loopback on the same port has nothing.
	if c, err := net.DialTimeout("tcp", "127.0.0.1:"+u.Port(), time.Second); err == nil {
		c.Close()
		t.Fatalf("loopback :%s answered; a network team review must bind only %s", u.Port(), tsIP)
	}
	// This host is a tailnet peer whois names, so a GET gets the page. The jar
	// keeps the token cookie across the token guard's redirect.
	jar, _ := cookiejar.New(nil)
	resp, err := (&http.Client{Jar: jar}).Get(ready)
	if err != nil {
		t.Fatalf("GET %s: %v", ready, err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET %s: %d %s\n%s", ready, resp.StatusCode, body, stderr.String())
	}

	ctx, cancel := chromedp.NewExecAllocator(context.Background(), append(chromedp.DefaultExecAllocatorOptions[:],
		chromedp.ExecPath(chromium), chromedp.Flag("headless", true), chromedp.Flag("disable-gpu", true),
		chromedp.Flag("no-sandbox", true))...)
	defer cancel()
	ctx, cancel = chromedp.NewContext(ctx)
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, 60*time.Second)
	defer cancel()

	var mu sync.Mutex
	var console, frames []string
	chromedp.ListenTarget(ctx, func(ev any) {
		mu.Lock()
		defer mu.Unlock()
		switch e := ev.(type) {
		case *cdpruntime.EventConsoleAPICalled:
			var parts []string
			for _, a := range e.Args {
				parts = append(parts, string(a.Value))
			}
			console = append(console, string(e.Type)+" "+strings.Join(parts, " "))
		case *cdpnetwork.EventWebSocketFrameReceived:
			frames = append(frames, e.Response.PayloadData)
		}
	})
	diag := func() string {
		var html string
		dctx, dcancel := context.WithTimeout(ctx, 3*time.Second)
		_ = chromedp.Run(dctx, chromedp.OuterHTML(`body`, &html, chromedp.ByQuery))
		dcancel()
		mu.Lock()
		defer mu.Unlock()
		return fmt.Sprintf("\n--- server ---\n%s\n--- console ---\n%s\n--- ws ---\n%d frames\n--- html ---\n%.2000s",
			stderr.String(), strings.Join(console, "\n"), len(frames), html)
	}

	if err := chromedp.Run(ctx,
		chromedp.ActionFunc(func(ctx context.Context) error { return cdpnetwork.Enable().Do(ctx) }),
		chromedp.Navigate(ready),
		chromedp.WaitVisible(`#files-drawer button.file-btn`, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("load: %v%s", err, diag())
	}
	deadline := time.Now().Add(15 * time.Second)
	for {
		mu.Lock()
		n := len(frames)
		mu.Unlock()
		if n > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("no WebSocket frame: the upgrade didn't pass the identity check%s", diag())
		}
		time.Sleep(100 * time.Millisecond)
	}
	if strings.Contains(stderr.String(), "can't name a tailnet peer") {
		t.Fatalf("whois failed for this host's browser%s", diag())
	}
}
