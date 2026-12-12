package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// sessionNameMax caps the name the toolbar shows; the page cuts it shorter.
const sessionNameMax = 40

// sessionName is the short name the toolbar and the tab title show, so a
// reviewer with several reviews open can tell them apart: --name, else the
// title of the Claude Code session that launched the review, else the
// reviewed folder's or file's name.
func sessionName(flagName string, tgt reviewTarget) string {
	name := strings.TrimSpace(flagName)
	if name == "" {
		name = claudeSessionTitle(os.Getenv("CLAUDE_CODE_SESSION_ID"))
	}
	if name == "" {
		name = filepath.Base(tgt.RepoPath)
		if tgt.SingleFile != "" {
			name = tgt.SingleFile
		}
	}
	if r := []rune(name); len(r) > sessionNameMax {
		name = string(r[:sessionNameMax-1]) + "…"
	}
	return name
}

var sessionIDRE = regexp.MustCompile(`^[A-Za-z0-9-]{8,64}$`)

// claudeTitleTail is how much of a transcript's end is read first: Claude Code
// writes the title line again as the session goes on.
const claudeTitleTail = 2 << 20

// claudeSessionTitle is the title of Claude Code session id: the name the user
// gave it (/rename), else the one Claude chose. It reads the session's
// transcript, which is Claude Code's own format and not a published one, so
// anything unexpected gives "" and the caller falls back.
func claudeSessionTitle(id string) string {
	if !sessionIDRE.MatchString(id) {
		return ""
	}
	dir := os.Getenv("CLAUDE_CONFIG_DIR")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return ""
		}
		dir = filepath.Join(home, ".claude")
	}
	paths, _ := filepath.Glob(filepath.Join(dir, "projects", "*", id+".jsonl"))
	if len(paths) == 0 {
		return ""
	}
	f, err := os.Open(paths[0])
	if err != nil {
		return ""
	}
	defer f.Close()
	if st, err := f.Stat(); err == nil && st.Size() > claudeTitleTail {
		if _, err := f.Seek(st.Size()-claudeTitleTail, io.SeekStart); err == nil {
			if t := scanTitle(f); t != "" {
				return t
			}
		}
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			return ""
		}
	}
	return scanTitle(f)
}

// scanTitle is the last custom title in r, else its last automatic one.
func scanTitle(r io.Reader) string {
	var custom, auto string
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64<<10), 16<<20)
	for sc.Scan() {
		line := sc.Bytes()
		if !bytes.Contains(line, []byte(`-title"`)) {
			continue
		}
		var e struct {
			Type        string `json:"type"`
			CustomTitle string `json:"customTitle"`
			AITitle     string `json:"aiTitle"`
		}
		if json.Unmarshal(line, &e) != nil {
			continue
		}
		switch {
		case e.Type == "custom-title" && strings.TrimSpace(e.CustomTitle) != "":
			custom = strings.TrimSpace(e.CustomTitle)
		case e.Type == "ai-title" && strings.TrimSpace(e.AITitle) != "":
			auto = strings.TrimSpace(e.AITitle)
		}
	}
	if custom != "" {
		return custom
	}
	return auto
}
