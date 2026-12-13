package main

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Finding a site already running from the repo (#299): a local listener whose
// process works inside the reviewed directory and serves HTML. Nothing is
// started, so this is safe to do on every launch. Only an answer from exactly
// one such site counts; with more (a site and its API, say), prereview names
// them and asks for a .prereview.yml instead of guessing.

// listener is a listening TCP socket and the process holding it.
type listener struct {
	pid  int
	ip   net.IP
	port int
}

// siteFindTimeout bounds the HTML probe of each candidate.
const siteFindTimeout = 2 * time.Second

// findRunningSites returns the URLs of local sites serving HTML from a process
// whose working directory is inside repo, other than this one.
func findRunningSites(ctx context.Context, repo string) []*url.URL {
	repo, err := filepath.EvalSymlinks(repo)
	if err != nil {
		return nil
	}
	inRepo := map[int]bool{} // per pid: does it work inside repo?
	keep := func(pid int) bool {
		if pid == os.Getpid() {
			return false
		}
		in, ok := inRepo[pid]
		if !ok {
			cwd, err := processCwd(pid)
			in = err == nil && within(repo, cwd)
			inRepo[pid] = in
		}
		return in
	}
	seen := map[int]bool{}
	var out []*url.URL
	for _, l := range listeners(keep) {
		if seen[l.port] {
			continue
		}
		seen[l.port] = true
		host := "127.0.0.1"
		if !l.ip.IsUnspecified() && !l.ip.IsLoopback() {
			host = l.ip.String()
		}
		u := &url.URL{Scheme: "http", Host: net.JoinHostPort(host, strconv.Itoa(l.port)), Path: "/"}
		if servesHTML(ctx, u.String()) {
			out = append(out, u)
		}
	}
	return out
}

// within reports whether dir is root or inside it, symlinks resolved in both.
func within(root, dir string) bool {
	if d, err := filepath.EvalSymlinks(dir); err == nil {
		dir = d
	}
	if r, err := filepath.EvalSymlinks(root); err == nil {
		root = r
	}
	rel, err := filepath.Rel(root, dir)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// probeClient never follows a redirect: the probe judges the first answer,
// and a local site can't bounce it to another host.
var probeClient = &http.Client{Timeout: siteFindTimeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

// probeSite GETs u once, without following a redirect, and returns the
// response (body closed), or nil when nothing answers.
func probeSite(ctx context.Context, u string) *http.Response {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil
	}
	resp, err := probeClient.Do(req)
	if err != nil {
		return nil
	}
	resp.Body.Close()
	return resp
}

// servesHTML reports whether u answers a GET with an HTML page.
func servesHTML(ctx context.Context, u string) bool {
	resp := probeSite(ctx, u)
	return resp != nil && resp.StatusCode < 400 && strings.Contains(strings.ToLower(resp.Header.Get("Content-Type")), "text/html")
}

// describeSites lists sites for a message: the first five, then how many more.
func describeSites(us []*url.URL) string {
	const show = 5
	var s []string
	for i, u := range us {
		if i == show {
			s = append(s, fmt.Sprintf("and %d more", len(us)-show))
			break
		}
		s = append(s, u.String())
	}
	return strings.Join(s, ", ")
}

// errNoCwd: the process's working directory couldn't be read.
var errNoCwd = fmt.Errorf("no working directory")
