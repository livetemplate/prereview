# Plan: `prereview exec`, milestone 4

State: `Done: the plan (approved 2026-12-08, Phase 3 added and approved 2026-12-09), Phases 1 to 8 and 3b, and milestone 5 (PLAN-exec-m5.md) on this branch at the reviewer's word; the full browser suite passed (2026-12-11) before Phase 8 and is to run again on the final code. PR #321 open; the commits since 78db752 are local. Next: the reviewer's word on pushing; the #584 run (r-2ef8) through #597's merge; a real release run, and a real run on a repository with house rules and one with no git; no merge or release without the reviewer's word.` Tracked in [#310](https://github.com/livetemplate/prereview/issues/310). Builds on [milestone 3](PLAN-exec-m3.md) (PR #320).

What is left after milestone 3, from the plans' known gaps and the real run on client issue 177:

1. **A release step.** lvt#378 waited for a client release that had to be made by hand.
2. **The decisions brief** (open since milestone 1, Q8). `exec` does not report what it can find by itself, such as a skipped test or a new lint suppression. Headless, nobody asks you about the agent's own decisions.
3. **One review of several repositories.** A multi-repository run now shows one code review per repository.
4. **Three small fixes:** the stack gate that can loop, the cleanup message, and Q5.
5. **Any folder, any way to send** (found 2026-12-09, in a real run). `exec` stops in a folder that is not a git repository. Its skill tells the agent a run ends at a GitHub pull request, so the agent refused there. Companies send changes in other ways.
6. **A question the page can't see** (found 2026-12-10). An agent that asks with its options UI asks in its terminal, so the review or run page shows it still working. Headless, it has no such tool: it writes the question as its last reply, and exec takes that for finished work.

Two gaps are decided against below: sealing `exec`'s records, and a check for promises outside a plan's Guards table.

## Decisions

### Small fixes

- With several repositories, the plan and goal drafts say a later repository is checked against the earlier ones' worktrees before any release, through the run's `go.work`. A release is asked at the merge review, never a stop condition, and a goal's commands take the timeouts the repository's CI or hooks use. Found on the reviewer's first two-repository run (livetemplate#584): the goal stopped for "the maintainer runs the release", ran docs with `GOWORK=off`, and gave a 150s package `-timeout=120s`.  
  alternative: none considered.
- A headless agent has no time or spend limit: no `--max-budget-usd` and no wall clock. The goal's turn limit stays. Decided by the reviewer on 2026-12-09.  
  alternative: 45 minutes and 5 USD per run of the agent, as since milestone 1.  
  because: `claude -p` uses the subscription Claude Code is signed in with, and a large build ran 17 minutes for $4.49 of a $5 cap.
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

### Any folder, any way to send

- The skill, `exec`'s usage text and the docs describe a run as taking a task to a change, sent for review the way the team sends changes. They no longer say a run ends at a pull request, or that the folder must already be a git repository.  
  alternative: none considered.
- In a folder that is in no git repository and holds none, `exec` does not stop. It hands the agent a task: ask the user, with its options UI, whether to make the folder a git repository. The agent says why: the run needs it for its own copy, its reviews and its checks. If they agree, the agent runs `git init`, adds a `.gitignore` for build output, and commits the folder as it is. `exec` then goes on with that repository. Headless, there is nobody to ask: the run stops with the same question.  
  alternative: `exec` copies the folder into a private repository and writes the result back.  
  because: decided by the reviewer.
- `exec` never makes the repository itself. After the task it checks that the folder is a git repository with a commit, and asks again if it is not.
- How a repository's changes are sent is found by research, the first time a run uses it. The agent reads what it can reach: the repository's contributing guide and docs, its remotes, its CI files, the tools installed (`gh`, `glab`, `git-review`, and others), and internal docs. It writes a proposal: the way changes are sent, the exact commands that send one, and how to see the review's state, if the team has one. The goal and plan page asks: the proposal, as the recommended answer; a GitHub pull request, when the remote is on GitHub; or typed. The answer is kept per repository, beside the pull request style.  
  alternative: adapters built in for GitLab, Gerrit and patch files.  
  because: decided by the reviewer. Each company does it its own way, and research finds theirs.
- After the last review is approved, `exec` runs the confirmed commands exactly as you saw them, from the run's worktree. With no way to see the review's state, the run ends at **sent**, showing what the commands printed.
- A GitHub pull request stays built in, with the watch and merge stages of milestone 2. With no way kept, because the question went unanswered, a run opens a pull request only when its host adapter serves the remote (`Forge.Hosts`: github.com for `gh`), and otherwise pushes the branch. Runs from before this milestone open a pull request, as they always did. Changed 2026-12-11 at the reviewer's word: exec depends on git, not on a host.  
  alternative: a pull request whatever the remote, as Phase 3 first kept.  
  because: a run may have no GitHub access, or a remote on another host.

```mermaid
flowchart LR
  F[Folder] -->|not a git repository| A[Agent asks you, then makes one]
  A --> X[exec checks it is a repository]
  F -->|a git repository| R[Research: how changes are sent here]
  X --> R
  R --> Q{Goal and plan page: confirm the way to send}
  Q --> L{Last review}
  L -->|approved| S[exec runs the confirmed commands]
  classDef agent fill:#268bd2,stroke:#268bd2,color:#fff
  classDef reviewer fill:#cb4b16,stroke:#cb4b16,color:#fff
  classDef tool fill:#586e75,stroke:#586e75,color:#fff
  class A,R agent
  class Q,L reviewer
  class F,X,S tool
```

### A release step

- Each repository a multi-repository run merges before another can be released by the run. The goal and plan page asks once per repository how it is released: a command, or **The run does not release it**. The answer is kept in the library, like the pull request style.
- After such a repository's merge, its merge review asks **Release it** or **Not now**, and shows the exact command. Nothing is released before that review is approved.
- The release runs in a fresh clone of the remote at its default branch, made for it and deleted after, with repository settings and hooks off. It runs only when that branch holds the approved change, found by patch id in its last 20 commits. Your checkout is never touched.  
  alternative: your checkout, guarded (decided first, 2026-12-09); a second worktree.  
  because: client's `release.sh` refuses a detached HEAD and must release from `main`, which a worktree cannot check out while your checkout has it, but a clone can. Your checkout shares its git files (hooks, alternates, replace refs, includes) with the agent's worktree, so a release there could be steered. Reviewer decided, 2026-12-09.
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
- The review is told the folder is a copy, by a flag exec passes (`--copy-of <run folder>`). A change on disk is then never the reviewer's own edit. The agent's "done" waits until the copy has been quiet for 3 seconds, and only then offers the refresh. Edit is off, and Edit in IDE opens the worktree's file.  
  alternative: the agent runs a sync command before it says done.  
  because: decided by the reviewer (2026-12-09). Without it, a copy that lands after "done" read as the reviewer's edit, and no refresh was offered.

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

### House rules

Added 2026-12-09 at the reviewer's request: a run should use the team's own rules, house style and skills, found for everyone, with no guess at where it runs.

- Every plan draft finds the team's rules and the agent's skills, and lists them in a "## House rules" table: Rule or skill, Where found, When. When is build, before the code review, or before sending.  
  alternative: a question card per found rule.  
  because: reviewer decided, 2026-12-09. One table, confirmed by approving the plan, keeps the goal page short.
- The approved rows are fixed at the plan's approval (`Run.Rules`) and kept per repository (`RepoSettings.Rules`). The next plan there is handed them to check.  
  alternative: none considered
- A check skill runs before the code review, inside the build task. The agent records each in `house-checks.md` under a heading with its name; the check stage sends the work back until every check row has one.  
  alternative: after the code approval, shown in the last review.  
  because: reviewer decided, 2026-12-09. Findings are fixed before the reviewer spends time on the code.
- Sending adapts to the team's own tools. The send research also reads any skill or script that makes a change request, asks the user what it cannot find out, and writes commands; those are confirmed and kept as before. The before-sending rows go to the task that writes the description.  
  alternative: the agent runs the sending skill itself after approval.  
  because: reviewer decided, 2026-12-09: prereview adapts its sending, then records it for later.

### Decided against

- `exec`'s records stay apart from the agent's folder, and unsigned. The agent runs as the same user, so it can read any key that would sign them.  
  alternative: sign them with a key in the library.
- A promise outside a plan's `## Guards` table stays the judge's to find. prereview calls no model.  
  alternative: have the agent check its own plan.

### Questions on the page (Phase 6)

- A PreToolUse hook on `AskUserQuestion` asks the agent's question in both places. In a folder under a running review (the running-reviews record), the question becomes a card there (`prereview ask`'s own path), and the terminal prints it with its options. The tool is blocked with exit 2. The message tells the agent to take the first answer: the user's reply in the terminal, or the card's in a snapshot. An answer in the terminal closes the card. Changed by the reviewer on 2026-12-10, from page only: "if I'm looking at the terminal, I might not be looking at the review".  
  alternative: the picker in the terminal and a card on the page.  
  because: a hook cannot close the picker once the page is answered, so the agent would wait on the terminal.
