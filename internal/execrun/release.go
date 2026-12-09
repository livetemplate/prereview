package execrun

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/livetemplate/prereview/internal/library"
	"github.com/livetemplate/prereview/internal/review"
)

// A run of several repositories merges them in order, and a later one can need
// an earlier one released first (lvt#378 waited on a client release made by
// hand). The run can release a merged repository: how is asked once per
// repository and kept; each release is asked again, Release it or Not now, on
// that repository's merge review, with the exact command. It runs in the
// reviewer's checkout, only when that is clean, on its default branch, and
// fast-forwards to the merged commit. Then exec waits until it is published
// and reruns the later pull requests' failed checks.

const (
	releaseQ       = besideQuestion + "release-"
	releaseNone    = "none"
	releaseNot     = "The run does not release it"
	releaseTyped   = "I'll type the command"
	releaseNoWait  = "Don't wait"
	releaseWaitCmd = "I'll type a check"
	releaseIt      = "Release it"
	releaseNotNow  = "Not now"
)

// Tunable in tests: how often the published check runs, and for how long.
var (
	releasePoll = 30 * time.Second
	releaseWait = 30 * time.Minute
)

// releaseQuestions asks, for each repository a multi-repository plan merges
// before another, how it is released, unless that is kept. keys is by set id.
func (d Deps) releaseQuestions(ctx context.Context, r *Run, plan string) ([]review.QuestionSet, map[string]string) {
	if !r.M4 || d.Library == "" {
		return nil, nil
	}
	refs := planRepos(r, plan)
	if len(refs) < 2 {
		return nil, nil
	}
	kept := loadRepoSettings(d.Library)
	var out []review.QuestionSet
	keys := map[string]string{}
	for _, ref := range refs[:len(refs)-1] {
		key := repoKey(ctx, ref.Dir)
		if kept[key].Release != "" {
			continue
		}
		id := releaseQ + hashBytes([]byte(key))[:12]
		keys[id] = key
		out = append(out, review.QuestionSet{ID: id, File: approvalFile, NoWork: true, Kind: review.QuestionKindFile, Steps: []review.QuestionStep{
			{ID: "release", Header: "Release · " + ref.Name, Prompt: "Another repository is merged after " + ref.Name + ", and may need it released first. How is " + ref.Name + " released? Asked once; the answer is kept, and each release is asked again before it runs.",
				Options: []review.QuestionOption{{Label: releaseNot}, {Label: releaseTyped, Detail: "Pick Something else below and type the command, run in your checkout. It must not wait for input."}}},
			{ID: "published", Header: "Published", Prompt: "After a release, how does prereview know it is published, before it reruns the later pull requests' checks?",
				Options: []review.QuestionOption{{Label: releaseNoWait}, {Label: releaseWaitCmd, Detail: "Pick Something else below and type a command that succeeds once it is published, for example: npm view @scope/pkg@latest version | grep -q 1.2.3"}}},
		}})
	}
	return out, keys
}

// keepRelease records the answers, each for the repository its set asked about.
func (d Deps) keepRelease(store string, qs []review.QuestionSet, keys map[string]string) error {
	if len(qs) == 0 {
		return nil
	}
	kept := loadRepoSettings(d.Library)
	if kept == nil {
		kept = map[string]RepoSettings{}
	}
	changed := false
	for _, q := range qs {
		key := keys[q.ID]
		picked, typed, err := d.Reviews.StepAnswer(store, q.ID, "release")
		if err != nil {
			return err
		}
		s := kept[key]
		switch {
		case key == "":
			continue
		case strings.TrimSpace(typed) != "":
			s.Release = strings.TrimSpace(typed)
		case len(picked) > 0 && picked[0] == releaseNot:
			s.Release = releaseNone
		default:
			continue
		}
		if _, ptyped, err := d.Reviews.StepAnswer(store, q.ID, "published"); err == nil {
			s.Published = strings.TrimSpace(ptyped)
		}
		kept[key] = s
		changed = true
	}
	if !changed {
		return nil
	}
	return saveLibJSON(d.Library, repoSettingsFile, kept)
}

// releaseCommand is the kept release of the repository r is on; "" for none.
func (d Deps) releaseCommand(ctx context.Context, r *Run) (cmd, published string) {
	if !r.M4 || d.Library == "" {
		return "", ""
	}
	s := loadRepoSettings(d.Library)[repoKey(ctx, r.Repo)]
	if s.Release == "" || s.Release == releaseNone {
		return "", ""
	}
	return s.Release, s.Published
}

