package review

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/livetemplate/prereview/csv"
	"github.com/livetemplate/prereview/gitdiff"
)

// validQuestion is a minimal question that passes ValidateQuiz, so each test can
// mutate exactly the one field it is about and the failure is unambiguous.
func validQuestion() Question {
	return Question{
		ID:       "q1",
		Kind:     QuestionKindLine,
		Probe:    ProbeConsequence,
		Prompt:   "What breaks if the buffer is filtered at load?",
		Options:  []string{"Nothing", "Rows are deleted from disk"},
		Answer:   1,
		Why:      "It is a write-back buffer.",
		FromLine: 10,
		ToLine:   12,
		Side:     "new",
	}
}

func validQuiz() Quiz {
	return Quiz{ID: "z1", File: "a.go", Questions: []Question{validQuestion()}}
}

func TestValidateQuiz_AcceptsAWellFormedQuiz(t *testing.T) {
	if err := ValidateQuiz(validQuiz()); err != nil {
		t.Fatalf("a well-formed quiz must validate, got: %v", err)
	}
}

// The structural half of the question contract. Each case is a way a generated
// quiz can be useless or malformed; all of them must be caught HERE, because this
// is the only checkpoint that runs no matter which prompt authored the quiz.
func TestValidateQuiz_RejectsMalformedQuestions(t *testing.T) {
	for _, tc := range []struct {
		name    string
		mutate  func(*Quiz)
		wantSub string
	}{
		{"no file", func(q *Quiz) { q.File = "" }, "file"},
		{"no questions", func(q *Quiz) { q.Questions = nil }, "no questions"},
		{"missing question id", func(q *Quiz) { q.Questions[0].ID = "" }, "missing \"id\""},
		{"duplicate question id", func(q *Quiz) {
			q.Questions = append(q.Questions, validQuestion())
		}, "duplicate id"},
		{"unknown probe", func(q *Quiz) { q.Questions[0].Probe = "vibes" }, "unknown probe"},
		{"no prompt", func(q *Quiz) { q.Questions[0].Prompt = "" }, "missing \"prompt\""},
		{"single option", func(q *Quiz) { q.Questions[0].Options = []string{"only one"} }, "at least 2 options"},
		{"empty option", func(q *Quiz) { q.Questions[0].Options = []string{"a", ""} }, "option 2 is empty"},
		{"answer past the end", func(q *Quiz) { q.Questions[0].Answer = 2 }, "out of range"},
		{"negative answer", func(q *Quiz) { q.Questions[0].Answer = -1 }, "out of range"},
		// The explanation is the learning payload — a quiz that only scores you
		// teaches nothing, so an empty `why` is a hard failure, not a warning.
		{"no explanation", func(q *Quiz) { q.Questions[0].Why = "" }, "missing \"why\""},
		{"inverted range", func(q *Quiz) { q.Questions[0].ToLine = 1 }, "precedes"},
		{"line question with no line", func(q *Quiz) { q.Questions[0].FromLine = 0 }, "from_line"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			q := validQuiz()
			tc.mutate(&q)
			err := ValidateQuiz(q)
			if err == nil {
				t.Fatalf("%s must be rejected — this is the only check that runs for a\n"+
					"user-authored prompt, so anything it lets through reaches the reviewer", tc.name)
			}
			if !strings.Contains(err.Error(), tc.wantSub) {
				t.Errorf("error should name the problem (%q) so the agent can fix it, got: %v", tc.wantSub, err)
			}
		})
	}
}

// A question that CLAIMS to be line-anchored must carry a line. Dropping the line
// while keeping kind=line would sail past the server's grounding check by making
// no claim to falsify — exactly the dodge that check exists to prevent. Asking
// about the change as a whole (or something absent from it) is kind=file, which
// is a declared position rather than a missing one.
func TestValidateQuiz_LineKindsMustCarryALine(t *testing.T) {
	t.Run("file kind may omit the line", func(t *testing.T) {
		q := validQuiz()
		q.Questions[0].Kind = QuestionKindFile
		q.Questions[0].FromLine, q.Questions[0].ToLine = 0, 0
		if err := ValidateQuiz(q); err != nil {
			t.Fatalf("a file-level question has nothing to anchor to; it must be allowed, got: %v", err)
		}
	})
	for _, kind := range []string{QuestionKindLine, QuestionKindText} {
		t.Run(kind+" may not", func(t *testing.T) {
			q := validQuiz()
			q.Questions[0].Kind = kind
			q.Questions[0].FromLine, q.Questions[0].ToLine = 0, 0
			err := ValidateQuiz(q)
			if err == nil {
				t.Fatalf("a %q question without a line must be rejected", kind)
			}
			if !strings.Contains(err.Error(), QuestionKindFile) {
				t.Errorf("the error should point at kind %q as the right way to ask an\n"+
					"unanchored question, got: %v", QuestionKindFile, err)
			}
		})
	}
}

