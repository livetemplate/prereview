package review

import (
	"fmt"
	"html/template"
	"slices"
	"time"

	"github.com/livetemplate/handcar/csv"
	"github.com/livetemplate/handcar/gitdiff"
)

// state_explain.go holds the Understand page's views (#115). Zero-arg methods
// only: livetemplate pre-computes nothing else.

// CurrentExplanation is the walkthrough the page shows: the newest one.
func (s HandcarState) CurrentExplanation() *Explanation {
	if len(s.Explanations) == 0 {
		return nil
	}
	return &s.Explanations[len(s.Explanations)-1]
}

// HasExplanation reports there is a walkthrough to show.
func (s HandcarState) HasExplanation() bool { return len(s.Explanations) > 0 }

// ExplainPending: an explain request is still open in the queue and no
// walkthrough has arrived since it was sent, so the button reads "Walkthrough
// requested…" instead of inviting a second tap. Derived from the request row, so
// every tab agrees and a reload keeps it.
func (s HandcarState) ExplainPending() bool {
	asked := s.openRequest(csv.RequestExplain, "")
	if asked.IsZero() {
		return false
	}
	e := s.CurrentExplanation()
	return e == nil || !answeredSince(e.CreatedAt, asked)
}

// answeredSince reports that something the agent wrote at createdAt (RFC 3339,
// whole seconds) came at or after the request asked at.
func answeredSince(createdAt string, asked time.Time) bool {
	at, err := time.Parse(time.RFC3339, createdAt)
	return err == nil && !at.Before(asked.Truncate(time.Second))
}

// CanExplain reports an agent can be asked for a walkthrough.
func (s HandcarState) CanExplain() bool { return s.AgentMode && len(s.ExplainPrompts) > 0 }

// HasUnderstandContent: the Understand page has something on it, a walkthrough
// or a quiz. One way ShowUnderstandEntry enables the Understand buttons.
func (s HandcarState) HasUnderstandContent() bool { return s.HasExplanation() || s.HasQuiz() }

// ShowUnderstandEntry enables the toolbar's Understand button: there is
// something on the page, or an agent to ask for it. Quiz prompts count only
// with an agent, since only an agent can answer one.
func (s HandcarState) ShowUnderstandEntry() bool {
	return s.CanExplain() || (s.AgentMode && len(s.QuizPrompts) > 0) || s.HasUnderstandContent()
}

// UnderstandTabOn is the tab the page shows: the one asked for (Diagrams only
// while there are diagrams), else the walkthrough, unless there is none and there
// is a quiz.
func (s HandcarState) UnderstandTabOn() string {
	switch s.UnderstandTab {
	case understandTabQuiz, understandTabWalkthrough:
		return s.UnderstandTab
	case understandTabDiagrams:
		if s.HasDiagrams() {
			return understandTabDiagrams
		}
	}
	if !s.HasExplanation() && s.HasQuiz() {
		return understandTabQuiz
	}
	return understandTabWalkthrough
}

// HasDiagrams reports the walkthrough has flow diagrams, the gate for their tab.
func (s HandcarState) HasDiagrams() bool {
	e := s.CurrentExplanation()
	return e != nil && len(e.Diagrams) > 0
}

// DiagramView is a diagram as the Diagrams tab renders it.
type DiagramView struct {
	ID, Title string
	HTML      template.HTML // gitdiff.MermaidKeys.HTML: the source, escaped, for mermaid.js
	Anchors   []WalkAnchor
}

// DiagramViews is the walkthrough's diagrams, only while their tab is on screen.
func (s HandcarState) DiagramViews() []DiagramView {
	if !s.ShowUnderstand || s.UnderstandTabOn() != understandTabDiagrams {
		return nil
	}
	e := s.CurrentExplanation()
	out := make([]DiagramView, 0, len(e.Diagrams))
	keys := gitdiff.NewMermaidKeys("walkthrough")
	for _, d := range e.Diagrams {
		out = append(out, DiagramView{ID: d.ID, Title: d.Title, Anchors: walkAnchors(d.Anchors),
			HTML: template.HTML(keys.HTML([]byte(d.Mermaid)))})
	}
	return out
}

