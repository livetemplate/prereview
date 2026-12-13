package review

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/livetemplate/livetemplate"
	"github.com/livetemplate/prereview/csv"
	"github.com/livetemplate/prereview/gitdiff"
	"github.com/livetemplate/prereview/internal/library"
	"github.com/livetemplate/prereview/internal/skills"
)

// PrereviewController holds singleton dependencies. State is cloned per
// session by the framework — never store per-user data on the controller.
type PrereviewController struct {
	// RepoPath, Base, CSVPath are set once by main.go and are read-only.
	// CSVWriter is a goroutine-safe serializer over CSVPath.
	RepoPath string
	Base     string
	CSVPath  string
	// CopyOf is the folder the reviewed files are a copy of (--copy-of). A
	// change on disk is then the copy catching up with the agent's edit, never
	// the reviewer's own.
	CopyOf string

	// UIPrefsPath is the per-user view-prefs file (see uiprefs.go): the durable
	// home for theme/mode/focus/file-view/raw/show-resolved so they survive a
	// server relaunch, not just a reload. Set once by main.go; "" disables
	// durable prefs (session-only) and is never an error. NOT per-repo — these
	// prefs mean the same thing in every repo.
	UIPrefsPath string

	// NoGit is true when the path was a single file or a directory with no
	// .git: the file list and per-file diff are synthesized from the
	// filesystem (gitdiff.ListFilesNoGit / LoadDiffNoGit) instead of git,
	// the base picker is suppressed, and Base is unused. SingleFile, when
	// non-empty (single-file mode), is the only reviewable file —
	// RepoPath is its parent directory.
	NoGit      bool
	SingleFile string

	// ExternalMode is true under `prereview --external <url>` with no path: the
	// session fronts a live local website through the reverse proxy instead of
	// a repo. ProxyBaseURL is the second-origin URL the UI iframes; TargetURL
	// is the upstream shown to the user. A combined session (#114, --external
	// with a path) sets the proxy fields and leaves ExternalMode false: it has
	// a repo. Set by main.go at launch, or later by AttachLive when a site
	// declared or found for the repo starts answering (#299); read them
	// through applyLive.
	ExternalMode bool
	ProxyBaseURL string
	TargetURL    string
	liveMu       sync.Mutex
	siteRun      siteRun

	// Version is the build version (main.version; "dev" for source
	// builds) surfaced into state for the footer.
	Version   string
	CSVWriter *csv.Writer

	// AgentMode is true under `prereview --agent`: prereview streams the review
	// queue as JSON events (stdout + .prereview/events.jsonl) and the UI shows
	// the Queue (Pause/Resume) + "End session" (which emits the terminating
	// end event) instead of "Quit". Set once by main.go.
	AgentMode bool

	// SkillSyncs is what this launch's skill sync did to each installed agent
	// integration (#208), set once by main.go. Mirrored into state at Mount until
	// someone dismisses the notice; skillNoticeOff then hides it for the launch.
	SkillSyncs     []skills.ClientSync
	skillNoticeOff atomic.Bool

	// PromptsDir is the user's whole-file shortcut (prompt) overlay directory
	// (~/.config/prereview/prompts), set once by main.go. Merged with the embedded
	// built-ins in LoadPrompts by allShortcuts (#275). "" = built-ins only.
	PromptsDir string

	// QuizzesDir is the user overlay for #191 quiz prompts
	// (~/.config/prereview/quizzes). Read every Mount and merged with the embedded
	// built-ins in LoadQuizPrompts. "" = built-ins only. Separate from PromptsDir
	// because the two libraries answer with different verbs.
	QuizzesDir string

	// ExplainDir is the user overlay for #115 walkthrough prompts
	// (<library>/explain), merged with the built-ins in LoadExplainPrompts.
	ExplainDir string

	// ShortcutsDir is the user overlay for #204 composer shortcuts
	// (<library>/shortcuts). Read every Mount. "" = built-ins only.
	ShortcutsDir string

	// Emitter is the agent-mode JSON event log writer (stdout +
	// .prereview/events.jsonl). Non-nil only in agent mode; the emit path and
	// EndSession guard on nil so non-agent sessions emit nothing.
	Emitter *EventStream

	// Versions is the artifact version store (#90): content-addressed snapshots
	// of the reviewed files as the LLM edits them on disk, enabling view / diff /
	// rollback of uncommitted work. Non-nil only in repo / single-file mode
	// (external mode has no file scope). Every caller nil-guards it, so a failed
	// init just disables versioning rather than breaking the review.
	Versions *VersionStore

	// ShutdownReq receives a struct{} when the user clicks Quit. main.go
	// listens for it and triggers graceful HTTP shutdown.
	ShutdownReq chan<- struct{}

	// diffCache memoises parsed+highlighted FileDiffs so switching back
	// to a file the user has already viewed skips the git shell + parser
	// + chroma tokenize cost (~50-150 ms for medium-large files). Keyed
	// by `base + "\t" + path`; invalidated when the working-tree file's
	// mtime changes (covers user edits, branch swaps that touch the
	// file, and stash pops). Safe for concurrent use via sync.Map —
	// concurrent reads of the same file are racy but the worst case is
	// re-doing the work, not a stale read of stale data.
	diffCache sync.Map // map[string]cachedDiff

	// changedIdx caches the #115 changed-line index (see changedIndex), shared
	// across tabs like diffCache: it describes the files, not a user.
	changedIdx changedIndexCache
	// firstSeenMu serialises first-seen.json's read-modify-write: tabs reloading
	// at once may each stamp a new explanation.
	firstSeenMu sync.Mutex

	// sessionMu guards session. The controller is a singleton shared by all
	// sessions, so OnConnect (any connection) writes it while the llm-status
	// watcher goroutine reads it.
	sessionMu sync.Mutex
	// session is the most recent connected group's Session handle, captured in
	// OnConnect. The watcher uses it to fan llm-status changes out to every open
	// tab. This deliberately bends the "never store per-user data on the
	// controller" rule above: a Session is group-scoped, and #78 targets multi-tab
	// of ONE browser (= one groupID), so a single latest-wins handle is correct
	// for the whole session — the handle re-resolves live connections at
	// TriggerAction time, so within one browser latest-wins is a no-op. The only
	// consequence is multi-*browser* (two groupIDs): the earlier browser stops
	// getting live fan-out until it reconnects — acceptable for a single-user
	// local tool, out of scope for #78. There is no OnDisconnect: the watcher
	// treats ErrSessionDisconnected (no tabs) as a skip, so nothing needs
	// clearing.
	session livetemplate.Session

	// reviewedGen is bumped by checkpointVersions whenever a new non-baseline
	// version lands — a settled run of reviewed-file edits (#198: quiet for
	// EditSettle, or the agent wrote "done"), or a rollback. Never per write: a
	// burst is one bump. A tab whose SeenReviewedGen lags this gets a
	// PendingRefresh nudge. Atomic: written by the watcher goroutine and
	// RestoreVersion, read in Mount and LLMStatusChanged.
	reviewedGen atomic.Int64
	// editsSettling is true while reviewed-file edits are pending (seen, not yet
	// settled). Drives the non-actionable "editing" notice. Written by the watcher.
	editsSettling atomic.Bool

	// editMu guards buffers and ownWrites (#304). buffers holds the files open in
	// Editing mode by absolute path. ownWrites maps a path to its fingerprint
	// right after this server wrote it, which is how the watcher tells the
	// reviewer's own edit from a write by the agent or another program.
	editMu    sync.Mutex
	buffers   map[string]*FileBuffer
	ownWrites map[string][]string
	// editsSinceLearn counts the edit records written since a learning job was
	// last queued for this review (learnFromSitting).
	editsSinceLearn atomic.Int32
	// editRecordSeq numbers the edit records this process writes, so two
	// records closed in the same millisecond still have two ids.
	editRecordSeq atomic.Int64
	// reviewerSaves maps a path to the fingerprint of the state the watcher
	// last took for the reviewer's save from their own editor (hold.go).
	reviewerSaves map[string]string
	bufferGen     int
	// firstVersions caches each file's first recorded version by path, the base
	// of the editor's change bars when there is no git (edit_changes.go).
	firstVersions sync.Map
	// agentAnchors is where the agent's line-bound items are now (agentanchor.go).
	agentAnchors agentAnchorStore
	// checksQuiet delays Checks on a file the reviewer is typing in
	// (edit_checks.go).
	checksQuiet editChecksQuiet
	// outsideSeq counts the reviewer's saves from another editor (hold.go). A tab
	// that has not seen the newest one reloads its file, with no notice to tap.
	outsideSeq atomic.Int64
	// turns is who may write now: the reviewer, the agent, or anyone (hold.go).
	turns turnState
	// bufferFP maps a path to the file's fingerprint when its buffer last read or
	// wrote it; a match means the buffer is in step with the disk.
	bufferFP map[string]string

	// presence is the watcher's latest AgentPresence (#194): server-wide, computed
	// once per tick, copied into each tab by applyAgentCursor.
	presence atomic.Pointer[AgentPresence]

	// Continuous emission (#119). A single debounced timer coalesces a burst of
	// mutations into one snapshot emit (see controller_emit.go). emitMu guards the
	// timer, inEmit and emitPending together — they must move as one or a wakeup is
	// lost (#228). inEmit keeps emits serialized: a mutation during an emit sets
	// emitPending instead of arming, and the emit re-arms on its way out.
	// emitDisabled is set at session end so no snapshot fires after end (which the
	// skill treats as terminal).
	emitMu       sync.Mutex
	emitTimer    *time.Timer
	inEmit       bool
	emitPending  bool
	emitDisabled atomic.Bool

	// persistMu serializes every comments.csv rewrite, so persistAnchors' read-merge-
	// write can't interleave with a persist (#228). It also guards deletedIDs.
	persistMu sync.Mutex
	// deletedIDs is every comment deleted on this server (and not undone): persist
	// drops them even from a tab's stale copy, and keeps every other row on disk
	// that the copy never loaded.
	deletedIDs map[string]bool

	// ChecksDir is the user's rule folder (~/.config/prereview/checks); "" =
	// built-ins only. checks is the rule library + result cache, built on first use.
	ChecksDir  string
	checksOnce sync.Once
	checks     *checkRunner
	// judges: the agent's verdicts and the reviewer's labels, cached by each
	// file's (mtime, size) fingerprint and shared read-only by every tab.
	judgeMu    sync.Mutex
	judgeFP    string
	judgeCache map[string]Judgment
	labelFP    string
	labelCache map[string]string
	// The review's ignored findings (dismissals), by the log's fingerprint.
	dismissFP    string
	dismissCache map[string]Dismissal

	// LibraryDir is the per-user library (~/.config/prereview): learnings,
	// sessions, extractions. "" disables the Learnings tab. The folded learnings
	// are cached by the log's fingerprint; learnWatchFP is what the watcher last
	// fanned out.
	LibraryDir string
	// SkillsLibDir is the per-user library a review without LibraryDir reads
	// only to tell the agent which skills to write with (--external).
	SkillsLibDir string
	learnMu      sync.Mutex
	learnFP      string
	learnWatchFP string
	// autoMark is the newest auto-accepted learning the watcher has named (once
	// autoMarked, after its first look), so the library version a learner's
	// write causes names the new ones.
	autoMark   string
	autoMarked bool
	// The open learning jobs, cached by the log's fingerprint, and what the
	// watcher last saw of the job and notice state (learnViewChanged).
	jobsCache    []library.Job
	jobsFP       string
	jobsLoaded   bool
	learnViewKey string
	learnCache   []library.Learning
	// The first-launch scan's result (ScanPastReviews), shared by every tab.
	bootMu      sync.Mutex
	bootScanned bool
	bootStores  []library.StoreInfo
	// bootScanning: a past-review scan is running (ScanPastReviews).
	bootScanning atomic.Bool
	// The library's version store (rule-file history), opened on first use.
	libVersionsOnce sync.Once
	libVersions     *VersionStore
	// libHist caches each rule file's built history until the library timeline
	// changes (libHistFP).
	libHistMu sync.Mutex
	libHistFP string
	libHist   map[string][]RuleVersion
	// Judge calibration (M5): the folded label log, by its fingerprint + the rules.
	calMu      sync.Mutex
	calFP      string
	calWatchFP string
	calCache   map[string]library.Calibration
	// benchWatchFP is the benchmarks' fingerprint the watcher last fanned out;
	// watchMu guards it and calWatchFP (watchMoved).
	benchWatchFP string
	watchMu      sync.Mutex
	// benchCache is every benchmark and its runs, by benchFingerprint.
	benchMu    sync.Mutex
	benchFP    string
	benchCache []benchEntry

	// AgentHome is where generated skills are installed (skills.AgentHome,
	// resolved once at launch); "" disables them.
	AgentHome string
	// syncMu serialises this server's skill syncs; reportMu guards the latest
	// report (syncSkills), read by the Skills tab.
	syncMu sync.Mutex
	// syncedKey is skills.InputsKey as of this server's last sync (syncMu).
	syncedKey   string
	reportMu    sync.Mutex
	skillReport skills.Report
	// writeWith is WriteWith's answer, read when the library's skills.InputsStamp
	// was writeWithStamp.
	writeWith      map[string][]string
	writeWithStamp string
}

