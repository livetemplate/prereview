package review

import (
	"strings"
	"testing"

	"github.com/livetemplate/prereview/gitdiff"
)

// navFixture is two files, in drawer order b.go then a.go, holding one of each kind.
func navFixture() PrereviewState {
	return PrereviewState{
		SelectedFile: "b.go",
		Files:        []gitdiff.FileEntry{{Path: "b.go", Status: "M"}, {Path: "a.go", Status: "M"}},
		Comments: []Comment{
			{ID: "c-a9", File: "a.go", ToLine: 9},
			{ID: "c-b5", File: "b.go", ToLine: 5},
			{ID: "c-bfile", File: "b.go", Kind: "file"},
			{ID: "c-done", File: "b.go", ToLine: 1, Resolved: true},
			{ID: "c-req", File: "b.go", Kind: "file", Request: "judge"},
		},
		Suggestions: []Suggestion{
			{ID: "s-b5", File: "b.go", ToLine: 5, ProposedText: "x"},
			{ID: "s-a2", File: "a.go", ToLine: 2, ProposedText: "y"},
		},
		Quizzes: []Quiz{{ID: "z", File: "a.go", Questions: []Question{
			{ID: "q-a4", Kind: QuestionKindLine, FromLine: 4, ToLine: 4, Options: []string{"x", "y"}},
		}}},
	}
}

// decide records a verdict the way the store does: pinned to the suggestion's content.
func decide(st *PrereviewState, id, verdict string) {
	for _, sg := range st.Suggestions {
		if sg.ID == id {
			st.Decisions = append(st.Decisions, SuggestionDecision{SuggestionID: id, Verdict: verdict, Fingerprint: suggestionFingerprint(sg)})
		}
	}
}

func navIDs(items []NavItem) string {
	var ids []string
	for _, it := range items {
		ids = append(ids, it.Pos.ID)
	}
	return strings.Join(ids, " ")
}

// The stepper counts the open file only. In it: the head first, then by line, then
// comment before suggestion before question. Resolved comments and requests to the
// agent (Run judges, Quiz me) aren't stops.
func TestNavItems_OpenFileInDocumentOrder(t *testing.T) {
	st := navFixture()
	if got, want := navIDs(st.NavItems()), "c-bfile c-b5 s-b5"; got != want {
		t.Errorf("b.go order = %q, want %q", got, want)
	}
	st.SelectedFile = "a.go"
	if got, want := navIDs(st.NavItems()), "s-a2 q-a4 c-a9"; got != want {
		t.Errorf("a.go order = %q, want %q", got, want)
	}
}

// Decided, applied and hidden suggestions are the agent's or set aside, not the
// reviewer's open work; turning Suggestions off in the file's filter drops them.
func TestNavItems_SuggestionsLeaveWhenDecidedOrHidden(t *testing.T) {
	st := navFixture()
	decide(&st, "s-b5", verdictAccept)
	if got := navIDs(st.NavItems()); strings.Contains(got, "s-") {
		t.Errorf("a decided suggestion should be gone, got %q", got)
	}
	st = navFixture()
	st.Hidden = []HiddenSuggestion{NewHidden(st.Suggestions[0])}
	if got := navIDs(st.NavItems()); strings.Contains(got, "s-") {
		t.Errorf("a hidden suggestion should be gone, got %q", got)
	}
	st = navFixture()
	st.setAnnFilter("b.go", AnnFilter{Off: []string{navSuggestion}})
	if got := navIDs(st.NavItems()); strings.Contains(got, "s-") {
		t.Errorf("Suggestions off in b.go: got %q", got)
	}
}

// Each file keeps its own filter: Suggestions off in b.go leaves a.go's
// suggestion a stop when a.go is open, and None drops every stop in that file
// while the row (or its chip) stays.
func TestNavItems_EachFilesOwnFilter(t *testing.T) {
	st := navFixture()
	st.setAnnFilter("b.go", AnnFilter{Off: []string{navSuggestion}})
	st.SelectedFile = "a.go"
	if got := navIDs(st.NavItems()); !strings.Contains(got, "s-a2") {
		t.Errorf("a.go's suggestion should still be a stop: %q", got)
	}
	st = navFixture()
	st.setAnnFilter("b.go", AnnFilter{Show: annShowNone})
	if got := navIDs(st.NavItems()); got != "" {
		t.Errorf("None on b.go should drop its stops, got %q", got)
	}
	if !st.ShowNav() && !st.NavCollapsed() {
		t.Error("the row or its chip must stay while the file has annotations, whatever its filter")
	}
}

// The cursor is a position: once the current item is decided and drops out, next
// continues after it, not from item 1, and the label stops claiming a place.
func TestNavStep_ContinuesAfterTheCurrentItemLeaves(t *testing.T) {
	st := navFixture()
	items := st.NavItems()
	st.NavAt = &items[1].Pos // c-b5
	if got := st.NavLabel(); got != "2 / 3 open" {
		t.Errorf("label on c-b5 = %q", got)
	}
	st.Comments[1].Resolved = true // c-b5
	if got := st.NavLabel(); got != "2 open" {
		t.Errorf("label after c-b5 left = %q, want \"2 open\"", got)
	}
	if next := st.navStep(+1); next == nil || next.Pos.ID != "s-b5" {
		t.Errorf("next after resolving c-b5 = %+v, want s-b5", next)
	}
	if prev := st.navStep(-1); prev == nil || prev.Pos.ID != "c-bfile" {
		t.Errorf("prev after resolving c-b5 = %v, want c-bfile", prev)
	}
}

