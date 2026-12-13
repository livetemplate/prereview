package execrun

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"sync"
)

// Forge is the code host a run reads its task from and, later, opens its pull
// request on. GitHub through the gh CLI is the first; a team on another host
// writes one of these.
type Forge interface {
	// Hosts reports whether the remote at address remote is on this host, so
	// a change there can be sent as a pull request. A run sends to a remote
	// no host serves by pushing its branch.
	Hosts(remote string) bool
	// Issue returns the title and text of the issue or pull request at url.
	Issue(ctx context.Context, url string) (title, body string, err error)
	// OpenPR opens a pull request for branch, which is pushed to remote, from
	// the checkout in dir, and returns its address. Called again for a branch
	// that already has one, it returns that one.
	OpenPR(ctx context.Context, dir, remote, branch, title, body string) (url string, err error)
	// PR reads how the pull request at url stands: its state, the commit it
	// holds, every comment and review on it, and its check runs.
	PR(ctx context.Context, dir, url string) (PRInfo, error)
	// Comment posts body on the pull request and returns the new comment's key,
	// as PR reports it.
	Comment(ctx context.Context, dir, url, body string) (key string, err error)
	// EditPR replaces the pull request's title and description.
	EditPR(ctx context.Context, dir, url, title, body string) error
	// Merge squashes the pull request into its base, only if it still holds
	// head. It overrides no protection of the repository.
	Merge(ctx context.Context, dir, url, head, subject string) error
	// RerunFailed reruns every failed run of checks on the commit head.
	RerunFailed(ctx context.Context, dir, head string) error
}

// PRInfo is a pull request as it stands.
type PRInfo struct {
	State   string // OPEN, MERGED or CLOSED
	Head    string // the commit it holds
	Items   []PRItem
	Failing []string // check runs that failed on Head
	Pending bool     // a check run has not finished
	// ByModel is set when a model read it, not the host's own adapter: its
	// failed checks are then not a bot's word either.
	ByModel bool
}

// PRItem is one thing said on a pull request. Key names this version of it: a
// comment edited in place gets a new one.
type PRItem struct {
	Key    string
	Author string
	// Bot is the host's own mark on the account. A login says nothing: a
	// person can be called anything.
	Bot  bool
	Body string
	Path string // set for a comment on a line
	Line int
}

// IsURL reports whether a run's input is a link, not a prompt.
func IsURL(input string) bool {
	return !strings.ContainsAny(input, " \t\n") &&
		(strings.HasPrefix(input, "https://") || strings.HasPrefix(input, "http://"))
}

// GH is GitHub through the gh CLI, which holds the user's own sign-in.
type GH struct{}

var ghIssueRE = regexp.MustCompile(`^https://github\.com/[^/]+/[^/]+/(issues|pull)/\d+`)

// Hosts is true for a remote on github.com, or on any other host gh is
// logged in to, such as a GitHub Enterprise server.
func (GH) Hosts(remote string) bool {
	return onGitHub(remote) || ghHosts()[strings.ToLower(remoteHost(remote))]
}

// ghHosts is the hosts gh is logged in to, read once. gh prints them as JSON
// with no token, and with --json it exits 0 whatever the state of a login.
var ghHosts = sync.OnceValue(func() map[string]bool {
	hosts := map[string]bool{}
	out, err := exec.Command("gh", "auth", "status", "--json", "hosts").Output()
	if err != nil {
		return hosts
	}
	var v struct {
		Hosts map[string]json.RawMessage `json:"hosts"`
	}
	if json.Unmarshal(out, &v) == nil {
		for h := range v.Hosts {
			hosts[strings.ToLower(h)] = true
		}
	}
	return hosts
})

// The kept host of a repository (RepoSettings.Host).
const (
	hostGH   = "gh"   // the built-in adapter
	hostNone = "none" // no host: git only
)

// hostNamed is the adapter a kept host names: "gh", or "program:<hash>";
// nil for "none" or a name it does not know.
func (d Deps) hostNamed(name string) Forge {
	switch {
	case name == hostGH:
		return d.Forge
	case strings.HasPrefix(name, hostProgramPrefix) && d.Library != "":
		return hostContract{call: d.program(strings.TrimPrefix(name, hostProgramPrefix)).call}
	case strings.HasPrefix(name, hostAgentPrefix):
		if server, tools, ok := parseAgentHost(name); ok {
			return hostContract{call: hostAgent{server: server, readTools: tools, timeout: hostTimeout}.call, model: true}
		}
	}
	return nil
}

