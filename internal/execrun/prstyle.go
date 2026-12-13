package execrun

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"github.com/livetemplate/handcar/internal/library"
	"github.com/livetemplate/handcar/internal/review"
	"github.com/livetemplate/handcar/internal/storedir"
)

// How a repository's pull requests are written: prereview's guide for the
// people who review it, the repository's own template, or a command that
// writes the guide. Asked the first time a run uses the repository, as a
// question of its own on the goal and plan page, and kept in the user's
// library: writing it into the repository would put an unrelated change in
// the pull request.

const (
	repoSettingsFile = "exec-repos.json"
	// besideQuestion opens the id of a question that stands beside a page's
	// other questions; it closes only earlier ones of its own family.
	besideQuestion = ownQuestion + "page-"
	prQuestion     = besideQuestion + "pr-style-"
	styleGuide     = "prereview's guide"
	styleTemplate  = "The repository's template: "
	styleCommand   = "A command that writes it"
)

// RepoSettings is what the user chose for one repository.
type RepoSettings struct {
	// PR is "guide", "template:<path>" or "command:<command>".
	PR string `json:"pr,omitempty"`
	// Send is how its changes are sent: "github", "push" or
	// "commands:<the commands>" (send.go).
	Send string `json:"send,omitempty"`
	// Host is the adapter for its git host: "gh", "none", or empty for the
	// built-in one when it serves the remote (forge.go).
	Host string `json:"host,omitempty"`
	// Release is the command that releases it, or "none" (release.go), and
	// Published a check that succeeds once a release is out.
	Release   string `json:"release,omitempty"`
	Published string `json:"published,omitempty"`
	// Rules are the house rules the last approved plan here listed.
	Rules []HouseRule `json:"rules,omitempty"`
}

// repoRef is a repository a run's plan names, by its checkout.
type repoRef struct{ Name, Dir string }

// planRepos is the repositories a plan's run will change: those the plan
// lists in a workspace, else the run's own.
func planRepos(r *Run, plan string) []repoRef {
	var refs []repoRef
	if r.Workspace != "" && r.Dir() == "" {
		for _, n := range planRepositories(plan) {
			refs = append(refs, repoRef{n, filepath.Join(r.Workspace, n)})
		}
		return refs
	}
	for _, st := range r.Repos() {
		refs = append(refs, repoRef{filepath.Base(st.Repo), st.Repo})
	}
	return refs
}

// repoKey names a repository the same way in every run: its remote's
// address, else its folder.
func repoKey(ctx context.Context, dir string) string {
	if url, err := git(ctx, dir, "remote", "get-url", "origin"); err == nil && url != "" {
		return url
	}
	abs, _ := filepath.Abs(dir)
	return abs
}

func loadRepoSettings(lib string) map[string]RepoSettings {
	return loadLibJSON[map[string]RepoSettings](lib, repoSettingsFile)
}

// loadLibJSON reads the library's JSON file name into a T; missing or broken
// gives T's zero value.
func loadLibJSON[T any](lib, name string) T {
	var v T
	if data, err := os.ReadFile(filepath.Join(lib, name)); err == nil {
		_ = json.Unmarshal(data, &v)
	}
	return v
}

// saveLibJSON writes v as the library's JSON file name.
func saveLibJSON(lib, name string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return library.WriteFileAtomic(filepath.Join(lib, name), append(data, '\n'), 0o600)
}

// prTemplates are where a repository keeps its pull request template.
var prTemplates = []string{".github/pull_request_template.md", ".github/PULL_REQUEST_TEMPLATE.md", "docs/pull_request_template.md", "pull_request_template.md"}

// committedFile is path as committed in the checkout at dir: never the run's
// worktree, where the agent could change it.
func committedFile(ctx context.Context, dir, path string) (string, bool) {
	out, err := gitRaw(ctx, dir, nil, "show", "HEAD:"+path)
	return string(out), err == nil
}

// committedConfig returns the repository config as committed at HEAD:
// .handcar.yml, or .prereview.yml when there is none.
func committedConfig(ctx context.Context, dir string) (string, bool) {
	for _, name := range storedir.Configs {
		if data, ok := committedFile(ctx, dir, name); ok {
			return data, true
		}
	}
	return "", false
}

func findTemplate(ctx context.Context, dir string) string {
	for _, p := range prTemplates {
		if _, ok := committedFile(ctx, dir, p); ok {
			return p
		}
	}
	return ""
}

// styleStep is the question step for the repository known by key: the
// answer is bound to the repository, never to its place in a list that could
// change between the question and the approval.
func styleStep(key string) string { return "repo-" + hashBytes([]byte(key))[:12] }

