package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/livetemplate/handcar/gitdiff"
	"github.com/livetemplate/handcar/internal/envname"
	"github.com/livetemplate/handcar/internal/execrun"
	"github.com/livetemplate/handcar/internal/review"
)

// An agent that asks with its options UI (Claude Code's AskUserQuestion) asks
// in its terminal, where a reviewer on the review page cannot see it: the page
// shows the agent still working. `prereview check --ask-hook` is a PreToolUse
// hook on that tool. It asks in both places:
//
//   - A review shows the agent's folder: the question becomes a card on it,
//     and is printed in the terminal with its options. The reviewer answers
//     either one; the agent takes the first answer and closes the other.
//   - An exec run's build works there: the run pauses with the question, which
//     the paused question asks. The terminal shows it and where to answer.
//
// Either way it blocks the tool (exit 2), since its picker could not be closed
// once the question is answered on the page. With neither, or with
// PREREVIEW_ASK=terminal, it does nothing and the picker opens as usual.

// errHookAsked makes `prereview check --ask-hook` exit 2: Claude Code then
// blocks the tool and shows its stderr to the agent and in the terminal.
var errHookAsked = errors.New("the question was put on the page")

// askHookInput is the part of Claude Code's PreToolUse input the hook reads.
type askHookInput struct {
	Cwd       string `json:"cwd"`
	ToolName  string `json:"tool_name"`
	ToolInput struct {
		Questions []struct {
			Question string `json:"question"`
			Header   string `json:"header"`
			Options  []struct {
				Label       string `json:"label"`
				Description string `json:"description"`
			} `json:"options"`
			MultiSelect bool `json:"multiSelect"`
		} `json:"questions"`
	} `json:"tool_input"`
}

// recommendedSuffix is how an agent marks the option it would pick, in the
// options UI that has no field for it.
const recommendedSuffix = " (Recommended)"

// steps is the questions as prereview asks them.
func (in askHookInput) steps() []review.QuestionStep {
	var steps []review.QuestionStep
	for _, q := range in.ToolInput.Questions {
		step := review.QuestionStep{Header: q.Header, Prompt: q.Question, Multi: q.MultiSelect}
		for j, o := range q.Options {
			label, rec := strings.CutSuffix(o.Label, recommendedSuffix)
			if rec && step.Recommended == nil {
				step.Recommended = &j
			}
			step.Options = append(step.Options, review.QuestionOption{Label: label, Detail: o.Description})
		}
		steps = append(steps, step)
	}
	return steps
}

// terminalText is the questions as the terminal shows them: each prompt with
// its numbered options, the recommended one marked.
func terminalText(steps []review.QuestionStep) string {
	var b strings.Builder
	for _, s := range steps {
		b.WriteString("\n  " + s.Prompt + "\n")
		for j, o := range s.Options {
			line := fmt.Sprintf("    %d. %s", j+1, o.Label)
			if s.Recommended != nil && *s.Recommended == j {
				line += " (recommended)"
			}
			if o.Detail != "" {
				line += ": " + o.Detail
			}
			b.WriteString(line + "\n")
		}
	}
	return b.String()
}

