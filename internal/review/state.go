package review

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/livetemplate/prereview/gitdiff"
	"github.com/livetemplate/prereview/internal/checks"
	"github.com/livetemplate/prereview/internal/library"
	"github.com/livetemplate/prereview/internal/skills"
)

// PrereviewState is the per-session state cloned by livetemplate. Fields
// tagged `lvt:"persist"` survive WebSocket reconnects (browser refresh, etc.)
// so the user doesn't lose their selected file or comment draft if the page
// reloads.
type PrereviewState struct {
	// Session identity — set once by main.go, never mutated.
	RepoPath  string `json:"repo_path"  lvt:"persist"`
	Base      string `json:"base"       lvt:"persist"`
	StartedAt string `json:"started_at" lvt:"persist"`
	CSVPath   string `json:"csv_path"   lvt:"persist"`
	Version   string `json:"version"    lvt:"persist"`

	// External (proxy) mode — `prereview --external <url>`. When true the
	// session reviews a live local website framed through the reverse proxy
	// instead of files in a repo: there is no git diff and no file list, and
	// comments anchor to URL + region rather than file + line.
	// ProxyBaseURL is the same-host second-origin URL the UI iframes;
	// TargetURL is the upstream the proxy fronts (shown to the user);
	// CurrentURL is the proxied page currently in the iframe, reported by the
	// injected beacon and used to scope which annotations are shown/placed.
	ExternalMode bool   `json:"external_mode"  lvt:"persist"`
	ProxyBaseURL string `json:"proxy_base_url" lvt:"persist"`
	TargetURL    string `json:"target_url"     lvt:"persist"`
	CurrentURL   string `json:"current_url"    lvt:"persist"`

	// LiveView: the live site is the surface picked in a combined session
	// (#114). Persisted so a reconnect mid-annotation stays on Live.
	LiveView bool `json:"live_view" lvt:"persist"`

	// File navigation.
	Files        []gitdiff.FileEntry `json:"files"`
	SelectedFile string              `json:"selected_file" lvt:"persist"`
	CurrentDiff  *gitdiff.FileDiff   `json:"current_diff"`

	// SingleFile is the session's review SCOPE: in single-file mode it is the one
	// reviewable file, and "" in a directory / git review (which scopes to nothing).
	// Mirrored from the controller every Mount — the controller owns it.
	//
	// Deliberately NOT lvt:"persist": a persisted copy could ride a session store
	// into a relaunch pointed at a DIFFERENT file and silently scope the review to
	// the wrong document. Disk (the CLI target) is the only source of truth.
	//
	// It is not SelectedFile: that is a cursor the reviewer moves, and a directory
	// review's all-comments view is SUPPOSED to span every file. See inScope.
	SingleFile string `json:"single_file"`

	// Checks (checks M1): the displayed file's checker results, attached by
	// applyChecks whenever the live view's diff changes (showDiff) — never on the
	// shared cached FileDiff. ReviewChecks is every changed file's results for the
	// Checks page (applyReviewChecks). SelectedCheck (the one check drawn inline)
	// and FindingCursor are per-session view state; DisabledChecks and the editor
	// choice are durable per-user prefs (ui-prefs.json).
	Checks        *FileChecks   `json:"checks"`
	ReviewChecks  *ReviewChecks `json:"review_checks"`
	SelectedCheck string        `json:"selected_check" lvt:"persist"`
	// CheckStripOpen: the failing-checks bar shows its pills, not just the
	// one-line summary. Server-side (a <details> would close on every update).
	CheckStripOpen bool `json:"check_strip_open" lvt:"persist"`
	// HiddenFindings are finding cards you folded this session (findingKey).
	HiddenFindings []string `json:"hidden_findings"`
	FindingCursor  int      `json:"finding_cursor"`
	// The Checks page (the Library frame, Checks tab): open state and its filters.
	// Session view state, never ui-prefs: a filter carried into the next review
	// would hide its failures.
	ShowLibrary    bool   `json:"show_library"`
	ChecksQuery    string `json:"checks_query"`
	ChecksStatus   string `json:"checks_status"`   // "" (all) | fail | error | pass | off
	ChecksSource   string `json:"checks_source"`   // "" (all) | builtin | user | vale
	ChecksCategory string `json:"checks_category"` // "" (all) or a category label
	ChecksFile     string `json:"checks_file"`     // "" (every file) or one path
	ExpandedCheck  string `json:"expanded_check"`
	// CheckHistory is the expanded rule file's versions (M3), newest first.
	CheckHistory      []RuleVersion `json:"check_history"`
	ShowPassingGroups bool          `json:"show_passing_groups"`
	// Judges (M2): ChecksKind filters the page to checkers or judges ("" both);
	// JudgeLabels are the reviewer's Agree/Disagree answers (judge-labels.jsonl,
	// keyed labelKey); JudgmentsSeen is the judgments.jsonl fingerprint this tab
	// last applied (the watcher re-applies checks only when it changes).
	ChecksKind string `json:"checks_kind"`
	// JudgeCal is each judge's calibration (M5): only calibrated judges count in n/m.
	JudgeCal       map[string]library.Calibration `json:"judge_cal"`
	JudgeLabels    map[string]string              `json:"judge_labels"`
	JudgmentsSeen  string                         `json:"judgments_seen"`
	DisabledChecks []string                       `json:"disabled_checks"`
	Editor         string                         `json:"editor"`
	EditorTemplate string                         `json:"editor_template"`
	EditorSSHHost  string                         `json:"editor_ssh_host"`
	TrustedVale    []string                       `json:"trusted_vale"`
	TrustedSiteRun map[string]string              `json:"trusted_site_run"`
	// SiteRunAsk is the .prereview.yml `run:` commands waiting for your trust:
	// the page asks before prereview starts them (#299). Empty once answered.
	SiteRunAsk []string `json:"site_run_ask"`

	// The Library's Learnings tab (checks M3). LibraryTab is "" (Learnings, the
	// first tab) or "checks". Learnings is the folded log, carried only while that
	// tab is open; LearnNew is how many are proposed (the toolbar badge, on every
	// tab); LearnStore is this review's store, so its evidence reads "this review".
	// The filters are session view state, like the Checks page's.
	LibraryTab  string             `json:"library_tab"`
	Learnings   []library.Learning `json:"learnings"`
	LearnNew    int                `json:"learn_new"`
	LearnStore  string             `json:"learn_store"`
	LearnStatus string             `json:"learn_status"` // "" = proposed
	LearnScope  string             `json:"learn_scope"`  // "" = every scope
	LearnEdit   string             `json:"learn_edit"`   // the card being edited
	// SkillsTab is the Library's Skills tab (checks M4), built while it's open.
	SkillsTab *SkillsTab `json:"skills_tab"`
	// ShortcutsTab is the Library's Shortcuts tab (#204), built while it's open.
	ShortcutsTab  *ShortcutsTab `json:"shortcuts_tab"`
	BenchTab      *BenchTab     `json:"bench_tab"`      // the Benchmarks tab (M5), built while it's open
	ExpandedSkill string        `json:"expanded_skill"` // the skill whose history shows
	// First launch (M3): the past reviews the scan found (carried only while the
	// card can show), the ones you unticked, whether the offer was answered on
	// this machine, and whether the Learnings tab's "Read past reviews" reopened it.
	BootStores    []library.StoreInfo `json:"boot_stores"`
	BootScanned   bool                `json:"boot_scanned"`
	BootSkip      []string            `json:"boot_skip"`
	Bootstrapped  bool                `json:"bootstrapped"`
	BootOpen      bool                `json:"boot_open"`
	AutoLearnOff  bool                `json:"auto_learn_off"`  // ui-prefs: "Learn after each review" off
	AutoAcceptOff bool                `json:"auto_accept_off"` // ui-prefs: "Accept automatically" off
	// AgentPointersOff: ui-prefs, "Tell agents to use these skills" off.
	AgentPointersOff bool `json:"agent_pointers_off"`
	// LearnReading: this review has a learning job open (the background learner
	// is reading, or will). LearnStalled: it has waited with no learner running.
	LearnReading bool `json:"learn_reading"`
	LearnStalled bool `json:"learn_stalled"`
	// LearnAdded is the learnings accepted for you (a learning job with
	// auto-accept on) since you last saw them: the notice in every tab, until closed.
	LearnAdded []LearnedRef `json:"learn_added"`

	// Artifact versioning (#90). Versions is the selected file's version
	// timeline (newest first), populated from the version store each Mount /
	// version action for the Versions panel. When ViewingVersion is true the
	// right pane shows a historical version (VersionViewSeq) of SelectedFile
	// read-only instead of the live diff — CurrentDiff holds the rendered
	// historical content. ViewingVersion is deliberately NOT lvt:"persist": it
	// is a transient view mode that every live-diff rebuild (Mount, SelectFile,
	// RefreshDiff) must clear, so a reconnect or background re-render lands back
	// on the live diff rather than stale history mislabeled as current.
	Versions       []VersionListItem `json:"versions"`
	ViewingVersion bool              `json:"viewing_version"`
	VersionViewSeq int               `json:"version_view_seq"`
	// VersionViewDiff distinguishes the two historical views: false = the version's
	// content read-only ("View"), true = that version diffed against the current
	// file ("Diff vs current"). Only meaningful while ViewingVersion.
	VersionViewDiff bool `json:"version_view_diff"`

	// AgentPaused mirrors the .prereview/paused marker: a rollback force-pauses
	// the agent so it stops applying while the reviewer re-steers (#90). Read
	// from disk each Mount; M2's continuous drain gates emission on it.
	AgentPaused bool `json:"agent_paused"`

	// Two-click selection (anchor → end). 0 = nothing selected; first
	// click sets both to the same line; second click moves end; third
	// click reseats anchor.
	SelectionAnchor int    `json:"selection_anchor" lvt:"persist"`
	SelectionEnd    int    `json:"selection_end"    lvt:"persist"`
	SelectionSide   string `json:"selection_side"   lvt:"persist"` // "new"|"old"|"both"

	// SelectionFromCol/ToCol/Text hold the in-progress CHARACTER range for a
	// kind=text comment (composer CommentMode == "text"): rune offsets into
	// FromLine/ToLine and the exact selected substring, set by SelectText
	// (dispatched from the client's lvt-fx:text-select directive) and cleared
	// by AddComment / ClearSelection / SelectFile. Persisted so the composer
	// survives a WebSocket reconnect mid-compose.
	SelectionFromCol int    `json:"selection_from_col" lvt:"persist"`
	SelectionToCol   int    `json:"selection_to_col"   lvt:"persist"`
	SelectionText    string `json:"selection_text"     lvt:"persist"`

	// Comment composer.
	DraftBody string `json:"draft_body" lvt:"persist"`

	// CommentMode flags whether the open composer is targeting a line
	// range ("" — the historical default, paired with SelectionAnchor),
	// the whole file ("file" — SelectionAnchor stays 0), or an image
	// region ("area" — paired with SelectionArea). Persisted so a
	// WebSocket reconnect mid-composer doesn't drop the user back to
	// the file head.
	CommentMode string `json:"comment_mode" lvt:"persist"`

	// SelectionArea holds the in-progress rectangle, as 0..1 fractions:
	// of the image for a kind=area comment (SelectImageArea), of the page
	// for a live-site region (SelectRegion), or of an HTML preview for a
	// box drawn with a line comment (SelectBlock; saved in the anchor).
	// Cleared by AddComment / ClearSelection / SelectFile, and a box by any
	// other line selection. Persisted so the pending overlay re-appears
	// after a WebSocket reconnect.
	SelectionArea Area `json:"selection_area" lvt:"persist"`

	// RegionSelectArmed gates the "draw a box to comment" overlay over a
	// preview (image / rendered HTML / code). Off by default so a one-
	// finger gesture scrolls the page normally; the "Select region" toggle
	// flips it on, the overlay then captures the drag, and capturing a
	// region (SelectImageArea / SelectBlock) disarms it again so the
	// composer shows and scrolling returns. Persisted so a reconnect
	// mid-selection doesn't silently disarm the overlay.
	RegionSelectArmed bool `json:"region_select_armed" lvt:"persist"`

	// Comments accumulated during this session.
	Comments []Comment `json:"comments"`

	// Suggestions are the LLM's proposed edits (issue #98), loaded from the
	// agent-owned .prereview/suggestions.jsonl on every Mount (like Comments from
	// the CSV — not lvt:"persist"; the file is the source of truth). Rendered
	// inline as suggestion boxes on the selected file.
	Suggestions []Suggestion `json:"suggestions"`

	// Decisions are the reviewer's recorded verdicts on suggestions (issue #98
	// Phase 2), loaded from the server-owned .prereview/suggestion-decisions.jsonl
	// every Mount (the file is the source of truth — not lvt:"persist"). Overlaid
	// onto suggestions by ID + content fingerprint in DecisionsBySuggestion.
	Decisions []SuggestionDecision `json:"decisions"`

	// Applied is the set of accepted-suggestion ids the agent has WRITTEN to disk
	// (#159), loaded from the agent-owned .prereview/applied.jsonl every Mount (not
	// lvt:"persist"). Flips an accepted suggestion's card from "accepted (pending
	// apply)" to "applied", and drops it from the agent's actionable snapshot.
	Applied map[string]bool `json:"applied"`

	// Hidden is the reviewer's hidden-from-view suggestion set, loaded from the
	// server-owned .prereview/hidden-suggestions.jsonl every Mount (the file is
	// the source of truth — not lvt:"persist"). A pure view filter applied in
	// visibleSuggestions, fingerprint-gated so a revised suggestion reappears.
	Hidden []HiddenSuggestion `json:"hidden_suggestions"`

	// ThreadEntries are the #149 conversation entries on comments/suggestions —
	// the agent's "what I did" notes (and, later, reviewer replies) — loaded from
	// the append-only thread sidecars every Mount (the files are the source of
	// truth — not lvt:"persist"). Grouped by target ID in Threads() for render.
	ThreadEntries []ThreadEntry `json:"thread_entries"`

	// ShowMoreShortcuts shows every chip in the open comment box, past the first
	// four (More, #275). Opening a box folds it back. Session view state.
	ShowMoreShortcuts bool `json:"show_more_shortcuts"`

	// QuizPrompts is the #191 quiz-prompt library — built-ins plus the user's
	// ~/.config/prereview/quizzes/ overlay — loaded every Mount like Prompts.
	// The Understand page's Quiz tab shows one button per prompt.
	QuizPrompts []Prompt `json:"quiz_prompts"`
	// ExplainPrompts is the #115 walkthrough-prompt library, loaded like
	// QuizPrompts. The first one is what "Explain this change" sends.
	ExplainPrompts []Prompt `json:"explain_prompts"`

	// Shortcuts are the composer's one-tap chips (#204), loaded each Mount in the
	// order they show (most used first). ComposerNonce is bumped only by a chip tap:
	// it's in the composer's data-key, so the tap remounts the composer with the new
	// text (the focused textarea is otherwise never written).
	Shortcuts     []Shortcut `json:"shortcuts"`
	ComposerNonce int        `json:"composer_nonce"`

	// ReplyingID is the comment/suggestion whose inline reply form is open (#149;
	// mirrors EditingCommentID); ReplyDraft holds the in-progress reply so it
	// survives reconnects. Empty = no reply form open.
	ReplyingID string `json:"replying_id" lvt:"persist"`
	ReplyDraft string `json:"reply_draft" lvt:"persist"`

	// UI status.
	LastSaved string `json:"last_saved"`

	// EnqueueTick is a monotonic counter bumped ONLY when a comment genuinely
	// enters the queued set (a new saved comment, or an explicit (re)enqueue) —
	// never on edit / resolve / delete / reconnect. It drives the Queue button's
	// one-shot "just queued" pulse (#129): the button's id embeds this tick, so a
	// bump changes the id, morphdom recreates the node, and the client's
	// lvt-fx:animate scan re-fires (the effect is once-per-node-identity, so a
	// persistent button would otherwise animate only once). Persisted so a
	// reconnect restores the same tick → same id → no spurious pulse.
	EnqueueTick int `json:"enqueue_tick" lvt:"persist"`

	// LLMState mirrors the agent's inbound status signal
	// (.prereview/llm-status.json): "working" while the agent applies a snapshot
	// batch, "done" once finished, "" idle. LLMMessage is the optional detail
	// shown in the pill. Written by the agent (skill), watched by the server, and
	// pushed to every open tab via the llm-status watcher → LLMStatusChanged
	// fan-out; also refreshed from the file on each connect so a late/reconnecting
	// tab shows current status. Not persisted — the file is the source of truth
	// (like Comments), re-read every connect. (The file also carries updated_at;
	// it's a debug field, not surfaced in the UI, so it isn't mirrored here.)
	LLMState   string `json:"llm_state"`
	LLMMessage string `json:"llm_message"`

	// Agent is the observed queue consumer (#194), copied from the watcher by
	// applyAgentCursor. Drives AgentPhase.
	Agent AgentPresence `json:"agent"`

	// PendingRefresh is set when the agent's status transitions working→done:
	// the agent just edited files, so this tab's diff is now stale. It drives a
	// non-intrusive "Changes applied — Refresh diff" affordance the user clicks
	// to reload (RefreshDiff), preserving scroll + any in-progress draft until
	// then. Per-connection and NOT persisted: a reconnect re-runs Mount, which
	// rebuilds the diff fresh, so the nudge is moot after a reload.
	PendingRefresh bool `json:"pending_refresh"`

	// SeenReviewedGen is the controller's reviewedGen this tab last rebuilt its
	// diff at (set in Mount). LLMStatusChanged nudges PendingRefresh when the
	// controller's reviewedGen has moved past it — i.e. the reviewed file was
	// edited on disk since this tab last rendered, with no agent command. Not
	// persisted; Mount resets it.
	SeenReviewedGen int64 `json:"-"`

	// Editing is Editing mode (#304): the open file shows as an editor, and a
	// click puts the caret instead of selecting a line. EditIDs are the line ids
	// of the open file's buffer, in order; the controller refreshes them whenever
	// the live diff changes. EditOffReason is set when the file's content can't
	// be edited (too large, not text).
	Editing bool     `json:"editing" lvt:"persist"`
	EditIDs []string `json:"-"`
	// EditTexts are the buffer's line texts, beside EditIDs. The edit view shows
	// these: an edit op applies to the buffer, so the rows must mirror it even
	// when the diff on screen is a moment behind the file.
	EditTexts     []string `json:"-"`
	EditOffReason string   `json:"-"`
	// ViewMid is the source line at the middle of the viewport, from the last
	// viewport report, with the file it belongs to. A switch between Reviewing
	// and Editing centers that line in the other view. EditScrollID is the
	// one-shot scroll target in the edit view: the id of that line's row.
	ViewMid      viewMid `json:"-"`
	EditScrollID string  `json:"-"`
	// editPath is the file EditAck counts for; syncEditing zeroes the ack when
	// the file on screen changes.
	editPath string
	// SeenOutsideSeq is the controller's outsideSeq this tab last showed, and
	// OutsideEditNote the file header's note while the hold comes from a save
	// in another editor.
	SeenOutsideSeq  int64  `json:"-"`
	OutsideEditNote string `json:"outside_edit_note"`
	// HoldOn and AgentWorks are who has the turn (hold.go), copied from the
	// controller on every status fan-out. HoldOn: the reviewer is editing and
	// the agent waits. AgentWorks: a batch is out and the editor is read-only.
	HoldOn     bool `json:"hold_on"`
	AgentWorks bool `json:"agent_works"`
	// UnlockAsk is the open question of the lock button: pause the agent and
	// edit now?
	UnlockAsk bool `json:"unlock_ask"`
	// EditEscArmed is set by one Esc in Editing mode with nothing else to
	// close; a second Esc then leaves the mode. An edit in between disarms it.
	EditEscArmed bool `json:"-"`
	// EditChanges is each editor line's change against the base, as its row's
	// CSS classes, beside EditIDs; nil when it is not known (edit_changes.go).
	EditChanges []string `json:"-"`
	// EditRecords is the store's records of the reviewer's rewrites, by id,
	// loaded while a question from the learner cites one (learnerask.go).
	EditRecords map[string]library.EditRecord `json:"-"`
	// editRecordsSeen is the fingerprint of the records file EditRecords was
	// read from.
	editRecordsSeen string
	// EditClosed holds the cards that arrived while this tab was in Editing mode
	// and that the reviewer has not opened: a suggestion by its id, a question
	// set by closedQuestionKey (#304 M3, M4). Each shows as one line, so a card
	// does not push the text being written. Leaving Editing mode empties it.
	EditClosed map[string]bool `json:"-"`
	// editOpened is the suggestion Show last opened in the edit view, and when.
	// The open card's Hide button lands where Show was, so a second tap on the
	// same spot (a double tap, or the tap a phone repeats) would hide the card
	// the reviewer has just asked to see: tapThrough refuses that Hide.
	editOpened   string
	editOpenedAt time.Time
	// SuggestOff mirrors the "Suggest as I write" preference (ui-prefs), stored
	// as off so that on is the zero value.
	SuggestOff bool `json:"suggest_off"`
	// LearnEditsOff mirrors the "Learn from my edits" preference (ui-prefs),
	// stored as off so that on is the zero value.
	LearnEditsOff bool `json:"learn_edits_off"`
	// EditWrites counts the writes prereview made into the open file for an
	// accepted or reverted suggestion. The editor drops its undo steps when it
	// changes: undo must not take back such a write (Revert on the card does).
	EditWrites int `json:"-"`
	// EditAck is the seq of the last edit op the server applied for this tab
	// (#304). The editor keeps a row it typed in until the ack reaches its op.
	EditAck int `json:"edit_ack"`
	// EditsSettling is true while the watcher has seen reviewed-file edits that
	// have not settled yet and the agent isn't "working" (its pill already says
	// so). It replaces the Refresh bar with a notice that has no button, so the
	// reviewer isn't invited to refresh into a half-applied state (#198).
	EditsSettling bool `json:"edits_settling"`

	// Mobile drawer visibility. Persisted so a reconnect mid-drawer doesn't
	// surprise the user with a closed drawer. The desktop CSS ignores this
	// field (sidebar is always visible above 900px).
	FileDrawerOpen bool `json:"file_drawer_open" lvt:"persist"`

	// TocCollapsed hides the desktop table-of-contents sidebar (the right
	// column, rendered only for Markdown with headings). Independent of the
	// left drawer and of Focus mode — #137 wants per-side collapse control.
	// A durable per-user view preference like FocusMode (its per-side twin),
	// sourced from disk via uiprefs so it survives the relaunch-per-review
	// workflow; the desktop CSS ignores it below 900px, where the TOC is a
	// modal, not a column.
	TocCollapsed bool `json:"toc_collapsed"`

	// AnnoDrawerOpen toggles the --external annotations sidebar. Collapsed by
	// default (zero value) so the framed live site gets the full width —
	// especially on a phone; the header "Annotations (N)" button opens it.
	// Persisted so the choice survives a reconnect.
	AnnoDrawerOpen bool `json:"anno_drawer_open" lvt:"persist"`

	// FocusedCommentID is the region annotation the user tapped in the
	// sidebar; its on-page pin renders highlighted, and the client asks the
	// iframe (via the beacon) to navigate to its page + scroll it into view.
	// FocusSeq changes on every focus so re-tapping the same annotation
	// re-triggers the client even when the id is unchanged.
	FocusedCommentID string `json:"focused_comment_id" lvt:"persist"`
	FocusSeq         int    `json:"focus_seq"          lvt:"persist"`

	// AgentMode is mirrored from the controller (set by --agent flag) into state
	// in Mount so the template can branch the top-bar controls between the Queue
	// (Pause/Resume) + "End session" agent UI and the standalone "Quit" button.
	// In agent mode each queue mutation emits a JSON snapshot and End
	// session emits the terminating end event. Not persisted — the
	// controller is the source of truth; Mount refreshes it every connect.
	AgentMode bool `json:"agent_mode"`
	// SessionName tells this review apart from the reviewer's others: the
	// toolbar's first item on a desktop, and the tab's title. Set at launch.
	SessionName string `json:"session_name,omitempty" lvt:"persist"`
	// RunStep and RunTitle head a review `prereview exec` opened; both empty
	// otherwise. Set once at launch.
	RunStep  string `json:"run_step,omitempty" lvt:"persist"`
	RunTitle string `json:"run_title,omitempty" lvt:"persist"`
	// NextStep names what the agent does once the reviewer is done, such as
	// "Commit" or "Start building" (--next, or exec's header). Its button is
	// the one way to approve: tapping it ends the review approved. Empty
	// offers End session only, and the agent asks what comes next.
	NextStep string `json:"next_step,omitempty" lvt:"persist"`
	// ConfirmNextStep shows the dialog that asks before the next step while
	// something on the page still waits on the reviewer (NextStepWaits).
	ConfirmNextStep bool `json:"confirm_next_step,omitempty"`
	// CopyOf is the folder the reviewed files are a copy of, kept in step by
	// `prereview exec` (--copy-of); empty otherwise. The files are edited
	// there, never here.
	CopyOf string `json:"copy_of,omitempty" lvt:"persist"`

	// SkillNotice is the launch's skill sync results (#208), mirrored from the
	// controller at Mount: the banner that says which agents' prereview skill was
	// refreshed (reload it there) or left alone. Mount refreshes it every connect.
	SkillNotice []skills.ClientSync `json:"skill_notice,omitempty"`

	// NoGit is mirrored from the controller (set when the path is a single
	// file or a non-git directory) into state in Mount so the template
	// can hide the base/branch picker — there are no refs to compare
	// against. Not persisted; the controller is the source of truth.
	NoGit bool `json:"no_git"`

	// Quitting flips true when the user clicks Quit. The template renders
	// a "Server stopping…" banner; ~250ms later the HTTP server actually
	// shuts down (giving the framework time to flush the render).
	Quitting bool `json:"quitting"`

	// SessionEnded flips true when the user clicks "End session" in stream
	// mode. Like Quitting it precedes a delayed graceful shutdown, but the
	// banner wording differs ("session ended") and EndSession also emits the
	// terminating end stream event before shutting down.
	SessionEnded bool `json:"session_ended"`
	// SessionApproved is set with SessionEnded by Approve and end (#278); it picks
	// the banner wording.
	SessionApproved bool `json:"session_approved"`

	// EditingCommentID is set when the user has tapped Edit on an existing
	// comment. The composer label changes to "Editing comment on L28"
	// instead of "Comment on L28" so it's clear the next save replaces
	// rather than appends. Cleared by AddComment, ClearSelection.
	// Persisted so the edit mode survives a WebSocket reconnect — iPhone
	// Safari drops the WS aggressively on tab/app switch. Without persist,
	// AddComment would see EditingCommentID="" after the reconnect and
	// append a new comment instead of updating in place.
	EditingCommentID string `json:"editing_comment_id" lvt:"persist"`

	// ReanchorCommentID is set when the user taps "Re-anchor here" on an
	// outdated comment. The next line/range they select + Save re-points
	// that comment (and re-captures its content anchor) instead of
	// appending. Mutually exclusive with EditingCommentID. Persisted for
	// the same reconnect-resilience reason. Cleared by AddComment /
	// ClearSelection.
	ReanchorCommentID string `json:"reanchor_comment_id" lvt:"persist"`

	// LastDeletedComment holds the most recently deleted comment so the
	// user can undo. Cleared by ANY other mutation (add, edit, another
	// delete, hand off, quit) so the undo affordance can't surprise the
	// user later with state from minutes ago.
	LastDeletedComment *Comment `json:"last_deleted_comment"`

	// LastResolvedIDs is what the Annotations page's Resolve all just
	// resolved, so its notice can undo exactly those. Cleared with
	// LastDeletedComment (clearUndo) and by closing the screen.
	LastResolvedIDs []string `json:"last_resolved_ids"`

	// ViewedFiles are the files marked viewed whose content still matches what
	// was viewed; ChangedSinceViewed the marked ones that changed since (#115
	// B3, GitHub's convention). Derived from .prereview/viewed.json on Mount
	// (applyViewed), so a mark survives a relaunch.
	ViewedFiles        map[string]bool `json:"viewed_files"`
	ChangedSinceViewed map[string]bool `json:"changed_since_viewed"`
	// SinceLook is each file's baseline look this session (#115 B4): what it
	// showed the last time it was on screen, when it has changed since. Kept
	// across reconnects until dismissed. SinceLookAdded/Removed are the open
	// file's lines added since and how many were removed (applySinceLook).
	SinceLook        map[string]FileMark `json:"since_look" lvt:"persist"`
	SinceLookAdded   []int               `json:"since_look_added"`
	SinceLookRemoved int                 `json:"since_look_removed"`

	// Read progress (#128), keyed by file path. ReadThrough is the furthest
	// new-side line number the reviewer has scrolled past (a high-water mark →
	// lines at/above it render "read"). LastReadTopKey is the topmost visible line
	// key at the last report → the scroll-restore target when the file is
	// re-opened. Both are reported by the client's lvt-fx:viewport-report directive
	// and persisted so they survive a reconnect within the review session. See
	// readprogress.go.
	ReadThrough    map[string]int    `json:"read_through" lvt:"persist"`
	LastReadTopKey map[string]string `json:"last_read_top_key" lvt:"persist"`

	// ScrollToReadKey is the transient scroll-restore target: SelectFile sets it to
	// the file's LastReadTopKey so the browser re-opens where the reviewer left off.
	// NOT persisted — a one-render nudge (like ScrollToCommentID), cleared once the
	// reviewer scrolls (ReportViewport) so a re-render can't yank them back.
	ScrollToReadKey string `json:"scroll_to_read_key"`

	// FileFilter is the case-insensitive substring filter for the file
	// drawer. Persisted so a refresh doesn't drop the filter.
	FileFilter string `json:"file_filter" lvt:"persist"`

	// ShowAllFiles controls the drawer scope. Default (false) lists
	// only files that differ from the base — the common review case,
	// and the only sane default on a large repo. When there are zero
	// changed files (clean tree) the scope falls back to all so the
	// list isn't empty. true forces the full tracked-file list so the
	// user can comment on unchanged files too.
	ShowAllFiles bool `json:"show_all_files" lvt:"persist"`

	// ShowAllComments toggles the all-comments overview pane (replaces the
	// diff viewer). Not persisted — closing/reopening the browser starts
	// back in the diff view.
	ShowAllComments bool `json:"show_all_comments"`

	// FocusedHTMLBlock is the HTML preview block (its markdownBlockKey) whose
	// marker was tapped: its cards scroll into view and its comments' boxes
	// show, with their corner bars, until a second tap on the marker, Hide,
	// another jump or a file switch clears it.
	FocusedHTMLBlock string `json:"focused_html_block"`

	// FrontBoxID is the preview box the reviewer tapped last, drawn above the
	// others so overlapping boxes can each be reached. HiddenBoxes are the
	// boxes of the open marker hidden one at a time with Hide; opening or
	// closing a marker clears them. Session only.
	FrontBoxID  string          `json:"front_box_id"`
	HiddenBoxes map[string]bool `json:"hidden_boxes"`

	// CommentListFilter is the Annotations page's Live site chip: "" lists every
	// comment, CommentFilterAnnotations only the live site's (region) ones.
	CommentListFilter string `json:"comment_list_filter"`

	// ShowUnderstand shows the Understand page (#115): the walkthrough of the
	// whole change and the quiz on it (#191), in place of the diff
	// viewer like ShowAllComments. Not persisted, and reset by every navigation
	// action: a view that survives a jump would strand the reviewer somewhere
	// they didn't ask to be. UnderstandTab is "" (Walkthrough) or "quiz".
	ShowUnderstand bool   `json:"show_understand"`
	UnderstandTab  string `json:"understand_tab"`

	// Quizzes are the agent-written comprehension quizzes (.prereview/quiz.jsonl),
	// and QuizAnswers the reviewer's responses keyed "<quizID>\x00<questionID>".
	// Neither is persisted — the files are the source of truth, re-read every
	// Mount and on each watcher tick, exactly like Comments and Suggestions.
	Quizzes     []Quiz                `json:"quizzes"`
	QuizAnswers map[string]QuizAnswer `json:"quiz_answers"`

	// QuestionSets are the agent's questions (.prereview/questions.jsonl) and
	// QuestionAnswers the reviewer's picks keyed questionAnswerKey; QuestionsDone
	// holds the sets the agent marked done (processed.jsonl). Re-read like
	// Quizzes, never persisted. QuestionsSeen is questions.jsonl's fingerprint
	// at the last grounding, so the watcher grounds again only when it moved.
	QuestionSets    []QuestionSet             `json:"question_sets"`
	QuestionAnswers map[string]QuestionAnswer `json:"question_answers"`
	QuestionsDone   map[string]bool           `json:"questions_done"`
	QuestionStatus  map[string]QuestionStatus `json:"question_status"`
	QuestionsSeen   string                    `json:"questions_seen"`
	// QuestionView is the question (tab) each set's card shows, by set id, and
	// QuestionOther the question whose "Something else" box is
	// open. Session-only, like QuizJustAnswered: a reload lands on the first
	// unanswered step.
	QuestionView  map[string]int    `json:"question_view"`
	QuestionOther map[string]string `json:"question_other"`

	// Explanations are the agent's walkthroughs of the change (#115,
	// .prereview/explain.jsonl), newest last, grounded by applyExplain. Re-read
	// like Quizzes, never persisted. ExplainSeen is explain.jsonl's fingerprint at
	// that load, so the watcher reloads only when the file moved.
	Explanations []Explanation `json:"explanations"`
	ExplainSeen  string        `json:"explain_seen"`
	// QuizSeen is quiz.jsonl's fingerprint at the last load (applyQuiz), so the
	// watcher reloads the quizzes only when the file moved.
	QuizSeen string `json:"quiz_seen"`
	// NotExplained is the current walkthrough's check (#115 A4): every changed
	// hunk no step cites, as anchors (notExplained). walkSteps makes it the last
	// step, so the walk visits what the agent left out.
	NotExplained []Anchor `json:"not_explained"`
	// Mechanical is the current walkthrough's foldable hunks per file (#115 A′3):
	// every changed hunk cited only by steps in mechanical concerns. Nil while the
	// walkthrough is stale. MechRevealed holds the folds the reviewer opened this
	// visit (file + "\x00" + hunk key). UnfoldMechanical turns every fold off
	// (a durable view pref, uiprefs.go).
	Mechanical       map[string][]MechHunk `json:"mechanical"`
	MechRevealed     map[string]bool       `json:"mech_revealed"`
	UnfoldMechanical bool                  `json:"unfold_mechanical"`
	// HideWhitespace shows lines that changed only in whitespace as unchanged
	// (#115 B1), in VisibleLines only: CurrentDiff stays the real diff, so no
	// anchor moves. A durable view pref (uiprefs.go).
	HideWhitespace bool `json:"hide_whitespace"`
	// Moves are the change's moved blocks, both ends (#115 B2), from the change
	// index on each Mount.
	Moves []gitdiff.Move `json:"moves"`
	// The walkthrough in progress (#115 A3): WalkExplanation names the one being
	// walked ("" = no walk), so a replaced walkthrough ends the walk instead of
	// landing on a stranger's stop; WalkStep/WalkAnchor is the stop shown
	// (walkPos). DrawerWalkOrder sorts the file drawer by the step that first
	// cites each file. Session view state.
	WalkExplanation string `json:"walk_explanation"`
	WalkStep        int    `json:"walk_step"`
	WalkAnchor      int    `json:"walk_anchor"`
	DrawerWalkOrder bool   `json:"drawer_walk_order"`

	// NavDismissed hides the open-items stepper (#193) for this session. The bar
	// appears whenever the review has open items, so it is not behind a menu, but it
	// must be possible to put away while reading.
	NavDismissed bool `json:"nav_dismissed"`

	// NavSeen records that the open file has had open items since it was opened,
	// so the bar stays (at "0 open") after the last one is decided instead of
	// vanishing under the reviewer and shifting the page. Session-only, and reset
	// when another file opens (resetNav). Set by noteNav.
	NavSeen bool `json:"nav_seen"`

	// AnnFilters is each surface's Annotations filter (annfilter.go), keyed by
	// file path, "live:"+URL, or annListKey. Only changed surfaces are stored.
	AnnFilters map[string]AnnFilter `json:"ann_filters" lvt:"persist"`

	// NavAt is the stepper's cursor: the sort position of the last item it stepped
	// to (nil before the first step). A position, not an index, so "next" after the
	// current item is decided continues from there.
	NavAt *NavPos `json:"nav_at"`

	// NavSteps counts the stepper's steps this session. Each step keys a fresh
	// scroll anchor in the target card (NavAnchor), so the client scrolls even
	// when the step lands on the card it already scrolled to once.
	NavSteps int `json:"nav_steps"`

	// ScrollToItemKey scrolls a suggestion ("sg:<id>") or quiz question ("qz:<id>")
	// into view on the next render, the stepper's counterpart of ScrollToCommentID
	// (comments keep that field, which also drives their focus).
	ScrollToItemKey string `json:"scroll_to_item_key"`

	// QuizJustAnswered holds the answer keys (answerKey) of questions answered in
	// THIS visit. An answered question is collapsed by default (#212), but the one
	// you just answered must stay open so its explanation is in front of you —
	// that reveal is the point of the quiz. Deliberately NOT persisted (like
	// ScrollToCommentID): a reload or reconnect drops it, and the quiz reopens
	// folded. A set, not one ID, so answering Q2 doesn't fold Q1's explanation
	// away mid-quiz. Not ToggledRows: that is row-granular (it would hide an open
	// question on the same row) and persisted (it would re-create #212).
	QuizJustAnswered map[string]bool `json:"quiz_just_answered"`

	// ScrollToCommentID, when non-empty for one render, drives the
	// `lvt-fx:scroll="into-view"` directive on the matching inline-comment.
	// Set by JumpToComment; the framework's one-shot guard
	// (data-lvt-iv-done) prevents repeated scrolls on subsequent renders.
	ScrollToCommentID string `json:"scroll_to_comment_id"`

	// ScrollToHeadingID, when non-empty, drives the
	// `lvt-fx:scroll="into-view"` directive on the MarkdownBlock that
	// contains the heading with this ID. Set by NavigateToHeading (TOC
	// click) so a heading clicked from inside the all-comments overview
	// actually lands the user on that section once ShowAllComments
	// flips back off — the all-comments view replaces the md-view in the
	// DOM, so the rendered markdown is fresh on return and the framework's
	// data-lvt-iv-done guard hasn't been set yet (issue #12).
	ScrollToHeadingID string `json:"scroll_to_heading_id"`

	// URLHashScrollAnchor persists the `h-<anchor>` target from a
	// deep-link URL across renders so the URL bar keeps `:h-<anchor>`
	// even after the scroll completed (shareable link stays valid).
	// Used by `state.URLHash()`. For markdown, the scroll itself routes
	// through the ScrollToHeadingID + ScrollHeadingBlockKey machinery —
	// this field only feeds URL serialisation. (HTML preview renders in
	// one iframe, so it has no block-level scroll target.) Cleared by
	// ClearSelection, by clicking a line, and by SelectFile.
	URLHashScrollAnchor string `json:"url_hash_scroll_anchor" lvt:"persist"`

	// MoreMenuOpen drives the 3-dots overflow menu in the top bar where
	// secondary controls (All comments, Show resolved) live on narrow
	// viewports. Not persisted — closing across a reconnect is the right
	// default; nobody expects an overflow menu to survive a refresh.
	MoreMenuOpen bool `json:"more_menu_open"`

	// TOCOpen drives the mobile Table-of-Contents overlay. On desktop
	// the TOC is always a right sidebar (no state needed); on narrow
	// viewports it lives behind a 3-dots menu item that flips this flag,
	// rendering the heading list as a full-screen overlay. Not persisted
	// for the same reason as MoreMenuOpen.
	TOCOpen bool `json:"toc_open"`

	// KeyHelpOpen drives the keyboard-shortcuts help overlay, toggled by
	// the "?" key or the toolbar help button (both dispatch
	// toggleKeyboardHelp). Esc closes it via ClearSelection. Not persisted —
	// a refresh shouldn't reopen a help panel.
	KeyHelpOpen bool `json:"key_help_open"`

	// SearchOpen drives the cmd+k search palette (issue #91), toggled by the
	// Mod+k binding / the toolbar magnifier (openSearch) and closed by Esc
	// (ClearSelection) or the close button. SearchQuery is the live-debounced
	// text; SearchScopeAll switches between the changed set (default) and all
	// files; SearchHits is the computed result list (filled by the controller —
	// a zero-arg state method can't reach loadDiffCached). None persisted: a
	// reopened tab shouldn't resurrect a stale palette (mirrors KeyHelpOpen).
	SearchOpen     bool        `json:"search_open"`
	SearchQuery    string      `json:"search_query"`
	SearchScopeAll bool        `json:"search_scope_all"`
	SearchHits     []SearchHit `json:"search_hits"`

	// RevealFile is a search-jump's transient "show this file's full RAW source"
	// override: JumpToSearchResult sets it to the hit's path so the exact matched
	// line exists in the DOM to scroll to — even in an unchanged region diff-view
	// would fold, and even for Markdown/HTML (which otherwise render as blocks /
	// preview with no L<old>-<new> rows). Honoured by Revealing() → VisibleLines
	// (full file) + ShowRenderedMarkdown/ShowRenderedHTML (fall to line view). It
	// deliberately does NOT touch the durable FileView pref. Cleared on SelectFile
	// so it never leaks onto later navigation. Not persisted.
	RevealFile string `json:"reveal_file"`
	// RevealSelectedFile scrolls the open file's row into view in the file
	// list: set when a file opens, cleared when it was opened from the list.
	RevealSelectedFile bool `json:"reveal_selected_file"`

	// CursorKey is the data-key ("L<old>-<new>") of the diff line the keyboard
	// line cursor is on. ArrowUp/ArrowDown move it (CursorUp/CursorDown); the
	// matching line button is highlighted, scrolled into view, and focused
	// (lvt-autofocus) so Enter activates it → the line composer. Empty = no
	// cursor yet (first arrow press seeds it). Not persisted — a transient
	// navigation aid. Reset when the selected file changes.
	CursorKey string `json:"cursor_key"`

	// Flash is a transient status message shown as an auto-dismissing toast —
	// e.g. pressing "r" (Show resolved) when there are no resolved comments,
	// where toggling would otherwise do nothing visible. Set by the action,
	// cleared by clearFlash (auto after a few seconds, or manual dismiss). Not
	// persisted; a refresh shouldn't resurrect a stale notice.
	Flash string `json:"flash"`

	// FileView, when true, turns off the diff overlay: deleted lines are
	// hidden, +/- gutter markers disappear, and add/del row coloring is
	// dropped. The user sees the file as it currently exists in the
	// working tree. Equivalent to GitHub's "View file" toggle. A durable
	// per-user view pref (see uiprefs.go / ShowResolved) — not lvt:"persist".
	// Defaults false (diff is the primary reviewing mode).
	FileView bool `json:"file_view"`

	// RawMarkdown shows a .md/.markdown file as the raw line view
	// instead of the rendered default. Durable per-user view pref (uiprefs.go).
	// Defaults false: Markdown renders by default; the user toggles to raw to
	// see the source lines. Non-Markdown files ignore this.
	RawMarkdown bool `json:"raw_markdown"`

	// RawHTML is the .html/.htm equivalent of RawMarkdown: when true the
	// viewer shows the syntax-highlighted source instead of the
	// sandboxed-iframe preview. Durable per-user view pref (uiprefs.go).
	// Defaults false. Independent of RawMarkdown so a user's preference for one
	// format doesn't drag the other along. Non-HTML files ignore this.
	RawHTML bool `json:"raw_html"`

	// FocusMode, when true, hides both desktop side columns (the file
	// drawer on the left and the TOC sidebar on the right) so the center
	// reading surface gets the full width — a distraction-free reading
	// view for long docs/diffs. Desktop-only in effect: the hiding CSS
	// lives behind the ≥900px media query; on mobile the columns are
	// already overlays/modals, so the flag is a harmless no-op there.
	// Durable per-user view pref (uiprefs.go), like FileView.
	FocusMode bool `json:"focus_mode"`

	// ShowBoxes outlines every annotation's box on the live site and on an HTML
	// file's preview. Off, an annotation is only its corner marker, so it never
	// covers the page; its box is outlined while focused or hovered. Durable
	// per-user view pref (saved as show_live_boxes, its first name).
	ShowBoxes bool `json:"show_live_boxes"`

	// ToggledRows flips a row's annotation cards away from their DEFAULT visibility
	// (#174). Keyed by the same row key the badge renders under: "<line>-<side>" in the
	// diff, "MB-<start>-<end>" in the md-view.
	//
	// The default comes from the annotation's state (#165): an OPEN annotation shows
	// inline, a done/accepted one collapses behind its badge. Toggling a row inverts
	// that — so the green badge keeps its existing "peek the done cards" behaviour, and
	// the yellow badge gains the one it was missing: collapse an open comment/suggestion
	// out of the way to come back to it later, without resolving it.
	//
	// SERVER state, not a client-only class. The previous `peek-done` was toggled purely
	// in the browser, and since the server never emitted it, any re-render morphed it
	// away — silently re-collapsing a card the reviewer had just opened (#173). The
	// client still toggles optimistically for instant feedback on a phone; the server
	// emits the authoritative class and the morph converges on it.
	//
	// lvt:"persist" (session), NOT durable on disk: it survives a reload/reconnect, but a
	// relaunch starts clean. A collapsed-but-OPEN annotation is still unresolved work —
	// carrying yesterday's hidden pile into a new session would quietly conceal it.
	//
	// View-only: a collapsed annotation is still queued for the agent. This changes what
	// the reviewer sees, never what the agent is handed.
	//
	// The VALUE is the row's default state when the reviewer toggled it (rowStateOpen /
	// rowStateCollapsed). A toggle is a flip AWAY FROM a specific default, so it expires the
	// moment that default changes — see RowToggled. Without this, peeking a done card and
	// then undoing its verdict left the row still "flipped", which now meant HIDE: the
	// suggestion the reviewer was working on vanished from under them.
	ToggledRows map[string]string `json:"toggled_rows" lvt:"persist"`

	// QueueGlobal widens the queue panel from THIS FILE's work to the whole review's
	// (#171). Default false: the queue answers "what is happening to the document in
	// front of me", which is what it's for in a single-file or doc review. Flip it in
	// a many-file repo review to see the review-wide backlog and jump across files.
	//
	// A VIEW toggle only — it never changes what the agent is handed. The snapshot
	// always carries every actionable item in the review (see EmitSnapshot), so work
	// queued on another file is never stranded by the reviewer's choice of filter.
	// Durable per-user view pref (uiprefs.go).
	QueueGlobal bool `json:"queue_global"`

	// ThemeMode is the Light/Dark/System color-mode preference (issue #60),
	// cycled by the toolbar toggle. "" means System (the default): the page
	// omits the data-mode attribute and follows the OS via prefers-color-scheme
	// (see the Solarized-dark block + /syntax.css). "light"/"dark" force the
	// mode regardless of the OS. Durable per-user view pref (uiprefs.go).
	// Orthogonal to SchemeName.
	ThemeMode string `json:"theme_mode"`

	// SchemeName is the curated color-scheme preference — the Theme axis,
	// orthogonal to ThemeMode's Light/Dark/System. "" (and any unregistered
	// value) means the default scheme, gitdiff.Schemes[0] (Solarized). Cycled
	// by the toolbar theme picker; the page re-renders with the new data-scheme
	// attribute on .theme-root and the cascade re-skins chrome + diff —
	// /syntax.css already carries every registered scheme × mode, so there is
	// no JS and no CSS refetch. Durable per-user view pref (uiprefs.go).
	SchemeName string `json:"scheme_name"`

	// BaseChoices populates the base-picker dropdown. Computed in
	// Mount: ["HEAD", "HEAD~1", "HEAD~5", <local branches…>] plus the
	// current state.Base if it isn't already in the list (so custom
	// refs typed via the freeform fallback still appear as the
	// selected option). Not persisted — recomputed each Mount so newly
	// created branches show up without a process restart.
	BaseChoices []string `json:"base_choices"`
}

