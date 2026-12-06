package review

import (
	"encoding/json"
	"log/slog"
	"path/filepath"
	"reflect"
	"strconv"
	"sync"
	"time"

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

// agentAnchorStore is the record, loaded on first use. A change made on the
// typing path is written a moment later (flush), not on each keystroke.
type agentAnchorStore struct {
	mu     sync.Mutex
	loaded bool
	items  map[string]*agentAnchor
	flush  *time.Timer
}

// agentAnchorFlush is how long a change from the reviewer's typing waits
// before it is written. A restart inside it loses nothing that matters: the
// next load finds the item's text again, as it does after any other write.
const agentAnchorFlush = time.Second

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
		st.loaded = true
		if st.items = library.ReadJSON[map[string]*agentAnchor](c.agentAnchorsPath()); st.items == nil {
			st.items = map[string]*agentAnchor{}
		}
	}
	return st
}

// saveAgentAnchorsLocked writes the record. A failure is logged: the items
// then fall back to the agent's numbers after a restart.
func (c *PrereviewController) saveAgentAnchorsLocked(st *agentAnchorStore) {
	if st.flush != nil {
		st.flush.Stop()
		st.flush = nil
	}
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

// saveAgentAnchorsSoonLocked writes the record after agentAnchorFlush, once
// for however many changes land before then.
func (c *PrereviewController) saveAgentAnchorsSoonLocked(st *agentAnchorStore) {
	if st.flush != nil {
		return
	}
	st.flush = time.AfterFunc(agentAnchorFlush, func() {
		st.mu.Lock()
		defer st.mu.Unlock()
		if st.flush != nil {
			c.saveAgentAnchorsLocked(st)
		}
	})
}

// placer places the items of one load. It holds the record's lock from its
// making to done, and writes the record once if anything moved. The diffs it
// needs are loaded once per file.
type placer struct {
	c       *PrereviewController
	state   *PrereviewState
	st      *agentAnchorStore
	lines   map[string][]string // by file and side
	changed bool
}

func (c *PrereviewController) placer(state *PrereviewState) *placer {
	return &placer{c: c, state: state, st: c.lockAgentAnchors(), lines: map[string][]string{}}
}

// sideLines is one side of file's live diff; nil when it cannot be loaded.
func (p *placer) sideLines(file, side string) []string {
	key := file + "\x00" + side
	if lines, ok := p.lines[key]; ok {
		return lines
	}
	var lines []string
	if d := p.state.CurrentDiff; d != nil && d.Path == file && !p.state.ViewingVersion {
		lines = sideContent(d, side)
	} else if d, err := p.c.loadDiffCached(p.c.effectiveBase(p.state), file); err == nil {
		lines = sideContent(d, side)
	}
	p.lines[key] = lines
	return lines
}

// place returns where the item key, which the agent wrote at [from, to] of
// file, is now, and whether its text is gone from the file. The first time,
// and each time the agent has rewritten the item, its text is captured at
// those lines. An item whose text cannot be captured (the file is not in the
// review) keeps the agent's numbers.
func (p *placer) place(key, file, side string, from, to int) (int, int, bool) {
	if side == "" {
		side = "new"
	}
	if from < 1 || to < from {
		return from, to, false
	}
	lines := p.sideLines(file, side)
	if lines == nil {
		return from, to, false
	}
	a := p.st.items[key]
	if a == nil || a.File != file || a.Side != side || a.Src != [2]int{from, to} {
		anchor := captureAnchorLines(lines, from, to)
		if anchor.Empty() {
			return from, to, false
		}
		a = &agentAnchor{File: file, Side: side, Src: [2]int{from, to}, Cur: [2]int{from, to}, Status: anchorOK, Anchor: anchor}
		p.st.items[key], p.changed = a, true
	}
	if relocateLineRange(lines, &a.Cur[0], &a.Cur[1], &a.Status, a.Anchor) {
		p.changed = true
	}
	return a.Cur[0], a.Cur[1], a.lost()
}

// done ends the load.
func (p *placer) done() {
	if p.changed {
		p.c.saveAgentAnchorsLocked(p.st)
	}
	p.st.mu.Unlock()
}

// retrackAgentAnchors follows the reviewer's own edit of file, which turned
// the lines pre into post: each item stays on its lines by their ids, and its
// text is captured again, since the reviewer may have changed it. An item
// whose lines are gone is lost. It reports whether any item of file moved or
// was lost, which is when the cards on screen must be placed again.
func (c *PrereviewController) retrackAgentAnchors(file string, pre, post []BufferLine, diff *gitdiff.FileDiff) bool {
	st := c.lockAgentAnchors()
	defer st.mu.Unlock()
	var now func(int) int
	var lines []string
	moved, dirty := false, false
	for _, a := range st.items {
		if a.File != file || a.Side != "new" || a.lost() {
			continue
		}
		if now == nil { // the first item of this file: most edits meet none
			now, lines = lineMover(pre, post, false), sideContent(diff, "new")
		}
		from, to := now(a.Cur[0]), now(a.Cur[1])
		if from == 0 || to < from {
			a.Status, moved = anchorOutdated, true
			continue
		}
		if cur := [2]int{from, to}; cur != a.Cur {
			a.Cur, moved = cur, true
		}
		if anchor := captureAnchorLines(lines, from, to); !anchor.Empty() && !reflect.DeepEqual(anchor, a.Anchor) {
			a.Anchor, dirty = anchor, true
		}
	}
	if moved || dirty {
		c.saveAgentAnchorsSoonLocked(st)
	}
	return moved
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
				qu.FromLine, qu.ToLine, qu.anchorLost = p.place(quizAnchorKey(q.ID, qu.ID), q.fileOf(*qu), qu.Side, qu.FromLine, qu.EndLine())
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
			s.FromLine, s.ToLine, s.anchorLost = p.place(questionAnchorKey(s.ID), s.File, s.Side, s.FromLine, max(s.ToLine, s.FromLine))
		}
	}
}

