package netaddr

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

// tailscaleCLI is the tailscale binary prereview runs. Tests point it at a stub.
var tailscaleCLI = "tailscale"

// tailscaleTimeout bounds one tailscale CLI run. Runs happen at startup and on
// a page load, so a wedged tailscaled must cost an error, never a hang.
const tailscaleTimeout = 2 * time.Second

// tailscaleOutput runs the tailscale CLI with args and returns its stdout.
func tailscaleOutput(args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), tailscaleTimeout)
	defer cancel()
	// Only CommandContext kills the CLI on timeout, and the kill doesn't close
	// a pipe a child of it still holds, which Output waits for: WaitDelay
	// closes the pipes shortly after.
	cmd := exec.CommandContext(ctx, tailscaleCLI, args...)
	cmd.WaitDelay = 200 * time.Millisecond
	return cmd.Output()
}

// ErrNoUser is Whois's error when tailscaled answered but the device has no
// user: a tagged device, which belongs to the tailnet rather than a person.
var ErrNoUser = errors.New("the device has no user")

// Whois asks tailscaled who owns the tailnet peer at ip: the login of the user
// the device belongs to. tailscaled answers without root.
//
// Any answer that doesn't name a user is an error, whatever the exit code: a
// failed or timed-out run, output that isn't JSON (an unknown peer prints
// "peer not found"), an empty login, and a tagged device, which belongs to the
// tailnet rather than a person.
func Whois(ip string) (string, error) {
	out, err := tailscaleOutput("whois", "--json", ip)
	if err != nil {
		return "", fmt.Errorf("tailscale whois %s: %w", ip, err)
	}
	var who struct {
		Node struct {
			Tags []string `json:"Tags"`
		} `json:"Node"`
		UserProfile struct {
			LoginName string `json:"LoginName"`
		} `json:"UserProfile"`
	}
	if err := json.Unmarshal(out, &who); err != nil {
		return "", fmt.Errorf("tailscale whois %s: %s", ip, strings.TrimSpace(string(out)))
	}
	if len(who.Node.Tags) > 0 {
		return "", fmt.Errorf("tailscale whois %s: a tagged device (%s): %w", ip, strings.Join(who.Node.Tags, ", "), ErrNoUser)
	}
	if who.UserProfile.LoginName == "" {
		return "", fmt.Errorf("tailscale whois %s: no user login: %w", ip, ErrNoUser)
	}
	return who.UserProfile.LoginName, nil
}
