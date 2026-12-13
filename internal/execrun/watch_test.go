package execrun

import (
	"context"
	"slices"

	"errors"
	"github.com/livetemplate/prereview/internal/review"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/livetemplate/prereview/internal/execrun/execruntest"
)

// toWatch takes a run to an open pull request it is watching.
func toWatch(t *testing.T) (*session, *Run, string) {
	t.Helper()
	s, r, bare := toPR(t)
	r.NoWatch = false
	if err := s.store.Save(r); err != nil {
		t.Fatal(err)
	}
	commit(t, r, "Retry the login once")
	s.write(prFile, "Retry the login once\n\nIt retries.\n")
	_, r, err := s.ship()
	if !errors.Is(err, ErrHandedOff) || r.Stage != StageWatch || r.PR == "" || r.Pushed == "" || r.PushURL != bare {
		t.Fatalf("after the push: %+v err %v", r, err)
	}
	s.forge.info = PRInfo{State: "OPEN", Head: r.Pushed}
	return s, r, bare
}

func bot(key string) PRItem {
	return PRItem{Key: key, Author: "claude[bot]", Bot: true, Body: "The login leaks."}
}

func remoteHead(t *testing.T, bare string, r *Run) string {
	return execruntest.Git(t, bare, "rev-parse", r.Branch)
}

// A bot's fix that passes the rule is pushed with no review, no reply is
// posted, and the push is told.
func TestWatch_BotFixPushesWithoutReview(t *testing.T) {
	s, r, bare := toWatch(t)
	s.forge.info.Items = []PRItem{bot("c1")}
	out, r, err := s.call(true)
	if !errors.Is(err, ErrHandedOff) || r.Stage != StageFix || !r.BotRound || !strings.Contains(out, "commit\nthe fix") && !strings.Contains(out, "then commit") {
		t.Fatalf("stage %q bot %v err %v\n%s", r.Stage, r.BotRound, err, out)
	}
	opens := s.reviews.opens
	work(t, r, "login.go", "package login\n\nfunc Close() {}\n")
	commit(t, r, "Close the login")
	fixed := execruntest.Git(t, r.Worktree, "rev-parse", "HEAD")
	out, r, err = s.call(true)
	if !errors.Is(err, ErrHandedOff) || r.Stage != StageWatch || r.Pushed != fixed || r.Rounds != 1 || s.reviews.opens != opens {
		t.Fatalf("stage %q pushed %q err %v\n%s", r.Stage, r.Pushed, err, out)
	}
	if remoteHead(t, bare, r) != fixed || len(s.forge.comments) != 0 || !strings.Contains(out, "without a review") {
		t.Errorf("head %s comments %v\n%s", remoteHead(t, bare, r), s.forge.comments, out)
	}
	if last := s.notes.notices[len(s.notes.notices)-1]; !strings.Contains(last.Summary, "without a review") {
		t.Errorf("not told: %+v", last)
	}
	// The merge page shows what was pushed unseen.
	s.forge.info.Head = fixed
	if _, r, _ = s.call(true); r.Stage != StageMerge {
		t.Fatalf("stage %q", r.Stage)
	}
	if page := s.read(mergeFile); !strings.Contains(page, "Pushed without your review") || !strings.Contains(page, "+func Close() {}") {
		t.Errorf("the merge page hides the unreviewed push:\n%s", page)
	}
}

