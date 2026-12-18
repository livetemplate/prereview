# handcar

**Refine your agent's work without holding it all in your head.**

<p align="center">
  <img src="docs/hero.gif" alt="The same review page on a doc, a plan, a running site and a diff, with a comment or a question on each" width="760">
</p>

```
"tighten docs/prd.md with handcar"
```

handcar gives your agent UI tools that cut the mental load of refining its
work. Whatever the agent made opens in your browser: a doc, a roadmap, a plan,
a design, a running site or a diff.

You converse with the agent on the exact line, phrase or region, and refine
different parts of the work in parallel. In each thread it suggests a change,
asks for guidance or explains what it did.

handcar learns your judgment from those conversations, and the agent applies it
to new work.

You start it with a sentence in your agent session, like the one above. It
works on a folder of documents as well as on code.

When the work is code, handcar can also run the loop from an issue to a pull
request, with a stop wherever your judgment is needed. It runs on your machine,
needs no API key, and pushes nothing until you approve.

## Use cases

Pick the hat you wear for this task, and tell your agent what you want in your own words. The sentences below are examples. A folder of documents is enough: you need no code and no terminal.

### Product manager

You review a requirements doc or a spec, as the rendered page and not as its source.

**Tighten a requirements doc or a spec.** Say `"tighten docs/prd.md with handcar"`. Comment on a block or a phrase of the rendered doc. When it reads right, the agent can upload it where your team keeps docs.

<p align="center"><img src="docs/markdown-block.gif" alt="A comment on a block of a rendered doc" width="820"></p>

**Take or refuse each edit.** Say `"suggest a shorter intro for docs/prd.md with handcar"`. The agent shows each change as a before and an after, and you accept or reject it.

<p align="center"><img src="docs/suggestion.gif" alt="An edit the agent proposes, shown inline before and after" width="820"></p>

Your team comments on a shared copy, such as a Google Doc or a wiki page? Say `"bring the comments on our Google Doc into handcar"`. If your agent can read that copy, its comments show on the same page, and the agent works on them like yours.

[More for product managers](docs/hats/product-manager.md)

### Project manager

You review a roadmap, a timeline or a status report before it goes to the team.

**Review a roadmap, a timeline or a status report.** Say `"review the Q3 roadmap with handcar"`. Comment on a row of a table, a paragraph or a phrase, and the agent updates the doc.

<p align="center"><img src="docs/roadmap.gif" alt="A comment on one row of a roadmap table" width="820"></p>

When the agent needs a date or an owner from you, it asks on the page, with options to tap.

[More for project managers](docs/hats/project-manager.md)

### Designer

You review what a person sees: a running page, a mockup or an image.

**Check a running page.** Say `"use handcar on my site at localhost:3000"`. Drag a box on the running page, and say what is wrong in that spot.

<p align="center"><img src="docs/external-region.gif" alt="A box drawn on a running site, with a comment" width="820"></p>

**Review a mockup or an image.** Say `"review mockups/home.png with handcar"`. Drag a box on the image, and comment on that area.

<p align="center"><img src="docs/image-area.gif" alt="A box drawn on an image, with a comment" width="820"></p>

[More for designers](docs/hats/designer.md)

### Engineer

One-off work, such as a review, stays on a review page. Work that ends in commits becomes a run, and the agent asks you first when it can't tell which you want. [How a run works](#how-a-run-works) is below.

**Fix an issue or build a feature.** Say `"fix https://github.com/acme/app/issues/88 with handcar"`. Your agent writes a goal and a plan for you to approve, and builds the change in a worktree of its own. Once you approve the code, it sends the change the way your team does.

<p align="center"><img src="docs/stop-goal-plan.png" alt="The goal and plan page of a run, with the commands that check the goal" width="820"></p>

**Review a change before you commit.** Say `"review my changes with handcar"`. Comment on the diff your agent wrote, and it fixes the lines you flagged.

<p align="center"><img src="docs/annotations.gif" alt="Comments on a diff, each with the agent's answer" width="820"></p>

**Review someone else's pull request.** Say `"use handcar to review https://github.com/acme/app/pull/412"`. Its comments come in, and you read the whole change on one page.

<p align="center"><img src="docs/pr-review.png" alt="A pull request's GitHub review comments on its diff" width="820"></p>

**Write a plan, then build it.** Say `"with handcar, write a plan for rate limiting in PLAN-ratelimit.md"`. Comment until it reads right, then tap Implement it. The work becomes a run that keeps the plan you approved.

<p align="center"><img src="docs/questions.gif" alt="The agent asks a question with options on its plan" width="820"></p>

[More for engineers](docs/hats/engineer.md)

### Engineering manager

You review work you did not write: a change from your team, or a plan before it is built.

**Understand a change you didn't write.** Say `"walk me through this change with handcar"`. Follow the walkthrough step by step, or quiz yourself on the diff.

<p align="center"><img src="docs/understand.gif" alt="A walkthrough of a change, step by step" width="820"></p>

A plan from your team is a doc like any other. Say `"review docs/plan.md with handcar"`, and comment on the decisions you disagree with.

[More for engineering managers](docs/hats/engineering-manager.md)

