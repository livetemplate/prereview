package review

// controller_versions.go wires the pure VersionStore (versions.go) into the
// controller: it computes the snapshot SCOPE from the live file list and decides
// WHEN to checkpoint. The store itself knows nothing about git or the controller.
// UI actions (ViewVersion / DiffVersions / RestoreVersion) are added in later
// phases; this file carries the Phase-1.1 wiring only.

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/livetemplate/handcar/gitdiff"
	"github.com/livetemplate/handcar/internal/names"
	"github.com/livetemplate/livetemplate"
)

// PausedMarkerName is the .prereview/ marker that records "the agent is paused".
// Introduced by rollback (#90 Phase 1.3): a restore force-pauses so the agent
// stops applying while the reviewer re-steers, preventing desync with the LLM's
// own edit stack. M2's continuous-drain reads this to gate emission; in M1 it
// drives the paused banner. Reset on launch by openStore, like the other markers.
const PausedMarkerName = "paused"

// VersionListItem is one row in the per-file Versions panel — a presentation
// view over the store's FileHistory, newest first.
type VersionListItem struct {
	Seq     int
	Label   string // human trigger label: "Original" / "Agent edit" / "Rolled back"
	When    string // local time-of-day the version was captured
	Current bool   // newest recorded version (≈ what's on disk now)
	Viewing bool   // currently open in the read-only version view
	Deleted bool   // tombstone: the file was absent at this version
	// Changelog is the agent's AI-authored "what changed" for this version (#155),
	// captured from its status message at the llm-done checkpoint — the primary
	// summary the panel shows. Empty for baseline/rollback and batches where the
	// agent wrote no message; the +add/−del Summary stat is the fallback then.
	Changelog string
	// Summary is the computed diff STAT (+add/−del) between this checkpoint and the
	// previous one — derived on demand from the content-addressed blobs (never
	// stored). Shown alongside the changelog and as the floor when there's no
	// changelog. Counts only (no raw lines), so it scales to a large diff.
	Summary VersionSummary
}

// VersionSummary is the computed diff stat shown on a version row.
type VersionSummary struct {
	Added   int
	Removed int
	Initial bool // the file's first recorded version — nothing to diff against
	Deleted bool // the file was removed at this version
	Binary  bool // binary content — line counts are meaningless
}

// versionSummary computes the +add/−del stat between two content-addressed blobs of
// path (older→newer). Empty olderSHA = the file's first appearance; empty newerSHA =
// the file was removed at this version.
func (c *PrereviewController) versionSummary(path, olderSHA, newerSHA string) VersionSummary {
	switch {
	case newerSHA == "":
		return VersionSummary{Deleted: true}
	case olderSHA == "":
		return VersionSummary{Initial: true} // baseline — no predecessor to diff
	}
	newData, err := c.Versions.Blob(newerSHA)
	if err != nil {
		return VersionSummary{}
	}
	oldData, err := c.Versions.Blob(olderSHA)
	if err != nil {
		return VersionSummary{}
	}
	fd := gitdiff.DiffContentsNoHighlight(path, oldData, newData) // stat reads Kind only
	if fd.IsBinary {
		return VersionSummary{Binary: true}
	}
	var sum VersionSummary
	for _, ln := range fd.Lines {
		switch ln.Kind {
		case "add":
			sum.Added++
		case "del":
			sum.Removed++
		}
	}
	return sum
}

// versionLabel maps a store trigger to a human label for the timeline.
func versionLabel(trigger string) string {
	switch trigger {
	case VersionTriggerBaseline:
		return "Original"
	case VersionTriggerLLMDone:
		return "Agent edit"
	case VersionTriggerRollback:
		return "Rolled back"
	case VersionTriggerLearning:
		return "From a learning"
	default:
		return "Version"
	}
}

