# Plan: `prereview exec`, milestone 4

State: `Done: the plan (approved 2026-12-08), Phases 1 and 2 (its /simplify left). Next: Phase 3; nothing is pushed.` Tracked in [#310](https://github.com/livetemplate/prereview/issues/310). Builds on [milestone 3](PLAN-exec-m3.md) (PR #320).

What is left after milestone 3, from the plans' known gaps and the real run on client issue 177:

1. **A release step.** lvt#378 waited for a client release that had to be made by hand.
2. **The decisions brief** (open since milestone 1, Q8). `exec` does not report what it can find by itself, such as a skipped test or a new lint suppression. Headless, nobody asks you about the agent's own decisions.
3. **One review of several repositories.** A multi-repository run now shows one code review per repository.
4. **Three small fixes:** the stack gate that can loop, the cleanup message, and Q5.

Two gaps are decided against below: sealing `exec`'s records, and a check for promises outside a plan's Guards table.

## Decisions

### Small fixes

- The stack gate compares the work's tree, not file times. `exec stack` records the hash of the work's tree (`workTree`) when the stack starts. The gate passes when that hash is the tree the checks just passed.  
  alternative: the newest file time, as now.  
  because: a check that rewrites a file made the stack's run look old every round.
- When cleanup keeps a worktree only for files git ignores, it says so and names them, for example `node_modules/` and `dist/`, and says it can be removed. It still deletes nothing that is in no commit.  
  alternative: delete ignored files.  
  because: an ignored file can be a `.env`.
- Q5: after **Change the goal** at a pause, a run whose plan is approved goes straight back to the stage it paused at. The plan is not reviewed again.  
  alternative: review the plan again.  
  because: a goal change already has its own review, and the plan is not locked.

### The decisions brief

- At the code review, `exec` puts a card on each line that needs your judgment. Each card asks **Fine as is** or **Change it**. Two sources feed the cards:
  - what `exec` finds in the diff by itself, by the rules below
  - each line of the agent's `decisions.md`, at the file and line it names

  alternative: a summary file in the review.  
  because: a card sits on the code it is about, and works the same headless and in a session.

```mermaid
flowchart LR
  D[The work's diff] --> F[exec's rules find lines]
  N[decisions.md] --> C[Cards on those lines]
  F --> C
  C --> R{Reviewer}
  R -->|Fine as is| A[Code review can be approved]
  R -->|Change it| B[Back to the build, with the card]
  classDef agent fill:#268bd2,stroke:#268bd2,color:#fff
  classDef reviewer fill:#cb4b16,stroke:#cb4b16,color:#fff
  classDef tool fill:#586e75,stroke:#586e75,color:#fff
  class N,B agent
  class R reviewer
  class D,F,C,A tool
```

- Each card has a score: **high** for a skipped test, a removed assertion, a lint suppression and a CI or hook change; **low** for a new dependency, a deleted file and the agent's own decisions. The code review's approval waits until every high card is answered, as the last review waits for its quiz. A low card can be left, or all of them skipped with one tap: **Skip the low ones**. **Change it** sends the work back to the build, with the card's line and your comment.  
  alternative: hold for every card, or for none.  
  because: decided by the reviewer. The cards that matter hold; the rest can be skipped.
- With more than 6 cards, high cards come first; the rest after the 6th go into one card that lists them.  
  alternative: 12, or no limit.  
  because: decided by the reviewer. A short code review on a phone.

### A release step

- Each repository a multi-repository run merges before another can be released by the run. The goal and plan page asks once per repository how it is released: a command, or **The run does not release it**. The answer is kept in the library, like the pull request style.
- After such a repository's merge, its merge review asks **Release it** or **Not now**, and shows the exact command. Nothing is released before that review is approved.
- The release runs in a new worktree of the merged default branch, made for it and removed afterwards. Your checkout is not touched.  
  alternative: run it in your checkout.  
  because: a run never touches your checkouts.
- After the release, `exec` reruns the failed checks on the later pull requests. A repository that pins the version it uses gets the bump as a fix round, which you review like any other.  
  alternative: always bump.  
  because: lvt loads the client as `@latest`, and needed only a rerun.

```mermaid
flowchart LR
  M{Merge review: Release it?} -->|approved| W[Worktree of merged main]
  W --> X[exec runs the release command]
  X --> P[Wait until it is published]
  P --> Q[Rerun later pull requests' checks]
  Q -->|a pinned version| B[Bump as a fix round, reviewed]
  classDef agent fill:#268bd2,stroke:#268bd2,color:#fff
  classDef reviewer fill:#cb4b16,stroke:#cb4b16,color:#fff
  classDef tool fill:#586e75,stroke:#586e75,color:#fff
  class B agent
  class M reviewer
  class W,X,P,Q tool
```

- "Published" is a command too, asked with the release command, for example `npm view @livetemplate/client version`. `exec` reruns it every 30 seconds for up to 30 minutes, until its output holds the new version.

### One review of several repositories

- A multi-repository run has one code review, of a **review repository** `exec` builds in the run folder: a scratch git repository holding each repository's base commit and its work, side by side under the repository's name (`client/`, `lvt/`). The review diffs it against that base.  
  alternative: teach prereview several repositories in one review.  
  because: decided by the reviewer. No change to prereview's core.
- The copy is kept in step by the run page server, which runs for the whole run: it copies a changed file from a worktree into the review repository within a second. The agent edits the real worktrees, as now, and the comments' paths name them (`client/x.go` is `<run folder>/client/x.go`).  
  alternative: the agent runs a sync command after each edit.  
  because: that would rest on the agent remembering; the server does it.
- What is copied is what git would commit: tracked and new files, nothing git ignores.
- The approval is checked per repository: each worktree's tree must match its part of the review repository as approved. The commit question has one step per repository.

```mermaid
flowchart LR
  W1[client worktree] --> S[Run page server copies changes]
  W2[lvt worktree] --> S
  S --> R[Review repository: client/ and lvt/]
  R --> V{One code review}
  V -->|comments name the real paths| A[Agent edits the worktrees]
  A --> W1
  A --> W2
  classDef agent fill:#268bd2,stroke:#268bd2,color:#fff
  classDef reviewer fill:#cb4b16,stroke:#cb4b16,color:#fff
  classDef tool fill:#586e75,stroke:#586e75,color:#fff
  class A agent
  class V reviewer
  class W1,W2,S,R tool
```

### Decided against

- `exec`'s records stay apart from the agent's folder, and unsigned. The agent runs as the same user, so it can read any key that would sign them.  
  alternative: sign them with a key in the library.
- A promise outside a plan's `## Guards` table stays the judge's to find. prereview calls no model.  
  alternative: have the agent check its own plan.

## Guards

| Guard | Enforced by |
|---|---|
| Nothing is released before the merge review is approved | `exec`: it reads that review's answer before it runs the command |
| A release never runs in your checkout | `exec`: the release worktree is made from the merged commit |
| The code review is not approved with a high card unanswered | new `TestBrief_UnansweredHoldsApproval` |
| The stack gate does not loop on a rewritten file | new `TestStack_TreeNotTimes` |
| The combined review shows the work as it is | the run page server's copy, new `TestReviewRepo_FollowsTheWorktrees` |
| A combined approval covers each repository's work | `exec`: each worktree's tree against its approved part, new `TestReviewRepo_ApprovalPerRepository` |

## Files

| Path | Change |
|---|---|
| `internal/execrun/stack.go` | The tree hash at the stack's start, and the gate |
| `internal/execrun/watch.go` | The cleanup message; the release question and step after a merge |
| `internal/execrun/goalchange.go` | Q5: back to the stage it paused at |
| `internal/execrun/brief.go` (new?) | The rules, the cards, and holding the approval |
| `internal/execrun/release.go` (new?) | The release question, its worktree, the published check, the reruns |
| `internal/execrun/prstyle.go` | The release command kept beside the pull request style |
| `internal/execrun/forge.go` | Rerun a pull request's failed checks |
| `internal/execrun/reviewrepo.go` (new?) | Build the review repository; check an approval per repository |
| `internal/runpage/runpage.go`, `exec_serve.go` | Keep the review repository in step with the worktrees |
| `internal/execrun/multi.go` | One code review instead of one per repository |
| `docs/cli.md` | Each of these |

## Contract: the brief's rules

Each rule finds lines in the diff. A rule names the files it reads.

| Rule | Score | Files | Finds an added line that |
|---|---|---|---|
| skipped test | high | `*_test.go`, `*.test.*`, `*.spec.*`, `test_*.py` | skips a test: `t.Skip(`, `.skip(`, `xit(`, `@pytest.mark.skip` |
| removed assertion | high | the same | a removed line holds an assertion and no added line replaces it |
| lint suppression | high | all | `//nolint`, `eslint-disable`, `# noqa`, `@ts-ignore`, `#[allow(` |
| CI or hook change | high | `.github/**`, `.githooks/**`, `lefthook.yml` | any change |
| new dependency | low | `go.mod`, `package.json`, `requirements*.txt`, `Cargo.toml` | adds a dependency |
| deleted file | low | all | a file the work deletes |
| the agent's decision | low | the file `decisions.md` names | the line it names |

## Assumptions to verify

- D1: a line-anchored question can sit on a diff line of a review of a git worktree, on either side (Phase 2).
- D2: client's `release.sh` runs in a worktree that is not the main checkout (Phase 3).
- D3: `gh run rerun --failed` reruns the checks of a pull request's latest run (Phase 3).
- D4: a review's refresh notice fires when a file in its repository changes by copy, as when an agent edits it (Phase 4).

## Phases

### Phase 1 — small fixes

- **Audit:** where `workTree` can be reached from `exec stack`, which does not lock the run.
- **Implementation:** the tree hash, the cleanup message, Q5.
- **Acceptance:**
  - [x] `/simplify`
  - [x] `TestStack_TreeNotTimes`: a check that rewrites a file does not send the work back
  - [x] `TestCleanup_NamesIgnoredFiles`
  - [x] `TestGoalChange_AtPauseReturnsToTheStage`
- **Learn:**
  - Q5 already held: a goal change from a pause goes back to the build, or to the checks from the code review, with no plan review. The test pins it; no code changed.
  - The tree is computed with a scratch index of its own in the run's folder: a stack started in the background can run while the run checks an approval, which uses another.

### Phase 2 — the decisions brief

- **Audit:** D1.
- **Implementation:** the rules, the cards, the hold on approval, Change it.
- **Acceptance:**
  - [ ] `/simplify`
  - [x] `TestBrief_Rules`: one case for each rule in the table
  - [x] `TestBrief_UnansweredHoldsApproval`: an unanswered high card holds; low ones do not, and Skip the low ones answers them all; `TestBrief_ChangeItGoesBack`; `TestBrief_Limit`
  - [x] A browser test at 390 px: a card on its line, answered (`TestE2E_ExecBrief`, 15 runs in a row)
- **Learn:**
  - D1 holds: a line question sits on its diff line in a review of a worktree, on either side.
  - No **Skip the low ones** button: low cards never hold the approval, so leaving them is skipping them. A button would need exec to act while the review is open, which it does not.
  - Reopening a review just after it ended failed about one time in nine: the old server, shutting down, no longer answered `--replace`'s check, so `--replace` refused. It now waits for such a server to exit by itself, and signals nothing it cannot confirm (`TestClaimServerLock_ReplaceWaitsForAnExitingServer`). The browser test's `exec` helper now shows a failed review's log.

### Phase 3 — the release step

- **Audit:** D2, D3.
- **Implementation:** the question, the merge review's Release it, the worktree, the published check, the reruns and the bump.
- **Acceptance:**
  - [ ] `/simplify`
  - [ ] `TestRelease_OnlyAfterApproval`; `TestRelease_NeverInTheCheckout`; `TestRelease_RerunsLaterChecks`
  - [ ] A browser test: the merge review shows the command; nothing runs before the approval
  - [ ] A real two-repository run whose second pull request merges after the run releases the first
- **Learn:**

### Phase 4 — one review of several repositories

- **Audit:** D4; how `workTree` and the approval check take a path prefix.
- **Implementation:** the review repository, the copy in the run page server, one code review, the per-repository approval and commit question.
- **Acceptance:**
  - [ ] `/simplify`
  - [ ] `TestReviewRepo_FollowsTheWorktrees`; `TestReviewRepo_ApprovalPerRepository`; `TestReviewRepo_IgnoredFilesLeftOut`
  - [ ] A browser test: one review shows both repositories' changes, a comment on each reaches the right worktree, and an edit shows after a refresh
- **Learn:**

## Constraints

- No commit, push, release or post without the reviewer's yes, except the bot rule of milestone 2.
- A run started before this milestone is asked nothing new.
- prereview calls no model.

## Open questions

| # | Question | Severity |
|---|---|---|
| M4-1 | One review of several repositories: a built review repository (decided) | High |
| M4-2 | Does an unanswered card hold the code review's approval: high cards hold, low ones can be skipped (decided) | Medium |
| M4-3 | Is 12 cards the right limit: 6 (decided) | Low |

## Risks

- **A release cannot be undone.** It is asked on the merge review with the exact command, runs once, and a failure stops the run with its output.
- **Phase 4 is the largest.** If its audit finds the copy cannot keep up, or the refresh does not fire, it moves to a milestone of its own and this plan ends at Phase 3.