// hostFor is the adapter that serves the repository at repo, and its name,
// or nil when none does: the one the reviewer kept for it, or else the
// built-in adapter when it serves the push remote.
func (d Deps) hostFor(ctx context.Context, repo string) (Forge, string) {
	key := repoKey(ctx, repo)
	if d.Library != "" {
		if kept := loadRepoSettings(d.Library)[key].Host; kept != "" {
			return d.hostNamed(kept), kept
		}
	}
	if d.Forge != nil && d.Forge.Hosts(key) {
		return d.Forge, hostGH
	}
	return nil, ""
}

// prHost is the adapter for the repository st's pull request: the one that
// opened it, so a setting changed since sends nothing elsewhere. A run from
// before that was kept has the built-in adapter, as it always did.
func (d Deps) prHost(ctx context.Context, st *RepoState) Forge {
	if f := d.hostNamed(st.PRHost); f != nil {
		return f
	}
	if f, _ := d.hostFor(ctx, st.Repo); f != nil {
		return f
	}
	return d.Forge
}

// openWithHost opens the pull request for the repository r is on, with the
// adapter that serves it, and keeps which one that was.
// remote is the address the branch was pushed to, as the reviewer approved
// it.
func (d Deps) openWithHost(ctx context.Context, r *Run, remote, title, body string) (string, error) {
	f, name := d.hostFor(ctx, r.Repo)
	if f == nil {
		f, name = d.Forge, hostGH
	}
	url, err := f.OpenPR(ctx, r.Worktree, remote, r.Branch, title, body)
	if err == nil {
		r.PRHost = name
	}
	return url, err
}

func (GH) Issue(ctx context.Context, url string) (string, string, error) {
	m := ghIssueRE.FindStringSubmatch(url)
	if m == nil {
		return "", "", fmt.Errorf("%s is not a GitHub issue or pull request link; for anything else, paste the text as the prompt", url)
	}
	kind := "issue"
	if m[1] == "pull" {
		kind = "pr"
	}
	out, err := exec.CommandContext(ctx, "gh", kind, "view", url, "--json", "title,body").Output()
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok && len(ee.Stderr) > 0 {
			return "", "", fmt.Errorf("gh %s view: %s", kind, strings.TrimSpace(string(ee.Stderr)))
		}
		return "", "", fmt.Errorf("gh %s view: %w (is the gh CLI installed and signed in?)", kind, err)
	}
	var v struct{ Title, Body string }
	if err := json.Unmarshal(out, &v); err != nil {
		return "", "", fmt.Errorf("gh %s view: %w", kind, err)
	}
	return v.Title, v.Body, nil
}

func (GH) OpenPR(ctx context.Context, dir, _, branch, title, body string) (string, error) {
	create := exec.CommandContext(ctx, "gh", "pr", "create", "--head", branch, "--title", title, "--body-file", "-")
	create.Dir = dir
	create.Stdin = strings.NewReader(body)
	out, err := create.Output()
	if err == nil {
		// gh prints the new pull request's address as its last line.
		lines := strings.Fields(strings.TrimSpace(string(out)))
		if len(lines) > 0 {
			return lines[len(lines)-1], nil
		}
		return "", errors.New("gh pr create printed no address")
	}
	// A run that stopped between opening the pull request and recording it
	// comes back here: the branch already has one.
	view := exec.CommandContext(ctx, "gh", "pr", "view", branch, "--json", "url", "-q", ".url")
	view.Dir = dir
	if existing, verr := view.Output(); verr == nil && strings.TrimSpace(string(existing)) != "" {
		return strings.TrimSpace(string(existing)), nil
	}
	if ee, ok := err.(*exec.ExitError); ok && len(ee.Stderr) > 0 {
		return "", fmt.Errorf("gh pr create: %s", strings.TrimSpace(string(ee.Stderr)))
	}
	return "", fmt.Errorf("gh pr create: %w", err)
}

var ghPRRE = regexp.MustCompile(`^https://github\.com/([^/]+/[^/]+)/pull/(\d+)`)

func ghRun(ctx context.Context, dir string, stdin string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "gh", args...)
	cmd.Dir = dir
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	out, err := cmd.Output()
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok && len(ee.Stderr) > 0 {
			return nil, fmt.Errorf("gh %s: %s", args[0], strings.TrimSpace(string(ee.Stderr)))
		}
		return nil, fmt.Errorf("gh %s: %w", args[0], err)
	}
	return out, nil
}