// versionScope returns the files to snapshot: the diff's CHANGED-file set (git
// mode) or every file (no-git, where all files read as added), as FileRefs keyed
// by repo-relative path. Snapshotting only the changed set — not the whole
// tracked tree — bounds each checkpoint's read+hash cost to the size of the
// review, and it's exactly the set the LLM edits. `gitdiff.ListFiles` returns
// unchanged tracked files with Status=="" (a plain, un-badged row); those are
// skipped here. A file the LLM newly touches gains a non-empty status and so
// enters scope on the next checkpoint.
//
// It also filters .prereview/ so the version store never snapshots its own blobs
// (git mode lists it as untracked unless the user gitignored it; ListFilesNoGit
// already skips dotdirs). Git mode scopes against c.Base (the CLI base), not a
// UI-changed base — the set stays stable across UI base changes, an accepted
// trade-off. External mode and a nil store yield no scope.
func (c *PrereviewController) versionScope() []FileRef {
	if c.ExternalMode || c.Versions == nil {
		return nil
	}
	var files []gitdiff.FileEntry
	if c.NoGit {
		files, _ = gitdiff.ListFilesNoGit(c.RepoPath, c.SingleFile)
	} else {
		files, _ = gitdiff.ListFiles(c.RepoPath, c.Base)
	}
	refs := make([]FileRef, 0, len(files))
	for _, f := range files {
		if f.Path == "" || f.Status == "" || names.IsStoreDir(strings.SplitN(f.Path, "/", 2)[0]) {
			continue
		}
		// A link that leaves the repo is never read: its target isn't under review.
		if _, err := gitdiff.ResolveWithin(c.RepoPath, f.Path); errors.Is(err, gitdiff.ErrOutsideRoot) {
			continue
		}
		refs = append(refs, FileRef{Path: f.Path, AbsPath: filepath.Join(c.RepoPath, f.Path)})
	}
	return refs
}

// CheckpointBaseline records the v0 snapshot of the review scope. Exported for
// the launch wiring (server.go) to call once at startup, before the agent edits
// anything. Idempotent-ish: a second call with an unchanged scope is skipped by
// the store, so it never duplicates the baseline.
func (c *PrereviewController) CheckpointBaseline() {
	c.checkpointVersions(VersionTriggerBaseline, "", false)
}

// checkpointVersions snapshots the current scope under trigger. It is a safety
// net, never on the critical path: a failure is logged and swallowed so a
// versioning hiccup never breaks a review. No-op when the store is absent.
//
// A changed scope is what makes open tabs' diffs stale, so it bumps reviewedGen
// here — the one nudge rule for settled edits, done and rollback alike (#198).
// It fails toward nudging: a new version, a failed checkpoint, or a scope whose
// membership moved (a file left it, which records no version) all bump. Only a
// scope that provably matches the newest version nudges nothing.
//
// The agent is told here too (#213), keyed by trigger: a settled file edit or a
// rollback emits files_changed naming what moved — including a file that left the
// scope. The llm-done close is the agent's own batch, which it just announced, and
// the baseline precedes any agent; neither emits. agentWatching is the edit's
// attribution (a rollback is the server's own write, always true).
func (c *PrereviewController) checkpointVersions(trigger, changelog string, agentWatching bool) {
	if c.Versions == nil {
		return
	}
	scope := c.versionScope()
	cp, created, err := c.Versions.Checkpoint(scope, trigger, changelog)
	if err != nil {
		slog.Warn("version checkpoint failed", "trigger", trigger, "err", err)
	}
	if trigger != VersionTriggerBaseline && trigger != VersionTriggerReviewerEdit && (created || err != nil || !c.Versions.MatchesLatest(scope)) {
		c.reviewedGen.Add(1)
	}
	if cause := filesChangedCause[trigger]; cause != "" && err == nil && len(cp.Changed) > 0 {
		version := 0 // omitted on the wire: no version was recorded (a file only left the scope)
		if created {
			version = cp.Seq
		}
		c.notifyFilesChanged(cp.Changed, version, cause, agentWatching || trigger == VersionTriggerRollback)
	}
}

