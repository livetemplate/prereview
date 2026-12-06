package review

import (
	"github.com/livetemplate/prereview/gitdiff"
)

// Change bars in the editor (#304 M3): which lines of the open file differ
// from the base, drawn in the gutter. The editor holds the file's lines and
// nothing else, so a deleted line cannot be a row; a marker on the next row
// stands for it. Reviewing mode shows the deleted lines themselves.

// lineChanges reads a diff of the base against the file as the CSS classes of
// each of the file's n lines, each class with a leading space: " chg-add" for
// a new line, " chg-mod" for one that replaces a line of the base, then
// " chg-del-above" and " chg-del-below" for deleted lines next to it. In a
// run of deleted and added lines, the first added lines replace the deleted
// ones and the rest are new; the deleted lines left over are marked on the
// line that follows. It returns nil when the diff does not describe a file of
// n lines.
func lineChanges(lines []gitdiff.DiffLine, n int) []string {
	out := make([]string, n)
	dels := 0 // deleted lines of the run not yet paired with an added one
	seen := 0
	for _, l := range lines {
		switch l.Kind {
		case "del":
			dels++
			continue
		case "add", "ctx":
		default:
			return nil // a folded diff: its rows are not the file's lines
		}
		if l.NewNum != seen+1 || l.NewNum > n {
			return nil
		}
		seen = l.NewNum
		switch {
		case l.Kind == "add" && dels > 0:
			out[seen-1] = " chg-mod"
			dels--
		case l.Kind == "add":
			out[seen-1] = " chg-add"
		default:
			if dels > 0 {
				out[seen-1] = " chg-del-above"
			}
			dels = 0
		}
	}
	if seen != n {
		return nil
	}
	if dels > 0 && n > 0 {
		out[n-1] += " chg-del-below"
	}
	return out
}

// editChanges is the change bars for the file open in the editor, whose text
// is data. With git the base is the review's base, and the live diff already
// compares it with the file. With no git the live diff calls every line new,
// so the base is the file's first recorded version: what it held when the
// review of it began.
func (c *PrereviewController) editChanges(state *PrereviewState, data []byte, n int) []string {
	d := state.CurrentDiff
	if d == nil {
		return nil
	}
	if !c.NoGit {
		return lineChanges(d.Lines, n)
	}
	base, ok := c.firstVersion(d.Path)
	if !ok {
		return nil
	}
	return lineChanges(gitdiff.DiffContentsNoHighlight(d.Path, base, data).Lines, n)
}

// firstVersion is the content of path's first recorded version. It never
// changes, so it is read once: editChanges asks on every batch of edit ops.
func (c *PrereviewController) firstVersion(path string) ([]byte, bool) {
	if v, ok := c.firstVersions.Load(path); ok {
		return v.([]byte), true
	}
	if c.Versions == nil {
		return nil, false
	}
	hist, err := c.Versions.FileHistory(path)
	if err != nil || len(hist) == 0 || hist[0].SHA == "" {
		return nil, false
	}
	base, err := c.Versions.Blob(hist[0].SHA)
	if err != nil {
		return nil, false
	}
	c.firstVersions.Store(path, base)
	return base, true
}