// inScope reports whether an annotation on file f belongs to THIS session's review.
//
// The .prereview/ store lives in RepoPath — which, for a single-file review, is the
// file's PARENT DIRECTORY (resolveTarget) — so the store is SHARED with every other
// file ever reviewed from that directory. SingleFile is the session's true scope:
// when set, only that file's annotations belong to this review. A directory / git
// review narrows nothing — every file in the store is in scope.
//
// Gate on SingleFile, never SelectedFile: SelectedFile is a cursor that moves as the
// reviewer clicks, and a directory review's all-comments view must span every file.
func (s PrereviewState) inScope(file string) bool {
	return s.SingleFile == "" || file == s.SingleFile
}

// scopedComments is the SINGLE source every FILE-AGNOSTIC surface iterates — the
// queue (QueueItems and its counts), the Annotations page (AnnotationList), and the
// global counts — so an out-of-scope comment can never leak into one of them. The
// per-file surfaces (CommentsByEndLine and friends) already narrow to SelectedFile and
// don't go through here. Its suggestion twin is scopedSuggestions.
//
// It NEVER filters s.Comments in place, and nothing derived from it should reach
// persist: s.Comments is the tab's copy of every row, which persist saves. persist
// merges with the file (#209), so a filtered slice no longer deletes rows on disk,
// but the tab would lose sight of them. Read and emit are filtered; load is not.
func (s PrereviewState) scopedComments() []Comment {
	if s.SingleFile == "" {
		return s.Comments
	}
	out := make([]Comment, 0, len(s.Comments))
	for _, c := range s.Comments {
		if s.inScope(c.File) {
			out = append(out, c)
		}
	}
	return out
}

