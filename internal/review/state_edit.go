package review

import (
	"html/template"
	"maps"
	"path/filepath"
	"strings"

	"github.com/livetemplate/prereview/gitdiff"
)

// viewMid is the source line at the middle of the viewport of one file.
type viewMid struct {
	File string
	Line int
}

// EditLine is one row of the edit view (#304): a line of the open file under
// the stable id its buffer gave it, with the same highlighted content the
// other views show.
type EditLine struct {
	ID   string
	HTML template.HTML
	// Num is the line's number in the file, the key of the per-line card maps.
	// HasCards is true when a comment or suggestion ends on the line: only then
	// does the row render its card block, so a plain row stays a flat item that
	// the client can update in place.
	Num      int
	HasCards bool
	// Composer is true on the row under which the comment box is open.
	Composer bool
	// Row is the key of the per-row maps, as in the diff view ("<n>-new").
	Row string
	// Questions are the question cards that end on the line: the agent's, and
	// the learner's about an edit.
	Questions []EditQuestion
	// Change is the row's classes for its change against the base: "",
	// " chg-add" or " chg-mod", then " chg-del-above" and " chg-del-below" for
	// deleted lines next to it. One string, so a row whose change is the same
	// sends nothing.
	Change string
}

// EditLines lists the open file's lines for the edit view: the buffer's ids
// and texts. The highlighted markup comes from the live diff's new-side line
// with the same number, but only when that line holds the same text; a diff
// that is a moment behind the file gives plain text for the lines that moved,
// never another line's text. An empty line renders an empty text element, with
// no <br>: see setText in handlers/src/editor.ts.
func (s PrereviewState) EditLines() []EditLine {
	if !s.Editing || s.CurrentDiff == nil || len(s.EditTexts) != len(s.EditIDs) {
		return nil
	}
	comments, suggestions := s.CommentsByEndLine(), s.SuggestionsByEndLine()
	// The selected check's findings: their marks in the text and their cards.
	marks, findings := s.findingMarksByLine(), s.FindingsByRow()
	hiddenAt := s.HiddenSuggestionLines() // the marker that brings hidden suggestions back
	questions := s.editQuestions()
	// The comment box opens under the last selected line, as in the diff view.
	composerAt := 0
	if s.SelectionSide != "old" && (s.CommentMode == "" || s.CommentMode == commentKindText) {
		composerAt = s.SelectionEndMax()
	}
	hasCards := func(n int) bool {
		if n == composerAt {
			return true
		}
		for _, c := range comments[n] {
			if c.Side != "old" {
				return true
			}
		}
		for _, sg := range suggestions[n] {
			if sg.Side != "old" {
				return true
			}
		}
		row := rowKeysFor(n, "new")[0]
		return len(findings[row]) > 0 || hiddenAt[row] != nil || len(questions[n]) > 0
	}
	out := make([]EditLine, len(s.EditIDs))
	for _, line := range s.CurrentDiff.Lines {
		n := line.NewNum
		if line.Kind == "del" || line.Folded() || n < 1 || n > len(out) || line.Content != s.EditTexts[n-1] {
			continue
		}
		out[n-1].HTML, out[n-1].Num = s.markedLineContent(line, marks[n]), n
	}
	for i, id := range s.EditIDs {
		if out[i].Num == 0 { // the diff has no line with this text here
			out[i].HTML = template.HTML(template.HTMLEscapeString(s.EditTexts[i]))
		}
		out[i].ID, out[i].Num, out[i].HasCards, out[i].Composer = id, i+1, hasCards(i+1), i+1 == composerAt
		out[i].Row, out[i].Questions = rowKeysFor(i+1, "new")[0], questions[i+1]
		if len(s.EditChanges) == len(out) {
			out[i].Change = s.EditChanges[i]
		}
	}
	return out
}

// ShowEdit reports whether the edit view replaces the file's other views. The
// agent's turn does not take it off screen: the editor is then read-only.
func (s PrereviewState) ShowEdit() bool {
	return s.Editing && len(s.EditIDs) > 0 && s.editOffByFile() == ""
}

