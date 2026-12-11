package execrun

import (
	"context"
	"strings"
	"testing"

	"github.com/livetemplate/prereview/internal/execrun/execruntest"
)

// repoWithRemote is a repository whose origin is remote.
func repoWithRemote(t *testing.T, remote string) string {
	t.Helper()
	repo := execruntest.GitRepo(t)
	execruntest.Git(t, repo, "remote", "add", "origin", remote)
	return repo
}

// Each repository gets its own host: the one kept for it, or the built-in
// adapter when it serves the remote.
func TestHost_ChosenPerRemote(t *testing.T) {
	ctx := context.Background()
	f := &fakeForge{}
	d := Deps{Forge: f, Library: t.TempDir()}
	served := repoWithRemote(t, "git@git.example.com:acme/app.git")
	none := repoWithRemote(t, "git@git.example.com:acme/client.git")
	if err := saveLibJSON(d.Library, repoSettingsFile, map[string]RepoSettings{repoKey(ctx, none): {Host: hostNone}}); err != nil {
		t.Fatal(err)
	}
	if hostOnly(d.hostFor(ctx, served)) != f {
		t.Error("a repository with no host kept did not get the adapter that serves it")
	}
	if hostOnly(d.hostFor(ctx, none)) != nil {
		t.Error("a repository kept with no host got an adapter")
	}
	if d.prHost(ctx, &RepoState{Repo: none}) != f {
		t.Error("an open pull request lost its adapter")
	}

	f.notHost = true
	if hostOnly(d.hostFor(ctx, served)) != nil {
		t.Error("a remote no adapter serves got one")
	}
	if err := saveLibJSON(d.Library, repoSettingsFile, map[string]RepoSettings{repoKey(ctx, served): {Host: hostGH}}); err != nil {
		t.Fatal(err)
	}
	if hostOnly(d.hostFor(ctx, served)) != f {
		t.Error("the built-in adapter kept for a repository was not used")
	}
}

// A run from before milestone 5, such as one on a github.com remote with
// nothing kept, gets gh as it always did.
func TestHost_OldRunKeepsGH(t *testing.T) {
	ctx := context.Background()
	repo := repoWithRemote(t, "git@github.com:livetemplate/livetemplate.git")
	d := Deps{Forge: GH{}}
	if _, ok := hostOnly(d.hostFor(ctx, repo)).(GH); !ok {
		t.Error("a github.com remote did not get gh")
	}
	r := &Run{RepoState: RepoState{Repo: repo}, M4: true}
	if way := d.sendWay(ctx, r); way != sendGitHub {
		t.Errorf("send way %q", way)
	}
	r.PR = "https://github.com/livetemplate/livetemplate/pull/597"
	if _, ok := d.prHost(ctx, &r.RepoState).(GH); !ok || r.gitWatched(&r.RepoState) {
		t.Error("an open pull request from before milestone 5 left gh")
	}
}

// gh serves any host it is logged in to, such as a GitHub Enterprise server.
func TestGH_EnterpriseHost(t *testing.T) {
	was := ghHosts
	t.Cleanup(func() { ghHosts = was })
	ghHosts = func() map[string]bool { return map[string]bool{"github.example.com": true} }
	for remote, want := range map[string]bool{
		"git@github.com:acme/app.git":                  true,
		"git@GitHub.example.com:acme/app.git":          true,
		"https://github.example.com/acme/app.git":      true,
		"git@gitlab.com:acme/app.git":                  false,
		"https://example.com/github.example.com/a.git": false,
		"/srv/git/app.git":                             false,
	} {
		if got := (GH{}).Hosts(remote); got != want {
			t.Errorf("Hosts(%q) = %v, want %v", remote, got, want)
		}
	}
}

// A run started from a ticket's link reads it through the tracker that owns
// the link, not the host adapter.
func TestInput_LinkReadByTracker(t *testing.T) {
	tr := &fakeTracker{ticket: Ticket{Title: "Retry the login", Body: "It fails once a day.", State: "open"}}
	s := newSession(t, "https://github.com/acme/app/issues/412", Options{})
	s.lib, s.trackers = t.TempDir(), []Tracker{tr}
	s.forge.notHost = true
	s.call(false)
	if in := s.read(inputFile); !strings.Contains(in, "# Retry the login") || !strings.Contains(in, "It fails once a day.") {
		t.Errorf("the input was not read from the tracker:\n%s", in)
	}
}

// A push address printed for the reviewer or the agent carries no token.
func TestShownAddr_NoCredentials(t *testing.T) {
	for addr, want := range map[string]string{
		"https://x-access-token:ghp_secret@github.com/acme/app.git": "https://github.com/acme/app.git",
		"https://ghp_secret@git.example.com/acme/app.git":           "https://git.example.com/acme/app.git",
		"git@github.com:acme/app.git":                               "git@github.com:acme/app.git",
		"/srv/git/app.git":                                          "/srv/git/app.git",
	} {
		if got := shownAddr(addr); got != want {
			t.Errorf("shownAddr(%q) = %q, want %q", addr, got, want)
		}
	}
}

// An address Go cannot parse as a URL still loses its user name and password.
func TestShownAddr_Unparsed(t *testing.T) {
	if got := shownAddr("https://user:p%zz@git.example.com/acme/app.git"); got != "https://git.example.com/acme/app.git" {
		t.Errorf("got %q", got)
	}
}

// hostOnly is hostFor's adapter, for a test that checks it alone.
func hostOnly(f Forge, _ string) Forge { return f }

// hostFor names the adapter it returns.
func TestHost_ForNamesTheAdapter(t *testing.T) {
	ctx := context.Background()
	d := Deps{Forge: &fakeForge{}, Library: t.TempDir()}
	repo := repoWithRemote(t, "git@git.example.com:acme/app.git")
	if _, name := d.hostFor(ctx, repo); name != hostGH {
		t.Errorf("name %q", name)
	}
	if err := saveLibJSON(d.Library, repoSettingsFile, map[string]RepoSettings{repoKey(ctx, repo): {Host: hostNone}}); err != nil {
		t.Fatal(err)
	}
	if f, name := d.hostFor(ctx, repo); f != nil || name != hostNone {
		t.Errorf("none: %v %q", f, name)
	}
}
