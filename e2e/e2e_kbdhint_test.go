//go:build browser

// End-to-end coverage for the keyboard-shortcut hints (issue #89), each
// single-sourced from the keymap via KeyHint. A button on the toolbar or the
// file header names its key in its tooltip; a menu row and a composer button
// show it as a chip, hidden on a coarse (touch) pointer: no keyboard, no hint.
//
// Run with: go test -tags=browser -run KbdHint ./e2e/...

package e2e

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/chromedp"
)

func TestE2E_KbdHintInButtons(t *testing.T) {
	repo := setupFixtureRepo(t)
	// Seed an open and a resolved comment so the Annotations filter renders.
	pdir := filepath.Join(repo, ".prereview")
	if err := os.MkdirAll(pdir, 0o755); err != nil {
		t.Fatal(err)
	}
	seed := "id,file,from_line,to_line,side,body,created_at,resolved,anchor,anchor_status,kind,area,url\n" +
		"c1,edited.go,3,3,new,open one,2026-06-30T12:00:00Z,false,,,line,,\n" +
		"c2,edited.go,1,1,new,done one,2026-06-30T12:00:00Z,true,,,line,,\n"
	if err := os.WriteFile(filepath.Join(pdir, "comments.csv"), []byte(seed), 0o644); err != nil {
		t.Fatal(err)
	}
	p := bootChromeAgainstRepo(t, repo, 1400, 900)
	p.waitReadyAt(1400, 900)
	p.clickFile("edited.go") // a file open surfaces Prev/Next + Comment-on-file

	diag := func() string { return "\n--- server ---\n" + p.stderr.String() }
	evalStr := func(js string) string {
		var v string
		if err := chromedp.Run(p.ctx, chromedp.Evaluate(js, &v)); err != nil {
			t.Fatalf("eval %q: %v%s", js, err, diag())
		}
		return v
	}

	// A desktop (fine) pointer so the chips are shown, matching a mouse user.
	if err := chromedp.Run(p.ctx, emulation.SetEmulatedMedia().
		WithFeatures([]*emulation.MediaFeature{{Name: "pointer", Value: "fine"}, {Name: "any-pointer", Value: "fine"}})); err != nil {
		t.Fatalf("emulate fine pointer: %v", err)
	}

	// Open the Annotations filter so its rows are in the layout.
	if err := chromedp.Run(p.ctx,
		chromedp.Click(`.ann-filter > button`, chromedp.ByQuery),
		chromedp.WaitVisible(`.ann-filter.open .ann-filter-panel`, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("open the Annotations filter: %v%s", err, diag())
	}

	// The two bars keep their buttons to an icon and a word: a bar button's key
	// is at the end of its tooltip (the button's title, or its form's), and it
	// carries no chip. A button that can't act says why instead, with no key:
	// Understand here, with no agent to make a walkthrough. The key is single-sourced from the keymap (KeyHint).
	titled := []struct{ sel, wantKey, where string }{
		{`header.bar button[name="openSearch"]`, "K)", "Search"},
		{`header.bar button[name="toggleFocusMode"]`, "(.)", "Focus"},
		{`header.bar button[name="toggleCommentList"]`, "(a)", "Annotations"},
		{`header.bar button[name="toggleKeyboardHelp"]`, "(?)", "Shortcuts"},
		{`.file-head-view button[name="toggleFileView"]`, "(d)", "Diff"},
		{`.nav-prev button`, "(k)", "Prev"},
		{`.nav-next button`, "(j)", "Next"},
		{`.file-head-comment button`, "(c)", "Comment on file"},
	}
	if got := evalStr(`document.querySelector('header.bar button[name="toggleUnderstand"]').closest('form').title`); strings.HasSuffix(got, ")") {
		t.Errorf("Understand is off, so its title should give the reason and no key; got %q%s", got, diag())
	}
	for _, c := range titled {
		got := evalStr(fmt.Sprintf(`(()=>{const el=document.querySelector(%q);return el?(el.title||el.closest('form').title):'MISSING'})()`, c.sel))
		if !strings.HasSuffix(got, c.wantKey) {
			t.Errorf("%s title = %q, want it to end with its key %q%s", c.where, got, c.wantKey, diag())
		}
	}
	if n := evalStr(`String([...document.querySelectorAll('header.bar .kbd-hint, header.file-head .kbd-hint')].filter(k => !k.closest('.tb-dropdown-panel')).length)`); n != "0" {
		t.Errorf("%s key chips on the bars' buttons, want none: the key is in the tooltip%s", n, diag())
	}

	// A menu has room for the chip beside each row: the Annotations filter.
	cases := []struct{ sel, wantKey, where string }{
		{`.ann-filter-panel input[value="all"] ~ button .kbd-hint`, "r", "Show: All"},
		{`.ann-filter-panel input[value="suggestion"] ~ button .kbd-hint`, "s", "Kinds: Suggestions"},
	}
	for _, c := range cases {
		got := evalStr(fmt.Sprintf(`(()=>{const el=document.querySelector(%q);return el?el.textContent.trim():'MISSING'})()`, c.sel))
		if got != c.wantKey {
			t.Errorf("%s chip = %q, want %q (single-sourced from keymap)%s", c.where, got, c.wantKey, diag())
		}
	}

	// The chip is aria-hidden, so the accessible name stays "All", not "All r".
	if v := evalStr(`document.querySelector('.ann-filter-panel input[value="all"] ~ button .kbd-hint').getAttribute('aria-hidden')`); v != "true" {
		t.Errorf("Show: All chip aria-hidden = %q, want true%s", v, diag())
	}

	// Shown on a fine pointer…
	if d := evalStr(`getComputedStyle(document.querySelector('.ann-filter-panel input[value="all"] ~ button .kbd-hint')).display`); d == "none" {
		t.Errorf("chip hidden on a fine pointer (display:none)%s", diag())
	}
	// Coarse-pointer hiding (@media (pointer: coarse)) is not exercised here:
	// Chrome's Emulation.setEmulatedMedia only overrides prefers-* features, not
	// `pointer` (that needs full device emulation), so a forced coarse pointer
	// wouldn't flip the query. It's a standard media rule, left to manual check
	// on a real touch device.

	// #118: the composer Save/Cancel buttons surface their existing shortcuts
	// (Mod+Enter saves, Esc cancels) as chips — those rows fire from their own
	// template bindings, so KeyHint keys them by Button, not Action. Open the
	// file composer with "c" and assert both chips (single-sourced from keymap).
	if err := chromedp.Run(p.ctx,
		chromedp.KeyEvent("c"),
		chromedp.WaitVisible(`.composer .save-btn`, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("open file composer: %v%s", err, diag())
	}
	for _, c := range []struct{ sel, wantKey, where string }{
		{`.composer .save-btn .kbd-hint`, "⌘/Ctrl + Enter", "Save"},
		{`.composer .cancel-btn .kbd-hint`, "Esc", "Cancel"},
	} {
		got := evalStr(fmt.Sprintf(`(()=>{const el=document.querySelector(%q);return el?el.textContent.trim():'MISSING'})()`, c.sel))
		if got != c.wantKey {
			t.Errorf("%s chip = %q, want %q (single-sourced from keymap)%s", c.where, got, c.wantKey, diag())
		}
	}

	// #118 stream-gating: the agent-queue Pause/Resume shortcut is StreamOnly, so
	// in this repo-mode (no --agent) session its hidden window binding must NOT
	// be emitted — a repo-only reviewer gets no phantom key for a queue they lack.
	// (The positive case — the binding present + "q" toggling pause — is
	// TestE2E_PauseShortcut.)
	if evalStr(`String(!!document.querySelector('.kbd-bindings [lvt-on\\:window\\:keydown="toggleAgentPause"]'))`) != "false" {
		t.Errorf("repo mode unexpectedly emits the stream-only Pause/Resume window binding%s", diag())
	}

	if strings.Contains(p.stderr.String(), "panic") {
		t.Fatalf("server logged a panic:%s", diag())
	}
}
