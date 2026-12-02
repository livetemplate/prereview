package review

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/livetemplate/livetemplate"
	"github.com/livetemplate/prereview/internal/checks"
	"github.com/livetemplate/prereview/internal/skills"
)

// Two people's theme changes don't overwrite each other. The owner keeps
// today's file, and a teammate's file can't change what the host's machine
// runs: their trusted Vale configs are ignored and they can't trust one.
func TestPrefs_PerPerson(t *testing.T) {
	dir := t.TempDir()
	c := &PrereviewController{UIPrefsPath: filepath.Join(dir, "ui-prefs.json"), People: hostedBy("ravi"), RepoPath: "/repo"}
	c.savePrefs(PrereviewState{Person: "Ravi", SchemeName: "gruvbox", DisabledChecks: []string{"passive"}})
	c.savePrefs(PrereviewState{Person: "sara", SchemeName: "catppuccin", TrustedVale: []string{"/repo"}})

	if _, err := os.Stat(filepath.Join(dir, PeopleDirName, personID("sara")+".json")); err != nil {
		t.Fatalf("sara's prefs file: %v", err)
	}
	for person, scheme := range map[string]string{"ravi": "gruvbox", "": "gruvbox", "sara": "catppuccin"} {
		st := PrereviewState{Person: person}
		c.applyUIPrefs(&st)
		if st.SchemeName != scheme {
			t.Errorf("%q: scheme %q, want %q", person, st.SchemeName, scheme)
		}
		if !slices.Equal(st.DisabledChecks, []string{"passive"}) || len(st.TrustedVale) != 0 {
			t.Errorf("%q: checks off %v, trusted Vale %v; want the host's", person, st.DisabledChecks, st.TrustedVale)
		}
	}
	for name, act := range map[string]func(PrereviewState, *livetemplate.Context) (PrereviewState, error){
		"TrustVale": c.TrustVale, "ToggleCheckEnabled": c.ToggleCheckEnabled, "ToggleAutoAccept": c.ToggleAutoAccept,
		"ToggleAutoLearn": c.ToggleAutoLearn, "ToggleAgentPointers": c.ToggleAgentPointers,
	} {
		if _, err := act(PrereviewState{Person: "sara"}, nil); !errors.Is(err, errHostOnly) {
			t.Errorf("%s by a teammate: %v, want errHostOnly", name, err)
		}
	}
	if st, err := c.TrustVale(PrereviewState{Person: "ravi"}, nil); err != nil || !slices.Contains(st.TrustedVale, "/repo") {
		t.Fatalf("the owner trusting Vale: %v, %v", st.TrustedVale, err)
	}
}

// A draft shows only to its author; one with no author is the owner's. Every
// draft still shows in a team of 1, and a teammate's save keeps the drafts their
// tab never loaded.
func TestDrafts_OnlyAuthorSees(t *testing.T) {
	c, _, _ := newStreamController(t)
	c.People = hostedBy("ravi")
	draft := func(id, author string) Comment {
		cm := regionComment(id, "draft "+id)
		cm.Draft, cm.Author = true, author
		return cm
	}
	queued := regionComment("q", "queued")
	queued.Author = "sara"
	if err := c.persist([]Comment{draft("by-sara", "sara"), draft("by-ravi", "ravi"), draft("before", ""), queued}); err != nil {
		t.Fatal(err)
	}
	mount := func(person string) PrereviewState {
		t.Helper()
		ctx := livetemplate.NewContext(context.TODO(), "mount", nil)
		if person != "" {
			ctx = ctx.WithUserID(person)
		}
		st, err := c.Mount(PrereviewState{ExternalMode: true}, ctx)
		if err != nil {
			t.Fatal(err)
		}
		return st
	}
	ids := func(st PrereviewState) string {
		var out []string
		for _, cm := range st.Comments {
			out = append(out, cm.ID)
		}
		slices.Sort(out)
		return strings.Join(out, " ")
	}
	for person, want := range map[string]string{
		"sara": "by-sara q",
		"Sara": "by-sara q",
		"ravi": "before by-ravi q",
		"":     "before by-ravi by-sara q",
	} {
		if got := ids(mount(person)); got != want {
			t.Errorf("%q sees %q, want %q", person, got, want)
		}
	}

	st := mount("sara")
	st.Comments[slices.IndexFunc(st.Comments, func(cm Comment) bool { return cm.ID == "q" })].Resolved = true
	if err := c.persist(st.Comments); err != nil {
		t.Fatal(err)
	}
	if got := ids(mount("")); got != "before by-ravi by-sara q" {
		t.Fatalf("after sara's save the store holds %q; a draft she never saw was lost", got)
	}
}

