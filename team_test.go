package main

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/livetemplate/prereview/internal/netaddr"
	"github.com/livetemplate/prereview/internal/review"
)

// teamRepo clones an upstream whose default branch holds the given
// .prereview-team/ files, as a teammate's checkout would.
func teamRepo(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	git := func(dir string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@t"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	up := filepath.Join(root, "up")
	git(root, "init", "-q", "-b", "main", up)
	mustWriteFile(t, filepath.Join(up, "README.md"), []byte("x"))
	for name, body := range files {
		mustWriteFile(t, filepath.Join(up, ".prereview-team", name), []byte(body))
	}
	git(up, "add", "-A")
	git(up, "commit", "-qm", "seed")
	clone := filepath.Join(root, "clone")
	git(root, "clone", "-q", up, clone)
	return clone
}

const (
	members      = "people:\n  ravi@acme.dev: ravi\n  sara@acme.dev: sara\n"
	proxySetting = "identity:\n  kind: proxy-header\n  header: X-Forwarded-User\n"
	tailnetIP    = "100.64.0.1"
)

// fullTeam is a team with members and a proxy-header kind.
var fullTeam = map[string]string{"settings.yml": proxySetting, "people.yml": members}

// stubWhois answers every whois with login, or err.
func stubWhois(login string, err error) func(string) (string, error) {
	return func(string) (string, error) { return login, err }
}

// --identity conflicts are refused before anything starts.
func TestTeam_RefusesFlags(t *testing.T) {
	for _, tc := range []struct {
		name     string
		o        teamOptions
		external string
		want     string
	}{
		{"--external", teamOptions{identity: "network"}, "http://localhost:3000", "--external"},
		{"--solo", teamOptions{identity: "network", solo: true}, "", "--solo"},
		{"an unknown kind", teamOptions{identity: "tailscale"}, "", "network, proxy-header"},
	} {
		if err := tc.o.check(tc.external); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want one naming %s", tc.name, err, tc.want)
		}
	}
	// Without --identity, the flags are the host's own business.
	if err := (teamOptions{solo: true}).check("http://localhost:3000"); err != nil {
		t.Fatalf("--solo --external: %v", err)
	}
	if err := (teamOptions{identity: "proxy-header:X-Custom"}).check(""); err != nil {
		t.Fatalf("a custom header from the flag: %v", err)
	}
	// --host is refused for both kinds.
	for _, id := range []string{"network", "proxy-header:X-Forwarded-User"} {
		if _, err := resolveTeam(stubWhois("ravi@acme.dev", nil), t.TempDir(), true, teamOptions{identity: id}, true, "", "", tailnetIP); err == nil || !strings.Contains(err.Error(), "--host") {
			t.Errorf("--identity %s --host: err = %v, want a refusal", id, err)
		}
	}
}

// The identity kind comes from the default branch's settings; --identity
// overrides it; a repo naming a header outside the known list gets a team of 1.
func TestTeamSettings_Identity(t *testing.T) {
	repo := teamRepo(t, map[string]string{"settings.yml": proxySetting + "auto_propose: false\n", "people.yml": members})
	tm, err := resolveTeam(stubWhois("", nil), repo, false, teamOptions{}, false, "", "", "")
	if err != nil || tm.people == nil {
		t.Fatalf("from the repo: %+v, %v", tm, err)
	}
	if k, ok := tm.people.Kind.(review.ProxyHeader); !ok || k.Header != "X-Forwarded-User" || tm.bind != "127.0.0.1" {
		t.Fatalf("from the repo: kind %+v, bind %s", tm.people.Kind, tm.bind)
	}
	if !strings.Contains(tm.note, review.TeamSettingsFile) || !strings.Contains(tm.note, "2 members") {
		t.Fatalf("startup note %q, want the source and the member count", tm.note)
	}

	tm, err = resolveTeam(stubWhois("ravi@acme.dev", nil), repo, false, teamOptions{identity: "network"}, false, "", "", tailnetIP)
	if err != nil || tm.people == nil || tm.people.Kind.Name() != review.KindNetwork || !strings.Contains(tm.note, "--identity") {
		t.Fatalf("--identity overrides: %+v, %v", tm, err)
	}

	bad := teamRepo(t, map[string]string{"settings.yml": "identity:\n  kind: proxy-header\n  header: User-Agent\n", "people.yml": members})
	tm, err = resolveTeam(stubWhois("", nil), bad, false, teamOptions{}, false, "", "", "")
	if err != nil || tm.people != nil || !strings.Contains(tm.note, "--identity proxy-header:User-Agent") {
		t.Fatalf("repo names User-Agent: %+v, %v; want a team of 1 pointing at --identity", tm, err)
	}
}

