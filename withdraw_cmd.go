package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/livetemplate/handcar/internal/library"
	"github.com/livetemplate/handcar/internal/review"
)

// runWithdraw implements `handcar withdraw [--out <dir>] --reason "…" <id>...`:
// the agent takes back items it added that no longer fit: a suggestion, a quiz
// or one question, a question set, a walkthrough or one step. Each collapses
// to one line with the reason on the reviewer's page and leaves the snapshot.
// `--undo` brings an item back.
//
// Every id is checked before anything is written, so one bad id leaves the
// review as it was.
func runWithdraw(args []string) error {
	fs := flag.NewFlagSet("withdraw", flag.ContinueOnError)
	out := fs.String("out", "", "this review's store: the STORE path printed at launch; defaults to the current directory")
	reason := fs.String("reason", "", "why the item no longer fits, shown to the reviewer on its collapsed line (required)")
	undo := fs.Bool("undo", false, "bring the items back as they were")
	fs.Usage = func() { fmt.Fprint(fs.Output(), withdrawUsage) }
	if err := parseInterspersed(fs, args); err != nil {
		return err
	}
	ids := dedupe(fs.Args())
	if len(ids) == 0 {
		fs.Usage()
		return fmt.Errorf("no id given")
	}
	*reason = strings.TrimSpace(*reason)
	if !*undo && *reason == "" {
		return fmt.Errorf("--reason is required: the reviewer sees it where the item was")
	}
	dir, err := storeDir(*out)
	if err != nil {
		return err
	}
	csvPath := filepath.Join(dir, review.CommentsFileName)
	if *undo {
		return undoWithdraw(csvPath, ids)
	}

	targets := make([]review.WithdrawTarget, len(ids))
	var bad []string
	for i, id := range ids {
		t, ok := review.ResolveWithdrawTarget(csvPath, id)
		switch {
		case ok && t.Refuse != "":
			bad = append(bad, fmt.Sprintf("%s: %s", id, t.Refuse))
		case ok:
			targets[i] = t
		default:
			if kind, _ := review.ResolveTarget(csvPath, id); kind == review.TargetComment {
				bad = append(bad, fmt.Sprintf("%s is the reviewer's comment, not yours: reply to it, or mark it done", id))
			} else {
				bad = append(bad, fmt.Sprintf("%s: no suggestion, quiz, question set or walkthrough of yours has this id (`handcar items` lists them)", id))
			}
		}
	}
	if len(bad) > 0 {
		return fmt.Errorf("nothing withdrawn:\n  %s", strings.Join(bad, "\n  "))
	}

	current := review.LoadWithdrawals(csvPath)
	at := time.Now().UTC().Format(time.RFC3339Nano)
	var lines, replies []any
	for i, id := range ids {
		t := targets[i]
		if w, ok := current[id]; ok && w.Fingerprint == t.Fingerprint {
			fmt.Printf("%s (%s) is already withdrawn\n", id, t.Kind)
			continue
		}
		lines = append(lines, review.Withdrawal{ID: id, Kind: t.Kind, Reason: *reason, Fingerprint: t.Fingerprint, At: at})
		// A set asked in a thread left "Asked: …" there; say it is gone, or the
		// thread still waits on it.
		if t.Kind == review.TargetQuestionSet {
			if f := questionSetFor(csvPath, id); f != "" {
				replies = append(replies, review.ThreadEntry{TargetID: f, Author: review.AuthorAgent,
					Body: "Withdrew the question: " + *reason, At: time.Now().UnixNano()})
			}
		}
		fmt.Printf("withdrew %s (%s)\n", id, t.Kind)
	}
	if err := review.AppendJSONL(review.WithdrawnPath(csvPath), lines...); err != nil {
		return err
	}
	if err := review.AppendJSONL(filepath.Join(dir, review.AgentRepliesFileName), replies...); err != nil {
		return err
	}
	if len(lines) > 0 {
		checkAgentText(os.Stderr, library.ReplyText, replyPieces(*reason))
	}
	return nil
}

// undoWithdraw brings back each id, which must be withdrawn now.
func undoWithdraw(csvPath string, ids []string) error {
	current := review.LoadWithdrawals(csvPath)
	var missing []string
	for _, id := range ids {
		if _, ok := current[id]; !ok {
			missing = append(missing, id)
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("not withdrawn: %s", strings.Join(missing, ", "))
	}
	at := time.Now().UTC().Format(time.RFC3339Nano)
	lines := make([]any, len(ids))
	for i, id := range ids {
		lines[i] = review.Withdrawal{ID: id, Kind: current[id].Kind, Undo: true, At: at}
		fmt.Printf("brought back %s (%s)\n", id, current[id].Kind)
	}
	return review.AppendJSONL(review.WithdrawnPath(csvPath), lines...)
}

// questionSetFor is the thread a question set was asked in, or "".
func questionSetFor(csvPath, id string) string {
	for _, s := range review.LoadQuestionSets(csvPath) {
		if s.ID == id {
			return s.For
		}
	}
	return ""
}

const withdrawUsage = "Usage: handcar withdraw [--out <dir>] --reason \"…\" <id>...\n" +
	"       handcar withdraw [--out <dir>] --undo <id>...\n\n" +
	"  Take back items you added that no longer fit, because the text under them\n" +
	"  changed or the direction did. The reviewer sees each one collapsed to a line\n" +
	"  with your reason, and it leaves your snapshot. Ids, from `handcar items`:\n\n" +
	"    <suggestion>               a suggestion (not one whose edit is applied:\n" +
	"                               restore the text and run `handcar reverted` first)\n" +
	"    <quiz> or <quiz>:<question> a whole quiz, or one question\n" +
	"    <set>                      a question set you asked\n" +
	"    <walkthrough> or <walkthrough>:<step>\n\n" +
	"  Revise an item (re-submit its id) when it still has a job and its text is\n" +
	"  wrong; withdraw it when it has none. Re-submitting a withdrawn id with new\n" +
	"  content brings it back, and --undo brings it back as it was.\n"