// Opening another file starts the stepper over: no cursor carried from the last
// file, and the row stays for the visit only when this file has open items.
func TestOpenFile_ResetsTheStepper(t *testing.T) {
	c := &PrereviewController{}
	st := navFixture()
	items := st.NavItems()
	st.NavAt, st.NavSeen = &items[0].Pos, true
	c.openFile(&st, "a.go", nil)
	if st.NavAt != nil || !st.NavSeen {
		t.Errorf("a.go has open items: NavAt=%v NavSeen=%v, want nil, true", st.NavAt, st.NavSeen)
	}
	if got := st.NavLabel(); got != "3 open" {
		t.Errorf("label in a.go = %q, want \"3 open\"", got)
	}
	st.Files = append(st.Files, gitdiff.FileEntry{Path: "clean.go", Status: "M"})
	c.openFile(&st, "clean.go", nil)
	if st.NavSeen {
		t.Error("a file with nothing open set NavSeen")
	}
	// Its row stays while other files have open items, so › can carry on.
	if !st.ShowNav() || st.NavNextFile() != "b.go" {
		t.Errorf("clean.go: ShowNav=%v next %q, want the row and b.go", st.ShowNav(), st.NavNextFile())
	}
	st.Comments = nil
	st.Suggestions = nil
	st.Quizzes = nil
	if st.ShowNav() {
		t.Error("nothing open anywhere shows no row")
	}
}

// Past the open file's last item, › opens the next file with open items, in
// drawer order, at its first item, and ‹ at the first item opens the previous
// file at its last. The bar names the next file only at the edge. With one
// file open, the stepper wraps within it.
func TestNavStep_CarriesOnAcrossFiles(t *testing.T) {
	st := navFixture() // b.go: c-bfile c-b5 s-b5; a.go: s-a2 q-a4 c-a9
	items := st.NavItems()
	st.NavAt = &items[1].Pos
	if f := st.NavNextFile(); f != "" {
		t.Errorf("mid-file names a next file: %q", f)
	}
	st.NavAt = &items[2].Pos
	if f := st.NavNextFile(); f != "a.go" || st.NavNextName() != "a.go" {
		t.Errorf("at b.go's last item the next file is %q", f)
	}
	if next := st.navStep(+1); next == nil || next.File != "a.go" || next.Pos.ID != "s-a2" {
		t.Errorf("› past b.go's last = %+v, want a.go's s-a2", next)
	}
	st.NavAt = &items[0].Pos
	if prev := st.navStep(-1); prev == nil || prev.Pos.ID != "c-a9" {
		t.Errorf("‹ before b.go's first = %+v, want a.go's c-a9 (wrapping back)", prev)
	}

	// From a.go's last item, › wraps to b.go, the first file in the drawer.
	st.SelectedFile, st.NavAt = "a.go", nil
	a := st.NavItems()
	st.NavAt = &a[2].Pos
	if next := st.navStep(+1); next == nil || next.Pos.ID != "c-bfile" {
		t.Errorf("› past a.go's last = %+v, want b.go's c-bfile", next)
	}

	// Nothing open in a.go: the stepper wraps within b.go.
	st = navFixture()
	st.Comments[0].Resolved = true
	st.Suggestions = st.Suggestions[:1]
	st.Quizzes = nil
	items = st.NavItems()
	st.NavAt = &items[len(items)-1].Pos
	if next := st.navStep(+1); next == nil || next.Pos.ID != "c-bfile" || st.NavNextFile() != "" {
		t.Errorf("one file open: › = %+v, next file %q", next, st.NavNextFile())
	}
}

// Stepping to an item opens the row the reviewer had collapsed, so the scroll lands
// on a visible card; other rows keep their state.
func TestRevealItem_OpensItsCollapsedRow(t *testing.T) {
	st := navFixture()
	st.ToggledRows = map[string]string{"5-old": "open", "5-new": "open", "9-new": "open", FileHeadRowKey: "open"}
	revealItem(&st, NavItem{Pos: NavPos{Body: true, Line: 5, Kind: navComment, ID: "c-b5"}})
	if _, ok := st.ToggledRows["5-new"]; ok {
		t.Error("row 5 should be opened")
	}
	if _, ok := st.ToggledRows["9-new"]; !ok {
		t.Error("row 9 isn't the target and should stay collapsed")
	}
	revealItem(&st, NavItem{Pos: NavPos{Kind: navComment, ID: "c-bfile"}})
	if _, ok := st.ToggledRows[FileHeadRowKey]; ok {
		t.Error("a head item should open the file-head group")
	}
}
