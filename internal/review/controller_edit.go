package review

import (
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/livetemplate/livetemplate"
	"github.com/livetemplate/prereview/gitdiff"
)

// editRequest is the payload of the "edit" action (#304): the ops the editor
// queued for one file since its last send.
type editRequest struct {
	Path string   `json:"path"`
	Ops  []EditOp `json:"ops"`
}

// Edit applies the editor's ops to the file's buffer and writes the file at
// once: a direct edit goes to disk, where the agent and the checks read it.
// The write is recorded as the server's own, so the watcher raises no refresh
// notice for it. EditAck tells the editor the last op that landed.
func (c *PrereviewController) Edit(state PrereviewState, ctx *livetemplate.Context) (PrereviewState, error) {
	var req editRequest
	if err := ctx.Bind(&req); err != nil {
		return state, fmt.Errorf("edit: %w", err)
	}
	if !state.ShowEdit() || req.Path != state.SelectedFile {
		return state, fmt.Errorf("edit %q: not the open live file", req.Path)
	}
	if len(req.Ops) == 0 {
		return state, nil
	}
	full, err := gitdiff.WritableWithin(c.RepoPath, req.Path)
	if err != nil {
		return state, fmt.Errorf("edit: %w", err)
	}
	ok := c.beginEdit(req.Path, full)
	// The reply to the edit itself says who has the turn. The fan-out that
	// beginEdit starts says so too, but a tab whose socket is reconnecting (a
	// phone waking up) misses a fan-out and still gets its own reply.
	c.applyTurn(&state)
	if !ok {
		return state, errAgentHasTurn
	}
	pre, post, clashes, err := c.applyEdit(full, req.Ops)
	if err != nil {
		return state, fmt.Errorf("edit %s: %w", req.Path, err)
	}
	c.noteTouched(req.Path, pre, post, time.Now())
	state.EditAck = req.Ops[len(req.Ops)-1].Seq
	state.EditEscArmed = false
	diff, err := c.loadDiffCached(state.Base, req.Path)
	if err != nil {
		slog.Warn("edit: reload diff", "file", req.Path, "err", err)
		c.reloadLiveDiff(&state)
		return state, nil
	}
	// Comments follow their lines by id, before the content pass below sees the
	// new text: that pass would call the reviewer's own change "edited".
	if placed := retrackComments(state.Comments, req.Path, pre, post); len(placed) > 0 {
		recaptureAnchors(state.Comments, placed, diff)
		if perr := c.persist(state.Comments); perr != nil {
			slog.Warn("edit: persist retracked comments", "err", perr)
		}
	}
	// The agent's cards (quiz, walkthrough, questions) follow their lines too.
	agentItemsMoved := c.retrackAgentAnchors(req.Path, pre, post, diff)
	if len(clashes) > 0 {
		if err := c.recordClashes(req.Path, post, clashes); err != nil {
			slog.Warn("edit: record clash", "file", req.Path, "err", err)
		}
		c.applySuggestions(&state)
	}
	// Checks run when the typing stops. Until then the findings of the last
	// run follow their lines; the wait starts before showDiff, which would
	// otherwise run them now.
	c.deferChecks(req.Path)
	state.Checks = carryFindings(state.Checks, pre, post)
	// Not reloadLiveDiff: an edit changes no version, so the version list stays.
	c.showDiff(&state, diff)
	c.relocateSelected(&state)
	c.dropOutdatedSuggestions(&state, req.Path)
	if agentItemsMoved {
		c.restampAgentItems(&state)
	}
	return state, nil
}

// dropOutdatedSuggestions takes out of view each open suggestion on file whose
// quoted text the reviewer's edit has just changed or removed. Such a
// suggestion proposes a change to text that is gone, and a new one comes for
// the new text once it settles. A decided or applied suggestion stays, and so
// does a clash card, whose two texts the reviewer still has to choose between.
func (c *PrereviewController) dropOutdatedSuggestions(state *PrereviewState, file string) {
	if len(state.Suggestions) == 0 || state.CurrentDiff == nil {
		return
	}
	relocateSuggestions(state.Suggestions, file, state.CurrentDiff)
	decided := map[string]bool{}
	for _, d := range state.Decisions {
		decided[d.SuggestionID] = true
	}
	already := map[string]HiddenSuggestion{}
	for _, h := range state.Hidden {
		already[h.SuggestionID] = h
	}
	next, changed := state.Hidden, false
	for _, sg := range state.Suggestions {
		if sg.File != file || sg.Origin == suggestionOriginClash || decided[sg.ID] || state.Applied[sg.ID] ||
			sg.AnchorStatus == anchorOK || sg.AnchorStatus == anchorMoved {
			continue
		}
		gone := NewHidden(sg)
		gone.Gone = true
		if already[sg.ID] == gone {
			continue
		}
		// One the reviewer had hidden goes too: its marker would bring back a
		// suggestion for text that is no longer there.
		next, changed = upsertHidden(slices.Clone(next), gone), true
	}
	if changed {
		c.commitHidden(state, next)
	}
}

