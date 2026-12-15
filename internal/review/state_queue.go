package review

// state_queue.go derives the work-queue view (#119) — "what's queued, what was
// picked up, what's done" — from the comment set + the agent's processed markers
// + accepted suggestions (#159) + the llm-status echo. Nothing new is persisted:
// the queue is a pure projection, so it can never drift from the source-of-truth
// files.
//
// Both a comment and a suggestion ride the SAME three-state lifecycle: a comment
// is queued→done via processed.jsonl; an accepted-but-not-yet-applied suggestion
// is "queued" (the agent still has to write the edit) and an applied one is
// "done" (via applied.jsonl). So the toolbar button, counts, and enqueue pulse
// light up for a suggestion accept with no separate machinery.

import (
	"slices"
	"strconv"
	"strings"
)

// Queue states, in lifecycle order. A comment/suggestion is in exactly one.
const (
	queueDraft    = "draft"    // held back — not yet enqueued for the agent
	queueQueued   = "queued"   // enqueued, waiting/remaining (the agent hasn't marked it)
	queueBlocked  = "blocked"  // enqueued, but the anchor is gone — needs re-anchoring
	queueAnswered = "answered" // the agent replied with no edit (#205): the reviewer's move
	queueDone     = "done"     // the agent marked it worked-on (processed.jsonl / applied.jsonl)
)

// Queue item kinds — a queue row is a comment, an accepted suggestion, or a
// question set the reviewer submitted.
const (
	queueKindComment    = "comment"
	queueKindSuggestion = "suggestion"
	queueKindQuestion   = "question"
)

// QueueState classifies a comment for the queue view. A comment leaves the queue ("")
// only when the HUMAN closes it — a resolve. Nothing else removes it.
//
// Case order is load-bearing (#203). Done is checked BEFORE drift, because the agent's
// own edit is usually what invalidates the anchor of the comment it just addressed:
// keying the lifecycle off drift made Done fall back down every time the agent
// succeeded, so it never reached the total. suggestionQueueState below has always
// ordered it this way ("checked FIRST, since an applied suggestion is also
// anchor-outdated"); the comment path had it backwards.
//
// An enqueued, un-done comment whose anchor is gone is "blocked", not "": the agent is
// never handed outdated work, so it will not progress on its own, but it must stay
// visible so the reviewer can re-anchor or resolve it. Returning "" here silently
// deleted the row from every count with no badge and no total to notice it against.
//
// The #164 unread-reply reopen is layered ON TOP of this by reopenIfReplied at the
// state level (this method has no thread access), so a replied-on resolved / blocked /
// done comment counts as "queued" again.
func (c Comment) QueueState() string {
	switch {
	case c.Resolved:
		return ""
	case c.Draft:
		return queueDraft
	case c.Processed:
		return queueDone
	// After done (an edit that was made is the stronger fact), before blocked (the
	// agent has responded, so the next move is the reviewer's either way) (#205).
	case c.Answered:
		return queueAnswered
	case c.AnchorOutdated():
		return queueBlocked
	default:
		return queueQueued
	}
}

// reopenIfReplied overlays the #164 unread-reply signal on a queue lifecycle state: a
// comment or suggestion whose thread ends with the reviewer is pending agent work again,
// so it counts as "queued" whatever its base state (resolved / outdated / done / rejected
// → queued). This keeps the toolbar count and panel in step with the agent's actionable
// snapshot, which re-surfaces the same replied-on items (see actionableComments /
// actionableDecisions). awaiting is HandcarState.AwaitingAgent(); a draft never has a
// thread, so it is never reopened here.
func reopenIfReplied(base, id string, awaiting map[string]bool) string {
	if awaiting[id] {
		return queueQueued
	}
	return base
}

// CommentQueueStates maps each comment id to the state its queue row shows — QueueState
// under the reply-reopen overlay — so a card badge says what the queue panel says (#205:
// a pushed-back answered comment reads queued, not answered). Zero-arg for the framework.
func (s HandcarState) CommentQueueStates() map[string]string {
	awaiting := s.AwaitingAgent()
	out := make(map[string]string, len(s.Comments))
	for _, c := range s.Comments {
		out[c.ID] = reopenIfReplied(c.QueueState(), c.ID, awaiting)
	}
	return out
}

