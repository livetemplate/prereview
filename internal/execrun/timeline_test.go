package execrun

import "testing"

// Each review's header names the next step its button takes. A pause has
// none: its answer moves the run on. A run of several repositories commits
// them all with the one button.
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
	if h := HeaderFor(multi); h.Approve != "Commit" {
		t.Errorf("a run of several repositories: %+v", h)
	}
}
