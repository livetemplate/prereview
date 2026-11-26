package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestShared_RefusesHost(t *testing.T) {
	on := sharedOptions{shared: true, owner: "ravi"}
	if err := on.check(true, ""); err == nil || !strings.Contains(err.Error(), "--host") {
		t.Fatalf("--shared --host: err = %v, want a refusal naming --host", err)
	}
	// --user-header alone turns people on, so it is refused the same way.
	if err := (sharedOptions{userHeader: "X-User", owner: "ravi"}).check(true, ""); err == nil {
		t.Fatal("--user-header --host must be refused")
	}
	if err := (sharedOptions{shared: true}).check(false, ""); err == nil || !strings.Contains(err.Error(), "--owner") {
		t.Fatalf("no --owner: err = %v", err)
	}
	if err := on.check(false, "http://localhost:3000"); err == nil {
		t.Fatal("--shared --external must be refused")
	}
	if err := on.check(false, ""); err != nil {
		t.Fatalf("a plain --shared --owner: %v", err)
	}
	// Without the flags nothing is checked: --host stays as it always was.
	if err := (sharedOptions{}).check(true, "http://localhost:3000"); err != nil {
		t.Fatalf("no --shared: %v", err)
	}
}

// sharedRepo clones an upstream whose default branch holds settingsYML (none
// when ""), then commits a different header on a checked-out branch.
func sharedRepo(t *testing.T, settingsYML string) string {
	t.Helper()
	root := t.TempDir()
	git := func(dir string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@t"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	write := func(path, body string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	up := filepath.Join(root, "up")
	git(root, "init", "-q", "-b", "main", up)
	write(filepath.Join(up, "README.md"), "x")
	if settingsYML != "" {
		write(filepath.Join(up, ".prereview-team", "settings.yml"), settingsYML)
	}
	git(up, "add", "-A")
	git(up, "commit", "-qm", "seed")
	clone := filepath.Join(root, "clone")
	git(root, "clone", "-q", up, clone)
	git(clone, "checkout", "-q", "-b", "edit")
	write(filepath.Join(clone, ".prereview-team", "settings.yml"), "identity_header: X-Branch-Only\n")
	git(clone, "add", "-A")
	git(clone, "commit", "-qm", "branch")
	return clone
}

func TestTeamSettings_Header(t *testing.T) {
	repo := sharedRepo(t, "identity_header: Tailscale-User-Login\nauto_propose: false\n")

	p, err := resolvePeople(repo, sharedOptions{shared: true, owner: "ravi"})
	if err != nil {
		t.Fatal(err)
	}
	if p.Header != "Tailscale-User-Login" || p.Source != ".prereview-team/settings.yml" {
		t.Fatalf("header %q from %q; want the default branch's, from the settings file", p.Header, p.Source)
	}

	p, err = resolvePeople(repo, sharedOptions{userHeader: "X-Forwarded-User", owner: "ravi"})
	if err != nil {
		t.Fatal(err)
	}
	if p.Header != "X-Forwarded-User" || p.Source != "--user-header" {
		t.Fatalf("--user-header didn't override: %q from %q", p.Header, p.Source)
	}

	_, err = resolvePeople(sharedRepo(t, ""), sharedOptions{shared: true, owner: "ravi"})
	if err == nil || !strings.Contains(err.Error(), "identity_header") {
		t.Fatalf("no header anywhere: err = %v, want one naming identity_header", err)
	}

	// A header a browser sets freely is refused from the repo; the host may
	// still name it with --user-header.
	_, err = resolvePeople(sharedRepo(t, "identity_header: User-Agent\n"), sharedOptions{shared: true, owner: "ravi"})
	if err == nil || !strings.Contains(err.Error(), "--user-header User-Agent") {
		t.Fatalf("repo names User-Agent: err = %v, want a refusal pointing at --user-header", err)
	}

	_, err = resolvePeople(sharedRepo(t, "identity_header: [a, b]\n"), sharedOptions{shared: true, owner: "ravi"})
	if err == nil || !strings.Contains(err.Error(), "line 1") {
		t.Fatalf("malformed settings: err = %v, want one naming the line", err)
	}
}

// The real server handler, wrapped as run wraps it: a request that reaches
// prereview without the proxy's header is refused before the token is checked
// or any page is served.
func TestUserHeader_MissingHeader403(t *testing.T) {
	p, err := resolvePeople(sharedRepo(t, ""), sharedOptions{userHeader: "Tailscale-User-Login", owner: "ravi"})
	if err != nil {
		t.Fatal(err)
	}
	token := newLaunchToken()
	page := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("page")) })
	h := p.Require(guardedHandler(token, page, nil))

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
