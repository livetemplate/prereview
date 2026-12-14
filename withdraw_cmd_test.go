package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/livetemplate/handcar/csv"
	"github.com/livetemplate/handcar/internal/review"
)

// seedLine appends one JSON line to the store file name under root's store.
func seedLine(t *testing.T, root, name, line string) {
	t.Helper()
	dir := filepath.Join(root, ".handcar")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(filepath.Join(dir, name), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString(line + "\n"); err != nil {
		t.Fatal(err)
	}
}

// seedAgentItems gives root a comment, a suggestion, a quiz of two questions,
// a question set asked in the comment's thread, a learner's set and a
// walkthrough of two steps.
func seedAgentItems(t *testing.T, root string) string {
	t.Helper()
	seedStore(t, root, []csv.Row{row("c1")})
	seedSuggestion(t, root, "s1")
	seedLine(t, root, review.QuizFileName, `{"id":"qz","file":"f","questions":[`+
		`{"id":"a","probe":"consequence","prompt":"What breaks?","options":["x","y"],"answer":0,"why":"w","from_line":1,"to_line":1},`+
		`{"id":"b","probe":"consequence","prompt":"Why?","options":["x","y"],"answer":1,"why":"w","from_line":1,"to_line":1}]}`)
	seedLine(t, root, review.QuestionsFileName, `{"id":"q1","for":"c1","file":"f","from_line":1,"to_line":1,`+
		`"steps":[{"id":"s","prompt":"Which way?","options":[{"label":"A"},{"label":"B"}]}]}`)
	seedLine(t, root, review.QuestionsFileName, `{"id":"ql","file":"f","from_line":1,"to_line":1,"edit":"e1","job":"j1",`+
		`"steps":[{"id":"s","prompt":"Why did you change this?","options":[{"label":"A"},{"label":"B"}]}]}`)
	seedLine(t, root, review.ExplainFileName, `{"id":"ex","summary":"The change","steps":[`+
		`{"id":"one","title":"Start here","anchors":[{"file":"f","from_line":1,"to_line":1}]},`+
		`{"id":"two","title":"Then this","anchors":[{"file":"f","from_line":1,"to_line":1}]}]}`)
	return filepath.Join(root, ".handcar", review.CommentsFileName)
}

func TestWithdraw_EachKind(t *testing.T) {
	root := t.TempDir()
	csvPath := seedAgentItems(t, root)
	ids := []string{"s1", "qz:a", "q1", "ex:two"}
	if err := runWithdraw(append([]string{"--out", root, "--reason", "The text moved on."}, ids...)); err != nil {
		t.Fatalf("withdraw: %v", err)
	}
	if err := runWithdraw([]string{"--out", root, "--reason", "No longer needed.", "qz", "ex"}); err != nil {
		t.Fatalf("withdraw whole quiz and walkthrough: %v", err)
	}
	if s := review.LoadSuggestions(csvPath); s[0].Withdrawn != "The text moved on." {
		t.Errorf("suggestion not withdrawn: %+v", s[0])
	}
	q := review.LoadQuizzes(csvPath)[0]
	if q.Withdrawn == "" || q.Questions[0].Withdrawn == "" || q.Questions[1].Withdrawn == "" {
		t.Errorf("quiz and its questions should be withdrawn: %+v", q)
	}
	for _, set := range review.LoadQuestionSets(csvPath) {
		if set.ID == "q1" && set.Withdrawn == "" {
			t.Error("q1 not withdrawn")
		}
	}
	e := review.LoadExplanations(csvPath)[0]
	// A withdrawn walkthrough's steps carry its reason, as a quiz's questions do.
	if e.Withdrawn != "No longer needed." || e.Steps[0].Withdrawn != "No longer needed." || e.Steps[1].Withdrawn != "No longer needed." {
		t.Errorf("walkthrough stamps wrong: %q %q %q", e.Withdrawn, e.Steps[0].Withdrawn, e.Steps[1].Withdrawn)
	}

	// A second run is a no-op: nothing more is written.
	before, _ := os.ReadFile(review.WithdrawnPath(csvPath))
	if err := runWithdraw(append([]string{"--out", root, "--reason", "Again."}, ids...)); err != nil {
		t.Fatalf("withdraw again: %v", err)
	}
	if after, _ := os.ReadFile(review.WithdrawnPath(csvPath)); string(after) != string(before) {
		t.Errorf("a second withdraw wrote more lines:\n%s", after)
	}
}

func TestWithdraw_Refuses(t *testing.T) {
	root := t.TempDir()
	csvPath := seedAgentItems(t, root)
	seedLine(t, root, review.AppliedFileName, `{"id":"s1"}`)
	for _, tc := range []struct{ id, want string }{
		{"c1", "the reviewer's comment"},
		{"ql", "learner"},
		{"s1", "handcar reverted s1"},
		{"nope", "no suggestion, quiz"},
	} {
		err := runWithdraw([]string{"--out", root, "--reason", "r", "qz:a", tc.id})
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("withdraw %s: err = %v, want it to mention %q", tc.id, err, tc.want)
		}
	}
	if _, err := os.Stat(review.WithdrawnPath(csvPath)); !os.IsNotExist(err) {
		t.Error("a refused withdraw wrote the file: one bad id must leave the review as it was")
	}
}

