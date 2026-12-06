package review

import (
	"fmt"
	"log/slog"
	"path/filepath"
	"strings"
	"time"

	"github.com/livetemplate/prereview/internal/library"
)

// Records of the reviewer's rewrites (#304 M4).
//
// When the reviewer changes text that was already in the file, the learner
// wants the text they started with and the text they ended with, not the
// keystrokes between. So the buffer keeps the lines as they were when the
// reviewer first wrote in it (an edit window), and when the window closes the
// server compares them with the lines now. Each block of lines that differs
// and that only the reviewer wrote becomes one record. Text typed new is not a
// rewrite and gives none.

// openWindow starts an edit window before a change by the reviewer, when none
// is open: it keeps the lines as they are now. A write by anyone else opens no
// window; it is noted in one that is open.
func (b *FileBuffer) openWindow(by string) {
	if b.win == nil && by == byReviewer {
		b.win, b.gone = b.lines, map[string]string{}
	}
}

// noteGone records who removed lines while a window is open.
func (b *FileBuffer) noteGone(ids []string, by string) {
	if b.win == nil {
		return
	}
	for _, id := range ids {
		b.gone[id] = by
	}
}

// editBlock is one run of lines that differs between the start of an edit
// window and now.
type editBlock struct {
	line          int // first line of the block now (1-based)
	before, after []BufferLine
	removedBy     []string // who removed each before line that is gone
}

// closeWindow ends the edit window and returns the blocks that changed in it,
// in file order. It returns nil when no window was open.
func (b *FileBuffer) closeWindow() []editBlock {
	win, gone := b.win, b.gone
	b.win, b.gone = nil, nil
	if win == nil {
		return nil
	}
	now := make(map[string]int, len(b.lines))
	for i, l := range b.lines {
		now[l.ID] = i
	}
	was := make(map[string]bool, len(win))
	for _, l := range win {
		was[l.ID] = true
	}
	var blocks []editBlock
	var cur *editBlock
	flush := func() {
		if cur != nil {
			blocks = append(blocks, *cur)
			cur = nil
		}
	}
	open := func(line int) *editBlock {
		if cur == nil {
			cur = &editBlock{line: line}
		}
		return cur
	}
	i, j := 0, 0
	for i < len(win) || j < len(b.lines) {
		if j < len(b.lines) && !was[b.lines[j].ID] { // a line that is new
			blk := open(j + 1)
			blk.after = append(blk.after, b.lines[j])
			j++
			continue
		}
		if i == len(win) {
			return nil // a line of the start sits after all the others: see below
		}
		at, alive := now[win[i].ID]
		switch {
		case !alive: // a line of the start that is gone
			blk := open(j + 1)
			blk.before = append(blk.before, win[i])
			blk.removedBy = append(blk.removedBy, gone[win[i].ID])
			i++
		case at == j: // the same line, at the same place
			if win[i].Text == b.lines[j].Text {
				flush()
			} else {
				blk := open(j + 1)
				blk.before, blk.after = append(blk.before, win[i]), append(blk.after, b.lines[j])
			}
			i, j = i+1, j+1
		default:
			// The line moved past another. Lines keep their order under every op
			// the editor sends, so this is a writer the window cannot follow:
			// no record is better than a wrong one.
			return nil
		}
	}
	flush()
	return blocks
}

// record turns a block into the record of a rewrite, or reports false when the
// block is not one: it holds new text only, a writer other than the reviewer
// had a hand in it, it changes white space alone, or it is too long to carry
// one lesson.
func (blk editBlock) record(file string) (library.EditRecord, bool) {
	if len(blk.before) == 0 || len(blk.before) > library.EditRecordMaxLines || len(blk.after) > library.EditRecordMaxLines {
		return library.EditRecord{}, false
	}
	for _, l := range blk.after {
		if l.By != byReviewer {
			return library.EditRecord{}, false
		}
	}
	for _, by := range blk.removedBy {
		if by != byReviewer {
			return library.EditRecord{}, false
		}
	}
	text := func(lines []BufferLine) string {
		parts := make([]string, len(lines))
		for i, l := range lines {
			parts[i] = l.Text
		}
		return strings.Join(parts, "\n")
	}
	before, after := text(blk.before), text(blk.after)
	if strings.TrimSpace(before) == "" || strings.Join(strings.Fields(before), " ") == strings.Join(strings.Fields(after), " ") {
		return library.EditRecord{}, false
	}
	rec := library.EditRecord{File: file, Line: blk.line, Before: cutText(before), After: cutText(after), BeforeBy: byOther}
	for _, l := range blk.before {
		if l.By == byAgent {
			rec.BeforeBy = byAgent
		}
	}
	return rec, true
}

// cutText cuts s at the record's text limit, on a rune.
func cutText(s string) string {
	if r := []rune(s); len(r) > library.EditRecordTextLimit {
		return string(r[:library.EditRecordTextLimit])
	}
	return s
}

// closeEditWindows ends the edit window of every open buffer and writes the
// records of the reviewer's rewrites to the store. It runs when the edits
// settle (the reviewer-edit version), when the reviewer leaves Editing mode,
// and at End session. With "Learn from my edits" off the windows still close,
// and nothing is written.
// recordClock is the time an edit record is stamped with; a test sets it.
var recordClock = time.Now

func (c *PrereviewController) closeEditWindows() {
	c.editMu.Lock()
	var records []library.EditRecord
	for full, buf := range c.buffers {
		rel, err := filepath.Rel(c.RepoPath, full)
		if err != nil {
			continue
		}
		for _, blk := range buf.closeWindow() {
			if rec, ok := blk.record(filepath.ToSlash(rel)); ok {
				records = append(records, rec)
			}
		}
	}
	c.editMu.Unlock()
	if len(records) == 0 || c.CSVPath == "" || loadUIPrefs(c.UIPrefsPath).LearnEditsOff {
		return
	}
	now := recordClock().UTC()
	stamp := fmt.Sprintf("e-%x", now.UnixMilli())
	for i := range records {
		records[i].ID, records[i].At = fmt.Sprintf("%s-%d", stamp, c.editRecordSeq.Add(1)), now.Format(time.RFC3339)
	}
	if err := library.AppendEditRecords(filepath.Dir(c.CSVPath), records); err != nil {
		slog.Warn("write reviewer edit records", "err", err)
		return
	}
	c.editsSinceLearn.Add(int32(len(records)))
}
