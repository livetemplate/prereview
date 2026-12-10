package review

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/livetemplate/prereview/internal/library"
)

// fixedTS is a deterministic timestamp for stream tests.
var fixedTS = time.Date(2026, 6, 17, 9, 30, 0, 0, time.UTC)

// decodeEvents splits JSONL output into decoded streamEvents.
func decodeEvents(t *testing.T, b []byte) []StreamEvent {
	t.Helper()
	var evs []StreamEvent
	for line := range bytes.SplitSeq(bytes.TrimSpace(b), []byte("\n")) {
		if len(line) == 0 {
			continue
		}
		var ev StreamEvent
		if err := json.Unmarshal(line, &ev); err != nil {
			t.Fatalf("decode event line %q: %v", line, err)
		}
		evs = append(evs, ev)
	}
	return evs
}

func TestEventStream_SeqMonotonicAndDualSink(t *testing.T) {
	var out bytes.Buffer
	file := filepath.Join(t.TempDir(), "events.jsonl")
	es := NewEventStream(&out, file)

	if err := es.EmitReady("/repo", "/repo/.prereview/comments.csv", false, false, fixedTS); err != nil {
		t.Fatalf("EmitReady: %v", err)
	}
	if err := es.EmitSnapshot(nil, nil, nil, nil, nil, nil, nil, nil, false, fixedTS); err != nil {
		t.Fatalf("EmitSnapshot: %v", err)
	}
	if err := es.EmitEnd(fixedTS, false); err != nil {
		t.Fatalf("EmitEnd: %v", err)
	}

	// Both sinks must hold byte-identical output.
	fileBytes, err := os.ReadFile(file)
	if err != nil {
		t.Fatalf("read events file: %v", err)
	}
	if !bytes.Equal(out.Bytes(), fileBytes) {
		t.Fatalf("stdout and events.jsonl differ:\n stdout=%q\n file=%q", out.Bytes(), fileBytes)
	}

	evs := decodeEvents(t, out.Bytes())
	if len(evs) != 3 {
		t.Fatalf("want 3 events, got %d", len(evs))
	}
	wantTypes := []string{"ready", "snapshot", "end"}
	for i, ev := range evs {
		if ev.Event != wantTypes[i] {
			t.Errorf("event %d: want type %q, got %q", i, wantTypes[i], ev.Event)
		}
		if ev.Seq != i { // ready=0, snapshot=1, end=2
			t.Errorf("event %d (%s): want seq %d, got %d", i, ev.Event, i, ev.Seq)
		}
		if ev.Ts != fixedTS.Format(time.RFC3339) {
			t.Errorf("event %d (%s): want ts %q, got %q", i, ev.Event, fixedTS.Format(time.RFC3339), ev.Ts)
		}
	}
}

// TestEmitReady_SkillUpdatedField pins the drift signal: a launch that refreshed
// the installed skill sets skill_updated on the ready event (so the agent knows
// its loaded skill is stale), and the steady state omits it.
func TestEmitReady_SkillUpdatedField(t *testing.T) {
	var out bytes.Buffer
	if err := NewEventStream(&out, "").EmitReady("/r", "/r/c.csv", false, true, fixedTS); err != nil {
		t.Fatalf("EmitReady: %v", err)
	}
	if !strings.Contains(out.String(), `"skill_updated":true`) {
		t.Errorf("ready must carry skill_updated:true after a skill refresh; got %s", out.String())
	}

	out.Reset()
	if err := NewEventStream(&out, "").EmitReady("/r", "/r/c.csv", false, false, fixedTS); err != nil {
		t.Fatalf("EmitReady: %v", err)
	}
	if strings.Contains(out.String(), "skill_updated") {
		t.Errorf("ready must omit skill_updated when the skill is current; got %s", out.String())
	}
}

