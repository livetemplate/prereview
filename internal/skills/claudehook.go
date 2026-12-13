package skills

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/livetemplate/handcar/internal/library"
)

// The Claude Code hook: one PostToolUse entry in ~/.claude/settings.json that
// runs `prereview check --hook` after every Write or Edit, so the checks reach the
// agent whether or not it loaded a learned skill. settings.json is yours: only
// that entry is ever added, changed or removed, every other key keeps its value
// and its place, and the previous bytes are kept beside it.

// HookMarker identifies handcar's entry among your hooks; oldHookMarker the
// entry prereview, the tool's old name, wrote, which an update replaces.
const (
	HookMarker    = "handcar check --hook"
	oldHookMarker = "prereview check --hook"
)

// HookCommand is the entry's command. A missing handcar (uninstalled, not on
// PATH) exits 0, so it never fails your edits; `|| true` would also swallow
// exit 2, which is how the findings reach the agent.
const HookCommand = "command -v handcar >/dev/null 2>&1 || exit 0; " + HookMarker

// hookTimeout is the entry's timeout, in seconds.
const hookTimeout = 30

// AskHookMarker identifies handcar's entry for an agent's questions.
const (
	AskHookMarker    = "handcar check --ask-hook"
	oldAskHookMarker = "prereview check --ask-hook"
)

// AskHookCommand is that entry's command. A missing handcar exits 0, and an
// older one rejects the flag with exit 1: either way the question opens in the
// terminal as before, since only exit 2 blocks it.
const AskHookCommand = "command -v handcar >/dev/null 2>&1 || exit 0; " + AskHookMarker

// hookSpec is one entry prereview keeps in Claude Code's settings.
type hookSpec struct {
	Event, Matcher, Marker, Command, Region, Label string
	// OldMarker and OldRegion name the entry prereview wrote: it is replaced,
	// never kept beside the new one.
	OldMarker, OldRegion string
	// Always: the hook is on whenever Claude Code is set up, not by the skills switch.
	Always bool
}

var (
	// checkHook runs the checks after each edit, while you have learned skills.
	checkHook = hookSpec{Event: "PostToolUse", Matcher: "Write|Edit|MultiEdit", Marker: HookMarker, Command: HookCommand,
		Region: "handcar-hook", Label: "Claude Code checks after each edit",
		OldMarker: oldHookMarker, OldRegion: "prereview-hook"}
	// askHook puts an agent's question on the review page (ask_hook.go).
	askHook = hookSpec{Event: "PreToolUse", Matcher: "AskUserQuestion", Marker: AskHookMarker, Command: AskHookCommand,
		Region: "handcar-ask-hook", Label: "Claude Code questions on the review page", Always: true,
		OldMarker: oldAskHookMarker, OldRegion: "prereview-ask-hook"}
)

// entryJSON is the entry prereview writes, compact.
func (h hookSpec) entryJSON() string {
	return string(marshalNoEscape(hookEntry{Matcher: h.Matcher, Hooks: []hookCmd{{Type: "command", Command: h.Command, Timeout: hookTimeout}}}))
}

// claudeSettings is Claude Code's settings file, relative to the agent home.
const claudeSettings = ".claude/settings.json"

// errSettingsShape: settings.json isn't the shape prereview expects; nothing is written.
var errSettingsShape = errors.New("not the JSON shape prereview expects, so it was left alone")

type hookEntry struct {
	Matcher string    `json:"matcher"`
	Hooks   []hookCmd `json:"hooks"`
}

type hookCmd struct {
	Type    string `json:"type"`
	Command string `json:"command"`
	Timeout int    `json:"timeout,omitempty"`
}

// member is one key of a JSON object, its value kept as written.
type member struct {
	Key string
	Val json.RawMessage
}

// decodeObject reads a JSON object's members in order (nil for null).
func decodeObject(raw []byte) ([]member, error) {
	if t := bytes.TrimSpace(raw); len(t) == 0 || string(t) == "null" {
		return nil, nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return nil, errSettingsShape
	}
	var ms []member
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return nil, err
		}
		key, ok := tok.(string)
		if !ok {
			return nil, errSettingsShape
		}
		var v json.RawMessage
		if err := dec.Decode(&v); err != nil {
			return nil, err
		}
		ms = append(ms, member{key, v})
	}
	if _, err := dec.Token(); err != nil {
		return nil, err
	}
	if _, err := dec.Token(); err == nil {
		return nil, errSettingsShape // something after the object
	}
	return ms, nil
}

// encodeObject writes members back in order, compact.
func encodeObject(ms []member) []byte {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, m := range ms {
		if i > 0 {
			b.WriteByte(',')
		}
		b.Write(marshalNoEscape(m.Key))
		b.WriteByte(':')
		b.Write(m.Val)
	}
	b.WriteByte('}')
	return b.Bytes()
}

// marshalNoEscape is json.Marshal without HTML escaping (the command's `>`
// stays readable), and without the trailing newline.
func marshalNoEscape(v any) []byte {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v) // only our own strings and structs
	return bytes.TrimRight(b.Bytes(), "\n")
}