// AgentActedLabels maps each comment the agent worked on or answered, while it is the
// reviewer's turn, to "Worked on" / "Answered" (#248). Region boxes (live page and
// image) draw these acted-on and put the label in the tooltip. It follows
// CommentQueueStates, so resolving or replying drops it. Zero-arg for the framework.
func (s HandcarState) AgentActedLabels() map[string]string {
	out := map[string]string{}
	for id, st := range s.CommentQueueStates() {
		switch st {
		case queueDone:
			out[id] = "Worked on"
		case queueAnswered:
			out[id] = "Answered"
		}
	}
	return out
}

// suggestionQueueState classifies a suggestion for the queue view (#159). An
// applied suggestion is "done" (the edit is on disk — checked FIRST, since an
// applied suggestion is also anchor-outdated); an accepted-but-not-applied one is
// "queued" (the agent still has to write it). Anything else — rejected, revised,
// or undecided — has not entered the queue and returns "". A suggestion is never
// a draft (there's no held-back state for an accept).
func (s HandcarState) suggestionQueueState(sg Suggestion) string {
	if s.Applied[sg.ID] {
		return queueDone
	}
	if sg.Withdrawn != "" {
		return "" // the agent took it back: no pickup is coming
	}
	for _, d := range s.Decisions {
		if d.SuggestionID == sg.ID {
			if d.Verdict == verdictAccept {
				// Accepted, but the text it was written against is gone (#203). AnchorStatus
				// is re-derived from OriginalText on every load, so this happens whenever the
				// file moves on under an accept the agent has not applied yet — and
				// actionableDecisions drops an outdated suggestion, so calling it "queued"
				// would promise a pickup that never comes.
				if sg.AnchorOutdated() {
					return queueBlocked
				}
				return queueQueued
			}
			return "" // reject / revise: not queued
		}
	}
	return "" // undecided
}

// questionQueueState classifies a question set like an accepted suggestion: a
// set the reviewer submitted is the agent's work, queued until the agent marks
// it done. An unsubmitted set is the reviewer's own work, so it is not queued
// (""). A NoWork set is never queued: nobody marks it done, so "queued" would
// read as an agent ignoring the reviewer.
func (s HandcarState) questionQueueState(set QuestionSet) string {
	switch {
	case set.NoWork:
		return ""
	case s.questionResolved(set):
		return "" // closed by the reviewer, like a resolved comment
	case s.QuestionsDone[set.ID]:
		return queueDone
	case questionSetSent(set, s.QuestionAnswers):
		return queueQueued
	}
	return ""
}

// questionRowState is a set's queue state under the reply-reopen overlay: what
// its Queue row and its card's badge say.
func (s HandcarState) questionRowState(set QuestionSet, awaiting map[string]bool) string {
	return reopenIfReplied(s.questionQueueState(set), set.ID, awaiting)
}

// queueQuestionSets is the queue panel's question sets: this file's, or with
// QueueGlobal the whole review's, like queueSuggestions.
func (s HandcarState) queueQuestionSets() []QuestionSet {
	scoped := s.scopedQuestionSets()
	if s.QueueGlobal {
		return scoped
	}
	var out []QuestionSet
	for _, set := range scoped {
		if set.File == s.SelectedFile {
			out = append(out, set)
		}
	}
	return out
}

// queueComments / queueSuggestions are what the QUEUE PANEL shows: by default the work
// that will be — or has been — applied to the file you are looking at (#171). The queue
// answers "what is happening to the document in front of me", which is what it's for in a
// single-file or doc review. QueueGlobal widens it to the whole review, for a many-file
// repo review where the point is draining a backlog across files.
//
// This is a VIEW filter ONLY. The agent's snapshot always carries every actionable item in
// the review (EmitSnapshot feeds off scopedComments / scopedSuggestions), so work queued on
// one file is never stranded because the reviewer was looking at another — or had the
// filter set to This file — when the agent read the queue.
//
// Both go through scoped* first, so an out-of-review file can't leak in through the Global
// door either: "global" means the whole REVIEW, never the whole shared store.
func (s HandcarState) queueComments() []Comment {
	scoped := s.scopedComments()
	if s.QueueGlobal {
		return scoped
	}
	out := make([]Comment, 0, len(scoped))
	for _, c := range scoped {
		if s.inQueueFile(c) {
			out = append(out, c)
		}
	}
	return out
}