// A fix round's code review starts at the last commit the reviewer approved:
// it lists the round's files and a bot's fix pushed unseen, and nothing the
// reviewer approved before.
func TestFixRound_ReviewBase(t *testing.T) {
	s, r, _ := toWatch(t)
	approved := r.Pushed
	if r.Reviewed != approved {
		t.Fatalf("reviewed %q, pushed %q", r.Reviewed, approved)
	}
	s.forge.info.Items = []PRItem{bot("c1")}
	s.call(true)
	work(t, r, "close.go", "package login\n\nfunc Close() {}\n")
	commit(t, r, "Close the login")
	if _, r, _ = s.call(true); r.Pushed == approved || r.Reviewed != approved {
		t.Fatalf("the bot's fix: pushed %q reviewed %q", r.Pushed, r.Reviewed)
	}
	s.forge.info.Head = r.Pushed
	s.forge.info.Items = append(s.forge.info.Items, PRItem{Key: "c2", Author: "sam", Body: "Say why it retries."})
	if _, r, _ = s.call(true); r.Stage != StageFix || r.BotRound {
		t.Fatalf("stage %q bot %v", r.Stage, r.BotRound)
	}
	work(t, r, "why.go", "package login\n\n// Why: the first try can fail.\n")
	if _, r, _ = s.call(true); r.Stage != StageCodeReview {
		t.Fatalf("stage %q", r.Stage)
	}
	if base := s.reviews.bases[len(s.reviews.bases)-1]; base != approved {
		t.Errorf("the review starts at %q, not the last approved commit %q", base, approved)
	}
	files, err := changedFiles(context.Background(), r, r.from())
	if slices.Sort(files); err != nil || !slices.Equal(files, []string{"close.go", "why.go"}) {
		t.Errorf("the review lists %v (%v), want the bot's fix and the round's file", files, err)
	}
}

// Each reason a bot fix goes to the reviewer: nothing is pushed.
func TestWatch_BotRule(t *testing.T) {
	for name, c := range map[string]struct {
		do   func(t *testing.T, s *session, r *Run)
		want string
	}{
		"a CI file": {func(t *testing.T, s *session, r *Run) {
			work(t, r, ".github/workflows/ci.yml", "on: push\n")
			commit(t, r, "ci")
		}, "runs code on a server"},
		"a failing check": {func(t *testing.T, s *session, r *Run) { _ = os.Remove(r.Worktree + "/done.txt"); commit(t, r, "rm") }, "does not pass"},
		"a decision": {func(t *testing.T, s *session, r *Run) {
			work(t, r, "login.go", "package login // x\n")
			commit(t, r, "x")
			s.write(decisionsFile, "- chose one\n")
		}, "noted a decision"},
		"a reply": {func(t *testing.T, s *session, r *Run) {
			work(t, r, "login.go", "package login // y\n")
			commit(t, r, "y")
			s.write(repliesFile, "Done.\n")
		}, "a reply"},
		"not committed": {func(t *testing.T, s *session, r *Run) { work(t, r, "login.go", "package login // z\n") }, "not all of the fix"},
	} {
		t.Run(name, func(t *testing.T) {
			s, r, bare := toWatch(t)
			pushed := r.Pushed
			s.forge.info.Items = []PRItem{bot("c1")}
			_, r, _ = s.call(true)
			c.do(t, s, r)
			out, r, _ := s.call(true)
			if !strings.Contains(out, "needs your review") || !strings.Contains(out, c.want) || r.Pushed != pushed || remoteHead(t, bare, r) != pushed {
				t.Fatalf("stage %q pushed %q\n%s", r.Stage, r.Pushed, out)
			}
		})
	}
}

// A person's comment, even one called "claude", pushes nothing until the
// reviewer has approved the change and the reply.
func TestWatch_ReplyNeedsApproval(t *testing.T) {
	s, r, bare := toWatch(t)
	pushed := r.Pushed
	s.forge.info.Items = []PRItem{bot("c1"), {Key: "c2", Author: "claude", Body: "Why retry?"}}
	_, r, _ = s.call(true)
	if r.Stage != StageFix || r.BotRound {
		t.Fatalf("stage %q bot %v", r.Stage, r.BotRound)
	}
	work(t, r, "login.go", "package login\n\nfunc Why() {}\n")
	s.write(repliesFile, "Because the first try can fail.\n")
	_, r, _ = s.call(true)
	if r.Stage != StageCodeReview {
		t.Fatalf("stage %q", r.Stage)
	}
	if s.reviews.bases[len(s.reviews.bases)-1] != pushed {
		t.Errorf("the review shows the whole pull request, not what is new")
	}
	s.approve()
	_, r, _ = s.call(true)
	commit(t, r, "Say why")
	s.write(prFile, "Retry the login once\n\nIt retries, and says why.\n")
	_, r, _ = s.call(true)
	if r.Stage != StagePushReview || len(s.forge.comments) != 0 || remoteHead(t, bare, r) != pushed {
		t.Fatalf("before the last review: stage %q comments %v", r.Stage, s.forge.comments)
	}
	if page := s.read(pushFile); !strings.Contains(page, replyHeading) || !strings.Contains(page, "Because the first try can fail.") {
		t.Fatalf("the reply is not on the page:\n%s", page)
	}
	s.approve()
	_, r, err := s.call(true)
	if !errors.Is(err, ErrHandedOff) || r.Stage != StageWatch || remoteHead(t, bare, r) == pushed || len(s.forge.comments) != 1 || len(s.forge.prs) != 1 || len(s.forge.edits) != 1 {
		t.Fatalf("stage %q err %v comments %v prs %d edits %d", r.Stage, err, s.forge.comments, len(s.forge.prs), len(s.forge.edits))
	}
}

