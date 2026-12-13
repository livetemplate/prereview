package execrun

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/livetemplate/prereview/internal/library"
)

// A host adapter program speaks for a git host prereview has no adapter for.
// The agent writes it around a CLI the team already has, and the reviewer
// approves its full text. exec keeps that text in the library under its
// hash, out of the agent's reach, and runs only that exact content: no
// shell, the request as the one argument, its input as JSON on stdin, its
// answer as JSON on stdout (docs/exec-hosts.md).

const (
	hostProgramPrefix = "program:" // a kept host: "program:<sha256 of the text>"
	hostsDir          = "exec-hosts"
	// hostTimeout is how long one request may take.
	hostTimeout = 2 * time.Minute
)

// keepProgram stores the approved text of an adapter program in the library
// and returns the kept host that names it.
func keepProgram(lib string, text []byte) (string, error) {
	hash := hashBytes(text)
	dir := filepath.Join(lib, hostsDir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	if err := library.WriteFileAtomic(filepath.Join(dir, hash), text, 0o700); err != nil {
		return "", err
	}
	return hostProgramPrefix + hash, nil
}

// hostProgram is the adapter a kept program provides.
type hostProgram struct {
	path, hash string
	timeout    time.Duration
}

func (d Deps) program(hash string) hostProgram {
	return hostProgram{path: filepath.Join(d.Library, hostsDir, hash), hash: hash, timeout: hostTimeout}
}

// errChanged is a kept program whose text is not the one approved.
var errChanged = errors.New("the host adapter program changed since it was approved")

// verify is nil while the kept program's text is the approved one.
func (p hostProgram) verify() ([]byte, error) {
	text, err := os.ReadFile(p.path)
	if err != nil {
		return nil, fmt.Errorf("the host adapter program is gone: %w", err)
	}
	if hashBytes(text) != p.hash {
		return nil, errChanged
	}
	return text, nil
}

// call runs one request and decodes its answer into answer.
func (p hostProgram) call(ctx context.Context, dir, request string, input, answer any) error {
	if _, err := p.verify(); err != nil {
		return err
	}
	in, err := json.Marshal(input)
	if err != nil {
		return err
	}
	out, err := runHost(ctx, p.timeout, dir, os.Environ(), in, p.path, request)
	if err != nil {
		return fmt.Errorf("the host adapter's %s request failed: %v", request, err)
	}
	return decodeAnswer(request, out, answer)
}

// runHost runs an adapter's command in dir with env and safeGit's settings,
// stdin as its input, for at most timeout. The limit holds for what it
// starts too: its process group is killed, and its output is not waited for
// past a few seconds. A failure carries what it printed.
func runHost(ctx context.Context, timeout time.Duration, dir string, env []string, stdin []byte, name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	killsTree(cmd)
	cmd.WaitDelay = 5 * time.Second
	cmd.Dir = dir
	cmd.Env = append(env, safeGit...)
	cmd.Stdin = bytes.NewReader(stdin)
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Run(); err != nil {
		if ctx.Err() == context.DeadlineExceeded {
			err = fmt.Errorf("it took longer than %s", timeout)
		}
		return nil, fmt.Errorf("%v: %s", err, strings.TrimSpace(errOut.String()+" "+out.String()))
	}
	return out.Bytes(), nil
}

// decodeAnswer reads a request's answer, refusing any field the contract
// does not name.
func decodeAnswer(request string, out []byte, answer any) error {
	dec := json.NewDecoder(bytes.NewReader(out))
	dec.DisallowUnknownFields()
	if err := dec.Decode(answer); err != nil {
		return fmt.Errorf("the host adapter's %s answer is not what the contract says: %v: %s", request, err, strings.TrimSpace(string(out)))
	}
	return nil
}

// hostContract is a host adapter that answers the contract through call:
// a kept program, or the agent. model is set when a model writes the
// answers, which are then trusted less (hostagent.go).
type hostContract struct {
	call  func(ctx context.Context, dir, request string, input, answer any) error
	model bool
}

// Hosts is true: an adapter is kept for the repository it serves.
func (c hostContract) Hosts(string) bool { return true }

func (c hostContract) Issue(context.Context, string) (string, string, error) {
	return "", "", errors.New("the host adapter reads no issues; paste the text as the prompt")
}

func (c hostContract) OpenPR(ctx context.Context, dir, remote, branch, title, body string) (string, error) {
	var a struct {
		URL string `json:"url"`
	}
	if err := c.call(ctx, dir, "open", map[string]string{"remote": shownAddr(remote), "branch": branch, "title": title, "body": body}, &a); err != nil {
		return "", err
	}
	if a.URL == "" {
		return "", errors.New("the host adapter's open answer has no url")
	}
	return a.URL, nil
}

func (c hostContract) PR(ctx context.Context, dir, url string) (PRInfo, error) {
	var a struct {
		State   string   `json:"state"`
		Head    string   `json:"head"`
		Items   []PRItem `json:"items"`
		Failing []string `json:"failing"`
		Pending bool     `json:"pending"`
	}
	if err := c.call(ctx, dir, "read", map[string]string{"url": url}, &a); err != nil {
		return PRInfo{}, err
	}
	state := strings.ToUpper(a.State)
	if (state != "OPEN" && state != "MERGED" && state != "CLOSED") || a.Head == "" {
		return PRInfo{}, fmt.Errorf("the host adapter's read answer has state %q and head %q; the contract needs open, merged or closed, and a commit", a.State, a.Head)
	}
	for i, it := range a.Items {
		if it.Key == "" {
			return PRInfo{}, errors.New("the host adapter's read answer has an item with no key")
		}
		// A bot's fix is pushed with no review because the host marks the
		// account as a bot. A model reading a page is not that mark.
		if c.model {
			a.Items[i].Bot = false
		}
	}
	return PRInfo{State: state, Head: a.Head, Items: a.Items, Failing: a.Failing, Pending: a.Pending, ByModel: c.model}, nil
}

func (c hostContract) Comment(ctx context.Context, dir, url, body string) (string, error) {
	var a struct {
		Key string `json:"key"`
	}
	if err := c.call(ctx, dir, "comment", map[string]string{"url": url, "body": body}, &a); err != nil {
		return "", err
	}
	return a.Key, nil
}

func (c hostContract) EditPR(ctx context.Context, dir, url, title, body string) error {
	return c.call(ctx, dir, "edit", map[string]string{"url": url, "title": title, "body": body}, &struct{}{})
}

func (c hostContract) Merge(ctx context.Context, dir, url, head, subject string) error {
	return c.call(ctx, dir, "merge", map[string]string{"url": url, "head": head, "subject": subject}, &struct{}{})
}

func (c hostContract) RerunFailed(ctx context.Context, dir, head string) error {
	var a struct {
		Unsupported bool `json:"unsupported"`
	}
	if err := c.call(ctx, dir, "rerun", map[string]string{"head": head}, &a); err != nil {
		return err
	}
	if a.Unsupported {
		return errors.New("the host cannot rerun checks")
	}
	return nil
}
