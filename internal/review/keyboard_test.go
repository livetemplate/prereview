package review

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/livetemplate/livetemplate"
)

func kbCtx(action string) *livetemplate.Context {
	return livetemplate.NewContext(context.TODO(), action, nil)
}

// TestKeyBindings_ActionsResolveToHandlers pins the single-source contract:
// every keymap Action with a non-empty handler name must resolve to an
// exported controller method, using the same capitalize-first routing
// livetemplate applies to an action string. Catches a typo'd Action or a
// renamed handler before it ships as a dead key.
func TestKeyBindings_ActionsResolveToHandlers(t *testing.T) {
	ct := reflect.TypeOf(&PrereviewController{})
	for _, b := range keyBindings {
		if b.Action == "" {
			continue // help-only row (Esc / Enter)
		}
		method := strings.ToUpper(b.Action[:1]) + b.Action[1:]
		if _, ok := ct.MethodByName(method); !ok {
			t.Errorf("keymap action %q has no controller method %q", b.Action, method)
		}
	}
}

// TestKeyBindings_NonEmpty guards against the slice being accidentally emptied
// (which would silently drop all shortcuts and the help overlay).
func TestKeyBindings_NonEmpty(t *testing.T) {
	if len(PrereviewState{}.KeyBindings()) == 0 {
		t.Fatal("keymap is empty")
	}
	for _, b := range keyBindings {
		if len(b.Keys) == 0 {
			t.Errorf("binding %q has no keys", b.Label)
		}
		if b.Display == "" || b.Label == "" {
			t.Errorf("binding %v missing Display or Label", b.Keys)
		}
	}
}

// TestKeyHint pins the button-hint lookup (issue #89): every action-bearing
// binding is reachable by its Action and returns its Display key, and the
// help-only rows (Esc/Enter/Mod+Enter, empty Action) are excluded — a button
// never fires those, so a chip for them would be a lie.
func TestKeyHint(t *testing.T) {
	hint := PrereviewState{}.KeyHint()
	// A representative action-bearing binding resolves to its key.
	if got := hint["toggleFocusMode"]; got != "." {
		t.Errorf(`KeyHint["toggleFocusMode"] = %q, want "."`, got)
	}
	if got := hint["nextFile"]; got != "j" {
		t.Errorf(`KeyHint["nextFile"] = %q, want "j"`, got)
	}
	// #118: the composer Save/Cancel buttons surface their shortcuts even though
	// those rows fire from their own template bindings (Mod+Enter → the composer
	// form; Esc → the global clearSelection), keyed by Button, not Action.
	if got := hint["addComment"]; got != "⌘/Ctrl + Enter" {
		t.Errorf(`KeyHint["addComment"] = %q, want "⌘/Ctrl + Enter" (Save chip)`, got)
	}
	if got := hint["clearSelection"]; got != "Esc" {
		t.Errorf(`KeyHint["clearSelection"] = %q, want "Esc" (Cancel chip)`, got)
	}
	// #118: the stream-only Pause/Resume shortcut is present in KeyHint (it's not
	// filtered there) so the Queue pause button — which renders only in stream
	// mode — gets its chip.
	if got := hint["toggleAgentPause"]; got != "q" {
		t.Errorf(`KeyHint["toggleAgentPause"] = %q, want "q" (Pause chip)`, got)
	}
	// Every action-bearing binding is present; no empty-action row leaks in.
	for _, b := range keyBindings {
		if b.Action == "" {
			continue
		}
		if hint[b.Action] != b.Display {
			t.Errorf("KeyHint[%q] = %q, want %q (must match keymap Display)", b.Action, hint[b.Action], b.Display)
		}
	}
	if len(hint) == 0 {
		t.Fatal("KeyHint is empty")
	}
	// Plain Enter has neither Action nor Button (no toolbar button fires it), so
	// it must not appear as a hint; and no row may key an empty entry.
	if _, ok := hint["Enter"]; ok {
		t.Error(`KeyHint contains "Enter" (help-only row with no button leaked in)`)
	}
	for name := range hint {
		if name == "" {
			t.Error("KeyHint contains an empty-key entry (a row with empty Action and Button leaked in)")
		}
	}
}