// commentHiddenFromView is the visibility rule for a comment drawn on its own
// surface (the file, or the live-site page): that surface's Annotations filter
// decides, through commentHiddenOn.
func (s PrereviewState) commentHiddenFromView(c Comment) bool {
	return commentHiddenOn(s.annFilter(commentSurface(c)), c)
}

// CommentFilterAnnotations is the Annotations page's Live site chip: only the
// live site's boxes (region comments).
const CommentFilterAnnotations = "annotations"

// CommentCount is the number of in-scope comments — the all-comments view's header
// total. Zero-arg because livetemplate only pre-computes zero-arg methods; the
// template can't do `len` over a scoped slice itself without one.
func (s PrereviewState) CommentCount() int { return len(s.scopedComments()) }

// ResolvedCount returns how many of the in-scope comments are resolved —
// useful for "(N resolved hidden)" status copy. Counts every resolved comment,
// individually-hidden or not (it gates the "Show resolved" toggle's visibility).
func (s PrereviewState) ResolvedCount() int {
	n := 0
	for _, c := range s.scopedComments() {
		if c.Resolved {
			n++
		}
	}
	// Resolved question sets follow the same toggle (questionCards).
	for _, set := range s.shownQuestionSets() {
		if s.QuestionStatus[set.ID].Resolved {
			n++
		}
	}
	return n
}

