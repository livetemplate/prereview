package review

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/livetemplate/prereview/gitdiff"
	"github.com/livetemplate/prereview/internal/library"
)

// MaxEditBytes is the largest file Editing mode opens (#304).
const MaxEditBytes = 1 << 20

// Errors a FileBuffer reports. ErrUnknownLineID means the client holds a line
// the server does not: its copy is stale and it must take the server's rows.
var (
	ErrUnknownLineID  = errors.New("edit names a line the buffer does not hold")
	ErrDuplicateLine  = errors.New("edit inserts a line id the buffer already holds")
	ErrNotEditable    = errors.New("file is not editable text")
	ErrMalformedEdit  = errors.New("edit op is malformed")
	errEmptyOperation = fmt.Errorf("%w: no set, insert or remove", ErrMalformedEdit)
)

// BufferLine is one line of an open file. The id is stable for the life of the
// buffer: an edit elsewhere never changes it, which is what lets the editor key
// rows by id instead of by line number (#304).
type BufferLine struct {
	ID   string
	Text string
	// By is who last wrote the line's text while the buffer was open: one of
	// the by* values, or "" for a line as the buffer first read it (#304 M4).
	By string
}

// Who writes a line of an open file.
const (
	byReviewer = "reviewer" // typed in the editor, or saved from the reviewer's own editor
	byAgent    = "agent"    // written to disk while the agent had the turn
	byAccept   = "accept"   // prereview wrote an accepted or reverted suggestion
	byOther    = "other"    // written to disk by a writer nobody can name
)

// NewLine is a line the client created, with the id it chose.
type NewLine struct {
	ID   string `json:"id"`
	Text string `json:"text"`
}

// EditOp is one edit from the editor. Exactly one of Set, Insert or Remove is
// used. Seq counts ops per tab; the server echoes the last one it applied.
type EditOp struct {
	Seq  int    `json:"seq"`
	Set  string `json:"set,omitempty"`
	Text string `json:"text,omitempty"`
	// Was is the text the editor last saw the server hold for the line it
	// sets. When the buffer holds something else, another writer changed the
	// line in between: the reviewer's text wins, and Apply reports a Clash.
	Was    *string   `json:"was,omitempty"`
	Insert []NewLine `json:"insert,omitempty"`
	After  string    `json:"after,omitempty"`
	Remove []string  `json:"remove,omitempty"`
}

// Clash is a line that another writer changed (or removed) on disk while the
// reviewer changed it too. The reviewer's text is in the buffer; Theirs is what
// the disk held, so it can be offered back.
type Clash struct {
	ID      string
	Theirs  string
	Removed bool // the disk had dropped the line; Theirs is then empty
}

// FileBuffer is the server's copy of a file open in Editing mode: its lines,
// their ids, and the hash of the bytes it last read or wrote. It is not safe
// for concurrent use; the controller guards it.
type FileBuffer struct {
	lines []BufferLine
	// eol is the file's line ending and finalEOL whether the last line has one;
	// both are kept so an edit never rewrites bytes the reviewer did not touch.
	eol      string
	finalEOL bool
	prefix   string
	nextID   int
	hash     string
	// tombs maps the id of a line the last Sync dropped to the id of the line
	// that then sat above it ("" for the top). A set op for such a line puts it
	// back there: text the reviewer was typing is never dropped with the line.
	tombs map[string]string
	// win is the lines as they were when the open edit window began, and gone
	// who removed each line that has left since (editrecord.go). Both are nil
	// while no window is open.
	win  []BufferLine
	gone map[string]string
}

// editableText reports whether the editor can hold data: text of at most
// MaxEditBytes. It is the one statement of that rule.
func editableText(data []byte) bool {
	return len(data) <= MaxEditBytes && bytes.IndexByte(data, 0) < 0 && utf8.Valid(data)
}

// NewFileBuffer splits data into lines and gives each the id "<prefix><n>". The
// caller picks a prefix it never used for this file before, so an id from an
// older buffer can never name a line of this one. It refuses content the editor
// cannot hold as text.
func NewFileBuffer(data []byte, prefix string) (*FileBuffer, error) {
	if !editableText(data) {
		return nil, ErrNotEditable
	}
	b := &FileBuffer{eol: "\n", hash: hashBytes(data), prefix: prefix}
	text := string(data)
	// CRLF only when every line uses it; a mixed file keeps its \r as line text.
	if n := strings.Count(text, "\n"); n > 0 && strings.Count(text, "\r\n") == n {
		b.eol = "\r\n"
	}
	if text == "" {
		b.lines = []BufferLine{{ID: b.newID()}}
		return b, nil
	}
	b.finalEOL = strings.HasSuffix(text, b.eol)
	parts := strings.Split(strings.TrimSuffix(text, b.eol), b.eol)
	b.lines = make([]BufferLine, len(parts))
	for i, p := range parts {
		b.lines[i] = BufferLine{ID: b.newID(), Text: p}
	}
	return b, nil
}