// WalkStep is one step as the page renders it.
type WalkStep struct {
	Num          int
	ID           string
	Title, Body  string
	Anchors      []WalkAnchor
	NotExplained bool // the derived last step, not the agent's
	// Concern is set on the first step of a concern's run, for its heading;
	// InConcern on every step of the run.
	Concern   *ConcernHead
	InConcern bool
	Risks     []Risk
	Impact    []WalkImpact
}

// ConcernHead is a concern's heading on the Walkthrough tab.
type ConcernHead struct {
	Title      string
	Mechanical bool
	Steps      int // how many steps the run holds
	Folded     int // changed lines in its foldable hunks, across files (0 with folds off)
}

// WalkImpact is an impact anchor ready to render: a jump link, a plain label (a
// file outside a single-file review), or a warning.
type WalkImpact struct {
	WalkAnchor
	Note     string
	Linkable bool
}

// WalkAnchor is a cited place, ready to render as a jump link (or a warning).
type WalkAnchor struct {
	File, Side string
	Line       int // 0 for a whole-file anchor
	Label      string
	Ungrounded bool
}

// WalkSteps is the current walkthrough's steps, numbered, with anchor labels.
// livetemplate computes every zero-arg method on each render, shown or not, so
// it does nothing unless the Walkthrough tab is on screen.
func (s HandcarState) WalkSteps() []WalkStep {
	steps := s.walkSteps()
	if len(steps) == 0 || !s.ShowUnderstand || s.UnderstandTabOn() != understandTabWalkthrough {
		return nil
	}
	concerns := map[string]Concern{}
	for _, c := range s.CurrentExplanation().Concerns {
		concerns[c.ID] = c
	}
	out := make([]WalkStep, len(steps))
	var run *ConcernHead // the heading of the concern run in progress
	for i, st := range steps {
		ws := WalkStep{Num: i + 1, ID: st.ID, Title: st.Title, Body: st.Body, NotExplained: st.Derived,
			Risks: st.Risks, InConcern: st.Concern != ""}
		ws.Anchors = walkAnchors(st.Anchors)
		for _, a := range st.Impact {
			w := walkAnchor(a.anchor())
			w.Ungrounded = a.Ungrounded()
			ws.Impact = append(ws.Impact, WalkImpact{WalkAnchor: w, Note: a.Note, Linkable: !w.Ungrounded && s.inScope(a.File)})
		}
		// Validation keeps a concern's steps together: the heading opens where
		// the concern changes, and counts its run as the steps go by.
		if c, ok := concerns[st.Concern]; ok {
			if i > 0 && steps[i-1].Concern == st.Concern {
				run.Steps++
			} else {
				run = &ConcernHead{Title: c.Title, Mechanical: c.Mechanical, Steps: 1, Folded: s.foldedLines(c.ID)}
				ws.Concern = run
			}
		}
		out[i] = ws
	}
	return out
}

func walkAnchors(as []Anchor) []WalkAnchor {
	var out []WalkAnchor
	for _, a := range as {
		out = append(out, walkAnchor(a))
	}
	return out
}

func walkAnchor(a Anchor) WalkAnchor {
	w := WalkAnchor{File: a.File, Side: a.Side, Label: a.Label(), Ungrounded: a.Ungrounded()}
	if a.Kind == AnchorKindLine {
		w.Line = a.FromLine
	}
	return w
}