// HiddenResolvedCount returns how many in-scope resolved comments have been
// individually re-hidden — drives the "Unhide N" affordance next to the
// Show-resolved toggle.
func (s PrereviewState) HiddenResolvedCount() int {
	n := 0
	for _, c := range s.scopedComments() {
		if c.Resolved && c.Hidden {
			n++
		}
	}
	return n
}

// OutdatedCount returns how many non-resolved in-scope comments could not be
// confidently re-anchored (their line numbers no longer point at the
// intended content) — drives the header "N need re-anchoring" hint so
// drift is discoverable without opening every file.
func (s PrereviewState) OutdatedCount() int {
	n := 0
	for _, c := range s.scopedComments() {
		if !c.Resolved && c.AnchorOutdated() {
			n++
		}
	}
	return n
}

// scopedFiles applies the changed-only / all-files scope, independent
// of the search filter. Default is changed-only; if no file differs
// from the base (clean tree) it falls back to all so the list is never
// pointlessly empty. ShowAllFiles forces the full list. Used by the
// drawer (via FilteredFiles), Mount auto-select, and Next/PrevFile so
// navigation stays consistent with what the drawer shows.
func (s PrereviewState) scopedFiles() []gitdiff.FileEntry {
	return scopeFiles(s.Files, s.ShowAllFiles)
}