// A team of 1 is today's review: no identity check, no team bind. Some cases
// say why on stderr; a repo with no team says nothing.
func TestTeam_OfOne(t *testing.T) {
	for _, tc := range []struct {
		name            string
		files           map[string]string
		o               teamOptions
		noGit           bool
		host            bool
		external        string
		note            string // "" = no note
		publicURL, tsIP string
	}{
		{"no people.yml", map[string]string{"settings.yml": proxySetting}, teamOptions{}, false, false, "", "", "", ""},
		{"not a git repo", nil, teamOptions{}, true, false, "", "", "", ""},
		{"--solo", fullTeam, teamOptions{solo: true}, false, false, "", "", "", ""},
		{"members, no kind", map[string]string{"people.yml": members}, teamOptions{}, false, false, "", "names no identity kind", "", ""},
		{"malformed people.yml", map[string]string{"settings.yml": proxySetting, "people.yml": "people: [a, b]\n"}, teamOptions{}, false, false, "", "people.yml", "", ""},
		{"--host", fullTeam, teamOptions{}, false, true, "", "--host", "", ""},
		{"--external", fullTeam, teamOptions{}, false, false, "http://localhost:3000", "--external", "", ""},
		{"network, no tailnet", map[string]string{"settings.yml": "identity:\n  kind: network\n", "people.yml": members}, teamOptions{}, false, false, "", "no tailnet IP", "", ""},
		{"network, --public-url", map[string]string{"settings.yml": "identity:\n  kind: network\n", "people.yml": members}, teamOptions{}, false, false, "", "--public-url", "https://review.acme.dev", tailnetIP},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := t.TempDir()
			if !tc.noGit {
				repo = teamRepo(t, tc.files)
			}
			tm, err := resolveTeam(stubWhois("ravi@acme.dev", nil), repo, tc.noGit, tc.o, tc.host, tc.external, tc.publicURL, tc.tsIP)
			if err != nil || tm.people != nil {
				t.Fatalf("got %+v, %v; want a team of 1", tm, err)
			}
			if tc.note == "" && tm.note != "" || !strings.Contains(tm.note, tc.note) {
				t.Fatalf("note %q, want %q", tm.note, tc.note)
			}
		})
	}
}

// With a member list, only listed identities get in, each as its login; an
// unlisted one gets 403. --identity with no list admits anyone the kind names.
// Handlers are wrapped as run wraps them.
func TestTeam_MembersOnly(t *testing.T) {
	repo := teamRepo(t, fullTeam)
	tm, err := resolveTeam(stubWhois("", nil), repo, false, teamOptions{owner: "ravi"}, false, "", "", "")
	if err != nil || tm.people == nil {
		t.Fatalf("%+v, %v", tm, err)
	}
	serve := func(p *review.People, who string) (int, string) {
		reached := ""
		h := p.Require(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { reached, _ = p.Identify(r) }))
		req := httptest.NewRequest("GET", "/", nil)
		req.Header.Set("X-Forwarded-User", who)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code, reached
	}
	for who, want := range map[string]string{"ravi@acme.dev": "ravi", "SARA@acme.dev": "sara"} {
		if code, got := serve(tm.people, who); code != http.StatusOK || got != want {
			t.Errorf("member %s: %d as %q, want 200 as %s", who, code, got, want)
		}
	}
	if code, got := serve(tm.people, "kim@acme.dev"); code != http.StatusForbidden || got != "" {
		t.Fatalf("not a member: %d as %q, want 403", code, got)
	}

	tm, err = resolveTeam(stubWhois("", nil), t.TempDir(), true, teamOptions{identity: "proxy-header:X-Forwarded-User"}, false, "", "", "")
	if err != nil || tm.people == nil || !strings.Contains(tm.note, "anyone") {
		t.Fatalf("--identity, no list: %+v, %v", tm, err)
	}
	if code, got := serve(tm.people, "kim@acme.dev"); code != http.StatusOK || got != "kim@acme.dev" {
		t.Fatalf("--identity, no list: %d as %q, want anyone in", code, got)
	}
}