// filesChangedCause maps the version triggers that tell the agent to the cause
// they report; the rest (baseline, llm-done) map to "".
var filesChangedCause = map[string]string{
	VersionTriggerFileEdit: FilesChangedEdit,
	VersionTriggerRollback: FilesChangedRollback,
}

// notifyFilesChanged emits files_changed. Agent mode only, and never after end —
// the consumer's only stop signal — since the watcher goroutine outlives
// EndSession. A failure is logged: the version is recorded either way.
func (c *PrereviewController) notifyFilesChanged(files []string, version int, cause string, agentWatching bool) {
	if c.Emitter == nil || c.emitDisabled.Load() {
		return
	}
	if err := c.Emitter.EmitFilesChanged(files, version, cause, agentWatching, time.Now()); err != nil {
		slog.Warn("emit files_changed", "cause", cause, "err", err)
	}
}

// currentLLMState reads the agent's current status state ("working"/"done"/""),
// treating a missing or unreadable file as idle (""). Used by the watcher to
// detect the working→done transition that triggers an llm-done checkpoint.
func (c *PrereviewController) currentLLMState() string {
	s, err := readLLMStatus(c.statusPath())
	if err != nil {
		return ""
	}
	return s.State
}

// applyVersionList populates state.Versions with the selected file's timeline
// (newest first) for the Versions panel. Cheap by-path read of the store's
// history; called from Mount and every version action so the panel stays live.
func (c *PrereviewController) applyVersionList(state *PrereviewState) {
	state.Versions = nil
	if c.Versions == nil || state.SelectedFile == "" {
		return
	}
	hist, err := c.Versions.FileHistory(state.SelectedFile)
	if err != nil {
		slog.Warn("load file version history", "file", state.SelectedFile, "err", err)
		return
	}
	items := make([]VersionListItem, 0, len(hist))
	for i := len(hist) - 1; i >= 0; i-- { // newest first
		h := hist[i]
		// "What changed" (#155) = this file's diff from the PREVIOUS history entry
		// (hist is oldest→newest, so hist[i-1] is the predecessor). i==0 is the
		// file's first version — no predecessor, so Summary is Initial.
		var olderSHA string
		if i > 0 {
			olderSHA = hist[i-1].SHA
		}
		items = append(items, VersionListItem{
			Seq:       h.Seq,
			Label:     versionLabel(h.Trigger),
			When:      h.TS.Local().Format("15:04:05"),
			Current:   i == len(hist)-1,
			Viewing:   state.ViewingVersion && state.VersionViewSeq == h.Seq,
			Deleted:   h.SHA == "",
			Changelog: h.Changelog,
			Summary:   c.versionSummary(state.SelectedFile, olderSHA, h.SHA),
		})
	}
	state.Versions = items
}

// reloadLiveDiff rebuilds the live (base..working) diff for the selected file and
// clears version-view mode. The single path back to "current" from a historical
// view, shared by ExitVersionView and RestoreVersion. loadDiffCached invalidates
// on mtime, so a just-restored file reloads fresh.
func (c *PrereviewController) reloadLiveDiff(state *PrereviewState) {
	state.ViewingVersion = false
	state.VersionViewSeq = 0
	state.VersionViewDiff = false
	if state.SelectedFile == "" {
		c.showDiff(state, nil)
		c.applyVersionList(state)
		return
	}
	diff, err := c.loadDiffCached(state.Base, state.SelectedFile)
	if err != nil {
		slog.Warn("reload live diff", "file", state.SelectedFile, "err", err)
		c.showDiff(state, nil)
	} else {
		c.showDiff(state, diff)
		c.relocateSelected(state)
	}
	c.applyVersionList(state)
}

