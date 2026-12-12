package execrun

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// buildGoal has one command that passes once the work is done, and protects a
// file of the repository.
const buildGoal = "## Done when\n" +
	"- `test -f done.txt` exits 0.\n" +
	"- The login retries once.\n\n" +
	"## Must stay true\n" +
	"- `a.txt` stays as it is, and so does `auth/` and `TestLogin`.\n"

// toBuild takes a session to the point where the build has been handed out.
func toBuild(t *testing.T, goal string) (*session, *Run) {
	t.Helper()
	s := newSession(t, "fix the login", Options{NoPlan: true})
	s.call(false)
	s.write(goalFile, goal)
	s.call(true)
	s.approve()
	out, r, err := s.call(true)
	if !errors.Is(err, ErrHandedOff) || r.Stage != StageBuild || !strings.Contains(out, "DO     build") {
		t.Fatalf("stage %q err %v\n%s", r.Stage, err, out)
	}
	return s, r
}

func work(t *testing.T, r *Run, name, text string) {
	t.Helper()
	path := filepath.Join(r.Worktree, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// The build task names the worktree, the goal, the commands that will be run,
// and how to stop.
func TestBuild_Task(t *testing.T) {
	s, r := toBuild(t, buildGoal)
	out, _, _ := s.call(false)
	for _, want := range []string{r.Worktree, filepath.Join(s.store.Dir(s.id), goalFile), "test -f done.txt", "prereview exec pause " + s.id + ` --reason`} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, planFile) {
		t.Errorf("a --no-plan build names a plan:\n%s", out)
	}
	// The agent stops when the goal is in its way, and notes its own decisions
	// for the reviewer instead of settling them.
	for _, want := range []string{"do not design around it", filepath.Join(s.store.Dir(s.id), decisionsFile), "They rule on"} {
		if !strings.Contains(strings.Join(strings.Fields(out), " "), want) {
			t.Errorf("the build task has no %q:\n%s", want, out)
		}
	}
	// Only the file the goal names is locked: not the folder, not the test's name.
	if len(r.Locked) != 1 || r.Locked["a.txt"] == "" {
		t.Errorf("locked = %v", r.Locked)
	}
}

// TestBuild_ChecksDecide: the agent says it is done and a check fails. The
// work goes back to it once with the real output; a second failure pauses the
// run for the reviewer. A passing check moves the run on.
func TestBuild_ChecksDecide(t *testing.T) {
	s, _ := toBuild(t, buildGoal)

	out, r, err := s.call(true) // "done", with no done.txt
	if !errors.Is(err, ErrHandedOff) || r.Stage != StageBuild || r.SendBacks != 1 || r.GoalRuns != 1 {
		t.Fatalf("first failure: %+v err %v", r, err)
	}
	for _, want := range []string{"CHECK  test -f done.txt   FAILED", "DO     build", "The last attempt was not accepted", "`test -f done.txt` failed"} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in:\n%s", want, out)
		}
	}

	out, r, err = s.call(true) // "done" again, still failing
	if !errors.Is(err, ErrHandedOff) || r.Stage != StagePaused || r.PausedAt != StageCheck || !strings.Contains(r.PausedReason, "the checks still fail") {
		t.Fatalf("second failure: %+v err %v", r, err)
	}
	if !strings.Contains(out, "DO     paused") || !strings.Contains(s.reviews.asked[len(s.reviews.asked)-1].Steps[0].Prompt, "the checks still fail") {
		t.Errorf("the pause was not put to the reviewer:\n%s", out)
	}
	// The paused review shows the work against the commit the run started from.
	if base := s.reviews.bases[len(s.reviews.bases)-1]; base == "" || base != r.Base {
		t.Errorf("paused review base = %q, want %q", base, r.Base)
	}

	// A run whose check passes goes on to the code review.
	s, r = toBuild(t, buildGoal)
	work(t, r, "done.txt", "ok\n")
	out, r, err = s.call(true)
	if r.Stage != StageCodeReview || r.SendBacks != 0 || !strings.Contains(out, "CHECK  test -f done.txt   ok") {
		t.Fatalf("passing check: stage %q err %v\n%s", r.Stage, err, out)
	}
}

// One failure then a pass: the send-back count starts again for the next round.
func TestBuild_SendBackThenPass(t *testing.T) {
	s, r := toBuild(t, buildGoal)
	s.call(true)
	work(t, r, "done.txt", "ok\n")
	if _, r, _ = s.call(true); r.Stage != StageCodeReview || r.SendBacks != 0 || r.GoalRuns != 2 {
		t.Fatalf("stage %q send-backs %d goal runs %d", r.Stage, r.SendBacks, r.GoalRuns)
	}
}

