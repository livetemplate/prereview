package execrun

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/livetemplate/handcar/internal/envname"
	"github.com/livetemplate/handcar/internal/library"
	"github.com/livetemplate/handcar/internal/review"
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
	sendPR       = "A pull request"
	sendBranch   = "Push the branch only"
	sendTyped    = "I'll type the commands"
)

var shFenceRE = regexp.MustCompile("(?s)```(?:sh|bash|shell)?\\n(.*?)\\n```")

// planSendProposals is the commands the plan's "How changes are sent" part
// proposes, by repository name ("" for a run of one with no name heading):
// the first sh block under each.
func planSendProposals(plan string) map[string]string {
	out := map[string]string{}
	name := ""
	var block strings.Builder
	flush := func() {
		if m := shFenceRE.FindStringSubmatch(block.String()); m != nil && out[name] == "" && strings.TrimSpace(m[1]) != "" {
			out[name] = strings.TrimSpace(m[1])
		}
		block.Reset()
	}
	for _, line := range planSection(plan, sendSection) {
		if m := headingRE.FindStringSubmatch(line); m != nil {
			flush()
			name = strings.Trim(m[1], "` ")
			continue
		}
		block.WriteString(line + "\n")
	}
	flush()
	return out
}

// sendWayQuestion asks, for each repository with no way kept yet, how its changes
// are sent. keys and proposals are by step id.
func (d Deps) sendWayQuestion(ctx context.Context, r *Run, plan string) (*review.QuestionSet, map[string]string, map[string]string) {
	if !r.M4 || d.Library == "" {
		return nil, nil, nil
	}
	kept := loadRepoSettings(d.Library)
	proposed := planSendProposals(plan)
	hostProposals := planHostProposals(plan)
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
		cmds := proposed[ref.Name]
		if cmds == "" {
			cmds = proposed[""]
		}
		if cmds != "" {
			opts = append(opts, review.QuestionOption{Label: sendAsPlan, Detail: "Runs exactly: " + strings.ReplaceAll(cmds, "\n", " ; ")})
			props[step] = cmds
		}
		// A host that serves the remote now, or one the plan proposes beside
		// this question.
		host, _ := d.hostFor(ctx, ref.Dir)
		if p, ok := proposalFor(hostProposals, ref.Name); host != nil || (r.M5 && ok && p.Kind != "none") {
			opts = append(opts, review.QuestionOption{Label: sendPR, Detail: "prereview opens it on the git host, then watches it and offers the merge."})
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

// keepSend records the answers, each for the repository its step was asked
// about. An unanswered step keeps nothing.
func (d Deps) keepSend(store string, q *review.QuestionSet, keys, props map[string]string) error {
	if q == nil {
		return nil
	}
	return updateRepoSettings(d.Library, func(kept map[string]RepoSettings) (changed bool, err error) {
		for _, st := range q.Steps {
			picked, typed, err := d.Reviews.StepAnswer(store, q.ID, st.ID)
			if err != nil {
				return false, err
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
		return changed, nil
	})
}

// sendWay is the kept way for the repository r is on. With none kept (the
// question was not answered, or the run could not ask), a pull request when
// the run's host serves the repository, as runs before milestone 4 always
// did, and otherwise a push of the branch: git is all a run can count on.
func (d Deps) sendWay(ctx context.Context, r *Run) string {
	if !r.M4 {
		return sendGitHub
	}
	key := repoKey(ctx, r.Repo)
	if d.Library != "" {
		if w := loadRepoSettings(d.Library)[key].Send; w != "" {
			return w
		}
	}
	if f, _ := d.hostFor(ctx, r.Repo); f != nil {
		return sendGitHub
	}
	return sendPush
}

// onGitHub reports whether the remote address addr is on github.com.
func onGitHub(addr string) bool { return strings.EqualFold(remoteHost(addr), "github.com") }

// shownAddr is a remote address fit to print: a URL's user name and
// password, which can hold a token, are left out.
func shownAddr(addr string) string {
	u, err := url.Parse(addr)
	switch {
	case err == nil && u.Scheme != "" && u.User != nil:
		u.User = nil
		return u.String()
	case err != nil && strings.Contains(addr, "://"):
		// Not a URL Go reads, but shaped like one: drop all before the last
		// "@" of its authority.
		scheme, rest, _ := strings.Cut(addr, "://")
		authority, path, _ := strings.Cut(rest, "/")
		if at := strings.LastIndex(authority, "@"); at >= 0 {
			authority = authority[at+1:]
		}
		return scheme + "://" + authority + "/" + path
	}
	return addr
}

// remoteHost is the host of a remote address, read from a URL or an
// scp-style "user@host:path", not from any part of it; "" for a path.
func remoteHost(addr string) string {
	if u, err := url.Parse(addr); err == nil && u.Scheme != "" && u.Host != "" {
		return u.Hostname()
	}
	before, _, ok := strings.Cut(addr, ":")
	if !ok || strings.Contains(before, "/") {
		return ""
	}
	if _, host, found := strings.Cut(before, "@"); found {
		return host
	}
	return before
}

// sendWords is what the last review's Push button does, by the way the change is sent, for
// the last review's banner.
func sendWords(way string) string {
	switch {
	case way == sendPush:
		return "pushes the commits to the run's branch"
	case strings.HasPrefix(way, sendCommands):
		return "runs the commands shown below, under \"How it is sent\", exactly as they are shown"
	}
	return "pushes the commits and opens the pull request"
}

// fixSend records, as the last review is built, how the repository r is on
// sends its change, and the key and origin address it was found by.
func (d Deps) fixSend(ctx context.Context, r *Run) {
	r.SendWay, r.SendKey = d.sendWay(ctx, r), repoKey(ctx, r.Repo)
	// Where a push from here goes, as the push itself would check it: no
	// helper program, no address git would rewrite. "" when it cannot be told,
	// and then commands do not run.
	_, r.SendRemote, _ = pushTarget(ctx, r)
}

// safeGit pins, over any repository or user setting, what a send must not
// run: no hook, no remote naming a program, no ssh command or fsmonitor set
// by configuration the agent can write.
var safeGit = gitConfigEnv([][2]string{
	{"core.hooksPath", "/dev/null"},
	{"protocol.ext.allow", "never"},
	{"protocol.fd.allow", "never"},
	{"core.sshCommand", "ssh"},
	{"core.fsmonitor", "false"},
	// A commit-graph or multi-pack index in a store the agent can write could
	// lie about a commit's parents.
	{"core.commitGraph", "false"},
	{"core.multiPackIndex", "false"},
}, "GIT_CONFIG_NOSYSTEM=1", "GIT_NO_REPLACE_OBJECTS=1")

// gitConfigEnv is the environment that sets each key to its value over any
// configuration, then extra.
func gitConfigEnv(pairs [][2]string, extra ...string) []string {
	env := []string{fmt.Sprintf("GIT_CONFIG_COUNT=%d", len(pairs))}
	for i, p := range pairs {
		env = append(env, fmt.Sprintf("GIT_CONFIG_KEY_%d=%s", i, p[0]), fmt.Sprintf("GIT_CONFIG_VALUE_%d=%s", i, p[1]))
	}
	return append(env, extra...)
}

// writeRecord keeps data as the run's record named name.
func (d Deps) writeRecord(r *Run, name string, data []byte) {
	dir := filepath.Join(d.Store.Dir(r.ID), recordsDir)
	_ = os.MkdirAll(dir, 0o700)
	_ = library.WriteFileAtomic(filepath.Join(dir, name), data, 0o600)
}

// sendShown is the commands that will send the change, byte for byte, for the
// part of the last review the approval is checked against; "" for another way.
func sendShown(r *Run) string {
	cmds, ok := strings.CutPrefix(r.SendWay, sendCommands)
	if !ok {
		return ""
	}
	return "## How it is sent\n\nFrom a clean checkout of the commit. A push from it goes to:\n\n" + fenced("", r.SendRemote) + "\nThe commands:\n\n" + fenced("sh", cmds) + "\n"
}

// unsafeCommands is why commands cannot be shown as they are on a page whose
// parts are found by marker lines, or "".
func unsafeCommands(cmds string) string {
	for _, m := range []string{bannerEnd, pushMarker, "# Repository: "} {
		if strings.Contains(cmds, m) {
			return "the commands hold a line the last review uses to find its parts"
		}
	}
	return ""
}

// sendOther sends the approved commit by the way fixed at the last review,
// when it is not a GitHub pull request: the branch alone, or the confirmed
// commands. The commands run in a fresh clone of the commit, made for them and
// removed after, whose only setting is origin: never in the agent's worktree,
// and never under the repository's settings. The user's own git settings
// (identity, credentials) still apply. Either refuses if the repository or its origin moved
// since the review was built.
func (d Deps) sendOther(ctx context.Context, r *Run, commit, title, body string) (target, shown string, err error) {
	if repoKey(ctx, r.Repo) != r.SendKey {
		return "", "", fmt.Errorf("the repository is not the one the last review was built for")
	}
	if r.SendWay == sendPush {
		target, err = d.push(ctx, r, commit)
		return target, "pushed " + r.Branch + " to " + target, err
	}
	if _, now, err := pushTarget(ctx, r); err != nil || r.SendRemote == "" || now != r.SendRemote {
		return "", "", fmt.Errorf("origin is now %q, not %q as the last review showed (%v)", now, r.SendRemote, err)
	}
	cmds := strings.TrimPrefix(r.SendWay, sendCommands)
	if why := unsafeCommands(cmds); why != "" {
		return "", "", fmt.Errorf("%s", why)
	}
	// A fresh clone, not a worktree: a worktree shares the repository's
	// configuration, which the agent can write, and a setting there (a filter,
	// a helper) runs programs. The clone's only setting is origin, the push
	// address the last review showed.
	clean := d.path(r, "send-"+r.Name+"-clone")
	_ = os.RemoveAll(clean)
	defer os.RemoveAll(clean)
	for _, step := range [][]string{
		{"clone", "--quiet", "--no-local", "--no-checkout", "--", r.Repo, clean},
		{"-C", clean, "remote", "set-url", "origin", r.SendRemote},
		{"-C", clean, "checkout", "--quiet", "--detach", commit},
	} {
		if _, err := gitEnv(ctx, filepath.Dir(clean), safeGit, step...); err != nil {
			return "", "", err
		}
	}
	bodyFile := d.path(r, "send-body.md")
	if err := library.WriteFileAtomic(bodyFile, []byte(body+"\n"), 0o600); err != nil {
		return "", "", err
	}
	cmd := shellCmd(ctx, clean, cmds)
	cmd.Env = append(os.Environ(), cmd.Env...)
	for _, kv := range [][2]string{{"BRANCH", r.Branch}, {"COMMIT", commit}, {"TITLE", title}, {"BODY_FILE", bodyFile}} {
		cmd.Env = append(cmd.Env, envname.Pairs(kv[0], kv[1])...)
	}
	cmd.Env = append(cmd.Env, safeGit...)
	out, err := cmd.CombinedOutput()
	d.writeRecord(r, "send-"+r.Name+".log", out)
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