// The network kind binds this host's tailnet IP and nothing else, asks
// tailscaled once at startup, and won't start without a tailnet from the flag.
func TestNetwork_BindsTailnetOnly(t *testing.T) {
	o := teamOptions{identity: "network"}
	tm, err := resolveTeam(stubWhois("ravi@acme.dev", nil), t.TempDir(), true, o, false, "", "", tailnetIP)
	if err != nil || tm.bind != tailnetIP {
		t.Fatalf("on a tailnet: bind %q, %v; want %s", tm.bind, err, tailnetIP)
	}
	if _, err := resolveTeam(stubWhois("", nil), t.TempDir(), true, o, false, "", "", ""); err == nil || !strings.Contains(err.Error(), "tailnet") {
		t.Fatalf("no tailnet IP: err = %v, want a refusal", err)
	}
	tagged := fmt.Errorf("a tagged device: %w", netaddr.ErrNoUser)
	if tm, err := resolveTeam(stubWhois("", tagged), t.TempDir(), true, o, false, "", "", tailnetIP); err != nil || tm.bind != tailnetIP {
		t.Fatalf("a tagged host: %+v, %v; want the review to start, since tailscaled answered", tm, err)
	}
	if _, err := resolveTeam(stubWhois("ravi@acme.dev", nil), t.TempDir(), true, o, false, "", "https://review.acme.dev", tailnetIP); err == nil || !strings.Contains(err.Error(), "--public-url") {
		t.Fatalf("--public-url: err = %v, want a refusal: a proxy hides every peer's address", err)
	}
	if _, err := resolveTeam(stubWhois("", errors.New("exec: tailscale: not found")), t.TempDir(), true, o, false, "", "", tailnetIP); err == nil || !strings.Contains(err.Error(), "tailscaled") {
		t.Fatalf("whois fails at startup: err = %v, want a refusal naming tailscaled", err)
	}
}

// The real server handler, wrapped as run wraps it: a request that reaches a
// proxy-header review without the proxy's header is refused before the token
// is checked or any page is served.
func TestProxyHeader_MissingHeader403(t *testing.T) {
	tm, err := resolveTeam(stubWhois("", nil), t.TempDir(), true, teamOptions{identity: "proxy-header:Tailscale-User-Login"}, false, "", "", tailnetIP)
	if err != nil || tm.bind != "127.0.0.1" {
		t.Fatalf("bind %q, %v; want loopback", tm.bind, err)
	}
	token := newLaunchToken()
	page := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("page")) })
	h := tm.people.Require(guardedHandler(token, page, nil))

	for _, path := range []string{"/", "/?token=" + token.value, "/livetemplate-client.js"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
		if rec.Code != http.StatusForbidden {
			t.Errorf("GET %s without the header: %d, want 403", path, rec.Code)
		}
	}

	req := httptest.NewRequest("GET", "/?token="+token.value, nil)
	req.Header.Set("Tailscale-User-Login", "sara@acme.dev")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("with the header and token: %d, want the token guard's 303", rec.Code)
	}
}