// With "Run nothing" no command runs, and the work goes to the reviewer.
func TestBuild_RunNothingRunsNothing(t *testing.T) {
	s := newSession(t, "fix the login", Options{NoPlan: true})
	s.call(false)
	s.write(goalFile, buildGoal)
	s.call(true)
	s.approve()
	s.reviews.picked = []string{runNothing}
	s.call(true)
	out, r, _ := s.call(true)
	if r.Stage != StageCodeReview || strings.Contains(out, "CHECK") {
		t.Fatalf("stage %q\n%s", r.Stage, out)
	}
}

// TestBuild_PauseCarriesTheReason: the agent's reason reaches the reviewer,
// and their answer names what follows.
func TestBuild_PauseCarriesTheReason(t *testing.T) {
	pause := func(t *testing.T) (*session, string) {
		t.Helper()
		s, _ := toBuild(t, buildGoal)
		if err := s.store.RequestPause(s.id, "the staging database needs a password"); err != nil {
			t.Fatal(err)
		}
		out, r, err := s.call(true) // the agent's turn at the build ends
		if !errors.Is(err, ErrHandedOff) || r.Stage != StagePaused || r.PausedAt != StageBuild || r.GoalRuns != 1 {
			t.Fatalf("paused: %+v err %v", r, err)
		}
		return s, out
	}

	s, out := pause(t)
	q := s.reviews.asked[len(s.reviews.asked)-1]
	if !strings.Contains(out, "the staging database needs a password") || !strings.Contains(q.Steps[0].Prompt, "the staging database needs a password") || len(q.Steps[0].Options) != 3 {
		t.Fatalf("reason not carried:\n%s\n%+v", out, q)
	}
	// Still open, then ended with no answer: the run stays paused.
	var stop *StopError
	if _, r, err := s.call(true); !errors.As(err, &stop) || r.Stage != StagePaused {
		t.Fatalf("open: stage %q err %v", r.Stage, err)
	}
	s.reviews.state = ReviewEndedUnapproved
	if _, r, err := s.call(true); !errors.As(err, &stop) || r.Stage != StagePaused || !strings.Contains(stop.Reason, "without saying") {
		t.Fatalf("no answer: stage %q err %v", r.Stage, err)
	}

	// Carry on: the build is handed out again, with what they wrote.
	s.reviews.picked, s.reviews.typed = []string{giveInstructions}, "the password is in the vault under db/staging"
	out, r, err := s.call(true)
	if !errors.Is(err, ErrHandedOff) || r.Stage != StageBuild || r.PausedReason != "" {
		t.Fatalf("instructions: %+v err %v", r, err)
	}
	if !strings.Contains(out, "DO     build") || !strings.Contains(out, "the password is in the vault under db/staging") || !strings.Contains(out, "the staging database needs a password") {
		t.Errorf("the build task does not carry the instructions:\n%s", out)
	}

	// The answer alone decides: with the review still open, the run moves on
	// and the review's server is stopped.
	s, _ = pause(t)
	s.reviews.picked = []string{giveInstructions}
	_, r, err = s.call(true)
	if !errors.Is(err, ErrHandedOff) || r.Stage != StageBuild {
		t.Fatalf("an answer on an open review: stage %q err %v", r.Stage, err)
	}
	// The reviewer is told on the card, and the page stays up to show it.
	if len(s.reviews.acks) != 1 || !strings.Contains(s.reviews.acks[0], "Your answer is in.") || !strings.Contains(s.reviews.acks[0], "carrying on") || slices.Contains(s.stopped, r.ReviewStore) {
		t.Fatalf("acknowledged %v, stopped %v", s.reviews.acks, s.stopped)
	}

	// Change the goal: the goal is no longer approved and goes back to review.
	s, _ = pause(t)
	s.reviews.state, s.reviews.picked = ReviewEndedUnapproved, []string{changeGoal}
	// The goal alone is put to them; what they approved stands until they
	// approve another.
	if _, r, _ := s.call(true); r.Stage != StageGoalChange || r.GoalHash == "" || r.ChangeFrom != StagePaused {
		t.Fatalf("change the goal: %+v", r)
	}

	// Abandon: the run closes, and the worktree stays.
	s, _ = pause(t)
	s.reviews.state, s.reviews.picked = ReviewEndedUnapproved, []string{abandonRun}
	_, r, err = s.call(true)
	if err != nil || r.Stage != StageAbandoned {
		t.Fatalf("abandon: stage %q err %v", r.Stage, err)
	}
	if _, err := os.Stat(r.Worktree); err != nil {
		t.Errorf("the worktree is gone: %v", err)
	}
}

