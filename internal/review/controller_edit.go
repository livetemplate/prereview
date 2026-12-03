package review

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strconv"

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
	pre, post, err := c.applyEdit(full, req.Ops)
	if err != nil {
		return state, fmt.Errorf("edit %s: %w", req.Path, err)
	}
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
	// Not reloadLiveDiff: an edit changes no version, so the version list stays.
	c.showDiff(&state, diff)
	c.relocateSelected(&state)
	return state, nil
}

// ToggleEditing switches the open file between Reviewing and Editing mode.
func (c *PrereviewController) ToggleEditing(state PrereviewState, ctx *livetemplate.Context) (PrereviewState, error) {
	c.setEditing(&state, !state.Editing)
	return state, nil
}

// setEditing turns Editing mode on or off for the file on screen and keeps the
// reviewer's place. Every way into or out of the mode goes through it.
func (c *PrereviewController) setEditing(state *PrereviewState, on bool) {
	state.Editing, state.EditEscArmed = on, false
	c.syncEditing(state)
	c.keepPlace(state)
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
	state.EditIDs, state.EditOffReason = nil, ""
	if !state.Editing || state.editOffByKind() != "" {
		return
	}
	full, err := gitdiff.WritableWithin(c.RepoPath, path)
	if err != nil {
		state.EditOffReason = "Editing is off for a file outside the review"
		return
	}
	c.editMu.Lock()
	defer c.editMu.Unlock()
	buf, err := c.bufferLocked(full)
	if err != nil {
		state.EditOffReason = "Editing is off for a file over 1 MB or one that is not text"
		return
	}
	state.EditIDs = make([]string, len(buf.Lines()))
	for i, l := range buf.Lines() {
		state.EditIDs[i] = l.ID
	}
}

// applyEdit runs ops on the buffer for full and writes it. It returns the
// buffer's lines before and after, for the comments that follow them. editMu covers the
// write and its own-write record together, so the watcher never sees the new
// file without the record that explains it.
func (c *PrereviewController) applyEdit(full string, ops []EditOp) (pre, post []BufferLine, err error) {
	c.editMu.Lock()
	defer c.editMu.Unlock()
	buf, err := c.bufferLocked(full)
	if err != nil {
		return nil, nil, err
	}
	pre = buf.Lines()
	if err := buf.Apply(ops); err != nil {
		return nil, nil, err
	}
	if err := buf.WriteFile(full); err != nil {
		return nil, nil, err
	}
	if c.ownWrites == nil {
		c.ownWrites = map[string]string{}
	}
	c.ownWrites[full] = statusFingerprint(full)
	return pre, buf.Lines(), nil
}

// bufferLocked returns the buffer for full, reading the file when there is none
// or when the disk no longer holds what the buffer last wrote. A reload gives
// every line a new id (bufferGen), so ops against the old ids fail and nothing
// the other writer did is overwritten.
func (c *PrereviewController) bufferLocked(full string) (*FileBuffer, error) {
	buf := c.buffers[full]
	// The file is as this server last wrote it: one stat, no read.
	if fp := c.ownWrites[full]; buf != nil && fp != "" && fp == statusFingerprint(full) {
		return buf, nil
	}
	data, err := os.ReadFile(full)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if buf != nil && buf.Hash() == hashBytes(data) {
		return buf, nil
	}
	c.bufferGen++
	buf, err = NewFileBuffer(data, "b"+strconv.Itoa(c.bufferGen)+"-")
	if err != nil {
		return nil, err
	}
	if c.buffers == nil {
		c.buffers = map[string]*FileBuffer{}
	}
	c.buffers[full] = buf
	return buf, nil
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
		if prev[path] != fp && c.ownWrites[path] != fp {
			return false
		}
	}
	return true
}
