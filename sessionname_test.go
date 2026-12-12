package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The name is --name, else the Claude Code session's own title (a /rename
// beats Claude's automatic one), else the folder's or file's name.
func TestSessionName(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", dir)
	project := filepath.Join(dir, "projects", "-home-me-app")
	if err := os.MkdirAll(project, 0o700); err != nil {
		t.Fatal(err)
	}
	id := "ecf06d61-2bb1-489a-b1fe-67027346e475"
	write := func(lines ...string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(project, id+".jsonl"), []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	repo := reviewTarget{RepoPath: "/home/me/app"}

	t.Setenv("CLAUDE_CODE_SESSION_ID", id)
	write(`{"type":"user","message":"hi"}`, `{"type":"ai-title","aiTitle":"Fix the login"}`)
	if got := sessionName("", repo); got != "Fix the login" {
		t.Errorf("Claude's own title: %q", got)
	}
	write(`{"type":"ai-title","aiTitle":"Fix the login"}`, `{"type":"custom-title","customTitle":"handcar"}`, `{"type":"ai-title","aiTitle":"Later"}`)
	if got := sessionName("", repo); got != "handcar" {
		t.Errorf("the session's /rename name: %q", got)
	}
	if got := sessionName("  docs pass ", repo); got != "docs pass" {
		t.Errorf("--name: %q", got)
	}

	t.Setenv("CLAUDE_CODE_SESSION_ID", "../../etc/passwd")
	if got := sessionName("", repo); got != "app" {
		t.Errorf("an id that is not one: %q", got)
	}
	t.Setenv("CLAUDE_CODE_SESSION_ID", "")
	if got := sessionName("", reviewTarget{RepoPath: "/home/me/plans", SingleFile: "plan.md"}); got != "plan.md" {
		t.Errorf("a file's name: %q", got)
	}
	if got := sessionName(strings.Repeat("x", 60), repo); len([]rune(got)) != sessionNameMax || !strings.HasSuffix(got, "…") {
		t.Errorf("a long name is cut: %q", got)
	}
}

// A long transcript is read from its end first; a title only near the start
// is still found.
func TestClaudeSessionTitle_LongTranscript(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", dir)
	project := filepath.Join(dir, "projects", "p")
	if err := os.MkdirAll(project, 0o700); err != nil {
		t.Fatal(err)
	}
	id := "abcdef12-3456"
	filler := strings.Repeat(`{"type":"assistant","text":"`+strings.Repeat("a", 1000)+`"}`+"\n", claudeTitleTail/1000+10)
	data := `{"type":"custom-title","customTitle":"early"}` + "\n" + filler
	if err := os.WriteFile(filepath.Join(project, id+".jsonl"), []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := claudeSessionTitle(id); got != "early" {
		t.Errorf("title before the tail: %q", got)
	}
	if got := claudeSessionTitle("missing-session"); got != "" {
		t.Errorf("no transcript: %q", got)
	}
}
