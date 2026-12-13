package execrun

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"regexp"
	"runtime"
	"slices"
	"strings"

	"github.com/livetemplate/handcar/internal/library"
	"github.com/livetemplate/handcar/internal/names"
	"github.com/livetemplate/handcar/internal/review"
)

// A run keeps the ticket its task came from up to date: at three steps it
// moves the ticket to the state the reviewer mapped for that step, and posts
// a fixed note. Each step is asked, Send or Skip, on the review whose
// approval leads to it, and nothing is sent before that approval. The tracker
// is an adapter, so a team on another tracker can plug in its own.

// Tracker is one kind of ticket tracker.
type Tracker interface {
	// Match reports whether the tracker owns the ticket at url, and the key
	// its state mapping is kept under (a GitHub repository, a Jira project).
	Match(url string) (key string, ok bool)
	// States is the states a ticket can take; nil when it cannot list them.
	States(ctx context.Context, url string) ([]string, error)
	// Move puts the ticket in state; from is the state exec last moved it to.
	Move(ctx context.Context, url, from, state string) error
	// Note posts text, plain Markdown, as a comment.
	Note(ctx context.Context, url, text string) error
	// Read is the ticket as it stands, for exec to compare with what it sent.
	Read(ctx context.Context, url string) (Ticket, error)
	// Restore is the command that puts the ticket back the way before says,
	// from moved (the state exec last moved it to); "" when there is none.
	Restore(url string, before Ticket, moved string) string
}

// Ticket is a ticket as a tracker reads it.
type Ticket struct {
	// Title and Body are the ticket's text, read when a run starts from its
	// link; a tracker that cannot read them leaves them empty.
	Title    string          `json:"title,omitempty"`
	Body     string          `json:"body,omitempty"`
	State    string          `json:"state"`
	Labels   []string        `json:"labels,omitempty"`
	Comments []TicketComment `json:"comments,omitempty"`
}

// TicketComment is one comment on a ticket.
type TicketComment struct {
	Author string `json:"author"`
	Body   string `json:"body"`
}

// The run's steps that can move a ticket, in order.
const (
	stepStarted = "started"
	stepReview  = "review"
	stepDone    = "done"
	leaveIt     = "Leave it"
	ticketSend  = "Send"
	ticketSkip  = "Skip"
	ticketsFile = "exec-tickets.json"
	mapQuestion = besideQuestion + "ticket-map-"
)

var stepNames = map[string]string{stepStarted: "started", stepReview: "in review", stepDone: "done"}

// ticketNote is the fixed sentence exec posts at a step. It holds no text from
// the agent.
func ticketNote(step string, links []string) string {
	switch step {
	case stepStarted:
		return "prereview: work on this has started. The goal and the plan are approved."
	case stepReview:
		return "prereview: the pull request is open: " + strings.Join(links, ", ") + "."
	}
	return "prereview: merged: " + strings.Join(links, ", ") + "."
}

// tracker is the tracker that owns the run's ticket, if any.
func (d Deps) tracker(r *Run) (Tracker, string, bool) {
	if !r.M3 || !IsURL(r.Input) {
		return nil, "", false
	}
	for _, t := range d.Trackers {
		if key, ok := t.Match(r.Input); ok {
			return t, key, true
		}
	}
	return nil, "", false
}

func loadTicketMaps(lib string) map[string]map[string]string {
	if m := loadLibJSON[map[string]map[string]string](lib, ticketsFile); m != nil {
		return m
	}
	return map[string]map[string]string{}
}

// bestStates is up to three of states that fit step by name.
func bestStates(step string, states []string) []string {
	words := map[string][]string{stepStarted: {"progress", "doing", "started", "wip", "active"},
		stepReview: {"review"}, stepDone: {"done", "closed", "complete", "resolved", "merged"}}[step]
	var out []string
	for _, s := range states {
		l := strings.ToLower(s)
		if slices.ContainsFunc(words, func(w string) bool { return strings.Contains(l, w) }) && len(out) < 3 {
			out = append(out, s)
		}
	}
	return out
}

