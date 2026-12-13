# prereview exec, milestone 5: any git host, or none

State: `Done: the plan (approved 2026-12-11) and Phases 1 to 6, built on the milestone 4 branch for PR #321 at the reviewer's word; the full browser suite passed on the final code (2026-12-11). Next: the reviewer's word on pushing to PR #321; no merge or release without it.` Tracked in [#310](https://github.com/livetemplate/prereview/issues/310). Builds on [milestone 4](PLAN-exec-m4.md) (PR #321).

exec needs git, and nothing else. A run sends its change, watches it, fixes what is said on it, merges it and cleans up. It does that on GitHub, on whatever host the team uses through the tools it already has, or with no host. Milestone 4 made the conflict check git-only and stopped defaulting to a GitHub pull request off github.com (Phase 7). After the send, though, everything still goes through the `gh` adapter.

## Decisions

### Host adapters, found by the agent and kept per repository

- The first time a run sends from a repository with no host kept, the agent finds out what the team already has for its git host. It looks at the push remote's host, the CLIs installed and logged in (`gh`, `glab`, `tea`, `git-review`, a company's own), the MCP servers and skills it can use, and the repository's contributing docs. It proposes one adapter, with what it found as evidence. The goal and plan page asks, with that proposal recommended; the reviewer can pick another or no host. The answer is kept per repository beside the send way (`exec-repos.json`, `host`), so later runs ask nothing.  
  alternative: the reviewer names an adapter program by hand.  
  because: decided by the reviewer on 2026-12-11. Teams on an internal or proprietary host usually have a CLI, an MCP server or a skill for it already, and the agent can find and use them.
- The proposal is one of four kinds:
  - **built in:** `gh`, for github.com and every host `gh` is logged in to, so GitHub Enterprise works;
  - **a program the agent writes** around a CLI it found, answering the contract below;
  - **the agent itself**, through an MCP server that only the agent can call (a skill that wraps a CLI gets a program instead);
  - **no host:** git only.
- A program the agent writes is shown in full on the goal and plan page, and kept in the library by its content hash, not in the repository. exec runs only that exact content, from the worktree, with `safeGit`'s environment and no shell. A changed or failing program asks again.  
  alternative: keep the program in the repository.  
  because: the agent could change it later, and the reviewer would not see it.
- When the agent itself is the adapter, each request is one headless `claude -p` with no built-in tools (`--tools ""`), from an empty folder with only the user's settings, in `dontAsk` mode, so any tool not allowed is refused. A read, which runs unattended, may use only the server's read tools the plan names and the reviewer approved; the other requests, at steps the reviewer approved, may use the server's tools. Its reply is the answer JSON. A model's answers are trusted less. No item counts as a bot's, so no fix is pushed without a review. "Merged" counts only once git shows the change on the base. The existing head check refuses a head the run did not push. Each read is a model call, so the watch reads such a host every 15 minutes, not every 2. Changed 2026-12-11 at the reviewer's word.  
  alternative: an MCP-only host runs with no host.  
  because: an internal host may have nothing but an MCP server.  
  alternative: hand each request to the agent session, as first planned.  
  because: the hand-off sets the signal (`r.Handed`) that the send and merge stages read as "this stage's task is done", so a host request inside a send would skip the push review's approval check.
- A run with `--no-plan` has no research, so it asks nothing: it gets `gh` when `gh` serves the remote, and otherwise no host. Added 2026-12-11, while splitting the plan into phases.  
  alternative: research without a plan page.  
  because: there is no page to ask on.
