package review

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/livetemplate/prereview/gitdiff"
)

// teamDir is the repo directory that holds the team's settings and taste
// profile. prereview reads it from the default branch only, so a branch that
// edits it changes nothing until the edit is merged.
const teamDir = ".prereview-team"

// TeamSettingsFile is the team settings file's path in the repo.
const TeamSettingsFile = teamDir + "/settings.yml"

// lsRemoteTimeout bounds the network fallback in defaultBranchRef.
const lsRemoteTimeout = 10 * time.Second

// KnownIdentityHeaders are headers that common identity-aware proxies set and
// overwrite: Tailscale Serve, oauth2-proxy, Cloudflare Access, and the
// Remote-User family (Authelia, Authentik, Caddy, nginx auth_request). Team
// settings may only name one of these; any other header must come from
// --user-header, so a cloned repo can't name a header a browser sets freely.
var KnownIdentityHeaders = []string{
	"Tailscale-User-Login",
	"X-Forwarded-User",
	"X-Forwarded-Email",
	"X-Auth-Request-User",
	"X-Auth-Request-Email",
	"Cf-Access-Authenticated-User-Email",
	"Remote-User",
	"X-Remote-User",
}

// TeamSettings is .prereview-team/settings.yml. Each workstream adds the keys it
// reads; unknown keys are ignored, so an older prereview reads a newer file.
type TeamSettings struct {
	// IdentityHeader is the request header the team's proxy names people with.
	IdentityHeader string `yaml:"identity_header"`
}

// Team reads the team files of one repo as committed on the remote's default
// branch, as last fetched. prereview doesn't fetch, so a change merged since
// the last fetch is not seen yet. The branch is looked up once, in OpenTeam,
// because the lookup may ask the network.
type Team struct{ repo, ref string }

// OpenTeam finds repo's default branch. A repo with no remote or no default
// branch has no team files.
func OpenTeam(repo string) Team { return Team{repo: repo, ref: defaultBranchRef(repo)} }

// load decodes .prereview-team/<name> into v. A missing file (or no default
// branch) leaves v as it is: the team has no such setting. A malformed file is
// an error naming the file and the line at fault.
func (t Team) load(name string, v any) error {
	if t.ref == "" {
		return nil
	}
	path := teamDir + "/" + name
	data, err := gitdiff.ShowFile(t.repo, t.ref, path)
	if err != nil {
		return nil
	}
	if err := yaml.Unmarshal(data, v); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	return nil
}

// Settings parses the team settings file; a team without one has zero settings.
func (t Team) Settings() (TeamSettings, error) {
	var s TeamSettings
	err := t.load("settings.yml", &s)
	return s, err
}

// People parses .prereview-team/people.yml: header values mapped to platform
// logins. A team without the file maps nobody.
func (t Team) People() (map[string]string, error) {
	var f struct {
		People map[string]string `yaml:"people"`
	}
	err := t.load("people.yml", &f)
	return f.People, err
}

// defaultBranchRef names the remote's default branch: origin/HEAD, which a clone
// (and a fetch on a current git) sets, else the branch `git ls-remote --symref`
// reports as the remote's HEAD. "" when there is neither.
func defaultBranchRef(repo string) string {
	if gitdiff.ResolveRef(repo, "origin/HEAD") != "" {
		return "origin/HEAD"
	}
	// ls-remote asks the network: never prompt for credentials, and give up
	// rather than hold the launch.
	ctx, cancel := context.WithTimeout(context.Background(), lsRemoteTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "-C", repo, "ls-remote", "--symref", "origin", "HEAD")
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	// The first line is "ref: refs/heads/main\tHEAD".
	line, _, _ := strings.Cut(string(out), "\t")
	if branch, ok := strings.CutPrefix(line, "ref: refs/heads/"); ok {
		return "origin/" + branch
	}
	return ""
}
