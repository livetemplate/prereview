package execrun

import (
	"strings"
	"testing"
)

// Each review's header names the next step its button takes. A pause has
// none: its answer moves the run on. A run of several repositories answers
// its commit questions first.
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
		h := HeaderFor(&Run{Stage: stage, PlanFirst: true})
		if h.Approve != want {
			t.Errorf("%s: next step %q", stage, h.Approve)
		}
	}
	if h := HeaderFor(&Run{Stage: StageGoalReview}); h.Approve != "Accept the goal" {
		t.Errorf("a goal with no plan: %q", h.Approve)
	}
	multi := &Run{Stage: StageCodeReview, RepoState: RepoState{Name: "app"}, More: []*RepoState{{Name: "client"}}}
	if h := HeaderFor(multi); h.Approve != "Commit" || !strings.Contains(h.Note, "Answer the commit question first") {
		t.Errorf("a run of several repositories: %+v", h)
	}
	if h := HeaderFor(&Run{Stage: StageCodeReview, BriefNote: "1 marked card still to answer."}); !strings.HasPrefix(h.Note, "1 marked card") {
		t.Errorf("the brief's note is lost: %q", h.Note)
	}
}
