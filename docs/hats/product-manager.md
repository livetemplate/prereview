# handcar for product managers

You review a requirements doc or a spec with your agent, on a page in your browser. You comment where the text is wrong, and the agent fixes it.

## What you review

- A requirements doc, a spec or a brief, as a Markdown file in a folder.
- The same doc after each round of fixes. Each round is kept as a version you can compare or restore.
- Comments your team left on a shared copy, such as a Google Doc or a wiki page, if your agent can read that copy.

handcar works on any folder of documents. You need no code and no terminal.

## How you start

If handcar is not installed yet, paste this sentence into your agent:

```
Read https://raw.githubusercontent.com/livetemplate/handcar/main/docs/agent-setup.md, install handcar, then review docs/prd.md with it.
```

After that, say what you want in your own words. For example:

```
tighten docs/prd.md with handcar
suggest a shorter intro for docs/prd.md with handcar
bring the comments on our Google Doc into handcar
```

The agent prints a link. Open it on your computer or on your phone.

## What the agent does with your comments

1. You click a paragraph, a heading or a table row, or select a phrase, and write a comment.
2. The agent reads each comment when you save it. It edits the doc, and replies under your comment with what it changed.
3. When the agent proposes an edit, you see the text before and after. You accept or reject it.
4. When the agent needs a decision from you, it asks on the page, with options to tap.
5. When the doc reads right, tap Approve. The agent can then upload the doc where your team keeps docs.

![A doc under review on a phone, with one comment under a paragraph](../hat-doc-mobile.png)
