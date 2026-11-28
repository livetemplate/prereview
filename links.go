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

// printLinks prints the READY line, then the ALT lines: the stdout contract.
func printLinks(r runningRecord) {
	fmt.Printf("READY %s\n", r.Ready)
	for _, a := range r.Alt {
		fmt.Printf("ALT %s\n", a)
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

// recordRunning writes rec and returns a func that removes it, if it is still
// this process's (a --replace successor keeps its own). Errors are not fatal:
// the review runs without a record.
func recordRunning(rec runningRecord) (remove func()) {
	dir := runningDir()
	if dir == "" {
		return func() {}
	}
	path := runningPath(dir, rec.Store)
	b, err := json.Marshal(rec)
	if err == nil {
		err = os.MkdirAll(dir, 0o700)
	}
	if err == nil {
		err = library.WriteFileAtomic(path, b, 0o600)
	}
	if err == nil {
		err = os.Chmod(path, 0o600) // WriteFileAtomic keeps an existing file's mode
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "prereview: couldn't record this review's link for `prereview links`:", err)
		return func() {}
	}
	return func() {
		if cur, ok := readRunning(path); ok && cur.PID == rec.PID {
			_ = os.Remove(path)
		}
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
		what := r.Repo
		if r.Target != "" && what == "" {
			what = r.Target
		} else if r.Target != "" {
			what += " + " + r.Target
		}
		fmt.Fprintf(w, "%s  (started %s)\nREADY %s\n", what, r.StartedAt.Local().Format("Jan 2 15:04"), r.Ready)
		for _, a := range r.Alt {
			fmt.Fprintf(w, "ALT %s\n", a)
		}
	}
	return nil
}
