package execrun

import (
	"context"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/livetemplate/handcar/internal/library"
	"github.com/livetemplate/handcar/internal/review"
)

// The decisions brief: at the code review, exec puts a card on each line that
// needs the reviewer's judgment, asking Fine as is or Change it. It finds some
// lines in the work's diff by itself, by fixed rules, and takes the rest from
// the agent's decisions file. High cards hold the approval until answered; low
// ones can be left. Change it sends the work back to the build.

// BriefCard is one card a code review carries.
type BriefCard struct {
	ID    string `json:"id"`
	Rule  string `json:"rule"`
	High  bool   `json:"high,omitempty"`
	File  string `json:"file"`
	Line  int    `json:"line,omitempty"` // 0 for the file as a whole
	Side  string `json:"side,omitempty"` // "new" or "old"
	Text  string `json:"text"`
	Agent bool   `json:"agent,omitempty"` // the agent's own words
}

const (
	briefFine   = "Fine as is"
	briefChange = "Change it"
	// briefMax is how many cards a code review carries; past it, the rest go
	// into one card that lists them.
	briefMax = 6
)

var (
	testFileRE   = regexp.MustCompile(`(_test\.go|\.test\.[a-z]+|\.spec\.[a-z]+)$|(^|/)test_[^/]*\.py$`)
	skipRE       = regexp.MustCompile(`t\.Skip\(|\.skip\(|\bxit\(|@pytest\.mark\.skip`)
	assertRE     = regexp.MustCompile(`\bassert|\bexpect\(|\brequire\.|\bt\.(Error|Fatal)|\.should\b`)
	suppressRE   = regexp.MustCompile(`//\s*nolint|eslint-disable|#\s*noqa|@ts-ignore|#\[allow\(`)
	ciFileRE     = regexp.MustCompile(`^(\.github/|\.githooks/)|^lefthook\.ya?ml$`)
	depFileRE    = regexp.MustCompile(`(^|/)(go\.mod|package\.json|Cargo\.toml)$|(^|/)requirements[^/]*\.txt$`)
	depLineRE    = regexp.MustCompile(`^\s*((require\s+)?[a-z0-9.-]+\.[a-z]+/\S+\s+v\d|"[^"]+":\s*"[\^~]?\d|[A-Za-z0-9_.-]+\s*(==|>=|~=)|[a-z0-9_-]+\s*=\s*"\d)`)
	hunkRE       = regexp.MustCompile(`^@@ -(\d+)(?:,\d+)? \+(\d+)(?:,\d+)? @@`)
	decisionAtRE = regexp.MustCompile(`\s(\S+?):(\d+)\.?\s*$`)
)

// briefFindings is what exec's rules find in the diff between the run's base
// and the work's tree in the repository r is on.
func briefFindings(ctx context.Context, r *Run, tree string) ([]BriefCard, error) {
	out, err := git(ctx, r.Worktree, "-c", "core.quotePath=false", "diff", "-U0", "--no-color", "--no-renames", r.from(), tree)
	if err != nil {
		return nil, err
	}
	var cards []BriefCard
	add := func(rule string, high bool, file string, line int, side, text string) {
		cards = append(cards, BriefCard{Rule: rule, High: high, File: file, Line: line, Side: side, Text: text})
	}
	// Every changed path, a mode or binary change included, from git's own
	// list: the line diff below has no header for those.
	names, err := gitRaw(ctx, r.Worktree, nil, "diff", "--name-status", "-z", "--no-renames", r.from(), tree)
	if err != nil {
		return nil, err
	}
	fields := strings.Split(string(names), "\x00")
	for i := 0; i+1 < len(fields); i += 2 {
		status, path := fields[i], fields[i+1]
		if status == "D" {
			add("deleted file", false, path, 0, "", "The work deletes this file.")
		}
		if ciFileRE.MatchString(path) {
			add("CI or hook change", true, path, 0, "", "The work changes a CI or hook file.")
		}
	}
	var file string
	var deleted bool // a deleted file is one card, not one per line
	var oldLn, newLn int
	var removedAsserts []BriefCard // in this hunk, until an added assertion replaces them
	flush := func() {
		cards = append(cards, removedAsserts...)
		removedAsserts = nil
	}
	for _, l := range strings.Split(out, "\n") {
		switch {
		case strings.HasPrefix(l, "diff --git "):
			flush()
			file, deleted = "", false
		case strings.HasPrefix(l, "deleted file mode"):
			deleted = true // the path follows on the "--- a/" line
		case deleted && (strings.HasPrefix(l, "--- a/") || strings.HasPrefix(l, `--- "a/`)):
			file = diffPath(strings.TrimPrefix(l, "--- "), "a/")
		case strings.HasPrefix(l, "+++ b/") || strings.HasPrefix(l, `+++ "b/`):
			file = diffPath(strings.TrimPrefix(l, "+++ "), "b/")
		case hunkRE.MatchString(l):
			flush()
			m := hunkRE.FindStringSubmatch(l)
			oldLn, _ = strconv.Atoi(m[1])
			newLn, _ = strconv.Atoi(m[2])
		case strings.HasPrefix(l, "+") && !strings.HasPrefix(l, "+++"):
			text := l[1:]
			switch {
			case testFileRE.MatchString(file) && skipRE.MatchString(text):
				add("skipped test", true, file, newLn, "new", "This line skips a test.")
			case suppressRE.MatchString(text):
				add("lint suppression", true, file, newLn, "new", "This line turns a lint check off.")
			case depFileRE.MatchString(file) && depLineRE.MatchString(text):
				add("new dependency", false, file, newLn, "new", "This line adds a dependency.")
			}
			if testFileRE.MatchString(file) && assertRE.MatchString(text) {
				removedAsserts = nil // an assertion took the removed one's place
			}
			newLn++
		case strings.HasPrefix(l, "-") && !strings.HasPrefix(l, "---"):
			if !deleted && testFileRE.MatchString(file) && assertRE.MatchString(l[1:]) {
				removedAsserts = append(removedAsserts, BriefCard{Rule: "removed assertion", High: true, File: file, Line: oldLn, Side: "old", Text: "The work removes this assertion, and puts none in its place."})
			}
			oldLn++
		}
	}
	flush()
	return cards, nil
}

