package execrun

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"

	"github.com/livetemplate/prereview/internal/library"
	"github.com/livetemplate/prereview/internal/review"
)

// codeReview stops the run at the reviewer's review of the work. The agent
// works their comments in the review. Once they approve, the checks run once
// more on what they approved, since the agent changed the work to answer them.
//
// The approval is tied to one snapshot of the work: its git tree. The tree is
// taken first, the reviewer's approval is checked against the files in that
// tree, and the same tree is what a later commit must be. There is no second
// look at the working files in between for a change to slip through.
func (d Deps) codeReview(ctx context.Context, r *Run) (Stage, error) {
	out, err := d.review(ctx, r, d.workReview(r), nil, "code-review",
		map[string]string{"Dir": r.Worktree, "GoalPath": d.path(r, goalFile)})
	if err != nil {
		return "", err
	}
	tree, err := workTree(ctx, d.path(r, "approval.index"), r)
	if err != nil {
		return "", err
	}
	// Every path the tree changes, and every path the reviewer was shown: a
	// file made and approved, then removed, is among the second but not the first.
	paths, err := treeChanges(ctx, r, tree)
	if err != nil {
		return "", err
	}
	for path := range out.Files {
		if !slices.Contains(paths, path) {
			paths = append(paths, path)
		}
	}
	work := map[string]string{}
	for _, path := range paths {
		if work[path], err = treeState(ctx, r, tree, path); err != nil {
			return "", err
		}
	}
	if err := approved(r, out, "the work", work); err != nil {
		return "", err
	}
	r.CodeApproved = tree
	fmt.Fprintf(d.Out, "CODE   approved; %d file(s) changed\n", len(work))
	return StageCheck, nil
}

// workReview is a review of the run's work: its worktree against the commit it
// started from. The review's store is kept with the run, not in the worktree,
// where it would be part of the work.
func (d Deps) workReview(r *Run) OpenRequest {
	return OpenRequest{Target: r.Worktree, Base: r.Base, Out: d.path(r, "work")}
}

// isStore reports whether rel is inside a review store. A store is never the
// run's work, even when one was made in the worktree by hand.
func isStore(rel string) bool {
	return rel == library.StoreDir || strings.HasPrefix(rel, library.StoreDir+"/")
}

// changedFiles lists the files the run has added or changed since the commit
// it started from, committed or not, review stores left out.
func changedFiles(ctx context.Context, r *Run) ([]string, error) {
	var files []string
	for _, args := range [][]string{
		// quotepath off: a name with non-ASCII characters comes back as it is,
		// not quoted and escaped, so it can be opened.
		{"-c", "core.quotepath=off", "diff", "--name-only", r.Base},
		{"-c", "core.quotepath=off", "ls-files", "--others", "--exclude-standard"},
	} {
		out, err := git(ctx, r.Worktree, args...)
		if err != nil {
			return nil, err
		}
		for _, rel := range strings.Split(out, "\n") {
			if rel != "" && !isStore(rel) {
				files = append(files, rel)
			}
		}
	}
	return files, nil
}

// workTree is the git tree of the run's work as a commit of it would record
// it, review stores left out: every file's content and mode, every link, and
// by their absence every deletion. It is computed in an index of its own, so
// neither the worktree's index nor its files are touched.
func workTree(ctx context.Context, index string, r *Run) (string, error) {
	_ = os.Remove(index)
	defer os.Remove(index)
	env := []string{"GIT_INDEX_FILE=" + index}
	if _, err := gitEnv(ctx, r.Worktree, env, "add", "-A", "--", ".", ":(exclude)"+library.StoreDir); err != nil {
		return "", err
	}
	return gitEnv(ctx, r.Worktree, env, "write-tree")
}

// treeChanges lists the paths that differ between the commit the run started
// from and tree.
func treeChanges(ctx context.Context, r *Run, tree string) ([]string, error) {
	// -z: names come back as they are, separated by NUL, whatever they contain.
	out, err := gitRaw(ctx, r.Worktree, nil, "diff-tree", "-r", "--no-renames", "--name-only", "-z", r.Base, tree)
	if err != nil {
		return nil, err
	}
	var paths []string
	for _, p := range strings.Split(string(out), "\x00") {
		if p != "" {
			paths = append(paths, p)
		}
	}
	return paths, nil
}

// treeState is what tree holds at path, in the form a review records a file:
// the SHA-256 of a regular file's content, or review.ApprovedDeleted when the
// tree has nothing there. A link, a submodule or a folder gets a state no
// review records: a review reads through a link and would vouch for the text
// behind it, which is not what would be committed, so such a path is never
// taken as approved.
func treeState(ctx context.Context, r *Run, tree, path string) (string, error) {
	out, err := gitRaw(ctx, r.Worktree, nil, "ls-tree", "-z", tree, "--", path)
	if err != nil {
		return "", err
	}
	entry, _, _ := strings.Cut(string(out), "\x00")
	if entry == "" {
		return review.ApprovedDeleted, nil
	}
	meta, _, _ := strings.Cut(entry, "\t") // "<mode> <type> <object>"
	fields := strings.Fields(meta)
	if len(fields) != 3 || fields[1] != "blob" || (fields[0] != "100644" && fields[0] != "100755") {
		return "not a regular file", nil
	}
	content, err := gitRaw(ctx, r.Worktree, nil, "cat-file", "blob", fields[2])
	if err != nil {
		return "", err
	}
	return hashBytes(content), nil
}

