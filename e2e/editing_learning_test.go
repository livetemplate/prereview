//go:build browser

// Browser tests for #304 M4: the learning loop learns from your edits.
//
// Run: go test -tags=browser -run 'TestE2E_Edit(Record|Learn)' ./e2e/...

package e2e

import (
	"encoding/json"
	"os"
	"os/exec"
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

// learnAsk queues a learning job for the review's store, by hand, and runs
// `prereview learn ask` for it about edit record id, with two reasons.
func (s *editSession) learnAsk(id string) {
	s.t.Helper()
	s.queueTestJob()
	s.learn("ask", "--job", "jtest1", "--edit", id, "--option", "Shorter is better", "--option", "Say how big")
}

// learn runs `prereview learn` against the test's own library.
func (s *editSession) learn(args ...string) string {
	s.t.Helper()
	cmd := exec.Command(s.binary, append([]string{"learn"}, args...)...)
	cmd.Env = prefsIsolatedEnv(s.repo)
	out, err := cmd.CombinedOutput()
	if err != nil {
		s.t.Fatalf("prereview learn %s: %v: %s%s", args[0], err, out, s.diag())
	}
	return string(out)
}

// queueTestJob queues the learning job jtest1 for the review's store, by hand.
func (s *editSession) queueTestJob() {
	s.t.Helper()
	lib := libraryDirFor(s.repo)
	if err := os.MkdirAll(lib, 0o755); err != nil {
		s.t.Fatal(err)
	}
	job, _ := json.Marshal(map[string]any{"id": "jtest1", "op": "queued", "stores": []string{s.store}, "at": time.Now().UTC().Format(time.RFC3339), "machine": "test"})
	if err := os.WriteFile(filepath.Join(lib, "learn-jobs.jsonl"), append(job, '\n'), 0o644); err != nil {
		s.t.Fatal(err)
	}
}

// waitRecord waits for the store's first edit record.
func (s *editSession) waitRecord() editRecord {
	s.t.Helper()
	for end := time.Now().Add(6 * time.Second); time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
		if recs := s.editRecords(); len(recs) > 0 {
			return recs[0]
		}
	}
	s.t.Fatalf("no edit record was written%s", s.diag())
	return editRecord{}
}

// The learner's question about an edit shows as a card on the edited line,
// with the text before and after, the learner's reasons, and the one-time-fix
// option that prereview adds. Picking a reason answers it.
func TestLearnAsk_CardOnEditedLine(t *testing.T) {
	s := openEditorAgent(t)
	s.run("rewrite a line", s.caret(3, len("\treturn \"hello")), chromedp.KeyEvent(" big"))
	s.waitDisk(strings.Replace(editFixture, "hello world", "hello big world", 1))
	s.viewAction("toggleEditing")
	rec := s.waitRecord()
	s.learnAsk(rec.ID)
	const card = `.question-card`
	var got struct {
		Row             int
		Label, Old, New string
		Options         []string
	}
	s.run("the card shows on the edited line", chromedp.WaitVisible(card+` .sg-old`, chromedp.ByQuery),
		chromedp.Evaluate(`(() => { const c = document.querySelector('`+card+`'), row = c.closest('.line-row');
			return {Row: row ? Number((row.querySelector('.gutter') || {}).textContent.trim().split(/\s+/).pop()) : 0,
				Label: c.querySelector('header .sg-label').textContent.trim(), Old: c.querySelector('.sg-old').textContent, New: c.querySelector('.sg-new').textContent,
				Options: Array.from(c.querySelectorAll('button[name="pickQuestionOption"]')).map(b => b.textContent.trim())}; })()`, &got))
	if got.Old != "\treturn \"hello world\"" || got.New != "\treturn \"hello big world\"" || got.Label != "about your edit" {
		t.Fatalf("the card: %+v, want the text before and after the edit%s", got, s.diag())
	}
	if len(got.Options) != 3 || !strings.Contains(got.Options[0], "Shorter is better") || !strings.Contains(got.Options[1], "Say how big") || !strings.Contains(got.Options[2], "A one-time fix, no rule") {
		t.Fatalf("the options: %q, want the two reasons, then the one-time fix%s", got.Options, s.diag())
	}
	// The two texts are coloured as a suggestion's are, not plain.
	var painted bool
	s.run("read the colours", chromedp.Evaluate(`(() => { const bg = (q) => getComputedStyle(document.querySelector('`+card+` ' + q)).backgroundColor;
		return bg('.sg-old') !== bg('.sg-new') && bg('.sg-old') !== 'rgba(0, 0, 0, 0)'; })()`, &painted))
	if !painted {
		t.Fatalf("the before and after texts have no colour of their own%s", s.diag())
	}
	if got.Row != 4 {
		t.Fatalf("the card is on line %d, want the edited line 4%s", got.Row, s.diag())
	}
	s.run("pick a reason", chromedp.Click(card+` button[name="pickQuestionOption"]`, chromedp.ByQuery),
		chromedp.WaitVisible(card+`.is-sent`, chromedp.ByQuery))
	if n := countSel(t, s.runningPrereview, `.queue-row.queue-kind-question`); n != 0 {
		t.Fatalf("the Queue lists the learner's question (%d rows): it is not the agent's work%s", n, s.diag())
	}
}