// TestKeyBindings_StreamOnlyFiltering pins #118: the agent-queue Pause/Resume
// shortcut (StreamOnly) is live + documented only in --stream mode, so a
// repo-only reviewer gets neither a phantom window binding nor a help-overlay
// row for a control they don't have.
func TestKeyBindings_StreamOnlyFiltering(t *testing.T) {
	has := func(bs []KeyBinding, action string) bool {
		for _, b := range bs {
			if b.Action == action {
				return true
			}
		}
		return false
	}
	if has(PrereviewState{}.KeyBindings(), "toggleAgentPause") {
		t.Error("repo-mode KeyBindings must not include the agent-only Pause/Resume shortcut")
	}
	if !has(PrereviewState{AgentMode: true}.KeyBindings(), "toggleAgentPause") {
		t.Error("agent-mode KeyBindings must include the Pause/Resume shortcut")
	}
	// Non-stream-only rows are unaffected in both modes.
	if !has(PrereviewState{}.KeyBindings(), "nextFile") {
		t.Error("repo-mode KeyBindings dropped a non-stream-only shortcut (nextFile)")
	}
}

// TestToggleKeyboardHelp_Flips pins the help overlay as a pure on/off flip,
// and that it closes the more-menu so the two overlays don't stack.
func TestToggleKeyboardHelp_Flips(t *testing.T) {
	c := &PrereviewController{}
	st := PrereviewState{MoreMenuOpen: true}
	st, _ = c.ToggleKeyboardHelp(st, kbCtx("toggleKeyboardHelp"))
	if !st.KeyHelpOpen {
		t.Error("expected help open after first toggle")
	}
	if st.MoreMenuOpen {
		t.Error("opening help should close the more-menu")
	}
	st, _ = c.ToggleKeyboardHelp(st, kbCtx("toggleKeyboardHelp"))
	if st.KeyHelpOpen {
		t.Error("expected help closed after second toggle")
	}
}

// TestClearSelection_ClosesKeyboardHelp pins that Esc (clearSelection) also
// dismisses the help overlay — the universal close key.
func TestClearSelection_ClosesKeyboardHelp(t *testing.T) {
	c := &PrereviewController{}
	st := PrereviewState{KeyHelpOpen: true}
	st, _ = c.ClearSelection(st, kbCtx("clearSelection"))
	if st.KeyHelpOpen {
		t.Error("clearSelection should close the keyboard-help overlay")
	}
}

// navState builds a single-file state with n open comments, so stepping never needs
// to load a diff (every target is in the selected file).
func navState(n int) PrereviewState {
	cs := make([]Comment, n)
	for i := range cs {
		cs[i] = Comment{ID: string(rune('a' + i)), File: "a.md", ToLine: i + 1}
	}
	return PrereviewState{SelectedFile: "a.md", Comments: cs}
}

// TestNavStep_Wraparound pins n/p (navNext/navPrev) stepping and wrap in both
// directions, and that a step leaves the all-comments overview.
func TestNavStep_Wraparound(t *testing.T) {
	c := &PrereviewController{}
	st := navState(3) // ids: a, b, c
	st.ShowAllComments = true
	for _, want := range []string{"a", "b", "c", "a"} { // c -> wrap -> a
		st, _ = c.NavNext(st, kbCtx("navNext"))
		if st.ScrollToCommentID != want {
			t.Fatalf("next: got %q want %q", st.ScrollToCommentID, want)
		}
	}
	st, _ = c.NavPrev(st, kbCtx("navPrev")) // a -> wrap -> c
	if st.ScrollToCommentID != "c" {
		t.Errorf("prev wrap: got %q want c", st.ScrollToCommentID)
	}
	if st.ShowAllComments {
		t.Error("a step should close the all-comments overview")
	}
}

// TestNavStep_StartsFromNothing pins the cursor-less case: next lands on the first
// item, previous on the last.
func TestNavStep_StartsFromNothing(t *testing.T) {
	c := &PrereviewController{}
	st, _ := c.NavNext(navState(3), kbCtx("navNext"))
	if st.ScrollToCommentID != "a" {
		t.Errorf("next from nothing: got %q want a", st.ScrollToCommentID)
	}
	st, _ = c.NavPrev(navState(3), kbCtx("navPrev"))
	if st.ScrollToCommentID != "c" {
		t.Errorf("prev from nothing: got %q want c", st.ScrollToCommentID)
	}
}

