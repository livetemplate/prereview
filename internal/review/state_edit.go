package review

import "html/template"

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

// EditLines lists the open file's lines for the edit view. The live diff's
// new-side lines are the file on disk in order, so line n pairs with the nth
// buffer id. An empty line renders an empty text element, with no <br>: see
// setText in handlers/src/editor.ts.
func (s PrereviewState) EditLines() []EditLine {
	if !s.Editing || s.CurrentDiff == nil {
		return nil
	}
	out := make([]EditLine, 0, len(s.EditIDs))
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
	for _, line := range s.CurrentDiff.Lines {
		if line.Kind == "del" || line.Folded() || len(out) >= len(s.EditIDs) {
			continue
		}
		html := s.markedLineContent(line, nil)
		n := len(out) + 1
		out = append(out, EditLine{ID: s.EditIDs[n-1], HTML: html, Num: n, HasCards: hasCards(n)})
	}
	for len(out) < len(s.EditIDs) { // a file with no text still has one line
		out = append(out, EditLine{ID: s.EditIDs[len(out)], Num: len(out) + 1})
	}
	return out
}

// ShowEdit reports whether the edit view replaces the file's other views.
func (s PrereviewState) ShowEdit() bool {
	return s.Editing && len(s.EditIDs) > 0 && s.EditOff() == ""
}

// EditOff says why Editing mode can't open the file on screen, or "" when it
// can. The Edit button shows it.
func (s PrereviewState) EditOff() string {
	if why := s.editOffByKind(); why != "" {
		return why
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