- In an exec run's worktree, between reviews, the hook runs a new `exec ask <run> --file <question>`. It pauses the run with the agent's question as a step of the paused question. The answer goes into the next build's notes. Headless, the build prompt tells the agent to ask with `exec ask` and stop, since `claude -p` has no `AskUserQuestion`.  
  alternative: a question card on the run page with no pause.  
  because: a pause already stops the work, waits on the reviewer and hands the answer back.
- A card asked through the hook sits on the file the reviewer looked at last (`last-look.json`), else the first file the review lists as changed, as a file question. Drift from "the first file the review lists": the card goes where the reviewer is.  
  alternative: a card at the top of the review, which needs a new template.
- No review and no run for the folder: the hook exits 0, and the question opens in the terminal as today. `PREREVIEW_ASK=terminal` keeps every question in the terminal.  
  alternative: none considered.
- The hook is a flag on `check` (`prereview check --ask-hook`), installed beside the existing hook entry, for the same reason as that one: an older prereview on PATH rejects an unknown flag at once.  
  alternative: none considered.

```mermaid
flowchart LR
  A[Agent calls AskUserQuestion] --> H{Hook: what runs in this folder}
  H -->|a review| C[Card on the review page]
  H -->|an exec run| P[exec ask: the run pauses with the question]
  H -->|nothing| T[Terminal, as today]
  C --> W[Answer reaches the agent in a snapshot]
  P --> N[Answer goes into the next build notes]
```

