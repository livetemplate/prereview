package review

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// teamClone makes an upstream repo whose default branch (main) commits team
// files, clones it, and returns the clone. Every test reads through the clone,
// as a teammate would.
func teamClone(t *testing.T, team map[string]string) string {
	t.Helper()
	root := t.TempDir()
	up := filepath.Join(root, "up")
	gitIn(t, root, "init", "-q", "-b", "main", up)
	writeAt(t, up, "README.md", "x")
	commitTeam(t, up, team, "seed")
	clone := filepath.Join(root, "clone")
	gitIn(t, root, "clone", "-q", up, clone)
	return clone
}

// onBranch commits team files to a new branch of clone and checks it out, so
// the working tree differs from the default branch.
func onBranch(t *testing.T, clone string, team map[string]string) {
	t.Helper()
	gitIn(t, clone, "checkout", "-q", "-b", "edit")
	commitTeam(t, clone, team, "branch edit")
}

// commitTeam writes team files under .prereview-team/ in dir and commits them.
func commitTeam(t *testing.T, dir string, team map[string]string, msg string) {
	t.Helper()
	for name, body := range team {
		writeAt(t, dir, teamDir+"/"+name, body)
	}
	gitIn(t, dir, "add", "-A")
	gitIn(t, dir, "-c", "user.name=t", "-c", "user.email=t@t", "commit", "-qm", msg)
}

func TestTeamSettings_DefaultBranchOnly(t *testing.T) {
	clone := teamClone(t, map[string]string{"settings.yml": "identity:\n  kind: proxy-header\n  header: Tailscale-User-Login\nmin_people: 3\n"})
	onBranch(t, clone, map[string]string{"settings.yml": "identity:\n  kind: proxy-header\n  header: X-Forged\n"})

	s, err := OpenTeam(clone).Settings()
	if err != nil {
		t.Fatal(err)
	}
	if s.Identity != (IdentitySetting{Kind: KindProxyHeader, Header: "Tailscale-User-Login"}) {
		t.Fatalf("identity = %+v, want the default branch's, not the branch edit", s.Identity)
	}
}

func TestTeamSettings_NoneAndMalformed(t *testing.T) {
	// No remote at all: no team settings, and no error.
	lone := t.TempDir()
	gitIn(t, lone, "init", "-q")
	if s, err := OpenTeam(lone).Settings(); s != (TeamSettings{}) || err != nil {
		t.Fatalf("no remote: %+v, %v; want none", s, err)
	}
	// A remote without the file: none.
	if s, err := OpenTeam(teamClone(t, nil)).Settings(); s != (TeamSettings{}) || err != nil {
		t.Fatalf("no file: %+v, %v; want none", s, err)
	}
	// A malformed file is an error that names the file and the line.
	bad := teamClone(t, map[string]string{"settings.yml": "auto_propose: true\nidentity: [a, b]\n"})
	_, err := OpenTeam(bad).Settings()
	if err == nil || !strings.Contains(err.Error(), "settings.yml") || !strings.Contains(err.Error(), "line 2") {
		t.Fatalf("malformed: err = %v, want one naming settings.yml and line 2", err)
	}
}

func TestPeopleMap_ProxyToLogin(t *testing.T) {
	clone := teamClone(t, map[string]string{"people.yml": "people:\n  Sara@Acme.dev: sara\n  ravi@acme.dev: ravi\n  ravi@gmail.com: ravi\n"})
	onBranch(t, clone, map[string]string{"people.yml": "people:\n  sneaky@acme.dev: sara\n"})

	logins, err := OpenTeam(clone).People()
	if err != nil {
		t.Fatal(err)
	}
	p := NewPeople(ProxyHeader{Header: "Tailscale-User-Login"}, "owner", logins, nil)
	if !p.MembersOnly() {
		t.Fatal("people.yml lists members, so only they may join")
	}
	for raw, want := range map[string]string{
		"sara@acme.dev":   "sara", // mapped, whatever the case
		"RAVI@ACME.DEV":   "ravi", // case again
		"ravi@gmail.com":  "ravi", // a second identity, same login
		"kim@acme.dev":    "",     // not a member
		"sneaky@acme.dev": "",     // a member only on a branch: ignored
		"  ":              "",
		"sara":            "", // equal to a member's login, but not a listed identity
	} {
		if got := p.Login(raw); got != want {
			t.Errorf("Login(%q) = %q, want %q", raw, got, want)
		}
	}
}

// With no member list (a team from --identity), anyone the kind names gets in
// under their raw identity, except one equal to the host's login: the kind's
// names and the platform's logins are different namespaces.
func TestPeople_NoMemberList(t *testing.T) {
	p := NewPeople(ProxyHeader{Header: "Tailscale-User-Login"}, "ravi", nil, nil)
	for raw, want := range map[string]string{
		"kim@acme.dev":                   "kim@acme.dev",
		"=?utf-8?q?j=C3=B6rg@acme.dev?=": "jörg@acme.dev", // Tailscale Serve's RFC 2047 encoding
		"ravi":                           "",              // would pass as the host
		"RAVI":                           "",
	} {
		if got := p.Login(raw); got != want {
			t.Errorf("Login(%q) = %q, want %q", raw, got, want)
		}
	}
}

func TestPeople_RequireAndIdentify(t *testing.T) {
	p := NewPeople(ProxyHeader{Header: "Tailscale-User-Login"}, "ravi", nil, nil)
	reached := ""
	h := p.Require(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reached, _ = p.Identify(r)
	}))

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
	if rec.Code != http.StatusForbidden || reached != "" {
		t.Fatalf("no header: code %d, reached %q; want 403 before the handler", rec.Code, reached)
	}

	req := httptest.NewRequest("GET", "/", nil)
	req.Header.Set("Tailscale-User-Login", "sara@acme.dev")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || reached != "sara@acme.dev" {
		t.Fatalf("with header: code %d, person %q", rec.Code, reached)
	}
	if _, err := p.Identify(httptest.NewRequest("GET", "/", nil)); err == nil {
		t.Fatal("Identify without the header must fail")
	}
}

// A repo with a remote but no origin/HEAD (one pushed from the host's own
// machine) and no .prereview-team/ in its checkout has no team, found without
// asking the network: every launch reads the team files.
func TestDefaultBranch_NoTeamNoNetwork(t *testing.T) {
	repo := t.TempDir()
	gitIn(t, repo, "init", "-q")
	// A black-holed address: ls-remote would wait out its timeout.
	gitIn(t, repo, "remote", "add", "origin", "http://10.255.255.1/team.git")
	start := time.Now()
	if ref := defaultBranchRef(repo); ref != "" {
		t.Fatalf("ref = %q, want none", ref)
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("took %v: the lookup asked the network", d)
	}
}