// Every kind must actually carry its own anchor, so a question can't declare a
// kind it has no data for.
func TestValidateQuiz_EachKindNeedsItsAnchor(t *testing.T) {
	for _, tc := range []struct {
		name, wantSub string
		mutate        func(*Quiz)
	}{
		{"unknown kind", "unknown kind", func(q *Quiz) { q.Questions[0].Kind = "vibes" }},
		{"area without a rectangle", "area", func(q *Quiz) { q.Questions[0].Kind = QuestionKindArea }},
		{"region without a url", "url", func(q *Quiz) { q.Questions[0].Kind = QuestionKindRegion }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			q := validQuiz()
			tc.mutate(&q)
			err := ValidateQuiz(q)
			if err == nil {
				t.Fatalf("%s must be rejected", tc.name)
			}
			if !strings.Contains(err.Error(), tc.wantSub) {
				t.Errorf("error should mention %q, got: %v", tc.wantSub, err)
			}
		})
	}
}

func TestNormalizeQuiz_FillsDefaults(t *testing.T) {
	q := NormalizeQuiz(Quiz{
		File:      "a.go",
		Questions: []Question{{Probe: ProbeRationale, Prompt: "why?", Options: []string{"a", "b"}, Why: "because", FromLine: 5}},
	})
	if q.ID == "" {
		t.Error("a quiz without an id must get one minted, or it can't be revised later")
	}
	if q.Questions[0].ID == "" {
		t.Error("question ids are how answers are recorded; one must be minted")
	}
	if got := q.Questions[0].Side; got != "new" {
		t.Errorf("side must default to \"new\", got %q", got)
	}
	if got := q.Questions[0].ToLine; got != 5 {
		t.Errorf("an omitted to_line must collapse to from_line, got %d", got)
	}
}

// A file-level question must survive normalization without acquiring a bogus
// line anchor.
func TestNormalizeQuiz_KeepsFileQuestionAnchorless(t *testing.T) {
	q := NormalizeQuiz(Quiz{
		File:      "a.go",
		Questions: []Question{{Kind: QuestionKindFile, Probe: ProbeDecision, Prompt: "what did you decide?", Options: []string{"a", "b"}, Why: "because"}},
	})
	if !q.Questions[0].Anchorless() {
		t.Errorf("a file-level question must stay anchorless through normalization, got kind=%q from_line=%d",
			q.Questions[0].Kind, q.Questions[0].FromLine)
	}
}

func TestLoadQuizzes_MissingFileIsNotAnError(t *testing.T) {
	if got := loadQuizzes(filepath.Join(t.TempDir(), "nope.jsonl")); got != nil {
		t.Errorf("a missing quiz file means no quizzes, not a failure; got %v", got)
	}
}

// The agent appends, so the file accumulates revisions of the same id. Last write
// must win (mirroring suggestions) or a corrected quiz would never replace the
// wrong one, and the revision moves to the end (#115 A′5): it is the newest, so it
// is the one a file shows.
func TestLoadQuizzes_LastWritePerIDWinsAndMovesToTheEnd(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, QuizFileName)
	writeQuizFile(t, path, `{"id":"a","file":"a.go","questions":[{"id":"q1","prompt":"first"}]}
{"id":"b","file":"b.go","questions":[]}
{"id":"a","file":"a.go","questions":[{"id":"q1","prompt":"revised"}]}
`)
	got := loadQuizzes(path)
	if len(got) != 2 {
		t.Fatalf("two distinct ids must collapse to two quizzes, got %d", len(got))
	}
	if got[0].ID != "b" || got[1].ID != "a" {
		t.Errorf("a re-appended quiz must move to the end, got %s,%s", got[0].ID, got[1].ID)
	}
	if got[1].Questions[0].Prompt != "revised" {
		t.Errorf("re-appending an id must revise it (last write wins), got %q", got[1].Questions[0].Prompt)
	}
}

