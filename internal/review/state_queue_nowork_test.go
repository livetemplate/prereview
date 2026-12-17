package review

import "testing"

// An answer to a NoWork set is read by the tool that asked. It must not sit
// in the queue as agent work nobody will ever mark done.
func TestQuestionQueueState_NoWorkIsNeverQueued(t *testing.T) {
	step := QuestionStep{ID: "run", Prompt: "Run them?", Options: []QuestionOption{{Label: "Run them"}, {Label: "Run nothing"}}}
	asked := QuestionSet{ID: "q1", File: "goal.md", Steps: []QuestionStep{step}}
	own := asked
	own.ID, own.NoWork = "q2", true
	s := HandcarState{QuestionAnswers: map[string]QuestionAnswer{
		questionAnswerKey("q1", "run"): {SetID: "q1", StepID: "run", Picked: []int{0}, Sent: true},
		questionAnswerKey("q2", "run"): {SetID: "q2", StepID: "run", Picked: []int{0}, Sent: true},
	}}
	if got := s.questionQueueState(asked); got != queueQueued {
		t.Fatalf("an agent's answered question: state %q, want %q", got, queueQueued)
	}
	if got := s.questionQueueState(own); got != "" {
		t.Fatalf("a NoWork answered question: state %q, want none", got)
	}
}

// The reviewer can change a sent answer until something has used it. The
// agent's done mark says so only for a set the agent acts on.
func TestQuestionChangeable(t *testing.T) {
	for name, tc := range map[string]struct {
		set            QuestionSet
		done, resolved bool
		want           bool
	}{
		"the agent's":               {want: true},
		"the agent's, done":         {done: true},
		"read at approval, done":    {set: QuestionSet{NoWork: true}, done: true, want: true},
		"read at approval, closed":  {set: QuestionSet{NoWork: true}, resolved: true},
		"used at once":              {set: QuestionSet{NoWork: true, Once: true}, want: true},
		"used at once, then marked": {set: QuestionSet{NoWork: true, Once: true}, done: true},
	} {
		tc.set.ID = "q1"
		s := HandcarState{QuestionsDone: map[string]bool{"q1": tc.done}, QuestionStatus: map[string]QuestionStatus{"q1": {SetID: "q1", Resolved: tc.resolved}}}
		if got := s.questionChangeable(tc.set); got != tc.want {
			t.Errorf("%s: changeable = %v, want %v", name, got, tc.want)
		}
	}
}
