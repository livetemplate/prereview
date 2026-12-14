package review

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/livetemplate/handcar/gitdiff"
	"github.com/livetemplate/handcar/internal/library"
)

// AgentItem is one thing the agent has out on the review, as `handcar items`
// lists it: enough to decide whether it still fits, and to withdraw it.
type AgentItem struct {
	ID       string `json:"id"`
	Kind     string `json:"kind"`
	File     string `json:"file,omitempty"`
	FromLine int    `json:"from_line,omitempty"`
	ToLine   int    `json:"to_line,omitempty"`
	// State is open, accepted, rejected, applied, answered or withdrawn.
	State string `json:"state"`
	// Outdated: the text it points at is gone from the file on disk.
	Outdated bool   `json:"outdated,omitempty"`
	Reason   string `json:"withdrawn_reason,omitempty"`
	// Text is what it says, in one line: the proposed text, the prompt, the
	// step's title.
	Text string `json:"text"`
}

// Agent item states.
const (
	ItemOpen      = "open"
	ItemAccepted  = "accepted"
	ItemRejected  = "rejected"
	ItemApplied   = "applied"
	ItemAnswered  = "answered"
	ItemWithdrawn = "withdrawn"
)

// AgentItems lists the agent's items in the store whose CSV is at csvPath:
// suggestions, quizzes and their questions, question sets the agent asked, and
// the newest walkthrough and its steps. repo is the directory the reviewed
// files are under; each item's text is looked for in its file there.
func AgentItems(csvPath, repo string) []AgentItem {
	return agentItems(csvPath, repo, nil)
}

// agentItems is AgentItems, looking for text only in the files only names
// (every file when only is nil); an item elsewhere is never outdated.
func agentItems(csvPath, repo string, only []string) []AgentItem {
	lines := diskLines(repo, only)
	anchors := library.ReadJSON[map[string]*agentAnchor](filepath.Join(filepath.Dir(csvPath), agentAnchorsFile))
	// lost reports that the agent anchor key's text is gone from its file.
	lost := func(key string) bool {
		a := anchors[key]
		if a == nil || a.Side == "old" {
			return false
		}
		l, ok := lines(a.File)
		if !ok {
			return true // the file is gone
		}
		if l == nil {
			return false // not looked at, or unreadable
		}
		cur := *a
		relocateLineRange(l, &cur.Cur[0], &cur.Cur[1], &cur.Status, a.Anchor)
		return cur.lost()
	}

	var out []AgentItem
	add := func(it AgentItem, withdrawn string) {
		if it.State == "" {
			it.State = ItemOpen
		}
		if withdrawn != "" {
			it.State, it.Reason = ItemWithdrawn, withdrawn
		}
		it.Text = oneLine(it.Text)
		out = append(out, it)
	}

	// The page's own rules: fingerprint-matched, a finished revert undecided.
	sugs := LoadSuggestions(csvPath)
	applied := loadAppliedSet(csvPath)
	decisions := HandcarState{Suggestions: sugs, Applied: applied, Decisions: loadDecisions(SuggestionDecisionPath(csvPath))}.DecisionsBySuggestion()
	for _, sg := range sugs {
		it := AgentItem{ID: sg.ID, Kind: TargetSuggestion, File: sg.File, FromLine: sg.FromLine, ToLine: sg.ToLine, Text: sg.ProposedText}
		if d, ok := decisions[sg.ID]; ok {
			it.State = map[string]string{verdictAccept: ItemAccepted, verdictReject: ItemRejected}[d.Verdict]
		}
		if applied[sg.ID] {
			it.State = ItemApplied
		}
		it.Outdated = suggestionOutdated(sg, lines)
		add(it, sg.Withdrawn)
	}

	answers := LoadQuizAnswers(csvPath)
	for _, q := range LoadQuizzes(csvPath) {
		add(AgentItem{ID: q.ID, Kind: TargetQuiz, File: q.File, Text: fmt.Sprintf("%d question(s)", len(q.Questions))}, q.Withdrawn)
		for _, qu := range q.Questions {
			it := AgentItem{ID: QuizThreadID(q.ID, qu.ID), Kind: TargetQuizQuestion, File: q.fileOf(qu), FromLine: qu.FromLine, ToLine: qu.EndLine(), Text: qu.Prompt}
			if _, ok := answers[answerKey(q.ID, qu.ID)]; ok {
				it.State = ItemAnswered
			}
			it.Outdated = qu.LineAnchored() && lost(quizAnchorKey(q.ID, qu.ID))
			add(it, qu.Withdrawn)
		}
	}

	qanswers := loadQuestionAnswers(QuestionAnswersPath(csvPath))
	for _, s := range LoadQuestionSets(csvPath) {
		if s.FromLearner() {
			continue // the learner's, not the agent's
		}
		it := AgentItem{ID: s.ID, Kind: TargetQuestionSet, File: s.File, FromLine: s.FromLine, ToLine: s.ToLine, Text: s.Steps[0].Prompt}
		if questionSetSent(s, qanswers) {
			it.State = ItemAnswered
		}
		it.Outdated = s.Kind != AnchorKindFile && s.FromLine > 0 && lost(questionAnchorKey(s.ID))
		add(it, s.Withdrawn)
	}

	if es := LoadExplanations(csvPath); len(es) > 0 {
		e := es[len(es)-1] // the one the page shows
		add(AgentItem{ID: e.ID, Kind: TargetExplanation, Text: e.Summary}, e.Withdrawn)
		for j, st := range e.Steps {
			it := AgentItem{ID: ExplainStepID(e.ID, st.ID), Kind: TargetExplainStep, Text: st.Title}
			for k, a := range st.Anchors {
				if it.File == "" {
					it.File, it.FromLine, it.ToLine = a.File, a.FromLine, a.ToLine
				}
				if a.Kind != AnchorKindFile && a.FromLine > 0 && lost(walkAnchorKey(e.ID, "step", j, k)) {
					it.Outdated = true
				}
			}
			add(it, st.Withdrawn)
		}
	}
	return out
}

