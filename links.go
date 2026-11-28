package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/livetemplate/prereview/internal/library"
)

// A running review's links (#292). The skill sends stdout to a log the agent
// can't find again late in a long session, and nothing on disk held a working
// URL: server.pid has no token or printed host. Each review now records the
// READY and ALT lines it printed, under the per-user library (not the review
// store, which a repo could commit), and `prereview links` prints them.
//
// The token in a URL is the review's access check, so the record is 0600 in a
// 0700 folder, as the stdout log already is (token.go privateOutput) and the
// library review's record (library_http.go).

// runningRecord is one live review's links, as printed at launch.
type runningRecord struct {
	PID       int       `json:"pid"`
	Store     string    `json:"store"`
	Repo      string    `json:"repo,omitempty"`
	Target    string    `json:"target,omitempty"` // the live site, for --external
	Ready     string    `json:"ready"`
	Alt       []string  `json:"alt,omitempty"`
	StartedAt time.Time `json:"started_at"`
}

// printLinks writes the READY line, then the ALT lines: the stdout contract.
func printLinks(w io.Writer, r runningRecord) {
	fmt.Fprintf(w, "READY %s\n", r.Ready)
	for _, a := range r.Alt {
		fmt.Fprintf(w, "ALT %s\n", a)
	}
}

// runningDir is where the records live, "" when there is no library folder.
func runningDir() string {
	if lib := library.Dir(); lib != "" {
		return filepath.Join(lib, "running")
	}
	return ""
}

func runningPath(dir, store string) string {
	sum := sha256.Sum256([]byte(store))
	return filepath.Join(dir, hex.EncodeToString(sum[:8])+".json")
}

// runningFile is one review's record on disk.
type runningFile struct {
	mu   sync.Mutex
	path string // "" when there is no library folder or the write failed
	rec  runningRecord
}

// recordRunning writes rec. Errors are not fatal: the review runs without a
// record.
func recordRunning(rec runningRecord) *runningFile {
	f := &runningFile{rec: rec}
	if dir := runningDir(); dir != "" {
		f.path = runningPath(dir, rec.Store)
		if err := f.write(); err != nil {
			fmt.Fprintln(os.Stderr, "prereview: couldn't record this review's link for `prereview links`:", err)
			f.path = ""
		}
	}
	return f
}

func (f *runningFile) write() error {
	b, err := json.Marshal(f.rec)
	if err == nil {
		err = os.MkdirAll(filepath.Dir(f.path), 0o700)
	}
	if err == nil {
		err = library.WriteFileAtomic(f.path, b, 0o600)
	}
	if err == nil {
		err = os.Chmod(f.path, 0o600) // WriteFileAtomic keeps an existing file's mode
	}
	return err
}

// setTarget records the live site that joined the review after launch.
func (f *runningFile) setTarget(target string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.path == "" {
		return
	}
	f.rec.Target = target
	_ = f.write()
}

// remove deletes the record if it is still this process's (a --replace
// successor keeps its own).
func (f *runningFile) remove() {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.path == "" {
		return
	}
	if cur, ok := readRunning(f.path); ok && cur.PID == f.rec.PID {
		_ = os.Remove(f.path)
	}
}

func readRunning(path string) (runningRecord, bool) {
	var rec runningRecord
	b, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(b, &rec) != nil || rec.PID == 0 || rec.Store == "" {
		return rec, false
	}
	return rec, true
}

// liveReviews returns the records of reviews still running, newest first, and
// deletes the rest. A review is live when its store's server.pid names the
// same pid and that server answers for it (confirmServer), so a recycled pid
// doesn't count.
func liveReviews(dir string) []runningRecord {
	entries, _ := os.ReadDir(dir)
	var out []runningRecord
	for _, e := range entries {
		path := filepath.Join(dir, e.Name())
		rec, ok := readRunning(path)
		if ok && reviewIsLive(rec) {
			out = append(out, rec)
			continue
		}
		_ = os.Remove(path)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].StartedAt.After(out[j].StartedAt) })
	return out
}

func reviewIsLive(rec runningRecord) bool {
	if !processAlive(rec.PID) {
		return false
	}
	srv, ok := readServerRecord(filepath.Join(rec.Store, serverPIDFileName))
	return ok && srv.PID == rec.PID && confirmServer(srv)
}

const linksUsage = `Usage: prereview links [--out <dir>] [--json]

  Print the links of the reviews running on this machine, newest first: the
  READY link, then any ALT links, exactly as each printed them at launch.
  --out limits it to one review's store. Reviews that have ended are dropped.
  Prints nothing when none is running. It never opens a browser.
`

// runLinks implements `prereview links`.
func runLinks(args []string, w io.Writer) error {
	fs := flag.NewFlagSet("links", flag.ContinueOnError)
	out := fs.String("out", "", "limit to this review's store (the STORE path printed at launch)")
	asJSON := fs.Bool("json", false, "print the records as JSON")
	fs.Usage = func() { fmt.Fprint(fs.Output(), linksUsage) }
	if err := parseInterspersedText(fs, args); err != nil {
		return err
	}
	dir := runningDir()
	if dir == "" {
		return fmt.Errorf("no library folder to read the running reviews from")
	}
	reviews := liveReviews(dir)
	if *out != "" {
		store, err := storeDir(*out)
		if err != nil {
			return err
		}
		var kept []runningRecord
		for _, r := range reviews {
			if r.Store == store {
				kept = append(kept, r)
			}
		}
		reviews = kept
	}
	if *asJSON {
		if reviews == nil {
			reviews = []runningRecord{}
		}
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		return enc.Encode(reviews)
	}
	for i, r := range reviews {
		if i > 0 {
			fmt.Fprintln(w)
		}
		var what []string
		for _, v := range []string{r.Repo, r.Target} {
			if v != "" {
				what = append(what, v)
			}
		}
		fmt.Fprintf(w, "%s  (started %s)\n", strings.Join(what, " + "), r.StartedAt.Local().Format("Jan 2 15:04"))
		printLinks(w, r)
	}
	return nil
}