// ViewVersion opens a historical version of the selected file read-only in the
// right pane (the store hands back the exact bytes; RenderBytesAsFile turns them
// into the same *FileDiff the live pane renders). It's a view MODE, not a file
// write — nothing on disk changes. Selection/compose affordances are cleared
// because historical line coords don't match disk (see the template's
// !ViewingVersion gate).
func (c *PrereviewController) ViewVersion(state PrereviewState, ctx *livetemplate.Context) (PrereviewState, error) {
	if c.Versions == nil || state.SelectedFile == "" {
		return state, nil
	}
	seq := ctx.GetInt("seq")
	data, err := c.Versions.Restore(state.SelectedFile, seq)
	switch {
	case errors.Is(err, ErrVersionTombstone):
		c.showHistoricalDiff(&state, &gitdiff.FileDiff{Path: state.SelectedFile, Note: "file did not exist at this version"})
	case err != nil:
		return state, fmt.Errorf("view version %d: %w", seq, err)
	default:
		c.showHistoricalDiff(&state, gitdiff.RenderBytesAsFile(state.SelectedFile, data))
	}
	state.ViewingVersion = true
	state.VersionViewDiff = false
	state.VersionViewSeq = seq
	state.SelectionAnchor, state.SelectionEnd = 0, 0
	state.CommentMode = ""
	c.applyVersionList(&state)
	return state, nil
}

// DiffVersion shows a prior version diffed against the CURRENT working-tree file
// ("Diff vs current") — a read-only view mode like ViewVersion, but the pane
// renders the line diff (via gitdiff.DiffContents, a pure-Go Myers diff over the
// two blobs — no git). A tombstone (the file didn't exist at that version) diffs
// as an all-addition against nothing. No disk change.
func (c *PrereviewController) DiffVersion(state PrereviewState, ctx *livetemplate.Context) (PrereviewState, error) {
	if c.Versions == nil || state.SelectedFile == "" {
		return state, nil
	}
	seq := ctx.GetInt("seq")
	oldData, err := c.Versions.Restore(state.SelectedFile, seq)
	if err != nil && !errors.Is(err, ErrVersionTombstone) {
		return state, fmt.Errorf("diff version %d: %w", seq, err)
	}
	// Tombstone ⇒ oldData nil ⇒ everything in current reads as an addition.
	curData, _ := os.ReadFile(filepath.Join(c.RepoPath, state.SelectedFile))
	c.showHistoricalDiff(&state, gitdiff.DiffContents(state.SelectedFile, oldData, curData))
	state.ViewingVersion = true
	state.VersionViewDiff = true
	state.VersionViewSeq = seq
	state.SelectionAnchor, state.SelectionEnd = 0, 0
	state.CommentMode = ""
	c.applyVersionList(&state)
	return state, nil
}

// ExitVersionView leaves the read-only historical view and returns to the live
// diff. No disk change.
func (c *PrereviewController) ExitVersionView(state PrereviewState, ctx *livetemplate.Context) (PrereviewState, error) {
	c.reloadLiveDiff(&state)
	return state, nil
}

