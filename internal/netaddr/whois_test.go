package netaddr

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// stubCLI points Whois at a shell script with body, for the test's lifetime.
func stubCLI(t *testing.T, body string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "tailscale")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	old := tailscaleCLI
	tailscaleCLI = path
	t.Cleanup(func() { tailscaleCLI = old })
}

// Whois names a user's device, and treats every other answer as no person,
// whatever the exit code.
func TestWhois(t *testing.T) {
	stubCLI(t, `[ "$1 $2 $3" = "whois --json 100.64.0.7" ] || exit 9
echo '{"Node":{"Name":"phone."},"UserProfile":{"LoginName":"sara@acme.dev"}}'`)
	if got, err := Whois("100.64.0.7"); err != nil || got != "sara@acme.dev" {
		t.Fatalf("a user's device: %q, %v", got, err)
	}

	for name, body := range map[string]string{
		"unknown peer, exit 0": `echo "peer not found"`,
		"non-zero exit":        `echo '{"UserProfile":{"LoginName":"sara@acme.dev"}}'; exit 1`,
		"tagged device":        `echo '{"Node":{"Tags":["tag:ci"]},"UserProfile":{"LoginName":"tagged-devices"}}'`,
		"no login":             `echo '{"Node":{},"UserProfile":{}}'`,
		"timeout":              `sleep 5`,
	} {
		t.Run(name, func(t *testing.T) {
			stubCLI(t, body)
			got, err := Whois("100.64.0.7")
			if err == nil || got != "" {
				t.Fatalf("got %q, %v; want no person and an error", got, err)
			}
			// Only an answer that names no user is ErrNoUser; a failed run isn't.
			if answered := name == "tagged device" || name == "no login"; errors.Is(err, ErrNoUser) != answered {
				t.Fatalf("%v: ErrNoUser = %v, want %v", err, errors.Is(err, ErrNoUser), answered)
			}
		})
	}
}

// TestWhois_Live names this host's own login through the real tailscaled.
func TestWhois_Live(t *testing.T) {
	ip, _ := TailscaleIPv4()
	if _, err := exec.LookPath("tailscale"); err != nil || ip == "" {
		t.Skip("no tailscale CLI or tailnet here")
	}
	got, err := Whois(ip)
	if err != nil || !strings.Contains(got, "@") {
		t.Fatalf("whois of this host (%s): %q, %v", ip, got, err)
	}
}