type cachedDiff struct {
	diff  *gitdiff.FileDiff
	mtime time.Time // working-tree file mtime when this was cached
}

// loadDiffCached returns the highlighted FileDiff for (base, path), reusing
// a previously-parsed copy when the working-tree file's mtime hasn't
// changed since it was cached.
func (c *PrereviewController) loadDiffCached(base, path string) (*gitdiff.FileDiff, error) {
	key := base + "\t" + path
	curMtime := fileMtime(filepath.Join(c.RepoPath, path))
	if v, ok := c.diffCache.Load(key); ok {
		cd := v.(cachedDiff)
		if cd.mtime.Equal(curMtime) {
			return cd.diff, nil
		}
	}
	return c.loadDiffFresh(base, path)
}

// effectiveBase returns the base ref to diff against: the state's base (the
// user's picker choice) when set, else the controller's CLI base. The fallback
// is load-bearing for re-anchoring in the emit/hand-off path: that state can
// arrive with an empty Base (a transient snapshot state, or a session that never
// hydrated it), and `git diff ” -- file` fails with "bad revision", which would
// silently skip re-anchoring and leak an edited-away comment/suggestion into the
// snapshot (the real #121). NoGit mode ignores the base entirely.
func (c *PrereviewController) effectiveBase(state *PrereviewState) string {
	if state.Base != "" {
		return state.Base
	}
	return c.Base
}