// The file is agent-appended and may be read mid-write, so a torn line must never
// take down the review.
func TestLoadQuizzes_SkipsTornAndIdlessLines(t *testing.T) {
	path := filepath.Join(t.TempDir(), QuizFileName)
	writeQuizFile(t, path, `{"id":"a","file":"a.go","questions":[]}
{"id":"b","file":  <-- torn
{"file":"c.go","questions":[]}
{"id":"d","questions":[]}

{"id":"e","file":"e.go","questions":[]}
`)
	got := loadQuizzes(path)
	if len(got) != 2 {
		t.Fatalf("torn, id-less, file-less and blank lines must be skipped, keeping the 2 good ones; got %d", len(got))
	}
	if got[0].ID != "a" || got[1].ID != "e" {
		t.Errorf("expected the two well-formed quizzes a and e, got %s,%s", got[0].ID, got[1].ID)
	}
}

// quiz.jsonl is agent-owned and append-only, so a line can arrive without going
// through `prereview quiz` (which would have defaulted Side). The loader must
// default it too — a question with no side puts its jump link on the wrong row of
// a modified line, which is the exact failure Side exists to prevent.
func TestLoadQuizzes_DefaultsSideOnDirectlyAppendedLines(t *testing.T) {
	path := filepath.Join(t.TempDir(), QuizFileName)
	writeQuizFile(t, path, `{"id":"a","file":"a.go","questions":[{"id":"q1","from_line":4},{"id":"q2","from_line":9,"side":"old"}]}
`)
	got := loadQuizzes(path)
	if len(got) != 1 {
		t.Fatalf("expected 1 quiz, got %d", len(got))
	}
	if s := got[0].Questions[0].Side; s != "new" {
		t.Errorf("a question with no side must load as \"new\", got %q", s)
	}
	if s := got[0].Questions[1].Side; s != "old" {
		t.Errorf("an explicit side must be preserved, got %q", s)
	}
}

func TestLoadQuizAnswers_KeyedByQuizAndQuestion(t *testing.T) {
	path := filepath.Join(t.TempDir(), QuizAnswersFileName)
	writeQuizFile(t, path, `{"quiz_id":"z1","question_id":"q1","choice":2}
{"quiz_id":"z2","question_id":"q1","choice":0}
{"quiz_id":"z1","question_id":"q1","choice":3}
`)
	got := loadQuizAnswers(path)
	if len(got) != 2 {
		t.Fatalf("question ids are only unique WITHIN a quiz, so z1/q1 and z2/q1 are different answers; got %d", len(got))
	}
	if got[answerKey("z1", "q1")].Choice != 3 {
		t.Errorf("the latest answer for a question must win, got %d", got[answerKey("z1", "q1")].Choice)
	}
}

// A retake writes choice=-1 to clear an answer; load must drop it rather than
// surfacing a negative index that would panic an options lookup.
func TestLoadQuizAnswers_NegativeChoiceClearsTheAnswer(t *testing.T) {
	path := filepath.Join(t.TempDir(), QuizAnswersFileName)
	writeQuizFile(t, path, `{"quiz_id":"z1","question_id":"q1","choice":2}
{"quiz_id":"z1","question_id":"q1","choice":-1}
`)
	if got := loadQuizAnswers(path); len(got) != 0 {
		t.Errorf("a cleared answer must not survive the load, got %v", got)
	}
}

func TestLoadQuizPrompts_ShipsBuiltinsWithoutAUserDir(t *testing.T) {
	got := LoadQuizPrompts("")
	if len(got) == 0 {
		t.Fatal("the built-in quiz prompt must ship embedded, so the feature works with no user config")
	}
	for _, p := range got {
		if p.Body == "" || p.Title == "" {
			t.Errorf("prompt %q must have both a title and a body", p.Slug)
		}
	}
}

// User-authored quiz prompts are first-class: a user file overrides a built-in of
// the same slug and new slugs are added.
func TestLoadQuizPrompts_UserOverlayOverridesAndExtends(t *testing.T) {
	dir := t.TempDir()
	writeQuizFile(t, filepath.Join(dir, "comprehension.md"), "# Mine\n\nmy replacement body\n")
	writeQuizFile(t, filepath.Join(dir, "security.md"), "# Security\n\nquiz me like a security reviewer\n")

	bySlug := map[string]Prompt{}
	for _, p := range LoadQuizPrompts(dir) {
		bySlug[p.Slug] = p
	}
	if got := bySlug["comprehension"].Body; got != "my replacement body" {
		t.Errorf("a user file must override the built-in of the same slug, got %q", got)
	}
	if _, ok := bySlug["security"]; !ok {
		t.Error("a new slug must be added to the library, not ignored")
	}
}

