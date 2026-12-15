package execrun

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/livetemplate/handcar/internal/library"
)

// A run's workspace is the folder it may take repositories from. The agent
// names the ones the work needs in the plan, the reviewer approves the list,
// and only those get a worktree.

// FindWorkspace is the workspace seen from dir, and the repository dir is in.
// Inside a repository the workspace is the folder that holds its main
// checkout, also when dir is in a linked worktree. Outside one it is dir, and
// repo is empty.
func FindWorkspace(ctx context.Context, dir string) (workspace, repo string, err error) {
	repo, rerr := RepoRoot(ctx, dir)
	if rerr != nil {
		abs, err := filepath.Abs(dir)
		if err != nil {
			return "", "", err
		}
		if len(Repositories(abs)) == 0 {
			return "", "", &NoRepository{Dir: abs, Err: rerr}
		}
		return abs, "", nil
	}
	common, err := git(ctx, repo, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return "", "", err
	}
	return filepath.Dir(filepath.Dir(common)), repo, nil
}

// Repositories names the git repositories directly in workspace: folders with
// a .git folder of their own. A linked worktree has a .git file, so a run's
// own copies are never among them.
func Repositories(workspace string) []string {
	entries, err := os.ReadDir(workspace)
	if err != nil {
		return nil
	}
	var names []string
	for _, e := range entries {
		if st, err := os.Stat(filepath.Join(workspace, e.Name(), ".git")); err == nil && st.IsDir() {
			names = append(names, e.Name())
		}
	}
	return names
}

var repoItemRE = regexp.MustCompile("^\\s*(?:\\d+[.)]|[-*+])\\s+`?([^`\\s]+)`?(?:\\s.*)?$")

