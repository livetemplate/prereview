package review

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/livetemplate/livetemplate"
)

// controller_status.go wires the INBOUND agent-status signal
// (.handcar/llm-status.json) into the live UI. The agent (via the skill)
// writes what it is doing; a single background watcher fans each change out to
// every open tab via Session.TriggerAction, and Mount reads the file on connect
// so late/reconnecting tabs render current status. See llmstatus.go for the
// file format and controller.go for the guarded session handle.

// statusPath is the .handcar/llm-status.json path for this session's store.
func (c *HandcarController) statusPath() string {
	return LLMStatusPath(c.CSVPath)
}

// agentSignalFingerprint is a cheap combined change key for the inbound
// agent-written files the watcher fans out on: the global status file, the
// per-comment processed-markers file, the LLM's suggestions file (#98), the
// thread replies, the applied/reverted acks, and the quiz file (#191). Any one
// changing flips the key, so a single watcher covers them all without extra
// goroutines — a new suggestion or quiz appears live with no server restart.
//
// agent-cursor.json is deliberately NOT one of them: a blocked watch rewrites it
// every heartbeat, so its mtime would make this a PERIODIC re-render of every tab.
// The watcher keys on AgentPresence instead, which changes only on a state
// transition (#194).
func (c *HandcarController) agentSignalFingerprint() string {
	return signalFingerprint(statusFingerprint(c.statusPath()), c)
}

// signalFingerprint joins the status file's fingerprint (computed by the caller,
// which the watcher also needs on its own) with every other agent sidecar's.
func signalFingerprint(statusFP string, c *HandcarController) string {
	return statusFP + "|" +
		statusFingerprint(c.processedPath()) + "|" +
		statusFingerprint(AnsweredPath(c.CSVPath)) + "|" +
		statusFingerprint(c.suggestionsPath()) + "|" +
		statusFingerprint(AgentRepliesPath(c.CSVPath)) + "|" +
		statusFingerprint(AppliedPath(c.CSVPath)) + "|" +
		statusFingerprint(RevertedPath(c.CSVPath)) + "|" +
		statusFingerprint(c.quizPath()) + "|" +
		statusFingerprint(QuestionsPath(c.CSVPath)) + "|" +
		statusFingerprint(ExplainPath(c.CSVPath)) + "|" +
		statusFingerprint(JudgmentsPath(c.CSVPath)) + "|" +
		statusFingerprint(WithdrawnPath(c.CSVPath))
}

// agentFileSeen is the fingerprint an agent item file is reloaded on: its own
// and the withdrawals file's, since a withdrawal re-stamps the items it names.
func (c *HandcarController) agentFileSeen(path string) string {
	return statusFingerprint(path) + "|" + statusFingerprint(WithdrawnPath(c.CSVPath))
}

// AgentPresence is what the server can OBSERVE about the queue's consumer
// (#194), as opposed to what the agent volunteers. It is server-wide (the
// watcher computes it once per tick and every tab copies it) and doubles as a
// fan-out key, so every field changes only on a state transition or at minute
// resolution — never per heartbeat.
type AgentPresence struct {
	Attached   bool   `json:"attached"`    // a blocking watch is on the stream right now
	PickedUp   bool   `json:"picked_up"`   // the queue has been read at least once
	Polled     bool   `json:"polled"`      // the last read was a one-shot `comments --json`
	Behind     bool   `json:"behind"`      // events were emitted after the last delivery
	PickupAt   string `json:"pickup_at"`   // when it was read, while not attached
	Quiet      bool   `json:"quiet"`       // not attached, and no agent signal for AgentStallAfter
	QuietSince string `json:"quiet_since"` // the last agent signal, while not attached
	// deliveredSeq is the cursor's seq, for the turn lock (hold.go): an attached
	// watch past a batch's seq has finished that batch.
	deliveredSeq int
}

func (p AgentPresence) key() string { return fmt.Sprintf("%+v", p) }

