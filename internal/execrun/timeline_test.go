package execrun

import (
	"strings"
	"testing"
)

// Each review's header names the next step its button takes. A pause has
// none: its answer moves the run on. A run of several repositories, or one
// from before milestone 6, answers its commit question first.
func TestHeaderFor_Actions(t *testing.T) {
	for stage, want := range map[Stage]string{
		StageGoalReview: "Start building",
		StagePlanReview: "Start building",
		StageCodeReview: "Commit",
		StagePushReview: "Push",
		StageGoalChange: "Use the new goal",
		StageMerge:      "Merge",
		StagePaused:     "",
	} {
		h := HeaderFor(&Run{Stage: stage, M6: true, PlanFirst: true})
		if h.Approve != want {
			t.Errorf("%s: next step %q", stage, h.Approve)
		}
	}
	if h := HeaderFor(&Run{Stage: StageGoalReview, M6: true}); h.Approve != "Accept the goal" {
		t.Errorf("a goal with no plan: %q", h.Approve)
	}
	multi := &Run{Stage: StageCodeReview, M6: true, RepoState: RepoState{Name: "app"}, More: []*RepoState{{Name: "client"}}}
	for _, r := range []*Run{multi, {Stage: StageCodeReview}} {
		if h := HeaderFor(r); h.Approve != "Commit" || !strings.Contains(h.Note, "Answer the commit question first") {
			t.Errorf("a run that asks the commit question: %+v", h)
		}
	}
	if h := HeaderFor(&Run{Stage: StageCodeReview, M6: true, BriefNote: "1 marked card still to answer."}); !strings.HasPrefix(h.Note, "1 marked card") {
		t.Errorf("the brief's note is lost: %q", h.Note)
	}
}