// inQueueFile reports whether c belongs to the Queue's "This file" view. A
// live-site annotation (#114) has no file, so it belongs to every file's view
// rather than to none.
func (s HandcarState) inQueueFile(c Comment) bool {
	return c.File == s.SelectedFile || c.IsRegionLevel()
}

func (s HandcarState) queueSuggestions() []Suggestion {
	scoped := s.scopedSuggestions()
	if s.QueueGlobal {
		return scoped
	}
	out := make([]Suggestion, 0, len(scoped))
	for _, sg := range scoped {
		if sg.File == s.SelectedFile {
			out = append(out, sg)
		}
	}
	return out
}

// QueueScopeLabel names what the queue is currently showing — the switch's label, and the
// honest answer to "why is this count different from the one I saw a second ago".
func (s HandcarState) QueueScopeLabel() string {
	if s.QueueGlobal {
		return "All files"
	}
	return "This file"
}

// QueueHiddenCount is how many queue rows the CURRENT filter is hiding — the work that
// exists elsewhere in the review. Zero when Global (nothing is hidden) and zero in a
// single-file review (there is nowhere else). It is what stops the per-file default from
// concealing a backlog: the switch advertises what is behind it.
func (s HandcarState) QueueHiddenCount() int {
	if s.QueueGlobal {
		return 0
	}
	awaiting := s.AwaitingAgent()
	n := 0
	for _, c := range s.scopedComments() {
		if !s.inQueueFile(c) && reopenIfReplied(c.QueueState(), c.ID, awaiting) != "" {
			n++
		}
	}
	for _, sg := range s.scopedSuggestions() {
		if sg.File != s.SelectedFile && reopenIfReplied(s.suggestionQueueState(sg), sg.ID, awaiting) != "" {
			n++
		}
	}
	for _, set := range s.scopedQuestionSets() {
		if set.File != s.SelectedFile && s.questionRowState(set, awaiting) != "" {
			n++
		}
	}
	return n
}

func (s HandcarState) countQueue(state string) int {
	awaiting := s.AwaitingAgent()
	n := 0
	for _, c := range s.queueComments() {
		if reopenIfReplied(c.QueueState(), c.ID, awaiting) == state {
			n++
		}
	}
	for _, sg := range s.queueSuggestions() {
		if reopenIfReplied(s.suggestionQueueState(sg), sg.ID, awaiting) == state {
			n++
		}
	}
	for _, set := range s.queueQuestionSets() {
		if s.questionRowState(set, awaiting) == state {
			n++
		}
	}
	return n
}

// answersQueued is how many of the agent's question sets, anywhere in the
// review, the reviewer answered and the agent has not marked done.
func (s HandcarState) answersQueued() int {
	n := 0
	for _, set := range s.scopedQuestionSets() {
		if s.questionQueueState(set) == queueQueued {
			n++
		}
	}
	return n
}

// QueuedCount is the number of enqueued-but-not-yet-done comments + accepted-but-
// not-yet-applied suggestions — the "remaining" work the agent still has to pick up.
func (s HandcarState) QueuedCount() int { return s.countQueue(queueQueued) }

// DoneCount is the number of comments the agent marked worked-on + suggestions it
// applied.
func (s HandcarState) DoneCount() int { return s.countQueue(queueDone) }

// AnsweredCount is the number of comments the agent settled with a reply and no
// edit (#205).
func (s HandcarState) AnsweredCount() int { return s.countQueue(queueAnswered) }

// BlockedCount is the number of enqueued comments the agent can no longer be handed
// because their anchor is gone.
func (s HandcarState) BlockedCount() int { return s.countQueue(queueBlocked) }