// agentPresence derives the presence from agent-cursor.json. lastSignal is the
// watcher's record of the agent's last other signal (a sidecar or reviewed-file
// change), so the stall clock never re-scans the disk. A missing cursor (no
// reader yet, or an older agent binary) is simply "never picked up".
func (c *HandcarController) agentPresence(now, lastSignal time.Time) AgentPresence {
	cur, mtime, err := readAgentCursor(AgentCursorPath(c.CSVPath))
	if err != nil {
		return AgentPresence{}
	}
	p := AgentPresence{PickedUp: cur.PickedUp(), Polled: cur.Mode == AgentCursorPoll, deliveredSeq: cur.DeliveredSeq}
	if p.Attached = cur.Attached(mtime, now); p.Attached {
		return p
	}
	p.Behind = !p.Polled && cur.DeliveredSeq < c.Emitter.LastSeq()
	p.PickupAt = clockMinute(mtime)
	last := mtime
	if lastSignal.After(last) {
		last = lastSignal
	}
	p.QuietSince = clockMinute(last)
	p.Quiet = now.Sub(last) >= AgentStallAfter
	return p
}

// clockMinute is the minute-resolution wall-clock label, in the thread
// timestamps' layout — minute resolution also bounds how often it can change.
func clockMinute(t time.Time) string { return t.Local().Format(clockLayout) }

// applyAgentCursor copies the watcher's cached presence onto state for the
// zero-arg phase methods (state_queue.go); it computes one only before the
// watcher's first tick (or outside agent mode, where nothing ticks).
func (c *HandcarController) applyAgentCursor(state *HandcarState) {
	if p := c.presence.Load(); p != nil {
		state.Agent = *p
		return
	}
	state.Agent = c.agentPresence(time.Now(), time.Time{})
}

// reviewedFilesFingerprint is a cheap mtime+size key over the files under REVIEW
// (versionScope) — the deterministic "the reviewed file was edited" signal,
// independent of any agent command. An empty scope (external mode, or no version
// store) yields "", so the watcher simply never fires on a reviewed-file change
// there. It's the same shape as agentSignalFingerprint, just over review content
// instead of the agent's sidecar files.
//
// Cost: a stat per scoped file. Listing the scope is the expensive part (in git
// mode, four `git` runs over the whole repo), so the watcher's ticks go through
// scopeScan, which paces it.
func (c *HandcarController) reviewedFilesFingerprint() string {
	fp, _ := c.reviewedFingerprints()
	return fp
}

// reviewedFingerprints is reviewedFilesFingerprint plus the same key per file
// (by absolute path), from one pass over the scope. The per-file keys let the
// watcher name which files moved, to tell the server's own writes apart (#304).
func (c *HandcarController) reviewedFingerprints() (string, map[string]string) {
	return fingerprintScope(c.versionScope())
}

func fingerprintScope(scope []FileRef) (string, map[string]string) {
	var b strings.Builder
	perFile := map[string]string{}
	for _, f := range scope {
		fp := statusFingerprint(f.AbsPath)
		perFile[f.AbsPath] = fp
		b.WriteString(fp)
		b.WriteByte('|')
	}
	return b.String(), perFile
}

// The watcher lists the review's scope at most this often, and at least this
// often once nothing has moved for a while. Between listings it stats the files
// the last one found, so an edit to a file already under review is still seen
// on the next tick; only a file's first edit waits for a listing.
const (
	ScopeScanMin = LLMStatusPollInterval
	ScopeScanMax = 5 * time.Second
	// scopeScanShare bounds the cost on a repo where listing is slow: the pause
	// is at least this many times the last listing's duration (2% of the time).
	scopeScanShare = 50
)

// scopeScan paces the watcher's listings of the review's scope. An idle server
// used to list it on every tick, which on a large repo kept a core busy for
// each running review. It belongs to the watcher's goroutine.
type scopeScan struct {
	refs  []FileRef
	at    time.Time // the tick of the last listing
	next  time.Time
	every time.Duration
}

