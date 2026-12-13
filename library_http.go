package main

import (
	"bufio"
	"errors"
	"fmt"
	"html"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/livetemplate/prereview/gitdiff"
	"github.com/livetemplate/prereview/internal/library"
	"github.com/livetemplate/prereview/internal/netaddr"
	"github.com/livetemplate/prereview/internal/review"
	"github.com/livetemplate/prereview/internal/skills"
)

// childReview is a review server this one started (or found running): the
// library folder's, for Edit library, or one file's, for Edit (#304).
type childReview struct {
	Port  int
	Token string // its launch token, from its READY line
}

// libraryReviewHandler serves /_library-review: it starts (or reuses) a review
// server on the library folder — `prereview --agent <library>`, bound to the same
// interface this request arrived on — and redirects to it, so comments and
// suggestions on your library files go to your agent like any review's.
//
// It starts a process, so it's registered behind guardLibraryRoute.
func libraryReviewHandler(libraryDir string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		child, err := ensureLibraryReview(r, libraryDir)
		if err != nil {
			childReviewFailed(w, "Couldn't open a review of the library", err)
			return
		}
		http.Redirect(w, r, childReviewURL(r, child)+"#"+gitdiff.EditHash(""), http.StatusSeeOther)
	}
}

// guardLibraryRoute wraps every library route (they start a process, hand out
// the learnings or write them): a cross-site page or a DNS-rebinding one gets 403.
func guardLibraryRoute(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !sameOriginNavigation(r) && !carriesLinkKey(r) {
			http.Error(w, "use the Library's own links", http.StatusForbidden)
			return
		}
		h(w, r)
	}
}

// carriesLinkKey admits a request whose query holds the key the Library page
// puts in its own links (review.LibraryLinkKey), on a host that is this machine.
//
// sameOriginNavigation alone refuses every link over plain http to a private-network
// name or address. A browser sends Sec-Fetch-Site only to https and localhost,
// and this server's own Referrer-Policy (noReferrer) removes a cross-site Referer. A
// page of another site cannot read the key: it is in the page, which needs the
// launch token's cookie.
func carriesLinkKey(r *http.Request) bool {
	key := review.LibraryLinkKey()
	return key != "" && trustedHost(r) && equal(r.URL.Query().Get(review.LibraryLinkParam), key)
}

// hostOnly strips the port from a host[:port].
func hostOnly(hostport string) string {
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		return h
	}
	return hostport
}

// localIP is the address the request arrived on ("" when unknown).
func localIP(r *http.Request) string {
	if a, ok := r.Context().Value(http.LocalAddrContextKey).(net.Addr); ok {
		return hostOnly(a.String())
	}
	return ""
}

// sameOriginNavigation accepts a navigation from this origin (Sec-Fetch-Site
// same-origin) or one the user started (none: typed, bookmarked); a browser
// without Fetch Metadata must send a same-host Referer instead. The Host must be
// one this server is really reached by (trustedHost): under DNS rebinding an
// attacker's name resolves here and its pages count as "same-origin".
func sameOriginNavigation(r *http.Request) bool {
	if !trustedHost(r) {
		return false
	}
	switch r.Header.Get("Sec-Fetch-Site") {
	case "same-origin", "none":
		return true
	case "":
		ref, err := url.Parse(r.Referer())
		return err == nil && ref.Host == r.Host
	}
	return false
}

// trustedHost reports a Host header naming this machine: localhost, an IP literal
// (loopback, or the address the request arrived on) or the name this machine
// goes by at that address (netaddr.OwnName) — never an arbitrary domain that
// merely resolves here.
func trustedHost(r *http.Request) bool {
	host := strings.TrimSuffix(strings.ToLower(hostOnly(r.Host)), ".")
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return netaddr.OwnName(host, localIP(r))
	}
	return ip.IsLoopback() || net.ParseIP(localIP(r)).Equal(ip)
}

// ensureLibraryReview returns the review of the library folder, starting one
// when none is running.
func ensureLibraryReview(r *http.Request, libraryDir string) (childReview, error) {
	return ensureChildReview(r, libraryDir, libraryDir, review.LibraryStoreDir(libraryDir))
}

