package review

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"sync"
)

// uiprefs.go persists the durable, per-user view-style preferences that mean the
// same thing in every repo (theme scheme, light/dark mode, focus, file-view, the
// raw-source toggles, and show-resolved).
//
// Why a file instead of the framework's lvt:"persist" session store: that store
// is an in-memory SessionStore keyed by a browser cookie. A page reload keeps it,
// but handcar is a CLI the user relaunches constantly (often from a phone) —
// every relaunch spawns a fresh empty store, so the old cookie misses and EVERY
// persisted view pref resets to its zero value. Writing these prefs to a per-user
// file on disk bypasses the session entirely, so a preference set on the phone
// survives a page reload AND a server relaunch — the same "disk is the source of
// truth" contract comments.csv already relies on.
//
// Only genuinely global view preferences live here. Per-repo / per-session state
// (Base, SelectedFile, DraftBody, EditingCommentID, selection ranges, …) stays
// lvt:"persist": that is session-continuity across a reconnect, not a durable
// user preference — and Base in particular (`HEAD~3`) is meaningless across repos.
type UIPrefs struct {
	SchemeName string `json:"scheme_name"`
	ThemeMode  string `json:"theme_mode"`
	FocusMode  bool   `json:"focus_mode"`
	// TocCollapsed hides the desktop table-of-contents column (#137). A durable
	// desktop reading preference like FocusMode — its per-side twin — so it lives
	// here, not in the relaunch-wiped session store.
	TocCollapsed bool `json:"toc_collapsed"`
	FileView     bool `json:"file_view"`
	// ShowBoxes outlines every annotation's box on the live site and the HTML
	// preview. The key keeps its first name so saved preferences still load.
	ShowBoxes bool `json:"show_live_boxes"`
	// UnfoldMechanical turns off the walkthrough's mechanical folds (#115 A′3).
	// Default false: lines a mechanical concern explains fold.
	UnfoldMechanical bool `json:"unfold_mechanical"`
	// HideWhitespace shows lines that changed only in whitespace as unchanged
	// (#115 B1). Default false: whitespace can matter (Python, YAML, lists).
	HideWhitespace bool `json:"hide_whitespace"`
	RawMarkdown    bool `json:"raw_markdown"`
	RawHTML        bool `json:"raw_html"`
	// QueueGlobal shows the whole review's work in the queue panel instead of just
	// the current file's (#171). Default false = this file — the queue answers "what
	// is happening to the document in front of me"; flip it to see the review-wide
	// backlog. A view preference like the rest, so it belongs here and not in the
	// session store.
	QueueGlobal bool `json:"queue_global"`
	// DisabledChecks are check IDs turned off in the checks panel — a per-user view
	// choice that holds in every repo. Editor / EditorTemplate / EditorSSHHost drive
	// the "Open in editor" links (see editorlink.go).
	DisabledChecks []string `json:"disabled_checks,omitempty"`
	Editor         string   `json:"editor,omitempty"`
	EditorTemplate string   `json:"editor_template,omitempty"`
	EditorSSHHost  string   `json:"editor_ssh_host,omitempty"`
	// LearnEditsOff turns off "Learn from my edits" (#304 M4): the server then
	// writes no record of the reviewer's rewrites. Stored as "off" so the
	// default, on, is the zero value.
	LearnEditsOff bool `json:"learn_edits_off,omitempty"`
	// SuggestOff turns off "Suggest as I write" (#304 M3): the agent is then not
	// asked for suggestions on the lines the reviewer just changed. Stored as
	// "off" so the default, on, is the zero value.
	SuggestOff bool `json:"suggest_off,omitempty"`
	// TrustedVale lists repos (absolute paths) whose Vale config you let run.
	TrustedVale []string `json:"trusted_vale,omitempty"`
	// TrustedSiteRun maps a repo (absolute path) to the hash of the
	// .handcar.yml `run:` commands you let start its site (#299). A changed
	// command has another hash, so it asks again.
	TrustedSiteRun map[string]string `json:"trusted_site_run,omitempty"`
	// AutoLearnOff turns off "Learn after each review" (checks M3): asking the agent
	// to read this review once it goes idle with enough new signals. On by default.
	AutoLearnOff bool `json:"auto_learn_off,omitempty"`
	// AutoAcceptOff turns off "Accept automatically": a learning job's
	// learnings then wait for you in Library → Learnings. On by default.
	AutoAcceptOff bool `json:"auto_accept_off,omitempty"`
	// QuizBlock makes a wrong answer on a run's last-review quiz hold the
	// push (quiz: block). Off, the reason is shown and the push goes on.
	QuizBlock bool `json:"quiz_block,omitempty"`
	// AgentPointersOff turns off "Tell agents to use these skills": no block in
	// the agents' memory files and no Claude Code hook. On by default.
	AgentPointersOff bool `json:"agent_pointers_off,omitempty"`
}

