package execrun

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"

	"github.com/livetemplate/handcar/internal/library"
	"github.com/livetemplate/handcar/internal/names"
	"github.com/livetemplate/handcar/internal/review"
)

// codeReview stops the run at the reviewer's review of the work. The agent
// works their comments in the review. Once they approve, the checks run once
// more on what they approved, since the agent changed the work to answer them.
//
// The approval is tied to one snapshot of the work: its git tree. The tree is
// taken first, the reviewer's approval is checked against the files in that
// tree, and the same tree is what the pushed commit must hold. There is no second
// look at the working files in between for a change to slip through.
func (d Deps) codeReview(ctx context.Context, r *Run) (Stage, error) {
	// A goal the agent proposed during the review is ruled on first.
	if d.pendingChange(r) {
		return d.changeGoalFrom(r, StageCodeReview), nil
	}
	if !(r.Handed && d.Next) {
		r.SendCard = d.sendText(r, nil)
	}
	out, err := d.openWorkReview(ctx, r, r.Worktree)
	if err != nil {
		return "", err
	}
	tree, err := workTree(ctx, d.path(r, "approval.index"), r)
	if err != nil {
		return "", err
	}
	work := map[string]string{}
	if err := approvalStates(ctx, r, tree, out.Files, "", work); err != nil {
		return "", err
	}
	if err := approved(r, out, "the work", work); err != nil {
		return "", err
	}
	if next, err := d.briefVerdict(ctx, r, tree); err != nil || next != "" {
		return next, err
	}
	if unasked, err := unaskedCommit(ctx, r); err != nil {
		return "", err
	} else if unasked != "" {
		r.Notes = []string{unasked}
		return StageBuild, nil
	}
	// Approving is tapping Commit, or Commit and push: the reviewer's word for
	// the commit, and for the push with it.
	ship, err := d.shipAllowed(r, nil)
	if ship == "" {
		return StageCodeReview, err
	}
	r.Ship, r.CodeApproved = ship, tree
	fmt.Fprintf(d.Out, "CODE   approved; %d file(s) changed; the reviewer allowed the %s\n", len(work), ship)
	return StageCheck, nil
}

// openWorkReview opens the code review of r's work, or reads how the open one
// ended. dir is where the agent makes the changes comments ask for. It asks no
// commit question: tapping Commit is the reviewer's word, for every
// repository the run changed.
func (d Deps) openWorkReview(ctx context.Context, r *Run, dir string) (ReviewOutcome, error) {
	o := d.workReview(r)
	if !(r.Handed && d.Next) {
		var err error
		if o.Also, err = d.briefQuestions(ctx, r); err != nil {
			return ReviewOutcome{}, err
		}
		if err := r.addSendCard(ctx, &o); err != nil {
			return ReviewOutcome{}, err
		}
	}
	// When the agent edits elsewhere, what the review shows (r.Worktree) is a
	// copy of dir.
	copied := ""
	if dir != r.Worktree {
		copied, o.CopyOf = r.Worktree, dir
	}
	return d.review(ctx, r, o, nil, "code-review",
		map[string]string{"Dir": dir, "Copy": copied, "GoalPath": d.path(r, goalFile), "DecisionsPath": d.path(r, decisionsFile), "Cmd": Command, "Run": r.ID,
			"HouseChecks": d.houseChecks(r), "CommitMsg": d.commitMsgs(r)},
		map[string]string{"Where": dir, "Copy": copied, "Code": d.path(r, goalFile)}, false, "")
}

// briefVerdict is where the run goes when the brief holds the approval back,
// or "" when it does not.
func (d Deps) briefVerdict(ctx context.Context, r *Run, tree string) (Stage, error) {
	// The cards were made when the review opened; the work may have changed
	// since. A card the approved work needs and the review did not carry
	// opens the review again, with it.
	if changed, err := d.briefChanged(ctx, r, tree); err != nil {
		return "", err
	} else if changed {
		fmt.Fprintf(d.Out, "BRIEF  The work changed during the review, and it has new lines for you to judge.\n")
		return StageCodeReview, nil
	}
	if back, hold := d.briefAfterApproval(r); back != nil {
		r.Notes = append([]string{"The reviewer asked for changes on the decisions brief:"}, back...)
		fmt.Fprintf(d.Out, "BRIEF  %d change(s) asked; back to the build\n", len(back))
		return StageBuild, nil
	} else if hold != "" {
		fmt.Fprintf(d.Out, "BRIEF  %s\n", hold)
		return StageCodeReview, nil
	}
	return "", nil
}

// ShipCommit is what tapping Commit at the code review allows. The push is
// not among it: it is decided at the last review, on the commits themselves.
const ShipCommit = "commit"

