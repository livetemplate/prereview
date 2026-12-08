package execrun

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/livetemplate/prereview/internal/library"
	"github.com/livetemplate/prereview/internal/review"
)

// A dev or test stack is a running copy of the app the change can be tried
// in. The goal and plan page asks whether to try it in one. A yes is held to:
// the agent starts the stack through `prereview exec stack`, which records
// what it printed and when it ran in the run's records (not the evidence
// folder the agent writes to), and the run does not reach the code review
// without a run of it after the last change to the code.

const (
	stackStep = "stack"
	stackYes  = "Yes: "
	stackNo   = "No stack"
	// stackTyped is picked to type a command, when exec found none to offer.
	stackTyped = "I'll type a command"
	// evidenceDir is the run's folder of what was run and seen: the stack's
	// output, and what the agent saves there.
	evidenceDir  = "evidence"
	stackRecords = "stack.jsonl"
)

// findStack is the command that starts a dev or test stack in the first of
// dirs that has one: the live site's one `external.run` command in
// .prereview.yml, a `dev` or `test-stack` make target, or a compose file.
// dirs are the reviewer's checkouts, read as committed, never the run's
// worktrees: an agent could plant a command there to be offered as found.
// With several folders it starts from the run's folder, as the goal's
// commands do.
func findStack(ctx context.Context, dirs []string) string {
	for _, dir := range dirs {
		cmd := stackIn(ctx, dir)
		if cmd == "" {
			continue
		}
		if len(dirs) > 1 {
			cmd = "cd " + filepath.Base(dir) + " && " + cmd
		}
		return cmd
	}
	return ""
}

func stackIn(ctx context.Context, dir string) string {
	// The live site a review attaches to (siteconfig.go) is the stack: one
	// command that starts it. Several are left to the reviewer to combine.
	if data, ok := committedFile(ctx, dir, ".prereview.yml"); ok {
		if cfg, ok := parseRepoConfig([]byte(data)); ok && len(cfg.External.Run) == 1 && strings.TrimSpace(cfg.External.Run[0]) != "" {
			return strings.TrimSpace(cfg.External.Run[0])
		}
	}
	if data, ok := committedFile(ctx, dir, "Makefile"); ok {
		lines := strings.Split(data, "\n")
		for _, target := range []string{"dev", "test-stack"} {
			if slices.ContainsFunc(lines, func(l string) bool { return strings.HasPrefix(l, target+":") }) {
				return "make " + target
			}
		}
	}
	for _, f := range []string{"compose.yaml", "compose.yml", "docker-compose.yml", "docker-compose.yaml"} {
		if _, ok := committedFile(ctx, dir, f); ok {
			return "docker compose up"
		}
	}
	return ""
}

// checkouts is the reviewer's checkout of each repository the run's plan
// names: what exec reads a repository's own settings from.
func checkouts(r *Run, plan string) []string {
	var dirs []string
	for _, ref := range planRepos(r, plan) {
		dirs = append(dirs, ref.Dir)
	}
	return dirs
}

// stackQuestion is the page's question about a stack, with the one exec
// found as the recommended answer. The reviewer can also type a command.
func stackQuestion(found string) review.QuestionStep {
	q := review.QuestionStep{ID: stackStep, Header: "Dev stack",
		Prompt: "Try the change in a running dev or test stack before the code review? Pick one, or type the command that starts one."}
	if found != "" {
		rec := 0
		q.Options = append(q.Options, review.QuestionOption{Label: stackYes + found, Detail: "Found in the repository. The agent starts it, and prereview records what it prints."})
		q.Recommended = &rec
	} else {
		q.Options = append(q.Options, review.QuestionOption{Label: stackTyped, Detail: "None was found in the repository. Pick Something else below and type the command that starts one."})
	}
	q.Options = append(q.Options, review.QuestionOption{Label: stackNo, Detail: "The goal's commands and your review check the change."})
	return q
}

// stackFrom is the command the reviewer chose, or "" for none.
func stackFrom(picked []string, typed string) string {
	if t := strings.TrimSpace(typed); t != "" {
		return t
	}
	for _, p := range picked {
		if cmd, ok := strings.CutPrefix(p, stackYes); ok {
			return cmd
		}
	}
	return ""
}

