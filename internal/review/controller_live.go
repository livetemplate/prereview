package review

import (
	"maps"
	"sync"

	"github.com/livetemplate/livetemplate"
)

// applyLive copies the live site's proxy and target into state, the proxy at
// the host this tab reached the page by. They're read under liveMu: AttachLive
// may set them while a tab mounts.
func (c *PrereviewController) applyLive(state *PrereviewState, ctx *livetemplate.Context) {
	c.liveMu.Lock()
	proxyBase, target := c.ProxyBaseURL, c.TargetURL
	c.liveMu.Unlock()
	state.ProxyBaseURL = proxyURLFor(proxyBase, ctx)
	state.TargetURL = target
}

// AttachLive adds a live site to the running session (#299): a site declared in
// the repo's .prereview.yml, or started by it, that began answering after
// launch. Open tabs get the Live toggle without a reload, at the same link.
func (c *PrereviewController) AttachLive(proxyBase, target string) {
	c.liveMu.Lock()
	c.ProxyBaseURL, c.TargetURL = proxyBase, target
	c.liveMu.Unlock()
	c.broadcast("LiveAttached")
}

// LiveAttached copies the live site into a tab's state, as Mount does on
// connect. Broadcast by AttachLive.
func (c *PrereviewController) LiveAttached(state PrereviewState, ctx *livetemplate.Context) (PrereviewState, error) {
	c.applyLive(&state, ctx)
	return state, nil
}

// siteRun is the .prereview.yml `run:` commands waiting for trust (#299).
type siteRun struct {
	mu    sync.Mutex
	cmds  []string
	hash  string
	start func() // nil once Run took it, so it runs once
}

// SiteRunTrusted reports whether this user already let commands with hash
// start this repo's site.
func (c *PrereviewController) SiteRunTrusted(hash string) bool {
	return loadUIPrefs(c.UIPrefsPath).TrustedSiteRun[c.RepoPath] == hash
}

// OfferSiteRun asks open and future tabs whether to run cmds (hash names
// them); Run calls start, once.
func (c *PrereviewController) OfferSiteRun(cmds []string, hash string, start func()) {
	c.siteRun.mu.Lock()
	c.siteRun.cmds, c.siteRun.hash, c.siteRun.start = cmds, hash, start
	c.siteRun.mu.Unlock()
	c.broadcast("SiteRunOffered")
}

// pendingSiteRun is the commands still waiting for an answer, or nil. Only
// the host is asked: Run starts commands on the host's machine.
func (c *PrereviewController) pendingSiteRun(state PrereviewState) []string {
	if !state.IsHost {
		return nil
	}
	c.siteRun.mu.Lock()
	defer c.siteRun.mu.Unlock()
	return c.siteRun.cmds
}

// SiteRunOffered shows the question in a tab. Broadcast by OfferSiteRun, and
// again when it's answered, to clear it everywhere.
func (c *PrereviewController) SiteRunOffered(state PrereviewState, ctx *livetemplate.Context) (PrereviewState, error) {
	state.SiteRunAsk = c.pendingSiteRun(state)
	return state, nil
}

// TrustSiteRun is Run: it remembers the trust for this repo and these
// commands (ui-prefs.json) and starts them.
func (c *PrereviewController) TrustSiteRun(state PrereviewState, ctx *livetemplate.Context) (PrereviewState, error) {
	if err := c.hostOnly(state); err != nil { // the commands run on the host's machine
		return state, err
	}
	c.siteRun.mu.Lock()
	hash, start := c.siteRun.hash, c.siteRun.start
	c.siteRun.cmds, c.siteRun.start = nil, nil
	c.siteRun.mu.Unlock()
	state.SiteRunAsk = nil
	if hash == "" || start == nil {
		return state, nil
	}
	trusted := maps.Clone(state.TrustedSiteRun)
	if trusted == nil {
		trusted = map[string]string{}
	}
	trusted[c.RepoPath] = hash
	state.TrustedSiteRun = trusted
	c.savePrefs(state)
	go start()
	go c.broadcast("SiteRunOffered")
	return state, nil
}

// DismissSiteRun is Not now: the question leaves this tab, and nothing runs.
func (c *PrereviewController) DismissSiteRun(state PrereviewState, ctx *livetemplate.Context) (PrereviewState, error) {
	state.SiteRunAsk = nil
	return state, nil
}
