package execrun

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// TimelineFile is a run's history, one entry per line, appended as it happens.
const TimelineFile = "timeline.jsonl"

// Entry is one thing that happened to a run: a stage it reached, or what the
// reviewer's answer did.
type Entry struct {
	At    time.Time `json:"at"`
	Stage Stage     `json:"stage,omitempty"`
	Note  string    `json:"note,omitempty"`
}

// record adds e to run id's history. The history is for showing, never for
// deciding, so a failure to write it stops nothing.
func (s Store) record(id string, e Entry) {
	e.At = time.Now().UTC()
	line, err := json.Marshal(e)
	if err != nil {
		return
	}
	f, err := os.OpenFile(filepath.Join(s.Dir(id), TimelineFile), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.Write(append(line, '\n'))
}

// Timeline is run id's history, oldest first.
func (s Store) Timeline(id string) []Entry {
	data, err := os.ReadFile(filepath.Join(s.Dir(id), TimelineFile))
	if err != nil {
		return nil
	}
	var out []Entry
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		var e Entry
		if json.Unmarshal([]byte(line), &e) == nil && !e.At.IsZero() {
			out = append(out, e)
		}
	}
	return out
}

// Steps are the steps of a run as the reviewer sees them, in order.
var Steps = []struct {
	Name   string
	Stages []Stage
}{
	{"Plan and goal", []Stage{StageInput, StagePlanDraft, StageGoalDraft, StageGoalReview, StagePlanReview}},
	{"Build", []Stage{StageBuild}},
	{"Checks", []Stage{StageCheck}},
	{"Code review", []Stage{StageCodeReview}},
	{"Commit", []Stage{StageCommit}},
	{"Last review", []Stage{StagePushReview}},
	{"Pull request", []Stage{StageWatch, StageFix}},
	{"Merge", []Stage{StageMerge, StageDone}},
}

// StepOf is the index in Steps of the step run r is at. A pause and a goal
// change belong to the step they interrupted.
func StepOf(r *Run) int {
	stage := r.Stage
	switch stage {
	case StagePaused:
		stage = r.PausedAt
	case StageGoalChange:
		stage = r.ChangeFrom
		if stage == StagePaused {
			stage = r.PausedAt
		}
	}
	for i, step := range Steps {
		for _, s := range step.Stages {
			if s == stage {
				return i
			}
		}
	}
	return 0
}

// RunHeader is what a review a run opened says above itself: where the run is,
// what the page is, and what approving does. exec writes it; it is never read
// from a file the agent can edit.
type RunHeader struct {
	Step  string `json:"step"`
	Title string `json:"title"`
	Note  string `json:"note"`
	// Approve names the agent's next step, such as Commit: its button is how
	// the reviewer approves the review. Empty at a pause, where the answer
	// to the question moves the run on.
	Approve string `json:"approve,omitempty"`
}

// nextStepAt is the next step's button at stage s, for a document that
// names it before the run stops there.
func nextStepAt(r *Run, s Stage) string {
	at := *r
	at.Stage = s
	return HeaderFor(&at).Approve
}

// HeaderFor is the header of the review run r is stopping at.
func HeaderFor(r *Run) RunHeader {
	h := RunHeader{Step: "Run " + r.ID + " · step " + strconv.Itoa(StepOf(r)+1) + " of " + strconv.Itoa(len(Steps))}
	switch r.Stage {
	case StageGoalReview:
		h.Title, h.Note, h.Approve = "Review the goal and plan", "Comment on a line to change it.", "Start building"
		if !r.PlanFirst {
			h.Title, h.Approve = "Review the goal", "Accept the goal"
		}
	case StagePlanReview:
		h.Title, h.Note, h.Approve = "Review the plan", "Comment on a line to change it.", "Start building"
	case StageCodeReview:
		h.Title, h.Note, h.Approve = "Review the code", "You see the commits before anything is pushed.", "Commit"
		if r.multi() || !r.M6 {
			// One button cannot answer for each repository, nor for a run
			// from before milestone 6: their commit questions do.
			h.Note = "Answer the commit question first. Nothing is pushed from this page."
		}
	case StagePushReview:
		h.Title, h.Note, h.Approve = "Last review", "Comment to change the commits or the pull request text.", "Push"
	case StageGoalChange:
		h.Title, h.Note, h.Approve = "A change to the goal", "End session keeps the goal you approved.", "Use the new goal"
	case StageMerge:
		h.Title, h.Note, h.Approve = "Merge", "End session leaves the pull request open.", "Merge"
	case StagePaused:
		h.Title, h.Note = "The run is paused", "Answer the question. Your answer moves the run on."
	}
	if r.Name != "" && (r.Stage == StageCodeReview || r.Stage == StageMerge) {
		h.Title += " · " + r.Name
	}
	if r.Stage == StageCodeReview && r.BriefNote != "" {
		h.Note = r.BriefNote + " " + h.Note
	}
	return h
}
