package review

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/livetemplate/prereview/csv"
	"github.com/livetemplate/prereview/gitdiff"
)

func gitIn(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func writeAt(t *testing.T, dir, rel, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, rel)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, rel), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// explainFixture is a git repo with a.go and b.go changed and c.go unchanged, and
// a controller and state over it, as Mount would have them.
func explainFixture(t *testing.T) (*PrereviewController, PrereviewState) {
	t.Helper()
	dir := t.TempDir()
	gitIn(t, dir, "init", "-q", "-b", "main")
	gitIn(t, dir, "config", "user.email", "t@example.com")
	gitIn(t, dir, "config", "user.name", "T")
	gitIn(t, dir, "config", "commit.gpgsign", "false")
	writeAt(t, dir, "a.go", "1\n2\n3\n4\n5\n")
	writeAt(t, dir, "b.go", "x\ny\n")
	writeAt(t, dir, "c.go", "c1\nc2\nc3\n")
	gitIn(t, dir, "add", "-A")
	gitIn(t, dir, "commit", "-q", "-m", "seed")
	writeAt(t, dir, "a.go", "1\n2\n5\n")          // old 5 lines, new 3
	writeAt(t, dir, "b.go", "x\ny\nz\nw\nv\nu\n") // new 6 lines
	files, err := gitdiff.ListFiles(dir, "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	csvPath := filepath.Join(dir, ".prereview", "comments.csv")
	c := &PrereviewController{RepoPath: dir, Base: "HEAD", CSVPath: csvPath, CSVWriter: csv.NewWriter(csvPath)}
	return c, PrereviewState{Files: files, Base: "HEAD", SelectedFile: "a.go", ShowAllFiles: true}
}

func writeExplanations(t *testing.T, c *PrereviewController, exps ...Explanation) {
	t.Helper()
	var b strings.Builder
	for _, e := range exps {
		line, err := json.Marshal(NormalizeExplanation(e))
		if err != nil {
			t.Fatal(err)
		}
		b.Write(line)
		b.WriteByte('\n')
	}
	writeAt(t, filepath.Dir(c.CSVPath), ExplainFileName, b.String())
}

// TestGroundExplain: a step can cite any file in the review, not only the open
// one; a line must exist on that file's side, and a path outside the review is
// never grounded.
func TestGroundExplain(t *testing.T) {
	c, state := explainFixture(t)
	cases := []struct {
		name string
		a    Anchor
		want string
	}{
		{"line in another changed file", Anchor{File: "b.go", FromLine: 3, ToLine: 6}, anchorOK},
		{"past the end of another file", Anchor{File: "b.go", FromLine: 5, ToLine: 7}, anchorUngrounded},
		{"old side of the open file", Anchor{File: "a.go", Side: "old", FromLine: 4, ToLine: 5}, anchorOK},
		{"new side is shorter", Anchor{File: "a.go", FromLine: 4, ToLine: 4}, anchorUngrounded},
		{"whole changed file", Anchor{File: "a.go", Kind: AnchorKindFile}, anchorOK},
		{"unchanged listed file", Anchor{File: "c.go", FromLine: 2, ToLine: 3}, anchorOK},
		{"past the end of an unchanged file", Anchor{File: "c.go", FromLine: 4, ToLine: 4}, anchorUngrounded},
		{"not in the review", Anchor{File: "z.go", Kind: AnchorKindFile}, anchorUngrounded},
	}
	var steps []Step
	for i, tc := range cases {
		steps = append(steps, Step{ID: string(rune('a' + i)), Title: tc.name, Anchors: []Anchor{tc.a}})
	}
	writeExplanations(t, c, Explanation{ID: "e1", Steps: steps})
	c.applyExplain(&state)
	if len(state.Explanations) != 1 {
		t.Fatalf("loaded %d explanations, want 1", len(state.Explanations))
	}
	for i, tc := range cases {
		if got := state.Explanations[0].Steps[i].Anchors[0].Status; got != tc.want {
			t.Errorf("%s: %+v grounded %q, want %q", tc.name, tc.a, got, tc.want)
		}
	}
	// The drawer showing only changed files doesn't change what's citable: an
	// unchanged file is still in the review, one "show all" away.
	state.ShowAllFiles = false
	c.applyExplain(&state)
	if got := state.Explanations[0].Steps[5].Anchors[0].Status; got != anchorOK {
		t.Errorf("unchanged c.go with the changed-only drawer: %q, want ok", got)
	}
}

// TestApplyExplainStale: an explanation keeps the fingerprint it was first seen
// against (on disk, so across relaunches); after an edit to a reviewed file it is
// stale, and a new explanation written after the edit is not.
func TestApplyExplainStale(t *testing.T) {
	c, state := explainFixture(t)
	step := []Step{{Title: "t", Anchors: []Anchor{{File: "a.go", Kind: AnchorKindFile}}}}
	writeExplanations(t, c, Explanation{ID: "e1", Steps: step})
	c.applyExplain(&state)
	if state.Explanations[0].Stale {
		t.Fatal("a just-written explanation is stale")
	}
	idx := c.changedIdx.idx
	c.applyExplain(&state)
	if c.changedIdx.idx != idx {
		t.Error("nothing changed, yet the index was rebuilt")
	}
	// Toggling the drawer is a view change, not a data change.
	state.ShowAllFiles = !state.ShowAllFiles
	c.applyExplain(&state)
	if c.changedIdx.idx != idx {
		t.Error("toggling show-all rebuilt the index")
	}

	writeAt(t, c.RepoPath, "b.go", "edited\n")
	writeExplanations(t, c, Explanation{ID: "e1", Steps: step}, Explanation{ID: "e2", Steps: step})
	relaunch := &PrereviewController{RepoPath: c.RepoPath, Base: c.Base, CSVPath: c.CSVPath}
	relaunch.applyExplain(&state)
	byID := map[string]bool{}
	for _, e := range state.Explanations {
		byID[e.ID] = e.Stale
	}
	if !byID["e1"] || byID["e2"] {
		t.Errorf("stale by id = %v, want e1 stale (written before the edit), e2 not", byID)
	}
}

// The watcher must notice explain.jsonl, or a walkthrough appears only when some
// other agent signal happens to fire.
func TestSignalFingerprintWatchesExplain(t *testing.T) {
	c, _ := explainFixture(t)
	before := c.agentSignalFingerprint()
	writeExplanations(t, c, Explanation{ID: "e1", Steps: []Step{{Title: "t", Anchors: []Anchor{{File: "a.go", Kind: AnchorKindFile}}}}})
	if c.agentSignalFingerprint() == before {
		t.Error("writing explain.jsonl did not move the agent signal fingerprint")
	}
}

// TestLoadExplanations: last write wins and moves to the end (the newest
// explanation is the one the reviewer reads); torn lines are skipped; defaults
// are filled at the read boundary.
func TestLoadExplanations(t *testing.T) {
	path := filepath.Join(t.TempDir(), ExplainFileName)
	lines := []string{
		`{"id":"a","steps":[{"title":"old a","anchors":[{"file":"x.go","from_line":1}]}]}`,
		`{"id":"b","steps":[{"title":"b","anchors":[{"file":"x.go","from_line":2}]}]}`,
		`{"id":"a","steps":[{"title":"new a","anchors":[{"file":"x.go","from_line":3}]}]}`,
		`{"id":"torn","steps":[{"ti`,
		`{"id":"empty","steps":[]}`,
	}
	writeAt(t, filepath.Dir(path), ExplainFileName, strings.Join(lines, "\n")+"\n")
	got := loadExplanations(path)
	if len(got) != 2 || got[0].ID != "b" || got[1].ID != "a" || got[1].Steps[0].Title != "new a" {
		t.Fatalf("got %+v, want [b, a(new)]", got)
	}
	if a := got[1].Steps[0].Anchors[0]; a.Kind != AnchorKindLine || a.Side != "new" || a.ToLine != 3 || got[1].Steps[0].ID != "s1" {
		t.Errorf("read-boundary defaults not filled: step %q anchor %+v", got[1].Steps[0].ID, a)
	}
}

// TestRequestExplain: "Explain this change" queues the walkthrough prompt as an
// explain request (never reviewer feedback), says the scope is the whole change,
// and reads pending until explain.jsonl moves.
func TestRequestExplain(t *testing.T) {
	c, state := explainFixture(t)
	if err := os.MkdirAll(filepath.Dir(c.CSVPath), 0o755); err != nil {
		t.Fatal(err)
	}
	state.ExplainPrompts = LoadExplainPrompts("")
	state.AgentMode = true
	c.applyExplain(&state)
	got, err := c.RequestExplain(state, checksCtx("requestExplain", nil))
	if err != nil {
		t.Fatal(err)
	}
	disk := c.loadCommentsFromDisk()
	last := disk[len(disk)-1]
	if last.Request != csv.RequestExplain || last.File != "a.go" || last.Kind != "file" {
		t.Fatalf("the request isn't an explain request on the open file: %+v", last)
	}
	if !strings.Contains(last.Body, "prereview explain") || !strings.Contains(last.Body, "2 changed file(s) against `HEAD`") {
		t.Errorf("the body must name the command and the whole-change scope:\n%s", last.Body)
	}
	if !got.ExplainPending() {
		t.Error("just requested, but not pending")
	}
	// Pending lives on the request row, so a fresh load (a reload, another tab)
	// still sees it.
	reloaded := got
	reloaded.Comments = c.loadCommentsFromDisk()
	if !reloaded.ExplainPending() {
		t.Error("pending must survive a reload: it is derived from the queued request")
	}
	// `prereview explain` stamps created_at; a walkthrough written after the
	// request ends the wait.
	writeExplanations(t, c, Explanation{ID: "e1", CreatedAt: time.Now().UTC().Add(time.Second).Format(time.RFC3339),
		Steps: []Step{{Title: "t", Anchors: []Anchor{{File: "a.go", Kind: AnchorKindFile}}}}})
	c.applyExplain(&got)
	if got.ExplainPending() {
		t.Error("an explanation arrived, yet the request still reads pending")
	}
}

// The built-in prompt renders in full on the request's card, so it stays short,
// and it keeps the instructions that stop the agent editing or suggesting.
func TestExplainPromptBuiltin(t *testing.T) {
	ps := LoadExplainPrompts("")
	if len(ps) != 1 {
		t.Fatalf("want one built-in walkthrough prompt, got %d", len(ps))
	}
	if n := len(strings.Split(ps[0].Body, "\n")); n > 16 {
		t.Errorf("the built-in prompt is %d lines; keep it under 16 and put detail in the skill", n)
	}
	for _, must := range []string{"prereview explain", "prereview suggest", "Cite\nthe lines"} {
		if !strings.Contains(ps[0].Body, must) {
			t.Errorf("the prompt must mention %q", must)
		}
	}
}

// TestJumpToAnchor: a step's link opens the file it cites, which needn't be the
// open one, and parks the cursor on the cited line of that file's diff.
func TestJumpToAnchor(t *testing.T) {
	c, state := explainFixture(t)
	state.ShowUnderstand = true
	got, err := c.JumpToAnchor(state, checksCtx("jumpToAnchor", map[string]interface{}{"file": "b.go", "side": "new", "line": "4"}))
	if err != nil {
		t.Fatal(err)
	}
	if got.SelectedFile != "b.go" || got.ShowUnderstand {
		t.Errorf("selected %q, page open %v; want b.go with the page closed", got.SelectedFile, got.ShowUnderstand)
	}
	if got.CursorKey != "L0-4" || got.RevealFile != "b.go" {
		t.Errorf("cursor %q reveal %q, want L0-4 on b.go (an added line has old 0)", got.CursorKey, got.RevealFile)
	}
	// A whole-file anchor just opens the file.
	got, err = c.JumpToAnchor(state, checksCtx("jumpToAnchor", map[string]interface{}{"file": "c.go", "side": "new", "line": "0"}))
	if err != nil || got.SelectedFile != "c.go" || got.CursorKey != "" {
		t.Errorf("whole-file jump: err %v, file %q, cursor %q", err, got.SelectedFile, got.CursorKey)
	}
}

// TestUnderstandTabs: the page opens on the tab asked for; otherwise on the
// walkthrough, unless there is none and the file has a quiz.
func TestUnderstandTabs(t *testing.T) {
	c, state := explainFixture(t)
	if state.UnderstandTabOn() == understandTabQuiz {
		t.Error("nothing on the page: the walkthrough tab (with its Explain button) comes first")
	}
	state.Quizzes = []Quiz{{ID: "z", File: "a.go", Questions: []Question{{ID: "q", Kind: QuestionKindFile}}}}
	if state.UnderstandTabOn() != understandTabQuiz {
		t.Error("only a quiz: the page should open on it")
	}
	state.Explanations = []Explanation{{ID: "e"}}
	if state.UnderstandTabOn() == understandTabQuiz {
		t.Error("a walkthrough exists: it comes first")
	}
	open, err := c.ToggleUnderstand(state, checksCtx("toggleUnderstand", map[string]interface{}{"tab": "quiz"}))
	if err != nil || !open.ShowUnderstand || open.UnderstandTabOn() != understandTabQuiz {
		t.Fatalf("Overview opens the quiz tab: err %v, open %v, quiz %v", err, open.ShowUnderstand, open.UnderstandTabOn())
	}
	switched, _ := c.SetUnderstandTab(open, checksCtx("setUnderstandTab", map[string]interface{}{"tab": "walkthrough"}))
	if !switched.ShowUnderstand || switched.UnderstandTabOn() == understandTabQuiz {
		t.Error("the Walkthrough tab must switch to the walkthrough")
	}
	if bogus, _ := c.SetUnderstandTab(open, checksCtx("setUnderstandTab", map[string]interface{}{"tab": "nope"})); bogus.UnderstandTab != "" {
		t.Errorf("an unknown tab must fall back to the default, got %q", bogus.UnderstandTab)
	}
	closed, _ := c.ToggleUnderstand(switched, checksCtx("toggleUnderstand", nil))
	if closed.ShowUnderstand {
		t.Error("z closes the page")
	}
}

// walkFixture: the explain fixture with a grounded three-step walkthrough on
// disk: b.go first, then a step citing nothing the review has, then a.go.
func walkFixture(t *testing.T) (*PrereviewController, PrereviewState) {
	t.Helper()
	c, state := explainFixture(t)
	writeExplanations(t, c, Explanation{ID: "w", Steps: []Step{
		{Title: "b first", Anchors: []Anchor{{File: "b.go", FromLine: 4, ToLine: 6}}},
		{Title: "nowhere", Anchors: []Anchor{{File: "z.go", FromLine: 1}}},
		{Title: "then a", Anchors: []Anchor{{File: "a.go", FromLine: 3}, {File: "c.go", Kind: AnchorKindFile}}},
	}})
	c.applyExplain(&state)
	return c, state
}

// TestWalkthroughSteps: Start lands on the first stop's file and line; › walks
// every grounded anchor in order, stopping (without jumping) on a step that
// cites nothing; the bar hides the "N open" stepper; a replaced walkthrough
// ends the walk.
func TestWalkthroughSteps(t *testing.T) {
	c, state := walkFixture(t)
	// b, nowhere, a, c, then the derived "Not explained" step: a.go's deletion
	// (old lines 3-4) is cited by no step.
	if got := len(walkStopsOf(state.walkSteps())); got != 5 {
		t.Fatalf("stops = %d, want 5 (one per grounded anchor, one for the step citing nothing, one not explained)", got)
	}
	state.ShowUnderstand = true
	s, err := c.StartWalkthrough(state, checksCtx("startWalkthrough", nil))
	if err != nil {
		t.Fatal(err)
	}
	if s.ShowUnderstand || s.SelectedFile != "b.go" || s.CursorKey != "L0-4" {
		t.Fatalf("start: page %v, file %q, cursor %q; want b.go L0-4 with the page closed", s.ShowUnderstand, s.SelectedFile, s.CursorKey)
	}
	if bar := s.WalkBar(); bar == nil || bar.Num != 1 || bar.Total != 4 || bar.HasPrev || !bar.HasNext {
		t.Fatalf("bar at start = %+v", bar)
	}
	if s.ShowNav() {
		t.Error("the step bar takes the stepper's slot: ShowNav must be false while walking")
	}
	next := func(s PrereviewState) PrereviewState {
		t.Helper()
		out, err := c.WalkNext(s, checksCtx("walkNext", nil))
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	s = next(s)
	if bar := s.WalkBar(); bar == nil || bar.Num != 2 || bar.Anchor != "" || s.SelectedFile != "b.go" {
		t.Fatalf("step 2 cites nothing: bar %+v, file %q (must stay put)", bar, s.SelectedFile)
	}
	s = next(s)
	if s.SelectedFile != "a.go" || s.CursorKey != "L5-3" { // new line 3 was old line 5
		t.Fatalf("step 3: file %q cursor %q, want a.go L5-3", s.SelectedFile, s.CursorKey)
	}
	s = next(s)
	if s.SelectedFile != "c.go" || s.CursorKey != "" {
		t.Fatalf("whole-file stop c.go: file %q cursor %q", s.SelectedFile, s.CursorKey)
	}
	s = next(s)
	if bar := s.WalkBar(); bar == nil || bar.Title != "Not explained" || bar.Anchor != "a.go L3-L4 (old)" || bar.HasNext || s.CursorKey != "L3-0" {
		t.Fatalf("last stop is the change no step cites: bar %+v, cursor %q", s.WalkBar(), s.CursorKey)
	}
	if again := next(s); again.WalkStep != s.WalkStep || again.WalkAnchor != s.WalkAnchor {
		t.Error("› on the last stop must stay there")
	}
	// From a step: Walk from here.
	from, _ := c.StartWalkthrough(state, checksCtx("startWalkthrough", map[string]interface{}{"step": "3"}))
	if from.SelectedFile != "a.go" || from.WalkBar().Num != 3 {
		t.Errorf("walk from step 3: file %q bar %+v", from.SelectedFile, from.WalkBar())
	}
	// A new walkthrough (another id) ends the walk.
	s.Explanations = append(s.Explanations, Explanation{ID: "other", Steps: s.Explanations[0].Steps})
	if s.WalkBar() != nil {
		t.Error("a replaced walkthrough must end the walk")
	}
	ended, _ := c.EndWalkthrough(from, checksCtx("endWalkthrough", nil))
	if ended.WalkBar() != nil {
		t.Error("× must put the bar away")
	}
}

// TestStepMarkLines: the open file's step starts are labelled on their rows, and
// those rows survive folding.
func TestStepMarkLines(t *testing.T) {
	c, state := explainFixture(t)
	lines := make([]string, 40)
	for i := range lines {
		lines[i] = fmt.Sprintf("line %d", i+1)
	}
	writeAt(t, c.RepoPath, "a.go", strings.Join(lines, "\n")+"\n")
	writeExplanations(t, c, Explanation{ID: "m", Steps: []Step{
		{Title: "far context", Anchors: []Anchor{{File: "a.go", FromLine: 30}}},
	}})
	files, err := gitdiff.ListFiles(c.RepoPath, "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	state.Files = files
	c.applyExplain(&state)
	d, err := gitdiff.LoadDiff(c.RepoPath, "HEAD", "a.go")
	if err != nil {
		t.Fatal(err)
	}
	state.CurrentDiff = d
	marks := state.StepMarkLines()
	var key string
	for k, v := range marks {
		if v.Label == "Step 1: far context" {
			key = k
		}
	}
	if key == "" {
		t.Fatalf("no marker for the step: %v", marks)
	}
	for _, l := range state.VisibleLines() {
		if lineCursorKey(l) == key {
			return
		}
	}
	t.Errorf("row %s carries a step marker but was folded away", key)
}

// TestDrawerWalkOrder: in walkthrough order a file sorts by the first step that
// cites it, a directory by the earliest step under it, and uncited files last.
func TestDrawerWalkOrder(t *testing.T) {
	s := PrereviewState{
		Files: []gitdiff.FileEntry{
			{Path: "a.go", Status: "M"}, {Path: "docs/z.md", Status: "M"}, {Path: "m.go", Status: "M"}, {Path: "web/b.js", Status: "M"},
		},
		Explanations: []Explanation{{ID: "e", Steps: []Step{
			{Title: "1", Anchors: []Anchor{{File: "m.go"}}},
			{Title: "2", Anchors: []Anchor{{File: "web/b.js"}, {File: "a.go"}}},
		}}},
	}
	names := func() []string {
		var out []string
		for _, n := range s.FileTree() {
			out = append(out, n.Name)
		}
		return out
	}
	if got := strings.Join(names(), ","); got != "docs,web,a.go,m.go" {
		t.Errorf("A–Z order = %s", got)
	}
	s.DrawerWalkOrder = true
	if got := strings.Join(names(), ","); got != "m.go,web,a.go,docs" {
		t.Errorf("walkthrough order = %s, want m.go,web,a.go,docs", got)
	}
}

// The walk's cursor is the stop itself, not an index: when the shown stop's
// anchor stops resolving (after an edit), the walk stays on its step, at the
// step's first remaining stop, instead of drifting onto another step.
func TestWalkCursorSurvivesShiftingStops(t *testing.T) {
	c, state := walkFixture(t)
	s, err := c.StartWalkthrough(state, checksCtx("startWalkthrough", map[string]interface{}{"step": "3"}))
	if err != nil {
		t.Fatal(err)
	}
	s, _ = c.WalkNext(s, checksCtx("walkNext", nil)) // step 3, its second anchor (c.go)
	if s.WalkStep != 2 || s.WalkAnchor != 1 {
		t.Fatalf("cursor = step %d anchor %d, want 2/1", s.WalkStep, s.WalkAnchor)
	}
	s.Explanations[0].Steps[2].Anchors[1].Status = anchorUngrounded
	if bar := s.WalkBar(); bar == nil || bar.Num != 3 || bar.Anchor != "a.go L3" {
		t.Errorf("after c.go's anchor went ungrounded the bar must stay on step 3 at a.go, got %+v", bar)
	}
}

// TestNotExplained: the hunks no grounded anchor covers on their side. A partly
// covered hunk counts as explained; a deletion cited on the new side does not; an
// opaque file needs a whole-file anchor; an ungrounded anchor explains nothing;
// citing a text file whole doesn't explain its hunks.
func TestNotExplained(t *testing.T) {
	idx := &gitdiff.ChangedIndex{Files: map[string]*gitdiff.FileChanges{
		"a.go":     {Hunks: []gitdiff.Hunk{{OldStart: 3, OldCount: 0, NewStart: 3, NewCount: 3}, {OldStart: 9, OldCount: 1, NewStart: 10, NewCount: 1}}, NewLen: 20, OldLen: 18},
		"b.go":     {Hunks: []gitdiff.Hunk{{OldStart: 7, OldCount: 2, NewStart: 6, NewCount: 0}}, NewLen: 10, OldLen: 12},
		"bin.png":  {Opaque: true},
		"logo.png": {Opaque: true},
		"c.go":     {Hunks: []gitdiff.Hunk{{NewStart: 1, NewCount: 2}}, NewLen: 2},
		"d.go":     {Hunks: []gitdiff.Hunk{{NewStart: 5, NewCount: 1}}, NewLen: 9},
	}}
	ok := func(a Anchor) Anchor { normalizeAnchor(&a); a.Status = anchorOK; return a }
	steps := []Step{
		{Anchors: []Anchor{ok(Anchor{File: "a.go", FromLine: 4})}},              // part of a.go's first hunk
		{Anchors: []Anchor{ok(Anchor{File: "b.go", FromLine: 7})}},              // new side: the deletion is old 7-8
		{Anchors: []Anchor{ok(Anchor{File: "logo.png", Kind: AnchorKindFile})}}, // explains the opaque file
		{Anchors: []Anchor{{File: "c.go", FromLine: 1, ToLine: 2, Status: anchorUngrounded}}},
		{Anchors: []Anchor{ok(Anchor{File: "d.go", Kind: AnchorKindFile})}}, // whole text file: not its hunks
	}
	var got []string
	for _, a := range notExplained(idx, steps) {
		got = append(got, a.Label())
	}
	want := []string{"a.go L10", "b.go L7-L8 (old)", "bin.png", "c.go L1-L2", "d.go L5"}
	if strings.Join(got, ", ") != strings.Join(want, ", ") {
		t.Errorf("not explained = %v\nwant %v", got, want)
	}
}

// The derived step joins the walk last, and never writes into the agent's steps.
func TestWalkStepsAppendsNotExplained(t *testing.T) {
	steps := make([]Step, 1, 4) // spare capacity: an unclipped append would write into it
	steps[0] = Step{ID: "s1", Title: "one"}
	s := PrereviewState{Explanations: []Explanation{{ID: "e", Steps: steps}},
		NotExplained: []Anchor{{File: "x.go", Kind: AnchorKindLine, Side: "new", FromLine: 1, ToLine: 1, Status: anchorOK}}}
	ws := s.walkSteps()
	if len(ws) != 2 || !ws[1].Derived || ws[0].Derived || ws[1].Anchors[0].File != "x.go" {
		t.Fatalf("walkSteps = %+v", ws)
	}
	ws[1].Title = "changed"
	if again := s.walkSteps(); again[1].Title != "Not explained" || len(s.Explanations[0].Steps) != 1 {
		t.Error("the derived step leaked into the explanation's own steps")
	}
}

// TestValidateExplanation covers A′'s fields: concerns, risks, impact, diagrams.
// Each bad case names what to fix; the good one uses every field.
func TestValidateExplanation(t *testing.T) {
	// good builds a fresh explanation using every field, so a case's edit never
	// leaks into another.
	good := func() Explanation {
		line := func() []Anchor { return []Anchor{{File: "a.go", FromLine: 1}} }
		return NormalizeExplanation(Explanation{
			Concerns: []Concern{{ID: "retry", Title: "Retry loop"}, {ID: "rename", Title: "Rename", Mechanical: true}},
			Steps: []Step{
				{ID: "s1", Title: "Loop", Anchors: line(), Concern: "retry", Risks: []Risk{{Kind: RiskConcurrency, Note: "shared ctx"}},
					Impact: []ImpactAnchor{{File: "worker.go", FromLine: 88, Contains: "Send(", Note: "the caller"}}},
				{ID: "s2", Title: "Cap", Anchors: line(), Concern: "retry"},
				{ID: "s3", Title: "Rename", Anchors: line(), Concern: "rename"},
				{ID: "s4", Title: "No concern", Anchors: line()},
			},
			Diagrams: []Diagram{{Title: "Flow", Mermaid: "graph TD\n A-->B", Anchors: line()}},
		})
	}
	cases := map[string]struct {
		mutate func(*Explanation)
		want   string // "" = valid
	}{
		"valid":                 {func(*Explanation) {}, ""},
		"unknown concern":       {func(e *Explanation) { e.Steps[3].Concern = "nope" }, `unknown "concern" "nope"`},
		"duplicate concern id":  {func(e *Explanation) { e.Concerns = append(e.Concerns, Concern{ID: "retry", Title: "Again"}) }, "concern 3 (retry): duplicate id"},
		"concern without title": {func(e *Explanation) { e.Concerns[0].Title = "" }, `concern 1 (retry): missing "title"`},
		"split concern":         {func(e *Explanation) { e.Steps[3].Concern = "retry" }, `concern "retry"'s steps must be next to each other`},
		"split by a plain step": {func(e *Explanation) { e.Steps[2].Concern = ""; e.Steps[3].Concern = "rename"; e.Steps[1].Concern = "" }, ""},
		"unknown risk":          {func(e *Explanation) { e.Steps[0].Risks[0].Kind = "spooky" }, `unknown "kind" "spooky"`},
		"risk on mechanical":    {func(e *Explanation) { e.Steps[2].Risks = []Risk{{Kind: RiskSecurity}} }, `mechanical concern "rename" can't carry a risk`},
		"empty diagram":         {func(e *Explanation) { e.Diagrams[0].Mermaid = "  \n" }, `diagram 1 (d1): empty "mermaid"`},
		"duplicate diagram id":  {func(e *Explanation) { e.Diagrams = append(e.Diagrams, Diagram{ID: "d1", Mermaid: "graph TD"}) }, "diagram 2 (d1): duplicate id"},
		"bad diagram anchor":    {func(e *Explanation) { e.Diagrams[0].Anchors = []Anchor{{File: "../x.go", FromLine: 1}} }, "diagram 1 (d1), anchor 1"},
		"impact outside repo":   {func(e *Explanation) { e.Steps[0].Impact[0].File = "../../etc/passwd" }, "step 1 (s1), impact 1"},
		"impact reversed":       {func(e *Explanation) { e.Steps[0].Impact[0].ToLine = 3 }, `"to_line" (3) precedes "from_line" (88)`},
		"impact no line":        {func(e *Explanation) { e.Steps[0].Impact[0].FromLine = 0 }, `needs "from_line" >= 1`},
	}
	for name, tc := range cases {
		e := good()
		tc.mutate(&e)
		err := ValidateExplanation(e)
		if tc.want == "" {
			if err != nil {
				t.Errorf("%s: rejected: %v", name, err)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err %v, want it to contain %q", name, err, tc.want)
		}
	}
}

// TestGroundImpact: impact anchors resolve against any regular file inside the
// repo, listed in the review or not, by line range and the optional contains.
func TestGroundImpact(t *testing.T) {
	c, state := explainFixture(t)
	writeAt(t, c.RepoPath, "lib/worker.go", "package lib\n\nfunc run() {\n\tSend(ctx)\n}\n")
	outside := t.TempDir()
	writeAt(t, outside, "secret.go", "one\ntwo\nthree\nfour\n")
	if err := os.Symlink(filepath.Join(outside, "secret.go"), filepath.Join(c.RepoPath, "link.go")); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		a    ImpactAnchor
		want string
	}{
		{"unlisted in-repo file", ImpactAnchor{File: "lib/worker.go", FromLine: 4}, anchorOK},
		{"contains matches", ImpactAnchor{File: "lib/worker.go", FromLine: 3, ToLine: 4, Contains: "Send(ctx)"}, anchorOK},
		{"contains misses", ImpactAnchor{File: "lib/worker.go", FromLine: 3, Contains: "Send(ctx)"}, anchorUngrounded},
		{"past EOF", ImpactAnchor{File: "lib/worker.go", FromLine: 5, ToLine: 6}, anchorUngrounded},
		{"changed file, working tree", ImpactAnchor{File: "b.go", FromLine: 6, Contains: "u"}, anchorOK},
		{"symlink out of the repo", ImpactAnchor{File: "link.go", FromLine: 1}, anchorUngrounded},
		{"missing file", ImpactAnchor{File: "nope.go", FromLine: 1}, anchorUngrounded},
	}
	var impact []ImpactAnchor
	for _, tc := range cases {
		impact = append(impact, tc.a)
	}
	writeExplanations(t, c, Explanation{ID: "e1", Steps: []Step{{ID: "s1", Title: "t", Anchors: []Anchor{{File: "a.go", Kind: AnchorKindFile}}, Impact: impact}},
		Diagrams: []Diagram{{Mermaid: "graph TD", Anchors: []Anchor{{File: "b.go", FromLine: 3}, {File: "b.go", FromLine: 40}}}}})
	c.applyExplain(&state)
	got := state.Explanations[0].Steps[0].Impact
	for i, tc := range cases {
		if got[i].Status != tc.want {
			t.Errorf("%s: %+v grounded %q, want %q", tc.name, tc.a, got[i].Status, tc.want)
		}
	}
	// Diagram anchors ground like step anchors.
	d := state.Explanations[0].Diagrams[0].Anchors
	if d[0].Status != anchorOK || d[1].Status != anchorUngrounded {
		t.Errorf("diagram anchors grounded %q, %q; want ok, ungrounded", d[0].Status, d[1].Status)
	}
}

// TestNotExplainedIgnoresImpactAndDiagrams: citing a hunk's lines from impact or
// a diagram never explains it; only a step's anchors do.
func TestNotExplainedIgnoresImpactAndDiagrams(t *testing.T) {
	c, state := explainFixture(t)
	writeExplanations(t, c, Explanation{ID: "e1",
		Steps:    []Step{{ID: "s1", Title: "t", Anchors: []Anchor{{File: "a.go", Side: "old", FromLine: 3, ToLine: 4}}, Impact: []ImpactAnchor{{File: "b.go", FromLine: 3, ToLine: 6}}}},
		Diagrams: []Diagram{{Mermaid: "graph TD", Anchors: []Anchor{{File: "b.go", FromLine: 3, ToLine: 6}}}}})
	c.applyExplain(&state)
	var got []string
	for _, a := range state.NotExplained {
		got = append(got, a.Label())
	}
	if want := "b.go L3-L6"; strings.Join(got, ", ") != want {
		t.Errorf("not explained = %v, want [%s]", got, want)
	}
}

// TestWalkStepsConcernsAndImpact: a concern's heading sits on its run's first
// step and counts the run; an impact anchor is a link, unless it doesn't resolve
// or a single-file review doesn't hold its file.
func TestWalkStepsConcernsAndImpact(t *testing.T) {
	ok := []Anchor{{File: "a.go", Kind: AnchorKindLine, Side: "new", FromLine: 1, ToLine: 1, Status: anchorOK}}
	state := PrereviewState{ShowUnderstand: true, UnderstandTab: understandTabWalkthrough, Explanations: []Explanation{{
		ID:       "e",
		Concerns: []Concern{{ID: "c1", Title: "Retry"}, {ID: "c2", Title: "Rename", Mechanical: true}},
		Steps: []Step{
			{ID: "s1", Title: "a", Anchors: ok, Concern: "c1", Impact: []ImpactAnchor{
				{File: "a.go", FromLine: 3, ToLine: 3, Status: anchorOK},
				{File: "w.go", FromLine: 8, ToLine: 8, Status: anchorOK},
				{File: "a.go", FromLine: 99, ToLine: 99, Status: anchorUngrounded},
			}},
			{ID: "s2", Title: "b", Anchors: ok, Concern: "c1"},
			{ID: "s3", Title: "c", Anchors: ok, Concern: "c2"},
			{ID: "s4", Title: "d", Anchors: ok},
		},
	}}}
	steps := state.WalkSteps()
	heads := []string{}
	for _, s := range steps {
		if s.Concern != nil {
			heads = append(heads, fmt.Sprintf("%d:%s×%d mech=%v", s.Num, s.Concern.Title, s.Concern.Steps, s.Concern.Mechanical))
		}
	}
	if got, want := strings.Join(heads, " "), "1:Retry×2 mech=false 3:Rename×1 mech=true"; got != want {
		t.Errorf("concern heads = %q, want %q", got, want)
	}
	if steps[3].InConcern || !steps[1].InConcern {
		t.Errorf("InConcern: step 2 %v (want true), step 4 %v (want false)", steps[1].InConcern, steps[3].InConcern)
	}
	links := func() []bool {
		var out []bool
		for _, im := range state.WalkSteps()[0].Impact {
			out = append(out, im.Linkable)
		}
		return out
	}
	if got := fmt.Sprint(links()); got != "[true true false]" {
		t.Errorf("linkable = %s, want [true true false] (the ungrounded one is a warning)", got)
	}
	state.SingleFile = "a.go"
	if got := fmt.Sprint(links()); got != "[true false false]" {
		t.Errorf("single-file linkable = %s, want [true false false] (w.go is outside the review)", got)
	}
}

// TestMechanicalHunks: a hunk folds when every anchor covering it belongs to a
// mechanical concern; a hunk a non-mechanical step also cites shows; one no step
// cites never folds; and nothing folds once the walkthrough is stale. In the
// diff view the fold is one "mech" row, a tap or a jump opens it, and the pref
// turns every fold off.
func TestMechanicalHunks(t *testing.T) {
	c, state := explainFixture(t)
	writeExplanations(t, c, Explanation{ID: "e1",
		Concerns: []Concern{{ID: "m", Title: "Rename", Mechanical: true}, {ID: "r", Title: "Retry"}},
		Steps: []Step{
			{ID: "s1", Title: "drop the old lines", Concern: "m", Anchors: []Anchor{{File: "a.go", Side: "old", FromLine: 3, ToLine: 4}}},
			{ID: "s2", Title: "rename in b", Concern: "m", Anchors: []Anchor{{File: "b.go", FromLine: 3, ToLine: 4}}},
			{ID: "s3", Title: "retry in b", Concern: "r", Anchors: []Anchor{{File: "b.go", FromLine: 6}}},
		}})
	c.applyExplain(&state)
	folds := func() string {
		var out []string
		for _, p := range slices.Sorted(maps.Keys(state.Mechanical)) {
			for _, m := range state.Mechanical[p] {
				out = append(out, p+" "+m.Key+" "+m.Concern)
			}
		}
		return strings.Join(out, ", ")
	}
	if got, want := folds(), "a.go H3-2 m"; got != want {
		t.Fatalf("mechanical = %q, want %q (b.go's hunk is also cited by a retry step)", got, want)
	}

	// In the diff: a.go's deleted rows fold into one row.
	d, err := gitdiff.LoadDiff(c.RepoPath, "HEAD", "a.go")
	if err != nil {
		t.Fatal(err)
	}
	state.CurrentDiff = d
	mechRows := func() []string {
		var out []string
		for _, l := range state.VisibleLines() {
			if l.Kind == "mech" {
				out = append(out, l.Content+"@"+l.Group)
			}
		}
		return out
	}
	// Old line 3 carries step 1's marker, a pinned row, so it stays and the fold
	// holds the one line after it (as the mockup's marker-then-fold).
	if got := mechRows(); fmt.Sprint(got) != "[1@H3-2]" {
		t.Fatalf("a.go mech rows = %v, want [1@H3-2]", got)
	}
	if got := state.MechTitles()["H3-2"]; got != "Rename" {
		t.Errorf("fold title = %q, want Rename", got)
	}
	state.UnfoldMechanical = true
	if got := mechRows(); len(got) != 0 {
		t.Errorf("with folds off: %v, want none", got)
	}
	state.UnfoldMechanical = false
	revealed, err := c.RevealMechanical(state, checksCtx("revealMechanical", map[string]interface{}{"hunk": "H3-2"}))
	if err != nil {
		t.Fatal(err)
	}
	state = revealed
	if got := mechRows(); len(got) != 0 {
		t.Errorf("after a tap: %v, want the fold open", got)
	}
	state.MechRevealed = nil
	jumped, err := c.jumpToLine(state, "a.go", "old", 4)
	if err != nil {
		t.Fatal(err)
	}
	jumped.RevealFile = "" // the whole-file reveal ends; the fold must stay open
	state = jumped
	if got := mechRows(); len(got) != 0 {
		t.Errorf("after a jump into the fold: %v, want it open", got)
	}

	// Uncited hunks never fold: only a.go is cited now.
	writeExplanations(t, c, Explanation{ID: "e2",
		Concerns: []Concern{{ID: "m", Title: "Rename", Mechanical: true}},
		Steps:    []Step{{ID: "s1", Title: "t", Concern: "m", Anchors: []Anchor{{File: "a.go", Side: "old", FromLine: 3}}}}})
	c.applyExplain(&state)
	if got := folds(); got != "a.go H3-2 m" {
		t.Errorf("mechanical = %q, want only a.go's cited hunk", got)
	}

	// Stale: an edit after the walkthrough was first seen folds nothing.
	writeAt(t, c.RepoPath, "a.go", "1\n2\n5\nnew\n")
	c.applyExplain(&state)
	if !state.CurrentExplanation().Stale || state.Mechanical != nil {
		t.Errorf("stale=%v mechanical=%v, want stale and no folds", state.CurrentExplanation().Stale, state.Mechanical)
	}
}

// TestSearchJumpOpensMechanicalFold: a search hit inside a mechanical fold opens
// it, so the line stays readable once the jump's whole-file reveal ends.
func TestSearchJumpOpensMechanicalFold(t *testing.T) {
	c, state := explainFixture(t)
	writeExplanations(t, c, Explanation{ID: "e1",
		Concerns: []Concern{{ID: "m", Title: "Rename", Mechanical: true}},
		Steps:    []Step{{ID: "s1", Title: "t", Concern: "m", Anchors: []Anchor{{File: "b.go", FromLine: 3, ToLine: 6}}}}})
	c.applyExplain(&state)
	got, err := c.JumpToSearchResult(state, checksCtx("jumpToSearchResult", map[string]interface{}{"file": "b.go", "old": "0", "new": "5"}))
	if err != nil {
		t.Fatal(err)
	}
	if !got.MechRevealed[mechRevealKey("b.go", "H2-3")] {
		t.Errorf("the hit's fold stayed shut: revealed %v, mechanical %v", got.MechRevealed, got.Mechanical)
	}
}

// TestGroundQuizzesAcrossFiles (#115 A′5): quiz questions ground against the
// change index like walkthrough anchors, both ends of the range, in any file of
// the review, open or not.
func TestGroundQuizzesAcrossFiles(t *testing.T) {
	c, state := explainFixture(t) // a.go open; b.go has 6 new lines
	state.Quizzes = []Quiz{{ID: "w", Questions: []Question{
		{ID: "ok", File: "b.go", Kind: QuestionKindLine, FromLine: 3, ToLine: 6, Side: "new"},
		{ID: "end-past", File: "b.go", Kind: QuestionKindLine, FromLine: 5, ToLine: 9, Side: "new"},
		{ID: "absent", File: "b.go", Kind: QuestionKindFile},
		{ID: "outside", File: "z.go", Kind: QuestionKindLine, FromLine: 1, ToLine: 1, Side: "new"},
	}}}
	c.groundQuizzes(&state, c.lazyCitable(&state))
	want := map[string]string{"ok": quizAnchorOK, "end-past": quizAnchorUngrounded, "absent": quizAnchorAbsent, "outside": quizAnchorUngrounded}
	for _, qu := range state.Quizzes[0].Questions {
		if qu.AnchorStatus != want[qu.ID] {
			t.Errorf("%s: %q, want %q", qu.ID, qu.AnchorStatus, want[qu.ID])
		}
	}
}

// TestViewedByContent (#115 B3): a viewed mark holds while the file's content
// matches what was viewed; an edit makes it "changed since you viewed it"; undoing
// the edit makes it viewed again; the mark survives a relaunch; and the toggle
// clears it.
func TestViewedByContent(t *testing.T) {
	c, state := explainFixture(t)
	toggle := func() {
		t.Helper()
		var err error
		if state, err = c.ToggleViewed(state, checksCtx("toggleViewed", map[string]interface{}{"path": "b.go"})); err != nil {
			t.Fatal(err)
		}
	}
	marks := func() string { return fmt.Sprintf("viewed=%v changed=%v", state.ViewedFiles["b.go"], state.ChangedSinceViewed["b.go"]) }
	toggle()
	if got := marks(); got != "viewed=true changed=false" {
		t.Fatalf("after marking: %s", got)
	}
	orig, err := os.ReadFile(filepath.Join(c.RepoPath, "b.go"))
	if err != nil {
		t.Fatal(err)
	}
	writeAt(t, c.RepoPath, "b.go", string(orig)+"t\n")
	c.applyViewed(&state)
	if got := marks(); got != "viewed=false changed=true" {
		t.Errorf("after an edit: %s", got)
	}
	writeAt(t, c.RepoPath, "b.go", string(orig))
	c.applyViewed(&state)
	if got := marks(); got != "viewed=true changed=false" {
		t.Errorf("after undoing the edit: %s", got)
	}
	relaunched := &PrereviewController{RepoPath: c.RepoPath, CSVPath: c.CSVPath}
	fresh := PrereviewState{}
	relaunched.applyViewed(&fresh)
	if !fresh.ViewedFiles["b.go"] {
		t.Errorf("a relaunch lost the mark: %+v", fresh.ViewedFiles)
	}
	toggle()
	if got := marks(); got != "viewed=false changed=false" {
		t.Errorf("after clearing: %s", got)
	}
}

// TestSinceLook (#115 B4): the first look at a file records it with no notice;
// after an edit, the next look marks exactly the lines added since and says how
// many; a reconnect (same session) keeps that; Dismiss clears it; and what the
// file showed at each look is kept as a blob.
func TestSinceLook(t *testing.T) {
	c, state := explainFixture(t)
	vs, err := NewVersionStore(VersionsDir(c.CSVPath))
	if err != nil {
		t.Fatal(err)
	}
	c.Versions = vs
	state.SelectedFile = "b.go" // x y z w v u
	c.recordLook(&state)
	if n := state.SinceLookNotice(); n != nil {
		t.Fatalf("a first look must not show a notice: %+v", n)
	}
	first := loadFileMarks(c.lastLookPath(""))["b.go"]
	if _, err := vs.Blob(first.SHA); err != nil {
		t.Fatalf("the first look's content wasn't kept: %v", err)
	}

	writeAt(t, c.RepoPath, "b.go", "x\ny\nNEW\nz\nw\nv\nU2\n") // line 3 added, u -> U2 (line 7)
	d, err := gitdiff.LoadDiff(c.RepoPath, "HEAD", "b.go")
	if err != nil {
		t.Fatal(err)
	}
	state.CurrentDiff = d
	c.recordLook(&state)
	notice := state.SinceLookNotice()
	if notice == nil || !strings.HasPrefix(notice.Label, "2 lines changed since you last looked at ") {
		t.Fatalf("after an edit: notice %+v", notice)
	}
	var railed []string
	for k, m := range state.RowMarks() {
		if m.Since {
			railed = append(railed, k)
		}
	}
	slices.Sort(railed)
	if got := strings.Join(railed, " "); got != "L0-3 L0-7" {
		t.Errorf("railed rows = %q, want the two lines added since: L0-3 L0-7", got)
	}

	c.recordLook(&state) // a reconnect: same content, same session
	if state.SinceLookNotice() == nil {
		t.Error("a reconnect must keep the notice")
	}
	if state, err = c.DismissSinceLook(state, checksCtx("dismissSinceLook", nil)); err != nil {
		t.Fatal(err)
	}
	if n := state.SinceLookNotice(); n != nil {
		t.Errorf("Dismiss must clear the notice: %+v", n)
	}
}