- A run picks its adapter per repository, so one run can span hosts (milestone 4's runs of several repositories).  
  alternative: one adapter for the whole run, as today (`Deps.Forge`).
- `gh` moves behind the same contract, in-process. The contract tests run against it, a fake program and a fake agent.  
  alternative: none considered.

```mermaid
flowchart LR
  R[Repository with no host kept] --> F[Agent looks: remote, CLIs, MCP, skills, docs]
  F --> Q[Plan page asks: the proposal, another kind, or no host]
  Q --> K[Kept per repository]
  K --> G[gh built in]
  K --> P[Program the agent wrote, pinned by hash]
  K --> A[The agent through MCP or a skill]
  K --> N[No host: git only]
```

### A run with no host

- A run with no host still watches, with git alone. It polls the remote. A conflict with the base starts a base merge (milestone 4, Phase 7). When the base holds the change, the run cleans up and ends at done. "Holds the change" means the base contains the pushed commit, or a commit with the same patch id, which is how a squash shows. A run whose branch is deleted from the remote, and whose change is not on the base, ends at closed.  
  alternative: end at sent, as today.  
  because: conflicts and cleanup happen on any host. Only comments, checks and the merge button need one.
- With no host, the run never merges. Someone merges by their team's own way, and the run sees it with git.  
  alternative: exec merges into the base branch and pushes it.  
  because: a run never pushes to a branch it did not make.
- The watch's quiet limit and abandon work the same. The run page says the run has no host, so the reviewer knows it waits for someone to merge.

```mermaid
flowchart LR
  S[Branch pushed] --> L[Poll the remote with git]
  L --> C{Base conflicts?}
  C -->|yes| M[Base merge, Phase 7]
  M --> S
  C -->|no| B{Base holds the change?}
  B -->|yes| D[Clean up: done]
  B -->|no| X{Branch gone?}
  X -->|yes| Z[Closed]
  X -->|no| L
```

### What moves where

- The run's input from a link (an issue or ticket) is read by the tracker that matches it. When none does, the built-in adapter reads it, as it reads a pull request's link. Changed in Phase 1: the plan first removed `Forge.Issue`.  
  alternative: the tracker alone.  
  because: milestone 3's trackers own tickets, but a run can also start from a pull request's link, which no tracker matches.
- The "commands" send way stays as it is. A team that also wants the watch writes an adapter; its `open` request can run their commands.  
  alternative: fold the commands into the adapter.

## Files

| Path | What changes |
|---|---|
| `internal/execrun/forge.go` | The contract as Go types; adapter choice per repository; `gh` behind it; `Issue` removed |
| `internal/execrun/hostcmd.go` (new?) | The adapter program: pinned by hash, run, send a request, read and check the answer |
| `internal/execrun/hostagent.go` (new?), `internal/execrun/prompts/host-find.md` (new?), `internal/execrun/prompts/host-request.md` (new?) | The agent's search and proposal; the agent as the adapter |
| `internal/execrun/watch.go` | The watch per repository by its adapter; the no-host watch |
| `internal/execrun/send.go`, `internal/execrun/prstyle.go` | `host` kept per repository; the host question beside the send question |
| `internal/execrun/actions.go`, `internal/execrun/tracker.go` | Input links read by the tracker |
| `internal/runpage/` | "No host: waiting for the change to land on <base>" |
| `docs/exec-hosts.md` (new?) | The contract, for a team writing an adapter |
| `e2e/e2e_nohost_test.go` (new?), `e2e/e2e_hostcmd_test.go` (new?) | A run with no host; a run through a fake adapter program |

## Assumptions to verify before building

- `gh auth status` lists every host `gh` is logged in to, in a form that can be read, on the `gh` version CI installs.
- A squash merge's commit has the same `git patch-id --stable` as `Base..Pushed`, with a base merge in between (milestone 4's `releaseClone` does this; check that it holds after a base merge).
- A headless `claude -p` sees the user's MCP servers and skills, so a headless run can use the agent as the adapter. Added 2026-12-11: Phase 6 of milestone 4 found it lacks `AskUserQuestion`.
- Every place that reads `r.PR` as a GitHub link (`ghPRRE`, the run page, the merge page) is found by grep and moves behind the adapter.

## Phases

### Phase 1 — an adapter per repository

