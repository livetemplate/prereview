package execrun

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// A run of several repositories has one code review, of a review repository
// exec builds in the run's folder: a git repository holding each
// repository's work side by side under its name (client/, lvt/), diffed
// against their base commits put together the same way. It takes its objects
// from the repositories themselves, so nothing is copied twice.
//
// The agent edits the real worktrees; the run page server, and exec when it
// opens and reads the review, bring the copy in step. The copy is only what
// the reviewer sees: the approval is checked against each worktree, so a copy
// that lags shows as work the reviewer has not seen, and the review opens
// again. Its files are read-only, so an edit made there fails instead of
// being lost at the next copy.

const reviewDir = "review"

// reviewEnv makes a commit of the review repository the same whoever runs it.
var reviewEnv = []string{
	"GIT_AUTHOR_NAME=prereview", "GIT_AUTHOR_EMAIL=prereview@localhost", "GIT_AUTHOR_DATE=@0 +0000",
	"GIT_COMMITTER_NAME=prereview", "GIT_COMMITTER_EMAIL=prereview@localhost", "GIT_COMMITTER_DATE=@0 +0000",
}

// oneReview says whether r's code review is one review of all its
// repositories. Runs from before milestone 4 review each in turn.
func (r *Run) oneReview() bool { return r.multi() && r.M4 }

// reviewRepo builds the review repository, or brings the one built up to the
// run's base commits, then in step with the work. It returns the repository
// as a run of one would have it: the folder, and the base it is diffed against.
func (d Deps) reviewRepo(ctx context.Context, r *Run) (RepoState, error) {
	dir := d.path(r, reviewDir)
	if _, err := os.Stat(filepath.Join(dir, ".git")); err != nil {
		if _, err := git(ctx, d.Store.Dir(r.ID), "init", "-q", "--", dir); err != nil {
			return RepoState{}, err
		}
	}
	var alternates, entries []string
	for _, st := range r.Repos() {
		common, err := git(ctx, st.Worktree, "rev-parse", "--path-format=absolute", "--git-common-dir")
		if err != nil {
			return RepoState{}, err
		}
		alternates = append(alternates, filepath.Join(common, "objects"))
		tree, err := git(ctx, st.Worktree, "rev-parse", st.from()+"^{tree}")
		if err != nil {
			return RepoState{}, err
		}
		entries = append(entries, treeEntry(st.Name, tree))
	}
	if err := os.WriteFile(filepath.Join(dir, ".git", "objects", "info", "alternates"), []byte(strings.Join(alternates, "\n")+"\n"), 0o644); err != nil {
		return RepoState{}, err
	}
	base, err := mkTree(ctx, dir, entries)
	if err != nil {
		return RepoState{}, err
	}
	commit, err := gitEnv(ctx, dir, reviewEnv, "commit-tree", "-m", "The run's base", base)
	if err != nil {
		return RepoState{}, err
	}
	if _, err := git(ctx, dir, "update-ref", "HEAD", commit); err != nil {
		return RepoState{}, err
	}
	if err := d.syncReview(ctx, r); err != nil {
		return RepoState{}, err
	}
	return RepoState{Repo: dir, Worktree: dir, Base: commit}, nil
}

func treeEntry(name, tree string) string { return "040000 tree " + tree + "\t" + name }

// mkTree is the tree of entries, in dir's repository.
func mkTree(ctx context.Context, dir string, entries []string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", "-C", dir, "mktree")
	cmd.Stdin = strings.NewReader(strings.Join(entries, "\n") + "\n")
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("git mktree: %w", err)
	}
	return strings.TrimSpace(string(out)), nil
}

// SyncReview brings run r's review repository in step with its worktrees, when
// it has one. The run page server calls it every second.
func SyncReview(ctx context.Context, store Store, r *Run) error {
	if !r.oneReview() {
		return nil
	}
	return Deps{Store: store}.syncReview(ctx, r)
}

// syncReview copies what a commit of each worktree would hold into the review
// repository: only the files that changed since the last copy are written.
// Another process copying at the same time makes git refuse; it is tried
// again.
func (d Deps) syncReview(ctx context.Context, r *Run) error {
	var err error
	for try := 0; try < 5; try++ {
		if err = d.syncOnce(ctx, r); err == nil || ctx.Err() != nil {
			return err
		}
		time.Sleep(200 * time.Millisecond)
	}
	return err
}

