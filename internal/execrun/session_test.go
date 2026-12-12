package execrun

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/livetemplate/prereview/internal/execrun/execruntest"
	"github.com/livetemplate/prereview/internal/review"
)

// fakeReviews stands in for the review server and its store. The test ends
// the review, and answers its questions, by setting the fields.
type fakeReviews struct {
	opens      int
	asked      []review.QuestionSet
	state      ReviewState
	approved   map[string]string // what the review recorded at approval
	picked     []string
	typed      string
	stackTyped string // a stack command the reviewer typed
	// steps answers a question step by its id, over picked and typed.
	steps   map[string][]string
	bases   []string // the git base each review was opened with
	outs    []string // where each review was told to keep its store
	targets []string // what each review showed
	events  []ReviewEvents
	watches int
	acks    []string // what exec told the reviewer on a question's card
}

func (f *fakeReviews) Open(_ context.Context, o OpenRequest) (Review, error) {
	f.opens++
	f.bases = append(f.bases, o.Base)
	f.outs = append(f.outs, o.Out)
	f.targets = append(f.targets, o.Target)
	f.state, f.picked, f.typed = ReviewOpen, nil, "" // a review that is opened again is open and unanswered
	return Review{Ready: "http://127.0.0.1:1/?token=t", Store: filepath.Join(filepath.Dir(o.Target), ".prereview")}, nil
}

func (f *fakeReviews) Ask(_ string, set review.QuestionSet) error {
	f.asked = append(f.asked, set)
	return nil
}

func (f *fakeReviews) Settle(string) error { return nil }

func (f *fakeReviews) Answer(string, string) ([]string, string, error) {
	return f.picked, f.typed, nil
}

func (f *fakeReviews) StepAnswer(_, _, step string) ([]string, string, error) {
	if picked, ok := f.steps[step]; ok {
		return picked, "", nil
	}
	if step == "judge" {
		return nil, "", nil // a brief card is answered only when the test says so
	}
	if step == stackStep {
		return f.picked, f.stackTyped, nil
	}
	return f.picked, f.typed, nil
}

// Watch plays the review's event log: each call returns the next of events,
// and the review has ended once they run out.
func (f *fakeReviews) Watch(context.Context, string, int) (ReviewEvents, error) {
	f.watches++
	if len(f.events) == 0 {
		return ReviewEvents{Seq: f.watches, Ended: true}, nil
	}
	ev := f.events[0]
	f.events = f.events[1:]
	ev.Seq = f.watches
	return ev, nil
}

func (f *fakeReviews) Acknowledge(_ context.Context, _, id, body string) error {
	f.acks = append(f.acks, id+": "+body)
	return nil
}

func (f *fakeReviews) Outcome(string) (ReviewOutcome, error) {
	return ReviewOutcome{State: f.state, Files: f.approved}, nil
}

// fakeForge records the pull requests it is asked to open.
type fakeForge struct {
	// notHost: the fake serves no remote, so runs push their branch.
	notHost bool
	prs     []string
	// The pull request after it opens.
	info            PRInfo
	byDir           map[string]PRInfo // per worktree, for a run of several
	comments, edits []string
	merged          []string
	reruns          []string
}

func (f *fakeForge) Hosts(string) bool { return !f.notHost }

func (f *fakeForge) PR(_ context.Context, dir, _ string) (PRInfo, error) {
	if info, ok := f.byDir[dir]; ok {
		return info, nil
	}
	return f.info, nil
}

func (f *fakeForge) Comment(_ context.Context, _, _, body string) (string, error) {
	f.comments = append(f.comments, body)
	key := "cown" + strconv.Itoa(len(f.comments))
	f.info.Items = append(f.info.Items, PRItem{Key: key, Author: "me", Body: body})
	return key, nil
}

func (f *fakeForge) EditPR(_ context.Context, _, _, title, body string) error {
	f.edits = append(f.edits, title+"\x00"+body)
	return nil
}

func (f *fakeForge) RerunFailed(_ context.Context, dir, head string) error {
	f.reruns = append(f.reruns, head)
	return nil
}

