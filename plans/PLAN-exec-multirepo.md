# Plan: `prereview exec` across several repositories

State: `Done: Phases 1 to 3, and the real run (r-c617, client and lvt, both merged), committed locally and not pushed.` Tracked in [#310](https://github.com/livetemplate/prereview/issues/310).

One run changes several repositories at once, tests them against each other on your machine, and opens a pull request in each. It goes into the same release as [milestone 2](PLAN-exec-m2.md).

```bash
cd ~/code/livetemplate/prereview     # or ~/code/livetemplate itself
prereview exec --agent "keep the submit lock on during a morph, and use the fixed client"
```

You name no repository. The agent finds which ones the work needs and lists them in the plan, in merge order, and you approve that list with the plan:

```markdown
## Repositories
1. client
2. prereview
```

## Decisions

- Every run is a multi-repository run. The repositories it can use are the ones in the **workspace**: the folder you run from when it holds repositories, and otherwise the folder that holds the repository you are in.  
  alternative: a `--repo` flag for each.  
  because: decided by the user. The agent learns which repositories matter by reading the code.
- The agent reads your checkouts while it plans and changes nothing. Worktrees are made after you approve, only for the repositories the plan lists.  
  alternative: a worktree of every repository in the workspace at the start.  
  because: a workspace can hold dozens, and most are not part of the task.
- A repository the work needs for testing is listed too. It gets a worktree and no pull request when nothing in it changes.  
  alternative: link the run folder to your checkout of it.  
  because: a test run could then write into your checkout.
- A repository the build finds it needs, which the plan does not list, stops the run and asks you to add it.  
  alternative: the agent adds it and tells you.  
  because: which code a run may change is yours to approve.

- Each run gets one folder with a worktree per repository, each named after its repository.  
  alternative: a worktree beside each repository, as today.  
  because: the repositories find each other by relative path (`../client`). Side by side under one folder, those paths reach the run's own copies, not your checkouts.

```text
~/code/livetemplate/            your checkouts, untouched
├── client/
├── prereview/
└── exec-r-7f3a/                the run
    ├── client/                 worktree, branch exec/r-7f3a
    ├── prereview/              worktree, branch exec/r-7f3a
    └── go.work                 written by the agent if needed; in no repository
```

- A run whose plan lists one repository looks as it does today, with its worktree beside the repository.  
  alternative: the run folder for every run.  
  because: one repository needs no sibling, and its relative paths already work there.
- There is one goal and one plan for the run. A check is a plain command run from the run's folder, such as `cd client && npm test`.  
  alternative: a goal per repository, or a prefix like `client: npm test`.  
  because: the point of the run is that they work together, and a plain command needs no new syntax.
- The agent links the repositories for testing with files outside every repository, or with changes it undoes before the code review. A link left in a committed file stops the run.  
  alternative: let a `replace` line or an `npm link` be committed.  
  because: it would point at a folder on your machine.
- The code review is one review per changed repository, one after another. Each asks whether the agent may commit there.  
  alternative: one review showing every repository's diff.  
  because: a prereview review shows one git repository today. A combined diff is a much larger change.
- The last review is one page for the whole run: each repository's commits, diff and pull request text. One approval pushes all of them and opens the pull requests, which link to each other.  
  alternative: a last review per repository.  
  because: they were built to go in together.
- Every guard applies to each repository on its own: no unasked commit, the pushed commit holds the approved tree, the protected files, the push address.  
  alternative: none considered.
- The pull request loop watches all of them. A bot fix is pushed by the same rule, with every check of the run passing.  
  alternative: only the checks of the repository the bot commented on.  
  because: a fix in one repository can break another, and only the run's checks see it.
- Merges happen in the plan's order, one approval each. A later pull request is offered only after the earlier one is merged.  
  alternative: one approval merges all.  
  because: between two merges something usually has to happen that the run does not do, such as a release.

```mermaid
flowchart TD
  G[One goal and plan] --> B[Agent builds in all worktrees]
  B --> C[exec runs the checks from the run folder]
  C --> R1[Code review: client] --> R2[Code review: prereview]
  R2 --> L{Last review: all commits and texts}
  L -->|approved| P[Push all, open linked pull requests]
  P --> M1[Merge client, with approval] --> W[You release, if needed] --> M2[Merge prereview, with approval]
  classDef agent fill:#268bd2,stroke:#268bd2,color:#fff
  classDef reviewer fill:#cb4b16,stroke:#cb4b16,color:#fff
  classDef tool fill:#586e75,stroke:#586e75,color:#fff
  class B agent
  class R1,R2,L,M1,M2,W reviewer
  class G,C,P tool
```

## Files

| Path | Change |
|---|---|
| `internal/execrun/run.go` | A run holds a list of repositories, each with its own base, branch, commits, locks and pull request |
| `internal/execrun/worktree.go` | The run folder and its worktrees |
| `internal/execrun/build.go`, `goal.go` | Checks run from the run folder; locks by path within it |
| `internal/execrun/ship.go` | Code review, commit and push, per repository; one last review |
| `internal/execrun/watch.go` | Watch every pull request; merge in order |
| `internal/runpage/` | The timeline shows which repository each step is on |
| `exec_cmd.go`, `docs/cli.md`, `skill/` | Find the workspace; `--repo` is removed, and `--workspace` names another folder |
| `internal/execrun/prompts/plan-draft.md` | Ask for the `Repositories` list |

## Assumptions to verify

- B1: a `go.work` in the run folder takes precedence over the one in your code folder, and `npm` finds a sibling worktree by relative path (Phase 1).
- B2: `gh` accepts a body that links a pull request in another repository, and shows the link (Phase 3).

## Phases

### Phase 1 — a list of repositories

- **Audit:** B1.
- **Implementation:** the workspace, the plan's repository list, the per-repository record, the run folder, checks and locks from it. A saved run from before is read as a run of one.
- **Acceptance:**
  - [x] `/simplify` (one review across the three phases; see Learn)
  - [x] `TestWorkspace_Found`, from a repository, a worktree of one and the folder holding it
  - [x] `TestMultiRepo_WorktreesAndChecksFromTheRunFolder`, `TestMultiRepo_UnknownNameIsRefused`
  - [x] `TestGoWork_RunCopiesAreWhatGoBuilds`
  - [x] Every existing `internal/execrun` test passes; four lines that built a `Run` by hand changed with the struct
- **Learn:**
  - B1 holds: under a parent `go.work`, Go refuses to build in a run folder until it has its own. The same was true of a single run's worktree, so checks there now get `GOWORK=off`.
  - The per-repository fields are one struct embedded in the run, so a saved run reads unchanged and the code for one repository runs for another by swapping it in.


### Phase 2 — reviews, commit and push

- **Audit:** how the run page and the header name the repository.
- **Implementation:** a code review per changed repository, one last review, one push step.
- **Acceptance:**
  - [x] `/simplify` (one review across the three phases; see Learn)
  - [x] `TestMultiRepo_NothingPushedUntilAllApproved`, `TestMultiRepo_PartialPushResumes`, `TestMultiRepo_LeftoverLinkStops`
  - [x] `TestE2E_ExecTwoRepos`
- **Learn:**
  - `--repo` stays, as the folder to look from. No `--workspace` flag was needed.


### Phase 3 — the pull requests

- **Audit:** B2.
- **Implementation:** watch all, merge in order, clean up the run folder.
- **Acceptance:**
  - [x] `/simplify` (one review across the three phases; see Learn)
  - [x] `TestMultiRepo_MergeOrderAndBotFix`, `TestMultiRepo_ReplyIsOnThePage`, `TestMultiRepo_SaveKeepsTheOrder`
  - [x] One real run across two repositories, from an issue to both merged: client issue 177, run r-c617, across `client` and `lvt` (client#185 and lvt#378, 2026-12-08)
- **Learn:**
  - B2 is not checked against GitHub; the links are plain addresses in the body.
  - The security reviews found a link followed at the run folder, and a reply that could be posted without being on the page. Both fixed.
  - A review of all three phases found twelve bugs, all fixed. The worst two: a change to an already merged repository would have been pushed and then deleted at cleanup, and a run that changed nothing looped between the checks and the code review.
  - The first real run (client issue 177) found that the goal task never said where commands run, so the goal gave `npm test` with no `cd`. The task now says it.
  - The same run: on a phone nothing said when to approve, an answered question looked ignored, and goal and plan read as one. The run header now has the approve button and says what is still waiting, the card says when the answer is used, and each part has a heading.
  - The same run stopped on a prereview fault. `lvt` tracks `Dockerfile.test` while its `.gitignore` matches `*.test`, and the work's tree was built from an empty index, which `git add` leaves such files out of. It now starts from the commit (`TestWorkTree_TrackedIgnoredFileIsKept`). An approval that does not cover the work as it is now no longer stops the run: the review opens again (`TestReview_StaleApprovalOpensAgain`).
  - The same run paused at lvt#378, as the known gap says. lvt's CI loads the published client, so its new test failed until the client was released (v0.30.0, by hand) and the check was rerun. A release step would remove that hand step; it needs a plan of its own.
  - Cleanup kept the client worktree because it held `node_modules/` and `dist/`, which git ignores, from the agent's build. "Delete nothing that is not in a commit" counts ignored files too. That is safe, since ignored files can be a `.env`, but the message should say they are ignored build output, so the reviewer knows what to remove.


## Constraints

- A task in one repository behaves as it does today.
- A saved run, and `--no-plan`, work on the current repository alone.
- Your checkouts are never touched.
- No commit or push without approval, except the bot rule.

## Known gaps

- **The run releases and bumps nothing.** A later repository's CI can fail until the earlier one is released and the version it uses is raised. The run shows the failure and asks you. Raising versions would be its own step.
- **No combined diff.** You review the repositories one at a time.

## Risks

- **A workspace that is too wide.** Run from `~/code`, the agent can read every repository there. It changes none without being listed and approved.
- **A half-merged run.** The first pull request merges and a later one cannot. The run stays open, says which are in, and keeps their worktrees.
