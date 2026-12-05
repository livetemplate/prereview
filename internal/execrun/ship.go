package execrun

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/livetemplate/prereview/internal/library"
)

// codeReview stops the run at the reviewer's review of the work. The agent
// works their comments in the review. Once they approve, the checks run once
// more on what they approved, since the agent changed the work to answer them.
func (d Deps) codeReview(ctx context.Context, r *Run) (Stage, error) {
	out, err := d.review(ctx, r, d.workReview(r), nil, "code-review",
		map[string]string{"Dir": r.Worktree, "GoalPath": d.path(r, goalFile)})
	if err != nil {
		return "", err
	}
	work, err := workHashes(ctx, r)
	if err != nil {
		return "", err
	}
	if err := approved(r, out, "the work", work); err != nil {
		return "", err
	}
	// A file they were shown and that is gone or different now was changed
	// after they approved, even though it is no longer in the list of work.
	for file, hash := range out.Files {
		if got, _ := fileHash(filepath.Join(r.Worktree, filepath.FromSlash(file))); got != hash {
			return "", &StopError{Reason: "The review does not vouch for " + file + " as it is now: it changed after the reviewer last saw it. They must look at it again. `prereview exec resume --agent " + r.ID + "` opens the review again."}
		}
	}
	r.CodeApproved = work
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

// workHashes is each file the run has added or changed, with its content's
// hash. A deleted file has no content to vouch for and is left out. The result
// is never nil, so "approved, with no file left" is not mistaken for "not
// approved".
func workHashes(ctx context.Context, r *Run) (map[string]string, error) {
	files, err := changedFiles(ctx, r)
	if err != nil {
		return nil, err
	}
	work := map[string]string{}
	for _, rel := range files {
		if hash, ok := fileHash(filepath.Join(r.Worktree, filepath.FromSlash(rel))); ok {
			work[rel] = hash
		}
	}
	return work, nil
}

// stillApproved reports whether the work is exactly what the reviewer approved.
func stillApproved(ctx context.Context, r *Run) (bool, error) {
	work, err := workHashes(ctx, r)
	return err == nil && maps.Equal(work, r.CodeApproved), err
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

// openPR commits the approved work, pushes the run's branch and opens the pull
// request. The agent writes the text; prereview does the rest, so what is
// pushed is what the reviewer approved.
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
	if ok, err := stillApproved(ctx, r); err != nil {
		return "", err
	} else if !ok {
		// The work changed after the approval: it is not approved any more.
		r.CodeApproved = nil
		return StageCodeReview, nil
	}
	if dirty, err := git(ctx, r.Worktree, "status", "--porcelain"); err != nil {
		return "", err
	} else if dirty != "" {
		// Everything but a review store: that is the review's, not the work's.
		if _, err := git(ctx, r.Worktree, "add", "-A", "--", ".", ":(exclude)"+library.StoreDir); err != nil {
			return "", err
		}
		// The repository's own commit hooks run, as they would for the reviewer.
		if _, err := git(ctx, r.Worktree, "commit", "-m", title, "-m", body); err != nil {
			return "", &StopError{Reason: fmt.Sprintf("The commit was refused: %v. Fix it in %s, then run `prereview exec resume --agent %s`; a change to the work goes back to the reviewer.", err, r.Worktree, r.ID)}
		}
	}
	// A commit hook can rewrite files. What is about to be pushed must still
	// be what was approved.
	if ok, err := stillApproved(ctx, r); err != nil {
		return "", err
	} else if !ok {
		r.CodeApproved = nil
		r.Notes = []string{"The commit changed the work (a commit hook, most likely), so it is not what the reviewer approved. It goes back to them as it is now."}
		return StageCodeReview, nil
	}
	remote, err := pushRemote(ctx, r)
	if err == nil {
		_, err = git(ctx, r.Worktree, "push", "--set-upstream", remote, r.Branch)
	}
	if err != nil {
		return "", &StopError{Reason: fmt.Sprintf("The branch could not be pushed: %v. The work is committed on %s in %s. Once pushing works, run `prereview exec resume --agent %s`.", err, r.Branch, r.Worktree, r.ID)}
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