// scope returns the files under review as of the last listing, listing them
// again when one is due or force is set (the agent signalled: it may have
// touched a new file). list is versionScope. The pause doubles while a listing
// finds the same files and starts over when it finds others.
func (s *scopeScan) scope(now time.Time, force bool, list func() []FileRef) []FileRef {
	if !force && s.refs != nil && now.Before(s.next) {
		return s.refs
	}
	start := time.Now()
	refs := list()
	took := time.Since(start)
	if refs == nil {
		refs = []FileRef{}
	}
	if s.refs == nil || force || !slices.Equal(refs, s.refs) {
		s.every = ScopeScanMin
	} else {
		s.every = min(max(s.every*2, ScopeScanMin), ScopeScanMax)
	}
	s.refs, s.at = refs, now
	s.next = now.Add(max(s.every, scopeScanShare*took))
	return refs
}

// fresh reports whether the scope was listed on this tick.
func (s *scopeScan) fresh(now time.Time) bool { return s.at.Equal(now) }

// hurry makes the next tick list again and the pause start over: a file under
// review just changed, so whoever is editing may touch another next.
func (s *scopeScan) hurry(now time.Time) { s.every, s.next = 0, now }

// applyLLMStatus refreshes the LLM-status fields on state from the status file.
// A missing file resets to idle; a malformed/torn read leaves the previous good
// value intact so the UI doesn't flicker (the agent writes atomically and the
// next poll self-corrects regardless).
func (c *HandcarController) applyLLMStatus(state *HandcarState) {
	s, err := readLLMStatus(c.statusPath())
	switch {
	case err == nil:
		state.LLMState, state.LLMMessage = s.State, s.Message
	case os.IsNotExist(err):
		state.LLMState, state.LLMMessage = "", ""
	default:
		slog.Debug("llm-status: keeping previous value on unreadable file", "err", err)
	}
	state.EditsSettling = c.editsSettling.Load() && state.LLMState != LLMStateWorking
	c.applyTurn(state)
	// Every caller (Mount, OnConnect, the watcher's fan-out) wants the observed
	// consumer state alongside the agent's own echo.
	c.applyAgentCursor(state)
}

// OnConnect captures the connecting group's Session so the background llm-status
// watcher can fan updates out to every open tab. It also refreshes the status
// fields from the file: LLMState is not persisted, so the restored connect-time
// state has it blank, and the connect render must reflect the current file (the
// same value the initial GET/SSR rendered) or a tab that opened mid-work would
// desync from its own server-rendered DOM.
func (c *HandcarController) OnConnect(state HandcarState, ctx *livetemplate.Context) (HandcarState, error) {
	c.sessionMu.Lock()
	c.session = ctx.Session()
	c.sessionMu.Unlock()
	c.applyLLMStatus(&state)
	// Same reasoning as applyLLMStatus above: the view prefs are no longer
	// lvt:"persist", so the restored connect-time state has them zeroed — reload
	// them from the per-user file so the connect render matches the initial
	// GET/SSR (the durable choice, not the default).
	c.applyUIPrefs(&state)
	// A site that attached, or a question about running one, between the page's
	// first render and this connect had no connection to broadcast to (the
	// session above is set only now). Take it from the controller here, as Mount
	// does, or the tab shows neither until it is reloaded.
	c.applyLive(&state, ctx)
	state.SiteRunAsk = c.pendingSiteRun()
	return state, nil
}