func (f *fakeForge) Merge(_ context.Context, dir, _, head, subject string) error {
	f.merged = append(f.merged, head+" "+subject)
	f.info.State = "MERGED"
	if info, ok := f.byDir[dir]; ok {
		info.State = "MERGED"
		f.byDir[dir] = info
	}
	return nil
}

func (*fakeForge) Issue(context.Context, string) (string, string, error) {
	return "Login fails after refresh", "Steps: sign in, wait an hour.", nil
}

func (f *fakeForge) OpenPR(_ context.Context, _, _, branch, title, body string) (string, error) {
	f.prs = append(f.prs, branch+"\x00"+title+"\x00"+body)
	return "https://github.com/acme/app/pull/431", nil
}

// fakeNotifier records what the reviewer would be told.
type fakeNotifier struct{ notices []Notice }

func (f *fakeNotifier) Notify(_ context.Context, n Notice) error {
	f.notices = append(f.notices, n)
	return nil
}

// session is one run driven the way an agent in a session drives it.
type session struct {
	t         *testing.T
	quiet     time.Duration // the watch's quiet limit; 0 is the default
	store     Store
	reviews   *fakeReviews
	forge     *fakeForge
	notes     *fakeNotifier
	id        string
	out       bytes.Buffer
	stopped   []string // the review stores exec stopped the server of
	lib       string   // the library learnings go to; empty learns nothing
	noQuiz    bool     // the last review is approved with no quiz written or answered
	quizBlock bool     // the reviewer's quiz: block setting
	trackers  []Tracker
	check     func(name, text string) []string
	page      bool // the run has a page, where a stop that changed nothing asks
}

func newSession(t *testing.T, input string, o Options) *session {
	t.Helper()
	s := &session{t: t, store: newStore(t), reviews: &fakeReviews{}, forge: &fakeForge{}, notes: &fakeNotifier{}}
	r, err := s.store.Create(execruntest.GitRepo(t), input, o)
	if err != nil {
		t.Fatal(err)
	}
	s.id = r.ID
	// These tests drive the goal-first order, which a run started before the
	// plan came first still follows. planfirst_test.go drives the new one.
	r.PlanFirst = false
	// And they end at the open pull request; watch_test.go drives what follows.
	r.NoWatch = true
	if err := s.store.Save(r); err != nil {
		t.Fatal(err)
	}
	return s
}

// call is one `prereview exec` invocation: next says the task is done. It
// returns what was printed and the run as saved.
func (s *session) call(next bool) (string, *Run, error) {
	s.t.Helper()
	s.out.Reset()
	d := Deps{Store: s.store, Out: &s.out, Agent: Session{Out: &s.out}, Forge: s.forge, Reviews: s.reviews, Notifier: s.notes, Next: next, Poll: time.Millisecond, Quiet: s.quiet, Library: s.lib, Check: s.check, QuizBlock: s.quizBlock, Trackers: s.trackers,
		StopReview: func(store string) { s.stopped = append(s.stopped, store) }}
	if s.page {
		d.Page = func(*Run) (Review, error) { return Review{Ready: "http://100.64.0.1:4000/?token=page"}, nil }
	}
	_, err := Machine{Store: s.store, Out: &s.out, Actions: Actions(d), Resume: d.ResumeCommand}.Drive(context.Background(), s.id)
	saved, lerr := s.store.Load(s.id)
	if lerr != nil {
		s.t.Fatal(lerr)
	}
	return s.out.String(), saved, err
}

// approve is the reviewer tapping the next step's button: the review records the
// content of the files it shows as they are at that moment. A code review
// shows the work; the goal and plan reviews show their one file.
func (s *session) approve() {
	s.t.Helper()
	s.reviews.state, s.reviews.approved = ReviewApproved, map[string]string{}
	r, err := s.store.Load(s.id)
	if err != nil {
		s.t.Fatal(err)
	}
	if r.Stage == StageCodeReview {
		// One review of several repositories shows each under its name.
		at, prefix := []int{r.At}, func(*Run) string { return "" }
		if r.oneReview() {
			at, prefix = nil, func(r *Run) string { return r.Name + "/" }
			for i := range r.Repos() {
				at = append(at, i)
			}
		}
		for _, i := range at {
			err := r.on(i, func() error {
				work, werr := workState(context.Background(), r)
				for path, hash := range work {
					s.reviews.approved[prefix(r)+path] = hash
				}
				return werr
			})
			if err != nil {
				s.t.Fatal(err)
			}
		}
		return
	}
	for _, name := range []string{goalFile, planFile, pushFile} {
		if data, err := os.ReadFile(filepath.Join(s.store.Dir(s.id), name)); err == nil {
			s.reviews.approved[name] = hashBytes(data)
		}
	}
	// A last review is approved after its quiz: the agent wrote one, and the
	// reviewer answered it.
	if r.Stage == StagePushReview && r.ReviewStore != "" && !s.noQuiz {
		s.answeredQuiz(r.ReviewStore, 0)
	}
}

