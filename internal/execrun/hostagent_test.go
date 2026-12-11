package execrun

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// hostClaude puts a claude on PATH that keeps its arguments and answers each
// request with dir/<request>.out. It returns dir.
func hostClaude(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	script := `#!/bin/sh
d='` + dir + `'
printf '%s\n' "$@" > "$d/args"
req=$(printf '%s' "$2" | sed -n 's/^Request: //p')
echo x >> "$d/calls-$req"
cat "$d/$req.out"
`
	if err := os.WriteFile(filepath.Join(dir, "claude"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return dir
}

// answers has the fake claude reply answer, as its result, to request.
func answers(t *testing.T, dir, request, answer string) {
	t.Helper()
	out, _ := json.Marshal(map[string]any{"is_error": false, "result": answer})
	if err := os.WriteFile(filepath.Join(dir, request+".out"), out, 0o644); err != nil {
		t.Fatal(err)
	}
}

func calls(dir, request string) int {
	b, _ := os.ReadFile(filepath.Join(dir, "calls-"+request))
	return strings.Count(string(b), "x")
}

// Each request is one claude call with no built-in tools, allowed only the
// named server's tools, refusing anything else; a fenced reply is read.
func TestHostAgent_RestrictedCall(t *testing.T) {
	dir := hostClaude(t)
	answers(t, dir, "open", "```json\n{\"url\": \"https://git.example.com/c/7\"}\n```")
	host := (Deps{}).hostNamed(hostAgentPrefix + "acme")
	if !byModel(host) {
		t.Fatalf("not the agent: %#v", host)
	}
	if url, err := host.OpenPR(context.Background(), t.TempDir(), "exec/r-1", "T", "B"); err != nil || url != "https://git.example.com/c/7" {
		t.Fatalf("open: %q %v", url, err)
	}
	args, _ := os.ReadFile(filepath.Join(dir, "args"))
	for _, want := range []string{"--permission-mode\ndontAsk\n", "--tools\n\n", "--allowedTools\nmcp__acme__*\n", "Request: open"} {
		if !strings.Contains(string(args), want) {
			t.Errorf("the call lacks %q:\n%s", want, args)
		}
	}
	if (Deps{}).hostNamed(hostAgentPrefix+"acme;rm -rf") != nil {
		t.Error("a server name that is not a name was taken")
	}
}

// What a model reads is not the host's own word: no item is a bot's, so no
// fix goes out without a review.
func TestHostAgent_NoBots(t *testing.T) {
	dir := hostClaude(t)
	answers(t, dir, "read", `{"state": "open", "head": "abc", "items": [{"key": "c1", "author": "ci[bot]", "bot": true, "body": "Lint fails."}], "failing": [], "pending": false}`)
	info, err := (Deps{}).hostNamed(hostAgentPrefix+"acme").PR(context.Background(), t.TempDir(), "u")
	if err != nil || len(info.Items) != 1 || info.Items[0].Bot {
		t.Errorf("read: %+v %v", info, err)
	}
}

// toAgentWatch is a watched run whose pull request the agent serves.
func toAgentWatch(t *testing.T) (*session, *Run, string, string) {
	t.Helper()
	dir := hostClaude(t)
	s, r, bare := toWatch(t)
	r.PRHost = hostAgentPrefix + "acme"
	if err := s.store.Save(r); err != nil {
		t.Fatal(err)
	}
	return s, r, bare, dir
}

// "Merged" from the agent counts only once git shows the change on the base.
func TestHostAgent_AnswerCheckedWithGit(t *testing.T) {
	s, r, bare, dir := toAgentWatch(t)
	answers(t, dir, "read", `{"state": "merged", "head": "`+r.Pushed+`", "items": [], "failing": [], "pending": false}`)
	out, r, err := s.call(true)
	var stop *StopError
	if !errors.As(err, &stop) || !strings.Contains(stop.Reason, "does not hold the change") || r.Merged {
		t.Fatalf("an unconfirmed merge was taken: merged %v err %v\n%s", r.Merged, err, out)
	}

	landOnBase(t, r, bare, "squash")
	r.Stage = StageWatch
	if err := s.store.Save(r); err != nil {
		t.Fatal(err)
	}
	if out, r, err = s.call(true); err != nil || r.Stage != StageDone || !r.Merged {
		t.Errorf("a confirmed merge: stage %q merged %v err %v\n%s", r.Stage, r.Merged, err, out)
	}

	// A head the run did not push is refused, as from any host.
	s, r, _, dir = toAgentWatch(t)
	answers(t, dir, "read", `{"state": "open", "head": "0123456789abcdef0123456789abcdef01234567", "items": [], "failing": [], "pending": false}`)
	if _, _, err := s.call(true); !errors.As(err, &stop) || !strings.Contains(stop.Reason, "which this run did not push") {
		t.Errorf("a head the run did not push: %v", err)
	}
}

// Each read is a model call, so a host the agent serves is read once an
// AgentPoll, not every poll.
func TestHostAgent_ReadsEvery15Minutes(t *testing.T) {
	s, r, _, dir := toAgentWatch(t)
	answers(t, dir, "read", `{"state": "open", "head": "`+r.Pushed+`", "items": [], "failing": [], "pending": true}`)
	s.quiet = 80 * time.Millisecond
	if _, r, _ = s.call(true); r.Stage != StagePaused {
		t.Fatalf("stage %q", r.Stage)
	}
	if n := calls(dir, "read"); n != 1 {
		t.Errorf("%d reads in one quiet spell of millisecond polls", n)
	}
}

// The plan names the server the agent works through, and the question offers
// it only where claude can run; the answer keeps that server.
func TestHostFind_Agent(t *testing.T) {
	plan := "## Git host\n\nKind: agent\nServer: acme_forge\nOnly the acme_forge MCP server reaches the host.\n"
	if p := planHostProposals(plan)[""]; p.Kind != "agent" || p.Server != "acme_forge" {
		t.Fatalf("proposal = %+v", p)
	}
	if p := planHostProposals("## Git host\n\nKind: agent\nServer: two words\n"); len(p) != 0 {
		t.Errorf("a server that is not a name: %+v", p)
	}
	hostClaude(t)
	s := newSession(t, "fix the login", Options{})
	s.lib = t.TempDir()
	r, _ := s.store.Load(s.id)
	d := Deps{Library: s.lib, Reviews: s.reviews, Forge: s.forge}
	q, asks := d.hostQuestion(context.Background(), r, plan)
	if q == nil || q.Steps[0].Options[0].Label != hostAsPlan || !strings.Contains(q.Steps[0].Options[0].Detail, "acme_forge") {
		t.Fatalf("question = %+v", q)
	}
	s.reviews.steps = map[string][]string{q.Steps[0].ID: {hostAsPlan}}
	if err := d.keepHost(r.ReviewStore, q, asks, plan); err != nil {
		t.Fatal(err)
	}
	if kept := loadRepoSettings(s.lib)[repoKey(context.Background(), r.Repo)].Host; kept != hostAgentPrefix+"acme_forge" {
		t.Errorf("kept %q", kept)
	}
}