// pushRemote is the remote the run's branch is pushed to: the repository's
// push default, else its only remote, else "origin".
func pushRemote(ctx context.Context, r *Run) (string, error) {
	if def, err := git(ctx, r.Worktree, "config", "--get", "remote.pushDefault"); err == nil && def != "" {
		return def, nil
	}
	out, err := git(ctx, r.Worktree, "remote")
	if err != nil {
		return "", err
	}
	remotes := strings.Fields(out)
	switch {
	case len(remotes) == 0:
		return "", errors.New("the repository has no remote")
	case len(remotes) == 1 || !slices.Contains(remotes, "origin"):
		return remotes[0], nil
	}
	return "origin", nil
}

// openPR commits the approved work, pushes it and opens the pull request. The
// agent writes the text; prereview does the rest, so that what is pushed is
// what the reviewer approved.
//
// It pushes one commit, made here: its tree is the approved tree and its
// parent is the commit the run started from. Commits the agent made along the
// way are not pushed, so nothing reaches the remote that was in the branch's
// history but not in the work the reviewer saw. The commit is pushed by its
// id, not by the branch's name, so what was verified is what is sent.
func (d Deps) openPR(ctx context.Context, r *Run) (Stage, error) {
	text, err := d.draft(ctx, r, prFile, "open-pr")
	if err != nil {
		return "", err
	}
	title, body, _ := strings.Cut(text, "\n")
	title, body = strings.TrimSpace(strings.TrimLeft(title, "# ")), strings.TrimSpace(body)
	if title == "" {
		return again(r, "There is no pull request text at "+d.path(r, prFile)+": its first line is the title.")
	}
	backToReview := func(why string) (Stage, error) {
		r.CodeApproved, r.Notes = "", []string{why + " It goes back to the reviewer as it is now."}
		return StageCodeReview, nil
	}
	if tree, err := workTree(ctx, d.path(r, "approval.index"), r); err != nil {
		return "", err
	} else if tree != r.CodeApproved {
		return backToReview("The work changed after the reviewer approved it.")
	}
	if head, err := git(ctx, r.Worktree, "symbolic-ref", "--quiet", "HEAD"); err != nil || head != "refs/heads/"+r.Branch {
		return "", &StopError{Reason: fmt.Sprintf("The worktree %s is not on the run's branch %s. Switch it back, then run `prereview exec resume --agent %s`.", r.Worktree, r.Branch, r.ID)}
	}
	// One commit on top of where the run started: the branch is moved back to
	// that commit with the files left as they are, and everything is committed
	// again. The repository's own commit hooks run, as they would for the reviewer.
	for _, args := range [][]string{
		{"reset", "--soft", r.Base},
		{"add", "-A", "--", ".", ":(exclude)" + library.StoreDir},
		// A store an earlier commit tracked is still in the index after the
		// reset: take it out, without touching the files.
		{"rm", "-r", "--cached", "--quiet", "--ignore-unmatch", "--", library.StoreDir},
	} {
		if _, err := git(ctx, r.Worktree, args...); err != nil {
			return "", err
		}
	}
	if _, err := git(ctx, r.Worktree, "commit", "-m", title, "-m", body); err != nil {
		return "", &StopError{Reason: fmt.Sprintf("The commit was refused: %v. Fix it in %s, then run `prereview exec resume --agent %s`; a change to the work goes back to the reviewer.", err, r.Worktree, r.ID)}
	}
	commit, err := git(ctx, r.Worktree, "rev-parse", "HEAD")
	if err != nil {
		return "", err
	}
	// The commit itself must be the approved tree on the run's base. It is not
	// when a commit hook rewrote files.
	if got, err := git(ctx, r.Worktree, "rev-parse", commit+"^{tree}", commit+"^"); err != nil {
		return "", err
	} else if got != r.CodeApproved+"\n"+r.Base {
		return backToReview("The commit is not the work the reviewer approved: a commit hook changed files.")
	}
	remote, err := pushRemote(ctx, r)
	if err == nil {
		// Forced, to this run's own branch: a resumed run pushes a new commit of
		// the same tree over the one a failed attempt left there.
		_, err = git(ctx, r.Worktree, "push", "--force", remote, commit+":refs/heads/"+r.Branch)
	}
	if err != nil {
		return "", &StopError{Reason: fmt.Sprintf("The work could not be pushed: %v. It is committed on %s in %s. Once pushing works, run `prereview exec resume --agent %s`.", err, r.Branch, r.Worktree, r.ID)}
	}
	url, err := d.Forge.OpenPR(ctx, r.Worktree, r.Branch, title, body)
	if err != nil {
		return "", &StopError{Reason: fmt.Sprintf("The branch is pushed, but the pull request could not be opened: %v. Once that works, run `prereview exec resume --agent %s`.", err, r.ID)}
	}
	r.PR = url
	fmt.Fprintf(d.Out, "DONE   %s\n", url)
	d.notify(ctx, r, "The pull request is open.", url, "")
	return StageDone, nil
}

// gitRaw is git's output as bytes, untrimmed: a file's content, or a list
// separated by NUL.
func gitRaw(ctx context.Context, dir string, env []string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	if len(env) > 0 {
		cmd.Env = append(os.Environ(), env...)
	}
	out, err := cmd.Output()
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok && len(strings.TrimSpace(string(ee.Stderr))) > 0 {
			return nil, fmt.Errorf("git %s: %s", args[0], strings.TrimSpace(string(ee.Stderr)))
		}
		return nil, fmt.Errorf("git %s: %w", args[0], err)
	}
	return out, nil
}
