package execrun

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// fakeTracker records what a run sends to a ticket.
type fakeTracker struct {
	sent   []string // the moves and notes, in order
	ticket Ticket
}

func (f *fakeTracker) Match(u string) (string, bool) {
	return "github.com/acme/app", strings.Contains(u, "/issues/")
}
func (f *fakeTracker) States(context.Context, string) ([]string, error) {
	return []string{"bug", "in progress", "needs review", "closed"}, nil
}
func (f *fakeTracker) Move(_ context.Context, _, from, state string) error {
	f.sent = append(f.sent, "move "+from+" → "+state)
	f.ticket.State = state
	return nil
}
func (f *fakeTracker) Note(_ context.Context, _, text string) error {
	f.sent = append(f.sent, "note "+text)
	f.ticket.Comments = append(f.ticket.Comments, TicketComment{Author: "me", Body: text})
	return nil
}
func (f *fakeTracker) Read(context.Context, string) (Ticket, error) { return f.ticket, nil }
func (f *fakeTracker) Restore(_ string, before Ticket, moved string) string {
	return "put back " + before.State + " from " + moved
}

// toTicketApproval is a plan-first run from an issue, at its goal and plan page.
func toTicketApproval(t *testing.T, tr *fakeTracker) *session {
	t.Helper()
	s := newSession(t, "https://github.com/acme/app/issues/412", Options{})
	s.lib, s.trackers = t.TempDir(), []Tracker{tr}
	tr.ticket = Ticket{State: "open", Labels: []string{"bug"}}
	r, _ := s.store.Load(s.id)
	r.PlanFirst = true
	if err := s.store.Save(r); err != nil {
		t.Fatal(err)
	}
	s.call(false)
	s.write(planFile, samplePlan)
	s.call(true)
	s.write(goalFile, buildGoal)
	if _, r, err := s.call(true); !errors.Is(err, ErrHandedOff) || r.Stage != StageGoalReview {
		t.Fatalf("stage %q err %v", r.Stage, err)
	}
	return s
}

// The page asks, once per tracker, which state each step moves the ticket to,
// offering the states that fit; and whether to send the "started" update. Nothing
// is sent before the approval, and Send sends the mapped move and the note.
func TestTracker_StepOnlyAfterApproval(t *testing.T) {
	tr := &fakeTracker{}
	s := toTicketApproval(t, tr)
	var mapQ, sendQ bool
	for _, q := range s.reviews.asked {
		switch {
		case strings.HasPrefix(q.ID, mapQuestion):
			mapQ = len(q.Steps) == 3 && q.Steps[0].Options[0].Label == "in progress" && q.Steps[1].Options[0].Label == "needs review" && q.Steps[2].Options[0].Label == "closed"
		case strings.HasPrefix(q.ID, besideQuestion+"ticket-started-"):
			sendQ = strings.Contains(q.Steps[0].Prompt, "«prereview: work on this has started.")
		}
	}
	if !mapQ || !sendQ {
		t.Fatalf("questions: %+v", s.reviews.asked)
	}
	if len(tr.sent) != 0 {
		t.Fatalf("sent before the approval: %q", tr.sent)
	}
	s.reviews.steps = map[string][]string{stepStarted: {"in progress"}, stepReview: {"needs review"}, stepDone: {"closed"}, "send": {ticketSend}}
	s.approvePage(approvalFile)
	out, r, _ := s.call(true)
	if r.Stage != StageBuild || !slices.Equal(tr.sent, []string{"move  → in progress", "note prereview: work on this has started. The goal and the plan are approved."}) {
		t.Fatalf("sent %q stage %q\n%s", tr.sent, r.Stage, out)
	}
	if r.TicketBefore == nil || r.TicketBefore.State != "open" || r.TicketMoved != "in progress" || r.TicketMe != "me" {
		t.Errorf("ticket state: %+v moved %q me %q", r.TicketBefore, r.TicketMoved, r.TicketMe)
	}
	// Kept: a later run on this tracker is not asked the mapping again.
	if qs := (Deps{Library: s.lib, Trackers: s.trackers}).ticketQuestions(context.Background(), r); len(qs) != 1 || strings.HasPrefix(qs[0].ID, mapQuestion) {
		t.Errorf("asked again: %+v", qs)
	}
	if got := (Deps{Trackers: s.trackers}).RestoreTicket(r); got != "put back open from in progress" {
		t.Errorf("restore = %q", got)
	}
}

// Skip sends nothing.
func TestTracker_SkipSendsNothing(t *testing.T) {
	tr := &fakeTracker{}
	s := toTicketApproval(t, tr)
	s.reviews.steps = map[string][]string{stepStarted: {"in progress"}, "send": {ticketSkip}}
	s.approvePage(approvalFile)
	if _, r, _ := s.call(true); r.Stage != StageBuild || len(tr.sent) != 0 {
		t.Fatalf("stage %q sent %q", r.Stage, tr.sent)
	}
}

