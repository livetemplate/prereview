package execrun

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/livetemplate/prereview/internal/library"
)

// Defaults for one run of an agent prereview starts.
const (
	DefaultBudgetUSD = 5.0
	DefaultTimeLimit = 45 * time.Minute
	// maxBatches is how many batches of comments one review may hand an agent
	// before the run stops for a person.
	maxBatches = 20
)

// Claude does each task by starting Claude Code (`claude -p`) and waiting for
// it. It is the agent of a headless run: no session is open, so every task is
// a new one with only the task's text, never the transcript of the one before.
//
// A draft runs read-only (`--permission-mode plan`), because it is where the
// agent reads a task someone else may have written. Work runs in `auto`.
// `bypassPermissions` is never used.
type Claude struct {
	Bin     string    // the claude binary; "claude" when empty
	Out     io.Writer // progress lines
	Reviews Reviews   // to wait on a review and learn of its comments
	// BudgetUSD and TimeLimit bound each run of the agent; zero means the default.
	BudgetUSD float64
	TimeLimit time.Duration
}

// claudeResult is what `claude -p --output-format json` prints.
type claudeResult struct {
	Result  string  `json:"result"`
	IsError bool    `json:"is_error"`
	Subtype string  `json:"subtype"`
	Turns   int     `json:"num_turns"`
	Cost    float64 `json:"total_cost_usd"`
}

func (c Claude) Do(ctx context.Context, t Task) error {
	if t.Kind == TaskReview {
		return c.review(ctx, t)
	}
	res, err := c.run(ctx, t)
	if err != nil {
		return err
	}
	if t.Kind == TaskDraft {
		// A read-only agent cannot write the file: its answer is the file.
		return library.WriteFileAtomic(t.Output, []byte(unfence(res.Result)+"\n"), 0o600)
	}
	return nil
}

// review waits for the review to end. Each time the reviewer hands over
// comments, it starts an agent to work that batch, then waits again.
func (c Claude) review(ctx context.Context, t Task) error {
	if t.First != "" {
		first := t
		first.Kind, first.Text, first.Notes = TaskWork, t.First, nil
		if _, err := c.run(ctx, first); err != nil {
			// The quiz is checked at the approval, which asks for it again.
			fmt.Fprintf(c.Out, "NOTE   the agent did not finish its first task on the review: %v\n", err)
		}
	}
	since, batches := -1, 0
	for {
		ev, err := c.Reviews.Watch(ctx, t.Store, since)
		if err != nil {
			return err
		}
		since = ev.Seq
		if ev.Ended {
			return nil
		}
		if t.Until != "" {
			if picked, typed, err := c.Reviews.Answer(t.Store, t.Until); err == nil && (len(picked) > 0 || typed != "") {
				return nil
			}
		}
		if ev.Comments == 0 || t.Batch == "" {
			continue
		}
		if batches++; batches > maxBatches {
			return &AgentError{Reason: fmt.Sprintf("the review handed over comments %d times.", maxBatches)}
		}
		fmt.Fprintf(c.Out, "REVIEW %d comment(s) to work\n", ev.Comments)
		batch := t
		batch.Kind, batch.Text, batch.Notes = TaskWork, t.Batch, nil
		if _, err := c.run(ctx, batch); err != nil {
			return err
		}
	}
}

// Args is the command line for task t, after the binary's name. taskFile is
// where a goal run's instructions were written.
func (c Claude) Args(t Task, taskFile string) []string {
	text := taskText(t)
	mode := "auto"
	switch t.Kind {
	case TaskDraft:
		mode = "plan"
		text += "\n\nYou are working read-only and cannot write that file. Reply with the file's full text and nothing else: no introduction, no code fence. prereview saves your reply to it."
	case TaskGoal:
		// The approved goal is the condition; how to work is in the system prompt.
		text = "/goal " + strings.TrimSpace(t.Goal)
	case TaskLearn:
		// Reading, and the learn commands: enforced here, not asked for.
		args := []string{"-p", text, "--permission-mode", "dontAsk", "--output-format", "json",
			"--max-budget-usd", strconv.FormatFloat(c.budget(), 'f', 2, 64),
			"--tools", "Bash,Read,Grep,Glob", "--add-dir", t.Library, "--add-dir", t.Store, "--allowedTools"}
		return append(args, learnTools(t.Store, t.Library)...)
	}
	args := []string{"-p", text, "--permission-mode", mode, "--output-format", "json",
		"--max-budget-usd", strconv.FormatFloat(c.budget(), 'f', 2, 64), "--add-dir", t.RunDir}
	if t.Kind == TaskGoal {
		args = append(args, "--append-system-prompt-file", taskFile)
	}
	return args
}

// taskText is the task as an agent reads it: what to read first, then the task.
func taskText(t Task) string {
	var b strings.Builder
	if len(t.Notes) > 0 {
		b.WriteString("Read this first:\n")
		for _, n := range t.Notes {
			b.WriteString("- " + n + "\n")
		}
		b.WriteString("\n")
	}
	b.WriteString(strings.TrimSpace(t.Text))
	return b.String()
}

