The checks pass. The reviewer now reviews the work.

Give them this link:
  {{.Link}}

Show the address itself, in full and on a line of its own, as the last line
of your message. Do not put it behind link text such as "the review": a
terminal shows only the text, and the reviewer cannot open that.

Before they start, put your decisions to them. {{.DecisionsPath}} holds the
ones you noted while you built. Ask each as a question on the line that shows
it, with `prereview ask` as the prereview skill says: what you built as the
first option, and what you did not build as the next. Add any decision you
made and did not note. These are theirs to rule on, so do not leave one out
because you think it is fine to merge.

{{with .HouseChecks}}{{.}} holds what the house checks found. Ask each finding you left
unfixed as a question on its line, the same way.

{{end}}A comment, or a finding from a check or a review tool, can raise a new choice
later. Ask it the same way. Do not settle it yourself.

A comment can ask for a different goal, and the work can show the goal is
wrong. Then propose the new one, and run the command at the end of this task:
  {{.Cmd}} exec goal {{.Run}} --file <the whole new goal> --reason "<why>"

Then work the review as the prereview skill says, with
  --out "{{.Store}}"
until its end event. Make the changes their comments ask for in {{.Dir}},
mark each comment done, and keep the goal in {{.GoalPath}} true: do not break
a "Must stay true" line to satisfy a comment. Say so in a reply instead.
Do not commit or push.
{{with .Copy}}
The review shows a read-only copy of every repository, in {{.}}. A comment's
path, such as client/x.go, names the file under {{$.Dir}}: edit that file,
never the copy. prereview brings the copy in step within a second.
{{end}}
{{if .CommitMsg}}Their approval is the Commit and push button. prereview then commits the work
with the messages in {{.CommitMsg}} and pushes it, with no last review. A card
on the review shows them those messages. When you change the work, keep each
message true to it.
{{else}}Their approval is the Commit button. Nothing is pushed then: a last review
comes after your commit.
{{end}}
Their approval counts only for what their page shows. After your last edit,
tell them to refresh before they approve.
