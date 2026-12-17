// Package execrun holds the state of a `handcar exec` run: one prompt or
// issue driven through goal, plan, build and review to an open pull request.
//
// A run is a small state machine. Its state is one JSON file per run, kept in
// the per-user library folder (not in the reviewed repository, and not in a
// review store: a run opens several reviews, and its worktree's store goes when
// the worktree does).
package execrun

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/livetemplate/handcar/internal/flock"
	"github.com/livetemplate/handcar/internal/library"
	"github.com/livetemplate/handcar/internal/review"
)

// Stage is where a run stands. A run's stage names the action that runs next.
type Stage string

const (
	StageInput      Stage = "input"
	StageGoalDraft  Stage = "goal-draft"
	StageGoalReview Stage = "goal-review"
	StagePlanDraft  Stage = "plan-draft"
	StagePlanReview Stage = "plan-review"
	StageBuild      Stage = "build"
	StageCheck      Stage = "check"
	StageCodeReview Stage = "code-review"
	StageCommit     Stage = "commit"
	StagePushReview Stage = "push-review"
	StageWatch      Stage = "watch"
	StageFix        Stage = "fix"
	StageMerge      Stage = "merge"
	StageDone       Stage = "done"
	StageGoalChange Stage = "goal-change"
	StagePaused     Stage = "paused"
	StageAbandoned  Stage = "abandoned"
	// StageDetached: the reviewer or the agent went back to one-off work
	// (`exec detach`). The worktree, the branch and the approvals stay.
	StageDetached Stage = "detached"
)

// Stages lists the working stages in order. Paused and abandoned sit outside
// the order: a run enters them from any stage.
var Stages = []Stage{
	StageInput, StageGoalDraft, StageGoalReview, StagePlanDraft, StagePlanReview,
	StageBuild, StageCheck, StageCodeReview, StageCommit, StagePushReview, StageWatch, StageFix, StageMerge, StageDone,
}

// Review reports whether a run at this stage waits at a review.
func (s Stage) Review() bool {
	return s == StageGoalReview || s == StagePlanReview || s == StageCodeReview || s == StagePushReview || s == StageMerge || s == StageGoalChange || s == StagePaused
}

// Repos is every repository of the run, in merge order.
func (r *Run) Repos() []*RepoState { return append([]*RepoState{&r.RepoState}, r.More...) }

// sentTo is where each watched change is: its pull request, or with no
// host, its branch on the remote.
func (r *Run) sentTo() []string {
	var out []string
	for _, st := range r.Repos() {
		switch {
		case st.PR != "":
			out = append(out, st.PR)
		case r.watched(st):
			out = append(out, st.Branch+" on "+shownAddr(st.PushURL))
		}
	}
	return out
}

// Dir is where the run's work is, and where its checks run: the worktree, or
// the folder that holds the worktrees.
func (r *Run) Dir() string {
	if r.Root != "" {
		return r.Root
	}
	return r.Worktree
}

// Closed reports whether nothing more will run: the run finished or was abandoned.
func (s Stage) Closed() bool {
	return s == StageDone || s == StageAbandoned || s == StageDetached
}

func (s Stage) known() bool {
	return s.Closed() || s == StagePaused || s == StageGoalChange || slices.Contains(Stages, s)
}

