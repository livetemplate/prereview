package review

import (
	"cmp"
	"fmt"
	"path"
	"slices"
	"strings"
)

// state_nav.go is the open-items stepper (#193): one ‹ N / M open › bar that walks
// every annotation in the open file still waiting on the reviewer, in document
// order — unresolved comments, undecided suggestions, unanswered quiz questions,
// and the agent's questions not yet submitted. n/p step the same list. It counts
// the open file only: a review-wide "2 / 8" read as a miscount on a file showing
// two cards. Past the file's last item, › carries on into the next file with open
// items (‹ into the previous), and the bar names that file.

// Nav kinds: NavPos.Kind, and the kinds of the Annotations filter (annfilter.go).
const (
	navComment    = "comment"
	navSuggestion = "suggestion"
	navQuiz       = "quiz"
	navQuestion   = "question"
)

// navKindRank is each kind's tiebreak rank on a shared line.
var navKindRank = []string{navComment, navSuggestion, navQuiz, navQuestion}

func navKindIndex(kind string) int { return slices.Index(navKindRank, kind) }

// NavPos is a stepper position: the sort key of an item. The cursor stores the last
// target's key rather than its index, so deciding or resolving that item (which
// drops it from the list) leaves "next" continuing from where the reviewer was
// instead of restarting at item 1.
type NavPos struct {
	File int    `json:"file"` // rank in scopedFiles; unknown files sort last
	Body bool   `json:"body"` // false = file head (file/area comments, head questions)
	Line int    `json:"line"` // ToLine (FromLine for a question)
	Kind string `json:"kind"`
	Seq  int    `json:"seq"` // position in its source list: a stable tiebreak
	ID   string `json:"id"`
}

func (a NavPos) compare(b NavPos) int {
	if c := cmp.Compare(a.File, b.File); c != 0 {
		return c
	}
	if a.Body != b.Body {
		if !a.Body {
			return -1
		}
		return 1
	}
	return cmp.Or(cmp.Compare(a.Line, b.Line), cmp.Compare(navKindIndex(a.Kind), navKindIndex(b.Kind)),
		cmp.Compare(a.Seq, b.Seq), cmp.Compare(a.ID, b.ID))
}

// sameItem reports whether two positions name the same item. Seq is left out: it
// is a list index, and it shifts when an earlier item is removed.
func (a NavPos) sameItem(b NavPos) bool {
	return a.File == b.File && a.Kind == b.Kind && a.ID == b.ID
}

// NavItem is one stop: the file to open, the side its row is on, and where it sorts.
type NavItem struct {
	File   string
	Side   string
	Pos    NavPos
	Region bool // a live-site annotation (#114): a step shows the live site, not a file
}

// navSurface is what the stepper walks: the live page while it shows, else the
// open file, also from a full-page view over it, so n there steps that file.
func (s PrereviewState) navSurface() string {
	if s.LiveShowing() {
		return liveKeyPrefix + s.CurrentURL
	}
	return s.SelectedFile
}

// NavItems is the stepper's stops in document order: every open item on the
// surface it walks (navSurface) that the surface's filter shows.
func (s PrereviewState) NavItems() []NavItem {
	return s.openItems()[s.navSurface()]
}

// openItems is every surface's open items, as that surface's filter shows them,
// in review order.
func (s PrereviewState) openItems() map[string][]NavItem {
	out := map[string][]NavItem{}
	filters := map[string]AnnFilter{}
	for _, e := range s.annotations() {
		// A request (Run judges, Quiz me) is the agent's work, not a reviewer's note.
		if e.Settled || e.Request {
			continue
		}
		f, ok := filters[e.Surface]
		if !ok {
			f = s.annFilter(e.Surface)
			filters[e.Surface] = f
		}
		if f.stops(e.Pos.Kind) {
			out[e.Surface] = append(out[e.Surface], e.NavItem)
		}
	}
	for _, items := range out {
		sortByReview(s, items, func(it *NavItem) *NavItem { return it })
	}
	return out
}

// navStep picks the next (delta>0) or previous item relative to the cursor.
// Past the open file's last item it carries on into the next file with open
// items (navOtherFile), and wraps within the file only when no other file has
// any. Nil when nothing is open. With no cursor, next starts at the file's
// first item and previous at its last.
func (s PrereviewState) navStep(delta int) *NavItem {
	open := s.openItems()
	items := open[s.navSurface()]
	if it := stepWithin(items, s.NavAt, delta); it != nil {
		return it
	}
	if _, other := s.navOtherFile(open, delta); len(other) > 0 {
		if delta > 0 {
			return &other[0]
		}
		return &other[len(other)-1]
	}
	if len(items) == 0 {
		return nil
	}
	if delta > 0 {
		return &items[0]
	}
	return &items[len(items)-1]
}

// stepWithin is the item after (delta>0) or before at, or nil past the edge.
func stepWithin(items []NavItem, at *NavPos, delta int) *NavItem {
	if len(items) == 0 {
		return nil
	}
	if at == nil {
		if delta > 0 {
			return &items[0]
		}
		return &items[len(items)-1]
	}
	if delta > 0 {
		for i := range items {
			if items[i].Pos.compare(*at) > 0 {
				return &items[i]
			}
		}
		return nil
	}
	for i := len(items) - 1; i >= 0; i-- {
		if items[i].Pos.compare(*at) < 0 {
			return &items[i]
		}
	}
	return nil
}

