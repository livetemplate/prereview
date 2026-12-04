# Plan: `prereview exec` — drive an agent from a prompt to a merged pull request

`prereview exec` takes a prompt or a URL, has the agent draft a goal, and hands the
approved goal to the agent's own goal feature (`/goal` in Claude Code, Codex and
Hermes), which keeps the agent working until the goal's condition is met. `exec`
then carries the change through review to a merged pull request. The reviewer is
called in only at judgment points, by a notification that carries the review link.
prereview stays what it is, a surface for human judgment: `exec` adds the runner
around it and calls no model itself.

```bash
prereview exec "login fails after token refresh"
prereview exec https://github.com/acme/app/issues/412
prereview exec --resume            # pick a stopped run back up
```

Status: design only. Nothing here is built.

## Scope

1. **Input**: a prompt, or a URL to an issue, a pull request or a doc.
2. **Goal**: the agent drafts a completion condition, the reviewer approves it,
   and it is locked.
3. **Drive loop**: the approved condition is passed to the agent's native goal
   feature, which owns the loop. `exec` runs a loop of its own only for agents
   that have no such feature.
4. **Judgment points**: goal, plan, decisions and code, imported pull request
   comments, merge. Each one sends a notification with the review link.
5. **Full lifecycle**: branch, pull request, CI, review comments, merge, cleanup.

### Out of scope

- A chat gateway (Telegram, Slack). `--notify` posts to a webhook; replies come
  through the review UI, not through chat.
- An agent loop, memory or tools of prereview's own. `exec` runs an installed
  agent CLI.
- Any model call from prereview. The "no API key" property holds.

## Lifecycle

| # | Stage | Who | Notified |
|---|---|---|---|
| 1 | Prompt or URL; fetch the URL | `exec` | |
| 2 | Draft the goal condition | Agent | Yes: "goal ready" |
| 3 | **Approve the goal** | Reviewer | |
| 4 | Draft the plan (skipped for small tasks) | Agent | Yes: "plan ready" |
| 5 | **Approve the plan** | Reviewer | |
| 6 | `exec` starts the agent with `/goal <condition>`; the agent implements, tests and lints until its goal evaluator says the condition is met, or an exit condition is hit; `exec` then re-runs the condition's commands itself | Agent, `exec` | Only on a question, or when the run pauses on an exit condition |
| 7 | **Rule on the decisions brief, then review the code** (one visit) | Reviewer | Yes: "N things need you" |
| 8 | Fix the reviewer's comments; back to 7 until approved | Agent | Yes, per finished batch |
| 9 | Commit, push, open the pull request | `exec` | |
| 10 | Wait for CI; on failure the agent fixes and pushes | `exec`, agent | Only if the brief is non-empty or the agent is stuck |
| 11 | Import new pull request comments | `exec` | Yes: "N new comments on the PR" |
| 12 | **Rule on those comments**; the agent applies the decisions and replies on the pull request; back to 10 | Reviewer, agent | |
| 13 | **Approve the merge** | Reviewer | Yes: "ready to merge" |
| 14 | Merge, delete the branch, remove the worktree | `exec` | Yes: "merged" |

Stages 8, 10 and 12 are goal runs too, with the original condition plus the new
work ("and every open review comment is marked done", "and CI is green"), so a late
fix cannot break the goal unnoticed.

## The goal

The goal is not the plan. The goal says **what must be true when the work is
finished, and when to give up**. The plan says how to get there, has its own
optional gate (stages 4 and 5), and never goes into the condition. A goal with
steps in it is rejected at the goal gate.

The goal is a **completion condition**: a short text that an agent's goal feature
can evaluate after every turn. The agent drafts it from the prompt or URL, the
reviewer edits and approves it in prereview, and `exec` passes it to the agent
verbatim.

It has exactly three parts:

1. **Done when**: two to five conditions, each one checkable as true or false
   from a command's output or from the diff. No "improve", "clean up" or "handle
   properly".
   - "`go test ./auth/...` exits 0, and the output is shown."
   - "A failed token refresh retries once, then signs the user out; a test named
     `TestRefreshRetriesOnce` covers it."
