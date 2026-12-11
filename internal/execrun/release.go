package execrun

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/livetemplate/prereview/internal/review"
)

// A run of several repositories merges them in order, and a later one can need
// an earlier one released first (lvt#378 waited on a client release made by
// hand). The run can release a merged repository: how is asked once per
// repository and kept; each release is asked again, Release it or Not now, on
// that repository's merge review, with the exact command. It runs in a fresh
// clone of the remote's default branch, once that holds the approved change,
// never in the reviewer's checkout: the checkout shares its git files with the
// agent's worktree. Then exec waits until it is published and reruns the later
// pull requests' failed checks.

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
				Options: []review.QuestionOption{{Label: releaseNot}, {Label: releaseTyped, Detail: "Pick Something else below and type the command. It runs in a fresh clone of the default branch and must not wait for input."}}},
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
	return updateRepoSettings(d.Library, func(kept map[string]RepoSettings) (changed bool, err error) {
		for _, q := range qs {
			key := keys[q.ID]
			picked, typed, err := d.Reviews.StepAnswer(store, q.ID, "release")
			if err != nil {
				return false, err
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
		return changed, nil
	})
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
// the exact command, its published check and where it runs. They are fixed on
// the run when the review opens (open), and the question's id names them: the
// release runs what this review showed, not what the library says later.
func (d Deps) releaseAsk(ctx context.Context, r *Run, open bool) *review.QuestionSet {
	if open {
		r.ReleaseCmd, r.ReleaseCheck, r.ReleaseKey = "", "", ""
		if cmd, check := d.releaseCommand(ctx, r); cmd != "" && openPRs(r) >= 2 {
			r.ReleaseCmd, r.ReleaseCheck, r.ReleaseKey = cmd, check, repoKey(ctx, r.Repo)
		}
	}
	if r.ReleaseCmd == "" {
		return nil
	}
	prompt := "After the merge, release " + r.Name + " so the next pull request can use it? prereview runs this in a fresh clone of " + r.SendRemote + " at its default branch, once that holds this change: " + r.ReleaseCmd
	if r.ReleaseCheck != "" {
		prompt += ". Then it waits until this succeeds: " + r.ReleaseCheck
	}
	id := releaseQ + "now-" + hashBytes([]byte(r.ID + "\x00" + r.Name + "\x00" + r.ReleaseCmd + "\x00" + r.ReleaseCheck))[:12]
	return &review.QuestionSet{ID: id, File: r.mergeName(), NoWork: true, Kind: review.QuestionKindFile,
		Steps: []review.QuestionStep{{ID: "now", Header: "Release", Prompt: prompt,
			Options: []review.QuestionOption{{Label: releaseIt}, {Label: releaseNotNow, Detail: "The run goes on to the next pull request without a release."}}}}}
}

// releaseClone clones remote into dir, at its default branch, and checks that
// branch's last commit is the approved change r.Base..r.Pushed, squashed (by
// patch id). A later commit on it stops the release: it would ship work the
// reviewer did not approve for it.
func releaseClone(ctx context.Context, r *Run, remote, dir string) error {
	if remote == "" {
		return fmt.Errorf("the remote's address was not fixed at the last review")
	}
	if _, err := gitEnv(ctx, filepath.Dir(dir), safeGit, "clone", "--quiet", "--", remote, dir); err != nil {
		return err
	}
	// Plumbing, with no external diff or text conversion: the repository's
	// settings, which the agent can write, could name a program for either.
	want, err := patchID(ctx, r.Repo, dir, r.Base, r.Pushed)
	if err != nil || want == "" {
		return fmt.Errorf("the approved change could not be read: %v", err)
	}
	if got, err := patchID(ctx, dir, dir, "HEAD^", "HEAD"); err != nil || got != want {
		return fmt.Errorf("the last commit on the default branch of %s is not the approved change (a later commit, or a merge that changed it)", remote)
	}
	return nil
}

// patchID is the stable patch id of the change from to in repo. git patch-id
// runs in neutral, a folder whose settings exec made.
func patchID(ctx context.Context, repo, neutral, from, to string) (string, error) {
	diff, err := gitRaw(ctx, repo, safeGit, "diff-tree", "-p", "--no-ext-diff", "--no-textconv", from, to)
	if err != nil {
		return "", err
	}
	out, err := gitIn(ctx, neutral, safeGit, string(diff), "patch-id", "--stable")
	id, _, _ := strings.Cut(strings.TrimSpace(string(out)), " ")
	return id, err
}

// patchIDs is the stable patch id of each commit that log args lists, other
// than merges. Both git commands run in dir with env: a repository whose
// settings exec made, never one the agent can write, where log could run a
// program it names.
func patchIDs(ctx context.Context, dir string, env []string, args ...string) ([]string, error) {
	log, err := gitRaw(ctx, dir, env, append([]string{"log", "--no-merges", "--no-show-signature", "-p", "--no-ext-diff", "--no-textconv", "--format=commit %H"}, args...)...)
	if err != nil {
		return nil, err
	}
	out, err := gitIn(ctx, dir, env, string(log), "patch-id", "--stable")
	var ids []string
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if id, _, _ := strings.Cut(line, " "); id != "" {
			ids = append(ids, id)
		}
	}
	return ids, err
}

// release runs the kept release of the repository r is on, guarded, waits
// until it is published, and reruns the failed checks of the run's other open
// pull requests. A failure stops the run with what happened; nothing is
// retried.
func (d Deps) release(ctx context.Context, r *Run) error {
	cmd, published := r.ReleaseCmd, r.ReleaseCheck
	if cmd == "" {
		return nil
	}
	if key := repoKey(ctx, r.Repo); key != r.ReleaseKey {
		return &StopError{Reason: "The release of " + r.Name + " did not run: the repository's address changed since the merge review showed it. Release it yourself, then run `" + r.resume + "`."}
	}
	clone := d.path(r, "release-"+r.Name+"-clone")
	_ = os.RemoveAll(clone)
	defer os.RemoveAll(clone)
	if err := releaseClone(ctx, r, r.SendRemote, clone); err != nil {
		return &StopError{Reason: "The release of " + r.Name + " did not run: " + err.Error() + ". Release it yourself, then run `" + r.resume + "`."}
	}
	fmt.Fprintf(d.Out, "RELEASE %s: %s\n", r.Name, cmd)
	c := shellCmd(ctx, clone, cmd)
	c.Stdin = nil
	c.Env = append(append(os.Environ(), c.Env...), safeGit...)
	out, err := c.CombinedOutput()
	d.writeRecord(r, "release-"+r.Name+".log", out)
	if err != nil {
		return &StopError{Reason: fmt.Sprintf("The release of %s failed (%v): %s. Nothing else ran. Fix it, release it yourself, then run `%s`.", r.Name, err, tailText(string(out), 10), r.resume)}
	}
	d.Store.record(r.ID, Entry{Note: "Released " + r.Name + "."})
	if published != "" {
		deadline := time.Now().Add(releaseWait)
		for {
			if shellCmd(ctx, clone, published).Run() == nil {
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
		if err := d.prHost(ctx, st).RerunFailed(ctx, st.Worktree, st.Pushed); err != nil {
			fmt.Fprintf(d.Out, "NOTE   %s: its failed checks were not rerun: %v\n", st.Name, err)
			continue
		}
		fmt.Fprintf(d.Out, "RERUN  %s: its failed checks, after the release\n", st.PR)
	}
	return nil
}