- **Audit:** every `d.Forge` call; what `gh auth status` prints on the installed `gh`, and whether it has JSON; whether `Tracker.Read` can carry an issue's title and body; a run with no `host` kept (#584) still gets `gh`.
- **Implementation:** `d.hostFor` and `d.prHost`, keyed on `host` in `exec-repos.json`, else the built-in adapter when its `Hosts` is true; GitHub Enterprise in `Hosts`; input links read by the tracker.
- **Acceptance:**
  - [x] `/simplify` (with Phase 2): `mergeOne` resolves its adapter once; `GH.Hosts` reuses `onGitHub`; `prs()` removed
  - [x] `TestHost_ChosenPerRemote`: two repositories, two adapters
  - [x] `TestHost_OldRunKeepsGH`: a run with no `host` kept gets `gh` for a github.com remote
  - [x] `TestGH_EnterpriseHost`: a host `gh` is logged in to is served
  - [x] `TestInput_LinkReadByTracker`
- **Learn:**
  - `gh auth status --json hosts` lists every host `gh` is logged in to, with no token, and exits 0 whatever the state of a login (gh 2.89).
  - The GitHub issue tracker matches only issue links, and a run can start from a pull request's link too. So an input link goes to its tracker first, and then to the built-in adapter, which reads both. The plan had `Forge.Issue` removed; it stays as that fallback.

### Phase 2 — a run with no host

- **Audit:** the stages after the send for a run with no host; `releaseClone`'s patch-id check after a base merge.
- **Implementation:** the watch with git: `baseConflicts`, the change on the base (ancestor or patch id), the branch gone; the run page's no-host line.
- **Acceptance:**
  - [x] `/simplify` (with Phase 1): one throwaway repository and one read of the base per poll; "landed" remembered by the last push and the base's tip; one `roundOrPause` for a fix round and a base merge; `patchIDs` beside `patchID`
  - [x] `TestNoHost_LandsOnBase`: a fast-forward, a merge and a squash of the change each end the run at done and clean up
  - [x] `TestNoHost_BranchDeleted`: ends at done, worktree kept
  - [x] `TestNoHost_BaseConflict`: starts a base merge
  - [x] `TestNoHost_NoMergeOffered`: with nothing new the run pauses at its quiet limit, and never offers a merge
  - [x] `TestRunPage_NoHost`: the run page says the run waits for someone to merge; a finished run with no pull request no longer says one is open
- **Learn:**
  - Making "no host" an adapter behind `Forge` was weighed and dropped: about ten places read an empty `r.PR` as "no pull request", and a made-up address would reach them all.
  - The run page said "The pull request is open" for every finished run, with an empty link for a branch only pushed.

### Phase 3 — an adapter program

