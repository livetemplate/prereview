package execrun

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// RepoRoot is the top folder of the git repository that holds dir.
func RepoRoot(ctx context.Context, dir string) (string, error) {
	out, err := git(ctx, dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", fmt.Errorf("%s is not in a git repository: %w", dir, err)
	}
	return out, nil
}

// BranchName is the branch a run works on.
func BranchName(id string) string { return "exec/" + id }

// WorktreePath is where a run's worktree goes: beside the repository, named
// after it and the run.
//
// Beside, not inside: a folder inside the repository would show up in the
// reviewer's `git status` unless something edited their .gitignore, and a run
// must leave their checkout alone. Beside, not in the run's own folder: the
// worktree then sits at the same depth as the repository, so a relative path
// that leaves the repository (`replace ../lib` in go.mod, a go.work one level
// up) still resolves.
func WorktreePath(repo, id string) string {
	return filepath.Join(filepath.Dir(repo), filepath.Base(repo)+"-"+id)
}

// EnsureWorktree gives r a worktree on its own branch, cut from the
// repository's current commit, and records it on r. It changes nothing in the
// reviewer's checkout: no branch switch, no file write.
//
// It is safe to repeat. A crash after git made the worktree but before the run
// was saved leaves r without a worktree, so it looks for its own earlier work.
func EnsureWorktree(ctx context.Context, r *Run) error {
	return addWorktree(ctx, &r.RepoState, WorktreePath(r.Repo, r.ID), BranchName(r.ID))
}

// addWorktree gives st a worktree at path on branch.
func addWorktree(ctx context.Context, st *RepoState, path, branch string) error {
	if have, err := git(ctx, path, "rev-parse", "--abbrev-ref", "HEAD"); err == nil && have == branch {
		if st.Base == "" {
			// The branch has no commits of the agent's yet at this stage, so its
			// tip is still the commit it was cut from.
			base, err := git(ctx, path, "rev-parse", "HEAD")
			if err != nil {
				return err
			}
			st.Base, st.BaseBranch = base, checkedOut(ctx, st.Repo)
		}
		st.Worktree, st.Branch = path, branch
		return nil
	}
	if _, err := os.Stat(path); err == nil {
		return fmt.Errorf("%s exists and is not this run's worktree; move it or abandon the run", path)
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	base, err := git(ctx, st.Repo, "rev-parse", "HEAD")
	if err != nil {
		return fmt.Errorf("the repository has no commit to start from: %w", err)
	}
	if _, err := git(ctx, st.Repo, "worktree", "add", "-b", branch, path, base); err != nil {
		return err
	}
	st.Worktree, st.Branch, st.Base, st.BaseBranch = path, branch, base, checkedOut(ctx, st.Repo)
	return nil
}

// checkedOut is the name on the remote of the branch checked out in repo:
// the branch it tracks, or its own name; "" for a detached HEAD.
func checkedOut(ctx context.Context, repo string) string {
	name, err := git(ctx, repo, "symbolic-ref", "--quiet", "--short", "HEAD")
	if err != nil || name == "" {
		return ""
	}
	if merge, err := git(ctx, repo, "config", "--get", "branch."+name+".merge"); err == nil {
		if tracked, ok := strings.CutPrefix(merge, "refs/heads/"); ok && tracked != "" {
			return tracked
		}
	}
	return name
}

func git(ctx context.Context, dir string, args ...string) (string, error) {
	return gitEnv(ctx, dir, nil, args...)
}

// gitEnv is git with extra environment variables; its output is trimmed.
func gitEnv(ctx context.Context, dir string, env []string, args ...string) (string, error) {
	out, err := gitRaw(ctx, dir, env, args...)
	return strings.TrimSpace(string(out)), err
}
