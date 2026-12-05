# Plan: `prereview exec` — drive an agent from a prompt to a merged pull request

`prereview exec` takes a prompt or a URL, has the agent draft a goal, and hands the
approved goal to the agent's own goal feature (`/goal` in Claude Code, Codex and
Hermes), which keeps the agent working until the goal's condition is met. `exec`
then carries the change through review to a merged pull request. The reviewer is
called in only at judgment points, by a notification that carries the review link.
prereview stays what it is, a surface for human judgment: `exec` adds the runner
around it and calls no model itself.

```bash
prereview exec "login fails after token refresh"
prereview exec https://github.com/acme/app/issues/412
prereview exec --resume            # pick a stopped run back up
```

Status: design only. Nothing here is built.

**The product is renamed to `handcar` as part of this work** (see
[Rename](#rename-prereview-becomes-handcar)). With `exec`, the tool no longer
only reviews; it runs the whole build-and-review loop, and the name should say
so. This document keeps the current names (`prereview exec`, `.prereview/`) so
it can be checked against today's code. After the rename every command here
reads `handcar …`.

## Scope

1. **Input**: a prompt, or a URL to an issue, a pull request or a doc.
2. **Goal**: the agent drafts a completion condition, the reviewer approves it,
   and it is locked.
3. **Drive loop**: the approved condition is passed to the agent's native goal
   feature, which owns the loop. `exec` runs a loop of its own only for agents
   that have no such feature.
4. **Judgment points**: goal, plan, decisions and code, imported pull request
   comments, merge. Each one sends a notification with the review link.
5. **Full lifecycle**: branch, pull request, CI, review comments, merge, cleanup.

### Out of scope

- A chat gateway (Telegram, Slack). `--notify` posts to a webhook; replies come
  through the review UI, not through chat.
- An agent loop, memory or tools of prereview's own. `exec` runs an installed
  agent CLI.
- Any model call from prereview. The "no API key" property holds.

## Lifecycle

| # | Stage | Who | Notified |
|---|---|---|---|
| 1 | Prompt or URL; fetch the URL | `exec` | |
| 2 | Draft the goal condition | Agent | Yes: "goal ready" |
| 3 | **Approve the goal** | Reviewer | |
| 4 | Draft the plan (skipped for small tasks) | Agent | Yes: "plan ready" |
| 5 | **Approve the plan** | Reviewer | |
| 6 | `exec` starts the agent with `/goal <condition>`; the agent implements, tests and lints until its goal evaluator says the condition is met, or an exit condition is hit; `exec` then re-runs the condition's commands itself | Agent, `exec` | Only on a question, or when the run pauses on an exit condition |
| 7 | **Rule on the decisions brief, then review the code** (one visit) | Reviewer | Yes: "N things need you" |
| 8 | Fix the reviewer's comments; back to 7 until approved | Agent | Yes, per finished batch |
| 9 | Commit, push, open the pull request | `exec` | |
| 10 | Wait for CI; on failure the agent fixes and pushes | `exec`, agent | Only if the brief is non-empty or the agent is stuck |
| 11 | Import new pull request comments | `exec` | Yes: "N new comments on the PR" |
| 12 | **Rule on those comments**; the agent applies the decisions and replies on the pull request; back to 10 | Reviewer, agent | |
| 13 | **Approve the merge** | Reviewer | Yes: "ready to merge" |
| 14 | Merge, delete the branch, remove the worktree | `exec` | Yes: "merged" |

Stages 8, 10 and 12 are goal runs too, with the original condition plus the new
work ("and every open review comment is marked done", "and CI is green"), so a late
fix cannot break the goal unnoticed.

## The goal

The goal is not the plan. The goal says **what must be true when the work is
finished, and when to give up**. The plan says how to get there, has its own
optional gate (stages 4 and 5), and never goes into the condition. A goal with
steps in it is rejected at the goal gate.

The goal is a **completion condition**: a short text that an agent's goal feature
can evaluate after every turn. The agent drafts it from the prompt or URL, the
reviewer edits and approves it in prereview, and `exec` passes it to the agent
verbatim.

It has exactly three parts:

1. **Done when**: two to five conditions, each one checkable as true or false
   from a command's output or from the diff. No "improve", "clean up" or "handle
   properly".
   - "`go test ./auth/...` exits 0, and the output is shown."
   - "A failed token refresh retries once, then signs the user out; a test named
     `TestRefreshRetriesOnce` covers it."
2. **Must stay true**: what the agent may not do to get there.
   - "No test in `auth/` is deleted, skipped or loosened."
   - "No file outside `auth/` changes."
3. **Stop and ask when**: the exit conditions. The agent stops working, says
   which one it hit and what it tried, and waits.
   - a "done when" condition cannot be met without breaking a "must stay true"
     rule;
   - the same check has failed three times in a row with no new approach left;
   - the work needs something the agent does not have: a credential, a decision,
     access to another repository;
   - 20 turns have passed.

`exec` adds the last part itself if the draft lacks it, so every goal has an exit.

The goal is kept in `<STORE>/goal.md` only so prereview has something to render
and comment on at the goal gate, and so `--resume` can find it. Limit: 4,000
characters, Claude Code's cap for a condition.

### When the agent stops and asks

A goal run ends in one of three ways, and only the first moves the run forward:

| Outcome | What the agent's goal feature reports | What `exec` does |
|---|---|---|
| Met | Claude Code: "achieved". Hermes: `done`. | Re-runs the commands, then goes to the code gate |
| Stopped on an exit condition | Claude Code: "impossible", goal cleared as failed. Hermes: `blocked`. | **Pauses the run** and notifies: "paused: <the agent's reason>" |
| Error or timeout | Process exit, or `exec`'s own timeout | Pauses the run the same way, with the error |

A paused run is a judgment point. The review opens on whatever the agent has
changed so far, with the agent's reason at the top and a question from
`prereview ask`:

- **Give instructions**: the reviewer's answer is sent to the same agent session
  (resumed by its session id, so the agent keeps its context) and the goal run
  restarts.
- **Change the goal**: back to the goal gate with the current text.
- **Abandon**: the branch and worktree are kept for inspection; nothing is merged.

Nothing happens while a run is paused. `exec` does not retry on its own.

### Native goal features, by agent

| Agent | Goal feature | Headless | Notes |
|---|---|---|---|
| Claude Code | `/goal <condition>` | Confirmed: `claude -p "/goal …"` runs the loop to completion in one invocation | A separate small model judges the condition from the transcript after each turn. It cannot run commands, so the agent must show the check's output. No hard turn cap; a "stop after N turns" clause bounds it. An active goal is restored on `--resume`. |
| Codex CLI | `/goal <outcome>` (0.128.0+) | Not confirmed for `codex exec` | Also `pause`, `resume`, `clear`; has a budget-limited state. |
| Hermes Agent | `/goal <text>`, `/goal gate add <cmd>` | Not documented | Gates are shell commands that must exit 0 before the goal can complete, which maps directly onto command checks. Default 20 turns (`goals.max_turns`). Not available over ACP. |
| Gemini CLI | None found | | `exec` fallback loop |
| aider | None found | | `exec` fallback loop; `--test-cmd`/`--auto-test` covers command checks |
| opencode | Community plugins only; native support unconfirmed | | `exec` fallback loop |
| cursor-agent | Reported, not confirmed | | `exec` fallback loop until confirmed |

Sources: Claude Code, Codex and Hermes rows are from each project's own docs
(December 2026). The rest could not be confirmed and need a check before Phase 5.

### The fallback loop

For an agent with no goal feature, `exec` does the same job from outside: invoke
the agent, run the condition's commands, and re-invoke with the failures until
they pass or the turn limit is reached. It only handles command checks; a
condition that needs judgment is left to the code gate.

## Guards

- **`exec` verifies a "met" verdict.** The agent's goal evaluator reads the
  transcript and cannot run anything. When a goal run ends as met, `exec` runs the
  condition's commands itself before it calls the reviewer. A mismatch sends the
  agent back with the real output.
- **The goal is locked once approved.** `exec` records a hash of the condition
  and of every test file it names. A change to any of them goes into the
  decisions brief.
- **Every goal has an exit.** The condition always carries "stop and ask when"
  clauses, including a turn limit (default 20), and `exec` enforces a wall-clock
  timeout on the process. A run that ends any way but met is paused for the
  reviewer's instructions; `exec` never retries on its own.
- **The goal is not the plan.** The goal gate rejects a condition that lists
  steps, or that has a "done when" line with no way to check it.
- **Merge needs a tap by default.** `--auto-merge` skips stage 13 and uses
  GitHub's own auto-merge, so branch protection still applies.
- **Other people's comments go through the reviewer.** The agent never acts on an
  imported pull request comment until the reviewer has ruled on it. Anyone who can
  comment on the pull request could otherwise steer the agent.

## The decisions brief

Built by `exec` from the diff before stage 7, filed as annotations at the top of
the review. It lists what only a human can rule on:

- tests the agent edited, loosened, skipped or deleted;
- lint or type-check suppressions it added;
- changes to the goal or to a test file the condition names;
- changed lines no test executes (needs a coverage run; later phase);
- a goal that ended unmet or "impossible", with the evaluator's reason, as a
  question with options.

Lint output and test failures the agent can fix are never shown. They are fixed
inside the goal run before the reviewer is called.

## What exists and what is new

Checked against the code on this branch.

| Need | Today | Gap |
|---|---|---|
| Review session with a JSON event stream | `prereview --agent`, `prereview watch` (`events.jsonl`: `ready`, `snapshot`, `files_changed`, `end`) | None |
| Approval signal | `end` event with `"approved": true` | **Approve and end** stops the server, so `exec` starts a new session per gate |
| Agent asks a question | `prereview ask` appends to `questions.jsonl` | Not in the event log; `exec` must watch the file to notify |
| Agent reports "done" | `prereview status` writes `llm-status.json` | Not in the event log; `exec` must watch the file to notify |
| Reviewer comments reach the agent | `snapshot` events | `exec` starts one goal run per batch, which gives every agent multi-round reviews, not only Claude Code |
| Import remote comments | `prereview import` | Anchors by quoted text for docs; a pull request's line comments need `from_line`/`to_line`/`side` in the payload |
| Work until a condition holds | The agent's own `/goal` (Claude Code, Codex, Hermes) | `exec` only formats the condition and reads the outcome; fallback loop for the rest |
| Headless agent run | None | New: one spawner per client, extending `clientTargets()` in `clients.go` |
| Notifications | None | New: `--notify <webhook>` |
| Run state and resume | None | New: `<STORE>/exec.json` (stage, branch, pull request number, agent session id, hashes) |
| GitHub: pull request, CI status, comments, merge | None | New: through the `gh` CLI, polled |
| Decisions brief | None | New |

## Architecture

- **`exec` is a state machine**, one state per lifecycle stage. Every transition
  is written to `exec.json` before it is acted on, so `--resume` continues from
  the last completed stage after a crash, a reboot or a day's wait on a teammate.
- **Sessions are opened on demand.** Between judgment points no server runs.
  `exec` starts `prereview --agent` on the right target (the goal file, the plan
  file, the worktree) and stops when the `end` event arrives.
- **The agent owns the work loop; `exec` owns the review loop.** Inside a goal
  run the agent's goal feature decides when to stop. Between runs `exec` blocks
  on `watch`, and each batch of comments becomes the next goal run. The agent is
  never asked to block on a stream.
- **One driver per agent**, with two methods: start a goal run with a condition,
  and report how it ended (met, unmet, impossible, error). The Claude Code driver
  reads `--output-format stream-json`; the fallback driver wraps the loop above.
- **One worktree per run**, on a branch named from the goal, so several runs can
  go in parallel and the reviewer's own checkout is untouched.
- **The notifier is one function**: stage, a one-line summary, the review URL.
  First transport is a webhook POST (works with ntfy and Slack incoming webhooks).
  With no `--notify`, it prints to the terminal.

## Rename: prereview becomes handcar

A handcar is the rail cart that two people drive by pumping one lever in turns.
That is the loop `exec` creates: the agent builds, the reviewer reviews, and
they take turns until the change ships. "prereview" names only the second half.

### Positioning

- **Tagline:** Your agent builds. You review. Take turns until it ships.
- **One line:** `handcar` takes a prompt or an issue link and drives your coding
  agent to a merged pull request, stopping only where your judgment is needed.
- **What stays the core:** the review page. Every judgment point in the
  lifecycle is a review session, and the README, the landing page and the icon
  lead with it. The existing review features keep their names (comments,
  suggestions, questions, checks, the learning loop).
- **What stays true:** local, no API key, no model call from the tool itself.

### Design artifacts

Drafts, in `mockups/handcar/`. Static, not shipped; they use the shipped
Solarized tokens and the bundled Geist and JetBrains Mono fonts.

| File | What it is |
|---|---|
| [`icon.svg`](mockups/handcar/icon.svg), [`icon-on-dark.svg`](mockups/handcar/icon-on-dark.svg) | The mark: a side-on handcar with two handles on one lever, blue for the agent and orange for the reviewer's mark |
| [`icon-tile-light.svg`](mockups/handcar/icon-tile-light.svg), [`icon-tile-dark.svg`](mockups/handcar/icon-tile-dark.svg), [`icon-tile-mark.svg`](mockups/handcar/icon-tile-mark.svg) | App-icon tiles |
| [`icon-mono.svg`](mockups/handcar/icon-mono.svg) | One colour, takes `currentColor` |
| [`icon-sheet.html`](mockups/handcar/icon-sheet.html) | Tiles, size ramp from 96 px to 16 px, and the wordmark |
| [`hero-light.html`](mockups/handcar/hero-light.html), [`hero-dark.html`](mockups/handcar/hero-dark.html) | Landing-page hero. The hero image is the review page: a diff, the reviewer's queued comment, the agent's reply, and the hand-off and approve buttons |

![Handcar icon sheet](mockups/handcar/icon-sheet.png)

![Landing-page hero, light](mockups/handcar/hero-light.png)

![Landing-page hero, dark](mockups/handcar/hero-dark.png)

The agent's reply, the goal line in the hero's footer and the example prompt
are sample copy. At 16 px the two handles are barely visible; the favicon may
need a simplified cut.

### Landing page

The project gets a landing page on GitHub Pages. Today the README is the only
front door, and it opens as a review tool; the landing page opens on the loop.

- **Address:** `https://livetemplate.github.io/handcar/` once the repository is
  renamed. A custom domain is optional and waits on the domain choice.
- **Source:** a new `site/` folder in this repository: plain HTML and CSS, no
  build step and no JavaScript framework. `docs/` stays as it is, because the
  README and the agent-setup link point into it.
- **Deploy:** a `pages.yml` workflow publishes `site/` on every push to `main`
  that touches it. Pages has to be switched on once in the repository settings,
  with GitHub Actions as the source.
- **Look:** the shipped Solarized tokens and bundled fonts, light and dark by
  `prefers-color-scheme`. It starts from `mockups/handcar/hero-light.html`.

| # | Section | Content | Source |
|---|---|---|---|
| 1 | Hero | Tagline, one paragraph, the `handcar exec` line, and the review page as the image | The hero mockup |
| 2 | How it works | The five stops (prompt, goal, build, review, merge), marked by who acts | The lifecycle table above |
| 3 | The review page | Four or five features, each with its GIF: comment on a line, threads, suggestions, questions, versions | README "A tour" and the GIFs in `docs/` |
| 4 | Where you are called in | The judgment points and what a notification looks like | "Lifecycle" and "The decisions brief" |
| 5 | Works with your agent | The agent table, saying honestly which run the full loop | "Native goal features, by agent" |
| 6 | What it is not | Local, no API key, no model call of its own, no chat gateway | "Out of scope" |
| 7 | Install | The one-line install, Homebrew, Scoop, and the agent-setup prompt | README "Get started" |
| 8 | Footer | GitHub, docs, licence, livetemplate | |

Rules for the page:

- It shows nothing that is not built. Until `exec` ships, sections 1, 2 and 4
  are held back and the page leads with the review page.
- The hero image becomes a real screenshot once the review page carries the new
  name; the mockup's sample diff and comments are placeholders until then.
- The README stays the reference. Its intro is rewritten to match the page, and
  it links to the page from its first screen.
- The repository's About box gets the page's address and the tagline.

### Name check (December 2026)

- No AI or developer product named Handcar was found in web search.
- The name is free on Homebrew, Scoop, npm, PyPI, RubyGems, crates.io and the
  Go module index.
- The GitHub account `handcar` is taken, so the repository stays under
  `livetemplate/` as `livetemplate/handcar`.
- `handcar.com`, `handcar.co` and `handcar.app` are in use by unrelated
  businesses. Other endings did not resolve; none has been checked with a
  registrar.
- No trademark search has been done. It is a blocker for the public rename.

### What changes

The name appears about 3,200 times in about 480 files. Most are mechanical; the
rows below are the ones that users, agents or packagers depend on.

| Surface | Today | After | Compatibility |
|---|---|---|---|
| Binary | `prereview` | `handcar` | Ship a `prereview` shim for two minor releases that runs `handcar` and prints one line naming the new command |
| Review command | bare `prereview [target]` | `handcar review [target]`; bare `handcar [target]` keeps working | See open decision 4 |
| Repository and Go module | `github.com/livetemplate/prereview` | `github.com/livetemplate/handcar` | GitHub redirects the old repository URL; `go install` of the old path keeps resolving to the last pre-rename tag |
| Install script | `raw.githubusercontent.com/livetemplate/prereview/main/install.sh` | same path under `handcar` | Verify the raw URL redirects after the repository rename; if not, keep a stub repository |
| Homebrew | `Formula/prereview.rb`, tap `livetemplate/prereview` | `Formula/handcar.rb`, tap `livetemplate/handcar` | Keep `prereview.rb` as a deprecated formula that depends on `handcar` |
| Scoop | `bucket/prereview.json` | `bucket/handcar.json` | Keep the old manifest pointing at the last pre-rename release, with a deprecation note |
| Release archives | `prereview_<version>_<os>_<arch>` | `handcar_<version>_<os>_<arch>` | The self-updater in old binaries must still find an asset; publish both names for the first renamed release |
| Environment variables | `PREREVIEW_*` (`_HOME`, `_LIBRARY_DIR`, `_CHECKS_DIR`, `_PROMPTS_DIR`, `_PUBLIC_URL`, `_AUTO_UPDATE`, `_NO_UPDATE`, `_INSTALL_DIR`, `_UI_PREFS_PATH`, `_EDIT_SETTLE`, `_EDIT_HOLD`, `_SCAN_HOME`) | `HANDCAR_*` | Read the old name when the new one is unset |
| Store directory | `.prereview/` in the reviewed repository | `.handcar/` | Use an existing `.prereview/` when `.handcar/` is absent; never move a user's `comments.csv` without being asked. Both names stay excluded from diffs |
| Repository config | `.prereview.yml` | `.handcar.yml` | Read the old file when the new one is absent |
| Agent skill | installed as `skills/prereview` for each client in `clientTargets()` | `skills/handcar` | Installing the new skill removes the old one; the startup sync does the same. An agent holding the old skill calls `prereview`, which the shim serves |
| Agent setup doc | `docs/agent-setup.md` tells an agent to "set up prereview" | "set up handcar" | The old raw URL is covered by the repository redirect |
| Page title and footer | `prereview · <repo>`, `prereview vX · built with livetemplate` | `handcar …` | A content change: regenerate the render goldens and the template signature, and read the diff (`CLAUDE.md`) |
| Docs, README, GIFs | "prereview" throughout | "handcar"; README intro rewritten around the loop | Re-record the GIFs where the name is on screen |

Left alone in the first pass, because nothing outside the repository sees
them: the `"prereview"` template entry name, `prereview.css`, the
`PrereviewState` type, test and golden file names. They can follow in a
separate, purely internal change.

### Order of work

1. Trademark search and domain choice. Stop here if either fails.
2. Compatibility first, under the old name: `HANDCAR_*` variables, `.handcar/`
   and `.handcar.yml` accepted alongside the old ones. Release it.
3. Rename the binary, module, formula, bucket, skill and docs in one change,
   with the shim and the deprecated packages. Rename the GitHub repository in
   the same hour as the release, so no install path is broken in between.
4. New README intro and icon, and the landing page on GitHub Pages.
5. Two minor releases later, remove the shim and the old-name fallbacks that
   cost anything to keep. The `.prereview/` fallback stays.

`exec` ships under the new name. Phase 1 below can be built before step 3 lands,
but it is not announced or documented as `prereview exec`.

## Implementation phases — progress tracker

### Phase 0 — rename to handcar
- [ ] Trademark search; pick and register a domain
- [ ] `HANDCAR_*` variables with `PREREVIEW_*` fallback
- [ ] `.handcar/` and `.handcar.yml` with fallback to the old names
- [ ] Binary, Go module, repository, Homebrew formula, Scoop manifest, release archive names
- [ ] `prereview` shim and deprecated packages
- [ ] Skill renamed for every client; old skill removed on install and on sync
- [ ] `handcar review` verb
- [ ] Title, footer, README, docs; goldens and signature regenerated
- [ ] Icon and re-recorded GIFs
- [ ] Landing page: `site/`, the `pages.yml` workflow, Pages switched on, About box updated

### Phase 1 — `exec` to an open pull request (Claude Code only)
- [ ] `exec` verb, prompt or URL input, URL fetch for GitHub issues
- [ ] `exec.json` state file and the stage machine
- [ ] Worktree and branch per run
- [ ] Claude Code driver: `claude -p "/goal …"`, outcome parsed from `stream-json`
- [ ] Goal gate: agent drafts the condition, session on `goal.md`, approve
- [ ] Plan gate, with `--no-plan`
- [ ] Code gate: session on the worktree, one goal run per comment batch
- [ ] `--notify <webhook>`; watch `questions.jsonl` and `llm-status.json`
- [ ] Commit, push, open the pull request

### Phase 2 — goal guards
- [ ] Extract the condition's commands; re-run them after a "met" verdict
- [ ] Goal gate checks: three parts present, every "done when" line checkable, no steps
- [ ] "Stop and ask when" added to every condition; process timeout
- [ ] Paused state: notify with the agent's reason, ask, resume the same session with the answer
- [ ] Condition and named-test hashes
- [ ] Session id in `exec.json`, so `--resume` restores an active goal

### Phase 3 — the decisions brief
- [ ] Detect edited, skipped and deleted tests, and added suppressions
- [ ] File the brief as annotations at the top of the review
- [ ] Carry the original condition into every later goal run

### Phase 4 — pull request to merge
- [ ] `--resume`
- [ ] Poll CI; send failures to the agent
- [ ] Line-anchored `prereview import`; import pull request comments
- [ ] Reviewer rules on imported comments; agent replies on the pull request
- [ ] Merge gate, `--auto-merge`, branch and worktree cleanup

### Phase 5 — reach
- [ ] Codex and Hermes drivers on their native `/goal` (confirm headless support first)
- [ ] Fallback-loop driver for Gemini, aider, opencode, cursor-agent
- [ ] Coverage of changed lines in the brief
- [ ] Other URL kinds (Google Docs, Linear, plain web pages)

## Verification

- Unit tests per phase against a temp store and a fake agent (a script that
  follows the protocol), so no test needs a model or a key.
- The stage machine is tested by killing `exec` after each transition and
  resuming.
- GitHub calls go through an interface with a fake in tests.
- One chromedp e2e per gate: the notification URL opens the right target, and
  **Approve and end** advances the run.
- `GOWORK=off go test ./...` and `make tmpl-check` before each commit; any
  template change follows the rules in `CLAUDE.md`.

## Risks

- **Cost.** A goal run on an unreachable condition spends money, and Claude
  Code's turn clause is advice to the evaluator, not a hard cap. The process
  timeout is the hard limit; a spend limit would need usage data from each CLI.
- **The goal feature is not ours.** Its syntax, limits and output format belong
  to each agent and can change between versions. Each driver should check the
  CLI version at start and fail with a clear message. In Claude Code, `/goal` is
  off when hooks are disabled by managed settings.
- **Headless agents differ.** Flags, permission models and exit behaviour vary by
  CLI and change between versions. Phase 1 is Claude Code only for that reason.
- **Unattended permissions.** A headless agent that can run any command in a
  worktree is a wider grant than an interactive one. The spawner should pass each
  CLI's narrowest workable permission mode. Claude Code's docs name
  `--permission-mode auto` for unattended runs; the others have not been checked.
- **A transcript-only evaluator can be wrong.** It sees what the agent printed,
  not the repo. `exec` re-running the commands covers command checks; anything
  else in the condition is only really checked at the code gate.
- **Long waits.** A run parked on a teammate's review holds a worktree and a
  branch. `exec` needs a `list` and an `abandon` before Phase 4 ships.
- **Notification content.** A webhook body leaves the machine. It should carry
  the stage and a count, not code or comment text.

- **The rename breaks installs that nobody is watching.** A cron job, a CI step
  or an agent skill that calls `prereview` keeps working only while the shim
  ships. The shim's notice goes to stderr so it cannot corrupt `--json` output
  or the `READY`/`STORE` lines an agent parses.
- **Two store directories in one repository.** If both `.prereview/` and
  `.handcar/` exist, comments could split between them. The rule is fixed:
  `.handcar/` wins when present, and the tool says so once.
- **The name is common in one other field.** "Handcar" is also a component of
  the FORCE-RISCV simulator and a few small GitHub projects. None is an agent
  tool, but search results will be mixed at first.

## Open decisions

1. **Where runs live when the machine sleeps.** A laptop that closes mid-run
   stops CI polling. `--resume` covers it, but a remote box or a scheduled
   `--resume` may be wanted.
2. **Plan gate default.** On for every run with `--no-plan` to skip, or inferred
   from the size of the goal.
3. **Merge method.** Squash, merge commit or rebase; default to the repository's
   own setting if `gh` exposes it.
4. **The bare command.** `prereview [target]` opens a review today. Either bare
   `handcar [target]` keeps doing that for good, or it prints help and
   `handcar review` becomes the only way in. Keeping it is the smaller break.
5. **Whether "prereview" survives as a word.** It could remain the name of the
   review page inside handcar ("the prereview"), or be dropped entirely.
6. **Rename timing.** Before Phase 1 ships, as written here, or after `exec`
   has proved itself under the old name.
7. **Landing page domain.** `livetemplate.github.io/handcar/` costs nothing and
   needs no decision. A custom domain reads better but depends on which
   `handcar` domain can be registered.