// loadDiffFresh loads the diff BYPASSING the mtime cache — it always re-reads
// the working-tree file and re-runs git. Used by the re-anchoring done at
// emit/hand-off (relocateAll / relocateSuggestionsAll), where correctness beats
// the cache: two edits within a single filesystem mtime tick would otherwise
// leave loadDiffCached serving a stale diff, so a suggestion/comment whose
// target was just edited away would fail to re-anchor `outdated` and would keep
// leaking into the snapshot (#121). It refreshes the cache so later cached
// reads are correct.
func (c *PrereviewController) loadDiffFresh(base, path string) (*gitdiff.FileDiff, error) {
	var diff *gitdiff.FileDiff
	var err error
	if c.NoGit {
		diff, err = gitdiff.LoadDiffNoGit(c.RepoPath, path)
	} else {
		diff, err = gitdiff.LoadDiff(c.RepoPath, base, path)
	}
	if err != nil {
		return nil, err
	}
	c.diffCache.Store(base+"\t"+path, cachedDiff{diff: diff, mtime: fileMtime(filepath.Join(c.RepoPath, path))})
	return diff, nil
}

// relocateSelected re-anchors the selected file's comments against
// CurrentDiff and self-heals the CSV. Best-effort: a persist error is
// logged, not fatal.
func (c *PrereviewController) relocateSelected(state *PrereviewState) {
	if state.CurrentDiff == nil || state.SelectedFile == "" {
		return
	}
	if relocateComments(state.Comments, state.SelectedFile, state.CurrentDiff) {
		if err := c.persist(state.Comments); err != nil {
			slog.Warn("self-heal persist (selected file)", "err", err)
		}
	}
}

