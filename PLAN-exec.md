# Plan: `prereview exec` — drive an agent from a prompt to a merged pull request

`prereview exec` takes a prompt or a URL, has the agent draft a goal, and then
drives the agent until that goal is met and the change is merged. The reviewer is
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
2. **Goal**: the agent drafts it, the reviewer approves it, and it is locked.
3. **Drive loop**: the agent works until every acceptance criterion passes, or a
   round budget runs out.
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
| 2 | Draft the goal file | Agent | Yes: "goal ready" |
| 3 | **Approve the goal** | Reviewer | |
| 4 | Draft the plan (skipped for small tasks) | Agent | Yes: "plan ready" |
| 5 | **Approve the plan** | Reviewer | |
| 6 | Implement, run tests and linters, check the criteria; repeat until all pass | Agent, `exec` | Only on a question, or when the budget runs out |
| 7 | **Rule on the decisions brief, then review the code** (one visit) | Reviewer | Yes: "N things need you" |
| 8 | Fix the reviewer's comments; back to 7 until approved | Agent | Yes, per finished batch |
| 9 | Commit, push, open the pull request | `exec` | |
| 10 | Wait for CI; on failure the agent fixes and pushes | `exec`, agent | Only if the brief is non-empty or the agent is stuck |
| 11 | Import new pull request comments | `exec` | Yes: "N new comments on the PR" |
| 12 | **Rule on those comments**; the agent applies the decisions and replies on the pull request; back to 10 | Reviewer, agent | |
| 13 | **Approve the merge** | Reviewer | Yes: "ready to merge" |
| 14 | Merge, delete the branch, remove the worktree | `exec` | Yes: "merged" |

The criteria are re-checked after every CI fix and every review fix (stages 8, 10
and 12), so a late change cannot break the goal unnoticed.

## The goal file

Written by the agent to `<STORE>/goal.md`, reviewed in prereview as a rendered
Markdown file, approved with **Approve and end**.

- **Outcome**: one sentence.
- **Acceptance criteria**, each one of two kinds:
  - a **command** that must exit 0 (a named test, a build), run by `exec`;
  - a **yes/no question** about the change, answered by a judge.
- **Out of scope**: what the change must not touch.

## Guards

- **The agent does not grade its own work.** Command criteria are run by `exec`,
  not reported by the agent. A question criterion is judged by a fresh agent
  invocation that sees only the goal and the diff, not the working session.
- **The goal is locked once approved.** `exec` records a hash of the goal file
  and of every test file a criterion names. A change to any of them goes into the
  decisions brief.
- **There is a round budget.** Default 5 rounds of stage 6. When it runs out,
  `exec` asks the reviewer with `prereview ask`: keep going, change the goal, or
  abandon.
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
- changes to the goal file or to a file a criterion names;
- changed lines no test executes (needs a coverage run; later phase);
- failures the agent could not resolve, as a question with options.

Lint output and test failures the agent can fix are never shown. They are fixed
in stage 6 before the reviewer is called.

## What exists and what is new

Checked against the code on this branch.

| Need | Today | Gap |
|---|---|---|
| Review session with a JSON event stream | `prereview --agent`, `prereview watch` (`events.jsonl`: `ready`, `snapshot`, `files_changed`, `end`) | None |
| Approval signal | `end` event with `"approved": true` | **Approve and end** stops the server, so `exec` starts a new session per gate |
| Agent asks a question | `prereview ask` appends to `questions.jsonl` | Not in the event log; `exec` must watch the file to notify |
| Agent reports "done" | `prereview status` writes `llm-status.json` | Not in the event log; `exec` must watch the file to notify |
| Reviewer comments reach the agent | `snapshot` events | `exec` re-invokes the agent once per batch, which gives every agent multi-round reviews, not only Claude Code |
| Import remote comments | `prereview import` | Anchors by quoted text for docs; a pull request's line comments need `from_line`/`to_line`/`side` in the payload |
| Judges | `prereview judge`, one rubric per file | A goal criterion is judged per change, not per file |
| Headless agent run | None | New: one spawner per client, extending `clientTargets()` in `clients.go` |
| Notifications | None | New: `--notify <webhook>` |
| Run state and resume | None | New: `<STORE>/exec.json` (stage, branch, pull request number, round, hashes) |
| GitHub: pull request, CI status, comments, merge | None | New: through the `gh` CLI, polled |
| Decisions brief | None | New |

## Architecture

- **`exec` is a state machine**, one state per lifecycle stage. Every transition
  is written to `exec.json` before it is acted on, so `--resume` continues from
  the last completed stage after a crash, a reboot or a day's wait on a teammate.
- **Sessions are opened on demand.** Between judgment points no server runs.
  `exec` starts `prereview --agent` on the right target (the goal file, the plan
  file, the worktree) and stops when the `end` event arrives.
- **`exec` owns the loop.** It blocks on `watch`, and for each batch of comments
  it invokes the agent headless with the batch and the protocol instructions. The
  agent is never asked to block on a stream.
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
- [ ] Headless Claude Code spawner
- [ ] Goal gate: agent drafts `goal.md`, session on it, approve
- [ ] Plan gate, with `--no-plan`
- [ ] Code gate: session on the worktree, `exec`-owned comment loop
- [ ] `--notify <webhook>`; watch `questions.jsonl` and `llm-status.json`
- [ ] Commit, push, open the pull request

### Phase 2 — the drive loop
- [ ] Parse criteria from `goal.md`; run command criteria
- [ ] Per-change judge for question criteria, in a fresh agent invocation
- [ ] Round budget and the out-of-budget question
- [ ] Goal and named-test hashes

### Phase 3 — the decisions brief
- [ ] Detect edited, skipped and deleted tests, and added suppressions
- [ ] File the brief as annotations at the top of the review
- [ ] Re-check criteria after every fix

### Phase 4 — pull request to merge
- [ ] `--resume`
- [ ] Poll CI; send failures to the agent
- [ ] Line-anchored `prereview import`; import pull request comments
- [ ] Reviewer rules on imported comments; agent replies on the pull request
- [ ] Merge gate, `--auto-merge`, branch and worktree cleanup

### Phase 5 — reach
- [ ] Spawners for Codex, Gemini, opencode, aider, cursor-agent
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

- **Cost.** A drive loop on an unreachable goal spends money. The round budget is
  the only limit in this plan; a spend limit would need usage data from each
  agent CLI.
- **Headless agents differ.** Flags, permission models and exit behaviour vary by
  CLI and change between versions. Phase 1 is Claude Code only for that reason.
- **Unattended permissions.** A headless agent that can run any command in a
  worktree is a wider grant than an interactive one. The spawner should pass each
  CLI's narrowest workable permission mode; which mode that is has not been
  checked.
- **Self-grading.** A fresh judge invocation is still the same model family as
  the worker. The code gate is the real check; the judge only saves round trips.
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
