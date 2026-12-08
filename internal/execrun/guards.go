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

// Guard is one row of the section.
type Guard struct{ Promise, By string }

var (
	backticked = regexp.MustCompile("`([^`]+)`")
	byExec     = regexp.MustCompile(`\b(exec|prereview)\b`)
)

// planGuards reads the section's table rows, under their header.
func planGuards(plan string) []Guard {
	var out []Guard
	in, header := false, true
	for _, line := range strings.Split(plan, "\n") {
		if m := headingRE.FindStringSubmatch(line); m != nil {
			in, header = strings.EqualFold(strings.TrimSuffix(m[1], ":"), "Guards"), true
			continue
		}
		t := strings.TrimSpace(line)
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
		case byExec.MatchString(by) && !strings.Contains(g.By, "`"):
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

// inCode is which of names are in the code in dirs: a path that exists, or
// a word git finds in a file it does not ignore, committed or not (the work is
// not committed until after the code review). One git grep per folder.
func inCode(ctx context.Context, dirs, names []string) map[string]bool {
	found := map[string]bool{}
	if len(names) == 0 {
		return found
	}
	args := []string{"grep", "-o", "-h", "-I", "--untracked", "-w", "-F"}
	for _, n := range names {
		args = append(args, "-e", n)
	}
	for _, dir := range dirs {
		for _, n := range names {
			if strings.ContainsAny(n, "/.") {
				if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(n))); err == nil {
					found[n] = true
				}
			}
		}
		out, _ := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...).Output()
		for _, line := range strings.Split(string(out), "\n") {
			found[line] = true
		}
	}
	return found
}

// guardDirs is where a plan's names are looked up: the run's worktrees, or
// before it has them, the checkouts the plan lists.
func guardDirs(r *Run, plan string) []string {
	if r.Workspace != "" && r.Dir() == "" {
		var dirs []string
		for _, n := range planRepositories(plan) {
			dirs = append(dirs, filepath.Join(r.Workspace, n))
		}
		return dirs
	}
	return worktrees(r)
}

func worktrees(r *Run) []string {
	var dirs []string
	for _, st := range r.Repos() {
		if st.Worktree != "" {
			dirs = append(dirs, st.Worktree)
		}
	}
	return dirs
}

// planProblems is what sends a drafted plan back: what the reviewer's checks
// find, then its Guards section. The promises left to the agent and the names
// the work adds are kept for the review and the build.
func (d Deps) planProblems(ctx context.Context, r *Run, plan string) []string {
	if found := d.checkDraft(r, planFile, planFile, plan); found != nil {
		return found
	}
	rows := planGuards(plan)
	var names []string
	for _, g := range rows {
		for _, m := range backticked.FindAllStringSubmatch(g.By, -1) {
			names = append(names, m[1])
		}
	}
	have := inCode(ctx, guardDirs(r, plan), names)
	problems, agent, planned := guardsCheck(rows, func(n string) bool { return have[n] })
	r.AgentGuards, r.PlannedGuards = agent, planned
	return r.sendBackOnce("plan.md: Guards", problems)
}

// missingPlanned is each name the plan said the work adds, and it has not.
func missingPlanned(ctx context.Context, r *Run) []string {
	have := inCode(ctx, worktrees(r), r.PlannedGuards)
	var out []string
	for _, n := range r.PlannedGuards {
		if !have[n] {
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
