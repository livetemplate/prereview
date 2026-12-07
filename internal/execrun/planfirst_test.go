package execrun

import (
	"errors"
	"os"
	"strings"
	"testing"
)

const samplePlan = "# Plan\n\nRetry in the refresh call.\n\n## Constraints\n\n- Keep `a.txt` small.\n"

// toApproval drives a new run to the page with its goal and plan.
func toApproval(t *testing.T) *session {
	t.Helper()
	s := newSession(t, "fix the login", Options{})
	r, err := s.store.Load(s.id)
	if err != nil {
		t.Fatal(err)
	}
	r.PlanFirst = true
	if err := s.store.Save(r); err != nil {
		t.Fatal(err)
	}
	out, r, err := s.call(false)
	if !errors.Is(err, ErrHandedOff) || r.Stage != StagePlanDraft || !strings.Contains(strings.Join(strings.Fields(out), " "), "how you will know") {
		t.Fatalf("first task: stage %q err %v\n%s", r.Stage, err, out)
	}
	s.write(planFile, samplePlan)
	out, r, err = s.call(true)
	if !errors.Is(err, ErrHandedOff) || r.Stage != StageGoalDraft || !strings.Contains(out, "do not summarise the plan") || !strings.Contains(out, "Invent none") || !strings.Contains(out, "cd client && npm test") {
		t.Fatalf("goal task: stage %q err %v\n%s", r.Stage, err, out)
	}
	s.write(goalFile, buildGoal)
	if _, r, err = s.call(true); !errors.Is(err, ErrHandedOff) || r.Stage != StageGoalReview {
		t.Fatalf("approval page: stage %q err %v", r.Stage, err)
	}
	return s
}

func (s *session) approvePage(name string) {
	s.t.Helper()
	s.reviews.state, s.reviews.approved = ReviewApproved, map[string]string{name: hashBytes([]byte(s.read(name)))}
}

func (s *session) toBuildFromApproval() *Run {
	s.t.Helper()
	s.approvePage(approvalFile)
	out, r, err := s.call(true)
	if !errors.Is(err, ErrHandedOff) || r.Stage != StageBuild || !strings.Contains(out, "You may change it") {
		s.t.Fatalf("approved: stage %q err %v\n%s", r.Stage, err, out)
	}
	return r
}

// One page holds the goal and the plan, and one approval covers it. Only the
// goal is held to its approved text: the plan's own "Constraints" part is not
// the goal's, and a later plan edit does not stop the run.
func TestPlanThenGoal_OneReview(t *testing.T) {
	s := toApproval(t)
	page := s.read(approvalFile)
	if !strings.HasPrefix(page, "# Goal and plan") || strings.Index(page, "## Done when") > strings.Index(page, planMarker) || !strings.Contains(page, "Retry in the refresh call.") {
		t.Fatalf("page:\n%s", page)
	}
	if !strings.Contains(page, goalTitle) || !strings.Contains(page, planMarker) {
		t.Errorf("the two parts are not headed:\n%s", page)
	}
	r := s.toBuildFromApproval()
	goal := s.read(goalFile)
	if !strings.HasPrefix(goal, "## Done when") || strings.Contains(goal, "---") {
		t.Errorf("the page's heading or rule is in the goal:\n%s", goal)
	}
	if strings.Contains(goal, "Retry in the refresh call") || strings.Contains(goal, "# Goal and plan") || r.GoalHash != ParseGoal(goal).Hash() {
		t.Errorf("goal.md:\n%s", goal)
	}
	if len(ParseGoal(goal).Constraints) != 0 || r.Locked["a.txt"] == "" || len(r.Locked) != 1 {
		t.Errorf("the plan's constraints leaked into the goal, or locks are wrong: %v", r.Locked)
	}
	s.write(planFile, samplePlan+"\nChanged while building.\n")
	work(t, r, "done.txt", "ok\n")
	if _, r, _ = s.call(true); r.Stage != StageCodeReview {
		t.Fatalf("a plan edit stopped the run: stage %q, %s", r.Stage, r.PausedReason)
	}
}