// Run is the content of exec.json.
// RepoState is what a run knows of one of its repositories.
type RepoState struct {
	// Name is the repository's folder name; empty for a run of one.
	Name string `json:"name,omitempty"`
	// SendWay is how this repository's change is sent, fixed when its last
	// review is built (send.go), with the repository's key and its origin's
	// address then: sending uses these, and refuses if either moved.
	SendWay    string `json:"send_way,omitempty"`
	SendKey    string `json:"send_key,omitempty"`
	SendRemote string `json:"send_remote,omitempty"`
	// ReleaseCmd and ReleaseCheck are the release and its published check as
	// the merge review showed them, and ReleaseKey the repository's key then:
	// a release runs only these, and refuses if the key moved (release.go).
	ReleaseCmd   string `json:"release_cmd,omitempty"`
	ReleaseCheck string `json:"release_check,omitempty"`
	ReleaseKey   string `json:"release_key,omitempty"`
	Repo         string `json:"repo"`
	Worktree     string `json:"worktree,omitempty"`
	Branch       string `json:"branch,omitempty"`
	// Base is the commit the worktree was cut from. The code review diffs
	// against it, so a commit by the agent cannot empty the diff.
	Base string `json:"base,omitempty"`
	// BaseBranch is the branch the worktree was cut from, by its name on the
	// remote: a base merge fetches it. Runs from before it ask the remote for
	// its default branch.
	BaseBranch string `json:"base_branch,omitempty"`
	// CodeApproved is what the reviewer approved at the code review: the git
	// tree of the work, which holds every file's content and mode and every
	// deletion. It is cleared when the agent works again.
	CodeApproved string `json:"code_approved,omitempty"`
	// Ship is what the reviewer allowed for the approved work at the code
	// review: ShipCommit, ShipPush, or empty for nothing. Nothing is committed
	// without it. With ShipCommit the push is decided later, at the last review.
	Ship string `json:"ship,omitempty"`
	// Committed is the branch's last commit as it stood when the reviewer had
	// allowed a commit. Any other commit on the branch was made unasked.
	Committed string `json:"committed,omitempty"`
	// Unasked counts the times in a row the agent committed unasked.
	Unasked int `json:"unasked,omitempty"`
	// Pushed is the last commit the run pushed, and PushURL where, as the
	// reviewer approved it. Later pushes go only there, and never by force.
	Pushed string `json:"pushed,omitempty"`
	// Reviewed is the last commit the reviewer approved; any after it were
	// pushed for a bot, and the merge page shows them.
	Reviewed string `json:"reviewed,omitempty"`
	PushURL  string `json:"push_url,omitempty"`
	// PRHost is the kept host whose adapter opened PR (forge.go): later
	// calls about it go to that one.
	PRHost string `json:"pr_host,omitempty"`
	// MergeTip is the base commit a merge in progress brings in, fetched from
	// PushURL, and MergeFrom its branch. ReviewBase is the merge git makes of
	// the last push and MergeTip on its own: the reviewer's diffs start there,
	// so they show only what was resolved (basemerge.go).
	MergeTip   string `json:"merge_tip,omitempty"`
	MergeFrom  string `json:"merge_from,omitempty"`
	ReviewBase string `json:"review_base,omitempty"`
	// MergeDeclined is the commit the reviewer chose not to merge yet.
	MergeDeclined string `json:"merge_declined,omitempty"`
	// MergeShown is what the merge page listed as not dealt with yet: the keys
	// of comments and failed checks, and "pending" for checks still running.
	// The reviewer merged knowing them, so only something else stops it.
	MergeShown []string `json:"merge_shown,omitempty"`
	// SentText is the hash of the pull request text as last sent, so a round
	// can say whether it changes.
	SentText string `json:"sent_text,omitempty"`
	// Merged: this repository's pull request is in.
	Merged bool `json:"merged,omitempty"`
	// PR is the pull request the run opened.
	PR string `json:"pr,omitempty"`
}