// relocateAll re-anchors every commented file in state.Comments, in memory, and
// reports whether anything changed. Used where the CSV / all-comments overview must
// be accurate even for files the user never opened this session: the snapshot emit,
// the end-of-session flush, and opening the all-comments view.
//
// It does not persist: the caller owns that decision (#228). Two callers hold a
// write-back buffer and persist it; the emit holds a list it read from disk, which a
// save may have outdated by now, so it merges with persistAnchors instead.
func (c *PrereviewController) relocateAll(state *PrereviewState) bool {
	base := c.effectiveBase(state)
	seen := map[string]bool{}
	anyChanged := false
	for _, cm := range state.Comments {
		if cm.Resolved || seen[cm.File] {
			continue
		}
		// A comment whose FILE IS GONE can never be re-anchored, and the agent can
		// never act on it — but it used to stay "actionable" and ship in the snapshot
		// forever (#171): the Anchor.Empty skip below stepped over anchorless comments,
		// and a missing file made loadDiffFresh error, which was logged and skipped. A
		// load failure was being read as "no drift" when it means "cannot anchor".
		//
		// Flag it outdated — the existing drift state. actionableComments already drops
		// outdated, so it leaves the agent's queue; OutdatedCount still surfaces it to
		// the reviewer ("N need re-anchoring") so it can be resolved or deleted. Nothing
		// is removed from the CSV. Checked BEFORE the Anchor.Empty skip: a missing file
		// is a fact about the file, not about the anchor.
		if c.fileGone(cm.File) {
			seen[cm.File] = true
			if markFileOutdated(state.Comments, cm.File) {
				anyChanged = true
			}
			continue
		}
		if cm.Anchor.Empty() {
			continue
		}
		seen[cm.File] = true
		// Fresh (uncached) load: re-anchoring must see the file's CURRENT content,
		// not a stale mtime-cached diff, or an edited-away comment fails to drift
		// outdated (same class as #121).
		diff, err := c.loadDiffFresh(base, cm.File)
		if err != nil {
			slog.Warn("relocateAll: load diff", "file", cm.File, "err", err)
			continue
		}
		if relocateComments(state.Comments, cm.File, diff) {
			anyChanged = true
		}
	}
	return anyChanged
}

// SweepGoneFiles flags every comment whose file no longer exists as outdated, ONCE at
// startup, and self-heals the CSV.
//
// relocateAll already does this, but it only runs on a live path (a snapshot emit, opening
// the all-comments view). The CLI readers — `prereview comments` / `done` — read the CSV
// directly, so until something relocated, they kept handing the agent work on files that
// no longer exist while the UI had already stopped showing it. Doing the sweep at launch
// means the store is TRUE from the first moment and every reader agrees.
//
// Cheap: one os.Stat per commented file, no git. It saves the list it read through
// persist, whose per-field merge writes only the status it changed.
func (c *PrereviewController) SweepGoneFiles() {
	comments := c.loadCommentsFromDisk()
	seen := map[string]bool{}
	changed := false
	for _, cm := range comments {
		if cm.Resolved || seen[cm.File] {
			continue
		}
		seen[cm.File] = true
		if c.fileGone(cm.File) && markFileOutdated(comments, cm.File) {
			changed = true
		}
	}
	if changed {
		if err := c.persist(comments); err != nil {
			slog.Warn("sweep gone files: persist", "err", err)
		}
	}
}

// fileGone reports that the comment's file is no longer on disk under the review root.
// External-mode annotations carry a URL rather than a file, so an empty path is never
// "gone" — there is nothing to look for.
func (c *PrereviewController) fileGone(file string) bool {
	if file == "" || c.ExternalMode {
		return false
	}
	_, err := os.Stat(filepath.Join(c.RepoPath, file))
	return errors.Is(err, os.ErrNotExist)
}

// markFileOutdated flags every unresolved comment on file as outdated, reporting whether
// anything changed (so the caller self-heals the CSV once).
func markFileOutdated(comments []Comment, file string) bool {
	changed := false
	for i := range comments {
		cm := &comments[i]
		if cm.File != file || cm.Resolved || cm.AnchorStatus == anchorOutdated {
			continue
		}
		cm.AnchorStatus = anchorOutdated
		changed = true
	}
	return changed
}

// fileMtime returns the file's mtime or the zero time if it can't be
// stat'd. Used as the cache-invalidation hash for diffCache.
func fileMtime(full string) time.Time {
	st, err := os.Stat(full)
	if err != nil {
		return time.Time{}
	}
	return st.ModTime()
}

