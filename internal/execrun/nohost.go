package execrun

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"slices"
)

// A repository with no host has its branch pushed and no pull request. The
// run still watches it, with git alone: a base that moved on and clashes is
// merged in (basemerge.go), and the run ends when the base holds the change,
// or when the branch is gone from the remote and the base does not hold it.
// Only comments, checks and the merge itself need a host. With no host, the
// run never merges: someone does that their team's own way.

// gitWatched reports whether the run watches the repository st with git: a
// run of milestone 5 that pushed st's branch only, with no pull request.
func (r *Run) gitWatched(st *RepoState) bool {
	return r.M5 && st.SendWay == sendPush && st.PR == "" && st.Pushed != ""
}

// watched reports whether the run watches the repository st after the send.
func (r *Run) watched(st *RepoState) bool {
	return st.PR != "" || r.gitWatched(st)
}

// lookWithGit is one look at the repository r is on, which has no host. It
// marks the run's change merged when the base holds it, and reports whether
// the base conflicts with it and whether the branch is gone from the remote.
// checked remembers the answers by the last push and the base's tip.
func (d Deps) lookWithGit(ctx context.Context, r *Run, checked map[string]bool) (conflict, gone bool, err error) {
	repo, err := newMergeRepo(ctx, r)
	if err != nil {
		return false, false, err
	}
	defer repo.close()
	base, tip, err := repo.base(ctx, r)
	if err != nil {
		return false, false, err
	}
	if tip != "" {
		if conflict, err = repo.conflicts(ctx, r, base, tip, checked); err != nil || conflict {
			return conflict, false, err
		}
		landed, err := repo.landed(ctx, r, base, tip, checked)
		if err != nil {
			return false, false, err
		}
		if landed {
			fmt.Fprintf(d.Out, "WATCH  %s is on %s\n", r.Branch, base)
			r.Merged = true
			return false, false, nil
		}
	}
	branch, err := gitEnv(ctx, repo.dir, repo.env, "ls-remote", "--end-of-options", r.PushURL, "refs/heads/"+r.Branch)
	if err != nil {
		return false, false, &StopError{Reason: fmt.Sprintf("%s could not be read: %v. Run `%s` once it can.", shownAddr(r.PushURL), err, r.resume)}
	}
	if branch == "" {
		fmt.Fprintf(d.Out, "WATCH  %s was deleted from %s, and its base does not hold its change. Branches and worktrees are kept: %s\n", r.Branch, shownAddr(r.PushURL), r.Dir())
		return false, true, nil
	}
	return false, false, nil
}

// landed reports whether tip, the tip of branch base, holds the run's change:
// the pushed commit itself, or a commit with the same patch id (a squash).
func (m *mergeRepo) landed(ctx context.Context, r *Run, base, tip string, checked map[string]bool) (bool, error) {
	key := "landed " + r.Pushed + " " + tip
	if landed, ok := checked[key]; ok {
		return landed, nil
	}
	if err := m.fetch(ctx, r, base); err != nil {
		return false, err
	}
	// In this repository, whose settings exec made: the run's own could
	// replace commits or lie about their parents.
	landed := true
	if _, err := gitEnv(ctx, m.dir, m.env, "merge-base", "--is-ancestor", r.Pushed, tip); err != nil {
		var ee *exec.ExitError
		if !errors.As(err, &ee) || ee.ExitCode() != 1 {
			return false, err
		}
		landed = false
	}
	if !landed {
		want, err := patchID(ctx, r.Repo, m.dir, r.Base, r.Pushed)
		if err != nil {
			return false, err
		}
		ids, err := patchIDs(ctx, m.dir, m.env, "--first-parent", r.Base+".."+tip)
		if err != nil {
			return false, err
		}
		landed = want != "" && slices.Contains(ids, want)
	}
	checked[key] = landed
	return landed, nil
}