// What has been dealt with is not worked again, the rounds have a limit, and a
// commit someone else pushed is never pushed over.
func TestWatch_RoundLimitAndOthersCommits(t *testing.T) {
	s, r, _ := toWatch(t)
	r.Rounds, r.Seen = DefaultMaxRounds, []string{"c1"}
	if err := s.store.Save(r); err != nil {
		t.Fatal(err)
	}
	s.forge.info.Items = []PRItem{bot("c1"), bot("c2")}
	if _, r, _ = s.call(true); r.Stage != StagePaused || !strings.Contains(r.PausedReason, "the limit") {
		t.Fatalf("stage %q %s", r.Stage, r.PausedReason)
	}

	// The pause at the limit offers to carry on with no limit; picked, the run
	// watches again and keeps fixing past the old limit.
	q := s.reviews.asked[len(s.reviews.asked)-1].Steps[0]
	if !slices.ContainsFunc(q.Options, func(o review.QuestionOption) bool { return o.Label == noRoundLimit }) || q.Recommended != nil {
		t.Fatalf("no way out of the limit: %+v", q)
	}
	s.reviews.picked = []string{noRoundLimit}
	if _, r, _ = s.call(true); r.MaxRounds != "0" || r.Stage == StagePaused {
		t.Fatalf("no limit: stage %q max %q %s", r.Stage, r.MaxRounds, r.PausedReason)
	}
	if (Deps{}).atRoundLimit(&Run{PausedAt: StageWatch, Rounds: 100, MaxRounds: "0"}) {
		t.Error("a run with no limit is at it")
	}

	// --max-rounds sets the run's own limit.
	s, r, _ = toWatch(t)
	if err := s.store.SetMaxRounds(s.id, "1"); err != nil {
		t.Fatal(err)
	}
	r, _ = s.store.Load(s.id)
	r.Rounds, r.Seen = 1, []string{"c1"}
	if err := s.store.Save(r); err != nil {
		t.Fatal(err)
	}
	s.forge.info.Items = []PRItem{bot("c1"), bot("c2")}
	if _, r, _ = s.call(true); r.Stage != StagePaused || !strings.Contains(r.PausedReason, "1 round of fixes, the limit") {
		t.Fatalf("--max-rounds 1: stage %q %s", r.Stage, r.PausedReason)
	}

	s, r, _ = toWatch(t)
	s.forge.info.Head = "0123456789abcdef"
	var stop *StopError
	if _, r, err := s.call(true); !errors.As(err, &stop) || r.Stage != StageWatch || !strings.Contains(stop.Reason, "did not push") {
		t.Fatalf("stage %q err %v", r.Stage, err)
	}
}

