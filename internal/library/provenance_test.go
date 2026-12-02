package library

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/livetemplate/prereview/csv"
)

// teamStore is a store from a team review owned by owner: c1 has no author (a
// team of 1 wrote it), c2 is ravi's, c3 is sara's; a reply and a decision by
// each.
func teamStore(t *testing.T, owner string) string {
	t.Helper()
	store := seedStore(t, t.TempDir())
	at := time.Date(2026, 11, 2, 10, 0, 0, 0, time.UTC)
	writeComments(t, store,
		csv.Row{ID: "c1", File: "README.md", FromLine: 3, ToLine: 3, Body: "Drop 'basically'", CreatedAt: at},
		csv.Row{ID: "c2", File: "README.md", FromLine: 4, ToLine: 4, Body: "ravi's", CreatedAt: at},
		csv.Row{ID: "c3", File: "README.md", FromLine: 5, ToLine: 5, Body: "sara's", CreatedAt: at})
	write(t, filepath.Join(store, PeopleFile), `{"id":"c2","person":"ravi"}`+"\n"+`{"id":"c3","person":"sara"}`+"\n")
	write(t, filepath.Join(store, ReviewerRepliesFile),
		`{"target_id":"c1","body":"still filler","at":1}`+"\n"+
			`{"target_id":"c1","body":"agreed","at":2,"name":"Ravi"}`+"\n"+
			`{"target_id":"c1","body":"no","at":3,"name":"sara"}`+"\n")
	write(t, filepath.Join(store, SuggestionsFile),
		`{"id":"s1","file":"docs/a.md","from_line":7,"proposed":"cut it"}`+"\n"+`{"id":"s2","file":"docs/a.md","from_line":8,"proposed":"cut that"}`+"\n")
	write(t, filepath.Join(store, DecisionsFile),
		`{"suggestion_id":"s1","verdict":"accept","by":"ravi"}`+"\n"+`{"suggestion_id":"s2","verdict":"reject","by":"sara"}`+"\n")
	if err := WriteStoreOwner(store, owner); err != nil {
		t.Fatal(err)
	}
	return store
}

// Only the owner's evidence resolves; a row with no person (a team of 1) is
// the owner's.
func TestResolve_RefusesOtherPerson(t *testing.T) {
	store := teamStore(t, "ravi")
	for _, id := range []string{"c1", "c2", "c1@1", "c1@2", "s1"} {
		if _, err := Resolve(store + ":" + id); err != nil {
			t.Errorf("%s, the owner's: %v", id, err)
		}
	}
	for _, id := range []string{"c3", "c1@3", "s2"} {
		if _, err := Resolve(store + ":" + id); err == nil || !strings.Contains(err.Error(), "sara made that") {
			t.Errorf("%s, sara's: %v, want refused", id, err)
		}
	}
	if ev, _ := Resolve(store + ":c2"); ev.Author != "ravi" || ev.Source != SourceLocal {
		t.Errorf("c2 evidence: author %q source %q", ev.Author, ev.Source)
	}
}

// The signal count is the owner's signals only, so teammates' comments don't
// start a learning job; old rows with no person still count.
func TestCountStore_OwnerOnly(t *testing.T) {
	got := countStore(teamStore(t, "ravi"))
	if want := (storeCount{comments: 2, replies: 2, decisions: 1, suggestions: 2}); got != want {
		t.Fatalf("count = %+v, want %+v", got, want)
	}
}

// A team review with no login teaches nothing anyone made in it; rows from a
// team of 1 (no person) still count.
func TestTeam_NoOwnerLearnsNothing(t *testing.T) {
	store := teamStore(t, "")
	if got := countStore(store); got.comments != 1 || got.replies != 1 || got.decisions != 0 {
		t.Fatalf("count = %+v, want only the author-less c1 and its reply", got)
	}
	if _, err := Resolve(store + ":c2"); err == nil {
		t.Fatal("with no owner, ravi's comment resolved")
	}
}

// A remote-doc comment is refused, from its recorded source or, in a store from
// before sources, from the import ledger.
func TestResolve_SourceGate(t *testing.T) {
	store := teamStore(t, "ravi")
	write(t, filepath.Join(store, PeopleFile), `{"id":"c2","source":"remote-doc"}`+"\n")
	write(t, filepath.Join(store, ImportLedgerFile),
		`{"remote_id":"AAA1","comment_id":"c3","source":"Google Docs","author":"Alice","at":"2026-11-02T10:00:00Z"}`+"\n")
	for _, id := range []string{"c2", "c3"} {
		if _, err := Resolve(store + ":" + id); err == nil || !strings.Contains(err.Error(), "remote-doc") {
			t.Errorf("%s: %v, want refused as remote-doc", id, err)
		}
	}
	if got := countStore(store).comments; got != 1 {
		t.Errorf("comments counted = %d, want 1 (c1)", got)
	}
}

// prereview's own re-enqueue note is never a reviewer signal (D13).
func TestReenqueueNote_NotASignal(t *testing.T) {
	store := seedStore(t, t.TempDir())
	before := countStore(store).replies
	write(t, filepath.Join(store, ReviewerRepliesFile),
		`{"target_id":"c1","body":"still filler","at":1}`+"\n"+`{"target_id":"c1","body":"`+ReenqueueNote+`","at":2}`+"\n")
	if got := countStore(store).replies; got != before {
		t.Errorf("replies = %d, want %d: the note counted", got, before)
	}
	if _, err := Resolve(store + ":c1@2"); err == nil || !strings.Contains(err.Error(), "re-queued") {
		t.Errorf("citing the note: %v", err)
	}
}