// Mount runs on every HTTP GET and WebSocket connect. It rebuilds the file
// list from `git diff` so the user sees current state without restarting
// the binary.
func (c *PrereviewController) Mount(state PrereviewState, ctx *livetemplate.Context) (PrereviewState, error) {
	// Reload comments from CSV every Mount. The framework doesn't persist
	// state.Comments across WebSocket reconnects (it's not lvt:"persist"
	// tagged, and we don't want it to be — comments can be large).
	// The CSV file is the source of truth.
	state.Comments = c.loadCommentsFromDisk()

	// This tab is (re)building its diff from the live file now, so mark it caught
	// up to the current reviewedGen. A later reviewed-file edit bumps the gen past
	// this and re-arms the refresh nudge in LLMStatusChanged.
	state.SeenReviewedGen = c.reviewedGen.Load()
	state.SeenOutsideSeq = c.outsideSeq.Load()

	// Refresh the agent's inbound status (.prereview/llm-status.json) on every
	// connect so a newly-opened or reconnecting tab renders current status
	// without waiting for the next watcher tick. Covers repo and external mode
	// (both short-circuit below).
	c.applyLLMStatus(&state)

	// Overlay the durable per-user view prefs (theme/mode/focus/file-view/raw/
	// show-resolved). These are no longer lvt:"persist", so the session store
	// carries them as zero on a reconnect — disk is the single source of truth,
	// loaded here on every connect (like applyLLMStatus). Applied before the
	// external short-circuit so themed external-mode sessions pick up the scheme.
	c.applyUIPrefs(&state)
	c.applyViewed(&state)

	// Overlay the agent's per-comment "worked on" markers (.prereview/
	// processed.jsonl) onto the just-loaded comments — before the external
	// short-circuit so region comments get badged too. Cheap by-ID flag flip.
	c.applyProcessed(&state)

	// Load the LLM's proposed edits (.prereview/suggestions.jsonl, #98) so they
	// render inline as suggestion boxes. Their drift anchors are derived from the
	// original text here; actual re-location against the selected file's live diff
	// happens after the diff loads (relocateSuggestionsSelected below).
	c.applySuggestions(&state)

	// Load the reviewer's recorded decisions on those suggestions (#98 Phase 2)
	// from the server-owned .prereview/suggestion-decisions.jsonl. Overlaid onto
	// suggestions (by ID + content fingerprint) at render time in
	// DecisionsBySuggestion, so a revised suggestion drops its stale verdict.
	c.applyDecisions(&state)

	// Load the agent's applied-suggestion acks (#159, .prereview/applied.jsonl): an
	// accepted suggestion the agent has written to disk renders "applied" and drops
	// from the actionable snapshot. Cheap by-id set, like applyProcessed.
	state.Applied = loadAppliedSet(c.CSVPath)

	// Load the reviewer's hidden-from-view set (server-owned
	// .prereview/hidden-suggestions.jsonl). Filtered out of every render surface
	// in visibleSuggestions, fingerprint-gated so a revised suggestion un-hides.
	c.applyHidden(&state)

	// Load the #149 conversation threads (agent + reviewer reply sidecars, merged
	// + sorted) so each comment/suggestion card renders its thread. Cheap
	// append-only read, like applySuggestions; the files are the source of truth.
	state.ThreadEntries = loadThreads(c.CSVPath)

	// Load the quiz and walkthrough prompts (embedded built-ins + the user's overlay
	// dirs). Cheap; refreshed each connect so a user's edits to their prompt files
	// show without a relaunch. (The whole-file prompts load with the shortcuts.)
	state.QuizPrompts = LoadQuizPrompts(c.QuizzesDir)
	state.ExplainPrompts = LoadExplainPrompts(c.ExplainDir)
	// Loads the quizzes and the reviewer's answers. They are grounded below
	// (groundUnderstand), once the file list is in.
	c.applyQuiz(&state)
	c.loadQuestions(&state) // grounded with the quizzes, below

	// AgentMode is mirror-only: refresh from the controller every connect so a
	// binary launched with --agent renders the right button even after a
	// session-storage reconnect. Mirrored BEFORE the external short-circuit
	// below, so the "End session" button renders in both repo and external
	// agent sessions.
	state.AgentMode = c.AgentMode
	state.SkillNotice = nil
	if !c.skillNoticeOff.Load() {
		state.SkillNotice = c.SkillSyncs
	}

	// SingleFile is mirror-only too (#171): the session's review SCOPE. A single-file
	// review's store lives in the file's PARENT directory, so it is shared with every
	// other file reviewed from there; without this, the queue / all-comments view /
	// agent snapshot show the previous file's work. Every file-agnostic surface reads
	// it through PrereviewState.inScope. "" in a directory / git review (no narrowing).
	state.SingleFile = c.SingleFile

	// The live surface's identity is mirror-only: the controller is the source
	// of truth on every connect, so a persisted copy from another launch (a
	// live-only session's ExternalMode, an old proxy port) never renders.
	state.ExternalMode = c.ExternalMode
	c.applyLive(&state, ctx)
	state.SiteRunAsk = c.pendingSiteRun()
	if !state.Combined() {
		state.LiveView = false
	}

	// External (proxy) mode short-circuits the entire git/file-list path:
	// there is no repo to diff — the template renders the framed live site +
	// URL-grouped annotations instead of a file tree.
	if c.ExternalMode {
		state.Version = c.Version
		state.CSVPath = c.CSVPath
		return state, nil
	}

	// NoGit is mirror-only too (controller is source of truth): the
	// template hides the base picker and the diff/file-view affordances
	// stay diff-free when there's no git base.
	state.NoGit = c.NoGit

	// First connect: hydrate state.Base from the CLI flag. Subsequent
	// reconnects keep the user's choice (state.Base is lvt:persist).
	if state.Base == "" {
		state.Base = c.Base
	}

	var files []gitdiff.FileEntry
	var err error
	if c.NoGit {
		// No git base ⇒ no refs to pick and no diff to compute. The file
		// list is the filesystem; every file is wholly "new".
		state.BaseChoices = nil
		files, err = gitdiff.ListFilesNoGit(c.RepoPath, c.SingleFile)
	} else {
		// Populate the base-picker dropdown choices fresh each Mount so
		// newly created branches appear without restarting the server.
		// The current state.Base is prepended if it's not a preset/branch
		// (e.g., a typed commit SHA) so the select still shows what we're
		// currently comparing against.
		choices := []string{"HEAD", "HEAD~1", "HEAD~3", "HEAD~5", "HEAD~10"}
		choices = append(choices, gitdiff.ListBranches(c.RepoPath)...)
		choices = append(choices, gitdiff.ListRemoteBranches(c.RepoPath)...)
		choices = uniqueStrings(choices)
		if !slices.Contains(choices, state.Base) {
			choices = append([]string{state.Base}, choices...)
		}
		state.BaseChoices = choices

		files, err = gitdiff.ListFiles(c.RepoPath, state.Base)
	}
	if err != nil {
		return state, fmt.Errorf("list files: %w", err)
	}
	state.Files = files
	state.Files = annotateCommentCounts(state.Files, state.Comments)
	state.CSVPath = c.CSVPath
	state.Version = c.Version

	// If the previously-selected file disappeared (working tree edits,
	// branch swap), reset before the auto-select block fires so we pick
	// a still-existing file instead of trying to load a stale path.
	if state.SelectedFile != "" && !fileInList(state.Files, state.SelectedFile) {
		state.SelectedFile = ""
		c.showDiff(&state, nil)
	}

	// Auto-select the first file when nothing is selected — happens on
	// initial connect and after the gone-file reset above. Saves the
	// user a tap and avoids landing on the empty "Pick a file" state.
	// Pick from the scoped list so we don't land on an unchanged file
	// that the (default changed-only) drawer isn't even showing.
	if state.SelectedFile == "" {
		if scoped := state.scopedFiles(); len(scoped) > 0 {
			state.SelectedFile = scoped[0].Path
		}
	}

	// Eager-load the diff for the selected file so the right pane is
	// populated on first paint (no second-roundtrip needed).
	if state.SelectedFile != "" {
		state.RevealSelectedFile = true // a fresh page shows the open file's row
		diff, err := c.loadDiffCached(state.Base, state.SelectedFile)
		if err != nil {
			slog.Warn("load diff in mount", "path", state.SelectedFile, "err", err)
			c.showDiff(&state, nil)
		} else {
			c.showDiff(&state, diff)
			c.recordLook(&state)
		}
	}
	// Re-anchor the selected file's comments against the just-loaded
	// (live working-tree) diff so a doc edited since the comment was
	// made shows the comment on its content, not a stale line.
	c.relocateSelected(&state)
	// Same for the selected file's suggestions (#98): a suggestion whose target
	// text was edited away renders `outdated`; one whose text moved follows it.
	c.relocateSuggestionsSelected(&state)
	// ...and ground the quiz (#191) and the walkthrough (#115) in one pass. Both
	// need the file list, not the open diff, so this spot is merely the first
	// where both are settled.
	c.groundUnderstand(&state)
	// Artifact versioning (#90): populate the selected file's version timeline
	// and the paused state. Mount always shows the LIVE diff (ViewingVersion
	// defaults false and isn't persisted), so a reconnect naturally leaves any
	// historical view and lands back on current.
	c.applyVersionList(&state)
	c.applyPaused(&state)
	// The Checks page covers every changed file; Mount (and RefreshDiff, through
	// it) is when the file list is rebuilt, so it's when that pass reruns.
	c.applyReviewChecks(&state)
	c.applyLibrary(&state)
	state.noteNav()
	return state, nil
}