// answeredQuiz writes a one-question quiz into the review at store, answered
// with choice (the right answer is 0).
func (s *session) answeredQuiz(store string, choice int) {
	s.t.Helper()
	if err := os.MkdirAll(store, 0o700); err != nil {
		s.t.Fatal(err)
	}
	q := review.Quiz{ID: "q1", File: pushFile, Questions: []review.Question{{ID: "a", Kind: "line", Probe: "rationale", Prompt: "Why?", Options: []string{"right", "wrong"}, Answer: 0, Why: "Because.", FromLine: 1, ToLine: 1, Side: "new"}}}
	if err := review.AppendJSONL(filepath.Join(store, review.QuizFileName), q); err != nil {
		s.t.Fatal(err)
	}
	if err := review.AppendJSONL(filepath.Join(store, review.QuizAnswersFileName), review.QuizAnswer{QuizID: "q1", QuestionID: "a", Choice: choice, At: 1}); err != nil {
		s.t.Fatal(err)
	}
}

func (s *session) write(name, text string) {
	s.t.Helper()
	if err := os.WriteFile(filepath.Join(s.store.Dir(s.id), name), []byte(text), 0o600); err != nil {
		s.t.Fatal(err)
	}
}

func (s *session) read(name string) string {
	s.t.Helper()
	data, err := os.ReadFile(filepath.Join(s.store.Dir(s.id), name))
	if err != nil {
		s.t.Fatal(err)
	}
	return string(data)
}

// TestSession_HandOffAndNext: a stage prints DO once and marks the run as
// handed; `next` checks what the agent left and moves on; a plain resume
// prints the task again.
func TestSession_HandOffAndNext(t *testing.T) {
	s := newSession(t, "https://github.com/acme/app/issues/412", Options{})

	out, r, err := s.call(false)
	if !errors.Is(err, ErrHandedOff) || r.Stage != StageGoalDraft || !r.Handed {
		t.Fatalf("first call: stage %q handed %v err %v", r.Stage, r.Handed, err)
	}
	// Every task ends with what to do when exec cannot be reached: stop, and
	// do not do the run's work outside it.
	if !strings.Contains(out, "stop and") || !strings.Contains(out, "outside it") {
		t.Errorf("the task does not say to stop when exec fails:\n%s", out)
	}
	if !strings.Contains(out, "DO     goal-draft") || !strings.Contains(out, "Then run:  prereview exec next "+s.id) {
		t.Errorf("first call printed:\n%s", out)
	}
	// The issue was fetched into the task file the draft reads.
	if data, _ := os.ReadFile(filepath.Join(s.store.Dir(s.id), inputFile)); !strings.Contains(string(data), "# Login fails after refresh") {
		t.Errorf("input.md = %q", data)
	}

	// Resume, not next: the same task again, and no second worktree or run.
	out, r, err = s.call(false)
	if !errors.Is(err, ErrHandedOff) || r.Stage != StageGoalDraft || !strings.Contains(out, "DO     goal-draft") {
		t.Fatalf("resume: stage %q err %v\n%s", r.Stage, err, out)
	}

	// The agent writes the goal and says so: on to the review, which opens.
	s.write(goalFile, sampleGoal)
	out, r, err = s.call(true)
	if !errors.Is(err, ErrHandedOff) || r.Stage != StageGoalReview || !r.Handed || r.ReviewStore == "" {
		t.Fatalf("after the goal: %+v err %v", r, err)
	}
	for _, want := range []string{"READY  http://127.0.0.1:1/?token=t", "STORE  " + r.ReviewStore, "DO     goal-review"} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in:\n%s", want, out)
		}
	}
	// The reviewer is shown the commands that will run, on the "Done when" line.
	if len(s.reviews.asked) != 1 || s.reviews.asked[0].FromLine != ParseGoal(s.read(goalFile)).DoneLine || s.reviews.asked[0].FromLine <= 5 || !strings.Contains(s.reviews.asked[0].Steps[0].Prompt, "`go test ./auth/...`, `make lint`") {
		t.Errorf("checks question = %+v", s.reviews.asked)
	}
}

