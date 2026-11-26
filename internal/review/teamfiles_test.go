package review

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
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
	for name, body := range team {
		writeAt(t, up, TeamDir+"/"+name, body)
	}
	gitIn(t, up, "add", "-A")
	gitIn(t, up, "-c", "user.name=t", "-c", "user.email=t@t", "commit", "-qm", "seed")
	clone := filepath.Join(root, "clone")
	gitIn(t, root, "clone", "-q", up, clone)
	return clone
}

// onBranch commits files to a new branch of clone and checks it out, so the
// working tree differs from the default branch.
func onBranch(t *testing.T, clone string, team map[string]string) {
	t.Helper()
	gitIn(t, clone, "checkout", "-q", "-b", "edit")
	for name, body := range team {
		writeAt(t, clone, TeamDir+"/"+name, body)
	}
	gitIn(t, clone, "add", "-A")
	gitIn(t, clone, "-c", "user.name=t", "-c", "user.email=t@t", "commit", "-qm", "branch edit")
}

func TestTeamSettings_DefaultBranchOnly(t *testing.T) {
	clone := teamClone(t, map[string]string{"settings.yml": "identity_header: Tailscale-User-Login\nmin_people: 3\n"})
	onBranch(t, clone, map[string]string{"settings.yml": "identity_header: X-Forged\n"})

	s, ok, err := OpenTeam(clone).Settings()
	if err != nil || !ok {
		t.Fatalf("Settings: ok=%v err=%v", ok, err)
	}
	if s.IdentityHeader != "Tailscale-User-Login" {
		t.Fatalf("header = %q, want the default branch's, not the branch edit", s.IdentityHeader)
	}
}

func TestTeamSettings_NoneAndMalformed(t *testing.T) {
	// No remote at all: no team settings, and no error.
	lone := t.TempDir()
	gitIn(t, lone, "init", "-q")
	if _, ok, err := OpenTeam(lone).Settings(); ok || err != nil {
		t.Fatalf("no remote: ok=%v err=%v, want none", ok, err)
	}
	// A remote without the file: none.
	if _, ok, err := OpenTeam(teamClone(t, nil)).Settings(); ok || err != nil {
		t.Fatalf("no file: ok=%v err=%v, want none", ok, err)
	}
	// A malformed file is an error that names the file and the line.
	bad := teamClone(t, map[string]string{"settings.yml": "auto_propose: true\nidentity_header: [a, b]\n"})
	_, _, err := OpenTeam(bad).Settings()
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
	p := NewPeople("Tailscale-User-Login", "test", "owner", logins)
	for raw, want := range map[string]string{
		"sara@acme.dev":   "sara",            // mapped, whatever the case
		"RAVI@ACME.DEV":   "ravi",            // case again
		"ravi@gmail.com":  "ravi",            // a second identity, same login
		"kim@acme.dev":    "kim@acme.dev",    // unmapped: kept as it is
		"sneaky@acme.dev": "sneaky@acme.dev", // only on a branch: ignored
		"=?utf-8?q?j=C3=B6rg@acme.dev?=": "jörg@acme.dev", // Tailscale's RFC 2047 encoding
		"  ": "",
		"sara":  "", // unmapped, but equal to a mapped login: would pass as sara
		"SARA":  "", // whatever the case
		"owner": "", // unmapped, but equal to the host's login
	} {
		if got := p.Login(raw); got != want {
			t.Errorf("Login(%q) = %q, want %q", raw, got, want)
		}
	}
}

func TestPeople_RequireAndIdentify(t *testing.T) {
	p := NewPeople("Tailscale-User-Login", "test", "ravi", nil)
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
