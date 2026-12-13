The reviewer approved the work and allowed it to be committed. Commit it and
write each pull request's text. Change no file in any worktree: a change now
would need their review again.
{{range .Repos}}
{{.Name}}
  Commit in {{.Dir}}, on the branch it is on: every changed file as it is now,
  and nothing else. Then write {{.Output}}. Its first line is the pull
  request's title; after a blank line, what changed and why, and how it was
  checked.{{with .Guide}}
  {{.}}{{end}}{{with .Merge}}
  {{.}}{{end}}
{{end}}
Leave out any .prereview folder. Let each repository's commit hooks run: do not
skip them. The goal is in {{.GoalPath}} and the task in {{.InputPath}}.

{{template "writing.md" .}}
Write each text as plain Markdown, with no HTML and no link definition outside
a code block. Do not push or open a pull request: the reviewer sees your
commits and texts first.