// ensureFileReview is ensureLibraryReview for one file outside the library
// folder (#304): a skill in an agent's folder, a rule in a checks folder that is
// somewhere else. Each file has its own review, as `prereview <file>` gives it.
func ensureFileReview(r *http.Request, libraryDir, path string) (childReview, error) {
	return ensureChildReview(r, libraryDir, path, storeDirFor(filepath.Dir(path), path))
}

// runningChild is the live review that owns store, from the records every
// review keeps of itself (links.go). So a review the user started by hand on
// the same target is found too, not started a second time.
func runningChild(store string) (childReview, bool) {
	dir := runningDir()
	if dir == "" {
		return childReview{}, false
	}
	rec, ok := readRunning(runningPath(dir, store))
	if !ok || !reviewIsLive(rec) {
		return childReview{}, false
	}
	return childFromReady(rec.Ready)
}

// childFromReady reads the port and the launch token from a READY URL.
func childFromReady(ready string) (childReview, bool) {
	u, err := url.Parse(strings.TrimSpace(ready))
	if err != nil {
		return childReview{}, false
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil || port <= 0 {
		return childReview{}, false
	}
	return childReview{Port: port, Token: u.Query().Get(tokenParam)}, true
}

// childReviewMu makes one request at a time start a child review, so two clicks
// don't start two servers on one store. A click on a review that is already
// running does not wait for it.
var childReviewMu sync.Mutex

// ensureChildReview returns the review whose store is store, starting one on
// target (`prereview --agent <target>`, bound to the interface this request
// arrived on) when none is running.
func ensureChildReview(r *http.Request, libraryDir, target, store string) (childReview, error) {
	if child, ok := runningChild(store); ok {
		return child, nil
	}
	childReviewMu.Lock()
	defer childReviewMu.Unlock()
	if child, ok := runningChild(store); ok { // started while this request waited
		return child, nil
	}
	logDir := review.LibraryStoreDir(libraryDir)
	if err := os.MkdirAll(logDir, 0o755); err != nil {
		return childReview{}, err
	}
	logPath := filepath.Join(logDir, "library-review.log")
	bind := localIP(r)
	if bind == "" {
		bind = "127.0.0.1"
	}
	exe, err := os.Executable()
	if err != nil {
		return childReview{}, err
	}
	logf, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return childReview{}, err
	}
	// --no-update: the parent already decided about updates for this launch.
	cmd := exec.Command(exe, "--agent", "--no-update", "--host", bind, "--port", "0", target)
	cmd.Stderr = logf
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		logf.Close()
		return childReview{}, err
	}
	if err := cmd.Start(); err != nil {
		logf.Close()
		return childReview{}, err
	}
	go func() {
		_ = cmd.Wait()
		logf.Close()
	}()

	ready := make(chan childReview, 1)
	go func() {
		sc := bufio.NewScanner(stdout)
		sent := false
		for sc.Scan() {
			if u, ok := strings.CutPrefix(sc.Text(), "READY "); ok && !sent {
				if child, ok := childFromReady(u); ok {
					ready <- child
					sent = true
				}
			}
		}
		_, _ = io.Copy(io.Discard, stdout) // keep the agent stream drained
		if !sent {
			close(ready)
		}
	}()
	select {
	case child, ok := <-ready:
		if !ok {
			return childReview{}, errors.New("it exited before it was ready (see " + logPath + ")")
		}
		return child, nil
	case <-time.After(15 * time.Second):
		_ = cmd.Process.Kill()
		return childReview{}, errors.New("it didn't start within 15s")
	}
}

// libraryEditHandler serves /_library-edit?kind=…&id=…: Edit on a Library row
// (#304). It opens the row's file in Editing mode, in the library's review when
// the file is in the library folder and in a review of that one file otherwise.
// The request names a row, never a path: this route starts a server that can
// write the file, so it only ever opens a file the Library lists.
func libraryEditHandler(c *review.PrereviewController) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		path, key, err := c.LibraryEditTarget(r.URL.Query().Get("kind"), r.URL.Query().Get("id"))
		if err != nil {
			http.Error(w, err.Error(), http.StatusNotFound)
			return
		}
		var child childReview
		file := filepath.Base(path)
		if key != "" {
			file = key
			child, err = ensureLibraryReview(r, c.LibraryDir)
		} else {
			child, err = ensureFileReview(r, c.LibraryDir, path)
		}
		if err != nil {
			childReviewFailed(w, "Couldn't open "+filepath.Base(path)+" to edit", err)
			return
		}
		http.Redirect(w, r, childReviewURL(r, child)+"#"+gitdiff.EditHash(file), http.StatusSeeOther)
	}
}

