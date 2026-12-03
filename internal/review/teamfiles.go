package review

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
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

// PeopleFile lists the team's members and maps each identity to a login.
const PeopleFile = teamDir + "/people.yml"

// lsRemoteTimeout bounds the network fallback in defaultBranchRef.
const lsRemoteTimeout = 10 * time.Second

// TeamSettings is .prereview-team/settings.yml. Each workstream adds the keys it
// reads; unknown keys are ignored, so an older prereview reads a newer file.
type TeamSettings struct {
	// Identity is how the team's people are named: a trust kind (W1 D2).
	Identity IdentitySetting `yaml:"identity"`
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

// People parses .prereview-team/people.yml: the members' raw identities mapped
// to platform logins. A team without the file lists nobody: a team of 1.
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
//
// Every launch reads the team files, and ls-remote asks the network, so it only
// runs when the checkout has a .prereview-team/ directory. A repo pushed from
// the host's own machine often has no origin/HEAD, and a launch there with no
// team must not wait on the remote.
func defaultBranchRef(repo string) string {
	if gitdiff.ResolveRef(repo, "origin/HEAD") != "" {
		return "origin/HEAD"
	}
	if !hasTeamDir(repo) {
		return ""
	}
	// ls-remote asks the network: never prompt for credentials, and give up
	// rather than hold the launch.
	ctx, cancel := context.WithTimeout(context.Background(), lsRemoteTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "-C", repo, "ls-remote", "--symref", "origin", "HEAD")
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	// The kill on timeout reaches git, not the remote helper it starts, which
	// keeps stdout open; Output would wait for it. Close the pipes soon after.
	cmd.WaitDelay = 500 * time.Millisecond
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

// hasTeamDir reports whether repo's checkout has a .prereview-team/ directory.
// repo is a git review's root, which holds .git (resolveTarget).
func hasTeamDir(repo string) bool {
	info, err := os.Stat(filepath.Join(repo, teamDir))
	return err == nil && info.IsDir()
}
