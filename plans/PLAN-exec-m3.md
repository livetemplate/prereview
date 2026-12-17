# Plan: `prereview exec`, milestone 3

State: `Done: Phases 1 to 5, committed locally. Left: the real-run checks, which are the reviewer's. Nothing is pushed.` Tracked in [#310](https://github.com/livetemplate/prereview/issues/310).

What the reviewer learned auditing milestone 2 on a real run (client issue 177, 2026-12-07 and 08). Six changes, in the order they would be built:

1. **Learn at every approval**, without relying on the agent.
2. **Ask whether to try the change in a dev or test stack**, and hold to the answer.
3. **Evidence before the push**: what was run, and what it showed.
4. **A quiz before the push**, on the decisions in the change.
5. **A pull request text that guides its reviewers**, with the organization's own tool when it has one.
6. **The ticket the task came from kept up to date**, its state and a note at each step, on any tracker.

The last review after this milestone, at phone width ([HTML mockup](../mockups/run-page/last-review.html)):

![The last review with evidence, a quiz and the pull request text](../mockups/run-page/last-review.png)

## Decisions

### Learning

- Every **Approve and end** in a run is a learning point. `exec` queues a learning job for that review's store (`library.QueueJob`) and has it worked before the run goes on.  
  alternative: the background learner the prereview skill asks the agent to start, as today.  
  because: in the audit run the agent did not always start it, so nothing was learned.
- The job is worked as a task of its own, like every other agent step. In a session the agent gets it as the next `DO`; headless, `exec` starts `claude -p` for it. It reads, and its only output is `prereview learn propose` and `learn finish`. Headless, `exec` enforces that: `claude -p` gets only the reading tools and those two commands (`--allowedTools`). In a session it is an instruction, as every task is; the code review still shows any file it changed.  
  alternative: `exec` reads the comments and writes learnings itself.  
  because: prereview calls no model; turning comments into lessons needs one.
- `exec` takes the job for that review only, by its id: the job the review server already queued if there is one, otherwise a new one. If another learner already holds it, that learner finishes it and the run goes on.
- A learning task that does not finish is tried once more, then noted on the timeline, and the run goes on. Learning never pauses a run.  
  alternative: pause the run until the job is done.  
  because: decided by the reviewer. A fault in prereview must not stop the work.
- Only a run started on this version learns at approvals. A saved run carries no flag, and gets nothing new.
- Four new kinds of text get their own learned skill, beside replies, suggestions, quiz questions and walkthroughs (`library.AgentTexts`): **goals**, **plans**, **questions** the agent asks, and **pull request texts**. The draft tasks name the matching skill, as reviews already do with `write_with`.  
  alternative: one "exec" skill.  
  because: a lesson about plan shape should not reach a pull request text.
- Loading a skill cannot be checked, so `exec` checks the result: it runs `prereview check` on the goal, the plan and the pull request text, with that kind's checks, before the reviewer sees them. A failing check sends the draft back once with the findings; if it fails again, the findings show on the review.  
  alternative: trust the draft task's instruction to load the skill.  
  because: decided by the reviewer. An instruction is not a guardrail.

### Guards in a drafted plan name their mechanism

A plan `exec` drafts often promises safety: "the task is read-only", "nothing is pushed without approval", "the agent checks the logs". Each promise is either enforced by something, or only an instruction the agent may not follow. The reviewer should see which.

- The plan task asks for a `## Guards` section: one row per promise, with what enforces it.

| Guard | Enforced by |
|---|---|
| Nothing is pushed before the last review | `exec`: the push step reads the review's approval |
| The migration keeps old rows | test `TestMigrate_KeepsRows` |
| The agent tries the change in the dev stack | the agent |

- `exec` checks the section before the reviewer sees the page. A test or file the row names is looked up in the code, and one that is not there sends the plan back once. A plan is written before the build, so a row marks a test the work adds with "new", as in new `TestMigrate_KeepsRows`. `exec` looks for it when the build is done. A missing one fails the checks like a failing command. A row enforced by **the agent** is allowed, and it is shown at the top of the page, under **Up to the agent**, so the reviewer can ask for a mechanism.  
  alternative: a judge rubric that reads the plan and flags promises.  
  because: a judge is another model reading prose, and the point is not to rest on that. The judge stays as an extra check the reviewer can run.
- A plan with no promises needs no rows. A plan that makes a promise outside the section is caught by the judge, not by `exec`: that part is a known gap.

```mermaid
flowchart LR
  A{Reviewer approves} --> Q[exec queues a learning job]
  Q --> L[Agent works the job: read-only, proposes lessons]
  L --> S[Lessons land in per-kind skills]
  S --> N[The next draft loads them]
  N --> A
  classDef agent fill:#268bd2,stroke:#268bd2,color:#fff
  classDef reviewer fill:#cb4b16,stroke:#cb4b16,color:#fff
  classDef tool fill:#586e75,stroke:#586e75,color:#fff
  class L agent
  class A reviewer
  class Q,S,N tool
```

### A dev or test stack

- The goal and plan page asks a second question, beside the commands question: **Try it in a dev or test stack?** with the stack `exec` found as the recommended option, **Another one** (typed), and **No**.  
  alternative: leave it to the plan, as today.  
  because: plans often left it out.
- `exec` finds a stack from the repository: the live site's command in `.prereview.yml` (`external.run`), a `make dev` or `make test-stack` target, or a compose file. With none found, the question still comes, without a recommended option.
- **Yes** is held to. The agent starts the stack through `prereview exec stack <run>`, which runs the stack's command and records its output in `evidence/`, with the times it started and stopped. A file the agent adds there, such as a screenshot, is shown as the agent's. The run does not reach the code review without a recorded start of the stack after the last change to the code: the agent is sent back once, then the run pauses.  
  alternative: the agent runs the stack itself and saves files to `evidence/`.  
  because: decided by the reviewer. A made-up log would pass a count of files.
- What the agent does with the running stack (which pages it opens, what it clicks) is still its own. The recorded output shows what the stack printed while it ran.

### Evidence and the quiz

- `exec` keeps the full output of every check it runs in `evidence/`, next to what the agent saved. The last review shows it first: each check, passed or not, with its output folded, then each saved file, images shown.
- The agent writes a quiz on the last review with `prereview quiz`: three to five questions on the decisions in the change, high-level and low-level, drawn from the diff and `decisions.md`.
- Every question must be answered before **Approve and end** pushes. Whether a wrong answer also blocks is a setting, `quiz: show` (the default: the reason is shown, and the push is not blocked) or `quiz: block` (the push waits until every answer is right). It is kept in the user's library, and a repository's `.prereview.yml` can set it for that repository.  
  alternative: one fixed rule.  
  because: decided by the reviewer. Teams differ on how strict this should be.
- If the reviewer ends the last review with questions unanswered, it opens again by itself, as a stale approval does now. Nobody has to resume the run.

### The pull request text

- The commit task writes the text as a guide for the people who review the pull request: what changed, why, in what order to read it, and what to check by hand.
- The first time a repository is used, the goal and plan page asks how its pull requests are written. The options are **prereview's guide**, **a template in the repository**, or **a command** that writes the guide. For a template, it names the one it found, such as `.github/pull_request_template.md`. The answer is kept in the user's library, per repository, and is not asked again.  
  alternative: keep it in the repository's `.prereview.yml`.  
  because: writing that file would put an unrelated change in the pull request.
- With a template, `exec` checks that the text keeps each of the template's headings, and sends the text back once if one is missing. With a command, `exec` runs the command itself and uses what it prints.

### The ticket

- A run keeps the ticket its task came from up to date, through a **tracker adapter**: it moves the ticket's state and posts a short note at each step. GitHub issues, through `gh`, is the first.
- A run has four steps that can move a ticket. You choose which of the tracker's own states each step moves it to. `exec` asks the first time it meets a tracker, such as a GitHub repository or a Jira project, and remembers the answer in your library.

| Run step | When | Example on GitHub issues |
|---|---|---|
| started | the goal and plan are approved | label `in progress` |
| in review | the pull requests are open | label `in review` |
| done | the last pull request is merged | closed |
| abandoned | the run is abandoned | nothing is moved; `exec abandon` prints the command that puts it back |

- The question lists the tracker's states, read through the adapter, with **Leave it** for a step that should not move the ticket. Without a list, you type the state's name. A Projects board, a Jira workflow or a custom label set all work the same way.  
  *Changed while building, decided by the reviewer 2026-12-08:* a question step holds four options at most, and a repository can have a dozen labels. Each step offers the three states whose names match it best (progress, review, done or closed), **Leave it**, and **Something else** to type any other.
  alternative: fixed states per tracker, written into the adapter.  
  because: decided by the reviewer. Every team names its states differently.
- The contract, for a team to write another:

| Call | Sends | Gets back |
|---|---|---|
| `Match(url)` | the task's link | whether this adapter owns it |
| `States(url)` | the ticket's link | the states the ticket can take, or none when the tracker cannot list them |
| `Move(url, state)` | one of those states, as you mapped it | an error, or nothing |
| `Note(url, text)` | one comment, plain Markdown | an error, or nothing |
| `Read(url)` | the ticket's link | its state, and its comments with their authors and times |

- An adapter for any other tracker is commands, set in the user's library per tracker host: `note: "mytracker comment {url} --body-file -"`, `move: "mytracker move {url} {state}"`, and optionally `states: "mytracker states {url}"` (one per line) and `read: "mytracker show {url} --json"`. `exec` runs the note command with the text on standard input.
- After each step, `exec` reads the ticket and compares it with what it last sent. A comment or state change made with your account during the run that `exec` did not make shows on the run page, and on the next review, for you to look at. In a session the agent has your credentials and could post on its own; this finds it after the fact, and it cannot stop it.  
  alternative: none considered.
- The notes are fixed sentences `exec` writes, with links, and no agent text: **plan approved**, **pull requests open**, **merged**. Each step's state change and note are approved together before either is sent. They come as one question, showing the new state and the note's exact text, with **Send** or **Skip**.  
  *Changed while building, decided by the reviewer 2026-12-08:* the question is on the review whose approval leads to the step. **started** is on the goal and plan page, **in review** on the last review, and **done** on the merge review. The run page has no forms to answer on. Nothing is sent before the review it is on is approved.
- *Changed while building, decided by the reviewer 2026-12-08:* an abandoned run sends nothing. `exec abandon` is often run by the agent, so it is not your yes. It prints the state the ticket had before the run first moved it, as the command that puts it back.  
  alternative: one yes per run, then they are sent on their own.  
  because: decided by the reviewer. A note is public text, and a state change is seen by the team.

## Files

| Path | Change |
|---|---|
| `internal/execrun/learn.go` (new?) | Queue and hand out a learning job after each approval |
| `internal/library/agenttext.go` | The four new kinds |
| `internal/execrun/prompts/` | `learn.md` (new?); the drafts name their kind's skill; the plan task asks for `## Guards`; the commit task writes a guide |
| `internal/execrun/stack.go` (new?), `exec_cmd.go` | Find a dev or test stack; the question; `exec stack`, which runs and records it; hold to the answer |
| `internal/execrun/claude.go` | The learning task's allowed tools |
| `internal/execrun/drafts.go` (new?) | `prereview check` on each draft, the template headings check, and the plan's `## Guards` check |
| `internal/execrun/evidence.go` (new?) | Keep check output; list the `evidence/` folder for the last review |
| `internal/execrun/ship.go`, `multi.go` | Evidence and quiz on the last review; reopen it when the quiz is unanswered |
| `internal/execrun/tracker.go` (new?) | The adapter, the step-to-state mapping and its question, GitHub issues, and the command adapter |
| `internal/execrun/actions.go` | The new questions on the goal and plan page |
| `docs/cli.md`, `docs/security.md`, `skill/` | What a run asks, keeps and posts |

## Assumptions to verify

- C1: a review can show images from a folder outside the repository it reviews (Phase 3).
- C2: `prereview quiz` on the last review's store renders, and its answers can be read before the push (Phase 4).
- C3: a learning job can be worked by a task that is not `prereview learn wait` (Phase 1).
- C4: `claude -p --allowedTools` can allow `prereview learn propose` and `finish` and nothing else that runs or writes (Phase 1).

## Phases

### Phase 1 — learn at every approval

- **Audit:** C3, C4.
  - C3 holds: `exec` can claim a job and get its text with the library calls `learn wait` uses (`ClaimJob`, `ExtractionPrompt`). `ClaimJob` takes any job, so a claim by id is added.
  - C4 holds, tried with `claude -p` on Haiku: `--tools "Bash,Read,Grep,Glob" --permission-mode dontAsk --allowedTools` with `Bash(prereview learn propose:*)` and the other `learn` commands. `touch` was denied, the Write tool was absent, `learn finish; touch made.txt` was denied whole and made no file, and a Read under the library folder worked with `--add-dir`.
- **Implementation:** the learning task after each approval, headless and in a session; the four kinds; the drafts load them.
- **Acceptance:**
  - [x] `/simplify`
  - [x] `TestLearn_EveryApprovalQueuesAndHandsOut`: after each approval the next task is the learning job, and the run goes on after it
  - [x] `TestLearn_UnfinishedGoesOn`, `TestLearn_TakesTheReviewsOwnJob`, `TestLearn_SavedRunIsAskedNothingNew`, `TestLearn_DraftsLoadTheirKind`
  - [x] `TestLearn_HeadlessIsReadOnly`: the learning task's `claude -p` gets only the reading tools and the two `learn` commands
  - [x] `TestDraft_ChecksSendBack`: a goal that fails its kind's check goes back once, then shows the findings; `TestDraftFindings`: the real checks, by kind
  - [x] `TestPlan_GuardsNameAMechanism`: a guard naming a test that does not exist sends the plan back; a guard left to the agent shows under **Up to the agent**; a new test is looked for after the build
  - [ ] A real run: after the goal review, a lesson about the goal lands in the goals skill
- **Learn:**
  - A session's "the task is done" (`exec next`) was one flag for the whole run, so learning's hand-off would have told the next stage its own task was done. Each learning item marks its own hand-off.
  - Drafts are written before the build, so a Guards row cannot name a test that exists yet; "new" names are looked for after the build, as a failing check.
  - The security reviews found two real problems. The headless learning task could read any file into a lesson; its reads are now limited to its store and the library. Check findings and Guards rows could put markup into a trusted banner; they are now inert code.
  - `/simplify` (four reviews): one send-back-once rule for checks and Guards, one `git grep` per repository, the plan's heading parser reused. Left as they are: `Run.Handed` stays a bool with a learning flag beside it, since a task key would touch every stage; learning stays a wrapper on the actions, since every machine is built from them.

### Phase 2 — a dev or test stack

- **Audit:** how the client and lvt repositories start a stack today.
- **Implementation:** finding a stack, the question, holding to **Yes**.
- **Acceptance:**
  - [x] `/simplify`
  - [x] `TestStack_Found`: make target, compose file, `.prereview.yml`, none; `TestStack_QuestionAndAnswer`, `TestStack_AnswerRecorded`
  - [x] `TestStack_YesNeedsARecordedRun`: files alone do not pass; a stack run recorded before the last code change does not pass; sent back once, then a pause
- **Learn:**
  - Audit: none of client, lvt, livetemplate or prereview has a `make dev` target, a compose file or a stack in `.prereview.yml`. In this workspace the question usually comes with nothing found, and the reviewer types the command.
  - `.prereview.yml` already names a stack: the live site's `external.run`. It is offered first when it is one command, instead of a new `dev:` key.
  - The stack offered is read from the reviewer's checkout as committed, like the quiz setting and the template. Read from the worktree, an agent could plant a command to be offered as found and recommended (`TestStack_Found`, an uncommitted target).
  - The stack is a second step on the goal's question. A card with two steps needs **Submit**, one more tap than before.
  - A goal change asks about its commands only. Accepting it compared the answer with the full question, stack step included, and stopped the run; `acceptGoal` now takes the question that was asked (`TestGoalChange_KeepsTheStack`).
  - The question validator wants two options at least, so with nothing found the step offers "I'll type a command" beside **No stack**. The unit tests' fake did not validate; `TestStack_QuestionAndAnswer` now runs the real validator.

### Phase 3 — evidence

- **Audit:** C1.
- **Implementation:** check output kept; the evidence part of the last review.
- **Acceptance:**
  - [x] `/simplify`
  - [x] `TestEvidence_ChecksAndSavedFilesShown`; `TestEvidence_NoChecks`; `TestEvidence_CannotBeForged`
  - [x] At 390 px, in `TestE2E_ExecCodeReview`: the Evidence part and a saved screenshot, loaded through the run's one address
- **Learn:**
  - C1 holds: a single-file review serves allow-listed files (images among them) from the folder it reviews, and the last review's page is in the run's folder, beside `evidence/`.
  - The evidence is below the pull request text, at the top of the part prereview writes, not above the text as the mockup shows. That part is compared with a fresh copy at approval, so evidence that changes during the review sends the page round again. Above the text it would sit in the banner, where a change stops the run.
  - Goldmark's safe mode drops `<details>`, so a log is not folded: the page shows its last 30 lines, and the whole log stays in the folder.
  - The security review found that `exec`'s own records sat in the folder the agent is told to write to. A "failed" could be rewritten as "passed", and a record's log name could point the page at any file. The check results are now in the run's state, the stack's runs and logs in a `records/` folder, log names are checked, and times are parsed (`TestEvidence_CannotBeForged`).

### Phase 4 — the quiz

- **Audit:** C2.
- **Implementation:** the quiz task, the answered-before-push rule, reopening.
- **Acceptance:**
  - [x] `/simplify`
  - [x] `TestQuiz_UnansweredReopens`; `TestQuiz_Setting`: `show` lets a wrong answer through, `block` does not; `TestQuiz_NeverWrittenGoesOn`; `TestQuiz_WorktreeSettingIsNotRead`
  - [x] In `TestE2E_ExecCodeReview`, `TestE2E_ExecTwoRepos`, `TestE2E_ExecWatch` and `TestE2E_ExecHeadless`: the quiz is submitted with `prereview quiz` and answered on the page before the push
- **Learn:**
  - C2 holds: a quiz on the last review's store renders on the page, and its answers are in the store's `quiz-answers.jsonl` for exec to read.
  - A headless review only starts the agent for batches of comments, so a review task gained a first task, run once when it opens. A session agent reads it at the top of its review task.
  - The repository's `quiz:` setting is read from the reviewer's checkout as committed, not from the run's worktree, where the agent could turn `block` off.
  - An agent that never writes the quiz gets the review opened twice more for it, then the push goes on, with a note on the timeline. The reviewer is not held by the agent's failure.

### Phase 5 — the pull request guide and the ticket

- **Audit:** what `gh issue comment` needs; a template file found in client and lvt.
- **Implementation:** the guide question and the commit task; the tracker adapter, GitHub and command.
- **Acceptance:**
  - [x] `/simplify`
  - [x] `TestGuide_AskedOncePerRepository`; `TestGuide_TemplateHeadingsKept`; `TestGuide_Command`; `TestGuide_AskedBesideTheGoalQuestion`; the style question on the page at 390 px in `TestE2E_RunPage`
  - [x] `TestTracker_GitHubAndCommand`; `TestTracker_StepOnlyAfterApproval`; `TestTracker_SkipSendsNothing`
  - [x] `TestTracker_ChangesExecDidNotMakeAreShown`
  - [x] The mapping is asked once (in `TestTracker_StepOnlyAfterApproval`); `TestE2E_ExecTicket`: on the page, nothing sent before the approval, then the move and the note through `gh`
  - [x] An abandoned run sends nothing and prints how to put the ticket back (`RestoreTicket`, in `TestTracker_StepOnlyAfterApproval`)
  - [ ] One real run from an issue to a merge that moves the issue through its states and posts three notes on it
- **Learn:**
  - 5a, the pull request guide, is built. The style question is a question of its own beside the goal's, not more steps on it: the goal's card stays short on a phone, and a saved run's question keeps its id.
  - exec's `Ask` closed every earlier exec question in the store, since a run asked one at a time. The style question stands beside the others now; asking one kind closes only earlier ones of that kind.
  - 5b, the ticket, is built as decided: three steps of mapping, each offering the states that fit by name; Send or Skip on the review that leads to the step; abandon sends nothing. The ticket questions stand beside the page's others: a question of that kind closes only earlier ones of its own family.
  - The security review found the command tracker put the link and state into a shell string, and printed restore commands unquoted. They now reach a command as environment variables (`{url}` and `{state}` stand for them), printed commands are quoted, and a GitHub link must hold only the characters GitHub allows (`TestTracker_CommandValuesAreNotCode`).
  - No test reaches GitHub: the GitHub tracker takes its runner, the unit tests fake it, and the browser test puts a `gh` on the path that records every call.
  - The template and its headings are read as committed in the reviewer's checkout, not from the worktree, so the agent cannot change the template its text is checked against. A guide command runs before the last review is built, so its output is on the page that is approved.

## Constraints

- No commit, push, comment or note without the reviewer's yes, except the bot rule of milestone 2.
- prereview calls no model: learning, the quiz and the guide are agent tasks.
- A run started before this milestone keeps working; it is asked nothing new.

## Known gaps

- **The decisions brief** (what `exec` finds by itself: weakened tests, new suppressions) is still not here.
- **A promise outside a plan's `## Guards` section** is found only by the judge, which is a model reading the plan.
- **A check that rewrites a file can loop the stack gate.** The gate compares the stack's start with the newest changed file, after the checks run. A check that regenerates a file in the worktree makes the stack's run look old each round, until the run pauses. Comparing the work's tree at the stack's start would fix it.
- **An abandoned run leaves the ticket as the run last moved it.** `exec abandon` prints how to put it back; it does not do it.
- **`exec`'s records are apart, not sealed.** The agent is pointed at `evidence/` only, and the check results are in the run's state. An agent that sets out to edit the run's folder can still change them; a signature would be its own step.
- **Left to the agent, with you as the check:** whether its lessons are good, whether the quiz asks about what matters and marks the right answers, and what it does with a running stack. `exec` makes sure each happens and shows you the result; it cannot judge it.

## Risks

- **A learning task per approval costs time and money.** A run has about four approvals. Headless, each is a `claude -p` with the usual limits.
- **Evidence can hold secrets.** A dev stack's logs can print tokens. The evidence page is as private as the review; the push sends none of it.
