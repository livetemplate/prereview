package review

import (
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"sync"

	"github.com/livetemplate/prereview/gitdiff"
	"github.com/livetemplate/prereview/internal/library"
)

// Anchors for the agent's line-bound items (#304 M3): quiz questions, the
// walkthrough's step and diagram anchors, and question sets.
//
// The agent writes each of them with bare line numbers, into a file the server
// never rewrites. An edit above such an item would leave it on the wrong line.
// So the server captures, for each item, the text of its lines the first time
// it loads the item, as it does for a comment, and keeps where that text is
// now. The record is a file in the store, so it survives a restart, and it is
// re-read from the item's own numbers only when the agent rewrites the item.

// agentAnchorsFile is the record's name in the review's store.
const agentAnchorsFile = "agent-anchors.json"

// agentAnchor is one item's place. Src is the range the agent wrote; Cur is
// where its text is now.
type agentAnchor struct {
	File   string        `json:"file"`
	Side   string        `json:"side"`
	Src    [2]int        `json:"src"`
	Cur    [2]int        `json:"cur"`
	Status string        `json:"status"`
	Anchor CommentAnchor `json:"anchor"`
}

// lost reports that the item's text is no longer in the file.
func (a *agentAnchor) lost() bool { return a.Status == anchorOutdated }

// agentAnchorStore is the record, loaded on first use.
type agentAnchorStore struct {
	mu     sync.Mutex
	loaded bool
	items  map[string]*agentAnchor
}

// The key of an item's anchor.
func quizAnchorKey(quizID, questionID string) string {
	return "quiz\x00" + quizID + "\x00" + questionID
}
func questionAnchorKey(setID string) string { return "ask\x00" + setID }
func walkAnchorKey(explainID, part string, i, k int) string {
	return "walk\x00" + explainID + "\x00" + part + "\x00" + strconv.Itoa(i) + "\x00" + strconv.Itoa(k)
}

func (c *PrereviewController) agentAnchorsPath() string {
	return filepath.Join(filepath.Dir(c.CSVPath), agentAnchorsFile)
}

// lockAgentAnchors returns the record, locked and loaded.
func (c *PrereviewController) lockAgentAnchors() *agentAnchorStore {
	st := &c.agentAnchors
	st.mu.Lock()
	if !st.loaded {
		st.loaded, st.items = true, map[string]*agentAnchor{}
		if data, err := os.ReadFile(c.agentAnchorsPath()); err == nil {
			if err := json.Unmarshal(data, &st.items); err != nil {
				slog.Warn("read agent anchors", "err", err)
				st.items = map[string]*agentAnchor{}
			}
		}
	}
	return st
}

// saveAgentAnchorsLocked writes the record. A failure is logged: the items
// then fall back to the agent's numbers after a restart.
func (c *PrereviewController) saveAgentAnchorsLocked(st *agentAnchorStore) {
	if c.CSVPath == "" {
		return
	}
	data, err := json.Marshal(st.items)
	if err == nil {
		err = library.WriteFileAtomic(c.agentAnchorsPath(), data, 0o644)
	}
	if err != nil {
		slog.Warn("write agent anchors", "err", err)
	}
}

// agentDiff loads file's live diff for an anchor; nil when it cannot.
func (c *PrereviewController) agentDiff(state *PrereviewState, file string) *gitdiff.FileDiff {
	if d := state.CurrentDiff; d != nil && d.Path == file && !state.ViewingVersion {
		return d
	}
	d, err := c.loadDiffCached(c.effectiveBase(state), file)
	if err != nil {
		return nil
	}
	return d
}

// placer places the items of one load: it holds the record's lock from the
// first item to done, and writes the record once if anything moved.
type placer struct {
	c       *PrereviewController
	state   *PrereviewState
	st      *agentAnchorStore
	changed bool
}

func (c *PrereviewController) placer(state *PrereviewState) *placer {
	return &placer{c: c, state: state}
}

// place returns where the item key, which the agent wrote at [from, to] of
// file, is now. The first time, and each time the agent has rewritten the
// item, its text is captured at those lines. An item whose text cannot be
// captured (the file is not in the review) keeps the agent's numbers.
func (p *placer) place(key, file, side string, from, to int) (int, int) {
	if side == "" {
		side = "new"
	}
	if from < 1 || to < from {
		return from, to
	}
	if p.st == nil {
		p.st = p.c.lockAgentAnchors()
	}
	diff := p.c.agentDiff(p.state, file)
	if diff == nil {
		return from, to
	}
	a := p.st.items[key]
	if a == nil || a.File != file || a.Side != side || a.Src != [2]int{from, to} {
		anchor := captureAnchor(diff, from, to, side)
		if anchor.Empty() {
			return from, to
		}
		a = &agentAnchor{File: file, Side: side, Src: [2]int{from, to}, Cur: [2]int{from, to}, Status: anchorOK, Anchor: anchor}
		p.st.items[key], p.changed = a, true
	}
	if relocateLineRange(sideContent(diff, side), &a.Cur[0], &a.Cur[1], &a.Status, a.Anchor) {
		p.changed = true
	}
	return a.Cur[0], a.Cur[1]
}