// LLMStatusChanged is dispatched by the watcher (via Session.TriggerAction) to
// every open tab when the status file changes. Fan-out re-runs this handler
// against each tab's OWN state, so it must re-read the file itself rather than
// rely on any payload.
func (c *HandcarController) LLMStatusChanged(state HandcarState, ctx *livetemplate.Context) (HandcarState, error) {
	prev := state.LLMState
	// Capture the suggestion IDs already loaded BEFORE applySuggestions overwrites
	// state.Suggestions, so we can tell a genuinely-new proposal from an unrelated
	// status/processed tick (this handler fans out on all three). Valid because
	// state.Suggestions is retained in the live session across dispatches (it's
	// re-zeroed only on reconnect, where Mount reloads it — hence this check lives
	// here, never in Mount, where the prior set is always empty).
	prevSuggestionIDs := suggestionIDSet(state.Suggestions)
	prevQuestionIDs := map[string]bool{}
	for _, set := range state.QuestionSets {
		prevQuestionIDs[set.ID] = true
	}
	c.applyLLMStatus(&state)
	// The watcher also fires this on a processed.jsonl change (the agent marked a
	// comment "worked on"), so refresh the per-comment badges here too — a cheap
	// by-ID flag flip on the existing comments (no reload/re-anchor).
	c.applyProcessed(&state)
	// ...and on a suggestions.jsonl change (the LLM proposed an edit): reload the
	// suggestions and re-anchor the selected file's against the live in-memory
	// CurrentDiff, so a new suggestion box appears inline with no reload.
	c.applySuggestions(&state)
	c.relocateSuggestionsSelected(&state)
	// ...and on an agent-replies.jsonl change (the agent posted a thread reply, #149):
	// reload the merged threads so the note appears under its card with no reload.
	state.ThreadEntries = loadThreads(c.CSVPath)
	// ...and on an applied.jsonl change (#159): reload the applied set so an accepted
	// suggestion flips to "applied" live.
	state.Applied = loadAppliedSet(c.CSVPath)
	// ...and on a quiz.jsonl change (#191): reload and ground the quizzes, so a
	// freshly generated quiz appears with no reload. Gated like the walkthrough:
	// grounding builds the change index. Answers reload every time, so one given
	// in another tab shows here.
	if c.agentFileSeen(c.quizPath()) != state.QuizSeen {
		c.applyQuiz(&state)
	} else {
		state.QuizAnswers = loadQuizAnswers(c.quizAnswersPath())
	}
	// ...and on a questions.jsonl change: reload and ground the agent's question
	// sets, gated like the quiz. The answers and done marks reload every time.
	if c.agentFileSeen(QuestionsPath(c.CSVPath)) != state.QuestionsSeen {
		c.applyQuestions(&state)
	} else {
		c.applyQuestionAnswers(&state)
	}
	// A brand-new question set turns Questions back on in its file's filter,
	// as a new suggestion does (#116); a revision keeps its id.
	state.revealKind(navQuestion, newItemFiles(prevQuestionIDs, state.QuestionSets, func(q QuestionSet) (string, string) { return q.ID, q.File }))
	// ...and on an explain.jsonl change (#115): reload the walkthrough and ground
	// it. Gated like judgments below: the fan-out fires for every agent signal.
	// (Edits to the reviewed files reach it through RefreshDiff → Mount.)
	if c.agentFileSeen(ExplainPath(c.CSVPath)) != state.ExplainSeen {
		c.applyExplain(&state)
	}
	// ...and on a judgments.jsonl change (M2): re-apply checks so a fresh judge
	// verdict replaces "not run" / the waiting state with no reload. Gated on that
	// file's fingerprint: the watcher fans out for every agent signal, and most
	// ticks don't touch verdicts.
	if fp := statusFingerprint(JudgmentsPath(c.CSVPath)); fp != state.JudgmentsSeen {
		state.JudgmentsSeen = fp
		c.reapplyChecks(&state)
	}
	// #116: if the agent submitted a brand-new suggestion while the inline boxes
	// were toggled off, reveal them — a hidden toggle must never silently swallow
	// fresh proposals. Gated on a genuinely-new ID (a revision re-appends the same
	// id and a status/processed tick adds none), so the reviewer can still keep
	// suggestions hidden across unrelated updates.
	state.revealKind(navSuggestion, newItemFiles(prevSuggestionIDs, state.Suggestions, func(sg Suggestion) (string, string) { return sg.ID, sg.File }))
	state.closeNewSuggestions(prevSuggestionIDs)
	state.closeNewQuestions(prevQuestionIDs)
	switch {
	case prev == LLMStateWorking && state.LLMState == LLMStateDone && c.CopyOf == "":
		// The agent just finished a batch and edited files, so this tab's diff is
		// now stale. Offer a non-intrusive refresh (per-tab; cleared by RefreshDiff)
		// rather than auto-reloading, so the user keeps scroll + any draft. A copy
		// (--copy-of) is not stale yet: its refresh comes when the copy settles.
		state.PendingRefresh = true
	case state.LLMState == LLMStateWorking:
		// A new batch started (e.g. the user handed off again while the agent was
		// working, and it's now processing the queued batch). Supersede any stale
		// refresh nudge — the diff is mid-edit again, so refreshing now would show a
		// half-applied state; the nudge re-appears when THIS batch finishes. Keeps
		// the working pill and the refresh bar mutually exclusive.
		state.PendingRefresh = false
	}
	c.takeDiskChange(&state)
	// A reviewed-file edit SETTLED since this tab last rebuilt its diff (the
	// watcher bumps the gen once per settled run, #198). Offer the same
	// non-intrusive refresh the working→done path does — the view stays frozen
	// (scroll/drafts survive) until the reviewer refreshes, which rebuilds and
	// re-anchors. Placed after the switch so a raw edit surfaces even when the
	// agent never wrote a status — but never while working, so the suppression
	// above holds (the done that ends the batch re-arms it).
	if c.reviewedGen.Load() != state.SeenReviewedGen && state.LLMState != LLMStateWorking {
		state.PendingRefresh = true
	}
	state.noteNav()
	return state, nil
}