// DraftCount is the number of held (not-yet-enqueued) comments.
func (s HandcarState) DraftCount() int { return s.countQueue(queueDraft) }

// NextStepWaits reports whether something on the page still waits on the
// reviewer: a question, a fork to pick, or an accepted edit the agent has not
// applied. The next step's button then asks first, and the reviewer may go
// on anyway: an unanswered question keeps its default, as ending did (#278).
func (s HandcarState) NextStepWaits() bool { return s.NextStepWaitText() != "" }

// NextStepHold says why the next step's button is not shown: the agent asked
// questions the reviewer has not answered, so more changes and questions are
// likely to follow. "" when nothing holds it.
//
// Only the agent's own questions hold it. A question the asking tool reads for
// itself (NoWork), such as exec's setup questions, can be left unanswered: it
// keeps its default, so it only asks first (NextStepWaitText).
func (s HandcarState) NextStepHold() string {
	switch n := s.awaitingAnswers(false); {
	case n == 1:
		return "Answer the open question to go on"
	case n > 1:
		return "Answer the " + strconv.Itoa(n) + " open questions to go on"
	}
	return ""
}

// NextStepBlock says why the next step's button is shown but can't be
// tapped: the agent is working, or the reviewer answered one of its questions
// and it has not acted on the answer yet, so more change is coming. A comment
// left at the end does not block: the agent takes it with the next step.
// "" when the button can be tapped.
func (s HandcarState) NextStepBlock() string {
	switch {
	case s.AgentWorking():
		return "The agent is working"
	case s.answersQueued() > 0:
		return "Waiting on the agent"
	}
	return ""
}

// ApproveLabel is the label of the button that ends the review approved: the
// next step the agent named (--next), or "Approve" in an agent review that
// named none, so the reviewer can always approve from the page. "" when no
// agent waits on the review.
func (s HandcarState) ApproveLabel() string {
	switch {
	case s.NextStep != "":
		return s.NextStep
	case s.AgentMode:
		return "Approve"
	}
	return ""
}

// NextStepWaitText says what still waits on the reviewer, such as "2
// unanswered questions and 1 fork to pick", or "" when nothing does.
func (s HandcarState) NextStepWaitText() string {
	var parts []string
	add := func(n int, one, many string) {
		switch {
		case n == 1:
			parts = append(parts, "1 "+one)
		case n > 1:
			parts = append(parts, strconv.Itoa(n)+" "+many)
		}
	}
	add(s.awaitingAnswers(true), "unanswered question", "unanswered questions")
	add(s.AwaitingPickCount(), "fork to pick", "forks to pick")
	add(s.AwaitingApplyCount(), "accepted edit not yet applied", "accepted edits not yet applied")
	switch len(parts) {
	case 0:
		return ""
	case 1:
		return parts[0]
	}
	return strings.Join(parts[:len(parts)-1], ", ") + " and " + parts[len(parts)-1]
}

// AwaitingAnswerCount is how many of the agent's question sets wait on the
// reviewer: not submitted, resolved or hidden. Whole review, like
// AwaitingPickCount: it warns before End session, and a count limited to the
// open file would let a question on another file be left unanswered.
func (s HandcarState) AwaitingAnswerCount() int {
	n := 0
	for _, set := range s.scopedQuestionSets() {
		if s.questionAwaitingAnswer(set) {
			n++
		}
	}
	return n
}

// awaitingAnswers is AwaitingAnswerCount for one kind of set: the ones the
// asking tool reads for itself (noWork), or the agent's.
func (s HandcarState) awaitingAnswers(noWork bool) int {
	n := 0
	for _, set := range s.scopedQuestionSets() {
		if set.NoWork == noWork && s.questionAwaitingAnswer(set) {
			n++
		}
	}
	return n
}

