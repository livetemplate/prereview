package review

import (
	"github.com/livetemplate/prereview/gitdiff"
)

// retrackComments moves the comments on file to where the reviewer's own edit
// put their lines (#304). pre and post are the buffer's lines before and
// after the edit; a line keeps its id through an edit, so a comment follows
// its lines exactly, with no guess from content. It returns the indexes of the
// comments the edit moved or whose text it changed, for recaptureAnchors.
//
// A comment whose lines were all removed is left alone: the content pass that
// follows (relocate) marks it outdated, as for any other deletion.
func retrackComments(comments []Comment, file string, pre, post []BufferLine) []int {
	postIndex := make(map[string]int, len(post))
	for i, l := range post {
		postIndex[l.ID] = i
	}
	var placed []int
	for i := range comments {
		c := &comments[i]
		if c.File != file || c.Side == "old" || c.Resolved || c.AnchorOutdated() ||
			c.IsFileLevel() || c.IsAreaLevel() || c.IsRegionLevel() ||
			c.FromLine < 1 || c.ToLine < c.FromLine || c.ToLine > len(pre) {
			continue
		}
		first, last := -1, -1
		for _, l := range pre[c.FromLine-1 : c.ToLine] {
			if at, ok := postIndex[l.ID]; ok {
				if first < 0 {
					first = at
				}
				last = at
			}
		}
		if first < 0 {
			continue
		}
		if c.IsTextLevel() {
			// FromCol binds the first line and ToCol the last. A column moves with
			// the text around it; when its line is gone, it falls back to the edge
			// of the range that is left.
			oldFrom, oldTo := pre[c.FromLine-1], pre[c.ToLine-1]
			if post[first].ID == oldFrom.ID {
				c.FromCol = moveColumn(oldFrom.Text, post[first].Text, c.FromCol, false)
			} else {
				c.FromCol = 0
			}
			if post[last].ID == oldTo.ID {
				c.ToCol = moveColumn(oldTo.Text, post[last].Text, c.ToCol, true)
			} else {
				c.ToCol = len([]rune(post[last].Text))
			}
		}
		// Untouched comments are left out: the caller then neither rewrites their
		// anchors nor the CSV, and a comment the agent's change marked "edited"
		// keeps that mark while the reviewer types elsewhere.
		before := [4]int{c.FromLine, c.ToLine, c.FromCol, c.ToCol}
		same := last-first == c.ToLine-c.FromLine
		for k := 0; same && k <= last-first; k++ {
			same = post[first+k] == pre[c.FromLine-1+k]
		}
		c.FromLine, c.ToLine = first+1, last+1
		if !same || before != [4]int{c.FromLine, c.ToLine, c.FromCol, c.ToCol} {
			placed = append(placed, i)
		}
	}
	return placed
}

// moveColumn maps a rune column of old onto text, given that the edit changed
// one run of characters: the text before and after that run is the same in
// both. A column before the run stays, one after it shifts by the change in
// length, and one inside it snaps to the run's start (or its end, for the end
// of a range), so a range never loses characters it still covers.
func moveColumn(old, text string, col int, end bool) int {
	o, n := []rune(old), []rune(text)
	prefix := 0
	for prefix < len(o) && prefix < len(n) && o[prefix] == n[prefix] {
		prefix++
	}
	suffix := 0
	for suffix < len(o)-prefix && suffix < len(n)-prefix && o[len(o)-1-suffix] == n[len(n)-1-suffix] {
		suffix++
	}
	switch {
	case col <= prefix:
		return col
	case col >= len(o)-suffix:
		return col + len(n) - len(o)
	case end:
		return len(n) - suffix
	default:
		return prefix
	}
}

// recaptureAnchors gives each placed comment an anchor for the text its lines
// now hold, with status ok: the reviewer changed that text with the card in
// view, so it is not "edited by someone else". A single-line text
// comment's snippet becomes the characters its columns now cover.
func recaptureAnchors(comments []Comment, placed []int, diff *gitdiff.FileDiff) {
	if diff == nil {
		return
	}
	lines := sideContent(diff, "new")
	for _, i := range placed {
		c := &comments[i]
		if c.ToLine > len(lines) {
			continue
		}
		snippet := c.Anchor.Snippet
		c.Anchor = captureAnchor(diff, c.FromLine, c.ToLine, c.Side)
		if c.IsTextLevel() && c.FromLine == c.ToLine {
			r := []rune(lines[c.FromLine-1])
			if c.FromCol >= 0 && c.FromCol < c.ToCol && c.ToCol <= len(r) {
				snippet = string(r[c.FromCol:c.ToCol])
			}
		}
		c.Anchor.Snippet = snippet
		c.AnchorStatus = anchorOK
	}
}

// lineMover maps a line's number before an edit (pre) to its number after it
// (post), by the line's id. It gives 0 for a line that is gone, and with
// sameText also for a line whose text changed.
func lineMover(pre, post []BufferLine, sameText bool) func(int) int {
	at := make(map[string]int, len(post))
	text := make(map[string]string, len(post))
	for i, l := range post {
		at[l.ID], text[l.ID] = i+1, l.Text
	}
	return func(line int) int {
		if line < 1 || line > len(pre) {
			return 0
		}
		l := pre[line-1]
		if sameText && text[l.ID] != l.Text {
			return 0
		}
		return at[l.ID]
	}
}
