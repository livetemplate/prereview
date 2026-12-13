package execrun

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/livetemplate/prereview/internal/review"
)

// Reviews is the review a stage stops at: opening it, asking on it, and
// reading how it stands. The real one runs a prereview server and reads its
// store; tests use a fake.
type Reviews interface {
	// Open starts a review and returns once it is reachable. It takes over a
	// review already running for the same store, so it is safe to call again.
	Open(ctx context.Context, o OpenRequest) (Review, error)
	// Ask puts a question with options on the review, as `prereview ask` does.
	Ask(store string, set review.QuestionSet) error
	// Settle closes the run's questions in store, for a review that asks
	// none: an earlier opening's question no longer waits.
	Settle(store string) error
	// Answer returns what the reviewer answered question set id with: the
	// option labels they chose, and what they typed instead of choosing. Both
	// are empty when they have not answered it.
	Answer(store, id string) (picked []string, typed string, err error)
	// StepAnswer is the answer to one step of question set id.
	StepAnswer(store, id, step string) (picked []string, typed string, err error)
	// Acknowledge tells the reviewer, on question set id's card, what their
	// answer set in motion, and marks the set handled so the answer is final.
	Acknowledge(ctx context.Context, store, id, body string) error
	// Outcome reports whether the reviewer has ended the review, and how.
	Outcome(store string) (ReviewOutcome, error)
	// Watch waits for the review's next events after seq since (-1 for all
	// since it opened), as `prereview watch` does, and says what they hold.
	Watch(ctx context.Context, store string, since int) (ReviewEvents, error)
}

// ReviewEvents is what a batch of a review's events holds for an agent.
type ReviewEvents struct {
	Seq int // the last event's seq: where the next Watch starts
	// Comments is how many comments and decided suggestions the latest
	// snapshot asks the agent to work.
	Comments int
	Ended    bool // the reviewer ended the review
}

// ReviewOutcome is how a review stands. For an approved review, Files is what
// was approved: each file's path in the review and its content's SHA-256 at the
// moment of approval.
type ReviewOutcome struct {
	State ReviewState
	Files map[string]string
}

// ReviewState is how a review stands.
type ReviewState int

const (
	ReviewOpen            ReviewState = iota
	ReviewEndedUnapproved             // End session
	ReviewApproved                    // the next step's button
)

// OpenRequest says what to review and how.
type OpenRequest struct {
	// Header is shown above the review; nil shows none.
	Header *RunHeader
	Target string // a file, or a folder
	Base   string // the git base to diff a folder against; empty for the default
	// Out is the folder the review's store goes under; empty puts it in the
	// target, as prereview does by default.
	Out  string
	Host string // address to bind on; empty lets prereview choose
	Log  string // file the review's output goes to
	// CopyOf is the folder Target is a copy of, kept in step by exec: edits
	// go there. Empty for a review of the files themselves.
	CopyOf string
	// Also is more questions exec puts on the review when it opens, beside
	// the one its stage asks. Open itself does not read it.
	Also []review.QuestionSet
}

// Review is a running review: the links it printed and its store.
type Review struct {
	Ready string
	Alt   []string
	Store string
}

// Link is the address to give the reviewer: the readable hostname when the
// review printed one.
func (r Review) Link() string {
	if len(r.Alt) > 0 {
		return r.Alt[0]
	}
	return r.Ready
}

// BinReviews runs reviews with a prereview binary.
type BinReviews struct {
	Bin string // the prereview binary: os.Executable() in the CLI
}

// openTimeout is how long a review server may take to print its links.
const openTimeout = 30 * time.Second

