package review

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/livetemplate/handcar/internal/library"
)

// Store-layout filenames under .handcar/ that the CLI subcommands resolve.
// Centralised so the server and the read subcommands (events, comments) agree on
// one location — mirroring ProcessedFileName / SuggestionFileName.
const (
	// CommentsFileName is the CSV the review server writes (the on-disk source of
	// truth) and the `handcar comments` reader parses.
	CommentsFileName = library.CommentsFile
	// EventsFileName is the durable, append-only event log written only in
	// --agent mode and reset per launch (openStore); each line is a seq-stamped
	// StreamEvent consumed by `handcar events`.
	EventsFileName = "events.jsonl"
)

// EventsPath returns the event-log path for a store whose CSV lives at csvPath —
// i.e. <csv dir>/events.jsonl, alongside processed.jsonl and llm-status.json.
func EventsPath(csvPath string) string {
	return filepath.Join(filepath.Dir(csvPath), EventsFileName)
}

// EventStream emits the --agent mode JSON event log: one JSON object per
// line, written to both a live channel (stdout, polled by the consuming LLM)
// and an append-only durable mirror (.handcar/events.jsonl, for replay after
// a context reset). It is the single writer of these events — controller
// actions call it under its mutex, so emitted lines are naturally ordered and
// carry a monotonic seq. A nil *EventStream is never emitted to; callers gate
// on agent mode before constructing one.
type EventStream struct {
	mu       sync.Mutex
	seq      int
	out      io.Writer // live channel (os.Stdout in production)
	filePath string    // append-only durable mirror
	ended    bool      // `end` was emitted: nothing may follow it (#228)
}