type Run struct {
	// RepoState is the first repository of the run, or its only one. It is
	// embedded, so a saved run of one repository reads as it always has.
	RepoState
	// More is the run's other repositories, in merge order after the first.
	More []*RepoState `json:"more,omitempty"`
	// Workspace is the folder the run may take repositories from, and Root the
	// run's own folder holding their worktrees; both empty for one repository.
	Workspace string `json:"workspace,omitempty"`
	Root      string `json:"root,omitempty"`
	// At is the repository the code review is on, counted from 0.
	At int `json:"at,omitempty"`
	// Commented is the repository whose pull request a round answers.
	Commented int    `json:"commented,omitempty"`
	ID        string `json:"id"`
	Stage     Stage  `json:"stage"`
	Input     string `json:"input"`
	NoPlan    bool   `json:"no_plan,omitempty"`
	// Adopt is the folder whose work in progress the run took over
	// (`exec --adopt`): a worktree it uses as its own, or a checkout whose
	// uncommitted changes it copies. Empty for a run started from nothing.
	Adopt string `json:"adopt,omitempty"`
	// AdoptedBranch: the run works on a branch it took over with a worktree,
	// not one it made. Its first push is not forced, and the merge's clean-up
	// leaves the branch and the worktree, which were there before the run.
	AdoptedBranch bool `json:"adopted_branch,omitempty"`
	// SeedPlan is the plan file the run started with (`exec --plan`), and
	// SeedApproved the day (YYYY-MM-DD) a handcar review approved it as it is now.
	SeedPlan     string `json:"seed_plan,omitempty"`
	SeedApproved string `json:"seed_approved,omitempty"`
	// PlanFirst runs draft the plan, then the goal, and approve both on one
	// page. A run started before that order existed keeps the old one.
	PlanFirst bool `json:"plan_first,omitempty"`
	// M3 is set when a run is created on a version with milestone 3: it
	// learns at each approval, and is asked about a dev or test stack. A run
	// saved before has none, and is asked nothing new.
	M3 bool `json:"m3,omitempty"`
	// M4 is set when a run is created on a version with milestone 4: its code
	// review carries the decisions brief.
	M4 bool `json:"m4,omitempty"`
	// M5 is set when a run is created on a version with milestone 5: its
	// repositories may have another host, or none.
	M5 bool `json:"m5,omitempty"`
	// Brief is the cards the open code review carries.
	Brief []BriefCard `json:"brief,omitempty"`
	// BriefBack counts, for each card, the answers that sent the work back.
	BriefBack map[string]int `json:"brief_back,omitempty"`
	// BriefFrom names the work and decisions the cards were made from: when
	// the approved work is the same, the cards need no second look.
	BriefFrom string `json:"brief_from,omitempty"`
	// Rules are the house rules of the approved plan, fixed at its approval
	// (houserules.go).
	Rules []HouseRule `json:"rules,omitempty"`
	// SendWords is what the last review's Push button does, by the way
	// each repository's change is sent (sendWords).
	SendWords string `json:"send_words,omitempty"`
	// StackFound is the dev or test stack exec found to offer; Stack the one
	// the reviewer chose, "" for none.
	StackFound string `json:"stack_found,omitempty"`
	Stack      string `json:"stack,omitempty"`
	// CheckRound is the last round of the goal's checks, as exec ran them:
	// the evidence the last review shows. It is kept in the run's state, not
	// in the evidence folder the agent writes to.
	CheckRound []CheckRecord `json:"check_round,omitempty"`
	// QuizNote is why the last review opened again for its quiz, shown in its
	// banner; QuizTries counts the times it opened for a quiz never written.
	QuizNote  string `json:"quiz_note,omitempty"`
	QuizTries int    `json:"quiz_tries,omitempty"`
	// The ticket the task came from, as the run has kept it up to date:
	// how it stood before the run first moved it, the state it last moved it
	// to, the notes it posted, how many comments it had after the last one,
	// the account those notes came from, and what changed that exec did not
	// send (shown on the next review).
	TicketBefore *Ticket  `json:"ticket_before,omitempty"`
	TicketMoved  string   `json:"ticket_moved,omitempty"`
	TicketPosted []string `json:"ticket_posted,omitempty"`
	TicketSeen   int      `json:"ticket_seen,omitempty"`
	TicketMe     string   `json:"ticket_me,omitempty"`
	TicketNote   string   `json:"ticket_note,omitempty"`
	// SentBack names each draft (goal.md, plan.md, pr.md) already sent back
	// once for what the reviewer's checks found. Findings holds what they
	// still find in each, shown on the review.
	SentBack []string            `json:"sent_back,omitempty"`
	Findings map[string][]string `json:"findings,omitempty"`
	// AgentGuards are the plan's promises that rest on the agent alone, shown
	// on its review; PlannedGuards the tests and files the plan says the work
	// adds, looked for once it is built.
	AgentGuards   []string `json:"agent_guards,omitempty"`
	PlannedGuards []string `json:"planned_guards,omitempty"`
	// ToLearn is each approved review still to be learned from, oldest first.
	ToLearn []ToLearn `json:"to_learn,omitempty"`
	// ChangeFrom is the stage a goal change was asked for at.
	ChangeFrom Stage  `json:"change_from,omitempty"`
	Notify     string `json:"notify,omitempty"`
	Host       string `json:"host,omitempty"`
	// CheckLimit is how long one check command may run, as a duration; "0" is
	// no limit, empty the default.
	CheckLimit string `json:"check_limit,omitempty"`
	// MaxRounds is how many rounds of fixes the watch makes before it asks
	// the reviewer, as a number; "0" is no limit, empty the default.
	MaxRounds string `json:"max_rounds,omitempty"`
	// NoOpen keeps the run from opening a review in this machine's browser.
	NoOpen bool `json:"no_open,omitempty"`
	// PausedAt is the stage that paused the run; PausedReason says why. Both
	// are set by Pause and empty unless Stage is paused.
	PausedAt     Stage  `json:"paused_at,omitempty"`
	PausedReason string `json:"paused_reason,omitempty"`
	// PausedNote is what the reviewer reads to answer the pause, in Markdown:
	// the note the agent left for them. The run's page shows it.
	PausedNote string `json:"paused_note,omitempty"`
	// PausedOnPR: the pause asks about the pull request. It is kept for the
	// review the reviewer opens from the page, read on a later call.
	PausedOnPR bool `json:"paused_on_pr,omitempty"`
	// SendCard is what the code review's To be committed and pushed card
	// shows, or "" for a review with no such card: its button is then Commit.
	SendCard string `json:"send_card,omitempty"`
	// PausedRelease: a check on one pull request fails after an earlier one
	// merged, which may need that one released first.
	PausedRelease *ReleasePause `json:"paused_release,omitempty"`
	// PausedFiles is the files the goal protects that had changed when the
	// pause was put to the reviewer, who can allow those changes.
	PausedFiles []string `json:"paused_files,omitempty"`
	// AgentAsk is the questions the agent asked when it paused the run (exec
	// ask). The paused question puts them to the reviewer before its own.
	AgentAsk []review.QuestionStep `json:"agent_ask,omitempty"`
	GoalRuns int                   `json:"goal_runs,omitempty"`
	// Handed is true while a session agent holds the stage's task; `exec next`
	// says it is done. Drive sets it when a task is handed out and clears it
	// when the stage is settled.
	Handed bool `json:"handed,omitempty"`
	// Notes go to the agent with the next task: what was wrong with its last
	// attempt, or what the reviewer told it to do.
	Notes []string `json:"notes,omitempty"`
	// ReviewStore and ReviewLink are the store and the address of the review
	// the run is stopped at, or last was. The link holds the review's access
	// token, which is one reason exec.json is private.
	ReviewStore string `json:"review_store,omitempty"`
	ReviewLink  string `json:"review_link,omitempty"`
	// ShownLink is the address the reviewer is given when it is not the
	// review's own: the run page's.
	ShownLink string `json:"shown_link,omitempty"`
	// AskedQuestion is the id of the question that review was opened with.
	AskedQuestion string `json:"asked_question,omitempty"`
	// GoalHash is the approved goal's hash; a different one later means the goal
	// changed after approval. SkipChecks: the reviewer chose to run no command.
	GoalHash   string `json:"goal_sha256,omitempty"`
	SkipChecks bool   `json:"skip_checks,omitempty"`
	// Locked is the files the approved goal's "Must stay true" part names, with
	// the hash each had at approval. A change to one pauses the run.
	Locked map[string]string `json:"locked_files,omitempty"`
	// PushApproved is the hash of the last review's file as the reviewer
	// approved it: the pull request text and the commits it showed.
	PushApproved string `json:"push_approved,omitempty"`
	// Redos counts how many times in a row the current stage was asked for again.
	Redos int `json:"redos,omitempty"`
	// swapped is the repositories exchanged into the embedded one just now.
	swapped []int
	// held is the run's own repository while a view of the review repository
	// stands in its place (viewing).
	held *RepoState
	// resume is the command that continues the run the way this call runs it.
	resume string
	// NoWatch ends the run at the open pull request.
	NoWatch bool `json:"no_watch,omitempty"`
	// Seen is what was said on the pull request that has been dealt with, and
	// Batch what the fix stage is working on now.
	Seen  []string `json:"seen,omitempty"`
	Batch []string `json:"batch,omitempty"`
	// BotRound: everything in Batch is from a bot or a check, so a fix that
	// passes the rule is pushed without a review.
	BotRound bool `json:"bot_round,omitempty"`
	// Decisions is the size of the decisions file when the fix began.
	Decisions int64 `json:"decisions_size,omitempty"`
	// Rounds counts fixes on the pull request that pushed or asked.
	Rounds int `json:"rounds,omitempty"`
	// SendBacks counts the times in a row the checks failed and the work went
	// back to the agent without the reviewer.
	SendBacks int       `json:"send_backs,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Store is the folder that holds every run, one subfolder per run.
type Store struct{ Root string }

const (
	stateFile        = "exec.json"
	lockFile         = "exec.lock"
	pauseRequestFile = "pause-request"
	askRequestFile   = "ask-request.json"
)

// maxAskSteps is how many questions an agent may ask at once: the paused
// question adds its own step, and a set holds four.
const maxAskSteps = 3

// Dir is run id's folder. It also holds the run's goal.md and plan.md.
func (s Store) Dir(id string) string { return filepath.Join(s.Root, id) }

// ErrNoRun is returned when no run has the given id.
var ErrNoRun = errors.New("no such run")

// Options are what the reviewer chose when starting a run.
type Options struct {
	NoPlan  bool   // skip the plan stages
	Notify  string // webhook to tell at each stop
	Host    string // address the run's reviews bind on; empty lets handcar choose
	NoOpen  bool   // do not open a review in this machine's browser
	NoWatch bool   // end at the open pull request
	// Workspace is the folder to take repositories from, when it holds more than
	// one; empty works on the one repository.
	Workspace string
	// CheckLimit is how long one check command may run; see Run.CheckLimit.
	CheckLimit string
	// MaxRounds is the watch's round limit; see Run.MaxRounds.
	MaxRounds string
	// Adopt and Plan take over work in progress; see Run.Adopt, Run.SeedPlan.
	Adopt string
	Plan  string
}

// Create starts a run at the input stage and writes it.
func (s Store) Create(repo, input string, o Options) (*Run, error) {
	if s.Root == "" {
		return nil, errors.New("no folder to keep runs in")
	}
	if o.Adopt != "" {
		if err := s.CheckAdopt(o.Adopt); err != nil {
			return nil, err
		}
	}
	// The folder holds a webhook address and, later, review links: keep it private.
	if err := os.MkdirAll(s.Root, 0o700); err != nil {
		return nil, err
	}
	for range 20 {
		id, err := newID()
		if err != nil {
			return nil, err
		}
		// Mkdir, not MkdirAll: it fails on an id already taken.
		if err := os.Mkdir(s.Dir(id), 0o700); errors.Is(err, os.ErrExist) {
			continue
		} else if err != nil {
			return nil, err
		}
		now := time.Now().UTC()
		r := &Run{ID: id, Stage: StageInput, RepoState: RepoState{Repo: repo}, Workspace: o.Workspace, Input: input, NoPlan: o.NoPlan, PlanFirst: !o.NoPlan, M3: true, M4: true, M5: true, Notify: o.Notify, Host: o.Host, NoOpen: o.NoOpen, NoWatch: o.NoWatch, CheckLimit: o.CheckLimit, MaxRounds: o.MaxRounds, Adopt: o.Adopt, SeedPlan: o.Plan, CreatedAt: now, UpdatedAt: now}
		return r, s.Save(r)
	}
	return nil, errors.New("could not pick a free run id")
}

func newID() (string, error) {
	var b [2]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return "r-" + hex.EncodeToString(b[:]), nil
}

// SetCheckLimit changes how long run id's checks may take.
func (s Store) SetCheckLimit(id, limit string) error {
	r, unlock, err := s.lockAndLoad(id)
	if err != nil {
		return err
	}
	defer unlock()
	r.CheckLimit = limit
	return s.Save(r)
}

// SetMaxRounds changes how many rounds of fixes run id makes before it asks.
func (s Store) SetMaxRounds(id, limit string) error {
	r, unlock, err := s.lockAndLoad(id)
	if err != nil {
		return err
	}
	defer unlock()
	r.MaxRounds = limit
	return s.Save(r)
}

// Save writes r atomically, so a crash leaves either the old state or the new.
func (s Store) Save(r *Run) error {
	r.UpdatedAt = time.Now().UTC()
	data, err := json.MarshalIndent(r.inOrder(), "", "  ")
	if err != nil {
		return err
	}
	return library.WriteFileAtomic(filepath.Join(s.Dir(r.ID), stateFile), append(data, '\n'), 0o600)
}

// Load reads run id.
func (s Store) Load(id string) (*Run, error) {
	// An id is a folder name; refuse anything that could leave the store.
	if id == "" || id != filepath.Base(id) || id == "." || id == ".." {
		return nil, fmt.Errorf("%w: %q", ErrNoRun, id)
	}
	data, err := os.ReadFile(filepath.Join(s.Dir(id), stateFile))
	if errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("%w: %s", ErrNoRun, id)
	}
	if err != nil {
		return nil, err
	}
	var r Run
	if err := json.Unmarshal(data, &r); err != nil {
		return nil, fmt.Errorf("run %s: %w", id, err)
	}
	if !r.Stage.known() {
		return nil, fmt.Errorf("run %s: unknown stage %q (written by a newer handcar?)", id, r.Stage)
	}
	return &r, nil
}

// List returns every readable run, oldest first. A folder that holds no run
// state, or state this version cannot read, is skipped.
func (s Store) List() ([]*Run, error) {
	entries, err := os.ReadDir(s.Root)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var runs []*Run
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		if r, err := s.Load(e.Name()); err == nil {
			runs = append(runs, r)
		}
	}
	sort.Slice(runs, func(i, j int) bool { return runs[i].CreatedAt.Before(runs[j].CreatedAt) })
	return runs, nil
}

// Abandon closes run id. The branch and the worktree are left for the reviewer
// to inspect; nothing is deleted.
func (s Store) Abandon(id string) (*Run, error) { return s.closeAs(id, StageAbandoned) }

// Detach closes run id as one-off work: the worktree, the branch and the
// approvals stay, for the agent to go on with by hand.
func (s Store) Detach(id string) (*Run, error) { return s.closeAs(id, StageDetached) }

// closeAs closes run id at stage, unless it is closed already.
func (s Store) closeAs(id string, stage Stage) (*Run, error) {
	r, unlock, err := s.lockAndLoad(id)
	if err != nil {
		return nil, err
	}
	defer unlock()
	if r.Stage.Closed() {
		return r, nil
	}
	r.Stage = stage
	r.clearPause()
	return r, s.Save(r)
}

// RequestPause records that the agent doing run id's build cannot go on. The
// build stage reads the request when the agent's work returns, and pauses.
//
// It is a file beside the run's state, written without the run's lock: a
// headless exec holds that lock for as long as its agent works, and the agent
// must still be able to ask.
func (s Store) RequestPause(id, reason string) error {
	if err := s.pausable(id); err != nil {
		return err
	}
	return s.requestPause(id, reason)
}

func (s Store) requestPause(id, reason string) error {
	return library.WriteFileAtomic(filepath.Join(s.Dir(id), pauseRequestFile), []byte(reason), 0o600)
}

// pausable says why run id cannot be paused by its agent now, if it cannot.
func (s Store) pausable(id string) error {
	r, err := s.Load(id)
	if err != nil {
		return err
	}
	if r.Stage != StageBuild && r.Stage != StageFix {
		return fmt.Errorf("run %s is at %s; only the build can be paused this way, or a fix on its pull request", id, r.Stage)
	}
	return nil
}

// RequestAsk records that the agent doing run id's build cannot go on without
// the reviewer's answer to steps: the run pauses when the agent stops, and the
// paused question asks them. Like a pause request, it is written without the
// run's lock.
func (s Store) RequestAsk(id string, steps []review.QuestionStep) error {
	if len(steps) == 0 || len(steps) > maxAskSteps {
		return fmt.Errorf("ask one to %d questions; got %d", maxAskSteps, len(steps))
	}
	for i := range steps {
		steps[i].ID = fmt.Sprintf("agent-%d", i+1)
	}
	// The same rules as any question the reviewer is asked.
	if err := review.ValidateQuestionSet(review.QuestionSet{ID: "agent-ask", File: "goal.md", Kind: review.QuestionKindFile, Steps: steps}); err != nil {
		return err
	}
	data, err := json.Marshal(steps)
	if err != nil {
		return err
	}
	if err := s.pausable(id); err != nil {
		return err
	}
	// The questions first: the pause request is what the build reads, and it
	// must find them beside it.
	if err := library.WriteFileAtomic(filepath.Join(s.Dir(id), askRequestFile), data, 0o600); err != nil {
		return err
	}
	return s.requestPause(id, "The agent asks: "+steps[0].Prompt)
}

// takePauseRequest returns the reason of a pending pause request, and the
// questions the agent asked with it (exec ask), and clears both.
func (s Store) takePauseRequest(id string) (string, []review.QuestionStep) {
	var steps []review.QuestionStep
	askPath := filepath.Join(s.Dir(id), askRequestFile)
	if data, err := os.ReadFile(askPath); err == nil {
		_ = json.Unmarshal(data, &steps)
		_ = os.Remove(askPath)
	}
	path := filepath.Join(s.Dir(id), pauseRequestFile)
	data, err := os.ReadFile(path)
	if err != nil {
		return "", nil
	}
	_ = os.Remove(path)
	return strings.TrimSpace(string(data)), steps
}

// ErrActive is returned when another process is driving the run.
var ErrActive = errors.New("another handcar exec is working on this run")

// lockAndLoad takes the run's lock, then reads it, so the caller sees the
// state no other process can change. It does not wait for the lock: the holder
// can be a run parked at a review for hours.
func (s Store) lockAndLoad(id string) (*Run, func(), error) {
	// Load first: an unknown id must not create a folder for its lock file.
	if _, err := s.Load(id); err != nil {
		return nil, nil, err
	}
	unlock, err := flock.TryLock(filepath.Join(s.Dir(id), lockFile))
	if errors.Is(err, flock.ErrLocked) {
		return nil, nil, fmt.Errorf("%w: %s", ErrActive, id)
	}
	if err != nil {
		return nil, nil, err
	}
	r, err := s.Load(id)
	if err != nil {
		unlock()
		return nil, nil, err
	}
	return r, unlock, nil
}

// clearPause forgets the run's pause: why, where, and what it asked.
func (r *Run) clearPause() {
	r.PausedAt, r.PausedReason, r.PausedNote, r.PausedFiles, r.AgentAsk, r.PausedOnPR, r.PausedRelease = "", "", "", nil, nil, false, nil
}

// pauseAsking pauses the run, which puts the agent's questions to the reviewer.
func (r *Run) pauseAsking(reason string, asked []review.QuestionStep) Stage {
	next := r.Pause(reason)
	r.AgentAsk = asked
	return next
}

// Pause stops the run for the reviewer and returns the stage to move to. An
// action calls it as `return r.Pause("why"), nil`. The paused stage's own
// action then asks the reviewer what to do and names the stage that follows.
func (r *Run) Pause(reason string) Stage {
	from := r.Stage
	r.clearPause()
	r.PausedAt, r.PausedReason = from, reason
	return StagePaused
}

// Action does one stage's work and names the stage that follows. It may run
// again after a crash, so it must be safe to repeat: it checks for its own
// earlier work before redoing it. An action that changes r's other fields
// returns them changed; Drive saves them with the next stage.
type Action func(ctx context.Context, r *Run) (Stage, error)

// Machine drives a run through its stages.
type Machine struct {
	// Out receives what the machine itself says; nil says nothing.
	Out     io.Writer
	Store   Store
	Actions map[Stage]Action
	// OnStage is called once per stage, before its action. Optional.
	OnStage func(r *Run)
	// Resume gives the command that continues a run the way this call runs
	// it. Nil means a plain `exec resume`.
	Resume func(id string) string
	// MaxRedos is how many times in a row a stage may be asked for again before
	// the run stops for a person. Zero is no limit: in a session every redo
	// already returns to the agent, and through it to the person.
	MaxRedos int
}

// ErrNotBuilt is why a run stops at a stage this version has no action for.
// The run stays at that stage and can be resumed later.
var ErrNotBuilt = errors.New("stage not available yet")

// IsRunID reports whether s has the form of a run id.
func IsRunID(s string) bool { return runIDRE.MatchString(s) }

var runIDRE = regexp.MustCompile(`^r-[0-9a-f]+$`)

// Drive runs id from its current stage until it closes or an action fails.
//
// The stage on disk always names the action being run: Drive writes a stage
// before it acts on it. A crash in the middle of an action therefore resumes at
// that action, and a crash between actions resumes at the next one.
func (m Machine) Drive(ctx context.Context, id string) (*Run, error) {
	r, unlock, err := m.Store.lockAndLoad(id)
	if err != nil {
		return nil, err
	}
	defer unlock()
	// For this call only: the caller gets the run as it is saved.
	defer func() { r.resume = "" }()
	r.resume = Command + " exec resume " + r.ID
	if m.Resume != nil {
		r.resume = m.Resume(r.ID)
	}
	for !r.Stage.Closed() {
		if err := ctx.Err(); err != nil {
			return r, err
		}
		act := m.Actions[r.Stage]
		if act == nil {
			return r, &StopError{Err: ErrNotBuilt, Reason: fmt.Sprintf(
				"%s is not available in this version of handcar yet. The run is saved. Continue it later:  %s", r.Stage, r.resume)}
		}
		if m.OnStage != nil {
			m.OnStage(r)
		}
		next, err := act(ctx, r)
		var stop *StopError
		if handed := errors.Is(err, ErrHandedOff); handed || errors.As(err, &stop) {
			// The run waits here for the agent or the reviewer. What the action
			// recorded (the review's store, say) is part of that state.
			r.Handed = r.Handed || handed
			if serr := m.Store.Save(r); serr != nil {
				return r, serr
			}
			return r, err
		}
		var again *LookAgain
		if errors.As(err, &again) {
			// The review opens again, on the work as it is now.
			fmt.Fprintf(m.out(), "REVIEW opens again: %s differs from what the review showed\n", again.File)
			m.Store.record(r.ID, Entry{Note: "The review opened again: " + again.File + " differs from what it showed."})
			next, err = r.Stage, nil
		}
		if err != nil {
			return r, fmt.Errorf("%s: %w", r.Stage, err)
		}
		if !next.known() {
			return r, fmt.Errorf("%s: action named an unknown next stage %q", r.Stage, next)
		}
		if r.Stage == StagePaused && next != StageGoalChange {
			// The reviewer has ruled; the pause is over. A goal change keeps it
			// until the new goal is approved: approved unchanged, it asks again.
			r.clearPause()
		}
		if next == r.Stage {
			r.Redos++
		} else {
			r.Redos = 0
		}
		if next != r.Stage {
			m.Store.record(r.ID, Entry{Stage: next})
		}
		// The task that was handed out is settled: accepted, or to be redone.
		r.Stage, r.Handed = next, false
		stop = nil
		if m.MaxRedos > 0 && r.Redos > m.MaxRedos {
			r.Redos = 0
			stop = &StopError{Reason: fmt.Sprintf("The agent's work at %s was not accepted %d times in a row: %s Continue with `%s`.", r.Stage, m.MaxRedos+1, strings.Join(r.Notes, " "), r.resume)}
		}
		if err := m.Store.Save(r); err != nil {
			return r, err
		}
		if stop != nil {
			return r, stop
		}
	}
	return r, nil
}

func (m Machine) out() io.Writer {
	if m.Out == nil {
		return io.Discard
	}
	return m.Out
}

// ToLearn is an approved review whose comments are still to be learned from.
type ToLearn struct {
	Store string `json:"store"`
	Stage Stage  `json:"stage"`         // the stage the review ended at
	Job   string `json:"job,omitempty"` // the learning job, once claimed
	Tries int    `json:"tries,omitempty"`
	// Handed is set while its task is with a session agent, so the stage's
	// own task is not taken as done when that agent runs `exec next`.
	Handed bool `json:"handed,omitempty"`
}
