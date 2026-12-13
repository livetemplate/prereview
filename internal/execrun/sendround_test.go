package execrun

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/livetemplate/prereview/internal/execrun/execruntest"
)

// A person's round on the pull request: the agent fixes it and writes the
// commit message. The code review's button is Commit and push, and a card
// shows the message, the text and the reply. One approval commits the
// approved tree with that message, after the checks, and pushes it: no
// commit agent and no last review.
func TestFixRound_CommitAndPush(t *testing.T) {
	s, r, bare := toWatch(t)
	pushed := r.Pushed
	s.forge.info.Items = []PRItem{{Key: "c2", Author: "sam", Body: "Say why it retries."}}
	if _, r, _ = s.call(true); r.Stage != StageFix {
		t.Fatalf("stage %q", r.Stage)
	}
	work(t, r, "why.go", "package login\n\n// Why: the first try can fail.\n")
	s.write(commitMsgName(r), "Say why the login retries\n\nThe first try can fail.\n")
	s.write(repliesFile, "Added a comment that says why.\n")
	out, r, _ := s.call(true)
	if r.Stage != StageCodeReview || HeaderFor(r).Approve != "Commit and push" {
		t.Fatalf("stage %q button %q\n%s", r.Stage, HeaderFor(r).Approve, out)
	}
	card := ""
	for _, q := range s.reviews.asked {
		if strings.HasPrefix(q.Steps[0].Prompt, sendRule) {
			card = q.Steps[0].Prompt
		}
	}
	for _, want := range []string{"Commit: Say why the login retries", "Pull request text: stays as it is.", "Reply on the pull request:\nAdded a comment that says why."} {
		if !strings.Contains(card, want) {
			t.Errorf("the card lacks %q:\n%s", want, card)
		}
	}
	tasks := strings.Count(out, "DO     ")

	s.approve()
	out, r, err := s.call(true)
	if !errors.Is(err, ErrHandedOff) || r.Stage != StageWatch {
		t.Fatalf("stage %q err %v\n%s", r.Stage, err, out)
	}
	// One task only: the watch. No commit agent and no last review.
	if n := strings.Count(out, "DO     "); n != 1 || strings.Contains(out, "DO     commit") || strings.Contains(out, "DO     push-review") {
		t.Errorf("%d task(s) after the approval (before: %d):\n%s", n, tasks, out)
	}
	head := remoteHead(t, bare, r)
	if head == pushed || r.Pushed != head {
		t.Fatalf("not pushed: remote %q, run %q, before %q", head, r.Pushed, pushed)
	}
	if msg, _ := git(t.Context(), r.Worktree, "log", "-1", "--format=%B", head); msg != "Say why the login retries\n\nThe first try can fail." {
		t.Errorf("the commit's message = %q", msg)
	}
	if tree, _ := git(t.Context(), r.Worktree, "rev-parse", head+"^{tree}"); tree == "" || strings.Contains(out, "COMMIT failed") {
		t.Errorf("the commit = %q\n%s", tree, out)
	}
	if n, _ := git(t.Context(), r.Worktree, "rev-list", "--count", pushed+".."+head); n != "1" {
		t.Errorf("%s commit(s) pushed, want 1", n)
	}
	if len(s.forge.comments) != 1 || s.forge.comments[0] != "Added a comment that says why." {
		t.Errorf("the reply = %v", s.forge.comments)
	}
	if _, err := os.Stat(filepath.Join(s.store.Dir(s.id), commitMsgName(r))); err == nil || r.SendCard != "" {
		t.Errorf("the round's message is left for the next round")
	}
}

// With no message from the agent, the round keeps Commit and the last review.
func TestFixRound_NoMessageKeepsTheLastReview(t *testing.T) {
	s, r, _ := toWatch(t)
	s.forge.info.Items = []PRItem{{Key: "c2", Author: "sam", Body: "Say why it retries."}}
	s.call(true)
	work(t, r, "why.go", "package login\n\n// Why.\n")
	if _, r, _ = s.call(true); r.Stage != StageCodeReview || HeaderFor(r).Approve != "Commit" {
		t.Fatalf("stage %q button %q", r.Stage, HeaderFor(r).Approve)
	}
}