func (b *FileBuffer) newID() string {
	b.nextID++
	return b.prefix + strconv.Itoa(b.nextID)
}

// Lines returns the buffer's lines in order. The slice is the buffer's own;
// Apply replaces it and never changes it in place.
func (b *FileBuffer) Lines() []BufferLine { return b.lines }

// Hash is the sha256 of the bytes the buffer last read from or wrote to disk.
func (b *FileBuffer) Hash() string { return b.hash }

// Bytes renders the buffer as file content.
func (b *FileBuffer) Bytes() []byte {
	var out bytes.Buffer
	for i, l := range b.lines {
		if i > 0 {
			out.WriteString(b.eol)
		}
		out.WriteString(l.Text)
	}
	if b.finalEOL {
		out.WriteString(b.eol)
	}
	return out.Bytes()
}

// Apply runs ops in order. It is all-or-nothing: on an error the buffer is as
// it was, so a batch the server cannot place never half-lands in the file. It
// builds a new slice and never changes one that Lines returned earlier.
func (b *FileBuffer) Apply(ops []EditOp) ([]Clash, error) { return b.ApplyBy(ops, byReviewer) }

// ApplyBy is Apply for a writer other than the reviewer: each line the ops
// write is marked as by's.
func (b *FileBuffer) ApplyBy(ops []EditOp, by string) ([]Clash, error) {
	var clashes []Clash
	lines := append([]BufferLine(nil), b.lines...)
	var removed []string
	// at maps a line id to its index. A set keeps it valid; an insert or a
	// remove moves lines, so it is rebuilt after each of those.
	at := make(map[string]int, len(lines))
	reindex := func() {
		clear(at)
		for i, l := range lines {
			at[l.ID] = i
		}
	}
	reindex()
	for _, op := range ops {
		switch {
		case op.Set != "":
			if strings.ContainsAny(op.Text, "\n\r") {
				return nil, fmt.Errorf("%w: a line break inside line %q", ErrMalformedEdit, op.Set)
			}
			i, ok := at[op.Set]
			if !ok {
				above, dropped := b.tombs[op.Set]
				if !dropped {
					return nil, fmt.Errorf("%w: set %q", ErrUnknownLineID, op.Set)
				}
				pos := 0
				if j, ok := at[above]; ok {
					pos = j + 1
				}
				lines = append(lines[:pos], append([]BufferLine{{ID: op.Set, Text: op.Text, By: by}}, lines[pos:]...)...)
				reindex()
				clashes = append(clashes, Clash{ID: op.Set, Removed: true})
				continue
			}
			if op.Was != nil && lines[i].Text != *op.Was && lines[i].Text != op.Text {
				clashes = append(clashes, Clash{ID: op.Set, Theirs: lines[i].Text})
			}
			if lines[i].Text != op.Text {
				lines[i].Text, lines[i].By = op.Text, by
			}
		case len(op.Insert) > 0:
			pos := 0
			if op.After != "" {
				i, ok := at[op.After]
				if !ok {
					return nil, fmt.Errorf("%w: after %q", ErrUnknownLineID, op.After)
				}
				pos = i + 1
			}
			added := make([]BufferLine, len(op.Insert))
			for k, nl := range op.Insert {
				if nl.ID == "" || strings.ContainsAny(nl.Text, "\n\r") {
					return nil, fmt.Errorf("%w: insert %q", ErrMalformedEdit, nl.ID)
				}
				if _, dup := at[nl.ID]; dup {
					return nil, fmt.Errorf("%w: %q", ErrDuplicateLine, nl.ID)
				}
				at[nl.ID] = -1 // seen in this op; reindex gives it its place
				added[k] = BufferLine{ID: nl.ID, Text: nl.Text, By: by}
			}
			lines = append(lines[:pos], append(added, lines[pos:]...)...)
			reindex()
		case len(op.Remove) > 0:
			gone := make(map[string]bool, len(op.Remove))
			for _, id := range op.Remove {
				if _, ok := at[id]; !ok || gone[id] {
					return nil, fmt.Errorf("%w: remove %q", ErrUnknownLineID, id)
				}
				gone[id] = true
				removed = append(removed, id)
			}
			kept := lines[:0]
			for _, l := range lines {
				if !gone[l.ID] {
					kept = append(kept, l)
				}
			}
			lines = kept
			reindex()
		default:
			return nil, errEmptyOperation
		}
	}
	if len(lines) == 0 { // a file always has one line, as an empty editor does
		lines = []BufferLine{{ID: b.newID()}}
	}
	b.openWindow(by)
	b.noteGone(removed, by)
	b.lines = lines
	return clashes, nil
}

