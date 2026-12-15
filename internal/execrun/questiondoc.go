package execrun

import (
	"strings"
	"unicode/utf8"

	"github.com/livetemplate/handcar/internal/library"
	"github.com/livetemplate/handcar/internal/review"
)

// A question card on a phone holds a few lines. A prompt longer than
// maxPrompt goes, in full, into questionsFile on the run's page; the card
// keeps its first line and its question, and links to the page. The page
// lists the answers under the prompt, so the reviewer can decide there, and
// sends them back to the card to pick one.
const (
	maxPrompt     = 280
	questionsFile = "questions.md"
	questionsDoc  = "/_run/questions"
	// shortLine is how much of the first line a shortened prompt keeps.
	shortLine = 160
)

// fitQuestions shortens each prompt in sets that is longer than maxPrompt and
// writes the prompts in full to questionsFile. Only the answer options and the
// card's id are what the run reads back, so a shorter prompt changes nothing
// the run decides.
func (d Deps) fitQuestions(r *Run, sets ...*review.QuestionSet) error {
	var doc strings.Builder
	for _, q := range sets {
		if q == nil {
			continue
		}
		for i := range q.Steps {
			s := &q.Steps[i]
			if utf8.RuneCountInString(s.Prompt) <= maxPrompt {
				continue
			}
			short := shortPrompt(s.Prompt)
			doc.WriteString("## " + short + "\n\n" + asMarkdown(s.Prompt) + "\n\n" + answersMarkdown(*s))
			s.Prompt, s.Doc = short, questionsDoc
		}
	}
	if doc.Len() == 0 {
		return nil
	}
	return library.WriteFileAtomic(d.path(r, questionsFile), []byte("# Questions in full\n\n"+doc.String()), 0o600)
}

// answersMarkdown lists step s's answers as the card shows them: each label,
// the one the agent recommends, and what picking it does.
func answersMarkdown(s review.QuestionStep) string {
	if len(s.Options) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("**Answers**\n\n")
	for i, o := range s.Options {
		b.WriteString("- **" + o.Label + "**")
		if s.Recommended != nil && *s.Recommended == i {
			b.WriteString(" (recommended)")
		}
		if o.Detail != "" {
			b.WriteString(": " + o.Detail)
		}
		b.WriteString("\n")
	}
	b.WriteString("\n")
	return b.String()
}

// shortPrompt is the prompt's first line, cut at a word to shortLine, and its
// last line when that is the question itself.
func shortPrompt(p string) string {
	lines := strings.Split(strings.TrimSpace(p), "\n")
	first := strings.TrimSuffix(strings.TrimSpace(lines[0]), ":")
	if utf8.RuneCountInString(first) > shortLine {
		cut := string([]rune(first)[:shortLine])
		if i := strings.LastIndex(cut, " "); i > 0 {
			cut = cut[:i]
		}
		first = strings.TrimRight(cut, " ,;:.") + "…"
	}
	if !strings.HasSuffix(first, ".") && !strings.HasSuffix(first, "…") && !strings.HasSuffix(first, "?") {
		first += "."
	}
	// The question often ends the prompt, after the long part.
	last := strings.TrimSpace(lines[len(lines)-1])
	if len(lines) > 1 && strings.HasSuffix(last, "?") && utf8.RuneCountInString(last) <= shortLine {
		return first + " " + last
	}
	if i := strings.LastIndex(p, ". "); i > 0 && strings.HasSuffix(p, "?") {
		if q := strings.TrimSpace(p[i+1:]); utf8.RuneCountInString(q) <= shortLine && !strings.HasPrefix(p, q) {
			return first + " " + q
		}
	}
	return first
}

// asMarkdown keeps a prompt's lines apart on the page: the cards draw "•"
// lines as a list, and Markdown would join them into one paragraph.
func asMarkdown(p string) string {
	lines := strings.Split(p, "\n")
	for i, l := range lines {
		if rest, ok := strings.CutPrefix(strings.TrimSpace(l), "• "); ok {
			lines[i] = "- " + rest
		} else if l != "" && i+1 < len(lines) && lines[i+1] != "" {
			lines[i] = l + "  " // a line break, not a new paragraph
		}
	}
	return strings.Join(lines, "\n")
}
