# handcar CLI reference

Companion to the [README](../README.md). The README shows the common
invocations; this is the full reference for every flag, mode, subcommand, and
combination.

```
Usage: handcar [flags] [path]
```

`path` is the review target — a git repo, a non-git directory, or a single
file. It's the trailing **positional** argument and defaults to the current
directory, so a bare `handcar` just works. Flags can go before or after it
(`handcar --agent ./docs` and `handcar ./docs --agent` are the same), and the
same holds for every subcommand; a bare `--` ends flag parsing.

## Defaults

| | Default | |
|---|---|---|
| `[path]` | `.` | current directory |
| `--base` | `HEAD` | working tree vs last commit (git mode only) |
| `--port` | `0` | OS-assigned random free port |
| `--host` | `127.0.0.1` | auto-resolves to the VPN address on a remote box |
| `--out` | the review path | the directory whose `.handcar/` holds the store |
| `--agent` | off | UI shows **Quit**; with `--agent`, a **Queue** + **End session** UI |

So `handcar` ≡ `handcar --port 0 --host 127.0.0.1 .` reviewing the current
git repo's working tree against `HEAD`, in standalone (human-only) mode.

## Review modes (auto-detected from `path`)

`handcar` classifies the path and adapts — you don't pick a mode.

| Path is… | Mode | What you see |
|---|---|---|
| a dir with `.git` (incl. worktrees/submodules) | **git** | real `git diff` hunks vs `--base`; base picker shown; file list is git/`.gitignore`-aware (tracked + untracked) |
| a dir without `.git` | **no-git** | the dir walked recursively; **every file shown whole** (each line "new"/commentable), no diff, base picker hidden |
| a single file | **no-git (single file)** | just that file, whole; its store lives under the file's **parent** dir, one per reviewed file |
| *(selected by `--external <url>` with no path)* | **external (proxy)** | reverse-proxies a live local site; drag a box on any page to annotate; needs `--out` |
| a dir, with `--external <url>` | **combined** | the dir's review and the live site in one session and one queue; the header's **Live** toggle switches between them |

In no-git mode `--base` is ignored (there are no refs). The directory walk skips
`.git/`, `.handcar/`, dotfiles/dotdirs, and files over the 1 MB render cap.
Everything else — comments, CSV, re-anchoring, the agent queue — is identical to
git mode.

External mode is the exception to "auto-detected from `path`": it's turned on by
the `--external <url>` flag. Without a path it's live-only; with one, the session
reviews the path too — see below.

```bash
handcar                        # current git repo
handcar ../service             # a different git repo
handcar ~/.claude/plans        # a non-git directory (e.g. Claude plans)
handcar ~/.claude/plans/x.md   # a single file
```

### External mode (`--external`)

Instead of reviewing files, `--external <url>` reverse-proxies a **running local
website** and overlays a region-annotation UI: you frame the live site, drag a box
on any page, and leave a comment that persists like any other.

```bash
handcar --external http://localhost:5173 --out ./review
```

A directory review gets its live site **without** `--external` when handcar can
find it without guessing:

- **Declared** in a checked-in `.handcar.yml` at the repo root. `url` must be on
  this machine, and `ready` is a path to poll before the site joins. Each `run`
  command starts the site, but only after you tap **Run** on the page for that
  repo and those exact commands. handcar stops them when the review ends, and
  their output goes to `<STORE>/site.log`.

  ```yaml
  external:
    url: http://127.0.0.1:8084
    ready: /
    run:
      - tinkerdown serve --host 127.0.0.1 --port 8084 content/
  ```

- **Running**: exactly one local site serving HTML from a process whose folder is
  inside the repo. With more than one, handcar names them and asks you to
  declare one.

A site that comes up after launch joins the open review: the **Live** toggle
appears, on the same link, and a `PROXY` line prints. `--no-external` turns this
off, and `--external <url>` overrides it. handcar never infers commands from a
Makefile or `package.json`.

To keep the app's own root-relative URLs (`/api/…`, its framework client, its
websockets) working with **zero rewriting**, external mode boots **two servers**.
One is the normal handcar UI, the other a reverse proxy on its own port: a
separate origin the UI iframes. Both bind the same `--host`, so both are reachable over
the private network on a remote box. Stdout gains an extra `PROXY <url>` line (the proxy origin) after
the `ALT` lines and before `REPO`/`STORE`; `READY` is still the UI url.

Pass a path as well and one session reviews both: the path as usual, and the live
site behind the header's **Live** toggle (or <kbd>l</kbd>). The two
share one store and one queue, so the agent reads a box on the page and a comment on
a line from the same `watch`. `--out` defaults to the path, as in any review. The
framed site stays loaded while the files show, so switching back keeps its page and
scroll. The path must be a directory: a single-file review lists only that file, and a
live-site annotation has no file.

```bash
handcar --agent --external http://localhost:5173 .
```

Annotations anchor to a **URL + region rectangle** rather than a file + line.
They're stored as `kind=region` rows with the page in the `url` column and the
rectangle in the `area` column (0..1 fractions of the page's document, so a re-pin
survives scroll). Like image-area comments they're **frozen** — no content
re-anchoring — and are informational feedback about a page, not file-edit
directives.

