package execrun

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fakeHostProgram answers the contract as a team's adapter would. It keeps
// each request's input in dir/<request>.json.
const fakeHostProgram = `#!/bin/sh
d=$(dirname "$0")/../calls
mkdir -p "$d"
cat > "$d/$1.json"
case "$1" in
hosts) echo '{"hosts": true}' ;;
open) echo '{"url": "https://git.example.com/acme/app/changes/7"}' ;;
read) echo '{"state": "open", "head": "abc123", "items": [{"key": "c1@1", "author": "ci", "bot": true, "body": "Lint fails."}], "failing": ["lint"], "pending": false}' ;;
comment) echo '{"key": "c2@1"}' ;;
edit|merge) echo '{}' ;;
rerun) echo '{"unsupported": true}' ;;
broken) echo 'not json' ;;
extra) echo '{"url": "x", "surprise": 1}' ;;
fail) echo 'no such change' >&2; exit 3 ;;
slow) sleep 5 ;;
esac
`

// keptProgram keeps text as an approved adapter program in a new library.
func keptProgram(t *testing.T, text string) (Deps, hostProgram) {
	t.Helper()
	d := Deps{Library: t.TempDir()}
	name, err := keepProgram(d.Library, []byte(text))
	if err != nil {
		t.Fatal(err)
	}
	if c, ok := d.hostNamed(name).(hostContract); !ok || c.model {
		t.Fatalf("%q names no program", name)
	}
	return d, d.program(strings.TrimPrefix(name, hostProgramPrefix))
}

// Each request of the contract, and what it does with a bad answer.
func TestHostCmd_Contract(t *testing.T) {
	ctx := context.Background()
	d, prog := keptProgram(t, fakeHostProgram)
	p := hostContract{call: prog.call}
	dir := t.TempDir()
	if !p.Hosts("git@git.example.com:acme/app.git") {
		t.Error("hosts")
	}
	if url, err := p.OpenPR(ctx, dir, "", "exec/r-1", "Retry", "Why."); err != nil || url != "https://git.example.com/acme/app/changes/7" {
		t.Errorf("open: %q %v", url, err)
	}
	info, err := p.PR(ctx, dir, "https://git.example.com/acme/app/changes/7")
	if err != nil || info.State != "OPEN" || info.Head != "abc123" || len(info.Items) != 1 || !info.Items[0].Bot || info.Failing[0] != "lint" {
		t.Errorf("read: %+v %v", info, err)
	}
	if key, err := p.Comment(ctx, dir, "u", "Fixed."); err != nil || key != "c2@1" {
		t.Errorf("comment: %q %v", key, err)
	}
	if err := p.EditPR(ctx, dir, "u", "T", "B"); err != nil {
		t.Errorf("edit: %v", err)
	}
	if err := p.Merge(ctx, dir, "u", "abc123", "Retry"); err != nil {
		t.Errorf("merge: %v", err)
	}
	if err := p.RerunFailed(ctx, dir, "abc123"); err == nil || !strings.Contains(err.Error(), "cannot rerun") {
		t.Errorf("rerun: %v", err)
	}
	if in, _ := os.ReadFile(filepath.Join(d.Library, "calls", "merge.json")); !strings.Contains(string(in), `"head":"abc123"`) {
		t.Errorf("merge got %s", in)
	}

	for request, want := range map[string]string{
		"broken": "not what the contract says",
		"extra":  "not what the contract says",
		"fail":   "no such change",
	} {
		if err := prog.call(ctx, dir, request, map[string]string{}, &struct {
			URL string `json:"url"`
		}{}); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", request, err)
		}
	}
	prog.timeout = 200 * time.Millisecond
	if err := prog.call(ctx, dir, "slow", map[string]string{}, &struct{}{}); err == nil || !strings.Contains(err.Error(), "longer than") {
		t.Errorf("slow: %v", err)
	}
}

// The program gets its input as data: text that a shell would run reaches
// it as it is, and runs nothing.
func TestHostCmd_NoShell(t *testing.T) {
	d, prog := keptProgram(t, fakeHostProgram)
	p := hostContract{call: prog.call}
	dir := t.TempDir()
	title := "$(touch " + filepath.Join(dir, "ran") + ") `id` ; echo hi"
	if _, err := p.OpenPR(context.Background(), dir, "", "exec/r-1", title, "Why."); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "ran")); !os.IsNotExist(err) {
		t.Error("the title ran as a command")
	}
	if in, _ := os.ReadFile(filepath.Join(d.Library, "calls", "open.json")); !strings.Contains(string(in), "$(touch") {
		t.Errorf("open got %s", in)
	}
}

// A kept program whose text changed after the approval is not run.
func TestHostProgram_PinnedByHash(t *testing.T) {
	_, prog := keptProgram(t, fakeHostProgram)
	p := hostContract{call: prog.call}
	if err := os.WriteFile(prog.path, []byte(fakeHostProgram+"\n# one more line\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := p.OpenPR(context.Background(), t.TempDir(), "", "exec/r-1", "T", "B"); err != errChanged {
		t.Errorf("a changed program ran: %v", err)
	}
}

// A pull request goes on with the adapter that opened it, whatever the
// repository's kept host says later.
func TestHost_PinnedToTheOpener(t *testing.T) {
	ctx := context.Background()
	d, _ := keptProgram(t, fakeHostProgram)
	f := &fakeForge{}
	d.Forge = f
	repo := repoWithRemote(t, "git@git.example.com:acme/app.git")
	name, err := keepProgram(d.Library, []byte(fakeHostProgram))
	if err != nil {
		t.Fatal(err)
	}
	if err := saveLibJSON(d.Library, repoSettingsFile, map[string]RepoSettings{repoKey(ctx, repo): {Host: name}}); err != nil {
		t.Fatal(err)
	}
	r := &Run{RepoState: RepoState{Repo: repo, Worktree: repo, Branch: "exec/r-1"}}
	url, err := d.openWithHost(ctx, r, "", "T", "B")
	if err != nil || r.PRHost != name || !strings.Contains(url, "changes/7") {
		t.Fatalf("open: %q host %q err %v", url, r.PRHost, err)
	}
	if err := saveLibJSON(d.Library, repoSettingsFile, map[string]RepoSettings{repoKey(ctx, repo): {Host: hostGH}}); err != nil {
		t.Fatal(err)
	}
	if c, ok := d.prHost(ctx, &r.RepoState).(hostContract); !ok || c.model {
		t.Error("the pull request moved to another adapter")
	}
}
