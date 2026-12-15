package review

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/livetemplate/livetemplate"
)

// flushSnapshot re-anchors every commented file, persists the CSV (state.Comments is
// this tab's write-back buffer, so the whole list is written either way), and (in agent
// mode) emits a snapshot event carrying the full actionable snapshot. Shared by
// the emit path and EndSession. The CSV only becomes a contract at handoff, so
// re-anchoring here gives the consumer accurate line numbers (and an explicit
// anchor_status=outdated where it cannot be trusted); the stream snapshot is
// filtered to actionable rows and the consumer dedupes by id.
func (c *HandcarController) flushSnapshot(state *HandcarState) error {
	c.relocateAll(state)
	if err := c.persist(state.Comments); err != nil {
		return fmt.Errorf("final csv write: %w", err)
	}
	// Re-anchor suggestions across all files too, so the decisions we emit carry
	// accurate line numbers + anchor_status: an accepted edit the LLM already
	// applied re-anchors as outdated and drops from the snapshot (#98 Phase 3).
	c.relocateSuggestionsAll(state)
	state.ThreadEntries = loadThreads(c.CSVPath) // #149: fresh threads for the final flush
	state.Applied = loadAppliedSet(c.CSVPath)    // #159: applied acks drop from the flush
	if c.Emitter != nil {
		// SCOPED slices (#171) — the agent must not be handed the previous file's work.
		// persist() above deliberately saves the FULL state.Comments: it's the tab's
		// copy of every row, and scoping it would hide other files' rows from this tab.
		c.applyQuestionAnswers(state) // the agent's latest done marks
		if err := c.emitSnapshotOf(state); err != nil {
			return fmt.Errorf("emit snapshot event: %w", err)
		}
	}
	return nil
}

// EndSession is the agent-mode terminator. It first flushes a final snapshot
// snapshot — so comments left since the last emitted snapshot still reach the
// consumer (dedup-by-id makes a redundant snapshot harmless, and the alternative would
// silently strand them in the CSV but never the stream) — then emits the single
// end event (the only event the consumer loop treats as "stop") and
// shuts the server down on the same delay as Quit, so the framework renders the
// "session ended" banner before the WebSocket is torn down. The LLM's
// background job completing is the second, redundant terminator.
func (c *HandcarController) EndSession(state HandcarState, ctx *livetemplate.Context) (HandcarState, error) {
	return c.endSession(state, false)
}

// ApproveAndEnd is the approve button (ApproveLabel): it ends the session as
// EndSession does, telling the agent to go on with its next step, or to go on
// as approved when it named none (#278): the `end` event carries
// approved:true. A review no agent waits on has nothing to approve.
func (c *HandcarController) ApproveAndEnd(state HandcarState, ctx *livetemplate.Context) (HandcarState, error) {
	if state.ApproveLabel() == "" {
		state.Flash = "No agent waits on this review, so there is nothing to approve."
		return state, nil
	}
	// The agent owes the reviewer an answer or a change, or is asking: the
	// button is not offered then, and its shortcut does nothing either.
	if why := state.NextStepHold() + state.NextStepBlock(); why != "" {
		state.Flash = why + "."
		return state, nil
	}
	// Something still waits on the reviewer: ask first. The dialog's
	// "anyway" button goes on.
	if state.NextStepWaits() && ctx.GetString("anyway") == "" {
		state.ConfirmNextStep = true
		return state, nil
	}
	state.ConfirmNextStep = false
	state, err := c.endSession(state, true)
	// A run's review hands over to the run's timeline, which opens the next
	// review once there is one. The button posts a plain form for this
	// (lvt-form:no-intercept); the shortcut's WebSocket action cannot
	// redirect, and keeps the ended banner with its link.
	if err == nil && state.RunStep != "" {
		_ = ctx.Redirect(runTimeline, http.StatusSeeOther)
	}
	return state, err
}

// runTimeline is the address of a run's timeline, beside its reviews
// (internal/runpage).
const runTimeline = "/_run/"

// CancelNextStep closes the dialog ApproveAndEnd opened, so the reviewer can
// answer what still waits.
func (c *HandcarController) CancelNextStep(state HandcarState, ctx *livetemplate.Context) (HandcarState, error) {
	state.ConfirmNextStep = false
	return state, nil
}

