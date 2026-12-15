package review

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// withdrawStore is a store dir with csvPath inside; lines are appended to name.
func withdrawStore(t *testing.T) (dir, csvPath string) {
	t.Helper()
	dir = filepath.Join(t.TempDir(), ".handcar")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	return dir, filepath.Join(dir, CommentsFileName)
}

func appendLine(t *testing.T, path string, v any) {
	t.Helper()
	if err := AppendJSONL(path, v); err != nil {
		t.Fatal(err)
	}
}

func TestWithdrawn_RevisionRevives(t *testing.T) {
	_, csvPath := withdrawStore(t)
	sg := Suggestion{ID: "s1", File: "f", FromLine: 1, ToLine: 1, OriginalText: "a", ProposedText: "b"}
	appendLine(t, SuggestionPath(csvPath), sg)
	appendLine(t, WithdrawnPath(csvPath), Withdrawal{ID: "s1", Kind: TargetSuggestion, Reason: "gone", Fingerprint: suggestionFingerprint(sg)})
	if got := LoadSuggestions(csvPath)[0].Withdrawn; got != "gone" {
		t.Fatalf("withdrawn = %q, want gone", got)
	}
	// The same content re-appended stays withdrawn: nothing new was proposed.
	appendLine(t, SuggestionPath(csvPath), sg)
	if got := LoadSuggestions(csvPath)[0].Withdrawn; got != "gone" {
		t.Errorf("an identical re-submit revived it: %q", got)
	}
	// New content under the same id is a revision: it comes back.
	sg.ProposedText = "c"
	appendLine(t, SuggestionPath(csvPath), sg)
	if got := LoadSuggestions(csvPath)[0].Withdrawn; got != "" {
		t.Errorf("a revision should bring it back, still withdrawn: %q", got)
	}
}

func TestStream_WithdrawnLeavesSnapshot(t *testing.T) {
	sugs := []Suggestion{{ID: "s1", Withdrawn: "r"}, {ID: "s2"}}
	decided := map[string]SuggestionDecision{"s1": {SuggestionID: "s1", Verdict: verdictAccept}, "s2": {SuggestionID: "s2", Verdict: verdictAccept}}
	got := actionableDecisions(sugs, decided, nil, nil)
	if len(got) != 1 || got[0].ID != "s2" {
		t.Errorf("suggestions = %+v, want only s2", got)
	}

	step := QuestionStep{ID: "s", Prompt: "p", Options: []QuestionOption{{Label: "A"}, {Label: "B"}}}
	sets := []QuestionSet{{ID: "q1", Steps: []QuestionStep{step}, Withdrawn: "r"}, {ID: "q2", Steps: []QuestionStep{step}}}
	answers := map[string]QuestionAnswer{
		questionAnswerKey("q1", "s"): {SetID: "q1", StepID: "s", Picked: []int{0}, Sent: true},
		questionAnswerKey("q2", "s"): {SetID: "q2", StepID: "s", Picked: []int{0}, Sent: true},
	}
	qs := actionableQuestions(sets, answers, nil, nil, nil)
	if len(qs) != 1 || qs[0].ID != "q2" {
		t.Errorf("questions = %+v, want only q2", qs)
	}

	st := HandcarState{Quizzes: []Quiz{{ID: "qz", File: "f", Questions: []Question{
		{ID: "a", Options: []string{"x", "y"}, Withdrawn: "r"},
		{ID: "b", Options: []string{"x", "y"}},
	}}}, QuizAnswers: map[string]QuizAnswer{answerKey("qz", "a"): {Choice: 0}, answerKey("qz", "b"): {Choice: 1}}}
	res := st.QuizResults()
	if len(res) != 1 || res[0].Total != 1 || len(res[0].Answers) != 1 || res[0].Answers[0].Question != "b" {
		t.Errorf("quizzes = %+v, want only question b", res)
	}
	if total, _, _ := st.quizTally(); total != 1 {
		t.Errorf("quiz tally total = %d, want 1: a withdrawn question doesn't count", total)
	}
}