// TestEventStream_CommentsKeyPresence pins the contract: a snapshot ALWAYS
// carries the comments key (an empty `[]` when nothing is actionable, never
// absent), while ready/end omit it entirely.
func TestEventStream_CommentsKeyPresence(t *testing.T) {
	var out bytes.Buffer
	es := NewEventStream(&out, "")
	if err := es.EmitReady("/r", "/r/c.csv", false, false, fixedTS); err != nil {
		t.Fatalf("ready: %v", err)
	}
	if err := es.EmitSnapshot(nil, nil, nil, nil, nil, nil, nil, nil, false, fixedTS); err != nil { // no actionable comments
		t.Fatalf("handoff: %v", err)
	}
	if err := es.EmitEnd(fixedTS, false); err != nil {
		t.Fatalf("end: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if n := len(lines); n != 3 {
		t.Fatalf("want 3 lines, got %d", n)
	}
	if strings.Contains(lines[0], "comments") {
		t.Errorf("ready should omit comments: %s", lines[0])
	}
	if !strings.Contains(lines[1], `"comments":[]`) {
		t.Errorf("empty handoff must carry comments:[] (not absent): %s", lines[1])
	}
	// Same contract for the suggestions key (issue #98).
	if !strings.Contains(lines[1], `"suggestions":[]`) {
		t.Errorf("empty handoff must carry suggestions:[] (not absent): %s", lines[1])
	}
	if strings.Contains(lines[2], "comments") || strings.Contains(lines[2], "suggestions") {
		t.Errorf("end should omit comments/suggestions: %s", lines[2])
	}
}

// TestActionableDecisions_FiltersAndMaps pins the snapshot decision payload: only
// fingerprint-matched, non-outdated decided suggestions ship, carrying the
// verdict + note joined with the suggestion's content/location.
func TestActionableDecisions_FiltersAndMaps(t *testing.T) {
	sgOK := Suggestion{ID: "ok", File: "a.md", FromLine: 3, ToLine: 3, Side: "new",
		OriginalText: "old", ProposedText: "new", AnchorStatus: anchorOK}
	// A moved suggestion IS emitted (unlike outdated) — its lines were already
	// re-anchored to follow the content, so from_line/to_line are trustworthy.
	sgMoved := Suggestion{ID: "moved", File: "a.md", FromLine: 9, ToLine: 9, Side: "new",
		OriginalText: "shifted", ProposedText: "SHIFTED", AnchorStatus: anchorMoved}
	sgOutdated := Suggestion{ID: "stale", File: "a.md", OriginalText: "gone", ProposedText: "x",
		AnchorStatus: anchorOutdated}
	sgUndecided := Suggestion{ID: "none", File: "a.md", OriginalText: "p", ProposedText: "q"}
	st := PrereviewState{
		Suggestions: []Suggestion{sgOK, sgMoved, sgOutdated, sgUndecided},
		Decisions: []SuggestionDecision{
			{SuggestionID: "ok", Verdict: verdictAccept, Fingerprint: suggestionFingerprint(sgOK)},
			{SuggestionID: "moved", Verdict: verdictAccept, Fingerprint: suggestionFingerprint(sgMoved)},
			{SuggestionID: "stale", Verdict: verdictReject, Fingerprint: suggestionFingerprint(sgOutdated)},
			// "none" has no decision.
		},
	}
	got := actionableDecisions(st.Suggestions, st.DecisionsBySuggestion(), nil, nil)
	byID := map[string]StreamDecision{}
	for _, d := range got {
		byID[d.ID] = d
	}
	if len(got) != 2 || byID["stale"].ID != "" || byID["none"].ID != "" {
		t.Fatalf("want only the ok+moved decided suggestions, got %d: %+v", len(got), got)
	}
	if d := byID["ok"]; d.Verdict != verdictAccept || d.Original != "old" || d.Proposed != "new" || d.File != "a.md" || d.FromLine != 3 || d.AnchorStatus != anchorOK {
		t.Errorf("mapped ok decision wrong: %+v", d)
	}
	// The moved suggestion ships with its re-anchored line + moved status.
	if d := byID["moved"]; d.AnchorStatus != anchorMoved || d.FromLine != 9 {
		t.Errorf("moved suggestion should ship with re-anchored lines + moved status: %+v", d)
	}
}

func TestEventStream_AppendOnly(t *testing.T) {
	file := filepath.Join(t.TempDir(), "events.jsonl")

	// First session writes one event.
	es1 := NewEventStream(&bytes.Buffer{}, file)
	if err := es1.EmitEnd(fixedTS, false); err != nil {
		t.Fatalf("first emit: %v", err)
	}
	// A second emitter pointed at the same file must append, not truncate.
	es2 := NewEventStream(&bytes.Buffer{}, file)
	if err := es2.EmitEnd(fixedTS, false); err != nil {
		t.Fatalf("second emit: %v", err)
	}

	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatalf("read events file: %v", err)
	}
	if got := len(decodeEvents(t, b)); got != 2 {
		t.Fatalf("append-only: want 2 lines in file, got %d", got)
	}
}

