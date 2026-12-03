package review

import (
	"context"
	"errors"
	"github.com/livetemplate/prereview/internal/library"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/livetemplate/livetemplate"
)

// Who made a comment reaches people.jsonl, survives a reload, and is in what the
// agent reads. A row with no record (made in a team of 1) has no
// author, and restoring a deleted comment keeps its first author.
func TestPeople_CommentAuthorRoundTrip(t *testing.T) {
	c, _, _ := newStreamController(t)
	ctx := livetemplate.NewContext(context.TODO(), "mount", nil).WithUserID("sara")
	st, err := c.Mount(PrereviewState{ExternalMode: true}, ctx)
	if err != nil {
		t.Fatal(err)
	}
	if st.Person != "sara" {
		t.Fatalf("Mount: Person = %q, want the request's user", st.Person)
	}

	if err := c.persist([]Comment{regionComment("old", "before sharing")}); err != nil {
		t.Fatal(err)
	}
	st.Comments = c.loadCommentsFromDisk()
	st.SelectionArea = Area{X: 0.1, Y: 0.1, W: 0.2, H: 0.1}
	st, err = c.addAreaComment(st, "tighten this")
	if err != nil {
		t.Fatal(err)
	}
	made := st.Comments[len(st.Comments)-1]

	// Restoring a deleted comment appends its record again; the first one stands.
	if err := AppendJSONL(PeoplePath(c.CSVPath), library.PeopleRecord{ID: made.ID, Person: "ravi"}); err != nil {
		t.Fatal(err)
	}

	got, err := LoadComments(c.CSVPath, true) // `prereview comments --json`
	if err != nil {
		t.Fatal(err)
	}
	authors := map[string]string{}
	for _, sc := range got {
		authors[sc.ID] = sc.Author
	}
	if authors[made.ID] != "sara" || authors["old"] != "" || len(authors) != 2 {
		t.Fatalf("authors = %v, want %s by sara and old by nobody", authors, made.ID)
	}
}

// A reply left here in a team review names its person, and still counts as
// the reviewer's own: it reopens a resolved comment, which an imported reply
// (RemoteID set) does not.
func TestReply_LocalNameNotImported(t *testing.T) {
	c := draftController(t)
	st := PrereviewState{Person: "sara", Comments: []Comment{{ID: "c1", Body: "n", Resolved: true}}}
	ctx := livetemplate.NewContext(context.TODO(), "postReply", map[string]interface{}{"id": "c1", "body": "not quite"})
	if _, err := c.PostReply(st, ctx); err != nil {
		t.Fatal(err)
	}
	thread := groupThreads(loadThreads(c.CSVPath))["c1"]
	if len(thread) != 1 || thread[0].Name != "sara" || thread[0].Who() != "sara" || thread[0].Author != AuthorReviewer {
		t.Fatalf("thread = %+v, want one reviewer entry named sara", thread)
	}
	if !threadActionable(true, true, thread) {
		t.Fatal("a local reply with a name must reopen a resolved comment")
	}
	if sr := toStreamThread(thread); sr[0].Name != "sara" {
		t.Fatalf("the agent's thread = %+v, want the name", sr)
	}

	imported := []ThreadEntry{{TargetID: "c1", Author: AuthorReviewer, Name: "kim", RemoteID: "r1", Body: "x", At: 1}}
	if threadActionable(true, true, imported) {
		t.Fatal("an imported reply must not reopen a resolved comment")
	}
}

// A decision records who made it, including the auto-rejects an accept causes
// and a later revert, and the agent's snapshot carries it.
func TestDecision_By(t *testing.T) {
	c := draftController(t)
	sgs := []Suggestion{
		{ID: "a", File: "f.md", FromLine: 1, ToLine: 1, OriginalText: "x", ProposedText: "y"},
		{ID: "b", File: "f.md", FromLine: 1, ToLine: 1, OriginalText: "x", ProposedText: "z"},
	}
	st := PrereviewState{Person: "sara", Suggestions: sgs}
	st, err := c.AcceptSuggestion(st, decisionCtx("acceptSuggestion", "a"))
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range loadDecisions(c.decisionsPath()) {
		if d.By != "sara" {
			t.Fatalf("decision %s by %q, want sara (auto=%v)", d.SuggestionID, d.By, d.Auto)
		}
	}

	st.Person = "ravi"
	if _, err := c.RequestRevert(st, decisionCtx("requestRevert", "a")); err != nil {
		t.Fatal(err)
	}
	decided := map[string]SuggestionDecision{}
	for _, d := range loadDecisions(c.decisionsPath()) {
		decided[d.SuggestionID] = d
	}
	out := actionableDecisions(sgs, decided, nil, map[string]bool{"a": true})
	i := slices.IndexFunc(out, func(d StreamDecision) bool { return d.ID == "a" })
	if i < 0 || out[i].Verdict != verdictRevert || out[i].By != "ravi" {
		t.Fatalf("snapshot decisions = %+v, want a's revert by ravi", out)
	}
}

// What `prereview watch` prints: the emitted snapshot carries author and by.
func TestPeople_SnapshotNamesPeople(t *testing.T) {
	fastDebounce(t)
	c, buf, _ := newStreamController(t)
	cm := regionComment("a", "queued")
	cm.Author = "sara"
	if err := c.persist([]Comment{cm}); err != nil {
		t.Fatal(err)
	}
	if !eventually(t, func() bool { return strings.Contains(buf.String(), `"author":"sara"`) }) {
		t.Fatalf("snapshot has no author:\n%s", buf.String())
	}
}

// A team of 1 has no authenticator, so every action's user id is empty: a new
// comment records nobody and no people.jsonl is written.
func TestTeam_OfOneRecordsNobody(t *testing.T) {
	c, _, _ := newStreamController(t)
	st, err := c.Mount(PrereviewState{ExternalMode: true}, livetemplate.NewContext(context.TODO(), "mount", nil))
	if err != nil {
		t.Fatal(err)
	}
	st.SelectionArea = Area{X: 0.1, Y: 0.1, W: 0.2, H: 0.1}
	if _, err := c.addAreaComment(st, "tighten this"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(PeoplePath(c.CSVPath)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("people.jsonl: %v, want none in a team of 1", err)
	}
}