// Nothing new: the merge is put to the reviewer. Declining leaves it open.
// Approving updates the text, merges that commit, and removes the branch and a
// clean worktree.
func TestMerge_OnlyWhenApprovedThenCleansUp(t *testing.T) {
	s, r, bare := toWatch(t)
	_, r, err := s.call(true)
	if !errors.Is(err, ErrHandedOff) || r.Stage != StageMerge || len(s.forge.merged) != 0 {
		t.Fatalf("stage %q err %v", r.Stage, err)
	}
	s.reviews.state = ReviewEndedUnapproved
	if _, r, _ = s.call(true); r.Stage != StageWatch || len(s.forge.merged) != 0 || r.MergeDeclined != r.Pushed {
		t.Fatalf("declined: stage %q", r.Stage)
	}
	r.MergeDeclined = ""
	if err := s.store.Save(r); err != nil {
		t.Fatal(err)
	}
	_, r, _ = s.call(true)
	if r.Stage != StageMerge {
		t.Fatalf("stage %q", r.Stage)
	}
	pushed := r.Pushed
	s.approvePage(mergeFile)
	out, r, err := s.call(true)
	if err != nil || r.Stage != StageDone || len(s.forge.merged) != 1 || !strings.HasPrefix(s.forge.merged[0], pushed) {
		t.Fatalf("stage %q err %v merged %v\n%s", r.Stage, err, s.forge.merged, out)
	}
	if _, err := os.Stat(r.Worktree); !os.IsNotExist(err) {
		t.Errorf("the worktree stays:\n%s", out)
	}
	if left := execruntest.Git(t, bare, "branch", "--list", r.Branch); left != "" {
		t.Errorf("the remote branch stays: %q", left)
	}
}

// Merge now opens the merge page while a comment waits and checks run: the
// page lists them, and an approval merges, as the reviewer chose with them in
// view. Only something the page did not list sends the run back to watch.
func TestMerge_WhatThePageListedDoesNotStopIt(t *testing.T) {
	for _, late := range []bool{false, true} {
		s, r, _ := toWatch(t)
		r.Stage, r.Handed = StageMerge, false // as Merge now on the run page leaves it
		if err := s.store.Save(r); err != nil {
			t.Fatal(err)
		}
		// The second comment tries to hide the lines after it on the page.
		s.forge.info.Items, s.forge.info.Pending = []PRItem{{Key: "c0", Author: "mallory", Body: "<!-- `x`"}, bot("c1")}, true
		if _, r, _ = s.call(true); r.Stage != StageMerge {
			t.Fatalf("no merge page: stage %q", r.Stage)
		}
		page := s.read(mergeFile)
		if !strings.Contains(page, "Not dealt with yet") || !strings.Contains(page, "`claude[bot]`: `The login leaks.`") || !strings.Contains(page, "`mallory`: `<!-- 'x'`") || !strings.Contains(page, "still running") {
			t.Fatalf("the merge page does not list what waits:\n%s", page)
		}
		if late {
			s.forge.info.Items = append(s.forge.info.Items, PRItem{Key: "c2", Author: "sam", Body: "Wait."})
		}
		s.approvePage(mergeFile)
		out, r, _ := s.call(true)
		switch {
		case !late && (r.Stage != StageDone || len(s.forge.merged) != 1):
			t.Errorf("listed only: stage %q merged %v\n%s", r.Stage, s.forge.merged, out)
		case late && (len(s.forge.merged) != 0 || !strings.Contains(out, "something new")):
			t.Errorf("a comment after the page: stage %q merged %v\n%s", r.Stage, s.forge.merged, out)
		}
	}
}

// A worktree holding a file that is in no commit is kept.
func TestMerge_KeepsAWorktreeWithOtherFiles(t *testing.T) {
	s, r, _ := toWatch(t)
	work(t, r, "notes.txt", "mine\n")
	s.forge.info.State = "MERGED"
	out, r, err := s.call(true)
	if err != nil || r.Stage != StageDone || !strings.Contains(out, "KEPT") {
		t.Fatalf("stage %q err %v\n%s", r.Stage, err, out)
	}
	if _, err := os.Stat(r.Worktree + "/notes.txt"); err != nil {
		t.Errorf("the file is gone: %v", err)
	}
}