// StackRecord is one line of the run's stack log: a start, then its stop.
type StackRecord struct {
	Command string `json:"command"`
	Log     string `json:"log"`
	Started string `json:"started"`
	Stopped string `json:"stopped,omitempty"`
	Exit    string `json:"exit,omitempty"`
}

// RunStack starts run id's stack, as `prereview exec stack` does, and keeps it
// running until ctx ends or limit passes. What it prints goes to out and to a
// log in the run's records folder, and its start and stop are recorded
// there. It does not lock the run: the agent runs it while it works.
func RunStack(ctx context.Context, s Store, id string, out io.Writer, limit time.Duration) error {
	r, err := s.Load(id)
	if err != nil {
		return err
	}
	if r.Stack == "" {
		return errors.New("run " + id + " has no dev or test stack: the reviewer chose none")
	}
	dir := filepath.Join(s.Dir(id), recordsDir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	started := time.Now().UTC()
	logPath := filepath.Join(dir, "stack-"+started.Format("20060102T150405Z")+".log")
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	defer logFile.Close()
	rec := StackRecord{Command: r.Stack, Log: filepath.Base(logPath), Started: started.Format(time.RFC3339Nano)}
	if err := library.Append(filepath.Join(dir, stackRecords), rec); err != nil {
		return err
	}
	if limit > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, limit)
		defer cancel()
	}
	cmd := shellCmd(ctx, r.Dir(), r.Stack)
	w := io.MultiWriter(out, logFile)
	cmd.Stdout, cmd.Stderr = w, w
	fmt.Fprintf(out, "STACK  %s   log %s\n", r.Stack, logPath)
	runErr := cmd.Run()
	rec.Stopped, rec.Exit = time.Now().UTC().Format(time.RFC3339Nano), "0"
	if runErr != nil {
		rec.Exit = runErr.Error()
	}
	if err := library.Append(filepath.Join(dir, stackRecords), rec); err != nil {
		return err
	}
	if ctx.Err() != nil {
		return nil // stopped by its limit or by the agent: that is how a stack ends
	}
	return runErr
}

// stackRan reports whether the run's stack was started at or after t.
func stackRan(runDir string, t time.Time) bool {
	for _, rec := range readJSONLines[StackRecord](filepath.Join(runDir, recordsDir, stackRecords)) {
		if at, err := time.Parse(time.RFC3339Nano, rec.Started); err == nil && !at.Before(t) {
			return true
		}
	}
	return false
}

// lastChange is when the work last changed: the newest file git shows as
// changed or new in the run's worktrees.
func lastChange(ctx context.Context, r *Run) time.Time {
	var last time.Time
	for _, dir := range worktrees(r) {
		out, err := gitRaw(ctx, dir, nil, "status", "--porcelain", "-z", "--untracked-files=all")
		if err != nil {
			continue
		}
		entries := strings.Split(string(out), "\x00")
		for i := 0; i < len(entries); i++ {
			e := entries[i]
			if len(e) < 4 {
				continue
			}
			if e[0] == 'R' || e[0] == 'C' {
				i++ // a rename's next entry is the path it had
			}
			if fi, err := os.Stat(filepath.Join(dir, e[3:])); err == nil && fi.ModTime().After(last) {
				last = fi.ModTime()
			}
		}
	}
	return last
}

// stackProblem is why the work cannot go on to the code review yet: the
// reviewer chose a stack and it has not run on the work as it is now.
func (d Deps) stackProblem(ctx context.Context, r *Run) string {
	if r.Stack == "" || stackRan(d.Store.Dir(r.ID), lastChange(ctx, r)) {
		return ""
	}
	return fmt.Sprintf("The reviewer chose to try the change in a dev or test stack, and it has not run since the last change to the code. Start it with `%s exec stack %s` as a background command, try the change in it, and save what you saw (screenshots, notes) to %s. Stop it when you are done.",
		Command, r.ID, filepath.Join(d.Store.Dir(r.ID), evidenceDir))
}

// StackLimit is how long `exec stack` keeps a stack running by default.
const StackLimit = 30 * time.Minute