// scopeFiles is the review's file scope: the changed files, or every file when
// all is set or nothing changed. The drawer and the Checks page share it.
func scopeFiles(files []gitdiff.FileEntry, all bool) []gitdiff.FileEntry {
	if all || gitdiff.ChangedCount(files) == 0 {
		return files
	}
	out := make([]gitdiff.FileEntry, 0, len(files))
	for _, f := range files {
		if f.Status != "" {
			out = append(out, f)
		}
	}
	return out
}

// ChangedFilesCount is how many files differ from the base. Zero-arg
// so the template can label the scope toggle without computing.
func (s PrereviewState) ChangedFilesCount() int {
	return gitdiff.ChangedCount(s.Files)
}

// DataMode is the value for the .theme-root data-mode attribute: "light" or
// "dark" when the mode is forced, "" for System (in which case the template
// omits the attribute and prefers-color-scheme drives the theme). Zero-arg so
// the page template can emit `{{with .DataMode}} data-mode="{{.}}"{{end}}`.
func (s PrereviewState) DataMode() string {
	switch s.ThemeMode {
	case "light", "dark":
		return s.ThemeMode
	default:
		return "" // System (and any unrecognised value) → follow the OS
	}
}

// NextThemeMode is the mode the toolbar toggle advances to from the current
// one, cycling System → Light → Dark → System. Drives both the CycleTheme
// action and the toggle's label/icon ("show what a click switches TO").
func (s PrereviewState) NextThemeMode() string {
	switch s.ThemeMode {
	case "light":
		return "dark"
	case "dark":
		return "" // back to System
	default:
		return "light" // System → Light
	}
}