// TestNavStep_EmptyAndResolved pins the no-op cases: no comments, and only resolved
// comments (which aren't open items).
func TestNavStep_EmptyAndResolved(t *testing.T) {
	c := &PrereviewController{}
	st, err := c.NavNext(PrereviewState{SelectedFile: "a.md"}, kbCtx("navNext"))
	if err != nil || st.ScrollToCommentID != "" || st.NavAt != nil {
		t.Errorf("empty set should be a no-op, got id=%q err=%v", st.ScrollToCommentID, err)
	}
	st = PrereviewState{SelectedFile: "a.md", Comments: []Comment{{ID: "a", File: "a.md", Resolved: true}}}
	st, _ = c.NavNext(st, kbCtx("navNext"))
	if st.ScrollToCommentID != "" {
		t.Errorf("all-resolved should be a no-op, got id=%q", st.ScrollToCommentID)
	}
}

// TestToggleShowResolved_FlashWhenNone pins that pressing "r" with no resolved
// comments shows a flash instead of silently toggling, and that with a resolved
// comment present it toggles normally and clears any flash.
func TestToggleShowResolved_FlashWhenNone(t *testing.T) {
	c := &PrereviewController{}

	// No resolved comments → flash, no toggle.
	st := PrereviewState{Comments: []Comment{{ID: "a", Resolved: false}}}
	st, _ = c.ToggleShowResolved(st, kbCtx("toggleShowResolved"))
	if st.ShowResolved() {
		t.Error("should not toggle ShowResolved when there are no resolved comments")
	}
	if st.Flash == "" {
		t.Error("expected a flash message when there are no resolved comments")
	}

	// A resolved comment present → toggles and clears the flash.
	st = PrereviewState{Flash: "stale", Comments: []Comment{{ID: "a", Resolved: true}}}
	st, _ = c.ToggleShowResolved(st, kbCtx("toggleShowResolved"))
	if !st.ShowResolved() {
		t.Error("expected ShowResolved to toggle on when a resolved comment exists")
	}
	if st.Flash != "" {
		t.Errorf("flash should clear on a real toggle, got %q", st.Flash)
	}
}

// TestClearFlash_Clears pins the toast dismiss.
func TestClearFlash_Clears(t *testing.T) {
	c := &PrereviewController{}
	st := PrereviewState{Flash: "No resolved comments"}
	st, _ = c.ClearFlash(st, kbCtx("clearFlash"))
	if st.Flash != "" {
		t.Errorf("ClearFlash should empty Flash, got %q", st.Flash)
	}
}

// ⌘/Ctrl+D approves (ApproveLabel): it is bound wherever an agent waits on the
// review, with or without a next step; elsewhere the browser keeps the chord.
func TestKeyBindings_NextStepOnly(t *testing.T) {
	bound := func(s PrereviewState) bool {
		for _, b := range s.KeyBindings() {
			if b.Action == "approveAndEnd" && b.Keys[0] == "Mod+d" {
				return true
			}
		}
		return false
	}
	if bound(PrereviewState{}) {
		t.Error("a review no agent waits on binds ⌘/Ctrl+D")
	}
	if !bound(PrereviewState{AgentMode: true}) {
		t.Error("an agent review with no next step does not bind ⌘/Ctrl+D (its button is Approve)")
	}
	if !bound(PrereviewState{AgentMode: true, NextStep: "Commit"}) {
		t.Error("a review with a next step does not bind ⌘/Ctrl+D")
	}
	if (PrereviewState{}).KeyHint()["approveAndEnd"] != "⌘/Ctrl + D" {
		t.Error("the shortcut is not in the keymap's hints")
	}
}

// TestApproveLabel: the approve button reads as the agent's next step, or
// Approve when the agent named none; with no agent there is none.
func TestApproveLabel(t *testing.T) {
	for _, tc := range []struct {
		s    PrereviewState
		want string
	}{
		{PrereviewState{AgentMode: true, NextStep: "Commit"}, "Commit"},
		{PrereviewState{AgentMode: true}, "Approve"},
		{PrereviewState{}, ""},
	} {
		if got := tc.s.ApproveLabel(); got != tc.want {
			t.Errorf("%+v: ApproveLabel = %q, want %q", tc.s, got, tc.want)
		}
	}
}
