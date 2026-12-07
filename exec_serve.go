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

	"github.com/livetemplate/prereview/internal/assets"
	"github.com/livetemplate/prereview/internal/execrun"
	"github.com/livetemplate/prereview/internal/netaddr"
	"github.com/livetemplate/prereview/internal/runpage"
)

// pageLingers is how long a run's page stays up after the run is closed, so
// the reviewer can still see how it ended.
const pageLingers = time.Hour

// execServe is `exec serve <id>`: the run's page. exec starts it by itself and
// leaves it running; nobody needs to call it.
func execServe(store execrun.Store, args []string) error {
	if len(args) != 1 {
		return errors.New("usage: prereview exec serve <run-id>")
	}
	r, err := store.Load(args[0])
	if err != nil {
		return err
	}
	dir := store.Dir(r.ID)
	state, err := runpage.Load(dir)
	if err != nil {
		state = runpage.State{Token: runpage.NewToken()}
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
	srv := &http.Server{Handler: runpage.Server{Store: store, ID: r.ID, Token: state.Token, Files: files}, ReadHeaderTimeout: 10 * time.Second}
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

// pageUp reports whether the page state names a server that answers.
func pageUp(s runpage.State) bool {
	if s.PID <= 0 || s.Port <= 0 || !processAlive(s.PID) {
		return false
	}
	conn, err := net.DialTimeout("tcp", net.JoinHostPort(s.Host, strconv.Itoa(s.Port)), time.Second)
	if err != nil {
		return false
	}
	conn.Close()
	return true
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
		cmd := exec.CommandContext(context.Background(), bin, "exec", "serve", r.ID)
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
