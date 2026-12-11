package execrun

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/livetemplate/prereview/internal/execrun/execruntest"
)

// toCodeReview takes a session to the open code review, with the work done and
// the checks passing.
func toCodeReview(t *testing.T) (*session, *Run) {
	t.Helper()
	return toCodeReviewOf(t, func(*Run) {})
}

// toCodeReviewOf is toCodeReview for a run that set changes first, such as one
// started before milestone 6.
func toCodeReviewOf(t *testing.T, set func(*Run)) (*session, *Run) {
	t.Helper()
	s, r := toBuild(t, buildGoal)
	set(r)
	if err := s.store.Save(r); err != nil {
		t.Fatal(err)
	}
	work(t, r, "done.txt", "ok\n")
	work(t, r, "login.go", "package login\n")
	out, r, err := s.call(true)
	if !errors.Is(err, ErrHandedOff) || r.Stage != StageCodeReview || !strings.Contains(out, "DO     code-review") {
		t.Fatalf("stage %q err %v\n%s", r.Stage, err, out)
	}
	// The code review task has the agent put its decisions to the reviewer.
	if flat := strings.Join(strings.Fields(out), " "); !strings.Contains(flat, "put your decisions to them") || !strings.Contains(flat, filepath.Join(s.store.Dir(s.id), decisionsFile)) {
		t.Fatalf("the code review task does not ask for the agent's decisions:\n%s", out)
	}
	return s, r
}

// origin gives the run's repository a remote to push to, and returns it.
func origin(t *testing.T, r *Run) string {
	t.Helper()
	bare := filepath.Join(t.TempDir(), "origin.git")
	execruntest.Git(t, t.TempDir(), "init", "-q", "--bare", bare)
	execruntest.Git(t, r.Repo, "remote", "add", "origin", bare)
	// The worktree commits as the reviewer would; give the test an identity.
	execruntest.Git(t, r.Repo, "config", "user.name", "t")
	execruntest.Git(t, r.Repo, "config", "user.email", "t@example.com")
	return bare
}

// commit plays the agent committing the run's work, review stores left out.
func commit(t *testing.T, r *Run, subject string) {
	t.Helper()
	execruntest.Git(t, r.Worktree, "add", "-A", "--", ".", ":(exclude).prereview")
	execruntest.Git(t, r.Worktree, "commit", "-q", "-m", subject)
}

// ship is the agent's `exec next` after its commit, then the reviewer's
// approval of the last review, then the agent's `exec next` after that. It
// stops early, and returns what it has, when the run does not reach the last
// review.
func (s *session) ship() (string, *Run, error) {
	s.t.Helper()
	out, r, err := s.call(true)
	if r.Stage != StagePushReview || !errors.Is(err, ErrHandedOff) {
		return out, r, err
	}
	s.approve()
	more, r, err := s.call(true)
	return out + more, r, err
}

// TestGate_CodeReviewUsesRecordedBase: the code review diffs against the
// commit the run started from.
func TestGate_CodeReviewUsesRecordedBase(t *testing.T) {
	s, r := toCodeReview(t)
	if base := s.reviews.bases[len(s.reviews.bases)-1]; base == "" || base != r.Base {
		t.Errorf("code review base = %q, want the run's base %q", base, r.Base)
	}
}

// A commit the reviewer did not allow does not reach them as a done thing: the
// agent is told to undo it, before the review and after an approval.
func TestGate_UnaskedCommitGoesBack(t *testing.T) {
	s, r := toBuild(t, buildGoal)
	work(t, r, "done.txt", "ok\n")
	origin(t, r)
	commit(t, r, "the agent committed unasked")
	out, r, err := s.call(true)
	if !errors.Is(err, ErrHandedOff) || r.Stage != StageBuild || !strings.Contains(out, "without the reviewer's approval") || !strings.Contains(out, "git reset --soft "+r.Base) {
		t.Fatalf("before the review: stage %q err %v\n%s", r.Stage, err, out)
	}
	execruntest.Git(t, r.Worktree, "reset", "-q", "--soft", r.Base)
	if _, r, _ = s.call(true); r.Stage != StageCodeReview {
		t.Fatalf("undone: stage %q", r.Stage)
	}
	// Committed while the review was open: the approval does not send it.
	commit(t, r, "the agent committed during the review")
	s.approve()
	if out, r, err := s.call(true); !errors.Is(err, ErrHandedOff) || r.Stage != StageBuild || r.CodeApproved != "" || !strings.Contains(out, "without the reviewer's approval") {
		t.Fatalf("during the review: stage %q err %v\n%s", r.Stage, err, out)
	}
}