### When main moves on (Phase 7)

Found in the #584 run on 2026-12-10: livetemplate main released v0.30.2 while #597 was open, and the two clashed in `CHANGELOG.md`. GitHub runs no checks on a pull request that cannot merge, so the watch saw nothing failing and offered the merge. 6f07d57 sent the conflict to a fix round. The agent merged main in correctly (`9e21154d`). The bot rule then refused the merge commit and undid it with `git reset --soft`, which turned main's two commits into loose edits in the run's change.

- The watch finds a conflict with git alone: it reads the base's tip with `ls-remote`, and when the last push or that tip has moved, fetches it and lets `git merge-tree` try the merge. The base is the branch the worktree was cut from (`BaseBranch`, kept at the cut), or for a run from before that, the remote's default branch. A conflict starts a base merge at once. It is not a fix item that can be marked seen. This replaces 6f07d57's fix item.  
  alternative: GitHub's `mergeable` and `baseRefName`, as first built.  
  because: decided by the reviewer on 2026-12-11: a host field ties the run to that host, and GitHub reports `UNKNOWN` for a while after each push.
- The fetch, `ls-remote` and the automatic merge run in a new bare repository that writes its objects to the worktree's, with `safeGit`.  
  alternative: in the worktree.  
  because: its configuration is the agent's to write; a url rewrite or a merge driver there would change what the reviewer is shown.
- exec fetches the base from the run's fixed `PushURL`, records the fetched tip, and runs `git merge --no-commit` in the worktree. The agent gets a resolve task: resolve the conflicts so both sides' changes stay, run the checks, and do not commit.  
  alternative: the agent fetches and merges, as in 6f07d57.  
  because: the remote and the base commit are then fixed by exec, as the release step fixes them.