// persist atomically rewrites the CSV from a tab's comments, merged with the
// file: a row on disk that the tab's copy never loaded (a tab on another device
// added it, or an import) is kept in its place, and a comment deleted on this
// server is dropped even when the copy still holds it. For a row in both, only
// the fields the tab changed since it last saw the row are the tab's; the rest
// keep the file's (mergeRow). So a tab's copy is the source of truth only for
// what it changed, and leaving a comment out of the slice deletes nothing: a
// delete must also call setDeleted (DeleteComment does). After the write, each
// comment's base is its row as written from this copy.
func (c *PrereviewController) persist(comments []Comment) error {
	if c.CSVWriter == nil {
		return fmt.Errorf("csv writer not configured")
	}
	c.persistMu.Lock()
	rows, mine, err := c.mergeRows(comments)
	if err == nil {
		err = c.CSVWriter.Write(rows)
	}
	c.persistMu.Unlock()
	if err != nil {
		return err // base stays, so the tab's change is still its own next time
	}
	for i := range comments { // the tab has now seen each row as it has it
		comments[i].base = mine[i]
	}
	// Continuous enqueue (#119): a persisted comment change (re)arms the debounced
	// snapshot emit; no-op in non-stream mode.
	c.scheduleEmit()
	return nil
}

// mergeRows is persist's merge (persistMu held): the file's order, each row
// merged per field with the tab's version when it has one (mergeRow), then the
// tab's new rows. mine is each comment's own row, for its next base. It fails
// rather than write from the tab alone when the file can't be read: that would
// drop every row the tab never loaded.
func (c *PrereviewController) mergeRows(comments []Comment) (rows, mine []csv.Row, err error) {
	disk, err := csv.Read(c.CSVPath)
	if err != nil {
		return nil, nil, fmt.Errorf("read before saving: %w", err)
	}
	mine = make([]csv.Row, len(comments))
	at := make(map[string]int, len(comments))
	for i, cm := range comments {
		mine[i] = commentRow(cm)
		at[cm.ID] = i
	}
	rows = make([]csv.Row, 0, len(comments)+len(disk))
	for _, r := range disk {
		if c.deletedIDs[r.ID] {
			continue
		}
		if i, ok := at[r.ID]; ok {
			row := mine[i]
			if b := comments[i].base; b.ID != "" {
				row = mergeRow(b, row, r)
			}
			rows = append(rows, row)
			delete(at, r.ID) // written
			continue
		}
		rows = append(rows, r) // a row this copy never loaded
	}
	for i, cm := range comments {
		if _, left := at[cm.ID]; left && !c.deletedIDs[cm.ID] {
			rows = append(rows, mine[i])
		}
	}
	return rows, mine, nil
}

// mergeRow is a three-way merge of one row: each field mine changed since base
// is mine, and every other field is disk's, which may hold another tab's or an
// import's change.
//
// It walks csv.Row's fields, so a new column is merged with no change here.
func mergeRow(base, mine, disk csv.Row) csv.Row {
	if mine == base { // the usual case: the tab didn't touch this row
		return disk
	}
	out := disk
	b, m, o := reflect.ValueOf(base), reflect.ValueOf(mine), reflect.ValueOf(&out).Elem()
	for i := range o.NumField() {
		if !m.Field(i).Equal(b.Field(i)) {
			o.Field(i).Set(m.Field(i))
		}
	}
	return out
}

