# Plan: `prereview exec`, milestone 2

State: `Done: Phases 1 to 4, committed locally and not pushed. Next: the reviewer audits with a real task from issue to merge, then a release.` Tracked in [#310](https://github.com/livetemplate/prereview/issues/310).

Milestone 1 takes an issue to a pull request ([PLAN-exec.md](PLAN-exec.md)). Its first real run cost nine stops, two dead ends and three unguarded steps after the pull request ([PLAN-exec-learnings.md](PLAN-exec-learnings.md)). This milestone fixes those:

1. **One review for the plan and the goal**, and a goal you can change.
2. **One page per run**, at one address.
3. **The run stays on the pull request**: review comments, CI, merge and cleanup.

What you will run and see:

```text
$ prereview exec --agent https://github.com/acme/app/issues/412
RUN    r-7f3a   page http://devbox.example:4180/?token=…     (this address stays)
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
- The goal can be changed at any stop. The reviewer asks the agent in a review, or picks it at a pause; a button on the run page is not built. A change repeats no passed stage. The checks run again, and an earlier code approval no longer counts.  
  alternative: **Change the goal** only at a pause, which sends the run back through the plan (milestone 1).  
  because: decided by the user. The pause loop cost 45 minutes.
- The agent may propose a goal change and never make one. A proposal shows the old and new lines, and applies only when the reviewer approves it.  
  alternative: the agent edits the goal and reports it.  
  because: an agent could then loosen the goal until its own work passes.

```mermaid
flowchart TD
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
- A link opens what is waiting for you, with a run header above it: the step, what you are looking at, and what **Approve and end** will do. The header opens the timeline, which is what the address shows when nothing waits.  
  alternative: always land on the timeline.  
  because: decided by the user. Landing on the timeline adds a tap at every stop, and in the second real run the goal review did not say it was a goal.

![A review with the run header above it](../mockups/run-page/run-header.png)
- The page is a timeline: what happened, what is waiting for you, what comes next, and what your last answer did.
- A page is pinned to its stop by its path (`/s/<id>/`), which its socket and posts use too. A request for any other id is refused.  
  alternative: pin by cookie.  
  because: a second tab would refresh the cookie, and an old tab could then approve a review its reader never saw.
- The timeline reloads itself every five seconds with a meta tag.  
  alternative: a livetemplate page with server updates.  
  because: it needs no script and no state, and nothing on it is typed into.
- The page keeps its port for the run, takes another if the port is gone, and stays up for an hour after the run closes.  
  alternative: stop with the run.  
  because: the last thing worth seeing is how it ended. *Chosen during the build; rule on it at the audit.*

The run page at phone width, drawn with prereview's own styles ([HTML mockup](../mockups/run-page/run-page.html)):

![The run page: a timeline with the code review waiting](../mockups/run-page/run-page.png)

### The pull request

- After opening the pull request the run watches it: comments, review states and check runs.  
  alternative: end at the pull request (milestone 1).  
  because: the bot's two real bugs, the unreviewed fix and the merge all happened outside the run.
- A fix that only answers a bot is committed and pushed without a review. Everything else comes to the reviewer. A reply to a person is posted only after the reviewer approves it.  
  alternative: review every push.  
  because: decided by the user. It is the one exception to "nothing is pushed without approval".
- A **bot** is any account GitHub marks as one (`user.type == "Bot"`).  
  alternative: only logins the reviewer lists.  
  because: decided by the user. Nothing to set up.
- A bot's fix is pushed by itself when the goal is unchanged, its checks pass and no locked file changed. Its size and files are not limited, with one exception: a change to a CI workflow or a hook file comes to the reviewer. So does a fix where one of the three fails.  
  alternative: also limit it to the pull request's files, no test or CI edits, and 40 lines.  
  because: decided by the user.
- The run ends when the reviewer approves the merge, a review stop reached from the run page, or when the pull request is merged or closed elsewhere. A GitHub approval is not required.  
  alternative: end when GitHub shows an approval.  
  because: an author cannot approve their own pull request, and the test pull request never showed a review decision.
- In a session the agent runs `prereview exec watch <run>` in the background, which returns when there is something to do. Headless, `exec` waits itself. After a sleep or a restart, `exec resume` reads the pull request again.  
  alternative: a daemon that polls on its own.  
  because: nothing needs to run while nobody can act.

```mermaid
flowchart TD
  W[exec watches the pull request] --> N{New comment or failed check}
  N -->|from a bot, checks pass| F[Agent fixes] --> G[exec checks and pushes] --> W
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
  - [x] `/simplify` (four angles; see Learn)
  - [x] `TestGoal_ParsesConstraints`; locks come from both parts
  - [x] `TestPlanThenGoal_OneReview`: one approval covers the goal; a later plan edit does not stop the run
  - [x] `TestGoalChange_RepeatsNoStage`: checks rerun, an old code approval no longer counts
  - [x] `TestGoalProposal_NeedsApproval`: a proposal changes nothing until approved
  - [x] `TestE2E_ExecPlanGoalReview`
- **Learn:**
  - The audit run (client issue 70, 2026-12-07, v0.40.0) went from issue to pull request 184 in 29 minutes. It had four stops, no pause, and the reviewer typed nothing but the command.
  - A4 holds in that run. The goal was 12 lines (the first run's was 23) and named no file. The plan was 54 lines. All 13 watches ran in the background. The agent noted three decisions and asked each on the code review.
  - One goal line was made up: "All tests that exist today pass without edits." The task did not ask for it. The rule "a constraint comes from the task or the reviewer" is not yet in the draft task.
  - Not exercised: a pause, a goal in the agent's way, a headless run.
  - The plan and the goal are two draft tasks and two files, shown on one page (`plan-and-goal.md`) and split again on approval. One file would not do: a plan's own "Constraints" section would be read as the goal's, and every plan edit would change the goal's hash.
  - A run started on the old order keeps it (`Run.PlanFirst`); the milestone 1 tests are now its tests.
  - Until the run page, the reviewer changes a goal by asking the agent in a review, which proposes it, or by **Change the goal** at a pause.
  - The security review found three faults, all fixed. Approving a goal change accepted a change already made to a protected file (`TestGoalChange_KeptLockIsNotRebaselined`). The change page's summary could differ from the goal it accepted (`TestGoalChange_StaleSummaryIsShownAgain`). The line between goal and plan was invisible (`TestPlanThenGoal_DividerIsVisibleAndPlanHidesNothing`).
  - `/simplify` left three larger reshapes for later. One is a shared type for the pages `exec` writes; the run header in Phase 2 may remove the banners. The others are a stage of its own for the combined approval, and one record for what an agent asks of a run.

### Phase 2 — the run page

- **Audit:** A1, with a throwaway probe. If it fails, stop and bring the other shape to the reviewer.
- **Implementation:** the run server, the stable address, the timeline, the run header on every stop.
- **Acceptance:**
  - [x] `/simplify` (see Learn)
  - [x] `TestE2E_RunPage` at 390 px. It checks the header on two kinds of review and the timeline between them. The address stays the same, and a tab from the first stop cannot end the second. Logs, sockets and HTML are captured on failure
  - [x] `TestRunPage_AddressSurvivesStops`: one URL serves two stops, and the earlier page's posts are refused
  - [x] `TestRunPage_NeedsTheToken`: no token, no page; a foreign origin is refused
- **Learn:**
  - A1 holds (probed 2026-12-07, probe deleted). One address served two reviews in turn, and a refresh after the switch opened a new socket that worked.
  - No review server needs changing. The run server checks its own token, then adds the current review's cookie to what it forwards, and the review is started with `--public-url` set to the run's address, as `TestE2E_PublicURLBehindProxy` already covers.
  - A review bound to loopback still prints private-network addresses as alternates, which is meant for people behind their own proxy. The page reaches a review by the address it is bound to.
  - Not built: **Change the goal** as a button on the run page. A change still comes from the agent's proposal or a pause, because something has to drive the run when the button is pressed.
  - The banners on the goal, plan and last review pages stay, though the run header now says the same above them. Removing them reopens code the security reviews checked.
  - `/simplify` left two things. The run page repeats the review's token and cookie rules, which would move to a shared package. And it uses one color scheme, not the reviewer's saved one.

### Phase 3 — the pull request loop

- **Audit:** A2 and A3 against a real pull request.
- **Implementation:** `Forge` reads and replies, `exec watch`, the bot rule, the round limit.
- **Acceptance:**
  - [x] `/simplify` (one review across both phases; see Learn)
  - [x] `TestWatch_BotFixPushesWithoutReview` and `TestWatch_BotRule`: one case per reason a bot fix goes to the reviewer
  - [x] `TestWatch_ReplyNeedsApproval`: a person called `claude` gets no unreviewed push, and nothing is posted before the approval
  - [x] `TestWatch_RoundLimitAndOthersCommits`: nothing handled twice, and no push over another's commit
  - [x] `TestE2E_ExecWatch` against a fake `gh`
- **Learn:**
  - A2 and A3 hold, checked on client pull requests 182 and 184. A bot posts one prose comment with no line numbers, and no review decision exists. The CLI shows the bot's login without `[bot]`, so a bot is told by the account's type alone.
  - Chosen during the build, for the audit. A reply to a bot is reviewed like a reply to a person. A comment edited in place counts as new. Only a round that pushes or asks counts to the limit. A goal with no command to run never pushes by itself. A failed check follows the bot rule.
  - A review of the commit found twelve faults, all fixed. The two worst lost things silently: untracked files at cleanup, where git was set to hide them, and a person's comment the agent did nothing about (`TestWatch_NothingIsDroppedSilently`, `TestMerge_HiddenUntrackedAndNewCommitsAreKept`).
  - The security review asked for a list of trusted bots. Not done: the reviewer decided any bot counts. Its other point is done, so the merge page shows what was pushed unreviewed.


### Phase 4 — merge and cleanup

- **Audit:** what `gh pr merge` needs when checks are running or the branch is behind.
- **Implementation:** merge from the run page, remove the worktree and branch, update the pull request text first.
- **Acceptance:**
  - [x] `/simplify` (one review across both phases; see Learn)
  - [x] `TestMerge_OnlyWhenApprovedThenCleansUp`, `TestMerge_KeepsAWorktreeWithOtherFiles`
  - [ ] One real run from an issue to a merge, on a repository other than this one
- **Learn:**
  - Merge is a review stop, not a button: a button needs a write path on the run page and something to drive the run.
  - The worktree is kept when it holds any file in no commit, ignored files too. A project with installed dependencies will keep its worktree.


## Constraints

- No commit or push without the reviewer's approval, except the bot rule above.
- The unreviewed push for a bot keeps every other guard: checks, goal lock, no stray commit, no force push over commits `exec` did not make, address as first approved.
- `exec` still calls no model. The reviewer's checkout is never touched.
- The run server binds like a review does: loopback or the private network, never public.
- A run started on milestone 1 can still be resumed or abandoned.

## Known gaps

- **The decisions brief** (what `exec` finds by itself: weakened tests, new suppressions) is not here. Headless, nobody asks the agent's noted decisions until it lands.
- **Release** stays outside the run.

## Defaults

| Setting | Default |
|---|---|
| Rounds on a pull request | 5, then the run pauses and asks |
| Poll interval | 2 minutes |
| Quiet time before the run pauses and asks | 72 hours |
| Run page port | any free port, kept for the run |

## Risks

- **Prompt injection through a comment.** Comment text reaches an agent that can edit and, for any bot, push any file. The bounds are the goal's checks and its locked files. Checks cannot see a weakened test, so one can reach the remote unreviewed. CI and hook files are excluded, because a pushed workflow can use the repository's secrets. A bot that quotes a stranger's text carries it in, and on a public repository anyone can write text for a bot to quote.
- **A long-lived address is a long-lived token.** It dies with the run, and only listens on loopback or the private network.
