package review

import (
	"encoding/json"
	"fmt"
	"hash/fnv"
	"path/filepath"
	"strings"
)

// Withdrawals: the agent takes back an item it added — a suggestion, a quiz or
// one of its questions, a question set, a walkthrough or one of its steps —
// because the text under it changed or the direction did (`handcar withdraw`).
//
// withdrawn.jsonl is agent-owned and append-only, like applied.jsonl: the
// server never writes it, and the items' own files are never rewritten. Each
// line is pinned to the content it withdrew (Fingerprint), so re-submitting the
// id with new content brings the item back; an Undo line brings it back as is.
//
// A withdrawn item stays in state, stamped with its reason (Withdrawn), so its
// card collapses where it stood; everything that counts work skips it.

// WithdrawnFileName is the agent-owned withdrawals file in a review's store.
const WithdrawnFileName = "withdrawn.jsonl"

// Withdrawal is one line of withdrawn.jsonl.
type Withdrawal struct {
	ID          string `json:"id"`
	Kind        string `json:"kind"`
	Reason      string `json:"reason,omitempty"`
	Fingerprint string `json:"fingerprint,omitempty"`
	At          string `json:"at"`
	Undo        bool   `json:"undo,omitempty"`
}

// The kinds a withdrawal names, beyond ResolveTarget's suggestion, quiz
// question and question set.
const (
	TargetQuiz        = "quiz"
	TargetExplanation = "walkthrough"
	TargetExplainStep = "walkthrough step" // addressed "<explainID>:<stepID>"
)

// WithdrawnPath is the withdrawals file of the store whose CSV is at csvPath.
func WithdrawnPath(csvPath string) string {
	return filepath.Join(filepath.Dir(csvPath), WithdrawnFileName)
}

// loadWithdrawals reads the store's withdrawals, last write per id; an undone
// id is dropped.
func loadWithdrawals(dir string) map[string]Withdrawal {
	var all []Withdrawal
	readJSONL(filepath.Join(dir, WithdrawnFileName), func(line []byte) {
		var w Withdrawal
		if json.Unmarshal(line, &w) == nil && w.ID != "" {
			all = append(all, w)
		}
	})
	out := map[string]Withdrawal{}
	for _, w := range keepLastWrite(all, func(w Withdrawal) string { return w.ID }) {
		if !w.Undo {
			out[w.ID] = w
		}
	}
	return out
}

// LoadWithdrawals is loadWithdrawals for the store whose CSV is at csvPath.
func LoadWithdrawals(csvPath string) map[string]Withdrawal {
	return loadWithdrawals(filepath.Dir(csvPath))
}

// withdrawnReason is the reason id was withdrawn with, when its withdrawal
// still matches the item's content fp; "" otherwise.
func withdrawnReason(ws map[string]Withdrawal, id, fp string) string {
	w, ok := ws[id]
	if !ok || (w.Fingerprint != "" && w.Fingerprint != fp) {
		return ""
	}
	if w.Reason == "" {
		return "no reason given"
	}
	return w.Reason
}

// contentHash fingerprints the parts of an item the agent wrote, never its
// line numbers: the server moves those as the text moves.
func contentHash(parts ...any) string {
	h := fnv.New64a()
	enc := json.NewEncoder(h)
	for _, p := range parts {
		_ = enc.Encode(p)
	}
	return fmt.Sprintf("%016x", h.Sum64())
}

// The content fingerprint of each kind.
func questionFingerprint(q Question) string {
	return contentHash(q.Prompt, q.Options, q.Answer, q.Why)
}

func quizFingerprint(q Quiz) string {
	parts := make([]any, 0, len(q.Questions))
	for _, qu := range q.Questions {
		parts = append(parts, questionFingerprint(qu))
	}
	return contentHash(parts...)
}

func questionSetFingerprint(s QuestionSet) string {
	return contentHash(s.Steps)
}

func stepFingerprint(s Step) string { return contentHash(s.Title, s.Body) }

func explanationFingerprint(e Explanation) string {
	parts := []any{e.Summary}
	for _, s := range e.Steps {
		parts = append(parts, stepFingerprint(s))
	}
	return contentHash(parts...)
}

// ExplainStepID addresses one step of a walkthrough, as a quiz question is
// addressed within its quiz.
func ExplainStepID(explainID, stepID string) string { return explainID + ":" + stepID }

// stampSuggestions marks each withdrawn suggestion with its reason.
func stampSuggestions(dir string, sugs []Suggestion) {
	ws := loadWithdrawals(dir)
	for i := range sugs {
		sugs[i].Withdrawn = withdrawnReason(ws, sugs[i].ID, suggestionFingerprint(sugs[i]))
	}
}

// stampQuizzes marks each withdrawn quiz, and each withdrawn question; a
// question of a withdrawn quiz carries the quiz's reason.
func stampQuizzes(dir string, quizzes []Quiz) {
	ws := loadWithdrawals(dir)
	for i := range quizzes {
		q := &quizzes[i]
		q.Withdrawn = withdrawnReason(ws, q.ID, quizFingerprint(*q))
		for k := range q.Questions {
			qu := &q.Questions[k]
			if qu.Withdrawn = q.Withdrawn; qu.Withdrawn == "" {
				qu.Withdrawn = withdrawnReason(ws, QuizThreadID(q.ID, qu.ID), questionFingerprint(*qu))
			}
		}
	}
}

// stampQuestionSets marks each withdrawn question set.
func stampQuestionSets(dir string, sets []QuestionSet) {
	ws := loadWithdrawals(dir)
	for i := range sets {
		sets[i].Withdrawn = withdrawnReason(ws, sets[i].ID, questionSetFingerprint(sets[i]))
	}
}