// wholeFileDiff fills a diff out to every line of the file. A diff holds the
// changed lines and three lines around each run of them; the lines between
// and after are the same on both sides and are not in it. A caller that walks
// a file line by line needs them, so they come back here as "ctx" lines with
// their numbers and no content. oldLen is the old file's line count, for the
// lines after the last change.
func wholeFileDiff(lines []gitdiff.DiffLine, oldLen int) []gitdiff.DiffLine {
	out := make([]gitdiff.DiffLine, 0, max(len(lines), oldLen))
	oldNum, newNum := 1, 1 // the next line of each side not yet seen
	same := func(until int) {
		for ; oldNum < until; oldNum, newNum = oldNum+1, newNum+1 {
			out = append(out, gitdiff.DiffLine{Kind: "ctx", OldNum: oldNum, NewNum: newNum})
		}
	}
	for _, l := range lines {
		switch l.Kind {
		case "ctx":
			same(l.OldNum)
			oldNum, newNum = oldNum+1, newNum+1
		case "del":
			same(l.OldNum)
			oldNum++
		case "add":
			same(oldNum + l.NewNum - newNum)
			newNum++
		default:
			continue // a folded row of a view: not a line of the file
		}
		out = append(out, l)
	}
	same(oldLen + 1)
	return out
}

// WriteFile writes the buffer to path through a temporary file and a rename, so
// a reader (the agent, a check) never sees half a file. An existing file keeps
// its mode. It records the written hash as the buffer's own, and returns the
// fingerprint of the file it wrote: this write's, whatever another program does
// to path afterwards.
func (b *FileBuffer) WriteFile(path string) (fp string, err error) {
	data := b.Bytes()
	fi, err := library.WriteFileAtomicInfo(path, data, 0o644)
	if err != nil {
		return "", err
	}
	b.hash = hashBytes(data)
	return fingerprintOf(fi), nil
}

func hashBytes(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// Sync brings the buffer in step with content another writer put on disk
// (#304). A line that did not change keeps its id, and a line changed in place
// keeps it too, so the editor updates that row and a comment stays on it. Only
// a line that is new on disk gets a new id. path is used for the diff's
// labels alone.
func (b *FileBuffer) Sync(path string, data []byte) error { return b.SyncBy(path, data, byOther) }

// SyncBy is Sync when the caller knows who wrote the content: each line that
// is new or has new text is marked as by's.
func (b *FileBuffer) SyncBy(path string, data []byte, by string) error {
	next, err := NewFileBuffer(data, b.prefix)
	if err != nil {
		return err
	}
	old := b.Bytes()
	diff := gitdiff.DiffContentsNoHighlight(path, old, data)
	oldLen := len(b.lines)
	if len(old) == 0 {
		oldLen = 0 // an empty file has no line to a diff; the buffer holds one, empty
	}
	lines := make([]BufferLine, 0, len(next.lines))
	// spare holds the ids of lines the disk dropped in the current run of
	// changes; the lines the disk added in the same run take them in order.
	var spare []string
	for _, l := range wholeFileDiff(diff.Lines, oldLen) {
		switch l.Kind {
		case "del":
			if l.OldNum >= 1 && l.OldNum <= len(b.lines) {
				spare = append(spare, b.lines[l.OldNum-1].ID)
			}
			continue
		case "add":
			id := ""
			if len(spare) > 0 {
				id, spare = spare[0], spare[1:]
			} else {
				id = b.newID()
			}
			lines = append(lines, BufferLine{ID: id})
		default:
			spare = nil
			if l.OldNum < 1 || l.OldNum > len(b.lines) {
				return fmt.Errorf("sync %s: the diff names old line %d of %d", path, l.OldNum, len(b.lines))
			}
			lines = append(lines, BufferLine{ID: b.lines[l.OldNum-1].ID})
		}
	}
	if len(data) == 0 && len(lines) == 0 {
		// An emptied file has no line in the diff and one (empty) in the buffer.
		lines = []BufferLine{{ID: b.lines[0].ID}}
	}
	// The diff decides which id a line gets; the text is the disk's own split,
	// so the buffer holds exactly what Bytes must give back.
	if len(lines) != len(next.lines) {
		return fmt.Errorf("sync %s: the diff has %d lines, the file %d", path, len(lines), len(next.lines))
	}
	was := make(map[string]BufferLine, len(b.lines))
	for _, l := range b.lines {
		was[l.ID] = l
	}
	for i := range lines {
		lines[i].Text = next.lines[i].Text
		if old, ok := was[lines[i].ID]; ok && old.Text == lines[i].Text {
			lines[i].By = old.By // untouched by this write
		} else {
			lines[i].By = by
		}
	}
	kept := make(map[string]bool, len(lines))
	for _, l := range lines {
		kept[l.ID] = true
	}
	tombs, above := map[string]string{}, ""
	for _, l := range b.lines {
		if kept[l.ID] {
			above = l.ID
		} else {
			tombs[l.ID] = above
		}
	}
	b.openWindow(by)
	var dropped []string
	for id := range tombs {
		dropped = append(dropped, id)
	}
	b.noteGone(dropped, by)
	b.lines, b.eol, b.finalEOL, b.hash, b.tombs = lines, next.eol, next.finalEOL, next.hash, tombs
	return nil
}
