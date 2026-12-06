# Plan: `prereview exec`, milestone 2

State: `Done: nothing. Next: the reviewer rules on this plan, then Phase 1's audit.` Tracked in [#310](https://github.com/livetemplate/prereview/issues/310).

Milestone 1 takes an issue to a pull request ([PLAN-exec.md](PLAN-exec.md)). Its first real run cost nine stops, two dead ends and three unguarded steps after the pull request ([PLAN-exec-learnings.md](PLAN-exec-learnings.md)). This milestone fixes those:

1. **One review for the plan and the goal**, and a goal you can change.
2. **One page per run**, at one address.
3. **The run stays on the pull request**: review comments, CI, merge and cleanup.

What you will run and see:

```text
$ prereview exec --agent https://github.com/acme/app/issues/412
RUN    r-7f3a   page http://devbox.ts.net:4180/?token=…     (this address stays)
PLAN   drafted, with its goal. Review both on the run page.
...
PR     https://github.com/acme/app/pull/431
WATCH  claude[bot]: 2 findings → 1 fixed and pushed, 1 needs you
WATCH  a reply to @sam is drafted. Review it on the run page.
DONE   merged; worktree and branch removed
```

## Decisions

### The plan and the goal

- The agent drafts the plan and its acceptance criteria first, then the goal. Both are one review, goal on top.
  alternative: goal first, then plan, in two reviews (milestone 1).
  because: a goal written first has to guess how far to go. One review also removes a stop.
- The approval locks the goal, not the plan. The agent may change the plan while it builds, and each change is a decision it asks at the code review.
  alternative: lock both.
  because: in the real run the code left the plan in three places and the plan could not say so.
- A goal has four parts: **Done when**, **Must stay true**, **Constraints**, **Stop and ask when**. Constraints hold the limits on the work: scope, and limits the task or the reviewer sets.
  alternative: none considered.
- Every goal obeys these rules, checked at the review by the reviewer and stated in the draft task:
  - It states the outcome and the behaviour to keep, never how the work is built.
  - Each line is still true if a different approach is taken.
  - A constraint comes from the task or the reviewer. The agent invents none.
  - A behaviour is kept by naming its test. A file is named only when it must not change.
  - At most 15 lines of its own.
- The goal can be changed at any stop, from the run page. A change repeats no passed stage. The checks run again, and an earlier code approval no longer counts.
  alternative: **Change the goal** only at a pause, which sends the run back through the plan (milestone 1).
  because: decided by the user. The pause loop cost 45 minutes.
- The agent may propose a goal change and never make one. A proposal shows the old and new lines, and applies only when the reviewer approves it.
  alternative: the agent edits the goal and reports it.
  because: an agent could then loosen the goal until its own work passes.

```mermaid
flowchart LR
  P[Agent drafts plan and goal] --> R{One review}
  R -->|approved| B[Build]
  B -->|agent proposes a goal change| C{Reviewer rules on the diff}
  R -.->|reviewer changes the goal at any later stop| C
  C -->|approved| K[exec runs the checks again]
  C -->|rejected| B
  classDef agent fill:#268bd2,stroke:#268bd2,color:#fff
  classDef reviewer fill:#cb4b16,stroke:#cb4b16,color:#fff
  classDef tool fill:#586e75,stroke:#586e75,color:#fff
  class P,B agent
  class R,C reviewer
  class K tool
```

### The run page

- Each run has one address: a fixed port and token, kept in the run's folder for the run's life.
  alternative: a new address at each stop (milestone 1).
  because: today a review makes a new token at every launch (`newLaunchToken`), so every old link dies.
- A small run server holds that address. It shows the timeline and passes you to the current stop's review, which it runs behind itself.
  alternative: one review server that switches between stores.
  because: a review server binds one store for its life. If Phase 2's audit shows this cannot work, it stops and comes back to the reviewer.
- The page is a timeline: what happened, what is waiting for you, what comes next, and what your last answer did.

```text
┌──────────────────────────────┐
│ r-7f3a · token refresh       │
│                              │
│ ✔ Plan and goal   approved   │
│ ✔ Build           11 turns   │
│ ✔ Checks          3 passed   │
│ ● Code review     WAITING    │
│   [ Open the review ]        │
│ ○ Commit                     │
│ ○ Last review                │
│ ○ Pull request               │
│                              │
│ Goal · Plan · Decisions      │
│ [ Change the goal ]          │
└──────────────────────────────┘
```

### The pull request

- After opening the pull request the run watches it: comments, review states and check runs.
  alternative: end at the pull request (milestone 1).
  because: the bot's two real bugs, the unreviewed fix and the merge all happened outside the run.
- A fix that only answers a bot is committed and pushed without a review. Everything else comes to the reviewer. A reply to a person is posted only after the reviewer approves it.
  alternative: review every push.
  because: decided by the user. It is the one exception to "nothing is pushed without approval".
- A **bot** is a login on an allowlist in the run's settings, empty by default. `user.type == "Bot"` alone is not enough.
  alternative: trust every account GitHub marks as a bot.
  because: anyone can install a bot that comments on a public repository, and this is the door to an unreviewed push.
- A listed bot's fix is pushed by itself when the goal is unchanged, its checks pass and no locked file changed. Its size and files are not limited. If one of the three fails, it comes to the reviewer.
  alternative: also limit it to the pull request's files, no test or CI edits, and 40 lines.
  because: decided by the user.
- The run ends when the reviewer merges from the run page, or the pull request is merged or closed elsewhere. A GitHub approval is shown, not required.
  alternative: end when GitHub shows an approval.
  because: an author cannot approve their own pull request, and the test pull request never showed a review decision.
- In a session the agent runs `prereview exec watch <run>` in the background, which returns when there is something to do. Headless, `exec` waits itself. After a sleep or a restart, `exec resume` reads the pull request again.
  alternative: a daemon that polls on its own.
  because: nothing needs to run while nobody can act.

```mermaid
flowchart TD
  W[exec watches the pull request] --> N{New comment or failed check}
  N -->|bot on the list, small safe fix| F[Agent fixes] --> G[exec checks and pushes] --> W
  N -->|anything else| H[Agent drafts fix and reply] --> V{Reviewer approves}
  V -->|approved| S[exec pushes and posts] --> W
  W -->|reviewer merges| M[Merge, then remove worktree and branch]
  classDef agent fill:#268bd2,stroke:#268bd2,color:#fff
  classDef reviewer fill:#cb4b16,stroke:#cb4b16,color:#fff
  classDef tool fill:#586e75,stroke:#586e75,color:#fff
  class F,H agent
  class V reviewer
  class W,G,S,M tool
```

## Files

| Path | Change |
|---|---|
| `internal/execrun/run.go` | New stages `watch`, `merge`; the plan stages run before the goal |
| `internal/execrun/goal.go` | The `Constraints` part; locks from backticked files in it and in "Must stay true" |
| `internal/execrun/actions.go` | One review for plan and goal; goal proposals and changes |
| `internal/execrun/prompts/` | Plan-then-goal drafts; the goal rules; `fix-comments.md` (new?) |
| `exec_cmd.go` | `exec goal`, `exec watch`, `exec serve` |
| `internal/execrun/runpage.go` (new?) | The run server: timeline, address, passing through to a review |
| `templates/runpage.tmpl` (new?) | The page. livetemplate only, no custom JavaScript |
| `server.go`, `token.go` | A review that takes the run's token from a file and sits behind the run server |
| `internal/execrun/forge.go` | Read comments, reviews and checks; reply; merge |
| `internal/execrun/watch.go` (new?) | The loop, the bot rule, the round limit |
| `docs/cli.md`, `docs/security.md`, `skill/` | The new verbs, the push exception, what a run page exposes |

## Assumptions to verify

- A1: a review can run behind the run server with its token cookie and WebSocket working (Phase 2).
- A2: `gh` gives every comment, review and check run the loop needs, with ids that survive edits (Phase 3).
- A3: a bot's findings arrive as one prose comment with no line numbers, as on client pull request 182, so the agent splits them (Phase 3).
- A4: the agent follows what it is told: short goal, decisions noted and asked, background watch (Phase 1's audit).

## Phases

### Phase 1 — plan and goal together, and a goal you can change

- **Audit:** a second real run on today's `main`. Record whether A4 holds.
- **Implementation:** stage order, one review, the Constraints part, `exec goal` for proposals and changes.
- **Acceptance:**
  - [ ] `/simplify`
  - [ ] `TestGoal_ParsesConstraints`; locks come from both parts
  - [ ] `TestPlanThenGoal_OneReview`: one approval covers the goal; a later plan edit does not stop the run
  - [ ] `TestGoalChange_RepeatsNoStage`: checks rerun, an old code approval no longer counts
  - [ ] `TestGoalProposal_NeedsApproval`: a proposal changes nothing until approved
  - [ ] `TestE2E_ExecPlanGoalReview`
- **Learn:**

### Phase 2 — the run page

- **Audit:** A1, with a throwaway probe. If it fails, stop and bring the other shape to the reviewer.
- **Implementation:** the run server, the stable address, the timeline.
- **Acceptance:**
  - [ ] `/simplify`
  - [ ] `TestRunPage_AddressSurvivesStops`: one URL serves two different stops
  - [ ] `TestRunPage_NeedsTheToken`: no token, no page; the review's origin check holds
  - [ ] `TestE2E_RunPage` at 390 px: refresh at each stop, with console, server log, WebSocket frames and HTML captured
- **Learn:**

### Phase 3 — the pull request loop

- **Audit:** A2 and A3 against a real pull request.
- **Implementation:** `Forge` reads and replies, `exec watch`, the bot rule, the round limit.
- **Acceptance:**
  - [ ] `/simplify`
  - [ ] `TestWatch_BotRule`: a changed goal, a failing check or a changed locked file stops the push; a login off the list is never auto-pushed
  - [ ] `TestWatch_ReplyNeedsApproval`
  - [ ] `TestWatch_RoundLimit` and `TestWatch_ResumeReadsAgain`: no comment is handled twice
  - [ ] `TestE2E_ExecWatch` against a fake `gh`
- **Learn:**

### Phase 4 — merge and cleanup

- **Audit:** what `gh pr merge` needs when checks are running or the branch is behind.
- **Implementation:** merge from the run page, remove the worktree and branch, update the pull request text first.
- **Acceptance:**
  - [ ] `/simplify`
  - [ ] `TestMerge_OnlyFromTheReviewer`; `TestMerge_CleansUp`
  - [ ] One real run from an issue to a merge, on a repository other than this one
- **Learn:**

## Constraints

- No commit or push without the reviewer's approval, except the bot rule above.
- The unreviewed push keeps every other guard: checks, goal lock, no stray commit, no force push over commits `exec` did not make, address as first approved.
- `exec` still calls no model. The reviewer's checkout is never touched.
- The run server binds like a review does: loopback or the tailnet, never public.
- A run started on milestone 1 can still be resumed or abandoned.

## Known gaps

- **The decisions brief** (what `exec` finds by itself: weakened tests, new suppressions) is not here. Headless, nobody asks the agent's noted decisions until it lands.
- **Release** stays outside the run.

## Defaults

| Setting | Default |
|---|---|
| Bot allowlist | empty: every bot fix is reviewed until you add a login |
| Rounds on a pull request | 5, then the run pauses and asks |
| Poll interval | 2 minutes |
| Quiet time before the run pauses and asks | 72 hours |
| Run page port | any free port, kept for the run |

## Risks

- **Prompt injection through a comment.** Comment text reaches an agent that can edit and, for a listed bot, push any file. The bounds are the allowlist, the goal's checks and its locked files. Checks cannot see a weakened test or a changed CI workflow, so both can reach the remote unreviewed. A listed bot that quotes a stranger's text carries it in.
- **A long-lived address is a long-lived token.** It dies with the run, and only listens on loopback or the tailnet.