// The host's own identities (settings.yml, D16) name the owner: such a request
// gets in with no people.yml entry, and beats an entry that maps it elsewhere.
// They count only when there is an owner.
func TestTeam_HostIdentities(t *testing.T) {
	logins := map[string]string{"sara@acme.dev": "sara", "ravi@work.dev": "sara"}
	p := review.NewPeople(review.ProxyHeader{Header: "X-Forwarded-User"}, "ravi", logins, []string{"ravi@work.dev", "Ravi@Gmail.com"})
	for raw, want := range map[string]string{"ravi@work.dev": "ravi", "ravi@gmail.com": "ravi", "sara@acme.dev": "sara", "eve@acme.dev": ""} {
		if got := p.Login(raw); got != want {
			t.Errorf("Login(%q) = %q, want %q", raw, got, want)
		}
	}
	if got := review.NewPeople(review.ProxyHeader{Header: "X-Forwarded-User"}, "", logins, []string{"ravi@gmail.com"}).Login("ravi@gmail.com"); got != "" {
		t.Errorf("no owner: Login = %q, want identities ignored", got)
	}
}

// Startup warns when the host won't come in as the owner, and says when no
// login is set (P4 audit).
func TestTeam_HostWarning(t *testing.T) {
	network := func(o teamOptions) string {
		t.Helper()
		o.identity, o.settingsPath = "network", "/home/ravi/.config/prereview/settings.yml"
		tm, err := resolveTeam(stubWhois("ravi@tailnet", nil), t.TempDir(), true, o, false, "", "", tailnetIP)
		if err != nil {
			t.Fatal(err)
		}
		return tm.note
	}
	if note := network(teamOptions{owner: "ravi"}); !strings.Contains(note, "this host is named ravi@tailnet, which comes in as ravi@tailnet, not as the owner ravi") {
		t.Errorf("host not mapped: %s", note)
	}
	if note := network(teamOptions{owner: "ravi", mine: []string{"ravi@tailnet"}}); strings.Contains(note, "warning") {
		t.Errorf("host is one of your identities: %s", note)
	}
	if note := network(teamOptions{}); !strings.Contains(note, "owner not set, so no comment here teaches your personal profile") || strings.Contains(note, "warning") {
		t.Errorf("no login: %s", note)
	}

	proxy := func(files map[string]string, o teamOptions) string {
		t.Helper()
		tm, err := resolveTeam(stubWhois("", nil), teamRepo(t, files), false, o, false, "", "", tailnetIP)
		if err != nil {
			t.Fatal(err)
		}
		return tm.note
	}
	strangers := map[string]string{"settings.yml": proxySetting, "people.yml": "people:\n  sara@acme.dev: sara\n"}
	if note := proxy(strangers, teamOptions{owner: "ravi"}); !strings.Contains(note, "nothing names you as the owner ravi") {
		t.Errorf("proxy, nobody maps to the owner: %s", note)
	}
	if note := proxy(fullTeam, teamOptions{owner: "ravi"}); strings.Contains(note, "warning") {
		t.Errorf("people.yml maps ravi: %s", note)
	}
}

// Your settings give the owner and identities; --owner overrides the login, and
// a file that can't be read is reported, not fatal.
func TestTeam_OwnSettings(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.yml")
	if err := os.WriteFile(path, []byte("login: ravi\nidentities: [ravi@acme.dev]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	o, warn := teamOptions{}.withOwnSettings(path)
	if o.owner != "ravi" || len(o.mine) != 1 || warn != "" {
		t.Fatalf("from settings: %+v, %q", o, warn)
	}
	if o, _ := (teamOptions{owner: "boss"}).withOwnSettings(path); o.owner != "boss" || len(o.mine) != 1 {
		t.Fatalf("--owner: %+v, want it to override the login only", o)
	}
	if err := os.WriteFile(path, []byte("login: [unclosed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if o, warn := (teamOptions{}).withOwnSettings(path); o.owner != "" || !strings.Contains(warn, "can't be read") {
		t.Fatalf("malformed: %+v, %q", o, warn)
	}
}