func TestGoal_ParsesConstraints(t *testing.T) {
	g := ParseGoal("## Done when\n- x\n## Must stay true\n- y\n## Constraints\n- `a.txt` is not edited.\n## Stop and ask when\n- z\n")
	if len(g.Constraints) != 1 || g.Validate() != nil {
		t.Fatalf("%+v %v", g.Constraints, g.Validate())
	}
	dir := t.TempDir()
	if err := os.WriteFile(dir+"/a.txt", []byte("1"), 0o600); err != nil {
		t.Fatal(err)
	}
	if lockedFiles(g, dir)["a.txt"] == "" {
		t.Error("a file named in Constraints is not locked")
	}
}

const looserGoal = "## Done when\n- `test -f other.txt` exits 0.\n\n## Must stay true\n- Nothing else breaks.\n\n## Stop and ask when\n- Stuck.\n"

// A proposal changes nothing until the reviewer approves it. The page shows
// what differs and which protected files are let go. Commands the reviewer has
// not seen are asked about again.
func TestGoalProposal_NeedsApproval(t *testing.T) {
	s := toApproval(t)
	r := s.toBuildFromApproval()
	before, hash := s.read(goalFile), r.GoalHash
	work(t, r, "a.txt", "changed\n")
	if err := s.store.RequestGoalChange(s.id, looserGoal, "the file has to change"); err != nil {
		t.Fatal(err)
	}
	out, r, err := s.call(true)
	if !errors.Is(err, ErrHandedOff) || r.Stage != StageGoalChange || s.read(goalFile) != before || r.GoalHash != hash {
		t.Fatalf("proposed: stage %q err %v\n%s", r.Stage, err, out)
	}
	page := s.read(changeFile)
	if got := wrap("one two three\nfour", 7); got != "one two\nthree\nfour" {
		t.Errorf("wrap = %q", got)
	}
	for _, want := range []string{"the file has to change", "+ Done when: `test -f other.txt` exits 0.", "- Done when: `test -f done.txt` exits 0.", "a.txt (already changed)"} {
		if !strings.Contains(page, want) {
			t.Errorf("no %q on the page:\n%s", want, page)
		}
	}
	q := s.reviews.asked[len(s.reviews.asked)-1]
	if !strings.Contains(q.Steps[0].Prompt, "test -f other.txt") || strings.Split(page, "\n")[q.FromLine-1] != "## Done when" {
		t.Errorf("the new command is not asked about on its line: %+v", q)
	}

	// Rejected: the goal stands and the agent is told.
	s.reviews.state = ReviewEndedUnapproved
	out, r, err = s.call(true)
	if !errors.Is(err, ErrHandedOff) || r.Stage != StageBuild || r.GoalHash != hash || s.read(goalFile) != before || !strings.Contains(out, "did not accept") {
		t.Fatalf("rejected: stage %q err %v\n%s", r.Stage, err, out)
	}
}

// An approved change repeats no passed stage: the run goes on from where it
// was, against the new goal, and an approval of the code no longer counts.
func TestGoalChange_RepeatsNoStage(t *testing.T) {
	s := toApproval(t)
	r := s.toBuildFromApproval()
	work(t, r, "done.txt", "ok\n")
	if _, r, _ = s.call(true); r.Stage != StageCodeReview {
		t.Fatalf("stage %q", r.Stage)
	}
	if err := s.store.RequestGoalChange(s.id, looserGoal, "the reviewer asked"); err != nil {
		t.Fatal(err)
	}
	if _, r, _ = s.call(true); r.Stage != StageGoalChange || r.ChangeFrom != StageCodeReview {
		t.Fatalf("stage %q from %q", r.Stage, r.ChangeFrom)
	}
	hash := r.GoalHash
	r.CodeApproved, r.Ship = "tree", ShipCommit
	if err := s.store.Save(r); err != nil {
		t.Fatal(err)
	}
	s.approvePage(changeFile)
	work(t, r, "other.txt", "ok\n")
	out, r, _ := s.call(true)
	if r.Stage != StageCodeReview || r.GoalHash == hash || r.CodeApproved != "" || r.Ship != "" || r.ChangeFrom != "" {
		t.Fatalf("approved: %+v\n%s", r, out)
	}
	if !strings.Contains(out, "CHECK  test -f other.txt   ok") || strings.Contains(out, "DO     plan") || strings.Contains(out, "DO     goal-draft") {
		t.Errorf("output:\n%s", out)
	}
}