// ThemeModeLabel / NextThemeModeLabel are the human names of the current and
// next modes, for the toggle's tooltip ("Theme: System — switch to Light") and
// the overflow-menu item. (The button's icon is chosen by an explicit ladder
// in the template, since Go templates can't take a dynamic {{template}} name.)
func (s PrereviewState) ThemeModeLabel() string     { return themeModeLabel(s.ThemeMode) }
func (s PrereviewState) NextThemeModeLabel() string { return themeModeLabel(s.NextThemeMode()) }

// themeModeLabel names a mode string; "" (and anything unrecognised) is System.
func themeModeLabel(mode string) string {
	switch mode {
	case "light":
		return "Light"
	case "dark":
		return "Dark"
	default:
		return "System"
	}
}

// DataScheme is the value for the .theme-root data-scheme attribute: the
// persisted SchemeName when it names a registered scheme, else the default
// (gitdiff.Schemes[0]). Always non-empty so the wrapper always carries a
// scheme — mirrors DataMode's fall-through-to-default contract. Zero-arg so
// the page template can emit `data-scheme="{{.DataScheme}}"`.
func (s PrereviewState) DataScheme() string {
	for _, sc := range gitdiff.Schemes {
		if sc.Name == s.SchemeName {
			return sc.Name
		}
	}
	return gitdiff.Schemes[0].Name
}

// NextScheme is the scheme the picker advances to from the current one,
// cycling gitdiff.Schemes in registry order and wrapping back to the first.
// Drives both the CycleScheme action and the picker's "switch to" label.
func (s PrereviewState) NextScheme() string {
	cur := s.DataScheme()
	for i, sc := range gitdiff.Schemes {
		if sc.Name == cur {
			return gitdiff.Schemes[(i+1)%len(gitdiff.Schemes)].Name
		}
	}
	return gitdiff.Schemes[0].Name
}