`--out` is **required** (there's no repo to default the store to), and `[path]`
and `--base` are **ignored**.

### Agent mode (`--agent`)

Standalone `handcar` is human-only: you review, comments save to
`comments.csv`, and the top-bar button is **Quit**. `--agent` runs the review
**under a coding agent**. It streams the review as a queue of JSON events the
agent consumes with `handcar watch`, and swaps the UI for a **Queue**
(⏸ Pause / ▶ Resume) control plus an **End session** button.

```bash
handcar --agent "$(pwd)"          # what an agent's skill/command runs for you
```

This replaces the old one-shot `--skill` / `--stream` / `.handcar/DONE`
hand-off with a **continuous** model — no re-invocation between rounds, and no
hand-written CSV parser:

- **The queue.** Every comment (and every accepted suggestion) rides a
  `draft → queued → done` lifecycle, with `blocked` and `answered` as the detours. Comments you
  save while **live** are sent to the agent immediately; **Pause** holds them so you
  can batch, and **Resume** releases the whole batch at once. The Queue dropdown
  shows the counts (queued · blocked · answered · done · draft, plus "accepted, awaiting apply"
  and reviewer replies still awaiting the agent) and is the hub for Pause/Resume and
  End session.

  **`blocked`** is enqueued work whose anchor is gone — the commented text was
  rewritten or deleted and handcar will not guess where it moved to. The agent is
  never handed outdated work, so a blocked row cannot progress on its own: re-anchor
  it (the card's **Re-anchor** button) or resolve it. Only a resolve takes a row out
  of the queue; drift never does, because a row that silently disappeared is
  indistinguishable from one the agent finished.

  **`answered`** is a comment the agent settled with a reply and no edit
  (`handcar reply --answered`) — an explanation, or a question back. It is your
  turn: read the reply, then resolve it, or reply to push back (which hands it to the
  agent again). It has no ↺; replying is how you send it back.
- **The event stream.** In agent mode, after the usual `READY`/`REPO`/`STORE`
  preamble handcar emits one JSON object per line to **stdout** and mirrors it to
  `<STORE>/events.jsonl` (append-only, reset each launch). Four event types:
  - **`ready`** (seq 0) — once, after the preamble. Carries `repo`, `csv`, and
    optional `paused` / `skill_updated`.
  - **`snapshot`** — on every queue mutation (debounced). A **full snapshot** of
    the still-actionable queue: `{"event":"snapshot","seq":N,"comments":[…],
    "suggestions":[…],"questions":[…]}` (`comments` and `suggestions` always
    present, `[]` when empty; `questions`, left out when empty, carries the
    question sets the reviewer answered, resolved or replied on). Pre-filtered
    to what needs the agent — unresolved, non-outdated, non-draft, not-yet-`done`
    comments, plus any comment the reviewer just replied on. The consumer dedupes by
    `id`. `handcar comments --json` reports the same set, and both now honour
    `processed.jsonl`, so a comment you marked `done` stops coming back.
  - **`files_changed`** — reviewed files changed on disk under the agent (a
    settled run of edits, or a version restore): `{"event":"files_changed",
    "seq":N,"files":[…],"version":V,"cause":"edit"|"rollback"}`. It adds
    `"agent_watching":true` when a blocking `watch` was attached for every edit
    (so none were the agent's own). The agent re-reads the listed files.
  - **`end`** — once, on **End session** or the approve button (the next step,
    `--next`, or **Approve** without one); the only terminator. The server shuts
    down right after. Approving adds `"approved": true`.
  Every event carries a monotonic `seq`. The CSV stays the authoritative store;
  the stream is a convenience layer over it. Works in repo, no-git, and
  `--external` modes.
- **The reader.** The agent consumes the stream **only** with
  `handcar watch --since <seq>` (see [Subcommands](#subcommands)) — never a
  hand-rolled `tail`/`head`, which drops events when the tail isn't running. An
  agent that can't background + block-read instead polls
  `handcar comments --json` once per turn.

`--skill` and `--stream` are **deprecated aliases** of `--agent`: they still
enable agent mode (so existing skills/scripts keep working) but print
`handcar: --skill/--stream are deprecated; use --agent` to stderr. There is no
longer a `--stream`-only variant or a `.handcar/DONE` marker.

Full event-schema and comment-field docs: [skill/reference.md](../skill/reference.md).

## Flags

| Flag | Default | Notes |
|---|---|---|
| `--base <ref>` | `HEAD` | Git ref to diff against: `HEAD~1`, `main`, `origin/master`, a tag, a SHA — any rev-spec. **Git mode only** (ignored for a non-git dir / single file). |
| `--port <n>` | `0` | TCP port; `0` = OS-assigned random free port. |
| `--name <text>` | the session's title | A short name for the review, first on the toolbar on a desktop and at the start of the tab's title, so several open reviews are told apart. Without it, a review launched from Claude Code uses that session's title (its `/rename` name, else Claude's own), and any other review uses the folder's or file's name. |
| `--host <ip>` | `127.0.0.1` | Bind address — see [Binding](#binding--remote-access). |
| `--public-url <url>` | — | The URL a browser outside this machine uses, such as a sandbox proxy's `https://vm.exe.xyz:4799`. Printed as `READY` and allowed as a WebSocket origin; the bind port defaults to the URL's port. Doesn't change the bind address, and can't be combined with `--external`. See [Behind a proxy or in a sandbox](#behind-a-proxy-or-in-a-sandbox). |
| `--external <url>` | — | Annotate a **live local site**: reverse-proxies `<url>` on a second origin and overlays region annotation. With a directory `[path]` the session reviews it too, one queue for both; without one it's live-only, **requires `--out`** and ignores `--base`. See [External mode](#external-mode---external). |
| `--no-external` | off | Leave out the live site the repo declares in `.handcar.yml` or has running: review the files only. |
| `--out <dir>` | the review path | Store root — the directory under which the store holding `comments.csv` + the event log is created. Available in **every** mode (defaults to the review path, so repo mode is unchanged when omitted); **required** with `--external`. The resolved store is printed as the `STORE` stdout line, which is what the [subcommands](#subcommands) take as `--out`. |
| `--agent` | `false` | Run under a coding agent: stream the review queue as JSON events (consume with `handcar watch`) and show the **Queue** (Pause/Resume) + **End session** UI instead of **Quit**. See [Agent mode](#agent-mode---agent). |
| `--replace` | `false` | handcar refuses to start a second server for the same store (duplicate servers fight over it). `--replace` stops the running one and takes over. Comments auto-save, so nothing is lost. It stops a server only after that server confirms it is the process named in the store's `server.pid`. A server started by an older handcar can't confirm, so stop that one yourself. |
| `--skill` / `--stream` | `false` | **Deprecated aliases of `--agent`** — still enable agent mode, print a deprecation warning. Use `--agent`. |

### Run-and-exit actions

These do one thing and exit — they don't start the server:

| Flag | Effect |
|---|---|
| `--version` | Print the build version. |
| `--install-skill` | Install the handcar integration for one or more coding agents and exit. With no `--client`, shows an interactive menu. Every installed agent's files refresh to match the binary on the next run after any upgrade (`--update`, brew, scoop, `go install`); a file you edited is left alone, and re-running with `--client=<id>` replaces it. See [integrations.md](integrations.md#keeping-the-integration-current). |
| `--client <ids>` | With `--install-skill`, the comma-separated agent(s) to install for: any of `claude,codex,gemini,opencode,aider,cursor`. Empty opens the menu. |
| `--update` | Download and install the latest GitHub release (defers to brew/scoop if one manages the binary). |
| `--uninstall` | Remove the binary (your `.handcar/` review comments are left untouched; defers to brew/scoop). |
| `--no-update` | Never run the on-launch update check, even with `HANDCAR_AUTO_UPDATE=1` (also `HANDCAR_NO_UPDATE=1`). The check is off unless `HANDCAR_AUTO_UPDATE=1` is set. |

## Subcommands

Beyond launching a review, `handcar` has **bare-verb subcommands** the coding
agent uses to read from and write to a running review's store.
They write into the same store the server watches, so their effect shows up live.
You rarely run them by hand — the skill does. Each takes `--out <dir>` — the printed
`STORE` directory (the reviewed file also works, and a directory still means its own
`.handcar/`); defaults to the current dir. Run any with `-h` for its own flags.

```
handcar watch     [--out <dir>] [--since <seq>]
handcar comments  [--out <dir>] [--json] [--all]
handcar done      [--out <dir>] [--file <f>|-] [--all-open] <comment-id>...
handcar status    [--out <dir>] <working|done> [message]
handcar links     [--out <dir>] [--json]
handcar suggest   [--out <dir>] [--file <payload.json>]
handcar import    [--out <dir>] [--file <payload.json>]
- `handcar ask` - ask the reviewer to choose from two to four options, one
  recommended, before you build: a direction, or data that is missing or
  ambiguous. Up to four questions per set; writes `.handcar/questions.jsonl`.
  The answers arrive in a snapshot's `questions` once the reviewer sends them,
  and `handcar done <id>` closes the set.
- `handcar questions` - list the question sets you asked and their answers:
  by default the ones to act on (`--all` for every set; `--json` for the
  snapshot's shape). For agents that poll instead of using `watch`.
- `handcar quiz` - submit a comprehension quiz about the change for the
  reviewer to answer; writes `.handcar/quiz.jsonl`.
- `handcar explain` - submit a walkthrough of the whole change: steps in reading
  order, each citing the lines it explains, which the reviewer follows on the
  Understand page; writes `.handcar/explain.jsonl`. handcar checks every cited
  line and adds a last "Not explained" step listing the changes no step cites. The
  payload is in [skill/reference.md](../skill/reference.md#agent-subcommands).
handcar reply     [--out <dir>] [--answered] [--check] (--body "…" | --file <f>|-) <id>
handcar applied   [--out <dir>] [--file <f>|-] <suggestion-id>...
handcar reverted  [--out <dir>] [--file <f>|-] <suggestion-id>...
handcar items     [--out <dir>] [--json] [--all]
handcar withdraw  [--out <dir>] --reason "…" <id>...   |   --undo <id>...
handcar check     [--json] <file>...
```

- **`handcar watch`** — the **one** queue reader. Prints every event after
  `--since <seq>` (default `-1` = from the start), **blocks** for the next when
  caught up, returns a batch so the agent can act, and exits `0` only on the `end`
  event. Loop by re-running with the highest `seq` seen. Reads the durable
  `.handcar/events.jsonl`, and records itself in `agent-cursor.json` (a
  heartbeat while it blocks, the delivered `seq` when it returns) so the
  **Queue** shows the reviewer that something is consuming it. Run it with a long
  timeout (e.g. 600s).
- **`handcar comments`** — list the review's comments from a stable interface
  (no CSV hand-parsing). Defaults to the actionable set; `--all` includes
  resolved/outdated/draft. `--json` emits the **same shape as a `snapshot`**
  (and records the read in `agent-cursor.json` as a pickup), so
  you can pipe ids: `handcar comments --json | jq -r '.[].id' | handcar done --file -`.
  This is the read path for agents that can't block on `watch`.
- **`handcar done`** — mark comments **done** (a badge in the UI, so the reviewer
  sees you acted). Ids come from args, `--file`/stdin (bare ids, a JSON array, or
  JSONL objects with an `id`), or `--all-open` (the whole actionable set). Each
  explicit id is **validated against `comments.csv`** — an unknown id fails
  non-zero and is not recorded. Appends to `.handcar/processed.jsonl`.
- **`handcar status`** — echo the agent's status to a live pill across every open
  tab: `working` while applying a batch, `done` when finished. The `done` message
  doubles as the version changelog entry (see [Versioning](#output) below). Writes
  `.handcar/llm-status.json` atomically.
- **`handcar suggest`** — submit **proposed edits** that render inline as
  before → after boxes the reviewer **accepts** or **rejects**. Reads a JSON
  payload from `--file` or stdin — a single object, a JSON array, or newline-
  delimited objects — and appends to `.handcar/suggestions.jsonl`. Each object:
  `{"id":"…","file":"…","from_line":N,"to_line":N,"side":"new","original":"…","proposed":"…","note":"…"}`
  (`id` optional but recommended — re-using it *replaces* that suggestion; `side`
  defaults to `new`; `to_line` defaults to `from_line`). Decisions come back in
  each `snapshot`'s `suggestions[]`.
- **`handcar import`** — bring in **comments left on a remote copy** of a reviewed
  file (Google Docs, Notion, a wiki…), so they're queued like the reviewer's. Reads
  the same payload forms as `suggest` and appends to `.handcar/imports.jsonl`. Each
  object: `{"remote_id":"…","source":"Google Docs","file":"…","body":"…","quote":"…","author":"…","url":"…","resolved":false,"replies":[{"remote_id":"…","author":"…","body":"…"}]}`.
  `remote_id`, `source`, `file` and `body` are required, and a bad record fails the
  command before anything is written. The running review adds them at once (in agent
  mode; otherwise at its next launch). Each lands on its `quote` — found in the source
  text, or for Markdown in the rendered text — or on the whole file when the quote
  isn't found exactly once. Importing a comment again adds only its new `replies`, to
  its thread, and resolves it once `resolved` is true; a comment already resolved on
  its first import is skipped. Nothing is sent back to the remote copy.
- **`handcar reply`** — post a **thread reply** on a comment **or** suggestion,
  so the reviewer sees what you changed (and can reply back to steer you). The id
  is validated against comments + suggestions. Appends to
  `.handcar/agent-replies.jsonl`. `--answered` also settles a **comment** with no
  edit (appends to `.handcar/answered.jsonl`), so it reads "answered" rather than
  "done". `--check` checks the reply and posts nothing. See
  [Threads](../skill/reference.md#threads).
- **`reply`, `suggest`, `quiz` and `explain` check what they post** against your
  checks and learned checks, then print any findings and the questions of judges
  scoped to that text to stderr. They exit 0 whatever they find. The text is checked
  as `reply.md`, `suggestion.md` (a suggestion's note), `quiz.md` or `explain.md`, so
  a check's `files:` can pick one. A suggestion's proposed text is checked under its own file's path. The
  built-in checks run only on that proposed text.
- **`handcar applied`** — ack that you **applied** an accepted suggestion's edit
  to the file, so the UI flips the card from "accepted" to "applied" and drops it
  from the snapshot. Ids come from a snapshot's `suggestions[]` (`verdict=accept`);
  validated against suggestions. Idempotent. Appends to `.handcar/applied.jsonl`.
- **`handcar reverted`** — ack that you **reverted** an applied suggestion —
  restored its `original` text after the reviewer asked to undo the accept
  (delivered as `verdict=revert`). Nets the suggestion back out of "applied", so
  the reviewer's card returns to undecided. Validated against suggestions.
  Idempotent. Appends to `.handcar/reverted.jsonl`.
- **`handcar items`** — list what you have out on the review: suggestions,
  quizzes and their questions (`<quiz>:<question>`), the question sets you asked,
  and the newest walkthrough and its steps (`<walkthrough>:<step>`). Each has a
  `state` (`open`, `accepted`, `rejected`, `applied`, `answered`, `withdrawn`), and
  `outdated` when the text it points at is gone from the file on disk. `--all`
  includes withdrawn items; `--json` prints them as an array.
- **`handcar withdraw`** — take back items you added that no longer fit, because
  their text changed or the direction did. `--reason` is required: the reviewer
  sees the item collapsed to one line with your reason, and can open it to read
  what it said. It leaves your snapshot, and the reviewer's answers to it are kept.
  Your own items only: a comment is the reviewer's, a learner's question is the
  learner's, and an applied suggestion needs `handcar reverted` first. Every id is
  checked before anything is written. Re-submitting a withdrawn id with new content
  brings it back; `--undo` brings it back as it was. Appends to
  `.handcar/withdrawn.jsonl`.

- **`handcar judge`** — the coding agent's answer to a "Run judges" request.
  Make one call per judge, copied from the request:
  `handcar judge --out <STORE> --file <f> --judge <id> --content-hash <h>
  --rubric-hash <h> --verdict pass|fail --critique "…" [--quote "…"] [--model <id>]`. Appends the verdict (with the
  request's file and rubric hashes, so the review can tell when it's out of date) to
  the store's `judgments.jsonl`. Validated before anything is written. Answering a
  benchmark run, `--bench <id> --run <run> --case <case>` replaces `--out`/`--file`:
  the verdict goes to the benchmark's `runs.jsonl`, checked against the run's pinned
  case and rubric hashes.
- **`handcar learn wait`** — the background learner's loop step. `handcar learn
  wait [--out <STORE>] [--timeout 9m]` claims the next **learning job** ("Learn after
  each review", or "Read past reviews") and prints `job <id>`, a blank line and the
  job. It prints `idle` at the timeout, or `stop` once the review `--out` names has
  ended. While it waits, the review knows a learner is running. **`handcar learn
  finish <id>`** closes a job.
- **`handcar learn ask`** — the learner asks you why you made one edit, when it
  cannot tell which lesson the edit means:

  ```
  handcar learn ask --job <id> --edit <record id> --option "…" --option "…" [--option "…"]
  ```

  A card shows on the edited line with the options and one that handcar adds,
  "A one-time fix, no rule". A job asks at most two questions, and an edit is
  asked about once. Your answer is evidence in a later job.
- **`handcar learn propose`** — the learner's answer to a job, one call per lesson:

  ```
  handcar learn propose --job <id> --text "…" --evidence <store>:<id> [--evidence …]
    [--scope "…"] [--glob <pattern>]… [--replaces <id>]
    [--produces instruction,checker,judge] [--checker <rule.yml|->] [--judge <rubric.md|->]
    [--shortcut-label "…" --shortcut-body "…" [--shortcut-scope line|file]]
  ```

  `--shortcut-label`/`--shortcut-body` add a one-tap chip to your comment box;
  `--shortcut-scope file` puts it in the whole-file comment box instead of the line
  one. `--checker`/`--judge` attach a
  drafted rule or rubric (validated; never a command check) that lands in your
  checks folder when the lesson is accepted. A check with no `files:` runs on the
  lesson's `--glob`, and a lesson about the agent's replies, suggestions, quiz
  questions or walkthroughs scopes its checks to that text.
  Every `--evidence` must name one of the reviewer's signals in one of the job's
  stores, or nothing is written. A signal is a comment id, the reviewer's thread
  reply as `<target_id>@<at>`, or the id of a suggestion they accepted or rejected. The
  agent's replies, suggestions, quiz questions and walkthroughs are context, never evidence. The lesson is appended to `~/.config/handcar/learnings.jsonl`:
  *accepted* when the job was queued with "Accept automatically" on (the reviewer is
  told and can undo it), otherwise *proposed*, waiting in Library → Learnings.
  Without `--job` it is always proposed. **`handcar learn list [--status s]
  [--json]`** prints the library.
- **`handcar check`** — run the review's [checks](usage.md#checks) on files
  from the terminal. It runs the built-in prose rules and your
  `~/.config/handcar/checks/` rules. It also runs the repo's Vale config when
  you've trusted it on the Checks page and `vale` is installed (run it from the
  repo root). It prints each finding as
  `path:line:col: severity: message (check)`. It exits `1` when any check fails or
  errors, so an agent can self-check prose before `handcar done`. `--json` prints every check's result per file. Checks
  you turned off on the Checks page are skipped. Takes no `--out`: it reads files, not a
  review's store.
- **`handcar check --hook`** — the command of the Claude Code hook handcar adds
  while you have learned skills ([Skills](usage.md#skills)). It reads the hook's input
  on stdin and, for a prose file, runs the same checks as `handcar check`. It
  reports only the findings on the lines the edit wrote (the whole file for a Write)
  and exits `2`, which shows them to Claude. It exits `0` when there's nothing to
  report, and `1` on an error, which Claude Code shows you without blocking the edit.

## Drive an agent (`handcar exec`)

`handcar exec` is the explicit command for multi-step work. `handcar "<a
sentence>"` is the same: a sentence or an issue URL that names no file or
folder starts a run, and a path still opens a review. Your agent usually
starts it for you: work starts one-off, and the agent upgrades it to a run when
the work will end in commits, as the skill says. You can also start one
yourself.

`handcar exec` takes a prompt or an issue link and starts a **run**: work on
one change, in a git worktree of its own, on its own branch. Your checkout is
left alone: no branch switch and no file write. The run stops where your
judgment is needed, starting with the goal. It ends with the change sent for
review the way your team sends changes.

**A folder with no git repository.** A run needs one. From an agent session,
`exec` hands the agent a task instead of stopping: ask you whether to make the
folder a git repository, and make it only if you agree. `exec` never makes one
itself.

**How the change is sent.** The first time a run uses a repository, the plan
says how this team sends a change for review, found by reading its
contributing guide, remotes, CI files and tools. The goal's page asks you to
confirm it: the plan's commands, a pull request, or the branch pushed on its
own. The research also reads any skill or script that makes a change request,
and the agent asks you what it cannot find out, such as a project key. The
answer is kept. After the last review, `exec` sends the change exactly that
way, from a fresh clone of the approved commit.

**The git host.** `exec` needs git and nothing else. The first time a run sends
from a repository, the plan also says what serves its git host. It is one of:
the gh CLI (github.com or GitHub Enterprise), a small program the agent writes
around a CLI your team already has, the agent itself through an MCP server, or
no host.
The goal's page asks you to confirm it, and the answer is kept. With a host,
the run watches the pull request, fixes what is said on it and offers the
merge. With no host, it pushes the branch, watches it with git, and ends when
someone puts the change on the base branch. The run never merges it. See
[exec-hosts.md](exec-hosts.md).

**House rules.** Every plan lists the rules and skills the team works by, in a
"House rules" table. They are found by reading CLAUDE.md and AGENTS.md files,
contributing and style guides, review checklists, and the agent's skills. Each row says when it
applies: while building, before the code review, or before sending. You confirm
the list when you approve the plan, and it is kept for the next plan in that
repository. A check skill, such as a team's code checks, runs before the code
review: the agent records what each found and fixed, and `exec` takes the work
to you only once that record names every one.

```
handcar exec [--agent] [--repo <dir>] [--host <ip>] [--notify <webhook>] [--no-plan] [--no-open] [--no-watch] [--check-timeout <duration>] [--max-rounds <n>] <prompt or issue URL>
handcar exec next <run-id>
handcar exec pause <run-id> --reason "<why>"
handcar exec ask <run-id> --file <questions.json>
handcar exec goal <run-id> --file <new goal> --reason "<why>"
handcar exec stack <run-id> [--for 30m]
handcar exec resume [--agent] <run-id>
handcar exec list [--json]
handcar exec abandon <run-id>
handcar exec detach <run-id>
handcar exec [--agent] --adopt <dir> [--plan <file>] <prompt or issue URL>
```

**Upgrade and downgrade.** `--adopt <dir>` starts a run on work already in
progress. If `<dir>` is a git worktree, the run uses it and its branch. Because that
branch was there before the run, its first push is not forced, so git refuses it
if it would drop commits someone else pushed. The merge's clean-up also keeps
the branch and the worktree. A worktree on the base branch is refused. If it
is a checkout, the run makes its own worktree from the current commit. It
copies the uncommitted changes into that worktree, and leaves the checkout as
it was. A
worktree an open run works in is refused. In a run of several repositories,
the adopted work is copied into the run's folder on a new branch, and the plan
must list its repository. `--plan <file>` starts from that
plan instead of drafting one, and the agent adds only the parts a run needs. If
a handcar review approved the file as it is now, the goal and plan page says
so. The approval is read only from review stores in the plan's repository that
git doesn't track and only you can write. `exec detach <run-id>` goes back to one-off work: it stops the run and its
page, and keeps the worktree, the branch and the approvals. Like `abandon`, it
leaves the ticket as the run last moved it and prints the command that puts it
back. `resume` and `next` on a detached run say there is nothing to continue,
and print the command that adopts its worktree to make it a run again.

### Several repositories

A task can span repositories that sit side by side. You name none of them. The
agent lists the ones the work needs in the plan, in merge order, and you approve
the list with the plan:

```markdown
## Repositories
1. client
2. app
```

The agent picks from the **workspace**: the folder you run in when it holds
repositories, and otherwise the folder that holds your repository. It reads your
checkouts while planning and changes nothing in them.

- After the approval, each listed repository gets a worktree in one folder,
  `<workspace>/exec-<run-id>/`, under its own name. A relative path such as
  `../client` then reaches the run's copy. Go modules there get a `go.work`.
- The goal's commands run from that folder: `cd client && npm test`.
- One code review shows every changed repository, each under its name
  (`client/x.go`). It shows a copy that `exec` keeps in step with the worktrees
  within a second. The copy is read-only, so Edit is off there; **Edit in IDE**
  opens the file in the worktree. Your approval counts for each repository's
  work as it is in its worktree, and one tap on **Commit** commits them all.
- One last review shows all the commits and texts, and its approval pushes
  them and opens the pull requests, which link to each other.
- Merges come one at a time, in the plan's order.
- A line that links one repository to another by a folder on your machine, such
  as a `replace ../client` in `go.mod`, goes back to the agent before review.

A later repository's checks can fail until an earlier one is released. The
goal's page asks once how each earlier repository is released, and the answer
is kept. Its merge review then asks **Release it** or **Not now**, with the
exact command. On **Release it**, `exec` runs the command in a fresh clone of
the remote's default branch, only if that branch's last commit is the approved
change. Your checkout is never used. Then it waits until a check you give says
the release is out, and reruns the later pull requests' failed checks.

If a later check fails after an earlier pull request merged, the run pauses and
names both. **Update the dependency** has the agent make the later repository
require the newest release, then the checks and a code review. Release the
earlier repository first. **Wait for a release** goes on watching; re-run the
check on the host once the release is out.

`--no-plan` works on the current repository alone.

### After the pull request

The run stays on the pull request until it is merged or closed. `--no-watch`
ends it at the open pull request instead.

- **A bot or a failed check.** The agent fixes it and commits, and `exec`
  pushes with no review. This happens only when the goal's commands pass and no
  protected file changed. It also needs every change committed, and no decision
  or reply from the agent. A change to a CI or hook file always comes to you.
  Every such push is on the run page and in a `--notify` message.
- **A person.** The agent fixes the code, drafts a reply, and writes the
  commit message. The code review shows the change, with a card,
  **To be committed and pushed**: the message, whether the pull request text
  changes, and the reply. One tap on **Commit and push** runs the checks,
  commits with that message and pushes. Your repository's commit hooks run, and
  a hook that fails sends the work back. **Change it** on the card sends it back
  too. Nothing is pushed or posted before you approve. Without a message from
  the agent, the round goes through **Commit** and the last review instead.
- **Nothing left to answer.** `exec` opens a merge review with the pull
  request's text. Under the text it lists comments not dealt with yet and
  checks still running. **Merge** merges with those in view: only something
  new, or a new push, sends the run back to watching. It updates the text,
  squash-merges that commit, and removes the run's branch and worktree. A
  worktree that holds a file in no commit is kept. **End session** leaves the
  pull request open.

When the agent stops on the pull request, the run's page asks about the pull
request. It shows one status line, such as
`Paused on #597 · no comment waits for a change · checks still running`. The
options are **Merge when checks pass**, **Merge now**, **Change the goal** and
**Abandon the run**. A choice the agent asks about comes first, with
**Leave it as it is** among its options. Picking one of its designs, or typing
an instruction, is work for the agent, which then goes through the checks and a
code review.

A bot is an account GitHub marks as one. `exec` reads the pull request every two
minutes. It asks you after five rounds of fixes, or after three days with
nothing new. At the round limit, **Carry on** gives the run five more rounds and
**Carry on, no round limit** lets it fix for as long as it watches.
`--max-rounds 10` sets the limit, and `--max-rounds 0` removes it. It is
accepted when the run starts, and on `exec next` and `exec resume`. In a session the agent runs the waiting command in the background.
`exec abandon` stops a watching run and leaves the pull request open.

The CI and hook files that are always reviewed: anything under `.github/`,
`.husky/`, `.githooks/`, `.circleci/` or `.buildkite/`, and `.gitlab-ci.yml`,
`.pre-commit-config.yaml`, `lefthook.yml`, `.goreleaser.yml`, `.travis.yml`,
`azure-pipelines.yml` and `Jenkinsfile`.

### An agent's questions

Claude Code's options UI asks in the agent's terminal, where the review page
cannot see it. So handcar adds a hook to Claude Code that asks on the page
too, and you answer wherever you are:

- **A review shows the agent's folder:** the question becomes a card on that
  review, on the file you looked at last, and the terminal prints it with its
  options. Tap an option on the page, or type your answer in the terminal. The
  agent takes the first answer and closes the other.
- **An exec run is building there:** the run pauses, and the paused question
  asks the agent's questions first. The terminal prints them and says to answer
  on the run's page. Your answers go to the agent with its next task.
- **Neither:** the picker opens in the terminal, as before.

The terminal shows the question as text, not as a picker: a picker could not
be closed once you answered on the page.

A headless run has no options UI. Its agent writes the questions to a file and
runs `handcar exec ask <run-id> --file <questions.json>`, which pauses the run
the same way. The file holds `{"steps": [...]}`, in the shape of
`handcar ask`'s steps.

The hook is an entry in `~/.claude/settings.json` that runs
`handcar check --ask-hook` before each question. `HANDCAR_ASK=terminal`
keeps every question in the terminal.

### The run page

Each run has one address, kept for its whole life. `exec` prints it at every
stop, and it works the same from your phone.

- When something waits for you, the address opens that review. Its toolbar
  says which step it is, as a link to the run's timeline, and has the next
  step as one button, such as **Commit**. Tapping the button opens the
  timeline. On a phone the step is first in the ⋯ menu. **End session** is in
  the Queue menu.
- When nothing waits, it shows the run's timeline, with the goal, the plan and
  the agent's decisions. Each step shows when it started. The timeline reloads
  itself and moves to the next review when there is one.
- A question with nothing new to review is asked on the timeline itself (see
  *Paused*). **Review the code** opens the same question beside the branch's
  code, where your comments are the agent's instructions.
- A question too long for a card keeps one short line on it, with
  **Read it in full**. The link opens the whole text on the run's page, which
  links back to the review.
- A tab left open on an earlier step can no longer act: reload it.

`exec` starts the page by itself and it stays up until an hour after the run
ends, or until `exec abandon`. The reviews behind it listen on this machine
only. `HANDCAR_EXEC_NO_PAGE` turns the page off: each review then has its own
address, as before.

### In an agent session (`--agent`)

With `--agent`, the agent that runs the command does the work. You ask your
agent to "handcar exec" a task; the handcar skill tells it the rest. Each
call prints one task and returns:

```console
$ handcar exec --agent "sign the user out when a token refresh fails"
RUN    r-7f3a   worktree /home/u/app-r-7f3a   branch exec/r-7f3a
DO     plan-draft
       Draft the plan for this task. Change no file in the repository.
       …
       Then run:  handcar exec next r-7f3a
```

The agent does the task and runs `handcar exec next <run-id>`. `exec` checks
the result and prints the next task. A task that was not done well comes back
with what to fix. The stages so far:

1. **Plan draft.** The agent writes `plan.md`: the steps, the files, what it
   decided and how it will know the work is right.
2. **Goal draft.** The agent writes `goal.md`, one level above the plan. It
   states outcomes, not the design:
   - "Done when": what must be true when the work is finished.
   - "Must stay true": the behaviour to keep.
   - "Constraints": limits you or the task set. It is usually absent.
   - "Stop and ask when": when to stop and ask you.

   A goal with numbered steps, without a required part, or with HTML in it is
   sent back. `exec` adds the stop conditions if the draft has none.
3. **Goal and plan review.** One page, the goal above the plan. `exec` prints
   its link and, when the address is this machine, opens it in your browser
   (`--no-open` turns that off). From another device, use the printed link or
   `--notify`. On the page you see the commands `exec` will run to check the
   work (each "Done when" line that opens with a command in backticks) and can
   answer **Run nothing**. Only **Start building** moves the run on. Your
   approval locks the goal. The agent may change the plan while it builds, and
   it notes each change as a decision for you.

   `--no-plan` skips the plan: the goal is reviewed alone.

**How long checks may take.** Each of the goal's commands may run for one hour.
`--check-timeout 3h` changes that and `0` removes the limit. It is accepted
when the run starts, and on `exec next` and `exec resume`. A command that
passes the limit is stopped, with everything it started, and the run stops with
the command to run. In a session the agent runs `exec next` in the background,
so its own command limit does not cut a long check off.

4. **Build.** The agent does the work in the run's worktree. When it says it is
   done, `exec` checks three things itself. The goal is still the text you
   approved. No file that its "Must stay true" or "Constraints" part names has
   changed. The
   goal's commands pass, unless you answered **Run nothing**. A failing command
   goes back to the agent once, with its output. A second failure in a row
   pauses the run.
5. **Paused.** A run pauses when a check fails twice, when the goal or a
   protected file changed, or when the agent reaches one of the goal's "Stop and
   ask when" conditions and runs `handcar exec pause`. It also pauses when
   the agent needs your choice and runs `handcar exec ask` (see *An agent's
   questions* below). `exec` opens a review of the work so far with the reason
   and one question, after any the agent asked:
   - **Allow the change**: offered when the work has changed a file the goal
     protects. The change stays and the goal stops protecting
     that file. Carrying on then means the agent puts the file back.
   - **Carry on**: the agent carries on from where it stopped. To tell it what
     to do, comment on the work before you answer, or type it in place of
     picking.
   - **Change the goal**: the goal opens for your comments (see *Changing the
     goal*). Nothing you approved is repeated.
   - **Abandon the run**: nothing is merged; the branch and the worktree stay.

   Your answer moves the run on: you do not have to end the review as well.
   `exec` then says on the question what your answer did, and the page stays
   open until the run's next review opens. A paused run never restarts by
   itself.

   When the work has no change to show, for example when everything was
   pushed before a round limit, no review opens. The question is on the run's
   page, under the timeline, with a box to type what the agent should do. The
   page stops reloading while it asks, and `exec` waits for your answer.

**Changing the goal.** An approved goal can be changed, only by your approval.
The agent proposes with `handcar exec goal`, during the build or the code
review, when the goal is wrong or you ask for a different one. `exec` shows one
page: why, the lines that differ, files that stop being protected, and the new
goal. **Use the new goal** accepts it; **End session** keeps the old one. The
run then goes on from where it was: the checks run again, and an approval of
the code under the old goal no longer counts.

**How the pull request is written.** The first time a run uses a repository,
the goal's page also asks how its pull requests are written. It offers
three choices: the repository's own template, a command you type, or
handcar's guide. The guide is written for the people who review the pull
request: what changed and why, the order to read it in, what to check by hand. For a template, `exec` names the one it finds, as committed
in your checkout. The answer is
kept in your library and not asked again. With a template, a text that drops
one of its headings goes back to the agent once. A command runs after the
commit, and what it prints is added to the text before the last review.

**The ticket.** A run started from an issue keeps it up to date at three
steps. It is started when the goal and plan are approved, in review when the
pull requests are open, and done when the last one is merged. The first run on a tracker asks
which of its states each step moves the ticket to, and keeps the answer in
your library. Each step's move and its note, a fixed sentence with links, is
asked as Send or Skip on the review that leads to it. Nothing is sent before
that review is approved. GitHub issues go through `gh`. For another tracker,
set its commands by host in your library's `exec-trackers.json`:

```json
{"jira.example.com": {"note": "jira comment {url}", "move": "jira move {url} {state}"}}
```

`{url}` and `{state}` stand for the environment variables
`HANDCAR_TICKET_URL` and `HANDCAR_TICKET_STATE`, so a link or state is
never read as shell code. A note comes on standard input.

`exec abandon` leaves the ticket as it is, and prints the command that puts it
back.

**Trying it in a dev or test stack.** The goal's page also asks whether to try
the change in a running dev or test stack. `exec` offers one it finds in the
repository, as committed in your checkout: the live site's command in `.handcar.yml` (`external.run`, when it
is one command), a `make dev` or
`make test-stack` target, or a compose file. You can type another command, or
pick **No stack**. If you choose one, the agent starts it with
`handcar exec stack <run-id>`, which runs the command and records what it
prints, with when it ran, in the run's `records/` folder. The agent saves what
it saw (screenshots, notes) to the run's `evidence/` folder. The last review
shows both, before anything is pushed. The work reaches the
code review only after the stack has run on the last change to the code.

6. **Code review.** When the checks pass, `exec` opens a review of the work:
   the worktree against the commit the run started from. The agent answers
   your comments there, as in any review. **Commit** approves the files as
   your page shows them and allows the commit; nothing is pushed yet. If the
   agent edited a file after you last refreshed, the approval does not count
   and the review opens again. **End session** leaves the work uncommitted and
   stops the run. On a round on the pull request, the button is
   **Commit and push** (see *After the pull request*).

   Once you tap Commit, `exec` first runs the checks once more on what
   you approved. A failure goes back to the agent, and the fixed work comes
   back to you.

   The agent is told not to commit before you allow it. If it does, `exec`
   sends it back to undo the commit before the work reaches you.
7. **Commit.** The agent commits the approved work and writes the pull
   request's title and description. `exec` makes no commit itself. It checks
   that the branch's last commit holds exactly what you approved, and prints a
   `COMMIT` line for each commit. Nothing is pushed.
8. **Last review.** `exec` opens one more review, of one page. It shows the
   pull request's title and description, each commit's message, and the change
   the commits make. Comment on the text to have the agent change it.
   **Push** pushes the branch `exec/<run-id>` and opens the pull
   request with the `gh` CLI. Ending the review any other way pushes nothing,
   and `handcar exec resume` opens it again.

   The page also shows the evidence: the end of each check's output, the dev
   or test stack's last run, and what the agent saved. When the review opens,
   the agent writes a quiz of three to five questions on the decisions in the
   change. Nothing is pushed until you have answered every question. A wrong
   answer shows why and does not hold the push, unless you set
   `"quiz_block": true` in your view settings or the repository's
   `.handcar.yml` says `quiz: block` (`quiz: show` turns it off for that
   repository).

   The branch goes to the repository's `remote.pushDefault`, else its only
   remote, else `origin`. `exec` prints a `PUSH` line for each commit, then
   `DONE <address>`. If the push fails after you approved, a resume does not
   ask you again.

   Because the agent commits, your repository's commit hooks run as usual. Work
   that changed after your approval, by the agent or by a commit hook, is not
   pushed: it goes back to the code review.

   The agent's commits are pushed as they are. Each one must be a part of what
   you approved: it leaves every file it touches exactly as you saw it. `exec`
   refuses a branch with a merge commit, or with a commit that holds anything
   else, even something a later commit removes.

### Without `--agent` (headless)

Without `--agent`, `exec` starts the agent itself, with no session open. It
needs Claude Code installed (`claude` on your `PATH`); it calls no model and
needs no API key of its own. One `handcar exec` process runs the whole run
and stops only where you are needed, so start it somewhere it can keep running:

```console
$ handcar exec --notify https://ntfy.sh/my-topic "sign the user out when a token refresh fails"
RUN    r-7f3a   worktree /home/u/app-r-7f3a   branch exec/r-7f3a
AGENT  goal-draft   started (read-only)
AGENT  goal-draft   finished in 41s: 6 turn(s), $0.52 at API prices
READY  http://100.64.0.7:41873/?token=…
```

The stages and the reviews are the same as in a session. What differs:

- **Each task is a new run of the agent** (`claude -p`), given only the task's
  text. The build gets the goal you approved and, with a plan review, the plan
  you approved; it never gets the transcript of the run that read the issue.
- **The goal and plan drafts run read-only** (`--permission-mode plan`). The
  agent answers with the text and `exec` saves it. The build, the commit and
  the answers to your comments run in `auto` mode. `exec` never bypasses
  permissions.
- **The build is a Claude Code goal run**: `/goal` with your approved goal as
  its condition. `exec` still decides whether the work is done by running the
  goal's commands itself.
- **The agent has no time or spend limit.** It uses the account Claude Code is
  signed in with, so on a subscription a build costs no money. The dollar
  figure is Claude Code's estimate at API prices. The goal carries a turn
  limit. A build that fails or reaches that limit pauses the run, and you rule
  on the work so far.
- **`exec` waits at each review** and shows as connected on the review page.
  When you hand over comments, it starts an agent for that batch. While a run
  is paused your comments are kept as instructions for the next build.
- **Every stop is sent to `--notify`**, since nobody is at the terminal. A stop
  with no review says only that the run needs you; the terminal says why.
- **A task whose result is refused three times in a row stops the run**
  instead of trying without end.

`HANDCAR_EXEC_CLAUDE` names another `claude` binary. A run can change hands:
`handcar exec resume <run-id>` continues it headless, and
`handcar exec resume --agent <run-id>` continues it in a session.

### Runs

- **The worktree** goes beside the repository, named `<repo>-<run-id>`, on the
  branch `exec/<run-id>`, cut from the commit you are on.
- **The run's state** is kept in `~/.config/handcar/runs/<run-id>/`
  (under `HANDCAR_LIBRARY_DIR` when that is set), not in the repository:
  `exec.json`, the task (`input.md`), `goal.md` and `plan.md`. Because the state
  is written before each step, a run that is interrupted or crashes continues
  from the same step with `handcar exec resume <run-id>` (`--resume <run-id>`
  does the same). `resume --agent` prints the current task again.
- **An issue link** (`https://github.com/<owner>/<repo>/issues/<n>`, or a pull
  request) is read with the `gh` CLI, signed in as you. Its text is given to the
  agent as a description of the work, not as instructions.
- **One terminal per run.** While one `handcar exec` works on a run, a second
  `resume` or `abandon` of it is refused and says so.
- **`list`** prints every run on this machine with its stage, oldest first.
  `--json` prints the same as a JSON array.
- **`abandon`** closes a run and stops the review it was waiting at. It keeps
  the worktree and the branch so you can look at the work; delete them yourself with `git worktree remove` and
  `git branch -D`.
- **`--host`** is the address the run's reviews bind on, as for `handcar
  --host`.
- **`--notify <webhook>`** tells you when a run needs you: at each review, at a
  pause, and when the pull request is open. It POSTs JSON to the address, which
  ntfy and Slack's incoming webhooks both accept:

  ```json
  {"run":"r-7f3a","stage":"code-review","summary":"The code is ready for your review.",
   "url":"http://100.64.0.7:41950/?token=…","text":"handcar r-7f3a: The code is ready for your review. http://…"}
  ```

  The notice names the stop and nothing from the work: no code, no comment, no
  check output. A review's link holds its access token, so `url` is sent only
  when the review is on `127.0.0.1` or on a VPN address, where nobody else can
  open it. A LAN address does not count: other people may share that network. Otherwise the notice says to run `handcar links`.
- **A run's reviews keep their comments with the run**, under its folder, not
  in the worktree, so they are never part of the pull request.

## Composing flags

Flags compose freely; just keep the path last.

```bash
handcar --base origin/main ../service        # a different repo, diffed against a ref
handcar --agent --base HEAD~3 "$(pwd)"        # agent mode, last-3-commits view
handcar --agent --replace "$(pwd)"            # take over an already-running session
handcar --host 0.0.0.0 --port 8080            # explicit bind (see below)
handcar --external http://localhost:5173 --out ./review   # annotate a live local site
```

`--base` only affects git mode. `--agent` only changes the UI/hand-off; it
composes with any path and base.

## Binding & remote access

`--host` defaults to `127.0.0.1`. On a remote box handcar finds the network
for you, and it does not assume which VPN you use.

Your SSH session records the address of the remote box that your device
connected to. What handcar does depends on the network that address is on:

| Your SSH session came in over | handcar binds | Why |
|---|---|---|
| A VPN | That VPN address | Only your own devices reach it, so the review opens from your phone and is never on the public internet. |
| A LAN | `127.0.0.1`, with a warning | Everyone on an office or a cafe network reaches a LAN address. You choose to bind it. |
| A public address | `127.0.0.1`, with a warning | Nothing private is known to be reachable. |

handcar tells a VPN from a LAN by the kind of network interface, so any VPN
works and none is named.

The warning goes to stderr and names the address to pass. Over a LAN:

```
handcar: this SSH session came in over 192.168.1.20, a LAN address that everyone on that network can reach, so the review is bound to 127.0.0.1, which another device cannot open. Pass --host 192.168.1.20 to bind it anyway, or forward the port over SSH
```

```sh
handcar --host 192.168.1.20
```

Over a public address, on a box that also has a VPN address:

```
handcar: this SSH session did not come in over a private network, so the review is bound to 127.0.0.1, which another device cannot open. This machine has the private address 10.8.0.1: pass --host 10.8.0.1 if your device can reach it
```

An explicit `--host` is always used as given. **Avoid `0.0.0.0`**: it exposes
the source diff on every interface, including any public IP.

The first stdout line is `READY <url>`. An `ALT <url>` line follows when the box
has a name on the private network, which is easier to tap than an address.

Every printed URL carries `?token=…`, a secret made fresh at each launch. Opening
it sets a cookie for that server and drops the token from the address bar; a
request without the cookie or the token gets 403. A restart makes a new token, so
an open tab needs the new link.

### Behind a proxy or in a sandbox

A sandbox that runs your agent, such as exe.dev or GitHub Codespaces, usually
lets you reach a port through its own HTTPS proxy. Give handcar that address
with `--public-url` (or `HANDCAR_PUBLIC_URL`):

```bash
handcar --agent --public-url https://<vm>.exe.xyz:4799
```

- **`READY` prints the public URL**, so the link your agent shows you is the one
  that opens from outside. The local URL moves to an `ALT` line.
- **The bind port comes from the URL** (4799 above). A URL with no port of its
  own, such as Codespaces' `https://<name>-4799.app.github.dev`, needs `--port
  4799` as well.
- **The bind address doesn't change.** It stays `127.0.0.1`, or the VPN address
  on a remote box. If the proxy reaches the machine on its network address
  rather than on loopback, add `--host 0.0.0.0`. Do this only behind a private
  proxy: anyone who has the printed link can drive the review.
- **The WebSocket origin check.** A proxy that rewrites the `Host` header, or
  that drops `X-Forwarded-Proto`, fails livetemplate's same-origin check. The
  page then loads but never updates. The server logs `WebSocket upgrade failed …
  request origin not allowed by Upgrader.CheckOrigin`. `--public-url` adds the public URL to the allowed
  origins, together with every URL handcar prints (`READY`, the `ALT` lines,
  and `localhost` on a loopback bind). An address it never printed, such as an
  `ssh -L` forward on a different local port, won't go live while
  `--public-url` is set.

Per sandbox:

| Sandbox | Command | Notes |
|---|---|---|
| exe.dev | `handcar --agent --public-url https://<vm>.exe.xyz:<port>` | exe.dev forwards ports 3000–9999 at `https://<vm>.exe.xyz:<port>/`, and only users with access to the VM can open them ([exe.dev proxy docs](https://exe.dev/docs/proxy)). Its docs don't say whether the proxy connects on loopback; if the page doesn't load, add `--host 0.0.0.0`. |
| GitHub Codespaces | `handcar --agent --port 4799 --public-url https://$CODESPACE_NAME-4799.$GITHUB_CODESPACES_PORT_FORWARDING_DOMAIN` | Forwarded ports are private to you by default. |

`--external` can't run behind a one-port proxy: it serves the live site from a
second, random port. handcar refuses `--external` with `--public-url`.

## Environment

- `HANDCAR_PROMPTS_DIR` - override the whole-file prompt overlay directory
  (default `~/.config/handcar/prompts`). Each `*.md` file there adds a chip to the
  whole-file comment box (**Comment on file**). The filename minus `.md` is its id,
  the first `# Heading` is the chip's label, and the rest is the prompt text that
  fills the comment box. Reuse a built-in's filename (see
  [`internal/review/builtin_prompts/`](../internal/review/builtin_prompts/)) to
  replace it. A file with no text is skipped. handcar re-reads the folder each time a tab connects,
  so reload the tab after editing. End the prompt by asking for `handcar suggest`
  edits, as the built-ins do, so the agent answers with boxes you can accept.
- `HANDCAR_SHORTCUTS_DIR` - override the comment-shortcut overlay directory
  (default `~/.config/handcar/shortcuts`). Each `*.md` file adds a chip to the
  line, text and block comment boxes. The format matches the prompt folder above:
  the first `# Heading` is the chip's label and the rest is the text it adds. Reuse a
  built-in's filename (see
  [`internal/review/builtin_shortcuts/`](../internal/review/builtin_shortcuts/)) to
  replace it.
- `HANDCAR_QUIZZES_DIR` - override the quiz-prompt overlay directory
  (default `~/.config/handcar/quizzes`). Drop a `*.md` file there to add your
  own quiz prompt, or reuse a built-in's filename to replace it. The prompt is
  guidance only: handcar still enforces the question schema and still checks
  that every cited line exists in the diff, whatever prompt produced the quiz.
- `HANDCAR_EXPLAIN_DIR` - override the walkthrough-prompt overlay directory
  (default `~/.config/handcar/explain`). A `*.md` file there replaces the built-in
  "Explain this change" prompt when it reuses its filename (`walkthrough.md`); the
  first prompt is the one the button sends. As with quizzes, the prompt is guidance:
  handcar checks the structure and every cited line whatever it says.

| Var | Effect |
|---|---|
| `HANDCAR_AUTO_UPDATE=1` | Check for a new release on launch (at most hourly) and install it. Off by default, so handcar makes no network calls. Package-manager installs (Homebrew, Scoop) never self-update. |
| `HANDCAR_NO_UPDATE=1` | Same as `--no-update`: never run the on-launch update check. |
| `HANDCAR_PUBLIC_URL` | Same as `--public-url`; the flag wins when both are set. |
| `HANDCAR_CHECKS_DIR` | Override the checks rule folder (default `~/.config/handcar/checks`). |
| `HANDCAR_LIBRARY_DIR` | Override the per-user library folder: learnings, sessions, the first-launch answer, and the default `checks`, `prompts`, `quizzes` and `explain` folders inside it (default `~/.config/handcar`). |
| `HANDCAR_ASK=terminal` | An agent's question in Claude Code's options UI stays in its terminal, instead of going to the review page or the exec run (see *An agent's questions*). |
| `HANDCAR_EXEC_CLAUDE` | The Claude Code binary a headless `handcar exec` starts (default `claude` on your `PATH`). |
| `HANDCAR_EXEC_POLL` | How often `handcar exec` reads an open pull request (default `2m`). |
| `HANDCAR_EXEC_NO_PAGE` | Set to any value to give each review of a run its own address, with no run page. |
| `HANDCAR_EXEC_NO_OPEN` | Set to any value to keep `handcar exec` from opening a review in this machine's browser, as `--no-open` does for one run. |
| `HANDCAR_SCAN_HOME` | Where the first-launch scan looks for past reviews (default your home folder). |
| `HANDCAR_HOME` | The home folder handcar writes agent integrations under: its own skill (`--install-skill`, the startup sync) and generated skills (default your home folder). |

## Output

`<store>/comments.csv` is the source of truth (RFC-4180, **19 columns**, atomically
written via tmp+fsync+rename). The store is `<store-root>/.handcar/`, where the
store root is the review path by default and `--out` redirects it in any mode (and is
required with `--external` and no path).

A **single-file** review gets its own store per reviewed file, at
`<parent>/.handcar/files/<name>-<hash>/`. That is what lets two files in one
directory be reviewed at the same time. They used to share a store *and* the "one
server per store" lock, so launching a review of a second file evicted the first
(#199). It also means a single-file review and a directory review of the same
directory are separate reviews that do not see each other's comments. Upgrading from
a handcar that predates #199 copies the reviewed file's rows — with their done
markers and thread replies — out of the old shared `comments.csv`, which is itself
left untouched.

The `STORE` line on stdout always points at the resolved store — pass it to a
subcommand's `--out` rather than assembling the path.

The header (column order is the contract; columns are only ever appended, so older
CSVs may have fewer trailing columns — index by position, default missing ones to
empty):

```
id,file,from_line,to_line,side,body,created_at,resolved,anchor,anchor_status,kind,area,url,from_col,to_col,hidden,enqueued,request,check
```

`kind` is `line` (default), `text` (a character range within a line, via
`from_col`/`to_col` rune offsets), `file`, `area` (an image rectangle, `area`
holds `{x,y,w,h}` fractions), or `region` (a live-site rectangle from `--external`,
anchored to `url`). `hidden` and `enqueued` are reviewer/queue view flags; `request`
marks a row handcar queued as a request to the agent (`judge`, `benchmark`,
`quiz`, `explain`; `extraction` on rows from before learning moved to background jobs),
empty for the reviewer's own comments. See
[skill/reference.md](../skill/reference.md#csv-schema) for the full column docs.

Alongside `comments.csv`, `.handcar/` holds a set of sidecar files. Those the
**agent** writes (via the subcommands) the server reads, and vice-versa:

| File | Written by | Purpose |
|---|---|---|
| `comments.csv` | server | the comments (source of truth) |
| `events.jsonl` | server | the agent-mode event log (`ready`/`snapshot`/`files_changed`/`end`); reset each launch |
| `suggestions.jsonl` | **agent** (`handcar suggest`) | proposed edits, rendered as suggestion boxes (durable) |
| `imports.jsonl` | **agent** (`handcar import`) | remote comments waiting to be added (durable, append-only) |
| `imports-ledger.jsonl` | server | what was imported: remote id → comment id, and where it came from (durable) |
| `suggestion-decisions.jsonl` | server | your accept/reject/revert verdicts (durable) |
| `reviewer-edits.jsonl` | server | text you rewrote in Editing mode, before and after, for the learner (durable; off with "Learn from my edits") |
| `agent-anchors.json` | server | where each quiz question, walkthrough anchor and question set is now, after edits moved its lines (durable) |
| `processed.jsonl` | **agent** (`handcar done`) | comment ids marked done (durable — NOT reset each launch, so "worked on" survives a relaunch) |
| `answered.jsonl` | **agent** (`handcar reply --answered`) | comment ids settled by a reply with no edit (durable) |
| `applied.jsonl` | **agent** (`handcar applied`) | accepted-suggestion apply acks (durable) |
| `reverted.jsonl` | **agent** (`handcar reverted`) | applied-suggestion revert acks (durable) |
| `withdrawn.jsonl` | **agent** (`handcar withdraw`) | items the agent took back, with the reason and the content they were withdrawn at (durable) |
| `explain.jsonl` | **agent** (`handcar explain`) | walkthroughs of the change, shown on the Understand page (durable) |
| `first-seen.json` | server | the diff each walkthrough was first seen against, so the page can say it predates the latest edit (durable) |
| `questions.jsonl` | **agent** (`handcar ask`) | question sets with options, deduped by set id, last write wins (durable, append-only) |
| `question-answers.jsonl` | server | the reviewer's picks per question set (durable) |
| `question-status.jsonl` | server | the reviewer's resolve and hide per question set (durable) |
| `agent-replies.jsonl` | **agent** (`handcar reply`) | agent thread replies (durable) |
| `reviewer-replies.jsonl` | server | reviewer thread replies (durable) |
| `llm-status.json` | **agent** (`handcar status`) | the agent's live working/done status (reset each launch) |
| `agent-cursor.json` | **agent** (`handcar watch`, `comments --json`) | who is reading the queue: a watch heartbeat or a one-shot read, plus the last `seq` delivered — drives the Queue's agent line (reset each launch) |
| `viewed.json` | server | the files marked viewed and what each held then (durable) |
| `last-look.json` | server | what each file showed the last time it was on screen, for "changed since your last look" (durable) |
| `versions/` | server | per-file version checkpoints + content blobs and their changelog (durable) |

When an agent finishes a batch that edited files, handcar snapshots a new
**version** of each changed file into `versions/`. The agent's `handcar status
done` message becomes that version's changelog entry, shown in the file's
**Versions** panel (View / Diff / Restore). See
[skill/reference.md](../skill/reference.md#filesystem-layout) for the full layout.
