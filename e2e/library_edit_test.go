//go:build browser

package e2e

import (
	"context"
	"fmt"
	"net"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
)

// Edit on a Library row opens the row's file in prereview's own editor, and
// Edit in IDE opens the outside editor (#304, M5).

const libRule = "extends: existence\nname: House\ncategory: Style\ntokens: [Plain]\n"

// followEdit clicks a row's Edit link in this tab (a new tab is the real thing;
// the redirect and the review behind it are what's under test) and waits for
// the editor. It returns a session on the file the editor holds.
func followEdit(t *testing.T, p *runningPrereview, diag func() string, link, file string) *editSession {
	t.Helper()
	ctx, cancel := within(p, 40*time.Second)
	defer cancel()
	var target string
	if err := chromedp.Run(ctx,
		chromedp.WaitVisible(link, chromedp.ByQuery),
		chromedp.AttributeValue(link, "target", &target, nil, chromedp.ByQuery),
		chromedp.Evaluate(`(() => { const a = document.querySelector(`+"`"+link+"`"+`); a.removeAttribute('target'); a.click(); })()`, nil),
		chromedp.WaitVisible(`.code.editing > .line-row`, chromedp.ByQuery),
	); err != nil {
		var loc, body string
		_ = chromedp.Run(p.ctx, chromedp.Location(&loc), chromedp.Evaluate(`document.body.innerText.slice(0, 600)`, &body))
		t.Fatalf("Edit (%s) did not open the editor, at %s: %v\n%s%s", link, loc, err, body, diag())
	}
	if target != "_blank" {
		t.Errorf("Edit opens in target %q, want a new tab", target)
	}
	var loc string
	if err := chromedp.Run(ctx, chromedp.Location(&loc)); err != nil || strings.HasPrefix(loc, baseURL(p.url)) {
		t.Fatalf("still on the first review (%s, %v)%s", loc, err, diag())
	}
	return &editSession{runningPrereview: p, diag: diag, file: file}
}