// diskWriterLocked names who wrote the state fp of full that is now on disk
// and that the buffer did not write itself. It is the reviewer only when the
// watcher has taken that very state for the reviewer's save from their own
// editor (noteOutsideEdit, with its limits on size). The buffer reads the file
// when a tab next needs it, which can be after the agent's turn has ended: a
// guess from who has the turn at that moment could take the agent's text for
// the reviewer's, and record it as a rewrite of theirs. While the agent has
// the turn it is the agent. Otherwise nobody can say.
func (c *PrereviewController) diskWriterLocked(full, fp string) string {
	if c.reviewerSaves[full] == fp && fp != "" {
		return byReviewer
	}
	if c.agentHasTurn() {
		return byAgent
	}
	return byOther
}

// errAgentHasTurn refuses an edit that arrives while the editor is locked.
var errAgentHasTurn = errors.New("the agent is working; the editor is locked until it is done")

// ToggleEditing switches the open file between Reviewing and Editing mode.
func (c *PrereviewController) ToggleEditing(state PrereviewState, ctx *livetemplate.Context) (PrereviewState, error) {
	c.setEditing(&state, !state.Editing)
	return state, nil
}

// setEditing turns Editing mode on or off for the file on screen and keeps the
// reviewer's place. Every way into or out of the mode goes through it.
func (c *PrereviewController) setEditing(state *PrereviewState, on bool) {
	state.Editing, state.EditEscArmed = on, false
	state.EditClosed = nil // Reviewing mode shows every card open
	if !on {
		c.endHold()          // Done gives the turn back at once
		c.closeEditWindows() // and the rewrites of this sitting are recorded
		c.learnFromSitting() // while the reviewer still knows why they made them
	}
	c.applyTurn(state)
	c.syncEditing(state)
	c.keepPlace(state)
}

// OpenSuggestion opens a card that arrived closed in Editing mode: a
// suggestion, by its id, or a question set, by closedQuestionKey.
func (c *PrereviewController) OpenSuggestion(state PrereviewState, ctx *livetemplate.Context) (PrereviewState, error) {
	id := ctx.GetString("id")
	closed := maps.Clone(state.EditClosed)
	delete(closed, id)
	state.EditClosed = closed
	state.editOpened, state.editOpenedAt = id, time.Now()
	return state, nil
}

// tapThroughWindow is how long after Show a Hide of the same card is taken for
// a second tap on the same spot.
const tapThroughWindow = 700 * time.Millisecond

// tapThrough reports whether a Hide of suggestion id comes too soon after the
// Show that opened it to be meant (see editOpened).
func (s PrereviewState) tapThrough(id string) bool {
	return id != "" && id == s.editOpened && time.Since(s.editOpenedAt) < tapThroughWindow
}

// ToggleSuggestAsIWrite turns "Suggest as I write" on or off, for this user in
// every review. Off, a pause in the writing still tells the agent which lines
// changed, without asking it for suggestions (hold.go).
func (c *PrereviewController) ToggleSuggestAsIWrite(state PrereviewState, ctx *livetemplate.Context) (PrereviewState, error) {
	state.SuggestOff = !state.SuggestOff
	c.savePrefs(state)
	return state, nil
}

// AskUnlock opens the question the lock button asks: pause the agent and edit
// now? Only while the agent has the turn.
func (c *PrereviewController) AskUnlock(state PrereviewState, ctx *livetemplate.Context) (PrereviewState, error) {
	c.applyTurn(&state)
	state.UnlockAsk = state.AgentWorks
	return state, nil
}

// CancelUnlock closes that question and keeps the lock.
func (c *PrereviewController) CancelUnlock(state PrereviewState, ctx *livetemplate.Context) (PrereviewState, error) {
	state.UnlockAsk = false
	return state, nil
}