// ticketQuestions are what the goal and plan page asks about the ticket: the
// state for each step, the first time the run meets this tracker, and whether
// to send the "started" update.
func (d Deps) ticketQuestions(ctx context.Context, r *Run) []review.QuestionSet {
	t, key, ok := d.tracker(r)
	if !ok {
		return nil
	}
	var out []review.QuestionSet
	if _, kept := loadTicketMaps(d.Library)[key]; !kept {
		states, _ := t.States(ctx, r.Input)
		var steps []review.QuestionStep
		for _, step := range []string{stepStarted, stepReview, stepDone} {
			var opts []review.QuestionOption
			for _, s := range bestStates(step, states) {
				opts = append(opts, review.QuestionOption{Label: s})
			}
			opts = append(opts, review.QuestionOption{Label: leaveIt, Detail: "This step does not move the ticket."})
			if len(opts) < 2 {
				opts = append(opts, review.QuestionOption{Label: stackTyped, Detail: "Pick Something else below and type the state's name."})
			}
			steps = append(steps, review.QuestionStep{ID: step, Header: stepNames[step],
				Prompt: "When the run is " + stepNames[step] + ", which state should " + r.Input + " move to? Asked once for " + key + "; the answer is kept.", Options: opts})
		}
		out = append(out, review.QuestionSet{ID: mapQuestion + hashBytes([]byte(key))[:8], File: approvalFile, NoWork: true, Kind: review.QuestionKindFile, Steps: steps})
	}
	return append(out, sendQuestion(r, stepStarted, nil, approvalFile))
}

// sendQuestion asks whether to send step's update, with the note's exact text.
func sendQuestion(r *Run, step string, links []string, file string) review.QuestionSet {
	note := ticketNote(step, links)
	if step != stepStarted && len(links) == 0 {
		note = ticketNote(step, []string{"(its link)"})
	}
	return review.QuestionSet{ID: sendQuestionID(r, step), File: file, NoWork: true, Kind: review.QuestionKindFile,
		Steps: []review.QuestionStep{{ID: "send", Header: "Ticket",
			Prompt:  "When you approve this page, update " + r.Input + ": move it to the state mapped for \"" + stepNames[step] + "\", and post this note: «" + note + "» Send it?",
			Options: []review.QuestionOption{{Label: ticketSend}, {Label: ticketSkip, Detail: "The ticket is left as it is at this step."}}}}}
}

// keepTicketAnswers records the mapping answered on store, and whether the
// "started" update was approved.
func (d Deps) keepTicketAnswers(ctx context.Context, r *Run, store string, asked []review.QuestionSet) {
	_, key, ok := d.tracker(r)
	if !ok {
		return
	}
	for _, q := range asked {
		if !strings.HasPrefix(q.ID, mapQuestion) {
			continue
		}
		mapping := map[string]string{}
		for _, step := range q.Steps {
			picked, typed, err := d.Reviews.StepAnswer(store, q.ID, step.ID)
			switch {
			case err != nil:
			case strings.TrimSpace(typed) != "":
				mapping[step.ID] = strings.TrimSpace(typed)
			case len(picked) > 0 && picked[0] != leaveIt && picked[0] != stackTyped:
				mapping[step.ID] = picked[0]
			}
		}
		all := loadTicketMaps(d.Library)
		all[key] = mapping
		if err := saveLibJSON(d.Library, ticketsFile, all); err != nil {
			fmt.Fprintf(d.Out, "NOTE   the ticket's states were not kept: %v\n", err)
		}
	}
}

// sendQuestionID is the id of step's Send or Skip question in run r.
func sendQuestionID(r *Run, step string) string {
	return besideQuestion + "ticket-" + step + "-" + hashBytes([]byte(r.ID))[:6]
}