func TestStream_FilesChangedOutdated(t *testing.T) {
	repo := t.TempDir()
	dir := filepath.Join(repo, ".handcar")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	csvPath := filepath.Join(dir, CommentsFileName)
	write := func(name, body string) {
		if err := os.WriteFile(filepath.Join(repo, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("f", "one\ntwo\nthree\n")
	write("g", "keep\n")
	appendLine(t, SuggestionPath(csvPath), Suggestion{ID: "s-gone", File: "f", FromLine: 2, ToLine: 2, OriginalText: "two", ProposedText: "2"})
	appendLine(t, SuggestionPath(csvPath), Suggestion{ID: "s-here", File: "f", FromLine: 1, ToLine: 1, OriginalText: "one", ProposedText: "1"})
	appendLine(t, SuggestionPath(csvPath), Suggestion{ID: "s-other", File: "g", FromLine: 1, ToLine: 1, OriginalText: "nope", ProposedText: "x"})
	appendLine(t, ExplainPath(csvPath), Explanation{ID: "ex", Steps: []Step{{ID: "st", Title: "t", Anchors: []Anchor{{File: "f", Kind: AnchorKindLine, FromLine: 3, ToLine: 3, Side: "new"}}}}})
	// The server captured the step's text when it first placed it.
	rec := map[string]*agentAnchor{walkAnchorKey("ex", "step", 0, 0): {File: "f", Side: "new", Src: [2]int{3, 3}, Cur: [2]int{3, 3}, Status: anchorOK,
		Anchor: captureAnchorLines([]string{"one", "two", "three"}, 3, 3)}}
	b, _ := json.Marshal(rec)
	if err := os.WriteFile(filepath.Join(dir, agentAnchorsFile), b, 0o644); err != nil {
		t.Fatal(err)
	}

	write("f", "one\n") // "two" and "three" are cut
	got := OutdatedItemIDs(csvPath, repo, []string{"f"})
	slices.Sort(got)
	if want := []string{"ex:st", "s-gone"}; !slices.Equal(got, want) {
		t.Errorf("outdated = %v, want %v (s-other is outdated but in a file that didn't change)", got, want)
	}

	// Withdrawn items are not reported again.
	appendLine(t, WithdrawnPath(csvPath), Withdrawal{ID: "s-gone", Reason: "cut"})
	if got := OutdatedItemIDs(csvPath, repo, []string{"f"}); !slices.Equal(got, []string{"ex:st"}) {
		t.Errorf("after withdrawing s-gone, outdated = %v", got)
	}
}

func TestWithdrawn_WalkSkipsWithdrawnSteps(t *testing.T) {
	st := HandcarState{Explanations: []Explanation{{ID: "ex", Steps: []Step{{ID: "a", Title: "A"}, {ID: "b", Title: "B", Withdrawn: "r"}}}}}
	if got := st.walkSteps(); len(got) != 1 || got[0].ID != "a" {
		t.Errorf("walkSteps = %+v, want only a", got)
	}
	if len(st.Explanations[0].Steps) != 2 {
		t.Error("walkSteps must not change the explanation's own steps")
	}
	st.Explanations[0].Withdrawn = "r"
	if got := st.walkSteps(); got != nil {
		t.Errorf("a withdrawn walkthrough has no steps to walk, got %+v", got)
	}
}

// TestNextStep_HoldAndBlock: the next step's button is held back while the
// agent's questions wait on the reviewer, and shown disabled while the agent
// works or owes the reviewer something they sent.
func TestNextStep_HoldAndBlock(t *testing.T) {
	step := QuestionStep{ID: "s", Prompt: "p", Options: []QuestionOption{{Label: "A"}, {Label: "B"}}}
	st := HandcarState{AgentMode: true, NextStep: "Commit", QuestionSets: []QuestionSet{{ID: "q1", File: "f", Steps: []QuestionStep{step}}}}
	if got := st.NextStepHold(); got != "Answer the open question to go on" {
		t.Errorf("hold = %q", got)
	}
	// Sent: the agent owes the answer's work, so the button is shown but off.
	st.QuestionAnswers = map[string]QuestionAnswer{questionAnswerKey("q1", "s"): {SetID: "q1", StepID: "s", Picked: []int{0}, Sent: true}}
	if got, block := st.NextStepHold(), st.NextStepBlock(); got != "" || block != "Waiting on the agent" {
		t.Errorf("after sending: hold %q block %q", got, block)
	}
	st.QuestionsDone = map[string]bool{"q1": true}
	if block := st.NextStepBlock(); block != "" {
		t.Errorf("after the agent's done: block %q", block)
	}
	st.LLMState = LLMStateWorking
	if block := st.NextStepBlock(); block != "The agent is working" {
		t.Errorf("while working: block %q", block)
	}
}

// TestNextStep_SetupQuestionsDontHold: a question the asking tool reads for
// itself (exec's setup questions) can be left unanswered, so it asks first
// instead of holding the button.
func TestNextStep_SetupQuestionsDontHold(t *testing.T) {
	step := QuestionStep{ID: "s", Prompt: "p", Options: []QuestionOption{{Label: "A"}, {Label: "B"}}}
	st := HandcarState{AgentMode: true, NextStep: "Start building", QuestionSets: []QuestionSet{{ID: "exec-checks-1", File: "goal.md", NoWork: true, Steps: []QuestionStep{step}}}}
	if got := st.NextStepHold(); got != "" {
		t.Errorf("a setup question holds the button: %q", got)
	}
	if got := st.NextStepWaitText(); got != "1 unanswered question" {
		t.Errorf("wait text = %q, want the setup question asked about first", got)
	}
}
