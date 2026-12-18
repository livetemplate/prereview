# handcar for engineers

You review the diff your agent wrote, or you let handcar run the whole loop from a prompt or an issue to a pull request.

## What you review

- The working tree before a commit, as a diff.
- Someone else's pull request, with its GitHub review comments brought in.
- A plan the agent wrote, before it builds anything.
- A run: the goal, the plan, the code and the pull request text, each at its own stop.

One-off work, such as a review, stays on a review page. Work that ends in commits becomes a run in a git worktree of its own, and your checkout is left alone.

## How you start

If handcar is not installed yet, paste this sentence into your agent:

```
Read https://raw.githubusercontent.com/livetemplate/handcar/main/docs/agent-setup.md, install handcar, then review my changes with it.
```

After that, say what you want in your own words. For example:

```
review my changes with handcar
fix https://github.com/acme/app/issues/88 with handcar
use handcar to review https://github.com/acme/app/pull/412
with handcar, write a plan for rate limiting in PLAN-ratelimit.md
```

The agent prints a link. Open it on your computer or on your phone.

## What the agent does with your comments

1. You comment on a line, a range of lines or a phrase of the diff.
2. The agent reads each comment when you save it. It fixes the code, marks the comment done and replies with what it changed.
3. In a run, handcar runs the goal's commands itself after each round. The work reaches you only when they pass.
4. Nothing is committed or pushed until you allow it at the code review and approve the last review.

The stops of a run are in the [README](../../README.md#how-a-run-works). Every command and flag is in the [CLI reference](../cli.md).