// done ends the load.
func (p *placer) done() {
	if p.st == nil {
		return
	}
	if p.changed {
		p.c.saveAgentAnchorsLocked(p.st)
	}
	p.st.mu.Unlock()
}

// agentAnchorLost reports that the item's text is gone from its file: it then
// shows the warning mark of an item whose lines the review does not have.
func (c *PrereviewController) agentAnchorLost(key string) bool {
	st := c.lockAgentAnchors()
	defer st.mu.Unlock()
	a := st.items[key]
	return a != nil && a.lost()
}

// retrackAgentAnchors follows the reviewer's own edit of file, which turned
// the lines pre into post: each item stays on its lines by their ids, and its
// text is captured again, since the reviewer may have changed it. An item
// whose lines are gone is lost. It reports whether any item of file moved.
func (c *PrereviewController) retrackAgentAnchors(file string, pre, post []BufferLine, diff *gitdiff.FileDiff) bool {
	st := c.lockAgentAnchors()
	defer st.mu.Unlock()
	at := make(map[string]int, len(post))
	for i, l := range post {
		at[l.ID] = i + 1
	}
	now := func(line int) int {
		if line < 1 || line > len(pre) {
			return 0
		}
		return at[pre[line-1].ID]
	}
	changed := false
	for _, a := range st.items {
		if a.File != file || a.Side != "new" || a.lost() {
			continue
		}
		was := *a
		from, to := now(a.Cur[0]), now(a.Cur[1])
		if from == 0 || to < from {
			a.Status = anchorOutdated
		} else {
			a.Cur = [2]int{from, to}
			if anchor := captureAnchor(diff, from, to, a.Side); !anchor.Empty() {
				a.Anchor = anchor
			}
		}
		if a.Cur != was.Cur || a.Status != was.Status || a.Anchor.Text != was.Anchor.Text {
			changed = true
		}
	}
	if changed {
		c.saveAgentAnchorsLocked(st)
	}
	return changed
}

// placeQuizzes puts each line-anchored question of the quizzes just loaded
// from disk on the lines its text is on now.
func (c *PrereviewController) placeQuizzes(state *PrereviewState) {
	p := c.placer(state)
	defer p.done()
	for qi := range state.Quizzes {
		q := &state.Quizzes[qi]
		for i := range q.Questions {
			qu := &q.Questions[i]
			if qu.LineAnchored() {
				qu.FromLine, qu.ToLine = p.place(quizAnchorKey(q.ID, qu.ID), q.fileOf(*qu), qu.Side, qu.FromLine, qu.EndLine())
			}
		}
	}
}

// placeQuestions does the same for the question sets just loaded.
func (c *PrereviewController) placeQuestions(state *PrereviewState) {
	p := c.placer(state)
	defer p.done()
	for i := range state.QuestionSets {
		s := &state.QuestionSets[i]
		if s.Kind != AnchorKindFile && s.FromLine > 0 {
			s.FromLine, s.ToLine = p.place(questionAnchorKey(s.ID), s.File, s.Side, s.FromLine, max(s.ToLine, s.FromLine))
		}
	}
}

// placeExplanation does the same for the anchors of the walkthrough on show.
func (c *PrereviewController) placeExplanation(state *PrereviewState) {
	e := state.CurrentExplanation()
	if e == nil {
		return
	}
	p := c.placer(state)
	defer p.done()
	each := func(part string, i int, as []Anchor) {
		for k := range as {
			a := &as[k]
			if a.Kind != AnchorKindFile && a.FromLine > 0 {
				a.FromLine, a.ToLine = p.place(walkAnchorKey(e.ID, part, i, k), a.File, a.Side, a.FromLine, max(a.ToLine, a.FromLine))
			}
		}
	}
	for j := range e.Steps {
		each("step", j, e.Steps[j].Anchors)
	}
	for j := range e.Diagrams {
		each("diagram", j, e.Diagrams[j].Anchors)
	}
}

// replaceAgentItems re-reads the agent's items after the lines of a file
// moved, so each card is on its lines again.
func (c *PrereviewController) replaceAgentItems(state *PrereviewState) {
	files := c.lazyCitable(state)
	if len(state.Quizzes) > 0 {
		c.applyQuizWith(state, files)
	}
	if len(state.QuestionSets) > 0 {
		c.loadQuestions(state)
		c.groundQuestions(state, files)
	}
	if len(state.Explanations) > 0 {
		c.applyExplainWith(state, files)
	}
}