// Only the build can be paused by the agent.
func TestRequestPause_OnlyAtBuild(t *testing.T) {
	s := toGoalReview(t, Options{})
	if err := s.store.RequestPause(s.id, "why"); err == nil || !strings.Contains(err.Error(), "only the build") {
		t.Errorf("err = %v", err)
	}
}

// TestGoalLock_ChangedTestFilePauses: a file the goal says must stay as it is
// was changed, or deleted, or the goal itself was: the run pauses, whatever
// the checks would say.
func TestGoalLock_ChangedTestFilePauses(t *testing.T) {
	for name, tc := range map[string]struct {
		change func(*session, *Run)
		want   string
	}{
		"protected file edited":  {func(_ *session, r *Run) { work(t, r, "a.txt", "changed\n") }, "they changed: a.txt"},
		"protected file deleted": {func(_ *session, r *Run) { os.Remove(filepath.Join(r.Worktree, "a.txt")) }, "they changed: a.txt"},
		"goal edited":            {func(s *session, _ *Run) { s.write(goalFile, strings.Replace(buildGoal, "test -f done.txt", "true", 1)) }, "goal was changed after you approved it"},
	} {
		s, r := toBuild(t, buildGoal)
		work(t, r, "done.txt", "ok\n") // the check itself would pass
		tc.change(s, r)
		out, r, _ := s.call(true)
		if r.Stage != StagePaused || !strings.Contains(r.PausedReason, tc.want) || strings.Contains(out, "CHECK") {
			t.Errorf("%s: stage %q reason %q\n%s", name, r.Stage, r.PausedReason, out)
		}
	}
}

func TestRunCheck_OutputTail(t *testing.T) {
	out, err := runCheck(t.Context(), t.TempDir(), "echo first; echo last; exit 3", time.Minute, nil)
	if err == nil || !strings.Contains(out, "last") {
		t.Errorf("out %q err %v", out, err)
	}
	if out, err := runCheck(t.Context(), t.TempDir(), "echo fine", time.Minute, nil); err != nil || out != "fine" {
		t.Errorf("out %q err %v", out, err)
	}
}

// Every failing command is reported in the one send-back, not only the first.
func TestBuild_AllFailuresSentBackTogether(t *testing.T) {
	goal := "## Done when\n- `test -f one.txt` exits 0.\n- `test -f two.txt` exits 0.\n- `true` exits 0.\n\n## Must stay true\n- Nothing else changes.\n"
	s, _ := toBuild(t, goal)
	out, r, _ := s.call(true)
	if r.Stage != StageBuild || r.SendBacks != 1 {
		t.Fatalf("stage %q send-backs %d", r.Stage, r.SendBacks)
	}
	for _, want := range []string{"`test -f one.txt` failed", "`test -f two.txt` failed", "CHECK  true   ok"} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in:\n%s", want, out)
		}
	}
}

// A pause request from an earlier round does not pause a later one.
func TestBuild_StalePauseRequestIsDropped(t *testing.T) {
	s, r := toBuild(t, buildGoal)
	if err := s.store.RequestPause(s.id, "old"); err != nil {
		t.Fatal(err)
	}
	s.call(false) // the task is handed out afresh
	work(t, r, "done.txt", "ok\n")
	if _, r, _ := s.call(true); r.Stage != StageCodeReview {
		t.Fatalf("stage %q: a stale request paused the run", r.Stage)
	}
}

func TestTailWriter(t *testing.T) {
	w := &tailWriter{max: 10}
	for range 1000 {
		w.Write([]byte("0123456789abcdef"))
	}
	if cap(w.buf) > 200 {
		t.Errorf("the buffer grew to %d", cap(w.buf))
	}
	if got := w.String(); got != "…6789abcdef" {
		t.Errorf("tail = %q", got)
	}
	// A cut inside a character starts at the next whole one.
	u := &tailWriter{max: 4}
	u.Write([]byte("aé€")) // é is 2 bytes, € is 3: the last 4 bytes start mid-é
	if got := u.String(); got != "…€" {
		t.Errorf("tail = %q", got)
	}
	short := &tailWriter{max: 10}
	short.Write([]byte(" ok\n"))
	if got := short.String(); got != "ok" {
		t.Errorf("tail = %q", got)
	}
}