// A message changed during the review opens the review again, with the card
// saying what is now sent; nothing is committed.
func TestFixRound_MessageChangedDuringTheReview(t *testing.T) {
	s, r, _ := toWatch(t)
	s.forge.info.Items = []PRItem{{Key: "c2", Author: "sam", Body: "Say why it retries."}}
	s.call(true)
	work(t, r, "why.go", "package login\n\n// Why.\n")
	s.write(commitMsgName(r), "Say why\n")
	s.call(true)
	s.write(commitMsgName(r), "Something else\n")
	s.approve()
	out, r, _ := s.call(true)
	if r.Stage != StageCodeReview || r.CodeApproved != "" || !strings.Contains(out, "SEND   The commit message") {
		t.Fatalf("stage %q approved %q\n%s", r.Stage, r.CodeApproved, out)
	}
	if !strings.Contains(r.SendCard, "Commit: Something else") {
		t.Errorf("the card = %q", r.SendCard)
	}
}

// The repository's hooks run on exec's commit. A hook that fails sends the
// work back to the agent with what it said, and nothing is pushed.
func TestFixRound_HookFailsSendsTheWorkBack(t *testing.T) {
	s, r, bare := toWatch(t)
	pushed := r.Pushed
	hooks, err := git(t.Context(), r.Worktree, "rev-parse", "--path-format=absolute", "--git-path", "hooks")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(hooks, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(hooks, "pre-commit"), []byte("#!/bin/sh\necho 'lint: why.go has no package doc' >&2\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	s.forge.info.Items = []PRItem{{Key: "c2", Author: "sam", Body: "Say why it retries."}}
	s.call(true)
	work(t, r, "why.go", "package login\n\n// Why.\n")
	s.write(commitMsgName(r), "Say why\n")
	s.call(true)
	s.approve()
	out, r, _ := s.call(true)
	if r.Stage != StageBuild || remoteHead(t, bare, r) != pushed || !strings.Contains(out, "why.go has no package doc") {
		t.Fatalf("stage %q pushed %v\n%s", r.Stage, remoteHead(t, bare, r) != pushed, out)
	}
}

// Several repositories: a person's round on one pull request commits and
// pushes that repository only, with its message and the reply, in one tap.
func TestFixRound_CommitAndPushOneOfSeveral(t *testing.T) {
	s, r, remotes := toTwoCodeReviews(t)
	r.NoWatch = false
	if err := s.store.Save(r); err != nil {
		t.Fatal(err)
	}
	s.approve()
	_, r, _ = s.call(true)
	for _, st := range r.Repos() {
		commit(t, &Run{RepoState: *st}, "x")
		s.write("pr-"+st.Name+".md", "T "+st.Name+"\n")
	}
	s.call(true)
	s.approve()
	_, r, _ = s.call(true)
	client := r.Repos()[0].Pushed
	infos := map[string]PRInfo{}
	for _, st := range r.Repos() {
		infos[st.Worktree] = PRInfo{State: "OPEN", Head: st.Pushed}
	}
	app := r.Repos()[1]
	in := infos[app.Worktree]
	in.Items = []PRItem{{Key: "c1", Author: "sam", Body: "Why?"}}
	infos[app.Worktree] = in
	s.forge.byDir = infos
	if _, r, _ = s.call(true); r.Stage != StageFix || r.Commented != 1 {
		t.Fatalf("stage %q commented %d", r.Stage, r.Commented)
	}
	work(t, &Run{RepoState: *r.Repos()[1]}, "why.txt", "because\n")
	s.write("commit-app.txt", "Say why in app\n")
	s.write(repliesFile, "Because.\n")
	if _, r, _ = s.call(true); r.Stage != StageCodeReview || HeaderFor(r).Approve != "Commit and push" {
		t.Fatalf("stage %q button %q", r.Stage, HeaderFor(r).Approve)
	}
	if !strings.HasPrefix(r.SendCard, "app\nCommit: Say why in app") || !strings.Contains(r.SendCard, "Because.") {
		t.Errorf("the card = %q", r.SendCard)
	}
	s.approve()
	out, r, _ := s.call(true)
	if r.Stage != StageWatch || strings.Contains(out, "DO     commit") || strings.Contains(out, "DO     push-review") {
		t.Fatalf("stage %q\n%s", r.Stage, out)
	}
	head := execruntest.Git(t, remotes[1], "rev-parse", r.Branch)
	if head != r.Repos()[1].Pushed || head == app.Pushed {
		t.Errorf("app is not pushed: remote %q run %q", head, r.Repos()[1].Pushed)
	}
	if msg := execruntest.Git(t, remotes[1], "log", "-1", "--format=%s", r.Branch); msg != "Say why in app" {
		t.Errorf("app's commit = %q", msg)
	}
	if r.Repos()[0].Pushed != client {
		t.Errorf("client was pushed again")
	}
	if len(s.forge.comments) != 1 || s.forge.comments[0] != "Because." {
		t.Errorf("the reply = %v", s.forge.comments)
	}
}

// toSendCard is a person's round on the pull request at its code review, with
// the agent's message, a reply and the To be committed and pushed card.
func toSendCard(t *testing.T) (*session, *Run, string) {
	t.Helper()
	s, r, bare := toWatch(t)
	s.forge.info.Items = []PRItem{{Key: "c2", Author: "sam", Body: "Say why it retries."}}
	s.call(true)
	work(t, r, "why.go", "package login\n\n// Why.\n")
	s.write(commitMsgName(r), "Say why\n")
	s.write(repliesFile, "Added a comment.\n")
	if _, r, _ = s.call(true); r.SendCard == "" {
		t.Fatalf("no card at stage %q", r.Stage)
	}
	return s, r, bare
}

// What the card showed is checked again before exec commits: a message, text
// or reply changed after the approval is neither committed nor sent, and the
// code review opens again.
func TestFixRound_ChangedAfterTheApproval(t *testing.T) {
	for name, file := range map[string]string{"message": "commit.txt", "reply": repliesFile, "text": prFile} {
		t.Run(name, func(t *testing.T) {
			s, r, bare := toSendCard(t)
			pushed, head := r.Pushed, ""
			head, _ = git(t.Context(), r.Worktree, "rev-parse", "HEAD")
			tree, err := workTree(t.Context(), s.store.Dir(s.id)+"/approval.index", r)
			if err != nil {
				t.Fatal(err)
			}
			// Approved with Commit and push; the checks passed.
			r.Stage, r.Ship, r.CodeApproved = StageCommit, ShipPush, tree
			if err := s.store.Save(r); err != nil {
				t.Fatal(err)
			}
			s.write(file, "Something the reviewer never saw.\n")
			out, r, _ := s.call(true)
			now, _ := git(t.Context(), r.Worktree, "rev-parse", "HEAD")
			if r.Stage != StageCodeReview || now != head || remoteHead(t, bare, r) != pushed || len(s.forge.comments) != 0 || !strings.Contains(out, "changed after your approval") {
				t.Fatalf("stage %q committed %v pushed %v comments %v\n%s", r.Stage, now != head, remoteHead(t, bare, r) != pushed, s.forge.comments, out)
			}
			if !strings.Contains(r.SendCard, "Something the reviewer never saw.") {
				t.Errorf("the card does not show the change: %q", r.SendCard)
			}
		})
	}
}

// A last review's page left from an earlier round is not what Commit and
// push sends: the text is the one the card showed.
func TestFixRound_LeftoverPageIsNotSent(t *testing.T) {
	s, r, _ := toSendCard(t)
	s.write(pushFile, "Not the title\n\nNot the body.\n\n"+pushMarker+"\n")
	s.approve()
	if _, r, _ = s.call(true); r.Stage != StageWatch {
		t.Fatalf("stage %q", r.Stage)
	}
	if n := len(s.forge.edits); n == 0 || strings.Contains(s.forge.edits[n-1], "Not the") {
		t.Errorf("the pull request's text = %q", s.forge.edits)
	}
}

// With no record of the text last sent, the card shows the text in full.
func TestFixRound_UnknownTextIsShown(t *testing.T) {
	s, r, _ := toWatch(t)
	r.SentText = ""
	if err := s.store.Save(r); err != nil {
		t.Fatal(err)
	}
	s.forge.info.Items = []PRItem{{Key: "c2", Author: "sam", Body: "Say why it retries."}}
	s.call(true)
	work(t, r, "why.go", "package login\n\n// Why.\n")
	s.write(commitMsgName(r), "Say why\n")
	text := strings.TrimSpace(s.read(prFile))
	if _, r, _ = s.call(true); !strings.Contains(r.SendCard, "Pull request text, now:\n"+text) {
		t.Errorf("the card = %q", r.SendCard)
	}
}