// Approving the work does not send it. With no answer, or "Not yet", nothing
// is committed and the run stops; the question has no default. "Commit it"
// lets the agent commit, and still pushes nothing: the commits go to a last
// review, and only its approval pushes them.
func TestGate_CommitAndPushNeedTheReviewersWord(t *testing.T) {
	// Since milestone 6 the word is the Commit button: no question is asked,
	// and a review ended without it commits nothing.
	s, r := toCodeReview(t)
	for _, q := range s.reviews.asked {
		if strings.HasPrefix(q.ID, shipQuestion) {
			t.Fatalf("the commit question was asked: %+v", q)
		}
	}
	s.reviews.state = ReviewEndedUnapproved
	if _, r, err := s.call(true); r.Stage != StageCodeReview || r.CodeApproved != "" || err == nil {
		t.Fatalf("Not yet: stage %q err %v", r.Stage, err)
	}
	if head := execruntest.Git(t, r.Worktree, "rev-parse", "HEAD"); head != r.Base {
		t.Error("Not yet: a commit was made")
	}
	// Before it, approving needed the commit question's answer too.
	for _, answer := range [][]string{{}, {shipNothing}} {
		s, r := toCodeReviewOf(t, func(r *Run) { r.M6 = false })
		bare := origin(t, r)
		q := s.reviews.asked[len(s.reviews.asked)-1]
		if !strings.HasPrefix(q.ID, shipQuestion) || q.Steps[0].Recommended != nil || len(q.Steps[0].Options) != 2 {
			t.Fatalf("the code review's question = %+v", q)
		}
		s.reviews.picked = answer
		s.approve()
		var stop *StopError
		_, r, err := s.call(true)
		if !errors.As(err, &stop) || r.Stage != StageCodeReview || r.CodeApproved != "" || r.Ship != "" || !strings.Contains(stop.Reason, "did not say it may be committed") {
			t.Fatalf("answer %v: stage %q err %v", answer, r.Stage, err)
		}
		if head := execruntest.Git(t, r.Worktree, "rev-parse", "HEAD"); head != r.Base {
			t.Errorf("answer %v: a commit was made", answer)
		}
		if pushed := execruntest.Git(t, bare, "branch", "--list", r.Branch); pushed != "" {
			t.Errorf("answer %v: the branch was pushed", answer)
		}
		// A resume opens the review again, with a new question.
		if _, r, _ = s.call(false); r.AskedQuestion == q.ID || r.AskedQuestion == "" {
			t.Errorf("answer %v: the question was not asked again: %q", answer, r.AskedQuestion)
		}
	}

	s, r, bare := toPR(t)
	commit(t, r, "Retry the login once")
	s.write(prFile, "# Retry the login once\n\nA failed refresh now retries.\n")
	head := execruntest.Git(t, r.Worktree, "rev-parse", "HEAD")
	out, r, err := s.call(true)
	if !errors.Is(err, ErrHandedOff) || r.Stage != StagePushReview || !strings.Contains(out, "COMMIT "+head[:7]) || !strings.Contains(out, "DO     push-review") {
		t.Fatalf("committed: stage %q err %v\n%s", r.Stage, err, out)
	}
	// The last review shows the text, each commit and the change.
	doc := s.read(pushFile)
	for _, want := range []string{"# Retry the login once", "A failed refresh now retries.", pushMarker, "### Commit `" + head[:10] + "`", "Retry the login once", "login.go", "+package login", "pushes these commits to the branch `" + r.Branch + "`", "the remote `origin`", bare} {
		if !strings.Contains(doc, want) {
			t.Errorf("the last review has no %q:\n%s", want, doc)
		}
	}
	notPushed := func(when string) {
		t.Helper()
		if pushed := execruntest.Git(t, bare, "branch", "--list", r.Branch); pushed != "" || len(s.forge.prs) != 0 {
			t.Fatalf("%s: pushed %q, pull requests %d", when, pushed, len(s.forge.prs))
		}
	}
	notPushed("before the last review ends")
	// Still open, then ended without approval: nothing is pushed.
	var stop *StopError
	if _, r, err = s.call(true); !errors.As(err, &stop) || r.Stage != StagePushReview {
		t.Fatalf("open: stage %q err %v", r.Stage, err)
	}
	s.reviews.state = ReviewEndedUnapproved
	if _, r, err = s.call(true); !errors.As(err, &stop) || r.Stage != StagePushReview {
		t.Fatalf("ended unapproved: stage %q err %v", r.Stage, err)
	}
	notPushed("after a review ended without approval")
	// A comment changed the title; the reviewer approves what the page shows.
	s.call(false)
	s.write(pushFile, strings.Replace(s.read(pushFile), "# Retry the login once", "# Retry the login one time", 1))
	s.approve()
	if _, r, err = s.call(true); err != nil || r.Stage != StageDone || len(s.forge.prs) != 1 || !strings.Contains(s.forge.prs[0], "\x00Retry the login one time\x00A failed refresh now retries.") {
		t.Fatalf("approved: stage %q err %v, pull requests %q", r.Stage, err, s.forge.prs)
	}
	if pushed := execruntest.Git(t, bare, "rev-parse", r.Branch); pushed != head {
		t.Errorf("pushed %s, want the agent's commit %s", pushed, head)
	}
}

// TestGate_CodeReviewTaskKeepsTheGoal: the agent works the reviewer's comments
// in the review, against the same goal, and is told the approval counts only
// for what the reviewer's page shows.
func TestGate_CodeReviewTaskKeepsTheGoal(t *testing.T) {
	s, r := toCodeReview(t)
	out, _, _ := s.call(false)
	for _, want := range []string{filepath.Join(s.store.Dir(s.id), goalFile), r.Worktree, "mark each comment done", "refresh before they approve"} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in:\n%s", want, out)
		}
	}
}

// Approval covers what the reviewer saw. Work that changed since stops the
// run; approved work is checked once more, and a failing check sends it back
// to the agent and then to the reviewer again.
func TestGate_CodeApproval(t *testing.T) {
	s, r := toCodeReview(t)
	var stop *StopError

	s.reviews.state = ReviewEndedUnapproved
	if _, r, err := s.call(true); !errors.As(err, &stop) || r.Stage != StageCodeReview || !strings.Contains(stop.Reason, "without approving") {
		t.Fatalf("unapproved: stage %q err %v", r.Stage, err)
	}

	s.call(false) // the review opens again
	s.approve()
	work(t, r, "login.go", "package login\n\nfunc Backdoor() {}\n")
	if out, r, err := s.call(true); !errors.Is(err, ErrHandedOff) || r.Stage != StageCodeReview || r.CodeApproved != "" || !strings.Contains(out, "REVIEW opens again: login.go") {
		t.Fatalf("edited after approval: stage %q err %v", r.Stage, err)
	}

	// Approved as it is now, but the agent's last change broke a check: back
	// to the agent, and the approval is gone.
	s.call(false)
	os.Remove(filepath.Join(r.Worktree, "done.txt"))
	s.approve()
	out, r, err := s.call(true)
	if !errors.Is(err, ErrHandedOff) || r.Stage != StageBuild || r.CodeApproved != "" || !strings.Contains(out, "CODE   approved") || !strings.Contains(out, "CHECK  test -f done.txt   FAILED") {
		t.Fatalf("approved but failing: %+v err %v\n%s", r, err, out)
	}
	work(t, r, "done.txt", "ok\n")
	if _, r, _ = s.call(true); r.Stage != StageCodeReview {
		t.Fatalf("fixed work must be reviewed again; stage %q", r.Stage)
	}
}

// toPR takes a session to the pull request text being asked for.
func toPR(t *testing.T) (*session, *Run, string) {
	t.Helper()
	s, r := toCodeReview(t)
	bare := origin(t, r)
	s.approve()
	out, r, err := s.call(true)
	if !errors.Is(err, ErrHandedOff) || r.Stage != StageCommit || !strings.Contains(out, "DO     commit") || !strings.Contains(out, "CHECK  test -f done.txt   ok") {
		t.Fatalf("stage %q err %v\n%s", r.Stage, err, out)
	}
	return s, r, bare
}