// uiPrefsMu serialises writes to the prefs file — multiple tabs (sharing one
// per-user file) can toggle concurrently.
var uiPrefsMu sync.Mutex

// loadUIPrefs reads the prefs file. A missing file (first run) or an
// unreadable/torn one yields the zero value (all defaults): a preferences file
// must never break a review session, so no error is surfaced to the UI — the
// next saveUIPrefs self-heals a corrupt file.
func loadUIPrefs(path string) UIPrefs {
	var p UIPrefs
	if path == "" {
		return p
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return p // missing (first run) or unreadable → defaults
	}
	if err := json.Unmarshal(data, &p); err != nil {
		return UIPrefs{} // torn/partial write → defaults; next save rewrites it
	}
	return p
}

// saveUIPrefs atomically writes the prefs file (temp + rename in the same dir)
// so a concurrent reader never observes a partial document, mirroring the CSV
// writer's durability contract.
func saveUIPrefs(path string, p UIPrefs) error {
	if path == "" {
		return nil
	}
	uiPrefsMu.Lock()
	defer uiPrefsMu.Unlock()
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	data, err := json.Marshal(p)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".ui-prefs-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer func() {
		if tmpName != "" {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	tmpName = ""
	return nil
}

// applyUIPrefs overlays the durable per-user view preferences onto state. Called
// on every Mount and OnConnect (exactly like applyLLMStatus) so these fields are
// always sourced from disk — the single source of truth — regardless of what the
// relaunch-wiped session store held. Dropped fields would otherwise come back
// zeroed on a reconnect.
func (c *HandcarController) applyUIPrefs(state *HandcarState) {
	p := loadUIPrefs(c.UIPrefsPath)
	state.SchemeName = p.SchemeName
	state.ThemeMode = p.ThemeMode
	state.FocusMode = p.FocusMode
	state.TocCollapsed = p.TocCollapsed
	state.FileView = p.FileView
	state.ShowBoxes = p.ShowBoxes
	state.UnfoldMechanical = p.UnfoldMechanical
	state.HideWhitespace = p.HideWhitespace
	state.RawMarkdown = p.RawMarkdown
	state.RawHTML = p.RawHTML
	state.QueueGlobal = p.QueueGlobal
	state.DisabledChecks = p.DisabledChecks
	state.Editor = p.Editor
	state.EditorTemplate = p.EditorTemplate
	state.EditorSSHHost = p.EditorSSHHost
	state.TrustedVale = p.TrustedVale
	state.TrustedSiteRun = p.TrustedSiteRun
	state.AutoLearnOff = p.AutoLearnOff
	state.SuggestOff = p.SuggestOff
	state.LearnEditsOff = p.LearnEditsOff
	state.AutoAcceptOff = p.AutoAcceptOff
	state.AgentPointersOff = p.AgentPointersOff
}

// LearnEditsOff reports whether the preferences at path turn "Learn from my
// edits" off, for a command that runs outside the server.
func LearnEditsOff(path string) bool { return loadUIPrefs(path).LearnEditsOff }

// savePrefs persists the current view-style preferences to the per-user prefs
// file. Every view-toggle action calls it so the choice survives reload and
// relaunch. Best-effort: a write error is logged, not surfaced — a failed prefs
// write must not fail the toggle the user just made.
func (c *HandcarController) savePrefs(state HandcarState) {
	if err := saveUIPrefs(c.UIPrefsPath, UIPrefs{
		SchemeName:       state.SchemeName,
		ThemeMode:        state.ThemeMode,
		FocusMode:        state.FocusMode,
		TocCollapsed:     state.TocCollapsed,
		FileView:         state.FileView,
		ShowBoxes:        state.ShowBoxes,
		UnfoldMechanical: state.UnfoldMechanical,
		HideWhitespace:   state.HideWhitespace,
		RawMarkdown:      state.RawMarkdown,
		RawHTML:          state.RawHTML,
		QueueGlobal:      state.QueueGlobal,

		DisabledChecks: state.DisabledChecks,
		Editor:         state.Editor,
		EditorTemplate: state.EditorTemplate,
		EditorSSHHost:  state.EditorSSHHost,
		TrustedVale:    state.TrustedVale,
		TrustedSiteRun: state.TrustedSiteRun,
		AutoLearnOff:   state.AutoLearnOff,
		SuggestOff:     state.SuggestOff,
		LearnEditsOff:  state.LearnEditsOff,
		AutoAcceptOff:  state.AutoAcceptOff,

		AgentPointersOff: state.AgentPointersOff,
	}); err != nil {
		slog.Warn("savePrefs", "err", err)
	}
}

// CheckPrefs is the user's disabled checks and whether repo's Vale config is
// trusted, for `handcar check`, which honours the same choices the panel makes.
func CheckPrefs(prefsPath, repo string) (disabled []string, trustVale bool) {
	p := loadUIPrefs(prefsPath)
	return p.DisabledChecks, slices.Contains(p.TrustedVale, repo)
}

// ThemeChoice is the saved scheme and mode, with the names a switcher shows
// for each and for what a click moves it to.
type ThemeChoice struct {
	Scheme, Mode                 string // as .theme-root carries them
	SchemeLabel, NextSchemeLabel string
	ModeLabel, NextModeLabel     string
}

func themeChoice(s HandcarState) ThemeChoice {
	return ThemeChoice{Scheme: s.DataScheme(), Mode: s.DataMode(),
		SchemeLabel: s.SchemeLabel(), NextSchemeLabel: s.NextSchemeLabel(),
		ModeLabel: s.ThemeModeLabel(), NextModeLabel: s.NextThemeModeLabel()}
}

// ThemeChoiceAt is the theme saved at path, for a page outside a review that
// shows the review's two theme buttons.
func ThemeChoiceAt(path string) ThemeChoice {
	p := loadUIPrefs(path)
	return themeChoice(HandcarState{SchemeName: p.SchemeName, ThemeMode: p.ThemeMode})
}

// CycleSavedTheme moves the theme saved at path one step on, as the review's
// buttons do: what is "scheme" or "mode". The reviewer's other preferences
// are kept.
func CycleSavedTheme(path, what string) error {
	p := loadUIPrefs(path)
	s := HandcarState{SchemeName: p.SchemeName, ThemeMode: p.ThemeMode}
	switch what {
	case "scheme":
		p.SchemeName = s.NextScheme()
	case "mode":
		p.ThemeMode = s.NextThemeMode()
	default:
		return fmt.Errorf("unknown theme setting %q", what)
	}
	return saveUIPrefs(path, p)
}

// AutoAccept reports whether learnings from a job are accepted without asking,
// as the reviewer's "Accept automatically" setting at path says.
func AutoAccept(path string) bool { return !loadUIPrefs(path).AutoAcceptOff }

// QuizBlock reports the reviewer's quiz setting at path: true holds a run's
// push until every quiz answer is right.
func QuizBlock(path string) bool { return loadUIPrefs(path).QuizBlock }