// FileEditorURL is the "Open in editor" link for the file on screen, at the
// line the reviewer is on: the keyboard cursor's line, else the middle of the
// view, else line 1. Empty when no editor is chosen in the Library, or for a
// file that is not on disk here (a live site, a past version).
func (s PrereviewState) FileEditorURL() template.URL {
	if s.CurrentDiff == nil || s.ExternalMode || s.ViewingVersion || s.SelectedFile == "" || s.RepoPath == "" {
		return ""
	}
	line := keyLine(s.CursorKey)
	if line <= 0 && s.ViewMid.File == s.SelectedFile {
		line = s.ViewMid.Line
	}
	root := s.RepoPath
	if s.CopyOf != "" {
		root = s.CopyOf // the file itself, not the copy shown here
	}
	abs := filepath.Join(root, filepath.FromSlash(s.SelectedFile))
	return editorURL(s.Editor, s.EditorTemplate, s.EditorSSHHost, abs, line)
}

// EditorLabel is the chosen editor's name for the More menu, or "".
func (s PrereviewState) EditorLabel() string {
	for _, o := range s.EditorOptions() {
		if o.Selected && o.ID != "" {
			return o.Label
		}
	}
	return ""
}

// AcceptOff names the suggestions whose Accept is off in the editor: their lines
// no longer hold the original text, so prereview cannot write them, and the
// agent does not edit while the reviewer writes.
func (s PrereviewState) AcceptOff() map[string]bool {
	if !s.ShowEdit() {
		return nil
	}
	var out map[string]bool
	for _, sg := range s.inlineSuggestions() {
		if sg.Origin == suggestionOriginClash || sg.Side == "old" {
			continue // a clash card has its own buttons; an old-side one is not in the editor
		}
		if !sg.directWritable() || sg.FromLine < 1 || sg.ToLine > len(s.EditTexts) || sg.ToLine < sg.FromLine ||
			strings.Join(s.EditTexts[sg.FromLine-1:sg.ToLine], "\n") != sg.OriginalText {
			if out == nil {
				out = map[string]bool{}
			}
			out[sg.ID] = true
		}
	}
	return out
}

// EditToolbar reports whether the editor's toolbar shows: a file open in the
// editor, and the reviewer may type. Every file gets Undo and Redo there, which
// a phone has no keys for.
func (s PrereviewState) EditToolbar() bool {
	return s.ShowEdit() && !s.EditLocked()
}

// EditMarkdownTools reports whether the toolbar also has the Markdown buttons.
func (s PrereviewState) EditMarkdownTools() bool {
	return gitdiff.IsMarkdownPath(s.SelectedFile)
}

// EditMenuShortcuts is the shortcuts the editor's right-click menu lists under
// Comment: the same first few a new comment box shows.
func (s PrereviewState) EditMenuShortcuts() []Shortcut {
	all := s.shortcutsIn(ScopeLine)
	return all[:min(len(all), chipsShown)]
}

// EditCommentKey is how the help and the menu show the comment chord.
func (s PrereviewState) EditCommentKey() string { return editCommentKey }

// EditLocked reports that the editor is on screen but read-only: the agent has
// the turn. It opens again by itself.
func (s PrereviewState) EditLocked() bool { return s.ShowEdit() && s.AgentWorks }

// agentWorksNote is what the Edit button and the editor say while locked.
const agentWorksNote = "The agent is working. Editing is locked until it is done."

// EditOff is what the Edit button says when it cannot open the editor, or
// "": a reason that lies in the file, or that the agent has the turn.
func (s PrereviewState) EditOff() string {
	if why := s.editOffByFile(); why != "" {
		return why
	}
	if s.AgentWorks {
		return agentWorksNote
	}
	return ""
}

// EditOffByFile is editOffByFile for the templates.
func (s PrereviewState) EditOffByFile() string { return s.editOffByFile() }

// editOffByFile says why this file cannot be edited at all, or "".
func (s PrereviewState) editOffByFile() string {
	if why := s.editOffByKind(); why != "" {
		return why
	}
	return s.EditOffReason
}