// AwaitingApplyCount is how many suggestions the reviewer has ACCEPTED but the agent has
// not yet written to the file (#171).
//
// Accepting only records a verdict — handcar never writes user files (#103); the agent
// applies the edit and acks with `handcar applied <id>`. That works while an agent is
// looping on `handcar watch`, but accept an edit after its turn has ended and nothing
// ever applies it: the verdict sits in suggestion-decisions.jsonl, the file is untouched,
// and the card has already collapsed to an amber badge (#165) that is trivially missed.
// The document silently never becomes clean.
//
// This is the count that makes that state impossible to ignore — surfaced in the queue
// and warned about on End session. Revert-aware, because s.Applied nets reverted.jsonl:
// undoing an applied edit correctly puts it back in the awaiting-apply pile.
//
// Deliberately scoped to the whole REVIEW, not the current file — unlike the rest of the
// queue panel (#171). It is a "you are about to lose work" guard, not a work list: a count
// that only saw the file you happen to be looking at would cheerfully let you end the
// session with unapplied accepts stranded on another file, which is the exact failure it
// exists to prevent.
func (s HandcarState) AwaitingApplyCount() int {
	n := 0
	for _, sg := range s.scopedSuggestions() {
		if s.suggestionAcceptedPending(sg) {
			n++
		}
	}
	return n
}

// AwaitingPickCount is how many forks (groups of 2+ alternative suggestions, #117)
// still owe the reviewer's pick, across the whole review (#206).
//
// An undecided suggestion has no queue state, and the agent parks the comment that asked
// for the fork (`reply --answered`), so a fork nobody picks is silent: end the session
// and that comment is never addressed. Like AwaitingApplyCount, this keeps it visible in
// the Queue panel and on End session.
//
// A fork with an outdated member is skipped: the cards hide Accept/Reject once the text
// is gone, so counting it would show a number the reviewer can't clear. Grouped over
// scopedSuggestions, not visibleSuggestions: hiding cards is view-only and must not zero
// the count.
func (s HandcarState) AwaitingPickCount() int {
	decided := s.DecisionsBySuggestion()
	n := 0
	for _, g := range groupByKey(s.scopedSuggestions()) {
		closed := slices.ContainsFunc(g, func(sg Suggestion) bool {
			return decided[sg.ID].Verdict == verdictAccept || sg.AnchorOutdated()
		})
		open := slices.ContainsFunc(g, func(sg Suggestion) bool {
			return decided[sg.ID].Verdict != verdictReject && sg.Withdrawn == ""
		})
		if !closed && open { // picked or outdated → closed; every member rejected → the agent's turn
			n++
		}
	}
	return n
}

// AwaitingReplyCount tallies, across the WHOLE REVIEW, every reviewer reply still awaiting
// an agent response — the trailing run of reviewer entries on each comment/suggestion
// thread (#164). It is a per-REPLY counter, not per-comment: three replies in a row on one
// comment count as three, so the reviewer sees each reply register, and the tally drops to
// zero for a thread the moment the agent replies.
//
// reopenIfReplied separately reopens a replied-on comment as "queued" in the per-file
// counts, but QueuedCount/HasQueue are per-file (#171): reply on a comment, then look at
// another file, and that work vanishes from the toolbar. So — like AwaitingApplyCount, and
// for the same "don't strand cross-file work" reason — this tally is deliberately
// whole-review and surfaced independently of the per-file HasQueue gate, so replies are
// always visible on the Queue badge whatever file you are on. A draft never has a thread,
// so it never contributes.
func (s HandcarState) AwaitingReplyCount() int {
	threads := s.Threads()
	if len(threads) == 0 {
		return 0
	}
	n := 0
	for _, c := range s.scopedComments() {
		n += reopeningReplies(c.Resolved, threads[c.ID])
	}
	for _, sg := range s.scopedSuggestions() {
		n += trailingReviewerReplies(threads[sg.ID])
	}
	for _, set := range s.scopedQuestionSets() {
		n += trailingReviewerReplies(threads[set.ID])
	}
	for _, it := range s.allQuizItems() { // the quizzes still shown, as the cards are
		n += trailingReviewerReplies(threads[it.ThreadID])
	}
	return n
}