// releaseAsk is the merge review's question, when this repository is merged
// before another and has a release kept: release it after the merge? It shows
// the exact command and where it runs.
func (d Deps) releaseAsk(ctx context.Context, r *Run) *review.QuestionSet {
	cmd, _ := d.releaseCommand(ctx, r)
	if cmd == "" || openPRs(r) < 2 {
		return nil
	}
	return &review.QuestionSet{ID: releaseQ + "now-" + hashBytes([]byte(r.ID + r.Name))[:8], File: mergeFile, NoWork: true, Kind: review.QuestionKindFile,
		Steps: []review.QuestionStep{{ID: "now", Header: "Release",
			Prompt:  "After the merge, release " + r.Name + " so the next pull request can use it? prereview runs, in your checkout " + r.Repo + ", once it is clean and on its default branch at the merged commit: " + cmd,
			Options: []review.QuestionOption{{Label: releaseIt}, {Label: releaseNotNow, Detail: "The run goes on to the next pull request without a release."}}}}}
}

// releaseGuard checks the reviewer's checkout before a release: no change in
// it, on its default branch, and that branch fast-forwards to the merged
// commit. It returns the branch, or why the release cannot run.
func releaseGuard(ctx context.Context, dir string) (string, error) {
	if left, err := git(ctx, dir, "status", "--porcelain", "--untracked-files=all"); err != nil || left != "" {
		return "", fmt.Errorf("your checkout %s has changes that are in no commit", dir)
	}
	branch, err := git(ctx, dir, "symbolic-ref", "--short", "-q", "HEAD")
	if err != nil {
		return "", fmt.Errorf("your checkout %s is not on a branch", dir)
	}
	def := "main"
	if head, err := git(ctx, dir, "symbolic-ref", "--short", "-q", "refs/remotes/origin/HEAD"); err == nil {
		def = strings.TrimPrefix(head, "origin/")
	}
	if branch != def {
		return "", fmt.Errorf("your checkout %s is on %s, not its default branch %s", dir, branch, def)
	}
	if _, err := git(ctx, dir, "fetch", "--quiet", "origin", def); err != nil {
		return "", fmt.Errorf("fetching %s in %s: %v", def, dir, err)
	}
	if _, err := git(ctx, dir, "merge", "--ff-only", "--quiet", "origin/"+def); err != nil {
		return "", fmt.Errorf("your checkout's %s does not fast-forward to the merged commit: %v", def, err)
	}
	return def, nil
}

// release runs the kept release of the repository r is on, guarded, waits
// until it is published, and reruns the failed checks of the run's other open
// pull requests. A failure stops the run with what happened; nothing is
// retried.
func (d Deps) release(ctx context.Context, r *Run) error {
	cmd, published := d.releaseCommand(ctx, r)
	if cmd == "" {
		return nil
	}
	// The checkout shares its git settings and hooks with the run's worktree,
	// where the agent works: a hook it put there would run in the release.
	if r.SettingsAt == "" || repoSettingsHash(ctx, r.Repo) != r.SettingsAt {
		return &StopError{Reason: "The release of " + r.Name + " did not run: the repository's git settings or hooks changed during the run, and the release would run them. Look at them, release it yourself, then run `" + r.resume + "`."}
	}
	if _, err := releaseGuard(ctx, r.Repo); err != nil {
		return &StopError{Reason: "The release of " + r.Name + " did not run: " + err.Error() + ". Release it yourself, then run `" + r.resume + "`."}
	}
	fmt.Fprintf(d.Out, "RELEASE %s: %s\n", r.Name, cmd)
	c := shellCmd(ctx, r.Repo, cmd)
	c.Stdin = nil
	out, err := c.CombinedOutput()
	_ = os.MkdirAll(filepath.Join(d.Store.Dir(r.ID), recordsDir), 0o700)
	_ = library.WriteFileAtomic(filepath.Join(d.Store.Dir(r.ID), recordsDir, "release-"+r.Name+".log"), out, 0o600)
	if err != nil {
		return &StopError{Reason: fmt.Sprintf("The release of %s failed (%v): %s. Nothing else ran. Fix it, release it yourself, then run `%s`.", r.Name, err, tailText(string(out), 10), r.resume)}
	}
	d.Store.record(r.ID, Entry{Note: "Released " + r.Name + "."})
	if published != "" {
		deadline := time.Now().Add(releaseWait)
		for {
			if shellCmd(ctx, r.Repo, published).Run() == nil {
				break
			}
			if time.Now().After(deadline) {
				return &StopError{Reason: fmt.Sprintf("%s was released, but `%s` did not succeed within %s. Run `%s` once it is published.", r.Name, published, releaseWait, r.resume)}
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(releasePoll):
			}
		}
	}
	for _, st := range r.Repos() {
		if st.PR == "" || st.Merged || st.Name == r.Name {
			continue
		}
		if err := d.Forge.RerunFailed(ctx, st.Worktree, st.PR); err != nil {
			fmt.Fprintf(d.Out, "NOTE   %s: its failed checks were not rerun: %v\n", st.Name, err)
			continue
		}
		fmt.Fprintf(d.Out, "RERUN  %s: its failed checks, after the release\n", st.PR)
	}
	return nil
}
