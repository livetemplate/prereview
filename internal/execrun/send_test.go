package execrun

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/livetemplate/prereview/internal/execrun/execruntest"
	"github.com/livetemplate/prereview/internal/review"
)

const sendPlan = `# Plan

1. Add the retry.

## How changes are sent

The team reviews in Gerrit.

` + "```sh\ngit push origin HEAD:refs/for/main\n```" + `
`

// The plan's proposal is read, asked on the goal and plan page, and kept.
func TestSend_ResearchAsked(t *testing.T) {
	if got := planSendProposals(sendPlan)[""]; got != "git push origin HEAD:refs/for/main" {
		t.Fatalf("proposal = %q", got)
	}
	multi := "## How changes are sent\n\n### client\n\n```sh\nnpm run send\n```\n\n### app\n\nGitHub pull requests.\n"
	if p := planSendProposals(multi); p["client"] != "npm run send" || p["app"] != "" {
		t.Fatalf("by repository = %q", p)
	}
	s := newSession(t, "fix the login", Options{})
	s.lib = t.TempDir()
	r, _ := s.store.Load(s.id)
	r.PlanFirst = true
	if err := s.store.Save(r); err != nil {
		t.Fatal(err)
	}
	out, _, _ := s.call(false)
	if !strings.Contains(out, "## How changes are sent") || !strings.Contains(out, "$PREREVIEW_BRANCH") {
		t.Fatalf("the plan task does not ask for the research:\n%s", out)
	}
	s.write(planFile, sendPlan)
	s.call(true)
	s.write(goalFile, buildGoal)
	_, r, _ = s.call(true)
	var step string
	for _, q := range s.reviews.asked {
		if strings.HasPrefix(q.ID, sendQ) {
			step = q.Steps[0].ID
			if q.Steps[0].Options[0].Label != sendAsPlan || !strings.Contains(q.Steps[0].Options[0].Detail, "git push origin HEAD:refs/for/main") {
				t.Errorf("the question = %+v", q.Steps[0])
			}
		}
	}
	if step == "" {
		t.Fatalf("no send question: %+v", s.reviews.asked)
	}
	s.reviews.steps = map[string][]string{step: {sendAsPlan}}
	s.approvePage(approvalFile)
	_, r, _ = s.call(true)
	if got := (Deps{Library: s.lib}).sendWay(context.Background(), r); got != sendCommands+"git push origin HEAD:refs/for/main" {
		t.Errorf("kept %q", got)
	}
}

// After the last review exec runs exactly the confirmed commands, with the
// branch and text in their environment, and pushes nothing else; the banner
// shows them.
func TestSend_RunsOnlyTheConfirmedCommands(t *testing.T) {
	s, r, bare := toPR(t)
	marker := filepath.Join(t.TempDir(), "sent")
	s.lib = t.TempDir()
	cmds := `printf '%s|%s|' "$PREREVIEW_BRANCH" "$PREREVIEW_TITLE" > ` + marker + ` && cat "$PREREVIEW_BODY_FILE" >> ` + marker
	if err := saveLibJSON(s.lib, repoSettingsFile, map[string]RepoSettings{repoKey(context.Background(), r.Repo): {Send: sendCommands + cmds}}); err != nil {
		t.Fatal(err)
	}
	commit(t, r, "Retry the login once")
	s.write(prFile, "# Retry the login once\n\nA failed refresh now retries.\n")
	_, r, _ = s.call(true)
	if page := s.read(pushFile); !strings.Contains(page, "runs the commands you confirmed to send the change: `printf") {
		t.Errorf("the banner does not show the commands:\n%s", page[:min(400, len(page))])
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("sent before the last review was approved")
	}
	s.approve()
	out, r, err := s.call(true)
	if err != nil || r.Stage != StageDone || !strings.Contains(out, "SENT   sent with the confirmed commands") || len(s.forge.prs) != 0 {
		t.Fatalf("stage %q err %v prs %v\n%s", r.Stage, err, s.forge.prs, out)
	}
	if got, _ := os.ReadFile(marker); string(got) != r.Branch+"|Retry the login once|A failed refresh now retries.\n" {
		t.Errorf("the commands got %q", got)
	}
	if b := execruntest.Git(t, bare, "branch", "--list", r.Branch); b != "" {
		t.Errorf("exec pushed the branch itself: %q", b)
	}
}

// With "push the branch only", the branch goes to the remote and no pull
// request is opened; with GitHub kept, a pull request opens as before.
func TestSend_GitHubStaysBuiltIn(t *testing.T) {
	for _, way := range []string{sendPush, sendGitHub} {
		t.Run(way, func(t *testing.T) {
			s, r, bare := toPR(t)
			s.lib = t.TempDir()
			if err := saveLibJSON(s.lib, repoSettingsFile, map[string]RepoSettings{repoKey(context.Background(), r.Repo): {Send: way}}); err != nil {
				t.Fatal(err)
			}
			commit(t, r, "Retry the login once")
			s.write(prFile, "# Retry the login once\n\nA failed refresh now retries.\n")
			out, r, err := s.ship()
			pushed := execruntest.Git(t, bare, "branch", "--list", r.Branch) != ""
			switch way {
			case sendPush:
				if err != nil || r.Stage != StageDone || !pushed || len(s.forge.prs) != 0 || !strings.Contains(out, "SENT   pushed "+r.Branch) {
					t.Fatalf("push: stage %q err %v pushed %v prs %v\n%s", r.Stage, err, pushed, s.forge.prs, out)
				}
			case sendGitHub:
				if err != nil || r.Stage != StageDone || !pushed || len(s.forge.prs) != 1 {
					t.Fatalf("github: stage %q err %v pushed %v prs %v\n%s", r.Stage, err, pushed, s.forge.prs, out)
				}
			}
		})
	}
}

// Every form of the question is one a review accepts.
func TestSend_QuestionIsValid(t *testing.T) {
	for _, plan := range []string{sendPlan, "# Plan\n"} {
		s := newSession(t, "x", Options{})
		r, _ := s.store.Load(s.id)
		q, _, _ := (Deps{Library: t.TempDir()}).sendQuestion(context.Background(), r, plan)
		if q == nil {
			t.Fatal("no question")
		}
		if err := review.ValidateQuestionSet(*q); err != nil {
			t.Errorf("plan %q: %v", plan, err)
		}
	}
}