// The library must never be able to break a review, so junk is skipped silently.
func TestLoadQuizPrompts_ToleratesJunkInTheUserDir(t *testing.T) {
	dir := t.TempDir()
	writeQuizFile(t, filepath.Join(dir, "empty.md"), "# Title only\n")
	writeQuizFile(t, filepath.Join(dir, "notmarkdown.txt"), "ignored")
	if err := os.Mkdir(filepath.Join(dir, "subdir.md"), 0o755); err != nil {
		t.Fatal(err)
	}
	if len(LoadQuizPrompts(dir)) == 0 {
		t.Error("junk in the user dir must be skipped, leaving the built-ins intact")
	}
}

func writeQuizFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// The agent snapshot carries quiz results so it can tell "accepted after a
// comprehension check" from "accepted without one". Taken must distinguish
// "not attempted" from "attempted and scored 0" — otherwise a reviewer who got
// everything wrong is indistinguishable from one who never opened the quiz.
func TestQuizResults_ReportsScoreAndWhetherTaken(t *testing.T) {
	st := PrereviewState{
		Quizzes: []Quiz{
			{ID: "z1", File: "a.go", Questions: []Question{
				{ID: "q1", Answer: 1}, {ID: "q2", Answer: 0}, {ID: "q3", Answer: 1},
			}},
			{ID: "z2", File: "b.go", Questions: []Question{{ID: "q1", Answer: 0}}},
		},
		QuizAnswers: map[string]QuizAnswer{
			answerKey("z1", "q1"): {QuizID: "z1", QuestionID: "q1", Choice: 1}, // right
			answerKey("z1", "q2"): {QuizID: "z1", QuestionID: "q2", Choice: 1}, // wrong
		},
	}
	got := st.QuizResults(soloTaker(st))
	if len(got) != 2 {
		t.Fatalf("every quiz must be reported, got %d", len(got))
	}
	if !got[0].Taken || got[0].Score != 1 || got[0].Total != 3 {
		t.Errorf("z1: want taken=true score=1 total=3, got %+v", got[0])
	}
	if got[1].Taken {
		t.Errorf("z2 was never answered, so Taken must be false — a 0/1 score would\n"+
			"wrongly read as 'they tried and failed'; got %+v", got[1])
	}
}

// No quizzes ⇒ nil, so the `quizzes` key is omitted entirely and the snapshot
// shape is byte-identical for every review that doesn't use the feature.
func TestQuizResults_NilWhenNoQuizzes(t *testing.T) {
	if got := (PrereviewState{}).QuizResults(soloTaker((PrereviewState{}))); got != nil {
		t.Errorf("no quizzes must yield nil so the wire format is unchanged, got %v", got)
	}
}

// The built-in prompt's body becomes the REQUEST COMMENT, which renders in full
// in the file view. An early version ran to ~40 lines and buried the diff behind
// a wall of instructions on a phone — the reviewer opened the file and saw the
// prompt, not the code.
//
// The detailed contract belongs in the skill (SKILL.md / clients/body.md), which
// reaches every agent out of band; the comment only needs the essentials. This
// caps the body so that regression can't creep back silently.
func TestBuiltinQuizPrompt_StaysShortEnoughForTheQueue(t *testing.T) {
	var body string
	for _, p := range LoadQuizPrompts("") {
		if p.Slug == "comprehension" {
			body = p.Body
		}
	}
	if body == "" {
		t.Fatal("the built-in comprehension prompt must ship")
	}
	if n := len(strings.Split(body, "\n")); n > 16 {
		t.Errorf("the request comment renders in full in the file view, so the built-in\n"+
			"prompt body must stay short; got %d lines. Put detail in the skill instead.", n)
	}
	// The two instructions that stop the agent doing the wrong thing must survive
	// any shortening — without them a quiz request reads like a suggestions prompt.
	for _, must := range []string{"prereview quiz", "prereview suggest", "decision"} {
		if !strings.Contains(body, must) {
			t.Errorf("the body must still mention %q, or the agent can't tell what to do", must)
		}
	}
}

