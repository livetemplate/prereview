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

	"github.com/livetemplate/handcar/internal/envname"
	"github.com/livetemplate/handcar/internal/review"
	"github.com/livetemplate/handcar/internal/storedir"
)

// The live site without --external (#299). A repo can declare its site in a
// checked-in .prereview.yml; prereview then adds the live site to the review
// once it answers, and keeps the same link and token when that is after
// launch. --external still wins; --no-external turns this off.

// siteConfigName is the repo-root file that declares the live site, as messages
// name it. readSiteConfig also reads the old name, storedir.OldConfig.
const siteConfigName = storedir.Config

// siteConfig is .prereview.yml.
type siteConfig struct {
	External struct {
		URL   string   `yaml:"url"`   // the running site
		Run   []string `yaml:"run"`   // commands that start it (need trust; siterun.go)
		Ready string   `yaml:"ready"` // path to poll before attaching (default /)
	} `yaml:"external"`
	// The turn timings of Editing mode (#304), as Go durations such as "90s":
	// how long the agent waits after the reviewer's last edit, and how long the
	// agent may show no sign of work before the editor unlocks.
	EditHold  string `yaml:"edit_hold"`
	AgentIdle string `yaml:"agent_idle"`
}

// applyTurnTimings sets the turn timings from repo's .prereview.yml. An
// environment value (PREREVIEW_EDIT_HOLD, PREREVIEW_AGENT_IDLE) wins over the
// file: it is this launch's own choice. A missing file changes nothing; a
// value that is not a positive duration is reported and skipped.
func applyTurnTimings(repo string) error {
	cfg, ok, err := readSiteConfig(repo)
	if err != nil || !ok {
		return err
	}
	var bad []string
	for _, k := range []struct {
		key, value, env string
		knob            *time.Duration
	}{
		{"edit_hold", cfg.EditHold, "EDIT_HOLD", &review.EditHold},
		{"agent_idle", cfg.AgentIdle, "AGENT_IDLE", &review.AgentIdle},
	} {
		// Only an environment value that ApplyAgentTimingEnv took counts as set.
		if d, err := time.ParseDuration(envname.Get(k.env)); strings.TrimSpace(k.value) == "" || (err == nil && d > 0) {
			continue
		}
		d, err := time.ParseDuration(strings.TrimSpace(k.value))
		if err != nil || d <= 0 {
			bad = append(bad, fmt.Sprintf("%s: %q is not a duration such as 90s", k.key, k.value))
			continue
		}
		*k.knob = d
	}
	if len(bad) > 0 {
		return fmt.Errorf("%s: %s", siteConfigName, strings.Join(bad, "; "))
	}
	return nil
}

// declaredSite is the live site .prereview.yml declares.
type declaredSite struct {
	target *url.URL // the running site
	probe  *url.URL // where to ask whether it's up: target, at ready's path
	run    []string // commands that start it
}

// readSiteConfig reads and parses repo's .handcar.yml, or its .prereview.yml
// when there is none. ok is false when there is neither.
func readSiteConfig(repo string) (cfg siteConfig, ok bool, err error) {
	for _, name := range storedir.Configs {
		b, err := os.ReadFile(filepath.Join(repo, name))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return cfg, false, err
		}
		if err := yaml.Unmarshal(b, &cfg); err != nil {
			return cfg, false, fmt.Errorf("%s: %w", name, err)
		}
		return cfg, true, nil
	}
	return cfg, false, nil
}

