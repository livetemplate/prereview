package execrun

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/livetemplate/prereview/internal/library"
	"github.com/livetemplate/prereview/internal/review"
	"gopkg.in/yaml.v3"
)

// The last review carries a quiz the agent writes on the decisions in the
// change. Every question must be answered before the push; with the setting
// `quiz: block` every answer must also be right. The agent writes the quiz,
// exec holds the push to it.

// quizTries is how many times the last review opens again for a quiz the
// agent did not write, before the push goes on without one.
const quizTries = 2

// quizTask is what the agent is told to do first on the last review, when the
// review at store has no quiz yet; "" when it has one.
func (d Deps) quizTask(r *Run, store, page string) string {
	if !r.M3 || len(review.LoadQuizzes(filepath.Join(store, review.CommentsFileName))) > 0 {
		return ""
	}
	return prompt("quiz", map[string]string{"Decisions": d.path(r, decisionsFile), "Page": page, "Cmd": Command, "Store": store})
}

// quizBlocks reports whether a wrong answer holds the push: a repository's
// `quiz:` in .prereview.yml wins over the reviewer's own setting. It is read
// as committed in the reviewer's checkout, never from the run's worktree,
// where the agent could change it.
func (d Deps) quizBlocks(ctx context.Context, r *Run) bool {
	for _, st := range r.Repos() {
		data, err := gitRaw(ctx, st.Repo, nil, "show", "HEAD:.prereview.yml")
		if err != nil {
			continue
		}
		if cfg, ok := parseRepoConfig(data); ok {
			switch cfg.Quiz {
			case "block":
				return true
			case "show":
				return false
			}
		}
	}
	return d.QuizBlock
}

// quizProblem is why the last review at store cannot be pushed yet, or "".
// It also says when the agent wrote no quiz, until quizTries is used up.
func (d Deps) quizProblem(ctx context.Context, r *Run, store string) string {
	if !r.M3 {
		return ""
	}
	csv := filepath.Join(store, review.CommentsFileName)
	quizzes := review.LoadQuizzes(csv)
	if len(quizzes) == 0 {
		if r.QuizTries++; r.QuizTries > quizTries {
			d.Store.record(r.ID, Entry{Note: "The agent wrote no quiz for the last review; the push went on without one."})
			return ""
		}
		return "The agent has not written the quiz yet. It is asked to again; answer it, then approve."
	}
	answers := review.LoadQuizAnswers(csv)
	block := d.quizBlocks(ctx, r)
	open, wrong := 0, 0
	for _, q := range quizzes {
		for _, qu := range q.Questions {
			a, ok := answers[review.AnswerKey(q.ID, qu.ID)]
			switch {
			case !ok:
				open++
			case block && a.Choice != qu.Answer:
				wrong++
			}
		}
	}
	var parts []string
	if open > 0 {
		parts = append(parts, fmt.Sprintf("%d quiz question%s still to answer", open, library.Plural(open)))
	}
	if wrong > 0 {
		parts = append(parts, fmt.Sprintf("%d answer%s to get right (your setting is quiz: block)", wrong, library.Plural(wrong)))
	}
	if parts == nil {
		return ""
	}
	return "Nothing was pushed: " + strings.Join(parts, ", and ") + ". Then approve."
}

// quizHold reports whether the quiz holds the push of an approved last
// review: it then notes why for the page, which opens again.
func (d Deps) quizHold(ctx context.Context, r *Run) bool {
	problem := d.quizProblem(ctx, r, r.ReviewStore)
	r.QuizNote = problem
	if problem == "" {
		return false
	}
	r.PushApproved = ""
	fmt.Fprintf(d.Out, "QUIZ   %s\n", problem)
	return true
}

// quizNote is the last review's banner line about the quiz, when the review
// opened again for it.
func (r *Run) quizNote() string {
	if r.QuizNote == "" {
		return ""
	}
	return " **" + r.QuizNote + "**"
}

// repoConfig is what exec reads of a repository's .prereview.yml (the file
// main's siteConfig describes in full).
type repoConfig struct {
	External struct {
		Run []string `yaml:"run"`
	} `yaml:"external"`
	Quiz string `yaml:"quiz"`
}

func parseRepoConfig(data []byte) (repoConfig, bool) {
	var cfg repoConfig
	return cfg, yaml.Unmarshal(data, &cfg) == nil
}