// A point the agent leaves, and a person it answers with nothing, both reach
// the reviewer instead of being dropped.
func TestWatch_NothingIsDroppedSilently(t *testing.T) {
	s, r, _ := toWatch(t)
	s.forge.info.Items = []PRItem{{Key: "c9", Author: "sam", Body: "Why?"}}
	s.call(true)
	if _, r, _ = s.call(true); r.Stage != StagePaused || !strings.Contains(r.PausedReason, "A person wrote") {
		t.Fatalf("a person, nothing done: stage %q", r.Stage)
	}
	s, r, _ = toWatch(t)
	s.forge.info.Items = []PRItem{bot("c1")}
	s.call(true)
	s.write(decisionsFile, "- two designs; not chosen\n")
	if _, r, _ = s.call(true); r.Stage != StagePaused || !strings.Contains(r.PausedReason, "left a point") {
		t.Fatalf("a bot point left open: stage %q", r.Stage)
	}
	// The reviewer reads the note itself, not where it is kept.
	if r.PausedNote != "- two designs; not chosen\n" || strings.Contains(r.PausedReason, "/") {
		t.Errorf("note %q, reason %q", r.PausedNote, r.PausedReason)
	}
	// The pause on the pull request says how it stands, and each answer does
	// what its option says: keep watching, merge, or work for the agent when
	// the reviewer typed or picked one of the agent's own choices.
	s.page = true
	for _, c := range []struct {
		name  string
		pick  string
		typed string
		agent string // the pick on the agent's own question; "" when it asked none
		want  Stage
	}{
		{"keep watching", keepWatching, "", "", StageWatch},
		{"merge now", mergeNow, "", "", StageMerge},
		{"typed", keepWatching, "take design 2", "", StageBuild},
		{"the agent's choice", keepWatching, "", "Invert the field", StageBuild},
		{"the agent's choice declined", keepWatching, "", leaveAsIs, StageWatch},
	} {
		s.write(decisionsFile, "- two designs; not chosen\n- "+c.name+"\n")
		r.Stage, r.PausedAt, r.PausedReason, r.AgentAsk = StagePaused, StageFix, "The agent left a point.", nil
		if c.agent != "" {
			r.AgentAsk = []review.QuestionStep{{ID: "agent-1", Header: "Design", Prompt: "Which design?", Options: []review.QuestionOption{{Label: "Invert the field"}, {Label: "Change WithHTTP"}}}}
		}
		if err := s.store.Save(r); err != nil {
			t.Fatal(err)
		}
		var q review.QuestionSet
		before := len(s.store.Timeline(s.id))
		answered := make(chan error, 1)
		go func() {
			deadline := time.Now().Add(10 * time.Second)
			for time.Now().Before(deadline) {
				var ok bool
				if q, ok = s.store.PendingQuestion(s.id); ok {
					answered <- s.store.AnswerQuestion(s.id, q.ID, func(step string) StepPick {
						if step == pausedStep {
							return StepPick{Picked: []string{c.pick}, Typed: c.typed}
						}
						return StepPick{Picked: []string{c.agent}}
					})
					return
				}
				time.Sleep(5 * time.Millisecond)
			}
			answered <- errors.New("the run never asked on its page")
		}()
		out, got, _ := s.call(false)
		if err := <-answered; err != nil {
			t.Fatalf("%s: %v (stage %s)\n%s", c.name, err, got.Stage, out)
		}
		// The first stage the run records after the answer.
		var next Stage
		for _, e := range s.store.Timeline(s.id)[before:] {
			if e.Stage != "" && e.Stage != StagePaused {
				next = e.Stage
				break
			}
		}
		if next != c.want {
			t.Errorf("%s: the run went to %q, want %s (now %s)\n%s", c.name, next, c.want, got.Stage, out)
		}
		step := q.Steps[len(q.Steps)-1]
		var labels []string
		for _, o := range step.Options {
			labels = append(labels, o.Label)
		}
		if !strings.HasPrefix(step.Prompt, "Paused on "+prName(r.PR)+" · no comment waits for a change · checks pass.") || strings.Join(labels, "|") != strings.Join([]string{keepWatching, mergeNow, changeGoal, abandonRun}, "|") {
			t.Errorf("%s: the question reads %q with %q", c.name, step.Prompt, labels)
		}
		if c.agent != "" && q.Steps[0].Options[len(q.Steps[0].Options)-1].Label != leaveAsIs {
			t.Errorf("%s: the agent's question cannot be declined: %+v", c.name, q.Steps[0].Options)
		}
		r = got
	}
}

