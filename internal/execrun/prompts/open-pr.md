The reviewer approved the work. Write the pull request's text. Change no file
in the worktree: a change now would need their review again.

Write {{.Output}}. Its first line is the pull request's title. After a blank
line comes the description: what changed and why, and how it was checked.
The goal is in {{.GoalPath}} and the task in {{.InputPath}}; the work is in {{.Dir}}.

prereview then commits the work with that text, pushes the branch and opens
the pull request.