// LastSeq is the seq of the last event emitted, -1 before the first (or on a
// nil stream). The UI compares it with the reader's cursor to tell whether the
// agent has the reviewer's newest comment (#194).
func (e *EventStream) LastSeq() int {
	if e == nil {
		return -1
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.seq - 1
}

// NewEventStream returns an emitter targeting out (live) and filePath (durable
// mirror). filePath may be "" to disable the durable mirror (tests).
func NewEventStream(out io.Writer, filePath string) *EventStream {
	return &EventStream{out: out, filePath: filePath}
}

// StreamEvent is one line of the event log. Per-event-type fields are
// omitempty so each event carries only what it needs; the leading
// event/seq/ts are always present and, being struct fields, keep their
// declared order (a map would sort them alphabetically).
type StreamEvent struct {
	Event string `json:"event"`
	Seq   int    `json:"seq"`
	Ts    string `json:"ts"`
	Repo  string `json:"repo,omitempty"` // ready
	CSV   string `json:"csv,omitempty"`  // ready
	// Comments is a pointer so a snapshot always serializes the key — `[]` when
	// empty, never absent — while ready/end (nil) omit it. A consumer
	// keying event["comments"] on a snapshot never chokes on a missing field.
	Comments *[]StreamComment `json:"comments,omitempty"` // snapshot
	// Suggestions carries the reviewer's decisions on the LLM's suggested edits
	// (issue #98): the decided, non-outdated suggestions the LLM should act on —
	// apply accepts, rework revises, drop rejects. Same pointer convention as
	// Comments: always present on a snapshot (`[]` when none), absent elsewhere.
	Suggestions *[]StreamDecision `json:"suggestions,omitempty"` // snapshot
	// Paused reports that the reviewer paused the queue (batching): the agent's
	// `watch` will block until resume, which then delivers one coalesced snapshot.
	Paused bool `json:"paused,omitempty"`

	// Quizzes reports the reviewer's comprehension-quiz results (#191) — one row
	// per quiz the agent generated. ADVISORY ONLY: it never gates anything, it
	// tells the agent whether a file was accepted after a comprehension check or
	// without one. Omitted entirely when no quiz exists, so the snapshot shape is
	// unchanged for every review that doesn't use the feature.
	Quizzes []StreamQuiz `json:"quizzes,omitempty"` // ready / snapshot
	// Questions are the agent's question sets the reviewer has answered and the
	// agent has not marked done (actionableQuestions). Omitted when there are
	// none, so a review that never asks keeps the snapshot it had.
	Questions []StreamQuestion `json:"questions,omitempty"` // snapshot
	// Earlier is what the reviewer asked for before a finding was queued: per
	// file with a finding in Comments (StreamComment.Check), the reviewer's own
	// comments on that file that are no longer in Comments, oldest first, each
	// with its thread. A finding is a check's or judge's words, and those
	// comments shaped the text it is about, so the agent needs both to fix one
	// without undoing the other. Omitted when Comments holds no finding.
	Earlier map[string][]StreamComment `json:"earlier,omitempty"` // snapshot
	// SkillUpdated is set on the `ready` event when this launch refreshed the
	// installed handcar skill to match the (possibly self-updated) binary — so
	// the agent's loaded skill is now stale. The agent should re-read the skill
	// from its install path before continuing and tell the user to reload it.
	SkillUpdated bool `json:"skill_updated,omitempty"` // ready
	// WriteWith names, per kind of agent text ("reply", "suggestion", "quiz"),
	// the generated skills to load before writing it. Omitted when there are none.
	WriteWith map[string][]string `json:"write_with,omitempty"` // snapshot

	// files_changed (#213): reviewed files that changed on disk under the agent,
	// the new version's seq (absent when none was recorded), and the attribution —
	// see checkpointVersions.
	Files         []string `json:"files,omitempty"`          // files_changed
	Version       int      `json:"version,omitempty"`        // files_changed
	Cause         string   `json:"cause,omitempty"`          // files_changed: FilesChangedEdit | FilesChangedRollback
	AgentWatching bool     `json:"agent_watching,omitempty"` // files_changed
	// Outdated (files_changed): the agent's items in these files whose text is
	// gone from them, so the agent can re-anchor, revise or withdraw each.
	Outdated []string `json:"outdated,omitempty"`
	// Ranges and HoldEnded come with cause "reviewer_edit" (#304): the lines the
	// reviewer changed while the agent waited, per file, as [from, to].
	Ranges    map[string][][2]int `json:"ranges,omitempty"`
	HoldEnded bool                `json:"hold_ended,omitempty"`
	// Suggest comes with cause "reviewer_edit" while the reviewer still writes
	// (#304 M3): they want suggestions for these ranges. Absent when "Suggest as
	// I write" is off or the queue is paused; the ranges still say what is stale.
	Suggest bool `json:"suggest,omitempty"`

	// Approved is set on `end` when the reviewer chose Approve and end (#278): they
	// approved the reviewed plan or change. A plain End session omits it, so that
	// `end` line is the same as before; the agent then asks the reviewer.
	Approved bool `json:"approved,omitempty"` // end
	// ApprovedFiles says exactly what was approved: each reviewed file's path
	// (relative to REPO) and the SHA-256 of its content when the reviewer chose
	// Approve and end, or ApprovedDeleted for a file the change removed. A consumer that acts on the approval compares it with
	// what it is about to use, so an edit that lands after the approval is not
	// taken as approved. Omitted when the review covers more than
	// MaxApprovedFiles files, and when the reviewer's page was not showing the
	// files as they are on disk (an edit they had not refreshed to see).
	ApprovedFiles map[string]string `json:"approved_files,omitempty"` // end
}

// ApprovedDeleted is the value ApprovedFiles holds for a file the reviewed
// change deleted: there is no content to hash, and the deletion was approved.
const ApprovedDeleted = "deleted"

// MaxApprovedFiles bounds the `end` event: a review of more files than this
// carries no ApprovedFiles.
const MaxApprovedFiles = 500

// files_changed causes (#213).
const (
	FilesChangedEdit     = "edit"     // a settled on-disk edit the agent's own `done` didn't close
	FilesChangedRollback = "rollback" // the reviewer restored a version
	// FilesChangedReviewerEdit: the reviewer edited files in handcar and has
	// now stopped; the agent's turn begins with what they changed.
	FilesChangedReviewerEdit = "reviewer_edit"
	// FilesChangedClash: lines another writer put on disk did not stay, because
	// the reviewer was editing them. Ranges are the lines that now hold the
	// reviewer's text; the writer's own text is on a card for the reviewer.
	FilesChangedClash = "clash"
	// FilesChangedAccept and FilesChangedRevert: handcar itself wrote an
	// accepted suggestion into the file, or restored its original text. The
	// suggestion is applied (or back to undecided); the agent has nothing to
	// apply, and its copy of the file is stale. Ranges are the written lines.
	FilesChangedAccept = "accept"
	FilesChangedRevert = "revert"
)

// CommentList returns the event's comment snapshot, or nil for events that
// carry none (ready / end).
func (e StreamEvent) CommentList() []StreamComment {
	if e.Comments == nil {
		return nil
	}
	return *e.Comments
}

// DecisionList returns the event's suggestion-decision snapshot, or nil for
// events that carry none.
func (e StreamEvent) DecisionList() []StreamDecision {
	if e.Suggestions == nil {
		return nil
	}
	return *e.Suggestions
}

// StreamDecision is the consumer-facing shape of a reviewer's decision on one LLM
// suggestion: the verdict + note joined with the suggestion's content and location,
// so the LLM has everything it needs to act without reading any file itself.
// Emitted only for decided, non-outdated suggestions (see actionableDecisions).
type StreamDecision struct {
	ID           string `json:"id"`
	File         string `json:"file"`
	FromLine     int    `json:"from_line"`
	ToLine       int    `json:"to_line"`
	Side         string `json:"side"`
	Verdict      string `json:"verdict"` // accept | reject | revert (#159 M4.2, wire-only)
	Note         string `json:"note,omitempty"`
	Original     string `json:"original"`
	Proposed     string `json:"proposed"`
	AnchorStatus string `json:"anchor_status"`
	For          string `json:"for,omitempty"`
	// Thread is the #149 conversation on this suggestion (see StreamComment.Thread).
	Thread []StreamReply `json:"thread,omitempty"`
}

// actionableDecisions returns the suggestions the LLM should act on: every
// fingerprint-matched decision (from state.DecisionsBySuggestion) whose suggestion is
// not outdated, PLUS any suggestion the reviewer replied on last (#149 unread), mapped
// to its stream shape with its thread. Outdated is excluded so an accepted edit, once
// the LLM applies it, drops off the next snapshot; a reworked revise drops because its
// fingerprint no longer matches. The consumer dedupes by id, exactly like comments.
func actionableDecisions(suggestions []Suggestion, decided map[string]SuggestionDecision, threadByID map[string][]ThreadEntry, applied map[string]bool) []StreamDecision {
	out := make([]StreamDecision, 0, len(decided))
	for _, sg := range suggestions {
		if sg.Withdrawn != "" {
			continue // the agent took it back: nothing left to apply or answer
		}
		d, isDecided := decided[sg.ID]
		// #159 M4.2: a revert-PENDING suggestion (the reviewer asked to undo an applied
		// accept) must reach the agent EVEN THOUGH it's applied+outdated — that's the
		// whole point. decided is already effective (DecisionsBySuggestion drops
		// revert-complete), so d.Revert here ⟹ still applied ⟹ genuinely pending.
		revertPending := isDecided && d.Revert
		thread := threadByID[sg.ID]
		// #164: a fresh reviewer reply (thread ends with the reviewer) re-surfaces a
		// suggestion the agent already handled (outdated/applied) — the same override the
		// comment path applies — so the follow-up reaches the agent instead of being
		// stranded on disk. revertPending already bypasses the suppression for its own reason.
		unread := hasUnreadReviewerReply(thread)
		if !revertPending && !unread && (sg.AnchorOutdated() || applied[sg.ID]) {
			continue // outdated, or already applied by the agent (#159) → nothing to do
		}
		if !isDecided && !unread {
			continue // undecided and no reviewer reply → nothing for the agent
		}
		verdict := d.Verdict
		if revertPending {
			verdict = verdictRevert // restore Original over the applied Proposed, then `handcar reverted`
		}
		out = append(out, StreamDecision{
			ID:           sg.ID,
			For:          sg.For,
			File:         sg.File,
			FromLine:     sg.FromLine,
			ToLine:       sg.ToLine,
			Side:         sg.Side,
			Verdict:      verdict,
			Note:         d.Note,
			Original:     sg.OriginalText,
			Proposed:     sg.ProposedText,
			AnchorStatus: sg.AnchorStatus,
			Thread:       toStreamThread(thread),
		})
	}
	return out
}

// StreamComment is the consumer-facing shape of a Comment: the CSV fields
// minus the opaque `anchor` fingerprint (the consumer must not parse it) and
// minus `resolved` (a snapshot is pre-filtered to actionable rows).
// Area is a nested object (or null) rather than a JSON-in-a-string blob, so
// the consumer never parses nested JSON.
type StreamComment struct {
	ID           string `json:"id"`
	Kind         string `json:"kind"`
	File         string `json:"file"`
	FromLine     int    `json:"from_line"`
	ToLine       int    `json:"to_line"`
	FromCol      int    `json:"from_col"`
	ToCol        int    `json:"to_col"`
	Side         string `json:"side"`
	Body         string `json:"body"`
	URL          string `json:"url"`
	Area         *Area  `json:"area"`
	CreatedAt    string `json:"created_at"`
	AnchorStatus string `json:"anchor_status"`
	// Text is the exact selected substring for kind=text comments (the phrase
	// the reviewer highlighted). Lets the consuming LLM see WHAT was commented
	// on — essential for rendered-view (Preview) comments, which anchor at
	// line level (no columns) so the phrase is the only sub-line signal.
	Text string `json:"text,omitempty"`
	// Thread is the #149 conversation on this comment: the agent's prior replies
	// and the reviewer's follow-ups, oldest first. Present when non-empty so the
	// agent has the full exchange — and can tell a fresh comment (no thread) from a
	// reviewer reply it must respond to (the last entry's author is "reviewer").
	Thread []StreamReply `json:"thread,omitempty"`
	// Request is set when handcar, not the reviewer, queued this comment: a
	// request to the agent ("extraction" | "judge" | "benchmark" | "quiz") whose
	// body says exactly what to do. Absent on reviewer comments.
	Request string `json:"request,omitempty"`
	// Check is set when this comment is a finding the reviewer queued, not their
	// own words: the ID of the check or judge that made it. The snapshot's
	// Earlier holds the reviewer's comments on its file.
	Check string `json:"check,omitempty"`
	// Source is set on a comment imported from a remote copy of the doc (#209):
	// someone wrote it there, on Quote. A comment whose quote wasn't found in the
	// file is a file comment, and Quote is where to look.
	Source *ImportSource `json:"source,omitempty"`
}

// StreamQuiz is one quiz's outcome as the agent sees it. Taken is false when the
// reviewer has not answered anything yet — distinct from a 0/N score, which means
// they answered and got them all wrong.
type StreamQuiz struct {
	File   string `json:"file"`
	QuizID string `json:"quiz_id"`
	Taken  bool   `json:"taken"`
	Score  int    `json:"score"`
	Total  int    `json:"total"`
	// Answers is each answered question: the option picked and whether it was
	// right, so the agent can see what the reviewer misread.
	Answers []StreamQuizAnswer `json:"answers,omitempty"`
	// Threads carries each question whose thread ends with the reviewer: a reply
	// for the agent to answer (`handcar reply "<quizID>:<questionID>"`).
	Threads []StreamQuizThread `json:"threads,omitempty"`
}

// StreamQuizAnswer is the reviewer's answer to one quiz question.
type StreamQuizAnswer struct {
	Question string `json:"question"`
	Picked   string `json:"picked"`
	Correct  bool   `json:"correct"`
}

// StreamQuizThread is a quiz question's conversation, by question id.
type StreamQuizThread struct {
	Question string        `json:"question"`
	Thread   []StreamReply `json:"thread"`
}

// StreamReply is one consumer-facing thread entry (#149): who said it, what, when.
// At is RFC3339 (not the internal nanoseconds) to match CreatedAt's convention.
type StreamReply struct {
	Author string `json:"author"`
	Body   string `json:"body"`
	At     string `json:"at"`
	// Name is the remote author of a reply imported from a remote copy (#209),
	// whose Author is "reviewer".
	Name string `json:"name,omitempty"`
}

// toStreamThread maps a target's thread entries to the consumer shape; nil when empty.
func toStreamThread(thread []ThreadEntry) []StreamReply {
	if len(thread) == 0 {
		return nil
	}
	out := make([]StreamReply, 0, len(thread))
	for _, e := range thread {
		out = append(out, StreamReply{
			Author: e.Author,
			Body:   e.Body,
			At:     time.Unix(0, e.At).UTC().Format(time.RFC3339),
			Name:   e.Name,
		})
	}
	return out
}

// toStreamComment maps a Comment to its consumer-facing shape. Area is set
// only when the comment actually carries a rectangle (kind=area/region); line
// and file comments serialize as "area":null.
func toStreamComment(c Comment) StreamComment {
	sc := StreamComment{
		ID:           c.ID,
		Kind:         c.Kind,
		File:         c.File,
		FromLine:     c.FromLine,
		ToLine:       c.ToLine,
		FromCol:      c.FromCol,
		ToCol:        c.ToCol,
		Side:         c.Side,
		Body:         c.Body,
		URL:          c.URL,
		CreatedAt:    c.Created.UTC().Format(time.RFC3339),
		AnchorStatus: c.AnchorStatus,
		Request:      c.Request,
		Check:        c.Check,
	}
	if !c.Area.Empty() {
		a := c.Area
		sc.Area = &a
	}
	if c.IsTextLevel() {
		sc.Text = c.Anchor.Snippet
	}
	sc.Source = c.Source
	return sc
}

// actionableComments returns the comments the skill should act on — every
// unresolved, non-outdated comment, mapped to its stream shape. This is the
// payload of a snapshot event: a full snapshot, deduped by id on the consumer
// side, so the human's resolve-clicks naturally prune later rounds.
func actionableComments(comments []Comment, threadByID map[string][]ThreadEntry) []StreamComment {
	out := make([]StreamComment, 0, len(comments))
	for _, c := range comments {
		thread := threadByID[c.ID]
		if !commentActionable(c, thread) {
			continue
		}
		sc := toStreamComment(c)
		sc.Thread = toStreamThread(thread)
		out = append(out, sc)
	}
	return out
}

// earlierComments is the snapshot's Earlier: for each file with a finding in
// actionable, the reviewer's own comments on that file that the snapshot no
// longer carries. Drafts, findings and requests are left out: none of them is
// something the reviewer asked for in their own words.
func earlierComments(comments []Comment, actionable []StreamComment, threadByID map[string][]ThreadEntry) map[string][]StreamComment {
	files, sent := map[string]bool{}, map[string]bool{}
	for _, sc := range actionable {
		sent[sc.ID] = true
		if sc.Check != "" {
			files[sc.File] = true
		}
	}
	if len(files) == 0 {
		return nil
	}
	var out map[string][]StreamComment
	for _, c := range comments {
		if !files[c.File] || sent[c.ID] || c.Draft || c.Check != "" || c.Request != "" {
			continue
		}
		sc := toStreamComment(c)
		sc.Thread = toStreamThread(threadByID[c.ID])
		if out == nil {
			out = map[string][]StreamComment{}
		}
		out[c.File] = append(out[c.File], sc)
	}
	return out
}

// commentActionable is THE rule for whether the snapshot hands a comment to the agent
// — shared with the stall count (outstandingAgentWork), so the two can't drift (#205).
func commentActionable(c Comment, thread []ThreadEntry) bool {
	// Drafts (#119) are the reviewer's not-yet-enqueued notes — kept out of the
	// actionable snapshot until enqueued. A draft was never handed to the agent, so
	// it can't carry a thread; the reply override below never re-admits one.
	if c.Draft {
		return false
	}
	// #149/#164 unread model, via threadActionable: a comment is actionable when it is
	// fresh-and-not-settled, or its thread ends with the reviewer. A reviewer reply
	// overrides every settled state — so a follow-up on a comment the agent edited
	// (→ outdated) or already marked done reaches the agent instead of being stranded
	// on disk, while an agent-last (or untouched-settled) comment drops.
	//
	// Processed is part of "settled" (#203). Without it, `handcar done` was not a
	// terminator: a done comment with no thread reads as fresh-and-unsettled, so every
	// later snapshot re-handed the agent work it had already finished. On a growing
	// queue the agent re-chewed the front of the backlog and never reached the tail —
	// which is what "handcar stops making progress" looked like from the outside.
	// SKILL.md has always documented the opposite ("the snapshot only carries items
	// that need you"); the term was simply missing from the expression.
	return threadActionable(c.Resolved || c.AnchorOutdated() || c.Processed, c.Resolved, thread)
}

// emit stamps ev with the next seq + the given timestamp and writes it as one
// JSON line to both sinks. ts is passed in (not read from the clock) so tests
// are deterministic. The durable mirror is appended FIRST (#215): it is what
// `handcar watch` reads, so it must never depend on the live channel — a live
// write that blocks or fails used to stop events.jsonl growing for good. In
// production the live writer is a LossyWriter, which never blocks or errors; an
// error from any other writer is returned, but only after the durable append.
func (e *EventStream) emit(ev StreamEvent, ts time.Time) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	// `end` is the consumer's only stop signal, so it must be the last line. Checked here,
	// under the writer's own lock, because an emit already in flight when the session ends
	// passed every caller-side gate before `end` was written (#228).
	if e.ended {
		return nil
	}
	if ev.Event == "end" {
		e.ended = true
	}

	ev.Seq = e.seq
	e.seq++
	ev.Ts = ts.UTC().Format(time.RFC3339)

	b, err := json.Marshal(ev)
	if err != nil {
		return fmt.Errorf("marshal %s event: %w", ev.Event, err)
	}
	b = append(b, '\n')

	if e.filePath != "" {
		f, err := os.OpenFile(e.filePath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
		if err != nil {
			return fmt.Errorf("open events file: %w", err)
		}
		if _, err := f.Write(b); err != nil {
			f.Close()
			return fmt.Errorf("append %s event: %w", ev.Event, err)
		}
		if err := f.Close(); err != nil {
			return fmt.Errorf("close events file: %w", err)
		}
	}
	if _, err := e.out.Write(b); err != nil {
		return fmt.Errorf("write %s event to stdout: %w", ev.Event, err)
	}
	return nil
}

// EmitReady announces the session is live. Emitted once, after the
// READY/REPO/STORE stdout preamble, so the preamble parse is never interleaved
// with JSON.
func (e *EventStream) EmitReady(repo, csvPath string, paused, skillUpdated bool, ts time.Time) error {
	return e.emit(StreamEvent{Event: "ready", Repo: repo, CSV: csvPath, Paused: paused, SkillUpdated: skillUpdated}, ts)
}

// EmitSnapshot emits a full actionable snapshot — one per queue mutation (or the
// final EndSession flush): the open comments AND the reviewer's decisions on the
// LLM's suggestions.
// Both snapshots are always non-nil slices so their keys are always present
// (`[]` when nothing is actionable). decided is the fingerprint-matched decision
// map (state.DecisionsBySuggestion) — only decided, non-outdated suggestions ship.
// writeWith is the skills per kind of agent text (skills.WriteWith).
func (e *EventStream) EmitSnapshot(comments []Comment, suggestions []Suggestion, decided map[string]SuggestionDecision, threadByID map[string][]ThreadEntry, applied map[string]bool, quizzes []StreamQuiz, questions []StreamQuestion, writeWith map[string][]string, paused bool, ts time.Time) error {
	csnap := actionableComments(comments, threadByID)
	dsnap := actionableDecisions(suggestions, decided, threadByID, applied)
	return e.emit(StreamEvent{Event: "snapshot", Comments: &csnap, Earlier: earlierComments(comments, csnap, threadByID), Suggestions: &dsnap, Quizzes: quizzes, Questions: questions, WriteWith: writeWith, Paused: paused}, ts)
}

// EmitFilesChanged tells the agent that reviewed files changed under it (#213),
// so it re-reads them before its next edit. Not queue work: it carries no
// comments and is emitted even while the queue is paused.
func (e *EventStream) EmitFilesChanged(files []string, version int, cause string, agentWatching bool, outdated []string, ts time.Time) error {
	return e.emit(StreamEvent{Event: "files_changed", Files: files, Version: version, Cause: cause, AgentWatching: agentWatching, Outdated: outdated}, ts)
}

// EmitReviewerEdit tells the agent what the reviewer changed (#304). It goes out
// twice over: each time the reviewer pauses (suggest says whether they want
// suggestions for the ranges), and as the hold ends, before the queue that was
// held (holdEnded). ranges are the lines no earlier event of the hold named.
func (e *EventStream) EmitReviewerEdit(files []string, ranges map[string][][2]int, holdEnded, suggest bool, ts time.Time) error {
	return e.emit(StreamEvent{Event: "files_changed", Files: files, Cause: FilesChangedReviewerEdit, Ranges: ranges, HoldEnded: holdEnded, Suggest: suggest}, ts)
}

// EmitClash tells the agent that lines it (or another writer) wrote were
// replaced by the reviewer's text (#304). Sent at once, hold or not: the
// writer's copy of the file is stale.
func (e *EventStream) EmitClash(file string, ranges [][2]int, ts time.Time) error {
	return e.emit(StreamEvent{Event: "files_changed", Files: []string{file}, Cause: FilesChangedClash, Ranges: map[string][][2]int{file: ranges}}, ts)
}

// EmitDirectWrite tells the agent that handcar wrote lines itself for an
// accepted or reverted suggestion (#304).
func (e *EventStream) EmitDirectWrite(files []string, ranges map[string][][2]int, cause string, ts time.Time) error {
	return e.emit(StreamEvent{Event: "files_changed", Files: files, Cause: cause, Ranges: ranges}, ts)
}

// EmitEnd emits the single terminator — the only event the consumer
// loop should treat as "stop". approved marks Approve and end (#278).
func (e *EventStream) EmitEnd(ts time.Time, approved bool) error {
	return e.emit(StreamEvent{Event: "end", Approved: approved}, ts)
}

// EmitApproved is EmitEnd for Approve and end, with what was approved.
func (e *EventStream) EmitApproved(ts time.Time, files map[string]string) error {
	return e.emit(StreamEvent{Event: "end", Approved: true, ApprovedFiles: files}, ts)
}