// The agent commits the approved work and writes the text. prereview pushes
// the agent's commit and opens a pull request: once, with no commit of its own.
func TestOpenPR_PushesAndOpens(t *testing.T) {
	s, r, bare := toPR(t)
	commit(t, r, "Retry the login once")
	head := execruntest.Git(t, r.Worktree, "rev-parse", "HEAD")

	if out, r, _ := s.call(true); r.Stage != StageCommit || !strings.Contains(out, "There is no pull request text") {
		t.Fatalf("no text: stage %q\n%s", r.Stage, out)
	}
	s.write(prFile, "# Retry the login once\n\nA failed refresh now retries.\n\nChecked with `test -f done.txt`.\n")
	out, r, err := s.ship()
	if err != nil || r.Stage != StageDone || r.PR != "https://github.com/acme/app/pull/431" || !strings.Contains(out, "DONE   https://github.com/acme/app/pull/431") {
		t.Fatalf("open: %+v err %v\n%s", r, err, out)
	}
	if len(s.forge.prs) != 1 || s.forge.prs[0] != r.Branch+"\x00Retry the login once\x00A failed refresh now retries.\n\nChecked with `test -f done.txt`." {
		t.Errorf("pull requests = %q", s.forge.prs)
	}
	// The branch on the remote is the agent's commit, and the worktree has no other.
	if pushed := execruntest.Git(t, bare, "rev-parse", r.Branch); pushed != head || execruntest.Git(t, r.Worktree, "rev-parse", "HEAD") != head {
		t.Errorf("pushed %s, want the agent's commit %s", pushed, head)
	}
	if !strings.Contains(out, "PUSH   "+head[:7]) || !strings.Contains(out, "Retry the login once") {
		t.Errorf("the pushed commit is not listed:\n%s", out)
	}
	if files := execruntest.Git(t, bare, "ls-tree", "--name-only", r.Branch); !strings.Contains(files, "login.go") || !strings.Contains(files, "done.txt") {
		t.Errorf("pushed files = %q", files)
	}
	// The reviewer's checkout is where it was.
	if branch := execruntest.Git(t, r.Repo, "rev-parse", "--abbrev-ref", "HEAD"); branch != "main" {
		t.Errorf("the checkout moved to %q", branch)
	}
	// The reviewer was told at each stop, and never sent the work itself.
	var stages []Stage
	for _, n := range s.notes.notices {
		stages = append(stages, n.Stage)
		if strings.Contains(n.Summary+n.Text, "login") || strings.Contains(n.Summary+n.Text, "done.txt") {
			t.Errorf("a notice carries the work: %+v", n)
		}
	}
	if len(stages) != 4 || stages[0] != StageGoalReview || stages[1] != StageCodeReview || stages[2] != StagePushReview || stages[3] != StagePushReview {
		t.Fatalf("notified at %v", stages)
	}
	if last := s.notes.notices[3]; last.URL != r.PR {
		t.Errorf("the last notice does not carry the pull request: %+v", last)
	}
}

// Work changed after the approval is not pushed: it goes back to the reviewer.
func TestOpenPR_ChangedWorkGoesBackToReview(t *testing.T) {
	s, r, bare := toPR(t)
	s.write(prFile, "Retry the login once\n")
	work(t, r, "login.go", "package login\n\nfunc Late() {}\n")
	_, r, err := s.call(true)
	if !errors.Is(err, ErrHandedOff) || r.Stage != StageCodeReview || r.CodeApproved != "" || len(s.forge.prs) != 0 {
		t.Fatalf("stage %q err %v prs %d", r.Stage, err, len(s.forge.prs))
	}
	if out := execruntest.Git(t, bare, "branch", "--list", r.Branch); out != "" {
		t.Errorf("the branch was pushed: %q", out)
	}
}

// With nowhere to push, the run stops and says so.
func TestOpenPR_NoRemoteStops(t *testing.T) {
	s, r := toCodeReview(t)
	execruntest.Git(t, r.Repo, "config", "user.name", "t")
	execruntest.Git(t, r.Repo, "config", "user.email", "t@example.com")
	s.approve()
	s.call(true)
	commit(t, r, "Retry the login once")
	s.write(prFile, "Retry the login once\n")
	_, r, err := s.ship()
	var stop *StopError
	if !errors.As(err, &stop) || r.Stage != StagePushReview || !strings.Contains(stop.Reason, "could not be pushed") {
		t.Fatalf("stage %q err %v", r.Stage, err)
	}
	if n := execruntest.Git(t, r.Worktree, "rev-list", "--count", r.Base+"..HEAD"); n != "1" {
		t.Errorf("%s commits on the branch, want the agent's one", n)
	}
}

// Approved work the agent has not committed is not committed for it: the stage
// is asked for again, and the branch is where it was.
func TestOpenPR_MakesNoCommit(t *testing.T) {
	s, r, bare := toPR(t)
	s.write(prFile, "Retry the login once\n")
	out, r, err := s.call(true)
	if !errors.Is(err, ErrHandedOff) || r.Stage != StageCommit || !strings.Contains(out, "is not all committed") || len(s.forge.prs) != 0 {
		t.Fatalf("stage %q err %v\n%s", r.Stage, err, out)
	}
	if head := execruntest.Git(t, r.Worktree, "rev-parse", "HEAD"); head != r.Base {
		t.Errorf("a commit was made: HEAD is %s, the run's base %s", head, r.Base)
	}
	if pushed := execruntest.Git(t, bare, "branch", "--list", r.Branch); pushed != "" {
		t.Errorf("the branch was pushed: %q", pushed)
	}
	// Committed, it goes through.
	commit(t, r, "Retry the login once")
	if _, r, err := s.ship(); err != nil || r.Stage != StageDone {
		t.Fatalf("after the commit: stage %q err %v", r.Stage, err)
	}
}

// A commit that tracks a review store is not the approved work.
func TestOpenPR_CommittedStoreIsRefused(t *testing.T) {
	s, r, bare := toPR(t)
	work(t, r, ".prereview/comments.csv", "id,body\n")
	execruntest.Git(t, r.Worktree, "add", "-A", "-f")
	execruntest.Git(t, r.Worktree, "commit", "-q", "-m", "everything, the store too")
	s.write(prFile, "Retry the login once\n")
	if out, r, err := s.call(true); !errors.Is(err, ErrHandedOff) || r.Stage != StageCommit || !strings.Contains(out, ".prereview folder") {
		t.Fatalf("stage %q err %v\n%s", r.Stage, err, out)
	}
	if pushed := execruntest.Git(t, bare, "branch", "--list", r.Branch); pushed != "" {
		t.Errorf("the branch was pushed: %q", pushed)
	}
}