// walkSteps is what a walk visits: the walkthrough's steps, in order. It is the
// one list the step bar, the stops, the markers and the drawer order read, so a
// derived step (A4's "Not explained") joins every one of them by joining it.
func (s HandcarState) walkSteps() []Step {
	e := s.CurrentExplanation()
	if e == nil || e.Withdrawn != "" {
		return nil // a withdrawn walkthrough has nothing left to walk
	}
	// A withdrawn step leaves the walk; its collapsed line is listed after
	// (WithdrawnWalkSteps). A new slice, so the explanation's own is untouched.
	steps := e.Steps
	if slices.ContainsFunc(steps, func(st Step) bool { return st.Withdrawn != "" }) {
		steps = slices.DeleteFunc(slices.Clone(steps), func(st Step) bool { return st.Withdrawn != "" })
	}
	if len(s.NotExplained) == 0 {
		return steps
	}
	// Clip, so appending never writes into the explanation's own array.
	return append(slices.Clip(steps), Step{ID: notExplainedStepID, Derived: true, Title: "Not explained",
		Body:    "The walkthrough doesn't mention these changes. Read them too.",
		Anchors: s.NotExplained})
}

// notExplainedStepID marks the derived last step.
const notExplainedStepID = "not-explained"

// walkStop is one stop of a walk: a step, and which of its anchors to show (-1
// when none of them resolves, so the stop has nowhere to jump).
type walkStop struct{ step, anchor int }

// walkStopsOf flattens steps into the stops ‹ › visits: every grounded anchor of
// every step, in order; a step with no grounded anchor is still one stop, so its
// explanation (and its ⚠) is read, not skipped.
func walkStopsOf(steps []Step) []walkStop {
	var out []walkStop
	for i, st := range steps {
		n := len(out)
		for j, a := range st.Anchors {
			if !a.Ungrounded() {
				out = append(out, walkStop{i, j})
			}
		}
		if len(out) == n {
			out = append(out, walkStop{i, -1})
		}
	}
	return out
}

// walkPos is the walk in progress: its steps, its stops, and the index of the
// stop being shown. The cursor is stored as the stop itself (WalkStep,
// WalkAnchor), not an index, so stops shifting under it (an anchor that stopped
// resolving after an edit) can't silently move it; a vanished stop falls back to
// its step's first. ok is false when no walk is on for the current walkthrough.
func (s HandcarState) walkPos() (steps []Step, stops []walkStop, i int, ok bool) {
	e := s.CurrentExplanation()
	if e == nil || s.WalkExplanation == "" || e.ID != s.WalkExplanation {
		return nil, nil, 0, false
	}
	steps = s.walkSteps()
	stops = walkStopsOf(steps)
	i = slices.Index(stops, walkStop{s.WalkStep, s.WalkAnchor})
	if i < 0 {
		i = slices.IndexFunc(stops, func(w walkStop) bool { return w.step == s.WalkStep })
	}
	return steps, stops, i, i >= 0
}

// WalkBarView is the step bar above the file while walking.
type WalkBarView struct {
	Num, Total  int // the step, of how many
	Title, Body string
	Risks       []Risk
	Anchor      string // the cited place this stop shows, "" when none resolves
	HasPrev     bool
	HasNext     bool
}

// WalkBar is the step bar, or nil when no walk is on or a page covers the file.
func (s HandcarState) WalkBar() *WalkBarView {
	steps, stops, i, ok := s.walkPos()
	if !ok || s.fileCovered() {
		return nil
	}
	at, st := stops[i], steps[stops[i].step]
	v := &WalkBarView{Num: at.step + 1, Total: len(steps), Title: st.Title, Body: st.Body, Risks: st.Risks,
		HasPrev: i > 0, HasNext: i < len(stops)-1}
	if at.anchor >= 0 {
		v.Anchor = st.Anchors[at.anchor].Label()
	}
	return v
}

// StepMark is the marker above a row a step starts at: its label and the risk
// kinds of the steps it names.
type StepMark struct {
	Label string
	Risks []string
}

