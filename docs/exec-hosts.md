# Git hosts for `prereview exec`

`prereview exec` needs git, and nothing else. What happens after it sends a
change depends on what serves the repository's git host. That is found once
per repository, confirmed by you, and kept.

## How the host is found

The first time a run sends from a repository, the agent that drafts the plan
looks for what your team already uses. It checks the push remote's host, the
CLIs that are installed and logged in (`gh`, `glab`, `tea`, `git-review`, a
company's own), the MCP servers and skills it can use, and the contributing
docs. It adds a "Git host" part to the plan with one proposal and what it found:

````markdown
## Git host

Kind: program
The acme CLI is installed and logged in as you, and the remote is on
git.acme.example.

```sh
#!/bin/sh
# answers prereview's host requests with the acme CLI
...
```
````

The goal and plan page asks which adapter to use, with that proposal
recommended. The other choices are `gh`, when it serves the remote, and no
host. Your answer is kept in your library's `exec-repos.json`, under the
repository's remote, as `"host"`. Later runs ask nothing.

A run with `--no-plan` asks nothing: it uses `gh` when `gh` serves the remote,
and otherwise no host.

## The four kinds

| Kind | What it is | What the run does after the send |
|---|---|---|
| `gh` | The gh CLI, for github.com and any host `gh` is logged in to | Opens a pull request, watches it, fixes what is said, offers the merge |
| `program` | A program the agent wrote around a CLI, approved by you | The same, through the program |
| `agent` | The agent, through one MCP server | The same, through the agent, read every 15 minutes |
| `none` | Git alone | Pushes the branch and watches it with git; never merges |

### A program

You approve the program's full text on the plan page, where the question shows
its SHA-256. `exec` keeps that text in your library under its hash, not in the
repository, and runs only that exact content:

- with no shell, from the run's worktree;
- with the request as its one argument and its input as JSON on stdin;
- with a time limit of 2 minutes, after which it and everything it started
  are stopped.

If the kept file changes, it is not run, and the next run asks again.

### The agent

When only an MCP server reaches the host, the agent is the adapter. The plan
names the server and its tools that only read a pull request, its comments and
checks. Each request is one `claude -p` with no built-in tools, from an empty
folder, with only your user settings:

- a read, which runs on its own every 15 minutes, may use only those read
  tools. If your own or your organization's Claude Code settings allow any
  other MCP tool, the read is refused, since their rules would add to its
  list;
- the other requests come at steps you approved, and may use the server's
  tools.

Any other tool is refused. Its answers come from a model, so they count for
less:

- no comment or failed check counts as a bot's, so no fix is pushed without
  your review;
- a merge it reports counts only once git shows the change on the base
  branch;
- a head the run did not push stops the run, as with any host.

Outside a read, the agent can use every tool of that server, so text on a pull
request could ask it to act. It is told the host's text is data, not
instructions.

### No host

The run pushes the branch and checks the remote with git:

- if the base branch moved on and clashes with the change, the run merges it
  in, as with a host;
- when the base branch holds the change, as the pushed commit, a merge of it,
  or a squash with the same patch, the run removes its worktree and branches;
- if the branch is deleted from the remote and the base does not hold the
  change, the run ends and keeps the worktree.

## The contract

A program answers these requests. The agent answers the same ones. Each answer
is JSON with exactly these fields; anything else stops the run.

| Request | Input | Answer |
|---|---|---|
| `open` | `{"remote", "branch", "title", "body"}` | `{"url"}`, the same url when the branch has one already; `remote` is where the branch was pushed |
| `read` | `{"url"}` | `{"state": "open" \| "merged" \| "closed", "head", "items": [Item], "failing": [string], "pending": bool}` |
| `comment` | `{"url", "body"}` | `{"key"}` |
| `edit` | `{"url", "title", "body"}` | `{}` |
| `merge` | `{"url", "head", "subject"}` | `{}`; refuse when the request no longer holds `head` |
| `rerun` | `{"head"}` | `{}`, or `{"unsupported": true}` |

An `Item` is `{"key", "author", "bot": bool, "body", "path", "line"}`:

- `key` changes when a comment is edited, so an edit is seen again;
- `bot` is the host's own mark on the account, never a guess from a name;
- `path` and `line` are set for a comment on a line.

A program runs in the worktree, so it can read the base branch there.

## Changing the answer

Edit or remove the repository's `"host"` in `exec-repos.json` in your library
(`~/.config/prereview` by default). With it removed, the next run asks again.