func TestToStreamComment_OmitsAnchorNestsArea(t *testing.T) {
	region := Comment{
		ID:   "01REGION",
		Kind: commentKindRegion,
		URL:  "/pricing",
		Area: Area{X: 0.1, Y: 0.2, W: 0.3, H: 0.1},
		Anchor: CommentAnchor{
			Text:   "secret fingerprint that must not leak",
			Before: []string{"a"},
		},
		AnchorStatus: "",
		Created:      fixedTS,
	}
	b, err := json.Marshal(toStreamComment(region))
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	js := string(b)
	if strings.Contains(js, `"anchor":`) || strings.Contains(js, "secret fingerprint") {
		t.Errorf("stream comment leaked the anchor fingerprint: %s", js)
	}
	if strings.Contains(js, "resolved") {
		t.Errorf("stream comment should not carry resolved: %s", js)
	}
	// area must be a nested object with the rectangle.
	var sc struct {
		Area *Area `json:"area"`
	}
	if err := json.Unmarshal(b, &sc); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if sc.Area == nil || sc.Area.W != 0.3 {
		t.Errorf("area not nested as object: %s", js)
	}

	// A line comment has no rectangle → area must serialize as null.
	line := Comment{ID: "01LINE", Kind: commentKindLine, FromLine: 42, ToLine: 42, Side: "new", Created: fixedTS}
	lb, _ := json.Marshal(toStreamComment(line))
	if !strings.Contains(string(lb), `"area":null`) {
		t.Errorf("line comment area should be null, got %s", lb)
	}
	// `request` is only on what prereview queued: a reviewer comment omits it.
	if strings.Contains(string(lb), `"request"`) {
		t.Errorf("a reviewer comment carries request: %s", lb)
	}
	asked := Comment{ID: "01REQ", Kind: commentKindFile, Body: "Judge `a.md` against 1 rubric(s).", Request: "judge", Created: fixedTS}
	if ab, _ := json.Marshal(toStreamComment(asked)); !strings.Contains(string(ab), `"request":"judge"`) {
		t.Errorf("a request's snapshot doesn't say so: %s", ab)
	}
}

func TestActionableComments_FiltersResolvedAndOutdated(t *testing.T) {
	comments := []Comment{
		{ID: "keep1", Kind: commentKindLine, FromLine: 1, ToLine: 1, Created: fixedTS},
		{ID: "drop-resolved", Kind: commentKindLine, FromLine: 2, ToLine: 2, Resolved: true, Created: fixedTS},
		{ID: "drop-outdated", Kind: commentKindLine, FromLine: 3, ToLine: 3, AnchorStatus: anchorOutdated, Created: fixedTS},
		{ID: "keep2", Kind: commentKindRegion, URL: "/x", Area: Area{W: 0.5, H: 0.5}, Created: fixedTS},
	}
	got := actionableComments(comments, nil)
	if len(got) != 2 {
		t.Fatalf("want 2 actionable, got %d: %+v", len(got), got)
	}
	ids := map[string]bool{}
	for _, sc := range got {
		ids[sc.ID] = true
	}
	if !ids["keep1"] || !ids["keep2"] {
		t.Errorf("wrong survivors: %+v", ids)
	}
	if ids["drop-resolved"] || ids["drop-outdated"] {
		t.Errorf("resolved/outdated leaked through: %+v", ids)
	}
}

