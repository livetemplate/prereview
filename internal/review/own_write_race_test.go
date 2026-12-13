package review

import (
	"os"
	"path/filepath"
	"testing"
)

// Another editor saves the file straight after the server wrote it, before the
// server has recorded its own write. The save must still count as another
// program's: the reviewer's next edit to that line reports a clash and does not
// replace the saved text unseen.
func TestApplyEdit_SaveRightAfterOwnWriteIsNotOurs(t *testing.T) {
	full := filepath.Join(t.TempDir(), "a.txt")
	if err := os.WriteFile(full, []byte("one\ntwo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	c := &PrereviewController{}
	c.editMu.Lock()
	buf, err := c.bufferLocked(full)
	c.editMu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	ids := buf.Lines()
	str := func(s string) *string { return &s }

	saved := false
	afterBufferWrite = func(path string) {
		if saved {
			return
		}
		saved = true
		if err := os.WriteFile(path, []byte("ONE\ntwo, saved in another editor\n"), 0o644); err != nil {
			t.Error(err)
		}
	}
	t.Cleanup(func() { afterBufferWrite = nil })

	if _, _, _, err := c.applyEdit(full, []EditOp{{Seq: 1, Set: ids[0].ID, Text: "ONE", Was: str("one")}}); err != nil {
		t.Fatal(err)
	}
	_, _, clashes, err := c.applyEdit(full, []EditOp{{Seq: 2, Set: ids[1].ID, Text: "two, mine", Was: str("two")}})
	if err != nil {
		t.Fatal(err)
	}
	if len(clashes) != 1 || clashes[0].Theirs != "two, saved in another editor" {
		t.Fatalf("clashes = %+v, want one that carries the other editor's line", clashes)
	}
}
