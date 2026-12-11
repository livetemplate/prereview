package execrun

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

// When the base branch moves on and clashes with the run's last push, the
// branch cannot merge, and a host runs no checks on it. The run finds that with
// git alone: it fetches the base from the address it pushes to and lets
// merge-tree try the merge. It then brings the base in itself: it starts a
// merge with no commit and hands the conflicts to the agent as a fix. The code
// review shows only what the agent resolved, against the merge git would make
// on its own, conflict markers and all. The commit task makes the one merge
// commit, so the repository's hooks run, and the push is a plain one. After it,
// the run's base is the base it merged, so the release check compares only
// the run's change.
//
// The fetch and the automatic merge run in a new bare repository that writes
// its objects to the worktree's: the worktree's configuration is the agent's
// to write, and its url rewrites or merge drivers would change what the
// reviewer is shown.

// startBaseMerge starts the merge of the base branch into the run's branch, in
// the embedded repository, and returns the fix stage for the agent to resolve
// it.
func (d Deps) startBaseMerge(ctx context.Context, r *Run) (Stage, error) {
	head, err := git(ctx, r.Worktree, "rev-parse", "HEAD")
	if err != nil {
		return "", err
	}
	dirty := head != r.Pushed
	if !dirty {
		// While watching, the work starts from the last push.
		if dirty, err = d.changed(ctx, r); err != nil {
			return "", err
		}
	}
	if dirty {
		return r.Pause(fmt.Sprintf("%s conflicts with its base branch, but the worktree %s holds work that is not pushed, so the run will not merge into it.", r.Branch, r.Worktree)), nil
	}
	repo, err := newMergeRepo(ctx, r)
	if err != nil {
		return "", err
	}
	defer repo.close()
	base, tip, err := repo.base(ctx, r)
	if err != nil {
		return "", err
	}
	if tip == "" {
		return r.Pause(fmt.Sprintf("%s conflicts with its base branch, and the run cannot find that branch at %s. Merge the base in by hand, push, then run `%s`.", r.Branch, shownAddr(r.PushURL), r.resume)), nil
	}
	if err := repo.fetch(ctx, r, base); err != nil {
		return "", err
	}
	// The base must hold where the run started, or the merge brings in more
	// than the base's own changes.
	if !ancestor(ctx, r, r.Base, tip) {
		return r.Pause(fmt.Sprintf("%s conflicts with %s, but %s (%.10s) does not hold the commit the run started from (%.10s), so the run will not merge it in.", r.Branch, base, base, tip, r.Base)), nil
	}
	tree, _, err := repo.merge(ctx, r.Pushed, tip)
	if err != nil {
		return "", err
	}
	auto, err := gitEnv(ctx, repo.dir, append(slices.Clone(repo.env), reviewEnv...), "commit-tree", tree, "-p", r.Pushed, "-p", tip, "-m", "The merge git makes on its own")
	if err != nil {
		return "", err
	}
	if _, err := gitEnv(ctx, r.Worktree, safeGit, "merge", "--no-commit", "--no-ff", "--quiet", tip); err != nil {
		if _, herr := git(ctx, r.Worktree, "rev-parse", "--verify", "--quiet", "MERGE_HEAD"); herr != nil {
			return "", &StopError{Reason: fmt.Sprintf("%s could not be merged into %s: %v", base, r.Branch, err)}
		}
	}
	conflicts, err := git(ctx, r.Worktree, "-c", "core.quotepath=off", "diff", "--name-only", "--diff-filter=U")
	if err != nil {
		return "", err
	}
	r.MergeTip, r.MergeFrom, r.ReviewBase = tip, base, auto
	var b strings.Builder
	b.WriteString("\n## From prereview\n\n")
	fmt.Fprintf(&b, "The branch conflicts with %s, so it cannot merge and its checks do not run. prereview has started a merge of %s (%.10s) into the branch, with no commit.", base, base, tip)
	if conflicts != "" {
		b.WriteString(" These files have conflicts:\n\n" + fenced("", conflicts))
	} else {
		b.WriteString(" git merged it with no conflict here.\n")
	}
	b.WriteString("\nResolve each conflict so both sides' changes stay, remove every conflict marker, and run the checks. Do not commit, abort the merge or rebase: the merge is committed after the reviewer's review.\n")
	if err := d.beginRound(r, b.String(), nil, false); err != nil {
		return "", err
	}
	fmt.Fprintf(d.Out, "WATCH  %s conflicts with %s: merging %.10s in\n", r.Branch, base, tip)
	return StageFix, nil
}