// TestActionableComments_DoneSettles is the #203 half of the stall: `prereview done` has
// to be a terminator. Without Processed in the settled set, a done comment with no thread
// reads as fresh-and-unsettled, so every later snapshot re-hands the agent work it has
// already finished — and on a growing queue it re-chews the front of the backlog forever.
// The #164 reply override must survive intact: a reviewer reply reopens a done item.
func TestActionableComments_DoneSettles(t *testing.T) {
	comments := []Comment{
		{ID: "fresh", Kind: commentKindLine, FromLine: 1, ToLine: 1, Created: fixedTS},
		{ID: "done", Kind: commentKindLine, FromLine: 2, ToLine: 2, Processed: true, Created: fixedTS},
		{ID: "done-replied", Kind: commentKindLine, FromLine: 3, ToLine: 3, Processed: true, Created: fixedTS},
		{ID: "done-answered", Kind: commentKindLine, FromLine: 4, ToLine: 4, Processed: true, Created: fixedTS},
	}
	threads := map[string][]ThreadEntry{
		"done-replied": {{TargetID: "done-replied", Author: AuthorReviewer, Body: "not quite", At: 1}},
		"done-answered": {
			{TargetID: "done-answered", Author: AuthorReviewer, Body: "not quite", At: 1},
			{TargetID: "done-answered", Author: AuthorAgent, Body: "fixed", At: 2},
		},
	}

	ids := map[string]bool{}
	for _, sc := range actionableComments(comments, threads) {
		ids[sc.ID] = true
	}
	if !ids["fresh"] {
		t.Error("a fresh comment must be actionable")
	}
	if ids["done"] {
		t.Error("a done comment with no thread is still being handed to the agent — this is " +
			"the treadmill: every snapshot re-presents work the agent already finished")
	}
	if !ids["done-replied"] {
		t.Error("a reviewer reply must reopen a done comment (#164) — settling on Processed " +
			"must not swallow the override")
	}
	if ids["done-answered"] {
		t.Error("the agent replied last; it is waiting on the reviewer and must not re-act")
	}
}