// TurnNote is the line under the file header that says who has the turn, in
// Reviewing and in Editing mode, or "". A phone shows no tooltip, so this line
// is where the reviewer learns why the editor will not take a key.
func (s PrereviewState) TurnNote() string {
	switch {
	case s.CurrentDiff == nil || s.ExternalMode:
		return ""
	case s.AgentWorks:
		return agentWorksNote
	case s.OutsideEditNote != "":
		return s.OutsideEditNote + ". The agent waits."
	case s.HoldOn:
		return "The agent waits while you write. Done hands over at once."
	}
	return ""
}

// editOffByKind is the reason that follows from what is on screen, with no
// look at the file's content. It is the one list of such reasons: the button,
// the id sync and the edit action all go through it.
func (s PrereviewState) editOffByKind() string {
	switch {
	case s.ExternalMode:
		return "Editing is off for a live site"
	case s.CopyOf != "":
		return "Editing is off here: this review shows a copy. The files are in " + s.CopyOf
	case s.CurrentDiff == nil:
		return "Open a file to edit it"
	case s.ViewingVersion:
		return "Editing is off for a past version"
	case s.CurrentDiff.IsBinary:
		return "Editing is off for a binary file"
	case s.CurrentDiff.Note == "file deleted":
		return "Editing is off for a deleted file"
	}
	return ""
}

// closeInEdit marks cards as closed, by key, while the file is open in Editing
// mode: a card that arrives while the reviewer writes shows as one line, so it
// does not push the text under the caret. The map is made anew: the state is
// a value, and one tab's map must not be another's.
func (s *PrereviewState) closeInEdit(keys []string) {
	if !s.ShowEdit() || len(keys) == 0 {
		return
	}
	closed := maps.Clone(s.EditClosed)
	if closed == nil {
		closed = map[string]bool{}
	}
	for _, k := range keys {
		closed[k] = true
	}
	s.EditClosed = closed
}

// closeNewSuggestions closes each suggestion that is not in before. A clash
// card stays open: the reviewer has to choose between two texts for a line
// they are in.
func (s *PrereviewState) closeNewSuggestions(before map[string]bool) {
	var keys []string
	for _, sg := range s.Suggestions {
		if !before[sg.ID] && sg.Origin != suggestionOriginClash {
			keys = append(keys, sg.ID)
		}
	}
	s.closeInEdit(keys)
}

// closedQuestionKey is a question set's key in EditClosed, apart from a
// suggestion's id: the key its nav anchor has.
func closedQuestionKey(setID string) string { return navAnchorPrefix[navQuestion] + setID }

// closeNewQuestions closes each question set that is not in before.
func (s *PrereviewState) closeNewQuestions(before map[string]bool) {
	var keys []string
	for _, set := range s.QuestionSets {
		if !before[set.ID] {
			keys = append(keys, closedQuestionKey(set.ID))
		}
	}
	s.closeInEdit(keys)
}

// editQuestions is the open file's question cards for the edit view, by the
// line they end on, each with whether it is closed.
func (s PrereviewState) editQuestions() map[int][]EditQuestion {
	byLine := s.QuestionsByEndLine()
	if len(byLine) == 0 {
		return nil
	}
	out := make(map[int][]EditQuestion, len(byLine))
	for line, cards := range byLine {
		for _, c := range cards {
			if c.Side == "old" {
				continue
			}
			key := closedQuestionKey(c.ID)
			out[line] = append(out[line], EditQuestion{QuestionCard: c, Closed: s.EditClosed[key], ClosedKey: key})
		}
	}
	return out
}

// EditQuestion is a question card in the edit view.
type EditQuestion struct {
	QuestionCard
	// Closed: the card arrived while the reviewer writes and has not been
	// opened. ClosedKey is what its Show button sends.
	Closed    bool
	ClosedKey string
}

// EditClosedSet gives the edit view EditClosed. A method, because the field
// is kept out of the state's JSON, which is what a template reads fields from.
func (s PrereviewState) EditClosedSet() map[string]bool { return s.EditClosed }

// SuggestToggle reports whether the editing toolbar shows the "Suggest as I
// write" button: only with an agent attached to the review, which is the one
// who suggests.
func (s PrereviewState) SuggestToggle() bool { return s.ShowEdit() && s.AgentMode }