- The code review shows only the resolution. Its base is a commit exec builds from `git merge-tree --write-tree <Pushed> <base tip>`: the automatic merge, with conflict markers in the files that clashed. Against it, the worktree differs only where the agent resolved something. On #597 that is 4 lines of `CHANGELOG.md`.  
  alternative: the worktree against `Pushed`, which shows all of main's new commits as the run's work.
- The commit task makes the merge commit (`git commit --no-edit` with `MERGE_HEAD` set), so the repository's hooks run. `strayCommits` allows exactly one merge: parents `[Pushed, the recorded base tip]`, tree equal to `CodeApproved`. Commit spans (the push page, the stray check, the commit lists) use `--first-parent`, so main's commits are not listed as the run's.  
  alternative: exec makes the merge commit, which skips the repository's pre-commit hook.
- After the push, `Base` moves to the recorded base tip. The release step's check compares the squash on main with `Base..Pushed`, which then holds only the run's change.  
  alternative: none considered.
- The push is a plain fast-forward on the run's branch, never forced.  
  alternative: a rebase, which needs a force push.

```mermaid
flowchart LR
  W[Watch: the PR conflicts] --> F[exec fetches the base from PushURL and merges with no commit]
  F --> R[Resolve task: the agent fixes the conflicts]
  R --> C[Checks]
  C --> V[Code review against the automatic merge: only the resolution]
  V --> K[Commit task: the merge commit, hooks run]
  K --> P[Push review, then a plain push]
  P --> B[Base moves to the merged base tip]
  B --> W
```

## Guards

| Guard | Enforced by |
|---|---|
| Nothing is released before the merge review is approved | `exec`: it reads that review's answer before it runs the command |
| A release never runs in your checkout, and only on a default branch that holds the approved change | `exec`: a fresh clone and a patch-id check; new `TestRelease_OnlyAfterApproval`, `TestRelease_ChangeNotOnMainStops` |
| The work reaches the code review only with a record for every approved check rule | `exec`: `houseChecksProblem` in the check stage; new `TestHouseRules_ThroughARun`. That each skill ran is up to the agent |
| The code review is not approved with a high card unanswered | new `TestBrief_UnansweredHoldsApproval` |
| The stack gate does not loop on a rewritten file | new `TestStack_TreeNotTimes` |
| You are asked before a folder is made a git repository | the agent |
| `exec` never makes a repository itself; it checks one was made | new `TestExec_NoGitAsksForARepository` |
| Only the commands you confirmed send the change, and only after the last review | `exec`: it runs the kept commands; new `TestSend_RunsOnlyTheConfirmedCommands` |
| The combined review shows the work as it is | the run page server's copy, new `TestReviewRepo_FollowsTheWorktrees` |
| A combined approval covers each repository's work | `exec`: each worktree's tree against its approved part, new `TestReviewRepo_ApprovalPerRepository` |

## Files

