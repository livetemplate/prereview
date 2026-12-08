# Plan: `prereview exec`, milestone 3 — draft

State: `Done: nothing. These are the reviewer's learnings from the audit run on client issue 177 (2026-12-07), written down to be planned. Next: the reviewer reads them; then a full plan.` Tracked in [#310](https://github.com/livetemplate/prereview/issues/310).

Four things the reviewer asked for while auditing milestone 2. None is built.

## 1. Learn at every approval

**What happens today.** A review queues a learning job by itself once enough comments arrive (`autoLearn`, `queueLearnJob`). Nothing works the job unless the agent started a background learner, which the skill asks for and an agent can skip. In the audit run it was sometimes not started.

**What the reviewer wants.** Every approval is a checkpoint: the reviewer commented, the agent changed things, the reviewer resolved and approved. That is when to learn, and it must not depend on the agent.

- On **Approve and end**, `exec` itself has the run's comments, answers and resolutions learned, before the run goes on.
- What is learned includes the shape of a goal and of a plan, and how the reviewer likes questions asked, not only prose style.
- The goal and plan drafts already load the reviewer's writing skills; they would also load these new ones.

**To decide in the plan.** Who works the job when no agent learner runs: `exec` starts one (headless, `claude -p`), or the task the session agent gets next includes it.

## 2. Evidence and a quiz before the push

Before the last review pushes anything, the reviewer is asked a few questions about the change: high-level design, and the lower-level decisions inside it. The point is that they understand what they are about to send.

- prereview already has quizzes (`prereview quiz`); the last review would carry one, built from the diff and the run's `decisions.md`.
- **To decide:** whether a wrong answer blocks the push or only shows the right answer.

Next to the quiz, the reviewer looks at the **evidence** itself before the push: the commands' output, the browser test's console and screenshots, and how it was checked. The quiz can ask about it too.

- By then the reviewer may already have ended a review, so `exec` opens one again by itself for this. It must not depend on anyone resuming the run.
- **To decide:** where the evidence comes from (what `exec` ran, files the agent saves), and how much of it to show.

## 5. Ask whether to try it in a dev or test stack

Whether the change is tried in a running dev or test environment is left to the plan, and plans often leave it out. prereview asks every time instead.

- The goal and plan page carries a question, as it carries the checks question today: try the change in a dev or test stack, and which one, or not.
- The answer is held to: if the reviewer said yes, the run does not reach the code review without evidence from that stack, which then shows on the evidence page.
- The stack comes from the repository (a `make dev`, a compose file, a `.prereview.yml` entry). When none is found, the agent proposes one and the reviewer confirms it.
- **To decide:** whether "no" needs a reason, and whether the answer is remembered for a repository.

## 3. A pull request a reviewer can follow

The pull request text should guide its reviewers through the change in plain steps, not just list it.

- Organizations have their own tools and rules for this. `exec` asks what to use: a template, a command that writes the guide, a policy file. It remembers the answer for the repository.
- **To decide:** where that answer lives (the repository's `.prereview.yml`, or the user's library), and its format.

## 4. Keep the ticket up to date

The run should post progress to the task it came from: plan approved, pull request open, merged. Not only GitHub issues: any tracker.

- This follows the adapter rule: a **tracker adapter** with a small contract (read a ticket, post a note, change its state), GitHub issues as the first, others written by teams.
- `exec` recognises the tracker from the task's link, and asks when it cannot.
- **To decide:** which events post, and whether each note needs the reviewer's approval, since it is public text.

## Open questions

| # | Question | Severity |
|---|---|---|
| M3-1 | Who works a learning job when the agent started no learner | High |
| M3-2 | Does a wrong quiz answer block the push | Medium |
| M3-5 | What counts as evidence, and where it comes from | Medium |
| M3-3 | Where a repository's pull request guide tool is recorded | Medium |
| M3-4 | Which ticket updates post, and are they approved first | High |
| M3-6 | How a repository's dev or test stack is found, and whether the answer is remembered | Medium |