// endSession is EndSession and ApproveAndEnd: final snapshot, then the one `end`.
func (c *HandcarController) endSession(state HandcarState, approved bool) (HandcarState, error) {
	c.closeEditWindows() // the reviewer's rewrites of this session, for the learner
	// Stop the debounced emitter and block new emits BEFORE the final flush, so a
	// queued snapshot can't fire AFTER end — the skill's only stop signal.
	// The synchronous flushSnapshot below is the last, authoritative snapshot.
	c.emitDisabled.Store(true)
	c.stopPendingEmit()
	if err := c.flushSnapshot(&state); err != nil {
		return state, err
	}
	if c.Emitter != nil {
		var err error
		if approved {
			var files map[string]string
			if c.sawCurrentFiles(state) {
				files = c.approvedFiles(state)
			}
			err = c.Emitter.EmitApproved(time.Now(), files)
		} else {
			err = c.Emitter.EmitEnd(time.Now(), false)
		}
		if err != nil {
			return state, fmt.Errorf("emit end event: %w", err)
		}
	}
	state.SessionEnded = true
	state.SessionApproved = approved
	clearUndo(&state)
	c.requestShutdown()
	return state, nil
}

// sawCurrentFiles reports whether this tab shows the reviewed files as they
// are on disk. When it does not (the agent is mid-batch, or an edit settled
// that the reviewer has not refreshed to see), the approval still ends the
// review, but it names no file: the server does not vouch for text the
// reviewer was not shown.
//
// An edit is noticed once it settles (#198), so one made in the last moments
// before the tap can still be hashed unseen. The check narrows that window; it
// does not close it.
func (c *HandcarController) sawCurrentFiles(state HandcarState) bool {
	return !state.PendingRefresh && state.LLMState != LLMStateWorking && c.reviewedGen.Load() == state.SeenReviewedGen
}

// approvedFiles is the content hash of each file in the review's scope, as it
// is on disk now: what the reviewer is approving. A file the change deleted is
// recorded as ApprovedDeleted, so its removal is part of what was approved. One
// that cannot be read for another reason is left out, and so not vouched for.
// Nil when the scope is larger than MaxApprovedFiles.
func (c *HandcarController) approvedFiles(state HandcarState) map[string]string {
	var paths []string
	if state.SingleFile != "" {
		paths = []string{state.SingleFile}
	} else {
		for _, f := range scopeFiles(state.Files, false) {
			paths = append(paths, f.Path)
		}
	}
	if len(paths) > MaxApprovedFiles {
		return nil
	}
	files := make(map[string]string, len(paths))
	for _, p := range paths {
		data, err := os.ReadFile(filepath.Join(c.RepoPath, filepath.FromSlash(p)))
		if errors.Is(err, os.ErrNotExist) {
			files[p] = ApprovedDeleted
			continue
		}
		if err != nil {
			continue
		}
		sum := sha256.Sum256(data)
		files[p] = hex.EncodeToString(sum[:])
	}
	return files
}

// Quit gracefully shuts the HTTP server down. The actual shutdown is
// dispatched on a delay so the framework gets to render `Quitting=true`
// back to the client before the WebSocket is torn down — otherwise the
// browser sees a sudden disconnect with no UI feedback.
func (c *HandcarController) Quit(state HandcarState, ctx *livetemplate.Context) (HandcarState, error) {
	// Stop emitting on the way out (same terminal reasoning as EndSession).
	c.emitDisabled.Store(true)
	c.stopPendingEmit()
	state.Quitting = true
	c.requestShutdown()
	return state, nil
}

// requestShutdown dispatches the graceful shutdown on a delay so the framework
// can render the final state (Quitting / SessionEnded) back to the client
// before the WebSocket is torn down. No-op when ShutdownReq is unset (tests).
func (c *HandcarController) requestShutdown() {
	if c.ShutdownReq == nil {
		return
	}
	go func() {
		time.Sleep(300 * time.Millisecond)
		select {
		case c.ShutdownReq <- struct{}{}:
		default:
		}
	}()
}