// setDeleted marks id deleted on this server (persist drops it from every
// copy), or, for an undone delete, not.
func (c *PrereviewController) setDeleted(id string, deleted bool) {
	c.persistMu.Lock()
	defer c.persistMu.Unlock()
	if c.deletedIDs == nil {
		c.deletedIDs = map[string]bool{}
	}
	if deleted {
		c.deletedIDs[id] = true
	} else {
		delete(c.deletedIDs, id)
	}
}

// commentRow is a Comment's comments.csv row.
func commentRow(cm Comment) csv.Row {
	return csv.Row{
		ID:           cm.ID,
		File:         cm.File,
		FromLine:     cm.FromLine,
		ToLine:       cm.ToLine,
		Side:         cm.Side,
		Body:         cm.Body,
		CreatedAt:    cm.Created,
		Resolved:     cm.Resolved,
		Anchor:       cm.Anchor.JSON(),
		AnchorStatus: cm.AnchorStatus,
		Kind:         cm.Kind,
		Area:         cm.Area.JSON(),
		URL:          cm.URL,
		FromCol:      cm.FromCol,
		ToCol:        cm.ToCol,
		Hidden:       cm.Hidden,
		Draft:        cm.Draft,
		Request:      cm.Request,
		Check:        cm.Check,
	}
}

// anchorFields is the part of a comment that relocation writes (relocate,
// relocateTextColumns, markFileOutdated). A field relocation starts writing must be added
// here too, or persistAnchors silently drops it.
type anchorFields struct {
	from, to, fromCol, toCol int
	status, anchor           string
}

func commentAnchor(cm Comment) anchorFields {
	return anchorFields{cm.FromLine, cm.ToLine, cm.FromCol, cm.ToCol, cm.AnchorStatus, cm.Anchor.JSON()}
}

func rowAnchor(r csv.Row) anchorFields {
	return anchorFields{r.FromLine, r.ToLine, r.FromCol, r.ToCol, r.AnchorStatus, r.Anchor}
}

func setRowAnchor(r *csv.Row, a anchorFields) {
	r.FromLine, r.ToLine, r.FromCol, r.ToCol, r.AnchorStatus, r.Anchor = a.from, a.to, a.fromCol, a.toCol, a.status, a.anchor
}

// persistAnchors writes the re-anchoring of `relocated` (which started as `loaded`, a
// copy read from disk earlier) WITHOUT rewriting comments.csv from that old list (#228).
// It re-reads the CSV and, by id, overlays only the relocated fields, and only onto a row
// whose anchor fields still match what was loaded. So a comment saved, deleted or
// re-anchored since the read is left exactly as it is now; rewriting from the old list
// would delete any comment saved during the emit's `git diff`s.
//
// loaded and relocated pair up by index: relocation edits the slice in place and never
// reorders or filters it.
//
// It does not schedule an emit: it runs inside one, and the result it writes is the one
// that emit is about to ship.
func (c *PrereviewController) persistAnchors(loaded, relocated []Comment) error {
	if c.CSVWriter == nil {
		return fmt.Errorf("csv writer not configured")
	}
	type change struct{ was, now anchorFields }
	changes := map[string]change{}
	for i := range relocated {
		was, now := commentAnchor(loaded[i]), commentAnchor(relocated[i])
		if was != now {
			changes[relocated[i].ID] = change{was, now}
		}
	}
	if len(changes) == 0 {
		return nil
	}

	c.persistMu.Lock()
	defer c.persistMu.Unlock()
	rows, err := csv.Read(c.CSVPath)
	if err != nil {
		return err
	}
	for i := range rows {
		ch, ok := changes[rows[i].ID]
		if !ok || rowAnchor(rows[i]) != ch.was {
			continue
		}
		setRowAnchor(&rows[i], ch.now)
	}
	return c.CSVWriter.Write(rows)
}

// loadCommentsFromDisk reads the CSV and converts to []Comment. Errors
// are logged and an empty slice returned so a corrupt CSV doesn't break
// the UI — the next write regenerates the file from in-memory state.
func (c *PrereviewController) loadCommentsFromDisk() []Comment {
	rows, err := csv.Read(c.CSVPath)
	if err != nil {
		slog.Warn("loadCommentsFromDisk", "err", err)
		return nil
	}
	comments := CommentsFromRows(rows)
	for i := range comments { // a tab's copy: its base, encoded as persist encodes, so an untouched field compares equal
		comments[i].base = commentRow(comments[i])
	}
	return comments
}

// CommentsFromRows is the shared CSV-row → Comment projection used by the live
// server (loadCommentsFromDisk, the startup preload) and the `prereview comments`
// subcommand (LoadComments), so they never drift on how a row maps to a comment.
func CommentsFromRows(rows []csv.Row) []Comment {
	out := make([]Comment, 0, len(rows))
	for _, r := range rows {
		out = append(out, Comment{
			ID: r.ID, File: r.File, FromLine: r.FromLine, ToLine: r.ToLine,
			Side: r.Side, Body: r.Body, Created: r.CreatedAt, Resolved: r.Resolved,
			Anchor: parseAnchor(r.Anchor), AnchorStatus: r.AnchorStatus,
			Kind: r.Kind, Area: parseArea(r.Area), URL: r.URL,
			FromCol: r.FromCol, ToCol: r.ToCol, Hidden: r.Hidden, Draft: r.Draft,
			Request: r.Request, Check: r.Check,
		})
	}
	return out
}

