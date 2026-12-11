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

// A pull request that conflicts with its base cannot merge, and the host runs
// no checks on it. The run brings the base in itself: it fetches the base from
// the address it pushes to, starts a merge with no commit, and hands the
// conflicts to the agent as a fix. The code review then shows only what the
// agent resolved, against the merge git would make on its own, conflict
// markers and all. The commit task makes the one merge commit, so the
// repository's hooks run, and the push is a plain one. After it, the run's
// base is the base it merged, so the release check compares only the run's
// change.

// startBaseMerge starts the merge of branch base into the run's branch, in the
// embedded repository, and returns the fix stage for the agent to resolve it.
func (d Deps) startBaseMerge(ctx context.Context, r *Run, base string) (Stage, error) {
	if base == "" || r.PushURL == "" {
		unknown := "where to fetch it from"
		if base == "" {
			unknown = "which branch that is"
		}
		return r.Pause(fmt.Sprintf("%s conflicts with its base branch, and the run does not know %s. Merge the base in by hand, push, then run `%s`.", r.PR, unknown, r.resume)), nil
	}
	// The name reaches the agent's task and git's arguments: only plain names.
	if _, err := git(ctx, r.Worktree, "check-ref-format", "--branch", base); err != nil || !plainRemoteName.MatchString(base) {
		return "", &StopError{Reason: fmt.Sprintf("%s names its base branch %q, which is not a plain branch name.", r.PR, base)}
	}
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
		return r.Pause(fmt.Sprintf("%s conflicts with %s, but the worktree %s holds work that is not pushed, so the run will not merge into it.", r.PR, base, r.Worktree)), nil
	}
	tip, auto, err := fetchAndMerge(ctx, r, base)
	if err != nil {
		return "", err
	}
	// The base must hold where the run started, or the merge brings in more
	// than the base's own changes.
	if !ancestor(ctx, r, r.Base, tip) {
		return r.Pause(fmt.Sprintf("%s conflicts with %s, but %s (%.10s) does not hold the commit the run started from (%.10s), so the run will not merge it in.", r.PR, base, base, tip, r.Base)), nil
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
	fmt.Fprintf(&b, "The pull request conflicts with %s, so it cannot merge and its checks do not run. prereview has started a merge of %s (%.10s) into the branch, with no commit.", base, base, tip)
	if conflicts != "" {
		b.WriteString(" These files have conflicts:\n\n" + fenced("", conflicts))
	} else {
		b.WriteString(" git merged it with no conflict here.\n")
	}
	b.WriteString("\nResolve each conflict so both sides' changes stay, remove every conflict marker, and run the checks. Do not commit, abort the merge or rebase: the merge is committed after the reviewer's review.\n")
	if err := d.beginRound(r, b.String(), nil, false); err != nil {
		return "", err
	}
	fmt.Fprintf(d.Out, "WATCH  %s conflicts with %s: merging %.10s in\n", r.PR, base, tip)
	return StageFix, nil
}

// fetchAndMerge fetches branch base from the address the reviewer approved
// for the push, and commits the merge git makes of the last push and the
// base's tip on its own, with conflict markers where they clash. The code
// review diffs the work against that commit, so the reviewer sees only what
// was resolved.
//
// Both run in a new bare repository that writes its objects to the
// worktree's: the worktree's configuration is the agent's to write, and its
// url rewrites or merge drivers would change what the reviewer is shown.
func fetchAndMerge(ctx context.Context, r *Run, base string) (tip, auto string, err error) {
	if !plainTransport(r.PushURL) {
		return "", "", &StopError{Reason: fmt.Sprintf("The push address %s names a program to run, so the run will not fetch %s from it.", r.PushURL, base)}
	}
	if prefix, err := rewritePrefix(ctx, r, r.PushURL); err != nil {
		return "", "", err
	} else if prefix != "" {
		return "", "", &StopError{Reason: fmt.Sprintf("git would rewrite the address %s on the way (a url insteadOf setting for %q), so where %s comes from cannot be shown.", r.PushURL, prefix, base)}
	}
	common, err := git(ctx, r.Worktree, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return "", "", err
	}
	dir, err := os.MkdirTemp("", "prereview-merge-")
	if err != nil {
		return "", "", err
	}
	defer os.RemoveAll(dir)
	if _, err := gitEnv(ctx, dir, safeGit, "init", "-q", "--bare"); err != nil {
		return "", "", err
	}
	env := append(slices.Clone(safeGit), "GIT_DIR="+dir, "GIT_OBJECT_DIRECTORY="+filepath.Join(common, "objects"))
	if _, err := gitEnv(ctx, dir, env, "fetch", "--quiet", "--no-tags", "--end-of-options", r.PushURL, "refs/heads/"+base); err != nil {
		return "", "", &StopError{Reason: fmt.Sprintf("%s could not be fetched to merge it in: %v. Run `%s` once it can.", base, err, r.resume)}
	}
	if tip, err = gitEnv(ctx, dir, env, "rev-parse", "--verify", "FETCH_HEAD^{commit}"); err != nil {
		return "", "", err
	}
	cmd := exec.CommandContext(ctx, "git", "-C", dir, "merge-tree", "--write-tree", "--no-messages", r.Pushed, tip)
	cmd.Env = append(os.Environ(), env...)
	out, err := cmd.Output()
	// Exit 1 is a merge with conflicts, and the tree is still written.
	var ee *exec.ExitError
	if err != nil && !(errors.As(err, &ee) && ee.ExitCode() == 1) {
		return "", "", fmt.Errorf("git merge-tree: %w", err)
	}
	tree, _, _ := strings.Cut(strings.TrimSpace(string(out)), "\n")
	if tree == "" {
		return "", "", errors.New("git merge-tree wrote no tree")
	}
	auto, err = gitEnv(ctx, dir, append(env, reviewEnv...), "commit-tree", tree, "-p", r.Pushed, "-p", tip, "-m", "The merge git makes on its own")
	return tip, auto, err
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