// Marking a file viewed marks it for you, not for a teammate. The owner and a
// team of 1 share today's file.
func TestViewed_PerPerson(t *testing.T) {
	c, state := explainFixture(t)
	c.People = hostedBy("ravi")
	state.Person = "sara"
	state, err := c.ToggleViewed(state, checksCtx("toggleViewed", map[string]interface{}{"path": "b.go"}))
	if err != nil {
		t.Fatal(err)
	}
	if !state.ViewedFiles["b.go"] {
		t.Fatal("sara's mark didn't take")
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(c.CSVPath), PeopleDirName, personID("sara"), ViewedFileName)); err != nil {
		t.Fatalf("sara's viewed file: %v", err)
	}
	for _, person := range []string{"ravi", ""} {
		st := PrereviewState{Person: person}
		c.applyViewed(&st)
		if st.ViewedFiles["b.go"] {
			t.Errorf("%q sees sara's mark", person)
		}
	}
}

// Each person answers for themselves, and the agent's snapshot has one result
// per person who took the quiz, naming them. Nobody taking it is one result.
func TestQuiz_PerPerson(t *testing.T) {
	c := &PrereviewController{CSVPath: filepath.Join(t.TempDir(), "comments.csv"), People: hostedBy("ravi")}
	answer := func(person, choice string) {
		t.Helper()
		st := headQuizState()
		st.Person = person
		if _, err := c.AnswerQuestion(st, answerCtx("z1", "q1", choice)); err != nil {
			t.Fatal(err)
		}
	}
	snapshot := func() []StreamQuiz {
		st := headQuizState()
		return st.QuizResults(c.quizTakers())
	}
	if got := snapshot(); len(got) != 1 || got[0].Taken || got[0].Person != "ravi" {
		t.Fatalf("nobody answered: %+v, want one untaken result", got)
	}

	answer("sara", "1")
	if got := snapshot(); len(got) != 1 || got[0].Person != "sara" || got[0].Score != 1 {
		t.Fatalf("only sara answered: %+v, want just her result", got)
	}
	answer("ravi", "0")
	for person, choice := range map[string]int{"sara": 1, "ravi": 0} {
		if a := loadQuizAnswers(c.quizAnswersPath(person))[answerKey("z1", "q1")]; a.Choice != choice {
			t.Errorf("%s's answer: %d, want %d", person, a.Choice, choice)
		}
	}
	got := map[string]int{}
	for _, r := range snapshot() {
		if !r.Taken {
			t.Errorf("%+v: an untaken result beside the people who answered", r)
		}
		got[r.Person] = r.Score
	}
	if len(got) != 2 || got["sara"] != 1 || got["ravi"] != 0 {
		t.Fatalf("results by person %v, want sara 1 and ravi 0", got)
	}
}

// soloTaker is a team of 1's answers, as quizTakers reads them.
func soloTaker(s PrereviewState) []QuizTaker { return []QuizTaker{{Answers: s.QuizAnswers}} }

