package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"time"

	"github.com/livetemplate/prereview/gitdiff"
	"github.com/livetemplate/prereview/internal/assets"
	"github.com/livetemplate/prereview/internal/execrun"
	"github.com/livetemplate/prereview/internal/netaddr"
	"github.com/livetemplate/prereview/internal/review"
	"github.com/livetemplate/prereview/internal/runpage"
)

// pageLingers is how long a run's page stays up after the run is closed, so
// the reviewer can still see how it ended.
const pageLingers = time.Hour

// execServe is `exec serve <id>`: the run's page. exec starts it by itself and
// leaves it running; nobody needs to call it.
func execServe(store execrun.Store, id string) error {
	r, err := store.Load(id)
	if err != nil {
		return err
	}
	dir := store.Dir(r.ID)
	state, err := runpage.Load(dir)
	if err != nil {
		state = runpage.State{Token: runpage.NewToken()}
	}
	// One page per run: a second would take another port, and the run's
	// address would move.
	if pageUp(state) {
		fmt.Fprintf(os.Stderr, "prereview: run %s's page is already running (pid %d)\n", r.ID, state.PID)
		return nil
	}
	tsIP, _ := netaddr.TailscaleIPv4()
	host, warn := netaddr.ResolveBindHost(r.Host != "", r.Host, netaddr.IsRemoteBox(), tsIP)
	if warn != "" {
		fmt.Fprintln(os.Stderr, "prereview:", warn)
	}
	// The port is kept for the run's life. If something else took it, the
	// address changes rather than the page being lost.
	ln, err := net.Listen("tcp", net.JoinHostPort(host, strconv.Itoa(state.Port)))
	if err != nil {
		ln, err = net.Listen("tcp", net.JoinHostPort(host, "0"))
	}
	if err != nil {
		return err
	}
	state.Host, state.Port, state.PID = host, ln.Addr().(*net.TCPAddr).Port, os.Getpid()
	if err := runpage.Save(dir, state); err != nil {
		return err
	}
	files := http.NewServeMux()
	files.HandleFunc("/pico.min.css", serveBytes("text/css", assets.PicoCSS()))
	files.HandleFunc("/prereview.css", serveBytes("text/css", assets.PrereviewCSS()))
	files.HandleFunc("/syntax.css", serveBytes("text/css", []byte(gitdiff.HighlightCSS)))
	// Open to anyone, as on a review: asked before any token is held.
	mux := http.NewServeMux()
	mux.HandleFunc(serverPIDRoute, serveServerPID)
	prefs := uiPrefsPath()
	mux.Handle("/", runpage.Server{Store: store, ID: r.ID, Token: state.Token, Files: files,
		Theme: func() (string, string) { return review.Theme(prefs) }})
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	// The one code review of several repositories shows a copy of their
	// worktrees, where the agent edits: it is brought in step every second.
	go func() {
		for range time.Tick(time.Second) {
			if now, err := store.Load(r.ID); err == nil && now.Stage == execrun.StageCodeReview {
				if err := execrun.SyncReview(context.Background(), store, now); err != nil {
					fmt.Fprintln(os.Stderr, "prereview: the review's copy:", err)
				}
			}
		}
	}()
	go func() {
		for range time.Tick(time.Minute) {
			now, err := store.Load(r.ID)
			if err != nil || (now.Stage.Closed() && time.Since(now.UpdatedAt) > pageLingers) {
				_ = srv.Close()
				return
			}
		}
	}()
	if err := srv.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// pageUp reports whether the process in the page state is the one serving it,
// as confirmServer does for a review: a process id alone can be reused.
func pageUp(s runpage.State) bool {
	return s.Port > 0 && confirmServer(serverRecord{PID: s.PID, Addr: net.JoinHostPort(s.Host, strconv.Itoa(s.Port))})
}

// ensureRunPage starts run r's page if it is not running, and returns its
// addresses.
func ensureRunPage(store execrun.Store, bin string, r *execrun.Run) (execrun.Review, error) {
	dir := store.Dir(r.ID)
	state, err := runpage.Load(dir)
	if err != nil || !pageUp(state) {
		log, err := os.OpenFile(filepath.Join(dir, "page.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
		if err != nil {
			return execrun.Review{}, err
		}
		defer log.Close()
		cmd := exec.Command(bin, "exec", "serve", r.ID)
		cmd.Stdout, cmd.Stderr = log, log
		execrun.Detach(cmd)
		if err := cmd.Start(); err != nil {
			return execrun.Review{}, fmt.Errorf("start the run page: %w", err)
		}
		go func() { _ = cmd.Wait() }()
		deadline := time.Now().Add(15 * time.Second)
		for {
			if state, err = runpage.Load(dir); err == nil && state.PID == cmd.Process.Pid && pageUp(state) {
				break
			}
			if time.Now().After(deadline) {
				return execrun.Review{}, fmt.Errorf("the run page did not start; see %s", filepath.Join(dir, "page.log"))
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
	tsIP, magicDNS := netaddr.TailscaleIPv4()
	link := func(base string) string { return base + "/?token=" + state.Token }
	rv := execrun.Review{Ready: link("http://" + net.JoinHostPort(state.Host, strconv.Itoa(state.Port)))}
	// A page bound to this machine only is not reachable by a tailnet name.
	if ip := net.ParseIP(state.Host); ip == nil || !ip.IsLoopback() {
		for _, alt := range netaddr.AltURLs(state.Host, tsIP, magicDNS, state.Port) {
			rv.Alt = append(rv.Alt, link(alt))
		}
	}
	return rv, nil
}

// stopRunPage stops run id's page.
func stopRunPage(store execrun.Store, id string, stderr io.Writer) {
	state, err := runpage.Load(store.Dir(id))
	if err != nil || !pageUp(state) {
		return
	}
	if err := stopServer(state.PID); err != nil {
		fmt.Fprintln(stderr, "prereview exec: the run's page is still running:", err)
	}
}
