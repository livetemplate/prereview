package execrun

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
)

// A round on the pull request is approved with one tap, Commit and push: the
// fix agent writes its commit message with the fix, the code review shows it
// on a card, and after the checks exec commits the approved tree with that
// message and pushes, with no last review.

// ShipPush is what tapping Commit and push allows: exec commits the approved
// work with the agent's message, and pushes it.
const ShipPush = "commit and push"

// sendRule is the rule of the card that shows what Commit and push sends.
const sendRule = "To be committed and pushed"

// commitMsgName is the file the fix agent writes the round's commit message
// to, in the run's folder.
func commitMsgName(r *Run) string { return "commit" + r.suffix("-") + ".txt" }

// pushRound reports whether every repository of r is on its pull request
// already, and none is in a base merge: the work is a round on what was sent.
func (r *Run) pushRound() bool {
	for _, st := range r.Repos() {
		if st.Pushed == "" || st.ReviewBase != "" {
			return false
		}
	}
	return true
}

// sendText is what the code review's To be committed and pushed card shows
// for the repositories in names (all of them when nil): each one's commit
// message, whether its pull request text changes, and the reply to post. It is
// "" when the round is not on the pull request, or a repository has no
// message: Commit and the last review then go on as for the first send.
func (d Deps) sendText(r *Run, names []string) string {
	if !r.pushRound() {
		return ""
	}
	var parts []string
	missing := false
	for i, st := range r.Repos() {
		if names != nil && !slices.Contains(names, st.Name) {
			continue
		}
		_ = r.on(i, func() error {
			msg, err := os.ReadFile(d.path(r, commitMsgName(r)))
			if err != nil || strings.TrimSpace(string(msg)) == "" {
				missing = true
				return nil
			}
			var b strings.Builder
			if r.Name != "" {
				b.WriteString(r.Name + "\n")
			}
			b.WriteString("Commit: " + strings.TrimSpace(string(msg)) + "\n")
			// The text is sent with the push, so the card shows it unless it
			// is known to be the one already sent.
			text, err := os.ReadFile(d.path(r, d.prName(r)))
			switch {
			case err != nil:
				missing = true // nothing to send it with
				return nil
			case r.SentText != "" && hashBytes(text) == r.SentText:
				b.WriteString("Pull request text: stays as it is.\n")
			default:
				b.WriteString("Pull request text, now:\n" + strings.TrimSpace(string(text)) + "\n")
			}
			if i == r.Commented {
				if reply, err := os.ReadFile(d.path(r, repliesFile)); err == nil && strings.TrimSpace(string(reply)) != "" {
					b.WriteString("Reply on the pull request:\n" + strings.TrimSpace(string(reply)) + "\n")
				}
			}
			parts = append(parts, strings.TrimSpace(b.String()))
			return nil
		})
	}
	if missing || parts == nil {
		return ""
	}
	return strings.Join(parts, "\n\n")
}

// addSendCard puts the To be committed and pushed card on the code review o
// opens, beside the brief's first card or on the first changed file, and
// keeps it with the brief, so its Change it sends the work back.
func (r *Run) addSendCard(ctx context.Context, o *OpenRequest) error {
	if r.SendCard == "" {
		return nil
	}
	file := ""
	for _, c := range r.Brief {
		if c.File != "" {
			file = c.File
			break
		}
	}
	if file == "" {
		var err error
		if file, err = firstChanged(ctx, r, r.from()); err != nil || file == "" {
			return err
		}
	}
	card := BriefCard{Rule: sendRule, File: file, Text: r.SendCard}
	card.ID = r.cardID(card)
	r.Brief = append(r.Brief, card)
	o.Also = append(o.Also, card.question())
	return nil
}

// quickSend reports whether every repository waiting to be pushed was
// approved with Commit and push: the push needs no last review.
func quickSend(r *Run) bool {
	at := shipping(r)
	for _, i := range at {
		if r.Repos()[i].Ship != ShipPush {
			return false
		}
	}
	return len(at) > 0
}

// commitApproved commits the approved tree with the agent's message. The
// index is set to exactly that tree and `git commit` runs, so the
// repository's hooks run. A commit already made by an earlier attempt is
// kept. When the commit fails, the work goes back to the agent with what git
// said: the stage is then StageBuild.
func (d Deps) commitApproved(ctx context.Context, r *Run) (Stage, error) {
	head, err := git(ctx, r.Worktree, "rev-parse", "HEAD")
	if err != nil {
		return "", err
	}
	if tree, err := git(ctx, r.Worktree, "rev-parse", head+"^{tree}"); err == nil && tree == r.CodeApproved && head != r.commitsFrom() {
		return "", nil
	}
	if _, err := git(ctx, r.Worktree, "read-tree", r.CodeApproved); err != nil {
		return "", err
	}
	if _, err := git(ctx, r.Worktree, "commit", "--quiet", "-F", d.path(r, commitMsgName(r))); err != nil {
		r.CodeApproved, r.Ship = "", ""
		r.Notes = []string{fmt.Sprintf("The commit of the approved work in %s failed, so nothing was pushed. Fix what it says; the reviewer then sees the work again:", r.Worktree), err.Error()}
		fmt.Fprintf(d.Out, "COMMIT failed%s: %v\n", r.suffix(" in "), err)
		return StageBuild, nil
	}
	return "", nil
}

// sendNames is the repositories approved with Commit and push, by name.
func sendNames(r *Run) []string {
	var names []string
	for _, st := range r.Repos() {
		if st.Ship == ShipPush {
			names = append(names, st.Name)
		}
	}
	return names
}

// sendStill reports whether what Commit and push would send is still what
// the card showed at the approval: the messages, the texts and the reply are
// files the agent can write. Checked before the commit and before the push,
// so nothing the reviewer did not see is sent. When it is not, the work goes
// back to the code review, with the card as it is now.
func (d Deps) sendStill(r *Run) bool {
	if d.sendText(r, sendNames(r)) == r.SendCard {
		return true
	}
	fmt.Fprintln(d.Out, "SEND   The commit message, the pull request text or the reply changed after your approval. The code review opens again.")
	for _, st := range r.Repos() {
		st.CodeApproved, st.Ship = "", ""
	}
	r.PushApproved = ""
	return false
}

// shipAllowed is what the code review's approval allows for the repositories
// in names: ShipPush when it showed the To be committed and pushed card and
// the card still says the same, else ShipCommit. It is "" when the card
// changed during the review, which then opens again.
func (d Deps) shipAllowed(r *Run, names []string) (string, error) {
	if r.SendCard == "" {
		return ShipCommit, nil
	}
	if now := d.sendText(r, names); now != r.SendCard {
		fmt.Fprintln(d.Out, "SEND   The commit message, the pull request text or the reply changed during the review. It opens again.")
		return "", nil
	}
	return ShipPush, nil
}

// commitMsgs is where the round's commit messages are, for the code review's
// agent, or "" when the review has no To be committed and pushed card.
func (d Deps) commitMsgs(r *Run) string {
	if r.SendCard == "" {
		return ""
	}
	if !r.multi() {
		return d.path(r, commitMsgName(r))
	}
	return d.path(r, "commit-<repository>.txt")
}
