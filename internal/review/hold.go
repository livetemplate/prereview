package review

import (
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/livetemplate/prereview/gitdiff"
)

// The reviewer and the agent take turns (#304). One state decides both sides:
//
//	turnIdle            anyone may start
//	turnReviewerWrites  the hold: the reviewer edits, and the agent gets no new
//	                    work and no snapshot until the reviewer stops
//	turnAgentWorks      the lock: a batch is out, and the editor is read-only
//	                    until the agent comes back for more or goes quiet
//	turnIdleAfterQuiet  idle, after the lock opened because the agent went
//	                    quiet and not because it came back: a write from it
//	                    then closes the lock again
//
// Every change of the state happens under turnMu, so a first edit and a batch
// handed out at the same moment end in one state, never both.
const (
	turnIdle = iota
	turnReviewerWrites
	turnAgentWorks
	turnIdleAfterQuiet
)

// The turn timings. Vars so tests can shrink them; ApplyAgentTimingEnv reads
// PREREVIEW_EDIT_HOLD and PREREVIEW_AGENT_IDLE.
var (
	// EditHold is how long after the reviewer's last edit the hold lasts.
	EditHold = 60 * time.Second
	// AgentIdle is how long the agent may show no sign of work, with a batch
	// out, before the lock opens by itself.
	AgentIdle = 60 * time.Second
	// ReviewerEditQuiet is how long after the reviewer's last edit the agent is
	// told which lines changed, so it can suggest while they still write (M3).
	// PREREVIEW_REVIEWER_EDIT_QUIET overrides it.
	ReviewerEditQuiet = 5 * time.Second
)

// turnState is the controller's turn-taking state. The zero value is idle.
type turnState struct {
	mu    sync.Mutex
	turn  int
	timer *time.Timer
	// base is each file's content when the hold began, by path in the review:
	// what the agent last knew.
	base map[string][]byte
	// told is each file's content as the agent was last told of it in this
	// hold, at a pause. A file not in it was last told as base. The next event's
	// ranges come from it, so no line is named twice.
	told map[string][]byte
	// quiet fires ReviewerEditQuiet after the reviewer's last edit.
	quiet *time.Timer
	// lockSeq is the stream seq of the batch the lock is for, and lockAt when
	// it went out.
	lockSeq int
	lockAt  time.Time
	// outsideAt is when the reviewer last saved in another editor during this
	// hold; zero when the hold comes from edits in prereview alone.
	outsideAt time.Time
}

// reviewerHasTurn reports whether the reviewer's hold is on.
func (c *PrereviewController) reviewerHasTurn() bool {
	hold, _, _ := c.turnView()
	return hold
}

// agentHasTurn reports whether the editor is locked for the agent's batch.
// (Not state.AgentWorking, which is the agent's own "working" status.)
func (c *PrereviewController) agentHasTurn() bool {
	_, lock, _ := c.turnView()
	return lock
}

// turnView is who has the turn, read under one lock: the hold, the lock, and
// the file header's note while the hold comes from a save in another editor.
func (c *PrereviewController) turnView() (hold, lock bool, outsideNote string) {
	t := &c.turns
	t.mu.Lock()
	defer t.mu.Unlock()
	hold, lock = t.turn == turnReviewerWrites, t.turn == turnAgentWorks
	if hold && !t.outsideAt.IsZero() {
		outsideNote = "Edited in another editor · " + clockMinute(t.outsideAt)
	}
	return hold, lock, outsideNote
}

// beginEdit claims the turn for the reviewer's edit of file (a path in the
// review, at full on disk) and restarts the hold's clock. It reports false when
// the agent has the turn; the edit must then not happen.
func (c *PrereviewController) beginEdit(file, full string) bool {
	return c.holdFor(map[string]func() []byte{file: func() []byte {
		data, _ := os.ReadFile(full) // a missing file is an empty base
		return data
	}}, time.Time{})
}

// holdFor starts or extends the hold for the reviewer's change to files; each
// gives the file's content before the change, read only when the hold has no
// base for it yet. outsideAt is set when the change came from another editor.
// It reports false when the agent has the turn.
func (c *PrereviewController) holdFor(files map[string]func() []byte, outsideAt time.Time) bool {
	t := &c.turns
	t.mu.Lock()
	if t.turn == turnAgentWorks {
		t.mu.Unlock()
		return false
	}
	started := t.turn != turnReviewerWrites
	if started {
		t.turn, t.base, t.told, t.outsideAt = turnReviewerWrites, map[string][]byte{}, map[string][]byte{}, time.Time{}
	}
	for file, before := range files {
		if _, ok := t.base[file]; !ok {
			t.base[file] = before()
		}
	}
	noted := !outsideAt.IsZero() && t.outsideAt.IsZero()
	if !outsideAt.IsZero() {
		t.outsideAt = outsideAt
	}
	if t.timer != nil {
		t.timer.Stop()
	}
	t.timer = time.AfterFunc(EditHold, c.endHold)
	if t.quiet != nil {
		t.quiet.Stop()
	}
	t.quiet = time.AfterFunc(ReviewerEditQuiet, c.reviewerPaused)
	t.mu.Unlock()
	if started || noted {
		c.broadcast("LLMStatusChanged") // the note shows in every tab
	}
	return true
}

