package review

import (
	"html/template"
	"path/filepath"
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
	hasCards := func(n int) bool {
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
		return false
	}
	marked := make(map[int]template.HTML, len(s.EditIDs))
	for _, line := range s.CurrentDiff.Lines {
		n := line.NewNum
		if line.Kind == "del" || line.Folded() || n < 1 || n > len(s.EditTexts) || line.Content != s.EditTexts[n-1] {
			continue
		}
		marked[n] = s.markedLineContent(line, nil)
	}
	out := make([]EditLine, len(s.EditIDs))
	for i, id := range s.EditIDs {
		html, ok := marked[i+1]
		if !ok {
			html = template.HTML(template.HTMLEscapeString(s.EditTexts[i]))
		}
		out[i] = EditLine{ID: id, HTML: html, Num: i + 1, HasCards: hasCards(i + 1)}
	}
	return out
}

// ShowEdit reports whether the edit view replaces the file's other views.
func (s PrereviewState) ShowEdit() bool {
	// Not EditOff: while the agent works the editor stays on screen, read-only.
	return s.Editing && len(s.EditIDs) > 0 && s.editOffByKind() == "" && s.EditOffReason == ""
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
	abs := filepath.Join(s.RepoPath, filepath.FromSlash(s.SelectedFile))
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

// EditLocked reports that the editor is on screen but read-only: the agent has
// the turn. It opens again by itself.
func (s PrereviewState) EditLocked() bool { return s.ShowEdit() && s.AgentWorks }

// agentWorksNote is what the Edit button and the editor say while locked.
const agentWorksNote = "The agent is working. You can type when it is done."

// EditOff says why Editing mode can't open the file on screen, or "" when it
// can. The Edit button shows it.
func (s PrereviewState) EditOff() string {
	if why := s.editOffByKind(); why != "" {
		return why
	}
	if s.AgentWorks {
		return agentWorksNote
	}
	return s.EditOffReason
}

// editOffByKind is the reason that follows from what is on screen, with no
// look at the file's content. It is the one list of such reasons: the button,
// the id sync and the edit action all go through it.
func (s PrereviewState) editOffByKind() string {
	switch {
	case s.ExternalMode:
		return "Editing is off for a live site"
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
