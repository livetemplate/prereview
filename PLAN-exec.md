# Plan: `prereview exec`, milestone 1 — from a prompt to an open pull request

State: `Done: Phases 1 to 5, and the fixes from the first real run (client issue 149, in a session), which reached a pull request. Open as pull request 317. Next: a second real run on the fixed build to confirm what the agent is now told, and the full browser suite. Then the decisions Q5 to Q8, which shape milestones 2 to 4.` Tracked in [#310](https://github.com/livetemplate/prereview/issues/310).

`prereview exec` takes a prompt or an issue link and drives an agent to an open
pull request. It stops only where the reviewer's judgment is needed: the goal,
the plan, the code, and the push.

It runs two ways, with the same stages, reviews and checks:

- **In a session:** the agent you are already talking to does the work, and
  `exec` tells it what to do next. This works with any agent that has the
  prereview skill.
- **Headless:** `exec` starts the agent itself, with no session open. Claude
  Code is the first agent it can start.

**What the reviewer can trust:**

- Nothing is built before the reviewer approves a goal, and the goal cannot
  change afterwards without them.
- The agent works in its own worktree, never in the reviewer's checkout.
- `exec` runs the goal's checks itself before it calls the reviewer. It does not
  take the agent's word that the work is done.
- Nothing is committed unless the reviewer says so at the code review, and
  nothing is pushed before they approve a last review of the commits and the
  pull request text. Once the pull request is open (milestone 4), one
  exception applies: a fix that only answers a bot's comment is pushed without
  a review.
- A headless run has a turn limit, a time limit and a spend limit. In a session
  the limits are the session's own, and you can see and stop the work.
- prereview calls no model and needs no API key. `exec` uses the agent in your
  session, or runs the installed `claude` CLI.

```bash
prereview exec "login fails after token refresh"
prereview exec https://github.com/acme/app/issues/412
prereview exec --notify https://ntfy.example/my-topic "…"   # ping my phone at each stop
prereview exec list                # runs on this machine, and where each one stands
prereview exec resume r-7f3a       # continue a stopped run (--resume r-7f3a also works)
prereview exec abandon r-7f3a      # close a run; the branch and worktree stay
```

What a run looks like in the terminal:

```text
$ prereview exec https://github.com/acme/app/issues/412
RUN    r-7f3a   worktree ../app-r-7f3a   branch exec/r-7f3a
GOAL   drafted. Review it: http://100.64.0.7:41873/?token=…
GOAL   approved
PLAN   drafted. Review it: http://100.64.0.7:41902/?token=…
PLAN   approved
BUILD  goal run 1 … agent stopped after 11 turns
CHECK  go test ./auth/...   ok
CODE   2 files changed. Review them: http://100.64.0.7:41950/?token=…
CODE   3 comments → goal run 2 … CHECK ok
CODE   approved; the reviewer allowed the commit
COMMIT 3f9c2ab Retry a failed token refresh once
PUSH   reviewed and approved: the pull request text, the commit and the change
PR     https://github.com/acme/app/pull/431
WATCH  1 bot comment → fixed and pushed, no review needed   (milestone 4)
WATCH  1 comment from a person → fix and reply drafted, round 2
CODE   approved; PUSH and reply approved
WATCH  no open comments; the pull request is approved
DONE   https://github.com/acme/app/pull/431
```

## Lifecycle

Milestone 1 is stages 1 to 11. Stage 12, the loop on the open pull request,
is milestone 4 and is not built. The reviewer acts at the bold stages and at a
pause.

| # | Stage | Who | Notified |
|---|---|---|---|
| 1 | Read the prompt, or fetch the issue | `exec` | |
| 2 | Draft the goal | Agent | Goal ready |
| 3 | **Approve the goal** | Reviewer | |
| 4 | Draft the plan | Agent | Plan ready |
| 5 | **Approve the plan** | Reviewer | |
| 6 | Build until the goal is met or an exit condition is hit | Agent | Only when the run pauses |
| 7 | Run the goal's checks | `exec` | |
| 8 | **Review the code**, and say whether the agent may commit; each batch of comments is a new goal run, then back to 7 | Reviewer, agent | Code ready; batch done |
| 9 | Commit the approved work and write the pull request text | Agent | |
| 10 | **Approve the last review**: the pull request text, each commit, and the change | Reviewer | Last review ready |
| 11 | Push the branch and open the pull request | `exec` | Pull request open |
| 12 | Fix review comments from bots and people. A fix that only answers a bot is checked, committed and pushed by itself. Anything for a person, or needing a decision, goes back through 7 to 11, and a reply to a person is posted only after the reviewer approves it. This repeats until the pull request is approved or a limit of rounds is reached | Agent, reviewer | A reply or a decision is needed; the limit is reached |

```mermaid
flowchart TD
  A[Prompt or issue link] --> B[Agent drafts the goal]
  B --> C{Reviewer approves the goal}
  C -->|approved| D[Agent drafts the plan]
  D --> E{Reviewer approves the plan}
  E -->|approved| F[Goal run: the agent builds]
  F --> G[exec runs the checks]
  G -->|all pass| H{Reviewer reviews the code}
  G -->|a check fails twice, or the agent stopped| P{Paused: the reviewer decides}
  G -->|a check fails once| F
  P -->|carries on| F
  P -->|allows a change to a protected file| G
  P -->|changes the goal| C
  P -->|abandons| X[Run closed, branch kept]
  H -->|comments| F
  H -->|approved, commit allowed| J[Agent commits the approved work]
  H -->|approved, nothing allowed| S[Run stops, nothing committed]
  J --> L{Reviewer reviews the commits and the pull request text}
  L -->|approved| I[exec pushes and opens the pull request]
  L -->|not approved| T[Run stops, nothing pushed]
  I --> W{exec watches the pull request}
  W -->|only a bot, no decision needed| Y[Agent fixes, exec checks and pushes]
  Y --> W
  W -->|a person, or a decision is needed| F
  W -->|approved, or the round limit| Z[Run done]
  classDef agent fill:#268bd2,stroke:#268bd2,color:#fff
  classDef reviewer fill:#cb4b16,stroke:#cb4b16,color:#fff
  classDef tool fill:#586e75,stroke:#586e75,color:#fff
  class B,D,F,J,Y agent
  class C,E,H,P,L reviewer
  class A,G,I,X,S,T,W,Z tool
```

Blue is the agent, orange is the reviewer, grey is `exec`.

## Two ways to run

The run is the same in both: one state file, one worktree, the same reviews,
and `exec` runs the same checks. What differs is who does an agent stage's work.

```mermaid
flowchart LR
  S[exec reaches an agent stage] --> M{How is it running}
  M -->|in a session| T[exec prints the task and exits]
  T --> W[The session agent does the work]
  W --> N[The agent runs exec next]
  M -->|headless| P[exec starts claude and waits]
  P --> V[exec checks the result]
  N --> V
  V --> X[Next stage]
  classDef agent fill:#268bd2,stroke:#268bd2,color:#fff
  classDef tool fill:#586e75,stroke:#586e75,color:#fff
  class W,N agent
  class S,M,T,P,V,X tool
```

In a session, each call prints one task for the agent and returns. The agent
does it and calls `prereview exec next`, which checks the result and prints the
next task:

```text
$ prereview exec --agent "login fails after token refresh"
RUN    r-7f3a   worktree /home/u/app-r-7f3a   branch exec/r-7f3a
DO     goal-draft
       Read the task and the repository. Change no files in it.
       Write the goal to /home/u/.config/prereview/runs/r-7f3a/goal.md with the
       parts "Done when", "Must stay true" and "Stop and ask when".
       Then run:  prereview exec next r-7f3a

$ prereview exec next r-7f3a
GOAL   2 checks: `go test ./auth/...`, `make lint`
READY  http://100.64.0.7:41873/?token=…
STORE  /home/u/.config/prereview/runs/r-7f3a/.prereview/…
DO     goal-review
       Give the reviewer the link and work the review as the prereview skill
       says, until its end event. Then run:  prereview exec next r-7f3a
```

The prereview skill gains a short section that says this: run the `DO` task,
then `exec next`, until the run prints `DONE` or `STOP`. An agent needs nothing
else, so an agent with no goal feature of its own can run `exec` in a session.

A run can change hands. One started in a session continues headless with
`prereview exec resume <run-id>` from a terminal, and the other way round.

## The goal file

The goal says what must be true when the work is finished, and when to give up.
It is not the plan: it has no steps. The agent drafts it, the reviewer edits and
approves it in prereview, and `exec` passes it to Claude Code's `/goal` unchanged.

```markdown
## Done when
- `go test ./auth/...` exits 0, and the output is shown.
- A failed token refresh retries once, then signs the user out;
  `TestRefreshRetriesOnce` covers it.

## Must stay true
- No test in `auth/` is deleted, skipped or loosened.
- A session that is still valid is never signed out; `TestValidSessionStays`
  passes unchanged.

## Constraints
- Only the sign-in flow is in scope; the password reset flow is not.
- No new dependency is added.

## Stop and ask when
- A "done when" line cannot be met without breaking a "must stay true" line.
- The same check has failed three times with no new approach left.
- The work needs something you do not have: a credential, a decision,
  access to another repository.
- 20 turns have passed.
```

**What the parts hold.** "Done when" is the outcome. "Must stay true" is the
behaviour to keep. "Constraints" is the limits on the work itself: what is in
and out of scope, and limits the task or the reviewer sets, such as time,
money, dependencies or a file that must not change. "Constraints" is not built
yet: `exec` reads three parts today.

**Rules every goal obeys:**

- It states the outcome and the behaviour to keep, never how the work is built.
  A guess about the design blocks the agent each time it learns more.
- Each line is still true if a different approach is taken.
- A constraint comes from the task or the reviewer. The agent does not invent
  one from its own idea of the design.
- A behaviour is kept by naming the test that proves it. A file is named only
  when it must not change, because `exec` locks every file a goal names so.
- It is short enough to approve in a minute: at most 15 lines of its own,
  one sentence each. `exec`'s default stop conditions are extra.

A "done when" line that opens with a command in backticks is a **check**: `exec`
runs it. Every other line is judged by the agent's goal evaluator and then by the
reviewer at the code review. The goal review marks which lines are checks, so the
reviewer sees what will be run on their machine before they approve.

## Decisions

- Milestone 1 ends at an open pull request. In a session it works with any agent
  that has the skill; headless it starts Claude Code only.
  alternative: one plan for all five phases through merge and the other agents.
  because: the earlier draft held five phases and the rename in 473 lines, and
  the plan rules cap a plan at 250 lines a reviewer must judge. Later milestones
  are listed below and planned when this one lands.
- The rename to handcar is its own plan, [`PLAN-handcar.md`](PLAN-handcar.md).
  alternative: keep it as Phase 0 of this plan.
  because: it has its own blocker (the trademark search) and touches about 480
  files that `exec` does not.
- `exec` runs in a session and headless, on one stage machine (see *Two ways to
  run*). In a session an agent stage prints its task and exits, and the agent
  calls `exec next` when it is done.
  alternative: headless only, as this plan first had it.
  because: most work starts in a session, where the agent is already there, the
  reviewer can watch it, and no new permission is granted. Run state on disk
  already lets a stage wait for a call instead of a process.
- The session path is built first; the headless driver is the last phase.
  alternative: headless first, as before.
  because: every unverified assumption about `claude -p` (A3 to A6) belongs to
  the headless driver. The session path needs none of them, and it can be used
  to build the rest of this plan.
- `--agent` picks the session path, as it does for `prereview --agent`. Without
  it `exec` is headless.
  alternative: detect a session from the environment (`CLAUDECODE` is set in a
  Claude Code session) and take the session path by default there.
  because: the skill passes the flag, so it works the same for every agent, and
  nothing is guessed.
- Headless, Claude Code's `/goal` owns the work loop. In a session the agent
  works until it believes the goal holds, then calls `exec next`.
  alternative: a loop of `exec`'s own for every agent.
  because: headless, the agent keeps its context across turns and `/goal -p`
  runs to completion in one invocation. In a session the agent cannot be made
  to type `/goal`, and it does not need to: `exec`'s checks decide either way.
- `exec` decides that a run is finished by running the checks, not by reading the
  goal evaluator's verdict.
  alternative: parse "Met" or "Impossible" from `--output-format stream-json`.
  because: no page documents a goal outcome in that stream, and the evaluator
  reads the transcript and cannot run commands.
- A failed check after the agent stops sends the agent back once with the real
  output; a second failure pauses the run.
  alternative: pause on the first failure (the earlier draft said both "sends the
  agent back" and "never retries").
  because: a failing test is work the agent can do; two in a row is a judgment call.
- A run that stops on an exit condition, an error or a limit pauses. `exec` never
  restarts it.
  alternative: none considered
- A paused run opens the code review on the work so far, with the agent's last
  message at the top and one question (`prereview ask`): give instructions,
  change the goal, or abandon.
  alternative: none considered
- Run state lives in the per-user library folder, `~/.config/prereview/runs/<run-id>/`
  (`library.Dir()`, moved by `PREREVIEW_LIBRARY_DIR`): `exec.json`, `goal.md`, `plan.md`.
  alternative: `<STORE>/goal.md` and `<STORE>/exec.json`, as the earlier draft had.
  because: a run has three stores (goal, plan, worktree), a path with a
  `.prereview` segment is read as a store (`hasStoreSegment`, `store_dir.go:57`),
  and the worktree's store goes when the worktree is removed.
- No commit and no push happens without the reviewer saying so. The code review
  asks whether the agent may commit. It has no default, and no answer means no.
  alternative: approving the code sends it, with no further question.
  because: decided by the user on 2026-12-06. Approving what the work says and
  allowing it to leave the machine are two decisions.
  One exception, for the loop on an open pull request (milestone 4, not
  built): a fix that only answers a bot's comment is committed and pushed
  without a review. Decided by the user on 2026-12-06.
- The push is decided at a last review, after the commit. It is one page: the
  pull request's title and description, each commit's message, and the change.
  Only **Approve and end** there pushes and opens the pull request.
  alternative: one question at the code review with a "commit, push and open
  the pull request" answer, which is what the first real run used.
  because: decided by the user on 2026-12-06, after that run pushed with no
  further stop. They had not seen the title, the description or the commit
  message, and there is now one place where work leaves the machine.
- The last review shows what the agent wrote as text. Commit messages and the
  list of changed files are in code blocks they cannot close. A pull request
  text is refused when a Markdown parser finds HTML or a link definition in it.
  The page shows the remote's name and address, and the push is sent to that
  address. The remote must be one the repository has.
  alternative: render the commit messages as Markdown, as the first version did.
  because: the page is what the reviewer approves. An agent's text must not be
  able to hide a line, or pass for prereview's own words.
- A goal states the outcome and the behaviour to keep, not the design (see
  *The goal file*).
  alternative: a goal that names the files to leave alone, as the first real
  run's goal did.
  because: decided by the user on 2026-12-06. That goal blocked the agent three
  times as it learned where the fix belonged, and each block cost the reviewer
  a decision or bent the design.
- The agent's decisions go to the reviewer. While it builds, the agent notes
  each decision it makes that the reviewer has not made, in `decisions.md` in
  the run's folder. At the code review it asks each one as a question with
  options. When the goal or the plan is in its way, it stops and says so.
  alternative: the agent decides and reports in the pull request text.
  because: decided by the user on 2026-12-06. In the first real run the agent
  designed around a locked file and judged an open review finding fine to
  merge, and showed the reviewer neither.
- A pause ends on the reviewer's answer. `exec` then says on the question's
  card what the answer did, marks it handled, and keeps the page up until the
  run's next review opens.
  alternative: the answer and then **End session**, as first built.
  because: the answer is the whole decision. In the first real run the reviewer
  answered, saw nothing happen, and did not know a second step was wanted.
- A pause where the work has changed a protected file offers **Allow the
  change**, with no option recommended. It unlocks only the files named.
  alternative: **Change the goal** as the only way past a lock.
  because: that sends the goal and the plan through their reviews again. The
  lock is there to stop an agent weakening a guard unseen, and here a person
  rules on the diff.
- A question that `exec` asks for itself is not queue work, and a run shows
  one such question at a time: asking a new one closes the earlier ones.
  alternative: none considered.
- What the reviewer reads is drafted in plain English by default: the goal,
  the plan and the pull request text. The rules are built in
  (`prompts/writing.md`, adapted from the Simple English skill, MIT). The
  reviewer's own learned writing skills come first where they differ.
  alternative: rely on the writing skills the reviewer has installed.
  because: decided by the user on 2026-12-06. A run must write this way for
  someone who has installed nothing.
- A review's address is shown in full, on a line of its own. When the address
  is this machine, `exec` also opens it in the browser; `--no-open` turns that
  off. A review at any other address is reached by the printed address or by
  `--notify`.
  alternative: a Markdown link, which a terminal shows as its text only.
  because: agreed with the user on 2026-12-06, who had to ask twice for a link.
- In a session the agent watches a review in the background and ends its turn.
  alternative: a foreground `watch`, as the prereview skill says for a review.
  because: a foreground command holds the session, and the reviewer's message
  then waits up to ten minutes.
- Printed commands carry the binary's full path, and every session task ends
  by telling the agent to stop when an `exec` command fails.
  alternative: keep a copy of the binary in the run's folder and print that.
  because: a copy survives a replaced file, which the full path does not. But
  each run would then have its own command path, and a "do not ask again"
  permission rule would not carry from one run to the next.
- The agent is told not to commit before the reviewer allows it. A commit made
  unasked sends the run back to the agent to undo it.
  alternative: none considered.
- `exec` makes no commit. The agent commits the approved work; `exec` pushes
  only when the branch's last commit holds exactly the approved tree, and pushes
  the agent's commits as they are. It refuses a merge commit, and a commit that
  leaves a file it touches in any state other than the approved one.
  alternative: `exec` makes one commit of the approved tree itself and drops the
  agent's commits; or `exec` refuses a branch with more than one commit.
  because: decided by the user on 2026-12-06. The history is the agent's work
  and the repository's hooks and conventions apply to it as to any commit. The
  cost is R5.
- `exec` records the commit the worktree was cut from and reviews the code with
  `--base <that commit>`.
  alternative: the default base.
  because: if the agent commits, the tree is clean and prereview shows the whole
  repository as added.
- Headless, the agent drafts the goal and the plan in `--permission-mode plan`
  (read only). The build runs in `auto`. `bypassPermissions` is never used. In a
  session the permissions are the session's; the draft task says to change no file.
  alternative: one mode for all runs.
  because: the issue text is written by someone else, and the draft runs are
  where the agent reads it.
- Headless, each stage starts a new agent session. The build run gets the approved goal as
  the `/goal` condition and the approved plan through `--append-system-prompt-file`.
  alternative: one session resumed across the draft and build stages.
  because: a resumed session carries the raw issue text into the run that can
  execute commands. Only what the reviewer approved crosses over.
- `exec` sets the three limits itself: the turn clause in the goal, a time limit
  on the process, and `--max-budget-usd`.
  alternative: the turn clause only.
  because: Claude Code has no turn cap of its own, and a goal's turn count and
  timer reset each time a session is resumed.
- `exec` learns that a batch is finished from the goal run exiting, or in a
  session from `exec next`.
  alternative: watch `questions.jsonl` and `llm-status.json`, as the earlier draft had.
  because: `exec` starts every run, so it already knows when one ends. A headless
  build has no review server to ask through; its question is the pause.
- `resume`, `list` and `abandon` ship in this milestone.
  alternative: Phase 4, as before.
  because: the run is a state machine tested by killing it after each transition,
  and a paused run offers "abandon".
- The agent, the code host and the notifier each sit behind an interface (see
  *Contracts*). GitHub through `gh` and a webhook are the first implementations.
  alternative: call `claude` and `gh` directly.
  because: a team on another agent or code host writes one adapter; tests use fakes.
- The plan review is on by default; `--no-plan` skips it.
  alternative: infer it from the size of the goal.
  because: a rule the reviewer cannot predict is worse than a flag.
- A notification carries the stage, a one-line summary and the run id. It carries
  the review link only when the review address is private: `127.0.0.1` or a
  tailnet address. For a public address the message names the run, and
  `prereview links` prints the link.
  alternative: always send the link, or never send it.
  because: the link holds the access token and the webhook is another party's
  server. A private address answers nobody else, so one tap from the phone is safe.

## Files

| Path | What it holds |
|---|---|
| `main.go` | Dispatch `exec`; one line in `topUsage` |
| `docs/cli.md` | The `exec` verb, its flags and the three subcommands |
| `exec_cmd.go` | Flags, `list`, `abandon`, `resume`; the terminal lines shown above |
| `internal/execrun/run.go` | The stage machine and `exec.json`; a transition is written before it is acted on |
| `internal/execrun/actions.go`, `build.go`, `ship.go` | What each stage does, given `Deps` (the agent, the code host, the notifier) |
| `internal/execrun/worktree.go` | Create the worktree and branch; record the base commit |
| `internal/flock/flock.go` | `TryLock`: one process per run, without waiting |
| `internal/execrun/goal.go` | Parse the three parts, find the checks, validate, hash |
| `internal/execrun/reviews.go` | Start `prereview --agent` on a target, read how the review ended |
| `internal/execrun/agent.go` | The `Agent` interface and the session hand-off |
| `internal/execrun/claude.go` | The Claude Code starter: one `claude -p` per task, and the wait at a review |
| `skill/SKILL.md`, `skill/clients/body.md` | The `exec` loop for a session agent: do the `DO` task, run `exec next` |
| `internal/execrun/forge.go` | The code host interface and the `gh` implementation |
| `internal/execrun/notify.go` | The notifier interface, webhook and terminal |
| `internal/execrun/prompts/*.md` | One task text per agent stage, and `writing.md`, the plain-English rules the drafts share |
| `exec_open.go` | Open a review in this machine's browser |
| `internal/review/question.go`, `state_queue.go` | `NoWork`: a question its asker reads for itself is not queue work |
| `PLAN-exec-learnings.md` | The first real run: what happened, what held, every learning and its status |
| `e2e/e2e_exec_test.go` | One browser test per stop |
| `docs/security.md` | What `exec` runs unattended, and what a notification sends off the machine |

## Contracts

```go
// Agent does one stage's work. Two implementations: Session prints the task
// for the calling agent and returns ErrHandedOff; Claude (Phase 5) starts
// `claude -p`, waits and returns nil. Either way exec then checks what the
// agent left on disk. A fake drives the tests.
type Agent interface {
    Do(ctx context.Context, t Task) error
}
type Task struct {
    Run      string   // the run's id
    Stage    Stage    // goal-draft, plan-draft, build, or a review
    Text     string   // what to do, in words; the same text in both modes
    Notes    []string // to read first: what was wrong last time, or the reviewer's instructions
    // For an agent exec starts itself: what it may do, and where.
    Kind     TaskKind // TaskWork, TaskDraft (read-only), TaskGoal, TaskReview
    Dir, RunDir, Output, Goal, Store, Batch string
}

// Reviews is the review a stage stops at. BinReviews runs a prereview server
// and reads its store.
type Reviews interface {
    Open(ctx context.Context, o OpenRequest) (Review, error)   // Target, Host, Log
    Ask(store string, set review.QuestionSet) error
    Answer(store, id string) (picked []string, typed string, err error)
    Outcome(store string) (ReviewOutcome, error)               // open, ended, approved; the approved files
    Watch(ctx context.Context, store string, since int) (ReviewEvents, error) // headless: comments to work, or the end
}

// Forge is the code host. Milestone 1 needs two calls. OpenPR returns the
// existing pull request when the branch already has one.
type Forge interface {
    Issue(ctx context.Context, url string) (title, body string, err error)
    OpenPR(ctx context.Context, dir, branch, title, body string) (url string, err error)
}

type Notifier interface{ Notify(ctx context.Context, n Notice) error }
type Notice struct{ Run, Stage, Summary, URL, Text string }   // JSON body of the webhook POST; URL empty for a public review address
```

Stages, in order: `input`, `goal-draft`, `goal-review`, `plan-draft`,
`plan-review`, `build`, `check`, `code-review`, `commit`, `push-review`, `done`; plus `paused`
and `abandoned`.

What a session agent reads on stdout, one per call: `DO <stage>` with the task
and the command to run next; `STOP <reason>` when the reviewer must act first;
`DONE <pull request URL>`. `exec next <run-id>` says the task is done;
`exec pause <run-id> --reason "…"` says the agent hit an exit condition.

Defaults: 20 turns per goal run, 45 minutes per goal run, 5 USD per goal run,
1 automatic send-back, goal at most 4,000 characters (Claude Code's limit).

`exec.json`:

```json
{"id":"r-7f3a","stage":"code-review","repo":"/home/u/app","worktree":"/home/u/app-r-7f3a",
 "branch":"exec/r-7f3a","base":"3f9c2e1","input":"https://github.com/acme/app/issues/412",
 "goal_sha256":"…","locked_files":{"auth/refresh_test.go":"…"},"goal_runs":2,"paused_reason":"",
 "handed":true}
```

`handed` is true while a session agent holds the stage's task.

## Constraints

- No model call and no API key in prereview. `exec` only starts an installed CLI,
  or hands the task to the agent that called it.
- The two paths share the stage actions. Only the `Agent` differs, so a rule
  (the goal lock, the checks, the send-back) cannot hold on one path and not the other.
- Nothing in the reviewer's checkout changes: no branch switch, no file write.
- An approved goal is locked. If `goal.md` or a test file it names changes
  (compared by hash), the run pauses and shows the change.
- `exec` runs only the checks the reviewer saw in the approved goal.
- A review server runs only during a stop, and binds as prereview does today:
  `127.0.0.1` or the tailnet address, never `0.0.0.0`.
- `Approve and end` and `End session` keep their meaning: only `approved: true`
  moves a run forward. A plain end leaves the run at the same stop.
- Existing commands and the review page are unchanged, so `make tmpl-check` and
  the render goldens stay byte-identical in this milestone.

## Phases

Each phase starts with an audit of its assumptions, and its first acceptance
criterion is `/simplify`. Surprises go under *Learn* in the same commit as the code.

### Phase 1 — runs, worktrees and resume (done)

- **Audit:** A1 and A2 in the tracker.
- **Build:** `exec` verb, run directory, stage machine, worktree, `list`,
  `abandon`, `resume`, against fake actions.
- **Acceptance:**
  - [x] `/simplify` (four reviews; findings applied, see Learn)
  - [x] `TestRun_ResumeAfterEachTransition`: kill after every stage, resume, same end state
  - [x] `TestRun_TransitionWrittenBeforeAction`: a crash mid-action resumes at that action
  - [x] `TestWorktree_LeavesCheckoutUntouched`: `git status` and `HEAD` of the repo unchanged
  - [x] `TestExecCmd_ListAndAbandon`: `abandon` keeps the branch and worktree
  - [x] `grep -c` finds `list`, `abandon`, `resume`, `--notify` and `--no-plan` in both `exec_cmd.go` (`execUsage`) and `docs/cli.md`, and the verb in `main.go` (`topUsage`)
- **Learn:**
  - The help text is `topUsage` in `main.go` and `execUsage` in `exec_cmd.go`; `usage.go` renders the in-app guide, so the criterion above names those two.
  - `package main` imports `os/exec`, so the package is `internal/execrun`.
  - `paused` is a stage with an action of its own (the reviewer's ruling, Phase 3), not a state `Drive` treats specially. An action pauses with `r.Pause(reason)`.
  - A run is locked without waiting (`flock.TryLock`) while a process drives it, because a run parks at a review for hours. `abandon` of a live run is therefore refused. Phase 2 must let a parked review take an abandon request; until then the error says to stop the other process first.
  - A prompt may start with `list`, `abandon` or `resume`: those are subcommands only when followed by flags and at most one run id.
  - A smoke test of the built binary found `exec -h` starting a run for the prompt "-h": the prompt is free text, so help is handled before the flags and a prompt cannot start with a dash (`TestExecCmd_HelpStartsNoRun`).

### Phase 2 — the goal and plan reviews, in a session (done)

- **Audit:** A8.
- **Build:** `--agent`, `exec next`, the `DO`/`STOP`/`DONE` lines, the `Session`
  agent, issue fetch, goal draft and validation, the two reviews, `--no-plan`,
  the skill's `exec` section.
- **Acceptance:**
  - [x] `/simplify`
  - [x] `TestGoal_ParseChecks`: backticked commands found; other lines left to judgment
  - [x] `TestGoal_Validate`: rejects a missing part, numbered steps, a goal over 4,000 characters; adds "Stop and ask when" if absent
  - [x] `TestSession_HandOffAndNext`: a stage prints `DO` once and sets `handed`; `next` checks the output and moves on; `resume` prints the task again
  - [x] `TestSession_NextWithoutOutputRepeatsTheTask`: no `goal.md`, or an invalid one, prints the problems and stays
  - [x] `TestGate_OnlyApprovedAdvances`: `end` without `approved` leaves the stage
  - [x] `TestForgeGH_Issue` against a fake `gh` on `PATH`
  - [x] `TestSkill_ExecSection`: the installed skill for every client in `clientTargets()` carries the `exec` loop
  - [x] `TestE2E_ExecGoalReview`: the link opens `goal.md`, the checks are marked, **Approve and end** then `exec next` moves the run to `plan-draft`
- **Learn:**
  - A session agent hands back nothing, so `Agent.Do` returns only an error and `exec` reads what the agent left on disk. *Contracts* shows the interface as built; fields a headless agent needs are added with it.
  - `/simplify` found the review stage shaped the wrong way round: it checked the outcome only after `exec next`, so a headless agent returning normally would have counted as approval. Every agent stage now has one shape: do the task, then check the outcome.
  - The automated security review of the phase's commit found that `exec` locked whatever `goal.md` held when `exec next` ran, not what the reviewer approved. The approving `end` event now carries `approved_files` (path and SHA-256 of each reviewed file), and a file that differs stops the run (`TestGate_EditAfterApprovalStops`, `TestApproveAndEnd_RecordsWhatWasApproved`). Any agent can use the field.
  - A second pass found two narrower gaps, both closed. The hash was of the file on disk, not of what the page showed: an approval from a page with an edit not yet refreshed now names no file (`TestApproveAndEnd_StaleViewNamesNoFile`). An edit in its last few seconds, before it settles, can still be hashed unseen. And the checks question listed the draft's commands: its id now names the exact list, and a goal approved with different commands opens the review again (`TestGate_ChangedCommandsAreAskedAgain`).
  - It also found the approval record forgeable by the agent, which runs as the user. No design inside prereview closes that; `docs/security.md` now says what `exec` guards against (mistakes and drift) and what it does not (a hostile agent). See R4.
  - Every stop that waits on a person is one error kind (`StopError`) that carries what to tell them; `Drive` saves the run on it. "No agent" and "not built" are two of its reasons.
  - The checks are marked with a question on the "Done when" line (`prereview ask`, id `exec-checks`): **Run them** or **Run nothing**. "Run nothing" is saved as `skip_checks`. The reviewer gets a say, not only a notice.
  - A review server is started detached and outlives the `exec` call. It ends itself on **End session**; a run abandoned at a review leaves it running. `abandon` must stop it (Phase 3, with the abandon request).
  - `exec --host` passes the bind address to the run's reviews; the browser test needs `127.0.0.1`, and so does anyone who overrides it for `prereview`.
  - The reviewer can edit the goal during its review. `exec` reads the file again on approval and locks that text; a goal broken there goes back to the draft with the reasons.
  - Aider's integration is a wrapper script, not a skill, so it is not taught the loop.
  - A8 is not settled: the goal, the plan and the worktree are outside the session's working folder, and Claude Code asks before writing there. The skill tells the agent to ask the user to add the two folders. Not yet tried in a real session.

### Phase 3 — the build, in a session (done)

- **Audit:** none open.
- **Build:** the build task, the checks, the send-back, `exec pause`, the paused stage's review, the goal lock.
- **Acceptance:**
  - [x] `/simplify` (three reviews; findings applied, see Learn)
  - [x] `TestBuild_ChecksDecide`: the fake agent says done, a check fails, one send-back, then `paused`
  - [x] `TestBuild_PauseCarriesTheReason`: `exec pause --reason` reaches the paused review
  - [x] `TestGoalLock_ChangedTestFilePauses`
  - [x] `TestE2E_ExecPaused`: the review shows the agent's reason and the three options; "give instructions" hands the build task out again
- **Learn:**
  - Every command in the goal runs before the work goes back, and all the failures go back together (`TestBuild_AllFailuresSentBackTogether`). Stopping at the first would spend the one send-back on it and pause the run on the second.
  - `exec pause` writes a request file beside the run's state, and the build stage reads it when the agent's work returns. It takes no lock, because a headless `exec` holds the run's lock for as long as its agent works. A request left from an earlier round is dropped.
  - Both review stops (a goal or plan to approve, a paused run to rule on) go through one helper, `Deps.review`. The code review in Phase 4 is its third caller.
  - The goal lock covers files named in backticks in "Must stay true" that are regular files in the worktree at approval. A folder, a pattern or a test's name is not locked. It reads the goal's wording, so it is a net, not a guarantee; what it caught is printed when the goal is approved.
  - What the agent is told with its next task is `notes` in `exec.json`: what was wrong with its last attempt, or the reviewer's instructions after a pause.
  - `abandon` stops the review the run was waiting at, with the same owner check `--replace` uses.
  - A8 is still not tried in a real session.

### Phase 4 — the code review, the last review, the pull request and notifications (done, one criterion open)

- **Audit:** A7 does not arise in a session: the agent works the review itself, and no `exec` process holds it. It belongs to Phase 5.
- **Build:** code review with `--base`, the agent answering comments in it, a last check of the approved work, the agent's commit, the last review, push, `OpenPR`, `--notify`.
- **Acceptance:**
  - [x] `/simplify` (one review across the four angles; findings applied, see Learn)
  - [x] `TestGate_CodeReviewUsesRecordedBase`: an agent commit does not empty the diff
  - [x] `TestGate_CodeReviewTaskKeepsTheGoal`: the review task names the goal and tells the agent the approval covers only what the page shows (was `TestGate_BatchBecomesGoalRun`; see Learn)
  - [x] `TestGate_CodeApproval`: unapproved, edited after approval, and approved-but-failing work all stay out of the pull request
  - [x] `TestOpenPR_PushesAndOpens`, `TestOpenPR_ChangedWorkGoesBackToReview`, `TestOpenPR_NoRemoteStops`, `TestOpenPR_ReviewStoreIsNotWork`
  - [x] `TestOpenPR_MakesNoCommit`, `TestOpenPR_PushesTheAgentsCommits`, `TestOpenPR_CommittedStoreIsRefused`, `TestOpenPR_BranchOffItsBaseStops`: `exec` commits nothing and pushes only a branch whose last commit is the approved tree
  - [x] `TestGate_CommitAndPushNeedTheReviewersWord`, `TestGate_UnaskedCommitGoesBack`: no answer and **Not yet** commit and push nothing; **Commit it** stops at the last review, and only its approval pushes; an unasked commit goes back to the agent
  - [x] `TestNotifyWebhook_Body`: stage, summary and run id; no code and no comment text
  - [x] `TestNotify_LinkOnlyForPrivateAddress`: a `127.0.0.1` or tailnet address gets the link, a public one gets none
  - [x] `TestForgeGH_OpenPR` against a fake `gh`
  - [x] `TestE2E_ExecCodeReview`: comment, the agent answers, refresh, **Approve and end**, the fake `gh` receives one pull request for the pushed branch
  - [x] A real change is made with `prereview exec --agent`, start to pull request: client issue 149 to pull request 182, 2026-12-06. It was made in the client repository, not this one as first written
  - [ ] The same on the fixed build: a second real run, to confirm what the agent is now told
- **Learn:**
  - In a session there is no separate build task per comment batch: the agent is in the review and answers each comment there. Batches become goal runs only headless (Phase 5), so the criterion was renamed.
  - The checks run again after the code is approved, on exactly the approved files, because answering comments changes the work. A failure sends it to the agent and then back to the reviewer.
  - The browser test found the code review's own store in the worktree, counted as work and about to be committed. A run's reviews now keep their store in the run's folder (`--out`), and a store folder is never work.
  - The webhook body has a fifth field, `text`: the notice as one line, which a chat webhook shows.
  - The reviewer's first real run (client issue 149, 2026-12-06, in a session) reached pull request 182 on the client repository. [PLAN-exec-learnings.md](PLAN-exec-learnings.md) has the timeline, what held, and all 31 learnings with their status. What changed because of it, with the test that covers each:

    | Change | Covered by |
    |---|---|
    | A `push-review` stage before the push; the code review asks only about the commit; the `open-pr` stage is named `commit` | `TestGate_CommitAndPushNeedTheReviewersWord`, `TestOpenPR_ResumeAfterAFailedPush`, `TestE2E_ExecCodeReview`, `TestE2E_ExecHeadless` |
    | The last review shows the agent's text as text, and the address the push is sent to | `TestPushReview_NothingHiddenFromTheReviewer`, `TestHiddenText`, `TestOpenPR_RemoteNameThatIsAnOptionIsRefused`, `TestOpenPR_RemoteMovedAfterApprovalAsksAgain`, `TestPushTarget_NoRewriteAndNoHelper` |
    | A pause ends on the answer, and `exec` acknowledges it on the card | `TestAgentClaude_ReviewEndsOnTheAnswer`, the open-review case in `TestBuild_PauseCarriesTheReason`, `TestE2E_ExecPaused` |
    | **Allow the change** at a pause where protected files changed | `TestBuild_ProtectedFileChange`, `TestBuild_AgentPauseOverProtectedFile` |
    | `exec`'s own questions are not queue work, and earlier ones are closed | `TestQuestionQueueState_NoWorkIsNeverQueued`, `TestReviewsBin_AskClosesTheRunsEarlierQuestions` |
    | The browser opens for a review at this machine's address | `TestReview_OpensTheBrowserOnlyOnThisMachine` |
    | What the agent is told. The goal is short and states the outcome. Drafts are in plain English. It stops when the goal is in its way. It notes its decisions and asks them. It watches in the background and shows the address in full. It changes nothing while paused, and stops when `exec` fails | `TestPromptsRender`, `TestBuild_Task`, `toCodeReview` and `TestSession_HandOffAndNext` check the words are in the tasks. Only a real run shows whether an agent follows them |

  - The security review of the last-review commits found seven faults over three rounds, all fixed in the table's second row. It did not accept a list of forbidden text as proof that nothing is hidden, so the pull request text is read by a Markdown parser. An address that git would rewrite on the way is refused. It also asked that the push go to the address the reviewer saw, not to a remote's name. Its two other findings are limits already decided: an agent can write the run's folder (R4), and the goal's commands run unless the reviewer answers **Run nothing** (Q4).
  - The run found three things this milestone does not fix: Q5, Q6 and Q7 in the tracker.
  - A pause sends "The run is paused and needs you." without its reason, since a reason can hold a check's output.
  - `/simplify` findings applied. The "private address" rule is `netaddr.PrivateHost`, shared. One list of the run's changed files reads non-ASCII names correctly; they had dropped out of the approval. A file deleted after approval stops the run. A commit hook can rewrite files, so work that differs from the approval after the commit goes back to the reviewer (`TestOpenPR_HookRewriteGoesBackToReview`). The branch goes to the repository's push default, else its only remote, else `origin`.
  - A notice that cannot carry the link says to run `prereview links`, which prints the links of every running review. The decision above said `prereview exec list`; `links` is the command that has them.
  - The security review of this phase's commit found the approval covered only regular files' contents: a deletion, a file mode or a link changed after approval would have been committed unseen. The approval is now held as the git tree of the work, and the commit that is pushed must be that tree (`TestOpenPR_OnlyTheApprovedTreeIsPushed`). The review's `approved_files` records a deleted file as `"deleted"`, so a deletion the reviewer saw is vouched for and one made later is not.
  - A further pass tightened this to one snapshot. The tree is taken first and the approval is checked against the files in that tree, not against a second read of the disk. The commit is pushed by its id. A link or a submodule in the change is refused: a review reads through a link and would vouch for the wrong text.
  - `exec` first made the pushed commit itself, to keep the agent's history off the remote. The user decided on 2026-12-06 that `exec` makes no commit: the agent commits after the approval, and `exec` checks the last commit's tree and that the branch still starts from the run's base. See the decision above and R5.
  - The user then decided that no commit or push happens without their explicit approval. Approving the code no longer sends it: the code review carries a question with no default (`shipQuestionFor`). Since commits now come only after the approval, `exec` can require every commit to be a part of the approved work: each file it touches is left exactly as approved (`strayCommits`). That closes the history gap in R5.
  - The security review of that change noted that `exec` cannot tell whether the agent skipped a commit hook. The task tells the agent to let hooks run; the goal's checks are what `exec` enforces. `git push` still runs a pre-push hook.
  - For Phase 5: headless, nobody is in the review to answer comments, and a stop with no review (work not committed, a failed push) notifies no one. `exec` must watch the review itself and turn each batch of comments into a goal run, and `Machine.Drive` needs a hook that notifies on every stop.

### Phase 5 — headless, on Claude Code (done)

- **Audit:** A3, A4, A5 and A6 hold, checked with two real `claude -p` runs in a new repository (Claude Code 2.1.337). See the tracker.
- **Build:** the `Claude` agent, the limits, a review watched by `exec`, a notice on every stop, `resume` across the two paths.
- **Acceptance:**
  - [x] `/simplify` (one review across the four angles; findings applied, see Learn)
  - [x] `TestAgentClaude_Args`: `plan` mode for drafts; `auto`, `--max-budget-usd` and `--append-system-prompt-file` for builds; never `bypassPermissions`
  - [x] `TestBuild_TimeLimitPauses` and `TestBuild_ExitErrorPauses`
  - [x] `TestAgentClaude_ReviewWorksEachBatch`: one agent run for each batch of comments, none for a paused review
  - [x] `TestHeadless_NothingAllowedStopsAndTells` and `TestHeadless_RedoLimitStops`: a stop is notified; a refused task is not retried without end
  - [x] `TestRun_ChangesHands`: a run started with the session agent finishes with the fake headless one, and the reverse
  - [x] `TestE2E_ExecHeadless`: with a fake `claude` on `PATH`, a run reaches a pull request with no `exec next` call
  - [x] `PREREVIEW_REAL_CLAUDE=1 go test -run TestHeadless_RealClaude ./internal/execrun/`: the installed Claude Code drafts the goal, builds, commits and writes the pull request text (run once, 2026-12-06: 54 seconds, about 1.43 USD)
  - [x] `GOWORK=off go test ./...` and the full browser suite on the final code (`fbcffc3`, with nothing else running)
- **Learn:**
  - A read-only agent cannot write `goal.md`. Headless, the draft's reply is the file: `exec` saves it. The task gained a kind (`TaskDraft`, `TaskGoal`, `TaskWork`, `TaskReview`) so one text serves both paths.
  - The goal evaluator reads only the transcript. In the audit it could not confirm a file's content and the agent used all its turns. The real run finished in 3 turns because the agent showed the evidence. `exec`'s own checks decide either way, as planned.
  - A trivial `claude -p` call cost about 0.42 USD, most of it writing the prompt cache. A run costs at least that per task.
  - `exec` waits at a review with `prereview watch`, so the review page shows an agent connected. For each batch of comments it starts one agent run with the batch's instructions (`prompts/batch.md`). A paused review's comments are not worked: they are the next build's instructions.
  - Headless, a task refused three times in a row stops the run (`Machine.MaxRedos`), and every stop is sent to `--notify` (`Machine.OnStop`). The notice does not carry the reason, which can hold a command's output.
  - The commands a run prints name the binary that printed them (`execrun.Command`), so a dev build's run does not call an installed release that has no `exec`.
  - `exec pause` from the agent of a headless build cannot take the run's lock, which the waiting `exec` holds. It records the request and says so; the build reads it when the agent stops.
  - `/simplify` findings applied: the stop notice is sent where the stop is printed, not through a hook in `Machine.Drive`; the resume command comes from one place (`Machine.Resume`); the task text has one writer for both paths. Left as they are: three separate "in a row" counters (`Redos`, `Unasked`, `SendBacks`), and the batch prompt rendered for session runs that do not read it.
  - The first full browser run on the final code had one failure, `TestE2E_TOCSidebarDesktop` (the active link after a click), while two other worktrees' suites ran on the same machine. This branch changes nothing near it, and it passed five times alone and in a full rerun with nothing else running. It is timing-sensitive under load.
  - R2 is not built: `exec` checks that `claude` exists, not its version. A Claude Code without `/goal` fails the build, which pauses the run with its message.

## Assumptions, risks and open questions

| # | Kind | Item | Severity | Status |
|---|---|---|---|---|
| Q1 | Question | Should a notification carry the review link, which holds the access token? | High | Decided 2026-12-05: only when the review address is private |
| Q3 | Question | How `exec` knows it is in a session: the `--agent` flag, or detect it from the environment? | High | Decided 2026-12-05: the `--agent` flag |
| Q8 | Gap | Headless, no agent is in the code review to ask the reviewer about the decisions in `decisions.md`. `exec` would have to show them itself. | Medium | Open: fold into milestone 3, the decisions brief |
| A4 | Assumption | `/goal` works in a new worktree under `-p`. It is unavailable when `disableAllHooks` is set in any settings file, when `allowManagedHooksOnly` is set, or when the folder is not trusted. | High | Holds: a goal run in a new repository finished and wrote the file (2026-12-06) |
| A5 | Assumption | `claude -p --output-format json` returns the last message and turn count that `Result` needs. | High | Holds: `result`, `num_turns`, `total_cost_usd`, `is_error`, `subtype` |
| R1 | Risk | The agent runs commands unattended in `auto` mode. The worktree limits what it edits, not what it runs. Stated in `docs/security.md`. | High | Accepted for milestone 1 |
| R3 | Risk | In a session the agent reads the issue and keeps it in its context through the build, so the isolation the headless path gets from a new session per stage does not hold. The goal and plan reviews are the guard. Stated in `docs/security.md`. | Medium | Accepted for the session path |
| A8 | Assumption | A session agent can work in the worktree beside the repository without a permission prompt per file. If not, the task tells the agent how to add the folder. | Medium | Held in the first real run, in a session in auto mode: one prompt, for the first `exec` command. Not tried in a session that asks before each write |
| R4 | Risk | The agent runs as the user, so it can write the review's approval record or the run's state. `exec` guards against an agent's mistakes, not a hostile one; the agent's own permission settings are the limit. Stated in `docs/security.md`. | High | Accepted; no fix inside prereview |
| R5 | Risk | The agent's commits are pushed as they are, and the approval covers only the last one's tree. `exec` refuses a merge and any commit that holds something other than the approved state of a file, so the history gap is closed. It cannot tell whether a commit hook was skipped. Stated in `docs/cli.md` and `docs/security.md`. | Low | Accepted 2026-12-06 by the user's decision |
| R6 | Risk | Headless, the agent that answers comments on the goal or plan runs in `auto` mode before the goal is approved. It gets the comments and the draft, not the task's text, but a draft made from a hostile issue could steer it. Making it read-only would stop it marking comments done. Stated in `docs/security.md`. | Medium | Accepted for milestone 1; raised by the security review of Phase 5 |
| Q5 | Question | After **Change the goal** at a pause, should a run with an approved plan go straight back to the stage it paused at, without a second plan review? | Medium | Answered by Q10: a goal change does not repeat passed stages |
| Q9 | Question | Order of the goal and the plan. | High | Decided 2026-12-06: the plan and its acceptance criteria are drafted first, then the goal, and both are reviewed on one page, goal on top. A goal line must still be true if the approach changed. The approval locks the goal, not the plan. Not built: milestone 2 |
| Q10 | Question | Changing an approved goal. | High | Decided 2026-12-06: the goal can be changed, and changing it is a normal action, not a way out of a pause. The reviewer can change it at any stop, and the agent can propose a change, which takes effect only when the reviewer approves it. A change does not send the run back through stages it has passed, and checks run again against the new goal. This answers Q5. Not built: milestone 2 |
| Q6 | Question | One run page with a timeline at a stable address, in place of a review on a new port at each stop. Do the goal, plan and code reviews stay separate sessions beside it? | High | Open: the reviewer wants to design it first. Milestone 2 |
| Q7 | Question | After the pull request is open, the run watches it. It fixes what review bots ask for. It brings replies, and anything that needs judgment, to the reviewer in a prereview review. It repeats until the pull request is approved or a limit of rounds is reached. Every reply to a person is reviewed before it is posted. A fix that only answers a bot is pushed without review (both decided 2026-12-06). | High | Open: asked for by the reviewer on 2026-12-06; needs its own plan before it is built |
| Q4 | Question | The commands in an approved goal run unless the reviewer answers **Run nothing**. Should they need an explicit **Run them** instead? | Medium | Decided 2026-12-05: they run unless the reviewer says no. Approving the goal approves its commands, and the approval is bound to the exact text |
| A6 | Assumption | `--append-system-prompt-file` and `--max-budget-usd` behave under `/goal` as they do for a plain prompt. | Medium | Holds: the goal run read a word given only in the system prompt file |
| A3 | Assumption | `--permission-mode plan` lets the agent read the repository and return text under `-p`. | Medium | Holds; it also refuses to write, so the draft's reply is saved by `exec` |
| A1 | Assumption | `~/.local/state` is right on macOS and Windows; `PREREVIEW_HOME` should move it. | Medium | Wrong: prereview already keeps per-user records in `library.Dir()` (`links.go`), which works on all three. Runs go there |
| A2 | Assumption | A review of a file outside any repository (`goal.md` in the run directory) gets its own store beside it. | Medium | Holds (`storeDirFor`, `store_dir.go:44`); Phase 2's browser test exercises it |
| A7 | Assumption | An agent inside a goal run can call `prereview done` and `reply` against the code review's store while `exec` holds `watch`. | Medium | Holds (`TestE2E_ExecHeadless`): `exec` is between `watch` calls while the batch's agent runs |
| R2 | Risk | `/goal` belongs to Claude Code and can change. The headless agent checks `claude --version` at start and fails with one clear line. | Medium | Not built: only the binary's presence is checked. A build on a Claude Code without `/goal` pauses the run |
| Q2 | Question | Where a run lives when the laptop sleeps. `resume` covers it; a scheduled resume may be wanted. | Low | Deferred to milestone 4 |

## Known gaps

- **Lines no check covers.** A "done when" line without a command is judged by
  the evaluator from the transcript, then by the reviewer. Nothing in this
  milestone flags a weakened test or a new lint suppression for them; that is
  the decisions brief, milestone 3.

- **What the build teaches has no way back into the plan.** An approval is tied
  to the plan's exact text, so the agent cannot update an approved plan. In the
  first real run the code differed from the plan in three places, and the
  reviewer saw that only because a goal change forced a second plan review.
  The agent's decisions list covers part of this; the rest is milestone 3.
- **The run ends at the pull request.** A fix pushed to the open pull request,
  the merge and the cleanup are outside it, with none of its guards. That is
  milestone 4.

## Later milestones

Each gets its own plan when the one before it lands.

| Milestone | Delivers | From |
|---|---|---|
| 2: the run page and an adaptable goal | One page per run, at one address, with a timeline. Plan and goal reviewed together; the goal can be changed at any stop | Q6, Q9, Q10 |
| 3: the decisions brief | What only a person can rule on, found by `exec` and shown at the code review | Q8 |
| 4: pull request to merge | The run stays on the pull request through review comments, merge and cleanup | Q7 |
| 5: other agents, headless | Codex and Hermes started headless; in a session they already work | |

The order changed after the first real run. The run page moved to the front,
because not seeing the run cost the reviewer more than any missing feature.
Q5 (skip the second plan review after a goal change) is small enough to settle
inside milestone 2.

## Out of scope

- A chat gateway (Telegram, Slack). Replies come through the review page.
- An agent loop, memory or tools of prereview's own.
- Any model call from prereview.

## Appendix: what the agents' docs say

Checked on 2026-12-05. Claude Code's flags were also read from `claude --help`
(2.1.337) on this machine.

| Claim | Verdict | Source |
|---|---|---|
| Claude Code: `/goal <condition>` keeps working until the condition holds | Confirmed | [goal](https://code.claude.com/docs/en/goal) |
| `claude -p "/goal …"` runs the loop to completion in one invocation | Confirmed | [goal](https://code.claude.com/docs/en/goal) |
| A small model judges the condition from the conversation and runs nothing | Confirmed | [goal](https://code.claude.com/docs/en/goal) |
| No turn cap; a clause such as "or stop after 20 turns" bounds it. The loop also stops after several turns with no tool use | Confirmed, with the addition | [goal](https://code.claude.com/docs/en/goal) |
| A goal is restored on `--resume`; its turn count and timer reset | Confirmed, with the addition | [goal](https://code.claude.com/docs/en/goal) |
| The condition can be up to 4,000 characters | Confirmed | [goal](https://code.claude.com/docs/en/goal) |
| Verdicts are "Met" and "Impossible"; a third ending is "Goal cleared after an unrecoverable error" | Corrected | [goal](https://code.claude.com/docs/en/goal) |
| The goal outcome appears in `stream-json` | Not found | [headless](https://code.claude.com/docs/en/headless) |
| `--permission-mode` takes `default`, `acceptEdits`, `plan`, `auto`, `dontAsk`, `bypassPermissions` | Confirmed | [cli-reference](https://code.claude.com/docs/en/cli-reference), read in part |
| Codex CLI: `/goal` since 0.128.0, with pause, resume and clear | Confirmed | [release notes](https://github.com/openai/codex/releases/tag/rust-v0.128.0) |
| Codex: `/goal` under `codex exec` | Not found | `codex-rs/exec/src/lib.rs`, read in part |
| Hermes: `/goal`, gate commands that must exit 0, 20 turns by default, not over ACP | Confirmed | [goals](https://hermes-agent.nousresearch.com/docs/user-guide/features/goals) |
| Hermes: `/goal` without a terminal | Not found | [goals](https://hermes-agent.nousresearch.com/docs/user-guide/features/goals) |
| Gemini CLI, aider, opencode: no goal feature | Confirmed | [Gemini](https://geminicli.com/docs/reference/commands/), [aider](https://aider.chat/docs/usage/commands.html), [opencode](https://opencode.ai/docs/tui/) |
| cursor-agent: a `/goal` command | Unresolved; search snippet only | |