// prStyleQuestion asks, for each repository with no choice kept yet, how its
// pull requests are written. Nil when every one has a choice.
func (d Deps) prStyleQuestion(ctx context.Context, r *Run, plan string) (*review.QuestionSet, map[string]string) {
	if !r.M3 || d.Library == "" {
		return nil, nil
	}
	kept := loadRepoSettings(d.Library)
	keys := map[string]string{} // step id → the repository's key
	var steps []review.QuestionStep
	var ids []string
	for _, ref := range planRepos(r, plan) {
		key := repoKey(ctx, ref.Dir)
		if kept[key].PR != "" {
			continue
		}
		opts := []review.QuestionOption{{Label: styleGuide, Detail: "For the people who review it: what changed and why, the order to read it in, what to check by hand."}}
		if t := findTemplate(ctx, ref.Dir); t != "" {
			opts = append(opts, review.QuestionOption{Label: styleTemplate + t, Detail: "The agent fills it in, keeping each heading."})
		}
		opts = append(opts, review.QuestionOption{Label: styleCommand, Detail: "Pick Something else below and type it. prereview runs it after the commit and adds what it prints."})
		rec := 0
		keys[styleStep(key)] = key
		steps = append(steps, review.QuestionStep{ID: styleStep(key), Header: ref.Name,
			Prompt: "How are pull requests written in " + ref.Name + "? Asked once; the answer is kept for later runs.", Options: opts, Recommended: &rec})
		ids = append(ids, ref.Name)
	}
	if steps == nil {
		return nil, nil
	}
	return &review.QuestionSet{ID: prQuestion + hashBytes([]byte(strings.Join(ids, "\n")))[:8], File: approvalFile, NoWork: true,
		Kind: review.QuestionKindFile, Steps: steps}, keys
}

// keepPRStyles records the answers to the question on store, each for the
// repository its step was asked about (keys, from prStyleQuestion). A step
// left unanswered keeps nothing, and is asked again next time.
func (d Deps) keepPRStyles(store string, q *review.QuestionSet, keys map[string]string) error {
	if q == nil {
		return nil
	}
	kept := loadRepoSettings(d.Library)
	if kept == nil {
		kept = map[string]RepoSettings{}
	}
	changed := false
	for _, st := range q.Steps {
		picked, typed, err := d.Reviews.StepAnswer(store, q.ID, st.ID)
		if err != nil {
			return err
		}
		style := ""
		switch {
		case strings.TrimSpace(typed) != "":
			style = "command:" + strings.TrimSpace(typed)
		case len(picked) > 0 && picked[0] == styleGuide:
			style = "guide"
		case len(picked) > 0 && strings.HasPrefix(picked[0], styleTemplate):
			style = "template:" + strings.TrimPrefix(picked[0], styleTemplate)
		}
		if key := keys[st.ID]; style != "" && key != "" {
			s := kept[key] // its way to send, if kept, stays
			s.PR = style
			kept[key] = s
			changed = true
		}
	}
	if !changed {
		return nil
	}
	return saveLibJSON(d.Library, repoSettingsFile, kept)
}

// prStyle is the kept choice for the repository r is on: "guide" when there
// is none.
func (d Deps) prStyle(ctx context.Context, r *Run) string {
	if d.Library == "" {
		return "guide"
	}
	if s := loadRepoSettings(d.Library)[repoKey(ctx, r.Repo)].PR; s != "" {
		return s
	}
	return "guide"
}

// guideFor is what the commit task says about writing the pull request text.
func (d Deps) guideFor(ctx context.Context, r *Run) string {
	if !r.M3 {
		return ""
	}
	style := d.prStyle(ctx, r)
	switch {
	case strings.HasPrefix(style, "template:"):
		path := strings.TrimPrefix(style, "template:")
		body, _ := committedFile(ctx, r.Repo, path)
		return "The repository's pull request template, " + path + ", is below. Follow it: keep each of its headings, in its order, and fill in each one.\n\n" + fenced("markdown", body)
	case strings.HasPrefix(style, "command:"):
		return "Write the title and a short description. prereview then runs the reviewer's command `" + inertCode(strings.TrimPrefix(style, "command:")) + "` and adds what it prints below your text."
	}
	return "Write the description as a guide for the people who review the pull request, in this order: what changed and why; the order to read the change in, file by file; what to check by hand; and how it was checked."
}

// prTextProblem checks a pull request text against its repository's style,
// and runs a guide command, adding what it prints. It returns the text to use,
// and what to send the text back with.
func (d Deps) prTextProblem(ctx context.Context, r *Run, name, text string) (string, []string) {
	if !r.M3 {
		return text, nil
	}
	style := d.prStyle(ctx, r)
	switch {
	case strings.HasPrefix(style, "template:"):
		body, _ := committedFile(ctx, r.Repo, strings.TrimPrefix(style, "template:"))
		var missing []string
		for _, line := range strings.Split(body, "\n") {
			if h := strings.TrimSpace(line); strings.HasPrefix(h, "#") && !strings.Contains(text, h) {
				missing = append(missing, h)
			}
		}
		if missing != nil {
			return text, r.sendBackOnce(name+": template", []string{"The text leaves out the template's headings: " + strings.Join(missing, "; ") + "."})
		}
		r.sendBackOnce(name+": template", nil)
	case strings.HasPrefix(style, "command:"):
		out, err := runCheck(ctx, r.Worktree, strings.TrimPrefix(style, "command:"), r.checkLimit(), nil)
		if err != nil {
			d.Store.record(r.ID, Entry{Note: "The pull request guide command failed; the text is the agent's alone."})
			return text, nil
		}
		if out = strings.TrimSpace(out); out == "" || strings.Contains(text, out) {
			return text, nil // nothing to add, or added on an earlier pass
		}
		return strings.TrimSpace(text) + "\n\n" + out + "\n", nil
	}
	return text, nil
}

// updateRepoSettings loads the kept settings, lets change edit them, and saves
// them when change reports it changed something.
func updateRepoSettings(lib string, change func(map[string]RepoSettings) (bool, error)) error {
	kept := loadRepoSettings(lib)
	if kept == nil {
		kept = map[string]RepoSettings{}
	}
	if changed, err := change(kept); err != nil || !changed {
		return err
	}
	return saveLibJSON(lib, repoSettingsFile, kept)
}