## The review page

Every stop is the same page. It also works on its own: run `handcar` in a repo,
or point it at a file or folder. Each comment is saved to
`.handcar/comments.csv` and sent to your agent as soon as you save it.

**Comment on a line or a phrase.** Your agent replies in the thread and marks
what it fixed.

<p align="center"><img src="docs/thread.gif" alt="A comment thread between the reviewer and the agent" width="820"></p>

**Accept or reject edits.** The agent proposes a change and you take it with
one tap.

<p align="center"><img src="docs/suggestion.gif" alt="An edit the agent proposes, shown inline before and after" width="820"></p>

**Answer questions with options.** When the agent needs a decision, it asks on
the page.

<p align="center"><img src="docs/questions.gif" alt="The agent asks a question with options" width="820"></p>

**See each round.** Every round of fixes is a version you can compare or
restore.

<p align="center"><img src="docs/versions.gif" alt="A file's versions, one per round of fixes" width="820"></p>

## Install

Paste this sentence into your agent, in any app that runs an agent on your own
machine:

```
Read https://raw.githubusercontent.com/livetemplate/handcar/main/docs/agent-setup.md, install handcar, then review my roadmap.md with it.
```

The agent installs handcar and opens the review page. You type no command.

In Claude Code you can install the plugin instead. Type these two lines in the
chat:

```
/plugin marketplace add livetemplate/handcar
/plugin install handcar@handcar
```

<details>
<summary>From a terminal</summary>

```bash
curl -fsSL https://raw.githubusercontent.com/livetemplate/handcar/main/install.sh | sh
handcar --install-skill --client=claude
```

```bash
brew tap livetemplate/handcar https://github.com/livetemplate/handcar
brew trust --formula livetemplate/handcar/handcar
brew install livetemplate/handcar/handcar
```

```powershell
irm https://raw.githubusercontent.com/livetemplate/handcar/main/install.ps1 | iex
```

```powershell
scoop bucket add handcar https://github.com/livetemplate/handcar
scoop install handcar/handcar
```

</details>

handcar was called prereview up to v0.44;
[how an install moves across](docs/install.md#from-prereview).

## How a run works

This part is for work on code.

Most work is one-off. Your agent opens a review page when it needs your
judgment, as in the use cases above, and that is all.

Work that ends in commits becomes a run. Your agent starts one when it sees
commits coming, and asks you when it can't tell. A run is one change, on its own
branch in a git worktree of its own, and your checkout is left alone. It moves
through these stops:

<p align="center"><img src="docs/run-timeline.gif" alt="A run, stop by stop: the prompt, the goal and plan page, the build, the code review, the last review, and the pull request" width="820"></p>

| Stop | Who | What happens |
|---|---|---|
| Prompt | You | A sentence, or a link to an issue. |
| Goal | Agent | What done means, and the commands that check it. You approve it on a review page. |
| Plan | Agent | The steps and the house rules it will follow. You approve it, or comment and it revises. |
| Build | Agent | The agent works until the goal's commands pass. handcar runs them itself to decide. |
| Review | You | You comment on the diff, and the agent answers each comment. You approve the code and the pull request text. |
| Send | You | The change goes out the way your team sends changes: a pull request, or your own commands. |

## Stops and notifications

A run waits for you at the goal, the plan, the code and the last review before
anything is pushed. It also stops when a build fails or reaches its turn limit,
so you rule on the work so far. Each stop prints a link, and can also post it to
a webhook such as an ntfy topic, which reaches your phone. The flag is
`--notify`, in the [CLI reference](docs/cli.md).

## Works with your agent

| Agent | Install | Review page | Whole run |
|---|---|---|---|
| Claude Code | `handcar --install-skill --client=claude` | Tested end to end | Tested, headless or from a session |
| opencode | `handcar --install-skill --client=opencode` | Tested end to end | From a session, not tested |
| aider | `handcar --install-skill --client=aider` | Tested end to end | No |
| Codex CLI | `handcar --install-skill --client=codex` | Skill loads; fixes not tested | From a session, not tested |
| Gemini CLI | `handcar --install-skill --client=gemini` | Command loads; fixes not tested | From a session, not tested |
| cursor-agent | `handcar --install-skill --client=cursor` | Installs; not run | Not tested |

Details for each agent are in [docs/integrations.md](docs/integrations.md).

## What it is not

- **Not a hosted service.** It runs on your machine and is reached on this
  machine or your private network.
- **Not a model client.** It needs no API key and makes no model calls. Your
  agent does the work, on the account it already uses.
- **Not a chat bot.** You talk to the agent through comments on what it made.
- **Not tied to GitHub.** A run needs git, and sends the change the way your
  team does. A folder of documents needs neither.

## Vision and roadmap

Today handcar covers code, plans, docs, designs and running sites. Agents will
do more kinds of work than these, and each kind needs its own way to be checked
and refined.

handcar aims to give the agent the right UI tool for each kind, so that one
person can direct many agents without carrying the work in their head. Over
time it should know your judgment well enough to apply it before you look.

The roadmap is in the [issues](https://github.com/livetemplate/handcar/issues).