// sendApproved reports whether the reviewer picked Send on step's question.
func (d Deps) sendApproved(r *Run, store, step string) bool {
	picked, _, err := d.Reviews.StepAnswer(store, sendQuestionID(r, step), "send")
	return err == nil && slices.Contains(picked, ticketSend)
}

// ticketStep sends step's update if the reviewer approved it on store. A
// failure is noted on the timeline, and the run goes on.
func (d Deps) ticketStep(ctx context.Context, r *Run, store, step string, links []string) {
	t, key, ok := d.tracker(r)
	if !ok || !d.sendApproved(r, store, step) {
		return
	}
	note := func(s string) { d.Store.record(r.ID, Entry{Note: s}); fmt.Fprintf(d.Out, "TICKET %s\n", s) }
	now, err := t.Read(ctx, r.Input)
	if err == nil {
		if r.TicketBefore == nil {
			before := now
			before.Comments = nil
			r.TicketBefore = &before
		}
		if changed := d.unexplained(r, now); changed != "" {
			r.TicketNote = changed
			note(changed)
		}
	}
	if state := loadTicketMaps(d.Library)[key][step]; state != "" {
		if err := t.Move(ctx, r.Input, r.TicketMoved, state); err != nil {
			note("The ticket was not moved to " + state + ": " + err.Error())
		} else {
			r.TicketMoved = state
		}
	}
	text := ticketNote(step, links)
	if err := t.Note(ctx, r.Input, text); err != nil {
		note("The note was not posted on the ticket: " + err.Error())
		return
	}
	r.TicketPosted = append(r.TicketPosted, text)
	if after, err := t.Read(ctx, r.Input); err == nil {
		r.TicketSeen = len(after.Comments)
		for _, c := range after.Comments {
			if c.Body == text {
				r.TicketMe = c.Author
			}
		}
	}
	note("Updated " + r.Input + " (" + stepNames[step] + ").")
}

// unexplained is what changed on the ticket, from the reviewer's account,
// that exec did not send: the agent has the account's credentials and could
// post on its own. It finds this after the fact; it cannot stop it.
func (d Deps) unexplained(r *Run, now Ticket) string {
	if r.TicketMe == "" || len(now.Comments) <= r.TicketSeen {
		return ""
	}
	n := 0
	for _, c := range now.Comments[r.TicketSeen:] {
		if c.Author == r.TicketMe && !slices.Contains(r.TicketPosted, c.Body) {
			n++
		}
	}
	if n == 0 {
		return ""
	}
	return fmt.Sprintf("%d comment%s on the ticket from your account that exec did not post. Look at them.", n, library.Plural(n))
}

// RestoreTicket is what to run to put r's ticket back as it was before the
// run moved it; "" when it was never moved.
func (d Deps) RestoreTicket(r *Run) string {
	t, _, ok := d.tracker(r)
	if !ok || r.TicketBefore == nil || r.TicketMoved == "" {
		return ""
	}
	return t.Restore(r.Input, *r.TicketBefore, r.TicketMoved)
}

// GitHubIssues is the tracker for GitHub issues, through the `gh` CLI. A
// state is a label, or "closed".
type GitHubIssues struct {
	// Run runs gh with args and stdin; nil runs the real gh.
	Run func(ctx context.Context, stdin string, args ...string) ([]byte, error)
}

// Owner and repository names are only these characters on GitHub, so a link
// that matches holds nothing a shell reads.
var ghTicketRE = regexp.MustCompile(`^https://github\.com/([A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+)/issues/\d+$`)

func (g GitHubIssues) gh(ctx context.Context, stdin string, args ...string) ([]byte, error) {
	if g.Run != nil {
		return g.Run(ctx, stdin, args...)
	}
	return ghRun(ctx, "", stdin, args...)
}

func (GitHubIssues) Match(u string) (string, bool) {
	m := ghTicketRE.FindStringSubmatch(u)
	if m == nil {
		return "", false
	}
	return "github.com/" + m[1], true
}

