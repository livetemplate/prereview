package review

import (
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"time"

	"github.com/livetemplate/handcar/gitdiff"
)

// Accept writes the file (#304 M2). When the lines a suggestion names still
// hold its original text exactly, prereview makes the replacement itself, at
// once, and records the suggestion as applied: there is nothing left for the
// agent to do. In every other case Accept records the decision and the agent
// applies it, as before.

// lineSwap is one replacement of whole lines in a file of the review.
type lineSwap struct {
	file     string // path in the review
	full     string // the same file on disk
	from, to int    // 1-based, inclusive
	want     string // the text the lines must hold now
	text     string // the text that replaces them; "" removes the lines
	// newFrom/newTo are where the replacement sits once every swap of the call
	// is in; set by swapLines. newTo < newFrom for a removal.
	newFrom, newTo int
}

var errLinesMoved = errors.New("the lines no longer hold that text")

// swapLines makes every swap, or none: all are checked against the buffers
// first, so half of a rename is never written. Swaps in one file must not
// overlap. It fills in each swap's new position.
func (c *PrereviewController) swapLines(swaps []lineSwap) error {
	c.editMu.Lock()
	defer c.editMu.Unlock()
	byFile := map[string][]*lineSwap{}
	bufs := map[string]*FileBuffer{}
	for i := range swaps {
		sw := &swaps[i]
		buf := bufs[sw.full]
		if buf == nil {
			var err error
			if buf, err = c.bufferLocked(sw.full); err != nil {
				return err
			}
			bufs[sw.full] = buf
		}
		lines := buf.Lines()
		if sw.from < 1 || sw.to < sw.from || sw.to > len(lines) {
			return fmt.Errorf("%s lines %d-%d: %w", sw.file, sw.from, sw.to, errLinesMoved)
		}
		have := make([]string, 0, sw.to-sw.from+1)
		for _, l := range lines[sw.from-1 : sw.to] {
			have = append(have, l.Text)
		}
		if strings.Join(have, "\n") != sw.want {
			return fmt.Errorf("%s lines %d-%d: %w", sw.file, sw.from, sw.to, errLinesMoved)
		}
		byFile[sw.full] = append(byFile[sw.full], sw)
	}
	for full, list := range byFile {
		sort.Slice(list, func(i, j int) bool { return list[i].from < list[j].from })
		for i := 1; i < len(list); i++ {
			if list[i].from <= list[i-1].to {
				return fmt.Errorf("%s: two replacements overlap at line %d", list[i].file, list[i].from)
			}
		}
		buf := bufs[full]
		before := buf.Lines()
		var ops []EditOp
		shift := 0
		for _, sw := range list {
			var next []string
			if sw.text != "" {
				next = strings.Split(sw.text, "\n")
			}
			old := before[sw.from-1 : sw.to]
			for k := 0; k < len(old) && k < len(next); k++ {
				ops = append(ops, EditOp{Set: old[k].ID, Text: next[k]})
			}
			if len(next) > len(old) {
				added := make([]NewLine, 0, len(next)-len(old))
				for _, t := range next[len(old):] {
					added = append(added, NewLine{ID: buf.newID(), Text: t})
				}
				ops = append(ops, EditOp{Insert: added, After: old[len(old)-1].ID})
			}
			if len(old) > len(next) {
				var gone []string
				for _, l := range old[len(next):] {
					gone = append(gone, l.ID)
				}
				ops = append(ops, EditOp{Remove: gone})
			}
			sw.newFrom = sw.from + shift
			sw.newTo = sw.newFrom + len(next) - 1
			shift += len(next) - len(old)
		}
		if len(ops) == 0 {
			continue
		}
		if _, err := buf.ApplyBy(ops, byAccept); err != nil {
			return err
		}
		if err := c.writeBufferLocked(full, buf); err != nil {
			return err
		}
	}
	return nil
}

// directWritable reports whether prereview may write this suggestion itself,
// given that its lines hold the original text (swapLines checks that).
func (sg Suggestion) directWritable() bool {
	return sg.Side != "old" && sg.OriginalText != "" && sg.Origin != suggestionOriginClash &&
		!sg.AnchorOutdated() && sg.AnchorStatus != anchorEdited
}

// recordDirect appends the mark of a direct write to the applied or reverted
// file at path, and reloads the applied set.
func (c *PrereviewController) recordDirect(state *PrereviewState, path string, sgs []Suggestion) {
	marks := make([]any, len(sgs))
	for i, sg := range sgs {
		marks[i] = map[string]string{"id": sg.ID, "by": appliedByTool}
	}
	if err := AppendJSONL(path, marks...); err != nil {
		slog.Warn("record a direct write", "path", path, "err", err)
	}
	state.Applied = loadAppliedSet(c.CSVPath)
}

