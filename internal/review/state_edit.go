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
}

// EditLines lists the open file's lines for the edit view. The live diff's
// new-side lines are the file on disk in order, so line n pairs with the nth
// buffer id. An empty line renders a <br>: it gives the caret a place inside
// the line's text element and adds nothing to its textContent.
func (s PrereviewState) EditLines() []EditLine {
	if !s.Editing || s.CurrentDiff == nil {
		return nil
	}
	out := make([]EditLine, 0, len(s.EditIDs))
	for _, line := range s.CurrentDiff.Lines {
		if line.Kind == "del" || line.Folded() || len(out) >= len(s.EditIDs) {
			continue
		}
		html := s.markedLineContent(line, nil)
		if line.Content == "" {
			html = "<br>"
		}
		out = append(out, EditLine{ID: s.EditIDs[len(out)], HTML: html})
	}
	for len(out) < len(s.EditIDs) { // a file with no text still has one line
		out = append(out, EditLine{ID: s.EditIDs[len(out)], HTML: "<br>"})
	}
	return out
}

// ShowEdit reports whether the edit view replaces the file's other views.
func (s PrereviewState) ShowEdit() bool {
	return s.Editing && len(s.EditIDs) > 0 && s.EditOff() == ""
}

// EditOff says why Editing mode can't open the file on screen, or "" when it
// can (#304, D19). The Edit button shows it.
func (s PrereviewState) EditOff() string {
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
	return s.EditOffReason
}