// StepMarkLines marks the open file's rows that a step starts at, keyed like
// the row ("L<old>-<new>"): "Step 2: Retry loop", several joined by " · ". The
// marker hangs on the first line of each grounded line anchor.
func (s HandcarState) StepMarkLines() map[string]*StepMark {
	steps := s.walkSteps()
	if len(steps) == 0 || s.CurrentDiff == nil {
		return nil
	}
	// The steps each (side, line) starts, then one pass over the diff to find
	// their rows: a scan per anchor is O(anchors × lines), and the derived step
	// can bring an anchor for every hunk of a large file.
	type at struct {
		side string
		line int
	}
	want := map[at][]int{}
	for i, st := range steps {
		for _, a := range st.Anchors {
			if a.File != s.SelectedFile || a.Kind != AnchorKindLine || a.Ungrounded() {
				continue
			}
			k := at{a.Side, a.FromLine}
			if !slices.Contains(want[k], i) {
				want[k] = append(want[k], i)
			}
		}
	}
	if len(want) == 0 {
		return nil
	}
	out := map[string]*StepMark{}
	for _, l := range s.CurrentDiff.Lines {
		for _, k := range []at{{"new", l.NewNum}, {"old", l.OldNum}} {
			idx := want[k]
			if len(idx) == 0 || k.line == 0 {
				continue
			}
			row := lineCursorKey(l)
			m := out[row]
			if m == nil {
				m = &StepMark{}
				out[row] = m
			}
			for _, i := range idx {
				if m.Label != "" {
					m.Label += " · "
				}
				m.Label += fmt.Sprintf("Step %d: %s", i+1, steps[i].Title)
				for _, r := range steps[i].Risks {
					if !slices.Contains(m.Risks, r.Kind) {
						m.Risks = append(m.Risks, r.Kind)
					}
				}
			}
			delete(want, k) // first row with that number on that side, as findDiffLine
		}
	}
	return out
}

// walkRanks is each file's place in the walkthrough: the index of the first step
// that cites it (grounded or not, as the agent ordered it).
func (s HandcarState) walkRanks() map[string]int {
	steps := s.walkSteps()
	if len(steps) == 0 {
		return nil
	}
	out := map[string]int{}
	for i, st := range steps {
		for _, a := range st.Anchors {
			if _, seen := out[a.File]; !seen {
				out[a.File] = i
			}
		}
	}
	return out
}

// mechHunkOf is the open file's mechanical hunk that holds row l, or nil. A del
// row sits in the hunk's old lines, an add row in its new ones.
func (s HandcarState) mechHunkOf(l gitdiff.DiffLine) *MechHunk {
	side, n := "new", l.NewNum
	switch l.Kind {
	case "del":
		side, n = "old", l.OldNum
	case "add":
	default:
		return nil
	}
	hunks := s.Mechanical[s.SelectedFile]
	for i := range hunks {
		if hunks[i].Hunk.Covers(side, n, n) {
			return &hunks[i]
		}
	}
	return nil
}

// mechGroup is VisibleLines' fold key for the open file's rows: the hunk key of
// a row in a mechanical hunk the reviewer hasn't opened, "" for any other. Nil
// when nothing folds (no mechanical hunks here, or the pref turns folds off).
func (s HandcarState) mechGroup() func(gitdiff.DiffLine) string {
	if s.UnfoldMechanical || len(s.Mechanical[s.SelectedFile]) == 0 {
		return nil
	}
	return func(l gitdiff.DiffLine) string {
		if m := s.mechHunkOf(l); m != nil && !s.MechRevealed[mechRevealKey(s.SelectedFile, m.Key)] {
			return m.Key
		}
		return ""
	}
}

// MechTitles names the concern behind each of the open file's mechanical folds,
// keyed by hunk key, for the fold row's label.
func (s HandcarState) MechTitles() map[string]string {
	hunks := s.Mechanical[s.SelectedFile]
	if len(hunks) == 0 {
		return nil
	}
	out := make(map[string]string, len(hunks))
	for _, m := range hunks {
		out[m.Key] = m.Title
	}
	return out
}

// HasMechanical reports that the walkthrough has lines that fold, which is when
// the file header's Fold button is enabled.
func (s HandcarState) HasMechanical() bool { return len(s.Mechanical) > 0 }

// foldedLines counts the changed lines in concern's foldable hunks, across
// files: none when the pref turns folds off. Rows a marker or a card pins, and
// folds the reviewer opened, still count: it sizes the concern, not the screen.
func (s HandcarState) foldedLines(concern string) int {
	if s.UnfoldMechanical {
		return 0
	}
	n := 0
	for _, hunks := range s.Mechanical {
		for _, m := range hunks {
			if m.Concern == concern {
				n += m.Hunk.OldCount + m.Hunk.NewCount
			}
		}
	}
	return n
}