// The limits past which one write is not a person writing: a checkout or a
// formatter. Such a write shows live but starts no hold.
const (
	outsideEditMaxFiles = 3
	outsideEditMaxLines = 200
)

// noteOutsideEdit decides whether the change of the reviewed files from prev
// to cur (fingerprints by absolute path) is the reviewer's own, made in another
// editor, and if so starts or extends the hold for it. It is theirs only when
// the agent is known not to be writing: it does not have the turn, and it is
// blocked in `watch` (attached, its presence before the change). With no agent
// in `watch` the writer is unknown: an agent that never runs `watch` edits
// files too, and its edits must not show as the reviewer's. Files this server
// wrote itself in the same poll are left out.
func (c *PrereviewController) noteOutsideEdit(prev, cur map[string]string, attached bool, now time.Time) bool {
	if !attached || len(prev) != len(cur) || c.agentHasTurn() {
		return false
	}
	var changed []string
	c.editMu.Lock()
	for path, fp := range cur {
		if prev[path] != fp && c.ownWrites[path] != fp {
			changed = append(changed, path)
		}
	}
	c.editMu.Unlock()
	if len(changed) == 0 || len(changed) > outsideEditMaxFiles {
		return false
	}
	latest := c.latestVersionSHAs()
	bases := map[string]func() []byte{}
	lines := 0
	for _, full := range changed {
		rel, err := filepath.Rel(c.RepoPath, full)
		if err != nil {
			return false
		}
		file := filepath.ToSlash(rel)
		var before []byte // what the agent last knew of the file
		if sha := latest[file]; sha != "" {
			before, _ = c.Versions.Blob(sha)
		}
		after, _ := os.ReadFile(full)
		for _, r := range changedRanges(file, before, after) {
			lines += r[1] - r[0] + 1
		}
		bases[file] = func() []byte { return before }
	}
	if lines > outsideEditMaxLines || !c.holdFor(bases, now) {
		return false
	}
	c.outsideSeq.Add(1)
	return true
}

// latestVersionSHAs maps each path of the newest recorded version to its blob.
func (c *PrereviewController) latestVersionSHAs() map[string]string {
	if c.Versions == nil {
		return nil
	}
	cps, err := c.Versions.Checkpoints()
	if err != nil {
		return nil
	}
	return latestSHAs(cps)
}

// endHold gives the turn back: the reviewer stopped (the clock ran out, or Done).
// The agent first learns what the reviewer changed, then gets the queue that
// was held, so it can correct its plan before it acts on a comment.
func (c *PrereviewController) endHold() {
	t := &c.turns
	t.mu.Lock()
	if t.turn != turnReviewerWrites {
		t.mu.Unlock()
		return
	}
	base, told := t.base, t.told
	t.turn, t.base, t.told, t.outsideAt = turnIdle, nil, nil, time.Time{}
	for _, timer := range []*time.Timer{t.timer, t.quiet} {
		if timer != nil {
			timer.Stop()
		}
	}
	t.timer, t.quiet = nil, nil
	t.mu.Unlock()

	// Every file the reviewer changed in the hold is listed. The ranges are the
	// lines no pause event named: those are in the agent's log already.
	c.emitReviewerEdit(c.holdChanges(base, told), true, true, false)
	c.scheduleEmit() // the held queue, after the event above
	c.broadcast("LLMStatusChanged")
}

// holdChange is one file of a hold, compared with the disk.
type holdChange struct {
	file  string
	after []byte // the file now
	// untold is the lines that differ from what the agent was last told: told,
	// or base for a file no pause event named.
	untold [][2]int
}

// holdChanges lists the files of a hold that differ from base, sorted. It
// reads and diffs files, so callers run it outside the turn's lock.
func (c *PrereviewController) holdChanges(base, told map[string][]byte) []holdChange {
	var out []holdChange
	for file, before := range base {
		after, _ := os.ReadFile(filepath.Join(c.RepoPath, filepath.FromSlash(file)))
		untold := changedRanges(file, before, after)
		if len(untold) == 0 {
			continue
		}
		if last, ok := told[file]; ok {
			untold = changedRanges(file, last, after)
		}
		out = append(out, holdChange{file: file, after: after, untold: untold})
	}
	slices.SortFunc(out, func(a, b holdChange) int { return strings.Compare(a.file, b.file) })
	return out
}