// eachLineAnchor calls fn with each line anchor of the walkthrough on show and
// the key of its record.
func eachLineAnchor(e *Explanation, fn func(key string, a *Anchor)) {
	each := func(part string, i int, as []Anchor) {
		for k := range as {
			if a := &as[k]; a.Kind != AnchorKindFile && a.FromLine > 0 {
				fn(walkAnchorKey(e.ID, part, i, k), a)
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

// placeExplanation does the same for the anchors of the walkthrough on show.
func (c *PrereviewController) placeExplanation(state *PrereviewState) {
	e := state.CurrentExplanation()
	if e == nil {
		return
	}
	p := c.placer(state)
	defer p.done()
	eachLineAnchor(e, func(key string, a *Anchor) {
		a.FromLine, a.ToLine, a.anchorLost = p.place(key, a.File, a.Side, a.FromLine, max(a.ToLine, a.FromLine))
	})
}

// restampAgentItems puts the items already in state on the lines the record
// holds for them, after retrackAgentAnchors moved some. Nothing is read from
// disk and nothing is grounded again: an item that was grounded stays so on
// its new lines, and a lost one gets the warning mark.
func (c *PrereviewController) restampAgentItems(state *PrereviewState) {
	st := c.lockAgentAnchors()
	defer st.mu.Unlock()
	stamp := func(key string, from, to *int, lost *bool, status *string) {
		a := st.items[key]
		if a == nil {
			return
		}
		*from, *to, *lost = a.Cur[0], a.Cur[1], a.lost()
		if a.lost() {
			*status = anchorUngrounded
		}
	}
	for qi := range state.Quizzes {
		q := &state.Quizzes[qi]
		for i := range q.Questions {
			qu := &q.Questions[i]
			stamp(quizAnchorKey(q.ID, qu.ID), &qu.FromLine, &qu.ToLine, &qu.anchorLost, &qu.AnchorStatus)
		}
	}
	for i := range state.QuestionSets {
		s := &state.QuestionSets[i]
		stamp(questionAnchorKey(s.ID), &s.FromLine, &s.ToLine, &s.anchorLost, &s.AnchorStatus)
	}
	if e := state.CurrentExplanation(); e != nil {
		eachLineAnchor(e, func(key string, a *Anchor) {
			stamp(key, &a.FromLine, &a.ToLine, &a.anchorLost, &a.Status)
		})
	}
}
