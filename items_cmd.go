package main

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/livetemplate/handcar/internal/names"
	"github.com/livetemplate/handcar/internal/review"
)

// runItems implements `handcar items [--out <dir>] [--json] [--all]`: what the
// agent has out on the review (suggestions, quizzes, question sets, the
// walkthrough), each with its state and whether its text is gone from the
// file. It is what the agent reads to decide what to withdraw.
func runItems(args []string) error {
	fs := flag.NewFlagSet("items", flag.ContinueOnError)
	out := fs.String("out", "", "this review's store: the STORE path printed at launch; defaults to the current directory")
	asJSON := fs.Bool("json", false, "print the items as a JSON array")
	all := fs.Bool("all", false, "include withdrawn items")
	fs.Usage = func() {
		fmt.Fprint(fs.Output(),
			"Usage: handcar items [--out <dir>] [--json] [--all]\n\n"+
				"  List what you have out on the review: suggestions, quizzes and their\n"+
				"  questions, question sets and the walkthrough and its steps. Each has a\n"+
				"  state (open, accepted, rejected, applied, answered, withdrawn) and\n"+
				"  `outdated` when the text it points at is gone from the file. Withdraw\n"+
				"  what no longer fits with `handcar withdraw`.\n")
	}
	if err := parseInterspersed(fs, args); err != nil {
		return err
	}
	dir, err := storeDir(*out)
	if err != nil {
		return err
	}
	csvPath := filepath.Join(dir, review.CommentsFileName)
	items := review.AgentItems(csvPath, storeRepo(dir))
	if !*all {
		items = slices.DeleteFunc(items, func(it review.AgentItem) bool { return it.State == review.ItemWithdrawn })
	}
	if *asJSON {
		if items == nil {
			items = []review.AgentItem{}
		}
		return printAgentJSON(dir, "items", items)
	}
	if len(items) == 0 {
		fmt.Println("no items")
		return nil
	}
	for _, it := range items {
		where := it.File
		if it.FromLine > 0 {
			where = fmt.Sprintf("%s:%d", it.File, it.FromLine)
		}
		state := it.State
		if it.Outdated {
			state += ", outdated"
		}
		fmt.Printf("%s  %s  %s  %s  %s\n", it.ID, it.Kind, where, state, it.Text)
	}
	return nil
}

// storeRepo is the directory a store's reviewed files are under: the repo the
// server announced in its ready event, else the directory holding the store's
// .handcar folder.
func storeRepo(dir string) string {
	if f, err := os.Open(review.EventsPath(filepath.Join(dir, review.CommentsFileName))); err == nil {
		defer f.Close()
		sc := bufio.NewScanner(f)
		sc.Buffer(nil, 1<<20)
		if sc.Scan() {
			var ev struct {
				Event string `json:"event"`
				Repo  string `json:"repo"`
			}
			if json.Unmarshal(sc.Bytes(), &ev) == nil && ev.Event == "ready" && ev.Repo != "" {
				return ev.Repo
			}
		}
	}
	// The last store segment, current or legacy name: its parent is the repo.
	for d := filepath.Clean(dir); d != filepath.Dir(d); d = filepath.Dir(d) {
		if names.IsStoreDir(filepath.Base(d)) {
			return filepath.Dir(d)
		}
	}
	return dir
}