// HasQueue reports whether there's anything to show in the queue panel — any row in
// any lifecycle state, so a file whose only work is blocked (#203) or answered (#205)
// never renders the panel's empty state over the rows that need the reviewer. Gates
// the toolbar indicator so it stays hidden on an empty review.
func (s HandcarState) HasQueue() bool {
	return len(s.QueueItems()) > 0
}

// AgentWorking mirrors the llm-status echo: true while the agent is applying a
// batch. Drives the "in progress" state of the queue (the queued set is being
// worked) and a live pill.
func (s HandcarState) AgentWorking() bool { return s.LLMState == LLMStateWorking }

// AgentWorkingLabel is the text for the live "working" pill/toast — non-empty only while
// the agent is working (llm-status=working). It prefers the agent's own status message;
// with none, it tells the reviewer what is happening: applying their reply(ies) when any
// still await a response (#164 secondary — the reviewer wants to see their reply being
// applied), else the generic handoff message. Empty when the agent is idle, so the caller
// can gate on it directly.
func (s HandcarState) AgentWorkingLabel() string {
	if !s.AgentWorking() {
		return ""
	}
	if s.LLMMessage != "" {
		return s.LLMMessage
	}
	switch n := s.AwaitingReplyCount(); {
	case n == 1:
		return "Applying your reply…"
	case n > 1:
		return "Applying your replies…"
	default:
		return "Working on your handoff…"
	}
}

// QueueItem is one row of the queue panel — a presentation view over a comment or
// an accepted suggestion (Kind distinguishes them so the row can render the ✦
// marker and route its jump to the right target).
type QueueItem struct {
	ID    string
	Kind  string // queueKindComment | queueKindSuggestion | queueKindQuestion
	File  string // the row's location: the file, or a live-site annotation's page URL
	Line  int    // new-side line (0 for file/region/area comments)
	Body  string // the comment text (a request's summary) / suggestion note, shown truncated by CSS
	State string // queueDraft | queueQueued | queueBlocked | queueAnswered | queueDone
}

// queueOrder is the panel's row order: what still needs the agent first, then what
// needs the REVIEWER (a lost anchor, an answer to read), then the finished and the
// held-back.
var queueOrder = []string{queueQueued, queueBlocked, queueAnswered, queueDone, queueDraft}

// QueueItems returns the queue rows grouped in queueOrder.
// Resolved comments and un-queued suggestions are excluded (QueueState "") — UNLESS the
// reviewer replied on one last (#164), which reopens it as "queued" work via
// reopenIfReplied.
func (s HandcarState) QueueItems() []QueueItem {
	buckets := map[string][]QueueItem{}
	add := func(item QueueItem) { buckets[item.State] = append(buckets[item.State], item) }
	awaiting := s.AwaitingAgent()
	for _, c := range s.queueComments() {
		add(QueueItem{ID: c.ID, Kind: queueKindComment, File: c.Location(), Line: c.ToLine, Body: c.Headline(), State: reopenIfReplied(c.QueueState(), c.ID, awaiting)})
	}
	for _, sg := range s.queueSuggestions() {
		st := reopenIfReplied(s.suggestionQueueState(sg), sg.ID, awaiting)
		if st == "" {
			continue
		}
		add(QueueItem{ID: sg.ID, Kind: queueKindSuggestion, File: sg.File, Line: sg.ToLine, Body: suggestionQueueBody(sg), State: st})
	}
	for _, set := range s.queueQuestionSets() {
		st := s.questionRowState(set, awaiting)
		if st == "" {
			continue
		}
		line := set.ToLine
		if set.Kind == QuestionKindFile {
			line = 0
		}
		add(QueueItem{ID: set.ID, Kind: queueKindQuestion, File: set.File, Line: line, Body: set.Steps[0].Prompt, State: st})
	}
	var out []QueueItem
	for _, st := range queueOrder { // a "" state (resolved, un-queued) has no bucket here
		out = append(out, buckets[st]...)
	}
	return out
}

// suggestionQueueBody is the queue row's label for a suggestion: the LLM's note
// if it gave one, else a plain fallback (the diff itself is one tap away).
func suggestionQueueBody(sg Suggestion) string {
	if sg.Note != "" {
		return sg.Note
	}
	return "Suggested edit"
}