// TestActionableComments_ReenqueueReturnsWork guards the reviewer's escape hatch: ↺ appends
// a re-enqueue tombstone, which must out-vote the processed mark and put the comment back
// in front of the agent. Settling on Processed is only safe because this path exists.
func TestActionableComments_ReenqueueReturnsWork(t *testing.T) {
	dir := t.TempDir()
	csvPath := filepath.Join(dir, CommentsFileName)
	write := func(name, id string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(`{"id":"`+id+`"}`+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(ProcessedFileName, "c1")

	comments := []Comment{{ID: "c1", Kind: commentKindLine, FromLine: 1, ToLine: 1, Created: fixedTS}}
	applyProcessedMarks(comments, csvPath)
	if len(actionableComments(comments, nil)) != 0 {
		t.Fatal("a marked-done comment should have left the snapshot")
	}

	write(ReenqueuedFileName, "c1")
	applyProcessedMarks(comments, csvPath)
	if len(actionableComments(comments, nil)) != 1 {
		t.Error("a re-enqueued comment must come back to the agent — otherwise ↺ is a dead button")
	}
}

// TestActionableComments_PreservesQueueOrder pins #207's order contract (see
// skill/reference.md): the skill's "later comment wins" rule reads array position,
// so filtering must never reorder, and nothing may sort by file, line or time.
func TestActionableComments_PreservesQueueOrder(t *testing.T) {
	comments := []Comment{ // queue order; lines and files deliberately run the other way
		{ID: "q1", File: "z.go", Kind: commentKindLine, FromLine: 40, ToLine: 40, Created: fixedTS},
		{ID: "q2", File: "a.go", Kind: commentKindLine, FromLine: 9, ToLine: 9, Created: fixedTS},
		{ID: "gone", File: "a.go", Kind: commentKindLine, FromLine: 5, ToLine: 5, Resolved: true, Created: fixedTS},
		{ID: "q3", File: "z.go", Kind: commentKindLine, FromLine: 2, ToLine: 2, Created: fixedTS},
		{ID: "q4", File: "a.go", Kind: commentKindFile, Created: fixedTS},
	}
	want := []string{"q1", "q2", "q3", "q4"}
	if got := ids(actionableComments(comments, nil)); !slices.Equal(got, want) {
		t.Fatalf("snapshot order = %v, want queue order %v (#207: the skill's later-wins rule reads array position)", got, want)
	}
}

// TestEmitSnapshot_WriteWith: a snapshot names, per kind of agent text, the
// skills to load before writing it; with none the key is absent.
func TestEmitSnapshot_WriteWith(t *testing.T) {
	var out bytes.Buffer
	es := NewEventStream(&out, filepath.Join(t.TempDir(), "events.jsonl"))
	if err := es.EmitSnapshot(nil, nil, nil, nil, nil, nil, nil, nil, false, fixedTS); err != nil {
		t.Fatal(err)
	}
	ww := map[string][]string{"reply": {"learned-writing", "learned-agent-replies"}}
	if err := es.EmitSnapshot(nil, nil, nil, nil, nil, nil, nil, ww, false, fixedTS); err != nil {
		t.Fatal(err)
	}
	lines := bytes.Split(bytes.TrimSpace(out.Bytes()), []byte("\n"))
	if len(lines) != 2 || bytes.Contains(lines[0], []byte("write_with")) {
		t.Fatalf("a snapshot with no skills carries write_with:\n%s", out.Bytes())
	}
	if !bytes.Contains(lines[1], []byte(`"write_with":{"reply":["learned-writing","learned-agent-replies"]}`)) {
		t.Fatalf("snapshot lacks write_with:\n%s", lines[1])
	}
}

// TestWriteWith_External: a review with no library of its own (--external)
// reads the skills to write with from the per-user library, and picks up a
// lesson accepted while it runs.
func TestWriteWith_External(t *testing.T) {
	lib := t.TempDir()
	c := &PrereviewController{SkillsLibDir: lib}
	if ww := c.WriteWith(); ww != nil {
		t.Fatalf("no learnings gave %v", ww)
	}
	l := library.Learning{ID: "l1", Text: "One line.", Scope: "Agent replies", Status: library.StatusAccepted,
		CreatedAt: "2026-11-01T00:00:00Z", UpdatedAt: "2026-11-01T00:00:00Z", Machine: "m"}
	if err := library.Append(filepath.Join(lib, library.LearningsFile), l); err != nil {
		t.Fatal(err)
	}
	if got := c.WriteWith()["reply"]; len(got) != 1 || got[0] != "learned-agent-replies" {
		t.Fatalf("write_with.reply = %v, want learned-agent-replies", got)
	}
}

// TestEarlierComments: a queued finding brings the reviewer's settled comments
// on its file along, and nothing else does.
func TestEarlierComments(t *testing.T) {
	comments := []Comment{
		{ID: "r1", File: "a.md", Body: "keep the cache caveat", Processed: true},
		{ID: "r2", File: "a.md", Body: "shorter intro", Resolved: true},
		{ID: "r3", File: "a.md", Body: "still open"},
		{ID: "d1", File: "a.md", Body: "a draft", Draft: true},
		{ID: "q1", File: "a.md", Body: "judge this", Request: "judge", Processed: true},
		{ID: "f0", File: "a.md", Body: "old finding (check: x)", Check: "x", Processed: true},
		{ID: "o1", File: "b.md", Body: "other file", Processed: true},
		{ID: "f1", File: "a.md", Body: "Buries the point. (judge: reader-first)", Check: "reader-first"},
	}
	threads := map[string][]ThreadEntry{"r1": {{Author: "agent", Body: "Kept it, moved up."}}}

	act := actionableComments(comments, threads)
	got := earlierComments(comments, act, threads)
	if len(got) != 1 || len(got["a.md"]) != 2 {
		t.Fatalf("earlier = %+v, want a.md: r1, r2", got)
	}
	if got["a.md"][0].ID != "r1" || got["a.md"][1].ID != "r2" {
		t.Errorf("earlier order = %s, %s; want r1, r2", got["a.md"][0].ID, got["a.md"][1].ID)
	}
	if len(got["a.md"][0].Thread) != 1 {
		t.Errorf("r1 lost its thread: %+v", got["a.md"][0])
	}
	var f1 StreamComment
	for _, sc := range act {
		if sc.ID == "f1" {
			f1 = sc
		}
	}
	if f1.Check != "reader-first" {
		t.Errorf("finding's check = %q, want reader-first", f1.Check)
	}

	// No finding in the queue: the snapshot keeps the shape it had.
	plain := actionableComments(comments[:7], threads)
	if e := earlierComments(comments[:7], plain, threads); e != nil {
		t.Errorf("earlier without a finding = %+v, want nil", e)
	}
	var buf bytes.Buffer
	es := NewEventStream(&buf, "")
	if err := es.EmitSnapshot(comments[:7], nil, nil, threads, nil, nil, nil, nil, false, fixedTS); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(buf.String(), `"earlier"`) || strings.Contains(buf.String(), `"check"`) {
		t.Errorf("snapshot without a finding carries earlier/check: %s", buf.String())
	}
	buf.Reset()
	if err := es.EmitSnapshot(comments, nil, nil, threads, nil, nil, nil, nil, false, fixedTS); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), `"earlier":{"a.md":[{"id":"r1"`) {
		t.Errorf("snapshot with a finding lacks earlier: %s", buf.String())
	}
}
