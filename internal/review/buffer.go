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
}

// NewLine is a line the client created, with the id it chose.
type NewLine struct {
	ID   string `json:"id"`
	Text string `json:"text"`
}

// EditOp is one edit from the editor. Exactly one of Set, Insert or Remove is
// used. Seq counts ops per tab; the server echoes the last one it applied.
type EditOp struct {
	Seq    int       `json:"seq"`
	Set    string    `json:"set,omitempty"`
	Text   string    `json:"text,omitempty"`
	Insert []NewLine `json:"insert,omitempty"`
	After  string    `json:"after,omitempty"`
	Remove []string  `json:"remove,omitempty"`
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
}

// NewFileBuffer splits data into lines and gives each the id "<prefix><n>". The
// caller picks a prefix it never used for this file before, so an id from an
// older buffer can never name a line of this one. It refuses content the editor
// cannot hold as text.
func NewFileBuffer(data []byte, prefix string) (*FileBuffer, error) {
	if len(data) > MaxEditBytes || bytes.IndexByte(data, 0) >= 0 || !utf8.Valid(data) {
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
func (b *FileBuffer) Apply(ops []EditOp) error {
	lines := append([]BufferLine(nil), b.lines...)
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
			i, ok := at[op.Set]
			if !ok {
				return fmt.Errorf("%w: set %q", ErrUnknownLineID, op.Set)
			}
			if strings.ContainsAny(op.Text, "\n\r") {
				return fmt.Errorf("%w: a line break inside line %q", ErrMalformedEdit, op.Set)
			}
			lines[i].Text = op.Text
		case len(op.Insert) > 0:
			pos := 0
			if op.After != "" {
				i, ok := at[op.After]
				if !ok {
					return fmt.Errorf("%w: after %q", ErrUnknownLineID, op.After)
				}
				pos = i + 1
			}
			added := make([]BufferLine, len(op.Insert))
			for k, nl := range op.Insert {
				if nl.ID == "" || strings.ContainsAny(nl.Text, "\n\r") {
					return fmt.Errorf("%w: insert %q", ErrMalformedEdit, nl.ID)
				}
				if _, dup := at[nl.ID]; dup {
					return fmt.Errorf("%w: %q", ErrDuplicateLine, nl.ID)
				}
				at[nl.ID] = -1 // seen in this op; reindex gives it its place
				added[k] = BufferLine{ID: nl.ID, Text: nl.Text}
			}
			lines = append(lines[:pos], append(added, lines[pos:]...)...)
			reindex()
		case len(op.Remove) > 0:
			gone := make(map[string]bool, len(op.Remove))
			for _, id := range op.Remove {
				if _, ok := at[id]; !ok || gone[id] {
					return fmt.Errorf("%w: remove %q", ErrUnknownLineID, id)
				}
				gone[id] = true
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
			return errEmptyOperation
		}
	}
	if len(lines) == 0 { // a file always has one line, as an empty editor does
		lines = []BufferLine{{ID: b.newID()}}
	}
	b.lines = lines
	return nil
}

// WriteFile writes the buffer to path through a temporary file and a rename, so
// a reader (the agent, a check) never sees half a file. An existing file keeps
// its mode. It records the written hash as the buffer's own.
func (b *FileBuffer) WriteFile(path string) error {
	data := b.Bytes()
	if err := library.WriteFileAtomic(path, data, 0o644); err != nil {
		return err
	}
	b.hash = hashBytes(data)
	return nil
}

func hashBytes(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
