# Security

prereview is a local web server that you and your coding agent share while you review a change. It trusts your user account. It guards the review against other web pages in your browser, other people on your machine or network, and the files under review. This page lists who can reach a review, what prereview reads, writes, connects to and runs, and what it does not protect.

Line references are to v0.29.1.

## Short answers

- **Works offline.** Every script, stylesheet and font is built into the binary (`internal/assets/assets.go:24`). prereview makes no network call unless you turn updates on.
- **Downloads nothing at startup.** Automatic updates are off unless `PREREVIEW_AUTO_UPDATE=1` is set (`internal/update/update.go:224`). `prereview --update` checks once, on demand.
- **Reports nothing.** There is no telemetry. The only outbound connections are the update check you opt into, the site you name with `--external`, and `--replace` asking the old server for its pid. See [Network](#network).
- **Changes your files only when you restore a version.** Restore version writes the file you restored. Everything else prereview writes goes to its own folders: the review store, the library, the agent skill folders, the cache, and the binary during an update. See [What prereview writes](#what-prereview-writes).
- **28 Go modules are linked.** See [Dependencies](#dependencies).

## Who can reach a review

| Who | Trusted | What stands in the way |
|---|---|---|
| The browser that opened the printed link | Yes | Nothing |
| Your coding agent, and any process running as your user | Yes | Nothing. It can read the review store, `server.pid`, and wherever the agent wrote the server's output. |
| Other web pages in your browser | No | The origin check on WebSocket and HTTP actions (livetemplate v0.25.8 and later, set up at `server.go:138`), and a `SameSite=Strict` cookie (`token.go:93`). |
| Other users on the machine, and others on your private network | No | The launch token (`token.go:81`). prereview binds to `127.0.0.1` unless your SSH session came in over a VPN (`internal/netaddr/netaddr.go:371`). |
| The files under review | No | Repo files are served with `Content-Security-Policy: sandbox` and `nosniff` (`server.go:666`). Dot files and file types off the allowlist are refused, by both the requested name and the file it resolves to (`server.go:676`, `server.go:683`). Reads stay inside the review root (`gitdiff/pathguard.go:20`). git treats every path as a literal name (`gitdiff/gitdiff.go:402`). The HTML preview runs in a sandboxed iframe with no access to prereview's origin. |
| The site behind `--external` | No | The proxy drops prereview's cookies before forwarding (`internal/proxy/proxy.go:70`), and the proxy port needs the token (`server.go:512`). |
| GitHub, for updates | Partly | The download is checked against the release's `checksums.txt` (`internal/update/update.go:468`). It is not signed. |

## The printed link

The link prereview prints carries a token: 32 random bytes, new for each launch, in `?token=` (`token.go:41`).

- **Opening the link sets a cookie.** The server answers with a 303 that sets a cookie and drops the token from the address bar (`token.go:81`). The cookie is `HttpOnly` and `SameSite=Strict`. Its name is `prereview-` plus a hash of the token, so two reviews on one host keep separate cookies.
- **Everything else needs the cookie.** A request without it gets 403. Only the built-in assets and `/_server-pid` are open (`server.go:362`). Tokens are compared in constant time.
- **The token stays out of logs and headers.** Every response sets `Referrer-Policy: no-referrer` (`token.go:128`). When the server's output goes to a file, prereview makes that file readable by you only (`token.go:140`).
- **The HTML preview uses a separate key.** The sandboxed preview iframe gets no cookie, so it loads repo files through `/_files/<key>/`, a second per-launch key that only reads repo files (`token.go:110`). A root-absolute CSS `url(/…)` inside a previewed file isn't rewritten to use the key, so it doesn't load.
- **Markdown shows raw HTML through an allowlist.** A Markdown file's raw HTML renders the way GitHub's preview does. Elements on an allowlist stay (`gitdiff/rawhtml.go:34`), and scripts, styles, iframes, forms, svg and media are dropped with their contents (`gitdiff/rawhtml.go:59`). Attributes are allowlisted too, so no `on*`, `style`, `class` or `id` gets through. A link keeps its `href` only if it is relative, http(s) or mailto, and an image only if it is a repo file.
- **The library review has its own link.** "Edit library" and a row's "Edit" start a child server with its own token and send you to it (`library_http.go:202`).
- **A restart makes a new token.** Tabs from the old server get 403 until you open the new link.

## Where it listens

- **Bind address.** `127.0.0.1` by default (`main.go:259`). On an SSH session, prereview reads the address of this machine that the session came in on. When that address belongs to a VPN, prereview binds it instead (`internal/netaddr/netaddr.go:371`). It tells a VPN by its interface, which is point-to-point, not by a vendor or an address range. For a LAN or a public address prereview stays on `127.0.0.1` and prints a warning that names the address to pass to `--host`. An explicit `--host` is used as given, including `0.0.0.0`.
- **Port.** A random free port unless you pass `--port`, or `--public-url` carries one (`main.go:257`).
- **Allowed origins.** Without `--public-url`, a request must come from the page's own origin. `--public-url` replaces that check with a list: the public URL, the bind address, the private-network address and name, and on a loopback bind `localhost` and `127.0.0.1` (`internal/netaddr/netaddr.go:428`).
- **Extra listeners.** `--external` opens a second listener for the proxy (`server.go:504`). The library review is a separate prereview process on its own random port.

## Network

| Connection | When | What is sent | Where |
|---|---|---|---|
| `https://api.github.com/repos/livetemplate/prereview/releases/latest` | At launch only with `PREREVIEW_AUTO_UPDATE=1`, at most once an hour; or on `--update`. Never for Homebrew or Scoop installs. | A GET with no credentials | `internal/update/update.go:46` |
| The release archive and `checksums.txt`, at the URLs GitHub returns | Only when a newer release exists | GETs. The archive's sha256 must match its line in `checksums.txt`. | `internal/update/update.go:468` |
| The `--external` target | Every request to the proxy port, after the token check | The whole request, including `Authorization` and every cookie except prereview's own | `internal/proxy/proxy.go:70` |
| `http://<recorded address>/_server-pid` | `--replace`, when the pid in `server.pid` is alive | A GET with a 2-second timeout | `server_pid.go:118` |
| Your DNS resolver | At launch, when an SSH session came in over a private address. Also the first time a request, or a link for a webhook, names this machine by a hostname. | A reverse lookup of the machine's own private address, then a lookup of each name returned, to check it leads back. Each has a 2-second limit. | `internal/netaddr/netaddr.go:251` |

No other code opens a connection. git, Vale, the skill sync and the library make no network calls.

A name found by reverse DNS is only as good as the resolver that gave it. Because a resolver you do not control could answer with any name, prereview uses that name for two things only: the named link it prints, and accepting that name in a request's `Host` header. Every request still needs the launch token, whatever name it arrives under.

## What prereview runs

| Program | Purpose | When |
|---|---|---|
| `git` | Lists and diffs files: `ls-files`, `diff`, `rev-parse`, `for-each-ref`, `cat-file -e`, `status --porcelain`. Always with `--literal-pathspecs` (`gitdiff/gitdiff.go:402`). A base ref picked in the browser can't start with `-` (`gitdiff/gitdiff.go:224`). | Repo mode |
| `tailscale status --json` | Finds this machine's name on the private network. It is the one VPN client prereview knows how to ask, and its answer is tried before a reverse DNS record, because it comes from this machine and not from the resolver. A machine without it falls back to reverse DNS (`internal/netaddr/netaddr.go:152`) | With the DNS lookups above |
| `vale` | Runs the repo's own Vale config (`internal/checks/vale.go:69`) | Only after you click Trust for that repo (`internal/review/controller_checks.go:774`) |
| Command checks | Runs the `command:` of a check rule on each checked file (`internal/checks/command.go:44`) | Only rules from the built-ins or your own checks folder may run a command (`internal/checks/rule.go:283`). Rules in a reviewed repo are never loaded. |
| `prereview` (library review) | `prereview --agent --no-update` on the library folder (`library_http.go:202`) | When you click "Edit library", or "Edit" on a row, in the Library |
| `prereview` (after an update) | Re-runs the updated binary with the same arguments | Only after an automatic update at launch |
| The repo's site commands | Each `external.run` command in the repo's `.prereview.yml`, with `sh -c` in the repo. Each gets its own process group, and its output goes to `<STORE>/site.log` (`siterun.go:48`) | Only after you tap Run on the page for that repo and those exact commands (`internal/review/controller_live.go:77`). Ending the review stops them |
| `lsof` (macOS) | Finds a site already running from the repo: listening sockets and their processes' folders (`sitefind_darwin.go`). On Linux the same comes from `/proc` (`sitefind_linux.go:16`) | Any launch without `--external`, `--no-external` or a declared site |

prereview never opens a browser. It runs a shell only for the site commands above, after you trust them.

## What prereview writes

| Location | What | When |
|---|---|---|
| `<review folder>/.prereview/`, or `--out` | The review store: `comments.csv`, `server.pid` and `versions/` (snapshots of the files under review). Beside them: the agent's reply, suggestion, question, walkthrough and done files; your decisions and answers; the import inbox and its ledger; your viewed marks and last looks. A single-file review uses `.prereview/files/<name>-<hash>/` beside the file (`store.go:273`). | At launch, and as you and the agent work |
| The reviewed files | Restore version writes the restored contents, or deletes the file if it didn't exist in that version (`internal/review/controller_versions.go:380`). The path must be a file from the review's own list, its folder must be inside the review root, and it must not be a link (`gitdiff/pathguard.go:48`). | Only when you click Restore |
| The library: `$PREREVIEW_LIBRARY_DIR`, else your config folder's `prereview/` (`internal/library/library.go:37`) | Learnings, sessions, shortcuts, benchmarks, generated skills, your copies of check rules, and the library's own review store. Learning jobs (`learn-jobs.jsonl`), the background learner's heartbeat (`learner.json`), and when you last saw the learnings added for you (`learn-seen.json`). Each running review's printed links, token included, for `prereview links` (`running/*.json`, mode 0600 in a 0700 folder, `links.go`). | As you use the Library, and at launch to record the session. When a review queues a learning job, while a learner waits for one, and when you close the notice. A review's links from its launch until it ends. |
| `ui-prefs.json` in the same config folder, or `$PREREVIEW_UI_PREFS_PATH` (`store.go:194`) | View settings, and the repos whose Vale config you trusted | When you change a view setting |
| Agent folders under `$PREREVIEW_HOME`, else your home folder (`internal/skills/owned.go:22`) | prereview's own skill or command for each agent you installed: `.claude/skills/prereview/`, `.codex/skills/prereview/`, `.agents/skills/prereview/`, `.gemini/commands/`, `.config/opencode/commands/`, `.cursor/rules/`, `.config/prereview/aider/`. Generated `learned-*` skills go into the same agents' skill folders. | `--install-skill`. At every launch, files already installed are refreshed to match the binary (`main.go:408`), unless you've edited them. |
| Agent memory files under the same home: `.claude/CLAUDE.md`, `.codex/AGENTS.md`, `.gemini/GEMINI.md`, and `.config/opencode/AGENTS.md` when it exists | A block between `<!-- prereview:learned-skills -->` markers telling the agent to use the `learned-*` skills. Text outside the markers is never changed, and a block you edited is left alone. Only where the agent's folder exists. | While you have a learned skill and "Tell agents to use these skills" is on; removed otherwise |
| `.claude/settings.json` under the same home | One `PostToolUse` hook that runs `prereview check --hook`. The rest of the file keeps its values and order; the previous bytes go to `settings.json.prereview-bak`. Only when `.claude/` exists. | Same as the memory files |
| Your cache folder's `prereview/` | `update-check.json`, and a marker for the one-time "updates are off" notice | At launch and on `--update` |
| The prereview binary | Replaced by a verified download, through temporary files in the binary's folder; deleted by `--uninstall`. Neither happens for Homebrew or Scoop installs. | `--update`, an automatic update, or `--uninstall` |
| The file the server's output goes to | Made readable by you only, because the output carries the link (`token.go:140`). A pipe or terminal is left alone. | At launch |
| The system temp folder | The page templates, in a folder only you can read, removed at exit | At launch |

Two side effects come from other programs. `git status --porcelain` may refresh `.git/index`, which is git's normal behaviour. Vale and command checks can write whatever their own configuration tells them to.

## What prereview reads

- **The review root.** The files under review, through git in a repo. Every path the browser sends must resolve inside the root (`gitdiff/pathguard.go:20`). A single-file review is confined to that file's folder, not to the file.
- **Past reviews, the first time you launch.** prereview walks your home folder, six levels deep, for `.prereview` stores to offer as learnings (`internal/library/extract.go:16`, `internal/library/scan.go:25`). It skips `node_modules`, `.git`, caches, `vendor` and similar folders, and reads each store's comments, replies, suggestions and decisions. It runs again only when you open that offer in the Library. `$PREREVIEW_SCAN_HOME` changes where it looks.
- **Agent folders, at every launch.** It checks for prereview's own files in the agent folders listed above, so it can refresh them. The Library's Skills tab also reads other skills' `SKILL.md` files in those folders.
- **Its own folders.** The library, `ui-prefs.json`, and the cache.
- **Your git configuration**, through git, as git always does.

## Dependencies

prereview links these 28 modules, from `go list -deps -f '{{with .Module}}{{.Path}} {{.Version}}{{end}}' . | sort -u`, leaving out prereview itself:

```
aead.dev/minisign v0.2.0
github.com/alecthomas/chroma/v2 v2.24.1
github.com/cespare/xxhash/v2 v2.3.0
github.com/dgryski/go-rendezvous v0.0.0-20200823014737-9f7001d12a5f
github.com/dlclark/regexp2 v1.12.0
github.com/gabriel-vasile/mimetype v1.4.12
github.com/google/uuid v1.6.0
github.com/go-playground/locales v0.14.1
github.com/go-playground/universal-translator v0.18.1
github.com/go-playground/validator/v10 v10.30.1
github.com/gorilla/websocket v1.5.3
github.com/hexops/gotextdiff v1.0.3
github.com/json-iterator/go v1.1.12
github.com/leodido/go-urn v1.4.0
github.com/livetemplate/livetemplate v0.25.8
github.com/minio/selfupdate v0.6.0
github.com/modern-go/concurrent v0.0.0-20180228061459-e0a39a4cb421
github.com/modern-go/reflect2 v1.0.2
github.com/redis/go-redis/v9 v9.17.2
github.com/yuin/goldmark-emoji v1.0.6
github.com/yuin/goldmark-highlighting/v2 v2.0.0-20230729083705-37449abec8cc
github.com/yuin/goldmark v1.8.2
golang.org/x/crypto v0.47.0
golang.org/x/net v0.49.0
golang.org/x/sys v0.40.0
golang.org/x/text v0.38.0
golang.org/x/time v0.14.0
gopkg.in/yaml.v3 v3.0.1
```

Two of them are linked but never used at runtime. `minisign` comes in with `minio/selfupdate`; prereview passes no signature verifier. `go-redis` comes in with livetemplate, which only connects to Redis when an app hands it a client, and prereview never does.

## What is not protected

- **Anyone with the link can drive the review.** The token is the access check. Treat the link like a password: it works until the server stops.
- **Processes running as you are trusted.** They can read the link from the terminal or the log file it went to, and the review store.
- **`prereview exec` guards against an agent's mistakes, not against a hostile agent.** A run stops at your approval of the goal and the plan. It takes only the text you approved: the review records its hash, and an edit after your approval stops the run. An approval given while the page shows an older version of the file vouches for nothing, and also stops the run. For the code, the approval is held as the exact git tree of the work: every file's content and mode, and every deletion. Approving the code commits and pushes nothing: the code review asks whether the agent may commit, with no default, and without your answer the run stops. `exec` makes no commit itself. The agent commits once you allow it. Nothing is pushed until you approve a last review, which shows the pull request text, each commit's message and the change. The commit messages and the change are shown as plain text in code blocks, so nothing the agent wrote there can be drawn as a heading or hidden. A pull request text is refused when it holds HTML or a link definition outside a code block, because a page can hide those or draw them as something else. The last review also shows the remote's name and address, and the push is sent to that address. The remote must be one the repository has, and its address must be one git sends to itself, not through a helper program. The push still runs your pre-push hook and uses the repository's SSH and proxy settings. An agent that rewrote those could redirect it, which is the hostile agent this section already says `exec` does not stop. If the name or the address changes after you approve, nothing is pushed and the review opens again. `exec` then pushes only when the branch's last commit is that tree, sent by its id, and the commits are still the ones that review showed. Every commit on the branch must leave each file it touches exactly as you approved it, so the pushed history holds nothing you did not see; a merge commit is refused. `exec` cannot tell whether the agent skipped a commit hook; the goal's checks are what it enforces. A link or a submodule in the change cannot be approved this way, and stops the run. It runs only the commands in the approved goal. But the agent runs as you. An agent that set out to cheat could write the approval record or the run's state itself, as it could run any command without `exec`. What limits that is your agent's own permission settings, not prereview.
- **A headless `prereview exec` runs an agent unattended.** Without `--agent`, `exec` starts Claude Code in `auto` permission mode for the build, the commit and the answers to your comments, in the run's worktree. The worktree limits what the agent edits, not what it runs: its own permission settings and classifier decide that. The run that reads the task, which someone else may have written, is read-only, and the build gets only the goal and plan you approved. One run comes earlier than that. When you comment on the goal or the plan, the agent that answers runs in `auto` mode before you have approved. It gets your comments and the draft, not the task's text. Every agent `exec` starts can also write the run's folder, where the reviews keep their records. So a headless run has the same limit as a session: it guards against mistakes, not against a hostile agent. Each run of the agent is limited to 45 minutes and 5 USD.
- **The goal changes only with your approval.** The agent can propose a new one. The page you approve is checked again against that goal, so its summary cannot differ from what is accepted. A protected file that changed stays protected against its first approved content, unless the new goal stops naming it, which the page says.
- **A run's page is one long-lived address.** It binds like a review does, to this machine or your private network, and needs its own token, kept in a private file in the run's folder. A request that changes something, or opens a socket, must also come from the page's own origin. Each review behind it is reached under its own path, so a tab left on an earlier step is refused rather than passed to the current one.
- **One kind of push has no review: a fix that only answers a bot or a failed check.** Any account GitHub marks as a bot counts. Its text reaches an agent that can edit and commit, so a bot that quotes a stranger's words carries them in. The goal's commands and protected files bound what is pushed, and CI and hook files are always reviewed. A weakened test can still get through. The push is never forced, goes only to the address you approved, and is announced. The merge page shows every such commit before you approve the merge. `--no-watch` turns the whole loop off.
- **A run can read the repositories beside yours.** While planning, the agent reads the workspace, which is the folder you run in or the one holding your repository. It changes only the repositories the plan lists, after you approve that list. Run from a narrow folder if others there are private from the agent.
- **`prereview exec` runs commands from the goal.** Each "Done when" line that opens with a command in backticks is run on your machine, with your environment, after each round of work. The goal is drafted by the agent, possibly from an issue someone else wrote. The commands are shown on the goal when you review it, and answering **Run nothing** there stops them from running.
- **A previewed HTML file can read its files key.** The preview's own scripts can read the key from the page's `<base>` and send it elsewhere. With it, anyone who can reach the server's port can read the repo files prereview would serve (allowlisted types, no dot files) until the server stops. The key doesn't reach the review page, its actions or its socket.
- **Updates are checked, not signed.** The checksum guards against a corrupt download, not against a compromised release or GitHub account. Updates are off by default.
- **Site commands you trusted run as you.** Once you tap Run, the repo's `external.run` commands start with your environment on every review of that repo, until their text changes. The trust covers the text only: a command that runs the repo's own code, such as `go run ./cmd/site` or `npm run dev`, runs whatever that code is on the branch you review later. Read them before you trust them, and decline on a branch you don't trust. A command that starts a daemon outside its process group keeps running after the review.
- **`--external` forwards everything to its target.** That includes `Authorization` headers and the target's cookies, to any http or https host you name. It also strips the target's framing and CSP headers so the page can render inside the review. Point it only at a site you would open yourself.
- **Learnings can reach your skills without a click.** With "Accept automatically" on (the default), what the background learner proposes for a learning job is accepted at once and installed in every agent's `learned-*` skills. The learner reads review stores, which also hold text agents wrote, so a misleading record can become an instruction. Only a job's learnings skip the click, and only from the stores the job names; imported learnings always wait. The notice that announces them has Undo, and turning the option off makes each one wait for you.
- **The hook runs whatever `prereview` is first on your `PATH`.** Claude Code runs it after every Write or Edit, in every project. Something that can put a `prereview` ahead of yours on `PATH` already runs as you.
- **Command checks run with your environment** on every file they check. Only rules you or prereview wrote can run one.
- **A LAN address is never bound by default.** A LAN is private but shared: everyone on an office or a cafe network reaches the same address. The connection is plain HTTP, so someone who can read that network's traffic can read the launch token. When your SSH session came in over a LAN, prereview stays on `127.0.0.1` and the warning names the address. You can bind it with `--host`, or keep `127.0.0.1` and forward the port over SSH:

  ```sh
  prereview --port 4799
  ssh -L 4799:127.0.0.1:4799 you@remote-box   # on your own machine, then open http://127.0.0.1:4799
  ```
- **There is no TLS.** A VPN encrypts the connection itself. On a LAN, or anywhere else, it is plain HTTP, and the cookie has no `Secure` flag. `--host 0.0.0.0` puts the review on every network the machine is on.
- **Older versions are exposed.** Before v0.29.0, any web page could run a review action over HTTP, because only the WebSocket checked the origin. Before v0.29.1, a link inside the repo with an allowed name could serve a file that would otherwise be refused. Upgrade to v0.29.1 or later.
