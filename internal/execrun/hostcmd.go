package execrun

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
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
	sum := sha256.Sum256(text)
	hash := hex.EncodeToString(sum[:])
	dir := filepath.Join(lib, hostsDir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	tmp, err := os.CreateTemp(dir, ".new-")
	if err != nil {
		return "", err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(text); err != nil {
		tmp.Close()
		return "", err
	}
	if err := tmp.Chmod(0o700); err != nil {
		tmp.Close()
		return "", err
	}
	if err := tmp.Close(); err != nil {
		return "", err
	}
	if err := os.Rename(tmp.Name(), filepath.Join(dir, hash)); err != nil {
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

// call runs one request and decodes its answer into answer.
func (p hostProgram) call(ctx context.Context, dir, request string, input, answer any) error {
	text, err := os.ReadFile(p.path)
	if err != nil {
		return fmt.Errorf("the host adapter program is gone: %w", err)
	}
	if sum := sha256.Sum256(text); hex.EncodeToString(sum[:]) != p.hash {
		return errChanged
	}
	in, err := json.Marshal(input)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, p.timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, p.path, request)
	// The time limit holds for what the program starts too: its process
	// group is killed, and its output is not waited for past a few seconds.
	killsTree(cmd)
	cmd.WaitDelay = 5 * time.Second
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), safeGit...)
	cmd.Stdin = bytes.NewReader(in)
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Run(); err != nil {
		if ctx.Err() == context.DeadlineExceeded {
			err = fmt.Errorf("it took longer than %s", p.timeout)
		}
		return fmt.Errorf("the host adapter's %s request failed: %v: %s", request, err, strings.TrimSpace(errOut.String()+" "+out.String()))
	}
	dec := json.NewDecoder(&out)
	dec.DisallowUnknownFields()
	if err := dec.Decode(answer); err != nil {
		return fmt.Errorf("the host adapter's %s answer is not what the contract says: %v: %s", request, err, strings.TrimSpace(out.String()))
	}
	return nil
}

// Hosts asks the program whether it serves remote; a failure is a no.
func (p hostProgram) Hosts(remote string) bool {
	var a struct {
		Hosts bool `json:"hosts"`
	}
	return p.call(context.Background(), "", "hosts", map[string]string{"remote": remote}, &a) == nil && a.Hosts
}

func (p hostProgram) Issue(context.Context, string) (string, string, error) {
	return "", "", errors.New("the host adapter program reads no issues; paste the text as the prompt")
}

func (p hostProgram) OpenPR(ctx context.Context, dir, branch, title, body string) (string, error) {
	var a struct {
		URL string `json:"url"`
	}
	if err := p.call(ctx, dir, "open", map[string]string{"branch": branch, "title": title, "body": body}, &a); err != nil {
		return "", err
	}
	if a.URL == "" {
		return "", errors.New("the host adapter's open answer has no url")
	}
	return a.URL, nil
}

func (p hostProgram) PR(ctx context.Context, dir, url string) (PRInfo, error) {
	var a struct {
		State   string     `json:"state"`
		Head    string     `json:"head"`
		Items   []hostItem `json:"items"`
		Failing []string   `json:"failing"`
		Pending bool       `json:"pending"`
	}
	if err := p.call(ctx, dir, "read", map[string]string{"url": url}, &a); err != nil {
		return PRInfo{}, err
	}
	state := strings.ToUpper(a.State)
	if (state != "OPEN" && state != "MERGED" && state != "CLOSED") || a.Head == "" {
		return PRInfo{}, fmt.Errorf("the host adapter's read answer has state %q and head %q; the contract needs open, merged or closed, and a commit", a.State, a.Head)
	}
	info := PRInfo{State: state, Head: a.Head, Failing: a.Failing, Pending: a.Pending}
	for _, it := range a.Items {
		if it.Key == "" {
			return PRInfo{}, errors.New("the host adapter's read answer has an item with no key")
		}
		info.Items = append(info.Items, PRItem{Key: it.Key, Author: it.Author, Bot: it.Bot, Body: it.Body, Path: it.Path, Line: it.Line})
	}
	return info, nil
}

// hostItem is an Item of the contract.
type hostItem struct {
	Key    string `json:"key"`
	Author string `json:"author"`
	Bot    bool   `json:"bot"`
	Body   string `json:"body"`
	Path   string `json:"path,omitempty"`
	Line   int    `json:"line,omitempty"`
}

func (p hostProgram) Comment(ctx context.Context, dir, url, body string) (string, error) {
	var a struct {
		Key string `json:"key"`
	}
	if err := p.call(ctx, dir, "comment", map[string]string{"url": url, "body": body}, &a); err != nil {
		return "", err
	}
	return a.Key, nil
}

func (p hostProgram) EditPR(ctx context.Context, dir, url, title, body string) error {
	return p.call(ctx, dir, "edit", map[string]string{"url": url, "title": title, "body": body}, &struct{}{})
}

func (p hostProgram) Merge(ctx context.Context, dir, url, head, subject string) error {
	return p.call(ctx, dir, "merge", map[string]string{"url": url, "head": head, "subject": subject}, &struct{}{})
}

func (p hostProgram) RerunFailed(ctx context.Context, dir, head string) error {
	var a struct {
		Unsupported bool `json:"unsupported"`
	}
	if err := p.call(ctx, dir, "rerun", map[string]string{"head": head}, &a); err != nil {
		return err
	}
	if a.Unsupported {
		return errors.New("the host cannot rerun checks")
	}
	return nil
}