// RestoreVersion rolls the selected file back to a prior version — the payoff of
// the whole milestone. It performs the anti-desync sequence in order: (1)
// force-pause the agent so it stops applying while the reviewer re-steers (this
// is what prevents desync with the LLM's own /rewind checkpoint stack), (2) write
// the version's bytes to disk (or delete the file for a tombstone), (3) record a
// new rollback checkpoint so history stays append-only (never rewritten), and
// (4) return to the live diff + nudge a refresh. The rollback is itself a new
// version, so it too is undoable.
func (c *PrereviewController) RestoreVersion(state PrereviewState, ctx *livetemplate.Context) (PrereviewState, error) {
	if c.Versions == nil || state.SelectedFile == "" {
		return state, nil
	}
	seq := ctx.GetInt("seq")
	data, err := c.Versions.Restore(state.SelectedFile, seq)
	if err != nil && !errors.Is(err, ErrVersionTombstone) {
		return state, fmt.Errorf("restore version %d: %w", seq, err)
	}

	// Rollback is decoupled from the send-mode (#119): restoring a file does NOT
	// flip Live/Batching — that's the reviewer's own choice, not something undoing
	// a file should override. We deliberately do NOT scheduleEmit here either: the
	// comments are unchanged, so a snapshot would carry nothing new — the agent
	// learns of the restore from files_changed (step 2), and the next mutation's
	// emit re-anchors against the restored disk. (In Live mode a
	// still-open comment on the restored region can be re-addressed on that next
	// emit — resolve/delete it as part of rolling back if you don't want it redone.)

	// (1) Apply to disk: write the restored bytes, or delete for a tombstone.
	full, perr := gitdiff.WritableWithin(c.RepoPath, state.SelectedFile)
	if perr != nil {
		return state, fmt.Errorf("restore version %d: %w", seq, perr)
	}
	if errors.Is(err, ErrVersionTombstone) {
		if rerr := os.Remove(full); rerr != nil && !errors.Is(rerr, os.ErrNotExist) {
			return state, fmt.Errorf("remove restored file: %w", rerr)
		}
	} else if werr := os.WriteFile(full, data, 0o644); werr != nil {
		return state, fmt.Errorf("write restored file: %w", werr)
	}

	// (2) Record the rollback as a new, append-only version, and tell the agent
	// (#213): the file moved under it even though no comment did. The server made
	// this write itself, so it is never the agent's own edit.
	c.checkpointVersions(VersionTriggerRollback, "", true)

	// (3) Back to the live diff (now showing the restored content) + refresh nudge.
	c.reloadLiveDiff(&state)
	state.PendingRefresh = true
	return state, nil
}

// ToggleAgentPause flips the agent between paused and running (#119). Pausing
// holds the drain so the reviewer can batch up work; resuming releases it and
// re-arms the emit so the accumulated batch ships in one snapshot.
func (c *PrereviewController) ToggleAgentPause(state PrereviewState, ctx *livetemplate.Context) (PrereviewState, error) {
	paused := !state.AgentPaused
	c.setAgentPaused(paused)
	state.AgentPaused = paused
	if !paused {
		c.scheduleEmit() // resume flushes the batch accumulated while paused
	}
	return state, nil
}

// ResumeAgent clears the pause and releases the drain: the batch accumulated
// while paused ships on the next emit. Bound to the "Resume — send batch" button
// on the batching banner (the manual Pause is the only thing that sets it now —
// rollback no longer force-pauses, see RestoreVersion).
func (c *PrereviewController) ResumeAgent(state PrereviewState, ctx *livetemplate.Context) (PrereviewState, error) {
	c.setAgentPaused(false)
	state.AgentPaused = false
	c.scheduleEmit() // release: flush the held batch
	return state, nil
}

// pausedMarkerPath is the .prereview/paused marker for this session's store.
func (c *PrereviewController) pausedMarkerPath() string {
	return filepath.Join(filepath.Dir(c.CSVPath), PausedMarkerName)
}

// applyPaused refreshes state.AgentPaused from the marker file (present ⇒ paused).
func (c *PrereviewController) applyPaused(state *PrereviewState) {
	_, err := os.Stat(c.pausedMarkerPath())
	state.AgentPaused = err == nil
}

// setAgentPaused writes or removes the paused marker.
func (c *PrereviewController) setAgentPaused(paused bool) {
	if paused {
		if err := os.WriteFile(c.pausedMarkerPath(), []byte("1\n"), 0o644); err != nil {
			slog.Warn("write paused marker", "err", err)
		}
		return
	}
	if err := os.Remove(c.pausedMarkerPath()); err != nil && !errors.Is(err, os.ErrNotExist) {
		slog.Warn("remove paused marker", "err", err)
	}
}