// UnlockAndPause is the reviewer's answer "yes": the queue is paused, so the
// agent gets no new work, the editor opens, and the file opens in Editing
// mode. Resume (the Batching notice) sends the queue again.
func (c *PrereviewController) UnlockAndPause(state PrereviewState, ctx *livetemplate.Context) (PrereviewState, error) {
	state.UnlockAsk = false
	if !c.forceUnlock() {
		c.applyTurn(&state) // it opened by itself in the meantime
		return state, nil
	}
	c.setAgentPaused(true)
	state.AgentPaused = true
	c.setEditing(&state, true)
	c.broadcast("LLMStatusChanged") // the lock is gone in every tab
	return state, nil
}

// applyTurn copies who has the turn onto state, for the pill, the Edit button
// and the editor's read-only state.
func (c *PrereviewController) applyTurn(state *PrereviewState) {
	state.HoldOn, state.AgentWorks, state.OutsideEditNote = c.turnView()
	if !state.AgentWorks {
		state.UnlockAsk = false // nothing left to unlock
	}
}

// editFileMoved reports whether the file open in the editor is no longer what
// its buffer last read or wrote.
func (c *PrereviewController) editFileMoved(state *PrereviewState) bool {
	full, err := gitdiff.WritableWithin(c.RepoPath, state.SelectedFile)
	if err != nil {
		return false
	}
	c.editMu.Lock()
	defer c.editMu.Unlock()
	return statusFingerprint(full) != c.bufferFP[full]
}

// keepPlace centers, in the view a mode switch just opened, the source line
// that was at the middle of the view it left.
func (c *PrereviewController) keepPlace(state *PrereviewState) {
	state.EditScrollID, state.ScrollToReadKey = "", ""
	line := state.ViewMid.Line
	if state.ViewMid.File != state.SelectedFile || line <= 0 {
		return
	}
	if state.ShowEdit() {
		if line <= len(state.EditIDs) {
			state.EditScrollID = state.EditIDs[line-1]
		}
		return
	}
	state.ScrollToReadKey = state.viewKeyOfLine(line)
}

// syncEditing brings the edit view's line ids in step with the file on screen.
// showDiff calls it, so every change of the live diff (a file switch, a
// refresh after another writer, the reviewer's own edit) lands here. Editing
// mode stays on across files; a file it can't open only shows its reason.
func (c *PrereviewController) syncEditing(state *PrereviewState) {
	path := ""
	if state.CurrentDiff != nil {
		path = state.CurrentDiff.Path
	}
	if path != state.editPath {
		// The editor counts its ops from zero for each file it opens.
		state.editPath, state.EditAck = path, 0
	}
	state.EditIDs, state.EditTexts, state.EditChanges, state.EditOffReason = nil, nil, nil, ""
	if !state.Editing || state.editOffByKind() != "" {
		return
	}
	full, err := gitdiff.WritableWithin(c.RepoPath, path)
	if err != nil {
		state.EditOffReason = "Editing is off for a file outside the review"
		return
	}
	c.editMu.Lock()
	buf, err := c.bufferLocked(full)
	if err != nil {
		c.editMu.Unlock()
		state.EditOffReason = "Editing is off for a file over 1 MB or one that is not text"
		return
	}
	state.EditIDs = make([]string, len(buf.Lines()))
	state.EditTexts = make([]string, len(buf.Lines()))
	for i, l := range buf.Lines() {
		state.EditIDs[i], state.EditTexts[i] = l.ID, l.Text
	}
	data := buf.Bytes()
	c.editMu.Unlock()
	// A diff of the whole file, with no git: not under the lock an edit takes.
	state.EditChanges = c.editChanges(state, data, len(state.EditIDs))
}

// applyEdit runs ops on the buffer for full and writes it. It returns the
// buffer's lines before and after, for the comments that follow them. editMu covers the
// write and its own-write record together, so the watcher never sees the new
// file without the record that explains it.
func (c *PrereviewController) applyEdit(full string, ops []EditOp) (pre, post []BufferLine, clashes []Clash, err error) {
	c.editMu.Lock()
	defer c.editMu.Unlock()
	buf, err := c.bufferLocked(full)
	if err != nil {
		return nil, nil, nil, err
	}
	pre = buf.Lines()
	if clashes, err = buf.Apply(ops); err != nil {
		return nil, nil, nil, err
	}
	if err := c.writeBufferLocked(full, buf); err != nil {
		return nil, nil, nil, err
	}
	return pre, buf.Lines(), clashes, nil
}