func find(ms []member, key string) int {
	for i, m := range ms {
		if m.Key == key {
			return i
		}
	}
	return -1
}

func compact(raw []byte) string {
	var b bytes.Buffer
	if json.Compact(&b, raw) != nil {
		return string(raw)
	}
	return b.String()
}

// isOurs reports whether an entry is prereview's: its command carries marker.
func isOurs(raw json.RawMessage, marker string) bool {
	var e hookEntry
	if json.Unmarshal(raw, &e) != nil {
		return false
	}
	for _, h := range e.Hooks {
		if strings.Contains(h.Command, marker) {
			return true
		}
	}
	return false
}

// writeHook adds prereview's entry to the settings file at path (on) or removes
// it (!on), and reports whether the file changed. An entry edited since
// prereview wrote it is left (ErrEdited).
func (o *Owner) writeHook(path string, spec hookSpec, on bool) (bool, error) {
	reg := o.Region(path, spec.Region)
	entry := spec.entryJSON()
	want := ""
	if on {
		want = entry
	}
	cur, err := os.ReadFile(path)
	existed := err == nil
	switch {
	case errors.Is(err, os.ErrNotExist):
		cur = []byte("{}")
	case err != nil:
		return false, err
	}
	top, err := decodeObject(cur)
	if err != nil {
		return false, errSettingsShape
	}
	hi := find(top, "hooks")
	var hooks []member
	if hi >= 0 {
		if hooks, err = decodeObject(top[hi].Val); err != nil {
			return false, errSettingsShape
		}
	}
	pi := find(hooks, spec.Event)
	var post []json.RawMessage
	if pi >= 0 {
		if err := json.Unmarshal(hooks[pi].Val, &post); err != nil {
			return false, errSettingsShape
		}
	}
	ours := slices.IndexFunc(post, func(raw json.RawMessage) bool { return isOurs(raw, spec.Marker) })
	oldReg := o.Region(path, spec.OldRegion)
	found := reg // the region whose record says whether the entry was edited
	if ours < 0 { // the entry prereview wrote, if any, is the one to replace
		ours = slices.IndexFunc(post, func(raw json.RawMessage) bool { return isOurs(raw, spec.OldMarker) })
		found = oldReg
	}
	if ours >= 0 {
		have := compact(post[ours])
		if have != entry && found.Edited([]byte(have)) {
			return false, ErrEdited
		}
		if have == want {
			reg.Set(want)
			return false, nil
		}
	}
	switch {
	case on && ours >= 0:
		post[ours] = json.RawMessage(want)
	case on:
		post = append(post, json.RawMessage(want))
	case ours < 0:
		reg.Set("")
		return false, nil
	default:
		post = slices.Delete(post, ours, ours+1)
	}

	// Put the members back where they were; drop what removing ours emptied.
	set := func(ms []member, i int, k string, v []byte) []member {
		switch {
		case len(v) <= 2 && i >= 0: // [] or {}
			return slices.Delete(ms, i, i+1)
		case len(v) <= 2:
			return ms
		case i >= 0:
			ms[i].Val = v
			return ms
		}
		return append(ms, member{k, v})
	}
	hooks = set(hooks, pi, spec.Event, marshalNoEscape(post))
	top = set(top, hi, "hooks", encodeObject(hooks))

	var out bytes.Buffer
	if err := json.Indent(&out, encodeObject(top), "", "  "); err != nil {
		return false, fmt.Errorf("rebuilding %s: %w", path, err)
	}
	out.WriteByte('\n')
	if existed { // settings can hold tokens: the copy is yours alone
		if err := library.WriteFileAtomic(path+".handcar-bak", cur, 0o600); err != nil {
			return false, err
		}
	}
	if err := library.WriteFileAtomic(path, out.Bytes(), 0o644); err != nil {
		return false, err
	}
	reg.Set(want)
	oldReg.Set("")
	return true, nil
}

// syncHook adds (on) or removes the hook in Claude Code's settings, when Claude
// Code is set up here (~/.claude exists).
func syncHook(o *Owner, home string, spec hookSpec, on bool) (*PointerReport, []string, error) {
	path := filepath.Join(home, filepath.FromSlash(claudeSettings))
	r := &PointerReport{Label: spec.Label, Path: path, Always: spec.Always}
	if !isDir(filepath.Dir(path)) {
		if !on {
			return nil, nil, nil
		}
		r.State = NotSetUp
		return r, nil, nil
	}
	ch, err := o.writeHook(path, spec, on)
	switch {
	case errors.Is(err, ErrEdited):
		r.State = EditedThere
	case errors.Is(err, errSettingsShape):
		r.State = "settings.json " + errSettingsShape.Error()
	case err != nil:
		return nil, nil, err
	case on:
		r.State = Added
	default:
		r.State = Off
	}
	var changed []string
	if ch {
		changed = []string{path}
	}
	return r, changed, nil
}