// runAskHook implements `prereview check --ask-hook`.
func runAskHook(stdin io.Reader, stderr io.Writer) error {
	if envname.Get("ASK") == "terminal" {
		return nil
	}
	var in askHookInput
	if err := json.NewDecoder(stdin).Decode(&in); err != nil {
		return fmt.Errorf("reading the hook input: %w", err)
	}
	if in.ToolName != "AskUserQuestion" || len(in.ToolInput.Questions) == 0 {
		return nil
	}
	cwd := in.Cwd
	if cwd == "" {
		var err error
		if cwd, err = os.Getwd(); err != nil {
			return err
		}
	}
	steps := in.steps()
	if rec, ok := reviewFor(runningDir(), cwd); ok {
		id, file, err := askOnReview(rec, steps)
		if err != nil {
			return err
		}
		fmt.Fprintf(stderr, "prereview: this question is here and on the review page, as question %s on %s.\n%s\nAnswer it here by typing, or on the page: %s\n\n"+
			"To the agent: do not ask it again. Take whichever answer comes first: the user's reply here, or the set's answers in a snapshot (prereview watch --out %q). "+
			"If the user answers here, close the card: prereview done --out %q %s\n",
			id, file, terminalText(steps), rec.Ready, rec.Store, rec.Store, id)
		return errHookAsked
	}
	if store, err := execRuns(); err == nil {
		if r, ok := buildingRunFor(store, cwd); ok {
			if err := store.RequestAsk(r.ID, steps); err != nil {
				return err
			}
			fmt.Fprintf(stderr, "prereview: run %s pauses on this question, and its page asks it.\n%s\nAnswer it on the run's page.\n\n"+
				"To the agent: stop working on this task now and end it the way it says. The answer comes with your next task.\n",
				r.ID, terminalText(steps))
			return errHookAsked
		}
	}
	return nil
}

// reviewFor is the live review whose folder holds dir, the deepest one when
// several do. Only those records are checked for a live server.
func reviewFor(dir, cwd string) (runningRecord, bool) {
	for _, rec := range reviewCandidates(dir, cwd) {
		if reviewIsLive(rec) {
			return rec, true
		}
	}
	return runningRecord{}, false
}

// reviewCandidates is the recorded reviews whose folder holds cwd, deepest
// first, live or not.
func reviewCandidates(dir, cwd string) []runningRecord {
	entries, _ := os.ReadDir(dir)
	var recs []runningRecord
	for _, e := range entries {
		if rec, ok := readRunning(filepath.Join(dir, e.Name())); ok && rec.Repo != "" && within(rec.Repo, cwd) {
			recs = append(recs, rec)
		}
	}
	sort.Slice(recs, func(i, j int) bool { return len(recs[i].Repo) > len(recs[j].Repo) })
	return recs
}

// buildingRunFor is the exec run whose build or fix is working in dir.
func buildingRunFor(store execrun.Store, dir string) (*execrun.Run, bool) {
	runs, err := store.List()
	if err != nil {
		return nil, false
	}
	for _, r := range runs {
		if (r.Stage == execrun.StageBuild || r.Stage == execrun.StageFix) && within(r.Dir(), dir) {
			return r, true
		}
	}
	return nil, false
}

// askOnReview asks steps on rec's review, as `prereview ask` would, in a card
// on the file the reviewer looked at last, else the first the work changed.
func askOnReview(rec runningRecord, steps []review.QuestionStep) (id, file string, err error) {
	file = lastLooked(rec.Store)
	if file == "" {
		file = firstChanged(rec.Repo)
	}
	if file == "" {
		return "", "", errors.New("the review shows no file to put the question on")
	}
	set, err := normalizeAsk(review.QuestionSet{File: file, Kind: review.QuestionKindFile, Steps: steps})
	if err != nil {
		return "", "", err
	}
	sets := []review.QuestionSet{set}
	revised, err := checkAsk(rec.Store, sets)
	if err != nil {
		return "", "", err
	}
	return set.ID, file, appendAsk(rec.Store, sets, revised)
}

// lastLooked is the file the reviewer looked at most recently in the review
// whose store is store, or "".
func lastLooked(store string) string {
	file, at := "", time.Time{}
	for f, m := range review.LoadFileMarks(filepath.Join(store, review.LastLookFileName)) {
		if m.At.After(at) || (m.At.Equal(at) && f < file) {
			file, at = f, m.At
		}
	}
	return file
}

// firstChanged is the first file the review of repo lists as changed, else its
// first file, or "".
func firstChanged(repo string) string {
	files, err := gitdiff.ListFiles(repo, "HEAD")
	if err != nil {
		files, _ = gitdiff.ListFilesNoGit(repo, "")
	}
	for _, f := range files {
		if f.Status != "" {
			return f.Path
		}
	}
	if len(files) > 0 {
		return files[0].Path
	}
	return ""
}