// LoadComments reads the review's comments.csv at csvPath and returns the
// comments as StreamComment — the SAME JSON shape the live snapshot
// emits, so the `prereview comments` reader and the stream never diverge. With
// all=false it returns only the actionable set (unresolved, non-outdated,
// non-draft — what the agent should act on); with all=true, every comment. The
// returned slice is always non-nil (JSON-encodes as `[]`, never `null`).
//
// Scoped to the session's file (#171) — comments.csv is shared by every file
// reviewed from the store's directory, and `prereview comments` / `done` must not
// list work from a file the reviewer isn't reviewing. Unscoped when the store holds
// no session scope (a directory review, or a pre-#171 store).
//
// This is the CLI's read path, NOT the server's: the server reads the CSV through
// loadCommentsFromDisk, which stays UNSCOPED on purpose because its result is the
// tab's copy persist() saves from. persist keeps rows the copy lacks (#209), so
// scoping it no longer deletes them, but the tab would stop seeing them.
func LoadComments(csvPath string, all bool) ([]StreamComment, error) {
	rows, err := csv.Read(csvPath)
	if err != nil {
		return nil, err
	}
	comments := CommentsFromRows(rows)
	if scope := SessionScope(csvPath); scope != "" {
		comments = slices.DeleteFunc(comments, func(cm Comment) bool { return cm.File != scope })
	}
	applyProcessedMarks(comments, csvPath) // #203: the CLI read path must see done, too
	if !all {
		// Same actionable set the snapshot ships, incl. the #149 unread overlay, so
		// `comments --json` and `watch` agree.
		return actionableComments(comments, groupThreads(loadThreads(csvPath))), nil
	}
	out := make([]StreamComment, 0, len(comments))
	for _, cm := range comments {
		out = append(out, toStreamComment(cm))
	}
	return out, nil
}

// OpenSet is the work `prereview done --all-open` should mark, plus what it left out.
//
// It is deliberately NOT the actionable set (#203). --all-open used to source its ids from
// LoadComments(csvPath, false) — the same filter the agent's snapshot uses — which drops
// outdated comments and ones whose thread ends with the agent. Those are precisely the
// comments the agent has just finished working on: its own edit is what broke the anchor,
// and its own reply is what ended the thread. So the verb silently skipped the work it was
// called to mark, printed "marked N comment(s) as worked on", and exited 0. The skipped set
// grew as the agent worked, which is why it only showed up on longer queues.
//
// What --all-open means is "everything the reviewer has handed me is done": every enqueued,
// unresolved comment in scope. Drafts are excluded because they were never handed over, and
// already-done ones because re-marking them appends a duplicate — and a comment counts as
// done only while its processed marks outnumber its re-enqueue tombstones (see
// applyProcessedMarks), so duplicates quietly make the reviewer's ↺ button need N clicks.
type OpenSet struct {
	IDs         []string
	Drafts      int // held back by the reviewer — never handed to the agent
	Resolved    int // already closed by the reviewer
	AlreadyDone int // marked on an earlier round; re-marking would only add duplicates
	// Answered were settled by a reply with no edit (#205) and are still the reviewer's
	// move. Sweeping them into done would tell the reviewer an edit was made — the exact
	// misreport #205 exists to end. Once the reviewer replies to push back, the comment is
	// work again, so it is no longer counted here and --all-open marks it.
	Answered int
}

// LoadOpenComments returns the OpenSet for the store whose CSV lives at csvPath, in the
// session's file scope (#171).
func LoadOpenComments(csvPath string) (OpenSet, error) {
	rows, err := csv.Read(csvPath)
	if err != nil {
		return OpenSet{}, err
	}
	comments := CommentsFromRows(rows)
	if scope := SessionScope(csvPath); scope != "" {
		comments = slices.DeleteFunc(comments, func(cm Comment) bool { return cm.File != scope })
	}
	applyProcessedMarks(comments, csvPath)
	threads := groupThreads(loadThreads(csvPath))
	var set OpenSet
	for _, cm := range comments {
		switch {
		case cm.Resolved:
			set.Resolved++
		case cm.Draft:
			set.Drafts++
		case cm.Processed:
			set.AlreadyDone++
		case cm.Answered && !hasUnreadReviewerReply(threads[cm.ID]):
			set.Answered++
		default:
			set.IDs = append(set.IDs, cm.ID)
		}
	}
	return set, nil
}

// fileInList reports whether path appears among entries.
// uniqueStrings returns s with duplicates removed, preserving first-seen
// order. Used to dedupe base-picker choices (a branch can coincide with
// a HEAD~N preset, or a local and remote branch share a short name).
func uniqueStrings(s []string) []string {
	seen := make(map[string]struct{}, len(s))
	out := make([]string, 0, len(s))
	for _, v := range s {
		if _, ok := seen[v]; ok {
			continue
		}
		seen[v] = struct{}{}
		out = append(out, v)
	}
	return out
}

func fileInList(entries []gitdiff.FileEntry, path string) bool {
	for _, e := range entries {
		if e.Path == path {
			return true
		}
	}
	return false
}

// annotateCommentCounts fills FileEntry.CommentCount from the comments slice.
// Called by Mount each refresh so the left-pane badges stay in sync.
func annotateCommentCounts(files []gitdiff.FileEntry, comments []Comment) []gitdiff.FileEntry {
	counts := map[string]int{}
	for _, c := range comments {
		counts[c.File]++
	}
	for i := range files {
		files[i].CommentCount = counts[files[i].Path]
	}
	return files
}