// In Editing mode the learner's question arrives closed, as one line, and the
// caret stays where it was. Show opens the card.
func TestE2E_LearnAskArrivesClosed(t *testing.T) {
	t.Setenv("PREREVIEW_EDIT_SETTLE", "1s") // the edits settle, and the record is written, while the editor stays open
	s := openEditorAgent(t)
	s.run("rewrite a line", s.caret(3, len("\treturn \"hello")), chromedp.KeyEvent(" big"))
	s.waitDisk(strings.Replace(editFixture, "hello world", "hello big world", 1))
	rec := s.waitRecord()
	const caretLine = `(() => { const sel = getSelection(), n = sel.anchorNode; const row = n && (n.nodeType === 1 ? n : n.parentElement).closest('.line-row');
		return row ? Array.from(row.parentElement.children).indexOf(row) + 1 : 0; })()`
	var before, after int
	s.run("put the caret in line 2", s.caret(1, 0), chromedp.Evaluate(caretLine, &before))
	s.learnAsk(rec.ID)
	const closed = `.code.editing .question-closed-line`
	var line struct {
		Height float64
		Text   string
		Cards  int
	}
	s.run("the question arrives", chromedp.WaitVisible(closed, chromedp.ByQuery),
		chromedp.Evaluate(`(() => { const l = document.querySelector('`+closed+`'); return {Height: l.getBoundingClientRect().height, Text: l.textContent.trim(), Cards: document.querySelectorAll('.code.editing .question-card').length}; })()`, &line),
		chromedp.Evaluate(caretLine, &after))
	if line.Height > 40 || line.Cards != 0 || !strings.Contains(line.Text, "Why did you change this?") {
		t.Fatalf("the arrived question: %+v, want one line and no open card%s", line, s.diag())
	}
	if before != 2 || after != before {
		t.Fatalf("the caret moved from line %d to line %d when the question arrived%s", before, after, s.diag())
	}
	s.wantLegible(closed + ` button[name="openSuggestion"]`)
	s.run("Show opens the card", chromedp.Click(closed+` button[name="openSuggestion"]`, chromedp.ByQuery),
		chromedp.WaitVisible(`.code.editing .question-card .sg-old`, chromedp.ByQuery),
		chromedp.WaitNotPresent(closed, chromedp.ByQuery))
}

// A learning that cites an edit shows the edit in its evidence list, as the
// text before and after.
func TestE2E_LearningShowsEditEvidence(t *testing.T) {
	s := openEditor(t, 1200, 800)
	s.run("rewrite a line", s.caret(3, len("\treturn \"hello")), chromedp.KeyEvent(" big"))
	s.waitDisk(strings.Replace(editFixture, "hello world", "hello big world", 1))
	s.viewAction("toggleEditing")
	rec := s.waitRecord()
	s.queueTestJob()
	if out := s.learn("propose", "--job", "jtest1", "--text", "Say how big a thing is.", "--evidence", s.store+":"+rec.ID); !strings.Contains(out, "1 evidence") {
		t.Fatalf("learn propose: %q, want one piece of evidence%s", out, s.diag())
	}
	const row = `.lc-evidence li`
	var got struct{ Where, Old, New string }
	s.run("open the learning",
		chromedp.Click(`.library-trigger`, chromedp.ByQuery),
		chromedp.WaitVisible(`button[name="setLibraryTab"]`, chromedp.ByQuery),
		chromedp.Evaluate(`(() => { const i = document.querySelector('input[name="tab"][value="learnings"]'); i.form.querySelector('button[name="setLibraryTab"]').click(); return true; })()`, new(bool)),
		chromedp.WaitReady(row+` .rewrite-diff .sg-old`, chromedp.ByQuery),
		chromedp.Evaluate(`(() => { const li = document.querySelector('`+row+`'); li.closest('details').open = true;
			return {Where: li.querySelector('.ev-where').textContent, Old: li.querySelector('.sg-old').textContent, New: li.querySelector('.sg-new').textContent}; })()`, &got))
	if got.Old != "\treturn \"hello world\"" || got.New != "\treturn \"hello big world\"" || !strings.Contains(got.Where, "your edit") || !strings.Contains(got.Where, "edited.go") {
		t.Fatalf("the evidence row: %+v, want the edit's text before and after, and where it was made%s", got, s.diag())
	}
	var painted bool
	s.run("read the colours", chromedp.Evaluate(`(() => { const bg = (q) => getComputedStyle(document.querySelector('`+row+` ' + q)).backgroundColor;
		return bg('.sg-old') !== bg('.sg-new') && bg('.sg-old') !== 'rgba(0, 0, 0, 0)'; })()`, &painted))
	if !painted {
		t.Fatalf("the before and after texts have no colour of their own%s", s.diag())
	}
}
