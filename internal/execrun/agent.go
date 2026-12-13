package execrun

import (
	"bytes"
	"context"
	"embed"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"text/template"

	"github.com/livetemplate/handcar/internal/names"
)

// Agent does one stage's work. `prereview exec` runs two ways on the same
// stages: in a session, where the agent that called exec does the work, and
// headless, where exec starts the agent itself.
type Agent interface {
	// Do carries out t. A headless agent returns nil when the work is finished.
	// A session agent prints the task and returns ErrHandedOff at once: the
	// calling agent does the work, then runs `prereview exec next`. Either
	// way, exec then looks at what the agent left on disk.
	Do(ctx context.Context, t Task) error
}

// Task is one stage's work, in words an agent can act on. A session agent
// reads Text and Notes. The rest is for an agent prereview starts itself: it
// has to be told where to work and what it may do, which a session already has.
type Task struct {
	Run   string // the run's id
	Stage Stage
	Text  string   // what to do
	Notes []string // to read first: what was wrong last time, or the reviewer's instructions

	Kind   TaskKind
	Dir    string // the folder to work in: the run's worktree
	RunDir string // the run's folder: the task, the goal, the plan and the reviews' stores
	Output string // TaskDraft: the file the draft is saved to
	Goal   string // TaskGoal: the condition to work towards
	// TaskReview: the review's store, and what to tell an agent for each batch
	// of the reviewer's comments. An empty Batch means comments are not worked
	// during the review.
	Store string
	Batch string
	// Until names a question on the review whose answer ends the task, with
	// the review still open. Empty waits for the review's end.
	Until string
	// TaskLearn: the library folder the learnings go to.
	Library string
	// TaskReview: work to do once, when the review opens, before waiting on
	// it (the last review's quiz). A session agent reads it in Text.
	First string
}

// TaskKind is what a task lets the agent do.
type TaskKind int

const (
	TaskWork   TaskKind = iota // do Text; files may change
	TaskDraft                  // read only; the result is saved to Output
	TaskGoal                   // work until Goal holds, with Text as the instructions
	TaskReview                 // wait for the review at Store to end, working its comments
	// TaskWait is nothing to do but wait: only a session agent is given it.
	TaskWait
	// TaskLearn reads a review's store and proposes learnings. Headless, it can
	// read and run the `prereview learn` commands, nothing else.
	TaskLearn
)

// Command is how to call this prereview, in what an agent or the reviewer is
// told to run. A build under another name sets it, so the commands it prints
// reach it and not an installed release.
var Command = names.Command

// AgentError means an agent prereview started did not finish its task: it
// could not be started, it failed, or it ran into a limit.
type AgentError struct{ Reason string }

func (e *AgentError) Error() string { return e.Reason }

// ErrHandedOff means the task is with the calling agent, and the run waits at
// this stage for `prereview exec next`.
var ErrHandedOff = errors.New("task handed to the calling agent")

// ErrNoAgent is why a run stops at a stage that needs an agent when the call
// has none.
var ErrNoAgent = errors.New("no agent to do this stage")

// StopError ends the call because someone must act before the run can go on:
// the reviewer, or the person who has to start it another way. The run is saved
// where it is. Reason is what to tell them, with the command that continues.
type StopError struct {
	Reason string
	Err    error // why, when a caller needs to tell the stops apart
}

func (e *StopError) Error() string { return e.Reason }
func (e *StopError) Unwrap() error { return e.Err }

// Session hands each task to the agent that called exec, by printing it.
type Session struct{ Out io.Writer }

// Do prints the task in the form the prereview skill teaches an agent to read:
// a DO line naming the stage, the task indented under it, and the command to
// run when it is done.
// outsideRun closes every task a session agent is handed. The run's checks
// happen only when the agent calls exec, so an agent that carries on without
// it does the work unchecked.
const outsideRun = "If that command, or any other exec command, fails or is not found, stop and\n" +
	"tell the user what it printed. Do not go on with this run's work outside it:\n" +
	"prereview checks the work only when you call it."

func (s Session) Do(_ context.Context, t Task) error {
	what := string(t.Stage)
	if t.Kind == TaskLearn {
		what = "learn from the review you approved"
	}
	fmt.Fprintf(s.Out, "DO     %s\n", what)
	body := taskText(t) + "\n\nThen run:  " + Command + " exec next " + t.Run
	if t.Stage == StageBuild || t.Stage == StageCodeReview || t.Stage == StageFix {
		// That call runs the goal's checks, which can take longer than an
		// agent's command tool waits.
		body += "\nRun it as a background command: it runs the goal's checks, which can take\nlonger than your command tool waits. Wait for it to finish, then do what it prints."
	}
	body += "\n\n" + outsideRun
	for _, line := range strings.Split(body, "\n") {
		fmt.Fprintln(s.Out, strings.TrimRight("       "+line, " "))
	}
	return ErrHandedOff
}

// prompts/writing.md is the plain-English rule set the drafts are written to.
// It is adapted from the Simple English skill (github.com/AminBlg/SimpleEnglish,
// MIT), which follows ASD-STE100.
//
//go:embed prompts/*.md
var promptFS embed.FS

// Parsed on first use, not at start-up: every prereview verb loads this
// package, and most never print a task.
var prompts = sync.OnceValue(func() *template.Template {
	return template.Must(template.New("").Option("missingkey=error").ParseFS(promptFS, "prompts/*.md"))
})

// prompt renders prompts/<name>.md with data.
func prompt(name string, data any) string {
	var b bytes.Buffer
	if err := prompts().ExecuteTemplate(&b, name+".md", data); err != nil {
		// The templates and their data are both in this package: a failure is a
		// bug a test catches, not something a caller can handle.
		panic(fmt.Sprintf("execrun: prompt %s: %v", name, err))
	}
	return b.String()
}