func (b BinReviews) Open(ctx context.Context, o OpenRequest) (Review, error) {
	args := []string{"--agent", "--replace"}
	if o.Base != "" {
		args = append(args, "--base", o.Base)
	}
	if o.Out != "" {
		args = append(args, "--out", o.Out)
	}
	if o.Host != "" {
		args = append(args, "--host", o.Host)
	}
	if o.CopyOf != "" {
		args = append(args, "--copy-of", o.CopyOf)
	}
	if o.Header != nil {
		h, err := json.Marshal(o.Header)
		if err != nil {
			return Review{}, err
		}
		args = append(args, "--run-header", string(h))
	}
	args = append(args, o.Target)
	// Its output goes to a file: the links are in it, and a pipe nobody drains
	// would stop the server. The links hold the access token, so it is private.
	log, err := os.OpenFile(o.Log, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return Review{}, err
	}
	defer log.Close()
	// Not CommandContext: the review must outlive this call, which returns as
	// soon as the links are printed.
	cmd := exec.Command(b.Bin, args...)
	cmd.Stdout, cmd.Stderr = log, log
	Detach(cmd)
	if err := cmd.Start(); err != nil {
		return Review{}, fmt.Errorf("start the review: %w", err)
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()

	deadline := time.After(openTimeout)
	for {
		if rv, ok := readLinks(o.Log); ok {
			return rv, nil
		}
		select {
		case err := <-exited:
			return Review{}, fmt.Errorf("the review stopped before it was ready (%v); see %s", err, o.Log)
		case <-deadline:
			_ = cmd.Process.Kill()
			return Review{}, fmt.Errorf("the review was not ready after %s; see %s", openTimeout, o.Log)
		case <-ctx.Done():
			_ = cmd.Process.Kill()
			return Review{}, ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
}

// readLinks reads the READY, ALT and STORE lines a review prints at launch.
// It is ready once STORE, the last of them, is there.
func readLinks(logPath string) (Review, bool) {
	f, err := os.Open(logPath)
	if err != nil {
		return Review{}, false
	}
	defer f.Close()
	var rv Review
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for sc.Scan() {
		key, val, _ := strings.Cut(sc.Text(), " ")
		switch key {
		case "READY":
			rv.Ready = val
		case "ALT":
			rv.Alt = append(rv.Alt, val)
		case "STORE":
			rv.Store = val
		}
	}
	return rv, rv.Ready != "" && rv.Store != ""
}

// Ask validates set as `prereview ask` does and adds it to the store's
// questions, where the running review picks it up.
func (BinReviews) Ask(store string, set review.QuestionSet) error {
	set = review.NormalizeQuestionSet(set)
	if err := review.ValidateQuestionSet(set); err != nil {
		return err
	}
	if err := closeEarlier(store, set.ID); err != nil {
		return err
	}
	return review.AppendJSONL(filepath.Join(store, review.QuestionsFileName), set)
}

func (BinReviews) Settle(store string) error { return closeEarlier(store, "") }

// closeEarlier closes the run's questions in store other than keep. A run asks
// one question at a time. Its earlier ones are settled, whatever their answer:
// close them, so the page shows only the question that waits for the reviewer.
// A question that stands beside the others (besideQuestion: how pull requests
// are written, the ticket's) closes only earlier questions of its own family,
// and none closes it. keep "" closes the run's own questions, none beside.
func closeEarlier(store, keep string) error {
	statusPath := filepath.Join(store, review.QuestionStatusFileName)
	closed, _ := os.ReadFile(statusPath)
	beside := strings.HasPrefix(keep, besideQuestion)
	family := func(id string) string { return id[:max(strings.LastIndex(id, "-"), 0)] }
	var old []any
	for _, q := range review.LoadQuestionSets(filepath.Join(store, review.CommentsFileName)) {
		if strings.HasPrefix(q.ID, besideQuestion) != beside || (beside && family(q.ID) != family(keep)) {
			continue
		}
		if strings.HasPrefix(q.ID, ownQuestion) && q.ID != keep && !bytes.Contains(closed, []byte(`"`+q.ID+`"`)) {
			old = append(old, review.QuestionStatus{SetID: q.ID, Resolved: true, At: time.Now().UnixNano()})
		}
	}
	if len(old) == 0 {
		return nil
	}
	return review.AppendJSONL(statusPath, old...)
}

func (b BinReviews) Answer(store, id string) (picked []string, typed string, err error) {
	return b.StepAnswer(store, id, "")
}

// StepAnswer reads one step's answer; step "" reads every step's.
func (BinReviews) StepAnswer(store, id, step string) (picked []string, typed string, err error) {
	sets, err := review.LoadQuestions(filepath.Join(store, review.CommentsFileName), true)
	if err != nil {
		return nil, "", err
	}
	for _, s := range sets {
		if s.ID != id {
			continue
		}
		for _, a := range s.Answers {
			if step != "" && a.Step != step {
				continue
			}
			picked = append(picked, a.Picked...)
			if a.Other != "" {
				typed = a.Other
			}
		}
	}
	return picked, typed, nil
}

// Acknowledge runs `prereview reply` and `prereview done` on the set.
func (b BinReviews) Acknowledge(ctx context.Context, store, id, body string) error {
	for _, args := range [][]string{{"reply", "--out", store, id, "--body", body}, {"done", "--out", store, id}} {
		if out, err := exec.CommandContext(ctx, b.Bin, args...).CombinedOutput(); err != nil {
			return fmt.Errorf("%s the question: %w: %s", args[0], err, strings.TrimSpace(string(out)))
		}
	}
	return nil
}

// Watch runs `prereview watch`, which also shows the reviewer that an agent
// is connected to the review.
func (b BinReviews) Watch(ctx context.Context, store string, since int) (ReviewEvents, error) {
	cmd := exec.CommandContext(ctx, b.Bin, "watch", "--out", store, "--since", strconv.Itoa(since))
	out, err := cmd.Output()
	if ctx.Err() != nil {
		return ReviewEvents{}, ctx.Err()
	}
	if err != nil {
		return ReviewEvents{}, fmt.Errorf("watch the review: %w", err)
	}
	ev := ReviewEvents{Seq: since}
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		var e review.StreamEvent
		if json.Unmarshal([]byte(line), &e) != nil {
			continue
		}
		ev.Seq = max(ev.Seq, e.Seq)
		switch e.Event {
		case "snapshot":
			ev.Comments = 0
			if e.Comments != nil {
				ev.Comments += len(*e.Comments)
			}
			if e.Suggestions != nil {
				ev.Comments += len(*e.Suggestions)
			}
		case "end":
			ev.Ended = true
		}
	}
	return ev, nil
}

// Outcome reads the last event in the store's log. The last one decides: a
// review that was opened again writes a new `ready` after the old `end`.
func (BinReviews) Outcome(store string) (ReviewOutcome, error) {
	data, err := os.ReadFile(filepath.Join(store, review.EventsFileName))
	if errors.Is(err, os.ErrNotExist) {
		return ReviewOutcome{}, nil
	}
	if err != nil {
		return ReviewOutcome{}, err
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	var ev review.StreamEvent
	// A last line still being written does not parse: not ended yet.
	if json.Unmarshal([]byte(lines[len(lines)-1]), &ev) != nil || ev.Event != "end" {
		return ReviewOutcome{}, nil
	}
	if ev.Approved {
		return ReviewOutcome{State: ReviewApproved, Files: ev.ApprovedFiles}, nil
	}
	return ReviewOutcome{State: ReviewEndedUnapproved}, nil
}