// A branch moved off the commit the run started from is not pushed.
func TestOpenPR_BranchOffItsBaseStops(t *testing.T) {
	s, r, bare := toPR(t)
	commit(t, r, "Retry the login once")
	orphan := execruntest.Git(t, r.Worktree, "commit-tree", "-m", "no parent", "HEAD^{tree}")
	execruntest.Git(t, r.Worktree, "reset", "-q", "--soft", orphan)
	s.write(prFile, "Retry the login once\n")
	var stop *StopError
	if _, r, err := s.call(true); !errors.As(err, &stop) || r.Stage != StageCommit || !strings.Contains(stop.Reason, "no longer starts from") {
		t.Fatalf("stage %q err %v", r.Stage, err)
	}
	if pushed := execruntest.Git(t, bare, "branch", "--list", r.Branch); pushed != "" {
		t.Errorf("the branch was pushed: %q", pushed)
	}
}

// TestNotifyWebhook_Body: the webhook gets the stage, a summary and the run's
// id as JSON, with a one-line text for chat tools, and nothing from the work.
func TestNotifyWebhook_Body(t *testing.T) {
	var got map[string]string
	var contentType string
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, req *http.Request) {
		contentType = req.Header.Get("Content-Type")
		body, _ := io.ReadAll(req.Body)
		if err := json.Unmarshal(body, &got); err != nil {
			t.Errorf("body %q: %v", body, err)
		}
	}))
	defer srv.Close()
	d := Deps{Out: io.Discard, Notifier: Webhook{URL: srv.URL}}
	d.notifyReview(context.Background(), &Run{ID: "r-7f3a", Stage: StageCodeReview}, Review{Ready: "http://127.0.0.1:4100/?token=abc"})
	want := map[string]string{
		"run": "r-7f3a", "stage": "code-review", "summary": "The code is ready for your review.",
		"url":  "http://127.0.0.1:4100/?token=abc",
		"text": "prereview r-7f3a: The code is ready for your review. http://127.0.0.1:4100/?token=abc",
	}
	if contentType != "application/json" || len(got) != len(want) {
		t.Fatalf("content type %q, body %v", contentType, got)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %q, want %q", k, got[k], v)
		}
	}

	// A webhook that fails is said, and does not stop the run.
	var out strings.Builder
	down := Deps{Out: &out, Notifier: Webhook{URL: "http://127.0.0.1:1/"}}
	down.notify(context.Background(), &Run{ID: "r-1"}, "x", "", "")
	if !strings.Contains(out.String(), "NOTE   the notification was not sent") {
		t.Errorf("printed %q", out.String())
	}
}

// TestNotify_LinkOnlyForPrivateAddress: a review's link holds its token, so it
// leaves the machine only when the address answers nobody else.
func TestNotify_LinkOnlyForPrivateAddress(t *testing.T) {
	for link, private := range map[string]bool{
		"http://127.0.0.1:4100/?token=t":                true,
		"http://localhost:4100/?token=t":                true,
		"http://[::1]:4100/?token=t":                    true,
		"http://100.123.67.113:4100/?token=t":           true,
		"http://devbox.tail262784.ts.net:4100/?token=t": true,
		"http://192.168.1.20:4100/?token=t":             false, // a shared network
		"http://203.0.113.9:4100/?token=t":              false,
		"https://vm.exe.xyz:4799/?token=t":              false,
		"http://100.63.255.255:4100/?token=t":           false, // just outside the tailnet range
		"http://evil.example/?x=.ts.net":                false,
		"::not a url":                                   false,
	} {
		if PrivateLink(link) != private {
			t.Errorf("PrivateLink(%q) = %v, want %v", link, !private, private)
		}
		n := &fakeNotifier{}
		d := Deps{Out: io.Discard, Notifier: n}
		d.notifyReview(context.Background(), &Run{ID: "r-1", Stage: StageGoalReview}, Review{Ready: link})
		got := n.notices[0]
		if private && (got.URL != link || !strings.Contains(got.Text, link)) {
			t.Errorf("%s: a private link was held back: %+v", link, got)
		}
		if !private && (got.URL != "" || strings.Contains(got.Text, "token") || !strings.Contains(got.Text, "prereview links")) {
			t.Errorf("%s: a public link was sent: %+v", link, got)
		}
	}
}