// run starts the agent on t and waits for it. What it printed is kept in the
// run's folder.
func (c Claude) run(ctx context.Context, t Task) (claudeResult, error) {
	bin := c.Bin
	if bin == "" {
		bin = "claude"
	}
	limit := c.TimeLimit
	if limit <= 0 {
		limit = DefaultTimeLimit
	}
	taskFile := filepath.Join(t.RunDir, string(t.Stage)+"-task.md")
	if t.Kind == TaskGoal {
		if err := library.WriteFileAtomic(taskFile, []byte(taskText(t)+"\n"), 0o600); err != nil {
			return claudeResult{}, err
		}
	}
	runCtx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	cmd := exec.CommandContext(runCtx, bin, c.Args(t, taskFile)...)
	cmd.Dir = t.Dir
	if t.Kind == TaskLearn {
		cmd.Dir = t.Store // not the code: the store is all it reads
	}
	// The agent is a run of its own, not part of a session exec was called from.
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "CLAUDECODE=") && !strings.HasPrefix(kv, "CLAUDE_CODE_ENTRYPOINT=") {
			cmd.Env = append(cmd.Env, kv)
		}
	}
	var stdout bytes.Buffer
	stderr := &tailWriter{max: checkOutputTail}
	cmd.Stdout, cmd.Stderr = &stdout, stderr
	cmd.WaitDelay = 10 * time.Second

	what, kind := string(t.Stage), map[TaskKind]string{TaskDraft: "read-only", TaskGoal: "goal run", TaskWork: "work"}[t.Kind]
	if t.Kind == TaskLearn {
		// Run between stages: the stage it is named for is not its own.
		what, kind = "learn", "the review's comments"
	}
	fmt.Fprintf(c.Out, "AGENT  %s   started (%s, at most %s and $%.2f)\n", what, kind, limit, c.budget())
	start := time.Now()
	err := cmd.Run()
	_ = library.WriteFileAtomic(filepath.Join(t.RunDir, string(t.Stage)+"-agent.json"), stdout.Bytes(), 0o600)

	switch {
	case ctx.Err() != nil:
		return claudeResult{}, ctx.Err() // interrupted, not a failure of the agent
	case errors.Is(runCtx.Err(), context.DeadlineExceeded):
		return claudeResult{}, &AgentError{Reason: fmt.Sprintf("it reached the time limit of %s.", limit)}
	case errors.Is(err, exec.ErrNotFound), errors.Is(err, os.ErrNotExist):
		return claudeResult{}, &AgentError{Reason: fmt.Sprintf("Claude Code (%s) was not found. Install it, or run in an agent session with --agent.", bin)}
	}
	var res claudeResult
	if jerr := json.Unmarshal(bytes.TrimSpace(stdout.Bytes()), &res); jerr != nil {
		why := strings.TrimSpace(stderr.String())
		if why == "" {
			why = OneLine(stdout.String(), 300)
		}
		return claudeResult{}, &AgentError{Reason: fmt.Sprintf("%s gave no result (%v). %s", bin, err, why)}
	}
	if err != nil || res.IsError {
		why := res.Subtype
		if why == "" || why == "success" {
			why = OneLine(res.Result, 300)
		}
		return res, &AgentError{Reason: fmt.Sprintf("%s ended with an error after %d turn(s): %s.", bin, res.Turns, why)}
	}
	fmt.Fprintf(c.Out, "AGENT  %s   finished in %s: %d turn(s), $%.2f\n", what, time.Since(start).Round(time.Second), res.Turns, res.Cost)
	return res, nil
}

func (c Claude) budget() float64 {
	if c.BudgetUSD > 0 {
		return c.BudgetUSD
	}
	return DefaultBudgetUSD
}

// unfence is s without a code fence around the whole of it, which an agent
// asked for a file's text often adds.
func unfence(s string) string {
	s = strings.TrimSpace(s)
	if !strings.HasPrefix(s, "```") || !strings.HasSuffix(s, "```") {
		return s
	}
	first, rest, ok := strings.Cut(s, "\n")
	if !ok || strings.Contains(strings.TrimPrefix(first, "```"), " ") {
		return s
	}
	return strings.TrimSpace(strings.TrimSuffix(rest, "```"))
}

// OneLine is s on one line, cut to max runes.
func OneLine(s string, max int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > max {
		return string(r[:max-1]) + "…"
	}
	return s
}

// learnTools are all a headless learning task may use: reading the review's
// store and the library, and the `prereview learn` commands its job text
// names. Reading is by path, so the task cannot read a key or a token
// elsewhere and copy it into a lesson. A chained command is denied whole, so
// `learn finish x; rm y` runs nothing.
func learnTools(dirs ...string) []string {
	var out []string
	for _, tool := range []string{"Read", "Grep", "Glob"} {
		for _, d := range dirs {
			// "//" starts an absolute path in a permission rule.
			out = append(out, tool+"(/"+filepath.Clean(d)+"/**)")
		}
	}
	return append(out, "Bash(prereview learn propose:*)", "Bash(prereview learn ask:*)",
		"Bash(prereview learn list:*)", "Bash(prereview learn finish:*)")
}
