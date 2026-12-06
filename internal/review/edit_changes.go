package review

import (
	"github.com/livetemplate/prereview/gitdiff"
)

// Change bars in the editor (#304 M3): which lines of the open file differ
// from the base, drawn in the gutter. The editor holds the file's lines and
// nothing else, so a deleted line cannot be a row; a marker on the next row
// stands for it. Reviewing mode shows the deleted lines themselves.

// The change of an editor line against the base.
const (
	changeAdd = "add" // the line is new
	changeMod = "mod" // the line replaces a line of the base
)

// lineChange is one editor line's change against the base.
type lineChange struct {
	Kind string // "", changeAdd or changeMod
	// DelAbove: lines of the base were deleted just above this line.
	// DelBelow is the same for lines after the last line of the file.
	DelAbove, DelBelow bool
}

// lineChanges reads a diff of the base against the file as one entry per line
// of the file (n of them). In a run of deleted and added lines, the first
// added lines replace the deleted ones (changeMod) and the rest are new; the
// deleted lines left over are marked on the line that follows. It returns nil
// when the diff does not describe a file of n lines.
func lineChanges(lines []gitdiff.DiffLine, n int) []lineChange {
	out := make([]lineChange, n)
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
		c := &out[l.NewNum-1]
		if l.Kind == "add" {
			if dels > 0 {
				c.Kind = changeMod
				dels--
			} else {
				c.Kind = changeAdd
			}
			continue
		}
		c.DelAbove, dels = dels > 0, 0
	}
	if seen != n {
		return nil
	}
	if dels > 0 && n > 0 {
		out[n-1].DelBelow = true
	}
	return out
}

// editChanges is the change bars for the file open in the editor, whose text
// is data. With git the base is the review's base, and the live diff already
// compares it with the file. With no git the live diff calls every line new,
// so the base is the file's first recorded version: what it held when the
// review of it began.
func (c *PrereviewController) editChanges(state *PrereviewState, data []byte, n int) []lineChange {
	d := state.CurrentDiff
	if d == nil {
		return nil
	}
	if !c.NoGit {
		return lineChanges(d.Lines, n)
	}
	if c.Versions == nil {
		return nil
	}
	hist, err := c.Versions.FileHistory(d.Path)
	if err != nil || len(hist) == 0 || hist[0].SHA == "" {
		return nil
	}
	base, err := c.Versions.Blob(hist[0].SHA)
	if err != nil {
		return nil
	}
	return lineChanges(gitdiff.DiffContentsNoHighlight(d.Path, base, data).Lines, n)
}

// classes is the change as the row's CSS classes, each with a leading space.
func (c lineChange) classes() string {
	out := ""
	if c.Kind != "" {
		out = " chg-" + c.Kind
	}
	if c.DelAbove {
		out += " chg-del-above"
	}
	if c.DelBelow {
		out += " chg-del-below"
	}
	return out
}
