package execrun

import (
	"os"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/livetemplate/handcar/internal/review"
)

// A card whose prompt is too long for a phone keeps a short line and its
// question, links to the run's page, and the page holds the prompt in full
// with the card's answers under it.
// Its id and options, which the run reads back, are unchanged.
func TestFitQuestions_LongPromptMovesToTheRunPage(t *testing.T) {
	d := Deps{Store: newStore(t)}
	r := &Run{ID: "r-1"}
	if err := os.MkdirAll(d.Store.Dir(r.ID), 0o700); err != nil {
		t.Fatal(err)
	}
	long := BriefCard{Rule: "more", File: "go.mod", Text: "• Plan change: " + strings.Repeat("the branch was already at v0.32.0 ", 8) + "\n• Left: make test fails in ./e2e when E2E_BASE_URL is unset."}
	short := BriefCard{Rule: "new dependency", File: "go.mod", Line: 10, Side: "new", Text: "This line adds a dependency."}
	q1, q2 := long.question(), short.question()
	q1.ID, q2.ID = "a", "b"
	before := q1
	before.Steps = append([]review.QuestionStep(nil), q1.Steps...)
	shortPrompt := q2.Steps[0].Prompt

	if err := d.fitQuestions(r, nil, &q1, &q2); err != nil {
		t.Fatal(err)
	}
	got := q1.Steps[0]
	if got.Prompt != "More for you to judge. Fine as is?" || got.Doc != questionsDoc {
		t.Errorf("the long card = %q, doc %q", got.Prompt, got.Doc)
	}
	if q1.ID != before.ID || len(got.Options) != len(before.Steps[0].Options) || got.Options[1].Label != briefChange {
		t.Errorf("the card's id or options changed: %+v", q1)
	}
	if err := review.ValidateQuestionSet(q1); err != nil {
		t.Errorf("the shortened card is not valid: %v", err)
	}
	if q2.Steps[0].Prompt != shortPrompt || q2.Steps[0].Doc != "" {
		t.Errorf("a short card was changed: %+v", q2.Steps[0])
	}
	page, err := os.ReadFile(d.path(r, questionsFile))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"## More for you to judge. Fine as is?", "- Plan change: the branch", "- Left: make test fails", "**Answers**", "- **" + briefFine + "**", "- **" + briefChange + "**"} {
		if !strings.Contains(string(page), want) {
			t.Errorf("the page lacks %q:\n%s", want, page)
		}
	}
}

// A long first line is cut at a word, and a question that ends a paragraph
// is kept.
func TestShortPrompt(t *testing.T) {
	p := "Paused on #597 · " + strings.Repeat("a long reason ", 30) + "here. Merge it now?"
	got := shortPrompt(p)
	if !strings.Contains(got, "…") || !strings.HasSuffix(got, " Merge it now?") || utf8.RuneCountInString(got) > shortLine+20 {
		t.Errorf("shortPrompt = %q", got)
	}
	if got := shortPrompt("One line"); got != "One line." {
		t.Errorf("shortPrompt = %q", got)
	}
}

// A question links only to a page of the run.
func TestQuestionDoc_OnlyTheRunsPages(t *testing.T) {
	q := BriefCard{Rule: "x", File: "a.go", Text: "y"}.question()
	q.ID = "a"
	for doc, ok := range map[string]bool{"/_run/questions": true, "https://evil.example/": false, "javascript:alert(1)": false, "/_run/../s/x": false, "//evil.example": false} {
		q.Steps[0].Doc = doc
		if err := review.ValidateQuestionSet(q); (err == nil) != ok {
			t.Errorf("doc %q: err %v", doc, err)
		}
	}
}

// At the code review, with the run's page, the agent's long decisions reach
// the review as a short card with a link, and the run's page holds them.
func TestFitQuestions_AtTheCodeReview(t *testing.T) {
	s, r := toBuild(t, buildGoal)
	s.page = true
	work(t, r, "done.txt", "ok\n")
	work(t, r, "login.go", "package login\n\nfunc f() { //nolint\n}\n")
	s.write(decisionsFile, "- "+strings.Repeat("A long note that names no line, ", 12)+"\n- Another note with no line.\n")
	s.call(true)
	var more *review.QuestionStep
	for i, q := range s.reviews.asked {
		if strings.HasPrefix(q.ID, besideQuestion+"brief-") && q.Steps[0].Doc != "" {
			more = &s.reviews.asked[i].Steps[0]
		}
	}
	if more == nil || more.Prompt != "More for you to judge. Fine as is?" {
		t.Fatalf("no short card with a link: %+v", s.reviews.asked)
	}
	if page := s.read(questionsFile); !strings.Contains(page, "- Another note with no line.") {
		t.Errorf("the run's page = %q", page)
	}
}