// unaskedCommit is what to tell the agent when the branch holds a commit the
// reviewer did not allow, or "" when it holds none. A commit needs the
// reviewer's word, so the branch's last commit is either the one the run
// started from or one made after the reviewer allowed it.
func unaskedCommit(ctx context.Context, r *Run) (string, error) {
	head, err := git(ctx, r.Worktree, "rev-parse", "HEAD")
	if err != nil || head == r.Base || head == r.Committed {
		return "", err
	}
	keep := r.Base
	if r.Committed != "" {
		keep = r.Committed
	}
	return fmt.Sprintf("You committed in %s without the reviewer's approval. Undo it and keep the files as they are: `git reset --soft %s`. Commit only when a task tells you to.", r.Worktree, keep), nil
}

// from is the commit the work now under review starts at: the last one the
// reviewer approved, else the one the run was cut from. A round on the pull
// request shows only what is new to the reviewer, a bot's fix pushed without a
// review included. A base merge has a base of its own.
func (st *RepoState) from() string {
	if st.ReviewBase == "" && st.Reviewed != "" {
		return st.Reviewed
	}
	return st.unpushedFrom()
}

// unpushedFrom is the commit the work not yet on the pull request starts at:
// the base merge's own base during one, else the last commit pushed, else the
// one the run was cut from.
func (st *RepoState) unpushedFrom() string {
	if st.ReviewBase != "" {
		return st.ReviewBase
	}
	return st.commitsFrom()
}

// commitsFrom is the commit the run's next commits follow: the last one
// pushed, else the one the worktree was cut from.
func (st *RepoState) commitsFrom() string {
	if st.Pushed != "" {
		return st.Pushed
	}
	return st.Base
}

// workReview is a review of the run's work: its worktree against the commit it
// started from. The review's store is kept with the run, not in the worktree,
// where it would be part of the work.
func (d Deps) workReview(r *Run) OpenRequest {
	return OpenRequest{Target: r.Worktree, Base: r.from(), Out: d.path(r, "work"+r.suffix("-"))}
}

// isStore reports whether rel is inside a review store. A store is never the
// run's work, even when one was made in the worktree by hand.
func isStore(rel string) bool {
	return names.IsStoreDir(strings.SplitN(rel, "/", 2)[0])
}

