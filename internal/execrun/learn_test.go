package execrun

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/livetemplate/prereview/internal/library"
)

// After each approval the next task is learning from that review, and once it
// is done the run goes on with the stage's own task, not taking it as done.
func TestLearn_EveryApprovalQueuesAndHandsOut(t *testing.T) {
	s := toGoalReview(t, Options{})
	s.lib = t.TempDir()
	s.approve()
	out, r, err := s.call(true)
	if !errors.Is(err, ErrHandedOff) || r.Stage != StagePlanDraft || len(r.ToLearn) != 1 || r.ToLearn[0].Job == "" || !r.ToLearn[0].Handed {
		t.Fatalf("after the approval: stage %q to-learn %+v err %v\n%s", r.Stage, r.ToLearn, err, out)
	}
	if !strings.Contains(out, "DO     learn from the review you approved") || !strings.Contains(out, "prereview learn propose --job "+r.ToLearn[0].Job) || strings.Contains(out, "DO     plan-draft") {
		t.Errorf("the learning task is not what was handed out:\n%s", out)
	}
	if j, ok := library.JobByID(s.lib, r.ToLearn[0].Job); !ok || j.Op != library.JobClaimed || !slices.Contains(j.Stores, r.ToLearn[0].Store) {
		t.Errorf("job = %+v %v", j, ok)
	}

	// The agent does the job and says so: the plan draft is handed out, as a
	// task of its own.
	if err := library.FinishJob(s.lib, r.ToLearn[0].Job); err != nil {
		t.Fatal(err)
	}
	out, r, err = s.call(true)
	if !errors.Is(err, ErrHandedOff) || r.Stage != StagePlanDraft || len(r.ToLearn) != 0 || !strings.Contains(out, "DO     plan-draft") || strings.Contains(out, "There is no plan at") {
		t.Fatalf("after learning: stage %q to-learn %+v err %v\n%s", r.Stage, r.ToLearn, err, out)
	}
	if !slices.ContainsFunc(s.store.Timeline(s.id), func(e Entry) bool { return e.Note == "Learned from your review at goal-review." }) {
		t.Errorf("the timeline does not say it learned: %+v", s.store.Timeline(s.id))
	}
}

// A learning task that does not finish is handed out once more, then noted,
// and the run goes on: learning never stops a run.
func TestLearn_UnfinishedGoesOn(t *testing.T) {
	s := toGoalReview(t, Options{})
	s.lib = t.TempDir()
	s.approve()
	s.call(true)
	out, r, _ := s.call(true) // said done, but the job is not
	if r.ToLearn[0].Tries != 2 || !strings.Contains(out, "DO     learn from the review you approved") {
		t.Fatalf("second try: %+v\n%s", r.ToLearn, out)
	}
	out, r, err := s.call(true)
	if !errors.Is(err, ErrHandedOff) || len(r.ToLearn) != 0 || !strings.Contains(out, "DO     plan-draft") {
		t.Fatalf("after two tries: to-learn %+v err %v\n%s", r.ToLearn, err, out)
	}
	if !slices.ContainsFunc(s.store.Timeline(s.id), func(e Entry) bool { return strings.Contains(e.Note, "did not finish; the run went on") }) {
		t.Errorf("the timeline does not say: %+v", s.store.Timeline(s.id))
	}
}

// A job the review server already queued is the one taken; a job another
// learner holds is left to it.
func TestLearn_TakesTheReviewsOwnJob(t *testing.T) {
	s := toGoalReview(t, Options{})
	s.lib = t.TempDir()
	r, _ := s.store.Load(s.id)
	queued, _, err := library.QueueJob(s.lib, library.Job{Stores: []string{r.ReviewStore}}, false)
	if err != nil {
		t.Fatal(err)
	}
	s.approve()
	if _, r, _ = s.call(true); len(r.ToLearn) != 1 || r.ToLearn[0].Job != queued.ID || len(library.OpenJobs(s.lib)) != 1 {
		t.Fatalf("to-learn %+v, open jobs %d, want the queued %s", r.ToLearn, len(library.OpenJobs(s.lib)), queued.ID)
	}

	other := toGoalReview(t, Options{})
	other.lib = t.TempDir()
	r, _ = other.store.Load(other.id)
	held, _, _ := library.QueueJob(other.lib, library.Job{Stores: []string{r.ReviewStore}}, false)
	if _, ok, err := library.ClaimJobByID(other.lib, held.ID); !ok || err != nil {
		t.Fatal(ok, err)
	}
	other.approve()
	if out, r, _ := other.call(true); len(r.ToLearn) != 0 || !strings.Contains(out, "DO     plan-draft") {
		t.Fatalf("a held job: to-learn %+v\n%s", r.ToLearn, out)
	}
}

// A run saved before this version learns nothing.
func TestLearn_SavedRunIsAskedNothingNew(t *testing.T) {
	s := toGoalReview(t, Options{})
	s.lib = t.TempDir()
	r, _ := s.store.Load(s.id)
	r.M3 = false
	if err := s.store.Save(r); err != nil {
		t.Fatal(err)
	}
	s.approve()
	if out, r, _ := s.call(true); len(r.ToLearn) != 0 || !strings.Contains(out, "DO     plan-draft") || len(library.OpenJobs(s.lib)) != 0 {
		t.Fatalf("to-learn %+v\n%s", r.ToLearn, out)
	}
}

