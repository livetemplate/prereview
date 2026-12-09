package execrun

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/livetemplate/prereview/internal/library"
	"github.com/livetemplate/prereview/internal/review"
)

// How a repository's changes are sent for review differs from team to team: a
// GitHub pull request, a pushed branch, Gerrit, a patch to a list, an internal
// tool. The first time a run uses a repository, the plan task researches how
// this team does it and proposes the commands; the goal and plan page asks;
// the answer is kept per repository, beside the pull request style. After the
// last review exec sends the change that way: only after that approval, and
// only with the commands the reviewer confirmed.

const (
	sendGitHub   = "github"
	sendPush     = "push"
	sendCommands = "commands:"
	sendSection  = "How changes are sent"
	sendQ        = besideQuestion + "send-"
	sendAsPlan   = "As the plan proposes"
	sendPR       = "A GitHub pull request"
	sendBranch   = "Push the branch only"
	sendTyped    = "I'll type the commands"
)

var shFenceRE = regexp.MustCompile("(?s)```(?:sh|bash|shell)?\\n(.*?)\\n```")

// planSendProposals is the commands the plan's "How changes are sent" part
// proposes, by repository name ("" for a run of one with no name heading).
func planSendProposals(plan string) map[string]string {
	out := map[string]string{}
	in, name := false, ""
	var block strings.Builder
	flush := func() {
		if m := shFenceRE.FindStringSubmatch(block.String()); m != nil {
			if _, done := out[name]; !done && strings.TrimSpace(m[1]) != "" {
				out[name] = strings.TrimSpace(m[1])
			}
		}
		block.Reset()
	}
	for _, line := range strings.Split(plan, "\n") {
		if m := headingRE.FindStringSubmatch(line); m != nil {
			level := len(line) - len(strings.TrimLeft(line, "#"))
			switch {
			case level == 2:
				flush()
				in, name = strings.EqualFold(strings.TrimSuffix(m[1], ":"), sendSection), ""
				continue
			case in && level >= 3:
				flush()
				name = strings.Trim(m[1], "` ")
				continue
			}
		}
		if in {
			block.WriteString(line + "\n")
		}
	}
	flush()
	return out
}

// onGitHub reports whether the checkout at dir's origin is on GitHub.
func onGitHub(ctx context.Context, dir string) bool {
	u, err := git(ctx, dir, "remote", "get-url", "origin")
	return err == nil && strings.Contains(u, "github.com")
}

// sendQuestion asks, for each repository with no way kept yet, how its changes
// are sent. keys and proposals are by step id.
func (d Deps) sendQuestion(ctx context.Context, r *Run, plan string) (*review.QuestionSet, map[string]string, map[string]string) {
	if !r.M4 || d.Library == "" {
		return nil, nil, nil
	}
	kept := loadRepoSettings(d.Library)
	proposed := planSendProposals(plan)
	keys, props := map[string]string{}, map[string]string{}
	var steps []review.QuestionStep
	var ids []string
	for _, ref := range planRepos(r, plan) {
		key := repoKey(ctx, ref.Dir)
		if kept[key].Send != "" {
			continue
		}
		step := "send-" + hashBytes([]byte(key))[:12]
		var opts []review.QuestionOption
		rec := 0
		if cmds := firstOf(proposed, ref.Name, ""); cmds != "" {
			opts = append(opts, review.QuestionOption{Label: sendAsPlan, Detail: "Runs exactly: " + strings.ReplaceAll(cmds, "\n", " ; ")})
			props[step] = cmds
		}
		if onGitHub(ctx, ref.Dir) {
			opts = append(opts, review.QuestionOption{Label: sendPR, Detail: "prereview opens it, then watches it and offers the merge."})
		}
		opts = append(opts, review.QuestionOption{Label: sendBranch, Detail: "The commits go to the run's branch; the review happens in your team's own tool."})
		if len(opts) < 2 {
			opts = append(opts, review.QuestionOption{Label: sendTyped, Detail: "Pick Something else below and type the commands that send a change here."})
		}
		keys[step] = key
		ids = append(ids, ref.Name)
		steps = append(steps, review.QuestionStep{ID: step, Header: "Send · " + ref.Name, Recommended: &rec,
			Prompt: "How are changes sent for review from " + ref.Name + "? Asked once; the answer is kept. Or type the commands under Something else.", Options: opts})
		if len(steps) == maxSendSteps {
			break
		}
	}
	if steps == nil {
		return nil, nil, nil
	}
	return &review.QuestionSet{ID: sendQ + hashBytes([]byte(strings.Join(ids, "\n")))[:8], File: approvalFile, NoWork: true, Kind: review.QuestionKindFile, Steps: steps}, keys, props
}