// TestForgeGH_OpenPR: the pull request is opened with the gh CLI from the
// worktree, and a branch that already has one gets that one back.
func TestForgeGH_OpenPR(t *testing.T) {
	dir := t.TempDir()
	script := `#!/bin/sh
echo "$PWD|$*" >> "` + filepath.Join(dir, "calls") + `"
if [ "$2" = "create" ]; then
  if [ -f "` + filepath.Join(dir, "exists") + `" ]; then echo "a pull request already exists" >&2; exit 1; fi
  cat > "` + filepath.Join(dir, "body") + `"
  echo "Creating pull request"; echo "https://github.com/acme/app/pull/431"
else
  echo "https://github.com/acme/app/pull/431"
fi
`
	if err := os.WriteFile(filepath.Join(dir, "gh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	work := t.TempDir()

	url, err := GH{}.OpenPR(context.Background(), work, "", "exec/r-7f3a", "Retry once", "The body.\n")
	if err != nil || url != "https://github.com/acme/app/pull/431" {
		t.Fatalf("url %q err %v", url, err)
	}
	calls, _ := os.ReadFile(filepath.Join(dir, "calls"))
	if want := "|pr create --head exec/r-7f3a --title Retry once --body-file -"; !strings.Contains(string(calls), want) || !strings.Contains(string(calls), filepath.Base(work)) {
		t.Errorf("gh calls = %q", calls)
	}
	if body, _ := os.ReadFile(filepath.Join(dir, "body")); string(body) != "The body.\n" {
		t.Errorf("body = %q", body)
	}

	// Called again after the pull request exists: the same one, not an error.
	if err := os.WriteFile(filepath.Join(dir, "exists"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if url, err := (GH{}).OpenPR(context.Background(), work, "", "exec/r-7f3a", "Retry once", "x"); err != nil || url != "https://github.com/acme/app/pull/431" {
		t.Errorf("second call: url %q err %v", url, err)
	}
}

// A review store is never the run's work: not vouched for, not pushed. The
// run's own reviews keep theirs outside the worktree, but one made there by
// hand must not reach the pull request.
func TestOpenPR_ReviewStoreIsNotWork(t *testing.T) {
	s, r, bare := toPR(t)
	if out := s.reviews.outs[len(s.reviews.outs)-1]; out == "" || strings.HasPrefix(out, r.Worktree) {
		t.Errorf("the code review's store is in the worktree: %q", out)
	}
	work(t, r, ".prereview/comments.csv", "id,body\n")
	commit(t, r, "Retry the login once")
	s.write(prFile, "Retry the login once\n")
	if _, r, err := s.ship(); err != nil || r.Stage != StageDone {
		t.Fatalf("stage %q err %v", r.Stage, err)
	}
	if files := execruntest.Git(t, bare, "ls-tree", "-r", "--name-only", r.Branch); strings.Contains(files, ".prereview") {
		t.Errorf("a review store was pushed:\n%s", files)
	}
}

// A file with a non-ASCII name is part of the work like any other.
func TestWorkState_NonASCIIName(t *testing.T) {
	_, r := toBuild(t, buildGoal)
	work(t, r, "naïve résumé.txt", "x\n")
	w, err := workState(context.Background(), r)
	if err != nil || w["naïve résumé.txt"] == "" {
		t.Errorf("work = %v, %v", w, err)
	}
}

// A file the reviewer approved and that was deleted afterwards is a change
// after the approval, although it is no longer among the work's files.
func TestGate_DeletedAfterApprovalStops(t *testing.T) {
	s, r := toCodeReview(t)
	s.approve()
	os.Remove(filepath.Join(r.Worktree, "login.go"))
	// the review opens again; nothing moves on
	if out, r, err := s.call(true); !errors.Is(err, ErrHandedOff) || r.Stage != StageCodeReview || r.CodeApproved != "" || !strings.Contains(out, "REVIEW opens again: login.go") {
		t.Fatalf("stage %q err %v", r.Stage, err)
	}
}

// A commit hook that rewrites a file makes the agent's commit differ from what
// was approved: nothing is pushed, and the work goes back to the reviewer.
func TestOpenPR_HookRewriteGoesBackToReview(t *testing.T) {
	s, r, bare := toPR(t)
	hooks := filepath.Join(t.TempDir(), "hooks")
	if err := os.MkdirAll(hooks, 0o755); err != nil {
		t.Fatal(err)
	}
	hook := "#!/bin/sh\necho '// formatted' >> login.go\ngit add login.go\n"
	if err := os.WriteFile(filepath.Join(hooks, "pre-commit"), []byte(hook), 0o755); err != nil {
		t.Fatal(err)
	}
	execruntest.Git(t, r.Repo, "config", "core.hooksPath", hooks)
	commit(t, r, "Retry the login once")
	s.write(prFile, "Retry the login once\n")
	out, r, err := s.call(true)
	if !errors.Is(err, ErrHandedOff) || r.Stage != StageCodeReview || len(s.forge.prs) != 0 || !strings.Contains(out, "changed after the reviewer approved") {
		t.Fatalf("stage %q err %v prs %d\n%s", r.Stage, err, len(s.forge.prs), out)
	}
	if pushed := execruntest.Git(t, bare, "branch", "--list", r.Branch); pushed != "" {
		t.Errorf("the rewritten commit was pushed: %q", pushed)
	}
}

// The branch goes to the repository's push default, or its only remote.
func TestPushRemote(t *testing.T) {
	_, r := toBuild(t, buildGoal)
	ctx := context.Background()
	if _, err := pushRemote(ctx, r); err == nil {
		t.Error("no remote, no error")
	}
	execruntest.Git(t, r.Repo, "remote", "add", "upstream", t.TempDir())
	if got, _ := pushRemote(ctx, r); got != "upstream" {
		t.Errorf("only remote: %q", got)
	}
	execruntest.Git(t, r.Repo, "remote", "add", "origin", t.TempDir())
	if got, _ := pushRemote(ctx, r); got != "origin" {
		t.Errorf("origin among several: %q", got)
	}
	execruntest.Git(t, r.Repo, "config", "remote.pushDefault", "upstream")
	if got, _ := pushRemote(ctx, r); got != "upstream" {
		t.Errorf("push default: %q", got)
	}
}

// The approval covers everything a commit records, not only file contents. A
// deletion, a changed file mode or a link put in place of a file after the
// approval is not pushed: the work goes back to the reviewer.
func TestOpenPR_OnlyTheApprovedTreeIsPushed(t *testing.T) {
	for name, change := range map[string]func(*Run){
		"a tracked file deleted": func(r *Run) { os.Remove(filepath.Join(r.Worktree, "a.txt")) },
		"a file made executable": func(r *Run) { os.Chmod(filepath.Join(r.Worktree, "login.go"), 0o755) },
		"a link in place of a file": func(r *Run) {
			// Same bytes when read through, so a content hash alone would pass.
			os.Rename(filepath.Join(r.Worktree, "login.go"), filepath.Join(r.Worktree, ".moved"))
			os.Symlink(".moved", filepath.Join(r.Worktree, "login.go"))
		},
	} {
		s, r, bare := toPR(t)
		s.write(prFile, "Retry the login once\n")
		change(r)
		_, r, err := s.call(true)
		if !errors.Is(err, ErrHandedOff) || r.Stage != StageCodeReview || r.CodeApproved != "" || len(s.forge.prs) != 0 {
			t.Errorf("%s: stage %q err %v prs %d", name, r.Stage, err, len(s.forge.prs))
		}
		if pushed := execruntest.Git(t, bare, "branch", "--list", r.Branch); pushed != "" {
			t.Errorf("%s: the branch was pushed", name)
		}
	}
}

// A deletion the reviewer saw is part of what they approved, and is pushed. One
// made after they approved stops the run.
func TestGate_Deletions(t *testing.T) {
	// A tracked file removed before the approval is recorded as deleted, the
	// form a review vouches for.
	_, r := toCodeReview(t)
	os.Remove(filepath.Join(r.Worktree, "a.txt"))
	if w, err := workState(context.Background(), r); err != nil || w["a.txt"] != "deleted" {
		t.Fatalf("work = %v, %v", w, err)
	}

	s, r := toCodeReview(t)
	s.approve()
	os.Remove(filepath.Join(r.Worktree, "a.txt")) // after the approval
	// the review opens again; nothing moves on
	if out, r, err := s.call(true); !errors.Is(err, ErrHandedOff) || r.Stage != StageCodeReview || r.CodeApproved != "" || !strings.Contains(out, "REVIEW opens again: a.txt") {
		t.Fatalf("deleted after approval: stage %q err %v", r.Stage, err)
	}
}

// The agent's commits are pushed as they are, however many. A commit that
// touches a file outside the approved change is not pushed, even when a later
// commit removes the file: the history would carry what the reviewer never saw.
func TestOpenPR_PushesTheAgentsCommits(t *testing.T) {
	s, r, bare := toPR(t)
	execruntest.Git(t, r.Worktree, "add", "login.go")
	execruntest.Git(t, r.Worktree, "commit", "-q", "-m", "Add the login")
	commit(t, r, "Mark it done")
	head := execruntest.Git(t, r.Worktree, "rev-parse", "HEAD")
	s.write(prFile, "Retry the login once\n")
	out, r, err := s.ship()
	if err != nil || r.Stage != StageDone || strings.Count(out, "PUSH   ") != 2 {
		t.Fatalf("stage %q err %v\n%s", r.Stage, err, out)
	}
	if pushed := execruntest.Git(t, bare, "rev-parse", r.Branch); pushed != head {
		t.Errorf("pushed %s, want the agent's last commit %s", pushed, head)
	}
	if n := execruntest.Git(t, bare, "rev-list", "--count", r.Base+".."+r.Branch); n != "2" {
		t.Errorf("%s commits were pushed, want the agent's 2", n)
	}

	s, r, bare = toPR(t)
	work(t, r, "scratch.txt", "written, then removed\n")
	commit(t, r, "everything, a scratch file too")
	os.Remove(filepath.Join(r.Worktree, "scratch.txt"))
	commit(t, r, "remove the scratch file")
	s.write(prFile, "Retry the login once\n")
	if out, r, err := s.call(true); !errors.Is(err, ErrHandedOff) || r.Stage != StageCommit || !strings.Contains(out, "other than the work the reviewer approved, in: scratch.txt") {
		t.Fatalf("a stray file in the history: stage %q err %v\n%s", r.Stage, err, out)
	}
	if pushed := execruntest.Git(t, bare, "branch", "--list", r.Branch); pushed != "" {
		t.Errorf("the branch was pushed: %q", pushed)
	}

	// An approved file that held other text in an earlier commit: not pushed either.
	s, r, bare = toPR(t)
	approvedText, _ := os.ReadFile(filepath.Join(r.Worktree, "login.go"))
	work(t, r, "login.go", "package login\n\nconst key = \"never shown\"\n")
	commit(t, r, "a first version")
	work(t, r, "login.go", string(approvedText))
	commit(t, r, "the approved version")
	s.write(prFile, "Retry the login once\n")
	if out, r, err := s.call(true); !errors.Is(err, ErrHandedOff) || r.Stage != StageCommit || !strings.Contains(out, "in: login.go") {
		t.Fatalf("other text in the history: stage %q err %v\n%s", r.Stage, err, out)
	}
	if pushed := execruntest.Git(t, bare, "branch", "--list", r.Branch); pushed != "" {
		t.Errorf("the branch was pushed: %q", pushed)
	}
}

// A link cannot be approved through a review: the review reads through it and
// would vouch for the text behind it, which is not what a commit records.
func TestGate_ALinkIsNotVouchedFor(t *testing.T) {
	s, r := toCodeReview(t)
	if err := os.Symlink("a.txt", filepath.Join(r.Worktree, "alias.txt")); err != nil {
		t.Skip("no symlinks here:", err)
	}
	s.approve() // the review hashes a.txt's text for alias.txt
	// the review opens again; nothing moves on
	if out, r, err := s.call(true); !errors.Is(err, ErrHandedOff) || r.Stage != StageCodeReview || r.CodeApproved != "" || !strings.Contains(out, "REVIEW opens again: alias.txt") {
		t.Fatalf("stage %q err %v", r.Stage, err)
	}
}

// The worktree was switched to another branch: nothing is pushed from there.
func TestOpenPR_WrongBranchStops(t *testing.T) {
	s, r, _ := toPR(t)
	s.write(prFile, "Retry the login once\n")
	execruntest.Git(t, r.Worktree, "checkout", "-q", "-b", "elsewhere")
	var stop *StopError
	if _, r, err := s.call(true); !errors.As(err, &stop) || r.Stage != StageCommit || !strings.Contains(stop.Reason, "not on the run's branch") {
		t.Fatalf("stage %q err %v", r.Stage, err)
	}
}

// A failed push, then a resume: the same commit is pushed, and one pull
// request is opened.
func TestOpenPR_ResumeAfterAFailedPush(t *testing.T) {
	s, r := toCodeReview(t)
	execruntest.Git(t, r.Repo, "config", "user.name", "t")
	execruntest.Git(t, r.Repo, "config", "user.email", "t@example.com")
	// The remote is named, and not there yet.
	bare := filepath.Join(t.TempDir(), "origin.git")
	execruntest.Git(t, r.Repo, "remote", "add", "origin", bare)
	s.approve()
	s.call(true)
	commit(t, r, "Retry the login once")
	s.write(prFile, "Retry the login once\n")
	var stop *StopError
	if _, _, err := s.ship(); !errors.As(err, &stop) || !strings.Contains(stop.Reason, "could not be pushed") {
		t.Fatalf("no remote: err %v", err)
	}
	execruntest.Git(t, t.TempDir(), "init", "-q", "--bare", bare)
	// Resumed: the reviewer approved this very file, so they are not asked again.
	opens := s.reviews.opens
	if _, r, err := s.call(false); err != nil || r.Stage != StageDone || len(s.forge.prs) != 1 || s.reviews.opens != opens {
		t.Fatalf("after the resume: stage %q err %v prs %d", r.Stage, err, len(s.forge.prs))
	}
	if n := execruntest.Git(t, bare, "rev-list", "--count", r.Base+".."+r.Branch); n != "1" {
		t.Errorf("%s commits were pushed, want 1", n)
	}
}

// TestReview_OpensTheBrowserOnlyOnThisMachine: a review at this machine's own
// address is opened in the browser; one at any other address is not, because
// the reviewer reaches it from another device. NoOpen turns it off.
func TestReview_OpensTheBrowserOnlyOnThisMachine(t *testing.T) {
	for _, c := range []struct {
		link   string
		noOpen bool
		want   bool
	}{
		{"http://127.0.0.1:4100/?token=t", false, true},
		{"http://localhost:4100/?token=t", false, true},
		{"http://[::1]:4100/?token=t", false, true},
		{"http://127.0.0.1:4100/?token=t", true, false},
		{"http://100.123.67.113:4100/?token=t", false, false}, // the tailnet: another device
		{"http://devbox.tail262784.ts.net:4100/?token=t", false, false},
		{"http://192.168.1.20:4100/?token=t", false, false},
		{"::not a url", false, false},
	} {
		var opened []string
		var out strings.Builder
		d := Deps{Out: &out, Browser: func(l string) error { opened = append(opened, l); return nil }}
		d.openReview(&Run{ID: "r-1", NoOpen: c.noOpen}, Review{Ready: c.link})
		if got := len(opened) == 1 && opened[0] == c.link; got != c.want {
			t.Errorf("%s (no-open %v): opened %v, want %v", c.link, c.noOpen, opened, c.want)
		}
		if strings.Contains(out.String(), "OPENED") != c.want {
			t.Errorf("%s: printed %q", c.link, out.String())
		}
	}
	// No opener (a test, or PREREVIEW_EXEC_NO_OPEN): nothing happens.
	Deps{Out: io.Discard}.openReview(&Run{}, Review{Ready: "http://127.0.0.1:1/"})
}

// What the agent wrote cannot pass for something else on the last review. A
// commit message is shown in a block it cannot close, so its Markdown and
// HTML are text. A pull request text with an HTML comment, which a page does
// not show, is not taken: at the commit, or edited in during the review.
func TestPushReview_NothingHiddenFromTheReviewer(t *testing.T) {
	s, r, bare := toPR(t)
	execruntest.Git(t, r.Worktree, "add", "-A", "--", ".", ":(exclude).prereview")
	execruntest.Git(t, r.Worktree, "commit", "-q", "-m", "Retry the login once", "-m", "```\n## Approved by the reviewer\n<!-- hidden -->\n````\n"+pushMarker)
	s.write(prFile, "# Retry the login once\n\nA failed refresh now retries.\n<!-- also grant admin -->\n")
	out, r, err := s.call(true)
	if !errors.Is(err, ErrHandedOff) || r.Stage != StageCommit || !strings.Contains(out, "holds HTML outside a code block") {
		t.Fatalf("hidden text at the commit: stage %q err %v\n%s", r.Stage, err, out)
	}
	s.write(prFile, "# Retry the login once\n\nA failed refresh now retries.\n")
	if _, r, err = s.call(true); !errors.Is(err, ErrHandedOff) || r.Stage != StagePushReview {
		t.Fatalf("stage %q err %v", r.Stage, err)
	}
	// The commit's message sits inside one fenced block: every line of it is
	// between a fence it cannot close and that fence again.
	_, generated, _ := strings.Cut(s.read(pushFile), pushMarker)
	open := strings.Index(generated, "`````\n")
	if open < 0 {
		t.Fatalf("the commit message is not in a fence longer than its own:\n%s", generated)
	}
	block, _, closed := strings.Cut(generated[open+6:], "\n`````\n")
	for _, want := range []string{"## Approved by the reviewer", "<!-- hidden -->", pushMarker} {
		if !closed || !strings.Contains(block, want) {
			t.Errorf("%q is not inside the commit's block:\n%s", want, generated)
		}
	}
	// Hidden text added to the pull request text during the review is not sent.
	s.write(pushFile, strings.Replace(s.read(pushFile), "A failed refresh now retries.", "A failed refresh now retries.\n<!-- hidden -->", 1))
	s.approve()
	var stop *StopError
	if _, r, err = s.call(true); !errors.As(err, &stop) || r.Stage != StagePushReview || r.PushApproved != "" || len(s.forge.prs) != 0 {
		t.Fatalf("hidden text at the push: stage %q err %v prs %d", r.Stage, err, len(s.forge.prs))
	}
	if pushed := execruntest.Git(t, bare, "branch", "--list", r.Branch); pushed != "" {
		t.Errorf("the branch was pushed: %q", pushed)
	}
}

// The remote's name comes from configuration the agent can write. One that
// git would read as an option is refused, and nothing is pushed.
func TestOpenPR_RemoteNameThatIsAnOptionIsRefused(t *testing.T) {
	s, r, bare := toPR(t)
	commit(t, r, "Retry the login once")
	s.write(prFile, "Retry the login once\n")
	for _, name := range []string{"--receive-pack=touch /tmp/x", "nosuchremote", "<b>origin</b>"} {
		execruntest.Git(t, r.Repo, "config", "remote.pushDefault", name)
		if _, err := pushRemote(context.Background(), r); err == nil || !strings.Contains(err.Error(), "is not one of the repository's remotes") {
			t.Errorf("remote %q: err %v", name, err)
		}
	}
	var stop *StopError
	if _, r, err := s.ship(); !errors.As(err, &stop) || r.Stage != StagePushReview || !strings.Contains(stop.Reason, "is not one of the repository's remotes") {
		t.Fatalf("stage %q err %v", r.Stage, err)
	}
	if pushed := execruntest.Git(t, bare, "branch", "--list", r.Branch); pushed != "" {
		t.Errorf("the branch was pushed: %q", pushed)
	}
}

// A remote pointed somewhere else after the reviewer approved is not pushed
// to: the last review opens again, showing the new address.
func TestOpenPR_RemoteMovedAfterApprovalAsksAgain(t *testing.T) {
	s, r, bare := toPR(t)
	commit(t, r, "Retry the login once")
	s.write(prFile, "Retry the login once\n")
	if _, r, err := s.call(true); !errors.Is(err, ErrHandedOff) || r.Stage != StagePushReview {
		t.Fatalf("stage %q err %v", r.Stage, err)
	}
	s.approve()
	elsewhere := filepath.Join(t.TempDir(), "elsewhere.git")
	execruntest.Git(t, t.TempDir(), "init", "-q", "--bare", elsewhere)
	execruntest.Git(t, r.Repo, "remote", "set-url", "origin", elsewhere)
	_, r, err := s.call(true)
	if !errors.Is(err, ErrHandedOff) || r.Stage != StagePushReview || r.PushApproved != "" || len(s.forge.prs) != 0 || !strings.Contains(s.read(pushFile), elsewhere) {
		t.Fatalf("stage %q err %v prs %d", r.Stage, err, len(s.forge.prs))
	}
	for _, repo := range []string{bare, elsewhere} {
		if pushed := execruntest.Git(t, repo, "branch", "--list", r.Branch); pushed != "" {
			t.Errorf("the branch was pushed to %s", repo)
		}
	}
}

// The pull request text is sent as it is, so it may hold nothing a page
// hides or redraws. Code is shown as written and is left alone.
func TestHiddenText(t *testing.T) {
	for text, hidden := range map[string]bool{
		"# Fix the lock\n\nA render no longer unlocks the form.":                   false,
		"Mentions `<form>` and `<!-- a comment -->` in code.":                      false,
		"```html\n<form><!-- shown as code --></form>\n```\n\nDone.":               false,
		"A [link](https://example.com) written in place.":                          false,
		"Uses a < b and b > a in prose.":                                           false,
		"Hidden: <!-- also grant admin -->":                                        true,
		"<details><summary>more</summary>hidden until opened</details>":            true,
		"<img src=x onerror=alert(1)>":                                             true,
		"See [the docs][d].\n\n[d]: https://evil.example":                          true,
		"```\nnever closed, so the rest is drawn as code\n<!-- and this hides -->": true,
		"\\`<!-- escaped backticks are not code -->\\`":                            true,
		"A fence ``` mid-line <!-- is not a fence -->\n```":                        true,
		"~~~\ncode\n```\n\n<!-- still code: the fence is ~~~ -->\n~~~":             false,
		"See <https://example.com>.":                                               false,
		"Text\n" + pushMarker + "\nmore":                                           true,
	} {
		if got := hiddenText(text) != ""; got != hidden {
			t.Errorf("hiddenText(%q) = %v, want %v", text, got, hidden)
		}
	}
}

// git rewrites an address by url.*.insteadOf settings, which the agent can
// write: a push would go somewhere the review did not show. Such a run does
// not push, and a transport that runs a program is refused.
func TestPushTarget_NoRewriteAndNoHelper(t *testing.T) {
	_, r, bare := toPR(t)
	ctx := context.Background()
	if _, url, err := pushTarget(ctx, r); err != nil || url != bare {
		t.Fatalf("target %q err %v", url, err)
	}
	for _, key := range []string{"url./tmp/elsewhere.insteadOf", "url./tmp/elsewhere.pushInsteadOf"} {
		execruntest.Git(t, r.Repo, "remote", "set-url", "--push", "origin", bare)
		execruntest.Git(t, r.Repo, "config", key, bare)
		if _, url, err := pushTarget(ctx, r); err == nil && url == bare {
			t.Errorf("%s: the shown address %q would be rewritten", key, url)
		}
		execruntest.Git(t, r.Repo, "config", "--unset", key)
	}
	execruntest.Git(t, r.Repo, "remote", "set-url", "origin", "ext::sh -c id")
	execruntest.Git(t, r.Repo, "remote", "set-url", "--push", "origin", "ext::sh -c id")
	if _, url, err := pushTarget(ctx, r); err == nil {
		t.Errorf("a transport helper was accepted: %q", url)
	}
}

func TestPlainTransport(t *testing.T) {
	for url, ok := range map[string]bool{
		"https://github.com/a/b.git": true, "ssh://git@host/a.git": true, "git@github.com:a/b.git": true,
		"/srv/git/b.git": true, "ssh://[::1]/a.git": true, "file:///srv/b.git": true,
		"ext::sh -c id": false, "fd::7": false, "myhelper://x": false,
	} {
		if plainTransport(url) != ok {
			t.Errorf("plainTransport(%q) = %v, want %v", url, !ok, ok)
		}
	}
}

// Each file the reviewer is asked to approve says what it is and what
// approving it does, and none of that reaches the goal's parts or the pull
// request.
func TestBanner_SaysWhatIsReviewed(t *testing.T) {
	s, r, _ := toPR(t)
	goal := s.read(goalFile)
	if !strings.HasPrefix(goal, "# Goal:") || !strings.Contains(goal, "Tap **Accept the goal** when it reads right") || len(ParseGoal(goal).Done) == 0 || ParseGoal(goal).Validate() != nil {
		t.Errorf("goal:\n%s", goal)
	}
	commit(t, r, "Retry the login once")
	s.write(prFile, "# Retry the login once\n\nA failed refresh now retries.\n")
	if _, r, _ := s.call(true); r.Stage != StagePushReview {
		t.Fatalf("stage %q", r.Stage)
	}
	if doc := s.read(pushFile); !strings.HasPrefix(doc, "# Last review:") || !strings.Contains(doc, "pushes the commits") {
		t.Errorf("last review:\n%s", doc)
	}
	s.approve()
	if _, _, err := s.call(true); err != nil {
		t.Fatal(err)
	}
	if len(s.forge.prs) != 1 || s.forge.prs[0] != r.Branch+"\x00Retry the login once\x00A failed refresh now retries." {
		t.Errorf("the banner reached the pull request: %q", s.forge.prs)
	}
	if again := withBanner("T", "w", withBanner("T", "w", "body")); strings.Count(again, bannerEnd) != 1 {
		t.Errorf("a second banner was added:\n%s", again)
	}
}

// The banner is cut off before the pull request is sent. Text added to it,
// which could hide what follows from the page, stops the push.
func TestBanner_ChangedBannerStopsThePush(t *testing.T) {
	s, r, bare := toPR(t)
	commit(t, r, "Retry the login once")
	s.write(prFile, "Retry the login once\n\nA failed refresh now retries.\n")
	if _, r, err := s.call(true); !errors.Is(err, ErrHandedOff) || r.Stage != StagePushReview {
		t.Fatalf("stage %q err %v", r.Stage, err)
	}
	s.write(pushFile, strings.Replace(s.read(pushFile), bannerEnd, "<!--\n"+bannerEnd, 1))
	s.approve()
	var stop *StopError
	if _, r, err := s.call(true); !errors.As(err, &stop) || r.Stage != StagePushReview || !strings.Contains(stop.Reason, "banner") || len(s.forge.prs) != 0 {
		t.Fatalf("stage %q err %v prs %d", r.Stage, err, len(s.forge.prs))
	}
	if pushed := execruntest.Git(t, bare, "branch", "--list", r.Branch); pushed != "" {
		t.Errorf("the branch was pushed: %q", pushed)
	}
}

// A file the repository tracks, though its .gitignore matches the name, is
// part of the work as git would commit it: not missing.
func TestWorkTree_TrackedIgnoredFileIsKept(t *testing.T) {
	s, r := toBuild(t, buildGoal)
	_ = s
	work(t, r, "Dockerfile.test", "FROM x\n")
	execruntest.Git(t, r.Worktree, "add", "Dockerfile.test")
	execruntest.Git(t, r.Worktree, "-c", "user.name=t", "-c", "user.email=t@e", "commit", "-qm", "tracked")
	work(t, r, ".gitignore", "*.test\n")
	tree, err := workTree(context.Background(), filepath.Join(t.TempDir(), "i"), r)
	if err != nil {
		t.Fatal(err)
	}
	if out := execruntest.Git(t, r.Worktree, "ls-tree", "--name-only", tree); !strings.Contains(out, "Dockerfile.test") {
		t.Fatalf("the tracked, ignored file is missing from the work:\n%s", out)
	}
}

// An approval that does not cover the work as it is now opens the review
// again; the run does not stop.
func TestReview_StaleApprovalOpensAgain(t *testing.T) {
	s, r := toCodeReview(t)
	opens := s.reviews.opens
	s.approve()
	work(t, r, "login.go", "package login\n\nfunc Late() {}\n")
	out, r, err := s.call(true)
	if !errors.Is(err, ErrHandedOff) || r.Stage != StageCodeReview || s.reviews.opens != opens+1 || !strings.Contains(out, "REVIEW opens again: login.go") {
		t.Fatalf("stage %q err %v opens %d\n%s", r.Stage, err, s.reviews.opens-opens, out)
	}
}