// navOtherFile is the next (delta>0) or previous file in drawer order, wrapping,
// that has open items, and those items; "" when no other file has any, or while
// the live site shows, whose stepper stays on the site.
func (s PrereviewState) navOtherFile(open map[string][]NavItem, delta int) (string, []NavItem) {
	if s.LiveShowing() {
		return "", nil
	}
	rank := s.fileRank()
	type file struct {
		rank int
		path string
	}
	at := file{rank(s.SelectedFile), s.SelectedFile}
	order := func(a, b file) int { return cmp.Or(cmp.Compare(a.rank, b.rank), cmp.Compare(a.path, b.path)) }
	var files []file
	for surface := range open {
		if surface != s.SelectedFile && !strings.HasPrefix(surface, liveKeyPrefix) {
			files = append(files, file{rank(surface), surface})
		}
	}
	if len(files) == 0 {
		return "", nil
	}
	slices.SortFunc(files, order)
	pick := files[0]
	if delta > 0 {
		if i := slices.IndexFunc(files, func(f file) bool { return order(f, at) > 0 }); i >= 0 {
			pick = files[i]
		}
	} else {
		pick = files[len(files)-1]
		for i := len(files) - 1; i >= 0; i-- {
			if order(files[i], at) < 0 {
				pick = files[i]
				break
			}
		}
	}
	return pick.path, open[pick.path]
}

// NavNextFile is the file › opens next, when the cursor is on the open file's
// last item or the file has none open: the bar names it. "" otherwise.
func (s PrereviewState) NavNextFile() string {
	open := s.openItems()
	if stepWithin(open[s.navSurface()], s.NavAt, +1) != nil {
		return ""
	}
	f, _ := s.navOtherFile(open, +1)
	return f
}

// NavNextName is NavNextFile's base name, short enough for a phone's bar.
func (s PrereviewState) NavNextName() string {
	if f := s.NavNextFile(); f != "" {
		return path.Base(f)
	}
	return ""
}

// NavLabel is the bar's count: "3 / 12 open" while the cursor is on a live item,
// else "12 open".
func (s PrereviewState) NavLabel() string {
	items := s.NavItems()
	if s.NavAt != nil {
		for i, it := range items {
			if it.Pos.sameItem(*s.NavAt) {
				return fmt.Sprintf("%d / %d open", i+1, len(items))
			}
		}
	}
	return fmt.Sprintf("%d open", len(items))
}

// navSlot: a file view is showing (not a full-page view, not a live site, not a
// walkthrough, whose step bar takes the slot so two bars don't stack on a phone).
func (s PrereviewState) navSlot() bool {
	_, _, _, walking := s.walkPos()
	return !s.fileCovered() && !walking
}

// ShowNav gates the open-items row: the reviewer hasn't collapsed it, and the
// open file has open items, or had some since it was opened (NavSeen), so deciding
// the last one leaves "0 open" rather than pulling the row out from under the
// reviewer (#212's rule). It counts after the file's filter.
func (s PrereviewState) ShowNav() bool {
	return !s.NavDismissed && s.navSlot() && (s.NavSeen || len(s.NavItems()) > 0 || s.NavNextFile() != "")
}

// NavCollapsed shows the row as a chip carrying the filter's label: the
// reviewer collapsed it with ×, or the row is gone but the open file still has
// annotations of some kind or state. Either way the filter stays one click away,
// so no filter setting can hide its own control.
func (s PrereviewState) NavCollapsed() bool {
	if !s.navSlot() {
		return false
	}
	if s.NavDismissed {
		return true
	}
	return !s.NavSeen && len(s.NavItems()) == 0 && s.hasAnnotations()
}

// fileCovered: something covers the file view: a full-page view (the views
// closeFullViews closes) or the live site.
func (s PrereviewState) fileCovered() bool {
	return s.ShowAllComments || s.ShowUnderstand || s.ShowLibrary || s.LiveShowing()
}

// noteNav sets NavSeen once the open file has open items. Called wherever items
// arrive: Mount, the watcher's reload (LLMStatusChanged), a new comment, a step.
func (s *PrereviewState) noteNav() {
	if !s.NavSeen && len(s.NavItems()) > 0 {
		s.NavSeen = true
	}
}

// resetNav starts the stepper over for a newly opened file: no cursor, and the
// row stays up for the visit only if this file has open items.
func (s *PrereviewState) resetNav() {
	s.NavAt = nil
	s.NavSeen = false
	s.noteNav()
}

// fileRank is each file's place in the drawer, for ordering across files: files
// the drawer doesn't list sort after it.
func (s PrereviewState) fileRank() func(string) int {
	rank := map[string]int{}
	for i, f := range s.scopedFiles() {
		rank[f.Path] = i
	}
	return func(path string) int {
		if r, ok := rank[path]; ok {
			return r
		}
		return len(rank)
	}
}

// navAnchorPrefix is each kind's prefix in NavAnchor.
var navAnchorPrefix = map[string]string{navComment: "c:", navSuggestion: "sg:", navQuiz: "qz:", navQuestion: "qs:"}

// NavAnchor names the card the stepper last stepped to ("c:<id>", "sg:<id>",
// "qz:<id>" or "qs:<id>"), or "" before the first step. That card carries an
// anchor keyed by NavSteps: the client scrolls an element into view once, so a
// new key per step is what scrolls again when ‹ › land on the same card.
func (s PrereviewState) NavAnchor() string {
	if s.NavAt == nil || s.NavSteps == 0 {
		return ""
	}
	return navAnchorPrefix[s.NavAt.Kind] + s.NavAt.ID
}
