package review

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/livetemplate/prereview/csv"
)

// quizOn opens b.go of the explain fixture (lines x y z w v u) in Editing
// mode, with one quiz question on line 5 ("v").
func quizOn(t *testing.T) (*PrereviewController, PrereviewState) {
	t.Helper()
	c, state := explainFixture(t)
	if err := os.MkdirAll(filepath.Dir(c.CSVPath), 0o755); err != nil {
		t.Fatal(err)
	}
	line, err := json.Marshal(NormalizeQuiz(Quiz{ID: "q", File: "b.go", Questions: []Question{
		{ID: "one", Kind: QuestionKindLine, FromLine: 5, ToLine: 5, Side: "new", Prompt: "What is v?", Options: []string{"a", "b"}, Answer: 0},
	}}))
	if err != nil {
		t.Fatal(err)
	}
	writeQuizFile(t, c.quizPath(), string(line)+"\n")
	state.SelectedFile = "b.go"
	c.reloadLiveDiff(&state)
	c.setEditing(&state, true)
	c.applyQuiz(&state)
	return c, state
}

// questionAt is where the quiz question is, and its grounding.
func questionAt(t *testing.T, state PrereviewState) (from, to int, status string) {
	t.Helper()
	if len(state.Quizzes) != 1 || len(state.Quizzes[0].Questions) != 1 {
		t.Fatalf("quizzes: %+v", state.Quizzes)
	}
	qu := state.Quizzes[0].Questions[0]
	return qu.FromLine, qu.ToLine, qu.AnchorStatus
}

// A quiz question stores a bare line number. Lines added above it move its
// card down with its line, and the place is kept across a server restart.
func TestAgentAnchor_QuizFollowsEdit(t *testing.T) {
	c, state := quizOn(t)
	if from, _, status := questionAt(t, state); from != 5 || status != quizAnchorOK {
		t.Fatalf("at first: line %d, %q; want line 5, grounded", from, status)
	}
	first := state.EditIDs[0]
	state, err := c.Edit(state, editCtx("b.go", map[string]any{"seq": 1, "after": first, "insert": []any{
		map[string]any{"id": "n1", "text": "one"}, map[string]any{"id": "n2", "text": "two"}, map[string]any{"id": "n3", "text": "three"},
	}}))
	if err != nil {
		t.Fatal(err)
	}
	if from, to, status := questionAt(t, state); from != 8 || to != 8 || status != quizAnchorOK {
		t.Fatalf("after three lines above: lines %d to %d, %q; want line 8, grounded", from, to, status)
	}
	if data, _ := os.ReadFile(c.quizPath()); !strings.Contains(string(data), `"from_line":5`) {
		t.Fatalf("the agent's quiz file was rewritten: %s", data)
	}

	// A new server on the same store: the question is still on line 8, though
	// the agent's file says 5.
	again := &PrereviewController{RepoPath: c.RepoPath, Base: c.Base, CSVPath: c.CSVPath, CSVWriter: csv.NewWriter(c.CSVPath)}
	fresh := PrereviewState{Files: state.Files, Base: "HEAD", SelectedFile: "b.go", ShowAllFiles: true}
	again.reloadLiveDiff(&fresh)
	again.applyQuiz(&fresh)
	if from, _, status := questionAt(t, fresh); from != 8 || status != quizAnchorOK {
		t.Fatalf("after a restart: line %d, %q; want line 8, grounded", from, status)
	}

	// The reviewer changes the question's own line: the card stays on it.
	state, err = c.Edit(state, editCtx("b.go", map[string]any{"seq": 2, "set": state.EditIDs[7], "text": "v, changed"}))
	if err != nil {
		t.Fatal(err)
	}
	if from, _, status := questionAt(t, state); from != 8 || status != quizAnchorOK {
		t.Fatalf("after an edit of its line: line %d, %q; want line 8, grounded", from, status)
	}
	// The line is deleted: the card shows the warning mark of an item whose
	// lines the review does not have.
	state, err = c.Edit(state, editCtx("b.go", map[string]any{"seq": 3, "remove": []any{state.EditIDs[7]}}))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, status := questionAt(t, state); status != quizAnchorUngrounded {
		t.Fatalf("after its line was deleted: %q, want the warning mark", status)
	}
}

// A question set and a walkthrough step store bare line numbers as a quiz
// question does, and follow an edit the same way.
func TestAgentAnchor_QuestionSetAndWalkthroughFollowEdit(t *testing.T) {
	c, state := quizOn(t)
	load := func() {
		state.QuestionSets = []QuestionSet{{ID: "s1", File: "b.go", Kind: AnchorKindLine, FromLine: 4, ToLine: 5, Side: "new"}}
		state.Explanations = []Explanation{{ID: "e1", Steps: []Step{{ID: "st", Anchors: []Anchor{{File: "b.go", FromLine: 6, ToLine: 6}}}}}}
		c.placeQuestions(&state)
		c.placeExplanation(&state)
	}
	load()
	if s, a := state.QuestionSets[0], state.Explanations[0].Steps[0].Anchors[0]; s.FromLine != 4 || s.ToLine != 5 || a.FromLine != 6 {
		t.Fatalf("at first: set %d to %d, step %d", s.FromLine, s.ToLine, a.FromLine)
	}
	state, err := c.Edit(state, editCtx("b.go", map[string]any{"seq": 1, "after": state.EditIDs[0], "insert": []any{
		map[string]any{"id": "n1", "text": "one"}, map[string]any{"id": "n2", "text": "two"},
	}}))
	if err != nil {
		t.Fatal(err)
	}
	load() // as a reload from the agent's files does: they still say 4 to 5, and 6
	if s, a := state.QuestionSets[0], state.Explanations[0].Steps[0].Anchors[0]; s.FromLine != 6 || s.ToLine != 7 || a.FromLine != 8 || a.ToLine != 8 {
		t.Fatalf("after two lines above: set %d to %d, step %d to %d; want 6 to 7, and 8", s.FromLine, s.ToLine, a.FromLine, a.ToLine)
	}
}
