package execrun

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

// A plan's "## Guards" section says, for each promise the plan makes about
// safety, what enforces it: a test, a file, a command, exec itself, or the
// agent. exec checks the section, so a promise that rests on the agent's good
// behaviour is shown as that, and a test the plan names is one that exists, or
// one the work adds.

// guardsHeading opens the section.
const guardsHeading = "## Guards"

// Guard is one row of the section.
type Guard struct{ Promise, By string }

var backticked = regexp.MustCompile("`([^`]+)`")

// planGuards reads the section's table rows, under their header.
func planGuards(plan string) []Guard {
	var out []Guard
	in, header := false, true
	for _, line := range strings.Split(plan, "\n") {
		t := strings.TrimSpace(line)
		if strings.HasPrefix(t, "#") {
			in, header = strings.EqualFold(t, guardsHeading), true
			continue
		}
		if !in || !strings.HasPrefix(t, "|") {
			continue
		}
		cells := strings.Split(strings.Trim(t, "|"), "|")
		if len(cells) < 2 || strings.Trim(cells[0], " -:") == "" {
			continue // the rule under the header
		}
		if header {
			header = false
			continue
		}
		out = append(out, Guard{Promise: strings.TrimSpace(cells[0]), By: strings.TrimSpace(cells[1])})
	}
	return out
}

// guardsCheck sorts the rows: the problems to send the plan back with, the
// promises left to the agent, and the names the work says it adds. exists
// says whether a name is in the code.
func guardsCheck(rows []Guard, exists func(string) bool) (problems, agent, planned []string) {
	for _, g := range rows {
		by := strings.ToLower(g.By)
		switch {
		case strings.Contains(by, "the agent"):
			agent = append(agent, g.Promise)
			continue
		case regexp.MustCompile(`\b(exec|prereview)\b`).MatchString(by) && !strings.Contains(g.By, "`"):
			continue
		}
		names := backticked.FindAllStringSubmatch(g.By, -1)
		if len(names) == 0 {
			problems = append(problems, "Say what enforces \""+g.Promise+"\" in the Guards table: a test or a file in backticks (with \"new\" before one the work adds), a command in backticks, exec, or the agent.")
			continue
		}
		for _, m := range names {
			name := m[1]
			switch {
			case strings.Contains(name, " "):
				// A command: the reviewer reads it, and the goal's checks run commands.
			case strings.HasPrefix(by, "new "):
				planned = append(planned, name)
			case !exists(name):
				problems = append(problems, "`"+name+"` in the Guards table is not in the code. If the work adds it, write \"new\" before it.")
			}
		}
	}
	return problems, agent, planned
}

// inCode reports whether name is in the code in dirs: a path that exists, or
// a word git finds in a file it does not ignore, committed or not: the work
// is not committed until after the code review.
func inCode(ctx context.Context, dirs []string, name string) bool {
	for _, dir := range dirs {
		if strings.ContainsAny(name, "/.") {
			if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(name))); err == nil {
				return true
			}
		}
		if exec.CommandContext(ctx, "git", "-C", dir, "grep", "-q", "--untracked", "-w", "-F", "-e", name).Run() == nil {
			return true
		}
	}
	return false
}

// guardDirs is where a plan's names are looked up: the run's worktrees, or
// before it has them, the checkouts the plan lists.
func guardDirs(r *Run, plan string) []string {
	var dirs []string
	if r.Workspace != "" && r.Dir() == "" {
		for _, n := range planRepositories(plan) {
			dirs = append(dirs, filepath.Join(r.Workspace, n))
		}
		return dirs
	}
	for _, st := range r.Repos() {
		if st.Worktree != "" {
			dirs = append(dirs, st.Worktree)
		}
	}
	return dirs
}

// checkGuards checks a drafted plan's Guards section. Its problems send the
// plan back once, as the reviewer's checks do; the promises left to the agent
// and the names the work adds are kept for the review and the build.
func (d Deps) checkGuards(ctx context.Context, r *Run, plan string) []string {
	dirs := guardDirs(r, plan)
	problems, agent, planned := guardsCheck(planGuards(plan), func(n string) bool { return inCode(ctx, dirs, n) })
	r.AgentGuards, r.PlannedGuards = agent, planned
	const key = "plan.md: Guards"
	if len(problems) == 0 {
		delete(r.Findings, key)
		return nil
	}
	if !contains(r.SentBack, key) {
		r.SentBack = append(r.SentBack, key)
		return problems
	}
	if r.Findings == nil {
		r.Findings = map[string][]string{}
	}
	r.Findings[key] = problems
	return nil
}

// missingPlanned is each name the plan said the work adds, and it has not.
func missingPlanned(ctx context.Context, r *Run) []string {
	var dirs, out []string
	for _, st := range r.Repos() {
		dirs = append(dirs, st.Worktree)
	}
	for _, n := range r.PlannedGuards {
		if !inCode(ctx, dirs, n) {
			out = append(out, n)
		}
	}
	return out
}

// upToAgent is the promises the plan leaves to the agent, for the banner:
// empty when there are none.
func (r *Run) upToAgent() string {
	if len(r.AgentGuards) == 0 {
		return ""
	}
	var spans []string
	for _, g := range r.AgentGuards {
		spans = append(spans, inertSpan(g)) // the agent wrote these
	}
	return " **Up to the agent**, with nothing to enforce it: " + strings.Join(spans, "; ") + "."
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}