// baseConflicts reports whether the run's last push conflicts with the base
// branch as it is now on the remote. checked holds the answer for each last
// push and base tip already tried, so a base that has not moved costs one
// ls-remote. A base the run cannot find conflicts with nothing.
func baseConflicts(ctx context.Context, r *Run, checked map[string]bool) (bool, error) {
	if r.PushURL == "" || r.Pushed == "" {
		return false, nil
	}
	repo, err := newMergeRepo(ctx, r)
	if err != nil {
		return false, err
	}
	defer repo.close()
	base, tip, err := repo.base(ctx, r)
	if err != nil || tip == "" {
		return false, err
	}
	return repo.conflicts(ctx, r, base, tip, checked)
}

// conflicts reports whether the last push conflicts with tip, the tip of
// branch base, remembered in checked by the two.
func (m *mergeRepo) conflicts(ctx context.Context, r *Run, base, tip string, checked map[string]bool) (bool, error) {
	key := r.Pushed + " " + tip
	if conflict, ok := checked[key]; ok {
		return conflict, nil
	}
	if err := m.fetch(ctx, r, base); err != nil {
		return false, err
	}
	_, conflict, err := m.merge(ctx, r.Pushed, tip)
	if err == nil {
		checked[key] = conflict
	}
	return conflict, err
}

// mergeRepo is a new bare repository, out of the agent's reach, that writes
// its objects to the run's repository.
type mergeRepo struct {
	dir     string
	env     []string
	fetched bool
}