// briefDecisions is each line of the agent's decisions file, at the file and
// line it names in the repository r is on. A line naming none, or another
// repository's file, has no place: File is "".
func briefDecisions(r *Run, decisions string) []BriefCard {
	var cards []BriefCard
	for _, l := range strings.Split(decisions, "\n") {
		text := strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(l), "-*"))
		if text == "" || strings.HasPrefix(text, "#") {
			continue
		}
		c := BriefCard{Rule: "the agent's decision", Text: text, Agent: true}
		if m := decisionAtRE.FindStringSubmatch(" " + text); m != nil {
			file := m[1]
			if r.Name != "" {
				file = strings.TrimPrefix(file, r.Name+"/")
			}
			n, _ := strconv.Atoi(m[2])
			if _, err := os.Stat(filepath.Join(r.Worktree, filepath.FromSlash(file))); err == nil && n > 0 && !strings.Contains(path.Clean(file), "..") {
				c.File, c.Line, c.Side = file, n, "new"
			}
		}
		cards = append(cards, c)
	}
	return cards
}

// briefCards is the code review's cards: high ones first, then low, at most
// briefMax; the rest go into one card that lists them. Each has an id named
// for what it says, so a card asked again keeps its answer, unless that answer
// sent the work back.
func (r *Run) briefCards(found, decisions []BriefCard) []BriefCard {
	all := append(slices.Clone(found), decisions...)
	slices.SortStableFunc(all, func(a, b BriefCard) int {
		switch {
		case a.High == b.High:
			return 0
		case a.High:
			return -1
		}
		return 1
	})
	var placed, rest []BriefCard
	for _, c := range all {
		if c.File != "" && len(placed) < briefMax-1 {
			placed = append(placed, c)
		} else {
			rest = append(rest, c)
		}
	}
	if len(rest) == 1 && rest[0].File != "" && len(placed) < briefMax {
		placed, rest = append(placed, rest[0]), nil
	}
	if rest != nil {
		var lines []string
		high := false
		for _, c := range rest {
			where := ""
			if c.File != "" {
				where = " (" + c.File + ":" + strconv.Itoa(c.Line) + ")"
			}
			// One line each: the card shows them as a list.
			line := "• " + c.Rule + where + ": " + c.Text
			if c.Agent {
				line = "• " + c.Text + where
			}
			lines = append(lines, line)
			high = high || c.High
		}
		file := ""
		if len(placed) > 0 {
			file = placed[0].File
		}
		placed = append(placed, BriefCard{Rule: "more", High: high, File: file, Text: strings.Join(lines, "\n")})
	}
	for i := range placed {
		placed[i].ID = r.cardID(placed[i])
	}
	return placed
}

// id names the card for what it says, so a card asked again keeps its answer.
func (c BriefCard) id() string {
	return besideQuestion + "brief-" + hashBytes([]byte(c.Rule + "\x00" + c.File + "\x00" + strconv.Itoa(c.Line) + "\x00" + c.Text))[:10] + "-c"
}

// cardID is c's id on the review. An answer that sent the work back is used up,
// so the next review asks the card under a new id, of the same family: that
// closes the earlier card.
func (r *Run) cardID(c BriefCard) string {
	id := c.id()
	if n := r.BriefBack[id]; n > 0 {
		id += strconv.Itoa(n + 1)
	}
	return id
}