// TestRequestQuiz_MarksTheRequest: "Quiz me" queues its prompt marked as a quiz
// request on disk, so learnings never read it as the reviewer's feedback.
func TestRequestQuiz_MarksTheRequest(t *testing.T) {
	c := judgeController(t)
	s := judgedState(t, c, "", "", nil)
	s.QuizPrompts = []Prompt{{Slug: "basics", Title: "Basics", Body: "Quiz me on this file."}}
	if _, err := c.RequestQuiz(s, checksCtx("requestQuiz", map[string]interface{}{"slug": "basics"})); err != nil {
		t.Fatal(err)
	}
	disk := c.loadCommentsFromDisk()
	if last := disk[len(disk)-1]; !strings.HasPrefix(last.Body, "Quiz me on this file.\n\nScope: the whole change") || last.Request != csv.RequestQuiz {
		t.Fatalf("the quiz request isn't marked on disk: %+v", last)
	}
}

// TestQuizQuestions (#115 A′5): a file shows the questions of the last quiz that
// asks about it; two files with a question on the same line each show only their
// own; a legacy per-file quiz still shows; and numbering follows the drawer.
func TestQuizQuestions(t *testing.T) {
	q := func(id, file string, line int) Question {
		return Question{ID: id, File: file, Kind: QuestionKindLine, Probe: ProbeConsequence, FromLine: line, ToLine: line, Side: "new", AnchorStatus: quizAnchorOK}
	}
	s := PrereviewState{
		Files: []gitdiff.FileEntry{{Path: "b.go", Status: "M"}, {Path: "a.go", Status: "M"}, {Path: "c.go", Status: "M"}},
		Quizzes: []Quiz{
			{ID: "legacy-c", File: "c.go", Questions: []Question{{ID: "q1", Kind: QuestionKindLine, Probe: ProbeConsequence, FromLine: 2, ToLine: 2, Side: "new"}}},
			{ID: "old-a", File: "a.go", Questions: []Question{q("q1", "", 7)}},
			{ID: "whole", Questions: []Question{q("q1", "a.go", 5), q("q2", "b.go", 5), q("q3", "a.go", 1)}},
		},
		SelectedFile: "a.go",
	}
	var got []string
	for _, it := range s.allQuizItems() {
		got = append(got, fmt.Sprintf("%d:%s:%s:%s:L%d", it.Num, it.File, it.QuizID, it.ID, it.FromLine))
	}
	// Drawer order is b, a, c; a.go's old quiz is replaced by the newer one.
	want := "1:b.go:whole:q2:L5 2:a.go:whole:q3:L1 3:a.go:whole:q1:L5 4:c.go:legacy-c:q1:L2"
	if strings.Join(got, " ") != want {
		t.Errorf("all questions =\n  %s\nwant\n  %s", strings.Join(got, " "), want)
	}
	// The open file renders only its own, though b.go also has a question on L5.
	byLine := s.QuizByEndLine()
	if len(byLine[5]) != 1 || byLine[5][0].File != "a.go" {
		t.Errorf("a.go's line 5 shows %+v, want only a.go's question", byLine[5])
	}
	if n, _, _ := s.quizTally(); n != 4 {
		t.Errorf("the count is the whole change's: %d, want 4", n)
	}
	s.SingleFile = "c.go"
	if got, _, _ := s.quizTally(); got != 1 {
		t.Errorf("a single-file review shows its file's questions only: %d, want 1", got)
	}
}

// TestLoadQuizzesWholeChange: a quiz with no file loads when every question names
// one, and is dropped when any doesn't.
func TestLoadQuizzesWholeChange(t *testing.T) {
	path := filepath.Join(t.TempDir(), QuizFileName)
	writeQuizFile(t, path, `{"id":"ok","questions":[{"id":"q1","file":"a.go"},{"id":"q2","file":"b.go"}]}
{"id":"bad","questions":[{"id":"q1","file":"a.go"},{"id":"q2"}]}
`)
	got := loadQuizzes(path)
	if len(got) != 1 || got[0].ID != "ok" {
		t.Fatalf("loaded %+v, want only the quiz whose every question names a file", got)
	}
}

