# What the first real `prereview exec` run taught us

The run worked: issue [client#149](https://github.com/livetemplate/client/issues/149) became [pull request 182](https://github.com/livetemplate/client/pull/182), and every guard held. It also took three hours and nine stops where the design promised three or four, because the reviewer could not see where the run was or what their next move would do.

This file records the learnings from that run, on 2026-12-06, in an agent session. The fixes it names are on the branch `feat/exec-m1`. The plan is [PLAN-exec.md](PLAN-exec.md).

## The five things to take from it

1. **A goal must state the outcome, not the design.** The goal named files that must not change. The agent then learned the fix belonged in those files, three times, and each time either the reviewer had to decide or the agent bent the design around the file.
2. **The agent's decisions belong to the reviewer.** The agent settled design choices by itself, and judged an open review finding fine to merge. None of it was shown to the reviewer.
3. **The reviewer cannot see the run.** Each stop opened a new page on a new port. Nothing showed what had happened, what came next, or what an answer did. This cost more time than any bug.
4. **The run ends too early.** At the pull request the run was `done`. Everything after it happened outside the run: a reply to a review bot, a fix pushed with no review, the merge and the release.
5. **Nothing leaves the machine without a last look.** The run pushed straight after the agent's commit. The reviewer had not seen the commit message or the pull request text.

Learnings 1, 2 and 5 are fixed on the branch. Learnings 3 and 4 need a design first.

## What happened

Times are UTC.

| Time | Event |
|---|---|
| 11:54 | The run starts in a session, from the issue's address. |
| 11:55 | The goal is drafted: 23 lines, 326 words. The reviewer finds it too long. |
| 11:56 to 12:07 | The reviewer answers the checks question. It reads "queued" for ten minutes. A message typed to the agent waits behind a foreground `watch`. |
| 12:08 | The plan is drafted. The reviewer asks twice for the review link, which the agent described and did not show. |
| 12:25 | Another session overwrites the `prereview-dev` binary with a build that has no `exec`. |
| 12:29 | The reviewer approves the plan. `exec next` fails. The agent builds the fix anyway, outside the run, for 39 minutes. |
| 13:53 | The run continues with a binary under its own name, `prereview-exec`. |
| 13:56 | Pause 1: the fix edits a file the goal locks. |
| 14:00 to 14:43 | Four pause reviews. "Give instructions" then "End session" stops the run. "Carry on" pauses again, twice. "Change the goal" gets out. |
| 14:44 to 14:46 | The goal is approved again, then the plan again. |
| 14:47 | The checks pass. The code review opens, with four settled pause questions above the one that matters. |
| 14:53 | The reviewer approves and allows commit, push and pull request. |
| 14:55 | The agent commits; `exec` pushes and opens pull request 182. The run is `done`. |
| 15:09 | Outside the run: the agent replies to the review bot. Two of its five findings are real bugs in the fix. |
| 15:15 | Outside the run: the agent pushes a fix for both. It avoids `livetemplate-client.ts` because the goal said so. |
| 17:36 | Outside the run: the pull request is merged. The bot had asked for one finding to be settled first. |
| 17:45 | Outside the run: the release v0.29.2 is tagged and pushed. |

The reviewer made nine stops inside the run: goal, plan, four pauses, goal again, plan again, code. About 80 minutes went to the replaced binary and about 45 to the pause loop.

## What held

These are the parts of the design the run confirmed.

- **The approvals.** Each approval was tied to the hash of what the page showed. The run moved on the reviewer's approval every time, and never on the agent's word.
- **The lock.** The agent edited a protected file, and `exec` paused the run before it ran a single check.
- **The checks.** The agent changed code after its own last full test run. `exec` ran the goal's three commands itself on the final files, so that change was covered.
- **No commit before approval.** The agent made no commit until the reviewer allowed it, and the repository's commit hook ran on the commit.
- **The commit check.** `exec` pushed only after it confirmed the commit held exactly the approved files.
- **The run's state.** The run survived a broken binary, a usage limit and four pauses, and continued from its saved state each time.
- **The agent stopped when it should.** After the second failed "Carry on" it paused the run itself and said plainly why.

## All the learnings

Severity is how much the fault cost the reviewer. Status is one of: **Fixed** on the branch with a test, **Told** (an instruction to the agent, which only a real run can confirm), or **Open**.

### The goal and the plan

| # | What happened | What we learned | Severity | Status |
|---|---|---|---|---|
| 1 | The goal was 23 lines of several sentences each. | A goal is approved in a minute on a phone. Limit each part, each line and the file, and name what to leave out. | Medium | Told: `prompts/goal-draft.md` |
| 2 | The goal named files that must not change. `exec` locked them, and the fix needed them. | A goal states the outcome and the behaviour to keep, proved by a test. It does not say which files to edit or leave alone. | High | Told: `prompts/goal-draft.md` |
| 3 | The plan spent a section on how the run would pause. | A plan is about the work. The run's stages, pauses and reviews stay out of it. | Low | Told: `prompts/plan-draft.md` |
| 4 | The plan read as machine-written. | Drafts are written in plain English by default, from a rule set built into `exec`. | Medium | Told: `prompts/writing.md`, adapted from the Simple English skill |
| 5 | The code differed from the approved plan in three places. The agent could not update the plan, because the approval is tied to its exact text. | An approved plan has no path for what the build teaches. The reviewer saw the differences only because a goal change forced a second plan review. | Medium | Open: see 13 |

### The agent's decisions

| # | What happened | What we learned | Severity | Status |
|---|---|---|---|---|
| 6 | The agent built around the file it could not edit, and did not say the lock had shaped the design. | When the goal is in the way, the agent stops and says so. A workaround the reviewer has not seen is a decision made for them. | High | Told: `prompts/build.md` |
| 7 | The agent settled design choices, and later judged a review finding fine to merge. | The agent notes each decision it makes in `decisions.md`, and asks each one as a question with options at the code review. | High | Told: `prompts/build.md`, `prompts/code-review.md`. Open headless (tracker Q8) |
| 8 | The agent's list is its own report. | `exec` should find what it can by itself: tests edited or deleted, suppressions added. | Medium | Open: milestone 3, the decisions brief |

### Seeing the run

| # | What happened | What we learned | Severity | Status |
|---|---|---|---|---|
| 9 | The reviewer could not tell what had happened or what came next. | A run needs one page with a timeline of its stops, past and coming. | High | Open: to be designed (tracker Q6) |
| 10 | Every stop opened on a new port. Old links died, and the reviewer had to ask for the new one. | A run needs one address that stays the same, so a refresh shows the current stop. | High | Open: with 9 |
| 11 | The agent gave the link as link text, and a terminal shows only the text. | The address is shown in full on a line of its own. On the machine `exec` runs on, `exec` opens the browser. | Medium | Told for the address; Fixed for the browser (`--no-open` turns it off) |
| 12 | A foreground `watch` held the session, so the reviewer's message waited up to ten minutes. | The agent runs each `watch` in the background and ends its turn. | High | Told: `prompts/review.md`. The agent did this unprompted later in the run |

### Questions and pauses

| # | What happened | What we learned | Severity | Status |
|---|---|---|---|---|
| 13 | "Change the goal" at a pause sent the plan through its review again, with the work already done. | After a goal change, a run with an approved plan could go back to the stage it paused at. | Medium | Open: the reviewer decides (tracker Q5) |
| 14 | The answer to `exec`'s own question read "queued", as if the agent ignored it. | A question that `exec` reads for itself is not queue work. | Medium | Fixed: `NoWork` on a question set |
| 15 | At a pause, picking an answer did nothing until the reviewer also ended the review. | The answer is the decision. It moves the run on by itself. | High | Fixed: the pause ends on the answer |
| 16 | Nothing on the page said the answer had been taken. | `exec` says on the question's card what the answer did, and the page stays up to show it. | Medium | Fixed: `Reviews.Acknowledge` |
| 17 | "Carry on" at a pause for a locked file ran the same check and paused again. | The reviewer needs a way to say "I have seen this change and it is fine". | High | Fixed: **Allow the change**, offered whenever protected files have changed |
| 18 | "Give instructions" gave the agent nothing unless the reviewer had already commented. | The option is named for what it does: **Carry on**. Its text says where instructions go. | Medium | Fixed |
| 19 | The agent kept editing files while the run was paused. | A pause means the reviewer has not decided. The agent stops work first. | Medium | Told: `prompts/paused.md` |
| 20 | The code review showed four settled pause questions above the live one. | When a run asks a question, it closes its earlier ones in that review. | Medium | Fixed |

### Commit and push

| # | What happened | What we learned | Severity | Status |
|---|---|---|---|---|
| 21 | `exec` pushed and opened the pull request straight after the commit. | The push is decided at a last review that shows the pull request text, each commit and the change. | High | Fixed: the `push-review` stage |
| 22 | One question at the code review covered both the commit and the push. | The code review decides the commit only. One place decides the push. | High | Fixed: **Commit it** or **Not yet** |
| 23 | The pick at the code review looked like it did nothing. | The card says the pick takes effect at **Approve and end**. | Low | Fixed |

### After the pull request

| # | What happened | What we learned | Severity | Status |
|---|---|---|---|---|
| 24 | The review bot found two real bugs after the run was `done`. | The run should watch the pull request, fix what bots ask for, bring replies and judgment calls to the reviewer, and repeat until approval or a limit of rounds. | High | Open: needs its own plan (tracker Q7) |
| 25 | The fix for those bugs was pushed straight to the branch, with no review. | "No push without the reviewer's approval" stops at `done` today. A run that watches the pull request must keep it. | High | Open: with 24 |
| 26 | The merge and the release were done by hand in the session. The worktree and the branch were left behind. | Merge approval and cleanup belong to the run. | Medium | Open: milestone 4 |
| 27 | The pull request text said 12 tests after a later commit made it 16. The squash commit carried the old text. | The text must follow the commits, which a run that stays on the pull request can do. | Low | Open: with 24 |

### The tool and the test setup

| # | What happened | What we learned | Severity | Status |
|---|---|---|---|---|
| 28 | Another session replaced the binary mid-run. `exec next` failed, and the agent did the work outside the run with no guard applied. | Every task tells the agent to stop when an `exec` command fails. Printed commands carry the binary's full path. | High | Told for the stop rule; Fixed for the path. A file replaced at the same path is still not detected |
| 29 | Two sessions built into one binary name. | A branch under test is built to its own name. | Medium | Done: `prereview-exec` |
| 30 | The first command asked for permission once. Writes to the run's folder were allowed by the session's auto mode. | Assumption A8 held in auto mode. It is still untested in a session that asks before each write. | Low | Open |
| 31 | The session hit its usage limit just after pushing the bot fix. | A run must be safe to stop at any point. This one was, because its state is on disk and not in the session. | Low | Held |

## What to check in the next real run

The "Told" rows are instructions to an agent. A test can confirm the task carries the words, and only a run shows whether the agent follows them.

- The goal is short and names no file to leave alone.
- The agent runs `watch` in the background from the first review.
- The agent shows each review's address in full.
- The agent notes its decisions while building, and asks them at the code review.
- The agent stops, and does not design around the goal, when the goal is in its way.
- The agent changes no file while the run is paused.
- The last review shows the text, the commits and the change, and nothing is pushed before it is approved.

## Decisions waiting on the reviewer

| Tracker | Decision |
|---|---|
| Q5 | After "Change the goal" at a pause, skip the second plan review? |
| Q6 | A run page with a timeline at one stable address. Do the goal, plan and code reviews stay separate sessions beside it? |
| Q7 | The run watches the pull request. Which bot comments may be fixed without asking, and may such a fix be pushed without a review? |
| Q8 | Headless, who asks the reviewer about the agent's decisions? |
