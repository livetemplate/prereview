package review

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/livetemplate/livetemplate"
)

func bufferIDs(b *FileBuffer) string {
	ids := make([]string, len(b.Lines()))
	for i, l := range b.Lines() {
		ids[i] = l.ID
	}
	return strings.Join(ids, ",")
}

func TestBuffer_ApplyKeepsIDs(t *testing.T) {
	b, err := NewFileBuffer([]byte("one\ntwo\nthree\n"), "s")
	if err != nil {
		t.Fatal(err)
	}
	if got := bufferIDs(b); got != "s1,s2,s3" {
		t.Fatalf("ids: %s", got)
	}
	err = b.Apply([]EditOp{
		{Seq: 1, Set: "s2", Text: "TWO"},
		{Seq: 2, Insert: []NewLine{{ID: "t-1", Text: "new a"}, {ID: "t-2", Text: ""}}, After: "s1"},
		{Seq: 3, Insert: []NewLine{{ID: "t-3", Text: "top"}}},
		{Seq: 4, Remove: []string{"s3"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	// Lines that no op named keep their ids, wherever they now sit.
	if got := bufferIDs(b); got != "t-3,s1,t-1,t-2,s2" {
		t.Fatalf("ids after apply: %s", got)
	}
	if got := string(b.Bytes()); got != "top\none\nnew a\n\nTWO\n" {
		t.Fatalf("bytes: %q", got)
	}
}

func TestBuffer_RoundTrip(t *testing.T) {
	for _, in := range []string{"", "a", "a\n", "a\n\n", "\n", "a\r\nb\r\n", "a\r\nb", "a\r\nb\nc\n", "é😀\n"} {
		b, err := NewFileBuffer([]byte(in), "s")
		if err != nil {
			t.Fatalf("%q: %v", in, err)
		}
		if got := string(b.Bytes()); got != in {
			t.Errorf("round trip of %q gave %q", in, got)
		}
	}
	for name, in := range map[string][]byte{"nul": []byte("a\x00b"), "not utf-8": {0xff, 0xfe}, "too large": make([]byte, MaxEditBytes+1)} {
		if _, err := NewFileBuffer(in, "s"); !errors.Is(err, ErrNotEditable) {
			t.Errorf("%s: want ErrNotEditable, got %v", name, err)
		}
	}
}

func TestBuffer_ApplyUnknownID(t *testing.T) {
	b, _ := NewFileBuffer([]byte("one\ntwo\n"), "s")
	cases := map[string]struct {
		ops  []EditOp
		want error
	}{
		"set":            {[]EditOp{{Set: "nope", Text: "x"}}, ErrUnknownLineID},
		"after":          {[]EditOp{{Insert: []NewLine{{ID: "t-1"}}, After: "nope"}}, ErrUnknownLineID},
		"remove":         {[]EditOp{{Remove: []string{"s1", "nope"}}}, ErrUnknownLineID},
		"duplicate":      {[]EditOp{{Insert: []NewLine{{ID: "s2"}}, After: "s1"}}, ErrDuplicateLine},
		"twice in batch": {[]EditOp{{Insert: []NewLine{{ID: "t-1"}, {ID: "t-1"}}}}, ErrDuplicateLine},
		"line break":     {[]EditOp{{Set: "s1", Text: "a\nb"}}, ErrMalformedEdit},
		"empty op":       {[]EditOp{{Seq: 9}}, ErrMalformedEdit},
		// A good op before a bad one must not land: the batch is all-or-nothing.
		"half a batch": {[]EditOp{{Set: "s1", Text: "CHANGED"}, {Set: "nope", Text: "x"}}, ErrUnknownLineID},
	}
	for name, tc := range cases {
		if err := b.Apply(tc.ops); !errors.Is(err, tc.want) {
			t.Errorf("%s: want %v, got %v", name, tc.want, err)
		}
		if got := string(b.Bytes()); got != "one\ntwo\n" {
			t.Fatalf("%s: a failed batch changed the buffer: %q", name, got)
		}
	}
	// Removing every line leaves one empty line, as an empty editor has.
	if err := b.Apply([]EditOp{{Remove: []string{"s1", "s2"}}}); err != nil || len(b.Lines()) != 1 || string(b.Bytes()) != "\n" {
		t.Fatalf("remove all: err=%v lines=%d bytes=%q", err, len(b.Lines()), b.Bytes())
	}
}

func TestBuffer_AtomicWrite(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "run.sh")
	if err := os.WriteFile(path, []byte("echo one\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	b, _ := NewFileBuffer([]byte("echo one\n"), "s")
	before := b.Hash()
	if err := b.Apply([]EditOp{{Set: "s1", Text: "echo two"}}); err != nil {
		t.Fatal(err)
	}
	if err := b.WriteFile(path); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(path)
	if string(data) != "echo two\n" || b.Hash() != hashBytes(data) || b.Hash() == before {
		t.Fatalf("disk=%q hash matches=%v", data, b.Hash() == hashBytes(data))
	}
	if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o755 {
		t.Errorf("mode changed to %v", fi.Mode().Perm())
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Errorf("temporary file left behind: %v", entries)
	}
	// A write that cannot finish leaves the old file whole and no temporary file.
	gone := filepath.Join(dir, "missing", "x.md")
	if err := b.WriteFile(gone); err == nil {
		t.Fatal("write into a missing folder succeeded")
	}
	if data, _ := os.ReadFile(path); string(data) != "echo two\n" {
		t.Fatalf("old file damaged: %q", data)
	}
}

func editCtx(path string, ops ...map[string]any) *livetemplate.Context {
	list := make([]any, len(ops))
	for i, op := range ops {
		list[i] = op
	}
	return livetemplate.NewContext(context.TODO(), "edit", map[string]any{"path": path, "ops": list})
}

// A buffer write is the server's own: it becomes a reviewer-edit version and
// raises no refresh notice (#304). A write by anything else still does.
func TestWatch_OwnWriteNoRefresh(t *testing.T) {
	h := newSettleHarness(t, 150*time.Millisecond)
	state := PrereviewState{SelectedFile: "doc.md"}
	h.c.reloadLiveDiff(&state)
	h.c.setEditing(&state, true)
	state, err := h.c.Edit(state, editCtx("doc.md", map[string]any{"seq": 7, "set": "b1-1", "text": "typed"}))
	if err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(h.doc); string(data) != "typed" || state.EditAck != 7 {
		t.Fatalf("disk=%q ack=%d", data, state.EditAck)
	}
	h.waitFor("the reviewer-edit version", 2*time.Second, func() bool { return len(h.versions()) == 2 })
	if cps := h.versions(); cps[1].Trigger != VersionTriggerReviewerEdit {
		t.Fatalf("trigger: %+v", cps[1])
	}
	if g := h.c.reviewedGen.Load(); g != 0 || h.c.editsSettling.Load() {
		t.Fatalf("own write nudged a refresh: gen=%d settling=%v", g, h.c.editsSettling.Load())
	}
	state, _ = h.c.LLMStatusChanged(state, livetemplate.NewContext(context.TODO(), "LLMStatusChanged", nil))
	if state.PendingRefresh {
		t.Fatal("PendingRefresh set for the server's own write")
	}

	// Another writer changes the file: the notice comes back, and the stale
	// buffer is dropped, so an op against its ids fails and overwrites nothing.
	h.edit("agent text")
	h.waitFor("the foreign edit to nudge", 2*time.Second, func() bool { return h.c.reviewedGen.Load() == 1 })
	_, err = h.c.Edit(state, editCtx("doc.md", map[string]any{"seq": 8, "set": "b1-1", "text": "typed again"}))
	if data, _ := os.ReadFile(h.doc); string(data) != "agent text" || !errors.Is(err, ErrUnknownLineID) {
		t.Fatalf("a stale edit overwrote the other writer: %q (err=%v)", data, err)
	}
}

func TestEdit_RefusesOtherFiles(t *testing.T) {
	h := newSettleHarness(t, time.Hour)
	op := map[string]any{"seq": 1, "set": "b1-1", "text": "x"}
	for name, st := range map[string]PrereviewState{
		"not the open file": {SelectedFile: "other.md", Editing: true},
		"a past version":    {SelectedFile: "doc.md", Editing: true, ViewingVersion: true},
		"reviewing mode":    {SelectedFile: "doc.md"},
	} {
		if _, err := h.c.Edit(st, editCtx("doc.md", op)); err == nil {
			t.Errorf("%s: edit accepted", name)
		}
	}
	if _, err := h.c.Edit(PrereviewState{SelectedFile: "../x.md", Editing: true}, editCtx("../x.md", op)); err == nil {
		t.Error("path outside the review accepted")
	}
	if data, _ := os.ReadFile(h.doc); string(data) != "v0" {
		t.Fatalf("file changed: %q", data)
	}
}