func (g GitHubIssues) States(ctx context.Context, u string) ([]string, error) {
	repo := ghTicketRE.FindStringSubmatch(u)[1]
	out, err := g.gh(ctx, "", "label", "list", "-R", repo, "--limit", "200", "--json", "name", "--jq", ".[].name")
	if err != nil {
		return nil, err
	}
	return append(nonEmptyLines(out), "closed"), nil
}

func (g GitHubIssues) Move(ctx context.Context, u, from, state string) error {
	if state == "closed" {
		_, err := g.gh(ctx, "", "issue", "close", u)
		return err
	}
	args := []string{"issue", "edit", u, "--add-label", state}
	if from != "" && from != "closed" && from != state {
		args = append(args, "--remove-label", from)
	}
	_, err := g.gh(ctx, "", args...)
	return err
}

func (g GitHubIssues) Note(ctx context.Context, u, text string) error {
	_, err := g.gh(ctx, text, "issue", "comment", u, "--body-file", "-")
	return err
}

func (g GitHubIssues) Read(ctx context.Context, u string) (Ticket, error) {
	out, err := g.gh(ctx, "", "issue", "view", u, "--json", "title,body,state,labels,comments")
	if err != nil {
		return Ticket{}, err
	}
	var v struct {
		Title  string `json:"title"`
		Body   string `json:"body"`
		State  string `json:"state"`
		Labels []struct {
			Name string `json:"name"`
		} `json:"labels"`
		Comments []struct {
			Author struct {
				Login string `json:"login"`
			} `json:"author"`
			Body string `json:"body"`
		} `json:"comments"`
	}
	if err := json.Unmarshal(out, &v); err != nil {
		return Ticket{}, err
	}
	t := Ticket{Title: v.Title, Body: v.Body, State: strings.ToLower(v.State)}
	for _, l := range v.Labels {
		t.Labels = append(t.Labels, l.Name)
	}
	for _, c := range v.Comments {
		t.Comments = append(t.Comments, TicketComment{Author: c.Author.Login, Body: c.Body})
	}
	return t, nil
}

func (GitHubIssues) Restore(u string, before Ticket, moved string) string {
	if moved == "closed" {
		if before.State == "open" {
			return "gh issue reopen " + ShellQuote(u)
		}
		return ""
	}
	if slices.Contains(before.Labels, moved) {
		return ""
	}
	return "gh issue edit " + ShellQuote(u) + " --remove-label " + ShellQuote(moved)
}

// CommandTracker is a tracker the user sets up in their library, by host:
// commands that post a note, move a ticket and, optionally, list its states
// and read it. {url} and {state} are filled in; a note comes on stdin.
type CommandTracker struct {
	Library string
	Run     func(ctx context.Context, stdin, command string) ([]byte, error)
}

// TrackerCommands is one host's entry in the library's exec-trackers.json.
type TrackerCommands struct {
	Note   string `json:"note"`
	Move   string `json:"move"`
	States string `json:"states,omitempty"` // one state per line
	Read   string `json:"read,omitempty"`   // a Ticket as JSON
}

const trackersFile = "exec-trackers.json"

func (c CommandTracker) commands(u string) (TrackerCommands, bool) {
	p, err := url.Parse(u)
	if err != nil || p.Host == "" || c.Library == "" {
		return TrackerCommands{}, false
	}
	cmds, ok := loadLibJSON[map[string]TrackerCommands](c.Library, trackersFile)[p.Host]
	return cmds, ok && cmds.Note != ""
}

// The ticket's link and state reach a command as environment variables, which
// the shell expands without reading them as code: {url} and {state} in the
// command stand for them.
const (
	ticketURLVar   = names.EnvPrefix + "TICKET_URL"
	ticketStateVar = names.EnvPrefix + "TICKET_STATE"
)

