package execrun

import (
	"context"
	"fmt"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/livetemplate/handcar/internal/library"
)

// A run of several repositories keeps every guard of a run of one, applied to
// each. The code that does so works on the embedded RepoState, so it is run
// for another repository by putting that one there for the length of a call.

// on runs f with repository i as the run's embedded one.
func (r *Run) on(i int, f func() error) error {
	if i <= 0 || i > len(r.More) {
		return f()
	}
	r.exchange(i)
	r.swapped = append(r.swapped, i)
	defer func() {
		r.swapped = r.swapped[:len(r.swapped)-1]
		r.exchange(i)
	}()
	return f()
}

// onNamed runs f with each repository named in names as the embedded one.
func (r *Run) onNamed(names []string, f func() error) error {
	for i, st := range r.Repos() {
		if !slices.Contains(names, st.Name) {
			continue
		}
		if err := r.on(i, f); err != nil {
			return err
		}
	}
	return nil
}

// exchange swaps repository i with the embedded one.
func (r *Run) exchange(i int) {
	other := r.More[i-1]
	r.RepoState, *other = *other, r.RepoState
}

// inOrder is r with its repositories where they belong, whatever on has
// swapped: what is written to disk must never depend on where in the code the
// write happens.
func (r *Run) inOrder() *Run {
	if len(r.swapped) == 0 && r.held == nil {
		return r
	}
	c := *r
	c.More = make([]*RepoState, len(r.More))
	for i, st := range r.More {
		one := *st
		c.More[i] = &one
	}
	for i := len(r.swapped) - 1; i >= 0; i-- {
		c.exchange(r.swapped[i])
	}
	c.swapped = nil
	if r.held != nil {
		c.RepoState, c.held = *r.held, nil
	}
	return &c
}

func (r *Run) multi() bool { return len(r.More) > 0 }

// suffix names the embedded repository in a file name or a title.
func (r *Run) suffix(sep string) string {
	if r.Name == "" {
		return ""
	}
	return sep + r.Name
}

// changed reports whether the embedded repository's work differs from where it
// stands: the commit it was cut from, or the last one pushed.
func (d Deps) changed(ctx context.Context, r *Run) (bool, error) {
	tree, err := workTree(ctx, d.path(r, "approval.index"), r)
	if err != nil {
		return false, err
	}
	was, err := git(ctx, r.Worktree, "rev-parse", r.commitsFrom()+"^{tree}")
	return tree != was, err
}