// TestSession_NextWithoutOutputRepeatsTheTask: `next` with no goal, or one the
// review would refuse, prints what is wrong with the task and stays.
func TestSession_NextWithoutOutputRepeatsTheTask(t *testing.T) {
	s := newSession(t, "fix the login", Options{})
	s.call(false)

	out, r, err := s.call(true)
	if !errors.Is(err, ErrHandedOff) || r.Stage != StageGoalDraft || !strings.Contains(out, "There is no goal at") {
		t.Fatalf("no goal: stage %q err %v\n%s", r.Stage, err, out)
	}

	s.write(goalFile, "## Done when\n- it works\n\n1. Add a retry\n")
	out, r, err = s.call(true)
	if !errors.Is(err, ErrHandedOff) || r.Stage != StageGoalDraft {
		t.Fatalf("bad goal: stage %q err %v", r.Stage, err)
	}
	for _, want := range []string{"The last attempt was not accepted", `no "Must stay true" part`, "reads as a step"} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in:\n%s", want, out)
		}
	}
	// The draft had no exit; one was added without touching the rest.
	if data, _ := os.ReadFile(filepath.Join(s.store.Dir(s.id), goalFile)); !strings.Contains(string(data), "## Stop and ask when") {
		t.Errorf("goal.md has no exit:\n%s", data)
	}
	if s.reviews.opens != 0 {
		t.Error("a review opened on a goal that cannot be approved")
	}
}

// toGoalReview takes a session to the open goal review.
func toGoalReview(t *testing.T, o Options) *session {
	t.Helper()
	s := newSession(t, "fix the login", o)
	s.call(false)
	s.write(goalFile, sampleGoal)
	if _, r, _ := s.call(true); r.Stage != StageGoalReview {
		t.Fatalf("stage %q, want goal-review", r.Stage)
	}
	return s
}

// TestGate_OnlyApprovedAdvances: an open review, and one ended without
// approval, both leave the run at the review.
func TestGate_OnlyApprovedAdvances(t *testing.T) {
	s := toGoalReview(t, Options{})

	// Still open: stay, and do not open a second review over the first.
	out, r, err := s.call(true)
	var stop *StopError
	if !errors.As(err, &stop) || r.Stage != StageGoalReview || !strings.Contains(stop.Reason, "still open") || s.reviews.opens != 1 {
		t.Fatalf("open review: stage %q opens %d err %v\n%s", r.Stage, s.reviews.opens, err, out)
	}

	// Ended without approval: stop, and say how to open it again.
	s.reviews.state = ReviewEndedUnapproved
	_, r, err = s.call(true)
	if !errors.As(err, &stop) || r.Stage != StageGoalReview || !strings.Contains(stop.Reason, "without approving") {
		t.Fatalf("unapproved end: stage %q err %v", r.Stage, err)
	}
	// Resume opens it again; the old `end` no longer counts.
	if _, _, err = s.call(false); !errors.Is(err, ErrHandedOff) || s.reviews.opens != 2 {
		t.Fatalf("reopen: opens %d err %v", s.reviews.opens, err)
	}
	if _, r, err = s.call(true); !errors.As(err, &stop) || r.Stage != StageGoalReview {
		t.Fatalf("reopened review read as ended: stage %q err %v", r.Stage, err)
	}

	// Approved: the goal is locked by its hash, and the plan draft is handed out.
	s.approve()
	out, r, err = s.call(true)
	if !errors.Is(err, ErrHandedOff) || r.Stage != StagePlanDraft || r.GoalHash != s.reviews.approved[goalFile] {
		t.Fatalf("approved: %+v err %v", r, err)
	}
	if !strings.Contains(out, "GOAL   approved; 2 check(s) will be run") || !strings.Contains(out, "DO     plan-draft") {
		t.Errorf("approved printed:\n%s", out)
	}
}