// RowMark is what a diff row carries above or beside its code: a step's marker,
// a move's label (on the first row of each end), and Moved on every row of a
// moved block, for its tint. One map, so a row costs one slot on the wire.
type RowMark struct {
	Step  *StepMark
	Move  *MoveMark
	Moved bool
	Since bool // added since your last look (#115 B4)
}

// MoveMark labels one end of a moved block and links to the other end.
type MoveMark struct {
	Label      string // "Moved from b.go L4" / "Moved to a.go L12"
	File, Side string // the other end
	Line       int
}

// labelled reports a row with a marker or a label above it: it never folds.
func (m *RowMark) labelled() bool { return m != nil && (m.Step != nil || m.Move != nil) }

// RowMarks is every mark on the open file's rows, keyed like the row
// ("L<old>-<new>"): StepMarkLines' markers, the moved blocks (#115 B2), and the
// lines added since your last look (B4).
func (s HandcarState) RowMarks() map[string]*RowMark {
	steps := s.StepMarkLines()
	var moves []gitdiff.Move
	for _, m := range s.Moves {
		if m.File == s.SelectedFile {
			moves = append(moves, m)
		}
	}
	var since map[int]bool
	if s.SinceLookNotice() != nil {
		since = make(map[int]bool, len(s.SinceLookAdded))
		for _, n := range s.SinceLookAdded {
			since[n] = true
		}
	}
	if len(steps) == 0 && ((len(moves) == 0 && len(since) == 0) || s.CurrentDiff == nil) {
		return nil
	}
	out := make(map[string]*RowMark, len(steps))
	for k, m := range steps {
		out[k] = &RowMark{Step: m}
	}
	if len(moves) == 0 && len(since) == 0 {
		return out
	}
	mark := func(l gitdiff.DiffLine) *RowMark {
		k := lineCursorKey(l)
		if out[k] == nil {
			out[k] = &RowMark{}
		}
		return out[k]
	}
	for _, l := range s.CurrentDiff.Lines {
		if l.Kind != "del" && since[l.NewNum] {
			mark(l).Since = true
		}
		side, n := "new", l.NewNum
		switch l.Kind {
		case "del":
			side, n = "old", l.OldNum
		case "add":
		default:
			continue
		}
		for _, m := range moves {
			if m.Side != side || n < m.From || n > m.To {
				continue
			}
			r := mark(l)
			r.Moved = true
			if n == m.From {
				label, other := "Moved to", "new"
				if side == "new" {
					label, other = "Moved from", "old"
				}
				r.Move = &MoveMark{Label: fmt.Sprintf("%s %s L%d", label, m.Other.File, m.Other.Line), File: m.Other.File, Side: other, Line: m.Other.Line}
			}
		}
	}
	return out
}

// SinceLookView is the notice above a file that changed since your last look.
type SinceLookView struct{ Label string }

// SinceLookNotice says what changed in the open file since your last look
// (#115 B4), or nil: no baseline, nothing changed, or a version on screen.
func (s HandcarState) SinceLookNotice() *SinceLookView {
	base, held := s.SinceLook[s.SelectedFile]
	if !held || s.ViewingVersion || s.CurrentDiff == nil {
		return nil
	}
	at := base.At.Local()
	when := at.Format("15:04")
	if y, m, d := at.Date(); time.Now().Year() != y || time.Now().Month() != m || time.Now().Day() != d {
		when = at.Format("Jan 2, 15:04")
	}
	switch n := len(s.SinceLookAdded); {
	case n == 1:
		return &SinceLookView{Label: "1 line changed since you last looked at " + when}
	case n > 1:
		return &SinceLookView{Label: fmt.Sprintf("%d lines changed since you last looked at %s", n, when)}
	case s.SinceLookRemoved > 0:
		return &SinceLookView{Label: "Lines were removed since you last looked at " + when}
	}
	return nil
}