2. **Must stay true**: what the agent may not do to get there.
   - "No test in `auth/` is deleted, skipped or loosened."
   - "No file outside `auth/` changes."
3. **Stop and ask when**: the exit conditions. The agent stops working, says
   which one it hit and what it tried, and waits.
   - a "done when" condition cannot be met without breaking a "must stay true"
     rule;
   - the same check has failed three times in a row with no new approach left;
   - the work needs something the agent does not have: a credential, a decision,
     access to another repository;
   - 20 turns have passed.

`exec` adds the last part itself if the draft lacks it, so every goal has an exit.

The goal is kept in `<STORE>/goal.md` only so prereview has something to render
and comment on at the goal gate, and so `--resume` can find it. Limit: 4,000
characters, Claude Code's cap for a condition.

### When the agent stops and asks

A goal run ends in one of three ways, and only the first moves the run forward:

| Outcome | What the agent's goal feature reports | What `exec` does |
|---|---|---|
| Met | Claude Code: "achieved". Hermes: `done`. | Re-runs the commands, then goes to the code gate |
| Stopped on an exit condition | Claude Code: "impossible", goal cleared as failed. Hermes: `blocked`. | **Pauses the run** and notifies: "paused: <the agent's reason>" |
| Error or timeout | Process exit, or `exec`'s own timeout | Pauses the run the same way, with the error |

A paused run is a judgment point. The review opens on whatever the agent has
changed so far, with the agent's reason at the top and a question from
`prereview ask`:

- **Give instructions**: the reviewer's answer is sent to the same agent session
  (resumed by its session id, so the agent keeps its context) and the goal run
  restarts.
- **Change the goal**: back to the goal gate with the current text.
- **Abandon**: the branch and worktree are kept for inspection; nothing is merged.

Nothing happens while a run is paused. `exec` does not retry on its own.

### Native goal features, by agent

| Agent | Goal feature | Headless | Notes |
|---|---|---|---|
| Claude Code | `/goal <condition>` | Confirmed: `claude -p "/goal …"` runs the loop to completion in one invocation | A separate small model judges the condition from the transcript after each turn. It cannot run commands, so the agent must show the check's output. No hard turn cap; a "stop after N turns" clause bounds it. An active goal is restored on `--resume`. |
| Codex CLI | `/goal <outcome>` (0.128.0+) | Not confirmed for `codex exec` | Also `pause`, `resume`, `clear`; has a budget-limited state. |
| Hermes Agent | `/goal <text>`, `/goal gate add <cmd>` | Not documented | Gates are shell commands that must exit 0 before the goal can complete, which maps directly onto command checks. Default 20 turns (`goals.max_turns`). Not available over ACP. |
| Gemini CLI | None found | | `exec` fallback loop |
| aider | None found | | `exec` fallback loop; `--test-cmd`/`--auto-test` covers command checks |
| opencode | Community plugins only; native support unconfirmed | | `exec` fallback loop |
| cursor-agent | Reported, not confirmed | | `exec` fallback loop until confirmed |

Sources: Claude Code, Codex and Hermes rows are from each project's own docs
(December 2026). The rest could not be confirmed and need a check before Phase 5.

### The fallback loop

For an agent with no goal feature, `exec` does the same job from outside: invoke
the agent, run the condition's commands, and re-invoke with the failures until
they pass or the turn limit is reached. It only handles command checks; a
condition that needs judgment is left to the code gate.

## Guards

- **`exec` verifies a "met" verdict.** The agent's goal evaluator reads the
  transcript and cannot run anything. When a goal run ends as met, `exec` runs the
  condition's commands itself before it calls the reviewer. A mismatch sends the
  agent back with the real output.
- **The goal is locked once approved.** `exec` records a hash of the condition
  and of every test file it names. A change to any of them goes into the
  decisions brief.