// workSinceCommit lists the files changed in any of the run's worktrees and
// not committed, review stores left out.
func (d Deps) workSinceCommit(ctx context.Context, r *Run) ([]string, error) {
	var files []string
	for i := range r.Repos() {
		err := r.on(i, func() error {
			// -z: entries end in NUL, untrimmed and unquoted, so a name is
			// read as git wrote it.
			out, err := gitRaw(ctx, r.Worktree, nil, "status", "--porcelain", "-z", "--untracked-files=all", "--", ".", ":(exclude).handcar", ":(exclude).prereview")
			if err != nil {
				return err
			}
			for _, entry := range strings.Split(string(out), "\x00") {
				if len(entry) > 3 {
					name := entry[3:]
					if r.multi() {
						name = r.Name + "/" + name
					}
					files = append(files, name)
				}
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return files, nil
}

// codeReviews is the code review of each changed repository, one after
// another. A run of one is its one code review.
func (d Deps) codeReviews(ctx context.Context, r *Run) (Stage, error) {
	if !r.multi() {
		return d.codeReview(ctx, r)
	}
	if r.oneReview() {
		return d.codeReviewAll(ctx, r)
	}
	if d.pendingChange(r) {
		r.At = 0
		return d.changeGoalFrom(r, StageCodeReview), nil
	}
	for ; r.At <= len(r.More); r.At++ {
		var next Stage
		skip := false
		err := r.on(r.At, func() error {
			changed, err := d.changed(ctx, r)
			if err != nil || !changed {
				skip = true
				return err
			}
			if !(r.Handed && d.Next) && r.CodeApproved != "" {
				if tree, terr := workTree(ctx, d.path(r, "approval.index"), r); terr == nil && tree == r.CodeApproved {
					skip = true // approved, and unchanged since
					return nil
				}
			}
			next, err = d.codeReview(ctx, r)
			return err
		})
		if err != nil {
			return "", err
		}
		if skip {
			r.Handed = false // what was handed out was not for the next one
			continue
		}
		if next != StageCheck {
			r.At = 0
			return next, nil
		}
		r.Handed = false // the next repository's review is a new task
	}
	r.At = 0
	return StageCheck, nil
}

// approvedAll reports whether every changed repository's work was approved.
func (d Deps) approvedAll(ctx context.Context, r *Run) (bool, error) {
	any := false
	for i := range r.Repos() {
		ok := true
		err := r.on(i, func() error {
			changed, err := d.changed(ctx, r)
			if err != nil || !changed {
				return err
			}
			any = true
			// Approved as it is now: an edit since needs its review again.
			tree, err := workTree(ctx, d.path(r, "approval.index"), r)
			ok = r.CodeApproved != "" && tree == r.CodeApproved
			return err
		})
		if err != nil || !ok {
			return false, err
		}
	}
	return any, nil
}

func (d Deps) prName(r *Run) string {
	if r.Name == "" {
		return prFile
	}
	return "pr-" + r.Name + ".md"
}

// commits is the commit stage: the agent commits in each approved repository
// and writes each pull request's text.
func (d Deps) commits(ctx context.Context, r *Run) (Stage, error) {
	if !r.multi() {
		return d.openPR(ctx, r)
	}
	type one struct{ Name, Dir, Output, Guide, Merge string }
	var list []one
	var at []int
	if sendNames(r) != nil && !d.sendStill(r) {
		return StageCodeReview, nil
	}
	for i, st := range r.Repos() {
		if st.CodeApproved != "" && st.Ship == ShipPush {
			// exec commits with the message the card showed, and the text is
			// the one sent.
			var next Stage
			if err := r.on(i, func() (err error) { next, err = d.commitApproved(ctx, r); return err }); err != nil || next != "" {
				return next, err
			}
			at = append(at, i)
			continue
		}
		if st.CodeApproved != "" && st.Ship != "" {
			name := ""
			_ = r.on(i, func() error { name = d.path(r, d.prName(r)); return nil })
			guide := ""
			_ = r.on(i, func() error { guide = d.guideFor(ctx, r); return nil })
			list = append(list, one{st.Name, st.Worktree, name, guide, st.mergeNote()})
			at = append(at, i)
		}
	}
	if at == nil {
		return StageCodeReview, nil
	}
	if list != nil {
		err := d.do(ctx, r, Task{Kind: TaskWork, Text: prompt("commit-multi", map[string]any{"Repos": list, "GoalPath": d.path(r, goalFile), "InputPath": d.path(r, inputFile), "Skills": d.skillsFor(prFile)})})
		if err != nil {
			return "", err
		}
	}
	for _, i := range at {
		var next Stage
		stop := false
		err := r.on(i, func() error {
			text, err := os.ReadFile(d.path(r, d.prName(r)))
			title, _, _ := strings.Cut(strings.TrimSpace(string(text)), "\n")
			if err != nil || strings.TrimSpace(strings.TrimLeft(title, "# ")) == "" {
				stop = true
				next, err = againText(r, "There is no pull request text for "+r.Name+" at "+d.path(r, d.prName(r))+".")
				return err
			}
			if problem := hiddenText(string(text)); problem != "" {
				stop = true
				next, err = againText(r, r.Name+": "+problem)
				return err
			}
			if found := d.checkDraft(r, d.prName(r), prFile, string(text)); found != nil {
				stop = true
				next, err = againText(r, found...)
				return err
			}
			if styled, found := d.prTextProblem(ctx, r, d.prName(r), string(text)); found != nil {
				stop = true
				next, err = againText(r, found...)
				return err
			} else if styled != string(text) {
				if err := library.WriteFileAtomic(d.path(r, d.prName(r)), []byte(strings.TrimSpace(styled)+"\n"), 0o600); err != nil {
					return err
				}
			}
			commit, to, err := d.approvedCommit(ctx, r)
			if commit == "" {
				if to == StageCommit && r.Ship == ShipPush {
					r.Ship = ShipCommit // the agent puts it right, as on the first send
				}
				stop, next = true, to
				return err
			}
			r.Committed = commit
			fmt.Fprintf(d.Out, "COMMIT %s %.10s\n", r.Name, commit)
			return nil
		})
		if err != nil {
			return "", err
		}
		if stop {
			return next, nil
		}
	}
	return StagePushReview, nil
}

// together opens the list of the run's other pull requests in each one's text.
const together = "These go together, merged in this order:"

// repoHeading opens a repository's part of the last review.
func repoHeading(name string) string { return "# Repository: " + name + " (heading by handcar)" }

func multiBanner(r *Run, text string) string {
	return withBanner("Last review: before anything is pushed",
		"You are reviewing what run "+r.ID+" will send, repository by repository. **"+nextStepAt(r, StagePushReview)+"** sends each the way you confirmed ("+r.SendWords+"); a pull request carries the others' links added to its text. Nothing is pushed any other way."+r.quizNote()+r.ticketNoteLine()+r.stillFound(), text)
}

// shipping is the repositories with a commit waiting to be pushed.
func shipping(r *Run) []int {
	var at []int
	for i, st := range r.Repos() {
		if st.CodeApproved != "" && st.Committed != "" {
			at = append(at, i)
		}
	}
	return at
}

// lastReviews is the last review. For several repositories it is one page, and
// one approval pushes them all.
func (d Deps) lastReviews(ctx context.Context, r *Run) (Stage, error) {
	// The agent changed the work while the last review was open, for example
	// to fix what a review found: the page no longer shows what would be
	// pushed. That review ends, and the work goes back to the code review.
	if files, err := d.workSinceCommit(ctx, r); err != nil {
		return "", err
	} else if len(files) > 0 {
		if r.ReviewStore != "" && d.StopReview != nil {
			d.StopReview(r.ReviewStore)
		}
		r.PushApproved, r.Handed = "", false
		why := "The work changed during the last review (" + strings.Join(files, ", ") + "), so it goes back to the code review."
		d.Store.record(r.ID, Entry{Note: why})
		fmt.Fprintln(d.Out, "BACK   "+why)
		r.At = 0
		return StageCodeReview, nil
	}
	if !r.multi() {
		return d.pushReview(ctx, r)
	}
	var ways []string
	for i := range r.Repos() {
		_ = r.on(i, func() error {
			if !(r.Handed && d.Next) && r.PushApproved == "" {
				d.fixSend(ctx, r) // fixed as the page is built
			}
			ways = append(ways, r.Name+": "+sendWords(r.SendWay))
			return nil
		})
	}
	r.SendWords = strings.Join(ways, "; ")
	file := d.path(r, pushFile)
	data, _ := os.ReadFile(file)
	at := shipping(r)
	if len(at) == 0 {
		// Nothing is waiting: an earlier call finished.
		if r.NoWatch {
			return StageDone, nil
		}
		return StageWatch, nil
	}
	var approvedText string
	if r.PushApproved != "" && hashBytes(data) == r.PushApproved {
		approvedText = string(data) // approved; a push then failed
	} else {
		r.PushApproved = ""
		if !(r.Handed && d.Next) || quickSend(r) {
			var page strings.Builder
			for k, i := range at {
				if err := r.on(i, func() error {
					text, err := os.ReadFile(d.path(r, d.prName(r)))
					if err != nil {
						return err
					}
					summary, err := d.shownSummary(ctx, r, k == 0)
					if err != nil {
						return err
					}
					body := strings.TrimSpace(string(text))
					// What an earlier round of this review left stands, but not on
					// Commit and push: what is sent is what the card showed.
					if _, section, found := strings.Cut(string(data), repoHeading(r.Name)); found && !quickSend(r) {
						if top, _, found := strings.Cut(section, pushMarker); found && strings.TrimSpace(top) != "" {
							body, _, _ = strings.Cut(strings.TrimSpace(top), replyHeading)
							body = strings.TrimSpace(body)
						}
					}
					// A reply is public text, so it is on the page that is approved,
					// with the repository whose pull request it goes on.
					if reply, err := os.ReadFile(d.path(r, repliesFile)); err == nil && strings.TrimSpace(string(reply)) != "" && i == r.Commented {
						body += "\n\n" + replyHeading + "\n\n" + strings.TrimSpace(string(reply))
					}
					page.WriteString(repoHeading(r.Name) + "\n\n" + body + "\n\n" + pushMarker + "\n\n" + strings.TrimSpace(summary) + "\n\n")
					return nil
				}); err != nil {
					return "", err
				}
			}
			doc := multiBanner(r, page.String())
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
		if approvedText == "" {
			var err error
			approvedText, err = d.lastReviewStage(ctx, r, file, "the pull request texts and the commits to be pushed",
				"Their comments can change a pull request's text: under its repository's heading, above the line `"+pushMarker+"`. Edit only that. Keep every heading and marker line. Change no file in the worktrees and make no commit.")
			if err != nil {
				return "", err
			}
			r.PushApproved = hashBytes([]byte(approvedText))
		}
	}
	altered := func() (Stage, error) {
		r.PushApproved = ""
		return "", &StopError{Reason: "The last review's page was altered outside its pull request texts. Delete " + file + " and run `" + r.resume + "`."}
	}
	if !keptBanner(approvedText, multiBanner(r, "")) {
		return altered()
	}
	rest := withoutBanner(approvedText)
	type pr struct{ title, body, reply string }
	texts := map[int]pr{}
	for n, i := range at {
		name := r.Repos()[i].Name
		var section string
		after, found := strings.CutPrefix(rest, repoHeading(name))
		if !found {
			return altered()
		}
		if n+1 < len(at) {
			var more bool
			section, rest, more = strings.Cut(after, repoHeading(r.Repos()[at[n+1]].Name))
			if !more {
				return altered()
			}
			rest = repoHeading(r.Repos()[at[n+1]].Name) + rest
		} else {
			section = after
		}
		top, shown, found := strings.Cut(section, pushMarker)
		if !found {
			return altered()
		}
		if hidden := hiddenText(top); hidden != "" {
			r.PushApproved = ""
			return "", &StopError{Reason: name + ": " + hidden + " `" + r.resume + "` opens the review again."}
		}
		top, reply, _ := strings.Cut(top, replyHeading)
		title, body, _ := strings.Cut(strings.TrimSpace(top), "\n")
		texts[i] = pr{strings.TrimSpace(strings.TrimLeft(title, "# ")), strings.TrimSpace(body), strings.TrimSpace(reply)}
		if texts[i].title == "" {
			return altered()
		}
		// Every repository is checked before any is pushed.
		var moved bool
		var next Stage
		if err := r.on(i, func() error {
			if r.Pushed == r.Committed {
				return nil // pushed by an earlier attempt
			}
			commit, to, err := d.approvedCommit(ctx, r)
			if commit == "" {
				moved, next = true, to
				return err
			}
			now, err := d.shownSummary(ctx, r, n == 0)
			if err != nil {
				return err
			}
			if commit != r.Committed || strings.TrimSpace(shown) != strings.TrimSpace(now) {
				r.Committed, moved, next = commit, true, StagePushReview
			}
			return nil
		}); err != nil {
			return "", err
		}
		if moved {
			r.PushApproved = ""
			return next, nil
		}
	}
	// The quiz is the first send's: a round on the pull request has none.
	if !quickSend(r) && d.quizHold(ctx, r) {
		return StagePushReview, nil
	}
	var links []string
	for _, i := range at {
		if err := r.on(i, func() error {
			if r.Pushed == r.Committed && r.PR != "" {
				links = append(links, r.PR)
				return nil
			}
			if r.SendWay != "" && r.SendWay != sendGitHub {
				if r.Pushed == r.Committed {
					return nil // sent by an earlier attempt
				}
				target, shown, err := d.sendOther(ctx, r, r.Committed, texts[i].title, texts[i].body)
				if err != nil {
					return &StopError{Reason: fmt.Sprintf("%s could not be sent: %v. The others that were sent stay. Run `%s` once it can.", r.Name, err, r.resume)}
				}
				r.sent(r.Committed, target)
				fmt.Fprintf(d.Out, "SENT   %s %s\n", r.Name, shown)
				return nil
			}
			target, err := d.push(ctx, r, r.Committed)
			if err != nil {
				return &StopError{Reason: fmt.Sprintf("%s could not be pushed: %v. The others that were pushed stay. Run `%s` once it can.", r.Name, err, r.resume)}
			}
			if r.PR == "" {
				url, err := d.openWithHost(ctx, r, target, texts[i].title, texts[i].body)
				if err != nil {
					return &StopError{Reason: fmt.Sprintf("%s is pushed, but its pull request could not be opened: %v. Run `%s` once it can.", r.Name, err, r.resume)}
				}
				r.PR = url
			}
			r.sent(r.Committed, target)
			links = append(links, r.PR)
			fmt.Fprintf(d.Out, "PR     %s %s\n", r.Name, r.PR)
			return nil
		}); err != nil {
			return "", err
		}
	}
	d.ticketStep(ctx, r, r.ReviewStore, stepReview, links)
	// Only what the approved page held is posted, never the file again.
	for _, i := range at {
		if texts[i].reply == "" {
			continue
		}
		st := r.Repos()[i]
		if st.PR == "" {
			continue // sent another way: there is no pull request to reply on
		}
		key, err := d.prHost(ctx, st).Comment(ctx, st.Worktree, st.PR, texts[i].reply)
		if err != nil {
			return "", &StopError{Reason: fmt.Sprintf("The reply could not be posted: %v. Run `%s` once it can.", err, r.resume)}
		}
		r.Seen = append(r.Seen, st.Name+":"+key)
		fmt.Fprintln(d.Out, "REPLY  posted on "+st.PR)
	}
	_ = os.Remove(d.path(r, repliesFile))
	// Each says what it goes with.
	for _, i := range at {
		if err := r.on(i, func() error {
			body, _, _ := strings.Cut(texts[i].body, together)
			body = strings.TrimSpace(body)
			if len(links) > 1 {
				body += "\n\n" + together + "\n- " + strings.Join(links, "\n- ")
			}
			sentText := []byte(texts[i].title + "\n\n" + body + "\n")
			if err := library.WriteFileAtomic(d.path(r, d.prName(r)), sentText, 0o600); err != nil {
				return err
			}
			r.SentText = hashBytes(sentText)
			_ = os.Remove(d.path(r, commitMsgName(r)))
			if r.PR == "" {
				r.CodeApproved, r.Ship = "", ""
				return nil
			}
			if err := d.prHost(ctx, &r.RepoState).EditPR(ctx, r.Worktree, r.PR, texts[i].title, body); err != nil {
				fmt.Fprintf(d.Out, "NOTE   %s: the pull request's text was not updated: %v\n", r.Name, err)
			}
			r.CodeApproved, r.Ship = "", ""
			return nil
		}); err != nil {
			return "", err
		}
	}
	_ = os.Remove(file)
	r.PushApproved, r.SendCard = "", ""
	if len(links) == 0 {
		d.notify(ctx, r, "The changes are sent.", "", "")
		if !r.NoWatch && slices.ContainsFunc(r.Repos(), r.watched) {
			fmt.Fprintln(d.Out, "WATCH  no host: each change is watched with git until its base holds it")
			return StageWatch, nil
		}
		fmt.Fprintln(d.Out, "DONE   every repository's change is sent")
		return StageDone, nil
	}
	d.notify(ctx, r, "The pull requests are open.", links[0], "")
	if r.NoWatch {
		fmt.Fprintf(d.Out, "DONE   %s\n", strings.Join(links, " "))
		return StageDone, nil
	}
	return StageWatch, nil
}

// localLinks is the lines a run of several repositories added that point at a
// folder on this machine: how they were linked for testing, which must not be
// committed.
func (d Deps) localLinks(ctx context.Context, r *Run) ([]string, error) {
	if r.Root == "" {
		return nil, nil
	}
	var found []string
	for i := range r.Repos() {
		if err := r.on(i, func() error {
			tree, err := workTree(ctx, d.path(r, "approval.index"), r)
			if err != nil {
				return err
			}
			diff, err := git(ctx, r.Worktree, "diff", "--no-color", "--unified=0", r.from(), tree)
			if err != nil {
				return err
			}
			file := ""
			for _, line := range strings.Split(diff, "\n") {
				if f, ok := strings.CutPrefix(line, "+++ b/"); ok {
					file = f
					continue
				}
				added, ok := strings.CutPrefix(line, "+")
				if !ok || strings.HasPrefix(line, "+++") {
					continue
				}
				if isLocalLink(file, added, r.Workspace) {
					found = append(found, r.Name+"/"+file+": "+strings.TrimSpace(added))
				}
			}
			return nil
		}); err != nil {
			return nil, err
		}
	}
	return found, nil
}

var (
	goReplaceLocalRE = regexp.MustCompile(`=>\s*(\.{1,2}/|/)`)
	npmLocalRE       = regexp.MustCompile(`"\s*:\s*"(file|link|portal|workspace):(\.{1,2}/|/)`)
)

// isLocalLink reports whether a line added to file points at this machine.
func isLocalLink(file, line, workspace string) bool {
	switch base := path.Base(file); {
	case workspace != "" && strings.Contains(line, workspace+"/"):
		return true
	case base == "go.mod" && goReplaceLocalRE.MatchString(line):
		return true
	case base == "package.json" && npmLocalRE.MatchString(line):
		return true
	case base == "go.work":
		return true
	}
	return false
}

// changedRepos is the names of the repositories whose work differs from where
// it stands, the embedded one's excepted when skip is its name.
func (d Deps) changedRepos(ctx context.Context, r *Run, skip string) ([]string, error) {
	var names []string
	for i := range r.Repos() {
		if err := r.on(i, func() error {
			if skip != "" && r.Name == skip {
				return nil
			}
			changed, err := d.changed(ctx, r)
			if changed {
				names = append(names, r.Name)
			}
			return err
		}); err != nil {
			return nil, err
		}
	}
	return names, nil
}
