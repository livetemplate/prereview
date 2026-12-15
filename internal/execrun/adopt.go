package execrun

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/livetemplate/handcar/internal/library"
	"github.com/livetemplate/handcar/internal/names"
	"github.com/livetemplate/handcar/internal/review"
)

// ReadoptHint is the command that makes a detached run's work a run again.
func (r *Run) ReadoptHint() string {
	return fmt.Sprintf("%s exec --agent --adopt %s %q", Command, r.Worktree, r.Input)
}

// Upgrading one-off work to a run (`exec --adopt`, `exec --plan`): the run
// takes over what the agent and the reviewer already did, instead of starting
// from nothing. A worktree is used as the run's own. A checkout's uncommitted
// changes are copied into the run's new worktree, and the checkout is left as
// it was: moving them out could lose work if a step failed. A plan file seeds
// the plan, and a handcar review's earlier approval of it is shown on the
// goal and plan page.

// Adoptable is what `exec --adopt` finds at dir: the main checkout of its
// repository, and whether dir is a linked worktree of it, not the checkout.
type Adoptable struct {
	Repo     string
	Dir      string
	Worktree bool
}

// FindAdoptable reports what dir holds for `exec --adopt`.
func FindAdoptable(ctx context.Context, dir string) (Adoptable, error) {
	top, err := RepoRoot(ctx, dir)
	if err != nil {
		return Adoptable{}, err
	}
	common, err := git(ctx, dir, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return Adoptable{}, err
	}
	repo := filepath.Dir(common)
	top, repo = realPath(top), realPath(repo)
	return Adoptable{Repo: repo, Dir: top, Worktree: top != repo}, nil
}

func realPath(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return p
}

// adopt gives the run r the work at r.Adopt: its worktree, or a new one
// holding a copy of the checkout's uncommitted changes.
func adopt(ctx context.Context, r *Run) error {
	a, err := FindAdoptable(ctx, r.Adopt)
	if err != nil {
		return err
	}
	if !a.Worktree {
		// Copied only when the worktree is made: a repeated input stage must
		// not apply the changes twice.
		fresh := r.Worktree == ""
		if err := EnsureWorktree(ctx, r); err != nil || !fresh {
			return err
		}
		return copyUncommitted(ctx, a.Dir, r.Worktree)
	}
	branch, err := git(ctx, a.Dir, "rev-parse", "--abbrev-ref", "HEAD")
	if err != nil || branch == "HEAD" {
		return fmt.Errorf("%s has no branch checked out; check one out, then adopt it", a.Dir)
	}
	baseBranch := checkedOut(ctx, r.Repo)
	if branch == baseBranch {
		return fmt.Errorf("%s is on %s, the base branch; check out a branch of its own for the work, then adopt it", a.Dir, branch)
	}
	base := ""
	if baseBranch != "" {
		base, _ = git(ctx, a.Dir, "merge-base", "HEAD", baseBranch)
	}
	if base == "" {
		// No base branch, or no common history with it: the review starts at the tip.
		if base, err = git(ctx, a.Dir, "rev-parse", "HEAD"); err != nil {
			return err
		}
	}
	r.Worktree, r.Branch, r.Base, r.BaseBranch, r.AdoptedBranch = a.Dir, branch, base, baseBranch, true
	return nil
}

// adoptInto gives st a worktree at path, on branch, cut from the commit the
// adopted folder from is on, with from's uncommitted changes copied in: how a
// run of several repositories takes over the work in one of them, whose
// worktree must sit in the run's folder beside the others.
func adoptInto(ctx context.Context, st *RepoState, path, branch, from string) error {
	if have, err := git(ctx, path, "rev-parse", "--abbrev-ref", "HEAD"); err == nil && have == branch {
		st.Worktree, st.Branch = path, branch // made by an earlier attempt, changes and all
		return nil
	}
	head, err := git(ctx, from, "rev-parse", "HEAD")
	if err != nil {
		return err
	}
	if _, err := git(ctx, st.Repo, "worktree", "add", "-b", branch, path, head); err != nil {
		return err
	}
	baseBranch := checkedOut(ctx, st.Repo)
	base := ""
	if baseBranch != "" {
		base, _ = git(ctx, path, "merge-base", "HEAD", baseBranch)
	}
	if base == "" {
		base = head
	}
	st.Worktree, st.Branch, st.Base, st.BaseBranch = path, branch, base, baseBranch
	return copyUncommitted(ctx, from, path)
}

// adoptedRepo is the main checkout of the repository the run adopted work
// in, or "" for a run that adopted nothing.
func adoptedRepo(ctx context.Context, r *Run) (string, error) {
	if r.Adopt == "" {
		return "", nil
	}
	a, err := FindAdoptable(ctx, r.Adopt)
	return a.Repo, err
}

