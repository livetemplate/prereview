# prereview exec: one clear call per review

State: `Done: the plan, approved 2026-12-11 with all of E, A, B, C and D; Phase 1 (A), with the reviewer's later word: every review, End session in the Queue menu, a small button, ⌘/Ctrl+D. Phase 4 (E), moved ahead of 2 and 3 on the reviewer's word (2026-12-12); Phase 2 (B); Phase 3 (C), with the reviewer's word: the message on a card, exec commits with `git commit`. Phase 5. Next: nothing; the branch waits for the reviewer's word to push.` Tracked in [#310](https://github.com/livetemplate/prereview/issues/310).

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
- **A. Every review shows its next step as one button, and Approve and end is gone.** Changed 2026-12-11, after the reviewer found "approve" too generic. The button names what the agent does next: **Commit** at the code review, **Push** at the last review, **Commit and push** on a fix round (C), **Start building** at a plan review. Tapping it ends the review approved (`approved: true` on `end`, as before). It is a small button on the run header's title line, so the header keeps its height; a review with no run header shows it in a slim bar under the toolbar. **End session** stays in the Queue menu, and its dialog keeps End session alone. The Queue button loses its "your turn" mark: the header says it. ⌘/Ctrl+D (D for Done) takes the step; the page binds it only while a review has one, so the browser keeps its bookmark key everywhere else. This holds for every prereview review: an agent names its step with `--next`, and exec does for its own reviews. A review with no next step offers End session only. The server refuses the step while a question on the page waits (`ApproveAndEnd`, `NextStepBlocked`).
  alternative: exec reviews only, with Approve and end kept for plain reviews
  alternative: a full-width row of its own, or a bar at the bottom of a phone screen. Each takes a row.
  alternative: the toolbar, which is full on a phone
  alternative: keep the commit question, and make picking it end the review (2 taps)
- **B. A fix round shows what changed since your last approval.** The code review diffs against the last commit you approved (`r.Reviewed`), not the base, so a bot's fix pushed without your review is in it. The file list holds only this round's files; the run's whole change is one tap away (the base picker).
  alternative: none considered
- **C. One review for a fix round, with the push in it.** After the first push, a fix round's code review also shows the commit message and any change to the pull request text. The agent writes both before the review. **Commit and push** sends it. The first send of a run keeps its own last review, with the quiz.
  alternative: keep the last review on every round. It is safer in one way: it shows the commit as made, not as planned.
  because: exec commits exactly the tree you approved and refuses any other (`CodeApproved`). A second look at it adds a step, not a check.
- **D. Comments still send the work back.** A comment on a review goes to the agent as now. **End session** stops the run with the work kept.
  alternative: a third button, **Send back**

```mermaid
flowchart LR
  A[Fix by the agent] --> B[Review of this round]
  B -->|Commit and push| E[Checks, commit, push]
  B -->|a comment| A
  B -->|End session| S[Run stops, work kept]
```

- **No run asks the commit question, of one repository or several.** **Commit** commits every repository the run changed. The reviewer saw the question ask the same thing as the button on #584, a run of two repositories. A review that asks no question closes the run's earlier ones in its store (`Settle`), so an old card does not linger.
  alternative: one question per repository in a run of several (kept the duplicate)
  alternative: only runs started on the new binary skip it (`Run.M6`, dropped)
- **The run header is one row: the title and the button.** No note under it. When the button is tapped while something on the page still waits (a question, a fork, an edit not yet applied), a dialog says what, with **Go back** and **Commit anyway** (`ConfirmNextStep`, `NextStepWaitText`).
  alternative: a note under the title saying what waits (the reviewer: too much text)
- **The next step opens the run's timeline.** In a run, the button posts a plain form (`lvt-form:no-intercept`) and the review answers with a redirect to `/_run/`, which opens the next review once there is one. The run page accepts the form's `Origin: null` only with `Sec-Fetch-Site: same-origin`. The ⌘/Ctrl+D shortcut goes over the socket, which cannot redirect: its ended banner links to the timeline instead.
  alternative: the "Session ended, you can close this tab" banner (the reviewer: useless in a run)
- **‹ › carry on across files.** Past a file's last open item, › opens the next file with open items, at its first item; ‹ at the first goes back. At the edge the bar names that file. The count stays per file. The reviewer asked for it on 2026-12-12: the dialog sends them to open questions that may sit in other files.
  alternative: a This file / Whole review switch in the Annotations filter, with a review-wide count
- **Each review shows a short name.** `--name`, else the Claude Code session's title (`/rename`, else Claude's own, read from its transcript by `CLAUDE_CODE_SESSION_ID`), else the folder's or file's name. It is first on the desktop toolbar and starts the tab's title; a phone shows it in the title only. Asked for on 2026-12-12, with several reviews open at once (`TestSessionName`, `TestE2E_SessionName`).
  alternative: `--name` only (the agent does not know the session's /rename name)
- **A pause on the pull request asks about the pull request.** The agent can stop while it fixes what was said on the pull request. The page then asks two short questions. First the agent's own (`exec ask` in `fix-bot.md`): what is open, one option per design with a one-line detail, and **Leave it as it is**. Then the pull request's: one status line (`Paused on #597 · no comment waits for a change · checks still running`) and **Merge when checks pass**, **Merge now** (opens the merge review), **Change the goal**, **Abandon the run**. A pick of a design, or typed text, is work for the agent, which goes through the checks and a code review (`prQuestion`, `onPullRequest`, `TestWatch_NothingIsDroppedSilently`). The reviewer asked on 2026-12-13 for real next steps with short context, and chose two questions over one list with the run's options as links.
  alternative: one list of next steps and designs, with Abandon and Change the goal as links under it
  alternative: the generic Carry on, which sent the run back to Build
- **A question on the run page has Review the code.** It opens the same question in a review of the whole branch against its base, where comments are the agent's instructions. On a pull request the review's options are **Carry on** (the comments are the work), **Merge when checks pass**, **Merge now** and **Abandon the run** (`ReviewQuestion`, `PageAnswer.Review`, `Run.PausedOnPR`, `TestPausedOnPR_ReviewTheCode`, `TestE2E_ExecReviewTheCode`). The reviewer asked on 2026-12-13.
  alternative: a read-only look at the code at any time (the reviewer chose the question in a review)
- **The merge page lists what is not dealt with yet, and Merge merges past it.** Comments the agent has not answered and checks still running are listed under the pull request text (`outstanding`, `Run.MergeShown`). After the approval, only something the page did not list, or a new push, sends the run back to watch (`unshown`, `TestMerge_WhatThePageListedDoesNotStopIt`). The reviewer pressed Merge after Merge now on 2026-12-13, and the old guard sent the run back to fix the comment it had shown them.
  alternative: Merge now first answers or fixes what waits (the reviewer chose to merge with it in view)
- **A check that fails after an earlier pull request merged asks about the release.** The question names the repository, its pull request, the failing checks and what merged first. Its options are **Update the dependency** (the agent makes the repository require the newest release, then the checks and a code review), **Wait for a release**, **Change the goal** and **Abandon the run** (`ReleasePause`, `releaseQuestion`, `dependencyNote`, `TestMultiRepo_CheckFailsAfterAMerge`). On #584 the docs check failed after livetemplate #597 merged, and the generic Carry on only went back to watching. The reviewer asked on 2026-12-13.
  alternative: the run releases the earlier repository itself (a release stays the reviewer's)
- **A question longer than 280 characters keeps a short line on its card and links to the run page.** The prompt goes in full into `questions.md`, served at `/_run/questions` with a link back to the review. The card keeps its first line, its question and its options, so its id and answers are unchanged (`fitQuestions`, `QuestionStep.Doc`, `TestFitQuestions_AtTheCodeReview`, `TestE2E_ExecLongQuestion`). The build prompt also asks for decision lines under 200 characters that end in path:line. On #584 the code review's card listed two paragraphs of the agent's notes and filled a phone's screen. The reviewer asked on 2026-12-13.
  alternative: put the doc in the review itself (a single-repository review shows the worktree, which has no place for it)
  alternative: cut the prompt with no doc (the reviewer would judge what they cannot read)
- **A round on the pull request is Commit and push, one tap.** The fix agent writes its commit message to `commit.txt` in the run's folder (`commit-<name>.txt` for several repositories). When every repository is pushed already and has its message, the code review's button is **Commit and push**. A card, **To be committed and pushed**, shows the message, whether the pull request text changes, and the reply to post. Its **Change it** sends the work back like any brief card. A message that changes during the review opens the review again. After the checks, exec puts exactly the approved tree in the index. It then runs `git commit -F` with the message, so the hooks run. A hook that fails or changes a file sends the work back. The push goes on with no last review and no quiz. With no message, the round keeps the commit agent and the last review (`ShipPush`, `sendText`, `commitApproved`, `TestFixRound_CommitAndPush`). The reviewer chose on 2026-12-13.
  alternative: the message on the header (it stays one row)
  alternative: the message in a dialog (a second tap)
  alternative: the commit agent (its message comes too late to show)
- **D needs no new code.** The agent already works comments while a review is open, and an ending without approval already stops the run with the work kept (`approved`, `internal/execrun/ship.go:48`). Only the header's words change.
  alternative: none considered

## Mockups (phone width)

These are screenshots of the real review page at 390px. The code review is the page as Phase 1 built it. The fix round adds, by hand, the round's summary that Phase 3 builds. The sources are in `mockups/review-call/`.

**A, at the code review.** The commit question is gone. The button names the action, and **Commit** is one tap.

![The code review with Commit on the run header title line](../mockups/review-call/code-review.png)

**A + B + C, on a fix round.** The diff holds only this round's change. The header lists the round's files, the commit the agent will make, and whether the pull request text changed. One tap commits and pushes.

![A fix round with its files, commit and pull request text on the header, and Commit and push](../mockups/review-call/fix-round.png)

**A, on a review an agent opened with `--next "Start building"`.** The step sits in a slim bar under the toolbar.

![A plain review with Start building in a slim bar under the toolbar](../mockups/review-call/plain-review.png)

**E, a pause with no new work.** No review opens. The question sits on the run page under the timeline, with no answer picked, and **Send** moves the run on.

![The run page with the timeline and the pause question under it](../mockups/review-call/run-page-question.png)

## Files

- `templates/runheader.tmpl`: the header's buttons (A)
- `internal/runpage/page.html`, `internal/runpage/runpage.go`: the question under the timeline, and its answer route `/_run/answer` (E)
- `internal/execrun/runquestion.go` (new): `question.json` and `answer.json` in the run's folder, `askOnPage`, `nothingToReview` (E)
- `internal/execrun/ship.go`: no commit question; the review's base on a fix round (B); the commit message before the review (C)
- `internal/execrun/build.go`: the pause's options as header buttons (A)
- `e2e/`: the review tests tap the header instead of the card and the dialog

## Assumptions to verify before building

- A review's answer can end it with no Approve and end, as the pause question already does (`pausedOn`, `internal/execrun/build.go:421`).
- Which stops change nothing: list every `d.review(` call and what it shows, and sort each into E or A.
- The run page can take an answer: it is served by `exec serve` with the run's token, and today it only shows.
- `r.Reviewed` is set on every reviewed push (`sent`), so B has a base to diff against.
- The header shows on a phone without hiding the file list (the 390px bar is full; `pr303-per-file-stepper`).

## Phases

### Phase 1 — A: the next step as one button

- **Audit:** every stage's `HeaderFor` text; the end dialog's actions (`approveAndEnd`, `endSession`, `internal/review/controller_snapshot.go`); the browser tests that tap the commit card or the dialog (about 60 calls in 13 files: `grep -c "qs-exec-ship\|approveAndEnd" e2e/*.go`).
- **Implementation:** `--next` and the run header's `approve` set `NextStep`. `runheader.tmpl` renders it as one small `approveAndEnd` button on the title's line, or in a slim bar for a review with no run header. The dialog keeps End session alone, and ⌘/Ctrl+D is bound while a review has a next step. No code review asks a commit question. The header is one row; a tap while something waits opens a dialog that says what. The skill and the docs tell agents to pass `--next`.
- **Acceptance:**
  - [x] `/simplify`: one header per review (`HeaderFor`, one switch); no per-run Decline label; one `NextStepWaits`; the browser tests' approve goes through `e.end`
  - [x] `TestHeaderFor_Actions`: each stage's next step (Start building, Accept the goal, Commit, Push, Use the new goal, Merge), none at a pause
  - [x] `TestGate_CommitAndPushNeedTheReviewersWord`: no commit question, and End session commits nothing; `TestReviewsBin_AskClosesTheRunsEarlierQuestions`: `Settle` closes the run's last question
  - [x] `TestApproveAndEnd_NeedsANextStep`, `TestKeyBindings_NextStepOnly`: no next step, no approval and no ⌘/Ctrl+D; an unanswered question asks first, and "anyway" goes on
  - [x] `TestReviewRepo_FollowsTheWorktrees`, `TestReviewRepo_ApprovalPerRepository`: two repositories, no commit question, one approval commits both
  - [x] `make tmpl-check` and `TestTemplateRenderGolden` regenerated and read: the dialog loses Approve and end, the ended banner names the step
  - [x] Browser: `TestE2E_ExecCodeReview` (one tap on **Commit**, no commit question), `TestE2E_NextStep` (390px, every scheme's contrast, no approval in the dialog), `TestE2E_NextStepShortcut`, `TestE2E_NoNextStep`, `TestE2E_NextStepAsksFirst` (the dialog at 390px: Go back, then Commit anyway), `TestE2E_ExecTwoRepos` (one tap commits both), `TestE2E_RunPage` (header within 135px)
  - [x] Every exec browser test that approves on the header lands on `/_run/` (`approveOnHeader`). `TestRunPage_NeedsTheToken`: a null-origin post passes only as same-origin.
- **Learn:**
  - Blocking the step on an unanswered question brought back the extra tap the reviewer wanted gone: the goal review's checks question has a default. The step asks in a dialog instead, and one more tap goes on.
  - The accent fill failed 4.5:1 in Solarized; Pico's `contrast` button passes in every scheme.
  - Pico stretches a submit button to full width; the header's button needs `width: auto`.
  - The run page served its own stylesheets, so an older `exec serve` styled a newer review's markup with old CSS: the button rendered full width on the reviewer's phone. A live review's stylesheets now come from the review (`TestRunPage_StylesheetsFollowTheReview`).
  - After a binary swap, an older `exec` still driving a run reopens its review with the new prereview. Its header names no next step, so the page had no way to approve (#584, 2026-12-11). Resume a run on the new binary after a swap.

### Phase 1b — ‹ › across files

- **Implementation:** `navStep` steps within the file (`stepWithin`), then into the next or previous file with open items (`navOtherFile`, drawer order, wrapping), and wraps within the file only when no other file has any. `openItems` groups every surface's open items under its own filter. `NavNextFile` and `NavNextName` name the file at the edge; the bar shows while any file has open items.
- **Acceptance:**
  - [x] `TestNavStep_CarriesOnAcrossFiles`: › past the last item, ‹ before the first, wrap to the first file, one file open wraps within it; `TestOpenFile_ResetsTheStepper`: a file with nothing open keeps the bar while another file has items
  - [x] Browser: `TestE2E_AnnotationNav` at 390px (the bar names folded.go and does not overflow, › opens it, ‹ comes back to app.go), with the other stepper tests (`e2e_nav_scroll`, `e2e_quiz`, `e2e_questions`)
  - [x] `make tmpl-check` and `TestTemplateRenderGolden`: one new empty slot in the bar

### Phase 2 — B: a fix round shows its own change

- **Implementation:** after the first push, a code review's base is a commit of the last tree you approved (`CodeApproved`), made with `commit-tree` as the base merge's review base is. A base merge keeps its own base. The header says how many files changed since you last approved.
- **Acceptance:**
  - [x] `/simplify` ✅ (`unpushedFrom` names the base a pause checks; done inline, the diff is small)
  - [x] `TestFixRound_ReviewBase`: the second code review lists only the round's files; a bot fix pushed with no review is in it ✅
  - [x] Browser: a person's comment, its fix, and a code review listing only the fixed file (`TestE2E_ExecFixRound`) ✅
- **Learn:**
  - Most of B was already built: after the first push, `from()` was `r.Pushed`, so a fix round already showed only what was new. The gap was a bot's fix pushed without a review, which moved `r.Pushed` and so never reached a code review. `from()` is now `r.Reviewed`, the last commit you approved, set by every reviewed push; no `commit-tree` is needed, since that commit holds exactly the approved tree.
  - A pause still asks on the run page when only an unseen bot fix is new (`unpushedFrom`). The round-limit pause on #584 was this case. The fix shows at the next code review or on the merge page.
  - `strayCommits` checks only the commits still to push (`commitsFrom`), as before.
  - The header's count of files changed since your last approval moves to Phase 3, whose round summary lists the files.

### Phase 3 — C: commit and push in one review

- **Implementation:** a person's fix round asks the agent for its commit message in the run's folder, with the fix. A card on the code review shows the message, whether the pull request text changed, and the reply (the decision above). **Commit and push** commits the approved tree with that message after the checks, and pushes; no last review follows. The first send keeps its last review and quiz.
- **Acceptance:**
  - [x] `/simplify` ✅ (inline: the card's id from the brief's own `id()`, its placement in `addSendCard`, one `againText` for every text retry)
  - [x] `TestFixRound_CommitAndPush`: approval, checks, one commit of the approved tree with the agent's message, one push, the reply posted, no commit agent and no push review ✅
  - [x] `TestFixRound_NoMessageKeepsTheLastReview`, `TestFixRound_MessageChangedDuringTheReview`, `TestFixRound_HookFailsSendsTheWorkBack` (a `--no-verify` commit fails it), `TestFixRound_CommitAndPushOneOfSeveral` ✅
  - [x] Browser: `TestE2E_ExecFixRound` shows the card and takes one tap on **Commit and push** for a person's fix round ✅
- **Learn:**
  - `again()` returns to the same stage for the agent to retry. With no agent at that step it would loop, so a text problem or a commit that needs putting right falls back to the commit agent and the last review (`againText`).
  - The code review prompt still told the agent about a commit question that Phase 1 removed. It now names the button it shows.

### Phase 4 — E: a question on the run page when nothing changed

- **Audit:** which stops change nothing: a pause with no new work, a round with only a reply to post, a merge with unchanged text, the issue update. The run page's token and origin checks.
- **Implementation:** the run page shows the question under the timeline as a plain form, posted to `exec serve`, which checks the run's token and the origin. It stops reloading itself while a question waits. The answer goes where the waiting `exec` reads it. No review opens for these stops.
- **Acceptance:**
  - [x] `/simplify` ✅ (one `announce` for links, notice and browser; one read per answer; `library.ReadJSON`)
  - [x] `TestRunPage_Answer`: a posted answer is written for the run; no cookie, another or no origin, another question, or no pick is refused ✅
  - [x] `TestPaused_NothingChangedAsksOnThePage`: no review opens, and the answer moves the run on with the agent's answers and the typed text ✅
  - [x] Browser: the round-limit pause is answered on the run page, with no review opened (`TestE2E_ExecRoundLimit`) ✅
- **Learn:**
  - Only the pause can have nothing to show. The other stops open through `d.review` too, and each shows a page to approve: the goal, the plan, a goal change, the last review (where the issue update is already a question) and the merge.
  - A review's wait is an agent task (`TaskReview` with `Until`); the page's question has no agent, and `exec` itself waits on `answer.json`. A question keeps its id while unanswered, so an answer given while `exec` was down still counts.
  - "Nothing to show" is `changedFiles` empty in every repository, against the base the review would use; a changed protected file always shows, so Allow the change stays on a review.

### Phase 5 — docs and the browser suite

- **Acceptance:**
  - [x] `docs/cli.md` describes the buttons and the run-page questions, and passes `prereview check` ✅ (also Commit and push, the pull request and release pauses, the merge page's list, Read it in full; the stale commit-question lines removed)
  - [x] The full browser suite, once, on the final code ✅ (`go test -tags browser ./e2e`, ok in 1689s, at 4d2f0f2)

## Constraints

- Nothing is committed or pushed without a tap that says so.
- No recommended answer on a pause.
- A run with several repositories still gets one answer for each.

## Risks

- One tap is easy to make by mistake. The buttons are apart and labelled with what they do; **Stop the run** is not among them.
