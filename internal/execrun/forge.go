package execrun

import (
	"context"
	"encoding/json"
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
