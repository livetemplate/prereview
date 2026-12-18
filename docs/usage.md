# Using handcar

**handcar** is a local review tool. You read a diff, or any files, Markdown,
images or a live local site, in the browser and leave comments, and your coding
agent acts on them. Everything is local — comments live in a plain
`.handcar/comments.csv` next to what you're reviewing. No account, no cloud.

This page is a quick tour of the app. Press <kbd>?</kbd> anytime for the full
list of keyboard shortcuts.

Your own prompts, checks, shortcuts and learnings live in one library folder:
`~/.config/handcar` on Linux and `~/Library/Application Support/handcar` on
macOS (`HANDCAR_LIBRARY_DIR` moves it). The paths below use the Linux form.

## One-off work, or a run

You tell your agent what you want, and it picks one of two ways to work.

- **One-off:** the agent opens review pages as the work needs them. This is
  how reviewing a pull request, answering comments or writing a doc goes.
- **A run:** for work that ends in commits, the agent starts `handcar exec`.
  The run has its own worktree and branch, and stops for you at the goal, the
  plan, the code and the last review.

The agent upgrades one-off work to a run when it sees commits coming, and keeps
what was done so far: the worktree, the uncommitted changes and a plan you
approved. When it can't tell which you want, it asks. Say "I'll finish this
myself" and it goes back to one-off, keeping the worktree and branch. You can
also start a run yourself, with `handcar "<the task in a sentence>"` or
`handcar exec`; the
[CLI reference](cli.md#drive-an-agent-handcar-exec) has every flag.

## Reviewing

**Comment on a line.** Tap a line to anchor a comment; tap another line to
extend the range, or tap the first again to reseat it. Type, then **Save**. The
gutter numbers are permalinks — the URL hash tracks your selection, so you can
copy the link to reopen or share exactly what you were looking at.

**Comment on part of a line.** Select a word, phrase or multi-line span by
dragging with a mouse, long-pressing on a phone, or with the keyboard caret, and a
floating **Comment** button appears. The comment anchors to exactly those
characters, and the span stays highlighted when you come back to it.

**Comment on a whole file** with the **Comment on file** button — useful for
binary, deleted, or unchanged files where there's no line to click. The file
drawer shows *changed files only* by default; the **show all** toggle reveals
the full tree when you want to comment on something that didn't change.

**Markdown and HTML render by default.** Tap a rendered block — a heading,
paragraph, list item — to select its *source* lines, so the comment still
anchors to real line numbers and round-trips with the raw view. **Raw** on the
file's header switches to source; long documents get a table-of-contents sidebar. A
page's YAML front matter shows as a small table above it, one row per key, so you
can comment on its `title` or `description` like any other line.

**The file's header holds its view controls.** On a desktop they share one row
with the file's actions, and the row shows only the controls that work on that kind
of file:

| File | Controls |
|---|---|
| Code and other text | **Diff**, **Whitespace** |
| Markdown | **Preview \| Raw**, **Diff**, **Whitespace** |
| HTML | **Preview \| Raw**, **Diff**, **Whitespace**, **Annotate**, **Boxes** |
| Image | **Annotate** |

**Fold** joins them when a walkthrough has marked changes as mechanical. While the file list shows, its highlighted row names the open file,
and the list scrolls to it when you move with the keys or follow a link. In Focus
mode, or with the list collapsed, the header names the file. On a phone, the ⋯ menu
lists the same controls. The header there is one row of icons and leaves the name
out, so open the file list (☰) to see which file you're on.

<kbd>v</kbd> switches a Markdown or HTML file between **Preview** and **Raw**.
Turning **Diff** off (<kbd>d</kbd>) shows the plain file; on a new file it's greyed
out, since every line is an addition. A control that can't act right now stays in
place, greyed out, and its tooltip says why. The ⋯ menu on a phone lists every
control, with the reason under the name of one that is off.

A button on a desktop shows an icon and a word. Its key is in its tooltip and in
**Shortcuts** (<kbd>?</kbd>). When the window is narrow, a whole group of buttons
drops its words together and keeps the icons.

The toolbar keeps what acts on the whole review: Search, Annotations, the
Library and the Queue as buttons, and two menus. **View** has Understand and
Focus. **Settings** has the color scheme and mode, Shortcuts and the Guide.
While a live site shows, the toolbar also has **Boxes** for the site's
annotations.

The agent's next step, such as **Start building**, is the last button on the
toolbar.

**Annotate an image region.** On an image, drag a rectangle to select an area
and comment on it. The box is stored as fractions of the image, so it survives
re-encoding and resizing.

**Annotate a live local site.** Started with `--external <url>` (see below),
handcar proxies a running dev server, so you can drag a box on any part of the
live page and comment. Add a directory (`--external <url> .`) to review its files in
the same session. A directory review also adds the site on its own when the repo
declares it in `.handcar.yml`, or when one site is already running from the
repo. A site the repo asks to start waits for you to tap **Run** (see
[docs/cli.md](https://github.com/livetemplate/handcar/blob/main/docs/cli.md#external-mode---external)).
In a combined session, the **Live** toggle in the header (or <kbd>l</kbd>) switches
between them, and both kinds of comment share one queue. Switching back to the
files opens the file that serves the page you were on, such as `about.html` or
`content/about.md` for `/about`, when one of the reviewed files does. The annotation re-pins as the page scrolls. Once the agent has
worked on or answered a box, it turns dashed with a ✓ until you resolve it, and the
**Annotations** panel shows its reply, with a **Reply** button to push back. Boxes on
an image comment work the same way.

**See every annotation in one place.** **Annotations** in the toolbar (or
<kbd>a</kbd>) lists the comments, suggestions, questions and quiz questions of
every file, in file order. Each row jumps to its card on the file. The button's
count reads open, then resolved ("1 +3"), with ⚠ when a comment lost its place in
the file.

**Step through what's open.** The **‹ ›** bar above a file (or <kbd>n</kbd> and
<kbd>p</kbd>) steps through the file's open comments, suggestions and questions,
and counts them ("2 / 3 open"). At the file's last open item, the bar names the
next file with open items, and **›** opens it at its first item. **‹** at the
first item goes back to the previous file.

The page has its own Annotations filter, separate from each file's. Use it to
list resolved items too, or to drop a kind. **Resolve all** resolves every listed
comment that's still open, and its notice offers **Undo** until you close the
list. With the live site in the session, the **Live site** chip lists only its
boxes.

**Mark files viewed.** The circle beside a file in the drawer marks it viewed, and
the mark remembers what the file held. If the file changes later, the drawer says
"changed since you viewed it"; undoing the change makes it viewed again. Marks last
across sessions.

**Mark a file unread.** While a file is partly read, its header offers **Jump to
unread**, which follows the reading-progress bar under the header. Once you have read
it to the end or marked it viewed, **Mark unread** (<kbd>u</kbd>) takes that place. It
forgets both the Viewed mark and the reading progress. Tapping a file's tick in the
drawer marks it unread the same way.

**See what changed since you last looked.** Open a file that changed since you last
had it open, usually after your agent edited it. A notice says how many lines
changed, and a bar marks them in the diff. You can comment on them as usual.
**Show the full diff** compares what you last saw with the file now, removed lines
included, and **Dismiss** clears the notice.

**Cut the noise.** **Whitespace** on the file's header shows a line that changed
only in whitespace, such as a re-indent, as unchanged. A block of code that
moved, within a file or to another, is labelled "Moved from …" and "Moved to …" at
its two ends, each a link to the other.

**Comments from a remote copy.** A reviewed file may be published somewhere people
comment: a GitHub pull request, Google Docs, Notion, a wiki. Your agent then offers
to bring those comments into the review with `handcar import`, and does when you
ask. Each shows where it came from and who wrote it, linked to
the original, on the text it was left on (or on the whole file when that text has
changed). Replies there show in its thread under their authors' names, and resolving
it there resolves it here. They're queued for your agent like your own comments, but
never used to learn your preferences.

**One-tap comments.** The comment box on a line, a text selection or a block has a
row of chips. Each is an instruction you give often: *Drop this*, *Why is this here?*,
*What does this mean?*, *Make this shorter* and more. A tap adds the chip's text after whatever
you've typed, and you edit it before saving. The whole-file comment box (**Comment
on file**) has its own chips: whole-file prompts such as *Fix grammar & spelling* or
*Code review*.

Each box shows the four chips you tap most, and **More…** shows the rest. **Add your
own** opens the Library's Shortcuts tab, which lists both kinds. Your own line chips
are Markdown files in `~/.config/handcar/shortcuts/`, and whole-file ones go in
`~/.config/handcar/prompts/` (the format is under `HANDCAR_SHORTCUTS_DIR` in
[`docs/cli.md`](https://github.com/livetemplate/handcar/blob/main/docs/cli.md#environment)).

**Step through what's open.** While anything in the open file is waiting on you
(an unresolved comment, an undecided suggestion, an unanswered quiz question), a
bar at the top of the file reads "N open". **‹** and **›** (or <kbd>p</kbd> and
<kbd>n</kbd>) step through those items in document order and scroll each one into
view. The count is for this file only. To reach the other files, use the file list
or the Queue.

**Choose what each file shows.** The **Annotations** filter on that bar sets what
the open file shows: **Open** (the default), **All**, which adds resolved ones
(<kbd>r</kbd>), or **None**, so the file reads clean. Its **Kinds** turn
comments, suggestions, questions and quiz questions on or off; <kbd>s</kbd>
toggles suggestions. Each file keeps its own setting for the session, and the
arrows skip what a file hides. To set aside a single resolved comment, hide just
that one; **Unhide resolved**, which the filter shows while something is hidden,
brings it back.

**×** shrinks the bar to just the filter. When nothing is open but the file has
annotations, the filter stays as that small chip, so it's always one click away.

**Search across files.** Press <kbd>⌘</kbd><kbd>K</kbd> (or <kbd>Ctrl</kbd><kbd>K</kbd>)
to open a search palette. It matches file names and line contents across the
changed files, and a toggle searches every file. Picking a result opens the
file and jumps to the line, revealing it even if it's inside a folded region.

## Editing

Tap **Edit** in the file header, or press `e`, to write in the open file. The
button is a pencil on a phone. Tap **Done**, or press `Esc` twice, to go back to
the review.

- **Your edits go to the file as you type.** There is no save step. Undo is
  `Ctrl`/`⌘` + `Z`, and redo adds `Shift`.
- **Comments stay with their lines.** A card follows its line when you add or
  remove lines above it, and a marked phrase keeps its mark when you type before
  it.
- **Switching modes keeps your place.** The line in the middle of one view is in
  the middle of the other.
- **Some files cannot be edited**: a binary file, a deleted file, a past version,
  a file over 1 MB, and a live site. The Edit button says which.

Long lines wrap in the editor on every screen. On a wide screen the text keeps
the width of the rendered Markdown, so a line is in the same place in both.

### Comment while you write

You can comment without leaving the editor:

- **Keyboard**: select some text and press `Ctrl`/`⌘` + `Shift` + `M`. With
  nothing selected, the comment is on the caret's line.
- **Mouse**: right-click the text and choose **Comment**, or one of your
  shortcuts. `Shift` + right-click opens the browser's own menu.
- **Phone**: tap **Comment** in the toolbar. The comment is on the selected
  text, or on the caret's line.

The comment box opens under the line. `Esc` or **Save** puts the caret back
where it was.

### Keys

These work in every file:

| Key | What it does |
| --- | --- |
| `Tab`, `Shift` + `Tab` | Indent and outdent, with the indent the file already uses |
| `Enter` | The new line keeps the indent of the line above |
| `Alt` + `↑`, `Alt` + `↓` | Move the line, or the selected lines, up or down |
| `(` `[` `"` `` ` `` over a selection | Wrap the selection |
| `Esc`, then `Tab` | Move the focus out of the editor |

A toolbar under the file header has **Undo** and **Redo**. On a phone the toolbar
sits on top of the keyboard, and at the bottom of the screen when the keyboard is
closed. While the keyboard is open, the bars above the text hide to leave room
for the file; close the keyboard to get them back. A Markdown file gets more buttons there, and these keys:

| Key | What it does |
| --- | --- |
| `Ctrl`/`⌘` + `B`, `I`, `E` | Bold, italic, code |
| `Ctrl`/`⌘` + `K` | Link; pasting a URL over selected words does the same |
| `Enter` in a list or a quote | Continues it; on an empty item, ends it |

The toolbar has the same four, plus heading, list, numbered list, task list and
quote. A second tap takes the marks off.

Because these buttons write Markdown marks such as `**` and `[]()`, a file that
is not Markdown does not get them. A YAML rule or a source file shows **Undo**,
**Redo** and **Comment** only. It is the same editor.

### Checks and suggestions while you write

Checks run on your text 300 ms after you stop typing. With a check selected,
its marks and finding cards show in the editor as they do in the review. Until
the next run, a finding stays on its line when you add lines above it, and a
line that you changed shows no finding. A judge's verdict goes out of date on
your first edit; run the judges again when you want a new one.

With an agent attached, it can suggest edits as you go. It gets a line that
you changed once you have left that line alone for 8 seconds, so it does not
suggest on half a sentence. A suggestion arrives as one line under its text,
**Agent suggests · Show**, so it does not push the text you are reading.
**Show** opens the card. When you rewrite text that a suggestion quotes, the
suggestion goes away by itself.

**Suggestions on** in the editing toolbar turns the asking off, for you in every
review. The agent then still learns which lines changed, and sends no
suggestions for them.

The gutter shows how the file differs from the base. A new line has a green
bar, and a changed line has a bar in the accent colour. A short red line marks
where lines were deleted. With no git, the base is the file as it was when the
review of it began.

Quiz questions, walkthrough steps and the agent's questions stay on their
lines when you add or delete lines above them.

### Your edits teach the agent

When you rewrite text that was already in the file, handcar keeps the text
before and after. Your agent reads these pairs with your comments and proposes
learnings from them, such as:

```text
Write "to", not "in order to".
Evidence: 3 edits in docs/usage.md, 1 comment
```

Text that you type new is not kept. Neither is a change of white space, a
block of more than 20 lines, or a suggestion that you accept: your decision
on it is evidence already. An edit that you undo before you stop leaves
nothing.

The records are written when your edits settle, when you leave Editing mode,
and at End session. They stay in the review's store on this machine, in
`reviewer-edits.jsonl`, beside your comments.

Leaving Editing mode after a rewrite starts a learning pass at once, so a
question about your edit reaches you while you still know the reason. **Learn
after each review** in Library → Learnings turns that off.

When the agent cannot tell why you made an edit, it asks. A card on the edited
line shows the text before and after, with two or three reasons to tap. Pick
**A one-time fix, no rule** when the edit teaches nothing, and it is never
counted again. You can also type your own reason.

A learning in **Library → Learnings** lists each edit it rests on as a before
and after pair. **Learn from my edits** on that page turns the records off;
the ones already written stay.

### You and the agent take turns

You and the agent never write at the same moment.

A line under the file header says who has the turn.

- **While you write, the agent waits.** The wait ends 60 seconds after your last
  edit, or at once when you tap Done. The agent then reads what you changed
  before it goes on with your comments.
- **While the agent works on a batch, editing is locked.** The Edit button
  shows a lock. The lock opens when the agent is done, or after 60 seconds with
  no sign of work from it.
- **To edit at once, tap the lock** (or **Unlock** on the line) and choose
  **Pause and edit**. The agent gets no new work until you tap **Resume**. It
  can still finish the batch it has.
- **If something else changes the file while you edit**, the new lines show in
  the editor with no reload, and the change is one undo step. If it changed a
  line you were typing in, your text stays and the other text shows on a card
  under the line. **Use the text from disk** takes it; **Dismiss** keeps yours.

To change the two delays, set them in the repo's `.handcar.yml`:

```yaml
edit_hold: 90s    # how long the agent waits after your last edit
agent_idle: 2m    # how long the agent may be silent before the editor opens
```

### Your own editor

A save from VS Code, vim or any other editor counts as your edit while an agent
waits for work. The page shows the new text with no reload, the file header
says **Edited in another editor**, and the agent waits as it does for an edit
made here.

To open the file in your IDE from the review, choose the IDE once in the
**Library** (the **IDE** item in the ⋯ menu takes you there). The file header
then shows **Edit in IDE**, which opens the file at the line you are on. Set
the SSH host there too if the browser is on a different device than the files.

## Sending work to your agent

handcar is built to feed an agent. In **agent mode** (`--agent`, which
an agent's `/handcar` command sets for you) the toolbar shows a **Queue**
button (with an **End session** button) instead of **Quit**:

1. You leave comments as you read.
2. Each one **streams to the agent** the moment you save it — the agent reads it,
   edits the file, and marks it **done**.
3. Prefer to batch? Open the **Queue** dropdown and hit **⏸ Pause** — comments
   are held until you **▶ Resume**, which releases them together.
4. When it reads right, tap the agent's next step, such as **Start building**,
   or press ⌘/Ctrl+D. It is the last button on the toolbar, and it ends the review approved.
   On a phone the button is an arrow, and the ⋯ menu names the step.
   If a question or a pick still waits, it asks first. **End session**, in the
   Queue menu, ends the review without approving it, and the agent asks you what
   comes next.

`comments.csv` is always the source of truth (RFC-4180, one row per comment), and
in agent mode handcar also emits a continuous JSON event stream the agent
consumes across many rounds — see the CLI reference below.

**Is the agent there?** The dot on the **Queue** button answers it. A solid dot
means an agent is watching your queue; a hollow one means nothing has picked it
up yet. Open the dropdown for the detail, such as "Agent connected — watching
your queue" or, when an agent has gone quiet, a hint to ask it to run
`handcar watch` again. While it works, its status (working / done) shows there
too.

**Where each comment stands.** The Queue dropdown and each card show it:

- **queued**: sent, not yet picked up;
- **worked on** and then **done**: the agent edited the file for it;
- **answered**: the agent replied without an edit (a question, or a choice for you
  to make). Read the reply, then resolve it or reply back;
- **likely addressed**: the agent edited exactly the lines the comment is on.
  Check the change and resolve it;
- **blocked**: the comment's text is gone from the file, so it needs re-anchoring.

**Reply** on any comment for a two-way thread; a reply you send goes back to the
agent. When the reviewed files change on disk, handcar says so at the top of the
file and offers **Refresh diff** once the edits settle. The agent is told which of
your files changed under it.

## Versions

Every batch the agent finishes is saved as a **version** of each file it changed,
with the agent's own changelog. Open **Versions** in the file header to read the
list, **View** or **Diff** a version against the current file, or **Restore** it.
Versions work the same in git repos, plain folders and single files, and nothing is
committed.

## Suggested edits

The loop also runs the other way: your agent can *propose* edits and you decide
on them. Ask it to review something and suggest edits, for example "review the doc
for ambiguity and suggest edits in handcar", or open **Comment on file** and tap
one of its ready-made prompts. It submits them with `handcar suggest`, and each
appears inline as a **before → after** box, visually distinct from a comment.

To add your own prompts to those chips, put one Markdown file per prompt in
`~/.config/handcar/prompts/`. The file format is under `HANDCAR_PROMPTS_DIR`
in [`docs/cli.md`](https://github.com/livetemplate/handcar/blob/main/docs/cli.md#environment).

On each box:

- **Accept** takes the edit, and the box shows *applied*. When the lines still
  hold the text the suggestion was made for, handcar writes the edit into the
  file itself, at once. Otherwise the agent applies it. **Revert** undoes an
  applied edit the same way.
- **Reject** — drop it.

Want a different take? **Reply** on the suggestion's thread with what should
change; the agent reworks it and re-submits (a reworked suggestion comes back
for a fresh look).

**Follow-on edits.** Some changes reach past their own lines: drop a paragraph and a
summary or a cross-reference elsewhere goes stale. The agent proposes the change and each
follow-on edit as suggestions linked to your comment, which shows "Follow-on edits: N
open" with **Accept all** and **Reject all**. Each linked box has a *for your comment*
link back. Accept all leaves any set of alternatives for you to pick. The *Drop this*
shortcut asks for exactly this.

**Alternatives.** When a comment leaves a choice that is yours to make (tone, audience,
scope), the agent may offer two versions as linked boxes ("alternative 1 of 2")
instead of picking one. It marks your comment *answered*. Accepting one rejects the other. Reject
both and the agent asks which direction you want (see *Questions from your agent*); reply on
the comment and it works from your reply instead. The Queue panel and the End-session dialog count the choices still
awaiting your pick.

Your decisions reach the agent the same way comments do — continuously, no
hand-off step. handcar never edits your files itself; the agent does, so an
accepted edit shows up as a normal diff you can commit. Turn **Suggestions** off
in the file's Annotations filter (or press <kbd>s</kbd>) to hide the boxes while
you read.
**Hide** on one box sets just that one aside: it leaves "1 hidden suggestion ·
Show" on its line, and **Show** brings it back. The suggestion stays open for the
agent either way.

## Questions from your agent

When your agent can't go on without your choice, it asks with options instead of
writing a question you have to answer by typing. It asks before it builds: which
of two ways to go, or a value it would otherwise guess, such as a limit, a default
or which apps a change covers. The question appears as a card under the lines it
is about, or at the top of the file for a question about the whole file. When it
answers your reply in a thread on a comment, a suggestion or a quiz question, it
appears inside that thread. Ask "what are the options?" in any of those threads and the agent
answers with a card. When the agent asks again in the same thread, an earlier
card you have not answered loses its options, so you can't pick an old choice by
mistake.

- **Tap an option.** One is marked *Recommended*. For a single question, the tap
  sends your answer to the agent.
- **Several questions** show as tabs. A pick moves to the next unanswered one, and
  you can tap any tab to go back. **Submit** at the bottom sends them all once
  every question is answered. A question marked *Pick any* takes several options.
- **Something else…** takes a typed answer when no option fits.
- **Change** reopens a sent card, until the agent marks it done. Your new answer
  reaches the agent the same way.

Once you've sent it, a question is work for the agent like a comment. Its card
and its row in the Queue read *queued*, then *worked on* when the agent is done.
A reply on its thread hands it back. While the queue is paused, your answer
waits for Resume. A question still waiting for you counts in the ‹ › bar and in
the Queue ("N questions waiting for your answer"), and End session warns about
it.

Like a comment, a question card has **Resolve** (closes it, and tells the agent
it isn't needed) and **Reply**; like a suggestion, **Hide** sets it aside and
leaves a *Show* in its place. A question inside your comment's thread follows
that comment: resolving the comment resolves the question too.

## Understand

**Understand**, in the toolbar's **View** menu (or <kbd>z</kbd>), opens a page for getting to
grips with a change before you accept it. It has a walkthrough of the whole change,
its flow diagrams when the agent drew any, and a quiz on the change.

**Walkthrough.** **Explain this change** asks your agent to walk you through the
change in the order it makes sense to read: usually the data first, then the logic,
its callers and the tests. Each step says what changed and why, and links to the
lines it cites. handcar checks every cited line against the diff, in every file,
and marks one it can't find with ⚠. When the files change after the walkthrough was
written, the page says so, and **Explain again** asks for a fresh one.

**Start the walkthrough** (or **Walk from here** on a step) opens the step's file at
the cited line. The step bar on top shows the step and why it matters; **‹** and
**›** move to the next cited place, file to file, and **×** puts the bar away. Each
step's title also marks its first line in the diff. **A–Z · sort in walkthrough
order** in the file drawer lists the files in the order the walkthrough reads them.

**Not explained.** handcar lists every changed hunk no step cites as the last
step, so walking to the end shows you what the walkthrough left out. The page says
how many there are.

**Concerns, risks and impact.** The agent can group the steps by what the change
does, each group under its own heading. A group it marks mechanical, such as a
rename, folds in the diff behind **Show N mechanical lines**: tap to read them, or
turn **Fold** off on the file's header. A change any other step
cites, or no step cites, never folds. Steps can carry risk chips (concurrency,
security, …) and an **Affects** list of code outside the diff the step touches,
such as a caller or a test; handcar checks those lines exist.

**Diagrams.** When the walkthrough includes flow diagrams, a Diagrams tab draws
them, each with links to the lines it cites.

**Quiz.** The Quiz tab asks your agent for a short multiple-choice quiz on the
whole change, listed by file. Each question also appears on the lines it asks about
(a question about a whole file sits at its top), and the open-items bar steps
through them file by file. Choosing an answer shows whether it's right and why. Every question cites a line range that handcar checks, so a question about
code that isn't there is marked instead of shown as fact.

To add your own walkthrough or quiz prompts, put Markdown files in
`~/.config/handcar/explain/` or `~/.config/handcar/quizzes/` (see
`HANDCAR_EXPLAIN_DIR` and `HANDCAR_QUIZZES_DIR` in
[`docs/cli.md`](https://github.com/livetemplate/handcar/blob/main/docs/cli.md#environment)).

## Checks

Prose files (`.md`, `.markdown`, `.txt`, `.rst`, `.adoc`) get **checks**: rules
that flag wording, run every time the file loads. The file header shows
**Checks n/m**, how many of the enabled checks passed.

**In a file**, a bar above the text lists the checks that fail on it
("Failing: Filler intensifiers 2 · All checks"):

- **Tap a check** to see its findings: each flagged span gets a wavy underline and
  a card under its line. Only one check shows at a time, so a rule with many hits
  doesn't unfold the whole file. In the rendered Markdown or HTML view, picking a
  check shows the source while it's picked.
- The bar becomes **finding 1 of n** with **‹ ›** to step through the findings in
  this file (it wraps; it never changes file), and **×** to go back to the list.
- **Queue as comment** on a card turns the finding into an ordinary comment on
  that span, so your agent fixes it from the queue like any other. A queued
  finding then shows only as its comment.
- **Ignore** says it's fine here: the finding stops counting (a check with nothing
  left passes) and stays dismissed while that line is unchanged. The Checks page
  shows "1 ignored · show again" to bring it back.
- **Hide** folds the card for now so you can read; the underline and the count
  stay, and "1 hidden · show" on the bar brings it back.

**The Checks page** (the toolbar's **Library** button, or **Checks n/m** /
**All checks** for the open file) lists every check across every changed file:

- **Search** check names, descriptions, categories and the words a finding
  flagged. The status chips (**Failing**, **Errors**, **Passing**, **Off**), the
  source picker and the **category** list narrow it further; categories where
  every check passes fold into one line until you ask to see them.
- **Tap a check** to see its findings grouped by file, with **Show in file** and
  **Queue** on each. Its rule actions are **Edit a copy** (built-ins), **Open in
  editor** (your rules) and **Turn off** (for you, in every repo).
- **Queue all** and **Ignore all** at the top of an open check act on every
  failure it counts, in every file, including those past the list's limit. The
  same pair above the list acts on every check listed. A search and the filters
  narrow both, as they narrow the list. Queue all skips what's already queued and
  a judge's failure with no passage to point at.
- **Ignore all** is a toggle: once nothing in its scope is left open, it reads
  **Ignored N**, and pressing it brings them all back.
- **Ignore** on a judge's verdict marks it *ignored*, and pressing **Ignored**
  brings it back. An ignored verdict stops counting as a failure until the file
  or the judge's rubric changes, so running judges again on the same text
  doesn't bring it back. It doesn't count as Disagree.
- A rule's category is its `category:` key; without one it groups as Built-in,
  Yours, or its Vale style (`Microsoft.Passive` → Vale · Microsoft).

handcar ships three built-in rules: weasel words, filler intensifiers, and
sentence length. Your own rules live in `~/.config/handcar/checks/` as YAML
files in [Vale's](https://vale.sh/docs/topics/styles/) rule format. handcar runs
the `existence`, `substitution` and `occurrence` types itself, plus a `vocab` list
(`accept:` terms flag the wrong case, `reject:` terms flag any use). A file named
like a built-in (`weasel-words.yml`) replaces it; **Edit a copy** on a built-in's
row puts one there for you. Edits to these files show up on the open page without
a reload, and a rule that doesn't parse shows its error on its row.

```yaml
# ~/.config/handcar/checks/house-terms.yml
extends: substitution
name: House terms
message: "Use '%s' instead of '%s'."
ignorecase: true
files: ["*.md", "docs/*.txt"]   # optional; defaults to the prose types above
category: Terminology            # optional; groups it on the Checks page
swap:
  e-mail: email
  utilize: use
```

A rule can also run a program: `extends: command` with `command: [argv…]` (and
an optional `timeout:`, default `5s`). It gets the file's path as its last
argument and the text on stdin, and prints a JSON array of
`{"line", "from_col", "to_col", "message", "severity"}` (1-based lines, 0-based
character columns). Command rules only run from your own checks folder, never
from a reviewed repo.

If a repo has a `.vale.ini`, the Checks page offers **Trust this repo's Vale
config** in its Vale category.
A Vale config can make vale start other tools (an XML transform runs
`xsltproc`), so it never runs just because you opened the review. Once you trust
the repo (remembered per repo, for you), its rules run through
[vale](https://vale.sh) when it's installed; without vale the page says the
config isn't applied.

A rule you own has two ways to change it. **Edit** opens the rule file in a
new tab, in handcar's own editor: a review of that file in Editing mode, with
Checks, comments and your agent. It works on a phone, with no other program.
**Edit in IDE** opens the file in VS Code, Cursor, Zed, or a custom URL
(`{path}`, `{line}`, `{host}`); pick one under **Edit in IDE uses** at the top
of the page.

Because the link must reach your IDE from the device in your hand, set **SSH
host** when your browser is on another device than the review. The link then
opens the file over the IDE's remote-SSH support. With no IDE chosen, the row
shows **Edit** and the file's path to copy.

A skill's `SKILL.md` and a benchmark's definition have the same two buttons on
the **Skills** and **Benchmarks** tabs. A file over 1 MB, or one that is not
text, shows **Edit in IDE** only. After you edit a skill that handcar
generated, handcar stops regenerating it; **Regenerate from learnings** on
its card undoes that.

`handcar check <file>…` runs the same checks from the terminal and exits 1 when
any fails.

### Judges

A **judge** is a rubric your agent answers: one yes/no question about a
whole document plus what passing looks like ("Does it lead with what the reader
must do?"). handcar never calls a model itself; judges need a review started with
`--agent`. Put one in your checks folder as a Markdown file:

```markdown
<!-- ~/.config/handcar/checks/reader-first.md -->
---
kind: judge
name: Written for the reader
category: Reader-first      # optional; groups it on the Checks page
files: ["*.md"]             # optional; defaults to the prose types
---
Does the text lead with what the reader must do or will notice, before how it works?
Pass when the first paragraph says what changes for the reader.
```

- **Run judges**, in the menu on the file header's **Checks** button, asks your agent
  to judge the open file against every judge that applies. While it works, a dot on
  the button shows it's waiting. Verdicts appear live: pass or fail with a critique, and
  **Show in file** when the critique quotes a passage.
- The request shows on the file as one line, such as "Asked your agent to run this
  file's judges". **Read more** opens the prompt your agent received. A benchmark
  run, a quiz and **Explain this change** show their requests the same way.
- A failing judge joins the bar's list (tagged *judge*). Pick it to see its critique,
  queue it as a comment, or answer **Agree** / **Disagree**. Your answers are how a
  judge earns trust; the Checks page shows how often each one agrees with you.
- A verdict goes out of date when the file or the rubric changes; the Checks menu
  then offers **Re-run judges**.
- **A judge starts advisory**: it shows its verdict and critique (tagged *judge ·
  advisory*) but doesn't count in **Checks n/m** or turn the button red. It earns its
  place once it agrees with you often enough: at least 10 of your answers for its
  current rubric, with 8 of the last 10 agreeing. Your answers count across every
  review on this machine. Edit the rubric and it starts over (a changed rubric is a
  different judge). The Checks page shows each judge's standing and flags one that
  is *flaky* (the same text got both verdicts) or *doesn't discriminate* (every
  verdict you answered was the same). It also lists the verdicts you disagreed
  with, with the critique, so you can fix the rubric. Nothing is ever blocked on a judge.

**Benchmarks** (Library → Benchmarks) tell you whether a change to a check, a
rubric or your agent's model made things better or worse:

- **New benchmark** from the open file makes it the first case: a snapshot, so later
  edits to the file don't move the benchmark. It's scored by every check that
  applies to the file; change its checks and weights in its `benchmark.yml` (Open in
  editor). **Add the open file as a case** adds another snapshot.
- **Run benchmark** runs the checkers at once and asks your agent for the judges in
  one request (it needs `handcar --agent`). The score is the weighted pass rate;
  an errored check counts as missing, not as a fail, and is shown with **!**.
- The score shows the mean ± spread of the last three comparable runs. Every run
  pins each check's version, each case's text and the judging model; runs that
  differ are marked *not comparable* in the runs table and kept out of the score.

**Rule history.** Every edit to a rule file in your checks folder is kept as a
version. Expand one of your checks on the Checks page to see its history, newest
first, with the lines each version changed and **Restore** on the older ones. A
restore is itself a new version, so you can undo it the same way.

## Learnings

The **Library** opens on **Learnings**: lessons your agent drew from your
reviews. handcar never calls a model; the agent proposes them. With **Accept
automatically** on (below) they're in your skills as they arrive, and Learnings
opens on **Accepted**, where they are ("added for you"). When something waits for
your Accept (an import, or everything with the switch off), it opens on
**Proposed** instead, and the toolbar's Library button counts it.

- Each card says where the lesson applies (its **scope**, e.g. "Technical docs")
  and cites the **evidence**: the comments, replies and accept/reject decisions it
  rests on, quoted, with where they were made. A lesson can't be proposed without
  evidence that exists, and only what you said or decided counts. The agent's
  replies, suggestions and quiz questions are context: they show what you reacted
  to, but a lesson can't rest on them.
- **Accept**, **Edit** (the text and scope), **Reject** or **Delete**. A
  proposal that contradicts an accepted lesson says so ("Replaces an older
  learning"); newer wins, so accepting it marks the old one **superseded**, which
  you can **Restore**. The status chips and the scope picker filter the list.
- **Shortcuts**: when you give the same instruction in three or more comments, the
  agent can propose a lesson that adds it to your comment box as a chip ("Shortcut
  it adds" on the card). When those comments are about whole files, the chip goes
  in the whole-file comment box ("Whole-file shortcut it adds"). Accepting it adds
  the chip at once. The **Shortcuts** tab lists every chip in two groups, **On a
  line** and **On the whole file**, each built-in, from your folder, or learned. It
  shows how often you've used each, and **Hide** takes one out of the comment box
  without deleting it.
- **Learn after each review** (on by default): when your agent goes idle with five
  or more new comments, replies or decisions in the review, handcar hands them
  to your agent's **background learner**. That's a helper agent it starts with the
  review. The request never lands on a file and doesn't
  interrupt the agent doing your edits. While it reads, the Learnings tab says
  so; if no learner is running, the toolbar's Library button shows a warning dot.
  Turn it off on the Learnings tab.
- **Accept automatically** (on by default): what the learner finds goes straight
  into your skills. A notice in every open review says so ("2 learnings added",
  or the learning itself) and stays until you close it. **Review** opens them;
  **Undo** rejects them, so they leave your skills and the learner won't propose
  them again. Turn it off on the Learnings tab and each waits for your Accept.
  Learnings you import always wait.
- **Read past reviews**: the first time you run this version, handcar looks for
  past reviews under your home folder (skipping dependency, VCS and cache folders)
  and lists the ones with comments, ticked. **Read with my agent** has the
  background learner read exactly the ticked ones; untick any you'd rather keep out. **Not now**
  hides the offer on this machine; the Learnings tab's **Read past reviews** brings
  it back. Reading needs an agent (`handcar --agent`).
- **Several reviews at once** share one library: accept a lesson in one and every
  other open review shows it within a second.
- **Another machine**: **Export learnings** downloads them as a file; **Import** on
  the other machine merges it. Newer changes win, and importing the same file twice
  adds nothing.
- **A learning can carry a check.** When your agent proposes a lesson that can be
  checked, it can draft the checker (banned words, a preferred spelling) or judge
  (a yes/no rubric) with it. The card shows it before you accept.
- **Edit library** (the Library header) opens the library folder itself
  (`~/.config/handcar`) in a new tab, with its first file in Editing mode. It
  is a review like any other: you can type in a rule file, or comment on it and
  have your agent change it, with the same version history.

## Skills

Accepted learnings become **skills your agents load**. The Library's **Skills** tab
shows them:

- Every accepted learning becomes one line of a skill handcar writes for you:
  `learned-writing`, or a skill of its own for a scope (when five accepted learnings
  share one, the tab offers **Create skill**). The checkers and judges learnings
  carry go into your checks folder as `learned-…` checks. Each runs only where its
  lesson applies: its glob (a lesson for `docs/**` checks only those files), or the
  agent's replies, suggestions or quiz questions for a lesson about those.
- The skill is **installed for every agent set up on this machine**:
  `~/.claude/skills` (Claude Code), `~/.agents/skills` (Codex, Gemini CLI, opencode),
  `~/.codex/skills`, and `~/.cursor/rules` (as a Cursor rule). An agent whose folder
  doesn't exist is skipped — handcar never creates it. Each card says where the
  skill is installed, or why not.
- **Agents are told to use them.** An agent loads a skill only when it decides the
  task matches the skill's description, so it could write a doc without yours. While
  you have a learned skill, handcar adds a short block to each agent's memory file,
  the one it reads at the start of every session: `~/.claude/CLAUDE.md`,
  `~/.codex/AGENTS.md`, `~/.gemini/GEMINI.md`, and `~/.config/opencode/AGENTS.md` if
  you already have one. The block names your skills and says to load the matching one
  before writing prose, then run `handcar check`. It sits between
  `<!-- handcar:learned-skills -->` markers; your text around it is never touched,
  and if you edit inside it, handcar leaves it alone.
- **Claude Code also checks each edit.** handcar adds one hook to
  `~/.claude/settings.json` that runs `handcar check --hook` after every Write or Edit.
  For a prose file, it runs your checks and shows Claude the findings on the lines it
  just wrote. Your other settings and hooks keep their values and order, and the
  previous file is kept as `settings.json.handcar-bak`.
- **The agent's own text learns too.** A lesson from your reply on an agent's reply,
  suggestion or quiz question gets its own skill from the first one. The skills are
  `learned-agent-replies`, `learned-suggestions` and `learned-quiz-questions`, each
  extending `learned-writing`, so they never apply to your docs. Each snapshot tells
  your agent which skills to load before writing each kind. `handcar reply`,
  `suggest` and `quiz` check what the agent sent and show it any findings, after
  posting. The built-in checks (filler words, sentence length, weasel words) don't
  run on this text, because they're tuned for documents, and a suggestion's proposed
  text is checked as part of its file.
- The tab's **Tell agents to use these skills** switch removes the block and the hook
  (and puts them back), and its pills say where each went. Both also go away when you
  have no learned skills left.
- **Edit the learnings, not the skill.** If you do edit a skill's `SKILL.md`,
  handcar stops regenerating it (its installs follow your edit) until you choose
  **Regenerate from learnings**. Every regeneration is a version: the card's history
  shows what each learning changed, with **Restore**.
- **Your own skills** found in those folders can be **imported by reference**:
  handcar reads them and never writes into their folders. Graders in a skill's
  `evals/` that can check a document become checks (an `llm` grader becomes a
  judge, a `regex` with `match: not_contains` a checker); the rest, which grade an
  agent's run, are listed as not used. Learnings whose scope is the skill's name
  form its **overlay**: **Export patch** gives you a diff that adds them to the
  skill, for you to apply.
- **Learnings imported from another machine** arrive proposed: a file never
  changes your skills or checks until you accept it here.

## Themes & modes

In the toolbar's **Settings** menu, **Scheme** cycles the
**color scheme** (Solarized, Gruvbox, Catppuccin), and **Mode** cycles
**Light / Dark / System**. Both the code
syntax colors and the rest of the UI recolor instantly, with no reload. System
mode follows your OS setting.

For everything you can do from the keyboard — navigating files, moving the
selection, opening the composer — press <kbd>?</kbd> to open the keyboard
shortcuts.

## CLI reference

The review target is the trailing **positional path** (default: current
directory), so a bare `handcar` just works. Flags can go before or after it.

```bash
handcar                                # current dir (git repo or not)
handcar ./PLAN.md                      # a single file
handcar ./design-docs                  # a non-git directory — every file shown whole
handcar --base origin/main ../service  # a different repo, diffed against a ref
handcar --agent                        # agent mode: stream the queue for an LLM
handcar --agent --replace              # take over an already-running session
handcar --external http://localhost:5173 --out ./review   # annotate a live local site
```

The mode is auto-detected from the path: a git repo shows real `git diff` hunks
against `--base`; a non-git directory or single file is shown whole (every line
commentable), with no diff and no base picker. Each single file gets its own
store, so reviews of two files in one directory run independently.

| Flag | Default | Notes |
|---|---|---|
| `--base <ref>` | `HEAD` | Git ref to diff against (`HEAD~1`, `main`, a tag, a SHA). Git mode only. |
| `--port <n>` | `0` | TCP port; `0` = a random free port. |
| `--host <ip>` | `127.0.0.1` | Bind address. On a remote box, binds the VPN address your SSH session came in on, so a phone can reach it. Never a LAN or a public address unless you pass one. Avoid `0.0.0.0`. |
| `--out <dir>` | the review path | Directory to create the store under (its `.handcar/`). Required with `--external` and no path. The resolved store is printed as the `STORE` line. |
| `--agent` | off | Run under an agent: stream the review queue as JSON events and show the **Queue** (Pause/Resume) + **End session** UI instead of **Quit**. (`--skill`/`--stream` are deprecated aliases.) |
| `--replace` | off | Stop an already-running server for this store and take over. |
| `--external <url>` | — | Annotate a live local site. With a directory path, also review it in the same session; without one, requires `--out`. |

Run-and-exit actions (they don't start the server): `--version`,
`--install-skill` / `--client`, `--update`, `--uninstall`, `--no-update`.

The agent side uses subcommands you rarely run by hand: `handcar watch` (read
the event stream), `handcar comments --json` (list actionable comments),
`handcar done` (mark comments done), `handcar status`, `handcar suggest`
(propose edits), `handcar reply` (thread reply), and `handcar applied` /
`reverted`. See
[`docs/cli.md`](https://github.com/livetemplate/handcar/blob/main/docs/cli.md).

> [!TIP]
> The full reference — every flag, mode, and combination — lives in
> [`docs/cli.md`](https://github.com/livetemplate/handcar/blob/main/docs/cli.md).
> Driving handcar from a specific agent is covered in
> [`docs/integrations.md`](https://github.com/livetemplate/handcar/blob/main/docs/integrations.md).