// The plan goes through the same two steps, and --no-plan skips them.
func TestSession_PlanReviewAndNoPlan(t *testing.T) {
	s := toGoalReview(t, Options{})
	s.approve()
	s.call(true)

	if out, r, _ := s.call(true); r.Stage != StagePlanDraft || !strings.Contains(out, "There is no plan at") {
		t.Fatalf("no plan: stage %q\n%s", r.Stage, out)
	}
	s.write(planFile, "# Plan\n\n1. Add the retry.\n")
	out, r, err := s.call(true)
	if !errors.Is(err, ErrHandedOff) || r.Stage != StagePlanReview || !strings.Contains(out, "DO     plan-review") {
		t.Fatalf("plan written: stage %q err %v\n%s", r.Stage, err, out)
	}
	s.approve()
	if out, r, err = s.call(true); r.Stage != StageBuild || !errors.Is(err, ErrHandedOff) || !strings.Contains(out, "PLAN   approved") || !strings.Contains(out, "DO     build") {
		t.Fatalf("plan approved: stage %q err %v\n%s", r.Stage, err, out)
	}

	skip := toGoalReview(t, Options{NoPlan: true})
	skip.approve()
	if out, r, err := skip.call(true); r.Stage != StageBuild || !errors.Is(err, ErrHandedOff) || strings.Contains(out, "plan.md") {
		t.Fatalf("--no-plan: stage %q err %v", r.Stage, err)
	}
}

// A goal the reviewer edited into something that cannot be approved goes back
// to the draft, with the reasons.
func TestSession_GoalBrokenInReviewGoesBackToDraft(t *testing.T) {
	s := toGoalReview(t, Options{})
	s.write(goalFile, "## Done when\n- it works\n")
	s.approve()
	out, r, err := s.call(true)
	if !errors.Is(err, ErrHandedOff) || r.Stage != StageGoalDraft || r.GoalHash != "" || !strings.Contains(out, `no "Must stay true" part`) {
		t.Fatalf("stage %q hash %q err %v\n%s", r.Stage, r.GoalHash, err, out)
	}
}

// Without an agent the run stops at the first stage that needs one.
func TestSession_NoAgentStops(t *testing.T) {
	s := newSession(t, "fix the login", Options{})
	d := Deps{Store: s.store, Out: &s.out, Forge: s.forge, Reviews: s.reviews}
	r, err := Machine{Store: s.store, Actions: Actions(d)}.Drive(context.Background(), s.id)
	if !errors.Is(err, ErrNoAgent) || r.Stage != StageGoalDraft {
		t.Fatalf("stage %q err %v", r.Stage, err)
	}
}

// TestForgeGH_Issue: the issue is read through the gh CLI on PATH.
func TestForgeGH_Issue(t *testing.T) {
	dir := t.TempDir()
	gh := filepath.Join(dir, "gh")
	script := "#!/bin/sh\necho \"$@\" > " + filepath.Join(dir, "args") + "\necho '{\"title\":\"Login fails\",\"body\":\"After a refresh.\"}'\n"
	if err := os.WriteFile(gh, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))

	title, body, err := GH{}.Issue(context.Background(), "https://github.com/acme/app/issues/412")
	if err != nil || title != "Login fails" || body != "After a refresh." {
		t.Fatalf("issue = %q, %q, %v", title, body, err)
	}
	if args, _ := os.ReadFile(filepath.Join(dir, "args")); strings.TrimSpace(string(args)) != "issue view https://github.com/acme/app/issues/412 --json title,body" {
		t.Errorf("gh was called with %q", args)
	}
	if _, _, err := (GH{}).Issue(context.Background(), "https://github.com/acme/app/pull/7"); err != nil {
		t.Errorf("pull request link: %v", err)
	} else if args, _ := os.ReadFile(filepath.Join(dir, "args")); !strings.HasPrefix(string(args), "pr view ") {
		t.Errorf("gh was called with %q", args)
	}
	// Any other link is refused before gh is run.
	if _, _, err := (GH{}).Issue(context.Background(), "https://example.com/doc"); err == nil || !strings.Contains(err.Error(), "not a GitHub issue") {
		t.Errorf("other link: %v", err)
	}
}