// changedFiles lists the files the run has added or changed since the commit
// base, committed or not, review stores left out.
func changedFiles(ctx context.Context, r *Run, base string) ([]string, error) {
	var files []string
	for _, args := range [][]string{
		// quotepath off: a name with non-ASCII characters comes back as it is,
		// not quoted and escaped, so it can be opened.
		{"-c", "core.quotepath=off", "diff", "--name-only", base},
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
	return treeIn(ctx, r.Worktree, index)
}

// treeIn is workTree for the folder dir, in index. An index that already
// exists is brought up to date, which reads only the files that changed.
func treeIn(ctx context.Context, dir, index string) (string, error) {
	env := []string{"GIT_INDEX_FILE=" + index}
	// The index starts as the commit the worktree is on. From empty, `git add`
	// would leave out a file the repository tracks while its .gitignore also
	// matches the name, and the file would look deleted.
	if _, err := os.Stat(index); err != nil {
		if _, err := gitEnv(ctx, dir, env, "read-tree", "HEAD"); err != nil {
			return "", err
		}
		// A review's store is never the work, committed or not. A kept index
		// never takes it back: the add below leaves it out.
		if _, err := gitEnv(ctx, dir, env, "rm", "-r", "-q", "--cached", "--ignore-unmatch", "--", names.StoreDir, names.OldStoreDir); err != nil {
			return "", err
		}
	}
	if _, err := gitEnv(ctx, dir, env, "add", "-A", "--", ".", ":(exclude)"+names.StoreDir, ":(exclude)"+names.OldStoreDir); err != nil {
		return "", err
	}
	return gitEnv(ctx, dir, env, "write-tree")
}

// treeChanges lists the paths that differ between the commit the run started
// from and tree.
func treeChanges(ctx context.Context, r *Run, tree string) ([]string, error) {
	// -z: names come back as they are, separated by NUL, whatever they contain.
	out, err := gitRaw(ctx, r.Worktree, nil, "diff-tree", "-r", "--no-renames", "--name-only", "-z", r.from(), tree)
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
	name, err := pushRemoteName(ctx, r)
	if err != nil {
		return "", err
	}
	// The name comes from the repository's configuration, which the agent can
	// write. It must be a remote the repository has, with a plain name: not
	// one that git would read as an option, or that a page would draw as markup.
	out, err := git(ctx, r.Worktree, "remote")
	if err != nil {
		return "", err
	}
	if !plainRemoteName.MatchString(name) || !slices.Contains(strings.Fields(out), name) {
		return "", fmt.Errorf("the push remote %q is not one of the repository's remotes", name)
	}
	return name, nil
}

var plainRemoteName = regexp.MustCompile(`^[A-Za-z0-9._/][A-Za-z0-9._/-]*$`)

// pushTarget is where the run's commits go: the remote's name and the address
// git pushes to for it. The address is what the last review shows and what
// the push is sent to, so the two cannot differ.
func pushTarget(ctx context.Context, r *Run) (name, url string, err error) {
	if name, err = pushRemote(ctx, r); err != nil {
		return "", "", err
	}
	url, err = git(ctx, r.Worktree, "remote", "get-url", "--push", "--", name)
	if err != nil || url == "" || strings.HasPrefix(url, "-") || strings.ContainsAny(url, "\n\r") {
		return "", "", fmt.Errorf("the push remote %s has no usable address", name)
	}
	// A transport helper ("ext::…") runs a program; and git rewrites an address
	// it is given by its url.*.insteadOf settings, which would send the push
	// somewhere the review did not show.
	if !plainTransport(url) {
		return "", "", fmt.Errorf("the push remote %s has no usable address", name)
	}
	if prefix, err := rewritePrefix(ctx, r, url); err != nil {
		return "", "", err
	} else if prefix != "" {
		return "", "", fmt.Errorf("git would rewrite the address %s on the way (a url insteadOf setting for %q), so where the push goes cannot be shown", shownAddr(url), shownAddr(prefix))
	}
	return name, url, nil
}

// plainTransport reports whether git sends to url itself: over https, http,
// ssh or git, to an scp-style "host:path", or to a path on this machine. Any
// other form names a helper program ("ext::…", "name://…") to run.
func plainTransport(url string) bool {
	if transportHelper.MatchString(url) {
		return false
	}
	scheme, _, hasScheme := strings.Cut(url, "://")
	return !hasScheme || slices.Contains([]string{"https", "http", "ssh", "git", "file"}, scheme)
}

var transportHelper = regexp.MustCompile(`^[A-Za-z0-9+.-]+::`)

// rewritePrefix returns the url.*.insteadOf or pushInsteadOf value that git
// would apply to url, or "" when none would.
func rewritePrefix(ctx context.Context, r *Run, url string) (string, error) {
	out, err := gitRaw(ctx, r.Worktree, nil, "config", "-z", "--list")
	if err != nil {
		return "", err
	}
	for _, entry := range strings.Split(string(out), "\x00") {
		key, value, _ := strings.Cut(entry, "\n")
		if strings.HasPrefix(key, "url.") && (strings.HasSuffix(key, ".insteadof") || strings.HasSuffix(key, ".pushinsteadof")) &&
			value != "" && strings.HasPrefix(url, value) {
			return value, nil
		}
	}
	return "", nil
}

func pushRemoteName(ctx context.Context, r *Run) (string, error) {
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

// openPR has the agent commit the approved work and write the pull request
// text; handcar makes no commit of its own. It pushes nothing: the commits
// and the text go to the reviewer's last review first.
//
// The commits are taken only when the last one holds exactly the approved
// tree, and none is a merge or touches a file outside the approved change.
func (d Deps) openPR(ctx context.Context, r *Run) (Stage, error) {
	if r.Ship == "" {
		// A commit was not allowed: the code review asks again.
		return d.backToCodeReview(r, "")
	}
	var text string
	if r.Ship == ShipPush {
		// exec commits with the message the card showed; the pull request
		// text is the one sent, or the agent's change to it the card showed.
		if !d.sendStill(r) {
			return StageCodeReview, nil
		}
		if next, err := d.commitApproved(ctx, r); err != nil || next != "" {
			return next, err
		}
		data, err := os.ReadFile(d.path(r, prFile))
		if err != nil {
			return "", err
		}
		text = strings.TrimSpace(string(data))
	} else {
		var err error
		if text, err = d.draft(ctx, r, prFile, "commit", TaskWork); err != nil {
			return "", err
		}
	}
	if title, _, _ := strings.Cut(text, "\n"); strings.TrimSpace(strings.TrimLeft(title, "# ")) == "" {
		return againText(r, "There is no pull request text at "+d.path(r, prFile)+": its first line is the title.")
	}
	if problem := hiddenText(text); problem != "" {
		return againText(r, problem)
	}
	if found := d.checkDraft(r, prFile, prFile, text); found != nil {
		return againText(r, found...)
	}
	if styled, found := d.prTextProblem(ctx, r, prFile, text); found != nil {
		return againText(r, found...)
	} else if styled != text {
		text = strings.TrimSpace(styled)
		if err := library.WriteFileAtomic(d.path(r, prFile), []byte(text+"\n"), 0o600); err != nil {
			return "", err
		}
	}
	commit, next, err := d.approvedCommit(ctx, r)
	if commit == "" {
		if next == StageCommit && r.Ship == ShipPush {
			r.Ship = ShipCommit // the agent puts it right, as on the first send
		}
		return next, err
	}
	r.Committed = commit
	commits, err := git(ctx, r.Worktree, "log", "--first-parent", "--format=%h %s", r.commitsFrom()+".."+commit)
	if err != nil {
		return "", err
	}
	for _, line := range strings.Split(commits, "\n") {
		if line != "" {
			fmt.Fprintf(d.Out, "COMMIT %s\n", line)
		}
	}
	return StagePushReview, nil
}

// againText is again for a pull request text that was not accepted. On
// Commit and push no agent wrote it at this step, so the commit agent is
// asked, and the push waits for the last review as on the first send.
func againText(r *Run, problems ...string) (Stage, error) {
	if r.Ship == ShipPush {
		r.Ship = ShipCommit
	}
	return again(r, problems...)
}

func (d Deps) backToCodeReview(r *Run, why string) (Stage, error) {
	r.CodeApproved, r.Ship, r.PushApproved = "", "", ""
	if why != "" {
		r.Notes = []string{why + " It goes back to the reviewer as it is now."}
	}
	return StageCodeReview, nil
}

// approvedCommit returns the branch's last commit when it can be pushed as
// the approved work. When it cannot, the commit is empty, and the stage and
// error say where the run goes instead.
func (d Deps) approvedCommit(ctx context.Context, r *Run) (string, Stage, error) {
	stage := func(s Stage, err error) (string, Stage, error) { return "", s, err }
	if tree, err := workTree(ctx, d.path(r, "approval.index"), r); err != nil {
		return "", "", err
	} else if tree != r.CodeApproved {
		// By the agent, or by a commit hook that rewrote files.
		return stage(d.backToCodeReview(r, "The work changed after the reviewer approved it."))
	}
	if head, err := git(ctx, r.Worktree, "symbolic-ref", "--quiet", "HEAD"); err != nil || head != "refs/heads/"+r.Branch {
		return "", "", &StopError{Reason: fmt.Sprintf("The worktree %s is not on the run's branch %s. Switch it back, then run `%s`.", r.Worktree, r.Branch, r.resume)}
	}
	commit, err := git(ctx, r.Worktree, "rev-parse", "HEAD")
	if err != nil {
		return "", "", err
	}
	toAgent := func(problem string) (string, Stage, error) {
		r.Notes = []string{"The last attempt was not accepted:", problem}
		return "", StageCommit, nil
	}
	if tree, err := git(ctx, r.Worktree, "rev-parse", commit+"^{tree}"); err != nil {
		return "", "", err
	} else if tree != r.CodeApproved {
		return toAgent(fmt.Sprintf("The approved work is not all committed on %s. Commit it in %s, every changed file as it is now, and no %s folder: that is a review's store, not the work.", r.Branch, r.Worktree, library.StoreDir))
	}
	if _, err := git(ctx, r.Worktree, "merge-base", "--is-ancestor", r.commitsFrom(), commit); err != nil {
		return "", "", &StopError{Reason: fmt.Sprintf("The branch %s no longer starts from the commit the run started from (%s), so its commits cannot be taken as this run's work. Put it back on that commit, then run `%s`.", r.Branch, r.Base, r.resume)}
	}
	if problem, err := strayCommits(ctx, r, commit); err != nil {
		return "", "", err
	} else if problem != "" {
		return toAgent(problem)
	}
	return commit, "", nil
}

// pushMarker divides the last review's file. Above it is the pull request
// text, which the reviewer's comments may change. Below it is what handcar
// wrote: the commits and their change.
const pushMarker = "<!-- handcar: everything below this line is written by handcar. Do not edit it. -->"

// pushDoc is the file the last review shows: the pull request text, then the
// commits to be pushed and the change they make.
func (d Deps) pushDoc(ctx context.Context, r *Run, text string) (string, error) {
	// A round on the pull request may answer what was said there. The reply is
	// public text, so it is on the page that is approved.
	if reply, err := os.ReadFile(d.path(r, repliesFile)); err == nil && strings.TrimSpace(string(reply)) != "" && !strings.Contains(text, replyHeading) {
		text = strings.TrimSpace(text) + "\n\n" + replyHeading + "\n\n" + strings.TrimSpace(string(reply))
	}
	generated, err := d.shownSummary(ctx, r, true)
	if err != nil {
		return "", err
	}
	doc := lastBanner(r, text)
	return doc + "\n" + pushMarker + "\n\n" + generated, nil
}

// lastBanner puts the last review's banner above the pull request text.
func lastBanner(r *Run, text string) string {
	return withBanner("Last review: before anything is pushed",
		"You are reviewing what run "+r.ID+" will send. **"+nextStepAt(r, StagePushReview)+"** "+r.sendWordsOr()+", with the text below. Nothing is sent any other way."+r.quizNote()+r.ticketNoteLine()+r.stillFound(), text)
}

// maxPushDiffLines is how much of the change the last review shows. The
// reviewer approved every line of it at the code review; this is the look at
// what was committed.
const maxPushDiffLines = 2000

// pushSummary is what handcar writes below the marker: where the commits
// go, each commit's message, and the change against the run's base.
func pushSummary(ctx context.Context, r *Run) (string, error) {
	var b strings.Builder
	// Where the commits go is part of what the reviewer approves: the remote's
	// name and its address. Both are checked again at the push, so a remote
	// pointed elsewhere after the approval opens the review again.
	where := "a remote that is not set up yet, so the push will fail."
	if remote, url, err := pushTarget(ctx, r); err == nil {
		where = "the remote `" + remote + "`, at this address:\n\n" + fenced("", url)
	}
	fmt.Fprintf(&b, "## To be pushed\n\nPush pushes these commits to the branch `%s` and opens the pull request with the text above. Nothing is pushed if you end the review any other way. They go to %s\n\n", r.Branch, where)
	// A commit's message is the agent's text. It is shown as it is, in a
	// fenced block, so nothing in it is read as Markdown or HTML: it cannot
	// hide a line, draw a heading, or pass for handcar's own words.
	hashes, err := git(ctx, r.Worktree, "rev-list", "--reverse", "--first-parent", r.commitsFrom()+".."+r.Committed)
	if err != nil {
		return "", err
	}
	for _, hash := range strings.Fields(hashes) {
		msg, err := git(ctx, r.Worktree, "log", "-1", "--format=%B", hash)
		if err != nil {
			return "", err
		}
		b.WriteString("### Commit `" + hash[:min(len(hash), 10)] + "`\n\n" + fenced("", msg) + "\n")
	}
	b.WriteString("## The change\n\n")
	stat, err := git(ctx, r.Worktree, "diff", "--stat", r.from(), r.Committed)
	if err != nil {
		return "", err
	}
	diff, err := git(ctx, r.Worktree, "diff", r.from(), r.Committed)
	if err != nil {
		return "", err
	}
	lines := strings.Split(diff, "\n")
	cut := ""
	if len(lines) > maxPushDiffLines {
		cut = fmt.Sprintf("\nThe first %d of %d lines are shown. The commits hold exactly the work you approved at the code review.\n", maxPushDiffLines, len(lines))
		lines = lines[:maxPushDiffLines]
	}
	b.WriteString(fenced("", stat) + "\n" + fenced("diff", strings.Join(lines, "\n")) + cut)
	return b.String(), nil
}

// fenced is text in a Markdown code block that the text cannot close: the
// fence is longer than any run of backticks in it. lang names the block's
// language, or is empty.
func fenced(lang, text string) string {
	fence := "```"
	for strings.Contains(text, fence) {
		fence += "`"
	}
	return fence + lang + "\n" + strings.TrimRight(text, "\n") + "\n" + fence + "\n"
}

// hiddenText is what to say when a pull request text holds something the
// reviewer's page does not show them, or "" when it holds none. The text is
// sent to the pull request as it is, so the reviewer must see all of it.
func hiddenText(body string) string {
	if strings.Contains(body, pushMarker) {
		return "The pull request text holds handcar's own marker line. Take it out."
	}
	// Read as a Markdown page reads it, not by pattern: what is code and what
	// is HTML depends on the whole document. The word after the text shows
	// whether the text left a block open that swallows what follows it.
	const after = "prereviewendoftext"
	src := []byte(body + "\n\n" + after)
	refs := parser.NewContext()
	doc := goldmark.New(goldmark.WithExtensions(extension.GFM)).Parser().Parse(text.NewReader(src), parser.WithContext(refs))
	html := false
	_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if k := n.Kind(); entering && (k == ast.KindHTMLBlock || k == ast.KindRawHTML) {
			html = true
		}
		return ast.WalkContinue, nil
	})
	last := doc.LastChild()
	switch {
	case html:
		return "The pull request text holds HTML outside a code block. A page can hide HTML, or draw it as something else, and the reviewer approves only what they can see. Write it as Markdown, or put the tag in backticks."
	case len(refs.References()) > 0:
		return "The pull request text holds a link definition (a line like `[name]: address`), which a page does not show. Write the link in place: `[text](address)`."
	case last == nil || last.Kind() != ast.KindParagraph || string(bytes.TrimSpace(last.Lines().Value(src))) != after:
		return "The pull request text opens a code block and does not close it."
	}
	return ""
}