// TestValidateQuizWholeChange: without a quiz file, each question needs its own,
// inside the repo.
func TestValidateQuizWholeChange(t *testing.T) {
	base := func() Quiz {
		return NormalizeQuiz(Quiz{Questions: []Question{{File: "a.go", Probe: ProbeConsequence, Prompt: "p", Options: []string{"x", "y"}, Why: "w", FromLine: 1}}})
	}
	if err := ValidateQuiz(base()); err != nil {
		t.Fatalf("a whole-change quiz was rejected: %v", err)
	}
	q := base()
	q.Questions[0].File = ""
	if err := ValidateQuiz(q); err == nil || !strings.Contains(err.Error(), `missing "file"`) {
		t.Errorf("no file anywhere: err %v", err)
	}
	q = base()
	q.Questions[0].File = "../x.go"
	if err := ValidateQuiz(q); err == nil || !strings.Contains(err.Error(), "relative to the repo") {
		t.Errorf("escaping path: err %v", err)
	}
}

// TestQuizResultsWholeChange: one row per quiz, file "" for the whole change, and
// totals that count only the review's scope.
func TestQuizResultsWholeChange(t *testing.T) {
	s := PrereviewState{
		Quizzes: []Quiz{{ID: "w", Questions: []Question{
			{ID: "q1", File: "a.go", Answer: 0}, {ID: "q2", File: "b.go", Answer: 1},
		}}},
		QuizAnswers: map[string]QuizAnswer{answerKey("w", "q2"): {QuizID: "w", QuestionID: "q2", Choice: 1}},
	}
	// Answers and Threads are empty here: the questions have no options, and no thread.
	if got := fmt.Sprint(s.QuizResults(soloTaker(s))); got != "[{ w  true 1 2 [] []}]" {
		t.Errorf("results = %s, want [{ w  true 1 2 [] []}]", got)
	}
	s.SingleFile = "a.go"
	if got := fmt.Sprint(s.QuizResults(soloTaker(s))); got != "[{ w  false 0 1 [] []}]" {
		t.Errorf("single-file results = %s, want [{ w  false 0 1 [] []}]", got)
	}
}

// TestQuizPending: the request row makes it pending, until a quiz written at or
// after the request arrives, or the agent marks the request done.
func TestQuizPending(t *testing.T) {
	asked := time.Date(2026, 11, 22, 12, 0, 0, 0, time.UTC)
	s := PrereviewState{Comments: []Comment{{ID: "r", File: "a.go", Request: csv.RequestQuiz, Created: asked}}}
	if !s.QuizPending() {
		t.Fatal("an open quiz request must read pending")
	}
	s.Quizzes = []Quiz{{ID: "old", File: "a.go", CreatedAt: "2026-11-22T11:00:00Z"}}
	if !s.QuizPending() {
		t.Error("a quiz from before the request doesn't answer it")
	}
	s.Quizzes = append(s.Quizzes, Quiz{ID: "new", CreatedAt: "2026-11-22T12:00:00Z"})
	if s.QuizPending() {
		t.Error("a quiz written after the request answers it")
	}
	s.Quizzes = nil
	s.Comments[0].Processed = true
	if s.QuizPending() {
		t.Error("a request the agent marked done is no longer pending")
	}
}

// TestQuizResults_AnswersAndThreads (P6): the snapshot's quiz row carries each
// answer's picked option and whether it was right, and a question whose thread
// ends with the reviewer, so the agent can answer it.
func TestQuizResults_AnswersAndThreads(t *testing.T) {
	s := PrereviewState{
		Quizzes: []Quiz{{ID: "z", File: "a.go", Questions: []Question{
			{ID: "q1", Options: []string{"yes", "no"}, Answer: 0},
			{ID: "q2", Options: []string{"red", "blue"}, Answer: 1},
		}}},
		QuizAnswers: map[string]QuizAnswer{
			answerKey("z", "q1"): {QuizID: "z", QuestionID: "q1", Choice: 1},
		},
		ThreadEntries: []ThreadEntry{{TargetID: QuizThreadID("z", "q2"), Author: AuthorReviewer, Body: "option 2 is ambiguous", At: 1}},
	}
	r := s.QuizResults(soloTaker(s))
	if len(r) != 1 {
		t.Fatalf("results = %+v", r)
	}
	if a := r[0].Answers; len(a) != 1 || a[0].Question != "q1" || a[0].Picked != "no" || a[0].Correct {
		t.Errorf("answers = %+v, want q1 picked no, wrong", a)
	}
	if th := r[0].Threads; len(th) != 1 || th[0].Question != "q2" || th[0].Thread[0].Body != "option 2 is ambiguous" {
		t.Errorf("threads = %+v, want q2's reply", th)
	}
	if n := s.AwaitingReplyCount(); n != 1 {
		t.Errorf("AwaitingReplyCount = %d, want the quiz reply counted", n)
	}
}