// copyUncommitted copies src's changes since its last commit into dst, which
// is cut from that commit: tracked edits as a patch, and new files as they
// are. src is only read.
func copyUncommitted(ctx context.Context, src, dst string) error {
	patch, err := gitRaw(ctx, src, nil, "diff", "--binary", "HEAD")
	if err != nil {
		return err
	}
	if len(patch) > 0 {
		if _, err := gitIn(ctx, dst, nil, string(patch), "apply", "--binary", "--whitespace=nowarn"); err != nil {
			return fmt.Errorf("copy the uncommitted changes of %s: %w", src, err)
		}
	}
	list, err := gitRaw(ctx, src, nil, "ls-files", "--others", "--exclude-standard", "-z")
	if err != nil {
		return err
	}
	for _, name := range strings.Split(strings.TrimRight(string(list), "\x00"), "\x00") {
		if name == "" {
			continue
		}
		if err := copyFile(filepath.Join(src, name), filepath.Join(dst, name)); err != nil {
			return fmt.Errorf("copy %s: %w", name, err)
		}
	}
	return nil
}

// copyFile copies a regular file or a symbolic link, with its mode.
func copyFile(from, to string) error {
	info, err := os.Lstat(from)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		return err
	}
	if info.Mode()&fs.ModeSymlink != 0 {
		target, err := os.Readlink(from)
		if err != nil {
			return err
		}
		return os.Symlink(target, to)
	}
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, info.Mode().Perm())
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// seedPlan copies the run's seed plan into its plan file, and records whether
// a handcar review approved it as it is.
func (d Deps) seedPlan(r *Run) error {
	data, err := os.ReadFile(r.SeedPlan)
	if err != nil {
		return fmt.Errorf("the plan to start from: %w", err)
	}
	if at, ok := planApproval(r.SeedPlan, data); ok {
		r.SeedApproved = at.UTC().Format(time.DateOnly)
	}
	return library.WriteFileAtomic(d.path(r, planFile), data, 0o600)
}

// seedNote is what the goal and plan page says about a seed plan's earlier
// approval.
func (r *Run) seedNote() string {
	if r.SeedApproved == "" {
		return ""
	}
	return " You approved the plan in a review on " + r.SeedApproved + ", and it is unchanged since; only the parts a run adds are new."
}

// planApproval reports when a handcar review last approved the file at the
// absolute path file with content data. It reads the end events of the
// review stores in the file's folder and the folders above it, up to the top
// of its repository; outside a repository, only its own folder. A store git
// tracks, or one anyone can write to, is not the user's own record, so it is
// skipped: a planted log must not claim an approval.
func planApproval(file string, data []byte) (time.Time, bool) {
	hash, base := hashBytes(data), filepath.Base(file)
	ctx := context.Background()
	top, err := RepoRoot(ctx, filepath.Dir(file))
	if err != nil {
		top = filepath.Dir(file)
	}
	top = realPath(top)
	var last time.Time
	for dir := realPath(filepath.Dir(file)); ; dir = filepath.Dir(dir) {
		for _, store := range []string{names.StoreDir, names.OldStoreDir} {
			root := filepath.Join(dir, store)
			if !ownStore(ctx, root) {
				continue
			}
			logs, _ := filepath.Glob(filepath.Join(root, library.TargetsDir, "*", review.EventsFileName))
			for _, log := range append(logs, filepath.Join(root, review.EventsFileName)) {
				if at, ok := approvedIn(log, base, hash); ok && at.After(last) {
					last = at
				}
			}
		}
		if dir == top || dir == filepath.Dir(dir) {
			break
		}
	}
	return last, !last.IsZero()
}

// ownStore reports whether root is a review store this user's handcar wrote:
// a folder no one else can write to, with nothing in it tracked by git.
func ownStore(ctx context.Context, root string) bool {
	info, err := os.Lstat(root)
	if err != nil || !info.IsDir() || info.Mode().Perm()&0o002 != 0 {
		return false
	}
	tracked, err := git(ctx, filepath.Dir(root), "ls-files", "--", filepath.Base(root))
	// Outside a repository git fails, and nothing can be tracked.
	return err != nil || tracked == ""
}

// approvedIn reports the last end event in the event log at path that
// approved a file named base with content hash.
func approvedIn(path, base, hash string) (time.Time, bool) {
	f, err := os.Open(path)
	if err != nil {
		return time.Time{}, false
	}
	defer f.Close()
	var last time.Time
	marker := []byte(`"approved_files"`)
	sc := bufio.NewScanner(f)
	sc.Buffer(nil, 16<<20)
	for sc.Scan() {
		if !bytes.Contains(sc.Bytes(), marker) {
			continue
		}
		var ev review.StreamEvent
		if json.Unmarshal(sc.Bytes(), &ev) != nil || ev.Event != "end" || !ev.Approved {
			continue
		}
		at, err := time.Parse(time.RFC3339, ev.Ts)
		if err != nil {
			continue
		}
		for name, h := range ev.ApprovedFiles {
			if filepath.Base(name) == base && h == hash {
				last = at
			}
		}
	}
	return last, !last.IsZero()
}

// CheckAdopt refuses to adopt dir when an open run already works there.
func (s Store) CheckAdopt(dir string) error {
	runs, err := s.List()
	if err != nil {
		return err
	}
	want := realPath(dir)
	for _, r := range runs {
		if !r.Stage.Closed() && r.Worktree != "" && realPath(r.Worktree) == want {
			return fmt.Errorf("%s belongs to an open run, %s; detach or abandon it first", dir, r.ID)
		}
	}
	return nil
}
