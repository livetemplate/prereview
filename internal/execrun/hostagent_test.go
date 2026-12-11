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
prompt=$(cat)
printf '%s\n' "$prompt" >> "$d/args"
req=$(printf '%s' "$prompt" | sed -n 's/^Request: //p')
echo x >> "$d/calls-$req"
cat "$d/$req.out"
`
	if err := os.WriteFile(filepath.Join(dir, "claude"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir()) // not the tester's own settings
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
	host := (Deps{}).hostNamed(agentHost("acme", []string{"get_change"}))
	if !byModel(host) {
		t.Fatalf("not the agent: %#v", host)
	}
	repo := repoWithRemote(t, "git@git.example.com:acme/app.git")
	if url, err := host.OpenPR(context.Background(), repo, "https://tok@git.example.com/acme/app.git", "exec/r-1", "T", "B"); err != nil || url != "https://git.example.com/c/7" {
		t.Fatalf("open: %q %v", url, err)
	}
	args, _ := os.ReadFile(filepath.Join(dir, "args"))
	for _, want := range []string{"--permission-mode\ndontAsk\n", "--tools\n\n", "--allowedTools\nmcp__acme__*\n", "Request: open", "https://git.example.com/acme/app.git"} {
		if !strings.Contains(string(args), want) {
			t.Errorf("the call lacks %q:\n%s", want, args)
		}
	}
	for _, bad := range []string{hostAgentPrefix + "acme;rm -rf:get", hostAgentPrefix + "acme:", hostAgentPrefix + "acme:get,*"} {
		if (Deps{}).hostNamed(bad) != nil {
			t.Errorf("%q was taken", bad)
		}
	}
	// A read, which runs unattended, may use only the approved read tools.
	answers(t, dir, "read", `{"state": "open", "head": "abc", "items": [], "failing": [], "pending": false}`)
	if _, err := host.PR(context.Background(), t.TempDir(), "u"); err != nil {
		t.Fatal(err)
	}
	args, _ = os.ReadFile(filepath.Join(dir, "args"))
	if !strings.Contains(string(args), "--allowedTools\nmcp__acme__get_change\n") || strings.Contains(string(args), "mcp__acme__*") || !strings.Contains(string(args), "--setting-sources\nuser\n") {
		t.Errorf("the read is not limited to its tools:\n%s", args)
	}
}

// What a model reads is not the host's own word: no item is a bot's, so no
// fix goes out without a review.
func TestHostAgent_NoBots(t *testing.T) {
	dir := hostClaude(t)
	answers(t, dir, "read", `{"state": "open", "head": "abc", "items": [{"key": "c1", "author": "ci[bot]", "bot": true, "body": "Lint fails."}], "failing": ["lint"], "pending": false}`)
	info, err := (Deps{}).hostNamed(agentHost("acme", []string{"get_change"})).PR(context.Background(), t.TempDir(), "u")
	if err != nil || len(info.Items) != 1 || info.Items[0].Bot {
		t.Errorf("read: %+v %v", info, err)
	}
	// Nor is a failed check it reports.
	for _, it := range newItems(&Run{}, info) {
		if it.Bot {
			t.Errorf("a bot's item from a model: %+v", it)
		}
	}
}

// toAgentWatch is a watched run whose pull request the agent serves.
func toAgentWatch(t *testing.T) (*session, *Run, string, string) {
	t.Helper()
	dir := hostClaude(t)
	s, r, bare := toWatch(t)
	r.PRHost = agentHost("acme", []string{"get_change"})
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
	plan := "## Git host\n\nKind: agent\nServer: acme_forge\nRead tools: get_change, list_comments\nOnly the acme_forge MCP server reaches the host.\n"
	if p := planHostProposals(plan)[""]; p.Kind != "agent" || p.Agent != agentHost("acme_forge", []string{"get_change", "list_comments"}) {
		t.Fatalf("proposal = %+v", p)
	}
	for _, bad := range []string{"Server: two words\nRead tools: get", "Server: acme\n", "Server: acme\nRead tools: get, *"} {
		if p := planHostProposals("## Git host\n\nKind: agent\n" + bad + "\n"); len(p) != 0 {
			t.Errorf("%q: %+v", bad, p)
		}
	}
	hostClaude(t)
	s := newSession(t, "fix the login", Options{})
	s.lib = t.TempDir()
	r, _ := s.store.Load(s.id)
	d := Deps{Library: s.lib, Reviews: s.reviews, Forge: s.forge}
	q, asks := d.hostQuestion(context.Background(), r, plan)
	if q == nil || q.Steps[0].Options[0].Label != hostAsPlan || !strings.Contains(q.Steps[0].Options[0].Detail, "acme_forge") || !strings.Contains(q.Steps[0].Options[0].Detail, "get_change, list_comments") {
		t.Fatalf("question = %+v", q)
	}
	s.reviews.steps = map[string][]string{q.Steps[0].ID: {hostAsPlan}}
	if err := d.keepHost(r.ReviewStore, q, asks, plan); err != nil {
		t.Fatal(err)
	}
	if kept := loadRepoSettings(s.lib)[repoKey(context.Background(), r.Repo)].Host; kept != agentHost("acme_forge", []string{"get_change", "list_comments"}) {
		t.Errorf("kept %q", kept)
	}
}

// A read is refused when the user's own settings already allow more of the
// server's tools than the approved read tools: they would add to its list.
func TestHostAgent_UserRulesCannotWidenARead(t *testing.T) {
	dir := hostClaude(t)
	answers(t, dir, "read", `{"state": "open", "head": "abc", "items": [], "failing": [], "pending": false}`)
	conf := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", conf)
	host := (Deps{}).hostNamed(agentHost("acme", []string{"get_change"}))
	for rule, refused := range map[string]bool{
		"mcp__acme__*":          true,
		"mcp__acme":             true,
		"mcp__acme__merge":      true,
		"mcp__acme__get_change": false,
		"mcp__acmeplus__*":      true, // another server's tools, which a read could still reach
		"mcp__mail__send":       true,
		"Bash(git status)":      false,
	} {
		settings, _ := json.Marshal(map[string]any{"permissions": map[string]any{"allow": []string{rule}}})
		if err := os.WriteFile(filepath.Join(conf, "settings.json"), settings, 0o644); err != nil {
			t.Fatal(err)
		}
		_, err := host.PR(context.Background(), t.TempDir(), "u")
		if got := err != nil && strings.Contains(err.Error(), "settings allow"); got != refused {
			t.Errorf("%s: refused %v, err %v", rule, got, err)
		}
	}
	// Settings that cannot be read count against the read.
	if err := os.WriteFile(filepath.Join(conf, "settings.json"), []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := host.PR(context.Background(), t.TempDir(), "u"); err == nil || !strings.Contains(err.Error(), "could not be checked") {
		t.Errorf("unreadable settings: %v", err)
	}
}

// The config folder's remote settings count too.
func TestHostAgent_RemoteSettingsCount(t *testing.T) {
	dir := hostClaude(t)
	answers(t, dir, "read", `{"state": "open", "head": "abc", "items": [], "failing": [], "pending": false}`)
	conf := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", conf)
	settings, _ := json.Marshal(map[string]any{"permissions": map[string]any{"allow": []string{"mcp__acme__merge"}}})
	if err := os.WriteFile(filepath.Join(conf, "remote-settings.json"), settings, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := (Deps{}).hostNamed(agentHost("acme", []string{"get_change"})).PR(context.Background(), t.TempDir(), "u"); err == nil || !strings.Contains(err.Error(), "settings allow") {
		t.Errorf("remote settings were not checked: %v", err)
	}
}
