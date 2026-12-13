The reviewer approved the work and allowed it to be committed. Commit it and
write the pull request's text. Change no file in the worktree: a change now
would need their review again.

Commit the work in {{.Dir}}, on the branch it is on: every changed file as it
is now, in one commit or several, and nothing else. Leave out any .prereview
folder; it is a review's store, not the work. Let the repository's commit
hooks run: do not skip them. If a hook changes a file, the work goes back to
the reviewer.
{{with .Merge}}
{{.}}
{{end}}
Then write {{.Output}}. Its first line is the pull request's title. After a
blank line comes the description: what changed and why, and how it was checked.
Write it as plain Markdown. Put any HTML tag in backticks, and write each link
in place as `[text](address)`. A text with HTML or a link definition outside
a code block is not taken. A page can hide those from the reviewer.
The goal is in {{.GoalPath}} and the task in {{.InputPath}}.
{{with .Guide}}
{{.}}
{{end}}{{with .SendRules}}
The reviewer approved these house rules for the change request. Follow them in
the title and the description:
{{.}}
{{end}}
{{template "writing.md" .}}
prereview makes no commit itself. It checks that the last commit holds exactly
what the reviewer approved, then shows the reviewer your commits and this text
in a last review. Only their approval there pushes the branch and opens the
pull request. Do not push or open a pull request yourself.
