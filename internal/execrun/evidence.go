package execrun

import (
	"encoding/json"
	"fmt"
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
	checkRecords = "checks.jsonl"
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

// saveCheckRound records a round of checks, replacing the one before: the
// last review shows the round the work passed.
func saveCheckRound(runDir string, recs []CheckRecord) error {
	path := filepath.Join(runDir, evidenceDir, checkRecords)
	var b strings.Builder
	for _, rec := range recs {
		line, err := json.Marshal(rec)
		if err != nil {
			return err
		}
		b.Write(line)
		b.WriteByte('\n')
	}
	return library.WriteFileAtomic(path, []byte(b.String()), 0o600)
}

// checkLog is where command i of a round writes its full output.
func checkLog(runDir string, i int) string {
	return filepath.Join(runDir, evidenceDir, fmt.Sprintf("check-%d.log", i+1))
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
	dir := filepath.Join(d.Store.Dir(r.ID), evidenceDir)
	var b strings.Builder
	b.WriteString("## Evidence\n\n### The goal's commands\n\n")
	switch checks := readJSONLines[CheckRecord](filepath.Join(dir, checkRecords)); {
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
			fmt.Fprintf(&b, "`%s` %s in %s. The end of its output:\n\n%s\n", inertCode(c.Command), mark, time.Duration(c.Seconds*float64(time.Second)).Round(time.Second), fenced("", tail(filepath.Join(dir, c.Log))))
		}
	}
	if r.Stack != "" {
		b.WriteString("### The dev or test stack\n\n")
		// Each run writes a line when it starts and another when it stops.
		var last *StackRecord
		if runs := readJSONLines[StackRecord](filepath.Join(dir, stackRecords)); len(runs) > 0 {
			last = &runs[len(runs)-1]
		}
		if last == nil {
			fmt.Fprintf(&b, "`%s` was not run.\n\n", inertCode(r.Stack))
		} else {
			fmt.Fprintf(&b, "`%s` ran from %s to %s. The end of what it printed:\n\n%s\n", inertCode(last.Command), last.Started, orStill(last.Stopped), fenced("", tail(filepath.Join(dir, last.Log))))
		}
	}
	var saved []string
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || ownLogsRE.MatchString(name) || name == checkRecords || name == stackRecords {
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
	data, err := os.ReadFile(path)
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
	return stopped
}

// readJSONLines reads a JSONL file, skipping lines that do not parse.
func readJSONLines[T any](path string) []T {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var out []T
	for _, line := range strings.Split(string(data), "\n") {
		var v T
		if strings.TrimSpace(line) != "" && json.Unmarshal([]byte(line), &v) == nil {
			out = append(out, v)
		}
	}
	return out
}

// withEvidence puts the evidence above a last review's generated summary, on
// the part of the page that carries it: one part per page.
func (d Deps) withEvidence(r *Run, summary string, on bool) string {
	if !on {
		return summary
	}
	return d.evidence(r) + "\n" + summary
}
