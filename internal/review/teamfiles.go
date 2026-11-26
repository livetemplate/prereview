package review

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// TeamDir is the repo directory that holds the team's settings and taste
// profile. prereview reads it from the default branch only, so a branch that
// edits it changes nothing until the edit is merged.
const TeamDir = ".prereview-team"

// TeamSettingsFile is the team settings file's display path, as the startup line
// names it.
const TeamSettingsFile = TeamDir + "/settings.yml"

// lsRemoteTimeout bounds the network fallback in defaultBranchRef.
const lsRemoteTimeout = 10 * time.Second

// TeamSettings is .prereview-team/settings.yml. Each workstream adds the keys it
// reads; unknown keys are ignored, so an older prereview reads a newer file.
type TeamSettings struct {
	// IdentityHeader is the request header the team's proxy names people with.
	IdentityHeader string `yaml:"identity_header"`
}

// ReadTeamFile returns .prereview-team/<name> as committed on the remote's
// default branch, as last fetched. ok is false when there is no remote, no
// default branch or no such file: the team has no such setting. prereview
// doesn't fetch, so a change merged since the last fetch is not seen yet.
func ReadTeamFile(repo, name string) (data []byte, ok bool) {
	ref := defaultBranchRef(repo)
	if ref == "" {
		return nil, false
	}
	out, err := exec.Command("git", "-C", repo, "show", ref+":"+TeamDir+"/"+name).Output()
	if err != nil {
		return nil, false
	}
	return out, true
}

// defaultBranchRef names the remote's default branch: origin/HEAD, which a clone
// (and a fetch on a current git) sets, else the branch `git ls-remote --symref`
// reports as the remote's HEAD. "" when there is neither.
func defaultBranchRef(repo string) string {
	if err := exec.Command("git", "-C", repo, "rev-parse", "--verify", "--quiet", "origin/HEAD").Run(); err == nil {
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
	// "ref: refs/heads/main\tHEAD"
	for _, line := range strings.Split(string(out), "\n") {
		if rest, found := strings.CutPrefix(line, "ref: refs/heads/"); found {
			if branch, _, found := strings.Cut(rest, "\t"); found {
				return "origin/" + branch
			}
		}
	}
	return ""
}

// LoadTeamSettings parses the team settings file. ok is false when the team has
// none; a malformed file is an error naming the line at fault.
func LoadTeamSettings(repo string) (s TeamSettings, ok bool, err error) {
	data, ok := ReadTeamFile(repo, "settings.yml")
	if !ok {
		return s, false, nil
	}
	if err := decodeTeamYAML(data, &s); err != nil {
		return s, true, fmt.Errorf("%s: %w", TeamSettingsFile, err)
	}
	return s, true, nil
}

// LoadPeopleMap parses .prereview-team/people.yml: header values mapped to
// platform logins. A team without the file maps nobody.
func LoadPeopleMap(repo string) (map[string]string, error) {
	data, ok := ReadTeamFile(repo, "people.yml")
	if !ok {
		return nil, nil
	}
	var f struct {
		People map[string]string `yaml:"people"`
	}
	if err := decodeTeamYAML(data, &f); err != nil {
		return nil, fmt.Errorf("%s/people.yml: %w", TeamDir, err)
	}
	return f.People, nil
}

// decodeTeamYAML decodes one team file, tolerating unknown keys and an empty
// file. yaml.v3's errors already name the line.
func decodeTeamYAML(data []byte, v any) error {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil
	}
	return yaml.Unmarshal(data, v)
}
