# prereview exec, milestone 5: any git host, or none

State: `Done: nothing; the plan is written 2026-12-11 and waits for review. Next: the reviewer's review of this plan.` Tracked in [#310](https://github.com/livetemplate/prereview/issues/310). Builds on [milestone 4](PLAN-exec-m4.md) (PR #321).

exec needs git, and nothing else. A run sends its change, watches it, fixes what is said on it, merges it and cleans up. It does that on GitHub, on any other host a team writes a small adapter for, or with no host. Milestone 4 made the conflict check git-only and stopped defaulting to a GitHub pull request off github.com (Phase 7). After the send, though, everything still goes through the `gh` adapter.

## Decisions

### Host adapters, chosen per remote

- A run picks its host adapter per repository, by the push remote: the first adapter whose `Hosts(remote)` is true. GitHub through `gh` is built in. With none, the run has no host.  
  alternative: one adapter for the whole run, as today (`Deps.Forge`).  
  because: one run can span repositories on different hosts (milestone 4's runs of several repositories).
- A team adds a host with a program, not a Go change: an executable that answers the contract below as JSON on stdin and stdout. The reviewer names it per repository, kept beside the send way (`exec-repos.json`, `host: "<command>"`). exec runs it from the worktree, with `safeGit`'s environment and no shell.  
  alternative: built-in adapters for GitLab (`glab`), Gitea (`tea`) and Bitbucket.  
  because: one built-in per host never ends, and a team's own host (Gerrit, a self-hosted forge, an internal review tool) would still be missing. The tracker adapters of milestone 3 already work this way in spirit.
- The `gh` adapter answers for github.com and for every host `gh` is logged in to, so GitHub Enterprise works.  
  alternative: github.com only, as in milestone 4.
- The `gh` adapter is moved behind the same contract, in-process. The contract tests run against it and against a fake adapter program.  
  alternative: none considered.

```mermaid
flowchart LR
  P[Push remote of a repository] --> K{Adapter kept for it?}
  K -->|yes| A[That program]
  K -->|no| G{gh serves the host?}
  G -->|yes| H[gh adapter]
  G -->|no| N[No host]
  A --> W[Watch: the PR, fixes, merge]
  H --> W
  N --> V[Watch with git only]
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

- The run's input from a link (an issue or ticket) is read by the tracker that matches it, not by the host adapter. `Forge.Issue` goes.  
  alternative: keep `Issue` on the host.  
  because: milestone 3's trackers already own tickets, and an issue on GitHub is one kind of ticket.
- The "commands" send way stays as it is. A team that also wants the watch writes an adapter; its `open` request can run their commands.  
  alternative: fold the commands into the adapter.

## Files

| Path | What changes |
|---|---|
| `internal/execrun/forge.go` | The contract as Go types; adapter choice per repository; `gh` behind it; `Issue` removed |
| `internal/execrun/hostcmd.go` (new?) | The adapter program: run, send a request, read and check the answer |
| `internal/execrun/watch.go` | The watch per repository by its adapter; the no-host watch |
| `internal/execrun/send.go`, `internal/execrun/prstyle.go` | `host` kept per repository; the send question names the adapter found |
| `internal/execrun/actions.go`, `internal/execrun/tracker.go` | Input links read by the tracker |
| `internal/runpage/` | "No host: waiting for the change to land on <base>" |
| `docs/exec-hosts.md` (new?) | The contract, for a team writing an adapter |
| `e2e/e2e_nohost_test.go` (new?), `e2e/e2e_hostcmd_test.go` (new?) | A run with no host; a run through a fake adapter program |

## Assumptions to verify before building

- `gh auth status` lists every host `gh` is logged in to, in a form that can be read, on the `gh` version CI installs.
- A squash merge's commit has the same `git patch-id --stable` as `Base..Pushed`, with a base merge in between (milestone 4's `releaseClone` does this; check that it holds after a base merge).
- Every place that reads `r.PR` as a GitHub link (`ghPRRE`, the run page, the merge page) is found by grep and moves behind the adapter.

## Acceptance criteria

- [ ] `/simplify`
- [ ] `TestHost_ChosenPerRemote`: two repositories, two adapters; a kept program wins over `gh`
- [ ] `TestHostCmd_Contract`: each request against a fake program; a malformed answer, a non-zero exit and a timeout each stop the run with what the program printed
- [ ] `TestHostCmd_NoShell`: the kept command is split into arguments, never run by a shell
- [ ] `TestGH_EnterpriseHost`: a host `gh` is logged in to is served
- [ ] `TestNoHost_LandsOnBase`: a fast-forward, a merge and a squash of the change each end the run at done and clean up
- [ ] `TestNoHost_BranchDeleted`: ends at closed, worktree kept
- [ ] `TestNoHost_BaseConflict`: starts a base merge
- [ ] `TestInput_LinkReadByTracker`
- [ ] Browser: `TestE2E_ExecNoHost` (push, then the base takes the change, then done) and `TestE2E_ExecHostCommand` (a fake adapter program through fix, merge review and merge)
- [ ] `docs/exec-hosts.md` passes `prereview check`

## Constraints

- Runs from before this milestone behave as they do now.
- No push to any branch the run did not make, and no force push, on any host.
- The adapter program gets no secret from exec; it uses its own login.
- prereview calls no model.

## Known gaps

- **Comments and checks need a host.** A run with no host fixes nothing said about the change, because nothing is said where git can see it.

## Contract: the host adapter program

One request per run of the program: the request is the first argument, and its input is JSON on stdin. It answers JSON on stdout and exits 0; anything else stops the run with what it printed.

| Request | Input | Answer |
|---|---|---|
| `hosts` | `{"remote"}` | `{"hosts": bool}` |
| `open` | `{"remote", "branch", "base", "title", "body"}` | `{"url"}`; the same url when the branch has one already |
| `read` | `{"url"}` | `{"state": "open"\|"merged"\|"closed", "head", "items": [Item], "failing": [string], "pending": bool}` |
| `comment` | `{"url", "body"}` | `{"key"}` |
| `edit` | `{"url", "title", "body"}` | `{}` |
| `merge` | `{"url", "head", "subject"}` | `{}`; refuses when the request no longer holds `head` |
| `rerun` | `{"url", "head"}` | `{}`; `{"unsupported": true}` when the host cannot |

`Item` is `{"key", "author", "bot": bool, "body", "path"?, "line"?}`. `key` changes when the comment is edited; `bot` is the host's own mark on the account, never guessed from a name.

## Risks

- **An adapter program runs with the reviewer's rights.** The reviewer names it, it is kept per repository, and the goal and plan page shows it the first time. exec never takes one from the agent or the repository.
- **Polling the remote with git on many runs** costs one `ls-remote` per repository per poll; a large team on one host may need a longer poll.
