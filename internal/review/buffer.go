package review

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"
)

// MaxEditBytes is the largest file Editing mode opens (#304, D19).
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
// rows by id instead of by line number (#304, D5).
type BufferLine struct {
	ID   string
	Text string
}

// NewLine is a line the client created, with the id it chose (D6).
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

// Lines returns the buffer's lines in order. The slice is the buffer's own.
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
// it was, so a batch the server cannot place never half-lands in the file.
func (b *FileBuffer) Apply(ops []EditOp) error {
	lines := append([]BufferLine(nil), b.lines...)
	index := func(id string) int {
		for i, l := range lines {
			if l.ID == id {
				return i
			}
		}
		return -1
	}
	for _, op := range ops {
		switch {
		case op.Set != "":
			i := index(op.Set)
			if i < 0 {
				return fmt.Errorf("%w: set %q", ErrUnknownLineID, op.Set)
			}
			if strings.ContainsAny(op.Text, "\n\r") {
				return fmt.Errorf("%w: a line break inside line %q", ErrMalformedEdit, op.Set)
			}
			lines[i].Text = op.Text
		case len(op.Insert) > 0:
			at := 0
			if op.After != "" {
				i := index(op.After)
				if i < 0 {
					return fmt.Errorf("%w: after %q", ErrUnknownLineID, op.After)
				}
				at = i + 1
			}
			added := make([]BufferLine, len(op.Insert))
			for k, nl := range op.Insert {
				if nl.ID == "" || strings.ContainsAny(nl.Text, "\n\r") {
					return fmt.Errorf("%w: insert %q", ErrMalformedEdit, nl.ID)
				}
				if index(nl.ID) >= 0 {
					return fmt.Errorf("%w: %q", ErrDuplicateLine, nl.ID)
				}
				for _, prev := range added[:k] {
					if prev.ID == nl.ID {
						return fmt.Errorf("%w: %q", ErrDuplicateLine, nl.ID)
					}
				}
				added[k] = BufferLine{ID: nl.ID, Text: nl.Text}
			}
			lines = append(lines[:at], append(added, lines[at:]...)...)
		case len(op.Remove) > 0:
			for _, id := range op.Remove {
				i := index(id)
				if i < 0 {
					return fmt.Errorf("%w: remove %q", ErrUnknownLineID, id)
				}
				lines = append(lines[:i], lines[i+1:]...)
			}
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
// a reader (the agent, a check) never sees half a file. It keeps the file's
// mode and records the written hash as the buffer's own.
func (b *FileBuffer) WriteFile(path string) error {
	data := b.Bytes()
	mode := os.FileMode(0o644)
	if fi, err := os.Stat(path); err == nil {
		mode = fi.Mode().Perm()
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".prereview-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	_, err = tmp.Write(data)
	if err == nil {
		err = tmp.Chmod(mode)
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(name, path)
	}
	if err != nil {
		_ = os.Remove(name)
		return err
	}
	b.hash = hashBytes(data)
	return nil
}

func hashBytes(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
