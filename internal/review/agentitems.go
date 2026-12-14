package review

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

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
	lines := diskLines(repo)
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
		cur, status := a.Cur, a.Status
		relocateLineRange(l, &cur[0], &cur[1], &status, a.Anchor)
		return status == anchorOutdated
	}

	var out []AgentItem
	add := func(it AgentItem, withdrawn string) {
		if withdrawn != "" {
			it.State, it.Reason = ItemWithdrawn, withdrawn
		}
		it.Text = oneLine(it.Text)
		out = append(out, it)
	}

	decisions := map[string]SuggestionDecision{}
	for _, d := range loadDecisions(SuggestionDecisionPath(csvPath)) {
		decisions[d.SuggestionID] = d
	}
	applied := loadAppliedSet(csvPath)
	for _, sg := range LoadSuggestions(csvPath) {
		it := AgentItem{ID: sg.ID, Kind: TargetSuggestion, File: sg.File, FromLine: sg.FromLine, ToLine: sg.ToLine, State: ItemOpen, Text: sg.ProposedText}
		if d, ok := decisions[sg.ID]; ok && d.Fingerprint == suggestionFingerprint(sg) {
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
		add(AgentItem{ID: q.ID, Kind: TargetQuiz, File: q.File, State: ItemOpen, Text: fmt.Sprintf("%d question(s)", len(q.Questions))}, q.Withdrawn)
		for _, qu := range q.Questions {
			it := AgentItem{ID: QuizThreadID(q.ID, qu.ID), Kind: TargetQuizQuestion, File: q.fileOf(qu), FromLine: qu.FromLine, ToLine: qu.EndLine(), State: ItemOpen, Text: qu.Prompt}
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
		it := AgentItem{ID: s.ID, Kind: TargetQuestionSet, File: s.File, FromLine: s.FromLine, ToLine: s.ToLine, State: ItemOpen, Text: s.Steps[0].Prompt}
		if questionSetSent(s, qanswers) {
			it.State = ItemAnswered
		}
		it.Outdated = s.Kind != AnchorKindFile && s.FromLine > 0 && lost(questionAnchorKey(s.ID))
		add(it, s.Withdrawn)
	}

	if es := LoadExplanations(csvPath); len(es) > 0 {
		e := es[len(es)-1] // the one the page shows
		add(AgentItem{ID: e.ID, Kind: TargetExplanation, State: ItemOpen, Text: e.Summary}, e.Withdrawn)
		for j, st := range e.Steps {
			it := AgentItem{ID: ExplainStepID(e.ID, st.ID), Kind: TargetExplainStep, State: ItemOpen, Text: st.Title}
			for k, a := range st.Anchors {
				if it.File == "" {
					it.File, it.FromLine, it.ToLine = a.File, a.FromLine, a.ToLine
				}
				if a.Kind != AnchorKindFile && a.FromLine > 0 && lost(walkAnchorKey(e.ID, "step", j, k)) {
					it.Outdated = true
				}
			}
			reason := st.Withdrawn
			if reason == "" {
				reason = e.Withdrawn
			}
			add(it, reason)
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
	from, to, status := sg.FromLine, sg.FromLine+strings.Count(text, "\n"), anchorOK
	relocateLineRange(l, &from, &to, &status, CommentAnchor{Text: text})
	return status == anchorOutdated
}

// diskLines reads each file under repo once. ok is false when the file is
// gone. A file that can't be read for another reason reads as present with
// no lines, and nothing in it is called outdated.
func diskLines(repo string) func(file string) ([]string, bool) {
	cache := map[string][]string{}
	gone := map[string]bool{}
	return func(file string) ([]string, bool) {
		if l, ok := cache[file]; ok {
			return l, true
		}
		if gone[file] {
			return nil, false
		}
		b, err := os.ReadFile(filepath.Join(repo, file))
		if errors.Is(err, fs.ErrNotExist) {
			gone[file] = true
			return nil, false
		}
		if err != nil {
			return nil, true // unreadable: relocateLineRange is never reached
		}
		l := strings.Split(strings.TrimSuffix(string(b), "\n"), "\n")
		cache[file] = l
		return l, true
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
	for _, it := range AgentItems(csvPath, repo) {
		if it.Outdated && it.State != ItemWithdrawn && it.State != ItemApplied && slices.Contains(files, it.File) {
			out = append(out, it.ID)
		}
	}
	return out
}
