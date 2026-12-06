package execrun

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"strings"
)

// Forge is the code host a run reads its task from and, later, opens its pull
// request on. GitHub through the gh CLI is the first; a team on another host
// writes one of these.
type Forge interface {
	// Issue returns the title and text of the issue or pull request at url.
	Issue(ctx context.Context, url string) (title, body string, err error)
	// OpenPR opens a pull request for branch, which is pushed, from the
	// checkout in dir, and returns its address. Called again for a branch that
	// already has one, it returns that one.
	OpenPR(ctx context.Context, dir, branch, title, body string) (url string, err error)
}

// IsURL reports whether a run's input is a link, not a prompt.
func IsURL(input string) bool {
	return !strings.ContainsAny(input, " \t\n") &&
		(strings.HasPrefix(input, "https://") || strings.HasPrefix(input, "http://"))
}

// GH is GitHub through the gh CLI, which holds the user's own sign-in.
type GH struct{}

var ghIssueRE = regexp.MustCompile(`^https://github\.com/[^/]+/[^/]+/(issues|pull)/\d+`)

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

func (GH) OpenPR(ctx context.Context, dir, branch, title, body string) (string, error) {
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