// Only a comment's author may edit, move or delete it: an edited body would
// otherwise teach the author's profile words they never wrote. A comment with
// no author is the owner's, and the cards hide Edit and Delete on the rest.
func TestComments_OnlyAuthorChanges(t *testing.T) {
	c, _, _ := newStreamController(t)
	c.People = hostedBy("ravi")
	by := func(id, author string) Comment { cm := regionComment(id, "note "+id); cm.Author = author; return cm }
	if err := c.persist([]Comment{by("s", "sara"), by("r", "ravi"), by("old", "")}); err != nil {
		t.Fatal(err)
	}
	mount := func(person string) PrereviewState {
		t.Helper()
		st, err := c.Mount(PrereviewState{ExternalMode: true}, livetemplate.NewContext(context.TODO(), "mount", nil).WithUserID(person))
		if err != nil {
			t.Fatal(err)
		}
		return st
	}
	notMine := func(st PrereviewState) string {
		var out []string
		for _, cm := range st.Comments {
			if cm.NotMine {
				out = append(out, cm.ID)
			}
		}
		slices.Sort(out)
		return strings.Join(out, " ")
	}
	if got := notMine(mount("sara")); got != "old r" {
		t.Errorf("sara's NotMine = %q, want old r", got)
	}
	if got := notMine(mount("ravi")); got != "s" {
		t.Errorf("ravi's NotMine = %q, want s", got)
	}

	idCtx := func(id string) *livetemplate.Context {
		return livetemplate.NewContext(context.TODO(), "x", map[string]interface{}{"id": id})
	}
	sara := mount("sara")
	for name, act := range map[string]func(PrereviewState, *livetemplate.Context) (PrereviewState, error){
		"EditComment": c.EditComment, "DeleteComment": c.DeleteComment, "ReanchorComment": c.ReanchorComment,
	} {
		for _, id := range []string{"r", "old"} {
			if _, err := act(sara, idCtx(id)); !errors.Is(err, errNotYours) {
				t.Errorf("sara's %s on %s: %v, want errNotYours", name, id, err)
			}
		}
	}
	sara.EditingCommentID = "r"
	if _, err := c.addCommentBody(sara, "rewritten"); !errors.Is(err, errNotYours) {
		t.Errorf("saving an edit to ravi's comment: %v, want errNotYours", err)
	}
	if _, err := c.DeleteComment(mount("sara"), idCtx("s")); err != nil {
		t.Errorf("sara deleting her own: %v", err)
	}
}

// A teammate's tab knows it isn't the host's, so the page hides the host's
// controls and notices; the host's tab sees them.
func TestTeammate_HostControls(t *testing.T) {
	c, _, _ := newStreamController(t)
	c.People = hostedBy("ravi")
	c.SkillSyncs = []skills.ClientSync{{Name: "claude"}}
	mount := func(person string) PrereviewState {
		t.Helper()
		st, err := c.Mount(PrereviewState{ExternalMode: true}, livetemplate.NewContext(context.TODO(), "mount", nil).WithUserID(person))
		if err != nil {
			t.Fatal(err)
		}
		return st
	}
	sara, ravi := mount("sara.lee@acme.dev"), mount("Ravi")
	if !sara.Teammate() || sara.IsHost || sara.SkillNotice != nil || sara.TeamOwner != "ravi" || sara.TeamKind != "the X-Forwarded-User header your proxy sets" {
		t.Errorf("sara: teammate %v host %v notice %v owner %q kind %q", sara.Teammate(), sara.IsHost, sara.SkillNotice, sara.TeamOwner, sara.TeamKind)
	}
	if ravi.Teammate() || !ravi.IsHost || ravi.SkillNotice == nil {
		t.Errorf("ravi: teammate %v host %v notice %v", ravi.Teammate(), ravi.IsHost, ravi.SkillNotice)
	}
	if got := sara.PersonInitials(); got != "SL" {
		t.Errorf("initials %q, want SL", got)
	}
	if v := sara.verdictView("a.md", checks.Result{ID: "j"}); v.CanLabel {
		t.Error("a teammate can label the host's judges")
	}
}

// hostedBy is a team review that owner hosts, behind a proxy-header kind.
func hostedBy(owner string) *People {
	return NewPeople(ProxyHeader{Header: "X-Forwarded-User"}, owner, nil, nil)
}

// Run starts commands on the host's machine, so only the host is asked.
func TestSiteRun_OnlyTheHostIsAsked(t *testing.T) {
	c := &PrereviewController{People: hostedBy("ravi")}
	c.OfferSiteRun([]string{"npm run dev"}, "h1", func() {})
	for _, tc := range []struct {
		state PrereviewState
		asked bool
	}{
		{PrereviewState{Person: "ravi", IsHost: true}, true},
		{PrereviewState{Person: "sara"}, false},
	} {
		got, err := c.SiteRunOffered(tc.state, nil)
		if err != nil {
			t.Fatal(err)
		}
		if asked := got.SiteRunAsk != nil; asked != tc.asked {
			t.Errorf("%s asked = %v, want %v", tc.state.Person, asked, tc.asked)
		}
	}
}
