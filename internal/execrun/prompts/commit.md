The reviewer approved the work and allowed it to be committed, not pushed.
Change no file in the worktree: a change now would need their review again.

Commit the work in {{.Dir}}, on the branch it is on: every changed file as it
is now, in one commit or several, and nothing else. Leave out any .prereview
folder; it is a review's store, not the work. Let the repository's commit
hooks run: do not skip them. If a hook changes a file, the work goes back to
the reviewer.

Do not push. prereview checks that the last commit holds exactly what the
reviewer approved, and the run stops there.