// loadSiteConfig reads repo's .prereview.yml: nil when there is none or it
// declares no site; err reports a file that can't be used.
func loadSiteConfig(repo string) (*declaredSite, error) {
	cfg, ok, err := readSiteConfig(repo)
	if err != nil || !ok {
		return nil, err
	}
	if strings.TrimSpace(cfg.External.URL) == "" {
		return nil, nil
	}
	target, err := parseExternalURL(cfg.External.URL)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", siteConfigName, err)
	}
	if !isOwnHost(target.Hostname()) {
		return nil, fmt.Errorf("%s: external.url must be on this machine (localhost, 127.0.0.1 or one of its own addresses), not %s; pass --external to review another host", siteConfigName, target.Hostname())
	}
	probe := *target // the site's own host: ready only sets the path
	if ready := strings.TrimSpace(cfg.External.Ready); ready != "" {
		p, err := url.Parse(ready)
		// A full URL or `//host` would send the probe off this machine.
		if err != nil || p.Scheme != "" || p.Host != "" || p.User != nil || p.Opaque != "" || strings.HasPrefix(ready, "//") || !strings.HasPrefix(p.Path, "/") {
			return nil, fmt.Errorf("%s: external.ready must be a path on the site, such as /health, not %q", siteConfigName, ready)
		}
		probe.Path, probe.RawQuery = p.Path, p.RawQuery
	}
	return &declaredSite{target: target, probe: &probe, run: cfg.External.Run}, nil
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

// startDeclaredSite adds the repo's live site in the background: the one
// .prereview.yml declares, once it answers, or else the one site found running
// from the repo (sitefind.go). With none, it says how to add one, so a missing
// Live button has an explanation.
//
// `run:` commands start only once this user trusts them for this repo: the page
// asks, and Run starts them. The returned stop ends the search and the
// commands, with the review.
func startDeclaredSite(repo, store, bindHost string, token launchToken, proxy *lateProxy, controller *review.PrereviewController, links *runningFile) (stop func()) {
	ctx, cancel := context.WithCancel(context.Background())
	attach := func(target, probe *url.URL) {
		attachWhenUp(ctx, target, probe, bindHost, token, proxy, controller, links)
	}
	site, err := loadSiteConfig(repo)
	switch {
	case err != nil:
		fmt.Fprintln(os.Stderr, "prereview:", err)
		return cancel
	case site == nil:
		// No declared site: look for one already running from the repo.
		go func() {
			switch sites := findRunningSites(ctx, repo); len(sites) {
			case 1:
				attach(sites[0], sites[0])
			case 0:
				fmt.Fprintf(os.Stderr, "prereview: no live site: start it, declare it in %s (external: url: http://127.0.0.1:PORT), or pass --external <url>\n", siteConfigName)
			default:
				fmt.Fprintf(os.Stderr, "prereview: several sites are running from this repo (%s); declare the one to review in %s, or pass --external <url>\n", describeSites(sites), siteConfigName)
			}
		}()
		return cancel
	}
	stop = cancel
	if len(site.run) > 0 {
		runner := &siteRunner{}
		stop = func() { cancel(); runner.stop() }
		start := func() {
			if err := runner.start(repo, siteLogPath(store), site.run); err != nil {
				fmt.Fprintln(os.Stderr, "prereview: starting the site:", err)
			}
		}
		if hash := siteRunHash(site.run); controller.SiteRunTrusted(hash) {
			start()
		} else {
			fmt.Fprintf(os.Stderr, "prereview: %s wants to run %d command(s) to start the site; the review page asks before running them\n", siteConfigName, len(site.run))
			controller.OfferSiteRun(site.run, hash, start)
		}
	}
	go attach(site.target, site.probe)
	return stop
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

// attachWhenUp polls probe until the site answers, then starts the proxy for
// target and adds the live site to the session: open tabs get the Live toggle,
// `prereview links` names the site, and a PROXY line is printed. It stops when
// ctx ends.
func attachWhenUp(ctx context.Context, target, probe *url.URL, bindHost string, token launchToken, proxy *lateProxy, controller *review.PrereviewController, links *runningFile) {
	tick := time.NewTicker(sitePollInterval)
	defer tick.Stop()
	for {
		if resp := probeSite(ctx, probe.String()); resp != nil && resp.StatusCode < 500 {
			srv, base, err := startProxy(target, bindHost, token)
			if err != nil {
				fmt.Fprintln(os.Stderr, "prereview: the live site is up, but its proxy didn't start:", err)
				return
			}
			proxy.set(srv)
			controller.AttachLive(base, target.String())
			links.setTarget(target.String())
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