// maxSendSteps is a question set's most steps; a run with more repositories
// asks for the rest on its next run.
const maxSendSteps = 4

func firstOf(m map[string]string, names ...string) string {
	for _, n := range names {
		if v := m[n]; v != "" {
			return v
		}
	}
	return ""
}

// keepSend records the answers, each for the repository its step was asked
// about. An unanswered step keeps nothing.
func (d Deps) keepSend(store string, q *review.QuestionSet, keys, props map[string]string) error {
	if q == nil {
		return nil
	}
	kept := loadRepoSettings(d.Library)
	if kept == nil {
		kept = map[string]RepoSettings{}
	}
	changed := false
	for _, st := range q.Steps {
		picked, typed, err := d.Reviews.StepAnswer(store, q.ID, st.ID)
		if err != nil {
			return err
		}
		way := ""
		switch {
		case strings.TrimSpace(typed) != "":
			way = sendCommands + strings.TrimSpace(typed)
		case len(picked) == 0:
		case picked[0] == sendAsPlan:
			way = sendCommands + props[st.ID]
		case picked[0] == sendPR:
			way = sendGitHub
		case picked[0] == sendBranch:
			way = sendPush
		}
		if key := keys[st.ID]; way != "" && key != "" {
			s := kept[key]
			s.Send = way
			kept[key] = s
			changed = true
		}
	}
	if !changed {
		return nil
	}
	return saveLibJSON(d.Library, repoSettingsFile, kept)
}

// sendWay is the kept way for the repository r is on. With none kept (the
// question was not answered, or the run could not ask), a pull request, as
// runs always did.
func (d Deps) sendWay(ctx context.Context, r *Run) string {
	if r.M4 && d.Library != "" {
		if w := loadRepoSettings(d.Library)[repoKey(ctx, r.Repo)].Send; w != "" {
			return w
		}
	}
	return sendGitHub
}

// sendWords is what Approve and end does, by the way the change is sent, for
// the last review's banner. Commands are shown in full: they are what runs.
func sendWords(way string) string {
	switch {
	case way == sendPush:
		return "pushes the commits to the run's branch"
	case strings.HasPrefix(way, sendCommands):
		return "runs the commands you confirmed to send the change: " + inertSpan(strings.ReplaceAll(strings.TrimPrefix(way, sendCommands), "\n", " ; "))
	}
	return "pushes the commits and opens the pull request"
}

// sendOther sends the approved commit by a way that is not a GitHub pull
// request: the branch alone, or the confirmed commands, run from the
// worktree with the branch, title and description in the environment. It
// returns where it went and what to show.
func (d Deps) sendOther(ctx context.Context, r *Run, way, commit, title, body string) (target, shown string, err error) {
	if way == sendPush {
		target, err = d.push(ctx, r, commit)
		return target, "pushed " + r.Branch + " to " + target, err
	}
	bodyFile := d.path(r, "send-body.md")
	if err := library.WriteFileAtomic(bodyFile, []byte(body+"\n"), 0o600); err != nil {
		return "", "", err
	}
	cmd := shellCmd(ctx, r.Worktree, strings.TrimPrefix(way, sendCommands))
	cmd.Env = append(append(os.Environ(), cmd.Env...), "PREREVIEW_BRANCH="+r.Branch, "PREREVIEW_COMMIT="+commit,
		"PREREVIEW_TITLE="+title, "PREREVIEW_BODY_FILE="+bodyFile)
	out, err := cmd.CombinedOutput()
	_ = os.MkdirAll(filepath.Join(d.Store.Dir(r.ID), recordsDir), 0o700)
	_ = library.WriteFileAtomic(filepath.Join(d.Store.Dir(r.ID), recordsDir, "send-"+r.Name+".log"), out, 0o600)
	if err != nil {
		return "", "", fmt.Errorf("the commands that send the change failed (%v): %s", err, tailText(string(out), 10))
	}
	return "", "sent with the confirmed commands: " + tailText(string(out), 3), nil
}

// tailText is the last n lines of s, on one line.
func tailText(s string, n int) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, " / ")
}

// sendResearch is "yes" when the plan task must find out how changes are
// sent: a run whose repositories are not yet known, or one whose way is not
// kept. "" otherwise.
func (d Deps) sendResearch(ctx context.Context, r *Run) string {
	if !r.M4 || d.Library == "" {
		return ""
	}
	if r.Workspace != "" && r.Dir() == "" {
		return "yes"
	}
	if loadRepoSettings(d.Library)[repoKey(ctx, r.Repo)].Send != "" {
		return ""
	}
	return "yes"
}
