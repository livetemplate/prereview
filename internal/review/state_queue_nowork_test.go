package review

import "testing"

// An answer to a NoWork set is read by the tool that asked. It must not sit
// in the queue as agent work nobody will ever mark done.
func TestQuestionQueueState_NoWorkIsNeverQueued(t *testing.T) {
	step := QuestionStep{ID: "run", Prompt: "Run them?", Options: []QuestionOption{{Label: "Run them"}, {Label: "Run nothing"}}}
	asked := QuestionSet{ID: "q1", File: "goal.md", Steps: []QuestionStep{step}}
	own := asked
	own.ID, own.NoWork = "q2", true
	s := PrereviewState{QuestionAnswers: map[string]QuestionAnswer{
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