// pushReview is the reviewer's last look: the pull request text and the
// commits, in one file. Approving it pushes the branch and opens the pull
// request. Nothing leaves the machine before that.
//
// The commit is pushed by its id, not by the branch's name, so what was
// checked is what is sent.
func (d Deps) pushReview(ctx context.Context, r *Run) (Stage, error) {
	if !(r.Handed && d.Next) && r.PushApproved == "" {
		d.fixSend(ctx, r) // fixed as the page is built: the page shows it, and sending uses it
	}
	r.SendWords = sendWords(r.SendWay)
	file := d.path(r, pushFile)
	var approvedText string
	if data, err := os.ReadFile(file); err == nil && r.PushApproved != "" && hashBytes(data) == r.PushApproved {
		// Approved already, and the push or the pull request then failed: the
		// reviewer is not asked a second time for the same file.
		approvedText = string(data)
	} else {
		r.PushApproved = ""
		if !(r.Handed && d.Next) || quickSend(r) {
			// The text the agent wrote, or what an earlier round of this
			// review left above the marker.
			text, err := os.ReadFile(d.path(r, prFile))
			if err != nil {
				return "", err
			}
			// An earlier last review's edits stand, but not on Commit and
			// push: what is sent is what the card showed.
			if top, _, found := strings.Cut(string(data), pushMarker); found && strings.TrimSpace(top) != "" && !quickSend(r) {
				text = []byte(withoutBanner(top))
			}
			doc, err := d.pushDoc(ctx, r, string(text))
			if err != nil {
				return "", err
			}
			if err := library.WriteFileAtomic(file, []byte(doc), 0o600); err != nil {
				return "", err
			}
			if quickSend(r) {
				// Sent as built, not read back from the file.
				if !d.sendStill(r) {
					return StageCodeReview, nil
				}
				approvedText = doc
			}
		}
	}
	if approvedText == "" {
		var err error
		approvedText, err = d.lastReviewStage(ctx, r, file, "the pull request text and the commits to be pushed",
			"Their comments can change the pull request text: the part of the file between the line `"+bannerEnd+"` and the line `"+pushMarker+"`. Edit only that part, and keep both lines. Change no file in "+r.Worktree+" and make no commit: the commits are the work they approved. If the work itself must change, for example to fix what a review found, change it in "+r.Worktree+" without committing and run `"+Command+" exec next "+r.ID+"`: this review ends, and the work goes back to the code review.")
		if err != nil {
			return "", err
		}
		r.PushApproved = hashBytes([]byte(approvedText))
	}
	// The commits are still the ones the review showed, and still the approved work.
	commit, next, err := d.approvedCommit(ctx, r)
	if commit == "" {
		return next, err
	}
	top, shown, _ := strings.Cut(approvedText, pushMarker)
	// The banner is for the reviewer and is not sent, so it must be exactly
	// what exec wrote: anything added to it could hide the text below from the
	// page, or draw it as something else.
	if !keptBanner(top, lastBanner(r, "")) {
		r.PushApproved = ""
		return "", &StopError{Reason: "The banner at the top of the last review's file was changed, so what the page showed cannot be trusted. Put it back, or delete the file, then run `" + r.resume + "`."}
	}
	top = withoutBanner(top)
	if now, err := d.shownSummary(ctx, r, true); err != nil {
		return "", err
	} else if commit != r.Committed || strings.TrimSpace(shown) != strings.TrimSpace(now) {
		r.Committed, r.PushApproved = commit, ""
		r.Notes = []string{"The commits changed after the reviewer saw them."}
		return StagePushReview, nil
	}
	if problem := hiddenText(top); problem != "" {
		// Edited in during the review: it does not go to the pull request.
		r.PushApproved = ""
		return "", &StopError{Reason: problem + " `" + r.resume + "` opens the review again."}
	}
	top, reply, _ := strings.Cut(top, replyHeading)
	title, body, _ := strings.Cut(strings.TrimSpace(top), "\n")
	title, body = strings.TrimSpace(strings.TrimLeft(title, "# ")), strings.TrimSpace(body)
	if title == "" {
		return "", &StopError{Reason: "The approved pull request text has no title: its first line is the title. `" + r.resume + "` opens the review again."}
	}
	// The quiz is the first send's: a round on the pull request has none.
	if !quickSend(r) && d.quizHold(ctx, r) {
		return StagePushReview, nil
	}
	commits, err := git(ctx, r.Worktree, "log", "--first-parent", "--format=%h %s", r.commitsFrom()+".."+commit)
	if err != nil {
		return "", err
	}
	for _, line := range strings.Split(commits, "\n") {
		fmt.Fprintf(d.Out, "PUSH   %s\n", line)
	}
	if r.SendWay != "" && r.SendWay != sendGitHub {
		target, shown, err := d.sendOther(ctx, r, commit, title, body)
		if err != nil {
			return "", &StopError{Reason: fmt.Sprintf("The change could not be sent: %v. It is committed on %s in %s. Once that works, run `%s`.", err, r.Branch, r.Worktree, r.resume)}
		}
		r.sent(commit, target)
		sentText := []byte(title + "\n\n" + body + "\n")
		if err := library.WriteFileAtomic(d.path(r, prFile), sentText, 0o600); err != nil {
			return "", err
		}
		r.SentText = hashBytes(sentText)
		_ = os.Remove(d.path(r, pushFile))
		_ = os.Remove(d.path(r, commitMsgName(r)))
		r.PushApproved, r.CodeApproved, r.Ship, r.SendCard = "", "", "", ""
		fmt.Fprintf(d.Out, "SENT   %s\n", shown)
		d.notify(ctx, r, "The change is sent.", "", "")
		if r.watched(&r.RepoState) && !r.NoWatch {
			fmt.Fprintf(d.Out, "WATCH  no host: %s is watched with git until its base holds the change\n", r.Branch)
			return StageWatch, nil
		}
		return StageDone, nil
	}
	// Sent to the address the review showed, not to the remote's name: the
	// name's other settings are configuration the agent can write.
	target, err := d.push(ctx, r, commit)
	if err != nil {
		return "", &StopError{Reason: fmt.Sprintf("The work could not be pushed: %v. It is committed on %s in %s. Once pushing works, run `%s`.", err, r.Branch, r.Worktree, r.resume)}
	}
	url := r.PR
	if url == "" {
		var err error
		if url, err = d.openWithHost(ctx, r, target, title, body); err != nil {
			return "", &StopError{Reason: fmt.Sprintf("The branch is pushed, but the pull request could not be opened: %v. Once that works, run `%s`.", err, r.resume)}
		}
		r.PR = url
		d.notify(ctx, r, "The pull request is open.", url, "")
		d.ticketStep(ctx, r, r.ReviewStore, stepReview, []string{url})
	} else if err := d.prHost(ctx, &r.RepoState).EditPR(ctx, r.Worktree, url, title, body); err != nil {
		fmt.Fprintf(d.Out, "NOTE   the pull request's text was not updated: %v\n", err)
	}
	// What the merge page shows and the merge uses, and what a later round
	// compares its text with.
	sentText := []byte(title + "\n\n" + body + "\n")
	if err := library.WriteFileAtomic(d.path(r, prFile), sentText, 0o600); err != nil {
		return "", err
	}
	r.SentText = hashBytes(sentText)
	if reply = strings.TrimSpace(reply); reply != "" {
		key, err := d.prHost(ctx, &r.RepoState).Comment(ctx, r.Worktree, url, reply)
		if err != nil {
			return "", &StopError{Reason: fmt.Sprintf("The reply could not be posted: %v. Once that works, run `%s`.", err, r.resume)}
		}
		r.Seen = append(r.Seen, key)
		fmt.Fprintln(d.Out, "REPLY  posted on the pull request")
	}
	// Recorded only now that the round is complete: until then a resume shows
	// and sends the same change.
	r.sent(commit, target)
	_ = os.Remove(d.path(r, repliesFile))
	_ = os.Remove(d.path(r, pushFile))
	_ = os.Remove(d.path(r, commitMsgName(r)))
	r.PushApproved, r.CodeApproved, r.Ship, r.SendCard = "", "", "", ""
	if r.NoWatch {
		fmt.Fprintf(d.Out, "DONE   %s\n", url)
		return StageDone, nil
	}
	fmt.Fprintf(d.Out, "PR     %s\n", url)
	return StageWatch, nil
}