// writeBufferLocked writes buf to full and records the write as this server's
// own, for the watcher and for the next bufferLocked.
func (c *PrereviewController) writeBufferLocked(full string, buf *FileBuffer) error {
	// The fingerprint is the written file's own, not a stat of full afterwards:
	// another editor's save between the write and that stat would be recorded
	// as this server's, and the next keystroke would then replace it unseen.
	fp, err := buf.WriteFile(full)
	if err != nil {
		return err
	}
	if afterBufferWrite != nil {
		afterBufferWrite(full)
	}
	c.noteOwnWriteLocked(full, fp)
	c.setBufferFP(full, fp)
	return nil
}

// afterBufferWrite, when a test sets it, runs between the write of a buffer and
// the record of that write: the moment another program's save can land.
var afterBufferWrite func(path string)

// ownWritesKept is how many of a file's latest own writes are remembered.
const ownWritesKept = 8

// noteOwnWriteLocked records fp as a state of full that this server wrote.
// The last few are kept, not the last one alone: the watcher takes a file's
// fingerprint first and asks whose it is afterwards, and a second edit in
// between would otherwise make the first look like another program's write.
func (c *PrereviewController) noteOwnWriteLocked(full, fp string) {
	if c.ownWrites == nil {
		c.ownWrites = map[string][]string{}
	}
	own := append(c.ownWrites[full], fp)
	if len(own) > ownWritesKept {
		own = own[len(own)-ownWritesKept:]
	}
	c.ownWrites[full] = own
}

// isOwnWriteLocked reports whether fp is a state of full this server wrote.
func (c *PrereviewController) isOwnWriteLocked(full, fp string) bool {
	return slices.Contains(c.ownWrites[full], fp)
}

func (c *PrereviewController) setBufferFP(full, fp string) {
	if c.bufferFP == nil {
		c.bufferFP = map[string]string{}
	}
	c.bufferFP[full] = fp
}

// recordClashes writes one card per run of adjacent clash lines to the
// suggestions file: the reviewer's text as the original, the disk's text as the
// proposal. post is the buffer after the edit.
func (c *PrereviewController) recordClashes(file string, post []BufferLine, clashes []Clash) error {
	theirs := map[string]Clash{}
	for _, cl := range clashes {
		theirs[cl.ID] = cl
	}
	var cards []Suggestion
	for i := 0; i < len(post); i++ {
		if _, ok := theirs[post[i].ID]; !ok {
			continue
		}
		from := i
		var mine, disk []string
		for ; i < len(post); i++ {
			cl, ok := theirs[post[i].ID]
			if !ok {
				break
			}
			mine = append(mine, post[i].Text)
			if !cl.Removed {
				disk = append(disk, cl.Theirs)
			}
		}
		cards = append(cards, Suggestion{
			ID: NewSuggestionID(), File: file, FromLine: from + 1, ToLine: i, Side: "new",
			OriginalText: strings.Join(mine, "\n"), ProposedText: strings.Join(disk, "\n"),
			Note: "This changed on disk while you typed. Your text is in the file.", Origin: suggestionOriginClash,
		})
	}
	if c.mayEmitEvents() {
		ranges := make([][2]int, len(cards))
		for i, card := range cards {
			ranges[i] = [2]int{card.FromLine, card.ToLine}
		}
		if err := c.Emitter.EmitClash(file, ranges, time.Now()); err != nil {
			slog.Warn("emit files_changed", "cause", FilesChangedClash, "err", err)
		}
	}
	records := make([]any, len(cards))
	for i, card := range cards {
		records[i] = card
	}
	return AppendJSONL(c.suggestionsPath(), records...)
}

// mayEmitEvents reports whether an event may go to the agent's stream: there
// is one, and the session has not ended.
func (c *PrereviewController) mayEmitEvents() bool {
	return c.Emitter != nil && !c.emitDisabled.Load()
}

// suggestionOriginClash marks a card written by recordClashes.
const suggestionOriginClash = "clash"

// UseDiskText takes the disk's text of a clash card: it replaces the reviewer's
// lines with it and writes the file at once. It acts only while those lines
// still hold the text the card shows; the card's button is off otherwise.
func (c *PrereviewController) UseDiskText(state PrereviewState, ctx *livetemplate.Context) (PrereviewState, error) {
	sg := state.findSuggestion(ctx.GetString("id"))
	if sg == nil || sg.Origin != suggestionOriginClash || sg.AnchorOutdated() || sg.File != state.SelectedFile || !state.ShowEdit() {
		return state, nil
	}
	full, err := gitdiff.WritableWithin(c.RepoPath, sg.File)
	if err != nil {
		return state, fmt.Errorf("use disk text: %w", err)
	}
	if err := c.swapLines([]lineSwap{{file: sg.File, full: full, from: sg.FromLine, to: sg.ToLine, want: sg.OriginalText, text: sg.ProposedText}}); err != nil {
		return state, fmt.Errorf("use disk text: %w", err)
	}
	c.closeClash(&state, *sg)
	c.reloadLiveDiff(&state)
	return state, nil
}

