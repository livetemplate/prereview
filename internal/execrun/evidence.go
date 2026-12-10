package execrun

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/livetemplate/prereview/internal/library"
)

// The run's evidence folder holds what was run and what it showed: the full
// output of the goal's last round of checks, each run of the dev or test
// stack, and what the agent saved there (screenshots, notes). The last review
// shows it, before anything is pushed.

const (
	// recordsDir is exec's own record of what it ran: the checks' and the
	// stack's output, and the stack's runs. The agent is pointed at
	// evidenceDir for what it saves, never here.
	recordsDir = "records"
	// evidenceTail is how many lines of a log the last review shows; the
	// whole log stays in the folder.
	evidenceTail = 30
)

// CheckRecord is one command of the last round of checks.
type CheckRecord struct {
	Command string  `json:"command"`
	OK      bool    `json:"ok"`
	Seconds float64 `json:"seconds"`
	Log     string  `json:"log"`
}

// checkLog is where command i of a round writes its full output.
func checkLog(runDir string, i int) string {
	return filepath.Join(runDir, recordsDir, fmt.Sprintf("check-%d.log", i+1))
}

var (
	safeName  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)
	imageExt  = []string{".png", ".jpg", ".jpeg", ".gif", ".webp"}
	textExt   = []string{".txt", ".md", ".log"}
	ownLogsRE = regexp.MustCompile(`^(check-\d+|stack-\d{8}T\d{6}Z)\.log$`)
)

// evidence is the last review's part about what was run and seen. Text from
// a command or the agent is shown as inert code.
func (d Deps) evidence(r *Run) string {
	runDir := d.Store.Dir(r.ID)
	records, dir := filepath.Join(runDir, recordsDir), filepath.Join(runDir, evidenceDir)
	var b strings.Builder
	b.WriteString("## Evidence\n\n### The goal's commands\n\n")
	switch checks := r.CheckRound; {
	case r.SkipChecks:
		b.WriteString("None was run: you chose to run nothing.\n\n")
	case len(checks) == 0:
		b.WriteString("The goal names no command.\n\n")
	default:
		for _, c := range checks {
			mark := "passed"
			if !c.OK {
				mark = "failed"
			}
			fmt.Fprintf(&b, "`%s` %s in %s. The end of its output:\n\n%s\n", inertCode(c.Command), mark, time.Duration(c.Seconds*float64(time.Second)).Round(time.Second), fenced("", ownLog(records, c.Log)))
		}
	}
	if r.Stack != "" {
		b.WriteString("### The dev or test stack\n\n")
		// Each run writes a line when it starts and another when it stops.
		var last *StackRecord
		if runs := readJSONLines[StackRecord](filepath.Join(records, stackRecords)); len(runs) > 0 {
			last = &runs[len(runs)-1]
		}
		if last == nil {
			fmt.Fprintf(&b, "`%s` was not run.\n\n", inertCode(r.Stack))
		} else {
			fmt.Fprintf(&b, "`%s` ran from %s to %s. The end of what it printed:\n\n%s\n", inertCode(last.Command), when(last.Started), orStill(last.Stopped), fenced("", ownLog(records, last.Log)))
		}
	}
	var saved []string
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() {
			continue
		}
		ext := strings.ToLower(filepath.Ext(name))
		switch {
		case !safeName.MatchString(name):
			saved = append(saved, "A file with a name prereview does not show was left out.")
		case slices.Contains(imageExt, ext):
			saved = append(saved, fmt.Sprintf("`%s`\n\n![%s](%s/%s)", name, name, evidenceDir, name))
		case slices.Contains(textExt, ext):
			saved = append(saved, fmt.Sprintf("`%s`\n\n%s", name, fenced("", tail(filepath.Join(dir, name)))))
		default:
			saved = append(saved, fmt.Sprintf("`%s` (not shown here)", name))
		}
	}
	if saved != nil {
		b.WriteString("### Saved by the agent\n\n" + strings.Join(saved, "\n\n") + "\n\n")
	}
	return strings.TrimSpace(b.String()) + "\n"
}

// tail is the last lines of a log, made inert for the page.
func tail(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return "(no output was kept)"
	}
	defer f.Close()
	// A test suite's output can be megabytes: read only its end.
	const window = 64 << 10
	if fi, err := f.Stat(); err == nil && fi.Size() > window {
		_, _ = f.Seek(fi.Size()-window, io.SeekStart)
	}
	data, err := io.ReadAll(f)
	if err != nil {
		return "(no output was kept)"
	}
	lines := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
	if len(lines) > evidenceTail {
		lines = lines[len(lines)-evidenceTail:]
	}
	return inertText(strings.Join(lines, "\n"))
}

// inertText keeps text from a command or the agent from being read as one of
// the page's own markers: a comment that ends a part, or a repository heading.
// It is for text inside a fence below the banner, where Markdown is already
// inert; inertSpan (learn.go) is for the banner itself, a single line where
// any HTML must go.
func inertText(s string) string {
	return strings.NewReplacer("<!--", "<! --", "# Repository: ", "#  Repository: ").Replace(s)
}

func inertCode(s string) string {
	return strings.ReplaceAll(inertText(strings.Join(strings.Fields(s), " ")), "`", "'")
}

func orStill(stopped string) string {
	if stopped == "" {
		return "now (still running)"
	}
	return when(stopped)
}

// when is a recorded time as the page shows it, or a fixed word for one that
// does not parse: a record's text never reaches the page as it is.
func when(at string) string {
	t, err := time.Parse(time.RFC3339Nano, at)
	if err != nil {
		return "an unknown time"
	}
	return t.UTC().Format("15:04:05 UTC")
}

// ownLog is the end of one of exec's own logs. A name that is not one exec
// writes is refused, so a record cannot point the page at another file.
func ownLog(records, name string) string {
	if !ownLogsRE.MatchString(name) {
		return "(no output was kept)"
	}
	return tail(filepath.Join(records, name))
}

// readJSONLines reads a JSONL file, skipping lines that do not parse.
func readJSONLines[T any](path string) []T {
	var out []T
	library.EachLine(path, func(b []byte) {
		var v T
		if json.Unmarshal(b, &v) == nil {
			out = append(out, v)
		}
	})
	return out
}

// shownSummary is the generated part of a last review page: the evidence,
// on the one part of the page that carries it, then the commits and their
// change. The page is built from it, and the approval compared with it.
func (d Deps) shownSummary(ctx context.Context, r *Run, withEvidence bool) (string, error) {
	summary, err := pushSummary(ctx, r)
	if err != nil {
		return "", err
	}
	summary = sendShown(r) + summary // what will run, exactly, is on the page approved
	if !withEvidence {
		return summary, nil
	}
	return d.evidence(r) + "\n" + summary, nil
}
