//go:build browser

// Browser tests for #304 M4: the learning loop learns from your edits.
//
// Run: go test -tags=browser -run 'TestE2E_Edit(Record|Learn)' ./e2e/...

package e2e

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
)

// editRecord is one line of the store's reviewer-edits.jsonl.
type editRecord struct {
	ID, File, Before, After string
	Line                    int
	BeforeBy                string `json:"before_by"`
}

// editRecords reads the store's records of the reviewer's rewrites.
func (s *editSession) editRecords() []editRecord {
	s.t.Helper()
	data, err := os.ReadFile(filepath.Join(s.store, "reviewer-edits.jsonl"))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		s.t.Fatal(err)
	}
	var out []editRecord
	if strings.TrimSpace(string(data)) == "" {
		return nil
	}
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		var r editRecord
		if err := json.Unmarshal([]byte(line), &r); err != nil {
			s.t.Fatalf("record line %q: %v", line, err)
		}
		out = append(out, r)
	}
	return out
}

// Leaving Editing mode records the rewrites of the sitting at once, with no
// wait for the edits to settle.
func TestE2E_EditRecordOnDone(t *testing.T) {
	s := openEditor(t, 1200, 800)
	s.run("rewrite a line, and type a new one", s.caret(3, len("\treturn \"hello")), chromedp.KeyEvent(" big"),
		s.caret(0, len("package edited")), chromedp.KeyEvent("\r"), chromedp.KeyEvent("// typed new"))
	s.waitDisk("package edited\n// typed new\n\nfunc Hello() string {\n\treturn \"hello big world\"\n}\n")
	if recs := s.editRecords(); len(recs) != 0 {
		t.Fatalf("records before Done: %+v, want none while the reviewer still writes%s", recs, s.diag())
	}
	s.viewAction("toggleEditing")
	var recs []editRecord
	for end := time.Now().Add(3 * time.Second); time.Now().Before(end) && len(recs) == 0; time.Sleep(100 * time.Millisecond) {
		recs = s.editRecords()
	}
	if len(recs) != 1 || recs[0].File != "edited.go" || recs[0].Line != 5 ||
		recs[0].Before != "\treturn \"hello world\"" || recs[0].After != "\treturn \"hello big world\"" {
		t.Fatalf("records after Done: %+v, want the one rewritten line, and nothing for the new line%s", recs, s.diag())
	}
}

// With "Learn from my edits" off in Library → Learnings, a rewrite is not
// recorded.
func TestE2E_EditLearnToggleOff(t *testing.T) {
	s := openEditor(t, 1200, 800)
	const toggle = `button[name="toggleLearnFromEdits"]`
	s.run("turn the setting off",
		chromedp.Click(`.library-trigger`, chromedp.ByQuery),
		chromedp.WaitVisible(`button[name="setLibraryTab"]`, chromedp.ByQuery),
		chromedp.Evaluate(`(() => { const i = document.querySelector('input[name="tab"][value="learnings"]'); i.form.querySelector('button[name="setLibraryTab"]').click(); return true; })()`, new(bool)),
		chromedp.WaitVisible(toggle, chromedp.ByQuery))
	var on string
	s.run("read the switch", chromedp.AttributeValue(toggle, "aria-checked", &on, nil, chromedp.ByQuery))
	if on != "true" {
		t.Fatalf("the setting starts %q, want on%s", on, s.diag())
	}
	s.wantLegible(toggle)
	s.run("switch it off", chromedp.Click(toggle, chromedp.ByQuery))
	waitJSTrue(t, s.ctx, `document.querySelector('`+toggle+`').getAttribute('aria-checked') === 'false'`, 3*time.Second, "the switch shows off")
	s.run("back to the file", chromedp.Click(`.lib-back button`, chromedp.ByQuery),
		chromedp.WaitVisible(`.code.editing > .line-row`, chromedp.ByQuery),
		s.caret(3, len("\treturn \"hello")), chromedp.KeyEvent(" big"))
	s.waitDisk(strings.Replace(editFixture, "hello world", "hello big world", 1))
	s.viewAction("toggleEditing")
	s.run("leave Editing mode", chromedp.WaitNotPresent(`.code.editing`, chromedp.ByQuery), chromedp.Sleep(500*time.Millisecond))
	if recs := s.editRecords(); len(recs) != 0 {
		t.Fatalf("records with the setting off: %+v%s", recs, s.diag())
	}
}
