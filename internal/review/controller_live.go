package review

import "github.com/livetemplate/livetemplate"

// liveURLs reads the live site's proxy and target under liveMu: AttachLive
// may set them while a tab mounts.
func (c *PrereviewController) liveURLs() (proxyBase, target string) {
	c.liveMu.Lock()
	defer c.liveMu.Unlock()
	return c.ProxyBaseURL, c.TargetURL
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
	proxyBase, target := c.liveURLs()
	state.ProxyBaseURL = proxyURLFor(proxyBase, ctx)
	state.TargetURL = target
	return state, nil
}