// stampExplanations marks each withdrawn walkthrough and step.
func stampExplanations(dir string, es []Explanation) {
	ws := loadWithdrawals(dir)
	for i := range es {
		e := &es[i]
		e.Withdrawn = withdrawnReason(ws, e.ID, explanationFingerprint(*e))
		for k := range e.Steps {
			s := &e.Steps[k]
			s.Withdrawn = withdrawnReason(ws, ExplainStepID(e.ID, s.ID), stepFingerprint(*s))
		}
	}
}

// WithdrawTarget is an item `handcar withdraw` may name: its kind and the
// fingerprint its withdrawal pins.
type WithdrawTarget struct {
	Kind        string
	Fingerprint string
	// Refuse is why the item can't be withdrawn; "" when it can.
	Refuse string
}

// ResolveWithdrawTarget finds the agent's item id names in the store whose
// CSV is at csvPath. ok is false when no item of the agent's has that id.
func ResolveWithdrawTarget(csvPath, id string) (t WithdrawTarget, ok bool) {
	for _, s := range LoadSuggestions(csvPath) {
		if s.ID == id {
			t = WithdrawTarget{Kind: TargetSuggestion, Fingerprint: suggestionFingerprint(s)}
			if loadAppliedSet(csvPath)[id] {
				t.Refuse = "its edit is applied: restore the original text, run `handcar reverted " + id + "`, then withdraw it"
			}
			return t, true
		}
	}
	for _, s := range LoadQuestionSets(csvPath) {
		if s.ID == id {
			t = WithdrawTarget{Kind: TargetQuestionSet, Fingerprint: questionSetFingerprint(s)}
			if s.FromLearner() {
				t.Refuse = "the background learner asked it, not you"
			}
			return t, true
		}
	}
	for _, q := range LoadQuizzes(csvPath) {
		if q.ID == id {
			return WithdrawTarget{Kind: TargetQuiz, Fingerprint: quizFingerprint(q)}, true
		}
		for _, qu := range q.Questions {
			if QuizThreadID(q.ID, qu.ID) == id {
				return WithdrawTarget{Kind: TargetQuizQuestion, Fingerprint: questionFingerprint(qu)}, true
			}
		}
	}
	for _, e := range LoadExplanations(csvPath) {
		if e.ID == id {
			return WithdrawTarget{Kind: TargetExplanation, Fingerprint: explanationFingerprint(e)}, true
		}
		for _, s := range e.Steps {
			if ExplainStepID(e.ID, s.ID) == id {
				return WithdrawTarget{Kind: TargetExplainStep, Fingerprint: stepFingerprint(s)}, true
			}
		}
	}
	return WithdrawTarget{}, false
}

// WithdrawnView is a withdrawn item as its collapsed line renders it: the
// reason on the line, and what the item said behind Show.
type WithdrawnView struct {
	Key    string
	Reason string
	What   string // the kind, in the reviewer's words
	Detail string
}

// WithdrawnView is the suggestion's collapsed line.
func (s Suggestion) WithdrawnView() WithdrawnView {
	detail := "Replace:\n" + s.OriginalText + "\nwith:\n" + s.ProposedText
	if s.OriginalText == "" {
		detail = "Insert:\n" + s.ProposedText
	}
	return WithdrawnView{Key: "sg-" + s.ID, Reason: s.Withdrawn, What: "suggestion", Detail: detail}
}

// WithdrawnView is the quiz question's collapsed line.
func (it QuizItem) WithdrawnView() WithdrawnView {
	return WithdrawnView{Key: "qz-" + it.ThreadID, Reason: it.Withdrawn, What: "quiz question", Detail: it.Prompt}
}

// WithdrawnView is the question set's collapsed line.
func (s QuestionSet) WithdrawnView() WithdrawnView {
	prompts := make([]string, len(s.Steps))
	for i, st := range s.Steps {
		prompts[i] = st.Prompt
	}
	return WithdrawnView{Key: "qs-" + s.ID, Reason: s.Withdrawn, What: "question", Detail: strings.Join(prompts, "\n")}
}

// WithdrawnView is the walkthrough's collapsed line.
func (e Explanation) WithdrawnView() WithdrawnView {
	titles := make([]string, 0, len(e.Steps)+1)
	if e.Summary != "" {
		titles = append(titles, e.Summary)
	}
	for i, st := range e.Steps {
		titles = append(titles, fmt.Sprintf("%d. %s", i+1, st.Title))
	}
	return WithdrawnView{Key: "walk-" + e.ID, Reason: e.Withdrawn, What: "walkthrough", Detail: strings.Join(titles, "\n")}
}

// WithdrawnWalkSteps is the collapsed lines of the walkthrough's withdrawn
// steps, listed after the steps it still walks. Only while the Walkthrough tab
// is on screen, like WalkSteps.
func (s HandcarState) WithdrawnWalkSteps() []WithdrawnView {
	e := s.CurrentExplanation()
	if e == nil || e.Withdrawn != "" || !s.ShowUnderstand || s.UnderstandTabOn() != understandTabWalkthrough {
		return nil
	}
	var out []WithdrawnView
	for _, st := range e.Steps {
		if st.Withdrawn != "" {
			detail := st.Title
			if st.Body != "" {
				detail += "\n" + st.Body
			}
			out = append(out, WithdrawnView{Key: "step-" + st.ID, Reason: st.Withdrawn, What: "step", Detail: detail})
		}
	}
	return out
}