// childReviewURL is a child review's address on the host this request used,
// with its launch token.
func childReviewURL(r *http.Request, child childReview) string {
	dest := (&url.URL{Scheme: "http", Host: net.JoinHostPort(hostOnly(r.Host), strconv.Itoa(child.Port)), Path: "/"}).String()
	if child.Token != "" {
		dest = launchToken{value: child.Token}.url(dest)
	}
	return dest
}

func childReviewFailed(w http.ResponseWriter, what string, err error) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusConflict)
	fmt.Fprintf(w, "<!doctype html><meta name=viewport content='width=device-width'><p>%s: %s</p>", html.EscapeString(what), html.EscapeString(err.Error()))
}

// libraryExportHandler serves /_library-export: this machine's learnings as one
// log file (tombstones included, so a delete travels) to carry to another
// machine and import there.
func libraryExportHandler(libraryDir string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		name := fmt.Sprintf("prereview-learnings-%s-%s.jsonl", slugBase(library.Machine()), time.Now().Format("2006-01-02"))
		w.Header().Set("Content-Type", "application/x-ndjson")
		w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
		if err := library.Export(libraryDir, w); err != nil {
			slog.Warn("library export", "err", err) // headers are out; the download is short
		}
	}
}

// maxImportBytes bounds an imported learnings file.
const maxImportBytes = 16 << 20

// libraryImportHandler accepts /_library-import: a learnings file exported on
// another machine, merged into this library (newer records win, the same file
// twice is a no-op). A plain form post (the page reloads), never a cross-site one.
func libraryImportHandler(libraryDir string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "import from the Library's form", http.StatusForbidden)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, maxImportBytes)
		f, _, err := r.FormFile("file")
		if err != nil {
			importResult(w, http.StatusBadRequest, "Choose a learnings file exported from prereview first.")
			return
		}
		defer f.Close()
		n, toAccept, err := library.Import(libraryDir, f)
		if err != nil {
			importResult(w, http.StatusInternalServerError, err.Error())
			return
		}
		msg := fmt.Sprintf("Imported %d learning%s.", n, map[bool]string{true: "", false: "s"}[n == 1]) // a one-off; no plural helper in main
		if toAccept > 0 {
			msg += fmt.Sprintf(" %d of them wait for your accept in Proposed: an imported learning never changes your skills or checks until you accept it here.", toAccept)
		}
		if n == 0 {
			msg = "Nothing new: this library already has everything in that file."
		}
		importResult(w, http.StatusOK, msg)
	}
}

// importResult is the page an import lands on, with the way back.
func importResult(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	fmt.Fprintf(w, `<!doctype html><meta name=viewport content="width=device-width"><title>Import learnings</title>`+
		`<link rel="stylesheet" href="/pico.min.css"><main class="container"><p class="import-result">%s</p><p><a href="/">Back to the review</a> — the new learnings are in Library → Learnings.</p></main>`,
		html.EscapeString(msg))
}

// librarySkillPatchHandler serves /_library-skill-patch?name=…: the overlay of
// an imported skill (the learnings scoped to it) as a unified diff, for you to
// apply in the skill's folder. prereview never writes the skill itself.
func librarySkillPatchHandler(libraryDir string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		name := r.URL.Query().Get("name")
		for _, imp := range skills.Imports(libraryDir) {
			if imp.Name != name {
				continue
			}
			patch, err := skills.OverlayPatch(imp, skills.Overlay(library.LoadLearnings(libraryDir), name))
			if err != nil || patch == "" {
				http.Error(w, "nothing to export for "+name, http.StatusNotFound)
				return
			}
			w.Header().Set("Content-Type", "text/x-diff; charset=utf-8")
			w.Header().Set("Content-Disposition", `attachment; filename="`+slugBase(name)+`-learned.patch"`)
			_, _ = io.WriteString(w, patch)
			return
		}
		http.Error(w, "no imported skill "+name, http.StatusNotFound)
	}
}
