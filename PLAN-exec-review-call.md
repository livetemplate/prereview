# prereview exec: one clear call per review

State: `Done: nothing; this plan is for talking it through (asked 2026-12-11). Next: the reviewer picks the options below; then the plan is fixed and built on exec-m4.` Tracked in [#310](https://github.com/livetemplate/prereview/issues/310).

Each review in a run should ask you one thing, and one tap should answer it. Today a fix round on #584 takes about six taps over two reviews, and most of them decide nothing.

## What a fix round asks today

A person comments on the pull request, and the agent fixes it. Then:

| Review | What you do | Taps |
|---|---|---|
| Code review | Pick **Commit it** on the question card; open Queue → **End session**; tap **Approve and end** | 3 |
| Last review | Read the commits and the pull request text; open Queue → **End session**; tap **Approve and end** | 2–3 |

```mermaid
flowchart LR
  A[Fix by the agent] --> B[Code review]
  B -->|Commit it + Approve and end| C[Checks, then the agent commits]
  C --> D[Last review]
  D -->|Approve and end| E[Push]
```

What makes it slow:

1. **The call is split.** "Commit it" on a card, then "Approve and end" in a dialog, say the same thing twice. Neither alone does anything.
2. **Approve and end is hidden.** It is in a dialog behind Queue → End session, made for ending a review, not for deciding.
3. **The code review shows the whole change, not the round's.** It diffs against the run's base (`r.from()`, `internal/execrun/ship.go:204`). So a fix round shows every file of the run again, including files you already approved and that did not change.
4. **The last review repeats the first.** On a fix round the pull request text rarely changes, and the commit holds exactly the work you just approved.

## Decisions to make

The rule: a stop where something changed is a review. A stop where nothing changed is a question.

An approval is of the action that comes next, such as a commit or a push, made from changes you have read. So it belongs only where there are changes to read. All of E, A, B, C and D can be taken together.

```mermaid
flowchart LR
  S[The run stops for you] --> Q{Did a file, the goal, the plan, a commit or the pull request text change?}
  Q -->|yes| R[A review: the button names the action, such as Commit]
  Q -->|no| T[The run page: one question, answered once]
```

- **E. Nothing changed: the question goes on the run page, with the timeline.** No file review opens. The run page (`/_run/`, `internal/runpage/page.html`) shows the timeline and the question under it. Your answer is final: it moves the run on, and there is nothing to approve. Stops of this kind: a pause with no new work, a merge whose pull request text did not change, and the issue update.
  alternative: a review with nothing in it to read, as today
- **A. Something changed: the button names the action you approve, on the header.** Tapping it approves the work and allows what happens next. It reads **Commit** at the code review, **Push** at the last review, and **Commit and push** on a fix round (C). The commit question goes away. The button and **Not yet** move from the dialog behind Queue → End session onto the run header (`templates/runheader.tmpl`).
  alternative: keep the commit question, and make picking it end the review (2 taps)
  alternative: keep both, as today
- **B. A fix round shows what changed since your last approval.** The code review diffs against the last commit you approved (`r.Pushed`), not the base. The file list holds only this round's files; the run's whole change is one tap away (the base picker).
  alternative: none considered
- **C. One review for a fix round, with the push in it.** After the first push, a fix round's code review also shows the commit message and any change to the pull request text. The agent writes both before the review. **Commit and push** sends it. The first send of a run keeps its own last review, with the quiz.
  alternative: keep the last review on every round. It is safer in one way: it shows the commit as made, not as planned.
  because: exec commits exactly the tree you approved and refuses any other (`CodeApproved`). A second look at it adds a step, not a check.
- **D. Comments still send the work back.** A comment on a review goes to the agent as now. **Not yet** with open comments means "fix these first"; with none, it stops the run with the work kept.
  alternative: a third button, **Send back**

```mermaid
flowchart LR
  A[Fix by the agent] --> B[Review of this round]
  B -->|Commit and push| E[Checks, commit, push]
  B -->|Not yet + comments| A
  B -->|Not yet, no comments| S[Run stops, work kept]
```

## Mockups (phone width)

These are screenshots of the real review page at 390px, with only the proposed parts added: the header buttons and the fix round's summary. The sources are in `mockups/review-call/`.

**A, at the code review.** The commit question is gone. The button names the action, and **Commit** is one tap.

![The code review with Commit and Not yet on the run header](mockups/review-call/code-review.png)

**A + B + C, on a fix round.** The diff holds only this round's change. The header lists the round's files, the commit the agent will make, and whether the pull request text changed. One tap commits and pushes.

![A fix round with its files, commit and pull request text on the header, and Commit and push](mockups/review-call/fix-round.png)

**E, a pause with no new work.** No review opens. The question sits on the run page under the timeline, with no answer picked, and **Send** moves the run on.

![The run page with the timeline and the pause question under it](mockups/review-call/run-page-question.png)

## Files

- `templates/runheader.tmpl`: the header's buttons (A)
- `internal/runpage/page.html`, `internal/execrun/serve.go` (new? if the page has no answer route yet): the question under the timeline, and its answer (E)
- `internal/review/` (new? a `runAnswer` action): records the answer and ends the review, as `approveAndEnd` does
- `internal/execrun/ship.go`: no commit question; the review's base on a fix round (B); the commit message before the review (C)
- `internal/execrun/build.go`: the pause's options as header buttons (A)
- `e2e/`: the review tests tap the header instead of the card and the dialog

## Assumptions to verify before building

- A review's answer can end it with no Approve and end, as the pause question already does (`pausedOn`, `internal/execrun/build.go:421`).
- Which stops change nothing: list every `d.review(` call and what it shows, and sort each into E or A.
- The run page can take an answer: it is served by `exec serve` with the run's token, and today it only shows.
- `r.Pushed` is set on every fix round, so B has a base to diff against.
- The header shows on a phone without hiding the file list (the 390px bar is full; `pr303-per-file-stepper`).

## Constraints

- Nothing is committed or pushed without a tap that says so.
- No recommended answer on a pause.
- A run with several repositories still gets one answer for each.

## Risks

- One tap is easy to make by mistake. The buttons are apart and labelled with what they do; **Stop the run** is not among them.
