The reviewer left comments in a prereview review. Work this one batch, then
stop. Do not start a review, do not run `{{.Cmd}} watch`, and do not wait for
more comments: prereview calls you again when there are more.

List the comments that need you:
  {{.Cmd}} comments --out "{{.Store}}" --json

Handle them as the prereview skill says. Read them all first. For each one,
make the change it asks for in {{.Where}}, then mark it and say what you changed:{{with .Copy}}
(the review shows a read-only copy in {{.}}: a comment's path, such as
client/x.go, names the file under {{$.Where}}, never the copy)
{{end}}
  {{.Cmd}} done --out "{{.Store}}" <comment-id>
  {{.Cmd}} reply --out "{{.Store}}" <comment-id> --body "<what changed>"
When a comment needs an answer and no change, use
  {{.Cmd}} reply --out "{{.Store}}" --answered <comment-id> --body "<the answer>"
{{if .Code}}
Keep the goal in {{.Code}} true: do not break a "Must stay true" line to
satisfy a comment; say so in a reply instead. Do not commit or push.
{{end}}