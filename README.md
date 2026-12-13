# handcar

Your agent builds. You review. You take turns until the change ships.

```bash
handcar exec "Retry a failed token refresh once"   # or an issue link
```

handcar drives your coding agent from a prompt or an issue to a pull request.
It stops only where your judgment is needed: the goal, the plan, the code and
the pull request text. Each stop is a review page. You comment right on the
artifact (a diff, a plan, a rendered doc, an image or a running dev site), and
the agent picks up each comment and makes the fix.

Nothing is pushed until you approve the last review. handcar runs on your
machine, works with the agent you already use, needs no API key and makes no
model calls of its own. You can review from your desk or your phone.

<p align="center">
  <img src="docs/hero.gif" alt="A reviewer comments on a Go diff and the agent fixes it; then the reviewer accepts an edit the agent proposes" width="820">
</p>

<p align="center"><sub><em>You comment on the diff, the agent edits the file, the fix appears in the diff, and you resolve it. Then the agent proposes an edit and you accept it.</em></sub></p>

The review page also works on its own. Run `handcar` in a repo, or point it at
any file or folder:

```bash
handcar            # review the working tree
handcar plan.md    # review one file
```

Each comment is saved to `.handcar/comments.csv` and sent to your agent as soon
as you save it. Over time, handcar turns your comments into skills your agents
load, plus checks and judges that test what they write
([the learning loop](#the-learning-loop)).

handcar was called prereview up to v0.43. The `prereview` command, the
`.prereview/` folders and the `PREREVIEW_` variables keep working.

## Use cases

- **Go from a prompt to a pull request.** `handcar exec` takes a prompt or an
  issue, and your agent writes a goal and a plan for you to approve. It builds
  the change in a worktree of its own. Once you approve the code and the pull
  request text, it sends the change the way your team does.
- **Review a change before you commit.** Comment on the diff your agent wrote, and
  it fixes the lines you flagged. Review the working tree, a branch against `main`,
  or the last few commits.
- **Review a plan before the agent builds it.** Open the agent's plan file, comment
  on the steps you disagree with, and the agent revises the plan before it writes
  any code. Tap **Start building** when it reads right, and the agent starts.
- **Edit docs and other prose.** Read a README or a design doc as GitHub renders it,
  comment on a block or a single phrase, and let the prose checks flag filler as
  you read.
- **Check a UI.** Drag a box on a screenshot, a diagram or your running dev site,
  and say what is wrong in that spot.
- **Understand a change you didn't write.** Ask the agent to walk you through it,
  step by step, quiz yourself on the diff, or ask a question in a comment thread.
- **Teach the agent your preferences.** Your comments become lessons, then skills,
  checks and judges, so you don't have to make the same comment twice (see
  [The learning loop](#the-learning-loop)).

## Get started

```bash
curl -fsSL https://raw.githubusercontent.com/livetemplate/handcar/main/install.sh | sh
handcar --install-skill --client=claude   # once: the Claude Code integration
```

Then say `/handcar` in Claude Code, or "review my changes". The agent starts a
review and prints a link; you comment, and it applies the fixes. Run `handcar` on
its own to review without an agent. Homebrew, Scoop and `go install`, plus upgrading
and uninstalling, are in [docs/install.md](docs/install.md).

Or have your agent set it up. Tell it:

> Read https://raw.githubusercontent.com/livetemplate/handcar/main/docs/agent-setup.md and set up handcar.

## A tour

**Find your way around.** The toolbar holds what acts on the whole review: search,
Focus, the Annotations list, Understand, the Library, the Queue and the colour
scheme. Each file's header holds what acts on that file: Preview or Raw, the diff,
whitespace, folding, drawing boxes, its checks and its versions. On a phone, the
**⋯** menu lists the same controls.

<p align="center"><img src="docs/toolbar.png" alt="The desktop toolbar and a file header, each group of controls labelled" width="820"></p>

**Comment on rendered docs.** Markdown and HTML render the way GitHub shows them,
mermaid diagrams included. Tap a block and the comment anchors to its source lines.
Select a word or phrase to comment on just those characters.

<p align="center"><img src="docs/markdown-block.gif" alt="Clicking a rendered Markdown block; the comment anchors to its source lines" width="760"></p>

**Comment on an image or a live site.** Drag a box on an image, or on a running dev
server that handcar proxies with `--external`. Pass a directory too, and one session
reviews the code and the running app, with one queue for both.

<p align="center"><img src="docs/image-area.gif" alt="Dragging a rectangle on an image and saving a comment on that area" width="760"></p>

<p align="center"><img src="docs/external-region.gif" alt="Dragging a box on a proxied live site and saving a comment" width="760"></p>

**Talk it through.** Every comment is a thread. The agent replies to say what it did
or to ask a question, and your answer goes straight back to it. The Queue shows
whether an agent is connected and where each comment stands. When a file is also
published somewhere people comment, such as a GitHub pull request or a Google Doc,
the agent can import those comments into the review.

<p align="center"><img src="docs/thread.gif" alt="A reviewer comments on a retry loop; the agent replies asking a question; the reviewer answers in the thread" width="820"></p>

**Answer the agent's questions with a tap.** When the agent can't go on without a
choice from you, it asks with options instead of a paragraph, and marks the one it
would pick. You tap an answer or type your own, and the agent builds what you chose.

<p align="center"><img src="docs/questions.gif" alt="The agent asks how to handle a failed refresh and offers two options. The reviewer taps one, and the agent replies with what it built." width="820"></p>

**Take the agent's edits.** Ask for suggestions, in your own words or with a
ready-made prompt in the file comment box, and each one appears as a before →
after box you accept or reject. handcar never edits your files: the agent applies
what you accept.

<p align="center"><img src="docs/suggestion.gif" alt="An edit the agent proposes, shown as a before-after box; the reviewer accepts it" width="820"></p>

**Pick between alternatives.** A row of one-tap comments sits under every comment
box. When the choice is yours to make, the agent offers two versions and you pick one.

<p align="center"><img src="docs/alternatives.gif" alt="Selecting a phrase, tapping the Make this shorter chip, and picking one of two alternatives the agent offers" width="760"></p>

**Roll back any agent edit.** Each batch the agent finishes is saved as a version
of the file with the agent's changelog. View it, diff it or restore it.

<p align="center"><img src="docs/versions.gif" alt="The Versions panel with the agent's version and its changelog, then a diff against the original" width="820"></p>

**See every annotation in one list.** **Annotations** lists the comments,
suggestions and questions of every file. Filter it to what is open or to one kind,
and resolve every comment listed with **Resolve all**, which you can undo.

<p align="center"><img src="docs/annotations.gif" alt="The Annotations list across two files, filtered to suggestions, then Resolve all and its Undo" width="760"></p>

**Checks and judges.** Built-in prose checks flag lines as you read, and you can
write your own. A judge is a yes/no rubric your agent answers for the whole file.

<p align="center"><img src="docs/checks.gif" alt="A filler word flagged on its line, the Checks page, and a judge's verdict from the agent" width="760"></p>

**Walk through the change, and quiz yourself on it.** **Understand** asks the agent
to walk you through the whole change in the order it makes sense to read. A step bar
takes you from step to step, file to file. handcar checks every line a step cites,
and lists the changes no step explains as the last step. The agent can group the
steps, fold mechanical changes such as a rename, flag risks, point at the code a
step affects outside the diff, and draw flow diagrams. The Quiz tab asks for
questions about the whole change, each on the lines it asks about.

<p align="center"><img src="docs/understand.gif" alt="The agent's walkthrough grouped by concern, its flow diagram, and the step bar walking the change file to file" width="760"></p>

**Read only what changed.** A file you marked viewed tells you when it changes
again, and a file the agent edited since you last opened it marks the new lines.
Moved code is labelled at both ends, and whitespace-only changes can be hidden.

**Search, themes and your phone.** <kbd>⌘K</kbd> searches file names and contents.
Three colour schemes come in light and dark. On a remote box handcar binds the
VPN address you reached it on, so the same review works from your phone.

<p align="center"><img src="docs/search.gif" alt="The search palette matching text across files and jumping to a hit" width="760"></p>

<p align="center"><img src="docs/themes.gif" alt="Cycling the Solarized, Gruvbox and Catppuccin colour schemes" width="760"></p>

<p align="center"><img src="docs/review-mobile.png" alt="A review on a phone-sized screen, with the Queue and a comment being written" width="390"></p>

The full tour, with every control and shortcut, is [docs/usage.md](docs/usage.md),
which is also built into the app (**⋯** menu, **Usage guide**).

## The learning loop

Each review teaches your agents what you want, so you don't have to repeat a
comment in the next review.

1. **You review.** Your comments, replies and accept/reject decisions are the
   evidence.
2. **A helper agent draws lessons from them.** When your agent goes idle with five
   or more new comments, replies or decisions, handcar passes them to a
   background learner, a helper agent started with the review. It proposes
   lessons, and each one quotes the comments it rests on. handcar never calls a
   model itself. The first time you run it, the learner can also read your past
   reviews.
3. **Lessons become skills, checks and judges.** Accepted lessons (accepted
   automatically unless you turn that off) are written into skills such as
   `learned-writing`, installed for each agent on the machine. A lesson that can
   be checked also brings a checker or a judge.
4. **Your agents are told to use them.** handcar adds a short block naming the
   skills to each agent's memory file, such as `~/.claude/CLAUDE.md`. In Claude
   Code, a hook runs your checks after every edit. The agent's replies,
   suggestions and quiz questions in a review get the skills and checks too.
5. **The agent writes the next change with them.** It loads your lessons and
   checks its own prose before you see it.

<p align="center"><img src="docs/learning.gif" alt="A comment, the notice of a learning added, and the Writing skill it became, with the agents told to use it" width="760"></p>

Every lesson is in the Library, where you can edit, undo or export it, and you can
turn the loop off there. The details are in [docs/usage.md](docs/usage.md#learnings).

## Works with any LLM CLI

Comments are written to `.handcar/comments.csv` and streamed as JSON events. Any
agent that can read the queue (`handcar watch`, or `handcar comments --json`)
and edit files can work through your review.

| Agent | Install | Then |
|---|---|---|
| **Claude Code** | `handcar --install-skill --client=claude` | `/handcar` (live `watch` loop, multi-round) |
| **OpenAI Codex CLI** | `handcar --install-skill --client=codex` | `$handcar` / `/skills` |
| **Gemini CLI** | `handcar --install-skill --client=gemini` | `/handcar` |
| **opencode** | `handcar --install-skill --client=opencode` | `/handcar` or `opencode run --command handcar` |
| **aider** | `handcar --install-skill --client=aider` | `~/.config/handcar/aider/handcar-aider.sh <files>` |
| **cursor-agent** | `handcar --install-skill --client=cursor` | `cursor-agent -p --force "use handcar"` |

Only Claude Code runs the live `watch` loop. The other agents read
`handcar comments --json` once per turn. Per-agent details, what has been tested,
and how to wire up your own agent are in [docs/integrations.md](docs/integrations.md).

## How it's different

Most AI review tools have the model find the problems for you to read. handcar
works the other way: you spot what's wrong, in any artifact, and your agent makes
the fix before you push.

- **AI reviewers** (CodeRabbit, Qodo, pre-commit model hooks) write the review.
  handcar records yours as comments an agent acts on.
- **Team review tools** (Gerrit, Review Board) are multi-person, server-side and
  code-only. handcar is single-user, local, and reviews any artifact.
- **Diff viewers** (lazygit, tig, delta, difftastic) show changes. handcar adds
  anchored comments and hands them to an agent.

Other tools in the same space, worth a look:

- **[crit.md](https://crit.md/)**: review an agent's plans, diffs and running apps
  in the browser, with inline comments and round-by-round diffs. Local, any agent.
- **[diffx](https://github.com/wong2/diffx)**: a local code review tool for the
  coding-agent workflow.
- **[tuicr](https://tuicr.dev/)**: a terminal UI for reviewing a diff. It pushes a
  review to GitHub and other hosts, or copies Markdown for your agent.
- **[parley](https://cloudflavor.io/parley/)**: terminal-first review of local git
  diffs, with threads and AI sessions.

## Docs

- [docs/usage.md](docs/usage.md): everything the UI does.
- [docs/cli.md](docs/cli.md): every flag, subcommand and environment variable, and
  the files a review writes.
- [docs/install.md](docs/install.md): installing, upgrading and uninstalling.
- [docs/integrations.md](docs/integrations.md): each agent's integration.
- [docs/agent-setup.md](docs/agent-setup.md): setup steps for an agent to follow.
- [docs/security.md](docs/security.md): who can reach a review, and what handcar
  reads, writes, connects to and runs.
- [skill/SKILL.md](skill/SKILL.md) and [skill/reference.md](skill/reference.md): the
  protocol the agent follows.

## Development

handcar is built on [livetemplate](https://github.com/livetemplate/livetemplate):
the UI is server-rendered Go. The browser behaviour HTML can't express (text,
area and region selection, deep links, the live-site bridge) is a set of
livetemplate attribute handlers in `handlers/`, registered through the client's
public API.

```bash
git clone https://github.com/livetemplate/handcar
cd handcar
go build .         # the client and handler bundles are committed
# After changing handlers/src: make build-handlers (needs Node; make test-handlers runs jest)
# To vendor a new client: bump @livetemplate/client in handlers/package.json, then make sync-client
./handcar
```

Browser tests use chromedp and headless Chromium: `go test -tags=browser ./e2e/`.
`make screenshots` and `make gifs` regenerate the images in this README.

## License

MIT.
