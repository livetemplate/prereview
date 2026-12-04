package review

import (
	"log/slog"
	"os"
	"path/filepath"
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
//
// Every change of the state happens under turnMu, so a first edit and a batch
// handed out at the same moment end in one state, never both.
const (
	turnIdle = iota
	turnReviewerWrites
	turnAgentWorks
)

// The turn timings. Vars so tests can shrink them; ApplyAgentTimingEnv reads
// PREREVIEW_EDIT_HOLD and PREREVIEW_AGENT_IDLE.
var (
	// EditHold is how long after the reviewer's last edit the hold lasts.
	EditHold = 60 * time.Second
	// AgentIdle is how long the agent may show no sign of work, with a batch
	// out, before the lock opens by itself.
	AgentIdle = 60 * time.Second
)

// turnState is the controller's turn-taking state. The zero value is idle.
type turnState struct {
	mu    sync.Mutex
	turn  int
	timer *time.Timer
	// base is each file's content when the hold began, by path in the review:
	// what the agent last knew. The ranges it is told at the end come from it.
	base map[string][]byte
	// lockSeq is the stream seq of the batch the lock is for, and lockAt when
	// it went out. idleOpened records that the lock last opened because the
	// agent went quiet, not because it came back: a write from it then closes
	// the lock again.
	lockSeq    int
	lockAt     time.Time
	idleOpened bool
	// outsideAt is when the reviewer last saved in another editor during this
	// hold; zero when the hold comes from edits in prereview alone.
	outsideAt time.Time
}

// Holding reports whether the reviewer's hold is on.
func (c *PrereviewController) Holding() bool {
	c.turns.mu.Lock()
	defer c.turns.mu.Unlock()
	return c.turns.turn == turnReviewerWrites
}

// AgentWorking reports whether the editor is locked for the agent's batch.
func (c *PrereviewController) AgentWorking() bool {
	c.turns.mu.Lock()
	defer c.turns.mu.Unlock()
	return c.turns.turn == turnAgentWorks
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
		t.turn, t.base, t.idleOpened, t.outsideAt = turnReviewerWrites, map[string][]byte{}, false, time.Time{}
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
	t.mu.Unlock()
	if started || noted {
		c.broadcast("LLMStatusChanged") // the note shows in every tab
	}
	return true
}

// outsideEditNote is the file header's note while the hold comes from a save
// in another editor, or "".
func (c *PrereviewController) outsideEditNote() string {
	t := &c.turns
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.turn != turnReviewerWrites || t.outsideAt.IsZero() {
		return ""
	}
	return "Edited in another editor · " + clockMinute(t.outsideAt)
}

// The limits past which one write is not a person writing: a checkout or a
// formatter. Such a write shows live but starts no hold.
const (
	outsideEditMaxFiles = 3
	outsideEditMaxLines = 200
)

// noteOutsideEdit decides whether a change to the reviewed files at changed
// (absolute paths) is the reviewer's own, made in another editor, and if so
// starts or extends the hold for it. It is theirs only when the agent is known
// not to be writing: it does not have the turn, and it is blocked in `watch`
// (attached, its presence before the change). With no agent in `watch` the
// writer is unknown, as before: an agent that never runs `watch` edits files
// too, and its edits must not show as the reviewer's.
func (c *PrereviewController) noteOutsideEdit(changed []string, attached bool, now time.Time) bool {
	if len(changed) == 0 || len(changed) > outsideEditMaxFiles || c.AgentWorking() || !attached {
		return false
	}
	bases := map[string]func() []byte{}
	lines := 0
	for _, full := range changed {
		rel, err := filepath.Rel(c.RepoPath, full)
		if err != nil {
			return false
		}
		file := filepath.ToSlash(rel)
		before := c.lastVersionContent(file)
		after, _ := os.ReadFile(full)
		for _, r := range changedRanges(file, before, after) {
			lines += r[1] - r[0] + 1
		}
		bases[file] = func() []byte { return before }
	}
	if lines > outsideEditMaxLines {
		return false
	}
	if !c.holdFor(bases, now) {
		return false
	}
	c.outsideSeq.Add(1)
	return true
}

// lastVersionContent is file's content in the newest recorded version: what
// the agent last knew of it. Nil when there is none.
func (c *PrereviewController) lastVersionContent(file string) []byte {
	if c.Versions == nil {
		return nil
	}
	cps, err := c.Versions.Checkpoints()
	if err != nil {
		return nil
	}
	sha, ok := latestSHAs(cps)[file]
	if !ok || sha == "" {
		return nil
	}
	data, _ := c.Versions.Blob(sha)
	return data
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
	base := t.base
	t.turn, t.base, t.outsideAt = turnIdle, nil, time.Time{}
	if t.timer != nil {
		t.timer.Stop()
		t.timer = nil
	}
	t.mu.Unlock()

	ranges := map[string][][2]int{}
	var files []string
	for file, before := range base {
		after, _ := os.ReadFile(filepath.Join(c.RepoPath, filepath.FromSlash(file)))
		if r := changedRanges(file, before, after); len(r) > 0 {
			ranges[file] = r
			files = append(files, file)
		}
	}
	if c.Emitter != nil && !c.emitDisabled.Load() && len(files) > 0 {
		if err := c.Emitter.EmitReviewerEdit(files, ranges, time.Now()); err != nil {
			slog.Warn("emit files_changed", "cause", FilesChangedReviewerEdit, "err", err)
		}
	}
	c.scheduleEmit() // the held queue, after the event above
	c.broadcast("LLMStatusChanged")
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
		t.turn, t.lockSeq, t.lockAt, t.idleOpened = turnAgentWorks, nextSeq, time.Now(), false
		return true, true
	}
	return true, false
}

// tickTurn is the watcher's look at the lock, once per poll. The lock opens
// when the agent is back in `watch` past the batch, when it says it is done, or
// when it has shown no sign of work for AgentIdle. After an idle opening, a
// write by the agent (foreignWrite) closes it again unless the reviewer has
// started to type. It reports whether the state changed.
func (c *PrereviewController) tickTurn(now, lastSignal time.Time, statusDone, foreignWrite bool) bool {
	t := &c.turns
	t.mu.Lock()
	defer t.mu.Unlock()
	switch t.turn {
	case turnAgentWorks:
		cur, mtime, err := readAgentCursor(AgentCursorPath(c.CSVPath))
		back := err == nil && cur.Attached(mtime, now) && cur.DeliveredSeq >= t.lockSeq
		last := t.lockAt
		if lastSignal.After(last) {
			last = lastSignal
		}
		idle := now.Sub(last) >= AgentIdle
		if back || statusDone || idle {
			t.turn, t.idleOpened = turnIdle, idle && !back && !statusDone
			return true
		}
	case turnIdle:
		if t.idleOpened && foreignWrite {
			t.turn, t.lockAt, t.idleOpened = turnAgentWorks, now, false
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