- **Audit:** `CommandTracker`'s library file and how it runs commands (it uses a shell; this must not). `prHost` picks the adapter from the current settings on each call. Record the adapter that opened a pull request on the repository, and use that one.
- **Implementation:** `hostcmd.go`: the approved program copied into the library under its hash, mode 0700, the hash checked before each run, run with no shell and `safeGit`'s environment, its answers checked against the contract.
- **Acceptance:**
  - [x] `/simplify` (with Phase 4): one `verify` for the hash check; `hashBytes` and `library.WriteFileAtomic` reused; answers decode straight into `PRItem`; `hosts` dropped from the contract (a kept program serves its repository)
  - [x] `TestHostCmd_Contract`: each request against a fake program; a malformed answer, an unknown field, a non-zero exit and a timeout each fail with what the program printed
  - [x] `TestHostCmd_NoShell`: the program gets its input as data, never through a shell
  - [x] `TestHostProgram_PinnedByHash`: a program changed after the approval is not run (the question coming back is Phase 4's)
  - [x] `TestHost_PinnedToTheOpener`: a pull request goes on with the adapter that opened it (`RepoState.PRHost`)
  - [x] `TestShownAddr_NoCredentials`: a push address is printed with no user name or password
- **Learn:**
  - The contract's `open` cannot send the base or the remote, and `rerun` cannot send a url: the Go interface has neither there. The program runs in the worktree and reads them itself.
  - A security review found that the "landed" check ran `git log` and `merge-base` in the agent's repository, whose settings can name a program or replace commits. Both now run in the throwaway repository.

### Phase 4 — the agent finds the host

- **Audit:** the `SendResearch` part of `prompts/plan-draft.md`; `sendWayQuestion` and `keepSend`; what a run with `--no-plan` asks today.
- **Implementation:** a "## Git host" part in the plan draft, with the proposal and its evidence; the host question beside the send question; the answer kept.
- **Acceptance:**
  - [x] `/simplify` (with Phase 3): one `proposalFor` lookup for the send and host questions
  - [x] `TestHostFind_ProgramChangedAfterTheQuestion`: the question shows the program's hash, and a program changed before the approval is not kept
  - [x] `TestHostFind_AmbiguousProposesNothing`: two parts, two programs, no `#!` line, or a fence inside a quote propose nothing
  - [x] `TestHostFind_AskedOnceThenKept`: the agent's proposal is the recommended answer; the program is kept by hash from the approved plan; the next run asks nothing; a changed program asks again
  - [x] `TestHostFind_NoPlan`: a run with `--no-plan` asks nothing, and gets `gh` or no host
- **Learn:**
  - The send question offered a pull request only when an adapter already served the remote. With a host program proposed on the same page, "Push the branch only" would have been recommended. It now offers "A pull request" (renamed from "A GitHub pull request") whenever the plan proposes a host.
  - The send commands are read from the plan before the review, but the program is read from the plan as approved, so the reviewer's edits to it are what is kept.
  - The agent cannot read prereview's docs from the team's repository, so the contract is in the plan prompt itself.
  - A security review found the part was read with line patterns, so the program kept could differ from the one the page showed. It is now read from the goldmark tree the page renders, and the answer is bound to the program's hash.

### Phase 5 — the agent as the adapter

- **Audit:** how the watch hands a task to an agent session today; whether a headless `claude -p` sees the user's MCP servers and skills.
- **Implementation:** `hostagent.go`: one restricted `claude -p` a request; the contract's methods shared with the program (`hostContract`); `confirmMerged` in the watch, after a merge and at cleanup; `AgentPoll`; "Kind: agent" with "Server:" in the plan's Git host part.
- **Acceptance:**
  - [x] `/simplify`: one `runHost` for the program and the agent; `claudeResult`, `unfence` and `agentEnv` shared with `claude.go`; one `baseHolds`; cleanup trusts a merge the watch confirmed, with no second model call
  - [x] `TestHostAgent_RestrictedCall`: `--tools ""`, `dontAsk`, `--setting-sources user`; a read allowed only its read tools, other requests the server's; names that are not names refused
  - [x] `TestHostAgent_NoBots`: no item and no failed check read by the agent is a bot's
  - [x] `TestHostAgent_UserRulesCannotWidenARead`: a read is refused when the user's or managed settings allow any MCP tool beyond the approved read tools, of any server, or cannot be read
  - [x] `TestHostAgent_AnswerCheckedWithGit`: "merged" not on the base stops the run, and is taken once it is; a head the run did not push stops it
  - [x] `TestHostAgent_ReadsEvery15Minutes`: one read in a quiet spell of millisecond polls
  - [x] `TestHostFind_Agent`: the plan's server is offered and kept
  - [x] `TestHost_OldRunKeepsGH`: a pull request from before milestone 5 keeps `gh`
- **Learn:**
  - A security review found three gaps. A failed check read by the agent still became a bot's item. An unattended read could use the server's merge tool. The call ran in the worktree, where project settings the agent can write would load. Reads carry `ByModel`, a read is limited to the approved read tools, and the call runs from an empty folder with user settings only.
  - A second security review: the agent's `open` read the remote from `origin`, not the approved push address, and could carry credentials; the user's own allow rules add to a read's list. `OpenPR` now takes the approved address with credentials stripped, the prompt goes on stdin, and a read is refused when user rules allow more. Loading no settings is not an option: the claude.ai MCP servers come from them.
  - A headless `claude -p` loads the user's MCP servers (exec passes no `--strict-mcp-config`). `--allowedTools` does not hide the other servers' tools, but in `dontAsk` mode a call to one is refused and listed under `permission_denials` (checked with a real call, 2026-12-11).

### Phase 6 — docs and the browser

- **Implementation:** `docs/exec-hosts.md`; the browser tests; the full browser suite once, on the final code, with milestone 4's.
- **Acceptance:**
  - [x] `/simplify`: allow rules decode as text in one pass; the questions hook's `Always` is a field of its spec; one `keepRepo` writes `exec-repos.json` in the browser tests; the two settings tests are one
  - [x] Browser: the host question on the plan page, with a program proposed, its hash shown and kept by one tap (`TestE2E_ExecHostFound`)
  - [x] Browser: `TestE2E_ExecNoHost` (push, the run page's no-host line, then a squash on the base, then done) and `TestE2E_ExecHostCommand` (a kept adapter program through the merge review and the merge)
  - [x] `docs/exec-hosts.md` passes `prereview check`
  - [x] The full browser suite, once, on the final code: it first found `TestE2E_SkillsAgentPointers` failing, from milestone 4's Phase 6 (fixed in 6ce481a), then passed in full
- **Learn:**
  - The questions hook's pill sat under the "Tell agents to use these skills" switch, which does not govern it, so switching off left a ✓. It has its own line now.

## Constraints

- Runs from before this milestone behave as they do now.
- No push to any branch the run did not make, and no force push, on any host.
- The adapter program gets no secret from exec; it uses its own login.
- prereview calls no model.

## Known gaps

- **Comments and checks need a host.** A run with no host fixes nothing said about the change, because nothing is said where git can see it.

## Contract: the host adapter program

The same requests go to a program and, as tasks, to the agent. One request per run of the program: the request is the first argument, and its input is JSON on stdin. It answers JSON on stdout and exits 0; anything else stops the run with what it printed.

| Request | Input | Answer |
|---|---|---|
| `open` | `{"remote", "branch", "title", "body"}` | `{"url"}`; the same url when the branch has one already. `remote` is the push address the reviewer approved, with no credentials |
| `read` | `{"url"}` | `{"state": "open"\|"merged"\|"closed", "head", "items": [Item], "failing": [string], "pending": bool}` |
| `comment` | `{"url", "body"}` | `{"key"}` |
| `edit` | `{"url", "title", "body"}` | `{}` |
| `merge` | `{"url", "head", "subject"}` | `{}`; refuses when the request no longer holds `head` |
| `rerun` | `{"head"}` | `{}`; `{"unsupported": true}` when the host cannot |

`Item` is `{"key", "author", "bot": bool, "body", "path"?, "line"?}`. `key` changes when the comment is edited; `bot` is the host's own mark on the account, never guessed from a name.

## Risks

- **An adapter program runs with the reviewer's rights, and the agent writes it.** The reviewer approves its full text on the goal and plan page, and exec runs only that content, by hash. exec never takes a program from the repository.
- **An agent's answers can be wrong.** exec checks each against git where git can tell, and a merge always waits for the reviewer.
- **A read's tool list is kept narrow by checking the settings exec knows of.** exec reads the user's settings, `remote-settings.json`, the managed settings and their `managed-settings.d`. Any MCP allow rule beyond the read tools refuses the read. A settings source exec does not know of could still widen it. No flag limits the call itself: deny rules would also block the read tools, and the claude.ai MCP servers need the user's settings loaded.
- **Outside a read, the agent can use every tool of its server.** Text on the pull request could ask it to merge or comment during an open, a comment or an edit. Its tools allow that. It is told the host's text is data. A merge it reports still counts only once git shows it, but exec cannot stop the call. "Refuse when it no longer holds head" cannot be enforced on a model either.
- **Polling the remote with git on many runs** costs one `ls-remote` per repository per poll; a large team on one host may need a longer poll.