// Untracked files are seen even where git is set to hide them, and a branch
// with more than was pushed is not deleted.
func TestMerge_HiddenUntrackedAndNewCommitsAreKept(t *testing.T) {
	s, r, _ := toWatch(t)
	execruntest.Git(t, r.Repo, "config", "status.showUntrackedFiles", "no")
	work(t, r, "notes.txt", "mine\n")
	s.forge.info.State = "MERGED"
	if out, _, _ := s.call(true); !strings.Contains(out, "KEPT   the worktree") {
		t.Fatalf("removed with an untracked file:\n%s", out)
	}
	s, r, _ = toWatch(t)
	work(t, r, "later.txt", "x\n")
	commit(t, r, "after the push")
	s.forge.info.State = "MERGED"
	out, r, _ := s.call(true)
	if !strings.Contains(out, "holds more than was pushed") || execruntest.Git(t, r.Repo, "branch", "--list", r.Branch) == "" {
		t.Fatalf("the branch was deleted:\n%s", out)
	}
}

func TestForgeItems_ChecksAndEditedReviews(t *testing.T) {
	one, err := parseItems("v", []byte(`[[{"id":3,"body":"a","submitted_at":"t","user":{"login":"claude","type":"User"}}]]`))
	if err != nil || len(one) != 1 || one[0].Bot {
		t.Fatalf("%v %+v", err, one)
	}
	two, _ := parseItems("v", []byte(`[[{"id":3,"body":"b","submitted_at":"t","user":{"login":"x","type":"Bot"}}]]`))
	if two[0].Key == one[0].Key || !two[0].Bot {
		t.Errorf("an edited review keeps its key: %q", two[0].Key)
	}
}

// Review the code on the page's question opens the same question in a review
// of the whole branch, where Carry on hands the reviewer's comments to the
// agent, and the merge options say comments are not acted on.
func TestPausedOnPR_ReviewTheCode(t *testing.T) {
	for pick, want := range map[string]Stage{giveInstructions: StageBuild, mergeNow: StageMerge} {
		t.Run(pick, func(t *testing.T) { reviewTheCode(t, pick, want) })
	}
}

func reviewTheCode(t *testing.T, pick string, want Stage) {
	s, r, _ := toWatch(t)
	s.forge.info.Items = []PRItem{bot("c1")}
	s.call(true)
	s.write(decisionsFile, "- two designs; not chosen\n")
	if _, r, _ = s.call(true); r.Stage != StagePaused {
		t.Fatalf("no pause: stage %q", r.Stage)
	}
	s.page = true
	opened := len(s.reviews.bases)
	asked := make(chan error, 1)
	go func() {
		deadline := time.Now().Add(10 * time.Second)
		for time.Now().Before(deadline) {
			if q, ok := s.store.PendingQuestion(s.id); ok {
				asked <- s.store.ReviewQuestion(s.id, q.ID)
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
		asked <- errors.New("the run never asked on its page")
	}()
	out, got, _ := s.call(false)
	if err := <-asked; err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if len(s.reviews.bases) != opened+1 || s.reviews.bases[opened] != r.Base {
		t.Fatalf("the review of the code was not opened on the branch's base %s: %v\n%s", r.Base, s.reviews.bases[opened:], out)
	}
	q := s.reviews.asked[len(s.reviews.asked)-1]
	var labels []string
	for _, o := range q.Steps[len(q.Steps)-1].Options {
		labels = append(labels, o.Label)
	}
	if strings.Join(labels, "|") != strings.Join([]string{giveInstructions, keepWatching, mergeNow, abandonRun}, "|") {
		t.Errorf("the review's question offers %q", labels)
	}
	if got.Stage != StagePaused || !got.PausedOnPR {
		t.Fatalf("the run does not wait on the review's answer: stage %s\n%s", got.Stage, out)
	}
	// The answer is read on the next call, after the hand-off.
	s.reviews.picked = []string{pick}
	out, got, err := s.call(true)
	if err != nil && !errors.Is(err, ErrHandedOff) {
		t.Fatalf("the answer: %v\n%s", err, out)
	}
	if got.Stage != want || (want == StageBuild && !strings.Contains(out, "comments --out")) {
		t.Errorf("%s in the review: stage %s, want %s\n%s", pick, got.Stage, want, out)
	}
	if got.PausedOnPR {
		t.Error("the pause's pull request mark outlived the pause")
	}
}