// suggestionOutdated reports that a suggestion's original text is no longer in
// its file on disk, or can't be told apart from a copy of it. An insertion
// quotes nothing, so it never goes outdated.
func suggestionOutdated(sg Suggestion, lines func(string) ([]string, bool)) bool {
	text := normJoinText(sg.OriginalText)
	if text == "" || sg.Side == "old" {
		return false
	}
	l, ok := lines(sg.File)
	if !ok {
		return true
	}
	if l == nil {
		return false
	}
	from, to, status := sg.FromLine, sg.FromLine+strings.Count(text, "\n"), anchorOK
	relocateLineRange(l, &from, &to, &status, CommentAnchor{Text: text})
	return status == anchorOutdated
}

// diskLines reads each file under repo once, through gitdiff.FileLines, which
// keeps to the repo and skips binary, oversized and special files. ok is false
// when the file is gone. A file outside only, or one FileLines won't read,
// gives nil lines: nothing in it is called outdated.
func diskLines(repo string, only []string) func(file string) ([]string, bool) {
	type read struct {
		lines []string
		ok    bool
	}
	cache := map[string]read{}
	return func(file string) ([]string, bool) {
		if r, seen := cache[file]; seen {
			return r.lines, r.ok
		}
		r := read{ok: true}
		if only == nil || slices.Contains(only, file) {
			if l, ok := gitdiff.FileLines(repo, file); ok {
				r.lines = l
			} else if _, err := os.Lstat(filepath.Join(repo, file)); errors.Is(err, fs.ErrNotExist) {
				r.ok = false
			}
		}
		cache[file] = r
		return r.lines, r.ok
	}
}

// oneLine is s's first line, trimmed, with a mark when more follows.
func oneLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return strings.TrimSpace(s[:i]) + " …"
	}
	return s
}

// OutdatedItemIDs is the ids of the agent's items in files whose text is gone
// from them on disk, and not already withdrawn: what files_changed tells the
// agent to look at.
func OutdatedItemIDs(csvPath, repo string, files []string) []string {
	var out []string
	for _, it := range agentItems(csvPath, repo, files) {
		if it.Outdated && it.State != ItemWithdrawn && it.State != ItemApplied && slices.Contains(files, it.File) {
			out = append(out, it.ID)
		}
	}
	return out
}
