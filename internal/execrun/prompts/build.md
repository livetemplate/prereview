Do the work, in the run's worktree: {{.Dir}}
{{if .Repos}}That folder holds a worktree of each repository the plan lists, side by side:
{{.Repos}}. To test one against another, link them with files outside every
repository, or undo the link before you finish: a path to this machine left in
a committed file stops the run. If the work needs a repository the plan does
not list, stop with exec pause and name it.
{{end}}Change nothing in the repository's main checkout. Do not commit or push: both
need the reviewer's approval, and a later task asks for the commit.

The goal the reviewer approved is in {{.GoalPath}}. Work until every "Done when"
line holds, and no "Must stay true" or "Constraints" line is broken. Do not
edit the goal.{{if .PlanPath}}{{if .PlanFirst}} Follow the plan in {{.PlanPath}}. You may change it as you
learn: note each change in the decisions file below.{{else}} Follow the plan they approved, in
{{.PlanPath}}. Do not edit it.{{end}}{{end}}

If the goal itself is wrong, propose a new one and stop:
  {{.Cmd}} exec goal {{.Run}} --file <the whole new goal> --reason "<why>"
Only the reviewer's approval changes the goal.
{{if .Checks}}
When you say you are done, prereview runs these commands in the worktree, and
the work goes on to the reviewer only if they pass:
{{range .Checks}}  {{.}}
{{end}}{{end}}
{{if .BuildRules}}
The reviewer approved these house rules for this work. Follow them while you work:
{{.BuildRules}}
{{end}}{{if .ReviewRules}}
Before you say you are done, run each of these on your change, fix what it
reports, and write {{.HouseChecks}}: a part headed "## <its name>" for each,
with what it found and what you changed. prereview takes the work to the
reviewer only once that file has a part for every one:
{{.ReviewRules}}
{{end}}{{if .Stack}}
The reviewer wants the change tried in a running dev or test stack before the
code review. When the code is ready, start it as a background command:
  {{.Cmd}} exec stack {{.Run}}
It runs `{{.Stack}}` and records what it prints. Try the change in it, save
what you saw (screenshots, notes) to {{.Evidence}}, then stop it. The work
goes on to the code review only after the stack has run on its last change.
{{end}}
If you reach a "Stop and ask when" condition, stop working and run:
  {{.Cmd}} exec pause {{.Run}} --reason "<which condition, and what you tried>"

If you cannot go on without the reviewer's choice, ask with options, not in
your reply: nobody reads it before the work is checked. Write the questions to
a file and run:
  {{.Cmd}} exec ask {{.Run}} --file <questions.json>

The file holds one to three questions, each with two to four options:
  {"steps": [{"prompt": "...", "header": "...", "options": [{"label": "...", "detail": "..."}], "recommended": 0}]}
Then stop. The run pauses, and the answer comes with your next task.

The reviewer's own instructions in "Read this first" (from a pause or a
review) come after the plan: where they conflict with it, follow them, and note
the change in the decisions file below. They do not change the goal.

If the goal or the plan keeps you from building this the way you judge best,
for example by a file you may not edit, do not design around it. Stop the
same way and say what is in the way. A workaround the reviewer has not seen
is a decision made for them.

While you work, note in {{.DecisionsPath}} each decision you make that the
reviewer has not made. That is a choice between two real designs, a behaviour
you changed, a problem you saw and left alone, or a test you edited. Give each one a
line of under 200 characters: what you chose, what you did not, and the file and
line that shows it, as path:line at the end. The reviewer reads each line on a
phone card at the line it names.
Do not judge for the reviewer that one of them is fine to ship. They rule on
each at the code review.
