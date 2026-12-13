package execrun

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/livetemplate/handcar/internal/execrun/execruntest"
	"github.com/livetemplate/handcar/internal/review"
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
// branch and text in their environment under both prefixes (the command reads
// HANDCAR_BRANCH and PREREVIEW_TITLE), and pushes nothing else; the banner
// shows them.
func TestSend_RunsOnlyTheConfirmedCommands(t *testing.T) {
	s, r, bare := toPR(t)
	marker := filepath.Join(t.TempDir(), "sent")
	s.lib = t.TempDir()
	cmds := `printf '%s|%s|' "$HANDCAR_BRANCH" "$PREREVIEW_TITLE" > ` + marker + ` && cat "$HANDCAR_BODY_FILE" >> ` + marker
	if err := saveLibJSON(s.lib, repoSettingsFile, map[string]RepoSettings{repoKey(context.Background(), r.Repo): {Send: sendCommands + cmds}}); err != nil {
		t.Fatal(err)
	}
	commit(t, r, "Retry the login once")
	s.write(prFile, "# Retry the login once\n\nA failed refresh now retries.\n")
	_, r, _ = s.call(true)
	page := s.read(pushFile)
	_, generated, _ := strings.Cut(page, pushMarker)
	if !strings.Contains(page, `runs the commands shown below, under "How it is sent"`) || !strings.Contains(generated, "## How it is sent") || !strings.Contains(generated, "```sh\n"+cmds+"\n```") {
		t.Errorf("the page does not show the commands exactly:\n%s", page)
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

// With no way kept, a remote no host serves gets its branch pushed and no
// pull request, and the question offers no pull request for it.
func TestSend_NoHostPushesTheBranch(t *testing.T) {
	s, r, bare := toPR(t)
	s.forge.notHost = true
	commit(t, r, "Retry the login once")
	s.write(prFile, "# Retry the login once\n\nA failed refresh now retries.\n")
	out, r, err := s.ship()
	pushed := execruntest.Git(t, bare, "branch", "--list", r.Branch) != ""
	if err != nil || r.Stage != StageDone || !pushed || len(s.forge.prs) != 0 || r.SendWay != sendPush {
		t.Fatalf("stage %q way %q err %v pushed %v prs %v\n%s", r.Stage, r.SendWay, err, pushed, s.forge.prs, out)
	}
}

// Every form of the question is one a review accepts.
func TestSend_QuestionIsValid(t *testing.T) {
	for _, plan := range []string{sendPlan, "# Plan\n"} {
		s := newSession(t, "x", Options{})
		r, _ := s.store.Load(s.id)
		q, _, _ := (Deps{Library: t.TempDir()}).sendWayQuestion(context.Background(), r, plan)
		if q == nil {
			t.Fatal("no question")
		}
		if err := review.ValidateQuestionSet(*q); err != nil {
			t.Errorf("plan %q: %v", plan, err)
		}
	}
}

// The commands run in a clean checkout of the commit, never the agent's
// worktree, and sending refuses when origin moved after the page was built.
func TestSend_CleanCheckoutAndRemoteFixed(t *testing.T) {
	setup := func(t *testing.T) (*session, *Run, string) {
		s, r, _ := toPR(t)
		where := filepath.Join(t.TempDir(), "where")
		s.lib = t.TempDir()
		way := sendCommands + "pwd > " + where
		if err := saveLibJSON(s.lib, repoSettingsFile, map[string]RepoSettings{repoKey(context.Background(), r.Repo): {Send: way}}); err != nil {
			t.Fatal(err)
		}
		commit(t, r, "Retry the login once")
		s.write(prFile, "# Retry the login once\n\nA failed refresh now retries.\n")
		s.call(true)
		return s, r, where
	}
	s, r, where := setup(t)
	s.approve()
	out, r, err := s.call(true)
	if err != nil || r.Stage != StageDone {
		t.Fatalf("stage %q err %v\n%s", r.Stage, err, out)
	}
	got, _ := os.ReadFile(where)
	ran := strings.TrimSpace(string(got))
	if ran == "" || ran == r.Worktree || strings.HasPrefix(ran, r.Worktree) {
		t.Errorf("the commands ran in %q", ran)
	}
	if _, err := os.Stat(ran); err == nil {
		t.Errorf("the clean checkout %s was left behind", ran)
	}

	// origin moved after the page was built: nothing runs. The page no longer
	// shows where the commits go, so the review opens again.
	s, r, where = setup(t)
	execruntest.Git(t, r.Repo, "remote", "set-url", "origin", filepath.Join(t.TempDir(), "elsewhere.git"))
	s.approve()
	if _, r, _ := s.call(true); r.Stage == StageDone {
		t.Fatalf("sent with a moved origin: stage %q", r.Stage)
	}
	if _, err := os.Stat(where); err == nil {
		t.Fatal("the commands ran with a moved origin")
	}
	// And sendOther itself refuses one.
	r.SendWay, r.SendKey = sendCommands+"true", repoKey(context.Background(), r.Repo)
	if _, _, err := (Deps{Store: s.store}).sendOther(context.Background(), r, "HEAD", "t", "b"); err == nil || !strings.Contains(err.Error(), "origin is now") {
		t.Errorf("sendOther with a moved origin: %v", err)
	}
}

// A push address git would rewrite, or a separate push URL the page did not
// show, stops the commands.
func TestSend_RewrittenRemoteRefused(t *testing.T) {
	s, r, _ := toPR(t)
	r.SendKey = repoKey(context.Background(), r.Repo)
	r.SendWay = sendCommands + "true"
	_, r.SendRemote, _ = pushTarget(context.Background(), r)
	execruntest.Git(t, r.Repo, "config", "remote.origin.pushurl", filepath.Join(t.TempDir(), "other.git"))
	if _, _, err := (Deps{Store: s.store}).sendOther(context.Background(), r, "HEAD", "t", "b"); err == nil || !strings.Contains(err.Error(), "origin is now") {
		t.Errorf("a pushurl the page did not show: %v", err)
	}
}

// The commands see none of the repository's own settings, which the agent can
// write: only origin, set to the push address the review showed.
func TestSend_FreshCloneHasNoRepositorySettings(t *testing.T) {
	s, r, bare := toPR(t)
	seen := filepath.Join(t.TempDir(), "seen")
	s.lib = t.TempDir()
	way := sendCommands + "{ git config --get prereview.planted || echo none; git remote get-url origin; } > " + seen
	if err := saveLibJSON(s.lib, repoSettingsFile, map[string]RepoSettings{repoKey(context.Background(), r.Repo): {Send: way}}); err != nil {
		t.Fatal(err)
	}
	execruntest.Git(t, r.Repo, "config", "prereview.planted", "by the agent")
	commit(t, r, "Retry the login once")
	s.write(prFile, "# Retry the login once\n\nA failed refresh now retries.\n")
	s.call(true)
	s.approve()
	if _, r, err := s.call(true); err != nil || r.Stage != StageDone {
		t.Fatalf("stage %q err %v", r.Stage, err)
	}
	got, _ := os.ReadFile(seen)
	if lines := strings.Split(strings.TrimSpace(string(got)), "\n"); len(lines) != 2 || lines[0] != "none" || lines[1] != bare {
		t.Errorf("the commands saw %q, want no planted setting and origin %s", got, bare)
	}
}