// takeDiskChange brings a tab in step with a change on disk that needs no
// notice to tap (#304). An open editor takes another writer's change at once:
// its buffer syncs by line id, so the caret and the undo history stay, and the
// settled-edit nudge is then already answered. A save by the reviewer from
// another editor shows in Reviewing mode too.
func (c *HandcarController) takeDiskChange(state *HandcarState) {
	seq := c.outsideSeq.Load()
	outside := seq != state.SeenOutsideSeq
	state.SeenOutsideSeq = seq
	switch {
	case state.ShowEdit():
		if c.editFileMoved(state) {
			c.reloadLiveDiff(state)
		}
		state.SeenReviewedGen = c.reviewedGen.Load()
	case outside && !state.ViewingVersion && state.SelectedFile != "":
		c.reloadLiveDiff(state)
	}
}

// agentAttached reports whether a blocking watch was on the stream at the
// watcher's last look.
func (c *HandcarController) agentAttached() bool {
	p := c.presence.Load()
	return p != nil && p.Attached
}

// RefreshDiff rebuilds the file list + diff (picking up the agent's edits, since
// loadDiffCached invalidates on mtime) and re-anchors comments, then clears the
// pending-refresh nudge. It reuses Mount so the rebuild logic lives in exactly
// one place.
func (c *HandcarController) RefreshDiff(state HandcarState, ctx *livetemplate.Context) (HandcarState, error) {
	state.PendingRefresh = false
	return c.Mount(state, ctx)
}

