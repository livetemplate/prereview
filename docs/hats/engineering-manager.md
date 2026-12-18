# handcar for engineering managers

You review work you did not write: a change from your team, or a plan before it is built. handcar helps you understand it first.

## What you review

- A change someone else wrote, as a walkthrough in the order a colleague would explain it.
- A quiz on the diff, to check that you understood it.
- A pull request, with its GitHub review comments on the same page.
- A plan from your team, as a rendered doc.

You need the repository on your machine for a change or a pull request. A plan is a doc like any other.

## How you start

If handcar is not installed yet, paste this sentence into your agent:

```
Read https://raw.githubusercontent.com/livetemplate/handcar/main/docs/agent-setup.md, install handcar, then review docs/plan.md with it.
```

After that, say what you want in your own words. For example:

```
walk me through this change with handcar
quiz me on this change with handcar
use handcar to review https://github.com/acme/app/pull/412
review docs/plan.md with handcar
```

The agent prints a link. Open it on your computer or on your phone.

## What the agent does with your comments

1. You follow the walkthrough step by step. Each step shows the lines it is about.
2. You comment on a step, a line or a decision of the plan.
3. The agent answers in the thread, or changes the code or the plan and replies with what it changed.
4. A quiz question you got wrong shows why. You can reply to a question you think is wrong.

How a run stops for your approval is in the [README](../../README.md#how-a-run-works).