func (d Deps) syncOnce(ctx context.Context, r *Run) error {
	dir := d.path(r, reviewDir)
	if _, err := os.Stat(filepath.Join(dir, ".git")); err != nil {
		return nil
	}
	var entries []string
	for _, st := range r.Repos() {
		// An index of its own per repository, kept: a copy reads only the files
		// that changed since the last.
		tree, err := treeIn(ctx, st.Worktree, d.path(r, "review-"+st.Name+".index"))
		if err != nil {
			return err
		}
		entries = append(entries, treeEntry(st.Name, tree))
	}
	tree, err := mkTree(ctx, dir, entries)
	if err != nil {
		return err
	}
	treeFile := d.path(r, "review.tree")
	last, _ := os.ReadFile(treeFile)
	if string(last) == tree {
		return nil
	}
	if _, err := git(ctx, dir, "read-tree", "--reset", "-u", tree); err != nil {
		return err
	}
	var names []byte
	if len(last) > 0 {
		names, err = gitRaw(ctx, dir, nil, "diff-tree", "-r", "--name-only", "-z", string(last), tree)
	} else {
		names, err = gitRaw(ctx, dir, nil, "ls-tree", "-r", "--name-only", "-z", tree)
	}
	if err != nil {
		return err
	}
	for _, name := range strings.Split(string(names), "\x00") {
		if name == "" {
			continue
		}
		p := filepath.Join(dir, filepath.FromSlash(name))
		if st, err := os.Lstat(p); err == nil && st.Mode().IsRegular() {
			_ = os.Chmod(p, st.Mode().Perm()&^0o222)
		} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return os.WriteFile(treeFile, []byte(tree), 0o644)
}

// changedNames is the run's repositories whose work differs from where each
// stands.
func (d Deps) changedNames(ctx context.Context, r *Run) ([]string, error) {
	var names []string
	for i := range r.Repos() {
		err := r.on(i, func() error {
			changed, err := d.changed(ctx, r)
			if changed {
				names = append(names, r.Name)
			}
			return err
		})
		if err != nil {
			return nil, err
		}
	}
	return names, nil
}

// codeReviewAll is the one code review of all of r's repositories. The review
// shows the review repository; the approval, the brief and the commit
// question are then settled against each worktree.
func (d Deps) codeReviewAll(ctx context.Context, r *Run) (Stage, error) {
	if d.pendingChange(r) {
		return d.changeGoalFrom(r, StageCodeReview), nil
	}
	names, err := d.changedNames(ctx, r)
	if err != nil || len(names) == 0 {
		return StageCheck, err
	}
	view, err := d.reviewRepo(ctx, r)
	if err != nil {
		return "", err
	}
	var out ReviewOutcome
	if err := r.viewing(view, func() error {
		out, err = d.openWorkReview(ctx, r, names, r.Root)
		return err
	}); err != nil {
		return "", err
	}
	// Each repository's work as it is now, against what the reviewer was shown
	// under its name.
	trees := map[string]string{}
	work := map[string]string{}
	for i := range r.Repos() {
		if err := r.on(i, func() error {
			if !slices.Contains(names, r.Name) {
				return nil
			}
			tree, err := workTree(ctx, d.path(r, "approval.index"), r)
			if err != nil {
				return err
			}
			trees[r.Name] = tree
			return approvalStates(ctx, r, tree, out.Files, r.Name+"/", work)
		}); err != nil {
			return "", err
		}
	}
	if err := approved(r, out, "the work", work); err != nil {
		return "", err
	}
	if err := d.syncReview(ctx, r); err != nil {
		return "", err
	}
	var next Stage
	if err := r.viewing(view, func() error {
		tree, err := workTree(ctx, d.path(r, "approval.index"), r)
		if err == nil {
			next, err = d.briefVerdict(ctx, r, tree)
		}
		return err
	}); err != nil || next != "" {
		return next, err
	}
	var notes, refused []string
	for i := range r.Repos() {
		if err := r.on(i, func() error {
			if !slices.Contains(names, r.Name) {
				return nil
			}
			unasked, err := unaskedCommit(ctx, r)
			if unasked != "" {
				notes = append(notes, unasked)
			}
			return err
		}); err != nil {
			return "", err
		}
	}
	if notes != nil {
		r.Notes = notes
		return StageBuild, nil
	}
	allowed := map[string]bool{}
	for _, n := range names {
		picked, _, err := d.Reviews.StepAnswer(r.ReviewStore, r.AskedQuestion, "ship-"+n)
		if err != nil {
			return "", err
		}
		if allowed[n] = slices.Contains(picked, shipCommit); !allowed[n] {
			refused = append(refused, n)
		}
	}
	for i := range r.Repos() {
		_ = r.on(i, func() error {
			if allowed[r.Name] {
				r.Ship, r.CodeApproved = ShipCommit, trees[r.Name]
			} else {
				r.Ship = ""
			}
			return nil
		})
	}
	if refused != nil {
		return "", &StopError{Reason: "The reviewer approved the work but did not say the changes to " + strings.Join(refused, ", ") + " may be committed, so nothing was. The work is as it was in " + r.Root + ". `" + r.resume + "` opens the review again to ask."}
	}
	fmt.Fprintf(d.Out, "CODE   approved; %d file(s) changed in %s; the reviewer allowed the commits\n", len(work), strings.Join(names, ", "))
	return StageCheck, nil
}

// approvalStates adds to work, under prefix, what tree holds at every path it
// changes and every path the reviewer was shown under prefix: a file made and
// approved, then removed, is among the second but not the first.
func approvalStates(ctx context.Context, r *Run, tree string, shown map[string]string, prefix string, work map[string]string) error {
	paths, err := treeChanges(ctx, r, tree)
	if err != nil {
		return err
	}
	for path := range shown {
		if rest, ok := strings.CutPrefix(path, prefix); ok && !slices.Contains(paths, rest) {
			paths = append(paths, rest)
		}
	}
	for _, path := range paths {
		if work[prefix+path], err = treeState(ctx, r, tree, path); err != nil {
			return err
		}
	}
	return nil
}

// viewing runs f with view as the run's repository. What is saved meanwhile
// keeps the real one (inOrder).
func (r *Run) viewing(view RepoState, f func() error) error {
	real := r.RepoState
	r.RepoState, r.held = view, &real
	defer func() { r.RepoState, r.held = real, nil }()
	return f()
}