// push sends commit to the run's branch and returns the address it went to.
// The first push creates the branch, forced, since it is the run's own and an
// earlier attempt may have left a commit there. After that the address is the
// one the reviewer approved, and the push is never forced: if someone else
// pushed, it is refused.
func (d Deps) push(ctx context.Context, r *Run, commit string) (string, error) {
	_, target, err := pushTarget(ctx, r)
	if err != nil {
		return "", err
	}
	args := []string{"-c", "protocol.ext.allow=never", "-c", "protocol.fd.allow=never", "push"}
	switch {
	case r.Pushed == "" && !r.AdoptedBranch:
		args = append(args, "--force")
	case r.Pushed == "":
		// A branch the run took over may hold someone else's pushed work: the
		// first push is plain, and git refuses it if it would lose commits.
	case target != r.PushURL:
		return "", fmt.Errorf("the push address is now %s, not %s as you approved it", shownAddr(target), shownAddr(r.PushURL))
	case commit == r.Pushed:
		return target, nil
	}
	_, err = git(ctx, r.Worktree, append(args, "--end-of-options", target, commit+":refs/heads/"+r.Branch)...)
	return target, err
}

// strayCommits is what to tell the agent when a commit on the branch cannot be
// pushed as the approved work, or "" when all can. A merge brings in history
// from elsewhere. Every other commit must leave each file it touches exactly
// as the approved work has it, content and mode, or deleted where the approved
// work deletes it. So each commit is a part of what the reviewer saw, and the
// history holds nothing else, not even something a later commit removes.
func strayCommits(ctx context.Context, r *Run, commit string) (string, error) {
	// A base merge brings in files the reviewer did not see. The check of the
	// commit's tree against the approved work, before this one, covers them.
	if r.MergeTip != "" {
		return baseMergeCommit(ctx, r, commit)
	}
	// The commits still to push; those before were checked when they were.
	span := r.commitsFrom() + ".." + commit
	if merges, err := git(ctx, r.Worktree, "rev-list", "--merges", span); err != nil {
		return "", err
	} else if merges != "" {
		return fmt.Sprintf("The branch %s holds a merge commit, which cannot be pushed as this run's work. Commit the approved work without one.", r.Branch), nil
	}
	approved, err := rawChanges(ctx, r, r.commitsFrom(), r.CodeApproved)
	if err != nil {
		return "", err
	}
	list, err := git(ctx, r.Worktree, "rev-list", span)
	if err != nil {
		return "", err
	}
	var stray []string
	for _, c := range strings.Fields(list) {
		changes, err := rawChanges(ctx, r, c+"^", c)
		if err != nil {
			return "", err
		}
		for path, state := range changes {
			if approved[path] != state && !slices.Contains(stray, path) {
				stray = append(stray, path)
			}
		}
	}
	if len(stray) > 0 {
		slices.Sort(stray)
		return fmt.Sprintf("A commit on %s holds something other than the work the reviewer approved, in: %s. Each commit must leave every file it touches exactly as it is now. Undo the commits and keep the files (`git reset --soft %s`), then commit again.", r.Branch, strings.Join(stray, ", "), r.Base), nil
	}
	return "", nil
}

