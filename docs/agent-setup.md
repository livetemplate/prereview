# Set up handcar (instructions for a coding agent)

You are a coding agent, and the user wants to review your work in handcar: a
document, a plan, a design or a code change.
Follow these steps in order, then read the skill you installed for how to run a
review. Every command here runs without a prompt, so none of them needs a
terminal.

## 1. Check for the binary

```sh
handcar --version
```

If that prints a version, go to step 3. If the command isn't found, go to
step 2.

You do not need git for this. handcar reviews a file or a folder of documents
without it. Only a diff, or a run from a prompt to a pull request, needs git.

## 2. Install the binary

On macOS or Linux:

```sh
curl -fsSL https://raw.githubusercontent.com/livetemplate/handcar/main/install.sh | sh
```

It downloads the latest release, checks its checksum, and installs into a
folder you can write to (set `HANDCAR_INSTALL_DIR` to choose one). If the
folder it reports isn't on your `PATH`, run the binary by its full path from
then on.

On Windows, in PowerShell:

```powershell
irm https://raw.githubusercontent.com/livetemplate/handcar/main/install.ps1 | iex
```

It needs no admin rights and no package manager, and it asks nothing. It
installs to `%LOCALAPPDATA%\Programs\handcar` and adds that folder to the
user's `PATH`. A terminal that was already open does not see the new `PATH`, so
run `"$env:LOCALAPPDATA\Programs\handcar\handcar.exe"` by its full path until
you start a new one. If your shell on Windows is Git Bash, the `curl` command
above works there too.

With Go installed, you can also run
`go install github.com/livetemplate/handcar@latest`.

Run `handcar --version` again to confirm. Every install method, and behind a
proxy, is in [install.md](install.md).

## 3. Install the skill for your agent

Find yourself in this table and run the command in its row:

| You are | Command | Installed file |
|---|---|---|
| Claude Code | `handcar --install-skill --client=claude` | `~/.claude/skills/handcar/SKILL.md` |
| OpenAI Codex CLI | `handcar --install-skill --client=codex` | `~/.codex/skills/handcar/SKILL.md` |
| Gemini CLI | `handcar --install-skill --client=gemini` | `~/.gemini/commands/handcar.toml` |
| opencode | `handcar --install-skill --client=opencode` | `~/.config/opencode/commands/handcar.md` |
| aider | `handcar --install-skill --client=aider` | `~/.config/handcar/aider/handcar-aider.sh` |
| cursor-agent | `handcar --install-skill --client=cursor` | `~/.cursor/rules/handcar.mdc` |

Always pass `--client`. Without it, handcar shows a menu, and with no terminal
to answer it, it installs the Claude Code skill whatever agent you are. If you
aren't in the table, skip this step and use the instructions in
[Bring your own agent](https://github.com/livetemplate/handcar/blob/main/docs/integrations.md#bring-your-own-agent).

The skill stays current by itself: each launch refreshes it to match the binary.

## 4. Confirm the skill is there

Check that the installed file from your row exists, for example:

```sh
test -f ~/.claude/skills/handcar/SKILL.md && echo installed
```

## 5. In a sandbox, give handcar its public address

If you run in a sandbox the user reaches through a proxy, such as exe.dev or
GitHub Codespaces, the review page has to be opened at the proxy's address.
Set it once, so every launch prints that address. Replace `your-vm` and the
port with the sandbox's own:

```sh
export HANDCAR_PUBLIC_URL='https://your-vm.exe.xyz:4799'
```

If `handcar --help` doesn't list `--public-url`, run `handcar --update`
first. See [Behind a proxy or in a sandbox](https://github.com/livetemplate/handcar/blob/main/docs/cli.md#behind-a-proxy-or-in-a-sandbox)
for other sandboxes and when to add `--host 0.0.0.0`.

## 6. Read the skill, then start

Read the installed file from your row in full. It explains how to start a
review, wait for the user's comments, apply them, and mark each one done.

If the user asked for a review in the same message, such as "then review my
roadmap.md with it", start that review now, as the skill says, and give them
the link. The file does not have to be in a git repository.

Otherwise tell the user handcar is set up, and how to start a review in your
agent. In Claude Code that is `/handcar`, or "review my roadmap.md with
handcar". If Claude Code says the skill is unknown, the user runs `/reload`.
