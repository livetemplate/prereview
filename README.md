# handcar

**An agent loop with human checkpoints.**

<p align="center">
  <img src="docs/hero.gif" alt="A reviewer comments on a Go diff, the agent fixes it, and the reviewer accepts an edit the agent proposes" width="820">
</p>

```bash
handcar "Fix the crash when a guest checks out with an empty cart"
```

handcar gives your coding agent a review page for anything that needs your
judgment: a diff, a plan, a rendered doc, an image or a running site. You
comment on a line, a phrase or a region, answer its questions, and accept or
reject its edits. The agent acts on each one.

When the work ends in commits, handcar runs the loop. It drives the agent from
your prompt or an issue to a pull request, and stops only where your judgment
is needed.

Nothing is pushed until you approve the last review. It runs on your machine,
needs no API key and makes no model calls of its own.

## Use cases

Tell your agent what you want, in your own words. One-off work, such as a review, stays on a review page. Work that ends in commits becomes a run with the stops below, and the agent asks you first when it can't tell which you want.

**Fix an issue or build a feature.** Say `"fix https://github.com/acme/app/issues/88 with handcar"`. Your agent writes a goal and a plan for you to approve, and builds the change in a worktree of its own. Once you approve the code, it sends the change the way your team does.

<p align="center"><img src="docs/stop-goal-plan.png" alt="The goal and plan page of a run, with the commands that check the goal" width="820"></p>

**Review a change before you commit.** Say `"review my changes with handcar"`. Comment on the diff your agent wrote, and it fixes the lines you flagged.

<p align="center"><img src="docs/annotations.gif" alt="Comments on a diff, each with the agent's answer" width="820"></p>

**Review someone else's pull request.** Say `"use handcar to review https://github.com/acme/app/pull/412"`. Its comments come in, and you read the whole change on one page.

<p align="center"><img src="docs/pr-review.png" alt="A pull request's GitHub review comments on its diff" width="820"></p>

**Write a plan, then build it.** Say `"with handcar, write a plan for rate limiting in PLAN-ratelimit.md"`. Comment until it reads right, then tap Implement it. The work becomes a run that keeps the plan you approved.

<p align="center"><img src="docs/questions.gif" alt="The agent asks a question with options on its plan" width="820"></p>

**Edit docs and other prose.** Say `"tighten docs/onboarding.md with handcar"`. Comment on a block or a phrase of the rendered doc. When it reads right, the agent can upload it where your team keeps docs.

<p align="center"><img src="docs/markdown-block.gif" alt="A comment on a block of a rendered doc" width="820"></p>

**Check a UI.** Say `"use handcar on my dev site at localhost:3000"`. Drag a box on the running page, and say what is wrong in that spot.

<p align="center"><img src="docs/external-region.gif" alt="A box drawn on a running site, with a comment" width="820"></p>

**Understand a change you didn't write.** Say `"walk me through this change with handcar"`. Follow the walkthrough step by step, or quiz yourself on the diff.

<p align="center"><img src="docs/understand.gif" alt="A walkthrough of a change, step by step" width="820"></p>

## How a run works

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
- **Not tied to GitHub.** It needs git. A run sends the change the way your team
  does.

## Install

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
scoop bucket add handcar https://github.com/livetemplate/handcar
scoop install handcar/handcar
```

Or tell your agent: "Read
https://raw.githubusercontent.com/livetemplate/handcar/main/docs/agent-setup.md
and set up handcar." handcar was called prereview up to v0.44;
[how an install moves across](docs/install.md#from-prereview).