- **Every goal has an exit.** The condition always carries "stop and ask when"
  clauses, including a turn limit (default 20), and `exec` enforces a wall-clock
  timeout on the process. A run that ends any way but met is paused for the
  reviewer's instructions; `exec` never retries on its own.
- **The goal is not the plan.** The goal gate rejects a condition that lists
  steps, or that has a "done when" line with no way to check it.
- **Merge needs a tap by default.** `--auto-merge` skips stage 13 and uses
  GitHub's own auto-merge, so branch protection still applies.
- **Other people's comments go through the reviewer.** The agent never acts on an
  imported pull request comment until the reviewer has ruled on it. Anyone who can
  comment on the pull request could otherwise steer the agent.

## The decisions brief

Built by `exec` from the diff before stage 7, filed as annotations at the top of
the review. It lists what only a human can rule on:

- tests the agent edited, loosened, skipped or deleted;
- lint or type-check suppressions it added;
- changes to the goal or to a test file the condition names;
- changed lines no test executes (needs a coverage run; later phase);
- a goal that ended unmet or "impossible", with the evaluator's reason, as a
  question with options.

Lint output and test failures the agent can fix are never shown. They are fixed
inside the goal run before the reviewer is called.

## What exists and what is new

Checked against the code on this branch.

| Need | Today | Gap |
|---|---|---|
| Review session with a JSON event stream | `prereview --agent`, `prereview watch` (`events.jsonl`: `ready`, `snapshot`, `files_changed`, `end`) | None |
| Approval signal | `end` event with `"approved": true` | **Approve and end** stops the server, so `exec` starts a new session per gate |
| Agent asks a question | `prereview ask` appends to `questions.jsonl` | Not in the event log; `exec` must watch the file to notify |
| Agent reports "done" | `prereview status` writes `llm-status.json` | Not in the event log; `exec` must watch the file to notify |
| Reviewer comments reach the agent | `snapshot` events | `exec` starts one goal run per batch, which gives every agent multi-round reviews, not only Claude Code |
| Import remote comments | `prereview import` | Anchors by quoted text for docs; a pull request's line comments need `from_line`/`to_line`/`side` in the payload |
| Work until a condition holds | The agent's own `/goal` (Claude Code, Codex, Hermes) | `exec` only formats the condition and reads the outcome; fallback loop for the rest |
| Headless agent run | None | New: one spawner per client, extending `clientTargets()` in `clients.go` |
| Notifications | None | New: `--notify <webhook>` |
| Run state and resume | None | New: `<STORE>/exec.json` (stage, branch, pull request number, agent session id, hashes) |
| GitHub: pull request, CI status, comments, merge | None | New: through the `gh` CLI, polled |
| Decisions brief | None | New |

## Architecture

- **`exec` is a state machine**, one state per lifecycle stage. Every transition
  is written to `exec.json` before it is acted on, so `--resume` continues from
  the last completed stage after a crash, a reboot or a day's wait on a teammate.
- **Sessions are opened on demand.** Between judgment points no server runs.
  `exec` starts `prereview --agent` on the right target (the goal file, the plan
  file, the worktree) and stops when the `end` event arrives.
- **The agent owns the work loop; `exec` owns the review loop.** Inside a goal
  run the agent's goal feature decides when to stop. Between runs `exec` blocks
  on `watch`, and each batch of comments becomes the next goal run. The agent is
  never asked to block on a stream.
- **One driver per agent**, with two methods: start a goal run with a condition,
  and report how it ended (met, unmet, impossible, error). The Claude Code driver
  reads `--output-format stream-json`; the fallback driver wraps the loop above.
- **One worktree per run**, on a branch named from the goal, so several runs can
  go in parallel and the reviewer's own checkout is untouched.
- **The notifier is one function**: stage, a one-line summary, the review URL.
  First transport is a webhook POST (works with ntfy and Slack incoming webhooks).
  With no `--notify`, it prints to the terminal.

## Implementation phases — progress tracker