| Path | Change |
|---|---|
| `internal/execrun/stack.go` | The tree hash at the stack's start, and the gate |
| `internal/execrun/watch.go` | The cleanup message; the release question and step after a merge |
| `internal/execrun/goalchange.go` | Q5: back to the stage it paused at |
| `internal/execrun/brief.go` (new?) | The rules, the cards, and holding the approval |
| `exec_cmd.go`, `internal/execrun/run.go` | A run in a folder with no git repository: the task, then the check |
| `internal/execrun/send.go` (new?), `prompts/send-research.md` (new?) | The research task, the question, the kept way to send, running it |
| `skill/SKILL.md`, `docs/cli.md` | A run takes a task to a change, sent the team's way |
| `internal/execrun/release.go` (new?) | The release question, its worktree, the published check, the reruns |
| `internal/execrun/prstyle.go` | The release command kept beside the pull request style |
| `internal/execrun/forge.go` | Rerun a pull request's failed checks |
| `internal/execrun/reviewrepo.go` (new?) | Build the review repository; check an approval per repository |
| `exec_serve.go` | Keep the review repository in step with the worktrees, every second |
| `main.go`, `server.go`, `internal/review/hold.go`, `state_edit.go`, `agentcursor.go` | `--copy-of`: no reviewer edits on a copy, a short settle after "done", Edit off, Edit in IDE on the worktree |
| `internal/execrun/multi.go` | One code review instead of one per repository |
| `hook_cmd.go`, `check_cmd.go`, `internal/skills/claudehook.go` | `check --ask-hook` and its PreToolUse entry |
| `ask_cmd.go`, `links.go` | A card from the hook's input; the review whose folder holds the agent's |
| `exec_cmd.go`, `internal/execrun/build.go`, `prompts/build.md` | `exec ask`: the pause with the agent's question; the headless prompt |
| `skill/SKILL.md` | Ask with `prereview ask`; the hook covers an agent that forgets |
| `docs/cli.md` | Each of these |
| `internal/execrun/watch.go`, `internal/execrun/worktree.go` | Phase 7: the git conflict check in the watch; `BaseBranch` kept at the cut |
| `internal/execrun/forge.go`, `internal/execrun/send.go` | `Forge.Hosts`; with no way kept, a pull request only on a remote the host serves |
| `internal/execrun/basemerge.go` | The fetch from `PushURL`, `merge --no-commit`, the resolve task (the fix stage's prompt), the review base from `merge-tree` |
| `internal/execrun/ship.go`, `internal/execrun/brief.go`, `internal/execrun/multi.go` | One merge allowed in `strayCommits`; `--first-parent` spans; the review base; `Base` after the push |
| `e2e/e2e_watch_test.go`, `e2e/e2e_basemerge_test.go`, `e2e/e2e_exec_test.go` | A real conflict on the remote; the browser test; tests keep "a pull request" as their answer (`sendsByPR`) |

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
- D2: client's `release.sh` runs in a worktree that is not the main checkout (Phase 4).
- D3: `gh run rerun --failed` reruns the checks of a pull request's latest run (Phase 4).
- D4: a review's refresh notice fires when a file in its repository changes by copy, as when an agent edits it (Phase 5).
- D5: a run can start before its repository exists, and take the repository once the agent makes it (Phase 3).
- D6: a PreToolUse hook that exits 2 stops `AskUserQuestion`, and the agent reads its stderr (Phase 6). Checked in a real Claude Code session, since `claude -p` has no such tool.
- D7: `AskUserQuestion`'s input is `questions`, each with `question`, `header`, `options` (`label`, `description`) and `multiSelect` (Phase 6).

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
  - [x] `/simplify`
  - [x] `TestBrief_Rules`: one case for each rule in the table
  - [x] `TestBrief_UnansweredHoldsApproval`: an unanswered high card holds; low ones do not, and Skip the low ones answers them all; `TestBrief_ChangeItGoesBack`; `TestBrief_Limit`
  - [x] A browser test at 390 px: a card on its line, answered (`TestE2E_ExecBrief`, 15 runs in a row)
- **Learn:**
  - D1 holds: a line question sits on its diff line in a review of a worktree, on either side.
  - No **Skip the low ones** button: low cards never hold the approval, so leaving them is skipping them. A button would need exec to act while the review is open, which it does not.
  - Reopening a review just after it ended failed about one time in nine: the old server, shutting down, no longer answered `--replace`'s check, so `--replace` refused. It now waits for such a server to exit by itself, and signals nothing it cannot confirm (`TestClaimServerLock_ReplaceWaitsForAnExitingServer`). The browser test's `exec` helper now shows a failed review's log.

### Phase 3 — any folder, any way to send

- **Audit:** D5; every place that says pull request where it means the change sent.
- **Implementation:** the wording; the no-git task and its check; the research task, its question, the kept way to send, and running it after the last review.
- **Acceptance:**
  - [x] `/simplify`
  - [x] `TestExec_NoGitAsksForARepository`: the task is handed out, exec goes on once the repository exists, and it runs no `git init` itself
  - [x] `TestSend_ResearchAsked`; `TestSend_RunsOnlyTheConfirmedCommands`; `TestSend_GitHubStaysBuiltIn`; `TestSend_QuestionIsValid`
  - [x] `skill/SKILL.md` and `docs/cli.md` no longer say a run ends at a pull request (`TestSkill_ExecIsNotOnlyPullRequests`)
  - [x] A browser test: the way to send, asked on the goal and plan page (`TestE2E_RunPage`, at 390 px)
  - [ ] A real run in a folder with no git repository
- **Learn:**
  - D5 did not need building: no run is made until the folder is a repository. `exec` prints the task and exits; the agent runs the same command again once the user agreed and the repository exists.
  - The research is part of the plan task, as a "## How changes are sent" part with the commands. It is not a task of its own: the plan task already reads the repository, and the proposal is on the page the reviewer approves.
  - With nothing kept, a run opens a pull request, as before. Defaulting to "push the branch" off GitHub changed what an unanswered run did, and broke four browser tests that fake GitHub with a local remote.
  - The security review found the confirmed commands ran in the agent's worktree, where the agent controls the files, the hooks and the remote. They now run in a clean checkout of the approved commit, with hooks and the ext and fd protocols off. The way, the repository and origin's address are fixed when the last review is built, and the commands are shown byte for byte in the part the approval checks (`TestSend_CleanCheckoutAndRemoteFixed`).
  - With no proposal and no GitHub remote, the question had one option, which a review refuses; the unit tests' fake did not validate. It now offers "I'll type the commands", and `TestSend_QuestionIsValid` runs the real validator.

### Phase 3b — house rules

- **Audit:** the plan-draft prompt's parts; how build, the code review and the commit task get their data.
- **Implementation:** `houserules.go` (`planRules`, `missingChecks`, `keepRules`, `knownRules`); `planTable` shared with Guards; the prompts.
- **Acceptance:**
  - [x] `/simplify`: one heading reader, the check record gated in one place, the kept rules read only for the plan
  - [x] `TestHouseRules_FromThePlan`; `TestHouseRules_ChecksRecordRequired`; `TestHouseRules_KeptForTheNextPlan`; `TestHouseRules_ThroughARun`
  - [ ] A real run finds the code-check skill and the change-request skill, and asks what it cannot find out
- **Learn:**
  - The record check reads headings only. It proves the agent wrote about each rule, not that the skill ran; the Guards row says so.

### Phase 4 — the release step

- **Audit:** D2, D3.
- **Implementation:** the question, the merge review's Release it, the worktree, the published check, the reruns and the bump.
- **Acceptance:**
  - [x] `/simplify`
  - [x] `TestRelease_OnlyAfterApproval` (Release it runs it in a fresh clone, leaves the checkout as it was, and reruns the next pull request's checks); `TestRelease_NotNowRunsNothing`; `TestRelease_ChangeNotOnMainStops`; `TestRelease_WaitsUntilPublished`; `TestRelease_AskedForEarlierRepositories`
  - [x] A browser test: the merge review shows the command; nothing runs before the approval (`TestE2E_ExecTwoRepos`, after both pull requests are open)
  - [ ] A real two-repository run whose second pull request merges after the run releases the first
- **Learn:**
  - D2 failed: client's `release.sh` refuses a detached HEAD and releases from `main`, which a second worktree cannot check out. The reviewer first chose their checkout, guarded. The security review then found the checkout shares more git files with the agent's worktree than a fingerprint covers. The release moved to a fresh clone of the remote.
  - "Published" is a check command that succeeds once the release is out, not a match on its output: simpler to write, and any check can say it.
  - A repository that pins the version it uses gets no bump step of its own: after the rerun, its failing check goes to the watch's fix round, which the reviewer reviews like any other.
  - D3 is not checked against GitHub: `gh run list --commit <head> --status failure` then `gh run rerun --failed` on each is untested outside the fake.
  - The security review found the release looked its command up again when it ran, so a kept command changed while the merge review was open would run unseen. The command, its published check and the repository's key are now fixed when the review opens, and the question's id names them (`TestRelease_RunsWhatTheReviewShowed`, `TestRelease_AddressMovedStops`).
  - The send path drew four rounds of security findings. It ends at a fresh clone of the commit whose only setting is origin, set to the push address the last review showed; the user's own git settings still apply.

### Phase 5 — one review of several repositories

- **Audit:** D4; how `workTree` and the approval check take a path prefix.
- **Implementation:** `reviewrepo.go` (the review repository, its sync, `codeReviewAll`); `codeReview` split into `openWorkReview` and `briefVerdict`, which both use; the copy in the run page server; `--copy-of`.
- **Acceptance:**
  - [x] `/simplify`: one loop over the changed repositories (`onNamed`), `changedRepos` reused, git input through `gitIn`
  - [x] `TestReviewRepo_FollowsTheWorktrees`; `TestReviewRepo_ApprovalPerRepository`; `TestReviewRepo_IgnoredFilesLeftOut`; `TestEditSettle_CopyAfterDone`
  - [x] A browser test: one review shows both repositories' changes, a comment on each reaches the right worktree, and an edit shows after a refresh (`TestE2E_ExecTwoRepos`, 5 runs in a row)
- **Learn:**
  - D4 held for a copy that lands while the agent works. One that lands after its "done" read as the reviewer's edit in another editor: no refresh, and then a 45-second wait. That needed the flag.
  - The "done" itself offered a refresh before the copy landed, so the reviewer could refresh into the old text. On a copy, the done now waits for the copy to settle (`TestE2E_ExecTwoRepos` timed this: 3 failures in 8 runs before, none in 6 after).
  - The review repository poses as a run of one's worktree, so the review, the brief and the anchor run on it unchanged. It takes its objects from the repositories (alternates) and is updated with `read-tree --reset -u`, which rewrites only changed files.
  - Each repository now has its own merge page (`merge-<name>.md`). With one `merge.md`, the first repository's answered release question showed on the second one's merge review.
### Phase 6 — questions on the page

- **Audit:** D6, D7; how the running-reviews record maps a folder to a review; where the existing hook entry is written and when.
- **Implementation:** `check --ask-hook`; `exec ask` and the paused question's extra step; the build prompt for headless runs; the hook entry; the skill and `docs/cli.md`.
- **Acceptance:**
  - [x] `/simplify`: the card made through `prereview ask`'s helpers (`normalizeAsk`, `checkAsk`, `appendAsk`), `LoadFileMarks` and `gitdiff.ListFiles` reused, records filtered by folder before any server is asked, one take of the pause and its questions (`takePauseRequest`, `pauseAsking`, `clearPause`)
  - [x] `TestAskHook_CardOnTheReview`, `TestAskHook_ReviewCandidates`, `TestAskHook_TerminalText`, `TestAskHook_PausesTheRun`
  - [x] `TestAskHook_NothingRunningLetsItThrough` and `PREREVIEW_ASK=terminal`: exit 0, nothing written
  - [x] `TestExecAsk_PausesWithTheQuestion`, `TestExecAsk_AnswerReachesTheNextTask`, `TestExecAsk_Refused`
  - [x] `TestPromptsRender_BuildAsksWithExecAsk`
  - [x] A browser test: a question from the hook shows as a card with its recommended option, the terminal text lists the options, and the reviewer's tap reaches the agent's snapshot (`TestE2E_QuestionFromTheHook`)
- **Learn:**
  - D6 and D7 held in a real session (tmux, a project-level hook): exit 2 blocks `AskUserQuestion`, and the agent reads and follows the hook's stderr. The input has no recommended field; agents put "(Recommended)" in the label.
  - `claude -p` has no `AskUserQuestion`. A headless agent writes its question as its last reply and ends, and exec took that for finished work.
  - The paused question's own step is read on its own now (`pausedStep`): with the agent's steps beside it, an agent option labeled "Carry on" would have ruled on the run.

### Phase 7 — when main moves on

- **Audit:** every `from()` caller, sorted into the reviewer's diff, commit spans and the merge check; `releaseClone` after a base merge; the fake `gh` scripts in `e2e/`.
- **Implementation:** the conflict trigger in the watch; the fetch and `merge --no-commit`; the resolve task; the review base from `merge-tree`; `strayCommits` and the spans; `Base` after the push; the git conflict check and `BaseBranch`; the default send way through `Forge.Hosts`.
- **Acceptance:**
  - [x] `/simplify`: one start for every fix round (`beginRound`) and one rounds limit; the worktree check through `changed`; one `rev-list` for the merge commit; `reviewEnv` for the automatic merge
  - [x] `TestWatch_ConflictStartsABaseMerge`: git finds the conflict, whatever `Seen` holds; a run with no `BaseBranch` merges the remote's default branch
  - [x] `TestWatch_NoConflictNoBaseMerge`: a base that moved with no clash, or that the remote does not have, starts nothing
  - [x] `TestBaseMerge_AgentConfigIgnored`: a merge driver or url rewrite in the worktree changes nothing the reviewer is shown
  - [x] `TestSend_NoHostPushesTheBranch`, `TestOnGitHub`: with no way kept, a remote no host serves gets its branch pushed
  - [x] `TestBaseMerge_ReviewShowsOnlyTheResolution`: the code review's base is the automatic merge; the one merge commit is pushed, and `Base` moves to main's tip
  - [x] `TestBaseMerge_OtherCommitsRefused`: a commit beside the merge is refused, with how to start again
  - [x] `TestRelease_AfterABaseMerge`: the release check passes on the squash of a branch that merged main
  - [x] A browser test: a real conflict on the remote, which the fake `gh` knows nothing of, goes through the resolve task, the code review (only the resolved file listed) and the push (`TestE2E_ExecBaseMerge`)
  - [ ] The #584 run: reset the livetemplate worktree to `79900608`, drop the stale `work/.prereview` store, set the stage to watch, resume on the new binary, and merge #597
- **Learn:**
  - A conflict sent to the agent as a fix item could not work: the agent's merge commit was refused as a stray commit, and undoing it flattened main's changes into the run's work. exec has to start the merge itself.
  - `git merge-tree --write-tree` exits 1 on a conflict and still writes the tree, conflict markers included.
  - Reading GitHub's `mergeable` made the trigger GitHub's. git answers the same question, and the reviewer ruled that exec must not need a host.
  - A second push review shares the run's review store, so the quiz answered on the first push is still there and no new one is asked.

### Phase 8 — the round limit, optional

Asked by the reviewer on 2026-12-11, at the #584 run's second pause at the limit; they chose both ways out.

- **Decision:** the pause at the round limit offers **Carry on, no round limit**, and `exec start`, `exec next` and `exec resume` take `--max-rounds N` (0 for no limit). Both set `Run.MaxRounds`, which is kept for the rest of the run.
  alternative: the limit kept per repository in `exec-repos.json`
  alternative: only the flag, or only the pause option
- **Acceptance:**
  - [x] `TestWatch_RoundLimitAndOthersCommits`: the pause at the limit offers no limit; picked, the run fixes past it; `--max-rounds 1` pauses after one round
  - [x] `TestExecCmd_ResumeContinuesTheSameRun`: `--max-rounds 0` and `--check-timeout 2h` as two words each are flags, not a new prompt; a negative limit is refused
  - [x] A browser test: `--max-rounds 1`, a pause at the limit, one tap on **Carry on, no round limit**, and the next bot comment is fixed (`TestE2E_ExecRoundLimit`)
  - [x] `docs/cli.md` passes `prereview check`
- **Learn:**
  - `exec next <id> --check-timeout 3h` started a new run with that whole line as its prompt: the subcommand test took a flag's value, given as the next word, for prompt text. Only `--check-timeout=3h` worked until now.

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

## Known gaps

- **The reviewer cannot edit in the one review of several repositories.** The review shows a copy, so Edit in prereview is off there; Edit in IDE opens the worktree's file.
- **Your own git settings still apply when the change is sent.** The fresh clone carries none of the repository's settings, but your `~/.gitconfig` applies: identity, credentials, any URL rewrites. The agent runs as you, so it could write there.

- **After the send, a run still needs a host's pull request.** The watch, the fix rounds and the merge read a pull request through `Forge`, and only GitHub has an adapter. A run that pushes its branch ends at sent. The next milestone's plan covers the adapter contract and a mode with no host.
- **A pull request from a fork cannot take a base merge.** exec fetches the base from the address it pushes to, so a base on another remote stops the run when the fetch fails.

## Risks

- **A release cannot be undone.** It is asked on the merge review with the exact command, runs once, and a failure stops the run with its output.
- **A wrong way to send can publish in the wrong place.** The commands are shown in full on the goal and plan page, and run only after the last review.
