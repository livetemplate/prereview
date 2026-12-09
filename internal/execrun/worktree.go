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
			st.Base = base
		}
		if st.SettingsAt == "" {
			// A retry before the agent's first task: nothing of its yet.
			st.SettingsAt = repoSettingsHash(ctx, st.Repo)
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
	// Taken before the agent has a worktree that shares them.
	st.SettingsAt = repoSettingsHash(ctx, st.Repo)
	if _, err := git(ctx, st.Repo, "worktree", "add", "-b", branch, path, base); err != nil {
		return err
	}
	st.Worktree, st.Branch, st.Base = path, branch, base
	return nil
}

// repoSettingsHash names the repository's shared git settings and hooks: the
// files a worktree of it shares with the reviewer's checkout, so the agent can
// write them. A release in that checkout is refused when they changed.
func repoSettingsHash(ctx context.Context, repo string) string {
	common, err := git(ctx, repo, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return ""
	}
	var b strings.Builder
	for _, name := range []string{"config", "info/attributes"} {
		data, _ := os.ReadFile(filepath.Join(common, name))
		b.WriteString(name + "\x00" + string(data) + "\x00")
	}
	hooks, _ := os.ReadDir(filepath.Join(common, "hooks"))
	for _, h := range hooks {
		data, _ := os.ReadFile(filepath.Join(common, "hooks", h.Name()))
		info, _ := h.Info()
		mode := ""
		if info != nil {
			mode = info.Mode().String()
		}
		b.WriteString("hooks/" + h.Name() + "\x00" + mode + "\x00" + string(data) + "\x00")
	}
	return hashBytes([]byte(b.String()))
}

func git(ctx context.Context, dir string, args ...string) (string, error) {
	return gitEnv(ctx, dir, nil, args...)
}

// gitEnv is git with extra environment variables; its output is trimmed.
func gitEnv(ctx context.Context, dir string, env []string, args ...string) (string, error) {
	out, err := gitRaw(ctx, dir, env, args...)
	return strings.TrimSpace(string(out)), err
}
