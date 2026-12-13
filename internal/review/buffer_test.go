package review

import (
	"context"
	"errors"
	"fmt"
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
	_, err = b.Apply([]EditOp{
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
		if _, err := b.Apply(tc.ops); !errors.Is(err, tc.want) {
			t.Errorf("%s: want %v, got %v", name, tc.want, err)
		}
		if got := string(b.Bytes()); got != "one\ntwo\n" {
			t.Fatalf("%s: a failed batch changed the buffer: %q", name, got)
		}
	}
	// Removing every line leaves one empty line, as an empty editor has.
	if _, err := b.Apply([]EditOp{{Remove: []string{"s1", "s2"}}}); err != nil || len(b.Lines()) != 1 || string(b.Bytes()) != "\n" {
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
	if _, err := b.Apply([]EditOp{{Set: "s1", Text: "echo two"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.WriteFile(path); err != nil {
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
	if _, err := b.WriteFile(gone); err == nil {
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

	// Another writer changes the same line, and the reviewer's next edit still
	// says what it last saw there ("typed"). The reviewer's text wins, and the
	// other writer's text is kept as a clash card: nothing is lost.
	h.edit("agent text")
	h.waitFor("the foreign edit to nudge", 2*time.Second, func() bool { return h.c.reviewedGen.Load() == 1 })
	state, err = h.c.Edit(state, editCtx("doc.md", map[string]any{"seq": 8, "set": "b1-1", "text": "typed again", "was": "typed"}))
	if data, _ := os.ReadFile(h.doc); err != nil || string(data) != "typed again" {
		t.Fatalf("the reviewer's text did not win: %q (err=%v)", data, err)
	}
	var card *Suggestion
	for i := range state.Suggestions {
		if state.Suggestions[i].Origin == suggestionOriginClash {
			card = &state.Suggestions[i]
		}
	}
	if card == nil || card.OriginalText != "typed again" || card.ProposedText != "agent text" || card.FromLine != 1 || card.ToLine != 1 {
		t.Fatalf("clash card: %+v (of %d suggestions)", card, len(state.Suggestions))
	}

	// "Use the text from disk" puts the other writer's line back and closes the card.
	state, err = h.c.UseDiskText(state, livetemplate.NewContext(context.TODO(), "useDiskText", map[string]any{"id": card.ID}))
	if data, _ := os.ReadFile(h.doc); err != nil || string(data) != "agent text" {
		t.Fatalf("use disk text: %q (err=%v)", data, err)
	}
	if len(state.Hidden) != 1 {
		t.Fatalf("the taken card is not hidden: %+v", state.Hidden)
	}
}

func TestBuffer_Clash(t *testing.T) {
	str := func(s string) *string { return &s }
	b, _ := NewFileBuffer([]byte("one\ntwo\nthree\nfour\n"), "s")
	// Another writer rewrites "two" and drops "three".
	if err := b.Sync("f.md", []byte("one\nTWO by agent\nfour\n")); err != nil {
		t.Fatal(err)
	}
	clashes, err := b.Apply([]EditOp{
		{Set: "s2", Text: "two by me", Was: str("two")},     // both changed it
		{Set: "s3", Text: "three by me", Was: str("three")}, // the disk dropped it
		{Set: "s4", Text: "FOUR", Was: str("four")},         // only the reviewer changed it
		{Set: "s1", Text: "one", Was: str("stale")},         // same text as the buffer: nothing to report
	})
	if err != nil {
		t.Fatal(err)
	}
	// The reviewer's text is all there, and the dropped line is back in its place.
	if got := string(b.Bytes()); got != "one\ntwo by me\nthree by me\nFOUR\n" {
		t.Fatalf("bytes: %q", got)
	}
	want := []Clash{{ID: "s2", Theirs: "TWO by agent"}, {ID: "s3", Removed: true}}
	if len(clashes) != 2 || clashes[0] != want[0] || clashes[1] != want[1] {
		t.Fatalf("clashes: %+v, want %+v", clashes, want)
	}
	// With no Was the op is an older client's: applied, with nothing reported.
	if clashes, err := b.Apply([]EditOp{{Set: "s2", Text: "again"}}); err != nil || len(clashes) != 0 {
		t.Fatalf("no Was: clashes=%v err=%v", clashes, err)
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

func TestBuffer_SyncKeepsIDs(t *testing.T) {
	b, _ := NewFileBuffer([]byte("one\ntwo\nthree\nfour\nfive\n"), "s")
	// Another writer rewrites "two", drops "four", and adds a line at each end.
	disk := "zero\none\nTWO\nthree\nfive\nsix\n"
	if err := b.Sync("f.md", []byte(disk)); err != nil {
		t.Fatal(err)
	}
	if got := string(b.Bytes()); got != disk {
		t.Fatalf("bytes after sync: %q", got)
	}
	if b.Hash() != hashBytes([]byte(disk)) {
		t.Fatal("hash is not the disk's")
	}
	// s1 one, s2 two (changed in place), s3 three, s5 five keep their ids; the
	// two new lines get ids no line had before.
	if got := bufferIDs(b); got != "s6,s1,s2,s3,s5,s7" {
		t.Fatalf("ids after sync: %s", got)
	}
	// A later edit by id still lands on the right line.
	if _, err := b.Apply([]EditOp{{Set: "s3", Text: "THREE"}}); err != nil || string(b.Bytes()) != "zero\none\nTWO\nTHREE\nfive\nsix\n" {
		t.Fatalf("apply after sync: %v %q", err, b.Bytes())
	}

	for name, tc := range map[string][2]string{
		"same content":       {"a\nb\n", "a\nb\n"},
		"emptied":            {"a\nb\n", ""},
		"from empty":         {"", "a\nb\n"},
		"final newline gone": {"a\nb\n", "a\nb"},
		"to CRLF":            {"a\nb\n", "a\r\nb\r\n"},
		"all new":            {"a\nb\n", "x\ny\nz\n"},
	} {
		b, _ := NewFileBuffer([]byte(tc[0]), "s")
		if err := b.Sync("f.md", []byte(tc[1])); err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if got := string(b.Bytes()); got != tc[1] {
			t.Errorf("%s: bytes %q, want %q", name, got, tc[1])
		}
		seen := map[string]bool{}
		for _, l := range b.Lines() {
			if seen[l.ID] || l.ID == "" {
				t.Errorf("%s: id %q is empty or used twice", name, l.ID)
			}
			seen[l.ID] = true
		}
	}
	if err := b.Sync("f.md", []byte("a\x00b")); !errors.Is(err, ErrNotEditable) {
		t.Errorf("binary content: want ErrNotEditable, got %v", err)
	}
}

// Another program saves the open file by emptying it and then writing it. A
// read between the two steps must not reach the buffer: it would drop every
// line, and each line would come back under a new id.
func TestBuffer_TornOutsideWriteKeepsIDs(t *testing.T) {
	full := filepath.Join(t.TempDir(), "a.go")
	const before = "package a\n\nfunc A() string {\n\treturn \"a\"\n}\n"
	const after = "package a\n\nfunc A() string {\n\treturn \"b\"\n}\n"
	if err := os.WriteFile(full, []byte(before), 0o644); err != nil {
		t.Fatal(err)
	}
	c := &PrereviewController{}
	buf, err := c.bufferLocked(full)
	if err != nil {
		t.Fatal(err)
	}
	want := make([]string, 0, len(buf.Lines()))
	for _, l := range buf.Lines() {
		want = append(want, l.ID)
	}

	if err := os.Truncate(full, 0); err != nil {
		t.Fatal(err)
	}
	wrote := make(chan error, 1)
	go func() {
		// Longer than one look of readSettled: a busy machine can leave the
		// file empty that long between the truncate and the write.
		time.Sleep(3 * outsideWriteSettle)
		wrote <- os.WriteFile(full, []byte(after), 0o644)
	}()
	buf, err = c.bufferLocked(full)
	if err != nil {
		t.Fatal(err)
	}
	if err := <-wrote; err != nil {
		t.Fatal(err)
	}
	if got := string(buf.Bytes()); got != after {
		t.Fatalf("the buffer took a half-written file:\n got %q\nwant %q", got, after)
	}
	for i, l := range buf.Lines() {
		if l.ID != want[i] {
			t.Errorf("line %d has id %q, want %q: a save by another program renamed it", i+1, l.ID, want[i])
		}
	}
}

// A write by another program to a long file keeps the id of every line it did
// not touch, wherever the change is. A diff holds only the changed lines and
// three around them; Sync once took that for the whole file, failed on any
// change further than three lines from the top, and the buffer was made anew
// with new ids for every line.
func TestBuffer_SyncKeepsIDsInALongFile(t *testing.T) {
	var before []string
	for i := 1; i <= 60; i++ {
		before = append(before, fmt.Sprintf("line %d", i))
	}
	b, err := NewFileBuffer([]byte(strings.Join(before, "\n")+"\n"), "b1-")
	if err != nil {
		t.Fatal(err)
	}
	ids := func() []string {
		out := make([]string, len(b.Lines()))
		for i, l := range b.Lines() {
			out[i] = l.ID
		}
		return out
	}
	was := ids()
	after := append([]string(nil), before...)
	after[29] = "line 30, changed"                                               // in place, mid file
	after = append(after[:45], append([]string{"a new line"}, after[45:]...)...) // one line added further down
	after = after[:len(after)-1]                                                 // and the last line dropped
	if err := b.SyncBy("doc.md", []byte(strings.Join(after, "\n")+"\n"), byAgent); err != nil {
		t.Fatalf("sync of a long file: %v", err)
	}
	if got := string(b.Bytes()); got != strings.Join(after, "\n")+"\n" {
		t.Fatalf("the buffer does not hold the new content")
	}
	now := ids()
	for i := 0; i < 45; i++ {
		if now[i] != was[i] {
			t.Fatalf("line %d has id %q, was %q", i+1, now[i], was[i])
		}
	}
	for i := 46; i < 60; i++ { // shifted down by the added line
		if now[i] != was[i-1] {
			t.Fatalf("line %d has id %q, want the id of old line %d (%q)", i+1, now[i], i, was[i-1])
		}
	}
	if l := b.Lines()[29]; l.By != byAgent || b.Lines()[28].By != "" || b.Lines()[45].By != byAgent {
		t.Fatalf("who wrote the lines: changed line %q, its neighbour %q, the new line %q", l.By, b.Lines()[28].By, b.Lines()[45].By)
	}
}
