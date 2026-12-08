package library

// AgentText is a kind of text the agent writes into a review: its thread
// replies, its suggested edits and its quiz questions. Lessons about it take
// Scope, so they get a skill of their own from the first one (never landing in
// the Writing skill every doc uses), and checks see the text as File, so a
// check's `files:` picks one kind.
type AgentText struct {
	Kind  string // the snapshot's write_with key
	Scope string
	File  string
	Noun  string // what the agent wrote, as its findings name it: "your <Noun>"
	Use   string // when an agent should load the kind's skill
}

// The kinds of agent text.
var (
	ReplyText      = AgentText{Kind: "reply", Scope: "Agent replies", File: "reply.md", Noun: "reply", Use: "the thread replies you post with `prereview reply`"}
	SuggestionText = AgentText{Kind: "suggestion", Scope: "Suggestions", File: "suggestion.md", Noun: "suggestions", Use: "the suggested edits you propose with `prereview suggest`"}
	QuizText       = AgentText{Kind: "quiz", Scope: "Quiz questions", File: "quiz.md", Noun: "quiz questions", Use: "the quiz questions you write with `prereview quiz`"}
	ExplainText    = AgentText{Kind: "explain", Scope: "Walkthroughs", File: "explain.md", Noun: "walkthrough", Use: "the walkthroughs of a change you write with `prereview explain`"}
	// What `prereview exec` has the agent write: its drafts, its questions and
	// the pull request text. Each learns apart, so a lesson about the shape of
	// a plan never reaches a pull request text.
	GoalText     = AgentText{Kind: "goal", Scope: "Goals", File: "goal.md", Noun: "goal", Use: "the goals you draft for a `prereview exec` run"}
	PlanText     = AgentText{Kind: "plan", Scope: "Plans", File: "plan.md", Noun: "plan", Use: "the plans you draft for a `prereview exec` run"}
	QuestionText = AgentText{Kind: "question", Scope: "Questions", File: "question.md", Noun: "questions", Use: "the questions with options you ask with `prereview ask`"}
	PRText       = AgentText{Kind: "pr", Scope: "Pull request texts", File: "pr.md", Noun: "pull request text", Use: "the pull request texts you write for a `prereview exec` run"}
)

// AgentTexts are every kind, in the order the prompt and the docs list them.
var AgentTexts = []AgentText{ReplyText, SuggestionText, QuizText, ExplainText, GoalText, PlanText, QuestionText, PRText}

// AgentTextFor is the kind a lesson scoped to scope is about, if any.
func AgentTextFor(scope string) (AgentText, bool) {
	for _, a := range AgentTexts {
		if a.Scope == scope {
			return a, true
		}
	}
	return AgentText{}, false
}