// appliedByTool marks a line of applied.jsonl that handcar wrote itself. Older
// lines say "prereview"; nothing reads the value back.
const appliedByTool = "handcar"

// acceptDirect writes every suggestion of sgs into its file and records them
// as accepted and applied. It reports false, with nothing written and nothing
// recorded, when any of them cannot be written exactly; the caller then takes
// the path where the agent applies the edit. A group is all or none.
func (c *PrereviewController) acceptDirect(state *PrereviewState, sgs []Suggestion) bool {
	if len(sgs) == 0 || c.ExternalMode || c.agentHasTurn() {
		return false // while the agent has the turn, the file is the agent's to write
	}
	swaps := make([]lineSwap, 0, len(sgs))
	for _, sg := range sgs {
		if !sg.directWritable() {
			return false
		}
		full, err := gitdiff.WritableWithin(c.RepoPath, sg.File)
		if err != nil {
			return false
		}
		swaps = append(swaps, lineSwap{file: sg.File, full: full, from: sg.FromLine, to: sg.ToLine, want: sg.OriginalText, text: sg.ProposedText})
	}
	if err := c.swapLines(swaps); err != nil {
		if !errors.Is(err, errLinesMoved) {
			slog.Warn("accept: direct write", "err", err)
		}
		return false
	}
	// Applied first, then the decision: the snapshot that the decision schedules
	// must already see these as applied, or the agent would apply them again.
	c.recordDirect(state, AppliedPath(c.CSVPath), sgs)
	next := append([]SuggestionDecision(nil), state.Decisions...)
	for _, sg := range sgs {
		next = acceptWithSiblings(next, sg, state.Suggestions)
	}
	c.commitDecisions(state, next)
	c.afterDirectWrite(state, swaps, FilesChangedAccept)
	return true
}

// revertDirect restores the original text of an applied suggestion when the
// file still holds its proposed text in exactly one place, and records the
// revert. It reports false when it cannot; the agent then restores the text.
func (c *PrereviewController) revertDirect(state *PrereviewState, sg Suggestion) bool {
	if c.ExternalMode || c.agentHasTurn() || sg.Side == "old" || sg.ProposedText == "" || !state.Applied[sg.ID] {
		return false
	}
	full, err := gitdiff.WritableWithin(c.RepoPath, sg.File)
	if err != nil {
		return false
	}
	from := c.findBlock(full, sg.ProposedText)
	if from == 0 {
		return false
	}
	swaps := []lineSwap{{file: sg.File, full: full, from: from, to: from + strings.Count(sg.ProposedText, "\n"), want: sg.ProposedText, text: sg.OriginalText}}
	if err := c.swapLines(swaps); err != nil {
		return false
	}
	c.recordDirect(state, RevertedPath(c.CSVPath), []Suggestion{sg})
	c.afterDirectWrite(state, swaps, FilesChangedRevert)
	return true
}

// findBlock returns the 1-based line where text's lines sit in the file at
// full, when they sit there exactly once; else 0.
func (c *PrereviewController) findBlock(full, text string) int {
	c.editMu.Lock()
	defer c.editMu.Unlock()
	buf, err := c.bufferLocked(full)
	if err != nil {
		return 0
	}
	want := strings.Split(text, "\n")
	lines := buf.Lines()
	found := 0
	for i := 0; i+len(want) <= len(lines); i++ {
		match := true
		for k := range want {
			if lines[i+k].Text != want[k] {
				match = false
				break
			}
		}
		if match {
			if found != 0 {
				return 0 // twice: which one was the suggestion's is a guess
			}
			found = i + 1
		}
	}
	return found
}

// afterDirectWrite tells the agent which lines prereview wrote, and shows the
// new text in this tab.
func (c *PrereviewController) afterDirectWrite(state *PrereviewState, swaps []lineSwap, cause string) {
	if c.mayEmitEvents() {
		ranges := map[string][][2]int{}
		var files []string
		for _, sw := range swaps {
			if _, ok := ranges[sw.file]; !ok {
				files = append(files, sw.file)
			}
			to := sw.newTo
			if to < sw.newFrom {
				to = sw.newFrom // lines were removed: name the line now at that place
			}
			ranges[sw.file] = append(ranges[sw.file], [2]int{sw.newFrom, to})
		}
		if err := c.Emitter.EmitDirectWrite(files, ranges, cause, time.Now()); err != nil {
			slog.Warn("emit files_changed", "cause", cause, "err", err)
		}
	}
	for _, sw := range swaps {
		if sw.file == state.SelectedFile && !state.ViewingVersion {
			state.EditWrites++
			c.reloadLiveDiff(state)
			break
		}
	}
}