// rawChanges is what differs from one tree to another: each changed path, with
// the mode and the object the second tree holds there (zeros for a deletion).
func rawChanges(ctx context.Context, r *Run, from, to string) (map[string]string, error) {
	// -z: "<:old mode> <new mode> <old object> <new object> <status>" NUL path NUL.
	out, err := gitRaw(ctx, r.Worktree, nil, "diff-tree", "-r", "--no-renames", "-z", from, to)
	if err != nil {
		return nil, err
	}
	changes := map[string]string{}
	fields := strings.Split(string(out), "\x00")
	for i := 0; i+1 < len(fields); i += 2 {
		meta := strings.Fields(fields[i])
		if len(meta) != 5 {
			return nil, fmt.Errorf("git diff-tree: unexpected line %q", fields[i])
		}
		changes[fields[i+1]] = meta[1] + " " + meta[3]
	}
	return changes, nil
}

// gitRaw is git's output as bytes, untrimmed: a file's content, or a list
// separated by NUL.
func gitRaw(ctx context.Context, dir string, env []string, args ...string) ([]byte, error) {
	return gitIn(ctx, dir, env, "", args...)
}

// gitIn is gitRaw with stdin as git's input.
func gitIn(ctx context.Context, dir string, env []string, stdin string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	if len(env) > 0 {
		cmd.Env = append(os.Environ(), env...)
	}
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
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

// sendWordsOr is SendWords, or the pull request's words for a run that has none.
func (r *Run) sendWordsOr() string {
	if r.SendWords == "" {
		return sendWords(sendGitHub)
	}
	return r.SendWords
}