// Agent phases (#194): what the reviewer can be told about the queue's consumer,
// from what the server observes (agent-cursor.json), not what the agent says.
const (
	AgentPhaseIdle     = "idle"     // nothing has ever read the queue
	AgentPhaseWatching = "watching" // a blocking `watch` is attached right now
	AgentPhaseWorking  = "working"  // the queue was read; nothing attached now
	AgentPhaseStalled  = "stalled"  // working, but silent too long with work outstanding
	AgentPhasePaused   = "paused"   // batching: the reviewer is holding the queue
)

// AgentPhase is the consumer phase, "" outside --agent mode. Precedence: paused
// (the reviewer's own choice explains any silence), watching, stalled, working,
// idle.
func (s HandcarState) AgentPhase() string {
	switch {
	case !s.AgentMode:
		return ""
	case s.AgentPaused:
		return AgentPhasePaused
	case s.Agent.Attached:
		return AgentPhaseWatching
	case !s.Agent.PickedUp:
		return AgentPhaseIdle
	case s.Agent.Quiet && s.outstandingAgentWork() > 0:
		return AgentPhaseStalled
	default:
		return AgentPhaseWorking
	}
}

// AgentPhaseLabel is the Queue panel's status line (and the stall banner's). The
// agent's own working message wins over the inferred lines (an authored message
// beats inference) — except when stalled: a `working` echo the agent never closed
// with `done` is exactly what a stall looks like, and repeating it would hide the
// one prompt that helps (#203). Paused has none here because the panel's mode
// line already says "Batching". The stall copy never asserts the agent is dead: a
// reasoning turn writes nothing, so silence is ambiguous, and the line says what
// to do if its turn ended.
func (s HandcarState) AgentPhaseLabel() string {
	phase := s.AgentPhase()
	if l := s.AgentWorkingLabel(); l != "" && phase != AgentPhaseStalled {
		return l
	}
	switch phase {
	case AgentPhaseWatching:
		return "Agent connected — watching your queue"
	case AgentPhaseIdle:
		return "No agent has picked this queue up yet"
	case AgentPhaseStalled:
		return "No word from the agent since " + s.Agent.QuietSince + " — if its turn ended, ask it to run handcar watch"
	case AgentPhaseWorking:
		switch {
		case s.Agent.Polled:
			return "Agent last read your queue at " + s.Agent.PickupAt
		case s.Agent.Behind:
			return "Agent read your queue at " + s.Agent.PickupAt + " — newer comments reach it on its next handcar watch"
		default:
			return "Agent picked up your queue at " + s.Agent.PickupAt
		}
	}
	return ""
}

// outstandingAgentWork counts queued + blocked items across the WHOLE review
// (not the per-file queue filter, #171): the stall warning is about work the
// agent has not finished anywhere, like AwaitingApplyCount.
//
// A comment counts exactly when the snapshot hands it over (commentActionable) or it is
// blocked (#205): a comment whose thread ends with the agent — `answered`, or a plain
// reply-only answer from a skill that predates `--answered` (#208) — gives the agent
// nothing to do, so its silence is not a stall.
func (s HandcarState) outstandingAgentWork() int {
	awaiting := s.AwaitingAgent()
	threads := s.Threads()
	n := 0
	for _, c := range s.scopedComments() {
		if commentActionable(c, threads[c.ID]) || (c.QueueState() == queueBlocked && !agentRepliedLast(threads[c.ID])) {
			n++
		}
	}
	for _, sg := range s.scopedSuggestions() {
		if st := reopenIfReplied(s.suggestionQueueState(sg), sg.ID, awaiting); st == queueQueued || st == queueBlocked {
			n++
		}
	}
	for _, set := range s.scopedQuestionSets() {
		if s.questionRowState(set, awaiting) == queueQueued {
			n++
		}
	}
	return n
}

// AgentStalled gates the stall prompt (banners.tmpl).
func (s HandcarState) AgentStalled() bool { return s.AgentPhase() == AgentPhaseStalled }