### Phase 1 — `exec` to an open pull request (Claude Code only)
- [ ] `exec` verb, prompt or URL input, URL fetch for GitHub issues
- [ ] `exec.json` state file and the stage machine
- [ ] Worktree and branch per run
- [ ] Claude Code driver: `claude -p "/goal …"`, outcome parsed from `stream-json`
- [ ] Goal gate: agent drafts the condition, session on `goal.md`, approve
- [ ] Plan gate, with `--no-plan`
- [ ] Code gate: session on the worktree, one goal run per comment batch
- [ ] `--notify <webhook>`; watch `questions.jsonl` and `llm-status.json`
- [ ] Commit, push, open the pull request

### Phase 2 — goal guards
- [ ] Extract the condition's commands; re-run them after a "met" verdict
- [ ] Goal gate checks: three parts present, every "done when" line checkable, no steps
- [ ] "Stop and ask when" added to every condition; process timeout
- [ ] Paused state: notify with the agent's reason, ask, resume the same session with the answer
- [ ] Condition and named-test hashes
- [ ] Session id in `exec.json`, so `--resume` restores an active goal

### Phase 3 — the decisions brief
- [ ] Detect edited, skipped and deleted tests, and added suppressions
- [ ] File the brief as annotations at the top of the review
- [ ] Carry the original condition into every later goal run

### Phase 4 — pull request to merge
- [ ] `--resume`
- [ ] Poll CI; send failures to the agent
- [ ] Line-anchored `prereview import`; import pull request comments
- [ ] Reviewer rules on imported comments; agent replies on the pull request
- [ ] Merge gate, `--auto-merge`, branch and worktree cleanup

### Phase 5 — reach
- [ ] Codex and Hermes drivers on their native `/goal` (confirm headless support first)
- [ ] Fallback-loop driver for Gemini, aider, opencode, cursor-agent
- [ ] Coverage of changed lines in the brief
- [ ] Other URL kinds (Google Docs, Linear, plain web pages)

## Verification

- Unit tests per phase against a temp store and a fake agent (a script that
  follows the protocol), so no test needs a model or a key.
- The stage machine is tested by killing `exec` after each transition and
  resuming.
- GitHub calls go through an interface with a fake in tests.
- One chromedp e2e per gate: the notification URL opens the right target, and
  **Approve and end** advances the run.
- `GOWORK=off go test ./...` and `make tmpl-check` before each commit; any
  template change follows the rules in `CLAUDE.md`.

## Risks

- **Cost.** A goal run on an unreachable condition spends money, and Claude
  Code's turn clause is advice to the evaluator, not a hard cap. The process
  timeout is the hard limit; a spend limit would need usage data from each CLI.
- **The goal feature is not ours.** Its syntax, limits and output format belong
  to each agent and can change between versions. Each driver should check the
  CLI version at start and fail with a clear message. In Claude Code, `/goal` is
  off when hooks are disabled by managed settings.
- **Headless agents differ.** Flags, permission models and exit behaviour vary by
  CLI and change between versions. Phase 1 is Claude Code only for that reason.
- **Unattended permissions.** A headless agent that can run any command in a
  worktree is a wider grant than an interactive one. The spawner should pass each
  CLI's narrowest workable permission mode. Claude Code's docs name
  `--permission-mode auto` for unattended runs; the others have not been checked.
- **A transcript-only evaluator can be wrong.** It sees what the agent printed,
  not the repo. `exec` re-running the commands covers command checks; anything
  else in the condition is only really checked at the code gate.
- **Long waits.** A run parked on a teammate's review holds a worktree and a
  branch. `exec` needs a `list` and an `abandon` before Phase 4 ships.
- **Notification content.** A webhook body leaves the machine. It should carry
  the stage and a count, not code or comment text.

## Open decisions

1. **Where runs live when the machine sleeps.** A laptop that closes mid-run
   stops CI polling. `--resume` covers it, but a remote box or a scheduled
   `--resume` may be wanted.
2. **Plan gate default.** On for every run with `--no-plan` to skip, or inferred
   from the size of the goal.
3. **Merge method.** Squash, merge commit or rebase; default to the repository's
   own setting if `gh` exposes it.