// emitReviewerEdit sends the reviewer_edit event for changes: every file is
// listed when listAll, else those with untold lines, and the ranges are the
// untold lines. Nothing is sent when no file is listed.
func (c *PrereviewController) emitReviewerEdit(changes []holdChange, listAll, holdEnded, suggest bool) {
	var files []string
	var ranges map[string][][2]int
	for _, ch := range changes {
		if len(ch.untold) > 0 {
			if ranges == nil {
				ranges = map[string][][2]int{}
			}
			ranges[ch.file] = ch.untold
		}
		if listAll || len(ch.untold) > 0 {
			files = append(files, ch.file)
		}
	}
	if len(files) == 0 || !c.mayEmitEvents() {
		return
	}
	if err := c.Emitter.EmitReviewerEdit(files, ranges, holdEnded, suggest, time.Now()); err != nil {
		slog.Warn("emit files_changed", "cause", FilesChangedReviewerEdit, "err", err)
	}
}

// reviewerPaused runs when the reviewer has not edited for ReviewerEditQuiet
// and still holds the turn. The agent is told which lines changed since the
// last such event, and whether the reviewer wants suggestions for them. The
// hold stays: the agent may suggest, and gets no queue. No version is
// recorded here; that comes with EditSettle, as before.
func (c *PrereviewController) reviewerPaused() {
	t := &c.turns
	t.mu.Lock()
	if t.turn != turnReviewerWrites {
		t.mu.Unlock()
		return
	}
	base, told := maps.Clone(t.base), maps.Clone(t.told)
	t.mu.Unlock()

	changes := c.holdChanges(base, told) // file reads and diffs: not under the lock an edit takes

	t.mu.Lock()
	if t.turn != turnReviewerWrites || t.told == nil {
		t.mu.Unlock()
		return // the hold ended meanwhile: its own event covers these lines
	}
	for _, ch := range changes {
		if len(ch.untold) > 0 {
			t.told[ch.file] = ch.after
		}
	}
	t.mu.Unlock()
	c.emitReviewerEdit(changes, false, false, !loadUIPrefs(c.UIPrefsPath).SuggestOff && !c.isPaused())
}

// claimBatch is called with a snapshot about to go out. It reports false when
// the reviewer holds the turn: the snapshot must wait. Otherwise the snapshot
// may go, and when it carries work and an agent is there to take it, the turn
// passes to the agent (locked).
func (c *PrereviewController) claimBatch(hasWork, attached bool, nextSeq int) (send, locked bool) {
	t := &c.turns
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.turn == turnReviewerWrites {
		return false, false
	}
	if hasWork && attached && t.turn != turnAgentWorks {
		t.turn, t.lockSeq, t.lockAt = turnAgentWorks, nextSeq, time.Now()
		return true, true
	}
	return true, false
}

// forceUnlock takes the turn back from the agent because the reviewer asked
// (Unlock). The agent may still be writing the batch it holds; nothing can
// stop that. A line it writes while the reviewer types in it becomes a clash
// card, as for any other writer. It reports whether the lock was on.
func (c *PrereviewController) forceUnlock() bool {
	t := &c.turns
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.turn != turnAgentWorks {
		return false
	}
	t.turn = turnIdle
	return true
}

// tickTurn is the watcher's look at the lock, once per poll, with the agent's
// presence it just read. The lock opens when the agent is back in `watch` past
// the batch, when it says it is done, or when it has shown no sign of work for
// AgentIdle. After such a quiet opening, a write by the agent (foreignWrite)
// closes it again unless the reviewer has started to type. It reports whether
// the state changed.
func (c *PrereviewController) tickTurn(now, lastSignal time.Time, pres AgentPresence, statusDone, foreignWrite bool) bool {
	t := &c.turns
	t.mu.Lock()
	defer t.mu.Unlock()
	switch t.turn {
	case turnAgentWorks:
		back := pres.Attached && pres.deliveredSeq >= t.lockSeq
		last := t.lockAt
		if lastSignal.After(last) {
			last = lastSignal
		}
		switch {
		case back || statusDone:
			t.turn = turnIdle
			return true
		case now.Sub(last) >= AgentIdle:
			t.turn = turnIdleAfterQuiet
			return true
		}
	case turnIdleAfterQuiet:
		if foreignWrite {
			t.turn, t.lockAt = turnAgentWorks, now
			return true
		}
	}
	return false
}

// changedRanges lists the runs of lines in after that are new or changed
// against before, as [from, to] in after's numbering.
func changedRanges(path string, before, after []byte) [][2]int {
	var out [][2]int
	for _, l := range gitdiff.DiffContentsNoHighlight(path, before, after).Lines {
		if l.Kind != "add" {
			continue
		}
		if n := len(out); n > 0 && out[n-1][1] == l.NewNum-1 {
			out[n-1][1] = l.NewNum
		} else {
			out = append(out, [2]int{l.NewNum, l.NewNum})
		}
	}
	return out
}
