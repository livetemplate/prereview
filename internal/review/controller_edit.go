package review

import (
	"errors"
	"fmt"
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
	if c.ExternalMode || state.ViewingVersion || req.Path == "" || req.Path != state.SelectedFile {
		return state, fmt.Errorf("edit %q: not the open live file", req.Path)
	}
	if len(req.Ops) == 0 {
		return state, nil
	}
	full, err := gitdiff.WritableWithin(c.RepoPath, req.Path)
	if err != nil {
		return state, fmt.Errorf("edit: %w", err)
	}
	if err := c.applyEdit(full, req.Ops); err != nil {
		return state, fmt.Errorf("edit %s: %w", req.Path, err)
	}
	state.EditAck = req.Ops[len(req.Ops)-1].Seq
	c.reloadLiveDiff(&state)
	return state, nil
}

// applyEdit runs ops on the buffer for full and writes it. editMu covers the
// write and its own-write record together, so the watcher never sees the new
// file without the record that explains it.
func (c *PrereviewController) applyEdit(full string, ops []EditOp) error {
	c.editMu.Lock()
	defer c.editMu.Unlock()
	buf, err := c.bufferLocked(full)
	if err != nil {
		return err
	}
	if err := buf.Apply(ops); err != nil {
		return err
	}
	if err := buf.WriteFile(full); err != nil {
		return err
	}
	if c.ownWrites == nil {
		c.ownWrites = map[string]string{}
	}
	c.ownWrites[full] = statusFingerprint(full)
	return nil
}

// bufferLocked returns the buffer for full, reading the file when there is none
// or when the disk no longer holds what the buffer last wrote. A reload gives
// every line a new id (bufferGen), so ops against the old ids fail and nothing the other
// writer did is overwritten. (M1b replaces the reload with a sync that keeps ids.)
func (c *PrereviewController) bufferLocked(full string) (*FileBuffer, error) {
	data, err := os.ReadFile(full)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if buf := c.buffers[full]; buf != nil && buf.Hash() == hashBytes(data) {
		return buf, nil
	}
	c.bufferGen++
	buf, err := NewFileBuffer(data, "b"+strconv.Itoa(c.bufferGen)+"-")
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
// between prev and cur moved to a state this server wrote itself (D13).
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
