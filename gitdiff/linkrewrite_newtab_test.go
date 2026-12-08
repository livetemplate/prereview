package gitdiff

import (
	"strings"
	"testing"
)

// A link out of a reviewed document opens in a new tab; a link to another file
// of the review keeps its tab.
func TestReviewBlocks_ExternalLinksOpenInANewTab(t *testing.T) {
	blocks := RenderMarkdownBlocks([]byte("See [the PR](https://github.com/a/b/pull/1) and [the plan](plan.md).\n"), "docs/x.md")
	var html string
	for _, b := range blocks {
		html += string(b.HTML)
	}
	if !strings.Contains(html, `href="https://github.com/a/b/pull/1" target="_blank" rel="noopener noreferrer"`) {
		t.Errorf("the external link keeps the tab:\n%s", html)
	}
	if strings.Count(html, `target="_blank"`) != 1 {
		t.Errorf("the link to a file of the review opens a new tab:\n%s", html)
	}
}
