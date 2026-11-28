package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Starting the site a repo declares (#299): .prereview.yml's `run:` commands,
// once this user trusts them for this repo (the page asks first; the answer is
// kept per repo and per set of commands). Each runs with `sh -c` in the repo, in
// its own process group, with its output in <STORE>/site.log; ending the review
// stops them all.

// siteRunStopGrace is how long a command gets to exit after SIGTERM before
// SIGKILL. It fits inside --replace's wait for the old server (stopGrace).
const siteRunStopGrace = 2 * time.Second

// siteRunHash names a set of commands, so a changed one asks again.
func siteRunHash(cmds []string) string {
	sum := sha256.Sum256([]byte(strings.Join(cmds, "\n")))
	return hex.EncodeToString(sum[:])
}

// siteRunner starts the commands and stops them.
type siteRunner struct {
	mu    sync.Mutex
	procs []siteProc
}

// siteProc is one started command, and a channel closed when it exits.
type siteProc struct {
	cmd  *exec.Cmd
	done chan struct{}
}

// start runs each command in dir, logging to logPath.
func (r *siteRunner) start(dir, logPath string, cmds []string) error {
	log, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	fmt.Fprintf(log, "\n--- %s: starting the site\n", time.Now().Format(time.RFC3339))
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, c := range cmds {
		cmd := exec.Command("sh", "-c", c)
		cmd.Dir = dir
		cmd.Stdout, cmd.Stderr = log, log
		newProcessGroup(cmd)
		if err := cmd.Start(); err != nil {
			return fmt.Errorf("start %q: %w", c, err)
		}
		fmt.Fprintf(log, "--- started (pid %d): %s\n", cmd.Process.Pid, c)
		done := make(chan struct{})
		go func() { _ = cmd.Wait(); close(done) }()
		r.procs = append(r.procs, siteProc{cmd, done})
	}
	return nil
}

// stop ends every command's process group: SIGTERM, then SIGKILL after the
// grace.
func (r *siteRunner) stop() {
	r.mu.Lock()
	procs := r.procs
	r.procs = nil
	r.mu.Unlock()
	for _, p := range procs {
		terminateGroup(p.cmd)
	}
	deadline := time.After(siteRunStopGrace)
	for i, p := range procs {
		select {
		case <-p.done:
		case <-deadline:
			for _, q := range procs[i:] {
				killGroup(q.cmd)
			}
			return
		}
	}
}

// siteLogPath is where the commands' output goes.
func siteLogPath(store string) string { return filepath.Join(store, "site.log") }