// DismissClash closes a clash card and keeps the reviewer's text.
func (c *PrereviewController) DismissClash(state PrereviewState, ctx *livetemplate.Context) (PrereviewState, error) {
	if sg := state.findSuggestion(ctx.GetString("id")); sg != nil && sg.Origin == suggestionOriginClash {
		c.closeClash(&state, *sg)
	}
	return state, nil
}

// closeClash takes a clash card off the page. It is hidden, not decided: a
// verdict would reach the agent as a decision on a suggestion it never made.
func (c *PrereviewController) closeClash(state *PrereviewState, sg Suggestion) {
	c.commitHidden(state, upsertHidden(slices.Clone(state.Hidden), NewHidden(sg)))
}

// bufferLocked returns the buffer for full, in step with the file on disk. A
// buffer that exists takes another writer's change through Sync, which keeps
// line ids. A buffer made anew gets a fresh id prefix (bufferGen), so an op
// against an older buffer's ids can never land on it.
func (c *PrereviewController) bufferLocked(full string) (*FileBuffer, error) {
	buf := c.buffers[full]
	// The file is as the buffer last read or wrote it: one stat, no read.
	fp := statusFingerprint(full)
	if buf != nil && fp != "" && fp == c.bufferFP[full] {
		return buf, nil
	}
	data, err := os.ReadFile(full)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if buf != nil {
		if data, fp, err = readSettled(full, data, fp); err != nil {
			return nil, err
		}
	}
	switch {
	case buf != nil && buf.Hash() == hashBytes(data):
	case buf != nil && buf.SyncBy(full, data, c.diskWriterLocked(full, fp)) == nil:
		// Another writer changed the file: its lines are in, and every line that
		// is still there kept its id.
	default:
		c.bufferGen++
		if buf, err = NewFileBuffer(data, "b"+strconv.Itoa(c.bufferGen)+"-"); err != nil {
			return nil, err
		}
		if c.buffers == nil {
			c.buffers = map[string]*FileBuffer{}
		}
		c.buffers[full] = buf
	}
	c.setBufferFP(full, fp)
	return buf, nil
}

// outsideWriteSettle is how long a file must stay as it was read before the
// buffer takes it; settleTries bounds the wait, on a file that keeps changing
// and on one that reads empty.
const (
	outsideWriteSettle = 20 * time.Millisecond
	settleTries        = 15
)

// readSettled returns the content of full once another writer has finished
// with it. Most programs save a file by emptying it and then writing it, so a
// read between the two steps gives an empty or a half-written file. The buffer
// would take that as every line deleted, and give every line a new id when the
// rest arrives: the reviewer's next keystroke then names a line that is gone.
//
// A file that changes between two looks is read again. An empty file gets the
// whole wait even when it does not change: on a busy machine the writer can
// take longer than one look to follow its truncate with the text, and a file
// that was emptied on purpose only shows that a moment later.
// data and fp are a read already made and the fingerprint from before it.
func readSettled(full string, data []byte, fp string) ([]byte, string, error) {
	for try := 0; try < settleTries; try++ {
		time.Sleep(outsideWriteSettle)
		now := statusFingerprint(full)
		if now == fp {
			if len(data) > 0 {
				break
			}
			continue
		}
		fp = now
		var err error
		if data, err = os.ReadFile(full); err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, "", err
		}
	}
	return data, fp, nil
}

// onlyOwnWrites reports whether every reviewed file whose fingerprint moved
// between prev and cur moved to a state this server wrote itself.
func (c *PrereviewController) onlyOwnWrites(prev, cur map[string]string) bool {
	c.editMu.Lock()
	defer c.editMu.Unlock()
	for path := range prev {
		if _, ok := cur[path]; !ok {
			return false // a file left the scope: not an edit of ours
		}
	}
	for path, fp := range cur {
		if prev[path] != fp && !c.isOwnWriteLocked(path, fp) {
			return false
		}
	}
	return true
}
