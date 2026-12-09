package execrun

import (
	"context"
	"fmt"
	"os"
	"regexp"
	"strings"
)

// A team works by rules and tools exec cannot know: a CLAUDE.md, a style
// guide, a review checklist, a check skill like /simplify, a skill that makes
// a change request. The plan task finds them (for everyone; nothing guesses
// where the run is) and lists them in the plan's "House rules" table, with
// when each applies. The reviewer confirms the list by approving the plan; the
// approved rows are fixed then and kept for the repository, for later runs to
// start from. Build follows the build rows; the check rows run before the code
// review, and exec takes the work to the reviewer only once the record names
// each; the sending rows go to the task that writes the change request.

// HouseRule is one approved row: the rule or skill, where it was found, and
// when it applies (whenBuild, whenReview or whenSend).
type HouseRule struct {
	Rule  string `json:"rule"`
	Where string `json:"where,omitempty"`
	When  string `json:"when"`
}

const (
	whenBuild  = "build"
	whenReview = "before the code review"
	whenSend   = "before sending"
	// houseChecksFile is where the agent records what each check rule found.
	houseChecksFile = "house-checks.md"
)

// planTable is the rows of the first Markdown table in the plan's part headed
// name, without its header, each as its trimmed cells.
func planTable(plan, name string) [][]string {
	var out [][]string
	header := true
	for _, line := range planSection(plan, name) {
		t := strings.TrimSpace(line)
		if !strings.HasPrefix(t, "|") {
			continue
		}
		cells := strings.Split(strings.Trim(t, "|"), "|")
		if strings.Trim(cells[0], " -:") == "" {
			continue // the rule under the header
		}
		if header {
			header = false
			continue
		}
		for i := range cells {
			cells[i] = strings.TrimSpace(cells[i])
		}
		out = append(out, cells)
	}
	return out
}

// planRules is the plan's "House rules" table. A row's When is read loosely:
// one that speaks of review is whenReview, of sending whenSend, else whenBuild.
func planRules(plan string) []HouseRule {
	var out []HouseRule
	for _, c := range planTable(plan, "House rules") {
		if len(c) < 3 || c[0] == "" {
			continue
		}
		when := strings.ToLower(c[2])
		switch {
		case strings.Contains(when, "review"):
			when = whenReview
		case strings.Contains(when, "send"):
			when = whenSend
		default:
			when = whenBuild
		}
		out = append(out, HouseRule{Rule: c[0], Where: c[1], When: when})
	}
	return out
}

// rulesFor is the approved rules that apply when, one per line.
func (r *Run) rulesFor(when string) string {
	var lines []string
	for _, h := range r.Rules {
		if h.When == when {
			line := "- " + h.Rule
			if h.Where != "" {
				line += " (" + h.Where + ")"
			}
			lines = append(lines, line)
		}
	}
	return strings.Join(lines, "\n")
}

var recordHeadingRE = regexp.MustCompile(`(?m)^##\s+(.+?)\s*$`)

// missingChecks is the check rules the record has no "## <rule>" part for.
func missingChecks(record string, rules []HouseRule) []string {
	var headings []string
	for _, m := range recordHeadingRE.FindAllStringSubmatch(record, -1) {
		headings = append(headings, strings.ToLower(strings.Trim(m[1], "` ")))
	}
	var missing []string
	for _, h := range rules {
		if h.When != whenReview {
			continue
		}
		name := strings.ToLower(strings.Trim(h.Rule, "` "))
		found := false
		for _, got := range headings {
			if strings.Contains(got, name) || strings.Contains(name, got) && got != "" {
				found = true
				break
			}
		}
		if !found {
			missing = append(missing, h.Rule)
		}
	}
	return missing
}

// houseChecksProblem is why the work cannot go to the code review yet: a check
// rule the record does not answer. "" when every one is.
func (d Deps) houseChecksProblem(r *Run) string {
	if r.rulesFor(whenReview) == "" {
		return ""
	}
	data, _ := os.ReadFile(d.path(r, houseChecksFile))
	missing := missingChecks(string(data), r.Rules)
	if missing == nil {
		return ""
	}
	return fmt.Sprintf("The approved house rules say these run before the code review, and %s has no part headed with their name: %s. Run each on your change, fix what it reports, and record what it found and what you changed.", d.path(r, houseChecksFile), strings.Join(missing, ", "))
}

// keepRules keeps the approved rules for each repository of the run, for the
// next plan there to start from.
func (d Deps) keepRules(ctx context.Context, r *Run) error {
	if len(r.Rules) == 0 || d.Library == "" {
		return nil
	}
	return updateRepoSettings(d.Library, func(kept map[string]RepoSettings) (bool, error) {
		for _, st := range r.Repos() {
			key := repoKey(ctx, st.Repo)
			s := kept[key]
			s.Rules = r.Rules
			kept[key] = s
		}
		return true, nil
	})
}

// knownRules is the rules kept from earlier runs in the run's repositories,
// one per line, for the plan task to check; "" for none.
func (d Deps) knownRules(ctx context.Context, r *Run) string {
	if !r.M4 || d.Library == "" {
		return ""
	}
	kept := loadRepoSettings(d.Library)
	seen := map[string]bool{}
	var lines []string
	dirs := []string{r.Repo}
	if r.Workspace != "" && r.Repo == "" {
		dirs = nil
		for _, name := range Repositories(r.Workspace) {
			dirs = append(dirs, r.Workspace+"/"+name)
		}
	}
	for _, dir := range dirs {
		if dir == "" {
			continue
		}
		for _, h := range kept[repoKey(ctx, dir)].Rules {
			line := "| " + h.Rule + " | " + h.Where + " | " + h.When + " |"
			if !seen[line] {
				seen[line] = true
				lines = append(lines, line)
			}
		}
	}
	return strings.Join(lines, "\n")
}

// houseChecksFor is the record's path when the run has check rules; "" if not.
func houseChecksFor(d Deps, r *Run) string {
	if r.rulesFor(whenReview) == "" {
		return ""
	}
	return d.path(r, houseChecksFile)
}