// WatchLLMStatus polls the status file and, whenever it changes, fans a
// LLMStatusChanged action out to every connected tab of the current session.
// One goroutine per server (not per connection): the status file is a single
// global signal and TriggerAction already fans out to all tabs, so a
// per-connection watcher would multiply re-renders by the number of tabs. It
// runs only in skill/stream mode (the only modes with an agent writing status)
// and returns when stop is closed (server shutdown).
func (c *HandcarController) WatchLLMStatus(stop <-chan struct{}, poll time.Duration) {
	ticker := time.NewTicker(poll)
	defer ticker.Stop()
	// Watch BOTH inbound agent signals with one goroutine: the global status file
	// (llm-status.json) and the per-comment markers (processed.jsonl). Either
	// changing fans out LLMStatusChanged, which refreshes status AND the "worked
	// on" badges. Combining the fingerprints keeps this a single cheap stat pair.
	last := c.agentSignalFingerprint() // don't broadcast the pre-existing state at startup
	// Also fingerprint the REVIEWED files, so a raw edit to the plan (no agent
	// command) is a first-class trigger alongside the sidecar signals — the agent
	// forgetting to write a status can no longer hide the fact that it edited.
	var scan scopeScan
	lastReviewed, lastPerFile := fingerprintScope(scan.scope(time.Now(), true, c.versionScope))
	// Track the agent's status state so we can checkpoint a version on the
	// working→done transition. openStore removes llm-status.json on launch, so a
	// fresh session starts idle and the first real "done" is a genuine transition.
	prevState := c.currentLLMState()
	// #194: the agent's last signal, for the stall clock — stamped here, where every
	// sidecar / reviewed-file change is already seen, instead of re-scanning mtimes.
	var lastSignal time.Time
	startPresence := c.agentPresence(time.Now(), lastSignal)
	c.presence.Store(&startPresence)
	lastPresence := startPresence.key()
	// #198: reviewed-file edits are held as PENDING until they settle, so a burst
	// of writes is one version and one refresh nudge, not one per write.
	var editsPending bool
	var lastEditAt time.Time
	// #213: whether a blocking `watch` was attached for EVERY edit in the pending
	// window — then none of them can be the agent's own (files_changed attribution).
	var watchingAll bool
	// #304: writes the server made for the reviewer's edits (Editing mode). They
	// settle into a reviewer-edit version and raise no refresh notice.
	var ownPending bool
	var lastOwnAt time.Time
	// --copy-of: the agent's "done" message, held until the copy of its last
	// edits has landed and settled (CopySettle); nil when none waits.
	var copyDone *string
	lastStatusFP := statusFingerprint(c.statusPath())
	lastImports := statusFingerprint(ImportsPath(c.CSVPath)) // drained at launch
	wasIdle := false
	for {
		select {
		case <-stop:
			return
		case now := <-ticker.C:
			// The status file's own fingerprint too: "done arrived" must mean a status
			// WRITE, not another sidecar (processed.jsonl…) moving under an old done.
			statusFP := statusFingerprint(c.statusPath())
			fp := signalFingerprint(statusFP, c)
			signalChanged := fp != last
			reviewed, perFile := fingerprintScope(scan.scope(now, signalChanged, c.versionScope))
			reviewedChanged := reviewed != lastReviewed
			if reviewedChanged && !scan.fresh(now) {
				// One write can touch files the last listing did not hold (a checkout,
				// an agent's batch). Whose write it was is decided from every file it
				// changed, so list again before deciding.
				reviewed, perFile = fingerprintScope(scan.scope(now, true, c.versionScope))
			}
			if reviewedChanged {
				scan.hurry(now)
			}
			ownOnly := reviewedChanged && c.onlyOwnWrites(lastPerFile, perFile)
			// #304: a change the agent cannot have made is the reviewer's, saved in
			// another editor. It is handled as their edit in handcar is: a hold,
			// a reviewer-edit version, no refresh notice.
			reviewerOnly := ownOnly
			if reviewedChanged && !ownOnly {
				reviewerOnly = c.noteOutsideEdit(lastPerFile, perFile, c.agentAttached(), now)
			}
			lastPerFile = perFile
			if signalChanged || (reviewedChanged && !reviewerOnly) {
				lastSignal = now // the reviewer's own edit is not a sign of the agent
			}
			pres := c.agentPresence(now, lastSignal)
			c.presence.Store(&pres)
			presenceKey := pres.key()
			last, lastReviewed = fp, reviewed

			// Read the FULL status (not just state) so the agent's done-message rides
			// into the checkpoint as the version's changelog (#155). Only on a change:
			// otherwise the state is what the previous tick saw. A torn/missing read
			// yields an empty status (State "") — same as idle.
			statusWritten := statusFP != lastStatusFP
			lastStatusFP = statusFP
			cur := LLMStatus{State: prevState}
			if statusWritten {
				cur, _ = readLLMStatus(c.statusPath())
			}

			// A reviewed file changed on disk — deterministic, no agent command. Open
			// (or extend) the pending window, unless the content already matches the
			// newest version: an mtime-only touch, or the reviewer's own rollback
			// (RestoreVersion checkpoints before the watcher sees its write).
			if reviewerOnly {
				ownPending, lastOwnAt = true, now
			} else if reviewedChanged && (editsPending || c.Versions == nil || !c.Versions.MatchesLatest(c.versionScope())) {
				if !editsPending {
					watchingAll = true // a new window
				}
				watchingAll = watchingAll && pres.Attached
				editsPending, lastEditAt = true, now
			}

			// Close the window — ONE checkpoint (which bumps the nudge gen only if it
			// recorded new content) — on whichever comes first: a "done" write (the
			// agent says the batch is finished; no prior "working" required), or
			// EditSettle of quiet while the agent isn't "working" (a human edit, or an
			// agent that writes no status). While working, only the done closes it.
			// The working→done boundary with nothing pending (out-of-scope edits)
			// still records its version, as before. This runs in the single
			// per-server goroutine, BEFORE the session guard below, so a version is
			// recorded exactly once even with no tab open.
			switch {
			case statusWritten && cur.State == LLMStateDone && (editsPending || prevState == LLMStateWorking) && c.CopyOf != "":
				// The copy lands up to a second after the agent's edit: its "done"
				// waits for it, and closes the window once the copy is quiet.
				msg := cur.Message
				copyDone, editsPending, lastEditAt = &msg, true, now
			case statusWritten && cur.State == LLMStateDone && (editsPending || prevState == LLMStateWorking):
				c.checkpointVersions(VersionTriggerLLMDone, cur.Message, false)
				editsPending = false
			case editsPending && cur.State != LLMStateWorking && now.Sub(lastEditAt) >= c.editSettle(cur.State):
				if copyDone != nil {
					c.checkpointVersions(VersionTriggerLLMDone, *copyDone, false)
					copyDone = nil
				} else {
					c.checkpointVersions(VersionTriggerFileEdit, "", watchingAll)
				}
				c.closeEditWindows() // the reviewer's rewrites in this window, if any
				editsPending = false
			}
			// The reviewer's own edits settle the same way. A window that also holds
			// another writer's edit closed above, and its version covers both.
			ownSettled := false
			if editsPending {
				ownPending = false // the open window's version covers these edits too
			} else if ownPending && cur.State != LLMStateWorking && now.Sub(lastOwnAt) >= EditSettle {
				c.checkpointVersions(VersionTriggerReviewerEdit, "", true)
				c.closeEditWindows() // the edits settled: record the rewrites
				ownPending, ownSettled = false, true
			}
			turnChanged := c.tickTurn(now, lastSignal, pres, statusWritten && cur.State == LLMStateDone, reviewedChanged && !reviewerOnly)
			settlingChanged := c.editsSettling.Swap(editsPending) != editsPending
			// Checks M3: the agent going idle (watching, not working) is when it can
			// be asked to learn from this review without competing with your work.
			idle := pres.Attached && cur.State != LLMStateWorking
			if idle && !wasIdle {
				c.maybeAutoLearn()
			}
			wasIdle = idle
			prevState = cur.State

			// #209: drain a new import here, once per server (no tab needed), then
			// show it in the open tabs.
			if fp := statusFingerprint(ImportsPath(c.CSVPath)); fp != lastImports {
				lastImports = fp
				if n, err := c.DrainImports(); err != nil {
					slog.Warn("import", "err", err)
				} else if n > 0 {
					c.broadcast("CommentsChanged")
				}
			}

			if !signalChanged && !reviewedChanged && !settlingChanged && !ownSettled && !turnChanged && presenceKey == lastPresence {
				continue
			}
			lastPresence = presenceKey
			c.broadcast("LLMStatusChanged")
		}
	}
}

// broadcast dispatches action to every open tab of the session (each re-runs it
// against its own state). No tab connected yet, or none open right now
// (ErrSessionDisconnected), is not an error: a later tab reads current state on
// Mount.
func (c *HandcarController) broadcast(action string) {
	c.sessionMu.Lock()
	session := c.session
	c.sessionMu.Unlock()
	if session == nil {
		return
	}
	if err := session.TriggerAction(action, nil); err != nil &&
		!errors.Is(err, livetemplate.ErrSessionDisconnected) {
		slog.Warn("broadcast: TriggerAction failed", "action", action, "err", err)
	}
}