// TestBuild_ProtectedFileChange: the work changed a file the goal protects.
// The run pauses, and the question lets the reviewer allow the change: no
// option is recommended, and carrying on means the agent undoes it. Allowing
// it unlocks only those files and runs the checks again, so the run does not
// pause on the same file a second time.
func TestBuild_ProtectedFileChange(t *testing.T) {
	s, r := toBuild(t, buildGoal)
	work(t, r, "a.txt", "changed\n")
	work(t, r, "done.txt", "ok\n")
	_, r, err := s.call(true)
	if !errors.Is(err, ErrHandedOff) || r.Stage != StagePaused || len(r.PausedFiles) != 1 || r.PausedFiles[0] != "a.txt" {
		t.Fatalf("paused: %+v err %v", r, err)
	}
	q := s.reviews.asked[len(s.reviews.asked)-1].Steps[0]
	if len(q.Options) != 4 || q.Options[0].Label != allowChange || q.Recommended != nil ||
		!strings.Contains(q.Options[0].Detail, "a.txt") || !strings.Contains(q.Options[1].Detail, "puts a.txt back") {
		t.Fatalf("the question does not offer to allow the change: %+v", q)
	}

	// Carry on with the file still changed pauses again, on the same question.
	s.reviews.picked = []string{giveInstructions}
	if _, r, _ = s.call(true); r.Stage != StageBuild {
		t.Fatalf("carry on: stage %q", r.Stage)
	}
	if _, r, _ = s.call(true); r.Stage != StagePaused || len(r.PausedFiles) != 1 {
		t.Fatalf("carry on with the file still changed: %+v", r)
	}

	// Allow the change: the file is unlocked, the checks run, and the work
	// goes to the code review.
	s.reviews.picked = []string{allowChange}
	out, r, _ := s.call(true)
	if r.Stage != StageCodeReview || len(r.Locked) != 0 || r.PausedFiles != nil || r.GoalHash == "" {
		t.Fatalf("allowed: %+v\n%s", r, out)
	}
	if ack := s.reviews.acks[len(s.reviews.acks)-1]; !strings.Contains(ack, "The change to a.txt is allowed") || !strings.Contains(out, "GOAL   the reviewer allowed the change to: a.txt") {
		t.Errorf("not told: ack %q\n%s", ack, out)
	}

	// A pause for another reason has no such option, and picking its label
	// by hand allows nothing. No pause recommends an answer: carrying on after
	// an agent stopped on its goal stops it again.
	if q := pausedQuestionFor("q", "f", "the checks still fail", nil, nil, false, false).Steps[0]; len(q.Options) != 3 || q.Options[0].Label != giveInstructions || q.Recommended != nil {
		t.Errorf("a pause with no protected file: %+v", q)
	}
}

// The agent stops the run itself to say a protected file is in its way. The
// pause still offers to allow the change, and allowing it hands the build
// back with the file unlocked.
func TestBuild_AgentPauseOverProtectedFile(t *testing.T) {
	s, r := toBuild(t, buildGoal)
	work(t, r, "a.txt", "changed\n")
	if err := s.store.RequestPause(s.id, "the fix has to edit a.txt, which the goal locks"); err != nil {
		t.Fatal(err)
	}
	_, r, _ = s.call(true)
	if q := s.reviews.asked[len(s.reviews.asked)-1].Steps[0]; r.Stage != StagePaused || r.PausedAt != StageBuild || q.Options[0].Label != allowChange {
		t.Fatalf("paused: %+v, question %+v", r, s.reviews.asked[len(s.reviews.asked)-1].Steps[0])
	}
	s.reviews.picked = []string{allowChange}
	if _, r, _ = s.call(true); r.Stage != StageBuild || len(r.Locked) != 0 {
		t.Fatalf("allowed: %+v", r)
	}
}

// A check that runs past its limit is stopped with everything it started, and
// the run stops with how to give it longer. It is not sent to the agent as a
// failure to fix. A longer limit then lets it pass.
func TestBuild_CheckTimeout(t *testing.T) {
	s, r := toBuild(t, "## Done when\n- `sleep 30 & sleep 2; test -f done.txt` exits 0.\n\n## Must stay true\n- The login works.\n")
	work(t, r, "done.txt", "ok\n")
	if err := s.store.SetCheckLimit(s.id, "500ms"); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	out, r, err := s.call(true)
	var stop *StopError
	if !errors.As(err, &stop) || r.Stage != StageCheck || r.SendBacks != 0 || !strings.Contains(stop.Reason, "--check-timeout 1s") || !strings.Contains(out, "TIMED OUT") {
		t.Fatalf("stage %q err %v\n%s", r.Stage, err, out)
	}
	if took := time.Since(start); took > 8*time.Second {
		t.Errorf("stopping the check took %s: a child held the wait", took)
	}
	if err := s.store.SetCheckLimit(s.id, "0"); err != nil {
		t.Fatal(err)
	}
	// With no limit it finishes, though the job it left behind holds the output.
	if out, r, _ = s.call(false); r.Stage != StageCodeReview {
		t.Fatalf("no limit: stage %q\n%s", r.Stage, out)
	}
}