// SchemeLabel / NextSchemeLabel are the human names (gitdiff.Scheme.Label) of
// the current and next schemes, for the picker's tooltip ("Theme: Solarized —
// switch to Gruvbox") and the overflow-menu item.
func (s PrereviewState) SchemeLabel() string     { return schemeLabel(s.DataScheme()) }
func (s PrereviewState) NextSchemeLabel() string { return schemeLabel(s.NextScheme()) }

// schemeLabel maps a scheme name to its registry Label; an unknown name
// echoes back unchanged (defensive — DataScheme/NextScheme never produce one).
func schemeLabel(name string) string {
	for _, sc := range gitdiff.Schemes {
		if sc.Name == name {
			return sc.Label
		}
	}
	return name
}

// VisibleLines is the line set the viewer renders for the selected
// file, per the current mode:
//
//   - File view  (FileView == true): the entire current working-tree
//     file — every line that exists on the new side (add + ctx),
//     deletions excluded since they aren't in the file anymore. No
//     diff, no folds.
//   - Diff view  (FileView == false): a real diff — only changed
//     lines plus 3 lines of context, long unchanged gaps replaced by
//     fold markers (see gitdiff.CollapseToHunks). A row carrying an
//     annotation card is kept like a change (#231). An
//     unchanged file has no diff, so CollapseToHunks returns it whole.
//
// Zero-arg so the framework pre-computes it once per render and the
// template ranges `$.VisibleLines`. Line numbers are identical across
// modes, so comments anchored in one mode resolve in the other.
func (s PrereviewState) VisibleLines() []gitdiff.DiffLine {
	if s.CurrentDiff == nil {
		return nil
	}
	// FileView (durable pref) shows the working-tree file: no deleted lines.
	if s.FileView {
		out := make([]gitdiff.DiffLine, 0, len(s.CurrentDiff.Lines))
		for _, l := range s.CurrentDiff.Lines {
			if l.NewNum > 0 { // exists in the working-tree file
				out = append(out, l)
			}
		}
		return out
	}
	// Revealing() (a jump's transient reveal) shows every row, folds and all, so
	// a target on either side is present: a jump to a deleted line (a move's old
	// end, a walkthrough anchor on removed code) needs its row.
	if s.Revealing() {
		return s.CurrentDiff.Lines
	}
	// An annotation can sit on an unchanged line far from any change (the LLM
	// emits arbitrary line numbers for suggestions, #98; a comment made in File
	// view or rendered Markdown; an anchor that drifted). Its card hangs on that
	// row, so the row must survive folding (#231). This used to reveal the whole
	// file for suggestions, which also dropped every del row.
	pinned := s.pinnedRows()
	lines := s.CurrentDiff.Lines
	if s.HideWhitespace {
		// Before the collapse, so paired rows fold with the unchanged ones.
		lines = gitdiff.PairWhitespace(lines, pinned)
	}
	lines = gitdiff.CollapseToHunks(lines, diffContextLines, pinned)
	if group := s.mechGroup(); group != nil {
		lines = gitdiff.FoldRanges(lines, group, pinned)
	}
	return lines
}

// pinnedRows reports the rows a fold must never hide, because something hangs on
// them: a card (#231), a row's hidden-suggestions "Show" marker (#233), the
// selected check's findings (only that one check, so a rule with hundreds of hits
// can't unfold the file until you pick it), and a walkthrough step's marker
// (#115). Every fold reads this one set.
func (s PrereviewState) pinnedRows() func(gitdiff.DiffLine) bool {
	cards := s.AnnotationCountLines()
	hidden := s.HiddenSuggestionLines()
	found := s.findingLines()
	marks := s.RowMarks()
	return func(l gitdiff.DiffLine) bool {
		k := rowKey(l)
		return cards[k] > 0 || hidden[k] != nil || (l.Kind != "del" && found[l.NewNum]) || marks[lineCursorKey(l)].labelled()
	}
}

// rowKey is a diff row's "<line>-<side>" key — the template's $rowkey, built
// from $ln (NewNum, falling back to OldNum for a del row) and $lside — so
// AnnotationCountLines answers "does this row show a card?" exactly as the
// row's badge does.
func rowKey(l gitdiff.DiffLine) string {
	if l.Kind == "del" {
		return fmt.Sprintf("%d-old", l.OldNum)
	}
	return fmt.Sprintf("%d-new", l.NewNum)
}

// diffContextLines is how many unchanged lines flank each change in
// Diff view (git's default).
const diffContextLines = 3

// IsMarkdown reports whether the selected file is Markdown.
func (s PrereviewState) IsMarkdown() bool {
	return s.CurrentDiff != nil && gitdiff.IsMarkdownPath(s.CurrentDiff.Path)
}

// WrapLines reports whether the selected file's lines wrap on every screen size:
// prose, where a line is a sentence or a paragraph. Code still scrolls sideways
// on desktop.
func (s PrereviewState) WrapLines() bool {
	return s.CurrentDiff != nil && checks.IsProse(s.CurrentDiff.Path)
}

// IsHTML reports whether the selected file is an HTML file (.html/.htm).
// Drives the Preview/Raw toolbar toggle and the iframe branch in the
// viewer template, parallel to IsMarkdown.
func (s PrereviewState) IsHTML() bool {
	return s.CurrentDiff != nil && gitdiff.IsHTMLPath(s.CurrentDiff.Path)
}

// BinaryKind classifies an IsBinary FileDiff by extension so the viewer
// can render a real preview (<img>, <iframe>, <video>, <audio>) instead
// of the bare "Binary file — cannot display" message. Returns "" for
// formats with no in-browser viewer (e.g. .zip, .so, unknown ext) so
// the template falls back to the cannot-display copy. Extensions must
// be a subset of staticAllowedExt in main.go — the static fallback
// only serves what's on that allowlist, and an <img>/<iframe> pointing
// at a 404 would just show a broken icon.
func (s PrereviewState) BinaryKind() string {
	if s.CurrentDiff == nil || !s.CurrentDiff.IsBinary {
		return ""
	}
	ext := strings.ToLower(filepath.Ext(s.CurrentDiff.Path))
	switch ext {
	case ".png", ".jpg", ".jpeg", ".gif", ".svg", ".webp", ".ico":
		return "image"
	case ".pdf":
		return "pdf"
	case ".mp4", ".webm":
		return "video"
	case ".mp3", ".wav":
		return "audio"
	}
	return ""
}

// ShowRenderedMarkdown is true when the viewer should show the
// rendered-Markdown blocks instead of the line view: a Markdown file,
// not toggled to raw, with at least one rendered block. Zero-arg so
// the template can branch on `$.ShowRenderedMarkdown`.
func (s PrereviewState) ShowRenderedMarkdown() bool {
	// Revealing() forces the raw line view so a search-jump lands on the exact
	// source line (rendered blocks carry no L<old>-<new> rows to scroll to).
	// A version DIFF also forces the line view — a diff must show add/del rows,
	// not the rendered Markdown of one side (#90). A plain version VIEW keeps the
	// rendered preview (seeing the old doc rendered is useful).
	// A selected check with findings shows the source too: findings are drawn on
	// lines, and rendered blocks have none (checkShowsSource).
	return s.IsMarkdown() && !s.RawMarkdown && !s.Revealing() && !s.diffingVersion() &&
		len(s.CurrentDiff.MarkdownBlocks) > 0 && !s.checkShowsSource()
}

// diffingVersion reports whether the pane is showing a version-vs-current diff
// (as opposed to a plain read-only version view or the live diff).
func (s PrereviewState) diffingVersion() bool {
	return s.ViewingVersion && s.VersionViewDiff
}

// ShowRenderedHTML is true when the viewer should swap the line view
// for the inline-blocks view: an HTML file, not toggled to raw, with at
// least one rendered block. Mirrors ShowRenderedMarkdown — a deleted /
// empty file falls through to the line view (showing the diff)
// instead of an empty preview pane.
func (s PrereviewState) ShowRenderedHTML() bool {
	// Revealing() forces the raw line view so a search-jump lands on the exact
	// source line (the preview iframe has no L<old>-<new> rows to scroll to).
	return s.IsHTML() && !s.RawHTML && !s.Revealing() && !s.diffingVersion() &&
		s.CurrentDiff != nil && len(s.CurrentDiff.HTMLBlocks) > 0 && !s.checkShowsSource()
}

// Revealing reports whether the currently-selected file is being shown as its
// full RAW source because a search-jump set RevealFile to it — see RevealFile.
// Zero-arg so VisibleLines / ShowRendered* can gate on it.
func (s PrereviewState) Revealing() bool {
	return s.RevealFile != "" && s.CurrentDiff != nil && s.CurrentDiff.Path == s.RevealFile
}

// SearchScopeCount is the number of files the current search scope covers —
// changed files by default, or every file when SearchScopeAll. Drives the scope
// toggle's count. Zero-arg for the template.
func (s PrereviewState) SearchScopeCount() int {
	if s.SearchScopeAll {
		return len(s.Files)
	}
	return s.ChangedFilesCount()
}

// SearchScopeLabel is the human label for the current search scope toggle.
func (s PrereviewState) SearchScopeLabel() string {
	if s.SearchScopeAll {
		return "All files"
	}
	return "Changed files"
}

