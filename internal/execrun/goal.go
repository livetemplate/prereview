package execrun

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

// A goal says what must be true when the work is finished, and when to give
// up. It is Markdown with three headed lists. The reviewer approves its exact
// text, and that text is what the agent is given: nothing here rewrites it.
//
//	## Done when
//	- `go test ./auth/...` exits 0, and the output is shown.
//	## Must stay true
//	- No test in `auth/` is deleted, skipped or loosened.
//	## Stop and ask when
//	- 20 turns have passed.
type Goal struct {
	Text string // as written
	// DoneLine is the line of the "Done when" heading, counted from 1; 0 when
	// the goal has none.
	DoneLine int
	Done     []string
	Must     []string
	// Constraints is optional: limits the task or the reviewer set.
	Constraints []string
	Stop        []string
}

// MaxGoalChars is the longest condition Claude Code's /goal accepts.
const MaxGoalChars = 4000

const (
	headDone = "Done when"
	headMust = "Must stay true"
	headCons = "Constraints"
	headStop = "Stop and ask when"
)

// DefaultStop is the "Stop and ask when" part a goal gets when its draft has
// none, so every goal has a way out.
func DefaultStop(turns int) []string {
	return []string{
		`A "done when" line cannot be met without breaking a "must stay true" line.`,
		"The same check has failed three times with no new approach left.",
		"The work needs something you do not have: a credential, a decision, access to another repository.",
		fmt.Sprintf("%d turns have passed.", turns),
	}
}

var (
	headingRE = regexp.MustCompile(`^#{1,6}\s+(.+?)\s*#*\s*$`)
	bulletRE  = regexp.MustCompile(`^\s*[-*+]\s+(.*)$`)
	// A line that opens with a command in backticks is a check.
	checkRE = regexp.MustCompile("^`([^`]+)`")
)

// ParseGoal reads the three lists out of text. A line that continues a bullet
// (indented under it) joins that bullet. Text outside the three parts is kept
// in Text and otherwise ignored.
func ParseGoal(text string) Goal {
	g := Goal{Text: text}
	var into *[]string
	for i, line := range strings.Split(text, "\n") {
		if m := headingRE.FindStringSubmatch(line); m != nil {
			switch strings.ToLower(strings.TrimSuffix(m[1], ":")) {
			case strings.ToLower(headDone):
				into, g.DoneLine = &g.Done, i+1
			case strings.ToLower(headMust):
				into = &g.Must
			case strings.ToLower(headCons):
				into = &g.Constraints
			case strings.ToLower(headStop):
				into = &g.Stop
			default:
				into = nil
			}
			continue
		}
		if into == nil {
			continue
		}
		if m := bulletRE.FindStringSubmatch(line); m != nil {
			*into = append(*into, strings.TrimSpace(m[1]))
		} else if cont := strings.TrimSpace(line); cont != "" && len(*into) > 0 && line != strings.TrimLeft(line, " \t") {
			(*into)[len(*into)-1] += " " + cont
		}
	}
	return g
}

// Checks are the commands exec runs itself: each "done when" line that opens
// with a command in backticks. The other lines are judged by the agent's goal
// evaluator and then by the reviewer.
func (g Goal) Checks() []string {
	var cmds []string
	for _, line := range g.Done {
		if m := checkRE.FindStringSubmatch(line); m != nil {
			cmds = append(cmds, strings.TrimSpace(m[1]))
		}
	}
	return cmds
}

// WithStop returns the goal with a "Stop and ask when" part added if it has
// none. The text gains the part at its end; nothing else changes.
func (g Goal) WithStop(turns int) Goal {
	if len(g.Stop) > 0 {
		return g
	}
	var b strings.Builder
	b.WriteString(strings.TrimRight(g.Text, "\n"))
	b.WriteString("\n\n## " + headStop + "\n")
	for _, line := range DefaultStop(turns) {
		b.WriteString("- " + line + "\n")
	}
	return ParseGoal(b.String())
}

// Validate reports every reason the goal cannot be approved as it stands, in
// words for the reviewer. A nil result means it can be.
func (g Goal) Validate() []string {
	var problems []string
	if len(g.Done) == 0 {
		problems = append(problems, `There is no "Done when" part, or it has no lines.`)
	}
	if len(g.Must) == 0 {
		problems = append(problems, `There is no "Must stay true" part, or it has no lines.`)
	}
	if len(g.Stop) == 0 {
		problems = append(problems, `There is no "Stop and ask when" part, or it has no lines.`)
	}
	if n := utf8.RuneCountInString(g.Text); n > MaxGoalChars {
		problems = append(problems, fmt.Sprintf("The goal is %d characters; the agent accepts at most %d.", n, MaxGoalChars))
	}
	for _, line := range strings.Split(g.Text, "\n") {
		if looksLikeStep(line) {
			problems = append(problems, fmt.Sprintf("%q reads as a step. A goal says what must be true, not how to get there; steps belong in the plan.", strings.TrimSpace(line)))
		}
	}
	return problems
}

var numberedRE = regexp.MustCompile(`^\s*(\d+[.)]|step\s+\d+\b)`)

// looksLikeStep reports whether a line of a goal is a step of a plan: an
// instruction in a sequence, where a goal line states a condition.
//
// It catches only numbered lines ("1. Add the retry", "Step 2: …"). A wider
// net ("First, …", "Then …", a line opening with an imperative verb) would
// also catch honest conditions, and a false alarm here blocks an approval.
func looksLikeStep(line string) bool {
	return numberedRE.MatchString(strings.ToLower(line))
}

// Hash identifies the goal's exact text. A run records it at approval; a
// different hash later means the goal changed after the reviewer approved it.
func (g Goal) Hash() string { return hashBytes([]byte(g.Text)) }

// hashBytes is the content hash this package compares everywhere: the SHA-256
// in hex, the form a review records for an approved file.
func hashBytes(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}
