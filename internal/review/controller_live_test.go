package review

import (
	"context"
	"testing"

	"github.com/livetemplate/livetemplate"
)


// A site that attaches after a page's first render but before its socket
// connects is not broadcast to anyone: the session is set by OnConnect. The
// connect must take the site from the controller, or the tab never shows the
// Live toggle. This was a flake in TestE2E_SiteRunNeedsTrust on CI: the site
// was up, the review trusted, and the page had no toggle.
func TestOnConnect_TakesASiteThatAttachedBeforeIt(t *testing.T) {
	c := &PrereviewController{RepoPath: t.TempDir()}
	state := PrereviewState{} // what the page's first render saw: no site

	c.AttachLive("http://127.0.0.1:4321", "http://127.0.0.1:8000") // no session yet: the broadcast has nobody
	c.OfferSiteRun([]string{"python3 -m http.server"}, "h1", func() {})

	state, err := c.OnConnect(state, livetemplate.NewContext(context.TODO(), "", nil))
	if err != nil {
		t.Fatal(err)
	}
	if state.ProxyBaseURL != "http://127.0.0.1:4321" || state.TargetURL != "http://127.0.0.1:8000" {
		t.Errorf("after connect: proxy %q, target %q, want the attached site", state.ProxyBaseURL, state.TargetURL)
	}
	if len(state.SiteRunAsk) != 1 {
		t.Errorf("after connect: SiteRunAsk = %v, want the pending question", state.SiteRunAsk)
	}
}