// RenderedHTML is the block list for the rendered HTML view (nil unless
// ShowRenderedHTML). Each block carries its real source line range so
// comments stay line-accurate across rendered and raw views — same
// contract as RenderedMarkdown. The preview itself renders in a single
// iframe (RenderedHTMLDoc); these ranges drive the comments list below it.
func (s PrereviewState) RenderedHTML() []gitdiff.HTMLBlock {
	if !s.ShowRenderedHTML() {
		return nil
	}
	return s.CurrentDiff.HTMLBlocks
}

// RenderedHTMLDoc is the preview document for the iframe srcdoc (empty
// unless ShowRenderedHTML). The whole file rendered with real-document
// fidelity; the client wires clicks inside it back to a block via the
// data-from/data-to ranges.
func (s PrereviewState) RenderedHTMLDoc() string {
	if !s.ShowRenderedHTML() {
		return ""
	}
	return s.CurrentDiff.HTMLDoc
}

// RenderedMarkdown is the block list for the rendered view (nil unless
// ShowRenderedMarkdown). Each block carries its real source line range
// so comments stay line-accurate across rendered and raw views.
func (s PrereviewState) RenderedMarkdown() []gitdiff.MarkdownBlock {
	if !s.ShowRenderedMarkdown() {
		return nil
	}
	return s.CurrentDiff.MarkdownBlocks
}

// markdownBlockKey is the data-key a rendered-Markdown block carries in the
// template ("MB-<start>-<end>"), keyed by its 1-based source line span. The
// template stamps the same literal format on each block; the Go side
// (BlockDiffStatus, ScrollHeadingBlockKey, ReadFrontierKey) matches against it,
// so the format lives in one place on this side of the wire.
func markdownBlockKey(start, end int) string {
	return fmt.Sprintf("MB-%d-%d", start, end)
}

// BlockDiffStatus maps a rendered-Markdown block's data-key
// ("MB-<start>-<end>") to a diff-highlight class: "added" when every new-side
// line the block spans is an addition, "changed" when the block spans a mix of
// added and context lines. Blocks that span only unchanged (context) lines are
// omitted, so `{{index $.BlockDiffStatus $mbkey}}` yields "" and no class is
// applied.
//
// This is what makes issue #110 — "diff highlighting should also show up in
// preview mode" — work: the code view colours each add/del line green/red, and
// this surfaces the same add signal on the rendered blocks. Only ADDED/CHANGED
// content is representable here: the preview renders the NEW side of the file,
// so a purely-deleted region has no block to mark (a documented gap, not a bug —
// interleaving old content would be a different feature).
//
// Zero-arg by design (livetemplate only auto-invokes NumIn()==0 state methods),
// mirroring LineDisplay / ScrollHeadingBlockKey: the per-block predicate is
// precomputed into a map the template looks up by key.
//
// Returns nil (no highlighting) when the rendered view isn't showing, when the
// reviewer picked File over Diff (the toolbar's Diff/File toggle — File mode
// shows the plain document, exactly as it drops the add/del colouring in the
// code view via `.code.file-view`), when a historical version is being viewed
// (block ranges are in the version's coordinates while CurrentDiff.Lines is the
// live diff — matching them is meaningless), or for a wholly-added /
// wholly-deleted file (Note "file added" / "file deleted"): the code view drops
// its green wall there too (`.code.pure-add`), so the preview stays consistent.
func (s PrereviewState) BlockDiffStatus() map[string]string {
	if !s.ShowRenderedMarkdown() || s.FileView || s.ViewingVersion {
		return nil
	}
	switch s.CurrentDiff.Note {
	case "file added", "file deleted":
		return nil
	}
	// New-side line number → was it an addition? Context lines map to false;
	// deletions carry NewNum==0 and never appear on the new side.
	added := make(map[int]bool, len(s.CurrentDiff.Lines))
	for _, ln := range s.CurrentDiff.Lines {
		if ln.NewNum > 0 {
			added[ln.NewNum] = ln.Kind == "add"
		}
	}
	out := make(map[string]string)
	for _, b := range s.CurrentDiff.MarkdownBlocks {
		nAdd := 0
		for n := b.StartLine; n <= b.EndLine; n++ {
			if added[n] {
				nAdd++
			}
		}
		if nAdd == 0 {
			continue
		}
		// Every new-side line in the block's span is present in `added`
		// (LoadDiff renders the whole file, -U999999), so the span length is
		// the line count: all-adds ⇒ a wholly-new block, else a partial edit.
		key := markdownBlockKey(b.StartLine, b.EndLine)
		if nAdd == b.EndLine-b.StartLine+1 {
			out[key] = "added"
		} else {
			out[key] = "changed"
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// ScrollHeadingBlockKey returns the `data-key` (e.g. "MB-5-10") of the
// MarkdownBlock containing the heading currently targeted by
// ScrollToHeadingID — or "" when no scroll is requested or the heading
// is not found. The template compares this against each block's own
// data-key to gate a `lvt-fx:scroll="into-view"` directive; see
// NavigateToHeading and issue #12.
//
// Zero-arg by design: livetemplate's template evaluator
// (livetemplate/internal/parse/eval.go callMethod) only auto-invokes
// methods with NumIn() == 0, so a "does this block match" predicate
// taking the block's range as arguments isn't reachable from the
// template. Precomputing the matching key here and comparing with the
// builtin `eq`/`printf` keeps the hot path in Go.
func (s PrereviewState) ScrollHeadingBlockKey() string {
	if s.ScrollToHeadingID == "" {
		return ""
	}
	var line int
	for _, h := range s.CurrentDiff.Headings {
		if h.ID == s.ScrollToHeadingID {
			line = h.Line
			break
		}
	}
	if line == 0 {
		return ""
	}
	for _, b := range s.CurrentDiff.MarkdownBlocks {
		if line >= b.StartLine && line <= b.EndLine {
			return markdownBlockKey(b.StartLine, b.EndLine)
		}
	}
	return ""
}

// URLHash returns the canonical hash string for the current state,
// suitable for placement in `data-lvt-url-hash` on the body. Returns
// "" when no file is selected (the directive then no-ops on mirror).
// Order of precedence: SelectedFile + SelectionAnchor/End (line range
// is the most specific target a user is viewing) > SelectedFile +
// URLHashScrollAnchor > SelectedFile alone. The line-range form
// matches the gutter `<a>` permalinks; the anchor form survives a
// markdown TOC click or an HTML deep link until the user moves.
func (s PrereviewState) URLHash() string {
	if s.SelectedFile == "" {
		return ""
	}
	from, to := s.SelectionAnchor, s.SelectionEnd
	if to < from {
		from, to = to, from
	}
	return gitdiff.FormatHash(s.SelectedFile, from, to, s.URLHashScrollAnchor)
}

// RenderedHeadings returns the TOC entries for the current Markdown
// file, filtered to h1–h3 (deeper levels create visual noise without
// adding navigational value for typical docs). Returns nil when the
// rendered view isn't showing OR when there are fewer than two
// headings — a TOC with one entry is pointless and just steals
// horizontal real estate from the prose. Nil while the live site shows (#114),
// which keeps the file loaded behind it.
func (s PrereviewState) RenderedHeadings() []gitdiff.Heading {
	if !s.ShowRenderedMarkdown() || !s.FileShowing() {
		return nil
	}
	all := s.CurrentDiff.Headings
	if len(all) == 0 {
		return nil
	}
	out := make([]gitdiff.Heading, 0, len(all))
	for _, h := range all {
		if h.Level >= 1 && h.Level <= 3 {
			out = append(out, h)
		}
	}
	if len(out) < 2 {
		return nil
	}
	return out
}

// FilteredFiles returns the scoped files (see scopedFiles) further
// narrowed by FileFilter (case-insensitive substring match against
// path). Zero-arg so the framework pre-computes it once per render and
// the template can iterate `$.FilteredFiles`.
func (s PrereviewState) FilteredFiles() []gitdiff.FileEntry {
	files := s.scopedFiles()
	if strings.TrimSpace(s.FileFilter) == "" {
		return files
	}
	q := strings.ToLower(strings.TrimSpace(s.FileFilter))
	out := make([]gitdiff.FileEntry, 0, len(files))
	for _, f := range files {
		if strings.Contains(strings.ToLower(f.Path), q) {
			out = append(out, f)
		}
	}
	return out
}

// ViewedCount returns the number of files in state.Files marked as viewed.
// Zero-arg so the template can show "N of M reviewed" without computing.
func (s PrereviewState) ViewedCount() int {
	if len(s.ViewedFiles) == 0 {
		return 0
	}
	n := 0
	for _, f := range s.Files {
		if s.ViewedFiles[f.Path] {
			n++
		}
	}
	return n
}

// ScopeFileCount / ScopeViewedCount drive the "X/Y viewed" toolbar progress so
// it counts against the files actually in the review SCOPE (what the drawer
// shows) — changed-only by default. So a repo with 144 tracked files and 1
// changed reads "0/1 viewed", not "0/144". Falls back to all files when the
// scope is all (clean tree or ShowAllFiles), consistent with scopedFiles.
// Zero-arg so the template can read them directly.
func (s PrereviewState) ScopeFileCount() int { return len(s.scopedFiles()) }

func (s PrereviewState) ScopeViewedCount() int {
	if len(s.ViewedFiles) == 0 {
		return 0
	}
	n := 0
	for _, f := range s.scopedFiles() {
		if s.ViewedFiles[f.Path] {
			n++
		}
	}
	return n
}
