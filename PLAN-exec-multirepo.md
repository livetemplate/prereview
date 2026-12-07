# Plan: `prereview exec` across several repositories

State: `Done: nothing. Next: the reviewer rules on this plan.` Tracked in [#310](https://github.com/livetemplate/prereview/issues/310).

One run changes several repositories at once, tests them against each other on your machine, and opens a pull request in each. It goes into the same release as [milestone 2](PLAN-exec-m2.md).

```bash
cd ~/code/livetemplate
prereview exec --agent --repo client --repo prereview \
  "keep the submit lock on during a morph, and vendor the fixed client"
```

The order of `--repo` is the order the pull requests are merged in. With no `--repo`, a run works on the current repository, as today.

## Decisions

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

- A run with one repository keeps today's layout.  
  alternative: none considered.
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
- Merges happen in the `--repo` order, one approval each. A later pull request is offered only after the earlier one is merged.  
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
| `exec_cmd.go`, `docs/cli.md`, `skill/` | `--repo` may be repeated |

## Assumptions to verify

- B1: a `go.work` in the run folder takes precedence over the one in your code folder, and `npm` finds a sibling worktree by relative path (Phase 1).
- B2: `gh` accepts a body that links a pull request in another repository, and shows the link (Phase 3).

## Phases

### Phase 1 — a list of repositories

- **Audit:** B1.
- **Implementation:** the per-repository record, the run folder, checks and locks from it. A saved run from before is read as a run of one.
- **Acceptance:**
  - [ ] `/simplify`
  - [ ] `TestMultiRepo_WorktreesFindEachOther`; `TestMultiRepo_ChecksRunFromTheRunFolder`
  - [ ] Every existing `internal/execrun` test passes unchanged for a run of one
- **Learn:**

### Phase 2 — reviews, commit and push

- **Audit:** how the run page and the header name the repository.
- **Implementation:** a code review per changed repository, one last review, one push step.
- **Acceptance:**
  - [ ] `/simplify`
  - [ ] `TestMultiRepo_NothingPushedUntilAllApproved`; `TestMultiRepo_LeftoverLinkStops`
  - [ ] `TestE2E_ExecTwoRepos` from goal to two pull requests against a fake `gh`
- **Learn:**

### Phase 3 — the pull requests

- **Audit:** B2.
- **Implementation:** watch all, merge in order, clean up the run folder.
- **Acceptance:**
  - [ ] `/simplify`
  - [ ] `TestMultiRepo_BotFixRunsEveryCheck`; `TestMultiRepo_MergeOrder`
  - [ ] One real run across `client` and `prereview`, from goal to both merged
- **Learn:**

## Constraints

- A run of one repository behaves as it does today.
- Your checkouts are never touched.
- No commit or push without approval, except the bot rule.

## Known gaps

- **The run releases and bumps nothing.** A later repository's CI can fail until the earlier one is released and the version it uses is raised. The run shows the failure and asks you. Raising versions would be its own step.
- **No combined diff.** You review the repositories one at a time.

## Risks

- **A half-merged run.** The first pull request merges and a later one cannot. The run stays open, says which are in, and keeps their worktrees.