// Headless, the learning task can read and run the learn commands, nothing
// else; it never gets the work's permission mode.
func TestLearn_HeadlessIsReadOnly(t *testing.T) {
	args := strings.Join(Claude{}.Args(Task{Kind: TaskLearn, Library: "/lib", Store: "/store", Text: "x"}, "task.md"), " ")
	for _, want := range []string{"--permission-mode dontAsk", "--tools Bash,Read,Grep,Glob", "--add-dir /lib", "--add-dir /store",
		"Read(//store/**)", "Read(//lib/**)", "Grep(//lib/**)", "Bash(prereview learn propose:*)", "Bash(prereview learn finish:*)"} {
		if !strings.Contains(args, want) {
			t.Errorf("no %q in %s", want, args)
		}
	}
	for _, bad := range []string{"auto", "Edit", "Write", "bypassPermissions", "Bash(prereview:*)"} {
		if strings.Contains(args, bad) {
			t.Errorf("%q in %s", bad, args)
		}
	}
	// No read rule without a path: that would reach any file.
	for _, a := range strings.Fields(args) {
		if a == "Read" || a == "Grep" || a == "Glob" {
			t.Errorf("a bare %q rule in %s", a, args)
		}
	}
}

// Each draft gets the skills for its own kind, never another's.
func TestLearn_DraftsLoadTheirKind(t *testing.T) {
	lib := t.TempDir()
	for _, l := range []library.Learning{
		{Text: "Keep a goal to five lines.", Scope: library.GoalText.Scope, Status: library.StatusAccepted},
		{Text: "List the repositories first.", Scope: library.PlanText.Scope, Status: library.StatusAccepted},
	} {
		l.ID = library.NewID()
		if err := library.Append(filepath.Join(lib, library.LearningsFile), l); err != nil {
			t.Fatal(err)
		}
	}
	d := Deps{Library: lib}
	goal, plan, pr := d.skillsFor(goalFile), d.skillsFor(planFile), d.skillsFor(prFile)
	if !strings.Contains(goal, "goals") || strings.Contains(goal, "plans") {
		t.Errorf("goal skills = %q", goal)
	}
	if !strings.Contains(plan, "plans") || strings.Contains(plan, "goals") {
		t.Errorf("plan skills = %q", plan)
	}
	if strings.Contains(pr, "goals") || strings.Contains(pr, "plans") {
		t.Errorf("pull request skills = %q", pr)
	}
	if (Deps{}).skillsFor(goalFile) != "" {
		t.Error("no library still names skills")
	}
}

// A draft the reviewer's checks find something in goes back once with the
// findings; the second time, it goes on and the review's banner shows them.
func TestDraft_ChecksSendBack(t *testing.T) {
	s := newSession(t, "retry the login once", Options{})
	var checked []string
	s.check = func(name, text string) []string {
		checked = append(checked, name)
		if strings.Contains(text, "simply") {
			return []string{name + ":3:1: warning: Cut 'simply'. (No filler)"}
		}
		return nil
	}
	s.call(false)
	s.write(goalFile, strings.Replace(sampleGoal, "## Done when\n", "## Done when\n\n- It simply works.\n", 1))
	out, r, _ := s.call(true)
	if r.Stage != StageGoalDraft || !strings.Contains(out, "prereview found this in goal.md") || !strings.Contains(out, "Cut 'simply'.") {
		t.Fatalf("first draft: stage %q\n%s", r.Stage, out)
	}
	out, r, err := s.call(true) // the same draft again
	if !errors.Is(err, ErrHandedOff) || r.Stage != StageGoalReview {
		t.Fatalf("second draft: stage %q err %v\n%s", r.Stage, err, out)
	}
	if goal := s.read(goalFile); !strings.Contains(goal, "Your checks still find: `goal.md:3:1: warning: Cut 'simply'. (No filler)`.") {
		t.Errorf("the banner does not show what is left:\n%s", goal)
	}
	if !slices.Contains(checked, goalFile) {
		t.Errorf("checked %v", checked)
	}
	// A clean draft carries nothing.
	clean := newSession(t, "retry the login once", Options{})
	clean.check = s.check
	clean.call(false)
	clean.write(goalFile, sampleGoal)
	if _, r, _ := clean.call(true); r.Stage != StageGoalReview || strings.Contains(clean.read(goalFile), "still find") || len(r.SentBack) != 0 {
		t.Fatalf("clean: stage %q sent back %v", r.Stage, r.SentBack)
	}
}

// A learn task runs between stages; its progress names it, not the stage the
// run is at.
func TestLearn_ProgressNamesIt(t *testing.T) {
	bin, _ := fakeClaude(t, claudeOK)
	var out strings.Builder
	c := Claude{Bin: bin, Out: &out}
	store := t.TempDir()
	if err := c.Do(context.Background(), Task{Kind: TaskLearn, Stage: StageBuild, Text: "x", Store: store, Dir: store, RunDir: t.TempDir()}); err != nil {
		t.Fatal(err)
	}
	if s := out.String(); !strings.Contains(s, "AGENT  learn   started (the review's comments)") || !strings.Contains(s, "AGENT  learn   finished") || strings.Contains(s, "build") {
		t.Errorf("progress:\n%s", s)
	}
}