// question is the card as a question on the review.
func (c BriefCard) question() review.QuestionSet {
	prompt := c.Rule + ": " + c.Text
	if c.Agent {
		prompt = "The agent decided: " + c.Text
	}
	ask := " Fine as is?"
	switch c.Rule {
	case "more":
		prompt, ask = "More for you to judge:\n"+c.Text, "\n\nFine as is?"
	case sendRule:
		prompt, ask = sendRule+":\n"+c.Text, "\n\nFine as is?"
	}
	q := review.QuestionSet{ID: c.ID, File: c.File, NoWork: true, Kind: review.QuestionKindFile,
		Steps: []review.QuestionStep{{ID: "judge", Header: map[bool]string{true: "Check this", false: "Worth a look"}[c.High],
			Prompt: prompt + ask,
			Options: []review.QuestionOption{{Label: briefFine},
				{Label: briefChange, Detail: "The work goes back to the agent. Say what to change under Something else."}}}}}
	if c.Line > 0 {
		q.Kind, q.FromLine, q.ToLine, q.Side = review.QuestionKindLine, c.Line, c.Line, c.Side
	}
	return q
}

// briefQuestions finds the code review's cards for the repository r is on,
// keeps them in the run, and returns them as questions for the review.
func (d Deps) briefQuestions(ctx context.Context, r *Run) ([]review.QuestionSet, error) {
	if !r.M4 {
		return nil, nil
	}
	tree, err := workTree(ctx, d.path(r, "brief.index"), r)
	if err != nil {
		return nil, err
	}
	found, err := briefFindings(ctx, r, tree)
	if err != nil {
		return nil, err
	}
	decisions, _ := os.ReadFile(d.path(r, decisionsFile))
	r.Brief = r.briefCards(found, briefDecisions(r, string(decisions)))
	r.BriefFrom = tree + ":" + hashBytes(decisions)
	var out []review.QuestionSet
	for _, c := range r.Brief {
		if c.File == "" {
			continue // nothing to put it on: a run with no changed file
		}
		out = append(out, c.question())
	}
	return out, nil
}

// briefAfterApproval is what the cards say once the reviewer approved the code:
// notes to send the work back with when any card says Change it, or why the
// approval cannot count yet when a high card has no answer.
func (d Deps) briefAfterApproval(r *Run) (back []string, hold string) {
	open := 0
	for _, c := range r.Brief {
		if c.File == "" {
			continue
		}
		picked, typed, err := d.Reviews.StepAnswer(r.ReviewStore, c.ID, "judge")
		switch {
		case err != nil:
		case slices.Contains(picked, briefChange) || strings.TrimSpace(typed) != "":
			where := c.File
			if c.Line > 0 {
				where += ":" + strconv.Itoa(c.Line)
			}
			note := "The reviewer asked for a change at " + where + " (" + c.Rule + ": " + c.Text + ")."
			if t := strings.TrimSpace(typed); t != "" {
				note += " They said: " + t
			}
			back = append(back, note)
			if r.BriefBack == nil {
				r.BriefBack = map[string]int{}
			}
			r.BriefBack[c.id()]++
		case len(picked) == 0 && c.High:
			open++
		}
	}
	if back != nil || open == 0 {
		return back, ""
	}
	return nil, fmt.Sprintf("%d marked card%s still to answer before the code can be approved.", open, library.Plural(open))
}

// diffPath is a path from a diff header (a/x or b/x), unquoted: git quotes a
// path that holds a quote, a backslash or a control character, and a rule
// matched against the quoted form would miss it.
func diffPath(s, prefix string) string {
	if strings.HasPrefix(s, `"`) {
		if u, err := strconv.Unquote(s); err == nil {
			s = u
		}
	}
	return strings.TrimPrefix(s, prefix)
}

// briefChanged reports whether the work, as approved, needs a card the review
// did not carry: the agent can change the work while the review is open.
func (d Deps) briefChanged(ctx context.Context, r *Run, tree string) (bool, error) {
	decisions, _ := os.ReadFile(d.path(r, decisionsFile))
	if !r.M4 || r.BriefFrom == tree+":"+hashBytes(decisions) {
		return false, nil // the cards were made from this very work
	}
	found, err := briefFindings(ctx, r, tree)
	if err != nil {
		return false, err
	}
	carried := map[string]bool{}
	for _, c := range r.Brief {
		carried[c.ID] = true
	}
	for _, c := range r.briefCards(found, briefDecisions(r, string(decisions))) {
		if c.File != "" && !carried[c.ID] {
			return true, nil
		}
	}
	return false, nil
}