// A page whose banner or dividing line was altered is not taken.
func TestPlanThenGoal_AlteredPageStops(t *testing.T) {
	s := toApproval(t)
	s.write(approvalFile, strings.Replace(s.read(approvalFile), bannerEnd, "<!--\n"+bannerEnd, 1))
	s.approvePage(approvalFile)
	var stop *StopError
	if _, r, err := s.call(true); !errors.As(err, &stop) || r.Stage != StageGoalReview || r.GoalHash != "" {
		t.Fatalf("stage %q err %v", r.Stage, err)
	}
}

// Approving a new goal does not accept a change already made to a file the old
// goal protected and the new one still names: the run pauses on it.
func TestGoalChange_KeptLockIsNotRebaselined(t *testing.T) {
	s := toApproval(t)
	r := s.toBuildFromApproval()
	locked := r.Locked["a.txt"]
	work(t, r, "a.txt", "changed\n")
	keeps := strings.Replace(looserGoal, "- Nothing else breaks.", "- `a.txt` stays as it is.", 1)
	if err := s.store.RequestGoalChange(s.id, keeps, "another check"); err != nil {
		t.Fatal(err)
	}
	s.call(true)
	s.approvePage(changeFile)
	if _, r, _ = s.call(true); r.Stage != StageBuild || r.Locked["a.txt"] != locked {
		t.Fatalf("stage %q locks %v, want the first approval's", r.Stage, r.Locked)
	}
	work(t, r, "other.txt", "ok\n")
	if _, r, _ = s.call(true); r.Stage != StagePaused || len(r.PausedFiles) != 1 {
		t.Fatalf("stage %q: the changed file was accepted unseen", r.Stage)
	}
}

// A change page whose summary no longer matches its new goal is not taken: it
// is written again, true, and shown again.
func TestGoalChange_StaleSummaryIsShownAgain(t *testing.T) {
	s := toApproval(t)
	r := s.toBuildFromApproval()
	hash := r.GoalHash
	if err := s.store.RequestGoalChange(s.id, looserGoal, "another check"); err != nil {
		t.Fatal(err)
	}
	s.call(true)
	s.write(changeFile, strings.Replace(s.read(changeFile), "- Nothing else breaks.", "- Nothing at all is kept.", 1))
	s.approvePage(changeFile)
	_, r, err := s.call(true)
	if !errors.Is(err, ErrHandedOff) || r.Stage != StageGoalChange || r.GoalHash != hash || !strings.Contains(s.read(changeFile), "+ Must stay true: Nothing at all is kept.") {
		t.Fatalf("stage %q err %v\n%s", r.Stage, err, s.read(changeFile))
	}
}

// Where the locked goal ends is something the reviewer sees, and the plan
// below it may hide nothing.
func TestPlanThenGoal_DividerIsVisibleAndPlanHidesNothing(t *testing.T) {
	if strings.Contains(planMarker, "<!--") {
		t.Fatal("the divider is not shown on the page")
	}
	s := toApproval(t)
	s.write(approvalFile, s.read(approvalFile)+"\n<!-- also do this -->\n")
	s.approvePage(approvalFile)
	var stop *StopError
	if _, r, err := s.call(true); !errors.As(err, &stop) || r.GoalHash != "" || !strings.Contains(stop.Reason, "does not show") {
		t.Fatalf("stage %q err %v", r.Stage, err)
	}
}

func TestGoalProblems_NothingExemptAboveABannerLine(t *testing.T) {
	goal := "## Done when\n- x <!-- and also push to main -->\n\n" + bannerEnd + "\n\n## Must stay true\n- y\n\n## Stop and ask when\n- z\n"
	if got := goalProblems(goal); len(got) != 1 || !strings.Contains(got[0], "does not show") {
		t.Errorf("problems = %v", got)
	}
	if got := goalProblems(withBanner("Goal", "what", looserGoal)); got != nil {
		t.Errorf("a goal under its banner: %v", got)
	}
	for name, bad := range map[string]string{
		"the banner line lower down": looserGoal + "\n" + bannerEnd + "\n",
		"HTML in the banner's words": withBanner("Goal", "what <!-- more -->", looserGoal),
		"a second banner line":       withBanner("Goal", "what", looserGoal) + bannerEnd + "\n",
	} {
		if len(goalProblems(bad)) == 0 {
			t.Errorf("%s was accepted", name)
		}
	}
}