// planRepositories is the plan's "Repositories" list, in its order.
func planRepositories(plan string) []string {
	var names []string
	for _, line := range planSection(plan, "Repositories") {
		m := repoItemRE.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		if name := strings.TrimSuffix(m[1], "/"); !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	return names
}

// listProblem is why plan's repository list cannot be used in workspace, or "".
func listProblem(workspace, plan string) string {
	names := planRepositories(plan)
	have := Repositories(workspace)
	if len(names) == 0 {
		return "The plan has no \"## Repositories\" list. Name every repository the work changes or tests against, in merge order, from: " + strings.Join(have, ", ") + "."
	}
	for _, n := range names {
		if !slices.Contains(have, n) {
			return fmt.Sprintf("%q in the plan's Repositories list is not a repository in %s. The ones there: %s.", n, workspace, strings.Join(have, ", "))
		}
	}
	return ""
}

// takeRepositories gives the run its worktrees for the repositories the
// approved plan lists. The list is recorded here and never read from the plan
// again: the agent may edit the plan afterwards.
//
// One repository gets its worktree beside it, as a run of one always has.
// Several get a folder of their own, side by side under their names, so a
// relative path from one to another reaches the run's copy.
func takeRepositories(ctx context.Context, r *Run, plan string) error {
	if problem := listProblem(r.Workspace, plan); problem != "" {
		return errors.New(problem)
	}
	names := planRepositories(plan)
	adopted, err := adoptedRepo(ctx, r)
	if err != nil {
		return err
	}
	isAdopted := func(name string) bool {
		return adopted != "" && realPath(filepath.Join(r.Workspace, name)) == adopted
	}
	if adopted != "" && !slices.ContainsFunc(names, isAdopted) {
		return fmt.Errorf("the plan's Repositories list must name %s: this run took over work there", filepath.Base(adopted))
	}
	if len(names) == 1 {
		r.Repo = filepath.Join(r.Workspace, names[0])
		if isAdopted(names[0]) {
			return adopt(ctx, r)
		}
		return EnsureWorktree(ctx, r)
	}
	root := filepath.Join(r.Workspace, "exec-"+r.ID)
	if err := ownFolder(root); err != nil {
		return err
	}
	states := make([]*RepoState, len(names))
	for i, name := range names {
		st := &RepoState{Name: name, Repo: filepath.Join(r.Workspace, name)}
		take := addWorktree
		if isAdopted(name) {
			take = func(ctx context.Context, st *RepoState, path, branch string) error {
				return adoptInto(ctx, st, path, branch, r.Adopt)
			}
		}
		if err := take(ctx, st, filepath.Join(root, name), BranchName(r.ID)); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		states[i] = st
	}
	r.Root, r.RepoState, r.More = root, *states[0], states[1:]
	return writeGoWork(root, names)
}

// ownFolder makes the run's folder, or takes the one an earlier attempt made.
// Anything else at that path, a link above all, is refused: exec would write
// through it.
func ownFolder(root string) error {
	err := os.Mkdir(root, 0o755)
	if err == nil || !errors.Is(err, os.ErrExist) {
		return err
	}
	if st, err := os.Lstat(root); err != nil || !st.IsDir() {
		return fmt.Errorf("%s exists and is not a folder this run can use; move it", root)
	}
	return nil
}

// writeGoWork gives a run folder with Go modules its own go.work. Without it,
// Go takes one from a folder above, which lists the reviewer's checkouts. It
// is in no repository.
func writeGoWork(root string, names []string) error {
	var use []string
	version := ""
	for _, name := range names {
		data, err := os.ReadFile(filepath.Join(root, name, "go.mod"))
		if err != nil {
			continue
		}
		use = append(use, "\t./"+name)
		if m := goVersionRE.FindSubmatch(data); m != nil && string(m[1]) > version {
			version = string(m[1])
		}
	}
	if use == nil {
		return nil
	}
	if version == "" {
		version = "1.22"
	}
	// Written to a new file and renamed into place, so a link left at the name
	// is replaced and not written through.
	return library.WriteFileAtomic(filepath.Join(root, "go.work"), []byte("go "+version+"\n\nuse (\n"+strings.Join(use, "\n")+"\n)\n"), 0o644)
}

var goVersionRE = regexp.MustCompile(`(?m)^go (\S+)`)

// goEnv is the environment a check in dir needs for Go: a go.work found above
// dir that does not list it would make every go command refuse.
func goEnv(dir string) []string {
	if _, err := os.Stat(filepath.Join(dir, "go.mod")); err != nil {
		return nil
	}
	for up := dir; ; up = filepath.Dir(up) {
		data, err := os.ReadFile(filepath.Join(up, "go.work"))
		if err == nil {
			rel, _ := filepath.Rel(up, dir)
			rel = filepath.ToSlash(rel)
			for _, f := range strings.Fields(string(data)) {
				if f == "./"+rel || f == rel || (rel == "." && f == ".") {
					return nil
				}
			}
			return []string{"GOWORK=off"}
		}
		if filepath.Dir(up) == up {
			return nil
		}
	}
}

// NoRepository is a folder that is in no git repository and holds none. A run
// needs one, and handcar never makes it: the agent asks the user first.
type NoRepository struct {
	Dir string
	Err error
}

func (e *NoRepository) Error() string { return e.Err.Error() }
func (e *NoRepository) Unwrap() error { return e.Err }

// NoRepositoryTask is the task a session agent is handed for such a folder:
// ask the user whether to make it a git repository, make it if they agree,
// then run again, the command again.
func NoRepositoryTask(dir, again string) string {
	return prompt("no-repo", map[string]string{"Dir": dir, "Again": again})
}

// planSection is the lines of the plan's part headed name (case aside, a
// trailing colon aside), up to the next heading of its level or above; a
// heading below its level is one of its lines. nil when there is none.
func planSection(plan, name string) []string {
	var out []string
	level := 0 // of the heading being read, 0 when outside it
	for _, line := range strings.Split(plan, "\n") {
		if m := headingRE.FindStringSubmatch(line); m != nil {
			l := len(line) - len(strings.TrimLeft(line, "#"))
			if level > 0 && l > level {
				out = append(out, line)
				continue
			}
			level = 0
			if strings.EqualFold(strings.TrimSuffix(m[1], ":"), name) {
				level = l
			}
			continue
		}
		if level > 0 {
			out = append(out, line)
		}
	}
	return out
}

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
