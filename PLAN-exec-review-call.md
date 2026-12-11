# prereview exec: one clear call per review

State: `Done: the plan, approved 2026-12-11 with all of E, A, B, C and D. Next: Phase 1 (A).` Tracked in [#310](https://github.com/livetemplate/prereview/issues/310).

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

## Decisions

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

- **Several repositories keep a commit question for each.** One button cannot give one answer per repository. A run of several repositories keeps its commit cards, and its header button reads **Approve**.
  alternative: one button per repository on the header (crowds the phone header)
- **Only runs started on the new binary get the new flow.** `Run.M6` is set at `Create`, as `M3`, `M4` and `M5` were. A run already waiting at a review with the old commit question, such as r-2ef8, keeps that question.
  alternative: none considered
- **D needs no new code.** The agent already works comments while a review is open, and an ending without approval already stops the run with the work kept (`approved`, `internal/execrun/ship.go:48`). Only the header's note changes.
  alternative: none considered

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

## Phases

### Phase 1 — A: the button names the action

- **Audit:** every stage's `HeaderFor` text; the end dialog's actions (`approveAndEnd`, `endSession`, `internal/review/controller_snapshot.go`); the browser tests that tap the commit card or the dialog (about 60 calls in 13 files: `grep -c "qs-exec-ship\|approveAndEnd" e2e/*.go`).
- **Implementation:** `RunHeader` gains `Approve` and `Decline` labels; the review's state carries them; `runheader.tmpl` renders two submit buttons, `approveAndEnd` and `endSession`, with no new action and no custom JS. With `M6`, a one-repository code review asks no commit question, and its approval allows the commit.
- **Acceptance:**
  - [ ] `/simplify`
  - [ ] `TestHeaderFor_Actions`: each stage's button label (Start building, Commit, Push, Merge, Use the new goal), none at a pause
  - [ ] `TestCodeReview_ApprovalCommits`: an M6 run commits on approval with no question asked; an older run still asks
  - [ ] `make tmpl-check` and `TestTemplateRenderGolden` regenerated and read
  - [ ] Browser: one tap on **Commit** on the header ends the code review and the run commits (`TestE2E_ExecHeaderCommit`); the header fits at 390px

### Phase 2 — B: a fix round shows its own change

- **Implementation:** after the first push, a code review's base is a commit of the last tree you approved (`CodeApproved`), made with `commit-tree` as the base merge's review base is. A base merge keeps its own base. The header says how many files changed since you last approved.
- **Acceptance:**
  - [ ] `/simplify`
  - [ ] `TestFixRound_ReviewBase`: the second code review lists only the round's files; a bot fix pushed with no review is in it
  - [ ] Browser: a person's comment, its fix, and a code review listing only the fixed file

### Phase 3 — C: commit and push in one review

- **Implementation:** a person's fix round asks the agent for its commit message in the run's folder, with the fix. The code review's header shows the message and whether the pull request text changed. **Commit and push** commits the approved tree with that message after the checks, and pushes; no last review follows. The first send keeps its last review and quiz.
- **Acceptance:**
  - [ ] `/simplify`
  - [ ] `TestFixRound_CommitAndPush`: approval, checks, one commit of the approved tree with the agent's message, one push, no push review
  - [ ] Browser: `TestE2E_ExecWatch` takes one tap per person's fix round

### Phase 4 — E: a question on the run page when nothing changed

- **Audit:** which stops change nothing: a pause with no new work, a round with only a reply to post, a merge with unchanged text, the issue update. The run page's token and origin checks.
- **Implementation:** the run page shows the question under the timeline as a plain form, posted to `exec serve`, which checks the run's token and the origin. It stops reloading itself while a question waits. The answer goes where the waiting `exec` reads it. No review opens for these stops.
- **Acceptance:**
  - [ ] `/simplify`
  - [ ] `TestRunPage_Answer`: a posted answer moves the run on; a wrong token or origin is refused
  - [ ] Browser: a pause with no new work is answered on the run page, with no review opened (`TestE2E_ExecRunPageQuestion`)

### Phase 5 — docs and the browser suite

- **Acceptance:**
  - [ ] `docs/cli.md` describes the buttons and the run-page questions, and passes `prereview check`
  - [ ] The full browser suite, once, on the final code

## Constraints

- Nothing is committed or pushed without a tap that says so.
- No recommended answer on a pause.
- A run with several repositories still gets one answer for each.

## Risks

- One tap is easy to make by mistake. The buttons are apart and labelled with what they do; **Stop the run** is not among them.