// A comment from the reviewer's account that exec did not post is shown.
func TestTracker_ChangesExecDidNotMakeAreShown(t *testing.T) {
	tr := &fakeTracker{}
	s := toTicketApproval(t, tr)
	s.reviews.steps = map[string][]string{"send": {ticketSend}}
	s.approvePage(approvalFile)
	_, r, _ := s.call(true)
	tr.ticket.Comments = append(tr.ticket.Comments, TicketComment{Author: "me", Body: "Fixed in main, closing."})
	d := Deps{Store: s.store, Library: s.lib, Trackers: s.trackers, Reviews: s.reviews, Out: &s.out}
	d.ticketStep(context.Background(), r, r.ReviewStore, stepReview, []string{"https://github.com/acme/app/pull/431"})
	if !strings.Contains(r.TicketNote, "1 comment on the ticket from your account that exec did not post") {
		t.Errorf("note %q", r.TicketNote)
	}
	if !slices.Contains(tr.sent, "note prereview: the pull request is open: https://github.com/acme/app/pull/431.") {
		t.Errorf("sent %q", tr.sent)
	}
}

// GitHub issues go through gh; a command tracker through the user's commands.
func TestTracker_GitHubAndCommand(t *testing.T) {
	var calls []string
	g := GitHubIssues{Run: func(_ context.Context, stdin string, args ...string) ([]byte, error) {
		calls = append(calls, strings.Join(args, " ")+"|"+stdin)
		if args[0] == "label" {
			return []byte("bug\nin review\n"), nil
		}
		if args[0] == "issue" && args[1] == "view" {
			return []byte(`{"state":"OPEN","labels":[{"name":"bug"}],"comments":[{"author":{"login":"me"},"body":"hi"}]}`), nil
		}
		return nil, nil
	}}
	ctx := context.Background()
	u := "https://github.com/acme/app/issues/412"
	if key, ok := g.Match(u); !ok || key != "github.com/acme/app" {
		t.Fatalf("match %q %v", key, ok)
	}
	if _, ok := g.Match("https://github.com/acme/app/pull/3"); ok {
		t.Error("a pull request is not a ticket")
	}
	states, _ := g.States(ctx, u)
	tk, _ := g.Read(ctx, u)
	_ = g.Move(ctx, u, "", "in review")
	_ = g.Move(ctx, u, "in review", "closed")
	_ = g.Note(ctx, u, "a note")
	if !slices.Equal(states, []string{"bug", "in review", "closed"}) || tk.State != "open" || tk.Comments[0].Author != "me" {
		t.Errorf("states %q ticket %+v", states, tk)
	}
	for _, want := range []string{"issue edit " + u + " --add-label in review|", "issue close " + u + "|", "issue comment " + u + " --body-file -|a note"} {
		if !slices.Contains(calls, want) {
			t.Errorf("no %q in %q", want, calls)
		}
	}
	if got := g.Restore(u, Ticket{State: "open"}, "closed"); got != "gh issue reopen "+u {
		t.Errorf("restore = %q", got)
	}

	lib := t.TempDir()
	if err := os.WriteFile(filepath.Join(lib, trackersFile), []byte(`{"jira.example.com":{"note":"jira comment {url}","move":"jira move {url} {state}"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	var cmds []string
	c := CommandTracker{Library: lib, Run: func(_ context.Context, stdin, command string) ([]byte, error) {
		cmds = append(cmds, command+"|"+stdin)
		return nil, nil
	}}
	ju := "https://jira.example.com/browse/APP-7"
	if key, ok := c.Match(ju); !ok || key != "jira.example.com" {
		t.Fatalf("command match %q %v", key, ok)
	}
	_ = c.Move(ctx, ju, "", "In Review")
	_ = c.Note(ctx, ju, "a note")
	if !slices.Equal(cmds, []string{
		`jira move "$HANDCAR_TICKET_URL" "$HANDCAR_TICKET_STATE" [HANDCAR_TICKET_URL=` + ju + ` PREREVIEW_TICKET_URL=` + ju + ` HANDCAR_TICKET_STATE=In Review PREREVIEW_TICKET_STATE=In Review]|`,
		`jira comment "$HANDCAR_TICKET_URL" [HANDCAR_TICKET_URL=` + ju + ` PREREVIEW_TICKET_URL=` + ju + ` HANDCAR_TICKET_STATE= PREREVIEW_TICKET_STATE=]|a note`,
	}) {
		t.Errorf("commands %q", cmds)
	}
	if _, ok := c.Match("https://other.example.com/x/1"); ok {
		t.Error("a host with no commands matched")
	}
}

// A link or state a shell would read as code reaches a command as data only.
func TestTracker_CommandValuesAreNotCode(t *testing.T) {
	lib := t.TempDir()
	out := filepath.Join(t.TempDir(), "got")
	if err := os.WriteFile(filepath.Join(lib, trackersFile), []byte(`{"jira.example.com":{"note":"cat > /dev/null","move":"printf '%s|%s' {url} {state} > `+out+`"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	c := CommandTracker{Library: lib}
	u, state := "https://jira.example.com/browse/APP-7?x=$(touch pwned)", "Done'; touch pwned2; '"
	if err := c.Move(context.Background(), u, "", state); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(out); string(got) != u+"|"+state {
		t.Errorf("the command got %q", got)
	}
	for _, f := range []string{"pwned", "pwned2"} {
		if _, err := os.Stat(f); err == nil {
			os.Remove(f)
			t.Errorf("%s was run", f)
		}
	}
	if _, ok := (GitHubIssues{}).Match("https://github.com/a;b/c/issues/1"); ok {
		t.Error("a GitHub link with shell characters matched")
	}
}
