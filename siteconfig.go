package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/livetemplate/prereview/internal/review"
)

// The live site without --external (#299). A repo can declare its site in a
// checked-in .prereview.yml; prereview then adds the live site to the review
// once it answers, and keeps the same link and token when that is after
// launch. --external still wins; --no-external turns this off.

// siteConfigName is the repo-root file that declares the live site.
const siteConfigName = ".prereview.yml"

// siteConfig is .prereview.yml.
type siteConfig struct {
	External struct {
		URL   string   `yaml:"url"`   // the running site
		Run   []string `yaml:"run"`   // commands that start it (need trust; siterun.go)
		Ready string   `yaml:"ready"` // path to poll before attaching (default /)
	} `yaml:"external"`
}

// loadSiteConfig reads repo's .prereview.yml. ok is false when there is none or
// it declares no site; err reports a file that can't be used.
func loadSiteConfig(repo string) (cfg siteConfig, target *url.URL, ok bool, err error) {
	b, err := os.ReadFile(filepath.Join(repo, siteConfigName))
	if errors.Is(err, os.ErrNotExist) {
		return cfg, nil, false, nil
	}
	if err != nil {
		return cfg, nil, false, err
	}
	if err := yaml.Unmarshal(b, &cfg); err != nil {
		return cfg, nil, false, fmt.Errorf("%s: %w", siteConfigName, err)
	}
	if strings.TrimSpace(cfg.External.URL) == "" {
		return cfg, nil, false, nil
	}
	target, err = parseExternalURL(cfg.External.URL)
	if err != nil {
		return cfg, nil, false, fmt.Errorf("%s: %w", siteConfigName, err)
	}
	if !isOwnHost(target.Hostname()) {
		return cfg, nil, false, fmt.Errorf("%s: external.url must be on this machine (localhost, 127.0.0.1 or one of its own addresses), not %s; pass --external to review another host", siteConfigName, target.Hostname())
	}
	return cfg, target, true, nil
}

// isOwnHost reports whether host is loopback or one of this machine's own
// addresses. A checked-in file must not point the review at someone else's
// site.
func isOwnHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return false
	}
	if ip.IsLoopback() {
		return true
	}
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && n.IP.Equal(ip) {
			return true
		}
	}
	return false
}

// startDeclaredSite adds the site .prereview.yml declares, in the background:
// it attaches once the site answers. With no declared site, it says how to
// declare one, so a missing Live button has an explanation.
func startDeclaredSite(ctx context.Context, repo, bindHost string, token launchToken, proxy *lateProxy, controller *review.PrereviewController) {
	cfg, target, ok, err := loadSiteConfig(repo)
	switch {
	case err != nil:
		fmt.Fprintln(os.Stderr, "prereview:", err)
		return
	case !ok:
		fmt.Fprintf(os.Stderr, "prereview: no live site: declare one in %s (external: url: http://127.0.0.1:PORT) or pass --external <url>\n", siteConfigName)
		return
	}
	go attachWhenUp(ctx, target, cfg.External.Ready, bindHost, token, proxy, controller)
}

// lateProxy holds the live site's proxy server, which may start after launch,
// so shutdown stops it whenever it began.
type lateProxy struct {
	mu  sync.Mutex
	srv *http.Server
}

func (l *lateProxy) set(srv *http.Server) {
	l.mu.Lock()
	l.srv = srv
	l.mu.Unlock()
}

// Shutdown stops the proxy if one started.
func (l *lateProxy) Shutdown(ctx context.Context) error {
	l.mu.Lock()
	srv := l.srv
	l.mu.Unlock()
	if srv == nil {
		return nil
	}
	return srv.Shutdown(ctx)
}

// sitePollInterval is how often attachWhenUp asks the site whether it's up.
var sitePollInterval = time.Second

// attachWhenUp polls target (at ready, default /) until it answers, then starts
// the proxy and adds the live site to the session: open tabs get the Live
// toggle, and a PROXY line is printed. It stops when ctx ends.
func attachWhenUp(ctx context.Context, target *url.URL, ready, bindHost string, token launchToken, proxy *lateProxy, controller *review.PrereviewController) {
	probe := *target
	if ready != "" {
		ref, err := url.Parse(ready)
		if err == nil {
			probe = *target.ResolveReference(ref)
		}
	}
	client := &http.Client{Timeout: 2 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	tick := time.NewTicker(sitePollInterval)
	defer tick.Stop()
	for {
		if siteAnswers(ctx, client, probe.String()) {
			srv, base, err := startProxy(target, bindHost, token)
			if err != nil {
				fmt.Fprintln(os.Stderr, "prereview: the live site is up, but its proxy didn't start:", err)
				return
			}
			proxy.set(srv)
			controller.AttachLive(base, target.String())
			fmt.Printf("PROXY %s\n", base)
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// siteAnswers reports whether url answers with anything but a server error.
func siteAnswers(ctx context.Context, client *http.Client, u string) bool {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return false
	}
	resp, err := client.Do(req)
	if err != nil {
		return false
	}
	resp.Body.Close()
	return resp.StatusCode < 500
}