func TestWithdraw_ReasonRequired(t *testing.T) {
	root := t.TempDir()
	seedAgentItems(t, root)
	if err := runWithdraw([]string{"--out", root, "s1"}); err == nil || !strings.Contains(err.Error(), "--reason") {
		t.Errorf("err = %v, want --reason required", err)
	}
}

func TestWithdraw_Undo(t *testing.T) {
	root := t.TempDir()
	csvPath := seedAgentItems(t, root)
	if err := runWithdraw([]string{"--out", root, "--undo", "s1"}); err == nil {
		t.Error("undo of an item that isn't withdrawn should fail")
	}
	if err := runWithdraw([]string{"--out", root, "--reason", "r", "s1"}); err != nil {
		t.Fatal(err)
	}
	if err := runWithdraw([]string{"--out", root, "--undo", "s1"}); err != nil {
		t.Fatalf("undo: %v", err)
	}
	if s := review.LoadSuggestions(csvPath); s[0].Withdrawn != "" {
		t.Errorf("undo left it withdrawn: %q", s[0].Withdrawn)
	}
}

func TestWithdraw_ThreadEntryForSet(t *testing.T) {
	root := t.TempDir()
	seedAgentItems(t, root)
	if err := runWithdraw([]string{"--out", root, "--reason", "We settled it in the comment.", "q1"}); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(root, ".handcar", review.AgentRepliesFileName))
	if err != nil {
		t.Fatal(err)
	}
	var e review.ThreadEntry
	if err := json.Unmarshal([]byte(strings.TrimSpace(string(b))), &e); err != nil {
		t.Fatal(err)
	}
	if e.TargetID != "c1" || e.Author != review.AuthorAgent || e.Body != "Withdrew the question: We settled it in the comment." {
		t.Errorf("thread entry = %+v", e)
	}
}

func TestItems_JSON(t *testing.T) {
	root := t.TempDir()
	seedAgentItems(t, root)
	// The suggestion quotes "a"; the file on disk no longer has it.
	if err := os.WriteFile(filepath.Join(root, "f"), []byte("something else\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := runWithdraw([]string{"--out", root, "--reason", "r", "qz:b"}); err != nil {
		t.Fatal(err)
	}
	items := review.AgentItems(filepath.Join(root, ".handcar", review.CommentsFileName), storeRepo(filepath.Join(root, ".handcar")))
	byID := map[string]review.AgentItem{}
	for _, it := range items {
		byID[it.ID] = it
	}
	if it := byID["s1"]; !it.Outdated || it.State != review.ItemOpen {
		t.Errorf("s1 = %+v, want open and outdated", it)
	}
	if it := byID["qz:b"]; it.State != review.ItemWithdrawn || it.Reason != "r" {
		t.Errorf("qz:b = %+v, want withdrawn", it)
	}
	if _, ok := byID["ql"]; ok {
		t.Error("the learner's set is not the agent's item")
	}
	for _, id := range []string{"qz", "qz:a", "q1", "ex", "ex:one", "ex:two"} {
		if _, ok := byID[id]; !ok {
			t.Errorf("missing %s in %v", id, items)
		}
	}
}

func TestStoreRepo(t *testing.T) {
	for dir, want := range map[string]string{
		"/r/.handcar":                "/r",
		"/r/sub/.handcar/files/x-12": "/r/sub",
	} {
		if got := storeRepo(dir); got != want {
			t.Errorf("storeRepo(%s) = %s, want %s", dir, got, want)
		}
	}
}
