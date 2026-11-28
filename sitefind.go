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
	seen := map[int]bool{}
	var out []*url.URL
	for _, l := range listeners() {
		if l.pid == os.Getpid() || seen[l.port] {
			continue
		}
		cwd, err := processCwd(l.pid)
		if err != nil || !within(repo, cwd) {
			continue
		}
		host := "127.0.0.1"
		if !l.ip.IsUnspecified() && !l.ip.IsLoopback() {
			host = l.ip.String()
		}
		u := &url.URL{Scheme: "http", Host: net.JoinHostPort(host, strconv.Itoa(l.port)), Path: "/"}
		if servesHTML(ctx, u.String()) {
			seen[l.port] = true
			out = append(out, u)
		}
	}
	return out
}

// within reports whether dir is root or inside it.
func within(root, dir string) bool {
	if d, err := filepath.EvalSymlinks(dir); err == nil {
		dir = d
	}
	rel, err := filepath.Rel(root, dir)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// probeClient never follows a redirect: the probe judges the first answer,
// and a local site can't bounce it to another host.
var probeClient = &http.Client{Timeout: siteFindTimeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

// servesHTML reports whether u answers a GET with an HTML page.
func servesHTML(ctx context.Context, u string) bool {
	ctx, cancel := context.WithTimeout(ctx, siteFindTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return false
	}
	resp, err := probeClient.Do(req)
	if err != nil {
		return false
	}
	resp.Body.Close()
	return resp.StatusCode < 400 && strings.Contains(strings.ToLower(resp.Header.Get("Content-Type")), "text/html")
}

// describeSites lists sites for a message: "http://127.0.0.1:8084/ and …".
func describeSites(us []*url.URL) string {
	var s []string
	for _, u := range us {
		s = append(s, u.String())
	}
	return strings.Join(s, ", ")
}

// errNoCwd: the process's working directory couldn't be read.
var errNoCwd = fmt.Errorf("no working directory")