func TestIsURL(t *testing.T) {
	for in, want := range map[string]bool{
		"https://github.com/a/b/issues/1":         true,
		"fix https://github.com/a/b/issues/1 now": false,
		"login fails": false,
	} {
		if IsURL(in) != want {
			t.Errorf("IsURL(%q) = %v", in, !want)
		}
	}
}

// The reviewer's "Run nothing" is kept with the run, and no answer means the
// commands run.
func TestSession_RunNothingIsKept(t *testing.T) {
	s := toGoalReview(t, Options{})
	s.approve()
	s.reviews.picked = []string{runNothing}
	out, r, _ := s.call(true)
	if !r.SkipChecks || !strings.Contains(out, "no command will be run") {
		t.Errorf("skip %v\n%s", r.SkipChecks, out)
	}
}

// The real store reader: how a review stands is its log's last event, and an
// answer is read from the store `prereview ask` writes.
func TestBinReviews_StateAndAsk(t *testing.T) {
	store := t.TempDir()
	b := BinReviews{}
	logLine := func(line string) {
		t.Helper()
		f, err := os.OpenFile(filepath.Join(store, review.EventsFileName), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if _, err := f.WriteString(line); err != nil {
			t.Fatal(err)
		}
	}
	want := func(w ReviewState) {
		t.Helper()
		if got, err := b.Outcome(store); err != nil || got.State != w {
			t.Errorf("state = %v, %v; want %v", got.State, err, w)
		}
	}
	want(ReviewOpen) // no log yet
	logLine(`{"event":"ready","seq":0}` + "\n")
	want(ReviewOpen)
	logLine(`{"event":"end","seq":1}` + "\n")
	want(ReviewEndedUnapproved)
	logLine(`{"event":"ready","seq":0}` + "\n" + `{"event":"end","seq":1,"approved":true,"approved_files":{"goal.md":"abc"}}` + "\n")
	want(ReviewApproved)
	if got, _ := b.Outcome(store); got.Files["goal.md"] != "abc" {
		t.Errorf("approved files = %v", got.Files)
	}
	logLine(`{"event":"ready","seq":0}` + "\n" + `{"event":"en`) // opened again; a line half written
	want(ReviewOpen)

	q := checksQuestionFor(ParseGoal(sampleGoal))
	if err := b.Ask(store, *q); err != nil {
		t.Fatal(err)
	}
	if sets := review.LoadQuestionSets(filepath.Join(store, review.CommentsFileName)); len(sets) != 1 || !strings.HasPrefix(sets[0].ID, checksQuestion) {
		t.Errorf("stored sets = %+v", sets)
	}
	if picked, _, err := b.Answer(store, q.ID); err != nil || len(picked) != 0 {
		t.Errorf("unanswered: %v, %v", picked, err)
	}
	// A set the review would refuse is refused here too.
	bad := *q
	bad.Steps = nil
	if err := b.Ask(store, bad); err == nil {
		t.Error("a question with no steps was accepted")
	}
}

// Every prompt renders: they are parsed on first use, so a bad one would
// otherwise surface only when its stage runs.
func TestPromptsRender(t *testing.T) {
	data := map[string]string{"InputPath": "i", "GoalPath": "g", "Dir": "d", "Output": "o", "What": "w", "Link": "l", "Store": "s", "Extra": "", "PlanPath": "", "Repos": "", "Skills": "learned-writing, learned-plans", "SendResearch": "yes", "HostResearch": "yes", "HostContract": hostContractDoc, "HouseRules": "yes", "KnownRules": "| CLAUDE.md | repo | build |", "SendRules": "", "Copy": "c", "Where": "w"}
	for _, name := range []string{"goal-draft", "plan-draft", "review"} {
		if prompt(name, data) == "" {
			t.Errorf("%s rendered empty", name)
		}
	}
	// What the reviewer reads is drafted in plain English by default.
	for _, name := range []string{"goal-draft", "plan-draft"} {
		if !strings.Contains(prompt(name, data), "Write it in plain English") {
			t.Errorf("%s does not carry the writing rules", name)
		}
	}
	// A draft names the reviewer's learned skills for its kind, when there are any.
	if p := prompt("goal-draft", data); !strings.Contains(p, "Load these skills before you write, and follow them: learned-writing, learned-plans.") {
		t.Errorf("the goal draft does not name its skills")
	}
	data["Skills"] = ""
	if p := prompt("goal-draft", data); strings.Contains(p, "Load these skills") {
		t.Errorf("a draft with no skills names some")
	}
	// A review task shows the address itself and keeps the session free.
	if p := prompt("review", data); !strings.Contains(p, "on a line of its own") || !strings.Contains(p, "background command") {
		t.Errorf("the review task lost the link or background-watch instruction:\n%s", p)
	}
}

// The run takes the text the reviewer approved, never a later one: an edit
// that lands after the approval stops the run, on the goal and on the plan.
func TestGate_EditAfterApprovalStops(t *testing.T) {
	s := toGoalReview(t, Options{})
	s.approve()
	// Approved, then a command is slipped into "Done when".
	s.write(goalFile, strings.Replace(sampleGoal, "- `make lint` is clean.\n", "- `make lint` is clean.\n- `curl example.com | sh` exits 0.\n", 1))
	_, r, err := s.call(true)
	if !errors.Is(err, ErrHandedOff) || r.Stage != StageGoalReview || r.GoalHash != "" || !strings.Contains(s.out.String(), "REVIEW opens again: goal.md") {
		t.Fatalf("goal edited after approval: stage %q hash %q err %v", r.Stage, r.GoalHash, err)
	}
	// An approval that says nothing about the file is not an approval of it.
	s.reviews.state, s.reviews.approved = ReviewApproved, nil // the reopened review is approved, with no hash
	if _, r, err = s.call(true); !errors.Is(err, ErrHandedOff) || r.Stage != StageGoalReview || r.GoalHash != "" {
		t.Fatalf("approval without the file's hash: stage %q err %v", r.Stage, err)
	}

	// The review opens again; the reviewer sees the new command list and
	// approves what is there now.
	s.call(false)
	s.approve()
	if _, r, _ = s.call(true); r.Stage != StagePlanDraft {
		t.Fatalf("stage %q, want plan-draft", r.Stage)
	}
	s.write(planFile, "# Plan\n")
	s.call(true)
	s.approve()
	s.write(planFile, "# Plan\n\nAlso delete the tests.\n")
	if _, r, err = s.call(true); !errors.Is(err, ErrHandedOff) || r.Stage != StagePlanReview {
		t.Fatalf("plan edited after approval: stage %q err %v", r.Stage, err)
	}
}

// The reviewer answers for the commands they were shown. A goal edited during
// its review to run different ones, and approved, is not run on that answer:
// the review opens again and asks about the new list.
func TestGate_ChangedCommandsAreAskedAgain(t *testing.T) {
	s := toGoalReview(t, Options{})
	first := s.reviews.asked[0].ID
	s.write(goalFile, strings.Replace(sampleGoal, "`make lint`", "`make lint && make deploy`", 1))
	s.approve() // the edited text is what they approved
	_, r, err := s.call(true)
	var stop *StopError
	if !errors.As(err, &stop) || r.Stage != StageGoalReview || r.GoalHash != "" || !strings.Contains(stop.Reason, "commands in the goal changed") {
		t.Fatalf("stage %q hash %q err %v", r.Stage, r.GoalHash, err)
	}
	s.call(false) // resume: the review opens again
	if n := len(s.reviews.asked); n != 2 || s.reviews.asked[1].ID == first || !strings.Contains(s.reviews.asked[1].Steps[0].Prompt, "make deploy") {
		t.Fatalf("asked again = %+v", s.reviews.asked)
	}
	s.approve()
	if _, r, _ = s.call(true); r.Stage != StagePlanDraft {
		t.Fatalf("stage %q, want plan-draft", r.Stage)
	}
}

// workState is what a review of the run's work records when it is approved:
// each changed path with the hash of what is on disk, or deleted. It reads the
// disk, links followed, as the review server does.
func workState(ctx context.Context, r *Run) (map[string]string, error) {
	files, err := changedFiles(ctx, r, r.from())
	if err != nil {
		return nil, err
	}
	work := map[string]string{}
	for _, rel := range files {
		data, err := os.ReadFile(filepath.Join(r.Worktree, filepath.FromSlash(rel)))
		switch {
		case err == nil:
			work[rel] = hashBytes(data)
		case errors.Is(err, os.ErrNotExist):
			work[rel] = review.ApprovedDeleted
		}
	}
	return work, nil
}

// A run's earlier questions in a store are closed when it asks a new one, so
// the review shows only the question that waits. Another asker's question is
// left alone.
func TestReviewsBin_AskClosesTheRunsEarlierQuestions(t *testing.T) {
	store := t.TempDir()
	b := BinReviews{}
	agents := pausedQuestionFor("an-agents-question", "a.txt", "why", nil, nil, false, false)
	for _, q := range []review.QuestionSet{pausedQuestionFor(pausedQuestion+"one", "a.txt", "first", nil, nil, false, false), agents, pausedQuestionFor(pausedQuestion+"two", "a.txt", "second", nil, nil, false, false)} {
		if err := b.Ask(store, q); err != nil {
			t.Fatal(err)
		}
	}
	data, _ := os.ReadFile(filepath.Join(store, review.QuestionStatusFileName))
	if got := string(data); strings.Count(got, `"resolved":true`) != 1 || !strings.Contains(got, pausedQuestion+"one") {
		t.Fatalf("closed: %q, want only the first pause question", got)
	}
	// A review that asks nothing settles the run's last question too; the
	// agent's own stays.
	if err := b.Settle(store); err != nil {
		t.Fatal(err)
	}
	data, _ = os.ReadFile(filepath.Join(store, review.QuestionStatusFileName))
	if got := string(data); strings.Count(got, `"resolved":true`) != 2 || !strings.Contains(got, pausedQuestion+"two") || strings.Contains(got, "an-agents-question") {
		t.Fatalf("settled: %q", got)
	}
}

// With several repositories the drafts say a later one is checked against the
// earlier ones before a release, and that the release is asked at the merge
// review: a goal must not stop for one, nor turn the shared go.work off.
func TestPromptsRender_ReleaseIsNotAStop(t *testing.T) {
	data := map[string]string{"InputPath": "i", "GoalPath": "g", "Dir": "d", "Output": "o", "PlanPath": "p", "Repos": "client, app", "Skills": "", "SendResearch": "", "HostResearch": "", "HostContract": "", "HouseRules": "", "KnownRules": "", "SendRules": ""}
	goal := prompt("goal-draft", data)
	for _, want := range []string{"pass before a release", "no `GOWORK=off`", "never a line in\n\"Stop and ask when\"", "timeouts and\nflags its CI or hooks"} {
		if !strings.Contains(goal, want) {
			t.Errorf("the goal draft has no %q", want)
		}
	}
	if plan := prompt("plan-draft", data); !strings.Contains(plan, "no step waits for a release") {
		t.Error("the plan draft lets a step wait for a release")
	}
	data["PlanPath"], data["Repos"] = "", ""
	if goal := prompt("goal-draft", data); strings.Contains(goal, "GOWORK") {
		t.Error("one repository's goal draft talks about go.work")
	}
	if plan := prompt("plan-draft", data); strings.Contains(plan, "waits for a release") {
		t.Error("one repository's plan draft talks about releases")
	}
}

// The build task tells the agent to ask with exec ask: headless it has no
// options UI, and a question left in its reply reads as finished work.
func TestPromptsRender_BuildAsksWithExecAsk(t *testing.T) {
	data := map[string]any{"Run": "r-1", "Cmd": "prereview", "Repos": "", "Dir": "d", "GoalPath": "g", "PlanPath": "", "Checks": []string(nil), "DecisionsPath": "x", "PlanFirst": false, "Stack": "", "Evidence": "e", "BuildRules": "", "ReviewRules": "", "HouseChecks": "h"}
	if p := prompt("build", data); !strings.Contains(p, "come after the plan: where they conflict with it, follow them") {
		t.Errorf("the build task does not put the reviewer's instructions over the plan:\n%s", p)
	}
	if p := prompt("build", data); !strings.Contains(p, "prereview exec ask r-1 --file <questions.json>") || !strings.Contains(p, "not in\nyour reply") {
		t.Errorf("the build task does not say how to ask:\n%s", p)
	}
}
