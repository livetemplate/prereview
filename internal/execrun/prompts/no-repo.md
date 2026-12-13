{{.Dir}} is not a git repository, and holds none. A prereview run needs one: it
works on its own copy of the files, and its reviews and checks compare against
what is committed. prereview does not make the repository itself.

Ask the user, with your options UI (in Claude Code, AskUserQuestion), whether
to make {{.Dir}} a git repository. Say why in one sentence. If the folder is
kept in another system, such as Perforce, say that git will sit beside it and
change none of its files.

If they agree:
1. Run `git init` in {{.Dir}}.
2. Write a `.gitignore` that leaves out build output and secrets: dependency
   folders, build folders, `.env` files and private keys. Show the user the
   files the first commit will hold, and leave out any they name.
3. Commit what is left: `git add -A && git commit -m "Start tracking with git"`.

Then run the same command again:
  {{.Again}}

If they do not agree, stop and tell them that prereview exec needs a git
repository. Do nothing else.