func (GH) PR(ctx context.Context, dir, url string) (PRInfo, error) {
	m := ghPRRE.FindStringSubmatch(url)
	if m == nil {
		return PRInfo{}, fmt.Errorf("%s is not a GitHub pull request link", url)
	}
	out, err := ghRun(ctx, dir, "", "pr", "view", url, "--json", "state,headRefOid,statusCheckRollup")
	if err != nil {
		return PRInfo{}, err
	}
	var view struct {
		State             string
		HeadRefOid        string
		StatusCheckRollup []struct{ Name, Context, Status, Conclusion, State string }
	}
	if err := json.Unmarshal(out, &view); err != nil {
		return PRInfo{}, fmt.Errorf("gh pr view: %w", err)
	}
	info := PRInfo{State: view.State, Head: view.HeadRefOid}
	for _, c := range view.StatusCheckRollup {
		name := c.Name + c.Context
		switch {
		case c.Status != "" && c.Status != "COMPLETED", c.State == "PENDING", c.State == "EXPECTED":
			info.Pending = true
		case c.Conclusion == "SUCCESS", c.Conclusion == "NEUTRAL", c.Conclusion == "SKIPPED", c.State == "SUCCESS":
		default:
			// Anything else that finished did not pass: cancelled, timed out,
			// waiting for an action, or failed to start.
			info.Failing = append(info.Failing, name)
		}
	}
	// The REST answers, which carry the account's type.
	repo, n := m[1], m[2]
	for _, src := range []struct{ prefix, path string }{
		{"c", "repos/" + repo + "/issues/" + n + "/comments"},
		{"v", "repos/" + repo + "/pulls/" + n + "/reviews"},
		{"l", "repos/" + repo + "/pulls/" + n + "/comments"},
	} {
		out, err := ghRun(ctx, dir, "", "api", "--paginate", "--slurp", src.path)
		if err != nil {
			return PRInfo{}, err
		}
		items, err := parseItems(src.prefix, out)
		if err != nil {
			return PRInfo{}, fmt.Errorf("gh api %s: %w", src.path, err)
		}
		info.Items = append(info.Items, items...)
	}
	return info, nil
}

// parseItems reads the pages of one of GitHub's comment lists.
func parseItems(prefix string, data []byte) ([]PRItem, error) {
	var pages [][]struct {
		ID        int64
		Body      string
		Path      string
		Line      int
		UpdatedAt string `json:"updated_at"`
		Submitted string `json:"submitted_at"`
		User      struct{ Login, Type string }
	}
	if err := json.Unmarshal(data, &pages); err != nil {
		return nil, err
	}
	var out []PRItem
	for _, page := range pages {
		for _, c := range page {
			if strings.TrimSpace(c.Body) == "" {
				continue // a review with no text says nothing to act on
			}
			stamp := c.UpdatedAt
			if stamp == "" {
				// A review carries no edit time, so its words name its version.
				stamp = c.Submitted + "#" + hashBytes([]byte(c.Body))[:12]
			}
			out = append(out, PRItem{Key: prefix + strconv.FormatInt(c.ID, 10) + "@" + stamp,
				Author: c.User.Login, Bot: c.User.Type == "Bot", Body: c.Body, Path: c.Path, Line: c.Line})
		}
	}
	return out, nil
}

func (GH) Comment(ctx context.Context, dir, url, body string) (string, error) {
	m := ghPRRE.FindStringSubmatch(url)
	if m == nil {
		return "", fmt.Errorf("%s is not a GitHub pull request link", url)
	}
	in, err := json.Marshal(map[string]string{"body": body})
	if err != nil {
		return "", err
	}
	out, err := ghRun(ctx, dir, string(in), "api", "--method", "POST", "repos/"+m[1]+"/issues/"+m[2]+"/comments", "--input", "-")
	if err != nil {
		return "", err
	}
	var c struct {
		ID        int64
		UpdatedAt string `json:"updated_at"`
	}
	if err := json.Unmarshal(out, &c); err != nil {
		return "", err
	}
	return "c" + strconv.FormatInt(c.ID, 10) + "@" + c.UpdatedAt, nil
}

func (GH) EditPR(ctx context.Context, dir, url, title, body string) error {
	_, err := ghRun(ctx, dir, body, "pr", "edit", url, "--title", title, "--body-file", "-")
	return err
}

func (GH) Merge(ctx context.Context, dir, url, head, subject string) error {
	_, err := ghRun(ctx, dir, "", "pr", "merge", url, "--squash", "--match-head-commit", head, "--subject", subject)
	return err
}

func (GH) RerunFailed(ctx context.Context, dir, head string) error {
	ids, err := ghRun(ctx, dir, "", "run", "list", "--commit", head, "--status", "failure", "--json", "databaseId", "--jq", ".[].databaseId")
	if err != nil {
		return err
	}
	for _, id := range strings.Fields(string(ids)) {
		if _, err := ghRun(ctx, dir, "", "run", "rerun", id, "--failed"); err != nil {
			return err
		}
	}
	return nil
}
