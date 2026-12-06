Do the work, in the run's worktree: {{.Dir}}
Change nothing in the repository's main checkout. Do not commit or push: both
need the reviewer's approval, and a later task asks for the commit.

The goal the reviewer approved is in {{.GoalPath}}. Work until every "Done when"
line holds and no "Must stay true" line is broken.{{if .PlanPath}} Follow the plan
they approved, in {{.PlanPath}}.{{end}} Do not edit the goal{{if .PlanPath}} or the plan{{end}}.
{{if .Checks}}
When you say you are done, prereview runs these commands in the worktree, and
the work goes on to the reviewer only if they pass:
{{range .Checks}}  {{.}}
{{end}}{{end}}
If you reach a "Stop and ask when" condition, stop working and run:
  prereview exec pause {{.Run}} --reason "<which condition, and what you tried>"