func newMergeRepo(ctx context.Context, r *Run) (*mergeRepo, error) {
	if !plainTransport(r.PushURL) {
		return nil, &StopError{Reason: fmt.Sprintf("The push address %s names a program to run, so the run will not fetch from it.", shownAddr(r.PushURL))}
	}
	if prefix, err := rewritePrefix(ctx, r, r.PushURL); err != nil {
		return nil, err
	} else if prefix != "" {
		return nil, &StopError{Reason: fmt.Sprintf("git would rewrite the address %s on the way (a url insteadOf setting for %q), so what the run fetches from it cannot be shown.", shownAddr(r.PushURL), shownAddr(prefix))}
	}
	common, err := git(ctx, r.Worktree, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp("", "prereview-merge-")
	if err != nil {
		return nil, err
	}
	if _, err := gitEnv(ctx, dir, safeGit, "init", "-q", "--bare"); err != nil {
		_ = os.RemoveAll(dir)
		return nil, err
	}
	return &mergeRepo{dir: dir, env: append(slices.Clone(safeGit), "GIT_DIR="+dir, "GIT_OBJECT_DIRECTORY="+filepath.Join(common, "objects"))}, nil
}

func (m *mergeRepo) close() { _ = os.RemoveAll(m.dir) }

// base is the run's base branch and its tip on the remote: the branch the
// worktree was cut from, or for a run from before that was kept, the
// remote's default branch. tip is "" when the remote has no such branch.
func (m *mergeRepo) base(ctx context.Context, r *Run) (base, tip string, err error) {
	base = r.BaseBranch
	if base == "" {
		out, err := gitEnv(ctx, m.dir, m.env, "ls-remote", "--symref", "--end-of-options", r.PushURL, "HEAD")
		if err != nil {
			return "", "", &StopError{Reason: fmt.Sprintf("%s could not be read: %v. Run `%s` once it can.", shownAddr(r.PushURL), err, r.resume)}
		}
		for _, line := range strings.Split(out, "\n") {
			if ref, ok := strings.CutPrefix(line, "ref: refs/heads/"); ok {
				base, _, _ = strings.Cut(ref, "\t")
				break
			}
		}
		if base == "" {
			return "", "", nil
		}
	}
	// The name reaches the agent's task and git's arguments: only plain names.
	if _, err := gitEnv(ctx, m.dir, m.env, "check-ref-format", "--branch", base); err != nil || !plainRemoteName.MatchString(base) {
		return "", "", &StopError{Reason: fmt.Sprintf("The base branch %q is not a plain branch name.", base)}
	}
	out, err := gitEnv(ctx, m.dir, m.env, "ls-remote", "--end-of-options", r.PushURL, "refs/heads/"+base)
	if err != nil {
		return "", "", &StopError{Reason: fmt.Sprintf("%s could not be read: %v. Run `%s` once it can.", shownAddr(r.PushURL), err, r.resume)}
	}
	tip, _, _ = strings.Cut(out, "\t")
	return base, tip, nil
}

// fetch brings branch base's commits into the run's repository, once.
func (m *mergeRepo) fetch(ctx context.Context, r *Run, base string) error {
	if m.fetched {
		return nil
	}
	m.fetched = true
	if _, err := gitEnv(ctx, m.dir, m.env, "fetch", "--quiet", "--no-tags", "--end-of-options", r.PushURL, "refs/heads/"+base); err != nil {
		return &StopError{Reason: fmt.Sprintf("%s could not be fetched: %v. Run `%s` once it can.", base, err, r.resume)}
	}
	return nil
}

// merge is the tree of the merge git makes of ours and theirs on its own,
// with conflict markers where they clash, and whether they clash.
func (m *mergeRepo) merge(ctx context.Context, ours, theirs string) (tree string, conflict bool, err error) {
	cmd := exec.CommandContext(ctx, "git", "-C", m.dir, "merge-tree", "--write-tree", "--no-messages", ours, theirs)
	cmd.Env = append(os.Environ(), m.env...)
	out, err := cmd.Output()
	// Exit 1 is a merge with conflicts, and the tree is still written.
	var ee *exec.ExitError
	conflict = errors.As(err, &ee) && ee.ExitCode() == 1
	if err != nil && !conflict {
		return "", false, fmt.Errorf("git merge-tree: %w", err)
	}
	tree, _, _ = strings.Cut(strings.TrimSpace(string(out)), "\n")
	if tree == "" {
		return "", false, errors.New("git merge-tree wrote no tree")
	}
	return tree, conflict, nil
}

// baseMergeCommit is what is wrong with the commits from the last push to
// commit while a base merge is in progress, or "": they must be one merge
// commit, of the last push and the base the run fetched.
func baseMergeCommit(ctx context.Context, r *Run, commit string) (string, error) {
	// Each commit on the first-parent line, with its parents: one line, the
	// merge of the last push and the fetched base.
	list, err := git(ctx, r.Worktree, "rev-list", "--first-parent", "--parents", r.commitsFrom()+".."+commit)
	if err != nil {
		return "", err
	}
	if list != commit+" "+r.commitsFrom()+" "+r.MergeTip {
		return fmt.Sprintf("A merge of %s is in progress on %s, and it must be one merge commit with no other. Undo the commits and keep the files, as a merge again: `git reset --soft %s && git update-ref MERGE_HEAD %s`. Then commit once: `git commit -m \"Merge the base branch\"`.", r.MergeFrom, r.Branch, r.commitsFrom(), r.MergeTip), nil
	}
	return "", nil
}

// mergeNote is what the commit task says about a base merge in progress, or "".
func (st *RepoState) mergeNote() string {
	if st.MergeTip == "" {
		return ""
	}
	return fmt.Sprintf("A merge of %s (%.10s) is in progress in this worktree. Commit the work as that one merge commit, with `git commit --no-edit`, and make no other commit.", st.MergeFrom, st.MergeTip)
}

// sent records a push of commit to target. A base merge, once pushed, moves the
// run's base to the base it merged.
func (st *RepoState) sent(commit, target string) {
	st.Pushed, st.PushURL, st.Reviewed = commit, target, commit
	if st.MergeTip != "" {
		st.Base, st.MergeTip, st.MergeFrom, st.ReviewBase = st.MergeTip, "", "", ""
	}
}