// TestE2E_LibraryEditRule: Edit on a rule you own opens that file in Editing
// mode, in the library's review. A key typed there is in the rule file on disk.
// With an IDE chosen, the row, the picker, the menu and the file header say
// "Edit in IDE", and nothing says "Open in editor".
func TestE2E_LibraryEditRule(t *testing.T) {
	repo := setupFixtureRepoChecks(t, "notes.md")
	writeRule(t, repo, "house.yml", libRule)
	rule := filepath.Join(checksDirFor(repo), "house.yml")
	t.Cleanup(func() { killLibraryReview(t, repo) })

	p := bootChromeAgainstRepo(t, repo, 1200, 800)
	diag := captureDiag(t, p)
	p.waitReady()
	ctx, cancel := within(p, 40*time.Second)
	defer cancel()
	row := pageRow("house")
	if err := chromedp.Run(ctx,
		chromedp.Click(`.library-trigger`, chromedp.ByQuery),
		chromedp.Click(checksTab, chromedp.ByQuery),
		chromedp.Click(row+` .ckp-row-head`, chromedp.ByQuery),
		chromedp.WaitVisible(row+` a.lib-edit`, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("the rule's Edit button: %v%s", err, diag())
	}
	if n := countSel(t, p, row+` a.lib-edit-ide`); n != 0 {
		t.Errorf("Edit in IDE shows with no IDE chosen%s", diag())
	}

	// Choose an IDE: the second action shows, under its new name.
	if err := chromedp.Run(ctx,
		chromedp.Click(`details.lib-editor > summary`, chromedp.ByQuery),
		chromedp.WaitVisible(`.checks-editor select[name="editor"]`, chromedp.ByQuery),
		chromedp.SetValue(`.checks-editor select[name="editor"]`, "vscode", chromedp.ByQuery),
		chromedp.Click(`.checks-editor button[name="setEditor"]`, chromedp.ByQuery),
		chromedp.WaitVisible(row+` a.lib-edit-ide`, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("choose an IDE: %v%s", err, diag())
	}
	if got := strings.TrimSpace(textOf(t, p, row+` a.lib-edit-ide`)); got != "Edit in IDE" {
		t.Errorf("the IDE link reads %q%s", got, diag())
	}
	if got := strings.TrimSpace(textOf(t, p, row+` a.lib-edit`)); got != "Edit" {
		t.Errorf("the Edit link reads %q%s", got, diag())
	}
	if got := textOf(t, p, `details.lib-editor > summary`); !strings.HasPrefix(strings.TrimSpace(got), "Edit in IDE uses:") {
		t.Errorf("the picker reads %q%s", got, diag())
	}
	if got := textOf(t, p, `.menu-editor .menu-label`); !strings.HasPrefix(strings.TrimSpace(got), "IDE:") {
		t.Errorf("the menu item reads %q%s", got, diag())
	}
	var page string
	if err := chromedp.Run(ctx, chromedp.Evaluate(`document.documentElement.outerHTML`, &page)); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(page, "Open in editor") || strings.Contains(page, "Open rule files in") {
		t.Errorf("the page still says \"Open in editor\"%s", diag())
	}

	s := followEdit(t, p, diag, row+` a.lib-edit`, rule)
	if got := s.lines(); len(got) != 4 || got[1] != "name: House" {
		t.Fatalf("the editor holds %q, want the rule file%s", got, diag())
	}
	s.run("type in the rule", s.caret(1, len("name: House")), chromedp.KeyEvent("s"))
	s.waitDisk(strings.Replace(libRule, "name: House", "name: Houses", 1))

	// The header of the file in the editor names the IDE action too.
	var label string
	s.run("the header's IDE link", chromedp.AttributeValue(`a.file-head-open`, "aria-label", &label, nil, chromedp.ByQuery))
	if label != "Edit in IDE" {
		t.Errorf("the file header's IDE link is labelled %q", label)
	}
}

// TestE2E_LibraryEditOutsideFolder: an imported skill is in the agent's folder,
// not the library's. Edit opens a review of that one file, in Editing mode, and
// a key typed there is in the skill's SKILL.md.
func TestE2E_LibraryEditOutsideFolder(t *testing.T) {
	repo := setupFixtureRepoChecks(t, "notes.md")
	dir := filepath.Join(agentHomeFor(repo), ".claude", "skills", "house-style")
	const skill = "---\nname: house-style\ndescription: \"Our house style\"\n---\n\nBe brief.\n"
	mustWrite(t, dir, "SKILL.md", skill)
	t.Cleanup(func() { killLibraryReview(t, repo) })

	p := bootChromeAgainstRepo(t, repo, 1200, 800)
	diag := captureDiag(t, p)
	p.waitReady()
	ctx, cancel := within(p, 40*time.Second)
	defer cancel()
	card := `.lib-card[data-key="skill-imported-house-style"]`
	if err := chromedp.Run(ctx,
		chromedp.Click(`.library-trigger`, chromedp.ByQuery),
		chromedp.Click(`.lib-tabs form:has(input[value="skills"]) button`, chromedp.ByQuery),
		chromedp.WaitVisible(`.lib-card[data-key="skill-found"] button[name="importSkill"]`, chromedp.ByQuery),
		chromedp.Click(`.lib-card[data-key="skill-found"] button[name="importSkill"]`, chromedp.ByQuery),
		chromedp.WaitVisible(card+` a.lib-edit`, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("the imported skill's Edit button: %v%s", err, diag())
	}

	s := followEdit(t, p, diag, card+` a.lib-edit`, filepath.Join(dir, "SKILL.md"))
	if got := s.lines(); len(got) != 6 || got[5] != "Be brief." {
		t.Fatalf("the editor holds %q, want the skill's SKILL.md%s", got, diag())
	}
	s.run("type in the skill", s.caret(5, len("Be brief.")), chromedp.KeyEvent("!"))
	s.waitDisk(strings.Replace(skill, "Be brief.", "Be brief.!", 1))

	// A second Edit finds that review and starts no other: the same address.
	var first, second string
	s.run("back to the Library", chromedp.Location(&first), chromedp.Navigate(p.url),
		chromedp.WaitVisible(`#files-drawer button.file-btn`, chromedp.ByQuery), chromedp.Sleep(time.Second),
		chromedp.Click(`.library-trigger`, chromedp.ByQuery),
		chromedp.Click(`.lib-tabs form:has(input[value="skills"]) button`, chromedp.ByQuery))
	followEdit(t, p, diag, card+` a.lib-edit`, s.file)
	s.run("the second address", chromedp.Location(&second))
	if port := func(u string) string { pu, _ := url.Parse(u); return pu.Port() }; port(first) == "" || port(first) != port(second) {
		t.Errorf("the second Edit went to %s, the first to %s: want one review of the file", second, first)
	}
}

// TestE2E_LibraryEditPhone: at 390 px both actions of a Library row are in view
// and take a tap: nothing covers them and neither is cut off.
func TestE2E_LibraryEditPhone(t *testing.T) {
	repo := setupFixtureRepoChecks(t, "notes.md")
	writeRule(t, repo, "house.yml", libRule)
	p := bootChromeAgainstRepo(t, repo, 390, 844)
	diag := captureDiag(t, p)
	p.waitReadyAt(390, 844)
	ctx, cancel := within(p, 40*time.Second)
	defer cancel()
	row := pageRow("house")
	if err := chromedp.Run(ctx,
		chromedp.Click(`.library-trigger`, chromedp.ByQuery),
		chromedp.Click(checksTab, chromedp.ByQuery),
		chromedp.WaitVisible(row+` .ckp-row-head`, chromedp.ByQuery),
		// Open the row first, as TestE2E_LibraryEditRule does. A click sent while
		// the page still answers the picker's Save was lost in the full suite.
		chromedp.Click(row+` .ckp-row-head`, chromedp.ByQuery),
		chromedp.WaitVisible(row+` a.lib-edit`, chromedp.ByQuery),
		chromedp.Click(`details.lib-editor > summary`, chromedp.ByQuery),
		chromedp.WaitVisible(`.checks-editor select[name="editor"]`, chromedp.ByQuery),
		chromedp.SetValue(`.checks-editor select[name="editor"]`, "vscode", chromedp.ByQuery),
		chromedp.Click(`.checks-editor button[name="setEditor"]`, chromedp.ByQuery),
		chromedp.WaitVisible(row+` a.lib-edit-ide`, chromedp.ByQuery),
		chromedp.ScrollIntoView(row+` a.lib-edit`, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("the rule's actions on a phone: %v%s", err, diag())
	}
	for _, sel := range []string{row + ` a.lib-edit`, row + ` a.lib-edit-ide`} {
		var hit struct {
			Left, Right, Width float64
			Top                bool
		}
		if err := chromedp.Run(ctx, chromedp.Evaluate(`(() => {
			const a = document.querySelector(`+"`"+sel+"`"+`), r = a.getBoundingClientRect();
			const at = document.elementFromPoint(r.left + r.width / 2, r.top + r.height / 2);
			return {left: r.left, right: r.right, width: innerWidth, top: !!at && (at === a || a.contains(at))};
		})()`, &hit)); err != nil {
			t.Fatal(err)
		}
		if hit.Left < 0 || hit.Right > hit.Width || !hit.Top {
			t.Errorf("%s: left %.0f, right %.0f of %.0f, takes the tap = %v%s", sel, hit.Left, hit.Right, hit.Width, hit.Top, diag())
		}
	}
	noHorizontalScroll(t, p, diag)
}

// nonLoopbackIP is a private address of this machine that is not loopback (a
// LAN or a VPN one, never a public one), or "".
func nonLoopbackIP() string {
	_, shared, _ := net.ParseCIDR("100.64.0.0/10")
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && n.IP.To4() != nil && (n.IP.IsPrivate() || shared.Contains(n.IP)) {
			return n.IP.String()
		}
	}
	return ""
}

// TestE2E_LibraryLinksOverPlainHTTP: a phone reaches the review over plain http
// at a private-network address. There a browser sends no Sec-Fetch-Site (it sends it
// only to https and localhost) and the page's own policy removes the Referer,
// so the Library's routes refused their own links. Every other test here uses
// 127.0.0.1, where the header is sent, and could not see it. Edit and Review in
// prereview both open from an address that is not loopback.
func TestE2E_LibraryLinksOverPlainHTTP(t *testing.T) {
	ip := nonLoopbackIP()
	if ip == "" {
		t.Skip("this machine has no private address but loopback")
	}
	repo := setupFixtureRepoChecks(t, "notes.md")
	writeRule(t, repo, "house.yml", libRule)
	t.Cleanup(func() { killLibraryReview(t, repo) })
	p := bootChromeAgainstRepo(t, repo, 1200, 800, "--host", ip)
	if !strings.Contains(p.url, ip) {
		t.Fatalf("the review is at %s, want it on %s", p.url, ip)
	}
	diag := captureDiag(t, p)
	p.waitReady()
	ctx, cancel := within(p, 40*time.Second)
	defer cancel()
	row := pageRow("house")
	if err := chromedp.Run(ctx,
		chromedp.Click(`.library-trigger`, chromedp.ByQuery),
		chromedp.Click(checksTab, chromedp.ByQuery),
		chromedp.Click(row+` .ckp-row-head`, chromedp.ByQuery),
		chromedp.WaitVisible(row+` a.lib-edit`, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("the rule's Edit button: %v%s", err, diag())
	}
	s := followEdit(t, p, diag, row+` a.lib-edit`, filepath.Join(checksDirFor(repo), "house.yml"))
	if got := s.lines(); len(got) != 4 {
		t.Fatalf("the editor holds %q, want the rule file%s", got, diag())
	}

	// Edit library, from the first review again.
	s.run("back to the Library", chromedp.Navigate(p.url),
		chromedp.WaitVisible(`#files-drawer button.file-btn`, chromedp.ByQuery), chromedp.Sleep(time.Second),
		chromedp.Click(`.library-trigger`, chromedp.ByQuery),
		chromedp.WaitVisible(`a.lib-review`, chromedp.ByQuery),
		chromedp.ActionFunc(func(ctx context.Context) error {
			var label string
			if err := chromedp.Text(`a.lib-review`, &label, chromedp.ByQuery).Do(ctx); err != nil {
				return err
			}
			if strings.TrimSpace(label) != "Edit library" {
				return fmt.Errorf("the header button reads %q, want Edit library", label)
			}
			return nil
		}),
		chromedp.Evaluate(`(() => { const a = document.querySelector('a.lib-review'); a.removeAttribute('target'); a.click(); })()`, nil),
		chromedp.WaitVisible(`#files-drawer button.file-btn[title="checks/house.yml"]`, chromedp.ByQuery),
		// It lands in Editing mode, on the file the review opened by itself.
		chromedp.WaitVisible(`.code.editing > .line-row`, chromedp.ByQuery))
	if got := strings.TrimSpace(textOf(t, p, `a.lib-review`)); got != "" {
		t.Errorf("the library's own review shows the Library page (%q)", got)
	}
}