// withVars puts the variables in place of {url} and {state}, quoted for the
// platform's shell.
func withVars(command string) string {
	ref := func(v string) string { return `"$` + v + `"` }
	if runtime.GOOS == "windows" {
		ref = func(v string) string { return `"%` + v + `%"` }
	}
	return strings.NewReplacer("{url}", ref(ticketURLVar), "{state}", ref(ticketStateVar)).Replace(command)
}

func (c CommandTracker) run(ctx context.Context, stdin, command, u, state string) ([]byte, error) {
	if command == "" {
		return nil, errors.New("no command is set for this")
	}
	full := withVars(command)
	// Both prefixes: a command written for prereview reads $PREREVIEW_TICKET_URL.
	env := append(names.EnvPairs("TICKET_URL", u), names.EnvPairs("TICKET_STATE", state)...)
	if c.Run != nil {
		return c.Run(ctx, stdin, full+" ["+strings.Join(env, " ")+"]")
	}
	cmd := shellCmd(ctx, "", full)
	cmd.Env = append(append(os.Environ(), cmd.Env...), env...)
	cmd.Stdin = strings.NewReader(stdin)
	return cmd.Output()
}

func (c CommandTracker) Match(u string) (string, bool) {
	if _, ok := c.commands(u); !ok {
		return "", false
	}
	p, _ := url.Parse(u)
	return p.Host, true
}

func (c CommandTracker) States(ctx context.Context, u string) ([]string, error) {
	cmds, _ := c.commands(u)
	if cmds.States == "" {
		return nil, nil
	}
	out, err := c.run(ctx, "", cmds.States, u, "")
	return nonEmptyLines(out), err
}

func (c CommandTracker) Move(ctx context.Context, u, _, state string) error {
	cmds, _ := c.commands(u)
	_, err := c.run(ctx, "", cmds.Move, u, state)
	return err
}

func (c CommandTracker) Note(ctx context.Context, u, text string) error {
	cmds, _ := c.commands(u)
	_, err := c.run(ctx, text, cmds.Note, u, "")
	return err
}

func (c CommandTracker) Read(ctx context.Context, u string) (Ticket, error) {
	cmds, _ := c.commands(u)
	if cmds.Read == "" {
		return Ticket{}, errors.New("no read command")
	}
	out, err := c.run(ctx, "", cmds.Read, u, "")
	if err != nil {
		return Ticket{}, err
	}
	var t Ticket
	return t, json.Unmarshal(out, &t)
}

func (c CommandTracker) Restore(u string, before Ticket, _ string) string {
	cmds, ok := c.commands(u)
	if !ok || before.State == "" || cmds.Move == "" {
		return ""
	}
	var vars []string
	for _, kv := range append(names.EnvPairs("TICKET_URL", u), names.EnvPairs("TICKET_STATE", before.State)...) {
		k, v, _ := strings.Cut(kv, "=")
		vars = append(vars, k+"="+ShellQuote(v))
	}
	return strings.Join(vars, " ") + " " + withVars(cmds.Move)
}

// nonEmptyLines is out's lines, blank ones left out. A state name can hold
// spaces, so lines, not words.
func nonEmptyLines(out []byte) []string {
	return slices.DeleteFunc(strings.Split(strings.TrimSpace(string(out)), "\n"), func(s string) bool { return strings.TrimSpace(s) == "" })
}

// ShellQuote is s as one word for a POSIX shell: as it is when it holds only
// characters a shell reads as themselves, else in single quotes. For commands
// printed for the reviewer to run.
func ShellQuote(s string) string {
	if s != "" && strings.Trim(s, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-_./:=@") == "" {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// ticketNoteLine is the banner line for what changed on the ticket that exec
// did not send; empty when nothing did.
func (r *Run) ticketNoteLine() string {
	if r.TicketNote == "" {
		return ""
	}
	return " **The ticket: " + inertCode(r.TicketNote) + "**"
}
